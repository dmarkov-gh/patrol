package tasks

import (
	"path/filepath"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

const goneIssue = "branch gone: patrol worktree forget"

func checkTasks(t *testing.T) *Tasks {
	t.Helper()

	dir := t.TempDir()
	sh(t, dir, "git init -q -b main repos/x && git -C repos/x commit -q --allow-empty -m base")

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)

	return New(p, db, session.New(p, db), nil, cards)
}

func rowWhats(t *testing.T, tk *Tasks, branch string) (got []Issue, byRepo map[string][]string) {
	t.Helper()

	c := &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: branch}}}

	return tk.rowIssues(t.Context(), c)
}

func TestRowIssuesNamesForgetForGoneBranch(t *testing.T) {
	t.Parallel()

	tk := checkTasks(t)

	got, _ := rowWhats(t, tk, "A-1")
	if len(got) != 1 || got[0].What != goneIssue {
		t.Fatalf("issues %+v", got)
	}
}

func TestRowIssuesSkipsPartNotTaken(t *testing.T) {
	t.Parallel()

	tk := checkTasks(t)
	store := tk.partStore()

	spec := tracker.PartSpec{Name: "api", Repo: "x", Branch: "A-1-api", Title: "Do api", Items: []string{"x"},
		DoneWhen: []string{"y"}, Size: tracker.SizeS}

	ids, err := store.FileParts(t.Context(), "A-1", "planner", []tracker.PartSpec{spec})
	if err != nil {
		t.Fatal(err)
	}

	got, byRepo := rowWhats(t, tk, "A-1-api")
	if len(got) != 0 {
		t.Fatalf("part not taken: %+v", got)
	}

	if len(byRepo["x"]) != 1 || byRepo["x"][0] != "A-1-api" {
		t.Fatalf("byRepo %v", byRepo)
	}

	if err = store.SetState(t.Context(), ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	if _, err = store.StartStep(t.Context(), ids[0], tracker.StepCode, tracker.RoleCoder, tracker.Tier{Model: "sonnet"}); err != nil {
		t.Fatal(err)
	}

	got, _ = rowWhats(t, tk, "A-1-api")
	if len(got) != 1 || got[0].What != goneIssue {
		t.Fatalf("part with a code step: %+v", got)
	}
}

func TestRowIssuesKeepsBarePartWarning(t *testing.T) {
	t.Parallel()

	tk := checkTasks(t)

	if _, err := tk.partStore().EnsurePart(t.Context(), "A-1", "x", "A-1-api"); err != nil {
		t.Fatal(err)
	}

	got, _ := rowWhats(t, tk, "A-1-api")
	if len(got) != 1 || got[0].What != goneIssue {
		t.Fatalf("bare part: %+v", got)
	}
}
