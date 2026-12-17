// Package issueflow drives the items: it grooms new issues, takes the next issue or part, runs each step the flow names
// in the item's own checkout, asks the user, lands or closes; the kind's leader hears only what it decides.
package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/area"
	"patrol/internal/awake"
	"patrol/internal/checkout"
	"patrol/internal/cmux"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/issueflow/checks"
	"patrol/internal/issueflow/land"
	"patrol/internal/partflow"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/reviewflow"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// Config is what patrol hands the runner; a nil interface takes its no-op.
type Config struct {
	Board    Board
	Gates    Gates
	Previews Previews
	Lands    Lands
	Asks     Asks
	Steps    Steps
	LaneHost LaneHost
	Pulls    Pulls
	// Proposals are the files the issue's coder proposed; nil: none.
	Proposals Proposals
	Part      partflow.Deps
	Review    reviewflow.Deps
	// PageFormat is the designer's line naming main's page, ADDR for host:port; "": a review prompt says nothing of it.
	PageFormat string
	// Tunables are the config values of the runner's waits and caps; a zero field takes its default.
	Tunables    Tunables
	StepTimeout time.Duration
	ChecksIdle  time.Duration        // a checks command that writes nothing for this long is killed; zero: never
	ContextSave int                  // percent of the window below which an issue's next code round resumes; zero: never
	Limits      flow.Limits          // an issue's, zero: flow.DefaultLimits
	PartLimits  flow.Limits          // a part's, zero: flow.DefaultLimits
	Slots       map[tracker.Kind]int // items of each kind with a step running at once, the issues' one pool
	Levels      *queue.Config        // the issues section: levels and the steps' limits; nil: queue.Default
	Protected   []string             // security.gate.protected names a lane proposal may also hold
	// Awake keeps the Mac awake while patrol works a step itself; nil: one over awake.Hold.
	Awake *awake.Keeper
}

type Runner struct {
	*engine.Engine

	// The engine's deps, state and locks, shared in place; see engine.Shared.
	paths    *paths.Paths
	t        *tracker.Store
	sessions Sessions

	board    Board
	gate     Gates
	previews Previews
	lands    Lands
	asks     Asks
	steps    Steps
	laneHost LaneHost
	pulls    Pulls
	part     *partflow.Flow
	review   *reviewflow.Flow

	idleSaid   map[int64]string // the step and reason last logged per idle issue; under mu
	pageFormat string
	tun        *Tunables
	proposals  Proposals
	ownTimeout time.Duration // tests only: bounds a make or checks step without the stale-step sweep
	protected  []string
	checks     *checks.Checks
	land       *land.Land

	// Facts in table notice, the maps their cache: told, flagged, dirtyTold, described, orphaned. Facts in memory only:
	// previewDelays, takeDelays; failedAt and apiRetried live in item_failure and step_retry. The rest is cache.
	mu          *sync.Mutex
	toldMu      *sync.Mutex
	told        map[int64]string        // the steward notice last sent per issue
	flagged     map[int64]string        // the problem last recorded per issue
	orphaned    map[int64]bool          // lanes whose missing history with main was reported; under toldMu
	dirtyTold   map[int64]string        // the dirty live local/ files last noted per issue
	described   map[int64]string        // the describe failure last reported per part
	unseated    map[int64]bool          // issues in work holding no slot: their next step takes one from the pool; under toldMu
	seatedRun   map[int64]bool          // issues that held a slot since their run last changed; under toldMu
	inflight    map[int64]bool          // items whose ship, post or lane work runs outside the tick; under mu
	landing     map[int64]bool          // issues whose land runs outside the tick; under mu
	moving      map[int64]bool          // issues whose lane moves onto main outside the tick; under mu
	tickPool    *pool                   // the issue pool of the advance in progress; under mu
	turnPool    *pool                   // the issue pool of the last advance, for its tick's intake and take; under mu
	tickHolds   []LimitHold             // the open issue steps the advance in progress read; nil: read anew; under mu
	readKept    []int64                 // the issues keeping a free slot from the move readSettled makes; under mu
	refreshed   map[int64]string        // the main head each issue's lane last moved onto outside the tick; under toldMu
	same        map[sameKey]int64       // sameReview's answers; under toldMu
	commitTimes map[string]int64        // the commit time of each sha unchangedSince read; under toldMu
	lanes       map[int64]laneRead      // each issue's last kept lane read; under toldMu
	reads       map[int64]*laneReading  // each issue's running lane read; under toldMu
	readEnds    map[int64]*laneReading  // lane reads done outside the tick, not yet settled under mu; under toldMu
	laneGen     map[int64]uint64        // bumped to drop a running read's result; under toldMu
	readErrs    map[int64]bool          // issues whose last lane read outside the tick failed; under toldMu
	prebuilt    map[int64]builtAt       // the lane state each issue's preview was built at outside the tick; under toldMu
	served      map[int64]servedPreview // each issue's pages served with that build, for its next step; under toldMu
	sweeps      map[int64]sweepResult   // each issue's sweep run on that build, for its next design step; under toldMu
	building    map[int64]*previewRun   // each issue's running preview build, outside the tick; under toldMu
	preparing   map[int64]*lanePrep     // each issue's running lane module run, outside the tick; under toldMu
	replaying   map[int64]bool          // issues whose gate replay runs outside the tick; under toldMu
	// replayDelays is when each issue's interrupted or unstored gate replay may run again; under toldMu.
	replayDelays map[int64]landDelay
	// previewDelays is when each issue's failed preview may be tried again; under toldMu.
	previewDelays map[int64]previewDelay
	takeDelays    map[int64]landDelay // when an issue's failed take may run again; under toldMu
	order         []int64             // the last tick's queue order; under mu
	ticketLeft    map[int64]bool      // the last sort's ticketLeavers; under mu
	checksPrep    map[int64]bool      // issues whose checks wait for their lane's git work or its read; under mu
	landWait      map[int64]bool      // this tick's lands waiting for another issue's land; under mu
	leadWaits     map[int64]bool      // issues waiting for the land ticket behind a lane read; under mu
	landKept      map[int64]bool      // the land waits last stored; under mu
	landWrote     bool                // one such store succeeded since the start; under mu
	limitHolds    []LimitHold         // what took the steps' own limits after the last tick; under toldMu
	limitWaits    []int64             // the issues waiting for their step's limit after the last tick; under toldMu
	askWait       map[int64]string    // the user's open before:* ask each held issue waits for; under toldMu
	mainHeld      map[int64]bool      // issues held while main fails their checks; they free their slot; under toldMu
	breakage      []int64             // the open breakage issues as the last tick read them; under toldMu
	breakTake     bool                // one of them holds the others' takes; under toldMu
	breakLand     bool                // one of them holds the others' lands; under toldMu
	breakDeps     []int64             // the issues those wait on as deps, which go on beside them; under toldMu
	mainDeps      []int64             // the deps the open main fixes wait on; under toldMu
	breakHeld     map[int64]bool      // issues held while a breakage is open, a breakage's taken yielders among them; under toldMu
	removing      sync.Map            // issue id -> *sync.Mutex
	flights       *supervise.Node

	leaderHeld bool // the last tick took no issue for a resumed one waiting for the steward; under toldMu

	laneReader func(context.Context, *flow.Input) error // readLane but in tests

	endReader engine.EndReader // readEnd but in tests

	// addLane is checkout.Add but in tests.
	addLane func(ctx context.Context, repoDir, dir string, k checkout.Kind, branch, start string) error

	claimsRestored bool // a tick read the conflicts and the claim from the step history; under mu
}

// Build is the one runner of the loop and the CLI; c may leave any dependency nil for its no-op.
func Build(p *paths.Paths, t *tracker.Store, s Sessions, c *Config) *Runner {
	defaults := DefaultTunables()
	e := engine.Build(p, t, s, &engine.Config{Board: c.Board, Gates: c.Gates, Asks: c.Asks, Steps: c.Steps,
		Tunables: c.Tunables.WithDefaults(&defaults), Limits: c.Limits, PartLimits: c.PartLimits, Slots: c.Slots,
		Awake: c.Awake, Levels: c.Levels, StepTimeout: c.StepTimeout, ContextSave: c.ContextSave})
	sh := e.Shared()
	mu, toldMu := e.Locks()

	r := &Runner{
		Engine: e,
		paths:  sh.Paths, t: sh.Store, sessions: sh.Sessions, mu: mu, toldMu: toldMu, flights: sh.Flights,
		board: sh.Board, gate: sh.Gates, previews: c.Previews, lands: c.Lands, asks: sh.Asks, steps: sh.Steps,
		laneHost: c.LaneHost, pulls: c.Pulls,
		pageFormat: c.PageFormat, tun: sh.Tunables,
		told: sh.Told, flagged: sh.Flagged, orphaned: sh.Orphaned, dirtyTold: sh.DirtyTold,
		described: sh.Described, inflight: sh.Inflight,
		idleSaid:  map[int64]string{},
		proposals: c.Proposals,
		protected: c.Protected,
		landing:   map[int64]bool{}, preparing: map[int64]*lanePrep{}, unseated: map[int64]bool{},
		moving: map[int64]bool{}, refreshed: map[int64]string{},
		same: map[sameKey]int64{}, building: map[int64]*previewRun{}, replaying: map[int64]bool{},
		replayDelays: map[int64]landDelay{},
		prebuilt:     map[int64]builtAt{}, served: map[int64]servedPreview{},
		sweeps: map[int64]sweepResult{}, lanes: map[int64]laneRead{},
		reads: map[int64]*laneReading{}, readEnds: map[int64]*laneReading{}, laneGen: map[int64]uint64{}, readErrs: map[int64]bool{},
		landWait:  map[int64]bool{},
		leadWaits: map[int64]bool{}, checksPrep: map[int64]bool{},
		mainHeld: map[int64]bool{}, breakHeld: map[int64]bool{},
		seatedRun: map[int64]bool{},
		askWait:   map[int64]string{}, previewDelays: map[int64]previewDelay{},
		takeDelays: map[int64]landDelay{},
	}

	r.noOps()
	e.SetProposals(r.proposals)
	r.checks = checks.New(e, checksHost{r}, c.ChecksIdle)
	r.land = land.New(e, landHost{r}, landChecks{r}, r.lands)
	r.land.SetProposals(r.proposals)
	r.laneReader = r.readLane
	r.endReader = r.readEnd
	r.addLane = checkout.Add
	r.setPart(&c.Part)
	r.review = reviewflow.New(r.ReviewHost(), c.Review)
	e.Handle(tracker.KindReview, r.review)
	e.HandleIssues(issueHooks{r}, issueCheckout{r})

	return r
}

// DropAwake ends the runner's hold on the Mac and takes none until resume.
func (r *Runner) DropAwake() (resume func()) { return r.Keeper.Drop() }

// SetProposals sets the store the issues' proposals are read from and settled in.
func (r *Runner) SetProposals(p Proposals) {
	r.proposals = p
	r.Engine.SetProposals(p)
	r.land.SetProposals(p)
}

const keyBuildFailed = "runner-build-failed"

// ReloadFailed sends each landed breakage the running patrol lacks back to work with reason; the flow then hands it to
// the steward.
func (r *Runner) ReloadFailed(ctx context.Context, reason string) {
	if r.t == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	landed, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: []tracker.State{tracker.StateLanded}})
	if err != nil {
		r.errorf(ctx, keyBuildFailed, err, "steward: failed reload: %v", err)

		return
	}

	moved := false

	for k := range landed {
		moved = r.failBuild(ctx, &landed[k], reason) || moved
	}

	if moved {
		r.wake()
	}
}

// Take puts a groomed or waiting issue, or a new part, to work in its checkout; the issue holds no slot until a step.
func (r *Runner) Take(ctx context.Context, i *tracker.Item) error {
	if i.Kind == tracker.KindPart {
		if _, err := r.Parts().Shape(ctx, i); err != nil {
			return err
		}
	}

	if err := r.checkOut(ctx, i); err != nil {
		return err
	}

	if i.Kind == tracker.KindIssue {
		r.unseat(i.ID)
		r.dropTakeDelay(i.ID)
		r.DropMove(i.ID)
	}

	if _, err := os.Stat(r.sketchPendingDir(i.ID)); err == nil && i.Kind == tracker.KindIssue {
		if rerr := r.recordSketch(ctx, i); rerr != nil {
			return rerr
		}
	}

	r.sayf("%s: took #%d %s", tracker.LeaderOf(i.Kind), i.ID, i.Title)
	r.wake()

	return nil
}

// pool is one tick's issue slots, issues.parallel of them.
type pool struct {
	limit, used int
	ids         []int64          // the issues holding a slot
	out         []int64          // the issues in work holding none
	waits       int              // the issue steps that wait for a slot this tick
	reserved    []int64          // the issues whose pending reads ahead in the queue each keep a free slot
	stepping    map[int64]string // the step open of each item with one as the tick began
	takers      []int64          // the issues that take a slot ahead of the queue this tick, started ones included
	started     []int64          // the slot waiters the user started, which take the next slot ahead of the queue
}

// takerWaits says a taker holds no slot: no other issue takes a free one.
func (p *pool) takerWaits() bool {
	return slices.ContainsFunc(p.takers, func(id int64) bool { return !p.holds(id) })
}

// firstWaits says a taker or a started slot waiter waits for a slot.
func (p *pool) firstWaits() bool { return p.takerWaits() || len(p.started) > 0 }

// goesFirst says id may take a free slot while firstWaits.
func (p *pool) goesFirst(id int64) bool {
	return slices.Contains(p.takers, id) || slices.Contains(p.started, id)
}

// waitingTakers are the takers that hold no slot.
func (p *pool) waitingTakers() []int64 {
	return slices.DeleteFunc(slices.Clone(p.takers), p.holds)
}

// keptFor names the issues the free slots are kept from id for, nil when id may take one.
func (p *pool) keptFor(id int64) []int64 {
	switch {
	case p.free() == 0:
		return nil
	case p.firstWaits() && !p.goesFirst(id):
		return p.waitingTakers()
	case p.free() <= len(p.reserved):
		return p.reserved
	}

	return nil
}

// take seats id while a slot is free.
func (p *pool) take(id int64) bool {
	if p.free() == 0 {
		return false
	}

	p.used++
	p.ids = append(p.ids, id)

	return true
}

func (p *pool) free() int { return max(p.limit-p.used, 0) }

func (p *pool) holds(id int64) bool { return slices.Contains(p.ids, id) }

func (p *pool) release(id int64) {
	if k := slices.Index(p.ids, id); k >= 0 {
		p.ids = slices.Delete(p.ids, k, k+1)
		p.used--
	}
}

// open says the pool has a free slot and no issue step waits for one.
func (p *pool) open() bool { return p.free() > 0 && p.waits == 0 }

// takes says a take may seat an issue: the pool is open, or a taker waits and a slot is free.
func (p *pool) takes() bool { return p.open() || p.firstWaits() && p.free() > 0 }

// Input is what the flow reads of an issue now.
func (r *Runner) Input(ctx context.Context, i *tracker.Item) (*flow.Input, error) {
	return r.inputWith(ctx, i, r.laneSnapshot)
}

// Close settles an open item as wontfix with the reason, its steps stopped and its checkout removed.
func (r *Runner) Close(ctx context.Context, id int64, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if err := r.laneFlight(ctx, id); err != nil {
		return err
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	return r.CloseItem(ctx, &i, tracker.StateWontfix, reason)
}

// Merge closes an issue into another one, its steps stopped and its worktree removed; the other gets its approvals and,
// as a comment, its mergeText and carriedText. A target past its code step or one approvalsFit refuses changes nothing.
func (r *Runner) Merge(ctx context.Context, id, into int64, actor string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.t.CanMerge(ctx, id, into); err != nil {
		return err
	}

	done, err := r.codeDone(ctx, into)
	if err != nil {
		return err
	}

	if done {
		return fmt.Errorf("%w: the code step of #%d is done, so #%d stays its own issue", tracker.ErrState, into, id)
	}

	if ferr := r.laneFlight(ctx, id); ferr != nil {
		return ferr
	}

	from, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if aerr := r.approvalsFit(ctx, &from, into); aerr != nil {
		return aerr
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	return r.carryInto(ctx, &from, into, actor)
}

// MergeGrouped is Merge of a theme group's issue: refused, changing nothing, unless CanGroup allows the pair and neither
// has an open step ask; the comment on `into` is text, then the mergeText.
func (r *Runner) MergeGrouped(ctx context.Context, id, into int64, actor, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.t.CanGroup(ctx, id, into, GroupLevels(r.lvl())); err != nil {
		return err
	}

	if err := r.t.CanMerge(ctx, id, into); err != nil {
		return err
	}

	if err := r.noStepAsks(ctx, id, into); err != nil {
		return err
	}

	if err := r.laneFlight(ctx, id); err != nil {
		return err
	}

	if err := r.stopSteps(ctx, id); err != nil {
		return err
	}

	source, err := r.mergeText(ctx, id)
	if err != nil {
		return err
	}

	return r.mergeInto(ctx, id, into, actor, strings.TrimSpace(text+"\n\n"+source))
}

// ClosePart settles an open part with no MR as wontfix for the user: its steps stop and its worktree goes with the
// uncommitted edits, the branch staying.
func (r *Runner) ClosePart(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case i.Kind != tracker.KindPart || !i.Open():
		return fmt.Errorf("%w: #%d is no open part", tracker.ErrState, id)
	case i.MR != "":
		return fmt.Errorf("%w: #%d has the MR %s", ErrHasMR, id, i.MR)
	}

	for _, step := range []func() error{
		func() error { return r.laneFlight(ctx, id) },
		func() error { return r.noFlight(ctx, id) },
		func() error { return r.stopSteps(ctx, id) },
		func() error { return r.part.Discard(ctx, &i) },
	} {
		if serr := step(); serr != nil {
			return serr
		}
	}

	return r.CloseItem(ctx, &i, tracker.StateWontfix, "The user closed the part.")
}

// toWork moves the item to working; an issue waiting for a slot keeps its attempt.
func toWork(ctx context.Context, t *tracker.Store, i *tracker.Item) error {
	if slotWaiter(i) {
		return t.ResumeSlot(ctx, i.ID)
	}

	return t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{})
}

// AmendPart amends the part; one that now waits on a dependency has its open steps stopped.
func (r *Runner) AmendPart(ctx context.Context, id int64, actor string, spec *tracker.PartSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.laneFlight(ctx, id); err != nil {
		return err
	}

	if err := r.t.AmendPart(ctx, id, actor, spec); err != nil {
		return err
	}

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitDep {
		return nil
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	r.forget(ctx, id)

	return nil
}

// landReloadAnswered says the newest answered ask was a Land with the reload toggle on.
func landReloadAnswered(asks []tracker.Ask) bool {
	a := flow.NewestAnswer(asks)

	return a != nil && landAnswer(a) && a.AnswerKey == flow.KeyLandReload
}

func landAnswer(a *tracker.Ask) bool {
	return slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Key == a.AnswerKey && o.Action == tracker.ActLand })
}

// named says the question carries the reason's line and every one of its items.
func named(question string, r *flow.Reason) bool {
	return strings.Contains(question, engine.ReasonTexts()[r.Kind]) &&
		!slices.ContainsFunc(r.Items, func(it string) bool { return !strings.Contains(question, it) })
}

// RejectProposal cancels the issue's waiting lane proposal and puts its file back to main's, or removes it.
func (r *Runner) RejectProposal(ctx context.Context, id, prop int64, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.proposals == nil {
		return errNoProposals
	}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return err
	}

	if slices.ContainsFunc(open, func(st tracker.Step) bool { return st.Item == id }) {
		return fmt.Errorf("%w: #%d", errStepRunning, id)
	}

	r.endRead(id)

	wt := r.Worktree(id)
	if files := r.unmerged(ctx, wt); len(files) > 0 {
		return fmt.Errorf("%w: %s", errTreeConflict, strings.Join(files, ", "))
	}

	_, err = r.proposals.RejectLane(ctx, id, prop, reason, func(p *proposal.Proposal) error {
		if _, serr := os.Stat(filepath.Join(wt, ".git")); errors.Is(serr, os.ErrNotExist) {
			return nil
		}

		return restorePath(ctx, wt, p.Path)
	})
	if err == nil {
		r.wake()
	}

	return err
}

// Unplanned are the files of files that neither the item's plans of the attempt, else its groom, nor the generated,
// lock and test rules cover, and the step that can plan them: plan when the shape plans, else groom.
func (r *Runner) Unplanned(ctx context.Context, id int64, files []string) (unplanned []string, step string, err error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return nil, "", err
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return nil, "", err
	}

	for _, f := range contract.Outside(files, tracker.PlannedPaths(steps, i.Files), contract.Generated(os.DirFS(r.checkout(i.Kind).Dir(&i)))) {
		unplanned = append(unplanned, f.Path)
	}

	step = tracker.StepGroom
	if i.Shape.Plan {
		step = tracker.StepPlan
	}

	return unplanned, step, nil
}

// writeList writes head and lines as a list; nothing for no lines.
func writeList(b *strings.Builder, head string, lines []string) {
	if len(lines) > 0 {
		fmt.Fprintf(b, "%s:\n- %s\n", head, strings.Join(lines, "\n- "))
	}
}

// GroupLevels is what grouping reads of c: a level with holds never groups.
func GroupLevels(c *queue.Config) tracker.GroupLevels {
	return tracker.GroupLevels{Rank: c.Rank, Alone: func(name string) bool { return len(c.Of(name).Holds) > 0 }}
}

// RetryRefused says why a retry of the issue's step is refused, "" when it is allowed; it reads the item, its steps and asks.
func (r *Runner) RetryRefused(ctx context.Context, id int64, step string) (string, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return "", err
	}

	if i.Kind != tracker.KindIssue {
		return "", nil
	}

	in := &flow.Input{Item: i, Limits: r.FlowLimits(tracker.KindIssue)}

	if in.Steps, err = r.t.Steps(ctx, id, 0); err != nil {
		return "", err
	}

	in.Steps = withoutBatch(in.Steps)

	if in.Past, err = r.t.PastChecks(ctx, id, i.Attempt); err != nil {
		return "", err
	}

	if in.Asks, err = r.t.Asks(ctx, id); err != nil {
		return "", err
	}

	return flow.RetryRefused(in, step), nil
}

// cardText is what a merged card asks of the issue that takes it.
func cardText(g *tracker.Groom) string {
	var b strings.Builder

	fixes := make([]string, 0, len(g.Fix))
	for _, f := range g.Fix {
		fixes = append(fixes, f.Path+": "+f.Change)
	}

	tests := make([]string, 0, len(g.Tests))
	for _, t := range g.Tests {
		tests = append(tests, t.Name+": "+t.Covers)
	}

	writeList(&b, "done_when", g.DoneWhen)
	writeList(&b, "fix", fixes)
	writeList(&b, "tests", tests)
	writeList(&b, "not_doing", g.NotDoing)
	writeList(&b, "asks", g.Asks)

	return b.String()
}

// Held is why each issue the flow handed to the steward waits for it.
func (r *Runner) Held() map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return maps.Clone(r.told)
}

var (
	ErrHasMR = errors.New("the part has an MR")
	// ErrAskOffRefused marks an ask-off the instruction's rules refused, which loses nothing of the step.
	ErrAskOffRefused = engine.ErrAskOffRefused

	errStepRunning  = errors.New("a step of the issue runs")
	errTreeConflict = errors.New("the issue's worktree has a conflict")
	errNoProposals  = errors.New("the runner has no proposals")
)

type refusedAskOffError struct{ err error }

func (e refusedAskOffError) Error() string { return e.err.Error() }

func (e refusedAskOffError) Unwrap() []error { return []error{e.err, ErrAskOffRefused} }

// RefusedAskOff marks err as an ask-off refused by the instruction's rules; its text stays.
func RefusedAskOff(err error) error { return refusedAskOffError{err} }

// LimitHolds is what takes the steps' own limits, Item 0 being main's warm run, and the issues waiting for one, as of the
// last tick.
func (r *Runner) LimitHolds() (holders []LimitHold, waiting []int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return slices.Clone(r.limitHolds), slices.Clone(r.limitWaits)
}

// SlotHolders are the issues holding a slot, as of the last tick; Slots counts them as busy.
func (r *Runner) SlotHolders() []int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return slices.Clone(r.Holders)
}

// Breakage are the open breakage issues as the last tick read them.
func (r *Runner) Breakage() []int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return slices.Clone(r.breakage)
}

// HeldFor maps each issue of list an open breakage keeps waiting to the breakage ids: held with its next move frozen,
// or groomed or waiting for a slot and not admitted; one the user holds or stopped is absent.
func (r *Runner) HeldFor(list []tracker.Item) map[int64][]int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	out := map[int64][]int64{}

	for k := range list {
		i := &list[k]
		if i.Kind != tracker.KindIssue || i.Run == tracker.RunStop || r.exempt(i) {
			continue
		}

		if r.heldNow(i) {
			out[i.ID] = slices.Clone(r.breakage)
		}
	}

	return out
}

// AskWaits is the user's open before:* ask each held issue waits for, as of its last move.
func (r *Runner) AskWaits() map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return maps.Clone(r.askWait)
}

// PreviewBuilds is the step each issue's running preview build is for.
func (r *Runner) PreviewBuilds() map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	out := make(map[int64]string, len(r.building))
	for id, b := range r.building {
		out[id] = b.step
	}

	return out
}

// SetRun sets the user's run of an issue or review; a part follows its task's run, so it is refused.
func (r *Runner) SetRun(ctx context.Context, id int64, run tracker.Run) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind == tracker.KindPart {
		return fmt.Errorf("%w: #%d is a part, its task's run governs it", tracker.ErrState, id)
	}

	if serr := r.t.SetRun(ctx, id, tracker.AuthorUser, run); serr != nil {
		return serr
	}

	r.toldMu.Lock()
	delete(r.seatedRun, id)
	r.toldMu.Unlock()

	r.dropTakeDelay(id)
	r.wake()

	return nil
}

// Drop puts an issue in work, or a done or wontfix one, back to groomed, a part back to new, its checkout removed.
func (r *Runner) Drop(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	return r.drop(ctx, &i)
}

// AnswerItemAsk answers the issue's ask through answer: an approval's goes on, reworks or closes the issue; another
// refused or replied before: ask becomes the user's comment.
func (r *Runner) AnswerItemAsk(
	ctx context.Context, item, ask int64, bind, verdict, text string, answer func(context.Context) error,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := answer(ctx); err != nil {
		return err
	}

	defer r.wake()

	i, err := r.t.Get(ctx, item)
	if err != nil {
		return err
	}

	if a := i.Approving(bind); a != nil && a.Open && a.Ask == ask {
		return r.answerApproval(ctx, item, bind, tracker.AuthorUser, approvalAnswer(verdict), text)
	}

	open := i.State == tracker.StateWorking || i.State == tracker.StateAsking
	if !open || verdict == area.VerdictDone || !strings.HasPrefix(bind, tracker.BindBefore) {
		return nil
	}

	_, err = r.t.AddComment(ctx, item, tracker.AuthorUser, cmp.Or(text, "Refused the ask bound "+bind+"."), 0)

	return err
}

// drop is Drop under mu.
func (r *Runner) drop(ctx context.Context, i *tracker.Item) error {
	id := i.ID

	if err := r.laneFlight(ctx, id); err != nil {
		return err
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	back := tracker.StateGroomed
	if i.Kind != tracker.KindIssue {
		back = tracker.StateNew
	}

	if serr := r.t.SetState(ctx, id, tracker.RolePatrol, back, tracker.Waiting{}); serr != nil {
		return serr
	}

	r.forget(ctx, id)

	if i.Kind == tracker.KindIssue {
		if derr := r.dropProposals(ctx, id, "the issue went back to groomed"); derr != nil {
			return derr
		}
	}

	return r.checkout(i.Kind).Remove(ctx, i)
}

// setPart builds the part flow on d.
func (r *Runner) setPart(d *partflow.Deps) {
	deps := *d
	r.part = partflow.New(r.PartHost(), &deps)
	r.Handle(tracker.KindPart, r.part)
	r.MakeAfterReview = deps.MakeAfterReview
}

// noOps fills each dependency Build was not given with its no-op.
func (r *Runner) noOps() {
	if r.board == nil {
		r.board = NoBoard{}
	}

	if r.gate == nil {
		r.gate = NoGates{}
	}

	if r.previews == nil {
		r.previews = NoPreviews{}
	}

	if r.lands == nil {
		r.lands = NoLands{}
	}

	if r.asks == nil {
		r.asks = NoAsks{}
	}

	if r.steps == nil {
		r.steps = NoSteps{}
	}

	if r.laneHost == nil {
		r.laneHost = NoLaneHost{}
	}

	if r.pulls == nil {
		r.pulls = noPulls{}
	}
}

// inputWith is Input with an issue's lane read by tree.
func (r *Runner) inputWith(ctx context.Context, i *tracker.Item, tree func(context.Context, *flow.Input) error) (*flow.Input, error) {
	if i.Kind != tracker.KindIssue {
		return r.ItemInput(ctx, i)
	}

	return r.InputWith(ctx, i, r.issueFacts, tree)
}

// takeOrAway takes an issue at once, a part or review through the engine; fail handles an error.
func (r *Runner) takeOrAway(ctx context.Context, i *tracker.Item, fail func(context.Context, error)) {
	if i.Kind != tracker.KindIssue {
		r.TakeOrAway(ctx, i, fail)

		return
	}

	defer r.TickMove("take", i.Kind, i.ID, time.Now())

	if err := r.Take(ctx, i); err != nil {
		fail(ctx, err)
	}
}

// takeUser is Take for the user's command: an error before a part's or review's checkout flight starts is returned, a
// later one is logged.
func (r *Runner) takeUser(ctx context.Context, i *tracker.Item) error {
	if i.Kind != tracker.KindIssue {
		return r.TakeUser(ctx, i)
	}

	var first error

	r.takeOrAway(ctx, i, func(_ context.Context, err error) { first = err })

	return first
}

// takeIssue takes the next issue: a started slot waiter, a started groomed one, a waiting taker, then as the intake
// goes, a groomed non-taker only while the pool is open. Each is taken only into a free slot, which it holds at once.
func (r *Runner) takeIssue(ctx context.Context, list []tracker.Item, issues *pool, leaderHold bool) int64 {
	free := issues.takes()
	room := func(id int64) bool { return r.hasSlotFor(id, issues) }

	var took int64

	started := r.startedGroomed(list, room)

	switch {
	case len(issues.started) > 0:
		took = r.takeStarted(ctx, list, issues, free && !leaderHold)
	case started != nil:
		took = r.takeStartedGroomed(ctx, started, !leaderHold)
	case r.Paused(ctx, tracker.KindIssue):
		took = r.takePaused(ctx, list, free, leaderHold)
	case !leaderHold:
		took = r.takeIssueNext(ctx, list, free, func(id int64) bool {
			return room(id) && (issues.open() || slices.Contains(issues.takers, id))
		}, issues.waitingTakers())
	}

	r.seatTaken(issues, took)

	return took
}

// seatTaken seats a taken issue in the free slot it was taken into.
func (r *Runner) seatTaken(issues *pool, id int64) {
	if id != 0 && issues.take(id) {
		r.seated(id)
	}
}

// takeStarted resumes the first slot waiter the user started, past the intake and the steward's pick, while may.
func (r *Runner) takeStarted(ctx context.Context, list []tracker.Item, issues *pool, may bool) int64 {
	if !may {
		return 0
	}

	return r.resumeSlotWaiter(ctx, list, func(i *tracker.Item) bool { return slices.Contains(issues.started, i.ID) })
}

// startedGroomed is the first groomed issue in level order the user started, the intake may take and room admits, nil
// for none.
func (r *Runner) startedGroomed(list []tracker.Item, room func(id int64) bool) *tracker.Item {
	sorted := slices.SortedStableFunc(slices.Values(list), r.levelOrder(list))
	for k := range sorted {
		if i := &sorted[k]; i.Kind == tracker.KindIssue && i.Run == tracker.RunStart && r.intakeMay(i) && room(i.ID) &&
			!r.takeDelayed(i) {
			return i
		}
	}

	return nil
}

// takeStartedGroomed takes the started groomed issue past the intake while may.
func (r *Runner) takeStartedGroomed(ctx context.Context, i *tracker.Item, may bool) int64 {
	if !may || !r.takeOne(ctx, i) {
		return 0
	}

	return i.ID
}

// takePaused resumes a startable slot waiter while the issue intake is paused.
func (r *Runner) takePaused(ctx context.Context, list []tracker.Item, free, leaderHold bool) int64 {
	if !free || leaderHold {
		return 0
	}

	return r.resumeSlotWaiter(ctx, list, func(i *tracker.Item) bool { return r.startableWaiter(ctx, i) })
}

// noFlight refuses an item whose patrol-run step (a ship, post or make) is open: no session ends it.
func (r *Runner) noFlight(ctx context.Context, id int64) error {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return fmt.Errorf("open steps: %w", err)
	}

	if k := slices.IndexFunc(open, func(st tracker.Step) bool { return st.Item == id && st.Role == tracker.RolePatrol }); k >= 0 {
		return fmt.Errorf("%w: #%d runs %s", ErrFlight, id, open[k].Step)
	}

	return nil
}

// laneSnapshot is treeFrom with an issue lane's read of git kept while its laneKey stays.
func (r *Runner) laneSnapshot(ctx context.Context, in *flow.Input) error {
	return r.treeFrom(ctx, in, r.keptLane)
}

// treeFrom reads an issue's lane by read: its conflict, else its change and what an answered Land covered of it.
func (r *Runner) treeFrom(ctx context.Context, in *flow.Input, read func(context.Context, *flow.Input) error) error {
	if in.Item.State == tracker.StateLanded {
		return nil
	}

	if err := read(ctx, in); err != nil || len(in.Conflict) > 0 {
		return err
	}

	gateReplayOf(in)
	in.Approved, in.Carried = r.approvedOf(ctx, in)
	in.LandReload = landReloadAnswered(in.Asks)

	return nil
}

// conflictOf reads the checkout's unmerged files; an issue lane sharing no history with main is replanted first.
func (r *Runner) conflictOf(ctx context.Context, in *flow.Input) (err error) {
	i := &in.Item

	if in.Conflict = r.unmerged(ctx, r.checkout(i.Kind).Dir(i)); len(in.Conflict) > 0 || i.Kind != tracker.KindIssue {
		return nil
	}

	in.Conflict, err = r.relate(ctx, i.ID)

	return err
}

// checkOut makes the item's checkout and moves it to working, in the attempt it left when its stopped check goes on.
func (r *Runner) checkOut(ctx context.Context, i *tracker.Item) error {
	// create replaces a missing worktree with one that lacks the edits.
	_, serr := os.Stat(filepath.Join(r.Worktree(i.ID), ".git"))

	if err := r.checkout(i.Kind).Create(ctx, i); err != nil {
		return err
	}

	if serr == nil && i.Kind == tracker.KindIssue && !i.Shape.Pull && i.State == tracker.StateGroomed && i.Attempt > 0 {
		goesOn, err := r.goesOn(ctx, i)
		if err != nil {
			return err
		}

		if goesOn {
			return r.t.ResumeStopped(ctx, i.ID)
		}
	}

	return toWork(ctx, r.t, i)
}

// goesOn says the lane still holds the edits and the card of the attempt's stopped check.
func (r *Runner) goesOn(ctx context.Context, i *tracker.Item) (bool, error) {
	// laneEmpty stages everything, which marks a conflict resolved.
	if wt := r.Worktree(i.ID); len(r.unmerged(ctx, wt)) == 0 {
		if empty, err := r.laneEmpty(ctx, wt); err != nil || empty {
			return false, err
		}
	}

	in, err := r.attemptInput(ctx, i)
	if err != nil {
		return false, err
	}

	since, ok := flow.Resumes(in)
	if !ok {
		return false, nil
	}

	return r.t.CardKept(ctx, i.ID, since)
}

// attemptInput is what flow.Resumes reads; Input would replant the lane.
func (r *Runner) attemptInput(ctx context.Context, i *tracker.Item) (*flow.Input, error) {
	in := &flow.Input{Item: *i}

	var err error

	if in.Steps, err = r.t.Steps(ctx, i.ID, 0); err != nil {
		return nil, err
	}

	if in.Asks, err = r.t.Asks(ctx, i.ID); err != nil {
		return nil, err
	}

	if rerr := engine.Retries(ctx, r.t, in); rerr != nil {
		return nil, rerr
	}

	in.Comments, err = r.t.Comments(ctx, i.ID)

	return in, err
}

// issueFacts drop the land batch runs from the issue's steps and read its level's reload, checks retry, newest accept,
// build state, step asks, pull request and the files outside git its land writes.
func (r *Runner) issueFacts(ctx context.Context, in *flow.Input, _ []tracker.Step) (err error) {
	in.Steps = withoutBatch(in.Steps)
	in.LevelReload = r.lvl().Of(in.Item.Level).Reload

	if in.ChecksRetriedAfter, err = r.t.ChecksRetriedAfter(ctx, in.Item.ID); err != nil {
		return err
	}

	if in.Accepted, err = r.t.Accepted(ctx, in.Item.ID); err != nil {
		return err
	}

	if berr := r.buildState(ctx, in); berr != nil {
		return berr
	}

	if in.StepAsks, err = r.openStepAsks(ctx, &in.Item); err != nil {
		return err
	}

	if in.Item.Shape.Pull {
		if in.Pull, err = r.t.PullOf(ctx, in.Item.ID); err != nil {
			return err
		}
	}

	if r.proposals == nil {
		return nil
	}

	if perr := r.plainFiles(ctx, in); perr != nil {
		return perr
	}

	in.Moved, err = r.movedFiles(ctx, &in.Item)

	return err
}

// buildState fills whether a landed breakage waits for patrol to run its commit, and a working issue's failed reload.
func (r *Runner) buildState(ctx context.Context, in *flow.Input) (err error) {
	switch in.Item.State { //nolint:exhaustive // the other states read neither
	case tracker.StateLanded:
		in.AwaitsBuild = r.lvl().Of(in.Item.Level).Reload && !r.built(ctx, &in.Item)
	case tracker.StateWorking:
		in.BuildFailed, err = r.t.BuildFailure(ctx, in.Item.ID)
	}

	return err
}

func (r *Runner) built(ctx context.Context, i *tracker.Item) bool {
	return r.lands.Built(ctx, i)
}

// failBuild moves a landed breakage the running patrol lacks to working in a fresh worktree from main; true when it moved.
func (r *Runner) failBuild(ctx context.Context, i *tracker.Item, reason string) bool {
	if !r.lvl().Of(i.Level).Reload || r.built(ctx, i) {
		return false
	}

	if werr := r.createWorktree(ctx, i); werr != nil {
		r.problem(ctx, i.ID, "worktree after the failed reload: "+werr.Error())
	}

	if err := r.t.BuildFailed(ctx, i.ID, reason); err != nil {
		r.errorf(ctx, keyBuildFailed, err, "steward: #%d failed reload: %v", i.ID, err)

		return false
	}

	r.sayf("steward: #%d back to work: the reload after its land failed", i.ID)

	return true
}

// clearBuilt clears the build wait of each landed item whose commit patrol runs.
func (r *Runner) clearBuilt(ctx context.Context) {
	items, err := r.t.AwaitingBuild(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	for k := range items {
		if !r.built(ctx, &items[k]) {
			continue
		}

		if err := r.t.ClearAwaitsBuild(ctx, items[k].ID); err != nil {
			r.errorf(ctx, "runner-tick", err, "runner: %v", err)
		}
	}
}

// blockedSince says a review or design round started at or after since found blockers.
func blockedSince(steps []tracker.Step, since int64) bool {
	return slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return (s.Step == tracker.StepReview || s.Step == tracker.StepDesign) && s.Started >= since &&
			contract.Blocking(s.Output.Findings)
	})
}

// guarded are the files of a protected or risky reason, nil for any other.
func guarded(r *flow.Reason) []string {
	if r.Kind == flow.ReasonProtected || r.Kind == flow.ReasonRisky {
		return r.Items
	}

	return nil
}

// answeredOnTree says the step a was asked on saw the tree the checkout has now.
func answeredOnTree(in *flow.Input, a *tracker.Ask) bool {
	k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step })

	return k >= 0 && in.Tree != "" && in.Steps[k].Tree == in.Tree
}

// landQuestions are the newest Land's question, then the earlier Lands' of the attempt back to the first other answer, a
// phone's left out.
func landQuestions(in *flow.Input, newest *tracker.Ask) []string {
	earlier := slices.DeleteFunc(slices.Clone(in.Asks), func(a tracker.Ask) bool {
		return a.Answered == 0 || a.Answered >= newest.Answered
	})
	slices.SortFunc(earlier, func(x, y tracker.Ask) int { return cmp.Compare(y.Answered, x.Answered) })

	out := []string{newest.Question}

	for k := range earlier {
		a := &earlier[k]
		if a.Tree != "" {
			continue
		}

		if !landAnswer(a) || !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step }) {
			break
		}

		out = append(out, a.Question)
	}

	return out
}

// approvedOf are the tap reasons the newest answered Land covered, with no blocked round since: all on its tree, else,
// but for a phone's, after a conflict or clean rebase those a Land question named; carried: no guarded file changed.
func (r *Runner) approvedOf(ctx context.Context, in *flow.Input) (approved []flow.Reason, carried bool) {
	a := flow.NewestAnswer(in.Asks)
	if a == nil || !landAnswer(a) || blockedSince(in.Steps, a.Answered) || a.Tree != "" && flow.PhoneLand(in, a) != nil {
		return nil, false
	}

	if a.Tree != "" || answeredOnTree(in, a) {
		return flow.TapReasons(in), true
	}

	if !r.unchangedSince(ctx, in.Item.ID, a.Answered, nil) {
		return nil, false
	}

	carried = true
	questions := landQuestions(in, a)

	for _, reason := range flow.TapReasons(in) {
		files := guarded(&reason)

		if slices.ContainsFunc(questions, func(q string) bool { return named(q, &reason) }) &&
			r.unchangedSince(ctx, in.Item.ID, a.Answered, files) {
			approved = append(approved, reason)
		} else if files != nil {
			carried = false
		}
	}

	return approved, carried
}

// conflictHistory is what an issue's steps say of its conflicts with main.
type conflictHistory struct {
	yield  int64 // the newest done code step before the first conflict, 0 for none
	newest int64 // the step of the newest conflict
	claims bool  // a repeat conflict whose claim nothing released
}

// restoreClaims rebuilds what a reload lost: which issues conflicted, and the claim, the oldest standing one of an issue
// in work.
func (r *Runner) restoreClaims(ctx context.Context, list []tracker.Item) {
	var holder, oldest int64

	yields := map[int64]int64{}

	for k := range list {
		i := &list[k]
		if i.Kind != tracker.KindIssue {
			continue
		}

		h, err := r.conflictsOf(ctx, i.ID)
		if err != nil {
			r.errorfFor(ctx, "runner-land", i.ID, "", err, "steward #%d: conflict history: %v", i.ID, err)

			continue
		}

		if h == nil {
			continue
		}

		yields[i.ID] = h.yield

		if h.claims && i.State == tracker.StateWorking && (holder == 0 || h.newest < oldest) {
			holder, oldest = i.ID, h.newest
		}
	}

	r.land.SetClaims(yields, holder)

	if holder != 0 {
		r.land.ReadClaim(ctx, holder)
	}
}

// repeatConflict is the count of an attempt's conflicts from which one is a repeat.
const repeatConflict = 2

// resolvedConflicts are the indexes of the done code steps launched on a conflict.
func resolvedConflicts(steps []tracker.Step) []int {
	var out []int

	for k := range steps {
		if s := &steps[k]; s.Step == tracker.StepCode && s.Result == tracker.ResDone && len(s.Output.Conflict) > 0 {
			out = append(out, k)
		}
	}

	return out
}

// codeBefore is the newest done code step before the first resolved conflict, among all steps without one; 0 for none.
func codeBefore(steps []tracker.Step, resolved []int) int64 {
	if len(resolved) > 0 {
		steps = steps[:resolved[0]]
	}

	if c := flow.LastCode(steps); c != nil {
		return c.ID
	}

	return 0
}

// pendingConflict is the newest step and the one before the unresolved conflict's coder, which may not have started.
func pendingConflict(steps []tracker.Step) (newest, prior int64) {
	k := len(steps) - 1
	newest = stepID(steps, k)

	if k >= 0 && steps[k].Step == tracker.StepCode && steps[k].Ended == 0 {
		k--
	}

	return newest, stepID(steps, k)
}

// stepID is the id of steps[k], 0 outside them.
func stepID(steps []tracker.Step, k int) int64 {
	if k < 0 || k >= len(steps) {
		return 0
	}

	return steps[k].ID
}

// conflictsOf reads the conflicts of the issue's attempt, an unmerged worktree being one still pending; nil for none.
func (r *Runner) conflictsOf(ctx context.Context, id int64) (*conflictHistory, error) {
	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return nil, err
	}

	resolved := resolvedConflicts(steps)
	pending := r.conflictPending(ctx, id)

	n := len(resolved)
	if pending {
		n++
	}

	if n == 0 {
		return nil, nil //nolint:nilnil // no conflict is no history
	}

	h := &conflictHistory{yield: codeBefore(steps, resolved)}
	if n < repeatConflict {
		return h, nil
	}

	var prior int64 // the step just before the newest conflict's code step

	if pending {
		h.newest, prior = pendingConflict(steps)
	} else {
		k := resolved[len(resolved)-1]
		h.newest, prior = steps[k].ID, stepID(steps, k-1)

		if released, rerr := r.claimReleased(ctx, id, steps, h.newest); rerr != nil || released {
			return h, rerr
		}
	}

	after, err := r.t.RetriedByOthersAfter(ctx, id)
	h.claims = after == 0 || after < prior

	return h, err
}

// conflictPending says the issue's worktree holds unmerged files; without one, no git runs.
func (r *Runner) conflictPending(ctx context.Context, id int64) bool {
	if _, err := os.Stat(r.Worktree(id)); err != nil {
		return false
	}

	return len(r.conflicted(ctx, id)) > 0
}

// claimReleased says a later code step, open or ended, or a user ask followed the resolved conflict of the step newest.
func (r *Runner) claimReleased(ctx context.Context, id int64, steps []tracker.Step, newest int64) (bool, error) {
	if slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.ID > newest }) {
		return true, nil
	}

	asks, err := r.t.Asks(ctx, id)
	if err != nil {
		return false, err
	}

	return slices.ContainsFunc(asks, func(a tracker.Ask) bool { return a.Step >= newest }), nil
}

// previewBuildTimeout is the default of issues.preview_build_timeout: it bounds a preview's UI and Go build outside the tick.
const previewBuildTimeout = 5 * time.Minute

// advanceUnlessRead is advanceOne, or keepWaits while the issue's lane is read outside the tick; an issue that moved
// drops the tick's step holders.
func (r *Runner) advanceUnlessRead(ctx context.Context, i *tracker.Item, free bool) string {
	kind := waitRead
	if !r.readPending(i.ID) {
		kind = r.advanceOne(ctx, i, free)
	}

	if kind == waitRead {
		kind = r.keepWaits(i.ID)
	}

	if !stillIdle(kind) {
		r.tickHolds = nil
	}

	return kind
}

// keepWaits carries the last tick's waits of an issue whose lane is read outside the tick into this tick, so its slot
// and idle reason stay; engine.WaitSlot when its step waited for a slot.
func (r *Runner) keepWaits(id int64) string {
	if r.landKept[id] {
		r.landWait[id] = true
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if check, ok := r.MacWaits[id]; ok {
		r.MacWait[id] = check
	}

	if slices.Contains(r.limitWaits, id) {
		r.LimitWait[id] = true
	}

	if step, ok := r.FrozenStep[id]; ok {
		r.freeze(id, step)
	}

	step, ok := r.NextStep[id]
	if !ok {
		return waitRead
	}

	r.Waiting[id] = step

	return engine.WaitSlot
}

// storeLandWaits is the engine's StoreSlotWaits for the tick's land waits.
func (r *Runner) storeLandWaits(ctx context.Context, waits map[int64]bool) {
	if r.landWrote && maps.Equal(r.landKept, waits) {
		return
	}

	if err := r.t.SetLandWaits(ctx, slices.Collect(maps.Keys(waits)), time.Now().Unix()); err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	// a clone: prepAway adds to r.landWait between ticks
	r.landKept, r.landWrote = maps.Clone(waits), true
}

// resumedInTurn resumes the slot waiter id at its turn into a free slot; list and snapshot show it working, taken once.
func (r *Runner) resumedInTurn(
	ctx context.Context, list, snapshot []tracker.Item, id int64, issues *pool, leaderHold bool,
) bool {
	is := func(i tracker.Item) bool { return i.ID == id }

	i := &list[slices.IndexFunc(list, is)]
	if leaderHold || !slotWaiter(i) || !r.hasSlotFor(id, issues) || issues.free() <= len(issues.reserved) ||
		!r.startableWaiter(ctx, i) || !r.breakageAdmits(i) {
		return false
	}

	ictx, cancel := r.bounded(ctx)
	defer cancel()

	if !r.takeOne(ictx, i) {
		return false
	}

	r.seatTaken(issues, id)
	issues.started = slices.DeleteFunc(issues.started, func(s int64) bool { return s == id })
	r.tickHolds = nil

	for _, l := range [][]tracker.Item{list, snapshot} {
		if n := slices.IndexFunc(l, is); n >= 0 {
			l[n].State, l[n].Waiting = tracker.StateWorking, tracker.Waiting{}
		}
	}

	return true
}

// hasSlotFor says issues are ready and a slot is free that id may take.
func (r *Runner) hasSlotFor(id int64, issues *pool) bool {
	return r.isReady(tracker.KindIssue) && issues.free() > 0 && (!issues.firstWaits() || issues.goesFirst(id))
}

// seatBusy seats in p the issues in a step that takes a slot or in git work outside the tick, puts the other issues in
// work in p.out and returns the idle ones that keep their slot, the last tick's holders first, then in list's order.
func (r *Runner) seatBusy(p *pool, list []tracker.Item, open []tracker.Step) (idle []int64) {
	working := r.workingOf(list, open)

	for k := range list {
		i := &list[k]
		if i.Kind != tracker.KindIssue {
			continue
		}

		switch held, keeps := r.seatOf(i, slices.Contains(working, i.ID), p.stepping[i.ID]); {
		case held:
			p.ids = append(p.ids, i.ID)
		case keeps:
			idle = append(idle, i.ID)
		case i.State == tracker.StateWorking:
			p.out = append(p.out, i.ID)
		}
	}

	r.seatIntake(p, list, open)

	r.toldMu.Lock()
	incumbent := slices.Clone(r.Holders)
	r.toldMu.Unlock()

	slices.SortStableFunc(idle, func(a, b int64) int {
		return cmp.Compare(btoi(!slices.Contains(incumbent, a)), btoi(!slices.Contains(incumbent, b)))
	})

	return idle
}

// seatOf says the issue holds a slot as the tick begins, its open step taking one or its git work running, or, idle,
// keeps one between steps; working says workingOf names it. One whose checks run outside the shared slots does neither.
func (r *Runner) seatOf(i *tracker.Item, working bool, step string) (held, keeps bool) {
	if r.land.RunsChecks(i.ID) || r.land.Rider(i.ID) {
		return false, false
	}

	held = i.State == tracker.StateWorking && r.inflight[i.ID] && !r.landing[i.ID] ||
		working && step != "" && r.lvl().TakesSlot(step)

	return held, !held && working && step == ""
}

// seatIntake seats in p the new issues of list in a triage or groom that takes a slot.
func (r *Runner) seatIntake(p *pool, list []tracker.Item, open []tracker.Step) {
	for k := range open {
		s := &open[k]
		if intakeStep(s) && r.lvl().TakesSlot(s.Step) && !p.holds(s.Item) &&
			slices.ContainsFunc(list, func(i tracker.Item) bool { return i.ID == s.Item }) {
			p.ids = append(p.ids, s.Item)
		}
	}
}

// seatMove books the issue's move on the pool, own: it held its slot as the tick began. A launch off the pool takes a
// slot; a checks-limit wait alone takes a working issue one; an idle land-path holder's other move frees its own.
func (r *Runner) seatMove(i *tracker.Item, kind string, own bool, issues *pool) {
	switch {
	case kind == flow.Launch && r.Slotless[i.ID]:
	case kind == flow.Launch && !own:
		issues.take(i.ID)
		r.seated(i.ID)
	case kind == engine.WaitSlot && r.waitsForChecksLimitOnly(i.ID):
		r.seatChecksWait(i, own, issues)
	case kind == engine.WaitSlot, kind == waitRead && !own: // a read off the pool may end in a wait: no take passes it
		issues.waits++

		if !own && r.reservesSlot(i.ID) {
			issues.reserved = append(issues.reserved, i.ID)
		}
	case kind == waitRead:
	case own && kind != flow.Launch && issues.stepping[i.ID] == "" && r.land.OnPath(i.ID):
		issues.release(i.ID)
		r.unseat(i.ID)
	}
}

// seatChecksWait is seatMove for an issue that waits for the checks limit alone.
func (r *Runner) seatChecksWait(i *tracker.Item, own bool, issues *pool) {
	switch {
	case r.land.OnPath(i.ID) && r.lvl().StepLimit(queue.StepLand) > 0:
		if own && issues.stepping[i.ID] == "" {
			issues.release(i.ID)
			r.unseat(i.ID)
		}
	case !own && i.State == tracker.StateWorking && len(issues.keptFor(i.ID)) == 0 && issues.take(i.ID):
		r.seated(i.ID)
	}
}

// issuePool is the tick's issue pool; while issues are not ready, the busy count and holders hold kept.
func (r *Runner) issuePool(ctx context.Context, list []tracker.Item, hold map[tracker.Kind]int, held []int64) *pool {
	if busy, kept := hold[tracker.KindIssue]; kept {
		return &pool{limit: r.limit(tracker.KindIssue), used: busy, ids: slices.Clone(held)}
	}

	p := r.slotHolders(ctx, list)

	for _, id := range p.out {
		r.unseat(id)
	}

	return p
}

// seatFree says whether the issue held its slot as the tick began and whether its step may start: in that slot or a
// free one of the pool.
func (r *Runner) seatFree(i *tracker.Item, issues *pool) (own, free bool) {
	own = issues.holds(i.ID)

	return own, own || issues.free() > 0 && len(issues.keptFor(i.ID)) == 0
}

// slotHolders is the issue pool: running steps that take a slot and git work outside the tick first, then the idle
// issues in work, the last tick's holders first, while slots last; out holds the rest of the issues in work.
func (r *Runner) slotHolders(ctx context.Context, list []tracker.Item) *pool {
	p := &pool{limit: r.limit(tracker.KindIssue), stepping: map[int64]string{}}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		p.used = p.limit

		return p
	}

	for k := range open {
		p.stepping[open[k].Item] = open[k].Step
	}

	idle := r.seatBusy(p, list, open)
	p.used = len(p.ids)

	for _, id := range idle {
		if !p.take(id) {
			p.out = append(p.out, id)
		}
	}

	return p
}

// issuesInWork counts the busy slots of the issue pool.
func (r *Runner) issuesInWork(ctx context.Context, list []tracker.Item) int {
	return r.slotHolders(ctx, list).used
}

// advanceOne moves the issue within its budget, records a failure on its feed and returns the kind of the move.
func (r *Runner) advanceOne(ctx context.Context, i *tracker.Item, free bool) string {
	defer r.TickMove("advance", i.Kind, i.ID, time.Now())

	ictx, cancel := r.bounded(ctx)
	defer cancel()

	kind, err := r.advance(ictx, i, free)
	if err != nil {
		r.advanceFailed(ctx, i, err)
	}

	return kind
}

// advanceFailed is the engine's AdvanceFailed past an unrelated failure already reported.
func (r *Runner) advanceFailed(ctx context.Context, i *tracker.Item, err error) {
	if errors.Is(err, ErrUnrelated) && !r.firstUnrelated(ctx, i.ID) {
		return
	}

	r.AdvanceFailed(ctx, i, err)
}

// Slot order ranks: breakage, user's start, red main's fix and deps, blocker (off the land path, level takes, waited
// on), land-path with passed checks, other land-path, level takes, in work, the rest.
const (
	rankBreakage = iota
	rankStarted
	rankMainFix
	rankBlocker
	rankReady
	rankLand
	rankTakes
	rankInWork
	rankRest
)

// aheadFirst sorts list by rank, ready lands by first passed checks, ones in work by first take, others by level,
// resumed first; a done ctx leaves it as is.
func (r *Runner) aheadFirst(ctx context.Context, list []tracker.Item) (ordered []tracker.Item, resumedIDs map[int64]bool) {
	return r.aheadOn(ctx, r.t, list)
}

// aheadOn is aheadFirst reading from t; a failed read is logged and counts none.
func (r *Runner) aheadOn(ctx context.Context, t *tracker.Store, list []tracker.Item) (ordered []tracker.Item, resumedIDs map[int64]bool) {
	if ctx.Err() != nil {
		return list, nil
	}

	resumed, err := t.Ahead(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)
	}

	resumedIDs = mapOf(resumed)
	taken, ready := r.firstTakes(ctx, t, list), r.readyLands(ctx, t, list)
	breakage := r.Breakage()
	levels, order, blocks := r.inherited(list), r.levelOrder(list), blockers(list)

	ordered = slices.Clone(list)
	slices.SortStableFunc(ordered, func(a, b tracker.Item) int {
		ra := r.slotRank(&a, breakage, levels[a.ID], blocks[a.ID], taken, ready)
		rb := r.slotRank(&b, breakage, levels[b.ID], blocks[b.ID], taken, ready)

		switch {
		case ra == rankReady && rb == rankReady:
			return cmp.Compare(ready[a.ID], ready[b.ID])
		case ra == rankInWork && rb == rankInWork:
			return cmp.Compare(taken[a.ID], taken[b.ID])
		}

		return cmp.Or(cmp.Compare(ra, rb), cmp.Compare(r.lvl().Rank(levels[a.ID]), r.lvl().Rank(levels[b.ID])),
			cmp.Compare(btoi(!resumedIDs[a.ID]), btoi(!resumedIDs[b.ID])), order(a, b))
	})

	return ordered, resumedIDs
}

// slotRank is the rank of an item of the inherited level; blocks says an open issue waits on it, taken are the first
// takes of the issues in work, ready the ReadyLands of the land-path ones.
func (r *Runner) slotRank(i *tracker.Item, breakage []int64, level string, blocks bool, taken, ready map[int64]int64) int {
	switch {
	case i.Kind != tracker.KindIssue:
		return rankRest
	case slices.Contains(breakage, i.ID):
		return rankBreakage
	case i.Run == tracker.RunStart:
		return rankStarted
	case r.fixesMain(i):
		return rankMainFix
	case blocks && r.lvl().Takes(level) && !r.land.OnPath(i.ID):
		return rankBlocker
	case ready[i.ID] != 0:
		return rankReady
	case r.land.OnPath(i.ID):
		return rankLand
	case r.lvl().Takes(level):
		return rankTakes
	case taken[i.ID] != 0:
		return rankInWork
	}

	return rankRest
}

// firstTakes is FirstTakes of list's issues read from t; a failed read is logged and counts none.
func (r *Runner) firstTakes(ctx context.Context, t *tracker.Store, list []tracker.Item) map[int64]int64 {
	var ids []int64

	for k := range list {
		if list[k].Kind == tracker.KindIssue {
			ids = append(ids, list[k].ID)
		}
	}

	taken, err := t.FirstTakes(ctx, ids)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: first takes: %v", err)
	}

	return taken
}

// readyLands is ReadyLands of list's land-path issues read from t; a failed read is logged and counts none.
func (r *Runner) readyLands(ctx context.Context, t *tracker.Store, list []tracker.Item) map[int64]int64 {
	var ids []int64

	for k := range list {
		if list[k].Kind == tracker.KindIssue && r.land.OnPath(list[k].ID) {
			ids = append(ids, list[k].ID)
		}
	}

	ready, err := t.ReadyLands(ctx, ids)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: ready lands: %v", err)
	}

	return ready
}

// inherited is each issue's queue level: its own, or the highest of the issues waiting on it as a dep.
func (r *Runner) inherited(list []tracker.Item) map[int64]string {
	out := make(map[int64]string, len(list))
	for k := range list {
		out[list[k].ID] = list[k].Level
	}

	for k := range list {
		i := &list[k]
		for _, dep := range depsOf(list, []int64{i.ID}) {
			if r.lvl().Rank(i.Level) < r.lvl().Rank(out[dep]) {
				out[dep] = i.Level
			}
		}
	}

	return out
}

// blockers are the issues some open issue of list waits on as a dep.
func blockers(list []tracker.Item) map[int64]bool {
	out := map[int64]bool{}

	for k := range list {
		for _, dep := range depsOf(list, []int64{list[k].ID}) {
			out[dep] = true
		}
	}

	return out
}

// rankedBlockers are the issues of list that sort as rankBlocker.
func (r *Runner) rankedBlockers(list []tracker.Item) map[int64]bool {
	levels, blocks, breakage := r.inherited(list), blockers(list), r.Breakage()
	out := map[int64]bool{}

	for k := range list {
		if i := &list[k]; r.slotRank(i, breakage, levels[i.ID], blocks[i.ID], nil, nil) == rankBlocker {
			out[i.ID] = true
		}
	}

	return out
}

// ticketLeavers are the ranked blockers while a ready land waits: until the next sort they take no free land ticket.
func (r *Runner) ticketLeavers(ctx context.Context, list []tracker.Item, ranked map[int64]bool) map[int64]bool {
	if len(ranked) == 0 {
		return nil
	}

	ready := r.readyLands(ctx, r.t, list)
	if !slices.ContainsFunc(list, func(i tracker.Item) bool {
		return ready[i.ID] != 0 && i.State == tracker.StateWorking && i.Run != tracker.RunStop
	}) {
		return nil
	}

	return ranked
}

// leavesTicket says f would take a free ticket id leaves to a ready land; it then sets f's reason and keeps id out of
// that land's batch.
func (r *Runner) leavesTicket(id int64, f *flow.Final) bool {
	if !r.ticketLeft[id] || f.Effects.Ticket != flow.TicketTake || f.Effects.LimitMark || r.land.HoldsTicket(id) {
		return false
	}

	f.Reason = "the land leaves the free land ticket to a ready land"

	m, _ := r.Move(id)
	m.Queued = false
	r.SetMove(id, m)

	return true
}

func mapOf(ids []int64) map[int64]bool {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}

	return out
}

// levelOrder orders the items of list as every queue takes them: by inherited level, then the section's order.
func (r *Runner) levelOrder(list []tracker.Item) func(a, b tracker.Item) int {
	levels := r.inherited(list)

	return func(a, b tracker.Item) int {
		a.Level, b.Level = cmp.Or(levels[a.ID], a.Level), cmp.Or(levels[b.ID], b.Level)

		return r.lvl().Compare(&a, &b)
	}
}

// noStepAsks refuses an issue with an open step ask, which a later groom may no longer name.
func (r *Runner) noStepAsks(ctx context.Context, ids ...int64) error {
	for _, id := range ids {
		i, err := r.t.Get(ctx, id)
		if err != nil {
			return err
		}

		asks, err := r.openStepAsks(ctx, &i)
		if err != nil {
			return err
		}

		if len(asks) > 0 {
			return fmt.Errorf("%w: #%d has an open step ask", tracker.ErrState, id)
		}
	}

	return nil
}

// openStepAsks are the issue's open asks, each bound to a step; none for another kind or with no source.
func (r *Runner) openStepAsks(ctx context.Context, i *tracker.Item) ([]tracker.StepAsk, error) {
	if i.Kind != tracker.KindIssue {
		return nil, nil
	}

	return r.asks.StepAsks(ctx, i.ID)
}

// advance takes the issue's next move and returns its kind; with no free slot a step waits.
func (r *Runner) advance(ctx context.Context, i *tracker.Item, free bool) (string, error) {
	if r.gate.Sketching(ctx, i.ID) {
		r.storeSkipped(ctx, i, "a designer's chat works on its worktree")

		return "", nil
	}

	return r.advanceOnce(ctx, i, free, true)
}

// advanceOnce is advance without the hold; again is false for the move that follows an accept.
func (r *Runner) advanceOnce(ctx context.Context, i *tracker.Item, free, again bool) (string, error) {
	in, f, err := r.decide(ctx, i, free)
	if err != nil || f.Move.Kind == waitRead {
		return f.Move.Kind, err
	}

	delete(r.leadWaits, i.ID)
	delete(r.checksPrep, i.ID)

	err = r.applyDecision(ctx, in, &f)
	if err != nil {
		return "", err
	}

	kind, err := r.move(ctx, in, &f, free, again)
	if err == nil && f.Move.Kind != flow.Accept {
		r.storeDecision(ctx, i, &f)
	}

	return kind, err
}

// move carries out the move of the decision f of the item in.
func (r *Runner) move(ctx context.Context, in *flow.Input, f *flow.Final, free, again bool) (string, error) {
	i, d := &in.Item, &f.Move

	if d.Kind != flow.Hold && (d.Kind != flow.Launch || !engine.IsDesign(d.Step)) {
		r.dropServed(ctx, i.ID)
	}

	// After the move, so a refresh it starts holds the replay until the lane is on main.
	if n := &f.Next; flow.ReplayPending(in) &&
		(n.Kind == flow.Launch && n.Step == tracker.StepChecks || n.Kind == flow.Hold && n.Reason == flow.ReasonReplayRuns) {
		defer func() {
			if !in.Behind && !r.moving[i.ID] {
				r.startGateReplay(ctx, in)
			}
		}()
	}

	switch d.Kind {
	case flow.Launch:
		return r.launchMove(ctx, in, f, free)
	case flow.Accept:
		return r.acceptThenMove(ctx, i, free, again)
	case flow.AskUser:
		return d.Kind, r.ask(ctx, in, d)
	case flow.Land:
		return r.landAway(ctx, in, f), nil
	case flow.Drop, flow.Done:
		return d.Kind, r.SettleMove(ctx, i, d)
	case flow.Leader:
		r.LeaderMove(ctx, in, d)
	}

	return d.Kind, nil
}

// laneFlight waits for the issue's lane read, then refuses a change to an issue whose lane lands or moves onto main
// outside the tick, in this process or in the loop's.
func (r *Runner) laneFlight(ctx context.Context, id int64) error {
	r.endRead(id)

	switch {
	case r.landing[id]:
		return fmt.Errorf("%w: #%d lands", ErrFlight, id)
	case r.moving[id]:
		return fmt.Errorf("%w: #%d moves onto main", ErrFlight, id)
	case r.Taken(id):
		return fmt.Errorf("%w: #%d's checkout is being created", ErrFlight, id)
	}

	kind, pid, ok, err := r.t.FlightOf(ctx, id)
	if err != nil {
		return err
	}

	if ok && pid != os.Getpid() && !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return fmt.Errorf("%w: #%d's %s runs in process %d", ErrFlight, id, kind, pid)
	}

	return nil
}

// Lane flight kinds an item_flight row names.
const (
	flightLand = "land"
	flightMove = "move"
)

// holdFlight records the issue's lane flight for the processes beside this one.
func (r *Runner) holdFlight(ctx context.Context, id int64, kind string) {
	if err := r.t.HoldFlight(ctx, id, kind, os.Getpid()); err != nil {
		r.errorf(ctx, "runner-flight", err, "runner: %v", err)
	}
}

// dropFlight ends the record holdFlight made.
func (r *Runner) dropFlight(ctx context.Context, id int64) {
	if err := r.t.DropFlight(ctx, id); err != nil {
		r.errorf(ctx, "runner-flight", err, "runner: %v", err)
	}
}

// builtAt is the lane state a preview was built at.
type builtAt struct{ tree, base string }

// previewRun is a running preview build of an issue's lane; done closes when it stops writing there. step is the one it
// builds for: a design step's sweep reads main's page like an open design step.
type previewRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	step   string
}

// DumpStart writes a taken dump into dir and serves the lane's page on it; it returns the lines naming it, or the failure.
type DumpStart func(ctx context.Context, lane, dir string) string

// servedPreview is what the prompt of step says about the pages served for it outside the tick.
type servedPreview struct{ step, page, dump string }

// settleDue settles an issue's conflict before a step: due says the step waits for the next move to read the settled
// lane, or, kind Leader, for the steward; files left in conflict hold nothing.
func (r *Runner) settleDue(ctx context.Context, in *flow.Input) (kind string, due bool) {
	if in.Item.Kind != tracker.KindIssue || len(in.Conflict) == 0 {
		return "", false
	}

	id := in.Item.ID

	settled, err := r.settleConflict(ctx, id)
	if err != nil {
		text := "conflict: " + err.Error()
		r.problem(ctx, id, text)
		r.Notify(ctx, id, text, "")

		return flow.Leader, true
	}

	if settled {
		r.wake()
	}

	return flow.Launch, settled
}

// laneDue says the step waits for git work on its lane, a settled conflict included, or for the steward, and the move's
// kind.
func (r *Runner) laneDue(ctx context.Context, in *flow.Input, d *flow.Decision) (string, bool) {
	if kind, due := r.settleDue(ctx, in); due {
		return kind, true
	}

	if d.Refresh {
		if due, ok := r.refreshDue(ctx, in); !ok {
			return flow.Leader, true
		} else if due {
			return flow.Launch, true
		}
	}

	return flow.Launch, r.snapshotDue(ctx, &in.Item, d) || r.previewDue(ctx, in, d.Step)
}

// previewDue builds an issue's preview and takes its dump outside the tick before its design or mockup step; the next
// such step of the same lane state uses them up. A conflicted lane does not build, so its mockup step takes none.
func (r *Runner) previewDue(ctx context.Context, in *flow.Input, step string) bool {
	i := &in.Item
	if !r.previews.Ahead() || i.Kind != tracker.KindIssue ||
		step != tracker.StepDesign && step != tracker.StepMockup ||
		step == tracker.StepMockup && len(in.Conflict) > 0 {
		return false
	}

	id, key := i.ID, previewKey(in, step)
	at := key.at

	r.toldMu.Lock()
	was, ok := r.prebuilt[id]
	delete(r.prebuilt, id)
	r.toldMu.Unlock()

	if ok && was == at {
		return false
	}

	// The served entry stays: stopBuild ends its pages when this build serves none.
	r.toldMu.Lock()
	delete(r.sweeps, id)
	r.toldMu.Unlock()

	// The hold skips the item; the tick after Release builds it.
	if !r.flightsHeld() {
		r.buildAway(ctx, i, step, key)
	}

	return true
}

// buildAway builds the lane's preview outside the tick under its own timeout, then takes the dump, before a design step
// the sweep, and serves the pages, each under its own deadline; stopBuild cancels them.
func (r *Runner) buildAway(ctx context.Context, i *tracker.Item, step string, key *previewDelay) {
	id, task, kind := i.ID, i.Task, i.Kind
	run, cancel := context.WithCancel(context.WithoutCancel(ctx))
	prep := &previewRun{cancel: cancel, done: make(chan struct{}), step: step}

	r.toldMu.Lock()
	r.building[id] = prep
	r.toldMu.Unlock()

	bound := func(context.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeoutCause(run, r.tun.PreviewBuildTimeout,
			fmt.Errorf("preview build timed out after %s: %w", r.tun.PreviewBuildTimeout, context.DeadlineExceeded))
	}

	r.prepAwayWithin(ctx, id, bound, func(bctx context.Context) bool {
		defer cancel()

		err := r.previews.Build(bctx, Lane(id))

		var (
			dump  DumpStart
			swept *sweepResult
		)

		if err == nil && run.Err() == nil {
			dump = r.previews.Dump(run)
		}

		if err == nil && run.Err() == nil && step == tracker.StepDesign {
			release := r.Keeper.Hold()
			sw, serr := r.previews.Sweep(run, Lane(id))

			release()

			swept = &sweepResult{sweep: sw, err: serr}
		}

		var served servedPreview

		tried := err == nil && run.Err() == nil
		if tried {
			sctx, stop := bound(run)

			served, err = r.serveAway(sctx, id, step, dump)

			stop()
		}

		canceled := run.Err() != nil

		r.dropLane(id) // the build may write files that leave the laneKey as it was

		r.toldMu.Lock()
		delete(r.building, id)

		if err == nil && !canceled {
			r.prebuilt[id] = key.at

			if served.page != "" {
				r.served[id] = served
			}

			if swept != nil {
				r.sweeps[id] = *swept
			}
		}

		ended := tried && (err != nil || canceled)
		if ended {
			delete(r.served, id)
		}
		r.toldMu.Unlock()

		if ended {
			r.endServed(context.WithoutCancel(bctx), id)
		}

		// stopBuild waits under r.mu, so done closes before anything that could take it.
		close(prep.done)

		if canceled {
			return false
		}

		if err != nil {
			r.delayPreview(id, key)

			err = fmt.Errorf("%w: %w", errPreviewFailed, err)
			free := context.WithoutCancel(bctx)
			r.errorfFor(free, "runner-advance", id, task, err, "%s #%d: %v", tracker.LeaderOf(kind), id, err)
			r.problem(free, id, err.Error())
		}

		return err == nil
	})
}

// serveAway serves the pages of step and, on them, the dump page.
func (r *Runner) serveAway(ctx context.Context, id int64, step string, dump DumpStart) (servedPreview, error) {
	page, err := r.servePreview(ctx, id, step)
	served := servedPreview{step: step, page: page}

	if err == nil && page != "" && dump != nil {
		served.dump = dump(ctx, Lane(id), r.dumpDir(id))
	}

	return served, err
}

// dumpDir holds the dump the lane's page is served on before its step has a run dir.
func (r *Runner) dumpDir(id int64) string {
	return DumpDir(r.paths.Work, Lane(id))
}

// endServed ends the lane's pages and removes its dump.
func (r *Runner) endServed(ctx context.Context, id int64) {
	r.previews.End(ctx, Lane(id), r.lastDesign(ctx, 0))

	_ = os.RemoveAll(r.dumpDir(id))
}

// dropServed ends the pages served for a step of the issue that has not started.
func (r *Runner) dropServed(ctx context.Context, id int64) {
	r.toldMu.Lock()
	_, ok := r.served[id]
	delete(r.served, id)
	r.toldMu.Unlock()

	if ok {
		r.endServed(ctx, id)
	}
}

// stopBuild cancels the issue's preview build or dump, if any, waits for it to end, ends the pages it served and forgets
// what it stored.
func (r *Runner) stopBuild(ctx context.Context, id int64) {
	r.toldMu.Lock()
	prep := r.building[id]
	r.toldMu.Unlock()

	if prep != nil {
		prep.cancel()
		<-prep.done
	}

	r.dropServed(ctx, id)

	r.toldMu.Lock()
	delete(r.prebuilt, id)
	delete(r.sweeps, id)
	delete(r.previewDelays, id)
	r.toldMu.Unlock()
}

// prepAway runs work on an issue's lane outside the tick, which skips it meanwhile; work true moves it once more as the
// tick would.
func (r *Runner) prepAway(ctx context.Context, id int64, work func(context.Context) bool) {
	r.prepAwayWithin(ctx, id, r.bounded, work)
}

// prepAwayWithin is prepAway with work under bound's context in place of the item budget.
func (r *Runner) prepAwayWithin(
	ctx context.Context, id int64,
	bound func(context.Context) (context.Context, context.CancelFunc), work func(context.Context) bool,
) {
	if !r.PrepAwayWithin(ctx, id, bound, work, func(free context.Context, again bool) { r.prepDone(free, id, again) }) {
		delete(r.moving, id)
		r.dropFlight(ctx, id)
	}
}

// prepDone ends an issue's lane work outside the tick and, again, moves it once more. Under mu.
func (r *Runner) prepDone(free context.Context, id int64, again bool) {
	delete(r.moving, id)
	r.dropFlight(free, id)

	seated := !r.land.RunsChecks(id) // work outside the shared slots leaves no slot to the next step
	r.land.DropChecks(id, tracker.StepChecks)

	if i, err := r.t.Get(free, id); again && err == nil && r.advances(&i, nil) {
		if r.advanceOne(free, &i, seated) == waitRead && !seated {
			r.land.KeepRead(id)
		}

		r.land.Store(free)
	}
}

// takeTicket carries out the decision's ticket outcome: it gives the issue the land ticket, else false and the wait.
func (r *Runner) takeTicket(id int64, outcome string) bool {
	if outcome == flow.TicketBarred {
		r.land.Release(id) // a ticket kept through a recheck would deadlock with the claim holder
		r.landWait[id] = true

		return false
	}

	r.land.DueClaim(id, outcome == flow.TicketQueued)

	switch outcome {
	case flow.TicketQueued:
		r.landWait[id] = true

		return false
	case flow.TicketDelayed:
		return false
	case flow.TicketAhead:
		r.leadWaits[id] = true // a read settling before the next tick must not pass it

		return false
	}

	r.land.Hold(id)

	return true
}

// landAway takes the land ticket and lands outside the tick, or waits for the ticket.
func (r *Runner) landAway(ctx context.Context, in *flow.Input, f *flow.Final) string {
	id, d := in.Item.ID, &f.Move
	if r.flightsHeld() {
		f.Reason = "an update holds the land"

		return flow.Hold
	}

	if r.leavesTicket(id, f) || !r.takeTicket(id, f.Effects.Ticket) {
		return flow.Hold
	}

	r.inflight[id], r.landing[id] = true, true
	free := context.WithoutCancel(ctx)

	r.holdFlight(free, id, flightLand)

	r.flights.Go(fmt.Sprintf("land #%d", id), supervise.Drain, func() {
		defer r.Keeper.Hold()()

		lctx, cancel := r.bounded(free)
		_, err := r.land.Issue(lctx, in, d)

		cancel()

		switch {
		case errors.Is(err, errLandWaits):
		case err != nil:
			r.errorfFor(free, "runner-land", id, "", err, "steward #%d: %v", id, err)
			r.problem(free, id, err.Error())
			r.land.DelayLand(id)
		default:
			r.land.ClearDelay(id)
		}

		r.mu.Lock()
		delete(r.inflight, id)
		delete(r.landing, id)
		r.dropFlight(free, id)
		r.land.Store(free)
		r.mu.Unlock()

		if err == nil {
			r.wake()
		}
	})

	return d.Kind
}

// acceptThenMove carries out the accept the user's answer asked for and moves the item once more, so the Land question
// comes in the same tick.
func (r *Runner) acceptThenMove(ctx context.Context, i *tracker.Item, free, again bool) (string, error) {
	if !again {
		return flow.Accept, fmt.Errorf("%w: #%d: the accept does not stand", tracker.ErrState, i.ID)
	}

	if err := r.accept(ctx, i.ID, tracker.AuthorUser, "", 0); err != nil {
		return flow.Accept, err
	}

	moved, err := r.t.Get(ctx, i.ID)
	if err != nil {
		return flow.Accept, err
	}

	return r.advanceOnce(ctx, &moved, free, false)
}

// WaitsForFeature is the feature a part waits for, "" when it waits for none.
func WaitsForFeature(i *tracker.Item) string { return engine.WaitsForFeature(i) }

// armHeld queues the agent's check at bind the issue's hold waits on, none for ""; a failure is only logged.
func (r *Runner) armHeld(ctx context.Context, id int64, bind string) {
	if bind == "" {
		return
	}

	if err := r.asks.ArmBound(ctx, id, bind); err != nil {
		r.errorf(ctx, "runner-ask", err, "#%d: arm %s checks: %v", id, bind, err)
	}
}

func (r *Runner) holdForAsk(id int64, ask string) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if ask != "" {
		r.askWait[id] = ask
	} else {
		delete(r.askWait, id)
	}
}

// breakageAdmits says the issue may be taken under an open breakage: none holds takes, or the issue is exempt.
func (r *Runner) breakageAdmits(i *tracker.Item) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.admits(i)
}

// admits is breakageAdmits under toldMu.
func (r *Runner) admits(i *tracker.Item) bool { return !r.breakTake || r.exempt(i) }

// exempt says no open breakage bars the issue: none is open, or it is urgent; under toldMu.
func (r *Runner) exempt(i *tracker.Item) bool { return len(r.breakage) == 0 || r.urgent(i) }

// urgent says the issue is an open breakage, a dep one waits on, or a red main's fix or the dep it waits on; under toldMu.
func (r *Runner) urgent(i *tracker.Item) bool {
	return slices.Contains(r.breakage, i.ID) || slices.Contains(r.breakDeps, i.ID) || r.redFix(i)
}

// redFix says main is red and the issue is its fix or a dep the fix waits on; under toldMu.
func (r *Runner) redFix(i *tracker.Item) bool {
	return len(r.mainHeld) > 0 && (len(i.MainRed) > 0 || slices.Contains(r.mainDeps, i.ID))
}

func (r *Runner) fixesMain(i *tracker.Item) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.redFix(i)
}

// heldNow says an open breakage holds the issue: its next move frozen, or its take while a breakage holds takes; under toldMu.
func (r *Runner) heldNow(i *tracker.Item) bool {
	return r.breakHeld[i.ID] && r.FrozenStep[i.ID] != "" || r.breakTake && (i.State == tracker.StateGroomed || slotWaiter(i))
}

var depRef = regexp.MustCompile(`#(\d+)`)

// depsOf are the issues the issues ids wait on as deps, and those deps' own, as list holds their waits.
func depsOf(list []tracker.Item, ids []int64) []int64 {
	var deps []int64

	for next := slices.Clone(ids); len(next) > 0; next = next[1:] {
		k := slices.IndexFunc(list, func(i tracker.Item) bool { return i.ID == next[0] })
		if k < 0 || list[k].State != tracker.StateWaiting || list[k].Waiting.Reason != tracker.WaitDep {
			continue
		}

		for _, m := range depRef.FindAllStringSubmatch(list[k].Waiting.Ref, -1) {
			if id, perr := strconv.ParseInt(m[1], 10, 64); perr == nil && !slices.Contains(deps, id) && !slices.Contains(ids, id) {
				deps, next = append(deps, id), append(next, id)
			}
		}
	}

	return deps
}

// takeNow is what a tick's takes allow: the issue intake paused, the steward's pick awaited.
type takeNow struct{ paused, leaderHold bool }

// readBreakage reads the open issues of a level that holds the others, the deps they wait on and what they hold; an
// issue they no longer bar goes on.
func (r *Runner) readBreakage(ctx context.Context, list []tracker.Item) {
	ids, err := r.t.Leveled(ctx, slices.Concat(r.lvl().Holding(queue.HoldTake), r.lvl().Holding(queue.HoldLand)))
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.breakage, r.breakDeps = slices.Compact(ids), depsOf(list, ids)

	var fixes []int64

	for k := range list {
		if len(list[k].MainRed) > 0 {
			fixes = append(fixes, list[k].ID)
		}
	}

	r.mainDeps = depsOf(list, fixes)
	r.breakTake, r.breakLand = false, false

	for k := range list {
		i := &list[k]
		if slices.Contains(r.breakage, i.ID) {
			holds := r.lvl().Of(i.Level).Holds
			r.breakTake = r.breakTake || slices.Contains(holds, queue.HoldTake)
			r.breakLand = r.breakLand || slices.Contains(holds, queue.HoldLand)
		}
	}

	for k := range list {
		if r.exempt(&list[k]) {
			delete(r.breakHeld, list[k].ID)
		}
	}
}

// seatTakers names the takers and, for each one waiting beyond the free slots, frees the slot of the most recently
// taken yielder between its steps; a waiting breakage that holds takes holds that yielder too.
func (r *Runner) seatTakers(ctx context.Context, list []tracker.Item, issues *pool, paused bool) {
	issues.takers, issues.started = nil, nil

	if issues.stepping == nil {
		return
	}

	waiting, forBreakage := r.nameTakers(ctx, list, issues, paused)
	if len(waiting) <= issues.free() {
		return
	}

	taken, err := r.t.FirstTakes(ctx, issues.ids)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: first takes: %v", err)

		return
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	for range len(waiting) - issues.free() {
		victim := r.newestYielder(list, issues, taken)
		if victim == 0 {
			return
		}

		issues.release(victim)
		r.unseated[victim] = true

		if forBreakage && r.breakTake {
			r.breakHeld[victim] = true
		}
	}
}

// nameTakers sets the pool's takers and started waiters and returns the takers waiting for a slot, saying whether a
// breakage is one of them.
func (r *Runner) nameTakers(ctx context.Context, list []tracker.Item, issues *pool, paused bool) (waiting []int64, breakage bool) {
	now := &takeNow{paused: paused, leaderHold: r.LeaderHold()}
	open := r.Breakage()

	for k := range list {
		i := &list[k]

		taker, waits := r.takerOf(ctx, i, issues, now)
		switch {
		case !taker:
			continue
		case startedWaiter(i):
			issues.started = append(issues.started, i.ID)
		}

		issues.takers = append(issues.takers, i.ID)

		if waits {
			waiting = append(waiting, i.ID)
			breakage = breakage || slices.Contains(open, i.ID)
		}
	}

	return waiting, breakage
}

// takerOf says a mayTake issue takes a slot ahead of the queue now and, holding none, waits for one: a slot waiter or
// groomed issue the take would take, or one in work; a started slot waiter takes too.
func (r *Runner) takerOf(ctx context.Context, i *tracker.Item, issues *pool, now *takeNow) (taker, waits bool) {
	takes := r.mayTake(i)

	switch {
	case slotWaiter(i):
		ok := (takes || startedWaiter(i)) && r.waiterTakes(ctx, i, now)

		return ok, ok
	case !takes:
		return false, false
	case i.State == tracker.StateGroomed:
		ok := r.groomedTakes(i, now)

		return ok, ok
	case i.State != tracker.StateWorking:
		return false, false
	case issues.holds(i.ID):
		r.seated(i.ID)

		return true, false
	}

	ok := r.stepsNext(ctx, i.ID)

	return ok, ok
}

// waiterTakes says the slot waiter resumes once a slot is free: the pick or the resume would start it.
func (r *Runner) waiterTakes(ctx context.Context, i *tracker.Item, now *takeNow) bool {
	return !now.leaderHold && r.startableWaiter(ctx, i) && r.breakageAdmits(i)
}

// groomedTakes says the take would take the groomed issue.
func (r *Runner) groomedTakes(i *tracker.Item, now *takeNow) bool {
	return !now.leaderHold && (!now.paused || i.Run == tracker.RunStart) && r.intakeMay(i)
}

// barredTaker says the issue cannot use a slot now: stopped, handed to the steward, on the land path with neither the
// land ticket nor a conflict with main, as the claim holder has, held while main is red or on the user's before:* ask,
// or pausing after a failed take.
func (r *Runner) barredTaker(i *tracker.Item) bool {
	if r.takeDelayed(i) || r.land.PathBarred(i.ID) {
		return true
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	_, told := r.told[i.ID]

	return i.Run == tracker.RunStop || told || r.mainHeld[i.ID] || r.askWait[i.ID] != ""
}

// mayTake says the issue, of a takes level, started by the user and not seated since, holding the land ticket or the
// claim, or on the land path after a conflict, may take a slot now.
func (r *Runner) mayTake(i *tracker.Item) bool {
	return i.Kind == tracker.KindIssue &&
		(r.lvl().Takes(i.Level) || r.startPending(i) || r.land.HoldsLand(i.ID) || r.land.YieldedOnPath(i.ID)) &&
		!r.barredTaker(i)
}

// startPending says the user started the issue and it has held no slot since its run last changed.
func (r *Runner) startPending(i *tracker.Item) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return i.Run == tracker.RunStart && !r.seatedRun[i.ID]
}

// stepsNext says an issue in work with no slot would start a step in one: it has not moved yet, or the last tick left
// its next step waiting for a slot alone, not for the step's own limit or the Mac, nor free to run outside the shared slots.
func (r *Runner) stepsNext(ctx context.Context, id int64) bool {
	if _, moved := r.Move(id); !moved {
		return true
	}

	r.toldMu.Lock()
	next := r.NextStep[id]
	r.toldMu.Unlock()

	return next != "" && !r.land.ChecksFree(id, next) && !r.stepBarred(ctx, next)
}

// markLandMove marks the git work id's lane started before step as MarkChecks does, so it takes a checks place
// meanwhile; the work's end drops the mark.
func (r *Runner) markLandMove(id int64, step string) {
	if r.inflight[id] && step == tracker.StepChecks {
		r.land.MarkChecks(id)
	}
}

// newestYielder is the yieldsNow issue taken says was taken last, 0 for none; under toldMu.
func (r *Runner) newestYielder(list []tracker.Item, issues *pool, taken map[int64]int64) int64 {
	var newest, at int64

	for k := range list {
		if i := &list[k]; r.yieldsNow(i, issues) && (newest == 0 || taken[i.ID] > at) {
			newest, at = i.ID, taken[i.ID]
		}
	}

	return newest
}

// yieldsNow says the issue of a yielding level holds a slot between steps, no git work, off the land path, not urgent; under toldMu.
func (r *Runner) yieldsNow(i *tracker.Item, issues *pool) bool {
	return i.Kind == tracker.KindIssue && i.State == tracker.StateWorking && issues.holds(i.ID) && r.lvl().Yields(i.Level) &&
		issues.stepping[i.ID] == "" && !r.inflight[i.ID] && !r.land.OnPathLocked(i.ID) && !r.urgent(i)
}

func (r *Runner) holdForMain(id int64, held bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if held {
		r.mainHeld[id] = true
	} else {
		delete(r.mainHeld, id)
	}
}

// landMove says d is a land-path move of an issue on it or not: the land, queued checks, checks after an answered Land,
// a conflict coder.
func landMove(in *flow.Input, d *flow.Decision, on bool) bool {
	switch {
	case d.Kind == flow.Land || d.Queued:
		return true
	case d.Kind == flow.Launch && d.Step == tracker.StepChecks:
		return on || landAnsweredLast(in)
	}

	return on && land.Conflict(in, d)
}

// landAnsweredLast says the newest answer is a Land that stands and no code step has started since its ask.
func landAnsweredLast(in *flow.Input) bool {
	a := flow.NewestAnswer(in.Asks)

	return a != nil && landAnswer(a) && !flow.PhoneLandVoid(in) && !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepCode && s.ID > a.Step
	})
}

// markLandPath keeps an issue on the land path while its move is the land, its queued or later checks, its conflict
// coder, or a wait. A solo mark stays until the issue goes to code off that path or closes.
func (r *Runner) markLandPath(id int64, in *flow.Input, d *flow.Decision) {
	if in.Item.Kind != tracker.KindIssue {
		return
	}

	r.land.MarkPath(id, d, func(on bool) bool { return landMove(in, d, on) })
}

// unseat marks an issue in work that holds no slot, so its next step takes one from the pool.
func (r *Runner) unseat(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.unseated[id] = true
}

func (r *Runner) seated(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.unseated, id)
	r.seatedRun[id] = true
}

// failedHold says refreshOnce would refuse the item once a slot is free; an unreadable main head keeps the hold.
func (r *Runner) failedHold(ctx context.Context, in *flow.Input) bool {
	f, err := r.failureOf(ctx, kindRerun, in)
	if err != nil {
		return true
	}

	old, ok := r.savedFailure(ctx, in.Item.ID)

	return ok && old == f
}

// launchMove starts the step of f's move as StepWaits admits it, a rerun moved onto main first; queued checks form a
// land batch or take the land ticket before all that. A wait found here sets f's reason.
func (r *Runner) launchMove(ctx context.Context, in *flow.Input, f *flow.Final, free bool) (string, error) {
	d := &f.Move

	if d.Queued && r.queuedHolds(ctx, in, f, free) {
		return flow.Hold, nil
	}

	if r.previewDelayed(in, d.Step) {
		if in.Item.State == tracker.StateWorking {
			r.unseat(in.Item.ID)
		}

		f.Reason = "the " + d.Step + " step waits to retry its failed preview"
		if p := r.flaggedProblem(in.Item.ID); p != "" {
			f.Reason = "problem: " + p
		}

		return flow.Hold, nil
	}

	if r.StepWaits(in, f) {
		return r.waitForSlot(ctx, in, d, free), nil
	}

	if kind, due := r.laneDue(ctx, in, d); due {
		r.laneLeft(in.Item.ID, f, kind)

		return kind, nil
	}

	if worktreeStep(d.Step) && r.modulesPending(ctx, in.Item.ID) {
		f.Reason = "the " + d.Step + " step waits for what it needs: the worktree's node modules or the devkube lease"

		return flow.Hold, nil
	}

	r.unstick(ctx, in.Item.ID)

	if ran, err := r.checkInPatrol(ctx, &in.Item, d.Step, d.Quick); ran || err != nil {
		return d.Kind, err
	}

	var err error

	if sw := r.peekSweep(in.Item.ID, d.Step); sweptClean(in, sw) {
		err = r.closeSwept(ctx, in, d, sw)
	} else {
		err = r.start(ctx, &in.Item, d)
	}

	r.notePreview(in, d.Step, err)

	return d.Kind, err
}

// queuedHolds says queued checks wait: they leave the ticket to a ready land, formed a land batch or the land ticket is
// not theirs. A free ticket that checks.parallel alone bars stays untaken, and the checks go on to wait for that limit.
func (r *Runner) queuedHolds(ctx context.Context, in *flow.Input, f *flow.Final, free bool) bool {
	if r.leavesTicket(in.Item.ID, f) {
		return true
	}

	if r.formBatch(ctx, in, &f.Move, free) {
		f.Reason = reasonBatchRead
		if ids := r.land.BatchIDs(); len(ids) > 0 {
			f.Reason = batchRunReason(ids)
		}

		return true
	}

	id := in.Item.ID
	if f.Effects.Ticket == flow.TicketTake && f.Effects.LimitMark && !r.land.HoldsTicket(id) {
		r.land.DueClaim(id, true) // a claim holder barred by checks.parallel stays due

		return false
	}

	return !r.takeTicket(id, f.Effects.Ticket)
}

// laneLeft books a step left to its lane's git work or, kind Leader, to the leader, which frees queued checks' ticket,
// and sets f's reason.
func (r *Runner) laneLeft(id int64, f *flow.Final, kind string) {
	d := &f.Move
	f.Reason = reasonOutsideTick

	if kind == flow.Leader {
		f.Reason = "handed to the steward: the move onto main before the " + d.Step + " step failed"
	}

	if d.Queued && kind == flow.Leader {
		r.land.Release(id)
	}

	r.markLandMove(id, d.Step)

	if kind == flow.Launch && d.Step == tracker.StepChecks {
		r.checksPrep[id] = true
	}
}

// booksNoSlot says the issue's step books no shared slot.
func (r *Runner) booksNoSlot(i *tracker.Item, step string) (slotless bool) {
	return r.land.ChecksFree(i.ID, step) || !r.lvl().TakesSlot(step)
}

// stepBarred says step cannot start now, whatever the slots: its own limit is reached or the Mac holds it.
func (r *Runner) stepBarred(ctx context.Context, step string) bool {
	return r.stepFull(ctx, step) || r.MacHolds(ctx, step) != ""
}

// LimitHold takes one of a step's own limit: an open issue step, or with Item 0 main's warm run.
type LimitHold struct {
	Item int64
	Step string
}

// HolderList names what holds a limit, Item 0 being main's warm run; "none" for nothing.
func HolderList(holds []LimitHold) string {
	names := make([]string, len(holds))

	for k, h := range holds {
		names[k] = "main's warm run"
		if h.Item != 0 {
			names[k] = "#" + strconv.FormatInt(h.Item, 10)
		}
	}

	return cmp.Or(strings.Join(names, ", "), "none")
}

// limitHolders are the open issue steps of the steps with their own limit, in step order, a land batch's once, then the
// land ticket holder whose lane moves onto main before its checks or is read after that move.
func (r *Runner) limitHolders(ctx context.Context) []LimitHold {
	var out []LimitHold

	for _, h := range r.openIssueSteps(ctx) {
		if r.lvl().StepLimit(h.Step) > 0 && (h.Step != tracker.StepChecks || !r.land.Rider(h.Item)) {
			out = append(out, h)
		}
	}

	r.toldMu.Lock()
	marked := r.land.MarkedLocked(r.readPendingLocked)
	r.toldMu.Unlock()

	for _, id := range marked {
		if h := (LimitHold{Item: id, Step: tracker.StepChecks}); id != 0 && r.lvl().StepLimit(h.Step) > 0 && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}

	return out
}

// openIssueSteps are the open steps of issues, oldest first; the advance in progress reads them once until a move of
// it may start a step.
func (r *Runner) openIssueSteps(ctx context.Context) []LimitHold {
	cached := r.tickPool != nil
	if cached && r.tickHolds != nil {
		return r.tickHolds
	}

	open, err := r.t.OpenStepKinds(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return nil
	}

	out := []LimitHold{}

	for _, s := range open {
		if s.Kind == tracker.KindIssue {
			out = append(out, LimitHold{Item: s.Item, Step: s.Step})
		}
	}

	if cached {
		r.tickHolds = out
	}

	return out
}

// stillIdle says the move kind of an advance starts no step, so the advance's open steps stay as read.
func stillIdle(kind string) bool {
	return kind == "" || kind == engine.WaitSlot || kind == waitRead || kind == flow.Hold
}

// limitAhead says the issues ahead of id in r.order leave it no checks place: one, its last lane read not failed, waits
// for the checks limit, or holdersFor fill it; false for other steps; under mu.
func (r *Runner) limitAhead(ctx context.Context, id int64, step string) bool {
	if step != tracker.StepChecks {
		return false
	}

	if limit := r.lvl().StepLimit(step); limit > 0 && len(r.holdersFor(ctx, id, step)) >= limit {
		return true
	}

	return slices.ContainsFunc(r.order[:r.placeOf(id)], func(n int64) bool {
		return r.LimitWait[n] && r.Waiting[n] == tracker.StepChecks && !r.readFailed(n)
	})
}

// holdersFor are what takes step's limit as id meets it: stepHolders and, for checks, one place for each issue ahead
// of id preparing its own; under mu.
func (r *Runner) holdersFor(ctx context.Context, id int64, step string) []LimitHold {
	out := slices.DeleteFunc(r.stepHolders(ctx), func(h LimitHold) bool { return h.Step != step })
	if step != tracker.StepChecks {
		return out
	}

	for _, n := range r.order[:r.placeOf(id)] {
		h := LimitHold{Item: n, Step: step}
		if r.checksPrep[n] && (r.inflight[n] || r.readPending(n)) && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}

	return out
}

// waitsForChecksLimitOnly says the issue's move waits for the checks limit, not the Mac; under mu.
func (r *Runner) waitsForChecksLimitOnly(id int64) bool {
	_, mac := r.MacWait[id]

	return r.LimitWait[id] && r.Waiting[id] == tracker.StepChecks && !mac
}

func checksHolds(holds []LimitHold) []LimitHold {
	return slices.DeleteFunc(slices.Clone(holds), func(h LimitHold) bool { return h.Step != tracker.StepChecks })
}

// stepHolders are limitHolders and main's warm run while it takes one of the checks limit: it runs, or is due with one
// free.
func (r *Runner) stepHolders(ctx context.Context) []LimitHold {
	out := r.limitHolders(ctx)

	limit := r.lvl().StepLimit(tracker.StepChecks)
	if limit > 0 && r.checks.TakesCheck() && (r.checks.Warming() || len(checksHolds(out)) < limit) {
		out = append(out, LimitHold{Step: tracker.StepChecks})
	}

	return out
}

// worktreeStep is an issue step that builds or serves the lane, so it waits for the lane's node modules.
func worktreeStep(step string) bool {
	switch step {
	case tracker.StepCode, tracker.StepChecks, tracker.StepReview, tracker.StepDesign, tracker.StepMockup:
		return true
	}

	return false
}

// stepFull says step has its own limit and that is all taken.
func (r *Runner) stepFull(ctx context.Context, step string) bool {
	limit := r.lvl().StepLimit(step)

	return limit > 0 && len(slices.DeleteFunc(r.stepHolders(ctx), func(h LimitHold) bool { return h.Step != step })) >= limit
}

// waitForSlot parks the step d names until a slot is free; an issue that had one, waiting for its step's limit, keeps it
// unless seatIssueMove releases a land-path holder's waiting for checks alone.
func (r *Runner) waitForSlot(ctx context.Context, in *flow.Input, d *flow.Decision, free bool) string {
	if !r.failedHold(ctx, in) {
		r.unflag(ctx, in.Item.ID)
	}

	if !free && in.Item.State == tracker.StateWorking {
		r.unseat(in.Item.ID)
	}

	return r.WaitForSlot(in.Item.ID, d.Step)
}

// checkInPatrol runs an issue's checks itself, a leader's retry text carried into the step's report, and a pull request's
// code step.
func (r *Runner) checkInPatrol(ctx context.Context, item *tracker.Item, step string, quick bool) (bool, error) {
	if item.Shape.Pull && step == tracker.StepCode {
		return true, r.applyPull(ctx, item)
	}

	if item.Kind != tracker.KindIssue || step != tracker.StepChecks {
		return false, nil
	}

	retry, err := r.t.ChecksRetryText(ctx, item.ID)
	if err != nil {
		return false, err
	}

	r.land.MarkChecks(item.ID)

	return true, r.checkIssue(ctx, item, retry, quick)
}

// probeSession is the browser REPL session that asks whether cmux answers.
const probeSession = "patrol-probe"

// extra is servePreview on the tick: a failure ends the preview.
func (r *Runner) extra(ctx context.Context, id int64, step string) (string, error) {
	if !engine.IsDesign(step) || !r.previews.Serves() {
		return "", nil
	}

	defer r.TickStage("preview", time.Now())

	out, err := r.servePreview(ctx, id, step)
	if err != nil {
		free := context.WithoutCancel(ctx)
		r.previews.End(free, Lane(id), r.lastDesign(free, 0))

		return "", fmt.Errorf("%w: %w", errPreviewFailed, err)
	}

	return out, nil
}

// servePreview serves what a step's prompt adds before the brief: the preview pages a designer looks at and, on a design
// step, the lane's change. It is safe off the tick.
func (r *Runner) servePreview(ctx context.Context, id int64, step string) (string, error) {
	if !engine.IsDesign(step) || !r.previews.Serves() {
		return "", nil
	}

	var out string

	err := cmux.LockPage(ctx, probeSession, "", nil)
	if errors.Is(err, cmux.ErrUnavailable) {
		err = fmt.Errorf("cmux is unavailable: %w", err)
	} else {
		out, err = r.previews.Preview(ctx, Lane(id), step == tracker.StepMockup)
	}

	if err != nil {
		return "", err
	}

	if step == tracker.StepDesign {
		out += r.lanePrompt(ctx, r.Worktree(id))
	}

	return out, nil
}

// takeServed is what was served for the issue's step outside the tick; false for any other step or none stored.
func (r *Runner) takeServed(id int64, step string) (servedPreview, bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	s, ok := r.served[id]
	if !ok || s.step != step {
		return servedPreview{}, false
	}

	delete(r.served, id)

	return s, true
}

func (r *Runner) start(ctx context.Context, i *tracker.Item, d *flow.Decision) error {
	id := i.ID

	var (
		sw    *Sweep
		swErr error
	)

	if res := r.takeSweep(id, d.Step); res != nil {
		sw, swErr = &res.sweep, res.err
	}

	served, ok := r.takeServed(id, d.Step)
	extra := served.page

	if !ok {
		var err error
		if extra, err = r.extra(ctx, id, d.Step); err != nil {
			return err
		}
	}

	if d.Step == tracker.StepDesign && r.previews.Serves() {
		extra += sweepPrompt(sw, swErr)
	}

	delta, isolated := r.deltaPrompt(ctx, d, i)
	extra += disputePrompt(d) + addPrompt(d) + r.narrowPrompt(ctx, d, id) + delta

	if d.Step == tracker.StepReview {
		r.MarkResumable(id, isolated, d.Delta)
	}

	if d.Step == tracker.StepCode {
		if merr := r.laneModules(ctx, r.Worktree(id)); merr != nil {
			return merr
		}
	}

	// The started step changes the open steps a limit reads.
	r.tickHolds = nil

	return r.StartStep(ctx, i, d, extra+served.dump, &engine.Start{Launch: r.launch, Failed: r.stopPreview})
}

// addPrompt names the files a plan or groom launch must cover; "" when the move adds none.
func addPrompt(d *flow.Decision) string {
	where := map[string]string{tracker.StepPlan: "plan's `files`", tracker.StepGroom: "groom's `fix`"}[d.Step]
	if len(d.Add) == 0 || where == "" {
		return ""
	}

	return "Name these files in the " + where + ": " + strings.Join(d.Add, ", ") + "\n"
}

// disputePrompt puts a dispute amend's blockers to the lead; "" for any other move.
func disputePrompt(d *flow.Decision) string {
	if d.Reason != flow.ReasonDispute {
		return ""
	}

	return "Dispute: these blockers still stand after the check's rounds. Take each in as a done_when line, scope it out " +
		"of the card, or keep the card as it is and say why in report; a kept card goes to the steward.\n- " +
		strings.Join(contract.Lines(d.Dispute), "\n- ") + "\n"
}

// plainFiles sets the files outside git the issue's land writes.
func (r *Runner) plainFiles(ctx context.Context, in *flow.Input) error {
	files, err := r.proposals.Files(ctx, in.Item.ID, proposal.Plain)
	for _, f := range files {
		in.Plain = append(in.Plain, f.Shown)
	}

	return err
}

// movedFiles are the issue's waiting proposals of files outside git whose live file changed or is no regular file now.
func (r *Runner) movedFiles(ctx context.Context, i *tracker.Item) ([]flow.MovedFile, error) {
	if r.proposals == nil || i.Kind != tracker.KindIssue {
		return nil, nil
	}

	list, err := r.proposals.List(ctx, proposal.Filter{Issue: i.ID, States: []proposal.State{proposal.Waiting}})
	if err != nil {
		return nil, fmt.Errorf("proposals of #%d: %w", i.ID, err)
	}

	var out []flow.MovedFile

	for _, p := range list {
		if p.Target != proposal.Plain {
			continue
		}

		moved, merr := p.Moved()
		if merr != nil && !errors.Is(merr, proposal.ErrNotFile) {
			return nil, fmt.Errorf("proposal %d: %w", p.ID, merr)
		}

		if moved {
			out = append(out, flow.MovedFile{Proposal: p.ID, Shown: p.Display()})
		}
	}

	return out, nil
}

// sentBack is how many lead send-backs hand an issue to the steward.
func (r *Runner) sentBack() int {
	if n := r.FlowLimits(tracker.KindIssue).SentBack; n > 0 {
		return n
	}

	return flow.DefaultLimits().SentBack
}
