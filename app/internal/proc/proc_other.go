//go:build !darwin

package proc

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Descendants is every live process under pid, read from `ps`; nil when it cannot be read.
func Descendants(pid int) []int { return Trees([]int{pid})[0] }

// Trees is Descendants of each root from one read of `ps`.
func Trees(roots []int) [][]int {
	trees := make([][]int, len(roots))

	out, err := exec.Command("ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return trees
	}

	parents := map[int]int{}

	for line := range strings.SplitSeq(string(out), "\n") {
		var p, pp int

		_, err = fmt.Sscan(line, &p, &pp)
		if err == nil {
			parents[p] = pp
		}
	}

	for i, root := range roots {
		trees[i] = treeUnder(root, parents)
	}

	return trees
}

// StartTime is when pid started, in Unix microseconds, read from `ps` to the second.
func StartTime(pid int) (int64, error) {
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output()
	if err != nil {
		return 0, fmt.Errorf("ps of %d: %w", pid, err)
	}

	t, err := time.ParseInLocation(time.ANSIC, strings.Join(strings.Fields(string(out)), " "), time.Local)
	if err != nil {
		return 0, fmt.Errorf("start of %d: %w", pid, err)
	}

	return t.UnixMicro(), nil
}

// ExePath is the executable path of pid, as `ps -o comm` prints it.
func ExePath(pid int) (string, error) {
	comm, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return "", fmt.Errorf("ps of %d: %w", pid, err)
	}

	return strings.TrimSpace(string(comm)), nil
}
