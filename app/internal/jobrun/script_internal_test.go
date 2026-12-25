package jobrun

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/testkit"
)

func scriptsIn(t *testing.T) (s *Scripts, db *sql.DB, root string) {
	t.Helper()

	_, db = open(t)

	at := time.Now()

	return &Scripts{DB: db, Cap: 8, Spool: t.TempDir(), Now: func() time.Time { return at }}, db, t.TempDir()
}

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()

	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// checkScript fails with exit 1 and prints the file `out` while it exists.
func checkScript(t *testing.T, root string) (j *Script, out string) {
	t.Helper()

	out = filepath.Join(root, "out")
	path := filepath.Join(root, "check")
	write(t, path, "#!/bin/sh\ncat "+out+" 2>/dev/null && exit 1\nexit 0\n", 0o755)

	return &Script{Job: "keeper/check", Owner: "keeper", Feature: "net", Path: path, Dir: root, Timeout: 5 * time.Second}, out
}

func TestWrapperRunsAtUtility(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("taskpolicy is darwin only")
	}

	cmd := wrapperCmd(t.Context(), &Script{Job: "keeper/check", Path: "/scripts/check"}, "/spool")
	want := []string{"/usr/sbin/taskpolicy", "-c", "utility", "/bin/sh", "-c", wrapper, "keeper/check", "/scripts/check", "/spool"}

	if cmd.Path != want[0] || !slices.Equal(cmd.Args, want) {
		t.Errorf("wrapper = %s %q, want %q", cmd.Path, cmd.Args, want)
	}
}

func failedEvents(t *testing.T, db *sql.DB) int {
	t.Helper()

	var n int

	err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE kind = ?`, EventFailed).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func run(t *testing.T, s *Scripts, j *Script) Run {
	t.Helper()

	r, err := s.Run(t.Context(), j)
	if err != nil {
		t.Fatal(err)
	}

	return r
}

// runWant runs j and expects it fresh or not, with events failed events in the journal after it.
func runWant(t *testing.T, s *Scripts, db *sql.DB, j *Script, fresh bool, events int) Run {
	t.Helper()

	r := run(t, s, j)
	if got := failedEvents(t, db); r.Fresh != fresh || got != events {
		t.Fatalf("run %+v: want fresh %t and %d events, have %d", r, fresh, events, got)
	}

	return r
}

func TestScriptFreshOnNewFingerprintOnly(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)

	runWant(t, s, db, j, false, 0)

	write(t, out, "broken 1 of 2 and more", 0o644)

	if first := runWant(t, s, db, j, true, 1); first.Exit != 1 || first.Output != "broken 1\n…" {
		t.Fatalf("first failure %+v", first)
	}

	write(t, out, "broken 3 of 4 and more", 0o644)
	runWant(t, s, db, j, false, 1)

	write(t, out, "another thing", 0o644)
	runWant(t, s, db, j, true, 2)
}

func TestScriptFreshAfterARecovery(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)

	write(t, out, "another thing", 0o644)
	runWant(t, s, db, j, true, 1)

	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}

	runWant(t, s, db, j, false, 1)

	write(t, out, "another thing", 0o644)
	runWant(t, s, db, j, true, 2)
}

func TestScriptEventNamesOwnerJobAndRun(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)
	write(t, out, "broken", 0o644)

	r := runWant(t, s, db, j, true, 1)

	var payload, text string

	err := db.QueryRowContext(t.Context(), `SELECT text FROM event WHERE kind = ?`, EventFailed).Scan(&text)
	if want := "keeper/check exit 1: broken"; err != nil || text != want {
		t.Fatalf("event text %q %v, want %q", text, err, want)
	}

	err = db.QueryRowContext(t.Context(), `SELECT json_extract(payload, '$.owner') || ' ' || json_extract(payload, '$.job') || ' '
		|| json_extract(payload, '$.run') || ' ' || json_extract(payload, '$.output') FROM event WHERE kind = ?`, EventFailed).Scan(&payload)
	if want := fmt.Sprintf("keeper keeper/check %d broken", r.ID); err != nil || payload != want {
		t.Fatalf("event payload %q %v, want %q", payload, err, want)
	}
}

func TestScriptMigratedFailureStaysQuiet(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)

	_, err := db.ExecContext(t.Context(), `INSERT INTO job_run (job, owner, feature, started, ended, status, exit, fingerprint, output)
		VALUES (?, ?, 'net', 1, 2, 'failed', 1, ?, 'x')`, j.Job, j.Owner, journal.Fingerprint("broken 1 of 2"))
	if err != nil {
		t.Fatal(err)
	}

	write(t, out, "broken 7 of 9", 0o644)
	runWant(t, s, db, j, false, 0)
}

func TestScriptLostRowIsNotLastFingerprint(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)
	write(t, out, "broken 1", 0o644)
	runWant(t, s, db, j, true, 1)

	repo := NewRepository(db)
	if _, err := repo.Open(t.Context(), j.Job, j.Owner, j.Feature, time.Now()); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.MarkLost(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}

	runWant(t, s, db, j, false, 1)
}

func TestScriptPastTheTimeoutIsLost(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	s.Now = time.Now
	path := filepath.Join(root, "slow")
	write(t, path, "#!/bin/sh\nsleep 3600\n", 0o755)

	j := &Script{Job: "keeper/slow", Owner: "keeper", Feature: "net", Path: path, Dir: root, Timeout: 200 * time.Millisecond}

	if r := runWant(t, s, db, j, true, 1); r.Exit != ExitLost || r.Fault != FaultTimeout {
		t.Fatalf("a script past the timeout: %+v", r)
	}

	if p := failedPayloads(t, db); len(p) != 1 || p[0].fault != FaultTimeout {
		t.Fatalf("payloads %+v", p)
	}

	if at, err := s.LastStart(t.Context(), j.Job); err != nil || at == 0 {
		t.Fatalf("last start %d %v", at, err)
	}
}

func TestScriptSleptRunIsMarked(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		gauge func(time.Time) time.Duration
		want  int
	}{
		"slept":  {func(time.Time) time.Duration { return 10 * time.Second }, 10},
		"brief":  {func(time.Time) time.Duration { return 2 * time.Second }, 0},
		"no nap": {func(time.Time) time.Duration { return 0 }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s, db, root := scriptsIn(t)
			s.Slept = tc.gauge
			j, out := checkScript(t, root)
			write(t, out, "broken", 0o644)

			if r := run(t, s, j); r.Slept != tc.want {
				t.Fatalf("run slept %d, want %d", r.Slept, tc.want)
			}

			var stored, payload int

			err := db.QueryRowContext(t.Context(), `SELECT slept, coalesce((SELECT json_extract(payload, '$.slept') FROM event
				WHERE kind = ?), 0) FROM job_run`, EventFailed).Scan(&stored, &payload)
			if err != nil || stored != tc.want || payload != tc.want {
				t.Fatalf("stored %d payload %d want %d: %v", stored, payload, tc.want, err)
			}
		})
	}
}

func TestLatestSkipsARunningRow(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)
	write(t, out, "broken", 0o644)
	run(t, s, j)

	if _, err := NewRepository(db).Open(t.Context(), j.Job, j.Owner, j.Feature, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	latest, err := s.Latest(t.Context(), []string{j.Job, "keeper/none"})
	if err != nil || len(latest) != 1 || latest[0].Exit != 1 {
		t.Fatalf("a running row hides the last result: %+v %v", latest, err)
	}
}

func TestLastStartsCountsAnOpenRow(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, _ := checkScript(t, root)
	run(t, s, j)

	open := time.Now().Add(time.Hour)
	if _, err := NewRepository(db).Open(t.Context(), j.Job, j.Owner, j.Feature, open); err != nil {
		t.Fatal(err)
	}

	starts, err := s.LastStarts(t.Context(), []string{j.Job, "keeper/none"})
	if err != nil || len(starts) != 1 || starts[j.Job] != open.Unix() {
		t.Fatalf("starts %v %v, want the open row's %d alone", starts, err, open.Unix())
	}
}

func seedMixedRuns(t *testing.T, db *sql.DB, jobs []string, n int) {
	t.Helper()

	repo := NewRepository(db)
	statuses := []string{StatusDone, StatusFailed, StatusLost, StatusRunning}
	base := time.Now().Add(-time.Hour)

	for i := range n {
		at := base.Add(time.Duration(i) * time.Second)

		id, err := repo.Open(t.Context(), jobs[i%len(jobs)], "keeper", "net", at)
		if err != nil {
			t.Fatal(err)
		}

		if st := statuses[(i/len(jobs))%len(statuses)]; st != StatusRunning {
			if err = repo.Finish(t.Context(), id, st, "", at, time.Second); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func column(t *testing.T, db *sql.DB, query string) []int64 {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}

	defer rows.Close()

	var out []int64

	for rows.Next() {
		var v int64
		if err = rows.Scan(&v); err != nil {
			t.Fatal(err)
		}

		out = append(out, v)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return out
}

func TestLatestAndLastStartsMatchGroupedQueriesOnManyRuns(t *testing.T) {
	t.Parallel()

	s, db, _ := scriptsIn(t)
	jobs := []string{"a/one", "a/two", "a/three", "a/none"}
	seedMixedRuns(t, db, jobs[:3], 150)

	inList := `job IN ('a/one', 'a/two', 'a/three', 'a/none')`

	wantStarts := column(t, db, `SELECT max(started) FROM job_run WHERE `+inList+` GROUP BY job ORDER BY job`)

	starts, err := s.LastStarts(t.Context(), jobs)
	gotStarts := []int64{starts["a/one"], starts["a/three"], starts["a/two"]}

	if err != nil || len(starts) != 3 || !slices.Equal(gotStarts, wantStarts) {
		t.Fatalf("starts %v want %v: %v", starts, wantStarts, err)
	}

	wantIDs := column(t, db, `SELECT max(id) FROM job_run WHERE status <> 'running' AND `+inList+` GROUP BY job ORDER BY job`)

	latest, err := s.Latest(t.Context(), jobs)
	gotIDs := make([]int64, 0, len(latest))

	for _, r := range latest {
		gotIDs = append(gotIDs, r.ID)
	}

	if err != nil || len(wantIDs) != 3 || !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("latest ids %v want %v: %v", gotIDs, wantIDs, err)
	}
}

func TestLatestReadsALostRunAsExitLost(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	j, out := checkScript(t, root)
	write(t, out, "broken", 0o644)
	run(t, s, j)

	repo := NewRepository(db)
	if _, err := repo.Open(t.Context(), j.Job, j.Owner, j.Feature, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.MarkLost(t.Context(), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	latest, err := s.Latest(t.Context(), []string{j.Job})
	if err != nil || len(latest) != 1 || latest[0].Exit != ExitLost {
		t.Fatalf("latest %+v %v", latest, err)
	}
}

func TestRunsFilterByOwner(t *testing.T) {
	t.Parallel()

	s, _, root := scriptsIn(t)
	j, out := checkScript(t, root)
	write(t, out, "broken", 0o644)
	run(t, s, j)
	run(t, s, j)

	runs, err := s.Runs(t.Context(), "keeper", 10)
	if err != nil || len(runs) != 2 || runs[0].ID < runs[1].ID {
		t.Fatalf("runs %+v %v, want two, newest first", runs, err)
	}

	if runs, err = s.Runs(t.Context(), "guard", 10); err != nil || len(runs) != 0 {
		t.Fatalf("runs of another owner %+v %v", runs, err)
	}

	if runs, err = s.Runs(t.Context(), j.Job, 10); err != nil || len(runs) != 2 {
		t.Fatalf("runs of the job %+v %v, want two", runs, err)
	}

	if runs, err = s.Runs(t.Context(), "keeper/other", 10); err != nil || len(runs) != 0 {
		t.Fatalf("runs of another job %+v %v", runs, err)
	}
}

// finishedRuns adds n finished runs of job, then one still running, and returns the finished ids, oldest first.
func finishedRuns(t *testing.T, db *sql.DB, job string, n int) []int64 {
	t.Helper()

	repo := NewRepository(db)
	ids := make([]int64, 0, n)

	for range n {
		id, err := repo.Open(t.Context(), job, "keeper", "net", time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}

		if err = repo.Finish(t.Context(), id, StatusDone, "", time.Now(), time.Second); err != nil {
			t.Fatal(err)
		}

		ids = append(ids, id)
	}

	if _, err := repo.Open(t.Context(), job, "keeper", "net", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	return ids
}

func TestScriptsRecentBoundsPerJob(t *testing.T) {
	t.Parallel()

	s, db, _ := scriptsIn(t)
	ids := finishedRuns(t, db, "keeper/many", 40)
	finishedRuns(t, db, "keeper/few", 3)

	got, err := s.Recent(t.Context(), []string{"keeper/many", "keeper/few", "keeper/none"}, 20)
	if err != nil {
		t.Fatal(err)
	}

	if len(got["keeper/many"]) != 20 || len(got["keeper/few"]) != 3 || len(got["keeper/none"]) != 0 {
		t.Fatalf("recent %+v, want 20 and 3 ticks and none", got)
	}

	for i, tick := range got["keeper/many"] {
		if want := ids[len(ids)-1-i]; tick.ID != want {
			t.Fatalf("tick %d is run %d, want %d: newest first, the running run left out", i, tick.ID, want)
		}
	}
}

func TestRecentAndLatestUseCoveringIndex(t *testing.T) {
	t.Parallel()

	_, db, _ := scriptsIn(t)

	for name, c := range map[string]struct {
		query string
		args  []any
	}{
		"recent": {recentNewest, []any{"keeper/a", StatusRunning, 20}},
		"latest": {latestNewest, []any{"keeper/a", StatusRunning}},
	} {
		plan := queryPlan(t, db, c.query, c.args)

		if !slices.ContainsFunc(plan, func(d string) bool { return strings.Contains(d, "COVERING INDEX job_run_job") }) {
			t.Errorf("%s plan %q, want a covering index on job_run", name, plan)
		}
	}
}

func TestScriptsRecentStatus(t *testing.T) {
	t.Parallel()

	s, db, _ := scriptsIn(t)

	for _, r := range []struct {
		status string
		exit   int
	}{{StatusDone, 0}, {StatusFailed, 1}, {StatusFailed, ExitLost}, {StatusLost, 0}} {
		_, err := db.ExecContext(t.Context(), `INSERT INTO job_run (job, owner, feature, started, ended, status, exit, took)
			VALUES ('keeper/x', 'keeper', 'f', 1, 2, ?, ?, 1500)`, r.status, r.exit)
		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Recent(t.Context(), []string{"keeper/x"}, 20)
	if err != nil {
		t.Fatal(err)
	}

	statuses := make([]string, 0, len(got["keeper/x"]))

	for _, tick := range got["keeper/x"] {
		statuses = append(statuses, tick.Status)

		if tick.Took != 1500 {
			t.Errorf("tick %+v, want took 1500 ms", tick)
		}
	}

	if want := []string{"lost", "timeout", "fail", "ok"}; !slices.Equal(statuses, want) {
		t.Fatalf("statuses %v, want %v", statuses, want)
	}
}

func TestHistoryNewestFirstWithTotal(t *testing.T) {
	t.Parallel()

	s, db, _ := scriptsIn(t)
	ids := finishedRuns(t, db, "keeper/check", 25)
	finishedRuns(t, db, "keeper/other", 2)

	page, err := s.History(t.Context(), "keeper/check", 0, 20)
	if err != nil || len(page.Runs) != 20 || page.Total != 25 {
		t.Fatalf("page %+v %v, want 20 runs of 25", page, err)
	}

	if page.Runs[0].ID != ids[24] || page.Runs[19].ID != ids[5] {
		t.Fatalf("page runs %d..%d, want %d..%d", page.Runs[0].ID, page.Runs[19].ID, ids[24], ids[5])
	}

	page, err = s.History(t.Context(), "keeper/check", ids[5], 20)
	if err != nil || len(page.Runs) != 5 || page.Total != 25 || page.Runs[0].ID != ids[4] {
		t.Fatalf("page %+v %v, want the 5 runs below %d of 25", page, err, ids[5])
	}
}

func TestHistoryPatrolJob(t *testing.T) {
	t.Parallel()

	s, db, _ := scriptsIn(t)
	finishedRuns(t, db, "items", 3)

	page, err := s.History(t.Context(), "items", 0, 20)
	if err != nil || len(page.Runs) != 3 || page.Total != 3 {
		t.Fatalf("page %+v %v, want the patrol job's 3 runs", page, err)
	}

	if page, err = s.History(t.Context(), "none", 0, 20); err != nil || page.Runs == nil || len(page.Runs) != 0 || page.Total != 0 {
		t.Fatalf("page %+v %v, want an empty page", page, err)
	}
}

func TestPruneKeepsNewestRunOfEachJob(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	old, cutoff := time.Unix(1_000, 0), time.Unix(2_000, 0)

	var last int64

	for i := range 3 {
		id, err := repo.Open(t.Context(), "keeper/disk", "keeper", "net", old.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}

		if err = repo.Finish(t.Context(), id, StatusFailed, "", old, time.Second); err != nil {
			t.Fatal(err)
		}

		last = id
	}

	n, err := repo.Prune(t.Context(), cutoff)
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v; want 2", n, err)
	}

	if got := rowOf(t, db, last); got.status != StatusFailed {
		t.Fatalf("the newest run went: %+v", got)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// fileStarted is the file slowScript makes under its root once it runs.
const fileStarted = "started"

// slowScript waits for the file release, then prints out and err and exits 3.
func slowScript(t *testing.T, root string, timeout time.Duration) (j *Script, release string) {
	t.Helper()

	path, release := filepath.Join(root, "slow"), filepath.Join(root, "release")
	write(t, path, "#!/bin/sh\ntouch "+filepath.Join(root, fileStarted)+"\nwhile [ ! -e "+release+
		" ]; do sleep 0.05; done\necho out\necho err >&2\nexit 3\n", 0o755)

	return &Script{Job: "keeper/slow", Owner: "keeper", Feature: "net", Path: path, Dir: root, Timeout: timeout}, release
}

type runResult struct {
	run Run
	err error
}

// runAsync runs j off the test goroutine and sends what Run returned.
func runAsync(ctx context.Context, s *Scripts, j *Script) <-chan runResult {
	done := make(chan runResult, 1)

	go func() {
		r, err := s.Run(ctx, j)
		done <- runResult{r, err}
	}()

	return done
}

func check(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func wantf(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()

	if !ok {
		t.Fatalf(format, args...)
	}
}

func killGroup(t *testing.T, s *Scripts) {
	t.Helper()

	ctx := context.WithoutCancel(t.Context())

	t.Cleanup(func() {
		open, _ := s.OpenDetached(ctx)
		for _, d := range open {
			_ = syscall.Kill(-d.Pid, syscall.SIGKILL)
		}
	})
}

// startWrapper starts the wrapper of the script at path with a gate on its stdin; the caller writes or closes the gate.
func startWrapper(t *testing.T, path, dir string) (*exec.Cmd, *os.File) {
	t.Helper()

	gate, open, err := os.Pipe()
	check(t, err)

	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", wrapper, "job", path, dir)
	cmd.Stdin = gate

	check(t, cmd.Start())
	check(t, gate.Close())

	return cmd, open
}

func TestScriptWaitsForItsGate(t *testing.T) {
	t.Parallel()

	dir, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	path := filepath.Join(dir, "touch")
	write(t, path, "#!/bin/sh\ntouch "+marker+"\n", 0o755)

	cmd, open := startWrapper(t, path, dir)

	_, err := open.WriteString("go\n")
	check(t, err)
	check(t, open.Close())
	check(t, cmd.Wait())
	wantf(t, exists(marker), "the script did not run after the gate opened")
	wantf(t, exists(filepath.Join(dir, fileExit)), "no exit file")
	check(t, os.Remove(marker))

	for _, written := range []string{"", "go"} {
		cmd, open = startWrapper(t, path, dir)
		_, err = open.WriteString(written)
		check(t, err)
		check(t, open.Close())

		_ = cmd.Wait()

		wantf(t, cmd.ProcessState.ExitCode() == 125, "a gate closed after %q: exit %d", written, cmd.ProcessState.ExitCode())
		wantf(t, !exists(marker), "the script ran with a gate closed after %q", written)
	}
}

func TestCancelledRunLeavesTheRowOpen(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	killGroup(t, s)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	j, _ := slowScript(t, root, time.Hour)
	done := runAsync(ctx, s, j)

	testkit.Eventually(t, "the script runs detached", func() bool {
		open, err := s.OpenDetached(t.Context())

		return err == nil && len(open) > 0 && open[0].Pid > 0 && lockHeld(open[0].Spool) && exists(filepath.Join(root, fileStarted))
	})
	cancel()

	res := <-done
	check(t, res.err)

	r := res.run
	wantf(t, r.Ended == 0, "run %+v, want it open", r)

	open, err := s.OpenDetached(t.Context())
	check(t, err)
	wantf(t, len(open) == 1, "open %+v", open)
	wantf(t, open[0].ID == r.ID && open[0].Pid > 0, "open %+v", open)
	wantf(t, rowOf(t, db, r.ID).status == StatusRunning, "row %+v", rowOf(t, db, r.ID))
	wantf(t, lockHeld(open[0].Spool), "the script is not running")

	running, err := s.Running(t.Context(), "keeper/slow")
	check(t, err)
	wantf(t, running, "Running says no")
}

func TestDetachedScriptResultOnAdoption(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	killGroup(t, s)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	j, release := slowScript(t, root, time.Hour)
	done := runAsync(ctx, s, j)

	testkit.Eventually(t, "the script runs detached", func() bool {
		open, err := s.OpenDetached(t.Context())

		return err == nil && len(open) > 0 && exists(filepath.Join(root, fileStarted))
	})
	cancel()

	res := <-done
	check(t, res.err)

	first := res.run
	wantf(t, first.Ended == 0, "run %+v", first)
	write(t, release, "", 0o600)

	spool := filepath.Join(s.Spool, strconv.FormatInt(first.ID, 10))

	testkit.Eventually(t, "the script ends with no one waiting", func() bool { return exists(filepath.Join(spool, fileExit)) })

	next := &Scripts{DB: db, Cap: 8, Spool: s.Spool, Now: time.Now}

	open, err := next.OpenDetached(t.Context())
	check(t, err)
	wantf(t, len(open) == 1, "open %+v", open)

	r, err := next.Watch(t.Context(), &open[0])
	check(t, err)
	wantf(t, r.ID == first.ID && r.Exit == 3 && r.Fresh && r.Ended != 0, "adopted %+v", r)
	wantf(t, r.Output == "out\n" && r.Error == "err\n", "adopted output %q, errors %q", r.Output, r.Error)
	wantf(t, rowOf(t, db, r.ID).status == StatusFailed, "row %+v", rowOf(t, db, r.ID))
	wantf(t, failedEvents(t, db) == 1, "%d job.failed events", failedEvents(t, db))
	wantf(t, !exists(spool), "the run directory stays")
}

func TestDetachedTimeoutKillsTheGroup(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	child := filepath.Join(root, "child")
	path := filepath.Join(root, "bg")
	write(t, path, "#!/bin/sh\nsleep 60 &\necho $! >"+child+"\nwait\n", 0o755)

	var skew atomic.Int64

	s.Now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }

	j := &Script{Job: "keeper/bg", Owner: "keeper", Feature: "net", Path: path, Dir: root, Timeout: time.Hour}
	done := runAsync(t.Context(), s, j)
	pid := 0

	testkit.Eventually(t, "the background child writes its pid", func() bool {
		data, err := os.ReadFile(child)
		if err != nil {
			return false
		}

		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))

		return err == nil
	})

	skew.Store(int64(2 * time.Hour))

	res := <-done
	check(t, res.err)

	r := res.run
	wantf(t, r.Exit == ExitLost && strings.Contains(r.Error, "timeout"), "run %+v", r)
	wantf(t, rowOf(t, db, r.ID).status == StatusFailed, "row %+v", rowOf(t, db, r.ID))

	testkit.Eventually(t, "the background child is killed", func() bool { return syscall.Kill(pid, 0) != nil })
}

func TestDetachedGoneWithoutExitIsLost(t *testing.T) {
	t.Parallel()

	s, db, _ := scriptsIn(t)
	repo := NewRepository(db)

	id, err := repo.Open(t.Context(), "keeper/gone", "keeper", "net", time.Now())
	check(t, err)

	spool := filepath.Join(s.Spool, "gone")
	check(t, os.MkdirAll(spool, 0o700))
	write(t, filepath.Join(spool, fileLock), "", 0o600)
	check(t, repo.Detach(t.Context(), id, 1<<22, spool, time.Now().Add(time.Hour)))

	open, err := s.OpenDetached(t.Context())
	check(t, err)
	wantf(t, len(open) == 1, "open %+v", open)

	r, err := s.Watch(t.Context(), &open[0])
	check(t, err)
	wantf(t, r.Exit == ExitLost && r.Ended != 0, "run %+v", r)
	wantf(t, rowOf(t, db, id).status == StatusLost, "row %+v", rowOf(t, db, id))
	wantf(t, r.Fault == FaultLost && r.Fresh, "run %+v", r)
	wantf(t, !exists(spool), "dir kept")
	wantf(t, failedEvents(t, db) == 1, "%d job.failed events", failedEvents(t, db))

	faults := failedPayloads(t, db)
	wantf(t, len(faults) == 1 && faults[0].fault == FaultLost && faults[0].exit == ExitLost, "payloads %+v", faults)
}

type failedPayload struct {
	fault, fingerprint string
	exit               int
}

func failedPayloads(t *testing.T, db *sql.DB) []failedPayload {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), `SELECT coalesce(json_extract(payload, '$.fault'), ''),
		json_extract(payload, '$.fingerprint'), json_extract(payload, '$.exit') FROM event WHERE kind = ? ORDER BY seq`, EventFailed)
	check(t, err)

	defer rows.Close()

	var out []failedPayload

	for rows.Next() {
		var p failedPayload

		check(t, rows.Scan(&p.fault, &p.fingerprint, &p.exit))

		out = append(out, p)
	}

	check(t, rows.Err())

	return out
}

func TestRunFaulty(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		run  Run
		want bool
	}{
		"lost":              {Run{Exit: ExitLost, Output: "x"}, true},
		"exit without out":  {Run{Exit: 2, Output: " \n"}, true},
		"exit with out":     {Run{Exit: 2, Output: "GO-1"}, false},
		"exit zero":         {Run{}, false},
		"exit zero, stderr": {Run{Error: "warn"}, false},
	} {
		wantf(t, tc.run.Faulty() == tc.want, "%s: Faulty %t", name, tc.run.Faulty())
	}
}

func TestFinishFaultKinds(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	s.Now = time.Now

	script := func(name, body string, timeout time.Duration) *Script {
		path := filepath.Join(root, name)
		write(t, path, "#!/bin/sh\n"+body+"\n", 0o755)

		return &Script{Job: "keeper/" + name, Owner: "keeper", Feature: "net", Path: path, Dir: root, Timeout: timeout}
	}

	crash := script("crash", "exit 4", time.Hour)
	finding := script("finding", "echo broken; exit 1", time.Hour)
	slow := script("slow", "sleep 3600", 200*time.Millisecond)
	launch := script("launch", "exit 0", time.Hour)
	launch.Dir = filepath.Join(root, "missing")

	for _, tc := range []struct {
		j     *Script
		fault string
	}{{crash, FaultCrash}, {finding, ""}, {slow, FaultTimeout}, {launch, FaultLaunch}} {
		r, _ := s.Run(t.Context(), tc.j)
		wantf(t, r.Fault == tc.fault && r.Fresh && r.Faulty() == (tc.fault != ""), "%s: run %+v", tc.j.Job, r)
	}

	got := failedPayloads(t, db)
	wantf(t, len(got) == 4, "payloads %+v", got)

	prints := map[string]bool{}

	for i, want := range []string{FaultCrash, "", FaultTimeout, FaultLaunch} {
		wantf(t, got[i].fault == want, "event %d: fault %q, want %q", i, got[i].fault, want)

		prints[got[i].fingerprint] = true
	}

	wantf(t, len(prints) == 4, "fingerprints %+v", got)
}

func TestFaultFingerprintIncludesStderr(t *testing.T) {
	t.Parallel()

	s, db, root := scriptsIn(t)
	errFile := filepath.Join(root, "err")
	path := filepath.Join(root, "crash")
	write(t, path, "#!/bin/sh\ncat "+errFile+" >&2\nexit 1\n", 0o755)

	j := &Script{Job: "keeper/crash", Owner: "keeper", Feature: "net", Path: path, Dir: root, Timeout: 5 * time.Second}

	for _, tc := range []struct {
		stderr string
		fresh  bool
		events int
	}{{"a", true, 1}, {"a", false, 1}, {"b", true, 2}} {
		write(t, errFile, tc.stderr, 0o644)

		r := runWant(t, s, db, j, tc.fresh, tc.events)
		wantf(t, r.Fault == FaultCrash, "run %+v", r)
	}

	var output, text string

	err := db.QueryRowContext(t.Context(), `SELECT json_extract(payload, '$.output'), text FROM event WHERE kind = ?
		ORDER BY seq DESC LIMIT 1`, EventFailed).Scan(&output, &text)
	wantf(t, err == nil && output == "b" && text == "keeper/crash exit 1: b", "event %q %q %v", output, text, err)
}

func TestZombieDoesNotReadAsRunning(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	lock, err := os.OpenFile(filepath.Join(dir, fileLock), os.O_CREATE|os.O_RDWR, 0o600)
	check(t, err)
	check(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))

	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "exit 0")
	cmd.ExtraFiles = []*os.File{lock}

	check(t, cmd.Start())
	check(t, lock.Close())

	t.Cleanup(func() { _ = cmd.Wait() })

	testkit.Eventually(t, "the child ends", func() bool { return !lockHeld(dir) })
	check(t, syscall.Kill(cmd.Process.Pid, 0))
}

// queryPlan is the details of the plan sqlite makes for the query.
func queryPlan(t *testing.T, db *sql.DB, query string, args []any) []string {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), `EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatal(err)
	}

	defer rows.Close()

	var plan []string

	for rows.Next() {
		var id, parent, unused int

		var detail string
		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}

		plan = append(plan, detail)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return plan
}
