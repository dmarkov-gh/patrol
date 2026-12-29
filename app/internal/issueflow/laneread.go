package issueflow

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// laneKey names what an issue lane's read was made at.
type laneKey struct {
	attempt             int
	step, ended         int64
	heads, index, local string
}

// laneRead is what readLane found at key; landFresh marks a read made for a land, which the next decide uses up.
type laneRead struct {
	key               laneKey
	conflict, changed []string
	stops, startsOn   []string
	patches           map[string]flow.FilePatch
	tree, base        string
	behind            bool
	resolved          *flow.Resolution
	same              int64
	landFresh         bool
	unchanged         map[string]bool // unchangedSince's patch comparisons by patchKey
}

// laneReading is one running read of an issue lane; done closes once it reads no more, its result stored when its gen
// is still the issue's.
type laneReading struct {
	done chan struct{}
	gen  uint64
	free bool // the move after it may start a step
	land bool // a land reread, which reserves no slot
	away bool // started by readAway
	open bool // its input had an open step
}

// waitRead is advance's kind for an issue whose lane is read outside the tick.
const waitRead = "read"

// errReadPending stops treeFrom at a lane read the tick left to a flight.
var errReadPending = errors.New("the lane is read outside the tick")

// tickInput is Input with the lane read outside the tick on a snapshot miss; pending says that read runs. Free says
// the move after the read may start a step, as advance's.
func (r *Runner) tickInput(ctx context.Context, i *tracker.Item, free bool) (*flow.Input, bool, error) {
	in, err := r.inputWith(ctx, i, func(ctx context.Context, in *flow.Input) error {
		return r.treeFrom(ctx, in, func(ctx context.Context, in *flow.Input) error {
			pending, terr := r.tickSnapshot(ctx, in, free)
			if pending {
				return errReadPending
			}

			return terr
		})
	})
	if errors.Is(err, errReadPending) {
		return in, true, nil
	}

	return in, false, err
}

// tickSnapshot fills in from the issue lane's snapshot, or starts its read outside the tick and says it is pending.
func (r *Runner) tickSnapshot(ctx context.Context, in *flow.Input, free bool) (pending bool, err error) {
	key, keyed := r.laneKeyOf(ctx, in)
	if !keyed {
		return false, r.keptLane(ctx, in)
	}

	id := in.Item.ID

	r.toldMu.Lock()
	running := r.readPendingLocked(id)
	seen, ok := r.lanes[id]
	r.toldMu.Unlock()

	switch {
	case running:
		return true, nil
	case ok && seen.key == key:
		seen.fill(in)

		return false, nil
	}

	r.readAway(ctx, in, key, true, readFor{free: free})

	return true, nil
}

// readFor is what a read outside the tick is for: a land, and whether the move after it may start a step.
type readFor struct{ land, free bool }

// readAway reads the issue lane outside the tick and stores the snapshot at key; a land read stores it whatever the
// key. Once done it moves the issue as the tick would, a failure reported as advanceOne does.
func (r *Runner) readAway(ctx context.Context, in *flow.Input, key laneKey, keyed bool, to readFor) {
	id := in.Item.ID
	rd := &laneReading{done: make(chan struct{}), free: to.free, land: to.land, away: true,
		open: slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.Ended == 0 })}

	r.toldMu.Lock()
	if r.readPendingLocked(id) {
		r.toldMu.Unlock()

		return
	}

	rd.gen = r.laneGen[id]
	r.reads[id] = rd
	r.toldMu.Unlock()

	snap := *in
	snap.Stops, snap.StartsOn, snap.Patches = nil, nil, nil
	snap.Conflict, snap.Changed, snap.Tree, snap.Base, snap.Behind, snap.Resolved, snap.SameReview = nil, nil, "", "", false, nil, 0
	bg := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("read #%d", id), supervise.Drain, func() {
		rctx, cancel := r.bounded(bg)

		// The claim key misses an edit made while the holder's step runs; the land after this read must not.
		if holder := r.land.ClaimHolder(); to.land && holder != 0 && holder != id {
			r.land.RefreshClaim(rctx, holder)
		}

		err := r.readStore(rctx, &snap, key, keyed, rd, to.land)

		cancel()

		r.toldMu.Lock()
		delete(r.reads, id)
		r.readEnds[id] = rd
		r.toldMu.Unlock()
		close(rd.done)

		r.mu.Lock()
		again := r.readSettled(bg, id, rd, err)
		r.mu.Unlock()

		if again {
			r.wake()
		}
	})
}

// readSettled moves the issue after its read rd, or reports its failure; true when the tick should run again.
func (r *Runner) readSettled(ctx context.Context, id int64, rd *laneReading, err error) bool {
	r.toldMu.Lock()
	// The last tick published these maps as NextStep and FrozenStep, which the page clones under toldMu alone.
	r.Waiting, r.FrozenNow = maps.Clone(r.Waiting), maps.Clone(r.FrozenNow)
	mine := r.readEnds[id] == rd

	if mine {
		delete(r.readEnds, id)
	}

	current := mine && r.laneGen[id] == rd.gen
	own := slices.Contains(r.Holders, id)

	if current && err != nil {
		r.readErrs[id] = true
	}

	r.toldMu.Unlock()

	if !current {
		return mine
	}

	i, gerr := r.t.Get(ctx, id)
	if gerr != nil || !r.advances(&i, nil) || r.inflight[id] {
		return false
	}

	if err != nil {
		r.advanceFailed(ctx, &i, err)

		return false
	}

	free := rd.free

	var ahead []int64

	if !own {
		kept, full, waiters := r.slotsAhead(id)
		if kept > 0 && full {
			return true
		}

		if !full {
			ahead = waiters
		}

		free = free && !full && len(ahead) == 0
	}

	delete(r.Waiting, id)
	delete(r.LimitWait, id)
	delete(r.MacWait, id)

	r.readKept = ahead
	kind := r.advanceOne(ctx, &i, free)
	r.readKept = nil

	if kind == flow.Launch && !own && !r.Slotless[id] {
		r.seatLaunched(id)
	}

	r.publishWaits(id)
	r.land.Store(ctx)

	return true
}

// slotsAhead is, for an issue holding no slot: the free slots kept by pending reads ahead of it in r.order, whether
// those and the busy ones take the limit, and the issues ahead that wait for a slot, not for the checks limit alone.
func (r *Runner) slotsAhead(id int64) (kept int, full bool, ahead []int64) {
	own := r.placeOf(id)

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	for _, n := range r.order[:own] {
		if r.reservesSlotLocked(n) && !slices.Contains(r.Holders, n) {
			kept++
		}
	}

	checksOnly := func(n int64) bool {
		_, mac := r.MacWaits[n]

		return slices.Contains(r.limitWaits, n) && r.NextStep[n] == tracker.StepChecks && !mac
	}

	full = r.Busy[tracker.KindIssue]+kept >= r.limit(tracker.KindIssue)
	for _, n := range r.SlotWait[tracker.KindIssue] {
		if r.placeOf(n) < own && !checksOnly(n) {
			ahead = append(ahead, n)
		}
	}

	return kept, full, ahead
}

// placeOf is the issue's index in r.order, its length for one missing from it; under mu.
func (r *Runner) placeOf(id int64) int {
	if k := slices.Index(r.order, id); k >= 0 {
		return k
	}

	return len(r.order)
}

// ticketAhead says an issue ahead of id in r.order may still take the land ticket first: its read outside the tick,
// started with no step open, has not moved it, or it waits in leadWaits; under mu.
func (r *Runner) ticketAhead(id int64) bool {
	own := r.placeOf(id)

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	waits := func(rd *laneReading) bool { return rd != nil && rd.away && !rd.open }

	return slices.ContainsFunc(r.order[:own], func(n int64) bool {
		return r.leadWaits[n] || !r.readErrs[n] && (waits(r.reads[n]) || waits(r.readEnds[n]))
	})
}

// ticketBarred says id does not hold the land ticket and an issue ahead of it may take it first; under mu.
func (r *Runner) ticketBarred(id int64) bool { return !r.land.HoldsTicket(id) && r.ticketAhead(id) }

// reservesSlot says a pending read of the issue keeps a free slot; a land reread and a failing read keep none.
func (r *Runner) reservesSlot(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.reservesSlotLocked(id)
}

func (r *Runner) reservesSlotLocked(id int64) bool {
	keeps := func(rd *laneReading) bool { return rd != nil && rd.free && !rd.land }

	return !r.readErrs[id] && (keeps(r.reads[id]) || keeps(r.readEnds[id]))
}

// seatLaunched books on the last tick's issue slots a step a read flight launched in a free one.
func (r *Runner) seatLaunched(id int64) {
	r.toldMu.Lock()
	r.Busy[tracker.KindIssue]++
	r.Holders = append(r.Holders, id)
	r.toldMu.Unlock()

	r.seated(id)
}

// publishWaits sets the issue's waits a read flight's move left in the last tick's view, as the tick's end would.
func (r *Runner) publishWaits(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	_, waits := r.Waiting[id]
	r.NextStep, r.FrozenStep = r.Waiting, r.FrozenNow

	r.SlotWait[tracker.KindIssue] = slices.DeleteFunc(slices.Clone(r.SlotWait[tracker.KindIssue]), func(n int64) bool { return n == id })
	if waits {
		r.SlotWait[tracker.KindIssue] = append(r.SlotWait[tracker.KindIssue], id)
	}

	r.limitWaits = slices.DeleteFunc(slices.Clone(r.limitWaits), func(n int64) bool { return n == id })
	if r.LimitWait[id] {
		r.limitWaits = append(r.limitWaits, id)
		slices.Sort(r.limitWaits)
	}

	delete(r.MacWaits, id)

	if check, ok := r.MacWait[id]; ok {
		if r.MacWaits == nil {
			r.MacWaits = map[int64]string{}
		}

		r.MacWaits[id] = check
	}
}

// readStore reads the lane through laneReader and stores what it found at key while rd's gen is the issue's.
func (r *Runner) readStore(ctx context.Context, in *flow.Input, key laneKey, keyed bool, rd *laneReading, land bool) error {
	if err := r.laneReader(ctx, in); err != nil {
		return err
	}

	id := in.Item.ID

	r.toldMu.Lock()
	delete(r.readErrs, id)
	r.toldMu.Unlock()

	// The read's `add -A` rewrites the index; a head it moved keeps the old key, so the next lookup reads again.
	if keyed {
		key.index, keyed = proc.IndexStamp(r.Worktree(id))
	}

	if !keyed && !land {
		return nil
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.laneGen[id] == rd.gen {
		r.lanes[id] = laneRead{
			key: key, conflict: slices.Clone(in.Conflict), changed: slices.Clone(in.Changed), tree: in.Tree, base: in.Base,
			stops: slices.Clone(in.Stops), startsOn: slices.Clone(in.StartsOn), patches: maps.Clone(in.Patches),
			behind: in.Behind, resolved: cloneResolution(in.Resolved), same: in.SameReview, landFresh: land,
		}
	}

	return nil
}

// fill copies the snapshot into in.
func (seen *laneRead) fill(in *flow.Input) {
	in.Conflict, in.Changed, in.Patches = slices.Clone(seen.conflict), slices.Clone(seen.changed), maps.Clone(seen.patches)
	in.Tree, in.Base, in.Behind, in.SameReview = seen.tree, seen.base, seen.behind, seen.same
	in.Resolved, in.Stops, in.StartsOn = cloneResolution(seen.resolved), slices.Clone(seen.stops), slices.Clone(seen.startsOn)
}

// needsJSON holds each built-in feature's needs, class and former names, generated from the Go rows.
const needsJSON = "ui/src/api/needs.json"

// startingOn are the new features that start on, of the staged needs.json against base's; a file that cannot be read or
// parsed is one item saying so.
func startingOn(ctx context.Context, wt, base string, changed []string) ([]string, error) {
	if !slices.Contains(changed, needsJSON) {
		return nil, nil
	}

	was, err := proc.GitRaw(ctx, wt, "show", base+":"+needsJSON)

	var now string
	if err == nil {
		now, err = proc.GitRaw(ctx, wt, "show", ":"+needsJSON)
	}

	var names []string
	if err == nil {
		names, err = features.NewStartingOn([]byte(was), []byte(now))
	}

	if ctx.Err() != nil {
		return nil, fmt.Errorf("read %s: %w", needsJSON, ctx.Err())
	}

	if err != nil {
		return []string{fmt.Sprintf("%s: %v", needsJSON, err)}, nil
	}

	return names, nil
}

// keptLane is readLane, answered from the issue's last read while the key stays; it waits for a running read first.
func (r *Runner) keptLane(ctx context.Context, in *flow.Input) error {
	id := in.Item.ID
	rd := &laneReading{done: make(chan struct{})}

	for {
		key, keyed := r.laneKeyOf(ctx, in)

		r.toldMu.Lock()

		if running := r.reads[id]; running != nil {
			r.toldMu.Unlock()
			<-running.done

			continue
		}

		if seen, ok := r.lanes[id]; keyed && ok && seen.key == key {
			r.toldMu.Unlock()
			seen.fill(in)

			return nil
		}

		rd.gen = r.laneGen[id]
		r.reads[id] = rd
		r.toldMu.Unlock()

		err := r.readStore(ctx, in, key, keyed, rd, false)

		r.toldMu.Lock()
		delete(r.reads, id)
		r.toldMu.Unlock()
		close(rd.done)

		return err
	}
}

// holdLane keeps reads and the actions that end them off the issue's lane until free, once a running read ends. Called
// without mu; nothing takes mu before free, as endRead waits for it under mu.
func (r *Runner) holdLane(id int64) (free func()) {
	held := &laneReading{done: make(chan struct{})}

	for {
		r.mu.Lock()
		r.toldMu.Lock()

		running := r.reads[id]
		if running == nil {
			held.gen = r.laneGen[id]
			r.reads[id] = held
		}

		r.toldMu.Unlock()
		r.mu.Unlock()

		if running == nil {
			break
		}

		<-running.done
	}

	return func() {
		r.toldMu.Lock()
		delete(r.reads, id)
		r.toldMu.Unlock()
		close(held.done)
	}
}

// readPending says the issue's lane or its step's end is read outside the tick, or that read waits to move it.
func (r *Runner) readPending(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.readPendingLocked(id)
}

func (r *Runner) readPendingLocked(id int64) bool {
	return r.reads[id] != nil || r.readEnds[id] != nil || r.EndPendingLocked(id)
}

// logIdleBesideReads is logIdle on the open items leaving out the issues a lane read outside the tick has not moved yet, their last
// idle line kept so the next tick does not repeat it.
func (r *Runner) logIdleBesideReads(ctx context.Context) {
	all, err := r.t.List(ctx, openItems())
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	kept := map[int64]string{}
	all = slices.DeleteFunc(all, func(i tracker.Item) bool {
		if !r.readPending(i.ID) {
			return false
		}

		if mark, ok := r.idleSaid[i.ID]; ok {
			kept[i.ID] = mark
		}

		return true
	})

	r.logIdle(ctx, all)
	maps.Copy(r.idleSaid, kept)
}

// readFailed says the issue's last lane read outside the tick failed: no land batch waits for its next one.
func (r *Runner) readFailed(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.readErrs[id]
}

// takeLandFresh says the issue's snapshot was read for a land, and uses that mark up.
func (r *Runner) takeLandFresh(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	seen, ok := r.lanes[id]
	if !ok || !seen.landFresh {
		return false
	}

	seen.landFresh = false
	r.lanes[id] = seen

	return true
}

// endRead waits for the item's step end flight, then drops the result of the issue's running read and waits for its git
// to end; it is never cancelled, as a killed `git add -A` leaves index.lock behind.
func (r *Runner) endRead(id int64) {
	r.waitEnd(id)

	r.toldMu.Lock()
	r.laneGen[id]++
	running := r.reads[id]
	r.toldMu.Unlock()

	if running != nil {
		<-running.done
	}

	r.toldMu.Lock()
	delete(r.readEnds, id)
	r.toldMu.Unlock()
}

// dropLane forgets the issue's snapshot and the result of a read running now.
func (r *Runner) dropLane(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.lanes, id)
	r.laneGen[id]++
}

// laneKeyOf is the issue lane's key now; false when a part of it cannot be read.
func (r *Runner) laneKeyOf(ctx context.Context, in *flow.Input) (laneKey, bool) {
	wt := r.Worktree(in.Item.ID)
	key := laneKey{attempt: in.Item.Attempt}

	if n := len(in.Steps); n > 0 {
		key.step, key.ended = in.Steps[n-1].ID, in.Steps[n-1].Ended
	}

	index, ok := proc.IndexStamp(wt)
	if !ok {
		return key, false
	}

	heads, err := proc.RevParse(ctx, wt, "HEAD", mainBranch)
	if err != nil {
		return key, false
	}

	local, err := r.localStamp(ctx, in.Item.ID)
	key.index, key.heads, key.local = index, heads, local

	return key, err == nil
}

// localStamp names what localEdits reads, the proposed files and the live local HEAD; "" with nothing proposed.
func (r *Runner) localStamp(ctx context.Context, id int64) (string, error) {
	rels, err := r.proposedLocal(id)
	if err != nil || len(rels) == 0 {
		return "", err
	}

	sum := sha256.New()

	for _, rel := range rels {
		src := filepath.Join(r.proposedLocalDir(id), filepath.FromSlash(rel))

		data, rerr := os.ReadFile(src)
		if rerr != nil {
			return "", fmt.Errorf("read proposed %s: %w", localPrefix+rel, rerr)
		}

		fi, serr := os.Stat(src)
		if serr != nil {
			return "", fmt.Errorf("stat proposed %s: %w", localPrefix+rel, serr)
		}

		_, _ = fmt.Fprintf(sum, "%q %t %x\n", rel, fi.Mode()&execBits != 0, sha256.Sum256(data))
	}

	var head string

	if r.hasLocalRepo() {
		if head, err = proc.RevParse(ctx, r.localDir(), "HEAD"); err != nil {
			return "", err
		}
	}

	return fmt.Sprintf("%x %s", sum.Sum(nil), head), nil
}

func cloneResolution(res *flow.Resolution) *flow.Resolution {
	if res == nil {
		return nil
	}

	out := *res
	out.Files = slices.Clone(res.Files)

	return &out
}
