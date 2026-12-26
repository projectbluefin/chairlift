package hardware

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/livery"
)

// fakeGsettings and fakeDconf keep the top-bar settings in files, one per key:
// user/ and default/ hold the extension's two layers, livery/ holds
// ChairLift's own schema. An empty livery/ stands for a schema that is not
// installed, and a "refuse" file makes the extension reject writes.
const (
	fakeGsettings = `#!/bin/sh
dir=$FAKE_PANEL_DIR
echo "gsettings $*" >>"$dir/calls"
case "$1 $2" in
"list-recursively ` + livery.SchemaID + `")
	found=
	for file in "$dir/livery/"*; do
		[ -f "$file" ] || continue
		found=1
		echo "$2 ${file##*/} $(cat "$file")"
	done
	[ -n "$found" ] && exit 0
	echo "No such schema"
	exit 1
	;;
"set ` + livery.SchemaID + `")
	printf '%s' "$4" >"$dir/livery/$3"
	exit 0
	;;
esac
if [ "$1" = get ]; then
	[ -f "$dir/user/$3" ] && exec cat "$dir/user/$3"
	exec cat "$dir/default/$3"
fi
if [ -e "$dir/refuse" ]; then
	echo "refused"
	exit 1
fi
case "$1" in
set) printf "'%s'" "$4" >"$dir/user/$3" ;;
reset) rm -f "$dir/user/$3" ;;
esac
`
	fakeDconf = `#!/bin/sh
dir=$FAKE_PANEL_DIR
echo "dconf $*" >>"$dir/calls"
case "$1" in
dump)
	printf '%s\n' "[/]" "command1=('About', 'gnome-control-center', '', true)"
	;;
read)
	if [ "$2" = -d ]; then
		key=${3##*/}
	else
		key=${2##*/}
		[ -f "$dir/user/$key" ] && exec cat "$dir/user/$key"
	fi
	[ -f "$dir/default/$key" ] && exec cat "$dir/default/$key"
	exit 0
	;;
write) printf '%s' "$3" >"$dir/user/${2##*/}" ;;
reset) rm -f "$dir/user/${2##*/}" ;;
esac
`
)

const (
	topBarIcon = "menuicon-setting"
	topBarMode = "menuoptions-setting"
)

// topBar is a GNOME session whose top-bar settings live in a temporary
// directory, so the logo switch runs its real commands without a desktop.
type topBar struct {
	t   *testing.T
	dir string
}

func newTopBar(t *testing.T, liverySchema bool) topBar {
	t.Helper()
	dryrun.Set(false)
	b := topBar{t: t, dir: t.TempDir()}
	bin := t.TempDir()
	for name, script := range map[string]string{
		"gsettings":             fakeGsettings,
		"dconf":                 fakeDconf,
		"gtk-update-icon-cache": "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, layer := range []string{"user", "default", "livery"} {
		if err := os.Mkdir(filepath.Join(b.dir, layer), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PANEL_DIR", b.dir)
	t.Setenv("XDG_DATA_HOME", filepath.Join(b.dir, "data"))
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")

	b.set("default/"+topBarIcon, "'ublue-logo-symbolic'")
	b.set("default/"+topBarMode, "'0'")
	if liverySchema {
		b.set("livery/"+livery.KeyPanelEnabled, "false")
		b.set("livery/"+livery.KeyPanelID, "''")
	}
	return b
}

func (b topBar) set(name, value string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.dir, name), []byte(value), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

// want fails unless the stored setting has the given text. Empty means unset.
func (b topBar) want(name, want string) {
	b.t.Helper()
	got, err := os.ReadFile(filepath.Join(b.dir, name))
	if err != nil && !os.IsNotExist(err) {
		b.t.Fatal(err)
	}
	if string(got) != want {
		b.t.Errorf("%s = %q, want %q", name, got, want)
	}
}

// writes returns the recorded commands that change a setting.
func (b topBar) writes() []string {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, "calls"))
	if err != nil && !os.IsNotExist(err) {
		b.t.Fatal(err)
	}
	var writes []string
	for _, call := range strings.Split(string(data), "\n") {
		fields := strings.Fields(call)
		if len(fields) > 1 && (fields[1] == "set" || fields[1] == "reset" || fields[1] == "write") {
			writes = append(writes, call)
		}
	}
	return writes
}

func (b topBar) logoInstalled() bool {
	b.t.Helper()
	_, err := os.Stat(filepath.Join(b.dir, "data", "icons", "hicolor", "scalable", "actions",
		livery.PanelIconName("framework")+".svg"))
	if err != nil && !os.IsNotExist(err) {
		b.t.Fatal(err)
	}
	return err == nil
}

func (b topBar) switchLogo(enabled bool) {
	b.t.Helper()
	if err := SetOEMMenuLogo(context.Background(), frameworkLaptopInfo(), enabled); err != nil {
		b.t.Fatalf("SetOEMMenuLogo(%t): %v", enabled, err)
	}
}

func TestOEMMenuLogoRestoresThePreviousTopBarIcon(t *testing.T) {
	cases := map[string]struct{ icon, mode string }{
		"distro default":  {},
		"user's own icon": {"'starred-symbolic'", "'1'"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			b := newTopBar(t, true)
			if tc.icon != "" {
				b.set("user/"+topBarIcon, tc.icon)
				b.set("user/"+topBarMode, tc.mode)
			}

			// The second enable must not record the logo as the user's icon.
			b.switchLogo(true)
			b.switchLogo(true)
			b.want("user/"+topBarIcon, "'"+livery.PanelIconName("framework")+"'")
			b.want("user/"+topBarMode, "'2'")
			b.want("livery/"+livery.KeyPanelEnabled, "true")
			b.want("livery/"+livery.KeyPanelID, `"framework"`)
			if !b.logoInstalled() {
				t.Error("the logo file was not installed")
			}

			b.switchLogo(false)
			b.want("user/"+topBarIcon, tc.icon)
			b.want("user/"+topBarMode, tc.mode)
			b.want("livery/"+livery.KeyPanelEnabled, "false")
			b.want("livery/"+livery.KeySavedPanelIcon, `""`)
			b.want("livery/"+livery.KeySavedPanelMode, `""`)
			if b.logoInstalled() {
				t.Error("the logo file was left behind")
			}
		})
	}
}

func TestOEMMenuLogoRestoresLatestChoice(t *testing.T) {
	b := newTopBar(t, true)
	b.set("user/"+topBarIcon, "'starred-symbolic'")
	b.set("user/"+topBarMode, "'1'")
	b.switchLogo(true)

	// The user changes the extension settings while the logo is on.
	b.set("user/"+topBarIcon, "'favorite-symbolic'")
	b.set("user/"+topBarMode, "'2'")
	b.switchLogo(false)
	b.want("user/"+topBarIcon, "'favorite-symbolic'")

	b.switchLogo(true)
	b.switchLogo(false)
	b.want("user/"+topBarIcon, "'favorite-symbolic'")
	b.want("user/"+topBarMode, "'2'")
}

func TestOEMMenuLogoRestoresResetToDefault(t *testing.T) {
	b := newTopBar(t, true)
	b.set("user/"+topBarIcon, "'starred-symbolic'")
	b.set("user/"+topBarMode, "'1'")
	b.switchLogo(true)
	for _, key := range []string{topBarIcon, topBarMode} {
		if err := os.Remove(filepath.Join(b.dir, "user", key)); err != nil {
			t.Fatal(err)
		}
	}
	b.switchLogo(false)
	b.switchLogo(true)
	b.switchLogo(false)
	b.want("user/"+topBarIcon, "")
	b.want("user/"+topBarMode, "")
}

func TestOEMMenuLogoKeepsChoiceAcrossLiveryMarks(t *testing.T) {
	b := newTopBar(t, true)
	b.set("user/"+topBarIcon, "'starred-symbolic'")
	b.switchLogo(true)
	b.set("user/"+topBarIcon, "'"+livery.PanelIconName("cncf")+"'")
	b.switchLogo(true)
	b.switchLogo(false)
	b.want("user/"+topBarIcon, "'starred-symbolic'")
}

func TestOEMMenuLogoOffLeavesAnotherIconAlone(t *testing.T) {
	for _, icon := range []string{"starred-symbolic", livery.PanelIconName("cncf")} {
		t.Run(icon, func(t *testing.T) {
			b := newTopBar(t, true)
			b.set("user/"+topBarIcon, "'"+icon+"'")
			b.switchLogo(false)
			if writes := b.writes(); len(writes) != 0 {
				t.Fatalf("settings changed: %v", writes)
			}
		})
	}
}

// TestOEMMenuLogoOffKeepsTheRecordWhenRestoreFails checks that a refused
// restore can be tried again: the logo stays drawn, the switch stays on and
// the user's icon is still recorded.
func TestOEMMenuLogoOffKeepsTheRecordWhenRestoreFails(t *testing.T) {
	b := newTopBar(t, true)
	b.set("user/"+topBarIcon, "'starred-symbolic'")
	b.switchLogo(true)
	b.set("refuse", "")

	if err := SetOEMMenuLogo(context.Background(), frameworkLaptopInfo(), false); err == nil {
		t.Fatal("a refused restore reported success")
	}
	b.want("livery/"+livery.KeyPanelEnabled, "true")
	b.want("livery/"+livery.KeySavedPanelIcon, `"starred-symbolic"`)
	if !b.logoInstalled() {
		t.Error("the logo file was removed while the top bar still names it")
	}
}

func TestOEMMenuLogoOnReportsApplyFailure(t *testing.T) {
	b := newTopBar(t, true)
	b.set("user/"+topBarIcon, "'starred-symbolic'")
	b.set("refuse", "")

	if err := SetOEMMenuLogo(context.Background(), frameworkLaptopInfo(), true); err == nil {
		t.Fatal("a refused apply reported success")
	}
	b.want("livery/"+livery.KeyPanelEnabled, "false")
	b.want("user/"+topBarIcon, "'starred-symbolic'")

	// A retry after a refused apply should capture the new choice.
	if err := os.Remove(filepath.Join(b.dir, "refuse")); err != nil {
		t.Fatal(err)
	}
	b.set("user/"+topBarIcon, "'favorite-symbolic'")
	b.switchLogo(true)
	b.switchLogo(false)
	b.want("user/"+topBarIcon, "'favorite-symbolic'")
}

func TestOEMMenuLogoWorksWithoutTheLiverySchema(t *testing.T) {
	b := newTopBar(t, false)
	b.switchLogo(true)
	b.want("user/"+topBarIcon, "'"+frameworkLaptopInfo().LogoIconName()+"'")
	b.switchLogo(false)
	b.want("user/"+topBarIcon, "")
}

func TestOEMMenuLogoChangesNothingInDryRun(t *testing.T) {
	for name, icon := range map[string]string{
		"on":  "'starred-symbolic'",
		"off": "'" + livery.PanelIconName("framework") + "'",
	} {
		t.Run(name, func(t *testing.T) {
			b := newTopBar(t, true)
			b.set("user/"+topBarIcon, icon)
			dryrun.Set(true)
			t.Cleanup(func() { dryrun.Set(false) })
			b.switchLogo(name == "on")
			if writes := b.writes(); len(writes) != 0 {
				t.Fatalf("dry run changed settings: %v", writes)
			}
			if b.logoInstalled() {
				t.Error("dry run installed the logo file")
			}
		})
	}
}

func TestOEMMenuLogoIgnoresUnsupportedComputers(t *testing.T) {
	b := newTopBar(t, true)
	if err := SetOEMMenuLogo(context.Background(), Info{Vendor: VendorNone}, true); err != nil {
		t.Fatal(err)
	}
	if writes := b.writes(); len(writes) != 0 {
		t.Fatalf("settings changed: %v", writes)
	}
}
