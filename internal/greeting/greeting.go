// Package greeting switches the terminal greeting uwelcome prints at login.
// uwelcome stays quiet while ~/.config/uwelcome/disabled exists (login hooks
// move the legacy ~/.config/no-show-user-motd there), so the marker file is the
// whole setting and nothing here is privileged.
package greeting

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

// Program prints the greeting. Hosts without it have nothing to switch.
const Program = "uwelcome"

// Available reports whether this host has the greeting at all.
func Available() bool {
	_, err := exec.LookPath(Program)
	return err == nil
}

// flags are the markers that hide the greeting: uwelcome's own first, then the
// legacy one the login hooks move to it on the next interactive shell.
func flags(home string) []string {
	return []string{
		filepath.Join(home, ".config", "uwelcome", "disabled"),
		filepath.Join(home, ".config", "no-show-user-motd"),
	}
}

// Enabled reports whether the account under home is shown the greeting.
func Enabled(home string) (bool, error) {
	for _, path := range flags(home) {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

// Set shows or hides the greeting for the account under home.
func Set(home string, on bool) error {
	if on {
		for _, path := range flags(home) {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	path := flags(home)[0]
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o644)
}
