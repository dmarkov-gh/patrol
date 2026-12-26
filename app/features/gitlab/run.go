package gitlab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"patrol/sdk"
	sdkmrs "patrol/sdk/mrs"
	"patrol/sdk/page"
	"patrol/sdk/repos"
	sdkrollouts "patrol/sdk/rollouts"
	sdktasks "patrol/sdk/tasks"
)

// Host is the facts and actions the module takes from the core.
type Host interface {
	page.Boards
	stores
	scheduling
	mrCore
}

type stores interface {
	Store(feature string) *sdk.Store
}

// scheduling is what the module asks of the jobs.
type scheduling interface {
	RunNow(ids ...string)
	// SetEvery sets the next interval of job.
	SetEvery(job string, d time.Duration)
	// PaceDeploys stores the next interval of job, a deploy job, and starts the others when a deploy begins.
	PaceDeploys(ctx context.Context, job string)
	// Through are the jobs passing a reload's hold.
	Through() []string
	// RunThrough runs job through a reload's hold.
	RunThrough(job string)
}

// mrCore is the core's part of the MR run.
type mrCore interface {
	Releaser() *sdkrollouts.Releaser
	// WatchMRs records what changed on the MRs; a run with some MRs failed still returns the rest.
	WatchMRs(ctx context.Context) (*sdkmrs.Output, error)
	// NoPipelineEnd ends the ci step of the part whose MR got no pipeline, nil without a runner.
	NoPipelineEnd() func(ctx context.Context, url string, optional bool, grace time.Duration) bool
	// PurgeDone purges the cards of the tasks done in Jira.
	PurgeDone(ctx context.Context)
	// DispatchEvents hands the foreman the MR events no part took.
	DispatchEvents(ctx context.Context, out *sdkmrs.Output) error
}

// Config is the parts and settings the module reads.
type Config struct {
	Tasks *sdktasks.Tasks
	// Every, Busy and Quiet are the intervals of the MR job.
	Every, Busy, Quiet time.Duration
	PaintTimeout       time.Duration
	CIGrace            time.Duration
	EventKeep          time.Duration
	GoneGrace          time.Duration
	// EntriesFile is the repositories' entries file.
	EntriesFile string
}

// GitLab is the module over a host.
type GitLab struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *GitLab { //nolint:gocritic // the config is handed over once, at start
	return &GitLab{h: h, c: c}
}

// Module is Declaration with the jobs' runs and the class's Keep, Held and Drop set.
func (g *GitLab) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		sdk.JobMRFlows:     g.refreshMRFlows,
		sdk.JobReleaseRows: g.refreshReleaseRows,
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	for i := range m.Reclaim {
		c := &m.Reclaim[i]
		c.Keep = cmp.Or(g.c.EventKeep, sdkmrs.EventRetention)
		c.Held = g.heldEvents
		c.Drop = g.dropEvents
	}

	return m
}

// ReleasesForMerged runs releases when the mrs run saw a merged MR: it left the board and has no release row yet.
func (g *GitLab) ReleasesForMerged(list []sdkmrs.MR) {
	if !slices.ContainsFunc(list, func(m sdkmrs.MR) bool { return m.State == sdkmrs.StateMerged }) {
		return
	}

	// An mrs run passing a reload's hold takes releases through with it.
	if slices.Contains(g.h.Through(), sdk.JobMRFlows) {
		g.h.RunThrough(sdk.JobReleaseRows)

		return
	}

	g.h.RunNow(sdk.JobReleaseRows)
}

func (g *GitLab) heldEvents(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
	n, err := sdkmrs.StaleEvents(ctx, g.h.Store(Name).Write(), g.c.GoneGrace, now, keep)

	return sdk.Held{Count: int(n)}, err
}

func (g *GitLab) dropEvents(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
	db := g.h.Store(Name).Write()

	n, err := sdkmrs.StaleEvents(ctx, db, g.c.GoneGrace, now, keep)
	if err != nil {
		return "", err
	}

	err = sdkmrs.PruneEvents(ctx, db, g.c.GoneGrace, now, keep)

	return sdk.SweepText(int(n), "old MR events"), err
}

func (g *GitLab) refreshMRFlows(ctx context.Context) error {
	// A run with some MRs failed still returns the board of the rest.
	out, err := g.h.WatchMRs(ctx)
	if out == nil {
		return err
	}

	flowErr := errors.Join(err, g.h.Releaser().MRFlows(ctx, out.MRs))

	same := false

	g.h.Board().View(func(n *page.Board) { same = sameList(n.Watch, out.Tasks) && sameList(n.MRs, out.MRs) })

	if !same {
		g.h.Board().Update(func(n *page.Board) { n.Watch, n.MRs = out.Tasks, out.MRs })
	}

	g.h.SetEvery(sdk.JobMRFlows, g.mrsEvery(out))

	g.ReleasesForMerged(out.All)

	// noPipelines goes last: it can wait on the runner's mutex, whatever its budget.
	err = paintSteps(ctx, g.c.PaintTimeout,
		paintStep{"undraftReady", func(ctx context.Context) error { return g.undraftReady(ctx, out) }},
		paintStep{"SyncStages", g.c.Tasks.SyncStages},
		paintStep{"noPipelines", func(ctx context.Context) error { return g.noPipelines(ctx, out) }},
	)
	if err != nil {
		g.h.Board().Failf(ctx, "paint", "  paint: %v", err)
	}

	g.h.PurgeDone(ctx)

	result := errors.Join(g.h.DispatchEvents(ctx, out), flowErr)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.Join(sdk.ErrAnswered, result)
	}

	return result
}

// sameList says a and b hold equal elements; nil equals empty.
func sameList[T any](a, b []T) bool {
	return slices.EqualFunc(a, b, func(x, y T) bool { return reflect.DeepEqual(x, y) })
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
func (g *GitLab) mrsEvery(out *sdkmrs.Output) time.Duration {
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
		return g.c.Busy
	case quiet:
		return g.c.Quiet
	default:
		return g.c.Every
	}
}

func pipelineActive(m *page.MR) bool {
	return m.Pipeline != nil && slices.Contains([]string{sdkmrs.StatusRunning, sdkmrs.StatusPending, sdkmrs.StatusCreated}, *m.Pipeline)
}

// undraftReady undrafts MRs a push drafted once CI passed or the branch has none; Undraft knows which were ready.
func (g *GitLab) undraftReady(ctx context.Context, out *sdkmrs.Output) error {
	var errs []error

	for i := range out.All {
		m := &out.All[i]

		if m.Key == "" || !needsUndraft(m, func() bool { return g.c.Tasks.RunsCI(ctx, m.Repo, m.Branch) }) {
			continue
		}

		if _, err := g.c.Tasks.Undraft(ctx, m.Key, m.URL, m.FullSHA); err != nil {
			errs = append(errs, fmt.Errorf("undraft %s: %w", m.URL, err))
		}
	}

	return errors.Join(errs...)
}

// noPipelines ends the ci step of a part whose MR head has had no pipeline for the CI grace.
func (g *GitLab) noPipelines(ctx context.Context, out *sdkmrs.Output) error {
	end := g.h.NoPipelineEnd()
	if end == nil {
		return nil
	}

	var (
		entries repos.Entries
		loaded  bool
	)

	for i := range out.All {
		m := &out.All[i]

		if !noPipeline(m) {
			continue
		}

		if !loaded {
			var err error

			if entries, err = repos.LoadEntries(g.c.EntriesFile); err != nil {
				return err
			}

			loaded = true
		}

		entry, _ := entries.Of(m.Repo)

		end(ctx, m.URL, entry.CIOptional, g.c.CIGrace)
	}

	return nil
}

// noPipeline: an open keyed MR whose head has no pipeline.
func noPipeline(m *sdkmrs.MR) bool {
	return m.State == sdkmrs.StateOpened && m.Key != "" && (m.Pipeline == nil || m.PipelineSHA != m.FullSHA)
}

// needsUndraft: an open draft with a passed pipeline on its head, or with none where runsCI is false.
func needsUndraft(m *sdkmrs.MR, runsCI func() bool) bool {
	if m.State != sdkmrs.StateOpened || !m.Draft {
		return false
	}

	if m.CIPassed() {
		return true
	}

	return m.Pipeline == nil && !runsCI()
}

// refreshReleaseRows publishes every merged MR of a card that prod does not run yet.
func (g *GitLab) refreshReleaseRows(ctx context.Context) error {
	var running map[string]map[string][]sdkrollouts.Runs

	g.h.Board().View(func(n *page.Board) { running = n.Running })

	rels, holds, noted, err := g.h.Releaser().CheckReleases(ctx, running)
	if rels == nil {
		return err
	}

	same := false

	g.h.Board().View(func(n *page.Board) {
		same = reflect.DeepEqual(n.Releases, rels) && reflect.DeepEqual(n.Holds, holds)
	})

	if !same {
		g.h.Board().Update(func(n *page.Board) {
			n.Releases = rels
			n.Holds = holds
		})
	}

	// The MRs run hands the notes to the HQs.
	if noted {
		g.h.RunNow(sdk.JobMRFlows)
	}

	g.h.PaceDeploys(ctx, sdk.JobReleaseRows)

	return err
}
