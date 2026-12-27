package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestControlLifecycleDirect(t *testing.T) {
	port := freeLocalPort(t)
	portText := itoa(port)
	profile := `{"transport":"direct","url":"http://#","params":{"listen":"127.0.0.1:` + portText + `"}}`
	start, _ := json.Marshal(map[string]any{"command": "start", "mode": "direct", "profile": json.RawMessage(profile)})
	pr, pw := io.Pipe()
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"control"}, pr, &out, &errOut)
	}()
	if _, err := pw.Write(append(start, '\n')); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for !strings.Contains(out.String(), `"event":"ready"`) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(out.String(), `"event":"ready"`) {
		t.Fatalf("ready event not emitted: %q stderr=%q", out.String(), errOut.String())
	}
	if _, err := pw.Write([]byte(`{"command":"stop"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("control exit code=%d out=%q err=%q", code, out.String(), errOut.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("control did not stop")
	}
	_ = pw.Close()
	if !strings.Contains(out.String(), `"event":"stopped"`) {
		t.Fatalf("missing stopped event: %q", out.String())
	}
	if !strings.Contains(out.String(), `"transport":"direct"`) || !strings.Contains(out.String(), `"egress":"direct"`) {
		t.Fatalf("missing ready details: %q", out.String())
	}
}

func TestControlStartErrorDoesNotLeakSecret(t *testing.T) {
	profile := `{"transport":"unknown","naive_link":"quic://user:supersecret@example.invalid:443"}`
	start, _ := json.Marshal(map[string]any{"command": "start", "mode": "direct", "profile": json.RawMessage(profile)})
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"control"}, strings.NewReader(string(start)+"\n"), &out, &errOut)
	if code == 0 {
		t.Fatalf("expected failure code, out=%q", out.String())
	}
	if !strings.Contains(out.String(), `"event":"error"`) {
		t.Fatalf("expected error event: %q", out.String())
	}
	if strings.Contains(out.String()+errOut.String(), "supersecret") {
		t.Fatalf("secret leaked: out=%q err=%q", out.String(), errOut.String())
	}
}

func TestControlNaiveMissingLink(t *testing.T) {
	profile := `{"transport":"direct","url":"http://#","params":{"listen":"127.0.0.1:1"}}`
	start, _ := json.Marshal(map[string]any{"command": "start", "mode": "naive", "profile": json.RawMessage(profile)})
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"control"}, strings.NewReader(string(start)+"\n"), &out, &errOut)
	if code != 1 {
		t.Fatalf("expected exit 1, got %d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "naive mode requires") {
		t.Fatalf("unexpected error event: %q", out.String())
	}
}

func TestControlNaiveFailClosedWithRealSingBox(t *testing.T) {
	if os.Getenv("OPENFLUX_RELAY_SINGBOX_TEST") != "1" {
		t.Skip("set OPENFLUX_RELAY_SINGBOX_TEST=1 to run with the real sing-box binary")
	}
	port := freeLocalPort(t)
	profile := `{"transport":"direct","url":"http://#","params":{"listen":"127.0.0.1:` + itoa(port) + `"},"naive_link":"quic://user:supersecret@127.0.0.1:4443#x"}`
	start, _ := json.Marshal(map[string]any{"command": "start", "mode": "naive", "profile": json.RawMessage(profile)})
	pr, pw := io.Pipe()
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"control"}, pr, &out, &errOut)
	}()
	if _, err := pw.Write(append(start, '\n')); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 1 {
			t.Fatalf("expected fail-closed exit 1, got %d out=%q err=%q", code, out.String(), errOut.String())
		}
	case <-time.After(25 * time.Second):
		t.Fatal("control naive failure test timed out")
	}
	_ = pw.Close()
	text := out.String() + errOut.String()
	if !strings.Contains(text, "naive egress failed; direct fallback disabled") {
		t.Fatalf("missing fail-closed error: %q", text)
	}
	if strings.Contains(text, `"event":"ready"`) {
		t.Fatalf("must not announce ready: %q", text)
	}
	if strings.Contains(text, "supersecret") {
		t.Fatalf("secret leaked: %q", text)
	}
}

func TestRedactControlText(t *testing.T) {
	got := redactControlText("dial quic://user:supersecret@example.invalid:443 token=abc password=def")
	if strings.Contains(got, "supersecret") || strings.Contains(got, "abc") || strings.Contains(got, "def") {
		t.Fatalf("secret not redacted: %q", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Fatalf("expected redaction marker: %q", got)
	}
}

func TestClientLinkCLI(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"client-link", "--profile", "-"}, strings.NewReader(`{"name":"Дом","transport":"dion","url":"https://example.invalid/room"}`), &out, &errOut)
	if code != 0 {
		t.Fatalf("client-link failed: %d out=%q err=%q", code, out.String(), errOut.String())
	}
	var res struct {
		Available bool   `json:"available"`
		Link      string `json:"link"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.Available || !strings.HasPrefix(res.Link, "openflux://import?data=") {
		t.Fatalf("unexpected client-link result: %v %q", err, out.String())
	}
	out.Reset()
	code = run(context.Background(), []string{"client-link", "--profile", "-"}, strings.NewReader(`{"transport":"bitrix-call","url":"https://example.invalid/call"}`), &out, &errOut)
	if code != 2 {
		t.Fatalf("expected unavailable code 2, got %d out=%q", code, out.String())
	}
	if strings.Contains(out.String(), `"available":true`) {
		t.Fatalf("bitrix-call must not produce client link: %q", out.String())
	}
}
