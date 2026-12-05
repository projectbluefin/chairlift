package ubluehelper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

type fakeVirtHost struct {
	calls          [][]string
	bootUnits      map[string]UnitState
	foreignUnits   map[string]UnitState
	firewallState  error
	zones          []string
	permanentIfs   map[string][]string
	runtimeIfs     map[string][]string
	networks       []string
	liveXML        string
	savedXML       string
	virshListErr   error
	failAddPersist bool
}

func newFakeVirtHost() *fakeVirtHost {
	boot := make(map[string]UnitState)
	for _, u := range VirtBootUnits() {
		boot[u] = UnitState{Name: u, Load: "loaded", Boot: "disabled", Active: "inactive"}
	}
	foreign := make(map[string]UnitState)
	for _, u := range VirtForeignUnits() {
		foreign[u] = UnitState{Name: u, Load: "not-found", Boot: "not-found", Active: "inactive"}
	}
	return &fakeVirtHost{
		bootUnits:    boot,
		foreignUnits: foreign,
		zones:        []string{"public", "libvirt"},
		permanentIfs: map[string][]string{"public": {}, "libvirt": {}},
		runtimeIfs:   map[string][]string{"public": {}, "libvirt": {}},
		networks:     []string{"default"},
		liveXML:      `<network><name>default</name><uuid>11111111-1111-1111-1111-111111111111</uuid><forward mode="nat"/><bridge name="virbr0"/></network>`,
		savedXML:     `<network><name>default</name><uuid>11111111-1111-1111-1111-111111111111</uuid><forward mode="nat"/><bridge name="virbr0"/></network>`,
	}
}

func (f *fakeVirtHost) run(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	switch name {
	case "systemctl":
		if len(args) > 0 && args[0] == "show" {
			var blocks []string
			for _, u := range args[2:] {
				st, ok := f.bootUnits[u]
				if !ok {
					st, ok = f.foreignUnits[u]
				}
				if !ok {
					continue
				}
				blocks = append(blocks, fmt.Sprintf("Id=%s\nLoadState=%s\nUnitFileState=%s\nActiveState=%s", st.Name, st.Load, st.Boot, st.Active))
			}
			return strings.Join(blocks, "\n\n"), nil
		}
		if len(args) > 0 && args[0] == "enable" {
			for _, u := range args[1:] {
				st := f.bootUnits[u]
				st.Boot = "enabled"
				f.bootUnits[u] = st
			}
			return "", nil
		}
		if len(args) > 0 && args[0] == "start" {
			for _, u := range args[1:] {
				st := f.bootUnits[u]
				st.Active = "active"
				f.bootUnits[u] = st
			}
			return "", nil
		}
	case "virsh":
		if slices.Contains(args, "list") {
			if f.virshListErr != nil {
				return "", f.virshListErr
			}
			return "", nil
		}
		if slices.Contains(args, "net-list") {
			return strings.Join(f.networks, "\n"), nil
		}
		if slices.Contains(args, "net-dumpxml") {
			if slices.Contains(args, "--inactive") {
				return f.savedXML, nil
			}
			return f.liveXML, nil
		}
	case "firewall-cmd":
		if slices.Contains(args, "--state") {
			return "running", f.firewallState
		}
		ifaces := f.runtimeIfs
		if slices.Contains(args, "--permanent") {
			ifaces = f.permanentIfs
		}
		if slices.Contains(args, "--get-zones") {
			return strings.Join(f.zones, " "), nil
		}
		var zone string
		for _, a := range args {
			if z, ok := strings.CutPrefix(a, "--zone="); ok {
				zone = z
			}
		}
		if slices.Contains(args, "--list-interfaces") {
			return strings.Join(ifaces[zone], " "), nil
		}
		for _, a := range args {
			if iface, ok := strings.CutPrefix(a, "--add-interface="); ok {
				if !f.failAddPersist {
					ifaces[zone] = append(ifaces[zone], iface)
				}
				return "success", nil
			}
		}
	}
	return "", fmt.Errorf("unexpected command: %s %v", name, args)
}

func TestVirtUnitListsExcludeRemoteSockets(t *testing.T) {
	if got := len(VirtServices()); got != 8 {
		t.Errorf("len(VirtServices()) = %d, want 8", got)
	}
	if got := len(VirtSockets()); got != 24 {
		t.Errorf("len(VirtSockets()) = %d, want 24", got)
	}
	if got := len(VirtHelpers()); got != 4 {
		t.Errorf("len(VirtHelpers()) = %d, want 4", got)
	}
	if got := len(VirtBootUnits()); got != 36 {
		t.Errorf("len(VirtBootUnits()) = %d, want 36", got)
	}
	for _, u := range VirtBootUnits() {
		if strings.Contains(u, "-tcp") || strings.Contains(u, "-tls") {
			t.Errorf("VirtBootUnits() must not include remote socket %s", u)
		}
	}
}

func TestApplyVirtualizationDryRun(t *testing.T) {
	host := newFakeVirtHost()
	var stdout bytes.Buffer
	if err := ApplyVirtualization(context.Background(), host.run, true, &stdout); err != nil {
		t.Fatalf("ApplyVirtualization dry-run failed: %v", err)
	}
	if len(host.calls) != 0 {
		t.Errorf("dry-run executed commands: %v", host.calls)
	}
	out := stdout.String()
	if !strings.Contains(out, "[DRY-RUN] would execute: systemctl [enable ") ||
		!strings.Contains(out, "[DRY-RUN] would execute: systemctl [start ") {
		t.Errorf("unexpected dry-run stdout: %q", out)
	}
}

func TestApplyVirtualizationHappyPath(t *testing.T) {
	host := newFakeVirtHost()
	var stdout bytes.Buffer
	if err := ApplyVirtualization(context.Background(), host.run, false, &stdout); err != nil {
		t.Fatalf("ApplyVirtualization failed: %v", err)
	}
	if !slices.Contains(host.permanentIfs["libvirt"], "virbr0") {
		t.Errorf("permanent libvirt zone interfaces = %v, want virbr0", host.permanentIfs["libvirt"])
	}
	if !slices.Contains(host.runtimeIfs["libvirt"], "virbr0") {
		t.Errorf("runtime libvirt zone interfaces = %v, want virbr0", host.runtimeIfs["libvirt"])
	}
}

func TestApplyVirtualizationMissingUnitRefused(t *testing.T) {
	host := newFakeVirtHost()
	st := host.bootUnits["virtqemud.service"]
	st.Load = "masked"
	host.bootUnits["virtqemud.service"] = st

	err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "virtqemud.service is masked") {
		t.Fatalf("err = %v, want masked unit error", err)
	}
}

func TestApplyVirtualizationForeignUnitRefused(t *testing.T) {
	host := newFakeVirtHost()
	host.foreignUnits["libvirtd.service"] = UnitState{
		Name: "libvirtd.service", Load: "loaded", Boot: "enabled", Active: "inactive",
	}

	err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "libvirtd.service is active or enabled") {
		t.Fatalf("err = %v, want foreign unit error", err)
	}
}

func TestApplyVirtualizationCustomFirewallZoneRefused(t *testing.T) {
	host := newFakeVirtHost()
	host.permanentIfs["public"] = []string{"virbr0"}

	err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "already belongs to firewall zone public") {
		t.Fatalf("err = %v, want custom zone error", err)
	}
}

func TestApplyVirtualizationNoDefaultNetworkSkipsFirewall(t *testing.T) {
	host := newFakeVirtHost()
	host.networks = []string{"isolated"}
	if err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{}); err != nil {
		t.Fatalf("ApplyVirtualization failed: %v", err)
	}
	if len(host.permanentIfs["libvirt"]) != 0 {
		t.Errorf("unexpected firewall additions: %v", host.permanentIfs)
	}
}

func TestApplyVirtualizationNonNATNetworkSkipsFirewall(t *testing.T) {
	host := newFakeVirtHost()
	host.liveXML = `<network><name>default</name><uuid>11111111-1111-1111-1111-111111111111</uuid><forward mode="route"/><bridge name="virbr0"/></network>`
	host.savedXML = host.liveXML
	if err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{}); err != nil {
		t.Fatalf("ApplyVirtualization failed: %v", err)
	}
	if len(host.permanentIfs["libvirt"]) != 0 {
		t.Errorf("unexpected firewall additions: %v", host.permanentIfs)
	}
}

func TestApplyVirtualizationLiveSavedMismatchRefused(t *testing.T) {
	host := newFakeVirtHost()
	host.savedXML = `<network><name>default</name><uuid>11111111-1111-1111-1111-111111111111</uuid><forward mode="nat"/><bridge name="virbr1"/></network>`

	err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "live and saved bridge/zone settings differ") {
		t.Fatalf("err = %v, want mismatch error", err)
	}
}

func TestApplyVirtualizationAlreadyBoundLibvirtIdempotent(t *testing.T) {
	host := newFakeVirtHost()
	host.permanentIfs["libvirt"] = []string{"virbr0"}
	host.runtimeIfs["libvirt"] = []string{"virbr0"}

	if err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{}); err != nil {
		t.Fatalf("ApplyVirtualization failed: %v", err)
	}
	for _, c := range host.calls {
		if slices.Contains(c, "--add-interface=virbr0") {
			t.Errorf("re-added already bound interface: %v", c)
		}
	}
}

func TestApplyVirtualizationFirewalldDownErrors(t *testing.T) {
	host := newFakeVirtHost()
	host.firewallState = errors.New("not running")
	err := ApplyVirtualization(context.Background(), host.run, false, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "firewalld is not running") {
		t.Fatalf("err = %v, want firewalld error", err)
	}
}

func TestParseDefaultNATNetworkCases(t *testing.T) {
	cases := []struct {
		name       string
		xml        string
		wantBridge string
		wantOK     bool
		wantErr    bool
	}{
		{
			name:       "standard default NAT",
			xml:        `<network><name>default</name><uuid>abc</uuid><forward mode="nat"/><bridge name="virbr0"/></network>`,
			wantBridge: "virbr0",
			wantOK:     true,
		},
		{
			name:       "explicit libvirt zone",
			xml:        `<network><name>default</name><uuid>abc</uuid><forward mode="nat"/><bridge name="virbr0" zone="libvirt"/></network>`,
			wantBridge: "virbr0",
			wantOK:     true,
		},
		{
			name:   "custom zone skipped",
			xml:    `<network><name>default</name><uuid>abc</uuid><forward mode="nat"/><bridge name="virbr0" zone="trusted"/></network>`,
			wantOK: false,
		},
		{
			name:    "invalid bridge name",
			xml:     `<network><name>default</name><uuid>abc</uuid><forward mode="nat"/><bridge name="bad bridge!"/></network>`,
			wantErr: true,
		},
		{
			name:    "missing uuid",
			xml:     `<network><name>default</name><forward mode="nat"/><bridge name="virbr0"/></network>`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bridge, _, ok, err := parseDefaultNATNetwork(tc.xml)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr=%v", err, tc.wantErr)
			}
			if ok != tc.wantOK || bridge != tc.wantBridge {
				t.Fatalf("got (%q, %v), want (%q, %v)", bridge, ok, tc.wantBridge, tc.wantOK)
			}
		})
	}
}
