package pageview

import (
	"errors"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/devmenu"
	"github.com/projectbluefin/chairlift/internal/hardware"
	"github.com/projectbluefin/chairlift/internal/livery"
)

func TestHardwareBannerAndWizardCopy(t *testing.T) {
	asus := hardware.Classify("ASUSTeK COMPUTER INC.", "ASUSTeK COMPUTER INC.", "10", "ROG Zephyrus G14", "318")
	banner := HardwareBanner(asus, false, true)
	if banner.IconName != "asus-rog-symbolic" {
		t.Fatalf("ASUS IconName = %q", banner.IconName)
	}
	if banner.StatusLabel != "Ready to Set Up" {
		t.Fatalf("ASUS wizard StatusLabel = %q", banner.StatusLabel)
	}
	if !strings.Contains(banner.Description, "Next") || !strings.Contains(banner.Description, "password") {
		t.Fatalf("ASUS wizard description should disclose Next and password upfront: %q", banner.Description)
	}

	fw := hardware.Classify("Framework", "Framework", "10", "Laptop (13th Gen Intel Core)", "03.05")
	fwBanner := HardwareBanner(fw, true, false)
	if fwBanner.IconName != "framework-logo-symbolic" || fwBanner.StatusLabel != "Enabled" || !fwBanner.Enabled {
		t.Fatalf("Framework enabled banner = %+v", fwBanner)
	}
}

func TestOEMLogoRowStates(t *testing.T) {
	asus := hardware.Classify("ASUSTeK COMPUTER INC.", "ASUSTeK COMPUTER INC.", "10", "ROG Zephyrus G14", "318")

	liveryRow := OEMLogoRow(asus, devmenu.MenuIconState{
		Available:          true,
		Current:            livery.PanelIconName("cncf"),
		OverriddenByLivery: true,
	}, false, false)
	if liveryRow.Active || !liveryRow.Sensitive || !strings.Contains(liveryRow.Subtitle, "Livery") {
		t.Fatalf("Livery override row = %+v", liveryRow)
	}

	activeDirect := OEMLogoRow(asus, devmenu.MenuIconState{
		Available: true,
		Current:   "asus-rog-symbolic",
	}, false, false)
	if !activeDirect.Active || !activeDirect.Sensitive {
		t.Fatalf("Active direct OEM logo row = %+v", activeDirect)
	}

	activeLivery := OEMLogoRow(asus, devmenu.MenuIconState{
		Available:          true,
		Current:            livery.PanelIconName("asus"),
		OverriddenByLivery: true,
	}, false, false)
	if !activeLivery.Active || !activeLivery.Sensitive {
		t.Fatalf("Active Livery OEM logo row = %+v", activeLivery)
	}

	missingRow := OEMLogoRow(asus, devmenu.MenuIconState{Available: false}, false, false)
	if missingRow.Sensitive {
		t.Fatalf("Unavailable extension row should be insensitive: %+v", missingRow)
	}
}

func TestASUSControlsRowStates(t *testing.T) {
	noBrew := ASUSControlsRow(hardware.ASUSState{HelperSupported: true, AskpassAvailable: true}, false, false)
	if noBrew.Sensitive || !strings.Contains(noBrew.Subtitle, "Homebrew") {
		t.Fatalf("noBrew row = %+v", noBrew)
	}

	ready := ASUSControlsRow(hardware.ASUSState{BrewAvailable: true, HelperSupported: true, AskpassAvailable: true}, true, true)
	if !ready.Active || !ready.Sensitive || !strings.Contains(ready.Subtitle, "Next") {
		t.Fatalf("wizard ready row = %+v", ready)
	}

	partial := ASUSControlsRow(hardware.ASUSState{
		CtlInstalled:    true,
		BrewAvailable:   true,
		HelperSupported: true,
	}, false, false)
	if partial.Active || !partial.Sensitive || !partial.ShowRemove || !strings.Contains(partial.Subtitle, "Remove") {
		t.Fatalf("partial row = %+v", partial)
	}

	invErrActive := ASUSControlsRow(hardware.ASUSState{
		ServiceActive:   true,
		BrewAvailable:   true,
		HelperSupported: true,
		InventoryErr:    errors.New("brew failed"),
	}, false, false)
	if invErrActive.ShowRemove || !strings.Contains(invErrActive.Subtitle, "Couldn't check installed packages") {
		t.Fatalf("inventory error with active service row = %+v", invErrActive)
	}
}
