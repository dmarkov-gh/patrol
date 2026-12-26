// Package engine is the core the item flows plug into: the notices, holds and stops, the checkouts and the handler
// of each kind; it imports no flow but the shared flow package.
package engine

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"patrol/internal/awake"
	"patrol/internal/bus"
	"patrol/internal/devkube"
	"patrol/internal/flow"
	"patrol/internal/paths"
	"patrol/internal/queue"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// Config is what the wiring hands the engine; a nil interface takes its no-op.
type Config struct {
	Board    Board
	Gates    Gates
	Asks     Asks
	Steps    Steps
	Tunables Tunables
	// Limits are an issue's and a review's flow limits, PartLimits a part's.
	Limits, PartLimits flow.Limits
	// Slots are how many items of each kind may have a step running at once.
	Slots map[tracker.Kind]int
	// StepLimits are how many of a part's or review's step may run at once; absent or 0: no limit.
	StepLimits map[tracker.Kind]map[string]int
	// Awake keeps the Mac awake while patrol works a step itself; nil: one over awake.Hold.
	Awake *awake.Keeper
	// Levels are the issues section: levels and the steps' limits; nil: queue.Default.
	Levels      *queue.Config
	StepTimeout time.Duration
	// ContextSave is the context percent below which a step resumes its role's conversation; zero: never.
	ContextSave int
}

// Engine is the core state the item flows share; mu guards a tick, toldMu the notice maps.
type Engine struct {
	paths    *paths.Paths
	t        *tracker.Store
	sessions Sessions

	board Board
	gate  Gates
	asks  Asks
	steps Steps
	tun   *Tunables

	flowLimits, partLimits flow.Limits

	parts   PartHandler
	reviews ReviewHandler
	issues  Issues
	issueCo Checkout

	proposals ProposalLister

	// Facts in table notice, the maps their cache: told, flagged, dirtyTold, described, unready, orphaned.
	mu        sync.Mutex
	toldMu    sync.Mutex
	told      map[int64]string       // the steward notice last sent per issue
	flagged   map[int64]string       // the problem last recorded per issue
	orphaned  map[int64]bool         // lanes whose missing history with main was reported; under toldMu
	dirtyTold map[int64]string       // the dirty live local/ files last noted per issue
	dirtyAt   map[int64]string       // the dirtyKeyOf stillDirty last found each issue dirty at; under toldMu
	described map[int64]string       // the describe failure last reported per part
	unready   map[int64]string       // the ready failure last reported per part
	inflight  map[int64]bool         // items whose ship, post or lane work runs outside the tick; under mu
	moves     map[int64]LastMove     // under mu
	taking    map[int64]tracker.Kind // parts and reviews whose checkout is created outside the tick; under mu
	moved     map[MovedKey]string    // reviewed snapshots carried onto a moved base, "" for none; under toldMu
	synced    map[int64]string       // origin head each part's branch last synced to outside the tick; under toldMu
	Resumable map[int64]string       // judged review starts: why the round may not resume, "" when it may; under toldMu

	flights  supervise.Node
	checks   checkStop
	cutDowns []devkube.Lease // downs StopChecks cut, not rerun before a resume; under mu

	checkCancels sync.Map // the context.CancelFunc of each running checks step's work, by step id

	holding bool // an update waits for patrol's own steps and flights, so no make or checks step or flight opens; under mu
	quiet   bool // a cache clean runs, so no tick opens a step; under mu

	noticesRestored bool // the stored notices were read into the notice maps; under toldMu

	ends map[int64]*StepEnd // each item's step end read outside the tick, not yet applied; under toldMu

	trees     map[int64]treeSeen      // each part's last checkout read; under toldMu
	treeReads map[int64]chan struct{} // the running refresh of each, closed once stored; under toldMu

	tick     *TickTimer    // the pass in progress; under mu
	SlowTick time.Duration // a pass holding mu longer than this is logged; 0: slowTickAfter

	// The slots, read by the issue flow too.
	Busy      map[tracker.Kind]int // busy issue slots, parts and reviews with a step running after the last tick; under toldMu
	Holders   []int64              // the issues holding a slot after the last tick, as Busy counts them; under toldMu
	TickSeats map[tracker.Kind]int // the seats of the advance in progress; under mu
	// SlotWait are the items whose next step waits for a free slot, issues waiting `slot` too; under toldMu.
	SlotWait   map[tracker.Kind][]int64
	NextStep   map[int64]string // the step each of those waits to start; under toldMu
	FrozenStep map[int64]string // the step each held item waits to start; under toldMu

	waitsKept  map[int64]string // the slot waits last stored; under mu
	waitsWrote bool             // one such store succeeded since the start; under mu

	// The tick's waits, read by the issue flow too.
	FrozenNow map[int64]string // this tick's frozen steps, each item's step it waits to start; under mu
	MacWait   map[int64]string // this tick's items the Mac holds, with the check holding each; under mu
	MacWaits  map[int64]string // MacWait after the last tick; under toldMu
	LimitWait map[int64]bool   // this tick's issues whose next step waits for its step's own limit; under mu
	Waiting   map[int64]string // this tick's items waiting for a slot, with the step each waits to start; under mu
	Slotless  map[int64]bool   // this tick's issues that started a step booking no slot; under mu

	indexDiffs sync.Map // each worktree's last indexDiff: a cached diff reads only the index and base

	// Seams tests swap: the Mac's awake hold, the clock decisions and idle time are read from, when Build built the
	// engine, the clock sleep is read from and the make run, checks the item whose checks step runs it, else 0.
	Keeper    *awake.Keeper
	Clock     func() time.Time
	Started   time.Time
	ReadClock func() ClockReading
	LastRead  ClockReading // under mu
	MakeRun   func(ctx context.Context, wt, target string, checks int64, log io.Writer) error

	limits atomic.Pointer[Running]

	ItemWait time.Duration // zero: ItemTimeout
	EndWait  time.Duration // how long a settle waits for its end flights; zero: EndWaitAfter

	StepTimeout     time.Duration
	MakeAfterReview []string // the make targets a part runs after its review
	ContextSave     int      // Config.ContextSave
}

// Running are the limits in effect, as Config names them. SetRunning swaps them whole; only tests change a set one.
type Running struct {
	Slots      map[tracker.Kind]int
	StepLimits map[tracker.Kind]map[string]int
	Levels     *queue.Config
}

// Build is the engine of the loop and the CLI; c may leave any dependency nil for its no-op.
func Build(p *paths.Paths, t *tracker.Store, s Sessions, c *Config) *Engine {
	tun := c.Tunables

	r := &Engine{
		paths: p, t: t, sessions: s,
		board: cmp.Or[Board](c.Board, NoBoard{}), gate: cmp.Or[Gates](c.Gates, NoGates{}),
		asks: cmp.Or[Asks](c.Asks, NoAsks{}), steps: cmp.Or[Steps](c.Steps, NoSteps{}), tun: &tun,
		flowLimits: c.Limits, partLimits: c.PartLimits,
		told: map[int64]string{}, flagged: map[int64]string{}, orphaned: map[int64]bool{},
		dirtyTold: map[int64]string{}, dirtyAt: map[int64]string{}, described: map[int64]string{},
		unready:  map[int64]string{},
		inflight: map[int64]bool{}, moves: map[int64]LastMove{}, taking: map[int64]tracker.Kind{}, Busy: map[tracker.Kind]int{},
		ends: map[int64]*StepEnd{}, moved: map[MovedKey]string{}, synced: map[int64]string{},
		trees: map[int64]treeSeen{}, treeReads: map[int64]chan struct{}{},
		SlotWait:  map[tracker.Kind][]int64{},
		Resumable: map[int64]string{}, ContextSave: c.ContextSave,
		Keeper: cmp.Or(c.Awake, awake.NewKeeper(awake.Hold)), Clock: time.Now, Started: time.Now(),
		StepTimeout: c.StepTimeout,
	}

	slots := map[tracker.Kind]int{}
	maps.Copy(slots, c.Slots)
	r.SetRunning(&Running{Slots: slots, StepLimits: c.StepLimits, Levels: cmp.Or(c.Levels, queue.Default())})

	r.ReadClock = r.wallReading
	r.LastRead = r.Reading()
	r.MakeRun = r.patrolMake

	return r
}

// Running are the limits in effect now; a decision reads them anew and keeps no copy.
func (r *Engine) Running() *Running {
	if v := r.limits.Load(); v != nil {
		return v
	}

	return &Running{}
}

// SetRunning puts v in effect; a step already running goes on.
func (r *Engine) SetRunning(v *Running) { r.limits.Store(v) }

// Levels is the issues section in effect, the built-in one for an engine built without it.
func (r *Engine) Levels() *queue.Config {
	if l := r.Running().Levels; l != nil {
		return l
	}

	return queue.Default()
}

// Handle registers h as the handler of kind's items.
func (r *Engine) Handle(kind tracker.Kind, h Handler) {
	switch kind { //nolint:exhaustive // only parts and reviews have a handler
	case tracker.KindPart:
		if p, ok := h.(PartHandler); ok {
			r.parts = p
		}
	case tracker.KindReview:
		if v, ok := h.(ReviewHandler); ok {
			r.reviews = v
		}
	}
}

// HandleIssues registers the issue flow's hooks and the issues' checkout.
func (r *Engine) HandleIssues(h Issues, co Checkout) { r.issues, r.issueCo = h, co }

// Locks are the tick's lock and the notice maps' lock.
func (r *Engine) Locks() (mu, told *sync.Mutex) { return &r.mu, &r.toldMu }

// Shared are the engine's deps and maps the issue flow reads and writes in place.
type Shared struct {
	Paths     *paths.Paths
	Store     *tracker.Store
	Sessions  Sessions
	Board     Board
	Gates     Gates
	Asks      Asks
	Steps     Steps
	Tunables  *Tunables
	Told      map[int64]string
	Flagged   map[int64]string
	Orphaned  map[int64]bool
	DirtyTold map[int64]string
	DirtyAt   map[int64]string
	Described map[int64]string
	Inflight  map[int64]bool
	Flights   *supervise.Node
}

// Shared is what the engine shares with the issue flow.
func (r *Engine) Shared() Shared {
	return Shared{Paths: r.paths, Store: r.t, Sessions: r.sessions, Board: r.board, Gates: r.gate, Asks: r.asks,
		Steps: r.steps, Tunables: r.tun, Told: r.told, Flagged: r.flagged, Orphaned: r.orphaned, DirtyTold: r.dirtyTold,
		DirtyAt: r.dirtyAt, Described: r.described, Inflight: r.inflight, Flights: &r.flights}
}

// Slots is the kind's slot limit, its busy slots (the issue pool's, else items running a step) and those waiting for one.
func (r *Engine) Slots(kind tracker.Kind) (limit, busy int, waiting []int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.Limit(kind), r.Busy[kind], slices.Clone(r.SlotWait[kind])
}

// NextSteps is the step each item waits for a slot to start, as of the last tick.
func (r *Engine) NextSteps() map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return maps.Clone(r.NextStep)
}

// Frozen is the step each held item waits to start, as of the last tick.
func (r *Engine) Frozen() map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return maps.Clone(r.FrozenStep)
}

// Flights is the node of the work the engine does outside its ticks.
func (r *Engine) Flights() *supervise.Node { return &r.flights }

// Sayf prints a line on the board.
func (r *Engine) Sayf(format string, args ...any) { r.board.Sayf(format, args...) }

// Errorf prints a failure and journals it under key; a cancelled context (reload, stop) only prints.
func (r *Engine) Errorf(ctx context.Context, key string, err error, format string, args ...any) {
	r.ErrorfFor(ctx, key, 0, "", err, format, args...)
}

// ErrorfFor is Errorf for a failure of item and its task, which the journal event carries.
//
//nolint:goprintffuncname // the name is the plan's, and #1267 reads it
func (r *Engine) ErrorfFor(ctx context.Context, key string, item int64, task string, err error, format string, args ...any) {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		r.Sayf(format, args...)

		return
	}

	r.board.Errorf(ctx, key, item, task, format, args...)
}

// WarnfFor prints a line that is no failure and logs it as a warning under key for item and its task.
//
//nolint:goprintffuncname // named like ErrorfFor
func (r *Engine) WarnfFor(key string, item int64, task, format string, args ...any) {
	r.board.Warnf(key, item, task, format, args...)
}

// Wake runs a tick soon.
func (r *Engine) Wake() { r.steps.Wake() }

// Tell sends text to the leader of the item's kind, about the item and, for a part, its task.
func (r *Engine) Tell(ctx context.Context, i *tracker.Item, text string) {
	about := bus.Topic{Item: i.ID}
	if i.Kind == tracker.KindPart {
		about.Task = i.Task
	}

	r.board.Tell(ctx, tracker.LeaderOf(i.Kind), text, about)
}

// TellStep is Tell from the item step st: the row names the step that sent it.
func (r *Engine) TellStep(ctx context.Context, i *tracker.Item, st *tracker.Step, text string) {
	about := bus.Topic{Item: i.ID, Step: st.ID}
	if i.Kind == tracker.KindPart {
		about.Task = i.Task
	}

	r.board.Tell(ctx, tracker.LeaderOf(i.Kind), text, about)
}

// Paused says no item of kind is taken now.
func (r *Engine) Paused(ctx context.Context, kind tracker.Kind) bool {
	return r.gate.Paused(ctx, kind)
}
