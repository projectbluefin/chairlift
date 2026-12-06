package dockerbrew

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestArchMapsSupportedGOARCH(t *testing.T) {
	for goarch, want := range map[string]string{"amd64": "x86_64_linux", "arm64": "arm64_linux"} {
		if got, err := archFor(goarch); err != nil || got != want {
			t.Errorf("archFor(%s) = %q, %v", goarch, got, err)
		}
	}
	for _, goarch := range []string{"386", "riscv64", "ppc64le"} {
		if _, err := archFor(goarch); err == nil {
			t.Errorf("archFor(%s) succeeded", goarch)
		}
	}
}

func TestFormulaSetsAreDisjoint(t *testing.T) {
	for _, cli := range CLIFormulae() {
		if slices.Contains(Formulae(), cli) {
			t.Errorf("%s is in both the daemon and the CLI set", cli)
		}
	}
	// Every daemon formula has an extraction rule.
	for _, name := range Formulae() {
		_, bin := bottleFiles[name]
		_, lib := bottleLibs[name]
		if bin == lib {
			t.Errorf("%s: binary rule %v, library rule %v; want exactly one", name, bin, lib)
		}
	}
	if len(bottleFiles)+len(bottleLibs) != len(Formulae()) {
		t.Error("extraction rules name a formula outside the set")
	}
}

func TestSetIDIdentifiesTheLayoutAndBottleDigests(t *testing.T) {
	a := Manifest{Arch: "x86_64_linux", Layout: LayoutVersion, Bottles: []Bottle{{Name: "runc", SHA256: fakeSHA("runc", "1")}, {Name: "tini", SHA256: fakeSHA("tini", "1")}}}
	reordered := Manifest{Arch: a.Arch, Layout: a.Layout, Bottles: []Bottle{a.Bottles[1], a.Bottles[0]}}
	changed := Manifest{Arch: a.Arch, Layout: a.Layout, Bottles: []Bottle{a.Bottles[0], {Name: "tini", SHA256: fakeSHA("tini", "2")}}}
	oldLayout := Manifest{Arch: a.Arch, Layout: a.Layout - 1, Bottles: a.Bottles}

	if !setIDPattern.MatchString(a.SetID()) {
		t.Fatalf("SetID %q is not a set directory name", a.SetID())
	}
	if a.SetID() != reordered.SetID() {
		t.Error("SetID depends on bottle order")
	}
	if a.SetID() == changed.SetID() {
		t.Error("SetID ignores a changed digest")
	}
	if a.SetID() == oldLayout.SetID() {
		t.Error("SetID ignores a changed layout")
	}
}

// The real runc 1.6.0 bottle carries a 186-byte DT_RPATH slot. The installed
// set's absolute lib path is written into it, so it must fit.
func TestProductionRuncLibPathFitsTheBottleSlot(t *testing.T) {
	set := Manifest{Arch: "x86_64_linux", Layout: LayoutVersion}.SetID()
	lib := filepath.Join(Root, set, "lib")
	if len(lib) > 186 {
		t.Fatalf("%s is %d bytes, longer than runc's 186-byte RPATH slot", lib, len(lib))
	}
}

func TestOutdatedComparesDigestsPerFormula(t *testing.T) {
	installed := Manifest{Arch: "x86_64_linux", Layout: LayoutVersion, Bottles: []Bottle{{Name: "runc", SHA256: "a"}, {Name: "tini", SHA256: "b"}}}
	for name, tc := range map[string]struct {
		latest    []Bottle
		supported int
		want      bool
	}{
		"same":         {[]Bottle{{Name: "runc", SHA256: "a"}, {Name: "tini", SHA256: "b"}}, LayoutVersion, false},
		"new digest":   {[]Bottle{{Name: "runc", SHA256: "a"}, {Name: "tini", SHA256: "c"}}, LayoutVersion, true},
		"new formula":  {[]Bottle{{Name: "runc", SHA256: "a"}, {Name: "tini", SHA256: "b"}, {Name: "libseccomp", SHA256: "d"}}, LayoutVersion, true},
		"no knowledge": {nil, LayoutVersion, false},
		// An unknown helper layout suppresses only the layout repair; a
		// bottle delta remains a safe, installable update.
		"unknown layout, new digest":   {[]Bottle{{Name: "runc", SHA256: "a"}, {Name: "tini", SHA256: "c"}}, 0, true},
		"unknown layout, same bottles": {[]Bottle{{Name: "runc", SHA256: "a"}, {Name: "tini", SHA256: "b"}}, 0, false},
	} {
		if got := Outdated(installed, tc.latest, tc.supported); got != tc.want {
			t.Errorf("%s: Outdated = %v, want %v", name, got, tc.want)
		}
	}
	// An older layout is reported when the index answers and the helper can
	// write the current layout, so the repair is offered with the same
	// version instead of hiding behind "no update". An empty answer still
	// carries no version to show.
	old := installed
	old.Layout = LayoutVersion - 1
	if Outdated(old, nil, LayoutVersion) {
		t.Error("Outdated offered an update from an empty index answer")
	}
	if !Outdated(old, installed.Bottles, LayoutVersion) {
		t.Error("Outdated hid an older runtime layout")
	}
	// A helper older than this GUI cannot perform the repair.
	if Outdated(old, installed.Bottles, LayoutVersion-1) {
		t.Error("Outdated offered a layout repair the installed helper cannot write")
	}
	// A helper that writes an older layout than the installed set would
	// downgrade it.
	newer := installed
	newer.Layout = LayoutVersion + 1
	if Outdated(newer, installed.Bottles, LayoutVersion) {
		t.Error("Outdated offered an update that would downgrade the runtime layout")
	}
}
