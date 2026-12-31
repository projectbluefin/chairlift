// Package netmon reads whether per-process network monitoring is on. Images
// that offer it ship a mount unit which, when enabled, gives nethogs (and so
// Mission Center) packet-capture access for every local user. Changing it is
// privileged and goes through chairlift-helper.
package netmon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// Unit is the only unit chairlift-helper's netmon commands touch.
const Unit = "usr-bin-nethogs.mount"

var unitDirs = []string{"/usr/lib/systemd/system", "/etc/systemd/system"}

// Available reports whether this image ships the unit.
func Available() bool { return availableIn(unitDirs) }

func availableIn(dirs []string) bool {
	for _, dir := range dirs {
		if _, err := os.Stat(dir + "/" + Unit); err == nil {
			return true
		}
	}
	return false
}

// Enabled reports whether the unit is enabled. It needs no authorization.
func Enabled(ctx context.Context) (bool, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "is-enabled", Unit).Output()
	return parse(string(out), err)
}

// parse reads `systemctl is-enabled`, which exits non-zero for "disabled":
// the word decides, and the error only matters when there is no word.
func parse(output string, err error) (bool, error) {
	switch strings.TrimSpace(output) {
	case "enabled", "enabled-runtime":
		return true, nil
	case "":
		if err == nil {
			err = errors.New("systemctl reported no state")
		}
		return false, err
	default:
		return false, nil
	}
}
