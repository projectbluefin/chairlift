package devtools

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

func fakeEditor(t *testing.T, binary, body string) string {
	t.Helper()
	previous := dryrun.Enabled()
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(previous) })
	calls := fakeProgram(t, binary, body)
	if err := os.WriteFile(filepath.Join(filepath.Dir(calls), "brew"), []byte("#!/bin/sh\nexit 97\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return calls
}

func TestSetupEditorVSCodiumAndAntigravity(t *testing.T) {
	for _, tc := range []struct {
		kind   EditorKind
		binary string
	}{
		{EditorVSCodium, "codium"},
		{EditorAntigravity, "antigravity"},
	} {
		t.Run(string(tc.kind)+"_installs_container_tools", func(t *testing.T) {
			calls := fakeEditor(t, tc.binary, "exit 0\n")
			var stages []string
			if err := SetupEditor(context.Background(), tc.kind, func(s string) { stages = append(stages, s) }); err != nil {
				t.Fatalf("SetupEditor(%s) error = %v", tc.kind, err)
			}
			raw, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(raw)), "\n")
			want := []string{
				"--list-extensions",
				"--install-extension " + containerToolsExtension,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("calls = %v, want %v", got, want)
			}
			if len(stages) != 1 || !strings.Contains(stages[0], containerToolsExtension) {
				t.Fatalf("stages = %v, want progress naming %s", stages, containerToolsExtension)
			}
		})

		t.Run(string(tc.kind)+"_skips_when_already_installed", func(t *testing.T) {
			calls := fakeEditor(t, tc.binary, "if [ \"$1\" = --list-extensions ]; then printf '%s\\n' MS-AzureTools.vscode-containers; fi\n")
			if err := SetupEditor(context.Background(), tc.kind, nil); err != nil {
				t.Fatalf("SetupEditor(%s) error = %v", tc.kind, err)
			}
			raw, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if !reflect.DeepEqual(got, []string{"--list-extensions"}) {
				t.Fatalf("calls = %v, want only --list-extensions", got)
			}
		})

		t.Run(string(tc.kind)+"_dry_run_makes_no_mutations", func(t *testing.T) {
			calls := fakeEditor(t, tc.binary, "exit 99\n")
			dryrun.Set(true)
			if err := SetupEditor(context.Background(), tc.kind, nil); err != nil {
				t.Fatalf("SetupEditor(%s) dry-run error = %v", tc.kind, err)
			}
			if _, err := os.Stat(calls); err == nil {
				t.Fatalf("dry-run invoked %s", tc.binary)
			}
		})

		t.Run(string(tc.kind)+"_requires_executable", func(t *testing.T) {
			orig := editorExecutable
			editorExecutable = func(string) string { return "" }
			t.Cleanup(func() { editorExecutable = orig })
			if err := SetupEditor(context.Background(), tc.kind, nil); err == nil {
				t.Fatalf("SetupEditor(%s) error = nil, want not installed error", tc.kind)
			}
		})
	}
}

func TestSetupEditorAntigravityFlatpakFallback(t *testing.T) {
	calls := fakeEditor(t, "flatpak", "exit 0\n")
	if err := SetupEditor(context.Background(), EditorAntigravity, nil); err != nil {
		t.Fatalf("SetupEditor(antigravity flatpak) error = %v", err)
	}
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(raw)), "\n")
	want := []string{
		"info com.google.Antigravity",
		"run com.google.Antigravity --list-extensions",
		"run com.google.Antigravity --install-extension " + containerToolsExtension,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}
