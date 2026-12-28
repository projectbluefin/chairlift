package flatpak

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

func TestMaskPatternsMatchLikeFlatpak(t *testing.T) {
	const (
		stable   = "app/org.some.App/x86_64/stable"
		unstable = "app/org.some.App/x86_64/unstable"
		arm      = "app/org.some.App/arm/stable"
		locale   = "runtime/org.some.App.Locale/x86_64/stable"
		similar  = "app/orgXsome.App/x86_64/stable"
	)
	all := []string{stable, unstable, arm, locale, similar}
	tests := []struct {
		name, output string
		want         []string
	}{
		{"nothing masked", "", nil},
		{"ID only, dots literal", "  org.some.App\n", []string{stable, unstable, arm}},
		{"branch", "  org.some.App//unstable\n", []string{unstable}},
		{"arch", "  org.some.App/arm\n", []string{arm}},
		{"full", "  app/org.some.App/x86_64/stable\n", []string{stable}},
		{"wildcard", "  org.some.*\n", []string{stable, unstable, arm, locale}},
		{"application wildcard", "  app/org.some.*\n", []string{stable, unstable, arm}},
		{"runtime wildcard", "  runtime/org.some.*\n", []string{locale}},
		{"empty ID", "  //unstable\n", []string{unstable}},
		{"several", "  org.some.App/arm\n  org.some.App//unstable\n", []string{unstable, arm}},
		{"trailing slash", "  org.some.App/\n  org.some.App/x86_64/\n  org.some.App//\n  org.some.*/\n", nil},
		{"not patterns", "Masked patterns:\n  org.some.App/x86_64/stable/extra\n  org.(some\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			masks := parseMaskPatterns(tt.output)
			var got []string
			for _, ref := range all {
				if refMasked(masks, ref) {
					got = append(got, ref)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("matched %q, want %q", got, tt.want)
			}
		})
	}
}

// maskFlatpak offers an app in two branches, its Locale extension, a
// separately named app sharing the ID prefix, and a runtime. maskCase is the
// shell run for `flatpak mask`.
func maskFlatpak(t *testing.T, scope, maskCase string) string {
	t.Helper()
	dryrun.Set(false)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := `#!/bin/sh
printf '%s\n' "$*" >> "$CHAIRLIFT_FLATPAK_LOG"
case "$1" in
remotes) printf 'flathub\n' ;;
remote-ls)
	printf 'App\torg.example.App\t2\tnew\tx86_64\tstable\n'
	printf 'App\torg.example.App\t3\tnew\tx86_64\tbeta\n'
	printf 'App Locale\torg.example.App.Locale\t\tnew\tx86_64\tstable\n'
	printf 'App Devel\torg.example.App.Devel\t2\tnew\tx86_64\tstable\n'
	printf 'Platform\torg.example.Platform\t\tnew\tx86_64\t26.08\n' ;;
list) ;;
mask) [ "$*" = "mask ` + scope + `" ] || exit 1; ` + maskCase + ` ;;
info)
	[ "$2 $3" = "` + scope + ` --show-metadata" ] || exit 1
	case "$4" in
	org.example.App.Locale/*) printf '[Runtime]\nname=org.example.App.Locale\n\n[ExtensionOf]\nref=app/org.example.App/x86_64/stable\n' ;;
	org.example.Platform/*) printf '[Runtime]\nname=org.example.Platform\n' ;;
	*) printf '[Application]\nname=app\nruntime=org.example.Platform/x86_64/26.08\n' ;;
	esac ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)
	return logPath
}

// Issue #1131: `flatpak update` skips a masked ref and exits 0, so listing it
// as pending made every Update All report a failure.
func TestListUpdatesDropsHeldUpdates(t *testing.T) {
	const (
		stable   = "org.example.App/x86_64/stable"
		beta     = "org.example.App/x86_64/beta"
		locale   = "org.example.App.Locale/x86_64/stable"
		devel    = "org.example.App.Devel/x86_64/stable"
		platform = "org.example.Platform/x86_64/26.08"
	)
	all := []string{stable, beta, locale, devel, platform}
	tests := []struct {
		name, maskCase string
		want           []string
	}{
		{"nothing masked", ":", all},
		{"app and its extension", `printf '  org.example.App\n'`, []string{devel, platform}},
		{"one branch", `printf '  org.example.App//beta\n'`, []string{stable, locale, devel, platform}},
		{"applications only", `printf '  app/org.example.*\n'`, []string{platform}},
		{"runtimes only", `printf '  runtime/org.example.*\n'`, []string{stable, beta, devel}},
		{"everything", `printf '  org.example.*\n'`, nil},
		{"failed mask read", `printf '  org.example.App\n'; exit 1`, all},
	}
	for _, tt := range tests {
		for _, user := range []bool{true, false} {
			scope := installationFlag(user)
			t.Run(tt.name+scope, func(t *testing.T) {
				logPath := maskFlatpak(t, scope, tt.maskCase)
				updates, err := ListUpdates(context.Background(), user)
				if err != nil {
					t.Fatalf("ListUpdates error = %v", err)
				}
				var got []string
				for _, update := range updates {
					got = append(got, update.UpdateRef())
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("ListUpdates = %q, want %q", got, tt.want)
				}
				// A pattern argument would add a mask instead of listing them.
				for _, call := range loggedCalls(t, logPath) {
					if strings.HasPrefix(call, "mask") && call != "mask "+scope {
						t.Fatalf("ran %q, want only the listing form", call)
					}
				}
			})
		}
	}
}

func TestDropMaskedUpdatesKeepsWhatItCannotJudge(t *testing.T) {
	installCapturingFlatpak(t, `case "$1" in
mask) printf '  org.example.App\n' ;;
*) exit 1 ;;
esac`)
	updates := []UpdateInfo{
		{ApplicationID: "org.example.App"},
		{ApplicationID: "org.example.App.Locale", Arch: "x86_64", Branch: "stable"},
	}
	got, err := dropMaskedUpdates(context.Background(), updates, true)
	if err != nil || !reflect.DeepEqual(got, updates) {
		t.Fatalf("dropMaskedUpdates = %+v, %v; want both updates kept", got, err)
	}
}

func TestListUpdatesMaskReadHonoursCancellation(t *testing.T) {
	maskFlatpak(t, "--user", "sleep 30")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := ListUpdates(ctx, true)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ListUpdates error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("ListUpdates took %v after cancellation", elapsed)
	}
}
