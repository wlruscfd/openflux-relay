package relay

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/script"
)

//go:embed scriptpkgs/bitrix.flux
var bitrixFlux []byte

//go:embed scriptpkgs/pruffme.flux
var pruffmeFlux []byte

//go:embed scriptpkgs/bitrix-call.flux
var bitrixCallFlux []byte

var embeddedScriptPackages = map[string][]byte{
	"bitrix":      bitrixFlux,
	"pruffme":     pruffmeFlux,
	"bitrix-call": bitrixCallFlux,
}

func embeddedScriptAvailable(name string) bool {
	_, ok := embeddedScriptPackages[name]
	return ok
}

func materializeEmbeddedScript(name string) (string, string, error) {
	data, ok := embeddedScriptPackages[name]
	if !ok {
		return "", "", fmt.Errorf("no embedded script package for %q", name)
	}
	root, err := os.UserCacheDir()
	if err != nil || root == "" {
		root = os.TempDir()
	}
	dir := filepath.Join(root, "openflux-relay", "scriptpkgs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create script package cache: %w", err)
	}
	path := filepath.Join(dir, name+".flux")
	if existing, err := os.ReadFile(path); err != nil || string(existing) != string(data) {
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return "", "", fmt.Errorf("materialize %s script package: %w", name, err)
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			_ = os.Remove(tmp)
			return "", "", fmt.Errorf("replace %s script package: %w", name, err)
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return "", "", fmt.Errorf("install %s script package: %w", name, err)
		}
	}
	key, err := script.ProjectPackageKey(path, name)
	if err != nil {
		return "", "", errors.New("embedded script package signature verification failed")
	}
	return path, key, nil
}
