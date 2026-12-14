// Package netbird reads unprivileged systemd state for the image-delivered
// netbird.service unit. It performs no privileged writes and imports no GTK
// bindings so its logic is unit testable on any host.
package netbird

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/projectbluefin/chairlift/internal/ubluehelper"
)

// State is the observed local availability and runtime state of netbird.service.
type State struct {
	Installed bool
	Active    bool
}

var runSystemctl = func(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	return string(out), err
}

// Detect queries netbird.service without privilege escalation. A missing unit
// is reported as State{Installed: false} with a nil error; a missing systemctl
// binary or failed D-Bus read is returned as an error.
func Detect(ctx context.Context) (State, error) {
	out, err := runSystemctl(ctx, "show", "--property=LoadState,ActiveState", ubluehelper.NetBirdServiceUnit)
	if err != nil {
		return State{}, fmt.Errorf("checking %s: %w", ubluehelper.NetBirdServiceUnit, err)
	}
	return parseShowOutput(out), nil
}

func parseShowOutput(out string) State {
	values := make(map[string]string, 2)
	for _, line := range strings.Split(out, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	installed := values["LoadState"] == "loaded"
	active := installed && (values["ActiveState"] == "active" ||
		values["ActiveState"] == "activating" ||
		values["ActiveState"] == "reloading")
	return State{
		Installed: installed,
		Active:    active,
	}
}
