package views

import (
	"context"
	"log"
	"os"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	sgtk "github.com/frostyard/snowkit/gtk"
	"github.com/projectbluefin/chairlift/internal/anticheat"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/greeting"
	"github.com/projectbluefin/chairlift/internal/netmon"
	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/ublue"
	"github.com/projectbluefin/chairlift/internal/ubluehelper"
)

// addGreetingRow adds the login greeting switch to the Terminal group on
// hosts that have the greeting.
func (uh *UserHome) addGreetingRow(group *adw.PreferencesGroup) {
	home, err := os.UserHomeDir()
	if err != nil || !greeting.Available() {
		return
	}
	on, err := greeting.Enabled(home)
	if err != nil {
		log.Printf("views: reading the terminal greeting setting: %v", err)
		return
	}
	row := adw.NewActionRow()
	row.SetTitle("Terminal Greeting")
	row.SetSubtitle("Show tips and system information when a terminal opens")

	var toggle *guardedSwitch
	toggle = newGuardedSwitch(on, func(want bool) {
		if dryrun.Enabled() {
			toggle.set(!want)
			uh.toastAdder.ShowToast("Preview: the greeting setting was not changed")
			return
		}
		if err := greeting.Set(home, want); err != nil {
			toggle.set(!want)
			uh.toastAdder.ShowErrorToast("Couldn't change the terminal greeting")
			log.Printf("views: changing the terminal greeting: %v", err)
			return
		}
		toggle.set(want)
	})
	SetAccessibleLabel(toggle.widget, "Terminal Greeting")
	row.AddSuffix(&toggle.widget.Widget)
	row.SetActivatableWidget(&toggle.widget.Widget)
	group.Add(&row.Widget)
}

// buildMonitoringGroup adds the per-program network monitoring switch on
// images that ship the unit and whose helper can change it.
func (uh *UserHome) buildMonitoringGroup(page *adw.PreferencesPage) bool {
	if !netmon.Available() {
		return false
	}
	status := ublue.StatusCached()
	if !status.Supports(ubluehelper.CommandNetmonEnable, ubluehelper.CommandNetmonDisable) {
		return false
	}

	group := adw.NewPreferencesGroup()
	group.SetTitle("Monitoring")
	row := adw.NewActionRow()
	row.SetTitle("Network Use by App")
	row.SetSubtitle("Lets every user on this computer watch network traffic. Close Mission Center before changing it.")

	busy := false
	var toggle *guardedSwitch
	toggle = newGuardedSwitch(false, func(want bool) {
		if busy {
			toggle.set(!want)
			return
		}
		busy = true
		toggle.widget.SetSensitive(false)
		go func() {
			err := ublue.SetNetworkMonitoring(context.Background(), want)
			sgtk.RunOnMainThread(func() {
				busy = false
				toggle.widget.SetSensitive(true)
				switch {
				case err != nil:
					toggle.set(!want)
					uh.toastAdder.ShowErrorToast(pkexec.UserMessage(err, "Couldn't change network monitoring. Try again."))
					log.Printf("views: changing network monitoring: %v", err)
				case dryrun.Enabled():
					toggle.set(!want)
					uh.toastAdder.ShowToast("Preview: network monitoring was not changed")
				default:
					toggle.set(want)
				}
			})
		}()
	})
	SetAccessibleLabel(toggle.widget, "Network Use by App")
	toggle.widget.SetSensitive(false)
	row.AddSuffix(&toggle.widget.Widget)
	row.SetActivatableWidget(&toggle.widget.Widget)
	group.Add(&row.Widget)
	page.Add(group)

	go func() {
		on, err := netmon.Enabled(context.Background())
		sgtk.RunOnMainThread(func() {
			if err != nil {
				row.SetSubtitle("Couldn't read the current setting")
				log.Printf("views: reading network monitoring: %v", err)
				return
			}
			toggle.set(on)
			toggle.widget.SetSensitive(true)
		})
	}()
	return true
}

// addAntiCheatRow offers the image's Easy Anti-Cheat readiness report.
func (uh *UserHome) addAntiCheatRow(group *adw.PreferencesGroup) {
	tool, ok := anticheat.Find()
	if !ok {
		return
	}
	row := adw.NewActionRow()
	row.SetTitle("Anti-Cheat Readiness")
	row.SetSubtitle("See what online games with Easy Anti-Cheat need from this computer")
	button := gtk.NewButtonWithLabel("Check")
	button.SetValign(gtk.AlignCenterValue)
	clicked := func(gtk.Button) {
		button.SetSensitive(false)
		go func() {
			report, err := anticheat.Run(context.Background(), tool)
			sgtk.RunOnMainThread(func() {
				button.SetSensitive(true)
				if err != nil {
					uh.toastAdder.ShowErrorToast("Couldn't check anti-cheat readiness")
					log.Printf("views: anti-cheat check: %v", err)
					return
				}
				uh.showAntiCheatReport(report)
			})
		}()
	}
	button.ConnectClicked(&clicked)
	row.AddSuffix(&button.Widget)
	row.SetActivatableWidget(&button.Widget)
	group.Add(&row.Widget)
}

func (uh *UserHome) showAntiCheatReport(report string) {
	dialog := adw.NewAlertDialog("Anti-Cheat Readiness", "")
	label := gtk.NewLabel(report)
	label.SetWrap(true)
	label.SetSelectable(true)
	label.SetXalign(0)
	scroller := gtk.NewScrolledWindow()
	scroller.SetPolicy(gtk.PolicyNeverValue, gtk.PolicyAutomaticValue)
	scroller.SetMinContentHeight(360)
	scroller.SetChild(&label.Widget)
	dialog.SetExtraChild(&scroller.Widget)
	dialog.AddResponse("close", "Close")
	dialog.SetCloseResponse("close")
	dialog.Present(&uh.featuresPage.Widget)
}
