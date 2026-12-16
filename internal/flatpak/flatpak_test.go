package flatpak

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

func installCapturingFlatpak(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	script := filepath.Join(dir, "flatpak")
	source := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CHAIRLIFT_FLATPAK_ARGS\"\n" + body + "\n"
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_ARGS", capture)
	return capture
}

func capturedFlatpakArgs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read captured flatpak arguments: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestParseRefList(t *testing.T) {
	tests := []struct {
		name        string
		output      string
		installFlag string
		kind        Kind
		want        []Application
	}{
		{
			name:        "tab-separated system applications",
			output:      "Firefox\torg.mozilla.firefox\t120.0\n",
			installFlag: "--system",
			kind:        KindApplication,
			want: []Application{{
				Name: "Firefox", ApplicationID: "org.mozilla.firefox", Version: "120.0",
				Installation: "system", Kind: KindApplication,
			}},
		},
		{
			name:        "space-separated user application",
			output:      "GIMP org.gimp.GIMP 2.10",
			installFlag: "--user",
			kind:        KindApplication,
			want: []Application{{
				Name: "GIMP", ApplicationID: "org.gimp.GIMP", Version: "2.10",
				Installation: "user", Kind: KindApplication,
			}},
		},
		{
			// Runtimes commonly publish no version; the empty column must
			// stay a column so the branch lands in Branch and the
			// multi-word name stays whole.
			name:        "multi-word name with an empty version column",
			output:      "Mesa extension\torg.freedesktop.Platform.GL.default\t\t24.08\n",
			installFlag: "--system",
			kind:        KindRuntime,
			want: []Application{{
				Name: "Mesa extension", ApplicationID: "org.freedesktop.Platform.GL.default", Branch: "24.08",
				Installation: "system", Kind: KindRuntime,
			}},
		},
		{
			// A runtime extension is the shape `--app` never reports. The
			// kind comes from the requested filter, not from the ref
			// column, so the classification survives a row that has to
			// fall back to whitespace splitting.
			name:        "user runtime extension",
			output:      "MangoHud\torg.freedesktop.Platform.VulkanLayer.MangoHud\t0.8.1\n",
			installFlag: "--user",
			kind:        KindRuntime,
			want: []Application{{
				Name: "MangoHud", ApplicationID: "org.freedesktop.Platform.VulkanLayer.MangoHud",
				Version: "0.8.1", Installation: "user", Kind: KindRuntime,
			}},
		},
		{
			// Flathub publishes a runtime extension in one branch per
			// Platform release, and several may be installed at once; the
			// branch column is what tells those rows apart.
			name:        "runtime extension rows carry their branch",
			output:      "MangoHud\torg.freedesktop.Platform.VulkanLayer.MangoHud\t0.8.4\t25.08\nMangoHud\torg.freedesktop.Platform.VulkanLayer.MangoHud\t0.8.4\t26.08\n",
			installFlag: "--system",
			kind:        KindRuntime,
			want: []Application{
				{Name: "MangoHud", ApplicationID: "org.freedesktop.Platform.VulkanLayer.MangoHud", Version: "0.8.4", Branch: "25.08", Installation: "system", Kind: KindRuntime},
				{Name: "MangoHud", ApplicationID: "org.freedesktop.Platform.VulkanLayer.MangoHud", Version: "0.8.4", Branch: "26.08", Installation: "system", Kind: KindRuntime},
			},
		},
		{
			name:        "malformed and blank rows are skipped",
			output:      "\nnot-enough-fields\n",
			installFlag: "--user",
			kind:        KindApplication,
			want:        nil,
		},
		{name: "empty output", output: "", installFlag: "--system", kind: KindApplication, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRefList(tt.output, tt.installFlag, tt.kind)
			if err != nil {
				t.Fatalf("parseRefList() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseRefList() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestRefBranchReadsTheLastRefSegment(t *testing.T) {
	for ref, want := range map[string]string{
		"org.freedesktop.Platform/x86_64/26.08\n":                            "26.08",
		"runtime/org.freedesktop.Platform.VulkanLayer.MangoHud/x86_64/25.08": "25.08",
	} {
		if got, err := RefBranch(ref); err != nil || got != want {
			t.Errorf("RefBranch(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	for _, ref := range []string{"", "org.freedesktop.Platform", "org.freedesktop.Platform/x86_64/", "a/b/c/d/e"} {
		if got, err := RefBranch(ref); err == nil {
			t.Errorf("RefBranch(%q) = %q, want an error", ref, got)
		}
	}
}

func TestCommandWrappersUseExpectedArguments(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })

	body := `case "$1" in
list) case "$*" in
  *--columns=application,arch,branch*) printf 'org.mozilla.firefox\tx86_64\tstable\t120.0\tcurrent\t\n' ;;
  *) printf 'Firefox\torg.mozilla.firefox\tx86_64\tstable\t120.0\tcurrent\n' ;;
esac ;;
remotes) printf 'flathub\n' ;;
remote-ls) printf 'Firefox\torg.mozilla.firefox\t121.0\n' ;;
info|remote-info) printf 'org.freedesktop.Platform/x86_64/26.08\n' ;;
esac`
	capture := installCapturingFlatpak(t, body)

	tests := []struct {
		name string
		run  func() error
		want []string
	}{
		{
			name: "list user applications",
			run: func() error {
				apps, err := ListUserApplications()
				if err == nil && (len(apps) != 1 || apps[0].Installation != "user") {
					return errors.New("user application result was not parsed")
				}
				return err
			},
			want: []string{"list", "--user", "--app", "--columns=name,application,version,branch"},
		},
		{
			name: "list system applications",
			run: func() error {
				apps, err := ListSystemApplications()
				if err == nil && (len(apps) != 1 || apps[0].Installation != "system") {
					return errors.New("system application result was not parsed")
				}
				return err
			},
			want: []string{"list", "--system", "--app", "--columns=name,application,version,branch"},
		},
		{
			// The regression this guards: a runtime extension is invisible
			// to `list --app`, so the runtime listings must ask for
			// `--runtime` rather than reusing the application filter.
			name: "list user runtimes",
			run: func() error {
				runtimes, err := ListUserRuntimes()
				if err == nil && (len(runtimes) != 1 || runtimes[0].Kind != KindRuntime || runtimes[0].Installation != "user") {
					return errors.New("user runtime result was not parsed")
				}
				return err
			},
			want: []string{"list", "--user", "--runtime", "--columns=name,application,version,branch"},
		},
		{
			name: "list system runtimes",
			run: func() error {
				runtimes, err := ListSystemRuntimes()
				if err == nil && (len(runtimes) != 1 || runtimes[0].Kind != KindRuntime || runtimes[0].Installation != "system") {
					return errors.New("system runtime result was not parsed")
				}
				return err
			},
			want: []string{"list", "--system", "--runtime", "--columns=name,application,version,branch"},
		},
		{name: "install user", run: func() error { return Install("org.example.App", true) }, want: []string{"install", "-y", "--user", "org.example.App"}},
		{name: "install system", run: func() error { return Install("org.example.App", false) }, want: []string{"install", "-y", "--system", "org.example.App"}},
		{name: "install from remote user", run: func() error { return InstallFromRemote("org.example.App", "flathub", true) }, want: []string{"install", "-y", "--user", "flathub", "org.example.App"}},
		{name: "install from remote system default", run: func() error { return InstallFromRemote("org.example.App", "", false) }, want: []string{"install", "-y", "--system", "org.example.App"}},
		{
			name: "sandbox command user",
			run: func() error {
				_, err := RunCommand(context.Background(), "org.example.App", "gsettings", true, "get", "org.example.schema", "key")
				return err
			},
			want: []string{"run", "--user", "--command=gsettings", "org.example.App", "get", "org.example.schema", "key"},
		},
		{
			name: "sandbox command system",
			run: func() error {
				_, err := RunCommand(context.Background(), "org.example.App", "gsettings", false, "get", "org.example.schema", "key")
				return err
			},
			want: []string{"run", "--system", "--command=gsettings", "org.example.App", "get", "org.example.schema", "key"},
		},
		{name: "uninstall user", run: func() error { return Uninstall("org.example.App", true) }, want: []string{"uninstall", "-y", "--user", "org.example.App"}},
		{name: "uninstall system", run: func() error { return Uninstall("org.example.App", false) }, want: []string{"uninstall", "-y", "--system", "org.example.App"}},
		{
			name: "installed app runtime",
			run: func() error {
				runtime, err := AppRuntime("org.example.App")
				if err == nil && runtime != "org.freedesktop.Platform/x86_64/26.08" {
					return errors.New("installed runtime was not returned trimmed")
				}
				return err
			},
			want: []string{"info", "--show-runtime", "org.example.App"},
		},
		{
			name: "remote app runtime system",
			run: func() error {
				runtime, err := RemoteAppRuntime("flathub", "org.example.App", false)
				if err == nil && runtime != "org.freedesktop.Platform/x86_64/26.08" {
					return errors.New("remote runtime was not returned trimmed")
				}
				return err
			},
			want: []string{"remote-info", "--system", "--app", "--show-runtime", "flathub", "org.example.App"},
		},
		{name: "update one user app", run: func() error { return Update(context.Background(), "org.example.App", true) }, want: []string{"update", "-y", "--user", "org.example.App"}},
		{name: "update all system apps", run: func() error { return Update(context.Background(), "", false) }, want: []string{"update", "-y", "--system"}},
		{
			name: "list user app updates",
			run: func() error {
				updates, err := ListUpdates(context.Background(), true)
				if err == nil && (len(updates) != 1 || updates[0].Installation != "user") {
					return errors.New("user update result was not parsed")
				}
				return err
			},
			// ListUpdates now ends with the installed-refs read it uses to
			// drop phantom updates; TestUpdateListArgs covers remote-ls.
			want: []string{"list", "--user", "--all", "--columns=application,arch,branch,version,active,options"},
		},
		{
			name: "exact ref presence reads the full inventory",
			run: func() error {
				installed, err := RefInstalled(context.Background(), "org.mozilla.firefox", "x86_64", "stable", true)
				if err == nil && !installed {
					return errors.New("installed ref was not found")
				}
				return err
			},
			want: []string{"list", "--user", "--all", "--columns=application,arch,branch,version,active,options"},
		},
		{name: "remove all user apps", run: RemoveAllUser, want: []string{"uninstall", "--user", "--all", "-y"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(); err != nil {
				t.Fatalf("wrapper returned error: %v", err)
			}
			if got := capturedFlatpakArgs(t, capture); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("flatpak arguments = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestListUpdatesHonoursContextCancellation ensures the remote-ls query on the
// reconciliation path can be cancelled: a cancelled ctx must abort the flatpak
// invocation promptly instead of waiting out the read timeout, so an uncancellable
// network call can never linger on the mutation path.
func TestListUpdatesHonoursContextCancellation(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })

	// Fake flatpak that records its arguments then blocks until killed, so a
	// ctx that is not honoured would hang the test rather than return.
	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	script := filepath.Join(dir, "flatpak")
	source := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CHAIRLIFT_FLATPAK_ARGS\"\nsleep 30\n"
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	// Prepend the system PATH so the blocking command resolves; the isolated
	// temp dir alone has no shell utilities.
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("CHAIRLIFT_FLATPAK_ARGS", capture)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, err := ListUpdates(ctx, true)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("ListUpdates error = nil, want a cancellation error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListUpdates error = %v, want context.Canceled", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("ListUpdates took %v; cancelled ctx should abort well under the 30s read timeout", elapsed)
	}
}

// TestListUpdatesInstalledRefsHonoursCancellation covers the second query the
// phantom filter adds: a cancellation during the installed-refs read must
// abort the run instead of being logged as a failed read and returning a
// stale inventory as success.
func TestListUpdatesInstalledRefsHonoursCancellation(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })

	dir := t.TempDir()
	script := filepath.Join(dir, "flatpak")
	source := `#!/bin/sh
case "$1" in
remotes) printf 'flathub\n' ;;
remote-ls) printf 'Ghostty\tcom.mitchellh.ghostty\t1.3.1\taaaaaaaaaaaa\tx86_64\tmaster\n' ;;
list) : > "$CHAIRLIFT_LIST_MARKER"; sleep 30 ;;
esac
exit 0
`
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	// Prepend the system PATH so `sleep` resolves; the temp dir alone has no
	// shell utilities.
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	marker := filepath.Join(dir, "list-started")
	t.Setenv("CHAIRLIFT_LIST_MARKER", marker)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for range 400 {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()

	start := time.Now()
	_, err := ListUpdates(ctx, true)
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListUpdates error = %v, want context.Canceled", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("ListUpdates took %v; cancellation during the installed-refs read must abort promptly", elapsed)
	}
}

// Issue #810: an OCI remote's `remote-ls --updates` lists an application whose
// deployed image is already current, so `flatpak update` applies nothing.
// ListUpdates must drop that phantom by matching the remote checksum against
// the deployed OSTree commit or the deployed OCI alt-id. A differing checksum
// is a real update even when the version matches (a rebuild), and refs are
// matched per application/arch/branch so one branch cannot clear another.
func TestListUpdatesDropsPhantomOCIUpdate(t *testing.T) {
	dryrun.Set(false)
	tests := []struct {
		name          string
		remoteRow     string
		installedRows string
		wantUpdates   []UpdateInfo
	}{
		{
			name:          "OCI alt-id matches the remote checksum",
			remoteRow:     "Ghostty\tcom.mitchellh.ghostty\t1.3.1\taaaaaaaaaaaa\tx86_64\tmaster",
			installedRows: "com.mitchellh.ghostty\tx86_64\tmaster\t1.3.0\tbbbbbbbbbbbb\tcurrent,alt-id=aaaaaaaaaaaa",
			wantUpdates:   nil,
		},
		{
			name:          "OSTree active commit matches the remote checksum",
			remoteRow:     "Firefox\torg.mozilla.firefox\t131.0\taaaaaaaaaaaa\tx86_64\tstable",
			installedRows: "org.mozilla.firefox\tx86_64\tstable\t131.0\taaaaaaaaaaaa\tcurrent",
			wantUpdates:   nil,
		},
		{
			name:          "rebuild keeps the version but changes the checksum",
			remoteRow:     "Ghostty\tcom.mitchellh.ghostty\t1.3.1\tbbbbbbbbbbbb\tx86_64\tmaster",
			installedRows: "com.mitchellh.ghostty\tx86_64\tmaster\t1.3.1\taaaaaaaaaaaa\tcurrent",
			wantUpdates: []UpdateInfo{{
				Name: "Ghostty", ApplicationID: "com.mitchellh.ghostty", CurrentVersion: "1.3.1", NewVersion: "1.3.1",
				Commit: "bbbbbbbbbbbb", Arch: "x86_64", Branch: "master", Installation: "user",
			}},
		},
		{
			name:      "another branch's commit does not clear this ref",
			remoteRow: "Foo\tcom.example.Foo\t2.0\tbbbbbbbbbbbb\tx86_64\tstable",
			installedRows: "com.example.Foo\tx86_64\tstable\t2.0\taaaaaaaaaaaa\tcurrent\n" +
				"com.example.Foo\tx86_64\tbeta\t1.9\tbbbbbbbbbbbb\tcurrent",
			wantUpdates: []UpdateInfo{{
				Name: "Foo", ApplicationID: "com.example.Foo", CurrentVersion: "2.0", NewVersion: "2.0",
				Commit: "bbbbbbbbbbbb", Arch: "x86_64", Branch: "stable", Installation: "user",
			}},
		},
		{
			name:          "missing remote checksum keeps the update with its installed version",
			remoteRow:     "Ghostty\tcom.mitchellh.ghostty\t1.3.1\t\tx86_64\tmaster",
			installedRows: "com.mitchellh.ghostty\tx86_64\tmaster\t1.3.0\taaaaaaaaaaaa\tcurrent",
			wantUpdates: []UpdateInfo{{
				Name: "Ghostty", ApplicationID: "com.mitchellh.ghostty", CurrentVersion: "1.3.0", NewVersion: "1.3.1",
				Arch: "x86_64", Branch: "master", Installation: "user",
			}},
		},
		// An installed app need not publish a version, so `flatpak list`
		// leaves that column blank. The blank must not shift the active
		// commit or options columns the phantom check reads.
		{
			name:          "blank installed version still matches the OSTree active commit",
			remoteRow:     "Firefox\torg.mozilla.firefox\t131.0\taaaaaaaaaaaa\tx86_64\tstable",
			installedRows: "org.mozilla.firefox\tx86_64\tstable\t\taaaaaaaaaaaa\tcurrent",
			wantUpdates:   nil,
		},
		{
			name:          "blank installed version still matches the OCI alt-id",
			remoteRow:     "Ghostty\tcom.mitchellh.ghostty\t1.3.1\taaaaaaaaaaaa\tx86_64\tmaster",
			installedRows: "com.mitchellh.ghostty\tx86_64\tmaster\t\tbbbbbbbbbbbb\tcurrent,alt-id=aaaaaaaaaaaa",
			wantUpdates:   nil,
		},
		{
			name:          "blank installed version keeps a real update without an installed version",
			remoteRow:     "Ghostty\tcom.mitchellh.ghostty\t1.3.2\tbbbbbbbbbbbb\tx86_64\tmaster",
			installedRows: "com.mitchellh.ghostty\tx86_64\tmaster\t\taaaaaaaaaaaa\tcurrent",
			wantUpdates: []UpdateInfo{{
				Name: "Ghostty", ApplicationID: "com.mitchellh.ghostty", NewVersion: "1.3.2",
				Commit: "bbbbbbbbbbbb", Arch: "x86_64", Branch: "master", Installation: "user",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			source := "#!/bin/sh\ncase \"$1\" in\n" +
				"remotes) printf 'tuna-os\\n' ;;\n" +
				"remote-ls) printf '" + tt.remoteRow + "\\n' ;;\n" +
				"list) printf '" + tt.installedRows + "\\n' ;;\n" +
				"*) exit 1 ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
				t.Fatalf("write fake flatpak: %v", err)
			}
			t.Setenv("PATH", dir)

			got, err := ListUpdates(context.Background(), true)
			if err != nil {
				t.Fatalf("ListUpdates error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.wantUpdates) {
				t.Fatalf("ListUpdates = %#v, want %#v", got, tt.wantUpdates)
			}
		})
	}
}

func TestUninstallUnusedRunsBothScopes(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })

	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	script := filepath.Join(dir, "flatpak")
	// Append (not overwrite) so both scope invocations are recorded.
	source := "#!/bin/sh\necho \"$@\" >> \"$CHAIRLIFT_FLATPAK_ARGS\"\n"
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_ARGS", capture)

	_, err := UninstallUnused()
	if err != nil {
		t.Fatalf("UninstallUnused() error = %v", err)
	}

	got := capturedFlatpakArgs(t, capture)
	want := []string{
		"uninstall --unused -y --user",
		"uninstall --unused -y --system",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flatpak arguments = %v, want %v", got, want)
	}
}

// TestUninstallUnusedReportsScopeError ensures an error from either scope is
// surfaced (wrapped with its scope) instead of being swallowed, so the UI can
// report that cleanup did not fully succeed.
func TestUninstallUnusedReportsScopeError(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })

	// Fail only the system-scope invocation.
	installCapturingFlatpak(t, `case "$@" in *--system*) echo 'system failed' >&2; exit 1;; esac`)

	_, err := UninstallUnused()
	if err == nil || !strings.Contains(err.Error(), "system scope") || !strings.Contains(err.Error(), "system failed") {
		t.Fatalf("error = %v, want it to mention the system scope and its failure", err)
	}
}

func TestQueryFailuresPropagate(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	installCapturingFlatpak(t, `echo 'query failed' >&2; exit 7`)

	tests := []struct {
		name string
		run  func() error
	}{
		{name: "applications", run: func() error { _, err := ListUserApplications(); return err }},
		{name: "updates", run: func() error { _, err := ListUpdates(context.Background(), false); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil || !strings.Contains(err.Error(), "query failed") {
				t.Fatalf("query error = %v, want propagated stderr", err)
			}
		})
	}
}

func TestDryRunSkipsEveryStateChangingCommand(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })
	t.Setenv("PATH", t.TempDir())

	for command := range stateChangingCommands {
		t.Run(command, func(t *testing.T) {
			output, err := runFlatpakCommand(command, "--example")
			if err != nil {
				t.Fatalf("runFlatpakCommand dry-run error = %v", err)
			}
			want := "[DRY-RUN] Would execute: flatpak " + command + " --example"
			if output != want {
				t.Fatalf("dry-run output = %q, want %q", output, want)
			}
		})
	}
	if !dryrun.Enabled() {
		t.Fatal("dryrun.Enabled() = false after dryrun.Set(true)")
	}
}

func TestUpdateListArgs(t *testing.T) {
	tests := []struct {
		name string
		user bool
		want []string
	}{
		{name: "user installation", user: true, want: []string{"remote-ls", "--updates", "--all", "--columns=name,application,version,commit,arch,branch", "--user", "flathub"}},
		{name: "system installation", user: false, want: []string{"remote-ls", "--updates", "--all", "--columns=name,application,version,commit,arch,branch", "--system", "flathub"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := updateListArgs(tt.user, "flathub"); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("updateListArgs(%v, flathub) = %v, want %v", tt.user, got, tt.want)
			}
		})
	}
}

func TestParseUpdateRemotesSkipsOnlyDisabledRemotes(t *testing.T) {
	output := "flathub\n" +
		"testhub\toci,no-gpg-verify\n" +
		"goose-origin\tdisabled,no-enumerate,no-gpg-verify\n" +
		"flathub-beta\tno-enumerate\n" +
		"\n"
	want := []string{"flathub", "testhub", "flathub-beta"}
	if got := parseUpdateRemotes(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("parseUpdateRemotes = %q, want %q", got, want)
	}
}

// fakeRemotesFlatpak installs a flatpak stand-in for the per-remote update
// query of issue #471. It lists the user remotes flathub, test-center, and
// fedora; flathub offers a Firefox update, fedora a GIMP update, and
// test-center fails like a remote whose host no longer resolves. appOrigins
// and runtimeOrigins are the origin remotes of the installed applications
// and runtimes, which `list --columns=origin` reports according to its
// `--app`/`--runtime` filter, as flatpak does. Every invocation is appended
// to the returned log.
func fakeRemotesFlatpak(t *testing.T, appOrigins, runtimeOrigins string) string {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := `#!/bin/sh
printf '%s\n' "$*" >> "$CHAIRLIFT_FLATPAK_LOG"
case "$1" in
remotes) printf 'flathub\ntest-center\tno-gpg-verify\nfedora\n' ;;
list)
	case "$*" in
	*--app*) printf '` + appOrigins + `' ;;
	*--runtime*) printf '` + runtimeOrigins + `' ;;
	*) printf '` + appOrigins + runtimeOrigins + `' ;;
	esac ;;
remote-ls)
	case "$6" in
	flathub) printf 'Firefox\torg.mozilla.firefox\t131.0\n' ;;
	fedora) printf 'GIMP\torg.gimp.GIMP\t3.0\n' ;;
	*) echo "error: Unable to load summary from remote $6: Could not resolve hostname" >&2; exit 1 ;;
	esac ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)
	return logPath
}

var healthyRemoteUpdates = []UpdateInfo{
	{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "131.0", Installation: "user"},
	{Name: "GIMP", ApplicationID: "org.gimp.GIMP", NewVersion: "3.0", Installation: "user"},
}

// Issue #471: a remote left behind after its application was uninstalled
// made `remote-ls --updates` fail for the whole installation, so the update
// check failed. A broken remote nothing installed comes from is ignored, and
// every healthy remote's updates are still listed.
func TestListUpdatesIgnoresABrokenUnusedRemote(t *testing.T) {
	dryrun.Set(false)
	logPath := fakeRemotesFlatpak(t, `flathub\nflathub\nfedora\n`, `flathub\n`)

	updates, err := ListUpdates(context.Background(), true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v, want the unused broken remote ignored", err)
	}
	if !reflect.DeepEqual(updates, healthyRemoteUpdates) {
		t.Fatalf("ListUpdates = %#v, want %#v", updates, healthyRemoteUpdates)
	}
	want := []string{
		"remotes --user --columns=name,options",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --user flathub",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --user test-center",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --user fedora",
		"list --user --all --columns=origin",
		"list --user --all --columns=application,arch,branch,version,active,options",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("ListUpdates ran %q, want %q", got, want)
	}
}

// A remote serving only runtimes still supplies updates the user needs.
func TestListUpdatesReportsABrokenRemoteServingOnlyRuntimes(t *testing.T) {
	dryrun.Set(false)
	fakeRemotesFlatpak(t, `flathub\nfedora\n`, `flathub\ntest-center\n`)

	updates, err := ListUpdates(context.Background(), true)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Remote != "test-center" {
		t.Fatalf("ListUpdates error = %v, want runtime remote failure", err)
	}
	if !reflect.DeepEqual(updates, healthyRemoteUpdates) {
		t.Fatalf("ListUpdates = %#v, want %#v", updates, healthyRemoteUpdates)
	}
}

// A broken remote an installed application still comes from hides that
// application's updates, so it stays an error naming that remote only,
// alongside the updates the healthy remotes reported.
func TestListUpdatesReportsABrokenRemoteInUse(t *testing.T) {
	dryrun.Set(false)
	fakeRemotesFlatpak(t, `flathub\ntest-center\nfedora\n`, `flathub\n`)

	updates, err := ListUpdates(context.Background(), true)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) {
		t.Fatalf("ListUpdates error = %v, want a *RemoteError", err)
	}
	if remoteErr.Remote != "test-center" || remoteErr.Installation != "user" {
		t.Fatalf("RemoteError = %+v, want test-center in the user installation", remoteErr)
	}
	if !remoteErr.Partial {
		t.Fatalf("RemoteError = %+v, want a partial failure because flathub and fedora answered", remoteErr)
	}
	for _, want := range []string{`"test-center"`, "user installation", "Could not resolve hostname"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	for _, healthy := range []string{"flathub", "fedora"} {
		if strings.Contains(err.Error(), `"`+healthy+`"`) {
			t.Errorf("error %q names healthy remote %q", err, healthy)
		}
	}
	if !reflect.DeepEqual(updates, healthyRemoteUpdates) {
		t.Fatalf("ListUpdates = %#v, want the healthy remotes' updates %#v", updates, healthyRemoteUpdates)
	}
}

// A failed in-use remote gets one bounded AppStream refresh and one retry
// before its failure is reported. The recovered remote's updates are kept.
func TestListUpdatesRefreshesAppstreamAndRecoversFailedInUseRemote(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := `#!/bin/sh
printf '%s\n' "$*" >> "$CHAIRLIFT_FLATPAK_LOG"
state="${0%/*}/refreshed"
case "$1" in
remotes) printf 'flathub\ntest-center\tno-gpg-verify\n' ;;
list)
	case "$*" in
	*--columns=origin*) printf 'test-center\n' ;;
	*) printf 'com.brave.Origin\tx86_64\tstable\t1.0\t090909090909\tcurrent\n' ;;
	esac ;;
update)
	case "$*" in
	*--appstream*--noninteractive*--system*test-center) : > "$state" ;;
	*) exit 1 ;;
	esac ;;
remote-ls)
	case "$6" in
	flathub) : ;;
	test-center) if [ -e "$state" ]; then printf 'Brave Origin\tcom.brave.Origin\t1.1\tbbbbbbbbbbbb\tx86_64\tstable\n'; else echo "error: missing refs" >&2; exit 1; fi ;;
	*) exit 1 ;;
	esac ;;
*) exit 1 ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)

	got, err := ListUpdates(context.Background(), false)
	if err != nil {
		t.Fatalf("ListUpdates error = %v, want the refreshed remote recovered", err)
	}
	wantUpdates := []UpdateInfo{{
		Name: "Brave Origin", ApplicationID: "com.brave.Origin", CurrentVersion: "1.0", NewVersion: "1.1",
		Commit: "bbbbbbbbbbbb", Arch: "x86_64", Branch: "stable", Installation: "system",
	}}
	if !reflect.DeepEqual(got, wantUpdates) {
		t.Fatalf("ListUpdates = %#v, want %#v", got, wantUpdates)
	}
	wantCalls := []string{
		"remotes --system --columns=name,options",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --system flathub",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --system test-center",
		"list --system --all --columns=origin",
		"update --appstream --noninteractive --system test-center",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --system test-center",
		"list --system --all --columns=application,arch,branch,version,active,options",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want %q", got, wantCalls)
	}
}

// A failed metadata refresh keeps the original remote failure and does not
// retry the update query or reach for a system repair.
func TestListUpdatesKeepsOriginalRemoteFailureWhenAppstreamRefreshFails(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := `#!/bin/sh
printf '%s\n' "$*" >> "$CHAIRLIFT_FLATPAK_LOG"
case "$1" in
remotes) printf 'test-center\tno-gpg-verify\n' ;;
remote-ls) echo "error: original remote failure" >&2; exit 1 ;;
list) printf 'test-center\n' ;;
update) echo "refresh failed" >&2; exit 1 ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)

	_, err := ListUpdates(context.Background(), false)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Remote != "test-center" {
		t.Fatalf("ListUpdates error = %v, want the original remote failure", err)
	}
	if !strings.Contains(err.Error(), "original remote failure") {
		t.Fatalf("ListUpdates error = %v, want the original failure preserved", err)
	}
	wantCalls := []string{
		"remotes --system --columns=name,options",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --system test-center",
		"list --system --all --columns=origin",
		"update --appstream --noninteractive --system test-center",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want %q", got, wantCalls)
	}
}

// When the origins cannot be read, no failed remote can be shown unused, so
// it is still reported and never triggers a metadata refresh mutation.
func TestListUpdatesReportsABrokenRemoteAndSkipsRefreshWhenOriginsAreUnreadable(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := `#!/bin/sh
printf '%s\n' "$*" >> "$CHAIRLIFT_FLATPAK_LOG"
case "$1" in
remotes) printf 'test-center\n' ;;
remote-ls) echo "error: remote failure" >&2; exit 1 ;;
list) echo "list failed" >&2; exit 1 ;;
update) echo "must not refresh" >&2; exit 1 ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)

	_, err := ListUpdates(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "list failed") {
		t.Fatalf("ListUpdates error = %v, want the origins failure", err)
	}
	for _, call := range loggedCalls(t, logPath) {
		if strings.HasPrefix(call, "update ") {
			t.Fatalf("ListUpdates ran %q with unreadable origins; refresh must not run", call)
		}
	}
}

// When every remote in an installation fails, nothing in that scope was
// checked; the failure is not partial even if an installed ref uses one of
// the failed remotes.
func TestListUpdatesMarksAFullyFailedScopeNotPartial(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	dir := t.TempDir()
	source := `#!/bin/sh
case "$1" in
remotes) printf 'test-center\n' ;;
remote-ls) echo "error: Could not resolve hostname" >&2; exit 1 ;;
list) printf 'test-center\n' ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)

	_, err := ListUpdates(context.Background(), false)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Remote != "test-center" {
		t.Fatalf("ListUpdates error = %v, want test-center reported", err)
	}
	if remoteErr.Partial {
		t.Fatalf("RemoteError = %+v, want a fully failed scope marked not partial", remoteErr)
	}
}

// In dry-run mode, a failed in-use remote must not run `flatpak update
// --appstream` or treat the dry-run preview as a successful refresh and retry.
func TestListUpdatesDoesNotRefreshOrRetryInDryRun(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := `#!/bin/sh
printf '%s\n' "$*" >> "$CHAIRLIFT_FLATPAK_LOG"
case "$1" in
remotes) printf 'flathub\ntest-center\tno-gpg-verify\n' ;;
list)
	case "$*" in
	*--columns=origin*) printf 'test-center\n' ;;
	*) exit 1 ;;
	esac ;;
remote-ls)
	case "$6" in
	flathub) : ;;
	test-center) echo "error: missing refs" >&2; exit 1 ;;
	*) exit 1 ;;
	esac ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)

	_, err := ListUpdates(context.Background(), false)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Remote != "test-center" || !remoteErr.Partial {
		t.Fatalf("ListUpdates error = %v, want partial RemoteError for test-center", err)
	}
	wantCalls := []string{
		"remotes --system --columns=name,options",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --system flathub",
		"remote-ls --updates --all --columns=name,application,version,commit,arch,branch --system test-center",
		"list --system --all --columns=origin",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want %q", got, wantCalls)
	}
}

// When the origins cannot be read, no failed remote can be shown unused, so
// it is still reported.
func TestListUpdatesReportsABrokenRemoteWhenOriginsAreUnreadable(t *testing.T) {
	dryrun.Set(false)
	dir := t.TempDir()
	source := "#!/bin/sh\ncase \"$1\" in\nremotes) printf 'test-center\\n' ;;\n*) echo \"$1 failed\" >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)

	_, err := ListUpdates(context.Background(), false)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Remote != "test-center" || remoteErr.Installation != "system" {
		t.Fatalf("ListUpdates error = %v, want test-center reported in the system installation", err)
	}
	if !strings.Contains(err.Error(), "list failed") {
		t.Fatalf("ListUpdates error = %v, want the origin listing failure too", err)
	}
}

func TestListUpdatesWithNoRemotesQueriesNothing(t *testing.T) {
	dryrun.Set(false)
	logPath := fakeFlatpakLog(t, "")

	updates, err := ListUpdates(context.Background(), true)
	if err != nil || len(updates) != 0 {
		t.Fatalf("ListUpdates = %v, %v; want no updates and no error", updates, err)
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, []string{"remotes --user --columns=name,options"}) {
		t.Fatalf("ListUpdates ran %q, want only the remote listing", got)
	}
}

func TestParseUpdateList(t *testing.T) {
	tests := []struct {
		name   string
		output string
		user   bool
		want   []UpdateInfo
	}{
		{
			name:   "tab separated rows",
			output: "Firefox\torg.mozilla.firefox\t120.0\nGIMP\torg.gimp.GIMP\t2.10.36\n",
			user:   false,
			want: []UpdateInfo{
				{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "120.0", Installation: "system"},
				{Name: "GIMP", ApplicationID: "org.gimp.GIMP", NewVersion: "2.10.36", Installation: "system"},
			},
		},
		{
			name:   "commit, arch, and branch columns",
			output: "Ghostty\tcom.mitchellh.ghostty\t1.3.1\taaaaaaaaaaaa\tx86_64\tmaster\n",
			user:   false,
			want: []UpdateInfo{
				{Name: "Ghostty", ApplicationID: "com.mitchellh.ghostty", NewVersion: "1.3.1", Commit: "aaaaaaaaaaaa", Arch: "x86_64", Branch: "master", Installation: "system"},
			},
		},
		{
			name:   "whitespace separated fallback",
			output: "Firefox   org.mozilla.firefox   120.0",
			user:   false,
			want: []UpdateInfo{
				{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "120.0", Installation: "system"},
			},
		},
		{
			name:   "short row is partially parsed",
			output: "Firefox org.mozilla.firefox",
			user:   false,
			want: []UpdateInfo{
				{Name: "Firefox", ApplicationID: "org.mozilla.firefox", Installation: "system"},
			},
		},
		{
			name:   "row with fewer than two fields is skipped",
			output: "Firefox\nGIMP\torg.gimp.GIMP\t2.10.36",
			user:   false,
			want: []UpdateInfo{
				{Name: "GIMP", ApplicationID: "org.gimp.GIMP", NewVersion: "2.10.36", Installation: "system"},
			},
		},
		{
			name:   "blank and whitespace-only lines are skipped",
			output: "\n   \nFirefox\torg.mozilla.firefox\t120.0\n\t\n",
			user:   false,
			want: []UpdateInfo{
				{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "120.0", Installation: "system"},
			},
		},
		{
			// A multi-word display name with no published version: the
			// empty trailing column must not push the row into the
			// whitespace fallback, which split the name across columns.
			name:   "multi-word name with an empty version column",
			output: "GNU Image Manipulation Program\torg.gimp.GIMP\t\n",
			user:   false,
			want: []UpdateInfo{
				{Name: "GNU Image Manipulation Program", ApplicationID: "org.gimp.GIMP", Installation: "system"},
			},
		},
		{
			name:   "empty leading name column keeps the columns aligned",
			output: "\torg.example.App\t1.0\n",
			user:   true,
			want: []UpdateInfo{
				{ApplicationID: "org.example.App", NewVersion: "1.0", Installation: "user"},
			},
		},
		{
			name:   "empty output yields no updates",
			output: "",
			user:   false,
			want:   nil,
		},
		{
			name:   "user installation label",
			output: "Firefox\torg.mozilla.firefox\t120.0",
			user:   true,
			want: []UpdateInfo{
				{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "120.0", Installation: "user"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseUpdateList(tt.output, tt.user)
			if err != nil {
				t.Fatalf("parseUpdateList() unexpected error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parseUpdateList() = %+v, want %+v", got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("parseUpdateList()[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// fakeFlatpakLog installs a flatpak stand-in that appends each invocation's
// argument line to a log and answers `remotes` with remotes.
func fakeFlatpakLog(t *testing.T, remotes string) string {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$CHAIRLIFT_FLATPAK_LOG\"\n" +
		"if [ \"$1\" = remotes ]; then printf '" + remotes + "'; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)
	return logPath
}

func loggedCalls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestCommandTimeout(t *testing.T) {
	if len(stateChangingCommands) != 4 {
		t.Fatalf("stateChangingCommands has %d entries, want 4: update this test when the map changes", len(stateChangingCommands))
	}

	for cmd := range stateChangingCommands {
		t.Run("state-changing/"+cmd, func(t *testing.T) {
			if got := commandTimeout([]string{cmd, "-y", "org.example.App"}); got != mutationTimeout {
				t.Errorf("commandTimeout(%q) = %v, want %v", cmd, got, mutationTimeout)
			}
		})
	}

	readCases := []struct {
		name string
		args []string
	}{
		{name: "read/list", args: []string{"list", "--user", "--app"}},
		{name: "read/remote-ls", args: []string{"remote-ls", "--updates", "--app"}},
		{name: "empty args", args: nil},
	}

	for _, tc := range readCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := commandTimeout(tc.args); got != readTimeout {
				t.Errorf("commandTimeout(%v) = %v, want %v", tc.args, got, readTimeout)
			}
		})
	}
}

func TestTimeoutConstants(t *testing.T) {
	if readTimeout != 30*time.Second {
		t.Errorf("readTimeout = %v, want 30s", readTimeout)
	}
	if mutationTimeout != 30*time.Minute {
		t.Errorf("mutationTimeout = %v, want 30m", mutationTimeout)
	}
}

// TestUpdateDryRunReturnsNilWithoutRunning proves the dry-run branch of Update:
// a state-changing command is skipped (not executed) under --dry-run, so the
// in-flight-Update All cancellation path never runs the command in a preview.
func TestUpdateDryRunReturnsNilWithoutRunning(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })

	if err := Update(context.Background(), "", true); err != nil {
		t.Fatalf("Update dry-run error = %v, want nil (command must not run)", err)
	}
}

// HasUserRefs answers for exactly what RemoveAllUser removes: user-scope
// applications and runtimes. An empty user installation — Dakota installs
// every application system-wide — must read as nothing to remove.
func TestHasUserRefsReadsUserApplicationsAndRuntimes(t *testing.T) {
	tests := []struct {
		name, apps, runtimes string
		want                 bool
	}{
		{name: "empty user installation"},
		{name: "an application", apps: "Firefox\torg.mozilla.firefox\t128.0", want: true},
		{name: "only a runtime", runtimes: "Freedesktop Platform\torg.freedesktop.Platform\t24.08", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\n" +
				"case \"$*\" in\n" +
				"  \"list --user --app \"*) printf '%s\\n' \"$FAKE_APPS\" ;;\n" +
				"  \"list --user --runtime \"*) printf '%s\\n' \"$FAKE_RUNTIMES\" ;;\n" +
				"  *) exit 2 ;;\n" +
				"esac\n"
			if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(script), 0o755); err != nil {
				t.Fatalf("write fake flatpak: %v", err)
			}
			t.Setenv("PATH", dir)
			t.Setenv("FAKE_APPS", tt.apps)
			t.Setenv("FAKE_RUNTIMES", tt.runtimes)

			got, err := HasUserRefs()
			if err != nil {
				t.Fatalf("HasUserRefs() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("HasUserRefs() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHasUserRefsReportsAFailedListing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte("#!/bin/sh\necho broken >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	if _, err := HasUserRefs(); err == nil {
		t.Error("HasUserRefs() error = nil for a failed listing, want an error")
	}
}
