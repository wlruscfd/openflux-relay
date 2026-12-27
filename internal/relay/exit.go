package relay

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"sync"

	"github.com/wlruscfd/openflux-relay/internal/openflux/nodetunnel"
	"github.com/wlruscfd/openflux-relay/internal/openflux/transport"
)

type ExitOptions struct {
	Mode         string
	MTU          int
	LocalIP      string
	EgressDesc   string
	EgressDialer func(ctx context.Context, network, addr string) (net.Conn, error)
	Out          io.Writer
	OnReady      func()
}

type deferredReceiveTransport struct {
	inner transport.Transport
	mu    sync.Mutex
	cb    func([]byte)
}

func (t *deferredReceiveTransport) Receive(cb func([]byte)) {
	t.mu.Lock()
	t.cb = cb
	t.mu.Unlock()
}

func (t *deferredReceiveTransport) Activate() {
	t.mu.Lock()
	cb := t.cb
	t.mu.Unlock()
	if cb != nil {
		t.inner.Receive(cb)
	}
}

func (t *deferredReceiveTransport) Start() error                    { return t.inner.Start() }
func (t *deferredReceiveTransport) Stop() error                     { return t.inner.Stop() }
func (t *deferredReceiveTransport) Send(data []byte) error          { return t.inner.Send(data) }
func (t *deferredReceiveTransport) IsConnected() bool               { return t.inner.IsConnected() }
func (t *deferredReceiveTransport) Stats() transport.TransportStats { return t.inner.Stats() }

func RunExit(ctx context.Context, trans transport.Transport, transportType string, opts ExitOptions) error {
	if opts.Out == nil {
		opts.Out = os.Stderr
	}
	exitMode, err := nodetunnel.ParseExitMode(opts.Mode)
	if err != nil {
		return err
	}
	if opts.LocalIP != "" {
		nodetunnel.SetLocalIP(opts.LocalIP)
	}
	transport.SetEventCallback(trans, func(code, detail string) {
		fmt.Fprintf(opts.Out, "openflux-relay: transport %s event=%s\n", transportType, code)
	})
	if err := trans.Start(); err != nil {
		return fmt.Errorf("start transport %s: %w", transportType, err)
	}
	wrapped := &deferredReceiveTransport{inner: trans}
	tun := nodetunnel.NewTCPTunnelMode(wrapped, true, exitMode)
	tun.TuneFor(transportType)
	if opts.MTU > 0 {
		tun.SetMTU(uint32(opts.MTU))
	}
	if opts.EgressDialer != nil {
		tun.SetOutboundDialer(opts.EgressDialer)
	}
	wrapped.Activate()
	actual := tun.ExitMode()
	egress := opts.EgressDesc
	if egress == "" {
		egress = "direct"
	}
	fmt.Fprintf(opts.Out, "openflux-relay: exit ready transport=%s mode=%s egress=%s\n", transportType, actual.String(), egress)
	if actual == nodetunnel.ExitModeProxy {
		fmt.Fprintf(opts.Out, "openflux-relay: l4 relay active on PC network\n")
	} else if runtime.GOOS == "linux" {
		fmt.Fprintln(opts.Out, "openflux-relay: raw exit mode active; ensure kernel RST suppression rule is configured")
	}
	if opts.OnReady != nil {
		opts.OnReady()
	}
	<-ctx.Done()
	_ = trans.Stop()
	tun.Close()
	return nil
}
