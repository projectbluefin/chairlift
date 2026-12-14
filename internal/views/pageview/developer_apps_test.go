package pageview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/developerapps"
	"github.com/projectbluefin/chairlift/internal/devtools"
)

func TestDeveloperAppInstallDryRunSkipsEditorSetup(t *testing.T) {
	for _, tc := range []struct {
		id   string
		name string
	}{
		{id: "vscode", name: "Visual Studio Code"},
		{id: "vscodium", name: "VSCodium"},
		{id: "antigravity", name: "Antigravity"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			app := developerapps.App{ID: tc.id, Name: tc.name}
			setupCalled := false
			outcome := RunDeveloperAppInstall(
				app,
				true,
				func(developerapps.App) (developerapps.Status, error) {
					return developerapps.Status{Available: true}, nil
				},
				func(context.Context, devtools.EditorKind, func(string)) error {
					setupCalled = true
					return errors.New("editor not installed")
				},
			)
			if setupCalled {
				t.Fatalf("SetupEditor was called in dry-run preview for %s", tc.id)
			}
			msg, isErr := DeveloperAppInstallToast(app.Name, outcome)
			if isErr {
				t.Fatalf("dry-run toast isErr = true (%q), want false", msg)
			}
			want := "[DRY-RUN] Preview: would install " + tc.name + " — no changes made"
			if msg != want {
				t.Fatalf("dry-run toast = %q, want %q", msg, want)
			}
		})
	}
}

func TestDeveloperAppInstallOutcomes(t *testing.T) {
	installOK := func(developerapps.App) (developerapps.Status, error) {
		return developerapps.Status{Installed: true, Available: true}, nil
	}
	installErr := func(developerapps.App) (developerapps.Status, error) {
		return developerapps.Status{Available: true}, errors.New("boom")
	}

	t.Run("editor_with_extensions_succeeds", func(t *testing.T) {
		var gotKind devtools.EditorKind
		outcome := RunDeveloperAppInstall(
			developerapps.App{ID: "vscodium", Name: "VSCodium"},
			false,
			installOK,
			func(_ context.Context, kind devtools.EditorKind, _ func(string)) error {
				gotKind = kind
				return nil
			},
		)
		if gotKind != devtools.EditorVSCodium {
			t.Fatalf("SetupEditor kind = %q, want %q", gotKind, devtools.EditorVSCodium)
		}
		msg, isErr := DeveloperAppInstallToast("VSCodium", outcome)
		if isErr || msg != "VSCodium and its extensions are installed." {
			t.Fatalf("toast = (%q, %v), want (VSCodium and its extensions are installed., false)", msg, isErr)
		}
	})

	t.Run("editor_extension_failure_reports_error_toast", func(t *testing.T) {
		outcome := RunDeveloperAppInstall(
			developerapps.App{ID: "antigravity", Name: "Antigravity"},
			false,
			installOK,
			func(context.Context, devtools.EditorKind, func(string)) error {
				return errors.New("ext failed")
			},
		)
		msg, isErr := DeveloperAppInstallToast("Antigravity", outcome)
		if !isErr || !strings.Contains(msg, "couldn't install extensions") {
			t.Fatalf("toast = (%q, %v), want extension error toast", msg, isErr)
		}
	})

	t.Run("app_without_extensions_skips_setup", func(t *testing.T) {
		setupCalled := false
		outcome := RunDeveloperAppInstall(
			developerapps.App{ID: "zed", Name: "Zed"},
			false,
			installOK,
			func(context.Context, devtools.EditorKind, func(string)) error {
				setupCalled = true
				return nil
			},
		)
		if setupCalled {
			t.Fatal("SetupEditor called for app without configured extensions")
		}
		msg, isErr := DeveloperAppInstallToast("Zed", outcome)
		if isErr || msg != "Zed is installed." {
			t.Fatalf("toast = (%q, %v), want (Zed is installed., false)", msg, isErr)
		}
	})

	t.Run("install_failure_skips_setup", func(t *testing.T) {
		setupCalled := false
		outcome := RunDeveloperAppInstall(
			developerapps.App{ID: "vscode", Name: "Visual Studio Code"},
			false,
			installErr,
			func(context.Context, devtools.EditorKind, func(string)) error {
				setupCalled = true
				return nil
			},
		)
		if setupCalled {
			t.Fatal("SetupEditor called after failed app install")
		}
		msg, isErr := DeveloperAppInstallToast("Visual Studio Code", outcome)
		if !isErr || !strings.Contains(msg, "Couldn't install Visual Studio Code") {
			t.Fatalf("toast = (%q, %v), want install error toast", msg, isErr)
		}
	})
}
