// Package shellextensions controls the two desktop integrations through GNOME's
// user-session extension tool. It never installs extensions or starts services.
package shellextensions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os/exec"
	"slices"
	"strings"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

// ErrUnsupported reports that GNOME's extension tool is not installed on this
// host (for example on non-GNOME desktops such as Tuna). Callers should treat
// this as no extension support rather than a failed probe.
var ErrUnsupported = errors.New("GNOME extension support is not available on this desktop")

// Extension describes a supported integration and its initial presentation.
// Existing GNOME preferences always take precedence over DefaultEnabled.
type Extension struct {
	UUID           string
	Title          string
	Description    string
	DefaultEnabled bool
}

// Catalog returns only the extension IDs shipped by Dakota and Bluefin Bling.
// Every entry is switchable, so no description may call its feature unusable.
// Sync Folder is off by default because it is early (#449), not because the
// switch should refuse it; its copy says experimental rather than "not ready".
func Catalog() []Extension {
	return []Extension{
		{"tailscale-gnome-qs@tailscale-qs.github.io", "Tailscale Integration", "Show Tailscale controls in GNOME Quick Settings.", true},
		{"syncthing-toggle@projectbluefin.io", "Sync Folder Integration", "Experimental: show Sync Folder controls in GNOME Quick Settings.", false},
	}
}

// State is observed extension availability and configured enablement.
type State struct {
	Installed bool
	Enabled   bool
}

var (
	lookPath   = exec.LookPath
	runCommand = func(ctx context.Context, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "gnome-extensions", args...).CombinedOutput()
		return string(out), err
	}
)

// Supported reports whether GNOME's extension tool is available on PATH.
func Supported() bool {
	_, err := lookPath("gnome-extensions")
	return err == nil
}

func isToolMissing(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}

// Load reads GNOME's installed and enabled lists without modifying preferences.
// A missing gnome-extensions binary returns ErrUnsupported rather than a failed
// command error; an unavailable GNOME session still returns an error.
func Load(ctx context.Context) (map[string]State, error) {
	if _, err := lookPath("gnome-extensions"); err != nil {
		if isToolMissing(err) {
			return nil, ErrUnsupported
		}
		return nil, fmt.Errorf("could not locate gnome-extensions: %w", err)
	}
	installed, err := runCommand(ctx, "list")
	if err != nil {
		if isToolMissing(err) {
			return nil, ErrUnsupported
		}
		return nil, fmt.Errorf("could not list GNOME extensions: %w", err)
	}
	enabled, err := runCommand(ctx, "list", "--enabled")
	if err != nil {
		if isToolMissing(err) {
			return nil, ErrUnsupported
		}
		return nil, fmt.Errorf("could not read enabled GNOME extensions: %w", err)
	}
	states := make(map[string]State)
	for _, extension := range Catalog() {
		states[extension.UUID] = State{
			Installed: slices.Contains(strings.Fields(installed), extension.UUID),
			Enabled:   slices.Contains(strings.Fields(enabled), extension.UUID),
		}
	}
	return states, nil
}

// SetEnabled changes only an allowlisted extension, without privilege escalation.
// The caller reloads state afterward: a successful command is not proof that
// GNOME accepted the change (for example when settings are locked).
func SetEnabled(ctx context.Context, uuid string, enabled bool) error {
	if !slices.ContainsFunc(Catalog(), func(e Extension) bool { return e.UUID == uuid }) {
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
	if _, err := lookPath("gnome-extensions"); err != nil {
		if isToolMissing(err) {
			return ErrUnsupported
		}
		return fmt.Errorf("could not locate gnome-extensions: %w", err)
	}
	out, err := runCommand(ctx, action, uuid)
	if err != nil {
		if isToolMissing(err) {
			return ErrUnsupported
		}
		return fmt.Errorf("could not %s extension: %w: %s", action, err, strings.TrimSpace(out))
	}
	return nil
}
