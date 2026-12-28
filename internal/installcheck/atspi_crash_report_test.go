package installcheck

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestATSPICrashReport checks, without a display or a real core file, how the
// AT-SPI suite reports an application that crashes: the wait for the
// accessibility bus ends at once, the log excerpt holds the cause rather than
// the end of Go's goroutine dump, and the registers Go printed for the fault
// (not those of a later thread) reach the core file's first thread.
// TestATSPICrashReportNamesTheNativeFrame in test/e2e covers a real crash.
func TestATSPICrashReport(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed; skipping crash report check")
	}

	featuresDir := filepath.Join(RepoRoot(), "test", "e2e", "features")
	script := `
import io, os, struct, sys, tempfile, time, types

fake_atspi = types.ModuleType("chairlift_atspi")
class TreeError(AssertionError):
    pass
fake_atspi.TreeError = TreeError
sys.modules["chairlift_atspi"] = fake_atspi
sys.modules["stubs"] = types.ModuleType("stubs")
sys.path.insert(0, sys.argv[1])
import environment
import crash_report

NAMES = ["rax", "rbx", "rcx", "rdx", "rdi", "rsi", "rbp", "rsp",
         "r8", "r9", "r10", "r11", "r12", "r13", "r14", "r15", "rip", "rflags"]
def block(base):
    lines = ["%-6s 0x%x" % (name, base + i) for i, name in enumerate(NAMES)]
    return "\n".join(lines + ["cs     0x33", "fs     0x0", "gs     0x0"]) + "\n"
LOG = (
    "app: window presented\n"
    "GLib-GObject-CRITICAL **: object_ref: assertion failed\n"
    "SIGSEGV: segmentation violation\nPC=0x1010 m=8 sigcode=1 addr=0x50\n\n"
    + "goroutine 2 [select]:\n" * 2000
    + "\n" + block(0x1000) + "\n-----\n\nSIGQUIT: quit\n" + block(0x9000)
)

# The excerpt keeps what led up to the fault, which the log's tail loses.
excerpt = crash_report.fatal_excerpt(LOG)
assert "GLib-GObject-CRITICAL" in excerpt and "SIGSEGV" in excerpt, excerpt
assert len(excerpt) <= crash_report.EXCERPT_LIMIT
assert "SIGSEGV" not in LOG[-8000:]

registers = crash_report.fault_registers(LOG)
assert registers == {name: 0x1000 + i for i, name in enumerate(NAMES)}, registers
assert crash_report.fault_registers("no crash here") == {}

def note(kind, body):
    return struct.pack("<III", 5, len(body), kind) + b"CORE\0\0\0\0" + body + b"\0" * (-len(body) % 4)
def prstatus(pid):
    body = bytearray(336)
    struct.pack_into("<i", body, 32, pid)
    return bytes(body)
def write_core(path):
    notes = note(3, b"x" * 13) + note(1, prstatus(77)) + note(1, prstatus(78))
    header = bytearray(64)
    header[:6] = b"\x7fELF\x02\x01"
    struct.pack_into("<HH", header, 16, 4, 62)
    struct.pack_into("<Q", header, 32, 64)
    struct.pack_into("<HH", header, 54, 56, 2)
    load = struct.pack("<IIQQQQQQ", 1, 0, 0, 0, 0, 0, 0, 0)
    entry = struct.pack("<IIQQQQQQ", 4, 0, 176, 0, 0, len(notes), 0, 0)
    with open(path, "wb") as handle:
        handle.write(bytes(header) + load + entry + notes)

with tempfile.TemporaryDirectory() as tmp:
    core = os.path.join(tmp, "core.42")
    write_core(core)
    before = open(core, "rb").read()
    assert crash_report.restore_fault(core, registers) == 77
    after = open(core, "rb").read()
    first = after.index(struct.pack("<i", 77)) - 32
    second = after.index(struct.pack("<i", 78)) - 32
    slots = struct.unpack_from("<27Q", after, first + 112)
    assert slots[16] == registers["rip"] and slots[19] == registers["rsp"], slots
    assert slots[4] == registers["rbp"] and slots[14] == registers["rdi"], slots
    assert after[second:] == before[second:], "another thread's record changed"

    # A stand-in eu-stack: the report prints only the faulting thread.
    tools = os.path.join(tmp, "tools")
    os.mkdir(tools)
    with open(os.path.join(tools, "eu-stack"), "w") as handle:
        handle.write("#!/bin/sh\nprintf 'PID 42 - core\\nTID 77:\\n#0 0x1 faulty\\nTID 78:\\n#0 0x2 idle\\n'\nexit 1\n")
    os.chmod(os.path.join(tools, "eu-stack"), 0o755)
    path = os.environ["PATH"]
    os.environ["PATH"] = tools + os.pathsep + path
    log_path = os.path.join(tmp, "chairlift.log")
    with open(log_path, "w") as handle:
        handle.write(LOG)
    context = types.SimpleNamespace(
        journal_path=os.path.join(tmp, "journal.jsonl"), app=None, scenario_dir=tmp, log_path=log_path,
        current_binary="/nonexistent", app_process=types.SimpleNamespace(pid=42, poll=lambda: -6),
    )
    environment.stop_app = lambda ctx: None
    old, sys.stdout = sys.stdout, io.StringIO()
    try:
        environment.after_scenario(context, types.SimpleNamespace(status="hook_error"))
        printed = sys.stdout.getvalue()
        sys.stdout = io.StringIO()
        environment.after_scenario(context, types.SimpleNamespace(status="hook_error"))
        without_core = sys.stdout.getvalue()
    finally:
        sys.stdout = old

    # A crash that only finishes while stop_app runs is reported too, whether
    # the scenario passed or not; stop_app's own signals and a clean exit are not.
    def torn_down(status, ending):
        write_core(core)
        ended = []
        context.app_process = types.SimpleNamespace(pid=42, poll=lambda: ended[0] if ended else None)
        environment.stop_app = lambda ctx: ended.append(ending)
        old, sys.stdout = sys.stdout, io.StringIO()
        try:
            environment.after_scenario(context, types.SimpleNamespace(status=status))
            return sys.stdout.getvalue()
        finally:
            sys.stdout = old
    for status in ("passed", "failed"):
        late = torn_down(status, -6)
        assert "killed by SIGABRT" in late and "faulty" in late, (status, late)
        assert not os.path.exists(core), "the core file was left behind after a late crash"
    for ending in (0, -15, -9):
        assert torn_down("passed", ending) == "", ending
        assert "crashed" not in torn_down("failed", ending), ending
    os.unlink(core)

    os.environ["PATH"] = path
    assert "killed by SIGABRT" in printed and "GLib-GObject-CRITICAL" in printed, printed
    assert "faulty" in printed and "idle" not in printed, printed
    assert len(printed) < 8000 + 500, len(printed)
    assert "idle" in open(os.path.join(tmp, crash_report.BACKTRACE_FILE)).read()
    assert not os.path.exists(core), "the core file was left behind"
    assert "no core file" in without_core and "kernel.core_pattern" in without_core, without_core

# A crash ends the wait for the accessibility bus instead of outlasting it.
def missing(wait):
    raise TreeError("no ChairLift application on the accessibility bus")
crashed = types.SimpleNamespace(app_process=types.SimpleNamespace(poll=lambda: -6))
running = types.SimpleNamespace(app_process=types.SimpleNamespace(poll=lambda: None))
started = time.monotonic()
try:
    environment.await_running(crashed, missing)
    raise SystemExit("a crashed application was not reported")
except RuntimeError as error:
    assert "SIGABRT" in str(error), error
assert time.monotonic() - started < 5
assert environment.await_running(running, lambda wait: "app") == "app"
environment.STARTUP_TIMEOUT = 0
try:
    environment.await_running(running, missing)
    raise SystemExit("a missing application was not reported")
except TreeError:
    pass
assert environment.await_running(running, lambda wait: False) is False
`
	out, err := exec.Command(python, "-c", script, featuresDir).CombinedOutput()
	if err != nil {
		t.Fatalf("crash report check failed: %v\n%s", err, out)
	}
}
