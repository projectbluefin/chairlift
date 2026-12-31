package ublue

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/projectbluefin/chairlift/internal/bootc"
	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
	"github.com/projectbluefin/chairlift/internal/journal"
	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/ubluehelper"
)

// journalledArgv runs call under dry-run with journalling enabled and
// returns the argv ChairLift assembled for the pkexec boundary.
//
// Dry-run is the right seam for the exported mutation functions: unlike
// runHelper they bind pkexec.Command themselves, so there is no
// path parameter to point at a stand-in. Under dry-run nothing is spawned at
// all, yet the journal still records the exact argv a live run would have
// executed — which is the contract these functions own. Every one of them is
// irreversible on a real host (FactoryReset destroys local state, Restart
// ends the session), so the test must never reach a real pkexec.
func journalledArgv(t *testing.T, call func(context.Context) error) journal.Entry {
	t.Helper()

	path := filepath.Join(t.TempDir(), "journal.jsonl")
	t.Setenv(journal.PathEnv, path)
	journal.Reset()
	t.Cleanup(journal.Reset)

	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })

	if err := call(context.Background()); err != nil {
		t.Fatalf("call error = %v, want nil under dry-run", err)
	}

	entries := readJournal(t, path)
	if len(entries) != 1 {
		t.Fatalf("journal has %d entries, want exactly 1", len(entries))
	}
	return entries[0]
}

// Each exported action must send exactly one fixed command word, and the
// helper must derive everything else itself. Sending the wrong word here is
// not a cosmetic bug: dx-enable instead of dx-disable grants a privilege the
// user asked to drop, and factory-reset is unrecoverable.
func TestExportedActionsSendTheirOwnCommandWord(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context) error
		wantArgs []string
	}{
		{
			name:     "SwitchChannel stable",
			call:     func(ctx context.Context) error { _, err := SwitchChannel(ctx, imageinfo.ChannelStable); return err },
			wantArgs: []string{ubluehelper.CommandChannelSwitch, "stable"},
		},
		{
			name:     "SwitchChannel testing",
			call:     func(ctx context.Context) error { _, err := SwitchChannel(ctx, imageinfo.ChannelTesting); return err },
			wantArgs: []string{ubluehelper.CommandChannelSwitch, "testing"},
		},
		{
			name:     "SetDeveloperMode enabled",
			call:     func(ctx context.Context) error { _, err := SetDeveloperMode(ctx, true); return err },
			wantArgs: []string{ubluehelper.CommandDXEnable},
		},
		{
			name:     "SetDeveloperMode disabled",
			call:     func(ctx context.Context) error { _, err := SetDeveloperMode(ctx, false); return err },
			wantArgs: []string{ubluehelper.CommandDXDisable},
		},
		{name: "EnableKVMAccess", call: EnableKVMAccess, wantArgs: []string{ubluehelper.CommandKVMEnable}},
		{
			name:     "SetDocker enabled",
			call:     func(ctx context.Context) error { return SetDocker(ctx, true) },
			wantArgs: []string{ubluehelper.CommandDockerEnable},
		},
		{
			name:     "SetDocker disabled",
			call:     func(ctx context.Context) error { return SetDocker(ctx, false) },
			wantArgs: []string{ubluehelper.CommandDockerDisable},
		},
		{name: "UpdateDocker", call: UpdateDocker, wantArgs: []string{ubluehelper.CommandDockerUpdate}},
		{
			name:     "SetNetworkMonitoring enabled",
			call:     func(ctx context.Context) error { return SetNetworkMonitoring(ctx, true) },
			wantArgs: []string{ubluehelper.CommandNetmonEnable},
		},
		{
			name:     "SetNetworkMonitoring disabled",
			call:     func(ctx context.Context) error { return SetNetworkMonitoring(ctx, false) },
			wantArgs: []string{ubluehelper.CommandNetmonDisable},
		},
		{
			name:     "Restart",
			call:     Restart,
			wantArgs: []string{ubluehelper.CommandRestart},
		},
		{
			name:     "Rollback",
			call:     func(ctx context.Context) error { _, err := Rollback(ctx); return err },
			wantArgs: []string{ubluehelper.CommandRollback},
		},
		{
			name:     "FactoryReset",
			call:     FactoryReset,
			wantArgs: []string{ubluehelper.CommandFactoryReset},
		},
		{
			name:     "SetAutomaticUpdates enabled",
			call:     func(ctx context.Context) error { return SetAutomaticUpdates(ctx, true) },
			wantArgs: []string{ubluehelper.CommandAutoEnable},
		},
		{
			name:     "SetAutomaticUpdates disabled",
			call:     func(ctx context.Context) error { return SetAutomaticUpdates(ctx, false) },
			wantArgs: []string{ubluehelper.CommandAutoDisable},
		},
		{
			name:     "SwitchDriver standard",
			call:     func(ctx context.Context) error { _, err := SwitchDriver(ctx, imageinfo.DriverStandard); return err },
			wantArgs: []string{ubluehelper.CommandDriverSwitch, string(imageinfo.DriverStandard)},
		},
		{
			name:     "SwitchDriver nvidia",
			call:     func(ctx context.Context) error { _, err := SwitchDriver(ctx, imageinfo.DriverNVIDIA); return err },
			wantArgs: []string{ubluehelper.CommandDriverSwitch, string(imageinfo.DriverNVIDIA)},
		},
		{
			name:     "SwitchDriver nvidia-open",
			call:     func(ctx context.Context) error { _, err := SwitchDriver(ctx, imageinfo.DriverNVIDIAOpen); return err },
			wantArgs: []string{ubluehelper.CommandDriverSwitch, string(imageinfo.DriverNVIDIAOpen)},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			entry := journalledArgv(t, test.call)

			want := append([]string{pkexec.Command, HelperPath}, test.wantArgs...)
			want = append(want, "--dry-run")
			if !reflect.DeepEqual(entry.WouldRun, want) {
				t.Fatalf("assembled argv = %v, want %v", entry.WouldRun, want)
			}
			if entry.Action != test.wantArgs[0] {
				t.Errorf("journalled action = %q, want %q", entry.Action, test.wantArgs[0])
			}
			if entry.Suppressed != journal.SuppressedDryRun {
				t.Errorf("suppressed = %q, want %q", entry.Suppressed, journal.SuppressedDryRun)
			}
			for _, arg := range test.wantArgs {
				if strings.Contains(arg, "/") {
					t.Errorf("argument %q crosses the pkexec boundary as a path; the helper must derive paths itself", arg)
				}
			}
		})
	}
}

// Every command word the exported actions can emit must be one the
// privileged helper actually accepts. A word that is not in
// SupportedCommands is rejected at the far side of pkexec, so the user's
// action silently fails.
func TestEmittedCommandsAreAllHelperSupported(t *testing.T) {
	supported := make(map[string]bool)
	for _, command := range ubluehelper.SupportedCommands() {
		supported[command] = true
	}

	emitted := []string{
		ubluehelper.CommandChannelSwitch,
		ubluehelper.CommandDXEnable,
		ubluehelper.CommandDXDisable,
		ubluehelper.CommandRestart,
		ubluehelper.CommandRollback,
		ubluehelper.CommandFactoryReset,
		ubluehelper.CommandPin,
		ubluehelper.CommandUnpin,
		ubluehelper.CommandAutoEnable,
		ubluehelper.CommandAutoDisable,
		ubluehelper.CommandDriverSwitch,
		ubluehelper.CommandGamingSwitch,
		ubluehelper.CommandKVMEnable,
		ubluehelper.CommandDockerEnable,
		ubluehelper.CommandDockerDisable,
		ubluehelper.CommandDockerUpdate,
	}
	for _, command := range emitted {
		if !supported[command] {
			t.Errorf("ublue emits %q but the helper does not list it in SupportedCommands()", command)
		}
	}
}

// A channel word that is not stable or testing must be refused before
// anything reaches pkexec — no journal entry, no process.
func TestSwitchChannelRejectionNeverReachesTheHelper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	t.Setenv(journal.PathEnv, path)
	journal.Reset()
	t.Cleanup(journal.Reset)

	_, err := SwitchChannel(context.Background(), imageinfo.Channel("gts"))
	if err == nil {
		t.Fatal("SwitchChannel(\"gts\") error = nil, want a rejection")
	}
	var ublueErr *Error
	if !errors.As(err, &ublueErr) {
		t.Fatalf("SwitchChannel error type = %T, want *ublue.Error", err)
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Error("rejected channel produced a journal entry; it must be refused before the helper is invoked")
	}
}

func TestSwitchDriverRejectionNeverReachesTheHelper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.jsonl")
	t.Setenv(journal.PathEnv, path)
	journal.Reset()
	t.Cleanup(journal.Reset)

	_, err := SwitchDriver(context.Background(), imageinfo.Driver("nouveau"))
	if err == nil {
		t.Fatal("SwitchDriver(\"nouveau\") error = nil, want a rejection")
	}
	var ublueErr *Error
	if !errors.As(err, &ublueErr) {
		t.Fatalf("SwitchDriver error type = %T, want *ublue.Error", err)
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Error("rejected driver produced a journal entry; it must be refused before the helper is invoked")
	}
}

// A switch the helper reports as a same-content no-op exits 0, so the line it
// printed is the only signal that nothing was staged. Every image switch the
// GUI offers must pass that line through; a caller that drops it reports a
// restart that will apply nothing (#993).
func TestSameContentLinePassesThroughEveryImageSwitch(t *testing.T) {
	previousCommand := pkexecCommand
	t.Cleanup(func() { pkexecCommand = previousCommand })
	previousDryRun := dryrun.Enabled()
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(previousDryRun) })

	dir := t.TempDir()
	pkexecCommand = filepath.Join(dir, "fake-pkexec")
	const line = "already on this content: ghcr.io/projectbluefin/dakota:stable — nothing to switch\n"
	script := "#!/bin/sh\nprintf '%s' '" + line + "'\nexit 0\n"
	if err := os.WriteFile(pkexecCommand, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(journal.PathEnv, filepath.Join(dir, "journal.jsonl"))
	journal.Reset()
	t.Cleanup(journal.Reset)

	for _, test := range []struct {
		name string
		call func(context.Context) (string, error)
	}{
		{"SetGamingMode", func(ctx context.Context) (string, error) { return SetGamingMode(ctx, true) }},
		{"SwitchDriver", func(ctx context.Context) (string, error) { return SwitchDriver(ctx, imageinfo.DriverNVIDIA) }},
		{"SwitchChannel", func(ctx context.Context) (string, error) { return SwitchChannel(ctx, imageinfo.ChannelTesting) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.call(context.Background())
			if err != nil {
				t.Fatalf("%s error = %v, want the helper's no-op reported as success", test.name, err)
			}
			if !ubluehelper.AlreadyOnContent(got) {
				t.Fatalf("%s line = %q; want the helper's same-content notice", test.name, got)
			}
		})
	}
}

// DefaultContext bounds every helper invocation. An unbounded context would
// let a wedged bootc transaction hang the UI forever.
func TestDefaultContextCarriesTheDefaultDeadline(t *testing.T) {
	ctx, cancel := DefaultContext()
	defer cancel()

	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("DefaultContext returned a context with no deadline")
	}
	limit := ubluehelper.DefaultTimeout + AuthenticationAllowance
	remaining := time.Until(deadline)
	if remaining <= ubluehelper.DefaultTimeout || remaining > limit {
		t.Errorf("DefaultContext deadline in %v, want (%v, %v]", remaining, ubluehelper.DefaultTimeout, limit)
	}

	cancel()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Errorf("after cancel, ctx.Err() = %v, want context.Canceled", ctx.Err())
	}
}

// A channel switch, driver switch, pin, or unpin pulls a full image, the same
// transfer OS staging does, so the helper gives it at least the staging
// budget; at ten minutes a slow link had `bootc switch` killed mid-pull. The
// GUI's context must outlast the helper's, because its clock also covers the
// PolicyKit prompt and the helper should report its own outcome.
func TestSwitchTimeoutsCoverAFullImagePull(t *testing.T) {
	ctx, cancel := ImageSwitchContext()
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("ImageSwitchContext returned a context with no deadline")
	}
	gui := time.Until(deadline)

	// docker-enable and docker-update download the daemon's bottles, which a
	// slow link cannot finish in the default budget either.
	long := []string{
		ubluehelper.CommandChannelSwitch,
		ubluehelper.CommandDriverSwitch,
		ubluehelper.CommandGamingSwitch,
		ubluehelper.CommandPin,
		ubluehelper.CommandUnpin,
		ubluehelper.CommandDockerEnable,
		ubluehelper.CommandDockerUpdate,
		ubluehelper.CommandASUSEnable,
	}
	for _, command := range long {
		helper := ubluehelper.Timeout(command)
		if helper < bootc.DefaultTimeout {
			t.Errorf("ubluehelper.Timeout(%q) = %v, want at least bootc.DefaultTimeout %v", command, helper, bootc.DefaultTimeout)
		}
		if gui <= helper {
			t.Errorf("ImageSwitchContext deadline in %v does not outlast the helper's %v for %q", gui, helper, command)
		}
	}

	// Every other command keeps the default budget, which DefaultContext
	// outlasts (TestDefaultContextCarriesTheDefaultDeadline).
	for _, command := range ubluehelper.SupportedCommands() {
		if slices.Contains(long, command) {
			continue
		}
		if got := ubluehelper.Timeout(command); got != ubluehelper.DefaultTimeout {
			t.Errorf("ubluehelper.Timeout(%q) = %v, want %v", command, got, ubluehelper.DefaultTimeout)
		}
	}
}

// SetDescriptorOverride must redirect only the unprivileged descriptor read.
// It is dry-run-only by contract, so the test also pins that it changes what
// Detect reports without touching HelperPath or the command words.
func TestSetDescriptorOverrideRedirectsDetectOnly(t *testing.T) {
	t.Cleanup(func() { descriptorOverride = "" })

	path := filepath.Join(t.TempDir(), "image-info.json")
	descriptor := `{"image-name":"bluefin","image-tag":"stable","image-ref":"ostree-image-signed:docker://ghcr.io/ublue-os/bluefin:stable","image-vendor":"ublue-os"}`
	if err := os.WriteFile(path, []byte(descriptor), 0o644); err != nil {
		t.Fatalf("writing descriptor: %v", err)
	}

	SetDescriptorOverride(path)
	if descriptorOverride != path {
		t.Fatalf("descriptorOverride = %q, want %q", descriptorOverride, path)
	}

	status, err := Detect()
	if err != nil {
		t.Fatalf("Detect with override error = %v, want nil", err)
	}
	if !status.Available {
		t.Fatal("Detect with a valid overridden descriptor reported unavailable")
	}

	// The override is read-only: the privileged surface is untouched by it.
	if HelperPath != "/usr/bin/chairlift-helper" {
		t.Errorf("HelperPath = %q; the descriptor override must never influence the privileged path", HelperPath)
	}
}

// A missing override path must fall back to "unavailable", not to the real
// host descriptor — otherwise a broken walkthrough silently reports the
// developer's own machine.
func TestDescriptorOverridePointingAtNothingIsUnavailable(t *testing.T) {
	// Make the host look like a Bluefin-family system. A fallback to the
	// host descriptor would then report "available", so the test can catch
	// it on any machine, including a CI runner that has no descriptor.
	stubDetection(t, dakotaInfo, nil, nil)
	t.Cleanup(func() { descriptorOverride = "" })

	SetDescriptorOverride(filepath.Join(t.TempDir(), "absent.json"))

	status, err := Detect()
	if err != nil {
		t.Fatalf("Detect error = %v, want nil for an absent descriptor", err)
	}
	if status.Available {
		t.Error("Detect reported available for an absent overridden descriptor")
	}
}

// osUserGroups is the production value of the lookupGroups seam. The rest of
// the suite substitutes that seam, so the real implementation itself is
// never executed; this pins that it resolves the invoking user's groups
// without error on an ordinary account.
func TestOSUserGroupsResolvesInvokingUser(t *testing.T) {
	groups, err := osUserGroups()
	if err != nil {
		t.Skipf("user lookup unavailable in this environment: %v", err)
	}
	for _, group := range groups {
		if group == "" {
			t.Error("osUserGroups returned an empty group name")
		}
	}
}

// StatusCached must run detection at most once and keep returning the same
// answer: the image descriptor cannot change without a reboot, and the views
// layer calls it on every page build.
func TestStatusCachedDetectsOnceAndRepeats(t *testing.T) {
	calls := 0
	original := detectInfo
	detectInfo = func() (imageinfo.Info, error) {
		calls++
		return original()
	}
	t.Cleanup(func() { detectInfo = original })

	first := StatusCached()
	second := StatusCached()

	if !reflect.DeepEqual(first, second) {
		t.Errorf("StatusCached returned %+v then %+v; the cached status must be stable", first, second)
	}
	if calls > 1 {
		t.Errorf("StatusCached ran detection %d times, want at most 1", calls)
	}
}

// dockerMutations are every Docker action ChairLift sends across pkexec,
// with the one command word each must emit.
func dockerMutations() []struct {
	command string
	call    func(context.Context) error
} {
	return []struct {
		command string
		call    func(context.Context) error
	}{
		{ubluehelper.CommandDockerEnable, func(ctx context.Context) error { return SetDocker(ctx, true) }},
		{ubluehelper.CommandDockerDisable, func(ctx context.Context) error { return SetDocker(ctx, false) }},
		{ubluehelper.CommandDockerUpdate, UpdateDocker},
	}
}

func TestDockerMutationsUseFixedHelperAndPreserveAuthenticationFailures(t *testing.T) {
	for _, mutation := range dockerMutations() {
		for _, code := range []int{0, 1, 126, 127} {
			t.Run(mutation.command+"/"+strconv.Itoa(code), func(t *testing.T) {
				path := withJournalSink(t)
				fake := writeCustomFakePkexec(t, "#!/bin/sh\necho 'helper diagnostic' >&2\nexit "+strconv.Itoa(code)+"\n")
				previous := pkexecCommand
				pkexecCommand = fake
				t.Cleanup(func() { pkexecCommand = previous })
				err := mutation.call(context.Background())
				if (err == nil) != (code == 0) {
					t.Fatalf("helper exit %d returned %v", code, err)
				}
				if code != 0 {
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != code || !strings.Contains(err.Error(), "helper diagnostic") {
						t.Fatalf("lost original helper error: %v", err)
					}
					if pkexec.IsAuthDismissed(err) != (code == 126) {
						t.Fatalf("authentication failure misclassified: %v", err)
					}
				}
				command := mutation.command
				entries := readJournal(t, path)
				want := []string{fake, "/usr/bin/chairlift-helper", command}
				if len(entries) != 2 || !reflect.DeepEqual(entries[0].WouldRun, want) || entries[0].Action != command || entries[1].Action != command {
					t.Fatalf("Docker helper escaped fixed boundary/journal: %+v", entries)
				}
				outcome := journal.OutcomeSucceeded
				if code == 126 || code == 127 {
					outcome = journal.OutcomeRefused
				} else if code != 0 {
					outcome = journal.OutcomeFailed
				}
				if entries[1].Outcome != outcome {
					t.Fatalf("journal outcome = %+v, want %s", entries[1], outcome)
				}
			})
		}
	}
}

func TestDockerMutationsPreserveCancellation(t *testing.T) {
	for _, mutation := range dockerMutations() {
		withJournalSink(t)
		fake := writeCustomFakePkexec(t, "#!/bin/sh\nexit 0\n")
		previous := pkexecCommand
		pkexecCommand = fake
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := mutation.call(ctx)
		pkexecCommand = previous
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("%s lost cancellation: %v", mutation.command, err)
		}
	}
}
