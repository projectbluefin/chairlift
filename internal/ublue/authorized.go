package ublue

import (
	"encoding/xml"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/projectbluefin/chairlift/internal/dockerbrew"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/ubluehelper"
)

// The GUI and the operating system image ship on different schedules: the
// GUI through the Homebrew cask, the helper and its PolicyKit policy through
// the image, because a cask cannot install root-owned files. An image can
// therefore be older than the GUI running on it, or carry no helper at all.
// ChairLift decides which privileged actions to offer from what the image
// actually authorizes, and hides the rest rather than letting a person
// authenticate for an action that cannot run.
//
// The authority is the installed policy, not the helper binary: pkexec runs
// the helper for an action only when an installed action names HelperPath as
// its exec.path and the command as its exec.argv1. Reading those files is a
// plain file read, so the answer needs no privilege and no subprocess, and it
// is correct for every image ever shipped, including ones whose helper
// predates this check.

// policyActionsDir is where PolicyKit reads actions. It is a variable so
// tests can point it at a fixture directory; production never writes it.
var policyActionsDir = "/usr/share/polkit-1/actions"

// statHelper reports whether the helper binary is installed. It is a seam
// for the same reason policyActionsDir is.
var statHelper = os.Stat

// policyConfig is the part of a PolicyKit .policy file this check reads.
type policyConfig struct {
	Actions []struct {
		Annotations []struct {
			Key   string `xml:"key,attr"`
			Value string `xml:",chardata"`
		} `xml:"annotate"`
	} `xml:"action"`
}

const (
	execPathAnnotation  = "org.freedesktop.policykit.exec.path"
	execArgv1Annotation = "org.freedesktop.policykit.exec.argv1"
	// dockerRuntimeLayoutAnnotation carries the managed Docker runtime layout
	// the release's helper writes. It is installed from the same archive as
	// the helper, so the advertised value names the binary the image ships.
	// A GUI newer than the image must not offer a repair an older helper
	// cannot perform; an absent annotation means the layout is unknown (0).
	dockerRuntimeLayoutAnnotation = "io.projectbluefin.chairlift.docker-runtime-layout"
)

// helperSurface is what the installed policy authorizes: every helper command
// this host can run, and the Docker runtime layout the helper advertises.
type helperSurface struct {
	commands     map[string]bool
	dockerLayout int
}

// policyAuthorization reads the installed PolicyKit actions once. It never
// reports a command the helper does not accept, so a stray action cannot
// enable a control, and it only reads the layout annotation from an action
// that already authorizes the Docker updater against HelperPath.
func policyAuthorization() helperSurface {
	info, err := statHelper(HelperPath)
	if err != nil || !info.Mode().IsRegular() {
		return helperSurface{}
	}

	accepted := make(map[string]bool)
	for _, command := range ubluehelper.SupportedCommands() {
		accepted[command] = true
	}

	var surface helperSurface
	entries, err := os.ReadDir(policyActionsDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("helper policy scan: reading %s: %v", policyActionsDir, err)
		}
		return helperSurface{}
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".policy") {
			continue
		}
		path := filepath.Join(policyActionsDir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("helper policy scan: reading %s: %v", path, err)
			continue
		}
		var config policyConfig
		if err := xml.Unmarshal(data, &config); err != nil {
			log.Printf("helper policy scan: parsing %s: %v", path, err)
			continue
		}
		for _, action := range config.Actions {
			var execPath, argv1, layout string
			for _, annotation := range action.Annotations {
				switch annotation.Key {
				case execPathAnnotation:
					execPath = strings.TrimSpace(annotation.Value)
				case execArgv1Annotation:
					argv1 = strings.TrimSpace(annotation.Value)
				case dockerRuntimeLayoutAnnotation:
					layout = strings.TrimSpace(annotation.Value)
				}
			}
			if execPath != HelperPath || !accepted[argv1] {
				continue
			}
			if surface.commands == nil {
				surface.commands = make(map[string]bool)
			}
			surface.commands[argv1] = true
			if argv1 == ubluehelper.CommandDockerUpdate {
				if n, err := strconv.Atoi(layout); err == nil && n > surface.dockerLayout {
					surface.dockerLayout = n
				}
			}
		}
	}
	return surface
}

// authorizedCommands returns every helper command this host can run: the
// helper is installed at HelperPath, and an installed PolicyKit action
// authorizes the command against HelperPath. A host that authorizes nothing
// gets nil.
func authorizedCommands() map[string]bool {
	return policyAuthorization().commands
}

// detectHelperSurface is what Detect records. A dry-run session never invokes
// the helper, so it offers every command the GUI knows and the layout this GUI
// ships: that is what lets a dry run preview the privileged surface on a host
// whose image has not shipped it yet, and what the screenshot walkthrough and
// the AT-SPI suite capture.
func detectHelperSurface() helperSurface {
	if dryrun.Enabled() {
		all := make(map[string]bool)
		for _, command := range ubluehelper.SupportedCommands() {
			all[command] = true
		}
		return helperSurface{commands: all, dockerLayout: dockerbrew.LayoutVersion}
	}
	return policyAuthorization()
}

// ASUSServiceSupported requires both installed ASUS actions and the helper,
// independently of the image descriptor.
func ASUSServiceSupported() bool {
	commands := authorizedCommands()
	return commands[ubluehelper.CommandASUSEnable] && commands[ubluehelper.CommandASUSDisable]
}

// NetBirdServiceSupported requires both installed NetBird actions and the
// helper, independently of the image descriptor.
func NetBirdServiceSupported() bool {
	commands := authorizedCommands()
	return commands[ubluehelper.CommandNetBirdEnable] && commands[ubluehelper.CommandNetBirdDisable]
}

// Supports reports whether this host can run every one of the given helper
// commands. The views hide a control that needs a command this image does not
// provide.
func (s Status) Supports(commands ...string) bool {
	if len(commands) == 0 {
		return false
	}
	for _, command := range commands {
		if !s.Commands[command] {
			return false
		}
	}
	return true
}
