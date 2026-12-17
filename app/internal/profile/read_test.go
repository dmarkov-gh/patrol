package profile_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/profile"
)

const (
	oldCapture = "20261120T234900Z-slow-board"
	newCapture = "20261121T001500Z-slow-board"
)

func load(t *testing.T, name string) *profile.Capture {
	t.Helper()

	c, err := profile.Load(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func TestGroupsDBWaitFirst(t *testing.T) {
	t.Parallel()

	groups := profile.Groups(load(t, newCapture).Goroutines)
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3: %+v", len(groups), groups)
	}

	if g := groups[0]; !g.DBWait || g.Count != 2 || g.Wait != "select" {
		t.Errorf("first group = %+v, want the database wait with count 2", g)
	}

	if g := groups[1]; g.DBWait || g.Count != 3 {
		t.Errorf("second group = %+v, want the count-3 group", g)
	}
}

func TestGroupsLabelledHeader(t *testing.T) {
	t.Parallel()

	const body = "\na.run()\n\ta.go:1 +0x1"

	dump := "goroutine 7 [chan receive] {task: events/play}:" + body + "\n\n" +
		"goroutine 8 [chan receive] {\"task\":\"web/stream\"}:" + body + "\n\n" +
		"goroutine 9 [chan receive]:" + body

	groups := profile.Groups(dump)
	tasks := make([]string, 0, len(groups))

	for _, g := range groups {
		if g.Count != 1 || g.Wait != "chan receive" {
			t.Errorf("group = %+v, want one goroutine waiting on chan receive", g)
		}

		tasks = append(tasks, g.Task)
	}

	if want := []string{"events/play", "web/stream", ""}; !slices.Equal(tasks, want) {
		t.Errorf("group tasks = %q, want %q", tasks, want)
	}
}

func TestDiffAgainstPrevious(t *testing.T) {
	t.Parallel()

	cur := load(t, newCapture)

	got := map[string]profile.PoolDiff{}
	for _, d := range profile.Diff(cur, load(t, oldCapture)) {
		got[d.Pool+"/"+d.Field] = d
	}

	if d := got["writer/InUse"]; d.Cur != 1 || d.Prev != 0 || d.Delta != 1 {
		t.Errorf("writer InUse = %+v", d)
	}

	if d := got["writer/WaitCount"]; d.Cur != 25 || d.Prev != 10 || d.Delta != 15 {
		t.Errorf("writer WaitCount = %+v", d)
	}

	if d := got["read/InUse"]; d.Delta != 1 {
		t.Errorf("read InUse = %+v", d)
	}
}

func TestDiffWithoutPrevious(t *testing.T) {
	t.Parallel()

	rows := profile.Diff(load(t, newCapture), nil)
	if len(rows) != 10 {
		t.Errorf("rows = %d, want 10", len(rows))
	}

	for _, d := range rows {
		if d.Prev != 0 || d.Delta != 0 {
			t.Errorf("%+v has Prev or Delta", d)
		}
	}
}

func TestListNewestFirst(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, n := range []string{"20260101T000000Z-a", "20260301T000000Z-b", "20260201T000000Z-c"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o750); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "99-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := profile.List(dir)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"20260301T000000Z-b", "20260201T000000Z-c", "20260101T000000Z-a"}; !slices.Equal(got, want) {
		t.Errorf("List = %v, want %v", got, want)
	}
}

func TestListMissingDir(t *testing.T) {
	t.Parallel()

	if got, err := profile.List(filepath.Join(t.TempDir(), "none")); err != nil || len(got) != 0 {
		t.Errorf("missing dir: %v, %v", got, err)
	}
}
