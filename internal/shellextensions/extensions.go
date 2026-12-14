// Package shellextensions controls the two desktop integrations through GNOME's
// user-session extension tool. It never installs extensions or starts services.
package shellextensions

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

// Extension describes a supported integration and its initial presentation.
// Existing GNOME preferences always take precedence over DefaultEnabled.
type Extension struct {
	UUID           string
	Title          string
	Description    string
	DefaultEnabled bool
}

const (
	// TailscaleUUID is the GNOME Quick Settings extension for Tailscale.
	TailscaleUUID = "tailscale-gnome-qs@tailscale-qs.github.io"
	// NetBirdUUID is the GNOME Quick Settings extension for NetBird.
	NetBirdUUID = "gnome@netbird.io"
	// SyncthingUUID is the GNOME Quick Settings extension for Sync Folder.
	SyncthingUUID = "syncthing-toggle@projectbluefin.io"
)

// Catalog returns only the extension IDs shipped by Dakota and Bluefin Bling
// that are toggled directly without a paired system service.
// Every entry is switchable, so no description may call its feature unusable.
// Sync Folder is off by default because it is early (#449), not because the
// switch should refuse it; its copy says experimental rather than "not ready".
func Catalog() []Extension {
	return []Extension{
		{TailscaleUUID, "Tailscale Integration", "Show Tailscale controls in GNOME Quick Settings.", true},
		{SyncthingUUID, "Sync Folder Integration", "Experimental: show Sync Folder controls in GNOME Quick Settings.", false},
	}
}

// managedUUIDs lists every extension UUID ChairLift is allowed to read and
// toggle, including NetBirdUUID which is paired with netbird.service.
func managedUUIDs() []string {
	return []string{TailscaleUUID, NetBirdUUID, SyncthingUUID}
}

// State is observed extension availability and configured enablement.
type State struct {
	Installed bool
	Enabled   bool
}

var runCommand = func(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "gnome-extensions", args...).CombinedOutput()
	return string(out), err
}

// Load reads GNOME's installed and enabled lists without modifying preferences.
// A missing tool or unavailable GNOME session is an error, not a disabled state.
func Load(ctx context.Context) (map[string]State, error) {
	installed, err := runCommand(ctx, "list")
	if err != nil {
		return nil, fmt.Errorf("could not list GNOME extensions: %w", err)
	}
	enabled, err := runCommand(ctx, "list", "--enabled")
	if err != nil {
		return nil, fmt.Errorf("could not read enabled GNOME extensions: %w", err)
	}
	states := make(map[string]State)
	for _, uuid := range managedUUIDs() {
		states[uuid] = State{
			Installed: slices.Contains(strings.Fields(installed), uuid),
			Enabled:   slices.Contains(strings.Fields(enabled), uuid),
		}
	}
	return states, nil
}

// SetEnabled changes only an allowlisted extension, without privilege escalation.
// The caller reloads state afterward: a successful command is not proof that
// GNOME accepted the change (for example when settings are locked).
func SetEnabled(ctx context.Context, uuid string, enabled bool) error {
	if !slices.Contains(managedUUIDs(), uuid) {
		return fmt.Errorf("unsupported GNOME extension %q", uuid)
	}
	action := "disable"
	if enabled {
		action = "enable"
	}
	if dryrun.Enabled() {
		log.Printf("Would execute: gnome-extensions %s %s", action, uuid)
		return nil
	}
	out, err := runCommand(ctx, action, uuid)
	if err != nil {
		return fmt.Errorf("could not %s extension: %w: %s", action, err, strings.TrimSpace(out))
	}
	return nil
}

// SwapNetBirdExtensions swaps the GNOME Quick Settings VPN extensions when
// toggling NetBird: enabling NetBird disables Tailscale Integration and
// enables NetBird; disabling NetBird reverses that. Enabling refuses before
// disabling anything when the NetBird extension is not installed, so a host
// with netbird.service but no gnome@netbird.io does not lose its Tailscale
// Quick Settings controls with nothing in their place. Other uninstalled
// extensions are skipped on live runs.
func SwapNetBirdExtensions(ctx context.Context, enableNetBird bool, states map[string]State) error {
	disableUUID, enableUUID := NetBirdUUID, TailscaleUUID
	if enableNetBird {
		disableUUID, enableUUID = TailscaleUUID, NetBirdUUID
	}
	if enableNetBird && !dryrun.Enabled() && !states[NetBirdUUID].Installed {
		return fmt.Errorf("%s is not installed; leaving %s enabled", NetBirdUUID, TailscaleUUID)
	}
	if dryrun.Enabled() || states[disableUUID].Installed {
		if err := SetEnabled(ctx, disableUUID, false); err != nil {
			return err
		}
	}
	if dryrun.Enabled() || states[enableUUID].Installed {
		if err := SetEnabled(ctx, enableUUID, true); err != nil {
			return err
		}
	}
	return nil
}
