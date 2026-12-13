package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/store"
)

// A passed dep is one the user's Resume or a rewritten card left behind: no wait holds on it until it is named again.

func passedIn(ctx context.Context, q store.Querier, id int64) ([]int64, error) {
	var raw string

	err := q.QueryRowContext(ctx, `SELECT passed_deps FROM item WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("item %d passed deps: %w", id, err)
	}

	var passed []int64

	if err = json.Unmarshal([]byte(raw), &passed); err != nil {
		return nil, fmt.Errorf("item %d passed deps: %w", id, err)
	}

	return passed, nil
}

func (t *txn) passedDeps(ctx context.Context, id int64) ([]int64, error) {
	return passedIn(ctx, t.Tx, id)
}

func (t *txn) storePassed(ctx context.Context, id int64, passed []int64) error {
	slices.Sort(passed)

	raw, err := json.Marshal(append([]int64{}, slices.Compact(passed)...))
	if err != nil {
		return fmt.Errorf("item %d passed deps: %w", id, err)
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET passed_deps = ? WHERE id = ?`, string(raw), id); err != nil {
		return fmt.Errorf("item %d passed deps: %w", id, err)
	}

	return nil
}

// unpassed is the live deps of deps without the passed ones of id.
func (t *txn) unpassed(ctx context.Context, id int64, deps []int64) ([]int64, error) {
	passed, err := t.passedDeps(ctx, id)
	if err != nil {
		return nil, err
	}

	return t.liveWithout(ctx, id, deps, passed)
}

// PassWaited passes the deps an issue waiting on deps waits on; any other issue is left alone.
func (s *Store) PassWaited(ctx context.Context, id int64) error {
	return s.change(ctx, func(t *txn) error {
		var (
			st        State
			wait, ref string
		)

		err := t.QueryRowContext(ctx, `SELECT state, waiting_reason, waiting_ref FROM item WHERE id = ?`, id).Scan(&st, &wait, &ref)
		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if st != StateWaiting || wait != WaitDep {
			return nil
		}

		passed, err := t.passedDeps(ctx, id)
		if err != nil {
			return err
		}

		return t.storePassed(ctx, id, append(passed, refIDs(ref)...))
	})
}

// UnpassDeps takes the named deps and their successors out of the passed ones.
func (s *Store) UnpassDeps(ctx context.Context, id int64, deps []int64) error {
	if len(deps) == 0 {
		return nil
	}

	return s.change(ctx, func(t *txn) error { return t.unpass(ctx, id, deps) })
}

func (t *txn) unpass(ctx context.Context, id int64, deps []int64) error {
	passed, err := t.passedDeps(ctx, id)
	if err != nil || len(passed) == 0 {
		return err
	}

	named := map[int64]bool{}

	for queue := slices.Clone(deps); len(queue) > 0; queue = queue[1:] {
		d := queue[0]
		if d == id || named[d] {
			continue
		}

		named[d] = true

		next, serr := t.successors(ctx, d)
		if serr != nil {
			return serr
		}

		queue = append(queue, next...)
	}

	n := len(passed)

	passed = slices.DeleteFunc(passed, func(d int64) bool { return named[d] })
	if len(passed) == n {
		return nil
	}

	return t.storePassed(ctx, id, passed)
}

// passUnnamed passes each live dep of card that named does not hold and that is neither landed nor done.
func (t *txn) passUnnamed(ctx context.Context, id int64, card, named []int64) error {
	latest, _, err := t.latestGroom(ctx, id)
	if err != nil {
		return err
	}

	passed, err := t.passedDeps(ctx, id)
	if err != nil {
		return err
	}

	live, err := t.liveWithout(ctx, id, card, slices.Concat(latest.DroppedDeps, passed))
	if err != nil {
		return err
	}

	keep, err := t.liveDeps(ctx, id, named)
	if err != nil {
		return err
	}

	n := len(passed)

	for _, d := range live {
		if slices.Contains(keep, d) {
			continue
		}

		st, serr := t.depState(ctx, d, false)
		if serr != nil {
			return serr
		}

		if st != StateLanded && st != StateDone {
			passed = append(passed, d)
		}
	}

	if len(passed) == n {
		return nil
	}

	return t.storePassed(ctx, id, passed)
}

// KeptDeps is deps as they are when nothing is dropped or passed, else their live ones without both.
func (s *Store) KeptDeps(ctx context.Context, id int64, deps, dropped []int64) ([]int64, error) {
	passed, err := passedIn(ctx, s.db, id)
	if err != nil {
		return nil, err
	}

	gone := slices.Concat(dropped, passed)
	if len(gone) == 0 {
		return deps, nil
	}

	var live []int64

	err = s.change(ctx, func(t *txn) error {
		live, err = t.liveWithout(ctx, id, deps, gone)

		return err
	})

	return live, err
}

// Amend stores the groom of a taken item as a new version when it differs from the newest; the live deps join g.Deps,
// and a working or asking item with one open waits (dep). False when neither groom nor state changed.
func (s *Store) Amend(ctx context.Context, id int64, actor string, g *Groom, deps []int64) (bool, error) {
	return s.amendCard(ctx, id, actor, g, deps, false)
}

// Rewrite is Amend that first passes the open deps of g.Deps not named in deps.
func (s *Store) Rewrite(ctx context.Context, id int64, actor string, g *Groom, deps []int64) (bool, error) {
	return s.amendCard(ctx, id, actor, g, deps, true)
}

func (s *Store) amendCard(ctx context.Context, id int64, actor string, g *Groom, deps []int64, rewrite bool) (bool, error) {
	files, err := g.check(s.userLanguage())
	if err != nil {
		return false, err
	}

	g.Asks = slices.DeleteFunc(g.Asks, func(a string) bool { return strings.TrimSpace(a) == "" })

	var changed bool

	err = s.change(ctx, func(t *txn) error {
		if aerr := t.requireAmendable(ctx, id); aerr != nil {
			return aerr
		}

		if uerr := t.unpass(ctx, id, deps); uerr != nil {
			return uerr
		}

		if rewrite {
			if perr := t.passUnnamed(ctx, id, g.Deps, deps); perr != nil {
				return perr
			}
		}

		var aerr error

		changed, aerr = t.amend(ctx, id, actor, g, files, deps)

		return aerr
	})
	if err != nil {
		return false, err
	}

	return changed, nil
}

func (t *txn) amend(ctx context.Context, id int64, actor string, g *Groom, files []string, deps []int64) (bool, error) {
	passed, err := t.passedDeps(ctx, id)
	if err != nil {
		return false, err
	}

	gone := slices.Concat(g.DroppedDeps, passed)

	live, err := t.liveWithout(ctx, id, deps, gone)
	if err != nil {
		return false, err
	}

	if len(live) > 0 || len(passed) > 0 {
		if g.Deps, err = t.liveWithout(ctx, id, slices.Concat(g.Deps, live), gone); err != nil {
			return false, err
		}
	}

	stored, err := t.amendGroom(ctx, id, actor, g, files)
	if err != nil {
		return false, err
	}

	waits, err := t.waitOnAmended(ctx, id, actor, live)

	return stored || waits, err
}
