// Package bootc provides an interface to bootc-based system updates.
// Status and update checks never need root: on a composefs host they are
// read from on-disk state and the registry (composefs.go), on an ostree host
// from the booted deployment's .origin, the commit's manifest digest in the
// local repository, and the staged marker (ostree.go), and elsewhere from
// `bootc status` and `bootc upgrade --check` run unprivileged.
// Update staging is delegated to the fixed /usr/libexec/bootc-update-stage
// via pkexec.
package bootc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/projectbluefin/chairlift/internal/registrytags"
	"github.com/projectbluefin/chairlift/internal/stageexec"
)

const (
	bootcCommand   = "bootc"
	DefaultTimeout = 30 * time.Minute
)

// DefaultContext returns a context with the default 30-minute timeout
func DefaultContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), DefaultTimeout)
}

// Error represents a bootc-related error. Err, when non-nil, carries the
// underlying cause (for example context.DeadlineExceeded or
// context.Canceled) so callers can classify it with errors.Is. It aliases
// stageexec.Error so status reads and update staging share one error
// contract.
type Error = stageexec.Error

// NotFoundError is returned when bootc (or the stage script's pkexec
// launcher) is not installed. It aliases stageexec.NotFoundError.
type NotFoundError = stageexec.NotFoundError

// ImageReference identifies a container image (org.containers.bootc/v1).
type ImageReference struct {
	Image     string `json:"image"`
	Transport string `json:"transport"`
}

// ImageStatus describes a deployed image.
type ImageStatus struct {
	Image       ImageReference `json:"image"`
	Version     string         `json:"version"`
	Timestamp   string         `json:"timestamp"`
	ImageDigest string         `json:"imageDigest"`
}

// Deployment is one entry in status (booted, staged, or rollback).
type Deployment struct {
	Image  *ImageStatus `json:"image"`
	Pinned bool         `json:"pinned"`
}

// ImageRef returns the deployment's image reference, or "" if unknown.
func (d *Deployment) ImageRef() string {
	if d == nil || d.Image == nil {
		return ""
	}
	return d.Image.Image.Image
}

// Version returns the deployment's image version, or "".
func (d *Deployment) Version() string {
	if d == nil || d.Image == nil {
		return ""
	}
	return d.Image.Version
}

// Timestamp returns the deployment's image timestamp, or "".
func (d *Deployment) Timestamp() string {
	if d == nil || d.Image == nil {
		return ""
	}
	return d.Image.Timestamp
}

// Digest returns the deployment's image digest, or "".
func (d *Deployment) Digest() string {
	if d == nil || d.Image == nil {
		return ""
	}
	return d.Image.ImageDigest
}

// SpecInfo is the host spec section of bootc status.
type SpecInfo struct {
	Image *ImageReference `json:"image"`
}

// StatusInfo is the status section of bootc status.
type StatusInfo struct {
	Booted   *Deployment `json:"booted"`
	Staged   *Deployment `json:"staged"`
	Rollback *Deployment `json:"rollback"`
}

// Status is the parsed output of `bootc status --format json`.
type Status struct {
	Spec   SpecInfo   `json:"spec"`
	Status StatusInfo `json:"status"`
}

// Booted reports whether the host is booted from a bootc deployment.
func (s *Status) Booted() bool {
	return s != nil && s.Status.Booted != nil
}

// parseStatus parses `bootc status --format json` output.
func parseStatus(data []byte) (*Status, error) {
	var s Status
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, &Error{Message: fmt.Sprintf("failed to parse bootc status JSON: %v", err)}
	}
	return &s, nil
}

// hostRoot is the filesystem the composefs reader inspects. Tests replace it.
var hostRoot fs.FS = os.DirFS("/")

// registryTag resolves a tag or a manifest digest for the root-free update
// check. Tests replace it so no gated test reaches a registry.
var registryTag tagResolver = func(ctx context.Context, repository, reference string) (registrytags.Tag, error) {
	return (&registrytags.Client{}).Manifest(ctx, repository, reference)
}

// GetStatus returns the current bootc host status without root: from
// composefs state when the host booted from it, from ostree state when it
// booted from that, otherwise from `bootc status`.
func GetStatus(ctx context.Context) (*Status, error) {
	status, err := readComposefsStatus(hostRoot)
	if !errors.Is(err, errNotComposefs) {
		return status, err
	}
	status, err = readOstreeStatus(ctx, hostRoot)
	if !errors.Is(err, errNotOstree) {
		return status, err
	}
	return getStatusFrom(ctx, bootcCommand)
}

// getStatusFrom runs `<name> status --format json` under ctx and parses the
// output. The executable name is a parameter purely so tests can drive a
// local fake script without a real bootc on the host; GetStatus is the only
// production caller and always passes the fixed bootcCommand constant, so no
// caller-supplied or user-derived string can reach it.
//
// Failures classify into four mutually exclusive outcomes: deadline
// (unwrapping to context.DeadlineExceeded), cancellation (unwrapping to
// context.Canceled), a missing executable (*NotFoundError), and a non-zero
// exit (*Error carrying the exit code and stderr, matching neither context
// sentinel).
func getStatusFrom(ctx context.Context, name string) (*Status, error) {
	cmd := exec.CommandContext(ctx, name, "status", "--format", "json")
	output, err := cmd.Output()
	if err != nil {
		// Classify the context outcome first: exec kills the child when the
		// context ends, so the raw error would otherwise read
		// "signal: killed".
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return nil, &Error{Message: "bootc status timed out", Err: context.DeadlineExceeded}
		}
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			return nil, &Error{Message: "bootc status was canceled", Err: context.Canceled}
		}
		// exec.ErrNotFound covers a bare name missing from $PATH;
		// fs.ErrNotExist covers an explicit path that does not exist.
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, &NotFoundError{Message: "bootc not found"}
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, &Error{
				Message: fmt.Sprintf("bootc status failed (exit %d): %s", exitErr.ExitCode(), string(exitErr.Stderr)),
				Err:     err,
			}
		}
		return nil, &Error{Message: err.Error(), Err: err}
	}
	return parseStatus(output)
}

// IsBootcBooted reports whether this host is booted from a bootc deployment.
// Note: `bootc status` exits 0 with a null booted entry on non-bootc hosts,
// so the gate is the booted field, not the exit code.
func IsBootcBooted(ctx context.Context) bool {
	status, err := GetStatus(ctx)
	if err != nil {
		return false
	}
	return status.Booted()
}

var (
	bootedOnce   sync.Once
	bootedResult bool
)

// IsBootcBootedCached returns a cached result of IsBootcBooted, running the
// check at most once. Safe to call from view goroutines during async startup.
func IsBootcBootedCached() bool {
	bootedOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		bootedResult = IsBootcBooted(ctx)
	})
	return bootedResult
}
