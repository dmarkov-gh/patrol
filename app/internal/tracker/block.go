package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var depRef = regexp.MustCompile(`#(\d+)`)

// DepsOf are the issues the issues ids wait on as deps, and those deps' own, as list holds their waits.
func DepsOf(list []Item, ids []int64) []int64 {
	var deps []int64

	for next := slices.Clone(ids); len(next) > 0; next = next[1:] {
		k := slices.IndexFunc(list, func(i Item) bool { return i.ID == next[0] })
		if k < 0 || list[k].State != StateWaiting || list[k].Waiting.Reason != WaitDep {
			continue
		}

		for _, m := range depRef.FindAllStringSubmatch(list[k].Waiting.Ref, -1) {
			if id, perr := strconv.ParseInt(m[1], 10, 64); perr == nil && !slices.Contains(deps, id) && !slices.Contains(ids, id) {
				deps, next = append(deps, id), append(next, id)
			}
		}
	}

	return deps
}

// Blockable refuses a blocks issue that may not wait for dep, an issue or a part to be filed (0) whose deps include via.
func (s *Store) Blockable(ctx context.Context, blocks []int64, dep int64, via []int64) error {
	return s.change(ctx, func(t *txn) error {
		for _, x := range blocks {
			if err := t.blockable(ctx, x, dep, via); err != nil {
				return err
			}
		}

		return nil
	})
}

// Block makes each open issue of blocks wait for dep, all or nothing; via are the deps dep is about to get.
func (s *Store) Block(ctx context.Context, dep int64, actor, why string, blocks, via []int64) error {
	if !slices.Contains(authors(), actor) {
		return invalid("author %q", actor)
	}

	return s.change(ctx, func(t *txn) error {
		for _, x := range blocks {
			if err := t.blockOn(ctx, x, dep, via, actor, why); err != nil {
				return err
			}
		}

		return nil
	})
}

// blockOn makes the open issue x wait for dep and comments it on x.
func (t *txn) blockOn(ctx context.Context, x, dep int64, via []int64, actor, why string) error {
	if err := t.blockable(ctx, x, dep, via); err != nil {
		return err
	}

	if err := t.waitOn(ctx, x, dep, actor); err != nil {
		return err
	}

	_, err := t.addKindedComment(ctx, x, actor, CmtDep, []int64{dep}, fmt.Sprintf("Waits for #%d: %s", dep, why), 0)

	return err
}

// waitOn adds dep to the wait of x, or to its groom.
func (t *txn) waitOn(ctx context.Context, x, dep int64, actor string) error {
	st, err := t.state(ctx, x)
	if err != nil {
		return err
	}

	ungroomed, err := t.waitsUngroomed(ctx, x)
	if err != nil {
		return err
	}

	g, groomed, err := t.groomInForce(ctx, x)
	if err != nil {
		return err
	}

	if ungroomed || st == StateNew && !groomed {
		return t.waitAlso(ctx, x, dep)
	}

	if rerr := t.requireAmendable(ctx, x); rerr != nil {
		return rerr
	}

	if uerr := t.unpass(ctx, x, []int64{dep}); uerr != nil {
		return uerr
	}

	var raw string
	if err = t.QueryRowContext(ctx, `SELECT files FROM item WHERE id = ?`, x).Scan(&raw); err != nil {
		return fmt.Errorf("item %d: %w", x, err)
	}

	var files []string
	if err = json.Unmarshal([]byte(raw), &files); err != nil {
		return fmt.Errorf("item %d files: %w", x, err)
	}

	_, err = t.amend(ctx, x, actor, &g, files, []int64{dep})

	return err
}

// blockable refuses an issue that is no other open issue, one past its code step and one that dep reaches by its deps.
func (t *txn) blockable(ctx context.Context, x, dep int64, via []int64) error {
	if x == dep {
		return invalid("#%d cannot wait for itself", x)
	}

	kind, st, err := t.kindState(ctx, x)
	if err != nil {
		return err
	}

	if kind != KindIssue || !(&Item{State: st}).Open() {
		return fmt.Errorf("%w: #%d is no open issue", ErrState, x)
	}

	past, err := t.pastCode(ctx, x, st)
	if err != nil {
		return err
	}

	if past {
		return fmt.Errorf("%w: #%d is past its code step, a dep would hold nothing", ErrState, x)
	}

	start := slices.Clone(via)

	if dep != 0 {
		own, derr := t.depsOf(ctx, dep)
		if derr != nil {
			return derr
		}

		start = append(start, own...)
	}

	if start, err = t.liveDeps(ctx, 0, start); err != nil {
		return err
	}

	path, err := t.depPath(ctx, start, x)
	if err != nil || path == nil {
		return err
	}

	next := "the part to be filed"
	if dep != 0 {
		next = fmt.Sprintf("#%d", dep)
	}

	return cycleError(append([]string{fmt.Sprintf("#%d", x), next}, issueRefs(path)...))
}

// ErrDepCycle is a dep that would make issues wait for each other.
var ErrDepCycle = errors.New("dep cycle")

func cycleError(path []string) error {
	return fmt.Errorf("%w: %w: %s", ErrInvalid, ErrDepCycle, strings.Join(path, " → "))
}

func issueRefs(ids []int64) []string {
	out := make([]string, len(ids))
	for k, id := range ids {
		out[k] = fmt.Sprintf("#%d", id)
	}

	return out
}

// RefuseCycle refuses deps of id that wait for id themselves, directly or through other issues.
func (s *Store) RefuseCycle(ctx context.Context, id int64, deps []int64) error {
	return s.change(ctx, func(t *txn) error { return t.refuseCycle(ctx, id, deps) })
}

func (t *txn) refuseCycle(ctx context.Context, id int64, deps []int64) error {
	if slices.Contains(deps, id) {
		return invalid("an item cannot depend on itself")
	}

	live, err := t.liveDeps(ctx, id, deps)
	if err != nil {
		return err
	}

	path, err := t.depPath(ctx, live, id)
	if err != nil || path == nil {
		return err
	}

	return cycleError(issueRefs(append([]int64{id}, path...)))
}

// requireDroppable is nil when dep ended without being done, is gone or waits for id.
func (t *txn) requireDroppable(ctx context.Context, id, dep int64) error {
	stuck := t.requireStuck(ctx, dep)
	if !errors.Is(stuck, ErrInvalid) {
		return stuck
	}

	path, err := t.depPath(ctx, []int64{dep}, id)
	if err != nil || path != nil {
		return err
	}

	return stuck
}

// waitCycles has one entry per cycle among the waiting refs, on its smallest issue.
func waitCycles(refs map[int64][]int64) []Blocked {
	var out []Blocked

	for _, id := range slices.Sorted(maps.Keys(refs)) {
		from := map[int64]int64{}

		queue := []int64{id}
		for found := false; !found && len(queue) > 0; queue = queue[1:] {
			for _, d := range refs[queue[0]] {
				if d == id {
					path := []int64{id}
					for n := queue[0]; n != id; n = from[n] {
						path = append(path, n)
					}

					path = append(path, id)
					slices.Reverse(path)
					out = append(out, Blocked{ID: id, Dep: path[1], State: StateWaiting, Cycle: strings.Join(issueRefs(path), " → ")})
					found = true

					break
				}

				if _, seen := from[d]; !seen && d > id {
					from[d] = queue[0]
					queue = append(queue, d)
				}
			}
		}
	}

	return out
}

// pastCode is whether the issue landed or ended a code step done.
func (t *txn) pastCode(ctx context.Context, id int64, st State) (bool, error) {
	if st == StateLanded {
		return true, nil
	}

	var done bool

	err := t.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM item_step WHERE item = ? AND step = ? AND result = ?)`,
		id, StepCode, ResDone).Scan(&done)
	if err != nil {
		return false, fmt.Errorf("steps of #%d: %w", id, err)
	}

	return done, nil
}

// depPath is the shortest chain from one of from down the deps of open, unlanded issues to target; nil when none.
func (t *txn) depPath(ctx context.Context, from []int64, target int64) ([]int64, error) {
	parent := map[int64]int64{}
	queue := slices.Clone(from)

	for _, d := range from {
		parent[d] = 0
	}

	for ; len(queue) > 0; queue = queue[1:] {
		d := queue[0]
		if d == target {
			var path []int64
			for n := d; n != 0; n = parent[n] {
				path = append(path, n)
			}

			slices.Reverse(path)

			return path, nil
		}

		next, err := t.heldBy(ctx, d)
		if err != nil {
			return nil, err
		}

		for _, n := range next {
			if _, seen := parent[n]; !seen {
				parent[n] = d
				queue = append(queue, n)
			}
		}
	}

	return nil, nil
}

// heldBy is the live deps of d, none once it landed or closed.
func (t *txn) heldBy(ctx context.Context, d int64) ([]int64, error) {
	st, err := t.state(ctx, d)
	if errors.Is(err, ErrNoItem) || err == nil && (st == StateLanded || !(&Item{State: st}).Open()) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	deps, err := t.depsOf(ctx, d)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return t.liveDeps(ctx, d, deps)
}
