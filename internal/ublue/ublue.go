// Package ublue is ChairLift's client for the Bluefin-family system
// features — release-channel switching and developer mode — on Bluefin,
// Bluefin LTS, and Dakota.
//
// It splits cleanly along the privilege boundary. Reads are unprivileged and
// local: the image descriptor at internal/imageinfo.DescriptorPath and the
// invoking user's own group membership. Writes are delegated in full to the
// fixed-path privileged helper via pkexec, exactly as internal/updex does —
// this package never assembles a `bootc` or `usermod` command line of its
// own, and never passes an image reference or a username across the pkexec
// boundary.
package ublue

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os/user"
	"sync"
	"time"

	"github.com/projectbluefin/chairlift/internal/gpu"
	"github.com/projectbluefin/chairlift/internal/helperexec"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/ubluehelper"
)

const (
	// HelperPath is the fixed, absolute installed path of the privileged
	// ublue helper binary. It must match the
	// org.freedesktop.policykit.exec.path annotation on all helper actions in
	// data/io.projectbluefin.chairlift.ublue.policy exactly, and each action
	// additionally selects one supported helper command through the
	// exec.argv1 annotation. A path mismatch (for example a bare,
	// $PATH-resolved name) makes pkexec fall back to the generic, more
	// restrictive org.freedesktop.policykit.pkexec.run-program action
	// instead. The Makefile installs the binary here whenever PREFIX is /usr
	// (the default).
	HelperPath = "/usr/bin/chairlift-helper"

	// AuthenticationAllowance is how much longer the GUI waits than the
	// helper's own budget (ubluehelper.Timeout). The GUI's clock also runs
	// while the PolicyKit prompt is open, and the helper's starts only after
	// authentication, so without the margin a slow password entry made the
	// GUI give up and report a timeout while the helper was still working.
	AuthenticationAllowance = 5 * time.Minute
)

// DefaultContext returns a context for a helper command that does not pull
// an image.
func DefaultContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), ubluehelper.DefaultTimeout+AuthenticationAllowance)
}

// ImageSwitchContext returns a context for a channel, driver, or gaming-mode
// switch, pin, or unpin: each runs bootc switch, which pulls a full image.
// Installing or updating the Homebrew Docker runtime shares the same budget
// (ubluehelper.Timeout).
func ImageSwitchContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), ubluehelper.ImageSwitchTimeout+AuthenticationAllowance)
}

// Error represents a ublue helper error. It aliases
// internal/helperexec.Error: all privileged helper invocations share one
// plumbing implementation and one failure taxonomy.
type Error = helperexec.Error

// NotFoundError is returned when pkexec or the privileged helper is absent.
type NotFoundError = helperexec.NotFoundError

// Status is the complete unprivileged view of this host's Bluefin-family
// state. A zero Status with Available false is what every non-ublue host
// produces, and is the signal for the views layer to hide these rows rather
// than render an error.
type Status struct {
	Available   bool
	Variant     imageinfo.Variant
	Channel     imageinfo.Channel
	Tag         string
	Ref         string
	Developer   bool
	DevGroups   []string
	CanSwitchTo imageinfo.Channel
	// Driver is the graphics-driver flavour of the running image.
	Driver imageinfo.Driver
	// RecommendedDriver is the driver this machine's hardware wants, set
	// only when switching to it is both possible and worthwhile.
	RecommendedDriver imageinfo.Driver
	// GPU describes the detected graphics hardware.
	GPU string
	// ChannelTableError is non-empty when the authoritative channel table
	// (channels.yml) exists but could not be applied. The views must fail
	// closed and disable the rebase controls when it is set; see
	// imageinfo.SystemTableError.
	ChannelTableError string
	// Gaming reports whether the booted image includes the gaming stack.
	// A staged mode switch does not change it until the machine restarts.
	Gaming bool
	// CanSwitchGaming reports whether the booted image and stream have a
	// published counterpart for the opposite mode. Callers must also check
	// Supports(CommandGamingSwitch) for the installed helper's capability.
	CanSwitchGaming bool
	// Commands is the set of helper commands this host can run: the helper
	// is installed and an installed PolicyKit action authorizes each one.
	// See Supports.
	Commands map[string]bool
	// DockerRuntimeLayout is the managed Docker runtime layout the installed
	// helper advertises through its PolicyKit action, or 0 when it advertises
	// none. The GUI and the image ship on different schedules, so this is the
	// only unprivileged way to know which repairs the helper can perform.
	DockerRuntimeLayout int
}

// Detect returns the current Bluefin-family status. A host with no image
// descriptor is reported as unavailable with a nil error: that is the
// expected outcome on Snow Linux and every other non-ublue system, not a
// failure worth surfacing.
// detectInfo is an injection seam for the image descriptor read, so
// Detect's variant handling can be exercised for Bluefin, Bluefin LTS, and
// Dakota on a host that is none of them. Its production value is always
// imageinfo.Detect.
var detectInfo = imageinfo.Detect

// descriptorOverride, when non-empty, is the path Detect reads the image
// descriptor from instead of imageinfo.DescriptorPath.
//
// It exists so the screenshot walkthrough can render the Bluefin-family rows
// on a host that is not a Bluefin system — otherwise the walkthrough would
// only ever capture those rows hidden, and could not verify them at all.
//
// Three properties keep it from being a privilege hole:
//
//   - It is set only by SetDescriptorOverride, which internal/app calls
//     exclusively inside the --dry-run branch. In dry-run every mutation
//     short-circuits before pkexec, so a spoofed descriptor can change only
//     what a session that is making no changes displays.
//   - It affects this unprivileged, read-only detection alone. The
//     privileged helper resolves its own descriptor from
//     imageinfo.DescriptorPath and never consults this value or the
//     environment it came from, so a spoofed descriptor cannot influence the
//     image reference handed to bootc.
//   - It carries no authority of its own: the channel table it resolves
//     against still comes from the root-owned system paths.
var descriptorOverride string

// SetDescriptorOverride points the unprivileged image-descriptor read at
// path. Callers must only use it in dry-run mode; see descriptorOverride.
func SetDescriptorOverride(path string) {
	descriptorOverride = path
	log.Printf("ublue image descriptor override: %s", path)
}

// DetectImage reads the GUI's image identity without probing helper commands,
// account groups, or graphics hardware. It shares Detect's display-only E2E seam.
func DetectImage() (imageinfo.Info, error) {
	if descriptorOverride != "" {
		return imageinfo.Load(descriptorOverride)
	}
	return detectInfo()
}

func Detect() (Status, error) {
	info, err := DetectImage()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// Factory Reset and Roll Back do not depend on the image
			// descriptor, so their availability is still reported.
			surface := detectHelperSurface()
			return Status{Commands: surface.commands, DockerRuntimeLayout: surface.dockerLayout}, nil
		}
		return Status{}, &Error{Message: fmt.Sprintf("reading image descriptor: %v", err)}
	}

	surface := detectHelperSurface()
	status := Status{
		Available:           true,
		Variant:             info.Variant(),
		Channel:             info.Channel(),
		Tag:                 info.EffectiveTag(),
		Ref:                 info.CleanRef(),
		Gaming:              info.IsGaming(),
		Commands:            surface.commands,
		DockerRuntimeLayout: surface.dockerLayout,
	}

	groups, err := currentUserGroups()
	if err != nil {
		log.Printf("developer-mode group lookup failed: %v", err)
	}
	status.Developer, status.DevGroups = DeveloperState(groups)

	status.Driver = info.Driver()
	hardware := detectGPU()
	status.GPU = hardware.Describe()

	if recommended, offer := info.RecommendedDriver(hardware.NVIDIA); offer {
		status.RecommendedDriver = recommended
	}

	// Offer the switch only in the direction the running tag actually has a
	// counterpart for. A pinned or unrecognized tag offers neither.
	if _, ok := info.SwitchTarget(imageinfo.ChannelTesting); ok {
		status.CanSwitchTo = imageinfo.ChannelTesting
	} else if _, ok := info.SwitchTarget(imageinfo.ChannelStable); ok {
		status.CanSwitchTo = imageinfo.ChannelStable
	} else {
		status.CanSwitchTo = imageinfo.ChannelUnknown
	}
	_, status.CanSwitchGaming = imageinfo.GamingTarget(status.Ref, status.Tag, !status.Gaming)

	// Fail closed on a broken authoritative channel table: mark it for the
	// views and never offer a switch from a table the system could not
	// apply, because the privileged helper re-reads channels.yml and
	// refuses after authentication.
	status.ChannelTableError = imageinfo.SystemTableError()
	if status.ChannelTableError != "" {
		status.CanSwitchTo = imageinfo.ChannelUnknown
		status.CanSwitchGaming = false
	}

	return status, nil
}

// DeveloperState reports whether developer mode is active for a user with
// the supplied group names, and returns the matching developer groups in
// ubluehelper.DevGroups order. Membership in any Developer Mode-only group
// counts as active; membership in the standalone Docker group alone does not,
// because docker-enable grants that group without enabling Developer Mode.
func DeveloperState(groups []string) (bool, []string) {
	if len(groups) == 0 {
		return false, nil
	}

	present := make(map[string]bool, len(groups))
	for _, group := range groups {
		present[group] = true
	}

	dockerGroup, _ := ubluehelper.AccessGroup(ubluehelper.CommandDockerEnable)
	active := false
	matched := make([]string, 0, len(ubluehelper.DevGroups()))
	for _, group := range ubluehelper.DevGroups() {
		if !present[group] {
			continue
		}
		matched = append(matched, group)
		if group != dockerGroup {
			active = true
		}
	}
	if !active {
		return false, nil
	}
	return true, matched
}

// detectGPU is an injection seam for the graphics-hardware probe, so
// Detect's driver recommendation is testable on any machine.
var detectGPU = gpu.Detect

// lookupGroups is an injection seam so DeveloperState's caller can be tested
// without depending on the test host's real group membership. Its production
// value resolves the invoking user's supplementary groups.
var lookupGroups = osUserGroups

func currentUserGroups() ([]string, error) {
	return lookupGroups()
}

func osUserGroups() ([]string, error) {
	account, err := user.Current()
	if err != nil {
		return nil, err
	}
	ids, err := account.GroupIds()
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(ids))
	for _, id := range ids {
		group, err := user.LookupGroupId(id)
		if err != nil {
			continue
		}
		names = append(names, group.Name)
	}
	return names, nil
}

var pkexecCommand = pkexec.Command

// SwitchChannel stages a switch of this host to the requested release
// channel. Only the channel word crosses the pkexec boundary; the helper
// resolves the image reference itself. The returned line is the helper's
// result: a caller checks AlreadyOnContent for the no-op case where both
// channels currently publish the content this host already runs.
func SwitchChannel(ctx context.Context, channel imageinfo.Channel) (string, error) {
	if channel != imageinfo.ChannelStable && channel != imageinfo.ChannelTesting {
		return "", &Error{Message: fmt.Sprintf("unsupported channel %q", channel)}
	}
	stdout, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandChannelSwitch, string(channel))
	return stdout, err
}

// SetGamingMode stages the matching gaming or non-gaming OS image for the
// next boot without restarting. Only the mode word crosses the privilege
// boundary; the helper derives the target from its own system descriptor.
// The returned line is the helper's result: a caller checks AlreadyOnContent
// for the no-op case where the target carries the content this host already
// runs, which exits 0 without staging anything.
func SetGamingMode(ctx context.Context, enabled bool) (string, error) {
	mode := "disable"
	if enabled {
		mode = "enable"
	}
	ctx, cancel := context.WithTimeout(ctx, ubluehelper.Timeout(ubluehelper.CommandGamingSwitch)+AuthenticationAllowance)
	defer cancel()
	stdout, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandGamingSwitch, mode)
	return stdout, err
}

// DeveloperModeOutcome contains the non-fatal details returned by dx-enable.
type DeveloperModeOutcome struct {
	Skipped             []string
	VirtualizationError error
}

// SetDeveloperMode adds or removes the invoking user's developer-group
// membership. No username crosses the pkexec boundary; the helper resolves
// it from PKEXEC_UID. A successful run still reports, in skipped, every
// developer group the helper could not change — typically one this image
// does not define — so a partial grant is not presented as complete.
func SetDeveloperMode(ctx context.Context, enabled bool) (skipped []string, err error) {
	outcome, err := SetDeveloperModeWithOutcome(ctx, enabled)
	return outcome.Skipped, err
}

// SetDeveloperModeWithOutcome also returns non-fatal failures from the
// helper's virtual machine setup. Group changes remain successful when only
// virtualization setup failed, so callers can report that work as its own
// retryable stage.
func SetDeveloperModeWithOutcome(ctx context.Context, enabled bool) (DeveloperModeOutcome, error) {
	command := ubluehelper.CommandDXDisable
	if enabled {
		command = ubluehelper.CommandDXEnable
	}
	_, stderr, err := runHelper(ctx, pkexecCommand, command)
	if err != nil {
		return DeveloperModeOutcome{}, err
	}
	return DeveloperModeOutcome{
		Skipped:             ubluehelper.SkippedGroups(stderr),
		VirtualizationError: ubluehelper.VirtualizationFailure(stderr),
	}, nil
}

// EnableKVMAccess grants this account access to hardware virtualization.
func EnableKVMAccess(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ubluehelper.DefaultTimeout+AuthenticationAllowance)
	defer cancel()
	_, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandKVMEnable)
	return err
}

// SetNetworkMonitoring turns per-process network monitoring on or off.
func SetNetworkMonitoring(ctx context.Context, enabled bool) error {
	command := ubluehelper.CommandNetmonDisable
	if enabled {
		command = ubluehelper.CommandNetmonEnable
	}
	ctx, cancel := context.WithTimeout(ctx, ubluehelper.DefaultTimeout+AuthenticationAllowance)
	defer cancel()
	_, _, err := runHelper(ctx, pkexecCommand, command)
	return err
}

// SetASUSService controls only the image-authorized ASUS laptop system services.
// No executable path or service name crosses the privilege boundary.
func SetASUSService(ctx context.Context, enabled bool) error {
	command := ubluehelper.CommandASUSDisable
	if enabled {
		command = ubluehelper.CommandASUSEnable
	}
	ctx, cancel := context.WithTimeout(ctx, ubluehelper.Timeout(command)+AuthenticationAllowance)
	defer cancel()
	_, _, err := runHelper(ctx, pkexecCommand, command)
	return err
}

// SetDocker enables or disables rootful system Docker. Enabling installs the
// daemon runtime from verified Homebrew bottles when the image does not ship
// Docker, so it gets the download budget; the helper grants the invoking
// account access. Disabling retains that access, the runtime, and data.
func SetDocker(ctx context.Context, enabled bool) error {
	command := ubluehelper.CommandDockerDisable
	if enabled {
		command = ubluehelper.CommandDockerEnable
	}
	ctx, cancel := context.WithTimeout(ctx, ubluehelper.Timeout(command)+AuthenticationAllowance)
	defer cancel()
	_, _, err := runHelper(ctx, pkexecCommand, command)
	return err
}

// UpdateDocker replaces the Homebrew Docker runtime with the latest verified
// bottles and restarts a running daemon when it changed. A host whose image
// ships Docker, or that never installed the runtime, succeeds unchanged.
func UpdateDocker(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ubluehelper.Timeout(ubluehelper.CommandDockerUpdate)+AuthenticationAllowance)
	defer cancel()
	_, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandDockerUpdate)
	return err
}

// Restart restarts the machine. It is the only ChairLift action that ends the
// user's session, so callers must confirm before reaching it.
func Restart(ctx context.Context) error {
	_, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandRestart)
	return err
}

// Rollback makes the previous deployment the default for the next boot. It
// does not restart the machine; Restart is a separate, separately confirmed
// action. The returned output is the helper's result: a caller checks
// ubluehelper.RollbackReverted for the case where a rollback was already
// queued and this call cancelled it, which also exits 0.
func Rollback(ctx context.Context) (string, error) {
	stdout, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandRollback)
	return stdout, err
}

// FactoryReset replaces the running deployment with a fresh install of the
// same image, discarding every local change. It is irreversible: callers
// must confirm with the user before reaching this — see
// pageview.FactoryResetConfirmation — because there is nothing this function
// or the privileged helper behind it can undo once bootc applies the reset.
func FactoryReset(ctx context.Context) error {
	_, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandFactoryReset)
	return err
}

// SetAutomaticUpdates turns unattended background updates on or off.
func SetAutomaticUpdates(ctx context.Context, enabled bool) error {
	command := ubluehelper.CommandAutoDisable
	if enabled {
		command = ubluehelper.CommandAutoEnable
	}
	_, _, err := runHelper(ctx, pkexecCommand, command)
	return err
}

// SwitchDriver moves this host to a different graphics-driver image on the
// same stream. Only the driver word crosses the pkexec boundary; the helper
// resolves the image reference itself. The returned line is the helper's
// result: a caller checks AlreadyOnContent for the no-op case where the
// target carries the content this host already runs, which exits 0 without
// staging anything.
func SwitchDriver(ctx context.Context, driver imageinfo.Driver) (string, error) {
	switch driver {
	case imageinfo.DriverStandard, imageinfo.DriverNVIDIA, imageinfo.DriverNVIDIAOpen:
	default:
		return "", &Error{Message: fmt.Sprintf("unsupported graphics driver %q", driver)}
	}
	stdout, _, err := runHelper(ctx, pkexecCommand, ubluehelper.CommandDriverSwitch, string(driver))
	return stdout, err
}

// runHelper executes HelperPath via pkexec for privileged operations. The
// plumbing — dry-run short-circuit, journaling, failure classification — is
// owned by internal/helperexec; this wrapper only binds the package's fixed
// HelperPath. pkexecPath stays an explicit parameter (mirroring
// internal/stageexec.Run's executable seam) so tests can substitute a fake
// pkexec stand-in without invoking the real pkexec/polkit stack or
// requiring root. HelperPath itself is never overridden: it is the fixed
// absolute path that must match the policy's exec.path annotation, so tests
// assert it by inspecting the fake pkexec's captured argv. Every invocation
// — dry-run or live — is journal.Record'd, so a test can assert the argv
// ChairLift assembled without granting privilege; see internal/journal.
func runHelper(ctx context.Context, pkexecPath string, args ...string) (string, string, error) {
	return helperexec.Run(ctx, pkexecPath, HelperPath, args...)
}

var (
	availableOnce   sync.Once
	availableResult Status
)

// StatusCached returns a cached Detect() result, running the detection at
// most once per process. The image descriptor cannot change without a
// reboot, so re-reading it on every page build would be pure overhead.
func StatusCached() Status {
	availableOnce.Do(func() {
		status, err := Detect()
		if err != nil {
			log.Printf("ublue detection failed: %v", err)
			return
		}
		availableResult = status
	})
	return availableResult
}
