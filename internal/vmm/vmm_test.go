package vmm

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/flatpak"
)

func TestParseGVariantStringList(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{name: "typed empty", input: "@as []\n", want: nil},
		{name: "bare empty", input: "[]", want: nil},
		{name: "single item", input: "['qemu:///system']", want: []string{"qemu:///system"}},
		{name: "two items", input: "['qemu:///system', 'qemu:///session']\n", want: []string{"qemu:///system", "qemu:///session"}},
		{name: "escaped quote and backslash", input: `['a\'b', 'c\\d']`, want: []string{`a'b`, `c\d`}},
		{name: "not a list", input: "qemu:///system", wantErr: true},
		{name: "unclosed string", input: "['qemu:///system]", wantErr: true},
		{name: "missing comma", input: "['a' 'b']", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseGVariantStringList(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr=%v", err, tc.wantErr)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFormatGVariantStringList(t *testing.T) {
	got := FormatGVariantStringList([]string{SystemURI, SessionURI})
	want := "['qemu:///system', 'qemu:///session']"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

type fakeVMMHost struct {
	userApps      []flatpak.Application
	systemApps    []flatpak.Application
	installed     map[string]bool // "user:" or "system:" + ID/ARCH/BRANCH
	appRef        string
	appOrigin     string
	uris          string
	autoconnect   string
	ignoreSets    bool
	installs      []string
	commandScopes []bool
}

func newFakeVMMHost() *fakeVMMHost {
	return &fakeVMMHost{
		installed:   map[string]bool{},
		appRef:      "app/org.virt_manager.virt-manager/x86_64/stable",
		appOrigin:   "flathub",
		uris:        "@as []",
		autoconnect: "@as []",
	}
}

func (f *fakeVMMHost) deps(dryRun bool) deps {
	return deps{
		dryRun:         dryRun,
		listUserApps:   func() ([]flatpak.Application, error) { return f.userApps, nil },
		listSystemApps: func() ([]flatpak.Application, error) { return f.systemApps, nil },
		appRefAndOrigin: func(appID string, user bool) (string, string, error) {
			return f.appRef, f.appOrigin, nil
		},
		refInstalled: func(_ context.Context, appID, arch, branch string, user bool) (bool, error) {
			scope := "system"
			if user {
				scope = "user"
			}
			return f.installed[scope+":"+appID+"/"+arch+"/"+branch], nil
		},
		installFromRemote: func(appID, remote string, user bool) error {
			scope := "system"
			if user {
				scope = "user"
			}
			f.installs = append(f.installs, scope+":"+remote+":"+appID)
			return nil
		},
		runCommand: func(_ context.Context, appID, command string, user bool, args ...string) (string, error) {
			f.commandScopes = append(f.commandScopes, user)
			if appID != AppID || command != "gsettings" {
				return "", fmt.Errorf("unexpected sandbox command: %s %s %v", appID, command, args)
			}
			if len(args) >= 3 && args[0] == "get" && args[1] == ConnectionsSchema {
				switch args[2] {
				case "uris":
					return f.uris, nil
				case "autoconnect":
					return f.autoconnect, nil
				}
			}
			if len(args) >= 4 && args[0] == "set" && args[1] == ConnectionsSchema {
				if !f.ignoreSets {
					switch args[2] {
					case "uris":
						f.uris = args[3]
					case "autoconnect":
						f.autoconnect = args[3]
					}
				}
				return "", nil
			}
			return "", nil
		},
	}
}

func assertCommandScopes(t *testing.T, host *fakeVMMHost, want bool) {
	t.Helper()
	if len(host.commandScopes) == 0 {
		t.Fatal("no sandbox command ran")
	}
	for i, scope := range host.commandScopes {
		if scope != want {
			t.Fatalf("sandbox command %d used user=%v, want user=%v", i, scope, want)
		}
	}
}

func TestProvisionFreshInstall(t *testing.T) {
	host := newFakeVMMHost()
	if err := provisionWith(context.Background(), host.deps(false)); err != nil {
		t.Fatalf("provisionWith failed: %v", err)
	}
	wantInstalls := []string{
		"system:flathub:org.virt_manager.virt-manager",
		"system:flathub:runtime/org.virt_manager.virt_manager.Extension.Qemu/x86_64/stable",
	}
	if !slices.Equal(host.installs, wantInstalls) {
		t.Errorf("installs = %v, want %v", host.installs, wantInstalls)
	}
	if host.uris != "['qemu:///system', 'qemu:///session']" {
		t.Errorf("uris = %q, want system+session", host.uris)
	}
	if host.autoconnect != "['qemu:///system']" {
		t.Errorf("autoconnect = %q, want system", host.autoconnect)
	}
	assertCommandScopes(t, host, false)
}

func TestProvisionUserScopeVMM(t *testing.T) {
	host := newFakeVMMHost()
	host.userApps = []flatpak.Application{{ApplicationID: AppID}}
	host.appOrigin = "custom-flathub"
	host.appRef = "app/org.virt_manager.virt-manager/aarch64/beta"

	if err := provisionWith(context.Background(), host.deps(false)); err != nil {
		t.Fatalf("provisionWith failed: %v", err)
	}
	wantInstalls := []string{
		"user:custom-flathub:runtime/org.virt_manager.virt_manager.Extension.Qemu/aarch64/beta",
	}
	if !slices.Equal(host.installs, wantInstalls) {
		t.Errorf("installs = %v, want %v", host.installs, wantInstalls)
	}
	assertCommandScopes(t, host, true)
}

func addonKey(scope, arch, branch string) string {
	return scope + ":" + QEMUAddonID + "/" + arch + "/" + branch
}

func TestProvisionAddonAlreadyInstalled(t *testing.T) {
	host := newFakeVMMHost()
	host.systemApps = []flatpak.Application{{ApplicationID: AppID}}
	host.installed[addonKey("system", "x86_64", "stable")] = true

	if err := provisionWith(context.Background(), host.deps(false)); err != nil {
		t.Fatalf("provisionWith failed: %v", err)
	}
	if len(host.installs) != 0 {
		t.Errorf("installs = %v, want none", host.installs)
	}
}

func TestProvisionAddonOnAnotherBranchIsNotTheAddon(t *testing.T) {
	host := newFakeVMMHost()
	host.systemApps = []flatpak.Application{{ApplicationID: AppID}}
	host.installed[addonKey("system", "x86_64", "beta")] = true

	if err := provisionWith(context.Background(), host.deps(false)); err != nil {
		t.Fatalf("provisionWith failed: %v", err)
	}
	want := []string{"system:flathub:runtime/" + QEMUAddonID + "/x86_64/stable"}
	if !slices.Equal(host.installs, want) {
		t.Errorf("installs = %v, want %v", host.installs, want)
	}
}

func TestProvisionAddonInAnotherScopeIsNotTheAddon(t *testing.T) {
	host := newFakeVMMHost()
	host.systemApps = []flatpak.Application{{ApplicationID: AppID}}
	host.installed[addonKey("user", "x86_64", "stable")] = true

	if err := provisionWith(context.Background(), host.deps(false)); err != nil {
		t.Fatalf("provisionWith failed: %v", err)
	}
	want := []string{"system:flathub:runtime/" + QEMUAddonID + "/x86_64/stable"}
	if !slices.Equal(host.installs, want) {
		t.Errorf("installs = %v, want %v", host.installs, want)
	}
}

func TestProvisionExistingConnectionsPreserved(t *testing.T) {
	host := newFakeVMMHost()
	host.systemApps = []flatpak.Application{{ApplicationID: AppID}}
	host.installed[addonKey("system", "x86_64", "stable")] = true
	host.uris = "['qemu+ssh://example.com/system']"
	host.autoconnect = "['qemu+ssh://example.com/system']"

	if err := provisionWith(context.Background(), host.deps(false)); err != nil {
		t.Fatalf("provisionWith failed: %v", err)
	}
	if host.uris != "['qemu+ssh://example.com/system']" {
		t.Errorf("existing uris modified: %q", host.uris)
	}
	if host.autoconnect != "['qemu+ssh://example.com/system']" {
		t.Errorf("existing autoconnect modified: %q", host.autoconnect)
	}
}

func TestProvisionPersistenceVerificationFailed(t *testing.T) {
	host := newFakeVMMHost()
	host.systemApps = []flatpak.Application{{ApplicationID: AppID}}
	host.installed[addonKey("system", "x86_64", "stable")] = true
	host.ignoreSets = true

	err := provisionWith(context.Background(), host.deps(false))
	if err == nil || !strings.Contains(err.Error(), "persisting Virtual Machine Manager connections failed") {
		t.Fatalf("err = %v, want persistence error", err)
	}
}

func TestProvisionMalformedAppRefErrors(t *testing.T) {
	host := newFakeVMMHost()
	host.systemApps = []flatpak.Application{{ApplicationID: AppID}}
	host.appRef = "bad-ref"

	err := provisionWith(context.Background(), host.deps(false))
	if err == nil || !strings.Contains(err.Error(), "could not identify installed Virtual Machine Manager") {
		t.Fatalf("err = %v, want malformed ref error", err)
	}
}

func TestProvisionDryRunNoOp(t *testing.T) {
	host := newFakeVMMHost()
	if err := provisionWith(context.Background(), host.deps(true)); err != nil {
		t.Fatalf("provisionWith dry-run failed: %v", err)
	}
	if len(host.installs) != 0 {
		t.Errorf("dry-run performed installs: %v", host.installs)
	}
	if host.uris != "@as []" {
		t.Errorf("dry-run modified uris: %q", host.uris)
	}
}
