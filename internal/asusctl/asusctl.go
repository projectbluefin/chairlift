// Package asusctl downloads, verifies, installs, and removes the pinned
// asusctl-linux daemon payload for cmd/chairlift-helper.
package asusctl

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/projectbluefin/chairlift/internal/fsutil"
)

const (
	// Version is the pinned upstream asusctl-linux release version.
	Version = "6.5.0-4"
	// LayoutVersion increments whenever the extracted on-disk layout changes.
	LayoutVersion = 1

	manifestName     = "manifest.json"
	maxDownloadBytes = 64 << 20 // 64 MiB
	maxConfigBytes   = 64 << 10 // 64 KiB
	maxPayloadBytes  = 64 << 20 // 64 MiB per extracted file
)

// HTTPClient is the minimal HTTP interface used to download the pinned release archive.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Artifact describes one pinned, SHA-256-verified asusctl release tarball.
type Artifact struct {
	Version string
	Arch    string
	URL     string
	SHA256  string
	TopDir  string
}

var pinnedArtifacts = map[string]Artifact{
	"amd64": {
		Version: Version,
		Arch:    "amd64",
		URL:     "https://github.com/daegalus/linux-app-builds/releases/download/asusctl-6.5.0-4/asusctl-6.5.0-ubuntu-22.04-amd64.tar.gz",
		SHA256:  "91aa192f9b1861dce9ea3077bd7bf839acf97c5349d26435e699e49785fd21e6",
		TopDir:  "asusctl-6.5.0-ubuntu-22.04-amd64",
	},
	"arm64": {
		Version: Version,
		Arch:    "arm64",
		URL:     "https://github.com/daegalus/linux-app-builds/releases/download/asusctl-6.5.0-4/asusctl-6.5.0-ubuntu-22.04-arm64.tar.gz",
		SHA256:  "04b2a6e7a1858d9af33423f67cca335b3b46a89b9a6077c16a3f4f244c0a02d7",
		TopDir:  "asusctl-6.5.0-ubuntu-22.04-arm64",
	},
}

// PinnedArtifact returns the pinned release artifact for arch, or an error for
// any unsupported architecture.
func PinnedArtifact(arch string) (Artifact, error) {
	art, ok := pinnedArtifacts[arch]
	if !ok {
		return Artifact{}, fmt.Errorf("asusctl: unsupported architecture %q", arch)
	}
	return art, nil
}

// Paths locates the system directories where the asusctl daemon payload and
// configuration files are installed.
type Paths struct {
	Root          string
	SystemdDir    string
	UdevRulesDir  string
	DBusSystemDir string
	EnvDir        string
}

// DefaultPaths returns the production system paths for the asusctl daemon.
func DefaultPaths() Paths {
	return Paths{
		Root:          "/opt/ublue-asusctl",
		SystemdDir:    "/etc/systemd/system",
		UdevRulesDir:  "/etc/udev/rules.d",
		DBusSystemDir: "/etc/dbus-1/system.d",
		EnvDir:        "/etc/asusd",
	}
}

// Manifest records the pinned release metadata written to <Root>/manifest.json.
type Manifest struct {
	Version       string `json:"version"`
	Arch          string `json:"arch"`
	SHA256        string `json:"sha256"`
	LayoutVersion int    `json:"layout_version"`
}

// ReadManifest reads and decodes <root>/manifest.json.
func ReadManifest(root string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(root, manifestName))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Installed reports whether paths already hold the pinned asusctl payload for arch.
func Installed(paths Paths, arch string) bool {
	art, err := PinnedArtifact(arch)
	if err != nil {
		return false
	}
	m, err := ReadManifest(paths.Root)
	if err != nil {
		return false
	}
	if m.Version != art.Version || m.Arch != art.Arch || m.SHA256 != art.SHA256 || m.LayoutVersion != LayoutVersion {
		return false
	}
	required := []string{
		filepath.Join(paths.Root, "bin", "asusd"),
		filepath.Join(paths.Root, "bin", "asus-shutdown"),
		filepath.Join(paths.SystemdDir, "asusd.service"),
		filepath.Join(paths.UdevRulesDir, "99-asusd.rules"),
		filepath.Join(paths.DBusSystemDir, "asusd.conf"),
		filepath.Join(paths.EnvDir, "asusd.env"),
	}
	for _, p := range required {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// RewriteServiceUnit adapts an upstream systemd service unit to execute from
// execStart and removes any Environment=<dropEnvKey>= line.
func RewriteServiceUnit(raw, dropEnvKey, execStart string) string {
	dropPrefix := "Environment=" + dropEnvKey + "="
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines)+1)
	out = append(out, "# Managed by chairlift-helper")
	for _, line := range lines {
		if dropEnvKey != "" && strings.HasPrefix(line, dropPrefix) {
			continue
		}
		if strings.HasPrefix(line, "ExecStart=") {
			out = append(out, "ExecStart="+execStart)
			continue
		}
		out = append(out, line)
	}
	result := strings.Join(out, "\n")
	if !strings.HasSuffix(result, "\n") {
		result += "\n"
	}
	return result
}

// EnvFileContent returns the /etc/asusd/asusd.env contents for /opt/ublue-asusctl.
func EnvFileContent() string {
	return envFileContentForRoot("/opt/ublue-asusctl")
}

func envFileContentForRoot(root string) string {
	return fmt.Sprintf(
		"ASUSD_DATA_DIR=%s/share/asusd\nASUSCTL_AURA_SUPPORT_PATH=%s/share/asusd/aura_support.ron\nASUSCTL_DATA_DIRS=%s/share\n",
		root, root, root,
	)
}

// Install downloads, SHA-256-verifies, and installs the pinned asusctl daemon
// payload into paths. It returns changed=false when the pinned payload is
// already installed.
func Install(ctx context.Context, client HTTPClient, arch string, paths Paths) (Manifest, bool, error) {
	art, err := PinnedArtifact(arch)
	if err != nil {
		return Manifest{}, false, err
	}
	if Installed(paths, arch) {
		m, err := ReadManifest(paths.Root)
		if err == nil {
			return m, false, nil
		}
	}
	if client == nil {
		return Manifest{}, false, errors.New("asusctl: HTTP client is required")
	}

	tmpDir, err := os.MkdirTemp("", "asusctl-dl-*")
	if err != nil {
		return Manifest{}, false, fmt.Errorf("asusctl: creating temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	archivePath := filepath.Join(tmpDir, "asusctl.tar.gz")
	if err := downloadVerified(ctx, client, art.URL, art.SHA256, archivePath); err != nil {
		return Manifest{}, false, err
	}

	rootParent := filepath.Dir(paths.Root)
	if err := os.MkdirAll(rootParent, 0o755); err != nil {
		return Manifest{}, false, fmt.Errorf("asusctl: creating %s: %w", rootParent, err)
	}
	stageDir, err := os.MkdirTemp(rootParent, ".asusctl-stage-*")
	if err != nil {
		return Manifest{}, false, fmt.Errorf("asusctl: creating staging dir: %w", err)
	}
	stageMoved := false
	defer func() {
		if !stageMoved {
			_ = os.RemoveAll(stageDir)
		}
	}()
	if err := os.Chmod(stageDir, 0o755); err != nil {
		return Manifest{}, false, fmt.Errorf("asusctl: chmod staging dir: %w", err)
	}

	configs, err := extractArchive(archivePath, art.TopDir, stageDir)
	if err != nil {
		return Manifest{}, false, err
	}

	manifest := Manifest{
		Version:       art.Version,
		Arch:          art.Arch,
		SHA256:        art.SHA256,
		LayoutVersion: LayoutVersion,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, false, err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := os.WriteFile(filepath.Join(stageDir, manifestName), manifestBytes, 0o644); err != nil {
		return Manifest{}, false, fmt.Errorf("asusctl: writing manifest: %w", err)
	}

	if err := swapDir(stageDir, paths.Root); err != nil {
		return Manifest{}, false, err
	}
	stageMoved = true

	if err := writeSystemConfigs(paths, configs); err != nil {
		return Manifest{}, false, err
	}
	return manifest, true, nil
}

// Remove deletes the installed asusctl daemon payload and system configuration
// files from paths, ignoring missing files.
func Remove(paths Paths) error {
	files := []string{
		filepath.Join(paths.SystemdDir, "asusd.service"),
		filepath.Join(paths.SystemdDir, "asus-shutdown.service"),
		filepath.Join(paths.UdevRulesDir, "99-asusd.rules"),
		filepath.Join(paths.DBusSystemDir, "asusd.conf"),
		filepath.Join(paths.EnvDir, "asusd.env"),
	}
	for _, f := range files {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("asusctl: removing %s: %w", f, err)
		}
	}
	if paths.EnvDir != "" {
		_ = os.Remove(paths.EnvDir)
	}
	if paths.Root != "" {
		if err := os.RemoveAll(paths.Root); err != nil {
			return fmt.Errorf("asusctl: removing %s: %w", paths.Root, err)
		}
	}
	return nil
}

func downloadVerified(ctx context.Context, client HTTPClient, url, wantSHA256, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("asusctl: building request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("asusctl: downloading release: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("asusctl: downloading release: HTTP %s", resp.Status)
	}

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("asusctl: opening download file: %w", err)
	}
	defer func() { _ = out.Close() }()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return fmt.Errorf("asusctl: reading release body: %w", err)
	}
	if n > maxDownloadBytes {
		return fmt.Errorf("asusctl: release archive exceeds %d bytes", maxDownloadBytes)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("asusctl: closing download file: %w", err)
	}

	gotSHA256 := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSHA256, wantSHA256) {
		return fmt.Errorf("asusctl: SHA-256 mismatch: got %s, want %s", gotSHA256, wantSHA256)
	}
	return nil
}

type extractedConfigs struct {
	asusdService        string
	asusShutdownService string
	udevRules           []byte
	dbusConf            []byte
}

func extractArchive(archivePath, topDir, stageDir string) (extractedConfigs, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return extractedConfigs{}, fmt.Errorf("asusctl: opening archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return extractedConfigs{}, fmt.Errorf("asusctl: opening gzip stream: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var cfg extractedConfigs
	var hasAsusd, hasShutdown, hasShareData bool

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return extractedConfigs{}, fmt.Errorf("asusctl: reading tar entry: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			return extractedConfigs{}, fmt.Errorf("asusctl: unsupported tar entry type %q for %s", hdr.Typeflag, hdr.Name)
		}

		rel, ok, err := stripArchiveTopDir(hdr.Name, topDir)
		if err != nil {
			return extractedConfigs{}, err
		}
		if !ok || rel == "" {
			continue
		}

		switch rel {
		case "usr/bin/asusd":
			if hdr.Typeflag != tar.TypeReg {
				return extractedConfigs{}, fmt.Errorf("asusctl: %s must be a regular file", rel)
			}
			if err := extractRegularFile(tr, filepath.Join(stageDir, "bin", "asusd"), 0o755); err != nil {
				return extractedConfigs{}, err
			}
			hasAsusd = true
		case "usr/bin/asus-shutdown":
			if hdr.Typeflag != tar.TypeReg {
				return extractedConfigs{}, fmt.Errorf("asusctl: %s must be a regular file", rel)
			}
			if err := extractRegularFile(tr, filepath.Join(stageDir, "bin", "asus-shutdown"), 0o755); err != nil {
				return extractedConfigs{}, err
			}
			hasShutdown = true
		case "usr/bin/asusctl":
			if hdr.Typeflag == tar.TypeReg {
				if err := extractRegularFile(tr, filepath.Join(stageDir, "bin", "asusctl"), 0o755); err != nil {
					return extractedConfigs{}, err
				}
			}
		case "usr/lib/systemd/system/asusd.service":
			data, err := readBoundedEntry(tr, hdr.Typeflag, rel, maxConfigBytes)
			if err != nil {
				return extractedConfigs{}, err
			}
			cfg.asusdService = string(data)
		case "usr/lib/systemd/system/asus-shutdown.service":
			data, err := readBoundedEntry(tr, hdr.Typeflag, rel, maxConfigBytes)
			if err != nil {
				return extractedConfigs{}, err
			}
			cfg.asusShutdownService = string(data)
		case "usr/lib/udev/rules.d/99-asusd.rules":
			data, err := readBoundedEntry(tr, hdr.Typeflag, rel, maxConfigBytes)
			if err != nil {
				return extractedConfigs{}, err
			}
			cfg.udevRules = data
		case "usr/share/dbus-1/system.d/asusd.conf":
			data, err := readBoundedEntry(tr, hdr.Typeflag, rel, maxConfigBytes)
			if err != nil {
				return extractedConfigs{}, err
			}
			cfg.dbusConf = data
		default:
			if rel == "usr/share/asusd" || strings.HasPrefix(rel, "usr/share/asusd/") {
				subRel := strings.TrimPrefix(rel, "usr/share/asusd")
				subRel = strings.TrimPrefix(subRel, "/")
				target := filepath.Join(stageDir, "share", "asusd")
				if subRel != "" {
					target = filepath.Join(target, filepath.FromSlash(subRel))
				}
				if hdr.Typeflag == tar.TypeDir {
					if err := os.MkdirAll(target, 0o755); err != nil {
						return extractedConfigs{}, fmt.Errorf("asusctl: creating %s: %w", target, err)
					}
				} else {
					if err := extractRegularFile(tr, target, 0o644); err != nil {
						return extractedConfigs{}, err
					}
					hasShareData = true
				}
			}
		}
	}

	if !hasAsusd || !hasShutdown || !hasShareData || cfg.asusdService == "" || len(cfg.udevRules) == 0 || len(cfg.dbusConf) == 0 {
		return extractedConfigs{}, errors.New("asusctl: release archive is missing required daemon files")
	}
	return cfg, nil
}

func stripArchiveTopDir(rawName, topDir string) (string, bool, error) {
	if rawName == "" {
		return "", false, errors.New("asusctl: empty tar entry path")
	}
	if strings.HasPrefix(rawName, "/") {
		return "", false, fmt.Errorf("asusctl: absolute tar entry path %q", rawName)
	}
	for _, seg := range strings.Split(rawName, "/") {
		if seg == ".." {
			return "", false, fmt.Errorf("asusctl: path traversal in tar entry %q", rawName)
		}
	}
	cleaned := path.Clean(strings.TrimSuffix(rawName, "/"))
	if cleaned == "." || cleaned == "" {
		return "", false, nil
	}
	if cleaned == topDir {
		return "", true, nil
	}
	prefix := topDir + "/"
	if !strings.HasPrefix(cleaned, prefix) {
		return "", false, fmt.Errorf("asusctl: unexpected archive prefix in %q (want %q)", rawName, topDir)
	}
	return strings.TrimPrefix(cleaned, prefix), true, nil
}

func readBoundedEntry(r io.Reader, typeflag byte, rel string, limit int64) ([]byte, error) {
	if typeflag != tar.TypeReg {
		return nil, fmt.Errorf("asusctl: %s must be a regular file", rel)
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("asusctl: reading %s: %w", rel, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("asusctl: %s exceeds %d bytes", rel, limit)
	}
	return data, nil
}

func extractRegularFile(r io.Reader, dest string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("asusctl: creating parent dir for %s: %w", dest, err)
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("asusctl: creating %s: %w", dest, err)
	}
	defer func() { _ = out.Close() }()

	n, err := io.Copy(out, io.LimitReader(r, maxPayloadBytes+1))
	if err != nil {
		return fmt.Errorf("asusctl: extracting %s: %w", dest, err)
	}
	if n > maxPayloadBytes {
		return fmt.Errorf("asusctl: %s exceeds %d bytes", dest, maxPayloadBytes)
	}
	return out.Close()
}

func swapDir(stageDir, targetDir string) error {
	backup := targetDir + ".old"
	_ = os.RemoveAll(backup)

	hadExisting := false
	if _, err := os.Lstat(targetDir); err == nil {
		if err := os.Rename(targetDir, backup); err != nil {
			return fmt.Errorf("asusctl: backing up %s: %w", targetDir, err)
		}
		hadExisting = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("asusctl: checking %s: %w", targetDir, err)
	}

	if err := os.Rename(stageDir, targetDir); err != nil {
		if hadExisting {
			_ = os.Rename(backup, targetDir)
		}
		return fmt.Errorf("asusctl: installing %s: %w", targetDir, err)
	}
	if hadExisting {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func writeSystemConfigs(paths Paths, cfg extractedConfigs) error {
	for _, dir := range []string{paths.SystemdDir, paths.UdevRulesDir, paths.DBusSystemDir, paths.EnvDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("asusctl: creating %s: %w", dir, err)
		}
	}

	asusdUnit := RewriteServiceUnit(cfg.asusdService, "ASUSD_EXEC", filepath.Join(paths.Root, "bin", "asusd"))
	if err := fsutil.WriteFileAtomic(filepath.Join(paths.SystemdDir, "asusd.service"), []byte(asusdUnit), 0o644); err != nil {
		return fmt.Errorf("asusctl: writing asusd.service: %w", err)
	}

	if cfg.asusShutdownService != "" {
		shutdownUnit := RewriteServiceUnit(cfg.asusShutdownService, "ASUS_SHUTDOWN_EXEC", filepath.Join(paths.Root, "bin", "asus-shutdown"))
		if err := fsutil.WriteFileAtomic(filepath.Join(paths.SystemdDir, "asus-shutdown.service"), []byte(shutdownUnit), 0o644); err != nil {
			return fmt.Errorf("asusctl: writing asus-shutdown.service: %w", err)
		}
	}

	if err := fsutil.WriteFileAtomic(filepath.Join(paths.UdevRulesDir, "99-asusd.rules"), cfg.udevRules, 0o644); err != nil {
		return fmt.Errorf("asusctl: writing 99-asusd.rules: %w", err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(paths.DBusSystemDir, "asusd.conf"), cfg.dbusConf, 0o644); err != nil {
		return fmt.Errorf("asusctl: writing asusd.conf: %w", err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(paths.EnvDir, "asusd.env"), []byte(envFileContentForRoot(paths.Root)), 0o644); err != nil {
		return fmt.Errorf("asusctl: writing asusd.env: %w", err)
	}
	return nil
}
