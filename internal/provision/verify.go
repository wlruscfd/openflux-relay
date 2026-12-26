package provision

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	xproxy "golang.org/x/net/proxy"
)

var localSingBoxOverride string

func Verify(ctx context.Context, cfg *Config) (*VerifyResult, error) {
	if cfg == nil {
		return nil, errors.New("config is nil")
	}
	c := *cfg
	if err := normalizeConfig(&c); err != nil {
		return nil, err
	}
	res := &VerifyResult{
		Domain:    c.Domain,
		HTTPSPort: httpsPort(&c),
		QUICPort:  c.QUICPort,
		CheckedAt: nowFunc().UTC().Format(time.RFC3339),
	}
	roots, publicTrust, err := loadVerifyRoots(&c)
	if err != nil {
		return nil, err
	}
	targetHost := verifyDialHost(&c)
	httpsAddr := net.JoinHostPort(targetHost, fmt.Sprintf("%d", res.HTTPSPort))
	tcpOK := false
	conn, err := net.DialTimeout("tcp", httpsAddr, verifyTimeout)
	if err == nil {
		tcpOK = true
		conn.Close()
		res.TCP443 = Check{Name: "tcp-443", OK: true, Detail: "TCP connect ok to " + httpsAddr}
	} else {
		res.TCP443 = Check{Name: "tcp-443", OK: false, Detail: err.Error()}
	}
	udpAddr := net.JoinHostPort(targetHost, fmt.Sprintf("%d", res.QUICPort))
	udpConn, udpErr := net.DialTimeout("udp", udpAddr, verifyTimeout)
	if udpConn != nil {
		udpConn.Close()
	}
	if udpErr == nil {
		res.UDP443 = Check{Name: "udp-443", OK: false, Detail: "UDP socket open; waiting for QUIC exchange"}
	} else {
		res.UDP443 = Check{Name: "udp-443", OK: false, Detail: udpErr.Error()}
	}

	siteURL := fmt.Sprintf("https://%s/", net.JoinHostPort(c.Domain, fmt.Sprintf("%d", res.HTTPSPort)))
	tlsCfg := &tls.Config{ServerName: c.Domain, RootCAs: roots, MinVersion: tls.VersionTLS12}
	dialAddr := httpsAddr
	transport := &http.Transport{
		TLSClientConfig: tlsCfg,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: verifyTimeout}).DialContext(ctx, network, dialAddr)
		},
		ForceAttemptHTTP2: true,
	}
	client := &http.Client{Transport: transport, Timeout: verifyTimeout}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, siteURL, nil)
	resp, err := client.Do(req)
	if err != nil {
		res.NormalHTTPS = HTTPCheck{OK: false, URL: siteURL, Error: err.Error()}
	} else {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
		resp.Body.Close()
		hc := HTTPCheck{
			OK:          resp.StatusCode >= 200 && resp.StatusCode < 400 && readErr == nil,
			Status:      resp.StatusCode,
			Protocol:    resp.Proto,
			URL:         siteURL,
			ContentType: resp.Header.Get("Content-Type"),
			Bytes:       len(body),
		}
		if readErr != nil {
			hc.Error = readErr.Error()
			hc.OK = false
		}
		lower := strings.ToLower(string(body))
		if !strings.Contains(lower, "<html") && !strings.Contains(lower, "<!doctype html") {
			hc.OK = false
			hc.Error = "response does not look like an HTML site"
		}
		res.NormalHTTPS = hc
		if resp.TLS != nil {
			res.TLS = describeTLS(*resp.TLS, c.Domain, publicTrust, roots)
		}
	}
	if res.TLS.Subject == "" {
		probeTLS(&c, targetHost, res.HTTPSPort, roots, publicTrust, res)
	}
	res.PublicTrust = res.TLS.Verified && publicTrust

	access, _, accErr := loadVerifyAccess(&c)
	if accErr != nil {
		res.Checks = buildVerifyChecks(res)
		return res, fmt.Errorf("load Naive credentials for verification: %w", accErr)
	}
	authorized, authErr := probeNaiveThroughSingBox(ctx, &c, access, false, roots)
	if authErr != nil {
		res.AuthorizedQUIC = HTTPCheck{OK: false, URL: siteURL, Error: authErr.Error()}
		res.Authorization = AuthCheck{OK: false, Error: authErr.Error()}
	} else {
		res.AuthorizedQUIC = authorized.http
		res.Authorization = AuthCheck{
			OK:           authorized.http.OK,
			Rejected:     false,
			ClientStatus: authorized.status,
			ClientProto:  authorized.proto,
			Error:        authorized.http.Error,
		}
	}
	wrong, wrongErr := probeNaiveThroughSingBox(ctx, &c, access, true, roots)
	if wrongErr != nil {
		res.RejectedAuth = AuthCheck{OK: false, Error: wrongErr.Error()}
	} else {
		rejected := !wrong.http.OK && (wrong.status == http.StatusProxyAuthRequired || wrong.status == http.StatusUnauthorized || wrong.requestFailed)
		res.RejectedAuth = AuthCheck{
			OK:           rejected,
			Rejected:     rejected,
			ClientStatus: wrong.status,
			ClientProto:  wrong.proto,
		}
		if !rejected && wrong.http.OK {
			res.RejectedAuth.OK = false
			res.RejectedAuth.Rejected = false
			res.RejectedAuth.Error = "request with invalid credentials unexpectedly succeeded"
		} else if !rejected {
			res.RejectedAuth.Error = wrong.http.Error
		}
	}
	if res.AuthorizedQUIC.OK || res.RejectedAuth.ClientStatus == http.StatusProxyAuthRequired || res.RejectedAuth.ClientProto != "" {
		res.UDP443 = Check{Name: "udp-443", OK: true, Detail: "QUIC/HTTP-3 exchange observed with Naive client"}
	}
	res.Checks = buildVerifyChecks(res)
	res.Notes = append(res.Notes,
		"normal HTTPS is fetched directly with public-root verification when tls_root_cas is empty",
		"authorized and rejected probes use a separate official sing-box process with a loopback SOCKS5 listener and Naive quic=true",
	)
	if publicTrust {
		res.Notes = append(res.Notes, "TLS chain verified against system trust store")
	} else {
		res.Notes = append(res.Notes, "TLS verified against custom test CA; publicly trusted TLS is NOT proven by this run")
	}
	_ = tcpOK
	res.OK = res.TCP443.OK && res.UDP443.OK && res.NormalHTTPS.OK && res.AuthorizedQUIC.OK && res.RejectedAuth.OK && res.TLS.Verified && res.PublicTrust
	return res, nil
}

func verifyDialHost(cfg *Config) string {
	if host, _, err := net.SplitHostPort(cfg.Listen443); err == nil && host != "" && host != "0.0.0.0" && host != "::" && host != "*" {
		return host
	}
	return cfg.Domain
}

func loadVerifyRoots(cfg *Config) (*x509.CertPool, bool, error) {
	if cfg.TLSRootCAs != "" {
		pem, err := os.ReadFile(cfg.TLSRootCAs)
		if err != nil {
			return nil, false, fmt.Errorf("read tls_root_cas: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, false, errors.New("tls_root_cas has no PEM certificates")
		}
		return pool, false, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		return nil, true, fmt.Errorf("load system roots: %w", err)
	}
	return pool, true, nil
}

func describeTLS(state tls.ConnectionState, domain string, publicTrust bool, roots *x509.CertPool) TLSInfo {
	info := TLSInfo{PublicTrust: publicTrust}
	if len(state.PeerCertificates) == 0 {
		info.Error = "no peer certificate"
		return info
	}
	leaf := state.PeerCertificates[0]
	info.Subject = leaf.Subject.CommonName
	info.Issuer = leaf.Issuer.CommonName
	info.DNSNames = append([]string{}, leaf.DNSNames...)
	info.NotBefore = leaf.NotBefore.UTC().Format(time.RFC3339)
	info.NotAfter = leaf.NotAfter.UTC().Format(time.RFC3339)
	inter := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		inter.AddCert(cert)
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		DNSName:       domain,
		Roots:         roots,
		Intermediates: inter,
		CurrentTime:   nowFunc(),
	})
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Verified = true
	return info
}

func probeTLS(cfg *Config, targetHost string, port int, roots *x509.CertPool, publicTrust bool, res *VerifyResult) {
	addr := net.JoinHostPort(targetHost, fmt.Sprintf("%d", port))
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: verifyTimeout},
		Config:    &tls.Config{ServerName: cfg.Domain, RootCAs: roots, MinVersion: tls.VersionTLS12},
	}
	ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		res.TLS = TLSInfo{PublicTrust: publicTrust, Verified: false, Error: err.Error()}
		return
	}
	defer conn.Close()
	if tc, ok := conn.(*tls.Conn); ok {
		res.TLS = describeTLS(tc.ConnectionState(), cfg.Domain, publicTrust, roots)
	} else {
		res.TLS = TLSInfo{PublicTrust: publicTrust, Verified: false, Error: "not a TLS connection"}
	}
}

func loadVerifyAccess(cfg *Config) (accessFile, string, error) {
	if cfg.NaiveUsername != "" && cfg.NaivePassword != "" {
		return accessFile{Domain: cfg.Domain, Port: httpsPort(cfg), QUICPort: cfg.QUICPort, Username: cfg.NaiveUsername, Password: cfg.NaivePassword}, "", nil
	}
	a, path, err := loadLocalAccess(cfg)
	if err == nil {
		if a.Username == "" && cfg.NaiveUsername != "" {
			a.Username = cfg.NaiveUsername
		}
		if a.Password == "" && cfg.NaivePassword != "" {
			a.Password = cfg.NaivePassword
		}
		if a.Username != "" && a.Password != "" {
			return a, path, nil
		}
	}
	return accessFile{}, path, errors.New("Naive username/password not available; provide naive_username/naive_password or access.json from apply")
}

func buildVerifyChecks(res *VerifyResult) []Check {
	checks := []Check{
		res.TCP443,
		res.UDP443,
		{Name: "normal-https", OK: res.NormalHTTPS.OK, Detail: fmt.Sprintf("status=%d proto=%s bytes=%d %v", res.NormalHTTPS.Status, res.NormalHTTPS.Protocol, res.NormalHTTPS.Bytes, res.NormalHTTPS.Error)},
		{Name: "tls-trust", OK: res.TLS.Verified && res.PublicTrust, Detail: fmt.Sprintf("verified=%v public_trust=%v issuer=%s subject=%s %v", res.TLS.Verified, res.PublicTrust, res.TLS.Issuer, res.TLS.Subject, res.TLS.Error)},
		{Name: "authorized-naive-quic", OK: res.AuthorizedQUIC.OK, Detail: fmt.Sprintf("status=%d proto=%s %v", res.AuthorizedQUIC.Status, res.AuthorizedQUIC.Protocol, res.AuthorizedQUIC.Error)},
		{Name: "invalid-auth-rejected", OK: res.RejectedAuth.OK, Detail: fmt.Sprintf("rejected=%v client_status=%d client_proto=%s %v", res.RejectedAuth.Rejected, res.RejectedAuth.ClientStatus, res.RejectedAuth.ClientProto, res.RejectedAuth.Error)},
	}
	return checks
}

type naiveProbeResult struct {
	http          HTTPCheck
	status        int
	proto         string
	requestFailed bool
	log           string
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

var (
	reStatus   = regexp.MustCompile(`status:\s*(\d+)`)
	reProtocol = regexp.MustCompile(`protocol:\s*([A-Za-z0-9_./+-]+)`)
)

func probeNaiveThroughSingBox(ctx context.Context, cfg *Config, access accessFile, wrongPassword bool, roots *x509.CertPool) (naiveProbeResult, error) {
	bin := localSingBoxOverride
	if bin == "" {
		var err error
		bin, err = ensureLocalSingBox(ctx, cfg)
		if err != nil {
			return naiveProbeResult{}, fmt.Errorf("prepare local sing-box: %w", err)
		}
	}
	pass := access.Password
	if wrongPassword {
		pass = "invalid-" + "wrong-password"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return naiveProbeResult{}, err
	}
	socksAddr := ln.Addr().String()
	ln.Close()
	_, portStr, _ := net.SplitHostPort(socksAddr)
	portInt, _ := strconv.Atoi(portStr)
	tlsMap := map[string]any{"enabled": true, "server_name": cfg.Domain}
	if cfg.TLSRootCAs != "" {
		tlsMap["certificate_path"] = cfg.TLSRootCAs
	}
	clientCfg := map[string]any{
		"log": map[string]any{"level": "debug"},
		"inbounds": []any{
			map[string]any{"type": "socks", "tag": "socks-in", "listen": "127.0.0.1", "listen_port": portInt},
		},
		"outbounds": []any{
			map[string]any{
				"type":         "naive",
				"tag":          "naive-out",
				"server":       verifyDialHost(cfg),
				"server_port":  cfg.QUICPort,
				"username":     access.Username,
				"password":     pass,
				"quic":         true,
				"tls":          tlsMap,
				"udp_over_tcp": false,
			},
		},
		"route": map[string]any{"final": "naive-out"},
	}
	tmpDir, err := os.MkdirTemp("", "openflux-relay-verify-")
	if err != nil {
		return naiveProbeResult{}, err
	}
	defer os.RemoveAll(tmpDir)
	cfgPath := filepath.Join(tmpDir, "profile.json")
	data, _ := json.MarshalIndent(clientCfg, "", "  ")
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		return naiveProbeResult{}, err
	}
	cmd := exec.CommandContext(ctx, bin, "run", "-c", cfgPath)
	var logBuf syncBuffer
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	if err := cmd.Start(); err != nil {
		return naiveProbeResult{}, fmt.Errorf("start sing-box client: %w", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	ready := false
	readyDeadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(readyDeadline) {
		if ctx.Err() != nil {
			return naiveProbeResult{}, ctx.Err()
		}
		c, err := net.DialTimeout("tcp", socksAddr, 150*time.Millisecond)
		if err == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		return naiveProbeResult{}, fmt.Errorf("sing-box client did not open SOCKS5 listener on %s: %s", socksAddr, tail(logBuf.String(), 1200))
	}
	result, reqErr := requestThroughSOCKS(ctx, cfg, socksAddr, roots)
	time.Sleep(300 * time.Millisecond)
	logText := logBuf.String()
	result.log = logText
	if m := reStatus.FindStringSubmatch(logText); len(m) == 2 {
		fmt.Sscanf(m[1], "%d", &result.status)
	}
	if m := reProtocol.FindStringSubmatch(logText); len(m) == 2 {
		result.proto = m[1]
	}
	if reqErr != nil {
		result.requestFailed = true
		if result.http.Error == "" {
			result.http.Error = reqErr.Error()
		}
	}
	return result, nil
}

func requestThroughSOCKS(ctx context.Context, cfg *Config, socksAddr string, roots *x509.CertPool) (naiveProbeResult, error) {
	host := verifyDialHost(cfg)
	port := httpsPort(cfg)
	siteURL := fmt.Sprintf("https://%s/", net.JoinHostPort(cfg.Domain, fmt.Sprintf("%d", port)))
	if host == cfg.Domain {
		siteURL = fmt.Sprintf("https://%s/", net.JoinHostPort(cfg.Domain, fmt.Sprintf("%d", port)))
	}
	targetAddr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer, err := xproxy.SOCKS5("tcp", socksAddr, nil, xproxy.Direct)
	if err != nil {
		return naiveProbeResult{}, err
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			if cd, ok := dialer.(xproxy.ContextDialer); ok {
				return cd.DialContext(ctx, network, targetAddr)
			}
			return dialer.Dial(network, targetAddr)
		},
		TLSClientConfig:   &tls.Config{ServerName: cfg.Domain, RootCAs: roots, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2: true,
	}
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, siteURL, nil)
	resp, err := client.Do(req)
	if err != nil {
		return naiveProbeResult{http: HTTPCheck{OK: false, URL: siteURL, Error: err.Error()}}, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	hc := HTTPCheck{
		OK:          resp.StatusCode >= 200 && resp.StatusCode < 400 && readErr == nil,
		Status:      resp.StatusCode,
		Protocol:    resp.Proto,
		URL:         siteURL,
		ContentType: resp.Header.Get("Content-Type"),
		Bytes:       len(body),
	}
	if readErr != nil {
		hc.OK = false
		hc.Error = readErr.Error()
	}
	return naiveProbeResult{http: hc, status: resp.StatusCode}, nil
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
