package pageview

import "github.com/projectbluefin/chairlift/internal/shellextensions"

// DesktopIntegrationRow is what one Desktop integrations row shows after
// GNOME's extension lists were read.
type DesktopIntegrationRow struct {
	// Active is the switch position. It is GNOME's observed enabled state,
	// never the catalog default: an extension that is not installed, or a
	// host whose extension lists could not be read, shows off.
	Active bool
	// Sensitive is true only when the extension is installed and the read
	// succeeded, so the switch can be changed.
	Sensitive bool
	Subtitle  string
	// Tooltip explains why the switch cannot be changed when Sensitive is
	// false, and is empty when the switch is usable.
	Tooltip string
}

// DesktopIntegration maps one extension's observed state to its row. loadErr
// is the error from shellextensions.Load; states is its result. Both
// shellextensions.ErrUnsupported (desktops without gnome-extensions) and other
// load errors leave the switch off and insensitive with a "Requires GNOME."
// explanation.
func DesktopIntegration(extension shellextensions.Extension, states map[string]shellextensions.State, loadErr error) DesktopIntegrationRow {
	if loadErr != nil {
		const msg = "Requires GNOME."
		return DesktopIntegrationRow{Subtitle: msg, Tooltip: msg}
	}
	state := states[extension.UUID]
	if !state.Installed {
		const msg = "Not available on this computer."
		return DesktopIntegrationRow{Subtitle: msg, Tooltip: msg}
	}
	return DesktopIntegrationRow{Active: state.Enabled, Sensitive: true, Subtitle: extension.Description}
}
