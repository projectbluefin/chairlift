package homebrew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

func TestResolveSudoAskpass(t *testing.T) {
	dir := t.TempDir()
	envHelper := filepath.Join(dir, "custom-askpass")
	if err := os.WriteFile(envHelper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sysHelper := filepath.Join(dir, "gcr4-ssh-askpass")
	if err := os.WriteFile(sysHelper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	nonExec := filepath.Join(dir, "nonexec")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := resolveSudoAskpass(func(string) string { return envHelper }, os.Stat, []string{sysHelper})
	if got != envHelper {
		t.Fatalf("got %q, want envHelper %q", got, envHelper)
	}

	// Non-executable env override falls back to candidate list.
	got = resolveSudoAskpass(func(string) string { return nonExec }, os.Stat, []string{nonExec, sysHelper})
	if got != sysHelper {
		t.Fatalf("got %q, want sysHelper %q", got, sysHelper)
	}

	// Relative env override is ignored.
	got = resolveSudoAskpass(func(string) string { return "relative-askpass" }, os.Stat, []string{sysHelper})
	if got != sysHelper {
		t.Fatalf("got %q, want sysHelper %q", got, sysHelper)
	}

	// Missing everything returns empty.
	got = resolveSudoAskpass(func(string) string { return "" }, os.Stat, []string{filepath.Join(dir, "missing")})
	if got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestAskpassCaskInstallAndUninstallInjectEnv(t *testing.T) {
	dir := t.TempDir()
	askpass := filepath.Join(dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUDO_ASKPASS", askpass)

	logFile := filepath.Join(dir, "brew.log")
	fakeBrew := filepath.Join(dir, "brew")
	script := "#!/usr/bin/env bash\n" +
		"if [ \"$1\" = \"--prefix\" ]; then\n" +
		"  echo " + dir + "\n" +
		"  exit 0\n" +
		"fi\n" +
		"if [ \"$1\" = \"info\" ]; then\n" +
		"  echo '{\"formulae\":[],\"casks\":[]}'\n" +
		"  exit 0\n" +
		"fi\n" +
		"printf '%s|%s\\n' \"$SUDO_ASKPASS\" \"$*\" >> " + logFile + "\n"
	if err := os.WriteFile(fakeBrew, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := InstallCaskWithAskpass("ublue-os/tap/asusctl-linux"); err != nil {
		t.Fatalf("InstallCaskWithAskpass: %v", err)
	}
	if err := UninstallCaskWithAskpass("ublue-os/tap/asusctl-linux"); err != nil {
		t.Fatalf("UninstallCaskWithAskpass: %v", err)
	}

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %v, want 2", lines)
	}
	if lines[0] != askpass+"|install --cask ublue-os/tap/asusctl-linux" {
		t.Errorf("line 0 = %q", lines[0])
	}
	if lines[1] != askpass+"|uninstall --cask ublue-os/tap/asusctl-linux" {
		t.Errorf("line 1 = %q", lines[1])
	}
}

func TestAskpassCaskDryRunSkipsExecution(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })
	t.Setenv("SUDO_ASKPASS", "/nonexistent/askpass")

	if err := InstallCaskWithAskpass("ublue-os/tap/asusctl-linux"); err != nil {
		t.Fatalf("dry-run InstallCaskWithAskpass: %v", err)
	}
	if err := UninstallCaskWithAskpass("ublue-os/tap/asusctl-linux"); err != nil {
		t.Fatalf("dry-run UninstallCaskWithAskpass: %v", err)
	}
}

func TestSudoAuthCancelledDetection(t *testing.T) {
	if IsSudoAuthCancelled(nil) {
		t.Fatal("nil should not match")
	}
	if !IsSudoAuthCancelled(&Error{Message: "sudo: no password was provided"}) {
		t.Fatal("expected cancellation match")
	}
	if !IsSudoAuthCancelled(&Error{Message: "pam_unix(sudo:auth): conversation failed"}) {
		t.Fatal("expected conversation failed match")
	}
	if IsSudoAuthCancelled(&Error{Message: "network unreachable"}) {
		t.Fatal("unrelated error should not match")
	}
}
