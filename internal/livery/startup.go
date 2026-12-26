package livery

import "context"

// startupDefault is closed once the startup panel-default step has finished.
// It stays nil when no such step was started.
var startupDefault chan struct{}

// StartPanelDefault runs step in its own goroutine and records when it ends,
// so WaitForPanelDefault can hold back a reader. Call it once, before the GTK
// application is created.
func StartPanelDefault(step func()) {
	done := make(chan struct{})
	startupDefault = done
	go func() {
		defer close(done)
		step()
	}()
}

// WaitForPanelDefault blocks until the step given to StartPanelDefault has
// finished, or until ctx ends. It returns at once when no step was started.
func WaitForPanelDefault(ctx context.Context) error {
	if startupDefault == nil {
		return nil
	}
	select {
	case <-startupDefault:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
