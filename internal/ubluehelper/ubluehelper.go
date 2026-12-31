// Package ubluehelper holds the argv-parsing logic for
// cmd/chairlift-helper, the privileged helper binary invoked via
// pkexec to perform the Bluefin-family write operations: switching the bootc
// release channel, toggling developer-mode group membership, and turning on
// or updating rootful system Docker.
//
// It mirrors internal/updexhelper's contract and exists for the same reason:
// PolicyKit selects an action from the executable path and the first
// argument only — it does not validate anything after that — so the helper
// itself is the second, authoritative boundary and must reject every argv
// shape it does not support.
//
// Two inputs are deliberately absent from the argv surface:
//
//   - The target image reference. The helper derives it from
//     /usr/share/ublue-os/image-info.json via internal/imageinfo, so an
//     authenticated caller cannot direct `bootc switch` at an arbitrary
//     registry. Only validated channel, driver, gaming-mode, or day words cross the boundary.
//   - The username. The helper resolves it from the PKEXEC_UID pkexec sets
//     on the invoking session, so an authenticated caller cannot add an
//     unrelated account to the privileged developer groups.
//
// The package is free of any puregotk/GTK import so its logic is unit
// testable on a headless host.
package ubluehelper

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/projectbluefin/chairlift/internal/autoupdate"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
	"github.com/projectbluefin/chairlift/internal/netmon"
)

// The complete first-argument surface of the privileged helper. Each value
// is selected by exactly one PolicyKit action's
// org.freedesktop.policykit.exec.argv1 annotation in
// data/io.projectbluefin.chairlift.ublue.policy.
const (
	CommandChannelSwitch = "channel-switch"
	CommandDXEnable      = "dx-enable"
	CommandDXDisable     = "dx-disable"
	CommandRestart       = "restart"
	CommandRollback      = "rollback"
	CommandAutoEnable    = "auto-updates-enable"
	CommandAutoDisable   = "auto-updates-disable"
	CommandDriverSwitch  = "driver-switch"
	CommandGamingSwitch  = "gaming-switch"
	CommandFactoryReset  = "factory-reset"
	CommandPin           = "pin"
	CommandUnpin         = "unpin"
	CommandKVMEnable     = "kvm-enable"
	CommandDockerEnable  = "docker-enable"
	CommandDockerDisable = "docker-disable"
	CommandDockerUpdate  = "docker-update"
	CommandASUSEnable    = "asus-enable"
	CommandASUSDisable   = "asus-disable"
	CommandNetmonEnable  = "netmon-enable"
	CommandNetmonDisable = "netmon-disable"
)

// HelperExecPrefix is the machine-readable execution prefix emitted by the
// privileged helper before executing a derived command.
const HelperExecPrefix = "chairlift-helper: exec "

// The channel words accepted as channel-switch's second argument. They are
// the string forms of imageinfo.ChannelStable and imageinfo.ChannelTesting;
// a compile-time-checked conversion below keeps them from drifting.
const (
	ChannelStable  = string(imageinfo.ChannelStable)
	ChannelTesting = string(imageinfo.ChannelTesting)
)

// DevGroups are the supplementary groups developer mode grants. They are
// bluefinctl's DEVMODE_GROUPS (src/bluefinctl/core/devmode.py) unchanged, so
// a host toggled by either tool ends up in the same set. The list is fixed
// in the binary rather than configurable: it is the exact privilege the
// PolicyKit action authorizes, and a user-writable group list would let a
// caller escalate to any group on the system.
func DevGroups() []string {
	return []string{"docker", "incus-admin", "libvirt", "dialout"}
}

// Invocation is a validated privileged-helper command.
type Invocation struct {
	Command string
	Channel imageinfo.Channel
	Driver  imageinfo.Driver
	Gaming  bool
	Day     string
	DryRun  bool
}

// UsesChannelTable reports whether this invocation needs the administrator's
// channel and driver configuration to resolve its fixed image target. Every other
// command uses fixed argv and must remain available if that optional table is
// malformed.
func (i Invocation) UsesChannelTable() bool {
	return i.Command == CommandChannelSwitch || i.Command == CommandDriverSwitch ||
		i.Command == CommandGamingSwitch || i.Command == CommandPin || i.Command == CommandUnpin
}

// SupportedCommands returns the complete first-argument set accepted by the
// privileged helper, in the order the policy file declares its actions. The
// returned slice is a fresh value so callers cannot mutate the package's
// command surface.
func SupportedCommands() []string {
	return []string{
		CommandChannelSwitch,
		CommandDXEnable,
		CommandDXDisable,
		CommandRestart,
		CommandRollback,
		CommandAutoEnable,
		CommandAutoDisable,
		CommandDriverSwitch,
		CommandGamingSwitch,
		CommandFactoryReset,
		CommandPin,
		CommandUnpin,
		CommandKVMEnable,
		CommandDockerEnable,
		CommandDockerDisable,
		CommandDockerUpdate,
		CommandASUSEnable,
		CommandASUSDisable,
		CommandNetmonEnable,
		CommandNetmonDisable,
	}
}

// ParseInvocation accepts only the fixed argv shapes ChairLift emits:
//
//	channel-switch <stable|testing> [--dry-run]
//	dx-enable [--dry-run]
//	dx-disable [--dry-run]
//	restart [--dry-run]
//	rollback [--dry-run]
//	auto-updates-enable [--dry-run]
//	auto-updates-disable [--dry-run]
//	driver-switch <standard|nvidia|nvidia-open> [--dry-run]
//	gaming-switch <enable|disable> [--dry-run]
//	factory-reset [--dry-run]
//	pin <YYYYMMDD> [--dry-run]
//	unpin [--dry-run]
//	kvm-enable [--dry-run]
//	docker-enable [--dry-run]
//	docker-disable [--dry-run]
//	docker-update [--dry-run]
//	asus-enable [--dry-run]
//	asus-disable [--dry-run]
//	netmon-enable [--dry-run]
//	netmon-disable [--dry-run]
//
// Everything else — extra arguments, a misplaced flag, an unknown channel
// word, an unknown command — is rejected.
func ParseInvocation(args []string) (Invocation, error) {
	if len(args) == 0 {
		return Invocation{}, fmt.Errorf("usage: chairlift-helper <command> [args...]")
	}

	switch args[0] {
	case CommandChannelSwitch:
		usage := fmt.Errorf("usage: chairlift-helper %s <%s|%s> [--dry-run]",
			CommandChannelSwitch, ChannelStable, ChannelTesting)
		if len(args) != 2 && len(args) != 3 {
			return Invocation{}, usage
		}
		channel, ok := parseChannel(args[1])
		if !ok {
			return Invocation{}, usage
		}
		dryRun := len(args) == 3
		if dryRun && args[2] != "--dry-run" {
			return Invocation{}, usage
		}
		return Invocation{Command: CommandChannelSwitch, Channel: channel, DryRun: dryRun}, nil

	case CommandPin:
		usage := fmt.Errorf("usage: chairlift-helper pin <YYYYMMDD> [--dry-run]")
		if len(args) != 2 && len(args) != 3 {
			return Invocation{}, usage
		}
		if len(args) == 3 && args[2] != "--dry-run" {
			return Invocation{}, usage
		}
		if err := ValidateDay(args[1], time.Now()); err != nil {
			return Invocation{}, fmt.Errorf("%w: %v", usage, err)
		}
		return Invocation{Command: CommandPin, Day: args[1], DryRun: len(args) == 3}, nil

	case CommandDriverSwitch:
		usage := fmt.Errorf("usage: chairlift-helper %s <%s|%s|%s> [--dry-run]",
			CommandDriverSwitch, imageinfo.DriverStandard, imageinfo.DriverNVIDIA, imageinfo.DriverNVIDIAOpen)
		if len(args) != 2 && len(args) != 3 {
			return Invocation{}, usage
		}
		driver, ok := parseDriver(args[1])
		if !ok {
			return Invocation{}, usage
		}
		dryRun := len(args) == 3
		if dryRun && args[2] != "--dry-run" {
			return Invocation{}, usage
		}
		return Invocation{Command: CommandDriverSwitch, Driver: driver, DryRun: dryRun}, nil

	case CommandGamingSwitch:
		usage := fmt.Errorf("usage: chairlift-helper gaming-switch <enable|disable> [--dry-run]")
		if len(args) != 2 && len(args) != 3 {
			return Invocation{}, usage
		}
		if args[1] != "enable" && args[1] != "disable" {
			return Invocation{}, usage
		}
		if len(args) == 3 && args[2] != "--dry-run" {
			return Invocation{}, usage
		}
		return Invocation{Command: CommandGamingSwitch, Gaming: args[1] == "enable", DryRun: len(args) == 3}, nil

	case CommandDXEnable, CommandDXDisable, CommandRestart, CommandRollback,
		CommandAutoEnable, CommandAutoDisable, CommandFactoryReset, CommandUnpin,
		CommandKVMEnable, CommandDockerEnable, CommandDockerDisable, CommandDockerUpdate,
		CommandASUSEnable, CommandASUSDisable,
		CommandNetmonEnable, CommandNetmonDisable:
		if len(args) > 2 || (len(args) == 2 && args[1] != "--dry-run") {
			return Invocation{}, fmt.Errorf("usage: chairlift-helper %s [--dry-run]", args[0])
		}
		return Invocation{Command: args[0], DryRun: len(args) == 2}, nil

	default:
		return Invocation{}, fmt.Errorf("unknown command: %s", args[0])
	}
}

// parseChannel accepts only the two switchable channel words. It rejects
// imageinfo.ChannelUnknown, which is a classification result rather than a
// switch destination.
func parseChannel(word string) (imageinfo.Channel, bool) {
	switch word {
	case ChannelStable:
		return imageinfo.ChannelStable, true
	case ChannelTesting:
		return imageinfo.ChannelTesting, true
	default:
		return imageinfo.ChannelUnknown, false
	}
}

const (
	// DefaultTimeout bounds a helper command that does not pull an image.
	DefaultTimeout = 10 * time.Minute

	// ImageSwitchTimeout bounds a command that runs `bootc switch` or
	// downloads the Docker runtime. A switch to another channel, driver
	// variant, gaming mode, or dated build pulls the same multi-gigabyte image an OS update
	// stages, so it gets the OS staging budget (bootc.DefaultTimeout) rather
	// than the default: at ten minutes a slow link had its pull killed
	// mid-transfer. docker-enable and docker-update fetch the signed Homebrew
	// index and the daemon's bottles, which a slow link cannot finish in the
	// default budget either.
	ImageSwitchTimeout = 30 * time.Minute
)

// Timeout returns how long the helper lets command run. The GUI's context
// for the same command must outlast it (see ublue), so the helper reports
// its own outcome instead of the caller giving up first.
func Timeout(command string) time.Duration {
	switch command {
	case CommandChannelSwitch, CommandDriverSwitch, CommandGamingSwitch, CommandPin, CommandUnpin,
		CommandDockerEnable, CommandDockerUpdate, CommandASUSEnable:
		return ImageSwitchTimeout
	default:
		return DefaultTimeout
	}
}

// RestartArgs returns the argv that restarts the machine.
//
// `systemctl reboot` takes no target, no delay, and no options here: the only
// restart ChairLift performs is an immediate one the user just asked for.
// Scheduled and conditional restarts (finupdate's "Restart Tonight",
// bluefinctl's reboot-on-logout) would each need their own action and their
// own argv validation rather than a parameter on this one, because a
// time argument crossing the pkexec boundary is another value the caller
// would control.
func RestartArgs() []string {
	return []string{"reboot"}
}

// parseDriver accepts only the three published graphics-driver words. An
// arbitrary suffix would let a caller name any image in the registry
// namespace, which is exactly what keeping the reference out of argv
// prevents.
func parseDriver(word string) (imageinfo.Driver, bool) {
	switch imageinfo.Driver(word) {
	case imageinfo.DriverStandard:
		return imageinfo.DriverStandard, true
	case imageinfo.DriverNVIDIA:
		return imageinfo.DriverNVIDIA, true
	case imageinfo.DriverNVIDIAOpen:
		return imageinfo.DriverNVIDIAOpen, true
	default:
		return "", false
	}
}

// DriverSwitchArgs returns the complete `bootc` argv for moving this host to
// the requested graphics-driver image, keeping the current stream. ok is
// false when that image is not published for the running image and stream —
// every LTS host asking for NVIDIA, for one — so the helper refuses rather
// than staging a switch that would fail to pull.
//
// It carries the same --enforce-container-sigpolicy as a channel switch: a
// driver switch is no less a change of the booted image.
func DriverSwitchArgs(info imageinfo.Info, driver imageinfo.Driver) ([]string, bool) {
	target, ok := imageinfo.DriverTarget(info.CleanRef(), info.EffectiveTag(), driver)
	if !ok {
		return nil, false
	}
	return []string{"switch", "--enforce-container-sigpolicy", target}, true
}

// GamingSwitchArgs returns the complete bootc argv for the published gaming
// counterpart of the booted image, preserving its registry, stream, and driver.
// Unknown or pinned streams and images without a published pair are refused.
// The switch stages the image only: restarting remains a separate action.
func GamingSwitchArgs(info imageinfo.Info, enabled bool) ([]string, bool) {
	target, ok := imageinfo.GamingTarget(info.CleanRef(), info.EffectiveTag(), enabled)
	if !ok {
		return nil, false
	}
	return []string{"switch", "--enforce-container-sigpolicy", target}, true
}

// RollbackArgs returns the `bootc` argv that makes the previous deployment
// the default for the next boot.
//
// Like RestartArgs it takes no caller-supplied value: `bootc rollback`
// operates on the rollback deployment the host already records, so there is
// no target for a caller to influence. Rolling back to an arbitrary earlier
// image is a different operation — it is a switch to a pinned reference, and
// belongs to the pin action's validation, not here.
func RollbackArgs() []string {
	return []string{"rollback"}
}

// RollbackReverted reports whether `bootc rollback` output says it cancelled a
// rollback that was already queued. The command toggles the boot order and
// exits 0 both ways, so its notice is the only sign that the running
// deployment, not the previous one, starts next.
func RollbackReverted(output string) bool {
	return strings.Contains(output, "Reverting queued rollback state")
}

// IsSameRollbackRefusal reports whether an error or stderr output from `bootc switch`
// is the composefs refusal indicating the target matches the existing rollback deployment's
// fs-verity digest.
func IsSameRollbackRefusal(output string) bool {
	return strings.Contains(output, "has the same fs-verity digest as the existing Some(Rollback) deployment") ||
		(strings.Contains(output, "same fs-verity digest") && strings.Contains(output, "Rollback"))
}

// IsSameBootedRefusal reports whether an error or stderr output from `bootc
// switch` is the composefs refusal indicating the target carries exactly the
// content this host already runs. That is a no-op rather than a failure: a
// stream tag can be re-pushed or promoted so that two channels publish the
// same image, and switching between them must not surface bootc's fs-verity
// refusal as an error.
func IsSameBootedRefusal(output string) bool {
	return strings.Contains(output, "has the same fs-verity digest as the existing Some(Booted) deployment") ||
		(strings.Contains(output, "same fs-verity digest") && strings.Contains(output, "Booted"))
}

// SameContentNotice is the prefix of the line SwitchImage prints when a
// switch target already carries the booted content. Callers use it to report
// a no-op in plain words instead of treating the switch as staged.
const SameContentNotice = "already on this content"

// AlreadyOnContent reports whether a helper result line is the no-op notice
// from SameContentNotice.
func AlreadyOnContent(line string) bool {
	return strings.Contains(line, SameContentNotice)
}

// FactoryResetArgs returns the argv that replaces the running deployment
// with a fresh install of the same image, discarding every local change:
// `bootc install reset`.
//
// `--experimental` is required by bootc itself — this reset path is not
// stabilized upstream — and ChairLift does not hide that from the argv or
// from the confirmation dialog that must be shown before this ever runs
// (pageview.FactoryResetConfirmation). `--apply` is deliberately absent:
// bootc documents it as "Restart or reboot into the new target image.
// Currently, this option always reboots", so carrying it rebooted the
// machine the moment the user authenticated, discarding unsaved work, while
// every user-facing string promises the reset applies at the next restart.
// Without it bootc prepares the fresh deployment and the user restarts when
// ready. Like Restart and Rollback this takes no caller-supplied value: a
// factory reset has exactly one target, the image already booted.
func FactoryResetArgs() []string {
	return []string{"install", "reset", "--experimental"}
}

// AutoUpdateArgs returns the ordered systemctl argv lists that turn automatic
// background updates on or off. ok is false for any other command.
//
// Enabling takes two steps because "off" has two representations on disk: a
// disabled timer and a masked one. bluefinctl's "manual" strategy and its
// "focus mode" both mask the unit, so enabling must unmask before it can
// enable, or a machine that had ever been set to manual would silently refuse
// to turn automatic updates back on. Disabling masks rather than merely
// disabling, so that a package upgrade re-running `systemctl preset` cannot
// quietly re-enable something the user turned off.
//
// Every unattended trigger of uupd.service is covered, not just the timer the
// switch reports: autoupdate.ResumeTimerUnit fires the same service after
// every resume. Disabling masks it with --now, which also stops a timer
// already armed by a resume; systemctl masks and stops a unit that is absent
// without error, so images that do not ship it still succeed. Enabling only
// unmasks it: its enablement links are never removed, so unmasking restores
// exactly what the image (or the user) had, without trying to enable a unit
// an image may not ship.
//
// The unit names are fixed in autoupdate rather than passed in: a
// caller-supplied unit would let an authenticated user enable or mask any
// systemd unit on the machine.
func AutoUpdateArgs(command string) ([][]string, bool) {
	switch command {
	case CommandAutoEnable:
		return [][]string{
			{"unmask", autoupdate.TimerUnit},
			{"enable", "--now", autoupdate.TimerUnit},
			{"unmask", autoupdate.ResumeTimerUnit},
		}, true
	case CommandAutoDisable:
		return [][]string{
			{"disable", "--now", autoupdate.TimerUnit},
			{"mask", autoupdate.TimerUnit},
			{"mask", "--now", autoupdate.ResumeTimerUnit},
		}, true
	default:
		return nil, false
	}
}

// SwitchArgs returns the complete `bootc` argv for switching this host to
// the invocation's channel, given the running image descriptor. ok is false
// when the descriptor offers no counterpart tag, which the helper reports as
// a refusal rather than executing a guessed reference.
//
// --enforce-container-sigpolicy is included deliberately. bluefinctl's two
// call sites disagree — its `toggle-testing` CLI command passes the flag
// while its TUI channel switch does not — and ChairLift takes the stricter
// one, so a channel switch cannot silently drop signature enforcement.
func SwitchArgs(info imageinfo.Info, channel imageinfo.Channel) ([]string, bool) {
	target, ok := info.SwitchTarget(channel)
	if !ok {
		return nil, false
	}
	return []string{"switch", "--enforce-container-sigpolicy", target}, true
}

// TargetUID returns the numeric uid the helper must act on, parsed from the
// PKEXEC_UID environment variable pkexec sets to the *invoking* session's
// uid. Reading the identity from the environment pkexec controls — rather
// than from argv, which the caller controls — is what keeps
// `pkexec chairlift-helper dx-enable` from being usable to add an
// arbitrary account to the privileged developer groups.
//
// An absent, empty, non-numeric, or negative value is rejected. uid 0 is
// rejected too: adding root to the developer groups is never the intent, and
// a PKEXEC_UID of 0 means the helper was invoked outside a pkexec session.
func TargetUID(pkexecUID string) (int, error) {
	if pkexecUID == "" {
		return 0, fmt.Errorf("PKEXEC_UID is not set; this helper must be invoked through pkexec")
	}
	uid, err := strconv.Atoi(pkexecUID)
	if err != nil {
		return 0, fmt.Errorf("PKEXEC_UID %q is not a number", pkexecUID)
	}
	if uid <= 0 {
		return 0, fmt.Errorf("PKEXEC_UID %d is not an unprivileged user", uid)
	}
	return uid, nil
}

// GroupArgs returns the argv for adding or removing username from group.
// Adding uses `usermod -aG` and removing uses `gpasswd -d`, matching
// bluefinctl's enable_devmode/disable_devmode exactly. ok is false for any
// command other than the two dx subcommands, and for an empty username or
// group, so a caller cannot turn this into a general-purpose group editor.
func GroupArgs(command, username, group string) (string, []string, bool) {
	if username == "" || group == "" {
		return "", nil, false
	}
	switch command {
	case CommandDXEnable:
		return "usermod", []string{"-aG", group, username}, true
	case CommandDXDisable:
		return "gpasswd", []string{"-d", username, group}, true
	default:
		return "", nil, false
	}
}

// skippedGroupPrefix starts the line the helper writes to stderr for a
// developer group it could not change (usually one this image does not
// define). The GUI reads these lines back with SkippedGroups.
const skippedGroupPrefix = "skipped group "

// VirtualizationFailurePrefix marks a non-fatal virtual machine setup error
// written by chairlift-helper during dx-enable.
const VirtualizationFailurePrefix = "virtualization: "

// SkippedGroupLine formats the helper's report of a group it skipped.
func SkippedGroupLine(group string, err error) string {
	return fmt.Sprintf("%s%s: %v", skippedGroupPrefix, group, err)
}

// SkippedGroups returns, in DevGroups order, the developer groups the helper
// reported skipping in output. Only names in DevGroups are returned, so
// arbitrary helper output cannot inject text into the GUI's warning.
func SkippedGroups(output string) []string {
	reported := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), skippedGroupPrefix)
		if !ok {
			continue
		}
		if name, _, ok := strings.Cut(rest, ":"); ok {
			reported[name] = true
		}
	}
	var skipped []string
	for _, group := range DevGroups() {
		if reported[group] {
			skipped = append(skipped, group)
		}
	}
	return skipped
}

// VirtualizationFailure extracts the non-fatal setup error written by
// chairlift-helper. A missing marker means virtual machine setup succeeded.
func VirtualizationFailure(output string) error {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, VirtualizationFailurePrefix) {
			continue
		}
		detail := strings.TrimSpace(strings.TrimPrefix(line, VirtualizationFailurePrefix))
		if detail == "" {
			return fmt.Errorf("virtual machine setup failed")
		}
		return fmt.Errorf("virtual machine setup failed: %s", detail)
	}
	return nil
}

// AccessArgs grants only the one group authorized by each developer option.
// The username comes from PKEXEC_UID; no group or account arrives in argv.
func AccessArgs(command, username string) (string, []string, bool) {
	group, ok := AccessGroup(command)
	if username == "" || !ok {
		return "", nil, false
	}
	return "usermod", []string{"-aG", group, username}, true
}

// AccessGroup names the one group each developer option grants.
func AccessGroup(command string) (string, bool) {
	switch command {
	case CommandKVMEnable:
		return "kvm", true
	case CommandDockerEnable:
		return "docker", true
	default:
		return "", false
	}
}

// DockerArgs returns the systemctl argv that enables the image's own Docker
// units, or disables whichever units are installed. Stopping both socket and
// service prevents socket activation from undoing Disable. Enabling a
// Homebrew-installed runtime is EnableDocker's ordered sequence instead.
func DockerArgs(command string) ([]string, bool) {
	switch command {
	case CommandDockerEnable:
		return []string{"enable", "--now", "docker.socket", "docker.service"}, true
	case CommandDockerDisable:
		return []string{"disable", "--now", "docker.socket", "docker.service"}, true
	default:
		return nil, false
	}
}

// NetmonArgs returns the systemctl argv for the two network monitoring
// commands. The unit is fixed; none arrives in argv.
func NetmonArgs(command string) ([]string, bool) {
	switch command {
	case CommandNetmonEnable:
		return []string{"enable", "--now", netmon.Unit}, true
	case CommandNetmonDisable:
		return []string{"disable", "--now", netmon.Unit}, true
	default:
		return nil, false
	}
}
