package installcheck

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const waylandSessionSocketEnv = "CHAIRLIFT_TEST_LISTEN_UNIX_SOCKET"

func TestMain(m *testing.M) {
	if socketName := os.Getenv(waylandSessionSocketEnv); socketName != "" {
		os.Exit(runUnixSocketStub(socketName))
	}
	os.Exit(m.Run())
}

func runUnixSocketStub(socketName string) int {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		_, _ = fmt.Fprintln(os.Stderr, "XDG_RUNTIME_DIR is empty")
		return 1
	}
	ln, err := net.Listen("unix", filepath.Join(runtimeDir, socketName))
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "listen %s: %v\n", socketName, err)
		return 1
	}
	defer func() { _ = ln.Close() }()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	select {
	case <-sigCh:
	case <-time.After(60 * time.Second):
	}
	return 0
}

func requireBash(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed; skipping wayland_session.sh check")
	}
}

func writeWaylandSessionStubs(t *testing.T, stubs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range stubs {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
			t.Fatalf("write stub %s: %v", name, err)
		}
	}
	return dir
}

func runWaylandSession(t *testing.T, stubDir, logDir string, command []string, extraEnv ...string) (string, error) {
	t.Helper()
	script := filepath.Join(RepoRoot(), "test", "e2e", "wayland_session.sh")
	args := append([]string{script}, command...)
	cmd := exec.Command("bash", args...)
	env := append(os.Environ(),
		"PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"XDG_RUNTIME_DIR="+t.TempDir(),
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent-chairlift-test",
		"CHAIRLIFT_WAYLAND_LOG_DIR="+logDir,
	)
	cmd.Env = append(env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// WirePlumber connects once and exits when PipeWire's socket is missing,
// leaving the session without a session manager so every screenshot times out.
// wayland_session.sh must hold WirePlumber back until PipeWire opens
// pipewire-0, even when PipeWire starts slowly, and keep inherited PipeWire
// environment variables out of the infrastructure processes.
func TestWaylandSessionStartsWirePlumberAfterPipeWire(t *testing.T) {
	requireBash(t)
	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}

	logs := t.TempDir()
	verdictReady := filepath.Join(t.TempDir(), "wireplumber-ready")
	stubs := writeWaylandSessionStubs(t, map[string]string{
		"pipewire": fmt.Sprintf(
			"sleep 0.25\n%s=pipewire-0 exec %q\n",
			waylandSessionSocketEnv, testBin,
		),
		"wireplumber": fmt.Sprintf(`set -euo pipefail
if [ -n "${PIPEWIRE_RUNTIME_DIR:-}" ] || [ -n "${PIPEWIRE_REMOTE:-}" ]; then
    echo "leaked pipewire env: runtime=${PIPEWIRE_RUNTIME_DIR:-} remote=${PIPEWIRE_REMOTE:-}"
    touch %q
    exit 1
fi
if [ -S "$XDG_RUNTIME_DIR/pipewire-0" ]; then
    echo connected
    touch %q
    exec sleep 60
fi
echo "Failed to connect to PipeWire"
touch %q
exit 1
`, verdictReady, verdictReady, verdictReady),
		"mutter": fmt.Sprintf(`for _ in $(seq 1 100); do
    [ -f %q ] && break
    sleep 0.05
done
%s=wayland-0 exec %q
`, verdictReady, waylandSessionSocketEnv, testBin),
	})

	out, err := runWaylandSession(t, stubs, logs,
		[]string{"bash", "-c", `test -z "${PIPEWIRE_REMOTE:-}" && test -S "$PIPEWIRE_RUNTIME_DIR/pipewire-0"`},
		"PIPEWIRE_RUNTIME_DIR=/nonexistent-chairlift-pipewire",
		"PIPEWIRE_REMOTE=other",
	)
	if err != nil {
		t.Fatalf("wayland_session.sh failed: %v\n%s", err, out)
	}

	got, err := os.ReadFile(filepath.Join(logs, "wireplumber.log"))
	if err != nil {
		t.Fatalf("read wireplumber.log: %v", err)
	}
	if strings.TrimSpace(string(got)) != "connected" {
		t.Fatalf("wireplumber.log = %q, want %q", strings.TrimSpace(string(got)), "connected")
	}
}

func TestWaylandSessionFailsWhenPipeWireExitsBeforeOpeningSocket(t *testing.T) {
	requireBash(t)

	logs := t.TempDir()
	markers := t.TempDir()
	wpStarted := filepath.Join(markers, "wp-started")
	mutterStarted := filepath.Join(markers, "mutter-started")

	stubs := writeWaylandSessionStubs(t, map[string]string{
		"pipewire":    "echo 'pipewire startup failure'\nexit 1\n",
		"wireplumber": fmt.Sprintf("touch %q\nexec sleep 60\n", wpStarted),
		"mutter":      fmt.Sprintf("touch %q\nexec sleep 60\n", mutterStarted),
	})

	out, err := runWaylandSession(t, stubs, logs, []string{"true"})
	if err == nil {
		t.Fatalf("wayland_session.sh succeeded after pipewire exited early\n%s", out)
	}
	for _, want := range []string{"pipewire exited before opening", "pipewire startup failure"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, marker := range []string{wpStarted, mutterStarted} {
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Errorf("%s was created even though pipewire failed to open its socket", filepath.Base(marker))
		}
	}
}

func TestWaylandSessionFailsWhenWirePlumberExitsDuringStartup(t *testing.T) {
	requireBash(t)
	testBin, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}

	logs := t.TempDir()
	wpPIDFile := filepath.Join(t.TempDir(), "wp.pid")
	stubs := writeWaylandSessionStubs(t, map[string]string{
		"pipewire": fmt.Sprintf(
			"%s=pipewire-0 exec %q\n",
			waylandSessionSocketEnv, testBin,
		),
		"wireplumber": fmt.Sprintf(
			"echo 'Failed to connect to PipeWire'\necho $$ > %q\nexit 1\n",
			wpPIDFile,
		),
		"mutter": fmt.Sprintf(`for _ in $(seq 1 100); do
    if [ -s %q ]; then
        wp_pid="$(cat %q)"
        kill -0 "$wp_pid" 2>/dev/null || break
    fi
    sleep 0.05
done
%s=wayland-0 exec %q
`, wpPIDFile, wpPIDFile, waylandSessionSocketEnv, testBin),
	})

	out, err := runWaylandSession(t, stubs, logs, []string{"true"})
	if err == nil {
		t.Fatalf("wayland_session.sh succeeded after wireplumber exited during startup\n%s", out)
	}
	for _, want := range []string{"wireplumber exited", "Failed to connect to PipeWire"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}
