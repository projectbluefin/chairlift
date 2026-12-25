package livery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/deskenv"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
)

// Descriptors for the image probe. Each is shaped like the image's own
// /usr/share/ublue-os/image-info.json, so the tests exercise the real
// classification (imageinfo.Info.IsGaming and Variant) rather than a flag.
var (
	ordinaryImage = imageinfo.Info{Name: "bluefin", Ref: "ostree-image-signed:docker://ghcr.io/ublue-os/bluefin"}
	gamingImage   = imageinfo.Info{Name: "dakota-gaming", Flavor: "gaming", Ref: "ostree-image-signed:docker://ghcr.io/projectbluefin/dakota-gaming"}
	bazziteKDE    = imageinfo.Info{Name: "bazzite", Tag: "stable", Ref: "ostree-image-signed:docker://ghcr.io/ublue-os/bazzite"}
	bazziteGNOME  = imageinfo.Info{Name: "bazzite-gnome", Tag: "stable", Ref: "ostree-image-signed:docker://ghcr.io/ublue-os/bazzite-gnome"}
)

// useImage pins the image probe for the rest of the test.
func useImage(t *testing.T, image imageinfo.Info) {
	t.Helper()
	original := detectImage
	detectImage = func() imageinfo.Info { return image }
	t.Cleanup(func() { detectImage = original })
}

func enablePanelGroup(t *testing.T, enabled bool) {
	t.Helper()
	original := panelGroupEnabled
	panelGroupEnabled = func() bool { return enabled }
	t.Cleanup(func() { panelGroupEnabled = original })
}

func gamingDefaultCalls(t *testing.T, image imageinfo.Info, values map[string]string, setup ...func(*fakeCommands)) []string {
	t.Helper()
	f := rotateState(t, values)
	for _, apply := range setup {
		apply(f)
	}
	enablePanelGroup(t, true)
	useImage(t, image)
	originalDesktop := detectDesktop
	detectDesktop = func() deskenv.Desktop { return deskenv.GNOME }
	t.Cleanup(func() { detectDesktop = originalDesktop })

	if err := EnsureGamingPanelDefault(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f.calls
}

func wroteKey(calls []string, key string) bool {
	for _, call := range calls {
		if strings.HasPrefix(call, "gsettings set "+SchemaID+" "+key+" ") {
			return true
		}
	}
	return false
}

func TestEnsureGamingPanelDefaultAppliesOnce(t *testing.T) {
	calls := gamingDefaultCalls(t, gamingImage, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''"})
	if !wroteKey(calls, KeyPanelEnabled) || !wroteKey(calls, KeyPanelID) {
		t.Fatalf("gaming default not persisted: %v", calls)
	}
}

// TestEnsureGamingPanelDefaultPutsBazziteOnBazzite asserts the mark written
// to a fresh Bazzite panel is Bazzite's own, not the Open Gaming Collective's
// that the other gaming images get (issue #1031).
func TestEnsureGamingPanelDefaultPutsBazziteOnBazzite(t *testing.T) {
	calls := gamingDefaultCalls(t, bazziteGNOME, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''"})
	want := "gsettings set " + SchemaID + " " + KeyPanelID + ` "bazzite"`
	if !slices.Contains(calls, want) {
		t.Fatalf("Bazzite default not persisted as %q: %v", want, calls)
	}
}

func TestEnsureGamingPanelDefaultLeavesChoicesAlone(t *testing.T) {
	cases := map[string]struct {
		image  imageinfo.Info
		values map[string]string
	}{
		"not gaming":     {ordinaryImage, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''"}},
		"user chose":     {gamingImage, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "'cncf'"}},
		"already on":     {gamingImage, map[string]string{KeyPanelEnabled: "true", KeyPanelID: "''"}},
		"user opted out": {gamingImage, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "'open-gaming-collective'"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls := gamingDefaultCalls(t, tc.image, tc.values)
			if wroteKey(calls, KeyPanelEnabled) || wroteKey(calls, KeyPanelID) {
				t.Fatalf("settings changed: %v", calls)
			}
		})
	}
}

func TestEnsureGamingPanelDefaultSkipsWithoutPanelExtension(t *testing.T) {
	f := rotateState(t, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''"})
	enablePanelGroup(t, true)
	useImage(t, gamingImage)
	originalDesktop := detectDesktop
	detectDesktop = func() deskenv.Desktop { return deskenv.GNOME }
	t.Cleanup(func() { detectDesktop = originalDesktop })
	probe := "gsettings get " + extensionSchema
	f.reply[probe] = "No such schema \u201c" + extensionSchema + "\u201d"
	f.fail[probe] = errors.New("exit status 1")

	if err := EnsureGamingPanelDefault(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.sawPrefix("gsettings set") {
		t.Fatalf("settings written without the panel extension: %v", f.calls)
	}
}

func TestEnsureGamingPanelDefaultSkipsWhenGroupDisabled(t *testing.T) {
	f := rotateState(t, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''"})
	enablePanelGroup(t, false)
	useImage(t, gamingImage)
	originalDesktop := detectDesktop
	detectDesktop = func() deskenv.Desktop { return deskenv.GNOME }
	t.Cleanup(func() { detectDesktop = originalDesktop })

	if err := EnsureGamingPanelDefault(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.sawPrefix("gsettings set") {
		t.Fatalf("settings written with livery_foundation_group disabled: %v", f.calls)
	}
}

// showPanelIcon makes the panel show icon from the user's own settings, over
// a distro default of ublue-logo-symbolic.
func showPanelIcon(icon string) func(*fakeCommands) {
	return func(f *fakeCommands) {
		path := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionIconKey
		f.reply["dconf read "+path] = "'" + icon + "'"
		f.reply["dconf read -d "+path] = "'ublue-logo-symbolic'"
		f.reply["gsettings get "+extensionSchema+" "+extensionIconKey] = "'" + icon + "'"
	}
}

// changesSettings reports whether any call wrote or reset a setting.
func changesSettings(calls []string) bool {
	return slices.ContainsFunc(calls, func(call string) bool {
		return strings.HasPrefix(call, "gsettings set ") || strings.HasPrefix(call, "gsettings reset ")
	})
}

// TestEnsureGamingPanelDefaultKeepsTheFrameworkIcon is the regression test for
// issue #1108: the image's login hook puts the Framework logo in the user's
// settings, where ChairLift's own keys do not show it.
func TestEnsureGamingPanelDefaultKeepsTheFrameworkIcon(t *testing.T) {
	cases := map[string]map[string]string{
		"never configured": {KeyPanelEnabled: "false", KeyPanelID: "''", KeyAutoPanelID: "''"},
		"capture left by an interrupted run": {
			KeyPanelEnabled: "false", KeyPanelID: "''", KeyAutoPanelID: "''",
			KeySavedPanelIcon: "'framework-logo-symbolic'",
		},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			calls := gamingDefaultCalls(t, gamingImage, values, showPanelIcon("framework-logo-symbolic"))
			if changesSettings(calls) {
				t.Fatalf("the Framework icon was not left alone: %v", calls)
			}
		})
	}
}

func TestEnsureGamingPanelDefaultRecordsTheMarkItApplied(t *testing.T) {
	calls := gamingDefaultCalls(t, gamingImage,
		map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''", KeyAutoPanelID: "''"},
		showPanelIcon("ublue-logo-symbolic"))
	for _, want := range []string{
		setCall(KeyAutoPanelID, GamingDefaultID),
		setCall(KeyPanelID, GamingDefaultID),
		"gsettings set " + extensionSchema + " " + extensionIconKey + " " + PanelIconName(GamingDefaultID),
	} {
		if !slices.Contains(calls, want) {
			t.Errorf("missing %q: %v", want, calls)
		}
	}
}

// TestEnsureGamingPanelDefaultWorksWithAnOlderSchema covers an installed
// schema without the record key: writing it would fail, so it is not tried.
func TestEnsureGamingPanelDefaultWorksWithAnOlderSchema(t *testing.T) {
	calls := gamingDefaultCalls(t, gamingImage, map[string]string{KeyPanelEnabled: "false", KeyPanelID: "''"})
	if wroteKey(calls, KeyAutoPanelID) {
		t.Errorf("wrote a key the schema does not declare: %v", calls)
	}
	if !wroteKey(calls, KeyPanelEnabled) || !wroteKey(calls, KeyPanelID) {
		t.Errorf("gaming default not persisted: %v", calls)
	}
}

func TestLeavingAGamingImageRestoresThePreviousIcon(t *testing.T) {
	iconKey := extensionSchema + " " + extensionIconKey
	cases := map[string]struct {
		saved   string
		restore string
	}{
		"distro default": {"", "gsettings reset " + iconKey},
		"saved icon":     {"starred-symbolic", "gsettings set " + iconKey + " starred-symbolic"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls := gamingDefaultCalls(t, ordinaryImage, map[string]string{
				KeyPanelEnabled:   "true",
				KeyPanelID:        "'" + GamingDefaultID + "'",
				KeyAutoPanelID:    "'" + GamingDefaultID + "'",
				KeySavedPanelIcon: "'" + tc.saved + "'",
			}, showPanelIcon(PanelIconName(GamingDefaultID)))
			for _, want := range []string{
				tc.restore,
				"gsettings set " + SchemaID + " " + KeyPanelEnabled + " false",
				setCall(KeyPanelID, ""),
				setCall(KeyAutoPanelID, ""),
			} {
				if !slices.Contains(calls, want) {
					t.Errorf("missing %q: %v", want, calls)
				}
			}
		})
	}
}

// TestLeavingAGamingImageKeepsAMarkWithoutARecord covers a mark the user
// picked, and one applied before the record existed: they look the same.
func TestLeavingAGamingImageKeepsAMarkWithoutARecord(t *testing.T) {
	calls := gamingDefaultCalls(t, ordinaryImage, map[string]string{
		KeyPanelEnabled: "true", KeyPanelID: "'" + GamingDefaultID + "'", KeyAutoPanelID: "''",
	}, showPanelIcon(PanelIconName(GamingDefaultID)))
	if changesSettings(calls) {
		t.Fatalf("a mark without a record was changed: %v", calls)
	}
}

func TestLeavingAGamingImageOnlyDropsTheRecordOfAChangedPanel(t *testing.T) {
	cases := map[string]struct {
		selected, rotate, shown string
	}{
		"another mark":         {"gnome", "false", PanelIconName("gnome")},
		"rotating":             {GamingDefaultID, "true", PanelIconName(GamingDefaultID)},
		"icon set by the host": {GamingDefaultID, "false", "framework-logo-symbolic"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls := gamingDefaultCalls(t, ordinaryImage, map[string]string{
				KeyPanelEnabled: "true",
				KeyPanelID:      "'" + tc.selected + "'",
				KeyPanelRotate:  tc.rotate,
				KeyAutoPanelID:  "'" + GamingDefaultID + "'",
			}, showPanelIcon(tc.shown))
			var writes []string
			for _, call := range calls {
				if changesSettings([]string{call}) {
					writes = append(writes, call)
				}
			}
			if want := []string{setCall(KeyAutoPanelID, "")}; !slices.Equal(writes, want) {
				t.Fatalf("writes = %v, want %v", writes, want)
			}
		})
	}
}

func TestLeavingAGamingImageWaitsForThePanelExtension(t *testing.T) {
	calls := gamingDefaultCalls(t, ordinaryImage, map[string]string{
		KeyPanelEnabled: "true", KeyPanelID: "'" + GamingDefaultID + "'", KeyAutoPanelID: "'" + GamingDefaultID + "'",
	}, func(f *fakeCommands) {
		probe := "gsettings get " + extensionSchema
		f.reply[probe] = "No such schema \u201c" + extensionSchema + "\u201d"
		f.fail[probe] = errors.New("exit status 1")
	})
	if changesSettings(calls) {
		t.Fatalf("settings written without the panel extension: %v", calls)
	}
}

func TestForgetPanelDefaultWritesOnlyWhenThereIsARecord(t *testing.T) {
	for record, want := range map[string]bool{"": false, GamingDefaultID: true} {
		t.Run("record="+record, func(t *testing.T) {
			f := rotateState(t, map[string]string{KeyPanelEnabled: "true", KeyAutoPanelID: "'" + record + "'"})
			if err := ForgetPanelDefault(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(f.calls, setCall(KeyAutoPanelID, "")); got != want {
				t.Fatalf("record dropped = %t, want %t: %v", got, want, f.calls)
			}
		})
	}
}
