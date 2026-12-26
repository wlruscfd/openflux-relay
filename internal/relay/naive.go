package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type NaiveOptions struct {
	Platform      string
	CacheDir      string
	LocalPort     int
	CheckURL      string
	CheckTimeout  time.Duration
	ReadyTimeout  time.Duration
	StopTimeout   time.Duration
	Progress      io.Writer
	ForceDownload bool
	HTTPClient    *http.Client
}

type NaiveEgress struct {
	link       NaiveLink
	install    SingBoxInstall
	workDir    string
	configPath string
	endpoint   string
	cmd        *exec.Cmd
	alive      atomic.Bool
	stopping   atomic.Bool
	done       chan struct{}
	waitErr    error
	waitMu     sync.Mutex
	logs       *cappedBuffer
	redactor   *strings.Replacer
	stopOnce   sync.Once
	stopErr    error
	stopTime   time.Duration
}

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func newCappedBuffer(max int) *cappedBuffer {
	return &cappedBuffer{max: max}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() < b.max {
		remain := b.max - b.buf.Len()
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type naiveConfig struct {
	Log       naiveLog        `json:"log"`
	Inbounds  []naiveInbound  `json:"inbounds"`
	Outbounds []naiveOutbound `json:"outbounds"`
	Route     naiveRoute      `json:"route"`
}

type naiveLog struct {
	Level string `json:"level"`
}

type naiveInbound struct {
	Type       string `json:"type"`
	Tag        string `json:"tag"`
	Listen     string `json:"listen"`
	ListenPort int    `json:"listen_port"`
}

type naiveOutbound struct {
	Type       string   `json:"type"`
	Tag        string   `json:"tag"`
	Server     string   `json:"server"`
	ServerPort int      `json:"server_port"`
	Username   string   `json:"username"`
	Password   string   `json:"password"`
	QUIC       bool     `json:"quic"`
	TLS        naiveTLS `json:"tls"`
}

type naiveTLS struct {
	Enabled    bool   `json:"enabled"`
	ServerName string `json:"server_name"`
}

type naiveRoute struct {
	Final string `json:"final"`
}

func buildNaiveConfig(link NaiveLink, localPort int) ([]byte, error) {
	cfg := naiveConfig{
		Log: naiveLog{Level: "error"},
		Inbounds: []naiveInbound{{
			Type:       "socks",
			Tag:        "socks-in",
			Listen:     "127.0.0.1",
			ListenPort: localPort,
		}},
		Outbounds: []naiveOutbound{{
			Type:       "naive",
			Tag:        "naive-out",
			Server:     link.Server,
			ServerPort: link.Port,
			Username:   link.Username,
			Password:   link.Password,
			QUIC:       link.QUIC,
			TLS: naiveTLS{
				Enabled:    true,
				ServerName: link.ServerName,
			},
		}},
		Route: naiveRoute{Final: "naive-out"},
	}
	return json.MarshalIndent(cfg, "", "  ")
}

func makeRedactor(link NaiveLink) *strings.Replacer {
	replacements := []string{}
	vals := []string{link.Password, link.Username, url.QueryEscape(link.Password), url.QueryEscape(link.Username)}
	for _, v := range vals {
		if v != "" {
			replacements = append(replacements, v, "[redacted]")
		}
	}
	return strings.NewReplacer(replacements...)
}

func redactedError(err error, redactor *strings.Replacer) string {
	msg := err.Error()
	if redactor != nil {
		msg = redactor.Replace(msg)
	}
	if len(msg) > 500 {
		msg = msg[:500] + "..."
	}
	return msg
}

func StartNaiveEgress(ctx context.Context, link NaiveLink, opts NaiveOptions) (*NaiveEgress, error) {
	install, err := InstallSingBox(ctx, SingBoxOptions{
		Platform:   opts.Platform,
		CacheDir:   opts.CacheDir,
		Force:      opts.ForceDownload,
		HTTPClient: opts.HTTPClient,
		Progress:   opts.Progress,
	})
	if err != nil {
		return nil, err
	}
	if err := VerifySingBoxBinary(ctx, install); err != nil {
		return nil, err
	}
	readyTimeout := opts.ReadyTimeout
	if readyTimeout <= 0 {
		readyTimeout = 20 * time.Second
	}
	stopTimeout := opts.StopTimeout
	if stopTimeout <= 0 {
		stopTimeout = 5 * time.Second
	}
	redactor := makeRedactor(link)
	port := opts.LocalPort
	if port == 0 {
		var err error
		port, err = chooseLoopbackPort()
		if err != nil {
			return nil, err
		}
	}
	workDir, err := os.MkdirTemp("", "openflux-relay-naive-*")
	if err != nil {
		return nil, fmt.Errorf("create sing-box work directory: %w", err)
	}
	if err := os.Chmod(workDir, 0o700); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("protect sing-box work directory: %w", err)
	}
	configBytes, err := buildNaiveConfig(link, port)
	if err != nil {
		_ = os.RemoveAll(workDir)
		return nil, err
	}
	configPath := filepath.Join(workDir, "config.json")
	if err := os.WriteFile(configPath, configBytes, 0o600); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("write sing-box config: %w", err)
	}
	if err := checkSingBoxConfig(ctx, install, configPath, redactor); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, err
	}
	logs := newCappedBuffer(16 << 10)
	e := &NaiveEgress{
		link:       link,
		install:    install,
		workDir:    workDir,
		configPath: configPath,
		endpoint:   fmt.Sprintf("127.0.0.1:%d", port),
		done:       make(chan struct{}),
		logs:       logs,
		redactor:   redactor,
		stopTime:   stopTimeout,
	}
	cmd := exec.Command(install.BinaryPath, "run", "-c", configPath)
	cmd.Dir = install.Dir
	cmd.Stdin = nil
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("start sing-box: %s", redactedError(err, redactor))
	}
	e.cmd = cmd
	e.alive.Store(true)
	go func() {
		err := cmd.Wait()
		e.waitMu.Lock()
		e.waitErr = err
		e.waitMu.Unlock()
		e.alive.Store(false)
		close(e.done)
	}()
	if err := e.waitReady(ctx, readyTimeout); err != nil {
		_ = e.Stop()
		return nil, err
	}
	if strings.TrimSpace(opts.CheckURL) != "" {
		timeout := opts.CheckTimeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		if err := e.checkHTTPS(ctx, opts.CheckURL, timeout); err != nil {
			_ = e.Stop()
			return nil, err
		}
	}
	return e, nil
}

func chooseLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate loopback port: %w", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("allocate loopback port: unexpected address type")
	}
	return addr.Port, nil
}

func checkSingBoxConfig(ctx context.Context, install SingBoxInstall, configPath string, redactor *strings.Replacer) error {
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, install.BinaryPath, "check", "-c", configPath)
	cmd.Dir = install.Dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if redactor != nil {
			msg = redactor.Replace(msg)
		}
		if len(msg) > 400 {
			msg = msg[:400] + "..."
		}
		if msg != "" {
			return fmt.Errorf("sing-box config check failed: %w: %s", err, msg)
		}
		return fmt.Errorf("sing-box config check failed: %w", err)
	}
	return nil
}

func (e *NaiveEgress) waitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		select {
		case <-e.done:
			return fmt.Errorf("sing-box exited before local endpoint became ready: %s", e.sanitizedLogs())
		case <-ctx.Done():
			return fmt.Errorf("waiting for sing-box loopback endpoint: %w", ctx.Err())
		default:
		}
		conn, err := net.DialTimeout("tcp", e.endpoint, 250*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("sing-box local endpoint did not start listening: %s", e.sanitizedLogs())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (e *NaiveEgress) sanitizedLogs() string {
	text := strings.TrimSpace(e.logs.String())
	if e.redactor != nil {
		text = e.redactor.Replace(text)
	}
	text = strings.ReplaceAll(text, "\r", "")
	lines := strings.Split(text, "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	text = strings.Join(lines, " | ")
	if len(text) > 500 {
		text = text[:500] + "..."
	}
	if text == "" {
		return "no sing-box output"
	}
	return text
}

func (e *NaiveEgress) checkHTTPS(ctx context.Context, target string, timeout time.Duration) error {
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           e.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: timeout}
	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, target, nil)
	if err != nil {
		return errors.New("invalid naive check URL")
	}
	req.Header.Set("User-Agent", "openflux-relay-check")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("naive egress HTTPS check failed: %s", redactedError(err, e.redactor))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return fmt.Errorf("naive egress HTTPS check returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (e *NaiveEgress) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, errors.New("naive egress supports TCP only")
	}
	if !e.alive.Load() {
		return nil, errors.New("sing-box egress is not running")
	}
	d := net.Dialer{}
	conn, err := d.DialContext(ctx, "tcp", e.endpoint)
	if err != nil {
		return nil, fmt.Errorf("dial sing-box loopback endpoint: %w", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	if err := socks5Connect(conn, addr); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	if !e.alive.Load() {
		conn.Close()
		return nil, errors.New("sing-box egress is not running")
	}
	return conn, nil
}

func (e *NaiveEgress) Endpoint() string {
	return e.endpoint
}

func (e *NaiveEgress) Install() SingBoxInstall {
	return e.install
}

func (e *NaiveEgress) Alive() bool {
	return e.alive.Load()
}

func (e *NaiveEgress) Done() <-chan struct{} {
	return e.done
}

func (e *NaiveEgress) WaitError() error {
	e.waitMu.Lock()
	defer e.waitMu.Unlock()
	return e.waitErr
}

func (e *NaiveEgress) Stop() error {
	e.stopOnce.Do(func() {
		e.stopping.Store(true)
		e.stopErr = e.stopLocked()
	})
	return e.stopErr
}

func (e *NaiveEgress) stopLocked() error {
	var stopErr error
	if e.cmd != nil && e.cmd.Process != nil {
		if e.alive.Load() {
			select {
			case <-e.done:
			default:
				_ = terminateProcess(e.cmd.Process)
				wait := e.stopTime
				if wait <= 0 {
					wait = 5 * time.Second
				}
				select {
				case <-e.done:
				case <-time.After(wait):
					_ = e.cmd.Process.Kill()
					select {
					case <-e.done:
					case <-time.After(2 * time.Second):
						stopErr = errors.New("sing-box process did not stop after kill")
					}
				}
			}
		}
	}
	if stopErr == nil && e.endpoint != "" {
		closed := false
		for i := 0; i < 20; i++ {
			conn, err := net.DialTimeout("tcp", e.endpoint, 100*time.Millisecond)
			if err != nil {
				closed = true
				break
			}
			conn.Close()
			time.Sleep(100 * time.Millisecond)
		}
		if !closed {
			stopErr = errors.New("sing-box loopback endpoint is still listening after stop")
		}
	}
	if e.workDir != "" {
		if err := os.RemoveAll(e.workDir); err != nil && stopErr == nil {
			stopErr = fmt.Errorf("remove sing-box work directory: %w", err)
		}
	}
	return stopErr
}
