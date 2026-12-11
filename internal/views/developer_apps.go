package views

import (
	"context"
	"fmt"
	"log"

	"github.com/projectbluefin/chairlift/internal/developerapps"
	"github.com/projectbluefin/chairlift/internal/devtools"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/views/actionstate"
	"github.com/projectbluefin/chairlift/internal/views/pageview"

	sgtk "github.com/frostyard/snowkit/gtk"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

type developerAppRow struct {
	app     developerapps.App
	row     *adw.ActionRow
	button  *gtk.Button
	spinner *gtk.Spinner
	status  developerapps.Status
	checked bool
}

type developerAppsView struct {
	rows       []*developerAppRow
	buttons    buttonRoute
	refresh    actionstate.RefreshGate
	installing bool // GTK-thread only; passive reads stand aside during a mutation.
}

// buildDeveloperAppsGroup makes the curated IDE catalog part of Developer Mode
// itself. Installing an editor does not enable Developer Mode or launch a store.
func (uh *UserHome) buildDeveloperAppsGroup(page *adw.PreferencesPage) {
	group := adw.NewPreferencesGroup()
	group.SetTitle("Development Apps")
	group.SetDescription("Install editors and IDEs. Works with or without Developer Mode.")
	view := &developerAppsView{}
	uh.developerApps = view
	for _, app := range developerapps.Catalog() {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetTitle(app.Name)
		row.SetSubtitle(developerAppSubtitle(app))
		button := gtk.NewButtonWithLabel("Checking…")
		button.SetValign(gtk.AlignCenterValue)
		button.SetSensitive(false)
		spinner := newActivitySpinner()
		row.AddSuffix(&spinner.Widget)
		row.AddSuffix(&button.Widget)
		row.SetActivatableWidget(&button.Widget)
		setPackageButtonLabel(button, "Checking…", app.Name)
		item := &developerAppRow{app: app, row: row, button: button, spinner: spinner}
		view.rows = append(view.rows, item)
		view.buttons.connect(button, func(gtk.Button) { uh.installDeveloperApp(item) })
		group.Add(&row.Widget)
	}
	page.Add(group)
	uh.refreshDeveloperApps()
}

func developerAppSubtitle(app developerapps.App) string {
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

func editorKindForApp(id string) (devtools.EditorKind, bool) {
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

func (uh *UserHome) renderDeveloperApp(item *developerAppRow) {
	text := developerAppSubtitle(item.app)
	switch {
	case item.status.Installed:
		setPackageButtonLabel(item.button, "Installed", item.app.Name)
	case item.status.Err != nil:
		setPackageButtonLabel(item.button, "Retry", item.app.Name)
		text += " · Couldn't check installed status."
	case !item.status.Available:
		setPackageButtonLabel(item.button, "Unavailable", item.app.Name)
		text += " · " + item.status.Reason
	default:
		setPackageButtonLabel(item.button, "Install", item.app.Name)
	}
	item.row.SetSubtitle(text)
	item.button.SetSensitive(!uh.developerGate.Running() && !item.status.Installed && (item.status.Available || item.status.Err != nil))
}

// refreshDeveloperApps shares one batch across all rows; generations keep a
// passive inventory read from overwriting a newer install result.
func (uh *UserHome) refreshDeveloperApps() {
	view := uh.developerApps
	if view == nil || view.installing {
		return
	}
	generation := view.refresh.Begin()
	apps := make([]developerapps.App, len(view.rows))
	for i, item := range view.rows {
		apps[i] = item.app
	}
	go func() {
		states := developerapps.Inspect(apps)
		sgtk.RunOnMainThread(func() {
			if view.installing || !view.refresh.IsCurrent(generation) {
				return
			}
			for i, item := range view.rows {
				item.status = states[i]
				item.checked = true
				uh.renderDeveloperApp(item)
			}
		})
	}()
}

type developerAppInstallOutcome struct {
	state         developerapps.Status
	err           error
	extErr        error
	preview       bool
	hasExtensions bool
}

func runDeveloperAppInstall(
	app developerapps.App,
	preview bool,
	install func(developerapps.App) (developerapps.Status, error),
	setupEditor func(context.Context, devtools.EditorKind, func(string)) error,
) developerAppInstallOutcome {
	state, err := install(app)
	var extErr error
	editorKind, hasExtensions := editorKindForApp(app.ID)
	if err == nil && hasExtensions && !preview {
		extErr = setupEditor(context.Background(), editorKind, nil)
	}
	return developerAppInstallOutcome{
		state:         state,
		err:           err,
		extErr:        extErr,
		preview:       preview,
		hasExtensions: hasExtensions,
	}
}

func developerAppInstallToast(appName string, outcome developerAppInstallOutcome) (message string, isError bool) {
	switch {
	case outcome.err != nil:
		return "Couldn't install " + appName + ". Details are in the log.", true
	case outcome.preview:
		return "[DRY-RUN] Preview: would install " + appName + " — no changes made", false
	case outcome.extErr != nil:
		return appName + " is installed, but couldn't install extensions. Details are in the log.", true
	case outcome.hasExtensions:
		return appName + " and its extensions are installed.", false
	default:
		return appName + " is installed.", false
	}
}

func (uh *UserHome) installDeveloperApp(item *developerAppRow) {
	if item.status.Err != nil {
		uh.refreshDeveloperApps()
		return
	}
	if !item.checked || item.status.Installed || !item.status.Available || !uh.developerGate.TryStart() {
		return
	}
	// A Homebrew install must not start beside Free Up Space's `brew cleanup`
	// or an update run (#817).
	if !uh.updateShell.beginMutation("Installing " + item.app.Name) {
		uh.developerGate.Reset()
		uh.toastAdder.ShowToast(pageview.UpdateBusyToast)
		return
	}
	view := uh.developerApps
	view.installing = true
	view.refresh.Begin() // Invalidate observations made before this mutation.
	uh.setDeveloperSensitive(false)
	setPackageButtonLabel(item.button, "Installing…", item.app.Name)
	setActivitySpinner(item.spinner, true)
	preview := dryrun.Enabled()
	go func() {
		outcome := runDeveloperAppInstall(item.app, preview, developerapps.Install, devtools.SetupEditor)
		sgtk.RunOnMainThread(func() {
			uh.updateShell.finishMutation()
			view.refresh.Begin() // Reject any inventory snapshot predating completion.
			view.installing = false
			uh.developerGate.Reset()
			setActivitySpinner(item.spinner, false)
			item.status = outcome.state
			uh.renderDeveloperApp(item)
			uh.setDeveloperSensitive(true)
			if outcome.err != nil {
				log.Printf("views: installing %s: %v", item.app.Name, outcome.err)
				item.row.SetSubtitle(developerAppSubtitle(item.app) + " · Couldn't install. Try again.")
			} else if outcome.extErr != nil {
				log.Printf("views: installing %s extensions: %v", item.app.Name, outcome.extErr)
			}
			msg, isErr := developerAppInstallToast(item.app.Name, outcome)
			if isErr {
				uh.toastAdder.ShowErrorToast(msg)
			} else {
				uh.toastAdder.ShowToast(msg)
			}
			if outcome.err == nil && !preview && item.app.Source == developerapps.Homebrew {
				uh.homebrewInventoryChanged()
			} else {
				uh.refreshDeveloperApps()
			}
		})
	}()
}
