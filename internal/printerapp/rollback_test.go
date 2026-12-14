package printerapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedSetupPreservesUnitUntilServiceStops(t *testing.T) {
	for _, state := range []string{"active", "activating", ""} {
		t.Run(state, func(t *testing.T) {
			dir, _ := stubUnitDir(t)
			app := Select(Families()[0])
			startErr := errors.New("start did not finish")
			stopErr := errors.New("stop refused")
			runSystemctl = func(_ context.Context, args ...string) error {
				switch args[0] {
				case "start":
					return startErr
				case "stop":
					return stopErr
				}
				return nil
			}
			runSystemctlOutput = func(context.Context, ...string) (string, error) { return state, errors.New("state query failed") }
			err := Enable(context.Background(), app)
			if !errors.Is(err, startErr) || !errors.Is(err, stopErr) {
				t.Fatalf("Enable error = %v; want both setup and rollback errors", err)
			}
			if _, err := os.Stat(filepath.Join(dir, app.UnitName())); err != nil {
				t.Fatalf("lost management file without a confirmed stop: %v", err)
			}
		})
	}
}

func TestCancelledSetupRollsBackWithFreshBoundedContext(t *testing.T) {
	dir, _ := stubUnitDir(t)
	app := Select(Families()[0])
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := false
	runSystemctl = func(callCtx context.Context, args ...string) error {
		switch args[0] {
		case "start":
			cancel()
			return ctx.Err()
		case "stop":
			if err := callCtx.Err(); err != nil {
				t.Fatalf("rollback inherited cancellation: %v", err)
			}
			if _, ok := callCtx.Deadline(); !ok {
				t.Fatal("rollback is unbounded")
			}
			stopped = true
		}
		return nil
	}
	if err := Enable(ctx, app); !errors.Is(err, context.Canceled) {
		t.Fatalf("Enable error = %v", err)
	}
	if !stopped {
		t.Fatal("rollback did not stop service")
	}
	if _, err := os.Stat(filepath.Join(dir, app.UnitName())); !os.IsNotExist(err) {
		t.Fatalf("confirmed stop left unit: %v", err)
	}
}

func TestFailedSetupRemovesUnitWhenServiceAlreadyStopped(t *testing.T) {
	dir, _ := stubUnitDir(t)
	app := Select(Families()[0])
	startErr := errors.New("start failed")
	runSystemctl = func(_ context.Context, args ...string) error {
		if args[0] == "start" {
			return startErr
		}
		if args[0] == "stop" {
			return errors.New("unit not loaded")
		}
		return nil
	}
	runSystemctlOutput = func(context.Context, ...string) (string, error) { return "inactive", errors.New("exit status 3") }
	if err := Enable(context.Background(), app); !errors.Is(err, startErr) {
		t.Fatalf("Enable error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, app.UnitName())); !os.IsNotExist(err) {
		t.Fatalf("stopped service left unit: %v", err)
	}
}

// A start that leaves PAPPL listening beyond loopback is a failed start: on
// host networking it would serve unauthenticated administration to the LAN, so
// the unit is stopped and a fresh install leaves nothing behind.
func TestEnableStopsAndRemovesAUnitThatListensBeyondLoopback(t *testing.T) {
	dir, calls := stubUnitDir(t)
	stubListeners(t, "0.0.0.0")
	app := Select(Families()[0])

	if err := Enable(context.Background(), app); err == nil {
		t.Fatal("Enable returned no error for a unit listening beyond loopback")
	}
	if _, err := os.Stat(filepath.Join(dir, app.UnitName())); !os.IsNotExist(err) {
		t.Fatalf("unsafe unit was left installed: %v", err)
	}
	want := strings.Join([]string{
		"daemon-reload",
		"start " + app.ServiceName(),
		"stop " + app.ServiceName(),
		"stop " + app.ServiceName(),
		"daemon-reload",
	}, "|")
	if got := strings.Join(*calls, "|"); got != want {
		t.Errorf("systemctl calls = %q, want %q", got, want)
	}
}

// Refreshing an installed app onto an unsafe listener puts the previous unit
// back and starts it again, so a failed driver update does not silently leave
// host networking behind for the next start.
func TestRefreshRestoresThePreviousUnitWhenTheNewOneListensBeyondLoopback(t *testing.T) {
	dir, calls := stubUnitDir(t)
	app := Select(Families()[1])
	if err := Enable(context.Background(), app); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	previous := readUnit(t, dir, app)
	*calls = nil
	// The refreshed unit answers on every interface; the published-port unit
	// the rollback restores answers on loopback again, as it does in reality.
	previousHosts, previousGrace := listenerHosts, listenerGrace
	answers := [][]string{{"0.0.0.0"}, {"127.0.0.1"}, {"127.0.0.1"}}
	listenerHosts = func(context.Context, int) ([]string, error) {
		next := answers[0]
		if len(answers) > 1 {
			answers = answers[1:]
		}
		return next, nil
	}
	listenerGrace = 0
	t.Cleanup(func() { listenerHosts, listenerGrace = previousHosts, previousGrace })

	if err := Refresh(context.Background(), app); err == nil {
		t.Fatal("Refresh returned no error for a unit listening beyond loopback")
	}
	if got := readUnit(t, dir, app); got != previous {
		t.Errorf("unit after a failed refresh =\n%s\nwant the previous unit", got)
	}
	want := strings.Join([]string{
		"daemon-reload",
		"restart " + app.ServiceName(),
		"stop " + app.ServiceName(),
		"stop " + app.ServiceName(),
		"daemon-reload",
		"start " + app.ServiceName(),
	}, "|")
	if got := strings.Join(*calls, "|"); got != want {
		t.Errorf("systemctl calls = %q, want %q", got, want)
	}
}
