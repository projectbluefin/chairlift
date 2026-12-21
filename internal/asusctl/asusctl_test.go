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

// assertNoStagingLeftovers fails when Install left a staging or backup
// directory beside paths.Root.
func assertNoStagingLeftovers(t *testing.T, paths Paths) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(paths.Root))
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("ReadDir(%s): %v", filepath.Dir(paths.Root), err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".asusctl-stage-") || e.Name() == filepath.Base(paths.Root)+".old" {
			t.Fatalf("Install left %s beside %s", e.Name(), paths.Root)
		}
	}
}

func installPinned(t *testing.T, paths Paths, topDir string, entries []tarEntrySpec) (string, bool, error) {
	t.Helper()
	archive, sum := buildTestTarGz(t, entries)
	withPinnedArtifact(t, "amd64", Artifact{
		Version: Version,
		Arch:    "amd64",
		URL:     "https://example.invalid/asusctl.tar.gz",
		SHA256:  sum,
		TopDir:  topDir,
	})
	_, changed, err := Install(context.Background(), &stubHTTPClient{body: archive}, "amd64", paths)
	return sum, changed, err
}

func withEntryBody(entries []tarEntrySpec, suffix, body string) []tarEntrySpec {
	out := append([]tarEntrySpec(nil), entries...)
	for i := range out {
		if strings.HasSuffix(out[i].name, suffix) {
			out[i].body = body
		}
	}
	return out
}

func TestArchiveInstallReplacesOlderPayload(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	paths := testPaths(t)
	if _, changed, err := installPinned(t, paths, topDir, validTestEntries(topDir)); err != nil {
		t.Fatalf("first Install failed: %v", err)
	} else if !changed {
		t.Fatal("first Install returned changed=false, want true")
	}

	stale := filepath.Join(paths.Root, "share", "asusd", "stale.ron")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatalf("WriteFile(stale): %v", err)
	}
	staleBackup := paths.Root + ".old"
	if err := os.MkdirAll(staleBackup, 0o755); err != nil {
		t.Fatalf("MkdirAll(staleBackup): %v", err)
	}
	if err := os.WriteFile(filepath.Join(staleBackup, "leftover"), []byte("old"), 0o644); err != nil {
		t.Fatalf("WriteFile(staleBackup/leftover): %v", err)
	}

	// A new pin (different archive, different SHA-256) must replace the
	// payload instead of being skipped as already installed.
	v2Entries := withEntryBody(validTestEntries(topDir), "/usr/bin/asusd", "asusd-bin-v2")
	v2Entries = withEntryBody(v2Entries, "/usr/lib/udev/rules.d/99-asusd.rules", `ACTION=="add", DRIVER=="asus-nb-wmi", TAG+="v2"`)
	newSum, changed, err := installPinned(t, paths, topDir, v2Entries)
	if err != nil {
		t.Fatalf("upgrade Install failed: %v", err)
	}
	if !changed {
		t.Fatal("upgrade Install returned changed=false, want true")
	}
	m, err := ReadManifest(paths.Root)
	if err != nil {
		t.Fatalf("ReadManifest after upgrade: %v", err)
	}
	if m.SHA256 != newSum {
		t.Fatalf("manifest SHA256 = %s, want %s", m.SHA256, newSum)
	}
	got, err := os.ReadFile(filepath.Join(paths.Root, "bin", "asusd"))
	if err != nil {
		t.Fatalf("ReadFile(asusd): %v", err)
	}
	if string(got) != "asusd-bin-v2" {
		t.Fatalf("asusd = %q after upgrade, want new payload", got)
	}
	rules, err := os.ReadFile(filepath.Join(paths.UdevRulesDir, "99-asusd.rules"))
	if err != nil {
		t.Fatalf("ReadFile(99-asusd.rules): %v", err)
	}
	if !strings.Contains(string(rules), `TAG+="v2"`) {
		t.Fatalf("99-asusd.rules = %q after upgrade, want updated rules", rules)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("file from the old payload survived the upgrade: %v", err)
	}
	if !Installed(paths, "amd64") {
		t.Fatal("Installed() = false after upgrade")
	}
	assertNoStagingLeftovers(t, paths)
}

func TestArchiveFailedInstallKeepsExistingPayload(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	paths := testPaths(t)
	oldSum, _, err := installPinned(t, paths, topDir, validTestEntries(topDir))
	if err != nil {
		t.Fatalf("first Install failed: %v", err)
	}

	// The new archive passes its SHA-256 check but lacks 99-asusd.rules, so
	// extraction fails after the staging directory exists and has files written.
	broken := withEntryBody(validTestEntries(topDir), "/usr/bin/asusd", "asusd-bin-v2")
	broken = append(broken[:7], broken[8:]...)
	if _, changed, err := installPinned(t, paths, topDir, broken); err == nil {
		t.Fatal("Install of an incomplete archive succeeded, want error")
	} else if changed {
		t.Fatal("failed Install returned changed=true, want false")
	}

	m, err := ReadManifest(paths.Root)
	if err != nil {
		t.Fatalf("ReadManifest after failed install: %v", err)
	}
	if m.SHA256 != oldSum {
		t.Fatalf("manifest SHA256 = %s after failed install, want previous %s", m.SHA256, oldSum)
	}
	got, err := os.ReadFile(filepath.Join(paths.Root, "bin", "asusd"))
	if err != nil {
		t.Fatalf("ReadFile(asusd): %v", err)
	}
	if string(got) != "asusd-bin" {
		t.Fatalf("asusd = %q after failed install, want previous payload", got)
	}
	for _, p := range []string{
		filepath.Join(paths.SystemdDir, "asusd.service"),
		filepath.Join(paths.SystemdDir, "asus-shutdown.service"),
		filepath.Join(paths.UdevRulesDir, "99-asusd.rules"),
		filepath.Join(paths.DBusSystemDir, "asusd.conf"),
		filepath.Join(paths.EnvDir, "asusd.env"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s missing after failed install: %v", p, err)
		}
	}
	assertNoStagingLeftovers(t, paths)
}

func TestSwapDirRestoresExistingOnFailure(t *testing.T) {
	paths := testPaths(t)
	existingBin := filepath.Join(paths.Root, "bin", "asusd")
	if err := os.MkdirAll(filepath.Dir(existingBin), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(existingBin, []byte("asusd-bin-v1"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	missingStage := filepath.Join(filepath.Dir(paths.Root), ".asusctl-stage-missing")
	if err := swapDir(missingStage, paths.Root); err == nil {
		t.Fatal("swapDir with missing staging dir succeeded, want error")
	}

	got, err := os.ReadFile(existingBin)
	if err != nil {
		t.Fatalf("existing payload was not restored after swapDir failure: %v", err)
	}
	if string(got) != "asusd-bin-v1" {
		t.Fatalf("restored asusd = %q, want %q", got, "asusd-bin-v1")
	}
	assertNoStagingLeftovers(t, paths)
}

func TestArchiveInstallRejectsHTTPError(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"

	t.Run("fresh install", func(t *testing.T) {
		archive, sum := buildTestTarGz(t, validTestEntries(topDir))
		withPinnedArtifact(t, "amd64", Artifact{
			Version: Version,
			Arch:    "amd64",
			URL:     "https://example.invalid/asusctl.tar.gz",
			SHA256:  sum,
			TopDir:  topDir,
		})
		paths := testPaths(t)
		// The body is the valid archive, so only the status check can refuse it.
		client := &stubHTTPClient{status: http.StatusNotFound, body: archive}
		_, changed, err := Install(context.Background(), client, "amd64", paths)
		if err == nil || !strings.Contains(err.Error(), "HTTP") {
			t.Fatalf("expected HTTP status error, got %v", err)
		}
		if changed {
			t.Fatal("failed Install returned changed=true, want false")
		}
		if _, err := os.Stat(paths.Root); !os.IsNotExist(err) {
			t.Fatalf("Root exists after HTTP error: %v", err)
		}
		assertNoStagingLeftovers(t, paths)
	})

	t.Run("upgrade preserves existing payload", func(t *testing.T) {
		paths := testPaths(t)
		oldSum, _, err := installPinned(t, paths, topDir, validTestEntries(topDir))
		if err != nil {
			t.Fatalf("first Install failed: %v", err)
		}

		v2Archive, v2Sum := buildTestTarGz(t, withEntryBody(validTestEntries(topDir), "/usr/bin/asusd", "asusd-bin-v2"))
		withPinnedArtifact(t, "amd64", Artifact{
			Version: Version,
			Arch:    "amd64",
			URL:     "https://example.invalid/asusctl.tar.gz",
			SHA256:  v2Sum,
			TopDir:  topDir,
		})
		client := &stubHTTPClient{status: http.StatusServiceUnavailable, body: v2Archive}
		_, changed, err := Install(context.Background(), client, "amd64", paths)
		if err == nil || !strings.Contains(err.Error(), "HTTP") {
			t.Fatalf("expected HTTP status error, got %v", err)
		}
		if changed {
			t.Fatal("failed upgrade returned changed=true, want false")
		}
		m, err := ReadManifest(paths.Root)
		if err != nil {
			t.Fatalf("ReadManifest after HTTP error: %v", err)
		}
		if m.SHA256 != oldSum {
			t.Fatalf("manifest SHA256 = %s after HTTP error, want previous %s", m.SHA256, oldSum)
		}
		got, err := os.ReadFile(filepath.Join(paths.Root, "bin", "asusd"))
		if err != nil {
			t.Fatalf("ReadFile(asusd): %v", err)
		}
		if string(got) != "asusd-bin" {
			t.Fatalf("asusd = %q after HTTP error, want previous payload", got)
		}
		assertNoStagingLeftovers(t, paths)
	})
}

func TestArchiveRejectsUnexpectedEntries(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	cases := []struct {
		name    string
		extra   tarEntrySpec
		wantErr []string
	}{
		{
			name:  "absolute path",
			extra: tarEntrySpec{name: "/" + topDir + "/usr/share/asusd/evil", body: "x"},
			// archive/tar may refuse the name itself (GODEBUG tarinsecurepath)
			// before stripArchiveTopDir sees it; either refusal is correct.
			wantErr: []string{"absolute tar entry path", "insecure"},
		},
		{
			name:    "foreign top directory",
			extra:   tarEntrySpec{name: "other-top/usr/share/asusd/evil", body: "x"},
			wantErr: []string{"unexpected archive prefix"},
		},
		{
			name:    "hard link",
			extra:   tarEntrySpec{name: topDir + "/usr/share/asusd/link", typeflag: tar.TypeLink, linkname: topDir + "/usr/bin/asusd"},
			wantErr: []string{"unsupported tar entry type"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths := testPaths(t)
			_, _, err := installPinned(t, paths, topDir, append(validTestEntries(topDir), tc.extra))
			if err == nil {
				t.Fatalf("expected %s archive to be rejected", tc.name)
			}
			matched := false
			for _, want := range tc.wantErr {
				if strings.Contains(err.Error(), want) {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("error = %v, want one of %q", err, tc.wantErr)
			}
			if _, err := os.Stat(paths.Root); !os.IsNotExist(err) {
				t.Fatalf("Root exists after rejected archive: %v", err)
			}
			assertNoStagingLeftovers(t, paths)
		})
	}
}

func TestStripArchiveTopDirRejectsInvalidPaths(t *testing.T) {
	topDir := "asusctl-6.5.0-ubuntu-22.04-amd64"
	cases := []struct {
		name    string
		rawName string
		wantErr string
	}{
		{
			name:    "empty path",
			rawName: "",
			wantErr: "empty tar entry path",
		},
		{
			name:    "absolute path",
			rawName: "/" + topDir + "/usr/share/asusd/evil",
			wantErr: "absolute tar entry path",
		},
		{
			name:    "traversal",
			rawName: topDir + "/../evil",
			wantErr: "path traversal",
		},
		{
			name:    "foreign prefix",
			rawName: "other-top/usr/share/asusd/evil",
			wantErr: "unexpected archive prefix",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := stripArchiveTopDir(tc.rawName, topDir)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("stripArchiveTopDir(%q) err = %v, want %q", tc.rawName, err, tc.wantErr)
			}
		})
	}
}
