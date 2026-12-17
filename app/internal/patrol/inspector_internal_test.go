package patrol

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/gitlab"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/reviewflow"
	"patrol/internal/reviews"
	"patrol/internal/tracker"
)

const glWeb = "https://gl.test/g/svc/-/merge_requests/"

// fakeGL serves GitLab for the MRs by number and records the paths it was asked for.
type fakeGL struct {
	mu          sync.Mutex
	paths       []string
	mrs         map[string]string // the MR response
	approvals   map[string]string
	discussions map[string]string
	versions    map[string]string // a version id to its diff text
}

func (g *fakeGL) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	g.paths = append(g.paths, r.URL.Path)
	g.mu.Unlock()

	rec := httptest.NewRecorder()
	path := r.URL.Path
	_, n, _ := strings.Cut(path, "/merge_requests/")
	n, _, _ = strings.Cut(n, "/")

	switch {
	case path == "/api/v4/user":
		_, _ = rec.WriteString(`{"username":"me"}`)
	case strings.HasSuffix(path, "/versions"):
		_, _ = rec.WriteString(`[{"id":1,"head_commit_sha":"a1"},{"id":2,"head_commit_sha":"a2"}]`)
	case strings.Contains(path, "/versions/"):
		id := path[strings.LastIndex(path, "/")+1:]
		_, _ = rec.WriteString(`{"id":` + id + `,"state":"collected","diffs":[{"new_path":"f.go","diff":` + strconv.Quote(g.versions[id]) + `}]}`)
	case strings.HasSuffix(path, "/approvals"):
		_, _ = rec.WriteString(cmp.Or(g.approvals[n], `{"approved_by":[]}`))
	case strings.HasSuffix(path, "/draft_notes"):
		_, _ = rec.WriteString(`[]`)
	case strings.HasSuffix(path, "/discussions"):
		_, _ = rec.WriteString(cmp.Or(g.discussions[n], `[]`))
	default:
		_, _ = rec.WriteString(g.mrs[n])
	}

	return rec.Result(), nil
}

func (g *fakeGL) asked(n string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, p := range g.paths {
		if strings.Contains(p, "/merge_requests/"+n) {
			return true
		}
	}

	return false
}

// mrJSON is an MR response; reviewers are the usernames listed.
func mrJSON(sha, state, pipeline string, draft bool, reviewers ...string) string {
	users := make([]string, len(reviewers))
	for k, u := range reviewers {
		users[k] = `{"username":"` + u + `"}`
	}

	return fmt.Sprintf(`{"sha":%q,"state":%q,"draft":%t,"title":"T","source_branch":"feat","author":{"username":"ann"},`+
		`"reviewers":[%s],"head_pipeline":{"sha":%q,"status":%q}}`, sha, state, draft, strings.Join(users, ","), sha, pipeline)
}

func reviewPatrol(t *testing.T, gl *fakeGL) *Patrol {
	t.Helper()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)

	cfg := &gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}, Parallel: 2}
	p.reviews = reviews.New(&paths.Paths{Repos: t.TempDir()}, gitlab.NewWithHTTP(cfg, &http.Client{Transport: gl}))

	return p
}

// fileMR files the review of MR n at head and moves it through the states to the last one.
func fileMR(t *testing.T, p *Patrol, n, head, pipeline string, states ...tracker.State) int64 {
	t.Helper()

	id, _, err := p.tracker.UpsertReview(t.Context(), &tracker.MRReview{MR: glWeb + n, Repo: "g/svc", Branch: "feat", Title: "T",
		Author: "ann", Head: head, Pipeline: pipeline})
	if err != nil {
		t.Fatal(err)
	}

	for _, to := range states {
		wait := tracker.Waiting{}
		if to == tracker.StateWaiting {
			wait.Reason = tracker.WaitAuthor
		}

		if err = p.tracker.SetState(t.Context(), id, tracker.RolePatrol, to, wait); err != nil {
			t.Fatal(err)
		}
	}

	return id
}

func TestReviewConsoleRefusesWithoutWorktree(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{})
	id := fileMR(t, p, "1", "a1", "running")

	_, err := p.command(t.Context(), cmdReviewConsole, strconv.FormatInt(id, 10))
	if err == nil || !strings.Contains(err.Error(), "has no worktree") {
		t.Fatalf("err %v, want a missing worktree", err)
	}
}

func TestReviewConsoleRefusesNonReview(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{})

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: "area:keeper", Title: "Fix"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = p.command(t.Context(), cmdReviewConsole, strconv.FormatInt(id, 10)); err == nil || !strings.Contains(err.Error(), "not a review") {
		t.Fatalf("err %v, want not a review", err)
	}
}

func TestReviewConsoleBadArg(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{})

	for _, arg := range []string{"", "1 2"} {
		if _, err := p.command(t.Context(), cmdReviewConsole, arg); err == nil || !strings.Contains(err.Error(), "bad arguments") {
			t.Errorf("arg %q: err %v, want bad arguments", arg, err)
		}
	}
}

func TestReviewDetailWorktreeOnlyWhenPresent(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{})
	id := fileMR(t, p, "1", "a1", "running")
	key := strconv.FormatInt(id, 10)

	d, err := reviewDesk{p}.Review(t.Context(), key)
	if err != nil || d == nil {
		t.Fatalf("detail %v, err %v", d, err)
	}

	if d.Worktree != "" {
		t.Errorf("worktree %q without the folder, want empty", d.Worktree)
	}

	item, err := p.tracker.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	dir := p.reviews.Dir(&item)
	if err = os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if d, err = (reviewDesk{p}).Review(t.Context(), key); err != nil || d.Worktree != dir {
		t.Errorf("worktree %q, err %v, want %q", d.Worktree, err, dir)
	}
}

func wantItem(t *testing.T, p *Patrol, id int64, state tracker.State, head string) *tracker.Item {
	t.Helper()

	i, err := p.tracker.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	if i.State != state || i.Extra.Head != head {
		t.Fatalf("#%d is %s at %s, want %s at %s", id, i.State, i.Extra.Head, state, head)
	}

	return &i
}

var waitingStates = []tracker.State{tracker.StateWorking, tracker.StateWaiting}

func TestRefreshReviewUpdatesOneReview(t *testing.T) {
	t.Parallel()

	gl := &fakeGL{
		mrs:      map[string]string{"1": mrJSON("a2", "opened", "success", false, "me"), "2": mrJSON("b9", "opened", "success", false, "me")},
		versions: map[string]string{"1": "@@ -1 +1 @@\n+x\n", "2": "@@ -1 +1 @@\n+y\n"},
	}
	p := reviewPatrol(t, gl)
	first := fileMR(t, p, "1", "a1", "running", waitingStates...)
	other := fileMR(t, p, "2", "b1", "running")

	if _, err := p.command(t.Context(), cmdReviewRefresh, strconv.FormatInt(first, 10)); err != nil {
		t.Fatal(err)
	}

	i := wantItem(t, p, first, tracker.StateWorking, "a2")
	if i.Extra.Pipeline != "success" {
		t.Errorf("pipeline %q, want success", i.Extra.Pipeline)
	}

	if i = wantItem(t, p, other, tracker.StateNew, "b1"); i.Extra.Pipeline != "running" || gl.asked("2") {
		t.Errorf("the other review changed: pipeline %q, asked %t", i.Extra.Pipeline, gl.asked("2"))
	}
}

func TestRefreshReviewKeepsRebase(t *testing.T) {
	t.Parallel()

	gl := &fakeGL{
		mrs:      map[string]string{"1": mrJSON("a2", "opened", "failed", true, "me")},
		versions: map[string]string{"1": "@@ -1 +1 @@\n+x\n", "2": "@@ -4 +4 @@\n+x\n"},
	}
	p := reviewPatrol(t, gl)
	id := fileMR(t, p, "1", "a1", "running", waitingStates...)

	if err := p.refreshReview(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	if i := wantItem(t, p, id, tracker.StateWaiting, "a2"); !i.Extra.Draft || i.Extra.Pipeline != "failed" {
		t.Errorf("draft %t pipeline %q, want draft and failed", i.Extra.Draft, i.Extra.Pipeline)
	}
}

func (g *fakeGL) approvePosts() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	n := 0

	for _, p := range g.paths {
		if strings.HasSuffix(p, "/approve") {
			n++
		}
	}

	return n
}

// rebasedReview files MR 1 as a done review read at a1 and polled again at a2 with the same patches and no approval.
func rebasedReview(t *testing.T, auto bool) (p *Patrol, gl *fakeGL, id int64) {
	t.Helper()

	gl = &fakeGL{
		mrs:      map[string]string{"1": mrJSON("a2", "opened", "success", false, "me")},
		versions: map[string]string{"1": "@@ -1 +1 @@\n+x\n", "2": "@@ -4 +4 @@\n+x\n"},
	}
	p = reviewPatrol(t, gl)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{Review: reviewflow.Deps{Reviewer: p.reviews,
		Match: matchFunc(func(context.Context, *tracker.Item) (string, bool) { return tracker.LevelApprove, true })}})
	id = fileMR(t, p, "1", "a1", "success", tracker.StateWorking)

	st, err := p.tracker.StartStep(t.Context(), id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = p.tracker.EndReview(t.Context(), &st, &tracker.End{Result: tracker.ResClean, Tree: "a1"}); err != nil {
		t.Fatal(err)
	}

	err = p.tracker.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) {
		x.Auto, x.Verdict = auto, contract.VerdictApprove
	})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	i, err := p.tracker.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	i.Shape.Level = tracker.LevelApprove

	if err = p.tracker.SetShape(t.Context(), id, &i.Shape); err != nil {
		t.Fatal(err)
	}

	return p, gl, id
}

func rebasePoll(t *testing.T, p *Patrol) {
	t.Helper()

	m := tracker.MRReview{MR: glWeb + "1", Repo: "g/svc", Head: "a2", Author: "ann", Pipeline: "success"}
	if err := p.applyReviewMR(t.Context(), &m); err != nil {
		t.Fatal(err)
	}
}

func TestRebaseDroppedAutoApprovalApprovesAgain(t *testing.T) {
	t.Parallel()

	p, gl, id := rebasedReview(t, true)

	rebasePoll(t, p)

	wantItem(t, p, id, tracker.StateDone, "a2")

	if n := gl.approvePosts(); n != 1 {
		t.Fatalf("approved %d times, want the dropped approval given again once", n)
	}

	asks, err := p.areaRuns().OpenAsksOfItem(t.Context(), id)
	if err != nil || len(asks) != 0 {
		t.Fatalf("asks %v, err %v, want none for an auto approval", asks, err)
	}
}

func TestRebaseDroppedHandApprovalAsksTheUser(t *testing.T) {
	t.Parallel()

	// A hand approval is known from the review's verdict or seen by a poll of the done review before the rebase.
	for _, seenByPoll := range []bool{false, true} {
		p, gl, id := rebasedReview(t, false)

		if seenByPoll {
			err := p.tracker.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.Verdict = "" })
			if err != nil {
				t.Fatal(err)
			}

			m := tracker.MRReview{MR: glWeb + "1", Repo: "g/svc", Head: "a1", Author: "ann", Pipeline: "success", Approved: true}
			if err = p.applyReviewMR(t.Context(), &m); err != nil {
				t.Fatal(err)
			}
		}

		rebasePoll(t, p)
		rebasePoll(t, p)

		wantItem(t, p, id, tracker.StateDone, "a2")

		asks, err := p.areaRuns().OpenAsksOfItem(t.Context(), id)
		if err != nil || len(asks) != 1 || gl.approvePosts() != 0 {
			t.Fatalf("seen by poll %t: asks %v, err %v, approved %d, want one ask and no approve", seenByPoll, asks, err,
				gl.approvePosts())
		}
	}
}

func TestRefreshReviewSettlesGone(t *testing.T) {
	t.Parallel()

	for name, mr := range map[string]string{
		"merged":  mrJSON("a1", "merged", "success", false, "me"),
		"closed":  mrJSON("a1", "closed", "success", false, "me"),
		"removed": mrJSON("a1", "opened", "success", false, "bob"),
	} {
		for to, want := range map[tracker.State]tracker.State{tracker.StateNew: tracker.StateWontfix, tracker.StateWaiting: tracker.StateDone} {
			t.Run(name+"/"+string(to), func(t *testing.T) {
				t.Parallel()

				p := reviewPatrol(t, &fakeGL{mrs: map[string]string{"1": mr, "2": mrJSON("b9", "opened", "success", false, "me")}})

				var id int64
				if to == tracker.StateNew {
					id = fileMR(t, p, "1", "a1", "success")
				} else {
					id = fileMR(t, p, "1", "a1", "success", waitingStates...)
				}

				other := fileMR(t, p, "2", "b1", "success")

				if err := p.refreshReview(t.Context(), id); err != nil {
					t.Fatal(err)
				}

				wantItem(t, p, id, want, "a1")
				wantItem(t, p, other, tracker.StateNew, "b1")
			})
		}
	}
}

func TestRefreshReviewSettlesApproved(t *testing.T) {
	t.Parallel()

	approved := `{"approved_by":[{"user":{"username":"me"}}]}`

	gl := &fakeGL{
		mrs:       map[string]string{"1": mrJSON("a1", "opened", "success", false, "me"), "2": mrJSON("a1", "opened", "success", false, "me")},
		approvals: map[string]string{"1": approved, "2": approved},
	}
	p := reviewPatrol(t, gl)
	fresh := fileMR(t, p, "1", "a1", "success")
	waiting := fileMR(t, p, "2", "a1", "success", waitingStates...)

	for _, id := range []int64{fresh, waiting} {
		if err := p.refreshReview(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}

	wantItem(t, p, fresh, tracker.StateWontfix, "a1")
	wantItem(t, p, waiting, tracker.StateDone, "a1")

	// The job meets the settled reviews at every poll and leaves them settled.
	for range 2 {
		for _, n := range []string{"1", "2"} {
			m := tracker.MRReview{MR: glWeb + n, Repo: "g/svc", Head: "a1", Author: "ann", Pipeline: "success", Approved: true}
			if err := p.applyReviewMR(t.Context(), &m); err != nil {
				t.Fatal(err)
			}
		}
	}

	wantItem(t, p, fresh, tracker.StateWontfix, "a1")
	wantItem(t, p, waiting, tracker.StateDone, "a1")
}

func TestRefreshReviewSettlesApprovedInWork(t *testing.T) {
	t.Parallel()

	approved := `{"approved_by":[{"user":{"username":"me"}}]}`

	gl := &fakeGL{
		mrs:       map[string]string{"1": mrJSON("a1", "opened", "success", false, "me"), "2": mrJSON("a1", "opened", "success", false, "me")},
		approvals: map[string]string{"1": approved, "2": approved},
	}
	p := reviewPatrol(t, gl)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})
	working := fileMR(t, p, "1", "a1", "success", tracker.StateWorking)
	asking := fileMR(t, p, "2", "a1", "success", tracker.StateWorking, tracker.StateAsking)

	for _, id := range []int64{working, asking} {
		if err := p.refreshReview(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}

	wantItem(t, p, working, tracker.StateDone, "a1")
	wantItem(t, p, asking, tracker.StateDone, "a1")

	for _, n := range []string{"1", "2"} {
		m := tracker.MRReview{MR: glWeb + n, Repo: "g/svc", Head: "a1", Author: "ann", Pipeline: "success", Approved: true}
		if err := p.applyReviewMR(t.Context(), &m); err != nil {
			t.Fatal(err)
		}
	}

	wantItem(t, p, working, tracker.StateDone, "a1")
	wantItem(t, p, asking, tracker.StateDone, "a1")
}

func TestApplyReviewMRReviewsApprovedNewHead(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{versions: map[string]string{"1": "@@ -1 +1 @@\n+x\n", "2": "@@ -1 +1 @@\n+y\n"}})
	id := fileMR(t, p, "1", "a1", "success", waitingStates...)

	m := tracker.MRReview{MR: glWeb + "1", Repo: "g/svc", Head: "a2", Author: "ann", Pipeline: "success", Approved: true}
	if err := p.applyReviewMR(t.Context(), &m); err != nil {
		t.Fatal(err)
	}

	wantItem(t, p, id, tracker.StateWorking, "a2")
}

func TestRefreshReviewForwardsReplies(t *testing.T) {
	t.Parallel()

	gl := &fakeGL{
		mrs: map[string]string{"1": mrJSON("a1", "opened", "success", false, "me")},
		discussions: map[string]string{"1": `[{"id":"d1","notes":[
			{"author":{"username":"me"},"resolvable":true,"resolved":false,"created_at":"2026-01-01T00:00:00Z","body":"fix"},
			{"author":{"username":"ann"},"created_at":"2026-01-02T00:00:00Z","body":"done\nmore"}]}]`},
	}
	p := reviewPatrol(t, gl)
	id := fileMR(t, p, "1", "a1", "success", waitingStates...)

	for range 2 {
		if err := p.refreshReview(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}

	i := wantItem(t, p, id, tracker.StateWaiting, "a1")
	if i.Extra.ReplyAt != "2026-01-02T00:00:00Z" || len(i.Extra.Replies) != 1 {
		t.Errorf("reply at %q replies %q, want the one reply stored", i.Extra.ReplyAt, i.Extra.Replies)
	}

	msgs, err := p.areaRuns().Messages(t.Context(), leader.Inspector, 10, false)
	if err != nil || len(msgs) != 1 || !strings.Contains(msgs[0].Body, "the author replied") {
		t.Fatalf("messages %+v %v, want the reply told once", msgs, err)
	}
}

func TestForwardRepliesOfDoneReview(t *testing.T) {
	t.Parallel()

	const replied = `[{"id":"d1","notes":[
		{"author":{"username":"me"},"resolvable":true,"resolved":true,"created_at":"2026-01-01T00:00:00Z","body":"fix"},
		{"author":{"username":"ann"},"created_at":"2026-01-02T00:00:00Z","body":"done"}]}]`

	gl := &fakeGL{discussions: map[string]string{"1": replied, "2": replied, "3": replied}}
	p := reviewPatrol(t, gl)
	done := []tracker.State{tracker.StateWorking, tracker.StateDone}
	listed := fileMR(t, p, "1", "a1", "success", done...)
	gone := fileMR(t, p, "2", "a1", "success", done...)
	stopped := fileMR(t, p, "3", "a1", "success", waitingStates...)

	noErr(t, p.tracker.SetRun(t.Context(), stopped, tracker.AuthorUser, tracker.RunStop))

	for range 2 {
		noErr(t, p.forwardReplies(t.Context(), []string{glWeb + "1", glWeb + "3"}))
	}

	for id, want := range map[int64]int{listed: 1, gone: 0, stopped: 0} {
		if i, err := p.tracker.Get(t.Context(), id); err != nil || len(i.Extra.Replies) != want || len(i.Extra.Unread()) != want {
			t.Errorf("#%d keeps %q %v, want %d", id, i.Extra.Replies, err, want)
		}
	}

	msgs, err := p.areaRuns().Messages(t.Context(), leader.Inspector, 10, false)
	if err != nil || len(msgs) != 1 || !strings.Contains(msgs[0].Body, "d1: done") {
		t.Fatalf("messages %+v %v, want the listed review's reply told once", msgs, err)
	}
}

func TestPollKeepsReviewStartedAgain(t *testing.T) {
	t.Parallel()

	gl := &fakeGL{
		mrs:       map[string]string{"1": mrJSON("a1", "opened", "success", false, "me")},
		approvals: map[string]string{"1": `{"approved_by":[{"user":{"username":"me"}}]}`},
	}
	p := reviewPatrol(t, gl)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	// No poll has seen the approval yet, so the command marks it.
	id := fileMR(t, p, "1", "a1", "success", tracker.StateWorking, tracker.StateDone)
	arg := strconv.FormatInt(id, 10)

	if _, err := p.command(t.Context(), cmdReviewTake, arg+" -- look at the lock"); err != nil {
		t.Fatal(err)
	}

	noErr(t, p.refreshReview(t.Context(), id))

	if i := wantItem(t, p, id, tracker.StateWorking, "a1"); i.Extra.Verdict != contract.VerdictApprove {
		t.Errorf("verdict %q, want the standing approval's mark", i.Extra.Verdict)
	}

	cs, err := p.tracker.Comments(t.Context(), id)
	if err != nil || len(cs) == 0 || cs[0].Body != "look at the lock" {
		t.Errorf("comments %+v %v, want the note", cs, err)
	}
}

func TestNewApprovalSettlesReviewStartedAgain(t *testing.T) {
	t.Parallel()

	gl := &fakeGL{mrs: map[string]string{"1": mrJSON("a1", "opened", "success", false, "me")}}
	p := reviewPatrol(t, gl)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	// The marks outlived an approval the MR no longer has.
	id := fileMR(t, p, "1", "a1", "success", tracker.StateWorking, tracker.StateDone)
	noErr(t, p.tracker.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) {
		x.Auto, x.Verdict = true, contract.VerdictApprove
	}))

	if _, err := p.command(t.Context(), cmdReviewTake, strconv.FormatInt(id, 10)); err != nil {
		t.Fatal(err)
	}

	if i := wantItem(t, p, id, tracker.StateWorking, "a1"); i.Extra.Auto || i.Extra.Verdict != "" {
		t.Errorf("auto %t, verdict %q, want no mark of the dropped approval", i.Extra.Auto, i.Extra.Verdict)
	}

	gl.approvals = map[string]string{"1": `{"approved_by":[{"user":{"username":"me"}}]}`}

	noErr(t, p.refreshReview(t.Context(), id))
	wantItem(t, p, id, tracker.StateDone, "a1")
}

func TestTakeRefusesClosedMR(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{mrs: map[string]string{"1": mrJSON("a1", "merged", "success", false, "me")}})
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})
	id := fileMR(t, p, "1", "a1", "success", tracker.StateWorking, tracker.StateDone)

	_, err := p.command(t.Context(), cmdReviewTake, strconv.FormatInt(id, 10))
	if err == nil || !strings.Contains(err.Error(), "closed or merged") {
		t.Fatalf("err %v, want the closed MR named", err)
	}

	wantItem(t, p, id, tracker.StateDone, "a1")
}

func TestInspectorDeepListsNewFindings(t *testing.T) {
	t.Parallel()

	p, ctx := reviewPatrol(t, &fakeGL{}), t.Context()
	id := fileMR(t, p, "1", "a1", "success", tracker.StateWorking)

	st, err := p.tracker.StartStep(ctx, id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)

	_, err = p.tracker.EndReview(ctx, &st, &tracker.End{Result: tracker.ResFindings, Output: tracker.Output{
		Findings: []contract.Finding{{Severity: contract.SeverityShould, Text: "rename the flag"}},
	}})
	noErr(t, err)

	deep := func() string {
		var b strings.Builder
		noErr(t, p.inspectorBrief(ctx).Deep(&b))

		return b.String()
	}
	// started moves the last deep pass's start against the step's end.
	started := func(by int) {
		_, xerr := p.db.ExecContext(ctx, `UPDATE area_run SET started = (SELECT ended FROM item_step) + ?`, by)
		noErr(t, xerr)
	}

	if got := deep(); !strings.Contains(got, "rename the flag") || !strings.Contains(got, glWeb+"1") {
		t.Errorf("first pass lacks the finding:\n%s", got)
	}

	endDeep(t, p, leader.Inspector, "judged one")
	started(10)

	if got := deep(); strings.Contains(got, "rename the flag") || strings.Contains(got, glWeb+"1") {
		t.Errorf("a judged finding came back:\n%s", got)
	}

	started(-10)

	if got := deep(); !strings.Contains(got, "rename the flag") {
		t.Errorf("a finding newer than the last pass is missing:\n%s", got)
	}
}

func TestRefreshReviewRefusesOtherItems(t *testing.T) {
	t.Parallel()

	p := reviewPatrol(t, &fakeGL{})

	issue, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "bug"})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.refreshReview(t.Context(), issue); err == nil {
		t.Error("an issue was refreshed as a review")
	}
}
