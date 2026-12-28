"""behave hooks: launch a fresh ChairLift per scenario and tear it down.

run_atspi.sh provides the private headless Mutter session and the private D-Bus
session this process runs in. Each scenario gets its own application process
with its own HOME, XDG_RUNTIME_DIR, configuration fixture and action journal,
so a scenario cannot leak state into the next one.

Scenario tags select fixtures:

    @config.<name>   Load features/fixtures/config/<name>.yml as the
                     configuration (default: everything). The file is written
                     as config.dev.yml beside a staged copy of the binary,
                     the first relative candidate config.Load searches.
    @env.KEY=VALUE   Override one launch environment variable, e.g.
                     @env.CHAIRLIFT_GPU_VENDORS=0x8086 for an Intel-only host.
    @stub.<name>     Run a prelaunch stub from fixtures/stubs.py against the
                     scenario before ChairLift starts (fake executables on
                     PATH, pre-seeded files in HOME).
    @no-app          Do not launch ChairLift for this scenario.
    @args.<flag>     Pass one extra command-line option at launch, e.g.
                     @args.--setup to open the setup assistant the way a
                     first run or `chairlift --setup` does. Repeatable.
    @known_issue.<N> A confirmed defect tracked by issue N. Skipped unless
                     CHAIRLIFT_ATSPI_KNOWN_ISSUES=1, so the scenario stays
                     written and runnable while the fix is outstanding.

The application always runs with --dry-run; @args adds to that, never
replaces it.
"""

import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "lib"))
sys.path.insert(0, os.path.join(HERE, "fixtures"))

import chairlift_atspi as atspi  # noqa: E402
import crash_report  # noqa: E402
import stubs  # noqa: E402

READY_MARKERS = (
    "Running in dry-run mode",
    "ChairLift activated",
    "app: window presented",
)
STARTUP_TIMEOUT = 60.0
SHUTDOWN_TIMEOUT = 15.0
DEFAULT_CONFIG = "everything"
CLOSED_PROXY = "http://127.0.0.1:9"

# The display-side stubs the chairlift_e2e build honors
# (internal/app/imageinfo_override_e2e.go), set so every Bluefin-family row
# renders on a runner that is not a Bluefin system. Scenarios override one
# with @env.KEY=VALUE.
DEFAULT_IMAGE_INFO = {
    "image-name": "dakota",
    "image-tag": "stable",
    "image-ref": "ostree-image-signed:docker://ghcr.io/projectbluefin/dakota",
    "image-vendor": "projectbluefin",
    "image-flavor": "main",
}
DEFAULT_STUBS = {
    "CHAIRLIFT_AUTO_UPDATES": "enabled,active",
    "CHAIRLIFT_GPU_VENDORS": "0x8086,0x10de",
    "CHAIRLIFT_OEM_HARDWARE": "none",
    "CHAIRLIFT_CAPABILITIES": "image-descriptor,flatpak,brew,podman,bootc-stage,oem-hardware",
}


def slug(value):
    return re.sub(r"[^A-Za-z0-9]+", "-", value).strip("-").lower()[:80] or "scenario"


def before_all(context):
    context.app_binary = os.environ["CHAIRLIFT_ATSPI_APP"]
    context.out_dir = os.environ["CHAIRLIFT_ATSPI_OUT"]
    context.fixtures_dir = os.path.join(HERE, "fixtures")
    context.navigation = json.loads(os.environ.get("CHAIRLIFT_NAVIGATION", "[]"))
    context.shortcuts = json.loads(os.environ.get("CHAIRLIFT_SHORTCUTS", "[]"))
    context.expected_app_name = os.environ.get("CHAIRLIFT_APP_NAME", "Control Center")
    context.staged = {}
    for trusted in ("/etc/chairlift/config.yml", "/usr/share/chairlift/config.yml"):
        if os.path.exists(trusted):
            raise RuntimeError(
                f"{trusted} exists and outranks every configuration fixture; run the "
                "suite on a host or container without it (see docs/skills/gtk-headless-testing)"
            )


def staged_binary(context, config_name):
    """A copy of the binary beside the chosen configuration fixture.

    One copy per fixture, reused across scenarios. A copy rather than the
    build directory itself, because the walkthrough writes its own
    config.dev.yml beside build/e2e/chairlift and suites must not depend on
    which ran first.
    """
    if config_name in context.staged:
        return context.staged[config_name]
    source = os.path.join(context.fixtures_dir, "config", f"{config_name}.yml")
    if not os.path.exists(source):
        raise RuntimeError(f"unknown configuration fixture @config.{config_name}: {source}")
    directory = os.path.join(context.out_dir, "bin", config_name)
    os.makedirs(directory, exist_ok=True)
    binary = os.path.join(directory, "chairlift")
    shutil.copy2(context.app_binary, binary)
    shutil.copy2(source, os.path.join(directory, "config.dev.yml"))
    context.staged[config_name] = (binary, os.path.join(directory, "config.dev.yml"))
    return context.staged[config_name]


def parse_tags(tags):
    config_name = DEFAULT_CONFIG
    env = {}
    stub_names = []
    args = []
    launch = True
    for tag in tags:
        if tag.startswith("config."):
            config_name = tag[len("config."):]
        elif tag.startswith("env.") and "=" in tag:
            key, value = tag[len("env."):].split("=", 1)
            env[key] = value
        elif tag.startswith("stub."):
            stub_names.append(tag[len("stub."):])
        elif tag.startswith("args."):
            args.append(tag[len("args."):])
        elif tag == "no-app":
            launch = False
    return config_name, env, stub_names, args, launch


def before_scenario(context, scenario):
    worker_count = int(context.config.userdata.get("chairlift_worker_count", "1"))
    worker_index = int(context.config.userdata.get("chairlift_worker_index", "0"))
    seen = context.config.userdata.get("chairlift_seen_index", 0)
    context.config.userdata["chairlift_seen_index"] = seen + 1
    if worker_count > 1 and (seen % worker_count) != worker_index:
        scenario.skip("assigned to another worker")
        context.app_process = None
        context.app = None
        return

    # behave's effective_tags is a set, so stubs that refine one another were
    # applied in no fixed order. Build the list from the ordered tag lists
    # instead: feature, rule, then the scenario's own (which includes an
    # outline's Examples tags), so a scenario's own @config/@env/@stub wins.
    tags = []
    rule = getattr(scenario, "rule", None)
    for source in (scenario.feature.tags, getattr(rule, "tags", None) or [], scenario.tags):
        for tag in source:
            if tag not in tags:
                tags.append(tag)
    tags += sorted(t for t in scenario.effective_tags if t not in tags)
    known = [t for t in tags if t.startswith("known_issue.")]
    if known and not os.environ.get("CHAIRLIFT_ATSPI_KNOWN_ISSUES"):
        issues = ", ".join("#" + t.split(".", 1)[1] for t in known)
        scenario.skip(f"known issue {issues}; set CHAIRLIFT_ATSPI_KNOWN_ISSUES=1 to run it")
        context.app_process = None
        context.app = None
        return
    config_name, overrides, stub_names, args, launch = parse_tags(tags)
    context.launch_args = args

    # behave discards attributes set during a scenario when it ends, so the
    # counter lives on the run-wide userdata instead.
    index = context.config.userdata.get("chairlift_scenario_index", 0) + 1
    context.config.userdata["chairlift_scenario_index"] = index
    context.scenario_dir = os.path.join(context.out_dir, "scenarios", f"{index:03d}-{slug(scenario.name)}")
    home = os.path.join(context.scenario_dir, "home")
    runtime = os.path.join(context.scenario_dir, "runtime")
    stub_bin = os.path.join(context.scenario_dir, "bin")
    for directory in (home, runtime, stub_bin):
        os.makedirs(directory, exist_ok=True)
    os.chmod(runtime, 0o700)

    image_info = os.path.join(context.scenario_dir, "image-info.json")
    with open(image_info, "w", encoding="utf-8") as handle:
        json.dump(DEFAULT_IMAGE_INFO, handle)

    env = dict(os.environ)
    env.update(DEFAULT_STUBS)
    env.update(
        {
            "HOME": home,
            "XDG_RUNTIME_DIR": runtime,
            "XDG_CONFIG_HOME": os.path.join(home, ".config"),
            "XDG_DATA_HOME": os.path.join(home, ".local", "share"),
            "XDG_CACHE_HOME": os.path.join(home, ".cache"),
            "CHAIRLIFT_IMAGE_INFO": image_info,
            "CHAIRLIFT_ACTION_JOURNAL": os.path.join(context.scenario_dir, "journal.jsonl"),
            "PATH": stub_bin + os.pathsep + env.get("PATH", ""),
        }
    )
    # No scenario reaches the internet: every proxy-aware client (Go's
    # net/http, curl under brew) is pointed at a closed loopback port, while
    # loopback stubs stay reachable. A scenario that needs a remote answers
    # it with a loopback stub.
    for key in ("HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "all_proxy"):
        env[key] = CLOSED_PROXY
    env["NO_PROXY"] = env["no_proxy"] = "localhost,127.0.0.1,::1"
    crash_report.launch_environment(env)
    env.update(overrides)
    context.launch_env = env
    context.stub_bin = stub_bin
    context.home = home
    context.journal_path = env["CHAIRLIFT_ACTION_JOURNAL"]
    context.app_process = None
    context.app = None

    # Every scenario gets an inert brew first on PATH, so neither the
    # runner's Homebrew nor a developer's (reachable through the fallback path
    # internal/homebrew.ExecutablePath checks) leaks inventory into a run. A
    # @stub that needs brew behaviour overwrites it.
    stubs.default_brew(context)
    for stub_name in stub_names:
        stubs.apply(stub_name, context)

    if not launch:
        return

    binary, config_path = staged_binary(context, config_name)
    context.config_path = config_path
    launch_app(context, binary)


def launch_app(context, binary):
    context.current_binary = binary
    context.log_path = os.path.join(context.scenario_dir, "chairlift.log")
    log = open(context.log_path, "wb")
    context.app_process = subprocess.Popen(
        [binary, "--dry-run", *getattr(context, "launch_args", [])],
        cwd=context.scenario_dir,
        env=context.launch_env,
        stdout=log,
        stderr=subprocess.STDOUT,
        # Its own process group, so teardown reaches the Homebrew readers
        # startup spawns without signalling behave.
        start_new_session=True,
    )
    log.close()
    try:
        crash_report.allow_core(context.app_process.pid)
    except OSError as error:  # already gone; the loop below reports the exit
        sys.stdout.write(f"core dumps not enabled: {error}\n")

    deadline = time.monotonic() + STARTUP_TIMEOUT
    while True:
        output = read_log(context)
        if all(marker in output for marker in READY_MARKERS):
            break
        if context.app_process.poll() is not None:
            raise RuntimeError(f"ChairLift exited before becoming ready:\n{output}")
        if time.monotonic() > deadline:
            raise RuntimeError(f"ChairLift did not become ready in {STARTUP_TIMEOUT}s:\n{output}")
        time.sleep(0.02)

    # Load from the fixture, or the scenario is testing some other file.
    expected = f"Loaded config from {context.config_path}"
    failed_closed = "CONFIGURATION ERROR" in output and context.config_path in output
    if expected not in output and not failed_closed:
        raise RuntimeError(f"ChairLift did not load {context.config_path}:\n{output}")

    # Presenting the window and registering its widgets on the accessibility
    # bus are separate events. Explicit setup hides the sidebar, so require
    # its Welcome screen and the complete wizard footer instead.
    context.app = await_running(context, lambda wait: atspi.find_application(timeout=wait))
    if {"--first-run", "--setup"}.intersection(getattr(context, "launch_args", [])):
        def setup_ready():
            root = atspi.page_root(context.app)
            texts = atspi.all_text_under(root)
            return (
                "Welcome to" in texts
                and all(
                    atspi.find_all(root, lambda node: atspi.is_button(node, label))
                    for label in ("Dismiss Setup", "Back", "Next")
                )
            )

        if not await_running(context, lambda wait: atspi.poll(setup_ready, timeout=wait)):
            raise RuntimeError("the main window never published its setup content and footer")
    elif not await_running(
        context, lambda wait: atspi.poll(lambda: atspi.sidebar_rows(context.app), timeout=wait)
    ):
        raise RuntimeError("the main window never published its navigation sidebar")
    focus_in_gnome_shell(context)


def await_running(context, lookup):
    """lookup(wait)'s first truthy result, while the application still runs.

    lookup is retried in short waits until STARTUP_TIMEOUT. An application
    that crashed never reaches the bus, so its exit ends the wait at once and
    is what gets reported, not the missing accessibility tree.
    """
    deadline = time.monotonic() + STARTUP_TIMEOUT
    while True:
        remaining = deadline - time.monotonic()
        result = failure = None
        try:
            result = lookup(max(0.0, min(1.0, remaining)))
        except atspi.TreeError as error:
            failure = error
        returncode = context.app_process.poll()
        if returncode is not None:
            raise RuntimeError(
                f"ChairLift {crash_report.describe_exit(returncode)} right after its window opened; "
                "its log follows"
            )
        if result:
            return result
        if remaining <= 0:
            if failure is not None:
                raise failure
            return result


SHELL_AVAILABLE = None


def shell_eval(script):
    """Run script in GNOME Shell; None when no Shell owns the session bus."""
    global SHELL_AVAILABLE
    if SHELL_AVAILABLE is False:
        return None
    result = subprocess.run(
        [
            "gdbus", "call", "--session",
            "--dest", "org.gnome.Shell",
            "--object-path", "/org/gnome/Shell",
            "--method", "org.gnome.Shell.Eval", script,
        ],
        capture_output=True,
        text=True,
        timeout=10,
        check=False,
    )
    if result.returncode != 0 and "ServiceUnknown" in result.stderr:
        # In headless Mutter without GNOME Shell, cache ServiceUnknown
        # if the session is not GNOME (XDG_CURRENT_DESKTOP is a colon-separated list).
        desktops = os.environ.get("XDG_CURRENT_DESKTOP", "").split(":")
        if "GNOME" not in desktops:
            SHELL_AVAILABLE = False
        return None
    SHELL_AVAILABLE = True
    return result.stdout


def focus_in_gnome_shell(context):
    """Give the new window keyboard focus when it runs in a GNOME session.

    In a GNOME Shell session (the lab's run-chairlift-wayland-tests lane),
    Mutter's focus-stealing prevention leaves a window mapped without an
    activation token unfocused once the session has seen input, so every
    key the suite sends reaches no window. Activate it the way a click on it
    would; the lane runs Shell with --unsafe-mode, which Shell.Eval needs.
    The bare headless Mutter run_atspi.sh starts has no Shell on the bus and
    needs none of this.
    """
    script = (
        "let w = global.get_window_actors().map(a => a.meta_window)"
        f".find(m => m.get_pid() === {context.app_process.pid});"
        " if (w) Main.activateWindow(w);"
        " !!w && global.display.focus_window === w"
    )
    if shell_eval(script) is None:
        return
    if not atspi.poll(lambda: "(true, 'true')" in (shell_eval(script) or ""), timeout=STARTUP_TIMEOUT, interval=0.5):
        raise RuntimeError("GNOME Shell never gave the ChairLift window keyboard focus")


def read_log(context):
    try:
        with open(context.log_path, "r", encoding="utf-8", errors="replace") as handle:
            return handle.read()
    except OSError:
        return ""


def _scenario_failed(scenario):
    """Return True for both assertion failures and uncaught step/hook errors.

    behave 1.3 reports uncaught exceptions as Status.error (distinct from
    Status.failed), so checking only == "failed" skipped diagnostics and
    chairlift.log output on errored scenarios.
    """
    status = getattr(scenario, "status", None)
    has_failed = getattr(status, "has_failed", None)
    if callable(has_failed):
        return bool(has_failed())
    name = getattr(status, "name", status)
    return name in ("failed", "error", "hook_error", "cleanup_error")


def after_scenario(context, scenario):
    if not hasattr(context, "journal_path"):
        return
    failed = _scenario_failed(scenario)
    if failed and context.app is not None:
        capture_failure(context)
    # Read before stop_app, which ends an application that is still running.
    process = getattr(context, "app_process", None)
    returncode = process.poll() if process is not None else None
    stop_app(context)
    if returncode is None and process is not None:
        # A crash can also finish during teardown; SIGTERM and SIGKILL are stop_app's own.
        ended = process.poll()
        if ended not in (None, -signal.SIGTERM, -signal.SIGKILL):
            returncode = ended
    if returncode and (failed or returncode < 0):
        # The log ends in Go's goroutine dump, so its tail would hide the cause.
        sys.stdout.write(
            crash_report.report(
                context.scenario_dir, process.pid, returncode, context.current_binary, read_log(context)
            )
        )
    elif failed:
        # behave prints the step traceback; the log is what explains it.
        sys.stdout.write(f"\n--- chairlift.log ({context.scenario_dir}) ---\n")
        sys.stdout.write(read_log(context)[-8000:])
        sys.stdout.write("\n")


def capture_failure(context):
    try:
        with open(os.path.join(context.scenario_dir, "tree.txt"), "w", encoding="utf-8") as handle:
            atspi.dump(context.app, handle)
    except Exception as error:  # a failed dump must not mask the real failure
        sys.stdout.write(f"accessibility tree dump failed: {error}\n")
    try:
        import wayland_remote

        wayland_remote.screenshot(os.path.join(context.scenario_dir, "screen.png"))
    except Exception as error:  # a failed capture must not mask the real failure
        sys.stdout.write(f"screenshot failed: {error}\n")


def stop_app(context):
    process = getattr(context, "app_process", None)
    if process is None:
        return
    if process.poll() is None:
        try:
            # SIGTERM first: ChairLift quits on the main thread and exits
            # normally, which is what flushes GOCOVERDIR counters.
            os.killpg(process.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            process.wait(timeout=SHUTDOWN_TIMEOUT)
        except subprocess.TimeoutExpired:
            pass
    try:
        os.killpg(process.pid, signal.SIGKILL)
    except (ProcessLookupError, PermissionError):
        pass
    try:
        process.wait(timeout=SHUTDOWN_TIMEOUT)
    except subprocess.TimeoutExpired:
        pass
    # The Homebrew runner starts its readers in new process groups, so the
    # group kill above misses them. Every descendant inherits this
    # scenario's unique journal path, which identifies them without touching
    # anything else in the session.
    kill_scenario_processes(context.journal_path)
    context.app_process = None
    context.app = None


def kill_scenario_processes(journal_path):
    marker = f"CHAIRLIFT_ACTION_JOURNAL={journal_path}".encode()
    own = os.getpid()
    try:
        entries = os.listdir("/proc")
    except OSError:
        return
    for entry in entries:
        if not entry.isdigit():
            continue
        pid = int(entry)
        if pid == own:
            continue
        try:
            with open(f"/proc/{entry}/environ", "rb") as handle:
                env_data = handle.read()
            if marker not in env_data.split(b"\0"):
                continue
            os.kill(pid, signal.SIGKILL)
        except (OSError, ProcessLookupError):
            continue
