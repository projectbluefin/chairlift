package pageview

import (
	"github.com/projectbluefin/chairlift/internal/devmenu"
	"github.com/projectbluefin/chairlift/internal/hardware"
)

// HardwarePageDescription summarizes the Hardware page beneath its heading.
const HardwarePageDescription = "Official tools, system support, and recommended defaults for your hardware."

// HardwareBannerView describes the vendor recognition banner at the top of the Hardware page.
type HardwareBannerView struct {
	IconName    string
	Title       string
	DeviceLabel string
	StatusLabel string
	Description string
	Enabled     bool
}

// HardwareRowView describes one toggleable row on the Hardware page.
type HardwareRowView struct {
	Title      string
	Subtitle   string
	Active     bool
	Sensitive  bool
	ShowRemove bool
}

// HardwareBanner builds the vendor recognition hero content for the Hardware page.
func HardwareBanner(info hardware.Info, enabled, wizardMode bool) HardwareBannerView {
	title := "Hardware Support"
	if info.IsASUS() {
		title = "ASUS Laptop Support"
	} else if info.IsFramework() {
		title = "Framework Hardware Support"
	}

	status := "Not Enabled"
	if enabled {
		status = "Enabled"
	} else if wizardMode {
		status = "Ready to Set Up"
	}

	device := info.DisplayName()
	var desc string
	switch {
	case wizardMode && info.IsASUS():
		desc = "Bluefin supports your " + device + ". Selecting Next installs ASUS laptop controls and ROG Control Center, enables system hardware services (you will be asked for your password), and shows the ASUS logo in the top bar."
	case wizardMode && info.IsFramework():
		desc = "Bluefin supports your " + device + ". Selecting Next sets up the selected Framework tools, wallpapers, recommended settings, and Framework top-bar logo."
	case info.IsASUS():
		desc = "Manage ASUS laptop controls, ROG Control Center, and the top-bar logo."
	case info.IsFramework():
		desc = "Manage Framework tools, wallpapers, recommended settings, and the top-bar logo."
	}

	return HardwareBannerView{
		IconName:    info.LogoIconName(),
		Title:       title,
		DeviceLabel: device,
		StatusLabel: status,
		Description: desc,
		Enabled:     enabled,
	}
}

// ASUSControlsRow describes the main ASUS Laptop Controls switch row.
func ASUSControlsRow(state hardware.ASUSState, wizardMode, staged bool) HardwareRowView {
	row := HardwareRowView{
		Title: "ASUS Laptop Controls",
	}

	if wizardMode {
		row.Active = staged
		row.Sensitive = state.ControlsEnabled() || state.CanEnable()
		switch {
		case state.ControlsEnabled():
			row.Subtitle = "Fan curves, battery charge limits, and ROG Control Center are active."
		case !state.BrewAvailable:
			row.Subtitle = "Homebrew is required to install ASUS laptop tools."
		case !state.HelperSupported:
			row.Subtitle = "Your system image doesn't support enabling ASUS services here."
		case !state.AskpassAvailable && !state.CtlInstalled:
			row.Subtitle = "A graphical password prompt is required to install asusctl."
		case staged:
			row.Subtitle = "Installs asusctl and ROG Control Center, enables system services, and asks for your password when you click Next."
		default:
			row.Subtitle = "Turn on to install asusctl and ROG Control Center when you click Next."
		}
		return row
	}

	row.Active = state.ControlsEnabled()
	row.Sensitive = state.ControlsEnabled() || state.CanEnable()
	row.ShowRemove = state.Partial() && state.CanDisable()
	switch {
	case state.ControlsEnabled():
		row.Subtitle = "Fan curves, battery charge limits, and ROG Control Center are active."
	case state.InventoryErr != nil && !state.CtlInstalled && !state.GUIInstalled:
		row.ShowRemove = false
		row.Subtitle = "Couldn't check installed packages. Refresh to try again."
	case state.Partial():
		switch {
		case state.CanEnable() && row.ShowRemove:
			row.Subtitle = "Partially set up. Turn on to finish, or choose Remove."
		case row.ShowRemove:
			row.Subtitle = "Partially set up and can't be finished here. Choose Remove."
		default:
			row.Subtitle = "Partially set up. Your system image doesn't support changing ASUS services here."
		}
	case state.InventoryErr != nil && !state.CtlInstalled && !state.GUIInstalled:
		row.Subtitle = "Couldn't check installed packages. Refresh to try again."
	case !state.BrewAvailable:
		row.Subtitle = "Homebrew is required to install ASUS laptop tools."
	case !state.HelperSupported:
		row.Subtitle = "Your system image doesn't support enabling ASUS services here."
	case !state.AskpassAvailable && !state.CtlInstalled:
		row.Subtitle = "A graphical password prompt is required to install asusctl."
	default:
		row.Subtitle = "Installs asusctl and ROG Control Center for fan curves, battery limits, and keyboard lighting. Asks for your password."
	}
	return row
}

// ASUSDisableConfirmation returns the alert dialog title and body for disabling ASUS controls.
func ASUSDisableConfirmation() (string, string) {
	return "Turn Off ASUS Laptop Controls?",
		"This stops ASUS system services for everyone on this computer and removes asusctl and ROG Control Center."
}

// OEMLogoRow describes the top-bar menu logo switch for the detected OEM vendor.
func OEMLogoRow(info hardware.Info, menuIcon devmenu.MenuIconState, wizardMode, staged bool) HardwareRowView {
	vendor := info.VendorTitle()
	if vendor == "" {
		vendor = "Hardware"
	}
	row := HardwareRowView{
		Title:     vendor + " Top-Bar Logo",
		Sensitive: menuIcon.Available,
	}

	activeNow := hardware.LogoActive(info, menuIcon)
	if wizardMode {
		row.Active = staged && menuIcon.Available
	} else {
		row.Active = activeNow
	}

	switch {
	case !menuIcon.Available:
		row.Subtitle = "Requires the GNOME Custom Command Menu extension."
	case menuIcon.OverriddenByLivery && !activeNow && (!wizardMode || !staged):
		row.Subtitle = "Overridden by your Livery top-bar icon."
	case wizardMode && staged && !activeNow:
		row.Subtitle = "Shows the " + vendor + " logo in the top bar when you click Next."
	case activeNow:
		row.Subtitle = "Showing the " + vendor + " logo in the top bar."
	default:
		row.Subtitle = "Shows the " + vendor + " logo in the GNOME top bar menu."
	}
	return row
}

// FrameworkToolRow describes the framework-tool switch row.
func FrameworkToolRow(state hardware.FrameworkState, wizardMode, staged bool) HardwareRowView {
	row := HardwareRowView{
		Title:     "Framework System Tool",
		Sensitive: state.ToolInstalled || state.BrewAvailable,
	}
	if wizardMode {
		row.Active = staged
	} else {
		row.Active = state.ToolInstalled
	}
	switch {
	case !state.BrewAvailable && !state.ToolInstalled:
		row.Subtitle = "Homebrew is required to install Framework System Tool."
	case state.InventoryErr != nil && !state.ToolInstalled:
		row.Subtitle = "Couldn't check installed packages. Refresh to try again."
	case state.ToolInstalled:
		row.Subtitle = "Installed (framework_tool) for firmware and hardware diagnostics."
	case wizardMode && staged:
		row.Subtitle = "Installs framework_tool via Homebrew when you click Next."
	default:
		row.Subtitle = "Command-line tool (framework_tool) for Framework firmware and hardware diagnostics."
	}
	return row
}

// FrameworkWallpapersRow describes the framework-wallpapers switch row.
func FrameworkWallpapersRow(state hardware.FrameworkState, wizardMode, staged bool) HardwareRowView {
	row := HardwareRowView{
		Title:     "Framework Wallpapers",
		Sensitive: state.WallpapersInstalled || state.BrewAvailable,
	}
	if wizardMode {
		row.Active = staged
	} else {
		row.Active = state.WallpapersInstalled && state.WallpapersLinked
	}
	switch {
	case !state.BrewAvailable && !state.WallpapersInstalled:
		row.Subtitle = "Homebrew is required to install Framework Wallpapers."
	case state.InventoryErr != nil && !state.WallpapersInstalled:
		row.Subtitle = "Couldn't check installed packages. Refresh to try again."
	case state.WallpapersInstalled && state.WallpapersLinked:
		row.Subtitle = "Official Framework wallpapers are installed for your account."
	case state.WallpapersInstalled && !state.WallpapersLinked:
		row.Subtitle = "Installed in Homebrew. Turn on to link wallpapers for your account."
	case wizardMode && staged:
		row.Subtitle = "Installs and links official Framework wallpapers when you click Next."
	default:
		row.Subtitle = "Official Framework desktop wallpapers linked for your account."
	}
	return row
}

// FrameworkNaturalScrollRow describes the GNOME mouse natural-scroll toggle row.
func FrameworkNaturalScrollRow(state hardware.FrameworkState, wizardMode, staged bool) HardwareRowView {
	row := HardwareRowView{
		Title:     "Natural Scroll",
		Sensitive: state.NaturalScrollAvailable,
		Subtitle:  "Use reverse touchpad and mouse scrolling direction.",
	}
	if wizardMode {
		row.Active = staged && state.NaturalScrollAvailable
	} else {
		row.Active = state.NaturalScroll
	}
	if !state.NaturalScrollAvailable {
		row.Subtitle = "Available in a GNOME session."
	}
	return row
}

// FrameworkTextScalingRow describes the Framework 13 1.25x display text scaling row.
func FrameworkTextScalingRow(state hardware.FrameworkState, wizardMode, staged bool) HardwareRowView {
	row := HardwareRowView{
		Title:     "125% Display Text Scaling",
		Sensitive: state.TextScalingApplicable && state.NaturalScrollAvailable,
		Subtitle:  "Recommended text scaling for the Framework Laptop 13 display.",
	}
	if wizardMode {
		row.Active = staged && row.Sensitive
	} else {
		row.Active = state.TextScaling125
	}
	return row
}

// FrameworkDesktopAudioRow describes the Framework Desktop WirePlumber audio profile row.
func FrameworkDesktopAudioRow(state hardware.FrameworkState, wizardMode, staged bool) HardwareRowView {
	row := HardwareRowView{
		Title:     "Framework Desktop Audio Profile",
		Sensitive: state.DesktopAudioProfileApplicable,
		Subtitle:  "Prefers HDMI audio and boosts the onboard microphone priority.",
	}
	if wizardMode {
		row.Active = staged && state.DesktopAudioProfileApplicable
	} else {
		row.Active = state.DesktopAudioProfileInstalled
	}
	return row
}

// HardwareWizardSuccessToast returns the confirmation toast after wizard commit-on-Next.
func HardwareWizardSuccessToast(info hardware.Info, dryRun bool) string {
	if dryRun {
		return "Preview only — hardware setup was not changed."
	}
	return info.VendorTitle() + " hardware support is ready."
}
