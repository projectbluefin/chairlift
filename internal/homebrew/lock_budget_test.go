package homebrew

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Waiting for another brew command must not use up this command's own time.
func TestLockWaitDoesNotUseTheCommandBudget(t *testing.T) {
	prefix := t.TempDir()
	exe := filepath.Join(prefix, "bin", "brew")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	unlock, err := acquireBrewLock(context.Background(), exe)
	if err != nil {
		t.Fatal(err)
	}
	released := time.AfterFunc(1500*time.Millisecond, unlock)
	defer released.Stop()

	if _, err := runBrewWithBudget(context.Background(), exe, time.Second, nil, "update"); err != nil {
		t.Fatalf("update after a 1.5s lock wait with a 1s budget: %v", err)
	}
}
