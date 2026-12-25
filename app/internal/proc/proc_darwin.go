package proc

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	argcSize   = 4
	usecPerSec = 1_000_000
)

var errShortArgs = errors.New("short buffer")

// Descendants is every live process under pid, read from the kernel's process table; nil when it cannot be read.
func Descendants(pid int) []int { return Trees([]int{pid})[0] }

// Trees is Descendants of each root from one read of the process table.
func Trees(roots []int) [][]int {
	out := make([][]int, len(roots))

	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return out
	}

	parents := make(map[int]int, len(procs))
	for i := range procs {
		parents[int(procs[i].Proc.P_pid)] = int(procs[i].Eproc.Ppid)
	}

	for i, root := range roots {
		out[i] = treeUnder(root, parents)
	}

	return out
}

// StartTime is when pid started, in Unix microseconds.
func StartTime(pid int) (int64, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, fmt.Errorf("start of %d: %w", pid, err)
	}

	t := kp.Proc.P_starttime

	return t.Sec*usecPerSec + int64(t.Usec), nil
}

// ExePath is the executable path of pid, as `ps -o comm` prints it, read from the kernel without a process.
func ExePath(pid int) (string, error) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", fmt.Errorf("procargs of %d: %w", pid, err)
	}

	// The buffer starts with argc as an int32, then the NUL-terminated path.
	if len(raw) <= argcSize {
		return "", fmt.Errorf("procargs of %d: %w", pid, errShortArgs)
	}

	path, _, _ := strings.Cut(string(raw[4:]), "\x00")

	return path, nil
}
