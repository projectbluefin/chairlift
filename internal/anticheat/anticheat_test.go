package anticheat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFindAndRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool")
	tool := Tool{Path: path, Args: []string{"check"}}
	if _, ok := find([]Tool{tool}); ok {
		t.Fatal("found a tool that is not there")
	}
	script := "#!/bin/sh\nprintf '\\033[1mReady\\033(B\\033[m: %s\\n' \"$1\"\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := find([]Tool{tool})
	if !ok {
		t.Fatal("tool not found")
	}
	report, err := Run(context.Background(), got)
	if err != nil || report != "Ready: check" {
		t.Fatalf("Run() = %q, %v", report, err)
	}
}
