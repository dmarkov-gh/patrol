package jobrun

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patrol/internal/journal"
	"patrol/internal/macsleep"
	"patrol/internal/proc"
	"patrol/internal/store"
	"patrol/internal/supervise"
)

const (
	// EventFailed is the journal event of a non-zero run whose fingerprint the job's last run did not have: a finding's
	// stdout, or a fault's kind and stderr tail (payload `fault`).
	EventFailed = "job.failed"

	// FaultTimeout is a run killed at its timeout.
	FaultTimeout = "timeout"
	// FaultLost is a run gone without an exit code.
	FaultLost = "lost"
	// FaultLaunch is a run that did not start.
	FaultLaunch = "launch"
	// FaultCrash is a non-zero exit without stdout.
	FaultCrash = "crash"
	// ExitLost is the exit of a script killed at its timeout, gone without an exit code or never started.
	ExitLost = -1

	actorPatrol = "patrol"

	// failedOutputCap is the bytes of output EventFailed carries.
	failedOutputCap = 1000

	// pollEvery is how often Watch looks at a running script.
	pollEvery = 100 * time.Millisecond

	// The files of a run directory: the script's streams, its exit code and the lock every process of the run holds.
	fileStdout, fileStderr, fileExit, fileLock = "stdout", "stderr", "exit", "lock"

	dirMode, fileMode = 0o700, 0o600
)

// wrapper runs script $1 once patrol writes the gate line and leaves its exit code in $2/exit; a closed gate ends it.
const wrapper = `read -r _ || exit 125
"$1" </dev/null
echo $? >"$2/exit.tmp" && mv "$2/exit.tmp" "$2/exit"`

type (
	// Run is one run of a script; a failure's Output holds the facts.
	Run struct {
		ID          int64  `json:"id"`
		Job         string `json:"job"`
		Owner       string `json:"owner"`
		Started     int64  `json:"started"`
		Ended       int64  `json:"ended"`
		Exit        int    `json:"exit"`
		Fingerprint string `json:"fingerprint,omitempty"`
		// Fresh is a failure whose fingerprint the job's last run did not have.
		Fresh  bool   `json:"fresh,omitempty"`
		Output string `json:"output,omitempty"`
		Error  string `json:"error,omitempty"`
		// Fault is the kind of a fault, set only on the run Run and Watch return.
		Fault string `json:"fault,omitempty"`
		// AreaRun is the area run that took the deep request of a deep job's run; patrol fills it.
		AreaRun int64 `json:"area_run,omitempty"`
		// Slept is the seconds the Mac slept during the run, 0 below macsleep.Floor.
		Slept int `json:"slept,omitempty"`

		start time.Time
	}

	// Page is a page of one job's finished runs and the count of all of them.
	Page struct {
		Runs  []Run `json:"runs"`
		Total int   `json:"total"`
	}

	// Script is an executable run in Dir: exit 0 is fine, else its stdout holds the facts.
	Script struct {
		Job, Owner, Feature, Path, Dir string
		Timeout                        time.Duration
	}

	// Scripts runs scripts and keeps their runs.
	Scripts struct {
		DB    *sql.DB
		Cap   int    // bytes of stdout and of stderr kept
		Spool string // the directory of the run directories
		Now   func() time.Time
		Sup   *supervise.Node // starts the reapers; nil only in a CLI process
		// Slept is the time the Mac slept since a run's start; nil is macsleep.Since.
		Slept func(time.Time) time.Duration
	}

	// Detached is an open run whose script runs on its own.
	Detached struct {
		ID                int64
		Job, Owner, Spool string
		Pid               int
		Started, Deadline int64
	}
)

// Faulty says the run is a fault: it was lost or exited non-zero without stdout. A non-zero exit with stdout is a finding.
func (r *Run) Faulty() bool {
	return r.Exit != 0 && (r.Exit == ExitLost || strings.TrimSpace(r.Output) == "")
}

// Run starts j detached and watches it. A failure with a fingerprint the job's last finished run did not have is fresh
// and journals one EventFailed; an ended ctx returns the run with Ended 0, the script running and its row open.
func (s *Scripts) Run(ctx context.Context, j *Script) (Run, error) {
	started := s.Now()
	repo := NewRepository(s.DB)

	id, err := repo.Open(ctx, j.Job, j.Owner, j.Feature, started)
	if err != nil {
		return Run{}, err
	}

	deadline := started.Add(j.Timeout)
	d := Detached{ID: id, Job: j.Job, Owner: j.Owner, Spool: filepath.Join(s.Spool, strconv.FormatInt(id, 10)),
		Started: started.Unix(), Deadline: ceilUnix(deadline)}

	d.Pid, err = s.launch(ctx, repo, j, &d, deadline)
	if err != nil {
		run := Run{ID: id, Job: j.Job, Owner: j.Owner, Started: d.Started, Exit: ExitLost}
		endErr := s.end(ctx, &d, &run, err.Error(), FaultLaunch)

		return run, errors.Join(err, endErr)
	}

	return s.Watch(ctx, &d)
}

// ceilUnix is t in Unix seconds, rounded up so a deadline never falls before t.
func ceilUnix(t time.Time) int64 {
	if t.Nanosecond() > 0 {
		return t.Unix() + 1
	}

	return t.Unix()
}

// streams opens the files of the script's stdout and stderr.
func streams(dir string) (stdout, stderr *os.File, err error) {
	stdout, err = os.OpenFile(filepath.Join(dir, fileStdout), os.O_CREATE|os.O_WRONLY, fileMode)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // the caller names the job
	}

	stderr, err = os.OpenFile(filepath.Join(dir, fileStderr), os.O_CREATE|os.O_WRONLY, fileMode)
	if err != nil {
		_ = stdout.Close()

		return nil, nil, err //nolint:wrapcheck // the caller names the job
	}

	return stdout, stderr, nil
}

// reap waits for a child of patrol to end, so it does not stay a zombie; a pid that is no child ends it at once.
func reap(pid int) {
	var ws syscall.WaitStatus

	for {
		if _, err := syscall.Wait4(pid, &ws, 0, nil); !errors.Is(err, syscall.EINTR) {
			return
		}
	}
}

// Watch follows the detached script of d until it ends, is killed at its deadline or is gone without an exit code,
// and ends its row. An ended ctx returns the run with Ended 0 and kills nothing.
func (s *Scripts) Watch(ctx context.Context, d *Detached) (Run, error) {
	run := Run{ID: d.ID, Job: d.Job, Owner: d.Owner, Started: d.Started, start: time.Now()}

	tick := time.NewTicker(pollEvery)
	defer tick.Stop()

	for {
		if done, err := s.step(ctx, d, &run); done {
			return run, err
		}

		select {
		case <-ctx.Done():
			return run, nil
		case <-tick.C:
		}
	}
}

// exitOf reads the exit code the wrapper left in dir and when it did.
func exitOf(dir string) (code int, at time.Time, ok bool) {
	path := filepath.Join(dir, fileExit)

	data, err := os.ReadFile(path)
	if err != nil {
		return 0, time.Time{}, false
	}

	info, err := os.Stat(path)
	if err != nil {
		return 0, time.Time{}, false
	}

	code, err = strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		code = ExitLost
	}

	return code, info.ModTime(), true
}

// lockHeld says a process of the run still holds its lock. Unlike kill(pid, 0) it reads a zombie and a reused pid as gone.
func lockHeld(dir string) bool {
	f, err := os.Open(filepath.Join(dir, fileLock))
	if err != nil {
		return false
	}

	defer f.Close()

	fd := int(f.Fd())

	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}

	_ = syscall.Flock(fd, syscall.LOCK_UN)

	return false
}

func tookSince(run *Run) time.Duration {
	return time.Duration(max(run.Ended-run.Started, 0)) * time.Second
}

func readFile(dir, name string) string {
	data, _ := os.ReadFile(filepath.Join(dir, name))

	return string(data)
}

// OpenDetached are the open runs whose script was started detached, oldest first.
func (s *Scripts) OpenDetached(ctx context.Context) ([]Detached, error) {
	list, err := store.All(ctx, s.DB, func(sc store.Scanner) (Detached, error) {
		var d Detached

		err := sc.Scan(&d.ID, &d.Job, &d.Owner, &d.Spool, &d.Pid, &d.Started, &d.Deadline)

		return d, err
	}, `SELECT id, job, owner, coalesce(spool, ''), pid, started, coalesce(deadline, 0) FROM job_run
		WHERE status = ? AND pid IS NOT NULL ORDER BY id`, StatusRunning)
	if err != nil {
		return nil, fmt.Errorf("open job runs: %w", err)
	}

	return list, nil
}

// Running says the job has an open run.
func (s *Scripts) Running(ctx context.Context, job string) (bool, error) {
	var open bool

	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM job_run WHERE job = ? AND status = ?)`, job, StatusRunning).Scan(&open)
	if err != nil {
		return false, fmt.Errorf("job %s: %w", job, err)
	}

	return open, nil
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n] + "\n…"
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return "…\n" + s[len(s)-n:]
}

// LastStart is when the job's last finished run started, 0 for never.
func (s *Scripts) LastStart(ctx context.Context, job string) (int64, error) {
	var at int64

	err := s.DB.QueryRowContext(ctx, `SELECT coalesce(max(started), 0) FROM job_run WHERE job = ? AND status IN (?, ?)`,
		job, StatusDone, StatusFailed).Scan(&at)
	if err != nil {
		return 0, fmt.Errorf("job %s: %w", job, err)
	}

	return at, nil
}

// LastStarts is the start of each job's newest run, an open run included; a job with no run is absent.
func (s *Scripts) LastStarts(ctx context.Context, jobs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(jobs) == 0 {
		return out, nil
	}

	args := make([]any, len(jobs))
	for i, j := range jobs {
		args[i] = j
	}

	const newest = `SELECT job, started FROM (SELECT job, started FROM job_run WHERE job = ? ORDER BY id DESC LIMIT 1)`

	type start struct {
		job string
		at  int64
	}

	list, err := store.All(ctx, s.DB, func(sc store.Scanner) (start, error) {
		var x start

		err := sc.Scan(&x.job, &x.at)

		return x, err
	}, `SELECT job, started FROM (`+strings.Repeat(newest+` UNION ALL `, len(jobs)-1)+newest+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("job starts: %w", err)
	}

	for _, x := range list {
		out[x.job] = x.at
	}

	return out, nil
}

// Tick is one finished run in a job's strip: Status is ok, fail, timeout or lost, Took in milliseconds.
type Tick struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	Took   int64  `json:"took"`
}

// The per-job subqueries of Recent and Latest; the job_run_job index covers both.
const (
	recentNewest = `SELECT id, job, status, exit, took FROM (SELECT id, job, status, exit, took FROM job_run
		WHERE job = ? AND status <> ? ORDER BY id DESC LIMIT ?)`
	latestNewest = `SELECT id FROM (SELECT id FROM job_run WHERE job = ? AND status <> ? ORDER BY id DESC LIMIT 1)`
)

// Recent is the newest n finished runs of each of the jobs, newest first; a job with no run is absent.
func (s *Scripts) Recent(ctx context.Context, jobs []string, n int) (map[string][]Tick, error) {
	out := map[string][]Tick{}
	if len(jobs) == 0 {
		return out, nil
	}

	args := make([]any, 0, len(jobs))

	for _, j := range jobs {
		args = append(args, j, StatusRunning, n)
	}

	type row struct {
		job  string
		tick Tick
	}

	list, err := store.All(ctx, s.DB, func(sc store.Scanner) (row, error) {
		var (
			r      row
			status string
			exit   int
		)

		err := sc.Scan(&r.tick.ID, &r.job, &status, &exit, &r.tick.Took)
		switch {
		case status == StatusDone:
			r.tick.Status = "ok"
		case status == StatusLost:
			r.tick.Status = "lost"
		case exit == ExitLost:
			r.tick.Status = "timeout"
		default:
			r.tick.Status = "fail"
		}

		return r, err
	}, `SELECT id, job, status, exit, took FROM (`+strings.Repeat(recentNewest+` UNION ALL `, len(jobs)-1)+recentNewest+
		`) ORDER BY job, id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("job recent runs: %w", err)
	}

	for _, r := range list {
		out[r.job] = append(out[r.job], r.tick)
	}

	return out, nil
}

// runColumns reads a lost run as ExitLost. A script job's id is `owner/name`; patrol's own jobs have no `/`.
const runColumns = `id, job, owner, started, coalesce(ended, 0), CASE WHEN status = 'lost' THEN -1 ELSE exit END, fingerprint, fresh,
	output, error, slept FROM job_run`

// Latest is the newest finished run of each of the jobs, by job.
func (s *Scripts) Latest(ctx context.Context, jobs []string) ([]Run, error) {
	if len(jobs) == 0 {
		return nil, nil
	}

	args := make([]any, 0, len(jobs))

	for _, j := range jobs {
		args = append(args, j, StatusRunning)
	}

	return s.list(ctx, `SELECT `+runColumns+` WHERE id IN (`+strings.Repeat(latestNewest+` UNION ALL `, len(jobs)-1)+latestNewest+
		`) ORDER BY job`, args...)
}

// Runs are the newest n finished script runs, newest first: of the owner or the job (`owner/name`) filter names, all
// when it is empty.
func (s *Scripts) Runs(ctx context.Context, filter string, n int) ([]Run, error) {
	return s.list(ctx, `SELECT `+runColumns+` WHERE instr(job, '/') > 0 AND status <> ? AND (? = '' OR owner = ? OR job = ?)
		ORDER BY id DESC LIMIT ?`, StatusRunning, filter, filter, filter, n)
}

// History is a job's n newest finished runs below id before (0: from the newest), with the count of all of them.
func (s *Scripts) History(ctx context.Context, job string, before int64, n int) (*Page, error) {
	runs, err := s.list(ctx, `SELECT `+runColumns+` WHERE job = ? AND status <> ? AND (? = 0 OR id < ?)
		ORDER BY id DESC LIMIT ?`, job, StatusRunning, before, before, n)
	if err != nil {
		return nil, err
	}

	page := &Page{Runs: runs}
	if page.Runs == nil {
		page.Runs = []Run{}
	}

	err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM job_run WHERE job = ? AND status <> ?`, job, StatusRunning).Scan(&page.Total)
	if err != nil {
		return nil, fmt.Errorf("job run count: %w", err)
	}

	return page, nil
}

// ByID are the runs with the ids, by id; an id pruned away is absent.
func (s *Scripts) ByID(ctx context.Context, ids []int64) (map[int64]Run, error) {
	out := map[int64]Run{}
	if len(ids) == 0 {
		return out, nil
	}

	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	list, err := s.list(ctx, `SELECT `+runColumns+` WHERE id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}

	for i := range list {
		out[list[i].ID] = list[i]
	}

	return out, nil
}

func (r *Run) status() string {
	switch {
	case r.Fault == FaultLost:
		return StatusLost
	case r.Exit != 0:
		return StatusFailed
	}

	return StatusDone
}

func (r *Run) failedEvent() *journal.Event {
	payload := map[string]any{"owner": r.Owner, "job": r.Job, "run": r.ID, "exit": r.Exit, "fingerprint": r.Fingerprint}
	text := fmt.Sprintf("%s exit %d", r.Job, r.Exit)

	if r.Slept > 0 {
		payload["slept"] = r.Slept
		text += fmt.Sprintf(" (Mac slept %ds)", r.Slept)
	}

	out := strings.TrimSpace(r.Output)
	if r.Fault != "" {
		payload["fault"] = r.Fault
		out = strings.TrimSpace(r.Error)
	}

	if out != "" {
		payload["output"] = tail(out, failedOutputCap)
		first, _, _ := strings.Cut(out, "\n")
		text += ": " + tail(strings.TrimSpace(first), failedOutputCap)
	}

	return &journal.Event{At: r.Ended, Kind: EventFailed, Actor: actorPatrol, Text: text, Payload: journal.JSON(payload)}
}

// finish ends the run's row and, when the run is fresh, journals the failure, all in one transaction.
func (s *Scripts) finish(ctx context.Context, run *Run, took time.Duration) error {
	run.Slept = s.sleptDuring(run.start)

	err := store.Tx(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		var last string

		err := tx.QueryRowContext(ctx, `SELECT fingerprint FROM job_run WHERE job = ? AND id < ?
			AND (status IN (?, ?) OR (status = ? AND fingerprint <> '')) ORDER BY id DESC LIMIT 1`,
			run.Job, run.ID, StatusDone, StatusFailed, StatusLost).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("last run: %w", err)
		}

		run.Fresh = run.Exit != 0 && run.Fingerprint != last

		res, err := store.Exec(ctx, tx, `UPDATE job_run SET status = ?, error = ?, ended = ?, took = ?, exit = ?, fingerprint = ?, fresh = ?,
			output = ?, slept = ? WHERE id = ? AND status = ?`, run.status(), run.Error, run.Ended, took.Milliseconds(), run.Exit, run.Fingerprint,
			run.Fresh, run.Output, run.Slept, run.ID, StatusRunning)
		if err != nil {
			return err
		}

		if n, _ := res.RowsAffected(); n == 0 || !run.Fresh {
			return nil
		}

		_, err = journal.Record(ctx, tx, run.failedEvent())

		return err
	})
	if err != nil {
		return fmt.Errorf("job %s: %w", run.Job, err)
	}

	return nil
}

// sleptDuring is the whole seconds the Mac slept since start, 0 below macsleep.Floor or for a zero start.
func (s *Scripts) sleptDuring(start time.Time) int {
	if start.IsZero() {
		return 0
	}

	gauge := s.Slept
	if gauge == nil {
		gauge = macsleep.Since
	}

	if d := gauge(start); d >= macsleep.Floor {
		return int(d / time.Second)
	}

	return 0
}

// wrapperCmd is j's wrapper at utility QoS; the script must outlive ctx, so the command takes none of its cancellation.
func wrapperCmd(ctx context.Context, j *Script, spool string) *exec.Cmd {
	cmd := exec.CommandContext(context.WithoutCancel(ctx), "/bin/sh", "-c", wrapper, j.Job, j.Path, spool)
	proc.UtilityCmd(cmd)

	return cmd
}

// launch starts j's wrapper and stores its pid on the row before the gate opens, so the script cannot end unrecorded.
func (s *Scripts) launch(ctx context.Context, repo *Repository, j *Script, d *Detached, deadline time.Time) (int, error) {
	if err := os.MkdirAll(d.Spool, dirMode); err != nil {
		return 0, fmt.Errorf("job %s: %w", j.Job, err)
	}

	lock, err := os.OpenFile(filepath.Join(d.Spool, fileLock), os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		return 0, fmt.Errorf("job %s: %w", j.Job, err)
	}

	defer lock.Close()

	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return 0, fmt.Errorf("job %s: lock: %w", j.Job, err)
	}

	stdout, stderr, err := streams(d.Spool)
	if err != nil {
		return 0, fmt.Errorf("job %s: %w", j.Job, err)
	}

	defer stdout.Close()
	defer stderr.Close()

	gate, open, err := os.Pipe()
	if err != nil {
		return 0, fmt.Errorf("job %s: %w", j.Job, err)
	}

	defer gate.Close()

	cmd := wrapperCmd(ctx, j, d.Spool)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = j.Dir, gate, stdout, stderr
	cmd.ExtraFiles = []*os.File{lock}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err = cmd.Start(); err != nil {
		_ = open.Close()

		return 0, fmt.Errorf("job %s: %w", j.Job, err)
	}

	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	s.Sup.Go("reap "+j.Job, supervise.Cut, func() { reap(pid) })

	if err = repo.Detach(ctx, d.ID, pid, d.Spool, deadline); err == nil {
		_, err = open.WriteString("go\n")
	}

	_ = open.Close()

	if err != nil {
		_ = syscall.Kill(-pid, syscall.SIGKILL)

		return 0, fmt.Errorf("job %s: %w", j.Job, err)
	}

	return pid, nil
}

// step looks at the script once and ends its run if it ended, was gone or is past its deadline.
func (s *Scripts) step(ctx context.Context, d *Detached, run *Run) (done bool, err error) {
	if code, at, ok := exitOf(d.Spool); ok {
		run.Exit, run.Ended = code, at.Unix()

		return true, s.end(ctx, d, run, "", "")
	}

	switch {
	case !lockHeld(d.Spool):
		// The exit file is written before the last holder ends, so a free lock settles the second read.
		if code, at, ok := exitOf(d.Spool); ok {
			run.Exit, run.Ended = code, at.Unix()

			return true, s.end(ctx, d, run, "", "")
		}

		return true, s.lose(ctx, d, run, "process gone without an exit code")
	case s.Now().Unix() >= d.Deadline:
		_ = syscall.Kill(-d.Pid, syscall.SIGKILL)

		run.Exit, run.Ended = ExitLost, s.Now().Unix()

		return true, s.end(ctx, d, run, "killed at its timeout", FaultTimeout)
	}

	return false, nil
}

// fingerprint sets a non-zero run's fault, a FaultCrash when none is named and it has no stdout, and its fingerprint.
func (r *Run) fingerprint(stdout, fault string) {
	if fault == "" && r.Exit != 0 && (r.Exit == ExitLost || strings.TrimSpace(stdout) == "") {
		fault = FaultCrash
	}

	switch {
	case r.Exit == 0:
	case fault != "":
		r.Fault = fault
		r.Fingerprint = journal.Fingerprint(fault + "\n" + r.Error)
	default:
		r.Fingerprint = journal.Fingerprint(stdout)
	}
}

// end records run with the script's output and removes its directory; a note joins its stderr. A non-zero exit without
// stdout is a FaultCrash; a fault's fingerprint is its kind and stderr tail, a finding's its stdout.
func (s *Scripts) end(ctx context.Context, d *Detached, run *Run, note, fault string) error {
	stdout, stderr := readFile(d.Spool, fileStdout), readFile(d.Spool, fileStderr)

	if note != "" {
		stderr += "\n" + note
	}

	if run.Ended == 0 {
		run.Ended = s.Now().Unix()
	}

	run.Output, run.Error = head(stdout, s.Cap), tail(stderr, s.Cap)

	run.fingerprint(stdout, fault)

	if err := s.finish(context.WithoutCancel(ctx), run, tookSince(run)); err != nil {
		return err
	}

	_ = os.RemoveAll(d.Spool)

	return nil
}

// lose closes the row of a script that vanished without an exit code as lost, journals it as a FaultLost and removes
// its directory.
func (s *Scripts) lose(ctx context.Context, d *Detached, run *Run, note string) error {
	run.Exit, run.Ended, run.Error = ExitLost, s.Now().Unix(), note
	run.Fault = FaultLost
	run.Fingerprint = journal.Fingerprint(FaultLost + "\n" + note)

	if err := s.finish(context.WithoutCancel(ctx), run, tookSince(run)); err != nil {
		return err
	}

	_ = os.RemoveAll(d.Spool)

	return nil
}

func (s *Scripts) list(ctx context.Context, q string, args ...any) ([]Run, error) {
	list, err := store.All(ctx, s.DB, func(sc store.Scanner) (Run, error) {
		var x Run

		err := sc.Scan(&x.ID, &x.Job, &x.Owner, &x.Started, &x.Ended, &x.Exit, &x.Fingerprint, &x.Fresh, &x.Output, &x.Error, &x.Slept)

		return x, err
	}, q, args...)
	if err != nil {
		return nil, fmt.Errorf("job runs: %w", err)
	}

	return list, nil
}
