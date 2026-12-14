@agents @stub.agents.host
Feature: Agents page
  Agent Mode runs a loopback model server as a systemd user unit. Its status
  comes from the executable, unit and node endpoint, never the unit alone.
  Model controls stay visible when unavailable. Troubleshooting's Goose
  row sits below it: it installs Goose and its read-only tools with Set Up, then
  launches Goose on the Agent Mode model in a profile ChairLift writes at
  launch, so nothing reads or writes a Goose configuration under HOME.
  Under --dry-run every action is a preview and leaves software, files and
  model configuration unchanged.

  @env.CHAIRLIFT_CAPABILITIES=image-descriptor,flatpak,podman,bootc-stage
  Scenario: Agents is hidden on a host without Homebrew
    Given ChairLift is running
    Then the sidebar has no "Agents" row

  @config.agents-disabled
  Scenario: Agents is hidden when both of its groups are disabled in configuration
    Given ChairLift is running
    Then the sidebar has no "Agents" row

  Scenario: A host that never set up Agent Mode offers to install it
    Given ChairLift is running
    When I open the "Agents" page
    Then the switch in the "Agent Mode" row is off
    And the "Agent Mode" row says "Turn on to download and set up Agent Mode."
    And the "Active Model" row says "Turn on Agent Mode to see the current model."
    And I do not see "Manage Models"
    And the "Goose" row says "Set up Goose to start troubleshooting."
    And the "Set Up" button in the "Goose" row is sensitive
    And the "Local Connection" row says "http://127.0.0.1:17434/v1"

  @stub.agents.llmman @stub.agents.unit @stub.agents.node @stub.agents.alias
  Scenario: Only a responding daemon makes model controls available
    Given ChairLift is running
    When I open the "Agents" page
    Then the Agent Mode switch settles on and sensitive
    And the "Agent Mode" row says "Ready."
    And the llmman node endpoint was probed
    And the "Active Model" row says "unsloth/Qwen3-8B-GGUF:Q4_K_M"
    And the model chooser is sensitive
    And the "Manage Models" row says "Open the local model manager to download, remove, or chat with models."
    And the "Goose" row says "Set up Goose to start troubleshooting."
    And the "Set Up" button in the "Goose" row is sensitive

  @stub.agents.llmman @stub.agents.unit @stub.agents.node @stub.agents.alias @stub.help-xdg-open
  Scenario: Manage Models hands llmman's models page to xdg-open
    Given ChairLift is running
    When I open the "Agents" page
    # The button is announced by its visible label (WCAG 2.5.3), not by the
    # row title AdwActionRow would otherwise lend its activatable widget.
    And I click the "Open" button in the "Manage Models" row
    Then xdg-open was asked to open "http://127.0.0.1:17434/#/models"
    And the action journal is empty

  @stub.agents.llmman @stub.agents.unit @stub.agents.node
  Scenario: A ready server with no alias does not invent an active model
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Agent Mode" row says "Ready."
    And the "Active Model" row says "No model selected. Open Manage Models to choose one."

  @stub.agents.llmman @stub.agents.unit
  Scenario: An installed unit whose daemon does not answer stays visibly unavailable
    Given ChairLift is running
    When I open the "Agents" page
    Then the Agent Mode switch settles on and sensitive
    And the "Agent Mode" row says "Agent Mode isn't responding."
    And the "Active Model" row says "Available when Agent Mode is ready."
    And I do not see "Manage Models"

  Scenario: Turning Agent Mode on in a dry run installs and writes nothing
    Given ChairLift is running
    When I open the "Agents" page
    And I toggle the switch in the "Agent Mode" row
    Then the application log shows Agent Mode would write its unit and fragment
    And the Agent Mode switch settles off and sensitive
    And the "Agent Mode" row says "Turn on to download and set up Agent Mode."
    And I see "[DRY-RUN] Preview: Agent Mode would be turned on — no changes made"
    And the Agent Mode unit does not exist
    And the Agent Mode environment fragment does not exist
    And brew was never asked to "bundle install"
    And the systemctl tool was never asked to mutate
    And the action journal is empty

  @stub.agents.llmman
  Scenario: Turning Agent Mode back on in a dry run keeps it off and keeps llmman idle
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Agent Mode" row says "Off. Downloaded models are kept."
    When I toggle the switch in the "Agent Mode" row
    Then the application log shows Agent Mode would write its unit and fragment
    And the Agent Mode switch settles off and sensitive
    And the "Agent Mode" row says "Off. Downloaded models are kept."
    And the Agent Mode unit does not exist
    And llmman was never asked to "serve"
    And the systemctl tool was never asked to mutate

  @stub.agents.llmman @stub.agents.unit @stub.agents.node @stub.agents.alias
  Scenario: Turning Agent Mode off in a dry run keeps the unit and the ready state
    Given ChairLift is running
    When I open the "Agents" page
    And I note the Agents files on disk
    Then the "Agent Mode" row says "Ready."
    When I toggle the switch in the "Agent Mode" row
    Then the application log shows Agent Mode would remove its unit and fragment
    And the Agent Mode switch settles on and sensitive
    And the "Agent Mode" row says "Ready."
    And I see "[DRY-RUN] Preview: Agent Mode would be turned off — no changes made"
    And the Agents files on disk are unchanged
    And the systemctl tool was never asked to mutate
    And the action journal is empty

  @stub.agents.llmman @stub.agents.unit @stub.agents.node @stub.agents.alias
  Scenario: Selecting a downloaded model in a dry run logs preview and keeps active model
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Active Model" row says "unsloth/Qwen3-8B-GGUF:Q4_K_M"
    And the model chooser is sensitive
    When I select "hf.co/unsloth/Ministral-3-8B-Instruct-2512-GGUF:Q4_K_M" in the model selector
    Then the application log contains "[DRY-RUN] would configure alias bluefin-active to hf.co/unsloth/Ministral-3-8B-Instruct-2512-GGUF:Q4_K_M"
    And llmman was never asked to "config set"
    And the "Active Model" row says "unsloth/Qwen3-8B-GGUF:Q4_K_M"
  # ------------------------------------------------------------ troubleshooting

  Scenario: Troubleshooting sits between Agent Mode and Contribute
    Given ChairLift is running
    When I open the "Agents" page
    Then the Agents page groups are, in order
      | group                    |
      | Local Agentic Runtime    |
      | Troubleshooting |
      | Contribute               |
    And I see "Diagnose problems on this computer with Goose. Knowledge base searches go online."

  @config.agents-no-troubleshooting
  Scenario: Troubleshooting disabled by configuration leaves Agent Mode
    Given ChairLift is running
    When I open the "Agents" page
    Then the Agents page has no Troubleshooting group
    And I see "Contribute to Bluefin"
    And the application log does not contain "CONFIGURATION ERROR"

  @config.help-no-troubleshooting
  Scenario: The legacy help_page key still turns Troubleshooting off
    Given ChairLift is running
    Then the application log does not contain "CONFIGURATION ERROR"
    When I open the "Agents" page
    Then the Agents page has no Troubleshooting group
    When I press "F1"
    Then I do not see "Troubleshooting"

  Scenario: Set Up on a fresh host previews every step and changes nothing
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Goose" row says "Set up Goose to start troubleshooting."
    When I click the "Set Up" button in the "Goose" row
    Then I see "[DRY-RUN] Preview: Goose would be set up — no changes made"
    And the Goose setup previewed exactly
      | command                                      |
      | brew tap ublue-os/tap                        |
      | brew install ublue-os/tap/linux-mcp-server   |
      | brew install cpio                            |
      | brew install --cask ublue-os/tap/goose-linux |
    And brew was never asked to "tap"
    And brew was never asked to "install"
    And the "Goose" row says "Set up Goose to start troubleshooting."
    And the "Set Up" button in the "Goose" row is sensitive
    And no Goose session was previewed
    And the Goose profile was not written
    And the home directory has no ".config/goose"
    And the action journal is empty

  @stub.agents.goose-server
  Scenario: Set Up with the tools installed only adds the Goose app
    Given ChairLift is running
    When I open the "Agents" page
    And I click the "Set Up" button in the "Goose" row
    Then I see "[DRY-RUN] Preview: Goose would be set up — no changes made"
    And the Goose setup previewed exactly
      | command                                      |
      | brew tap ublue-os/tap                        |
      | brew install cpio                            |
      | brew install --cask ublue-os/tap/goose-linux |

  @stub.agents.goose-desktop
  Scenario: Set Up with the Goose app installed only adds the tools
    Given ChairLift is running
    When I open the "Agents" page
    And I click the "Set Up" button in the "Goose" row
    Then I see "[DRY-RUN] Preview: Goose would be set up — no changes made"
    And the Goose setup previewed exactly
      | command                                    |
      | brew tap ublue-os/tap                      |
      | brew install ublue-os/tap/linux-mcp-server |

  @stub.agents.goose
  Scenario: Installed Goose with Agent Mode off points at Agent Mode
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Goose" row says "Turn on Agent Mode to use Goose."
    And the "Launch" button in the "Goose" row is insensitive

  @stub.agents.goose @stub.agents.llmman @stub.agents.unit @stub.agents.node
  Scenario: Agent Mode running without a model asks for one
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Goose" row says "Choose a model in Manage Models to use Goose."
    And the "Launch" button in the "Goose" row is insensitive

  @stub.agents.llmman @stub.agents.unit @stub.agents.node @stub.agents.alias @stub.agents.goose
  Scenario: A ready Agent Mode launches Goose in ChairLift's own profile, previewed
    Given ChairLift is running
    When I open the "Agents" page
    Then the Agent Mode switch settles on and sensitive
    And the "Active Model" row says "unsloth/Qwen3-8B-GGUF:Q4_K_M"
    And the "Goose" row says "Ready to launch."
    And the "Launch" button in the "Goose" row is sensitive
    When I click the "Launch" button in the "Goose" row
    Then I see "[DRY-RUN] Preview: would launch Goose — no changes made"
    And the application log contains "[DRY-RUN] would launch Goose Desktop with model unsloth/Qwen3-8B-GGUF:Q4_K_M via llmman"
    And the Goose session previewed its profile and launch
    And llmman was never asked to "launch"
    And the Goose profile was not written
    And the home directory has no ".config/goose"
    And the Goose setup previewed exactly
      | command |
    And the action journal is empty

  @stub.agents.llmman @stub.agents.unit @stub.agents.node
  Scenario: Every Agents control has an accessible name
    Given ChairLift is running
    When I open the "Agents" page
    Then every visible action control has an accessible name and an action
    And every visible toggle reports its state

  @stub.agents.contribute.ready
  Scenario: Contribute to Bluefin is ready when all preflight checks pass
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Contribute to Bluefin" row says "Opens a terminal to help build Bluefin."
    And the "Contribute" button in the "Contribute to Bluefin" row is sensitive
    When I click the "Contribute" button in the "Contribute to Bluefin" row
    Then the application log contains "[DRY-RUN] would launch xdg-terminal-exec ujust contribute"
    And I see "[DRY-RUN] Preview: would launch Contribute to Bluefin in a terminal"

  @stub.agents.contribute.noreg @stub.help-xdg-open
  Scenario: Contribute to Bluefin explains missing Hive registration
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Contribute to Bluefin" row says "Sign up as a contributor first."
    And the "Contribute" button in the "Contribute to Bluefin" row is insensitive
    When I click the "Registration Guide" button in the "Contribute to Bluefin" row
    Then xdg-open was asked to open "https://github.com/projectbluefin/contribute#configuration"

  @stub.agents.contribute.noreg
  Scenario: Contribute to Bluefin re-checks its requirements when Agents is shown again
    Given ChairLift is running
    When I open the "Agents" page
    Then the "Contribute to Bluefin" row says "Sign up as a contributor first."
    When this machine registers with Hive
    And I open the "Help" page
    And I open the "Agents" page
    Then the "Contribute to Bluefin" row says "Opens a terminal to help build Bluefin."
    And the "Contribute" button in the "Contribute to Bluefin" row is sensitive

  @stub.agents.devmenu
  Scenario: Show Ask Bluefin in Menu dry-run toggle previews and restores without writing dconf
    Given ChairLift is running
    When I open the "Agents" page
    Then the switch in the "Show Ask Bluefin in Menu" row is on
    When I toggle the switch in the "Show Ask Bluefin in Menu" row
    Then the application log contains "[DRY-RUN] would set Custom Command Menu command11 visible=false"
    And the switch in the "Show Ask Bluefin in Menu" row is on
    And I see "[DRY-RUN] Preview: Ask Bluefin menu entry would change — no changes made"
    And dconf was never asked to "write"
    And dconf was never asked to "reset"

  @stub.agents.goose
  Scenario: A second invocation with ask-bluefin lands on Agents when prerequisite is missing
    Given ChairLift is running
    When I open the "Apps" page
    And I run a second invocation with "--dry-run --ask-bluefin"
    Then the "Agents" page is shown
    And I see "Turn on Agent Mode to use Goose."

  @stub.agents.llmman @stub.agents.unit @stub.agents.node @stub.agents.alias @stub.agents.goose
  Scenario: A second invocation with ask-bluefin launches Goose when Agent Mode is ready
    Given ChairLift is running
    When I open the "Apps" page
    And I run a second invocation with "--dry-run --ask-bluefin"
    Then the application log contains "[DRY-RUN] would launch Goose Desktop with model unsloth/Qwen3-8B-GGUF:Q4_K_M via llmman"
    And the "Apps" page is shown
    And llmman was never asked to "launch"

  Scenario: A second invocation with ask-bluefin names missing Goose packages
    Given ChairLift is running
    When I open the "Apps" page
    And I run a second invocation with "--dry-run --ask-bluefin"
    Then the "Agents" page is shown
    And I see "Goose isn't set up yet."
    And no Goose session was previewed

  @stub.agents.devmenu.wrapper
  Scenario: The distro's chairlift-wrapper Ask Bluefin entry is the one the switch shows and hides
    Given ChairLift is running
    When I open the "Agents" page
    Then the switch in the "Show Ask Bluefin in Menu" row is on
    When I toggle the switch in the "Show Ask Bluefin in Menu" row
    Then the application log contains "[DRY-RUN] would set Custom Command Menu command11 visible=false"
    And the switch in the "Show Ask Bluefin in Menu" row is on
    And dconf was never asked to "write"
    And dconf was never asked to "reset"

  @stub.agents.devmenu.unlisted
  Scenario: An Ask Bluefin slot missing from command-order reads off and showing it lists the slot
    Given ChairLift is running
    When I open the "Agents" page
    Then the switch in the "Show Ask Bluefin in Menu" row is off
    When I toggle the switch in the "Show Ask Bluefin in Menu" row
    Then the application log contains "[DRY-RUN] would set Custom Command Menu command-order to [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]"
    And the switch in the "Show Ask Bluefin in Menu" row is off
    And dconf was never asked to "write"
    And dconf was never asked to "reset"
