package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSecureTempFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func freeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func TestNaiveCLIFailClosedAndExplicitFallback(t *testing.T) {
	if os.Getenv("OPENFLUX_RELAY_SINGBOX_TEST") != "1" {
		t.Skip("set OPENFLUX_RELAY_SINGBOX_TEST=1 to run with the real sing-box binary")
	}
	dir := t.TempDir()
	port := freeLocalPort(t)
	prof, _ := json.Marshal(map[string]interface{}{"transport": "direct", "params": map[string]interface{}{"listen": "127.0.0.1:" + itoa(port)}})
	profilePath := writeSecureTempFile(t, dir, "transport.json", string(prof))
	naivePath := writeSecureTempFile(t, dir, "naive.txt", "quic://user:secretpass@127.0.0.1:4443#test")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code := run(ctx, []string{"naive", "--profile", profilePath, "--naive-profile", naivePath, "--naive-check-url", "http://127.0.0.1:1/", "--naive-check-timeout", "2s"}, strings.NewReader(""), &out, &errOut)
	if code != 1 {
		t.Fatalf("fail-closed expected exit 1, got %d; stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "exit ready") {
		t.Fatalf("fail-closed must not announce exit ready: %q", out.String())
	}
	if !strings.Contains(errOut.String(), "direct fallback disabled") {
		t.Fatalf("expected fail-closed error, got %q", errOut.String())
	}
	if strings.Contains(errOut.String(), "secretpass") || strings.Contains(out.String(), "secretpass") {
		t.Fatal("secret leaked to output")
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel2()
	var out2, errOut2 bytes.Buffer
	code2 := run(ctx2, []string{"naive", "--profile", profilePath, "--naive-profile", naivePath, "--allow-direct-fallback", "--naive-check-url", "http://127.0.0.1:1/", "--naive-check-timeout", "1s"}, strings.NewReader(""), &out2, &errOut2)
	if code2 != 0 {
		t.Fatalf("explicit fallback expected exit 0, got %d; stdout=%q stderr=%q", code2, out2.String(), errOut2.String())
	}
	if !strings.Contains(out2.String(), "direct-fallback(explicit)") || !strings.Contains(errOut2.String(), "explicit --allow-direct-fallback") {
		t.Fatalf("explicit fallback not reported: stdout=%q stderr=%q", out2.String(), errOut2.String())
	}
}

func TestNaiveCLILifecycleWithRealSingBox(t *testing.T) {
	if os.Getenv("OPENFLUX_RELAY_SINGBOX_TEST") != "1" {
		t.Skip("set OPENFLUX_RELAY_SINGBOX_TEST=1 to run with the real sing-box binary")
	}
	dir := t.TempDir()
	port := freeLocalPort(t)
	prof, _ := json.Marshal(map[string]interface{}{"transport": "direct", "params": map[string]interface{}{"listen": "127.0.0.1:" + itoa(port)}})
	profilePath := writeSecureTempFile(t, dir, "transport.json", string(prof))
	naivePath := writeSecureTempFile(t, dir, "naive.txt", "quic://user:secretpass@127.0.0.1:4443#test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(3 * time.Second)
		cancel()
	}()
	var out, errOut bytes.Buffer
	code := run(ctx, []string{"naive", "--profile", profilePath, "--naive-profile", naivePath, "--naive-check-url", ""}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("naive lifecycle expected exit 0, got %d; stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "egress=naive-loopback(sing-box 1.14.11") {
		t.Fatalf("naive loopback egress not shown: %q", out.String())
	}
	if strings.Contains(out.String()+errOut.String(), "secretpass") {
		t.Fatal("secret leaked to output")
	}
}

func TestRejectInlineSecretInArgs(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"exit", "--profile", "quic://user:secret@example.com"}, strings.NewReader(""), &out, &errOut)
	if code != 2 || strings.Contains(errOut.String(), "secret@example.com") {
		t.Fatalf("inline secret must be rejected without echo: code=%d stderr=%q", code, errOut.String())
	}
}

func itoa(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = digits[n%10]
		n /= 10
	}
	return string(b[i:])
}
