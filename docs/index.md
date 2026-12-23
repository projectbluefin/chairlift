# Control Center

Control Center is a GTK4/Libadwaita system management GUI for [Bluefin](https://github.com/projectbluefin/bluefin), written in Go using [puregotk](https://codeberg.org/puregotk/puregotk) bindings (no CGO). It provides a unified interface for managing Homebrew applications, Homebrew and Flatpak updates, bootc system updates, system features (via updex), and maintenance tasks.

The project, its repository, and its binaries are named ChairLift; Control
Center is the name the product ships under, so the paths, package names, and
application ID on this page keep the code name deliberately (see
[ADR-0012](adr/0012-ship-as-control-center-keep-chairlift-code-name.md)).

The UI is YAML-configuration-driven, making it portable to other Linux distributions by toggling feature groups on or off.

This page is the user-facing overview. Contributor- and agent-facing
documentation — architecture, ADRs, specs, and plans — is indexed in
[docs/README.md](README.md), with
[docs/design/overview.md](design/overview.md) as the architecture entry
point.

## Pages

Control Center has eight primary destinations, in sidebar order (with **Hardware**
shown only on supported ASUS laptops and Framework systems). Both Apps
groups are enabled in the shipped [`config.yml`](../config.yml); their controls
require Homebrew. This inventory describes the available surface, not controls
guaranteed on every host.

| Page | Description |
|------|-------------|
| **Updates** | Update everything in one action or per provider: stage bootc system updates, apply Flatpak updates, upgrade Homebrew packages, trust Homebrew taps, read the booted/staged system version, roll back to the previous deployment, and switch release channel or graphics-driver variant. |
| **Apps** | App Collections first (checkbox selection with a unified Install button), then Installed Apps (installed casks), Command-Line Tools (explicitly requested formulae), and Backup with the Export App List row (a Brewfile export). Installed packages offer uninstall and formula pin/unpin actions. No Flatpak inventory, external catalog launcher, or package search. |
| **Agents** | Agent Mode: run a language model on this computer (llmman); Troubleshooting: set up Goose Desktop with read-only Linux tools and launch it on that model; and contribute to Bluefin. |
| **Features** | Distribution features, a Developer Mode detail with WSL, Docker, and seven native Development Apps install rows (ublue-os Homebrew Visual Studio Code, VSCodium, JetBrains Toolbox; system FlatPark Grok Build and Antigravity; system Flathub Lapce and Zed), the image-only Game Mode switch, and printer applications for this computer. Sublime Text is deliberately excluded for now by user approval. |
| **Hardware** | Conditional OEM hardware enablement for ASUS laptops (`asusctl-linux`, ROG Control Center, `asusd.service`, and ASUS logo) and Framework computers (`framework-tool`, wallpapers, top-bar logo, and GNOME/WirePlumber defaults); hidden everywhere else. |
| **Livery** | Choose your profile picture and the marks shown on the app launcher button, the top-bar menu, and Files. |
| **Maintenance** | Free Up Space, run administrator-configured maintenance scripts, and view System Reset status (informational Factory Reset status while upstream composefs reset support is pending). |
| **Help** | Links to the project website, issue tracker, and community documentation, plus system diagnostics. |

A functional page is omitted when all of its groups are disabled. Help is
always retained so the window always has a valid destination.

## Keyboard Shortcuts

| Shortcut | Action |
|----------|--------|
| `Ctrl+,` | Preferences |
| `Ctrl+Q` | Quit |
| `Ctrl+?` | Show shortcuts dialog |
| `Alt+1` … `Alt+N` | Open the first through Nth visible page in sidebar order; omitted pages leave no gaps |
| `F1` | Help |
| `F10` | Open the main menu |
| `Escape` | Close the shortcuts dialog |

## Command-Line Flags

| Flag | Description |
|------|-------------|
| `--dry-run`, `-d` | Run without making any changes to the system. Propagated to all package manager wrappers. |
| `--first-run`, `--setup`, `-s` | Start the same explicit Hardware (when supported) → Livery → Features → Apps → Agents tour on existing page controls. A running tour retains its current step. Ordinary activation never starts setup. |
| `--ask-bluefin` | Launch Goose Desktop with the active model when Agent Mode is ready, or open Control Center to the Agents page naming the missing requirement. |
| `--prompt-file PATH` | With `--ask-bluefin`, open Goose with the text in `PATH` (a regular UTF-8 file of at most 4 KiB) prefilled as the first message. When Goose is not ready yet, the prompt is kept until Goose is opened from the Agents page. |
| `--dx-mode` | Open Control Center directly to the Developer Mode detail under Features. |
| `--features` | Open Control Center directly to the Features page. |

## Optional Dependencies

Runtime visibility depends on the group:

- bootc status/staging groups are hidden
  when their tool-specific runtime gates fail;
- the Homebrew untrusted-taps group stays hidden unless actionable taps exist;
- Agents is hidden where Homebrew is absent, because Agent Mode installs
  llmman through it;
- Apps requires Homebrew; an Updates source whose backing tool is absent is
  omitted from the page by the capability floor, as is one configuration
  excludes for the whole machine; a tool that is
  present but fails reports the failure in its row;
- Features hides its optional-features group when Updex lists none, and keeps
  it with an error description when the listing fails;
- Livery hides its top-bar section on KDE Plasma or when the Custom Command
  Menu extension is not installed;
- Maintenance's "Free Up Space" action is shown when its configuration group
  is enabled. The cleanup runner skips absent providers rather than asking
  the user to choose a package manager.

Page omission uses configuration composed with the host capability floor.
Runtime readiness checks remain separate and may hide or explain individual
controls after construction. See the [configuration reference](reference.md).

| Tool | Used For |
|------|----------|
| Homebrew | Package management (formulae, casks, bundles) |
| Flatpak | Updates, Development Apps, Compass, wallpaper setup, optional Pulp installation, and maintenance/reset operations; no Game Mode mutations, Apps inventory or catalog launcher |
| bootc + `/usr/libexec/bootc-update-stage` | Staged bootc system updates |
| Updex | System feature toggles |
| llmman (installed by Agent Mode through Homebrew) | The Agents page's local model server |
| `uupd.timer` systemd unit | The automatic-updates switch. ChairLift reads the unit's state and enables or masks it (masking and unmasking `uupd-resume.timer` alongside, when present); it never executes the `uupd` binary |

## Building

```bash
make build
```

This produces three binaries in `build/`:

- `chairlift` — the main application
- `chairlift-updex-helper` — privileged helper for updex write operations
- `chairlift-helper` — privileged helper for Bluefin-family system writes

All are built with `CGO_ENABLED=0`.

### Installation

Control Center is distributed through Homebrew only: the cask installs the
GoReleaser release archive, `chairlift_<version>_linux_<arch>.tar.gz`. There
are no deb, rpm, or apk packages.

The Homebrew cask installs in user scope and cannot place root-owned files, so
the same archive also carries the privileged pieces: `chairlift-updex-helper`,
`chairlift-helper`, the bootc, updex, and ublue PolicyKit policies in `data/`,
`config.yml`, and `channels.example.yml`. An OS image that wants the
privileged features installs, from that archive, the helpers at
`/usr/bin/chairlift-updex-helper` and `/usr/bin/chairlift-helper` and the
policies at
`/usr/share/polkit-1/actions/io.projectbluefin.chairlift.bootc.policy`,
`/usr/share/polkit-1/actions/io.projectbluefin.chairlift.updex.policy`, and
`/usr/share/polkit-1/actions/io.projectbluefin.chairlift.ublue.policy`. Bootc
staging additionally requires the image to provide its trusted implementation
at `/usr/libexec/bootc-update-stage`; ChairLift does not supply one.

From a source checkout:

```bash
sudo make install
```

Installs binaries, desktop file, icons, PolicyKit policies, both privileged
helpers, maintainer configuration defaults, and the documented channel-table
example (`/usr/share/doc/chairlift/channels.example.yml`) and compiled GSettings
schemas to `PREFIX`
(default `/usr`). The maintainer configuration is installed at
`/usr/share/chairlift/config.yml`; `/etc/chairlift/config.yml` is reserved for
administrator overrides and is never created or overwritten by ChairLift's
install paths. PolicyKit integration requires the default prefix.

### Development

The [quality dashboard](quality.md) links to live CI, coverage, build-artifact,
and release signals and explains how to reproduce the enforced checks locally.
The [PR metrics definition](metrics.md) explains the outcome query and its
agent-provenance limits.

```bash
make run      # Build and run with --dry-run
make dev      # Debug build with race detector
make test     # Run tests
make lint     # Run golangci-lint
```
