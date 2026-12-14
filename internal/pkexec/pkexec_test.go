package pkexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// exitError returns a real *exec.ExitError carrying status code, the shape
// helperexec and stageexec wrap.
func exitError(t *testing.T, code int) error {
	t.Helper()
	script := filepath.Join(t.TempDir(), "exit")
	if err := os.WriteFile(script, []byte(fmt.Sprintf("#!/bin/sh\nexit %d\n", code)), 0o755); err != nil {
		t.Fatal(err)
	}
	err := exec.CommandContext(context.Background(), script).Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("running a script that exits %d returned %v, want *exec.ExitError", code, err)
	}
	return err
}

// A dismissed PolicyKit prompt is the user changing their mind, not a
// failure, so the window shows it briefly instead of pinning raw stderr
// (#492). Only exit 126 and pkexec's dismissal text qualify: 127 (not
// authorized, or no agent) is a real failure.
func TestAuthDismissedClassification(t *testing.T) {
	wrapped := func(err error) error { return fmt.Errorf("command failed (exit 126): %w", err) }
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"exit 126", exitError(t, DismissedExitCode), true},
		{"wrapped exit 126", wrapped(exitError(t, DismissedExitCode)), true},
		{"dismissal text", errors.New("command failed (exit 126): Error executing command as another user: Request dismissed"), true},
		{"not authorized", errors.New("command failed (exit 127): Error executing command as another user: Not authorized"), false},
		{"exit 127", exitError(t, 127), false},
		{"helper failure", exitError(t, 1), false},
		{"unrelated", errors.New("disk read error"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := IsAuthDismissed(test.err); got != test.want {
				t.Errorf("IsAuthDismissed(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}

	// The window only sees the caller's formatted message.
	if !MessageIsAuthDismissed("Could not change Developer Mode: Error executing command as another user: Request dismissed") {
		t.Error("a view's formatted dismissal message is not recognised")
	}
	if MessageIsAuthDismissed("Could not change Developer Mode: Error executing command as another user: Not authorized") {
		t.Error("a refused authorization must stay a persistent error")
	}
}

// A view shows a plain sentence instead of raw stderr, but a dismissed
// prompt must still reach the window as a dismissal, including the bare
// exit-126 shape that carries no dismissal text.
func TestUserMessageKeepsDismissalRecognisable(t *testing.T) {
	const plain = "Couldn't finish. Try again."
	if got := UserMessage(exitError(t, DismissedExitCode), plain); !MessageIsAuthDismissed(got) {
		t.Errorf("UserMessage(exit 126) = %q, want a recognisable dismissal", got)
	}
	if got := UserMessage(exitError(t, 1), plain); got != plain {
		t.Errorf("UserMessage(exit 1) = %q, want the plain sentence", got)
	}
}

// Command must name the system's pkexec directly, never a program a directory
// earlier on $PATH supplies. The desktop launcher evaluates `brew shellenv`,
// so a user-owned Homebrew prefix comes first; Homebrew's polkit formula puts
// a non-setuid pkexec there, and selecting it fails every privileged action
// with "pkexec must be setuid root" (#942). exec.Command performs no lookup
// for a name containing a separator, which is what the assertion below holds.
func TestCommandIsNotResolvedThroughPath(t *testing.T) {
	dir := t.TempDir()
	shadow := filepath.Join(dir, "pkexec")
	if err := os.WriteFile(shadow, []byte("#!/bin/sh\nexit 199\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if got := exec.Command(Command).Path; got != Command {
		t.Fatalf("exec.Command(Command).Path = %q, want %q; the escalation program must not be resolved through $PATH", got, Command)
	}
}
