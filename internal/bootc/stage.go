package bootc

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/projectbluefin/chairlift/internal/pkexec"
	"github.com/projectbluefin/chairlift/internal/stageexec"
)

// StageScriptPath is the snow-shipped workaround script that pulls the OS
// image via podman and stages it with `bootc switch --transport
// containers-storage`. See the design spec for why plain `bootc upgrade`
// is not used.
const StageScriptPath = "/usr/libexec/bootc-update-stage"

// EventType classifies a ProgressEvent.
type EventType = stageexec.EventType

const (
	EventMessage  = stageexec.EventMessage
	EventComplete = stageexec.EventComplete
)

// ProgressEvent is a single line of progress from the stage script.
type ProgressEvent = stageexec.ProgressEvent

// StageScriptAvailable reports whether the stage script is installed.
func StageScriptAvailable() bool {
	return stageexec.ScriptAvailable(StageScriptPath)
}

// StageUpdate checks for and stages a system update by running the stage
// script via pkexec. Output lines stream to progressCh as EventMessage
// events; EventComplete is sent on success. progressCh is closed when done.
//
// On a composefs host the registry is asked first, and an already-current
// system completes without running the script: composefs `bootc upgrade`
// fails ("Target image has the same fs-verity digest as the existing
// Booted deployment") instead of exiting 0, and an administrator password
// prompt for nothing to do is no better. A check that cannot answer falls
// through to the script. Elsewhere the script is idempotent itself.
//
// The execution, dry-run, and error contract lives in stageexec.Stage; the
// returned error is a *stageexec.Error (aliased here as *Error) or
// *stageexec.NotFoundError (aliased as *NotFoundError).
func StageUpdate(ctx context.Context, progressCh chan<- ProgressEvent) error {
	return stageUpdate(ctx, progressCh, func(ctx context.Context, progressCh chan<- ProgressEvent) error {
		return stageexec.Stage(ctx, progressCh, pkexec.Command, StageScriptPath)
	})
}

// stageRetryDelays bounds automatic retries for transient network failures
// during update staging (2 retries = 3 total attempts, 7s total backoff).
var stageRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

var transientNetworkPhrases = []string{
	"network is unreachable",
	"network is down",
	"no route to host",
	"temporary failure in name resolution",
	"could not resolve",
	"name or service not known",
	"no such host",
	"failed to lookup address",
	"dns error",
	"connection refused",
	"connection timed out",
	"connection reset",
	"i/o timeout",
	"tls handshake timeout",
	"unexpected eof",
}

func isTransientNetworkError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || pkexec.IsAuthDismissed(err) {
		return false
	}
	var notFound *NotFoundError
	if errors.As(err, &notFound) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, phrase := range transientNetworkPhrases {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return stageContextError(ctx.Err())
	}
}

func stageContextError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Message: "Update staging timed out", Err: context.DeadlineExceeded}
	}
	return &Error{Message: "Update staging was canceled", Err: context.Canceled}
}

func stageUpdate(ctx context.Context, progressCh chan<- ProgressEvent, stage func(context.Context, chan<- ProgressEvent) error) error {
	return stageUpdateWithRetry(ctx, progressCh, stage, stageRetryDelays, sleepContext)
}

func stageUpdateWithRetry(
	ctx context.Context,
	progressCh chan<- ProgressEvent,
	stage func(context.Context, chan<- ProgressEvent) error,
	delays []time.Duration,
	wait func(context.Context, time.Duration) error,
) error {
	defer close(progressCh)

	if status, err := readComposefsStatus(hostRoot); err == nil {
		if update, err := checkFromRegistry(ctx, status, registryTag); err == nil && !update.Available {
			select {
			case progressCh <- ProgressEvent{Type: EventComplete, Message: "Already up to date"}:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	for attempt := 0; ; attempt++ {
		attemptCh := make(chan ProgressEvent)
		done := make(chan error, 1)
		go func() {
			done <- stage(ctx, attemptCh)
		}()

		for event := range attemptCh {
			select {
			case progressCh <- event:
			case <-ctx.Done():
				for range attemptCh {
				}
				err := <-done
				_ = err
				return stageContextError(ctx.Err())
			}
		}

		err := <-done
		if err == nil {
			return nil
		}
		if attempt >= len(delays) || !isTransientNetworkError(err) || ctx.Err() != nil {
			return err
		}

		select {
		case progressCh <- ProgressEvent{Type: EventMessage, Message: "Connection failed, retrying…"}:
		case <-ctx.Done():
			return stageContextError(ctx.Err())
		}

		if waitErr := wait(ctx, delays[attempt]); waitErr != nil {
			return waitErr
		}
	}
}
