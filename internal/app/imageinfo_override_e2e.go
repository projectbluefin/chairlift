//go:build chairlift_e2e

package app

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/projectbluefin/chairlift/internal/autoupdate"
	"github.com/projectbluefin/chairlift/internal/avatar"
	"github.com/projectbluefin/chairlift/internal/capability"
	"github.com/projectbluefin/chairlift/internal/firstrun"
	"github.com/projectbluefin/chairlift/internal/gpu"
	"github.com/projectbluefin/chairlift/internal/hardware"
	"github.com/projectbluefin/chairlift/internal/homebrew"
	"github.com/projectbluefin/chairlift/internal/ublue"
	"github.com/projectbluefin/chairlift/internal/updateflow"
)

// applyImageInfoOverride points the unprivileged image-descriptor read at
// $CHAIRLIFT_IMAGE_INFO. It is compiled only into the chairlift_e2e build
// that `make e2e` produces, never into a released binary — see the
// no-op counterpart in imageinfo_override.go for why.
//
// It is called only from the --dry-run branch, so the walkthrough's session
// additionally cannot execute any mutation. The privileged helper is a
// separate binary built without this tag and resolves its own descriptor
// from imageinfo.DescriptorPath regardless.
func applyImageInfoOverride() {
	if path := os.Getenv("CHAIRLIFT_IMAGE_INFO"); path != "" {
		ublue.SetDescriptorOverride(path)
	}

	// $CHAIRLIFT_GPU_VENDORS is a comma-separated list of PCI vendor IDs, so
	// the walkthrough can capture the graphics-driver row for hardware the
	// capture host does not have.
	if spec := os.Getenv("CHAIRLIFT_GPU_VENDORS"); spec != "" {
		_ = gpu.SetVendorIDs(strings.Split(spec, ","))
	}

	// $CHAIRLIFT_AUTO_UPDATES is "<is-enabled>,<is-active>" — the two
	// systemctl answers autoupdate.Classify consumes — so the walkthrough can
	// capture the automatic-updates switch on a runner with no uupd.timer.
	if spec := os.Getenv("CHAIRLIFT_AUTO_UPDATES"); spec != "" {
		isEnabled, isActive, _ := strings.Cut(spec, ",")
		autoupdate.SetProbe(func(context.Context) (string, string) {
			return isEnabled, isActive
		})
	}

	oemOverridden := false
	if spec := os.Getenv("CHAIRLIFT_OEM_HARDWARE"); spec != "" {
		if info, ok := hardware.PresetInfo(spec); ok {
			hardware.SetOverride(&info)
			oemOverridden = true
		}
	}

	// CHAIRLIFT_CAPABILITIES is a comma-separated list of capability names
	// ("flatpak", "brew", "podman", "bootc-stage",
	// "image-descriptor", "oem-hardware"). It lets the walkthrough render a chosen host shape
	// on a runner that ships none of these tools, matching the env-driven
	// seam the other stubs in this file use. Unknown names are ignored, so the
	// walkthrough never resolves a capability production would not.
	if capabilities := os.Getenv("CHAIRLIFT_CAPABILITIES"); capabilities != "" {
		probe := capability.ProbeFromNames(strings.Split(capabilities, ",")...)
		if oemOverridden {
			capAllowsOEM := probe.OEMSupported
			probe.OEMSupported = func() bool {
				return capAllowsOEM() && hardware.DetectInfo("").Supported()
			}
		}
		capability.SetProbe(probe)
	}

	// The walkthrough must not depend on Homebrew, the network, the time of
	// day, or the toolkit's random avatar colour, or two captures differ.
	// CHAIRLIFT_STUB_PAUSED_UPDATES=1 reports no paused sources instead of
	// the "Couldn't Check for Paused Updates" error card.
	if os.Getenv("CHAIRLIFT_STUB_PAUSED_UPDATES") != "" {
		homebrew.SetUntrustedTapsCheck(func() ([]homebrew.UntrustedTap, error) {
			return nil, nil
		})
	}
	// CHAIRLIFT_PIN_CLOCK is an RFC 3339 time the update check stamps as
	// "checked at".
	if spec := os.Getenv("CHAIRLIFT_PIN_CLOCK"); spec != "" {
		if pinned, err := time.Parse(time.RFC3339, spec); err == nil {
			updateflow.SetClock(func() time.Time { return pinned })
		}
	}
	// CHAIRLIFT_PIN_AVATAR_SEED fixes the placeholder avatar's colour.
	if seed := os.Getenv("CHAIRLIFT_PIN_AVATAR_SEED"); seed != "" {
		avatar.SetPlaceholderSeed(seed)
	}

	// $CHAIRLIFT_INTRO_VIDEO points the setup assistant's introduction video
	// at a fixture. The Dakota harness masks /usr/share/chairlift with a
	// read-only tmpfs, so a scenario cannot plant the media at the fixed path
	// and must redirect the assistant instead.
	if path := os.Getenv("CHAIRLIFT_INTRO_VIDEO"); path != "" {
		firstrun.SetIntroVideoPath(path)
	}
}
