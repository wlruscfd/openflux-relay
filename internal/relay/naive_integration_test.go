package relay

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

func TestNaiveEgressRealSingBoxLifecycle(t *testing.T) {
	if os.Getenv("OPENFLUX_RELAY_SINGBOX_TEST") != "1" {
		t.Skip("set OPENFLUX_RELAY_SINGBOX_TEST=1 to run the real sing-box lifecycle test")
	}
	cacheDir := os.Getenv("OPENFLUX_RELAY_SINGBOX_CACHE")
	link := NaiveLink{Server: "127.0.0.1", Port: 4443, Username: "u", Password: "p", ServerName: "localhost", QUIC: true}
	egress, err := StartNaiveEgress(context.Background(), link, NaiveOptions{
		CacheDir:     cacheDir,
		CheckURL:     "",
		ReadyTimeout: 20 * time.Second,
		StopTimeout:  5 * time.Second,
		Progress:     os.Stderr,
	})
	if err != nil {
		t.Fatalf("start naive egress: %v", err)
	}
	workDir := egress.workDir
	if !egress.Alive() {
		t.Fatal("egress should be alive")
	}
	conn, err := net.DialTimeout("tcp", egress.Endpoint(), 2*time.Second)
	if err != nil {
		t.Fatalf("loopback endpoint is not listening: %v", err)
	}
	conn.Close()
	dialCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	tunnelConn, dialErr := egress.DialContext(dialCtx, "tcp", "example.com:80")
	if dialErr == nil {
		_ = tunnelConn.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = tunnelConn.Write([]byte("GET / HTTP/1.0\r\nHost: example.com\r\n\r\n"))
		buf := make([]byte, 1)
		_, readErr := tunnelConn.Read(buf)
		tunnelConn.Close()
		if readErr == nil {
			t.Fatal("dead Naive endpoint returned a response through the tunnel")
		}
	}
	cancel()
	if !egress.Alive() {
		t.Fatal("sing-box process should still be tracked until Stop")
	}
	if err := egress.Stop(); err != nil {
		t.Fatalf("stop naive egress: %v", err)
	}
	if egress.Alive() {
		t.Fatal("egress still alive after Stop")
	}
	if _, err := os.Stat(workDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sing-box secret workdir was not removed: %v", err)
	}
	if conn, err := net.DialTimeout("tcp", egress.Endpoint(), 300*time.Millisecond); err == nil {
		conn.Close()
		t.Fatal("loopback endpoint still accepts connections after Stop")
	}
}
