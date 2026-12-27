@updates @env.CHAIRLIFT_CAPABILITIES=image-descriptor,flatpak,brew,podman
Feature: Updates
  The Updates destination leads with the wordmark, one primary action, and one
  status line under it, with visible updates grouped by system consequences
  and apps/tools. Flatpak, Homebrew, and printer-driver checks are faked
  (fixtures/stubs_updates.py) so source rows report known states. A source
  configuration disables for the whole machine, or that this host cannot back,
  is not listed at all (#675): the page then shows only the sources it actually
  checked, so its one status line needs no qualifier. Most
  scenarios omit bootc-stage, which leaves the Operating System source
  unbacked and therefore unlisted.
  Staged-deployment scenarios enable it explicitly; the isolated container supplies
  an inert stage-helper marker and all mutations remain behind --dry-run.

  @stub.updates-flatpak-one-update @stub.updates-brew-current
  Scenario: A pending Flatpak update is summarised per source
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    And the Updates status sits directly under the primary action
    And the Updates page offers only the "Update All" action
    And the "Update All" button is sensitive
    And the "Applications" row says "1 update available"
    And the "Firefox" row says "Installed: 130.0 · Available: 131.0"
    And the update for "Firefox" is listed once with an accessible action
    And the "Developer Tools" row says "Up to date"
    And the Updates page shows no "System Components" row
    And the Updates page shows no "Operating System" row
    And the Updates sidebar badge shows "1"

  # Issue #1131: Flatpak skips an app held with `flatpak mask`, so counting it
  # made every Update All end in a failure.
  @stub.updates-flatpak-held-update @stub.updates-brew-current
  Scenario: An app the user holds at its version is not a pending update
    Given ChairLift is running
    Then the Updates status starts with "Up to date"
    And the "Applications" row says "Up to date"
    And I do not see "Firefox"
    And the Updates sidebar row shows no badge

  @stub.updates-flatpak-runtime-only @stub.updates-brew-current
  Scenario: Runtime-only updates offer both Update All and a branch-specific row action
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    And the "Applications" row says "1 update available"
    And the "Update All" button is sensitive
    And the update for "Freedesktop Platform" is listed once with an accessible action
    And the "Freedesktop Platform" row says "Installed: 25.08 · Available: 26.08"
    When I click the "Update All" button
    Then the application log contains "[DRY-RUN] Would execute: flatpak update -y --user"
    And the "Update All" button is sensitive
    When I click the "Update" button in the "Freedesktop Platform" row
    Then the application log contains "[DRY-RUN] Would execute: flatpak update -y --user org.freedesktop.Platform/x86_64/26.08"
    And the "Update" button in the "Freedesktop Platform" row is sensitive
    And the flatpak tool was never asked to "update"

  @stub.updates-printer-partial-check @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: A failed printer signature check does not hide verified driver updates
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    And the "Printer Drivers" row says "1 update available · couldn't check Ghostscript"
    And the "HPLIP" row says "Installed: aaaaaaaaaaaa · Available: bbbbbbbbbbbb"
    And the "Update All" button is sensitive

  @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: With nothing pending the shell offers a fresh check
    Given ChairLift is running
    Then the Updates status starts with "Up to date · checked at"
    And the Updates status sits directly under the primary action
    And the Updates page offers only the "Check Again" action
    And the "Applications" row says "Up to date"
    And the "Developer Tools" row says "Up to date"
    And the Updates sidebar row shows no badge
    And the action journal is empty
    And the Updates header displays the "Bluefin" logo

  @stub.updates-image-bazzite @stub.updates-flatpak-current @stub.updates-brew-current
  @env.CHAIRLIFT_CAPABILITIES=flatpak,brew,distrobox,podman,image-descriptor
  Scenario: On Bazzite the Updates header displays the Bazzite logo and hides channel switching
    Given ChairLift is running
    Then the Updates header displays the "Bazzite" logo
    And the Updates status starts with "Up to date · checked at"
    And I do not see "Get Updates Early"
    And I do not see "Graphics Driver"

  @stub.updates-image-aurora @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: On Aurora the Updates header displays the Aurora logo
    Given ChairLift is running
    Then the Updates header displays the "Aurora" logo
    And the Updates status starts with "Up to date · checked at"

  @stub.updates-image-bluefin-classic @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: On Bluefin Classic the Updates header displays the Bluefin Classic logo
    Given ChairLift is running
    Then the Updates header displays the "Bluefin Classic" logo
    And the Updates status starts with "Up to date · checked at"

  @stub.updates-image-bluefin-lts @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: On Bluefin LTS the Updates header displays the Bluefin LTS logo
    Given ChairLift is running
    Then the Updates header displays the "Bluefin LTS" logo
    And the Updates status starts with "Up to date · checked at"

  @env.CHAIRLIFT_CAPABILITIES=image-descriptor,flatpak,brew,podman,bootc-stage
  @stub.updates-bootc-staged @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: A staged deployment keeps restart in its row and says so in one status line
    Given ChairLift is running
    Then the "Operating System" row says "Ready to install on restart"
    And the "System Version" row says "Version 42.20260920.0, released 20 September 2026. Version 42.20261002.0 installs when you restart."
    And the "Restart Now" button in the "Operating System" row is sensitive
    And the Updates page offers no primary action
    And the Updates status reads "Restart to finish updating"
    And I do not see "Restart required"
    And the Updates progress bar is hidden
    When Flatpak now offers an update for Firefox
    And I click the "Refresh" button
    Then the Updates status reads "1 update available · restart needed"
    And the Updates page offers only the "Update All" action
    And the "Operating System" row says "Ready to install on restart"
    And the "Restart Now" button in the "Operating System" row is sensitive

  @stub.updates-flatpak-slow-check @stub.updates-brew-current
  Scenario: The shell reports the check while it runs, then its result
    Given ChairLift is running
    Then the Updates status reads "Checking for updates…"
    And the Updates progress bar is shown
    And the "Applications" row says "Checking for updates…"
    And the Updates page offers no primary action
    When the Flatpak update check is allowed to finish
    Then the Updates status reads "1 update available"
    And the "Applications" row says "1 update available"
    And the Updates progress bar is hidden
    And the "Update All" button is sensitive

  # The window's Activity indicator lists long-running work from any page
  # (#734); the update check is the one that runs at every start. It sits
  # in the shown page's header bar, so a narrow window that shows only the
  # page still offers it.
  @stub.updates-flatpak-slow-check @stub.updates-brew-current
  Scenario: The Activity indicator lists a running check until it finishes
    Given ChairLift is running
    When I open the "Apps" page
    Then the Activity indicator is shown
    When the window is narrowed below the sidebar breakpoint
    Then the sidebar is hidden
    And the Activity indicator is shown
    When I open the Activity indicator
    Then a dialog titled "Activity" is shown
    And the dialog says "Checking for updates"
    When the Flatpak update check is allowed to finish
    Then the dialog says "No Tasks Running"
    When I press "Escape"
    Then no dialog is shown
    And the Activity indicator is hidden

  @stub.updates-flatpak-check-fails @stub.updates-brew-current
  Scenario: A check that cannot reach the network is reported and can be retried
    Given ChairLift is running
    Then the Updates status reads "Couldn't check for updates"
    And I see "Not checked: Applications. Check your internet connection."
    And the "Applications" row says "Couldn't check for updates. Check your internet connection."
    And I do not see "Could not resolve hostname"
    And the application log contains "Could not resolve hostname"
    And the Updates page offers only the "Try Again" action
    When the Flatpak remote is reachable again
    And I click the "Try Again" button
    Then the Updates status starts with "Up to date · checked at"
    And the "Applications" row says "Up to date"
    And the Updates page offers only the "Check Again" action

  # Issue #471: a remote left behind by an uninstalled application cannot be
  # reached, but nothing installed comes from it, so it must not fail the check.
  @stub.updates-flatpak-leftover-remote @stub.updates-brew-current
  Scenario: An unreachable remote nothing installed uses does not fail the check
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    And the "Applications" row says "1 update available"
    And the "Firefox" row says "Installed: 130.0 · Available: 131.0"
    And I do not see "Unable to load summary"

  @stub.updates-flatpak-partial-check @stub.updates-brew-current
  Scenario: A failed in-use remote does not hide another remote's update
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    And the "Applications" row says "1 update available · couldn't check the test-center remote"
    And the update for "Firefox" is listed once with an accessible action
    And the Updates sidebar badge shows "1"
    And the Updates page offers only the "Update All" action
    And the "Update All" button is sensitive
    When I click the "Update" button in the "Firefox" row
    Then the application log contains "[DRY-RUN] Would execute: flatpak update -y --user org.mozilla.firefox/x86_64/stable"
    And the "Update" button in the "Firefox" row is sensitive
    And the Updates sidebar badge shows "1"
    And the "Applications" row says "1 update available · couldn't check the test-center remote"

  @stub.updates-flatpak-check-fails-locally @stub.updates-brew-current
  Scenario: A check that fails for another reason does not blame the connection
    Given ChairLift is running
    Then the Updates status reads "Couldn't check for updates"
    And I see "Not checked: Applications. Details are in the log."
    And the "Applications" row says "Couldn't check for updates. Details are in the log."
    And I do not see "Check your internet connection."
    And I do not see "no summary signatures found"
    And the application log contains "no summary signatures found"
    And the Updates page offers only the "Try Again" action

  @stub.updates-flatpak-current @stub.updates-brew-trust-check-fails
  Scenario: A failed source-trust check is not hidden as if every source were trusted
    Given ChairLift is running
    Then I see "Source Trust"
    And the "Couldn't Check for Paused Updates" row says "Check your internet connection and try again."
    And the "Retry" button in the "Couldn't Check for Paused Updates" row is sensitive
    And the application log contains "untrusted tap check failed"

  @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario Outline: <control> discovers an update that appeared after the first check
    Given ChairLift is running
    Then the Updates status starts with "Up to date"
    And the Updates sidebar row shows no badge
    When Flatpak now offers an update for Firefox
    And I click the "<control>" button
    Then the Updates status reads "1 update available"
    And the "Applications" row says "1 update available"
    And the "Firefox" row says "Installed: 130.0 · Available: 131.0"
    And the Updates sidebar badge shows "1"

    Examples:
      | control     |
      | Check Again |
      | Refresh     |

  @stub.updates-flatpak-one-update @stub.updates-brew-current
  Scenario: Update All previews only the sources with updates and keeps them pending
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    When I click the "Update All" button
    Then the application log contains "[DRY-RUN] Would execute: flatpak update -y --user"
    And I see "[DRY-RUN] Preview: updates would be installed — no changes made"
    And the "Update All" button is sensitive
    And the "Refresh" button is sensitive
    And the Updates status reads "1 update available"
    And the "Applications" row says "1 update available"
    And the application log does not contain "flatpak update -y --system"
    And the application log does not contain "Would execute: brew update"
    And the application log does not contain "Would execute: brew upgrade"
    And the flatpak tool was never asked to "update"
    And the action journal is empty

  @stub.updates-flatpak-current @stub.updates-brew-one-outdated
  Scenario: Update All previews a Homebrew refresh and upgrade without running brew
    Given ChairLift is running
    Then the Updates status reads "1 update available"
    And the "Developer Tools" row says "1 update available"
    And the "jq" row says "Installed: 1.7.1"
    When I click the "Update All" button
    Then the application log contains "[DRY-RUN] Would execute: brew update"
    And the application log contains "[DRY-RUN] Would execute: brew upgrade"
    And I see "[DRY-RUN] Preview: updates would be installed — no changes made"
    And the "Update All" button is sensitive
    And the "Developer Tools" row says "1 update available"
    And the application log does not contain "Would execute: flatpak update"
    And the brew tool was never asked to "update"
    And the brew tool was never asked to "upgrade"
    And the action journal is empty

  @config.updates-no-flatpak @stub.updates-flatpak-one-update @stub.updates-brew-current
  Scenario: A configuration-disabled source is never checked and never listed
    Given ChairLift is running
    Then the Updates status starts with "Up to date"
    And the Updates page shows no "Applications" row
    And I do not see "Disabled by administrator"
    And the "Developer Tools" row says "Up to date"
    And the Updates sidebar row shows no badge
    And the flatpak tool was never asked to "remote-ls"

  # W3-05: the Updates page's row and the Preferences switch must agree about a
  # source no preference can enable. The page now omits it (#675); Preferences,
  # where a reader goes to configure sources, still names the lock.
  @config.updates-no-flatpak @stub.updates-flatpak-one-update @stub.updates-brew-current
  Scenario: Preferences still explains a source the Updates page omits
    Given ChairLift is running
    Then the Updates page shows no "Applications" row
    When I press "<Control>comma"
    Then the Preferences "Applications" row says "Disabled by administrator"
    And the Preferences "Applications" switch is off and refuses input
    And the Preferences "Developer Tools" switch is on and accepts input

  # "Run Maintenance After Updates" stayed bound and sensitive with routine
  # cleanup disabled, offering an ON switch for a post-update phase that skips
  # every step.
  @config.config-one-group-off @stub.updates-brew-current
  Scenario: Preferences locks post-update maintenance when cleanup is disabled
    Given ChairLift is running
    When I press "<Control>comma"
    Then the Preferences "Run Maintenance After Updates" row says "Disabled by administrator"
    And the Preferences "Run Maintenance After Updates" switch is off and refuses input

  # W3-15: turning a source off in Preferences left its row "Up to date"
  # until a manual Refresh.
  @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: Turning a source off in Preferences updates its row without a Refresh
    Given ChairLift is running
    Then the "Applications" row says "Up to date"
    When I press "<Control>comma"
    And I toggle the Preferences "Applications" switch
    Then the Preferences "Applications" switch is off and accepts input
    When I press "Escape"
    Then no dialog is shown
    And the "Applications" row says "Disabled in preferences"
    And the "Developer Tools" row says "Up to date"

  # Issue #349 regressions: the Updates preferences page (buildUpdatesPage)
  # mounts beneath the update shell's sources, so automatic updates, the
  # system version, the per-source groups, and the Advanced group are part
  # of the Updates destination (docs/walkthrough.md, "Updates").

  # The automatic-updates switch reverts through guardedSwitch: a raw
  # gtk_switch_set_active re-emits ::state-set, which once journalled
  # auto-updates-disable/-enable in an endless loop from one dry-run toggle.
  @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: Turning automatic updates off in a dry run asks the helper once and keeps them on
    Given ChairLift is running
    Then the switch in the "Automatic Updates" row is on
    When I toggle the switch in the "Automatic Updates" row
    Then the action journal records "auto-updates-disable" as dry-run
    And the journalled command is "/usr/bin/pkexec /usr/bin/chairlift-helper auto-updates-disable --dry-run"
    And I see "[DRY-RUN] Preview: automatic updates would be turned off — no changes made"
    And the switch in the "Automatic Updates" row can be toggled again
    And the switch in the "Automatic Updates" row is on
    And the action journal holds exactly 1 entry

  @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: Asking for early updates in a dry run journals the channel word only and stays on stable
    Given ChairLift is running
    Then the Updates status starts with "Up to date · checked at"
    And the switch in the "Get Updates Early" row is off
    When I toggle the switch in the "Get Updates Early" row
    Then the action journal records "channel-switch" as dry-run
    And the journalled command is "/usr/bin/pkexec /usr/bin/chairlift-helper channel-switch testing --dry-run"
    And I see "[DRY-RUN] Preview: would switch to the testing channel — no changes made"
    And the switch in the "Get Updates Early" row can be toggled again
    And the switch in the "Get Updates Early" row is off
    And the action journal holds exactly 1 entry

  # W4: switching channel replaces the operating system, so the update shell
  # admits it like a stage; a click it refuses says why rather than racing
  # a check or an update run's own staging.
  @stub.updates-flatpak-slow-check @stub.updates-brew-current
  Scenario: Asking for early updates while a check runs is refused with an explanation
    Given ChairLift is running
    Then the Updates status reads "Checking for updates…"
    When I toggle the switch in the "Get Updates Early" row
    Then I see "Wait for the current update to finish."
    And the switch in the "Get Updates Early" row is off
    And the action journal is empty

  @stub.updates-image-dakota-stable @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: Switching to the recommended graphics driver in a dry run journals the driver word and restores the button
    Given ChairLift is running
    Then the Updates status starts with "Up to date · checked at"
    And the "Graphics Driver" row says "Switch to the NVIDIA (proprietary) driver for NVIDIA + Intel graphics. Requires a restart."
    When I click the "Switch" button in the "Graphics Driver" row
    Then the action journal records "driver-switch" as dry-run
    And the journalled command is "/usr/bin/pkexec /usr/bin/chairlift-helper driver-switch nvidia --dry-run"
    And I see "[DRY-RUN] Preview: would switch to the NVIDIA (proprietary) image — no changes made"
    And the "Switch" button in the "Graphics Driver" row is sensitive

  @stub.updates-bootc-booted @stub.updates-flatpak-current @stub.updates-brew-current
  Scenario: The system version is read from the booted deployment
    Given ChairLift is running
    Then the "System Version" row says "Version 42.20260920.0, released 20 September 2026."

  @stub.updates-flatpak-one-update @stub.updates-brew-current
  Scenario: Updating one app from its row in a dry run previews that app only and restores the row
    Given ChairLift is running
    Then the "Firefox" row says "Installed: 130.0 · Available: 131.0"
    And the update for "Firefox" is listed once with an accessible action
    When I click the "Update" button in the "Firefox" row
    Then the application log contains "[DRY-RUN] Would execute: flatpak update -y --user org.mozilla.firefox/x86_64/stable"
    And I see "[DRY-RUN] Preview: Firefox would be updated — no changes made"
    And the "Update" button in the "Firefox" row is sensitive
    And the flatpak tool was never asked to "update"

  @stub.updates-flatpak-current @stub.updates-brew-one-outdated
  Scenario: Checking Homebrew for new versions in a dry run previews the refresh and restores the button
    Given ChairLift is running
    When I click the "Check" button in the "Developer Tools" row
    Then the application log contains "[DRY-RUN] Would execute: brew update"
    And the "Check" button in the "Developer Tools" row is sensitive
    And the "jq" row says "Installed: 1.7.1"
    And the update for "jq" is listed once with an accessible action
    And the brew tool was never asked to "update"

  @stub.updates-flatpak-current @stub.updates-brew-sources-fail
  Scenario: A failed source discovery remains visible and can be retried
    Given ChairLift is running
    Then the "Couldn't Check for Paused Updates" row says "Check your internet connection and try again."
    When software source discovery is reachable again
    And I click the "Retry" button in the "Couldn't Check for Paused Updates" row
    Then I do not see "Couldn't Check for Paused Updates"

  @stub.updates-flatpak-current @stub.updates-brew-untrusted
  Scenario: Trust remains reachable without opening an update disclosure
    Given ChairLift is running
    Then the "vendor/tap" row says "Updates paused for 1 item."
    When I click the "Trust Source…" button in the "vendor/tap" row
    Then a dialog titled "Trust Software from vendor/tap?" is shown
    And the dialog says "Trusts 1 item from vendor/tap"
    When I choose "Trust Source" in the dialog
    Then the application log contains "[DRY-RUN] Would execute: brew trust --formula vendor/tap/example"
    And the "Trust Source…" button in the "vendor/tap" row is sensitive
    And the "vendor/tap" row says "Updates paused"
    And the brew tool was never asked to "trust"

  @stub.updates-flatpak-current @stub.updates-brew-untrusted
  Scenario: Trusting one program from a source in a dry run previews that program only
    Given ChairLift is running
    When I expand the "vendor/tap" list under "Source Trust"
    Then the "example" row says "Updates paused. Trust to allow updates."
    When I click the "Trust…" button in the "example" row
    Then a dialog titled "Trust example from vendor/tap?" is shown
    When I choose "Trust" in the dialog
    Then the application log contains "[DRY-RUN] Would execute: brew trust --formula vendor/tap/example"
    And the "Trust…" button in the "example" row is sensitive
    And the "example" row says "Updates paused."
    And the brew tool was never asked to "trust"
