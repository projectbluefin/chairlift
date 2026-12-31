// Package greeting switches the terminal greeting uwelcome prints at login.
// uwelcome stays quiet while ~/.config/no-show-user-motd exists, so the flag
// file is the whole setting and nothing here is privileged.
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

func flag(home string) string {
	return filepath.Join(home, ".config", "no-show-user-motd")
}

// Enabled reports whether the account under home is shown the greeting.
func Enabled(home string) (bool, error) {
	_, err := os.Stat(flag(home))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

// Set shows or hides the greeting for the account under home.
func Set(home string, on bool) error {
	path := flag(home)
	if on {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, nil, 0o644)
}
