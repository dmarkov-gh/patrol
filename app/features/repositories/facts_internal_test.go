package repositories

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/reviews"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
	"patrol/sdk"
)

// fakeHost is the core the module reads: the board is real, the rest is what the test counts.
type fakeHost struct {
	board *dashboard.Keeper

	mu       sync.Mutex
	problems map[string]string
	ran      []string
}

func (h *fakeHost) Store(string) *sdk.Store {
	return nil
}
func (h *fakeHost) CheckRegistry() *checks.Registry { return nil }
func (h *fakeHost) Board() *dashboard.Keeper        { return h.board }
func (h *fakeHost) Ready(string) bool               { return true }
func (h *fakeHost) Push(...string)                  {}

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (h *fakeHost) Failf(_ context.Context, key, format string, _ ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.problems[key] = format
}

func (h *fakeHost) Dismiss(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.problems, key)
}

func (h *fakeHost) RunNow(ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.ran = append(h.ran, ids...)
}

func (h *fakeHost) jobsRan() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.ran)
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()

	argv := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)
	if out, err := exec.CommandContext(t.Context(), "git", argv...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()

	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func newRepo(t *testing.T, dir string) {
	t.Helper()

	mkdirs(t, dir)
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
}

// reposRig is the module over a root repo and a repos dir; its tracker, board and reviews are empty.
func reposRig(t *testing.T) (*Repositories, *fakeHost) {
	t.Helper()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(dir, "root")
	pp := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), Local: filepath.Join(root, "local"),
		Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	mkdirs(t, pp.Repos, pp.Local)

	h := &fakeHost{board: dashboard.NewKeeper("", nil, nil), problems: map[string]string{}}

	return New(h, Config{Paths: pp, Tracker: tracker.New(db), Tasks: tasks.New(pp, db, nil, nil, nil), Reviews: reviews.New(pp, nil)}), h
}

func TestRefreshNamesReposTopic(t *testing.T) {
	t.Parallel()

	r, h := reposRig(t)

	var calls [][]features.Topic

	h.board.OnChange(func(topics ...features.Topic) { calls = append(calls, topics) })

	if err := r.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(calls) != 1 || !slices.Equal(calls[0], []features.Topic{features.TopicRepos}) {
		t.Fatalf("refresh made updates %v, want one naming the repos topic", calls)
	}
}

func writeEntries(t *testing.T, r *Repositories, doc string) {
	t.Helper()

	if err := os.WriteFile(r.entriesPath(), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

// command runs the module's command name.
func command(t *testing.T, r *Repositories, name, arg string) error {
	t.Helper()

	for _, c := range r.Module().Commands {
		if c.Name == name {
			quit, err := c.Run(t.Context(), arg)
			if quit {
				t.Errorf("%s quits", name)
			}

			return err
		}
	}

	t.Fatalf("the module has no command %s", name)

	return nil
}

func TestRepoNames(t *testing.T) {
	t.Parallel()

	got := repoNames([]string{"group/lesson", ".", "patrol", "group/gateway"})
	if want := []string{"patrol", "group/gateway", "group/lesson"}; !slices.Equal(got, want) {
		t.Errorf("repoNames = %v, want %v", got, want)
	}

	if got := repoNames(nil); !slices.Equal(got, []string{"patrol"}) {
		t.Errorf("empty walk = %v", got)
	}
}

// factsFixture lays out patrol's root, three checkouts (svc, other and a broken one) and their worktrees, files the part
// and the review that own two of them, and runs the job once; it returns the facts, the part's and the review's ids.
func factsFixture(t *testing.T) (facts []web.RepoFact, part, review int64) {
	t.Helper()

	r, h := reposRig(t)
	ctx := t.Context()
	pp := r.c.Paths
	repos := pp.Repos

	newRepo(t, pp.Root)
	gitIn(t, pp.Root, "worktree", "add", "-q", "-b", "steward-i7", filepath.Join(pp.Work, "issues", "lanes", "i7"))

	svc, other := filepath.Join(repos, "grp", "svc"), filepath.Join(repos, "grp", "other")
	newRepo(t, svc)
	newRepo(t, other)
	mkdirs(t, filepath.Join(repos, "grp", "broken", ".git"))

	gitIn(t, svc, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, svc, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gitIn(t, svc, "checkout", "-q", "-b", "side")
	gitIn(t, svc, "worktree", "add", "-q", "-b", "AB-1-api", filepath.Join(svc, ".claude", "worktrees", "AB-1-api"))
	gitIn(t, other, "worktree", "add", "-q", "-b", "AB-2-x", filepath.Join(other, ".claude", "worktrees", "AB-2-x"))
	gitIn(t, other, "worktree", "add", "-q", "--detach", filepath.Join(other, ".claude", "worktrees", "review-9"))
	gitIn(t, other, "worktree", "add", "-q", "--detach", filepath.Join(other, ".claude", "worktrees", "stray"))

	writeEntries(t, r, "grp/svc: {description: the service, kind: work, tags: [go], limits: [no push rights], "+
		"depends: [grp/broken], notes: run make env}\ngrp/broken: {}\ngrp/zed: {kind: personal}\ngrp/ant: {}\n")
	r.c.Tasks.SetRepositories(repocfg.Config{"grp/svc": {Worktree: repocfg.Worktree{Setup: []string{"make", "dev"}}}})

	part, err := r.c.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: "task:AB-1", Title: "svc", Task: "AB-1",
		Repo: "grp/svc", Branch: "AB-1-api"})
	if err != nil {
		t.Fatal(err)
	}

	review, _, err = r.c.Tracker.UpsertReview(ctx, &tracker.MRReview{MR: "https://gl.example/grp/other/-/merge_requests/9",
		Repo: "grp/other", Branch: "feature", Title: "t", Author: "a", Head: "abc"})
	if err != nil {
		t.Fatal(err)
	}

	h.board.Update(func(b *dashboard.Board) {
		b.Tasks = []tasks.Task{{Key: "AB-2", Worktrees: []tasks.Worktree{{Repo: "grp/other", Branch: "AB-2-x",
			Path: filepath.Join(other, ".claude", "worktrees", "AB-2-x")}}}}
		b.Devkubes = []web.DevkubeRow{{Context: "kind-dev", Namespace: "ns1", Holder: "AB-1",
			Worktree: filepath.Join(svc, ".claude", "worktrees", "AB-1-api")}}
	})

	if err = r.refresh(ctx); err != nil {
		t.Fatal(err)
	}

	h.board.View(func(b *dashboard.Board) { facts = b.RepoFacts })

	return facts, part, review
}

func TestRefreshRepoFacts(t *testing.T) {
	t.Parallel()

	facts, part, review := factsFixture(t)

	names := make([]string, 0, len(facts))
	for _, f := range facts {
		names = append(names, f.Repo)
	}

	if want := []string{"patrol", "grp/broken", "grp/other", "grp/svc", "grp/ant", "grp/zed"}; !slices.Equal(names, want) {
		t.Fatalf("repos %v, want %v", names, want)
	}

	checkPatrolAndBroken(t, &facts[0], &facts[1])
	checkOtherOwners(t, &facts[2], review)
	checkSvc(t, &facts[3], part)
	checkMissing(t, facts[4:])
}

func checkMissing(t *testing.T, missing []web.RepoFact) {
	t.Helper()

	for k := range missing {
		checkNoCheckout(t, &missing[k])
	}

	if missing[1].Kind != "personal" || !strings.HasSuffix(missing[1].Path, filepath.Join("repos", "grp", "zed")) {
		t.Errorf("grp/zed %+v", &missing[1])
	}
}

func checkNoCheckout(t *testing.T, m *web.RepoFact) {
	t.Helper()

	if !m.NoCheckout || !m.Registered || m.Error != "" || m.Branch != "" {
		t.Errorf("no-checkout fact %+v", m)
	}

	if m.Worktrees == nil || m.At == 0 || m.Setup == nil {
		t.Errorf("no-checkout fact lacks its lists, read time or setup: %+v", m)
	}
}

func checkPatrolAndBroken(t *testing.T, self, broken *web.RepoFact) {
	t.Helper()

	if len(self.Worktrees) != 1 || self.Worktrees[0].Owner != "issue" || self.Worktrees[0].Ref != "7" || self.Registered ||
		self.Setup != nil {
		t.Errorf("patrol %+v", self)
	}

	if broken.Error == "" || !broken.Registered || broken.Worktrees == nil {
		t.Errorf("broken checkout %+v", broken)
	}
}

func checkOtherOwners(t *testing.T, other *web.RepoFact, review int64) {
	t.Helper()

	owners := map[string]web.WorktreeFact{}
	for _, w := range other.Worktrees {
		owners[filepath.Base(w.Path)] = w
	}

	if o := owners["AB-2-x"]; o.Owner != "task" || o.Ref != "AB-2" || o.Task != "AB-2" {
		t.Errorf("task worktree %+v", o)
	}

	if o := owners["review-9"]; o.Owner != "review" || o.Ref != strconv.FormatInt(review, 10) {
		t.Errorf("review worktree %+v", o)
	}

	if o := owners["stray"]; o.Owner != "" || o.Branch != "DETACHED" || other.Registered {
		t.Errorf("unowned worktree %+v in %+v", o, other)
	}
}

func checkSvc(t *testing.T, s *web.RepoFact, part int64) {
	t.Helper()

	if !s.Registered || s.Kind != "work" || s.Description != "the service" || s.Branch != "side" || s.Default != "main" || !s.OffDefault {
		t.Errorf("svc %+v", s)
	}

	if !slices.Equal(s.Tags, []string{"go"}) || !slices.Equal(s.Limits, []string{"no push rights"}) {
		t.Errorf("svc tags %v, limits %v", s.Tags, s.Limits)
	}

	checkSvcEntry(t, s)
	checkSvcSetup(t, s.Setup)
	checkSvcWorktree(t, s.Worktrees, part)
}

func checkSvcEntry(t *testing.T, s *web.RepoFact) {
	t.Helper()

	if !slices.Equal(s.Depends, []string{"grp/broken"}) || s.Notes != "run make env" || s.At == 0 || s.NoCheckout {
		t.Errorf("svc depends %v, notes %q, at %d", s.Depends, s.Notes, s.At)
	}
}

// checkSvcSetup: the repo overrides setup only; copy and after come from the config.
func checkSvcSetup(t *testing.T, su *web.WorktreeSetupFact) {
	t.Helper()

	if su == nil {
		t.Fatal("svc has no setup")
	}

	if su.SetupFrom != "repo" || !slices.Equal(su.Setup, []string{"make", "dev"}) {
		t.Errorf("svc setup %+v", su)
	}

	if su.CopyFrom != "config" || len(su.Copy) == 0 || su.AfterFrom != "config" || su.After != "" {
		t.Errorf("svc copy and after %+v", su)
	}
}

func checkSvcWorktree(t *testing.T, trees []web.WorktreeFact, part int64) {
	t.Helper()

	if len(trees) != 1 {
		t.Fatalf("svc worktrees %+v", trees)
	}

	w := trees[0]
	if w.Owner != "part" || w.Ref != strconv.FormatInt(part, 10) || w.Task != "AB-1" || w.Devkube != "ns1" {
		t.Errorf("svc worktree %+v", w)
	}
}

// settleRepoIssues closes every issue the repos job filed.
func settleRepoIssues(t *testing.T, r *Repositories) {
	t.Helper()

	list, err := r.c.Tracker.List(t.Context(), tracker.Filter{States: tracker.OpenStates()})
	if err != nil {
		t.Fatal(err)
	}

	for k := range list {
		if err = r.c.Tracker.SetState(t.Context(), list[k].ID, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}
}

func repoRefs(t *testing.T, r *Repositories) []string {
	t.Helper()

	refs, err := r.c.Tracker.PlanRefs(t.Context(), tracker.OriginSteward, "repos:")
	if err != nil {
		t.Fatal(err)
	}

	out := make([]string, 0, len(refs))
	for ref := range refs {
		out = append(out, ref)
	}

	slices.Sort(out)

	return out
}

func TestFileRepoIssuesBootstrap(t *testing.T) {
	t.Parallel()

	r, _ := reposRig(t)
	ctx := t.Context()
	entries := repocfg.Entries{"grp/kept": {}, "grp/old": {}, "patrol": {}}
	checkouts := []string{"grp/kept", "grp/new", "patrol"}

	fileOnce := func(walked bool) {
		t.Helper()

		if err := r.fileRepoIssues(ctx, checkouts, walked, entries); err != nil {
			t.Fatal(err)
		}
	}

	if err := r.fileRepoIssues(ctx, nil, true, entries); err != nil || len(repoRefs(t, r)) != 0 {
		t.Fatalf("no checkouts filed %v, %v", repoRefs(t, r), err)
	}

	fileOnce(true)
	fileOnce(true)

	if got := repoRefs(t, r); !slices.Equal(got, []string{repocfg.RefBootstrap}) {
		t.Fatalf("before the bootstrap settles: %v", got)
	}

	settleRepoIssues(t, r)
	fileOnce(false)

	want := []string{repocfg.RefBootstrap, "repos:new grp/new"}
	if got := repoRefs(t, r); !slices.Equal(got, want) {
		t.Fatalf("after a walk error: %v, want %v", got, want)
	}

	fileOnce(true)

	want = []string{repocfg.RefBootstrap, "repos:gone grp/old", "repos:new grp/new"}
	if got := repoRefs(t, r); !slices.Equal(got, want) {
		t.Fatalf("after a clean walk: %v, want %v", got, want)
	}

	settleRepoIssues(t, r)
	fileOnce(true)

	if got := repoRefs(t, r); !slices.Equal(got, want) {
		t.Errorf("a pass after those issues closed filed %v", got)
	}
}

func TestRepoAnalyzeCommand(t *testing.T) {
	t.Parallel()

	r, h := reposRig(t)

	newRepo(t, filepath.Join(r.c.Paths.Repos, "grp", "svc"))
	writeEntries(t, r, "grp/gone: {}\n")

	for _, repo := range []string{"grp/svc", "grp/svc", "grp/gone"} {
		if err := command(t, r, CmdAnalyze, repo); err != nil {
			t.Fatalf("repo-analyze %s: %v", repo, err)
		}
	}

	if refs := repoRefs(t, r); len(refs) != 3 {
		t.Errorf("filed %v, want three analyze refs", refs)
	}

	for _, repo := range []string{"patrol", "grp/none", "../x", ".", "/abs"} {
		if err := command(t, r, CmdAnalyze, repo); err == nil {
			t.Errorf("repo-analyze %s was accepted", repo)
		}
	}

	if got := repoRefs(t, r); len(got) != 3 {
		t.Errorf("a refused repo filed %v", got)
	}

	if got := h.jobsRan(); len(got) != 8 || slices.ContainsFunc(got, func(id string) bool { return id != dispatch.JobItemSteps }) {
		t.Errorf("the commands ran jobs %v, want the items job after each", got)
	}
}
