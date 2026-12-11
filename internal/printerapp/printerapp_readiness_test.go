package printerapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObserveReadsTheUnit(t *testing.T) {
	_, calls := stubUnitDir(t)
	app := Select(Families()[0])

	got := Observe(app, true)
	want := Facts{Capable: true, UnitPresent: false}
	if got != want {
		t.Errorf("Observe before enable = %+v, want %+v", got, want)
	}

	if err := Enable(context.Background(), app); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	*calls = nil

	got = Observe(app, false)
	want = Facts{Capable: false, UnitPresent: true}
	if got != want {
		t.Errorf("Observe after enable = %+v, want %+v", got, want)
	}
	if len(*calls) != 0 {
		t.Errorf("Observe ran systemctl: %v — it must stay non-blocking", *calls)
	}
}

// stubListeners makes the readiness check see exactly these local addresses
// and removes its wait for a just-started application to bind.
func stubListeners(t *testing.T, hosts ...string) {
	t.Helper()
	previousHosts, previousGrace, previousPoll := listenerHosts, listenerGrace, listenerPoll
	listenerHosts = func(context.Context, int) ([]string, error) { return hosts, nil }
	listenerGrace, listenerPoll = 0, 0
	t.Cleanup(func() {
		listenerHosts, listenerGrace, listenerPoll = previousHosts, previousGrace, previousPoll
	})
}

func TestProbeActiveReturnsTheStateWordNotTheExitStatus(t *testing.T) {
	_, _ = stubUnitDir(t)
	stubListeners(t, "127.0.0.1")
	app := Select(Families()[1])

	cases := []struct {
		name    string
		output  string
		err     error
		want    string
		wantErr bool
	}{
		{name: "active exits zero", output: "active\n", want: "active"},
		// systemctl is-active exits 3 for inactive and failed; the word is
		// still the answer.
		{name: "inactive exits non-zero", output: "inactive", err: errors.New("exit status 3"), want: "inactive"},
		{name: "failed exits non-zero", output: "failed", err: errors.New("exit status 3"), want: "failed"},
		{name: "activating", output: "activating", err: errors.New("exit status 3"), want: "activating"},
		// No user manager: systemctl explains itself instead of answering.
		{name: "no bus", output: "Failed to connect to bus: No medium found", err: errors.New("exit status 1"), wantErr: true},
		{name: "silence", output: "", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var asked string
			runSystemctlOutput = func(_ context.Context, args ...string) (string, error) {
				asked = strings.Join(args, " ")
				return tc.output, tc.err
			}
			got, err := ProbeActive(context.Background(), app)
			if asked != "is-active "+app.ServiceName() {
				t.Errorf("ProbeActive asked %q, want %q", asked, "is-active "+app.ServiceName())
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ProbeActive = %q, nil; want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ProbeActive: %v", err)
			}
			if got != tc.want {
				t.Errorf("ProbeActive = %q, want %q", got, tc.want)
			}
		})
	}
}

// An old image on host networking binds 0.0.0.0 and unauthenticated IPP would
// be on the LAN: readiness stops the unit and never reports it ready.
func TestProbeActiveStopsAUnitListeningBeyondLoopback(t *testing.T) {
	_, calls := stubUnitDir(t)
	stubListeners(t, "0.0.0.0")
	app := Select(Families()[1])
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }

	word, err := ProbeActive(context.Background(), app)
	if word != "failed" {
		t.Errorf("ProbeActive = %q, want failed for a non-loopback listener", word)
	}
	if err == nil {
		t.Error("ProbeActive returned no error for a non-loopback listener")
	}
	if got, want := strings.Join(*calls, "|"), "stop "+app.ServiceName(); got != want {
		t.Errorf("systemctl calls = %q, want %q", got, want)
	}
	if state := Resolve(Facts{Capable: true, UnitPresent: true, Checked: true, Active: word}); state != StateFailed {
		t.Errorf("Resolve after the check = %v, want %v", state, StateFailed)
	}
}

// PAPPL bound to localhost may have one listener per address family; either
// loopback is acceptable, and both together are ready.
func TestProbeActiveAcceptsLoopbackListeners(t *testing.T) {
	_, calls := stubUnitDir(t)
	stubListeners(t, "127.0.0.1", "::1")
	app := Select(Families()[1])
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }

	word, err := ProbeActive(context.Background(), app)
	if err != nil || word != "active" {
		t.Fatalf("ProbeActive = %q, %v; want active on loopback", word, err)
	}
	if len(*calls) != 0 {
		t.Errorf("a loopback-only unit was stopped: %v", *calls)
	}
}

// The listener question is the safety boundary: a check that cannot be made
// must not leave the unit running unverified.
func TestProbeActiveStopsWhenListenersCannotBeChecked(t *testing.T) {
	_, calls := stubUnitDir(t)
	previous := listenerHosts
	listenerHosts = func(context.Context, int) ([]string, error) { return nil, errors.New("ss missing") }
	listenerGrace = 0
	t.Cleanup(func() { listenerHosts = previous; listenerGrace = 5 * time.Second })
	app := Select(Families()[1])
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }

	word, err := ProbeActive(context.Background(), app)
	if word != "failed" || err == nil {
		t.Errorf("ProbeActive = %q, %v; want failed when listeners cannot be read", word, err)
	}
	if got, want := strings.Join(*calls, "|"), "stop "+app.ServiceName(); got != want {
		t.Errorf("systemctl calls = %q, want %q", got, want)
	}
}

// PAPPL may bind one listener per address family. A loopback IPv4 listener
// next to a wildcard IPv6 one still serves the LAN, so every listener on the
// port is checked, not only the first.
func TestProbeActiveStopsWhenAnyListenerIsBeyondLoopback(t *testing.T) {
	for _, hosts := range [][]string{{"127.0.0.1", "0.0.0.0"}, {"::1", "::"}, {"127.0.0.1", "*"}} {
		t.Run(strings.Join(hosts, ","), func(t *testing.T) {
			_, calls := stubUnitDir(t)
			stubListeners(t, hosts...)
			app := Select(Families()[1])
			runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }

			word, err := ProbeActive(context.Background(), app)
			if word != "failed" || err == nil {
				t.Errorf("ProbeActive = %q, %v; want failed when one listener is not loopback", word, err)
			}
			if got, want := strings.Join(*calls, "|"), "stop "+app.ServiceName(); got != want {
				t.Errorf("systemctl calls = %q, want %q", got, want)
			}
		})
	}
}

// An active unit whose application never binds its port within the grace
// period is not ready, and its boundary is unproven, so it is stopped.
func TestProbeActiveStopsWhenNothingListensAfterTheGrace(t *testing.T) {
	_, calls := stubUnitDir(t)
	stubListeners(t)
	app := Select(Families()[1])
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }

	word, err := ProbeActive(context.Background(), app)
	if word != "failed" || err == nil {
		t.Errorf("ProbeActive = %q, %v; want failed when nothing listens", word, err)
	}
	if got, want := strings.Join(*calls, "|"), "stop "+app.ServiceName(); got != want {
		t.Errorf("systemctl calls = %q, want %q", got, want)
	}
}

// A just-started application binds after a moment: the check waits for it
// instead of stopping a unit that would have been ready.
func TestProbeActiveWaitsForALateLoopbackListener(t *testing.T) {
	_, calls := stubUnitDir(t)
	previousHosts, previousGrace, previousPoll := listenerHosts, listenerGrace, listenerPoll
	asked := 0
	listenerHosts = func(context.Context, int) ([]string, error) {
		asked++
		if asked < 3 {
			return nil, nil
		}
		return []string{"127.0.0.1"}, nil
	}
	listenerGrace, listenerPoll = time.Minute, time.Millisecond
	t.Cleanup(func() {
		listenerHosts, listenerGrace, listenerPoll = previousHosts, previousGrace, previousPoll
	})
	app := Select(Families()[1])
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }

	word, err := ProbeActive(context.Background(), app)
	if err != nil || word != "active" {
		t.Fatalf("ProbeActive = %q, %v; want active once the loopback listener binds", word, err)
	}
	if asked != 3 {
		t.Errorf("listeners read %d times, want 3", asked)
	}
	if len(*calls) != 0 {
		t.Errorf("a unit that bound loopback late was stopped: %v", *calls)
	}
}

// If stopping an unsafe unit also fails, the answer is still a failure and
// the error carries both the boundary problem and the stop failure.
func TestProbeActiveReportsAFailedStopOfAnUnsafeUnit(t *testing.T) {
	_, _ = stubUnitDir(t)
	stubListeners(t, "0.0.0.0")
	app := Select(Families()[1])
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "active", nil }
	stopErr := errors.New("no user manager")
	runSystemctl = func(context.Context, ...string) error { return stopErr }

	word, err := ProbeActive(context.Background(), app)
	if word != "failed" {
		t.Errorf("ProbeActive = %q, want failed", word)
	}
	if err == nil || !strings.Contains(err.Error(), "not loopback") || !strings.Contains(err.Error(), stopErr.Error()) {
		t.Errorf("ProbeActive error = %v; want the listener cause and the stop failure", err)
	}
}

func TestListenerHostsFromSSKeepsOnlyTheAppPort(t *testing.T) {
	output := strings.Join([]string{
		"LISTEN 0 4096 127.0.0.1:18030 0.0.0.0:*",
		"LISTEN 0 4096 [::1]:18030 [::]:*",
		"LISTEN 0 4096 0.0.0.0:180300 0.0.0.0:*",
		"LISTEN 0 4096 *:631 0.0.0.0:*",
	}, "\n")
	got := listenerHostsFromSS(output, 18030)
	want := []string{"127.0.0.1", "::1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("listenerHostsFromSS = %v, want %v", got, want)
	}

	wildcard := listenerHostsFromSS("LISTEN 0 4096 *:18030 *:*\nLISTEN 0 4096 [::]:18030 [::]:*", 18030)
	if strings.Join(wildcard, ",") != "*,::" {
		t.Errorf("listenerHostsFromSS wildcards = %v, want the wildcard addresses", wildcard)
	}
}

func TestWaitSettledLeavesTransitionalStatesAndStopsAtTheLimit(t *testing.T) {
	_, _ = stubUnitDir(t)
	stubListeners(t, "127.0.0.1")
	app := Select(Families()[2])
	previousPoll := settlePoll
	settlePoll = 0
	t.Cleanup(func() { settlePoll = previousPoll })

	answers := []string{"activating", "activating", "active"}
	asked := 0
	runSystemctlOutput = func(_ context.Context, _ ...string) (string, error) {
		word := answers[min(asked, len(answers)-1)]
		asked++
		return word, nil
	}
	got, err := WaitSettled(context.Background(), app, time.Minute)
	if err != nil || got != "active" || asked != 3 {
		t.Errorf("WaitSettled = %q, %v after %d probes; want active after 3", got, err, asked)
	}

	// Still activating at the limit: the last word is returned, not an
	// invented failure, and the probing stops.
	asked = 0
	runSystemctlOutput = func(_ context.Context, _ ...string) (string, error) {
		asked++
		return "activating", nil
	}
	got, err = WaitSettled(context.Background(), app, 0)
	if err != nil || got != "activating" || asked != 1 {
		t.Errorf("WaitSettled at limit = %q, %v after %d probes; want activating after 1", got, err, asked)
	}

	// systemctl that cannot answer is returned at once, not retried.
	asked = 0
	runSystemctlOutput = func(_ context.Context, _ ...string) (string, error) {
		asked++
		return "Failed to connect to bus", errors.New("exit status 1")
	}
	if _, err = WaitSettled(context.Background(), app, time.Minute); err == nil || asked != 1 {
		t.Errorf("WaitSettled on a failed probe: err=%v probes=%d; want an error after 1", err, asked)
	}
}

func TestResolveNeverReportsReadyFromUnitPresenceAlone(t *testing.T) {
	cases := []struct {
		name  string
		facts Facts
		want  State
		on    bool
	}{
		{name: "no podman", facts: Facts{}, want: StateUnavailable},
		{name: "no podman even with a unit", facts: Facts{UnitPresent: true, Checked: true, Active: "active"}, want: StateUnavailable},
		{name: "off", facts: Facts{Capable: true}, want: StateOff},
		{name: "unit present, not yet checked", facts: Facts{Capable: true, UnitPresent: true}, want: StateStarting, on: true},
		{name: "unit present, activating", facts: Facts{Capable: true, UnitPresent: true, Checked: true, Active: "activating"}, want: StateStarting, on: true},
		{name: "unit present, active", facts: Facts{Capable: true, UnitPresent: true, Checked: true, Active: "active"}, want: StateReady, on: true},
		{name: "unit present, failed", facts: Facts{Capable: true, UnitPresent: true, Checked: true, Active: "failed"}, want: StateFailed, on: true},
		{name: "unit present, inactive", facts: Facts{Capable: true, UnitPresent: true, Checked: true, Active: "inactive"}, want: StateFailed, on: true},
		{name: "unit present, check failed", facts: Facts{Capable: true, UnitPresent: true, Checked: true}, want: StateFailed, on: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Resolve(tc.facts)
			if got != tc.want {
				t.Errorf("Resolve(%+v) = %d, want %d", tc.facts, got, tc.want)
			}
			if got.On() != tc.on {
				t.Errorf("Resolve(%+v).On() = %v, want %v", tc.facts, got.On(), tc.on)
			}
		})
	}
}

// A unit written before signatures were checked still carries the registry
// auto-update label; one written by Enable today never does (#582).
func TestLegacyUnitRecognisesOnlyAutoUpdatingUnits(t *testing.T) {
	dir, _ := stubUnitDir(t)
	app := Select(Families()[0])

	if InstalledBeforeVerification(app) {
		t.Fatal("absent unit reported as installed before verification")
	}

	if err := Enable(context.Background(), app); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if InstalledBeforeVerification(app) {
		t.Fatal("verified unit reported as installed before verification")
	}

	legacy := strings.Replace(RenderUnit(app), "[Container]\n", "[Container]\nAutoUpdate = registry\n", 1)
	if err := os.WriteFile(filepath.Join(dir, app.UnitName()), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if !InstalledBeforeVerification(app) {
		t.Fatal("auto-updating unit not recognised as installed before verification")
	}

	if err := Enable(context.Background(), app); err != nil {
		t.Fatalf("re-Enable: %v", err)
	}
	if InstalledBeforeVerification(app) {
		t.Fatal("turning the family off and on again did not replace the auto-updating unit")
	}
}

// A unit that still publishes its port serves a broken setup page, so the row
// needs to say so; the current form does not.
func TestPublishedPortDetectionReadsTheUnitForm(t *testing.T) {
	dir, _ := stubUnitDir(t)
	app := Select(Families()[2])
	if InstalledWithPublishedPort(app) {
		t.Fatal("a missing unit reported a published port")
	}
	if err := os.WriteFile(filepath.Join(dir, app.UnitName()), []byte(RenderUnit(app)), 0o644); err != nil {
		t.Fatal(err)
	}
	if InstalledWithPublishedPort(app) {
		t.Error("the current host-network unit reported a published port")
	}
	legacy := strings.Replace(RenderUnit(app),
		"Network=host\nEnvironment=PRINTER_APP_LISTEN_HOSTNAME=localhost\n",
		"PublishPort=127.0.0.1:18040:18040\n", 1)
	if err := os.WriteFile(filepath.Join(dir, app.UnitName()), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if !InstalledWithPublishedPort(app) {
		t.Error("a published-port unit was not reported")
	}
}
