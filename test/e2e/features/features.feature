@features
Feature: Features page — Developer Mode, WSL Mode, Docker, Game Mode, Printers, and Compass
  Optional tools are explicit choices. Package disclosures are informational:
  expanding a row must never toggle it or start setup. Docker is rootful system
  Docker that a fixed administrator-authorized helper installs from verified
  Homebrew bottles, plus the user's Homebrew command-line tools. Enabling WSL
  Mode first enables Developer Mode when needed; Docker needs only its own
  administrator approval. Dry runs restore every control and preserve observed
  installed state.

  @stub.bluefin-cli-missing-tools @env.SHELL=/bin/bash
  Scenario: Missing tools do not hide an installed Bash hook or block its removal
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Bluefin CLI" row is on
    When I toggle the switch in the "Bluefin CLI" row
    Then the application log contains "[DRY-RUN] Would disable Bluefin CLI for Bash"
    And the switch in the "Bluefin CLI" row is on

  @stub.apps-brew @env.SHELL=/bin/bash
  Scenario: Bluefin CLI is one Bash-only switch whose preview preserves installed state
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Bluefin CLI" row is off
    When I expand the "Bluefin CLI" row with the keyboard
    Then I see "projectbluefin/tap/gnomad"
    And Homebrew was never asked to "bundle install"
    When I toggle the switch in the "Bluefin CLI" row
    Then the application log contains "[DRY-RUN] Would enable Bluefin CLI for Bash"
    And the switch in the "Bluefin CLI" row is off
    And the home directory has no ".bashrc"

  @stub.features-standard-image @stub.updates-bootc-booted
  @stub.features-gaming-none @stub.features-developer
  Scenario: Docker discloses its system and command-line Homebrew formulae without enabling anything
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I record the Features switches and mutation evidence
    Then each Features switch is named and separately keyboard reachable
    And I expand the "Docker" package disclosure with the keyboard
    Then the "Docker" package disclosure shows exactly
      | package        |
      | docker-engine  |
      | containerd     |
      | runc           |
      | tini           |
      | libpathrs      |
      | libseccomp     |
      | docker         |
      | docker-buildx  |
      | docker-compose |
    And the "Docker" package disclosure is informational
    And expanding disclosures changes no Features switch and requests no mutation
    And the Features page shows no "Setup Activity" group

  @stub.features-standard-image @stub.updates-bootc-booted
  @stub.features-gaming-none @stub.features-developer
  Scenario: Both WSL engines disclose only the packages their selected backend installs
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I record the Features switches and mutation evidence
    And I expand the "WSL Mode" package disclosure with the keyboard
    Then the "WSL Mode" package disclosure shows exactly
      | package          |
      | frostyard/tap/nsl |
    And the "WSL Mode" package disclosure is informational
    When I choose the "Lima" WSL engine
    Then the "WSL Mode" package disclosure shows exactly
      | package |
      | lima    |
    And the "WSL Mode" package disclosure is informational
    When I choose the "Built-in" WSL engine
    Then the "WSL Mode" package disclosure shows exactly
      | package          |
      | frostyard/tap/nsl |
    And expanding disclosures changes no Features switch and requests no mutation
    And the fake nsl was never asked to "run"
    And the fake limactl was never asked to "shell"

  @stub.features-standard-image @stub.updates-bootc-booted
  @stub.features-gaming-none @stub.features-developer
  Scenario: Developer Mode describes itself once, on the page and not again on its group
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then I see "Tools for building and running software on this computer." exactly once

  @stub.features-standard-image @stub.updates-bootc-booted
  @config.apps-bundles @stub.features-gaming-none @stub.features-developer
  Scenario: Default Developer Mode discloses the Dev Container CLI but no optional installations
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I record the Features switches and mutation evidence
    And I expand the "Developer Mode" package disclosure with the keyboard
    Then the "Developer Mode" package disclosure shows exactly
      | package      |
      | devcontainer |
    And the "Developer Mode" package disclosure is informational
    And expanding disclosures changes no Features switch and requests no mutation

  @stub.features-standard-image @stub.updates-bootc-booted
  @config.features-packages @stub.features-gaming-none @stub.features-developer @stub.features-developer-packages
  Scenario: Developer Mode discloses Pulp and every configured developer collection entry
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I record the Features switches and mutation evidence
    And I expand the "Developer Mode" package disclosure with the keyboard
    And I expand the "Dakota dev flatpaks" package disclosure with the keyboard
    Then the "Developer Mode" package disclosure shows exactly
      | package                              |
      | devcontainer                         |
      | org.gnome.gitlab.cheywood.Pulp         |
      | just                                 |
      | visual-studio-code                   |
      | io.podman_desktop.PodmanDesktop       |
    And the "Developer Mode" package disclosure is informational
    And the developer feed disclosure shows its manual-import file location
    And expanding disclosures changes no Features switch and requests no mutation
    And the Developer feed onboarding never starts

  @stub.features-standard-image @stub.updates-bootc-booted
  @developer-collections @config.apps-bundles @stub.features-gaming-none @stub.features-developer @stub.apps-brew @stub.apps-collections
  Scenario: Developer collections are collapsed and only disclose packages when expanded
    Given ChairLift is running
    When I open the "Features" page
    Then Gaming is the first Features preference group
    And the Features page shows no "Setup Activity" group
    And I do not see "Enhanced Terminal Bling"
    And I do not see "Monospace Fonts"
    When I record the Features switches and mutation evidence
    And I open the Developer Mode detail
    And I expand the "Developer Mode" list under "Developer"
    Then I do not see "Enhanced Terminal Bling"
    And the "Select All in Monospace Fonts" button is sensitive
    And the "Install" button in the "Developer Collections" row is sensitive
    And the "Monospace Fonts" row says "Fixed-width fonts made for reading code. Includes 3 apps and tools."
    When I expand the "Monospace Fonts" list under "Developer"
    Then the "Monospace Fonts" list under "Developer" shows exactly
      | title               |
      | font-fira-code      |
      | font-jetbrains-mono |
      | font-hack           |
    And the "font-fira-code" row says "from Homebrew · Description unavailable"
    And expanding disclosures changes no Features switch and requests no mutation
    And Homebrew was never asked to "bundle install"
    And every visible action control has an accessible name and an action

  @stub.features-standard-image @stub.updates-bootc-booted
  @developer-collections @config.apps-bundles @stub.features-gaming-none @stub.features-developer @stub.apps-brew @stub.apps-collections
  Scenario: An explicit developer font install leaves Apps collections and Developer Mode unchanged
    Given ChairLift is running
    When I open the "Features" page
    And I record the Features switches and mutation evidence
    And I open the Developer Mode detail
    And I expand the "Developer Mode" list under "Developer"
    When I click the "Select All in Monospace Fonts" button
    And I click the "Install" button in the "Developer Collections" row
    Then a toast on the Features page says "[DRY-RUN] Preview: selected apps would be installed — no changes made"
    And Homebrew collection previews are exactly
      | file               |
      | fonts-dev.Brewfile |
    And the "Install" button in the "Developer Collections" row is sensitive
    And the "Select All in Monospace Fonts" button is insensitive
    And the Developer Mode switch returns to its restored state
    And the action journal is empty
    And the Features page shows no "Setup Activity" group
    And Homebrew was never asked to "bundle install"
    When I click the "Install" button in the "Developer Collections" row
    Then Homebrew collection previews are exactly
      | file               |
      | fonts-dev.Brewfile |
      | fonts-dev.Brewfile |
    And the "Install" button in the "Developer Collections" row is sensitive
    And the Developer Mode switch returns to its restored state
    And the action journal is empty
    When I open the "Apps" page
    Then I do not see "Enhanced Terminal Bling"
    And I do not see "Monospace Fonts"
    And the "Select All in Fonts" button is sensitive
    And the "Install" button in the "Install Selected" row is sensitive

  @developer-collections @config.apps-bundles @stub.features-gaming-none @stub.features-developer @stub.apps-brew-developer-installed @stub.apps-collections
  Scenario: Installed developer collections preserve their observed state in a no-selection install
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I expand the "Developer Mode" list under "Developer"
    Then I do not see "Enhanced Terminal Bling"
    And the "Monospace Fonts" row says "Fixed-width fonts made for reading code. Includes 3 apps and tools. (Installed)"
    And the "Select All in Monospace Fonts" button is insensitive
    When I expand the "Monospace Fonts" list under "Developer"
    Then the "font-fira-code" entry checkbox is checked
    And the "font-fira-code" entry checkbox is insensitive
    And the "font-jetbrains-mono" entry checkbox is checked
    And the "font-jetbrains-mono" entry checkbox is insensitive
    And the "font-hack" entry checkbox is checked
    And the "font-hack" entry checkbox is insensitive
    When I click the "Install" button in the "Developer Collections" row
    Then a toast on the Features page says "No apps selected to install."
    And the "Install" button in the "Developer Collections" row is sensitive
    And the application log previews no "brew bundle install"
    And Homebrew was never asked to "bundle install"
    And the action journal is empty

  @developer-collections @config.features-no-collections @stub.features-gaming-none @stub.features-developer @stub.apps-brew @stub.apps-collections
  Scenario: Disabling collections also removes the relocated developer controls
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I expand the "Developer Mode" list under "Developer"
    Then I do not see "Developer Collections"
    And I do not see "Enhanced Terminal Bling"
    And I do not see "Monospace Fonts"
    And the action journal is empty

  @developer-collections @config.apps-bundles @stub.features-gaming-none @stub.features-developer @stub.apps-collections @env.CHAIRLIFT_CAPABILITIES=image-descriptor,flatpak
  Scenario: Developer collections retain their Homebrew capability floor
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    And I expand the "Developer Mode" list under "Developer"
    Then I do not see "Developer Collections"
    And I do not see "Enhanced Terminal Bling"
    And I do not see "Monospace Fonts"
    And the action journal is empty

  @stub.features-gaming-image @stub.features-gaming-none @stub.features-devmenu
  Scenario: Showing Game Mode and Developer Mode runs no mutation
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And I do not see "IDEs and terminal editors"
    And the application log does not contain "brew install devcontainer"
    When I click the "Back to Features" button
    Then the switch in the "Game Mode" row is on
    And the action journal is empty
    And the fake flatpak was never asked to "install"
    And the fake flatpak was never asked to "uninstall"
    And the fake dconf was never asked to "dump"

  @stub.features-standard-image @stub.updates-bootc-booted
  @developer-detail-smoke @stub.features-gaming-none @stub.features-devmenu
  Scenario: Developer detail offers native IDE installs and keeps its activity separate from Gaming
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And Development Apps offers exactly these native IDE rows
      | name               | source   | remote   |
      | Lapce              | Flatpak  | Flathub  |
      | Visual Studio Code | Homebrew |          |
      | VSCodium           | Homebrew |          |
      | Grok Build         | Flatpak  | FlatPark |
      | JetBrains Toolbox  | Homebrew |          |
      | Antigravity        | Flatpak  | FlatPark |
      | Zed                | Flatpak  | Flathub  |
    When I capture the Developer Mode detail evidence
    And I toggle the switch in the "Developer Mode" row
    Then the Developer Mode change is journalled as a dry run of the fixed helper
    And the Developer Mode switch returns to its restored state
    And Setup activity is the first Developer preference group
    And the direct Developer activity matches the previewed action
    When I capture the Developer Mode detail evidence
    And I click the "Back to Features" button
    Then the Features page shows no "Setup Activity" group
    And the switch in the "Game Mode" row accepts input
    When I toggle the switch in the "Game Mode" row
    Then a dialog titled "Game Mode Requires a Restart" is shown
    And I see "Switches to the gaming system image with built-in Steam, Gamescope, and the Open Gaming Collective kernel. Requires a restart."
    When I choose "Cancel" in the dialog
    Then the switch in the "Game Mode" row is off
    And the Features page shows no "Setup Activity" group
    When I open the Developer Mode detail
    Then the direct Developer activity matches the previewed action

  @stub.features-gaming-none @stub.features-devmenu
  Scenario: Developer Mode previews the fixed helper and restores the switch
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    When I toggle the switch in the "Developer Mode" row
    Then the Developer Mode change is journalled as a dry run of the fixed helper
    And the Developer Mode preview toast is shown
    And the Developer Mode switch returns to its restored state
    And the Dev Container CLI install is previewed only when enabling
    And the Virtual Machine Manager setup is previewed only when enabling
    And Setup activity is the first Developer preference group
    And the direct Developer activity matches the previewed action
    And Setup activity has no running progress or fabricated percentage

  @stub.features-gaming-none @stub.features-devmenu
  Scenario: Developer Mode previews only the two Custom Command Menu entries
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    When I toggle the switch in the "Developer Mode" row
    Then the Custom Command Menu change is previewed for the two developer entries only
    And the fake dconf was never asked to "write"
    And the fake dconf was never asked to "reset"

  @config.features-feeds @stub.features-gaming-none
  Scenario: A dry-run Developer Mode change starts no feed onboarding
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    When I toggle the switch in the "Developer Mode" row
    Then the Developer Mode preview toast is shown
    And the Developer feed onboarding never starts

  @config.features-packages @stub.features-gaming-none @stub.features-developer @stub.features-developer-packages
  Scenario: Previewing Developer Mode never runs optional Pulp feeds or collection installations
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    When I toggle the switch in the "Developer Mode" row
    Then the Developer Mode change is journalled as a dry run of the fixed helper
    And the Developer Mode preview toast is shown
    And the Developer Mode switch returns to its restored state
    And the Dev Container CLI install is previewed only when enabling
    And the Virtual Machine Manager setup is previewed only when enabling
    And the direct Developer activity matches the previewed action
    And the Developer feed onboarding never starts
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer
  Scenario: Disabling a running WSL machine previews stop without deleting data
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And I expand the "WSL Mode" package disclosure with the keyboard
    Then I see "Virtual Machine Engine"
    And the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    When I toggle the switch in the "WSL Mode" row
    Then the application log contains "would stop the ubuntu or debian nsl machine WSL Mode manages"
    And the switch in the "WSL Mode" row is on
    And the switch in the "WSL Mode" row accepts input
    And the fake nsl was never asked to "shutdown"
    And the fake nsl was never asked to "remove"
    And the fake nsl was never asked to "run"
    And the fake nsl was never asked to "stop"
    And the fake limactl was never asked to "shell"
    And the action journal is empty
    And the Developer Mode switch returns to its restored state
    And Setup activity shows these stage statuses
      | stage             | status  |
      | Tools and Service | Preview |
      | Verify Setup      | Preview |
    And Setup activity has no Developer access stage
    And Setup activity has no running progress or fabricated percentage

  @stub.features-gaming-none @stub.features-developer @stub.features-wsl-unreadable
  Scenario: A failed initial NSL inventory keeps NSL selected despite an existing Lima guest
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the "WSL Mode" row says "Couldn't check your Linux virtual machine."
    And the "Recheck" button in the "WSL Mode" row is sensitive
    When I expand the "WSL Mode" package disclosure with the keyboard
    Then the "WSL Mode" package disclosure shows exactly
      | package          |
      | frostyard/tap/nsl |
    When I click the "Details" button in the "WSL Mode" row
    Then a dialog titled "WSL Mode Details" is shown
    And the dialog says "inventory unavailable"
    When I choose "Close" in the dialog
    And the WSL observation changes to "healthy"
    And I click the "Recheck" button in the "WSL Mode" row
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    And the switch in the "WSL Mode" row accepts input
    And the WSL diagnostic is cleared
    And the fake nsl was never asked to "run"
    And the fake limactl was never asked to "shell"

  @stub.features-gaming-none @stub.features-developer @stub.features-wsl-recheck
  Scenario: A missing-disk inventory error is shown and cleared after a successful recheck
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    When the WSL observation changes to "fail-list-disk"
    And I click the "Recheck" button in the "WSL Mode" row
    Then the "WSL Mode" row says "Couldn't check your Linux virtual machine."
    And the switch in the "WSL Mode" row is on
    And the switch in the "WSL Mode" row accepts input
    And the "Recheck" button in the "WSL Mode" row is sensitive
    When I click the "Details" button in the "WSL Mode" row
    Then a dialog titled "WSL Mode Details" is shown
    And the dialog says "creating ubuntu failed; nothing was kept: lstat /home/tester/.local/share/nsl/vm/data.raw: no such file or directory; the requested service state is not ready"
    When I choose "Close" in the dialog
    And the WSL observation changes to "healthy"
    And I click the "Recheck" button in the "WSL Mode" row
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    And the WSL diagnostic is cleared
    And the fake nsl was never asked to "run"
    And the fake limactl was never asked to "shell"
    And the fake nsl was never asked to "remove"
    And the fake nsl was never asked to "shutdown"

  @stub.features-gaming-none @stub.features-developer @stub.features-wsl-recheck
  Scenario: A failed WSL inventory preserves its running display and still offers a stop preview
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    When the WSL observation changes to "fail-list"
    And I click the "Recheck" button in the "WSL Mode" row
    Then the "WSL Mode" row says "Couldn't check your Linux virtual machine."
    And the "Recheck" button in the "WSL Mode" row is sensitive
    And the switch in the "WSL Mode" row is on
    And the switch in the "WSL Mode" row accepts input
    When I toggle the switch in the "WSL Mode" row
    Then the application log contains "would stop the ubuntu or debian nsl machine WSL Mode manages"
    And the switch in the "WSL Mode" row is on
    And the switch in the "WSL Mode" row accepts input
    When I click the "Details" button in the "WSL Mode" row
    Then a dialog titled "WSL Mode Details" is shown
    And the dialog says "inventory unavailable"
    When I choose "Close" in the dialog
    And the WSL observation changes to "healthy"
    And I click the "Recheck" button in the "WSL Mode" row
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    And the WSL diagnostic is cleared
    And the fake nsl was never asked to "run"
    And the fake nsl was never asked to "stop"
    And the fake nsl was never asked to "remove"
    And the fake nsl was never asked to "shutdown"
    And the action journal is empty

  @stub.features-gaming-none @stub.features-developer @stub.features-wsl-recheck
  Scenario: A failed Lima read never borrows NSL's last confirmed running display
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    When I expand the "WSL Mode" package disclosure with the keyboard
    And the WSL observation changes to "fail-lima-list"
    And I choose the "Lima" WSL engine
    Then the "WSL Mode" row says "Couldn't check the Ubuntu virtual machine."
    And the switch in the "WSL Mode" row is off
    And the "Recheck" button in the "WSL Mode" row is sensitive
    When I click the "Details" button in the "WSL Mode" row
    Then a dialog titled "WSL Mode Details" is shown
    And the dialog says "Lima inventory unavailable"
    When I choose "Close" in the dialog
    And I choose the "Built-in" WSL engine
    Then the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    And the WSL diagnostic is cleared
    And the fake nsl was never asked to "run"
    And the fake limactl was never asked to "shell"

  @stub.features-gaming-none @stub.features-developer
  Scenario: Stopping Lima previews data-preserving shutdown without changing Developer Mode
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    When I expand the "WSL Mode" package disclosure with the keyboard
    And I choose the "Lima" WSL engine
    Then the "Recheck" button in the "WSL Mode" row is sensitive
    And the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    When I click the "Recheck" button in the "WSL Mode" row
    Then the "Recheck" button in the "WSL Mode" row is sensitive
    And the "WSL Mode" row says "Running — shell readiness is not checked in preview."
    And the switch in the "WSL Mode" row is on
    And the WSL diagnostic is cleared
    And the switch in the "WSL Mode" row accepts input
    When I toggle the switch in the "WSL Mode" row
    Then the application log contains "would disable Ubuntu autostart and stop the VM without deleting data"
    And the switch in the "WSL Mode" row is on
    And the switch in the "WSL Mode" row accepts input
    And the Developer Mode switch returns to its restored state
    And Setup activity has no Developer access stage
    And the action journal is empty
    And the fake nsl was never asked to "run"
    And the fake limactl was never asked to "shell"
    And the fake limactl was never asked to "stop"
    And the fake limactl was never asked to "delete"
    And the fake limactl was never asked to "autostart"

  @stub.features-gaming-none @stub.features-developer @stub.features-devmenu
  Scenario: System Docker previews its own fixed helper and stays retryable
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    And the "Docker" row says "Starts Docker for all accounts. Requires your administrator password."
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And I see "[DRY-RUN] Preview: Docker — no changes made"
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And Setup activity is the first Developer preference group
    And Setup activity shows these stage statuses
      | stage             | status  |
      | Tools and Service | Preview |
      | Verify Setup      | Preview |
      | VS Code Setup     | Preview |
    And Setup activity has no Developer access stage
    And Setup activity has no running progress or fabricated percentage
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 2 times
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And the Docker command-line tools are previewed from Homebrew 2 times
    And the Docker activity contains only this run's stages
    And the Features CLI fixtures received no mutation commands
    And the systemctl tool was never asked to mutate

  @stub.features-gaming-none @stub.features-developer @stub.features-devmenu
  Scenario: Setup activity exposes real pending reads and retries a failed preview without changing switches
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    When Docker's system-unit check is held before failing
    And I toggle the switch in the "Docker" row
    Then Setup activity is the first Developer preference group
    And Setup activity shows these stage statuses
      | stage             | status   |
      | Tools and Service | Preview  |
      | Verify Setup      | Working… |
      | VS Code Setup     | Waiting  |
    And Setup activity shows running progress without a percentage
    And the switch in the "Developer Mode" row refuses input
    And the switch in the "Docker" row refuses input
    When I release Docker's failed system-unit check
    Then Setup activity shows these stage statuses
      | stage             | status  |
      | Tools and Service | Preview |
      | Verify Setup      | Failed  |
      | VS Code Setup     | Preview |
    And Setup activity has no running progress or fabricated percentage
    And the "Retry" button is sensitive
    And the switch in the "Docker" row is off
    And the Developer Mode switch returns to its restored state
    When Docker's system-unit check is available again
    And I click the "Retry" button
    Then system Docker enable is previewed 2 times
    And Setup activity shows these stage statuses
      | stage             | status  |
      | Tools and Service | Preview |
      | Verify Setup      | Preview |
      | VS Code Setup     | Preview |
    And the "Retry" button is not shown
    And Setup activity has no running progress or fabricated percentage
    And the Docker activity contains only this run's stages
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And the systemctl tool was never asked to mutate
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer
  Scenario: Docker previews native VS Code setup without creating user configuration
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And VS Code setup is previewed without editing user settings
    And the switch in the "Docker" row is off
    And the Developer Mode switch returns to its restored state
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer @stub.features-vscode-settings
  Scenario: Docker's editor preview preserves existing VS Code JSONC byte for byte
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And VS Code setup is previewed without editing user settings
    And the switch in the "Docker" row is off
    And the Developer Mode switch returns to its restored state

  @stub.features-gaming-none @stub.features-developer @stub.features-vscode-bad-marker
  Scenario: An editor preview failure never claims Docker access changed or leaks raw diagnostics
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And the editor preview failure reports that no Docker changes were made
    And Setup activity shows these stage statuses
      | stage             | status  |
      | Tools and Service | Preview |
      | Verify Setup      | Preview |
      | VS Code Setup     | Failed  |
    And Setup activity has no running progress or fabricated percentage
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-active
  Scenario: An unresponsive system Docker daemon remains stoppable in preview without demoting Developer Mode
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row is on
    And the switch in the "Docker" row accepts input
    And the "Docker" row says "Docker is running, but isn't responding."
    When I toggle the switch in the "Docker" row
    Then system Docker disable is previewed 1 time
    And the switch in the "Docker" row is on
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And Setup activity has no Developer access stage
    And the fake brew was never asked to "uninstall"
    And the Features CLI fixtures received no mutation commands
    And the systemctl tool was never asked to mutate

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-missing
  Scenario: Docker that is not installed yet is offered as an administrator-approved Homebrew install
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And I see "Docker"
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the "Docker" row says "Installs Docker for all accounts. Requires your administrator password."
    And the action journal is empty
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And the Docker command-line tools are previewed from Homebrew 1 time
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And the Features CLI fixtures received no mutation commands
    And the systemctl tool was never asked to mutate

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-no-access
  Scenario: A running Docker this account cannot use is off and offers to grant access
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the "Docker" row says "Docker is running, but your account can't use it yet. Turn this on to get access."
    And the action journal is empty
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And the Features CLI fixtures received no mutation commands
    And the systemctl tool was never asked to mutate

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-rootless
  Scenario: Enabling system Docker previews retiring the rootless Docker an earlier release set up
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And retiring the earlier rootless Docker is previewed without touching it
    And the switch in the "Docker" row is off
    And the Developer Mode switch returns to its restored state
    And the Features CLI fixtures received no mutation commands
    And the systemctl tool was never asked to mutate

  @stub.features-gaming-none @stub.features-developer @stub.features-vscode-absent
  Scenario: A computer without VS Code skips editor setup instead of failing it
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row accepts input
    When I toggle the switch in the "Docker" row
    Then system Docker enable is previewed 1 time
    And Setup activity shows these stage statuses
      | stage             | status  |
      | Tools and Service | Preview |
      | Verify Setup      | Preview |
      | VS Code Setup     | Skipped |
    And VS Code setup is skipped without reporting an editor failure
    And the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-masked
  Scenario: A masked system socket keeps Docker visible and explains administrator repair
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the switch in the "Docker" row is off
    And the switch in the "Docker" row refuses input
    And the "Docker" row says "Docker is disabled on this computer. Ask your administrator for help."
    And the action journal is empty
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-active-missing-socket
  Scenario: A running system service remains stoppable when its paired socket unit is missing
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the Developer Mode switch shows this account's developer-group membership
    And the switch in the "Docker" row is on
    And the switch in the "Docker" row accepts input
    When I toggle the switch in the "Docker" row
    Then system Docker disable is previewed 1 time
    And the switch in the "Docker" row is on
    And the switch in the "Docker" row accepts input
    And the Developer Mode switch returns to its restored state
    And Setup activity has no Developer access stage
    And the Features CLI fixtures received no mutation commands

  @stub.features-gaming-none @stub.features-developer @env.XDG_RUNTIME_DIR=relative
  Scenario: The user runtime directory does not gate system Docker
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the switch in the "Docker" row is off
    And the switch in the "Docker" row accepts input
    And the action journal is empty

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-no-manager
  Scenario: An unreadable system manager is an observation failure
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the switch in the "Docker" row refuses input
    And the "Docker" row says "Couldn't check Docker status."
    And the action journal is empty

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-second-read-fails
  Scenario: One running unit cannot enable Docker's control when its paired read failed
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the switch in the "Docker" row is off
    And the switch in the "Docker" row refuses input
    And the "Docker" row says "Couldn't check Docker status."
    And the action journal is empty

  @stub.features-gaming-none @stub.features-developer @stub.features-docker-active
  Scenario: A failed system read preserves the observed running Docker switch
    Given ChairLift is running
    When I open the "Features" page
    And I open the Developer Mode detail
    Then the switch in the "Docker" row is on
    And the switch in the "Docker" row accepts input
    When Docker's system manager becomes unavailable during an engine refresh
    Then the switch in the "Docker" row refuses input
    And the switch in the "Docker" row is on
    And the "Docker" row says "Couldn't check Docker status."
    And the action journal is empty

  @stub.features-standard-image
  @stub.features-gaming-none @stub.updates-bootc-booted
  Scenario: Game Mode previews only the fixed image helper and restores its switch for another attempt
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Game Mode" row accepts input
    And the switch in the "Game Mode" row is off
    And the "Game Mode" row offers no package disclosure
    When I toggle the switch in the "Game Mode" row
    Then a dialog titled "Game Mode Requires a Restart" is shown
    And I see "Switches to the gaming system image with built-in Steam, Gamescope, and the Open Gaming Collective kernel. Requires a restart."
    When I choose "Cancel" in the dialog
    Then the switch in the "Game Mode" row is off
    And the action journal is empty
    And Game Mode requests no Flatpak changes
    When I toggle the switch in the "Game Mode" row
    And I choose "Switch to Game Mode" in the dialog
    Then Game Mode previews only the fixed image helper with "enable" 1 time
    And the switch in the "Game Mode" row is off
    And the switch in the "Game Mode" row accepts input
    And the Features page shows no "Setup Activity" group
    And Game Mode requests no Flatpak changes
    When I toggle the switch in the "Game Mode" row
    And I choose "Switch to Game Mode" in the dialog
    Then Game Mode previews only the fixed image helper with "enable" 2 times
    And the switch in the "Game Mode" row is off
    And the switch in the "Game Mode" row accepts input
    And Game Mode requests no Flatpak changes

  @stub.features-gaming-image @stub.features-gaming-none @stub.updates-bootc-booted
  Scenario: Leaving Game Mode previews only the image switch and preserves all Flatpaks
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Game Mode" row accepts input
    And the switch in the "Game Mode" row is on
    When I toggle the switch in the "Game Mode" row
    Then Game Mode previews only the fixed image helper with "disable" 1 time
    And the switch in the "Game Mode" row is on
    And the switch in the "Game Mode" row accepts input
    And the Features page shows no "Setup Activity" group
    And Game Mode requests no Flatpak changes

  @stub.features-gaming-none @stub.features-gaming-pending
  Scenario: A pending gaming image restart prevents a contradictory switch
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Game Mode" row is on
    And the switch in the "Game Mode" row refuses input
    And the action journal is empty
    And Game Mode requests no Flatpak changes

  @stub.features-standard-image
  @stub.features-gaming-unlistable @stub.updates-bootc-booted
  Scenario: An unreadable Flatpak inventory does not block the Game Mode image switch
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Game Mode" row accepts input
    And the switch in the "Game Mode" row is off
    And Game Mode requests no Flatpak changes

  @config.features-no-gaming @stub.features-gaming-none
  Scenario: Disabling gaming_group removes Game Mode without touching Flatpaks
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows no "Gaming" group
    And I do not see "Game Mode"
    And the action journal is empty
    And Game Mode requests no Flatpak changes

  @stub.updates-bootc-booted
  @stub.features-unsupported-image @stub.features-gaming-none
  Scenario: Unsupported image variants explain why Game Mode cannot switch
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Game Mode" row refuses input
    And the "Game Mode" row says "Not available on this computer."
    And the action journal is empty
    And Game Mode requests no Flatpak changes

  # ------------------------------------------------------------ Compass
  #
  # Compass installs system-wide from the image's FlatPark remote. Previews
  # restore the observed state and stay retryable.

  @stub.features-gaming-none
  Scenario: Compass previews a system install from FlatPark and stays retryable
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows a "Compass" group
    And the switch in the "Compass" row accepts input
    And the switch in the "Compass" row is off
    When I toggle the switch in the "Compass" row
    Then the application log contains "[DRY-RUN] Would execute: flatpak install -y --system flatpark org.tunaos.compass"
    And the switch in the "Compass" row is off
    And the switch in the "Compass" row accepts input
    And the fake flatpak was never asked to "install"
    And the action journal is empty

  @stub.features-compass-installed
  Scenario: Removing Compass asks first and previews a system removal
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Compass" row accepts input
    And the switch in the "Compass" row is on
    When I toggle the switch in the "Compass" row
    Then a dialog titled "Remove Compass?" is shown
    When I choose "Cancel" in the dialog
    Then the switch in the "Compass" row is on
    And the application log does not contain "flatpak uninstall"
    When I toggle the switch in the "Compass" row
    Then a dialog titled "Remove Compass?" is shown
    When I choose "Remove" in the dialog
    Then the application log contains "[DRY-RUN] Would execute: flatpak uninstall -y --system org.tunaos.compass"
    And the switch in the "Compass" row is on
    And the fake flatpak was never asked to "uninstall"
    And the action journal is empty

  @stub.features-compass-no-remote
  Scenario: Without the FlatPark remote Compass explains why it cannot install
    Given ChairLift is running
    When I open the "Features" page
    Then the "Compass" row says "Requires the FlatPark software source."
    And the switch in the "Compass" row refuses input
    And the switch in the "Compass" row is off
    And the fake flatpak was never asked to "remote-add"

  @stub.features-gaming-unlistable
  Scenario: Compass fails closed when installations cannot be listed
    Given ChairLift is running
    When I open the "Features" page
    Then the "Compass" row says "Couldn't check whether Compass is installed."
    And the switch in the "Compass" row refuses input
    And the application log contains "views: compass status unavailable"

  @config.features-no-compass @stub.features-gaming-none
  Scenario: Disabling compass_group in configuration removes the group
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows a "Gaming" group
    And the application log does not contain "views: compass group built"
    And the Features page shows no "Compass" group

  @stub.features-gaming-image @stub.features-gaming-none
  Scenario: A gaming image presents the active Game Mode image switch
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Game Mode" row is on
    And I see "Game Mode"

  @stub.updates-image-bazzite @stub.features-gaming-none
  @env.CHAIRLIFT_CAPABILITIES=flatpak,brew,distrobox,podman,image-descriptor
  Scenario: Bazzite hides the Gaming group while keeping Developer and Bluefin CLI
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows no "Gaming" group
    And I do not see "Game Mode"
    And the Features page shows a "Developer" group
    And I see "Bluefin CLI"

  @config.features-no-desktop @stub.features-no-descriptor @stub.features-gaming-none
  Scenario: Without a Bluefin descriptor Developer and Gaming are not offered
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows no "Developer" group
    And the Features page shows no "Gaming" group
    And I do not see "Developer Mode"
    And I do not see "Game Mode"
    And the action journal is empty
    And Game Mode requests no Flatpak changes

  @env.CHAIRLIFT_CAPABILITIES=flatpak,brew,podman,bootc-stage @stub.features-gaming-none
  Scenario: The image-descriptor capability floors Developer and Gaming
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows no "Developer" group
    And the Features page shows no "Gaming" group
    And the action journal is empty
    And Game Mode requests no Flatpak changes

  @config.features-no-dx @stub.features-gaming-none
  Scenario: Disabling dx_group removes all developer supporting options and keeps Gaming
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows a "Gaming" group
    And the Features page shows no "Developer" group
    And I do not see "WSL Mode"
    And I do not see "Virtual Machine Engine"
    And I do not see "Docker"

  @config.features-no-desktop @stub.features-no-descriptor @stub.features-gaming-none
  @env.CHAIRLIFT_CAPABILITIES=image-descriptor,brew,bootc-stage
  Scenario: A host with nothing to offer does not advertise a blank Features page
    Given ChairLift is running
    Then the Features destination is hidden or says why it offers nothing
    And I see "No Extra Features"
    And the application log contains "views: features page offers nothing on this system"

  # ------------------------------------------------------------ Printers
  #
  # Every family is offered with its switch off. Each runs on loopback only
  # (ADR-0020), so the subtitle says only this computer can use it.
  # Rendering the group runs nothing and writes nothing.

  @stub.printers @stub.features-gaming-none
  Scenario: Every printer family is shown off and ready to turn on
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows a "Printers" group
    And the Printers group offers exactly these rows, each off and ready to turn on
      | row                  |
      | Ghostscript Printers |
      | PostScript Printers  |
      | HP Printers (HPLIP)  |
      | Gutenprint Printers  |
    And the application log contains "views: printers group built families=4"
    And the Printers group shows no USB Printer picker
    And the systemctl tool was never asked to mutate
    And no printer quadlet was written
    And the action journal is empty

  @stub.printers-running @stub.help-xdg-open @stub.features-gaming-none
  Scenario: A running printer family offers its Manage button and opens its web page
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows a "Printers" group
    And the switch in the "Ghostscript Printers" row is on
    And the "Manage" button in the "Ghostscript Printers" row is sensitive
    When I click the "Manage" button in the "Ghostscript Printers" row
    Then xdg-open was asked to open "http://localhost:18010/"
    And the action journal is empty

  @stub.printers-running @stub.features-gaming-none
  Scenario Outline: Only a running printer family shows its USB Printer picker
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "<row>" row is on
    And only the "<row>" row shows a USB Printer picker
    And the action journal is empty

    @env.CHAIRLIFT_PRINTER_RUNNING=ghostscript
    Examples: Ghostscript is on
      | row                  |
      | Ghostscript Printers |

    @env.CHAIRLIFT_PRINTER_RUNNING=ps
    Examples: PostScript is on
      | row                 |
      | PostScript Printers |

    @env.CHAIRLIFT_PRINTER_RUNNING=hplip
    Examples: HPLIP is on
      | row                |
      | HP Printers (HPLIP) |

    @env.CHAIRLIFT_PRINTER_RUNNING=gutenprint
    Examples: Gutenprint is on
      | row                 |
      | Gutenprint Printers |

  @env.CHAIRLIFT_CAPABILITIES=image-descriptor,flatpak,brew,bootc-stage @stub.features-gaming-none
  Scenario: Without Podman the Printers group is explained on Help, not shown
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows no "Printers" group
    And I do not see "Ghostscript Printers"
    And the application log does not contain "views: printers group built"
    When I press "F1"
    And I ask the Help page why something is missing
    Then the Help page explains "Printers" with "Needs Podman"

  # Homebrew is withheld so the Help explainer has something to list; the
  # Printers row must not be among it, because a group the administrator
  # turned off is not a missing tool.
  @config.features-no-printers @stub.features-gaming-none
  @env.CHAIRLIFT_CAPABILITIES=image-descriptor,flatpak,bootc-stage
  Scenario: Disabling printers_group in configuration removes the group without calling it missing
    Given ChairLift is running
    When I open the "Features" page
    Then the Features page shows a "Gaming" group
    And the Features page shows no "Printers" group
    And I do not see "Ghostscript Printers"
    And the application log does not contain "views: printers group built"
    When I press "F1"
    And I ask the Help page why something is missing
    Then the Help page explains "Agent Mode" with "Needs Homebrew"
    And the Help page does not call "Printers" missing

  @stub.features-extensions
  Scenario: Desktop Integrations preserve their observed state in preview mode
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Tailscale Integration" row is on
    And the switch in the "Sync Folder Integration" row is off
    And the switch in the "Tailscale Integration" row accepts input
    When I toggle the switch in the "Tailscale Integration" row
    Then the application log contains "Would execute: gnome-extensions disable tailscale-gnome-qs@tailscale-qs.github.io"
    And the switch in the "Tailscale Integration" row is on
    When I toggle the switch in the "Sync Folder Integration" row
    Then the application log contains "Would execute: gnome-extensions enable syncthing-toggle@projectbluefin.io"
    And the switch in the "Sync Folder Integration" row is off
    And the fake gnome-extensions was never asked to "enable"
    And the fake gnome-extensions was never asked to "disable"

  @stub.features-extensions-reversed
  Scenario: Desktop Integrations restore existing GNOME choices instead of defaults
    Given ChairLift is running
    When I open the "Features" page
    Then the switch in the "Tailscale Integration" row accepts input
    And the switch in the "Tailscale Integration" row is off
    And the switch in the "Sync Folder Integration" row is on
    And the fake gnome-extensions was never asked to "enable"
    And the fake gnome-extensions was never asked to "disable"

  @stub.features-extensions-missing
  Scenario: Missing desktop extensions are explained without permitting changes
    Given ChairLift is running
    When I open the "Features" page
    Then the "Tailscale Integration" row says "Not available on this computer."
    And the switch in the "Tailscale Integration" row refuses input
    And the "Sync Folder Integration" row says "Not available on this computer."
    And the switch in the "Sync Folder Integration" row refuses input
    And the switch in the "Tailscale Integration" row is off
    And the switch in the "Sync Folder Integration" row is off
