package views

import (
	"context"
	"fmt"
	"log"
	"time"

	"codeberg.org/puregotk/puregotk/v4/adw"
	sgtk "github.com/frostyard/snowkit/gtk"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/netbird"
	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/shellextensions"
	"github.com/projectbluefin/chairlift/internal/ublue"
	"github.com/projectbluefin/chairlift/internal/ubluehelper"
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

	var tailscaleRow *adw.ActionRow
	var tailscaleToggle *guardedSwitch
	var tailscaleExt shellextensions.Extension

	for _, extension := range shellextensions.Catalog() {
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
						log.Printf("views: reading desktop integrations failed: %v", readErr)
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

		if extension.UUID == shellextensions.TailscaleUUID {
			tailscaleRow = row
			tailscaleToggle = toggle
			tailscaleExt = extension
		}

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			states, err := shellextensions.Load(ctx)
			sgtk.RunOnMainThread(func() {
				if err != nil {
					log.Printf("views: desktop integrations unavailable: %v", err)
				}
				// The switch starts at the catalog default; replace it with
				// GNOME's observed state on every path, so a missing
				// extension or tool never reads as enabled.
				applyDesktopIntegrationRow(row, toggle, pageview.DesktopIntegration(extension, states, err))
			})
		}()
	}

	uh.buildNetBirdIntegrationRow(group, tailscaleRow, tailscaleToggle, tailscaleExt)
}

func (uh *UserHome) buildNetBirdIntegrationRow(
	group *adw.PreferencesGroup,
	tailscaleRow *adw.ActionRow,
	tailscaleToggle *guardedSwitch,
	tailscaleExt shellextensions.Extension,
) {
	row := adw.NewActionRow()
	row.SetTitle("NetBird Integration")
	row.SetSubtitle("Checking…")

	helperSupported := func() bool {
		if dryrun.Enabled() {
			return ublue.StatusCached().Supports(ubluehelper.CommandNetBirdEnable, ubluehelper.CommandNetBirdDisable)
		}
		return ublue.NetBirdServiceSupported()
	}

	var toggle *guardedSwitch
	toggle = newGuardedSwitch(false, func(enabled bool) {
		toggle.widget.SetSensitive(false)
		go func() {
			ctx, cancel := ublue.DefaultContext()
			defer cancel()

			serviceErr := ublue.SetNetBirdService(ctx, enabled)
			var swapErr error
			if serviceErr == nil {
				extCtx, extCancel := context.WithTimeout(context.Background(), 15*time.Second)
				states, loadErr := shellextensions.Load(extCtx)
				if loadErr == nil || dryrun.Enabled() {
					swapErr = shellextensions.SwapNetBirdExtensions(extCtx, enabled, states)
				} else {
					swapErr = loadErr
				}
				extCancel()
			}

			probeCtx, probeCancel := context.WithTimeout(context.Background(), 15*time.Second)
			state, detectErr := netbird.Detect(probeCtx)
			extStates, extReadErr := shellextensions.Load(probeCtx)
			probeCancel()
			supported := helperSupported()

			sgtk.RunOnMainThread(func() {
				applyDesktopIntegrationRow(row, toggle, pageview.NetBirdIntegration(state, detectErr, supported))
				if tailscaleRow != nil && tailscaleToggle != nil && extReadErr == nil {
					applyDesktopIntegrationRow(tailscaleRow, tailscaleToggle, pageview.DesktopIntegration(tailscaleExt, extStates, nil))
				}

				switch {
				case serviceErr != nil && pkexec.IsAuthDismissed(serviceErr):
					// User dismissed authentication; row already reverted to observed state.
				case serviceErr != nil:
					log.Printf("views: changing netbird.service failed: %v", serviceErr)
					uh.toastAdder.ShowErrorToast("Couldn't change NetBird Integration. Try again.")
				case swapErr != nil:
					log.Printf("views: swapping NetBird GNOME extensions failed: %v", swapErr)
					uh.toastAdder.ShowErrorToast("NetBird service changed, but GNOME Quick Settings could not be updated.")
				case dryrun.Enabled():
					uh.toastAdder.ShowToast("[DRY-RUN] Preview: NetBird integration would change — no changes made")
				}
			})
		}()
	})
	toggle.widget.SetSensitive(false)
	row.AddSuffix(&toggle.widget.Widget)
	row.SetActivatableWidget(&toggle.widget.Widget)
	group.Add(&row.Widget)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		state, err := netbird.Detect(ctx)
		supported := helperSupported()
		sgtk.RunOnMainThread(func() {
			if err != nil {
				log.Printf("views: netbird service state unavailable: %v", err)
			}
			applyDesktopIntegrationRow(row, toggle, pageview.NetBirdIntegration(state, err, supported))
		})
	}()
}
