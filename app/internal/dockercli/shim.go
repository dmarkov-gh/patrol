package dockercli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"patrol/internal/containers"
	"patrol/internal/standby"
)

const (
	dockerCmd = "docker"

	exitRefused  = 2
	exitNoExec   = 126
	exitNotFound = 127
)

// Shim is patrol run as `docker` from the PATH `patrol make` sets: it vets the call against the copy and the
// caches, then execs the real docker; a refusal exits 2 with the reason.
func Shim(args []string) int {
	target, argv, code := shimCall(args, os.Getenv, stdinIsTerminal())
	if code != 0 {
		return code
	}

	env := append(os.Environ(), "PATH="+os.Getenv(containers.ShimPathEnv))
	if err := syscall.Exec(target, append([]string{dockerCmd}, argv...), env); err != nil { //nolint:gosec // args were vetted above
		fmt.Fprintln(os.Stderr, "patrol make: exec docker:", err)

		return exitNoExec
	}

	return 0
}

// stdinIsTerminal reports whether stdin is a tty; /dev/null is a character device too, so the mode is no test.
func stdinIsTerminal() bool {
	_, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ)

	return err == nil
}

// shimCall vets args and finds the real docker; it returns the target and the argv to exec, with the label of a
// container `patrol make` creates and without a tty request when tty is false, or the exit code of a refusal.
func shimCall(args []string, getenv func(string) string, tty bool) (target string, argv []string, code int) {
	copyDir, caches := getenv(containers.ShimCopyEnv), strings.Split(getenv(containers.ShimCachesEnv), string(os.PathListSeparator))
	if copyDir == "" {
		fmt.Fprintln(os.Stderr, "patrol make: docker shim run outside patrol make")

		return "", nil, exitRefused
	}

	args = NarrowGoPath(args, getenv(containers.ShimGoPathEnv), getenv(containers.ShimGoModEnv))

	cwd, err := os.Getwd()
	if err == nil {
		err = VetDocker(args, copyDir, cwd, caches)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "patrol make: docker refused:", err)

		return "", nil, exitRefused
	}

	if prefix := getenv(containers.ShimFreshEnv); prefix != "" {
		args = FreshVolumes(args, prefix)
	}

	target = realDocker(getenv(containers.ShimPathEnv))
	if target == "" {
		fmt.Fprintln(os.Stderr, "patrol make: no docker on PATH")

		return "", nil, exitNotFound
	}

	if c, ok := execTarget(args); ok {
		if run, err := makeRunOf(target, getenv(containers.ShimPathEnv), c); err != nil || run != containers.RunID(copyDir) {
			fmt.Fprintf(os.Stderr, "patrol make: docker refused: exec into %s, not a container of this make run\n", c)

			return "", nil, exitRefused
		}
	}

	if !tty {
		args = DropTTY(args)
	}

	return target, LabelDocker(args, containers.RunID(copyDir)), 0
}

// makeRunOf is the `patrol make` run labelled on the container, "" without one, as the real docker says.
func makeRunOf(docker, path, container string) (string, error) {
	cmd := exec.CommandContext(context.Background(), docker, "container", verbInspect, //nolint:forbidigo // the real docker, not git
		"--format", `{{index .Config.Labels "`+standby.MakeRunLabelKey+`"}}`, container)

	cmd.Env = append(os.Environ(), "PATH="+path)

	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", container, err)
	}

	return strings.TrimSpace(string(out)), nil
}

// realDocker is the first executable docker on path, which excludes the shim's own dir.
func realDocker(path string) string {
	for dir := range strings.SplitSeq(path, string(os.PathListSeparator)) {
		if dir == "" {
			continue
		}

		p := filepath.Join(dir, dockerCmd)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p
		}
	}

	return ""
}
