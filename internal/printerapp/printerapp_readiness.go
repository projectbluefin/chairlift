package printerapp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// State is one printer application's lifecycle state as the Features page
// shows it. It is the printer port of aistack.State.
type State int

const (
	// StateUnavailable: this host cannot run printer applications (no
	// Podman, so no quadlet to install into).
	StateUnavailable State = iota
	// StateOff: ChairLift's unit is not installed.
	StateOff
	// StateStarting: the unit is installed and the service is either not
	// yet checked or reported activating.
	StateStarting
	// StateReady: the unit is installed and systemd reports the service
	// active. Its web page and IPP endpoint are on the app's port.
	StateReady
	// StateFailed: the unit is installed but the service is not running —
	// failed, inactive, or the check itself could not be made.
	StateFailed
	// StateFailedDeviceAccess: the unit is installed but cannot access the
	// printer device in rootless mode (permission denied on /dev/usb, /dev/bus/usb, etc.).
	StateFailedDeviceAccess
	// StateFailedImage: the unit is installed but the container image is
	// unavailable or failed to pull.
	StateFailedImage
	// StateFailedPlugin: the unit is installed but proprietary driver/plugin
	// verification failed (signature or checksum mismatch).
	StateFailedPlugin
	// StateFailedCrash: the unit is installed but the service crashed
	// (exited with fatal signal, core dump, or fatal error).
	StateFailedCrash
)

// Facts are the observations Resolve derives a State from.
type Facts struct {
	// Capable is the host capability floor (Podman present).
	Capable bool
	// UnitPresent reports whether ChairLift's quadlet file exists.
	UnitPresent bool
	// Checked is true once ProbeActive has answered.
	Checked bool
	// Active is systemd's is-active word for the service; meaningful only
	// when Checked, and empty when the check could not be made.
	Active string
}

// Observe returns the non-blocking facts — the unit file's presence — and is
// safe on the GTK main thread. Readiness is a systemctl query and comes from
// ProbeActive, off the main thread.
func Observe(app App, capable bool) Facts {
	return Facts{
		Capable:     capable,
		UnitPresent: IsEnabled(app),
	}
}

// InstalledBeforeVerification reports whether the installed unit was written
// before ChairLift verified driver signatures (ADR-0023). Such a unit still
// carries AutoUpdate=registry, so Podman keeps pulling the family's moving
// tag without a signature check until the family is turned off and on again.
// It reads one small file and is safe on the GTK main thread.
func InstalledBeforeVerification(app App) bool {
	path, err := UnitPath(app)
	if err != nil {
		return false
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(content), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(key) == "AutoUpdate" && strings.TrimSpace(value) == "registry" {
			return true
		}
	}
	return false
}

// InstalledWithPublishedPort reports whether the installed unit still
// publishes its port, the form ADR-0026 replaced. PAPPL 1.4.13 answers such a
// unit's setup page with 400 and its administration with 403, so the row says
// how to rewrite it: turning the family off and on writes the current form, and
// a driver update does the same. It reads one small file and is safe on the GTK
// main thread.
func InstalledWithPublishedPort(app App) bool {
	path, err := UnitPath(app)
	if err != nil {
		return false
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	inContainer := false
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inContainer = line == "[Container]"
			continue
		}
		if inContainer && strings.HasPrefix(line, "PublishPort=") {
			return true
		}
	}
	return false
}

// ProbeActive asks systemd whether the app's service is running and returns
// its is-active word: "active", "activating", "inactive", "failed", and so
// on. systemctl exits non-zero for anything but active, so the exit status
// is not the answer; the word is. Output that is not a single word is not a
// state — it is systemctl explaining why it could not answer (no user
// manager, no bus) — and is returned as the error instead.
//
// An active service is also checked against the host's listening sockets:
// on host networking, an image that ignores PRINTER_APP_LISTEN_HOSTNAME would
// serve unauthenticated IPP and web administration to the LAN. Any listener
// on the app's port that is not 127.0.0.1 or ::1 stops the unit and answers
// "failed"; a check that cannot be made fails closed the same way. installVerified
// makes the same check after every start it performs, and every page probe
// applies it to whatever systemd already runs.
func ProbeActive(ctx context.Context, app App) (string, error) {
	output, err := runSystemctlOutput(ctx, "is-active", app.ServiceName())
	word := strings.TrimSpace(output)
	if word == "" || strings.ContainsAny(word, " \t\r\n") {
		if err != nil {
			return "", err
		}
		return "", errors.New("systemctl is-active gave no answer")
	}
	if word != "active" {
		return word, nil
	}
	if err := requireLoopbackOnly(ctx, app); err != nil {
		log.Printf("printerapp: %s failed its loopback-only check: %v", app.ServiceName(), err)
		return "failed", err
	}
	return word, nil
}

// listenerHosts is a seam for the host's listening sockets on one port. Each
// entry is the local address exactly as ss reports it: "127.0.0.1", "::1",
// "0.0.0.0", "::" or "*".
var listenerHosts = ssListenerHosts

// listenerGrace bounds how long ProbeActive waits for a just-active service
// to bind its port before treating the unit as unusable. An active container
// whose application has not opened its listener is not ready either.
var listenerGrace = 5 * time.Second

// listenerPoll is how often the listeners are re-read during listenerGrace.
var listenerPoll = 250 * time.Millisecond

// ssListenerHosts asks ss which local addresses are listening on port.
// -H drops the header and -l/-t/-n limit the answer to TCP listening sockets
// with numeric addresses. The "sport = :<port>" filter is ss's own expression,
// so an unrelated port cannot be mistaken for this application's.
func ssListenerHosts(ctx context.Context, port int) ([]string, error) {
	output, err := runCommand(ctx, "ss", "-Hltn", fmt.Sprintf("sport = :%d", port))
	if err != nil {
		return nil, fmt.Errorf("ss: %s: %w", strings.TrimSpace(output), err)
	}
	return listenerHostsFromSS(output, port), nil
}

// listenerHostsFromSS parses one ss output line per listening socket and
// returns the local host of every socket bound to port. The local address is
// the first field that ends in ":<port>"; the peer address follows it and a
// token such as ":180300" does not match ":18030".
func listenerHostsFromSS(output string, port int) []string {
	suffix := ":" + strconv.Itoa(port)
	var hosts []string
	for _, line := range strings.Split(output, "\n") {
		for _, field := range strings.Fields(line) {
			if !strings.HasSuffix(field, suffix) {
				continue
			}
			host, parsedPort, err := net.SplitHostPort(field)
			if err != nil || parsedPort != strconv.Itoa(port) {
				continue
			}
			hosts = append(hosts, host)
			break
		}
	}
	return hosts
}

// requireLoopbackOnly verifies that every socket listening on the app's port
// is loopback, waiting briefly for a just-started application to bind. A
// listener anywhere else means the image does not honour
// PRINTER_APP_LISTEN_HOSTNAME=localhost; on host networking that exposes
// unauthenticated IPP printing and web administration to the LAN, so the unit
// is stopped. The same failure closes a check that cannot be made at all.
func requireLoopbackOnly(ctx context.Context, app App) error {
	deadline := time.Now().Add(listenerGrace)
	for {
		hosts, err := listenerHosts(ctx, app.Port())
		if err != nil {
			return stopUnsafeUnit(ctx, app, fmt.Errorf("checking listeners on port %d: %w", app.Port(), err))
		}
		if len(hosts) > 0 {
			for _, host := range hosts {
				if host != "127.0.0.1" && host != "::1" {
					return stopUnsafeUnit(ctx, app, fmt.Errorf("port %d listens on %q, which is not loopback", app.Port(), host))
				}
			}
			return nil
		}
		if !time.Now().Before(deadline) {
			return stopUnsafeUnit(ctx, app, fmt.Errorf("nothing listens on port %d", app.Port()))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(listenerPoll):
		}
	}
}

// stopUnsafeUnit stops a service whose network boundary could not be proven
// and returns cause so the readiness answer is a failure, never ready.
func stopUnsafeUnit(ctx context.Context, app App, cause error) error {
	if err := runSystemctl(ctx, "stop", app.ServiceName()); err != nil {
		return fmt.Errorf("%w; stopping the unit also failed: %v", cause, err)
	}
	return fmt.Errorf("%w; unit stopped", cause)
}

// settlePoll is how often WaitSettled re-asks while the service is still
// activating; a seam so the test does not sleep.
var settlePoll = 2 * time.Second

// WaitSettled probes until the service leaves its transitional states —
// activating, reloading — or limit elapses, and returns the last word seen.
// A quadlet's start returns once the container is up, but the image pull
// that precedes a first start can leave the unit activating for a while;
// a row that showed "Starting…" forever would be a false indicator of the
// other kind. The context bounds every probe; a failed probe is returned at
// once rather than retried, because it is systemctl that could not answer.
func WaitSettled(ctx context.Context, app App, limit time.Duration) (string, error) {
	deadline := time.Now().Add(limit)
	for {
		word, err := ProbeActive(ctx, app)
		if err != nil || (word != "activating" && word != "reloading") || !time.Now().Before(deadline) {
			return word, err
		}
		select {
		case <-ctx.Done():
			return word, ctx.Err()
		case <-time.After(settlePoll):
		}
	}
}

// Resolve maps observations to a State. The unit file's presence decides
// whether the application is on; the is-active word decides whether "on"
// means running. Detailed failure classification comes from Diagnose or
// ProbeDiagnostics.
func Resolve(f Facts) State {
	return Diagnose(DiagnosticInput{
		Capable:     f.Capable,
		UnitPresent: f.UnitPresent,
		Checked:     f.Checked,
		Active:      f.Active,
	})
}

// On reports whether the switch should read on in this state.
func (s State) On() bool {
	switch s {
	case StateStarting, StateReady, StateFailed,
		StateFailedDeviceAccess, StateFailedImage, StateFailedPlugin, StateFailedCrash:
		return true
	default:
		return false
	}
}
