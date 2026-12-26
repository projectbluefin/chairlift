@hardware
Feature: Conditional OEM Hardware enablement
  The Hardware tab exists only on ASUS laptops and Framework computers.
  It is invisible on all other hardware, including ASUS desktop motherboards.
  In Setup Assistant mode it states hardware support upfront and completes
  the staged setup tasks when the user clicks Next.

  @env.CHAIRLIFT_OEM_HARDWARE=none
  Scenario: Hardware tab is invisible on non-OEM computers
    Given ChairLift is running
    Then "Hardware" is not in the sidebar

  @env.CHAIRLIFT_OEM_HARDWARE=asus-desktop
  Scenario: Hardware tab is invisible on ASUS desktop motherboards
    Given ChairLift is running
    Then "Hardware" is not in the sidebar

  @stub.hardware-tools @env.CHAIRLIFT_OEM_HARDWARE=asus-laptop
  Scenario: ASUS laptop exposes ASUS Laptop Controls and Top-Bar Logo
    Given ChairLift is running
    When I open the "Hardware" page
    Then I see "ASUS Laptop Support"
    And I see "ROG Zephyrus G14"
    And I see "ASUS Laptop Controls"
    And I see "ASUS Top-Bar Logo"
    When I toggle the switch in the "ASUS Laptop Controls" row
    Then the action journal recorded "asus-enable" as a dry run of the fixed helper

  @stub.hardware-tools @env.CHAIRLIFT_OEM_HARDWARE=framework-laptop
  Scenario: Previewing a laptop logo leaves the current top bar icon alone
    Given ChairLift is running
    When I open the "Hardware" page
    Then the switch in the "Framework Top-Bar Logo" row is off
    When I toggle the switch in the "Framework Top-Bar Logo" row
    Then a toast says "[DRY-RUN] Preview: Framework Top-Bar Logo would change — no changes made"
    And the hardware preview left the top bar icon setting untouched

  @stub.hardware-tools @env.CHAIRLIFT_OEM_HARDWARE=framework-laptop
  Scenario: Framework laptop exposes Framework tools, wallpapers, logo, and tweaks
    Given ChairLift is running
    When I open the "Hardware" page
    Then I see "Framework Hardware Support"
    And I see "Framework System Tool"
    And I see "Framework Wallpapers"
    And I see "Framework Top-Bar Logo"
    And I see "Natural Scroll"
    And I see "125% Display Text Scaling"

  @args.--setup @stub.hardware-tools @env.CHAIRLIFT_OEM_HARDWARE=asus-laptop
  Scenario: Setup Assistant on ASUS laptop states support upfront and completes on Next
    Given ChairLift is running
    Then the setup wizard shows "Welcome"
    When I use the setup "Next" button
    Then the setup wizard shows "Hardware"
    And I see "Bluefin supports your ASUS ROG Zephyrus G14"
    And the switch in the "ASUS Laptop Controls" row is on
    And the switch in the "ASUS Top-Bar Logo" row is on
    When I use the setup "Next" button
    Then the setup wizard shows "Livery"
    And the action journal recorded "asus-enable" as a dry run of the fixed helper

  @args.--setup @stub.hardware-tools @env.CHAIRLIFT_OEM_HARDWARE=framework-laptop
  Scenario: Setup Assistant on Framework laptop states support upfront and completes on Next
    Given ChairLift is running
    Then the setup wizard shows "Welcome"
    When I use the setup "Next" button
    Then the setup wizard shows "Hardware"
    And I see "Bluefin supports your Framework Laptop"
    And the switch in the "Framework System Tool" row is on
    And the switch in the "Framework Wallpapers" row is on
    And the switch in the "Framework Top-Bar Logo" row is on
    When I use the setup "Next" button
    Then the setup wizard shows "Livery"
    And the application log contains "install --cask ublue-os/tap/framework-tool"
    And the application log contains "install --cask ublue-os/tap/framework-wallpapers"
