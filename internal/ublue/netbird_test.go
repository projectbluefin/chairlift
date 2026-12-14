package ublue

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
	"github.com/projectbluefin/chairlift/internal/journal"
	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/ubluehelper"
)

func TestNetBirdServiceCommandsUseTheJournalledFixedBoundary(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			entry := journalledArgv(t, func(ctx context.Context) error {
				return SetNetBirdService(ctx, enabled)
			})
			command := ubluehelper.CommandNetBirdDisable
			if enabled {
				command = ubluehelper.CommandNetBirdEnable
			}
			want := []string{pkexec.Command, HelperPath, command, "--dry-run"}
			if !reflect.DeepEqual(entry.WouldRun, want) || entry.Action != command || entry.Suppressed != journal.SuppressedDryRun {
				t.Fatalf("NetBird helper invocation = %+v, want %v suppressed", entry, want)
			}
		})
	}
}

func TestNetBirdServiceSupportRequiresRealInstalledActions(t *testing.T) {
	previousDetect := detectInfo
	detectInfo = func() (imageinfo.Info, error) {
		t.Fatal("NetBird support must not read the image descriptor")
		return imageinfo.Info{}, os.ErrNotExist
	}
	t.Cleanup(func() { detectInfo = previousDetect })
	previousDryRun := dryrun.Enabled()
	t.Cleanup(func() { dryrun.Set(previousDryRun) })
	for _, tc := range []struct {
		name    string
		helper  bool
		enable  bool
		disable bool
		path    string
		want    bool
	}{
		{name: "complete support without descriptor", helper: true, enable: true, disable: true, path: HelperPath, want: true},
		{name: "missing helper", enable: true, disable: true, path: HelperPath},
		{name: "missing policies", helper: true, path: HelperPath},
		{name: "enable only", helper: true, enable: true, path: HelperPath},
		{name: "disable only", helper: true, disable: true, path: HelperPath},
		{name: "wrong helper path", helper: true, enable: true, disable: true, path: "/home/user/chairlift-helper"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			body := "<policyconfig>"
			for command, installed := range map[string]bool{
				ubluehelper.CommandNetBirdEnable:  tc.enable,
				ubluehelper.CommandNetBirdDisable: tc.disable,
			} {
				if installed {
					body += fmt.Sprintf(`<action id="io.projectbluefin.chairlift.ublue.%s"><annotate key="org.freedesktop.policykit.exec.path">%s</annotate><annotate key="org.freedesktop.policykit.exec.argv1">%s</annotate></action>`, command, tc.path, command)
				}
			}
			writePolicy(t, dir, "netbird.policy", body+"</policyconfig>")
			stubHost(t, dir, tc.helper)
			for _, preview := range []bool{false, true} {
				dryrun.Set(preview)
				if got := NetBirdServiceSupported(); got != tc.want {
					t.Errorf("NetBirdServiceSupported() = %v, want %v (preview=%v)", got, tc.want, preview)
				}
			}
		})
	}
}
