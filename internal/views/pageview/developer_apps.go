package pageview

import (
	"context"
	"fmt"

	"github.com/projectbluefin/chairlift/internal/developerapps"
	"github.com/projectbluefin/chairlift/internal/devtools"
)

// DeveloperAppInstallOutcome captures the result of installing a curated
// developer app and any associated editor extensions.
type DeveloperAppInstallOutcome struct {
	State         developerapps.Status
	Err           error
	ExtErr        error
	Preview       bool
	HasExtensions bool
}

// DeveloperAppSubtitle formats the row subtitle for a curated developer app,
// including its package source and any Bluefin extensions installed with it.
func DeveloperAppSubtitle(app developerapps.App) string {
	source := string(app.Source)
	if app.Source == developerapps.Flatpak {
		remote := app.Remote
		switch remote {
		case "flatpark":
			remote = "FlatPark"
		case "flathub":
			remote = "Flathub"
		}
		source = fmt.Sprintf("Flatpak (%s) · system scope", remote)
	}
	return app.Description + " · " + source + developerAppExtensionNote(app.ID)
}

func developerAppExtensionNote(id string) string {
	switch id {
	case "vscode":
		return " · Includes Bluefin DX extensions (ms-vscode-remote.remote-containers, ms-vscode-remote.remote-ssh, ms-azuretools.vscode-containers)"
	case "vscodium", "antigravity":
		return " · Includes ms-azuretools.vscode-containers extension"
	default:
		return ""
	}
}

// EditorKindForApp maps a curated developer app ID to its devtools.EditorKind.
func EditorKindForApp(id string) (devtools.EditorKind, bool) {
	switch id {
	case "vscode":
		return devtools.EditorVSCode, true
	case "vscodium":
		return devtools.EditorVSCodium, true
	case "antigravity":
		return devtools.EditorAntigravity, true
	default:
		return "", false
	}
}

// RunDeveloperAppInstall installs a curated developer app and, for supported
// editors outside dry-run preview mode, installs its Bluefin extensions.
func RunDeveloperAppInstall(
	app developerapps.App,
	preview bool,
	install func(developerapps.App) (developerapps.Status, error),
	setupEditor func(context.Context, devtools.EditorKind, func(string)) error,
) DeveloperAppInstallOutcome {
	state, err := install(app)
	var extErr error
	editorKind, hasExtensions := EditorKindForApp(app.ID)
	if err == nil && hasExtensions && !preview {
		extErr = setupEditor(context.Background(), editorKind, nil)
	}
	return DeveloperAppInstallOutcome{
		State:         state,
		Err:           err,
		ExtErr:        extErr,
		Preview:       preview,
		HasExtensions: hasExtensions,
	}
}

// DeveloperAppInstallToast returns the user-facing toast message and whether it
// should be presented as an error toast.
func DeveloperAppInstallToast(appName string, outcome DeveloperAppInstallOutcome) (message string, isError bool) {
	switch {
	case outcome.Err != nil:
		return "Couldn't install " + appName + ". Details are in the log.", true
	case outcome.Preview:
		return "[DRY-RUN] Preview: would install " + appName + " — no changes made", false
	case outcome.ExtErr != nil:
		return appName + " is installed, but couldn't install extensions. Details are in the log.", true
	case outcome.HasExtensions:
		return appName + " and its extensions are installed.", false
	default:
		return appName + " is installed.", false
	}
}
