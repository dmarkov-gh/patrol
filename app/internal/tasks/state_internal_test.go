package tasks

import (
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
)

func TestLogExit(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	tk := &Tasks{db: db, now: time.Now}

	for _, s := range []*session.Session{
		{Name: "K-1", Kind: session.KindPlanner, Task: "K-1"},
		{Name: "item:3:coder:1", Kind: session.KindStep, Task: "K-1"},
		{Name: "chat-a", Kind: session.KindChat},
	} {
		if err = tk.LogExit(ctx, s, "patrol", "found dead"); err != nil {
			t.Fatal(err)
		}
	}

	got, err := tk.Journal(ctx, "K-1", 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("journal %v, %v", got, err)
	}

	if got[0].Text != "Planner found dead" || got[0].Kind != KindSession || got[0].Who != "patrol" {
		t.Errorf("journal %+v", got)
	}
}
