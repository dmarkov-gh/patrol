package tasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tracker"
)

// ErrPlannerRuns refuses what the task's running planner holds; the page shows it as the reason.
var ErrPlannerRuns = fmt.Errorf("%w: planner", tracker.ErrState)

var (
	// ErrItemWaits refuses to tick a Next item whose part or Next item is unfinished.
	ErrItemWaits = errors.New("item waits")
	// ErrUnknownDep refuses a dep that is no part or Next item of the task.
	ErrUnknownDep = errors.New("unknown dep")
)

// Items are the task's Next items in every state.
func (t *Tasks) Items(ctx context.Context, key string) ([]taskitem.Item, error) {
	return taskitem.New(t.db).List(ctx, key)
}

// AddItem files an open item on the task, renders the card and commits it.
func (t *Tasks) AddItem(ctx context.Context, key string, it *taskitem.Item) (int64, error) {
	it.Task = key

	if err := t.checkDeps(ctx, key, it); err != nil {
		return 0, err
	}

	id, err := taskitem.New(t.db).Add(ctx, it)
	if err != nil {
		return 0, err
	}

	return id, t.itemsChanged(ctx, key, "Add a Next item to "+key)
}

// checkDeps refuses a dep that is no part or Next item of the task.
func (t *Tasks) checkDeps(ctx context.Context, key string, it *taskitem.Item) error {
	if len(it.AfterParts)+len(it.AfterItems) == 0 {
		return nil
	}

	parts, err := t.partStore().Parts(ctx, key)
	if err != nil {
		return err
	}

	for _, id := range it.AfterParts {
		if !slices.ContainsFunc(parts, func(p tracker.Item) bool { return p.ID == id }) {
			return fmt.Errorf("%w: #%d is no part of %s", ErrUnknownDep, id, key)
		}
	}

	items, err := t.Items(ctx, key)
	if err != nil {
		return err
	}

	for _, id := range it.AfterItems {
		if !slices.ContainsFunc(items, func(x taskitem.Item) bool { return x.ID == id }) {
			return fmt.Errorf("%w: #%d is no Next item of %s", ErrUnknownDep, id, key)
		}
	}

	return nil
}

// Waits is what the item still waits on: its parts not finished and its Next items still open; a missing dep is no wait.
func (t *Tasks) Waits(ctx context.Context, key string, it *taskitem.Item) (parts []tracker.Item, items []int64, err error) {
	if len(it.AfterParts)+len(it.AfterItems) == 0 {
		return nil, nil, nil
	}

	parts, err = t.unfinished(ctx, it.AfterParts)
	if err != nil {
		return nil, nil, err
	}

	if len(it.AfterItems) == 0 {
		return parts, nil, nil
	}

	all, err := t.Items(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	for _, id := range it.AfterItems {
		if slices.ContainsFunc(all, func(x taskitem.Item) bool { return x.ID == id && x.State == taskitem.StateOpen }) {
			items = append(items, id)
		}
	}

	return parts, items, nil
}

// unfinished is the parts among ids still open and not merged.
func (t *Tasks) unfinished(ctx context.Context, ids []int64) ([]tracker.Item, error) {
	var out []tracker.Item

	for _, id := range ids {
		p, err := t.partStore().Get(ctx, id)
		if errors.Is(err, tracker.ErrNoItem) {
			continue
		}

		if err != nil {
			return nil, err
		}

		if p.Open() && p.SHA == "" {
			out = append(out, p)
		}
	}

	return out, nil
}

// CloseItem sets the task's open item to done or dropped, by who; done is refused while a dep is unfinished.
func (t *Tasks) CloseItem(ctx context.Context, key string, id int64, state, by, why string) error {
	if state == taskitem.StateDone && by != taskitem.ByPatrol {
		if err := t.itemReady(ctx, key, id); err != nil {
			return err
		}
	}

	if err := taskitem.New(t.db).Close(ctx, key, id, state, by, why); err != nil {
		return err
	}

	return t.itemsChanged(ctx, key, "Close a Next item of "+key)
}

// itemReady refuses the open item while it waits on an unfinished dep, naming each.
func (t *Tasks) itemReady(ctx context.Context, key string, id int64) error {
	items, err := t.Items(ctx, key)
	if err != nil {
		return err
	}

	i := slices.IndexFunc(items, func(x taskitem.Item) bool { return x.ID == id && x.State == taskitem.StateOpen })
	if i < 0 {
		return nil
	}

	parts, deps, err := t.Waits(ctx, key, &items[i])
	if err != nil {
		return err
	}

	var names []string

	for k := range parts {
		names = append(names, fmt.Sprintf("part %s (#%d)", cmp.Or(parts[k].Name, parts[k].Title), parts[k].ID))
	}

	for _, d := range deps {
		names = append(names, fmt.Sprintf("Next item #%d", d))
	}

	if len(names) == 0 {
		return nil
	}

	return fmt.Errorf("%w: %s Next item #%d waits for %s", ErrItemWaits, key, id, strings.Join(names, ", "))
}

func (t *Tasks) itemsChanged(ctx context.Context, key, message string) error {
	if err := t.cards.Render(ctx, key); err != nil && !errors.Is(err, card.ErrNoCard) {
		return err
	}

	t.commitWarn(ctx, key, message)

	return nil
}

// ItemsHeld refuses a change of the task's items by hand while its research chat is open or its planner runs.
func (t *Tasks) ItemsHeld(ctx context.Context, key string) error {
	if err := t.ChatLock(ctx, key); err != nil {
		return err
	}

	if t.sessions == nil {
		return nil
	}

	planner, err := t.sessions.Get(ctx, key)
	if err != nil || planner == nil || planner.Kind != session.KindPlanner || planner.State != session.StateRunning {
		return err
	}

	return fmt.Errorf("%w of %s is running: its Next items unlock when its turn ends", ErrPlannerRuns, key)
}
