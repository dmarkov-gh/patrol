package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// nextRef is the dep ref of a Next item, after the `#id` refs of parts.
const nextRef = "next:"

// waitAfter has the part wait on the spec's after parts not yet merged and its after_items still open.
func (t *txn) waitAfter(ctx context.Context, id int64, actor, task string, spec *PartSpec, byName map[string]int64) error {
	var open []string

	for _, n := range spec.After {
		dep, ok := byName[n]
		if !ok {
			return invalid("part waits for %s, which the task lacks", n)
		}

		st, err := t.mergedState(ctx, dep)
		if err != nil {
			return err
		}

		if st != StateMerged {
			open = append(open, fmt.Sprintf("#%d", dep))
		}
	}

	next, err := t.openNext(ctx, task, spec.AfterItems)
	if err != nil {
		return err
	}

	if open = append(open, next...); len(open) == 0 {
		return nil
	}

	return t.setState(ctx, id, actor, StateWaiting, Waiting{Reason: WaitDep, Ref: strings.Join(open, " ")})
}

// openNext is the `next:N` refs of the task's Next items among ids still open; a closed or missing one is no wait.
func (t *txn) openNext(ctx context.Context, task string, ids []int64) ([]string, error) {
	var out []string

	for _, n := range ids {
		var open bool

		err := t.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task_item WHERE id = ? AND task_key = ? AND state = 'open')`,
			n, task).Scan(&open)
		if err != nil {
			return nil, fmt.Errorf("next item %d of %s: %w", n, task, err)
		}

		if open {
			out = append(out, fmt.Sprintf("%s%d", nextRef, n))
		}
	}

	return out, nil
}

// mergedState is the part's state, StateMerged once its MR merged: a done part, or an open one with its merge commit.
func (t *txn) mergedState(ctx context.Context, id int64) (State, error) {
	var (
		st  State
		sha string
	)

	err := t.QueryRowContext(ctx, `SELECT state, sha FROM item WHERE id = ?`, id).Scan(&st, &sha)
	if errors.Is(err, sql.ErrNoRows) {
		return State(depMissing), nil
	}

	if err != nil {
		return "", fmt.Errorf("part %d: %w", id, err)
	}

	if st == StateDone || sha != "" && st != StateWontfix {
		return StateMerged, nil
	}

	return st, nil
}

// releaseParts moves each part waiting on parts to new once all are merged, or to the user once the rest are wontfix
// or deleted; it returns those deps.
func (t *txn) releaseParts(ctx context.Context, apply bool) (stuck []Blocked, moves bool, err error) {
	waiters, err := t.waiters(ctx, KindPart)
	if err != nil {
		return nil, false, err
	}

	for _, w := range waiters {
		m, blocked, rerr := t.releasePart(ctx, w)
		if rerr == nil && m != nil {
			if !apply {
				return nil, true, nil
			}

			rerr = m()
		}

		if rerr != nil {
			return nil, false, rerr
		}

		stuck = append(stuck, blocked...)
	}

	return stuck, false, nil
}

// unmerged is the refs of the spec's deps not done, those of them that never will be, and a text for each of those.
func (t *txn) unmerged(
	ctx context.Context, id int64, task string, spec *PartSpec, byName map[string]int64,
) (open []string, blocked []Blocked, why []string, err error) {
	for _, n := range spec.After {
		st, dep := State(depMissing), byName[n]

		if _, ok := byName[n]; ok {
			if st, err = t.mergedState(ctx, dep); err != nil {
				return nil, nil, nil, err
			}
		}

		if st == StateMerged {
			continue
		}

		open = append(open, fmt.Sprintf("#%d", dep))

		if st == StateWontfix || string(st) == depMissing {
			label := fmt.Sprintf("#%d", dep)
			if dep == 0 {
				label = n
			}

			blocked = append(blocked, Blocked{ID: id, Dep: dep, State: st})
			why = append(why, fmt.Sprintf("%s, which is %s", label, st))
		}
	}

	next, err := t.openNext(ctx, task, spec.AfterItems)

	return append(open, next...), blocked, why, err
}

func (t *txn) releasePart(ctx context.Context, w waiter) (waitMove, []Blocked, error) {
	var spec PartSpec
	if err := t.latestInto(ctx, w.id, DocSpec, &spec); err != nil {
		return nil, nil, err
	}

	byName, err := t.partNames(ctx, w.task)
	if err != nil {
		return nil, nil, err
	}

	open, blocked, why, err := t.unmerged(ctx, w.id, w.task, &spec, byName)
	if err != nil {
		return nil, nil, err
	}

	to := func(state State, wait Waiting) waitMove {
		return func() error { return t.setState(ctx, w.id, RolePatrol, state, wait) }
	}

	switch want := strings.Join(open, " "); {
	case want == "":
		return to(StateNew, Waiting{}), nil, nil
	case len(blocked) == len(open):
		ref := stuckPrefix + strings.Join(why, "; "+stuckPrefix)

		return to(StateWaiting, Waiting{Reason: WaitUserAction, Ref: ref}), blocked, nil
	case want != w.ref:
		return to(StateWaiting, Waiting{Reason: WaitDep, Ref: want}), blocked, nil
	}

	return nil, blocked, nil
}

const stuckPrefix = "waiting on "

// stuckOnDeps reports a part waiting for the user because its deps are wontfix or deleted.
func stuckOnDeps(i *Item) bool {
	return i.State == StateWaiting && i.Waiting.Reason == WaitUserAction && strings.HasPrefix(i.Waiting.Ref, stuckPrefix)
}
