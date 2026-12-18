package ubluehelper

import (
	"context"
	"errors"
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

	asusPrefix    = "/opt/ublue-asusctl"
	asusVarPrefix = "/var/opt/ublue-asusctl"
)

// ValidateASUSDataDir checks the tree the root asusd service reads through
// ASUSD_DATA_DIR (<root>/share/asusd). <root>/share, <root>/share/asusd and
// every entry below asusd must be owned by uid 0 and not group- or
// other-writable. Symlinks must stay inside <root>, and their resolved target,
// the target's ancestors up to <root>, and the target subtree are checked as if they lived at the link's path, so a
// symlinked directory cannot smuggle in a writable entry; an expanded set
// bounds symlink cycles. A missing data directory is accepted because asusd creates
// it itself as root. The rest of <root>/share is not walked, because asusd
// never reads it.
func ValidateASUSDataDir(
	evalSymlinks func(string) (string, error),
	lstat func(string) (fs.FileInfo, error),
	readDir func(string) ([]fs.DirEntry, error),
) error {
	root, err := evalSymlinks(asusPrefix)
	if err != nil {
		return fmt.Errorf("resolving %s: %w; install asusctl-linux before enabling system services", asusPrefix, err)
	}
	if root != asusPrefix && root != asusVarPrefix {
		return fmt.Errorf("unsafe asusd root %s: resolved to unexpected target %s", asusPrefix, root)
	}

	// expanded records the paths whose whole subtree has been checked. Every
	// directory that is recursed into and every resolved symlink is marked, so
	// a path is never expanded twice and a symlink cycle terminates.
	expanded := make(map[string]bool)
	var walk func(path string, recurse bool) error
	walk = func(path string, recurse bool) error {
		if expanded[path] {
			return nil
		}
		info, err := lstat(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("checking asusd data path %s: %w", path, err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 {
			return fmt.Errorf("unsafe asusd data path %s: must be owned by root", path)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := evalSymlinks(path)
			if err != nil {
				return fmt.Errorf("resolving asusd data path %s: %w", path, err)
			}
			if target != root && !strings.HasPrefix(target, root+"/") {
				return fmt.Errorf("unsafe asusd data path %s: symlink leaves %s (resolved to %s)", path, root, target)
			}
			targetInfo, err := lstat(target)
			if err != nil {
				return fmt.Errorf("checking asusd data path %s target %s: %w", path, target, err)
			}
			if targetStat, ok := targetInfo.Sys().(*syscall.Stat_t); !ok || targetStat.Uid != 0 || targetInfo.Mode().Perm()&0o022 != 0 {
				return fmt.Errorf("unsafe asusd data path %s: symlink target %s must be root-owned and not group- or world-writable", path, target)
			}
			// The target's parents decide who can swap the target out, so every
			// directory between <root> and the target is held to the same rules.
			// <root> itself is checked by ValidateASUSService.
			for dir := filepath.Dir(target); dir != root && strings.HasPrefix(dir, root+"/"); dir = filepath.Dir(dir) {
				dirInfo, err := lstat(dir)
				if err != nil {
					return fmt.Errorf("checking asusd data path %s target ancestor %s: %w", path, dir, err)
				}
				if dirStat, ok := dirInfo.Sys().(*syscall.Stat_t); !ok || dirStat.Uid != 0 || dirInfo.Mode().Perm()&0o022 != 0 {
					return fmt.Errorf("unsafe asusd data path %s: symlink target ancestor %s must be root-owned and not group- or world-writable", path, dir)
				}
			}
			// asusd reads whatever the link resolves to, so the target's own
			// subtree is held to the same rules.
			expanded[path] = true
			return walk(target, true)
		}
		if info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("unsafe asusd data path %s: must not be group- or world-writable", path)
		}
		if !info.IsDir() || !recurse {
			return nil
		}
		expanded[path] = true
		entries, err := readDir(path)
		if err != nil {
			return fmt.Errorf("reading asusd data directory %s: %w", path, err)
		}
		for _, entry := range entries {
			if err := walk(filepath.Join(path, entry.Name()), true); err != nil {
				return err
			}
		}
		return nil
	}

	// asusd reads only <root>/share/asusd, so <root>/share is checked itself
	// without requiring the rest of its tree to be root-owned.
	if err := walk(root+"/share", false); err != nil {
		return err
	}
	return walk(root+"/share/asusd", true)
}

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

// ASUSHost binds the host operations ApplyASUSService needs.
type ASUSHost struct {
	Install          func(context.Context) (bool, error)
	Remove           func() error
	ReadExecStart    func(context.Context, string) (string, error)
	UnitExists       func(context.Context, string) bool
	EvalSymlinks     func(string) (string, error)
	Lstat            func(string) (fs.FileInfo, error)
	ReadDir          func(string) ([]fs.DirEntry, error)
	Run              Runner
	SELinuxEnforcing bool
	SemanagePath     string
	ChconPath        string
	RestoreconPath   string
	Stdout           io.Writer
}

// ApplyASUSService admits only the fixed asus-enable and asus-disable operations.
// Enable installs the verified asusctl daemon payload when needed, applies
// SELinux contexts, validates asusd.service (and optional asus-shutdown.service)
// and its data tree, enables the units, and reloads udev rules. Disable stops
// and disables those services, removes the daemon payload and config files, and
// reloads systemd and udev.
func ApplyASUSService(ctx context.Context, invocation Invocation, host ASUSHost) error {
	stdout := host.Stdout
	if stdout == nil {
		stdout = io.Discard
	}

	switch invocation.Command {
	case CommandASUSEnable:
		if invocation.DryRun {
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would install verified asusctl daemon into %s\n", asusPrefix); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [daemon-reload]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [kill --signal=SIGKILL asus-shutdown.service asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [reset-failed asus-shutdown.service asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if host.SELinuxEnforcing {
				if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would relabel %s for SELinux\n", asusPrefix); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [enable --now asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [control --reload]\n", ASUSUdevadmPath); err != nil {
				return err
			}
			_, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [trigger --subsystem-match=platform --sysname-match=asus-nb-wmi]\n", ASUSUdevadmPath)
			return err
		}

		if host.Install != nil {
			changed, err := host.Install(ctx)
			if err != nil {
				return err
			}
			if changed {
				if err := host.Run(ctx, nil, ASUSSystemctlPath, "daemon-reload"); err != nil {
					return fmt.Errorf("reloading systemd units: %w", err)
				}
				// The shipped asus-shutdown unit defers SIGTERM and disables
				// systemd's follow-up SIGKILL, so reap an older process before
				// clearing failed state and starting the new units.
				_ = host.Run(ctx, nil, ASUSSystemctlPath, "kill", "--signal=SIGKILL", "asus-shutdown.service", "asusd.service")
				_ = host.Run(ctx, nil, ASUSSystemctlPath, "reset-failed", "asus-shutdown.service", "asusd.service")
			}
		}

		if host.SELinuxEnforcing {
			if err := applyASUSSELinux(ctx, host); err != nil {
				return err
			}
		}

		execStart, err := host.ReadExecStart(ctx, "asusd.service")
		if err != nil {
			return fmt.Errorf("reading installed asusd.service: %w", err)
		}
		if err := ValidateASUSService(execStart, "asusd", host.EvalSymlinks, host.Lstat); err != nil {
			return err
		}

		if err := ValidateASUSDataDir(host.EvalSymlinks, host.Lstat, host.ReadDir); err != nil {
			return err
		}

		hasShutdown := host.UnitExists(ctx, "asus-shutdown.service")
		if hasShutdown {
			shutdownExec, err := host.ReadExecStart(ctx, "asus-shutdown.service")
			if err != nil {
				return fmt.Errorf("reading installed asus-shutdown.service: %w", err)
			}
			if err := ValidateASUSService(shutdownExec, "asus-shutdown", host.EvalSymlinks, host.Lstat); err != nil {
				return err
			}
		}

		if err := host.Run(ctx, nil, ASUSSystemctlPath, "enable", "--now", "asusd.service"); err != nil {
			return fmt.Errorf("enabling asusd.service: %w", err)
		}
		if hasShutdown {
			if err := host.Run(ctx, nil, ASUSSystemctlPath, "enable", "--now", "asus-shutdown.service"); err != nil {
				return fmt.Errorf("enabling asus-shutdown.service: %w", err)
			}
		}

		if err := host.Run(ctx, nil, ASUSUdevadmPath, "control", "--reload"); err != nil {
			return fmt.Errorf("reloading udev rules: %w", err)
		}
		// Replay events for the asus-nb-wmi platform device the new udev rules
		// key on (DRIVER=="asus-nb-wmi"), without re-firing every device on the
		// system. An input-subsystem trigger would never replay that platform
		// device, so the rule's systemd unit would not start until the next reboot.
		if err := host.Run(ctx, nil, ASUSUdevadmPath, "trigger", "--subsystem-match=platform", "--sysname-match=asus-nb-wmi"); err != nil {
			return fmt.Errorf("triggering udev events: %w", err)
		}
		return nil

	case CommandASUSDisable:
		if invocation.DryRun {
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [disable --now asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [kill --signal=SIGKILL asus-shutdown.service asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [reset-failed asus-shutdown.service asusd.service]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would remove %s and ASUS system configuration files\n", asusPrefix); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [daemon-reload]\n", ASUSSystemctlPath); err != nil {
				return err
			}
			_, err := fmt.Fprintf(stdout, "[DRY-RUN] would execute: %s [control --reload]\n", ASUSUdevadmPath)
			return err
		}

		if host.UnitExists(ctx, "asus-shutdown.service") {
			_ = host.Run(ctx, nil, ASUSSystemctlPath, "disable", "--now", "asus-shutdown.service")
		}
		if host.UnitExists(ctx, "asusd.service") {
			if err := host.Run(ctx, nil, ASUSSystemctlPath, "disable", "--now", "asusd.service"); err != nil {
				return fmt.Errorf("disabling asusd.service: %w", err)
			}
		}
		// asus-shutdown may outlive disable --now because its unit defers
		// SIGTERM and sets SendSIGKILL=no. Kill through systemd so the signal
		// remains scoped to the service cgroups before removing their binaries.
		_ = host.Run(ctx, nil, ASUSSystemctlPath, "kill", "--signal=SIGKILL", "asus-shutdown.service", "asusd.service")
		_ = host.Run(ctx, nil, ASUSSystemctlPath, "reset-failed", "asus-shutdown.service", "asusd.service")
		if host.Remove != nil {
			if err := host.Remove(); err != nil {
				return err
			}
		}
		if host.SELinuxEnforcing && host.SemanagePath != "" {
			_ = host.Run(ctx, nil, host.SemanagePath, "fcontext", "-d", asusInstallRoot+"(/.*)?")
		}
		_ = host.Run(ctx, nil, ASUSSystemctlPath, "daemon-reload")
		_ = host.Run(ctx, nil, ASUSUdevadmPath, "control", "--reload")
		return nil

	default:
		return fmt.Errorf("unsupported ASUS service command %q", invocation.Command)
	}
}

func applyASUSSELinux(ctx context.Context, host ASUSHost) error {
	binPattern := asusInstallRoot + "(/.*)?"
	if host.SemanagePath != "" {
		if err := host.Run(ctx, nil, host.SemanagePath, "fcontext", "-a", "-t", "bin_t", binPattern); err != nil {
			if err := host.Run(ctx, nil, host.SemanagePath, "fcontext", "-m", "-t", "bin_t", binPattern); err != nil {
				return fmt.Errorf("setting SELinux fcontext for %s: %w", asusInstallRoot, err)
			}
		}
	} else if host.ChconPath != "" {
		if err := host.Run(ctx, nil, host.ChconPath, "-R", "-t", "bin_t", asusInstallRoot); err != nil {
			return fmt.Errorf("relabeling %s: %w", asusInstallRoot, err)
		}
	}
	if host.RestoreconPath != "" {
		if err := host.Run(ctx, nil, host.RestoreconPath, "-RF",
			asusPrefix,
			"/etc/systemd/system/asusd.service",
			"/etc/systemd/system/asus-shutdown.service",
			"/etc/udev/rules.d/99-asusd.rules",
			"/etc/dbus-1/system.d/asusd.conf",
			"/etc/asusd",
		); err != nil {
			return fmt.Errorf("restoring SELinux contexts for ASUS daemon: %w", err)
		}
	}
	return nil
}
