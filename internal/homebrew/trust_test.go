package homebrew

import (
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

const tapInfoJSON = `[
  {"name": "homebrew/core", "installed": true, "trusted": true},
  {"name": "multica-ai/tap", "installed": true, "trusted": false},
  {"name": "ublue-os/tap", "installed": true, "trusted": false},
  {"name": "charmbracelet/tap", "installed": true, "trusted": true}
]`

func TestParseUntrustedTapNames(t *testing.T) {
	names, err := parseUntrustedTapNames([]byte(tapInfoJSON))
	if err != nil {
		t.Fatalf("parseUntrustedTapNames: %v", err)
	}
	sort.Strings(names)
	want := []string{"multica-ai/tap", "ublue-os/tap"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
}

func TestParseUntrustedTapNamesMalformed(t *testing.T) {
	if _, err := parseUntrustedTapNames([]byte("nope")); err == nil {
		t.Error("want error on malformed JSON")
	}
}

// TestParseUntrustedTapNamesMissingField covers Homebrew versions older than
// 6, whose `tap-info --installed --json` output has no "trusted" key at all
// (rather than an explicit trusted: true/false). A missing key must not be
// treated as untrusted, since brew trust doesn't even exist on those
// versions and every tap would otherwise be misreported as untrusted.
func TestParseUntrustedTapNamesMissingField(t *testing.T) {
	const legacyJSON = `[{"name":"legacy/tap","installed":true}]`
	names, err := parseUntrustedTapNames([]byte(legacyJSON))
	if err != nil {
		t.Fatalf("parseUntrustedTapNames: %v", err)
	}
	if len(names) != 0 {
		t.Errorf("got %v, want empty result for tap-info without a trusted field", names)
	}
}

// writeFile creates a file with parent dirs.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFormulaeGroupedByTap(t *testing.T) {
	cellar := t.TempDir()
	writeFile(t, filepath.Join(cellar, "multica", "0.3.19", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "multica-ai/tap"}}`)
	writeFile(t, filepath.Join(cellar, "jq", "1.7", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "homebrew/core"}}`)
	// keg with no receipt is skipped silently
	if err := os.MkdirAll(filepath.Join(cellar, "broken", "1.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	byTap := installedFormulaeByTap(cellar)
	if got := byTap["multica-ai/tap"]; !reflect.DeepEqual(got, []string{"multica-ai/tap/multica"}) {
		t.Errorf("multica-ai/tap = %v", got)
	}
	if got := byTap["homebrew/core"]; !reflect.DeepEqual(got, []string{"homebrew/core/jq"}) {
		t.Errorf("homebrew/core = %v", got)
	}
}

func TestCasksGroupedByTap(t *testing.T) {
	caskroom := t.TempDir()
	// A cask installed from an untrusted tap: its receipt records the source
	// tap, which is the authoritative origin current Homebrew writes to
	// <token>/.metadata/INSTALL_RECEIPT.json.
	writeFile(t, filepath.Join(caskroom, "somecask", ".metadata", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "ublue-os/tap"}}`)
	// API-installed cask: the receipt still records homebrew/cask, which the
	// trust check treats as trusted further up.
	writeFile(t, filepath.Join(caskroom, "codex", ".metadata", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "homebrew/cask"}}`)
	// A cask from another untrusted tap.
	writeFile(t, filepath.Join(caskroom, "multitap", ".metadata", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "fresh-org/tap"}}`)
	// Cask with no receipt is skipped silently (not attributed to any tap).
	if err := os.MkdirAll(filepath.Join(caskroom, "broke"), 0o755); err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{
		"ublue-os/tap":  {"ublue-os/tap/somecask"},
		"homebrew/cask": {"homebrew/cask/codex"},
		"fresh-org/tap": {"fresh-org/tap/multitap"},
	}
	if got := installedCasksByTap(caskroom); !reflect.DeepEqual(got, want) {
		t.Errorf("installedCasksByTap() = %v, want %v", got, want)
	}
}

func TestUntrustedTapMessageDetection(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"Error: Refusing to load formula opencode from untrusted tap anomalyco/tap.", true},
		// brew install and brew upgrade print this advisory while a
		// third-party tap has nothing trusted in it. It is not a refusal.
		{"Warning: The following taps are not trusted:\n  multica-ai/tap", false},
		{"Error: The following taps are not trusted:\n  multica-ai/tap", true},
		{"Error: No such formula", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isUntrustedTapMessage(c.in); got != c.want {
			t.Errorf("isUntrustedTapMessage(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestUntrustedTapFromErrorLine(t *testing.T) {
	cases := []struct {
		in      string
		wantTap string
		wantOk  bool
	}{
		{"Error: Refusing to load formula opencode from untrusted tap anomalyco/tap.", "anomalyco/tap", true},
		{"Error: Refusing to load cask foo from untrusted tap bar/baz.", "bar/baz", true},
		// Repository names may contain dots; only brew's sentence-ending
		// period is stripped, so the suggested `brew trust` target stays whole.
		{"Error: Refusing to load formula opencode from untrusted tap foo/bar.baz.", "foo/bar.baz", true},
		// Installer output replayed on stdout is attacker-influenced: the
		// capture charset stops shell metacharacters from reaching the
		// suggested `brew trust <tap>` command.
		{"Error: Refusing to load formula x from untrusted tap foo/bar;rm -rf ~", "foo/bar", true},
		{"Error: Refusing to load formula x from untrusted tap $(id)/evil", "", false},
		{"Warning: The following taps are not trusted:\n  multica-ai/tap", "", false},
		{"Error: No such formula", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		gotTap, gotOk := untrustedTapFromErrorLine(c.in)
		if gotTap != c.wantTap || gotOk != c.wantOk {
			t.Errorf("untrustedTapFromErrorLine(%q) = (%q, %v), want (%q, %v)", c.in, gotTap, gotOk, c.wantTap, c.wantOk)
		}
	}
}

func TestTrustPackagesDryRun(t *testing.T) {
	dryrun.Set(true)
	defer dryrun.Set(false)
	err := TrustPackages(UntrustedTap{
		Name:     "multica-ai/tap",
		Formulae: []string{"multica-ai/tap/multica"},
	})
	if err != nil {
		t.Fatalf("dry-run TrustPackages: %v", err)
	}
}

// TestUntrustedTapWithoutDropsOnlyThatPackage pins the per-package trust
// bookkeeping: trusting one formula leaves its siblings, a cask of the same
// name, and the original tap value untouched.
func TestUntrustedTapWithoutDropsOnlyThatPackage(t *testing.T) {
	tap := UntrustedTap{
		Name:     "vendor/tap",
		Formulae: []string{"vendor/tap/a", "vendor/tap/b"},
		Casks:    []string{"vendor/tap/a"},
	}

	got := tap.Without(Formula, "vendor/tap/a")
	if !reflect.DeepEqual(got.Formulae, []string{"vendor/tap/b"}) {
		t.Errorf("Formulae = %v, want [vendor/tap/b]", got.Formulae)
	}
	if !reflect.DeepEqual(got.Casks, []string{"vendor/tap/a"}) {
		t.Errorf("Casks = %v, want the same-named cask kept", got.Casks)
	}
	if got.Count() != 2 {
		t.Errorf("Count() = %d, want 2", got.Count())
	}
	if !reflect.DeepEqual(tap.Formulae, []string{"vendor/tap/a", "vendor/tap/b"}) || tap.Count() != 3 {
		t.Errorf("receiver changed: %+v", tap)
	}

	got = got.Without(Cask, "vendor/tap/a").Without(Formula, "vendor/tap/b")
	if got.Count() != 0 {
		t.Errorf("Count() after trusting everything = %d, want 0", got.Count())
	}
	if got.Name != "vendor/tap" {
		t.Errorf("Name = %q, want vendor/tap", got.Name)
	}
}
