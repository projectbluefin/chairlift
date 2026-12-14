package ubluehelper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// fakeDockerHost records every operation EnableDocker and UpdateDocker
// perform, in order, so a test can assert the exact privileged sequence.
type fakeDockerHost struct {
	calls []string

	imageUnits     bool
	selinux        bool
	tools          bool // restorecon and semanage installed
	equivalence    bool // the Root equivalence rule already exists
	equivalenceErr error
	// labels, when set, is LabelsResolve; nil leaves it unset.
	labels         func() (bool, error)
	localGroup     bool // docker already in /etc/group
	imageGroup     bool // ensure copies docker from the image database
	installed      bool
	installedErr   error
	installChanged bool
	installErr     error
	unitsChanged   bool
	removed        bool
	failRun        string // argv (space-joined) whose run fails
	unitsErr       error  // CheckUnits refusal
	restartDoneErr error
	running        bool  // containers running on the live daemon
	runningErr     error // container probe failure
	probes         int   // ContainersRunning calls
	state          DockerServiceState
	process        DockerProcess
	stateErr       error
}

func (f *fakeDockerHost) host() DockerHost {
	return DockerHost{
		ImageUnits:       f.imageUnits,
		SELinuxEnforcing: f.selinux,
		Restorecon:       f.tools,
		Semanage:         f.tools,
		HasEquivalence: func(context.Context) (bool, error) {
			f.calls = append(f.calls, "read equivalence")
			return f.equivalence, f.equivalenceErr
		},
		LabelsResolve: f.labelsResolve(),
		Root:          "/var/lib/chairlift/docker",
		UnitDir:       "/etc/systemd/system",
		IndexURL:      "https://formulae.brew.sh/api/formula.jws.json",
		Formulae:      []string{"docker-engine", "containerd"},
		Run: func(_ context.Context, _ io.Writer, name string, args ...string) error {
			argv := strings.Join(append([]string{name}, args...), " ")
			f.calls = append(f.calls, "run "+argv)
			if argv == f.failRun {
				return errors.New("exit status 1")
			}
			if argv == "groupadd -f -r docker" {
				f.localGroup = true
			}
			return nil
		},
		EnsureGroup: func(group string, dryRun bool) error {
			f.calls = append(f.calls, "ensure "+group)
			if f.imageGroup && !dryRun {
				f.localGroup = true
			}
			return nil
		},
		GroupExists: func(string) bool { return f.localGroup },
		RuntimeProbe: DockerRuntimeProbe{
			Service: func(context.Context) (DockerServiceState, error) {
				if f.state.LoadState == "" {
					return DockerServiceState{LoadState: "loaded", ActiveState: "inactive", SubState: "dead", MainPID: "0", NeedDaemonReload: "no"}, f.stateErr
				}
				return f.state, f.stateErr
			},
			Process: func(string) (DockerProcess, error) { return f.process, nil },
		},
		Install: func(ctx context.Context, admit func(context.Context, string) error) ([]byte, bool, error) {
			f.calls = append(f.calls, "install")
			if err := admit(ctx, "0123456789abcdef"); err != nil {
				return nil, false, err
			}
			if f.installErr != nil {
				return nil, false, f.installErr
			}
			return []byte(`{"Arch":"x86_64_linux"}`), f.installChanged, nil
		},
		RuntimeInstalled: func() (bool, error) {
			f.calls = append(f.calls, "read manifest")
			return f.installed, f.installedErr
		},
		WriteUnits: func() (bool, error) {
			f.calls = append(f.calls, "write units")
			return f.unitsChanged, nil
		},
		RemoveManagedUnits: func() (bool, error) {
			f.calls = append(f.calls, "remove managed units")
			return f.removed, nil
		},
		CheckUnits: func() error {
			f.calls = append(f.calls, "check units")
			return f.unitsErr
		},
		RestartDone: func(context.Context) error {
			f.calls = append(f.calls, "restart done")
			return f.restartDoneErr
		},
		ContainersRunning: func(context.Context) (bool, error) {
			f.probes++
			return f.running, f.runningErr
		},
	}
}

func (f *fakeDockerHost) labelsResolve() func(context.Context) (bool, error) {
	if f.labels == nil {
		return nil
	}
	return func(context.Context) (bool, error) {
		f.calls = append(f.calls, "lookup labels")
		return f.labels()
	}
}

func assertCalls(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestEnableDockerUsesTheImageUnitsWithoutInstalling(t *testing.T) {
	for _, removed := range []bool{false, true} {
		fake := &fakeDockerHost{imageUnits: true, removed: removed, localGroup: true}
		if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err != nil {
			t.Fatal(err)
		}
		want := []string{"remove managed units"}
		if removed {
			// A unit ChairLift wrote before the image shipped Docker would
			// shadow the image's own; systemd must forget it.
			want = append(want, "run systemctl daemon-reload")
		}
		want = append(want,
			"ensure docker",
			"run usermod -aG docker dev",
			"run systemctl enable --now docker.socket docker.service")
		assertCalls(t, fake.calls, want)
	}
}

func TestEnableDockerInstallsAndActivatesOnAFreshHost(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeDockerHost{installChanged: true}
	if err := EnableDocker(context.Background(), fake.host(), "dev", false, &out); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, fake.calls, []string{
		"check units",
		"read manifest",
		"install",
		"ensure docker",
		"run groupadd -f -r docker",
		"write units",
		"run systemctl daemon-reload",
		"run systemctl try-restart docker.service",
		"restart done",
		"run usermod -aG docker dev",
		"run systemctl enable --now docker.socket",
		"run systemctl start docker.service",
	})
	if !strings.Contains(out.String(), DockerRuntimePrefix+`{"Arch":"x86_64_linux"}`+"\n") ||
		!strings.Contains(out.String(), "docker runtime changed=true\n") {
		t.Fatalf("output = %q, want the manifest line and changed=true", out.String())
	}
}

func TestEnableDockerCreatesTheGroupOnlyWhenNoDatabaseDefinesIt(t *testing.T) {
	tests := []struct {
		name               string
		local, image       bool
		wantEnsure, wantGA bool
	}{
		{name: "already local", local: true},
		{name: "copied from the image", image: true, wantEnsure: true},
		{name: "defined nowhere", wantEnsure: true, wantGA: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeDockerHost{localGroup: test.local, imageGroup: test.image}
			if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(fake.calls, "\n")
			if got := strings.Contains(joined, "ensure docker"); got != test.wantEnsure {
				t.Errorf("ensure called = %t, want %t", got, test.wantEnsure)
			}
			if got := strings.Contains(joined, "groupadd"); got != test.wantGA {
				t.Errorf("groupadd run = %t, want %t", got, test.wantGA)
			}
		})
	}
}

func TestEnableDockerLabelsTheRuntimeUnderSELinuxBeforeTheRestart(t *testing.T) {
	const add = "run semanage fcontext -a -e /usr/libexec/docker /var/lib/chairlift/docker"
	const relabel = "run restorecon -RF /var/lib/chairlift/docker"
	for _, test := range []struct {
		name                 string
		selinux, equivalence bool
		want                 []string
	}{
		{name: "not enforcing", want: nil},
		{name: "rule missing", selinux: true, want: []string{"read equivalence", add, relabel}},
		{name: "rule present", selinux: true, equivalence: true, want: []string{"read equivalence", relabel}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeDockerHost{selinux: test.selinux, tools: true, equivalence: test.equivalence, localGroup: true, installChanged: true}
			if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, call := range fake.calls {
				if call == "read equivalence" || strings.Contains(call, "semanage") || strings.Contains(call, "restorecon") {
					got = append(got, call)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("labelling = %v, want %v", got, test.want)
			}
			// The label must land before the daemon can start from the new files.
			if i := slices.Index(fake.calls, relabel); i >= 0 && fake.calls[i+1] != "run systemctl try-restart docker.service" {
				t.Fatalf("restorecon not followed by the restart: %v", fake.calls)
			}
		})
	}
}

func TestDockerRefusesAnEnforcingHostThatCannotLabelTheRuntime(t *testing.T) {
	fake := &fakeDockerHost{selinux: true, localGroup: true, installed: true}
	if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err == nil {
		t.Fatal("enable accepted an unlabellable runtime")
	}
	assertCalls(t, fake.calls, nil) // Nothing downloaded or written.
	if err := UpdateDocker(context.Background(), fake.host(), false, io.Discard); err == nil {
		t.Fatal("update accepted an unlabellable runtime")
	}
	assertCalls(t, fake.calls, []string{"read manifest"})
}

func TestEnableDockerLeavesARunningDaemonAloneWhenTheRuntimeIsUnchanged(t *testing.T) {
	fake := &fakeDockerHost{localGroup: true}
	if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, call := range fake.calls {
		if strings.Contains(call, "try-restart") {
			t.Fatalf("unchanged runtime restarted the daemon: %v", fake.calls)
		}
	}
}

func TestEnableDockerStopsAtTheFirstFailure(t *testing.T) {
	t.Run("install", func(t *testing.T) {
		fake := &fakeDockerHost{installErr: errors.New("signature mismatch")}
		err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "signature mismatch") {
			t.Fatalf("error = %v, want the install failure", err)
		}
		// A runtime that failed verification must not gain units, a group,
		// or a running daemon.
		assertCalls(t, fake.calls, []string{"check units", "read manifest", "install"})
	})
	t.Run("daemon-reload", func(t *testing.T) {
		fake := &fakeDockerHost{localGroup: true, failRun: "systemctl daemon-reload"}
		err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "systemctl daemon-reload") {
			t.Fatalf("error = %v, want the failing command named", err)
		}
		assertCalls(t, fake.calls, []string{"check units", "read manifest", "install", "write units", "run systemctl daemon-reload"})
	})
	t.Run("socket", func(t *testing.T) {
		fake := &fakeDockerHost{localGroup: true, failRun: "systemctl enable --now docker.socket"}
		if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err == nil {
			t.Fatal("socket failure reported success")
		}
		if last := fake.calls[len(fake.calls)-1]; last != "run systemctl enable --now docker.socket" {
			t.Fatalf("continued after the socket failed: %v", fake.calls)
		}
	})
}

func TestEnableDockerRefusesAnEmptyAccount(t *testing.T) {
	fake := &fakeDockerHost{}
	if err := EnableDocker(context.Background(), fake.host(), "", false, io.Discard); err == nil {
		t.Fatal("empty username accepted")
	}
	assertCalls(t, fake.calls, nil)
}

func TestEnableDockerDryRunIsOfflineAndWritesNothing(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeDockerHost{selinux: true, tools: true}
	if err := EnableDocker(context.Background(), fake.host(), "dev", true, &out); err != nil {
		t.Fatal(err)
	}
	// Only the read-only unit check and the dry-run group check may run.
	assertCalls(t, fake.calls, []string{"check units", "ensure docker"})
	want := "[DRY-RUN] would fetch and verify https://formulae.brew.sh/api/formula.jws.json\n" +
		"[DRY-RUN] would install Homebrew formulae docker-engine containerd into /var/lib/chairlift/docker\n" +
		"[DRY-RUN] would execute: groupadd [-f -r docker]\n" +
		"[DRY-RUN] would write /etc/systemd/system/docker.service and /etc/systemd/system/docker.socket\n" +
		"[DRY-RUN] would execute: systemctl [daemon-reload]\n" +
		"[DRY-RUN] would execute if Docker failed: systemctl [reset-failed docker.service docker.socket]\n" +
		"[DRY-RUN] would execute if not yet defined: semanage [fcontext -a -e /usr/libexec/docker /var/lib/chairlift/docker]\n" +
		"[DRY-RUN] would execute: restorecon [-RF /var/lib/chairlift/docker]\n" +
		"[DRY-RUN] would execute if the runtime changed: systemctl [try-restart docker.service]\n" +
		"[DRY-RUN] would execute: usermod [-aG docker dev]\n" +
		"[DRY-RUN] would execute: systemctl [enable --now docker.socket]\n" +
		"[DRY-RUN] would execute: systemctl [start docker.service]\n"
	if out.String() != want {
		t.Fatalf("dry-run output =\n%s\nwant\n%s", out.String(), want)
	}
}

func TestEnableDockerDryRunOnTheImageUnitsRemovesNothing(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeDockerHost{imageUnits: true, localGroup: true}
	if err := EnableDocker(context.Background(), fake.host(), "dev", true, &out); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, fake.calls, []string{"ensure docker"})
	if !strings.Contains(out.String(), "[DRY-RUN] would execute: systemctl [enable --now docker.socket docker.service]\n") {
		t.Fatalf("dry-run output = %q", out.String())
	}
}

func TestUpdateDockerHasNothingToUpdateWithoutAHomebrewRuntime(t *testing.T) {
	for _, fake := range []*fakeDockerHost{{imageUnits: true, installed: true}, {}} {
		for _, dryRun := range []bool{false, true} {
			var out bytes.Buffer
			fake.calls = nil
			if err := UpdateDocker(context.Background(), fake.host(), dryRun, &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != NoDockerRuntimeLine+"\n" {
				t.Fatalf("output = %q, want %q", out.String(), NoDockerRuntimeLine)
			}
			for _, call := range fake.calls {
				if call != "read manifest" {
					t.Fatalf("nothing to update, but ran %v", fake.calls)
				}
			}
		}
	}
}

func TestUpdateDockerReportsAnUnreadableManifest(t *testing.T) {
	fake := &fakeDockerHost{installedErr: errors.New("permission denied")}
	if err := UpdateDocker(context.Background(), fake.host(), false, io.Discard); err == nil {
		t.Fatal("unreadable manifest reported success")
	}
	assertCalls(t, fake.calls, []string{"read manifest"})
}

func TestUpdateDockerRestartsOnlyAChangedRuntime(t *testing.T) {
	tests := []struct {
		name                  string
		changed, unitsChanged bool
		selinux               bool
		wantRuns              []string
	}{
		{name: "current", wantRuns: nil},
		{name: "units repaired", unitsChanged: true, wantRuns: nil},
		{name: "current under SELinux", selinux: true, wantRuns: nil},
		{name: "runtime changed", changed: true, wantRuns: []string{"run systemctl try-restart docker.service", "restart done"}},
		{name: "runtime changed under SELinux", changed: true, selinux: true, wantRuns: []string{
			"read equivalence", "run semanage fcontext -a -e /usr/libexec/docker /var/lib/chairlift/docker",
			"run restorecon -RF /var/lib/chairlift/docker", "run systemctl try-restart docker.service", "restart done"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			fake := &fakeDockerHost{installed: true, installChanged: test.changed, unitsChanged: test.unitsChanged, selinux: test.selinux, tools: test.selinux}
			if err := UpdateDocker(context.Background(), fake.host(), false, &out); err != nil {
				t.Fatal(err)
			}
			want := []string{"read manifest", "check units", "write units"}
			if test.unitsChanged {
				want = append(want, "run systemctl daemon-reload")
			}
			want = append(want, "install")
			want = append(want, test.wantRuns...)
			assertCalls(t, fake.calls, want)
			if want := "docker runtime changed=" + map[bool]string{false: "false", true: "true"}[test.changed] + "\n"; !strings.Contains(out.String(), want) {
				t.Fatalf("output = %q, want %q", out.String(), want)
			}
		})
	}
}

func TestDockerDefersTheRestartWhileContainersMayBeRunning(t *testing.T) {
	tests := []struct {
		name       string
		running    bool
		runningErr error
		deferred   bool
	}{
		{name: "containers running", running: true, deferred: true},
		{name: "probe failed", runningErr: errors.New("timeout"), deferred: true},
		{name: "no containers", deferred: false},
	}
	for _, test := range tests {
		for _, command := range []string{"enable", "update"} {
			t.Run(test.name+"/"+command, func(t *testing.T) {
				var out bytes.Buffer
				fake := &fakeDockerHost{installed: true, localGroup: true, installChanged: true, running: test.running, runningErr: test.runningErr}
				var err error
				if command == "enable" {
					err = EnableDocker(context.Background(), fake.host(), "alice", false, &out)
				} else {
					err = UpdateDocker(context.Background(), fake.host(), false, &out)
				}
				if err != nil {
					t.Fatal(err)
				}
				if fake.probes != 1 {
					t.Fatalf("probes = %d, want 1", fake.probes)
				}
				restarted := slices.Contains(fake.calls, "run systemctl try-restart docker.service")
				done := slices.Contains(fake.calls, "restart done")
				said := strings.Contains(out.String(), DockerRestartDeferredLine+"\n")
				if restarted == test.deferred || done == test.deferred || said != test.deferred {
					t.Fatalf("restarted=%t done=%t deferred line=%t, want deferred=%t; calls %v", restarted, done, said, test.deferred, fake.calls)
				}
				if slices.Index(fake.calls, "write units") > slices.Index(fake.calls, "install") {
					t.Fatalf("existing unit was not prepared before installation: %v", fake.calls)
				}
			})
		}
	}
}

func TestDockerDoesNotProbeContainersForAnUnchangedRuntime(t *testing.T) {
	fake := &fakeDockerHost{installed: true, localGroup: true, running: true}
	if err := EnableDocker(context.Background(), fake.host(), "alice", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := UpdateDocker(context.Background(), fake.host(), false, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := UpdateDocker(context.Background(), fake.host(), true, io.Discard); err != nil {
		t.Fatal(err)
	}
	if fake.probes != 0 {
		t.Fatalf("probes = %d, want 0", fake.probes)
	}
}

func TestUpdateDockerDryRunIsOffline(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeDockerHost{installed: true}
	if err := UpdateDocker(context.Background(), fake.host(), true, &out); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, fake.calls, []string{"read manifest", "check units"})
	if !strings.Contains(out.String(), "[DRY-RUN] would fetch and verify ") ||
		!strings.Contains(out.String(), "[DRY-RUN] would execute if the runtime changed: systemctl [try-restart docker.service]\n") ||
		!strings.Contains(out.String(), "[DRY-RUN] would execute if Docker failed: systemctl [reset-failed docker.service docker.socket]\n") {
		t.Fatalf("dry-run output = %q", out.String())
	}
}

func TestDockerTimeoutsCoverTheDownload(t *testing.T) {
	for _, command := range []string{CommandDockerEnable, CommandDockerUpdate} {
		if got := Timeout(command); got != ImageSwitchTimeout {
			t.Errorf("Timeout(%s) = %v, want %v", command, got, ImageSwitchTimeout)
		}
	}
	// Disabling only stops units; it keeps the default budget.
	if got := Timeout(CommandDockerDisable); got != DefaultTimeout {
		t.Errorf("Timeout(docker-disable) = %v, want %v", got, DefaultTimeout)
	}
	if _, ok := DockerArgs(CommandDockerUpdate); ok {
		t.Error("docker-update must not map to a bare systemctl lifecycle argv")
	}
	if _, ok := AccessGroup(CommandDockerUpdate); ok {
		t.Error("docker-update must not grant any group")
	}
}

// An administrator's unit is refused before anything is downloaded, in every
// path that would otherwise install.
func TestDockerRefusesUnmanagedUnitsBeforeInstalling(t *testing.T) {
	refusal := errors.New("unmanaged unit")
	for _, dryRun := range []bool{false, true} {
		fake := &fakeDockerHost{unitsErr: refusal}
		if err := EnableDocker(context.Background(), fake.host(), "dev", dryRun, io.Discard); !errors.Is(err, refusal) {
			t.Fatalf("enable dryRun=%t: err = %v", dryRun, err)
		}
		assertCalls(t, fake.calls, []string{"check units"})

		fake = &fakeDockerHost{installed: true, unitsErr: refusal}
		if err := UpdateDocker(context.Background(), fake.host(), dryRun, io.Discard); !errors.Is(err, refusal) {
			t.Fatalf("update dryRun=%t: err = %v", dryRun, err)
		}
		assertCalls(t, fake.calls, []string{"read manifest", "check units"})
	}
}

// The restart-pending marker is cleared only after the restart succeeds, so
// a failed restart is retried by the next run.
func TestDockerRestartDoneFollowsOnlyASuccessfulRestart(t *testing.T) {
	restart := "systemctl try-restart docker.service"
	fake := &fakeDockerHost{localGroup: true, installChanged: true, failRun: restart}
	if err := EnableDocker(context.Background(), fake.host(), "dev", false, io.Discard); err == nil {
		t.Fatal("failed restart reported success")
	}
	fake2 := &fakeDockerHost{installed: true, installChanged: true, failRun: restart}
	if err := UpdateDocker(context.Background(), fake2.host(), false, io.Discard); err == nil {
		t.Fatal("failed restart reported success")
	}
	for _, calls := range [][]string{fake.calls, fake2.calls} {
		if slices.Contains(calls, "restart done") {
			t.Fatalf("marker cleared after a failed restart: %v", calls)
		}
	}
	fake3 := &fakeDockerHost{installed: true, installChanged: true, restartDoneErr: errors.New("read-only")}
	if err := UpdateDocker(context.Background(), fake3.host(), false, io.Discard); err == nil {
		t.Fatal("unclearable marker reported success")
	}
}

func TestDockerLegacyMigrationRefusesWithoutStoppingWorkloads(t *testing.T) {
	for _, command := range []string{"enable", "update"} {
		t.Run(command, func(t *testing.T) {
			fake := &fakeDockerHost{installed: true, unitsChanged: true,
				state:   DockerServiceState{LoadState: "loaded", ActiveState: "active", SubState: "running", MainPID: "123", InvocationID: strings.Repeat("a", 32), NeedDaemonReload: "no"},
				process: DockerProcess{Argv: []string{"/var/lib/chairlift/docker/current/bin/dockerd"}},
			}
			var err error
			if command == "enable" {
				err = EnableDocker(t.Context(), fake.host(), "dev", false, io.Discard)
			} else {
				err = UpdateDocker(t.Context(), fake.host(), false, io.Discard)
			}
			if !errors.Is(err, ErrDockerRuntimeMigration) {
				t.Fatalf("legacy daemon was not refused: %v", err)
			}
			want := []string{"read manifest", "check units", "write units", "run systemctl daemon-reload", "install"}
			if command == "enable" {
				want[0], want[1] = want[1], want[0]
			}
			assertCalls(t, fake.calls, want)
			if fake.probes != 0 {
				t.Fatal("legacy migration consulted workloads instead of preserving the daemon")
			}
		})
	}
}

func TestDockerRuntimePreparationRetriesAFailedReload(t *testing.T) {
	fake := &fakeDockerHost{installed: true, state: DockerServiceState{NeedDaemonReload: "yes", LoadState: "loaded"}, failRun: "systemctl daemon-reload"}
	if err := UpdateDocker(t.Context(), fake.host(), false, io.Discard); err == nil {
		t.Fatal("failed reload accepted")
	}
	assertCalls(t, fake.calls, []string{"read manifest", "check units", "write units", "run systemctl daemon-reload"})
}

func TestDockerRecoversFailedManagedUnitsBeforeRetrying(t *testing.T) {
	for _, command := range []string{"enable", "update"} {
		for _, failReset := range []bool{false, true} {
			t.Run(command+"/reset-fails="+map[bool]string{false: "false", true: "true"}[failReset], func(t *testing.T) {
				fake := &fakeDockerHost{installed: true, localGroup: true, unitsChanged: true,
					state: DockerServiceState{LoadState: "loaded", ActiveState: "failed", SubState: "failed", MainPID: "0", NeedDaemonReload: "no"},
				}
				const reset = "systemctl reset-failed docker.service docker.socket"
				if failReset {
					fake.failRun = reset
				}
				var err error
				if command == "enable" {
					err = EnableDocker(t.Context(), fake.host(), "dev", false, io.Discard)
				} else {
					err = UpdateDocker(t.Context(), fake.host(), false, io.Discard)
				}
				if failReset != (err != nil) {
					t.Fatalf("reset-fails=%t: err=%v", failReset, err)
				}
				want := []string{"read manifest", "check units", "write units", "run systemctl daemon-reload", "run " + reset}
				if command == "enable" {
					want[0], want[1] = want[1], want[0]
				}
				if !failReset {
					want = append(want, "install")
					if command == "enable" {
						want = append(want, "run usermod -aG docker dev", "run systemctl enable --now docker.socket", "run systemctl start docker.service")
					}
				}
				assertCalls(t, fake.calls, want)
				if fake.probes != 0 {
					t.Fatal("an unchanged runtime restart was attempted during failure recovery")
				}
			})
		}
	}
}

// utahSemanageStderr is what `semanage fcontext -l -C` printed on earlier Utah
// builds (testing-20261117-d9e5ebb), whose semanage.conf sets
// store-root=/usr/lib/selinux on the read-only /usr (projectbluefin/utah#551).
const utahSemanageStderr = "ValueError: SELinux policy is not managed or store cannot be accessed.\n"

// utahSemanageReadLockStderr is what `semanage fcontext -l -C` prints on Utah
// once /usr/lib/selinux/targeted exists on the read-only /usr
// (testing-20261207-22ee0fb, #984): libsemanage fails opening semanage.read.LOCK.
const utahSemanageReadLockStderr = "libsemanage.semanage_get_lock: Could not open direct read lock at /usr/lib/selinux/targeted/semanage.read.LOCK. (Read-only file system).\n" +
	"libsemanage.enter_ro: could not get the active lock (Read-only file system).\n" +
	"libsemanage.enter_ro: could not enter read-only section (Read-only file system).\n" +
	"OSError: Read-only file system\n"

func TestSemanageStoreUnmanagedMatchesOnlyTheStoreRefusal(t *testing.T) {
	for _, stderr := range []string{
		utahSemanageStderr,
		utahSemanageReadLockStderr,
		"OSError: [Errno 30] Read-only file system\n",
	} {
		if !SemanageStoreUnmanaged([]byte(stderr)) {
			t.Fatalf("Utah's semanage refusal was not recognised: %q", stderr)
		}
	}
	for _, stderr := range []string{"", "ValueError: File context for /x already defined\n", "libsemanage.semanage_direct_commit: ...\n"} {
		if SemanageStoreUnmanaged([]byte(stderr)) {
			t.Fatalf("%q classified as an unmanaged store", stderr)
		}
	}
}

func TestSemanageEquivalenceClassifiesReadOnlyAndUnmanagedStores(t *testing.T) {
	const dockerRoot = "/var/lib/chairlift/docker"
	utahConf := []byte("module-store = direct\nstore-root=/usr/lib/selinux\n")
	exitWithStderr := func(stderr string) error {
		_, err := exec.Command("/bin/sh", "-c", `printf '%s' "$1" >&2; exit 1`, "sh", stderr).Output()
		if err == nil {
			t.Fatal("expected non-zero exit")
		}
		return err
	}

	t.Run("utah read-lock EROFS names read-only store-root", func(t *testing.T) {
		var checkedRoot string
		_, err := SemanageEquivalence(nil, exitWithStderr(utahSemanageReadLockStderr), dockerRoot, utahConf, func(root string) error {
			checkedRoot = root
			return syscall.EROFS
		})
		if checkedRoot != "/usr/lib/selinux" {
			t.Fatalf("checked store-root = %q, want /usr/lib/selinux", checkedRoot)
		}
		if !errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.Contains(err.Error(), "store-root /usr/lib/selinux is on a read-only file system") {
			t.Fatalf("error = %v, want read-only store-root refusal", err)
		}
	})

	t.Run("read-only stderr still names read-only store-root when access returns ENOENT", func(t *testing.T) {
		_, err := SemanageEquivalence(nil, exitWithStderr(utahSemanageReadLockStderr), dockerRoot, utahConf, func(string) error {
			return syscall.ENOENT
		})
		if !errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.Contains(err.Error(), "store-root /usr/lib/selinux is on a read-only file system") {
			t.Fatalf("error = %v, want read-only store-root refusal", err)
		}
	})

	t.Run("unmanaged stderr without EROFS names store-root", func(t *testing.T) {
		_, err := SemanageEquivalence(nil, exitWithStderr(utahSemanageStderr), dockerRoot, utahConf, func(string) error {
			return syscall.ENOENT
		})
		if !errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.HasSuffix(err.Error(), "(store-root /usr/lib/selinux)") {
			t.Fatalf("error = %v, want unmanaged store-root refusal", err)
		}
	})

	t.Run("non-English or unfamiliar semanage exit on EROFS store-root is still unmanaged", func(t *testing.T) {
		_, err := SemanageEquivalence(nil, exitWithStderr("OSError: Das Dateisystem ist nur lesbar\n"), dockerRoot, utahConf, func(string) error {
			return syscall.EROFS
		})
		if !errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.Contains(err.Error(), "store-root /usr/lib/selinux is on a read-only file system") {
			t.Fatalf("error = %v, want read-only store-root refusal", err)
		}
	})

	t.Run("missing rule on EROFS store-root is refused even if listing succeeded", func(t *testing.T) {
		_, err := SemanageEquivalence([]byte("/other = /usr/libexec/docker\n"), nil, dockerRoot, utahConf, func(string) error {
			return syscall.EROFS
		})
		if !errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.Contains(err.Error(), "store-root /usr/lib/selinux is on a read-only file system") {
			t.Fatalf("error = %v, want read-only store-root refusal", err)
		}
	})

	t.Run("existing equivalence succeeds even on EROFS store-root", func(t *testing.T) {
		defined, err := SemanageEquivalence([]byte(dockerRoot+" = "+SELinuxSource+"\n"), nil, dockerRoot, utahConf, func(string) error {
			return syscall.EROFS
		})
		if err != nil || !defined {
			t.Fatalf("SemanageEquivalence = %t, %v; want true, nil", defined, err)
		}
	})

	t.Run("writable store reports presence and preserves unrelated failures", func(t *testing.T) {
		defined, err := SemanageEquivalence([]byte(""), nil, dockerRoot, nil, func(string) error { return nil })
		if err != nil || defined {
			t.Fatalf("absent rule = %t, %v; want false, nil", defined, err)
		}
		_, err = SemanageEquivalence(nil, exitWithStderr("boom\n"), dockerRoot, nil, func(string) error { return nil })
		if err == nil || errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.HasSuffix(err.Error(), ": boom") {
			t.Fatalf("unrelated failure = %v, want generic error with stderr", err)
		}
		if _, err := SemanageEquivalence(nil, exec.ErrNotFound, dockerRoot, utahConf, func(string) error { return syscall.EROFS }); !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("non-ExitError = %v, want exec.ErrNotFound", err)
		}
	})
}

func TestSemanageStoreRootReadsTheTopLevelKey(t *testing.T) {
	utah := "module-store = direct\nexpand-check=0\n[sefcontext_compile]\npath = /usr/sbin/sefcontext_compile\nargs = -r $@\n[end]\nstore-root=/usr/lib/selinux\n"
	for conf, want := range map[string]string{
		utah:                  "/usr/lib/selinux",
		"# store-root=/x\n":   DefaultSemanageStoreRoot,
		"":                    DefaultSemanageStoreRoot,
		" store-root = /y \n": "/y",
		"store-root=\n":       DefaultSemanageStoreRoot,
	} {
		if got := SemanageStoreRoot([]byte(conf)); got != want {
			t.Errorf("SemanageStoreRoot(%q) = %q, want %q", conf, got, want)
		}
	}
}

func TestEquivalentLabelsComparesEveryProbe(t *testing.T) {
	const root = "/var/lib/chairlift/docker"
	// Utah without the rule, as matchpathcon reports it.
	utah := func(path string) (string, error) {
		switch {
		case path == SELinuxSource:
			return "system_u:object_r:bin_t:s0", nil
		case strings.HasPrefix(path, SELinuxSource+"/"):
			return "system_u:object_r:container_runtime_exec_t:s0", nil
		default:
			return "system_u:object_r:var_lib_t:s0", nil
		}
	}
	// The same policy with root substituted by SELinuxSource, which is what
	// a local or image-shipped equivalence does.
	substituted := func(path string) (string, error) {
		if rest, ok := strings.CutPrefix(path, root); ok {
			path = SELinuxSource + rest
		}
		return utah(path)
	}
	// Only the root directory matches; the binaries would stay var_lib_t.
	partial := func(path string) (string, error) {
		if path == root {
			path = SELinuxSource
		}
		return utah(path)
	}
	for name, test := range map[string]struct {
		lookup func(string) (string, error)
		want   bool
	}{
		"utah without the rule": {utah, false},
		"equivalence in place":  {substituted, true},
		"only the root matches": {partial, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := EquivalentLabels(root, test.lookup)
			if err != nil || got != test.want {
				t.Fatalf("EquivalentLabels = %t, %v; want %t", got, err, test.want)
			}
		})
	}
	lookupErr := errors.New("matchpathcon: not found")
	if _, err := EquivalentLabels(root, func(string) (string, error) { return "", lookupErr }); !errors.Is(err, lookupErr) {
		t.Fatalf("lookup failure = %v, want it reported", err)
	}
}

func TestEnableDockerRefusesAnUnmanagedSELinuxStoreBeforeDownloading(t *testing.T) {
	storeErr := fmt.Errorf("%w: store-root /usr/lib/selinux is on a read-only file system", ErrSELinuxStoreUnmanaged)
	fake := &fakeDockerHost{selinux: true, tools: true, equivalenceErr: storeErr, installChanged: true,
		labels: func() (bool, error) { return false, nil }}
	err := EnableDocker(t.Context(), fake.host(), "dev", false, io.Discard)
	if !errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.HasPrefix(err.Error(), DockerSELinuxStorePrefix) {
		t.Fatalf("error = %v, want the unmanaged-store refusal at the start of the message", err)
	}
	if !strings.Contains(err.Error(), "/usr/lib/selinux is on a read-only file system") {
		t.Fatalf("error = %v, lost the store-root detail", err)
	}
	// Nothing downloaded, written, or started for a runtime that could not run.
	assertCalls(t, fake.calls, []string{"lookup labels", "read equivalence"})
}

func TestEnableDockerKeepsOtherSemanageFailuresGeneric(t *testing.T) {
	fake := &fakeDockerHost{selinux: true, tools: true, equivalenceErr: errors.New("exit status 1: boom")}
	err := EnableDocker(t.Context(), fake.host(), "dev", false, io.Discard)
	if err == nil || errors.Is(err, ErrSELinuxStoreUnmanaged) || !strings.Contains(err.Error(), "reading SELinux file contexts: exit status 1: boom") {
		t.Fatalf("error = %v, want the generic read failure", err)
	}
	assertCalls(t, fake.calls, []string{"read equivalence"})
}

func TestEnableDockerSkipsTheRuleOnlyWhenTheLabelsAlreadyResolve(t *testing.T) {
	const add = "run semanage fcontext -a -e /usr/libexec/docker /var/lib/chairlift/docker"
	const relabel = "run restorecon -RF /var/lib/chairlift/docker"
	for _, test := range []struct {
		name     string
		labels   func() (bool, error)
		storeErr error
		want     []string
	}{
		{name: "labels resolve, store unmanaged", labels: func() (bool, error) { return true, nil }, storeErr: ErrSELinuxStoreUnmanaged,
			want: []string{"lookup labels", relabel}},
		{name: "labels differ", labels: func() (bool, error) { return false, nil },
			want: []string{"lookup labels", "read equivalence", add, relabel}},
		{name: "lookup unavailable", labels: func() (bool, error) { return false, errors.New("matchpathcon missing") },
			want: []string{"lookup labels", "read equivalence", add, relabel}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			fake := &fakeDockerHost{selinux: true, tools: true, localGroup: true, installChanged: true, labels: test.labels, equivalenceErr: test.storeErr}
			if err := EnableDocker(t.Context(), fake.host(), "dev", false, &out); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, call := range fake.calls {
				if call == "lookup labels" || call == "read equivalence" || strings.Contains(call, "semanage") || strings.Contains(call, "restorecon") {
					got = append(got, call)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("labelling = %v, want %v", got, test.want)
			}
			skipped := strings.Contains(out.String(), "no equivalence rule needed")
			if skipped != !slices.Contains(got, "read equivalence") {
				t.Fatalf("skip logged = %t for calls %v; output %q", skipped, got, out.String())
			}
		})
	}
}

func TestUpdateDockerReadsTheSELinuxStoreOnlyForAChangedRuntime(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) {
		fake := &fakeDockerHost{installed: true, selinux: true, tools: true, equivalenceErr: ErrSELinuxStoreUnmanaged}
		if err := UpdateDocker(t.Context(), fake.host(), false, io.Discard); err != nil {
			t.Fatalf("an update that installs nothing failed on the store: %v", err)
		}
		assertCalls(t, fake.calls, []string{"read manifest", "check units", "write units", "install"})
	})
	t.Run("changed", func(t *testing.T) {
		fake := &fakeDockerHost{installed: true, installChanged: true, selinux: true, tools: true, equivalenceErr: ErrSELinuxStoreUnmanaged}
		if err := UpdateDocker(t.Context(), fake.host(), false, io.Discard); !errors.Is(err, ErrSELinuxStoreUnmanaged) {
			t.Fatalf("error = %v, want the unmanaged-store refusal", err)
		}
		// The daemon is not restarted onto a set that was never labelled.
		assertCalls(t, fake.calls, []string{"read manifest", "check units", "write units", "install", "read equivalence"})
	})
}
