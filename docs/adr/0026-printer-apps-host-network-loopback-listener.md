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
   reports a failed state instead of ready. This runs on every start — Enable,
   Refresh, the USB-printer login restart, and an ordinary page probe — not
   only the first enable.
3. Existing units are migrated where the login pass already rewrites units.
   `ResolveUSBPrintersAtLogin` replaces a `PublishPort=` line with the
   `Network=host` and listen pairs, preserving everything else, above all the
   verified `Image=`. The rewrite is idempotent; a unit already in the new
   form is not touched.

The image contract this relies on is
`PRINTER_APP_LISTEN_HOSTNAME=localhost` in the shared printing entrypoint, as
published by the four `*-printer-app:stable` images.

## Consequences

- The setup page answers again at `http://localhost:<port>/`, and the admin
  pages accept a local peer, because the peer really is loopback.
- IPP and web administration remain this computer only. Nothing listens on a
  LAN address.
- An image that predates the entrypoint change ignores the variable and binds
  `0.0.0.0`. The readiness check now stops that unit and shows a failure
  instead of silently exposing unauthenticated printing to the LAN. Users on
  such an image lose printing until the image updates, which is the intended
  fail-closed trade.
- The application now shares the host network namespace. A container-side
  `avahi-daemon` can still multicast a DNS-SD advertisement that reaches the
  LAN, but the address it advertises serves nothing remote; ChairLift makes no
  LAN-printing claim. Host and container mDNS behavior remains unverified
  without a physical host.
- `ss` (iproute2) becomes part of the readiness path. Its absence fails the
  check and the unit is stopped, rather than reporting ready without evidence.
- Units already installed on a machine are repaired by the next login after
  the ChairLift update; turning a family off and on also writes the new form.

## Alternatives considered

- **Keep `PublishPort=127.0.0.1`:** rejected; PAPPL 1.4.13 sees the forwarding
  peer, so setup and administration fail with 400 and 403.
- **Publish on the LAN address:** rejected; it exposes unauthenticated web
  administration and IPP to other devices.
- **Trust the image variable without a readiness check:** rejected; an old or
  mirrored image would silently expose the LAN, and the failure would be
  invisible in the UI.
- **Migrate only in Enable:** rejected; users who never toggle the switch
  stay broken after updating ChairLift.

## References

- Amends: [ADR-0020](0020-printer-apps-loopback-only-on-moving-stable-tag.md)
- Shapes: [design/printer-applications.md](../design/printer-applications.md)
- Builds on: [ADR-0016](0016-printer-app-admin-denied-until-authenticated.md)
- Image contract: [fsdk-containers#625](https://github.com/projectbluefin/fsdk-containers/issues/625),
  [PR #634](https://github.com/projectbluefin/fsdk-containers/pull/634)
