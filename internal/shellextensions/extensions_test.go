package shellextensions

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

func stubRunner(t *testing.T, run func(context.Context, ...string) (string, error)) {
	t.Helper()
	old := runCommand
	runCommand = run
	dryrun.Set(false)
	t.Cleanup(func() { runCommand = old; dryrun.Set(false) })
}

func TestCatalogDefaults(t *testing.T) {
	got := Catalog()
	if len(got) != 2 || got[0].UUID != "tailscale-gnome-qs@tailscale-qs.github.io" || !got[0].DefaultEnabled || got[1].UUID != "syncthing-toggle@projectbluefin.io" || got[1].DefaultEnabled {
		t.Fatalf("unexpected integrations: %+v", got)
	}
}

// Every catalog entry can be enabled, so a description calling the feature
// unusable contradicts the switch beside it (W3-14).
func TestCatalogNeverCallsASwitchableExtensionUnready(t *testing.T) {
	for _, extension := range Catalog() {
		if strings.Contains(strings.ToLower(extension.Description), "not ready") {
			t.Errorf("%s is switchable but described as not ready: %q", extension.Title, extension.Description)
		}
	}
}

func TestLoadPreservesGNOMEChoices(t *testing.T) {
	// Deliberately reverse the suggested defaults. The page must show the
	// user's choice, and an unrelated extension must not enter the result.
	var calls [][]string
	stubRunner(t, func(_ context.Context, args ...string) (string, error) {
		calls = append(calls, args)
		if len(args) == 1 {
			return "tailscale-gnome-qs@tailscale-qs.github.io\nsyncthing-toggle@projectbluefin.io\nother@example.org\n", nil
		}
		return "syncthing-toggle@projectbluefin.io\nother@example.org\n", nil
	})
	states, err := Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 || states[TailscaleUUID] != (State{Installed: true}) || states[NetBirdUUID] != (State{}) || states[SyncthingUUID] != (State{Installed: true, Enabled: true}) {
		t.Fatalf("states = %+v", states)
	}
	if !reflect.DeepEqual(calls, [][]string{{"list"}, {"list", "--enabled"}}) {
		t.Fatalf("unexpected commands: %v", calls)
	}
}

func TestLoadMissingAndFailures(t *testing.T) {
	for _, failAt := range []int{0, 1, 2} {
		t.Run(string(rune('0'+failAt)), func(t *testing.T) {
			calls := 0
			stubRunner(t, func(_ context.Context, _ ...string) (string, error) {
				calls++
				if calls == failAt {
					return "", errors.New("session unavailable")
				}
				return "", nil
			})
			states, err := Load(context.Background())
			if failAt > 0 {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			for _, state := range states {
				if state.Installed || state.Enabled {
					t.Fatalf("missing extension: %+v", state)
				}
			}
		})
	}
}

func TestSetEnabledCommands(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enable", false: "disable"}[enabled], func(t *testing.T) {
			var got []string
			stubRunner(t, func(_ context.Context, args ...string) (string, error) { got = args; return "", nil })
			uuid := "syncthing-toggle@projectbluefin.io"
			if err := SetEnabled(context.Background(), uuid, enabled); err != nil {
				t.Fatal(err)
			}
			action := "disable"
			if enabled {
				action = "enable"
			}
			if !reflect.DeepEqual(got, []string{action, uuid}) {
				t.Fatalf("args = %v", got)
			}
		})
	}
}

func TestSetEnabledRejectsUnknownAndDryRunDoesNotExecute(t *testing.T) {
	stubRunner(t, func(_ context.Context, _ ...string) (string, error) { t.Fatal("must not execute"); return "", nil })
	for _, preview := range []bool{false, true} {
		dryrun.Set(preview)
		if err := SetEnabled(context.Background(), "other@example.org", true); err == nil {
			t.Fatal("accepted unknown extension")
		}
	}
	for _, extension := range Catalog() {
		for _, enabled := range []bool{false, true} {
			if err := SetEnabled(context.Background(), extension.UUID, enabled); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSetEnabledReportsFailure(t *testing.T) {
	failure := errors.New("failed")
	stubRunner(t, func(_ context.Context, _ ...string) (string, error) { return "settings locked", failure })
	if err := SetEnabled(context.Background(), Catalog()[0].UUID, true); !errors.Is(err, failure) {
		t.Fatalf("error = %v", err)
	}
}

func TestSwapNetBirdExtensions(t *testing.T) {
	bothInstalled := map[string]State{
		TailscaleUUID: {Installed: true, Enabled: true},
		NetBirdUUID:   {Installed: true, Enabled: false},
	}

	t.Run("enable netbird disables tailscale then enables netbird", func(t *testing.T) {
		var calls [][]string
		stubRunner(t, func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, args)
			return "", nil
		})
		if err := SwapNetBirdExtensions(context.Background(), true, bothInstalled); err != nil {
			t.Fatal(err)
		}
		want := [][]string{{"disable", TailscaleUUID}, {"enable", NetBirdUUID}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("disable netbird disables netbird then enables tailscale", func(t *testing.T) {
		var calls [][]string
		stubRunner(t, func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, args)
			return "", nil
		})
		if err := SwapNetBirdExtensions(context.Background(), false, bothInstalled); err != nil {
			t.Fatal(err)
		}
		want := [][]string{{"disable", NetBirdUUID}, {"enable", TailscaleUUID}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("skips uninstalled extensions", func(t *testing.T) {
		var calls [][]string
		stubRunner(t, func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, args)
			return "", nil
		})
		onlyNetBird := map[string]State{
			NetBirdUUID: {Installed: true},
		}
		if err := SwapNetBirdExtensions(context.Background(), true, onlyNetBird); err != nil {
			t.Fatal(err)
		}
		want := [][]string{{"enable", NetBirdUUID}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("enable netbird refuses when netbird extension is missing", func(t *testing.T) {
		var calls [][]string
		stubRunner(t, func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, args)
			return "", nil
		})
		onlyTailscale := map[string]State{
			TailscaleUUID: {Installed: true, Enabled: true},
		}
		err := SwapNetBirdExtensions(context.Background(), true, onlyTailscale)
		if err == nil {
			t.Fatal("SwapNetBirdExtensions() error = nil, want refusal when the NetBird extension is missing")
		}
		if len(calls) != 0 {
			t.Fatalf("calls = %v, want none: Tailscale must not be disabled when NetBird cannot be enabled", calls)
		}
	})

	t.Run("dry-run does not execute gnome-extensions", func(t *testing.T) {
		stubRunner(t, func(_ context.Context, _ ...string) (string, error) {
			t.Fatal("must not execute in dry-run")
			return "", nil
		})
		dryrun.Set(true)
		if err := SwapNetBirdExtensions(context.Background(), true, nil); err != nil {
			t.Fatal(err)
		}
	})
}
