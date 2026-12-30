package relay

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseProfileJSONAndDefaults(t *testing.T) {
	p, err := ParseProfile([]byte(`{"transport":"dion","doc_url":"https://example.invalid/room","mtu":1400}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Transport != "dion" || p.URL != "https://example.invalid/room" || p.MTU != 1400 {
		t.Fatalf("unexpected profile: %+v", p)
	}
	p, err = ParseProfile([]byte(`{"mode":"manual","doc_url":"https://example.invalid/room"}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Transport != "dion" || p.Mode != "" || p.URL != "https://example.invalid/room" {
		t.Fatalf("unexpected default dion profile: %+v", p)
	}
	for _, typ := range []string{"yandex", "vyandex", "volga", "yandex_volga", "boards", "oneme", "max", "direct", "yandex_multistream"} {
		if _, err := ParseProfile([]byte(`{"transport":"` + typ + `","url":"https://example.invalid/x"}`)); err == nil {
			t.Fatalf("%s must be rejected as obsolete", typ)
		}
	}
}

func TestParseProfileConf(t *testing.T) {
	conf := "[Interface]\n\n[Transport \"relay\"]\nType = dion\nURL = https://example.invalid/room\n"
	p, err := ParseProfile([]byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	if p.Transport != "dion" || p.URL != "https://example.invalid/room" {
		t.Fatalf("unexpected conf profile: %+v", p)
	}
}

func TestSecretSourceRejectsInlineAndUnsafePermissions(t *testing.T) {
	for _, bad := range []string{"quic://u:p@example.com", "openflux://v1/abc", `{"transport":"dion"}`, "line1\nline2"} {
		if err := ValidateSecretSource(bad); err == nil {
			t.Fatalf("expected inline secret source rejection for %q", bad)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.json")
	if err := os.WriteFile(path, []byte(`{"transport":"dion","doc_url":"https://example.invalid"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSecretSource(path, nil); err == nil {
			t.Fatal("expected group/other readable profile rejection")
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadSecretSource(path, nil); err != nil {
		t.Fatalf("protected profile should load: %v", err)
	}
}

func TestParseNaiveLink(t *testing.T) {
	link, err := ParseNaiveLink([]byte("quic://user:p%40ss@example.com:443#label"))
	if err != nil {
		t.Fatal(err)
	}
	if link.Server != "example.com" || link.Port != 443 || link.Username != "user" || link.Password != "p@ss" || !link.QUIC || link.ServerName != "example.com" {
		t.Fatalf("unexpected naive link: %+v", link)
	}
	if _, err := ParseNaiveLink([]byte("quic://user@example.com:443")); err == nil {
		t.Fatal("expected missing password error")
	}
	bad := "quic://user:supersecret@example.com:99999"
	if _, err := ParseNaiveLink([]byte(bad)); err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("expected invalid port error without secret, got %v", err)
	}
	cfgBytes, err := buildNaiveConfig(link, 18081)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
		t.Fatal(err)
	}
	outbounds := cfg["outbounds"].([]interface{})
	ob := outbounds[0].(map[string]interface{})
	if ob["type"] != "naive" || ob["quic"] != true || ob["server"] != "example.com" || ob["username"] != "user" {
		t.Fatalf("unexpected outbound config: %+v", ob)
	}
	inbounds := cfg["inbounds"].([]interface{})
	in := inbounds[0].(map[string]interface{})
	if in["listen"] != "127.0.0.1" || in["listen_port"].(float64) != 18081 {
		t.Fatalf("unexpected inbound config: %+v", in)
	}
}

func TestSocks5Connect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		var greet [3]byte
		if _, err := io.ReadFull(conn, greet[:]); err != nil {
			done <- err
			return
		}
		if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
			done <- err
			return
		}
		var head [4]byte
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			done <- err
			return
		}
		var hostLen byte
		if head[3] == 0x03 {
			var l [1]byte
			if _, err := io.ReadFull(conn, l[:]); err != nil {
				done <- err
				return
			}
			hostLen = l[0]
			_, _ = io.CopyN(io.Discard, conn, int64(hostLen)+2)
		} else {
			_, _ = io.CopyN(io.Discard, conn, 4+2)
		}
		_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		buf := make([]byte, 4)
		_, err = io.ReadFull(conn, buf)
		if err == nil {
			_, err = conn.Write(buf)
		}
		done <- err
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := socks5Connect(conn, "203.0.113.8:443"); err != nil {
		t.Fatalf("socks5Connect: %v", err)
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Fatalf("got %q", buf)
	}
	if err := <-done; err != nil {
		t.Fatalf("fake socks server: %v", err)
	}
}

func TestExtractZipPinnedNames(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "asset.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range map[string]string{
		"sing-box-1.14.11-windows-amd64/sing-box.exe":  "binary-bytes",
		"sing-box-1.14.11-windows-amd64/libcronet.dll": "cronet-bytes",
		"sing-box-1.14.11-windows-amd64/LICENSE":       "license",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	asset := SingBoxAssets["windows-amd64"]
	binOut := filepath.Join(dir, "sing-box.exe")
	libOut := filepath.Join(dir, "libcronet.dll")
	if err := extractFromZip(zipPath, asset, binOut, libOut); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(binOut); string(b) != "binary-bytes" {
		t.Fatalf("unexpected binary: %q", b)
	}
	if b, _ := os.ReadFile(libOut); string(b) != "cronet-bytes" {
		t.Fatalf("unexpected libcronet: %q", b)
	}
}

func TestRunSelfTest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := RunSelfTest(ctx, &out); err != nil {
		t.Fatalf("selftest: %v", err)
	}
	if !strings.Contains(out.String(), "local non-loopback exit relay PASS") {
		t.Fatalf("missing selftest confirmation: %q", out.String())
	}
}

func TestBuildExitTransportStandardTypes(t *testing.T) {
	cases := []Profile{
		{Transport: "mailru", URL: "https://example.invalid/public"},
		{Transport: "cupsonline", URL: "https://example.invalid/room"},
		{Transport: "avito", URL: "https://example.invalid/item"},
		{Transport: "ok", URL: "http://#", Params: map[string]interface{}{"listen": "127.0.0.1:0", "secret": "secret"}},
		{Transport: "telemost", URL: "https://telemost.yandex.ru/j/123"},
		{Transport: "dion", URL: "https://example.invalid/room"},
		{Transport: "ktalk", URL: "https://example.invalid/room"},
		{Transport: "mts", URL: "https://example.invalid/room"},
		{Transport: "bitrix", URL: "https://example.invalid/board", Session: "session-jar"},
		{Transport: "pruffme", URL: "https://example.invalid/room", Tokens: "tokens"},
		{Transport: "bitrix-call", URL: "https://example.invalid/call"},
	}
	for _, tc := range cases {
		tr, typ, err := BuildExitTransport(tc)
		if err != nil {
			t.Fatalf("%s: %v", tc.Transport, err)
		}
		if tr == nil || typ == "" {
			t.Fatalf("%s: empty transport", tc.Transport)
		}
	}
	if _, _, err := BuildExitTransport(Profile{Transport: "dion", URL: ""}); err == nil {
		t.Fatal("dion without room must fail")
	}
	if _, _, err := BuildExitTransport(Profile{Transport: "unknown", URL: "https://example.invalid"}); err == nil {
		t.Fatal("unknown transport must fail")
	}
	for _, typ := range []string{"yandex", "vyandex", "volga", "boards", "oneme", "max", "direct", "yandex_multistream"} {
		if _, _, err := BuildExitTransport(Profile{Transport: typ, URL: "https://example.invalid/x"}); err == nil {
			t.Fatalf("%s must be rejected as obsolete", typ)
		}
	}
}

func TestSocks5RejectsBadReply(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var g [3]byte
		_, _ = io.ReadFull(conn, g[:])
		_, _ = conn.Write([]byte{0x05, 0x01})
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := socks5Connect(conn, "203.0.113.8:443"); err == nil {
		t.Fatal("expected auth rejection")
	}
}
