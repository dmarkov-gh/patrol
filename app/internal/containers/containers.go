// Package containers is the container runtime role: the argv of a host's containers and the docker-use check, filled
// by the provider the caller passes.
package containers

import (
	"errors"
	"path/filepath"

	"patrol/internal/devkube"
)

// Env names `patrol make` hands the runtime's shim: the copy a container may mount, the cache dirs it may mount too,
// the PATH the real runtime is found on, and the GOPATH and GOMODCACHE a GOPATH mount is narrowed from and to.
const (
	ShimCopyEnv   = "PATROL_MAKE_COPY"
	ShimCachesEnv = "PATROL_MAKE_CACHES"
	ShimPathEnv   = "PATROL_MAKE_PATH"
	ShimGoPathEnv = "PATROL_MAKE_GOPATH"
	ShimGoModEnv  = "PATROL_MAKE_GOMODCACHE"
	// ShimFreshEnv holds the name prefix a fresh run gives its named volumes.
	ShimFreshEnv = "PATROL_MAKE_FRESH"
)

// FreshVolumes starts the name of every volume of a fresh `patrol make` run.
const FreshVolumes = "patrol-fresh-"

// RunID is the id of the `patrol make` run that owns the copy at copyDir.
func RunID(copyDir string) string {
	return filepath.Base(filepath.Dir(copyDir))
}

// ErrConfig: no provider is given.
var ErrConfig = errors.New("container runtime is not configured")

// Runtime is what a provider does for a UI host's containers and a worktree's make targets.
type Runtime interface {
	// Uses says the worktree w has a rule for a target of targets that runs containers.
	Uses(w string, targets []string) bool
	// BuildArgv builds the stub dir under the host's image tag.
	BuildArgv(h *devkube.Host, stubDir string) []string
	// RemoveArgv removes the watch container, running or not.
	RemoveArgv(h *devkube.Host) []string
	// LogsArgv reads the tail of the watch container's log.
	LogsArgv(h *devkube.Host) []string
	// InstallArgv runs the host's install in its builder image with only the worktree w mounted.
	InstallArgv(h *devkube.Host, w string) []string
	// WatchArgv starts the detached watch container with only the worktree w mounted.
	WatchArgv(h *devkube.Host, w string) []string
	// MakeListArgv lists the running containers of the make run, an `id name` line each.
	MakeListArgv(run string) []string
	// TopArgv lists the processes of the container, under a header line.
	TopArgv(id string) []string
	// KillArgv kills the container.
	KillArgv(id string) []string
	// VolumeListArgv lists the names of the volumes whose name holds prefix.
	VolumeListArgv(prefix string) []string
	// VolumeRemoveArgv removes the volumes.
	VolumeRemoveArgv(names []string) []string
}

// Uses is r's Uses; false on a nil r.
func Uses(r Runtime, w string, targets []string) bool {
	return r != nil && r.Uses(w, targets)
}

// BuildArgv is r's BuildArgv.
func BuildArgv(r Runtime, h *devkube.Host, stubDir string) ([]string, error) {
	if r == nil {
		return nil, ErrConfig
	}

	return r.BuildArgv(h, stubDir), nil
}

// RemoveArgv is r's RemoveArgv.
func RemoveArgv(r Runtime, h *devkube.Host) ([]string, error) {
	if r == nil {
		return nil, ErrConfig
	}

	return r.RemoveArgv(h), nil
}

// LogsArgv is r's LogsArgv.
func LogsArgv(r Runtime, h *devkube.Host) ([]string, error) {
	if r == nil {
		return nil, ErrConfig
	}

	return r.LogsArgv(h), nil
}

// InstallArgv is r's InstallArgv.
func InstallArgv(r Runtime, h *devkube.Host, w string) ([]string, error) {
	if r == nil {
		return nil, ErrConfig
	}

	return r.InstallArgv(h, w), nil
}

// WatchArgv is r's WatchArgv.
func WatchArgv(r Runtime, h *devkube.Host, w string) ([]string, error) {
	if r == nil {
		return nil, ErrConfig
	}

	return r.WatchArgv(h, w), nil
}
