package ubluehelper

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

var virtDrivers = []string{
	"qemu",
	"interface",
	"network",
	"nodedev",
	"nwfilter",
	"secret",
	"storage",
	"proxy",
}

// VirtServices returns the modular libvirt driver service units.
func VirtServices() []string {
	out := make([]string, 0, len(virtDrivers))
	for _, driver := range virtDrivers {
		out = append(out, fmt.Sprintf("virt%sd.service", driver))
	}
	return out
}

// VirtSockets returns the local modular libvirt socket units.
// Remote TCP/TLS listeners are deliberately excluded.
func VirtSockets() []string {
	out := make([]string, 0, len(virtDrivers)*3)
	for _, driver := range virtDrivers {
		for _, suffix := range []string{"", "-ro", "-admin"} {
			out = append(out, fmt.Sprintf("virt%sd%s.socket", driver, suffix))
		}
	}
	return out
}

// VirtHelpers returns the modular libvirt log and lock socket units.
func VirtHelpers() []string {
	return []string{
		"virtlogd.socket",
		"virtlogd-admin.socket",
		"virtlockd.socket",
		"virtlockd-admin.socket",
	}
}

// VirtBootUnits returns all modular libvirt units enabled at boot.
func VirtBootUnits() []string {
	services := VirtServices()
	sockets := VirtSockets()
	helpers := VirtHelpers()
	out := make([]string, 0, len(services)+len(sockets)+len(helpers))
	out = append(out, services...)
	out = append(out, sockets...)
	out = append(out, helpers...)
	return out
}

// VirtForeignUnits returns legacy, remote, or third-party libvirt units whose
// presence as active or enabled indicates a custom deployment we must not alter.
func VirtForeignUnits() []string {
	out := []string{"libvirtd.service"}
	for _, suffix := range []string{"", "-ro", "-admin", "-tcp", "-tls"} {
		out = append(out, fmt.Sprintf("libvirtd%s.socket", suffix))
	}
	out = append(out,
		"virtproxyd-tcp.socket",
		"virtproxyd-tls.socket",
		"virtvboxd.service",
		"virtvboxd.socket",
		"libvirt-guests.service",
	)
	return out
}

// VirtExec runs a privileged command and returns its trimmed or raw stdout.
type VirtExec func(ctx context.Context, name string, args ...string) (string, error)

// UnitState holds the systemd properties inspected during virtualization preflight.
type UnitState struct {
	Name   string
	Load   string
	Boot   string
	Active string
}

// Enabled reports whether the unit has a non-disabled boot enablement state.
func (s UnitState) Enabled() bool {
	switch s.Boot {
	case "", "disabled", "masked", "masked-runtime", "not-found":
		return false
	default:
		return true
	}
}

// Running reports whether the unit is active or in a transitional state.
func (s UnitState) Running() bool {
	return s.Active != "inactive" && s.Active != "failed"
}

func queryUnitStates(ctx context.Context, run VirtExec, units []string) (map[string]UnitState, error) {
	args := make([]string, 0, 2+len(units))
	args = append(args, "show", "--property=Id,LoadState,UnitFileState,ActiveState")
	args = append(args, units...)
	output, err := run(ctx, "systemctl", args...)
	if err != nil {
		return nil, fmt.Errorf("inspecting systemd units: %w", err)
	}

	states := make(map[string]UnitState, len(units))
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil, errors.New("incomplete systemd state; refusing to change virtualization")
	}
	for _, block := range strings.Split(trimmed, "\n\n") {
		fields := make(map[string]string, 4)
		for _, line := range strings.Split(block, "\n") {
			k, v, ok := strings.Cut(line, "=")
			if ok {
				fields[k] = v
			}
		}
		id, okID := fields["Id"]
		load, okLoad := fields["LoadState"]
		boot, okBoot := fields["UnitFileState"]
		active, okActive := fields["ActiveState"]
		if !okID || !okLoad || !okBoot || !okActive || id == "" {
			return nil, errors.New("incomplete systemd state; refusing to change virtualization")
		}
		states[id] = UnitState{
			Name:   id,
			Load:   load,
			Boot:   boot,
			Active: active,
		}
	}
	for _, unit := range units {
		if _, ok := states[unit]; !ok {
			return nil, fmt.Errorf("missing systemd state for %s; refusing to change virtualization", unit)
		}
	}
	return states, nil
}

func virtualizationPreflight(ctx context.Context, run VirtExec) error {
	bootStates, err := queryUnitStates(ctx, run, VirtBootUnits())
	if err != nil {
		return err
	}
	for _, unit := range VirtBootUnits() {
		state := bootStates[unit]
		if state.Load != "loaded" {
			return fmt.Errorf("%s is %s; missing or masked units must be resolved manually", state.Name, state.Load)
		}
	}

	foreignStates, err := queryUnitStates(ctx, run, VirtForeignUnits())
	if err != nil {
		return err
	}
	for _, unit := range VirtForeignUnits() {
		state := foreignStates[unit]
		if state.Enabled() || state.Running() {
			return fmt.Errorf("%s is active or enabled; manage this existing libvirt setup manually", state.Name)
		}
	}
	return nil
}

var validBridgeName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)

type libvirtNetworkXML struct {
	XMLName xml.Name `xml:"network"`
	Name    string   `xml:"name"`
	UUID    string   `xml:"uuid"`
	Forward *struct {
		Mode string `xml:"mode,attr"`
	} `xml:"forward"`
	Bridge *struct {
		Name string `xml:"name,attr"`
		Zone string `xml:"zone,attr"`
	} `xml:"bridge"`
}

func parseDefaultNATNetwork(rawXML string) (bridge string, netUUID string, ok bool, err error) {
	var net libvirtNetworkXML
	if err := xml.Unmarshal([]byte(rawXML), &net); err != nil {
		return "", "", false, fmt.Errorf("parsing default libvirt network XML: %w", err)
	}
	if net.Name != "default" {
		return "", "", false, errors.New("unexpected default libvirt network XML")
	}
	if net.Forward == nil || net.Forward.Mode != "nat" {
		return "", "", false, nil
	}
	if net.Bridge == nil {
		return "", "", false, errors.New("default NAT network has no bridge")
	}
	if net.Bridge.Zone != "" && net.Bridge.Zone != "libvirt" {
		return "", "", false, nil
	}
	if !validBridgeName.MatchString(net.Bridge.Name) {
		return "", "", false, errors.New("default NAT network has no usable bridge name")
	}
	netUUID = strings.TrimSpace(net.UUID)
	if netUUID == "" {
		return "", "", false, errors.New("default NAT network has no UUID")
	}
	return net.Bridge.Name, netUUID, true, nil
}

func currentDefaultNAT(ctx context.Context, run VirtExec) (bridge string, ok bool, err error) {
	networksOut, err := run(ctx, "virsh", "--readonly", "--connect", "qemu:///system", "net-list", "--all", "--persistent", "--name")
	if err != nil {
		return "", false, fmt.Errorf("listing libvirt networks: %w", err)
	}
	hasDefault := false
	for _, line := range strings.Split(networksOut, "\n") {
		if strings.TrimSpace(line) == "default" {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		return "", false, nil
	}

	liveXML, err := run(ctx, "virsh", "--readonly", "--connect", "qemu:///system", "net-dumpxml", "default")
	if err != nil {
		return "", false, fmt.Errorf("reading live default network XML: %w", err)
	}
	savedXML, err := run(ctx, "virsh", "--readonly", "--connect", "qemu:///system", "net-dumpxml", "--inactive", "default")
	if err != nil {
		return "", false, fmt.Errorf("reading saved default network XML: %w", err)
	}

	liveBridge, liveUUID, liveOK, err := parseDefaultNATNetwork(liveXML)
	if err != nil {
		return "", false, err
	}
	savedBridge, savedUUID, savedOK, err := parseDefaultNATNetwork(savedXML)
	if err != nil {
		return "", false, err
	}
	if liveOK != savedOK || liveBridge != savedBridge || liveUUID != savedUUID {
		return "", false, errors.New("default network's live and saved bridge/zone settings differ")
	}
	if !liveOK {
		return "", false, nil
	}
	return liveBridge, true, nil
}

func firewallZoneForBridge(ctx context.Context, run VirtExec, scopeFlags []string, bridge string) (string, error) {
	zoneArgs := append(append([]string{}, scopeFlags...), "--get-zones")
	zonesOut, err := run(ctx, "firewall-cmd", zoneArgs...)
	if err != nil {
		return "", fmt.Errorf("listing firewalld zones: %w", err)
	}
	zones := strings.Fields(zonesOut)
	if !slices.Contains(zones, "libvirt") {
		return "", errors.New("libvirt firewall zone is missing")
	}

	boundZone := ""
	for _, zone := range zones {
		listArgs := append(append([]string{}, scopeFlags...), "--zone="+zone, "--list-interfaces")
		ifacesOut, err := run(ctx, "firewall-cmd", listArgs...)
		if err != nil {
			return "", fmt.Errorf("listing interfaces in firewalld zone %s: %w", zone, err)
		}
		if slices.Contains(strings.Fields(ifacesOut), bridge) {
			if boundZone != "" {
				return "", fmt.Errorf("%s appears in multiple firewall zones; refusing changes", bridge)
			}
			boundZone = zone
		}
	}
	return boundZone, nil
}

func setupVirtualizationFirewall(ctx context.Context, run VirtExec) error {
	if _, err := run(ctx, "firewall-cmd", "--state"); err != nil {
		return fmt.Errorf("firewalld is not running: %w", err)
	}
	bridge, ok, err := currentDefaultNAT(ctx, run)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}

	scopes := [][]string{
		{"--permanent"},
		{},
	}
	for _, scopeFlags := range scopes {
		zone, err := firewallZoneForBridge(ctx, run, scopeFlags, bridge)
		if err != nil {
			return err
		}
		if zone != "" && zone != "libvirt" {
			return fmt.Errorf("%s already belongs to firewall zone %s; leaving custom policy unchanged", bridge, zone)
		}
		if zone == "" {
			addArgs := append(append([]string{}, scopeFlags...), "--zone=libvirt", "--add-interface="+bridge)
			if _, err := run(ctx, "firewall-cmd", addArgs...); err != nil {
				return fmt.Errorf("binding %s to libvirt firewall zone: %w", bridge, err)
			}
		}
	}

	for _, scopeFlags := range scopes {
		checkArgs := append(append([]string{}, scopeFlags...), "--zone=libvirt", "--list-interfaces")
		ifacesOut, err := run(ctx, "firewall-cmd", checkArgs...)
		if err != nil {
			return fmt.Errorf("verifying libvirt firewall zone: %w", err)
		}
		if !slices.Contains(strings.Fields(ifacesOut), bridge) {
			return fmt.Errorf("libvirt firewall zone binding for %s did not persist", bridge)
		}
	}
	return nil
}

// ApplyVirtualization enables and starts the modular local libvirt units and
// binds the default NAT bridge to the libvirt firewalld zone when present.
// In dry-run mode it prints the planned systemctl actions without executing
// any commands.
func ApplyVirtualization(ctx context.Context, run VirtExec, dryRun bool, stdout io.Writer) error {
	bootUnits := VirtBootUnits()
	sockets := VirtSockets()
	helpers := VirtHelpers()

	enableArgs := append([]string{"enable"}, bootUnits...)
	startArgs := make([]string, 0, 1+len(sockets)+len(helpers))
	startArgs = append(startArgs, "start")
	startArgs = append(startArgs, sockets...)
	startArgs = append(startArgs, helpers...)

	if dryRun {
		_, _ = fmt.Fprintf(stdout, "[DRY-RUN] would execute: systemctl %v\n", enableArgs)
		_, _ = fmt.Fprintf(stdout, "[DRY-RUN] would execute: systemctl %v\n", startArgs)
		return nil
	}

	if err := virtualizationPreflight(ctx, run); err != nil {
		return err
	}
	if _, err := run(ctx, "systemctl", enableArgs...); err != nil {
		return fmt.Errorf("enabling libvirt units: %w", err)
	}
	if _, err := run(ctx, "systemctl", startArgs...); err != nil {
		return fmt.Errorf("starting libvirt sockets: %w", err)
	}

	states, err := queryUnitStates(ctx, run, bootUnits)
	if err != nil {
		return err
	}
	for _, unit := range bootUnits {
		if !states[unit].Enabled() {
			return fmt.Errorf("%s was not persistently enabled", unit)
		}
	}
	for _, unit := range append(append([]string{}, sockets...), helpers...) {
		if states[unit].Active != "active" {
			return fmt.Errorf("%s did not start (state: %s)", unit, states[unit].Active)
		}
	}

	if _, err := run(ctx, "virsh", "--readonly", "--connect", "qemu:///system", "list", "--name"); err != nil {
		return fmt.Errorf("verifying system libvirt connection: %w", err)
	}

	return setupVirtualizationFirewall(ctx, run)
}
