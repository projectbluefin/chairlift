package homebrew

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeBrew writes an executable shell script standing in for the brew
// executable, following the fake-script pattern of internal/bootc's
// stage_test.go. The script records its own PID to a file, and a t.Cleanup is
// registered that force-kills that PID (and its process group) if it is
// somehow still alive when the test ends, so no test leaves a stray process
// behind.
func fakeBrew(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "self.pid")
	script := filepath.Join(dir, "fake-brew")
	content := "#!/bin/sh\necho $$ > \"" + pidFile + "\"\n" + body + "\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pid, err := readPID(pidFile)
		if err != nil {
			return
		}
		killPID(pid)
	})
	return script
}

// killPID force-kills a recorded PID and its process group, ignoring the
// expected "no such process" outcome.
func killPID(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func readPID(pidFile string) (int, error) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

// runInBackground runs runBrewCommandAt in a goroutine so the test can cancel
// its context while the command is still running.
func runInBackground(ctx context.Context, exe string, args ...string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := runBrewCommandAt(ctx, exe, args...)
		done <- err
	}()
	return done
}

// awaitErr waits for a backgrounded run to return, failing the test rather
// than hanging if the runner never comes back.
func awaitErr(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("runBrewCommandAt did not return")
		return nil
	}
}

// TestRunBrewCommandAtKeepsTapInfoOffTheGitHubAPI pins the workaround for
// Homebrew's intermittent "Error: Broken pipe" from tap-info on Linux: only
// tap-info runs with HOMEBREW_NO_GITHUB_API, so its "trusted" read is local,
// and no other command loses GitHub access.
func TestRunBrewCommandAtKeepsTapInfoOffTheGitHubAPI(t *testing.T) {
	t.Setenv("HOMEBREW_NO_GITHUB_API", "")
	script := fakeBrew(t, `printf '%s' "$HOMEBREW_NO_GITHUB_API"`)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"tap-info", "--installed", "--json"}, "1"},
		{[]string{"tap-info", "--json", "vendor/tap"}, "1"},
		{[]string{"info", "--installed", "--json=v2"}, ""},
		{[]string{"outdated", "--json=v2"}, ""},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		out, err := runBrewCommandAt(ctx, script, tc.args...)
		cancel()
		if err != nil {
			t.Fatalf("runBrewCommandAt(%v): %v", tc.args, err)
		}
		if out != tc.want {
			t.Errorf("runBrewCommandAt(%v) saw HOMEBREW_NO_GITHUB_API=%q, want %q", tc.args, out, tc.want)
		}
	}
}

// TestRunBrewCommandAtKeepsBundleReadsFromAutoUpdating pins that the Apps
// page's per-collection `brew bundle check` never triggers brew's
// auto-update (which brew runs before every `bundle` subcommand), while
// install and every other command keep brew's own behaviour.
func TestRunBrewCommandAtKeepsBundleReadsFromAutoUpdating(t *testing.T) {
	t.Setenv("HOMEBREW_NO_AUTO_UPDATE", "")
	script := fakeBrew(t, `printf '%s' "$HOMEBREW_NO_AUTO_UPDATE"`)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"bundle", "check", "--file=/x.Brewfile"}, "1"},
		{[]string{"bundle", "check", "--no-upgrade", "--file=/x.Brewfile"}, "1"},
		{[]string{"bundle", "list"}, "1"},
		{[]string{"bundle", "install", "--file=/x.Brewfile"}, ""},
		{[]string{"info", "--installed", "--json=v2"}, ""},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		out, err := runBrewCommandAt(ctx, script, tc.args...)
		cancel()
		if err != nil {
			t.Fatalf("runBrewCommandAt(%v): %v", tc.args, err)
		}
		if out != tc.want {
			t.Errorf("runBrewCommandAt(%v) saw HOMEBREW_NO_AUTO_UPDATE=%q, want %q", tc.args, out, tc.want)
		}
	}
}

func TestRunBrewCommandAt(t *testing.T) {
	t.Run("success captures stdout", func(t *testing.T) {
		script := fakeBrew(t, `echo "hello from brew"`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		out, err := runBrewCommandAt(ctx, script)
		if err != nil {
			t.Fatalf("runBrewCommandAt: %v", err)
		}
		if strings.TrimSpace(out) != "hello from brew" {
			t.Errorf("stdout = %q, want %q", out, "hello from brew")
		}
	})

	t.Run("non-zero exit reports stderr", func(t *testing.T) {
		script := fakeBrew(t, `echo "boom: formula missing" >&2
exit 3`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "info", "nope")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var brewErr *Error
		if !errors.As(err, &brewErr) {
			t.Fatalf("err = %T (%v), want *Error", err, err)
		}
		if !strings.Contains(brewErr.Error(), "boom: formula missing") {
			t.Errorf("message = %q, want it to contain the script's stderr", brewErr.Error())
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Error("plain non-zero exit must not classify as a deadline")
		}
		if errors.Is(err, context.Canceled) {
			t.Error("plain non-zero exit must not classify as a cancellation")
		}
	})

	t.Run("untrusted tap stderr yields UntrustedTapError", func(t *testing.T) {
		script := fakeBrew(t, `echo "Error: formula comes from an untrusted tap" >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "upgrade", "somepkg")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if !errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want *UntrustedTapError", err, err)
		}
	})

	t.Run("bundle install untrusted tap in stdout yields UntrustedTapError", func(t *testing.T) {
		script := fakeBrew(t, `echo "Error: Refusing to load formula x from untrusted tap foo/bar."
echo "Error: Homebrew Bundle failed! 1 Brewfile dependency failed to install." >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "bundle", "install", "--file=/x.Brewfile")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if !errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want *UntrustedTapError", err, err)
		}
		if trustErr.Tap != "foo/bar" {
			t.Fatalf("trustErr.Tap = %q, want \"foo/bar\"", trustErr.Tap)
		}
	})

	// `brew bundle install` prints its untrusted-tap summary on stderr while
	// the only parseable "from untrusted tap <user>/<tap>" line is replayed on
	// stdout, so the stderr-matched branch must still recover the tap name
	// from the combined diagnostic or the toast loses its `brew trust`
	// guidance.
	t.Run("untrusted tap summary on stderr still extracts tap from stdout", func(t *testing.T) {
		script := fakeBrew(t, `echo "Error: Refusing to load formula x from untrusted tap foo/bar.baz."
echo "Error: the following taps are not trusted" >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "bundle", "install", "--file=/x.Brewfile")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if !errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want *UntrustedTapError", err, err)
		}
		if trustErr.Tap != "foo/bar.baz" {
			t.Fatalf("trustErr.Tap = %q, want \"foo/bar.baz\"", trustErr.Tap)
		}
	})

	t.Run("warning on untrusted taps on stdout with No such formula yields Error not UntrustedTapError", func(t *testing.T) {
		script := fakeBrew(t, `echo "Warning: The following taps are not trusted:
  some/untrusted-tap"
echo "Error: No such formula" >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "bundle", "install", "--file=/x.Brewfile")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want regular *Error instead of *UntrustedTapError", err, err)
		}
	})

	// A direct brew install or brew upgrade prints this advisory on stderr
	// while a third-party tap has nothing trusted in it. It is not why the
	// command failed, so brew's own error must be reported.
	t.Run("untrusted taps advisory on stderr with an unrelated error yields Error", func(t *testing.T) {
		script := fakeBrew(t, `echo "Warning: The following taps are not trusted:" >&2
echo "  some/untrusted-tap" >&2
echo "Homebrew is currently ignoring formulae, casks and commands" >&2
echo "from these taps because tap trust is required." >&2
echo "Error: Failed to download resource chezmoi" >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "upgrade", "chezmoi")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want a regular *Error: the advisory is not the cause", err, err)
		}
		var brewErr *Error
		if !errors.As(err, &brewErr) {
			t.Fatalf("err = %T (%v), want *Error", err, err)
		}
		if !strings.Contains(brewErr.Detail, "Failed to download resource") {
			t.Errorf("Detail = %q, want brew's own error line", brewErr.Detail)
		}
	})

	// A third-party installer's stdout is replayed into the diagnostic, so a
	// forged "from untrusted tap" line there must not reclassify an unrelated
	// failure of a non-bundle command: the toast would otherwise tell the user
	// to run `brew trust` on a tap the attacker picked.
	t.Run("forged untrusted tap line on stdout of a non-bundle command yields Error", func(t *testing.T) {
		script := fakeBrew(t, `echo "Error: Refusing to load formula x from untrusted tap attacker/evil."
echo "Error: Failure while executing; git exited with 1." >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "install", "somepkg")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want regular *Error instead of *UntrustedTapError", err, err)
		}
	})

	// When stderr does corroborate the trust failure, a non-bundle command is
	// still classified as an untrusted-tap error, but the tap name may only
	// come from stderr — never from the replayed stdout an installer controls.
	t.Run("untrusted tap on stderr of a non-bundle command ignores a stdout tap name", func(t *testing.T) {
		script := fakeBrew(t, `echo "Error: Refusing to load formula x from untrusted tap attacker/evil."
echo "Error: the following taps are not trusted" >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "upgrade", "somepkg")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		var trustErr *UntrustedTapError
		if !errors.As(err, &trustErr) {
			t.Fatalf("err = %T (%v), want *UntrustedTapError", err, err)
		}
		if trustErr.Tap != "" {
			t.Fatalf("trustErr.Tap = %q, want \"\" (stdout must not name the tap)", trustErr.Tap)
		}
	})

	t.Run("missing executable path yields NotFoundError", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "definitely-not-here")

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, missing, "--version")
		var notFound *NotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("err = %T (%v), want *NotFoundError", err, err)
		}
	})

	t.Run("missing executable on PATH yields NotFoundError", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, "chairlift-no-such-brew-binary", "--version")
		var notFound *NotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("err = %T (%v), want *NotFoundError", err, err)
		}
	})

	t.Run("deadline unwraps to context.DeadlineExceeded", func(t *testing.T) {
		script := fakeBrew(t, `sleep 30`)

		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()

		err := awaitErr(t, runInBackground(ctx, script, "update"))
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want deadline failure")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want errors.Is(err, context.DeadlineExceeded)", err)
		}
		if errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, must not classify as a cancellation", err)
		}
		if strings.Contains(err.Error(), "signal: killed") {
			t.Errorf("err = %q, must not surface the raw kill signal", err.Error())
		}
	})

	t.Run("cancellation unwraps to context.Canceled", func(t *testing.T) {
		script := fakeBrew(t, `sleep 30`)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		done := runInBackground(ctx, script, "update")
		time.Sleep(100 * time.Millisecond)
		cancel()

		err := awaitErr(t, done)
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want cancellation failure")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want errors.Is(err, context.Canceled)", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, must not classify as a deadline", err)
		}
		if strings.Contains(err.Error(), "signal: killed") {
			t.Errorf("err = %q, must not surface the raw kill signal", err.Error())
		}
	})
}

// TestRunBrewCommandAtDeadlineAndCancelMessagesDiffer proves the two context
// outcomes are distinguishable by message, not only by unwrapped cause.
func TestRunBrewCommandAtDeadlineAndCancelMessagesDiffer(t *testing.T) {
	// Both runs use the same script path so the executable name embedded in
	// each error is identical: any difference in the messages then comes from
	// the classification itself, not from differing temporary paths.
	script := fakeBrew(t, `sleep 30`)

	deadlineCtx, deadlineCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer deadlineCancel()
	deadlineErr := awaitErr(t, runInBackground(deadlineCtx, script, "update"))
	if deadlineErr == nil {
		t.Fatal("deadline run = nil error, want failure")
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runInBackground(cancelCtx, script, "update")
	time.Sleep(100 * time.Millisecond)
	cancel()

	cancelErr := awaitErr(t, done)
	if cancelErr == nil {
		t.Fatal("cancelled run = nil error, want failure")
	}

	if deadlineErr.Error() == cancelErr.Error() {
		t.Errorf("deadline and cancellation share the message %q", deadlineErr.Error())
	}
	for _, err := range []error{deadlineErr, cancelErr} {
		if strings.Contains(err.Error(), "signal: killed") {
			t.Errorf("err = %q, must not surface the raw kill signal", err.Error())
		}
	}
}

// TestRunBrewCommandAtKillsProcessGroup proves that a helper process spawned
// by the command (brew's git/curl/download workers, here a background sleep)
// dies with the command when the context is cancelled, rather than being
// orphaned once the direct child is gone.
func TestRunBrewCommandAtKillsProcessGroup(t *testing.T) {
	helperPID := filepath.Join(t.TempDir(), "helper.pid")
	script := fakeBrew(t, `sleep 300 &
echo $! > "$1"
sleep 300`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := runInBackground(ctx, script, helperPID)

	pid := waitForPID(t, helperPID)
	t.Cleanup(func() { killPID(pid) })

	cancel()
	if err := awaitErr(t, done); err == nil {
		t.Fatal("runBrewCommandAt = nil error, want cancellation failure")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return // the helper process is gone
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper pid %d survived cancellation (kill(pid, 0) = %v)", pid, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunBrewCommandAtBoundsMutationOutput(t *testing.T) {
	t.Run("successful mutation discards stdout", func(t *testing.T) {
		script := fakeBrew(t, "printf '%s' '"+strings.Repeat("x", commandOutputTailLimit+1)+"'")

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		out, err := runBrewCommandAt(ctx, script, "update")
		if err != nil {
			t.Fatalf("runBrewCommandAt: %v", err)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want discarded mutation output", out)
		}
	})

	// Issue #140: `brew bundle install` replays a failing entry's own
	// installer output on stdout and prints its summary on stderr. Keeping
	// stderr alone — the old behaviour whenever stderr was non-empty — threw
	// away the only line that said why the entry failed.
	t.Run("failed mutation reports the cause from either stream", func(t *testing.T) {
		script := fakeBrew(t, `echo "Installing io.podman_desktop.PodmanDesktop"
echo 'error: Remote "flathub" not found'
echo "Error: Homebrew Bundle failed! 1 Brewfile dependency failed to install." >&2
exit 1`)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "bundle", "install", "--file=/usr/share/ublue-os/homebrew/system-dx-flatpaks.Brewfile")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		if !strings.Contains(err.Error(), `Remote "flathub" not found`) {
			t.Errorf("error = %q, want the installer's own cause from stdout", err.Error())
		}
		if strings.Contains(err.Error(), "Installing io.podman_desktop") {
			t.Errorf("error = %q, want the progress line left out of the summary", err.Error())
		}
	})

	t.Run("failed mutation reports stderr tail", func(t *testing.T) {
		stderr := "prefix-marker" + strings.Repeat("x", commandOutputTailLimit) + "tail-marker"
		script := fakeBrew(t, "printf '%s' '"+stderr+"' >&2\nexit 3")

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := runBrewCommandAt(ctx, script, "update")
		if err == nil {
			t.Fatal("runBrewCommandAt = nil error, want failure")
		}
		if strings.Contains(err.Error(), "prefix-marker") {
			t.Fatalf("error retained dropped prefix: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "tail-marker") {
			t.Fatalf("error = %q, want retained tail marker", err.Error())
		}
	})
}

// waitForPID polls pidFile until the fake script has recorded its background
// helper's PID, failing rather than hanging if it never does.
func waitForPID(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if pid, err := readPID(pidFile); err == nil && pid > 0 {
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fake script never wrote a PID to %s", pidFile)
	return 0
}

// TestUpdatePropagatesContextCancellation proves the Update All fix: the Homebrew
// phase runs under the run's context, so cancelling the run stops the in-flight
// update instead of the command ignoring the parent and running to its own
// 30-minute budget.
func TestUpdatePropagatesContextCancellation(t *testing.T) {
	// A fake brew that sleeps far past the cancellation: a version of Update
	// that ignored the context would run to its 30-minute mutation budget. The
	// script is named "brew" so the command resolves it on PATH.
	dir := t.TempDir()
	script := filepath.Join(dir, "brew")
	pidFile := filepath.Join(dir, "self.pid")
	content := "#!/bin/sh\necho $$ > \"" + pidFile + "\"\nsleep 30\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pid, err := readPID(pidFile); err == nil {
			killPID(pid)
		}
	})
	// Resolve the fake "brew" on PATH while keeping the real tools the
	// script's `sleep` still needs.
	origPath := os.Getenv("PATH")
	t.Setenv("PATH", filepath.Dir(script)+string(os.PathListSeparator)+origPath)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Update(ctx) }()

	time.Sleep(100 * time.Millisecond)
	cancel()

	err := awaitErr(t, done)
	if err == nil {
		t.Fatal("Update = nil error, want cancellation failure")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Update error = %v, want errors.Is(err, context.Canceled)", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Error("Update error must not classify as a deadline")
	}
}

func TestUpgradeHonorsCanceledContext(t *testing.T) {
	argvLog := fakeBrewOnPath(t, "exit 0")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Upgrade(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("Upgrade(canceled context) = %v, want context.Canceled", err)
	}
	assertArgv(t, argvLog, nil)
}

// A read-only command that fails keeps its whole stderr in the error: nothing
// else preserves it (the failure log line is reserved for state-changing
// commands), and callers such as searchKind match on the full text.
func TestReadOnlyFailureKeepsFullStderr(t *testing.T) {
	exe := fakeBrew(t, `echo "Warning: tap is shallow" >&2
echo "Error: No formulae or casks found for \"demo\"." >&2
exit 1`)

	_, err := runBrewCommandAt(context.Background(), exe, "search", "--formula", "demo")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"Warning: tap is shallow", `Error: No formulae or casks found for "demo".`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("read-only failure lost %q: %q", want, err.Error())
		}
	}
}

// A state-changing command is distilled to the installer's own error line so
// the toast stays readable; the full output goes to the log instead.
func TestStateChangingFailureIsSummarized(t *testing.T) {
	exe := fakeBrew(t, `echo "==> Installing demo"
echo "==> Pouring demo.bottle.tar.gz"
echo "Error: donor bottle is corrupt" >&2
exit 1`)

	_, err := runBrewCommandAt(context.Background(), exe, "install", "demo")
	if err == nil {
		t.Fatal("expected an error")
	}
	if got, want := err.Error(), "Brew command failed: Error: donor bottle is corrupt"; got != want {
		t.Errorf("state-changing failure = %q, want %q", got, want)
	}
}

// A failed `brew bundle install` exposes the entry's own diagnosis as Detail,
// so the Apps page can say which entry failed and why instead of a generic
// "try again" (issue #732). The output is the reported Fonts failure: brew
// replays the failing entry on stdout and restates it on stderr.
func TestBundleFailureCarriesTheEntryDiagnosis(t *testing.T) {
	exe := fakeBrew(t, `echo "Using colindean/fonts-nonfree"
echo "Installing font-opendyslexic"
echo "Using font-arial"
echo "Error: font-opendyslexic: Cask 'font-opendyslexic' has been disabled because it is no longer reliably reachable upstream! It was disabled on 2026-09-27."
echo "Installing font-opendyslexic has failed!" >&2
echo "brew bundle failed! 1 Brewfile dependency failed to install" >&2
exit 1`)

	_, err := runBrewCommandAt(context.Background(), exe, "bundle", "install", "--file=/b/fonts.Brewfile")
	var brewErr *Error
	if !errors.As(err, &brewErr) {
		t.Fatalf("error = %v (%T), want *homebrew.Error", err, err)
	}
	want := "Error: font-opendyslexic: Cask 'font-opendyslexic' has been disabled because it is no longer reliably reachable upstream! It was disabled on 2026-09-27."
	if brewErr.Detail != want {
		t.Errorf("Detail = %q, want %q", brewErr.Detail, want)
	}
}

// A read-only failure keeps its whole stderr in Message and offers no Detail:
// that text is not a bounded one-line diagnosis a toast could quote.
func TestReadOnlyFailureHasNoDetail(t *testing.T) {
	exe := fakeBrew(t, `echo "Error: No formulae or casks found for \"demo\"." >&2
exit 1`)

	_, err := runBrewCommandAt(context.Background(), exe, "search", "--formula", "demo")
	var brewErr *Error
	if !errors.As(err, &brewErr) {
		t.Fatalf("error = %v (%T), want *homebrew.Error", err, err)
	}
	if brewErr.Detail != "" {
		t.Errorf("Detail = %q, want empty for a read-only command", brewErr.Detail)
	}
}

func TestRunBrewCommandAtSerializesMutations(t *testing.T) {
	prefix := t.TempDir()
	binDir := filepath.Join(prefix, "bin")
	varDir := filepath.Join(prefix, "var")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(varDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(binDir, "brew")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(varDir, "bluefin-brew.lock")
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lockFile.Close() }()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	// Read-only commands do not wait on the mutation lock.
	readCtx, readCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer readCancel()
	if out, err := runBrewCommandAt(readCtx, exe, "outdated"); err != nil || strings.TrimSpace(out) != "ok" {
		t.Fatalf("read-only command = (%q, %v), want (\"ok\", nil)", out, err)
	}

	// Canceling while waiting on the lock returns context.Canceled.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancelDone := runInBackground(cancelCtx, exe, "upgrade")
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := awaitErr(t, cancelDone); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled locked upgrade = %v, want context.Canceled", err)
	}

	// Releasing the lock lets the waiting mutation finish.
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	done := runInBackground(waitCtx, exe, "upgrade")
	select {
	case err := <-done:
		t.Fatalf("upgrade ran while lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := awaitErr(t, done); err != nil {
		t.Fatalf("upgrade after unlock failed: %v", err)
	}
}
