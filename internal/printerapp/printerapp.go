// Package printerapp implements ChairLift's printer support: rootless quadlets
// for the projectbluefin Printer Applications, one unit per printer.
//
// It is the printer port of internal/aistack. aistack writes one quadlet for
// the local-AI stack and drives it with `systemctl --user`; printerapp writes
// one quadlet per printer application and drives each the same way. Nothing
// here is privileged. Quadlet units live under the user's
// ~/.config/containers/systemd and are started with `systemctl --user`, so the
// container runs rootless in the invoking account. No pkexec route is involved,
// and on a bootc host nothing is layered onto the image.
//
// A printer application is a Family (a published image, one per driver family:
// Ghostscript, PostScript, HPLIP, Gutenprint) plus a unique app name. A family
// can host several printers, and each App gets its own unit, host port, and
// state volume, so one logical device has exactly one owner and one
// advertisement rather than two units fighting over the same port and volume.
package printerapp

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

const commandTimeout = 5 * time.Minute

const unitPrefix = "chairlift-printer-"

// portBase and portRange scope the ports a printer application may publish
// into when allocating dynamically.
const (
	portBase  = 18000
	portRange = 1000
)

// Family identifies one Printer Application family. Each runs its
// projectbluefin *-printer-app image from GHCR at the moving `:stable` tag,
// which the image's own release workflow advances. Enable verifies the
// signature and writes an immutable digest, never an auto-updating tag.
type Family struct {
	// ID is the lowercase identifier used in unit names and volume paths.
	ID string
	// DisplayName is the human-readable family name.
	DisplayName string
	// Image is the container image reference the unit runs.
	Image string
	// DefaultPort is the contracted port for this family.
	DefaultPort int
}

// App is one namespaced printer application: a Family plus a unique app name.
// Multiple apps may share a family's image, but each has its own unit, port,
// and volume, so one logical device has exactly one owner.
type App struct {
	Family Family
	// Name uniquely identifies this printer within its family.
	Name string
	// DevicePath optionally points to a passthrough USB printer device
	// node (e.g. "/dev/bus/usb/001/008").
	DevicePath string
}

// UnitName is the quadlet file ChairLift writes. It is namespaced with both the
// family and the app so two printers on the same family never collide, and it
// carries the `chairlift-` prefix so it never overwrites a unit from another
// tool.
func (a App) UnitName() string {
	if a.Name == a.Family.ID {
		return unitPrefix + sanitize(a.Family.ID) + ".container"
	}
	return unitPrefix + sanitize(a.Family.ID) + "-" + sanitize(a.Name) + ".container"
}

// ServiceName is the systemd unit quadlet generates from UnitName.
func (a App) ServiceName() string {
	return strings.TrimSuffix(a.UnitName(), ".container") + ".service"
}

// ContainerName is the running container's name, matched to the unit so
// `podman ps` output is recognizable.
func (a App) ContainerName() string {
	if a.Name == a.Family.ID {
		return unitPrefix + sanitize(a.Family.ID)
	}
	return unitPrefix + sanitize(a.Family.ID) + "-" + sanitize(a.Name)
}

// Port is the host port the printer's IPP service is published on. It is
// derived deterministically from the family and app name, so the same printer
// always publishes the same port across restarts — one owner, one address —
// while distinct printers get distinct ports.
//
// ponytail: the port is a hash of the identity, not a registry, so a very
// large number of printers could in principle collide. A host runs a handful
// of printers at most; if that ever changes, replace the hash with a persistent
// port allocation keyed by unit name.
func (a App) Port() int {
	if a.Name == a.Family.ID && a.Family.DefaultPort > 0 {
		return a.Family.DefaultPort
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(a.Family.ID + "\x00" + a.Name))
	return portBase + int(h.Sum32()%portRange)
}

// WebAdminURL is where the running application's own web page answers: the
// page a person adds printers on and manages them from. It is the app's port
// on localhost, so it exists on this computer only — the application runs on
// host networking with PAPPL bound to loopback (ADR-0026), and PAPPL's web
// administration is unauthenticated, so there is deliberately no other
// address for it. It is the one owner of this address: the row's subtitle
// names the same page (pageview.PrinterAppSubtitle) and a gate holds the two
// together.
func (a App) WebAdminURL() string {
	return fmt.Sprintf("http://localhost:%d/", a.Port())
}

// Volume is the per-app XDG data volume mounted at /var/lib/<family>-printer-app.
func (a App) Volume() string {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if filepath.IsAbs(dataHome) {
		// Literal percent signs must not become systemd specifiers.
		dataHome = strings.ReplaceAll(dataHome, "%", "%%")
	} else {
		dataHome = "%h/.local/share"
	}
	return fmt.Sprintf("%s:/var/lib/%s-printer-app:z", filepath.Join(dataHome, "chairlift", "printers", a.Family.ID, a.Name), a.Family.ID)
}

// HostVolumeDir returns the absolute host path for the app's state volume.
func (a App) HostVolumeDir() (string, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		home, err := userHomeDir()
		if err != nil {
			return "", err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "chairlift", "printers", a.Family.ID, a.Name), nil
}

// families is the set of Printer Application families ChairLift can drive.
var families = []Family{
	{
		ID:          "ghostscript",
		DisplayName: "Ghostscript",
		Image:       "ghcr.io/projectbluefin/ghostscript-printer-app:stable",
		DefaultPort: 18010,
	},
	{
		ID:          "ps",
		DisplayName: "PostScript",
		Image:       "ghcr.io/projectbluefin/ps-printer-app:stable",
		DefaultPort: 18020,
	},
	{
		ID:          "hplip",
		DisplayName: "HPLIP",
		Image:       "ghcr.io/projectbluefin/hplip-printer-app:stable",
		DefaultPort: 18030,
	},
	{
		ID:          "gutenprint",
		DisplayName: "Gutenprint",
		Image:       "ghcr.io/projectbluefin/gutenprint-printer-app:stable",
		DefaultPort: 18050,
	},
}

// Families returns the known Printer Application families, in display order.
func Families() []Family {
	out := make([]Family, len(families))
	copy(out, families)
	return out
}

// Select returns the default app for a family, named after the family. Callers
// that manage a specific physical printer pass their own app name.
func Select(f Family) App {
	return App{Family: f, Name: f.ID}
}

// sanitize collapses a name into the safe character set a quadlet unit name and
// volume path can carry, so an app named with arbitrary user text still yields
// a stable, collision-free unit name without reaching into the host.
func sanitize(name string) string {
	var b strings.Builder
	previousSep := true // so a leading separator is never emitted
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			previousSep = false
		} else if !previousSep {
			// Collapse runs of separators to one so "Office  Printer" and
			// "office-printer" land on the same name rather than two units.
			b.WriteRune('-')
			previousSep = true
		}
	}
	return b.String()
}

// ApplyOverrides replaces a family's image from configuration. A site that
// mirrors the images points its families at the mirror, by tag or pinned by
// digest (`repo@sha256:…`). This lives in the ordinary config file rather
// than the root-only channels.yml because the container runs rootless in the
// invoking account, so pointing it at another image grants nothing a user
// could not get by running podman themselves.
// An unknown family ID is an error rather than a silent no-op, since a typo'd
// key would otherwise leave the site believing its mirror was in use.
func ApplyOverrides(images map[string]string) error {
	for id, image := range images {
		if image == "" {
			return fmt.Errorf("printerapp: family %q has an empty image", id)
		}
		found := false
		for i := range families {
			if families[i].ID == id {
				families[i].Image = image
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("printerapp: unknown family %q", id)
		}
	}
	return nil
}

// RenderUnit returns the quadlet .container file for one printer application.
//
// The application runs on host networking with PAPPL itself bound to localhost
// (ADR-0026, amending ADR-0020): IPP and the web administration are reachable
// only from this computer, and nothing listens on the LAN. PAPPL's listen
// address enforces that boundary, not a published port — PAPPL 1.4.13 rejects
// a request whose peer is not loopback whatever address the port was published
// on, so a rootless PublishPort= unit answered setup with 400 and admin with
// 403 (issue #965). The unit itself checks the host's listeners for this
// port after every start (loopbackCheckLine), whoever started it — Enable,
// Refresh, the login pass or the boot — and fails the start of an image that
// ignored the variable; the start limit then leaves it failed instead of
// restarting it forever.
//
// The caller supplies a signature-verified digest. No registry auto-update
// label is emitted. The state volume is bind-mounted read-write so the
// printer's cached driver state persists across enable/disable.
func RenderUnit(app App) string {
	var b strings.Builder

	fmt.Fprintf(&b, "[Unit]\nDescription=Printer Application (%s — %s)\nAfter=network-online.target\n%s\n",
		app.Family.DisplayName, app.Name, startLimitLines)

	b.WriteString("[Container]\n")
	fmt.Fprintf(&b, "ContainerName=%s\n", app.ContainerName())
	fmt.Fprintf(&b, "Image=%s\n", app.Family.Image)
	fmt.Fprintf(&b, "Environment=PORT=%d\n", app.Port())
	b.WriteString("UserNS=keep-id:uid=65532,gid=65532\n")
	b.WriteString(deviceLine(app.DevicePath))
	// Host networking for the host's IPP/DNS-SD stack, with the application's
	// own listener restricted to loopback: the pair is the boundary, so never
	// emit one without the other.
	b.WriteString("Network=host\n")
	b.WriteString("Environment=PRINTER_APP_LISTEN_HOSTNAME=localhost\n")
	// Quadlet's Volume= key passes its value through verbatim; podman 6 does
	// not unwrap the quotes a %q directive would add, so the mount options end
	// up as `z"` and podman rejects them (issue #814). Write it unquoted —
	// quadlet escapes a literal space in the host path itself.
	fmt.Fprintf(&b, "Volume=%s\n\n", app.Volume())

	// Quadlet pulls a missing image inside the unit's start job, and
	// systemd's default start limit (90 seconds upstream, 45 on Fedora) is
	// shorter than a first pull on an ordinary connection. Allow as long as
	// ChairLift itself waits for `systemctl start` (commandTimeout).
	fmt.Fprintf(&b, "[Service]\nRestart=on-failure\nRestartSec=10\nTimeoutStartSec=%d\n%s\n",
		int(commandTimeout/time.Second), loopbackCheckLine(app.Port()))
	b.WriteString("[Install]\nWantedBy=default.target\n")

	return b.String()
}

// startLimitLines bound Restart=on-failure (ADR-0026): a unit whose start
// keeps failing its loopback check is left failed after three attempts in ten
// minutes, instead of rebinding a LAN listener every RestartSec forever. Both
// RenderUnit and the login pass (migrateHostNetwork) write them.
const startLimitLines = "StartLimitIntervalSec=600\nStartLimitBurst=3\n"

// loopbackGraceTicks is how many half-second polls the unit's own listener
// check waits for the application to bind its port: thirty seconds.
const loopbackGraceTicks = 60

// loopbackCheckLine is the ExecStartPost= line that makes every start of the
// unit prove its network boundary (ADR-0026). On host networking an image
// that ignores PRINTER_APP_LISTEN_HOSTNAME binds 0.0.0.0 and serves
// unauthenticated IPP and web administration to the LAN, so the check must
// run whoever starts the unit — Enable, Refresh, the login pass, the boot —
// not only when the printers page probes it. Systemd runs it after the
// container starts; a non-zero exit fails the start and stops the container.
//
// It waits up to loopbackGraceTicks half-seconds for a listener on the port,
// then requires every listener to be 127.0.0.1 or [::1]. A listener anywhere
// else, nothing listening, or ss failing all exit 1: the check fails closed.
// The local address is the first field ending in ":<port>", as in
// listenerHostsFromSS. "$$" is systemd's escape for a literal "$"; the script
// contains no "%" specifier and no backslash. Both RenderUnit and the login
// pass write it.
func loopbackCheckLine(port int) string {
	p := strconv.Itoa(port)
	script := "set -f; i=0; " +
		"while [ $$i -lt " + strconv.Itoa(loopbackGraceTicks) + " ]; do " +
		"out=$$(ss -Hltn \"sport = :" + p + "\") || exit 1; " +
		"if [ -n \"$$out\" ]; then " +
		"echo \"$$out\" | while read -r line; do " +
		"addr=; for f in $$line; do case \"$$f\" in *:" + p + ") addr=$$f; break;; esac; done; " +
		"case \"$$addr\" in \"127.0.0.1:" + p + "\"|\"[::1]:" + p + "\") ;; " +
		"*) echo \"printer application port " + p + " listens on $$addr, not loopback only\" >&2; exit 1;; esac; " +
		"done || exit 1; exit 0; fi; " +
		"sleep 0.5; i=$$((i+1)); done; " +
		"echo \"nothing listens on printer application port " + p + "\" >&2; exit 1"
	return "ExecStartPost=/bin/sh -c '" + script + "'\n"
}

// deviceLine is the AddDevice= line for a passthrough device path, or "" for
// none or a path that is not a device node. RenderUnit and the login pass
// (withDeviceLine) both write it, so the two never disagree.
//
// The unit starts at every login with the path written here, and a USB path
// changes on replug or reboot; the login pass (ResolveUSBPrintersAtLogin)
// rewrites it first. The "-" prefix tells Quadlet to add the device only if
// it exists (podman-systemd.unit(5)), so a printer unplugged since the unit
// was written cannot stop the family from starting.
func deviceLine(path string) string {
	if path == "" || !statDeviceNode(path) {
		return ""
	}
	return "AddDevice=-" + path + "\n"
}

// RenderUnits renders a set of printer applications. The units are sorted by
// name so the output is stable regardless of the order the caller passes them
// in, which keeps diffs and dry-run logs deterministic.
func RenderUnits(apps []App) string {
	sorted := make([]App, len(apps))
	copy(sorted, apps)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].UnitName() < sorted[j].UnitName()
	})

	var b strings.Builder
	for _, app := range sorted {
		b.WriteString(RenderUnit(app))
	}
	return b.String()
}

// USBDevice describes a detected host USB device.
type USBDevice struct {
	BusNum       int
	DevNum       int
	DevicePath   string
	Manufacturer string
	Product      string
	// VendorID and ProductID are the device's four-digit hexadecimal USB
	// IDs, lowercase. Serial is its serial number, empty for a device that
	// reports none. Unlike BusNum and DevNum, these survive a replug.
	VendorID  string
	ProductID string
	Serial    string
	IsPrinter bool
}

// defaultUSBSysfsRoot is the sysfs root for USB devices.
const defaultUSBSysfsRoot = "/sys/bus/usb/devices"

var usbSysfsRoot = defaultUSBSysfsRoot

// ScanUSBDevices scans the system for connected USB devices and identifies
// which ones are printers based on device/interface classes (class 7 = Printer).
func ScanUSBDevices() ([]USBDevice, error) {
	return scanUSBDevicesFrom(usbSysfsRoot)
}

func scanUSBDevicesFrom(sysfsRoot string) ([]USBDevice, error) {
	entries, err := os.ReadDir(sysfsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var devices []USBDevice
	for _, entry := range entries {
		// Skip interfaces (e.g. "1-1:1.0")
		if strings.Contains(entry.Name(), ":") {
			continue
		}
		devDir := filepath.Join(sysfsRoot, entry.Name())
		busBytes, err := os.ReadFile(filepath.Join(devDir, "busnum"))
		if err != nil {
			continue
		}
		devBytes, err := os.ReadFile(filepath.Join(devDir, "devnum"))
		if err != nil {
			continue
		}
		busNum, err := strconv.Atoi(strings.TrimSpace(string(busBytes)))
		if err != nil {
			continue
		}
		devNum, err := strconv.Atoi(strings.TrimSpace(string(devBytes)))
		if err != nil {
			continue
		}

		mfgBytes, _ := os.ReadFile(filepath.Join(devDir, "manufacturer"))
		prodBytes, _ := os.ReadFile(filepath.Join(devDir, "product"))

		manufacturer := strings.TrimSpace(string(mfgBytes))
		product := strings.TrimSpace(string(prodBytes))
		// A printer without a serial number has no serial file; that is
		// normal, and its identity then rests on vendor and product alone.
		vendorBytes, _ := os.ReadFile(filepath.Join(devDir, "idVendor"))
		productIDBytes, _ := os.ReadFile(filepath.Join(devDir, "idProduct"))
		serialBytes, _ := os.ReadFile(filepath.Join(devDir, "serial"))
		devPath := fmt.Sprintf("/dev/bus/usb/%03d/%03d", busNum, devNum)

		isPrinter := false
		if clsBytes, err := os.ReadFile(filepath.Join(devDir, "bDeviceClass")); err == nil {
			if strings.TrimSpace(string(clsBytes)) == "07" {
				isPrinter = true
			}
		}

		if !isPrinter {
			subEntries, _ := os.ReadDir(devDir)
			for _, sub := range subEntries {
				if strings.Contains(sub.Name(), ":") {
					if ifClsBytes, err := os.ReadFile(filepath.Join(devDir, sub.Name(), "bInterfaceClass")); err == nil {
						if strings.TrimSpace(string(ifClsBytes)) == "07" {
							isPrinter = true
							break
						}
					}
				}
			}
		}

		devices = append(devices, USBDevice{
			BusNum:       busNum,
			DevNum:       devNum,
			DevicePath:   devPath,
			Manufacturer: manufacturer,
			Product:      product,
			VendorID:     strings.ToLower(strings.TrimSpace(string(vendorBytes))),
			ProductID:    strings.ToLower(strings.TrimSpace(string(productIDBytes))),
			Serial:       strings.TrimSpace(string(serialBytes)),
			IsPrinter:    isPrinter,
		})
	}

	sort.Slice(devices, func(i, j int) bool {
		if devices[i].BusNum != devices[j].BusNum {
			return devices[i].BusNum < devices[j].BusNum
		}
		return devices[i].DevNum < devices[j].DevNum
	})

	return devices, nil
}

// ValidateDeviceConflicts ensures that no two printer applications share the same
// passthrough DevicePath, enforcing the single-owner-per-device invariant.
func ValidateDeviceConflicts(apps []App) error {
	claimed := make(map[string]string)
	for _, app := range apps {
		if app.DevicePath == "" {
			continue
		}
		cleanPath := filepath.Clean(app.DevicePath)
		if owner, exists := claimed[cleanPath]; exists {
			return fmt.Errorf("printerapp: device %s is already assigned to %s (conflict with %s)", cleanPath, owner, app.UnitName())
		}
		claimed[cleanPath] = app.UnitName()
	}
	return nil
}

// statDeviceNode checks whether a device node path exists and is a device.
// It is an injection seam so RenderUnit is testable without physical USB devices.
var statDeviceNode = defaultStatDeviceNode

func defaultStatDeviceNode(path string) bool {
	info, err := os.Stat(path)
	return err == nil && (info.Mode()&os.ModeDevice != 0)
}

// unitDir is an injection seam for the quadlet directory, so the install and
var unitDir = defaultUnitDir
var userHomeDir = os.UserHomeDir

func defaultUnitDir() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "containers", "systemd"), nil
}

var runSystemctl = execSystemctl
var runSystemctlOutput = execSystemctlOutput

func execSystemctl(ctx context.Context, args ...string) error {
	_, err := execSystemctlOutput(ctx, args...)
	return err
}

func execSystemctlOutput(ctx context.Context, args ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	full := append([]string{"--user"}, args...)
	cmd := exec.CommandContext(runCtx, "systemctl", full...)
	output, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(output))
	if err != nil {
		return trimmed, fmt.Errorf("systemctl %s: %s", strings.Join(full, " "), trimmed)
	}
	return trimmed, nil
}

func writeAtomic(dest string, content []byte) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(dest)+".tmp.*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

// IsAvailable reports whether this host can run the applications at all.
// Quadlet is a Podman feature, so without Podman there is nothing to install
// into.
func IsAvailable() bool {
	_, err := exec.LookPath("podman")
	return err == nil
}

// UnitPath returns the absolute path of one printer application's quadlet file.
func UnitPath(app App) (string, error) {
	dir, err := unitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, app.UnitName()), nil
}

// IsEnabled reports whether ChairLift's quadlet is installed. The unit file's
// presence is the state, not the container's running status: a printer whose
// container is restarting is enabled, and reading it any other way would make
// the switch flicker during a first start.
func IsEnabled(app App) bool {
	path, err := UnitPath(app)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// appLocks serialises Enable, Refresh and Disable per app, keyed by unit
// name, so a Disable during Refresh's signature check cannot be undone by
// Refresh then writing and restarting the unit.
var appLocks sync.Map

// lockWaitHook, when set by a test, runs just before an operation waits for
// its app's lock.
var lockWaitHook func(App)

func lockApp(app App) func() {
	if lockWaitHook != nil {
		lockWaitHook(app)
	}
	value, _ := appLocks.LoadOrStore(app.UnitName(), &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Enable verifies the image signature before writing or starting a unit.
// The runtime pulls only the verified digest, even if the tag moves afterwards.
func Enable(ctx context.Context, app App) error {
	defer lockApp(app)()
	return installVerified(ctx, app, "start")
}

// Refresh verifies the current family reference and restarts an installed app
// with that digest. A failed verification leaves its unit and service untouched.
// It is serialised with Enable and Disable of the same app.
func Refresh(ctx context.Context, app App) error {
	defer lockApp(app)()
	if !IsEnabled(app) {
		return fmt.Errorf("printerapp: %s is not enabled", app.UnitName())
	}
	return installVerified(ctx, app, "restart")
}

func installVerified(ctx context.Context, app App, action string) error {
	path, err := UnitPath(app)
	if err != nil {
		return err
	}

	if dryrun.Enabled() {
		log.Printf("[DRY-RUN] would verify %s, write its digest to %s, and %s %s", app.Family.Image, path, action, app.ServiceName())
		return nil
	}

	image, err := verifiedImage(ctx, app.Family)
	if err != nil {
		return err
	}
	app.Family.Image = image
	app = withSavedUSBPrinter(ctx, app)

	volDir, err := app.HostVolumeDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(volDir, 0o700); err != nil {
		return err
	}

	_, statErr := os.Stat(path)
	existed := statErr == nil
	// rollback undoes a fresh install. The stop matters once start has
	// succeeded: without it a removed unit would leave its container running.
	rollback := func() error {
		if existed {
			return nil
		}
		// A cancelled start may still have queued a systemd job. Give cleanup
		// its own bounded lifetime and retain the unit until stopping is proven.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandTimeout)
		defer cancel()
		if err := runSystemctl(rollbackCtx, "stop", app.ServiceName()); err != nil {
			if verifyErr := verifyStopped(rollbackCtx, app.ServiceName(), err); verifyErr != nil {
				return fmt.Errorf("printerapp: rollback: %w", verifyErr)
			}
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("printerapp: rollback: remove unit: %w", err)
		}
		return runSystemctl(rollbackCtx, "daemon-reload")
	}

	if err := writeAtomic(path, []byte(RenderUnit(app))); err != nil {
		return err
	}

	if err := runSystemctl(ctx, "daemon-reload"); err != nil {
		return errors.Join(err, rollback())
	}
	if err := runSystemctl(ctx, action, app.ServiceName()); err != nil {
		return errors.Join(err, rollback())
	}
	// The family already runs; a login unit that could not be written
	// costs only the lookup at the next login, so it is logged rather than
	// undoing a working start.
	if err := syncLoginUnit(ctx); err != nil {
		log.Printf("printerapp: installing %s: %v", LoginUnitName, err)
	}
	return nil
}

// Disable stops the printer application and removes its quadlet. The pulled
// image and the per-app XDG data are left alone: they
// are large, they are expensive to re-fetch or reconfigure, and removing them
// is a disk-space decision the user did not make by turning a switch off.
func Disable(ctx context.Context, app App) error {
	defer lockApp(app)()
	path, err := UnitPath(app)
	if err != nil {
		return err
	}

	if dryrun.Enabled() {
		log.Printf("[DRY-RUN] would stop %s and remove %s", app.ServiceName(), path)
		return nil
	}

	if err := runSystemctl(ctx, "stop", app.ServiceName()); err != nil {
		if verifyErr := verifyStopped(ctx, app.ServiceName(), err); verifyErr != nil {
			return verifyErr
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := runSystemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := syncLoginUnit(ctx); err != nil {
		log.Printf("printerapp: removing %s: %v", LoginUnitName, err)
	}
	return nil
}

func verifyStopped(ctx context.Context, service string, stopErr error) error {
	state, err := runSystemctlOutput(ctx, "is-active", service)
	switch state = strings.TrimSpace(state); state {
	case "inactive", "failed", "unknown":
		return nil
	case "":
		return fmt.Errorf("%w; could not verify %s stopped: %v", stopErr, service, err)
	default:
		return fmt.Errorf("%w; %s is %s", stopErr, service, state)
	}
}
