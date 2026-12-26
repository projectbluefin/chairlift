package hardware

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/livery"
)

func TestOEMLogoPreservesPanelOnSettingsFailure(t *testing.T) {
	info := Info{Vendor: VendorASUS}
	for _, tc := range []struct {
		name, failure, wantError string
		enable                   bool
	}{
		{"capture", "read", "current top bar", true},
		{"load before enable", "load", "reading settings", true},
		{"save icon", livery.KeySavedPanelIcon, livery.KeySavedPanelIcon, true},
		{"save mode", livery.KeySavedPanelMode, livery.KeySavedPanelMode, true},
		{"restore", "load", "reading settings", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dryrun.Set(false)
			dir := t.TempDir()
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
			t.Setenv("XDG_DATA_HOME", dir)
			t.Setenv("FAIL", tc.failure)
			t.Setenv("PANEL_ICON", "personal-icon")
			if !tc.enable {
				t.Setenv("PANEL_ICON", livery.PanelIconName(string(info.Vendor)))
			}

			// Record every mutation, including a possible reset during revert.
			logPath := filepath.Join(dir, "writes")
			t.Setenv("WRITES", logPath)
			for name, script := range map[string]string{
				"gsettings": `#!/bin/sh
case "$1" in
get) echo "'$PANEL_ICON'"; exit 0 ;;
list-recursively)
    [ "$FAIL" = load ] && exit 1
    echo "$2 panel-enabled false"
    exit 0 ;;
esac
[ "$3" = "$FAIL" ] && exit 1
echo "$3=$4" >>"$WRITES"
`,
				"dconf": `#!/bin/sh
case "$1" in
dump) echo "[/]"; echo "command1=('About', 'gnome-control-center', '', true)" ;;
read)
    [ "$FAIL" = read ] && exit 1
    case "$2" in
    -d) echo "'default'" ;;
    */menuicon-setting) echo "'$PANEL_ICON'" ;;
    *) echo "'2'" ;;
    esac ;;
*) echo "$*" >>"$WRITES" ;;
esac
`,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(logPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			changed, err := defaultSetOEMMenuLogo(t.Context(), info, tc.enable, false)
			if changed || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("changed = %v, error = %v, want failure containing %q", changed, err, tc.wantError)
			}
			writes, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if tc.failure == livery.KeySavedPanelMode {
				want = "saved-panel-icon=\"personal-icon\"\nsaved-panel-icon=\"\"\n"
			}
			if string(writes) != want {
				t.Fatalf("writes = %q, want %q", writes, want)
			}
		})
	}
}
