package patrol

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	forgepkg "patrol/internal/forge"
	"patrol/internal/jobrun"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/repocfg"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
)

// job wraps a scheduled job's run: the not-live feature a refresh passes once, its timeout, the board and the next run.
func (p *Patrol) job(s *scheduledJob) func(context.Context) error {
	declared, _ := p.modules().Job(s.name)
	spec := declared.JobSpec
	network := spec.Class == dashboard.JobClassNetwork

	return func(ctx context.Context) error {
		forced := s.force.Swap(false)

		if network || spec.Gated {
			p.freshenChecks(ctx, p.manifest.OwnerOfJob(spec.ID))
		}

		if p.jobHeld(&spec, forced) {
			return nil
		}

		p.runScheduledJob(ctx, s, network)

		return nil
	}
}

// jobHeld says the job waits for its feature (a forced run does not) or for a stop; a wait for the feature marks it.
func (p *Patrol) jobHeld(spec *dashboard.JobSpec, forced bool) bool {
	owner := p.manifest.OwnerOfJob(spec.ID)
	waits := p.switched(owner) || (spec.Class == dashboard.JobClassNetwork || spec.Gated) && !forced && !p.live(owner)
	held := waits || p.stopping.Load() && !spec.DuringStop

	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	switch {
	case waits:
		if p.heldJobs == nil {
			p.heldJobs = map[string]bool{}
		}

		p.heldJobs[spec.ID] = true
	case !held:
		delete(p.heldJobs, spec.ID)
	}

	return held
}

// openRun records the start of a run of spec and returns its row, 0 for none: a patrol without a database or a write that
// failed leaves it to closeRun, which records the whole run.
func (p *Patrol) openRun(ctx context.Context, spec *dashboard.JobSpec) int64 {
	if p.db == nil {
		return 0
	}

	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.RunRowTimeout)
	defer cancel()

	id, err := jobrun.NewRepository(p.db).Open(wctx, spec.ID, p.cfg.Jobs[spec.ID].Owner, p.manifest.OwnerOfJob(spec.ID), time.Now())
	if err != nil {
		return 0
	}

	return id
}

// closeRun ends the row openRun returned with the run's outcome, or inserts the whole ended run when there is no row.
func (p *Patrol) closeRun(ctx context.Context, id int64, spec *dashboard.JobSpec, started time.Time, runErr error) {
	if p.db == nil {
		return
	}

	status, text := jobrun.StatusDone, ""
	if runErr != nil {
		status, text = jobrun.StatusFailed, dashboard.Truncate(runErr.Error())
	}

	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.LateRowTimeout)
	defer cancel()

	now := time.Now()
	repo := jobrun.NewRepository(p.db)

	var err error
	if id == 0 {
		err = repo.Add(wctx, spec.ID, p.cfg.Jobs[spec.ID].Owner, p.manifest.OwnerOfJob(spec.ID), status, text, started, now)
	} else {
		err = repo.Finish(wctx, id, status, text, now, now.Sub(started))
	}

	if err != nil {
		p.board.Errorf(wctx, "job-run:"+spec.ID, "  %v", err)
	}
}

// runScheduledJob runs s with its timeout, unless the job sets its own deadline, and reports it to the board and the scheduler.
func (p *Patrol) runScheduledJob(ctx context.Context, s *scheduledJob, network bool) {
	// A refresh overlapping this run reruns the job after it, but only this run passes a not-live feature.
	defer s.force.Store(false)

	declared, _ := p.modules().Job(s.name)
	spec := declared.JobSpec
	timeout := p.cfg.Jobs[s.name].Timeout
	started := time.Now()
	row := p.openRun(ctx, &spec)

	p.board.Started(s.name)

	rctx, cancel := ctx, context.CancelFunc(func() {})
	if !spec.OwnDeadline {
		rctx, cancel = context.WithTimeout(ctx, timeout)
	}

	err := p.pollChecks(rctx, network)
	if err == nil {
		err = recovering(func() error { return s.run(rctx) })
	}

	if rctx.Err() != nil && ctx.Err() == nil {
		err = timedOut(err, network, timeout)
	}

	cancel()
	p.closeRun(ctx, row, &spec, started, err)
	p.answerLocal(p.manifest.OwnerOfJob(spec.ID))

	every := time.Duration(s.every.Load())
	p.board.Finished(s.name, err, every)
	_ = p.sched.Reset(s.name)

	if network || err != nil {
		status := "done"
		if err != nil {
			status = "failed: " + dashboard.Truncate(err.Error())
		}

		p.board.Sayf("%s %s in %ds, next in %s", s.name, status, int(time.Since(started).Seconds()), every)
	}

	if network {
		p.noteNetwork(ctx, err)
	}
}

// timedOut is a job's timeout; a network job that got no answer may have lost the site.
func timedOut(err error, network bool, timeout time.Duration) error {
	var first string

	if err != nil {
		first, _, _ = strings.Cut(strings.TrimSpace(err.Error()), "\n")
	}

	if !network || errors.Is(err, errAnswered) {
		if first == "" {
			return fmt.Errorf("timed out after %s", timeout)
		}

		return fmt.Errorf("timed out after %s: %s", timeout, first)
	}

	if first == "" {
		return fmt.Errorf("timed out after %s, site unreachable? (%w)", timeout, errNoAnswer)
	}

	return fmt.Errorf("timed out after %s, site unreachable? (%w): %s", timeout, errNoAnswer, first)
}

func (p *Patrol) refreshJiraTasks(ctx context.Context) error {
	err := p.tasks.RefreshJira(ctx)
	if err != nil && !errors.Is(err, tasktracker.ErrConfig) {
		return err
	}

	if p.sched != nil {
		_ = p.sched.RunNow(dispatch.JobSessionUpkeep)
	}

	p.pilot.Sweep(ctx)

	return nil
}

// publishTasks lists the tasks and puts them on the board.
func (p *Patrol) publishTasks(ctx context.Context) ([]tasks.Task, error) {
	list, err := p.tasks.List(ctx)
	if err != nil {
		return nil, err
	}

	same := false

	p.board.View(func(n *dashboard.Board) { same = sameTasks(n.Tasks, list) })

	if !same {
		p.board.UpdateOf(features.TopicTasks, func(n *dashboard.Board) { n.Tasks = list })
	}

	return list, nil
}

// sameTasks says the board's tasks equal the listed ones; Asks is userMoves's and stays out of the comparison.
func sameTasks(board, list []tasks.Task) bool {
	return slices.EqualFunc(board, list, func(a, b tasks.Task) bool {
		a.Asks = b.Asks

		return reflect.DeepEqual(a, b)
	})
}

// sameList says a and b hold equal elements; nil equals empty.
func sameList[T any](a, b []T) bool {
	return slices.EqualFunc(a, b, func(x, y T) bool { return reflect.DeepEqual(x, y) })
}

// refreshHolds runs the releases job when the card, unfinished rollouts or, for an epic or one closed in Jira, open Next
// items of a holdable task changed since the last run, so the hold shows before the job's own timer.
func (p *Patrol) refreshHolds(ctx context.Context, list []tasks.Task) {
	prints := map[string]string{}
	st := p.cards.Tracker().Statuses

	for i := range list {
		t := &list[i]

		due, closed := release.Holdable(t, &st)
		if !due && !closed {
			continue
		}

		file, items := filepath.Join(p.paths.Cards(), t.Key, "task.md"), ""
		if t.Epic {
			file = filepath.Join(p.paths.Work, "tasks", "epics", t.Key, "epic.md")
		}

		if t.Epic || closed {
			open, err := taskitem.New(p.db).Open(ctx, t.Key)
			if err != nil || !due && len(open) == 0 {
				continue
			}

			ids := make([]string, len(open))
			for k := range open {
				ids[k] = strconv.FormatInt(open[k].ID, 10)
			}

			items = " #" + strings.Join(ids, " #")
		}

		info, err := os.Stat(file)
		if err != nil {
			continue
		}

		open, err := p.rollouts.Unfinished(ctx, t.Key)
		if err != nil {
			continue
		}

		prints[t.Key] = strconv.FormatInt(info.ModTime().UnixNano(), 10) + " " + strings.Join(open, ",") + items
	}

	prev := p.holdPrint
	p.holdPrint = prints

	// The first run has nothing to compare, and the releases job runs at start.
	if prev != nil && !maps.Equal(prev, prints) {
		_ = p.sched.RunNow(dispatch.JobReleaseRows)
	}
}

// sweepEmpty removes card dirs left empty, at start and then hourly; it returns the journal text.
func (p *Patrol) sweepEmpty(ctx context.Context) string {
	last := p.lastSweep.Load()
	if time.Since(time.Unix(last, 0)) < time.Hour || !p.lastSweep.CompareAndSwap(last, time.Now().Unix()) {
		return ""
	}

	swept, err := p.tasks.SweepEmpty(ctx)
	for _, key := range swept {
		p.board.Sayf("swept empty card dir %s", key)
	}

	if err != nil {
		p.board.Errorf(ctx, "sweep-empty", "  sweep empty: %v", err)
	}

	return sweepText(swept)
}

const jobCacheClean = "cache-clean"

// DiskCheck lists the file classes' failures. A cache budget is not judged while cache-clean is overdue, running or ended
// since the scan began, nor while the class awaits its clean or trim, up to diskuse.CleanWait.
func (p *Patrol) DiskCheck(ctx context.Context) ([]string, error) {
	scanStart := time.Now()

	res, err := p.ScanDisk(ctx)
	if err != nil {
		return nil, err
	}

	orphans, err := p.tracker.OrphanDirs(ctx, p.paths.Work)
	if err != nil {
		return nil, fmt.Errorf("disk check: %w", err)
	}

	largest := map[string][]diskuse.Entry{}

	for i := range p.cfg.DiskClasses {
		c := &p.cfg.DiskClasses[i]
		u := slices.IndexFunc(res.Classes, func(u diskuse.Usage) bool { return u.Class == c.Name })

		if c.ReportOnly || u < 0 || res.Classes[u].Bytes <= int64(c.Budget) {
			continue
		}

		if largest[c.Name], err = diskuse.Largest(ctx, p.DiskRoots(), res.Claimed[c.Name]); err != nil {
			return nil, fmt.Errorf("disk check: %w", err)
		}
	}

	at, err := p.diskJudged(ctx, scanStart)
	if err != nil {
		return nil, fmt.Errorf("disk check: %w", err)
	}

	return diskuse.Check(res, p.cfg.DiskClasses, largest, orphans, at), nil
}

// diskJudged reads when the cleaners of the file classes last ran before the scan.
func (p *Patrol) diskJudged(ctx context.Context, scanStart time.Time) (diskuse.Judged, error) {
	at := diskuse.Judged{Now: time.Now(), Grace: p.prunePace(), Pruned: map[string]time.Time{}}
	runs := jobrun.NewRepository(p.db)

	const team = "team-prune"

	for class, job := range map[string]string{
		diskuse.ClassLaunch:    "session-prune",
		diskuse.ClassAreaLogs:  team,
		diskuse.ClassAskLogs:   team,
		diskuse.ClassAreaShots: team,
		diskuse.ClassMake:      "store-prune",
	} {
		last, err := runs.LastDone(ctx, job, scanStart)
		if err != nil {
			return at, err
		}

		if !last.IsZero() {
			at.Pruned[class] = last
		}
	}

	last, err := runs.LastDone(ctx, jobCacheClean, scanStart)
	if err != nil {
		return at, err
	}

	at.CleanMissed = !last.IsZero() && at.Now.Sub(last) > p.cfg.Jobs[jobCacheClean].Every+at.Grace

	if at.CleanBusy, err = runs.Active(ctx, jobCacheClean, scanStart); err != nil {
		return at, err
	}

	at.Deferred, err = p.DeferredCleans(ctx, at.Now)

	return at, err
}

// DeferredCleans are the classes past budget less than diskuse.CleanWait with no clean since, or for a trim-only class no
// done cache-clean run.
func (p *Patrol) DeferredCleans(ctx context.Context, now time.Time) (map[string]bool, error) {
	samples := diskuse.NewRepository(p.db)
	deferred := map[string]bool{}

	for i := range p.cfg.DiskClasses {
		c := &p.cfg.DiskClasses[i]
		if len(c.Clean) == 0 && c.Trim <= 0 {
			continue
		}

		since, err := samples.PastSince(ctx, c.Name, int64(c.Budget))
		if err != nil {
			return nil, err
		}

		if since.IsZero() {
			deferred[c.Name] = true

			continue
		}

		if now.Sub(since) >= diskuse.CleanWait {
			continue
		}

		// A trim that removed nothing records no event.
		if len(c.Clean) == 0 {
			ran, runErr := jobrun.NewRepository(p.db).LastDone(ctx, jobCacheClean, now)
			if runErr != nil {
				return nil, runErr
			}

			deferred[c.Name] = ran.IsZero() || ran.Before(since)

			continue
		}

		var cleaned bool

		// A skip event carries a reason, a clean does not.
		err = p.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM event WHERE kind = ? AND at >= ?
			AND json_extract(payload, '$.class') = ? AND json_extract(payload, '$.reason') IS NULL)`,
			dashboard.PrunedKind("store"), since.Unix(), c.Name).Scan(&cleaned)
		if err != nil {
			return nil, fmt.Errorf("read the clean of %s: %w", c.Name, err)
		}

		deferred[c.Name] = !cleaned
	}

	return deferred, nil
}

// prunePace is the longest period of the prune jobs.
func (p *Patrol) prunePace() time.Duration {
	var pace time.Duration

	for _, id := range dashboard.PruneJobs(p.manifest) {
		pace = max(pace, p.cfg.Jobs[id].Every)
	}

	return pace
}

// Retention is the age from which the prune jobs remove the named disk class's entries.
func (p *Patrol) Retention(class string) time.Duration { return p.cfg.Retention(class) }

// The marks pruneMarks drops: the old one-shot ones, and the MR-keyed ones no part carries; URLs hold `_`, so no LIKE on them.
const (
	staleOneShotMarks = `FROM mark WHERE at < ? AND (name LIKE 'retried:%' OR name LIKE 'refused:%' OR name LIKE 'ci-told:%')`
	staleMRMarks      = `FROM mark WHERE at < ?
		 AND (substr(mark.name, 1, 9) = 'released:' OR substr(mark.name, 1, 5) = 'main:' OR substr(mark.name, 1, 7) = 'deploy:'
		   OR substr(mark.name, 1, 12) = 'auto-rebase:')
		 AND NOT EXISTS (SELECT 1 FROM item WHERE kind = 'part' AND mr <> ''
		   AND (mark.name = 'released:' || mr OR mark.name = 'main:' || mr OR mark.name = 'auto-rebase:' || mr
		     OR substr(mark.name, 1, length('deploy:' || mr || ':')) = 'deploy:' || mr || ':'))`
)

// countMarks counts the marks pruneMarks drops at now.
func (p *Patrol) countMarks(ctx context.Context, now time.Time, keep time.Duration) (int64, error) {
	var total int64

	for _, q := range []struct {
		from  string
		grace time.Duration
	}{{staleOneShotMarks, keep}, {staleMRMarks, min(p.cfg.MarkGrace, keep)}} {
		var n int64
		if err := p.db.QueryRowContext(ctx, `SELECT count(*) `+q.from, now.Add(-q.grace).Unix()).Scan(&n); err != nil {
			return 0, fmt.Errorf("count marks: %w", err)
		}

		total += n
	}

	return total, nil
}

// pruneMarks drops the marks countMarks counts.
func (p *Patrol) pruneMarks(ctx context.Context, keep time.Duration) error {
	now := time.Now()

	_, err := p.db.ExecContext(ctx, `DELETE `+staleOneShotMarks, now.Add(-keep).Unix())
	if err != nil {
		return fmt.Errorf("prune marks: %w", err)
	}

	_, err = p.db.ExecContext(ctx, `DELETE `+staleMRMarks, now.Add(-min(p.cfg.MarkGrace, keep)).Unix())
	if err != nil {
		return fmt.Errorf("prune MR marks: %w", err)
	}

	return nil
}

func (p *Patrol) refreshMRFlows(ctx context.Context) error {
	// A run with some MRs failed still returns the board of the rest.
	out, err := p.watcher.Run(ctx)
	if out == nil {
		return err
	}

	flowErr := errors.Join(err, p.release.MRFlows(ctx, out.MRs))

	same := false

	p.board.View(func(n *dashboard.Board) { same = sameList(n.Watch, out.Tasks) && sameList(n.MRs, out.MRs) })

	if !same {
		p.board.Update(func(n *dashboard.Board) { n.Watch, n.MRs = out.Tasks, out.MRs })
	}

	p.jobs[dispatch.JobMRFlows].every.Store(int64(p.mrsEvery(out)))

	p.releasesForMerged(out.All)

	// noPipelines goes last: it can wait on the runner's mutex, whatever its budget.
	err = paintSteps(ctx, p.cfg.UI.PaintTimeout,
		paintStep{"undraftReady", func(ctx context.Context) error { return p.undraftReady(ctx, out) }},
		paintStep{"SyncStages", p.tasks.SyncStages},
		paintStep{"noPipelines", func(ctx context.Context) error { return p.noPipelines(ctx, out) }},
	)
	if err != nil {
		p.board.Failf(ctx, "paint", "  paint: %v", err)
	}

	p.purgeDone(ctx)

	result := errors.Join(p.dispatch(ctx, out), flowErr)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.Join(errAnswered, result)
	}

	return result
}

// releasesForMerged runs releases when the mrs run saw a merged MR: it left the board and has no release row yet.
func (p *Patrol) releasesForMerged(mrs []mrwatch.MR) {
	if !slices.ContainsFunc(mrs, func(m mrwatch.MR) bool { return m.State == mrwatch.StateMerged }) {
		return
	}

	run := p.sched.RunNow
	// An mrs run passing a reload's hold takes releases through with it.
	if slices.Contains(p.sched.Through(), dispatch.JobMRFlows) {
		run = p.sched.RunThrough
	}

	_ = run(dispatch.JobReleaseRows)
}

type paintStep struct {
	name string
	run  func(context.Context) error
}

// paintSteps runs each step on its own budget, ctx's cancel ignored; a step that outlives it fails even with a nil error.
func paintSteps(ctx context.Context, budget time.Duration, steps ...paintStep) error {
	var errs []error

	took := make([]string, 0, len(steps))

	for _, s := range steps {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
		started := time.Now()
		err := s.run(sctx)

		// One unit: the journal's fingerprint masks digits only.
		took = append(took, fmt.Sprintf("%s %dms", s.name, time.Since(started).Milliseconds()))

		if err == nil {
			err = sctx.Err()
		}

		cancel()

		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.name, err))
		}
	}

	if len(errs) == 0 {
		return nil
	}

	// The times go first: a stored error is truncated from the end.
	return fmt.Errorf("took %s; %w", strings.Join(took, ", "), errors.Join(errs...))
}

// mrsEvery checks sooner while CI runs or something just changed, and rarely while every MR is a draft.
func (p *Patrol) mrsEvery(out *mrwatch.Output) time.Duration {
	cfg := p.cfg.Jobs[dispatch.JobMRFlows]
	busy, quiet := false, true

	for i := range out.Tasks {
		t := &out.Tasks[i]

		busy = busy || len(t.Events) > 0
	}

	for i := range out.MRs {
		m := &out.MRs[i]

		busy = busy || pipelineActive(m)
		quiet = quiet && m.Draft
	}

	switch {
	case busy:
		return cfg.Busy
	case quiet:
		return cfg.Quiet
	default:
		return cfg.Every
	}
}

func pipelineActive(m *mrwatch.MROut) bool {
	return m.Pipeline != nil && slices.Contains([]string{forgepkg.StatusRunning, forgepkg.StatusPending, forgepkg.StatusCreated}, *m.Pipeline)
}

// pollChecks runs the poll checks before a network job: a failed stop check fails the job with its output, a
// failed warn check is a problem on the page.
func (p *Patrol) pollChecks(ctx context.Context, network bool) error {
	if !network || p.checks == nil || len(*p.checks) == 0 {
		return nil
	}

	p.pollMu.Lock()
	defer p.pollMu.Unlock()

	if time.Since(p.pollAt) < time.Minute {
		return p.pollErr
	}

	warnings, err := p.checks.Before(ctx, checks.Poll)
	for _, w := range warnings {
		name, _, _ := strings.Cut(w, ":")
		p.board.Failf(ctx, "check:"+name, "check %s", w)
	}

	p.pollAt, p.pollErr = time.Now(), err

	return err
}

// undraftReady undrafts MRs a push drafted once CI passed or the branch has none; Undraft knows which were ready.
func (p *Patrol) undraftReady(ctx context.Context, out *mrwatch.Output) error {
	var errs []error

	for i := range out.All {
		m := &out.All[i]

		if m.Key == "" || !needsUndraft(m, func() bool { return p.tasks.RunsCI(ctx, m.Repo, m.Branch) }) {
			continue
		}

		if _, err := p.tasks.Undraft(ctx, m.Key, m.URL, m.FullSHA); err != nil {
			errs = append(errs, fmt.Errorf("undraft %s: %w", m.URL, err))
		}
	}

	return errors.Join(errs...)
}

// noPipelines ends the ci step of a part whose MR head has had no pipeline for the CI grace.
func (p *Patrol) noPipelines(ctx context.Context, out *mrwatch.Output) error {
	if p.runner == nil {
		return nil
	}

	var (
		entries repocfg.Entries
		loaded  bool
	)

	for i := range out.All {
		m := &out.All[i]

		if !noPipeline(m) {
			continue
		}

		if !loaded {
			var err error

			if entries, err = repocfg.LoadEntries(p.entriesPath()); err != nil {
				return err
			}

			loaded = true
		}

		entry, _ := entries.Of(m.Repo)

		p.runner.NoPipeline(ctx, m.URL, entry.CIOptional, p.cfg.CIGrace)
	}

	return nil
}

// noPipeline: an open keyed MR whose head has no pipeline.
func noPipeline(m *mrwatch.MR) bool {
	return m.State == mrwatch.StateOpened && m.Key != "" && (m.Pipeline == nil || m.PipelineSHA != m.FullSHA)
}

// needsUndraft: an open draft with a passed pipeline on its head, or with none where runsCI is false.
func needsUndraft(m *mrwatch.MR, runsCI func() bool) bool {
	if m.State != mrwatch.StateOpened || !m.Draft {
		return false
	}

	if m.CIPassed() {
		return true
	}

	return m.Pipeline == nil && !runsCI()
}
