package views

import (
	"log"

	"github.com/projectbluefin/chairlift/internal/views/pageview"

	"codeberg.org/puregotk/puregotk/v4/adw"
)

// buildResetGroup builds the System Reset group on the Maintenance page.
//
// ChairLift targets composefs hosts exclusively, where upstream
// `bootc install reset --experimental` currently fails with
// "OSTree storage not initialized". Rather than offering a dead button or
// silently omitting the feature, this group shows a single informational row
// explaining that full-image Factory Reset is waiting on upstream bootc
// support.
func (uh *UserHome) buildResetGroup(page *adw.PreferencesPage) {
	group := adw.NewPreferencesGroup()
	group.SetTitle("System Reset")
	group.SetDescription("Reset this computer back to its original system image.")

	row := adw.NewActionRow()
	presentation := pageview.FactoryResetUnavailableRow()
	row.SetTitle(presentation.Title)
	row.SetSubtitle(presentation.Subtitle)
	group.Add(&row.Widget)

	page.Add(group)
	log.Printf("views: reset group built")
}
