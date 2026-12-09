package dryrun

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRequestedByRecognisesEveryDryRunSpelling(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--dry-run"}, true},
		{[]string{"-d"}, true},
		{[]string{"-ds"}, true},
		{[]string{"-sd"}, true},
		{[]string{"--setup", "-d"}, true},
		// The scan this replaces looked at every argument, so these were
		// previews before and must stay previews.
		{[]string{"--", "--dry-run"}, true},
		{[]string{"--", "-d"}, true},
		// A value that starts with -d cannot be told from a flag here.
		// Preview is the safe side.
		{[]string{"--ask-bluefin", "--prompt-file", "-draft.txt"}, true},
		{nil, false},
		{[]string{"-s"}, false},
		{[]string{"--setup"}, false},
		{[]string{"--dx-mode"}, false},
		{[]string{"--features"}, false},
	}
	for _, c := range cases {
		if got := RequestedBy(c.args); got != c.want {
			t.Errorf("RequestedBy(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

// internal/app imports GTK and cannot hold tests, so this reads its source:
// the startup scan must go through RequestedBy and must not match -d alone.
func TestAppStartupUsesRequestedBy(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate args_test.go")
	}
	path := filepath.Join(filepath.Dir(filename), "..", "app", "app.go")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	if !strings.Contains(text, "dryrun.RequestedBy(os.Args[1:])") {
		t.Error("app.go must decide dry-run with dryrun.RequestedBy(os.Args[1:])")
	}
	if strings.Contains(text, `arg == "-d"`) {
		t.Error("app.go still matches -d alone, which misses grouped flags such as -ds")
	}
}
