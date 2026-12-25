package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// WirePlumber exits for good when PipeWire is not listening yet, and every
// screenshot of that session then times out. wayland_session.sh must hold it
// back until PipeWire's socket exists, however slowly PipeWire starts.
func TestWaylandSessionStartsWirePlumberAfterPipeWire(t *testing.T) {
	script, err := filepath.Abs("wayland_session.sh")
	if err != nil {
		t.Fatal(err)
	}
	stubs, logs := t.TempDir(), t.TempDir()
	const openSocket = `exec python3 -c '
import os, socket, sys, time
s = socket.socket(socket.AF_UNIX)
s.bind(os.path.join(os.environ["XDG_RUNTIME_DIR"], sys.argv[1]))
s.listen()
time.sleep(60)
' `
	// Mutter opens its socket last, so the session command below cannot run
	// before the wireplumber stub has written its verdict.
	for name, body := range map[string]string{
		"pipewire":    "sleep 1\n" + openSocket + "pipewire-0\n",
		"wireplumber": `[ -S "$XDG_RUNTIME_DIR/pipewire-0" ] && echo connected || echo "Failed to connect to PipeWire"` + "\n",
		"mutter":      "sleep 2\n" + openSocket + "wayland-0\n",
	} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("bash", script, "true")
	cmd.Env = append(os.Environ(),
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"XDG_RUNTIME_DIR="+t.TempDir(),
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent-chairlift-test",
		"CHAIRLIFT_WAYLAND_LOG_DIR="+logs,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wayland_session.sh failed: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(logs, "wireplumber.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "connected" {
		t.Fatalf("wireplumber started before PipeWire was listening: %q", got)
	}
}
