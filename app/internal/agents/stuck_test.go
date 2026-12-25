package agents_test

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
)

// stuckNow is the clock of the test and of its copy of the script.
const stuckNow int64 = 1_000_000_000

type stuckJob struct {
	t      *testing.T
	db     *sql.DB
	script string
	dbPath string
	leader string
	kind   string
	now    int64
}

// featureOf is the feature whose stuck script each leader takes.
var featureOf = map[string]string{"steward": "issues", "foreman": "tasks", "inspector": "reviews"}

// newStuckJob is a temp tree holding the leader's stuck script and a migrated database, intake on.
func newStuckJob(t *testing.T, leader, kind string) *stuckJob {
	t.Helper()

	src, err := os.ReadFile(repotest.Path("scripts", "jobs", featureOf[leader], "stuck"))
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	script := filepath.Join(root, "scripts", "jobs", featureOf[leader], "stuck")

	if err = os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}

	const clock = "\nnow=$(date +%s)\n"
	if n := strings.Count(string(src), clock); n != 1 {
		t.Fatalf("%s/stuck holds the line now=$(date +%%s) %d times, want 1", leader, n)
	}

	pinned := strings.Replace(string(src), clock, fmt.Sprintf("\nnow=%d\n", stuckNow), 1)

	if err = os.WriteFile(script, []byte(pinned), 0o755); err != nil { //nolint:gosec // a temp dir
		t.Fatal(err)
	}

	dbPath := filepath.Join(root, ".run", "patrol.db")

	db, err := storetest.Open(t, &paths.Paths{DB: dbPath})
	if err != nil {
		t.Fatal(err)
	}

	j := &stuckJob{t: t, db: db, script: script, dbPath: dbPath, leader: leader, kind: kind, now: stuckNow}
	j.intake(1)

	return j
}

func (j *stuckJob) exec(query string, args ...any) {
	j.t.Helper()

	if _, err := j.db.ExecContext(j.t.Context(), query, args...); err != nil {
		j.t.Fatalf("%s: %v", query, err)
	}
}

func (j *stuckJob) intake(on int) {
	j.t.Helper()
	j.exec(`INSERT OR REPLACE INTO intake (leader, "on", by, at) VALUES (?, ?, 'test', ?)`, j.leader, on, j.now)
}

// item adds an item of the job's kind in state, run and updated ago seconds back; a part's task takes taskRun.
func (j *stuckJob) item(id int, state, reason, run, taskRun string, ago int64) {
	j.t.Helper()

	var task, repo, branch string

	switch j.kind {
	case "part":
		task, repo, branch = fmt.Sprintf("T-%d", id), "r", fmt.Sprintf("b%d", id)
		j.exec(`INSERT INTO task (key, run) VALUES (?, ?)`, task, taskRun)
	case "review":
		repo = "r"
	}

	j.exec(`INSERT INTO item (id, created, updated, kind, category, origin, task, repo, branch, title, state, waiting_reason, run)
		VALUES (?, ?, ?, ?, '', 'test', ?, ?, ?, ?, ?, ?, ?)`,
		id, j.now-ago, j.now-ago, j.kind, task, repo, branch, fmt.Sprintf("title %d", id), state, reason, run)
}

// step adds a step of item 1, still running when result is empty.
func (j *stuckJob) step(name, result string) {
	j.t.Helper()

	var ended int64
	if result != "" {
		ended = j.now - 5000
	}

	j.exec(`INSERT INTO item_step (item, attempt, step, round, role, started, ended, result) VALUES (?, 1, ?, 1, 'coder', ?, ?, ?)`,
		1, name, j.now-6000, ended, result)
}

// ask adds an open action for the user on item (0: an agent run's), with payload.
func (j *stuckJob) ask(item int, payload string) {
	j.t.Helper()
	j.exec(`INSERT INTO delivery (at, channel, recipient, sender, body, blocks, expects, conversation, transport, kind, item, payload)
		VALUES (?, 'note', 'user', 'steward', '', '{}', 'answer', 'open', 'delivered', 'action', ?, ?)`, j.now, item, payload)
}

// answer closes every open action.
func (j *stuckJob) answer() {
	j.t.Helper()
	j.exec(`UPDATE delivery SET conversation = 'answered' WHERE kind = 'action'`)
}

// run runs the script and returns its exit code and stdout.
func (j *stuckJob) run() (code int, stdout string) {
	j.t.Helper()

	out, err := exec.CommandContext(j.t.Context(), "zsh", j.script).Output()
	if err == nil {
		return 0, string(out)
	}

	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		j.t.Fatal(err)
	}

	return exit.ExitCode(), string(out)
}

func (j *stuckJob) want(code int, out string) {
	j.t.Helper()

	if gotCode, gotOut := j.run(); gotCode != code || gotOut != out {
		j.t.Fatalf("exit %d, stdout %q, want exit %d, stdout %q", gotCode, gotOut, code, out)
	}
}

func TestStuckJobs(t *testing.T) {
	t.Parallel()

	const idle = 7230 // seconds, 120 min

	for _, tc := range []struct{ leader, kind, header string }{
		{"steward", "issue", "Issues in work with no running step:"},
		{"foreman", "part", "Parts in work with no running step:"},
		{"inspector", "review", "Reviews in work with no running step:"},
	} {
		t.Run(tc.leader, func(t *testing.T) {
			t.Parallel()

			wantStuck := tc.header + "\n#1 title 1 - last step code done, idle 120 min\n#2 title 2 - last step no step yet, idle 120 min\n"

			t.Run("not stuck", func(t *testing.T) {
				t.Parallel()

				j := newStuckJob(t, tc.leader, tc.kind)
				j.item(1, "working", "", "", "", idle)
				j.step("code", "")
				j.item(2, "asking", "", "", "", idle)
				j.item(3, "waiting", "dep", "", "", idle)
				j.item(4, "working", "", "stop", "", idle)
				j.item(5, "working", "", "", "", 60)
				j.item(6, "done", "", "", "", idle)
				j.want(0, "")
			})

			t.Run("stuck", func(t *testing.T) {
				t.Parallel()

				j := newStuckJob(t, tc.leader, tc.kind)
				j.item(1, "working", "", "", "", idle)
				j.step("plan", "done")
				j.step("code", "done")
				j.item(2, "working", "", "start", "", idle)
				j.want(1, wantStuck)
			})

			t.Run("slot wait", func(t *testing.T) {
				t.Parallel()

				j := newStuckJob(t, tc.leader, tc.kind)
				j.item(1, "working", "", "", "", idle)
				j.step("code", "blocked")
				j.exec(`INSERT INTO item_slot_wait (item, step) VALUES (1, 'checks')`)
				j.want(0, "")
				j.exec(`DELETE FROM item_slot_wait`)
				j.want(1, tc.header+"\n#1 title 1 - last step code blocked, idle 120 min\n")
			})

			t.Run("intake off", func(t *testing.T) {
				t.Parallel()

				j := newStuckJob(t, tc.leader, tc.kind)
				j.intake(0)
				j.item(1, "working", "", "", "", idle)
				j.item(2, "working", "", "start", "", idle)
				j.step("code", "done")
				j.want(1, tc.header+"\n#2 title 2 - last step no step yet, idle 120 min\n")
			})
		})
	}

	t.Run("part follows its task", func(t *testing.T) {
		t.Parallel()

		j := newStuckJob(t, "foreman", "part")
		j.item(1, "working", "", "", "stop", idle)
		j.item(2, "working", "", "", "start", idle)
		j.want(1, "Parts in work with no running step:\n#2 title 2 - last step no step yet, idle 120 min\n")
	})

	t.Run("part held as not ready", func(t *testing.T) {
		t.Parallel()

		j := newStuckJob(t, "foreman", "part")
		j.item(1, "working", "", "", "", idle)
		j.exec(`INSERT INTO item_decision (item, reason, decided_at) VALUES (1, 'parts are not ready: check unlocked fails', ?)`, j.now)
		j.want(0, "")
		j.exec(`UPDATE item_decision SET reason = 'the step waits for a slot'`)
		j.want(1, "Parts in work with no running step:\n#1 title 1 - last step no step yet, idle 120 min\n")
	})

	t.Run("part ask", func(t *testing.T) {
		t.Parallel()

		const partHeader = "Parts in work with no running step:\n"

		row := func(id int, last string) string {
			return fmt.Sprintf("#%d title %d - last step %s, idle 120 min\n", id, id, last)
		}

		j := newStuckJob(t, "foreman", "part")
		j.item(1, "working", "", "", "", idle)
		j.item(2, "working", "", "", "", idle)
		j.ask(0, `{"bind":"","waits":[1]}`)
		j.want(1, partHeader+row(2, "no step yet"))
		j.step("code", "blocked")
		j.want(1, partHeader+row(2, "no step yet"))
		j.answer()
		j.want(1, partHeader+row(1, "code blocked")+row(2, "no step yet"))

		j.ask(1, `{"bind":""}`)
		j.want(1, partHeader+row(1, "code blocked")+row(2, "no step yet"))
		j.step("plan", "question")
		j.want(1, partHeader+row(1, "plan question")+row(2, "no step yet"))
		j.step("checks", "passed")
		j.want(1, partHeader+row(2, "no step yet"))
		j.answer()
		j.want(1, partHeader+row(1, "checks passed")+row(2, "no step yet"))
	})

	const (
		header = "Issues in work with no running step:\n"
		first  = "#1 title 1 - last step %s, idle 120 min\n"
		second = "#2 title 2 - last step no step yet, idle 120 min\n"
	)

	blocked := header + fmt.Sprintf(first, "code blocked")

	t.Run("ask waits", func(t *testing.T) {
		t.Parallel()

		j := newStuckJob(t, "steward", "issue")
		j.item(1, "working", "", "", "", idle)
		j.step("code", "blocked")
		j.item(2, "working", "", "", "", idle)
		j.ask(0, `{"bind":"","waits":[1]}`)
		j.want(1, header+second)
		j.exec(`UPDATE delivery SET blocks = '{"text":{"markdown":"#2 too"}}'`)
		j.want(1, header+second)
		j.answer()
		j.want(1, blocked+second)
	})

	t.Run("item ask", func(t *testing.T) {
		t.Parallel()

		for _, bind := range []string{"before:checks", "after:groom"} {
			j := newStuckJob(t, "steward", "issue")
			j.item(1, "working", "", "", "", idle)
			j.ask(1, fmt.Sprintf(`{"bind":%q}`, bind))
			j.want(0, "")
			j.step("plan", "done")
			j.want(0, "")
			j.step("mockup", "question")
			j.want(1, header+fmt.Sprintf(first, "mockup question"))
			j.step("code", "blocked")
			j.want(1, blocked)
			j.step("checks", "passed")
			j.want(0, "")
			j.answer()
			j.want(1, header+fmt.Sprintf(first, "checks passed"))
		}

		j := newStuckJob(t, "steward", "issue")
		j.item(1, "working", "", "", "", idle)
		j.ask(1, `{"bind":"after:land"}`)
		j.want(1, header+fmt.Sprintf(first, "no step yet"))
	})

	t.Run("land wait", func(t *testing.T) {
		t.Parallel()

		j := newStuckJob(t, "steward", "issue")
		j.item(1, "working", "", "", "", idle)
		j.step("code", "blocked")
		j.exec(`INSERT INTO item_land_wait (item) VALUES (1)`)
		j.want(0, "")
		j.exec(`UPDATE item_land_wait SET ended = ?`, j.now-60)
		j.want(0, "")
		j.exec(`UPDATE item_land_wait SET ended = ?`, j.now-1860)
		j.want(1, blocked)
	})

	t.Run("no database", func(t *testing.T) {
		t.Parallel()

		j := newStuckJob(t, "steward", "issue")
		if err := os.Remove(j.dbPath); err != nil {
			t.Fatal(err)
		}

		if code, _ := j.run(); code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
	})
}
