package ubluehelper

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type exitStatus int

func (e exitStatus) Error() string { return "exit status" }
func (e exitStatus) ExitCode() int { return int(e) }

// serveDocker answers on a unix socket with a fixed status and body.
func serveDocker(t *testing.T, status int, body string) string {
	t.Helper()
	// Not t.TempDir: its path can exceed the unix socket name limit.
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return socket
}

func TestDockerContainersRunning(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	tests := []struct {
		name     string
		isActive error
		socket   string
		want     bool
		wantErr  bool
	}{
		{name: "inactive unit is not queried", isActive: exitStatus(3), socket: serveDocker(t, 200, `[{}]`)},
		{name: "unknown unit is not queried", isActive: exitStatus(4), socket: serveDocker(t, 200, `[{}]`)},
		{name: "other exit status proves nothing", isActive: exitStatus(1), socket: missing, wantErr: true},
		{name: "failure to run systemctl proves nothing", isActive: errors.New("dbus"), socket: missing, wantErr: true},
		{name: "missing socket", socket: missing},
		{name: "running container", socket: serveDocker(t, 200, `[{}]`), want: true},
		{name: "no containers", socket: serveDocker(t, 200, `[]`)},
		{name: "daemon error", socket: serveDocker(t, 500, `[]`), wantErr: true},
		{name: "unreadable answer", socket: serveDocker(t, 200, `nope`), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DockerContainersRunning(context.Background(),
				func(context.Context) error { return tt.isActive }, tt.socket)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Fatalf("got (%t, %v), want (%t, error %t)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestParseDockerServiceState(t *testing.T) {
	got := ParseDockerServiceState([]byte("LoadState=loaded\nActiveState=active\nSubState=running\nMainPID=42\nInvocationID=abc\nNeedDaemonReload=no\n"))
	want := DockerServiceState{LoadState: "loaded", ActiveState: "active", SubState: "running", MainPID: "42", InvocationID: "abc", NeedDaemonReload: "no"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadDockerProcess(t *testing.T) {
	proc := t.TempDir()
	dir := filepath.Join(proc, "42")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"cmdline": "dockerd\x00--flag\x00", "environ": "PATH=/bin\x00A=b\x00"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/opt/dockerd", filepath.Join(dir, "exe")); err != nil {
		t.Fatal(err)
	}
	got, err := ReadDockerProcess(proc, "42")
	if err != nil {
		t.Fatal(err)
	}
	want := DockerProcess{Argv: []string{"dockerd", "--flag"}, Environment: []string{"PATH=/bin", "A=b"}, Executable: "/opt/dockerd"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
