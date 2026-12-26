package hardware

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/projectbluefin/chairlift/internal/deskenv"
	"github.com/projectbluefin/chairlift/internal/devmenu"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/homebrew"
	"github.com/projectbluefin/chairlift/internal/launcher"
	"github.com/projectbluefin/chairlift/internal/livery"
	"github.com/projectbluefin/chairlift/internal/ublue"
)

const (
	// TapUBlue is the Universal Blue Homebrew tap carrying OEM casks.
	TapUBlue = "ublue-os/tap"

	// CaskROGControlCenter is the ROG Control Center GUI cask.
	CaskROGControlCenter      = "ublue-os/tap/rog-control-center-linux"
	CaskROGControlCenterToken = "rog-control-center-linux"

	// legacyCaskASUSCtlToken is the pre-ADR-0027 daemon cask; only cleaned up, never installed.
	legacyCaskASUSCtlToken = "asusctl-linux"

	// CaskFrameworkTool is the Framework System CLI tool cask.
	CaskFrameworkTool      = "ublue-os/tap/framework-tool"
	CaskFrameworkToolToken = "framework-tool"

	// CaskFrameworkWallpapers is the Framework wallpaper pack cask.
	CaskFrameworkWallpapers      = "ublue-os/tap/framework-wallpapers"
	CaskFrameworkWallpapersToken = "framework-wallpapers"

	// FrameworkDesktopWirePlumberSrc is the image-installed WirePlumber snippet for Framework Desktop.
	FrameworkDesktopWirePlumberSrc = "/usr/share/ublue-os/oem/Framework/51-framework-desktop.conf"

	dconfNaturalScrollPath = "/org/gnome/desktop/peripherals/mouse/natural-scroll"
	dconfTextScalingPath   = "/org/gnome/desktop/interface/text-scaling-factor"

	// dconfPreviousPrefix stores the user's prior value under a chairlift
	// namespace so a toggle can restore it when turned off instead of leaving
	// the key empty.
	dconfPreviousPrefix = "/projectbluefin/chairlift/hardware/previous-"
)

// ASUSState describes the observed ASUS laptop enablement state.
type ASUSState struct {
	CtlInstalled       bool
	GUIInstalled       bool
	LegacyCtlCask      bool
	ServiceUnitPresent bool
	ServiceEnabled     bool
	ServiceActive      bool
	HelperSupported    bool
	BrewAvailable      bool
	InventoryErr       error
	ROGExecutable      string
	MenuIcon           devmenu.MenuIconState
}

// ControlsEnabled reports whether the full ASUS stack (daemon, GUI, and active service) is enabled.
func (s ASUSState) ControlsEnabled() bool {
	return s.CtlInstalled && s.GUIInstalled && s.ServiceActive
}

// Partial reports whether only part of the ASUS stack is present or active.
func (s ASUSState) Partial() bool {
	any := s.CtlInstalled || s.GUIInstalled || s.ServiceActive || s.ServiceEnabled
	return any && !s.ControlsEnabled()
}

// CanEnable reports whether the user can enable ASUS controls on this host.
func (s ASUSState) CanEnable() bool {
	return !s.ControlsEnabled() && s.BrewAvailable && s.HelperSupported
}

// CanDisable reports whether ASUS controls can be disabled from this host.
func (s ASUSState) CanDisable() bool {
	if !s.CtlInstalled && !s.GUIInstalled && !s.ServiceActive && !s.ServiceEnabled && !s.LegacyCtlCask {
		return false
	}
	if (s.ServiceActive || s.ServiceEnabled) && !s.HelperSupported {
		return false
	}
	return true
}

// FrameworkState describes the observed Framework hardware enablement state.
type FrameworkState struct {
	ToolInstalled                 bool
	WallpapersInstalled           bool
	WallpapersLinked              bool
	BrewAvailable                 bool
	InventoryErr                  error
	NaturalScroll                 bool
	NaturalScrollAvailable        bool
	TextScaling125                bool
	TextScalingApplicable         bool
	DesktopAudioProfileInstalled  bool
	DesktopAudioProfileApplicable bool
	MenuIcon                      devmenu.MenuIconState
}

// AnyEnabled reports whether any Framework feature or logo is active.
func (s FrameworkState) AnyEnabled(info Info) bool {
	return s.ToolInstalled || s.WallpapersInstalled ||
		LogoActive(info, s.MenuIcon) ||
		s.DesktopAudioProfileInstalled
}

// MergeASUS merges a newly observed ASUSState with the previous state,
// preserving known package installation flags when InventoryErr is non-nil.
func MergeASUS(prev, next ASUSState) ASUSState {
	if next.InventoryErr != nil {
		next.CtlInstalled, next.GUIInstalled, next.LegacyCtlCask = prev.CtlInstalled, prev.GUIInstalled, prev.LegacyCtlCask
	}
	return next
}

// MergeFramework merges a newly observed FrameworkState with the previous state,
// preserving known package installation flags when InventoryErr is non-nil.
func MergeFramework(prev, next FrameworkState) FrameworkState {
	if next.InventoryErr != nil {
		next.ToolInstalled, next.WallpapersInstalled = prev.ToolInstalled, prev.WallpapersInstalled
	}
	return next
}

// LogoActive reports whether the OEM's top-bar logo (either direct symbolic icon
// or Livery-managed OEM panel mark) is currently active.
func LogoActive(info Info, menu devmenu.MenuIconState) bool {
	if !menu.Available || !info.Supported() {
		return false
	}
	return menu.Current == info.LogoIconName() || menu.Current == livery.PanelIconName(string(info.Vendor))
}

// WizardSelections captures the user's chosen hardware setup tasks in Setup Assistant.
type WizardSelections struct {
	ASUSControls           bool
	OEMLogo                bool
	FrameworkTool          bool
	FrameworkWallpapers    bool
	FrameworkNaturalScroll bool
	FrameworkTextScaling   bool
	FrameworkDesktopAudio  bool
}

type oemDeps struct {
	homeDir              string
	brewPrefix           string
	desktop              deskenv.Desktop
	lookPath             func(string) (string, error)
	stat                 func(string) (os.FileInfo, error)
	readFile             func(string) ([]byte, error)
	command              func(context.Context, string, ...string) (string, error)
	listCasks            func() ([]homebrew.Package, error)
	tap                  func(string) error
	trustCask            func(string) error
	installCask          func(string, bool) error
	uninstallCask        func(string, bool) error
	removeLegacyASUSCask func(string) error
	setASUSService       func(context.Context, bool) error
	asusServiceSupported func() bool
	brewAvailable        func() bool
	readMenuIcon         func(context.Context) (devmenu.MenuIconState, error)
	setOEMMenuIcon       func(context.Context, Info, bool, bool) (bool, error)
	desktopAudioSrc      string
}

func execCommand(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
	return string(out), err
}

func defaultDeps() oemDeps {
	home, _ := os.UserHomeDir()
	brewPrefix := os.Getenv("HOMEBREW_PREFIX")
	if brewPrefix == "" {
		if exe := homebrew.ExecutablePath(); exe != "" {
			brewPrefix = filepath.Dir(filepath.Dir(exe))
		} else {
			brewPrefix = "/home/linuxbrew/.linuxbrew"
		}
	}
	return oemDeps{
		homeDir:    home,
		brewPrefix: brewPrefix,
		desktop:    deskenv.Detect(),
		lookPath:   exec.LookPath,
		stat:       os.Stat,
		readFile:   os.ReadFile,
		command:    execCommand,
		listCasks:  homebrew.ListInstalledCasks,
		tap:        homebrew.Tap,
		trustCask:  homebrew.TrustCask,
		installCask: func(name string, isCask bool) error {
			return homebrew.Install(name, isCask)
		},
		uninstallCask: func(name string, isCask bool) error {
			return homebrew.Uninstall(name, isCask)
		},
		removeLegacyASUSCask: removeLegacyASUSCaskRecord,
		setASUSService:       ublue.SetASUSService,
		asusServiceSupported: ublue.ASUSServiceSupported,
		brewAvailable: func() bool {
			return homebrew.ExecutablePath() != ""
		},
		readMenuIcon:    devmenu.ReadMenuIcon,
		setOEMMenuIcon:  defaultSetOEMMenuLogo,
		desktopAudioSrc: FrameworkDesktopWirePlumberSrc,
	}
}

// defaultSetOEMMenuLogo applies or clears the OEM top-bar icon, cooperating with
// Livery when Livery's schema and extension are available and falling back to
// Custom Command Menu dconf writes otherwise.
func defaultSetOEMMenuLogo(ctx context.Context, info Info, enable, force bool) (bool, error) {
	if !info.Supported() {
		return false, nil
	}
	vendorID := string(info.Vendor)
	iconName := info.LogoIconName()

	if !enable {
		state, err := devmenu.ReadMenuIcon(ctx)
		if err == nil && state.Available && state.Current == livery.PanelIconName(vendorID) {
			if dryrun.Enabled() {
				log.Printf("[DRY-RUN] would revert Livery %s panel mark", vendorID)
				return true, nil
			}
			s, err := livery.Load(ctx)
			if err != nil && !errors.Is(err, livery.ErrSchemaMissing) {
				return false, err
			}
			if _, err := livery.RevertPanel(ctx, s.SavedPanelIcon, s.SavedPanelMode); err != nil {
				return false, err
			}
			if err := livery.SetBool(ctx, livery.KeyPanelEnabled, false); err != nil && !errors.Is(err, livery.ErrSchemaMissing) {
				return false, err
			}
			return true, nil
		}
		return devmenu.SetOEMMenuIcon(ctx, iconName, false, force)
	}

	if !dryrun.Enabled() && livery.PanelAvailable(ctx) {
		s, err := livery.Load(ctx)
		if err != nil && !errors.Is(err, livery.ErrSchemaMissing) {
			return false, err
		}
		if err == nil {
			// A user can replace the logo outside ChairLift, leaving the old
			// restore point behind. Keep it only while our mark is still shown.
			capture := s.SavedPanelIcon == "" && s.SavedPanelMode == ""
			if !capture {
				current, err := devmenu.ReadMenuIcon(ctx)
				if err != nil {
					return false, err
				}
				if !current.Available {
					return false, errors.New("hardware: could not read the current top bar icon")
				}
				capture = !current.OverriddenByLivery
			}
			if capture {
				savedIcon, savedMode, ok := livery.CapturePanelOverrides(ctx)
				if !ok {
					return false, errors.New("hardware: could not read the current top bar icon and mode")
				}
				if err := livery.SetString(ctx, livery.KeySavedPanelIcon, savedIcon); err != nil {
					return false, err
				}
				if err := livery.SetString(ctx, livery.KeySavedPanelMode, savedMode); err != nil {
					// Clear the partial capture so a retry reads both values again.
					return false, errors.Join(err, livery.SetString(ctx, livery.KeySavedPanelIcon, ""))
				}
			}
			if err := livery.Apply(ctx, livery.Panel, livery.Source{Kind: livery.FromCatalog, Value: vendorID}); err != nil {
				return false, err
			}
			_ = livery.SetBool(ctx, livery.KeyPanelEnabled, true)
			_ = livery.SetString(ctx, livery.KeyPanelID, vendorID)
			return true, nil
		}
	}
	return devmenu.SetOEMMenuIcon(ctx, iconName, true, true)
}

// DefaultContext returns a timeout context suitable for OEM state reads.
func DefaultContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

// ObserveASUS inspects ASUS tools, systemd service state, and menu logo without mutating anything.
func ObserveASUS(ctx context.Context) ASUSState {
	return observeASUS(ctx, defaultDeps())
}

func observeASUS(ctx context.Context, d oemDeps) ASUSState {
	state := ASUSState{
		BrewAvailable:   d.brewAvailable(),
		HelperSupported: d.asusServiceSupported() || dryrun.Enabled(),
	}

	if info, err := d.stat("/opt/ublue-asusctl/bin/asusd"); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
		state.CtlInstalled = true
	}

	if state.BrewAvailable {
		if casks, err := d.listCasks(); err == nil {
			for _, c := range casks {
				if c.Name == CaskROGControlCenterToken {
					state.GUIInstalled = true
				}
				if c.Name == legacyCaskASUSCtlToken {
					state.LegacyCtlCask = true
				}
			}
		} else {
			state.InventoryErr = err
			log.Printf("hardware: listing installed casks failed: %v", err)
		}
	}

	if exe := resolveExecutable(d, "rog-control-center"); exe != "" {
		state.ROGExecutable = exe
	}

	if out, err := d.command(ctx, "systemctl", "list-unit-files", "asusd.service"); err == nil && strings.Contains(out, "asusd.service") {
		state.ServiceUnitPresent = true
	}
	if out, err := d.command(ctx, "systemctl", "is-enabled", "asusd.service"); err == nil && strings.TrimSpace(out) == "enabled" {
		state.ServiceEnabled = true
	}
	if out, err := d.command(ctx, "systemctl", "is-active", "asusd.service"); err == nil && strings.TrimSpace(out) == "active" {
		state.ServiceActive = true
	}

	if menuIcon, err := d.readMenuIcon(ctx); err == nil {
		state.MenuIcon = menuIcon
	} else {
		log.Printf("hardware: reading menu icon state failed: %v", err)
	}

	return state
}

// ObserveFramework inspects Framework tools, wallpapers, tweaks, and menu logo without mutating anything.
func ObserveFramework(ctx context.Context, info Info) FrameworkState {
	return observeFramework(ctx, info, defaultDeps())
}

func observeFramework(ctx context.Context, info Info, d oemDeps) FrameworkState {
	state := FrameworkState{
		BrewAvailable:         d.brewAvailable(),
		TextScalingApplicable: info.IsFramework13LegacyScaling(),
	}

	if state.BrewAvailable {
		if casks, err := d.listCasks(); err == nil {
			for _, c := range casks {
				switch c.Name {
				case CaskFrameworkToolToken:
					state.ToolInstalled = true
				case CaskFrameworkWallpapersToken:
					state.WallpapersInstalled = true
				}
			}
		} else {
			state.InventoryErr = err
			log.Printf("hardware: listing installed casks failed: %v", err)
		}
	}

	if d.homeDir != "" {
		bgDir := filepath.Join(d.homeDir, ".local", "share", "backgrounds", "framework")
		if info, err := d.stat(bgDir); err == nil && info.IsDir() {
			state.WallpapersLinked = true
		}
	}

	if d.desktop != deskenv.KDE {
		if _, err := d.lookPath("dconf"); err == nil {
			if out, err := d.command(ctx, "dconf", "read", dconfNaturalScrollPath); err == nil {
				state.NaturalScrollAvailable = true
				state.NaturalScroll = strings.TrimSpace(out) == "true"
			} else {
				log.Printf("hardware: reading natural-scroll failed: %v", err)
			}
			if state.TextScalingApplicable {
				if out, err := d.command(ctx, "dconf", "read", dconfTextScalingPath); err == nil {
					if v, err := strconv.ParseFloat(strings.TrimSpace(out), 64); err == nil {
						state.TextScaling125 = v >= 1.24 && v <= 1.26
					}
				}
			}
		}
	}

	if info.IsFrameworkDesktop() {
		if _, err := d.stat(d.desktopAudioSrc); err == nil {
			state.DesktopAudioProfileApplicable = true
			if d.homeDir != "" {
				dest := filepath.Join(d.homeDir, ".config", "wireplumber", "wireplumber.conf.d", filepath.Base(d.desktopAudioSrc))
				if _, err := d.stat(dest); err == nil {
					state.DesktopAudioProfileInstalled = true
				}
			}
		}
	}

	if menuIcon, err := d.readMenuIcon(ctx); err == nil {
		state.MenuIcon = menuIcon
	} else {
		log.Printf("hardware: reading menu icon state failed: %v", err)
	}

	return state
}

func resolveExecutable(d oemDeps, name string) string {
	if p, err := d.lookPath(name); err == nil && p != "" {
		return p
	}
	if d.brewPrefix != "" {
		candidate := filepath.Join(d.brewPrefix, "bin", name)
		if info, err := d.stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

// EnableASUSControls installs rog-control-center-linux, installs and enables
// the asusctl daemon and services via pkexec chairlift-helper, and leaves the
// top-bar logo to its own switch. Never touches deprecated asusd-user.service.
func EnableASUSControls(ctx context.Context, onProgress func(string)) error {
	return enableASUSControls(ctx, defaultDeps(), onProgress)
}

func enableASUSControls(ctx context.Context, d oemDeps, onProgress func(string)) error {
	report := func(msg string) {
		if onProgress != nil {
			onProgress(msg)
		}
	}

	report("Trusting ublue-os Homebrew tap…")
	if err := d.tap(TapUBlue); err != nil {
		return fmt.Errorf("tapping %s: %w", TapUBlue, err)
	}
	if err := d.trustCask(CaskROGControlCenter); err != nil {
		return fmt.Errorf("trusting %s: %w", CaskROGControlCenter, err)
	}

	state := observeASUS(ctx, d)
	if state.InventoryErr != nil && !dryrun.Enabled() {
		return fmt.Errorf("checking installed ASUS packages: %w", state.InventoryErr)
	}
	if !state.GUIInstalled {
		report("Installing ROG Control Center…")
		if err := d.installCask(CaskROGControlCenter, true); err != nil {
			return fmt.Errorf("installing %s: %w", CaskROGControlCenterToken, err)
		}
	}

	report("Installing and enabling ASUS system services…")
	if err := d.setASUSService(ctx, true); err != nil {
		return err
	}
	return nil
}

// DisableASUSControls stops, disables, and removes the asusd daemon and
// services via pkexec chairlift-helper, uninstalls ROG Control Center, and
// resets the ASUS top-bar logo if it is still active.
func DisableASUSControls(ctx context.Context, onProgress func(string)) error {
	return disableASUSControls(ctx, defaultDeps(), onProgress)
}

func disableASUSControls(ctx context.Context, d oemDeps, onProgress func(string)) error {
	report := func(msg string) {
		if onProgress != nil {
			onProgress(msg)
		}
	}

	state := observeASUS(ctx, d)
	if state.InventoryErr != nil && !dryrun.Enabled() {
		return fmt.Errorf("checking installed ASUS packages: %w", state.InventoryErr)
	}
	if state.ServiceActive || state.ServiceEnabled || state.ServiceUnitPresent || state.CtlInstalled || state.LegacyCtlCask || dryrun.Enabled() {
		report("Stopping and removing ASUS system services…")
		if err := d.setASUSService(ctx, false); err != nil {
			return err
		}
	}

	if state.LegacyCtlCask {
		report("Removing legacy asusctl-linux Homebrew record…")
		removeFn := d.removeLegacyASUSCask
		if removeFn == nil {
			removeFn = removeLegacyASUSCaskRecord
		}
		if err := removeFn(d.brewPrefix); err != nil {
			log.Printf("hardware: legacy %s cask still recorded; remove %s: %v", legacyCaskASUSCtlToken, filepath.Join(d.brewPrefix, "Caskroom", legacyCaskASUSCtlToken), err)
		}
	}

	if state.GUIInstalled || dryrun.Enabled() {
		report("Removing ROG Control Center…")
		if err := d.uninstallCask(CaskROGControlCenterToken, true); err != nil {
			return fmt.Errorf("uninstalling %s: %w", CaskROGControlCenterToken, err)
		}
	}

	if _, err := d.setOEMMenuIcon(ctx, Info{Vendor: VendorASUS}, false, false); err != nil {
		log.Printf("hardware: resetting ASUS menu logo failed: %v", err)
	}
	return nil
}

// SetFrameworkTool installs or removes framework-tool from ublue-os/tap.
func SetFrameworkTool(ctx context.Context, enabled bool) error {
	return setFrameworkTool(ctx, enabled, defaultDeps())
}

func setFrameworkTool(ctx context.Context, enabled bool, d oemDeps) error {
	if !enabled {
		return d.uninstallCask(CaskFrameworkToolToken, true)
	}
	if err := d.tap(TapUBlue); err != nil {
		return fmt.Errorf("tapping %s: %w", TapUBlue, err)
	}
	if err := d.trustCask(CaskFrameworkTool); err != nil {
		return fmt.Errorf("trusting %s: %w", CaskFrameworkTool, err)
	}
	if err := d.installCask(CaskFrameworkTool, true); err != nil {
		return fmt.Errorf("installing %s: %w", CaskFrameworkToolToken, err)
	}
	return nil
}

// SetFrameworkWallpapers installs/links or removes framework-wallpapers.
func SetFrameworkWallpapers(ctx context.Context, enabled bool) error {
	return setFrameworkWallpapers(ctx, enabled, defaultDeps())
}

func setFrameworkWallpapers(_ context.Context, enabled bool, d oemDeps) error {
	if !enabled {
		if err := d.uninstallCask(CaskFrameworkWallpapersToken, true); err != nil {
			return err
		}
		return unlinkFrameworkWallpapers(d.homeDir)
	}
	if err := d.tap(TapUBlue); err != nil {
		return fmt.Errorf("tapping %s: %w", TapUBlue, err)
	}
	if err := d.trustCask(CaskFrameworkWallpapers); err != nil {
		return fmt.Errorf("trusting %s: %w", CaskFrameworkWallpapers, err)
	}
	if err := d.installCask(CaskFrameworkWallpapers, true); err != nil {
		return fmt.Errorf("installing %s: %w", CaskFrameworkWallpapersToken, err)
	}
	if dryrun.Enabled() {
		log.Printf("[DRY-RUN] would link Framework wallpapers into %s", filepath.Join(d.homeDir, ".local", "share"))
		return nil
	}
	return LinkFrameworkWallpapers(d.homeDir, d.brewPrefix)
}

var versionDirPattern = regexp.MustCompile(`^[0-9]`)

// LinkFrameworkWallpapers mirrors 20-oem-brew.sh's multi-user Framework
// wallpaper linking so secondary users and GUI-installed accounts get symlinks
// and home-rewritten GNOME background XML files.
func LinkFrameworkWallpapers(homeDir, brewPrefix string) error {
	if homeDir == "" || brewPrefix == "" {
		return nil
	}
	caskroom := filepath.Join(brewPrefix, "Caskroom", CaskFrameworkWallpapersToken)
	entries, err := os.ReadDir(caskroom)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading %s: %w", caskroom, err)
	}
	var versions []string
	for _, e := range entries {
		if e.IsDir() && versionDirPattern.MatchString(e.Name()) {
			versions = append(versions, e.Name())
		}
	}
	if len(versions) == 0 {
		return nil
	}
	sort.Slice(versions, func(i, j int) bool {
		return compareVersionStrings(versions[i], versions[j]) < 0
	})
	latestDir := filepath.Join(caskroom, versions[len(versions)-1])

	bgDest := filepath.Join(homeDir, ".local", "share", "backgrounds", "framework")
	propsDest := filepath.Join(homeDir, ".local", "share", "gnome-background-properties")
	if err := os.MkdirAll(bgDest, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(propsDest, 0o755); err != nil {
		return err
	}

	if imgs, err := os.ReadDir(filepath.Join(latestDir, "images")); err == nil {
		for _, img := range imgs {
			if img.IsDir() {
				continue
			}
			src := filepath.Join(latestDir, "images", img.Name())
			dst := filepath.Join(bgDest, img.Name())
			if _, err := os.Lstat(dst); err == nil {
				if !isOwnedFrameworkWallpaperSymlink(dst) {
					continue
				}
				if err := os.Remove(dst); err != nil {
					return err
				}
			}
			if err := os.Symlink(src, dst); err != nil {
				return err
			}
		}
	}

	bgRewriteRe := regexp.MustCompile(`/[^<"]*/\.local/share/backgrounds/framework/`)
	// Escape the replacement as XML (it is written into <filename> elements) so
	// a path containing &, < or > does not corrupt the document, and feed it to
	// ReplaceAllLiteralString so a $ in the path (e.g. $HOME) is treated literally
	// rather than as a regex group reference.
	var esc bytes.Buffer
	xml.Escape(&esc, []byte(filepath.ToSlash(bgDest)+"/"))
	replacement := esc.String()
	if props, err := os.ReadDir(filepath.Join(latestDir, "gnome-background-properties")); err == nil {
		for _, prop := range props {
			if prop.IsDir() || !strings.HasSuffix(prop.Name(), ".xml") {
				continue
			}
			src := filepath.Join(latestDir, "gnome-background-properties", prop.Name())
			raw, err := os.ReadFile(src)
			if err != nil {
				return err
			}
			updated := bgRewriteRe.ReplaceAllLiteralString(string(raw), replacement)
			dest := filepath.Join(propsDest, prop.Name())
			tmp := fmt.Sprintf("%s.tmp.%d", dest, os.Getpid())
			if err := os.WriteFile(tmp, []byte(updated), 0o644); err != nil {
				return err
			}
			if err := os.Rename(tmp, dest); err != nil {
				_ = os.Remove(tmp)
				return err
			}
		}
	}
	return nil
}

var bgFilenameRe = regexp.MustCompile(`<filename[^>]*>([^<]+)</filename`)

func referencesExistingFile(xml string) bool {
	for _, m := range bgFilenameRe.FindAllStringSubmatch(xml, -1) {
		if _, err := os.Stat(strings.TrimSpace(m[1])); err == nil {
			return true
		}
	}
	return false
}

func isOwnedFrameworkWallpaperSymlink(path string) bool {
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	return strings.Contains(filepath.ToSlash(target), "/Caskroom/"+CaskFrameworkWallpapersToken+"/")
}

func unlinkFrameworkWallpapers(homeDir string) error {
	if dryrun.Enabled() || homeDir == "" {
		return nil
	}
	bgDir := filepath.Join(homeDir, ".local", "share", "backgrounds", "framework")
	if entries, err := os.ReadDir(bgDir); err == nil {
		for _, e := range entries {
			p := filepath.Join(bgDir, e.Name())
			if isOwnedFrameworkWallpaperSymlink(p) {
				_ = os.Remove(p)
			}
		}
		_ = os.Remove(bgDir)
	}
	propsDir := filepath.Join(homeDir, ".local", "share", "gnome-background-properties")
	if entries, err := os.ReadDir(propsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasPrefix(e.Name(), "framework-") || !strings.HasSuffix(e.Name(), ".xml") {
				continue
			}
			p := filepath.Join(propsDir, e.Name())
			if raw, err := os.ReadFile(p); err == nil {
				s := string(raw)
				owned := strings.Contains(s, "/Caskroom/"+CaskFrameworkWallpapersToken+"/") || strings.Contains(s, "/.local/share/backgrounds/framework/")
				if owned && !referencesExistingFile(s) {
					_ = os.Remove(p)
				}
			}
		}
	}
	return nil
}

// SetFrameworkNaturalScroll toggles GNOME mouse natural-scroll (10-theming.sh).
func SetFrameworkNaturalScroll(ctx context.Context, enabled bool) error {
	return setDconfToggle(ctx, defaultDeps(), dconfNaturalScrollPath, "true", enabled, "natural-scroll")
}

// SetFrameworkTextScaling toggles Framework 13 1.25x text-scaling-factor (10-theming.sh).
func SetFrameworkTextScaling(ctx context.Context, enabled bool) error {
	return setDconfToggle(ctx, defaultDeps(), dconfTextScalingPath, "1.25", enabled, "text-scaling-factor")
}

func setDconfToggle(ctx context.Context, d oemDeps, path, onValue string, enabled bool, label string) error {
	if d.desktop == deskenv.KDE {
		return nil
	}
	if _, err := d.lookPath("dconf"); err != nil {
		return nil
	}
	if dryrun.Enabled() {
		if enabled {
			log.Printf("[DRY-RUN] would write dconf %s = %s", path, onValue)
		} else {
			log.Printf("[DRY-RUN] would reset dconf %s (%s)", path, label)
		}
		return nil
	}
	storagePath := dconfPreviousPrefix + label
	if enabled {
		// Remember the user's current value before overwriting it, so it can be
		// restored when the toggle is turned off again. Ignore a read error: with
		// no session bus dconf prints an error line, which must not be stored as
		// the user's previous value.
		prev, readErr := d.command(ctx, "dconf", "read", path)
		if cur := strings.TrimSpace(prev); readErr == nil && cur != "" && cur != onValue {
			if _, err := d.command(ctx, "dconf", "write", storagePath, cur); err != nil {
				return fmt.Errorf("storing previous %s: %w", label, err)
			}
		} else {
			// Nothing worth remembering: clear any stale saved value so a later
			// disable cannot restore something the user no longer had.
			_, _ = d.command(ctx, "dconf", "reset", storagePath)
		}
		if out, err := d.command(ctx, "dconf", "write", path, onValue); err != nil {
			return fmt.Errorf("writing %s: %w: %s", label, err, strings.TrimSpace(out))
		}
		return nil
	}
	if out, err := d.command(ctx, "dconf", "reset", path); err != nil {
		return fmt.Errorf("resetting %s: %w: %s", label, err, strings.TrimSpace(out))
	}
	// Restore the value the user had before this toggle, if one was saved. Ignore
	// a read error for the same reason as above.
	prev, readErr := d.command(ctx, "dconf", "read", storagePath)
	if cur := strings.TrimSpace(prev); readErr == nil && cur != "" {
		if out, err := d.command(ctx, "dconf", "write", path, cur); err != nil {
			return fmt.Errorf("restoring previous %s: %w: %s", label, err, strings.TrimSpace(out))
		}
	}
	// The saved value has been restored (or was never set): drop it so it cannot
	// be applied again on a later enable/disable cycle.
	_, _ = d.command(ctx, "dconf", "reset", storagePath)
	return nil
}

// SetFrameworkDesktopAudio installs or removes the Framework Desktop WirePlumber profile.
func SetFrameworkDesktopAudio(enabled bool) error {
	return setFrameworkDesktopAudio(enabled, defaultDeps())
}

func setFrameworkDesktopAudio(enabled bool, d oemDeps) error {
	if d.homeDir == "" {
		return errors.New("cannot locate user home directory")
	}
	dest := filepath.Join(d.homeDir, ".config", "wireplumber", "wireplumber.conf.d", filepath.Base(d.desktopAudioSrc))
	if dryrun.Enabled() {
		if enabled {
			log.Printf("[DRY-RUN] would install WirePlumber profile to %s", dest)
		} else {
			log.Printf("[DRY-RUN] would remove WirePlumber profile %s", dest)
		}
		return nil
	}
	if !enabled {
		if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := d.readFile(d.desktopAudioSrc)
	if err != nil {
		return fmt.Errorf("reading %s: %w", d.desktopAudioSrc, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// SetOEMMenuLogo explicitly turns the OEM top-bar logo on or off.
func SetOEMMenuLogo(ctx context.Context, info Info, enabled bool) error {
	_, err := defaultSetOEMMenuLogo(ctx, info, enabled, true)
	return err
}

// LaunchROGControlCenter opens ROG Control Center detached from ChairLift.
func LaunchROGControlCenter(exe string, reportFailure func(error)) error {
	if exe == "" {
		return errors.New("rog-control-center executable not found")
	}
	if dryrun.Enabled() {
		log.Printf("[DRY-RUN] would launch %s", exe)
		return nil
	}
	return launcher.Start(exec.Command(exe), reportFailure)
}

// HasPendingWizardTasks reports whether any staged selection still needs to be applied.
func HasPendingWizardTasks(info Info, asus ASUSState, fw FrameworkState, sel WizardSelections) bool {
	if !info.Supported() {
		return false
	}
	if info.IsASUS() {
		if sel.ASUSControls && !asus.ControlsEnabled() {
			return true
		}
		if sel.OEMLogo && asus.MenuIcon.Available && !LogoActive(info, asus.MenuIcon) {
			return true
		}
		return false
	}
	if info.IsFramework() {
		if sel.FrameworkTool && !fw.ToolInstalled {
			return true
		}
		if sel.FrameworkWallpapers && (!fw.WallpapersInstalled || !fw.WallpapersLinked) {
			return true
		}
		if sel.FrameworkNaturalScroll && fw.NaturalScrollAvailable && !fw.NaturalScroll {
			return true
		}
		if sel.FrameworkTextScaling && fw.TextScalingApplicable && !fw.TextScaling125 {
			return true
		}
		if sel.FrameworkDesktopAudio && fw.DesktopAudioProfileApplicable && !fw.DesktopAudioProfileInstalled {
			return true
		}
		if sel.OEMLogo && fw.MenuIcon.Available && !LogoActive(info, fw.MenuIcon) {
			return true
		}
	}
	return false
}

// ApplyWizardSelections applies the user's staged hardware enablement selections
// when they click Next in Setup Assistant.
func ApplyWizardSelections(ctx context.Context, info Info, asus ASUSState, fw FrameworkState, sel WizardSelections, onProgress func(string)) error {
	return applyWizardSelections(ctx, defaultDeps(), info, asus, fw, sel, onProgress)
}

func applyWizardSelections(ctx context.Context, d oemDeps, info Info, asus ASUSState, fw FrameworkState, sel WizardSelections, onProgress func(string)) error {
	report := func(msg string) {
		if onProgress != nil {
			onProgress(msg)
		}
	}

	if info.IsASUS() {
		if sel.ASUSControls && !asus.ControlsEnabled() {
			if err := enableASUSControls(ctx, d, report); err != nil {
				return err
			}
		}
		if sel.OEMLogo && asus.MenuIcon.Available {
			report("Applying ASUS top-bar logo…")
			if _, err := d.setOEMMenuIcon(ctx, info, true, true); err != nil {
				return err
			}
		}
		return nil
	}

	if info.IsFramework() {
		if sel.FrameworkTool && !fw.ToolInstalled {
			report("Installing Framework System Tool…")
			if err := setFrameworkTool(ctx, true, d); err != nil {
				return err
			}
		}
		if sel.FrameworkWallpapers && (!fw.WallpapersInstalled || !fw.WallpapersLinked) {
			report("Installing Framework Wallpapers…")
			if err := setFrameworkWallpapers(ctx, true, d); err != nil {
				return err
			}
		}
		if sel.FrameworkNaturalScroll && fw.NaturalScrollAvailable && !fw.NaturalScroll {
			report("Applying Natural Scroll…")
			if err := setDconfToggle(ctx, d, dconfNaturalScrollPath, "true", true, "natural-scroll"); err != nil {
				return err
			}
		}
		if sel.FrameworkTextScaling && fw.TextScalingApplicable && !fw.TextScaling125 {
			report("Applying 125% display text scaling…")
			if err := setDconfToggle(ctx, d, dconfTextScalingPath, "1.25", true, "text-scaling-factor"); err != nil {
				return err
			}
		}
		if sel.FrameworkDesktopAudio && fw.DesktopAudioProfileApplicable && !fw.DesktopAudioProfileInstalled {
			report("Installing Framework Desktop audio profile…")
			if err := setFrameworkDesktopAudio(true, d); err != nil {
				return err
			}
		}
		if sel.OEMLogo && fw.MenuIcon.Available {
			report("Applying Framework top-bar logo…")
			if _, err := d.setOEMMenuIcon(ctx, info, true, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func compareVersionStrings(a, b string) int {
	pa := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
	pb := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
		}
		if i < len(pb) {
			sb = pb[i]
		}
		na, errA := strconv.Atoi(sa)
		nb, errB := strconv.Atoi(sb)
		if errA == nil && errB == nil {
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			continue
		}
		if sa != sb {
			if sa < sb {
				return -1
			}
			return 1
		}
	}
	return 0
}

var legacyASUSCaskBinaries = []string{"asusctl", "asusd", "asus-shutdown"}

// removeLegacyASUSCaskRecord removes the pre-ADR-0027 asusctl-linux Caskroom
// directory and any Caskroom-owned bin symlinks directly. Running
// `brew uninstall --cask` (even with --force) executes the cask's
// uninstall_preflight_steps under sudo, which fails without a TTY or askpass.
func removeLegacyASUSCaskRecord(brewPrefix string) error {
	if brewPrefix == "" {
		return nil
	}
	caskroomDir := filepath.Join(brewPrefix, "Caskroom", legacyCaskASUSCtlToken)
	if dryrun.Enabled() {
		log.Printf("[DRY-RUN] would remove legacy %s Homebrew Caskroom record at %s", legacyCaskASUSCtlToken, caskroomDir)
		return nil
	}

	binDir := filepath.Join(brewPrefix, "bin")
	caskroomPrefix := filepath.ToSlash(filepath.Clean(caskroomDir)) + "/"
	for _, binName := range legacyASUSCaskBinaries {
		linkPath := filepath.Join(binDir, binName)
		target, err := os.Readlink(linkPath)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(binDir, target)
		}
		if strings.HasPrefix(filepath.ToSlash(filepath.Clean(target)), caskroomPrefix) {
			if err := os.Remove(linkPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("removing legacy %s symlink %s: %w", legacyCaskASUSCtlToken, linkPath, err)
			}
		}
	}

	info, err := os.Lstat(caskroomDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("checking %s: %w", caskroomDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("refusing to remove non-directory %s", caskroomDir)
	}
	if err := os.RemoveAll(caskroomDir); err != nil {
		return fmt.Errorf("removing %s: %w", caskroomDir, err)
	}
	return nil
}
