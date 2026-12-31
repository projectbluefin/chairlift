package greeting

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetRoundTrip(t *testing.T) {
	home := t.TempDir()
	check := func(want bool) {
		t.Helper()
		got, err := Enabled(home)
		if err != nil || got != want {
			t.Fatalf("Enabled() = %v, %v; want %v", got, err, want)
		}
	}
	check(true)
	// Turning on what is already on is not an error.
	for _, on := range []bool{true, false, false, true} {
		if err := Set(home, on); err != nil {
			t.Fatalf("Set(%v): %v", on, err)
		}
		check(on)
	}
}

// Login hooks move the legacy marker to uwelcome's own; the switch must still
// read the greeting as off and be able to turn it back on.
func TestLegacyMarkerMovedByLogin(t *testing.T) {
	home := t.TempDir()
	if err := Set(home, false); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, ".config", "no-show-user-motd")
	moved := filepath.Join(home, ".config", "uwelcome", "disabled")
	if err := os.Rename(moved, legacy); err != nil {
		t.Fatal(err)
	}
	if on, err := Enabled(home); err != nil || on {
		t.Fatalf("legacy marker: Enabled() = %v, %v; want false", on, err)
	}
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(legacy, moved); err != nil {
		t.Fatal(err)
	}
	if on, err := Enabled(home); err != nil || on {
		t.Fatalf("moved marker: Enabled() = %v, %v; want false", on, err)
	}
	if err := Set(home, true); err != nil {
		t.Fatal(err)
	}
	if on, err := Enabled(home); err != nil || !on {
		t.Fatalf("after Set(true): Enabled() = %v, %v; want true", on, err)
	}
}
