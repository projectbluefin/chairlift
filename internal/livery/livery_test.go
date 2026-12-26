package livery

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/projectbluefin/chairlift/internal/deskenv"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
)

// fakeCommands replaces the external-call seam with a recorder, so the
// install and revert paths are exercised without a live session.
type fakeCommands struct {
	calls []string
	// reply maps a command prefix to its stdout.
	reply map[string]string
	// fail maps a command prefix to an error.
	fail map[string]error
}

func newFakeCommands(t *testing.T) *fakeCommands {
	t.Helper()
	f := &fakeCommands{reply: map[string]string{}, fail: map[string]error{}}
	fakeBinDir := t.TempDir()
	dconfPath := filepath.Join(fakeBinDir, "dconf")
	if err := os.WriteFile(dconfPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(fakeBinDir, "gtk-update-icon-cache")
	if err := os.WriteFile(cachePath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBinDir+":"+os.Getenv("PATH"))
	original := runCommand
	runCommand = func(_ context.Context, name string, args ...string) (string, error) {
		line := strings.TrimSpace(name + " " + strings.Join(args, " "))
		f.calls = append(f.calls, line)
		// Longest prefix wins, deterministically. Map iteration order is
		// random and "dconf read" is a prefix of "dconf read -d", so a
		// shortest-match-first fake would answer the default-layer probe
		// with the current-value reply at random.
		if prefix := longestMatch(line, keysOf(f.fail)); prefix != "" {
			return f.reply[prefix], f.fail[prefix]
		}
		if prefix := longestMatch(line, keysOf(f.reply)); prefix != "" {
			return f.reply[prefix], nil
		}
		return "", nil
	}
	t.Cleanup(func() { runCommand = original })
	return f
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func longestMatch(line string, prefixes []string) string {
	best := ""
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) && len(p) > len(best) {
			best = p
		}
	}
	return best
}

func (f *fakeCommands) sawPrefix(prefix string) bool {
	for _, call := range f.calls {
		if strings.HasPrefix(call, prefix) {
			return true
		}
	}
	return false
}

// TestMain pins the desktop seam for the whole package.
//
// Apply, Clear, IconPath and Rotate all resolve their target from the running
// session, so without this every test in this package would read the
// developer's own XDG_CURRENT_DESKTOP: the suite passed on a GNOME or
// headless host and failed on a Plasma workstation with "surface Panel is not
// supported on KDE". The default is GNOME because that is the desktop the
// pre-existing expectations describe; a test that wants another desktop calls
// useDesktop.
func TestMain(m *testing.M) {
	detectDesktop = func() deskenv.Desktop { return deskenv.GNOME }
	os.Exit(m.Run())
}

// useDesktop pins the session's desktop for one test and restores the
// package default afterwards.
func useDesktop(t *testing.T, desktop deskenv.Desktop) {
	t.Helper()
	original := detectDesktop
	detectDesktop = func() deskenv.Desktop { return desktop }
	t.Cleanup(func() { detectDesktop = original })
}

// useEnvironmentDetection restores real, environment-driven detection for a
// test that is about detection itself, and clears the three session variables
// so the host's own session cannot answer for it.
func useEnvironmentDetection(t *testing.T) {
	t.Helper()
	original := detectDesktop
	detectDesktop = deskenv.Detect
	t.Cleanup(func() { detectDesktop = original })
	t.Setenv(deskenv.XDGCurrentDesktop, "")
	t.Setenv(deskenv.DesktopSession, "")
	t.Setenv(deskenv.KDEFullSession, "")
}

// useTempDataHome points the icon writes at a temporary directory.
func useTempDataHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	original := dataHome
	dataHome = func() (string, error) { return dir, nil }
	t.Cleanup(func() { dataHome = original })
	return dir
}

// TestEveryFoundationShipsASymbolicMark walks the whole catalog rather than
// spot-checking one entry: a foundation added without its color asset would
// otherwise fail only when a user selected it.
func TestEveryFoundationShipsASymbolicMark(t *testing.T) {
	foundations := Foundations()
	if len(foundations) == 0 {
		t.Fatal("Foundations() is empty: the gate would be vacuous")
	}
	for _, f := range foundations {
		t.Run(f.ID, func(t *testing.T) {
			if f.Name == "" {
				t.Errorf("foundation %q has no display name", f.ID)
			}
			data, err := Asset(f.ID)
			if err != nil {
				t.Fatalf("Asset(%q): %v", f.ID, err)
			}
			if !looksLikeSVG(data) {
				t.Errorf("Asset(%q) is not an SVG", f.ID)
			}
			symbolic := data
			if !strings.Contains(string(symbolic), "currentColor") {
				t.Errorf("symbolic %q must use fill=currentColor so GTK recolors it to the theme foreground", f.ID)
			}
		})
	}
}

// TestUnknownFoundationHasNoAsset asserts Asset rejects an id outside the
// catalog instead of reaching into the embedded filesystem with it.
func TestUnknownFoundationHasNoAsset(t *testing.T) {
	if _, err := Asset("not-a-foundation"); err == nil {
		t.Fatal("Asset accepted an id the catalog does not contain")
	}
}

// TestNextIDWalksTheCatalogAndWraps covers every entry, so a catalog whose
// last element failed to wrap could not pass.
func TestNextIDWalksTheCatalogAndWraps(t *testing.T) {
	foundations := Foundations()
	for i, f := range foundations {
		want := foundations[(i+1)%len(foundations)].ID
		if got := NextID(f.ID); got != want {
			t.Errorf("NextID(%q) = %q, want %q", f.ID, got, want)
		}
	}
}

// TestNextIDIsTotalForSelectionsOutsideTheCatalog asserts rotation can never
// leave the selection unset: a custom or stale id advances to the first
// entry rather than erroring or returning empty.
func TestNextIDIsTotalForSelectionsOutsideTheCatalog(t *testing.T) {
	first := Foundations()[0].ID
	for _, id := range []string{CustomID, "", "retired-foundation"} {
		if got := NextID(id); got != first {
			t.Errorf("NextID(%q) = %q, want %q", id, got, first)
		}
	}
}

// TestSchemaDeclaresEveryKey holds the Keys inventory and the shipped
// gschema to each other in both directions, so neither can gain a key the
// other lacks.
func TestSchemaDeclaresEveryKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "data", "io.projectbluefin.chairlift.livery.gschema.xml"))
	if err != nil {
		t.Fatalf("reading schema: %v", err)
	}
	schema := string(raw)

	if !strings.Contains(schema, `id="`+SchemaID+`"`) {
		t.Errorf("schema does not declare id %q", SchemaID)
	}
	for _, key := range Keys {
		if !strings.Contains(schema, `name="`+key+`"`) {
			t.Errorf("schema does not declare key %q", key)
		}
	}

	declared := strings.Count(schema, "<key name=")
	if declared != len(Keys) {
		t.Errorf("schema declares %d keys, Keys lists %d: a key exists on one side only", declared, len(Keys))
	}
}

// TestAppGridOverrideTargetsTheAdwaitaTheme is the regression test for the
// subtlest failure mode this feature has.
//
// XDG resolves the current theme and its parents before falling back to
// hicolor. view-app-grid-symbolic is a name Adwaita ships, so an override
// written under hicolor loses and the icon silently never changes, while
// every write succeeds. org.gnome.Nautilus is not an Adwaita name, which is
// why that surface does work from hicolor.
func TestAppGridOverrideTargetsTheAdwaitaTheme(t *testing.T) {
	dir := useTempDataHome(t)

	appGrid, err := IconPath(AppGrid, "")
	if err != nil {
		t.Fatalf("IconPath(AppGrid): %v", err)
	}
	want := filepath.Join(dir, "icons", "Adwaita", "symbolic", "actions", "view-app-grid-symbolic.svg")
	if appGrid != want {
		t.Errorf("app-grid override path = %q, want %q", appGrid, want)
	}

	dock, err := IconPath(Dock, "")
	if err != nil {
		t.Fatalf("IconPath(Dock): %v", err)
	}
	wantDock := filepath.Join(dir, "icons", "hicolor", "scalable", "apps", "org.gnome.Nautilus.svg")
	if dock != wantDock {
		t.Errorf("dock override path = %q, want %q", dock, wantDock)
	}
}

// TestKDEFilesMarkTargetsDolphinInHicolor asserts that on KDE Plasma, the Files
// mark shadows org.kde.dolphin in hicolor.
//
// Why hicolor rather than Breeze is recorded on DockIconNameKDE
// (Epic #211, issue #216).
func TestKDEFilesMarkTargetsDolphinInHicolor(t *testing.T) {
	dir := useTempDataHome(t)

	// Verify icon path resolution on KDE.
	dockKDE, err := IconPathFor(deskenv.KDE, Dock, "")
	if err != nil {
		t.Fatalf("IconPathFor(KDE, Dock): %v", err)
	}
	wantKDE := filepath.Join(dir, "icons", "hicolor", "scalable", "apps", "org.kde.dolphin.svg")
	if dockKDE != wantKDE {
		t.Errorf("KDE dock override path = %q, want %q", dockKDE, wantKDE)
	}

	// Verify constant and helper mappings.
	if got := DockIconNameFor(deskenv.KDE); got != DockIconNameKDE {
		t.Errorf("DockIconNameFor(KDE) = %q, want %q", got, DockIconNameKDE)
	}
	if got := DockIconNameFor(deskenv.GNOME); got != DockIconNameGNOME {
		t.Errorf("DockIconNameFor(GNOME) = %q, want %q", got, DockIconNameGNOME)
	}
	if DockIconNameKDE != "org.kde.dolphin" {
		t.Errorf("DockIconNameKDE = %q, want %q", DockIconNameKDE, "org.kde.dolphin")
	}
}

// TestKDESurfaceAppliesAndRemovesDolphinIcon asserts that Apply and Clear
// correctly create and delete ~/.local/share/icons/hicolor/scalable/apps/org.kde.dolphin.svg
// and trigger icon cache refresh on KDE Plasma sessions.
func TestKDESurfaceAppliesAndRemovesDolphinIcon(t *testing.T) {
	dir := useTempDataHome(t)
	fake := newFakeCommands(t)
	useDesktop(t, deskenv.KDE)

	if err := Apply(context.Background(), Dock, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatalf("Apply(Dock): %v", err)
	}

	expectedPath := filepath.Join(dir, "icons", "hicolor", "scalable", "apps", "org.kde.dolphin.svg")
	data, err := os.ReadFile(expectedPath)
	if err != nil {
		t.Fatalf("Apply did not write expected Dolphin icon %s: %v", expectedPath, err)
	}
	wantAsset, err := Asset(DefaultID)
	if err != nil {
		t.Fatalf("Asset: %v", err)
	}
	if !bytes.Equal(data, wantAsset) {
		t.Errorf("installed icon contents differ from asset")
	}

	hicolorDir := filepath.Join(dir, "icons", "hicolor")
	if !fake.sawPrefix("gtk-update-icon-cache -f -t -q " + hicolorDir) {
		t.Errorf("Apply did not refresh hicolor icon cache; calls: %v", fake.calls)
	}

	if err := Clear(context.Background(), Dock); err != nil {
		t.Fatalf("Clear(Dock): %v", err)
	}
	if _, err := os.Stat(expectedPath); !os.IsNotExist(err) {
		t.Errorf("Clear left Dolphin icon behind at %s", expectedPath)
	}
}

// TestKDEUnsupportedPanelSurface asserts that Apply fails closed for the
// GNOME-only panel surface on KDE Plasma. AppGrid and Dock have KDE targets.
func TestKDEUnsupportedPanelSurface(t *testing.T) {
	for name, surface := range map[string]Surface{"panel": Panel} {
		t.Run(name, func(t *testing.T) {
			if _, err := IconPathFor(deskenv.KDE, surface, ""); err == nil {
				t.Errorf("IconPathFor(KDE, %s) succeeded, want error", name)
			}
			useDesktop(t, deskenv.KDE)

			if err := Apply(context.Background(), surface, Source{Kind: FromCatalog, Value: DefaultID}); err == nil {
				t.Errorf("Apply(KDE, %s) succeeded, want error", name)
			}
		})
	}
}

// TestClearRemovesGNOMEMarkFromKDESession asserts that a mark applied under
// GNOME can be cleared from a later Plasma session.
//
// The desktop is read at call time and a user's sessions are not fixed. If
// Clear fail-closed on the running session's table, the UI toggle-off would
// error while the override file stayed on disk: state disabled, icon still
// overridden, and no way back short of deleting the file by hand.
func TestClearRemovesGNOMEMarkFromKDESession(t *testing.T) {
	for name, surface := range map[string]Surface{"app-grid": AppGrid, "panel": Panel, "dock": Dock} {
		t.Run(name, func(t *testing.T) {
			useTempDataHome(t)
			newFakeCommands(t)

			useDesktop(t, deskenv.GNOME)
			if err := Apply(context.Background(), surface, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
				t.Fatalf("Apply(GNOME, %s): %v", name, err)
			}
			applied, err := IconPathFor(deskenv.GNOME, surface, DefaultID)
			if err != nil {
				t.Fatalf("IconPathFor(GNOME, %s): %v", name, err)
			}
			if _, err := os.Stat(applied); err != nil {
				t.Fatalf("Apply(GNOME, %s) did not write %s: %v", name, applied, err)
			}

			useDesktop(t, deskenv.KDE)
			if err := Clear(context.Background(), surface); err != nil {
				t.Fatalf("Clear(KDE, %s): %v", name, err)
			}
			if _, err := os.Stat(applied); !os.IsNotExist(err) {
				t.Errorf("Clear(KDE, %s) left the GNOME mark behind at %s", name, applied)
			}
		})
	}
}

// TestKDESessionDetectionViaEnvironment asserts that environment variables
// (e.g. XDG_CURRENT_DESKTOP=KDE or DESKTOP_SESSION=plasma) automatically
// configure IconPath to target Dolphin without manual injection.
func TestKDESessionDetectionViaEnvironment(t *testing.T) {
	dir := useTempDataHome(t)
	useEnvironmentDetection(t)

	t.Setenv(deskenv.XDGCurrentDesktop, "KDE")

	path, err := IconPath(Dock, "")
	if err != nil {
		t.Fatalf("IconPath(Dock): %v", err)
	}
	want := filepath.Join(dir, "icons", "hicolor", "scalable", "apps", "org.kde.dolphin.svg")
	if path != want {
		t.Errorf("IconPath(Dock) with XDG_CURRENT_DESKTOP=KDE = %q, want %q", path, want)
	}

	t.Setenv(deskenv.XDGCurrentDesktop, "")
	t.Setenv(deskenv.DesktopSession, "plasma")
	pathPlasma, err := IconPath(Dock, "")
	if err != nil {
		t.Fatalf("IconPath(Dock) with plasma session: %v", err)
	}
	if pathPlasma != want {
		t.Errorf("IconPath(Dock) with DESKTOP_SESSION=plasma = %q, want %q", pathPlasma, want)
	}
}

// TestClearRemovesTheOtherDesktopsOverride is the regression test for a mark
// that outlived the session it was applied in: a Files mark installed under
// GNOME writes org.gnome.Nautilus.svg, and a Clear run in a later Plasma
// session must not leave it behind while the stored state reads disabled.
func TestClearRemovesTheOtherDesktopsOverride(t *testing.T) {
	dir := useTempDataHome(t)
	newFakeCommands(t)
	useDesktop(t, deskenv.GNOME)

	if err := Apply(context.Background(), Dock, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatalf("Apply(GNOME, Dock): %v", err)
	}
	gnomePath := filepath.Join(dir, "icons", "hicolor", "scalable", "apps", DockIconNameGNOME+".svg")
	if _, err := os.Stat(gnomePath); err != nil {
		t.Fatalf("Apply did not install %s: %v", gnomePath, err)
	}

	useDesktop(t, deskenv.KDE)
	if err := Clear(context.Background(), Dock); err != nil {
		t.Fatalf("Clear(KDE, Dock): %v", err)
	}
	if _, err := os.Stat(gnomePath); !os.IsNotExist(err) {
		t.Errorf("Clear under KDE left the GNOME override at %s", gnomePath)
	}
}

// TestEverySurfaceInstallsAndRemovesItsFile covers all three surfaces, so a
// surface added without a spec entry cannot pass.
func TestEverySurfaceInstallsAndRemovesItsFile(t *testing.T) {
	for name, surface := range map[string]Surface{"app-grid": AppGrid, "panel": Panel, "dock": Dock} {
		t.Run(name, func(t *testing.T) {
			useTempDataHome(t)
			newFakeCommands(t)

			if err := Apply(context.Background(), surface, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			path, err := IconPath(surface, DefaultID)
			if err != nil {
				t.Fatalf("IconPath: %v", err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("Apply did not install %s: %v", path, err)
			}

			if err := Clear(context.Background(), surface); err != nil {
				t.Fatalf("Clear: %v", err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("Clear left %s behind", path)
			}
		})
	}
}

// TestApplyPanelSetsBothExtensionKeys asserts the display-mode key is written
// alongside the icon key. Writing only the icon is a silent no-op on a host
// whose menu is left showing text.
func TestApplyPanelSetsBothExtensionKeys(t *testing.T) {
	useTempDataHome(t)
	fake := newFakeCommands(t)

	if err := Apply(context.Background(), Panel, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !fake.sawPrefix("gsettings set " + extensionSchema + " " + extensionIconKey + " " + PanelIconName(DefaultID)) {
		t.Error("Apply did not set the extension icon key")
	}
	if !fake.sawPrefix("gsettings set " + extensionSchema + " " + extensionModeKey) {
		t.Error("Apply did not set the extension display-mode key, so the icon would not be drawn")
	}
}

// TestApplyOnlyTouchesExtensionSettingsForThePanel asserts the other two
// surfaces shadow a name their consumer already asks for and write no dconf
// value at all.
func TestApplyOnlyTouchesExtensionSettingsForThePanel(t *testing.T) {
	for name, surface := range map[string]Surface{"app-grid": AppGrid, "dock": Dock} {
		t.Run(name, func(t *testing.T) {
			useTempDataHome(t)
			fake := newFakeCommands(t)

			if err := Apply(context.Background(), surface, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if fake.sawPrefix("gsettings set " + extensionSchema) {
				t.Errorf("%s surface wrote an extension setting it does not own", name)
			}
		})
	}
}

// TestClearPanelSettingsResetsWhenTheUserHadNoValue is the regression test
// for the revert bug the dconf layering exposed.
//
// On Bluefin the panel icon comes from a distro default in
// /etc/dconf/db/distro.d, so the user layer is empty even though `gsettings
// get` answers a name. Writing that name back as a user value would pin it
// forever and override any later change to the distro default; the key must
// be reset so the lower layer answers again.
func TestClearPanelSettingsResetsWhenTheUserHadNoValue(t *testing.T) {
	fake := newFakeCommands(t)

	if err := ClearPanelSettings(context.Background(), "", ""); err != nil {
		t.Fatalf("ClearPanelSettings: %v", err)
	}
	if !fake.sawPrefix("gsettings reset " + extensionSchema + " " + extensionIconKey) {
		t.Error("an empty saved value must reset the key, not write one")
	}
	if fake.sawPrefix("gsettings set " + extensionSchema + " " + extensionIconKey) {
		t.Error("ClearPanelSettings wrote a user value where it should have reset")
	}
}

// TestClearPanelSettingsRestoresAUserValue covers the other half: a user who
// did have their own icon gets exactly it back.
func TestClearPanelSettingsRestoresAUserValue(t *testing.T) {
	fake := newFakeCommands(t)

	if err := ClearPanelSettings(context.Background(), "my-own-symbolic", "1"); err != nil {
		t.Fatalf("ClearPanelSettings: %v", err)
	}
	if !fake.sawPrefix("gsettings set " + extensionSchema + " " + extensionIconKey + " my-own-symbolic") {
		t.Errorf("did not restore the captured icon; calls: %v", fake.calls)
	}
	if fake.sawPrefix("gsettings reset") {
		t.Error("reset a key the user had their own value for")
	}
}

// TestClearPanelSettingsForgetsTheCapture pins the other half of revert: the
// recorded capture has to go once it has been put back.
//
// The capture is only taken when both saved keys are empty, so a restore that
// left them populated would make every later enable reuse the first one —
// enable, disable, set an icon by hand, enable, disable would then restore
// the pre-first-enable value and throw away the newer manual choice.
func TestClearPanelSettingsForgetsTheCapture(t *testing.T) {
	fake := newFakeCommands(t)

	if err := ClearPanelSettings(context.Background(), "my-own-symbolic", "1"); err != nil {
		t.Fatalf("ClearPanelSettings: %v", err)
	}
	for _, key := range []string{KeySavedPanelIcon, KeySavedPanelMode} {
		if !fake.sawPrefix("gsettings set " + SchemaID + " " + key + ` ""`) {
			t.Errorf("did not clear %s after restoring it; calls: %v", key, fake.calls)
		}
	}
}

// TestRevertPanelKeepsTheMarkWhenTheRestoreFails holds the order of turning
// the panel off. Removing the files first and then failing to restore the
// extension's settings left it naming a deleted chairlift-livery-* icon, and
// the top-bar menu rendered blank while the section read off.
func TestRevertPanelKeepsTheMarkWhenTheRestoreFails(t *testing.T) {
	useTempDataHome(t)
	fake := newFakeCommands(t)
	showPanelIcon(PanelIconName(DefaultID))(fake)

	if err := Apply(context.Background(), Panel, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	path, err := IconPath(Panel, DefaultID)
	if err != nil {
		t.Fatalf("IconPath: %v", err)
	}
	fake.fail["gsettings reset "+extensionSchema] = errors.New("gsettings timed out")

	restored, err := RevertPanel(context.Background(), "", "")
	if err == nil {
		t.Fatal("RevertPanel reported success although the restore failed")
	}
	if restored {
		t.Error("RevertPanel reported the settings restored although gsettings failed")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("RevertPanel removed %s although the extension still names it: %v", path, err)
	}
}

// TestRevertPanelRestoresSettingsBeforeRemovingTheMark is the success half:
// the extension is pointed back at the user's icon before the sweep, and the
// mark is gone afterwards.
func TestRevertPanelRestoresSettingsBeforeRemovingTheMark(t *testing.T) {
	useTempDataHome(t)
	fake := newFakeCommands(t)
	showPanelIcon(PanelIconName(DefaultID))(fake)

	if err := Apply(context.Background(), Panel, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	path, err := IconPath(Panel, DefaultID)
	if err != nil {
		t.Fatalf("IconPath: %v", err)
	}
	fake.calls = nil

	restored, err := RevertPanel(context.Background(), "", "")
	if err != nil || !restored {
		t.Fatalf("RevertPanel = %v, %v; want restored with no error", restored, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("RevertPanel left %s behind", path)
	}
	reset, refresh := -1, -1
	for i, call := range fake.calls {
		if reset < 0 && strings.HasPrefix(call, "gsettings reset "+extensionSchema+" "+extensionIconKey) {
			reset = i
		}
		if refresh < 0 && strings.HasPrefix(call, "gtk-update-icon-cache") {
			refresh = i
		}
	}
	if reset < 0 || refresh < 0 || reset > refresh {
		t.Errorf("settings must be restored before the mark is swept; calls: %v", fake.calls)
	}
}

func TestRevertPanelPreservesNewerChoice(t *testing.T) {
	useTempDataHome(t)
	fake := newFakeCommands(t)
	ctx := context.Background()
	if err := Apply(ctx, Panel, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatal(err)
	}
	path, err := IconPath(Panel, DefaultID)
	if err != nil {
		t.Fatal(err)
	}
	showPanelIcon("favorite-symbolic")(fake)
	fake.calls = nil
	restored, err := RevertPanel(ctx, "starred-symbolic", "1")
	if err != nil || !restored {
		t.Fatalf("RevertPanel = %v, %v; want record cleared", restored, err)
	}
	for _, verb := range []string{"set", "reset"} {
		if fake.sawPrefix("gsettings " + verb + " " + extensionSchema) {
			t.Errorf("changed the user's settings: %v", fake.calls)
		}
	}
	for _, key := range []string{KeySavedPanelIcon, KeySavedPanelMode} {
		if !fake.sawPrefix(setCall(key, "")) {
			t.Errorf("did not clear %s: %v", key, fake.calls)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected mark removed, got %v", err)
	}
}

func TestRevertPanelKeepsRecordAndMarkOnReadFailure(t *testing.T) {
	useTempDataHome(t)
	fake := newFakeCommands(t)
	ctx := context.Background()
	if err := Apply(ctx, Panel, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
		t.Fatal(err)
	}
	path, err := IconPath(Panel, DefaultID)
	if err != nil {
		t.Fatal(err)
	}
	fake.calls = nil
	fake.fail["gsettings get "+extensionSchema] = errors.New("refused")
	restored, err := RevertPanel(ctx, "starred-symbolic", "1")
	if err == nil || restored || changesSettings(fake.calls) {
		t.Fatalf("RevertPanel = %v, %v; calls: %v", restored, err, fake.calls)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("mark missing after read failure: %v", err)
	}
}

// TestMissingCustomFileNamesTheFile asserts an unreadable custom SVG is
// reported rather than silently substituted, and that the message contains
// the path so the user can fix it.
func TestMissingCustomFileNamesTheFile(t *testing.T) {
	useTempDataHome(t)
	newFakeCommands(t)

	missing := filepath.Join(t.TempDir(), "gone.svg")
	err := Apply(context.Background(), Dock, Source{Kind: FromFile, Value: missing})
	if err == nil {
		t.Fatal("Apply accepted a custom file that does not exist")
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error %q does not name the missing file", err)
	}
}

// TestNonSVGCustomFileIsRejected asserts a PNG chosen by mistake produces a
// message instead of an icon that renders blank.
func TestNonSVGCustomFileIsRejected(t *testing.T) {
	useTempDataHome(t)
	newFakeCommands(t)

	path := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n not an svg"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Apply(context.Background(), Dock, Source{Kind: FromFile, Value: path})
	if err == nil || !strings.Contains(err.Error(), "not an SVG") {
		t.Fatalf("err = %v, want a not-an-SVG error", err)
	}
}

// TestSimpleIconFetchRecolorsForSymbolicUse asserts a brand-colored mark is
// converted to currentColor, which is what a symbolic surface needs.
func TestSimpleIconFetchRecolorsForSymbolicUse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(`<svg fill="#6364FF" viewBox="0 0 24 24"><path d="M1 1h2v2H1z"/></svg>`))
	}))
	defer server.Close()
	useLoopbackFetch(t, server.URL)

	data, err := FetchSimpleIcon(context.Background(), "mastodon")
	if err != nil {
		t.Fatalf("FetchSimpleIcon: %v", err)
	}
	if strings.Contains(string(data), "#6364FF") {
		t.Error("brand fill survived; a symbolic surface needs currentColor")
	}
	if !strings.Contains(string(data), "currentColor") {
		t.Errorf("mark was not recolored: %s", data)
	}
}

func TestSimpleIconFetchRejectsOversizedPayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		// Prefix with valid <svg so looksLikeSVG would pass if read, followed by bytes exceeding 256KB
		_, _ = w.Write([]byte(`<svg>`))
		extra := bytes.Repeat([]byte("a"), 256*1024)
		_, _ = w.Write(extra)
	}))
	defer server.Close()
	useLoopbackFetch(t, server.URL)

	_, err := FetchSimpleIcon(context.Background(), "oversized")
	if err == nil {
		t.Fatal("FetchSimpleIcon accepted an SVG exceeding the 256KB limit")
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected error mentioning size limit exceeded, got: %v", err)
	}
}

// TestSimpleIconFetchReportsAnUnknownName asserts a typo produces the
// dedicated not-found error rather than a generic HTTP failure.
func TestSimpleIconFetchReportsAnUnknownName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	useLoopbackFetch(t, server.URL)

	_, err := FetchSimpleIcon(context.Background(), "nosuchbrand")
	if !errors.Is(err, ErrIconNotFound) {
		t.Fatalf("err = %v, want ErrIconNotFound", err)
	}
}

// TestSimpleIconFetchRejectsANonSVGBody asserts a captive portal or error
// page is reported rather than installed as an icon.
func TestSimpleIconFetchRejectsANonSVGBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><body>Sign in to continue</body></html>"))
	}))
	defer server.Close()
	useLoopbackFetch(t, server.URL)

	_, err := FetchSimpleIcon(context.Background(), "mastodon")
	if err == nil || !strings.Contains(err.Error(), "did not return an SVG") {
		t.Fatalf("err = %v, want a not-an-SVG error", err)
	}
}

// TestSlugValidationHappensBeforeAnyRequest asserts user text never reaches
// the URL path, and that a bad entry fails immediately.
func TestSlugValidationHappensBeforeAnyRequest(t *testing.T) {
	var requested bool
	original := Fetch
	Fetch = func(context.Context, string) ([]byte, error) {
		requested = true
		return nil, nil
	}
	t.Cleanup(func() { Fetch = original })

	for _, entry := range []string{"../../etc/passwd", "hello/world", "", "a b?c"} {
		if _, err := FetchSimpleIcon(context.Background(), entry); err == nil {
			t.Errorf("FetchSimpleIcon(%q) was accepted", entry)
		}
	}
	if requested {
		t.Error("an invalid name reached the network")
	}
}

// TestSlugNormalizationMatchesTheServiceConvention covers the entries a user
// is likely to type for a brand whose slug differs from its display name.
func TestSlugNormalizationMatchesTheServiceConvention(t *testing.T) {
	cases := map[string]string{
		"Home Assistant": "homeassistant",
		"  GitHub  ":     "github",
		"Red_Hat":        "red-hat",
	}
	for entry, want := range cases {
		if got := NormalizeSlug(entry); got != want {
			t.Errorf("NormalizeSlug(%q) = %q, want %q", entry, got, want)
		}
	}
}

// useLoopbackFetch points the network seam at a local test server, so no
// gated test makes an outbound request.
func useLoopbackFetch(t *testing.T, base string) {
	t.Helper()
	original := Fetch
	Fetch = func(ctx context.Context, url string) ([]byte, error) {
		return httpFetch(ctx, base+"/"+strings.TrimPrefix(url, simpleIconsCDN))
	}
	t.Cleanup(func() { Fetch = original })
}

// TestDryRunMutatesNothing is the regression test for the contract every
// provider in this repository shares: --dry-run must not touch the machine.
//
// It matters most here because `make screenshots` launches the real
// application with --dry-run, so an ungated write would reach into the
// operator's own icon theme and panel settings while capturing the
// walkthrough.
func TestDryRunMutatesNothing(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })

	useTempDataHome(t)
	fake := newFakeCommands(t)

	for name, surface := range map[string]Surface{"app-grid": AppGrid, "panel": Panel, "dock": Dock} {
		t.Run(name, func(t *testing.T) {
			if err := Apply(context.Background(), surface, Source{Kind: FromCatalog, Value: DefaultID}); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			path, err := IconPath(surface, DefaultID)
			if err != nil {
				t.Fatalf("IconPath: %v", err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("dry-run installed %s", path)
			}
		})
	}

	if err := SetString(context.Background(), KeyPanelID, "rust"); err != nil {
		t.Fatalf("SetString: %v", err)
	}
	if err := ClearPanelSettings(context.Background(), "", ""); err != nil {
		t.Fatalf("ClearPanelSettings: %v", err)
	}

	for _, call := range fake.calls {
		if strings.HasPrefix(call, "gsettings set") ||
			strings.HasPrefix(call, "gsettings reset") ||
			strings.HasPrefix(call, "gtk-update-icon-cache") ||
			strings.HasPrefix(call, "systemctl") {
			t.Errorf("dry-run ran a mutating command: %q", call)
		}
	}
}

// TestDryRunStillReportsAnUnreadableCustomFile asserts the checks a user
// needs still run: a preview that silently accepted a missing file would
// hide the one error worth seeing.
func TestDryRunStillReportsAnUnreadableCustomFile(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })

	useTempDataHome(t)
	newFakeCommands(t)

	missing := filepath.Join(t.TempDir(), "gone.svg")
	if err := Apply(context.Background(), Dock, Source{Kind: FromFile, Value: missing}); err == nil {
		t.Fatal("dry-run accepted a custom file that does not exist")
	}
}

// TestPanelIconNameVariesWithSelection is the regression test for the defect
// that would have made the panel appear frozen.
//
// GSettings emits no `changed::` when a key is written with the value it
// already holds, and the extension refreshes its indicator only on that
// signal. A single fixed icon name with swapped file contents therefore
// leaves the previous mark on screen until the shell restarts. Every
// selection must produce a distinct setting value.
func TestPanelIconNameVariesWithSelection(t *testing.T) {
	seen := map[string]string{}
	for _, f := range Foundations() {
		name := PanelIconName(f.ID)
		if !strings.HasPrefix(name, PanelIconPrefix) {
			t.Errorf("panel icon name %q lacks the ChairLift prefix that identifies our own icons", name)
		}
		if other, clash := seen[name]; clash {
			t.Errorf("foundations %q and %q share the panel icon name %q, so switching between them would emit no change signal", other, f.ID, name)
		}
		seen[name] = f.ID
	}
}

// TestSwitchingPanelSelectionsLeavesOneIcon asserts previous marks are swept,
// so trying several does not accumulate an SVG per mark ever chosen.
func TestSwitchingPanelSelectionsLeavesOneIcon(t *testing.T) {
	useTempDataHome(t)
	newFakeCommands(t)

	for _, id := range []string{"cncf", "rust", "gnome"} {
		if err := Apply(context.Background(), Panel, Source{Kind: FromCatalog, Value: id}); err != nil {
			t.Fatalf("Apply(%q): %v", id, err)
		}
	}

	dir, err := panelIconDir()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ours []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), PanelIconPrefix) {
			ours = append(ours, e.Name())
		}
	}
	if len(ours) != 1 {
		t.Fatalf("after three selections the theme holds %v, want exactly the last one", ours)
	}
	if ours[0] != PanelIconName("gnome")+".svg" {
		t.Errorf("installed icon = %q, want the most recent selection", ours[0])
	}
}

// TestFailedPanelSwitchKeepsTheCurrentMark asserts the previous selection's
// file survives a failed switch. The extension still names that file when
// the new selection's gsettings write fails, so sweeping before the write
// left the top-bar menu drawing nothing.
func TestFailedPanelSwitchKeepsTheCurrentMark(t *testing.T) {
	useTempDataHome(t)
	fake := newFakeCommands(t)

	if err := Apply(context.Background(), Panel, Source{Kind: FromCatalog, Value: "rust"}); err != nil {
		t.Fatalf("Apply(rust): %v", err)
	}
	previous, err := IconPath(Panel, "rust")
	if err != nil {
		t.Fatal(err)
	}

	fake.fail["gsettings set "+extensionSchema+" "+extensionIconKey] = errors.New("gsettings refused")
	if err := Apply(context.Background(), Panel, Source{Kind: FromCatalog, Value: "gnome"}); err == nil {
		t.Fatal("Apply(gnome) succeeded although the extension icon write failed")
	}
	if _, err := os.Stat(previous); err != nil {
		t.Fatalf("a failed switch removed the mark the extension still names (%s): %v", previous, err)
	}
}

// TestCaptureNeverRecordsOurOwnIconName asserts a second enable cannot record
// ChairLift's own mark as "the user's previous icon", which revert would then
// restore as a file that no longer exists.
func TestCaptureNeverRecordsOurOwnIconNameOrMode(t *testing.T) {
	fake := newFakeCommands(t)
	iconPath := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionIconKey
	modePath := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionModeKey

	// Icon has ChairLift's own prefix; mode is set to "2".
	fake.reply["dconf read -d "+iconPath] = "'ublue-logo-symbolic'"
	fake.reply["dconf read "+iconPath] = "'" + PanelIconName("rust") + "'"
	fake.reply["dconf read -d "+modePath] = "'1'"
	fake.reply["dconf read "+modePath] = "'2'"

	icon, mode, ok := CapturePanelOverrides(context.Background())
	if !ok {
		t.Fatal("CapturePanelOverrides failed to read user layer")
	}
	if icon != "" {
		t.Errorf("captured icon %q, want empty: it is one of our own names", icon)
	}
	if mode != "" {
		t.Errorf("captured mode %q, want empty when icon is ChairLift's", mode)
	}
}

func TestCapturePreservesUserModeWhenIconIsNotOurs(t *testing.T) {
	fake := newFakeCommands(t)
	iconPath := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionIconKey
	modePath := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionModeKey

	// Icon has no user override (current == default); user explicitly overrode mode to "2".
	fake.reply["dconf read -d "+iconPath] = "'ublue-logo-symbolic'"
	fake.reply["dconf read "+iconPath] = "'ublue-logo-symbolic'"
	fake.reply["dconf read -d "+modePath] = "'1'"
	fake.reply["dconf read "+modePath] = "'2'"

	icon, mode, ok := CapturePanelOverrides(context.Background())
	if !ok {
		t.Fatal("CapturePanelOverrides failed to read user layer")
	}
	if icon != "" {
		t.Errorf("captured icon %q, want empty", icon)
	}
	if mode != "2" {
		t.Errorf("captured mode %q, want '2' preserved when icon has no ChairLift prefix", mode)
	}
}

// TestCaptureReportsAnUnreadableUserLayer asserts a dconf failure is not
// mistaken for "the user had no value", which would make revert reset a key
// the user had set.
func TestCaptureReportsAnUnreadableUserLayer(t *testing.T) {
	fake := newFakeCommands(t)
	fake.fail["dconf read"] = errors.New("dconf exploded")

	if _, _, ok := CapturePanelOverrides(context.Background()); ok {
		t.Error("a failed dconf read was reported as a known-empty user layer")
	}
}

// TestRecordPanelOverridesFollowsTheShownIcon asserts a stored record survives
// only while a ChairLift mark is showing. The laptop logo leaves its record
// behind when the user picks another icon before turning the logo off, and
// reusing it here restored the older icon over the newer one. Issue #1120.
func TestRecordPanelOverridesFollowsTheShownIcon(t *testing.T) {
	iconPath := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionIconKey
	modePath := "/" + strings.ReplaceAll(extensionSchema, ".", "/") + "/" + extensionModeKey
	const distro = "ublue-logo-symbolic"
	for name, tc := range map[string]struct {
		savedIcon, savedMode string
		shown, mode          string
		wantIcon, wantMode   string
		wantCapture          bool
	}{
		"no record":                      {"", "", "favorite-symbolic", "1", "favorite-symbolic", "1", true},
		"newer icon replaces the record": {"starred-symbolic", "1", "favorite-symbolic", "3", "favorite-symbolic", "3", true},
		"reset icon empties the record":  {"starred-symbolic", "1", distro, "0", "", "", true},
		"mode-only record is replaced":   {"", "1", "favorite-symbolic", "0", "favorite-symbolic", "", true},
		"our mark keeps the record":      {"starred-symbolic", "1", PanelIconName("framework"), "2", "starred-symbolic", "1", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := rotateState(t, map[string]string{
				KeySavedPanelIcon: "'" + tc.savedIcon + "'",
				KeySavedPanelMode: "'" + tc.savedMode + "'",
			})
			f.reply["gsettings get "+extensionSchema+" "+extensionIconKey] = "'" + tc.shown + "'"
			f.reply["dconf read "+iconPath] = "'" + tc.shown + "'"
			f.reply["dconf read -d "+iconPath] = "'" + distro + "'"
			f.reply["dconf read "+modePath] = "'" + tc.mode + "'"
			f.reply["dconf read -d "+modePath] = "'0'"

			icon, mode, err := RecordPanelOverrides(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if icon != tc.wantIcon || mode != tc.wantMode {
				t.Errorf("record = %q, %q, want %q, %q", icon, mode, tc.wantIcon, tc.wantMode)
			}
			for key, value := range map[string]string{KeySavedPanelIcon: tc.wantIcon, KeySavedPanelMode: tc.wantMode} {
				if got := f.sawPrefix("gsettings set " + SchemaID + " " + key + ` "` + value + `"`); got != tc.wantCapture {
					t.Errorf("stored %s=%q: %t, want %t", key, value, got, tc.wantCapture)
				}
			}
		})
	}
}

// TestRecordPanelOverridesRefusesUnreadableIcon asserts a failed read neither
// replaces the record nor passes for a known value.
func TestRecordPanelOverridesRefusesUnreadableIcon(t *testing.T) {
	for _, failed := range []string{"gsettings get " + extensionSchema, "dconf read"} {
		t.Run(failed, func(t *testing.T) {
			f := rotateState(t, map[string]string{KeySavedPanelIcon: "'starred-symbolic'", KeySavedPanelMode: "'1'"})
			f.reply["gsettings get "+extensionSchema+" "+extensionIconKey] = "'favorite-symbolic'"
			f.fail[failed] = errors.New("refused")

			if _, _, err := RecordPanelOverrides(context.Background()); err == nil {
				t.Error("an unreadable panel icon was recorded")
			}
			if f.sawPrefix("gsettings set") {
				t.Errorf("the record was changed: %v", f.calls)
			}
		})
	}
}

// TestOnlyKnownCommandsMayRun asserts the closed command set the
// journal-contract gate's unprivileged classification depends on.
func TestOnlyKnownCommandsMayRun(t *testing.T) {
	if _, err := execCommand(context.Background(), "pkexec", "rm", "-rf", "/"); err == nil {
		t.Fatal("execCommand ran a program outside its allowed set")
	}
	for name := range allowedCommands {
		if !allowedCommands[name] {
			t.Errorf("%s should be allowed", name)
		}
	}
}

// TestUserValueIgnoresADistroDefault is the regression test for a defect a
// live experiment exposed: `dconf read` resolves the whole stack, so on a
// Bluefin host it returns the distro's panel icon even when the user has set
// nothing. Capturing that as "the user's previous value" made revert write it
// back as a user override, pinning it permanently.
func TestUserValueIgnoresADistroDefault(t *testing.T) {
	fake := newFakeCommands(t)
	// Current and default agree: the value comes from a lower layer.
	fake.reply["dconf read -d"] = "'ublue-logo-symbolic'"
	fake.reply["dconf read"] = "'ublue-logo-symbolic'"

	value, known := dconfUserValue(context.Background(), extensionSchema, extensionIconKey)
	if !known {
		t.Skip("dconf is not installed on this host")
	}
	if value != "" {
		t.Errorf("captured %q as a user value, but it is the distro default", value)
	}
}

// TestUserValueDetectsARealOverride covers the other half: a value that
// differs from the default layer is genuinely the user's and must come back
// on revert.
func TestUserValueDetectsARealOverride(t *testing.T) {
	fake := newFakeCommands(t)
	fake.reply["dconf read -d"] = "'ublue-logo-symbolic'"
	fake.reply["dconf read"] = "'my-own-symbolic'"

	value, known := dconfUserValue(context.Background(), extensionSchema, extensionIconKey)
	if !known {
		t.Skip("dconf is not installed on this host")
	}
	if value != "my-own-symbolic" {
		t.Errorf("value = %q, want the user's own icon", value)
	}
}

// TestGamingImageDefaultsToTheOpenGamingCollective asserts a gaming image
// adopts the collective's mark, and that an ordinary image does not.
func TestGamingImageDefaultsToTheOpenGamingCollective(t *testing.T) {
	if got := DefaultFoundationID(gamingImage); got != GamingDefaultID {
		t.Errorf("gaming default = %q, want %q", got, GamingDefaultID)
	}
	if got := DefaultFoundationID(ordinaryImage); got != DefaultID {
		t.Errorf("ordinary default = %q, want %q", got, DefaultID)
	}
	for _, id := range []string{GamingDefaultID, DefaultID} {
		if _, ok := Lookup(id); !ok {
			t.Errorf("default %q is not in the catalog", id)
		}
	}
}

// TestBazziteDefaultsToItsOwnMark pins the panel default on Bazzite.
//
// Bazzite is a gaming image, so before issue #1031 it fell into the Open
// Gaming Collective default unnoticed. The rule the gaming default rests on
// is "show whose work the image ships", and on Bazzite that is Bazzite, whose
// mark the catalog already carries. Both desktop editions are covered because
// they are classified by different image names.
func TestBazziteDefaultsToItsOwnMark(t *testing.T) {
	const want = "bazzite"
	if _, ok := Lookup(want); !ok {
		t.Fatalf("%q is not in the catalog", want)
	}
	for name, image := range map[string]imageinfo.Info{"KDE": bazziteKDE, "GNOME": bazziteGNOME} {
		if got := DefaultFoundationID(image); got != want {
			t.Errorf("Bazzite %s default = %q, want %q", name, got, want)
		}
	}
}

// TestADeliberateSelectionSurvivesOnAGamingImage asserts the gaming default
// applies only where the user has not chosen: adopting a new default must
// never overwrite a mark someone picked.
func TestADeliberateSelectionSurvivesOnAGamingImage(t *testing.T) {
	if got := resolveID("rust", GamingDefaultID); got != "rust" {
		t.Errorf("resolveID kept %q, want the user's own selection", got)
	}
	if got := resolveID("", GamingDefaultID); got != GamingDefaultID {
		t.Errorf("unset selection on a gaming image = %q, want %q", got, GamingDefaultID)
	}
	if got := resolveID("retired-foundation", DefaultID); got != DefaultID {
		t.Errorf("stale selection = %q, want %q", got, DefaultID)
	}
}

// TestEverySymbolicMarkIsThemeColored asserts the contract every shipped
// foundation asset must meet: recolored by the theme, with no literal color
// left to override it.
//
// This exists because converting third-party artwork is exactly where a
// silent no-op hides. The marks arrive in three different shapes —
// fill attributes, fills inside `style="…"`, and strokes — so a transform
// written for one shape passes review while leaving another untouched, and
// the asset ships looking correct in a browser and wrong in the panel. Two
// of the three marks added in one sitting had such a leftover.
func TestEverySymbolicMarkIsThemeColored(t *testing.T) {
	literalColor := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)

	for _, f := range Foundations() {
		t.Run(f.ID, func(t *testing.T) {
			data, err := Asset(f.ID)
			if err != nil {
				t.Fatalf("Asset(%q): %v", f.ID, err)
			}
			svg := string(data)

			if !strings.Contains(svg, "currentColor") {
				t.Errorf("%q has no currentColor, so the theme cannot recolor it", f.ID)
			}
			if found := literalColor.FindAllString(svg, -1); len(found) > 0 {
				t.Errorf("%q still carries literal colors %v, which override the theme", f.ID, found)
			}
			for _, named := range []string{`fill="white"`, `fill="black"`, `fill:white`, `fill:black`} {
				if strings.Contains(svg, named) {
					t.Errorf("%q contains %s, which the theme cannot recolor", f.ID, named)
				}
			}
		})
	}
}

// TestLoadAppliesTheGamingDefaultForTheBootedImage asserts the image probe
// actually reaches the resolved selection, on any host.
//
// The seam matters: without it this would assert nothing on a non-gaming
// machine and silently pass, which is the same as having no test.
func TestLoadAppliesTheGamingDefaultForTheBootedImage(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "data", "io.projectbluefin.chairlift.livery.gschema.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Keys []struct {
			Name    string `xml:"name,attr"`
			Default string `xml:"default"`
		} `xml:"schema>key"`
	}
	if err := xml.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	var defaults strings.Builder
	for _, key := range schema.Keys {
		defaults.WriteString(SchemaID + " " + key.Name + " " + key.Default + "\n")
	}
	if defaults.Len() == 0 {
		t.Fatal("schema contains no defaults")
	}

	for _, tc := range []struct {
		name   string
		image  imageinfo.Info
		chosen string
		want   string
	}{
		{"fresh gaming image", gamingImage, "", GamingDefaultID},
		{"fresh ordinary image", ordinaryImage, "", DefaultID},
		{"explicit CNCF on gaming image", gamingImage, "cncf", "cncf"},
		{"explicit custom on gaming image", gamingImage, CustomID, CustomID},
		{"fresh Bazzite image", bazziteKDE, "", "bazzite"},
		{"explicit CNCF on Bazzite", bazziteKDE, "cncf", "cncf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeCommands(t)
			// list-recursively includes schema defaults, even without a user
			// selection. Use the shipped values, not an invented empty value.
			reply := defaults.String()
			if tc.chosen != "" {
				reply += SchemaID + " " + KeyPanelID + " '" + tc.chosen + "'\n"
			}
			fake.reply["gsettings list-recursively"] = reply

			useImage(t, tc.image)

			state, err := Load(context.Background())
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if state.PanelID != tc.want {
				t.Errorf("panel selection = %q, want %q", state.PanelID, tc.want)
			}
			if state.PanelEnabled {
				t.Error("loading the default must not enable the panel override")
			}
		})
	}
}

// TestShellIconRefreshTouchesTheApplicationsDirectory asserts the mechanism
// that actually makes a new mark appear.
//
// GNOME Shell caches icon textures by name, so installing the file is not
// enough on its own. Bumping the applications directory's timestamp fires
// GAppInfoMonitor, which makes the shell re-resolve application icons — and
// verified live, that covers the app-grid glyph as well as the Files mark.
func TestShellIconRefreshTouchesTheApplicationsDirectory(t *testing.T) {
	dir := useTempDataHome(t)
	apps := filepath.Join(dir, "applications")
	if err := os.MkdirAll(apps, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(apps, old, old); err != nil {
		t.Fatal(err)
	}

	if err := RefreshShellIcons(); err != nil {
		t.Fatalf("RefreshShellIcons: %v", err)
	}

	info, err := os.Stat(apps)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().After(old) {
		t.Error("the applications directory's timestamp did not move, so the shell has nothing to notice")
	}
}

// TestShellIconRefreshCreatesAMissingDirectory asserts a user who has never
// installed a desktop file still gets the refresh, rather than an error.
func TestShellIconRefreshCreatesAMissingDirectory(t *testing.T) {
	dir := useTempDataHome(t)
	if err := RefreshShellIcons(); err != nil {
		t.Fatalf("RefreshShellIcons: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "applications")); err != nil {
		t.Errorf("applications directory was not created: %v", err)
	}
}

// TestDryRunDoesNotTouchTheShell asserts a preview changes nothing on disk.
func TestDryRunDoesNotTouchTheShell(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })

	dir := useTempDataHome(t)
	if err := RefreshShellIcons(); err != nil {
		t.Fatalf("RefreshShellIcons: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "applications")); !os.IsNotExist(err) {
		t.Error("dry-run created the applications directory")
	}
}

// TestPanelAvailableRespectsDesktopEnvironment asserts that top-bar panel
// customization is omitted on non-GNOME desktops such as KDE Plasma.
func TestPanelAvailableRespectsDesktopEnvironment(t *testing.T) {
	origDetect := detectDesktop
	t.Cleanup(func() { detectDesktop = origDetect })

	// On KDE Plasma, PanelAvailable must return false immediately without checking gsettings.
	detectDesktop = func() deskenv.Desktop { return deskenv.KDE }
	if PanelAvailable(context.Background()) {
		t.Error("PanelAvailable() returned true on KDE Plasma, want false")
	}

	// On Unknown desktop, surfaceFor falls back to GNOME's table, but gsettings
	// will fail without the extension responding.
	detectDesktop = func() deskenv.Desktop { return deskenv.Unknown }
	fakeNoExt := newFakeCommands(t)
	fakeNoExt.fail["gsettings get"] = errors.New("extension missing")
	if PanelAvailable(context.Background()) {
		t.Error("PanelAvailable() returned true on Unknown desktop with missing extension, want false")
	}

	// On GNOME with working gsettings, PanelAvailable reports extension availability.
	detectDesktop = func() deskenv.Desktop { return deskenv.GNOME }
	fake := newFakeCommands(t)
	fake.reply["gsettings get "+extensionSchema+" "+extensionIconKey] = "'ublue-logo-symbolic'"
	if !PanelAvailable(context.Background()) {
		t.Error("PanelAvailable() returned false on GNOME with extension present, want true")
	}
}
