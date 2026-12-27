package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/wlruscfd/openflux-relay/internal/relay"
)

func runClientLink(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	profileSpec := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--profile":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "client-link: --profile requires FILE or -")
				return 2
			}
			profileSpec = args[i+1]
			i++
		case "-h", "--help":
			fmt.Fprintln(stdout, "usage: openflux-relay client-link --profile FILE|-")
			return 0
		default:
			fmt.Fprintf(stderr, "openflux-relay: unexpected argument %q\n", args[i])
			return 2
		}
	}
	if profileSpec == "" {
		fmt.Fprintln(stderr, "client-link: --profile FILE|- is required")
		return 2
	}
	profile, err := relay.LoadProfile(profileSpec, stdin)
	if err != nil {
		writeClientLink(stdout, relay.ClientLinkResult{Reason: "профиль не прочитан: " + redactError(err)})
		return 1
	}
	res := relay.BuildClientLink(profile)
	writeClientLink(stdout, res)
	if !res.Available {
		return 2
	}
	return 0
}

func writeClientLink(w io.Writer, res relay.ClientLinkResult) {
	_ = json.NewEncoder(w).Encode(res)
}

type controlRequest struct {
	Command             string          `json:"command"`
	Mode                string          `json:"mode,omitempty"`
	AllowDirectFallback bool            `json:"allow_direct_fallback,omitempty"`
	Profile             json.RawMessage `json:"profile,omitempty"`
}

type controlEvent struct {
	Event     string `json:"event"`
	Mode      string `json:"mode,omitempty"`
	Transport string `json:"transport,omitempty"`
	Egress    string `json:"egress,omitempty"`
	Message   string `json:"message,omitempty"`
}

type controlEmitter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (e *controlEmitter) emit(ev controlEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.enc.Encode(ev)
}

type controlLogWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	prefix string
	emit   func(controlEvent)
}

func (w *controlLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		line := string(append([]byte{}, data[:i]...))
		w.buf.Next(i + 1)
		w.flushLine(line)
	}
	return len(p), nil
}

func (w *controlLogWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() > 0 {
		w.flushLine(w.buf.String())
		w.buf.Reset()
	}
}

func (w *controlLogWriter) flushLine(line string) {
	line = strings.TrimRight(line, "\r")
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if w.prefix != "" {
		line = w.prefix + line
	}
	w.emit(controlEvent{Event: "log", Message: redactControlText(line)})
}

func redactControlText(text string) string {
	text = redactError(errors.New(text))
	lines := []string{}
	for _, raw := range strings.Fields(text) {
		lower := strings.ToLower(raw)
		if strings.HasPrefix(lower, "quic://") || strings.HasPrefix(lower, "naive+quic://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
			if strings.Contains(lower, "quic://") || strings.Contains(lower, "naive+quic://") {
				lines = append(lines, raw[:strings.Index(raw, "://")+3]+"[redacted]")
				continue
			}
		}
		lines = append(lines, raw)
	}
	return strings.Join(lines, " ")
}

func runControl(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprintln(stdout, "usage: openflux-relay control (JSON commands on stdin, JSON events on stdout; no secrets in argv)")
			return 0
		}
		fmt.Fprintf(stderr, "openflux-relay: control takes no arguments (secrets are read from stdin): %q\n", a)
		return 2
	}
	dec := json.NewDecoder(bufio.NewReader(stdin))
	enc := json.NewEncoder(stdout)
	emitter := &controlEmitter{enc: enc}
	var first controlRequest
	if err := dec.Decode(&first); err != nil {
		emitter.emit(controlEvent{Event: "error", Message: "control: не удалось прочитать команду запуска из stdin"})
		return 2
	}
	if first.Command != "start" {
		emitter.emit(controlEvent{Event: "error", Message: "control: первая команда должна быть start"})
		return 2
	}
	if len(first.Profile) == 0 {
		emitter.emit(controlEvent{Event: "error", Message: "control: профиль не передан"})
		return 2
	}
	profile, err := relay.ParseProfile(first.Profile)
	if err != nil {
		emitter.emit(controlEvent{Event: "error", Message: "profile: " + redactControlText(err.Error())})
		return 2
	}
	mode := strings.ToLower(strings.TrimSpace(first.Mode))
	naive := false
	switch mode {
	case "", "direct", "pc":
		mode = "direct"
	case "naive":
		naive = true
	default:
		emitter.emit(controlEvent{Event: "error", Message: "control: неизвестный режим выхода"})
		return 2
	}
	trans, transportType, err := relay.BuildExitTransport(profile)
	if err != nil {
		emitter.emit(controlEvent{Event: "error", Message: fmt.Sprintf("transport %s: %v", profile.Transport, err)})
		return 2
	}
	exitMode := "proxy"
	if !naive && profile.Mode != "" {
		exitMode = profile.Mode
	}
	mtu := profile.MTU
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			var req controlRequest
			if err := dec.Decode(&req); err != nil {
				cancel()
				return
			}
			switch strings.ToLower(strings.TrimSpace(req.Command)) {
			case "stop", "quit", "shutdown":
				cancel()
				return
			default:
				emitter.emit(controlEvent{Event: "log", Message: "control: неизвестная команда управления"})
			}
		}
	}()
	outLog := &controlLogWriter{emit: emitter.emit}
	errLog := &controlLogWriter{prefix: "", emit: emitter.emit}
	defer outLog.Flush()
	defer errLog.Flush()
	onReady := func() {
		egress := "direct"
		if naive {
			egress = "naive"
		}
		emitter.emit(controlEvent{Event: "ready", Mode: exitMode, Transport: transportType, Egress: egress})
	}
	if !naive {
		err = relay.RunExit(runCtx, trans, transportType, relay.ExitOptions{
			Mode:       exitMode,
			MTU:        mtu,
			EgressDesc: "direct",
			Out:        outLog,
			OnReady:    onReady,
		})
	} else {
		inline := strings.TrimSpace(profile.NaiveProfileInline)
		if inline == "" {
			inline = strings.TrimSpace(profile.NaiveLink)
		}
		if inline == "" {
			emitter.emit(controlEvent{Event: "error", Message: "naive mode requires --naive-profile FILE|- or naive_link in the profile"})
			return 1
		}
		link, linkErr := relay.ParseNaiveLink([]byte(inline))
		if linkErr != nil {
			emitter.emit(controlEvent{Event: "error", Message: "profile: " + redactControlText(linkErr.Error())})
			return 1
		}
		err = runNaiveCore(runCtx, profile, trans, transportType, mtu, "", link, relay.NaiveOptions{
			Platform:     "auto",
			CheckURL:     "https://example.com/",
			CheckTimeout: 15 * time.Second,
			Progress:     errLog,
		}, first.AllowDirectFallback, outLog, errLog, onReady)
	}
	outLog.Flush()
	errLog.Flush()
	if err != nil {
		emitter.emit(controlEvent{Event: "error", Message: redactControlText(err.Error())})
		return 1
	}
	emitter.emit(controlEvent{Event: "stopped"})
	return 0
}
