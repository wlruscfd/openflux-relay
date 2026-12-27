package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/wlruscfd/openflux-relay/internal/openflux/transport"
	"github.com/wlruscfd/openflux-relay/internal/openflux/utils"
	"github.com/wlruscfd/openflux-relay/internal/provision"
	"github.com/wlruscfd/openflux-relay/internal/relay"
	"github.com/wlruscfd/openflux-relay/internal/version"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(parent context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	ctx, stop := signal.NotifyContext(parent, relay.ShutdownSignals()...)
	defer stop()
	switch args[0] {
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	case "version", "-version", "--version":
		fmt.Fprintf(stdout, "openflux-relay %s\n", version.Version)
		return 0
	case "selftest":
		if len(args) > 1 {
			fmt.Fprintln(stderr, "selftest takes no arguments")
			return 2
		}
		if err := relay.RunSelfTest(ctx, stdout); err != nil {
			fmt.Fprintf(stderr, "openflux-relay: selftest failed: %v\n", redactError(err))
			return 1
		}
		return 0
	case "exit":
		return runExitMode(ctx, args[1:], stdin, stdout, stderr, false)
	case "naive":
		return runExitMode(ctx, args[1:], stdin, stdout, stderr, true)
	case "singbox":
		return runSingbox(ctx, args[1:], stdout, stderr)
	case "provision":
		return provision.RunCLI(ctx, args[1:], stdin, stdout, stderr)
	case "client-link":
		return runClientLink(args[1:], stdin, stdout, stderr)
	case "control":
		return runControl(ctx, args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "openflux-relay: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprintf(w, `openflux-relay %s

Usage:
  openflux-relay exit --profile FILE|- [--mode proxy|raw] [--mtu N] [--local-ip IP] [--debug]
  openflux-relay naive --profile FILE|- --naive-profile FILE|- [--allow-direct-fallback] [options]
  openflux-relay singbox install|status|path [--platform auto] [--cache-dir DIR] [--json]
  openflux-relay provision [options]
  openflux-relay client-link --profile FILE|-
  openflux-relay control
  openflux-relay selftest
  openflux-relay version

Profiles and links contain credentials and must come from a protected file (chmod 600) or stdin ('-').
Inline links/JSON in arguments are rejected. Naive mode uses a separately downloaded pinned sing-box
with libcronet and never falls back to direct egress without explicit --allow-direct-fallback.
`, version.Version)
}

type exitFlags struct {
	profile       string
	naiveProfile  string
	mode          string
	mtu           int
	localIP       string
	debug         bool
	allowFallback bool
	checkURL      string
	checkTimeout  time.Duration
	cacheDir      string
	platform      string
	forceDownload bool
}

func parseExitFlags(name string, args []string, stderr io.Writer, naive bool) (exitFlags, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var f exitFlags
	fs.StringVar(&f.profile, "profile", "", "transport profile file or '-' for stdin (never inline)")
	fs.StringVar(&f.mode, "mode", "", "exit mode: proxy (l4, no admin) or raw (platform raw socket; default proxy)")
	fs.IntVar(&f.mtu, "mtu", 0, "optional tunnel MTU override")
	fs.StringVar(&f.localIP, "local-ip", "", "raw mode local egress IP (Linux)")
	fs.BoolVar(&f.debug, "debug", false, "enable verbose transport/tunnel logging")
	if naive {
		fs.StringVar(&f.naiveProfile, "naive-profile", "", "Naive+QUIC link profile file or '-' for stdin (never inline)")
		fs.BoolVar(&f.allowFallback, "allow-direct-fallback", false, "explicitly allow direct PC egress if sing-box/Naive fails")
		fs.StringVar(&f.checkURL, "naive-check-url", "https://example.com/", "HTTPS URL checked through Naive egress at start; empty disables")
		fs.DurationVar(&f.checkTimeout, "naive-check-timeout", 15*time.Second, "timeout for the startup HTTPS check")
		fs.StringVar(&f.cacheDir, "naive-cache-dir", "", "sing-box cache directory (default: user cache)")
		fs.StringVar(&f.platform, "naive-platform", "auto", "sing-box platform asset (default: current)")
		fs.BoolVar(&f.forceDownload, "force-download", false, "redownload/replace cached sing-box")
	}
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	if fs.NArg() != 0 {
		return f, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if err := relay.ValidateSecretSource(f.profile); err != nil {
		return f, fmt.Errorf("--profile: %w", err)
	}
	if naive && f.naiveProfile != "" {
		if err := relay.ValidateSecretSource(f.naiveProfile); err != nil {
			return f, fmt.Errorf("--naive-profile: %w", err)
		}
		if f.profile == "-" && f.naiveProfile == "-" {
			return f, errors.New("only one profile can be read from stdin")
		}
	}
	if naive && f.mode == "raw" {
		return f, errors.New("naive mode supports only --mode proxy (l4) so exit traffic always goes through sing-box")
	}
	return f, nil
}

func runExitMode(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, naive bool) int {
	name := "exit"
	if naive {
		name = "naive"
	}
	f, err := parseExitFlags(name, args, stderr, naive)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
		return 2
	}
	if f.debug {
		utils.SetVerbose(true)
	}
	profile, err := relay.LoadProfile(f.profile, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "openflux-relay: profile: %v\n", redactError(err))
		return 2
	}
	mode := f.mode
	if mode == "" {
		mode = profile.Mode
	}
	if mode == "" {
		mode = "proxy"
	}
	if naive && mode != "proxy" {
		fmt.Fprintln(stderr, "openflux-relay: naive mode supports only proxy/l4 exit mode")
		return 2
	}
	trans, transportType, err := relay.BuildExitTransport(profile)
	if err != nil {
		fmt.Fprintf(stderr, "openflux-relay: transport %s: %v\n", profile.Transport, redactError(err))
		return 2
	}
	mtu := f.mtu
	if mtu == 0 {
		mtu = profile.MTU
	}
	if !naive {
		err := relay.RunExit(ctx, trans, transportType, relay.ExitOptions{
			Mode:       mode,
			MTU:        mtu,
			LocalIP:    f.localIP,
			EgressDesc: "direct",
			Out:        stdout,
		})
		if err != nil {
			fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
			return 1
		}
		return 0
	}
	if err := runNaive(ctx, f, profile, trans, transportType, mtu, stdin, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
		return 1
	}
	return 0
}

func runNaive(ctx context.Context, f exitFlags, profile relay.Profile, trans transport.Transport, transportType string, mtu int, stdin io.Reader, stdout, stderr io.Writer) error {
	link, err := loadNaiveLink(f, profile, stdin)
	if err != nil {
		return err
	}
	return runNaiveCore(ctx, profile, trans, transportType, mtu, f.localIP, link, relay.NaiveOptions{
		Platform:      f.platform,
		CacheDir:      f.cacheDir,
		CheckURL:      f.checkURL,
		CheckTimeout:  f.checkTimeout,
		Progress:      stderr,
		ForceDownload: f.forceDownload,
	}, f.allowFallback, stdout, stderr, nil)
}

func runNaiveCore(ctx context.Context, profile relay.Profile, trans transport.Transport, transportType string, mtu int, localIP string, link relay.NaiveLink, naiveOpts relay.NaiveOptions, allowFallback bool, stdout, stderr io.Writer, onReady func()) error {
	egress, err := relay.StartNaiveEgress(ctx, link, naiveOpts)
	if err != nil {
		if allowFallback {
			fmt.Fprintf(stderr, "openflux-relay: WARNING: Naive egress failed (%v); explicit --allow-direct-fallback is set, using direct PC egress\n", redactError(err))
			return relay.RunExit(ctx, trans, transportType, relay.ExitOptions{
				Mode:       "proxy",
				MTU:        mtu,
				LocalIP:    localIP,
				EgressDesc: "direct-fallback(explicit)",
				Out:        stdout,
				OnReady:    onReady,
			})
		}
		return fmt.Errorf("naive egress failed; direct fallback disabled: %w", err)
	}
	exitCtx, cancelExit := context.WithCancel(ctx)
	defer cancelExit()
	var abortMu sync.Mutex
	var abortErr error
	go func() {
		select {
		case <-egress.Done():
			if ctx.Err() != nil {
				return
			}
			if allowFallback {
				fmt.Fprintln(stderr, "openflux-relay: WARNING: sing-box egress exited unexpectedly; explicit --allow-direct-fallback keeps direct PC egress active")
				return
			}
			abortMu.Lock()
			abortErr = fmt.Errorf("sing-box egress exited unexpectedly; direct fallback disabled: %v", egress.WaitError())
			abortMu.Unlock()
			cancelExit()
		case <-exitCtx.Done():
		}
	}()
	dialer := func(c context.Context, network, addr string) (net.Conn, error) {
		if egress.Alive() {
			conn, err := egress.DialContext(c, network, addr)
			if err == nil {
				return conn, nil
			}
			if !allowFallback {
				return nil, err
			}
		} else if !allowFallback {
			return nil, errors.New("sing-box egress stopped; direct fallback disabled")
		}
		d := net.Dialer{Timeout: 10 * time.Second}
		return d.DialContext(c, network, addr)
	}
	desc := fmt.Sprintf("naive-loopback(sing-box %s @%s)", egress.Install().Version, egress.Endpoint())
	runErr := relay.RunExit(exitCtx, trans, transportType, relay.ExitOptions{
		Mode:         "proxy",
		MTU:          mtu,
		LocalIP:      localIP,
		EgressDesc:   desc,
		EgressDialer: dialer,
		Out:          stdout,
		OnReady:      onReady,
	})
	stopErr := egress.Stop()
	abortMu.Lock()
	ae := abortErr
	abortMu.Unlock()
	if ae != nil {
		return ae
	}
	if runErr != nil {
		return runErr
	}
	if stopErr != nil {
		return fmt.Errorf("stop sing-box egress: %w", stopErr)
	}
	return nil
}

func loadNaiveLink(f exitFlags, profile relay.Profile, stdin io.Reader) (relay.NaiveLink, error) {
	if f.naiveProfile != "" {
		return relay.LoadNaiveLink(f.naiveProfile, stdin)
	}
	if strings.TrimSpace(profile.NaiveProfileInline) != "" {
		return relay.ParseNaiveLink([]byte(profile.NaiveProfileInline))
	}
	return relay.NaiveLink{}, errors.New("naive mode requires --naive-profile FILE|- or naive_link in the profile")
}

func runSingbox(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: openflux-relay singbox install|status|path [options]")
		return 2
	}
	action := args[0]
	fs := flag.NewFlagSet("singbox "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	platform := fs.String("platform", "auto", "platform asset")
	cacheDir := fs.String("cache-dir", "", "cache directory")
	force := fs.Bool("force", false, "redownload")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "openflux-relay: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if action == "path" {
		install, err := relay.InstallSingBox(ctx, relay.SingBoxOptions{Platform: *platform, CacheDir: *cacheDir})
		if err != nil {
			fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
			return 1
		}
		fmt.Fprintln(stdout, install.BinaryPath)
		return 0
	}
	if action != "install" && action != "status" {
		fmt.Fprintf(stderr, "openflux-relay: unknown singbox action %q\n", action)
		return 2
	}
	if action == "status" {
		install, cached, err := relay.StatusSingBox(relay.SingBoxOptions{Platform: *platform, CacheDir: *cacheDir})
		if err != nil {
			fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
			return 2
		}
		if !cached {
			if *jsonOut {
				_ = json.NewEncoder(stdout).Encode(map[string]interface{}{"installed": false, "platform": relay.NormalizePlatform(*platform)})
			} else {
				fmt.Fprintf(stdout, "sing-box: not installed for %s\n", relay.NormalizePlatform(*platform))
			}
			return 1
		}
		if err := relay.VerifySingBoxBinary(ctx, install); err != nil {
			fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
			return 1
		}
		return printSingBoxInstall(stdout, install, *jsonOut)
	}
	opts := relay.SingBoxOptions{Platform: *platform, CacheDir: *cacheDir, Force: *force, Progress: stderr}
	install, err := relay.InstallSingBox(ctx, opts)
	if err != nil {
		fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
		return 1
	}
	if err := relay.VerifySingBoxBinary(ctx, install); err != nil {
		fmt.Fprintf(stderr, "openflux-relay: %v\n", redactError(err))
		return 1
	}
	return printSingBoxInstall(stdout, install, *jsonOut)
}

func printSingBoxInstall(stdout io.Writer, install relay.SingBoxInstall, jsonOut bool) int {
	if jsonOut {
		_ = json.NewEncoder(stdout).Encode(install)
		return 0
	}
	fmt.Fprintf(stdout, "sing-box %s %s\n", install.Version, install.Platform)
	fmt.Fprintf(stdout, "binary: %s\n", install.BinaryPath)
	fmt.Fprintf(stdout, "libcronet: %s\n", install.LibCronetPath)
	fmt.Fprintf(stdout, "archive_sha256: %s\n", install.ArchiveSHA256)
	fmt.Fprintf(stdout, "binary_sha256: %s\n", install.BinarySHA256)
	fmt.Fprintf(stdout, "cached: %v\n", install.Cached)
	return 0
}

func redactError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	markers := []string{"password=", "token=", "secret="}
	for _, marker := range markers {
		lower := strings.ToLower(msg)
		pos := 0
		var out strings.Builder
		for {
			idx := strings.Index(lower[pos:], marker)
			if idx < 0 {
				out.WriteString(msg[pos:])
				break
			}
			abs := pos + idx
			start := abs + len(marker)
			end := start
			for end < len(msg) && msg[end] != ' ' && msg[end] != '&' && msg[end] != '\n' && msg[end] != '\r' {
				end++
			}
			out.WriteString(msg[pos:start])
			out.WriteString("[redacted]")
			pos = end
		}
		msg = out.String()
	}
	return msg
}
