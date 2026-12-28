"""Turn a crash of the application under test into a readable report.

GTK code runs inside the Go process, so a fault in a native library is caught
by Go's signal handler. Go prints its own goroutines, which say nothing about
the C frames, and `exit 2` leaves no core file. launch_environment asks Go to
abort instead (GOTRACEBACK=crash), allow_core lets the kernel write the core
file, and native_backtrace reads it with elfutils' eu-stack, which the Dakota
image ships (it has no gdb).

By the time the process aborts, the faulting thread is deep in Go's signal
handler on a separate stack that eu-stack may not unwind past. Go printed the
registers of the original fault, though, and makes the faulting thread the one
that aborts, which the kernel writes first. So the printed registers are put
back into that thread's record before eu-stack reads the core file.

The kernel only writes a file here when kernel.core_pattern names one. That
setting belongs to the host, not the container, so CI sets it before the
suite; without it the report says so and carries only Go's dump.
"""

import glob
import os
import re
import resource
import signal
import struct
import subprocess

BACKTRACE_FILE = "native-backtrace.txt"
CORE_PATTERN = "/proc/sys/kernel/core_pattern"
STACK_TIMEOUT = 120.0

# after_scenario prints both in place of the last 8000 characters of the log.
# Together they stay below that, because atspiSystemOutputLimit in
# atspi_behave_test.go is sized for it.
EXCERPT_LIMIT = 3000
THREAD_LIMIT = 4500

FATAL_LINE = re.compile(r"^(SIG[A-Z]+: |fatal error: |panic: )", re.MULTILINE)

# struct elf_prstatus on x86-64: pr_pid, then the start of pr_reg, whose
# 8-byte slots are struct user_regs_struct.
EM_X86_64 = 62
PT_NOTE = 4
NT_PRSTATUS = 1
PR_PID_OFFSET = 32
PR_REG_OFFSET = 112
REGISTER_SLOTS = {
    "r15": 0, "r14": 1, "r13": 2, "r12": 3, "rbp": 4, "rbx": 5, "r11": 6, "r10": 7,
    "r9": 8, "r8": 9, "rax": 10, "rcx": 11, "rdx": 12, "rsi": 13, "rdi": 14,
    "rip": 16, "rflags": 18, "rsp": 19,
}


def launch_environment(env):
    """Make a fatal signal in the Go process end in a core dump."""
    env.setdefault("GOTRACEBACK", "crash")


def allow_core(pid):
    """Raise pid's core size limit as far as this user may."""
    _, hard = resource.prlimit(pid, resource.RLIMIT_CORE)
    resource.prlimit(pid, resource.RLIMIT_CORE, (hard, hard))


def describe_exit(returncode):
    if returncode >= 0:
        return f"exited with status {returncode}"
    try:
        return f"was killed by {signal.Signals(-returncode).name}"
    except ValueError:
        return f"was killed by signal {-returncode}"


def fatal_excerpt(log, limit=EXCERPT_LIMIT):
    """The log around the first fatal error, or its end when there is none.

    Go's goroutine dump follows the cause and is far longer than any tail, so
    the end of the log is the one part that never explains a crash.
    """
    match = FATAL_LINE.search(log)
    if match is None:
        return log[-limit:]
    # Half for what led up to it: GLib's critical message comes first.
    start = max(0, match.start() - limit // 2)
    return log[start:start + limit]


def fault_registers(log):
    """The registers Go printed for the thread that faulted first."""
    match = FATAL_LINE.search(log)
    if match is None:
        return {}
    registers = {}
    for line in log[match.start():].splitlines():
        found = re.match(r"^(r[a-z0-9]+)\s+0x([0-9a-f]+)$", line.strip())
        if found and found.group(1) in REGISTER_SLOTS:
            registers[found.group(1)] = int(found.group(2), 16)
        elif registers:
            break  # other threads' registers follow after this block
    return registers if len(registers) == len(REGISTER_SLOTS) else {}


def restore_fault(core, registers):
    """Put registers into core's first thread; return that thread's ID.

    Returns None, leaving the file alone, for a core file this does not
    understand. Empty registers only look the thread up.
    """
    with open(core, "r+b") as handle:
        header = handle.read(64)
        if len(header) < 64 or header[:6] != b"\x7fELF\x02\x01":
            return None
        if struct.unpack_from("<H", header, 18)[0] != EM_X86_64:
            return None
        table = struct.unpack_from("<Q", header, 32)[0]
        entry_size, entries = struct.unpack_from("<HH", header, 54)
        for index in range(entries):
            handle.seek(table + index * entry_size)
            entry = handle.read(56)
            if len(entry) < 56:
                return None
            if struct.unpack_from("<I", entry)[0] != PT_NOTE:
                continue
            offset = struct.unpack_from("<Q", entry, 8)[0]
            end = offset + struct.unpack_from("<Q", entry, 32)[0]
            while offset + 12 <= end:
                handle.seek(offset)
                note = handle.read(12)
                if len(note) < 12:
                    return None
                name_size, size, kind = struct.unpack("<III", note)
                body = offset + 12 + (name_size + 3 & ~3)
                if kind == NT_PRSTATUS:
                    handle.seek(body + PR_PID_OFFSET)
                    pid = struct.unpack("<i", handle.read(4))[0]
                    for name, value in registers.items():
                        handle.seek(body + PR_REG_OFFSET + 8 * REGISTER_SLOTS[name])
                        handle.write(struct.pack("<Q", value))
                    return pid
                offset = body + (size + 3 & ~3)
    return None


def thread_section(stacks, tid):
    """One thread's frames out of eu-stack's output, or all of it."""
    match = re.search(rf"^TID {tid}:\n(?:(?!TID ).*\n?)*", stacks, re.MULTILINE)
    return match.group(0) if match else stacks


def core_files(directory):
    return sorted(glob.glob(os.path.join(directory, "core")) + glob.glob(os.path.join(directory, "core.*")))


def core_pattern():
    try:
        with open(CORE_PATTERN, "r", encoding="utf-8") as handle:
            return handle.read().strip()
    except OSError as error:
        return f"unreadable ({error})"


def native_backtrace(directory, pid, binary, log):
    """The faulting thread's C frames, read from the core file in directory.

    Every thread's frames are kept in BACKTRACE_FILE. The core files are
    deleted: one holds the whole process image, too large to upload. Every
    failure is returned as text, never raised, so it cannot hide the crash.
    """
    cores = core_files(directory)
    try:
        candidates = [path for path in cores if os.path.basename(path) in ("core", f"core.{pid}")]
        if not candidates:
            return (
                f"no native backtrace: no core file; kernel.core_pattern is {core_pattern()!r}. "
                "Set it on the host with: sudo sysctl -w kernel.core_pattern=core.%p"
            )
        core = candidates[-1]
        registers = fault_registers(log)
        tid = restore_fault(core, registers)
        # -m and -b give each frame's library, build ID and offset, which name
        # the function later when the image carries no symbol for it.
        result = subprocess.run(
            ["eu-stack", "-m", "-b", "--core", core, "--executable", binary],
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            errors="replace",
            timeout=STACK_TIMEOUT,
            check=False,
        )
        with open(os.path.join(directory, BACKTRACE_FILE), "w", encoding="utf-8") as handle:
            handle.write(result.stdout)
        # Threads parked in Go code have no frames eu-stack can read, so a
        # non-zero status alone does not mean the faulting thread is missing.
        if not result.stdout.strip():
            return f"no native backtrace: eu-stack exited with status {result.returncode} and no output"
        note = "" if registers else "(Go printed no registers; frames start in its signal handler)\n"
        return note + thread_section(result.stdout, tid)[:THREAD_LIMIT]
    except (OSError, ValueError, struct.error, subprocess.SubprocessError) as error:
        return f"no native backtrace: {error!r}"
    finally:
        for path in cores:
            try:
                os.unlink(path)
            except OSError:
                pass


def report(directory, pid, returncode, binary, log):
    return (
        f"\n--- ChairLift crashed: it {describe_exit(returncode)} ({directory}) ---\n"
        f"{fatal_excerpt(log)}\n"
        f"--- native backtrace of the faulting thread (all threads: {BACKTRACE_FILE}) ---\n"
        f"{native_backtrace(directory, pid, binary, log)}\n"
    )
