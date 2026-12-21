package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// screenshot() must retry a capture whose gst-launch-1.0 exits non-zero
// (subprocess.CalledProcessError), not only one that hangs.
func TestScreenshotRetriesACaptureThatExitsNonZero(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3 not found: %v", err)
	}
	lib, err := filepath.Abs(filepath.Join("features", "lib"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import subprocess, sys
sys.path.insert(0, sys.argv[1])
import wayland_remote as w
calls = []
def fake(path, timeout):
    calls.append(timeout)
    if len(calls) == 1:
        raise subprocess.CalledProcessError(1, ["gst-launch-1.0"])
w._screenshot_once = fake
w.screenshot("/nonexistent-chairlift-test/shot.png", timeout=20, attempts=3)
print("attempts=%d" % len(calls))
`
	out, err := exec.Command(python, "-c", script, lib).CombinedOutput()
	if err != nil {
		t.Fatalf("screenshot did not retry a capture that exited non-zero: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if got := lines[len(lines)-1]; got != "attempts=2" {
		t.Fatalf("last output line %q, want %q (full output:\n%s)", got, "attempts=2", out)
	}
}
