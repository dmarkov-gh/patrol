package dockercli

import (
	"slices"

	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/standby"
)

const (
	dockerBin   = "docker"
	dockerLogs  = "logs"
	dockerForce = "-f"
	flagName    = "--name"
	flagWorkdir = "-w"
	mountApp    = ":/app"
	workdirApp  = "/app"
	watchBase   = 9 // the words of WatchArgv before the env and the image

	dockerVolume = "volume"
)

// Runtime is the docker provider of containers.Runtime.
type Runtime struct{}

var _ containers.Runtime = Runtime{}

// Uses is UsesDocker.
func (Runtime) Uses(w string, targets []string) bool { return UsesDocker(w, targets) }

// BuildArgv is `docker build` of the stub dir under the Image tag.
func (Runtime) BuildArgv(h *devkube.Host, stubDir string) []string {
	return []string{dockerBin, "build", "-t", h.Image, stubDir}
}

// RemoveArgv removes the watch container, running or not.
func (Runtime) RemoveArgv(h *devkube.Host) []string {
	return []string{dockerBin, "rm", dockerForce, h.Name}
}

// LogsArgv reads the tail of the watch container's log.
func (Runtime) LogsArgv(h *devkube.Host) []string {
	return []string{dockerBin, dockerLogs, "--tail", "40", h.Name}
}

// MakeListArgv lists the running containers labelled with the make run, an `id name` line each.
func (Runtime) MakeListArgv(run string) []string {
	return []string{dockerBin, dockerPs, "--format", "{{.ID}} {{.Names}}", flagFilter, "label=" + standby.MakeRunLabelKey + "=" + run}
}

// TopArgv is `docker top` of the container.
func (Runtime) TopArgv(id string) []string {
	return []string{dockerBin, dockerTop, id}
}

// KillArgv is `docker kill` of the container.
func (Runtime) KillArgv(id string) []string {
	return []string{dockerBin, dockerKill, id}
}

// VolumeListArgv is `docker volume ls` by name; docker matches the prefix anywhere in a name.
func (Runtime) VolumeListArgv(prefix string) []string {
	return []string{dockerBin, dockerVolume, verbLs, flagQuiet, flagFilter, "name=" + prefix}
}

// VolumeRemoveArgv is `docker volume rm` of the names.
func (Runtime) VolumeRemoveArgv(names []string) []string {
	return slices.Concat([]string{dockerBin, dockerVolume, verbRm}, names)
}

// InstallArgv runs Install in the Builder image with only the worktree w mounted.
func (Runtime) InstallArgv(h *devkube.Host, w string) []string {
	return slices.Concat([]string{dockerBin, "run", "--rm", flagVolume, w + mountApp, flagWorkdir, workdirApp, h.Builder}, h.Install)
}

// WatchArgv starts the detached watch container with only the worktree w mounted.
func (Runtime) WatchArgv(h *devkube.Host, w string) []string {
	argv := append(make([]string, 0, watchBase+2*len(h.Env)),
		dockerBin, "run", "-d", flagName, h.Name, flagVolume, w+mountApp, flagWorkdir, workdirApp)

	for _, e := range h.Env {
		argv = append(argv, "-e", e)
	}

	return slices.Concat(argv, []string{h.Builder}, h.Watch)
}
