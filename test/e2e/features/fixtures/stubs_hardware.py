"""Prelaunch stubs for the Hardware page (features/hardware.feature)."""

import os

from stubs import fake_executable, stub


@stub("hardware-tools")
def stub_hardware_tools(context):
    """Provide stub brew and dconf answers for OEM Hardware scenarios."""
    log_path = os.path.join(context.scenario_dir, "hardware-calls.log")
    fake_executable(
        context,
        "brew",
        f"""
printf 'brew %s\\n' "$*" >> '{log_path}'
case "$1 $2 $3" in
    "info --installed --json=v2")
        echo '{{"formulae":[],"casks":[]}}'
        exit 0
        ;;
esac
exit 0
""",
    )
    fake_executable(
        context,
        "dconf",
        f"""
printf 'dconf %s\\n' "$*" >> '{log_path}'
case "$1 $2 $3" in
    "dump /org/gnome/shell/extensions/custom-command-list/ ")
        printf '[/]\\ncommand1=(\\x27About\\x27, \\x27gnome-control-center\\x27, \\x27\\x27, true)\\n'
        exit 0
        ;;
    "read /org/gnome/shell/extensions/custom-command-list/menuicon-setting ")
        echo "'ublue-logo-symbolic'"
        exit 0
        ;;
    "read -d /org/gnome/shell/extensions/custom-command-list/menuicon-setting")
        echo "'ublue-logo-symbolic'"
        exit 0
        ;;
    "read /org/gnome/desktop/peripherals/mouse/natural-scroll ")
        echo "false"
        exit 0
        ;;
    "read /org/gnome/desktop/interface/text-scaling-factor ")
        echo "1.0"
        exit 0
        ;;
esac
exit 0
""",
    )
