package awake

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The causes a holder is recognised by; any other holder has none.
const (
	CauseCmux   = "cmux"
	CausePatrol = "patrol"
	CauseMode   = "mode"
)

// The argv[0] of patrol's holds: it outlives a reload, unlike a pid kept in memory.
const (
	markPatrol = "patrol-caffeinate"
	markMode   = "patrol-awake"
)

const (
	caffeinateName = "caffeinate"
	cmuxProcess    = "cmux"
	cmuxName       = "cmux Keep Mac Awake"
)

type proc struct {
	ppid    int
	command string
}

// Classify sets each holder's Cause, and For of another program's caffeinate, and drops a caffeinate that has ended since
// pmset read it. A failed ps returns the error and marks no caffeinate.
func Classify(ctx context.Context, run Exec, holders []Holder) ([]Holder, error) {
	for i := range holders {
		if holders[i].Process == cmuxProcess && holders[i].Name == cmuxName {
			holders[i].Cause = CauseCmux
		}
	}

	if !slices.ContainsFunc(holders, func(h Holder) bool { return h.Process == caffeinateName }) {
		return holders, nil
	}

	procs, err := processes(ctx, run, "pid=,ppid=,command=")
	if err != nil {
		return holders, err
	}

	comms, err := processes(ctx, run, "pid=,comm=")
	if err != nil {
		return holders, err
	}

	table, names := parseProcs(procs), parseComms(comms)
	kept := make([]Holder, 0, len(holders))

	for _, h := range holders {
		if h.Process == caffeinateName {
			p, ok := table[h.PID]
			if !ok {
				continue
			}

			h.Cause = causeOf(p, table[p.ppid])
			if h.Cause == "" {
				h.For = runsFor(h.Behalf, p.ppid, names)
			}
		}

		kept = append(kept, h)
	}

	return kept, nil
}

func processes(ctx context.Context, run Exec, columns string) ([]byte, error) {
	out, err := run(ctx, "ps", "-ww", "-axo", columns)
	if err != nil {
		return nil, fmt.Errorf("ps: %w", err)
	}

	return out, nil
}

// causeOf knows patrol's hold by its argv[0], and the inner caffeinate of a HoldRun by its shell's trailing argument.
func causeOf(p, parent proc) string {
	argv0, _, _ := strings.Cut(p.command, " ")

	switch {
	case argv0 == markPatrol || strings.HasSuffix(parent.command, " "+markPatrol):
		return CausePatrol
	case argv0 == markMode:
		return CauseMode
	}

	return ""
}

// runsFor is the name of the process a caffeinate asserts for, else of its parent but launchd, else empty.
func runsFor(behalf, ppid int, names map[int]string) string {
	name := names[behalf]
	if name == "" && ppid != 1 {
		name = names[ppid]
	}

	if name == "" {
		return ""
	}

	// A login shell's name starts with a dash.
	return strings.TrimPrefix(filepath.Base(name), "-")
}

func parseProcs(out []byte) map[int]proc {
	procs := map[int]proc{}

	for line := range strings.Lines(string(out)) {
		pid, rest, ok := cutPID(line)
		if !ok {
			continue
		}

		ppid, command, ok := cutPID(rest)
		if ok {
			procs[pid] = proc{ppid: ppid, command: command}
		}
	}

	return procs
}

// parseComms keeps comm whole: a path may hold spaces.
func parseComms(out []byte) map[int]string {
	names := map[int]string{}

	for line := range strings.Lines(string(out)) {
		if pid, comm, ok := cutPID(line); ok {
			names[pid] = comm
		}
	}

	return names
}

func cutPID(s string) (pid int, rest string, ok bool) {
	num, rest, _ := strings.Cut(strings.TrimSpace(s), " ")

	pid, err := strconv.Atoi(num)

	return pid, strings.TrimSpace(rest), err == nil
}
