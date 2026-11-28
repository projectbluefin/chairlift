package pageview

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A failed comparison names the internet connection only when the error
// shows the network was the cause. A registry that answers "not found" (an
// image published without a program list, or one since removed) is not a
// connection problem.
func TestChangelogFailureNamesTheNetworkOnlyWhenTheErrorDoes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			"registry has no program list for the image",
			errors.New("reading the staged image's SBOM: fetching https://ghcr.io/v2/projectbluefin/dakota/manifests/sha256-0123: registry returned 404 Not Found"),
			"Couldn't compare the two versions. Details are in the log.",
		},
		{
			"no network",
			fmt.Errorf("reading the running image's SBOM: fetching https://ghcr.io/token: %w",
				&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: network is unreachable")}),
			"Couldn't compare the two versions. Check your internet connection.",
		},
		{
			"took too long",
			fmt.Errorf("reading the running image's SBOM: %w", context.DeadlineExceeded),
			"Couldn't compare the two versions. It took too long. Try again later.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ChangelogFailure(tt.err); got != tt.want {
				t.Fatalf("ChangelogFailure(%q) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

// changelog.go is GTK code and cannot hold tests, so this reads its source:
// the Compare failure toast must come from ChangelogFailure, not a fixed
// sentence that blames the connection for every failure.
func TestChangelogCompareFailureToastUsesChangelogFailure(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate changelog_failure_test.go")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(filename), "..", "changelog.go"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "uh.toastAdder.ShowErrorToast(pageview.ChangelogFailure(err))") {
		t.Error("changelog.go must show pageview.ChangelogFailure(err) when a comparison fails")
	}
	if strings.Contains(text, "Check your internet connection") {
		t.Error("changelog.go still blames the internet connection for every failed comparison")
	}
}
