package devmenu

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/projectbluefin/chairlift/internal/deskenv"
)

const (
	// MenuIconKey is the Custom Command Menu dconf key controlling the top-bar icon name.
	MenuIconKey = "menuicon-setting"

	// MenuOptionsKey is the Custom Command Menu dconf key controlling icon/text display mode.
	MenuOptionsKey = "menuoptions-setting"

	// LiveryPanelIconPrefix is the icon-name prefix used by ChairLift's Livery panel surface.
	// It must match internal/livery.PanelIconPrefix so OEM logo management never fights Livery.
	LiveryPanelIconPrefix = "chairlift-livery-"
)

var validIconName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// MenuIconState reports the Custom Command Menu top-bar icon state.
type MenuIconState struct {
	Available          bool
	Current            string
	Default            string
	OverriddenByLivery bool
	HasCustomOverride  bool
}

var detectDesktop = deskenv.Detect

// ReadMenuIcon inspects the Custom Command Menu top-bar icon without mutating dconf.
func ReadMenuIcon(ctx context.Context) (MenuIconState, error) {
	if detectDesktop() == deskenv.KDE {
		return MenuIconState{}, nil
	}
	if _, err := lookPath("dconf"); err != nil {
		return MenuIconState{}, nil
	}
	m, err := load(ctx)
	if err != nil {
		return MenuIconState{}, err
	}
	if len(m.entries) == 0 {
		return MenuIconState{}, nil
	}

	curRaw, err := runCommand(ctx, "dconf", "read", DconfPath+MenuIconKey)
	if err != nil {
		return MenuIconState{}, fmt.Errorf("devmenu: reading %s: %w: %s", MenuIconKey, err, strings.TrimSpace(curRaw))
	}
	defRaw, err := runCommand(ctx, "dconf", "read", "-d", DconfPath+MenuIconKey)
	if err != nil {
		return MenuIconState{}, fmt.Errorf("devmenu: reading default %s: %w: %s", MenuIconKey, err, strings.TrimSpace(defRaw))
	}

	current := unquoteDconfString(curRaw)
	def := unquoteDconfString(defRaw)
	overriddenByLivery := strings.HasPrefix(current, LiveryPanelIconPrefix)
	hasCustom := current != "" && current != def && !overriddenByLivery

	return MenuIconState{
		Available:          true,
		Current:            current,
		Default:            def,
		OverriddenByLivery: overriddenByLivery,
		HasCustomOverride:  hasCustom,
	}, nil
}

// SetOEMMenuIcon applies or resets an OEM vendor logo in the Custom Command Menu.
//
// When enabled is true:
//   - If the icon is already set to iconName, it returns false, nil.
//   - If Livery currently owns the panel icon and force is false, it returns false, nil.
//   - If the user set a custom override (different from distro default) and force is false,
//     it returns false, nil so bulk enablement never clobbers a user's manual choice.
//   - Otherwise it writes iconName (or resets via `dconf reset` if iconName matches the distro default).
//
// When enabled is false:
//   - Only resets if Current == iconName, so disabling never disturbs Livery or another custom icon.
func SetOEMMenuIcon(ctx context.Context, iconName string, enabled bool, force bool) (bool, error) {
	if !validIconName.MatchString(iconName) {
		return false, fmt.Errorf("devmenu: invalid icon name %q", iconName)
	}
	state, err := ReadMenuIcon(ctx)
	if err != nil {
		return false, err
	}
	if !state.Available {
		return false, nil
	}

	if enabled {
		if state.Current == iconName {
			return false, nil
		}
		if state.OverriddenByLivery && !force {
			return false, nil
		}
		if state.HasCustomOverride && !force {
			return false, nil
		}
		desired := fmt.Sprintf("'%s'", escapeGVariant(iconName))
		if err := settleKey(ctx, MenuIconKey, desired, state.Default == iconName, "to "+iconName); err != nil {
			return false, err
		}
		return true, nil
	}

	if state.Current != iconName {
		return false, nil
	}
	if err := settleKey(ctx, MenuIconKey, "", true, "reset to default"); err != nil {
		return false, err
	}
	return true, nil
}

func unquoteDconfString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if parsed, rest, err := parseGVariantString(trimmed); err == nil && strings.TrimSpace(rest) == "" {
		return parsed
	}
	return trimmed
}
