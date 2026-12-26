package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	CaddyModeAuto     = "auto"
	CaddyModeClean    = "clean"
	CaddyModeExisting = "existing"
)

type existingCaddyInfo struct {
	Detected        bool
	PID             string
	Binary          string
	Version         string
	HasForwardProxy bool
	ConfigPath      string
	Service         string
	User            string
	Group           string
	ConfigMode      string
}

func inspectExistingCaddy(ctx context.Context, r remoteRunner, cfg *Config) (existingCaddyInfo, error) {
	script := `# OFX-INSPECT-CADDY
set -u
PID=$(systemctl show -p MainPID --value caddy.service 2>/dev/null || true)
if [ -z "$PID" ] || [ "$PID" = "0" ]; then PID=$(pgrep -x caddy 2>/dev/null | head -n 1 || true); fi
if [ -z "$PID" ] || [ "$PID" = "0" ]; then PID=$(pgrep -f '(^|/)caddy[^ ]* run ' 2>/dev/null | head -n 1 || true); fi
BIN=""
if [ -n "$PID" ]; then BIN=$(readlink -f "/proc/$PID/exe" 2>/dev/null || true); fi
if [ -z "$BIN" ]; then BIN=$(command -v caddy 2>/dev/null || true); fi
VER=""
if [ -n "$BIN" ]; then VER=$("$BIN" version 2>/dev/null || true); fi
FP=0
if [ -n "$BIN" ] && "$BIN" list-modules 2>/dev/null | grep -qx 'http.handlers.forward_proxy'; then FP=1; fi
CONFIG=""
SERVICE=""
USER_NAME=""
GROUP_NAME=""
CONFIG_MODE=""
if [ -n "$PID" ]; then
  CONFIG=$(tr '\0' '\n' < "/proc/$PID/cmdline" 2>/dev/null | awk 'p=="--config"{print;exit}{p=$0}' || true)
  SERVICE=$(grep -oE '[A-Za-z0-9_.@-]+\.service' "/proc/$PID/cgroup" 2>/dev/null | head -n 1 || true)
  USER_NAME=$(stat -c '%U' "/proc/$PID" 2>/dev/null || true)
  GID=$(awk '/^Gid:/{print $2}' "/proc/$PID/status" 2>/dev/null || true)
  if [ -n "$GID" ]; then GROUP_NAME=$(getent group "$GID" 2>/dev/null | cut -d: -f1 || true); fi
fi
[ -z "$CONFIG" ] && CONFIG=/etc/caddy/Caddyfile
if [ -f "$CONFIG" ]; then CONFIG_MODE=$(stat -c '%a' "$CONFIG" 2>/dev/null || true); fi
printf 'detected=%s\n' "$( [ -n "$PID" ] && echo 1 || echo 0 )"
printf 'pid=%s\n' "$PID"
printf 'binary=%s\n' "$BIN"
printf 'version=%s\n' "$VER"
printf 'forward_proxy=%s\n' "$FP"
printf 'config=%s\n' "$CONFIG"
printf 'service=%s\n' "$SERVICE"
printf 'user=%s\n' "$USER_NAME"
printf 'group=%s\n' "$GROUP_NAME"
printf 'config_mode=%s\n' "$CONFIG_MODE"
`
	out, errOut, err := r.Run(ctx, script)
	if err != nil {
		return existingCaddyInfo{}, fmt.Errorf("inspect existing Caddy: %w: %s", err, strings.TrimSpace(errOut))
	}
	info := existingCaddyInfo{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "detected":
			info.Detected = v == "1"
		case "pid":
			info.PID = v
		case "binary":
			info.Binary = v
		case "version":
			info.Version = sanitizeLine(v)
		case "forward_proxy":
			info.HasForwardProxy = v == "1"
		case "config":
			info.ConfigPath = strings.TrimSpace(v)
		case "service":
			info.Service = strings.TrimSpace(v)
		case "user":
			info.User = strings.TrimSpace(v)
		case "group":
			info.Group = strings.TrimSpace(v)
		case "config_mode":
			info.ConfigMode = strings.TrimSpace(v)
		}
	}
	if cfg.CaddyfilePath != "" {
		info.ConfigPath = cfg.CaddyfilePath
	}
	if cfg.CaddyService != "" {
		info.Service = cfg.CaddyService
	}
	return info, nil
}

func isCaddyProcess(proc string) bool {
	return strings.Contains(strings.ToLower(proc), `"caddy"`) || strings.Contains(strings.ToLower(proc), "caddy")
}

func findCaddyListener(lines []listenerLine, port int) *listenerLine {
	for i := range lines {
		l := lines[i]
		if listenerPort(l.Address) != port {
			continue
		}
		if isCaddyProcess(l.Process) || isCaddyProcess(l.Raw) {
			return &l
		}
	}
	return nil
}

var managedCaddyBlockRe = regexp.MustCompile(`(?s)# BEGIN openflux-relay managed [^\n]*\n.*?# END openflux-relay managed [^\n]*\n?`)

func caddySnippetPath(cfg *Config) string {
	name := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(cfg.Domain)
	return remoteEtc + "/caddy-" + name + ".caddy"
}

func renderExistingCaddySnippet(cfg *Config, user, pass string) ([]byte, error) {
	if err := validateCaddyToken(user, "naive username"); err != nil {
		return nil, err
	}
	if err := validateCaddyToken(pass, "naive password"); err != nil {
		return nil, err
	}
	httpsP := httpsPort(cfg)
	portSuffix := ""
	if httpsP != 443 {
		portSuffix = ":" + strconv.Itoa(httpsP)
	}
	siteAddr := "https://" + cfg.Domain + portSuffix
	catchAll := ":" + strconv.Itoa(httpsP)
	root := cfg.SiteRoot
	tlsLines := ""
	if cfg.TLSCertPath != "" && cfg.TLSKeyPath != "" {
		tlsLines = "\ttls " + caddyToken(cfg.TLSCertPath) + " " + caddyToken(cfg.TLSKeyPath) + "\n"
	}
	siteBody := ""
	if cfg.Upstream != "" {
		upstream := strings.TrimRight(cfg.Upstream, "/")
		siteBody = "\treverse_proxy " + upstream + "\n"
	} else {
		siteBody = "\troot * " + root + "\n\tfile_server\n"
	}
	connectBlock := fmt.Sprintf(`	@openflux_relay_connect method CONNECT
	route @openflux_relay_connect {
		forward_proxy {
			basic_auth %s %s
			hide_ip
			hide_via
		}
	}
`, caddyToken(user), caddyToken(pass))
	proxy := fmt.Sprintf(`
%s {
%s%s}
`, catchAll, tlsLines, connectBlock)
	return []byte(fmt.Sprintf("%s {\n%s%s%s}\n%s", siteAddr, tlsLines, connectBlock, siteBody, proxy)), nil
}

func validateCaddyToken(s, label string) error {
	if s == "" {
		return fmt.Errorf("%s is empty", label)
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return fmt.Errorf("%s contains a newline or NUL", label)
	}
	return nil
}

func caddyToken(s string) string {
	if strings.ContainsAny(s, " \t\"`#") {
		return strconv.Quote(s)
	}
	return s
}

func renderManagedCaddyBlock(domain, snippetPath string) string {
	return fmt.Sprintf("# BEGIN openflux-relay managed %s\nimport %s\n# END openflux-relay managed %s\n", domain, snippetPath, domain)
}

func managedBlockPresent(content []byte, domain string) bool {
	return strings.Contains(string(content), "# BEGIN openflux-relay managed "+domain+"\n") &&
		strings.Contains(string(content), "# END openflux-relay managed "+domain)
}

func applyManagedCaddyBlock(original []byte, domain, snippetPath string) []byte {
	block := renderManagedCaddyBlock(domain, snippetPath)
	if loc := managedCaddyBlockRe.FindIndex(original); loc != nil {
		var out []byte
		out = append(out, original[:loc[0]]...)
		out = append(out, []byte(block)...)
		tail := original[loc[1]:]
		if len(tail) > 0 && !strings.HasSuffix(block, "\n") {
			_ = tail
		}
		out = append(out, tail...)
		return out
	}
	out := append([]byte{}, original...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	out = append(out, []byte(block)...)
	return out
}

func removeManagedCaddyBlock(original []byte, domain string) []byte {
	if !managedBlockPresent(original, domain) {
		return original
	}
	loc := managedCaddyBlockRe.FindIndex(original)
	if loc == nil {
		return original
	}
	out := append([]byte{}, original[:loc[0]]...)
	out = append(out, original[loc[1]:]...)
	return out
}

func planExistingCaddyChecks(ctx context.Context, r remoteRunner, c *Config, plan *PlanResult, tcp, udp []listenerLine, httpsP int, caddyInfo existingCaddyInfo, tcpListener, udpListener *listenerLine) error {
	plan.CaddyMode = CaddyModeExisting
	plan.CaddyVersion = caddyInfo.Version
	plan.CaddyConfigPath = caddyInfo.ConfigPath
	plan.CaddyService = caddyInfo.Service
	plan.CaddyForwardProxy = caddyInfo.HasForwardProxy
	plan.CaddyHTTP3 = udpListener != nil && tcpListener != nil

	if caddyInfo.Detected {
		plan.Checks = append(plan.Checks, Check{Name: "existing-caddy", OK: true, Detail: fmt.Sprintf("Caddy %s listens on shared TCP %d and UDP %d; isolated vhost mode", caddyInfo.Version, httpsP, c.QUICPort)})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "existing-caddy", OK: false, Detail: "existing Caddy mode requested but no running Caddy process was found"})
		plan.Diagnostics = append(plan.Diagnostics, "caddy_mode=existing: no running Caddy process found")
	}
	if caddyInfo.HasForwardProxy {
		plan.Checks = append(plan.Checks, Check{Name: "forward-proxy", OK: true, Detail: "existing Caddy has http.handlers.forward_proxy module"})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "forward-proxy", OK: false, Detail: "existing Caddy lacks http.handlers.forward_proxy; compatible Caddy build/reload required, working binary was not replaced"})
		plan.Diagnostics = append(plan.Diagnostics, "existing Caddy lacks http.handlers.forward_proxy module; build Caddy v2.11.7 with github.com/klzgrad/forwardproxy@naive (or compatible) and apply in a separate approved window")
	}
	if caddyInfo.ConfigPath != "" {
		exists, err := remoteFileExists(ctx, r, caddyInfo.ConfigPath)
		if err != nil || !exists {
			plan.Checks = append(plan.Checks, Check{Name: "caddy-config", OK: false, Detail: fmt.Sprintf("Caddyfile %s is not accessible", caddyInfo.ConfigPath)})
			plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("Caddyfile %s not found or unreadable", caddyInfo.ConfigPath))
		} else if data, err := r.ReadFile(ctx, caddyInfo.ConfigPath); err != nil {
			plan.Checks = append(plan.Checks, Check{Name: "caddy-config", OK: false, Detail: "cannot read Caddyfile: " + err.Error()})
		} else if strings.Contains(string(data), "http.handlers.forward_proxy") {
			plan.Checks = append(plan.Checks, Check{Name: "caddy-config", OK: true, Detail: caddyInfo.ConfigPath})
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "caddy-config", OK: true, Detail: caddyInfo.ConfigPath + " (backup + managed import block only; existing sites preserved)"})
		}
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "caddy-config", OK: false, Detail: "Caddy config path is unknown"})
	}
	if caddyInfo.Service != "" {
		plan.Checks = append(plan.Checks, Check{Name: "caddy-service", OK: true, Detail: caddyInfo.Service + " (safe reload only)"})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "caddy-service", OK: false, Detail: "existing Caddy systemd service was not identified; safe reload unavailable"})
		plan.Diagnostics = append(plan.Diagnostics, "existing Caddy service not identified; cannot safely reload/rollback")
	}
	if caddyInfo.HasForwardProxy && udpListener != nil && tcpListener != nil {
		plan.Checks = append(plan.Checks, Check{Name: "caddy-http3", OK: true, Detail: fmt.Sprintf("existing Caddy already serves HTTP/3 on UDP %d and HTTPS on TCP %d", c.QUICPort, httpsP)})
	} else if !caddyInfo.HasForwardProxy {
		plan.Checks = append(plan.Checks, Check{Name: "caddy-http3", OK: udpListener != nil && tcpListener != nil, Detail: fmt.Sprintf("TCP listener=%v UDP listener=%v", tcpListener != nil, udpListener != nil)})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "caddy-http3", OK: false, Detail: "existing Caddy does not own both TCP and UDP public listeners; enabling HTTP/3 would require a global route/protocol change"})
		plan.Diagnostics = append(plan.Diagnostics, "existing Caddy does not listen HTTP/3 on UDP 443; changing global listener/protocols not performed")
	}
	if caddyInfo.HasForwardProxy {
		plan.Checks = append(plan.Checks, Check{Name: "ports", OK: true, Detail: fmt.Sprintf("shared Caddy owns TCP %d and UDP %d; no foreign service stop; isolated vhost", httpsP, c.QUICPort)})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "ports", OK: true, Detail: fmt.Sprintf("TCP %d/UDP %d are owned by existing Caddy; no service stopped (module blocker recorded separately)", httpsP, c.QUICPort)})
	}
	if c.TLSCertPath != "" || c.TLSKeyPath != "" {
		certOK, _ := remoteFileExists(ctx, r, c.TLSCertPath)
		keyOK, _ := remoteFileExists(ctx, r, c.TLSKeyPath)
		if certOK && keyOK {
			plan.Checks = append(plan.Checks, Check{Name: "tls-files", OK: true, Detail: "isolated vhost uses provided cert/key; existing sites untouched"})
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "tls-files", OK: false, Detail: "configured TLS certificate/key not found on server"})
		}
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "tls-mode", OK: true, Detail: fmt.Sprintf("existing Caddy TLS/SNI handles public certificate for %s via its ACME automation; custom cert files not modified", c.Domain)})
	}
	return nil
}

func applyExistingCaddy(ctx context.Context, r remoteRunner, c *Config, plan *PlanResult) (*Result, error) {
	info, err := inspectExistingCaddy(ctx, r, c)
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
	}
	if !info.Detected || !info.HasForwardProxy {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain, Message: "existing Caddy is missing http.handlers.forward_proxy"}, errors.New("existing Caddy is missing http.handlers.forward_proxy; no changes applied")
	}
	if info.ConfigPath == "" || info.Service == "" {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, errors.New("existing Caddy config path or systemd service is unknown; refusing to modify")
	}
	tcp, udp, err := getListeners(ctx, r)
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
	}
	httpsP := httpsPort(c)
	if findCaddyListener(tcp, httpsP) == nil || findCaddyListener(udp, c.QUICPort) == nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, errors.New("existing Caddy no longer owns both TCP and UDP public listeners; refusing shared apply")
	}
	oldCaddyfile, err := r.ReadFile(ctx, info.ConfigPath)
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("read existing Caddyfile: %w", err)
	}
	snippetPath := caddySnippetPath(c)
	existingSnippet, snippetExisted, _ := readOptionalRemote(ctx, r, snippetPath)

	state := &applyState{cfg: *c, plan: *plan}
	state.manifest = applyManifest{
		AppliedAt:     nowFunc().UTC().Format(time.RFC3339),
		Domain:        c.Domain,
		BackupDir:     plan.BackupDir,
		Services:      []string{},
		CaddyMode:     CaddyModeExisting,
		CaddyService:  info.Service,
		CaddyfilePath: info.ConfigPath,
	}
	existingAccess, hasAccess, _ := readOptionalRemote(ctx, r, remoteEtc+"/access.json")
	if hasAccess {
		if a, err := decodeAccessJSON(existingAccess); err == nil {
			state.access = a
		}
	}
	if c.NaiveUsername != "" {
		state.access.Username = c.NaiveUsername
	}
	if c.NaivePassword != "" {
		state.access.Password = c.NaivePassword
	}
	templateID := ""
	if data, ok, err := readOptionalRemote(ctx, r, remoteRoot+"/state/site-template"); err == nil && ok {
		id := strings.TrimSpace(string(data))
		if validateTemplateID(id) {
			templateID = id
		}
	}
	if templateID == "" {
		templateID = plan.TemplateID
		if !validateTemplateID(templateID) {
			templateID, err = shuffleTemplateID()
			if err != nil {
				return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
			}
		}
	}
	state.access.Domain = c.Domain
	state.access.Port = httpsP
	state.access.QUICPort = c.QUICPort
	state.access.TemplateID = templateID
	if state.access.Username == "" {
		state.access.Username = "ofx"
	}
	if state.access.Password == "" {
		state.access.Password, err = randomPassword()
		if err != nil {
			return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
		}
	}
	state.access.URI = naiveURI(state.access.Username, state.access.Password, c.Domain, httpsP)

	backupPaths := []string{
		remoteRoot + "/.installed",
		remoteRoot + "/bin/select-site.sh",
		remoteRoot + "/state/site-template",
		c.SiteRoot + "/index.html",
		remoteEtc + "/access.json",
		info.ConfigPath,
		snippetPath,
	}
	for _, name := range templateFiles() {
		backupPaths = append(backupPaths, remoteRoot+"/templates/"+name)
	}
	baseline := map[string]manifestEntry{}
	if prevData, ok, _ := readOptionalRemote(ctx, r, remoteState+"/state/last-apply.json"); ok {
		var prev applyManifest
		if json.Unmarshal(prevData, &prev) == nil && prev.CaddyMode == CaddyModeExisting && prev.Domain == c.Domain {
			for _, e := range prev.Entries {
				baseline[e.Path] = e
			}
		}
	}
	for _, p := range backupPaths {
		if prev, ok := baseline[p]; ok {
			state.manifest.Entries = append(state.manifest.Entries, prev)
			continue
		}
		existed, _ := remoteFileExists(ctx, r, p)
		mode := defaultModeForPath(p)
		if p == info.ConfigPath && info.ConfigMode != "" {
			mode = info.ConfigMode
		}
		entry := manifestEntry{Path: p, Existed: existed, Mode: mode}
		if existed {
			bp := plan.BackupDir + strings.TrimPrefix(p, "/")
			entry.BackupPath = bp
			data, err := r.ReadFile(ctx, p)
			if err != nil {
				return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("backup %s: %w", p, err)
			}
			if err := r.WriteFile(ctx, bp, data, 0o600); err != nil {
				return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("write backup %s: %w", bp, err)
			}
		}
		state.manifest.Entries = append(state.manifest.Entries, entry)
	}
	if err := r.WriteFile(ctx, remoteState+"/state/last-apply.json", mustJSON(state.manifest), 0o600); err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("write rollback manifest: %w", err)
	}

	fail := func(cause error) (*Result, error) {
		rb, rbErr := rollbackWithRemote(context.Background(), r, c)
		msg := cause.Error()
		if rbErr != nil {
			msg += "; rollback failed: " + rbErr.Error()
		} else {
			msg += "; changes rolled back"
		}
		res := &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain, Message: msg, BackupDir: plan.BackupDir}
		if rb != nil {
			res.Restored = rb.Restored
			res.Removed = rb.Removed
		}
		return res, errors.New(msg)
	}

	for _, name := range templateFiles() {
		data, err := templateFS.ReadFile("templates/" + name)
		if err != nil {
			return fail(err)
		}
		if err := r.WriteFile(ctx, remoteRoot+"/templates/"+name, data, 0o644); err != nil {
			return fail(err)
		}
	}
	selectScript := renderSelectSiteScript(c.SiteRoot)
	if err := r.WriteFile(ctx, remoteRoot+"/bin/select-site.sh", selectScript, 0o755); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, remoteRoot+"/state/site-template", []byte(templateID+"\n"), 0o644); err != nil {
		return fail(err)
	}
	if _, errOut, err := r.Run(ctx, "sh "+shellQuote(remoteRoot+"/bin/select-site.sh")); err != nil {
		return fail(fmt.Errorf("select site template: %w: %s", err, strings.TrimSpace(errOut)))
	}
	newSnippet, err := renderExistingCaddySnippet(c, state.access.Username, state.access.Password)
	if err != nil {
		return fail(err)
	}
	newCaddyfile := applyManagedCaddyBlock(oldCaddyfile, c.Domain, snippetPath)
	if info.Group != "" {
		_, _, _ = r.Run(ctx, fmt.Sprintf("mkdir -p %s; chmod 0750 %s; chgrp %s %s >/dev/null 2>&1 || true", shellQuote(remoteEtc), shellQuote(remoteEtc), shellQuote(info.Group), shellQuote(remoteEtc)))
	}
	if err := r.WriteFile(ctx, snippetPath, newSnippet, 0o640); err != nil {
		return fail(err)
	}
	if info.Group != "" {
		_, _, _ = r.Run(ctx, fmt.Sprintf("chgrp %s %s >/dev/null 2>&1 || true; chmod 0640 %s", shellQuote(info.Group), shellQuote(snippetPath), shellQuote(snippetPath)))
	}
	validateSnippet := remoteEtc + "/.caddy-validate-" + c.Domain + ".caddy"
	validateCaddyfile := remoteEtc + "/.Caddyfile.validate-" + c.Domain
	validationText := applyManagedCaddyBlock(oldCaddyfile, c.Domain, validateSnippet)
	if err := r.WriteFile(ctx, validateSnippet, newSnippet, 0o600); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, validateCaddyfile, validationText, 0o600); err != nil {
		return fail(err)
	}
	validateCmd := shellQuote(info.Binary) + " validate --config " + shellQuote(validateCaddyfile) + " --adapter caddyfile"
	if strings.TrimSpace(info.Binary) == "" {
		validateCmd = "caddy validate --config " + shellQuote(validateCaddyfile) + " --adapter caddyfile"
	}
	if _, errOut, err := r.Run(ctx, validateCmd); err != nil {
		_, _, _ = r.Run(ctx, "rm -f "+shellQuote(validateSnippet)+" "+shellQuote(validateCaddyfile))
		return fail(fmt.Errorf("existing Caddy validate failed: %w: %s", err, strings.TrimSpace(errOut)))
	}
	_, _, _ = r.Run(ctx, "rm -f "+shellQuote(validateSnippet)+" "+shellQuote(validateCaddyfile))

	changed := !bytesEqual(oldCaddyfile, newCaddyfile) || !bytesEqual(existingSnippet, newSnippet) || !snippetExisted
	if changed {
		if err := r.WriteFile(ctx, info.ConfigPath, newCaddyfile, 0o640); err != nil {
			return fail(err)
		}
		if info.ConfigMode != "" {
			if _, _, err := r.Run(ctx, "chmod "+shellQuote(info.ConfigMode)+" "+shellQuote(info.ConfigPath)); err != nil {
				return fail(err)
			}
		}
		if _, errOut, err := r.Run(ctx, "systemctl reload "+shellQuote(info.Service)); err != nil {
			return fail(fmt.Errorf("reload existing Caddy: %w: %s", err, strings.TrimSpace(errOut)))
		}
		time.Sleep(300 * time.Millisecond)
		if !serviceActive(ctx, r, info.Service) {
			return fail(errors.New("existing Caddy service is not active after reload"))
		}
	}
	if err := r.WriteFile(ctx, remoteEtc+"/access.json", mustJSON(state.access), 0o600); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, remoteRoot+"/.installed", []byte("openflux-relay existing-caddy "+c.Domain+"\n"), 0o644); err != nil {
		return fail(err)
	}
	manifestData := mustJSON(state.manifest)
	if err := r.WriteFile(ctx, remoteState+"/state/last-apply.json", manifestData, 0o600); err != nil {
		return fail(err)
	}
	accessPath, err := writeLocalAccess(c, state.access)
	if err != nil {
		return fail(err)
	}
	profile, err := buildProfile(state.access)
	if err != nil {
		return fail(err)
	}
	_ = os.WriteFile(filepath.Join(c.StateDir, "last-apply.json"), manifestData, 0o600)
	siteURL := fmt.Sprintf("https://%s", c.Domain)
	if httpsP != 443 {
		siteURL = fmt.Sprintf("https://%s:%d", c.Domain, httpsP)
	}
	return &Result{
		OK:         true,
		Action:     "apply",
		DryRun:     false,
		Domain:     c.Domain,
		TemplateID: templateID,
		SiteURL:    siteURL,
		BackupDir:  plan.BackupDir,
		Checks:     plan.Checks,
		Profile:    profile,
		AccessPath: accessPath,
		StateDir:   c.StateDir,
		Message:    "applied in shared existing-Caddy mode; normal HTTPS/HTTP3 static template and authenticated HTTP/3 Naive forward_proxy on isolated vhost",
	}, nil
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
