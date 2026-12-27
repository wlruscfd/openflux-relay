package provision

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type fakeRemote struct {
	mu                sync.Mutex
	files             map[string][]byte
	modes             map[string]uint32
	tcp               string
	udp               string
	services          map[string]bool
	failRestart       map[string]bool
	commands          []string
	fingerprint       string
	caddyDetected     bool
	caddyForwardProxy bool
	caddyVersion      string
	caddyConfig       string
	caddyService      string
	caddyGroup        string
	failValidate      bool
	failReload        bool
	caddyReloads      int
	caddyStops        int
}

func newFakeRemote() *fakeRemote {
	return &fakeRemote{files: map[string][]byte{}, modes: map[string]uint32{}, services: map[string]bool{}, failRestart: map[string]bool{}, fingerprint: "SHA256:fakehostkey", caddyVersion: "v2.11.7", caddyConfig: "/etc/caddy/Caddyfile", caddyService: "caddy.service", caddyGroup: "caddy"}
}

func (f *fakeRemote) HostKeyFingerprint() string { return f.fingerprint }
func (f *fakeRemote) Close() error               { return nil }

func quoteArgs(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '\'' {
			continue
		}
		j := i + 1
		for j < len(s) && s[j] != '\'' {
			j++
		}
		if j < len(s) {
			out = append(out, s[i+1:j])
			i = j
		}
	}
	return out
}

func (f *fakeRemote) Run(ctx context.Context, script string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, script)
	switch {
	case strings.Contains(script, "uname -s") && strings.Contains(script, "uname -m"):
		return "os=Linux\narch=x86_64\nuid=0\nsystemctl=/usr/bin/systemctl\nss=/usr/bin/ss\n", "", nil
	case strings.Contains(script, "OFX-INSPECT-CADDY"):
		detected := "0"
		if f.caddyDetected {
			detected = "1"
		}
		fp := "0"
		if f.caddyForwardProxy {
			fp = "1"
		}
		return "detected=" + detected + "\npid=" + func() string {
			if f.caddyDetected {
				return "73980"
			}
			return ""
		}() + "\nbinary=/usr/bin/caddy\nversion=" + f.caddyVersion + "\nforward_proxy=" + fp + "\nconfig=" + f.caddyConfig + "\nservice=" + f.caddyService + "\nuser=caddy\ngroup=" + f.caddyGroup + "\nconfig_mode=644\n", "", nil
	case strings.Contains(script, "--udp--"):
		return f.tcp + "\n--udp--\n" + f.udp, "", nil
	case strings.Contains(script, "systemctl is-active"):
		args := quoteArgs(script)
		unit := args[len(args)-1]
		if f.services[unit] || (f.caddyDetected && unit == f.caddyService) {
			return "active\n", "", nil
		}
		return "inactive\n", "", nil
	case strings.Contains(script, " validate --config "):
		if f.failValidate {
			return "", "validate failed: synthetic caddy error", errors.New("exit status 1")
		}
		return "Valid configuration\n", "", nil
	case strings.Contains(script, "systemctl reload "):
		args := quoteArgs(script)
		unit := args[len(args)-1]
		if unit == f.caddyService {
			f.caddyReloads++
			if f.failReload {
				return "", "reload failed", errors.New("exit status 1")
			}
		}
		return "", "", nil
	case strings.Contains(script, "systemctl stop '"+f.caddyService+"'") || strings.Contains(script, "systemctl stop \\\""+f.caddyService+"\\\""):
		f.caddyStops++
		return "", "", nil
	case strings.Contains(script, "if [ -e "):
		args := quoteArgs(script)
		path := args[0]
		_, ok := f.files[path]
		if ok {
			return "yes", "", nil
		}
		return "no", "", nil
	case strings.Contains(script, "rm -f "):
		for _, p := range quoteArgs(script) {
			if strings.HasPrefix(p, "/") {
				delete(f.files, p)
			}
		}
		return "", "", nil
	case strings.Contains(script, "select-site.sh") && strings.Contains(script, "sh "):
		statePath := remoteRoot + "/state/site-template"
		tmplDir := remoteRoot + "/templates"
		id := strings.TrimSpace(string(f.files[statePath]))
		if id == "" || f.files[tmplDir+"/"+id+".html"] == nil {
			id = "01"
			f.files[statePath] = []byte(id + "\n")
		}
		data := f.files[tmplDir+"/"+id+".html"]
		if data == nil {
			return "", "missing template", errors.New("missing template")
		}
		sitePath := defaultRemoteSiteRoot + "/index.html"
		if _, ok := f.files[sitePath]; ok {
			f.files[sitePath] = append([]byte{}, data...)
		}
		return id + "\n", "", nil
	case strings.Contains(script, "openflux-relay-cert-sync.sh"):
		if cert, ok := f.files[remoteEtc+"/tls/fullchain.pem"]; ok && len(cert) > 0 {
			return "", "", nil
		}
		f.files[remoteEtc+"/tls/fullchain.pem"] = []byte("CERT")
		f.files[remoteEtc+"/tls/privkey.pem"] = []byte("KEY")
		return "", "", nil
	case strings.Contains(script, "/certificates") && strings.Contains(script, "find "):
		if cert, ok := f.files["__cert__"]; ok && len(cert) > 0 {
			return string(cert) + "\n", "", nil
		}
		return "", "", nil
	case strings.Contains(script, " check -c "):
		if f.files["__check_fail__"] != nil {
			return "", "invalid config", errors.New("exit status 1")
		}
		return "", "", nil
	case strings.Contains(script, "journalctl"):
		return "diagnostic journal", "", nil
	case strings.Contains(script, "systemctl"):
		for _, unit := range []string{caddyUnit + ".service", singBoxUnit + ".service"} {
			if strings.Contains(script, "restart '"+unit+"'") || strings.Contains(script, "start '"+unit+"'") {
				if !f.failRestart[unit] {
					f.services[unit] = true
				}
			}
			if strings.Contains(script, "stop '"+unit+"'") {
				f.services[unit] = false
			}
		}
		if strings.Contains(script, "is-active") {
			return "inactive\n", "", nil
		}
		return "", "", nil
	case strings.Contains(script, "cp -f") || strings.Contains(script, "mkdir -p"):
		return "", "", nil
	default:
		return "", "", nil
	}
}

func (f *fakeRemote) RunInput(ctx context.Context, script string, input []byte) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, script)
	if strings.Contains(script, "cat >") {
		re := regexp.MustCompile(`mv -f '([^']*)' '([^']*)'`)
		m := re.FindStringSubmatch(script)
		if len(m) == 3 {
			f.files[m[2]] = append([]byte{}, input...)
			return nil, "", nil
		}
	}
	return []byte(""), "", nil
}

func (f *fakeRemote) WriteFile(ctx context.Context, path string, data []byte, mode uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = append([]byte{}, data...)
	f.modes[path] = mode
	return nil
}

func (f *fakeRemote) ReadFile(ctx context.Context, path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.files[path]
	if !ok {
		return nil, fmt.Errorf("no such file: %s", path)
	}
	return append([]byte{}, b...), nil
}

func makeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		data := files[n]
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[n]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func setupFakeApplyEnv(t *testing.T) (*fakeRemote, *Config, func()) {
	t.Helper()
	dir := t.TempDir()
	known := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(known, []byte("relay.test ssh-ed25519 AAAA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	singArchive := makeTarGz(t, map[string][]byte{
		"sing-box-1.14.11-linux-amd64/sing-box":     []byte("fake-sing-box-binary"),
		"sing-box-1.14.11-linux-amd64/libcronet.so": []byte("fake-libcronet"),
	})
	caddyArchive := makeTarGz(t, map[string][]byte{
		"caddy": []byte("fake-caddy-binary"),
	})
	singSHA := shaHex(singArchive)
	caddySHA := shaHex(caddyArchive)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sing-box.tar.gz":
			w.Write(singArchive)
		case "/caddy.tar.gz":
			w.Write(caddyArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	oldCaddy := append([]asset{}, caddyAssets...)
	for i := range caddyAssets {
		if caddyAssets[i].GOOS == "linux" && caddyAssets[i].GOARCH == "amd64" {
			caddyAssets[i] = asset{"linux", "amd64", ts.URL + "/caddy.tar.gz", caddySHA, "tar.gz"}
		}
	}
	oldOpen := openRemoteFunc
	oldLookup := lookupIPFunc
	oldRand := randomBytesFunc
	oldNow := nowFunc
	fake := newFakeRemote()
	fake.files[remoteEtc+"/cert.pem"] = []byte("PUBLIC CERT")
	fake.files[remoteEtc+"/key.pem"] = []byte("PUBLIC KEY")
	fake.files[remoteCaddyDir+"/certificates/acme-v02.api.letsencrypt.org-directory/relay.test/relay.test.crt"] = []byte("CADDY CERT")
	fake.files[remoteCaddyDir+"/certificates/acme-v02.api.letsencrypt.org-directory/relay.test/relay.test.key"] = []byte("CADDY KEY")
	fake.files["__cert__"] = []byte(remoteCaddyDir + "/certificates/acme-v02.api.letsencrypt.org-directory/relay.test/relay.test.crt")
	openRemoteFunc = func(ctx context.Context, cfg *Config) (remoteRunner, error) { return fake, nil }
	lookupIPFunc = func(host string) ([]string, error) {
		if host == "relay.test" || host == "203.0.113.10" {
			return []string{"203.0.113.10"}, nil
		}
		return nil, fmt.Errorf("unexpected lookup %s", host)
	}
	randomBytesFunc = func(n int) ([]byte, error) {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i)
		}
		return b, nil
	}
	nowFunc = func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }
	cfg := &Config{
		Domain:         "relay.test",
		ServerAddr:     "203.0.113.10",
		SSHUser:        "root",
		SSHKeyPath:     filepath.Join(dir, "id"),
		KnownHostsPath: known,
		SiteRoot:       defaultRemoteSiteRoot,
		StateDir:       filepath.Join(dir, "state"),
		SingBoxURL:     ts.URL + "/sing-box.tar.gz",
		SingBoxSHA256:  singSHA,
		Listen443:      ":443",
		QUICPort:       443,
	}
	cleanup := func() {
		ts.Close()
		openRemoteFunc = oldOpen
		lookupIPFunc = oldLookup
		randomBytesFunc = oldRand
		nowFunc = oldNow
		caddyAssets = oldCaddy
	}
	return fake, cfg, cleanup
}

func TestConfigGenerationNoFallback(t *testing.T) {
	if err := ensureEmbeddedTemplates(); err != nil {
		t.Fatal(err)
	}
	names, err := templateNames()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 10 {
		t.Fatalf("expected 10 templates, got %d", len(names))
	}
	seen := map[string]bool{}
	for _, n := range names {
		b, err := templateFS.ReadFile("templates/" + n)
		if err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(string(b))
		if !strings.Contains(low, "<!doctype html>") || !strings.Contains(low, "</html>") {
			t.Fatalf("template %s is not complete html", n)
		}
		if strings.Contains(low, "http://") || strings.Contains(low, "https://") {
			t.Fatalf("template %s references external URL", n)
		}
		if seen[string(b)] {
			t.Fatalf("duplicate template content %s", n)
		}
		seen[string(b)] = true
	}
	cfg := &Config{Domain: "relay.test", Listen443: ":443", QUICPort: 443, SiteRoot: defaultRemoteSiteRoot}
	raw := string(renderNaiveInbound("relay.test", "u", "p", "/etc/tls/fullchain.pem", "/etc/tls/privkey.pem", 443))
	if strings.Contains(raw, "fallback") {
		t.Fatal("naive inbound must not contain unsupported fallback field")
	}
	for _, want := range []string{`"type": "naive"`, `"network": "udp"`, `"listen_port": 443`, `"certificate_path": "/etc/tls/fullchain.pem"`, `"key_path": "/etc/tls/privkey.pem"`, `"quic_congestion_control": "bbr"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("naive config missing %s: %s", want, raw)
		}
	}
	caddyRaw, err := renderCaddyConfig(cfg, "", "", "/opt/openflux-relay/bin/cert-sync.sh")
	if err != nil {
		t.Fatal(err)
	}
	cs := string(caddyRaw)
	for _, want := range []string{":443", `"h1"`, `"h2"`, `"disable_redirects": true`, `"module": "acme"`, `"disabled": true`, `"root": "/opt/openflux-relay/site"`} {
		if !strings.Contains(cs, want) {
			t.Fatalf("caddy config missing %s: %s", want, cs)
		}
	}
	customCaddy, err := renderCaddyConfig(cfg, "/certs/full.pem", "/certs/key.pem", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(customCaddy), `"load_files"`) || !strings.Contains(string(customCaddy), "/certs/full.pem") {
		t.Fatal("custom TLS cert paths missing from Caddy config")
	}
	profile, err := buildProfile(accessFile{Domain: "relay.test", Port: 443, QUICPort: 443, Username: "u", Password: "p w"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(profile.URI, "quic://u:p%20w@relay.test:443") {
		t.Fatalf("unexpected URI %s", profile.URI)
	}
	if !strings.Contains(string(profile.Outbound), `"quic":true`) || strings.Contains(string(profile.Outbound), "certificate") {
		t.Fatalf("unexpected outbound profile %s", profile.Outbound)
	}
}

func TestPlanConflictAndSafePreflight(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	fake.tcp = `LISTEN 0 4096 0.0.0.0:443 0.0.0.0:* users:(("nginx",pid=99,fd=4))`
	plan, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ready {
		t.Fatal("plan must not be ready with foreign TCP 443 listener")
	}
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].Protocol != "tcp" || !strings.Contains(plan.Conflicts[0].Process, "nginx") {
		t.Fatalf("unexpected conflicts: %+v", plan.Conflicts)
	}
	if len(plan.Diagnostics) == 0 || !strings.Contains(strings.Join(plan.Diagnostics, " "), "TCP 443 is busy") {
		t.Fatalf("missing diagnostics: %+v", plan.Diagnostics)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err == nil || res == nil || res.OK {
		t.Fatal("apply must refuse non-ready plan")
	}
	if len(fake.files) == 0 {
		t.Fatal("test setup invalid")
	}
	for _, cmd := range fake.commands {
		if strings.Contains(cmd, "stop") || strings.Contains(cmd, "disable") {
			t.Fatalf("preflight/refusal must not stop foreign service: %s", cmd)
		}
	}
	fake2 := newFakeRemote()
	fake2.udp = `UNCONN 0 0 0.0.0.0:443 0.0.0.0:* users:(("quic-go",pid=42,fd=7))`
	openRemoteFunc = func(ctx context.Context, cfg *Config) (remoteRunner, error) { return fake2, nil }
	plan2, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Ready || len(plan2.Conflicts) != 1 || plan2.Conflicts[0].Protocol != "udp" {
		t.Fatalf("expected UDP conflict, got %+v", plan2)
	}
}

func TestApplyPreservesTemplateAndCredentials(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	fake.files[defaultRemoteSiteRoot+"/index.html"] = []byte("OLD SITE")
	plan, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Ready || plan.TemplateID == "" || plan.DryRun {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err != nil || !res.OK || res.TemplateID != plan.TemplateID || res.Profile == nil {
		t.Fatalf("apply failed: %v %+v", err, res)
	}
	sel1 := strings.TrimSpace(string(fake.files[remoteRoot+"/state/site-template"]))
	accessData, err := os.ReadFile(filepath.Join(cfg.StateDir, "access.json"))
	if err != nil {
		t.Fatal(err)
	}
	access1, err := decodeAccessJSON(accessData)
	if err != nil || access1.Username == "" || access1.Password == "" || access1.TemplateID != sel1 {
		t.Fatalf("unexpected local access: %v %+v", err, access1)
	}
	sbCfg := string(fake.files[remoteEtc+"/sing-box.json"])
	if strings.Contains(sbCfg, "fallback") || !strings.Contains(sbCfg, `"network": "udp"`) {
		t.Fatalf("unexpected sing-box config: %s", sbCfg)
	}
	caddyCfg := string(fake.files[remoteEtc+"/caddy.json"])
	if !strings.Contains(caddyCfg, `"h1"`) || !strings.Contains(caddyCfg, `"h2"`) || !strings.Contains(caddyCfg, `"acme"`) {
		t.Fatalf("unexpected caddy config: %s", caddyCfg)
	}
	plan2, err := Plan(context.Background(), cfg)
	if err != nil || !plan2.Ready || plan2.TemplateID != sel1 || !plan2.Existing {
		t.Fatalf("repeat plan should preserve template and mark existing: %v %+v", err, plan2)
	}
	res2, err := Apply(context.Background(), cfg, plan2)
	if err != nil || res2.TemplateID != sel1 {
		t.Fatalf("repeat apply failed or changed template: %v %+v", err, res2)
	}
	accessData2, _ := os.ReadFile(filepath.Join(cfg.StateDir, "access.json"))
	access2, _ := decodeAccessJSON(accessData2)
	if access2.Password != access1.Password || access2.Username != access1.Username {
		t.Fatal("repeat apply changed credentials")
	}
}

func TestRollbackRestoresPreviousFiles(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	fake.files[defaultRemoteSiteRoot+"/index.html"] = []byte("OLD SITE")
	fake.files[remoteRoot+"/bin/sing-box"] = []byte("OLD SINGBOX")
	fake.services[caddyUnit+".service"] = true
	fake.tcp = `LISTEN 0 4096 0.0.0.0:443 0.0.0.0:* users:(("caddy",pid=77,fd=3))`
	plan, err := Plan(context.Background(), cfg)
	if err != nil || !plan.Ready {
		t.Fatalf("plan not ready: %v %+v", err, plan)
	}
	if _, err := Apply(context.Background(), cfg, plan); err != nil {
		t.Fatal(err)
	}
	rb, err := Rollback(context.Background(), cfg)
	if err != nil || !rb.OK {
		t.Fatalf("rollback failed: %v %+v", err, rb)
	}
	if got := string(fake.files[defaultRemoteSiteRoot+"/index.html"]); got != "OLD SITE" {
		t.Fatalf("rollback did not restore old site: %q", got)
	}
	if got := string(fake.files[remoteRoot+"/bin/sing-box"]); got != "OLD SINGBOX" {
		t.Fatalf("rollback did not restore old sing-box: %q", got)
	}
	if _, ok := fake.files[remoteEtc+"/sing-box.json"]; ok {
		t.Fatal("rollback left newly created sing-box config")
	}
	if fake.services[singBoxUnit+".service"] {
		t.Fatal("rollback left sing-box service active")
	}
	if !fake.services[caddyUnit+".service"] {
		t.Fatal("rollback should restore previously active caddy service")
	}
}
func TestApplyStartupFailureRollsBack(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	fake.files[defaultRemoteSiteRoot+"/index.html"] = []byte("OLD SITE")
	fake.failRestart[singBoxUnit+".service"] = true
	plan, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Ready {
		t.Fatalf("plan not ready: %+v", plan.Diagnostics)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err == nil {
		t.Fatal("expected apply failure when sing-box service does not stay active")
	}
	if res == nil || res.OK {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := string(fake.files[defaultRemoteSiteRoot+"/index.html"]); got != "OLD SITE" {
		t.Fatalf("auto rollback did not restore old site: %q", got)
	}
	if _, ok := fake.files[remoteEtc+"/sing-box.json"]; ok {
		t.Fatal("auto rollback left sing-box config")
	}
	if _, ok := fake.files[remoteRoot+"/.installed"]; ok {
		t.Fatal("auto rollback left installed marker")
	}
}

func TestApplyWithCustomTLSAndACMEConfig(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	cfg.TLSCertPath = remoteEtc + "/cert.pem"
	cfg.TLSKeyPath = remoteEtc + "/key.pem"
	plan, err := Plan(context.Background(), cfg)
	if err != nil || !plan.Ready {
		t.Fatalf("plan failed: %v %+v", err, plan)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err != nil || !res.OK {
		t.Fatalf("apply failed: %v %+v", err, res)
	}
	caddyCfg := string(fake.files[remoteEtc+"/caddy.json"])
	if !strings.Contains(caddyCfg, "load_files") {
		t.Fatalf("custom cert not used in caddy config: %s", caddyCfg)
	}
	sbCfg := string(fake.files[remoteEtc+"/sing-box.json"])
	if !strings.Contains(sbCfg, remoteEtc+"/cert.pem") {
		t.Fatalf("custom cert not used in sing-box config: %s", sbCfg)
	}
}

func TestCleanModeCaddyUnitUsesNativeJsonConfig(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	plan, err := Plan(context.Background(), cfg)
	if err != nil || !plan.Ready {
		t.Fatalf("plan not ready: %v %+v", err, plan)
	}
	if _, err := Apply(context.Background(), cfg, plan); err != nil {
		t.Fatalf("apply failed: %v", err)
	}
	unit := string(fake.files["/etc/systemd/system/"+caddyUnit+".service"])
	if strings.Contains(unit, "--adapter json") {
		t.Fatalf("pinned Caddy 2.11.9 does not support --adapter json: %s", unit)
	}
	if !strings.Contains(unit, "/bin/caddy run --config /etc/openflux-relay/caddy.json") {
		t.Fatalf("unexpected caddy unit exec line: %s", unit)
	}
	if !strings.Contains(unit, "WorkingDirectory=/opt/openflux-relay") {
		t.Fatalf("unexpected caddy unit workdir: %s", unit)
	}
}

func TestDryRunDoesNotChangeRemote(t *testing.T) {
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	defer cleanup()
	cfg.DryRun = true
	plan, err := Plan(context.Background(), cfg)
	if err != nil || !plan.Ready || !plan.DryRun {
		t.Fatalf("plan failed: %v %+v", err, plan)
	}
	before := len(fake.files)
	res, err := Apply(context.Background(), cfg, plan)
	if err != nil || !res.OK || !res.DryRun {
		t.Fatalf("dry-run apply failed: %v %+v", err, res)
	}
	if len(fake.files) != before {
		t.Fatal("dry-run changed remote files")
	}
}

func TestDownloadSHAAndExtraction(t *testing.T) {
	archive := makeZip(t, map[string][]byte{"pkg/sing-box.exe": []byte("BIN"), "pkg/libcronet.dll": []byte("LIB")})
	sha := shaHex(archive)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(archive)
	}))
	defer ts.Close()
	if _, err := downloadAsset(context.Background(), ts.URL+"/sing-box.zip", sha); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadAsset(context.Background(), ts.URL+"/sing-box.zip", strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA mismatch, got %v", err)
	}
	dir := t.TempDir()
	cfg := &Config{StateDir: dir, SingBoxURL: ts.URL + "/sing-box.zip", SingBoxSHA256: sha}
	if goos, _ := localPlatform(); goos == "windows" {
		bin, err := ensureLocalSingBox(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(bin); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(bin), "libcronet.dll")); err != nil {
			t.Fatal(err)
		}
	}
	tgz := makeTarGz(t, map[string][]byte{"pkg/sing-box": []byte("SB"), "pkg/libcronet.so": []byte("LC")})
	got, err := extractArchive(tgz, "tar.gz", map[string]bool{"sing-box": true, "libcronet.so": true})
	if err != nil || string(got["sing-box"]) != "SB" || string(got["libcronet.so"]) != "LC" {
		t.Fatalf("tar extract failed: %v %+v", err, got)
	}
}

func TestListenerParsing(t *testing.T) {
	out := `LISTEN 0 4096 0.0.0.0:443 0.0.0.0:* users:(("nginx",pid=99,fd=4))
LISTEN 0 4096 [::]:443 [::]:* users:(("caddy",pid=10,fd=3))

--udp--
UNCONN 0 0 0.0.0.0:443 0.0.0.0:* users:(("sing-box",pid=11,fd=5))
UNCONN 0 0 0.0.0.0:5353 0.0.0.0:* users:(("avahi",pid=12,fd=6))`
	tcp, udp := parsePortListeners(out)
	if len(tcp) != 2 || listenerPort(tcp[0].Address) != 443 || !strings.Contains(tcp[0].Process, "nginx") {
		t.Fatalf("unexpected tcp listeners: %+v", tcp)
	}
	if len(udp) != 2 || listenerPort(udp[0].Address) != 443 || !strings.Contains(udp[0].Process, "sing-box") {
		t.Fatalf("unexpected udp listeners: %+v", udp)
	}
	if cf := hasForeignListener(tcp, 443, false); cf == nil || !strings.Contains(cf.Process, "nginx") {
		t.Fatalf("expected foreign nginx conflict: %+v", cf)
	}
	if cf := hasForeignListener(udp, 443, true); cf != nil {
		t.Fatalf("own sing-box listener should be allowed: %+v", cf)
	}
}

func generateSSHKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(block)
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	return signer, string(pemBytes)
}

func startTestSSHServer(t *testing.T, knownHostsAddr string, authorized ssh.PublicKey) (string, ssh.PublicKey, func()) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && bytes.Equal(key.Marshal(), authorized.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unauthorized")
		},
	}
	serverCfg.AddHostKey(hostSigner)
	extraKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if extraSigner, err := ssh.NewSignerFromKey(extraKey); err == nil {
		serverCfg.AddHostKey(extraSigner)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, chans, reqs, err := ssh.NewServerConn(c, serverCfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						newChan.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func(ch ssh.Channel, requests <-chan *ssh.Request) {
						defer ch.Close()
						for req := range requests {
							if req.Type == "exec" {
								_ = req.Reply(true, nil)
								_, _ = ch.Write([]byte("hello-from-ssh\n"))
								_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
								_, _ = io.Copy(io.Discard, ch)
								return
							}
							_ = req.Reply(false, nil)
						}
					}(ch, requests)
				}
			}(c)
		}
	}()
	return addr, hostSigner.PublicKey(), func() {
		ln.Close()
		<-done
	}
}

func writeKnownHostsLine(t *testing.T, path string, addr string, key ssh.PublicKey) {
	t.Helper()
	line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, key)
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSSHStrictHostKeyVerification(t *testing.T) {
	clientSigner, clientPEM := generateSSHKey(t)
	addr, hostPub, stop := startTestSSHServer(t, "", clientSigner.PublicKey())
	defer stop()
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(keyPath, []byte(clientPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := net.LookupPort("tcp", portStr)
	emptyKnown := filepath.Join(dir, "known_hosts_empty")
	if err := os.WriteFile(emptyKnown, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	probeCfg := &Config{Domain: "relay.test", ServerAddr: net.JoinHostPort(host, portStr), SSHUser: "root", SSHKeyPath: keyPath, SSHPort: port, KnownHostsPath: emptyKnown, StateDir: dir}
	if _, err := defaultOpenRemote(context.Background(), probeCfg); err == nil {
		t.Fatal("unknown host key must be rejected")
	}
	wrongKnown := filepath.Join(dir, "known_hosts_wrong")
	_, wrongPriv, _ := ed25519.GenerateKey(rand.Reader)
	wrongSigner, _ := ssh.NewSignerFromKey(wrongPriv)
	writeKnownHostsLine(t, wrongKnown, addr, wrongSigner.PublicKey())
	probeCfg.KnownHostsPath = wrongKnown
	if _, err := defaultOpenRemote(context.Background(), probeCfg); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("mismatched host key must be rejected, got %v", err)
	}
	goodKnown := filepath.Join(dir, "known_hosts_good")
	writeKnownHostsLine(t, goodKnown, addr, hostPub)
	probeCfg.KnownHostsPath = goodKnown
	r, err := defaultOpenRemote(context.Background(), probeCfg)
	if err != nil {
		t.Fatalf("valid known_hosts connection failed: %v", err)
	}
	defer r.Close()
	out, _, err := r.Run(context.Background(), "printf hello")
	if err != nil || strings.TrimSpace(out) != "hello-from-ssh" {
		t.Fatalf("ssh run failed: out=%q err=%v", out, err)
	}
	if r.HostKeyFingerprint() == "" {
		t.Fatal("host key fingerprint not recorded")
	}
}
func TestRunCLISecretFlagRejected(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunCLI(context.Background(), []string{"--naive-password", "secret"}, strings.NewReader(""), &out, &errOut)
	if code != 2 {
		t.Fatalf("expected usage error code 2, got %d", code)
	}
	if !strings.Contains(errOut.String(), "flag provided but not defined") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func setupSharedCaddyFake(t *testing.T, forwardProxy bool) (*fakeRemote, *Config, string, func()) {
	t.Helper()
	fake, cfg, cleanup := setupFakeApplyEnv(t)
	original := []byte("neighbor.test {\n\theader {\n\t\tX-Frame-Options DENY\n\t}\n\treverse_proxy 127.0.0.1:8080\n}\n")
	fake.caddyDetected = true
	fake.caddyForwardProxy = forwardProxy
	fake.files[fake.caddyConfig] = append([]byte{}, original...)
	fake.services[fake.caddyService] = true
	fake.tcp = "LISTEN 0 4096 *:443 *:* users:((\\\"caddy\\\",pid=73980,fd=7))\\nLISTEN 0 4096 *:80 *:* users:((\\\"caddy\\\",pid=73980,fd=6))"
	fake.udp = "UNCONN 0 0 *:443 *:* users:((\\\"caddy\\\",pid=73980,fd=8))"
	cfg.CaddyMode = CaddyModeAuto
	cfg.CaddyfilePath = fake.caddyConfig
	cfg.CaddyService = fake.caddyService
	return fake, cfg, string(original), cleanup
}

func TestExistingCaddyPlanAndApplyPreservesNeighbor(t *testing.T) {
	fake, cfg, original, cleanup := setupSharedCaddyFake(t, true)
	defer cleanup()
	plan, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Ready {
		t.Fatalf("shared Caddy plan should be ready, checks=%+v diagnostics=%v conflicts=%+v", plan.Checks, plan.Diagnostics, plan.Conflicts)
	}
	if plan.CaddyMode != CaddyModeExisting || !plan.CaddyForwardProxy || !plan.CaddyHTTP3 || len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected shared plan: %+v", plan)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err != nil || !res.OK {
		t.Fatalf("shared apply failed: %v %+v", err, res)
	}
	newCaddyfile := string(fake.files[cfg.CaddyfilePath])
	if !strings.HasPrefix(newCaddyfile, original) {
		t.Fatalf("existing Caddyfile content changed outside managed block:\n%s", newCaddyfile)
	}
	if !strings.Contains(newCaddyfile, "# BEGIN openflux-relay managed relay.test") || !strings.Contains(newCaddyfile, "import /etc/openflux-relay/caddy-relay.test.caddy") {
		t.Fatalf("managed import block missing:\n%s", newCaddyfile)
	}
	snippet := string(fake.files["/etc/openflux-relay/caddy-relay.test.caddy"])
	for _, want := range []string{"https://relay.test", "root * /opt/openflux-relay/site", "file_server", ":443", "method CONNECT", "forward_proxy", "basic_auth", "hide_ip", "hide_via"} {
		if !strings.Contains(snippet, want) {
			t.Fatalf("snippet missing %q:\n%s", want, snippet)
		}
	}
	if strings.Contains(snippet, "hosts relay.test") {
		t.Fatalf("CONNECT-only route should not pass domain CONNECT to file_server via hosts:\n%s", snippet)
	}
	if strings.Count(snippet, "method CONNECT") != 2 || strings.Count(snippet, "forward_proxy") != 2 {
		t.Fatalf("expected CONNECT forward_proxy route on both domain vhost and catch-all listener:\n%s", snippet)
	}
	if strings.Contains(snippet, "fallback") || strings.Contains(snippet, "reverse_proxy") {
		t.Fatalf("shared snippet must use forward_proxy, not reverse_proxy/fallback:\n%s", snippet)
	}
	if fake.caddyReloads != 1 || fake.caddyStops != 0 {
		t.Fatalf("expected one safe reload and no stop, reloads=%d stops=%d", fake.caddyReloads, fake.caddyStops)
	}
	if _, ok := fake.files[remoteRoot+"/bin/sing-box"]; ok {
		t.Fatal("shared apply should not install/replace server sing-box binary")
	}
	firstCaddyfile := append([]byte{}, fake.files[cfg.CaddyfilePath]...)
	firstSnippet := append([]byte{}, fake.files["/etc/openflux-relay/caddy-relay.test.caddy"]...)
	plan2, err := Plan(context.Background(), cfg)
	if err != nil || !plan2.Ready || plan2.CaddyMode != CaddyModeExisting || !plan2.Existing {
		t.Fatalf("repeat shared plan failed: %v %+v", err, plan2)
	}
	if _, err := Apply(context.Background(), cfg, plan2); err != nil {
		t.Fatal(err)
	}
	if fake.caddyReloads != 1 {
		t.Fatalf("idempotent repeat must not reload existing Caddy again, reloads=%d", fake.caddyReloads)
	}
	if string(fake.files[cfg.CaddyfilePath]) != string(firstCaddyfile) || string(fake.files["/etc/openflux-relay/caddy-relay.test.caddy"]) != string(firstSnippet) {
		t.Fatal("repeat shared apply changed Caddy config")
	}
	rb, err := Rollback(context.Background(), cfg)
	if err != nil || !rb.OK {
		t.Fatalf("shared rollback failed: %v %+v", err, rb)
	}
	if got := string(fake.files[cfg.CaddyfilePath]); got != original {
		t.Fatalf("rollback did not restore exact original Caddyfile:\nwant=%q\ngot=%q", original, got)
	}
	if _, ok := fake.files["/etc/openflux-relay/caddy-relay.test.caddy"]; ok {
		t.Fatal("rollback left managed snippet behind")
	}
	if fake.caddyStops != 0 {
		t.Fatalf("shared mode must never stop existing Caddy, stops=%d", fake.caddyStops)
	}
	if fake.caddyReloads != 2 {
		t.Fatalf("expected rollback reload, reloads=%d", fake.caddyReloads)
	}
}

func TestExistingCaddyModuleMissingIsBlockerNotPortStop(t *testing.T) {
	fake, cfg, _, cleanup := setupSharedCaddyFake(t, false)
	defer cleanup()
	plan, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ready {
		t.Fatal("plan must not be ready when forward_proxy module is missing")
	}
	if plan.CaddyMode != CaddyModeExisting || len(plan.Conflicts) != 0 {
		t.Fatalf("busy 443 should not be a generic port conflict in shared mode: %+v", plan.Conflicts)
	}
	if !strings.Contains(strings.Join(plan.Diagnostics, " "), "http.handlers.forward_proxy") {
		t.Fatalf("missing module diagnostic not present: %v", plan.Diagnostics)
	}
	for _, ch := range plan.Checks {
		if ch.Name == "forward-proxy" && ch.OK {
			t.Fatal("forward-proxy check must be false")
		}
	}
	if fake.caddyStops != 0 {
		t.Fatal("preflight must not stop Caddy")
	}
}

func TestExistingCaddyRequiresHTTP3Listener(t *testing.T) {
	fake, cfg, _, cleanup := setupSharedCaddyFake(t, true)
	defer cleanup()
	fake.udp = ""
	plan, err := Plan(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Ready || plan.CaddyHTTP3 {
		t.Fatalf("plan must require existing Caddy UDP/HTTP3 listener: %+v", plan)
	}
	if !strings.Contains(strings.Join(plan.Diagnostics, " "), "HTTP/3") {
		t.Fatalf("missing HTTP/3 diagnostic: %v", plan.Diagnostics)
	}
}

func TestExistingCaddyValidateFailureRollsBackConfig(t *testing.T) {
	fake, cfg, original, cleanup := setupSharedCaddyFake(t, true)
	defer cleanup()
	fake.failValidate = true
	plan, err := Plan(context.Background(), cfg)
	if err != nil || !plan.Ready {
		t.Fatalf("plan failed: %v %+v", err, plan)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err == nil || res == nil || res.OK {
		t.Fatalf("expected apply failure on validate error: %v %+v", err, res)
	}
	if got := string(fake.files[cfg.CaddyfilePath]); got != original {
		t.Fatalf("validation failure changed existing Caddyfile: %q", got)
	}
	if _, ok := fake.files["/etc/openflux-relay/caddy-relay.test.caddy"]; ok {
		t.Fatal("validation failure left snippet behind")
	}
	if fake.caddyStops != 0 {
		t.Fatalf("rollback must not stop existing Caddy, stops=%d", fake.caddyStops)
	}
}

func TestExistingCaddyReloadFailureRollsBackConfig(t *testing.T) {
	fake, cfg, original, cleanup := setupSharedCaddyFake(t, true)
	defer cleanup()
	fake.failReload = true
	plan, err := Plan(context.Background(), cfg)
	if err != nil || !plan.Ready {
		t.Fatalf("plan failed: %v %+v", err, plan)
	}
	res, err := Apply(context.Background(), cfg, plan)
	if err == nil || res == nil || res.OK {
		t.Fatalf("expected apply failure on reload error: %v %+v", err, res)
	}
	if got := string(fake.files[cfg.CaddyfilePath]); got != original {
		t.Fatalf("reload failure did not restore Caddyfile: %q", got)
	}
	if _, ok := fake.files["/etc/openflux-relay/caddy-relay.test.caddy"]; ok {
		t.Fatal("reload failure left snippet behind")
	}
	if fake.caddyStops != 0 {
		t.Fatal("shared rollback stopped existing Caddy")
	}
}
