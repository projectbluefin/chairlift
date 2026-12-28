// Package homebrew provides an interface to the Homebrew package manager
package homebrew

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/outputtail"
)

const (
	// readTimeout bounds read-only brew commands (listing, searching, info).
	readTimeout = 30 * time.Second
	// mutationTimeout bounds state-changing brew commands, which may download
	// and build packages and therefore need a far larger budget.
	mutationTimeout = 30 * time.Minute
	// waitDelay bounds how long Wait blocks after the process group has been
	// signalled. brew's helpers (git, curl, download workers) inherit the
	// stdout/stderr pipes, so a straggler could otherwise hold Wait open
	// forever even though the command itself is gone.
	waitDelay = 5 * time.Second
	// commandOutputTailLimit bounds retained mutation output used only for
	// diagnostics after a command fails. Successful mutation output is discarded.
	commandOutputTailLimit = 64 * 1024
)

type commandOutputWriter interface {
	Write([]byte) (int, error)
	String() string
}

func commandOutputWriters(args []string) (commandOutputWriter, commandOutputWriter, bool) {
	if isStateChanging(args) {
		return outputtail.New(commandOutputTailLimit), outputtail.New(commandOutputTailLimit), true
	}
	return &bytes.Buffer{}, &bytes.Buffer{}, false
}

// Error represents a Homebrew-related error. Err, when non-nil, carries the
// underlying cause (for example context.DeadlineExceeded or
// context.Canceled) so callers can classify it with errors.Is.
//
// Detail, when non-empty, is the one-line diagnosis a failed state-changing
// command printed — what brew said went wrong, without Message's
// "Brew command failed:" framing — so a view can say why an install failed
// without parsing Message.
type Error struct {
	Message string
	Detail  string
	Err     error
}

func (e *Error) Error() string {
	return e.Message
}

// Unwrap exposes the underlying cause to errors.Is/errors.As.
func (e *Error) Unwrap() error {
	return e.Err
}

// NotFoundError is returned when Homebrew is not installed
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	return e.Message
}

// Package represents an installed Homebrew package
type Package struct {
	Name string `json:"name"`
	// FullName is the package's qualified name: the bare name for a
	// homebrew/core package, and "owner/repo/name" for one from a tap.
	// A Brewfile names a tap package in that qualified form, so the
	// inventory can be matched against a collection entry exactly
	// instead of guessing from the bare name alone.
	FullName string `json:"full_name"`
	// Tap is the package's source: homebrew/core for formulae,
	// homebrew/cask for casks, or owner/repository for a third-party tap.
	Tap                string   `json:"tap"`
	Version            string   `json:"version"`
	InstalledOnRequest bool     `json:"installed_on_request"`
	Pinned             bool     `json:"pinned"`
	Outdated           bool     `json:"outdated"`
	Dependencies       []string `json:"dependencies,omitempty"`
	// AvailableVersion is the version `brew outdated` reports an outdated
	// package would move to. Every other listing leaves it empty.
	AvailableVersion string `json:"available_version,omitempty"`
}

// QualifiedName is the name a Brewfile would use for this package: the
// qualified name when the package comes from a tap, the bare name
// otherwise.
func (p Package) QualifiedName() string {
	if p.FromTap() {
		return p.Tap + "/" + p.Name
	}
	if p.FullName != "" {
		return p.FullName
	}
	return p.Name
}

// CoreTap is the tap field Homebrew reports for a package that comes from
// homebrew/core rather than from a third-party tap.
const CoreTap = "homebrew/core"

// CaskTap is Homebrew's official cask repository, not a third-party source.
const CaskTap = "homebrew/cask"

// FromTap reports whether the package comes from a third-party source rather
// than Homebrew's official formula or cask repositories.
func (p Package) FromTap() bool {
	return p.Tap != "" && p.Tap != CoreTap && p.Tap != CaskTap
}

// PackageKind identifies the Homebrew formula or cask namespace.
type PackageKind string

const (
	Formula PackageKind = "formula"
	Cask    PackageKind = "cask"
)

// stateChangingCommands are commands that modify system state
var stateChangingCommands = map[string]bool{
	"install":   true,
	"uninstall": true,
	"remove":    true,
	"upgrade":   true,
	"update":    true,
	"pin":       true,
	"unpin":     true,
	"bundle":    true,
	"cleanup":   true,
	"trust":     true,
	"untrust":   true,
	// tap clones a repository and changes which packages brew will
	// install from. Leaving it out would both run it for real under
	// --dry-run and bound a fresh clone by the 30-second read timeout.
	"tap": true,
}

// bundleSubcommand returns the first non-flag word after "bundle", or
// "install" for a bare `brew bundle`, which is what brew itself defaults to.
// It returns "" when args is not a bundle invocation.
func bundleSubcommand(args []string) string {
	if len(args) == 0 || args[0] != "bundle" {
		return ""
	}
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		return arg
	}
	return "install"
}

// isBundleInstall reports whether a brew invocation is `brew bundle install`.
// It is derived from argv, which no command output can influence, and that is
// the point: it is the gate on the stdout-derived untrusted-tap
// reclassification in runBrewCommandAt.
func isBundleInstall(args []string) bool {
	return bundleSubcommand(args) == "install"
}

// isStateChanging reports whether a brew invocation modifies system state
// (requiring mutationTimeout, bounded diagnostic output, and dry-run skipping)
// or is read-only (using readTimeout, full output, and active under dry-run).
func isStateChanging(args []string) bool {
	if len(args) == 0 {
		return false
	}
	cmd := args[0]
	if bundleSubcommand(args) != "" {
		// Reclassify brew bundle subcommands: check and list are read-only,
		// while install, dump, and any unrecognized subcommand remain
		// state-changing.
		return !isReadOnlyBundle(args)
	}
	if isTrustListing(args) {
		return false
	}
	return stateChangingCommands[cmd]
}

// isTrustListing reports whether args is exactly `brew trust --json=v1`,
// which prints the trust store and changes nothing. Any other `brew trust`
// argv, including one naming a target, stays state-changing.
func isTrustListing(args []string) bool {
	return len(args) == 2 && args[0] == "trust" && args[1] == "--json=v1"
}

// isReadOnlyBundle reports whether args is a read-only `brew bundle`
// subcommand (check or list). Install, dump, and any unrecognized
// subcommand are not.
func isReadOnlyBundle(args []string) bool {
	switch bundleSubcommand(args) {
	case "check", "list":
		return true
	default:
		return false
	}
}

// commandTimeout returns the timeout class for a brew invocation: the
// mutation timeout for state-changing commands, the read timeout otherwise.
func commandTimeout(args []string) time.Duration {
	if isStateChanging(args) {
		return mutationTimeout
	}
	return readTimeout
}

// runBrewCommand executes a brew command and returns the output
func runBrewCommand(args ...string) (string, error) {
	return runBrewCommandCtx(context.Background(), args...)
}

// runBrewCommandCtx is the single dry-run gate for brew: it applies the skip
// (before any exec.Cmd exists) and otherwise runs the command under ctx.
// Context-taking exported entry points such as Update pass the caller's context
// through, so cancellation propagates without a second gate that could drift
// out of sync. The command's time limit is applied further down, in
// runBrewWithBudget.
//
// The executable comes from brewExecutable, the same resolution IsInstalled
// reports through, so visibility and execution cannot name different binaries.
func runBrewCommandCtx(ctx context.Context, args ...string) (string, error) {
	if isStateChanging(args) && dryrun.Enabled() {
		msg := fmt.Sprintf("[DRY-RUN] Would execute: brew %s", strings.Join(args, " "))
		log.Println(msg)
		return msg, nil
	}

	return runBrewCommandAt(ctx, brewExecutable(), args...)
}

// runBrewCommandAt runs one command at exe with its default time limit, setting
// Homebrew's environment and process-group cancellation. The executable and
// context are parameters so tests can drive a fake script and control the
// deadline; production callers (runBrewCommandCtx) pass the path brewExecutable
// resolved, so the binary that runs is the one ExecutablePath reported as
// installed.
func runBrewCommandAt(ctx context.Context, exe string, args ...string) (string, error) {
	return runBrewWithBudget(ctx, exe, commandTimeout(args), nil, args...)
}

// brewLockPath places the lock outside var/homebrew/locks so `brew cleanup`
// never unlinks it; must match common's bluefin-brew-locked wrapper.
func brewLockPath(exe string) string {
	if !filepath.IsAbs(exe) {
		return ""
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "bin" {
		return filepath.Join(filepath.Dir(dir), "var", "bluefin-brew.lock")
	}
	return filepath.Join(dir, "bluefin-brew.lock")
}

func acquireBrewLock(ctx context.Context, exe string) (func(), error) {
	lockPath := brewLockPath(exe)
	if lockPath == "" {
		return func() {}, nil
	}
	if _, err := os.Stat(exe); err != nil {
		return func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// runBrewWithBudget gives the command budget to run. For a state-changing
// command the budget starts once the lock is held; the wait for the lock has
// its own mutationTimeout, so another program's long update costs this one no
// time and a lock that is never released still ends the wait.
func runBrewWithBudget(ctx context.Context, exe string, budget time.Duration, extraEnv []string, args ...string) (string, error) {
	if isStateChanging(args) {
		lockCtx, cancelLock := context.WithTimeout(ctx, mutationTimeout)
		unlock, err := acquireBrewLock(lockCtx, exe)
		cancelLock()
		if err != nil {
			display := exe
			if len(args) > 0 {
				display += " " + strings.Join(args, " ")
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return "", &Error{
					Message: fmt.Sprintf("Command '%s' timed out", display),
					Err:     context.DeadlineExceeded,
				}
			}
			if errors.Is(err, context.Canceled) {
				return "", &Error{
					Message: fmt.Sprintf("Command '%s' was canceled", display),
					Err:     context.Canceled,
				}
			}
			return "", &Error{
				Message: fmt.Sprintf("Failed to lock Homebrew for '%s': %v", display, err),
				Err:     err,
			}
		}
		defer unlock()
	}

	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	return runBrewCommandAtWithEnv(ctx, exe, extraEnv, args...)
}

// runBrewCommandAtWithEnv runs exe with args and extraEnv under ctx. Read-only
// commands return full stdout for parsers; state-changing commands discard
// successful output and retain only bounded stdout/stderr tails for failure
// diagnostics. It takes no lock and sets no time limit of its own:
// runBrewWithBudget does both before calling it.
//
// The command runs in its own process group and cancellation signals the
// whole group, so brew's helper processes (git, curl, download workers) die
// with it rather than being orphaned. cmd.Run still reaps the child.
func runBrewCommandAtWithEnv(ctx context.Context, exe string, extraEnv []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	// brew's own children (a cask preflight's rpm2cpio | cpio) resolve
	// tools on $PATH, which a direct launch does not give Homebrew.
	cmd.Env = WithBrewPath(os.Environ(), exe)
	if len(args) > 0 && args[0] == "tap-info" {
		// tap-info's JSON includes each tap's "private" flag, which brew
		// looks up on the GitHub API. On Linux its credential probe pipes
		// into `git credential-osxkeychain`, which does not exist, and brew
		// intermittently dies with "Error: Broken pipe" (Homebrew 7.0.8;
		// 2 of 6 ChairLift launches on Dakota). ChairLift reads only
		// "trusted", which is local, so the API lookup is switched off.
		cmd.Env = append(cmd.Env, "HOMEBREW_NO_GITHUB_API=1")
	}
	if isReadOnlyBundle(args) {
		// brew runs `brew update --auto-update` before every `bundle`
		// subcommand, including the read-only check the Apps page runs for
		// each collection on load. A read must not fetch and rewrite tap
		// state (or do so under --dry-run), so it skips the auto-update.
		cmd.Env = append(cmd.Env, "HOMEBREW_NO_AUTO_UPDATE=1")
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = waitDelay

	stdout, stderr, boundedOutput := commandOutputWriters(args)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if err != nil {
		display := exe
		if len(args) > 0 {
			display += " " + strings.Join(args, " ")
		}
		// Classify the context outcome first: the process was killed by our
		// own Cancel func, so the raw error would otherwise read
		// "signal: killed".
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return "", &Error{
				Message: fmt.Sprintf("Command '%s' timed out", display),
				Err:     context.DeadlineExceeded,
			}
		}
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			return "", &Error{
				Message: fmt.Sprintf("Command '%s' was canceled", display),
				Err:     context.Canceled,
			}
		}
		stderrText := stderr.String()
		diagnosticText := stderrText
		if boundedOutput {
			// A state-changing command splits its diagnosis across both
			// streams — `brew bundle install` replays a failing entry's own
			// installer output on stdout and prints its summary on stderr —
			// so keeping only the non-empty one dropped the root cause
			// whenever the other stream also had content.
			diagnosticText = joinCommandStreams(stdout.String(), stderrText)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// The message below is distilled to one line for the UI, so the
			// full retained output is logged here: it is the evidence a bug
			// report needs, and nothing else preserves it.
			// Only for state-changing commands: a read-only `brew search`
			// exits 1 with "No formulae or casks found" when one namespace
			// has no matches, and searchKind treats that as an empty result,
			// not a failure worth a log line.
			if boundedOutput {
				if trimmed := strings.TrimSpace(diagnosticText); trimmed != "" {
					log.Printf("Command '%s' failed:\n%s", display, trimmed)
				}
			}
			// Only a state-changing command is distilled to one line: its
			// full output is in the log above and its stdout replay is what
			// made the message unreadable. A read-only command keeps its
			// whole stderr in the error, as before, since nothing else
			// preserves it and callers such as searchKind match on it.
			message := diagnosticText
			if boundedOutput {
				message = summarizeDiagnostic(diagnosticText)
			}
			// Only `brew bundle install` replays a third-party installer's
			// own stdout into the diagnostic, and only it prints the
			// parseable "from untrusted tap <user>/<tap>" line on stdout
			// while stderr carries just the bundle summary. Everything
			// derived from stdout is therefore gated on argv — which no
			// command output can influence — so a formula that prints a
			// forged "Error: ... from untrusted tap attacker/tap" line
			// during an ordinary `brew install`/`upgrade` cannot turn an
			// unrelated failure into a `brew trust` suggestion for a tap it
			// chose.
			bundleInstall := isBundleInstall(args)
			if isUntrustedTapMessage(stderrText) {
				// brew's own stderr corroborates the classification here;
				// the tap name still comes from stderr when it names one.
				tap, ok := untrustedTapFromErrorLine(stderrText)
				if !ok && bundleInstall {
					tap, _ = untrustedTapFromErrorLine(diagnosticText)
				}
				return "", &UntrustedTapError{Message: fmt.Sprintf("Brew command failed: %s", message), Tap: tap}
			}
			if bundleInstall {
				if tap, ok := untrustedTapFromErrorLine(diagnosticText); ok {
					return "", &UntrustedTapError{Message: fmt.Sprintf("Brew command failed: %s", message), Tap: tap}
				}
			}
			// Gated on argv like the bundle check above: only an uninstall
			// prints Homebrew's dependents refusal, read from its stderr.
			if len(args) > 0 && args[0] == "uninstall" {
				if dependents, ok := uninstallDependents(stderrText); ok {
					return "", &DependentsError{Message: fmt.Sprintf("Brew command failed: %s", message), Dependents: dependents}
				}
			}
			brewErr := &Error{Message: fmt.Sprintf("Brew command failed: %s", message), Err: err}
			if boundedOutput {
				brewErr.Detail = message
			}
			return "", brewErr
		}
		// exec.ErrNotFound covers a bare name missing from $PATH;
		// fs.ErrNotExist covers an explicit path that does not exist.
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return "", &NotFoundError{Message: "Homebrew not found. Please install Homebrew first."}
		}
		return "", &Error{Message: err.Error(), Err: err}
	}

	if boundedOutput {
		return "", nil
	}
	return stdout.String(), nil
}

// IsInstalled checks if Homebrew is installed and accessible.
//
// It asks ExecutablePath where brew is instead of assuming $PATH, so a host
// whose Homebrew is only reachable at the Linuxbrew install path — reached by
// a direct binary launch, which bypasses data/chairlift-wrapper.sh and the
// `brew shellenv` it runs — is reported as installed exactly when
// runBrewCommandCtx would find a binary to run (issue #207). An absent
// Homebrew short-circuits rather than exec'ing a command that cannot resolve.
func IsInstalled() bool {
	exe := ExecutablePath()
	if exe == "" {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "--version")
	err := cmd.Run()
	return err == nil
}

var (
	installedOnce   sync.Once
	installedResult bool
)

// IsInstalledCached returns a cached result of IsInstalled, running the check at most once.
func IsInstalledCached() bool {
	installedOnce.Do(func() {
		installedResult = IsInstalled()
	})
	return installedResult
}

// ListInstalledFormulae returns all installed formulae
func ListInstalledFormulae() ([]Package, error) {
	output, err := runBrewCommand("info", "--installed", "--json=v2", "--formula")
	if err != nil {
		return nil, err
	}

	return parsePackagesJSON(output, true)
}

// ListInstalledCasks returns all installed casks.
//
// The answer is receipt-based on purpose. Two taps can define the same cask
// token (projectbluefin/tap and ublue-os/tap both ship chairlift and
// bluefin-wallpapers-extra), and Homebrew versions whose installed-cask query
// loads the cask definition refuse with "Cask <token> exists in multiple taps"
// instead of listing the inventory (#835). Every package's Tap and FullName
// therefore come from its Caskroom receipt, which cannot be ambiguous, and a
// refused query falls back to those receipts entirely.
func ListInstalledCasks() ([]Package, error) {
	output, err := runBrewCommand("info", "--installed", "--json=v2", "--cask")
	if err != nil {
		if !isAmbiguousCaskError(err) {
			return nil, err
		}
		log.Printf("installed casks could not be resolved by token; reading Caskroom receipts: %v", err)
		return installedCaskInventory()
	}

	packages, err := parsePackagesJSON(output, false)
	if err != nil {
		return nil, err
	}
	return applyReceiptTaps(packages), nil
}

// parsePackagesJSON parses the JSON output from brew info
func parsePackagesJSON(jsonData string, isFormula bool) ([]Package, error) {
	var data struct {
		Formulae []struct {
			Name     string `json:"name"`
			FullName string `json:"full_name"`
			Tap      string `json:"tap"`
			Versions struct {
				Stable string `json:"stable"`
			} `json:"versions"`
			Installed []struct {
				Version            string `json:"version"`
				InstalledOnRequest bool   `json:"installed_on_request"`
			} `json:"installed"`
			Pinned   bool `json:"pinned"`
			Outdated bool `json:"outdated"`
		} `json:"formulae"`
		Casks []struct {
			Token     string `json:"token"`
			FullToken string `json:"full_token"`
			Tap       string `json:"tap"`
			Version   string `json:"version"`
			Installed string `json:"installed"`
			Outdated  bool   `json:"outdated"`
		} `json:"casks"`
	}

	if err := json.Unmarshal([]byte(jsonData), &data); err != nil {
		return nil, &Error{Message: fmt.Sprintf("Failed to parse JSON: %v", err)}
	}

	var packages []Package

	if isFormula {
		for _, f := range data.Formulae {
			if len(f.Installed) == 0 {
				continue
			}
			packages = append(packages, Package{
				Name:               f.Name,
				FullName:           f.FullName,
				Tap:                f.Tap,
				Version:            f.Installed[0].Version,
				InstalledOnRequest: f.Installed[0].InstalledOnRequest,
				Pinned:             f.Pinned,
				Outdated:           f.Outdated,
			})
		}
	} else {
		for _, c := range data.Casks {
			packages = append(packages, Package{
				Name:     c.Token,
				FullName: c.FullToken,
				Tap:      c.Tap,
				Version:  c.Installed,
				Outdated: c.Outdated,
			})
		}
	}

	return packages, nil
}

// ListOutdated returns all outdated packages
func ListOutdated() ([]Package, error) {
	output, err := runBrewCommand("outdated", "--json=v2")
	if err != nil {
		return nil, err
	}

	var data struct {
		Formulae []struct {
			Name              string   `json:"name"`
			InstalledVersions []string `json:"installed_versions"`
			CurrentVersion    string   `json:"current_version"`
			Pinned            bool     `json:"pinned"`
		} `json:"formulae"`
		Casks []struct {
			Name              string   `json:"name"`
			InstalledVersions []string `json:"installed_versions"`
			CurrentVersion    string   `json:"current_version"`
		} `json:"casks"`
	}

	if err := json.Unmarshal([]byte(output), &data); err != nil {
		return nil, &Error{Message: fmt.Sprintf("Failed to parse JSON: %v", err)}
	}

	var packages []Package
	for _, f := range data.Formulae {
		packages = append(packages, Package{
			Name:             f.Name,
			Version:          strings.Join(f.InstalledVersions, ", "),
			AvailableVersion: f.CurrentVersion,
			Outdated:         true,
			Pinned:           f.Pinned,
		})
	}
	for _, c := range data.Casks {
		packages = append(packages, Package{
			Name:             c.Name,
			Version:          strings.Join(c.InstalledVersions, ", "),
			AvailableVersion: c.CurrentVersion,
			Outdated:         true,
		})
	}

	return packages, nil
}

// Tap adds a third-party tap. It is required before installing a package by
// its qualified user/tap/name: brew refuses the shorthand for a tap that is
// not already present, rather than silently trusting it.
func Tap(name string) error {
	_, err := runBrewCommand("tap", name)
	return err
}

// Install installs a package
func Install(name string, isCask bool) error {
	args := []string{"install"}
	if isCask {
		args = append(args, "--cask")
	}
	args = append(args, name)

	_, err := runBrewCommand(args...)
	return err
}

// InstallMany installs several packages of one kind in a single Homebrew
// transaction: `brew install [--cask] <name>…`. One transaction per kind
// keeps a partially selected collection's install to one command per
// package manager, instead of one command per package.
//
// An empty list is a no-op: Homebrew refuses `brew install` with no
// argument, so the caller must never reach it.
func InstallMany(names []string, isCask bool) error {
	if len(names) == 0 {
		return nil
	}

	args := []string{"install"}
	if isCask {
		args = append(args, "--cask")
	}
	args = append(args, names...)

	_, err := runBrewCommand(args...)
	return err
}

// Uninstall removes a package.
//
// A cask is uninstalled by the tap that owns its installed receipt. A bare
// token is ambiguous as soon as two taps ship the same cask, and brew refuses
// it with "Cask <token> exists in multiple taps" rather than removing the
// copy that is actually installed (#835). A preview resolves nothing: it runs
// no command, so there is no target to disambiguate yet.
func Uninstall(name string, isCask bool) error {
	args := []string{"uninstall"}
	if isCask {
		args = append(args, "--cask")
		if !dryrun.Enabled() {
			name = qualifiedInstalledCask(name)
		}
	}
	args = append(args, name)

	_, err := runBrewCommand(args...)
	return err
}

// Upgrade upgrades one package or all packages. The caller's context also
// bounds the mutation so Update All cancellation stops an in-flight upgrade.
func Upgrade(ctx context.Context, name string) error {
	args := []string{"upgrade"}
	if name != "" {
		args = append(args, name)
	}

	_, err := runBrewCommandCtx(ctx, args...)
	return err
}

// Update updates Homebrew itself. It runs under ctx so an enclosing run's
// cancellation — Update All, for example — propagates into the command and
// stops it, instead of the command ignoring the parent deadline and running to
// its own 30-minute budget. That budget starts once the Homebrew lock is held.
func Update(ctx context.Context) error {
	_, err := runBrewCommandCtx(ctx, "update")
	return err
}

// Pin pins a package
func Pin(name string) error {
	_, err := runBrewCommand("pin", name)
	return err
}

// Unpin unpins a package
func Unpin(name string) error {
	_, err := runBrewCommand("unpin", name)
	return err
}

// BundleDump dumps installed packages to a Brewfile
func BundleDump(path string, force bool) error {
	args := []string{"bundle", "dump"}
	if path != "" {
		args = append(args, "--file="+path)
	}
	if force {
		args = append(args, "--force")
	}

	_, err := runBrewCommand(args...)
	return err
}

// BundleInstall installs packages from a Brewfile
func BundleInstall(path string) error {
	args := []string{"bundle", "install"}
	if path != "" {
		args = append(args, "--file="+path)
	}

	_, err := runBrewCommand(args...)
	return err
}

// BundleInstallTrusted installs a Brewfile and honours the trust the file
// declares: every tap it marks `trusted: true` is cloned and trusted before
// `brew bundle install` loads the collection's casks, and nothing else is
// tapped or trusted here.
//
// It exists because Homebrew applies that flag only while tapping, so a tap
// that is already present stays untrusted and refuses every cask the
// collection names (#816). The returned count is how many taps the trust
// store gained, so the caller can say so rather than escalating silently.
func BundleInstallTrusted(path string) (trustedTaps int, err error) {
	store, err := ReadTrustStore()
	if err != nil {
		log.Printf("Could not read the Homebrew trust store: %v", err)
	}
	taps, err := BundleTaps(path)
	if err != nil {
		return 0, fmt.Errorf("read the tap declarations of %q: %w", path, err)
	}
	for _, tap := range taps {
		if !tap.Trusted {
			continue
		}
		change, err := PrepareTap(tap.Name, &store)
		if err != nil {
			return trustedTaps, err
		}
		if change == TrustChangedTap {
			trustedTaps++
		}
	}
	return trustedTaps, BundleInstall(path)
}

// BundleStatus represents the multi-state status of a Brewfile bundle.
type BundleStatus string

const (
	BundleInstalled       BundleStatus = "installed"
	BundleUpdateAvailable BundleStatus = "update_available"
	BundleNotInstalled    BundleStatus = "not_installed"
	BundleIndeterminate   BundleStatus = "indeterminate"
)

// DisplayName returns a human-readable representation of the bundle status.
func (s BundleStatus) DisplayName() string {
	switch s {
	case BundleInstalled:
		return "Installed"
	case BundleUpdateAvailable:
		return "Update Available"
	case BundleNotInstalled:
		return "Not Installed"
	default:
		return "Indeterminate"
	}
}

type exitCoder interface {
	ExitCode() int
}

func exitCode(err error) int {
	var ec exitCoder
	if errors.As(err, &ec) {
		return ec.ExitCode()
	}
	return -1
}

func isMalformedManifestError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, term := range []string{
		"syntax error",
		"undefined method",
		"loaderror",
		"malformed",
		"failed to parse",
		"cannot load such file",
	} {
		if strings.Contains(msg, term) {
			return true
		}
	}
	return false
}

// BundleCheck checks the multi-state status of a Brewfile bundle using a two-pass check:
// 1. Pass 1: `brew bundle check --file=<path>` -> exit 0: Installed.
// 2. Pass 2: If exit != 0, re-run with `--no-upgrade` -> exit 0: Update Available; exit 1: Not Installed.
// 3. Other errors (timeout, malformed manifest) -> Indeterminate/Error.
func BundleCheck(path string) (BundleStatus, error) {
	return bundleCheckWith(runBrewCommand, path)
}

func bundleCheckWith(run func(...string) (string, error), path string) (BundleStatus, error) {
	pass1Args := []string{"bundle", "check"}
	if path != "" {
		pass1Args = append(pass1Args, "--file="+path)
	}

	_, err1 := run(pass1Args...)
	if err1 == nil {
		return BundleInstalled, nil
	}

	if errors.Is(err1, context.DeadlineExceeded) || errors.Is(err1, context.Canceled) {
		return BundleIndeterminate, err1
	}
	if isMalformedManifestError(err1) {
		return BundleIndeterminate, err1
	}
	// Homebrew's bundle check resolves each cask by bare token. Once two taps
	// define one, the check exits 1 for a reason that is not "not installed",
	// and pass 2 would repeat it; reporting the manifest as not installed
	// would be a wrong answer for a collection that is in fact installed.
	if isAmbiguousCaskError(err1) {
		return BundleIndeterminate, err1
	}

	code1 := exitCode(err1)
	if code1 != 1 {
		return BundleIndeterminate, err1
	}

	pass2Args := []string{"bundle", "check", "--no-upgrade"}
	if path != "" {
		pass2Args = append(pass2Args, "--file="+path)
	}

	_, err2 := run(pass2Args...)
	if err2 == nil {
		return BundleUpdateAvailable, nil
	}

	if errors.Is(err2, context.DeadlineExceeded) || errors.Is(err2, context.Canceled) {
		return BundleIndeterminate, err2
	}
	if isMalformedManifestError(err2) || isAmbiguousCaskError(err2) {
		return BundleIndeterminate, err2
	}

	code2 := exitCode(err2)
	if code2 == 1 {
		return BundleNotInstalled, nil
	}

	return BundleIndeterminate, err2
}

// Cleanup removes old versions, outdated downloads, and clears cache
func Cleanup() (string, error) {
	return runBrewCommand("cleanup")
}
