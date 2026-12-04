package homebrew

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

const (
	askpassCask      = "ublue-os/tap/asusctl-linux"
	askpassCaskToken = "asusctl-linux"
)

var defaultAskpassCandidates = []string{
	"/usr/libexec/gcr4-ssh-askpass",
	"/usr/libexec/openssh/gnome-ssh-askpass",
	"/usr/bin/ksshaskpass",
	"/usr/libexec/openssh/ssh-askpass",
}

var resolveAskpassFn = func() string {
	return resolveSudoAskpass(os.Stat, defaultAskpassCandidates)
}

// ResolveSudoAskpass returns a graphical askpass helper suitable for Homebrew's
// SUDO_ASKPASS when installing or uninstalling ublue-os/tap/asusctl-linux.
func ResolveSudoAskpass() string {
	return resolveAskpassFn()
}

func resolveSudoAskpass(stat func(string) (os.FileInfo, error), candidates []string) string {
	for _, candidate := range candidates {
		if isExecutableRegularFile(stat, candidate) {
			return candidate
		}
	}
	return ""
}

func isExecutableRegularFile(stat func(string) (os.FileInfo, error), path string) bool {
	info, err := stat(path)
	return err == nil && info != nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// InstallCaskWithAskpass installs a cask whose postflight requires sudo via
// SUDO_ASKPASS so Homebrew prompts graphically instead of failing without a TTY.
func InstallCaskWithAskpass(name string) error {
	return runCaskWithAskpass("install", name)
}

// UninstallCaskWithAskpass uninstalls a cask whose uninstall steps require sudo
// via SUDO_ASKPASS.
func UninstallCaskWithAskpass(name string) error {
	return runCaskWithAskpass("uninstall", name)
}

// ValidateCaskUninstallWithAskpass reports whether name resolves to the
// ublue-os/tap asusctl-linux cask that ADR-0025 limits administrator prompts
// to. A bare token is resolved through its install receipt, so a same-named
// cask from another tap is refused; the fully qualified name is already scoped.
// UninstallCaskWithAskpass applies the same rule; callers that stop services or
// remove other packages first validate here, so a refusal cannot leave the
// laptop half torn down.
func ValidateCaskUninstallWithAskpass(name string) error {
	if qualifiedInstalledCask(name) != askpassCask {
		return &Error{Message: "administrator prompts are limited to " + askpassCask}
	}
	return nil
}

func runCaskWithAskpass(verb, name string) error {
	if name != askpassCask && name != askpassCaskToken {
		return &Error{Message: "administrator prompts are limited to " + askpassCask}
	}
	target := askpassCask
	if verb == "uninstall" && !dryrun.Enabled() {
		if err := ValidateCaskUninstallWithAskpass(name); err != nil {
			return err
		}
	}
	args := []string{verb, "--cask", target}
	if dryrun.Enabled() {
		log.Printf("[DRY-RUN] Would execute: brew %s", strings.Join(args, " "))
		return nil
	}
	askpass := ResolveSudoAskpass()
	if askpass == "" {
		return &Error{Message: "no graphical password prompt (askpass) is installed on this system"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), mutationTimeout)
	defer cancel()
	_, err := runBrewCommandAtWithEnv(ctx, brewExecutable(), []string{"SUDO_ASKPASS=" + askpass}, args...)
	return err
}

// IsSudoAuthCancelled reports whether an error from a SUDO_ASKPASS-backed cask
// run indicates the user dismissed or cancelled the graphical password prompt.
func IsSudoAuthCancelled(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"no password was provided",
		"unable to read password",
		"conversation failed",
		"3 incorrect password attempts",
		"incorrect password attempt",
		"incorrect authentication attempt",          // sudo-rs (Dakota): "Incorrect authentication attempt" / "maximum N incorrect authentication attempts"
		"authentication required but not attempted", // sudo-rs (Dakota): NoPasswordProvided when the askpass prompt is dismissed
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
