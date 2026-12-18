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

func emptyASUSReadDir(string) ([]fs.DirEntry, error) { return nil, nil }

type fakeASUSDirEntry struct{ name string }

func (e fakeASUSDirEntry) Name() string               { return e.name }
func (e fakeASUSDirEntry) IsDir() bool                { return false }
func (e fakeASUSDirEntry) Type() fs.FileMode          { return 0 }
func (e fakeASUSDirEntry) Info() (fs.FileInfo, error) { return nil, errors.New("unused") }

func TestValidateASUSDataDir(t *testing.T) {
	const data = "/opt/ublue-asusctl/share/asusd"
	identity := func(p string) (string, error) { return p, nil }
	readDir := func(path string) ([]fs.DirEntry, error) {
		if path == data {
			return []fs.DirEntry{fakeASUSDirEntry{"profile.ron"}}, nil
		}
		return nil, nil
	}
	file := data + "/profile.ron"
	lstatWith := func(fileInfo fakeASUSFileInfo) func(string) (fs.FileInfo, error) {
		return func(path string) (fs.FileInfo, error) {
			if path == file {
				return fileInfo, nil
			}
			return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
		}
	}

	tests := []struct {
		name         string
		lstat        func(string) (fs.FileInfo, error)
		evalSymlinks func(string) (string, error)
		wantErr      bool
	}{
		{"root-owned 0755/0644", lstatWith(fakeASUSFileInfo{mode: 0o644, uid: 0}), identity, false},
		{"entry owned by uid 1000", lstatWith(fakeASUSFileInfo{mode: 0o644, uid: 1000}), identity, true},
		{"entry mode 0777", lstatWith(fakeASUSFileInfo{mode: 0o777, uid: 0}), identity, true},
		{"entry group-writable 0664", lstatWith(fakeASUSFileInfo{mode: 0o664, uid: 0}), identity, true},
		{
			"data dir owned by uid 1000",
			func(path string) (fs.FileInfo, error) {
				if path == data {
					return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 1000}, nil
				}
				return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
			},
			identity, true,
		},
		{
			"symlink pointing outside root",
			lstatWith(fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}),
			func(p string) (string, error) {
				if p == file {
					return "/home/linuxbrew/.linuxbrew/evil", nil
				}
				return p, nil
			},
			true,
		},
		{
			"symlink staying inside root",
			lstatWith(fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}),
			func(p string) (string, error) {
				if p == file {
					return "/opt/ublue-asusctl/share/other", nil
				}
				return p, nil
			},
			false,
		},
		{
			"symlink inside root pointing at a user-owned target",
			func(path string) (fs.FileInfo, error) {
				switch path {
				case file:
					return fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}, nil
				case "/opt/ublue-asusctl/lib/x":
					return fakeASUSFileInfo{mode: 0o644, uid: 1000}, nil
				}
				return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
			},
			func(p string) (string, error) {
				if p == file {
					return "/opt/ublue-asusctl/lib/x", nil
				}
				return p, nil
			},
			true,
		},
		{
			"missing data directory",
			func(path string) (fs.FileInfo, error) {
				if path == data {
					return nil, fs.ErrNotExist
				}
				return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
			},
			identity, false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateASUSDataDir(tt.evalSymlinks, tt.lstat, readDir)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateASUSDataDir error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestValidateASUSDataDirIgnoresUnrelatedShareEntries pins that only the tree
// asusd reads is validated: a user-owned file elsewhere under <root>/share
// must not block enabling the service.
func TestValidateASUSDataDirIgnoresUnrelatedShareEntries(t *testing.T) {
	lstat := func(path string) (fs.FileInfo, error) {
		if path == "/opt/ublue-asusctl/share/doc" {
			return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 1000}, nil
		}
		return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
	}
	readDir := func(path string) ([]fs.DirEntry, error) {
		if path == "/opt/ublue-asusctl/share" {
			return []fs.DirEntry{fakeASUSDirEntry{"doc"}}, nil
		}
		return nil, nil
	}
	err := ValidateASUSDataDir(
		func(p string) (string, error) { return p, nil },
		lstat,
		readDir,
	)
	if err != nil {
		t.Fatalf("ValidateASUSDataDir error = %v, want nil", err)
	}
}

// TestValidateASUSDataDirChecksSymlinkTargetTree pins that a symlink cannot
// redirect asusd at a subtree that is not itself validated.
func TestValidateASUSDataDirChecksSymlinkTargetTree(t *testing.T) {
	const (
		root   = "/opt/ublue-asusctl"
		data   = root + "/share/asusd"
		link   = data + "/profiles"
		target = root + "/lib/profiles"
	)
	readDir := func(path string) ([]fs.DirEntry, error) {
		switch path {
		case data:
			return []fs.DirEntry{fakeASUSDirEntry{"profiles"}}, nil
		case target:
			return []fs.DirEntry{fakeASUSDirEntry{"default.ron"}}, nil
		}
		return nil, nil
	}
	resolve := func(p string) (string, error) {
		if p == link {
			return target, nil
		}
		return p, nil
	}
	lstatWithChild := func(uid uint32) func(string) (fs.FileInfo, error) {
		return func(path string) (fs.FileInfo, error) {
			switch path {
			case link:
				return fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}, nil
			case target + "/default.ron":
				return fakeASUSFileInfo{mode: 0o644, uid: uid}, nil
			}
			return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
		}
	}

	t.Run("rejects a user-owned entry inside a symlinked directory", func(t *testing.T) {
		if err := ValidateASUSDataDir(resolve, lstatWithChild(1000), readDir); err == nil {
			t.Fatal("expected rejection for a user-owned entry reached through a symlinked directory")
		}
	})

	t.Run("accepts a root-owned target subtree", func(t *testing.T) {
		if err := ValidateASUSDataDir(resolve, lstatWithChild(0), readDir); err != nil {
			t.Fatalf("ValidateASUSDataDir error = %v", err)
		}
	})

	t.Run("rejects a user-owned or writable ancestor of the symlink target", func(t *testing.T) {
		deep := root + "/lib/sub/profiles"
		resolve := func(p string) (string, error) {
			if p == link {
				return deep, nil
			}
			return p, nil
		}
		lstatAncestor := func(ancestor string, info fakeASUSFileInfo) func(string) (fs.FileInfo, error) {
			return func(path string) (fs.FileInfo, error) {
				switch path {
				case link:
					return fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}, nil
				case ancestor:
					return info, nil
				}
				return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
			}
		}
		for name, tc := range map[string]struct {
			ancestor string
			info     fakeASUSFileInfo
			wantErr  bool
		}{
			"user-owned direct parent":  {root + "/lib/sub", fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 1000}, true},
			"user-owned distant parent": {root + "/lib", fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 1000}, true},
			"group-writable parent":     {root + "/lib", fakeASUSFileInfo{mode: os.ModeDir | 0o775, uid: 0}, true},
			"root-owned parents":        {root + "/lib", fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, false},
		} {
			err := ValidateASUSDataDir(resolve, lstatAncestor(tc.ancestor, tc.info), readDir)
			if (err != nil) != tc.wantErr {
				t.Errorf("%s: error = %v, wantErr %v", name, err, tc.wantErr)
			}
		}
	})

	t.Run("validates a symlink that redirects at share", func(t *testing.T) {
		redirect := data + "/redirect"
		readDir := func(path string) ([]fs.DirEntry, error) {
			switch path {
			case data:
				return []fs.DirEntry{fakeASUSDirEntry{"redirect"}}, nil
			case root + "/share":
				return []fs.DirEntry{fakeASUSDirEntry{"doc"}}, nil
			}
			return nil, nil
		}
		resolve := func(p string) (string, error) {
			if p == redirect {
				return root + "/share", nil
			}
			return p, nil
		}
		lstat := func(path string) (fs.FileInfo, error) {
			switch path {
			case redirect:
				return fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}, nil
			case root + "/share/doc":
				return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 1000}, nil
			}
			return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
		}
		if err := ValidateASUSDataDir(resolve, lstat, readDir); err == nil {
			t.Fatal("expected rejection for a user-owned entry reached through a symlink to share")
		}
	})

	t.Run("terminates on a symlink back to the data directory", func(t *testing.T) {
		loop := data + "/loop"
		readDir := func(path string) ([]fs.DirEntry, error) {
			if path == data {
				return []fs.DirEntry{fakeASUSDirEntry{"loop"}}, nil
			}
			return nil, nil
		}
		resolve := func(p string) (string, error) {
			if p == loop {
				return data, nil
			}
			return p, nil
		}
		lstat := func(path string) (fs.FileInfo, error) {
			if path == loop {
				return fakeASUSFileInfo{mode: os.ModeSymlink | 0o777, uid: 0}, nil
			}
			return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 0}, nil
		}
		if err := ValidateASUSDataDir(resolve, lstat, readDir); err != nil {
			t.Fatalf("ValidateASUSDataDir error = %v", err)
		}
	})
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
	t.Run("dry-run emits install, systemctl, and udevadm lines", func(t *testing.T) {
		var out bytes.Buffer
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable, DryRun: true},
			ASUSHost{SELinuxEnforcing: true, Stdout: &out},
		)
		if err != nil {
			t.Fatalf("dry-run error = %v", err)
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would install verified asusctl daemon into /opt/ublue-asusctl") {
			t.Fatalf("unexpected dry-run stdout: %q", out.String())
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would relabel /opt/ublue-asusctl for SELinux") {
			t.Fatalf("unexpected dry-run stdout: %q", out.String())
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would execute: /usr/bin/systemctl [enable --now asusd.service]") {
			t.Fatalf("unexpected dry-run stdout: %q", out.String())
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would execute: /usr/bin/systemctl [kill --signal=SIGKILL asus-shutdown.service asusd.service]") {
			t.Fatalf("enable dry-run omitted service reap: %q", out.String())
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would execute: /usr/bin/systemctl [reset-failed asus-shutdown.service asusd.service]") {
			t.Fatalf("enable dry-run omitted failed-state reset: %q", out.String())
		}
	})

	t.Run("enable installs, reloads systemd, applies SELinux, validates, and starts", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable},
			ASUSHost{
				Install: func(context.Context) (bool, error) {
					calls = append(calls, "install")
					return true, nil
				},
				ReadExecStart: func(_ context.Context, unit string) (string, error) {
					if unit == "asusd.service" {
						return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
					}
					return "", errors.New("missing")
				},
				UnitExists: func(_ context.Context, unit string) bool {
					return unit == "asusd.service"
				},
				EvalSymlinks:     func(p string) (string, error) { return p, nil },
				Lstat:            validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
				ReadDir:          emptyASUSReadDir,
				SELinuxEnforcing: true,
				SemanagePath:     "/usr/sbin/semanage",
				RestoreconPath:   "/usr/sbin/restorecon",
				Run: func(_ context.Context, _ io.Writer, name string, args ...string) error {
					calls = append(calls, name+" "+strings.Join(args, " "))
					return nil
				},
				Stdout: &bytes.Buffer{},
			},
		)
		if err != nil {
			t.Fatalf("ApplyASUSService enable error = %v", err)
		}
		want := []string{
			"install",
			"/usr/bin/systemctl daemon-reload",
			"/usr/bin/systemctl kill --signal=SIGKILL asus-shutdown.service asusd.service",
			"/usr/bin/systemctl reset-failed asus-shutdown.service asusd.service",
			"/usr/sbin/semanage fcontext -a -t bin_t /opt/ublue-asusctl/bin(/.*)?",
			"/usr/sbin/restorecon -RF /opt/ublue-asusctl /etc/systemd/system/asusd.service /etc/systemd/system/asus-shutdown.service /etc/udev/rules.d/99-asusd.rules /etc/dbus-1/system.d/asusd.conf /etc/asusd",
			"/usr/bin/systemctl enable --now asusd.service",
			"/usr/bin/udevadm control --reload",
			"/usr/bin/udevadm trigger --subsystem-match=platform --sysname-match=asus-nb-wmi",
		}
		if strings.Join(calls, "\n") != strings.Join(want, "\n") {
			t.Fatalf("calls =\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
		}
	})

	t.Run("validates asus-shutdown before enabling asusd", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable},
			ASUSHost{
				ReadExecStart: func(_ context.Context, unit string) (string, error) {
					if unit == "asus-shutdown.service" {
						return "{ path=/tmp/evil ; argv[]=/tmp/evil }", nil
					}
					return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
				},
				UnitExists:   func(_ context.Context, unit string) bool { return true },
				EvalSymlinks: func(p string) (string, error) { return p, nil },
				Lstat:        validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
				ReadDir:      emptyASUSReadDir,
				Run: func(_ context.Context, _ io.Writer, name string, args ...string) error {
					calls = append(calls, name+" "+strings.Join(args, " "))
					return nil
				},
				Stdout: &bytes.Buffer{},
			},
		)
		if err == nil {
			t.Fatal("expected rejection for invalid asus-shutdown.service")
		}
		if len(calls) != 0 {
			t.Fatalf("expected no systemctl/udevadm calls before validation fails, got %v", calls)
		}
	})

	t.Run("enable refuses an unsafe data directory before touching systemctl", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSEnable},
			ASUSHost{
				ReadExecStart: func(context.Context, string) (string, error) {
					return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
				},
				UnitExists:   func(context.Context, string) bool { return false },
				EvalSymlinks: func(p string) (string, error) { return p, nil },
				Lstat: func(path string) (fs.FileInfo, error) {
					if path == "/opt/ublue-asusctl/share/asusd" {
						return fakeASUSFileInfo{mode: os.ModeDir | 0o755, uid: 1000}, nil
					}
					return validASUSLstat("/opt/ublue-asusctl/bin/asusd")(path)
				},
				ReadDir: emptyASUSReadDir,
				Run: func(_ context.Context, _ io.Writer, name string, args ...string) error {
					calls = append(calls, name+" "+strings.Join(args, " "))
					return nil
				},
				Stdout: &bytes.Buffer{},
			},
		)
		if err == nil {
			t.Fatal("expected rejection for user-owned data directory")
		}
		if len(calls) != 0 {
			t.Fatalf("expected no calls, got %v", calls)
		}
	})

	t.Run("disable removes both units, payload, SELinux fcontext, and reloads", func(t *testing.T) {
		var calls []string
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSDisable},
			ASUSHost{
				UnitExists: func(context.Context, string) bool { return true },
				Remove: func() error {
					calls = append(calls, "remove")
					return nil
				},
				SELinuxEnforcing: true,
				SemanagePath:     "/usr/sbin/semanage",
				Run: func(_ context.Context, _ io.Writer, name string, args ...string) error {
					calls = append(calls, name+" "+strings.Join(args, " "))
					return nil
				},
				Stdout: &bytes.Buffer{},
			},
		)
		if err != nil {
			t.Fatalf("ApplyASUSService disable error = %v", err)
		}
		want := []string{
			"/usr/bin/systemctl disable --now asus-shutdown.service",
			"/usr/bin/systemctl disable --now asusd.service",
			"/usr/bin/systemctl kill --signal=SIGKILL asus-shutdown.service asusd.service",
			"/usr/bin/systemctl reset-failed asus-shutdown.service asusd.service",
			"remove",
			"/usr/sbin/semanage fcontext -d /opt/ublue-asusctl/bin(/.*)?",
			"/usr/bin/systemctl daemon-reload",
			"/usr/bin/udevadm control --reload",
		}
		if strings.Join(calls, "\n") != strings.Join(want, "\n") {
			t.Fatalf("calls =\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
		}
	})

	t.Run("disable dry-run emits expected lines", func(t *testing.T) {
		var out bytes.Buffer
		err := ApplyASUSService(
			context.Background(),
			Invocation{Command: CommandASUSDisable, DryRun: true},
			ASUSHost{Stdout: &out},
		)
		if err != nil {
			t.Fatalf("dry-run error = %v", err)
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would remove /opt/ublue-asusctl and ASUS system configuration files") {
			t.Fatalf("unexpected dry-run stdout: %q", out.String())
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would execute: /usr/bin/systemctl [kill --signal=SIGKILL asus-shutdown.service asusd.service]") {
			t.Fatalf("dry-run omitted service reap: %q", out.String())
		}
		if !strings.Contains(out.String(), "[DRY-RUN] would execute: /usr/bin/systemctl [reset-failed asus-shutdown.service asusd.service]") {
			t.Fatalf("dry-run omitted failed-state reset: %q", out.String())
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
		ASUSHost{
			ReadExecStart: func(_ context.Context, unit string) (string, error) {
				if unit == "asusd.service" {
					return "{ path=/opt/ublue-asusctl/bin/asusd ; argv[]=/opt/ublue-asusctl/bin/asusd }", nil
				}
				return "", errors.New("missing")
			},
			UnitExists: func(_ context.Context, unit string) bool {
				return unit == "asusd.service"
			},
			EvalSymlinks: func(p string) (string, error) { return p, nil },
			Lstat:        validASUSLstat("/opt/ublue-asusctl/bin/asusd"),
			ReadDir:      emptyASUSReadDir,
			Run: func(_ context.Context, _ io.Writer, name string, args ...string) error {
				if name == ASUSUdevadmPath && len(args) > 0 && args[0] == "trigger" {
					triggerArgs = append(triggerArgs, strings.Join(args, " "))
				}
				return nil
			},
			Stdout: &bytes.Buffer{},
		},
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
