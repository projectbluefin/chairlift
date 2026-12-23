package pageview

import (
	"strings"
	"testing"
)

// noCommandText fails when user-facing reset text carries a command, a flag,
// or a path — none of which a person who never opens a terminal can read.
func noCommandText(t *testing.T, name, text string) {
	t.Helper()
	for _, banned := range []string{"--", "bootc", "/", "pkexec", "image", "system logs"} {
		if strings.Contains(text, banned) {
			t.Errorf("%s = %q, must not contain %q", name, text, banned)
		}
	}
}

func TestFactoryResetUnavailableRow(t *testing.T) {
	row := FactoryResetUnavailableRow()
	if row.Title != "Factory Reset" {
		t.Errorf("FactoryResetUnavailableRow().Title = %q, want %q", row.Title, "Factory Reset")
	}
	for _, want := range []string{"Not available yet", "upstream support", "composefs"} {
		if !strings.Contains(row.Subtitle, want) {
			t.Errorf("FactoryResetUnavailableRow().Subtitle = %q, want it to contain %q", row.Subtitle, want)
		}
	}
	noCommandText(t, "FactoryResetUnavailableRow().Subtitle", row.Subtitle)
}
