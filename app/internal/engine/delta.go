package engine

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// BaseReader is the base commit of the worktree wt.
type BaseReader func(ctx context.Context, wt string) (string, error)

// MovedKey is a reviewed round's snapshot carried from base was onto now.
type MovedKey struct {
	step     int64
	was, now string
}

// DeltaPrompt tells a review what the earlier round found: a `Delta review:` header limits it to the diff since then.
// fresh is why it may not resume that round's conversation, "" when it may; base reads the worktree's base.
func (r *Engine) DeltaPrompt(ctx context.Context, d *flow.Decision, i *tracker.Item, base BaseReader) (text, fresh string) {
	if d.Delta == nil {
		return "", freshNoPrevious
	}

	earlier := earlierPrompt(d.Delta)
	if len(d.Narrow) > 0 {
		return earlier, freshConflict
	}

	var diff, status string

	since, why := r.deltaSince(ctx, d, i, base)
	if why == "" {
		diff, status, why = r.deltaCommands(ctx, i, since)
	}

	switch {
	case d.Delta.Cause == flow.CauseConflict || d.Delta.Cause == flow.CauseNoBase:
		fresh = string(d.Delta.Cause)
	case why != "":
		fresh = freshNoSnapshot
	}

	if why == "" && d.Delta.Whole == "" {
		return "Delta review: the change since the earlier review round is `" + diff + "` (`" + status + "` lists new files). " +
			"Check each earlier finding is settled and review that change. A new finding outside that change counts only " +
			"as a verified `blocker`, citing file and line.\n" + earlier, fresh
	}

	out := "The change since the earlier review round is not isolated: " + cmp.Or(d.Delta.Whole, why) +
		". Review the whole change."

	switch {
	case why == "":
		out += " To find how the earlier findings were settled, `" + diff + "` shows what changed since that round (`" +
			status + "` lists new files); it does not limit the review."
	case r.ReviewedBy(ctx, i, d.Delta.Step):
		out += " The tree that round read is `" + ReviewedRefOf(i) + "`, no diff base for this review."
	}

	if d.Delta.CardSince != 0 {
		out += "\n" + r.cardChange(ctx, i.ID, d.Delta.CardSince)
	}

	return out + "\n" + earlier, fresh
}

// cardChange is how the card changed since the earlier round.
func (r *Engine) cardChange(ctx context.Context, item, since int64) string {
	lines, stored, err := r.t.CardDiff(ctx, item, since)
	if err != nil {
		r.Errorf(ctx, "card-diff", err, "card diff of #%d", item)
	}

	switch {
	case err != nil || !stored:
		return "The card changed after that round; its diff is unavailable."
	case len(lines) == 0:
		return "The reviewed card fields did not change since that round."
	}

	return "The card changed since that round (`-` then, `+` now). Check the whole change against the changed card, " +
		"not only what changed in the code:\n" + strings.Join(lines, "\n")
}

// deltaSince is the ref the change since the earlier round is diffed from, for a whole review too, or why there is none.
func (r *Engine) deltaSince(ctx context.Context, d *flow.Decision, i *tracker.Item, base BaseReader) (since, why string) {
	key, moved, ok := r.deltaBase(ctx, d, i, base)
	if !ok {
		return "", "patrol keeps no snapshot of the tree that round read"
	}

	if !moved {
		return ReviewedRefOf(i), ""
	}

	r.toldMu.Lock()
	snapshot := r.moved[key]
	delete(r.moved, key)
	r.toldMu.Unlock()

	if snapshot == "" {
		return "", "the tree that round read could not be carried onto the newer base commit"
	}

	return snapshot, ""
}

func (r *Engine) deltaCommands(ctx context.Context, i *tracker.Item, since string) (diff, status, why string) {
	wt := r.Checkout(i.Kind).Dir(i)
	if i.Kind != tracker.KindPart {
		return "git -C " + wt + " diff " + since, "git -C " + wt + " status", ""
	}

	// Against the worktree, git shows a file untracked in the snapshot as deleted.
	now, err := ScratchTree(ctx, wt)
	if err != nil {
		return "", "", "patrol could not read the worktree's tree: " + err.Error()
	}

	return "git diff " + since + " " + now, "git status", ""
}

// earlierPrompt is what the earlier review round found and took out, and why the change went back to code after it.
func earlierPrompt(dl *flow.Delta) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Earlier review round %d", dl.Round)

	if lines := contract.Lines(dl.Findings); len(lines) > 0 {
		b.WriteString(" found these; check each is settled:")

		for k, line := range lines {
			fmt.Fprintf(&b, "\n- %s: %s", dl.Findings[k].Severity, line)
		}

		b.WriteString("\n")
	} else {
		b.WriteString(" left nothing to settle.\n")
	}

	if len(dl.Routed) > 0 {
		b.WriteString("Routed out of this part; do not check or raise these again:")

		for k, line := range contract.Lines(dl.Routed) {
			fmt.Fprintf(&b, "\n- routed to %s", dl.Routed[k].Routed)

			if id := dl.Routed[k].Instruction; id != 0 {
				fmt.Fprintf(&b, ", instruction #%d", id)
			}

			b.WriteString(": " + line)
		}

		b.WriteString("\n")
	}

	if dl.Back != "" {
		b.WriteString("Why the change went back to code after it: " + dl.Back + "\n")
	}

	if len(dl.Removed) > 0 {
		b.WriteString("Its `removed`, the list yours starts from; answer `removed` for the whole change as it stands:\n- " +
			strings.Join(dl.Removed, "\n- ") + "\n")
	} else {
		b.WriteString("Its `removed` is empty, so yours starts from an empty list; answer `removed` for the whole change as it stands.\n")
	}

	return b.String()
}

// deltaBase says a diff since the earlier round applies and, moved, that its snapshot must be carried onto the
// worktree's new base; a whole review that recorded no base gets none, as a moved main would go unseen.
func (r *Engine) deltaBase(ctx context.Context, d *flow.Decision, i *tracker.Item, baseOf BaseReader) (key MovedKey, moved, ok bool) {
	if d.Delta == nil || d.Delta.Whole != "" && d.Delta.Base == "" || len(d.Narrow) > 0 || !r.ReviewedBy(ctx, i, d.Delta.Step) {
		return MovedKey{}, false, false
	}

	base, err := baseOf(ctx, r.Checkout(i.Kind).Dir(i))
	if err != nil {
		return MovedKey{}, false, false
	}

	key = MovedKey{step: d.Delta.Step, was: d.Delta.Base, now: base}

	return key, d.Delta.Base != "" && base != d.Delta.Base, true
}

// SnapshotDue carries the reviewed snapshot onto the worktree's new base through prep, outside the tick, which
// DeltaPrompt then reads.
func (r *Engine) SnapshotDue(ctx context.Context, i *tracker.Item, d *flow.Decision, base BaseReader,
	prep func(ctx context.Context, id int64, work func(context.Context) bool),
) bool {
	key, moved, ok := r.deltaBase(ctx, d, i, base)
	if !ok || !moved {
		return false
	}

	r.toldMu.Lock()
	_, made := r.moved[key]
	r.toldMu.Unlock()

	if made {
		return false
	}

	wt, ref := r.Checkout(i.Kind).Dir(i), ReviewedRefOf(i)

	prep(ctx, i.ID, func(pctx context.Context) bool {
		snapshot, err := MovedSnapshot(pctx, wt, ref, key.was, key.now)
		if err != nil {
			snapshot = ""
		}

		r.toldMu.Lock()
		r.moved[key] = snapshot
		r.toldMu.Unlock()

		return true
	})

	return true
}

// MovedSnapshot is a commit of the reviewed snapshot carried from base commit was onto now; a conflict is an error.
func MovedSnapshot(ctx context.Context, wt, snapshot, was, now string) (string, error) {
	tree, err := MovedTree(ctx, wt, snapshot, was, now)
	if err != nil {
		return "", err
	}

	return proc.GitEnv(ctx, wt, proc.Unsigned(), "commit-tree", tree, "-m", "reviewed, moved onto "+now)
}

// MovedTree is the tree of the reviewed snapshot carried from base commit was onto now; a conflict is an error.
func MovedTree(ctx context.Context, wt, snapshot, was, now string) (string, error) {
	out, err := proc.Git(ctx, wt, "merge-tree", "--write-tree", "--merge-base="+was, now, snapshot)
	if err != nil {
		return "", err
	}

	tree, _, _ := strings.Cut(out, "\n")

	return tree, nil
}
