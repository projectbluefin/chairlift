package views

import (
	"context"
	"log"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	sgtk "github.com/frostyard/snowkit/gtk"

	"github.com/projectbluefin/chairlift/internal/devmenu"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/hardware"
	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/views/pageview"
)

func (uh *UserHome) buildHardwarePage() {
	page := uh.hardwarePrefsPage
	if page == nil {
		return
	}
	if !uh.groupEnabled("hardware_page", "oem_hardware_group") {
		return
	}

	info := hardware.DetectInfo("")
	if !info.Supported() {
		return
	}
	uh.hardwareInfo = info
	page.SetDescription(pageview.HardwarePageDescription)

	uh.buildHardwareBannerGroup(page, info)
	if info.IsASUS() {
		uh.buildASUSGroups(page, info)
	} else if info.IsFramework() {
		uh.buildFrameworkGroups(page, info)
	}

	uh.syncHardwareWidgets()
	go uh.refreshHardwareState()
}

func (uh *UserHome) buildHardwareBannerGroup(page *adw.PreferencesPage, info hardware.Info) {
	group := adw.NewPreferencesGroup()
	banner := pageview.HardwareBanner(info, false, uh.hardwareWizardMode)
	group.SetTitle(banner.Title)
	group.SetDescription(banner.Description)

	refreshBtn := newIconButton("view-refresh-symbolic", "Refresh Hardware Status")
	refreshClicked := func(_ gtk.Button) {
		if uh.hardwareGate.Running() {
			return
		}
		go uh.refreshHardwareState()
	}
	refreshBtn.ConnectClicked(&refreshClicked)
	group.SetHeaderSuffix(&refreshBtn.Widget)
	uh.hardwareRefreshBtn = refreshBtn

	row := adw.NewActionRow()
	row.SetTitle(banner.DeviceLabel)
	row.SetSubtitle(info.VendorTitle() + " hardware detected")

	iconName := resolveThemedIcon(banner.IconName, "computer-symbolic")
	icon := gtk.NewImageFromIconName(iconName)
	icon.SetPixelSize(48)
	icon.AddCssClass("dim-label")
	SetAccessibleLabel(icon, info.VendorTitle()+" logo")
	row.AddPrefix(&icon.Widget)

	spinner := newActivitySpinner()
	row.AddSuffix(&spinner.Widget)

	status := gtk.NewLabel(banner.StatusLabel)
	status.SetValign(gtk.AlignCenterValue)
	status.AddCssClass("dim-label")
	row.AddSuffix(&status.Widget)

	group.Add(&row.Widget)
	page.Add(group)

	uh.hardwareBannerGroup = group
	uh.hardwareBannerRow = row
	uh.hardwareBannerIcon = icon
	uh.hardwareBannerStatus = status
	uh.hardwareBannerSpinner = spinner
}

func (uh *UserHome) buildASUSGroups(page *adw.PreferencesPage, info hardware.Info) {
	group := adw.NewPreferencesGroup()
	group.SetTitle("ASUS Laptop Enablement")

	uh.hardwareASUSSpinner = newActivitySpinner()
	asusRowView := pageview.ASUSControlsRow(hardware.ASUSState{}, uh.hardwareWizardMode, false)
	asusRow := adw.NewActionRow()
	asusRow.SetTitle(asusRowView.Title)
	asusRow.SetSubtitle(asusRowView.Subtitle)
	asusRow.AddSuffix(&uh.hardwareASUSSpinner.Widget)

	rogBtn := gtk.NewButtonWithLabel("Open ROG Control Center")
	rogBtn.SetValign(gtk.AlignCenterValue)
	rogBtn.SetVisible(false)
	rogClicked := func(_ gtk.Button) {
		if err := hardware.LaunchROGControlCenter(uh.hardwareASUSState.ROGExecutable, func(runErr error) {
			log.Printf("views: rog-control-center exited with error: %v", runErr)
		}); err != nil {
			uh.toastAdder.ShowErrorToast("Couldn't open ROG Control Center: " + err.Error())
		} else if dryrun.Enabled() {
			uh.toastAdder.ShowToast("[DRY-RUN] Preview: ROG Control Center would open — no changes made")
		}
	}
	rogBtn.ConnectClicked(&rogClicked)
	asusRow.AddSuffix(&rogBtn.Widget)

	removeBtn := gtk.NewButtonWithLabel("Remove")
	removeBtn.SetValign(gtk.AlignCenterValue)
	removeBtn.AddCssClass("destructive-action")
	removeBtn.SetVisible(false)
	removeClicked := func(_ gtk.Button) {
		uh.confirmDisableASUSControls()
	}
	removeBtn.ConnectClicked(&removeClicked)
	asusRow.AddSuffix(&removeBtn.Widget)

	asusToggle := newGuardedSwitch(false, func(enabled bool) {
		uh.onASUSControlsToggled(enabled)
	})
	asusToggle.widget.SetSensitive(false)
	asusRow.AddSuffix(&asusToggle.widget.Widget)
	asusRow.SetActivatableWidget(&asusToggle.widget.Widget)
	group.Add(&asusRow.Widget)

	uh.hardwareASUSRow = asusRow
	uh.hardwareASUSToggle = asusToggle
	uh.hardwareROGBtn = rogBtn
	uh.hardwareASUSRemoveBtn = removeBtn

	uh.addOEMLogoRow(group, info)
	page.Add(group)
}

func (uh *UserHome) buildFrameworkGroups(page *adw.PreferencesPage, info hardware.Info) {
	toolsGroup := adw.NewPreferencesGroup()
	toolsGroup.SetTitle("Framework Tools &amp; Branding")

	uh.hardwareFWToolSpinner = newActivitySpinner()
	toolView := pageview.FrameworkToolRow(hardware.FrameworkState{}, uh.hardwareWizardMode, false)
	toolRow, toolToggle := uh.newHardwareSwitchRow(toolView, uh.hardwareFWToolSpinner, func(enabled bool) {
		uh.onFrameworkToolToggled(enabled)
	})
	toolsGroup.Add(&toolRow.Widget)
	uh.hardwareFWToolRow = toolRow
	uh.hardwareFWToolToggle = toolToggle

	uh.hardwareFWWallSpinner = newActivitySpinner()
	wallView := pageview.FrameworkWallpapersRow(hardware.FrameworkState{}, uh.hardwareWizardMode, false)
	wallRow, wallToggle := uh.newHardwareSwitchRow(wallView, uh.hardwareFWWallSpinner, func(enabled bool) {
		uh.onFrameworkWallpapersToggled(enabled)
	})
	toolsGroup.Add(&wallRow.Widget)
	uh.hardwareFWWallRow = wallRow
	uh.hardwareFWWallToggle = wallToggle

	uh.addOEMLogoRow(toolsGroup, info)
	page.Add(toolsGroup)

	settingsGroup := adw.NewPreferencesGroup()
	settingsGroup.SetTitle("Recommended Settings")

	uh.hardwareFWNatSpinner = newActivitySpinner()
	natView := pageview.FrameworkNaturalScrollRow(hardware.FrameworkState{}, uh.hardwareWizardMode, false)
	natRow, natToggle := uh.newHardwareSwitchRow(natView, uh.hardwareFWNatSpinner, func(enabled bool) {
		uh.onFrameworkNaturalScrollToggled(enabled)
	})
	settingsGroup.Add(&natRow.Widget)
	uh.hardwareFWNatRow = natRow
	uh.hardwareFWNatToggle = natToggle

	if info.IsFramework13LegacyScaling() {
		uh.hardwareFWScalingSpinner = newActivitySpinner()
		scaleView := pageview.FrameworkTextScalingRow(hardware.FrameworkState{}, uh.hardwareWizardMode, false)
		scaleRow, scaleToggle := uh.newHardwareSwitchRow(scaleView, uh.hardwareFWScalingSpinner, func(enabled bool) {
			uh.onFrameworkTextScalingToggled(enabled)
		})
		settingsGroup.Add(&scaleRow.Widget)
		uh.hardwareFWScalingRow = scaleRow
		uh.hardwareFWScalingToggle = scaleToggle
	}

	if info.IsFrameworkDesktop() {
		uh.hardwareFWAudioSpinner = newActivitySpinner()
		audioView := pageview.FrameworkDesktopAudioRow(hardware.FrameworkState{}, uh.hardwareWizardMode, false)
		audioRow, audioToggle := uh.newHardwareSwitchRow(audioView, uh.hardwareFWAudioSpinner, func(enabled bool) {
			uh.onFrameworkDesktopAudioToggled(enabled)
		})
		settingsGroup.Add(&audioRow.Widget)
		uh.hardwareFWAudioRow = audioRow
		uh.hardwareFWAudioToggle = audioToggle
	}

	page.Add(settingsGroup)
	uh.hardwareFWSettingsGroup = settingsGroup
}

func (uh *UserHome) addOEMLogoRow(group *adw.PreferencesGroup, info hardware.Info) {
	uh.hardwareLogoSpinner = newActivitySpinner()
	logoView := pageview.OEMLogoRow(info, uh.currentOEMMenuIcon(), uh.hardwareWizardMode, false)
	logoRow, logoToggle := uh.newHardwareSwitchRow(logoView, uh.hardwareLogoSpinner, func(enabled bool) {
		uh.onOEMLogoToggled(enabled)
	})
	group.Add(&logoRow.Widget)
	uh.hardwareLogoRow = logoRow
	uh.hardwareLogoToggle = logoToggle
}

func (uh *UserHome) newHardwareSwitchRow(view pageview.HardwareRowView, spinner *gtk.Spinner, onToggle func(bool)) (*adw.ActionRow, *guardedSwitch) {
	row := adw.NewActionRow()
	row.SetTitle(view.Title)
	row.SetSubtitle(view.Subtitle)
	if spinner != nil {
		row.AddSuffix(&spinner.Widget)
	}
	toggle := newGuardedSwitch(view.Active, onToggle)
	toggle.widget.SetSensitive(false)
	row.AddSuffix(&toggle.widget.Widget)
	row.SetActivatableWidget(&toggle.widget.Widget)
	return row, toggle
}

func (uh *UserHome) refreshHardwareState() {
	info := uh.hardwareInfo
	if !info.Supported() {
		return
	}
	generation := uh.hardwareRefresh.Begin()
	ctx, cancel := hardware.DefaultContext()
	defer cancel()

	var asus hardware.ASUSState
	var fw hardware.FrameworkState
	if info.IsASUS() {
		asus = hardware.ObserveASUS(ctx)
	} else if info.IsFramework() {
		fw = hardware.ObserveFramework(ctx, info)
	}

	sgtk.RunOnMainThread(func() {
		if !uh.hardwareRefresh.IsCurrent(generation) {
			return
		}
		uh.applyObservedHardwareState(asus, fw, !uh.hardwareLoaded)
	})
}

func (uh *UserHome) applyObservedHardwareState(asus hardware.ASUSState, fw hardware.FrameworkState, initWizardDefaults bool) {
	uh.hardwareASUSState = hardware.MergeASUS(uh.hardwareASUSState, asus)
	uh.hardwareFWState = hardware.MergeFramework(uh.hardwareFWState, fw)
	uh.hardwareLoaded = true
	if initWizardDefaults {
		uh.resetHardwareWizardSelections()
	}
	uh.syncHardwareWidgets()
}

func (uh *UserHome) resetHardwareWizardSelections() {
	info := uh.hardwareInfo
	if info.IsASUS() {
		s := uh.hardwareASUSState
		logo := s.MenuIcon.Available && (hardware.LogoActive(info, s.MenuIcon) || (!s.MenuIcon.OverriddenByLivery && !s.MenuIcon.HasCustomOverride))
		uh.hardwareWizardSel = hardware.WizardSelections{
			ASUSControls: s.ControlsEnabled() || s.CanEnable(),
			OEMLogo:      logo,
		}
		return
	}
	if info.IsFramework() {
		s := uh.hardwareFWState
		logo := s.MenuIcon.Available && (hardware.LogoActive(info, s.MenuIcon) || (!s.MenuIcon.OverriddenByLivery && !s.MenuIcon.HasCustomOverride))
		uh.hardwareWizardSel = hardware.WizardSelections{
			FrameworkTool:          s.ToolInstalled || s.BrewAvailable,
			FrameworkWallpapers:    (s.WallpapersInstalled && s.WallpapersLinked) || s.BrewAvailable,
			FrameworkNaturalScroll: s.NaturalScrollAvailable,
			FrameworkTextScaling:   s.TextScalingApplicable && s.NaturalScrollAvailable,
			FrameworkDesktopAudio:  s.DesktopAudioProfileApplicable,
			OEMLogo:                logo,
		}
	}
}

func (uh *UserHome) currentOEMMenuIcon() devmenu.MenuIconState {
	if uh.hardwareInfo.IsASUS() {
		return uh.hardwareASUSState.MenuIcon
	}
	return uh.hardwareFWState.MenuIcon
}

func (uh *UserHome) syncHardwareWidgets() {
	info := uh.hardwareInfo
	if !info.Supported() {
		return
	}

	enabled := false
	if info.IsASUS() {
		enabled = uh.hardwareASUSState.ControlsEnabled() ||
			hardware.LogoActive(info, uh.hardwareASUSState.MenuIcon)
	} else if info.IsFramework() {
		enabled = uh.hardwareFWState.AnyEnabled(info)
	}

	banner := pageview.HardwareBanner(info, enabled, uh.hardwareWizardMode)
	if uh.hardwareBannerGroup != nil {
		uh.hardwareBannerGroup.SetTitle(banner.Title)
		uh.hardwareBannerGroup.SetDescription(banner.Description)
	}
	if uh.hardwareBannerStatus != nil {
		uh.hardwareBannerStatus.SetLabel(banner.StatusLabel)
		uh.hardwareBannerStatus.RemoveCssClass("accent")
		uh.hardwareBannerStatus.RemoveCssClass("dim-label")
		if banner.Enabled {
			uh.hardwareBannerStatus.AddCssClass("accent")
		} else {
			uh.hardwareBannerStatus.AddCssClass("dim-label")
		}
	}
	if uh.hardwareBannerIcon != nil {
		uh.hardwareBannerIcon.RemoveCssClass("accent")
		uh.hardwareBannerIcon.RemoveCssClass("dim-label")
		if banner.Enabled {
			uh.hardwareBannerIcon.AddCssClass("accent")
		} else {
			uh.hardwareBannerIcon.AddCssClass("dim-label")
		}
	}

	busy := uh.hardwareGate.Running()
	loaded := uh.hardwareLoaded
	if uh.hardwareRefreshBtn != nil {
		uh.hardwareRefreshBtn.SetSensitive(!busy)
	}

	if info.IsASUS() {
		v := pageview.ASUSControlsRow(uh.hardwareASUSState, uh.hardwareWizardMode, uh.hardwareWizardSel.ASUSControls)
		if uh.hardwareASUSToggle != nil && uh.hardwareASUSRow != nil {
			uh.hardwareASUSRow.SetTitle(v.Title)
			uh.hardwareASUSRow.SetSubtitle(v.Subtitle)
			uh.hardwareASUSToggle.set(v.Active)
			uh.hardwareASUSToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
		}
		if uh.hardwareASUSRemoveBtn != nil {
			uh.hardwareASUSRemoveBtn.SetVisible(v.ShowRemove)
			uh.hardwareASUSRemoveBtn.SetSensitive(loaded && !busy && uh.hardwareASUSState.CanDisable())
		}
		if uh.hardwareROGBtn != nil {
			uh.hardwareROGBtn.SetVisible(!uh.hardwareWizardMode && uh.hardwareASUSState.ROGExecutable != "")
			uh.hardwareROGBtn.SetSensitive(!busy)
		}
	} else if info.IsFramework() {
		if uh.hardwareFWToolToggle != nil && uh.hardwareFWToolRow != nil {
			v := pageview.FrameworkToolRow(uh.hardwareFWState, uh.hardwareWizardMode, uh.hardwareWizardSel.FrameworkTool)
			uh.hardwareFWToolRow.SetTitle(v.Title)
			uh.hardwareFWToolRow.SetSubtitle(v.Subtitle)
			uh.hardwareFWToolToggle.set(v.Active)
			uh.hardwareFWToolToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
		}
		if uh.hardwareFWWallToggle != nil && uh.hardwareFWWallRow != nil {
			v := pageview.FrameworkWallpapersRow(uh.hardwareFWState, uh.hardwareWizardMode, uh.hardwareWizardSel.FrameworkWallpapers)
			uh.hardwareFWWallRow.SetTitle(v.Title)
			uh.hardwareFWWallRow.SetSubtitle(v.Subtitle)
			uh.hardwareFWWallToggle.set(v.Active)
			uh.hardwareFWWallToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
		}
		anySettings := false
		if uh.hardwareFWNatToggle != nil && uh.hardwareFWNatRow != nil {
			v := pageview.FrameworkNaturalScrollRow(uh.hardwareFWState, uh.hardwareWizardMode, uh.hardwareWizardSel.FrameworkNaturalScroll)
			uh.hardwareFWNatRow.SetTitle(v.Title)
			uh.hardwareFWNatRow.SetSubtitle(v.Subtitle)
			uh.hardwareFWNatToggle.set(v.Active)
			uh.hardwareFWNatToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
			uh.hardwareFWNatRow.SetVisible(uh.hardwareFWState.NaturalScrollAvailable)
			if uh.hardwareFWState.NaturalScrollAvailable {
				anySettings = true
			}
		}
		if uh.hardwareFWScalingToggle != nil && uh.hardwareFWScalingRow != nil {
			v := pageview.FrameworkTextScalingRow(uh.hardwareFWState, uh.hardwareWizardMode, uh.hardwareWizardSel.FrameworkTextScaling)
			uh.hardwareFWScalingRow.SetTitle(v.Title)
			uh.hardwareFWScalingRow.SetSubtitle(v.Subtitle)
			uh.hardwareFWScalingToggle.set(v.Active)
			uh.hardwareFWScalingToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
			show := uh.hardwareFWState.TextScalingApplicable && uh.hardwareFWState.NaturalScrollAvailable
			uh.hardwareFWScalingRow.SetVisible(show)
			if show {
				anySettings = true
			}
		}
		if uh.hardwareFWAudioToggle != nil && uh.hardwareFWAudioRow != nil {
			v := pageview.FrameworkDesktopAudioRow(uh.hardwareFWState, uh.hardwareWizardMode, uh.hardwareWizardSel.FrameworkDesktopAudio)
			uh.hardwareFWAudioRow.SetTitle(v.Title)
			uh.hardwareFWAudioRow.SetSubtitle(v.Subtitle)
			uh.hardwareFWAudioToggle.set(v.Active)
			uh.hardwareFWAudioToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
			uh.hardwareFWAudioRow.SetVisible(uh.hardwareFWState.DesktopAudioProfileApplicable)
			if uh.hardwareFWState.DesktopAudioProfileApplicable {
				anySettings = true
			}
		}
		if uh.hardwareFWSettingsGroup != nil {
			uh.hardwareFWSettingsGroup.SetVisible(!loaded || anySettings)
		}
	}

	if uh.hardwareLogoToggle != nil && uh.hardwareLogoRow != nil {
		v := pageview.OEMLogoRow(info, uh.currentOEMMenuIcon(), uh.hardwareWizardMode, uh.hardwareWizardSel.OEMLogo)
		uh.hardwareLogoRow.SetTitle(v.Title)
		uh.hardwareLogoRow.SetSubtitle(v.Subtitle)
		uh.hardwareLogoToggle.set(v.Active)
		uh.hardwareLogoToggle.widget.SetSensitive(loaded && !busy && v.Sensitive)
	}
}

// setHardwareControlsBusy blocks the page's controls while a change runs.
//
// The runners call it from inside a switch's state-set handler, so it must not
// move a switch: GTK publishes the requested state to assistive technology
// after the handler returns, and a switch already moved back would keep that
// wrong state. The completion callback runs later and restores the position
// through syncHardwareWidgets.
func (uh *UserHome) setHardwareControlsBusy() {
	for _, button := range []*gtk.Button{uh.hardwareRefreshBtn, uh.hardwareASUSRemoveBtn, uh.hardwareROGBtn} {
		if button != nil {
			button.SetSensitive(false)
		}
	}
	for _, toggle := range []*guardedSwitch{
		uh.hardwareASUSToggle,
		uh.hardwareFWToolToggle,
		uh.hardwareFWWallToggle,
		uh.hardwareFWNatToggle,
		uh.hardwareFWScalingToggle,
		uh.hardwareFWAudioToggle,
		uh.hardwareLogoToggle,
	} {
		if toggle != nil {
			toggle.widget.SetSensitive(false)
		}
	}
}

// SetHardwareWizardMode switches the Hardware page between normal direct-apply
// controls and Setup Assistant staging mode (where Next executes staged tasks).
func (uh *UserHome) SetHardwareWizardMode(active bool) {
	if uh == nil || !uh.hardwareInfo.Supported() {
		return
	}
	uh.hardwareWizardMode = active
	if active && uh.hardwareLoaded {
		uh.resetHardwareWizardSelections()
	}
	uh.syncHardwareWidgets()
}

// HardwareHasPendingWizardTasks reports whether any staged hardware setup item
// still needs to be applied when the user clicks Next.
func (uh *UserHome) HardwareHasPendingWizardTasks() bool {
	if uh == nil || !uh.hardwareInfo.Supported() {
		return false
	}
	if !uh.hardwareLoaded {
		return true
	}
	return hardware.HasPendingWizardTasks(uh.hardwareInfo, uh.hardwareASUSState, uh.hardwareFWState, uh.hardwareWizardSel)
}

// CommitHardwareWizardTasks runs the staged hardware enablement tasks off the
// main thread, coordinated with updateShell admission, and invokes done on the
// GTK main thread once complete.
func (uh *UserHome) CommitHardwareWizardTasks(done func(bool)) {
	if uh == nil || !uh.hardwareInfo.Supported() {
		if done != nil {
			done(true)
		}
		return
	}
	if !uh.hardwareLoaded {
		uh.toastAdder.ShowToast("Still checking your hardware. Try Next again in a moment.")
		if done != nil {
			done(false)
		}
		return
	}
	if !uh.hardwareGate.TryStart() {
		uh.toastAdder.ShowToast("Hardware setup is busy. Try Next again when it finishes.")
		if done != nil {
			done(false)
		}
		return
	}
	if !uh.updateShell.beginMutation("Setting up hardware support") {
		uh.hardwareGate.Reset()
		uh.toastAdder.ShowToast(pageview.UpdateBusyToast)
		if done != nil {
			done(false)
		}
		return
	}
	uh.hardwareRefresh.Begin()

	info := uh.hardwareInfo
	asus := uh.hardwareASUSState
	fw := uh.hardwareFWState
	sel := uh.hardwareWizardSel
	setActivitySpinner(uh.hardwareBannerSpinner, true)
	uh.syncHardwareWidgets()

	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		err := hardware.ApplyWizardSelections(ctx, info, asus, fw, sel, func(stage string) {
			sgtk.RunOnMainThread(func() {
				if uh.hardwareBannerGroup != nil {
					uh.hardwareBannerGroup.SetDescription(stage)
				}
			})
		})

		var nextASUS hardware.ASUSState
		var nextFW hardware.FrameworkState
		if info.IsASUS() {
			nextASUS = hardware.ObserveASUS(ctx)
		} else if info.IsFramework() {
			nextFW = hardware.ObserveFramework(ctx, info)
		}

		sgtk.RunOnMainThread(func() {
			uh.updateShell.finishMutation()
			uh.hardwareGate.Reset()
			setActivitySpinner(uh.hardwareBannerSpinner, false)
			if !dryrun.Enabled() {
				uh.hardwareASUSState = hardware.MergeASUS(uh.hardwareASUSState, nextASUS)
				uh.hardwareFWState = hardware.MergeFramework(uh.hardwareFWState, nextFW)
				uh.homebrewInventoryChanged()
			}
			uh.syncHardwareWidgets()
			if err == nil {
				uh.toastAdder.ShowToast(pageview.HardwareWizardSuccessToast(info, dryrun.Enabled()))
				if done != nil {
					done(true)
				}
				return
			}
			log.Printf("views: hardware wizard setup failed: %v", err)
			if pkexec.MessageIsAuthDismissed(err.Error()) {
				uh.toastAdder.ShowToast("Authentication cancelled. Try again or turn off items you want to skip, then click Next.")
			} else {
				uh.toastAdder.ShowErrorToast("Couldn't complete hardware setup: " + err.Error())
			}
			if done != nil {
				done(false)
			}
		})
	}()
}

func (uh *UserHome) onASUSControlsToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.ASUSControls = enabled
		uh.syncHardwareWidgets()
		return
	}
	if enabled {
		uh.runASUSControlsMutation(true)
		return
	}

	uh.confirmDisableASUSControls()
}

func (uh *UserHome) confirmDisableASUSControls() {
	title, body := pageview.ASUSDisableConfirmation()
	dialog := adw.NewAlertDialog(title, body)
	dialog.AddResponse("cancel", "Cancel")
	dialog.AddResponse("disable", "Turn Off")
	dialog.SetResponseAppearance("disable", adw.ResponseDestructiveValue)
	dialog.SetDefaultResponse("cancel")
	dialog.SetCloseResponse("cancel")

	uh.hardwareDialogs.connect(dialog, func(response string) {
		if response == "disable" {
			uh.runASUSControlsMutation(false)
			return
		}
		uh.syncHardwareWidgets()
	})
	dialog.Present(&uh.hardwarePage.Widget)
}

func (uh *UserHome) runASUSControlsMutation(enabled bool) {
	if !uh.hardwareGate.TryStart() {
		sgtk.RunOnMainThread(uh.syncHardwareWidgets)
		return
	}
	mutationTitle := "Enabling ASUS laptop controls"
	if !enabled {
		mutationTitle = "Disabling ASUS laptop controls"
	}
	if !uh.updateShell.beginMutation(mutationTitle) {
		uh.hardwareGate.Reset()
		uh.toastAdder.ShowToast(pageview.UpdateBusyToast)
		sgtk.RunOnMainThread(uh.syncHardwareWidgets)
		return
	}
	uh.hardwareRefresh.Begin()
	setActivitySpinner(uh.hardwareASUSSpinner, true)
	uh.setHardwareControlsBusy()

	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		progress := func(stage string) {
			sgtk.RunOnMainThread(func() {
				if uh.hardwareASUSRow != nil {
					uh.hardwareASUSRow.SetSubtitle(stage)
				}
			})
		}

		var err error
		if enabled {
			err = hardware.EnableASUSControls(ctx, progress)
		} else {
			err = hardware.DisableASUSControls(ctx, progress)
		}
		next := hardware.ObserveASUS(ctx)

		sgtk.RunOnMainThread(func() {
			uh.updateShell.finishMutation()
			uh.hardwareGate.Reset()
			setActivitySpinner(uh.hardwareASUSSpinner, false)
			if !dryrun.Enabled() {
				uh.hardwareASUSState = hardware.MergeASUS(uh.hardwareASUSState, next)
				if err == nil {
					uh.homebrewInventoryChanged()
				}
			}
			uh.syncHardwareWidgets()
			uh.reportHardwareOutcome("ASUS Laptop Controls", enabled, err, "ASUS laptop controls enabled.", "ASUS laptop controls disabled.")
		})
	}()
}

func (uh *UserHome) onOEMLogoToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.OEMLogo = enabled
		uh.syncHardwareWidgets()
		return
	}
	vendorTitle := uh.hardwareInfo.VendorTitle()
	uh.runHardwareToggle(uh.hardwareLogoSpinner, func(ctx context.Context) error {
		return hardware.SetOEMMenuLogo(ctx, uh.hardwareInfo, enabled)
	}, vendorTitle+" Top-Bar Logo", enabled,
		vendorTitle+" top-bar logo enabled.",
		"Top-bar logo restored to default.")
}

func (uh *UserHome) onFrameworkToolToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.FrameworkTool = enabled
		uh.syncHardwareWidgets()
		return
	}
	uh.runHardwareBrewToggle(uh.hardwareFWToolSpinner, "Updating Framework System Tool", func(ctx context.Context) error {
		return hardware.SetFrameworkTool(ctx, enabled)
	}, "Framework System Tool", enabled,
		"Framework System Tool installed.",
		"Framework System Tool removed.")
}

func (uh *UserHome) onFrameworkWallpapersToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.FrameworkWallpapers = enabled
		uh.syncHardwareWidgets()
		return
	}
	uh.runHardwareBrewToggle(uh.hardwareFWWallSpinner, "Updating Framework Wallpapers", func(ctx context.Context) error {
		return hardware.SetFrameworkWallpapers(ctx, enabled)
	}, "Framework Wallpapers", enabled,
		"Framework Wallpapers installed.",
		"Framework Wallpapers removed.")
}

func (uh *UserHome) onFrameworkNaturalScrollToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.FrameworkNaturalScroll = enabled
		uh.syncHardwareWidgets()
		return
	}
	uh.runHardwareToggle(uh.hardwareFWNatSpinner, func(ctx context.Context) error {
		return hardware.SetFrameworkNaturalScroll(ctx, enabled)
	}, "Natural Scroll", enabled, "", "")
}

func (uh *UserHome) onFrameworkTextScalingToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.FrameworkTextScaling = enabled
		uh.syncHardwareWidgets()
		return
	}
	uh.runHardwareToggle(uh.hardwareFWScalingSpinner, func(ctx context.Context) error {
		return hardware.SetFrameworkTextScaling(ctx, enabled)
	}, "125% Display Text Scaling", enabled, "", "")
}

func (uh *UserHome) onFrameworkDesktopAudioToggled(enabled bool) {
	if uh.hardwareWizardMode {
		uh.hardwareWizardSel.FrameworkDesktopAudio = enabled
		uh.syncHardwareWidgets()
		return
	}
	uh.runHardwareToggle(uh.hardwareFWAudioSpinner, func(_ context.Context) error {
		return hardware.SetFrameworkDesktopAudio(enabled)
	}, "Framework Desktop Audio Profile", enabled,
		"Framework Desktop audio profile enabled.",
		"Framework Desktop audio profile removed.")
}

func (uh *UserHome) runHardwareBrewToggle(spinner *gtk.Spinner, mutationTitle string, fn func(context.Context) error, label string, enabled bool, onToast, offToast string) {
	if !uh.hardwareGate.TryStart() {
		sgtk.RunOnMainThread(uh.syncHardwareWidgets)
		return
	}
	if !uh.updateShell.beginMutation(mutationTitle) {
		uh.hardwareGate.Reset()
		uh.toastAdder.ShowToast(pageview.UpdateBusyToast)
		sgtk.RunOnMainThread(uh.syncHardwareWidgets)
		return
	}
	uh.hardwareRefresh.Begin()
	setActivitySpinner(spinner, true)
	uh.setHardwareControlsBusy()

	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		err := fn(ctx)
		var nextASUS hardware.ASUSState
		var nextFW hardware.FrameworkState
		if uh.hardwareInfo.IsASUS() {
			nextASUS = hardware.ObserveASUS(ctx)
		} else if uh.hardwareInfo.IsFramework() {
			nextFW = hardware.ObserveFramework(ctx, uh.hardwareInfo)
		}

		sgtk.RunOnMainThread(func() {
			uh.updateShell.finishMutation()
			uh.hardwareGate.Reset()
			setActivitySpinner(spinner, false)
			if !dryrun.Enabled() {
				uh.hardwareASUSState = hardware.MergeASUS(uh.hardwareASUSState, nextASUS)
				uh.hardwareFWState = hardware.MergeFramework(uh.hardwareFWState, nextFW)
				if err == nil {
					uh.homebrewInventoryChanged()
				}
			}
			uh.syncHardwareWidgets()
			uh.reportHardwareOutcome(label, enabled, err, onToast, offToast)
		})
	}()
}

func (uh *UserHome) runHardwareToggle(spinner *gtk.Spinner, fn func(context.Context) error, label string, enabled bool, onToast, offToast string) {
	if !uh.hardwareGate.TryStart() {
		sgtk.RunOnMainThread(uh.syncHardwareWidgets)
		return
	}
	uh.hardwareRefresh.Begin()
	setActivitySpinner(spinner, true)
	uh.setHardwareControlsBusy()

	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		err := fn(ctx)
		var nextASUS hardware.ASUSState
		var nextFW hardware.FrameworkState
		if uh.hardwareInfo.IsASUS() {
			nextASUS = hardware.ObserveASUS(ctx)
		} else if uh.hardwareInfo.IsFramework() {
			nextFW = hardware.ObserveFramework(ctx, uh.hardwareInfo)
		}

		sgtk.RunOnMainThread(func() {
			uh.hardwareGate.Reset()
			setActivitySpinner(spinner, false)
			if !dryrun.Enabled() {
				uh.hardwareASUSState = hardware.MergeASUS(uh.hardwareASUSState, nextASUS)
				uh.hardwareFWState = hardware.MergeFramework(uh.hardwareFWState, nextFW)
			}
			uh.syncHardwareWidgets()
			uh.reportHardwareOutcome(label, enabled, err, onToast, offToast)
		})
	}()
}

func (uh *UserHome) reportHardwareOutcome(label string, enabled bool, err error, onToast, offToast string) {
	if err != nil {
		log.Printf("views: %s failed: %v", label, err)
		if pkexec.MessageIsAuthDismissed(err.Error()) {
			uh.toastAdder.ShowToast(pkexec.CancelledMessage)
			return
		}
		uh.toastAdder.ShowErrorToast("Couldn't update " + label + ": " + err.Error())
		return
	}
	if dryrun.Enabled() {
		uh.toastAdder.ShowToast("[DRY-RUN] Preview: " + label + " would change — no changes made")
		return
	}
	toast := offToast
	if enabled {
		toast = onToast
	}
	if toast != "" {
		uh.toastAdder.ShowToast(toast)
	}
}

func resolveThemedIcon(preferred, fallback string) string {
	if preferred != "" {
		if display := gdk.DisplayGetDefault(); display != nil {
			if theme := gtk.IconThemeGetForDisplay(display); theme != nil && theme.HasIcon(preferred) {
				return preferred
			}
		}
	}
	return fallback
}
