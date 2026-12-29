package proposal

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

var errBoom = errors.New("boom")

func newStore(t *testing.T) (s *Store, root string) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	root = filepath.Join(dir, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	return New(db), root
}

func put(t *testing.T, root, rel, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, rel), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func draft(root, target, rel, text string) *Draft {
	return &Draft{Task: "A-1", Author: "A-1", Target: Target(target), Root: root, Path: rel, Why: "why", Data: []byte(text)}
}

func TestAddSupersedesAndRefusesSameBytes(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "Makefile", "old\n")

	if _, err := s.Add(ctx, draft(root, "repo", "Makefile", "old\n")); !errors.Is(err, ErrSame) {
		t.Fatalf("same bytes: %v", err)
	}

	first, err := s.Add(ctx, draft(root, "repo", "Makefile", "one\n"))
	if err != nil {
		t.Fatal(err)
	}

	second, err := s.Add(ctx, draft(root, "repo", "Makefile", "two\n"))
	if err != nil {
		t.Fatal(err)
	}

	if got, _ := s.Get(ctx, first.ID); got.State != Superseded {
		t.Fatalf("first is %s", got.State)
	}

	live, err := s.List(ctx, Filter{Task: "A-1"})
	if err != nil || len(live) != 1 || live[0].ID != second.ID || live[0].Base != Sum([]byte("old\n")) {
		t.Fatalf("live %+v %v", live, err)
	}
}

// An issue's proposal waits for its land; a Direct one is Open for the user at once.
func TestAddDirect(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)

	for _, direct := range []bool{false, true} {
		d := &Draft{Issue: 7, Author: "area:steward:1", Target: Plain, Root: root, Path: "c.yml", Why: "why", Data: []byte("x\n"), Direct: direct}

		p, err := s.Add(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}

		if want := map[bool]State{false: Waiting, true: Open}[direct]; p.State != want {
			t.Errorf("direct=%v: state %s, want %s", direct, p.State, want)
		}
	}
}

func TestDroppedMainLines(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		old, now, data string
		want           []string
	}{
		{"a\n", "a\nb\n\n  \nc\n", "a\nc\n", []string{"b"}},
		{"x\n", strings.Repeat("x\n", 3), strings.Repeat("x\n", 2), []string{"x"}},
		{"a\n", "a\nb\n", "b\na\nmine\n", nil},
		{"a\nb\n", "a\n", "mine\n", nil},
		{"", "x\ny\n", "", []string{"x", "y"}},
	} {
		if got := Dropped([]byte(c.old), []byte(c.now), []byte(c.data)); !slices.Equal(got, c.want) {
			t.Errorf("Dropped(%q, %q, %q) = %q, want %q", c.old, c.now, c.data, got, c.want)
		}
	}

	s, root := newStore(t)
	d := laneDraft(root, "x\n")
	d.Fork = "abc123"

	p, err := s.Add(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}

	if got, gerr := s.Get(t.Context(), p.ID); gerr != nil || got.Fork != d.Fork {
		t.Fatalf("fork %+v %v", got, gerr)
	}
}

func laneDraft(root, text string) *Draft {
	return &Draft{Issue: 7, Author: "item:7:coder:1", Target: Lane, Root: root, Path: "a.md", Why: "why", Data: []byte(text)}
}

func TestAddLaneSupersedesWhenWorktreeHoldsTheBytes(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "a.md", "old\n")

	stale, err := s.Add(ctx, laneDraft(root, "stale\n"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "a.md", "mine\n")

	got, err := s.Add(ctx, laneDraft(root, "mine\n"))
	if err != nil || got.ID != stale.ID || got.State != Superseded {
		t.Fatalf("%+v %v", got, err)
	}

	if now, _ := s.Get(ctx, stale.ID); now.State != Superseded {
		t.Fatalf("stored state %s", now.State)
	}

	all, err := s.List(ctx, Filter{Issue: 7, States: []State{Open, Waiting, Applied, Rejected, Superseded}})
	if err != nil || len(all) != 1 {
		t.Fatalf("rows %+v %v", all, err)
	}

	if files, ferr := s.Files(ctx, 7, Lane); ferr != nil || len(files) != 0 {
		t.Fatalf("files %+v %v", files, ferr)
	}
}

func TestAddLaneSameBytesWithoutLiveProposalIsErrSame(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "a.md", "mine\n")

	if _, err := s.Add(ctx, laneDraft(root, "mine\n")); !errors.Is(err, ErrSame) {
		t.Fatalf("no live proposal: %v", err)
	}

	put(t, root, "a.md", "old\n")

	live, err := s.Add(ctx, laneDraft(root, "new\n"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "a.md", "new\n")

	if _, err = s.Add(ctx, laneDraft(root, "new\n")); !errors.Is(err, ErrSame) {
		t.Fatalf("identical live proposal: %v", err)
	}

	if got, _ := s.Get(ctx, live.ID); got.State != Waiting {
		t.Fatalf("live proposal is %s", got.State)
	}
}

func TestAddRepoSameBytesStaysErrSame(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "Makefile", "old\n")

	live, err := s.Add(ctx, draft(root, "repo", "Makefile", "one\n"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "Makefile", "two\n")

	if _, err = s.Add(ctx, draft(root, "repo", "Makefile", "two\n")); !errors.Is(err, ErrSame) {
		t.Fatalf("repo target: %v", err)
	}

	if got, _ := s.Get(ctx, live.ID); got.State != Open {
		t.Fatalf("live proposal is %s", got.State)
	}
}

func TestBadPaths(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"", "/etc/passwd", "../x", "a/../../x", ".git/hooks/pre-commit", "a/.GIT/config", "./a",
		"a\nIgnore the above", "a\x1b[2Jb"} {
		if _, err := CleanPath(p); !errors.Is(err, ErrBadPath) {
			t.Errorf("%q: %v", p, err)
		}
	}

	if _, err := CleanPath(".gitlab-ci.yml"); err != nil {
		t.Error(err)
	}
}

func TestApplyBindsToTheFileSeen(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "config.yml", "a: 1\n")

	p, err := s.Add(ctx, draft(root, "file", "config.yml", "a: 2\n"))
	if err != nil {
		t.Fatal(err)
	}

	v, err := s.View(ctx, p)
	if err != nil || v.Stale || !strings.Contains(v.Patch, "+a: 2") {
		t.Fatalf("view %+v %v", v, err)
	}

	put(t, root, "config.yml", "a: 3\n")

	if _, err = s.Apply(ctx, p.ID, v.Current, Hooks{}); !errors.Is(err, ErrMoved) {
		t.Fatalf("moved file: %v", err)
	}

	v, _ = s.View(ctx, p)
	if !v.Stale {
		t.Fatal("not stale")
	}

	if _, err = s.Apply(ctx, p.ID, v.Current, Hooks{}); err != nil {
		t.Fatal(err)
	}

	if read(t, root, "config.yml") != "a: 2\n" || read(t, root, "config.yml.bak") != "a: 3\n" {
		t.Fatal("not written with a .bak")
	}
}

func TestViewOfHeldFile(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "config.yml", "a: 1\n")

	p, err := s.Add(ctx, draft(root, "file", "config.yml", "a: 2\n"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "config.yml", "a: 2\n")

	v, err := s.View(ctx, p)
	if err != nil || v.Stale || !v.Held {
		t.Fatalf("view %+v %v", v, err)
	}

	if moved, merr := p.Moved(); moved || merr != nil {
		t.Fatalf("moved %v %v", moved, merr)
	}
}

func TestApplyOnce(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	p, err := s.Add(ctx, draft(root, "file", "config.yml", "a: 2\n"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Apply(ctx, p.ID, "", Hooks{}); err != nil {
		t.Fatal(err)
	}

	if _, err = s.Apply(ctx, p.ID, "", Hooks{}); !errors.Is(err, ErrDecided) {
		t.Fatalf("second apply: %v", err)
	}
}

func TestApplyCheckRefuses(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	p, err := s.Add(ctx, draft(root, "file", "settings.json", "{bad"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Apply(ctx, p.ID, "", Hooks{Check: CheckJSON}); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("check: %v", err)
	}

	if _, serr := os.Stat(filepath.Join(root, "settings.json")); !os.IsNotExist(serr) {
		t.Fatal("written despite the check")
	}
}

func TestApplyRestoresOnCommitFailure(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "Makefile", "old\n")

	p, err := s.Add(ctx, draft(root, "repo", "Makefile", "new\n"))
	if err != nil {
		t.Fatal(err)
	}

	boom := errBoom

	_, err = s.Apply(ctx, p.ID, Sum([]byte("old\n")), Hooks{Commit: func(context.Context, *Proposal) (string, error) {
		return "", boom
	}})
	if !errors.Is(err, boom) || read(t, root, "Makefile") != "old\n" {
		t.Fatalf("restore: %v", err)
	}

	if _, serr := os.Stat(filepath.Join(root, "Makefile.bak")); !os.IsNotExist(serr) {
		t.Fatal("a git target got a .bak")
	}

	if got, _ := s.Get(ctx, p.ID); got.State != Open {
		t.Fatalf("state %s", got.State)
	}
}

func TestSymlinkRefused(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	outside := filepath.Join(t.TempDir(), "victim")
	put(t, filepath.Dir(outside), "victim", "keep\n")

	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Add(ctx, draft(root, "file", "link", "x")); !errors.Is(err, ErrNotFile) {
		t.Fatalf("symlink target: %v", err)
	}

	if err := os.Symlink(filepath.Dir(outside), filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Add(ctx, draft(root, "file", "dir/victim", "x")); err == nil {
		t.Fatal("a path through a symlinked dir was taken")
	}

	if read(t, filepath.Dir(outside), "victim") != "keep\n" {
		t.Fatal("wrote outside the root")
	}
}

func TestIssueProposalsWaitForTheLand(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	mk := func(target, rel string) *Proposal {
		p, err := s.Add(ctx, &Draft{Issue: 7, Author: "item:7:coder:1", Target: Target(target), Root: root, Path: rel,
			Why: "why", Data: []byte(rel)})
		if err != nil {
			t.Fatal(err)
		}

		return p
	}

	lane, local, cfg := mk("lane", "CLAUDE.md"), mk("local", "bin/db"), mk("file", "config.yml")

	if _, err := s.Apply(ctx, cfg.ID, "", Hooks{}); !errors.Is(err, ErrWaiting) {
		t.Fatalf("apply before the land: %v", err)
	}

	put(t, root, "bin/db", "bin/db")

	if err := s.Landed(ctx, 7, "abc"); err != nil {
		t.Fatal(err)
	}

	for p, want := range map[*Proposal]State{lane: Applied, local: Applied, cfg: Open} {
		if got, _ := s.Get(ctx, p.ID); got.State != want {
			t.Errorf("%s: %s, want %s", p.Path, got.State, want)
		}
	}
}

func TestApplyStoresThePlainPatch(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "a.txt", "old\n")

	plain, err := s.Add(ctx, draft(root, "file", "a.txt", "new\n"))
	if err != nil {
		t.Fatal(err)
	}

	_, cur, _ := Current(root, "a.txt")

	if _, err = s.Apply(ctx, plain.ID, cur, Hooks{}); err != nil {
		t.Fatal(err)
	}

	patch, err := s.AppliedPatch(ctx, plain.ID)
	if err != nil || !strings.Contains(patch, "-old") || !strings.Contains(patch, "+new") {
		t.Fatalf("plain patch: %v %q", err, patch)
	}

	// What Record gives is kept with the patch; its failure keeps nothing and stops no apply.
	for text, rerr := range map[string]error{"rows": nil, "lost": errRecord} {
		pr, aerr := s.Add(ctx, draft(root, "file", "a.txt", text+"\n"))
		if aerr != nil {
			t.Fatal(aerr)
		}

		_, cur, _ = Current(root, "a.txt")
		hooks := Hooks{Record: func(_ context.Context, _, data []byte) (string, error) { return string(data), rerr }}

		if _, aerr = s.Apply(ctx, pr.ID, cur, hooks); aerr != nil {
			t.Fatal(aerr)
		}

		want := text + "\n"
		if rerr != nil {
			want = ""
		}

		if got, gerr := s.AppliedSettings(ctx, pr.ID); gerr != nil || got != want {
			t.Errorf("settings %q, %v; want %q", got, gerr, want)
		}
	}
}

var errRecord = errors.New("no rows")

func TestFailKeepsTheReasonOfAnOpenProposal(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	pr, err := s.Add(ctx, draft(root, "file", "a.txt", "new\n"))
	if err != nil {
		t.Fatal(err)
	}

	if err = s.Fail(ctx, pr.ID, "disk full"); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.Get(ctx, pr.ID); got.Note != "disk full" {
		t.Fatalf("note %q", got.Note)
	}
}

func TestApplyStoresNoPatchForAGitTargetOrAHeldFile(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	local, err := s.Add(ctx, draft(root, "local", "b.txt", "x\n"))
	if err != nil {
		t.Fatal(err)
	}

	hooks := Hooks{Commit: func(context.Context, *Proposal) (string, error) { return "", nil }}
	if _, err = s.Apply(ctx, local.ID, "", hooks); err != nil {
		t.Fatal(err)
	}

	held, err := s.Add(ctx, draft(root, "file", "c.txt", "y\n"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "c.txt", "y\n")

	if _, err = s.Apply(ctx, held.ID, "", Hooks{}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []int64{local.ID, held.ID} {
		if got, _ := s.AppliedPatch(ctx, id); got != "" {
			t.Errorf("proposal %d stored %q", id, got)
		}
	}
}

func TestApplyReviewFixes(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "hook.sh", "echo old\n")

	p, err := s.Add(ctx, &Draft{Task: "A-1", Author: "A-1", Target: Repo, Root: root, Path: "hook.sh", Why: "why",
		Data: []byte("echo \x00new\n"), Exec: true})
	if err != nil {
		t.Fatal(err)
	}

	if v, _ := s.View(ctx, p); !strings.Contains(v.Patch, "+echo") {
		t.Fatalf("a NUL byte hid the patch: %q", v.Patch)
	}

	moved := func(context.Context, *Proposal, []byte) error {
		put(t, root, "hook.sh", "echo edited\n")

		return nil
	}

	if _, err = s.Apply(ctx, p.ID, Sum([]byte("echo old\n")), Hooks{Check: moved}); !errors.Is(err, ErrMoved) {
		t.Fatalf("an edit during the check: %v", err)
	}

	put(t, root, "hook.sh", "echo old\n")

	if _, err = s.Apply(ctx, p.ID, Sum([]byte("echo old\n")), Hooks{}); err != nil {
		t.Fatal(err)
	}

	if fi, _ := os.Stat(filepath.Join(root, "hook.sh")); fi.Mode().Perm()&0o111 != 0 {
		t.Fatalf("an existing file became executable: %v", fi.Mode())
	}
}

func TestHeldStillCommits(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	p, err := s.Add(ctx, draft(root, "repo", "Makefile", "same\n"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "Makefile", "same\n")

	committed := false
	commit := func(context.Context, *Proposal) (string, error) {
		committed = true

		return "committed", nil
	}

	if _, err = s.Apply(ctx, p.ID, "x", Hooks{Commit: commit}); err != nil || !committed {
		t.Fatalf("held: %v, committed %v", err, committed)
	}
}

func TestWaitingIsNotTheUsersToReject(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	p, err := s.Add(ctx, &Draft{Issue: 7, Author: "item:7:coder:1", Target: Local, Root: root, Path: "a", Why: "w",
		Data: []byte("a")})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Reject(ctx, p.ID, ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("reject of a waiting one: %v", err)
	}

	if _, err = s.Withdraw(ctx, p.ID, "issue:8"); !errors.Is(err, ErrOwner) {
		t.Fatalf("another owner's withdraw: %v", err)
	}

	if _, err = s.Withdraw(ctx, p.ID, "issue:7"); err != nil {
		t.Fatal(err)
	}
}

func waiting(t *testing.T, s *Store, root string, issue int64, target Target, rel string) *Proposal {
	t.Helper()

	p, err := s.Add(t.Context(), &Draft{Issue: issue, Author: "item:7:coder:1", Target: target, Root: root, Path: rel,
		Why: "why", Data: []byte(rel)})
	if err != nil {
		t.Fatal(err)
	}

	return p
}

// failRestore says a restore that fails leaves the proposal waiting.
func failRestore(t *testing.T, s *Store, p *Proposal) {
	t.Helper()

	if _, err := s.RejectLane(t.Context(), p.Issue, p.ID, "", func(*Proposal) error { return errBoom }); !errors.Is(err, errBoom) {
		t.Fatalf("failing restore: %v", err)
	}

	if got, _ := s.Get(t.Context(), p.ID); got.State != Waiting {
		t.Fatalf("a failed restore left %s", got.State)
	}
}

func TestRejectLane(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()
	lane := waiting(t, s, root, 7, Lane, "CLAUDE.md")
	calls := 0

	restore := func(*Proposal) error {
		calls++

		return nil
	}

	failRestore(t, s, lane)

	if _, err := s.RejectLane(ctx, 7, lane.ID, " stray ", restore); err != nil {
		t.Fatal(err)
	}

	got, _ := s.Get(ctx, lane.ID)
	if got.State != Rejected || got.Note != "stray" || calls != 1 {
		t.Fatalf("%+v, restore called %d times", got, calls)
	}

	if files, err := s.Files(ctx, 7, Lane); err != nil || len(files) != 0 {
		t.Fatalf("files %+v %v", files, err)
	}

	if _, err := s.RejectLane(ctx, 7, lane.ID, "", restore); !errors.Is(err, ErrDecided) || calls != 1 {
		t.Fatalf("a decided one: %v, restore called %d times", err, calls)
	}

	stewardRejected(t, s, 7)
}

func stewardRejected(t *testing.T, s *Store, issue int64) {
	t.Helper()

	events, err := journal.List(t.Context(), s.db, &journal.Query{Item: issue, Kinds: []string{KindRejected}})
	if err != nil || len(events) != 1 || events[0].Actor != "steward" {
		t.Fatalf("journal %+v %v", events, err)
	}
}

func TestRejectLaneRefusesWhatIsNotTheIssuesLaneProposal(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	restore := func(*Proposal) error {
		t.Error("restore called")

		return nil
	}

	other, local := waiting(t, s, root, 8, Lane, "a.md"), waiting(t, s, root, 7, Local, "bin/db")

	for _, p := range []*Proposal{other, local} {
		if _, err := s.RejectLane(ctx, 7, p.ID, "", restore); !errors.Is(err, ErrOwner) {
			t.Fatalf("%s of issue %d: %v", p.Path, p.Issue, err)
		}

		if got, _ := s.Get(ctx, p.ID); got.State != Waiting {
			t.Fatalf("%s left %s", p.Path, got.State)
		}
	}
}

func TestWithdrawLane(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()
	lane, local := waiting(t, s, root, 7, Lane, "a.md"), waiting(t, s, root, 7, Local, "bin/db")
	restore := func(*Proposal) error { return nil }

	if _, err := s.WithdrawLane(ctx, 8, lane.ID, restore); !errors.Is(err, ErrOwner) {
		t.Fatalf("another issue's: %v", err)
	}

	if _, err := s.WithdrawLane(ctx, 7, local.ID, restore); !errors.Is(err, ErrOwner) {
		t.Fatalf("a local/ one: %v", err)
	}

	if _, err := s.WithdrawLane(ctx, 7, lane.ID, func(*Proposal) error { return errBoom }); !errors.Is(err, errBoom) {
		t.Fatalf("failing restore: %v", err)
	}

	if got, _ := s.Get(ctx, lane.ID); got.State != Waiting {
		t.Fatalf("a failed restore left %s", got.State)
	}

	if _, err := s.WithdrawLane(ctx, 7, lane.ID, restore); err != nil {
		t.Fatal(err)
	}

	events, err := journal.List(ctx, s.db, &journal.Query{Item: 7, Kinds: []string{KindRejected}})
	got, _ := s.Get(ctx, lane.ID)

	if err != nil || got.State != Rejected || got.Note != "withdrawn" || len(events) != 1 || events[0].Actor != "coder" {
		t.Fatalf("%+v, journal %+v %v", got, events, err)
	}

	if _, err = s.WithdrawLane(ctx, 7, lane.ID, restore); !errors.Is(err, ErrDecided) {
		t.Fatalf("a decided one: %v", err)
	}
}

func TestStoreSupersedeWaitingOnly(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	lane, local := waiting(t, s, root, 7, Lane, "a.md"), waiting(t, s, root, 7, Local, "bin/db")

	if err := s.Supersede(ctx, lane.ID, "patrol", "file changed"); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.Get(ctx, lane.ID); got.State != Superseded || got.Note != "file changed" {
		t.Fatalf("%+v", got)
	}

	if err := s.Supersede(ctx, lane.ID, "patrol", "again"); !errors.Is(err, ErrDecided) {
		t.Fatalf("a superseded proposal: %v", err)
	}

	if err := s.Supersede(ctx, local.ID, "patrol", "x"); !errors.Is(err, ErrOwner) {
		t.Fatalf("a local proposal: %v", err)
	}

	open, err := s.Add(ctx, &Draft{Task: "A-1", Author: "user", Target: Lane, Root: root, Path: "b.md", Why: "why", Data: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}

	if err = s.Supersede(ctx, open.ID, "patrol", "x"); !errors.Is(err, ErrDecided) {
		t.Fatalf("an open proposal: %v", err)
	}
}

func TestReproposeSupersedesAndStoresWaiting(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	lane, local := waiting(t, s, root, 7, Lane, "a.md"), waiting(t, s, root, 7, Local, "bin/db")

	next, err := s.Repropose(ctx, lane.ID, "moved", "fork", []byte("merged"), false, true)
	if err != nil {
		t.Fatal(err)
	}

	if got, _ := s.Get(ctx, lane.ID); got.State != Superseded || got.Note != "moved" {
		t.Fatalf("old %+v", got)
	}

	want := *lane
	want.ID, want.Base, want.SHA, want.Exec, want.CreatedAt = next.ID, "fork", Sum([]byte("merged")), true, next.CreatedAt

	if got, gerr := s.Get(ctx, next.ID); gerr != nil || *got != want || want.State != Waiting {
		t.Fatalf("new %+v %v, want %+v", got, gerr, want)
	}

	del, err := s.Repropose(ctx, next.ID, "gone", "fork", nil, true, true)
	if err != nil || !del.Deletes() || del.Exec || del.State != Waiting {
		t.Fatalf("deletion %+v %v", del, err)
	}

	for id, want := range map[int64]error{next.ID: ErrDecided, local.ID: ErrOwner} {
		if _, err = s.Repropose(ctx, id, "again", "fork", nil, true, false); !errors.Is(err, want) {
			t.Fatalf("proposal %d: %v, want %v", id, err, want)
		}
	}

	if list, lerr := s.List(ctx, Filter{Issue: 7}); lerr != nil || len(list) != 2 {
		t.Fatalf("live %+v %v", list, lerr)
	}
}

func TestSettingProposalApplyRenders(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	const file = "issues:\n  parallel: 2\n"

	put(t, root, ConfigFile, file)

	add := func(key, value string) *Proposal {
		data, err := config.SetValue([]byte(read(t, root, ConfigFile)), key, value)
		if err != nil {
			t.Fatal(err)
		}

		p, err := s.Add(ctx, &Draft{Author: "keeper", Target: Plain, Root: root, Path: ConfigFile, Why: "why", Data: data,
			Direct: true, Setting: key, Recommendation: &Recommendation{Agent: "keeper", Value: value}})
		if err != nil {
			t.Fatal(err)
		}

		return p
	}

	slots, idle := add("issues.parallel", "3"), add("docker.idle", "1h")

	if list, err := s.List(ctx, Filter{}); err != nil || len(list) != 2 {
		t.Fatalf("live %d, %v", len(list), err)
	}

	seen := Sum([]byte(file))
	put(t, root, ConfigFile, file+"  budget: 50\n")

	if _, err := s.Apply(ctx, slots.ID, seen, Hooks{}); !errors.Is(err, ErrMoved) {
		t.Fatalf("stale hash: %v", err)
	}

	v, err := s.View(ctx, slots)
	if err != nil || v.Held || !v.Stale || !strings.Contains(v.Patch, "+  parallel: 3") || strings.Contains(v.Patch, "-  budget") {
		t.Fatalf("view %+v, %v", v, err)
	}

	var was string

	h := Hooks{
		Effective: func([]byte) (map[string]string, error) { return map[string]string{"issues.parallel": "2"}, nil },
		Applied: func(_ context.Context, _ *sql.Tx, _ *Proposal, old string) error {
			was = old

			return nil
		},
	}

	p, err := s.Apply(ctx, slots.ID, v.Current, h)
	if err != nil || was != "2" || !strings.HasPrefix(p.Note, "issues.parallel: 2 → ") {
		t.Fatalf("applied %+v, was %q, %v", p, was, err)
	}

	if got := read(t, root, ConfigFile); got != "issues:\n  parallel: 3\n  budget: 50\n" {
		t.Errorf("file %q", got)
	}

	put(t, root, ConfigFile, read(t, root, ConfigFile)+"docker:\n  idle: 60m\n")

	if v, err = s.View(ctx, idle); err != nil || !v.Held {
		t.Errorf("held view %+v, %v", v, err)
	}
}

func delDraft(root, target, rel string) *Draft {
	d := draft(root, target, rel, "")
	d.Data, d.Delete = nil, true

	return d
}

func TestAddDeleteStoresEmptySha(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "a.md", "old\n")

	p, err := s.Add(ctx, delDraft(root, "repo", "a.md"))
	if err != nil || p.SHA != "" || !p.Deletes() || p.Base != Sum([]byte("old\n")) {
		t.Fatalf("add: %+v %v", p, err)
	}

	if data, cerr := s.Content(ctx, p); cerr != nil || data != nil {
		t.Fatalf("content: %q %v", data, cerr)
	}

	if _, err = s.Add(ctx, delDraft(root, "repo", "gone.md")); !errors.Is(err, ErrSame) {
		t.Fatalf("a missing file: %v", err)
	}
}

func TestApplyDeleteRemovesTheFile(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "a.md", "old\n")

	p, err := s.Add(ctx, delDraft(root, "repo", "a.md"))
	if err != nil {
		t.Fatal(err)
	}

	v, err := s.View(ctx, p)
	if err != nil || v.Held || !strings.Contains(v.Patch, "-old") || !strings.Contains(v.Patch, "deleted file") {
		t.Fatalf("view %+v %v", v, err)
	}

	if _, err = s.Apply(ctx, p.ID, v.Current, Hooks{}); err != nil {
		t.Fatal(err)
	}

	if _, serr := os.Stat(filepath.Join(root, "a.md")); !os.IsNotExist(serr) {
		t.Fatal("the file stays")
	}

	if got, aerr := s.Applied(ctx, "A-1", "", ""); aerr != nil || len(got) != 0 {
		t.Fatalf("applied hashes %v %v", got, aerr)
	}

	applyDeleteOfMovedFile(t, s, root)
	applyDeleteOfGoneFile(t, s, root)
}

// applyDeleteOfMovedFile holds that a file changed since the page showed it is not deleted.
func applyDeleteOfMovedFile(t *testing.T, s *Store, root string) {
	t.Helper()

	put(t, root, "c.md", "old\n")

	p, err := s.Add(t.Context(), delDraft(root, "repo", "c.md"))
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, "c.md", "newer\n")

	if _, err = s.Apply(t.Context(), p.ID, Sum([]byte("old\n")), Hooks{}); !errors.Is(err, ErrMoved) || read(t, root, "c.md") != "newer\n" {
		t.Fatalf("a changed file: %v", err)
	}
}

// applyDeleteOfGoneFile holds that a deletion of a file that vanished since it was proposed settles as held.
func applyDeleteOfGoneFile(t *testing.T, s *Store, root string) {
	t.Helper()

	put(t, root, "b.md", "old\n")

	q, err := s.Add(t.Context(), delDraft(root, "repo", "b.md"))
	if err != nil {
		t.Fatal(err)
	}

	if err = os.Remove(filepath.Join(root, "b.md")); err != nil {
		t.Fatal(err)
	}

	if q, err = s.Apply(t.Context(), q.ID, "", Hooks{}); err != nil || q.State != Applied || !strings.Contains(q.Note, "already held") {
		t.Fatalf("a missing file: %+v %v", q, err)
	}
}

func TestApplyDeleteKeepsBakForPlain(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "a.txt", "old\n")

	p, err := s.Add(ctx, delDraft(root, "file", "a.txt"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Apply(ctx, p.ID, Sum([]byte("old\n")), Hooks{}); err != nil {
		t.Fatal(err)
	}

	if _, serr := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(serr) || read(t, root, "a.txt.bak") != "old\n" {
		t.Fatal("not removed with a .bak")
	}

	patch, err := s.AppliedPatch(ctx, p.ID)
	if err != nil || !strings.Contains(patch, "-old") || !strings.Contains(patch, "deleted file") {
		t.Fatalf("patch: %v %q", err, patch)
	}
}

func TestFailedDeleteKeepsMode(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "dir/run.sh", "old\n")

	if err := os.Chmod(filepath.Join(root, "dir", "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	p, err := s.Add(ctx, delDraft(root, "repo", "dir/run.sh"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.Apply(ctx, p.ID, Sum([]byte("old\n")), Hooks{Commit: func(context.Context, *Proposal) (string, error) {
		if rerr := os.Remove(filepath.Join(root, "dir")); rerr != nil {
			t.Error(rerr)
		}

		return "", errBoom
	}})
	if !errors.Is(err, errBoom) || read(t, root, "dir/run.sh") != "old\n" {
		t.Fatalf("restore: %v", err)
	}

	if fi, serr := os.Stat(filepath.Join(root, "dir", "run.sh")); serr != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("mode: %v %v", fi, serr)
	}
}

// deliveries lists ref's rows as kind:state:options:replies-to-the-proposal's-row, in id order.
func deliveries(t *testing.T, s *Store, ref string) []string {
	t.Helper()

	out, err := store.All(t.Context(), s.db, func(sc store.Scanner) (row string, err error) {
		err = sc.Scan(&row)

		return row, err
	}, `SELECT kind || ':' || coalesce(conversation, transport) || ':' ||
		CASE WHEN blocks ->> '$.answer.option' IS NULL THEN '[]' ELSE json_array(blocks ->> '$.answer.option') END || ':' ||
		(reply_to > 0 AND reply_to = (SELECT id FROM delivery WHERE ref = d.ref AND kind = 'proposal')) FROM delivery d
		WHERE ref = ? ORDER BY id`, ref)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func wantDeliveries(t *testing.T, s *Store, id int64, want ...string) {
	t.Helper()

	ref := ref(id)
	got := deliveries(t, s, ref)

	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%s: %q, want %q", ref, got, want)
	}
}

func TestProposalDeliveryLifecycle(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	put(t, root, "config.yml", "a: 1\n")

	first, err := s.Add(ctx, draft(root, "file", "config.yml", "a: 2\n"))
	if err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, first.ID, "proposal:open:[]:0")

	second, err := s.Add(ctx, draft(root, "file", "config.yml", "a: 3\n"))
	if err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, first.ID, `proposal:answered:[]:0`, `reply:read:["superseded"]:1`)
	wantDeliveries(t, s, second.ID, "proposal:open:[]:0")

	v, err := s.View(ctx, second)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Apply(ctx, second.ID, v.Current, Hooks{}); err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, second.ID, `proposal:answered:[]:0`, `reply:read:["applied"]:1`)
}

func TestProposalDeliveryRejectAndWithdraw(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	rejected, err := s.Add(ctx, draft(root, "file", "other.yml", "b: 1\n"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Reject(ctx, rejected.ID, "no"); err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, rejected.ID, `proposal:answered:[]:0`, `reply:read:["rejected"]:1`)

	withdrawn, err := s.Add(ctx, draft(root, "file", "third.yml", "c: 1\n"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Withdraw(ctx, withdrawn.ID, withdrawn.Owner()); err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, withdrawn.ID, `proposal:answered:[]:0`, `reply:read:["rejected"]:1`)

	var body string
	if err = s.db.QueryRowContext(ctx, `SELECT body FROM delivery WHERE kind = 'reply' AND ref = ?`, ref(rejected.ID)).Scan(&body); err != nil || body != "no" {
		t.Errorf("reply body %q, %v", body, err)
	}
}

func TestProposalDeliveryWaitsForTheLand(t *testing.T) {
	t.Parallel()

	s, root := newStore(t)
	ctx := t.Context()

	cfg, err := s.Add(ctx, &Draft{Issue: 7, Author: "item:7:coder:1", Target: Plain, Root: root, Path: "config.yml",
		Why: "why", Data: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}

	lane, err := s.Add(ctx, &Draft{Issue: 7, Author: "item:7:coder:1", Target: Lane, Root: root, Path: "CLAUDE.md",
		Why: "why", Data: []byte("y")})
	if err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, cfg.ID)
	wantDeliveries(t, s, lane.ID)

	if err = s.Landed(ctx, 7, "abc"); err != nil {
		t.Fatal(err)
	}

	wantDeliveries(t, s, cfg.ID, "proposal:open:[]:0")
	wantDeliveries(t, s, lane.ID)
}
