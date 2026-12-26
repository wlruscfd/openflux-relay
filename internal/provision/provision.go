package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type remoteInfo struct {
	OS        string
	Arch      string
	UID       string
	Systemctl string
	SS        string
}

type remoteRunnerFactory = runnerFactory

func openRemote(ctx context.Context, cfg *Config) (remoteRunner, error) {
	if openRemoteFunc != nil {
		return openRemoteFunc(ctx, cfg)
	}
	return defaultOpenRemote(ctx, cfg)
}

func getRemoteInfo(ctx context.Context, r remoteRunner) (remoteInfo, error) {
	script := `printf 'os=%s\n' "$(uname -s)"
printf 'arch=%s\n' "$(uname -m)"
printf 'uid=%s\n' "$(id -u)"
printf 'systemctl=%s\n' "$(command -v systemctl || true)"
printf 'ss=%s\n' "$(command -v ss || true)"`
	out, errOut, err := r.Run(ctx, script)
	if err != nil {
		return remoteInfo{}, fmt.Errorf("remote preflight: %w: %s", err, strings.TrimSpace(errOut))
	}
	info := remoteInfo{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "os":
			info.OS = v
		case "arch":
			info.Arch = v
		case "uid":
			info.UID = v
		case "systemctl":
			info.Systemctl = v
		case "ss":
			info.SS = v
		}
	}
	if info.OS == "" || info.Arch == "" {
		return info, errors.New("remote preflight returned incomplete platform information")
	}
	return info, nil
}

func getListeners(ctx context.Context, r remoteRunner) ([]listenerLine, []listenerLine, error) {
	script := `ss -H -ltnp 2>/dev/null || true
printf '\n--udp--\n'
ss -H -lunp 2>/dev/null || true`
	out, _, err := r.Run(ctx, script)
	if err != nil {
		return nil, nil, fmt.Errorf("list listeners: %w", err)
	}
	tcp, udp := parsePortListeners(out)
	return tcp, udp, nil
}

func remoteFileExists(ctx context.Context, r remoteRunner, path string) (bool, error) {
	out, _, err := r.Run(ctx, fmt.Sprintf("if [ -e %s ]; then printf yes; else printf no; fi", shellQuote(path)))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "yes", nil
}

func serviceActive(ctx context.Context, r remoteRunner, unit string) bool {
	out, _, err := r.Run(ctx, fmt.Sprintf("systemctl is-active %s 2>/dev/null || true", shellQuote(unit)))
	return err == nil && strings.TrimSpace(out) == "active"
}

func readOptionalRemote(ctx context.Context, r remoteRunner, path string) ([]byte, bool, error) {
	exists, err := remoteFileExists(ctx, r, path)
	if err != nil {
		return nil, false, err
	}
	if !exists {
		return nil, false, nil
	}
	data, err := r.ReadFile(ctx, path)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func resolveDomainIPs(cfg *Config) ([]string, error) {
	ips, err := lookupIPFunc(cfg.Domain)
	if err != nil {
		return nil, err
	}
	return ips, nil
}

func checkDNS(cfg *Config) Check {
	ips, err := resolveDomainIPs(cfg)
	if err != nil {
		return Check{Name: "dns", OK: false, Detail: fmt.Sprintf("resolve %s: %v", cfg.Domain, err)}
	}
	host, _, err := splitHostPortDefault(cfg.ServerAddr, 0)
	if err != nil {
		host = cfg.ServerAddr
	}
	serverIPs := map[string]bool{}
	if parsed := parseIPs(cfg.ServerAddr); len(parsed) > 0 {
		for _, ip := range parsed {
			serverIPs[ip] = true
		}
	} else if parsed := parseIPs(host); len(parsed) > 0 {
		for _, ip := range parsed {
			serverIPs[ip] = true
		}
	} else if resolved, err := lookupIPFunc(host); err == nil {
		for _, ip := range resolved {
			serverIPs[ip] = true
		}
	}
	for _, ip := range ips {
		if serverIPs[ip] {
			return Check{Name: "dns", OK: true, Detail: fmt.Sprintf("%s -> %s", cfg.Domain, strings.Join(ips, ","))}
		}
	}
	return Check{Name: "dns", OK: false, Detail: fmt.Sprintf("%s resolves to %s, server address resolves to %v", cfg.Domain, strings.Join(ips, ","), mapKeys(serverIPs))}
}

func parseIPs(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if host, _, err := splitHostPortDefault(s, 0); err == nil {
		s = host
	}
	s = strings.Trim(s, "[]")
	if net.ParseIP(s) != nil {
		return []string{s}
	}
	return nil
}

func mapKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func Plan(ctx context.Context, cfg *Config) (*PlanResult, error) {
	if cfg == nil {
		return nil, errors.New("config is nil")
	}
	c := *cfg
	if err := normalizeConfig(&c); err != nil {
		return nil, err
	}
	if err := ensureEmbeddedTemplates(); err != nil {
		return nil, err
	}
	plan := &PlanResult{
		DryRun:      c.DryRun,
		Domain:      c.Domain,
		ServerAddr:  c.ServerAddr,
		GeneratedAt: nowFunc().UTC().Format(time.RFC3339),
		Steps: []string{
			"strict SSH preflight with known_hosts and host key verification",
			"check DNS, Linux platform, root privileges and TCP/UDP listeners on public 443",
			"backup current OpenFlux Relay files and service states",
			"fetch official sing-box " + SingBoxVersion + " and Caddy " + CaddyVersion + " with pinned SHA-256",
			"deploy " + strconv.Itoa(len(templateFiles())) + " original lightweight site templates and selection script",
			"write Caddy HTTPS site/reverse-proxy config for TCP 443 and sing-box Naive inbound for UDP 443",
			"enable services, obtain/reuse public TLS certificate, sync certificate to sing-box",
			"verify normal HTTPS, authorized Naive+QUIC and rejection of invalid credentials",
		},
	}
	r, err := openRemote(ctx, &c)
	if err != nil {
		plan.Checks = append(plan.Checks, Check{Name: "ssh", OK: false, Detail: err.Error()})
		return plan, err
	}
	defer r.Close()
	plan.SSHHostKey = r.HostKeyFingerprint()

	info, err := getRemoteInfo(ctx, r)
	if err != nil {
		plan.Checks = append(plan.Checks, Check{Name: "ssh-exec", OK: false, Detail: err.Error()})
		return plan, err
	}
	plan.OS = info.OS
	plan.Arch = remotePlatformName(info.Arch)
	if strings.EqualFold(info.OS, "linux") {
		plan.Checks = append(plan.Checks, Check{Name: "os", OK: true, Detail: info.OS + "/" + plan.Arch})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "os", OK: false, Detail: "remote host must be Linux, got " + info.OS})
	}
	if plan.Arch == "amd64" || plan.Arch == "arm64" {
		plan.Checks = append(plan.Checks, Check{Name: "arch", OK: true, Detail: plan.Arch})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "arch", OK: false, Detail: "unsupported remote architecture " + info.Arch})
	}
	if info.UID == "0" {
		plan.Checks = append(plan.Checks, Check{Name: "privileges", OK: true, Detail: "root"})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "privileges", OK: false, Detail: "root SSH access is required to bind 443 and manage systemd services (uid=" + info.UID + ")"})
	}
	if info.Systemctl != "" {
		plan.Checks = append(plan.Checks, Check{Name: "systemd", OK: true, Detail: info.Systemctl})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "systemd", OK: false, Detail: "systemctl is required"})
	}
	if info.SS != "" {
		plan.Checks = append(plan.Checks, Check{Name: "ss", OK: true, Detail: info.SS})
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "ss", OK: false, Detail: "ss (iproute2) is required for listener diagnostics"})
	}

	httpsP := httpsPort(&c)
	tcp, udp, err := getListeners(ctx, r)
	if err != nil {
		plan.Checks = append(plan.Checks, Check{Name: "listeners", OK: false, Detail: err.Error()})
		plan.Ready = false
		return plan, nil
	}
	caddyActive := serviceActive(ctx, r, caddyUnit+".service")
	singActive := serviceActive(ctx, r, singBoxUnit+".service")
	existingCaddyTCP := findCaddyListener(tcp, httpsP)
	existingCaddyUDP := findCaddyListener(udp, c.QUICPort)
	existingMode := false
	if !caddyActive && (existingCaddyTCP != nil || existingCaddyUDP != nil) && c.CaddyMode != CaddyModeClean {
		existingMode = true
	}
	if c.CaddyMode == CaddyModeExisting && !caddyActive {
		existingMode = true
	}
	if existingMode {
		caddyInfo, err := inspectExistingCaddy(ctx, r, &c)
		if err != nil {
			plan.Checks = append(plan.Checks, Check{Name: "existing-caddy", OK: false, Detail: err.Error()})
		} else {
			if err := planExistingCaddyChecks(ctx, r, &c, plan, tcp, udp, httpsP, caddyInfo, existingCaddyTCP, existingCaddyUDP); err != nil {
				return nil, err
			}
		}
		plan.Steps = []string{
			"strict SSH preflight with known_hosts and host key verification",
			"inspect existing Caddy on shared TCP/UDP 443: version, forward_proxy module, Caddyfile, systemd unit, HTTP/3 listener",
			"check DNS, test domain and existing Caddy isolation; never stop or replace running Caddy",
			"backup existing Caddyfile and isolated OpenFlux Relay test paths",
			"deploy " + strconv.Itoa(len(templateFiles())) + " original lightweight site templates and selection script",
			"write isolated import snippet with static site and authenticated HTTP/3 forward_proxy CONNECT route",
			"validate combined Caddyfile with existing caddy binary, safe reload, verify active service and neighbouring sites",
			"verify normal HTTPS/HTTP3, authorized Naive+QUIC and rejection of invalid credentials; rollback restores exact Caddyfile",
		}
	} else {
		plan.CaddyMode = CaddyModeClean
		if cf := hasForeignListener(tcp, httpsP, caddyActive); cf != nil {
			cf.Protocol = "tcp"
			plan.Conflicts = append(plan.Conflicts, *cf)
			plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("TCP %d is busy: %s", httpsP, cf.Detail))
		}
		if cf := hasForeignListener(udp, c.QUICPort, singActive); cf != nil {
			cf.Protocol = "udp"
			plan.Conflicts = append(plan.Conflicts, *cf)
			plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("UDP %d is busy: %s", c.QUICPort, cf.Detail))
		}
		if len(plan.Conflicts) == 0 {
			plan.Checks = append(plan.Checks, Check{Name: "ports", OK: true, Detail: fmt.Sprintf("TCP %d and UDP %d are available", httpsP, c.QUICPort)})
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "ports", OK: false, Detail: "public port conflict; no foreign service will be stopped"})
		}
	}

	dnsCheck := checkDNS(&c)
	plan.Checks = append(plan.Checks, dnsCheck)
	if !dnsCheck.OK {
		plan.Diagnostics = append(plan.Diagnostics, dnsCheck.Detail)
	}

	if c.SingBoxURL != "" || c.SingBoxSHA256 != "" {
		if _, err := resolveSingBoxAsset(&c, "linux", plan.Arch); err != nil {
			plan.Checks = append(plan.Checks, Check{Name: "sing-box-asset", OK: false, Detail: err.Error()})
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "sing-box-asset", OK: true, Detail: "custom URL with SHA-256 " + c.SingBoxSHA256})
		}
	} else if plan.Arch == "amd64" || plan.Arch == "arm64" {
		a, err := findAsset(singBoxAssets, "linux", plan.Arch)
		if err != nil {
			plan.Checks = append(plan.Checks, Check{Name: "sing-box-asset", OK: false, Detail: err.Error()})
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "sing-box-asset", OK: true, Detail: fmt.Sprintf("sing-box %s %s sha256=%s", SingBoxVersion, plan.Arch, a.SHA256)})
		}
	} else {
		plan.Checks = append(plan.Checks, Check{Name: "sing-box-asset", OK: false, Detail: "no pinned asset for " + plan.Arch})
	}
	if !existingMode {
		if _, err := findAsset(caddyAssets, "linux", plan.Arch); err != nil {
			plan.Checks = append(plan.Checks, Check{Name: "caddy-asset", OK: false, Detail: err.Error()})
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "caddy-asset", OK: true, Detail: "Caddy " + CaddyVersion + " " + plan.Arch + " pinned"})
		}
		if c.TLSCertPath != "" {
			certOK, _ := remoteFileExists(ctx, r, c.TLSCertPath)
			keyOK, _ := remoteFileExists(ctx, r, c.TLSKeyPath)
			if certOK && keyOK {
				plan.Checks = append(plan.Checks, Check{Name: "tls-files", OK: true, Detail: c.TLSCertPath + ", " + c.TLSKeyPath})
			} else {
				plan.Checks = append(plan.Checks, Check{Name: "tls-files", OK: false, Detail: "configured TLS certificate/key not found on server"})
			}
		} else {
			plan.Checks = append(plan.Checks, Check{Name: "tls-mode", OK: true, Detail: "Caddy automatic public ACME certificate (TLS-ALPN-01 on TCP 443)"})
		}
	}

	existing, _ := remoteFileExists(ctx, r, remoteRoot+"/.installed")
	plan.Existing = existing
	templateID := ""
	if data, ok, err := readOptionalRemote(ctx, r, remoteRoot+"/state/site-template"); err == nil && ok {
		id := strings.TrimSpace(string(data))
		if validateTemplateID(id) {
			templateID = id
		}
	}
	if templateID == "" {
		id, err := shuffleTemplateID()
		if err != nil {
			return nil, err
		}
		templateID = id
	}
	plan.TemplateID = templateID
	plan.Checks = append(plan.Checks, Check{Name: "site-template", OK: true, Detail: templateID + " (" + strconv.Itoa(len(templateFiles())) + " templates, preserve existing selection)"})

	stamp := nowFunc().UTC().Format("20060102T150405Z")
	plan.BackupDir = fmt.Sprintf("/var/backups/openflux-relay/%s", stamp)

	ready := true
	for _, ch := range plan.Checks {
		if !ch.OK {
			ready = false
		}
	}
	if len(plan.Conflicts) > 0 {
		ready = false
	}
	plan.Ready = ready
	return plan, nil
}

type applyState struct {
	cfg      Config
	access   accessFile
	plan     PlanResult
	manifest applyManifest
	changed  bool
}

func Apply(ctx context.Context, cfg *Config, plan *PlanResult) (*Result, error) {
	if cfg == nil {
		return &Result{OK: false, Action: "apply"}, errors.New("config is nil")
	}
	c := *cfg
	if err := normalizeConfig(&c); err != nil {
		return &Result{OK: false, Action: "apply"}, err
	}
	if c.DryRun {
		return &Result{OK: true, Action: "apply", DryRun: true, Message: "dry-run: no remote changes applied", Domain: c.Domain, Plan: plan}, nil
	}
	if plan == nil {
		var err error
		plan, err = Plan(ctx, &c)
		if err != nil {
			return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
		}
	}
	if !plan.Ready {
		diag := strings.Join(append(append([]string{}, plan.Diagnostics...), conflictLines(plan.Conflicts)...), "; ")
		if diag == "" {
			diag = "preflight is not ready"
		}
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain, Checks: plan.Checks, Message: diag}, errors.New("provision preflight is not ready: " + diag)
	}
	r, err := openRemote(ctx, &c)
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
	}
	defer r.Close()
	if plan.SSHHostKey != "" && r.HostKeyFingerprint() != "" && plan.SSHHostKey != r.HostKeyFingerprint() {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("SSH host key changed between plan and apply: planned %s, got %s", plan.SSHHostKey, r.HostKeyFingerprint())
	}
	info, err := getRemoteInfo(ctx, r)
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
	}
	arch := remotePlatformName(info.Arch)
	if !strings.EqualFold(info.OS, "linux") || (arch != "amd64" && arch != "arm64") {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("unsupported remote platform %s/%s", info.OS, arch)
	}
	if info.UID != "0" {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, errors.New("root SSH access is required")
	}
	tcp, udp, err := getListeners(ctx, r)
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, err
	}
	if plan.CaddyMode == CaddyModeExisting {
		return applyExistingCaddy(ctx, r, &c, plan)
	}
	var conflicts []Conflict
	if cf := hasForeignListener(tcp, httpsPort(&c), serviceActive(ctx, r, caddyUnit+".service")); cf != nil {
		cf.Protocol = "tcp"
		conflicts = append(conflicts, *cf)
	}
	if cf := hasForeignListener(udp, c.QUICPort, serviceActive(ctx, r, singBoxUnit+".service")); cf != nil {
		cf.Protocol = "udp"
		conflicts = append(conflicts, *cf)
	}
	if len(conflicts) > 0 {
		msg := strings.Join(conflictLines(conflicts), "; ")
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain, Message: "port conflict: " + msg, Checks: []Check{{Name: "ports", OK: false, Detail: msg}}}, errors.New("port conflict before apply: " + msg)
	}

	singBoxData, _, err := fetchRemoteBinary(ctx, &c, "linux", arch, "sing-box")
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("fetch sing-box: %w", err)
	}
	caddyData, _, err := fetchRemoteBinary(ctx, &c, "linux", arch, "caddy")
	if err != nil {
		return &Result{OK: false, Action: "apply", DryRun: false, Domain: c.Domain}, fmt.Errorf("fetch caddy: %w", err)
	}

	state := &applyState{cfg: c, plan: *plan}
	state.manifest = applyManifest{
		AppliedAt: nowFunc().UTC().Format(time.RFC3339),
		Domain:    c.Domain,
		BackupDir: plan.BackupDir,
		Services:  []string{caddyUnit + ".service", singBoxUnit + ".service", certSyncUnit + ".timer"},
		PreviousServices: map[string]bool{
			caddyUnit + ".service":   serviceActive(ctx, r, caddyUnit+".service"),
			singBoxUnit + ".service": serviceActive(ctx, r, singBoxUnit+".service"),
		},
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
	state.access.Port = httpsPort(&c)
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
	state.access.URI = naiveURI(state.access.Username, state.access.Password, c.Domain, httpsPort(&c))

	backupPaths := []string{
		remoteRoot + "/.installed",
		remoteRoot + "/bin/sing-box",
		remoteRoot + "/bin/caddy",
		remoteRoot + "/bin/select-site.sh",
		remoteRoot + "/bin/openflux-relay-cert-sync.sh",
		remoteRoot + "/state/site-template",
		c.SiteRoot + "/index.html",
		remoteEtc + "/caddy.json",
		remoteEtc + "/sing-box.json",
		remoteEtc + "/access.json",
		remoteEtc + "/tls/fullchain.pem",
		remoteEtc + "/tls/privkey.pem",
		"/etc/systemd/system/" + caddyUnit + ".service",
		"/etc/systemd/system/" + singBoxUnit + ".service",
		"/etc/systemd/system/" + certSyncUnit + ".service",
		"/etc/systemd/system/" + certSyncUnit + ".timer",
	}
	for _, name := range templateFiles() {
		backupPaths = append(backupPaths, remoteRoot+"/templates/"+name)
	}
	for _, p := range backupPaths {
		existed, _ := remoteFileExists(ctx, r, p)
		entry := manifestEntry{Path: p, Existed: existed, Mode: defaultModeForPath(p)}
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
	state.changed = true

	fail := func(cause error) (*Result, error) {
		rb, rbErr := rollbackWithRemote(context.Background(), r, &c)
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

	if err := r.WriteFile(ctx, remoteRoot+"/bin/sing-box", singBoxData, 0o755); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, remoteRoot+"/bin/caddy", caddyData, 0o755); err != nil {
		return fail(err)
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
	if err := r.WriteFile(ctx, remoteRoot+"/bin/openflux-relay-cert-sync.sh", renderCertSyncScript(c.Domain), 0o755); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, "/etc/systemd/system/"+certSyncUnit+".service", renderCertSyncService(), 0o644); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, "/etc/systemd/system/"+certSyncUnit+".timer", renderCertSyncTimer(), 0o644); err != nil {
		return fail(err)
	}
	caddyCfg, err := renderCaddyConfig(&c, c.TLSCertPath, c.TLSKeyPath, remoteRoot+"/bin/openflux-relay-cert-sync.sh")
	if err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, remoteEtc+"/caddy.json", caddyCfg, 0o600); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, "/etc/systemd/system/"+caddyUnit+".service", renderSystemdUnit("Caddy HTTPS frontend", remoteRoot+"/bin/caddy run --config "+remoteEtc+"/caddy.json --adapter json", remoteRoot), 0o644); err != nil {
		return fail(err)
	}
	if _, errOut, err := r.Run(ctx, "systemctl daemon-reload && systemctl enable "+shellQuote(caddyUnit+".service")+" >/dev/null && systemctl restart "+shellQuote(caddyUnit+".service")); err != nil {
		return fail(fmt.Errorf("start caddy: %w: %s", err, strings.TrimSpace(errOut)))
	}

	certPath, keyPath := c.TLSCertPath, c.TLSKeyPath
	if certPath == "" || keyPath == "" {
		deadline := time.Now().Add(startupTimeout)
		found := false
		for time.Now().Before(deadline) {
			out, _, err := r.Run(ctx, fmt.Sprintf("find %s/certificates -type f -path '*/%s/%s.crt' -print 2>/dev/null | head -n 1", shellQuote(remoteCaddyDir), c.Domain, c.Domain))
			if err == nil && strings.TrimSpace(out) != "" {
				found = true
				break
			}
			if ctx.Err() != nil {
				return fail(ctx.Err())
			}
			time.Sleep(2 * time.Second)
		}
		if !found {
			diag, _, _ := r.Run(ctx, "systemctl is-active "+shellQuote(caddyUnit+".service")+" || true; journalctl -u "+shellQuote(caddyUnit+".service")+" -n 20 --no-pager 2>/dev/null || true")
			return fail(fmt.Errorf("public TLS certificate was not issued within %s; check DNS/port 443/ACME diagnostics: %s", startupTimeout, strings.TrimSpace(diag)))
		}
		if _, errOut, err := r.Run(ctx, "sh "+shellQuote(remoteRoot+"/bin/openflux-relay-cert-sync.sh")); err != nil {
			return fail(fmt.Errorf("sync certificate: %w: %s", err, strings.TrimSpace(errOut)))
		}
		certPath = remoteEtc + "/tls/fullchain.pem"
		keyPath = remoteEtc + "/tls/privkey.pem"
	}
	singBoxCfg := renderNaiveInbound(c.Domain, state.access.Username, state.access.Password, certPath, keyPath, c.QUICPort)
	if err := r.WriteFile(ctx, remoteEtc+"/sing-box.json", singBoxCfg, 0o600); err != nil {
		return fail(err)
	}
	if err := r.WriteFile(ctx, remoteEtc+"/access.json", mustJSON(state.access), 0o600); err != nil {
		return fail(err)
	}
	if _, errOut, err := r.Run(ctx, shellQuote(remoteRoot+"/bin/sing-box")+" check -c "+shellQuote(remoteEtc+"/sing-box.json")); err != nil {
		return fail(fmt.Errorf("sing-box config check failed: %w: %s", err, strings.TrimSpace(errOut)))
	}
	if err := r.WriteFile(ctx, "/etc/systemd/system/"+singBoxUnit+".service", renderSystemdUnit("sing-box Naive QUIC inbound", remoteRoot+"/bin/sing-box run -c "+remoteEtc+"/sing-box.json", remoteRoot), 0o644); err != nil {
		return fail(err)
	}
	if _, errOut, err := r.Run(ctx, "systemctl daemon-reload && systemctl enable --now "+shellQuote(certSyncUnit+".timer")+" >/dev/null 2>&1 || true; systemctl enable "+shellQuote(singBoxUnit+".service")+" >/dev/null && systemctl restart "+shellQuote(singBoxUnit+".service")); err != nil {
		return fail(fmt.Errorf("start sing-box: %w: %s", err, strings.TrimSpace(errOut)))
	}
	time.Sleep(300 * time.Millisecond)
	if !serviceActive(ctx, r, singBoxUnit+".service") {
		diag, _, _ := r.Run(ctx, "journalctl -u "+shellQuote(singBoxUnit+".service")+" -n 20 --no-pager 2>/dev/null || true")
		return fail(fmt.Errorf("sing-box service did not stay active: %s", strings.TrimSpace(diag)))
	}
	if !serviceActive(ctx, r, caddyUnit+".service") {
		diag, _, _ := r.Run(ctx, "journalctl -u "+shellQuote(caddyUnit+".service")+" -n 20 --no-pager 2>/dev/null || true")
		return fail(fmt.Errorf("caddy service did not stay active: %s", strings.TrimSpace(diag)))
	}
	if err := r.WriteFile(ctx, remoteRoot+"/.installed", []byte("openflux-relay "+SingBoxVersion+" "+CaddyVersion+"\n"), 0o644); err != nil {
		return fail(err)
	}
	manifestData := mustJSON(state.manifest)
	if err := r.WriteFile(ctx, remoteState+"/state/last-apply.json", manifestData, 0o600); err != nil {
		return fail(err)
	}
	accessPath, err := writeLocalAccess(&c, state.access)
	if err != nil {
		return fail(err)
	}
	profile, err := buildProfile(state.access)
	if err != nil {
		return fail(err)
	}
	_ = os.WriteFile(filepath.Join(c.StateDir, "last-apply.json"), manifestData, 0o600)
	httpsP := httpsPort(&c)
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
		Message:    "applied; normal HTTPS on TCP 443 via Caddy, authorized Naive+QUIC on UDP 443 via sing-box",
	}, nil
}

func Rollback(ctx context.Context, cfg *Config) (*Result, error) {
	if cfg == nil {
		return &Result{OK: false, Action: "rollback"}, errors.New("config is nil")
	}
	c := *cfg
	if err := normalizeConfig(&c); err != nil {
		return &Result{OK: false, Action: "rollback"}, err
	}
	if c.DryRun {
		return &Result{OK: true, Action: "rollback", DryRun: true, Message: "dry-run: no remote changes applied", Domain: c.Domain}, nil
	}
	r, err := openRemote(ctx, &c)
	if err != nil {
		return &Result{OK: false, Action: "rollback", DryRun: false, Domain: c.Domain}, err
	}
	defer r.Close()
	return rollbackWithRemote(ctx, r, &c)
}

func rollbackWithRemote(ctx context.Context, r remoteRunner, cfg *Config) (*Result, error) {
	data, ok, err := readOptionalRemote(ctx, r, remoteState+"/state/last-apply.json")
	if err != nil {
		return &Result{OK: false, Action: "rollback"}, err
	}
	if !ok {
		return &Result{OK: false, Action: "rollback"}, errors.New("no rollback manifest found on server")
	}
	var manifest applyManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return &Result{OK: false, Action: "rollback"}, fmt.Errorf("parse rollback manifest: %w", err)
	}
	res := &Result{OK: true, Action: "rollback", Domain: cfg.Domain, BackupDir: manifest.BackupDir}
	if manifest.CaddyMode != CaddyModeExisting {
		if _, errOut, err := r.Run(ctx, fmt.Sprintf("systemctl disable --now %s %s >/dev/null 2>&1 || true; systemctl stop %s %s >/dev/null 2>&1 || true", shellQuote(singBoxUnit+".service"), shellQuote(certSyncUnit+".timer"), shellQuote(singBoxUnit+".service"), shellQuote(caddyUnit+".service"))); err != nil {
			return res, fmt.Errorf("stop services: %w: %s", err, strings.TrimSpace(errOut))
		}
	}
	for i := len(manifest.Entries) - 1; i >= 0; i-- {
		e := manifest.Entries[i]
		if e.Existed {
			b, err := r.ReadFile(ctx, e.BackupPath)
			if err != nil {
				return res, fmt.Errorf("read backup %s: %w", e.BackupPath, err)
			}
			if err := r.WriteFile(ctx, e.Path, b, parseMode(e.Mode, 0o644)); err != nil {
				return res, fmt.Errorf("restore %s: %w", e.Path, err)
			}
			res.Restored = append(res.Restored, e.Path)
		} else {
			if _, errOut, err := r.Run(ctx, "rm -f "+shellQuote(e.Path)); err != nil {
				return res, fmt.Errorf("remove %s: %w: %s", e.Path, err, strings.TrimSpace(errOut))
			}
			res.Removed = append(res.Removed, e.Path)
		}
	}
	if manifest.CaddyMode == CaddyModeExisting && manifest.CaddyService != "" {
		if _, errOut, err := r.Run(ctx, "systemctl reload "+shellQuote(manifest.CaddyService)); err != nil {
			return res, fmt.Errorf("reload existing Caddy after rollback: %w: %s", err, strings.TrimSpace(errOut))
		}
	}
	_, _, _ = r.Run(ctx, "systemctl daemon-reload >/dev/null 2>&1 || true")
	if manifest.PreviousServices[caddyUnit+".service"] {
		if exists, _ := remoteFileExists(ctx, r, "/etc/systemd/system/"+caddyUnit+".service"); exists {
			_, _, _ = r.Run(ctx, "systemctl enable "+shellQuote(caddyUnit+".service")+" >/dev/null 2>&1 || true; systemctl restart "+shellQuote(caddyUnit+".service")+" >/dev/null 2>&1 || true")
		}
	}
	if manifest.PreviousServices[singBoxUnit+".service"] {
		if exists, _ := remoteFileExists(ctx, r, "/etc/systemd/system/"+singBoxUnit+".service"); exists {
			_, _, _ = r.Run(ctx, "systemctl enable "+shellQuote(singBoxUnit+".service")+" >/dev/null 2>&1 || true; systemctl restart "+shellQuote(singBoxUnit+".service")+" >/dev/null 2>&1 || true")
		}
	}
	_, _, _ = r.Run(ctx, "rm -f "+shellQuote(remoteState+"/state/last-apply.json")+"; rmdir --ignore-fail-on-non-empty "+shellQuote(remoteRoot+"/bin")+" "+shellQuote(remoteRoot+"/templates")+" "+shellQuote(remoteRoot+"/state")+" "+shellQuote(remoteRoot+"/site")+" "+shellQuote(remoteRoot)+" "+shellQuote(remoteEtc+"/tls")+" "+shellQuote(remoteEtc)+" "+shellQuote(remoteState+"/state")+" "+shellQuote(remoteState)+" >/dev/null 2>&1 || true")
	res.Message = "rollback complete; previous files restored and newly created files removed"
	return res, nil
}

func conflictLines(conflicts []Conflict) []string {
	var out []string
	for _, c := range conflicts {
		line := c.Protocol + " " + c.Address
		if c.Process != "" {
			line += " " + c.Process
		}
		if c.Detail != "" {
			line += " (" + c.Detail + ")"
		}
		out = append(out, line)
	}
	return out
}

func renderSelectSiteScript(siteRoot string) []byte {
	return []byte(fmt.Sprintf(`#!/bin/sh
set -eu
TEMPLATES=%s
STATE=%s
SITE=%s/index.html
mkdir -p "$TEMPLATES" "$(dirname "$STATE")" "$(dirname "$SITE")"
COUNT=$(find "$TEMPLATES" -maxdepth 1 -type f -name '*.html' | wc -l)
if [ "$COUNT" -lt 1 ]; then
  echo "no site templates deployed" >&2
  exit 1
fi
ID=""
if [ -s "$STATE" ]; then
  ID=$(cat "$STATE" | tr -d ' \r\n')
fi
if [ -z "$ID" ] || [ ! -f "$TEMPLATES/$ID.html" ]; then
  RAND=$(od -An -N4 -tu4 /dev/urandom | tr -d ' ')
  ID=$(printf '%%02d' $((RAND %% COUNT + 1)))
  echo "$ID" > "$STATE"
fi
cp -f "$TEMPLATES/$ID.html" "$SITE"
chmod 0644 "$SITE"
printf '%%s\n' "$ID"
`, shellQuote(remoteRoot+"/templates"), shellQuote(remoteRoot+"/state/site-template"), shellQuote(siteRoot)))
}

func defaultModeForPath(p string) string {
	if strings.HasSuffix(p, "/sing-box") || strings.HasSuffix(p, "/caddy") || strings.HasSuffix(p, ".sh") {
		return "0755"
	}
	if strings.HasSuffix(p, ".json") || strings.HasSuffix(p, ".pem") || strings.Contains(p, "privkey") || strings.Contains(p, "access.json") {
		return "0600"
	}
	return "0644"
}

func parseMode(s string, fallback uint32) uint32 {
	if s == "" {
		return fallback
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return fallback
	}
	return uint32(v)
}
