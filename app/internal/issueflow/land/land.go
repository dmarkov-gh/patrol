// Package land lands the issue flow's issues on main, one at a time or as a batch one checks run proves, and keeps the
// land ticket, the claim of a repeat conflict, the land path and the land delays.
package land

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

const (
	mainBranch = "main"
	noRenames  = engine.NoRenames
)

// The modes of Lands.Names.
const (
	NamesCommit = "commit"
	NamesText   = "text"
)

// Host is what a land needs of the issue flow.
type Host interface {
	Worktree(id int64) string
	Branch(id int64) string
	LockMain() (unlock func(), err error)
	MainHead(ctx context.Context) (string, error)
	// LaneBase is the main commit the worktree wt sits on.
	LaneBase(ctx context.Context, wt string) (string, error)
	// State is the lane's changed files and the hash of its change.
	State(ctx context.Context, id int64) (changed []string, tree string, err error)
	// LaneChange stages the worktree wt: its own changed files and the hash of its change with edits.
	LaneChange(ctx context.Context, wt string, edits []LocalEdit) (files []string, tree string, err error)
	// CommitMove squashes the lane into one commit on its fork from main; RebaseMove rebases it onto main.
	CommitMove(ctx context.Context, id int64, wt, subject string) error
	RebaseMove(ctx context.Context, id int64, wt string) error
	// HoldLane holds the lane until free against reads and every action that ends one. Called without mu.
	HoldLane(id int64) (free func())
	LocalEdits(ctx context.Context, id int64) ([]LocalEdit, error)
	// CheckLocalLive is a LocalDirtyError or LocalMovedError for a live local/ file the edits would overwrite.
	CheckLocalLive(ctx context.Context, id int64, edits []LocalEdit) error
	// LocalStamp names what LocalEdits reads; DirtyKey what CheckLocalLive reads, false when part of it is unread.
	LocalStamp(ctx context.Context, id int64) (string, error)
	DirtyKey(ctx context.Context, id int64) (string, bool)
	// ClaimFiles are the files the issue's land changes, its proposed local/ ones included.
	ClaimFiles(ctx context.Context, id int64) ([]string, error)
	Input(ctx context.Context, i *tracker.Item) (*flow.Input, error)
	Approved(ctx context.Context, in *flow.Input) (approved []flow.Reason, carried bool)
	OpenStepAsks(ctx context.Context, i *tracker.Item) ([]tracker.StepAsk, error)
	// DropUnproposed reverts the protected files no proposal holds and returns the note for the coder.
	DropUnproposed(ctx context.Context, id int64, files []string) string
	// Attempt is a land in the state it already failed in: stuck; fail records a failure in this state.
	Attempt(ctx context.Context, in *flow.Input) (stuck bool, fail func(context.Context, error), err error)
	// ReadBreakage reads the open breakage issues; MemberGates is ErrBatchRefused unless the member would still ride.
	ReadBreakage(ctx context.Context) error
	MemberGates(ctx context.Context, id int64) error
	// Landing says the issue's land runs outside the tick. Under mu.
	Landing(id int64) bool
	OwnTimeout() time.Duration
	// Pull is the pull request the issue lands, nil for none; PullHeld is a PullMovedError unless GitHub still has its head.
	Pull(ctx context.Context, id int64) (*tracker.Pull, error)
	PullHeld(ctx context.Context, id int64) error
	// DeputyHeld is ErrHeld for a deputy's Land of a held issue.
	DeputyHeld(ctx context.Context, id int64) error
}

// Checks runs the check commands of a land batch.
type Checks interface {
	// Batch runs the checks of changed on the batch worktree wt under timeout; i names the logs. It returns the go
	// tests that failed again.
	Batch(ctx context.Context, i *tracker.Item, wt string, changed []string, timeout time.Duration) (tracker.End, []Broken)
	QueueWarm(ui bool)
	// HoldsToken says text has name with no word character on either side.
	HoldsToken(text, name string) bool
	// Excerpts are the failure excerpts of the first broken tests, each after a blank line and its name.
	Excerpts(tests []Broken) string
}

// Lands is what a land carries outside git.
type Lands interface {
	LocalRepo() bool
	CommitLocal(ctx context.Context, rels []string, subject string) error
	CheckLocal(rel string, data []byte) error
	Check(ctx context.Context, issue int64, worktree string) error
	Names(ctx context.Context, mode, arg string) error
	Landed(ctx context.Context, issue int64)
	MainChanged(ctx context.Context, issue int64, changed []string, reload bool)
}

// Proposals are the issues' proposals a land checks and settles.
type Proposals interface {
	Files(ctx context.Context, issue int64, target proposal.Target) ([]proposal.File, error)
	Landed(ctx context.Context, issue int64, sha string) error
}

// Broken is a go test that failed again on the batch's rerun: its test file, "" when none is found, and its text.
type Broken struct{ Name, File, Text string }

// Delay is when a failed attempt may run again, and its wait.
type Delay struct {
	At   time.Time
	Wait time.Duration
}

// Next is the delay after one more failure.
func (d Delay) Next(first, most time.Duration) Delay {
	wait := first
	if d.Wait > 0 {
		wait = min(d.Wait+d.Wait, most)
	}

	return Delay{At: time.Now().Add(wait), Wait: wait}
}

func (d Delay) stored() tracker.LandDelay { return tracker.LandDelay{At: d.At, Wait: d.Wait} }

// Land lands issues over the engine, whose mu and toldMu it shares; its marks are stored as tracker.LandMarks.
type Land struct {
	*engine.Engine

	host      Host
	checks    Checks
	lands     Lands
	proposals Proposals

	paths     *paths.Paths
	t         *tracker.Store
	asks      engine.Asks
	tun       *engine.Tunables
	flights   *supervise.Node
	mu        *sync.Mutex
	toldMu    *sync.Mutex
	inflight  map[int64]bool   // under mu
	dirtyTold map[int64]string // the dirty live local/ files last noted per issue
	dirtyAt   map[int64]string // the DirtyKey StillDirty last found each issue dirty at; under toldMu

	landTicket   int64                 // the one issue that may land now, none while its conflict is resolved; stored; under toldMu
	landChecks   int64                 // the issue whose checks run in no shared slot, within checks.parallel, 0 for none; under toldMu
	landRead     int64                 // the land ticket holder keeping a checks place until its moved lane is read; under toldMu
	claim        landClaim             // the claim of one issue that conflicted again; under toldMu
	landYield    map[int64]int64       // each issue's newest done code step at its first land-path conflict, 0 for none; under toldMu
	landDelays   map[int64]Delay       // when a failed land may run again; under toldMu
	landPath     map[int64]bool        // issues from their land to main; one holds a slot only while a step runs; stored; under toldMu
	batchHeld    *Batch                // the land batch holding the ticket, nil for none; stored unless it is picking; under toldMu
	batchSize    int                   // the next land batch's size, 0 for issues.steps.land.batch; stored; under toldMu
	batchDelay   Delay                 // when a land batch may form again after one failed to build or land; under toldMu
	batchFault   func(at string) error // the land error at picked, outside, landed, forwarded, land-forward, land-forwarded, land-local
	landSolo     map[int64]bool        // issues that land alone until they go to code or close; stored; under toldMu
	landSplit    [][]int64             // the halves of a failed land batch, each checked as a batch next, first first; under toldMu
	landStored   tracker.LandMarks     // the land marks last read or stored; under mu
	landRestored bool                  // a tick read the stored land marks; until then none are stored; under mu
}

// New is the land of e's issues.
func New(e *engine.Engine, h Host, c Checks, l Lands) *Land {
	sh := e.Shared()
	mu, toldMu := e.Locks()

	return &Land{Engine: e, host: h, checks: c, lands: l, paths: sh.Paths, t: sh.Store, asks: sh.Asks, tun: sh.Tunables,
		flights: sh.Flights, mu: mu, toldMu: toldMu, inflight: sh.Inflight, dirtyTold: sh.DirtyTold, dirtyAt: sh.DirtyAt,
		landYield: map[int64]int64{}, landDelays: map[int64]Delay{}, landPath: map[int64]bool{}, landSolo: map[int64]bool{},
		batchFault: func(string) error { return nil }}
}

// SetProposals sets the store the lands check and settle proposals in; nil: none.
func (r *Land) SetProposals(p Proposals) { r.proposals = p }

// SetFault sets the test seam's error at each named point.
func (r *Land) SetFault(fault func(at string) error) { r.batchFault = fault }

// Delayed says the issue's last land failed and its next attempt is not due yet.
func (r *Land) Delayed(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	d, ok := r.landDelays[id]

	return ok && time.Now().Before(d.At)
}

// DelayLand sets the issue's next land attempt after a failure.
func (r *Land) DelayLand(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	wait := r.tun.LandRetryFirst
	if d, ok := r.landDelays[id]; ok {
		wait = min(d.Wait+d.Wait, r.tun.LandRetryMax)
	}

	r.landDelays[id] = Delay{At: time.Now().Add(wait), Wait: wait}
}

func (r *Land) ClearDelay(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.landDelays, id)
}

// Restore reads the stored land ticket, land path, delays and split once, keeping a ticket already taken; a failed read
// is retried. Under mu.
func (r *Land) Restore(ctx context.Context) {
	if r.landRestored {
		return
	}

	m, err := r.t.LandMarks(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-land", err, "runner: %v", err)

		return
	}

	r.toldMu.Lock()

	for _, id := range m.Path {
		r.landPath[id] = true
	}

	for _, id := range m.Solo {
		r.landSolo[id] = true
	}

	r.landTicket = cmp.Or(r.landTicket, m.Ticket)
	r.batchSize = m.Size

	for id, d := range m.Delays {
		if _, ok := r.landDelays[id]; !ok {
			r.landDelays[id] = Delay{At: d.At, Wait: d.Wait}
		}
	}

	if r.batchDelay == (Delay{}) {
		r.batchDelay = Delay{At: m.Delay.At, Wait: m.Delay.Wait}
	}

	if len(r.landSplit) == 0 {
		r.landSplit = cloneGroups(m.Split)
	}

	r.landStored, r.landRestored = m, true
	r.toldMu.Unlock()

	r.restoreBatch(ctx, &m)
	r.Store(ctx)
}

// Store stores the land ticket, land path, solo marks, land batch, delays and split when they differ from the last
// stored; every caller holds mu, so no older snapshot overwrites a newer one.
func (r *Land) Store(ctx context.Context) {
	if err := r.StoreErr(ctx); err != nil {
		r.Errorf(ctx, "runner-land", err, "runner: %v", err)
	}
}

// StoreErr is Store returning the failed write.
func (r *Land) StoreErr(ctx context.Context) error {
	if !r.landRestored {
		return nil
	}

	r.toldMu.Lock()
	m := tracker.LandMarks{Ticket: r.landTicket, Path: slices.Sorted(maps.Keys(r.landPath)),
		Solo: slices.Sorted(maps.Keys(r.landSolo)), Batch: r.batchHeld.stored(), Size: r.batchSize,
		Delay: r.batchDelay.stored(), Split: cloneGroups(r.landSplit)}

	// A batch being picked dies with the process: its members queue again.
	if r.batchHeld != nil && r.batchHeld.picking {
		m.Ticket = 0
	}

	for id, d := range r.landDelays {
		if m.Delays == nil {
			m.Delays = map[int64]tracker.LandDelay{}
		}

		m.Delays[id] = d.stored()
	}

	r.toldMu.Unlock()

	if sameMarks(&m, &r.landStored) {
		return nil
	}

	sctx, cancel := r.Bounded(context.WithoutCancel(ctx))
	defer cancel()

	if err := r.t.SetLandMarks(sctx, &m); err != nil {
		return err
	}

	r.landStored = m

	return nil
}

// Seam is the land's state as the flow's tests read and set it, holding no lock.
type Seam struct {
	Ticket, Checks *int64
	Path, Solo     map[int64]bool
	Yield          map[int64]int64
	Delays         map[int64]Delay
	Held           **Batch
	BatchDelay     *Delay
	Split          *[][]int64
	Size           *int
	Restored       *bool
	Fault          *func(at string) error
}

// Seam hands the flow's tests the land's state.
func (r *Land) Seam() Seam {
	return Seam{Ticket: &r.landTicket, Checks: &r.landChecks, Path: r.landPath, Solo: r.landSolo, Yield: r.landYield,
		Delays: r.landDelays, Held: &r.batchHeld, BatchDelay: &r.batchDelay, Split: &r.landSplit, Size: &r.batchSize,
		Restored: &r.landRestored, Fault: &r.batchFault}
}

// SetClaimLocked gives holder the claim of files; due says its land waits for the ticket. Under toldMu.
func (r *Land) SetClaimLocked(holder int64, files []string, due bool) {
	r.claim = newClaim(holder)
	r.claim.files, r.claim.due = files, due
}

// ClaimLocked is the claim's holder, 0 for none, and whether its land waits for the ticket; under toldMu.
func (r *Land) ClaimLocked() (holder int64, due bool) { return r.claim.holder, r.claim.due }

// HoldBatchLocked hands b the ticket; forwarded says main already holds its tip. Under toldMu.
func (r *Land) HoldBatchLocked(b *Batch, forwarded bool) {
	r.batchHeld, r.landTicket, b.forwarded = b, b.First(), forwarded
}

// Rider says id is a member of the land batch other than the first, whose checks run stands for all.
func (r *Land) Rider(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.batchHeld != nil && r.batchHeld.has(id) && r.batchHeld.First() != id
}

// Room says the ticket is taken, and the next land batch's size.
func (r *Land) Room() (taken bool, size int) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.landTicket != 0 || r.batchHeld != nil, r.Size()
}

// Solo says the issue lands alone until it goes to code or closes.
func (r *Land) Solo(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.landSolo[id]
}

// Ticket is the issue holding the land ticket, 0 for none.
func (r *Land) Ticket() int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.landTicket
}

// BatchIDs are the members of the land batch, none without one.
func (r *Land) BatchIDs() []int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.batchHeld == nil {
		return nil
	}

	return r.batchHeld.IDs()
}

// Picking says the land batch is being picked outside the tick.
func (r *Land) Picking() bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.batchHeld != nil && r.batchHeld.picking
}

// TicketHolder names the land batch or the issue holding the land ticket.
func (r *Land) TicketHolder() string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.batchHeld != nil {
		return "the batch " + flow.IDList(r.batchHeld.IDs())
	}

	return flow.IDList([]int64{r.landTicket})
}

// ClaimWait is why the claim keeps id's land waiting.
func (r *Land) ClaimWait(id int64) string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	holder := flow.IDList([]int64{r.claim.holder})
	if r.claim.barred[id] {
		return "the land waits for the claim of " + holder + " over shared or build files"
	}

	return "the land waits for " + holder + ", which lands next by its claim"
}

// landClaim protects the land of an issue that conflicted with main again; holder 0 is no claim.
type landClaim struct {
	holder int64
	files  []string       // the files its worktree changes against its fork from main
	due    bool           // its land waits for the ticket, which no other issue takes first
	barred map[int64]bool // the issues it keeps from landing; true: over shared or build files, false: it lands next
	at     *claimKey      // the holder's lane state files were last read at; nil before the first read
}

// claimKey is what the holder's claim files were read at: its index, its HEAD and main, and its proposed local/ files.
// An edit of a tracked file outside the index or a new untracked file leaves it as it was, so RefreshClaim reads anew.
type claimKey struct{ index, heads, local string }

func newClaim(holder int64) landClaim { return landClaim{holder: holder, barred: map[int64]bool{}} }

// SetClaims sets each issue's first land-path conflict and, unless holder is 0, the claim of holder.
func (r *Land) SetClaims(yields map[int64]int64, holder int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	maps.Copy(r.landYield, yields)

	if holder != 0 {
		r.claim = newClaim(holder)
	}
}

// ClaimBars says another issue's claim keeps id, changing the files changed, from landing.
func (r *Land) ClaimBars(ctx context.Context, id int64, changed []string) bool {
	holder := r.ClaimHolder()
	if holder == 0 || holder == id {
		return false
	}

	r.ReadClaim(ctx, holder)

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.claim.holder != holder {
		return false
	}

	shared := slices.ContainsFunc(changed, func(p string) bool { return buildFile(p) || slices.Contains(r.claim.files, p) })
	if !shared && (!r.claim.due || r.ticketHeldBy(id)) {
		delete(r.claim.barred, id)

		return false
	}

	r.claim.barred[id] = shared

	return true
}

func (r *Land) ClaimHolder() int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.claim.holder
}

// ReadClaim adds the holder's changed files to its claim unless its lane is as it was at the last read; it never drops
// one, as a rebase's transient tree must not.
func (r *Land) ReadClaim(ctx context.Context, holder int64) {
	r.claimRead(ctx, holder, false)
}

// RefreshClaim is ReadClaim whatever the holder's lane key, for an edit the key does not see.
func (r *Land) RefreshClaim(ctx context.Context, holder int64) {
	r.claimRead(ctx, holder, true)
}

// DueClaim sets whether the claim holder's land waits for the ticket; another issue's call changes nothing.
func (r *Land) DueClaim(id int64, due bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.claim.holder == id {
		r.claim.due = due
	}
}

func (r *Land) ReleaseClaim(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.claim.holder == id {
		r.claim = landClaim{}
	}
}

// Hold gives the issue the land ticket: no other issue lands until it releases it.
func (r *Land) Hold(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.landTicket = id
}

func (r *Land) HoldsTicket(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.ticketHeldBy(id)
}

// HoldsLand says id holds the land ticket or the claim.
func (r *Land) HoldsLand(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.ticketHeldBy(id) || r.claim.holder == id
}

// Queued says another issue, or a land batch id is not in, holds the land ticket.
func (r *Land) Queued(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return (r.landTicket != 0 || r.batchHeld != nil) && !r.ticketHeldBy(id)
}

// Release frees the ticket id holds; a member's call drops a batch main has not moved to, which then lands nothing.
func (r *Land) Release(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if b := r.batchHeld; b != nil && b.has(id) {
		b.dropped = b.dropped || !b.forwarded

		return
	}

	if r.landTicket == id {
		r.landTicket = 0
	}
}

// Keep releases the ticket unless the move is checks, the land or a wait, and any conflict with main releases it.
// The claim of a repeat conflict stays through those moves, its conflict coder, review and design.
func (r *Land) Keep(in *flow.Input, d *flow.Decision) {
	id := in.Item.ID

	var code int64
	if c := flow.LastCode(in.Steps); c != nil {
		code = c.ID
	}

	if d.Kind != flow.Land && !d.Queued {
		r.DueClaim(id, false)
	}

	switch {
	case Conflict(in, d) && (r.OnPath(id) || r.keepsClaim(id, code)):
		r.Yield(id, code)
	case !landStays(d):
		r.endLand(id, code, d)
	}
}

// landStays says d, no conflict coder, leaves the ticket and the claim with an issue holding them.
func landStays(d *flow.Decision) bool {
	switch d.Kind {
	case flow.Land:
		return true
	case flow.Hold:
		return d.Reason != flow.ReasonMainRed
	case flow.Launch:
		return d.Step == tracker.StepChecks
	}

	return false
}

// Yield releases the ticket for the issue's conflict; a repeat one, after a newer code step, takes a free claim.
func (r *Land) Yield(id, code int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	first, yielded := r.landYield[id]

	switch {
	case !yielded || first == code:
		r.landYield[id] = code
	case r.claim.holder == 0:
		r.claim = newClaim(id)
	}

	if r.landTicket == id {
		r.landTicket = 0
	}
}

// Conflict says d launches the coder on a conflict with main.
func Conflict(in *flow.Input, d *flow.Decision) bool {
	return d.Kind == flow.Launch && d.Step == tracker.StepCode && len(in.Conflict) > 0
}

// ChecksFree says step is the land ticket holder's checks, free to run outside the shared slots, within checks.parallel.
func (r *Land) ChecksFree(id int64, step string) bool {
	if !r.ChecksOpen(step) {
		return false
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.landTicket == id
}

// ChecksOpen says step is checks that run outside the shared slots once their issue holds the land ticket.
func (r *Land) ChecksOpen(step string) bool {
	if step != tracker.StepChecks || r.Levels().StepLimit(queue.StepLand) == 0 {
		return false
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.landChecks == 0
}

// MarkChecks marks the checks run of id about to start as outside the shared slots, if it is free to be.
func (r *Land) MarkChecks(id int64) {
	if !r.ChecksFree(id, tracker.StepChecks) {
		return
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.landChecks = id
}

// DropChecks ends the mark of id's run outside the shared slots once its step, if checks, is over.
func (r *Land) DropChecks(id int64, step string) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if step == tracker.StepChecks && r.landChecks == id {
		r.landChecks = 0
	}
}

// KeepRead keeps the land ticket holder id a checks place until its moved lane is read.
func (r *Land) KeepRead(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.landRead = id
}

// RunsChecks says id's checks run outside the shared slots.
func (r *Land) RunsChecks(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.RunsChecksLocked(id)
}

// RunsChecksLocked is RunsChecks under toldMu.
func (r *Land) RunsChecksLocked(id int64) bool { return r.landChecks == id }

// MarkedLocked are the issues keeping a checks place outside the open steps: the one running its checks outside the
// shared slots and the ticket holder whose moved lane is read, dropped once pending says its read is over. Under toldMu.
func (r *Land) MarkedLocked(pending func(id int64) bool) []int64 {
	if !pending(r.landRead) {
		r.landRead = 0 // the read's move, its failure or a stale read is over: the holder must not wait on itself
	}

	return []int64{r.landChecks, r.landRead}
}

// MarkPath keeps an issue on the land path while moves, told whether it is on it, says d is a land-path move, or while
// d is a wait. A solo mark stays until the issue goes to code off that path or closes.
func (r *Land) MarkPath(id int64, d *flow.Decision, moves func(on bool) bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	switch {
	case moves(r.landPath[id]):
		r.landPath[id] = true
	case d.Kind == flow.Hold && d.Reason != flow.ReasonMainRed:
	default:
		delete(r.landPath, id)

		if d.Kind == flow.Launch && d.Step == tracker.StepCode {
			delete(r.landSolo, id)
		}
	}
}

func (r *Land) OnPath(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.landPath[id]
}

// OnPathLocked is OnPath under toldMu.
func (r *Land) OnPathLocked(id int64) bool { return r.landPath[id] }

func (r *Land) LeavePath(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.landPath, id)
}

// YieldedOnPath says the issue is on the land path after a conflict with main.
func (r *Land) YieldedOnPath(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	_, yielded := r.landYield[id]

	return yielded && r.landPath[id]
}

// PathBarred says the issue is on the land path with neither the land ticket nor a conflict with main.
func (r *Land) PathBarred(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	_, yielded := r.landYield[id]

	return r.landPath[id] && !r.ticketHeldBy(id) && !yielded
}

// PruneLocked drops the land paths, land ticket, claim, batch and split halves of issues out of work, and the land
// yields, solo marks and land delays of closed ones. Under toldMu.
func (r *Land) PruneLocked(working, closed func(id int64) bool) {
	maps.DeleteFunc(r.landPath, func(id int64, _ bool) bool { return !working(id) })

	// A batch main has not moved to lands nothing once a member is out of work; its own run frees the ticket.
	if b := r.batchHeld; b != nil && !b.forwarded && slices.ContainsFunc(b.IDs(), func(id int64) bool { return !working(id) }) {
		b.dropped = true
	}

	for k := range r.landSplit {
		r.landSplit[k] = slices.DeleteFunc(slices.Clone(r.landSplit[k]), func(id int64) bool { return !working(id) })
	}

	r.landSplit = slices.DeleteFunc(r.landSplit, func(g []int64) bool { return len(g) < MinBatch })

	maps.DeleteFunc(r.landYield, func(id, _ int64) bool { return closed(id) })
	maps.DeleteFunc(r.landSolo, func(id int64, _ bool) bool { return closed(id) })
	maps.DeleteFunc(r.landDelays, func(id int64, _ Delay) bool { return closed(id) })

	if r.landTicket != 0 && !working(r.landTicket) && r.batchHeld == nil {
		r.landTicket = 0
	}

	if r.claim.holder != 0 && !working(r.claim.holder) {
		r.claim = landClaim{}
	}
}

// forget also drops the issue's land delay, which the engine does not hold.
func (r *Land) forget(ctx context.Context, id int64) { r.Forget(ctx, id); r.ClearDelay(id) }

// ticketHeldBy says id holds the land ticket alone or as a member of the land batch; under toldMu.
func (r *Land) ticketHeldBy(id int64) bool {
	return r.landTicket == id || r.batchHeld != nil && r.batchHeld.has(id)
}

func (r *Land) claimRead(ctx context.Context, holder int64, always bool) {
	if r.ClaimHolder() != holder {
		return
	}

	key, keyed := r.claimKeyOf(ctx, holder)

	r.toldMu.Lock()
	same := !always && keyed && r.claim.holder == holder && r.claim.at != nil && *r.claim.at == key
	r.toldMu.Unlock()

	if same {
		return
	}

	files, err := r.host.ClaimFiles(ctx, holder)
	if err != nil {
		r.ErrorfFor(ctx, "runner-land", holder, "", err, "steward #%d: claim files: %v", holder, err)

		return
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.claim.holder == holder {
		files = append(files, r.claim.files...)
		slices.Sort(files)
		r.claim.files = slices.Compact(files)
		r.claim.at = nil

		if keyed {
			r.claim.at = &key
		}
	}
}

// claimKeyOf is the claim key of the issue's lane now, read from files alone; false when a part of it cannot be read.
func (r *Land) claimKeyOf(ctx context.Context, id int64) (claimKey, bool) {
	wt := r.host.Worktree(id)

	index, ok := proc.IndexStamp(wt)
	if !ok {
		return claimKey{}, false
	}

	heads, err := proc.RevParse(ctx, wt, "HEAD", mainBranch)
	if err != nil {
		return claimKey{}, false
	}

	local, err := r.host.LocalStamp(ctx, id)

	return claimKey{index: index, heads: heads, local: local}, err == nil
}

// endLand releases the ticket and, unless d is a verdict step of its holder, the claim.
func (r *Land) endLand(id, code int64, d *flow.Decision) {
	r.Release(id)

	verdict := d.Kind == flow.Launch && (d.Step == tracker.StepReview || d.Step == tracker.StepDesign)
	if !verdict || !r.keepsClaim(id, code) {
		r.ReleaseClaim(id)
	}
}

// keepsClaim says the issue holds the claim and first conflicted at a code step other than code.
func (r *Land) keepsClaim(id, code int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	first, yielded := r.landYield[id]

	return r.claim.holder == id && yielded && first != code
}
