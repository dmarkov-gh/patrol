package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/tracker"
)

// stopBlocked checks that each issue of blocks may wait for a new part (dep 0) or for dep, whose deps include via, then
// stops its running step; a refused one refuses the answer.
func (r *Runner) stopBlocked(ctx context.Context, st *tracker.Step, blocks []int64, dep int64, via []int64) error {
	if slices.Contains(blocks, st.Item) {
		return fmt.Errorf("%w: blocks names #%d, the issue itself", errNoResult, st.Item)
	}

	if err := r.t.Blockable(ctx, blocks, dep, via); err != nil {
		return fmt.Errorf("%w: blocks: %w", errNoResult, err)
	}

	actor := stepActor(st)

	for _, x := range blocks {
		_, err := r.agentStep(ctx, x)

		switch {
		case err == nil:
			if serr := r.stopSteps(ctx, x); serr != nil {
				return serr
			}
		case !errors.Is(err, ErrNoStepRunning):
			return err
		}

		i, ierr := r.issueOf(ctx, x)
		if ierr != nil {
			return ierr
		}

		if i.State == tracker.StateAsking {
			if berr := r.backToWork(ctx, &i); berr != nil {
				return berr
			}
		}

		if rerr := r.rerunStopped(ctx, &i, actor, fmt.Sprintf("Waits for #%d.", st.Item)); rerr != nil {
			return rerr
		}
	}

	return nil
}

// cycleRefused makes a dep cycle refuse the answer.
func cycleRefused(err error) error {
	if errors.Is(err, tracker.ErrDepCycle) && !errors.Is(err, errNoResult) {
		return fmt.Errorf("%w: %w", errNoResult, err)
	}

	return err
}

// acyclic leaves out each dep outside named that waits for id, which the lead cannot remove, and notes it on the issue.
func (r *Runner) acyclic(ctx context.Context, id int64, deps, named []int64) ([]int64, error) {
	var out []int64

	for _, d := range deps {
		if !slices.Contains(named, d) {
			err := r.t.RefuseCycle(ctx, id, []int64{d})
			if errors.Is(err, tracker.ErrDepCycle) {
				r.note(ctx, id, fmt.Sprintf("Dep #%d left out of the card: %v", d, err))

				continue
			}

			if err != nil {
				return nil, err
			}
		}

		out = append(out, d)
	}

	return out, nil
}

// stepActor is the role whose answer the step applies.
func stepActor(st *tracker.Step) string {
	if st.Step == tracker.StepTriage {
		return tracker.RoleSteward
	}

	return tracker.RoleLead
}

// blocked drops what the flow held of the issues that now wait.
func (r *Runner) blocked(ctx context.Context, blocks []int64) {
	for _, x := range blocks {
		r.forget(ctx, x)
	}

	r.wake()
}

// blockOthers makes the issues a groomed answer's blocks names wait for the issue.
func (r *Runner) blockOthers(ctx context.Context, st *tracker.Step, out *tracker.Output) error {
	if len(out.Blocks) == 0 {
		return nil
	}

	via := out.Deps
	if out.Groom != nil {
		via = slices.Concat(via, out.Groom.Deps)
	}

	if err := r.stopBlocked(ctx, st, out.Blocks, st.Item, via); err != nil {
		return err
	}

	why := fmt.Sprintf("the groom of #%d names it as a change that must land first", st.Item)
	if err := r.t.Block(ctx, st.Item, stepActor(st), why, out.Blocks, via); err != nil {
		return err
	}

	r.blocked(ctx, out.Blocks)

	return nil
}

// partVia are the deps of part k and of the earlier parts it follows, which the part it files waits on.
func partVia(items []tracker.NewItem, k int) []int64 {
	var (
		via   []int64
		seen  = map[int]bool{k: true}
		stack = []int{k}
	)

	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		via = append(via, items[p].Deps...)

		for _, pos := range items[p].Siblings {
			if pos >= 1 && pos <= len(items) && !seen[pos-1] {
				seen[pos-1] = true
				stack = append(stack, pos-1)
			}
		}
	}

	return via
}
