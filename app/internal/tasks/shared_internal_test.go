package tasks

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func shareTasks(t *testing.T) *Tasks {
	t.Helper()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return &Tasks{paths: &paths.Paths{Work: filepath.Join(dir, "work")}, db: db, now: func() time.Time { return time.Unix(100, 0) }}
}

func TestShare(t *testing.T) {
	t.Parallel()
	tk := shareTasks(t)

	names, err := tk.Share(t.Context(), "K-1", WhoPlanner, "the mockup", []SharedBlob{{Name: "../a b.png", Data: []byte("x")}, {Name: "a b.png"}})
	if err != nil || len(names) != 2 || names[0] != "100-planner-a_b.png" || names[1] != "100-planner-2-a_b.png" {
		t.Fatalf("names %q: %v", names, err)
	}

	checkShared(t, tk, names[0])
}

func checkShared(t *testing.T, tk *Tasks, first string) {
	t.Helper()

	want := SharedFile{Name: first, Who: WhoPlanner, At: 100, Size: 1, Image: true}
	if got := tk.Shared("K-1"); len(got) != 2 || !slices.Contains(got, want) {
		t.Fatalf("shared %+v", got)
	}

	if tk.SharedPath("K-1", "../task.md") != "" || tk.SharedPath("K-1", first) == "" {
		t.Fatal("shared path check")
	}

	ev, err := tk.Journal(t.Context(), "K-1", 5)
	if err != nil || len(ev) != 1 || ev[0].Kind != EventShare || ev[0].Text != "the mockup" {
		t.Fatalf("journal %+v: %v", ev, err)
	}
}

func TestShareRefused(t *testing.T) {
	t.Parallel()
	tk := shareTasks(t)

	for _, c := range []struct {
		who, text string
		blobs     []SharedBlob
	}{
		{"boss", "x", nil},
		{WhoYou, "", nil},
		{WhoYou, "x", []SharedBlob{{Name: "big", Data: make([]byte, MaxShared+1)}}},
	} {
		if _, err := tk.Share(t.Context(), "K-1", c.who, c.text, c.blobs); err == nil {
			t.Errorf("%s %q accepted", c.who, c.text)
		}
	}
}
