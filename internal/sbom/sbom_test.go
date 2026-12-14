package sbom

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadFixture(t *testing.T, name string) Packages {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	packages, err := Parse(data)
	if err != nil {
		t.Fatalf("parsing %s: %v", name, err)
	}
	return packages
}

func TestParseAcceptsSyftUnderTheSPDXArtifactType(t *testing.T) {
	packages := loadFixture(t, "booted-syft.json")

	if got := packages["kernel"]; got != "6.17.4-200.fc44" {
		t.Errorf("kernel = %q", got)
	}
	if len(packages) != 6 {
		t.Errorf("parsed %d packages, want 6", len(packages))
	}
}

func TestParseAcceptsRealSPDX(t *testing.T) {
	packages := loadFixture(t, "booted-spdx.json")

	if got := packages["mesa"]; got != "25.2.3-1.fc44" {
		t.Errorf("mesa = %q", got)
	}
}

func TestParseSkipsBuildStreamNonPackageSPDXEntries(t *testing.T) {
	doc := `{
		"spdxVersion": "SPDX-2.3",
		"packages": [
			{"SPDXID": "SPDXRef-1", "name": "bash", "versionInfo": "5.3", "sourceInfo": "git_repo"},
			{"SPDXID": "SPDXRef-2", "name": "chairlift", "versionInfo": "26.12.5", "sourceInfo": "tar"},
			{"SPDXID": "SPDXRef-3", "name": "mesa", "versionInfo": "25.2.3-1.fc44"},
			{"SPDXID": "SPDXRef-4", "name": "modules.txt", "versionInfo": "a9d7d82f9a2fc28ebe35c3022733a4b4732f7dbc01e5b55b9836c25560ba9c3e/86", "sourceInfo": "local"},
			{"SPDXID": "SPDXRef-5", "name": "bash", "versionInfo": "e7a38fe0c52924d0b99c3d1bbde5e01e517e810ad4b20832b47ea81733d32719", "sourceInfo": "patch"},
			{"SPDXID": "SPDXRef-6", "name": "alsa-lib", "versionInfo": "fd5516bc7a7948549f2314e08237dce8c5536a5f28a81cf2710f2e98f8914d73", "sourceInfo": "patch_queue"},
			{"SPDXID": "SPDXRef-7", "name": "v0.0.0", "versionInfo": "f094ecfc4554a9ca70f0ade41747123f3161a15fb1a6112305b99731befc8648", "sourceInfo": "go_mod_vendor"},
			{"SPDXID": "SPDXRef-8", "name": "chairlift"},
			{"SPDXID": "SPDXRef-9", "name": "wrapper-only"}
		]
	}`

	packages, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if len(packages) != 3 {
		t.Fatalf("parsed %d packages, want 3: %v", len(packages), packages)
	}
	if packages["bash"] != "5.3" {
		t.Errorf("bash = %q, want 5.3", packages["bash"])
	}
	if packages["chairlift"] != "26.12.5" {
		t.Errorf("chairlift = %q, want 26.12.5", packages["chairlift"])
	}
	if packages["mesa"] != "25.2.3-1.fc44" {
		t.Errorf("mesa = %q, want 25.2.3-1.fc44", packages["mesa"])
	}
	for _, excluded := range []string{"modules.txt", "alsa-lib", "v0.0.0", "wrapper-only"} {
		if _, ok := packages[excluded]; ok {
			t.Errorf("unexpected non-package entry %q in parsed map", excluded)
		}
	}
}

// A document in neither shape must fail loudly. Every field in both schemas
// is optional, so the natural implementation returns an empty map and the
// UI renders a blank changelog with no error anywhere to notice.
func TestParseRejectsADocumentWithNoPackages(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"unrelated json object", `{"hello": "world"}`},
		{"empty syft artifacts", `{"artifacts": []}`},
		{"empty spdx packages", `{"packages": []}`},
		{"not json at all", `<html>404</html>`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse([]byte(tt.data)); err == nil {
				t.Fatal("Parse accepted a document carrying no packages")
			}
		})
	}
}

func TestDiffCategorizesEveryKindOfChange(t *testing.T) {
	from := loadFixture(t, "booted-syft.json")
	to := loadFixture(t, "target-syft.json")

	result := Diff(from, to)

	assertChanges(t, "upgraded", result.Upgraded, map[string][2]string{
		"kernel": {"6.17.4-200.fc44", "6.17.9-200.fc44"},
		"mesa":   {"25.2.3-1.fc44", "25.10.0-1.fc44"},
	})
	assertChanges(t, "downgraded", result.Downgraded, map[string][2]string{
		"bootc": {"1.7.0-1.fc44", "1.6.2-1.fc44"},
	})
	// Two commit hashes have no order, so the pair must not be reported as
	// either an upgrade or a downgrade.
	assertChanges(t, "changed", result.Changed, map[string][2]string{
		"vendored-lib": {"3f8a2b1c9d4e5f6071829304a5b6c7d8e9f0a1b2", "c7d8e9f0a1b23f8a2b1c9d4e5f6071829304a5b6"},
	})
	assertChanges(t, "added", result.Added, map[string][2]string{
		"new-tool": {"", "1.0.0-1.fc44"},
	})
	assertChanges(t, "removed", result.Removed, map[string][2]string{
		"removed-tool": {"0.4.1-1.fc44", ""},
	})

	// podman is identical in both and must appear nowhere.
	if result.Total() != 6 {
		t.Errorf("Total() = %d, want 6", result.Total())
	}
}

func TestDiffOfIdenticalImagesIsEmpty(t *testing.T) {
	packages := loadFixture(t, "booted-syft.json")

	result := Diff(packages, packages)
	if !result.Empty() {
		t.Errorf("diffing an image against itself produced %d changes", result.Total())
	}
}

func assertChanges(t *testing.T, label string, got []Change, want map[string][2]string) {
	t.Helper()

	if len(got) != len(want) {
		t.Errorf("%s = %v, want %d entries", label, got, len(want))
		return
	}
	for _, change := range got {
		versions, ok := want[change.Name]
		if !ok {
			t.Errorf("%s contains an unexpected package %q", label, change.Name)
			continue
		}
		if change.From != versions[0] || change.To != versions[1] {
			t.Errorf("%s %s = %q -> %q, want %q -> %q",
				label, change.Name, change.From, change.To, versions[0], versions[1])
		}
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Name > got[i].Name {
			t.Errorf("%s is not sorted by name: %v", label, got)
			break
		}
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"6.17.4-200.fc44", "6.17.9-200.fc44", -1},
		// The case a lexical comparison gets wrong.
		{"25.2.3-1.fc44", "25.10.0-1.fc44", -1},
		{"1.7.0-1.fc44", "1.6.2-1.fc44", 1},
		{"1.0", "1.0", 0},
		{"1.0.1", "1.0", 1},
		// A release suffix is a version segment, not noise.
		{"1.0-1.fc44", "1.0-2.fc44", -1},
		// A numeric segment outranks an alphabetic one at the same position.
		{"1.0.1", "1.0.rc", 1},
		// rpm does not read "rc" as a pre-release — that is what the tilde
		// is for, and Fedora versions rely on both behaviors.
		{"1.0rc1", "1.0", 1},
		{"1.0~rc1", "1.0", -1},
		{"1.0~rc1", "1.0~rc2", -1},
		{"2:1.4", "2:1.5", -1},
		// RPM epoch comparison: epoch 1 is newer than implicit epoch 0.
		{"1:1.0", "2.0", 1},
		{"1:1.0", "1:2.0", -1},
		{"2:1.0", "10:1.0", -1},
		{"10:1.0", "2:1.0", 1},
		{"0:1.0", "1.0", 0},
		{"01:1.0", "1:1.0", 0},
		{"1:1.0-1", "1.0-2", 1},
		// RPM caret comparison: caret snapshot is post-release (newer than base, older than next release).
		{"2.0^20250611", "2.0.1", -1},
		{"2.0^20250611", "2.0", 1},
		{"2.0^20250611", "2.0^20250612", -1},
		{"2.0~rc1", "2.0^20250611", -1},
		{"1.0-1^20250611.fc44", "1.0-1.1.fc44", -1},
		// Unsupported EVRs or invalid formats classify as unknown order (0).
		{"foo:1.0", "1.0", 0},
		{"1:2:3", "1.0", 0},
		{"1:", "1.0", 0},
		{"1.0-", "1.0", 0},
		{"-1.0", "1.0", 0},
		{"1.0 1", "1.0", 0},
		{"", "1.0", 0},
		{"...", "1.0", 0},
		// Two hashes have no order.
		{"3f8a2b1c9d4e5f6071829304a5b6c7d8e9f0a1b2", "c7d8e9f0a1b23f8a2b1c9d4e5f6071829304a5b6", 0},
		// A hash against a version has no order either.
		{"3f8a2b1c9d4e5f6071829304a5b6c7d8e9f0a1b2", "1.2.3", 0},
		// BuildStream CAS digests (<hex>/<byte-size>) have no order.
		{"59e473ec076d1eeb6ff1f3e170aef92a677ac5ffdd4807c29bcffa13b1ec15ed/86", "a9d7d82f9a2fc28ebe35c3022733a4b4732f7dbc01e5b55b9836c25560ba9c3e/86", 0},
		{"59e473ec076d1eeb6ff1f3e170aef92a677ac5ffdd4807c29bcffa13b1ec15ed/86", "1.2.3", 0},
		// Algorithm-prefixed digests (e.g. sha256:<hex>) have no order.
		{"sha256:a0af46ae477b366f1a39274b14e7fd724bf7f2ebc1f2c64eb4413f26d3509a73", "sha256:e04b3981b4f3e208cee14973ce81bde95b608e191fab5b09a3fc33db2e99dd28", 0},
		{"sha256:a0af46ae477b366f1a39274b14e7fd724bf7f2ebc1f2c64eb4413f26d3509a73", "1.2.3", 0},
	}

	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
		// The comparison must be antisymmetric, or a diff would classify a
		// pair differently depending on which image it called "from".
		if got := CompareVersions(tt.b, tt.a); got != -tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d (antisymmetry)", tt.b, tt.a, got, -tt.want)
		}
	}
}

func TestPinnedReference(t *testing.T) {
	tests := []struct {
		image, digest, want string
	}{
		{"ghcr.io/ublue-os/bluefin:stable", "sha256:abc", "ghcr.io/ublue-os/bluefin@sha256:abc"},
		{"ghcr.io/ublue-os/bluefin", "sha256:abc", "ghcr.io/ublue-os/bluefin@sha256:abc"},
		{"ghcr.io/ublue-os/bluefin@sha256:old", "sha256:abc", "ghcr.io/ublue-os/bluefin@sha256:abc"},
		// A port in the registry host is not a tag.
		{"registry.example.internal:5000/team/image:v1", "sha256:abc", "registry.example.internal:5000/team/image@sha256:abc"},
		{"ghcr.io/ublue-os/bluefin:stable", "", "ghcr.io/ublue-os/bluefin:stable"},
		{"", "sha256:abc", ""},
	}

	for _, tt := range tests {
		if got := PinnedReference(tt.image, tt.digest); got != tt.want {
			t.Errorf("PinnedReference(%q, %q) = %q, want %q", tt.image, tt.digest, got, tt.want)
		}
	}
}

func TestCompareDiffsTwoFetchedImages(t *testing.T) {
	fetch := func(_ context.Context, ref string) ([]byte, error) {
		switch ref {
		case "from":
			return os.ReadFile(filepath.Join("testdata", "booted-syft.json"))
		case "to":
			return os.ReadFile(filepath.Join("testdata", "target-syft.json"))
		}
		return nil, fmt.Errorf("unexpected reference %q", ref)
	}

	result, err := Compare(context.Background(), fetch, "from", "to")
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if result.Total() != 6 {
		t.Errorf("Total() = %d, want 6", result.Total())
	}
}

func TestCompareNamesWhichSideFailed(t *testing.T) {
	fetch := func(_ context.Context, ref string) ([]byte, error) {
		if ref == "from" {
			return os.ReadFile(filepath.Join("testdata", "booted-syft.json"))
		}
		return nil, fmt.Errorf("no such artifact")
	}

	_, err := Compare(context.Background(), fetch, "from", "to")
	if err == nil {
		t.Fatal("Compare succeeded with an unreadable staged SBOM")
	}
	if !strings.Contains(err.Error(), "staged") {
		t.Errorf("error does not say which side failed: %v", err)
	}
}

func TestCompareRejectsAMissingReference(t *testing.T) {
	fetch := func(context.Context, string) ([]byte, error) {
		t.Error("Compare fetched despite a missing reference")
		return nil, nil
	}
	if _, err := Compare(context.Background(), fetch, "", "to"); err == nil {
		t.Fatal("Compare accepted an empty running reference")
	}
}

func TestDiffEVROrderingAndCaretSemantics(t *testing.T) {
	from := Packages{
		"snapshot-tool": "2.0^20250611",
		"epoch-tool":    "1:1.0",
		"bad-evr-tool":  "foo:1.0",
	}
	to := Packages{
		"snapshot-tool": "2.0.1",
		"epoch-tool":    "2.0",
		"bad-evr-tool":  "2.0",
	}

	result := Diff(from, to)

	assertChanges(t, "upgraded", result.Upgraded, map[string][2]string{
		"snapshot-tool": {"2.0^20250611", "2.0.1"},
	})
	assertChanges(t, "downgraded", result.Downgraded, map[string][2]string{
		"epoch-tool": {"1:1.0", "2.0"},
	})
	assertChanges(t, "changed", result.Changed, map[string][2]string{
		"bad-evr-tool": {"foo:1.0", "2.0"},
	})
}
