package hardware

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectFramework(t *testing.T) {
	sysfs := t.TempDir()
	dmiDir := filepath.Join(sysfs, "sys", "class", "dmi", "id")
	if err := os.MkdirAll(dmiDir, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dmiDir, "chassis_vendor"), []byte("Framework\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dmiDir, "sys_vendor"), []byte("Framework\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dmiDir, "chassis_type"), []byte("10\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dmiDir, "product_name"), []byte("Laptop 13 (AMD Ryzen 7040Series)\n"), 0644); err != nil {
		t.Fatal(err)
	}

	vendor := Detect(sysfs)
	if vendor != VendorFramework {
		t.Errorf("expected %q, got %q", VendorFramework, vendor)
	}
}

func TestDetectASUS(t *testing.T) {
	tests := []struct {
		name          string
		sysVendor     string
		chassisVendor string
		chassisType   string
		wantVendor    Vendor
	}{
		{
			name:          "ASUSTeK COMPUTER INC.",
			sysVendor:     "ASUSTeK COMPUTER INC.",
			chassisVendor: "ASUSTeK COMPUTER INC.",
			chassisType:   "10",
			wantVendor:    VendorASUS,
		},
		{
			name:          "ASUS",
			sysVendor:     "ASUS",
			chassisVendor: "ASUS",
			chassisType:   "9",
			wantVendor:    VendorASUS,
		},
		{
			name:          "ASUSTeK in sys_vendor with other chassis",
			sysVendor:     "ASUSTeK COMPUTER INC.",
			chassisVendor: "Default string",
			chassisType:   "8",
			wantVendor:    VendorASUS,
		},
		{
			name:          "ASUS desktop motherboard excluded",
			sysVendor:     "ASUS",
			chassisVendor: "Default string",
			chassisType:   "3",
			wantVendor:    VendorNone,
		},
		{
			name:          "ASUS missing chassis_type excluded",
			sysVendor:     "ASUSTeK COMPUTER INC.",
			chassisVendor: "Default string",
			chassisType:   "",
			wantVendor:    VendorNone,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sysfs := t.TempDir()
			dmiDir := filepath.Join(sysfs, "sys", "class", "dmi", "id")
			if err := os.MkdirAll(dmiDir, 0755); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(dmiDir, "sys_vendor"), []byte(tc.sysVendor+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dmiDir, "chassis_vendor"), []byte(tc.chassisVendor+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.chassisType != "" {
				if err := os.WriteFile(filepath.Join(dmiDir, "chassis_type"), []byte(tc.chassisType+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dmiDir, "product_name"), []byte("ROG Zephyrus G14\n"), 0644); err != nil {
				t.Fatal(err)
			}

			vendor := Detect(sysfs)
			if vendor != tc.wantVendor {
				t.Errorf("expected %q, got %q", tc.wantVendor, vendor)
			}
		})
	}
}

func TestDetectGeneric(t *testing.T) {
	vendors := []struct {
		sysVendor     string
		chassisVendor string
	}{
		{sysVendor: "Lenovo", chassisVendor: "Lenovo"},
		{sysVendor: "Dell Inc.", chassisVendor: "Dell Inc."},
		{sysVendor: "HP", chassisVendor: "HP"},
		{sysVendor: "", chassisVendor: ""},
	}

	for _, v := range vendors {
		t.Run(v.sysVendor, func(t *testing.T) {
			sysfs := t.TempDir()
			dmiDir := filepath.Join(sysfs, "sys", "class", "dmi", "id")
			if err := os.MkdirAll(dmiDir, 0755); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(dmiDir, "sys_vendor"), []byte(v.sysVendor+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dmiDir, "chassis_vendor"), []byte(v.chassisVendor+"\n"), 0644); err != nil {
				t.Fatal(err)
			}

			vendor := Detect(sysfs)
			if vendor != VendorNone {
				t.Errorf("expected %q, got %q", VendorNone, vendor)
			}
		})
	}
}

func TestDetectFallbackVirtualDMI(t *testing.T) {
	sysfs := t.TempDir()
	dmiDir := filepath.Join(sysfs, "sys", "devices", "virtual", "dmi", "id")
	if err := os.MkdirAll(dmiDir, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dmiDir, "chassis_vendor"), []byte("Framework\n"), 0644); err != nil {
		t.Fatal(err)
	}

	vendor := Detect(sysfs)
	if vendor != VendorFramework {
		t.Errorf("expected %q, got %q", VendorFramework, vendor)
	}
}

func TestClassifyVendorsAndChassisRules(t *testing.T) {
	tests := []struct {
		name          string
		chassisVendor string
		sysVendor     string
		chassisType   string
		productName   string
		wantVendor    Vendor
		wantSupported bool
	}{
		{
			name:          "ASUS notebook",
			sysVendor:     "ASUSTeK COMPUTER INC.",
			chassisType:   "10",
			productName:   "ROG Zephyrus G14",
			wantVendor:    VendorASUS,
			wantSupported: true,
		},
		{
			name:          "ASUS handheld (Ally)",
			sysVendor:     "ASUSTeK COMPUTER INC.",
			chassisType:   "11",
			productName:   "ROG Ally RC71L",
			wantVendor:    VendorASUS,
			wantSupported: true,
		},
		{
			name:          "ASUS convertible",
			sysVendor:     "ASUSTeK COMPUTER INC.",
			chassisType:   "31",
			wantVendor:    VendorASUS,
			wantSupported: true,
		},
		{
			name:          "chassis_vendor ASUS alone does not match",
			chassisVendor: "ASUSTeK COMPUTER INC.",
			sysVendor:     "Generic",
			chassisType:   "10",
			wantVendor:    VendorNone,
			wantSupported: false,
		},
		{
			name:          "Framework desktop",
			chassisVendor: "Framework",
			sysVendor:     "Framework",
			chassisType:   "3",
			productName:   "Framework Desktop",
			wantVendor:    VendorFramework,
			wantSupported: true,
		},
		{
			name:          "sys_vendor Framework alone does not spoof Framework",
			chassisVendor: "Generic",
			sysVendor:     "Framework",
			chassisType:   "10",
			wantVendor:    VendorNone,
			wantSupported: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.chassisVendor, tc.sysVendor, tc.chassisType, tc.productName, "")
			if got.Vendor != tc.wantVendor || got.Supported() != tc.wantSupported {
				t.Fatalf("Classify = (%q, supported=%v), want (%q, supported=%v)",
					got.Vendor, got.Supported(), tc.wantVendor, tc.wantSupported)
			}
		})
	}
}

func TestOverrideAndPresets(t *testing.T) {
	t.Cleanup(ResetOverride)

	info, ok := PresetInfo("asus-desktop")
	if !ok || info.Supported() {
		t.Fatalf("asus-desktop preset should be known and unsupported: %+v, ok=%v", info, ok)
	}
	info, ok = PresetInfo("asus-laptop")
	if !ok || !info.IsASUS() || info.LogoIconName() != "asus-rog-symbolic" {
		t.Fatalf("asus-laptop preset = %+v, ok=%v", info, ok)
	}
	fwInfo, ok := PresetInfo("framework-laptop")
	if !ok || !fwInfo.IsFramework() || !fwInfo.IsFramework13LegacyScaling() || fwInfo.LogoIconName() != "framework-logo-symbolic" {
		t.Fatalf("framework-laptop preset = %+v, ok=%v", fwInfo, ok)
	}

	SetOverride(&info)
	if got := DetectInfo(""); !got.IsASUS() {
		t.Fatalf("DetectInfo() with override = %+v", got)
	}
	ResetOverride()
}
