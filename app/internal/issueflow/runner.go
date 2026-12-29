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
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/awake"
	"patrol/internal/checkout"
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
	"patrol/internal/roles"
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
	// Figures lists the Health figures with their values for a groom; nil: none.
	Figures func(ctx context.Context) (string, error)
	Part    partflow.Deps
	Review  reviewflow.Deps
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
	// StepLimits are engine.Config.StepLimits.
	StepLimits map[tracker.Kind]map[string]int
	Levels     *queue.Config // the issues section: levels and the steps' limits; nil: queue.Default
	// LayoutRules are the rules of LayoutRules() whose breaches a sweep finds go to the coder; none: all are only noted.
	LayoutRules []string
	// LaneHeld says a lane proposal may hold rel; nil: none but tracker.WorkerBrief.
	LaneHeld func(rel string) bool
	// UnlistedCalls are gate.UnlistedCalls; nil: a plan without a grants file is refused.
	UnlistedCalls func(tb *roles.Table, file, text string) (role string, calls [][]string)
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

	idleSaid   map[int64]string   // the step and reason last logged per idle issue; under mu
	parked     map[int64]string   // landed issues holding since their last full pass, by reason; under mu
	works      map[int64]laneWork // the named work each issue's lane does outside the tick; under mu
	paused     map[int64]pauses   // under mu
	pageFormat string
	tun        *Tunables
	proposals  Proposals
	figures    func(ctx context.Context) (string, error)
	ownTimeout time.Duration // tests only: bounds a make or checks step without the stale-step sweep

	layoutRules []string // Config.LayoutRules
	// Config's funcs of the same names.
	laneHeld      func(rel string) bool
	unlistedCalls func(tb *roles.Table, file, text string) (string, [][]string)

	checks     *checks.Checks
	land       *land.Land
	judgeWaits deputyWaits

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
	tickHolds   []tracker.OpenStep      // the open issue steps the advance in progress read; nil: read anew; under mu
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
	live        livePages               // the live pages; under toldMu
	replays     asides                  // the gate replays; under toldMu
	configRuns  asides                  // the worktree builds asked whether they accept config.yml; under toldMu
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
		Tunables: c.Tunables.WithDefaults(&defaults), Limits: c.Limits, PartLimits: c.PartLimits, Slots: c.Slots, StepLimits: c.StepLimits,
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
		idleSaid: map[int64]string{}, parked: map[int64]string{}, works: map[int64]laneWork{}, paused: map[int64]pauses{},
		proposals: c.Proposals, figures: c.Figures, layoutRules: c.LayoutRules,
		laneHeld: c.LaneHeld, unlistedCalls: c.UnlistedCalls,
		landing: map[int64]bool{}, preparing: map[int64]*lanePrep{}, unseated: map[int64]bool{},
		moving: map[int64]bool{}, refreshed: map[int64]string{},
		same: map[sameKey]int64{}, building: map[int64]*previewRun{}, replays: newAsides(), configRuns: newAsides(),
		prebuilt: map[int64]builtAt{}, served: map[int64]servedPreview{},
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

// SetRunning puts v in effect: check commands that wait for a place take the ones it adds, and a tick runs soon.
func (r *Runner) SetRunning(v *engine.Running) {
	r.Engine.SetRunning(v)
	r.checks.LimitsChanged()
	r.wake()
}

// Take puts a groomed or waiting issue, or a new part, to work in its checkout; the issue holds no slot until a step.
func (r *Runner) Take(ctx context.Context, i *tracker.Item) error {
	if i.Kind == tracker.KindPart {
		if _, err := r.Parts().Shape(ctx, i); err != nil {
			return err
		}
	}

	laneKept := r.laneKept(i.ID)

	if err := r.checkout(i.Kind).Create(ctx, i); err != nil {
		return err
	}

	if i.Kind == tracker.KindIssue {
		r.unseat(i.ID)
	}

	if err := r.moveOut(ctx, i, laneKept); err != nil {
		return err
	}

	r.sayf("%s: took #%d %s", tracker.LeaderOf(i.Kind), i.ID, i.Title)
	r.wake()

	return nil
}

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
		return restoreProposed(ctx, wt, p)
	})
	if err == nil {
		r.wake()
	}

	return err
}

// WithdrawProposal is RejectProposal for the issue's own code step: it may run, and only the proposal's file must be merged.
func (r *Runner) WithdrawProposal(ctx context.Context, id, prop int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.proposals == nil {
		return errNoProposals
	}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return err
	}

	if slices.ContainsFunc(open, func(st tracker.Step) bool { return st.Item == id && st.Step != tracker.StepCode }) {
		return fmt.Errorf("%w: #%d", errStepRunning, id)
	}

	r.endRead(id)

	wt := r.Worktree(id)

	_, err = r.proposals.WithdrawLane(ctx, id, prop, func(p *proposal.Proposal) error {
		if slices.Contains(r.unmerged(ctx, wt), p.Path) {
			return fmt.Errorf("%w: %s", errTreeConflict, p.Path)
		}

		return restoreProposed(ctx, wt, p)
	})
	if err == nil {
		r.wake()
	}

	return err
}

// restoreProposed puts p's file in wt back to main's; without a worktree there is none.
func restoreProposed(ctx context.Context, wt string, p *proposal.Proposal) error {
	if _, err := os.Stat(filepath.Join(wt, ".git")); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return restorePath(ctx, wt, p.Path)
}

// Unplanned are the files of files that neither tracker.PlannedPaths of the attempt nor the generated,
// lock and test rules cover (an issue's: only the protected or risky ones), and the step that can plan them.
func (r *Runner) Unplanned(ctx context.Context, id int64, files []string) (unplanned []string, step string, err error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return nil, "", err
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return nil, "", err
	}

	outside := contract.Outside(files, tracker.PlannedPaths(steps, i.Files),
		contract.Generated(os.DirFS(r.checkout(i.Kind).Dir(&i))), tracker.Extendable)
	for k := range outside {
		if i.Kind != tracker.KindIssue || !tracker.Extendable(outside[k].Path) {
			unplanned = append(unplanned, outside[k].Path)
		}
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

	writeList(&b, "done_when", tracker.DoneStrings(g.DoneWhen))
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

// PreviewBuilds is the step each issue's running preview build is for, one beside a review left out.
func (r *Runner) PreviewBuilds() map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	out := make(map[int64]string, len(r.building))
	for id, b := range r.building {
		if !b.beside {
			out[id] = b.step
		}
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

	if err := r.configCardOf(ctx, in); err != nil {
		return err
	}

	r.readApproved(ctx, in)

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

// moveOut puts the item whose checkout exists to working, in the attempt it left when its stopped check goes on.
func (r *Runner) moveOut(ctx context.Context, i *tracker.Item, laneKept bool) error {
	goesOn := false

	if laneKept && i.Kind == tracker.KindIssue && !i.Shape.Pull && i.State == tracker.StateGroomed && i.Attempt > 0 {
		var err error

		if goesOn, err = r.goesOn(ctx, i); err != nil {
			return err
		}
	}

	var err error

	if goesOn {
		err = r.t.ResumeStopped(ctx, i.ID)
	} else {
		err = toWork(ctx, r.t, i)
	}

	if err != nil || i.Kind != tracker.KindIssue {
		return err
	}

	r.dropTakeDelay(i.ID)
	r.DropMove(i.ID)

	if _, serr := os.Stat(r.sketchPendingDir(i.ID)); serr == nil {
		return r.recordSketch(ctx, i)
	}

	return nil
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
		for _, dep := range tracker.DepsOf(list, []int64{i.ID}) {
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
		for _, dep := range tracker.DepsOf(list, []int64{list[k].ID}) {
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

// move carries out the move of the decision f of the item in.
func (r *Runner) move(ctx context.Context, in *flow.Input, f *flow.Final, free, again bool) (string, error) {
	i, d := &in.Item, &f.Move

	if d.Kind != flow.Hold && (d.Kind != flow.Launch || !engine.IsDesign(d.Step)) {
		r.dropServed(ctx, i.ID)
	}

	r.cutBeside(ctx, in, d)

	// After the move, so a refresh it starts holds these builds until the lane is on main.
	if waitsAside(in, &f.Next) {
		defer func() { r.startAsides(ctx, in) }()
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
	r.beginWork(id, "land")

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
			r.Keeper.Linger()
		}

		r.mu.Lock()
		delete(r.inflight, id)
		delete(r.landing, id)
		r.dropFlight(free, id)
		r.endWork(free, id)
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

	r.breakage, r.breakDeps = slices.Compact(ids), tracker.DepsOf(list, ids)

	var fixes []int64

	for k := range list {
		if len(list[k].MainRed) > 0 {
			fixes = append(fixes, list[k].ID)
		}
	}

	r.mainDeps = tracker.DepsOf(list, fixes)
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

// quickWait says the issue's last move is a quick checks round; under mu.
func (r *Runner) quickWait(id int64) bool {
	m, _ := r.Move(id)

	return m.Quick
}

// markLandMove marks the git work id's lane started before step as MarkChecks does, so it takes a checks place
// meanwhile; the work's end drops the mark.
func (r *Runner) markLandMove(id int64, step string) {
	if r.inflight[id] && step == tracker.StepChecks {
		r.land.MarkChecks(id)
	}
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

// markLandPath keeps an issue on the land path while its move is the land, its queued or later checks, its conflict
// coder, or a wait. A solo mark stays until the issue goes to code off that path or closes.
func (r *Runner) markLandPath(id int64, in *flow.Input, d *flow.Decision) {
	if in.Item.Kind != tracker.KindIssue {
		return
	}

	r.land.MarkPath(id, d, func(on bool) bool { return landMove(in, d, on) })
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

	if r.previewHolds(ctx, in, f) {
		return flow.Hold, nil
	}

	r.cutBeside(ctx, in, d) // previewHolds may have made the move refresh the lane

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

	// start takes the stored sweep.
	sw := r.peekSweep(in.Item.ID, d.Step)

	err := r.start(ctx, &in.Item, d)
	if err == nil {
		r.noteLayout(ctx, in.Item.ID, sw)
	}

	r.notePreview(in, d.Step, err)

	if d.Step == tracker.StepReview && err == nil {
		r.buildBeside(ctx, in)
	}

	return d.Kind, err
}

// queuedHolds says queued checks wait: they leave the ticket to a ready land, a land batch reads or picks them,
// or the land ticket is not theirs. A free ticket checks.parallel alone bars stays untaken: the checks wait for that limit.
func (r *Runner) queuedHolds(ctx context.Context, in *flow.Input, f *flow.Final, free bool) bool {
	if r.leavesTicket(in.Item.ID, f) {
		return true
	}

	if r.formBatch(ctx, in, &f.Move, free) {
		f.Reason = r.batchReason()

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

	if d.Quick {
		return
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

	if quick {
		r.sayQuickWait(ctx, item)
	} else {
		r.land.MarkChecks(item.ID)
	}

	return true, r.checkIssue(ctx, item, retry, quick)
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
		extra += sweepPrompt(sw, swErr) + layoutPrompt(r.layoutOf(id, sw), r.layoutRules) + r.pairsPrompt(id, sw)
	}

	delta, fresh := r.deltaPrompt(ctx, d, i)
	extra += disputePrompt(d) + r.narrowPrompt(ctx, d, id) + delta

	if d.Step == tracker.StepReview {
		r.MarkResumable(id, fresh, d.Delta)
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

// disputePrompt puts a dispute amend's blockers to the lead; "" for any other move.
func disputePrompt(d *flow.Decision) string {
	if d.Reason != flow.ReasonDispute {
		return ""
	}

	return "Dispute: these blockers still stand after the check's rounds. Take each in as a done_when line, scope it out " +
		"of the card, or keep the card as it is and say why in report; a kept card goes to the steward.\n- " +
		strings.Join(contract.Lines(d.Dispute), "\n- ") + "\n"
}

// sentBack is how many lead send-backs hand an issue to the steward.
func (r *Runner) sentBack() int {
	if n := r.FlowLimits(tracker.KindIssue).SentBack; n > 0 {
		return n
	}

	return flow.DefaultLimits().SentBack
}
