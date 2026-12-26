package ubluehelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// DockerServiceProperties is the `systemctl show --property=` list
// ParseDockerServiceState reads.
const DockerServiceProperties = "LoadState,ActiveState,SubState,MainPID,InvocationID,NeedDaemonReload"

// ParseDockerServiceState reads `systemctl show` key=value output. A property
// that is absent stays empty, which CheckDockerRuntime refuses.
func ParseDockerServiceState(out []byte) DockerServiceState {
	values := make(map[string]string, 6)
	for _, line := range strings.Split(string(out), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = value
		}
	}
	return DockerServiceState{
		LoadState: values["LoadState"], ActiveState: values["ActiveState"], SubState: values["SubState"],
		MainPID: values["MainPID"], InvocationID: values["InvocationID"], NeedDaemonReload: values["NeedDaemonReload"],
	}
}

// ReadDockerProcess reads a running process's evidence below procRoot. The pid
// must already have been validated by CheckDockerRuntime.
func ReadDockerProcess(procRoot, pid string) (DockerProcess, error) {
	root := filepath.Join(procRoot, pid)
	argv, err := os.ReadFile(filepath.Join(root, "cmdline"))
	if err != nil {
		return DockerProcess{}, err
	}
	environment, err := os.ReadFile(filepath.Join(root, "environ"))
	if err != nil {
		return DockerProcess{}, err
	}
	executable, err := os.Readlink(filepath.Join(root, "exe"))
	if err != nil {
		return DockerProcess{}, err
	}
	return DockerProcess{
		Argv:        strings.Split(strings.TrimSuffix(string(argv), "\x00"), "\x00"),
		Environment: strings.Split(strings.TrimSuffix(string(environment), "\x00"), "\x00"),
		Executable:  executable,
	}, nil
}

// DockerContainersRunning asks the daemon on socket for its running
// containers. isActive runs `systemctl is-active` for docker.service. A
// stopped service is not queried, because a connection would socket-activate
// it; a missing socket or a refused connection likewise means no daemon is
// serving, so nothing can be interrupted.
func DockerContainersRunning(ctx context.Context, isActive func(context.Context) error, socket string) (bool, error) {
	if err := isActive(ctx); err != nil {
		// Only "not active" (3) or "no such unit" (4) mean stopped. A timeout
		// or a D-Bus failure proves nothing, so the caller defers the restart.
		var exit interface{ ExitCode() int }
		if ctx.Err() == nil && errors.As(err, &exit) && (exit.ExitCode() == 3 || exit.ExitCode() == 4) {
			return false, nil
		}
		return false, fmt.Errorf("docker.service state: %w", err)
	}
	client := http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/json", nil)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return false, nil
		}
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("docker containers query: %s", resp.Status)
	}
	var containers []json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&containers); err != nil {
		return false, fmt.Errorf("decoding docker containers: %w", err)
	}
	return len(containers) > 0, nil
}
