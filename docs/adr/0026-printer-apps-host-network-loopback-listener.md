# 0026 — Run printer applications on host networking with a loopback listener

- **Status:** Accepted
- **Date:** 2026-12-04
- **Amends:** [ADR-0020](0020-printer-apps-loopback-only-on-moving-stable-tag.md)'s network mechanism; the loopback-only boundary is unchanged.

## Context

ADR-0020 kept printer applications off the LAN by publishing their port as
`PublishPort=127.0.0.1:<port>:<port>`. The application still saw a peer address
that was not loopback: rootless Podman forwards a published port, and the
forwarder's address is what PAPPL checks.

PAPPL 1.4.13 tightened its client checks. For a peer that is not loopback it
now answers the setup page with `400 Bad Request` and refuses administration
with `403 Forbidden`. Since the 20261201 Dakota image that is the state of
every printer family ChairLift installs: the row reads ready, but the page
Control Center opens cannot add or manage a printer
([#965](https://github.com/projectbluefin/chairlift/issues/965), field report
[projectbluefin/hplip-printer-app#228](https://github.com/projectbluefin/hplip-printer-app/issues/228)).

Publishing the port on the LAN instead would make the same listener reachable
from other computers, and PAPPL's web administration here has no credential
(ADR-0016). The application itself must bind loopback, not the container
runtime's forwarding.

The maintainer decision in
[fsdk-containers#625](https://github.com/projectbluefin/fsdk-containers/issues/625)
was to add a shared entrypoint variable, `PRINTER_APP_LISTEN_HOSTNAME`. When
set to `localhost`, the entrypoint passes `-o listen-hostname=localhost` to
PAPPL. Any other non-empty value exits 64.
[fsdk-containers#634](https://github.com/projectbluefin/fsdk-containers/pull/634)
merged that change on 2026-12-04. The four `:stable` printer-app images were
rebuilt from it the same day; each now contains the variable in
`usr/libexec/printer-app/entrypoint-common.sh`.

## Decision

Keep the boundary, change the mechanism.

1. `RenderUnit` runs the application on host networking
   (`Network=host`) and sets
   `Environment=PRINTER_APP_LISTEN_HOSTNAME=localhost`. It no longer emits
   `PublishPort=`. `Environment=PORT=`, `UserNS=`, `AddDevice=` and the state
   `Volume=` are unchanged.
2. Readiness fails closed. When the service is active, `ProbeActive` reads the
   host's listening sockets for the application's port with
   `ss -Hltn "sport = :<port>"`. Every listener must be `127.0.0.1` or `::1`.
   Any other address, or a check that cannot be made, stops the unit and
   reports a failed state instead of ready. Every interactive start through
   Enable, Refresh, or the unified update run passes this proof:
   `installVerified` requires the started unit to settle `active` with a
   loopback-only listener before reporting success. A page probe applies the
   same check to whatever systemd has running, including a unit that started
   at boot.
3. Existing units are not migrated automatically. A unit still carrying
   `PublishPort=` is safe — it still publishes on loopback — but PAPPL 1.4.13
   answers its setup page with 400 and its administration with 403 until the
   unit is rewritten. The Printers row reads that form and says "Turn off and
   on again to finish updating this printer app"; turning the family off and
   on, or a driver update from the unified update run (which calls `Refresh`),
   writes the current form through the verified install path. ChairLift never
   rewrites a unit's network form from the login pass: that unit is ordered
   `Before=` every family service, so a blocking restart from it would wait for
   a job that cannot run until it exits, and a queued rewrite would install
   host networking without the interactive proof below.

The image contract this relies on is
`PRINTER_APP_LISTEN_HOSTNAME=localhost` in the shared printing entrypoint, as
published by the four `*-printer-app:stable` images.

## Consequences

- The setup page answers again at `http://localhost:<port>/`, and the admin
  pages accept a local peer, because the peer really is loopback.
- IPP and web administration remain this computer only. Nothing listens on a
  LAN address.
- An image that predates the entrypoint change ignores the variable and binds
  `0.0.0.0`. The post-start proof stops that unit and shows a failure instead
  of silently exposing unauthenticated printing to the LAN, and the install
  that produced it is undone. A printer whose unit is still the published-port
  form keeps printing, with setup and administration broken until the family is
  turned off and on again; that is the intended fail-closed trade.
- The application now shares the host network namespace. A container-side
  `avahi-daemon` can still multicast a DNS-SD advertisement that reaches the
  LAN, but the address it advertises serves nothing remote; ChairLift makes no
  LAN-printing claim. Host and container mDNS behavior remains unverified
  without a physical host.
- `ss` (iproute2) becomes part of the readiness path. Its absence fails the
  check and the unit is stopped, rather than reporting ready without evidence.
- Units already installed on a machine are not touched in the background. The
  row marks the old form and tells the person to turn the family off and on
  again, which — like a driver update — rewrites the unit on a freshly
  signature-verified digest and proves the loopback listener before reporting
  success.

## Alternatives considered

- **Keep `PublishPort=127.0.0.1`:** rejected; PAPPL 1.4.13 sees the forwarding
  peer, so setup and administration fail with 400 and 403.
- **Publish on the LAN address:** rejected; it exposes unauthenticated web
  administration and IPP to other devices.
- **Trust the image variable without a readiness check:** rejected; an old or
  mirrored image would silently expose the LAN, and the failure would be
  invisible in the UI.
- **Migrate from the login pass:** rejected; the login unit is ordered
  `Before=` every family service, so a blocking restart from it deadlocks until
  its timeout, and a queued one would put PAPPL on host networking with no
  interactive proof of its listener.
- **Migrate silently on first launch:** rejected; a background rewrite of a
  persistent unit is the kind of change the row must ask a person to make.

## References

- Amends: [ADR-0020](0020-printer-apps-loopback-only-on-moving-stable-tag.md)
- Shapes: [design/printer-applications.md](../design/printer-applications.md)
- Builds on: [ADR-0016](0016-printer-app-admin-denied-until-authenticated.md)
- Image contract: [fsdk-containers#625](https://github.com/projectbluefin/fsdk-containers/issues/625),
  [PR #634](https://github.com/projectbluefin/fsdk-containers/pull/634)
