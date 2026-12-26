package provision

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func RunCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cfg := &Config{}
	fs := flag.NewFlagSet("provision", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var doPlan, doApply, doRollback, doVerify bool
	var passwordFile string
	fs.BoolVar(&doPlan, "plan", false, "run preflight/dry-run plan")
	fs.BoolVar(&doApply, "apply", false, "apply planned configuration")
	fs.BoolVar(&doRollback, "rollback", false, "restore previous server state")
	fs.BoolVar(&doVerify, "verify", false, "verify HTTPS TLS, authorized Naive+QUIC and invalid auth rejection")
	fs.StringVar(&cfg.Domain, "domain", "", "owner domain")
	fs.StringVar(&cfg.ServerAddr, "server", "", "SSH server address (host or host:port)")
	fs.StringVar(&cfg.SSHUser, "ssh-user", "", "SSH user (default root)")
	fs.StringVar(&cfg.SSHKeyPath, "ssh-key", "", "SSH private key file path")
	fs.IntVar(&cfg.SSHPort, "ssh-port", 0, "SSH port (default 22)")
	fs.StringVar(&cfg.KnownHostsPath, "known-hosts", "", "known_hosts file for strict host key verification")
	fs.StringVar(&cfg.SiteRoot, "site-root", "", "remote static site root")
	fs.StringVar(&cfg.Upstream, "upstream", "", "optional normal-site reverse proxy upstream")
	fs.StringVar(&cfg.StateDir, "state-dir", "", "local state directory")
	fs.StringVar(&cfg.SingBoxURL, "sing-box-url", "", "override pinned sing-box archive URL")
	fs.StringVar(&cfg.SingBoxSHA256, "sing-box-sha256", "", "override pinned sing-box archive SHA-256")
	fs.StringVar(&cfg.Listen443, "listen-443", "", "public TCP listen address (default :443)")
	fs.IntVar(&cfg.QUICPort, "quic-port", 0, "public UDP/QUIC port (default 443)")
	fs.BoolVar(&cfg.DryRun, "dry-run", false, "do not change remote server")
	fs.StringVar(&cfg.TLSCertPath, "tls-cert", "", "existing remote TLS certificate path")
	fs.StringVar(&cfg.TLSKeyPath, "tls-key", "", "existing remote TLS key path")
	fs.StringVar(&cfg.TLSRootCAs, "tls-roots", "", "custom CA file for local verification fixtures")
	fs.StringVar(&cfg.NaiveUsername, "naive-user", "", "Naive username override")
	fs.StringVar(&passwordFile, "naive-password-file", "", "file containing Naive password (never pass secrets in argv)")
	fs.StringVar(&cfg.CaddyMode, "caddy-mode", "", "caddy mode: auto, clean or existing")
	fs.StringVar(&cfg.CaddyfilePath, "caddyfile", "", "existing Caddyfile path for shared Caddy mode")
	fs.StringVar(&cfg.CaddyService, "caddy-service", "", "existing Caddy systemd service for shared Caddy mode")
	fs.BoolVar(&doVerify, "verify-only", false, "alias for --verify")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, err)
		return 2
	}
	if passwordFile != "" {
		data, err := os.ReadFile(passwordFile)
		if err != nil {
			fmt.Fprintln(stderr, "read password file:", err)
			return 2
		}
		cfg.NaivePassword = strings.TrimRight(string(data), "\r\n")
	}
	if cfg.NaivePassword == "" && strings.Contains(strings.Join(args, " "), "--naive-password ") {
		fmt.Fprintln(stderr, "secrets in argv are not supported; use --naive-password-file")
		return 2
	}
	actions := 0
	for _, b := range []bool{doPlan, doApply, doRollback, doVerify} {
		if b {
			actions++
		}
	}
	if actions == 0 {
		doPlan = true
	}
	if actions > 1 {
		fmt.Fprintln(stderr, "choose exactly one of --plan, --apply, --rollback, --verify")
		return 2
	}
	writeJSON := func(v any) {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
	}
	if doPlan {
		p, err := Plan(ctx, cfg)
		if p != nil {
			writeJSON(p)
		}
		if err != nil {
			fmt.Fprintln(stderr, "plan:", err)
			return 1
		}
		if !p.Ready {
			return 2
		}
		return 0
	}
	if doApply {
		p, err := Plan(ctx, cfg)
		if err != nil {
			if p != nil {
				writeJSON(p)
			}
			fmt.Fprintln(stderr, "plan:", err)
			return 1
		}
		if !p.Ready {
			writeJSON(p)
			fmt.Fprintln(stderr, "preflight is not ready; refusing to apply")
			return 2
		}
		res, err := Apply(ctx, cfg, p)
		if res != nil {
			writeJSON(res)
		}
		if err != nil {
			fmt.Fprintln(stderr, "apply:", err)
			return 1
		}
		return 0
	}
	if doRollback {
		res, err := Rollback(ctx, cfg)
		if res != nil {
			writeJSON(res)
		}
		if err != nil {
			fmt.Fprintln(stderr, "rollback:", err)
			return 1
		}
		return 0
	}
	vres, err := Verify(ctx, cfg)
	if vres != nil {
		writeJSON(vres)
	}
	if err != nil {
		fmt.Fprintln(stderr, "verify:", err)
		return 1
	}
	if !vres.OK {
		return 2
	}
	return 0
}

func decodeJSONFile(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

var errNotReady = errors.New("not ready")
