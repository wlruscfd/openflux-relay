package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/wlruscfd/openflux-relay/internal/openflux/nodetunnel"
	"github.com/wlruscfd/openflux-relay/internal/openflux/transport"
)

type loopLink struct {
	peer     *loopLink
	out      chan []byte
	stop     chan struct{}
	mu       sync.Mutex
	cb       func([]byte)
	stopOnce sync.Once
}

func newLoopLinkPair() (*loopLink, *loopLink) {
	a := &loopLink{out: make(chan []byte, 256), stop: make(chan struct{})}
	b := &loopLink{out: make(chan []byte, 256), stop: make(chan struct{})}
	a.peer = b
	b.peer = a
	go a.pump()
	go b.pump()
	return a, b
}

func (l *loopLink) pump() {
	for {
		select {
		case data := <-l.out:
			l.peer.mu.Lock()
			cb := l.peer.cb
			l.peer.mu.Unlock()
			if cb != nil {
				cb(data)
			}
		case <-l.stop:
			return
		}
	}
}

func (l *loopLink) Start() error { return nil }
func (l *loopLink) Stop() error {
	l.stopOnce.Do(func() { close(l.stop) })
	return nil
}
func (l *loopLink) IsConnected() bool               { return true }
func (l *loopLink) Stats() transport.TransportStats { return transport.TransportStats{} }
func (l *loopLink) Send(data []byte) error {
	if data == nil {
		return errors.New("nil packet")
	}
	cp := append([]byte(nil), data...)
	select {
	case <-l.stop:
		return errors.New("link stopped")
	case l.out <- cp:
		return nil
	}
}
func (l *loopLink) Receive(cb func([]byte)) {
	l.mu.Lock()
	l.cb = cb
	l.mu.Unlock()
}

func localTestAddresses() ([]string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var preferred, other []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		name := strings.ToLower(iface.Name)
		virtual := strings.Contains(name, "tun") || strings.Contains(name, "vpn") || strings.Contains(name, "wintun") || strings.Contains(name, "antinet")
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
				continue
			}
			if virtual {
				other = append(other, ip.String())
			} else {
				preferred = append(preferred, ip.String())
			}
		}
	}
	out := append(preferred, other...)
	if len(out) == 0 {
		return nil, errors.New("no non-loopback IPv4 interface address is available for the exit selftest")
	}
	return out, nil
}

func RunSelfTest(ctx context.Context, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	addrs, err := localTestAddresses()
	if err != nil {
		return err
	}
	testIP := addrs[0]
	echoLn, err := net.Listen("tcp", net.JoinHostPort(testIP, "0"))
	if err != nil {
		return fmt.Errorf("selftest echo listen on local non-loopback address: %w", err)
	}
	defer echoLn.Close()
	echoDone := make(chan error, 1)
	go func() {
		conn, err := echoLn.Accept()
		if err != nil {
			echoDone <- err
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
		echoDone <- nil
	}()

	exitSide, clientSide := newLoopLinkPair()
	exitCtx, cancelExit := context.WithCancel(ctx)
	defer cancelExit()
	ready := make(chan struct{})
	exitDone := make(chan error, 1)
	go func() {
		exitDone <- RunExit(exitCtx, exitSide, "selftest", ExitOptions{
			Mode:       "proxy",
			EgressDesc: "direct-local-address",
			Out:        out,
			OnReady:    func() { close(ready) },
		})
	}()
	select {
	case <-ready:
	case err := <-exitDone:
		return fmt.Errorf("selftest exit stopped before ready: %v", err)
	case <-time.After(10 * time.Second):
		return errors.New("selftest exit start timeout")
	}
	fmt.Fprintf(out, "selftest: using local non-loopback target %s (gVisor loopback martian restriction preserved)\n", echoLn.Addr().String())
	clientTun := nodetunnel.NewTCPTunnelMode(clientSide, false, nodetunnel.ExitModeRaw)
	dialCh := make(chan struct {
		conn net.Conn
		err  error
	}, 1)
	go func() {
		c, err := clientTun.DialTCP(echoLn.Addr().String())
		dialCh <- struct {
			conn net.Conn
			err  error
		}{c, err}
	}()
	var conn net.Conn
	select {
	case res := <-dialCh:
		if res.err != nil {
			clientTun.Close()
			cancelExit()
			return fmt.Errorf("selftest dial through exit: %w", res.err)
		}
		conn = res.conn
	case <-time.After(8 * time.Second):
		clientTun.Close()
		cancelExit()
		return errors.New("selftest dial through exit timed out")
	case <-ctx.Done():
		clientTun.Close()
		cancelExit()
		return fmt.Errorf("selftest stopped: %w", ctx.Err())
	}
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	payload := []byte("openflux-relay-selftest-ok")
	if _, err := conn.Write(payload); err != nil {
		conn.Close()
		clientTun.Close()
		cancelExit()
		return fmt.Errorf("selftest write: %w", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		conn.Close()
		clientTun.Close()
		cancelExit()
		return fmt.Errorf("selftest read: %w", err)
	}
	conn.Close()
	clientTun.Close()
	_ = clientSide.Stop()
	if string(got) != string(payload) {
		cancelExit()
		return errors.New("selftest echo mismatch")
	}
	cancelExit()
	select {
	case err := <-exitDone:
		if err != nil {
			return fmt.Errorf("selftest exit run: %w", err)
		}
	case <-time.After(5 * time.Second):
		return errors.New("selftest exit did not stop")
	}
	select {
	case err := <-echoDone:
		if err != nil {
			return fmt.Errorf("selftest echo server: %w", err)
		}
	case <-time.After(2 * time.Second):
	}
	fmt.Fprintln(out, "selftest: local non-loopback exit relay PASS")
	return nil
}
