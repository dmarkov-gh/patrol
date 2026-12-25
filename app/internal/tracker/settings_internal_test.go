package tracker

import (
	"slices"
	"testing"
)

func started(t *testing.T, s *Store, rows ...Setting) {
	t.Helper()

	if err := s.ConfigStarted(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
}

// changes are the journaled changes of the sections, oldest first, without their time.
func changes(t *testing.T, s *Store, limit int, sections ...string) []SettingChange {
	t.Helper()

	out, err := s.SettingChanges(t.Context(), sections, limit)
	if err != nil {
		t.Fatal(err)
	}

	for i := range out {
		out[i].At = 0
	}

	slices.Reverse(out)

	return out
}

func TestConfigStarted(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	cpus := Setting{Section: "issues", Key: "cpus", Value: "0"}
	gone := Setting{Section: "issues", Key: "gone", Value: "a", Set: true}

	started(t, s, cpus, gone, Setting{Section: "issues", Key: "old_default", Value: "1"})
	started(t, s, cpus, gone, Setting{Section: "issues", Key: "old_default", Value: "1"})

	if got := changes(t, s, 10, "issues"); len(got) != 0 {
		t.Fatalf("first start and equal restart journaled %+v", got)
	}

	cpus.Value, cpus.Set = "5", true

	started(t, s, cpus, Setting{Section: "issues", Key: "new_default", Value: "2"},
		Setting{Section: "issues", Key: "added", Value: "b", Set: true})

	want := []SettingChange{
		{Section: "issues", Key: "added", New: "b", Source: "set"},
		{Section: "issues", Key: "cpus", Old: "0", New: "5", Source: "set"},
		{Section: "issues", Key: "gone", Old: "a", Source: "default"},
	}
	if got := changes(t, s, 10, "issues"); !slices.Equal(got, want) {
		t.Errorf("changes %+v, want %+v", got, want)
	}
}

func TestSettingChanges(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	rows := func(v string) []Setting {
		return []Setting{{Section: "app", Key: "a", Value: v}, {Section: "issues", Key: "b", Value: v},
			{Section: "machine", Key: "c", Value: v}}
	}

	for _, v := range []string{"1", "2", "3"} {
		started(t, s, rows(v)...)
	}

	want := []SettingChange{
		{Section: "issues", Key: "b", Old: "2", New: "3", Source: "default"},
		{Section: "machine", Key: "c", Old: "2", New: "3", Source: "default"},
	}
	if got := changes(t, s, 2, "issues", "machine"); !slices.Equal(got, want) {
		t.Errorf("changes %+v, want %+v", got, want)
	}
}
