package tasks

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/taskitem"
	"patrol/internal/tracker"
)

// itemsFixture is a task DEMO-1 with a card and one part api.
func itemsFixture(t *testing.T, keys ...string) (tk *Tasks, part int64) {
	t.Helper()

	tk, _ = setupJira(t, map[string]string{})
	ctx := t.Context()

	for _, k := range append([]string{"DEMO-1"}, keys...) {
		if err := tk.cards.Create(ctx, &card.Card{Key: k, Title: "t", Status: "In Progress"}, "## Next\n"); err != nil {
			t.Fatal(err)
		}
	}

	ids, err := tk.partStore().FileParts(ctx, "DEMO-1", "planner", []tracker.PartSpec{spec("api")})
	if err != nil {
		t.Fatal(err)
	}

	return tk, ids[0]
}

// A Next item waiting on a part is ticked once the part is merged, done or closed by hand; dropping is always allowed.
func TestCloseItemRefusedWhilePartOpen(t *testing.T) {
	t.Parallel()

	tk, part := itemsFixture(t)
	ctx := t.Context()

	add := func() int64 {
		id, err := tk.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "after api", AfterParts: []int64{part}})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	first := add()

	err := tk.CloseItem(ctx, "DEMO-1", first, taskitem.StateDone, taskitem.ByUser, "")
	if !errors.Is(err, ErrItemWaits) || !strings.Contains(err.Error(), fmt.Sprintf("part api (#%d)", part)) {
		t.Fatalf("done while the part is open: %v", err)
	}

	if err = tk.CloseItem(ctx, "DEMO-1", first, taskitem.StateDropped, taskitem.ByUser, ""); err != nil {
		t.Fatalf("drop while the part is open: %v", err)
	}

	for name, set := range map[string]string{
		"done":    `UPDATE item SET state = 'done' WHERE id = ?`,
		"wontfix": `UPDATE item SET state = 'wontfix' WHERE id = ?`,
		"merged":  `UPDATE item SET sha = 'abc' WHERE id = ?`,
	} {
		id := add()

		if err = tk.CloseItem(ctx, "DEMO-1", id, taskitem.StateDone, taskitem.ByUser, ""); !errors.Is(err, ErrItemWaits) {
			t.Fatalf("%s: done before the part settles: %v", name, err)
		}

		if _, err = tk.db.ExecContext(ctx, set, part); err != nil {
			t.Fatal(err)
		}

		if err = tk.CloseItem(ctx, "DEMO-1", id, taskitem.StateDone, taskitem.ByUser, ""); err != nil {
			t.Errorf("%s: done after the part settles: %v", name, err)
		}

		if _, err = tk.db.ExecContext(ctx, `UPDATE item SET state = 'new', sha = '' WHERE id = ?`, part); err != nil {
			t.Fatal(err)
		}
	}
}

// patrol's own close of a rollout item ignores deps.
func TestCloseItemByPatrolIgnoresDeps(t *testing.T) {
	t.Parallel()

	tk, part := itemsFixture(t)
	ctx := t.Context()

	id, err := tk.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "roll", AfterParts: []int64{part}})
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.CloseItem(ctx, "DEMO-1", id, taskitem.StateDone, taskitem.ByPatrol, ""); err != nil {
		t.Fatal(err)
	}
}

// A Next item waiting on another Next item is ticked once that one is done or dropped.
func TestCloseItemRefusedWhileItemOpen(t *testing.T) {
	t.Parallel()

	tk, _ := itemsFixture(t)
	ctx := t.Context()

	for _, closing := range []string{taskitem.StateDone, taskitem.StateDropped} {
		first, err := tk.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "first"})
		if err != nil {
			t.Fatal(err)
		}

		second, err := tk.AddItem(ctx, "DEMO-1", &taskitem.Item{Text: "second", AfterItems: []int64{first}})
		if err != nil {
			t.Fatal(err)
		}

		err = tk.CloseItem(ctx, "DEMO-1", second, taskitem.StateDone, taskitem.ByUser, "")
		if !errors.Is(err, ErrItemWaits) || !strings.Contains(err.Error(), fmt.Sprintf("Next item #%d", first)) {
			t.Fatalf("%s: done while #%d is open: %v", closing, first, err)
		}

		if err = tk.CloseItem(ctx, "DEMO-1", first, closing, taskitem.ByUser, ""); err != nil {
			t.Fatal(err)
		}

		if err = tk.CloseItem(ctx, "DEMO-1", second, taskitem.StateDone, taskitem.ByUser, ""); err != nil {
			t.Errorf("%s: done after #%d closed: %v", closing, first, err)
		}
	}
}

// An item's deps are the task's own parts and Next items.
func TestAddItemUnknownDep(t *testing.T) {
	t.Parallel()

	tk, part := itemsFixture(t, "DEMO-2")
	ctx := t.Context()

	other, err := tk.AddItem(ctx, "DEMO-2", &taskitem.Item{Text: "elsewhere"})
	if err != nil {
		t.Fatal(err)
	}

	for name, it := range map[string]taskitem.Item{
		"no part":         {Text: "x", AfterParts: []int64{999}},
		"part of another": {Text: "x", AfterParts: []int64{part}},
		"no item":         {Text: "x", AfterItems: []int64{999}},
		"item of another": {Text: "x", AfterItems: []int64{other}},
	} {
		task := "DEMO-1"
		if name == "part of another" {
			task = "DEMO-2"
		}

		if _, err = tk.AddItem(ctx, task, &it); !errors.Is(err, ErrUnknownDep) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A design's after_items name Next items of the task, and no part and Next item wait for each other.
func TestDesignNextDeps(t *testing.T) {
	t.Parallel()

	parts := []tracker.Item{{ID: 7, Kind: tracker.KindPart, Name: "old", State: tracker.StateWorking}}
	open := func(id int64, parts, items []int64) taskitem.Item {
		return taskitem.Item{ID: id, State: taskitem.StateOpen, AfterParts: parts, AfterItems: items}
	}

	withItems := func(name string, after []string, items ...int64) tracker.PartSpec {
		s := spec(name, after...)
		s.AfterItems = items

		return s
	}

	one, onePart := []int64{7}, []tracker.PartSpec{withItems("old", nil, 1)}
	closed := taskitem.Item{ID: 1, State: taskitem.StateDone, AfterParts: one}

	for name, tc := range map[string]struct {
		parts []tracker.PartSpec
		items []taskitem.Item
		bad   bool
	}{
		"valid":               {[]tracker.PartSpec{withItems("a", nil, 1)}, []taskitem.Item{open(1, nil, nil)}, false},
		"unknown id":          {[]tracker.PartSpec{withItems("a", nil, 2)}, []taskitem.Item{open(1, nil, nil)}, true},
		"item waits for part": {[]tracker.PartSpec{withItems("a", nil, 1)}, []taskitem.Item{open(1, one, nil)}, false},
		"part item part":      {onePart, []taskitem.Item{open(1, one, nil)}, true},
		"through part after": {[]tracker.PartSpec{withItems("a", nil, 1), withItems("old", []string{"a"})},
			[]taskitem.Item{open(1, one, nil)}, true},
		"items then part":        {onePart, []taskitem.Item{open(1, nil, []int64{2}), open(2, one, nil)}, true},
		"closed item is no wait": {onePart, []taskitem.Item{closed}, false},
	} {
		err := checkNextDeps(&Design{Parts: tc.parts}, parts, tc.items)
		if tc.bad != errors.Is(err, ErrDesign) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
