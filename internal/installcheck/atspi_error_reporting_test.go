package installcheck

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestATSPIEnvironmentCapturesDiagnosticsOnErroredScenarios pins behave 1.3's
// error status handling in test/e2e/features/environment.py: uncaught step or
// hook exceptions carry Status.error rather than Status.failed, and must still
// capture failure evidence and print chairlift.log in after_scenario.
func TestATSPIEnvironmentCapturesDiagnosticsOnErroredScenarios(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed; skipping environment.py diagnostic check")
	}

	featuresDir := filepath.Join(RepoRoot(), "test", "e2e", "features")
	script := `
import enum, io, os, sys, tempfile, types

sys.modules["chairlift_atspi"] = types.ModuleType("chairlift_atspi")
sys.modules["stubs"] = types.ModuleType("stubs")
sys.path.insert(0, sys.argv[1])
import environment

class FakeStatus(enum.Enum):
    passed = 1
    failed = 2
    error = 3
    hook_error = 4
    skipped = 5

    def has_failed(self):
        return self in (FakeStatus.failed, FakeStatus.error, FakeStatus.hook_error)

class PlainEnum(enum.Enum):
    passed = 1
    failed = 2
    error = 3

for status, want in [
    (FakeStatus.passed, False),
    (FakeStatus.skipped, False),
    (FakeStatus.failed, True),
    (FakeStatus.error, True),
    (FakeStatus.hook_error, True),
    (PlainEnum.passed, False),
    (PlainEnum.failed, True),
    (PlainEnum.error, True),
    ("passed", False),
    ("failed", True),
    ("error", True),
    ("hook_error", True),
]:
    got = environment._scenario_failed(types.SimpleNamespace(status=status))
    assert got is want, f"_scenario_failed({status!r}) = {got!r}, want {want!r}"

with tempfile.TemporaryDirectory() as tmp:
    log_path = os.path.join(tmp, "chairlift.log")
    with open(log_path, "w", encoding="utf-8") as handle:
        handle.write("chairlift diagnostic line\n")

    captured = []
    stopped = []
    environment.capture_failure = lambda ctx: captured.append(ctx.scenario_dir)
    environment.stop_app = lambda ctx: stopped.append(ctx.scenario_dir)

    buf = io.StringIO()
    old_stdout = sys.stdout
    try:
        sys.stdout = buf
        ctx = types.SimpleNamespace(
            journal_path=os.path.join(tmp, "journal.jsonl"),
            app=object(),
            scenario_dir=tmp,
            log_path=log_path,
        )
        environment.after_scenario(ctx, types.SimpleNamespace(status=FakeStatus.error))
    finally:
        sys.stdout = old_stdout

    assert captured == [tmp], f"capture_failure calls = {captured!r}"
    assert stopped == [tmp], f"stop_app calls = {stopped!r}"
    out = buf.getvalue()
    assert "chairlift.log" in out and "chairlift diagnostic line" in out, f"missing log in stdout: {out!r}"

    captured.clear()
    stopped.clear()
    buf = io.StringIO()
    try:
        sys.stdout = buf
        ctx = types.SimpleNamespace(
            journal_path=os.path.join(tmp, "journal.jsonl"),
            app=object(),
            scenario_dir=tmp,
            log_path=log_path,
        )
        environment.after_scenario(ctx, types.SimpleNamespace(status=FakeStatus.passed))
    finally:
        sys.stdout = old_stdout

    assert captured == [], f"passing scenario unexpectedly captured failure: {captured!r}"
    assert stopped == [tmp], f"passing scenario stop_app calls = {stopped!r}"
    assert buf.getvalue() == "", f"passing scenario unexpectedly printed log: {buf.getvalue()!r}"
`
	out, err := exec.Command(python, "-c", script, featuresDir).CombinedOutput()
	if err != nil {
		t.Fatalf("environment.py error-status check failed: %v\n%s", err, out)
	}
}
