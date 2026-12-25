package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/checkout"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasktracker"
)

// remove deletes the card dir, the epic links and the task's rows, and commits that in _work.
func (t *Tasks) remove(ctx context.Context, key, message string, epics []string) error {
	files := slices.Clone(epics)

	dir := filepath.Join(t.paths.Cards(), key)

	rel, err := filepath.Rel(t.paths.Work, dir)
	if err != nil {
		return fmt.Errorf("card path: %w", err)
	}

	tracked, err := t.workGit(ctx, "ls-files", argsEnd, rel)
	if err != nil {
		return err
	}

	if strings.TrimSpace(tracked) != "" {
		files = append(files, rel)
	}

	err = os.RemoveAll(dir)
	if err != nil {
		return fmt.Errorf("remove card: %w", err)
	}

	if len(files) > 0 {
		if _, werr := t.workGit(ctx, append([]string{gitAdd, flagAll, argsEnd}, files...)...); werr != nil {
			return werr
		}

		// A card whose commit failed earlier leaves nothing to commit once its files are gone.
		if _, werr := t.workGit(ctx, append([]string{"diff", "--cached", "--quiet", argsEnd}, files...)...); werr != nil {
			if _, werr := t.workGit(ctx, append([]string{gitCommit, flagQuiet, flagMessage, message, argsEnd}, files...)...); werr != nil {
				return werr
			}
		}
	}

	err = t.keepDebrief(ctx, key)
	if err != nil {
		return err
	}

	err = t.forget(ctx, key)
	if err != nil {
		return err
	}

	return t.Log(ctx, key, "purge", message)
}

// forget deletes the task's db rows.
func (t *Tasks) forget(ctx context.Context, key string) error {
	if err := t.partStore().DropParts(ctx, key, "", ""); err != nil {
		return fmt.Errorf("forget %s: %w", key, err)
	}

	for _, q := range []string{
		`DELETE FROM session WHERE task_key = ? AND kind IN ('planner', 'step', 'chat')`, `DELETE FROM task WHERE key = ?`,
		`DELETE FROM event WHERE task = ?`, `DELETE FROM task_item WHERE task_key = ?`,
		`DELETE FROM mark WHERE name LIKE '%:' || ?1 OR name LIKE '%:' || ?1 || ':%'`} {
		if _, err := t.db.ExecContext(ctx, q, key); err != nil {
			return fmt.Errorf("forget %s: %w", key, err)
		}
	}

	if _, err := bus.CancelAbout(ctx, t.db, bus.Topic{Task: key}, bus.ReasonTaskPurged, t.now().Unix()); err != nil {
		return fmt.Errorf("forget %s: %w", key, err)
	}

	if err := bus.DeleteOfTask(ctx, t.db, key); err != nil {
		return fmt.Errorf("forget %s: %w", key, err)
	}

	return nil
}

// keepDebrief saves the journal the purge deletes for the steward; its conversation lines name the transcripts.
func (t *Tasks) keepDebrief(ctx context.Context, key string) error {
	events, err := t.Journal(ctx, key, math.MaxInt32)
	if err != nil || len(events) == 0 {
		return err
	}

	var b strings.Builder
	for _, e := range events {
		fmt.Fprintf(&b, "%s %s %s\n", time.Unix(e.At, 0).Format("01-02 15:04"), e.Kind, e.Text)
	}

	_, err = t.db.ExecContext(ctx, `INSERT OR REPLACE INTO debrief (task_key, at, journal) VALUES (?, ?, ?)`, key, t.now().Unix(), b.String())
	if err != nil {
		return fmt.Errorf("debrief %s: %w", key, err)
	}

	return nil
}

const doneDebriefs = `FROM debrief WHERE done_at > 0 AND done_at < ?`

// StaleDebriefs counts the debriefs the steward finished before the unix time, which PruneDebriefs drops.
func StaleDebriefs(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	var n int64

	if err := db.QueryRowContext(ctx, `SELECT count(*) `+doneDebriefs, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count debriefs: %w", err)
	}

	return n, nil
}

// PruneDebriefs drops the debriefs the steward finished before the unix time and returns how many.
func PruneDebriefs(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE `+doneDebriefs, before)
	if err != nil {
		return 0, fmt.Errorf("prune debriefs: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune debriefs: %w", err)
	}

	return n, nil
}

type purgeRow struct {
	card.Row

	R, W          string
	local, remote bool
	lostLocal     string // unmerged shas of the local branch
}

// Purge deletes a finished task's sessions, worktrees, branches, card and epic link; it changes nothing unless Jira is
// done, no Next item is open, every rollout is done, worktrees are clean and every pushed branch's MR is merged or
// closed, or, with keepMR, still open and left to the forge.
func (t *Tasks) Purge(ctx context.Context, key string, keepMR, refresh bool) error {
	c, _, err := t.cardOf(ctx, key)
	if err != nil {
		return t.unread(ctx, key, err)
	}

	refreshErr := t.refreshForPurge(ctx, key, refresh)

	why, rows, err := t.purgeCheck(ctx, key, &c, keepMR)
	if err != nil {
		return err
	}

	onlyJira := len(why) == 1 && why[0] == jiraOpen

	if refreshErr != nil {
		noteRefresh(why, refreshErr)
	}

	if len(why) > 0 {
		kept := fmt.Errorf("%s %w:\n  %s", key, ErrKept, strings.Join(why, "\n  "))
		if onlyJira {
			return jiraKeptError{kept}
		}

		return kept
	}

	err = proposal.New(t.db).Drop(ctx, proposal.Filter{Task: key}, "the task was purged")
	if err != nil {
		return err
	}

	_, err = bus.CloseTo(ctx, t.db, bus.ChannelSession, []string{key, "chat-" + key}, bus.ReasonTaskPurged, "patrol",
		t.now().Unix())
	if err != nil {
		return fmt.Errorf("close deliveries %s: %w", key, err)
	}

	return t.purgeDelete(ctx, key, rows)
}

// Purgeable is a task Purge(key, false, false) would delete, with the paths of its card dir and worktrees.
type Purgeable struct {
	Key   string
	Paths []string
}

// Purgeable lists the tasks purge would delete, without a Jira refresh; a task whose check fails is left out, its error joined.
func (t *Tasks) Purgeable(ctx context.Context) ([]Purgeable, error) {
	keys, err := t.queryStrings(ctx, `SELECT key FROM task ORDER BY key`)
	if err != nil {
		return nil, err
	}

	var (
		out  []Purgeable
		errs []error
	)

	for _, key := range keys {
		c, rerr := t.cards.Read(ctx, key)
		if rerr != nil || !card.IsNoTask(key) && !t.jiraDone(ctx, key) {
			continue
		}

		why, rows, cerr := t.purgeCheck(ctx, key, &c, false)
		if cerr != nil {
			errs = append(errs, cerr)

			continue
		}

		if len(why) > 0 {
			continue
		}

		p := Purgeable{Key: key, Paths: []string{filepath.Join(t.paths.Cards(), key)}}
		for i := range rows {
			p.Paths = append(p.Paths, rows[i].W)
		}

		out = append(out, p)
	}

	return out, errors.Join(errs...)
}

// cardOf is the card purge and release work on; a led epic without one gets an empty card and carded false.
func (t *Tasks) cardOf(ctx context.Context, key string) (c card.Card, carded bool, err error) {
	c, err = t.cards.Read(ctx, key)
	if errors.Is(err, card.ErrNoCard) && t.IsLedEpic(key) {
		return card.Card{Key: key}, false, nil
	}

	return c, err == nil, err
}

// openChildren are the purge blockers of a led epic: its open child keys, or the failed Jira read.
func (t *Tasks) openChildren(ctx context.Context, epic string) []string {
	e, err := tasktracker.ReadEpic(ctx, t.taskTracker, epic)
	if err != nil {
		return []string{"cannot read the epic's tasks: " + strings.Join(strings.Fields(err.Error()), " ")}
	}

	st := t.cards.Tracker().Statuses
	if e.Foreign && st.IsDone(e.Status) {
		return nil
	}

	var open []string

	for i := range e.Children {
		if !st.IsDone(e.Children[i].Status) {
			open = append(open, e.Children[i].Key)
		}
	}

	if len(open) == 0 {
		return nil
	}

	return []string{"open epic tasks: " + strings.Join(open, ", ")}
}

// jiraKeptError is a kept error whose only reason is the cached open Jira issue; a later poll may clear it.
type jiraKeptError struct{ error }

func (e jiraKeptError) Unwrap() error { return e.error }

func (jiraKeptError) Is(target error) bool { return target == ErrJiraOpen }

// goneError is a no-card error of a task that has no row either.
type goneError struct{ error }

func (e goneError) Unwrap() error { return e.error }

func (goneError) Is(target error) bool { return target == ErrGone }

// unread is Purge's error for a failed card read.
func (t *Tasks) unread(ctx context.Context, key string, err error) error {
	missing := fmt.Errorf("%w for %s", ErrNoCard, key)
	if errors.Is(err, card.ErrNoCard) && t.rowless(ctx, key) {
		return goneError{missing}
	}

	return missing
}

// rowless says the task has no row; unlike !Known, a failed query is false.
func (t *Tasks) rowless(ctx context.Context, key string) bool {
	var n int

	return t.db.QueryRowContext(ctx, `SELECT count(*) FROM task WHERE key = ?`, key).Scan(&n) == nil && n == 0
}

// refreshForPurge refreshes Jira when asked and the issue is not yet known done.
func (t *Tasks) refreshForPurge(ctx context.Context, key string, refresh bool) error {
	if !refresh || card.IsNoTask(key) || t.jiraDone(ctx, key) {
		return nil
	}

	return t.RefreshJira(ctx)
}

// purgeDelete removes the task's sessions, rows, card, epic card and epic link.
func (t *Tasks) purgeDelete(ctx context.Context, key string, rows []purgeRow) error {
	err := t.kill(ctx, key)
	if err != nil {
		return err
	}

	for i := range rows {
		if rerr := removeRow(ctx, &rows[i]); rerr != nil {
			return rerr
		}
	}

	epics, err := t.unlinkEpics(key)
	if err != nil {
		return err
	}

	err = t.remove(ctx, key, "Purge "+key, epics)
	if err != nil || !t.IsLedEpic(key) {
		return err
	}

	// Last: without epic.md a failed purge of an epic cannot run again.
	err = t.dropEpicCard(ctx, key)
	if err != nil {
		return err
	}

	return t.relinkChildren(ctx, key)
}

// dropEpicCard deletes the epic's dir and commits that in _work.
func (t *Tasks) dropEpicCard(ctx context.Context, key string) error {
	dir := filepath.Dir(t.epicFile(key))

	rel, err := filepath.Rel(t.paths.Work, dir)
	if err != nil {
		return fmt.Errorf("epic path: %w", err)
	}

	err = os.RemoveAll(dir)
	if err != nil {
		return fmt.Errorf("remove epic card: %w", err)
	}

	return t.commitCard(ctx, rel, "Purge "+key)
}

// relinkChildren renders the cards of the purged epic's tasks, whose header linked its epic.md.
func (t *Tasks) relinkChildren(ctx context.Context, epic string) error {
	cards, err := t.cards.Load(ctx)
	if err != nil {
		return err
	}

	for i := range cards {
		if cards[i].Epic != epic {
			continue
		}

		if err := t.cards.Render(ctx, cards[i].Key); err != nil {
			return err
		}

		t.commitWarn(ctx, cards[i].Key, "Unlink epic "+epic)
	}

	return nil
}

// noteRefresh adds the failed Jira refresh to the open-issue reason.
func noteRefresh(why []string, refreshErr error) {
	for i, w := range why {
		if w == jiraOpen {
			why[i] = fmt.Sprintf("%s (Jira refresh: %s)", jiraOpen, strings.Join(strings.Fields(refreshErr.Error()), " "))
		}
	}
}

// removeRow deletes a purged row's worktree, local branch and origin branch, as far as each exists.
func removeRow(ctx context.Context, r *purgeRow) error {
	if _, serr := os.Stat(r.W); serr == nil {
		if serr := checkout.Remove(ctx, r.R, r.W); serr != nil {
			return serr
		}
	}

	if r.local {
		if gerr := checkedOutErr(ctx, r.R, r.Branch, ""); gerr != nil {
			return gerr
		}

		if _, gerr := git(ctx, r.R, "update-ref", "-d", "refs/heads/"+r.Branch); gerr != nil {
			return gerr
		}
	}

	if r.remote {
		if _, gerr := git(ctx, r.R, "push", flagQuiet, remoteOrigin, ":refs/heads/"+r.Branch); gerr != nil {
			return gerr
		}
	}

	return nil
}

// Release moves the issue to Released, after which patrol purges the task; it refuses what purge would, Jira aside.
func (t *Tasks) Release(ctx context.Context, key string) error {
	why, err := t.ReleaseBlockers(ctx, key)
	if err != nil {
		return err
	}

	if len(why) > 0 {
		return fmt.Errorf("%s %w:\n  %s", key, ErrKept, strings.Join(why, "\n  "))
	}

	_, carded, err := t.cardOf(ctx, key)
	if err != nil {
		return err
	}

	st := t.cards.Tracker().Statuses
	released := st.Released

	status, serr := tasktracker.Status(ctx, t.taskTracker, key)
	if serr != nil || !st.IsDone(status) {
		err = tasktracker.Transition(ctx, t.taskTracker, key, released)
	}

	if err == nil && carded {
		err = t.cards.Set(ctx, key, "status", released)
	}

	if err != nil {
		return err
	}

	_, err = t.db.ExecContext(ctx, `UPDATE jira_issue SET status = ?, open = 0 WHERE key = ?`, released, key)
	if err != nil {
		return fmt.Errorf("close cached issue: %w", err)
	}

	if carded {
		t.commitWarn(ctx, key, "Follow Jira status of "+key)
	}

	return t.Log(ctx, key, "jira", released)
}

// ReleaseBlockers lists why the task cannot be released: purgeCheck's reasons, Jira aside.
func (t *Tasks) ReleaseBlockers(ctx context.Context, key string) ([]string, error) {
	if card.IsNoTask(key) {
		return nil, fmt.Errorf("%s: %w", key, ErrNoJira)
	}

	c, _, err := t.cardOf(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("%w for %s", ErrNoCard, key)
	}

	why, _, err := t.purgeCheck(ctx, key, &c, false)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(why, func(w string) bool { return w == jiraOpen }), nil
}

// ReleaseRunning ends the task's sessions unsaved, unless its planner refuses, then releases.
func (t *Tasks) ReleaseRunning(ctx context.Context, key string) error {
	why, err := t.ReleaseBlockers(ctx, key)
	if err != nil {
		return err
	}

	if len(why) > 0 {
		return fmt.Errorf("%s %w:\n  %s", key, ErrKept, strings.Join(why, "\n  "))
	}

	names, err := t.sessionNames(ctx, key)
	if err != nil {
		return err
	}

	err = t.sessions.WindRelease(ctx, names, t.Ended(ctx))
	if errors.Is(err, session.ErrRefused) {
		_ = t.Log(ctx, key, KindSession, err.Error())

		return err
	}

	if err != nil {
		return err
	}

	return t.Release(ctx, key)
}

// purgeCheck lists why the task must stay; a branch goes only once nothing on it can be lost.
func (t *Tasks) purgeCheck(ctx context.Context, key string, c *card.Card, keepMR bool) ([]string, []purgeRow, error) {
	why, err := t.chatBlocker(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	if !card.IsNoTask(key) {
		if !t.jiraDone(ctx, key) {
			why = append(why, jiraOpen)
		}
	}

	links, err := t.reportLinks(key)
	if err != nil {
		return nil, nil, err
	}

	items, err := t.openItems(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	why = append(append(why, links...), items...)

	if t.IsLedEpic(key) {
		why = append(why, t.openChildren(ctx, key)...)
	}

	unfinished, err := rollouts.NewRepository(t.db).Unfinished(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	for _, u := range unfinished {
		why = append(why, "rollout "+u+": wait, cancel or delete it")
	}

	rowWhy, rows := t.purgeRows(ctx, key, c, keepMR)

	return append(why, rowWhy...), rows, nil
}

// purgeRows splits the card's rows into what purge may delete and why it may not; a finished row's reason names the way out.
func (t *Tasks) purgeRows(ctx context.Context, key string, c *card.Card, keepMR bool) (why []string, rows []purgeRow) {
	for _, row := range append(slices.Clone(c.Worktrees), c.Done...) {
		r, reason := t.purgeRow(ctx, &row, keepMR)
		if reason == "" {
			rows = append(rows, r)

			continue
		}

		if finished(row.State) {
			reason += forgetHint(key, &row, r.W)
		}

		why = append(why, row.Repo+": "+reason)
	}

	return why, rows
}

// forgetHint is the way out of a finished row's hold when its commits are not needed.
func forgetHint(key string, row *card.Row, worktree string) string {
	cmd := "scripts/patrol worktree forget " + key + " " + row.Repo + " " + row.Branch

	hint := ""

	if _, err := os.Stat(worktree); worktree != "" && err == nil {
		cmd += " --worktree"
		hint = "; if it has uncommitted edits, add --discard (they are lost)"
	}

	return "; if its commits are not needed, run from the patrol root: " + cmd + hint
}

// reportLinks names the research reports that link into the task's card dir.
func (t *Tasks) reportLinks(key string) ([]string, error) {
	var why []string

	for _, pattern := range []string{"tasks/research/*/report.md"} {
		files, err := filepath.Glob(filepath.Join(t.paths.Work, pattern))
		if err != nil {
			return nil, fmt.Errorf("glob reports: %w", err)
		}

		for _, f := range files {
			text, err := os.ReadFile(f)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", f, err)
			}

			if strings.Contains(string(text), key+"/") {
				rel, _ := filepath.Rel(t.paths.Work, f)
				why = append(why, rel+" links "+key+"/: copy what it needs into it, then drop the link")
			}
		}
	}

	return why, nil
}

// openItems name the task's open Next items, a rollout item whose rollout is not finished aside.
func (t *Tasks) openItems(ctx context.Context, key string) ([]string, error) {
	open, err := taskitem.New(t.db).Open(ctx, key)
	if err != nil {
		return nil, err
	}

	var why []string

	for i := range open {
		it := &open[i]

		if it.Kind == taskitem.KindRollout {
			live, lerr := rollouts.NewRepository(t.db).Live(ctx, key, it.Env, it.Service)
			if lerr != nil {
				return nil, lerr
			}

			if live {
				continue
			}
		}

		why = append(why, fmt.Sprintf("Next item #%d, tick or drop it: %s", it.ID, card.ItemLine(it)))
	}

	return why, nil
}

// purgeRow is what purge may delete of one repo row, or why it may not.
func (t *Tasks) purgeRow(ctx context.Context, row *card.Row, keepMR bool) (pr purgeRow, why string) {
	R, err := t.paths.Repo(row.Repo)
	if err != nil {
		return purgeRow{}, err.Error()
	}

	if cerr := paths.CheckBranch(ctx, row.Branch); cerr != nil {
		return purgeRow{}, cerr.Error()
	}

	r := purgeRow{Row: *row, R: R, W: filepath.Join(R, ".claude", "worktrees", row.Branch)}

	_, statErr := os.Stat(r.W)
	_, err = git(ctx, R, "rev-parse", flagQuiet, "--verify", "refs/heads/"+row.Branch)
	r.local = err == nil

	// A finished row left nothing local once its MR's cleanup ran.
	if finished(row.State) && statErr != nil && !r.local {
		return r, ""
	}

	if statErr == nil && worktreeDirty(ctx, r.W) {
		return r, "worktree " + row.Branch + " has uncommitted changes or is broken"
	}

	if why = checkedOutKept(ctx, &r); why != "" {
		return r, why
	}

	out, err := git(ctx, R, "ls-remote", "--heads", remoteOrigin, "refs/heads/"+row.Branch)
	if err != nil {
		return r, "cannot list origin branches: " + err.Error()
	}

	remote := remoteTip(out, row.Branch)
	r.remote = remote != ""

	why = t.branchKept(ctx, &r, remote, keepMR)

	return r, why
}

// checkedOutKept says why a local branch stays that a checkout of the repo, the row's own worktree aside, has as HEAD.
func checkedOutKept(ctx context.Context, r *purgeRow) string {
	if !r.local {
		return ""
	}

	if err := checkedOutErr(ctx, r.R, r.Branch, r.W); err != nil {
		return err.Error()
	}

	return ""
}

// branchKept says why the row's branch must stay, by its MR when it has a GitLab one, else by its commits.
func (t *Tasks) branchKept(ctx context.Context, r *purgeRow, remote string, keepMR bool) string {
	if strings.Contains(r.URL, "/-/merge_requests/") {
		return t.mrRowKept(ctx, r, keepMR)
	}

	return unmergedKept(ctx, r, remote)
}

func finished(state string) bool {
	return state == card.Merged || state == card.Closed
}

// worktreeDirty says the worktree has uncommitted changes or its status cannot be read.
func worktreeDirty(ctx context.Context, dir string) bool {
	out, err := git(ctx, dir, "status", "--porcelain")

	return err != nil || strings.TrimSpace(out) != ""
}

// remoteTip is the sha ls-remote out lists for branch; out carries ssh's stderr warnings too.
func remoteTip(out, branch string) string {
	var remote string

	for line := range strings.SplitSeq(out, "\n") {
		if sha, ref, ok := strings.Cut(line, "\t"); ok && ref == "refs/heads/"+branch {
			remote = sha
		}
	}

	return remote
}

// mrRowKept says why a row with a GitLab MR must stay, "" when it may go; it drops the remote branch of an MR not
// merged from what purge deletes.
func (t *Tasks) mrRowKept(ctx context.Context, r *purgeRow, keepMR bool) string {
	mr, err := t.gitlab.MR(ctx, r.URL)
	if err != nil {
		return "MR " + r.URL + ": " + err.Error()
	}

	if mr.State != mrwatch.StateMerged && mr.State != mrwatch.StateClosed && !keepMR {
		return "MR " + r.URL + " is " + mr.State
	}

	// A closed MR's branch is the only copy of the abandoned work, an open one's is the MR's.
	r.remote = r.remote && mr.State == mrwatch.StateMerged

	// The MR saw the remote branch; a local commit past it was never pushed.
	if !r.local || mr.State == mrwatch.StateMerged && Absorbed(ctx, r.R, "refs/heads/"+r.Branch) {
		return ""
	}

	return t.unpushedKept(ctx, r, mr.State)
}

// unpushedKept says why a local branch with commits no remote ref holds must stay; a merged MR may have seen its tip.
func (t *Tasks) unpushedKept(ctx context.Context, r *purgeRow, state string) string {
	lost, err := missing(ctx, r.R, "refs/heads/"+r.Branch, flagRemotes)
	if err == nil && lost == "" {
		return ""
	}

	tip, _ := git(ctx, r.R, "rev-parse", "refs/heads/"+r.Branch)

	if state != mrwatch.StateMerged {
		return "branch " + r.Branch + " has unpushed commits " + lost
	}

	seen, serr := t.seenByMR(ctx, r.URL, tip)
	if serr != nil {
		return "branch " + r.Branch + " has unpushed commits " + lost
	}

	if !seen {
		return "branch " + r.Branch + " has commits " + lost + " made after its MR merged; no MR ships them"
	}

	return ""
}

// unmergedKept says why a row without a GitLab MR must stay: only work the default branch already has, by patch, may
// go. The remote tip may never have been fetched.
func unmergedKept(ctx context.Context, r *purgeRow, remote string) string {
	for _, c := range []struct {
		ref   string
		ok    bool
		local bool
	}{{"refs/heads/" + r.Branch, r.local, true}, {remote, r.remote, false}} {
		ref, ok := c.ref, c.ok

		if !ok || Absorbed(ctx, r.R, ref) {
			continue
		}

		lost, err := unmerged(ctx, r.R, ref)
		if err != nil {
			return "branch " + r.Branch + ": " + err.Error()
		}

		if lost != "" {
			if c.local {
				r.lostLocal = lost
			}

			return "branch " + r.Branch + " has commits the default branch lacks " + lost
		}
	}

	return ""
}

// unmerged lists ref's commits with no patch-equivalent in origin/HEAD, short and space-separated; an error means unknown, never none.
func unmerged(ctx context.Context, repo, ref string) (string, error) {
	out, err := git(ctx, repo, "cherry", "--abbrev", "refs/remotes/origin/HEAD", ref)
	if err != nil {
		return "", err
	}

	var lost []string

	for line := range strings.SplitSeq(out, "\n") {
		if sha, ok := strings.CutPrefix(line, "+ "); ok {
			lost = append(lost, sha)
		}
	}

	return strings.Join(lost, " "), nil
}

// Absorbed says origin/HEAD already holds every change of ref, as a squash merge leaves it; an error reads as no.
func Absorbed(ctx context.Context, repo, ref string) bool {
	tree, err := git(ctx, repo, "merge-tree", "--write-tree", "refs/remotes/origin/HEAD", ref)
	if err != nil {
		return false
	}

	def, err := git(ctx, repo, "rev-parse", "refs/remotes/origin/HEAD^{tree}")

	return err == nil && tree == def
}

// missing lists ref's commits that not lacks, short and space-separated; an error means unknown, never none.
func missing(ctx context.Context, repo, ref, not string) (string, error) {
	out, err := git(ctx, repo, "rev-list", "--abbrev-commit", ref, flagNot, not)
	if err != nil {
		return "", err
	}

	return strings.Join(strings.Fields(out), " "), nil
}

func (t *Tasks) jiraDone(ctx context.Context, key string) bool {
	var open bool

	err := t.db.QueryRowContext(ctx, `SELECT open FROM jira_issue WHERE key = ?`, key).Scan(&open)
	if err == nil {
		return !open
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return false
	}

	status, err := tasktracker.Status(ctx, t.taskTracker, key)
	st := t.cards.Tracker().Statuses

	return err == nil && st.IsDone(status)
}

// unlinkEpics drops the task's card link from every epic card and returns the changed ones relative to _work.
func (t *Tasks) unlinkEpics(key string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(t.paths.Work, "tasks", "epics", "*", "epic.md"))
	if err != nil {
		return nil, fmt.Errorf("glob epics: %w", err)
	}

	var changed []string

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("read epic: %w", err)
		}

		if !strings.Contains(string(data), epicCardRef(key)) {
			continue
		}

		//nolint:gosec // f is a glob match of Work/tasks/epics/*/epic.md
		err = os.WriteFile(f, []byte(strings.ReplaceAll(string(data), epicCardRef(key), "")), 0o600)
		if err != nil {
			return nil, fmt.Errorf("write epic: %w", err)
		}

		rel, _ := filepath.Rel(t.paths.Work, f)
		changed = append(changed, rel)
	}

	return changed, nil
}
