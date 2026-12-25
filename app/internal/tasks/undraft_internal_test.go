package tasks

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"patrol/internal/card"
	"patrol/internal/gitlab"
	"patrol/internal/proc"
)

const reviewerNote = `[{"notes":[{"system":false,"author":{"username":"rev"}}]}]`

// fakeDraftGitLab serves one MR with reviewer 5 whose draft flag is *draft. It records the bodies PUT to it.
func fakeDraftGitLab(draft *string, discussions string, puts *[]string) *gitlab.Client {
	return fakeReviewedGitLab(draft, new("[]"), discussions, puts)
}

// fakeReviewedGitLab is fakeDraftGitLab whose MR lists *reviewers; an empty *reviewers fails the MR read.
func fakeReviewedGitLab(draft, reviewers *string, discussions string, puts *[]string) *gitlab.Client {
	return fakeTitledGitLab(draft, reviewers, new("Draft: t"), discussions, puts)
}

// fakeTitledGitLab is fakeReviewedGitLab whose MR is titled *title.
func fakeTitledGitLab(draft, reviewers, title *string, discussions string, puts *[]string) *gitlab.Client {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			*puts = append(*puts, string(b))
			_, _ = w.Write([]byte("{}"))
		case strings.HasSuffix(r.URL.Path, "/user"):
			_, _ = w.Write([]byte(`{"username":"me"}`))
		case strings.HasSuffix(r.URL.Path, "/reviewers"):
			_, _ = w.Write([]byte(`[{"user":{"id":5}}]`))
		case strings.HasSuffix(r.URL.Path, "/discussions"):
			_, _ = w.Write([]byte(discussions))
		case strings.HasSuffix(r.URL.Path, "/merge_requests/1") && *reviewers == "":
			w.WriteHeader(http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, "/merge_requests/1"):
			_, _ = w.Write([]byte(`{"state":"opened","title":"` + *title + `","draft":` + *draft + `,"reviewers":` + *reviewers + `}`))
		default:
			_, _ = w.Write([]byte("[]"))
		}
	})

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)

		return rec.Result(), nil
	})

	return gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})
}

// undrafts pushes A-1 of an MR still at before when Push returns, then after (GitLab drafts late); for a draft it
// asks twice to undraft at the pushed head and once at another, returning the PUTs restoring reviewer 5.
func undrafts(t *testing.T, before, after, discussions string) int {
	t.Helper()

	var puts []string

	draft := before

	tk, dir := mrTasks(t, fakeDraftGitLab(&draft, discussions, &puts))
	ctx := t.Context()
	w := tk.Worktree("x", "A-1")

	sh(t, w, "echo g > g && git add g && git commit -q -m two")

	tip, _ := git(ctx, dir+"/repos/x", "rev-parse", "origin/A-1")
	if err := tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
		t.Fatal(err)
	}

	if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
		t.Fatal(err)
	}

	draft = after

	head, _ := git(ctx, w, "rev-parse", "HEAD")

	for _, sha := range []string{strings.TrimSpace(head), strings.TrimSpace(head), "other"} {
		if draft != "true" {
			break
		}

		if _, err := tk.Undraft(ctx, "A-1", testMR, sha); err != nil {
			t.Fatal(err)
		}
	}

	n := 0

	for _, p := range puts {
		if strings.Contains(p, `"reviewer_ids":[5]`) {
			n++
		}
	}

	return n
}

// A push drafts a ready MR, new or already reviewed: Undraft then restores its reviewers once. A draft, or an MR the
// push left ready, is never undrafted.
func TestPushUndrafts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, before, after, discussions string
		want                             int
	}{
		{"ready, drafted by push", "false", "true", "[]", 1},
		{"ready in review mode, drafted by push", "false", "true", reviewerNote, 1},
		{"ready, still ready after push", "false", "false", "[]", 0},
		{"draft before push", "true", "true", "[]", 0},
	}

	for _, tt := range tests {
		if n := undrafts(t, tt.before, tt.after, tt.discussions); n != tt.want {
			t.Errorf("%s: %d undrafts, want %d", tt.name, n, tt.want)
		}
	}
}

// A push onto a reviewed MR retitles a title equal to any pushed subject and keeps another one.
func TestPushRetitlesPatrolTitle(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ title, kept, put string }{
		{"Draft: one", "", `"title":"Draft: three"`},
		{"Draft: by hand", "by hand", ""},
	} {
		var puts []string

		tk, dir := mrTasks(t, fakeTitledGitLab(new("true"), new("[]"), new(tc.title), reviewerNote, &puts))
		ctx := t.Context()
		w := tk.Worktree("x", "A-1")

		sh(t, w, "echo g > g && git add g && git commit -q -m two && git push -q && echo h > h && git add h && git commit -q -m three")

		if kept, err := tk.KeptTitle(ctx, "x", "A-1", tc.title); err != nil || kept != tc.kept {
			t.Errorf("%s: kept %q, %v", tc.title, kept, err)
		}

		tip, _ := git(ctx, dir+"/repos/x", "rev-parse", "origin/A-1")
		if err := tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
			t.Fatal(err)
		}

		if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
			t.Fatal(err)
		}

		if got := strings.Join(puts, " "); (tc.put == "") != (got == "") || !strings.Contains(got, tc.put) {
			t.Errorf("%s: PUTs %s, want %s", tc.title, got, tc.put)
		}
	}
}

// A ready MR drafted by a push whose CI failed is undrafted after the fix push.
func TestFixPushKeepsWasReady(t *testing.T) {
	t.Parallel()

	var puts []string

	draft := "false"

	tk, dir := mrTasks(t, fakeDraftGitLab(&draft, "[]", &puts))
	ctx := t.Context()
	w := tk.Worktree("x", "A-1")

	for _, file := range []string{"g", "h"} {
		sh(t, w, "echo "+file+" > "+file+" && git add "+file+" && git commit -q -m "+file)

		tip, _ := git(ctx, dir+"/repos/x", "rev-parse", "origin/A-1")
		if err := tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
			t.Fatal(err)
		}

		if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
			t.Fatal(err)
		}

		draft = "true"
	}

	head, _ := git(ctx, w, "rev-parse", "HEAD")

	if ok, err := tk.Undraft(ctx, "A-1", testMR, strings.TrimSpace(head)); err != nil || !ok {
		t.Fatalf("the fix push lost the was-ready record: %v %v", ok, err)
	}

	if len(puts) == 0 || !strings.Contains(puts[len(puts)-1], `"reviewer_ids":[5]`) {
		t.Fatalf("reviewers not restored: %v", puts)
	}
}

// Reviewers on the MR at undraft time stand over the was-ready record; a failed read leaves the record pending.
func TestUndraftKeepsCurrentReviewers(t *testing.T) {
	t.Parallel()

	var puts []string

	draft, reviewers := "false", `[{"id":5}]`

	tk, dir := mrTasks(t, fakeReviewedGitLab(&draft, &reviewers, "[]", &puts))
	ctx := t.Context()
	w := tk.Worktree("x", "A-1")

	sh(t, w, "echo g > g && git add g && git commit -q -m two")

	tip, _ := git(ctx, dir+"/repos/x", "rev-parse", "origin/A-1")
	if err := tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
		t.Fatal(err)
	}

	if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
		t.Fatal(err)
	}

	head, _ := git(ctx, w, "rev-parse", "HEAD")
	draft, reviewers = "true", ""

	if ok, err := tk.Undraft(ctx, "A-1", testMR, strings.TrimSpace(head)); err == nil || ok || len(puts) != 0 {
		t.Fatalf("failed read: %v %v, PUTs %v", ok, err, puts)
	}

	reviewers = `[{"id":7}]`

	if ok, err := tk.Undraft(ctx, "A-1", testMR, strings.TrimSpace(head)); err != nil || !ok {
		t.Fatalf("undraft: %v %v", ok, err)
	}

	if len(puts) != 1 || strings.Contains(puts[0], "reviewer_ids") {
		t.Fatalf("PUTs %v, want one without reviewer_ids", puts)
	}
}

// After the user's change a pending was-ready record neither undrafts nor restores the old reviewers.
func TestUndraftAfterUserChange(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		change func(context.Context, *Tasks) error
		want   bool // Undraft readies, without reviewers
	}{
		{"draft toggled", func(ctx context.Context, tk *Tasks) error { return tk.UserDraft(ctx, testMR) }, false},
		{"reviewers removed", func(ctx context.Context, tk *Tasks) error { return tk.UserReviewers(ctx, testMR, nil) }, true},
	} {
		var puts []string

		draft, reviewers := "false", "[]"

		tk, dir := mrTasks(t, fakeReviewedGitLab(&draft, &reviewers, "[]", &puts))
		ctx := t.Context()
		w := tk.Worktree("x", "A-1")

		sh(t, w, "echo g > g && git add g && git commit -q -m two")

		tip, _ := git(ctx, dir+"/repos/x", "rev-parse", "origin/A-1")
		if err := tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
			t.Fatal(err)
		}

		if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
			t.Fatal(err)
		}

		if err := tc.change(ctx, tk); err != nil {
			t.Fatal(err)
		}

		head, _ := git(ctx, w, "rev-parse", "HEAD")
		draft = "true"

		ok, err := tk.Undraft(ctx, "A-1", testMR, strings.TrimSpace(head))
		if err != nil || ok != tc.want || strings.Contains(strings.Join(puts, " "), "reviewer_ids") {
			t.Errorf("%s: undraft %v %v, PUTs %v", tc.name, ok, err, puts)
		}
	}
}

// pushOptions collects, until stop, the -o values of each push under dir that h traces.
func pushOptions(h *proc.Host, dir string) (got func() string, stop func()) {
	var (
		mu  sync.Mutex
		log strings.Builder
	)

	stop = h.TraceGit(func(d string, args []string) {
		if len(args) == 0 || args[0] != "push" || !strings.HasPrefix(d, dir) {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		log.WriteString("--\n")

		for k := 1; k < len(args); k++ {
			if args[k-1] == "-o" {
				log.WriteString(args[k] + "\n")
			}
		}
	})

	return func() string {
		mu.Lock()
		defer mu.Unlock()

		return log.String()
	}, stop
}

// A push opens a draft MR with the push options only while the card row has no MR.
func TestFirstPushOptions(t *testing.T) {
	t.Parallel()

	draft := "false"

	var puts []string

	tk, dir := mrTasks(t, fakeDraftGitLab(&draft, "[]", &puts))
	h := proc.NewHost()
	ctx := proc.With(t.Context(), h)

	sh(t, dir, `cd repos/x && git worktree add -q -b B-1 .claude/worktrees/B-1 main && cd .claude/worktrees/B-1 && echo b > b && git add b && git commit -q -m b`)

	got, stop := pushOptions(h, dir)
	defer stop()

	if err := tk.cards.Create(ctx, &card.Card{Key: "B-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "B-1"}}}, ""); err != nil {
		t.Fatal(err)
	}

	if err := tk.Push(ctx, "B-1", "x", "B-1", ""); err != nil {
		t.Fatal(err)
	}

	sh(t, tk.Worktree("x", "A-1"), "echo g > g && git add g && git commit -q -m two")

	tip, _ := git(ctx, dir+"/repos/x", "rev-parse", "origin/A-1")
	if err := tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
		t.Fatal(err)
	}

	if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
		t.Fatal(err)
	}

	var opts strings.Builder
	for o := range strings.FieldsSeq(newMROptions) {
		opts.WriteString(o + "\n")
	}

	if want := "--\n" + opts.String() + "--\n"; got() != want {
		t.Fatalf("push options per push %q, want %q", got(), want)
	}
}

// An origin off the GitLab host takes the push with no -o argument, which an origin without push options would refuse.
func TestFirstPushForeignOrigin(t *testing.T) {
	draft := "false"

	var puts []string

	tk, dir := mrTasks(t, fakeDraftGitLab(&draft, "[]", &puts))
	h := proc.NewHost()
	ctx := proc.With(t.Context(), h)

	conf := filepath.Join(t.TempDir(), "gitconfig")
	rewrite := "[url \"" + filepath.Join(dir, "origin.git") + "\"]\n\tinsteadOf = ssh://git@bb.test:7999/x.git\n"

	if err := os.WriteFile(conf, []byte(rewrite), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", conf)

	sh(t, dir, `git -C repos/x remote set-url origin ssh://git@bb.test:7999/x.git
cd repos/x && git worktree add -q -b B-1 .claude/worktrees/B-1 main && cd .claude/worktrees/B-1 && echo b > b && git add b && git commit -q -m b`)

	got, stop := pushOptions(h, dir)
	defer stop()

	if err := tk.cards.Create(ctx, &card.Card{Key: "B-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "B-1"}}}, ""); err != nil {
		t.Fatal(err)
	}

	for _, commit := range []string{"", "echo c > c && git add c && git commit -q -m two"} {
		if commit != "" {
			sh(t, tk.Worktree("x", "B-1"), commit)
		}

		if err := tk.Push(ctx, "B-1", "x", "B-1", ""); err != nil {
			t.Fatal(err)
		}
	}

	if want := "--\n--\n"; got() != want {
		t.Fatalf("push options per push %q, want %q", got(), want)
	}

	sameTip(t, filepath.Join(dir, "origin.git"), tk.Worktree("x", "B-1"))

	if len(puts) != 0 {
		t.Errorf("GitLab PUTs %v, want none", puts)
	}
}

// sameTip fails unless the bare origin's B-1 is the worktree's HEAD.
func sameTip(t *testing.T, origin, worktree string) {
	t.Helper()

	head, err := git(t.Context(), worktree, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	tip, err := git(t.Context(), origin, "rev-parse", "refs/heads/B-1")
	if err != nil {
		t.Fatal(err)
	}

	if strings.TrimSpace(tip) != strings.TrimSpace(head) {
		t.Errorf("origin B-1 at %s, want %s", tip, head)
	}
}

func TestOriginHost(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ remote, want string }{
		{"ssh://git@host.test:7999/x/y.git", "host.test"},
		{"git@host.test:x/y.git", "host.test"},
		{"https://host.test/x/y.git", "host.test"},
		{"https://user@host.test:8443/x/y.git", "host.test"},
		{"host.test:x/y.git", "host.test"},
		{"/srv/git/y.git", ""},
		{"file:///srv/git/y.git", ""},
		{"../origin.git", ""},
	} {
		if got := originHost(c.remote); got != c.want {
			t.Errorf("originHost(%q) = %q, want %q", c.remote, got, c.want)
		}
	}
}
