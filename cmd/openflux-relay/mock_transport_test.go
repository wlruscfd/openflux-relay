package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/script"
)

const mockTransportSource = `var Transport = {
  info: function () { return { name: "mock", version: "1.0.0", params: [] }; },
  open: function (cfg) { setState("connected"); },
  write: function (bytes) { emit(bytes); },
  close: function () {}
};`

// mockScriptProfileJSON builds a profile for a supported script transport
// signed with a throwaway test key. It starts without any network I/O and is
// used by the CLI tests that only need a running local exit transport.
func mockScriptProfileJSON(t *testing.T, dir string) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mock.flux")
	manifest := script.PackageManifest{ID: "mock", Name: "mock", Version: "1.0.0", Wire: 1, API: 1}
	if err := script.WritePackage(path, manifest, []byte(mockTransportSource), nil, priv, false); err != nil {
		t.Fatal(err)
	}
	profile := map[string]interface{}{
		"transport": "script",
		"url":       "https://example.invalid/room",
		"params": map[string]interface{}{
			"path":   path,
			"pubkey": hex.EncodeToString(pub),
			"name":   "mock",
		},
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
