package taskitem

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func newStore(t *testing.T) *Store {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return New(db)
}

func TestAddLintsText(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	if _, err := s.Add(ctx, &Item{Task: "K-1", Text: "Поле неcommitted"}); err == nil {
		t.Error("a mixed word was stored")
	}

	if _, err := s.Add(ctx, &Item{Task: "K-1", Text: "Проверить у coder"}); err != nil {
		t.Errorf("clean text: %v", err)
	}

	open, err := s.Open(ctx, "K-1")
	if err != nil || len(open) != 1 {
		t.Errorf("open %+v, %v", open, err)
	}
}

func TestAddKeepsDeps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	res, err := s.db.ExecContext(ctx, `INSERT INTO item (created, updated, kind, category, origin, task, name, repo, title)
		VALUES (1, 1, 'part', '', 'task:K-1', 'K-1', 'api', 'g/api', 'Api')`)
	if err != nil {
		t.Fatal(err)
	}

	part, _ := res.LastInsertId()
	first, _ := s.Add(ctx, &Item{Task: "K-1", Text: "first"})

	second, err := s.Add(ctx, &Item{Task: "K-1", Text: "second", AfterParts: []int64{part}, AfterItems: []int64{first}})
	if err != nil {
		t.Fatal(err)
	}

	open, err := s.Open(ctx, "K-1")
	if err != nil || len(open) != 2 {
		t.Fatalf("open %+v, %v", open, err)
	}

	if got := open[1]; got.ID != second || !slices.Equal(got.AfterParts, []int64{part}) || !slices.Equal(got.AfterItems, []int64{first}) {
		t.Errorf("deps of the second item: %+v", got)
	}

	if len(open[0].AfterParts)+len(open[0].AfterItems) != 0 {
		t.Errorf("deps of the first item: %+v", open[0])
	}

	if _, err = s.Add(ctx, &Item{Task: "K-1", Text: "bad", AfterItems: []int64{999}}); err == nil {
		t.Error("an unknown Next item id was stored")
	}

	if _, err = s.db.ExecContext(ctx, `DELETE FROM task_item WHERE task_key = 'K-1'`); err != nil {
		t.Fatal(err)
	}

	var n int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM task_item_dep`).Scan(&n); err != nil || n != 0 {
		t.Errorf("deps left after the items went: %d, %v", n, err)
	}
}

func texts(items []Item) []string {
	out := make([]string, 0, len(items))
	for i := range items {
		out = append(out, items[i].Text)
	}

	return out
}

func TestStoreAddCloseList(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	a, _ := s.Add(ctx, &Item{Task: "K-1", Text: "plain"})
	b, _ := s.Add(ctx, &Item{Task: "K-1", Kind: KindRollout, Env: "prod", Service: "pictures", Part: "api", Text: "logs"})
	c, _ := s.Add(ctx, &Item{Task: "K-1", Text: "third"})
	other, _ := s.Add(ctx, &Item{Task: "K-2", Text: "other task"})

	if err := s.Close(ctx, "K-1", a, StateDone, ByPlanner, "merged"); err != nil {
		t.Fatal(err)
	}

	if err := s.Close(ctx, "K-1", c, StateDropped, ByUser, ""); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []struct {
		key string
		id  int64
	}{{"K-1", a}, {"K-1", other}, {"K-2", c}, {"K-1", 99}} {
		if err := s.Close(ctx, bad.key, bad.id, StateDone, ByPlanner, ""); !errors.Is(err, ErrNotOpen) {
			t.Errorf("close %s #%d: %v, want ErrNotOpen", bad.key, bad.id, err)
		}
	}

	all, _ := s.List(ctx, "K-1")
	if len(all) != 3 || all[0].State != StateDone || all[0].ClosedBy != ByPlanner || all[0].Why != "merged" || all[0].ClosedAt == 0 ||
		all[2].State != StateDropped || all[2].ClosedBy != ByUser {
		t.Fatalf("list %+v", all)
	}

	open, _ := s.Open(ctx, "K-1")
	if got := texts(open); !slices.Equal(got, []string{"logs"}) {
		t.Errorf("open %v", got)
	}

	roll, _ := s.Rollouts(ctx, "K-1")
	if len(roll) != 1 || roll[0].ID != b || roll[0].Env != "prod" || roll[0].Service != "pictures" || roll[0].Part != "api" {
		t.Errorf("rollouts %+v", roll)
	}

	if err := s.Close(ctx, "K-1", b, StateDone, ByPatrol, ""); err != nil {
		t.Fatal(err)
	}

	if roll, _ = s.Rollouts(ctx, "K-1"); len(roll) != 0 {
		t.Errorf("closed rollout item still listed: %+v", roll)
	}
}

func TestImportNext(t *testing.T) {
	t.Parallel()

	prose := "Goal.\n\n## Next\n\n<parts, in order>\n- [ ] open one\n  continues here\n- [x] ticked one\n" +
		"- [ ] rollout: prod pictures (api) — logs on,\n  no timeouts.\n- [ ] rollout: stage charts\nstray line\n\n## Done\n\ntext\n"

	items, rest := Import(prose)

	if rest != "Goal.\n\n## Done\n\ntext\n" {
		t.Errorf("rest %q", rest)
	}

	want := []Item{
		{Kind: KindPlain, Text: "open one continues here", State: StateOpen},
		{Kind: KindPlain, Text: "ticked one", State: StateDone, ClosedBy: ByPlanner},
		{Kind: KindRollout, Env: "prod", Service: "pictures", Part: "api", Text: "logs on, no timeouts.", State: StateOpen},
		{Kind: KindRollout, Env: "stage", Service: "charts", Text: "stray line", State: StateOpen},
	}

	if !reflect.DeepEqual(items, want) {
		t.Fatalf("items\n%+v\nwant\n%+v", items, want)
	}
}

func TestImportWithoutSection(t *testing.T) {
	t.Parallel()

	items, rest := Import("Goal.\n\n## Done\n")
	if items != nil || rest != "Goal.\n\n## Done\n" {
		t.Errorf("%+v %q", items, rest)
	}
}
