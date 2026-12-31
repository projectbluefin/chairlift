package greeting

import "testing"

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
