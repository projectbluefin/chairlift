# 0001 — Route every root mutation through pkexec at fixed absolute paths

- **Status:** Accepted
- **Date:** 2026-08-12
- **Amended:** 2026-09-24 — native A/B staging (`internal/sysupdate`) removed (#272); 2026-09-27 — helper renamed to `chairlift-helper` (#388) and subcommand count updated to fourteen; 2026-10-26 — `docker-update` added as the fifteenth subcommand ([ADR-0024](0024-rootful-docker-from-verified-homebrew-bottles.md)); 2026-11-04 — `gaming-switch` added as the sixteenth subcommand (#685); 2026-12-01 — the escalation program itself is pinned to `/usr/bin/pkexec` (#942)

## Context

ChairLift is an unprivileged GTK application, but three of its operations
mutate the system as root: enabling/disabling/updating updex features,
staging a bootc image update, and staging a native A/B (systemd-sysupdate)
update. PolicyKit's `pkexec` selects an action by comparing the program's
resolved absolute path *textually* against the
`org.freedesktop.policykit.exec.path` annotation, optionally refined by
`org.freedesktop.policykit.exec.argv1`; a bare `$PATH`-resolved name can
resolve differently per invoking process, missing the comparison and falling
back to the generic, more restrictive `pkexec.run-program` action. Crucially,
PolicyKit validates *nothing* after action selection — argv beyond argv1
passes through to the privileged program unchecked. ChairLift also once
shipped passwordless polkit `.rules` files granting a login group blanket
access, which older installs may still carry.

## Decision

Every root mutation is invoked through `pkexec` at a hardcoded absolute path
that is a Go constant, matching the policy's `exec.path` annotation exactly:

- updex writes go through `internal/updex.HelperPath =
  "/usr/bin/chairlift-updex-helper"` (`internal/updex/updex.go:31`); `runHelper`
  always passes this constant, never a bare name.
- Bluefin-family system writes go through `internal/ublue.HelperPath =
  "/usr/bin/chairlift-helper"` (`internal/ublue/ublue.go:42`); `runHelper`
  always passes this constant, never a bare name.
- bootc staging runs `internal/bootc.StageScriptPath =
  "/usr/libexec/bootc-update-stage"` (`internal/bootc/stage.go:14`).
- Every escalation executes `/usr/bin/pkexec` itself
  (`internal/pkexec.Command`), at that fixed absolute path. Resolving
  `pkexec` through `$PATH` let a user-owned directory supply the program:
  the desktop launcher evaluates `brew shellenv`, and Homebrew's `polkit`
  formula installs a non-setuid `pkexec` in the prefix it puts first, which
  exits 127 with "pkexec must be setuid root" before PolicyKit runs (#942).

The updex policy (`data/io.projectbluefin.chairlift.updex.policy`) declares one
action per helper subcommand, each selecting its command through `exec.argv1`
(`enable-feature`, `disable-feature`, `update`). The ublue policy
(`data/io.projectbluefin.chairlift.ublue.policy`) does the same for its sixteen
subcommands: `channel-switch`, `dx-enable`, `dx-disable`, `restart`,
`rollback`, `auto-updates-enable`, `auto-updates-disable`, `driver-switch`,
`gaming-switch`, `factory-reset`, `pin`, `unpin`, `kvm-enable`, `docker-enable`,
`docker-disable`, and `docker-update`. Because PolicyKit does not validate the rest of argv, the
helpers are a second boundary: `internal/updexhelper.ParseInvocation` and
`internal/ubluehelper.ParseInvocation` reject extra, misplaced, and unknown
arguments before any privileged call.

No passwordless `.rules` files are ever shipped. All actions default to
`auth_admin` / `auth_admin` / `auth_admin_keep`, and the source install
removes the legacy ChairLift `.rules` files so an old passwordless grant
cannot survive an upgrade.

The whole boundary is pinned by tests: `internal/installcheck/polkit_test.go`
cross-references the policy XML against the Go constants and both helpers'
`SupportedCommands()` lists (`TestPolkitPoliciesMatchPrivilegedHelpers`),
asserts the `.rules` files stay absent (`TestPolkitPasswordlessRulesAreAbsent`),
and requires exactly one action per helper command
(`TestEveryUpdexCommandHasOnePolicyAction`,
`TestEveryUblueCommandHasOnePolicyAction`). The staged-install E2E test
(`test/e2e/e2e_test.go`, `TestInstalledBundleAndHelperBoundary`) executes the
installed helper's argv-rejection paths.

## Consequences

- Moving or renaming any privileged executable is a coordinated change
  across the Go constant, the policy XML, the Makefile, and
  `.goreleaser.yaml`; the installcheck tests fail on any one-sided edit
  instead of letting the pieces drift.
- The fixed `/usr` paths make `/usr` the only workable install prefix
  ([ADR-0002](0002-usr-prefix-is-the-only-supported-install-prefix.md)).
- Users authenticate as an administrator for every privileged operation
  (kept for the session by `auth_admin_keep`); there is deliberately no
  passwordless path.
- Argv validation is intentionally duplicated at the helper: even a caller
  that passes polkit's argv1 check cannot smuggle extra arguments past
  `ParseInvocation`.
- The stage scripts are distro-provided at fixed paths; making them
  configurable would let GUI configuration redirect a root execution, so
  they never become config values.

## Alternatives considered

- **Passwordless polkit `.rules` for a login group:** rejected — blanket
  root access; ChairLift previously shipped these and now actively removes
  them at install.
- **A D-Bus system service performing the mutations:** heavier lifecycle
  (unit files, activation, its own polkit checks) for three narrow
  operations; the fixed-path helper is the smallest surface.
- **`$PATH`-resolved helper name:** breaks pkexec's textual `exec.path`
  comparison and silently degrades to the generic run-program action.
- **Validating argv only in the GUI:** PolicyKit does not re-validate argv
  after action selection, so the privileged side must not trust its caller.

## References

- Shapes: [design/overview.md — Privileged operations](../design/overview.md#privileged-operations),
  [design/package-managers.md](../design/package-managers.md)
- Related: [ADR-0002](0002-usr-prefix-is-the-only-supported-install-prefix.md),
  [ADR-0006](0006-split-system-integration-package-with-mutual-conflicts.md)
- Builds on: [core ADR-0016 — Reverse-DNS org.frostyard.* identifiers](https://github.com/frostyard/core/blob/main/docs/adr/0016-reverse-dns-org-frostyard-identifiers.md)
  (the `io.projectbluefin.chairlift.*` action naming; this ADR is the boundary
  mechanics)
- Enforced by: `internal/installcheck/polkit_test.go`,
  `test/e2e/e2e_test.go` (`TestInstalledBundleAndHelperBoundary`)
