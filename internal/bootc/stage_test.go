package bootc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
	"time"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/stageexec"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-script")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStageUpdateDryRunUsesFixedPath(t *testing.T) {
	dryrun.Set(true)
	t.Cleanup(func() { dryrun.Set(false) })
	// A non-composefs host, so the test does not ask this machine's registry.
	withHostRoot(t, fstest.MapFS{})

	ch := make(chan ProgressEvent)
	done := make(chan error, 1)
	go func() { done <- StageUpdate(context.Background(), ch) }()

	var events []ProgressEvent
	for event := range ch {
		events = append(events, event)
	}
	if err := <-done; err != nil {
		t.Fatalf("StageUpdate: %v", err)
	}
	if StageScriptPath != "/usr/libexec/bootc-update-stage" {
		t.Errorf("StageScriptPath = %q", StageScriptPath)
	}
	if len(events) != 2 ||
		events[0] != (ProgressEvent{Type: EventMessage, Message: "[DRY-RUN] would run " + StageScriptPath}) ||
		events[1].Type != EventComplete {
		t.Errorf("events = %+v, want fixed-path preview and completion", events)
	}
}

// The stage-update error contract is stageexec's: the provider aliases the
// shared types instead of re-mapping them, so a staging failure is
// interchangeable with a status-read failure for errors.Is/errors.As.
func TestStageErrorContractIsStageexec(t *testing.T) {
	var deadline error = &Error{Message: "Update staging timed out", Err: context.DeadlineExceeded}
	var stageErr *stageexec.Error
	if !errors.As(deadline, &stageErr) || !errors.Is(deadline, context.DeadlineExceeded) {
		t.Errorf("deadline error = %T %v", deadline, deadline)
	}

	var missing error = &NotFoundError{Message: "pkexec not found"}
	var notFound *stageexec.NotFoundError
	if !errors.As(missing, &notFound) {
		t.Errorf("missing error = %T %v", missing, missing)
	}
}

func TestStageUpdateRetriesTransientNetworkError(t *testing.T) {
	withHostRoot(t, fstest.MapFS{})

	const firstErrLine = `error: Upgrading composefs: Performing Upgrade Operation: Pulling composefs repository: Pulling image into composefs repository: Opening image: failed to invoke method OpenImage: fetching manifest stable in ghcr.io/projectbluefin/dakota: pinging container registry ghcr.io: Get "https://ghcr.io/v2/": dial tcp 140.82.113.33:443: connect: network is unreachable`

	delays := []time.Duration{2 * time.Second, 5 * time.Second}
	var stageCalls int
	var waited []time.Duration

	ch := make(chan ProgressEvent)
	done := make(chan error, 1)
	go func() {
		done <- stageUpdateWithRetry(
			context.Background(),
			ch,
			func(_ context.Context, attemptCh chan<- ProgressEvent) error {
				defer close(attemptCh)
				stageCalls++
				if stageCalls == 1 {
					attemptCh <- ProgressEvent{Type: EventMessage, Message: firstErrLine}
					return &Error{Message: "update staging failed (exit 1): " + firstErrLine}
				}
				attemptCh <- ProgressEvent{Type: EventMessage, Message: "Pulling manifest"}
				attemptCh <- ProgressEvent{Type: EventComplete, Message: "Staging complete"}
				return nil
			},
			delays,
			func(_ context.Context, d time.Duration) error {
				waited = append(waited, d)
				return nil
			},
		)
	}()

	var events []ProgressEvent
	for event := range ch {
		events = append(events, event)
	}
	if err := <-done; err != nil {
		t.Fatalf("stageUpdateWithRetry() error = %v, want nil", err)
	}
	if stageCalls != 2 {
		t.Errorf("stage calls = %d, want 2", stageCalls)
	}
	if !reflect.DeepEqual(waited, []time.Duration{2 * time.Second}) {
		t.Errorf("waited = %v, want [2s]", waited)
	}

	want := []ProgressEvent{
		{Type: EventMessage, Message: firstErrLine},
		{Type: EventMessage, Message: "Connection failed, retrying…"},
		{Type: EventMessage, Message: "Pulling manifest"},
		{Type: EventComplete, Message: "Staging complete"},
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("events = %+v, want %+v", events, want)
	}
}

func TestStageUpdateStopsAfterMaxRetries(t *testing.T) {
	withHostRoot(t, fstest.MapFS{})

	delays := []time.Duration{2 * time.Second, 5 * time.Second}
	var stageCalls int
	var waited []time.Duration
	finalErr := &Error{Message: "update staging failed (exit 1): connect: network is unreachable"}

	ch := make(chan ProgressEvent)
	done := make(chan error, 1)
	go func() {
		done <- stageUpdateWithRetry(
			context.Background(),
			ch,
			func(_ context.Context, attemptCh chan<- ProgressEvent) error {
				defer close(attemptCh)
				stageCalls++
				attemptCh <- ProgressEvent{Type: EventMessage, Message: "connect: network is unreachable"}
				return finalErr
			},
			delays,
			func(_ context.Context, d time.Duration) error {
				waited = append(waited, d)
				return nil
			},
		)
	}()

	var events []ProgressEvent
	for event := range ch {
		events = append(events, event)
		if event.Type == EventComplete {
			t.Errorf("unexpected EventComplete: %+v", event)
		}
	}
	err := <-done
	if !errors.Is(err, finalErr) {
		t.Fatalf("error = %v, want %v", err, finalErr)
	}
	if stageCalls != 3 {
		t.Errorf("stage calls = %d, want 3", stageCalls)
	}
	if !reflect.DeepEqual(waited, delays) {
		t.Errorf("waited = %v, want %v", waited, delays)
	}
	wantRetries := 2
	var gotRetries int
	for _, ev := range events {
		if ev.Message == "Connection failed, retrying…" {
			gotRetries++
		}
	}
	if gotRetries != wantRetries {
		t.Errorf("retry messages = %d, want %d", gotRetries, wantRetries)
	}
}

func TestStageUpdateDoesNotRetryNonNetworkError(t *testing.T) {
	withHostRoot(t, fstest.MapFS{})

	delays := []time.Duration{2 * time.Second, 5 * time.Second}
	tests := []struct {
		name string
		err  error
	}{
		{name: "generic error", err: &Error{Message: "update staging failed (exit 1): no space left on device"}},
		{name: "dismissed auth", err: &Error{Message: "update staging failed (exit 126): Request dismissed"}},
		{name: "not found", err: &NotFoundError{Message: "pkexec not found"}},
		{name: "canceled", err: context.Canceled},
		{name: "deadline exceeded", err: context.DeadlineExceeded},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stageCalls int
			var waitCalls int

			ch := make(chan ProgressEvent)
			done := make(chan error, 1)
			go func() {
				done <- stageUpdateWithRetry(
					context.Background(),
					ch,
					func(_ context.Context, attemptCh chan<- ProgressEvent) error {
						close(attemptCh)
						stageCalls++
						return tc.err
					},
					delays,
					func(_ context.Context, _ time.Duration) error {
						waitCalls++
						return nil
					},
				)
			}()

			for range ch {
			}
			err := <-done
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
			if stageCalls != 1 {
				t.Errorf("stage calls = %d, want 1", stageCalls)
			}
			if waitCalls != 0 {
				t.Errorf("wait calls = %d, want 0", waitCalls)
			}
		})
	}
}

func TestStageUpdateCancelDuringRetryWait(t *testing.T) {
	withHostRoot(t, fstest.MapFS{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var stageCalls int
	ch := make(chan ProgressEvent)
	done := make(chan error, 1)
	go func() {
		done <- stageUpdateWithRetry(
			ctx,
			ch,
			func(_ context.Context, attemptCh chan<- ProgressEvent) error {
				close(attemptCh)
				stageCalls++
				return &Error{Message: "update staging failed (exit 1): connect: network is unreachable"}
			},
			[]time.Duration{time.Hour},
			func(ctx context.Context, d time.Duration) error {
				cancel()
				return sleepContext(ctx, d)
			},
		)
	}()

	for range ch {
	}
	err := <-done
	var stageErr *Error
	if !errors.Is(err, context.Canceled) || !errors.As(err, &stageErr) {
		t.Fatalf("error = %T (%v), want *Error wrapping context.Canceled", err, err)
	}
	if stageCalls != 1 {
		t.Errorf("stage calls = %d, want 1", stageCalls)
	}
}

func TestTransientNetworkErrorClassification(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "issue 1078 network unreachable", err: &Error{Message: `update staging failed (exit 1): Get "https://ghcr.io/v2/": dial tcp 140.82.113.33:443: connect: network is unreachable`}, want: true},
		{name: "mixed case dns error", err: errors.New("DNS Error: Temporary Failure in Name Resolution"), want: true},
		{name: "tls handshake timeout", err: errors.New("net/http: TLS handshake timeout"), want: true},
		{name: "auth dismissed", err: &Error{Message: "update staging failed (exit 126): Request dismissed"}, want: false},
		{name: "not found", err: &NotFoundError{Message: "network is unreachable"}, want: false},
		{name: "canceled", err: context.Canceled, want: false},
		{name: "deadline exceeded", err: context.DeadlineExceeded, want: false},
		{name: "non-network failure", err: &Error{Message: "update staging failed (exit 1): no space left on device"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientNetworkError(tc.err); got != tc.want {
				t.Errorf("isTransientNetworkError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
