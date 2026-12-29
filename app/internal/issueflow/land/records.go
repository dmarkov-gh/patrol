package land

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

// Size is the next land batch's size, at most the key; under toldMu.
func (r *Land) Size() int {
	key := r.Levels().LandBatch()

	return min(cmp.Or(r.batchSize, key), key)
}

// Resize halves the next batch's size after failed checks, never below 2, and adds 1 after passed ones, up to the
// key; any other result keeps it.
func (r *Land) Resize(result string) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	switch size := r.Size(); result {
	case tracker.ResFailed:
		r.batchSize = max(size>>1, MinBatch)
	case tracker.ResPassed:
		r.batchSize = min(size+1, r.Levels().LandBatch())
	}
}

// MarkSolo lands the issue alone until it goes to code or closes.
func (r *Land) MarkSolo(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.landSolo[id] = true
}

// BatchFailed logs a land batch that failed to build or land, drops it and delays the next one, so single lands go on.
func (r *Land) BatchFailed(ctx context.Context, err error) {
	r.Errorf(ctx, "runner-land", err, "steward: land batch: %v", err)

	if rerr := r.RemoveBatch(ctx); rerr != nil {
		r.Errorf(ctx, "runner-land", rerr, "steward: land batch: %v", rerr)
	}

	r.DelayBatch()
}

// DelayBatch sets when the next land batch is due after one that did not land.
func (r *Land) DelayBatch() {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.batchDelay = r.batchDelay.Next(r.tun.LandRetryFirst, r.tun.LandRetryMax)
}

// BatchDelayed says a land batch was refused or failed to build or land and the next one is not due yet.
func (r *Land) BatchDelayed() bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return time.Now().Before(r.batchDelay.At)
}

// forwardChecked fast-forwards main to the tip under the main lock once every member stands as picked and may still
// land, the batch stored as forwarded first. After a failed merge it stays forwarded unless git says main lacks the tip.
func (r *Land) forwardChecked(ctx context.Context, b *Batch) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	unlock, err := r.host.LockMain()
	if err != nil {
		return err
	}
	defer unlock()

	if rerr := r.batchRefusal(ctx, b); rerr != nil {
		return rerr
	}

	r.toldMu.Lock()
	b.forwarded = true
	r.toldMu.Unlock()

	if err = r.StoreErr(ctx); err != nil {
		r.toldMu.Lock()
		b.forwarded = false
		r.toldMu.Unlock()

		return err
	}

	if err = r.forwardBatch(ctx, b); err == nil {
		return nil
	}

	if in, ierr := r.tipInMain(ctx, b.tip); ierr == nil && !in {
		r.toldMu.Lock()
		b.forwarded = false
		r.toldMu.Unlock()
		r.Store(ctx)
	}

	return err
}

// tipInMain says main contains tip; an answer git does not give is an error.
func (r *Land) tipInMain(ctx context.Context, tip string) (bool, error) {
	_, err := proc.Git(ctx, r.paths.Root, "merge-base", "--is-ancestor", tip, mainBranch)
	if err == nil {
		return true, nil
	}

	if proc.ExitCode(err) == 1 {
		return false, nil
	}

	return false, err
}

// batchRefusal is ErrBatchRefused when a member left or changed since the pick, main moved off the base or a names
// check refuses a member's commit, which then lands alone; the root off main is an error.
func (r *Land) batchRefusal(ctx context.Context, b *Batch) error {
	r.toldMu.Lock()
	dropped := b.dropped
	r.toldMu.Unlock()

	if dropped {
		return fmt.Errorf("%w: a member left it", ErrBatchRefused)
	}

	if err := r.landReady(ctx, b.First()); err != nil {
		return err
	}

	if head, err := r.host.MainHead(ctx); err != nil {
		return err
	} else if head != b.base {
		return fmt.Errorf("%w: main moved to %s", ErrBatchRefused, textcut.Cut(head, shortSHA))
	}

	if err := r.host.ReadBreakage(ctx); err != nil {
		return err
	}

	for k := range b.members {
		if merr := r.memberRefusal(ctx, &b.members[k]); merr != nil {
			return merr
		}

		if gerr := r.host.MemberGates(ctx, b.members[k].ID()); gerr != nil {
			return gerr
		}
	}

	return r.batchNames(ctx, b)
}

// MemberItem is the batch member's item now, ErrBatchRefused when it is deleted, out of work or stopped.
func (r *Land) MemberItem(ctx context.Context, id int64) (tracker.Item, error) {
	i, err := r.t.Get(ctx, id)

	switch {
	case errors.Is(err, tracker.ErrNoItem):
		return i, fmt.Errorf("%w: #%d is deleted", ErrBatchRefused, id)
	case err != nil:
		return i, err
	case i.State != tracker.StateWorking || i.Run == tracker.RunStop:
		return i, fmt.Errorf("%w: #%d is %s, run %s", ErrBatchRefused, id, i.State, cmp.Or(string(i.Run), "auto"))
	}

	return i, nil
}

// memberRefusal is ErrBatchRefused when the member left work, was stopped, or its lane's tree or fork is not the picked one.
func (r *Land) memberRefusal(ctx context.Context, m *Member) error {
	id := m.in.Item.ID

	if _, err := r.MemberItem(ctx, id); err != nil {
		return err
	}

	_, tree, err := r.host.State(ctx, id)
	if err != nil {
		return err
	}

	fork, err := r.host.LaneBase(ctx, r.host.Worktree(id))
	if err != nil {
		return err
	}

	if tree != m.tree || fork != m.fork {
		return fmt.Errorf("%w: #%d changed since its pick", ErrBatchRefused, id)
	}

	return nil
}

// batchNames refuses a gitlink and runs the names check on each member's commit; the member refused lands alone.
func (r *Land) batchNames(ctx context.Context, b *Batch) error {
	for k := range b.members {
		if err := r.refuseGitlinks(ctx, b.members[k].pick); err != nil {
			id := b.members[k].in.Item.ID
			r.MarkSolo(id)

			return fmt.Errorf("%w: #%d: %w", ErrBatchRefused, id, err)
		}

		if err := r.lands.Names(ctx, NamesCommit, b.members[k].pick); err != nil {
			id := b.members[k].in.Item.ID
			r.MarkSolo(id)

			return fmt.Errorf("%w: names check of #%d: %w", ErrBatchRefused, id, err)
		}
	}

	return nil
}

// closeBatch records the members still to record in one transaction, reports the lost ones and settles the batch; only
// a failure up to the records is returned, as what follows them never holds the batch.
func (r *Land) closeBatch(ctx context.Context, b *Batch) error {
	pending, lost, shas, err := r.pendingMembers(ctx, b)
	if err != nil {
		return err
	}

	if rerr := r.readMembers(ctx, b, pending); rerr != nil {
		return rerr
	}

	if len(pending) > 0 {
		if rerr := r.recordMembers(ctx, b, pending, shas); rerr != nil {
			return rerr
		}
	}

	r.reportLost(ctx, b, lost)
	r.reportUnheld(ctx, b.base, b.tip, b.members)

	if len(pending) > 0 || len(lost) > 0 {
		r.settleBatch(ctx, b, pending, shas)
	}

	return nil
}

// recordMembers runs what each pending member's land carries outside git, once per process, then records them all.
func (r *Land) recordMembers(ctx context.Context, b *Batch, pending []int, shas []string) error {
	var err error

	ls := make([]tracker.Landing, 0, len(pending))

	for _, k := range pending {
		m := &b.members[k]
		if !m.outside {
			if err = r.fault("outside"); err == nil {
				err = r.landedOutside(ctx, m.in.Item.ID, shas[k])
			}

			if err != nil {
				return err
			}

			m.outside = true
		}

		ls = append(ls, tracker.Landing{ID: m.in.Item.ID, SHA: shas[k],
			AwaitsBuild: slices.ContainsFunc(m.in.Changed, tracker.NeedsReload)})
	}

	if err = r.fault("landed"); err == nil {
		err = r.t.SetLandedAll(ctx, ls)
	}

	return err
}

// pendingMembers are the indexes of the members still to record, the members that cannot be recorded, and every
// member's short commit.
func (r *Land) pendingMembers(ctx context.Context, b *Batch) (pending []int, lost []lostMember, shas []string,
	err error,
) {
	shas = make([]string, len(b.members))

	for k := range b.members {
		m := &b.members[k]
		id := m.in.Item.ID
		shas[k] = r.shortCommit(ctx, m.pick)

		i, gerr := r.t.Get(ctx, id)

		switch {
		case errors.Is(gerr, tracker.ErrNoItem):
			lost = append(lost, lostMember{id: id, sha: shas[k], why: "its issue was deleted", gone: true})
		case gerr != nil:
			return nil, nil, nil, gerr
		default:
			if why, recorded := recordState(&i, m.pick); why != "" {
				lost = append(lost, lostMember{id: id, sha: shas[k], why: why})
			} else if !recorded {
				pending = append(pending, k)
			}
		}
	}

	return pending, lost, shas, nil
}

// recordState says the member's item holds pick's record already, or why it can take none.
func recordState(i *tracker.Item, pick string) (why string, recorded bool) {
	switch i.State { //nolint:exhaustive // every other state is still to record
	case tracker.StateLanded:
		return "", true
	case tracker.StateDone, tracker.StateWontfix:
		if i.SHA != "" && strings.HasPrefix(pick, i.SHA) {
			return "", true
		}

		return fmt.Sprintf("it is %s without this commit", i.State), false
	case tracker.StateMerged:
		return fmt.Sprintf("it is merged into #%d", i.MergedInto), false
	default:
		return "", false
	}
}

// shortCommit is git's short form of sha, or its prefix when git gives none.
func (r *Land) shortCommit(ctx context.Context, sha string) string {
	out, err := proc.Git(ctx, r.paths.Root, "rev-parse", "--short", sha)
	if err != nil {
		return textcut.Cut(sha, shortSHA)
	}

	return out
}

// reportLost tells the leader of each lost member once; a deleted one has no feed to write.
func (r *Land) reportLost(ctx context.Context, b *Batch, lost []lostMember) {
	for _, l := range lost {
		reason := fmt.Sprintf("main holds its commit %s of the land batch %s, not recorded as landed: %s", l.sha,
			flow.IDList(b.IDs()), l.why)

		if l.gone {
			r.Notify(ctx, l.id, reason, "")
		} else {
			r.HandOver(ctx, l.id, reason, "", false)
		}
	}
}

// reportUnheld tells the steward of each commit in base..tip that is no member's pick: a member's delete drops it from
// the stored batch.
func (r *Land) reportUnheld(ctx context.Context, base, tip string, members []Member) {
	out, err := proc.Git(ctx, r.paths.Root, "rev-list", "--reverse", base+".."+tip)
	if err != nil {
		r.Errorf(ctx, "runner-land", err, "steward: land batch tip %s: %v", textcut.Cut(tip, shortSHA), err)

		return
	}

	for _, sha := range flow.NonEmpty(out) {
		if slices.ContainsFunc(members, func(m Member) bool { return m.pick == sha }) {
			continue
		}

		r.Tell(ctx, &tracker.Item{Kind: tracker.KindIssue}, fmt.Sprintf(
			"The land batch tip %s moved main with commit %s, not recorded as landed: its issue was deleted.",
			textcut.Cut(tip, shortSHA), r.shortCommit(ctx, sha)))
	}
}

// readMembers reads the input of each pending member a reload restored, and the batch's changed files from git.
func (r *Land) readMembers(ctx context.Context, b *Batch, pending []int) error {
	for _, k := range pending {
		m := &b.members[k]
		if !m.unread {
			continue
		}

		i, err := r.t.Get(ctx, m.in.Item.ID)
		if err != nil {
			return err
		}

		in, err := r.host.Input(ctx, &i)
		if err != nil {
			return err
		}

		m.in, m.unread = in, false
		m.subject, _ = Subject(in, r.cleanText(ctx))
	}

	if b.changed != nil {
		return nil
	}

	out, err := proc.GitRaw(ctx, r.paths.Root, "diff-tree", "-r", noRenames, "--name-only", "-z", b.base, b.tip)
	if err != nil {
		return err
	}

	b.changed = flow.NulNames(out)

	return nil
}

// settleBatch writes the docs of and closes each member just recorded, if any, then tells patrol once that main changed.
func (r *Land) settleBatch(ctx context.Context, b *Batch, recorded []int, shas []string) {
	errs := make([]error, 0, len(recorded)+len(recorded))

	for _, k := range recorded {
		m := &b.members[k]
		id := m.in.Item.ID

		errs = append(errs, r.landedDocs(ctx, id, m.subject, flow.LastCode(m.in.Steps), m.d.Notes))
		r.ReleaseClaim(id)
		r.ClearDelay(id)
		r.Sayf("steward: #%d landed %s %s in the batch %s", id, shas[k], m.subject, flow.IDList(b.IDs()))

		_, cerr := r.closeLanded(ctx, m.in)
		errs = append(errs, cerr)
	}

	if err := errors.Join(errs...); err != nil {
		r.Errorf(ctx, "runner-land", err, "steward: land batch %s: %v", flow.IDList(b.IDs()), err)
	}

	r.announceMain(ctx, b.First(), b.changed, false)
	r.noteBatchGoHead(ctx, b, b.end)
}

// noteBatchGoHead stores the tip as main's Go-proven head when end passed the Go checks on it and main is the tip.
func (r *Land) noteBatchGoHead(ctx context.Context, b *Batch, end *tracker.End) {
	if end == nil || !passedGo(end.Output.Runs) {
		return
	}

	head, err := r.host.MainHead(ctx)
	if err == nil && head == b.tip {
		err = r.t.SetWarmGoHead(ctx, head)
	}

	switch {
	case err != nil:
		r.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)
	case head == b.tip:
		r.Sayf("steward: the land batch %s passed the Go checks on main %s; the warm run skips them, "+
			"the full lint of main still runs later", flow.IDList(b.IDs()), textcut.Cut(head, shortSHA))
	}
}

// restoreBatch holds a stored forwarded batch again unless main lacks its tip, only reporting one with no member left,
// and retries its records; any other is dropped with its worktree and its members queue again. Under mu.
func (r *Land) restoreBatch(ctx context.Context, m *tracker.LandMarks) {
	s := m.Batch
	if s == nil {
		return
	}

	if len(s.Members) == 0 {
		r.restoreEmptied(ctx, s)

		return
	}

	in, err := r.tipInMain(ctx, s.Tip)
	if !s.Forwarded || err == nil && !in {
		r.dropStored(ctx, s)

		return
	}

	b := &Batch{tip: s.Tip, base: s.Base, forwarded: true, unrecorded: true}
	for _, sm := range s.Members {
		b.members = append(b.members, Member{in: &flow.Input{Item: tracker.Item{ID: sm.Item}}, pick: sm.Pick,
			tree: sm.Tree, fork: sm.Fork, unread: true})
	}

	r.toldMu.Lock()
	r.batchHeld, r.landTicket = b, b.First()
	r.toldMu.Unlock()

	for _, id := range b.IDs() {
		r.inflight[id] = true
	}

	r.RetryBatch(ctx)
}

// restoreEmptied reports the commits of a stored batch whose members are all deleted, when main holds them.
func (r *Land) restoreEmptied(ctx context.Context, s *tracker.LandBatch) {
	if !s.Forwarded {
		return
	}

	if in, err := r.tipInMain(ctx, s.Tip); err != nil || !in {
		return
	}

	r.reportUnheld(ctx, s.Base, s.Tip, nil)
	r.Store(ctx)
}

// dropStored drops a stored batch main does not hold: its worktree, branch and ticket.
func (r *Land) dropStored(ctx context.Context, s *tracker.LandBatch) {
	r.toldMu.Lock()
	if r.landTicket == s.Members[0].Item {
		r.landTicket = 0
	}
	r.toldMu.Unlock()

	if err := r.RemoveBatch(ctx); err != nil {
		r.Errorf(ctx, "runner-land", err, "steward: land batch: %v", err)
	}

	r.Sayf("steward: dropped the stored land batch of %d issues; they queue again", len(s.Members))
}

// recordsFailed delays the next try at a forwarded batch's records and, from the second failure on, hands the batch to
// the leader of its first member still there.
func (r *Land) recordsFailed(ctx context.Context, b *Batch, err error) {
	r.toldMu.Lock()
	again := b.retry.Wait > 0
	b.retry = b.retry.Next(r.tun.LandRetryFirst, r.tun.LandRetryMax)
	wait := b.retry.Wait
	r.toldMu.Unlock()

	r.Errorf(ctx, "runner-land", err, "steward: land batch %s moved main; its records are tried again in %s: %v",
		flow.IDList(b.IDs()), wait, err)

	if !again {
		return
	}

	// No error text in the reason: a standing one is not told again.
	reason := fmt.Sprintf("the land batch %s moved main to %s and its records keep failing; it holds the land ticket",
		flow.IDList(b.IDs()), textcut.Cut(b.tip, shortSHA))

	for _, id := range b.IDs() {
		if _, gerr := r.t.Get(ctx, id); gerr == nil {
			r.HandOver(ctx, id, reason, ": "+err.Error(), false)

			return
		}
	}
}

// RetryBatch writes the records of the forwarded batch a failure left unwritten, once its delay is due, then frees it;
// a failure keeps it held. Under mu.
func (r *Land) RetryBatch(ctx context.Context) {
	r.toldMu.Lock()
	b := r.batchHeld
	due := b != nil && b.unrecorded && !time.Now().Before(b.retry.At)
	r.toldMu.Unlock()

	if !due {
		return
	}

	in, err := r.tipInMain(ctx, b.tip)
	if err == nil && in {
		err = r.closeBatch(ctx, b)
	}

	if err != nil {
		r.recordsFailed(ctx, b, err)

		return
	}

	if !in {
		r.Sayf("steward: main lacks the tip of the land batch %s; its members queue again", flow.IDList(b.IDs()))
	}

	r.toldMu.Lock()
	b.unrecorded = false
	r.toldMu.Unlock()

	r.freeBatch(ctx, b)
}
