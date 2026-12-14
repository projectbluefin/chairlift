"""Prelaunch stubs for the Printers group on the Features page.

Printer applications are rootless quadlets under the scenario HOME's
~/.config/containers/systemd, driven with `systemctl --user`. The group's
scenarios assert that rendering it — one row per family, each off — runs no
systemctl and writes no quadlet, so the one stub here is a
recording systemctl: without it "systemctl was never run" would hold
vacuously.
"""

import os

from stubs import stub
from stubs_agents import recorder


def quadlet_dir(context):
    return os.path.join(context.home, ".config", "containers", "systemd")


@stub("printers")
def printers(context):
    """A host whose systemctl records every call and answers nothing."""
    recorder(context, "systemctl")


@stub("printers-running")
def printers_running(context):
    """One selected family is enabled and running; default to Ghostscript.

    Its quadlet exists, systemctl answers active, and ss reports the loopback
    listener the readiness check requires (ADR-0026), so the row offers its
    working Manage button while the other families stay off (#671).
    """
    families = {
        "ghostscript": (
            "ghcr.io/projectbluefin/ghostscript-printer-app:stable",
            18010,
        ),
        "ps": ("ghcr.io/projectbluefin/ps-printer-app:stable", 18020),
        "hplip": ("ghcr.io/projectbluefin/hplip-printer-app:stable", 18030),
        "gutenprint": (
            "ghcr.io/projectbluefin/gutenprint-printer-app:stable",
            18050,
        ),
    }
    family = context.launch_env.get("CHAIRLIFT_PRINTER_RUNNING", "ghostscript")
    if family not in families:
        raise RuntimeError(f"unknown running printer family: {family!r}")
    image, port = families[family]
    directory = quadlet_dir(context)
    os.makedirs(directory, exist_ok=True)
    unit = os.path.join(directory, f"chairlift-printer-{family}.container")
    with open(unit, "w", encoding="utf-8") as handle:
        handle.write(
            "[Container]\n"
            f"Image={image}\n"
            "Network=host\n"
            "Environment=PRINTER_APP_LISTEN_HOSTNAME=localhost\n"
        )
    recorder(
        context,
        "systemctl",
        body='case "$2" in is-active) echo active ;; esac\nexit 0\n',
    )
    recorder(
        context,
        "ss",
        body=f'echo "LISTEN 0 4096 127.0.0.1:{port} 0.0.0.0:*"\n',
    )
