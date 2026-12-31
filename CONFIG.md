# ChairLift Configuration

ChairLift can be configured to show or hide specific feature groups, making it more portable across different Linux distributions.

## Configuration File Location

ChairLift searches for the configuration file in the following locations (in order):

1. `/etc/chairlift/config.yml` (system-wide configuration - highest priority)
2. `/usr/share/chairlift/config.yml` (maintainer defaults, installed by source
   `make install` or by an OS image from the release archive's `config.yml`)
3. `config.dev.yml` beside the ChairLift executable, or in the current working
   directory when no executable-relative file exists (source-checkout fallback)
4. `config.yml` beside the ChairLift executable, or in the current working
   directory when no executable-relative file exists (legacy development fallback)

If no configuration file is found, all features default to enabled, except
`maintenance_cleanup_group`, which defaults to disabled.

The shipped [`config.yml`](config.yml) enables both Apps groups,
`brew_bundles_group` and `brew_group`. Administrators can disable `brew_group`
to hide the installed inventory and Brewfile exporter without hiding collections.

Whoever installs the `/usr/share` defaults owns them and may replace them
during an upgrade. Administrators should put local changes in
`/etc/chairlift/config.yml`; ChairLift's install paths never create or
overwrite that file.
The repository root includes `config.dev.yml` so `go run ./cmd/chairlift` (or
`make run`) from a checkout can load unprivileged development defaults before
the package default `config.yml`.

The first file that exists in this order is authoritative. ChairLift does not
fall through to a lower-priority file when that file is unreadable, malformed,
or fails schema validation. Instead, it disables every feature group, logs a
high-signal `CONFIGURATION ERROR`, and displays a persistent error toast naming
the file and cause. Fix the authoritative file and restart Control Center.

These semantics are decision records
[ADR-0003](docs/adr/0003-two-tier-config-with-fail-closed-semantics.md)
(search order and fail-closed behavior) and
[ADR-0004](docs/adr/0004-configuration-error-diagnostic-vocabulary.md)
(the diagnostic vocabulary).

## Configuration Format

The configuration file uses YAML format with a simple structure:

```yaml
page_name:
  group_name:
    enabled: true/false
```

When every functional group on a page is disabled, that page is omitted from
the sidebar, content stack, shortcuts dialog, and Alt+number bindings. The
remaining Alt+number shortcuts compact in sidebar order. Help remains visible
even when `help_resources_group` is disabled, so the application always has a
valid page.

Visibility also has a host-capability floor: configuration can hide a group,
but cannot make a missing backing tool or asset available. The same composed
predicate determines sidebar pages and their groups; asynchronous readiness
checks can further explain or hide controls after construction.

## Legacy System page compatibility

Older files may still contain `system_page`. Its `bootc_status_group` and
`channel_group` settings are applied to the corresponding groups under
`updates_page`, preserving `enabled: false`. When both locations specify a
field, a non-null value under `updates_page` wins; omitted or null fields
inherit the legacy value. The retired `system_info_group` and `health_group`
are accepted but have no runtime effect. The System page is not restored.

All four legacy groups still undergo ordinary field, type, and action
validation, including trusted-path restrictions on `sudo: true`, even for
retired or superseded values. Unknown names still fail closed. No file is
rewritten: administrators can move the two surviving groups to `updates_page`
and remove `system_page` when convenient.

## Legacy Maintenance, Updates, Features, and Apps group compatibility

Older files carried by pre-26.09 Bluefin releases (the v0.12.x series) and
removed by the 26.09-alpha Control Center reorganisation may still specify
groups whose current schema no longer names:

- `updates_page`: `update_all_group`, `sysupdate_updates_group`
- `features_page`: `ai_group` (including its retired `ai_images` and
  `ai_model` fields), `troubleshooting_group`
- `maintenance_page`: `maintenance_brew_group`, `maintenance_flatpak_group`,
  `maintenance_optimization_group`
- `applications_page`: `applications_installed_group` (including its
  `app_id` field), `flatpak_user_group`, `flatpak_system_group`,
  `brew_search_group` — retired when Apps became Homebrew-only;
  projectbluefin/common's shipped `config.yml` still carries them

These retired groups are accepted as known names, undergo the same field,
type, and `sudo` validation as the current groups on the same page, and are
stripped from the configuration prior to runtime decoding so they have no
runtime effect and do not trigger the fail-closed schema error that would
otherwise disable every feature group. `features_page.troubleshooting_group`
moved rather than retired: like the System page groups, it supplies omitted or
null fields of `help_page.troubleshooting_group`, which in turn supplies
`agents_page.troubleshooting_group`, so an explicit opt-out is kept and the
newest explicit value takes precedence. Unknown names on the same
page still fail closed — the rule is a per-page compatibility exception, not
general acceptance of arbitrary obsolete keys. Routine cleanup is handled by
`maintenance_freespace_group` and `maintenance_cleanup_group`; the
unattended-update switch is `updates_page.automatic_updates_group`.

## Available Pages and Groups

### Agents Page (`agents_page`)

- `agents_group`: Agent Mode — llmman installed with Homebrew and served as a systemd user unit on `127.0.0.1:17434` in the invoking user's own account; shown where Homebrew is present. Nothing here crosses a privilege boundary. It has no options beyond `enabled`. The page also presents Contribute to Bluefin via `ujust contribute`.
- `troubleshooting_group`: Troubleshooting — the Goose row and the "Show Ask Bluefin in Menu" shortcut preference; shown where Homebrew is present. Set Up installs `linux-mcp-server` and the Goose desktop app with Homebrew in the invoking user's account (nothing is downloaded until it is pressed; the app is published for x86_64 only); Launch runs Goose on the Agent Mode model in ChairLift's own profile under `$XDG_DATA_HOME/chairlift/troubleshooting`, never `~/.config/goose`, with read-only tools for this computer and online searches of the Project Bluefin knowledge base. It has no options beyond `enabled`. Formerly `help_page.troubleshooting_group`; that key is still accepted and moved here, and a value set under `agents_page` wins.

### Updates Page (`updates_page`)

- `automatic_updates_group`: The automatic-background-updates switch, and nothing else — whether this system installs updates on its own schedule. Updating now is the update shell's single primary action and has no configuration key. Hidden entirely on a host with no unattended-update timer
- `bootc_updates_group`: System-wide bootc updates
- `flatpak_updates_group`: Available Flatpak application updates (user and system)
- `brew_updates_group`: Homebrew package updates and outdated packages, plus the Docker engine when turning on Docker installed it from Homebrew bottles
- `brew_trust_group`: Untrusted Homebrew taps with installed packages (Homebrew 6 tap trust); only shown when there is something to trust
- `channel_group`: Release channel and graphics-driver switching. Both replace the operating system and require a restart, so they sit with updates. Shown only when `/usr/share/ublue-os/image-info.json` is present. Downstream images add their own stable/testing pairs through a `channels.yml` table at `/etc/chairlift/channels.yml` or `/usr/share/chairlift/channels.yml`; see [`channels.example.yml`](channels.example.yml)
- `bootc_status_group`: Compact system-version readout, with build identifiers behind a details row (when available)

### Applications Page (`applications_page`)

Apps contains Homebrew app collections first (offered as checkbox rows with a
single Install action), installed casks and explicitly requested formulae second,
then the Brewfile exporter. It has no Flatpak inventory, external catalog launcher,
or package search.

The retired `applications_installed_group`, `flatpak_user_group`,
`flatpak_system_group`, and `brew_search_group` keys are still accepted,
validated, and stripped with no runtime effect (see the legacy compatibility
section above); administrators can remove them when convenient.

- `brew_group`: Installed Homebrew casks and explicitly requested formulae,
  with uninstall actions and formula pin/unpin actions, plus the Brewfile exporter
- `brew_bundles_group`: Curated Homebrew package bundles, displayed first
  - `bundles_paths`: Array of directories searched for immediate
    `*.Brewfile` entries. The built-in default (`internal/config/config.go`,
    used when no configuration file supplies the field) is
    `['/usr/share/ublue-os/homebrew', '/usr/share/chairlift/bundles', '/etc/chairlift/bundles']`;
    the shipped `config.yml` narrows it to `['/usr/share/ublue-os/homebrew']`.
    Missing directories are ignored so one configuration can cover multiple
    distribution variants. Other unreadable paths are reported in the group
    while bundles from readable paths remain available. Repeating the same
    path does not duplicate a row; same-named Brewfiles in different
    directories remain distinct and show their full paths.
  - Monospace Fonts (`fonts-dev`) uses this same collection configuration and
    appears under Features → Developer Mode when `features_page.dx_group` is
    enabled, or falls back to Apps if Developer Mode is disabled. Its independent
    Install action does not enable Developer Mode. The legacy `cli` collection
    is excluded; Bluefin CLI uses `features_page.bluefin_cli_group` instead.

### Maintenance Page (`maintenance_page`)

- `maintenance_cleanup_group`: System cleanup utilities (disabled by default)
  - `actions`: Array of maintenance scripts that can be executed
    - `title`: Display name for the action
    - `script`: Absolute path to the script to execute. Required when `sudo: true`.
    - `sudo`: Boolean indicating if the script requires administrator privileges (uses pkexec). `sudo: true` is accepted only from trusted `/etc/chairlift/config.yml` or `/usr/share/chairlift/config.yml` configurations. The rule is applied to the effective configuration, so an untrusted file may not enable a group whose actions include a privileged one, even when it inherits that action from the built-in defaults rather than declaring `sudo: true` itself.
- `maintenance_freespace_group`: One routine cleanup action composing the shared post-update maintenance runner; removes cached downloads and unused supporting software, never installed apps, documents, or containers
- `reset_group`: System Reset status (enabled by default). Shows an informational Factory Reset row explaining that full-image reset is waiting on upstream bootc composefs support; it exposes no action. Roll Back is on the Updates page, gated by `updates_page.bootc_updates_group`.

### Features Page (`features_page`)

- `bluefin_cli_group`: Bluefin CLI, a single Bash-only Features switch. Enabled by default where Homebrew is available. Chairlift embeds its package list (including `ugrep`) and Bash payload; it does not require Common's Brewfiles or bling scripts. Turning on installs missing tools and configures `~/.bashrc`; turning off removes only recognized managed Bash blocks and keeps packages. Fish and Zsh are unsupported and untouched. Wizard setup leaves it off by default unless already enabled and applies any change on Next from Features. The same group, so only where Homebrew is available, holds Terminal Greeting where `uwelcome` is on `$PATH`; it creates `~/.config/uwelcome/disabled` to hide the greeting, and removes that file and the legacy `~/.config/no-show-user-motd` to show it.
- `desktop_integrations_group`: Tailscale Integration and Sync Folder Integration GNOME extension switches. Enabled by default; missing extensions or an unavailable GNOME session leave the switches insensitive with an explanation. Existing GNOME preferences are read on load and only explicit user actions change them.
- `features_group`: System features managed by updex (requires `updex` command)
- `dx_group`: Developer Mode; adds the invoking account to container, VM, and serial-device groups, and after a confirmed enable installs the Dev Container CLI (`devcontainer`) through Homebrew when Homebrew is available — a failed install is reported on its own and does not roll back developer access. Every confirmed enable also prepares the local modular libvirt daemon, with no separate opt-in: the privileged enable helper enables the `virtqemud`, `virtinterfaced`, `virtnetworkd`, `virtnodedevd`, `virtnwfilterd`, `virtsecretd`, `virtstoraged`, and `virtproxyd` services with their local sockets plus the `virtlogd` and `virtlockd` helper sockets, starts those sockets, and, when the default NAT network exists, binds its bridge to the `libvirt` firewalld zone both permanently and at runtime (if firewalld is not running, this step is reported as a failure). A host whose modular libvirt units are missing or masked, whose legacy `libvirtd` or third-party libvirt deployment is active or enabled, or whose bridge already belongs to a custom firewall zone refuses the virtualization step. On Flatpak-capable machines the enable then installs Virtual Machine Manager (`org.virt_manager.virt-manager`) system-wide from Flathub — an existing user-scope copy is reused instead of installing a second one — installs its matching QEMU Flatpak add-on, and, only when its connection list is empty, records the default `qemu:///system` (autoconnect) and `qemu:///session` connections. The `flatpak` CLI authorizes those installs through Flatpak's own PolicyKit, which may ask for an administrator password. Virtualization failures are reported on their own and never roll back the granted access, and turning Developer Mode off removes neither Virtual Machine Manager, its add-on, the libvirt units, nor the firewall binding (shown only when `/usr/share/ublue-os/image-info.json` is present)
  - `wsl_backend`: Backend for WSL Mode (`nsl` or `lima`). Defaults to `nsl`; any other value is a configuration error
  - `install_pulp`: After a confirmed enable, install the Pulp feed reader (`org.gnome.gitlab.cheywood.Pulp`) as a system-scope Flatpak from the system Flathub remote, unless a copy is already installed in either scope. Defaults to `false`. Opt-in and outside ChairLift's privilege boundary: the `flatpak` CLI authorizes the install through Flatpak's own PolicyKit, which may ask for an administrator password, and a failure here is reported as its own failure rather than rolling back developer access
  - `stage_feeds`: After a confirmed enable, write the curated developer feed catalog to `~/.local/share/chairlift/developer-feeds.opml` so the user can import it into their reader. Defaults to `false`. ChairLift writes the file and stops — nothing is imported automatically, and Pulp's own database is never touched. Disabling Developer Mode never removes Pulp, the staged file, or anything already imported from it
  - `install_dev_apps`: After a confirmed enable, install the `dakota-dev-flatpaks` app collection with `brew bundle install`. Defaults to `false`. Skipped when `applications_page.brew_bundles_group` is disabled or Homebrew is unavailable; a failure is reported as its own failure rather than rolling back developer access, and disabling Developer Mode removes nothing
- `gaming_group`: Game Mode; stages a switch between the supported standard and gaming system images through the fixed `gaming-switch` helper, preserving the release stream and graphics driver. Confirmation names Steam, Gamescope, the Open Gaming Collective kernel, and the required restart. It never inventories, installs, removes, or cleans up Flatpaks in either scope, including apps installed by older releases (shown only when `/usr/share/ublue-os/image-info.json` is present). Where the image ships `dakota-secure-boot` or `utah-secure-boot`, the group also offers Anti-Cheat Readiness, which shows that tool's report and changes nothing.
- `printers_group`: Printer applications; one switch per driver family (Ghostscript, PostScript, HPLIP, Gutenprint), each a rootless Podman quadlet under `~/.config/containers/systemd` driven with `systemctl --user`, with no `pkexec` route (shown only when `podman` is on `$PATH`). Turning a family on verifies its `ghcr.io/projectbluefin/<id>-printer-app:stable` image's signature against the family's publishing workflow and pins the unit to that verified digest, without registry auto-update ([ADR-0023](docs/adr/0023-verify-printer-images-before-installing.md)); the pinned image changes only when a newer verified image is applied: from **Printer Drivers** on the Updates page, when a USB printer is chosen for a family that is on, or when the family is turned off and on again. There is no background update. The application is published on `127.0.0.1` only ([ADR-0020](docs/adr/0020-printer-apps-loopback-only-on-moving-stable-tag.md)): its unauthenticated settings page and IPP are reachable only from this computer (`http://localhost:<port>/`, `ipp://localhost:<port>/ipp/print`), so other computers on the network cannot print to it and it is not advertised over DNS-SD. The rows evaluate systemd state, journal logs, and container images to diagnose and surface actionable failures (device access, image availability, plugin verification, service crash) rather than a false enabled indicator
- `compass_group`: Compass, TunaOS's keyboard-first launcher; one switch that installs `org.tunaos.compass` system-wide from the image's FlatPark system remote (`flatpak install --system flatpark org.tunaos.compass`, authorized by Flatpak's own PolicyKit) and, after confirmation, removes it from every scope it is installed in while keeping user data, and binds Super+Space without a background service. ChairLift never adds the remote: without an enabled `flatpark` system remote, or on a non-x86_64 host (FlatPark publishes Compass for x86_64 only), the switch can only remove an existing copy (shown only when `flatpak` is on `$PATH`)
- `monitoring_group`: Network Use by App; enables or disables the image's `usr-bin-nethogs.mount` through the fixed `netmon-enable` / `netmon-disable` helper commands (shown only where that unit is shipped).

The Developer group also offers WSL Mode (nsl by default, with Lima as alternative)
and system Docker. Turning WSL Mode on first enables Developer Mode when it is
off, through the existing fixed `dx-enable` helper under one shared action gate.
Docker does not promote: its fixed `docker-enable` helper installs the daemon and
grants the `docker` group, so the Docker switch asks for one administrator
password and leaves Developer Mode alone. Authentication failure or cancellation
aborts the action; a later child failure keeps granted developer access, and
turning a child off never demotes Developer Mode. A WSL Mode promotion uses the
same follow-on opt-ins above. Dry-run preserves observed switches; the shared
Setup Activity checklist distinguishes preview, cancellation, failure, and
completion, and failed stages remain retryable.
nsl requires an x86-64 Linux host; Lima supports amd64 and arm64. Both require
hardware virtualization and access to `/dev/kvm`; its fixed permission grant
may also ask for authentication and requires a new login. Missing helper
actions leave affected controls visible but insensitive.
Docker is rootful system Docker with Bluefin DX parity. On an image that ships
`/usr/lib/systemd/system/docker.service`, the fixed `docker-enable` helper
enables that Docker. Otherwise the helper installs the daemon from Homebrew
bottles it verifies against Homebrew's signed formula index into root-owned
`/var/lib/chairlift/docker`, writes marker-bearing units to
`/etc/systemd/system`, and creates the `docker` group when missing; root never
executes the user's Homebrew prefix
([ADR-0024](docs/adr/0024-rootful-docker-from-verified-homebrew-bottles.md)).
No configuration key selects the formulae, index, install root, or unit
paths; they are fixed in the helper. The action needs network access, and its
administrator approval is the Docker switch's only prompt. When Homebrew is
available, ChairLift then installs the user-scope `docker`, `docker-buildx`,
and `docker-compose` formulae. Once system Docker is on, enable also turns off
a rootless Docker daemon an earlier ChairLift set up. The package disclosure labels the daemon formulae
**Homebrew · system service**. Masked units or missing helper
actions need an image/administrator fix.
Readiness requires `/var/run/docker.sock` to answer HTTP 200 `OK`; installed
CLI tools or active units alone are insufficient. Newly granted group access
needs a new login, and awaiting login is not ready. A known active unit remains
stoppable with a supported disable action even after a socket probe failure.
Disable stops both system units for all accounts and keeps the runtime, data,
group membership, and Developer Mode. With `updates_page.brew_updates_group`
enabled, the Developer tools update source also refreshes a Homebrew-installed
daemon through the fixed `docker-update` helper.
Docker enable also attempts native Microsoft VS Code setup as a separate optional
outcome, without installing the editor. It seeds defaults only when
`~/.config/Code/User/settings.json` is absent, preserving existing JSONC and
symlinks, and installs Bluefin DX's Dev Containers, Remote SSH, and Container
Tools extensions. The upstream version-1 marker is written only after success
and checked against installed extensions on later runs. Without native `code`
the step is skipped; an editor setup failure stays visible and retryable
without undoing access.
Preview writes no settings or marker and launches no editor CLI. No
user-configurable privileged argv is accepted.
The **Virtual Machine Engine** chooser (Built-in for nsl, or Lima) changes the backend used in the current window;
`wsl_backend` configures the initial choice. With the nsl default, an existing
Lima Ubuntu machine and no ChairLift nsl machine select Lima instead of creating
another. nsl creates an Ubuntu machine, but keeps using the Debian machine an
older ChairLift created rather than adding a second one.


### Hardware Page (`hardware_page`)

- `oem_hardware_group`: Conditional OEM hardware enablement for supported ASUS laptops (`rog-control-center-linux`, verified `asusd` daemon payload and `asusd.service` / `asus-shutdown.service` via `asus-enable` / `asus-disable` helper actions, and the ASUS top-bar logo) and Framework hardware (`framework-tool`, `framework-wallpapers`, top-bar logo, and GNOME/WirePlumber defaults). The page is gated by the `oem-hardware` capability floor and stays hidden on all other systems (including ASUS desktop motherboards).

### Livery Page (`livery_page`)

Who you are, who you stand with, and what you roll with. Each icon section
shadows one icon-theme name inside the user's own theme, and the profile
picture goes through AccountsService as the invoking user, so nothing here is
privileged. Icon settings and assets stay in `$XDG_DATA_HOME` and `$XDG_CONFIG_HOME`.
Profile pictures are staged in `$XDG_CACHE_HOME`, with a face-file fallback
in `$HOME`.

- `account_group`: Profile Picture; the account's picture, chosen from Project Bluefin's dinosaur artwork. The pictures are bundled with ChairLift, so nothing is downloaded, and the picture is set only on Apply, through AccountsService (`busctl`, unprivileged) with a `~/.face.icon`/`~/.face` fallback that takes effect at the next sign-in
- `wallpapers_group`: Wallpapers, directly below Profile Picture; default-checked More Dinosaurs setup installs Valhalla and extra Bluefin wallpapers, converts SVG/JXL/AVIF artwork to PNG, and configures its manual folders only on Install. A staged Setup Activity checklist shows actual progress and outcomes. Requires Homebrew; no setup runs on page load
- `livery_app_grid_group`: App Launcher Icon; the Show Applications mark on GNOME or the configured Kickoff applets on KDE Plasma, fetched from simpleicons.org by brand name. Set once — there is no rotation; unavailable on Plasma if no Kickoff applet is configured
- `livery_foundation_group`: Top Bar Icon; the GNOME top-bar menu mark, optionally advancing at each login (requires the Custom Command Menu GNOME extension; omitted on Plasma)
- `livery_dock_group`: Files Icon; the Files application icon, set to a CNCF project's own color mark from cncf/artwork and chosen with a searchable picker, optionally advancing at each login. GNOME stores one icon per application, so this changes Files everywhere it is drawn, not only on the dock

The three icon sections start collapsed and expand independently to show their
controls, without changing settings.


### Help Page (`help_page`)

- `help_resources_group`: Help and support resources
  - `website`: URL to the project website
  - `issues`: URL the "Report a Problem" link opens. The Bluefin-wide `https://issues.projectbluefin.io/` search opens the running image's own new-issue form (Bluefin, Bluefin LTS, or Dakota) because that search cannot start a report in the right repository; every other URL opens exactly as configured
  - `chat`: URL to the documentation. The key is named `chat` for backward compatibility; the link is titled "Documentation"

## Example: Disabling Homebrew Features

To create a distribution-specific configuration that disables all Homebrew features:

```yaml
updates_page:
  automatic_updates_group:
    # The unattended-update timer is the host's own; ChairLift can only turn
    # it on or off, not narrow what it touches, so a Homebrew-free
    # distribution hides the switch rather than offering an updater it
    # cannot scope.
    enabled: false
  bootc_updates_group:
    enabled: true
  flatpak_updates_group:
    enabled: true # Keep Flatpak updates
  brew_updates_group:
    enabled: false # Hide Homebrew updates, and drop the "Developer Tools" source from the update run
  brew_trust_group:
    enabled: false # Hide Homebrew tap trust

applications_page:
  brew_group:
    enabled: false # Hide Homebrew packages
  brew_bundles_group:
    enabled: false # Hide Homebrew bundles

agents_page:
  agents_group:
    enabled: false # Agent Mode installs llmman through Homebrew
  troubleshooting_group:
    enabled: false # Troubleshooting installs Goose and its tools through Homebrew

# Developer Mode's Dev Container CLI install also uses Homebrew; this disables
# the whole Developer group, including its permission switches.
features_page:
  dx_group:
    enabled: false

maintenance_page:
  maintenance_freespace_group:
    enabled: false # Hide shared cleanup, which includes Homebrew when installed

help_page:
  help_resources_group:
    enabled: true
```

## Deployment

### For System Administrators

To customize ChairLift for your distribution:

1. Create a custom `config.yml` with your desired settings
2. Install it to `/etc/chairlift/config.yml` for system-wide configuration
3. Package maintainers can include it in `/usr/share/chairlift/config.yml`

### For OS Image Maintainers

ChairLift ships release archives for Homebrew and OS-image integration, not
deb, rpm, or apk packages. Install the maintainer defaults from the archive
at `/usr/share/chairlift/config.yml`, or stage a reviewed custom profile:

```bash
install -D -m 644 config.yml "$DESTDIR/usr/share/chairlift/config.yml"
```

Privileged features additionally need their fixed helpers and matching
PolicyKit actions; see the [installation surface](docs/index.md#installation).
Do not install defaults over administrator-owned `/etc/chairlift/config.yml`.

## Notes

- A group with `enabled: false` is not built on the page that owns it, so its
  controls never appear. An update source is likewise given no row on the
  Updates page when configuration excludes it or this host's capability floor
  cannot back it (chairlift#675); the Preferences dialog still lists every
  source, with an excluded one's switch off and its subtitle naming which of
  the two facts excludes it
- A configuration file is applied as an overlay on top of the built-in
  defaults, field by field, not as a full replacement:
  - An omitted `enabled` key inherits that group's documented default
    (`true` for every group except `maintenance_cleanup_group`, which defaults to
    `false`)
  - An omitted optional field (`app_id`, `website`, `issues`, `chat`,
    `actions`, `bundles_paths`, `install_pulp`, `stage_feeds`, `install_dev_apps`,
    `wsl_backend`) inherits its
    documented default value
  - An explicit YAML `null` also inherits the built-in field value; use an
    empty list or empty string to clear an optional collection or string
  - An explicit empty list (e.g. `actions: []`) clears the field
  - A non-empty list, or an explicitly set scalar value, replaces the
    default outright
- Page names, group names, and field names must match the documented schema;
  unknown names and values of the wrong type are configuration errors (the
  schema is derived from the canonical config struct — decision record
  [ADR-0005](docs/adr/0005-config-schema-reflected-from-canonical-struct.md))
- An unreadable, malformed, or schema-invalid authoritative file fails closed:
  all feature groups are hidden, lower-priority files are ignored, and
  ChairLift reports the path and cause in both its log and a persistent toast
- Changes require restarting ChairLift to take effect
