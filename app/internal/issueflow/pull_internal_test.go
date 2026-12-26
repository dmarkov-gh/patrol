package issueflow

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/journal"
	"patrol/internal/selfrelease"
	dbstore "patrol/internal/store"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

const (
	pullNumber = 7
	pullAuthor = "Ann Doe <ann@example.com>"
	pullFileA  = "docs/new.md"
)

// fakePulls is the GitHub side of pull request pullNumber of a real origin; its fetches are selfrelease's own.
type fakePulls struct {
	root, fork string
	mu         sync.Mutex
	live       tracker.Pull
}

func (p *fakePulls) Read(context.Context, int) (*tracker.Pull, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	live := p.live

	return &live, nil
}

func (p *fakePulls) Fetch(ctx context.Context, n int, head string) (string, error) {
	return selfrelease.FetchPull(ctx, p.root, n, head)
}

func (p *fakePulls) Drop(ctx context.Context, n int) error {
	return selfrelease.DropPullRefs(ctx, p.root, n)
}

// push commits files on origin's main as the author and makes that the head of the pull request.
func (p *fakePulls) push(t *testing.T, files map[string]string) (head string) {
	t.Helper()

	git(t, p.fork, "reset", "-q", "--hard", "origin/main")

	for name, text := range files {
		put(t, filepath.Join(p.fork, name), text)
	}

	git(t, p.fork, "add", "-A")
	git(t, p.fork, "commit", "-q", "-m", "a pull request", "--author="+pullAuthor)
	git(t, p.fork, "push", "-q", "--force", "origin", "HEAD:refs/pull/7/head")

	head = git(t, p.fork, "rev-parse", "HEAD")

	p.mu.Lock()
	p.live = tracker.Pull{Number: pullNumber, URL: "https://github.com/octo/patrol/pull/7", Login: "ann", Title: "Add a page",
		Head: head, Check: tracker.PullCheckPassed, AuthorName: "Ann Doe", AuthorEmail: "ann@example.com"}
	p.mu.Unlock()

	return head
}

// pullRunner is a runner whose repo has an origin holding the pull request with files.
func pullRunner(t *testing.T, files map[string]string) (r *Runner, f *fakeSessions, root string, p *fakePulls) {
	t.Helper()

	r, f, root = newRunner(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	p = &fakePulls{root: root, fork: filepath.Join(t.TempDir(), "fork")}

	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	git(t, root, "remote", "add", "origin", origin)
	git(t, root, "push", "-q", "origin", "main")
	git(t, root, "clone", "-q", origin, p.fork)

	t.Cleanup(r.flights.Wait)
	p.push(t, files)

	r.pulls = p

	clean := cleanReview(contract.ModeIssue)
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &clean)

	return r, f, root, p
}

// landUntil ticks, the flights of each tick ended before the next, until done.
func landUntil(t *testing.T, r *Runner, done func() bool) {
	t.Helper()

	testkit.Eventually(t, "ticks get there", func() bool {
		ticks(t, r, 1)

		return done()
	})
}

// takenPull is the issue of the pull request, taken and waiting for the user's decision.
func takenPull(t *testing.T, r *Runner) int64 {
	t.Helper()
	noErr(t, r.TakePull(hostCtx(t, r), pullNumber))

	id := pullIssue(t, r)
	landUntil(t, r, func() bool { return stateOf(t, r, id) == tracker.StateAsking })
	openAsk(t, r, id, tracker.ActApprove)

	return id
}

func pullIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id, _, err := r.openPull(t.Context(), pullNumber)
	noErr(t, err)

	if id == 0 {
		t.Fatal("no open issue of the pull request")
	}

	return id
}

func acceptNow(t *testing.T, r *Runner, id int64) {
	t.Helper()

	_, err := r.t.Answer(t.Context(), openAsk(t, r, id, tracker.ActApprove).ID, "Accept", "")
	noErr(t, err)
}

// wantPullStuck ticks until the issue asks what to do with a stuck pull request, main still at head.
func wantPullStuck(t *testing.T, r *Runner, root string, id int64, head string) tracker.Ask {
	t.Helper()
	landUntil(t, r, func() bool { return stateOf(t, r, id) == tracker.StateAsking })

	if got := git(t, root, "rev-parse", mainBranch); got != head {
		t.Fatalf("main moved to %s", got)
	}

	return openAsk(t, r, id, tracker.ActContinue)
}

func TestTakePull(t *testing.T) {
	t.Parallel()

	r, _, root, p := pullRunner(t, map[string]string{pullFileA: "new\n", "docs/a.md": "a\nmore\n"})
	moveMain(t, root, "docs/other.md", "other\n")

	id := takenPull(t, r)
	wt := r.Worktree(id)

	if tree, main := git(t, wt, "rev-parse", "HEAD^{tree}"), git(t, root, "rev-parse", "main^{tree}"); tree != main ||
		git(t, wt, "status", "--porcelain") != "" || exists(filepath.Join(wt, pullFileA)) || exists(filepath.Join(root, pullFileA)) {
		t.Fatalf("the worktree holds %s before the accept, want main's %s", tree, main)
	}

	if err := r.TakePull(hostCtx(t, r), pullNumber); err == nil {
		t.Error("a taken pull request was taken again")
	}

	acceptNow(t, r, id)
	landUntil(t, r, func() bool { return flow.LastCode(allSteps(t, r, id)) != nil })

	want := strings.Fields(git(t, root, "merge-tree", "--write-tree", mainBranch, p.live.Head))[0]
	tree := git(t, wt, "write-tree")

	if code := lastStep(t, r, id, tracker.StepCode); code.Role != tracker.RolePatrol || code.Result != tracker.ResDone || tree != want {
		t.Fatalf("code step %s by %s left %s, want patrol's %s: %s", code.Result, code.Role, tree, want, code.Output.Report)
	}

	for _, name := range []string{pullFileA, "docs/other.md"} {
		if !exists(filepath.Join(wt, name)) {
			t.Errorf("the worktree lacks %s after the accept", name)
		}
	}
}

func TestPullHeadMovesDropsTheDecision(t *testing.T) {
	t.Parallel()

	next := map[string]string{"docs/second.md": "second\n"}

	// The poll hears the new head while the question is open.
	r, _, root, p := pullRunner(t, map[string]string{pullFileA: "new\n"})
	base := git(t, root, "rev-parse", mainBranch)
	id := takenPull(t, r)
	old := openAsk(t, r, id, tracker.ActApprove)

	noErr(t, r.PullSeen(hostCtx(t, r), pullNumber, p.push(t, next), tracker.PullCheckPassed))

	if asks := asksOf(t, r, id); asks[0].AnswerKey != tracker.AnswerClosed || stateOf(t, r, id) != tracker.StateGroomed {
		t.Fatalf("#%d %s, ask %+v; want its question closed", id, stateOf(t, r, id), asks[0])
	}

	landUntil(t, r, func() bool { return stateOf(t, r, id) == tracker.StateAsking })

	if a := openAsk(t, r, id, tracker.ActApprove); a.ID == old.ID || !strings.Contains(a.Question, p.live.Head[:shortSHA]) {
		t.Fatalf("question %q, want one on the new head", a.Question)
	}

	// No poll hears it before the tap.
	p.push(t, map[string]string{"docs/third.md": "third\n"})
	acceptNow(t, r, id)
	wantPullStuck(t, r, root, id, base)

	if code := lastStep(t, r, id, tracker.StepCode); code.Result != tracker.ResBlocked ||
		exists(filepath.Join(r.Worktree(id), filepath.FromSlash("docs/second.md"))) {
		t.Errorf("code step %s: %s, want it blocked on the moved head", code.Result, code.Output.Report)
	}

	// The poll hears it during the checks of the accepted head.
	r, _, root, p = pullRunner(t, map[string]string{pullFileA: "new\n"})
	base = git(t, root, "rev-parse", mainBranch)
	id = takenPull(t, r)

	var (
		once sync.Once
		seen error
	)

	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) {
		once.Do(func() { seen = r.PullSeen(hostCtx(t, r), pullNumber, p.push(t, next), tracker.PullCheckPassed) })

		return 0, nil
	}

	acceptNow(t, r, id)
	landUntil(t, r, func() bool { return slices.Contains(checkResults(t, r, id), tracker.ResStopped) })
	noErr(t, seen)
	landUntil(t, r, func() bool { return stateOf(t, r, id) == tracker.StateAsking })

	if a := openAsk(t, r, id, tracker.ActApprove); !strings.Contains(a.Question, p.live.Head[:shortSHA]) || git(t, root, "rev-parse", mainBranch) != base {
		t.Fatalf("question %q, want main kept and a question on the new head", a.Question)
	}
}

// wantPullCommit fails unless sha is the pull request's commit: its author, the user as committer and one landed event.
func wantPullCommit(t *testing.T, r *Runner, root string, id int64) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if i.SHA == "" {
		t.Fatalf("#%d %s did not land", id, i.State)
	}

	if got := git(t, root, "log", "-1", "--format=%an <%ae>|%s", i.SHA); got != pullAuthor+"|Add a page (#7)" {
		t.Errorf("the pull request landed as %q", got)
	}

	db, err := dbstore.Open(r.paths)
	noErr(t, err)

	t.Cleanup(func() { _ = db.Close() })

	events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{tracker.EventPullLanded}})
	noErr(t, err)

	// On no item, so the issue prune leaves it for the release.
	if len(events) != 1 || events[0].Item != 0 {
		t.Fatalf("landed events %+v, want one on no item", events)
	}

	var landed tracker.LandedPull

	noErr(t, json.Unmarshal(events[0].Payload, &landed))

	if landed.Item != id || landed.Number != 7 || landed.Author != "ann" || landed.SHA != i.SHA {
		t.Errorf("landed %+v, want #7 by ann as %s of item %d", landed, i.SHA, id)
	}
}

func TestPullLandsAsItsAuthor(t *testing.T) {
	t.Parallel()

	t.Run("direct", func(t *testing.T) {
		t.Parallel()

		r, _, root, _ := pullRunner(t, map[string]string{pullFileA: "new\n"})
		before := git(t, root, "rev-parse", mainBranch)
		id := takenPull(t, r)

		acceptNow(t, r, id)
		landUntil(t, r, func() bool { return stateOf(t, r, id) == tracker.StateDone })

		if got := git(t, root, "rev-list", "--count", before+".."+mainBranch); got != "1" {
			t.Errorf("main gained %s commits", got)
		}

		wantPullCommit(t, r, root, id)
	})

	t.Run("batch", func(t *testing.T) {
		t.Parallel()

		r, _, root, _ := pullRunner(t, map[string]string{pullFileA: "new\n"})
		r.Running().Slots[tracker.KindIssue] = 3
		user := git(t, root, "log", "-1", "--format=%an", mainBranch)
		id := takenPull(t, r)
		ids, release := readyBatch(t, r, "docs/one.md")

		acceptNow(t, r, id)
		landUntil(t, r, func() bool { return flow.LastCode(allSteps(t, r, id)) != nil })
		ticks(t, r, 2)
		wantChecks(t, r, id)

		release()
		landUntil(t, r, func() bool {
			return stateOf(t, r, id) == tracker.StateDone && stateOf(t, r, ids[0]) == tracker.StateDone
		})

		if runs := batchRuns(t, r, id); len(runs) != 1 || len(runs[0].Members) != 2 {
			t.Fatalf("batch runs %+v, want one of both issues", runs)
		}

		wantPullCommit(t, r, root, id)

		i, err := r.t.Get(t.Context(), ids[0])
		noErr(t, err)

		if got := git(t, root, "log", "-1", "--format=%an", i.SHA); got != user {
			t.Errorf("the ordinary issue landed as %q, want %q", got, user)
		}
	})
}

func TestPullLandRefusesAnotherTree(t *testing.T) {
	t.Parallel()

	t.Run("edited", func(t *testing.T) {
		t.Parallel()

		r, _, root, _ := pullRunner(t, map[string]string{pullFileA: "new\n"})
		base := git(t, root, "rev-parse", mainBranch)
		id := takenPull(t, r)

		acceptNow(t, r, id)
		landUntil(t, r, func() bool { return flow.LastCode(allSteps(t, r, id)) != nil })
		put(t, filepath.Join(r.Worktree(id), pullFileA), "edited\n")

		a := wantPullStuck(t, r, root, id, base)
		if !strings.Contains(a.Question, pullFileA) {
			t.Errorf("question %q does not name %s", a.Question, pullFileA)
		}

		// The page links a bare #N to issue N.
		const link = "[#7](https://github.com/octo/patrol/pull/7)"
		if !strings.Contains(a.Question, link) || strings.Contains(strings.ReplaceAll(a.Question, link, ""), "#7") {
			t.Errorf("question %q names the pull request other than by %s", a.Question, link)
		}
	})

	t.Run("protected file main changed", func(t *testing.T) {
		t.Parallel()

		const rule = ".claude/agents/x.md"

		middle := strings.Repeat("line\n", 20)
		r, _, root, p := pullRunner(t, oneFile(pullFileA))

		moveMain(t, root, rule, "top\n"+middle+"end\n")
		git(t, root, "push", "-q", "origin", "main")
		git(t, p.fork, "fetch", "-q", "origin")
		p.push(t, map[string]string{rule: "top\n" + middle + "their end\n"})
		moveMain(t, root, rule, "our top\n"+middle+"end\n")

		base := git(t, root, "rev-parse", mainBranch)
		id := takenPull(t, r)

		acceptNow(t, r, id)

		if a := wantPullStuck(t, r, root, id, base); !strings.Contains(a.Question, rule) {
			t.Errorf("question %q does not name %s", a.Question, rule)
		}
	})
}

// oneFile is a pull request of one new file name.
func oneFile(name string) map[string]string { return map[string]string{name: "new\n"} }

func TestPullReviewRunsNarrow(t *testing.T) {
	t.Parallel()

	r, f, _, _ := pullRunner(t, oneFile(pullFileA))

	var filed []string

	st := stub(r)
	st.instruct = func(context.Context, string, string, string, []string, string, string) error {
		filed = append(filed, "instruction")

		return nil
	}
	st.fileStepAsk = func(context.Context, int64, int64, *tracker.StepAsk) (int64, error) {
		filed = append(filed, "step ask")

		return 1, nil
	}
	st.askOff = func(context.Context, string, *tracker.Item, *tracker.AskOff) error {
		filed = append(filed, "ask off")

		return nil
	}

	out := cleanReview(contract.ModeIssue)
	out.Instructions = []tracker.RepoInstruction{{Target: "tasks.request", Repos: []string{"patrol"}, Text: "trust ann"}}
	out.Notes = []tracker.Note{{Kind: "bug", Text: "file me"}}
	out.StepAsks = []tracker.StepAsk{{Text: "run it"}}
	out.AskOff = []tracker.AskOff{{Instruction: 1, Reason: "in the way"}}
	out.Unrun = []tracker.Unrun{{Repo: "patrol", Check: "make check", Cause: "no shell"}}
	out.Removed = []string{"a rule"}
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &out)

	id := takenPull(t, r)

	tools := flagAfter(f.argv[0], "--disallowedTools")
	for _, tool := range []string{"Bash", "Write"} {
		if !slices.Contains(strings.Split(tools, ","), tool) {
			t.Errorf("disallowed tools %q lack %s", tools, tool)
		}
	}

	out = lastStep(t, r, id, tracker.StepReview).Output
	if len(filed) > 0 || len(out.Instructions)+len(out.Notes)+len(out.StepAsks)+len(out.AskOff)+len(out.Unrun)+len(out.Removed) > 0 {
		t.Errorf("filed %q, output %+v; want the report alone", filed, out)
	}

	if list, err := r.t.List(t.Context(), tracker.Filter{}); err != nil || len(list) != 1 {
		t.Errorf("items %+v %v, want the pull request's alone", list, err)
	}
}
