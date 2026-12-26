package relay

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wlruscfd/openflux-relay/internal/version"
)

const SingBoxVersion = "1.14.11"

type SingBoxAsset struct {
	Platform   string
	URL        string
	SHA256     string
	BinaryName string
	LibName    string
	Archive    string
}

var SingBoxAssets = map[string]SingBoxAsset{
	"windows-amd64": {
		Platform:   "windows-amd64",
		URL:        "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-windows-amd64.zip",
		SHA256:     "8cccfc8e6c8f1fe5c52095f62140b86c0b507a94b94010db4281b7dec7c27405",
		BinaryName: "sing-box.exe",
		LibName:    "libcronet.dll",
		Archive:    "zip",
	},
	"windows-arm64": {
		Platform:   "windows-arm64",
		URL:        "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-windows-arm64.zip",
		SHA256:     "a5f7c429fd35d258310f47ecd5a2ba94e1758dd41ae7ef2608072389010c3312",
		BinaryName: "sing-box.exe",
		LibName:    "libcronet.dll",
		Archive:    "zip",
	},
	"linux-amd64": {
		Platform:   "linux-amd64",
		URL:        "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-linux-amd64.tar.gz",
		SHA256:     "4ee312005becc6cdb9315508f42238d2908eac62cde895d2000aa278ec7feeec",
		BinaryName: "sing-box",
		LibName:    "libcronet.so",
		Archive:    "tar.gz",
	},
	"linux-arm64": {
		Platform:   "linux-arm64",
		URL:        "https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-linux-arm64.tar.gz",
		SHA256:     "ec4d676f4f92b6f75065eb9b8e5ea9a3f4181d0624ba1517b5bebd4409bf4182",
		BinaryName: "sing-box",
		LibName:    "libcronet.so",
		Archive:    "tar.gz",
	},
}

func CurrentPlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

func NormalizePlatform(platform string) string {
	platform = strings.ToLower(strings.TrimSpace(platform))
	if platform == "" || platform == "auto" {
		return CurrentPlatform()
	}
	platform = strings.ReplaceAll(platform, "/", "-")
	return platform
}

func LookupSingBoxAsset(platform string) (SingBoxAsset, error) {
	platform = NormalizePlatform(platform)
	asset, ok := SingBoxAssets[platform]
	if !ok {
		return SingBoxAsset{}, fmt.Errorf("unsupported sing-box platform %q (supported: windows-amd64, windows-arm64, linux-amd64, linux-arm64)", platform)
	}
	return asset, nil
}

func DefaultCacheDir() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache directory: %w", err)
	}
	return filepath.Join(root, "openflux-relay", "sing-box"), nil
}

type SingBoxOptions struct {
	Platform   string
	CacheDir   string
	Force      bool
	HTTPClient *http.Client
	Progress   io.Writer
}

type SingBoxInstall struct {
	Platform      string `json:"platform"`
	Version       string `json:"version"`
	Dir           string `json:"dir"`
	BinaryPath    string `json:"binary_path"`
	LibCronetPath string `json:"libcronet_path"`
	ArchiveSHA256 string `json:"archive_sha256"`
	BinarySHA256  string `json:"binary_sha256"`
	LibSHA256     string `json:"libcronet_sha256"`
	URL           string `json:"url"`
	Cached        bool   `json:"cached"`
}

type cachedSingBox struct {
	Platform      string `json:"platform"`
	Version       string `json:"version"`
	URL           string `json:"url"`
	ArchiveSHA256 string `json:"archive_sha256"`
	BinarySHA256  string `json:"binary_sha256"`
	LibSHA256     string `json:"libcronet_sha256"`
}

func InstallSingBox(ctx context.Context, opts SingBoxOptions) (SingBoxInstall, error) {
	asset, err := LookupSingBoxAsset(opts.Platform)
	if err != nil {
		return SingBoxInstall{}, err
	}
	cacheRoot := opts.CacheDir
	if cacheRoot == "" {
		cacheRoot, err = DefaultCacheDir()
		if err != nil {
			return SingBoxInstall{}, err
		}
	}
	platformDir := filepath.Join(cacheRoot, SingBoxVersion, asset.Platform)
	binaryPath := filepath.Join(platformDir, asset.BinaryName)
	libPath := filepath.Join(platformDir, asset.LibName)
	manifestPath := filepath.Join(platformDir, ".verified.json")

	if !opts.Force {
		if install, ok := loadVerifiedSingBox(asset, platformDir, binaryPath, libPath, manifestPath); ok {
			install.Cached = true
			return install, nil
		}
	}
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		return SingBoxInstall{}, fmt.Errorf("create cache directory: %w", err)
	}
	tmpDir, err := os.MkdirTemp(cacheRoot, ".sing-box-download-*")
	if err != nil {
		return SingBoxInstall{}, fmt.Errorf("create temporary download directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	if opts.Progress != nil {
		fmt.Fprintf(opts.Progress, "downloading sing-box v%s (%s)\n", SingBoxVersion, asset.Platform)
	}
	archivePath := filepath.Join(tmpDir, "archive."+asset.Archive)
	archiveSHA, err := downloadFile(ctx, opts.HTTPClient, asset.URL, archivePath)
	if err != nil {
		return SingBoxInstall{}, err
	}
	if !strings.EqualFold(archiveSHA, asset.SHA256) {
		return SingBoxInstall{}, fmt.Errorf("sing-box archive SHA-256 mismatch: got %s, want %s", archiveSHA, asset.SHA256)
	}
	extractDir := filepath.Join(tmpDir, "extract")
	if err := os.Mkdir(extractDir, 0o700); err != nil {
		return SingBoxInstall{}, err
	}
	binaryTmp := filepath.Join(extractDir, asset.BinaryName)
	libTmp := filepath.Join(extractDir, asset.LibName)
	switch asset.Archive {
	case "zip":
		err = extractFromZip(archivePath, asset, binaryTmp, libTmp)
	case "tar.gz":
		err = extractFromTarGz(archivePath, asset, binaryTmp, libTmp)
	default:
		err = errors.New("unsupported sing-box archive type")
	}
	if err != nil {
		return SingBoxInstall{}, err
	}
	binarySHA, err := hashFile(binaryTmp)
	if err != nil {
		return SingBoxInstall{}, fmt.Errorf("hash sing-box binary: %w", err)
	}
	libSHA, err := hashFile(libTmp)
	if err != nil {
		return SingBoxInstall{}, fmt.Errorf("hash libcronet: %w", err)
	}
	if err := os.MkdirAll(platformDir, 0o700); err != nil {
		return SingBoxInstall{}, err
	}
	if err := replaceFile(binaryTmp, binaryPath, 0o755); err != nil {
		return SingBoxInstall{}, fmt.Errorf("install sing-box binary: %w", err)
	}
	libMode := os.FileMode(0o644)
	if strings.HasSuffix(asset.LibName, ".so") {
		libMode = 0o755
	}
	if err := replaceFile(libTmp, libPath, libMode); err != nil {
		return SingBoxInstall{}, fmt.Errorf("install libcronet: %w", err)
	}
	manifest := cachedSingBox{
		Platform:      asset.Platform,
		Version:       SingBoxVersion,
		URL:           asset.URL,
		ArchiveSHA256: strings.ToLower(archiveSHA),
		BinarySHA256:  binarySHA,
		LibSHA256:     libSHA,
	}
	manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeFileAtomic(manifestPath, append(manifestBytes, '\n'), 0o600); err != nil {
		return SingBoxInstall{}, fmt.Errorf("write cache manifest: %w", err)
	}
	return SingBoxInstall{
		Platform:      asset.Platform,
		Version:       SingBoxVersion,
		Dir:           platformDir,
		BinaryPath:    binaryPath,
		LibCronetPath: libPath,
		ArchiveSHA256: strings.ToLower(archiveSHA),
		BinarySHA256:  binarySHA,
		LibSHA256:     libSHA,
		URL:           asset.URL,
		Cached:        false,
	}, nil
}

func StatusSingBox(opts SingBoxOptions) (SingBoxInstall, bool, error) {
	asset, err := LookupSingBoxAsset(opts.Platform)
	if err != nil {
		return SingBoxInstall{}, false, err
	}
	cacheRoot := opts.CacheDir
	if cacheRoot == "" {
		cacheRoot, err = DefaultCacheDir()
		if err != nil {
			return SingBoxInstall{}, false, err
		}
	}
	platformDir := filepath.Join(cacheRoot, SingBoxVersion, asset.Platform)
	binaryPath := filepath.Join(platformDir, asset.BinaryName)
	libPath := filepath.Join(platformDir, asset.LibName)
	manifestPath := filepath.Join(platformDir, ".verified.json")
	if install, ok := loadVerifiedSingBox(asset, platformDir, binaryPath, libPath, manifestPath); ok {
		install.Cached = true
		return install, true, nil
	}
	return SingBoxInstall{}, false, nil
}

func loadVerifiedSingBox(asset SingBoxAsset, dir, binaryPath, libPath, manifestPath string) (SingBoxInstall, bool) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return SingBoxInstall{}, false
	}
	var manifest cachedSingBox
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return SingBoxInstall{}, false
	}
	if manifest.Platform != asset.Platform || manifest.Version != SingBoxVersion || manifest.URL != asset.URL || !strings.EqualFold(manifest.ArchiveSHA256, asset.SHA256) {
		return SingBoxInstall{}, false
	}
	if st, err := os.Stat(binaryPath); err != nil || !st.Mode().IsRegular() {
		return SingBoxInstall{}, false
	}
	if st, err := os.Stat(libPath); err != nil || !st.Mode().IsRegular() {
		return SingBoxInstall{}, false
	}
	binarySHA, err := hashFile(binaryPath)
	if err != nil || binarySHA != manifest.BinarySHA256 {
		return SingBoxInstall{}, false
	}
	libSHA, err := hashFile(libPath)
	if err != nil || libSHA != manifest.LibSHA256 {
		return SingBoxInstall{}, false
	}
	return SingBoxInstall{
		Platform:      asset.Platform,
		Version:       SingBoxVersion,
		Dir:           dir,
		BinaryPath:    binaryPath,
		LibCronetPath: libPath,
		ArchiveSHA256: manifest.ArchiveSHA256,
		BinarySHA256:  binarySHA,
		LibSHA256:     libSHA,
		URL:           manifest.URL,
	}, true
}

func VerifySingBoxBinary(ctx context.Context, install SingBoxInstall) error {
	if install.Platform != CurrentPlatform() {
		return fmt.Errorf("cannot execute %s sing-box on %s", install.Platform, CurrentPlatform())
	}
	if st, err := os.Stat(install.LibCronetPath); err != nil || !st.Mode().IsRegular() {
		return errors.New("sing-box libcronet library is missing")
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, install.BinaryPath, "version")
	cmd.Dir = install.Dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sing-box version check failed: %w", err)
	}
	text := string(out)
	if !strings.Contains(text, "sing-box version "+SingBoxVersion) {
		return errors.New("sing-box version output does not match the pinned version")
	}
	if !strings.Contains(text, "with_naive_outbound") {
		return errors.New("sing-box build has no with_naive_outbound support")
	}
	if !strings.Contains(text, "with_purego") {
		return errors.New("sing-box build has no with_purego/libcronet support")
	}
	return nil
}

func downloadFile(ctx context.Context, client *http.Client, url, path string) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("prepare sing-box download: %w", err)
	}
	req.Header.Set("User-Agent", "openflux-relay/"+version.Version)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download sing-box: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download sing-box: unexpected HTTP status %d", resp.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("create download file: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	const maxArchive = 128 << 20
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchive+1))
	if err != nil {
		return "", fmt.Errorf("download sing-box: %w", err)
	}
	if n > maxArchive {
		return "", errors.New("sing-box archive is too large")
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractFromZip(archivePath string, asset SingBoxAsset, binaryOut, libOut string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open sing-box archive: %w", err)
	}
	defer zr.Close()
	gotBinary, gotLib := false, false
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.Base(f.Name)
		var target string
		mode := os.FileMode(0o600)
		switch name {
		case asset.BinaryName:
			if gotBinary {
				return errors.New("sing-box archive has duplicate binary")
			}
			gotBinary = true
			target = binaryOut
			mode = 0o755
		case asset.LibName:
			if gotLib {
				return errors.New("sing-box archive has duplicate libcronet")
			}
			gotLib = true
			target = libOut
		default:
			continue
		}
		if f.UncompressedSize64 > 128<<20 {
			return errors.New("sing-box archive entry is too large")
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		if err := writeFromReader(target, rc, mode); err != nil {
			rc.Close()
			return err
		}
		rc.Close()
	}
	if !gotBinary || !gotLib {
		return errors.New("sing-box archive is missing the binary or libcronet")
	}
	return nil
}

func extractFromTarGz(archivePath string, asset SingBoxAsset, binaryOut, libOut string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open sing-box archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	gotBinary, gotLib := false, false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read sing-box archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := filepath.Base(hdr.Name)
		var target string
		mode := os.FileMode(0o600)
		switch name {
		case asset.BinaryName:
			if gotBinary {
				return errors.New("sing-box archive has duplicate binary")
			}
			gotBinary = true
			target = binaryOut
			mode = 0o755
		case asset.LibName:
			if gotLib {
				return errors.New("sing-box archive has duplicate libcronet")
			}
			gotLib = true
			target = libOut
			mode = 0o755
		default:
			continue
		}
		if hdr.Size < 0 || hdr.Size > 128<<20 {
			return errors.New("sing-box archive entry is too large")
		}
		if err := writeFromReader(target, io.LimitReader(tr, hdr.Size), mode); err != nil {
			return err
		}
	}
	if !gotBinary || !gotLib {
		return errors.New("sing-box archive is missing the binary or libcronet")
	}
	return nil
}

func writeFromReader(path string, r io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func replaceFile(src, dst string, mode os.FileMode) error {
	_ = os.Chmod(src, mode)
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	_ = os.Chmod(tmp, mode)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
