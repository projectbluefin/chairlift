package imageinfo

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The TunaOS case from the feature request: a downstream image that is not
// one of the three Bluefin-family ones becomes switchable by shipping a
// channels.yml, with no code change.
const tunaOSTable = `
images:
  ghcr.io/tuna-os/tromso:
    stable_tags: [latest, stable]
    testing_tags: [testing]
    to_testing:
      latest: testing
      stable: testing
    to_stable:
      testing: stable
`

func applyTable(t *testing.T, document string) {
	t.Helper()

	table, err := ParseTable(strings.NewReader(document))
	if err != nil {
		t.Fatalf("ParseTable() error = %v, want nil", err)
	}
	previous := activeTable
	activeTable = table
	t.Cleanup(func() { activeTable = previous })
}

func TestOverrideAddsADownstreamImage(t *testing.T) {
	applyTable(t, tunaOSTable)

	info := Info{Name: "tromso", Tag: "latest", Ref: "ostree-image-signed:docker://ghcr.io/tuna-os/tromso"}
	if got := info.Channel(); got != ChannelStable {
		t.Errorf("Channel() = %q, want %q", got, ChannelStable)
	}

	target, ok := info.SwitchTarget(ChannelTesting)
	if !ok {
		t.Fatal("SwitchTarget(testing) ok = false, want true for an overridden image")
	}
	if target != "ghcr.io/tuna-os/tromso:testing" {
		t.Errorf("SwitchTarget(testing) = %q, want %q", target, "ghcr.io/tuna-os/tromso:testing")
	}

	back := Info{Name: "tromso", Tag: "testing", Ref: "docker://ghcr.io/tuna-os/tromso"}
	if target, ok := back.SwitchTarget(ChannelStable); !ok || target != "ghcr.io/tuna-os/tromso:stable" {
		t.Errorf("SwitchTarget(stable) = (%q, %v), want (%q, true)", target, ok, "ghcr.io/tuna-os/tromso:stable")
	}
}

// An override must add to the built-ins rather than replace the whole table,
// or shipping a TunaOS channels.yml would silently break Dakota.
func TestOverrideKeepsBuiltinImages(t *testing.T) {
	applyTable(t, tunaOSTable)

	dakota := Info{Name: "dakota", Tag: "stable", Ref: "docker://ghcr.io/projectbluefin/dakota"}
	if target, ok := dakota.SwitchTarget(ChannelTesting); !ok || target != "ghcr.io/projectbluefin/dakota:testing" {
		t.Errorf("Dakota SwitchTarget = (%q, %v), want the built-in mapping intact", target, ok)
	}

	images := KnownImages()
	for _, want := range []string{
		"ghcr.io/projectbluefin/bluefin-lts",
		"ghcr.io/projectbluefin/dakota",
		"ghcr.io/projectbluefin/dakota-gaming",
		"ghcr.io/projectbluefin/dakota-nvidia",
		"ghcr.io/projectbluefin/dakota-nvidia-gaming",
		"ghcr.io/tuna-os/tromso",
		"ghcr.io/ublue-os/bluefin",
	} {
		if !slices.Contains(images, want) {
			t.Errorf("KnownImages() = %v, want it to include %q", images, want)
		}
	}
}

// Replacing a built-in entry outright is how a downstream removes a mapping
// it does not publish, not just adds one.
func TestOverrideCanReplaceABuiltinEntry(t *testing.T) {
	applyTable(t, `
images:
  ghcr.io/projectbluefin/dakota:
    stable_tags: [legacy]
    testing_tags: [preview]
    to_testing:
      legacy: preview
    to_stable:
      preview: legacy
`)

	info := Info{Name: "dakota", Tag: "legacy", Ref: "docker://ghcr.io/projectbluefin/dakota"}
	target, ok := info.SwitchTarget(ChannelTesting)
	if !ok || target != "ghcr.io/projectbluefin/dakota:preview" {
		t.Fatalf("SwitchTarget = (%q, %v), want the override's tag", target, ok)
	}

	// "stable" was in the built-in entry and is not in the override, so it
	// must no longer be recognized.
	stale := Info{Name: "dakota", Tag: "stable", Ref: "docker://ghcr.io/projectbluefin/dakota"}
	if got := stale.Channel(); got != ChannelUnknown {
		t.Errorf("Channel() for a tag the override dropped = %q, want %q", got, ChannelUnknown)
	}
}

// A registry port in an image key is a colon before the first slash, not a
// tag, so a private registry reference must be accepted by the channel table.
func TestOverrideAcceptsARegistryPort(t *testing.T) {
	applyTable(t, `
images:
  registry.example:5000/team/infra:
    stable_tags: [latest, stable]
    testing_tags: [testing]
    to_testing:
      latest: testing
      stable: testing
    to_stable:
      testing: stable
`)

	info := Info{Name: "infra", Tag: "latest", Ref: "ostree-image-signed:docker://registry.example:5000/team/infra"}
	if got := info.Channel(); got != ChannelStable {
		t.Errorf("Channel() = %q, want %q", got, ChannelStable)
	}

	target, ok := info.SwitchTarget(ChannelTesting)
	if !ok {
		t.Fatal("SwitchTarget(testing) ok = false, want true for a registry-port override")
	}
	if target != "registry.example:5000/team/infra:testing" {
		t.Errorf("SwitchTarget(testing) = %q, want %q", target, "registry.example:5000/team/infra:testing")
	}
}

// Every rejection below would otherwise produce a `bootc switch` at a
// reference that does not exist, or a one-way switch a host cannot undo.
func TestParseTableRejectsUnusableOverrides(t *testing.T) {
	tests := []struct {
		name     string
		document string
		wantHas  string
	}{
		{
			name:     "unknown key",
			document: "images:\n  ghcr.io/x/y:\n    stabel_tags: [latest]\n",
			wantHas:  "parsing channel table",
		},
		{
			name:     "not a registry path",
			document: "images:\n  tromso:\n    stable_tags: [latest]\n    testing_tags: [testing]\n",
			wantHas:  "full registry path",
		},
		{
			name:     "key carries a tag",
			document: "images:\n  ghcr.io/x/y:latest:\n    stable_tags: [latest]\n    testing_tags: [testing]\n",
			wantHas:  "without a tag",
		},
		{
			name:     "tag after a registry port",
			document: "images:\n  registry.example:5000/x/y:latest:\n    stable_tags: [latest]\n    testing_tags: [testing]\n",
			wantHas:  "without a tag",
		},
		{
			name:     "no testing tags",
			document: "images:\n  ghcr.io/x/y:\n    stable_tags: [latest]\n",
			wantHas:  "needs both stable_tags and testing_tags",
		},
		{
			name:     "to_testing source is not a stable tag",
			document: "images:\n  ghcr.io/x/y:\n    stable_tags: [latest]\n    testing_tags: [testing]\n    to_testing:\n      nightly: testing\n    to_stable:\n      testing: latest\n",
			wantHas:  "not in stable_tags",
		},
		{
			name:     "to_testing target is not a testing tag",
			document: "images:\n  ghcr.io/x/y:\n    stable_tags: [latest]\n    testing_tags: [testing]\n    to_testing:\n      latest: nightly\n    to_stable:\n      testing: latest\n",
			wantHas:  "not in testing_tags",
		},
		{
			name:     "one-way switch with no way back",
			document: "images:\n  ghcr.io/x/y:\n    stable_tags: [latest]\n    testing_tags: [testing]\n    to_testing:\n      latest: testing\n",
			wantHas:  "no to_stable mapping",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseTable(strings.NewReader(test.document))
			if err == nil {
				t.Fatal("ParseTable() error = nil, want a rejection")
			}
			if !strings.Contains(err.Error(), test.wantHas) {
				t.Errorf("ParseTable() error = %q, want it to mention %q", err, test.wantHas)
			}
		})
	}
}

func TestParseTableAcceptsAnEmptyDocument(t *testing.T) {
	for _, document := range []string{"", "images:\n", "images: {}\n"} {
		table, err := ParseTable(strings.NewReader(document))
		if err != nil {
			t.Fatalf("ParseTable(%q) error = %v, want nil", document, err)
		}
		if !reflect.DeepEqual(table, builtinTable()) {
			t.Errorf("ParseTable(%q) changed the table, want the built-ins unchanged", document)
		}
	}
}

// A file with more than one YAML document (content after `---`) is rejected
// wholesale: the parser decodes only the first document, so a second mapping
// or malformed document would otherwise be silently dropped — exactly the
// situation that could hide a different privileged image-resolution table.
func TestParseTableRejectsAdditionalYAMLDocuments(t *testing.T) {
	tests := []struct {
		name     string
		document string
		wantHas  string
	}{
		{
			name:     "additional mapping document",
			document: tunaOSTable + "---\nimages:\n  ghcr.io/other/os:\n    stable_tags: [latest]\n    testing_tags: [testing]\n    to_testing:\n      latest: testing\n    to_stable:\n      testing: latest\n",
			wantHas:  "exactly one YAML document",
		},
		{
			name:     "additional empty document",
			document: tunaOSTable + "---\n",
			wantHas:  "exactly one YAML document",
		},
		{
			name:     "malformed trailing document",
			document: tunaOSTable + "---\n: : : not yaml\n",
			wantHas:  "parsing channel table",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseTable(strings.NewReader(test.document))
			if err == nil {
				t.Fatal("ParseTable() error = nil, want a rejection for additional YAML documents")
			}
			if !strings.Contains(err.Error(), test.wantHas) {
				t.Errorf("ParseTable() error = %q, want it to mention %q", err, test.wantHas)
			}
		})
	}
}

func TestLoadTableAppliesTheFirstExistingCandidate(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "etc-channels.yml")
	second := filepath.Join(dir, "usr-channels.yml")

	if err := os.WriteFile(second, []byte(tunaOSTable), 0o644); err != nil {
		t.Fatalf("writing maintainer table: %v", err)
	}

	t.Cleanup(ResetTable)

	// Only the second candidate exists — it must be applied.
	applied, err := LoadTable([]string{first, second})
	if err != nil {
		t.Fatalf("LoadTable() error = %v, want nil", err)
	}
	if applied != second {
		t.Fatalf("LoadTable() applied %q, want %q", applied, second)
	}
	if !slices.Contains(KnownImages(), "ghcr.io/tuna-os/tromso") {
		t.Error("LoadTable() did not apply the maintainer table")
	}

	// Now the administrator file exists and must win.
	adminTable := strings.ReplaceAll(tunaOSTable, "tromso", "razorfin")
	if err := os.WriteFile(first, []byte(adminTable), 0o644); err != nil {
		t.Fatalf("writing administrator table: %v", err)
	}
	applied, err = LoadTable([]string{first, second})
	if err != nil {
		t.Fatalf("LoadTable() error = %v, want nil", err)
	}
	if applied != first {
		t.Fatalf("LoadTable() applied %q, want the administrator file %q", applied, first)
	}
	images := KnownImages()
	if !slices.Contains(images, "ghcr.io/tuna-os/razorfin") {
		t.Error("administrator table was not applied")
	}
	if slices.Contains(images, "ghcr.io/tuna-os/tromso") {
		t.Error("the maintainer table was also applied; only the first existing candidate may win")
	}
}

func TestLoadTableWithNoCandidatesKeepsBuiltins(t *testing.T) {
	t.Cleanup(ResetTable)

	applied, err := LoadTable([]string{filepath.Join(t.TempDir(), "absent.yml")})
	if err != nil {
		t.Fatalf("LoadTable() error = %v, want nil for an absent override", err)
	}
	if applied != "" {
		t.Errorf("LoadTable() applied %q, want \"\"", applied)
	}
	if !reflect.DeepEqual(activeTable, builtinTable()) {
		t.Error("LoadTable() changed the active table when no candidate existed")
	}
}

// A broken override must not degrade into a partially applied table: the
// previously active one stays in force and the caller reports the error.
func TestLoadTableLeavesTheActiveTableOnError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "channels.yml")
	if err := os.WriteFile(path, []byte("images:\n  ghcr.io/x/y:\n    stable_tags: [latest]\n"), 0o644); err != nil {
		t.Fatalf("writing broken table: %v", err)
	}

	t.Cleanup(ResetTable)
	before := builtinTable()

	if _, err := LoadTable([]string{path}); err == nil {
		t.Fatal("LoadTable() error = nil, want a rejection for an invalid override")
	}
	if !reflect.DeepEqual(activeTable, before) {
		t.Error("LoadTable() mutated the active table despite failing")
	}
}

// The views fail closed when the authoritative table is broken, so
// SystemTableError must distinguish a rejected override from a clean load.
func TestSystemTableErrorTracksTheLastLoad(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.yml")
	if err := os.WriteFile(broken, []byte("images:\n  ghcr.io/x/y:\n    stable_tags: [latest]\n"), 0o644); err != nil {
		t.Fatalf("writing broken table: %v", err)
	}
	clean := filepath.Join(dir, "clean.yml")
	if err := os.WriteFile(clean, []byte(tunaOSTable), 0o644); err != nil {
		t.Fatalf("writing clean table: %v", err)
	}

	t.Cleanup(ResetTable)

	if _, err := LoadTable([]string{broken}); err == nil {
		t.Fatal("LoadTable() error = nil, want a rejection for the broken table")
	}
	if SystemTableError() == "" {
		t.Error("SystemTableError() = \"\", want a message after a broken load")
	}

	// A subsequent clean load clears the error.
	if _, err := LoadTable([]string{clean}); err != nil {
		t.Fatalf("LoadTable() error = %v, want nil for the clean table", err)
	}
	if SystemTableError() != "" {
		t.Errorf("SystemTableError() = %q, want \"\" after a clean load", SystemTableError())
	}

	// Reset restores the zero state too.
	_, _ = LoadTable([]string{broken})
	ResetTable()
	if SystemTableError() != "" {
		t.Errorf("SystemTableError() = %q, want \"\" after ResetTable", SystemTableError())
	}
}

// The GUI and the privileged helper must resolve the same table, so both
// read the same fixed, root-owned locations. A user-writable candidate here
// would let a local user redirect a PolicyKit-authenticated bootc switch.
func TestSystemTablePathsAreRootOwnedLocations(t *testing.T) {
	want := []string{
		"/etc/chairlift/channels.yml",
		"/usr/share/chairlift/channels.yml",
	}
	if !reflect.DeepEqual(SystemTablePaths, want) {
		t.Fatalf("SystemTablePaths = %v, want %v", SystemTablePaths, want)
	}
	for _, path := range SystemTablePaths {
		if !strings.HasPrefix(path, "/") {
			t.Errorf("channel table path %q is relative; it must not resolve against the working directory", path)
		}
	}
}

func TestResetTableRestoresTheBuiltins(t *testing.T) {
	applyTable(t, tunaOSTable)
	ResetTable()
	if slices.Contains(KnownImages(), "ghcr.io/tuna-os/tromso") {
		t.Error("ResetTable() left the override in place")
	}
	if !slices.Contains(KnownImages(), "ghcr.io/projectbluefin/dakota") {
		t.Error("ResetTable() dropped the built-in images")
	}
}

func TestDriverOverrideAddsAnImage(t *testing.T) {
	t.Cleanup(ResetTable)

	dir := t.TempDir()
	path := filepath.Join(dir, "channels.yml")
	if err := os.WriteFile(path, []byte(`
drivers:
  ghcr.io/tuna-os/tromso:
    standard: [latest, stable]
    nvidia: [latest]
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadTable([]string{path}); err != nil {
		t.Fatalf("LoadTable: %v", err)
	}

	drivers := AvailableDrivers("ghcr.io/tuna-os/tromso", "latest")
	if len(drivers) != 2 || drivers[0] != DriverStandard || drivers[1] != DriverNVIDIA {
		t.Fatalf("AvailableDrivers = %v, want [standard nvidia]", drivers)
	}

	// stable lists only the standard flavour, so there is no choice to offer.
	if got := AvailableDrivers("ghcr.io/tuna-os/tromso", "stable"); got != nil {
		t.Errorf("AvailableDrivers on stable = %v, want nil", got)
	}

	target, ok := DriverTarget("ghcr.io/tuna-os/tromso", "latest", DriverNVIDIA)
	if !ok || target != "ghcr.io/tuna-os/tromso-nvidia:latest" {
		t.Errorf("DriverTarget = %q, %v", target, ok)
	}

	// The built-in entries survive an override that does not mention them.
	if got := AvailableDrivers("ghcr.io/ublue-os/bluefin", "latest"); len(got) != 3 {
		t.Errorf("built-in bluefin drivers = %v after override", got)
	}
}

func TestDriverOverrideAcceptsARegistryPort(t *testing.T) {
	t.Cleanup(ResetTable)

	dir := t.TempDir()
	path := filepath.Join(dir, "channels.yml")
	if err := os.WriteFile(path, []byte(`
drivers:
  registry.example:5000/team/infra:
    standard: [latest]
    nvidia: [latest]
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadTable([]string{path}); err != nil {
		t.Fatalf("LoadTable: %v", err)
	}

	drivers := AvailableDrivers("registry.example:5000/team/infra", "latest")
	if len(drivers) != 2 || drivers[0] != DriverStandard || drivers[1] != DriverNVIDIA {
		t.Fatalf("AvailableDrivers = %v, want [standard nvidia]", drivers)
	}

	target, ok := DriverTarget("registry.example:5000/team/infra", "latest", DriverNVIDIA)
	if !ok || target != "registry.example:5000/team/infra-nvidia:latest" {
		t.Errorf("DriverTarget = %q, %v", target, ok)
	}
}

func TestDriverOverrideRejectsBadEntries(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "key carries a tag",
			yaml: "drivers:\n  ghcr.io/tuna-os/tromso:latest:\n    standard: [latest]\n",
			want: "without a tag",
		},
		{
			name: "tag after a registry port",
			yaml: "drivers:\n  registry.example:5000/x/y:latest:\n    standard: [latest]\n",
			want: "without a tag",
		},
		{
			name: "key is not a registry path",
			yaml: "drivers:\n  tromso:\n    standard: [latest]\n",
			want: "full registry path",
		},
		{
			name: "key is a driver variant",
			yaml: "drivers:\n  ghcr.io/tuna-os/tromso-nvidia:\n    standard: [latest]\n",
			want: "not the nvidia variant",
		},
		{
			name: "unknown driver",
			yaml: "drivers:\n  ghcr.io/tuna-os/tromso:\n    standard: [latest]\n    intel: [latest]\n",
			want: `unknown driver "intel"`,
		},
		{
			name: "no standard flavour",
			yaml: "drivers:\n  ghcr.io/tuna-os/tromso:\n    nvidia: [latest]\n",
			want: "could not switch back",
		},
		{
			name: "empty stream list",
			yaml: "drivers:\n  ghcr.io/tuna-os/tromso:\n    standard: [latest]\n    nvidia: []\n",
			want: "empty stream list",
		},
		{
			name: "driver stream absent from standard",
			yaml: "drivers:\n  ghcr.io/tuna-os/tromso:\n    standard: [latest]\n    nvidia: [testing]\n",
			want: "could not switch back",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(ResetTable)

			path := filepath.Join(t.TempDir(), "channels.yml")
			if err := os.WriteFile(path, []byte(tt.yaml), 0o644); err != nil {
				t.Fatal(err)
			}

			_, err := LoadTable([]string{path})
			if err == nil {
				t.Fatal("LoadTable accepted an invalid driver table")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to mention %q", err, tt.want)
			}

			// A rejected file must leave the built-in table in place rather
			// than half-applied.
			if len(AvailableDrivers("ghcr.io/ublue-os/bluefin", "latest")) != 3 {
				t.Error("a rejected override disturbed the built-in driver table")
			}
		})
	}
}

func TestKnownStreamUsesThePerImageTable(t *testing.T) {
	for _, tc := range []struct {
		ref, stream string
		want        bool
	}{
		{"ghcr.io/ublue-os/bluefin", "stable", true},
		{"ghcr.io/ublue-os/bluefin", "lts-testing", true},
		{"ghcr.io/ublue-os/bluefin", "testing", false},
		{"ghcr.io/projectbluefin/bluefin-lts", "testing", true},
		{"ghcr.io/projectbluefin/bluefin-lts", "lts-testing", false},
		{"ghcr.io/ublue-os/bluefin", "stable-20240229", false},
		{"ghcr.io/evil/image", "stable", false},
	} {
		if got := KnownStream(tc.ref, tc.stream); got != tc.want {
			t.Errorf("KnownStream(%q,%q) = %t", tc.ref, tc.stream, got)
		}
	}
	applyTable(t, tunaOSTable)
	if !KnownStream("ghcr.io/tuna-os/tromso", "latest") || KnownStream("ghcr.io/tuna-os/tromso", "lts") {
		t.Fatal("administrator table not respected")
	}
}
