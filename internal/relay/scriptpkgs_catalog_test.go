package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/script"
)

// TestEmbeddedCatalogScriptPackages verifies the embedded Bitrix, Pruffme and
// Bitrix Call packages match the signed public catalog packages and that each
// one is materialized, signature-checked and started through the relay's real
// script transport entrypoint. The URL is a closed loopback address, so this
// exercises the production info/open/close path without live rooms or traffic.
func TestEmbeddedCatalogScriptPackages(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	cases := []struct {
		id, version, sha string
		wire, api        int
	}{
		{"bitrix", "1.1.3", "13276305642860b9444bd8982c19cdf202d18a2aa05df7ef082a96e8466fb5fb", 1, 1},
		{"pruffme", "1.3.1", "b6311141bf93c24bdecd4b41daed92f6fcce28f9b15dc670d5a6ea1076f151ef", 2, 1},
		{"bitrix-call", "1.5.4", "e55b2ade654e2e10ddf71a9eac44f2b75c949bbe94ba9d8ff9942faddefab17e", 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			data, ok := embeddedScriptPackages[tc.id]
			if !ok {
				t.Fatalf("missing embedded package for %s", tc.id)
			}
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); got != tc.sha {
				t.Fatalf("embedded sha256 = %s, want %s", got, tc.sha)
			}

			path, key, err := materializeEmbeddedScript(tc.id)
			if err != nil {
				t.Fatalf("materialize: %v", err)
			}
			if key != script.OfficialKeyHex {
				t.Fatalf("package key = %s, want official key %s", key, script.OfficialKeyHex)
			}
			onDisk, err := os.ReadFile(path)
			if err != nil || string(onDisk) != string(data) {
				t.Fatalf("materialized file mismatch: err=%v", err)
			}
			if filepath.Base(path) != tc.id+".flux" || filepath.Base(filepath.Dir(path)) != "scriptpkgs" ||
				filepath.Base(filepath.Dir(filepath.Dir(path))) != "openflux-relay" {
				t.Fatalf("materialized path = %s", path)
			}

			profileJSON, _ := json.Marshal(map[string]interface{}{
				"transport": tc.id,
				"url":       "https://127.0.0.1:1/room",
			})
			profile, err := ParseProfile(profileJSON)
			if err != nil {
				t.Fatalf("parse profile: %v", err)
			}
			if profile.Transport != "script" || profile.ScriptID != tc.id || !profile.PackageOnly {
				t.Fatalf("profile normalization: %+v", profile)
			}
			trans, typ, err := BuildExitTransport(profile)
			if err != nil {
				t.Fatalf("build transport: %v", err)
			}
			if typ != "script" {
				t.Fatalf("transport type = %q", typ)
			}
			st, ok := trans.(*script.ScriptTransport)
			if !ok {
				t.Fatalf("transport type = %T, want *script.ScriptTransport", trans)
			}
			if err := st.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			info := st.Info()
			pkg := st.Package()
			if pkg == nil || pkg.Manifest.EffectiveID() != tc.id || pkg.Manifest.Version != tc.version ||
				pkg.Manifest.EffectiveWire() != tc.wire || pkg.Manifest.EffectiveAPI() != tc.api {
				t.Fatalf("package manifest: %+v", pkg)
			}
			if info.Name != tc.id || info.Version != tc.version {
				t.Fatalf("runtime info: %+v", info)
			}
			// Allow the initial open() state transition to run, then close.
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if state, _ := st.LastState(); state != "" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if state, _ := st.LastState(); state == "" {
				t.Fatalf("open() did not report an initial state")
			}
			done := make(chan error, 1)
			go func() { done <- st.Stop() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("stop: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("stop timeout")
			}
		})
	}
}
