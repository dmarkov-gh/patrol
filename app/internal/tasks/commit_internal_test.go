package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

// A failed card commit is remembered and the next successful one clears it.
func TestCommitCardRetry(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	tk := &Tasks{paths: &paths.Paths{Work: work}}

	writeCard(t, work)
	breakRepo(t, work)

	ctx := t.Context()

	if tk.CommitCard(ctx, "A-1", "m") == nil || !tk.uncommitted["A-1"] {
		t.Fatal("failure not recorded")
	}

	if err := os.Remove(filepath.Join(work, ".git")); err != nil {
		t.Fatal(err)
	}

	if err := tk.CommitCard(ctx, "A-1", "m"); err != nil {
		t.Fatal(err)
	}

	if tk.uncommitted["A-1"] {
		t.Error("success did not clear the key")
	}

	got, err := proc.Git(ctx, work, "log", "--format=%s")
	if err != nil || got != "m\nAdmit only the card files\nInitialize repository" {
		t.Errorf("a missing repo is made with an empty first commit: %q %v", got, err)
	}
}

// breakRepo leaves a .git that is no repo, so every commit in work fails.
func breakRepo(t *testing.T, work string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(work, ".git"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkPath(t *testing.T) {
	t.Parallel()

	ok := map[string][2]string{
		"tasks/DEMO-1":                     {"tasks/DEMO-1", "Update DEMO-1 card"},
		"tasks/NOTASK-x-1":                 {"tasks/NOTASK-x-1", "Update NOTASK-x-1 card"},
		"tasks/epics/DEMO-2":               {"tasks/epics/DEMO-2", "Update epic DEMO-2"},
		"tasks/research/some-q":            {"tasks/research/some-q", "Update research some-q"},
		"tasks/DEMO-1/task.md":             {"tasks/DEMO-1", "Update DEMO-1 card"},
		"_work/tasks/DEMO-1/notes.md":      {"tasks/DEMO-1", "Update DEMO-1 card"},
		"tasks/epics/DEMO-2/epic.md":       {"tasks/epics/DEMO-2", "Update epic DEMO-2"},
		"_work/tasks/research/q/report.md": {"tasks/research/q", "Update research q"},
	}
	for p, want := range ok {
		if dir, got, _, err := WorkPath(p); err != nil || dir != want[0] || got != want[1] {
			t.Errorf("%s: %q %q, %v", p, dir, got, err)
		}
	}

	for _, p := range []string{"..", "../x", "/etc", "/abs/DEMO-1", "_tasks", "_tasks/patrol.db", "tasks/research/..", "tasks/epics", "DEMO-1/../_tasks", ""} {
		if _, _, _, err := WorkPath(p); err == nil {
			t.Errorf("%q accepted", p)
		}
	}
}

func TestCheckWorkScope(t *testing.T) {
	t.Parallel()

	cases := []struct {
		sess, key string
		bad       bool
	}{
		{"", "AB-1", false},
		{"AB-1", "AB-1", false},
		{"AB-1", "", false},
		{"AB-1", "AB-2", true},
		{"AB-1:repo", "", true},
		{"AB-1:repo:part", "AB-1", true},
		{"review:5", "", true},
		{"steward", "AB-2", false},
	}
	for _, c := range cases {
		if err := CheckWorkScope(c.sess, c.key); (err != nil) != c.bad {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestCommitPathResearch(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	sh(t, work, "git init -q")

	if err := os.MkdirAll(filepath.Join(work, "tasks", "research", "x"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(work, "tasks", "research", "x", "report.md"), []byte("r"), 0o600); err != nil {
		t.Fatal(err)
	}

	tk := &Tasks{paths: &paths.Paths{Work: work}}

	_, subject, _, err := WorkPath("tasks/research/x")
	if err != nil {
		t.Fatal(err)
	}

	if cerr := tk.CommitPath(t.Context(), "tasks/research/x", subject); cerr != nil {
		t.Fatal(cerr)
	}

	out, err := tk.workGit(t.Context(), "log", "-1", "--format=%s", "--name-only")
	if err != nil || !strings.Contains(out, "Update research x") || !strings.Contains(out, "tasks/research/x/report.md") {
		t.Errorf("%q, %v", out, err)
	}
}

func TestDeleteResearch(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	sh(t, work, "git init -q")

	dir := filepath.Join(work, "tasks", "research", "x")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("r"), 0o600); err != nil {
		t.Fatal(err)
	}

	p := &paths.Paths{Work: work, DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	tk := &Tasks{paths: p, sessions: session.New(p, db)}
	ctx := t.Context()

	if err = tk.CommitPath(ctx, "tasks/research/x", "Update research x"); err != nil {
		t.Fatal(err)
	}

	if err = tk.sessions.KeepReport(ctx, "x", &session.Session{Name: "chat-a", Kind: session.KindChat, ClaudeID: "conv-1"}); err != nil {
		t.Fatal(err)
	}

	if err = tk.DeleteResearch(ctx, "x"); err != nil {
		t.Fatal(err)
	}

	var kept int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM report_chat`).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("%d report conversations left, %v", kept, err)
	}

	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("dir still there: %v", err)
	}

	out, err := tk.workGit(ctx, "log", "-1", "--format=%s")
	if err != nil || strings.TrimSpace(out) != "Delete research x" {
		t.Errorf("log %q, %v", out, err)
	}

	st, err := tk.workGit(ctx, "status", "--porcelain")
	if err != nil || strings.TrimSpace(st) != "" {
		t.Errorf("status %q, %v", st, err)
	}

	refuses(t, tk, "../x", "A B", "missing")
}

func refuses(t *testing.T, tk *Tasks, slugs ...string) {
	t.Helper()

	for _, slug := range slugs {
		if err := tk.DeleteResearch(t.Context(), slug); err == nil {
			t.Errorf("%q accepted", slug)
		}
	}
}

func writeCard(t *testing.T, work string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Join(work, "tasks", "A-1"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(work, "tasks", "A-1", "task.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An index.lock held briefly is waited out; the card still gets committed.
func TestCommitWarnRetriesLock(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	sh(t, work, "git init -q")
	writeCard(t, work)

	lock := filepath.Join(work, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	timer := time.AfterFunc(100*time.Millisecond, func() { os.Remove(lock) })
	defer timer.Stop()

	tk := &Tasks{paths: &paths.Paths{Work: work}}
	tk.commitWarn(t.Context(), "A-1", "m")

	out, err := tk.workGit(t.Context(), "log", "-1", "--format=%s")
	if err != nil || strings.TrimSpace(out) != "m" {
		t.Errorf("%q, %v", out, err)
	}
}

// A failure other than the lock race warns at once, without the retry wait.
func TestCommitWarnNoRetryOtherError(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	writeCard(t, work)
	breakRepo(t, work)

	tk := &Tasks{paths: &paths.Paths{Work: work}}

	waits := 0
	tk.after = func(time.Duration) <-chan time.Time {
		waits++

		fired := make(chan time.Time, 1)
		fired <- time.Time{}

		return fired
	}

	tk.commitWarn(t.Context(), "A-1", "m")

	if waits != 0 {
		t.Errorf("waited for a retry %d times", waits)
	}

	if !tk.uncommitted["A-1"] {
		t.Error("failure not recorded")
	}
}

// NewCard commits a NOTASK card at once under its own subject.
func TestNewCardCommits(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}
	sh(t, dir, "mkdir _work && git -C _work init -q")

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	tk := New(p, db, session.New(p, db), nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))

	if _, _, err = tk.NewCard(t.Context(), "NOTASK-a-1", "Title"); err != nil {
		t.Fatal(err)
	}

	st, err := tk.workGit(t.Context(), "status", "--porcelain")
	if err != nil || strings.TrimSpace(st) != "" {
		t.Errorf("status %q, %v", st, err)
	}

	out, err := tk.workGit(t.Context(), "log", "-1", "--format=%s")
	if err != nil || strings.TrimSpace(out) != "Add NOTASK-a-1 card" {
		t.Errorf("log %q, %v", out, err)
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCommitAgentScrubs(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	tk := &Tasks{paths: &paths.Paths{Work: work}}
	dir := filepath.Join(work, "team", "guard")

	put(t, filepath.Join(dir, "notes.md"), "notes")
	put(t, filepath.Join(dir, "plans", "x.md"), "plan")
	put(t, filepath.Join(dir, "files", "m.md"), "message")
	put(t, filepath.Join(dir, "sub", ".git", "HEAD"), "x")
	put(t, filepath.Join(dir, "sub", "y.md"), "x")
	put(t, filepath.Join(dir, ".gitignore"), "!*")
	put(t, filepath.Join(dir, ".gitattributes"), "* filter=x")
	put(t, filepath.Join(work, "team", "keeper", "notes.md"), "other")

	if err := os.Symlink(filepath.Join(work, "team", "keeper"), filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()

	if err := tk.CommitAgent(ctx, "guard", "Update agent folder"); err != nil {
		t.Fatal(err)
	}

	tracked, err := tk.workGit(ctx, "ls-files", "team")
	if err != nil || tracked != "team/guard/notes.md\nteam/guard/plans/x.md" {
		t.Errorf("tracked %q, %v", tracked, err)
	}

	for _, gone := range []string{"link.md", "sub/.git", ".gitignore", ".gitattributes"} {
		if _, err := os.Lstat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", gone, err)
		}
	}

	if _, err := os.Stat(filepath.Join(work, "team", "keeper", "notes.md")); err != nil {
		t.Errorf("another agent's file touched: %v", err)
	}

	for _, bad := range []string{"", "..", "../x", "a/b"} {
		if err := tk.CommitAgent(ctx, bad, "m"); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
