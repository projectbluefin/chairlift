package devmenu

import (
	"context"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/deskenv"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/livery"
)

func TestLiveryPrefixMatchesLiveryPackage(t *testing.T) {
	if LiveryPanelIconPrefix != livery.PanelIconPrefix {
		t.Fatalf("LiveryPanelIconPrefix = %q, want %q", LiveryPanelIconPrefix, livery.PanelIconPrefix)
	}
}

func TestReadAndSetOEMMenuIcon(t *testing.T) {
	t.Cleanup(ResetTestRunners)
	oldDesktop := detectDesktop
	detectDesktop = func() deskenv.Desktop { return deskenv.GNOME }
	t.Cleanup(func() { detectDesktop = oldDesktop })

	const sampleDump = "[/]\ncommand1=('About', 'gnome-control-center', '', true)\n"

	t.Run("sets OEM icon from distro default and resets back", func(t *testing.T) {
		var writes []string
		current := "'ublue-logo-symbolic'\n"
		def := "'ublue-logo-symbolic'\n"

		SetTestRunners(
			func(name string) (string, error) { return "/usr/bin/" + name, nil },
			func(_ context.Context, name string, args ...string) (string, error) {
				if name != "dconf" {
					t.Fatalf("unexpected command %s %v", name, args)
				}
				switch args[0] {
				case "dump":
					return sampleDump, nil
				case "read":
					if len(args) >= 2 && args[1] == "-d" {
						return def, nil
					}
					return current, nil
				case "write":
					writes = append(writes, "write "+args[1]+" "+args[2])
					current = args[2] + "\n"
					return "", nil
				case "reset":
					writes = append(writes, "reset "+args[1])
					current = def
					return "", nil
				}
				return "", nil
			},
		)

		changed, err := SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", true, false)
		if err != nil {
			t.Fatalf("SetOEMMenuIcon enable error = %v", err)
		}
		if !changed {
			t.Fatal("expected change on first enable")
		}
		if len(writes) != 1 || writes[0] != "write "+DconfPath+MenuIconKey+" 'asus-rog-symbolic'" {
			t.Fatalf("writes = %v", writes)
		}

		// Idempotent repeat does not write again.
		changed, err = SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", true, false)
		if err != nil || changed {
			t.Fatalf("idempotent enable = (%v, %v), want (false, nil)", changed, err)
		}

		// Disabling resets via dconf reset when matching OEM icon.
		changed, err = SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", false, false)
		if err != nil || !changed {
			t.Fatalf("disable = (%v, %v), want (true, nil)", changed, err)
		}
		if len(writes) != 2 || writes[1] != "reset "+DconfPath+MenuIconKey {
			t.Fatalf("writes after disable = %v", writes)
		}
	})

	t.Run("preserves Livery icon unless forced", func(t *testing.T) {
		var writes []string
		current := "'chairlift-livery-cncf-symbolic'\n"
		def := "'ublue-logo-symbolic'\n"

		SetTestRunners(
			func(name string) (string, error) { return "/usr/bin/" + name, nil },
			func(_ context.Context, _ string, args ...string) (string, error) {
				switch args[0] {
				case "dump":
					return sampleDump, nil
				case "read":
					if len(args) >= 2 && args[1] == "-d" {
						return def, nil
					}
					return current, nil
				case "write", "reset":
					writes = append(writes, strings.Join(args, " "))
					return "", nil
				}
				return "", nil
			},
		)

		state, err := ReadMenuIcon(context.Background())
		if err != nil {
			t.Fatalf("ReadMenuIcon: %v", err)
		}
		if !state.OverriddenByLivery {
			t.Fatalf("expected OverriddenByLivery=true, got %+v", state)
		}

		changed, err := SetOEMMenuIcon(context.Background(), "framework-logo-symbolic", true, false)
		if err != nil || changed {
			t.Fatalf("non-forced enable over Livery = (%v, %v), want (false, nil)", changed, err)
		}
		if len(writes) != 0 {
			t.Fatalf("unexpected writes over Livery: %v", writes)
		}

		// Disabling framework logo does not reset Livery's icon.
		changed, err = SetOEMMenuIcon(context.Background(), "framework-logo-symbolic", false, true)
		if err != nil || changed || len(writes) != 0 {
			t.Fatalf("disable while Livery active = (%v, %v, %v)", changed, err, writes)
		}

		// Forced enable updates to OEM logo.
		changed, err = SetOEMMenuIcon(context.Background(), "framework-logo-symbolic", true, true)
		if err != nil || !changed || len(writes) != 1 {
			t.Fatalf("forced enable = (%v, %v, %v)", changed, err, writes)
		}
	})

	t.Run("preserves manual user override during non-forced enable and disable", func(t *testing.T) {
		var writes []string
		current := "'custom-user-icon'\n"
		def := "'ublue-logo-symbolic'\n"

		SetTestRunners(
			func(name string) (string, error) { return "/usr/bin/" + name, nil },
			func(_ context.Context, _ string, args ...string) (string, error) {
				switch args[0] {
				case "dump":
					return sampleDump, nil
				case "read":
					if len(args) >= 2 && args[1] == "-d" {
						return def, nil
					}
					return current, nil
				case "write", "reset":
					writes = append(writes, strings.Join(args, " "))
					return "", nil
				}
				return "", nil
			},
		)

		state, err := ReadMenuIcon(context.Background())
		if err != nil || !state.HasCustomOverride {
			t.Fatalf("ReadMenuIcon = (%+v, %v), want HasCustomOverride", state, err)
		}

		changed, err := SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", true, false)
		if err != nil || changed || len(writes) != 0 {
			t.Fatalf("non-forced enable over custom = (%v, %v, %v)", changed, err, writes)
		}
		changed, err = SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", false, true)
		if err != nil || changed || len(writes) != 0 {
			t.Fatalf("disable over custom = (%v, %v, %v)", changed, err, writes)
		}
	})

	t.Run("dry-run mutates nothing", func(t *testing.T) {
		dryrun.Set(true)
		t.Cleanup(func() { dryrun.Set(false) })

		var writes []string
		SetTestRunners(
			func(name string) (string, error) { return "/usr/bin/" + name, nil },
			func(_ context.Context, _ string, args ...string) (string, error) {
				switch args[0] {
				case "dump":
					return sampleDump, nil
				case "read":
					return "'ublue-logo-symbolic'\n", nil
				default:
					writes = append(writes, strings.Join(args, " "))
					return "", nil
				}
			},
		)

		changed, err := SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", true, true)
		if err != nil || !changed {
			t.Fatalf("dry-run SetOEMMenuIcon = (%v, %v)", changed, err)
		}
		if len(writes) != 0 {
			t.Fatalf("dry-run executed writes: %v", writes)
		}
	})

	t.Run("kde desktop returns unavailable without invoking dconf", func(t *testing.T) {
		detectDesktop = func() deskenv.Desktop { return deskenv.KDE }
		SetTestRunners(
			func(name string) (string, error) {
				t.Fatalf("unexpected lookPath(%q) on KDE", name)
				return "", nil
			},
			func(_ context.Context, name string, _ ...string) (string, error) {
				t.Fatalf("unexpected command(%q) on KDE", name)
				return "", nil
			},
		)
		state, err := ReadMenuIcon(context.Background())
		if err != nil || state.Available {
			t.Fatalf("KDE ReadMenuIcon = (%+v, %v), want unavailable", state, err)
		}
		changed, err := SetOEMMenuIcon(context.Background(), "asus-rog-symbolic", true, true)
		if err != nil || changed {
			t.Fatalf("KDE SetOEMMenuIcon = (%v, %v), want (false, nil)", changed, err)
		}
	})
}
