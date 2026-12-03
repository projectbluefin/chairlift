package firstrun

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBluefinCLISetupDefaultsOffAndAppliesNothing(t *testing.T) {
	choice := NewBluefinCLISelection()
	choice.Observe(false)
	if choice.Selected || !choice.Applied {
		t.Fatalf("fresh setup must default Bluefin CLI off and applied: %+v", choice)
	}
	fail := func() error { t.Fatal("default-off setup unexpectedly invoked apply"); return nil }
	if err := choice.Apply(fail, fail); err != nil {
		t.Fatal(err)
	}
}

func TestBluefinCLISetupPreservesOptInAndAppliesOnce(t *testing.T) {
	choice := NewBluefinCLISelection()
	choice.Observe(false)
	choice.Choose(true)
	choice.Observe(false) // a late readiness probe must not overwrite user intent
	if !choice.Selected || choice.Applied {
		t.Fatalf("late probe discarded opt-in: %+v", choice)
	}
	path := filepath.Join(t.TempDir(), "enabled")
	enable := func() error { return os.WriteFile(path, []byte("on"), 0600) }
	disable := func() error { t.Fatal("opted-in setup disabled Bluefin CLI"); return nil }
	if err := choice.Apply(enable, disable); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "on" {
		t.Fatalf("opt-in was not applied: %q, %v", content, err)
	}
	if err := choice.Apply(func() error { t.Fatal("navigation reapplied completed choice"); return nil }, disable); err != nil {
		t.Fatal(err)
	}
}

func TestBluefinCLISetupToggleBackOffIsNoOp(t *testing.T) {
	choice := NewBluefinCLISelection()
	choice.Observe(false)
	choice.Choose(true)
	if choice.Applied {
		t.Fatal("pending opt-in should not be marked applied")
	}
	choice.Choose(false)
	if choice.Selected || !choice.Applied {
		t.Fatalf("toggling back off should be a no-op: %+v", choice)
	}
	fail := func() error { t.Fatal("toggle back off unexpectedly invoked apply"); return nil }
	if err := choice.Apply(fail, fail); err != nil {
		t.Fatal(err)
	}
}

func TestBluefinCLISetupFailureCanRetry(t *testing.T) {
	choice := NewBluefinCLISelection()
	choice.Observe(false)
	choice.Choose(true)
	failure := errors.New("package install failed")
	if err := choice.Apply(func() error { return failure }, nil); !errors.Is(err, failure) {
		t.Fatalf("apply failure = %v", err)
	}
	if choice.Applied {
		t.Fatal("failed apply must remain retryable")
	}
	path := filepath.Join(t.TempDir(), "enabled")
	if err := choice.Apply(func() error { return os.WriteFile(path, []byte("on"), 0600) }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("failed choice was not retryable:", err)
	}
}

func TestBluefinCLISetupRespectsAlreadyEnabledAndAllowsOptOut(t *testing.T) {
	choice := NewBluefinCLISelection()
	choice.Observe(true)
	if !choice.Selected || !choice.Applied {
		t.Fatalf("already-enabled setup should stay selected and applied: %+v", choice)
	}
	fail := func() error { t.Fatal("already-enabled setup unexpectedly invoked apply"); return nil }
	if err := choice.Apply(fail, fail); err != nil {
		t.Fatal(err)
	}

	choice.Choose(false)
	if choice.Selected || choice.Applied {
		t.Fatalf("explicit opt-out should be pending: %+v", choice)
	}
	path := filepath.Join(t.TempDir(), "disabled")
	disable := func() error { return os.WriteFile(path, []byte("off"), 0600) }
	if err := choice.Apply(fail, disable); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "off" {
		t.Fatalf("opt-out was not applied: %q, %v", content, err)
	}
	if err := choice.Apply(fail, fail); err != nil {
		t.Fatal(err)
	}
}

func TestBluefinCLISetupTracksLateStateUntilUserChooses(t *testing.T) {
	choice := NewBluefinCLISelection()
	choice.Observe(true)
	// An operation from a dismissed wizard can finish after this one starts.
	choice.Observe(false)
	if choice.Selected || !choice.Applied {
		t.Fatalf("late disable was not reflected in the new session: %+v", choice)
	}
	choice.Choose(true)
	choice.Observe(false)
	if !choice.Selected || choice.Applied {
		t.Fatalf("late status overrode an explicit selection: %+v", choice)
	}
}
