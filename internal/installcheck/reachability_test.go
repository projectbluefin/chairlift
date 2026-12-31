package installcheck

import (
	"os/exec"
	"strings"
	"testing"
)

func TestShippedCommandsReachInternalPackages(t *testing.T) {
	// Tests can keep a removed feature's helpers alive. Use only the
	// production dependency graph, including transitive imports.
	reachable := make(map[string]bool)
	for _, pkg := range listPackages(t, "-deps", "./cmd/...") {
		reachable[pkg] = true
	}

	for _, pkg := range listPackages(t, "./internal/...") {
		// This package exists solely to enforce repository contracts.
		if pkg == "github.com/projectbluefin/chairlift/internal/installcheck" {
			continue
		}
		if !reachable[pkg] {
			t.Errorf("%s is unused by every command under ./cmd/...; remove it or connect it to a shipped command", pkg)
		}
	}
}

func listPackages(t *testing.T, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = RepoRoot()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, cmd.Stderr)
	}
	return strings.Fields(string(out))
}
