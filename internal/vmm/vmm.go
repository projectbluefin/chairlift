// Package vmm provisions Virtual Machine Manager (VMM), its QEMU Flatpak
// extension, and its default libvirt connections inside the Flatpak sandbox.
package vmm

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/flatpak"
)

const (
	// AppID is the Flathub application ID for Virtual Machine Manager.
	AppID = "org.virt_manager.virt-manager"
	// QEMUAddonID is the Flatpak runtime extension that supplies QEMU for the
	// user session libvirt daemon inside VMM's sandbox.
	QEMUAddonID = "org.virt_manager.virt_manager.Extension.Qemu"
	// DefaultRemote is the remote used when VMM is not yet installed.
	DefaultRemote = "flathub"
	// ConnectionsSchema is the GSettings schema VMM reads inside its sandbox.
	ConnectionsSchema = "org.virt-manager.virt-manager.connections"
	// SystemURI is the system libvirt connection URI.
	SystemURI = "qemu:///system"
	// SessionURI is the user-session libvirt connection URI.
	SessionURI = "qemu:///session"
	// SetupTimeout bounds the VMM Flatpak + add-on + settings provisioning.
	SetupTimeout = 30 * time.Minute
)

type deps struct {
	dryRun            bool
	listUserApps      func() ([]flatpak.Application, error)
	listSystemApps    func() ([]flatpak.Application, error)
	appRefAndOrigin   func(appID string, user bool) (ref, origin string, err error)
	refInstalled      func(ctx context.Context, appID, arch, branch string, user bool) (bool, error)
	installFromRemote func(appID, remote string, user bool) error
	runCommand        func(ctx context.Context, appID, command string, user bool, args ...string) (string, error)
}

func defaultDeps() deps {
	return deps{
		dryRun:            dryrun.Enabled(),
		listUserApps:      flatpak.ListUserApplications,
		listSystemApps:    flatpak.ListSystemApplications,
		appRefAndOrigin:   flatpak.AppRefAndOrigin,
		refInstalled:      flatpak.RefInstalled,
		installFromRemote: flatpak.InstallFromRemote,
		runCommand:        flatpak.RunCommand,
	}
}

// ParseGVariantStringList parses a GSettings string-list output such as
// `@as []`, `[]`, or `['qemu:///system', 'qemu:///session']`.
func ParseGVariantStringList(text string) ([]string, error) {
	s := strings.TrimSpace(text)
	s = strings.TrimPrefix(s, "@as ")
	s = strings.TrimSpace(s)
	if s == "[]" {
		return nil, nil
	}
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil, fmt.Errorf("unexpected GVariant string list: %q", text)
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil, nil
	}

	var items []string
	i := 0
	for i < len(inner) {
		for i < len(inner) && (inner[i] == ' ' || inner[i] == '\t' || inner[i] == '\n') {
			i++
		}
		if i >= len(inner) {
			break
		}
		if inner[i] != '\'' {
			return nil, fmt.Errorf("unexpected GVariant string list: %q", text)
		}
		i++
		var buf strings.Builder
		closed := false
		for i < len(inner) {
			ch := inner[i]
			if ch == '\\' {
				if i+1 >= len(inner) {
					return nil, fmt.Errorf("unterminated escape in GVariant string list: %q", text)
				}
				buf.WriteByte(inner[i+1])
				i += 2
				continue
			}
			if ch == '\'' {
				closed = true
				i++
				break
			}
			buf.WriteByte(ch)
			i++
		}
		if !closed {
			return nil, fmt.Errorf("unterminated string in GVariant string list: %q", text)
		}
		items = append(items, buf.String())

		for i < len(inner) && (inner[i] == ' ' || inner[i] == '\t' || inner[i] == '\n') {
			i++
		}
		if i < len(inner) {
			if inner[i] != ',' {
				return nil, fmt.Errorf("expected comma in GVariant string list: %q", text)
			}
			i++
		}
	}
	return items, nil
}

// FormatGVariantStringList formats items as a GVariant string list literal.
func FormatGVariantStringList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		escaped := strings.ReplaceAll(item, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		quoted[i] = "'" + escaped + "'"
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// Provision installs Virtual Machine Manager (system scope if absent), installs
// its matching QEMU Flatpak extension, and populates default connections when
// the user's VMM connection list is empty.
func Provision(ctx context.Context) error {
	return provisionWith(ctx, defaultDeps())
}

func hasID(apps []flatpak.Application, id string) bool {
	for _, app := range apps {
		if app.ApplicationID == id {
			return true
		}
	}
	return false
}

func provisionWith(ctx context.Context, d deps) error {
	if d.dryRun {
		log.Printf("[DRY-RUN] Would set up Virtual Machine Manager, its QEMU add-on, and default connections")
		return nil
	}

	userApps, err := d.listUserApps()
	if err != nil {
		return fmt.Errorf("listing user flatpaks: %w", err)
	}
	// An existing user-scope copy wins over a system one: its settings and
	// sandbox belong to this account, and installing a system copy beside it
	// would leave two applications that disagree.
	userScope := hasID(userApps, AppID)

	if !userScope {
		sysApps, err := d.listSystemApps()
		if err != nil {
			return fmt.Errorf("listing system flatpaks: %w", err)
		}
		if !hasID(sysApps, AppID) {
			if err := d.installFromRemote(AppID, DefaultRemote, false); err != nil {
				return fmt.Errorf("installing %s: %w", AppID, err)
			}
		}
	}

	ref, origin, err := d.appRefAndOrigin(AppID, userScope)
	if err != nil {
		return fmt.Errorf("inspecting %s: %w", AppID, err)
	}
	parts := strings.Split(ref, "/")
	if len(parts) != 4 || parts[0] != "app" || parts[1] != AppID || parts[2] == "" || parts[3] == "" || origin == "" {
		return fmt.Errorf("could not identify installed Virtual Machine Manager (ref=%q, origin=%q)", ref, origin)
	}

	// The add-on must match the application's architecture and branch: a QEMU
	// extension from another branch or architecture shares its ID but is not
	// the runtime this VMM build will use.
	addonRef := fmt.Sprintf("runtime/%s/%s/%s", QEMUAddonID, parts[2], parts[3])
	installed, err := d.refInstalled(ctx, QEMUAddonID, parts[2], parts[3], userScope)
	if err != nil {
		return fmt.Errorf("listing installed runtimes: %w", err)
	}
	if !installed {
		if err := d.installFromRemote(addonRef, origin, userScope); err != nil {
			return fmt.Errorf("installing %s: %w", QEMUAddonID, err)
		}
	}

	existingOut, err := d.runCommand(ctx, AppID, "gsettings", userScope, "get", ConnectionsSchema, "uris")
	if err != nil {
		return fmt.Errorf("reading VMM connections: %w", err)
	}
	existing, err := ParseGVariantStringList(existingOut)
	if err != nil {
		return fmt.Errorf("parsing VMM connections: %w", err)
	}
	if len(existing) > 0 {
		log.Printf("[vmm] Virtual Machine Manager already has connections (%v); leaving unchanged", existing)
		return nil
	}

	uris := []string{SystemURI, SessionURI}
	autoconnect := []string{SystemURI}

	if _, err := d.runCommand(ctx, AppID, "gsettings", userScope, "set", ConnectionsSchema, "uris", FormatGVariantStringList(uris)); err != nil {
		return fmt.Errorf("setting VMM uris: %w", err)
	}
	if _, err := d.runCommand(ctx, AppID, "gsettings", userScope, "set", ConnectionsSchema, "autoconnect", FormatGVariantStringList(autoconnect)); err != nil {
		return fmt.Errorf("setting VMM autoconnect: %w", err)
	}

	gotURIsOut, err := d.runCommand(ctx, AppID, "gsettings", userScope, "get", ConnectionsSchema, "uris")
	if err != nil {
		return fmt.Errorf("verifying VMM uris: %w", err)
	}
	gotURIs, err := ParseGVariantStringList(gotURIsOut)
	if err != nil {
		return fmt.Errorf("verifying VMM uris: %w", err)
	}

	gotAutoOut, err := d.runCommand(ctx, AppID, "gsettings", userScope, "get", ConnectionsSchema, "autoconnect")
	if err != nil {
		return fmt.Errorf("verifying VMM autoconnect: %w", err)
	}
	gotAuto, err := ParseGVariantStringList(gotAutoOut)
	if err != nil {
		return fmt.Errorf("verifying VMM autoconnect: %w", err)
	}

	if !slices.Equal(gotURIs, uris) || !slices.Equal(gotAuto, autoconnect) {
		return fmt.Errorf("persisting Virtual Machine Manager connections failed (uris=%v, autoconnect=%v)", gotURIs, gotAuto)
	}
	return nil
}
