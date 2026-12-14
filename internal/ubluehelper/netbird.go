package ubluehelper

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	// NetBirdSystemctlPath avoids resolving a privileged service command on PATH.
	NetBirdSystemctlPath = "/usr/bin/systemctl"
	// NetBirdServiceUnit is the fixed systemd unit controlled by netbird-enable
	// and netbird-disable. No unit name ever crosses the pkexec boundary.
	NetBirdServiceUnit = "netbird.service"

	netBirdBinPath  = "/usr/bin/netbird"
	netBirdSbinPath = "/usr/sbin/netbird"
)

// ValidateNetBirdService checks systemctl show's single ExecStart record and
// the installed NetBird daemon binary path. Only root-owned, non-writable
// image-delivered binaries under /usr/bin/netbird or /usr/sbin/netbird are
// accepted, rejecting symlinks or units pointing into Homebrew or any other
// user-writable location.
func ValidateNetBirdService(
	execStart string,
	evalSymlinks func(string) (string, error),
	lstat func(string) (fs.FileInfo, error),
) error {
	execStart = strings.TrimSpace(execStart)
	var expectedPath string
	switch {
	case strings.HasPrefix(execStart, "{ path="+netBirdBinPath+" ; "):
		expectedPath = netBirdBinPath
	case strings.HasPrefix(execStart, "{ path="+netBirdSbinPath+" ; "):
		expectedPath = netBirdSbinPath
	default:
		return fmt.Errorf("netbird.service must execute only %s or %s", netBirdBinPath, netBirdSbinPath)
	}
	if !strings.HasSuffix(execStart, " }") || strings.Count(execStart, "{ path=") != 1 {
		return fmt.Errorf("netbird.service must have a single ExecStart entry for %s", expectedPath)
	}

	resolved, err := evalSymlinks(expectedPath)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", expectedPath, err)
	}
	if resolved != netBirdBinPath && resolved != netBirdSbinPath {
		return fmt.Errorf("unsafe netbird path %s: resolved to unexpected target %s", expectedPath, resolved)
	}

	for path := resolved; ; path = filepath.Dir(path) {
		info, err := lstat(path)
		if err != nil {
			return fmt.Errorf("checking netbird path %s: %w", path, err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("unsafe netbird path %s: must be root-owned and not group- or world-writable", path)
		}
		if path == resolved {
			if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
				return fmt.Errorf("unsafe netbird binary %s: must be a regular executable, not a symlink", path)
			}
		} else if !info.IsDir() {
			return fmt.Errorf("unsafe netbird ancestor %s: must be a directory, not a symlink", path)
		}
		if path == "/" {
			return nil
		}
	}
}

// ApplyNetBirdService admits only the fixed netbird-enable and netbird-disable
// operations. Enable validates netbird.service before enabling and starting it.
// Disable stops and disables netbird.service when present without requiring the
// binary to exist so partial installs remain cleanly removable.
func ApplyNetBirdService(
	ctx context.Context,
	invocation Invocation,
	readExecStart func(context.Context, string) (string, error),
	unitExists func(context.Context, string) bool,
	evalSymlinks func(string) (string, error),
	lstat func(string) (fs.FileInfo, error),
	run Runner,
	stdout io.Writer,
) error {
	switch invocation.Command {
	case CommandNetBirdEnable:
		if invocation.DryRun {
			_, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [enable --now %s]\n", NetBirdSystemctlPath, NetBirdServiceUnit)
			return err
		}

		execStart, err := readExecStart(ctx, NetBirdServiceUnit)
		if err != nil {
			return fmt.Errorf("reading installed %s: %w", NetBirdServiceUnit, err)
		}
		if err := ValidateNetBirdService(execStart, evalSymlinks, lstat); err != nil {
			return err
		}
		if err := run(ctx, nil, NetBirdSystemctlPath, "enable", "--now", NetBirdServiceUnit); err != nil {
			return fmt.Errorf("enabling %s: %w", NetBirdServiceUnit, err)
		}
		return nil

	case CommandNetBirdDisable:
		if invocation.DryRun {
			_, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [disable --now %s]\n", NetBirdSystemctlPath, NetBirdServiceUnit)
			return err
		}

		if unitExists(ctx, NetBirdServiceUnit) {
			if err := run(ctx, nil, NetBirdSystemctlPath, "disable", "--now", NetBirdServiceUnit); err != nil {
				return fmt.Errorf("disabling %s: %w", NetBirdServiceUnit, err)
			}
		}
		return nil

	default:
		return fmt.Errorf("unsupported NetBird service command %q", invocation.Command)
	}
}
