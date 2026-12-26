package provision

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	xproxy "golang.org/x/net/proxy"
)

func makeMultiNameTestCert(t *testing.T, dir string) (caPath, certPath, keyPath string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "OpenFlux Relay Shared Caddy Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	srvKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	srvTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "relay.test"},
		DNSNames:     []string{"relay.test", "neighbor.test", "localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, _ := x509.CreateCertificate(rand.Reader, srvTpl, caCert, &srvKey.PublicKey, caKey)
	caPath = filepath.Join(dir, "ca.crt")
	certPath = filepath.Join(dir, "server.crt")
	keyPath = filepath.Join(dir, "server.key")
	write := func(path, typ string, der []byte) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := pem.Encode(f, &pem.Block{Type: typ, Bytes: der}); err != nil {
			t.Fatal(err)
		}
	}
	write(caPath, "CERTIFICATE", caDER)
	write(certPath, "CERTIFICATE", srvDER)
	kb, _ := x509.MarshalECPrivateKey(srvKey)
	write(keyPath, "EC PRIVATE KEY", kb)
	return caPath, certPath, keyPath
}

func sharedCaddyHTTPSGet(t *testing.T, caPath, serverName, path string) (int, string, string) {
	t.Helper()
	pemBytes, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pemBytes)
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{RootCAs: roots, ServerName: serverName, MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2: true,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, "127.0.0.1:443")
			},
		},
	}
	url := "https://" + serverName + path
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, string(body), resp.Proto
}

type sharedCaddyProbe struct {
	status int
	body   string
	err    error
	log    string
}

func probeSharedCaddyNaive(t *testing.T, singBox, caPath, password, targetURL string) sharedCaddyProbe {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	socksAddr := ln.Addr().String()
	ln.Close()
	_, portStr, _ := net.SplitHostPort(socksAddr)
	portInt := 0
	fmt.Sscanf(portStr, "%d", &portInt)
	dir := t.TempDir()
	cfg := map[string]any{
		"log": map[string]any{"level": "debug"},
		"inbounds": []any{
			map[string]any{"type": "socks", "tag": "socks-in", "listen": "127.0.0.1", "listen_port": portInt},
		},
		"outbounds": []any{
			map[string]any{
				"type":        "naive",
				"tag":         "naive-out",
				"server":      "127.0.0.1",
				"server_port": 443,
				"username":    "testuser",
				"password":    password,
				"quic":        true,
				"tls": map[string]any{
					"enabled":          true,
					"server_name":      "relay.test",
					"certificate_path": caPath,
				},
			},
		},
		"route": map[string]any{"final": "naive-out"},
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	cfgPath := filepath.Join(dir, "profile.json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(singBox, "run", "-c", cfgPath)
	var logBuf syncBuffer
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", socksAddr, 150*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	dialer, err := xproxy.SOCKS5("tcp", socksAddr, nil, xproxy.Direct)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if cd, ok := dialer.(xproxy.ContextDialer); ok {
					return cd.DialContext(ctx, network, addr)
				}
				return dialer.Dial(network, addr)
			},
			ForceAttemptHTTP2: true,
		},
	}
	resp, err := client.Get(targetURL)
	time.Sleep(400 * time.Millisecond)
	p := sharedCaddyProbe{log: logBuf.String(), err: err}
	if err != nil {
		return p
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	p.status = resp.StatusCode
	p.body = string(b)
	return p
}

func TestExistingCaddyLocalStandHTTP3ForwardProxy(t *testing.T) {
	caddyBin := os.Getenv("OPENFLUX_RELAY_TEST_CADDY_FP")
	singBox := os.Getenv("OPENFLUX_RELAY_TEST_SINGBOX")
	if caddyBin == "" || singBox == "" {
		t.Skip("OPENFLUX_RELAY_TEST_CADDY_FP and OPENFLUX_RELAY_TEST_SINGBOX not set")
	}
	dir := t.TempDir()
	caPath, certPath, keyPath := makeMultiNameTestCert(t, dir)
	siteDir := filepath.Join(dir, "site")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	html, err := templateContent("01")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), html, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Domain:      "relay.test",
		SiteRoot:    siteDir,
		Listen443:   ":443",
		QUICPort:    443,
		TLSCertPath: certPath,
		TLSKeyPath:  keyPath,
	}
	snippet, err := renderExistingCaddySnippet(cfg, "testuser", "testpass")
	if err != nil {
		t.Fatal(err)
	}
	snippetPath := filepath.Join(dir, "openflux-relay.caddy")
	if err := os.WriteFile(snippetPath, snippet, 0o600); err != nil {
		t.Fatal(err)
	}
	caddyfile := fmt.Sprintf(`{
	admin off
	auto_https disable_redirects
	storage file_system %s
}
neighbor.test {
	tls %s %s
	respond "NEIGHBOR SITE OK" 200
}
import %s
`, filepath.ToSlash(filepath.Join(dir, "caddydata")), filepath.ToSlash(certPath), filepath.ToSlash(keyPath), filepath.ToSlash(snippetPath))
	mainCaddyfile := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(mainCaddyfile, []byte(caddyfile), 0o600); err != nil {
		t.Fatal(err)
	}
	validate := exec.Command(caddyBin, "validate", "--config", mainCaddyfile, "--adapter", "caddyfile")
	if out, err := validate.CombinedOutput(); err != nil {
		t.Fatalf("caddy validate failed: %v\n%s\ncaddyfile:\n%s\nsnippet:\n%s", err, out, caddyfile, snippet)
	}
	caddyCmd := exec.Command(caddyBin, "run", "--config", mainCaddyfile, "--adapter", "caddyfile")
	var caddyLog syncBuffer
	caddyCmd.Stdout = &caddyLog
	caddyCmd.Stderr = &caddyLog
	if err := caddyCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = caddyCmd.Process.Kill()
		_ = caddyCmd.Wait()
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", "127.0.0.1:443", 200*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	status, body, proto := sharedCaddyHTTPSGet(t, caPath, "relay.test", "/")
	if status != 200 || !strings.Contains(body, "Aurora Notes") {
		t.Fatalf("test domain site failed: status=%d proto=%s body=%q log=%s", status, proto, tail(body, 500), caddyLog.String())
	}
	t.Logf("normal HTTPS test domain: status=%d proto=%s bytes=%d", status, proto, len(body))
	status, body, proto = sharedCaddyHTTPSGet(t, caPath, "neighbor.test", "/")
	if status != 200 || body != "NEIGHBOR SITE OK" {
		t.Fatalf("neighbor site broken: status=%d proto=%s body=%q", status, proto, body)
	}
	t.Logf("neighbor HTTPS: status=%d proto=%s body=%q", status, proto, body)
	if h3 := os.Getenv("OPENFLUX_RELAY_TEST_H3GET"); h3 != "" {
		out, err := exec.Command(h3, caPath, "relay.test", "relay.test", "https://127.0.0.1:443/").CombinedOutput()
		if err != nil || !strings.Contains(string(out), "status=200") || !strings.Contains(string(out), "Aurora Notes") {
			t.Fatalf("normal HTTP/3 GET test domain failed: %v %s", err, out)
		}
		t.Logf("normal HTTP/3 GET test domain: %s", tail(strings.ReplaceAll(string(out), "\n", " "), 220))
		out, err = exec.Command(h3, caPath, "neighbor.test", "neighbor.test", "https://127.0.0.1:443/").CombinedOutput()
		if err != nil || !strings.Contains(string(out), "status=200") || !strings.Contains(string(out), "NEIGHBOR SITE OK") {
			t.Fatalf("normal HTTP/3 GET neighbor failed: %v %s", err, out)
		}
		t.Logf("normal HTTP/3 GET neighbor: %s", tail(strings.ReplaceAll(string(out), "\n", " "), 220))
	}

	bad := probeSharedCaddyNaive(t, singBox, caPath, "wrong-pass", "https://example.com/")
	if bad.err == nil || bad.status != 0 {
		t.Fatalf("invalid credentials unexpectedly succeeded: status=%d err=%v log=%s", bad.status, bad.err, tail(bad.log, 1200))
	}
	if !strings.Contains(bad.log, "status: 407") || !strings.Contains(bad.log, "quic/1+spdy/3") {
		t.Fatalf("expected HTTP/3 407 rejection in client log, got: %s", tail(bad.log, 2000))
	}
	t.Logf("invalid auth rejected: status=407 protocol=quic/1+spdy/3 (request err=%v)", bad.err)

	ok := probeSharedCaddyNaive(t, singBox, caPath, "testpass", "https://example.com/")
	if ok.err != nil || ok.status != 200 {
		t.Fatalf("authorized Naive+QUIC failed: status=%d err=%v log=%s caddy=%s", ok.status, ok.err, tail(ok.log, 2000), tail(caddyLog.String(), 2000))
	}
	if !strings.Contains(ok.log, "status: 200") || !strings.Contains(ok.log, "quic/1+spdy/3") {
		t.Fatalf("expected HTTP/3 200 in client log: %s", tail(ok.log, 2000))
	}
	if !strings.Contains(ok.body, "Example Domain") {
		t.Fatalf("unexpected target body: %s", tail(ok.body, 500))
	}
	t.Logf("authorized Naive+QUIC: status=200 protocol=quic/1+spdy/3 target=example.com body_bytes=%d", len(ok.body))
	if regexp.MustCompile(`(?i)CONNECT`).MatchString(caddyLog.String()) {
		t.Logf("caddy log recorded CONNECT route")
	}
}
