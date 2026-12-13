package checks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

const (
	// psTimeout bounds the listing of a silent command's processes.
	psTimeout = 5 * time.Second
	// idleDumpWait bounds the wait for a signalled command to exit, as go test goes on to its next packages.
	idleDumpWait = 20 * time.Second
	// idleStamp dates the files of a silent command.
	idleStamp = "20060102-150405"
	// testJSONExt ends the name of a silent command's saved test JSON.
	testJSONExt = ".test.json"
)

// idleError is a command killed for writing nothing for limit.
type idleError struct {
	limit     time.Duration
	procs     []proc.GroupProc // its group before any signal
	listErr   error
	signalled []int
	output    []byte // what it wrote after the signals
	stacks    string // the saved files' paths
	testJSON  string
	saveErr   error
}

func (e *idleError) Error() string { return "no output for " + e.limit.String() }

// processes is the live processes of the killed group, or why they are not known.
func (e *idleError) processes(sep string) string {
	if e.listErr != nil {
		return "processes not listed: " + e.listErr.Error()
	}

	list := make([]string, len(e.procs))
	for k, p := range e.procs {
		list[k] = fmt.Sprintf("%d %s %s", p.PID, p.Stat, p.Command)
	}

	return "processes:" + sep + strings.Join(list, sep)
}

// notes is the processes and what was saved of the command.
func (e *idleError) notes(sep string) string {
	out := []string{e.processes(sep)}

	if e.listErr == nil && len(e.signalled) == 0 {
		out = append(out, "no Go test binary to dump")
	}

	if e.stacks != "" {
		out = append(out, "stacks: "+e.stacks)
	}

	if e.testJSON != "" {
		out = append(out, "test JSON: "+e.testJSON)
	}

	if e.saveErr != nil {
		out = append(out, "not saved: "+e.saveErr.Error())
	}

	return strings.Join(out, sep)
}

// testBinaries are the pids of the go test binaries among procs.
func testBinaries(procs []proc.GroupProc) []int {
	var out []int

	for _, p := range procs {
		if f := strings.Fields(p.Command); len(f) > 0 && strings.HasSuffix(f[0], ".test") {
			out = append(out, p.PID)
		}
	}

	return out
}

// silentGroup lists the silent group pgid and has its go test binaries dump their stacks to watch before the kill.
func silentGroup(ctx context.Context, limit time.Duration, pgid int, watch *idleWatch, exited <-chan struct{}) *idleError {
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), psTimeout)
	defer cancel()

	procs, err := proc.GroupCommands(pctx, pgid)
	idle := &idleError{limit: limit, procs: procs, listErr: err}

	bins := testBinaries(procs)
	if len(bins) == 0 || ctx.Err() != nil {
		return idle
	}

	watch.startCapture()

	// Never the group: SIGQUIT ends gotestsum, which carries the output, and go test takes it as an interrupt.
	for _, pid := range bins {
		if syscall.Kill(pid, syscall.SIGQUIT) == nil {
			idle.signalled = append(idle.signalled, pid)
		}
	}

	// A stopped process handles SIGQUIT only once continued.
	_ = syscall.Kill(-pgid, syscall.SIGCONT)

	if len(idle.signalled) == 0 {
		return idle
	}

	select {
	case <-exited:
	case <-ctx.Done():
	case <-time.After(idleDumpWait):
	}

	return idle
}

// saveIdle keeps the dump and the test JSON of the silent command c of i, nil: main's, in files idle names.
func (r *Checks) saveIdle(i *tracker.Item, c *Cmd, idle *idleError, events []byte) {
	if len(idle.signalled) == 0 && len(events) == 0 {
		return
	}

	dir := filepath.Join(r.paths.Work, "issues", "idle")
	if i != nil {
		dir = filepath.Join(r.e.ItemDir(i.ID), "steps")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		idle.saveErr = err

		return
	}

	idle.saveErr = idle.write(dir, c, events)
}

// write puts the dump, if any binary was signalled, and the failedLines of the test JSON, if any, into new files of dir.
func (e *idleError) write(dir string, c *Cmd, events []byte) error {
	name := "checks-idle-" + time.Now().Format(idleStamp) + "-*"

	var logErr, jsonErr error

	if len(e.signalled) > 0 {
		text := fmt.Sprintf("$ %s\n%s\n\noutput after SIGQUIT:\n%s", c, e.processes("\n"), e.output)
		if len(events) > 0 {
			text += "\ntest JSON as text:\n" + jsonText(events)
		}

		e.stacks, logErr = writeNew(dir, name+".log", []byte(text))
	}

	kept := failedLines(events)

	switch {
	case len(kept) == 0:
	case e.stacks != "":
		path := strings.TrimSuffix(e.stacks, ".log") + testJSONExt
		if jsonErr = os.WriteFile(path, kept, 0o600); jsonErr == nil {
			e.testJSON = path
		}
	default:
		e.testJSON, jsonErr = writeNew(dir, name+testJSONExt, kept)
	}

	return errors.Join(logErr, jsonErr)
}

// writeNew writes data to a new file of dir named by pattern, as os.CreateTemp reads it, and returns its path.
func writeNew(dir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err //nolint:wrapcheck // names the path
	}

	_, werr := f.Write(data)
	if jerr := errors.Join(werr, f.Close()); jerr != nil {
		return "", fmt.Errorf("save: %w", jerr)
	}

	return f.Name(), nil
}
