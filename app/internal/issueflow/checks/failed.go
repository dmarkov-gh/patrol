package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/tracker"
)

// savedFiles are the paths the failed command's whole output and test JSON were saved to, or why the save failed.
type savedFiles struct{ log, json, err string }

// logFailure logs the failed tests, the tail when they do not tell it all and the packages with no result, saves the
// whole output and test JSON to files the log names, keeps the failure for its issue and returns the failed text.
func (r *Checks) logFailure(
	ctx context.Context, i *tracker.Item, log *strings.Builder, c *Cmd, exit int, out *tailBuffer, data *testData,
) string {
	tail, events := out.String(), data.events
	failed := tail

	if len(events) > 0 {
		failed = jsonText(events)
	}

	report, complete := failureReport(events)
	if report != "" {
		fmt.Fprintln(log, report)
	}

	if report == "" || !complete {
		fmt.Fprintln(log, tailLines(dropPassLines(tail), checkTailLines))
	}

	unfinished := unfinishedPackages(events)
	if len(unfinished) > 0 {
		fmt.Fprintf(log, "packages with no result: %s\n", strings.Join(unfinished, ", "))
	}

	from := int64(0)
	if i != nil {
		from = i.ID
	}

	saved := r.saveFailure(ctx, i, log, out, data, failed)
	run := &failedRun{cmd: c.String(), exit: exit, tail: tail, full: out.Full(), events: events, vitest: data.vitest, saved: saved}
	run.unfinished = unfinished
	r.stashFailed(ctx, from, run)

	return failed
}

// saveFailure saves the whole output of the failed command and the failedLines of its test JSON, names the files in log
// and, for main, in patrol's log; failed is the events' text, which leads the saved output.
func (r *Checks) saveFailure(
	ctx context.Context, i *tracker.Item, log *strings.Builder, out *tailBuffer, data *testData, failed string,
) savedFiles {
	from := int64(0)
	if i != nil {
		from = i.ID
	}

	full := out.Full()
	if len(data.events) > 0 {
		full = failed + "\n" + full
	}

	failedJSON := failedLines(data.events)
	if len(data.events) == 0 {
		failedJSON = data.vitest
	}

	var saved savedFiles

	path, err := r.saveOutput(from, "checks-*.log", full)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d checks log: %v", from, err)

		saved.err = err.Error()

		return saved
	}

	saved.log = path
	fmt.Fprintf(log, "the failed command's output: %s\n", path)
	r.sayChecks(i, "the failed command's output: "+path)

	if len(failedJSON) == 0 {
		return saved
	}

	if saved.json, err = r.saveOutput(from, "checks-*.json", string(failedJSON)); err != nil {
		saved.json, saved.err = "", err.Error()

		return saved
	}

	fmt.Fprintf(log, "the test JSON: %s\n", saved.json)

	return saved
}

// failedRun is what main's or an item's newest failed command left, for the issue that names the failure.
type failedRun struct {
	cmd        string
	exit       int
	tail, full string
	events     []byte
	vitest     []byte
	saved      savedFiles
	unfinished []string
}

// stashFailed holds the failed command of item from (0: main) until the issue about it is filed.
func (r *Checks) stashFailed(ctx context.Context, from int64, f *failedRun) {
	ctx = context.WithoutCancel(ctx)

	raw, err := marshalFailedRun(f)
	if err == nil {
		err = r.t.SetFailedRun(ctx, from, raw)
	}

	if err != nil {
		r.e.Errorf(ctx, "runner-tick", err, "steward: failed run of #%d: %v", from, err)
	}
}

// unstashFailed is the kept failed command of item from, once; checkAll and mainChecks drop what the run left unused.
func (r *Checks) unstashFailed(ctx context.Context, from int64) *failedRun {
	ctx = context.WithoutCancel(ctx)

	raw, ok, err := r.t.TakeFailedRun(ctx, from)
	if err != nil {
		r.e.Errorf(ctx, "runner-tick", err, "steward: failed run of #%d: %v", from, err)

		return nil
	}

	if !ok {
		return nil
	}

	f, err := unmarshalFailedRun(raw)
	if err != nil {
		r.e.Errorf(ctx, "runner-tick", err, "steward: failed run of #%d: %v", from, err)

		return nil
	}

	return f
}

// idleKill saves and says what is known of a command err shows killed as silent.
func (r *Checks) idleKill(i *tracker.Item, c *Cmd, err error, events []byte) {
	if idle, ok := errors.AsType[*idleError](err); ok {
		r.saveIdle(i, c, idle, events)
		r.sayChecks(i, fmt.Sprintf("no output for %s: %s; %s", idle.limit, c, idle.notes("; ")))
	}
}

// failedRunRow is failedRun with exported fields, for the table.
type failedRunRow struct {
	Cmd        string   `json:"cmd"`
	Exit       int      `json:"exit"`
	Tail       string   `json:"tail"`
	Full       string   `json:"full"`
	Events     []byte   `json:"events"`
	Vitest     []byte   `json:"vitest"`
	Log        string   `json:"log"`
	JSON       string   `json:"json"`
	Err        string   `json:"err"`
	Unfinished []string `json:"unfinished"`
}

func marshalFailedRun(f *failedRun) (string, error) {
	raw, err := json.Marshal(failedRunRow{Cmd: f.cmd, Exit: f.exit, Tail: f.tail, Full: f.full, Events: f.events,
		Vitest: f.vitest, Log: f.saved.log, JSON: f.saved.json, Err: f.saved.err, Unfinished: f.unfinished})
	if err != nil {
		return "", fmt.Errorf("encode failed run: %w", err)
	}

	return string(raw), nil
}

func unmarshalFailedRun(raw string) (*failedRun, error) {
	var row failedRunRow
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		return nil, fmt.Errorf("decode failed run: %w", err)
	}

	return &failedRun{cmd: row.Cmd, exit: row.Exit, tail: row.Tail, full: row.Full, events: row.Events, vitest: row.Vitest,
		saved: savedFiles{log: row.Log, json: row.JSON, err: row.Err}, unfinished: row.Unfinished}, nil
}

// saveFlaky saves a flaky test's whole output with saveOutput.
func (r *Checks) saveFlaky(from int64, full string) (string, error) {
	return r.saveOutput(from, "flaky-*.log", full)
}

// saveOutput writes full to a new file named by pattern in item from's steps, in the steward's flaky dir for 0, and
// returns its path from the root.
func (r *Checks) saveOutput(from int64, pattern, full string) (string, error) {
	dir := filepath.Join(r.paths.Work, "issues", "flaky")
	if from != 0 {
		dir = filepath.Join(r.e.ItemDir(from), "steps")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err //nolint:wrapcheck // names the path
	}

	path, err := writeNew(dir, pattern, []byte(full+"\n"))
	if err != nil {
		return "", err
	}

	return filepath.Rel(r.paths.Root, path) //nolint:wrapcheck // names both paths
}

// IsOutput says name is a file saveOutput or saveIdle wrote for a checks command.
func IsOutput(name string) bool {
	ext := filepath.Ext(name)

	return strings.HasPrefix(name, "checks-") && (ext == ".log" || ext == ".json")
}
