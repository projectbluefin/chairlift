// Package hardware detects supported OEM hardware (ASUS laptops and Framework
// computers) and exposes read-only probes and setup actions for them.
package hardware

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Vendor represents a detected hardware manufacturer.
type Vendor string

const (
	VendorNone      Vendor = "none"
	VendorASUS      Vendor = "asus"
	VendorFramework Vendor = "framework"
)

// Title returns the formatted manufacturer name for user-facing labels.
func (v Vendor) Title() string {
	switch v {
	case VendorASUS:
		return "ASUS"
	case VendorFramework:
		return "Framework"
	default:
		return ""
	}
}

// VendorTitle returns the formatted manufacturer name for UI copy.
func (i Info) VendorTitle() string {
	return i.Vendor.Title()
}

const oemDir = "/usr/share/ublue-os/oem"

var validLogoName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// asusPortableChassis lists SMBIOS chassis_type values representing portable,
// laptop, convertible, or handheld ASUS devices. Desktop motherboards (e.g. 3)
// are explicitly excluded per projectbluefin/common#1775 and dakota#1958.
var asusPortableChassis = map[string]bool{
	"8":  true, // Portable
	"9":  true, // Laptop
	"10": true, // Notebook
	"11": true, // Hand Held
	"14": true, // Sub Notebook
	"30": true, // Tablet
	"31": true, // Convertible
	"32": true, // Detachable
}

// Info describes the detected OEM hardware.
type Info struct {
	Vendor        Vendor
	ProductName   string
	ChassisVendor string
	SysVendor     string
	ChassisType   string
	BIOSVersion   string
}

var (
	overrideMu sync.RWMutex
	override   *Info
)

// SetOverride replaces DetectInfo's hardware classification for --dry-run E2E
// testing and screenshots. Callers must only invoke it in dry-run mode.
func SetOverride(info *Info) {
	overrideMu.Lock()
	defer overrideMu.Unlock()
	if info == nil {
		override = nil
		return
	}
	copyInfo := *info
	override = &copyInfo
}

// ResetOverride clears any active hardware override.
func ResetOverride() {
	SetOverride(nil)
}

// SysfsPath returns the path to a DMI sysfs file, checking /sys/class/dmi/id
// and falling back to /sys/devices/virtual/dmi/id.
func SysfsPath(sysfsRoot, file string) string {
	if sysfsRoot == "" {
		sysfsRoot = "/"
	}
	candidates := []string{
		filepath.Join(sysfsRoot, "sys", "class", "dmi", "id", file),
		filepath.Join(sysfsRoot, "sys", "devices", "virtual", "dmi", "id", file),
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}

	// Default to primary location if neither exists
	return candidates[0]
}

func readDMI(sysfsRoot, file string) string {
	path := SysfsPath(sysfsRoot, file)
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// Detect inspects DMI sysfs attributes to identify supported OEM hardware.
// An empty sysfsRoot evaluates against the host root ("/"), honoring an active
// dry-run override when set.
func Detect(sysfsRoot string) Vendor {
	return DetectInfo(sysfsRoot).Vendor
}

// DetectInfo inspects DMI sysfs attributes and returns full OEM classification
// details. An empty sysfsRoot evaluates against the host root ("/"), honoring
// an active dry-run override when set.
func DetectInfo(sysfsRoot string) Info {
	if sysfsRoot == "" {
		overrideMu.RLock()
		if override != nil {
			info := *override
			overrideMu.RUnlock()
			return info
		}
		overrideMu.RUnlock()
	}

	chassisVendor := readDMI(sysfsRoot, "chassis_vendor")
	sysVendor := readDMI(sysfsRoot, "sys_vendor")
	chassisType := readDMI(sysfsRoot, "chassis_type")
	productName := readDMI(sysfsRoot, "product_name")
	biosVersion := readDMI(sysfsRoot, "bios_version")

	return Classify(chassisVendor, sysVendor, chassisType, productName, biosVersion)
}

// Classify derives OEM vendor support strictly from DMI fields, matching
// projectbluefin/common's 20-oem-brew.sh and #1775 chassis checks.
func Classify(chassisVendor, sysVendor, chassisType, productName, biosVersion string) Info {
	cv := strings.TrimSpace(chassisVendor)
	sv := strings.TrimSpace(sysVendor)
	ct := strings.TrimSpace(chassisType)
	pn := strings.TrimSpace(productName)
	bv := strings.TrimSpace(biosVersion)

	vendor := VendorNone
	switch {
	case cv == "Framework":
		vendor = VendorFramework
	case (strings.Contains(sv, "ASUSTeK") || strings.Contains(sv, "ASUS")) && asusPortableChassis[ct]:
		vendor = VendorASUS
	}

	return Info{
		Vendor:        vendor,
		ProductName:   pn,
		ChassisVendor: cv,
		SysVendor:     sv,
		ChassisType:   ct,
		BIOSVersion:   bv,
	}
}

// Supported reports whether this host is a supported ASUS laptop or Framework machine.
func (i Info) Supported() bool {
	return i.Vendor == VendorASUS || i.Vendor == VendorFramework
}

// IsASUS reports whether this host is a supported ASUS laptop/portable/handheld.
func (i Info) IsASUS() bool {
	return i.Vendor == VendorASUS
}

// IsFramework reports whether this host is a supported Framework system.
func (i Info) IsFramework() bool {
	return i.Vendor == VendorFramework
}

// IsFrameworkDesktop reports whether this host is a Framework Desktop.
func (i Info) IsFrameworkDesktop() bool {
	return i.IsFramework() && strings.TrimSpace(i.ProductName) == "Framework Desktop"
}

// IsFrameworkLaptop13 reports whether this host is a Framework Laptop 13.
func (i Info) IsFrameworkLaptop13() bool {
	if !i.IsFramework() {
		return false
	}
	return strings.HasPrefix(i.ProductName, "Laptop (") || strings.HasPrefix(i.ProductName, "Laptop 13 (")
}

// IsFramework13LegacyScaling reports whether this Framework Laptop matches
// common's 10-theming.sh `Laptop (*` 1.25x text-scaling rule.
func (i Info) IsFramework13LegacyScaling() bool {
	return i.IsFramework() && strings.HasPrefix(i.ProductName, "Laptop (")
}

// DisplayName returns a clean human-readable device name for the UI.
func (i Info) DisplayName() string {
	pn := strings.TrimSpace(i.ProductName)
	switch pn {
	case "", "System Product Name", "To Be Filled By O.E.M.", "Default string", "Not Specified":
		pn = ""
	}
	switch i.Vendor {
	case VendorASUS:
		if pn != "" {
			return "ASUS " + strings.TrimPrefix(pn, "ASUS ")
		}
		return "ASUS Laptop"
	case VendorFramework:
		if pn != "" {
			if strings.HasPrefix(pn, "Framework") {
				return pn
			}
			return "Framework " + pn
		}
		return "Framework Laptop"
	default:
		return pn
	}
}

// LogoIconName returns the symbolic icon name for this OEM vendor.
func (i Info) LogoIconName() string {
	if !i.Supported() {
		return ""
	}
	dirName := "Framework"
	if i.IsASUS() {
		dirName = "ASUS"
	}
	for _, sub := range []string{dirName, string(i.Vendor)} {
		if data, err := os.ReadFile(filepath.Join(oemDir, sub, "logo")); err == nil {
			candidate := strings.TrimSpace(string(data))
			if validLogoName.MatchString(candidate) {
				return candidate
			}
		}
	}
	if i.IsASUS() {
		return "asus-rog-symbolic"
	}
	return "framework-logo-symbolic"
}

// PresetInfo maps a named E2E hardware preset to an Info value.
func PresetInfo(name string) (Info, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "asus-laptop", "asus":
		return Classify("ASUSTeK COMPUTER INC.", "ASUSTeK COMPUTER INC.", "10", "ROG Zephyrus G14", "318"), true
	case "asus-desktop":
		return Classify("Default string", "ASUS", "3", "System Product Name", "4602"), true
	case "framework-laptop", "framework":
		return Classify("Framework", "Framework", "10", "Laptop (13th Gen Intel Core)", "03.05"), true
	case "framework-desktop":
		return Classify("Framework", "Framework", "3", "Framework Desktop", "03.01"), true
	case "none", "generic":
		return Classify("LENOVO", "LENOVO", "10", "ThinkPad", "1.0"), true
	default:
		return Info{}, false
	}
}
