package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// requireCoreEnv makes a host that writes no core files a failure instead of
// a skip. CI sets it together with kernel.core_pattern.
const requireCoreEnv = "CHAIRLIFT_REQUIRE_CORE"

// TestATSPICrashReportNamesTheNativeFrame crashes a small program inside a
// libc function and checks that the suite's crash report names that function.
// It is the only proof that the kernel, eu-stack and the register repair in
// features/lib/crash_report.py work together in the Dakota image.
func TestATSPICrashReportNamesTheNativeFrame(t *testing.T) {
	pattern, err := os.ReadFile("/proc/sys/kernel/core_pattern")
	if err != nil || !strings.HasPrefix(string(pattern), "core") {
		message := "kernel.core_pattern writes no core file here; run: sudo sysctl -w kernel.core_pattern=core.%p"
		if os.Getenv(requireCoreEnv) != "" {
			t.Fatal(message)
		}
		t.Skip(message)
	}
	requireCommand(t, "eu-stack")
	python := requireCommand(t, "python3")

	dir := t.TempDir()
	binary := filepath.Join(dir, "nativecrash")
	build := exec.Command("go", "build", "-o", binary, "./test/e2e/testdata/nativecrash")
	build.Dir = repoRoot(t)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build nativecrash: %v\n%s", err, out)
	}

	const script = `
import os, subprocess, sys

sys.path.insert(0, sys.argv[1])
import crash_report

directory, binary = sys.argv[2:]
env = dict(os.environ)
crash_report.launch_environment(env)
log_path = os.path.join(directory, "crash.log")
with open(log_path, "wb") as log:
    process = subprocess.Popen(
        [binary], cwd=directory, env=env, stdin=subprocess.PIPE, stdout=log, stderr=subprocess.STDOUT
    )
crash_report.allow_core(process.pid)
process.stdin.close()
returncode = process.wait(timeout=60)
with open(log_path, encoding="utf-8", errors="replace") as log:
    print(crash_report.report(directory, process.pid, returncode, binary, log.read()))
`
	lib := filepath.Join(repoRoot(t), "test", "e2e", "features", "lib")
	out, err := exec.Command(python, "-c", script, lib, dir, binary).CombinedOutput()
	if err != nil {
		t.Fatalf("crash report: %v\n%s", err, out)
	}
	report := string(out)
	t.Logf("crash report:\n%s", report)

	_, native, found := strings.Cut(report, "--- native backtrace")
	if !found || !strings.Contains(native, "puts") {
		t.Errorf("the native backtrace does not name puts, the C function that faulted")
	}
	if !strings.Contains(report, "SIGSEGV: segmentation violation") {
		t.Errorf("the report does not show the fatal signal")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "core*")); len(left) != 0 {
		t.Errorf("core files left behind: %v", left)
	}
}
