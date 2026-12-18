# 0025 — Scope SUDO_ASKPASS exception to the asusctl-linux Homebrew cask

- **Status:** Superseded by [ADR-0027](0027-asusctl-daemon-via-chairlift-helper.md)
- **Date:** 2026-11-30

## Context

`AGENTS.md` establishes two boundaries for privileged operations:

1. Privileged writes go through the fixed `pkexec` helpers and PolicyKit policies.
2. Root must never execute or load from the user-owned Homebrew prefix.

On ASUS laptops, `ublue-os/tap/asusctl-linux` is distributed as a Homebrew cask
whose `postflight_steps` and `uninstall_preflight_steps` invoke `sudo: true` to
install and remove `/opt/ublue-asusctl`, systemd units (`asusd.service`,
`asus-shutdown.service`), udev rules, D-Bus system policy, SELinux file contexts,
and `systemd` / `udevadm` reloads. Unlike `internal/dockerbrew`, which extracts a
single verified static bottle binary into `/usr/local/bin`, `asusctl-linux`
ships a multi-file system daemon payload with upstream-maintained unit templates,
data files (`aura_support.ron`), and SELinux/uninstall logic inside the cask
recipe.

## Decision

ChairLift permits a narrow, explicit exception to the Homebrew root-execution
boundary exclusively for installing and uninstalling the `ublue-os/tap/asusctl-linux`
cask via `internal/homebrew.InstallCaskWithAskpass` and
`internal/homebrew.UninstallCaskWithAskpass`:

- `SUDO_ASKPASS` points only to a resolved desktop PolicyKit/askpass binary
  (`ResolveSudoAskpass`), never to a shell wrapper or helper script.
- The route is available only in the unprivileged GUI process and only for
  explicitly named `ublue-os/tap/asusctl-linux` cask installs and uninstalls;
  privileged helpers (`chairlift-helper`, `chairlift-updex-helper`) never invoke
  Homebrew or `SUDO_ASKPASS`.
- Enabling, disabling, and validating the installed `asusd.service` and
  `asus-shutdown.service` units remain inside the fixed `chairlift-helper`
  PolicyKit boundary (`internal/ubluehelper/asus.go`).

## Consequences

- Upstream updates to `ublue-os/tap/asusctl-linux` (binaries, data files,
  udev rules, unit rewrites, and SELinux contexts) apply directly without
  duplicating cask logic inside `chairlift-helper`.
- During the cask's `postflight_steps` and `uninstall_preflight_steps`, `sudo`
  executes a script from the user-owned Homebrew caskroom staging directory.
  No other Homebrew formula or cask may use `SUDO_ASKPASS`.

## Alternatives considered

- **Reimplement `asusctl-linux` installation inside `chairlift-helper` (like
  `internal/dockerbrew`):** Rejected because `asusctl-linux` ships an entire
  daemon tree, SELinux fcontexts, D-Bus/udev configuration, and `sed`-rewritten
  systemd units in upstream cask steps that would drift from `ublue-os/tap`.

## References

- Shapes: [design/overview.md](../design/overview.md)
- Builds on: [ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md), [ADR-0024](0024-rootful-docker-from-verified-homebrew-bottles.md)
