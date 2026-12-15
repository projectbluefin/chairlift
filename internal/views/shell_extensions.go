package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"codeberg.org/puregotk/puregotk/v4/adw"
	sgtk "github.com/frostyard/snowkit/gtk"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/shellextensions"
	"github.com/projectbluefin/chairlift/internal/views/pageview"
)

// applyDesktopIntegrationRow updates the row's switch state, subtitle, and
// tooltip from a pure pageview presentation. Setting the tooltip on the row
// ensures hover still shows the explanation when the switch is insensitive.
func applyDesktopIntegrationRow(row *adw.ActionRow, toggle *guardedSwitch, view pageview.DesktopIntegrationRow) {
	toggle.set(view.Active)
	toggle.widget.SetSensitive(view.Sensitive)
	row.SetSubtitle(view.Subtitle)
	if view.Tooltip != "" {
		row.SetTooltipText(view.Tooltip)
	} else {
		row.SetHasTooltip(false)
	}
}

// buildShellExtensionsGroup never writes on load. GNOME owns saved preferences;
// defaults are used only until the real state has been read successfully.
func (uh *UserHome) buildShellExtensionsGroup(page *adw.PreferencesPage) {
	group := adw.NewPreferencesGroup()
	group.SetTitle("Desktop Integrations")
	group.SetDescription("Choose what appears in Quick Settings.")
	page.Add(group)
	type extensionRow struct {
		extension shellextensions.Extension
		row       *adw.ActionRow
		toggle    *guardedSwitch
	}
	catalog := shellextensions.Catalog()
	rows := make([]extensionRow, 0, len(catalog))
	for _, extension := range catalog {
		row := adw.NewActionRow()
		row.SetTitle(extension.Title)
		row.SetSubtitle("Checking…")
		var toggle *guardedSwitch
		toggle = newGuardedSwitch(extension.DefaultEnabled, func(enabled bool) {
			toggle.widget.SetSensitive(false)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				err := shellextensions.SetEnabled(ctx, extension.UUID, enabled)
				states, readErr := shellextensions.Load(ctx)
				sgtk.RunOnMainThread(func() {
					if readErr != nil {
						if !errors.Is(readErr, shellextensions.ErrUnsupported) {
							log.Printf("views: reading desktop integrations failed: %v", readErr)
						}
						const msg = "Couldn't check this setting. Reopen the app to try again."
						toggle.set(!enabled)
						row.SetSubtitle(msg)
						row.SetTooltipText(msg)
					} else {
						state := states[extension.UUID]
						applyDesktopIntegrationRow(row, toggle, pageview.DesktopIntegration(extension, states, nil))
						if err == nil && !dryrun.Enabled() && state.Enabled != enabled {
							err = fmt.Errorf("GNOME did not apply the requested change")
						}
					}
					if err != nil {
						log.Printf("views: changing %s failed: %v", extension.UUID, err)
						uh.toastAdder.ShowErrorToast("Couldn't change " + extension.Title + ". Try again.")
					} else if readErr != nil {
						uh.toastAdder.ShowErrorToast("Couldn't check whether the change worked.")
					} else if dryrun.Enabled() {
						uh.toastAdder.ShowToast("[DRY-RUN] Preview: desktop integration would change — no changes made")
					}
				})
			}()
		})
		toggle.widget.SetSensitive(false)
		row.AddSuffix(&toggle.widget.Widget)
		row.SetActivatableWidget(&toggle.widget.Widget)
		group.Add(&row.Widget)
		rows = append(rows, extensionRow{extension: extension, row: row, toggle: toggle})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		states, err := shellextensions.Load(ctx)
		sgtk.RunOnMainThread(func() {
			if err != nil && !errors.Is(err, shellextensions.ErrUnsupported) {
				log.Printf("views: desktop integrations unavailable: %v", err)
			}
			// The switches start at the catalog defaults; replace them with
			// GNOME's observed state on every path, so a missing extension or
			// unsupported desktop never reads as enabled.
			for _, item := range rows {
				applyDesktopIntegrationRow(item.row, item.toggle, pageview.DesktopIntegration(item.extension, states, err))
			}
		})
	}()
}
