package homebrew

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

func writeBundleFile(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write bundle %s: %v", path, err)
	}
	return path
}

func TestAvailableBundlesDiscoversEveryConfiguredDirectory(t *testing.T) {
	root := t.TempDir()
	firstDir := filepath.Join(root, "a")
	secondDir := filepath.Join(root, "b")
	if err := os.Mkdir(firstDir, 0o755); err != nil {
		t.Fatalf("create first bundle directory: %v", err)
	}
	if err := os.Mkdir(secondDir, 0o755); err != nil {
		t.Fatalf("create second bundle directory: %v", err)
	}
	firstCLI := writeBundleFile(t, firstDir, "cli.Brewfile", "# Command-line tools\nbrew \"bat\"\n")
	secondCLI := writeBundleFile(t, secondDir, "cli.Brewfile", "# Alternate CLI set\nbrew \"fd\"\n")
	fonts := writeBundleFile(t, secondDir, "fonts.Brewfile", "cask \"font-test\"\n")
	writeBundleFile(t, firstDir, "ignored.txt", "# not a Brewfile\n")
	if err := os.Mkdir(filepath.Join(firstDir, "directory.Brewfile"), 0o700); err != nil {
		t.Fatalf("create Brewfile-shaped directory: %v", err)
	}

	missingDir := filepath.Join(t.TempDir(), "not-installed")
	bundles, err := AvailableBundles([]string{
		firstDir,
		missingDir,
		secondDir,
		filepath.Join(firstDir, "."),
	})
	if err != nil {
		t.Fatalf("AvailableBundles() error = %v, want nil", err)
	}

	want := []Bundle{
		{Name: "cli", Description: "Command-line tools", Path: firstCLI, ItemCount: 1},
		{Name: "cli", Description: "Alternate CLI set", Path: secondCLI, ItemCount: 1},
		{Name: "fonts", Description: "Fonts", Path: fonts, ItemCount: 1},
	}
	if !reflect.DeepEqual(bundles, want) {
		t.Fatalf("AvailableBundles() = %#v, want %#v", bundles, want)
	}
	for _, bundle := range bundles {
		if !filepath.IsAbs(bundle.Path) {
			t.Errorf("bundle path %q is not absolute", bundle.Path)
		}
	}
}

func TestAvailableBundlesMissingPathsAreNotErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	bundles, err := AvailableBundles([]string{missing})
	if err != nil {
		t.Fatalf("AvailableBundles(%q) error = %v, want nil", missing, err)
	}
	if len(bundles) != 0 {
		t.Fatalf("AvailableBundles(%q) = %#v, want no bundles", missing, bundles)
	}
}

func TestAvailableBundlesReturnsPartialResultsWithPathErrors(t *testing.T) {
	validDir := t.TempDir()
	wantPath := writeBundleFile(t, validDir, "working.Brewfile", "# Working set\n")
	notDirectory := writeBundleFile(t, t.TempDir(), "not-a-directory", "contents\n")

	bundles, err := AvailableBundles([]string{notDirectory, "", validDir})
	if err == nil {
		t.Fatal("AvailableBundles() error = nil, want invalid-path diagnostics")
	}
	for _, want := range []string{notDirectory, "bundle directory path is empty"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AvailableBundles() error %q does not contain %q", err, want)
		}
	}

	want := []Bundle{{Name: "working", Description: "Working set", Path: wantPath}}
	if !reflect.DeepEqual(bundles, want) {
		t.Fatalf("AvailableBundles() partial result = %#v, want %#v", bundles, want)
	}
}

func TestAvailableBundlesRejectsUnreadableEntriesWithoutLosingOthers(t *testing.T) {
	dir := t.TempDir()
	goodPath := writeBundleFile(t, dir, "good.Brewfile", "# Good bundle\n")
	brokenPath := filepath.Join(dir, "broken.Brewfile")
	if err := os.Symlink(filepath.Join(dir, "missing-target"), brokenPath); err != nil {
		t.Fatalf("create broken Brewfile symlink: %v", err)
	}

	bundles, err := AvailableBundles([]string{dir})
	if err == nil || !strings.Contains(err.Error(), brokenPath) {
		t.Fatalf("AvailableBundles() error = %v, want broken entry path", err)
	}
	want := []Bundle{{Name: "good", Description: "Good bundle", Path: goodPath}}
	if !reflect.DeepEqual(bundles, want) {
		t.Fatalf("AvailableBundles() partial result = %#v, want %#v", bundles, want)
	}
}

func TestAvailableBundlesBoundsDescriptionRead(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(
		t,
		dir,
		"oversized.Brewfile",
		"#"+strings.Repeat("x", maxBundleDescriptionBytes)+"\nbrew \"bat\"\n",
	)

	bundles, err := AvailableBundles([]string{dir})
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("AvailableBundles() error = %v, want bounded-read error naming %q", err, path)
	}
	if len(bundles) != 0 {
		t.Fatalf("AvailableBundles() = %#v, want oversized description omitted", bundles)
	}
}

func TestBundleInstallHonorsDryRun(t *testing.T) {
	original := dryrun.Enabled()
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(original) })

	if err := BundleInstall("/definitely/not/a/real/Brewfile"); err != nil {
		t.Fatalf("BundleInstall() dry-run error = %v, want nil without invoking brew", err)
	}
}

func TestBundleContentsReadsRecognisedEntriesInSourceOrder(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(t, dir, "team.Brewfile", "# tools our team relies on every day\n"+
		"tap \"homebrew/cask\"\n"+
		`brew "jq"`+"\n"+
		`brew "ripgrep", link: true`+"\n"+
		`cask "visual-studio-code"`+"\n"+
		`cask "firefox"`+"\n"+
		`flatpak "org.gnome.TextEditor"`+"\n"+
		`mas "Xcode", id: 497799835`+"\n"+
		`vscode "golang.go"`+"\n"+
		// `brew "jq"` re-listed is the same (Kind, Name) and dedupes.
		`brew "jq"`+"\n"+
		// A malformed entry (no quotes) is skipped without failing the scan.
		"brew unquoted\n"+
		// A `tap` is a directive without an installable, by policy it does
		// not appear as an item.
		`tap "extra/extra"`+"\n")

	items, _, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}

	want := []BundleItem{
		{Name: "jq", Kind: BundleItemBrew},
		{Name: "ripgrep", Kind: BundleItemBrew},
		{Name: "visual-studio-code", Kind: BundleItemCask},
		{Name: "firefox", Kind: BundleItemCask},
		{Name: "org.gnome.TextEditor", Kind: BundleItemFlatpak},
		{Name: "Xcode", Kind: BundleItemMas},
		{Name: "golang.go", Kind: BundleItemVSCode},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("BundleContents() = %#v, want %#v", items, want)
	}
}

func TestBundleContentsAcceptsSingleQuotesAndSkipsComments(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(t, dir, "single.Brewfile", "# A collection\n"+
		"# with two lines of comment.\n"+
		`brew 'bat'`+"\n"+
		"\n"+
		`cask 'font-fira-code'`+"\n")

	items, safe, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}
	if !safe {
		t.Fatal("literal entries and comments must allow a whole-file install")
	}
	want := []BundleItem{
		{Name: "bat", Kind: BundleItemBrew},
		{Name: "font-fira-code", Kind: BundleItemCask},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("BundleContents() = %#v, want %#v", items, want)
	}
}

// A flatpak entry may pin one of the image's system remotes with a single
// literal `remote:` option; the parsed entry carries it and the file stays
// safe for a whole-file install.
func TestBundleContentsReadsTheRemoteOfAFlatpakEntry(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(t, dir, "remote.Brewfile", "# agentic tools\n"+
		`flatpak "ai.jan.Jan"`+"\n"+
		`flatpak "com.nousresearch.hermes-light", remote: "flatpark"`+"\n"+
		`flatpak "com.example.Commented", remote: "flatpark" # Hermes`+"\n"+
		`cask 'zed'`+"\n"+
		`flatpak 'org.example.SingleQuoted', remote: 'flathub'`+"\n")

	items, safe, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}
	if !safe {
		t.Fatal("an image-shipped remote option must allow a whole-file install")
	}
	want := []BundleItem{
		{Name: "ai.jan.Jan", Kind: BundleItemFlatpak},
		{Name: "com.nousresearch.hermes-light", Kind: BundleItemFlatpak, Remote: "flatpark"},
		{Name: "com.example.Commented", Kind: BundleItemFlatpak, Remote: "flatpark"},
		{Name: "zed", Kind: BundleItemCask},
		{Name: "org.example.SingleQuoted", Kind: BundleItemFlatpak, Remote: "flathub"},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("BundleContents() = %#v, want %#v", items, want)
	}
}

// Options outside the closed subset forbid the whole-file install path but
// never lose their readable entries, and they contribute no remote.
func TestBundleContentsRejectsFlatpakOptionsOutsideTheClosedSubset(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(t, dir, "unsafe.Brewfile", `flatpak "com.example.URL", remote: "https://example.com/repo/"`+"\n"+
		`flatpak "com.example.Unknown", remote: "notshipped"`+"\n"+
		`flatpak "com.example.Extra", remote: "flatpark", url: "https://example.com/"`+"\n"+
		`flatpak_remote "mine", "https://example.com/repo/"`+"\n")

	items, safe, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}
	if safe {
		t.Fatal("a URL, unknown or extra option must forbid a whole-file install")
	}
	want := []BundleItem{
		{Name: "com.example.URL", Kind: BundleItemFlatpak},
		{Name: "com.example.Unknown", Kind: BundleItemFlatpak},
		{Name: "com.example.Extra", Kind: BundleItemFlatpak},
	}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("BundleContents() = %#v, want %#v", items, want)
	}
}

func TestBundleContentsEmptyBrewfileIsNoError(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(t, dir, "empty.Brewfile", "# only a comment block\n")

	items, _, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}
	if len(items) != 0 {
		t.Fatalf("BundleContents() = %#v, want no items", items)
	}
}

func TestBundleContentsCapsRunawayFiles(t *testing.T) {
	dir := t.TempDir()
	var builder strings.Builder
	builder.WriteString("# larger than the cap\n")
	for i := range AvailableItems + 5 {
		fmt.Fprintf(&builder, "brew \"tool-%d\"\n", i)
	}
	path := writeBundleFile(t, dir, "many.Brewfile", builder.String())

	items, safe, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}
	if len(items) != AvailableItems {
		t.Fatalf("BundleContents() length = %d, want %d", len(items), AvailableItems)
	}
	if safe {
		t.Fatal("a truncated Brewfile must never allow whole-file installation")
	}
}

// TestCountBundleItemsAgreesWithContents pins the invariant the Apps page
// relies on: the ItemCount a Bundle carries matches what BundleContents
// would return after dedup + malformed-line skipping. A file with a
// duplicate brew, a cask, and an unquoted (skipped) line should count as
// 2, not 3.
func TestCountBundleItemsAgreesWithContents(t *testing.T) {
	dir := t.TempDir()
	path := writeBundleFile(t, dir, "mixed.Brewfile", strings.Join([]string{
		`brew "jq"`,
		`brew "jq"`, // dedupes to one entry
		`cask "font-fira-code"`,
		`brew unquoted`, // parseBundleItemLine rejects, must be skipped
		`# trailing comment`,
		``,
	}, "\n"))

	items, _, err := BundleContents(path)
	if err != nil {
		t.Fatalf("BundleContents() error = %v, want nil", err)
	}
	got, err := countBundleItems(path)
	if err != nil {
		t.Fatalf("countBundleItems() error = %v, want nil", err)
	}
	if got != len(items) {
		t.Fatalf("countBundleItems() = %d, BundleContents length = %d", got, len(items))
	}
	if got != 2 {
		t.Fatalf("countBundleItems() = %d, want 2 (jq deduped, font-fira-code kept, unquoted skipped)", got)
	}
}

func TestBundleContentsMissingFileReturnsError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.Brewfile")
	if _, _, err := BundleContents(missing); err == nil {
		t.Fatal("BundleContents() error = nil, want open failure")
	}
}

func TestBundleDescriptionScanningAndHumanizedFallback(t *testing.T) {
	dir := t.TempDir()

	cases := []struct {
		name     string
		fileName string
		content  string
		wantDesc string
	}{
		{
			name:     "single-line comment",
			fileName: "single.Brewfile",
			content:  "# Single line description\nbrew \"bat\"\n",
			wantDesc: "Single line description",
		},
		{
			name:     "multi-line comment block",
			fileName: "multi.Brewfile",
			content:  "# First line of description.\n# Second line of description.\nbrew \"bat\"\n",
			wantDesc: "First line of description. Second line of description.",
		},
		{
			name:     "comment block with empty hash line",
			fileName: "empty_hash.Brewfile",
			content:  "# Leading part.\n#\n# Trailing part.\nbrew \"bat\"\n",
			wantDesc: "Leading part. Trailing part.",
		},
		{
			name:     "leading blank lines before comment block",
			fileName: "blanks.Brewfile",
			content:  "\n\n# After blank lines\nbrew \"bat\"\n",
			wantDesc: "After blank lines",
		},
		{
			name:     "no comment - k8s-tools fallback",
			fileName: "k8s-tools.Brewfile",
			content:  "brew \"kubectl\"\n",
			wantDesc: "K8s Tools",
		},
		{
			name:     "no comment - ai-tools fallback",
			fileName: "ai-tools.Brewfile",
			content:  "brew \"ollama\"\n",
			wantDesc: "AI Tools",
		},
		{
			name:     "no comment - system-dx-flatpaks fallback",
			fileName: "system-dx-flatpaks.Brewfile",
			content:  "cask \"podman-desktop\"\n",
			wantDesc: "System DX Flatpaks",
		},
		{
			name:     "no comment - cli fallback",
			fileName: "cli.Brewfile",
			content:  "brew \"ripgrep\"\n",
			wantDesc: "CLI",
		},
		{
			name:     "no comment - ide fallback",
			fileName: "ide.Brewfile",
			content:  "cask \"visual-studio-code\"\n",
			wantDesc: "IDE",
		},
		{
			name:     "no comment - artwork fallback",
			fileName: "artwork.Brewfile",
			content:  "cask \"bluefin-wallpapers\"\n",
			wantDesc: "Artwork",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeBundleFile(t, dir, tc.fileName, tc.content)
			bundles, err := AvailableBundles([]string{dir})
			if err != nil {
				t.Fatalf("AvailableBundles() error = %v, want nil", err)
			}
			found := false
			for _, b := range bundles {
				if b.Path == path {
					found = true
					if b.Description != tc.wantDesc {
						t.Errorf("Bundle description = %q, want %q", b.Description, tc.wantDesc)
					}
				}
			}
			if !found {
				t.Fatalf("bundle %q not found in AvailableBundles result", path)
			}
		})
	}
}

type mockExitErr struct {
	code int
	msg  string
}

func (e *mockExitErr) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "exit status"
}

func (e *mockExitErr) ExitCode() int {
	return e.code
}

func TestBundleCheckTwoPassStatusDiscrimination(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		runner     func(...string) (string, error)
		wantStatus BundleStatus
		wantErr    bool
		wantCalls  [][]string
	}{
		{
			name: "Pass 1 exit 0 -> Installed",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				return "The Brewfile's dependencies are satisfied.", nil
			},
			wantStatus: BundleInstalled,
			wantErr:    false,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 1 exit 1, Pass 2 exit 0 -> Update Available",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				if len(args) >= 3 && args[2] == "--no-upgrade" {
					return "The Brewfile's dependencies are satisfied.", nil
				}
				return "", &mockExitErr{code: 1, msg: "Satisfying dependencies would require upgrades"}
			},
			wantStatus: BundleUpdateAvailable,
			wantErr:    false,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
				{"bundle", "check", "--no-upgrade", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 1 exit 1, Pass 2 exit 1 -> Not Installed",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				return "", &mockExitErr{code: 1, msg: "brew bundle can't satisfy your Brewfile's dependencies."}
			},
			wantStatus: BundleNotInstalled,
			wantErr:    false,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
				{"bundle", "check", "--no-upgrade", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 1 timeout -> Indeterminate",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				return "", &Error{Message: "Command 'brew bundle check' timed out", Err: context.DeadlineExceeded}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 1 malformed manifest -> Indeterminate",
			path: "/usr/share/bundles/malformed.Brewfile",
			runner: func(args ...string) (string, error) {
				return "", &mockExitErr{code: 1, msg: "syntax error, unexpected end-of-input"}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/malformed.Brewfile"},
			},
		},
		{
			name: "Pass 1 ambiguous cask token -> Indeterminate",
			path: "/usr/share/bundles/gaming.Brewfile",
			runner: func(args ...string) (string, error) {
				return "", &mockExitErr{code: 1, msg: "Error: Cask chairlift exists in multiple taps:\n" +
					"       * projectbluefin/tap/chairlift\n       * ublue-os/tap/chairlift"}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/gaming.Brewfile"},
			},
		},
		{
			name: "Pass 1 exit code 2 (usage/exec error) -> Indeterminate",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				return "", &mockExitErr{code: 2, msg: "invalid option: --unknown"}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 2 timeout -> Indeterminate",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				if len(args) >= 3 && args[2] == "--no-upgrade" {
					return "", &Error{Message: "Command 'brew bundle check' timed out", Err: context.DeadlineExceeded}
				}
				return "", &mockExitErr{code: 1, msg: "brew bundle check exit 1"}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
				{"bundle", "check", "--no-upgrade", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 2 malformed manifest -> Indeterminate",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				if len(args) >= 3 && args[2] == "--no-upgrade" {
					return "", &mockExitErr{code: 1, msg: "undefined method 'invalid_directive'"}
				}
				return "", &mockExitErr{code: 1, msg: "brew bundle check exit 1"}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
				{"bundle", "check", "--no-upgrade", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
		{
			name: "Pass 2 exit code 2 -> Indeterminate",
			path: "/usr/share/bundles/cli.Brewfile",
			runner: func(args ...string) (string, error) {
				if len(args) >= 3 && args[2] == "--no-upgrade" {
					return "", &mockExitErr{code: 2, msg: "fatal error"}
				}
				return "", &mockExitErr{code: 1, msg: "brew bundle check exit 1"}
			},
			wantStatus: BundleIndeterminate,
			wantErr:    true,
			wantCalls: [][]string{
				{"bundle", "check", "--file=/usr/share/bundles/cli.Brewfile"},
				{"bundle", "check", "--no-upgrade", "--file=/usr/share/bundles/cli.Brewfile"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var recordedCalls [][]string
			recordRunner := func(args ...string) (string, error) {
				recordedCalls = append(recordedCalls, append([]string(nil), args...))
				return tc.runner(args...)
			}

			status, err := bundleCheckWith(recordRunner, tc.path)
			if (err != nil) != tc.wantErr {
				t.Fatalf("bundleCheckWith() error = %v, wantErr %v", err, tc.wantErr)
			}
			if status != tc.wantStatus {
				t.Errorf("bundleCheckWith() status = %v, want %v", status, tc.wantStatus)
			}
			if !reflect.DeepEqual(recordedCalls, tc.wantCalls) {
				t.Errorf("recorded calls = %#v, want %#v", recordedCalls, tc.wantCalls)
			}
		})
	}
}
