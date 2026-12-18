package hardware

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/deskenv"
	"github.com/projectbluefin/chairlift/internal/devmenu"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/homebrew"
	"github.com/projectbluefin/chairlift/internal/livery"
)

func TestObserveASUSReadOnly(t *testing.T) {
	dryrun.Set(false)
	asusdPath := filepath.Join(t.TempDir(), "asusd")
	if err := os.WriteFile(asusdPath, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	asusdInfo, err := os.Stat(asusdPath)
	if err != nil {
		t.Fatal(err)
	}
	d := oemDeps{
		brewAvailable:        func() bool { return true },
		asusServiceSupported: func() bool { return true },
		lookPath:             func(string) (string, error) { return "/home/linuxbrew/.linuxbrew/bin/rog-control-center", nil },
		stat: func(path string) (os.FileInfo, error) {
			if path == "/opt/ublue-asusctl/bin/asusd" {
				return asusdInfo, nil
			}
			return nil, os.ErrNotExist
		},
		listCasks: func() ([]homebrew.Package, error) {
			return []homebrew.Package{
				{Name: CaskROGControlCenterToken},
			}, nil
		},
		command: func(_ context.Context, name string, args ...string) (string, error) {
			if name == "systemctl" && args[0] == "list-unit-files" {
				return "asusd.service enabled\n", nil
			}
			if name == "systemctl" && args[0] == "is-enabled" {
				return "enabled\n", nil
			}
			if name == "systemctl" && args[0] == "is-active" {
				return "active\n", nil
			}
			return "", nil
		},
		readMenuIcon: func(context.Context) (devmenu.MenuIconState, error) {
			return devmenu.MenuIconState{Available: true, Current: "asus-rog-symbolic", Default: "ublue-logo-symbolic"}, nil
		},
	}

	got := observeASUS(context.Background(), d)
	if !got.ControlsEnabled() || got.Partial() {
		t.Fatalf("ControlsEnabled=%v Partial=%v, want true/false (%+v)", got.ControlsEnabled(), got.Partial(), got)
	}
	if got.ROGExecutable != "/home/linuxbrew/.linuxbrew/bin/rog-control-center" {
		t.Fatalf("ROGExecutable = %q", got.ROGExecutable)
	}
}

func TestLogoActiveRecognizesBothDirectAndLiveryIcons(t *testing.T) {
	asus := Info{Vendor: VendorASUS}
	if !LogoActive(asus, devmenu.MenuIconState{Available: true, Current: "asus-rog-symbolic"}) {
		t.Fatal("expected direct asus-rog-symbolic to count as active")
	}
	if !LogoActive(asus, devmenu.MenuIconState{Available: true, Current: livery.PanelIconName("asus")}) {
		t.Fatal("expected Livery chairlift-livery-asus-symbolic to count as active")
	}
	if LogoActive(asus, devmenu.MenuIconState{Available: true, Current: livery.PanelIconName("cncf")}) {
		t.Fatal("unrelated Livery icon must not count as ASUS logo active")
	}
}

func TestEnableAndDisableASUSControls(t *testing.T) {
	dryrun.Set(false)
	var steps []string
	d := oemDeps{
		brewAvailable:        func() bool { return true },
		asusServiceSupported: func() bool { return true },
		lookPath:             func(string) (string, error) { return "", os.ErrNotExist },
		stat:                 func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		listCasks:            func() ([]homebrew.Package, error) { return nil, nil },
		command:              func(context.Context, string, ...string) (string, error) { return "", os.ErrNotExist },
		readMenuIcon: func(context.Context) (devmenu.MenuIconState, error) {
			return devmenu.MenuIconState{Available: true, Default: "ublue-logo-symbolic", Current: "ublue-logo-symbolic"}, nil
		},
		tap: func(name string) error {
			steps = append(steps, "tap:"+name)
			return nil
		},
		trustCask: func(name string) error {
			steps = append(steps, "trust:"+name)
			return nil
		},
		installCask: func(name string, isCask bool) error {
			steps = append(steps, "install:"+name)
			return nil
		},
		setASUSService: func(_ context.Context, enabled bool) error {
			if enabled {
				steps = append(steps, "service:enable")
			} else {
				steps = append(steps, "service:disable")
			}
			return nil
		},
		setOEMMenuIcon: func(_ context.Context, info Info, enabled, force bool) (bool, error) {
			if enabled {
				steps = append(steps, "logo:on:"+info.LogoIconName())
			} else {
				steps = append(steps, "logo:off:"+info.LogoIconName())
			}
			return true, nil
		},
	}

	if err := enableASUSControls(context.Background(), d, nil); err != nil {
		t.Fatalf("enableASUSControls: %v", err)
	}
	wantEnable := []string{
		"tap:ublue-os/tap",
		"trust:ublue-os/tap/rog-control-center-linux",
		"install:ublue-os/tap/rog-control-center-linux",
		"service:enable",
	}
	if !reflect.DeepEqual(steps, wantEnable) {
		t.Fatalf("enable steps = %v, want %v", steps, wantEnable)
	}

	steps = nil
	d.listCasks = func() ([]homebrew.Package, error) {
		return []homebrew.Package{{Name: CaskROGControlCenterToken}}, nil
	}
	d.command = func(_ context.Context, _ string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "is-active" {
			return "active\n", nil
		}
		return "", nil
	}
	d.uninstallCask = func(name string, _ bool) error {
		steps = append(steps, "uninstall:"+name)
		return nil
	}
	if err := disableASUSControls(context.Background(), d, nil); err != nil {
		t.Fatalf("disableASUSControls: %v", err)
	}
	wantDisable := []string{
		"service:disable",
		"uninstall:rog-control-center-linux",
		"logo:off:asus-rog-symbolic",
	}
	if !reflect.DeepEqual(steps, wantDisable) {
		t.Fatalf("disable steps = %v, want %v", steps, wantDisable)
	}
}

func TestLinkFrameworkWallpapersMultiUserRewrite(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home", "alice")
	prefix := filepath.Join(root, "linuxbrew")

	verDir := filepath.Join(prefix, "Caskroom", CaskFrameworkWallpapersToken, "2025-12-14")
	if err := os.MkdirAll(filepath.Join(verDir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(verDir, "gnome-background-properties"), 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(verDir, "images", "framework-dark.png")
	if err := os.WriteFile(imgPath, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	xmlContent := `<wallpaper><filename>/home/bob/.local/share/backgrounds/framework/framework-dark.png</filename></wallpaper>`
	if err := os.WriteFile(filepath.Join(verDir, "gnome-background-properties", "framework-dark.xml"), []byte(xmlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := LinkFrameworkWallpapers(home, prefix); err != nil {
		t.Fatalf("LinkFrameworkWallpapers: %v", err)
	}

	linked, err := os.Readlink(filepath.Join(home, ".local", "share", "backgrounds", "framework", "framework-dark.png"))
	if err != nil || linked != imgPath {
		t.Fatalf("linked wallpaper = %q, %v; want %q", linked, err, imgPath)
	}

	propBytes, err := os.ReadFile(filepath.Join(home, ".local", "share", "gnome-background-properties", "framework-dark.xml"))
	if err != nil {
		t.Fatal(err)
	}
	wantSub := filepath.Join(home, ".local", "share", "backgrounds", "framework", "framework-dark.png")
	if !strings.Contains(string(propBytes), wantSub) || strings.Contains(string(propBytes), "/home/bob/") {
		t.Fatalf("rewritten XML = %s, want path %s", propBytes, wantSub)
	}
}

// TestLinkFrameworkWallpapersRewritesDollarAndAmpersand checks that a HOME path
// containing a regex group reference ($1) and an XML metacharacter (&) is
// written literally and XML-escaped into the background XML.
func TestLinkFrameworkWallpapersRewritesDollarAndAmpersand(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home", "$1&")
	prefix := filepath.Join(root, "linuxbrew")

	verDir := filepath.Join(prefix, "Caskroom", CaskFrameworkWallpapersToken, "2025-12-14")
	if err := os.MkdirAll(filepath.Join(verDir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(verDir, "gnome-background-properties"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "images", "framework-dark.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	xmlContent := `<wallpaper><filename>/home/bob/.local/share/backgrounds/framework/framework-dark.png</filename></wallpaper>`
	if err := os.WriteFile(filepath.Join(verDir, "gnome-background-properties", "framework-dark.xml"), []byte(xmlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := LinkFrameworkWallpapers(home, prefix); err != nil {
		t.Fatalf("LinkFrameworkWallpapers: %v", err)
	}

	propBytes, err := os.ReadFile(filepath.Join(home, ".local", "share", "gnome-background-properties", "framework-dark.xml"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(propBytes)
	wantEscaped := strings.ReplaceAll(filepath.ToSlash(home)+"/", "&", "&amp;")
	if !strings.Contains(got, wantEscaped) {
		t.Fatalf("rewritten XML = %s, want escaped path %q", got, wantEscaped)
	}
	if !strings.Contains(got, "$1") {
		t.Fatalf("rewritten XML dropped the literal $1 from HOME: %s", got)
	}
	if strings.Contains(got, "/home/$1&/") {
		t.Fatalf("rewritten XML left a raw ampersand unescaped: %s", got)
	}
}

func TestSetDconfToggleSavesAndRestoresPreviousValue(t *testing.T) {
	dryrun.Set(false)

	t.Run("enable stores the prior value", func(t *testing.T) {
		var calls []string
		d := oemDeps{
			desktop:  deskenv.GNOME,
			lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
			command: func(_ context.Context, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				if name == "dconf" && len(args) >= 2 && args[0] == "read" {
					return "1.0", nil
				}
				return "", nil
			},
		}
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", true, "text-scaling-factor"); err != nil {
			t.Fatalf("enable: %v", err)
		}
		want := []string{
			"dconf read /org/gnome/desktop/interface/text-scaling-factor",
			"dconf write /projectbluefin/chairlift/hardware/previous-text-scaling-factor 1.0",
			"dconf write /org/gnome/desktop/interface/text-scaling-factor 1.25",
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("enable calls = %v, want %v", calls, want)
		}
	})

	t.Run("disable restores the stored value", func(t *testing.T) {
		var calls []string
		d := oemDeps{
			desktop:  deskenv.GNOME,
			lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
			command: func(_ context.Context, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				if name == "dconf" && len(args) >= 2 && args[0] == "read" && args[1] == dconfPreviousPrefix+"text-scaling-factor" {
					return "1.0", nil
				}
				return "", nil
			},
		}
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", false, "text-scaling-factor"); err != nil {
			t.Fatalf("disable: %v", err)
		}
		want := []string{
			"dconf reset /org/gnome/desktop/interface/text-scaling-factor",
			"dconf read /projectbluefin/chairlift/hardware/previous-text-scaling-factor",
			"dconf write /org/gnome/desktop/interface/text-scaling-factor 1.0",
			"dconf reset /projectbluefin/chairlift/hardware/previous-text-scaling-factor",
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("disable calls = %v, want %v", calls, want)
		}
	})

	t.Run("enable with no prior value does not store one", func(t *testing.T) {
		var calls []string
		d := oemDeps{
			desktop:  deskenv.GNOME,
			lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
			command: func(_ context.Context, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				return "", nil
			},
		}
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", true, "text-scaling-factor"); err != nil {
			t.Fatalf("enable: %v", err)
		}
		want := []string{
			"dconf read /org/gnome/desktop/interface/text-scaling-factor",
			"dconf reset /projectbluefin/chairlift/hardware/previous-text-scaling-factor",
			"dconf write /org/gnome/desktop/interface/text-scaling-factor 1.25",
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("enable calls = %v, want %v", calls, want)
		}
	})

	t.Run("stale saved value is cleared, never rewritten after a user reset", func(t *testing.T) {
		var calls []string
		realPathReads := []string{"1.1", ""} // step1 enable, step3 enable (user reset to default)
		realIdx := 0
		savedReads := []string{"1.1", ""} // step2 disable, step4 disable (cleared after step2)
		savedIdx := 0
		d := oemDeps{
			desktop:  deskenv.GNOME,
			lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
			command: func(_ context.Context, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				if name == "dconf" && len(args) >= 2 && args[0] == "read" {
					if args[1] == dconfTextScalingPath {
						out := realPathReads[realIdx]
						realIdx++
						return out, nil
					}
					out := savedReads[savedIdx]
					savedIdx++
					return out, nil
				}
				return "", nil
			},
		}
		// 1. enable: reads 1.1, saves it.
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", true, "text-scaling-factor"); err != nil {
			t.Fatalf("enable 1: %v", err)
		}
		// 2. disable: restores 1.1, then clears the saved key.
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", false, "text-scaling-factor"); err != nil {
			t.Fatalf("disable 1: %v", err)
		}
		// The user resets text scaling to the default in GNOME Settings. The next
		// enable now reads an empty value.
		// 3. enable: reads empty, saves nothing, clears the (already empty) saved key.
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", true, "text-scaling-factor"); err != nil {
			t.Fatalf("enable 2: %v", err)
		}
		// 4. disable: resets the real key, reads the (now empty) saved key, so no
		// stale value is restored.
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", false, "text-scaling-factor"); err != nil {
			t.Fatalf("disable 2: %v", err)
		}

		// The final action must clear the saved key.
		if got := calls[len(calls)-1]; got != "dconf reset /projectbluefin/chairlift/hardware/previous-text-scaling-factor" {
			t.Fatalf("final call = %q, want the saved key cleared", got)
		}
		// The only legitimate restore of 1.1 is step 2. If the saved key were not
		// cleared after step 2, step 4's disable would rewrite the stale 1.1 — so
		// "1.1" must be written to the real key exactly once.
		stale := 0
		for _, c := range calls {
			if strings.HasPrefix(c, "dconf write /org/gnome/desktop/interface/text-scaling-factor ") && strings.HasSuffix(c, " 1.1") {
				stale++
			}
		}
		if stale != 1 {
			t.Fatalf("expected exactly one (legitimate) restore of 1.1, got %d: %v", stale, calls)
		}
	})

	t.Run("enable ignores a dconf read error and never stores the error text", func(t *testing.T) {
		var calls []string
		d := oemDeps{
			desktop:  deskenv.GNOME,
			lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
			command: func(_ context.Context, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				if name == "dconf" && len(args) >= 2 && args[0] == "read" {
					// No session bus: dconf prints an error line and exits non-zero.
					// The guard at controls.go:774 must keep that text out of the
					// saved previous-value key.
					return "dconf: Failed to connect to session bus\n", errors.New("dconf: failed to connect")
				}
				return "", nil
			},
		}
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", true, "text-scaling-factor"); err != nil {
			t.Fatalf("enable: %v", err)
		}
		want := []string{
			"dconf read /org/gnome/desktop/interface/text-scaling-factor",
			"dconf reset /projectbluefin/chairlift/hardware/previous-text-scaling-factor",
			"dconf write /org/gnome/desktop/interface/text-scaling-factor 1.25",
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("enable calls = %v, want %v", calls, want)
		}
	})

	t.Run("disable ignores a dconf read error for the saved value", func(t *testing.T) {
		var calls []string
		d := oemDeps{
			desktop:  deskenv.GNOME,
			lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
			command: func(_ context.Context, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				if name == "dconf" && len(args) >= 2 && args[0] == "read" && args[1] == dconfPreviousPrefix+"text-scaling-factor" {
					return "dconf: Failed to connect to session bus\n", errors.New("dconf: failed to connect")
				}
				return "", nil
			},
		}
		if err := setDconfToggle(context.Background(), d, dconfTextScalingPath, "1.25", false, "text-scaling-factor"); err != nil {
			t.Fatalf("disable: %v", err)
		}
		want := []string{
			"dconf reset /org/gnome/desktop/interface/text-scaling-factor",
			"dconf read /projectbluefin/chairlift/hardware/previous-text-scaling-factor",
			"dconf reset /projectbluefin/chairlift/hardware/previous-text-scaling-factor",
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("disable calls = %v, want %v", calls, want)
		}
	})
}

func TestApplyWizardSelectionsOnlyInstallsMissingSelectedItems(t *testing.T) {
	dryrun.Set(false)
	info := Classify("Framework", "Framework", "10", "Laptop (13th Gen Intel Core)", "03.05")
	fw := FrameworkState{
		ToolInstalled:          true,
		WallpapersInstalled:    false,
		NaturalScrollAvailable: true,
		NaturalScroll:          false,
		TextScalingApplicable:  true,
		TextScaling125:         false,
		MenuIcon:               devmenu.MenuIconState{Available: true, Current: "ublue-logo-symbolic", Default: "ublue-logo-symbolic"},
	}
	sel := WizardSelections{
		FrameworkTool:          true,
		FrameworkWallpapers:    true,
		FrameworkNaturalScroll: true,
		FrameworkTextScaling:   false,
		OEMLogo:                true,
	}

	if !HasPendingWizardTasks(info, ASUSState{}, fw, sel) {
		t.Fatal("expected pending tasks")
	}

	var actions []string
	d := oemDeps{
		homeDir:    t.TempDir(),
		brewPrefix: t.TempDir(),
		desktop:    deskenv.GNOME,
		lookPath:   func(string) (string, error) { return "/usr/bin/dconf", nil },
		tap:        func(n string) error { actions = append(actions, "tap:"+n); return nil },
		trustCask:  func(n string) error { actions = append(actions, "trust:"+n); return nil },
		installCask: func(n string, _ bool) error {
			actions = append(actions, "install:"+n)
			return nil
		},
		command: func(_ context.Context, name string, args ...string) (string, error) {
			actions = append(actions, name+":"+strings.Join(args, " "))
			return "", nil
		},
		setOEMMenuIcon: func(_ context.Context, info Info, enabled, force bool) (bool, error) {
			actions = append(actions, "logo:"+info.LogoIconName())
			return true, nil
		},
	}

	if err := applyWizardSelections(context.Background(), d, info, ASUSState{}, fw, sel, nil); err != nil {
		t.Fatalf("applyWizardSelections: %v", err)
	}

	want := []string{
		"tap:ublue-os/tap",
		"trust:ublue-os/tap/framework-wallpapers",
		"install:ublue-os/tap/framework-wallpapers",
		"dconf:read /org/gnome/desktop/peripherals/mouse/natural-scroll",
		"dconf:reset /projectbluefin/chairlift/hardware/previous-natural-scroll",
		"dconf:write /org/gnome/desktop/peripherals/mouse/natural-scroll true",
		"logo:framework-logo-symbolic",
	}
	if !reflect.DeepEqual(actions, want) {
		t.Fatalf("wizard actions = %v, want %v", actions, want)
	}
}

func TestASUSInventoryErrorBlocksMutations(t *testing.T) {
	dryrun.Set(false)
	d := oemDeps{
		brewAvailable:        func() bool { return true },
		asusServiceSupported: func() bool { return true },
		lookPath:             func(string) (string, error) { return "", os.ErrNotExist },
		stat:                 func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		listCasks:            func() ([]homebrew.Package, error) { return nil, errors.New("brew failed") },
		command:              func(context.Context, string, ...string) (string, error) { return "", os.ErrNotExist },
		readMenuIcon:         func(context.Context) (devmenu.MenuIconState, error) { return devmenu.MenuIconState{}, nil },
		tap:                  func(string) error { return nil },
		trustCask:            func(string) error { return nil },
	}
	if err := enableASUSControls(context.Background(), d, nil); err == nil {
		t.Fatal("expected enableASUSControls to fail on inventory error")
	}
	if err := disableASUSControls(context.Background(), d, nil); err == nil {
		t.Fatal("expected disableASUSControls to fail on inventory error")
	}
}

func TestUnlinkFrameworkWallpapersPreservesUserFiles(t *testing.T) {
	dryrun.Set(false)
	home := t.TempDir()
	bgDir := filepath.Join(home, ".local", "share", "backgrounds", "framework")
	propsDir := filepath.Join(home, ".local", "share", "gnome-background-properties")
	if err := os.MkdirAll(bgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(propsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ownedLink := filepath.Join(bgDir, "fw-owned.png")
	if err := os.Symlink("/home/linuxbrew/.linuxbrew/Caskroom/framework-wallpapers/1.0/images/fw-owned.png", ownedLink); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(bgDir, "user-photo.png")
	if err := os.WriteFile(userFile, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	ownedXML := filepath.Join(propsDir, "framework-wallpapers.xml")
	if err := os.WriteFile(ownedXML, []byte("<wallpaper><filename>"+bgDir+"/fw-owned.png</filename></wallpaper>"), 0o644); err != nil {
		t.Fatal(err)
	}
	userXML := filepath.Join(propsDir, "framework-custom.xml")
	if err := os.WriteFile(userXML, []byte("<wallpaper><filename>"+userFile+"</filename></wallpaper>"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := unlinkFrameworkWallpapers(home); err != nil {
		t.Fatalf("unlinkFrameworkWallpapers: %v", err)
	}
	if _, err := os.Lstat(ownedLink); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected owned symlink removed, stat err = %v", err)
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatalf("expected user file preserved, stat err = %v", err)
	}
	if _, err := os.Stat(ownedXML); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected owned XML removed, stat err = %v", err)
	}
	if _, err := os.Stat(userXML); err != nil {
		t.Fatalf("expected user XML preserved, stat err = %v", err)
	}
}

func TestMergeStatesPreservesPackagesOnInventoryErr(t *testing.T) {
	prevASUS := ASUSState{CtlInstalled: true, GUIInstalled: true, ServiceActive: false}
	errInv := errors.New("brew failed")

	mergedASUS := MergeASUS(prevASUS, ASUSState{InventoryErr: errInv, ServiceActive: true})
	if !mergedASUS.CtlInstalled || !mergedASUS.GUIInstalled || !mergedASUS.ServiceActive || mergedASUS.InventoryErr == nil {
		t.Fatalf("MergeASUS with InventoryErr = %+v", mergedASUS)
	}

	clearedASUS := MergeASUS(prevASUS, ASUSState{ServiceActive: true})
	if clearedASUS.CtlInstalled || clearedASUS.GUIInstalled || !clearedASUS.ServiceActive {
		t.Fatalf("MergeASUS without InventoryErr = %+v", clearedASUS)
	}

	prevFW := FrameworkState{ToolInstalled: true, WallpapersInstalled: true}
	mergedFW := MergeFramework(prevFW, FrameworkState{InventoryErr: errInv, NaturalScroll: true})
	if !mergedFW.ToolInstalled || !mergedFW.WallpapersInstalled || !mergedFW.NaturalScroll || mergedFW.InventoryErr == nil {
		t.Fatalf("MergeFramework with InventoryErr = %+v", mergedFW)
	}

	clearedFW := MergeFramework(prevFW, FrameworkState{NaturalScroll: true})
	if clearedFW.ToolInstalled || clearedFW.WallpapersInstalled || !clearedFW.NaturalScroll {
		t.Fatalf("MergeFramework without InventoryErr = %+v", clearedFW)
	}
}

func TestDisableASUSControlsRemovesLegacyASUSCaskRecord(t *testing.T) {
	dryrun.Set(false)
	brewPrefix := t.TempDir()
	caskVerDir := filepath.Join(brewPrefix, "Caskroom", legacyCaskASUSCtlToken, "6.5.0,4", "asusctl", "usr", "bin")
	if err := os.MkdirAll(caskVerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, binName := range legacyASUSCaskBinaries {
		if err := os.WriteFile(filepath.Join(caskVerDir, binName), []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	metaDir := filepath.Join(brewPrefix, "Caskroom", legacyCaskASUSCtlToken, ".metadata", "6.5.0,4", "20260101", "Casks")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "asusctl-linux.rb"), []byte("cask 'asusctl-linux'"), 0o644); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(brewPrefix, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../Caskroom/asusctl-linux/6.5.0,4/asusctl/usr/bin/asusctl", filepath.Join(binDir, "asusctl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(caskVerDir, "asusd"), filepath.Join(binDir, "asusd")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/local/bin/other", filepath.Join(binDir, "asus-shutdown")); err != nil {
		t.Fatal(err)
	}

	var steps []string
	d := oemDeps{
		brewPrefix:           brewPrefix,
		brewAvailable:        func() bool { return true },
		asusServiceSupported: func() bool { return true },
		lookPath:             func(string) (string, error) { return "", os.ErrNotExist },
		stat:                 func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		listCasks: func() ([]homebrew.Package, error) {
			return []homebrew.Package{{Name: legacyCaskASUSCtlToken}}, nil
		},
		command: func(context.Context, string, ...string) (string, error) { return "", os.ErrNotExist },
		readMenuIcon: func(context.Context) (devmenu.MenuIconState, error) {
			return devmenu.MenuIconState{Available: true, Default: "ublue-logo-symbolic", Current: "ublue-logo-symbolic"}, nil
		},
		uninstallCask: func(name string, _ bool) error {
			steps = append(steps, "uninstall:"+name)
			return nil
		},
		setASUSService: func(_ context.Context, enabled bool) error {
			if enabled {
				steps = append(steps, "service:enable")
			} else {
				steps = append(steps, "service:disable")
			}
			return nil
		},
		setOEMMenuIcon: func(_ context.Context, info Info, enabled, _ bool) (bool, error) {
			steps = append(steps, "logo:off:"+info.LogoIconName())
			return true, nil
		},
	}

	observed := observeASUS(context.Background(), d)
	if !observed.LegacyCtlCask {
		t.Fatalf("expected LegacyCtlCask=true, got %+v", observed)
	}
	if !observed.CanDisable() {
		t.Fatalf("expected CanDisable()=true when LegacyCtlCask=true, got %+v", observed)
	}

	if err := disableASUSControls(context.Background(), d, nil); err != nil {
		t.Fatalf("disableASUSControls: %v", err)
	}

	wantSteps := []string{
		"service:disable",
		"logo:off:asus-rog-symbolic",
	}
	if !reflect.DeepEqual(steps, wantSteps) {
		t.Fatalf("disable steps = %v, want %v", steps, wantSteps)
	}

	if _, err := os.Lstat(filepath.Join(brewPrefix, "Caskroom", legacyCaskASUSCtlToken)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected Caskroom/asusctl-linux removed, lstat err = %v", err)
	}
	for _, removed := range []string{"asusctl", "asusd"} {
		if _, err := os.Lstat(filepath.Join(binDir, removed)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected symlink %s removed, lstat err = %v", removed, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(binDir, "asus-shutdown")); err != nil || target != "/usr/local/bin/other" {
		t.Fatalf("expected unrelated bin/asus-shutdown preserved, readlink = (%q, %v)", target, err)
	}
}

func TestDisableASUSControlsLegacyCaskRemovalFailureIsNonFatal(t *testing.T) {
	dryrun.Set(false)
	brewPrefix := t.TempDir()
	realTarget := filepath.Join(t.TempDir(), "keep-me")
	if err := os.MkdirAll(realTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realTarget, "marker"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	caskroomParent := filepath.Join(brewPrefix, "Caskroom")
	if err := os.MkdirAll(caskroomParent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, filepath.Join(caskroomParent, legacyCaskASUSCtlToken)); err != nil {
		t.Fatal(err)
	}

	if err := removeLegacyASUSCaskRecord(brewPrefix); err == nil {
		t.Fatal("expected removeLegacyASUSCaskRecord to refuse removing a symlinked Caskroom directory")
	}
	if _, err := os.Stat(filepath.Join(realTarget, "marker")); err != nil {
		t.Fatalf("expected symlink target contents preserved, stat err = %v", err)
	}

	d := oemDeps{
		brewPrefix:           brewPrefix,
		brewAvailable:        func() bool { return true },
		asusServiceSupported: func() bool { return true },
		lookPath:             func(string) (string, error) { return "", os.ErrNotExist },
		stat:                 func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		listCasks: func() ([]homebrew.Package, error) {
			return []homebrew.Package{{Name: legacyCaskASUSCtlToken}}, nil
		},
		command: func(context.Context, string, ...string) (string, error) { return "", os.ErrNotExist },
		readMenuIcon: func(context.Context) (devmenu.MenuIconState, error) {
			return devmenu.MenuIconState{Available: true, Default: "ublue-logo-symbolic", Current: "ublue-logo-symbolic"}, nil
		},
		removeLegacyASUSCask: func(string) error {
			return errors.New("permission denied")
		},
		setASUSService: func(context.Context, bool) error { return nil },
		setOEMMenuIcon: func(context.Context, Info, bool, bool) (bool, error) { return true, nil },
	}
	if err := disableASUSControls(context.Background(), d, nil); err != nil {
		t.Fatalf("expected disableASUSControls to succeed when legacy cask cleanup fails, got %v", err)
	}
}
