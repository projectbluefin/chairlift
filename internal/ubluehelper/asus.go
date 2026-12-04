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
	// ASUSSystemctlPath avoids resolving a privileged service command on PATH.
	ASUSSystemctlPath = "/usr/bin/systemctl"
	// ASUSUdevadmPath avoids resolving udevadm on PATH.
	ASUSUdevadmPath = "/usr/bin/udevadm"

	asusInstallRoot = "/opt/ublue-asusctl/bin"
	asusVarRoot     = "/var/opt/ublue-asusctl/bin"
)

// ValidateASUSService checks systemctl show's single ExecStart record and the
// installed ASUS daemon binary path. On bootc/ostree systems /opt is a symlink
// to /var/opt, so evalSymlinks is used to resolve that one root-owned mount
// alias while rejecting any symlink pointing into Homebrew or user-writable
// locations.
func ValidateASUSService(execStart, binaryName string, evalSymlinks func(string) (string, error), lstat func(string) (fs.FileInfo, error)) error {
	if binaryName != "asusd" && binaryName != "asus-shutdown" {
		return fmt.Errorf("unsupported ASUS daemon binary %q", binaryName)
	}
	expectedPath := asusInstallRoot + "/" + binaryName
	altCanonicalPath := asusVarRoot + "/" + binaryName

	execStart = strings.TrimSpace(execStart)
	if !strings.HasPrefix(execStart, "{ path="+expectedPath+" ; ") ||
		!strings.HasSuffix(execStart, " }") || strings.Count(execStart, "{ path=") != 1 {
		return fmt.Errorf("%s service must execute only %s; install asusctl-linux before enabling system services", binaryName, expectedPath)
	}

	resolved, err := evalSymlinks(expectedPath)
	if err != nil {
		return fmt.Errorf("resolving %s: %w; install asusctl-linux before enabling system services", expectedPath, err)
	}
	if resolved != expectedPath && resolved != altCanonicalPath {
		return fmt.Errorf("unsafe %s path %s: resolved to unexpected target %s", binaryName, expectedPath, resolved)
	}

	for path := resolved; ; path = filepath.Dir(path) {
		info, err := lstat(path)
		if err != nil {
			return fmt.Errorf("checking %s path %s: %w", binaryName, path, err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("unsafe %s path %s: must be root-owned and not group- or world-writable", binaryName, path)
		}
		if path == resolved {
			if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
				return fmt.Errorf("unsafe %s binary %s: must be a regular executable, not a symlink", binaryName, path)
			}
		} else if !info.IsDir() {
			return fmt.Errorf("unsafe %s ancestor %s: must be a directory, not a symlink", binaryName, path)
		}
		if path == "/" {
			return nil
		}
	}
}

// ApplyASUSService admits only the fixed asus-enable and asus-disable operations.
// Enable validates asusd.service (and optional asus-shutdown.service when present)
// before enabling and reloading udev rules. Disable stops and disables those
// services without requiring the binaries to exist so partial installs remain
// cleanly removable.
func ApplyASUSService(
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
	case CommandASUSEnable:
		if invocation.DryRun {
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [enable --now asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [control --reload]\n", ASUSUdevadmPath); err != nil {
				return err
			}
			_, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [trigger --subsystem-match=platform --sysname-match=asus-nb-wmi]\n", ASUSUdevadmPath)
			return err
		}

		execStart, err := readExecStart(ctx, "asusd.service")
		if err != nil {
			return fmt.Errorf("reading installed asusd.service: %w", err)
		}
		if err := ValidateASUSService(execStart, "asusd", evalSymlinks, lstat); err != nil {
			return err
		}

		hasShutdown := unitExists(ctx, "asus-shutdown.service")
		if hasShutdown {
			shutdownExec, err := readExecStart(ctx, "asus-shutdown.service")
			if err != nil {
				return fmt.Errorf("reading installed asus-shutdown.service: %w", err)
			}
			if err := ValidateASUSService(shutdownExec, "asus-shutdown", evalSymlinks, lstat); err != nil {
				return err
			}
		}

		if err := run(ctx, nil, ASUSSystemctlPath, "enable", "--now", "asusd.service"); err != nil {
			return fmt.Errorf("enabling asusd.service: %w", err)
		}
		if hasShutdown {
			if err := run(ctx, nil, ASUSSystemctlPath, "enable", "--now", "asus-shutdown.service"); err != nil {
				return fmt.Errorf("enabling asus-shutdown.service: %w", err)
			}
		}

		if err := run(ctx, nil, ASUSUdevadmPath, "control", "--reload"); err != nil {
			return fmt.Errorf("reloading udev rules: %w", err)
		}
		// Replay events for the asus-nb-wmi platform device the new udev rules
		// key on (DRIVER=="asus-nb-wmi"), without re-firing every device on the
		// system. An input-subsystem trigger would never replay that platform
		// device, so the rule's systemd unit would not start until the next reboot.
		if err := run(ctx, nil, ASUSUdevadmPath, "trigger", "--subsystem-match=platform", "--sysname-match=asus-nb-wmi"); err != nil {
			return fmt.Errorf("triggering udev events: %w", err)
		}
		return nil

	case CommandASUSDisable:
		if invocation.DryRun {
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [disable --now asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			_, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [control --reload]\n", ASUSUdevadmPath)
			return err
		}

		if unitExists(ctx, "asus-shutdown.service") {
			_ = run(ctx, nil, ASUSSystemctlPath, "disable", "--now", "asus-shutdown.service")
		}
		if unitExists(ctx, "asusd.service") {
			if err := run(ctx, nil, ASUSSystemctlPath, "disable", "--now", "asusd.service"); err != nil {
				return fmt.Errorf("disabling asusd.service: %w", err)
			}
		}
		_ = run(ctx, nil, ASUSUdevadmPath, "control", "--reload")
		return nil

	default:
		return fmt.Errorf("unsupported ASUS service command %q", invocation.Command)
	}
}
