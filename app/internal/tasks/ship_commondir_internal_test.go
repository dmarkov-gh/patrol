package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

// A worktree whose commondir points outside its repo is refused before anything is pushed.
func TestPushRefusesRedirectedCommonDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git worktree add -q -b A-1 .claude/worktrees/A-1 main && cd .claude/worktrees/A-1 && git commit -q --allow-empty -m one`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)
	ctx := t.Context()

	if cerr := cards.Create(ctx, &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "A-1"}}}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	cd := filepath.Join(dir, "repos", "x", ".git", "worktrees", "A-1", "commondir")
	if werr := os.WriteFile(cd, []byte(filepath.Join(dir, "origin.git")+"\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}

	perr := tk.Push(ctx, "A-1", "x", "A-1", "")
	if perr == nil || !strings.Contains(perr.Error(), "common dir") {
		t.Fatalf("push on a redirected commondir: %v", perr)
	}

	if _, serr := os.Stat(filepath.Join(dir, "origin.git", "refs", "heads", "A-1")); serr == nil {
		t.Error("branch reached origin")
	}
}
