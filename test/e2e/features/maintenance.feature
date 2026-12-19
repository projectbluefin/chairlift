@maintenance
Feature: Maintenance and System Reset status
  The Maintenance page holds one routine "Free Up Space" action, whatever
  maintenance tasks the administrator configured, and the informational
  "System Reset" section explaining that full-image Factory Reset is waiting
  on upstream bootc support for composefs hosts.

  Roll Back now lives on the Updates page beside System Update Details.

  # ------------------------------------------------------------ Free up space

  @stub.maintenance_bootc_rollback @stub.maintenance_package_tools
  Scenario: Free Up Space previews its cleanup without removing anything or claiming space
    Given ChairLift is running
    When I open the "Maintenance" page
    And I click the "Clean Up" button in the "Free Up Space" row
    Then I see "[DRY-RUN] Preview: nothing was removed — no changes made"
    And the application log contains "[DRY-RUN] Would execute: brew cleanup"
    And the application log contains "[DRY-RUN] Would execute: flatpak uninstall --unused -y --user"
    And the application log contains "[DRY-RUN] Would execute: flatpak uninstall --unused -y --system"
    And the stubbed "brew" answered a read-only query
    And the stubbed "brew" never ran "cleanup"
    And the stubbed "flatpak" answered a read-only query
    And the stubbed "flatpak" never ran "uninstall"
    And the "Free Up Space" row says "Delete old downloads and app parts nothing uses."
    And I do not see "Freed"
    And I do not see "Cleanup finished."
    And the "Clean Up" button in the "Free Up Space" row is sensitive
    And the action journal is empty

  # ------------------------------------------------------ configured tasks

  @stub.maintenance_bootc_rollback @stub.maintenance_package_tools
  Scenario: An administrator's maintenance task is journalled as a dry-run and its button restored
    Given ChairLift is running
    When I open the "Maintenance" page
    Then I see "Set up by whoever set up this computer."
    And I do not see "/usr/libexec/bls-gc"
    When I click the "Run" button in the "Clean Up Boot Old Entries" row
    Then I see "[DRY-RUN] Preview: Clean Up Boot Old Entries would run — no changes made"
    And the action journal records "bls-gc" as dry-run
    And the journalled command is "/usr/libexec/bls-gc"
    And the application log contains "[DRY-RUN] Would execute: /usr/libexec/bls-gc"
    And the "Run" button in the "Clean Up Boot Old Entries" row is sensitive

  # ------------------------------------------------------------ System Reset

  @stub.maintenance_bootc_rollback @stub.maintenance_package_tools
  Scenario: Maintenance explains that Factory Reset is waiting on upstream composefs support
    Given ChairLift is running
    When I open the "Maintenance" page
    Then I see "System Reset"
    And I see "Factory Reset"
    And I see "Not available yet. Waiting on upstream support to reset composefs systems."
    And I do not see "Remove Flatpak Apps and Containers"
    And I do not see "Powerwash"

  @config.maintenance-shipped @stub.maintenance_bootc_rollback @stub.maintenance_package_tools
  Scenario: With reset_group disabled the System Reset section is hidden
    Given ChairLift is running
    When I open the "Maintenance" page
    Then I see "Free Up Space"
    And I do not see "System Reset"
    And I do not see "Factory Reset"
    And the application log does not contain "views: reset group built"

  # ------------------------------------------------------------ Roll Back (on Updates)

  @stub.maintenance_bootc_rollback @stub.maintenance_package_tools
  Scenario: Roll Back lives on Updates, names the kept version, and journals a dry-run
    Given ChairLift is running
    When I open the "Updates" page
    Then the "Go Back to the Previous Version" row says "Return to version 44.20260913 from 13 September 2026 the next time you restart."
    When I click the "Roll Back" button in the "Go Back to the Previous Version" row
    Then I see "[DRY-RUN] Preview: would go back to the previous version — no changes made"
    And the action journal records "rollback" as dry-run
    And the journalled command is "pkexec /usr/bin/chairlift-helper rollback --dry-run"
    And the journalled action carries no argument
    And I do not see "The previous version starts the next time you restart"
    And the "Roll Back" button in the "Go Back to the Previous Version" row is sensitive

  @stub.maintenance_bootc_no_rollback @stub.maintenance_package_tools
  Scenario: A host that keeps no previous version is not offered a rollback on Updates
    Given ChairLift is running
    When I open the "Updates" page
    Then I do not see "Go Back to the Previous Version"
    And the "Roll Back" button is not shown
