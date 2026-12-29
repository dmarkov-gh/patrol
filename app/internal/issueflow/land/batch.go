package land

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

// MinBatch is the smallest land batch, which a failed one halves the next size down to.
const MinBatch = 2

// halvesOf is how many parts a failed batch is split into.
const halvesOf = 2

// ErrBatchRefused is a picked or passed land batch that lands nothing: a member changed or left, main moved or a names
// check refused.
var ErrBatchRefused = errors.New("the land batch did not land")

// Batch is the batch of ready issues one checks run on its tip lands together, apart from the triage batches.
type Batch struct {
	members       []Member
	tip, base, wt string
	picking       bool         // its members are the candidates of a pick that runs, and it has no tip; never stored
	changed       []string     // the union of the members' changed files
	forwarded     bool         // main was moved to the tip; under toldMu
	dropped       bool         // a member left it, so it lands nothing; under toldMu
	unrecorded    bool         // forwarded, and the members' land records are not all written; under toldMu
	retry         Delay        // when failed records are tried again; under toldMu
	end           *tracker.End // the checks run's end, for the Go-proven mark of a retried record
}

// lostMember is a batch member whose commit main holds and which cannot be recorded as landed.
type lostMember struct {
	id       int64
	sha, why string
	gone     bool // its row is deleted
}

// Member is one issue of a land batch: its decision, its commit on the tip, its lane's tree and fork at the pick.
type Member struct {
	in                        *flow.Input
	d                         flow.Decision
	pick, tree, fork, subject string
	step                      int64 // its checks step
	kept                      bool  // a stop keeps that step open
	outside                   bool  // landedOutside ran for it in this process
	unread                    bool  // restored from the store: its input is read before its record
}

// NewMember is a batch candidate: the issue's input and its queued checks decision.
func NewMember(in *flow.Input, d *flow.Decision) Member { return Member{in: in, d: *d} }

// ID is the member's issue.
func (m *Member) ID() int64 { return m.in.Item.ID }

// Tree is the hash of the member's change at its pick.
func (m *Member) Tree() string { return m.tree }

// Members are the batch's members in pick order.
func (b *Batch) Members() []Member { return slices.Clone(b.members) }

// IDs are the members' issues in pick order.
func (b *Batch) IDs() []int64 {
	out := make([]int64, len(b.members))
	for k := range b.members {
		out[k] = b.members[k].in.Item.ID
	}

	return out
}

// First is the member whose checks run stands for the batch.
func (b *Batch) First() int64 { return b.members[0].in.Item.ID }

// Tip is the commit the batch's checks run on.
func (b *Batch) Tip() string { return b.tip }

// Retry is when the batch's failed records are tried again; under toldMu.
func (b *Batch) Retry() *Delay { return &b.retry }

// Picks are the members' commits on the tip, in pick order.
func (b *Batch) Picks() []string {
	out := make([]string, len(b.members))
	for k := range b.members {
		out[k] = b.members[k].pick
	}

	return out
}

func (b *Batch) has(id int64) bool {
	return slices.ContainsFunc(b.members, func(m Member) bool { return m.in.Item.ID == id })
}

// stored is the batch as the land marks keep it, nil for none or one being picked.
func (b *Batch) stored() *tracker.LandBatch {
	if b == nil || b.picking {
		return nil
	}

	s := &tracker.LandBatch{Tip: b.tip, Base: b.base, Forwarded: b.forwarded}
	for k := range b.members {
		m := &b.members[k]
		s.Members = append(s.Members, tracker.BatchMember{Item: m.in.Item.ID, Pick: m.pick, Tree: m.tree, Fork: m.fork})
	}

	return s
}

func sameMarks(a, b *tracker.LandMarks) bool {
	return a.Ticket == b.Ticket && slices.Equal(a.Path, b.Path) && slices.Equal(a.Solo, b.Solo) && a.Size == b.Size &&
		sameBatch(a.Batch, b.Batch) && sameDelay(a.Delay, b.Delay) &&
		maps.EqualFunc(a.Delays, b.Delays, sameDelay) && slices.EqualFunc(a.Split, b.Split, slices.Equal)
}

func sameDelay(a, b tracker.LandDelay) bool {
	return a.At.Equal(b.At) && a.Wait == b.Wait
}

func cloneGroups(g [][]int64) [][]int64 {
	if len(g) == 0 {
		return nil
	}

	out := make([][]int64, len(g))
	for k := range g {
		out[k] = slices.Clone(g[k])
	}

	return out
}

func sameBatch(a, b *tracker.LandBatch) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Tip == b.Tip && a.Base == b.Base && a.Forwarded == b.Forwarded && slices.Equal(a.Members, b.Members)
}

// HoldPick gives the ticket to the batch being picked from cands and holds every candidate until StartBatch or
// DropPick. Under mu.
func (r *Land) HoldPick(cands []Member) *Batch {
	p := &Batch{picking: true, members: slices.Clone(cands)}

	r.toldMu.Lock()
	r.batchHeld, r.landTicket = p, p.First()
	r.toldMu.Unlock()

	for _, id := range p.IDs() {
		r.inflight[id] = true
	}

	r.MarkChecks(p.First())

	return p
}

// DropPick removes the worktree of the pick p that started no batch, b being what it picked, then ends its hold. Every
// err but an update's hold delays the next batch. Called without mu.
func (r *Land) DropPick(ctx context.Context, p, b *Batch, err error) {
	switch {
	case err == nil:
	case errors.Is(err, ErrBatchRefused), errors.Is(err, engine.ErrHeld):
		if rerr := r.RemoveBatch(ctx); rerr != nil {
			r.Errorf(ctx, "runner-land", rerr, "steward: land batch: %v", rerr)
		}

		if errors.Is(err, engine.ErrHeld) {
			break
		}

		ids := p.IDs()
		if b != nil {
			ids = b.IDs()
		}

		r.Sayf("steward: land batch %s: %v", flow.IDList(ids), err)
		r.DelayBatch()
	default:
		r.BatchFailed(ctx, err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.endPick(p)
	r.Store(ctx)
}

// endPick frees the ticket, the checks place and the candidates the pick p holds. Under mu.
func (r *Land) endPick(p *Batch) {
	r.toldMu.Lock()

	if r.batchHeld == p {
		r.batchHeld = nil

		if r.landTicket == p.First() {
			r.landTicket = 0
		}
	}

	if r.landChecks == p.First() {
		r.landChecks = 0
	}
	r.toldMu.Unlock()

	for _, id := range p.IDs() {
		delete(r.inflight, id)
	}
}

// squashMember is SquashCommit of the member under its lane's hold, ErrBatchRefused once it left.
func (r *Land) squashMember(ctx context.Context, id int64, subject string) (sha, fork string, err error) {
	defer r.host.HoldLane(id)()

	if _, err = r.MemberItem(ctx, id); err != nil {
		return "", "", err
	}

	return r.SquashCommit(ctx, id, subject)
}

// Pick cuts the batch worktree from main and picks the candidates' squashed lanes onto it in order, up to size; a
// conflicting pick stays out to land alone. Fewer than two picked is no batch. Called without mu.
func (r *Land) Pick(ctx context.Context, cands []Member, size int) (*Batch, error) {
	wt, base, err := r.cutBatch(ctx)
	if err != nil {
		return nil, err
	}

	b := &Batch{base: base, wt: wt}

	for k := range cands {
		if len(b.members) == size {
			break
		}

		c := cands[k]
		id := c.in.Item.ID
		c.subject, _ = Subject(c.in, r.cleanText(ctx))

		sha, fork, serr := r.squashMember(ctx, id, c.subject)
		_, unproposed := errors.AsType[*UnproposedError](serr)

		if _, changed := errors.AsType[*PullChangedError](serr); unproposed || changed {
			r.MarkSolo(id)
			r.Sayf("steward: #%d lands alone: %v", id, serr)

			continue
		}

		if serr != nil {
			return nil, serr
		}

		picked, perr := pickInto(ctx, wt, sha)
		if perr != nil {
			return nil, perr
		}

		if !picked {
			r.MarkSolo(id)
			r.Sayf("steward: #%d conflicts with the land batch; it lands alone", id)

			continue
		}

		if c.pick, err = proc.Git(ctx, wt, "rev-parse", "HEAD"); err != nil {
			return nil, err
		}

		c.tree, c.fork = c.in.Tree, fork
		b.members = append(b.members, c)
		b.changed = append(b.changed, c.in.Changed...)
	}

	if ferr := r.fault("picked"); ferr != nil {
		return nil, ferr
	}

	if len(b.members) < MinBatch {
		return nil, r.RemoveBatch(ctx)
	}

	b.tip = b.members[len(b.members)-1].pick
	slices.Sort(b.changed)
	b.changed = slices.Compact(b.changed)

	return b, nil
}

// StartBatch opens each member's checks step, gives the batch the ticket of its pick and runs its checks outside the
// tick; an error leaves the pick held. Under mu.
func (r *Land) StartBatch(ctx context.Context, b *Batch) error {
	if r.FlightsHeld() {
		return engine.ErrHeld
	}

	run := &tracker.BatchRun{Members: b.IDs(), Tip: b.tip, Base: b.base}

	for k := range b.members {
		st, err := r.t.StartStep(ctx, b.members[k].in.Item.ID, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
		if err != nil {
			for j := range k {
				lost := tracker.End{Result: tracker.ResLost, Output: tracker.Output{Report: "the land batch did not start", Batch: run}}
				_, _ = r.t.EndStep(ctx, b.members[j].step, &lost)
			}

			return err
		}

		b.members[k].step = st.ID
	}

	r.toldMu.Lock()
	p := r.batchHeld
	picked := p != nil && p.picking
	r.toldMu.Unlock()

	if picked {
		r.endPick(p)
	}

	r.toldMu.Lock()
	r.batchHeld, r.landTicket = b, b.First()
	r.toldMu.Unlock()

	for _, id := range b.IDs() {
		r.inflight[id] = true
	}

	r.MarkChecks(b.First())
	r.Store(ctx)
	r.Sayf("steward: land batch %s on main %s: checks run on its tip %s", flow.IDList(b.IDs()), textcut.Cut(b.base, shortSHA),
		textcut.Cut(b.tip, shortSHA))

	free := context.WithoutCancel(ctx)

	r.flights.Go("land batch "+strings.ReplaceAll(flow.IDList(b.IDs()), " ", ""), supervise.Drain, func() { r.runBatch(free, b) })

	return nil
}

const shortSHA = 10

// runBatch runs the batch's checks, ends each member's step, lands the batch on a pass and frees the ticket.
func (r *Land) runBatch(ctx context.Context, b *Batch) {
	defer r.Keeper.Hold()()
	defer r.Keeper.Linger()

	timeout := r.host.OwnTimeout()
	wctx, cut := engine.WithCut(ctx)
	i := b.members[0].in.Item

	end, broken := r.checks.Batch(wctx, &i, b.wt, b.changed, timeout)
	result := r.endBatchSteps(ctx, b, cut, &end, r.batchBlame(ctx, b, &end, broken))

	if result == tracker.ResPassed {
		lctx, cancel := r.Bounded(ctx)

		err := r.pullsHeld(lctx, b)
		if err == nil {
			err = r.LandBatch(lctx, b, &end)
		}

		cancel()

		switch {
		case errors.Is(err, ErrBatchRefused):
			r.Sayf("steward: land batch %s: %v", flow.IDList(b.IDs()), err)
			r.DelayBatch()
		case err != nil && r.forwardedBatch(b):
			// The delay is set before a tick can see the batch unrecorded.
			r.recordsFailed(ctx, b, err)

			r.toldMu.Lock()
			b.unrecorded, b.end = true, &end
			r.toldMu.Unlock()
		case err != nil:
			r.BatchFailed(ctx, err)
		default:
			r.toldMu.Lock()
			r.batchDelay = Delay{}
			r.toldMu.Unlock()
		}
	}

	r.splitAfter(result, b)

	r.Resize(result)
	r.endBatch(ctx, b)
	r.Wake()
}

// splitAfter has a failed batch checked again as halves, a half of one issue alone, and a blocked one's members take
// their own runs; a passed batch, or one blamed on members, leaves its set off the list.
func (r *Land) splitAfter(result string, b *Batch) {
	ids := b.IDs()

	switch result {
	case tracker.ResFailed:
		mid := len(ids) / halvesOf

		r.toldMu.Lock()
		r.landSplit = slices.DeleteFunc(r.landSplit, func(g []int64) bool { return slices.Equal(g, ids) })
		r.toldMu.Unlock()

		var halves [][]int64

		for _, half := range [][]int64{ids[:mid], ids[mid:]} {
			if len(half) < MinBatch {
				for _, id := range half {
					r.MarkSolo(id)
				}

				continue
			}

			halves = append(halves, slices.Clone(half))
		}

		r.toldMu.Lock()
		r.landSplit = append(halves, r.landSplit...)
		r.toldMu.Unlock()
	case tracker.ResBlocked:
		for _, id := range ids {
			r.MarkSolo(id)
		}

		r.toldMu.Lock()
		r.landSplit = nil
		r.toldMu.Unlock()
	case tracker.ResPassed, resBlamed:
		r.toldMu.Lock()
		r.landSplit = slices.DeleteFunc(r.landSplit, func(g []int64) bool { return slices.Equal(g, ids) })
		r.toldMu.Unlock()
	}
}

// SplitGroup is the next half of a failed batch to check as a batch, nil for none.
func (r *Land) SplitGroup() []int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if len(r.landSplit) == 0 {
		return nil
	}

	return slices.Clone(r.landSplit[0])
}

// DropSplit forgets the half at the head, which cannot form a batch now.
func (r *Land) DropSplit() {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if len(r.landSplit) > 0 {
		r.landSplit = r.landSplit[1:]
	}
}

// resBlamed is the result of a failed batch whose tests are blamed on members: the others queue again as they were.
const resBlamed = "blamed"

// batchBlame gives the members of a failed batch the tests of broken blamed on them; none for any other end.
func (r *Land) batchBlame(ctx context.Context, b *Batch, end *tracker.End, broken []Broken) map[int64][]Broken {
	if end.Result != tracker.ResFailed || end.Output.MainRed != "" || len(broken) == 0 {
		return nil
	}

	list, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	if err != nil {
		r.Errorf(ctx, "runner-land", err, "steward: land batch %s: %v", flow.IDList(b.IDs()), err)

		return nil
	}

	flaky := map[string][]int64{}

	for k := range list {
		if !list[k].Open() {
			continue
		}

		for _, n := range list[k].Flaky {
			flaky[n] = append(flaky[n], list[k].ID)
		}
	}

	return r.culprits(broken, b.members, flaky)
}

// culprits gives each member the tests blamed on it, by the test file, else the failure text, naming files only it
// changed; a test an open issue other than the member lists as flaky is blamed on nobody.
func (r *Land) culprits(tests []Broken, members []Member, flaky map[string][]int64) map[int64][]Broken {
	owners := ownedFiles(members)
	out := map[int64][]Broken{}

	for _, t := range tests {
		id := owners[t.File]
		if id == 0 {
			id = r.soleNamed(t.Text, owners)
		}

		if id == 0 || slices.ContainsFunc(flaky[t.Name], func(o int64) bool { return o != id }) {
			continue
		}

		out[id] = append(out[id], t)
	}

	return out
}

// ownedFiles maps each file that exactly one member changed to that member.
func ownedFiles(members []Member) map[string]int64 {
	owners := map[string]int64{}
	shared := map[string]bool{}

	for k := range members {
		id := members[k].in.Item.ID

		for _, f := range members[k].in.Changed {
			if o, ok := owners[f]; ok && o != id {
				shared[f] = true
			}

			owners[f] = id
		}
	}

	maps.DeleteFunc(owners, func(f string, _ int64) bool { return shared[f] })

	return owners
}

// soleNamed is the member whose files alone text names, 0 for none or several members.
func (r *Land) soleNamed(text string, owners map[string]int64) int64 {
	var sole int64

	for f, id := range owners {
		if id == sole || !r.namesFile(text, f) {
			continue
		}

		if sole != 0 {
			return 0
		}

		sole = id
	}

	return sole
}

// namesFile says text holds the path file, whole or without app/, while a `/` stays in it; never a bare file name.
func (r *Land) namesFile(text, file string) bool {
	if !strings.Contains(file, "/") {
		return false
	}

	if r.checks.HoldsToken(text, file) {
		return true
	}

	rel, ok := strings.CutPrefix(file, "app/")

	// A `/` before the short form makes it the end of another path.
	return ok && strings.Contains(rel, "/") && r.checks.HoldsToken(strings.ReplaceAll(text, "/"+rel, "/"), rel)
}

// blamedEnd turns e into m's end of a failed batch run: a blamed member's own failed checks, any other's lost run.
func (r *Land) blamedEnd(e *tracker.End, m *Member, run *tracker.BatchRun, blamed map[int64][]Broken) {
	own := blamed[m.in.Item.ID]
	if len(own) == 0 {
		var names []string

		for _, id := range slices.Sorted(maps.Keys(blamed)) {
			for _, t := range blamed[id] {
				names = append(names, fmt.Sprintf("%s on #%d", t.Name, id))
			}
		}

		e.Result, e.Output.Batch = tracker.ResLost, run
		e.Output.Report = fmt.Sprintf("the land batch %s failed on tests blamed on other issues: %s; the checks queue again",
			flow.IDList(run.Members), strings.Join(names, ", "))

		return
	}

	var section strings.Builder

	names := make([]string, len(own))
	for k, t := range own {
		names[k] = t.Name
	}

	fmt.Fprintf(&section, "the land batch %s on its tip %s failed on tests that name files only this issue changed: %s",
		flow.IDList(run.Members), textcut.Cut(run.Tip, shortSHA), strings.Join(names, ", "))
	section.WriteString(r.checks.Excerpts(own))

	e.Output.Report += "\n" + section.String()
	e.Output.Log += "\n" + section.String() + "\n"
}

// endBatchSteps ends each member's checks step with the batch's end on its own tree and the batch base, as blamedEnd
// when tests are blamed, and returns the batch result; a stop's cut is lost, kept open while the checks are stopped.
func (r *Land) endBatchSteps(
	ctx context.Context, b *Batch, cut *atomic.Bool, end *tracker.End, blamed map[int64][]Broken,
) string {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.DropChecks(b.First(), tracker.StepChecks)

	run := &tracker.BatchRun{Members: b.IDs(), Tip: b.tip, Base: b.base}
	result, note := end.Result, ""
	// A stop's cut is no verdict.
	if cut.Load() {
		blamed = nil
	}

	for k := range b.members {
		m := &b.members[k]
		e := *end
		e.Tree, e.Base = m.tree, b.base

		if r.KeepCut(ctx, cut, m.in.Item.ID, m.step, tracker.StepChecks, &e) {
			m.kept, result = true, tracker.ResLost

			continue
		}

		result = e.Result

		if len(blamed) > 0 {
			r.blamedEnd(&e, m, run, blamed)
		} else {
			e.Output.Batch = run
		}

		if _, err := r.t.EndStep(ctx, m.step, &e); err != nil {
			r.Problem(ctx, m.in.Item.ID, tracker.StepChecks+": "+err.Error())
		}
	}

	if len(blamed) > 0 {
		note = ", blamed on " + flow.IDList(slices.Sorted(maps.Keys(blamed)))
	}

	r.Sayf("steward: land batch %s checks %s on %s%s", flow.IDList(b.IDs()), result, textcut.Cut(b.tip, shortSHA), note)

	if len(blamed) > 0 {
		return resBlamed
	}

	return result
}

// endBatch frees the batch, as freeBatch does.
func (r *Land) endBatch(ctx context.Context, b *Batch) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.freeBatch(ctx, b)
}

// freeBatch removes the batch worktree and, unless main holds the tip with records still unwritten, drops the batch,
// frees the ticket and lets the members move again. Under mu.
func (r *Land) freeBatch(ctx context.Context, b *Batch) {
	if err := r.RemoveBatch(ctx); err != nil {
		r.Errorf(ctx, "runner-land", err, "steward: land batch: %v", err)
	}

	r.toldMu.Lock()

	keep := b.unrecorded
	if !keep && r.batchHeld == b {
		r.batchHeld = nil
	}

	if !keep && r.landTicket == b.First() {
		r.landTicket = 0
	}
	r.toldMu.Unlock()

	for k := range b.members {
		if !keep && !b.members[k].kept {
			delete(r.inflight, b.members[k].in.Item.ID)
		}
	}

	r.Store(ctx)
}

func (r *Land) forwardedBatch(b *Batch) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return b.forwarded
}

// fault is the test seam's error at the named point, nil in production.
func (r *Land) fault(at string) error { return r.batchFault(at) }

// LandBatch moves main to the batch tip the checks passed on, then records each member's land; a refusal lands nothing.
func (r *Land) LandBatch(ctx context.Context, b *Batch, end *tracker.End) error {
	if err := r.forwardChecked(ctx, b); err != nil {
		return err
	}

	b.end = end

	return r.closeBatch(ctx, b)
}
