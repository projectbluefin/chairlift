# 0027 — Install and remove the asusctl daemon directly via chairlift-helper

- **Status:** Accepted
- **Date:** 2026-12-18

## Context

[ADR-0025](0025-sudo-askpass-for-asusctl-cask.md) previously permitted a
narrow `SUDO_ASKPASS` exception for the `ublue-os/tap/asusctl-linux` Homebrew
cask. On Bluefin Dakota (`bluefin-dakota`), that route failed in practice:

1. `/usr/libexec/gcr4-ssh-askpass` is an internal `gcr-ssh-agent` IPC helper
   requiring `GCR_SSH_ASKPASS_SOCKET` and exits `2` when invoked directly by
   `sudo -A`, and no other standalone SSH askpass binary is installed on
   Dakota.
2. Introducing a self-askpass IPC mode into the Homebrew-distributed GUI binary
   would violate ChairLift's privilege-boundary convention
   ([ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md),
   [ADR-0024](0024-rootful-docker-from-verified-homebrew-bottles.md)) and still
   have `sudo` execute a script from the user-owned Homebrew prefix.

## Decision

Remove `SUDO_ASKPASS` and `asusctl-linux` cask installation from ChairLift,
superseding [ADR-0025](0025-sudo-askpass-for-asusctl-cask.md). Privileged
installation, validation, service enablement, and removal of the `asusctl`
daemon now live entirely inside the fixed `pkexec /usr/bin/chairlift-helper`
boundary:

- `internal/asusctl` pins the upstream `asusctl` release archive (`6.5.0-4` for
  `amd64` and `arm64`) by URL and SHA-256 digest, rejects archive traversal or
  non-regular/symlink entries, extracts only the allowlisted daemon binaries and
  `/usr/share/asusd` data tree into `/opt/ublue-asusctl`, and writes the
  rewritten systemd units, udev rules, D-Bus policy, and `/etc/asusd/asusd.env`
  atomically.
- `chairlift-helper asus-enable` runs `asusctl.Install`, reloads systemd,
  applies SELinux contexts when enforcing, performs the existing fail-closed
  `ValidateASUSService` and `ValidateASUSDataDir` checks, enables `asusd.service`
  (and `asus-shutdown.service` when present), and reloads/triggers udev.
- `chairlift-helper asus-disable` stops and disables the ASUS units, removes
  `/opt/ublue-asusctl` and its system config files via `asusctl.Remove`, cleans
  up the SELinux file-context rule, and reloads systemd and udev.
- `ublue-os/tap/rog-control-center-linux` remains an unprivileged user-scope
  Homebrew cask installed by the GUI.

## Consequences

- Enabling or disabling ASUS Laptop Controls uses the same PolicyKit `pkexec`
  prompt and fixed helper boundary as every other root mutation in ChairLift.
- Root never executes files from the user-owned Homebrew prefix and never relies
  on `SUDO_ASKPASS` or an external askpass binary.
- Upgrading the pinned `asusctl` daemon payload requires updating the pinned
  version/SHA-256 constants in `internal/asusctl`.

## Alternatives considered

- **Add a self-askpass IPC server/client to `cmd/chairlift`:** rejected because
  it routes administrator passwords through the Homebrew-installed GUI binary
  and retains `sudo` execution of user-owned caskroom scripts.
- **Ship a fixed `/usr/libexec` askpass binary:** rejected because `pkexec` +
  `chairlift-helper` already provides authenticated root execution without
  `sudo -A` or Homebrew caskroot execution.

## References

- Supersedes: [ADR-0025](0025-sudo-askpass-for-asusctl-cask.md)
- Builds on: [ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md),
  [ADR-0024](0024-rootful-docker-from-verified-homebrew-bottles.md)
- Shapes: [design/overview.md — Privileged operations](../design/overview.md#privileged-operations)
