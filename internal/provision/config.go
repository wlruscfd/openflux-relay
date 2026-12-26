package provision

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	SingBoxVersion = "1.14.11"
	CaddyVersion   = "2.11.9"

	remoteRoot     = "/opt/openflux-relay"
	remoteEtc      = "/etc/openflux-relay"
	remoteState    = "/var/lib/openflux-relay"
	remoteCaddyDir = "/var/lib/openflux-relay/caddy"
	singBoxUnit    = "openflux-relay-singbox"
	caddyUnit      = "openflux-relay-caddy"
	certSyncUnit   = "openflux-relay-cert-sync"

	defaultRemoteSiteRoot = "/opt/openflux-relay/site"
	defaultListen443      = ":443"
	defaultQUICPort       = 443
	defaultSSHPort        = 22
	defaultSSHUser        = "root"
)

type asset struct {
	GOOS    string
	GOARCH  string
	URL     string
	SHA256  string
	Archive string
}

var singBoxAssets = []asset{
	{"linux", "amd64", "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-linux-amd64.tar.gz", "4ee312005becc6cdb9315508f42238d2908eac62cde895d2000aa278ec7feeec", "tar.gz"},
	{"linux", "arm64", "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-linux-arm64.tar.gz", "ec4d676f4f92b6f75065eb9b8e5ea9a3f4181d0624ba1517b5bebd4409bf4182", "tar.gz"},
	{"windows", "amd64", "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-windows-amd64.zip", "8cccfc8e6c8f1fe5c52095f62140b86c0b507a94b94010db4281b7dec7c27405", "zip"},
	{"windows", "arm64", "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-windows-arm64.zip", "a5f7c429fd35d258310f47ecd5a2ba94e1758dd41ae7ef2608072389010c3312", "zip"},
	{"darwin", "amd64", "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-darwin-amd64.tar.gz", "", "tar.gz"},
	{"darwin", "arm64", "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-darwin-arm64.tar.gz", "", "tar.gz"},
}

var caddyAssets = []asset{
	{"linux", "amd64", "https://github.com/caddyserver/caddy/releases/download/v2.11.9/caddy_2.11.9_linux_amd64.tar.gz", "5b8cb7faf8726a2028ad96a66e54e6e81e8f361bc6175e5d22bbd997cc5177fb", "tar.gz"},
	{"linux", "arm64", "https://github.com/caddyserver/caddy/releases/download/v2.11.9/caddy_2.11.9_linux_arm64.tar.gz", "5e377cff994fc9362a6fcf695c53f226cfca3a3ef85bd3a3687cf252d6310165", "tar.gz"},
	{"windows", "amd64", "https://github.com/caddyserver/caddy/releases/download/v2.11.9/caddy_2.11.9_windows_amd64.zip", "ad93112d335ee687100c4c9f11bced16ca590377976b7fe7883882b9e797e472", "zip"},
}

func findAsset(list []asset, goos, goarch string) (asset, error) {
	for _, a := range list {
		if a.GOOS == goos && a.GOARCH == goarch && a.SHA256 != "" {
			return a, nil
		}
	}
	return asset{}, fmt.Errorf("unsupported platform %s/%s", goos, goarch)
}

func normalizeConfig(cfg *Config) error {
	if cfg == nil {
		return errors.New("config is nil")
	}
	cfg.Domain = strings.TrimSpace(strings.ToLower(cfg.Domain))
	if cfg.Domain == "" {
		return errors.New("domain is required")
	}
	if strings.ContainsAny(cfg.Domain, " /:\\") {
		return fmt.Errorf("invalid domain %q", cfg.Domain)
	}
	if cfg.ServerAddr == "" {
		return errors.New("server address is required")
	}
	if _, _, err := splitHostPortDefault(cfg.ServerAddr, 0); err != nil {
		return fmt.Errorf("invalid server address: %w", err)
	}
	if cfg.SSHUser == "" {
		cfg.SSHUser = defaultSSHUser
	}
	if cfg.SSHPort == 0 {
		cfg.SSHPort = defaultSSHPort
	}
	if cfg.KnownHostsPath == "" {
		return errors.New("known_hosts path is required for strict SSH host key verification")
	}
	if _, err := os.Stat(cfg.KnownHostsPath); err != nil {
		return fmt.Errorf("known_hosts: %w", err)
	}
	if cfg.SiteRoot == "" {
		cfg.SiteRoot = defaultRemoteSiteRoot
	}
	if cfg.Listen443 == "" {
		cfg.Listen443 = defaultListen443
	}
	if _, err := parseListenPort(cfg.Listen443, 443, false); err != nil {
		return fmt.Errorf("listen_443: %w", err)
	}
	if cfg.QUICPort == 0 {
		cfg.QUICPort = defaultQUICPort
	}
	if cfg.QUICPort < 1 || cfg.QUICPort > 65535 {
		return fmt.Errorf("invalid quic_port %d", cfg.QUICPort)
	}
	if (cfg.TLSCertPath == "") != (cfg.TLSKeyPath == "") {
		return errors.New("tls_cert_path and tls_key_path must be set together")
	}
	cfg.CaddyMode = strings.ToLower(strings.TrimSpace(cfg.CaddyMode))
	if cfg.CaddyMode == "" {
		cfg.CaddyMode = CaddyModeAuto
	}
	switch cfg.CaddyMode {
	case CaddyModeAuto, CaddyModeClean, CaddyModeExisting:
	default:
		return fmt.Errorf("invalid caddy_mode %q (use auto, clean or existing)", cfg.CaddyMode)
	}
	if cfg.CaddyMode == CaddyModeExisting && cfg.Domain == "" {
		return errors.New("domain is required for existing caddy mode")
	}
	if cfg.StateDir == "" {
		base, err := os.UserConfigDir()
		if err != nil || base == "" {
			base = os.TempDir()
		}
		cfg.StateDir = filepath.Join(base, "openflux-relay")
	}
	return nil
}

func splitHostPortDefault(addr string, defaultPort int) (string, int, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", 0, errors.New("empty address")
	}
	if h, p, err := net.SplitHostPort(addr); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", 0, fmt.Errorf("invalid port %q", p)
		}
		return h, n, nil
	}
	if strings.Count(addr, ":") > 1 && !strings.HasPrefix(addr, "[") {
		return addr, defaultPort, nil
	}
	if strings.Contains(addr, ":") {
		h, p, err := net.SplitHostPort(addr)
		if err != nil {
			return "", 0, err
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return "", 0, err
		}
		return h, n, nil
	}
	return addr, defaultPort, nil
}

func parseListenPort(addr string, defaultPort int, allowBare bool) (int, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return defaultPort, nil
	}
	if _, p, err := net.SplitHostPort(addr); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("invalid port %q", p)
		}
		return n, nil
	}
	if allowBare || !strings.Contains(addr, ":") {
		n, err := strconv.Atoi(addr)
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("invalid port %q", addr)
		}
		return n, nil
	}
	return 0, fmt.Errorf("invalid listen address %q", addr)
}

func httpsPort(cfg *Config) int {
	p, err := parseListenPort(cfg.Listen443, 443, true)
	if err != nil {
		return 443
	}
	return p
}

func defaultLookupIP(host string) ([]string, error) {
	addrs, err := net.DefaultResolver.LookupHost(context.Background(), host)
	if err != nil {
		return nil, err
	}
	return addrs, nil
}

func defaultRandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return b, err
}

func randomPassword() (string, error) {
	b, err := randomBytesFunc(24)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func generateAccess(cfg *Config, templateID string) (accessFile, error) {
	user := cfg.NaiveUsername
	if user == "" {
		user = "ofx"
	}
	pass := cfg.NaivePassword
	if pass == "" {
		var err error
		pass, err = randomPassword()
		if err != nil {
			return accessFile{}, err
		}
	}
	p := httpsPort(cfg)
	uri := naiveURI(user, pass, cfg.Domain, p)
	return accessFile{
		Domain:     cfg.Domain,
		Port:       p,
		QUICPort:   cfg.QUICPort,
		Username:   user,
		Password:   pass,
		URI:        uri,
		TemplateID: templateID,
	}, nil
}

func naiveURI(user, pass, domain string, port int) string {
	return "quic://" + url.UserPassword(user, pass).String() + "@" + domain + ":" + strconv.Itoa(port) + "#openflux-relay"
}

func buildProfile(access accessFile) (*Profile, error) {
	uri := naiveURI(access.Username, access.Password, access.Domain, access.Port)
	outbound := map[string]any{
		"type":        "naive",
		"tag":         "naive-out",
		"server":      access.Domain,
		"server_port": access.QUICPort,
		"username":    access.Username,
		"password":    access.Password,
		"quic":        true,
		"tls": map[string]any{
			"enabled":     true,
			"server_name": access.Domain,
		},
	}
	raw, err := json.Marshal(outbound)
	if err != nil {
		return nil, err
	}
	return &Profile{
		URI:          uri,
		Domain:       access.Domain,
		Port:         access.QUICPort,
		Username:     access.Username,
		Password:     access.Password,
		Outbound:     raw,
		LoopbackNote: "socks5://127.0.0.1:<free-port> via sing-box mixed/socks inbound with route.final=naive-out",
	}, nil
}

func shuffleTemplateID() (string, error) {
	b, err := randomBytesFunc(4)
	if err != nil {
		return "", err
	}
	n := int(b[0])%len(templateFiles()) + 1
	return fmt.Sprintf("%02d", n), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

func sanitizeLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func localPlatform() (string, string) {
	return runtime.GOOS, runtime.GOARCH
}

func remotePlatformName(uname string) string {
	switch strings.ToLower(strings.TrimSpace(uname)) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return strings.ToLower(strings.TrimSpace(uname))
}

func ensureEmbeddedTemplates() error {
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		return err
	}
	if len(entries) < 9 {
		return fmt.Errorf("expected about 10 templates, found %d", len(entries))
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".html") {
			return fmt.Errorf("unexpected template entry %s", e.Name())
		}
	}
	return nil
}

func templateNames() ([]string, error) {
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".html") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return nil, fs.ErrNotExist
	}
	return names, nil
}

func templateFiles() []string {
	names, err := templateNames()
	if err != nil || len(names) == 0 {
		return []string{"01.html"}
	}
	return names
}

func templateContent(id string) ([]byte, error) {
	names := templateFiles()
	for _, n := range names {
		if strings.TrimSuffix(n, ".html") == id {
			return templateFS.ReadFile("templates/" + n)
		}
	}
	return nil, fmt.Errorf("unknown template %q", id)
}

func validateTemplateID(id string) bool {
	_, err := templateContent(id)
	return err == nil
}

func renderNaiveInbound(domain, user, pass, certPath, keyPath string, listenPort int) []byte {
	cfg := map[string]any{
		"log": map[string]any{"level": "info"},
		"inbounds": []any{
			map[string]any{
				"type":        "naive",
				"tag":         "naive-in",
				"listen":      "0.0.0.0",
				"listen_port": listenPort,
				"network":     "udp",
				"users": []any{
					map[string]any{"username": user, "password": pass},
				},
				"quic_congestion_control": "bbr",
				"tls": map[string]any{
					"enabled":          true,
					"server_name":      domain,
					"certificate_path": certPath,
					"key_path":         keyPath,
				},
			},
		},
		"outbounds": []any{
			map[string]any{"type": "direct", "tag": "direct"},
		},
	}
	return mustJSON(cfg)
}

func renderCaddyConfig(cfg *Config, certPath, keyPath, syncScript string) ([]byte, error) {
	domain := cfg.Domain
	listen := cfg.Listen443
	if listen == "" {
		listen = defaultListen443
	}
	routes := []any{
		map[string]any{
			"match": []any{map[string]any{"host": []string{domain}}},
			"handle": []any{
				map[string]any{"handler": "subroute", "routes": []any{
					map[string]any{
						"handle": buildSiteHandles(cfg),
					},
				}},
			},
			"terminal": true,
		},
	}
	tlsApp := map[string]any{
		"automation": map[string]any{
			"policies": []any{
				map[string]any{
					"subjects": []string{domain},
					"issuers": []any{
						map[string]any{
							"module": "acme",
							"challenges": map[string]any{
								"http": map[string]any{"disabled": true},
							},
						},
					},
				},
			},
		},
	}
	if certPath != "" && keyPath != "" {
		tlsApp["certificates"] = map[string]any{
			"load_files": []any{
				map[string]any{"certificate": certPath, "key": keyPath},
			},
		}
		tlsApp["automation"] = map[string]any{
			"policies": []any{
				map[string]any{"subjects": []string{domain}, "issuers": []any{}},
			},
		}
	}
	root := map[string]any{
		"admin":   map[string]any{"disabled": true},
		"storage": map[string]any{"module": "file_system", "root": remoteCaddyDir},
		"apps": map[string]any{
			"http": map[string]any{
				"servers": map[string]any{
					"openflux-relay": map[string]any{
						"listen":    []string{listen},
						"protocols": []string{"h1", "h2"},
						"routes":    routes,
						"automatic_https": map[string]any{
							"disable_redirects": true,
						},
					},
				},
			},
			"tls": tlsApp,
		},
	}
	return mustJSON(root), nil
}

func buildSiteHandles(cfg *Config) []any {
	var handles []any
	if cfg.Upstream != "" {
		upstream := strings.TrimRight(cfg.Upstream, "/")
		transport := map[string]any{}
		if strings.HasPrefix(upstream, "http://") {
			upstream = strings.TrimPrefix(upstream, "http://")
			transport["protocol"] = "http"
		} else if strings.HasPrefix(upstream, "https://") {
			upstream = strings.TrimPrefix(upstream, "https://")
			transport["protocol"] = "http"
			transport["tls"] = map[string]any{}
		}
		handler := map[string]any{
			"handler": "reverse_proxy",
			"upstreams": []any{
				map[string]any{"dial": upstream},
			},
		}
		if len(transport) > 0 {
			handler["transport"] = transport
		}
		handles = append(handles, handler)
	} else {
		handles = append(handles,
			map[string]any{"handler": "vars", "root": cfg.SiteRoot},
			map[string]any{"handler": "file_server", "index_names": []string{"index.html"}},
		)
	}
	return handles
}

func renderCaddyfileAlternative(cfg *Config) string {
	return fmt.Sprintf("{\n  auto_https disable_redirects\n  admin off\n  storage file_system %s\n}\n%s {\n  tls {\n    issuer acme {\n      disable_http_challenge\n    }\n  }\n  root * %s\n  file_server\n}\n", remoteCaddyDir, cfg.Domain, cfg.SiteRoot)
}

func renderSystemdUnit(name, execStart, workDir string) []byte {
	return []byte(fmt.Sprintf("[Unit]\nDescription=OpenFlux Relay %s\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=simple\nExecStart=%s\nRestart=on-failure\nRestartSec=3\nWorkingDirectory=%s\nLimitNOFILE=1048576\n\n[Install]\nWantedBy=multi-user.target\n", name, execStart, workDir))
}

func renderCertSyncScript(domain string) []byte {
	return []byte(fmt.Sprintf(`#!/bin/sh
set -eu
DOMAIN=%s
SRC_DIR=%s/certificates
DST_DIR=%s/tls
mkdir -p "$DST_DIR"
CERT=$(find "$SRC_DIR" -type f -path "*/$DOMAIN/$DOMAIN.crt" -print 2>/dev/null | head -n 1 || true)
KEY=$(find "$SRC_DIR" -type f -path "*/$DOMAIN/$DOMAIN.key" -print 2>/dev/null | head -n 1 || true)
if [ -z "$CERT" ] || [ -z "$KEY" ]; then
  exit 0
fi
CHANGED=0
if [ ! -f "$DST_DIR/fullchain.pem" ] || ! cmp -s "$CERT" "$DST_DIR/fullchain.pem"; then
  cp -f "$CERT" "$DST_DIR/fullchain.pem.tmp"
  chmod 0644 "$DST_DIR/fullchain.pem.tmp"
  mv -f "$DST_DIR/fullchain.pem.tmp" "$DST_DIR/fullchain.pem"
  CHANGED=1
fi
if [ ! -f "$DST_DIR/privkey.pem" ] || ! cmp -s "$KEY" "$DST_DIR/privkey.pem"; then
  cp -f "$KEY" "$DST_DIR/privkey.pem.tmp"
  chmod 0600 "$DST_DIR/privkey.pem.tmp"
  mv -f "$DST_DIR/privkey.pem.tmp" "$DST_DIR/privkey.pem"
  CHANGED=1
fi
if [ "$CHANGED" = 1 ]; then
  systemctl try-restart openflux-relay-singbox.service >/dev/null 2>&1 || true
fi
`, shellQuote(domain), shellQuote(remoteCaddyDir), shellQuote(remoteEtc)))
}

func renderCertSyncService() []byte {
	return []byte("[Unit]\nDescription=Sync OpenFlux Relay TLS certificate from Caddy\n\n[Service]\nType=oneshot\nExecStart=/opt/openflux-relay/bin/openflux-relay-cert-sync.sh\n")
}

func renderCertSyncTimer() []byte {
	return []byte("[Unit]\nDescription=Sync OpenFlux Relay TLS certificate from Caddy\n\n[Timer]\nOnBootSec=1min\nOnUnitActiveSec=1min\nAccuracySec=10s\n\n[Install]\nWantedBy=timers.target\n")
}

func parsePortListeners(output string) (tcp []listenerLine, udp []listenerLine) {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	mode := "tcp"
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "--udp--" {
			mode = "udp"
			continue
		}
		if line == "" || strings.HasPrefix(line, "State") || strings.HasPrefix(line, "Netid") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		local := fields[3]
		if mode == "tcp" && len(fields) >= 4 {
			if fields[0] == "tcp" || fields[0] == "LISTEN" {
				if fields[0] == "LISTEN" {
					local = fields[3]
				} else {
					local = fields[3]
				}
			}
		}
		proc := ""
		for _, f := range fields {
			if strings.Contains(f, "users:") {
				proc = f
				break
			}
		}
		item := listenerLine{Address: local, Process: proc, Raw: line}
		if mode == "tcp" {
			tcp = append(tcp, item)
		} else {
			udp = append(udp, item)
		}
	}
	return tcp, udp
}

type listenerLine struct {
	Address string
	Process string
	Raw     string
}

func listenerPort(addr string) int {
	addr = strings.TrimSpace(addr)
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		p := strings.TrimSpace(addr[i+1:])
		if j := strings.IndexAny(p, "%"); j >= 0 {
			p = p[:j]
		}
		n, err := strconv.Atoi(p)
		if err == nil {
			return n
		}
	}
	return 0
}

func listenerHost(addr string) string {
	addr = strings.TrimSpace(addr)
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		h := strings.Trim(addr[:i], "[]")
		if h == "" || h == "*" || h == "0.0.0.0" || h == "::" {
			return ""
		}
		return h
	}
	return addr
}

func hasForeignListener(lines []listenerLine, port int, allowSelf bool) *Conflict {
	for _, l := range lines {
		if listenerPort(l.Address) != port {
			continue
		}
		if allowSelf && isOwnProcess(l.Process) {
			continue
		}
		proto := "tcp"
		if strings.Contains(l.Raw, "UNCONN") || strings.Contains(l.Raw, "udp") {
			proto = "udp"
		}
		detail := l.Raw
		if l.Process == "" {
			detail += " (process owner unavailable; run as root for details)"
		}
		return &Conflict{Protocol: proto, Address: l.Address, Process: l.Process, Detail: detail}
	}
	return nil
}

func isOwnProcess(proc string) bool {
	s := strings.ToLower(proc)
	return strings.Contains(s, "openflux-relay") || strings.Contains(s, "caddy") || strings.Contains(s, "sing-box")
}

func decodeAccessJSON(data []byte) (accessFile, error) {
	var a accessFile
	if err := json.Unmarshal(data, &a); err != nil {
		return a, err
	}
	return a, nil
}

func writeLocalAccess(cfg *Config, access accessFile) (string, error) {
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(cfg.StateDir, "access.json")
	if err := os.WriteFile(path, mustJSON(access), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func loadLocalAccess(cfg *Config) (accessFile, string, error) {
	path := filepath.Join(cfg.StateDir, "access.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return accessFile{}, path, err
	}
	a, err := decodeAccessJSON(data)
	return a, path, err
}
