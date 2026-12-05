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
)

func frameworkLaptopInfo() Info {
	return Classify("Framework", "Framework", "10", "Laptop (13th Gen Intel Core)", "03.05")
}

func frameworkDesktopInfo() Info {
	return Classify("Framework", "Framework", "3", "Framework Desktop", "03.01")
}

// frameworkObserveDeps returns read-only deps for observeFramework. dconf
// answers come from values; a missing key makes the read fail.
func frameworkObserveDeps(t *testing.T, home string, values map[string]string) (oemDeps, *[]string) {
	t.Helper()
	var calls []string
	d := oemDeps{
		homeDir:       home,
		desktop:       deskenv.GNOME,
		brewAvailable: func() bool { return true },
		listCasks: func() ([]homebrew.Package, error) {
			return []homebrew.Package{{Name: CaskFrameworkToolToken}, {Name: CaskFrameworkWallpapersToken}}, nil
		},
		stat:     os.Stat,
		lookPath: func(string) (string, error) { return "/usr/bin/dconf", nil },
		command: func(_ context.Context, name string, args ...string) (string, error) {
			calls = append(calls, strings.Join(append([]string{name}, args...), " "))
			if name == "dconf" && len(args) == 2 && args[0] == "read" {
				if v, ok := values[args[1]]; ok {
					return v, nil
				}
			}
			return "", errors.New("unexpected command")
		},
		readMenuIcon: func(context.Context) (devmenu.MenuIconState, error) {
			return devmenu.MenuIconState{Available: true, Current: "framework-logo-symbolic", Default: "ublue-logo-symbolic"}, nil
		},
	}
	return d, &calls
}

func TestObserveFrameworkLaptopReportsInstalledToolsAndTweaks(t *testing.T) {
	dryrun.Set(false)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".local", "share", "backgrounds", "framework"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, _ := frameworkObserveDeps(t, home, map[string]string{
		dconfNaturalScrollPath: "true\n",
		dconfTextScalingPath:   "1.25\n",
	})

	got := observeFramework(context.Background(), frameworkLaptopInfo(), d)

	if !got.BrewAvailable || !got.ToolInstalled || !got.WallpapersInstalled || !got.WallpapersLinked {
		t.Fatalf("brew/tool/wallpapers not detected: %+v", got)
	}
	if got.InventoryErr != nil {
		t.Fatalf("InventoryErr = %v, want nil", got.InventoryErr)
	}
	if !got.NaturalScrollAvailable || !got.NaturalScroll {
		t.Fatalf("natural scroll = available %v on %v, want true/true", got.NaturalScrollAvailable, got.NaturalScroll)
	}
	if !got.TextScalingApplicable || !got.TextScaling125 {
		t.Fatalf("text scaling = applicable %v on %v, want true/true", got.TextScalingApplicable, got.TextScaling125)
	}
	if got.DesktopAudioProfileApplicable || got.DesktopAudioProfileInstalled {
		t.Fatalf("a laptop must not offer the Desktop audio profile: %+v", got)
	}
	if !got.MenuIcon.Available || got.MenuIcon.Current != "framework-logo-symbolic" {
		t.Fatalf("MenuIcon = %+v", got.MenuIcon)
	}
}

func TestObserveFrameworkTreatsOtherDconfValuesAsOff(t *testing.T) {
	dryrun.Set(false)
	d, _ := frameworkObserveDeps(t, t.TempDir(), map[string]string{
		dconfNaturalScrollPath: "false\n",
		dconfTextScalingPath:   "1.0\n",
	})

	got := observeFramework(context.Background(), frameworkLaptopInfo(), d)

	if !got.NaturalScrollAvailable || got.NaturalScroll {
		t.Fatalf("natural scroll = available %v on %v, want true/false", got.NaturalScrollAvailable, got.NaturalScroll)
	}
	if got.TextScaling125 {
		t.Fatal("text scaling 1.0 reported as 125%")
	}
	if got.WallpapersLinked {
		t.Fatal("WallpapersLinked = true with no backgrounds folder")
	}
}

func TestObserveFrameworkNaturalScrollReadFailureHidesSwitch(t *testing.T) {
	dryrun.Set(false)
	d, _ := frameworkObserveDeps(t, t.TempDir(), map[string]string{})

	got := observeFramework(context.Background(), frameworkLaptopInfo(), d)

	if got.NaturalScrollAvailable || got.NaturalScroll {
		t.Fatalf("natural scroll = available %v on %v after read failure, want false/false", got.NaturalScrollAvailable, got.NaturalScroll)
	}
	if got.TextScaling125 {
		t.Fatal("text scaling reported on after read failure")
	}
}

func TestObserveFrameworkSkipsDconfOnKDE(t *testing.T) {
	dryrun.Set(false)
	d, calls := frameworkObserveDeps(t, t.TempDir(), map[string]string{
		dconfNaturalScrollPath: "true\n",
		dconfTextScalingPath:   "1.25\n",
	})
	d.desktop = deskenv.KDE

	got := observeFramework(context.Background(), frameworkLaptopInfo(), d)

	if len(*calls) != 0 {
		t.Fatalf("KDE ran commands %v, want none", *calls)
	}
	if got.NaturalScrollAvailable || got.NaturalScroll || got.TextScaling125 {
		t.Fatalf("GNOME tweaks reported on KDE: %+v", got)
	}
}

func TestObserveFrameworkInventoryErrorLeavesPackagesUnknown(t *testing.T) {
	dryrun.Set(false)
	d, _ := frameworkObserveDeps(t, t.TempDir(), nil)
	d.listCasks = func() ([]homebrew.Package, error) { return nil, errors.New("brew failed") }

	got := observeFramework(context.Background(), frameworkLaptopInfo(), d)

	if got.InventoryErr == nil {
		t.Fatal("InventoryErr = nil, want the listing error")
	}
	if got.ToolInstalled || got.WallpapersInstalled {
		t.Fatalf("packages reported installed after inventory error: %+v", got)
	}
}

func TestObserveFrameworkDesktopAudioProfile(t *testing.T) {
	dryrun.Set(false)
	src := filepath.Join(t.TempDir(), "99-framework-desktop.conf")
	if err := os.WriteFile(src, []byte("profile"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("applicable but not installed", func(t *testing.T) {
		d, calls := frameworkObserveDeps(t, t.TempDir(), map[string]string{dconfNaturalScrollPath: "false"})
		d.desktopAudioSrc = src
		got := observeFramework(context.Background(), frameworkDesktopInfo(), d)
		if !got.DesktopAudioProfileApplicable || got.DesktopAudioProfileInstalled {
			t.Fatalf("audio = applicable %v installed %v, want true/false", got.DesktopAudioProfileApplicable, got.DesktopAudioProfileInstalled)
		}
		if got.TextScalingApplicable {
			t.Fatal("text scaling offered on Framework Desktop")
		}
		for _, c := range *calls {
			if strings.Contains(c, dconfTextScalingPath) {
				t.Fatalf("read text scaling on Framework Desktop: %v", *calls)
			}
		}
	})

	t.Run("installed in the user's WirePlumber folder", func(t *testing.T) {
		home := t.TempDir()
		destDir := filepath.Join(home, ".config", "wireplumber", "wireplumber.conf.d")
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destDir, filepath.Base(src)), []byte("profile"), 0o644); err != nil {
			t.Fatal(err)
		}
		d, _ := frameworkObserveDeps(t, home, map[string]string{dconfNaturalScrollPath: "false"})
		d.desktopAudioSrc = src
		got := observeFramework(context.Background(), frameworkDesktopInfo(), d)
		if !got.DesktopAudioProfileApplicable || !got.DesktopAudioProfileInstalled {
			t.Fatalf("audio = applicable %v installed %v, want true/true", got.DesktopAudioProfileApplicable, got.DesktopAudioProfileInstalled)
		}
		if !got.AnyEnabled(frameworkDesktopInfo()) {
			t.Fatal("AnyEnabled = false with the audio profile installed")
		}
	})

	t.Run("source missing from the image", func(t *testing.T) {
		d, _ := frameworkObserveDeps(t, t.TempDir(), map[string]string{dconfNaturalScrollPath: "false"})
		d.desktopAudioSrc = filepath.Join(t.TempDir(), "missing.conf")
		got := observeFramework(context.Background(), frameworkDesktopInfo(), d)
		if got.DesktopAudioProfileApplicable {
			t.Fatal("audio profile offered without its source file")
		}
	})
}

func TestSetFrameworkToolInstallOrderAndRemoval(t *testing.T) {
	dryrun.Set(false)
	var actions []string
	d := oemDeps{
		tap:       func(n string) error { actions = append(actions, "tap:"+n); return nil },
		trustCask: func(n string) error { actions = append(actions, "trust:"+n); return nil },
		installCask: func(n string, askpass bool) error {
			if !askpass {
				t.Errorf("install %s without the password prompt", n)
			}
			actions = append(actions, "install:"+n)
			return nil
		},
		uninstallCask: func(n string, askpass bool) error {
			if !askpass {
				t.Errorf("uninstall %s without the password prompt", n)
			}
			actions = append(actions, "uninstall:"+n)
			return nil
		},
	}

	if err := setFrameworkTool(context.Background(), true, d); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := setFrameworkTool(context.Background(), false, d); err != nil {
		t.Fatalf("disable: %v", err)
	}
	want := []string{
		"tap:" + TapUBlue,
		"trust:" + CaskFrameworkTool,
		"install:" + CaskFrameworkTool,
		"uninstall:" + CaskFrameworkToolToken,
	}
	if !reflect.DeepEqual(actions, want) {
		t.Fatalf("actions = %v, want %v", actions, want)
	}
}

func TestSetFrameworkToolStopsWhenTrustFails(t *testing.T) {
	dryrun.Set(false)
	installed := false
	d := oemDeps{
		tap:         func(string) error { return nil },
		trustCask:   func(string) error { return errors.New("denied") },
		installCask: func(string, bool) error { installed = true; return nil },
	}
	err := setFrameworkTool(context.Background(), true, d)
	if err == nil || !strings.Contains(err.Error(), "trusting "+CaskFrameworkTool) {
		t.Fatalf("err = %v, want trusting error", err)
	}
	if installed {
		t.Fatal("installed the cask after trust failed")
	}
}

func TestSetFrameworkWallpapersDisable(t *testing.T) {
	dryrun.Set(false)

	t.Run("uninstall failure keeps the user's links", func(t *testing.T) {
		home := t.TempDir()
		bgDir := filepath.Join(home, ".local", "share", "backgrounds", "framework")
		if err := os.MkdirAll(bgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(bgDir, "a.png")
		if err := os.Symlink("/home/linuxbrew/.linuxbrew/Caskroom/framework-wallpapers/1.0/a.png", link); err != nil {
			t.Fatal(err)
		}
		d := oemDeps{
			homeDir:       home,
			uninstallCask: func(string, bool) error { return errors.New("brew failed") },
		}
		if err := setFrameworkWallpapers(context.Background(), false, d); err == nil {
			t.Fatal("expected the uninstall error")
		}
		if _, err := os.Lstat(link); err != nil {
			t.Fatalf("link removed after failed uninstall: %v", err)
		}
	})

	t.Run("successful uninstall removes owned links", func(t *testing.T) {
		home := t.TempDir()
		bgDir := filepath.Join(home, ".local", "share", "backgrounds", "framework")
		if err := os.MkdirAll(bgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(bgDir, "a.png")
		if err := os.Symlink("/home/linuxbrew/.linuxbrew/Caskroom/framework-wallpapers/1.0/a.png", link); err != nil {
			t.Fatal(err)
		}
		var uninstalled string
		d := oemDeps{
			homeDir:       home,
			uninstallCask: func(n string, _ bool) error { uninstalled = n; return nil },
		}
		if err := setFrameworkWallpapers(context.Background(), false, d); err != nil {
			t.Fatalf("disable: %v", err)
		}
		if uninstalled != CaskFrameworkWallpapersToken {
			t.Fatalf("uninstalled %q, want %q", uninstalled, CaskFrameworkWallpapersToken)
		}
		if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("owned link still present: %v", err)
		}
	})
}

func TestSetFrameworkDesktopAudio(t *testing.T) {
	dryrun.Set(false)
	src := filepath.Join(t.TempDir(), "99-framework-desktop.conf")
	if err := os.WriteFile(src, []byte("wireplumber profile\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := setFrameworkDesktopAudio(true, oemDeps{desktopAudioSrc: src, readFile: os.ReadFile}); err == nil {
		t.Fatal("expected an error without a home directory")
	}

	home := t.TempDir()
	d := oemDeps{homeDir: home, desktopAudioSrc: src, readFile: os.ReadFile}
	dest := filepath.Join(home, ".config", "wireplumber", "wireplumber.conf.d", filepath.Base(src))

	if err := setFrameworkDesktopAudio(true, d); err != nil {
		t.Fatalf("enable: %v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("profile not installed: %v", err)
	}
	if string(data) != "wireplumber profile\n" {
		t.Fatalf("installed profile = %q", data)
	}

	if err := setFrameworkDesktopAudio(false, d); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("profile still present after disable: %v", err)
	}
	if err := setFrameworkDesktopAudio(false, d); err != nil {
		t.Fatalf("disable when already removed: %v", err)
	}

	missing := oemDeps{homeDir: t.TempDir(), desktopAudioSrc: filepath.Join(t.TempDir(), "missing.conf"), readFile: os.ReadFile}
	if err := setFrameworkDesktopAudio(true, missing); err == nil {
		t.Fatal("expected an error when the source profile is missing")
	}
}

func TestHasPendingWizardTasksFramework(t *testing.T) {
	info := frameworkLaptopInfo()
	logoOff := devmenu.MenuIconState{Available: true, Current: "ublue-logo-symbolic", Default: "ublue-logo-symbolic"}
	logoOn := devmenu.MenuIconState{Available: true, Current: info.LogoIconName(), Default: "ublue-logo-symbolic"}
	done := FrameworkState{
		ToolInstalled:                 true,
		WallpapersInstalled:           true,
		WallpapersLinked:              true,
		NaturalScrollAvailable:        true,
		NaturalScroll:                 true,
		TextScalingApplicable:         true,
		TextScaling125:                true,
		DesktopAudioProfileApplicable: true,
		DesktopAudioProfileInstalled:  true,
		MenuIcon:                      logoOn,
	}
	all := WizardSelections{
		FrameworkTool:          true,
		FrameworkWallpapers:    true,
		FrameworkNaturalScroll: true,
		FrameworkTextScaling:   true,
		FrameworkDesktopAudio:  true,
		OEMLogo:                true,
	}

	if HasPendingWizardTasks(info, ASUSState{}, done, all) {
		t.Fatal("pending tasks reported with everything already applied")
	}
	generic, _ := PresetInfo("generic")
	if HasPendingWizardTasks(generic, ASUSState{}, FrameworkState{}, all) {
		t.Fatal("pending tasks reported on unsupported hardware")
	}

	cases := []struct {
		name   string
		mutate func(*FrameworkState)
		sel    WizardSelections
		want   bool
	}{
		{"tool missing", func(s *FrameworkState) { s.ToolInstalled = false }, WizardSelections{FrameworkTool: true}, true},
		{"tool missing but not selected", func(s *FrameworkState) { s.ToolInstalled = false }, WizardSelections{}, false},
		{"wallpapers installed but not linked", func(s *FrameworkState) { s.WallpapersLinked = false }, WizardSelections{FrameworkWallpapers: true}, true},
		{"natural scroll off", func(s *FrameworkState) { s.NaturalScroll = false }, WizardSelections{FrameworkNaturalScroll: true}, true},
		{"natural scroll unavailable", func(s *FrameworkState) { s.NaturalScroll, s.NaturalScrollAvailable = false, false }, WizardSelections{FrameworkNaturalScroll: true}, false},
		{"text scaling off", func(s *FrameworkState) { s.TextScaling125 = false }, WizardSelections{FrameworkTextScaling: true}, true},
		{"text scaling not applicable", func(s *FrameworkState) { s.TextScaling125, s.TextScalingApplicable = false, false }, WizardSelections{FrameworkTextScaling: true}, false},
		{"audio profile missing", func(s *FrameworkState) { s.DesktopAudioProfileInstalled = false }, WizardSelections{FrameworkDesktopAudio: true}, true},
		{"audio profile not applicable", func(s *FrameworkState) {
			s.DesktopAudioProfileInstalled, s.DesktopAudioProfileApplicable = false, false
		}, WizardSelections{FrameworkDesktopAudio: true}, false},
		{"logo off", func(s *FrameworkState) { s.MenuIcon = logoOff }, WizardSelections{OEMLogo: true}, true},
		{"logo unavailable", func(s *FrameworkState) { s.MenuIcon = devmenu.MenuIconState{} }, WizardSelections{OEMLogo: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fw := done
			tc.mutate(&fw)
			if got := HasPendingWizardTasks(info, ASUSState{}, fw, tc.sel); got != tc.want {
				t.Fatalf("HasPendingWizardTasks = %v, want %v (state %+v)", got, tc.want, fw)
			}
		})
	}
}

func TestFrameworkStateAnyEnabled(t *testing.T) {
	info := frameworkLaptopInfo()
	if (FrameworkState{}).AnyEnabled(info) {
		t.Fatal("AnyEnabled = true for an empty state")
	}
	for name, s := range map[string]FrameworkState{
		"tool":       {ToolInstalled: true},
		"wallpapers": {WallpapersInstalled: true},
		"audio":      {DesktopAudioProfileInstalled: true},
		"logo":       {MenuIcon: devmenu.MenuIconState{Available: true, Current: info.LogoIconName()}},
	} {
		if !s.AnyEnabled(info) {
			t.Fatalf("AnyEnabled = false with %s on", name)
		}
	}
	// GNOME tweaks alone do not make AnyEnabled true.
	if (FrameworkState{NaturalScroll: true, TextScaling125: true}).AnyEnabled(info) {
		t.Fatal("AnyEnabled = true for GNOME tweaks only")
	}
}
