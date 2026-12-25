package livery

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/projectbluefin/chairlift/internal/config"
	"github.com/projectbluefin/chairlift/internal/dryrun"
)

// panelGroupEnabled reports whether the administrator's configuration shows
// the Livery page's Top Bar Icon section. It is a seam for tests; Load fails
// closed, so an unreadable configuration also suppresses the default.
var panelGroupEnabled = func() bool {
	cfg, _ := config.Load()
	return cfg.IsGroupEnabled("livery_page", "livery_foundation_group")
}

// EnsureGamingPanelDefault puts the image's default mark (DefaultFoundationID:
// the Open Gaming Collective's, or Bazzite's own on Bazzite) on the panel of a
// gaming image that has never been configured, and takes it off again once
// the computer has left the gaming image (see revertPanelDefault).
//
// Load only resolves which foundation the page preselects; panel-enabled
// defaults to false, so without this the mark never reached the panel until
// the user found and flipped the switch. An empty panel-foundation means the
// user has never chosen, and it is written here once the mark lands, so the
// default is applied a single time and a later opt-out stays an opt-out.
//
// It is a no-op when the session has no panel surface or the Custom Command
// Menu extension is absent (the same PanelAvailable gate the Livery page uses,
// so nothing is half-written and retried on every launch), or when the schema
// is not installed. The default is also not applied when the
// configuration disables the Livery page's livery_foundation_group, since the
// user would then have no switch to turn the mark back off.
func EnsureGamingPanelDefault(ctx context.Context) error {
	image := detectImage()
	if !image.IsGaming() {
		return revertPanelDefault(ctx)
	}
	return EnsurePanelDefault(ctx, DefaultFoundationID(image))
}

// EnsurePanelDefault applies an embedded mark only to an unconfigured panel.
// It preserves user selections and opt-outs, and saves the previous extension
// settings so the Livery switch can restore them.
//
// A panel icon that is already set in the user's own settings is left alone,
// whoever set it: on Framework computers the image's login hook writes the
// Framework logo there, and ChairLift's own keys say nothing about it.
func EnsurePanelDefault(ctx context.Context, id string) error {
	if _, ok := Lookup(id); !ok {
		return fmt.Errorf("livery: unknown default panel mark %q", id)
	}
	if !panelGroupEnabled() || !PanelAvailable(ctx) {
		return nil
	}
	values, err := readAll(ctx)
	if err != nil {
		if errors.Is(err, ErrSchemaMissing) {
			return nil
		}
		return err
	}
	if values[KeyPanelID] != "" || parseBool(values[KeyPanelEnabled]) {
		return nil
	}

	icon, mode, ok := CapturePanelOverrides(ctx)
	if !ok {
		return errors.New("livery: reading the current panel icon: dconf is unavailable")
	}
	if icon != "" {
		return nil
	}
	if values[KeySavedPanelIcon] == "" && values[KeySavedPanelMode] == "" {
		if err := SetString(ctx, KeySavedPanelIcon, icon); err != nil {
			return err
		}
		if err := SetString(ctx, KeySavedPanelMode, mode); err != nil {
			return err
		}
	}
	// Recorded before the mark lands, so an interrupted run never leaves an
	// automatic mark that looks like the user's. An installed schema older
	// than this key does not list it; the default still applies there, it
	// only cannot be taken off automatically later.
	if _, declared := values[KeyAutoPanelID]; declared {
		if err := SetString(ctx, KeyAutoPanelID, id); err != nil {
			return err
		}
	}
	if err := Apply(ctx, Panel, Source{Kind: FromCatalog, Value: id}); err != nil {
		return err
	}
	if err := SetBool(ctx, KeyPanelEnabled, true); err != nil {
		return err
	}
	log.Printf("livery: applied the %s default panel mark", id)
	return SetString(ctx, KeyPanelID, id)
}

// revertPanelDefault takes off the mark EnsurePanelDefault applied by itself
// and brings back the icon that was there before it.
//
// Only a recorded mark that is still untouched is reverted. A mark without a
// record may be the user's own choice, and so is one the user has replaced or
// set to rotate; an icon another program has put on the panel since is not
// ChairLift's to reset. In those cases only the record is dropped.
//
// The livery_foundation_group setting is not consulted: with that section
// hidden, the user has no switch to take the mark off themselves.
func revertPanelDefault(ctx context.Context) error {
	if !surfaceSupported(Panel, detectDesktop()) {
		return nil
	}
	values, err := readAll(ctx)
	if err != nil {
		if errors.Is(err, ErrSchemaMissing) {
			return nil
		}
		return err
	}
	id := values[KeyAutoPanelID]
	if id == "" {
		return nil
	}
	shown, err := gsettingsGet(ctx, extensionSchema, extensionIconKey)
	if err != nil {
		// Without the extension there is nothing to restore yet. The record
		// stays, so a later start can still do it.
		return nil
	}

	selected := values[KeyPanelID]
	untouched := (selected == id || selected == "") && !parseBool(values[KeyPanelRotate])
	if !untouched || shown != PanelIconName(id) {
		return SetString(ctx, KeyAutoPanelID, "")
	}

	// The previous icon is restored after ChairLift's switches are cleared,
	// and the record goes last, so a run that stops before the icon is back
	// is retried at the next start.
	if err := SetBool(ctx, KeyPanelEnabled, false); err != nil {
		return err
	}
	if err := SetString(ctx, KeyPanelID, ""); err != nil {
		return err
	}
	restored, err := RevertPanel(ctx, values[KeySavedPanelIcon], values[KeySavedPanelMode])
	if !restored {
		return err
	}
	if !dryrun.Enabled() {
		log.Printf("livery: removed the %s default panel mark after leaving the gaming image", id)
	}
	return errors.Join(err, SetString(ctx, KeyAutoPanelID, ""))
}

// ForgetPanelDefault drops the record of an automatically applied mark. The
// Livery page calls it when the user changes the panel section, because from
// then on whatever the panel shows is the user's choice, the same mark
// included.
func ForgetPanelDefault(ctx context.Context) error {
	values, err := readAll(ctx)
	if err != nil {
		return err
	}
	if values[KeyAutoPanelID] == "" {
		return nil
	}
	return SetString(ctx, KeyAutoPanelID, "")
}
