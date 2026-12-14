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
	sysHelper := filepath.Join(dir, "gcr4-ssh-askpass")
	if err := os.WriteFile(sysHelper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	nonExec := filepath.Join(dir, "nonexec")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Non-executable candidate is skipped in favor of an executable one.
	got := resolveSudoAskpass(os.Stat, []string{nonExec, sysHelper})
	if got != sysHelper {
		t.Fatalf("got %q, want sysHelper %q", got, sysHelper)
	}

	// Missing candidates return empty.
	got = resolveSudoAskpass(os.Stat, []string{filepath.Join(dir, "missing")})
	if got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestAskpassCaskRejectsOtherCasks(t *testing.T) {
	if err := InstallCaskWithAskpass("some-other/tap/other-cask"); err == nil {
		t.Fatal("expected InstallCaskWithAskpass to reject non-asusctl cask")
	}
	if err := UninstallCaskWithAskpass("other-cask"); err == nil {
		t.Fatal("expected UninstallCaskWithAskpass to reject non-asusctl cask")
	}
}

func TestAskpassUninstallValidatesReceiptTap(t *testing.T) {
	dir := t.TempDir()
	askpass := filepath.Join(dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	origResolve := resolveAskpassFn
	resolveAskpassFn = func() string { return askpass }
	t.Cleanup(func() { resolveAskpassFn = origResolve })

	logFile := filepath.Join(dir, "brew.log")
	fakeBrew := filepath.Join(dir, "brew")
	script := "#!/usr/bin/env bash\n" +
		"if [ \"$1\" = \"--prefix\" ]; then\n" +
		"  echo " + dir + "\n" +
		"  exit 0\n" +
		"fi\n" +
		"printf '%s|%s\\n' \"$SUDO_ASKPASS\" \"$*\" >> " + logFile + "\n"
	if err := os.WriteFile(fakeBrew, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Missing receipt is rejected, and the preflight agrees.
	if err := UninstallCaskWithAskpass("asusctl-linux"); err == nil {
		t.Fatal("expected UninstallCaskWithAskpass to reject bare token with missing receipt")
	}
	if err := ValidateCaskUninstallWithAskpass("asusctl-linux"); err == nil {
		t.Fatal("expected ValidateCaskUninstallWithAskpass to reject a missing receipt")
	}

	// Receipt from another tap is rejected.
	metaDir := filepath.Join(dir, "Caskroom", "asusctl-linux", ".metadata")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	receiptPath := filepath.Join(metaDir, "INSTALL_RECEIPT.json")
	if err := os.WriteFile(receiptPath, []byte(`{"source":{"tap":"other/tap"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UninstallCaskWithAskpass("asusctl-linux"); err == nil {
		t.Fatal("expected UninstallCaskWithAskpass to reject bare token installed from other/tap")
	}
	if err := ValidateCaskUninstallWithAskpass("asusctl-linux"); err == nil {
		t.Fatal("expected ValidateCaskUninstallWithAskpass to reject a receipt from other/tap")
	}

	// Receipt from ublue-os/tap is accepted and qualified.
	if err := os.WriteFile(receiptPath, []byte(`{"source":{"tap":"ublue-os/tap"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCaskUninstallWithAskpass("asusctl-linux"); err != nil {
		t.Fatalf("ValidateCaskUninstallWithAskpass with ublue-os/tap receipt: %v", err)
	}
	if err := UninstallCaskWithAskpass("asusctl-linux"); err != nil {
		t.Fatalf("UninstallCaskWithAskpass with ublue-os/tap receipt: %v", err)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(data)); got != askpass+"|uninstall --cask ublue-os/tap/asusctl-linux" {
		t.Fatalf("brew log = %q", got)
	}
}

func TestAskpassCaskInstallAndUninstallInjectEnv(t *testing.T) {
	dir := t.TempDir()
	askpass := filepath.Join(dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	origResolve := resolveAskpassFn
	resolveAskpassFn = func() string { return askpass }
	t.Cleanup(func() { resolveAskpassFn = origResolve })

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
	// sudo-rs (Dakota) reports a different wording than classic sudo.
	if !IsSudoAuthCancelled(&Error{Message: "sudo: maximum 3 incorrect authentication attempts"}) {
		t.Fatal("expected sudo-rs authentication wording to match")
	}
	if !IsSudoAuthCancelled(&Error{Message: "sudo: incorrect authentication attempt"}) {
		t.Fatal("expected sudo-rs singular authentication wording to match")
	}
	// A dismissed askpass prompt on sudo-rs (Dakota) yields NoPasswordProvided.
	if !IsSudoAuthCancelled(&Error{Message: "sudo: authentication required but not attempted"}) {
		t.Fatal("expected sudo-rs dismissed-prompt wording to match")
	}
}

// TestSudoAuthCancelledCapturedSudoRsOutput pins the exact text sudo-rs
// (Dakota) prints to a command's stderr tail on a dismissed graphical prompt,
// so the wording cannot silently drift. It mirrors how runBrewCommandAtWithEnv
// captures the failed command's output and wraps it in an *Error before
// IsSudoAuthCancelled sees it.
func TestSudoAuthCancelledCapturedSudoRsOutput(t *testing.T) {
	// The captured sudo-rs stderr tail when the user cancels the askpass. On
	// sudo-rs (Dakota) a dismissed graphical prompt yields NoPasswordProvided,
	// printed as "sudo: Authentication required but not attempted". This is the
	// wording that must not silently drift.
	captured := []string{
		"sudo: authentication required but not attempted",
	}
	for _, out := range captured {
		if !IsSudoAuthCancelled(&Error{Message: out}) {
			t.Fatalf("expected captured sudo-rs output to match: %q", out)
		}
	}
	// A non-cancellation sudo-rs message must not be mistaken for a dismissed
	// prompt.
	notCancelled := "sudo: a password is required"
	if IsSudoAuthCancelled(&Error{Message: notCancelled}) {
		t.Fatalf("non-cancellation output should not match: %q", notCancelled)
	}
}
