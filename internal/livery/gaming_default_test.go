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

func gamingDefaultCalls(t *testing.T, image imageinfo.Info, values map[string]string) []string {
	t.Helper()
	f := rotateState(t, values)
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
