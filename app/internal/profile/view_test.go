package profile_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"patrol/internal/profile"
)

const partialCapture = "20261121T002000Z-slow-board"

func copied(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata")); err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestOpenAgainstOlder(t *testing.T) {
	t.Parallel()

	dir := copied(t)

	o, err := profile.Open(dir, newCapture)
	if err != nil {
		t.Fatal(err)
	}

	cur, prev := load(t, newCapture), load(t, oldCapture)

	if o.Name != newCapture || o.Reason != "slow-board" || o.At == "" {
		t.Errorf("opened %+v", o)
	}

	if want := (profile.Entry{Name: oldCapture, At: prev.At, Reason: prev.Reason}); o.Against == nil || *o.Against != want {
		t.Errorf("against %+v, want %+v", o.Against, want)
	}

	if want := profile.Diff(cur, prev); !reflect.DeepEqual(o.Pools, want) {
		t.Errorf("pools %+v, want %+v", o.Pools, want)
	}

	checkGroups(t, o, cur)
}

func checkGroups(t *testing.T, o *profile.Opened, cur *profile.Capture) {
	t.Helper()

	if want := profile.Groups(cur.Goroutines); !reflect.DeepEqual(o.Groups, want) {
		t.Errorf("groups %+v, want %+v", o.Groups, want)
	}

	if len(o.Groups) == 0 || !o.Groups[0].DBWait {
		t.Errorf("first group is not the database wait: %+v", o.Groups)
	}
}

func TestOpenOldest(t *testing.T) {
	t.Parallel()

	o, err := profile.Open(copied(t), oldCapture)
	if err != nil {
		t.Fatal(err)
	}

	if o.Against != nil || o.Pools == nil || o.Groups == nil || len(o.Pools) == 0 {
		t.Fatalf("opened %+v", o)
	}

	for _, d := range o.Pools {
		if d.Prev != 0 || d.Delta != 0 {
			t.Errorf("%+v has Prev or Delta", d)
		}
	}
}

func TestOpenUnknownName(t *testing.T) {
	t.Parallel()

	dir := copied(t)

	for _, name := range []string{"nope", "", "..", "../x", oldCapture + "/..", filepath.Join("..", oldCapture)} {
		if _, err := profile.Open(dir, name); !errors.Is(err, profile.ErrNoCapture) {
			t.Errorf("Open(%q) = %v, want ErrNoCapture", name, err)
		}
	}

	if _, err := profile.Open(filepath.Join(dir, "none"), newCapture); !errors.Is(err, profile.ErrNoCapture) {
		t.Errorf("missing dir: %v", err)
	}
}

// addPartials adds two captures newer than the testdata ones: one without metrics.json and one with a cut one.
func addPartials(t *testing.T, dir string) {
	t.Helper()

	for _, name := range []string{partialCapture, "20261121T003000Z-slow-board"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o750); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "20261121T003000Z-slow-board", "metrics.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEntriesSkipsPartial(t *testing.T) {
	t.Parallel()

	dir := copied(t)
	addPartials(t, dir)

	list, err := profile.Entries(dir)
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(list))
	for _, e := range list {
		names = append(names, e.Name)
	}

	if !slices.Equal(names, []string{newCapture, oldCapture}) || list[0].Reason != "slow-board" || list[0].At == "" {
		t.Fatalf("entries %+v", list)
	}

	if o, err := profile.Open(dir, newCapture); err != nil || o.Against == nil || o.Against.Name != oldCapture {
		t.Errorf("open against %+v, %v", o, err)
	}

	if _, err := profile.Open(dir, partialCapture); !errors.Is(err, profile.ErrNoCapture) {
		t.Errorf("open partial: %v", err)
	}
}

func TestStore(t *testing.T) {
	t.Parallel()

	s := profile.Store(copied(t))

	list, err := s.Entries()
	if err != nil || len(list) != 2 || list[0].Name != newCapture {
		t.Fatalf("entries %+v, %v", list, err)
	}

	if o, err := s.Open(newCapture); err != nil || o.Against == nil {
		t.Errorf("open %+v, %v", o, err)
	}

	if _, err := s.Open(".."); !errors.Is(err, profile.ErrNoCapture) {
		t.Errorf("open ..: %v", err)
	}
}

func TestEntriesMissingDir(t *testing.T) {
	t.Parallel()

	list, err := profile.Entries(filepath.Join(t.TempDir(), "none"))
	if err != nil || list == nil || len(list) != 0 {
		t.Errorf("missing dir: %v, %v", list, err)
	}
}

func TestPairOutOfRange(t *testing.T) {
	t.Parallel()

	dir := copied(t)

	for _, n := range []int{0, 3} {
		if _, _, err := profile.Pair(dir, n); !errors.Is(err, profile.ErrNoCapture) {
			t.Errorf("Pair(%d) = %v, want ErrNoCapture", n, err)
		}
	}

	cur, prev, err := profile.Pair(dir, 2)
	if err != nil || cur.Name != oldCapture || prev != nil {
		t.Errorf("oldest: %v, %v, %v", cur, prev, err)
	}

	if cur, prev, err = profile.Pair(dir, 1); err != nil || cur.Name != newCapture || prev == nil || prev.Name != oldCapture {
		t.Errorf("newest: %v, %v, %v", cur, prev, err)
	}
}
