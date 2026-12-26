package provision

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

func defaultDownload(ctx context.Context, url, sha string) ([]byte, error) {
	client := &http.Client{Timeout: 10 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "openflux-relay-provision")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	if err := verifySHA256(data, sha); err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return data, nil
}

func downloadAsset(ctx context.Context, url, sha string) ([]byte, error) {
	if strings.TrimSpace(url) == "" {
		return nil, errors.New("asset URL is empty")
	}
	if strings.TrimSpace(sha) == "" {
		return nil, errors.New("asset SHA-256 is required")
	}
	return downloadFunc(ctx, url, sha)
}

func verifySHA256(data []byte, expected string) error {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if len(expected) != 64 {
		return fmt.Errorf("invalid expected SHA-256 %q", expected)
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if got != expected {
		return fmt.Errorf("SHA-256 mismatch: expected %s, got %s", expected, got)
	}
	return nil
}

func archiveTypeFromURL(url string) string {
	lower := strings.ToLower(url)
	if strings.HasSuffix(lower, ".zip") {
		return "zip"
	}
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		return "tar.gz"
	}
	return ""
}

func extractArchive(data []byte, kind string, wanted map[string]bool) (map[string][]byte, error) {
	out := map[string][]byte{}
	switch kind {
	case "zip":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("open zip: %w", err)
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			base := path.Base(strings.ReplaceAll(f.Name, "\\", "/"))
			if !wanted[base] {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
			out[base] = b
		}
	case "tar.gz":
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("open gzip: %w", err)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("read tar: %w", err)
			}
			if hdr.Typeflag != tar.TypeReg {
				continue
			}
			base := path.Base(strings.ReplaceAll(hdr.Name, "\\", "/"))
			if !wanted[base] {
				continue
			}
			b, err := io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
			out[base] = b
		}
	default:
		return nil, fmt.Errorf("unsupported archive type %q", kind)
	}
	return out, nil
}

func resolveSingBoxAsset(cfg *Config, goos, goarch string) (asset, error) {
	if cfg.SingBoxURL != "" || cfg.SingBoxSHA256 != "" {
		if cfg.SingBoxURL == "" || cfg.SingBoxSHA256 == "" {
			return asset{}, errors.New("sing_box_url and sing_box_sha256 must be provided together")
		}
		kind := archiveTypeFromURL(cfg.SingBoxURL)
		if kind == "" {
			return asset{}, errors.New("sing_box_url must point to .zip or .tar.gz archive")
		}
		return asset{GOOS: goos, GOARCH: goarch, URL: cfg.SingBoxURL, SHA256: strings.ToLower(strings.TrimSpace(cfg.SingBoxSHA256)), Archive: kind}, nil
	}
	return findAsset(singBoxAssets, goos, goarch)
}

func assetBinaryNames(goos string, wantLib bool) map[string]bool {
	names := map[string]bool{}
	bin := "sing-box"
	if goos == "windows" {
		bin = "sing-box.exe"
	}
	names[bin] = true
	if wantLib {
		names["libcronet.dll"] = true
		names["libcronet.so"] = true
	}
	return names
}

func cachedSingBoxDir(cfg *Config, a asset) string {
	sum := a.SHA256
	if len(sum) > 12 {
		sum = sum[:12]
	}
	return filepath.Join(cfg.StateDir, "cache", "sing-box-"+SingBoxVersion+"-"+sum+"-"+a.GOOS+"-"+a.GOARCH)
}

func ensureLocalSingBox(ctx context.Context, cfg *Config) (string, error) {
	goos, goarch := localPlatform()
	a, err := resolveSingBoxAsset(cfg, goos, goarch)
	if err != nil {
		return "", err
	}
	dir := cachedSingBoxDir(cfg, a)
	binName := "sing-box"
	if goos == "windows" {
		binName = "sing-box.exe"
	}
	binPath := filepath.Join(dir, binName)
	if _, err := os.Stat(binPath); err == nil {
		return binPath, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := downloadAsset(ctx, a.URL, a.SHA256)
	if err != nil {
		return "", err
	}
	files, err := extractArchive(data, a.Archive, assetBinaryNames(goos, true))
	if err != nil {
		return "", err
	}
	if _, ok := files[binName]; !ok {
		return "", fmt.Errorf("archive %s has no %s", a.URL, binName)
	}
	if goos == "linux" {
		if _, ok := files["libcronet.so"]; !ok {
			return "", fmt.Errorf("archive %s has no libcronet.so required for Naive outbound", a.URL)
		}
	}
	if goos == "windows" {
		if _, ok := files["libcronet.dll"]; !ok {
			return "", fmt.Errorf("archive %s has no libcronet.dll required for Naive outbound", a.URL)
		}
	}
	for name, b := range files {
		mode := os.FileMode(0o644)
		if name == binName {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, mode); err != nil {
			return "", err
		}
	}
	return binPath, nil
}

func fetchRemoteBinary(ctx context.Context, cfg *Config, goos, goarch, kind string) ([]byte, string, error) {
	var a asset
	var err error
	switch kind {
	case "sing-box":
		a, err = resolveSingBoxAsset(cfg, goos, goarch)
	case "caddy":
		a, err = findAsset(caddyAssets, goos, goarch)
	default:
		return nil, "", fmt.Errorf("unknown asset kind %q", kind)
	}
	if err != nil {
		return nil, "", err
	}
	data, err := downloadAsset(ctx, a.URL, a.SHA256)
	if err != nil {
		return nil, "", err
	}
	wanted := map[string]bool{}
	expected := "sing-box"
	if kind == "caddy" {
		expected = "caddy"
	}
	if goos == "windows" {
		expected += ".exe"
	}
	wanted[expected] = true
	if kind == "sing-box" {
		wanted["libcronet.so"] = true
		wanted["libcronet.dll"] = true
	}
	files, err := extractArchive(data, a.Archive, wanted)
	if err != nil {
		return nil, "", err
	}
	b, ok := files[expected]
	if !ok {
		return nil, "", fmt.Errorf("archive %s has no %s", a.URL, expected)
	}
	return b, expected, nil
}
