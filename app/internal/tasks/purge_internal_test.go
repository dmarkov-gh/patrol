package tasks

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/rollouts"
	"patrol/internal/store/storetest"
	"patrol/internal/taskitem"
)

func sh(t *testing.T, dir, script string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "sh", "-ec", script)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	cmd.Env = append(cmd.Env, proc.Unsigned()...)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %s", script, out)
	}
}

// A branch without an MR stays while it holds commits the default branch lacks, locally or on origin.
func TestPurgeRowWithoutMR(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git branch merged && git push -q origin merged
git checkout -q -b local && echo l > l && git add l && git commit -q -m local && git checkout -q main
git checkout -q -b pushed && echo p > p && git add p && git commit -q -m pushed && git push -q origin pushed && git checkout -q main && git branch -q -D pushed
git checkout -q -b rebased && echo a > a && git add a && git commit -q -m rebased && git push -q origin rebased
git checkout -q main && git commit -q --allow-empty -m other && git cherry-pick rebased >/dev/null && git push -q origin main`)

	tk := &Tasks{paths: &paths.Paths{Repos: filepath.Join(dir, "repos")}}

	for branch, kept := range map[string]bool{"merged": false, "local": true, "pushed": true, "--upload-pack=x": true} {
		r, why := tk.purgeRow(t.Context(), &card.Row{Repo: "x", Branch: branch}, false)
		if (why != "") != kept {
			t.Errorf("%s: why %q", branch, why)
		}

		if branch == "merged" && (!r.local || !r.remote) {
			t.Errorf("merged: local %v remote %v", r.local, r.remote)
		}
	}

	bitbucket := card.Row{Repo: "x", Branch: "rebased", URL: "https://stash.example/projects/P/repos/x/pull-requests/1"}
	if _, why := tk.purgeRow(t.Context(), &bitbucket, false); why != "" {
		t.Errorf("rebased: why %q", why)
	}

	if _, why := tk.purgeRow(t.Context(), &card.Row{Repo: "../x", Branch: "merged"}, false); !strings.Contains(why, "bad repo") {
		t.Errorf("escape: %q", why)
	}
}

// A branch squash-merged as one commit has no patch-equivalent per commit, yet purges.
func TestPurgeRowSquashedWithoutMR(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git checkout -q -b squashed && echo a > a && git add a && git commit -q -m a1 && echo b > a && git commit -q -am a2 && git push -q origin squashed
git checkout -q main && git merge -q --squash squashed && git commit -q -m squash && git push -q origin main && git fetch -q`)

	tk := &Tasks{paths: &paths.Paths{Repos: filepath.Join(dir, "repos")}}

	r, why := tk.purgeRow(t.Context(), &card.Row{Repo: "x", Branch: "squashed"}, false)
	if why != "" || !r.local || !r.remote {
		t.Errorf("why %q local %v remote %v", why, r.local, r.remote)
	}
}

// A branch HEAD of the main checkout stays, with that checkout named, until the checkout moves off it.
func TestPurgeRowKeepsBranchCheckedOutElsewhere(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git branch merged && git push -q origin merged && git checkout -q merged`)

	tk := &Tasks{paths: &paths.Paths{Repos: filepath.Join(dir, "repos")}}
	row := card.Row{Repo: "x", Branch: "merged"}

	if _, why := tk.purgeRow(t.Context(), &row, false); !strings.Contains(why, "is checked out at ") {
		t.Errorf("why %q", why)
	}

	sh(t, filepath.Join(dir, "repos", "x"), "git checkout -q main")

	if _, why := tk.purgeRow(t.Context(), &row, false); why != "" {
		t.Errorf("after the checkout moved: why %q", why)
	}
}

// Prune removes the leftover's worktree but not a branch another checkout stands on, and not on a failed check.
func TestPruneKeepsBranchCheckedOutElsewhere(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q -b main x
cd x && git commit -q --allow-empty -m base && git branch feat && git worktree add -q -b other .claude/worktrees/feat main && git checkout -q feat`)

	R := filepath.Join(dir, "x")
	pr := purgeRow{Branch: "feat", R: R, W: filepath.Join(R, ".claude", "worktrees", "feat"), local: true}

	gone, err := removeCheckout(t.Context(), &pr)
	if !gone || err == nil || !strings.Contains(err.Error(), "branch feat is checked out at ") {
		t.Fatalf("gone %v err %v", gone, err)
	}

	if _, serr := os.Stat(pr.W); serr == nil {
		t.Error("worktree kept")
	}

	sh(t, R, "git rev-parse --verify refs/heads/feat")

	bad := purgeRow{Branch: "feat", R: dir, W: filepath.Join(dir, "none"), local: true}
	if gone, err := removeCheckout(t.Context(), &bad); gone || err == nil {
		t.Errorf("failed check: gone %v err %v", gone, err)
	}

	sh(t, R, "git rev-parse --verify refs/heads/feat")
}

// A squash-merged branch is absorbed once origin/HEAD has its changes; one with more work is not.
func TestAbsorbed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git x 2>/dev/null
cd x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git checkout -q -b squashed && echo a > a && git add a && git commit -q -m a1 && echo b > a && git commit -q -am a2
git checkout -q -b more && echo c > c && git add c && git commit -q -m more
git checkout -q main && git merge -q --squash squashed && git commit -q -m squash && git commit -q --allow-empty -m later && git push -q origin main`)

	R := filepath.Join(dir, "x")
	for ref, want := range map[string]bool{"squashed": true, "more": false, "nope": false} {
		if got := Absorbed(t.Context(), R, "refs/heads/"+ref); got != want {
			t.Errorf("%s: absorbed %v", ref, got)
		}
	}
}

// A rollout item does not block a purge while the rollout it names runs, the rollout does; the item of a stopped one does.
func TestPurgeIgnoresTrackedRollout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	key := "NOTASK-x"
	sh(t, dir, "mkdir -p work/"+key+" && touch work/"+key+"/task.md")

	ctx, now := t.Context(), time.Unix(1000, 0)
	tk := &Tasks{paths: &paths.Paths{Work: filepath.Join(dir, "work")}, db: db}

	items := taskitem.New(db)
	for _, env := range []string{"prod", "stage"} {
		_, err = items.Add(ctx, &taskitem.Item{Task: key, Kind: taskitem.KindRollout, Env: env, Service: "pictures", Text: "logs"})
		if err != nil {
			t.Fatal(err)
		}
	}

	d := rollouts.Deploy{Repo: "gitlab/x/pictures", Service: "pictures", Env: "prod", Ref: "v1", SHA: "a"}
	if _, err = rollouts.NewRepository(db).Open(ctx, &d, []rollouts.MR{{Key: key, URL: "u"}}, now); err != nil {
		t.Fatal(err)
	}

	why, _, err := tk.purgeCheck(ctx, key, &card.Card{Key: key}, false)
	if err != nil {
		t.Fatal(err)
	}

	if len(why) != 2 || !strings.Contains(why[0], "Next item #2, tick or drop it: rollout: stage pictures — logs") ||
		!strings.Contains(why[1], "rollout #101 prod pictures deploying") {
		t.Fatalf("why %q", why)
	}

	if err = items.Close(ctx, key, 2, taskitem.StateDropped, taskitem.ByUser, ""); err != nil {
		t.Fatal(err)
	}

	why, _, err = tk.purgeCheck(ctx, key, &card.Card{Key: key}, false)
	if err != nil || len(why) != 1 || !strings.Contains(why[0], "rollout #101") {
		t.Fatalf("after the drop: why %q, %v", why, err)
	}

	if err = rollouts.NewRepository(db).Stall(ctx, 101, rollouts.Error, "the deploy job failed", now, true); err != nil {
		t.Fatal(err)
	}

	why, _, err = tk.purgeCheck(ctx, key, &card.Card{Key: key}, false)
	if err != nil || !slices.ContainsFunc(why, func(w string) bool { return strings.HasPrefix(w, "Next item #1,") }) {
		t.Fatalf("after the stop: why %q, %v", why, err)
	}
}

// An open Jira issue does not block a release, an open Next item does.
//
//nolint:paralleltest // one scenario, step by step
func TestReleaseBlockersSkipsJira(t *testing.T) {
	tk, _ := setupJira(t, map[string]string{"DEMO-1": "In Progress"})
	ctx := t.Context()

	if err := tk.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "In Progress"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-1', 'In Progress', 's', 1)`); err != nil {
		t.Fatal(err)
	}

	why, err := tk.ReleaseBlockers(ctx, "DEMO-1")
	if err != nil || len(why) != 0 {
		t.Fatalf("why %q, %v", why, err)
	}

	id, err := tk.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "ship it"})
	if err != nil {
		t.Fatal(err)
	}

	why, err = tk.ReleaseBlockers(ctx, "DEMO-1")
	if err != nil || len(why) != 1 || !strings.Contains(why[0], "Next item #1, tick or drop it: ship it") {
		t.Fatalf("why %q, %v", why, err)
	}

	if err = tk.CloseItem(ctx, "DEMO-1", id, taskitem.StateDone, taskitem.ByPlanner, ""); err != nil {
		t.Fatal(err)
	}

	why, err = tk.ReleaseBlockers(ctx, "DEMO-1")
	if err != nil || len(why) != 0 {
		t.Fatalf("after the close: why %q, %v", why, err)
	}

	text, _ := os.ReadFile(tk.cardPath("DEMO-1"))
	if !strings.Contains(string(text), "- [x] ship it (#1)\n") {
		t.Errorf("card\n%s", text)
	}
}

// forgetTasks is a Tasks whose card DEMO-1 has one row x/DEMO-1-a in state, holding a commit main lacks.
func forgetTasks(t *testing.T, state string, withWorktree bool) *Tasks {
	t.Helper()

	tk, _ := setupJira(t, map[string]string{"DEMO-1": "In Progress"})
	dir := filepath.Dir(tk.paths.Work)

	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	sh(t, dir, `git init -q _work && git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main`)

	if withWorktree {
		sh(t, filepath.Join(dir, "repos", "x"), `git worktree add -q -b DEMO-1-a .claude/worktrees/DEMO-1-a
cd .claude/worktrees/DEMO-1-a && echo a > a && git add a && git commit -q -m work`)
	} else {
		sh(t, filepath.Join(dir, "repos", "x"), `git checkout -q -b DEMO-1-a && echo a > a && git add a && git commit -q -m work && git checkout -q main`)
	}

	c := card.Card{Key: "DEMO-1", Title: "t", Status: "In Progress"}
	row := card.Row{Repo: "x", Branch: "DEMO-1-a", State: state}

	if state == card.Open {
		c.Worktrees = []card.Row{row}
	} else {
		c.Done = []card.Row{row}
	}

	if err := tk.cards.Create(t.Context(), &c, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	return tk
}

//nolint:paralleltest // forgetTasks sets the environment
func TestReleaseBlockersNamesForgetForClosedRow(t *testing.T) {
	tk := forgetTasks(t, card.Closed, false)

	why, err := tk.ReleaseBlockers(t.Context(), "DEMO-1")
	if err != nil || len(why) != 1 {
		t.Fatalf("why %q, %v", why, err)
	}

	want := "scripts/patrol worktree forget DEMO-1 x DEMO-1-a"
	if !strings.Contains(why[0], "has commits the default branch lacks") || !strings.HasSuffix(why[0], want) ||
		!strings.Contains(why[0], "run from the patrol root: ") {
		t.Errorf("why %q", why[0])
	}
}

//nolint:paralleltest // forgetTasks sets the environment
func TestReleaseBlockersForgetAddsWorktreeFlag(t *testing.T) {
	tk := forgetTasks(t, card.Closed, true)

	why, err := tk.ReleaseBlockers(t.Context(), "DEMO-1")
	if err != nil || len(why) != 1 {
		t.Fatalf("why %q, %v", why, err)
	}

	if !strings.Contains(why[0], "scripts/patrol worktree forget DEMO-1 x DEMO-1-a --worktree") || !strings.Contains(why[0], "--discard") {
		t.Errorf("why %q", why[0])
	}
}

//nolint:paralleltest // forgetTasks sets the environment
func TestReleaseBlockersOpenRowNoForget(t *testing.T) {
	tk := forgetTasks(t, card.Open, false)

	why, err := tk.ReleaseBlockers(t.Context(), "DEMO-1")
	if err != nil || len(why) != 1 {
		t.Fatalf("why %q, %v", why, err)
	}

	if !strings.Contains(why[0], "has commits the default branch lacks") || strings.Contains(why[0], "forget") {
		t.Errorf("why %q", why[0])
	}
}

//nolint:paralleltest // forgetTasks sets the environment
func TestReleaseBlockersClearAfterForget(t *testing.T) {
	tk := forgetTasks(t, card.Closed, false)
	ctx := t.Context()

	if err := tk.ForgetRow(ctx, "DEMO-1", "x", "DEMO-1-a"); err != nil {
		t.Fatal(err)
	}

	why, err := tk.ReleaseBlockers(ctx, "DEMO-1")
	if err != nil || len(why) != 0 {
		t.Fatalf("why %q, %v", why, err)
	}
}

// A purge kept only by the cached open issue matches ErrJiraOpen; one kept for another reason too does not.
func TestPurgeJiraOpenOnly(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{"DEMO-1": "In Progress"})
	ctx := t.Context()

	if err := tk.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "Done"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-1', 'In Progress', 's', 1)`); err != nil {
		t.Fatal(err)
	}

	err := tk.Purge(ctx, "DEMO-1", false, false)
	if !errors.Is(err, ErrKept) || !errors.Is(err, ErrJiraOpen) {
		t.Fatalf("jira only: %v", err)
	}

	if _, err = tk.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "ship it"}); err != nil {
		t.Fatal(err)
	}

	err = tk.Purge(ctx, "DEMO-1", false, false)
	if !errors.Is(err, ErrKept) || errors.Is(err, ErrJiraOpen) {
		t.Fatalf("jira and item: %v", err)
	}
}

// Only a task with neither a card nor a row is gone; a failed read is not.
func TestPurgeUnknownTaskIsGone(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{})
	ctx := t.Context()

	err := tk.Purge(ctx, "DEMO-1", false, false)
	if !errors.Is(err, ErrGone) || !errors.Is(err, ErrNoCard) || err.Error() != "no card for DEMO-1" {
		t.Errorf("no row: %v", err)
	}

	if _, err = tk.db.ExecContext(ctx, `INSERT INTO task (key, card) VALUES ('DEMO-2', 0)`); err != nil {
		t.Fatal(err)
	}

	if err = tk.Purge(ctx, "DEMO-2", false, false); errors.Is(err, ErrGone) || !errors.Is(err, ErrNoCard) {
		t.Errorf("row without a card: %v", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	if err = tk.Purge(cancelled, "DEMO-1", false, false); errors.Is(err, ErrGone) || !errors.Is(err, ErrNoCard) {
		t.Errorf("failed read: %v", err)
	}
}

// Release marks the cached issue closed so the purge that follows does not wait for a Jira search.
func TestReleaseClosesCachedIssue(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{"DEMO-1": "Done"})
	ctx := t.Context()

	if err := tk.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "In Progress"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-1', 'In Progress', 's', 1)`); err != nil {
		t.Fatal(err)
	}

	if err := tk.Release(ctx, "DEMO-1"); err != nil {
		t.Fatalf("release: %v", err)
	}

	var status string

	var open bool

	err := tk.db.QueryRowContext(ctx, `SELECT status, open FROM jira_issue WHERE key = 'DEMO-1'`).Scan(&status, &open)
	if err != nil || open || status != "Done" {
		t.Fatalf("cached row %q open %v, %v", status, open, err)
	}
}

// A purge closes the open session deliveries to the task and its research chat, and no one else's.
func TestPurgeClosesSessionDeliveries(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{"DEMO-1": "Done"})
	ctx := t.Context()

	if err := tk.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "Done"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-1', 'Done', 's', 0)`); err != nil {
		t.Fatal(err)
	}

	sh(t, tk.paths.Work, "git init -q -b main && git add -A && git commit -q -m card")

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport) VALUES
		(1, 1, 'session', 'DEMO-1', 'user', 'm', 'queued'),
		(2, 1, 'session', 'chat-DEMO-1', 'user', 'm', 'delivered'),
		(3, 1, 'session', 'DEMO-2', 'user', 'm', 'queued')`); err != nil {
		t.Fatal(err)
	}

	if err := tk.Purge(ctx, "DEMO-1", false, false); err != nil {
		t.Fatalf("purge: %v", err)
	}

	if out, err := tk.workGit(ctx, "status", "--porcelain"); err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("_work after purge: %q, %v; want clean", out, err)
	}

	for id, want := range map[int]string{1: "read task purged patrol", 2: "read task purged patrol", 3: "queued  "} {
		var got string

		err := tk.db.QueryRowContext(ctx, `SELECT transport||' '||reason||' '||closed_by FROM delivery WHERE id = ?`, id).Scan(&got)
		if err != nil || got != want {
			t.Errorf("delivery %d: %q, %v; want %q", id, got, err, want)
		}
	}
}

// TestPurgeCancelsTaskSubscriptions: forget cancels the task's open subscriptions and leaves another task's.
func TestPurgeCancelsTaskSubscriptions(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{"DEMO-1": "Done"})
	ctx := t.Context()

	for _, task := range []string{"DEMO-1", "DEMO-2"} {
		if _, err := bus.SubscribeOn(ctx, tk.db, &bus.Subscription{Subscriber: "steward", Kind: "item.state", Task: task, Text: "x"}, 5); err != nil {
			t.Fatal(err)
		}
	}

	if err := tk.forget(ctx, "DEMO-1"); err != nil {
		t.Fatalf("forget: %v", err)
	}

	for task, want := range map[string]string{"DEMO-1": "cancelled task purged", "DEMO-2": "open "} {
		var got string

		err := tk.db.QueryRowContext(ctx, `SELECT state||' '||reason FROM subscription WHERE task = ?`, task).Scan(&got)
		if err != nil || got != want {
			t.Errorf("subscription of %s: %q, %v; want %q", task, got, err, want)
		}
	}
}

// purgeableFixture files DEMO-1, done with a merged worktree row; DEMO-2, its Jira open; DEMO-3, done with an open Next item.
func purgeableFixture(t *testing.T, tk *Tasks) {
	t.Helper()

	ctx := t.Context()

	if err := os.MkdirAll(filepath.Join(tk.paths.Repos, "x", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	for key, open := range map[string]int{"DEMO-1": 0, "DEMO-2": 1, "DEMO-3": 0} {
		c := &card.Card{Key: key, Title: "t", Status: "Done"}
		if key == "DEMO-1" {
			c.Worktrees = []card.Row{{Repo: "x", Branch: "DEMO-1-api", State: card.Merged}}
		}

		if err := tk.cards.Create(ctx, c, "## Next\n"); err != nil {
			t.Fatal(err)
		}

		if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES (?, 'Done', 's', ?)`, key, open); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := tk.AddItem(ctx, "DEMO-3", &taskitem.Item{Text: "ship it"}); err != nil {
		t.Fatal(err)
	}
}

// Purgeable lists a done task nothing keeps, with its card dir, and not one with Jira open or an open Next item.
func TestPurgeable(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{})
	ctx := t.Context()

	purgeableFixture(t, tk)

	got, err := tk.Purgeable(ctx)
	if err != nil {
		t.Fatal(err)
	}

	worktree := filepath.Join(tk.paths.Repos, "x", ".claude", "worktrees", "DEMO-1-api")
	want := []Purgeable{{Key: "DEMO-1", Paths: []string{filepath.Join(tk.paths.Work, "tasks", "DEMO-1"), worktree}}}

	if !slices.EqualFunc(got, want, func(a, b Purgeable) bool { return a.Key == b.Key && slices.Equal(a.Paths, b.Paths) }) {
		t.Fatalf("purgeable %+v, want %+v: the card dir and the worktree", got, want)
	}

	if _, serr := os.Stat(filepath.Join(tk.paths.Work, "tasks", "DEMO-1")); serr != nil {
		t.Errorf("listing removed the card dir: %v", serr)
	}
}

// A durable file that links into the task dir blocks a purge; a key that only shares a prefix does not.
func TestPurgeKeepsLinkedNotes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	key := "NOTASK-x"
	sh(t, dir, "mkdir -p work/"+key+" work/tasks/research/c work/tasks/research/d work/tasks/epics/E && printf '## Next\n' > work/"+key+"/task.md"+
		" && echo '../../"+key+"/task.md' > work/tasks/epics/E/epic.md && echo 'see "+key+"/notes-a.md' > work/tasks/research/c/report.md && echo 'see "+key+"y/notes.md' > work/tasks/research/d/report.md")

	tk := &Tasks{paths: &paths.Paths{Work: filepath.Join(dir, "work")}, db: db}

	why, _, err := tk.purgeCheck(t.Context(), key, &card.Card{Key: key}, false)
	if err != nil {
		t.Fatal(err)
	}

	if len(why) != 1 || !strings.Contains(why[0], "tasks/research/c/report.md") {
		t.Fatalf("why %q", why)
	}
}

func sweepFixture(t *testing.T, dir string) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	sh(t, dir, `mkdir -p work/tasks/research work/tasks/NOTASK-old work/tasks/NOTASK-ended work/tasks/NOTASK-file work/tasks/NOTASK-fresh work/tasks/NOTASK-live work/tasks/NOTASK-tracked
touch work/tasks/NOTASK-file/x work/tasks/NOTASK-tracked/x
cd work && git init -q && git add tasks/NOTASK-tracked/x && git commit -qm t && rm tasks/NOTASK-tracked/x`)

	now := time.Now()
	for _, k := range []string{"research", "NOTASK-old", "NOTASK-ended", "NOTASK-file", "NOTASK-live", "NOTASK-tracked"} {
		if err = os.Chtimes(filepath.Join(dir, "work", "tasks", k), now, now.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	for _, q := range []string{
		`INSERT INTO session (name, kind, task_key, state, started_at) VALUES ('NOTASK-ended', 'planner', 'NOTASK-ended', 'ended', 1)`,
		`INSERT INTO session (name, kind, task_key, state, started_at) VALUES ('NOTASK-live:r', 'step', 'NOTASK-live', 'running', 1)`,
		`INSERT INTO event (task, at, kind, actor, text) VALUES ('NOTASK-ended', 1, 'x', '', 'y')`,
		`INSERT INTO task (key) VALUES ('NOTASK-ended')`,
		`INSERT INTO task (key) VALUES ('NOTASK-tracked')`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func checkSwept(t *testing.T, dir string, db *sql.DB) {
	t.Helper()

	ctx := t.Context()

	for k, want := range map[string]bool{"NOTASK-old": false, "NOTASK-ended": false, "NOTASK-file": true, "NOTASK-tracked": true, "NOTASK-fresh": true, "NOTASK-live": true, "research": true} {
		if _, serr := os.Stat(filepath.Join(dir, "work", "tasks", k)); (serr == nil) != want {
			t.Errorf("%s kept %v", k, serr == nil)
		}
	}

	for _, q := range []string{
		`SELECT count(*) FROM session WHERE task_key = 'NOTASK-ended'`,
		`SELECT count(*) FROM task WHERE key = 'NOTASK-ended'`,
		`SELECT count(*) FROM event WHERE task = 'NOTASK-ended'`,
		`SELECT count(*) FROM debrief`,
	} {
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d, %v", q, n, err)
		}
	}

	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task WHERE key = 'NOTASK-tracked'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("tracked task row %d, %v", n, err)
	}
}

// An empty task dir a day old, with no live session or worktree, goes with its rows; every other dir stays.
func TestSweepEmpty(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := sweepFixture(t, dir)

	tk := &Tasks{paths: &paths.Paths{Work: filepath.Join(dir, "work")}, db: db, now: time.Now}

	swept, err := tk.SweepEmpty(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(swept)

	if !slices.Equal(swept, []string{"NOTASK-ended", "NOTASK-old"}) {
		t.Fatalf("swept %q", swept)
	}

	checkSwept(t, dir, db)
}

func TestEmptyDirs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := sweepFixture(t, dir)

	tk := &Tasks{paths: &paths.Paths{Work: filepath.Join(dir, "work")}, db: db, now: time.Now}

	keys, err := tk.EmptyDirs(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(keys)

	if !slices.Equal(keys, []string{"NOTASK-ended", "NOTASK-old"}) {
		t.Fatalf("listed %q, want what SweepEmpty drops", keys)
	}

	for _, k := range keys {
		if _, serr := os.Stat(filepath.Join(dir, "work", "tasks", k)); serr != nil {
			t.Errorf("listing removed %s", k)
		}
	}
}

func TestEnsureCardDirRefreshesMtime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cardDir := filepath.Join(dir, "tasks", "NOTASK-x")

	if err := os.MkdirAll(cardDir, 0o755); err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(cardDir, old, old); err != nil {
		t.Fatal(err)
	}

	tk := &Tasks{paths: &paths.Paths{Work: dir}, now: time.Now}
	if err := tk.ensureCardDir("NOTASK-x"); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(cardDir)
	if err != nil || time.Since(info.ModTime()) > time.Hour {
		t.Fatalf("mtime %v, %v", info.ModTime(), err)
	}
}

func TestEmptyKeepIsConfigured(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := sweepFixture(t, dir)

	tk := &Tasks{paths: &paths.Paths{Work: filepath.Join(dir, "work")}, db: db, now: time.Now}
	tk.SetTimes(1000*time.Hour, 0)

	keys, err := tk.EmptyDirs(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(keys) != 0 {
		t.Errorf("listed %q with a keep of 1000h, want none of the fixture's dirs", keys)
	}
}
