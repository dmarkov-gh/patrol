package patrol

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	gitlabfeature "patrol/features/gitlab"
	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/proc"
	"patrol/internal/taskitem"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// issuesClass and tasksClass are the reclaim classes the issues and tasks modules own.
const (
	issuesClass = "issues"
	tasksClass  = "tasks"
)

// cleanPatrol is a disk test patrol whose work dir is inside a git repo, as a task purge needs.
func cleanPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := diskTestPatrol(t)

	_, err := proc.Git(t.Context(), p.paths.Root, "init", "-q")
	noErrT(t, err)

	return p
}

// settledIssue files an issue that closed closedAgo ago, with an item dir.
func settledIssue(t *testing.T, p *Patrol, closedAgo time.Duration) int64 {
	t.Helper()

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "settled"})
	noErrT(t, err)

	closeItem(t, p, id, "done", closedAgo)
	touch(t, filepath.Join(tracker.ItemDir(p.paths.Work, id), "x"), 0)

	return id
}

// review files a review of its own MR; a settled one is done and seen.
func review(t *testing.T, p *Patrol, n int, settled bool) int64 {
	t.Helper()

	id, _, err := p.tracker.UpsertReview(t.Context(), &tracker.MRReview{MR: fmt.Sprintf("https://h/g/svc/-/merge_requests/%d", n),
		Repo: "g/svc", Branch: "x", Title: "MR", Author: "ann", Head: "a1"})
	noErrT(t, err)

	if settled {
		closeItem(t, p, id, "done", 0)
		_, err = p.db.ExecContext(t.Context(), `UPDATE item SET unseen = 0 WHERE id = ?`, id)
		noErrT(t, err)
	}

	touch(t, filepath.Join(tracker.ItemDir(p.paths.Work, id), "x"), 0)

	return id
}

func closeItem(t *testing.T, p *Patrol, id int64, state string, ago time.Duration) {
	t.Helper()

	_, err := p.db.ExecContext(t.Context(), `UPDATE item SET state = ?, closed = ? WHERE id = ?`, state, time.Now().Add(-ago).Unix(), id)
	noErrT(t, err)
}

func itemRows(t *testing.T, p *Patrol, id int64) int {
	t.Helper()

	var n int

	noErrT(t, p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM item WHERE id = ?`, id).Scan(&n))

	return n
}

// task files a card with no Jira issue; an open one holds a Next item.
func task(t *testing.T, p *Patrol, key string, open bool) {
	t.Helper()

	noErrT(t, p.cards.Create(t.Context(), &card.Card{Key: key, Title: "t"}, "## Next\n"))

	if open {
		_, err := p.tasks.AddItem(t.Context(), key, &taskitem.Item{Text: "ship it"})
		noErrT(t, err)
	}
}

// checkFreshKept checks a clean left the unseen review and the fresh failed or cancelled rows.
func checkFreshKept(t *testing.T, p *Patrol, unseen int64) {
	t.Helper()

	if n := itemRows(t, p, unseen); n != 1 {
		t.Errorf("clean left the unseen review with %d rows, want 1", n)
	}

	if n := rows(t, p, `SELECT count(*) FROM delivery WHERE body LIKE 'fresh-%'`); n != 2 {
		t.Errorf("clean left %d fresh failed or cancelled deliveries, want 2", n)
	}

	if n := rows(t, p, `SELECT count(*) FROM mark WHERE name LIKE 'released:%'`) + rows(t, p, `SELECT count(*) FROM mr_event`); n != 2 {
		t.Errorf("clean left %d fresh marks and events, want 2", n)
	}
}

func TestCleanupAllKeepsWork(t *testing.T) {
	t.Parallel()

	p, ctx := cleanPatrol(t), t.Context()

	young := settledIssue(t, p, time.Hour)
	open, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "open"})
	noErrT(t, err)

	settledReview, working := review(t, p, 1, true), review(t, p, 2, false)

	task(t, p, "NOTASK-done", false)
	task(t, p, "NOTASK-open", true)

	unseen := seedFresh(t, p)

	noErrT(t, p.cleanup(ctx, cleanAll))

	checkFreshKept(t, p, unseen)

	for id, want := range map[int64]int{young: 0, settledReview: 0, open: 1, working: 1} {
		if n := itemRows(t, p, id); n != want {
			t.Errorf("item #%d has %d rows, want %d", id, n, want)
		}
	}

	for key, want := range map[string]bool{"NOTASK-done": false, "NOTASK-open": true} {
		if got := exists(filepath.Join(p.paths.Work, "tasks", key, "task.md")); got != want {
			t.Errorf("card %s kept %t, want %t", key, got, want)
		}
	}

	for _, id := range []int64{young, settledReview} {
		if exists(tracker.ItemDir(p.paths.Work, id)) {
			t.Errorf("item dir of #%d stayed", id)
		}
	}

	if !exists(tracker.ItemDir(p.paths.Work, working)) {
		t.Errorf("item dir of the review in work #%d went", working)
	}
}

func TestCleanupClass(t *testing.T) {
	t.Parallel()

	p, ctx := cleanPatrol(t), t.Context()

	issue, rev := settledIssue(t, p, time.Hour), review(t, p, 1, true)

	if err := p.cleanup(ctx, "nope"); !errors.Is(err, errUnknownClass) {
		t.Fatalf("cleanup of an unknown class: %v, want the refusal", err)
	}

	if itemRows(t, p, issue) != 1 || itemRows(t, p, rev) != 1 {
		t.Fatal("an unknown class dropped something")
	}

	noErrT(t, p.cleanup(ctx, issuesClass))

	if n, m := itemRows(t, p, issue), itemRows(t, p, rev); n != 0 || m != 1 {
		t.Errorf("after `cleanup issues` the issue has %d rows and the review %d, want 0 and 1", n, m)
	}
}

func TestCleanupMREvents(t *testing.T) {
	t.Parallel()

	p, ctx := cleanPatrol(t), t.Context()

	old := time.Now().Add(-2 * p.cfg.EventKeep).Unix()
	exec1(t, p, `INSERT INTO mr_event (task_key, text, action, seen_at, at) VALUES ('GONE-1', 'old', 0, ?, ?)`, old, old)
	exec1(t, p, `INSERT INTO mr_event (task_key, text, action, at) VALUES ('GONE-1', 'fresh', 0, ?)`, time.Now().Unix())

	noErrT(t, p.cleanup(ctx, gitlabfeature.ClassMREvents))

	if n, m := rows(t, p, `SELECT count(*) FROM mr_event WHERE text = 'old'`), rows(t, p, `SELECT count(*) FROM mr_event`); n != 0 || m != 1 {
		t.Errorf("after the clean %d old events and %d in all, want 0 and 1", n, m)
	}
}

func TestCleanupJournalsAndVacuums(t *testing.T) {
	t.Parallel()

	p, ctx := cleanPatrol(t), t.Context()

	_, err := p.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2000)
		INSERT INTO mark (name, value, at) SELECT 'm' || i, hex(randomblob(1000)), 0 FROM n`)
	noErrT(t, err)

	_, err = p.db.ExecContext(ctx, `DELETE FROM mark`)
	noErrT(t, err)

	settledIssue(t, p, time.Hour)

	size := func() (free, bytes int64) {
		noErrT(t, p.db.QueryRowContext(ctx, `SELECT (SELECT freelist_count FROM pragma_freelist_count),
			(SELECT page_count * page_size FROM pragma_page_count, pragma_page_size)`).Scan(&free, &bytes))

		return free, bytes
	}

	freeBefore, before := size()
	if freeBefore == 0 {
		t.Fatal("the fixture left no free pages")
	}

	noErrT(t, p.cleanup(ctx, cleanAll))

	if free, after := size(); free != 0 || after >= before {
		t.Errorf("after the clean: %d free pages and %d bytes, want 0 and fewer than %d", free, after, before)
	}

	var (
		actor, payload string
		kinds          int
	)

	noErrT(t, p.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind = ?`, dashboard.EventStoreCleaned).Scan(&kinds))
	noErrT(t, p.db.QueryRowContext(ctx, `SELECT actor, payload FROM event WHERE kind = ?`, dashboard.EventStoreCleaned).Scan(&actor, &payload))

	var got struct {
		Classes []web.CleanupClass `json:"classes"`
	}

	noErrT(t, json.Unmarshal([]byte(payload), &got))

	issues := -1

	for _, c := range got.Classes {
		if c.Class == issuesClass {
			issues = c.Count
		}
	}

	if kinds != 1 || actor != userName || issues != 1 || len(got.Classes) != len(p.cleanupRows()) {
		t.Errorf("journal: %d events by %s, %d issues and %d classes in %s", kinds, actor, issues, len(got.Classes), payload)
	}
}

func TestPruneJobsKeepAge(t *testing.T) {
	t.Parallel()

	p, ctx := cleanPatrol(t), t.Context()

	young, old := settledIssue(t, p, time.Hour), settledIssue(t, p, 2*p.cfg.IssueKeep)

	noErrT(t, p.dropFeature(ctx, "issues"))

	if itemRows(t, p, young) != 1 || itemRows(t, p, old) != 0 {
		t.Errorf("after the prune the young issue has %d rows and the old %d, want 1 and 0", itemRows(t, p, young), itemRows(t, p, old))
	}
}

func TestDiskJobFillsCleanup(t *testing.T) {
	t.Parallel()

	p, ctx := cleanPatrol(t), t.Context()

	settledIssue(t, p, time.Hour)

	sample, _ := p.modules().Job("disk")
	noErrT(t, sample.Run(ctx))

	counted := func() map[string]web.CleanupClass {
		rows := map[string]web.CleanupClass{}

		p.board.View(func(n *dashboard.Board) {
			for _, c := range n.Cleanup {
				rows[c.Class] = c
			}
		})

		return rows
	}

	rows := counted()
	if len(rows) != len(p.cleanupRows()) || rows[issuesClass].Count != 1 || !rows[issuesClass].Settled || !rows[tasksClass].OnRequest {
		t.Fatalf("board rows %+v, want a row per class with the settled issue counted", rows)
	}

	settledIssue(t, p, time.Hour)
	p.board.Update(func(*dashboard.Board) {})

	if n := counted()[issuesClass].Count; n != 1 {
		t.Errorf("a board build counted %d issues, want the Disk job's 1", n)
	}

	noErrT(t, p.cleanup(ctx, issuesClass))

	if n := counted()[issuesClass].Count; n != 0 {
		t.Errorf("after the clean the panel counts %d issues, want 0", n)
	}
}
