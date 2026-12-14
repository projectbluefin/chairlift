package ubluehelper

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeNetBirdFileInfo struct {
	name string
	mode fs.FileMode
	uid  uint32
}

func (f fakeNetBirdFileInfo) Name() string       { return f.name }
func (f fakeNetBirdFileInfo) Size() int64        { return 0 }
func (f fakeNetBirdFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeNetBirdFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeNetBirdFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeNetBirdFileInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func validNetBirdFS() (func(string) (string, error), func(string) (fs.FileInfo, error)) {
	eval := func(p string) (string, error) {
		if p == "/usr/sbin/netbird" {
			return "/usr/bin/netbird", nil
		}
		return p, nil
	}
	lstat := func(p string) (fs.FileInfo, error) {
		switch p {
		case "/", "/usr", "/usr/bin", "/usr/sbin":
			return fakeNetBirdFileInfo{name: p, mode: fs.ModeDir | 0o755, uid: 0}, nil
		case "/usr/bin/netbird", "/usr/sbin/netbird":
			return fakeNetBirdFileInfo{name: "netbird", mode: 0o755, uid: 0}, nil
		default:
			return nil, fs.ErrNotExist
		}
	}
	return eval, lstat
}

func TestValidateNetBirdService(t *testing.T) {
	eval, lstat := validNetBirdFS()

	for _, execStart := range []string{
		"{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; ignore_errors=no ; }",
		"{ path=/usr/sbin/netbird ; argv[]=/usr/sbin/netbird service run ; ignore_errors=no ; }",
	} {
		if err := ValidateNetBirdService(execStart, eval, lstat); err != nil {
			t.Errorf("ValidateNetBirdService(%q) = %v, want nil", execStart, err)
		}
	}

	cases := []struct {
		name      string
		execStart string
		eval      func(string) (string, error)
		lstat     func(string) (fs.FileInfo, error)
		wantErr   string
	}{
		{
			name:      "homebrew prefix rejected",
			execStart: "{ path=/home/linuxbrew/.linuxbrew/bin/netbird ; argv[]=/home/linuxbrew/.linuxbrew/bin/netbird service run ; }",
			eval:      eval,
			lstat:     lstat,
			wantErr:   "must execute only",
		},
		{
			name:      "multiple execstart records rejected",
			execStart: "{ path=/usr/bin/netbird ; } { path=/usr/bin/sh ; }",
			eval:      eval,
			lstat:     lstat,
			wantErr:   "single ExecStart",
		},
		{
			name:      "symlink escape to homebrew rejected",
			execStart: "{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; }",
			eval: func(string) (string, error) {
				return "/home/linuxbrew/.linuxbrew/bin/netbird", nil
			},
			lstat:   lstat,
			wantErr: "unexpected target",
		},
		{
			name:      "non-root binary owner rejected",
			execStart: "{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; }",
			eval:      eval,
			lstat: func(p string) (fs.FileInfo, error) {
				if p == "/usr/bin/netbird" {
					return fakeNetBirdFileInfo{name: "netbird", mode: 0o755, uid: 1000}, nil
				}
				return lstat(p)
			},
			wantErr: "root-owned",
		},
		{
			name:      "world-writable binary rejected",
			execStart: "{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; }",
			eval:      eval,
			lstat: func(p string) (fs.FileInfo, error) {
				if p == "/usr/bin/netbird" {
					return fakeNetBirdFileInfo{name: "netbird", mode: 0o777, uid: 0}, nil
				}
				return lstat(p)
			},
			wantErr: "not group- or world-writable",
		},
		{
			name:      "group-writable ancestor rejected",
			execStart: "{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; }",
			eval:      eval,
			lstat: func(p string) (fs.FileInfo, error) {
				if p == "/usr/bin" {
					return fakeNetBirdFileInfo{name: "bin", mode: fs.ModeDir | 0o775, uid: 0}, nil
				}
				return lstat(p)
			},
			wantErr: "not group- or world-writable",
		},
		{
			name:      "non-executable binary rejected",
			execStart: "{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; }",
			eval:      eval,
			lstat: func(p string) (fs.FileInfo, error) {
				if p == "/usr/bin/netbird" {
					return fakeNetBirdFileInfo{name: "netbird", mode: 0o644, uid: 0}, nil
				}
				return lstat(p)
			},
			wantErr: "regular executable",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateNetBirdService(tc.execStart, tc.eval, tc.lstat)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ValidateNetBirdService() error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestApplyNetBirdService(t *testing.T) {
	eval, lstat := validNetBirdFS()
	validExec := "{ path=/usr/bin/netbird ; argv[]=/usr/bin/netbird service run ; }"

	t.Run("enable dry-run", func(t *testing.T) {
		var out bytes.Buffer
		ran := false
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdEnable, DryRun: true},
			func(context.Context, string) (string, error) {
				t.Fatal("dry-run must not read ExecStart")
				return "", nil
			},
			func(context.Context, string) bool { return false },
			eval, lstat,
			func(context.Context, io.Writer, string, ...string) error {
				ran = true
				return nil
			},
			&out,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ran {
			t.Fatal("dry-run must not run systemctl")
		}
		want := "[DRY-RUN] would execute: /usr/bin/systemctl [enable --now netbird.service]\n"
		if out.String() != want {
			t.Fatalf("stdout = %q, want %q", out.String(), want)
		}
	})

	t.Run("disable dry-run", func(t *testing.T) {
		var out bytes.Buffer
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdDisable, DryRun: true},
			nil,
			func(context.Context, string) bool { return false },
			eval, lstat,
			func(context.Context, io.Writer, string, ...string) error {
				t.Fatal("dry-run must not run systemctl")
				return nil
			},
			&out,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "[DRY-RUN] would execute: /usr/bin/systemctl [disable --now netbird.service]\n"
		if out.String() != want {
			t.Fatalf("stdout = %q, want %q", out.String(), want)
		}
	})

	t.Run("enable live validates and starts unit", func(t *testing.T) {
		var gotName string
		var gotArgs []string
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdEnable},
			func(_ context.Context, unit string) (string, error) {
				if unit != NetBirdServiceUnit {
					t.Fatalf("unexpected unit %q", unit)
				}
				return validExec, nil
			},
			func(context.Context, string) bool { return true },
			eval, lstat,
			func(_ context.Context, _ io.Writer, name string, args ...string) error {
				gotName = name
				gotArgs = append([]string(nil), args...)
				return nil
			},
			&bytes.Buffer{},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotName != NetBirdSystemctlPath || strings.Join(gotArgs, " ") != "enable --now netbird.service" {
			t.Fatalf("ran %s %v, want %s [enable --now netbird.service]", gotName, gotArgs, NetBirdSystemctlPath)
		}
	})

	t.Run("enable live refuses unvalidated unit", func(t *testing.T) {
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdEnable},
			func(context.Context, string) (string, error) {
				return "{ path=/home/linuxbrew/.linuxbrew/bin/netbird ; }", nil
			},
			func(context.Context, string) bool { return true },
			eval, lstat,
			func(context.Context, io.Writer, string, ...string) error {
				t.Fatal("must not run systemctl when validation fails")
				return nil
			},
			&bytes.Buffer{},
		)
		if err == nil {
			t.Fatal("expected validation error, got nil")
		}
	})

	t.Run("disable live skips missing unit", func(t *testing.T) {
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdDisable},
			nil,
			func(context.Context, string) bool { return false },
			eval, lstat,
			func(context.Context, io.Writer, string, ...string) error {
				t.Fatal("must not run systemctl when unit is absent")
				return nil
			},
			&bytes.Buffer{},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("disable live stops existing unit", func(t *testing.T) {
		var gotArgs []string
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdDisable},
			nil,
			func(context.Context, string) bool { return true },
			eval, lstat,
			func(_ context.Context, _ io.Writer, name string, args ...string) error {
				if name != NetBirdSystemctlPath {
					t.Fatalf("unexpected binary %q", name)
				}
				gotArgs = append([]string(nil), args...)
				return nil
			},
			&bytes.Buffer{},
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Join(gotArgs, " ") != "disable --now netbird.service" {
			t.Fatalf("args = %v, want [disable --now netbird.service]", gotArgs)
		}
	})

	t.Run("enable live surfaces systemctl error", func(t *testing.T) {
		err := ApplyNetBirdService(
			context.Background(),
			Invocation{Command: CommandNetBirdEnable},
			func(context.Context, string) (string, error) { return validExec, nil },
			func(context.Context, string) bool { return true },
			eval, lstat,
			func(context.Context, io.Writer, string, ...string) error {
				return errors.New("boom")
			},
			&bytes.Buffer{},
		)
		if err == nil || !strings.Contains(err.Error(), "enabling netbird.service") {
			t.Fatalf("error = %v, want enabling netbird.service", err)
		}
	})
}
