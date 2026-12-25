package issueflow

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/issueflow/checks"
	"patrol/internal/issueflow/land"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// A land that failed for a reason other than a conflict waits landRetryFirst, then twice as long per failure up to
// landRetryMax; they are the defaults of issues.land_retry_first and issues.land_retry_max.
const (
	landRetryFirst = 30 * time.Second
	landRetryMax   = 5 * time.Minute
)

const namesCommit = land.NamesCommit

type landDelay = land.Delay

// UnproposedError is a staged change of protected files that neither a waiting proposal nor main holds.
type UnproposedError = land.UnproposedError

// landHost is the issue flow as a land sees it.
type landHost struct{ r *Runner }

func (h landHost) Worktree(id int64) string                     { return h.r.Worktree(id) }
func (h landHost) Branch(id int64) string                       { return Branch(id) }
func (h landHost) LockMain() (func(), error)                    { return h.r.lockMain() }
func (h landHost) MainHead(ctx context.Context) (string, error) { return h.r.mainHead(ctx) }
func (h landHost) Landing(id int64) bool                        { return h.r.landing[id] }
func (h landHost) OwnTimeout() time.Duration                    { return h.r.OwnTimeout() }

func (h landHost) Pull(ctx context.Context, id int64) (*tracker.Pull, error) {
	return h.r.t.PullOf(ctx, id)
}
func (h landHost) PullHeld(ctx context.Context, id int64) error { return h.r.pullHeld(ctx, id) }
func (h landHost) DeputyHeld(ctx context.Context, id int64) error {
	return h.r.deputyHeld(ctx, id)
}

func (h landHost) LaneBase(ctx context.Context, wt string) (string, error) {
	return h.r.laneBase(ctx, wt)
}

func (h landHost) State(ctx context.Context, id int64) (changed []string, tree string, err error) {
	return h.r.state(ctx, id)
}

func (h landHost) LaneChange(ctx context.Context, wt string, edits []localEdit) (files []string, tree string, err error) {
	files, diff, err := h.r.laneChange(ctx, wt)
	if err != nil {
		return nil, "", err
	}

	_, tree = changeOf(files, diff, edits)

	return files, tree, nil
}

func (h landHost) CommitMove(ctx context.Context, id int64, wt, subject string) error {
	return h.r.commitMove(ctx, id, wt, subject)
}

func (h landHost) RebaseMove(ctx context.Context, id int64, wt string) error {
	return h.r.rebaseMove(ctx, id, wt)
}

func (h landHost) LocalEdits(ctx context.Context, id int64) ([]localEdit, error) {
	return h.r.localEdits(ctx, id)
}

func (h landHost) CheckLocalLive(ctx context.Context, id int64, edits []localEdit) error {
	return h.r.checkLocalLive(ctx, id, edits)
}

func (h landHost) LocalStamp(ctx context.Context, id int64) (string, error) {
	return h.r.localStamp(ctx, id)
}
func (h landHost) DirtyKey(ctx context.Context, id int64) (string, bool) {
	return h.r.dirtyKeyOf(ctx, id)
}

func (h landHost) ClaimFiles(ctx context.Context, id int64) ([]string, error) {
	return h.r.claimFiles(ctx, id)
}

func (h landHost) Input(ctx context.Context, i *tracker.Item) (*flow.Input, error) {
	return h.r.Input(ctx, i)
}

func (h landHost) Approved(ctx context.Context, in *flow.Input) (approved []flow.Reason, carried bool) {
	return h.r.approvedOf(ctx, in)
}

func (h landHost) OpenStepAsks(ctx context.Context, i *tracker.Item) ([]tracker.StepAsk, error) {
	return h.r.openStepAsks(ctx, i)
}

func (h landHost) DropUnproposed(ctx context.Context, id int64, files []string) string {
	return h.r.dropUnproposed(ctx, id, files)
}

func (h landHost) Attempt(ctx context.Context, in *flow.Input) (stuck bool, fail func(context.Context, error), err error) {
	f, err := h.r.failureOf(ctx, kindLand, in)
	fail = func(fctx context.Context, ferr error) { h.r.failed(fctx, in.Item.ID, kindLand, &f, ferr) }

	if err != nil {
		return false, fail, err
	}

	return h.r.stuck(ctx, in.Item.ID, &f), fail, nil
}

func (h landHost) ReadBreakage(ctx context.Context) error {
	open, err := h.r.t.List(ctx, openItems())
	if err != nil {
		return err
	}

	h.r.readBreakage(ctx, open)

	return nil
}

// MemberGates is ErrBatchRefused unless the member, read afresh, would still take the ticket for its queued checks:
// its flow, holds, marks, proposals, local/ edits, claim and red main as at the batch's forming, and ready issues.
func (h landHost) MemberGates(ctx context.Context, id int64) error {
	r := h.r

	// An unrelated lane would be replanted under the main lock this caller holds.
	if was, err := unrelated(ctx, r.Worktree(id)); err != nil {
		return err
	} else if was {
		return fmt.Errorf("%w: #%d no longer relates to main", land.ErrBatchRefused, id)
	}

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	in, err := r.Input(ctx, &i)
	if err != nil {
		return err
	}

	next := flow.Next(in)
	if next.Kind != flow.Launch || !next.Queued || !r.isReady(tracker.KindIssue) || !r.batchable(ctx, in, &next) {
		return fmt.Errorf("%w: #%d would not land now (%s %s)", land.ErrBatchRefused, id, next.Kind, cmp.Or(next.Reason, next.Step))
	}

	return nil
}

// dirtyKeyOf names what StillDirty reads: the proposed local/ files and the live HEAD, the live files they name, the
// live index and the HEAD the coder read; false when a part of it cannot be read.
func (r *Runner) dirtyKeyOf(ctx context.Context, id int64) (string, bool) {
	local, err := r.localStamp(ctx, id)
	if err != nil {
		return "", false
	}

	rels, err := r.proposedLocal(id)
	if err != nil {
		return "", false
	}

	var b strings.Builder

	_, _ = fmt.Fprintf(&b, "%s\n%s\n", local, r.localBase(id))

	if index, ok := proc.IndexStamp(r.localDir()); ok {
		b.WriteString(index)
	}

	for _, rel := range rels {
		fi, serr := os.Lstat(filepath.Join(r.localDir(), filepath.FromSlash(rel)))
		if serr != nil {
			_, _ = fmt.Fprintf(&b, "\n%q missing", rel)

			continue
		}

		_, _ = fmt.Fprintf(&b, "\n%q %d %d %s", rel, fi.Size(), fi.ModTime().UnixNano(), fi.Mode())
	}

	return b.String(), true
}

// landChecks are the checks as a land batch runs them.
type landChecks struct{ r *Runner }

// Batch runs the checks of the union of the members' changed files on the batch tip, as issueChecks on a lane; i names
// the logs and flaky reports.
func (c landChecks) Batch(ctx context.Context, i *tracker.Item, wt string, changed []string, timeout time.Duration) (
	tracker.End, []land.Broken,
) {
	var broken []checks.Broken

	end := checks.Timed(ctx, timeout, func(rctx context.Context) (e tracker.End) {
		e, broken = c.batchChecks(rctx, i, wt, changed, timeout)

		return e
	})

	out := make([]land.Broken, len(broken))
	for k := range broken {
		out[k] = land.Broken(broken[k])
	}

	return end, out
}

func (c landChecks) QueueWarm(ui bool)                 { c.r.checks.QueueWarm(ui) }
func (c landChecks) HoldsToken(text, name string) bool { return checks.HoldsToken(text, name) }

func (c landChecks) Excerpts(tests []land.Broken) string {
	var b strings.Builder

	for _, t := range tests[:min(checks.FailureTests, len(tests))] {
		fmt.Fprintf(&b, "\n\n%s:\n%s", t.Name, checks.FailureExcerpt(t.Text))
	}

	return b.String()
}

func (c landChecks) batchChecks(ctx context.Context, i *tracker.Item, wt string, changed []string, timeout time.Duration) (
	tracker.End, []checks.Broken,
) {
	blocked := func(what string, err error) (tracker.End, []checks.Broken) {
		return tracker.End{Result: tracker.ResBlocked, Output: tracker.Output{Report: what + ": " + err.Error()}}, nil
	}

	if _, err := os.Stat(wt); err != nil {
		return blocked("batch worktree", err)
	}

	if err := proc.CheckConfig(ctx, wt); err != nil {
		return blocked("batch worktree", err)
	}

	if err := c.r.laneModules(ctx, wt); err != nil {
		return blocked("modules", err)
	}

	end, broken := c.r.checks.All(ctx, i, wt, checks.Commands(wt, changed, nil), timeout)
	end.Output.Changed = changed

	return end, broken
}

// errLandWaits is a land that can only wait: landAway neither wakes the tick nor counts it as a failure.
var errLandWaits = land.ErrWaits
