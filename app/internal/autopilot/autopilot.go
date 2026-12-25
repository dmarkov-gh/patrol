package autopilot

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/card"
	"patrol/internal/checkout"
	"patrol/internal/forge"
	"patrol/internal/instruction"
	"patrol/internal/mrwatch"
	"patrol/internal/partflow"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/secret"
	"patrol/internal/session"
	"patrol/internal/tasks"
)

// Autopilot does what an MR event makes mechanical, so the planner hears only of what needs judgement.
type Autopilot struct {
	paths        *paths.Paths
	db           *sql.DB
	cards        *card.Cards
	tasks        *tasks.Tasks
	sessions     *session.Sessions
	gitlab       forge.Forge
	instructions *instruction.Instructions
	say          func(string, ...any)
	fail         func(ctx context.Context, key, format string, args ...any)
	parts        Parts
	infra        []string
	// traceRetryWait is the pause between tries to download a job's trace.
	traceRetryWait time.Duration

	mu sync.Mutex
	// seen holds, per MR, the head and blocker of its last decisive catch-up check.
	seen map[string]seenHead
}

// seenHead is a checked MR head; told marks a plain foreign event already sent for it.
type seenHead struct {
	sha, blocker string
	told         bool
}

type outcome int

const (
	undecided outcome = iota // a git or fetch error: worth a retry
	followed
	differ // the patches differ: foreign commits
	blocked
)

const (
	maxTraces     = 5
	traceAttempts = 3

	traceRetryPause = 2 * time.Second
	removed         = "worktree and branch removed"
)

var errEmptyTrace = errors.New("empty trace")

// reasonHelmBusy marks a job whose log shows helmBusy, which GitLab reports as a script failure.
const (
	reasonHelmBusy = "helm_release_busy"
	helmBusy       = "another operation (install/upgrade/rollback) is in progress"
)

// SetInfraReasons sets the failure reasons of a job that say nothing about the code; none keeps the default list.
func (a *Autopilot) SetInfraReasons(reasons []string) { a.infra = reasons }

// infraReasons say nothing about the code: a retry is the fix.
func infraReasons(set []string) []string {
	if len(set) > 0 {
		return set
	}

	return DefaultInfraReasons()
}

// DefaultInfraReasons are the reasons tasks.infra_reasons starts from.
func DefaultInfraReasons() []string {
	return []string{"runner_system_failure", "stuck_or_timeout_failure", "scheduler_failure", "api_failure", "runner_unsupported",
		reasonHelmBusy}
}

func New(
	p *paths.Paths, db *sql.DB, c *card.Cards, t *tasks.Tasks, s *session.Sessions, gl forge.Forge, ins *instruction.Instructions,
) *Autopilot {
	return &Autopilot{paths: p, db: db, cards: c, tasks: t, sessions: s, gitlab: gl, instructions: ins,
		say: func(string, ...any) {}, fail: func(context.Context, string, string, ...any) {}, traceRetryWait: traceRetryPause}
}

// Parts takes a task MR's events into its part's steps; false leaves an event to the planner path.
type Parts interface {
	MREvent(ctx context.Context, url, kind, detail string) bool
}

// SetParts hands the events of the parts' MRs to their steps.
func (a *Autopilot) SetParts(p Parts) { a.parts = p }

// SetSay routes what the pilot did to patrol's terminal, and what failed to patrol's problems.
func (a *Autopilot) SetSay(say func(string, ...any), fail func(ctx context.Context, key, format string, args ...any)) {
	a.say, a.fail = say, fail
}

func (a *Autopilot) Handle(ctx context.Context, m *mrwatch.MR, events []mrwatch.Event) []mrwatch.Event {
	a.link(ctx, m)

	out := make([]mrwatch.Event, 0, len(events))
	foreign := false

	var logs []string

	for _, e := range events {
		var (
			note string
			info bool
		)

		switch {
		case e.Kind == mrwatch.KindState && ended(m):
			note = a.finish(ctx, m)
		case e.Kind == mrwatch.KindForeign:
			foreign = true
			note, info = a.followForeign(ctx, m, &e)
		case e.Kind == mrwatch.KindCIFailed:
			note, logs, info = a.ciFailed(ctx, m)
		case e.Kind == mrwatch.KindCIPassed:
			info = !a.pushed(ctx, m)
			note = a.allowedFailures(ctx, m)
		}

		a.annotate(ctx, m, &e, note, info)

		out = append(out, e)
	}

	if !foreign {
		if e, ok := a.catchUp(ctx, m); ok {
			out = append(out, e)
		}
	}

	a.toParts(ctx, m, out, logs)

	return out
}

// partEvent is the runner's kind of an event and its detail; "" for an event no step waits for.
func partEvent(m *mrwatch.MR, e *mrwatch.Event, logs []string) (kind, detail string) {
	switch e.Kind {
	case mrwatch.KindState:
		return endEvent(m), e.Text
	case mrwatch.KindCIFailed:
		if e.Action {
			return partflow.EventCIFailed, strings.Join(logs, " ")
		}
	case mrwatch.KindCIPassed:
		return partflow.EventCIPassed, e.Text
	case mrwatch.KindThread:
		return partflow.EventThreads, ""
	case mrwatch.KindApproved:
		return partflow.EventApproved, e.Text
	case mrwatch.KindForeign:
		if e.Action {
			return partflow.EventForeign, e.Text
		}
	case mrwatch.KindReady, mrwatch.KindUnapproved:
	}

	return "", ""
}

func endEvent(m *mrwatch.MR) string {
	switch m.State {
	case mrwatch.StateMerged:
		return partflow.EventMerged
	case mrwatch.StateClosed:
		return partflow.EventClosed
	}

	return ""
}

// threadLines is one line per open thread: its discussion, author, place and what it says.
func threadLines(todo []mrwatch.Thread) string {
	lines := make([]string, 0, len(todo))

	for _, t := range todo {
		lines = append(lines, partflow.ThreadLine(t.Discussion, t.Last, t.Path, t.Line, t.Body))
	}

	return strings.Join(lines, "\n")
}

func ended(m *mrwatch.MR) bool {
	return m.State == mrwatch.StateMerged || m.State == mrwatch.StateClosed
}

func seenKey(m *mrwatch.MR) string {
	return m.Key + "/" + m.Repo + "/" + m.Branch
}

// Sweep retries the cleanup of finished rows whose worktree or branch an earlier finish kept.
func (a *Autopilot) Sweep(ctx context.Context) {
	cards, err := a.cards.Load(ctx)
	if err != nil {
		return
	}

	for i := range cards {
		c := &cards[i]

		for _, r := range c.Done {
			R, err := a.paths.Repo(r.Repo)
			if err != nil {
				continue
			}

			if _, err := os.Stat(a.tasks.Worktree(r.Repo, r.Branch)); err != nil {
				if _, err := git(ctx, R, "rev-parse", "-q", "--verify", "refs/heads/"+r.Branch); err != nil {
					continue
				}
			}

			if note := a.clean(ctx, c.Key, r.Repo, r.Branch, r.State == card.Merged); note == removed {
				a.log(ctx, c.Key, "autopilot", path.Base(r.Repo)+" "+r.Branch+": "+note)
			}
		}
	}
}

// toParts hands the events a part's step waits for to the runner, which takes them off the planner path; the threads of
// one run go first as one event, so an approval of the same run does not end the team review they answer.
func (a *Autopilot) toParts(ctx context.Context, m *mrwatch.MR, events []mrwatch.Event, logs []string) {
	if a.parts == nil || m.Key == "" {
		return
	}

	if slices.ContainsFunc(events, func(e mrwatch.Event) bool { return e.Kind == mrwatch.KindThread }) {
		a.threadsToPart(ctx, m, events)
	}

	for k := range events {
		e := &events[k]

		if kind, detail := partEvent(m, e, logs); kind != "" && kind != partflow.EventThreads &&
			a.parts.MREvent(ctx, m.URL, kind, detail) {
			e.Action = false
		}
	}
}

func (a *Autopilot) threadsToPart(ctx context.Context, m *mrwatch.MR, events []mrwatch.Event) {
	if !a.parts.MREvent(ctx, m.URL, partflow.EventThreads, threadLines(m.Todo)) {
		return
	}

	for k := range events {
		if events[k].Kind == mrwatch.KindThread {
			events[k].Action = false
		}
	}
}

// annotate appends what the pilot did to the event; info makes it no action.
func (a *Autopilot) annotate(ctx context.Context, m *mrwatch.MR, e *mrwatch.Event, note string, info bool) {
	if note != "" {
		e.Text += " (" + note + ")"
		a.log(ctx, m.Key, "autopilot", e.Text)
	}

	if info {
		e.Action = false
	}
}

func (a *Autopilot) followForeign(ctx context.Context, m *mrwatch.MR, e *mrwatch.Event) (string, bool) {
	note, res := a.rebased(ctx, m)

	switch res {
	case followed:
		e.Text = m.Name() + " " + note

		a.log(ctx, m.Key, "autopilot", e.Text)
		a.record(m, "", false)

		return "", true
	case blocked:
		a.record(m, note, false)

		return "not followed yet: " + note, false
	case differ:
		a.record(m, "", true)
	case undecided:
	}

	return "", false
}

func (a *Autopilot) log(ctx context.Context, key, kind, text string) {
	if err := a.tasks.Log(ctx, key, kind, text); err != nil {
		a.fail(ctx, "autopilot:"+key, "  autopilot %s: %v", key, err)
	}

	a.say("  autopilot %s: %s", key, text)
}

// link puts an MR found by its branch into the card row of the same repo and branch that has none yet.
func (a *Autopilot) link(ctx context.Context, m *mrwatch.MR) {
	if m.Repo != "" || m.Key == "" || m.State != mrwatch.StateOpened {
		return
	}

	c, err := a.cards.Read(ctx, m.Key)
	if err != nil {
		return
	}

	project := projectOf(m.URL)

	for _, r := range c.Worktrees {
		if r.URL != "" || r.Branch != m.Branch {
			continue
		}

		R, err := a.paths.Repo(r.Repo)
		if err != nil {
			continue
		}

		if !originIs(ctx, R, project) {
			continue
		}

		a.linkRow(ctx, m, r.Repo, r.Branch, R)

		return
	}
}

func originIs(ctx context.Context, repoDir, project string) bool {
	remote, err := git(ctx, repoDir, "remote", "get-url", "origin")

	return err == nil && (strings.HasSuffix(strings.TrimSuffix(remote, ".git"), "/"+project) ||
		strings.HasSuffix(strings.TrimSuffix(remote, ".git"), ":"+project))
}

func (a *Autopilot) linkRow(ctx context.Context, m *mrwatch.MR, repo, branch, repoDir string) {
	err := a.cards.SetRow(ctx, m.Key, &card.Row{Repo: repo, Branch: branch, URL: m.URL})
	if err != nil {
		a.fail(ctx, "autopilot:"+m.Key, "  autopilot %s: %v", m.Key, err)

		return
	}

	err = a.tasks.CommitCard(ctx, m.Key, "Link "+m.Name()+" to "+m.Key)
	if err != nil {
		a.fail(ctx, "autopilot:"+m.Key, "  autopilot %s: %v", m.Key, err)
	}

	m.Repo = repo
	m.Local = strings.TrimSpace(must(git(ctx, repoDir, "rev-parse", "--short=10", "refs/heads/"+branch)))
	a.log(ctx, m.Key, "mr", m.Name()+" opened, linked"+linkedTo(m.Name(), repo))
}

// finish moves a merged or closed MR to the card's Merged line and removes its worktree, branch and worker
// files once nothing there is lost; it says what it left and why.
func (a *Autopilot) finish(ctx context.Context, m *mrwatch.MR) string {
	if m.Repo == "" {
		return ""
	}

	state := card.Merged
	if m.State == mrwatch.StateClosed {
		state = card.Closed
	}

	// Before SetRow: the worktree is still open, so the task's planner hears an instruction go off.
	if m.State == mrwatch.StateMerged {
		if err := a.instructions.Merged(ctx, m.Key, m.Repo, m.URL); err != nil {
			a.fail(ctx, "autopilot:"+m.Key, "  autopilot %s: %v", m.Key, err)
		}
	}

	err := a.cards.SetRow(ctx, m.Key, &card.Row{Repo: m.Repo, Branch: m.Branch, State: state, MergeSHA: m.MergeSHA})
	if err != nil {
		return err.Error()
	}

	note := a.clean(ctx, m.Key, m.Repo, m.Branch, m.State == mrwatch.StateMerged)

	err = a.tasks.CommitCard(ctx, m.Key, "Record "+m.Name()+" "+m.State+" in "+m.Key)
	if err != nil {
		a.fail(ctx, "autopilot:"+m.Key, "  autopilot %s: %v", m.Key, err)
	}

	return note
}

func (a *Autopilot) record(m *mrwatch.MR, blocker string, told bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.seen == nil {
		a.seen = map[string]seenHead{}
	}

	a.seen[seenKey(m)] = seenHead{m.SHA, blocker, told}
}

// catchUp follows a GitLab rebase whose event was skipped or lost; the follow is told as info.
// A head once reported as not followed yet that turns out to hold foreign commits is told as an action.
func (a *Autopilot) catchUp(ctx context.Context, m *mrwatch.MR) (mrwatch.Event, bool) {
	if !behind(m) {
		return mrwatch.Event{}, false
	}

	W := a.tasks.Worktree(m.Repo, m.Branch)
	if _, err := os.Stat(W); err != nil {
		return mrwatch.Event{}, false
	}

	blk := a.blocker(ctx, m)

	a.mu.Lock()
	prev, had := a.seen[seenKey(m)]
	a.mu.Unlock()

	if had && prev.sha == m.SHA && prev.blocker == blk {
		return mrwatch.Event{}, false
	}

	// Unpushed local work: the MR head is behind HEAD.
	if _, err := git(ctx, W, "merge-base", "--is-ancestor", or(m.FullSHA, m.SHA), "HEAD"); err == nil {
		a.record(m, blk, prev.told && prev.sha == m.SHA)

		return mrwatch.Event{}, false
	}

	return a.caughtUp(ctx, m, blk, prev, had)
}

func behind(m *mrwatch.MR) bool {
	return m.State == mrwatch.StateOpened && m.Repo != "" && m.Local != "" && m.Local != m.SHA
}

func (a *Autopilot) caughtUp(ctx context.Context, m *mrwatch.MR, blk string, prev seenHead, had bool) (mrwatch.Event, bool) {
	note, res := a.rebased(ctx, m)

	switch res {
	case followed:
		a.record(m, blk, false)

		e := mrwatch.Event{Kind: mrwatch.KindForeign, Text: m.Name() + " " + note}
		a.log(ctx, m.Key, "autopilot", e.Text)

		return e, true
	case blocked:
		a.record(m, note, false)
	case undecided: // a git error: nothing to record, the next sweep retries
	case differ:
		report := had && prev.sha == m.SHA && prev.blocker != "" && !prev.told

		a.record(m, blk, true)

		if report && !m.Own {
			e := mrwatch.Event{Action: true, Kind: mrwatch.KindForeign, Text: m.Name() + " has commits the local branch lacks"}
			a.log(ctx, m.Key, "autopilot", e.Text)

			return e, true
		}
	}

	return mrwatch.Event{}, false
}

// clean removes a finished row's worktree, branch and worker files once nothing there is lost; it says what it left.
func (a *Autopilot) clean(ctx context.Context, key, repo, branch string, merged bool) string {
	R, err := a.paths.Repo(repo)
	if err != nil {
		return err.Error()
	}

	W := a.tasks.Worktree(repo, branch)

	if note := a.kept(ctx, key, repo, branch, W); note != "" {
		return note
	}

	_, branchErr := git(ctx, R, "rev-parse", "-q", "--verify", "refs/heads/"+branch)
	hasBranch := branchErr == nil

	if hasBranch {
		if note := checkedOut(ctx, R, branch, W); note != "" {
			return note
		}
	}

	// A failed check keeps the branch: a git error must never read as "nothing unpushed".
	if hasBranch && (!merged || !tasks.Absorbed(ctx, R, "refs/heads/"+branch)) {
		if note := unpushed(ctx, R, branch); note != "" {
			return note
		}
	}

	return a.remove(ctx, key, repo, branch, R, W, hasBranch)
}

// stepRuns names a step of the part on repo and branch that runs now, "" for none.
func (a *Autopilot) stepRuns(ctx context.Context, key, repo, branch string) string {
	list, err := a.sessions.List(ctx, `kind = ? AND task_key = ? AND repo = ? AND branch = ? AND state = ?`,
		session.KindStep, key, repo, branch, session.StateRunning)
	if err != nil {
		return err.Error()
	}

	for i := range list {
		if list[i].Alive() {
			return list[i].Name
		}
	}

	return ""
}

func (a *Autopilot) kept(ctx context.Context, key, repo, branch, wtDir string) string {
	if name := a.stepRuns(ctx, key, repo, branch); name != "" {
		return "worktree kept: step " + name + " runs"
	}

	if a.tasks.Shipping(ctx, key, repo, branch) {
		return "worktree kept: branch is shipping"
	}

	if _, err := os.Stat(wtDir); err == nil {
		out, err := git(ctx, wtDir, "status", "--porcelain")
		if err != nil || out != "" {
			return "worktree kept: uncommitted changes"
		}
	}

	return ""
}

// checkedOut names the checkout other than wtDir that has branch as HEAD; a failed check keeps the branch too.
func checkedOut(ctx context.Context, repoDir, branch, wtDir string) string {
	at, err := checkout.CheckedOutAt(ctx, repoDir, branch, wtDir)
	if err != nil {
		return "branch kept: " + err.Error()
	}

	if at != "" {
		return "branch kept: checked out at " + at
	}

	return ""
}

func unpushed(ctx context.Context, repoDir, branch string) string {
	lost, err := git(ctx, repoDir, "rev-list", "--abbrev-commit", "refs/heads/"+branch, "--not", "--remotes")
	if err != nil {
		return "worktree kept: " + err.Error()
	}

	if lost != "" {
		return "worktree kept: unpushed commits " + strings.Join(strings.Fields(lost), " ")
	}

	return ""
}

func (a *Autopilot) remove(ctx context.Context, key, repo, branch, repoDir, wtDir string, hasBranch bool) string {
	if _, err := os.Stat(wtDir); err == nil {
		if err := checkout.Remove(ctx, repoDir, wtDir); err != nil {
			return err.Error()
		}
	}

	if hasBranch {
		if _, err := git(ctx, repoDir, "update-ref", "-d", "refs/heads/"+branch); err != nil {
			return err.Error()
		}
	}

	base := path.Base(repo)
	for _, kind := range []string{"plan", "report", "review"} {
		_ = os.Remove(filepath.Join(a.paths.Cards(), key, kind+"-"+base+"-"+branch+".md"))
	}

	return removed
}

// rebased resets a clean worktree to its MR when GitLab only replayed the same patches; else the event stays.
// Same patches held back by a worker, a shipping task or uncommitted changes are blocked, with the reason as note.
func (a *Autopilot) rebased(ctx context.Context, m *mrwatch.MR) (string, outcome) {
	if m.Repo == "" {
		return "", undecided
	}

	W := a.tasks.Worktree(m.Repo, m.Branch)

	if !fetchBranch(ctx, W, m.Branch) {
		return "", undecided
	}

	local, err := tasks.Patches(ctx, W, "HEAD")
	if err != nil || local == "" {
		return "", undecided
	}

	remote, err := tasks.Patches(ctx, W, "refs/remotes/origin/"+m.Branch)
	if err != nil {
		return "", undecided
	}

	if remote != local {
		return "", differ
	}

	if reason := a.blocker(ctx, m); reason != "" {
		return reason, blocked
	}

	if _, err := git(ctx, W, "reset", "-q", "--keep", "refs/remotes/origin/"+m.Branch); err != nil {
		return "", undecided
	}

	if head, err := git(ctx, W, "rev-parse", "HEAD"); err == nil {
		a.log(ctx, m.Key, "follow", m.Repo+" "+m.Branch+" "+strings.TrimSpace(head))
	}

	return "rebased on GitLab; the local branch follows it", followed
}

// fetchBranch fetches the default branch and the MR branch into W's remote refs.
func fetchBranch(ctx context.Context, wtDir, branch string) bool {
	def, err := git(ctx, wtDir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return false
	}

	def = strings.TrimPrefix(def, "origin/")
	_, err = git(ctx, wtDir, "fetch", "-q", "origin", "+refs/heads/"+def+":refs/remotes/origin/"+def,
		"+refs/heads/"+branch+":refs/remotes/origin/"+branch)

	return err == nil
}

// blocker names what keeps the worktree from following its MR.
func (a *Autopilot) blocker(ctx context.Context, m *mrwatch.MR) string {
	if name := a.stepRuns(ctx, m.Key, m.Repo, m.Branch); name != "" {
		return "step " + name + " running"
	}

	if a.tasks.Shipping(ctx, m.Key, m.Repo, m.Branch) {
		return "branch shipping"
	}

	out, err := git(ctx, a.tasks.Worktree(m.Repo, m.Branch), "status", "--porcelain")
	if err != nil {
		return "worktree unreadable"
	}

	if out != "" {
		return "uncommitted changes"
	}

	return ""
}

// allowedFailures names the failed jobs of a passed pipeline, which only allow_failure jobs can leave.
func (a *Autopilot) allowedFailures(ctx context.Context, m *mrwatch.MR) string {
	if m.ProjectID == 0 || m.PipelineID == 0 {
		return ""
	}

	jobs, err := a.gitlab.FailedJobs(ctx, m.ProjectID, m.PipelineID)
	if err != nil || len(jobs) == 0 {
		return ""
	}

	names := make([]string, 0, len(jobs))
	for _, j := range jobs {
		names = append(names, j.Name)
	}

	return "allowed to fail: " + strings.Join(names, ", ")
}

// ciFailed saves each failed job's log to the card dir and retries a pipeline that failed on infrastructure once; it
// returns the saved logs.
func (a *Autopilot) ciFailed(ctx context.Context, m *mrwatch.MR) (note string, saved []string, info bool) {
	if m.ProjectID == 0 || m.PipelineID == 0 {
		return "", nil, false
	}

	jobs, err := a.gitlab.FailedJobs(ctx, m.ProjectID, m.PipelineID)
	if err != nil {
		return "jobs: " + err.Error(), nil, false
	}

	names, logs := a.describeJobs(ctx, m, jobs)

	mark := "retried:" + strconv.FormatInt(m.PipelineID, 10)
	if a.infraOnly(jobs) && !a.marked(ctx, mark) {
		if note := a.retryJobs(ctx, m, jobs); note != "" {
			return note, logs, false
		}

		a.setMark(ctx, mark, "")

		// The retry reuses the pipeline id; "running" lets its next failure fire ci-failed (assumes GitLab flips status at once).
		m.Pipeline = new("running")

		return "infrastructure: retried " + strings.Join(names, ", "), logs, true
	}

	if a.toldBefore(ctx, m.PipelineID, jobs) {
		return "already reported: " + strings.Join(names, ", "), logs, true
	}

	return strings.Join(names, ", ") + "; logs " + strings.Join(logs, " "), logs, false
}

// describeJobs names each failed job and saves the logs of the first maxTraces.
func (a *Autopilot) describeJobs(ctx context.Context, m *mrwatch.MR, jobs []forge.Job) (names, logs []string) {
	for i := range jobs {
		j := &jobs[i]
		name := j.Name + " [" + or(j.FailureReason, "failed") + "]"

		if i >= maxTraces {
			names = append(names, name)

			continue
		}

		f, busy := a.saveTrace(ctx, m, j.ID)
		if f != "" {
			logs = append(logs, f)
		} else {
			name += " [trace unavailable]"
		}

		names = append(names, name)

		if busy {
			j.FailureReason = reasonHelmBusy
		}
	}

	return names, logs
}

// toldBefore: the planner already heard of these failed jobs (a status leaving failed and returning re-fires ci-failed); else records them.
func (a *Autopilot) toldBefore(ctx context.Context, pipeline int64, jobs []forge.Job) bool {
	name := "ci-told:" + strconv.FormatInt(pipeline, 10)
	ids := failedIDs(jobs)

	if v, ok := a.markValue(ctx, name); ok && v == ids {
		return true
	}

	a.setMark(ctx, name, ids)

	return false
}

// failedIDs is the sorted, comma-joined list of the jobs' ids.
func failedIDs(jobs []forge.Job) string {
	ids := make([]int64, 0, len(jobs))
	for _, j := range jobs {
		ids = append(ids, j.ID)
	}

	slices.Sort(ids)

	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}

	return strings.Join(parts, ",")
}

// fetchTrace downloads a job's log, up to traceAttempts tries; an empty log counts as a failed try.
func (a *Autopilot) fetchTrace(ctx context.Context, m *mrwatch.MR, job int64) (trace []byte, err error) {
	for i := range traceAttempts {
		if i > 0 && a.traceRetryWait > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("trace of job %d: %w", job, ctx.Err())
			case <-time.After(a.traceRetryWait):
			}
		}

		trace, err = a.gitlab.Trace(ctx, m.ProjectID, job)
		if err == nil && len(bytes.TrimSpace(trace)) == 0 {
			err = errEmptyTrace
		}

		if err == nil || ctx.Err() != nil {
			return trace, err
		}
	}

	return nil, err
}

// saveTrace writes a job's log to the card dir and returns its path from the checkout root, or "" when it could not; busy says the
// log shows a helm release another operation holds. A log that stays empty or unreadable is journaled, never written.
func (a *Autopilot) saveTrace(ctx context.Context, m *mrwatch.MR, job int64) (file string, busy bool) {
	trace, err := a.fetchTrace(ctx, m, job)
	if err != nil {
		a.log(ctx, m.Key, "autopilot", "job "+strconv.FormatInt(job, 10)+": trace unavailable: "+err.Error())

		return "", false
	}

	f := filepath.Join(a.paths.Cards(), m.Key, "ci-"+strconv.FormatInt(job, 10)+".log")
	if os.WriteFile(f, []byte(secret.Redact(string(trace))), 0o600) != nil {
		return "", false
	}

	return filepath.Join(paths.WorkDir, "tasks", m.Key, filepath.Base(f)), bytes.Contains(trace, []byte(helmBusy))
}

func (a *Autopilot) infraOnly(jobs []forge.Job) bool {
	for _, j := range jobs {
		if !slices.Contains(infraReasons(a.infra), j.FailureReason) {
			return false
		}
	}

	return len(jobs) > 0
}

func (a *Autopilot) retryJobs(ctx context.Context, m *mrwatch.MR, jobs []forge.Job) string {
	for _, j := range jobs {
		if err := a.gitlab.RetryJob(ctx, m.ProjectID, j.ID); err != nil {
			return "retry " + j.Name + ": " + err.Error()
		}
	}

	return ""
}

// pushed: the MR head is what patrol last pushed, so its passed pipeline is the ship's to record.
func (a *Autopilot) pushed(ctx context.Context, m *mrwatch.MR) bool {
	if m.Repo == "" || m.FullSHA == "" {
		return true
	}

	last, err := a.tasks.LastPush(ctx, m.Key, m.Repo, m.Branch)

	return err != nil || last == m.FullSHA
}

func (a *Autopilot) marked(ctx context.Context, name string) bool {
	_, ok := a.markValue(ctx, name)

	return ok
}

func (a *Autopilot) markValue(ctx context.Context, name string) (string, bool) {
	var v string

	err := a.db.QueryRowContext(ctx, `SELECT value FROM mark WHERE name = ?`, name).Scan(&v)

	return v, err == nil
}

func (a *Autopilot) setMark(ctx context.Context, name, value string) {
	_, _ = a.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`, name, value, time.Now().Unix())
}

func projectOf(mrURL string) string {
	rest := strings.TrimPrefix(mrURL, "https://")
	_, rest, _ = strings.Cut(rest, "/")
	project, _, _ := strings.Cut(rest, "/-/")

	return project
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return proc.Git(ctx, dir, args...)
}

func must(s string, _ error) string {
	return s
}

func or(s, def string) string {
	if s == "" {
		return def
	}

	return s
}

func linkedTo(name, repo string) string {
	if strings.HasSuffix(name, " "+path.Base(repo)) {
		return ""
	}

	return " to " + repo
}
