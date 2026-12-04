package ubluehelper

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeASUSFileInfo struct {
	mode fs.FileMode
	uid  uint32
}

func (f fakeASUSFileInfo) Name() string       { return "fake" }
func (f fakeASUSFileInfo) Size() int64        { return 0 }
func (f fakeASUSFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeASUSFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeASUSFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeASUSFileInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func validASUSLstat(target string) func(string) (fs.FileInfo, error) {
	return func(path string) (fs.FileInfo, error) {
		if path == target {
			return fakeASUSFileInfo{mode: 0o755, uid: 0}, nil
		}
		return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
	}
}

func TestValidateASUSService(t *testing.T) {
	t.Run("accepts direct /opt path", func(t *testing.T) {
		err := ValidateASUSService(
			"{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }",
			"asusd",
			func(p string) (string, error) { return p, nil },
			validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
		)
		if err != nil {
			t.Fatalf("ValidateASUSService error = %v", err)
		}
	})

	t.Run("accepts ostree /opt -> /var/opt symlink", func(t *testing.T) {
		err := ValidateASUSService(
			"{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }",
			"asusd",
			func(string) (string, error) { return "/var/opt/ublue-asusctl/bin/asusd", nil },
			validASUSLstat("/var/opt/ublue-asusctl/bin/asusd"),
		)
		if err != nil {
			t.Fatalf("ValidateASUSService ostree error = %v", err)
		}
	})

	t.Run("rejects homebrew or arbitrary redirect", func(t *testing.T) {
		err := ValidateASUSService(
			"{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }",
			"asusd",
			func(string) (string, error) { return "/home/linuxbrew/.linuxbrew/bin/evil", nil },
			validASUSLstat("/home/linuxbrew/.linuxbrew/bin/evil"),
		)
		if err == nil {
			t.Fatal("expected rejection for redirected symlink")
		}
	})

	t.Run("rejects non-root or group-writable directory", func(t *testing.T) {
		err := ValidateASUSService(
			"{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }",
			"asusd",
			func(p string) (string, error) { return p, nil },
			func(path string) (fs.FileInfo, error) {
				if path == "/opt/ublue-asusctl/bin/asusd" {
					return fakeASUSFileInfo{mode: 0o755, uid: 0}, nil
				}
				if path == "/opt/ublue-asusctl" {
					return fakeASUSFileInfo{mode: os.ModeDir | 0o775, uid: 0}, nil
				}
				return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
			},
		)
		if err == nil {
			t.Fatal("expected rejection for group-writable ancestor")
		}
	})

	t.Run("rejects wrong ExecStart", func(t *testing.T) {
		err := ValidateASUSService(
			"{ path=/home/linuxbrew/.linuxbrew/bin/asusd ; argv[]=asusd }",
			"asusd",
			func(p string) (string, error) { return p, nil },
			validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
		)
		if err == nil {
			t.Fatal("expected rejection for wrong ExecStart")
		}
	})
}

func TestApplyASUSService(t *testing.T) {
	t.Run("dry-run emits systemctl and udevadm lines", func(t *testing.T) {
		var out bytes.Buffer
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable, DryRun: true},
			nil, nil, nil, nil, nil, &out,
		)
		if err != nil {
			t.Fatalf("dry-run error = %v", err)
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would execute: /usr/bin/systemctl [enable --now asusd.service]") {
			t.Fatalf("unexpected dry-run stdout: %q", out.String())
		}
	})

	t.Run("enable runs asusd, skips missing asus-shutdown, reloads udev", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable},
			func(_ context.Context, unit string) (string, error) {
				if unit == "asusd.service" {
					return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
				}
				return "", errors.New("missing")
			},
			func(_ context.Context, unit string) bool {
				return unit == "asusd.service"
			},
			func(p string) (string, error) { return p, nil },
			validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
			func(_ context.Context, _ io.Writer, name string, args ...string) error {
				calls = append(calls, name+" "+strings.Join(args, " "))
				return nil
			},
			&bytes.Buffer{},
		)
		if err != nil {
			t.Fatalf("ApplyASUSService enable error = %v", err)
		}
		want := []string{
			"/usr/bin/systemctl enable --now asusd.service",
			"/usr/bin/udevadm control --reload",
			"/usr/bin/udevadm trigger --subsystem-match=platform --sysname-match=asus-nb-wmi",
		}
		if strings.Join(calls, "\n") != strings.Join(want, "\n") {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("validates asus-shutdown before enabling asusd", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable},
			func(_ context.Context, unit string) (string, error) {
				if unit == "asus-shutdown.service" {
					return "{ path=/tmp/evil ; argv[]=/tmp/evil }", nil
				}
				return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
			},
			func(_ context.Context, unit string) bool { return true },
			func(p string) (string, error) { return p, nil },
			validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
			func(_ context.Context, _ io.Writer, name string, args ...string) error {
				calls = append(calls, name+" "+strings.Join(args, " "))
				return nil
			},
			&bytes.Buffer{},
		)
		if err == nil {
			t.Fatal("expected rejection for invalid asus-shutdown.service")
		}
		if len(calls) != 0 {
			t.Fatalf("expected no systemctl/udevadm calls before validation fails, got %v", calls)
		}
	})

	t.Run("disable removes both units when present without requiring binaries", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSDisable},
			nil,
			func(context.Context, string) bool { return true },
			nil,
			nil,
			func(_ context.Context, _ io.Writer, name string, args ...string) error {
				calls = append(calls, name+" "+strings.Join(args, " "))
				return nil
			},
			&bytes.Buffer{},
		)
		if err != nil {
			t.Fatalf("ApplyASUSService disable error = %v", err)
		}
		want := []string{
			"/usr/bin/systemctl disable --now asus-shutdown.service",
			"/usr/bin/systemctl disable --now asusd.service",
			"/usr/bin/udevadm control --reload",
		}
		if strings.Join(calls, "\n") != strings.Join(want, "\n") {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})
}

// TestApplyASUSServiceTriggersScopedPlatform asserts the udevadm trigger is scoped
// to the asus-nb-wmi platform device the udev rule targets, and never issued
// unbounded (a bare `udevadm trigger`).
func TestApplyASUSServiceTriggersScopedPlatform(t *testing.T) {
	var triggerArgs []string
	err := ApplyASUSService(
		context.Background(),
		Invocation{Command: CommandASUSEnable},
		func(_ context.Context, unit string) (string, error) {
			if unit == "asusd.service" {
				return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
			}
			return "", errors.New("missing")
		},
		func(_ context.Context, unit string) bool {
			return unit == "asusd.service"
		},
		func(p string) (string, error) { return p, nil },
		validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
		func(_ context.Context, _ io.Writer, name string, args ...string) error {
			if name == ASUSUdevadmPath && len(args) > 0 && args[0] == "trigger" {
				triggerArgs = append(triggerArgs, strings.Join(args, " "))
			}
			return nil
		},
		&bytes.Buffer{},
	)
	if err != nil {
		t.Fatalf("ApplyASUSService enable error = %v", err)
	}
	if len(triggerArgs) != 1 {
		t.Fatalf("expected exactly one trigger call, got %v", triggerArgs)
	}
	if triggerArgs[0] == "trigger" {
		t.Fatalf("trigger must be scoped, got unbounded %q", triggerArgs[0])
	}
	if !strings.Contains(triggerArgs[0], "--subsystem-match=platform") ||
		!strings.Contains(triggerArgs[0], "--sysname-match=asus-nb-wmi") {
		t.Fatalf("trigger %q must scope to the asus-nb-wmi platform device", triggerArgs[0])
	}
}
