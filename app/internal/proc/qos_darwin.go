package proc

import (
	"os/exec"
	"slices"
)

const taskpolicy = "/usr/sbin/taskpolicy"

func utilityPrefix() []string { return []string{taskpolicy, dashC, "utility"} }

// UtilityArgv runs argv at utility QoS, which its children inherit; taskpolicy execs in place, so the pid stays.
// A missing binary stays unwrapped, so its start still fails.
func UtilityArgv(argv []string) []string {
	if len(argv) == 0 {
		return argv
	}

	if _, err := exec.LookPath(argv[0]); err != nil {
		return argv
	}

	return append(utilityPrefix(), argv...)
}

// UtilityCmd is UtilityArgv for a cmd not yet started.
func UtilityCmd(cmd *exec.Cmd) {
	if cmd.Err != nil {
		return
	}

	if _, err := exec.LookPath(cmd.Path); err != nil {
		return
	}

	args := append(utilityPrefix(), cmd.Path)
	if len(cmd.Args) > 1 {
		args = append(args, slices.Clone(cmd.Args[1:])...)
	}

	cmd.Path, cmd.Args = taskpolicy, args
}
