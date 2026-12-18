package asusctl

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedArtifact(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		art, err := PinnedArtifact(arch)
		if err != nil {
			t.Fatalf("PinnedArtifact(%q) unexpected error: %v", arch, err)
		}
		if art.URL == "" || art.SHA256 == "" || art.TopDir == "" {
			t.Fatalf("PinnedArtifact(%q) returned incomplete artifact: %+v", arch, art)
		}
	}
	if _, err := PinnedArtifact("386"); err == nil {
		t.Fatal("PinnedArtifact(386) succeeded, want error")
	}
}

func TestRewriteServiceUnit(t *testing.T) {
	raw := "[Unit]\nDescription=ASUS Daemon\n\n[Service]\nEnvironment=ASUSD_EXEC=/usr/bin/asusd\nExecStart=/usr/bin/asusd\n"
	got := RewriteServiceUnit(raw, "ASUSD_EXEC", "/opt/ublue-asusctl/bin/asusd")
	if !strings.HasPrefix(got, "# Managed by chairlift-helper\n") {
		t.Fatalf("rewritten unit missing managed header:\n%s", got)
	}
	if strings.Contains(got, "Environment=ASUSD_EXEC=") {
		t.Fatalf("rewritten unit kept Environment=ASUSD_EXEC:\n%s", got)
	}
	if !strings.Contains(got, "ExecStart=/opt/ublue-asusctl/bin/asusd\n") {
		t.Fatalf("rewritten unit missing updated ExecStart:\n%s", got)
	}
}

type tarEntrySpec struct {
	name     string
	body     string
	typeflag byte
	linkname string
}

func buildTestTarGz(t *testing.T, entries []tarEntrySpec) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     0o644,
			Linkname: e.linkname,
		}
		switch tf {
		case tar.TypeDir:
			hdr.Mode = 0o755
		case tar.TypeReg:
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader(%s): %v", e.name, err)
		}
		if tf == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("Write(%s): %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

type stubHTTPClient struct {
	status int
	body   []byte
	err    error
	calls  int
}

func (s *stubHTTPClient) Do(_ *http.Request) (*http.Response, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	status := s.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Body:       io.NopCloser(bytes.NewReader(s.body)),
	}, nil
}

func validTestEntries(topDir string) []tarEntrySpec {
	return []tarEntrySpec{
		{name: topDir + "/", typeflag: tar.TypeDir},
		{name: topDir + "/usr/bin/asusd", body: "asusd-bin"},
		{name: topDir + "/usr/bin/asus-shutdown", body: "shutdown-bin"},
		{name: topDir + "/usr/bin/asusctl", body: "asusctl-bin"},
		{name: topDir + "/usr/share/asusd/aura_support.ron", body: "aura-data"},
		{name: topDir + "/usr/lib/systemd/system/asusd.service", body: "[Service]\nEnvironment=ASUSD_EXEC=/usr/bin/asusd\nExecStart=/usr/bin/asusd\n"},
		{name: topDir + "/usr/lib/systemd/system/asus-shutdown.service", body: "[Service]\nEnvironment=ASUS_SHUTDOWN_EXEC=/usr/bin/asus-shutdown\nExecStart=/usr/bin/asus-shutdown\n"},
		{name: topDir + "/usr/lib/udev/rules.d/99-asusd.rules", body: `ACTION=="add", DRIVER=="asus-nb-wmi"`},
		{name: topDir + "/usr/share/dbus-1/system.d/asusd.conf", body: "<busconfig/>"},
	}
}

func testPaths(t *testing.T) Paths {
	t.Helper()
	base := t.TempDir()
	return Paths{
		Root:          filepath.Join(base, "opt", "ublue-asusctl"),
		SystemdDir:    filepath.Join(base, "etc", "systemd", "system"),
		UdevRulesDir:  filepath.Join(base, "etc", "udev", "rules.d"),
		DBusSystemDir: filepath.Join(base, "etc", "dbus-1", "system.d"),
		EnvDir:        filepath.Join(base, "etc", "asusd"),
	}
}

func withPinnedArtifact(t *testing.T, arch string, art Artifact) {
	t.Helper()
	orig := pinnedArtifacts[arch]
	pinnedArtifacts[arch] = art
	t.Cleanup(func() {
		pinnedArtifacts[arch] = orig
	})
}

func TestArchiveInstallAndRemove(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	archive, sum := buildTestTarGz(t, validTestEntries(topDir))
	withPinnedArtifact(t, "amd64", Artifact{
		Version: Version,
		Arch:    "amd64",
		URL:     "https://example.invalid/asusctl.tar.gz",
		SHA256:  sum,
		TopDir:  topDir,
	})

	paths := testPaths(t)
	client := &stubHTTPClient{body: archive}
	manifest, changed, err := Install(context.Background(), client, "amd64", paths)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !changed {
		t.Fatal("first Install returned changed=false, want true")
	}
	if manifest.SHA256 != sum || manifest.Arch != "amd64" || manifest.Version != Version {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if !Installed(paths, "amd64") {
		t.Fatal("Installed() = false after Install")
	}

	unitData, err := os.ReadFile(filepath.Join(paths.SystemdDir, "asusd.service"))
	if err != nil {
		t.Fatalf("ReadFile(asusd.service): %v", err)
	}
	if !strings.Contains(string(unitData), "ExecStart="+filepath.Join(paths.Root, "bin", "asusd")) {
		t.Fatalf("unexpected asusd.service:\n%s", string(unitData))
	}

	// Second install must be idempotent without downloading again.
	_, changed, err = Install(context.Background(), client, "amd64", paths)
	if err != nil {
		t.Fatalf("second Install failed: %v", err)
	}
	if changed {
		t.Fatal("second Install returned changed=true, want false")
	}
	if client.calls != 1 {
		t.Fatalf("HTTP client calls = %d, want 1", client.calls)
	}

	if err := Remove(paths); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if Installed(paths, "amd64") {
		t.Fatal("Installed() = true after Remove")
	}
	if _, err := os.Stat(paths.Root); !os.IsNotExist(err) {
		t.Fatalf("Root still exists after Remove: %v", err)
	}
	// Remove again is idempotent.
	if err := Remove(paths); err != nil {
		t.Fatalf("second Remove failed: %v", err)
	}
}

func TestArchiveRejectsBadSHA256(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	archive, _ := buildTestTarGz(t, validTestEntries(topDir))
	withPinnedArtifact(t, "amd64", Artifact{
		Version: Version,
		Arch:    "amd64",
		URL:     "https://example.invalid/asusctl.tar.gz",
		SHA256:  strings.Repeat("0", 64),
		TopDir:  topDir,
	})

	paths := testPaths(t)
	_, _, err := Install(context.Background(), &stubHTTPClient{body: archive}, "amd64", paths)
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
}

func TestArchiveRejectsTraversalAndSymlink(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	cases := []struct {
		name  string
		extra tarEntrySpec
	}{
		{
			name:  "traversal",
			extra: tarEntrySpec{name: topDir + "/../evil", body: "x"},
		},
		{
			name:  "symlink",
			extra: tarEntrySpec{name: topDir + "/usr/share/asusd/link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries := append(validTestEntries(topDir), tc.extra)
			archive, sum := buildTestTarGz(t, entries)
			withPinnedArtifact(t, "amd64", Artifact{
				Version: Version,
				Arch:    "amd64",
				URL:     "https://example.invalid/asusctl.tar.gz",
				SHA256:  sum,
				TopDir:  topDir,
			})
			paths := testPaths(t)
			if _, _, err := Install(context.Background(), &stubHTTPClient{body: archive}, "amd64", paths); err == nil {
				t.Fatalf("expected %s archive to be rejected", tc.name)
			}
		})
	}
}

func TestArchiveRejectsMissingRequiredFile(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	entries := validTestEntries(topDir)
	// Drop 99-asusd.rules (index 7).
	entries = append(entries[:7], entries[8:]...)
	archive, sum := buildTestTarGz(t, entries)
	withPinnedArtifact(t, "amd64", Artifact{
		Version: Version,
		Arch:    "amd64",
		URL:     "https://example.invalid/asusctl.tar.gz",
		SHA256:  sum,
		TopDir:  topDir,
	})
	paths := testPaths(t)
	if _, _, err := Install(context.Background(), &stubHTTPClient{body: archive}, "amd64", paths); err == nil {
		t.Fatal("expected missing required file to fail")
	}
}
