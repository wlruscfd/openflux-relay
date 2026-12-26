package provision

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestCert(t *testing.T, dir string) (caPath, certPath, keyPath string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "OpenFlux Relay Local Test CA"},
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
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, _ := x509.CreateCertificate(rand.Reader, srvTpl, caCert, &srvKey.PublicKey, caKey)
	caPath = filepath.Join(dir, "ca.crt")
	certPath = filepath.Join(dir, "server.crt")
	keyPath = filepath.Join(dir, "server.key")
	writePEM := func(path, typ string, der []byte) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := pem.Encode(f, &pem.Block{Type: typ, Bytes: der}); err != nil {
			t.Fatal(err)
		}
	}
	writePEM(caPath, "CERTIFICATE", caDER)
	writePEM(certPath, "CERTIFICATE", srvDER)
	kb, _ := x509.MarshalECPrivateKey(srvKey)
	writePEM(keyPath, "EC PRIVATE KEY", kb)
	return caPath, certPath, keyPath
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func waitTCP(t *testing.T, addr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("listener %s did not come up", addr)
}

func replaceJSON(s, old, new string) string {
	if !strings.Contains(s, old) {
		panic("missing " + old + " in " + s)
	}
	return strings.Replace(s, old, new, 1)
}

func TestVerifyLocalStand(t *testing.T) {
	caddyBin := os.Getenv("OPENFLUX_RELAY_TEST_CADDY")
	// The existing sing-box Windows binary is named sing-box.exe.
	if caddyBin == "" {
		t.Skip("OPENFLUX_RELAY_TEST_CADDY and OPENFLUX_RELAY_TEST_SINGBOX not set")
	}
	singEnv := os.Getenv("OPENFLUX_RELAY_TEST_SINGBOX")
	if singEnv == "" || singEnv == "sing-box" {
		if _, err := os.Stat(singEnv); err != nil {
			t.Skip("OPENFLUX_RELAY_TEST_SINGBOX does not point to a sing-box executable")
		}
	}
	dir := t.TempDir()
	caPath, certPath, keyPath := makeTestCert(t, dir)
	httpsPort := freeTCPPort(t)
	quicPort := freeUDPPort(t)
	if os.Getenv("OPENFLUX_RELAY_TEST_PORT443") == "1" {
		httpsPort = 443
		quicPort = 443
	}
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
	caddyCfg, err := renderCaddyConfig(&Config{Domain: "127.0.0.1", Listen443: ":443", SiteRoot: siteDir}, certPath, keyPath, "")
	if err != nil {
		t.Fatal(err)
	}
	var cfgMap map[string]any
	if err := json.Unmarshal(caddyCfg, &cfgMap); err != nil {
		t.Fatal(err)
	}
	// Patch filesystem paths and ports for the local fixture.
	raw, _ := json.Marshal(cfgMap)
	patched := string(raw)
	patched = replaceJSON(patched, `"listen":[":443"]`, fmt.Sprintf(`"listen":["127.0.0.1:%d"]`, httpsPort))
	patched = replaceJSON(patched, `"root":"/var/lib/openflux-relay/caddy"`, fmt.Sprintf(`"root":%q`, filepath.ToSlash(filepath.Join(dir, "caddydata"))))
	caddyCfgPath := filepath.Join(dir, "caddy.json")
	if err := os.WriteFile(caddyCfgPath, []byte(patched), 0o600); err != nil {
		t.Fatal(err)
	}
	validate := exec.Command(caddyBin, "validate", "--config", caddyCfgPath)
	if out, err := validate.CombinedOutput(); err != nil {
		t.Fatalf("caddy validate failed: %v\n%s\nconfig=%s", err, out, patched)
	}
	caddyCmd := exec.Command(caddyBin, "run", "--config", caddyCfgPath)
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
	waitTCP(t, fmt.Sprintf("127.0.0.1:%d", httpsPort), 10*time.Second)

	sbCfg := renderNaiveInbound("127.0.0.1", "testuser", "testpass", certPath, keyPath, quicPort)
	sbCfgPath := filepath.Join(dir, "sing-box.json")
	if err := os.WriteFile(sbCfgPath, sbCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	check := exec.Command(singEnv, "check", "-c", sbCfgPath)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("sing-box check failed: %v\n%s", err, out)
	}
	sbCmd := exec.Command(singEnv, "run", "-c", sbCfgPath)
	var sbLog syncBuffer
	sbCmd.Stdout = &sbLog
	sbCmd.Stderr = &sbLog
	if err := sbCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = sbCmd.Process.Kill()
		_ = sbCmd.Wait()
	}()
	time.Sleep(1200 * time.Millisecond)

	oldOverride := localSingBoxOverride
	localSingBoxOverride = singEnv
	defer func() { localSingBoxOverride = oldOverride }()
	oldTimeout := verifyTimeout
	verifyTimeout = 10 * time.Second
	defer func() { verifyTimeout = oldTimeout }()
	cfg := &Config{
		Domain:         "127.0.0.1",
		ServerAddr:     "127.0.0.1",
		KnownHostsPath: filepath.Join(dir, "known_hosts"),
		SiteRoot:       siteDir,
		StateDir:       filepath.Join(dir, "state"),
		Listen443:      fmt.Sprintf("127.0.0.1:%d", httpsPort),
		QUICPort:       quicPort,
		TLSCertPath:    certPath,
		TLSKeyPath:     keyPath,
		TLSRootCAs:     caPath,
		NaiveUsername:  "testuser",
		NaivePassword:  "testpass",
	}
	if err := os.WriteFile(cfg.KnownHostsPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Verify(context.Background(), cfg)
	if err != nil {
		t.Fatalf("verify failed: %v\ncaddy=%s\nsing-box=%s", err, caddyLog.String(), sbLog.String())
	}
	t.Logf("verify result: %+v", res)
	if !res.NormalHTTPS.OK || res.NormalHTTPS.Status != http.StatusOK {
		t.Fatalf("normal HTTPS check failed: %+v", res.NormalHTTPS)
	}
	if !res.AuthorizedQUIC.OK {
		t.Fatalf("authorized Naive+QUIC check failed: %+v log=%s", res.AuthorizedQUIC, sbLog.String())
	}
	if !res.RejectedAuth.OK || !res.RejectedAuth.Rejected {
		t.Fatalf("invalid auth rejection check failed: %+v", res.RejectedAuth)
	}
	if !res.TLS.Verified {
		t.Fatalf("TLS verification with custom test CA failed: %+v", res.TLS)
	}
	if res.PublicTrust {
		t.Fatal("custom test CA must not be reported as public trust")
	}
	if res.OK {
		t.Fatal("overall OK must stay false when public trust is not proven with a custom test CA")
	}
	if browser := os.Getenv("OPENFLUX_RELAY_TEST_BROWSER"); browser != "" {
		browserURL := fmt.Sprintf("https://127.0.0.1:%d/", httpsPort)
		profileDir := filepath.Join(dir, "browser-profile")
		cmd := exec.Command(browser, "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check", "--ignore-certificate-errors", "--user-data-dir="+profileDir, "--virtual-time-budget=5000", "--dump-dom", browserURL)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("headless browser failed: %v\n%s", err, out)
		}
		dom := string(out)
		if !strings.Contains(dom, "<title>") || !strings.Contains(dom, "</html>") {
			t.Fatalf("browser did not render site DOM: %s", tail(dom, 1200))
		}
		t.Logf("browser DOM rendered (%d bytes): %s", len(dom), tail(strings.ReplaceAll(dom, "\n", " "), 300))
	}
}

func TestGeneratedCaddyACMEConfigValidate(t *testing.T) {
	caddyBin := os.Getenv("OPENFLUX_RELAY_TEST_CADDY")
	if caddyBin == "" {
		t.Skip("OPENFLUX_RELAY_TEST_CADDY not set")
	}
	cfg := &Config{Domain: "relay.test", Listen443: ":443", SiteRoot: "/opt/openflux-relay/site"}
	raw, err := renderCaddyConfig(cfg, "", "", "/opt/openflux-relay/bin/openflux-relay-cert-sync.sh")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "caddy.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(caddyBin, "validate", "--config", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("caddy validate failed: %v\n%s\n%s", err, out, raw)
	}
}
