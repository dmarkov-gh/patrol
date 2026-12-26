package reviewflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	"patrol/internal/proc"
	"patrol/internal/reviews"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// fakeReviewer checks every review out in one git dir and records what it posts.
type fakeReviewer struct {
	dir, head string
	posted    []string
	removed   []int64
	changes   int
	approved  int
	mine      bool // my approval stands on the MR
	failOnce  bool // the next Post fails after its first finding
	// prepareErr, when set, is what Prepare returns.
	prepareErr error
	// base, since and baseMoved, when set, go on the Target Prepare returns.
	base, since string
	baseMoved   bool
	description string
	// hold, when set, has that failure wait for it to close once it said so on entered, as if patrol stopped in it.
	hold, entered chan struct{}
	// slow, when set, has Prepare say so on slowEntered and wait for slow to close.
	slow, slowEntered chan struct{}
	prepares          atomic.Int32
	// removeHold, when set, has Remove wait for it to close; removeErr is what Remove returns.
	removeHold chan struct{}
	removeErr  error
	// approveErr is what Approve returns.
	approveErr error
	// replies are the MR's replies by their time; repliesErr is what Replies returns.
	replies    map[string]string
	repliesErr error
}

func (f *fakeReviewer) Replies(_ context.Context, _, _, since string) (notes []string, newest string, err error) {
	newest = since

	for _, at := range slices.Sorted(maps.Keys(f.replies)) {
		if at > since {
			notes, newest = append(notes, f.replies[at]), at
		}
	}

	return notes, newest, f.repliesErr
}

func (f *fakeReviewer) Prepare(_ context.Context, i *tracker.Item) (*reviews.Target, error) {
	f.prepares.Add(1)

	if f.slow != nil {
		f.slowEntered <- struct{}{}

		<-f.slow
	}

	if f.prepareErr != nil {
		return nil, f.prepareErr
	}

	base := cmp.Or(f.base, f.head)

	return &reviews.Target{URL: i.MR, Repo: i.Repo, Worktree: f.dir, Head: f.head, Base: base, Target: "main", Since: f.since,
		BaseMoved: f.baseMoved, Description: f.description}, nil
}

func (f *fakeReviewer) Dir(*tracker.Item) string { return f.dir }

func (f *fakeReviewer) Remove(_ context.Context, i *tracker.Item) error {
	if f.removeHold != nil {
		<-f.removeHold
	}

	f.removed = append(f.removed, i.ID)

	return f.removeErr
}

func (f *fakeReviewer) Post(_ context.Context, _ *tracker.Item, fs []tracker.Finding, posted func(int) error) error {
	for k := range fs {
		if f.failOnce && k == 1 {
			f.failOnce = false

			if f.hold != nil {
				f.entered <- struct{}{}

				<-f.hold
			}

			return errPost
		}

		f.posted = append(f.posted, fs[k].Text)

		if err := posted(fs[k].N); err != nil {
			return err
		}
	}

	return nil
}

var errPost = errors.New("post refused")

func (f *fakeReviewer) Approve(context.Context, *tracker.Item) error {
	f.approved++

	return f.approveErr
}

func (f *fakeReviewer) Approved(context.Context, *tracker.Item) (bool, error) { return f.mine, nil }

func (f *fakeReviewer) RequestChanges(context.Context, *tracker.Item) error {
	f.changes++

	return nil
}

var (
	editedFinding = regexp.MustCompile("(?s)(\\d+)\\. \\[[^\\]]*\\] [^\\n]*\\ntext:\\n```\\n(.*?)\\n```")
	editedReply   = regexp.MustCompile("(?s)The reply to rewrite:\\n```\\n(.*?)\\n```")
)

// editorWith answers an edit step with each numbered finding's text through rewrite, an answer-edit step with the reply.
func editorWith(f *flowtest.Sessions, rewrite func(string) string) func(string) (answer, func()) {
	return func(string) (answer, func()) {
		prompts := f.Prompts[tracker.RoleEditor]
		prompt := prompts[len(prompts)-1]
		written := tracker.Output{Report: "written"}
		a := answer{Output: written, Result: tracker.ResDone}

		if m := editedReply.FindStringSubmatch(prompt); m != nil {
			a.Texts = []tracker.Rewrite{{N: 1, Text: rewrite(m[1])}}

			return a, nil
		}

		for _, m := range editedFinding.FindAllStringSubmatch(prompt, -1) {
			n, _ := strconv.Atoi(m[1])
			a.Texts = append(a.Texts, tracker.Rewrite{N: n, Text: rewrite(m[2])})
		}

		return a, nil
	}
}

func TestEditRewritesTheFindingsPosted(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	guided(r)

	f.Answers[tracker.RoleEditor] = editorWith(f, func(s string) string { return "ED: " + s })

	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Path: "a.go", Line: 4, Text: "no test for the retry",
		Fix: "add one", Confidence: 90}
	postingReviewer(f, &one)

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	if !slices.Equal(fr.posted, []string{"ED: no test for the retry"}) {
		t.Fatalf("posted %q, want the editor's text", fr.posted)
	}

	p := f.Prompts[tracker.RoleEditor]
	if len(p) != 1 || !strings.Contains(p[0], "<guide>\n"+guideText+"\n</guide>") || !strings.Contains(p[0], "German") ||
		!strings.Contains(p[0], "1. [should] a.go:4\ntext:\n```\nno test for the retry\n```\nfix:\n```\nadd one\n```") ||
		!strings.Contains(p[0], "Write report in your session's language") {
		t.Fatalf("editor prompt %q", p)
	}

	if s := lastOfReview(t, r, id, tracker.StepEdit); s.Result != tracker.ResDone || s.Role != tracker.RoleEditor {
		t.Fatalf("edit step %+v", s)
	}
}

func TestPickAskLeadsWithTheRound(t *testing.T) {
	t.Parallel()

	in := &flow.Input{Item: tracker.Item{Kind: tracker.KindReview, Attempt: 2}}
	d := &flow.Decision{Kind: flow.AskUser, Ask: &flow.AskSpec{Kind: flow.AskPick}}

	if got, want := engine.Question(in, d), flow.Lead("Review round 2."); !strings.HasPrefix(got, want) {
		t.Fatalf("pick ask = %q, want it to start with %q", got, want)
	}

	in.Item.Kind = tracker.KindIssue

	if got := engine.Question(in, d); strings.Contains(got, "Review round") {
		t.Fatalf("issue ask = %q, want no round line", got)
	}
}

func TestEditRunsBeforeThePick(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelReview)
	f.Answers[tracker.RoleEditor] = editorWith(f, func(s string) string { return "ED: " + s })
	postingReviewer(f, &oneFinding)

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)
	openAsk(t, r, id, tracker.ActPost)

	if !slices.Equal(f.Ran, []string{tracker.RoleReviewer, tracker.RoleEditor}) {
		t.Fatalf("ran %v, want the review, then the edit, then the pick", f.Ran)
	}

	noErr(t, r.T.Pick(t.Context(), id, []int{1}))
	tap(t, r, id, tracker.ActPost)
	r.Ticks(t, 4)

	if !slices.Equal(fr.posted, []string{"ED: " + oneFinding.Text}) {
		t.Fatalf("posted %q, want the edited text of the picked finding", fr.posted)
	}
}

func fileReview(t *testing.T, r *rig, n int, head string) int64 {
	t.Helper()

	return pollReview(t, r, n, head, false, "success")
}

// pollReview is one poll that lists MR n at head with its draft flag and head pipeline.
func pollReview(t *testing.T, r *rig, n int, head string, draft bool, pipeline string) int64 {
	t.Helper()

	id, _, err := r.T.UpsertReview(t.Context(), &tracker.MRReview{MR: fmt.Sprintf("https://h/g/svc/-/merge_requests/%d", n),
		Repo: "g/svc", Branch: "feat", Title: fmt.Sprintf("MR %d", n), Author: "ann", Head: head, Draft: draft, Pipeline: pipeline})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// mrReview answers a review in mode mr with the findings, every other check covered.
func mrReview(fs ...contract.Finding) answer {
	a := answer{Result: contract.VerdictNeedWork}
	a.Report, a.Findings = "read it", fs

	for _, c := range contract.Checks(contract.ModeMR) {
		if !slices.ContainsFunc(fs, func(f contract.Finding) bool { return f.Check == c }) {
			a.OK = append(a.OK, contract.OK{Check: c, Read: "the diff"})
		}
	}

	return a
}

func TestReviewItemFilesNoUnrunIssue(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		a := mrReview()
		a.Result, a.Unrun = contract.VerdictApprove, []tracker.Unrun{
			{Repo: "g/svc", Check: "make test", Cause: "mode mr: make targets not run"},
			{Repo: "g/svc", Check: "make lint", Cause: "No MR CI job runs it"},
		}

		return a, nil
	}

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	list, err := r.T.List(t.Context(), tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	noErr(t, err)

	if len(list) != 0 {
		t.Fatalf("issues %+v, want none for another person's MR", list)
	}

	s := lastOfReview(t, r, id, tracker.StepReview)
	if len(s.Output.Unrun) != 2 {
		t.Fatalf("stored unrun %+v, want both entries", s.Output.Unrun)
	}

	if !strings.Contains(s.Output.Report, "g/svc `make lint`") || strings.Contains(s.Output.Report, "make test") {
		t.Fatalf("report %q, want only the check no MR CI job runs", s.Output.Report)
	}
}

func TestReviewPrepareStoresDescription(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		text string
		want int
	}{"text": {"Fixes the retry.", 1}, "blank": {"  \n", 0}} {
		r, _, fr := newReview(t, tracker.LevelComment)
		fr.description = c.text
		id := fileReview(t, r, 1, fr.head)

		i, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		for range 2 {
			_, err = r.f.Prepare(t.Context(), &i)
			noErr(t, err)
		}

		docs, err := r.T.Docs(t.Context(), id, tracker.DocDescription)
		noErr(t, err)

		if len(docs) != c.want || c.want == 1 && docs[0].Actor != tracker.RolePatrol {
			t.Errorf("%s: description docs %+v, want %d by patrol", name, docs, c.want)
		}
	}
}

func TestRefuteDropsFindings(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	id := fileReview(t, r, 1, fr.head)

	wrong := contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Path: "a.go", Line: 3, Text: "nil deref",
		Confidence: 90, Verified: true}
	right := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}
	nit := contract.Finding{Check: "rules", Severity: contract.SeverityNit, Text: "rename the helper", Confidence: 90}

	calls := 0
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		calls++
		if calls == 1 {
			return mrReview(wrong, right, nit), nil
		}

		a := answer{Result: tracker.ResFindings}
		a.Report, a.Refuted = "one holds", []contract.Refuted{{N: 1, Reason: "the caller checks nil"}}

		return a, nil
	}

	r.Ticks(t, 7)

	if !slices.Equal(fr.posted, []string{right.Text}) || fr.changes != 1 {
		t.Fatalf("posted %q, changes %d: only the standing should, with one request for changes", fr.posted, fr.changes)
	}

	if p := f.Prompts[tracker.RoleReviewer]; len(p) != 2 || !strings.Contains(p[1], "1. [blocker, correctness] a.go:3 — nil deref") ||
		strings.Contains(p[1], nit.Text) {
		t.Fatalf("refute prompt %q", p)
	}

	checkRefuted(t, r, id, fr.head, map[string]string{wrong.Text: tracker.FindingRefuted, right.Text: tracker.FindingPosted,
		nit.Text: tracker.FindingKept})
}

// checkRefuted: each finding of the review has its status and the review waits for its author on the head.
func checkRefuted(t *testing.T, r *rig, id int64, head string, want map[string]string) {
	t.Helper()

	stored, err := r.T.Findings(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for k := range stored {
		got[stored[k].Text] = stored[k].Status
	}

	if !maps.Equal(got, want) {
		t.Fatalf("statuses %v, want %v", got, want)
	}

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitAuthor || i.SHA != head {
		t.Fatalf("review %s %+v sha %q, want waiting for the author on the head", i.State, i.Waiting, i.SHA)
	}

	if d, ok, err := r.T.Decision(t.Context(), id); err != nil || !ok || d.Reason != "waits for the author's push or reply" {
		t.Fatalf("decision %+v %t %v, want the author's wait stored", d, ok, err)
	}
}

func TestReviewSlots(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelReview)
	ctx := t.Context()
	f.Live = true
	f.Answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &tracker.Output{})

	ids := []int64{fileReview(t, r, 1, fr.head), fileReview(t, r, 2, fr.head), fileReview(t, r, 3, fr.head)}

	r.Ticks(t, 3)

	states := func() []tracker.State {
		out := make([]tracker.State, 0, len(ids))

		for _, id := range ids {
			i, _ := r.T.Get(ctx, id)
			out = append(out, i.State)
		}

		return out
	}

	if got := states(); !slices.Equal(got, []tracker.State{tracker.StateWorking, tracker.StateWorking, tracker.StateNew}) {
		t.Fatalf("states %v: two slots take two", got)
	}

	if err := r.TakeReview(ctx, ids[2], ""); err != nil {
		t.Fatal(err)
	}

	r.E.Flights().Wait()

	if i, _ := r.T.Get(ctx, ids[2]); i.State != tracker.StateWorking || i.Shape.Level != tracker.LevelReview {
		t.Fatalf("taken by hand: %s %q", i.State, i.Shape.Level)
	}

	r.st.match = func(context.Context, *tracker.Item) (string, bool) { return "", false }
	extra := fileReview(t, r, 4, fr.head)
	r.E.Running().Slots[tracker.KindReview] = 9

	r.Ticks(t, 1)

	if i, _ := r.T.Get(ctx, extra); i.State != tracker.StateNew {
		t.Fatalf("no rule matched, yet %s", i.State)
	}
}

func TestRetriedPostPostsNoDuplicate(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	id := fileReview(t, r, 1, fr.head)
	fr.failOnce = true

	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}
	two := contract.Finding{Check: "correctness", Severity: contract.SeverityShould, Text: "the error is dropped", Confidence: 90}

	calls := 0
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		calls++
		if calls == 1 {
			return mrReview(one, two), nil
		}

		return answer{Result: tracker.ResFindings, Report: "both hold"}, nil
	}

	r.Ticks(t, 5)

	if s := lastOfReview(t, r, id, tracker.StepPost); s.Result != tracker.ResFailed || !slices.Equal(fr.posted, []string{one.Text}) {
		t.Fatalf("post %+v, posted %q; want failed after the first", s, fr.posted)
	}

	noErr(t, r.T.MarkRetried(t.Context(), id, tracker.AuthorUser, tracker.StepPost))
	r.Ticks(t, 3)

	if !slices.Equal(fr.posted, []string{one.Text, two.Text}) || calls != 2 {
		t.Fatalf("posted %q after %d reviewer runs, want each finding once and no new review", fr.posted, calls)
	}
}

func TestPostCutByARestartPostsNoDuplicate(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	id := fileReview(t, r, 1, fr.head)
	fr.failOnce, fr.hold, fr.entered = true, make(chan struct{}), make(chan struct{}, 1)

	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}
	two := contract.Finding{Check: "correctness", Severity: contract.SeverityShould, Text: "the error is dropped", Confidence: 90}

	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		if len(f.Prompts[tracker.RoleReviewer]) == 1 {
			return mrReview(one, two), nil
		}

		return answer{Result: tracker.ResFindings, Report: "both hold"}, nil
	}

	ctx := t.Context()

	for range 5 {
		r.E.Tick(r.HostCtx(t))

		landed := make(chan struct{})

		go func() {
			r.E.Flights().Wait()
			close(landed)
		}()

		select {
		case <-fr.entered:
		case <-landed:
			continue
		}

		break
	}

	r.E.EndCut(ctx)
	close(fr.hold)
	r.E.Flights().Wait()

	noErr(t, r.T.MarkRetried(ctx, id, tracker.AuthorUser, tracker.StepPost))
	r.Ticks(t, 3)

	if !slices.Equal(fr.posted, []string{one.Text, two.Text}) {
		t.Fatalf("posted %q, want each finding once across the restart", fr.posted)
	}
}

func TestDroppedRuleStopsTheAutoPost(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	id := fileReview(t, r, 1, fr.head)
	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}

	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		r.st.match = func(context.Context, *tracker.Item) (string, bool) { return "", false }

		return mrReview(one), nil
	}

	r.Ticks(t, 5)

	if i, _ := r.T.Get(t.Context(), id); len(fr.posted) != 0 || i.Shape.Level != tracker.LevelReview {
		t.Fatalf("posted %q at level %q; a dropped rule leaves the review to the user", fr.posted, i.Shape.Level)
	}

	openAsk(t, r, id, tracker.ActPost)
}

func TestSecondRoundReplacesOpenFindings(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelReview)
	should := func(text, path string) contract.Finding {
		return contract.Finding{Check: "tests", Severity: contract.SeverityShould, Path: path, Text: text, Confidence: 90}
	}

	posted, dropped, refuted, open := should("posted one", "a.go"), should("dropped one", "b.go"),
		should("refuted one", "c.go"), should("open one", "d.go")
	rounds := [][]contract.Finding{{posted, dropped, refuted, open}, {should("open one, said otherwise", "d.go"), dropped}}

	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		return mrReview(rounds[len(f.Prompts[tracker.RoleReviewer])-1]...), nil
	}

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	for text, status := range map[string]string{
		posted.Text: tracker.FindingPosted, dropped.Text: tracker.FindingDropped, refuted.Text: tracker.FindingRefuted,
	} {
		noErr(t, r.T.SetFindings(t.Context(), id, []int{findingN(t, r, id, text)}, status))
	}

	_, err := r.T.Answer(t.Context(), openAsk(t, r, id, tracker.ActReply).ID, "Again", "look again")
	noErr(t, err)
	r.Ticks(t, 6)

	stored, err := r.T.Findings(t.Context(), id, 0)
	noErr(t, err)

	got := map[int]string{}
	for k := range stored {
		got[stored[k].N] = stored[k].Text + " " + stored[k].Status
	}

	want := map[int]string{1: "posted one posted", 2: "dropped one dropped", 3: "refuted one refuted",
		5: "open one, said otherwise "}
	if !maps.Equal(got, want) {
		t.Fatalf("findings %v, want %v", got, want)
	}

	prompts := f.Prompts[tracker.RoleReviewer]
	if len(prompts) != 2 || strings.Contains(prompts[0], open.Text) {
		t.Fatalf("review prompts %q, want two, the first without earlier findings", prompts)
	}

	for _, x := range rounds[0] {
		if !strings.Contains(prompts[1], x.Text) {
			t.Errorf("second prompt %q lacks %q", prompts[1], x.Text)
		}
	}
}

// findingN is the number of the review's stored finding with the text.
func findingN(t *testing.T, r *rig, id int64, text string) int {
	t.Helper()

	stored, err := r.T.Findings(t.Context(), id, 0)
	noErr(t, err)

	k := slices.IndexFunc(stored, func(x tracker.Finding) bool { return x.Text == text })
	if k < 0 {
		t.Fatalf("#%d has no finding %q", id, text)
	}

	return stored[k].N
}

func TestApproveRuleHeldByUnfixedPostedFinding(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	blocker := contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Path: "a.go", Line: 3,
		Text: "nil deref", Confidence: 90, Verified: true}

	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		if p := f.Prompts[tracker.RoleReviewer]; strings.Contains(p[len(p)-1], "Refute:") {
			return answer{Result: tracker.ResClean, Report: "nothing disproved"}, nil
		}

		return mrReview(blocker), nil
	}

	id := fileReview(t, r, 1, "a1")

	r.Ticks(t, 8)
	pollReview(t, r, 1, "b2", false, "success")
	r.Ticks(t, 8)

	if !slices.Equal(fr.posted, []string{blocker.Text}) || fr.approved != 0 || len(f.Prompts[tracker.RoleReviewer]) != 4 {
		t.Fatalf("posted %q, approved %d after %d reviewer runs, want one post and no approve", fr.posted, fr.approved,
			len(f.Prompts[tracker.RoleReviewer]))
	}

	wantWaitingForAuthor(t, r, id)
}

func lastOfReview(t *testing.T, r *rig, id int64, step string) tracker.Step {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	if s := flow.LastEnded(steps, step); s != nil {
		return *s
	}

	t.Fatalf("#%d has no ended %s step", id, step)

	return tracker.Step{}
}

// gatedCase is an MR's draft flag and head pipeline and whether a rule may start its review.
type gatedCase struct {
	draft    bool
	pipeline string
	starts   bool
}

func TestRuleSkipsGatedReview(t *testing.T) {
	t.Parallel()

	cases := []gatedCase{
		{true, "success", false}, {false, "created", false}, {false, "pending", false}, {false, "running", false},
		{false, "failed", false}, {false, "canceled", true}, {false, "skipped", true}, {false, "manual", true},
		{false, "success", true},
	}

	for _, level := range []string{tracker.LevelReview, tracker.LevelComment, tracker.LevelApprove} {
		for _, c := range cases {
			r, f, fr := newReview(t, level)
			f.Live = true
			r.E.Running().Slots[tracker.KindReview] = 1

			gated := pollReview(t, r, 1, fr.head, c.draft, c.pipeline)
			free := pollReview(t, r, 2, fr.head, false, "success")

			r.Ticks(t, 1)

			i, _ := r.T.Get(t.Context(), gated)
			if started := i.State != tracker.StateNew; started != c.starts {
				t.Fatalf("level %s, draft %t, pipeline %q: state %s, want started %t", level, c.draft, c.pipeline, i.State, c.starts)
			}

			if j, _ := r.T.Get(t.Context(), free); !c.starts && j.State != tracker.StateWorking {
				t.Fatalf("level %s, draft %t, pipeline %q: the gated review took the only slot, the free one is %s", level, c.draft,
					c.pipeline, j.State)
			}
		}
	}
}

// countShapeWrites counts the shape writes of each item from now on; the returned func reads one item's count.
func countShapeWrites(t *testing.T, r *rig) func(id int64) int {
	t.Helper()

	db, err := storetest.Open(t, r.Paths)
	noErr(t, err)

	for _, q := range []string{
		`CREATE TABLE shape_writes (id INTEGER)`,
		`CREATE TRIGGER shape_count AFTER UPDATE OF shape ON item BEGIN INSERT INTO shape_writes VALUES (NEW.id); END`,
	} {
		_, err = db.ExecContext(t.Context(), q)
		noErr(t, err)
	}

	return func(id int64) int {
		var n int

		noErr(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM shape_writes WHERE id = ?`, id).Scan(&n))

		return n
	}
}

func TestTakeReviewNoCheckoutOnce(t *testing.T) {
	t.Parallel()

	r, _, fr := newReview(t, tracker.LevelComment)
	fr.prepareErr = fmt.Errorf("%w of g/svc under /repos", reviews.ErrNoRepo)
	keys, said := sinkKeys(r)

	id := pollReview(t, r, 1, fr.head, false, "success")

	writes := countShapeWrites(t, r)

	r.Ticks(t, 3)

	if n := writes(id); n > 1 {
		t.Fatalf("shape written %d times over 3 ticks, want at most 1", n)
	}

	prefix := fmt.Sprintf("inspector #%d take", id)

	if n := len(slices.DeleteFunc(slices.Clone(*said), func(s string) bool { return !strings.HasPrefix(s, prefix) })); n != 1 {
		t.Fatalf("take lines %d in %q, want 1", n, *said)
	}

	takes := slices.DeleteFunc(feedProblems(t, r, id), func(p string) bool { return !strings.HasPrefix(p, "take: ") })
	if len(takes) != 1 {
		t.Fatalf("take problems %q, want 1", takes)
	}

	if slices.Contains(*keys, "runner-take") {
		t.Fatalf("journaled keys %q: want no runner-take", *keys)
	}

	if i, _ := r.T.Get(t.Context(), id); i.Shape.Level != tracker.LevelComment || i.State != tracker.StateNew {
		t.Fatalf("level %q, state %s, want %q kept and new", i.Shape.Level, i.State, tracker.LevelComment)
	}
}

func TestTakeReviewCheckoutAppears(t *testing.T) {
	t.Parallel()

	r, _, fr := newReview(t, tracker.LevelReview)
	fr.prepareErr = fmt.Errorf("%w of g/svc under /repos", reviews.ErrNoRepo)

	id := pollReview(t, r, 1, fr.head, false, "success")

	r.Ticks(t, 2)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateNew {
		t.Fatalf("state %s, want new", i.State)
	}

	fr.prepareErr = nil

	r.Ticks(t, 1)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWorking {
		t.Fatalf("state %s, want working", i.State)
	}
}

func TestTakeReviewFailureJournaled(t *testing.T) {
	t.Parallel()

	r, _, fr := newReview(t, tracker.LevelReview)
	fr.prepareErr = errPost
	keys, _ := sinkKeys(r)

	pollReview(t, r, 1, fr.head, false, "success")

	r.Ticks(t, 1)

	if !slices.Contains(*keys, "runner-take") {
		t.Fatalf("journaled keys %q: want runner-take", *keys)
	}
}

func TestStoppedReviewPrepareStartsNoStep(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelReview)
	id := pollReview(t, r, 1, fr.head, false, "success")

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)
	r.Take(t, &i)

	fr.prepareErr = fmt.Errorf("%w: %w", reviews.ErrModules, proc.ErrStopped)

	r.Ticks(t, 1)

	if steps, serr := r.T.AllSteps(t.Context(), id); serr != nil || len(steps) != 0 {
		t.Errorf("steps %+v %v, want none", steps, serr)
	}

	if len(f.Ran) != 0 {
		t.Errorf("sessions launched: %q", f.Ran)
	}

	requireNoProblem(t, r, id)
}

// takenReview is a review taken to work whose next Prepare waits for fr.slow when slow is set.
func takenReview(t *testing.T, slow bool) (*rig, *fakeReviewer, int64) {
	t.Helper()

	r, f, fr := newReview(t, tracker.LevelReview)
	f.Answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &tracker.Output{})
	id := fileReview(t, r, 1, fr.head)

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)
	r.Take(t, &i)

	if slow {
		fr.slow, fr.slowEntered = make(chan struct{}), make(chan struct{}, 1)
	}

	fr.prepares.Store(0)

	return r, fr, id
}

// tickAway runs a tick in the background; the channel closes when it returns.
func tickAway(t *testing.T, r *rig) <-chan struct{} {
	t.Helper()

	ctx, done := r.HostCtx(t), make(chan struct{})

	go func() {
		defer close(done)

		r.E.Tick(ctx)
	}()

	return done
}

func noSteps(t *testing.T, r *rig, id int64) {
	t.Helper()

	if steps, err := r.T.AllSteps(t.Context(), id); err != nil || len(steps) != 0 {
		t.Fatalf("steps %+v %v, want none", steps, err)
	}
}

func TestReviewLaunchPreparesOutsideTick(t *testing.T) {
	t.Parallel()

	t.Run("slow", func(t *testing.T) {
		t.Parallel()

		r, fr, id := takenReview(t, true)

		testkit.Await(t, "the tick returns while Prepare waits", tickAway(t, r))
		testkit.Await(t, "Prepare starts outside the tick", fr.slowEntered)

		mu := r.mu()
		if !mu.TryLock() {
			t.Fatal("the runner lock is held while Prepare runs")
		}

		mu.Unlock()
		noSteps(t, r, id)

		close(fr.slow)
		r.E.Flights().Wait()

		if got := onlyStep(t, r, id); got.Step != tracker.StepReview {
			t.Errorf("step %s started, want review", got.Step)
		}

		if n := fr.prepares.Load(); n != 1 {
			t.Errorf("Prepare ran %d times, want once: the step takes the warmed Target", n)
		}
	})

	t.Run("failed", func(t *testing.T) {
		t.Parallel()

		r, fr, id := takenReview(t, false)
		fr.prepareErr = errPost
		keys, _ := sinkKeys(r)

		var wakes atomic.Int32

		r.St.OnWake = func() { wakes.Add(1) }

		r.Ticks(t, 1)
		noSteps(t, r, id)

		if n := wakes.Load(); n != 0 {
			t.Errorf("a failed prepare woke the runner %d times, want none: the next tick retries", n)
		}

		n := len(slices.DeleteFunc(slices.Clone(*keys), func(k string) bool { return k != "runner-advance" }))
		if n != 1 {
			t.Errorf("runner-advance journaled %d times in %q, want once", n, *keys)
		}

		if got := feedProblems(t, r, id); len(got) != 1 || !strings.Contains(got[0], errPost.Error()) {
			t.Errorf("problems %q, want one naming %q", got, errPost)
		}
	})

	t.Run("closed", func(t *testing.T) {
		t.Parallel()

		r, fr, id := takenReview(t, true)

		testkit.Await(t, "the tick returns while Prepare waits", tickAway(t, r))
		testkit.Await(t, "Prepare starts outside the tick", fr.slowEntered)

		i, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		mu := r.mu()
		mu.Lock()
		err = r.E.CloseItem(t.Context(), &i, tracker.StateWontfix, "gone")
		mu.Unlock()
		noErr(t, err)

		close(fr.slow)
		r.E.Flights().Wait()
		noSteps(t, r, id)

		if r.f.Ready(t.Context(), &i, tracker.StepReview) {
			t.Error("the closed review keeps a warmed Target")
		}
	})
}

var errRemove = errors.New("remove refused")

func TestCloseItemRemovesOutsideTick(t *testing.T) {
	t.Parallel()

	r, _, fr := newReview(t, tracker.LevelReview)
	fr.removeHold, fr.removeErr = make(chan struct{}), errRemove
	id := fileReview(t, r, 1, fr.head)

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	mu := r.mu()
	mu.Lock()

	pass := r.E.BeginTick()
	err = r.E.CloseItem(t.Context(), &i, tracker.StateWontfix, "gone")

	r.E.EndTick(pass)
	mu.Unlock()
	noErr(t, err)

	close(fr.removeHold)
	r.E.Flights().Wait()

	if len(fr.removed) != 1 {
		t.Errorf("removed %v, want the checkout removed once", fr.removed)
	}

	if got := feedProblems(t, r, id); len(got) != 1 || !strings.Contains(got[0], errRemove.Error()) {
		t.Errorf("problems %q, want one naming %q", got, errRemove)
	}

	fr.removeHold = nil

	i, err = r.T.Get(t.Context(), fileReview(t, r, 2, fr.head))
	noErr(t, err)

	if err = r.E.CloseItem(t.Context(), &i, tracker.StateWontfix, ""); !errors.Is(err, errRemove) {
		t.Errorf("a close outside a tick returned %v, want %v", err, errRemove)
	}
}

func TestUndraftedReviewStarts(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Live = true
	id := pollReview(t, r, 1, fr.head, true, "success")

	r.Ticks(t, 2)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateNew {
		t.Fatalf("a draft is %s, want new", i.State)
	}

	pollReview(t, r, 1, fr.head, false, "success")
	r.Ticks(t, 1)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWorking {
		t.Fatalf("out of draft: %s, want working", i.State)
	}
}

// idleComment checks a user comment on an item out of work reaches its leader once, starts no step and clears after the
// leader's reply.
func idleComment(t *testing.T, r *rig, id int64, state tracker.State) {
	t.Helper()

	ctx := t.Context()

	var told []string

	r.St.OnTell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	if i, _ := r.T.Get(ctx, id); i.State != state {
		t.Fatalf("#%d is %s, want %s", id, i.State, state)
	}

	r.Ticks(t, 2)

	if len(told) != 0 {
		t.Fatalf("told without a comment: %q", told)
	}

	cid, err := r.T.AddComment(ctx, id, tracker.AuthorUser, "why so slow?", 0)
	noErr(t, err)
	r.Ticks(t, 3)

	if len(told) != 1 || !strings.Contains(told[0], fmt.Sprintf("#%d needs you: user comment", id)) {
		t.Fatalf("told %q, want one comment notice", told)
	}

	if steps, _ := r.T.Steps(ctx, id, 0); len(steps) != 0 {
		t.Fatalf("a comment started steps %+v", steps)
	}

	if i, _ := r.T.Get(ctx, id); i.State != state {
		t.Fatalf("a comment moved #%d to %s", id, i.State)
	}

	if d, ok, derr := r.T.Decision(ctx, id); derr != nil || ok {
		t.Fatalf("a comment stored the decision %+v %t %v for #%d, want none", d, ok, derr, id)
	}

	_, err = r.T.AddComment(ctx, id, "inspector", "it is the cache", cid)
	noErr(t, err)
	r.Ticks(t, 2)

	wantNoFlag(t, r, id)
}

// wantNoFlag wants no told or flagged notice kept for the item.
func wantNoFlag(t *testing.T, r *rig, id int64) {
	t.Helper()

	notices, err := r.T.Notices(t.Context())
	noErr(t, err)

	for _, n := range notices {
		if n.Item == id && (n.Kind == tracker.NoticeTold || n.Kind == tracker.NoticeFlagged) {
			t.Fatalf("flag stays after the reply: %s %q", n.Kind, n.Text)
		}
	}
}

func TestCommentOnANewReviewReachesTheInspector(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Live = true
	id := pollReview(t, r, 1, fr.head, true, "success")

	idleComment(t, r, id, tracker.StateNew)
}

func TestCommentOnAWaitingReviewReachesTheInspector(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Live = true
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 1)
	pollReview(t, r, 1, fr.head, true, "success")
	r.Ticks(t, 2)

	idleComment(t, r, id, tracker.StateWaiting)
}

func TestReviewNowStartsGated(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	f.Live = true
	r.st.match = func(context.Context, *tracker.Item) (string, bool) { return "", false }

	draft := pollReview(t, r, 1, fr.head, true, "success")
	running := pollReview(t, r, 2, fr.head, false, "running")
	held := fileReview(t, r, 3, fr.head)

	noErr(t, r.T.SetState(t.Context(), held, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	pollReview(t, r, 3, "moved", false, "running")

	if i, _ := r.T.Get(t.Context(), held); i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitMR {
		t.Fatalf("pushed under a running pipeline: %s %+v", i.State, i.Waiting)
	}

	for _, id := range []int64{draft, running, held} {
		noErr(t, r.TakeReview(t.Context(), id, ""))
	}

	r.E.Flights().Wait()

	pollReview(t, r, 1, fr.head, true, "success")
	pollReview(t, r, 3, fr.head, false, "running")

	for _, id := range []int64{draft, running, held} {
		if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWorking || i.Shape.Level != tracker.LevelReview {
			t.Fatalf("#%d taken by hand: %s at level %q, want working at review", id, i.State, i.Shape.Level)
		}
	}
}

func TestReviewAgainStartsReview(t *testing.T) {
	t.Parallel()

	const reply, note = "ann on d1: it is guarded", "look at the lock"

	r, f, fr := newReview(t, tracker.LevelComment)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateDone {
		t.Fatalf("clean review is %s, want done", i.State)
	}

	noErr(t, r.T.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.Replies = []string{reply} }))

	r.St.OnFrozen = func(context.Context, tracker.Kind) bool { return true }
	ran := len(f.Prompts[tracker.RoleReviewer])

	noErr(t, r.TakeReview(t.Context(), id, note))
	r.Ticks(t, 6)

	prompts := f.Prompts[tracker.RoleReviewer][ran:]
	if len(prompts) != 1 || !strings.Contains(prompts[0], reply) || !strings.Contains(prompts[0], note) ||
		strings.Contains(prompts[0], "Mode: answer.") {
		t.Fatalf("prompts %q, want one review with the reply and the note, no answer", prompts)
	}

	i, _ := r.T.Get(t.Context(), id)
	if i.State != tracker.StateAsking || i.Shape.Level != tracker.LevelReview || len(i.Extra.Unread()) != 0 {
		t.Fatalf("started again: %s at %q, unread %q, want the pick asked and the reply read", i.State, i.Shape.Level, i.Extra.Unread())
	}

	if err := r.TakeReview(t.Context(), id, ""); !errors.Is(err, tracker.ErrState) {
		t.Fatalf("an asking review taken: %v, want a refusal", err)
	}
}

func TestHeldReviewStopsItsStep(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Live = true
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 1)

	pollReview(t, r, 1, fr.head, true, "success")
	r.Ticks(t, 2)

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	for k := range steps {
		if steps[k].Ended == 0 {
			t.Fatalf("step %+v still runs on a held review", steps[k])
		}
	}

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWaiting || len(fr.posted) != 0 || fr.approved != 0 {
		t.Fatalf("held review is %s, posted %q, approved %d", i.State, fr.posted, fr.approved)
	}
}

func TestByHandApproveAfterFailedPipeline(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := pollReview(t, r, 1, fr.head, false, "failed")

	r.Ticks(t, 2)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateNew {
		t.Fatalf("failed pipeline: %s, want new until taken by hand", i.State)
	}

	noErr(t, r.TakeReview(t.Context(), id, ""))
	r.Ticks(t, 8)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateAsking || i.Extra.Auto || fr.approved != 0 {
		t.Fatalf("failed pipeline: %s, auto %t, approved %d, want asking with no approval", i.State, i.Extra.Auto, fr.approved)
	}

	noErr(t, r.Verdict(t.Context(), id, contract.VerdictApprove))

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateDone || fr.approved != 1 {
		t.Fatalf("by hand: %s, approved %d, want done and approved once", i.State, fr.approved)
	}
}

func TestSettleApprovedClosesAskingReview(t *testing.T) {
	t.Parallel()

	r, _, fr := newReview(t, tracker.LevelReview)
	id := fileReview(t, r, 1, fr.head)

	noErr(t, r.T.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	_, err := r.T.StartStep(t.Context(), id, "review", tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)

	noErr(t, r.T.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{}))

	noErr(t, r.SettleApproved(t.Context(), id))

	i, _ := r.T.Get(t.Context(), id)
	if i.State != tracker.StateDone || i.Extra.Verdict != contract.VerdictApprove || fr.approved != 0 {
		t.Fatalf("settled: %s, verdict %q, approved %d, want done, approve, no GitLab call", i.State, i.Extra.Verdict, fr.approved)
	}

	open, err := r.T.OpenSteps(t.Context())
	noErr(t, err)

	if len(open) != 0 {
		t.Fatalf("open steps %+v, want none", open)
	}

	noErr(t, r.SettleApproved(t.Context(), id))

	if i, _ = r.T.Get(t.Context(), id); i.State != tracker.StateDone {
		t.Fatalf("settled again: %s, want done as it was", i.State)
	}
}

func TestPushAfterApprovalClearsApproval(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := pollReview(t, r, 1, "a1", false, "success")

	r.Ticks(t, 8)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateDone || !i.Extra.Auto || fr.approved != 1 {
		t.Fatalf("passed head: %s, auto %t, approved %d, want done and approved once", i.State, i.Extra.Auto, fr.approved)
	}

	pollReview(t, r, 1, "b2", false, "failed")
	r.Ticks(t, 2)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWaiting {
		t.Fatalf("failed head: %s, want waiting on the MR", i.State)
	}

	noErr(t, r.TakeReview(t.Context(), id, ""))
	r.Ticks(t, 8)

	i, _ := r.T.Get(t.Context(), id)
	if i.State != tracker.StateAsking || i.Extra.Auto || i.Extra.Verdict != "" || fr.approved != 1 {
		t.Fatalf("failed head: %s, auto %t, verdict %q, approved %d, want asking, unapproved, approved once", i.State,
			i.Extra.Auto, i.Extra.Verdict, fr.approved)
	}

	noErr(t, r.Verdict(t.Context(), id, contract.VerdictApprove))

	if i, _ = r.T.Get(t.Context(), id); i.State != tracker.StateDone || fr.approved != 2 {
		t.Fatalf("by hand: %s, approved %d, want done and approved again", i.State, fr.approved)
	}
}

var errApprove = errors.New("approve refused")

func TestApproveFailureWaits(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	fr.approveErr = errApprove
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := pollReview(t, r, 1, "a1", false, "success")

	r.Ticks(t, 8)
	r.E.Flights().Wait()

	var wakes atomic.Int32

	r.St.OnWake = func() { wakes.Add(1) }
	tried := fr.approved

	r.Ticks(t, 1)
	r.E.Flights().Wait()

	if fr.approved == tried || wakes.Load() != 0 {
		t.Errorf("approve tried %d then %d times, woke %d times; want a retry on the tick that wakes nothing", tried, fr.approved, wakes.Load())
	}

	if i, _ := r.T.Get(t.Context(), id); i.State == tracker.StateDone || i.Extra.Auto || fr.approved == 0 {
		t.Fatalf("refused approve: %s, auto %t, approved %d, want an open review, not auto, approve tried", i.State, i.Extra.Auto, fr.approved)
	}

	if got := feedProblems(t, r, id); len(got) != 1 || !strings.Contains(got[0], errApprove.Error()) {
		t.Errorf("problems %q, want one naming %q", got, errApprove)
	}
}

func TestDroppedApproveRuleLeavesNoApprove(t *testing.T) {
	t.Parallel()

	for _, drop := range []func(*rig){
		func(r *rig) {
			r.st.match = func(context.Context, *tracker.Item) (string, bool) { return "", false }
		},
		func(r *rig) { r.st.match = nil },
	} {
		r, f, fr := newReview(t, tracker.LevelApprove)
		id := fileReview(t, r, 1, fr.head)

		clean := ans(contract.VerdictApprove, &tracker.Output{})
		f.Answers[tracker.RoleReviewer] = func(p string) (answer, func()) {
			drop(r)

			return clean(p)
		}

		r.Ticks(t, 6)

		i, _ := r.T.Get(t.Context(), id)
		if fr.approved != 0 || i.Shape.Level == tracker.LevelApprove {
			t.Fatalf("approved %d, level %q, state %s: want no approve", fr.approved, i.Shape.Level, i.State)
		}
	}
}

func TestShouldRequestsChangesAtEveryLevel(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	postingReviewer(f, &oneFinding)

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	if len(fr.posted) != 1 || fr.changes != 1 || fr.approved != 0 {
		t.Fatalf("comment: posted %q, changes %d, approved %d, want one post and one request", fr.posted, fr.changes, fr.approved)
	}

	wantWaitingForAuthor(t, r, id)

	r, f, fr = newReview(t, tracker.LevelReview)
	postingReviewer(f, &oneFinding)

	id = fileReview(t, r, 1, fr.head)

	r.Ticks(t, 4)
	openAsk(t, r, id, tracker.ActPost)
	noErr(t, r.T.Pick(t.Context(), id, []int{1}))
	tap(t, r, id, tracker.ActPost)
	r.Ticks(t, 4)

	if len(fr.posted) != 1 || fr.changes != 1 || fr.approved != 0 {
		t.Fatalf("review: posted %q, changes %d, approved %d, want one post and one request", fr.posted, fr.changes, fr.approved)
	}

	wantWaitingForAuthor(t, r, id)
}

func TestQuestionPostsWithoutApprove(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	ask := contract.Finding{Check: "intent", Severity: contract.SeverityQuestion, Text: "is the retry meant to stop?", Confidence: 90}
	postingReviewer(f, &ask)

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	if len(fr.posted) != 1 || fr.changes != 0 || fr.approved != 0 {
		t.Fatalf("posted %q, changes %d, approved %d, want the question alone", fr.posted, fr.changes, fr.approved)
	}

	wantWaitingForAuthor(t, r, id)
}

func TestPostAsksBesideHandApproval(t *testing.T) {
	t.Parallel()

	for _, action := range []string{tracker.ActPost, tracker.ActDrop} {
		r, f, fr := newReview(t, tracker.LevelComment)
		fr.mine = true

		postingReviewer(f, &oneFinding)

		id := fileReview(t, r, 1, fr.head)

		r.Ticks(t, 6)

		if len(fr.posted) != 0 || fr.changes != 0 {
			t.Fatalf("%s: posted %q, changes %d beside my approval, want nothing before the answer", action, fr.posted, fr.changes)
		}

		openAsk(t, r, id, tracker.ActPost)
		tap(t, r, id, action)
		r.Ticks(t, 4)

		switch action {
		case tracker.ActPost:
			if len(fr.posted) != 1 || fr.changes != 1 {
				t.Fatalf("post: posted %q, changes %d, want the answer to post once", fr.posted, fr.changes)
			}

			wantWaitingForAuthor(t, r, id)
		default:
			if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateDone || len(fr.posted) != 0 {
				t.Fatalf("done: %s, posted %q, want done with nothing posted", i.State, fr.posted)
			}
		}
	}
}

func TestReapproveAfterRebase(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 8)

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateDone || !i.Extra.Auto || fr.approved != 1 {
		t.Fatalf("first approval: %s, auto %t, approved %d", i.State, i.Extra.Auto, fr.approved)
	}

	noErr(t, r.Reapprove(t.Context(), id))

	if fr.approved != 2 {
		t.Fatalf("approved %d, want the dropped approval given again", fr.approved)
	}

	r.st.match = func(context.Context, *tracker.Item) (string, bool) { return tracker.LevelComment, true }

	noErr(t, r.Reapprove(t.Context(), id))

	if fr.approved != 2 {
		t.Fatalf("approved %d after the rule left level approve, want no approve", fr.approved)
	}

	r.st.match = func(context.Context, *tracker.Item) (string, bool) { return "", false }

	noErr(t, r.Reapprove(t.Context(), id))

	if fr.approved != 2 {
		t.Fatalf("approved %d after the rule dropped, want no approve", fr.approved)
	}
}

// ruleMarks checks the review's state and its rule marks.
func ruleMarks(t *testing.T, r *rig, id int64, state tracker.State, auto, commented, unseen bool) {
	t.Helper()

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	x := i.Extra
	if i.State != state || x.Auto != auto || x.Commented != commented || x.Unseen != unseen {
		t.Fatalf("#%d is %s, auto %t, commented %t, unseen %t; want %s, %t, %t, %t", id, i.State, x.Auto, x.Commented, x.Unseen,
			state, auto, commented, unseen)
	}
}

// postingReviewer answers the review step with the finding and every refute step with all findings standing.
func postingReviewer(f *flowtest.Sessions, one *contract.Finding) {
	calls := 0
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		calls++
		if calls%2 == 1 {
			return mrReview(*one), nil
		}

		return answer{Result: tracker.ResFindings, Report: "it holds"}, nil
	}
}

var oneFinding = contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}

func TestApproveRuleMarksUnseen(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelApprove)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 8)

	ruleMarks(t, r, id, tracker.StateDone, true, false, true)
}

func TestCommentRuleMarksCommentedAndUnseen(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)

	postingReviewer(f, &oneFinding)

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	ruleMarks(t, r, id, tracker.StateWaiting, false, true, true)
}

func TestUserPickMarksNothing(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelReview)

	postingReviewer(f, &oneFinding)

	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 4)
	openAsk(t, r, id, tracker.ActPost)
	noErr(t, r.T.Pick(t.Context(), id, []int{1}))
	tap(t, r, id, tracker.ActPost)
	r.Ticks(t, 4)

	if len(fr.posted) != 1 {
		t.Fatalf("posted %q, want the picked finding", fr.posted)
	}

	ruleMarks(t, r, id, tracker.StateWaiting, false, false, false)
}

func TestNeedWorkMarksNothing(t *testing.T) {
	t.Parallel()

	r, _, fr := newReview(t, tracker.LevelComment)
	id := fileReview(t, r, 1, fr.head)

	noErr(t, r.T.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)
	noErr(t, r.f.SetLevel(t.Context(), &i, tracker.LevelComment))
	noErr(t, r.Verdict(t.Context(), id, contract.VerdictNeedWork))

	ruleMarks(t, r, id, tracker.StateWaiting, false, false, false)
}

func TestCleanRuleReviewMarksNothing(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 6)

	ruleMarks(t, r, id, tracker.StateDone, false, false, false)

	r, f, fr = newReview(t, tracker.LevelApprove)
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id = pollReview(t, r, 1, fr.head, false, "failed")

	noErr(t, r.TakeReview(t.Context(), id, ""))
	r.Ticks(t, 8)

	ruleMarks(t, r, id, tracker.StateAsking, false, false, false)
}

func TestNewHeadClearsRuleMarks(t *testing.T) {
	t.Parallel()

	r, f, _ := newReview(t, tracker.LevelComment)

	postingReviewer(f, &oneFinding)

	id := fileReview(t, r, 1, "a1")

	r.Ticks(t, 6)
	ruleMarks(t, r, id, tracker.StateWaiting, false, true, true)

	pollReview(t, r, 1, "b2", false, "success")

	if i, _ := r.T.Get(t.Context(), id); i.Extra.Commented || i.Extra.Unseen {
		t.Fatalf("a new head left commented %t, unseen %t", i.Extra.Commented, i.Extra.Unseen)
	}

	r.Ticks(t, 6)
	ruleMarks(t, r, id, tracker.StateWaiting, false, true, true)

	r, f, _ = newReview(t, tracker.LevelApprove)
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.Answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id = pollReview(t, r, 1, "a1", false, "success")

	r.Ticks(t, 8)
	ruleMarks(t, r, id, tracker.StateDone, true, false, true)

	noErr(t, r.T.SetExtra(t.Context(), id, tracker.AuthorUser, func(x *tracker.Extra) { x.Unseen = false }))
	pollReview(t, r, 1, "b2", false, "success")

	if i, _ := r.T.Get(t.Context(), id); i.Extra.Auto || i.Extra.Unseen {
		t.Fatalf("a new head left auto %t, unseen %t", i.Extra.Auto, i.Extra.Unseen)
	}

	r.Ticks(t, 8)
	ruleMarks(t, r, id, tracker.StateDone, true, false, true)
}

// answeringReviewer files a comment-level review whose reviewer finds one thing, holds it against a refute and answers
// every question with a reply; each session leaves a conversation named after it.
func answeringReviewer(t *testing.T) (r *rig, f *flowtest.Sessions, id int64) {
	t.Helper()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Rows = map[string]*session.Session{}

	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}

	f.Answers[tracker.RoleReviewer] = func(name string) (answer, func()) {
		f.Rows[name] = &session.Session{Name: name, State: session.StateEnded, ClaudeID: "convo-" + name}

		prompts := f.Prompts[tracker.RoleReviewer]
		last := prompts[len(prompts)-1]

		switch {
		case strings.Contains(last, "Mode: answer."):
			return answer{Result: tracker.ResDone, Report: "the retry is untested"}, nil
		case strings.Contains(last, "Refute:"):
			return answer{Result: tracker.ResFindings, Report: "it holds"}, nil
		}

		return mrReview(one), nil
	}

	return r, f, fileReview(t, r, 1, fr.head)
}

// answerMode says the reviewer's newest prompt asks it to answer comments.
func answerMode(f *flowtest.Sessions) bool {
	prompts := f.Prompts[tracker.RoleReviewer]

	return strings.Contains(prompts[len(prompts)-1], "Mode: answer.")
}

// wantReplied checks the conversation holds a reviewer reply to each comment and nothing is left unanswered.
func wantReplied(t *testing.T, r *rig, id int64, comments ...int64) {
	t.Helper()

	cs, err := r.T.Comments(t.Context(), id)
	noErr(t, err)

	replied := map[int64]bool{}

	for _, c := range cs {
		if c.Author == tracker.RoleReviewer {
			replied[c.ReplyTo] = true
		}
	}

	for _, c := range comments {
		if !replied[c] {
			t.Fatalf("conversation %+v holds no reply to comment %d", cs, c)
		}
	}

	if open := tracker.Unanswered(cs); len(open) != 0 {
		t.Fatalf("unanswered %+v, want none", open)
	}
}

// wantToldOnce checks the inspector was told of a user comment on the review, once.
func wantToldOnce(t *testing.T, told []string, id int64) {
	t.Helper()

	if len(told) != 1 || !strings.Contains(told[0], fmt.Sprintf("#%d needs you: user comment", id)) {
		t.Fatalf("told %q, want the inspector told once of a comment on #%d", told, id)
	}
}

// reviewerRuns are the reviewer's sessions in the order they ran.
func reviewerRuns(f *flowtest.Sessions) []session.Session {
	return slices.DeleteFunc(slices.Clone(f.Launched), func(s session.Session) bool { return !strings.Contains(s.Name, ":reviewer:") })
}

func userSays(t *testing.T, r *rig, id int64, text string) int64 {
	t.Helper()

	cid, err := r.T.AddComment(t.Context(), id, tracker.AuthorUser, text, 0)
	noErr(t, err)

	return cid
}

func wantWaitingForAuthor(t *testing.T, r *rig, id int64) {
	t.Helper()

	if i, _ := r.T.Get(t.Context(), id); i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitAuthor {
		t.Fatalf("review %s %+v, want waiting for the author", i.State, i.Waiting)
	}
}

// chatLog gives the conversation claudeID a log the fake sessions find.
func chatLog(t *testing.T, f *flowtest.Sessions, claudeID string) {
	t.Helper()

	p := filepath.Join(t.TempDir(), claudeID+".jsonl")
	noErr(t, os.WriteFile(p, []byte("{}\n"), 0o600))

	if f.Logs == nil {
		f.Logs = map[string]string{}
	}

	f.Logs[claudeID] = p
}

// endChat ends the review chat's row.
func endChat(f *flowtest.Sessions, id int64) {
	f.Rows[session.ReviewChatName(id)].State = session.StateEnded
}

func TestOpenReviewChatResumes(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	fr := r.st.reviewer.(*fakeReviewer) //nolint:forcetypeassert // the fake reviewRunner installed

	r.Ticks(t, 8)

	review := reviewerRuns(f)[0]
	chatLog(t, f, "convo-"+review.Name)
	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{}))

	c := f.Chats[0]
	if c.ClaudeID != "convo-"+review.Name || c.Cwd != fr.dir || c.Profile != session.RouteWork || c.ID != id {
		t.Fatalf("chat %+v, want the review step's conversation in %s on work", c, fr.dir)
	}

	if !strings.Contains(c.Prompt, "continues your conversation") {
		t.Fatalf("prompt %q does not say it continues the conversation", c.Prompt)
	}

	endChat(f, id)
	f.Rows[session.ReviewChatName(id)].ClaudeID = "chat-own"
	chatLog(t, f, "chat-own")
	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{}))

	if got := f.Chats[1].ClaudeID; got != "chat-own" {
		t.Fatalf("the reopened chat resumed %q, want its own conversation", got)
	}
}

func TestOpenReviewChatFolderProfile(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	fr := r.st.reviewer.(*fakeReviewer) //nolint:forcetypeassert // the fake reviewRunner installed
	f.Folders = map[string]string{fr.dir: session.RoutePatrol}

	r.Ticks(t, 8)

	review := reviewerRuns(f)[0]
	chatLog(t, f, "convo-"+review.Name)
	f.Probed = nil

	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{}))

	c := f.Chats[0]
	if c.ClaudeID != "convo-"+review.Name || c.Profile != session.RoutePatrol {
		t.Fatalf("chat %+v, want the review step's conversation on patrol", c)
	}

	if len(f.Probed) == 0 || f.Probed[0] != session.RoutePatrol {
		t.Fatalf("transcript probed on %v, want patrol", f.Probed)
	}
}

func TestOpenReviewChatFresh(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	fr := r.st.reviewer.(*fakeReviewer) //nolint:forcetypeassert // the fake reviewRunner installed

	r.Ticks(t, 8)
	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{}))

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	c := f.Chats[0]
	if c.ClaudeID != "" || c.Profile != session.RouteWork {
		t.Fatalf("chat %+v, want a fresh conversation on work", c)
	}

	for _, want := range []string{i.MR, fr.dir, "no test for the retry", "[should, posted]", "GitLab is read-only"} {
		if !strings.Contains(c.Prompt, want) {
			t.Errorf("prompt %q lacks %q", c.Prompt, want)
		}
	}
}

func TestOpenReviewChatRefused(t *testing.T) {
	t.Parallel()

	r, f, fr := newReview(t, tracker.LevelComment)
	f.Live = true
	id := fileReview(t, r, 1, fr.head)

	r.Ticks(t, 1)

	_, err := r.T.StartStep(t.Context(), id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)

	if err = r.OpenReviewChat(t.Context(), id, tracker.Tier{}); !errors.Is(err, flow.ErrFlight) || len(f.Chats) != 0 {
		t.Fatalf("chat beside a running step: %v, %d opened, want %v and none", err, len(f.Chats), flow.ErrFlight)
	}

	r, f, id = answeringReviewer(t)
	r.Ticks(t, 8)

	r.st.reviewer.(*fakeReviewer).dir = filepath.Join(t.TempDir(), "gone") //nolint:forcetypeassert // the fake reviewRunner installed

	if err := r.OpenReviewChat(t.Context(), id, tracker.Tier{}); !errors.Is(err, tracker.ErrState) || len(f.Chats) != 0 {
		t.Fatalf("chat without a worktree: %v, %d opened, want %v and none", err, len(f.Chats), tracker.ErrState)
	}
}

func TestOpenReviewChatRefusesAModelOffTheLadder(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	r.Ticks(t, 8)

	if err := r.OpenReviewChat(t.Context(), id, tracker.Tier{Model: "no-such-model"}); err == nil || len(f.Chats) != 0 {
		t.Fatalf("chat on a model off the ladder: %v, %d opened, want a refusal and none", err, len(f.Chats))
	}

	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{Effort: "high"}))
}

func TestReviewChatHoldsSteps(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)

	r.Ticks(t, 8)
	wantWaitingForAuthor(t, r, id)
	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{}))

	before := len(reviewerRuns(f))

	userSays(t, r, id, "why is the retry a should?")
	r.Ticks(t, 6)

	if got := len(reviewerRuns(f)); got != before {
		t.Fatalf("the reviewer ran %d times while the chat was open, want %d", got, before)
	}

	endChat(f, id)
	r.Ticks(t, 6)

	if got := len(reviewerRuns(f)); got != before+1 {
		t.Fatalf("the reviewer ran %d times after the chat closed, want the answer: %d", got, before+1)
	}
}

func TestReviewChatKeepsWorktree(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	fr := r.st.reviewer.(*fakeReviewer) //nolint:forcetypeassert // the fake reviewRunner installed

	r.Ticks(t, 8)
	noErr(t, r.OpenReviewChat(t.Context(), id, tracker.Tier{}))
	noErr(t, r.Verdict(t.Context(), id, contract.VerdictApprove))

	if len(fr.removed) != 0 {
		t.Fatalf("worktree of #%d removed %v under the open chat", id, fr.removed)
	}

	r.Ticks(t, 1)

	if len(fr.removed) != 0 {
		t.Fatalf("worktree of #%d removed %v while the chat still runs", id, fr.removed)
	}

	endChat(f, id)
	r.Ticks(t, 1)

	if !slices.Equal(fr.removed, []int64{id}) {
		t.Fatalf("removed %v after the chat closed, want #%d", fr.removed, id)
	}
}

func TestAnswerResumesTheReviewConversation(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)

	var told []string

	r.St.OnTell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	r.Ticks(t, 8)
	wantWaitingForAuthor(t, r, id)

	userSays(t, r, id, "why is the retry a should?")
	r.Ticks(t, 6)
	userSays(t, r, id, "and what would you add?")
	r.Ticks(t, 6)

	runs := reviewerRuns(f)
	if len(runs) != 4 {
		t.Fatalf("the reviewer ran %d times, want a review, a refute and two answers", len(runs))
	}

	review, refute, first, second := runs[0], runs[1], runs[2], runs[3]

	if review.ClaudeID != "" || refute.ClaudeID != "" {
		t.Fatalf("review resumed %q, refute %q: each starts a conversation", review.ClaudeID, refute.ClaudeID)
	}

	if first.ClaudeID != "convo-"+review.Name {
		t.Fatalf("the first answer resumed %q, want the review's conversation, never the refute's %q", first.ClaudeID, refute.Name)
	}

	if second.ClaudeID != "convo-"+first.Name {
		t.Fatalf("the second answer resumed %q, want the first answer's conversation", second.ClaudeID)
	}

	if len(told) != 0 {
		t.Fatalf("the inspector was told %q of questions the reviewer answered", told)
	}

	wantWaitingForAuthor(t, r, id)
}

func TestAnswerAfterAPushResumesTheNewReview(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	r.E.ContextSave = 60

	r.Ticks(t, 8)
	userSays(t, r, id, "why?")
	r.Ticks(t, 4)

	pollReview(t, r, 1, "pushed", false, "success")
	r.Ticks(t, 8)
	userSays(t, r, id, "and now?")
	r.Ticks(t, 4)

	runs := reviewerRuns(f)
	if len(runs) != 6 {
		t.Fatalf("the reviewer ran %d times, want review, refute and answer before the push and after it", len(runs))
	}

	review, again, reply := runs[0], runs[3], runs[5]

	if again.ClaudeID != "convo-"+review.Name {
		t.Fatalf("the review after the push resumed %q, want the first review's conversation", again.ClaudeID)
	}

	if reply.ClaudeID != "convo-"+again.Name {
		t.Fatalf("the answer resumed %q, want the new review's conversation", reply.ClaudeID)
	}
}

func TestReviewAfterAPushStartsFresh(t *testing.T) {
	t.Parallel()

	for why, set := range map[string]string{"ttl": "ended = ended - 3600", "model": "model = 'haiku'"} {
		t.Run(why, func(t *testing.T) {
			t.Parallel()

			r, f, id := answeringReviewer(t)
			r.E.ContextSave = 60

			db, err := storetest.Open(t, r.Paths)
			noErr(t, err)

			//nolint:gosec // the test's own constants
			_, err = db.ExecContext(t.Context(), "CREATE TRIGGER spoil AFTER UPDATE OF ended ON item_step "+
				"WHEN NEW.step = 'review' AND OLD.ended = 0 BEGIN UPDATE item_step SET "+set+" WHERE id = NEW.id; END")
			noErr(t, err)

			r.Ticks(t, 8)
			pollReview(t, r, 1, "pushed", false, "success")
			r.Ticks(t, 8)

			runs := reviewerRuns(f)
			if len(runs) != 4 || runs[2].ClaudeID != "" {
				t.Fatalf("reviewer runs %+v, want the review after the push in a new conversation", runs)
			}

			fresh, err := r.T.FreshWhy(t.Context(), id)
			noErr(t, err)

			n, ok := tracker.ParseStepSession(runs[2].Name)
			if !ok || fresh[n.Step] != why {
				t.Fatalf("stored %v for %q, want %q", fresh, runs[2].Name, why)
			}
		})
	}
}

func TestReviewPromptNamesTheBaseDiff(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		since     string
		baseMoved bool
		want      []string
	}{
		"own diff":   {want: []string{"`git diff fork ", "`git log fork..", "never diff against main or origin/main"}},
		"delta":      {since: "old", want: []string{"Since: old was reviewed; review only `git diff old.."}},
		"base moved": {baseMoved: true, want: []string{"merged into the branch since the last review", "whole `git diff fork "}},
	} {
		r, _, fr := newReview(t, tracker.LevelComment)
		fr.base, fr.since, fr.baseMoved = "fork", c.since, c.baseMoved
		id := fileReview(t, r, 1, fr.head)

		i, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		got, err := r.f.StepText(t.Context(), &tracker.Step{Step: tracker.StepReview, Round: 1}, &i)
		noErr(t, err)

		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: prompt %q lacks %q", name, got, w)
			}
		}

		if c.since == "" && strings.Contains(got, "Since:") {
			t.Errorf("%s: prompt %q holds a delta line", name, got)
		}
	}
}

func TestReviewStepReadsReplies(t *testing.T) {
	t.Parallel()

	const at, note = "2026-01-02T00:00:00Z", "ann: fixed in the last push"

	for name, readErr := range map[string]error{"read": nil, "read fails": errPost} {
		r, f, id := answeringReviewer(t)
		fr := r.st.reviewer.(*fakeReviewer) //nolint:forcetypeassert // the fake reviewRunner installed
		fr.replies, fr.repliesErr = map[string]string{at: note}, readErr

		var told []string

		r.St.OnTell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

		r.Ticks(t, 8)

		prompts := f.Prompts[tracker.RoleReviewer]
		if len(prompts) == 0 {
			t.Fatalf("%s: no review ran", name)
		}

		i, err := r.T.Get(t.Context(), id)
		noErr(t, err)

		wantAt, stored := at, 1
		if readErr != nil {
			wantAt, stored = "", 0
		}

		if got := strings.Contains(prompts[0], note); got != (readErr == nil) {
			t.Errorf("%s: reply in the prompt %v: %q", name, got, prompts[0])
		}

		if i.Extra.ReplyAt != wantAt || len(i.Extra.Replies) != stored || len(i.Extra.Unread()) != 0 {
			t.Errorf("%s: reply at %q, replies %q, unread %q", name, i.Extra.ReplyAt, i.Extra.Replies, i.Extra.Unread())
		}

		if slices.ContainsFunc(told, func(s string) bool { return strings.Contains(s, note) }) {
			t.Errorf("%s: the inspector was told %q", name, told)
		}
	}
}

func TestAnswerPromptNamesTheCheckoutCommit(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)
	commit := r.st.reviewer.(*fakeReviewer).head //nolint:forcetypeassert // the fake this test installed

	r.Ticks(t, 6)
	userSays(t, r, id, "why?")
	r.Ticks(t, 2)

	prompts := f.Prompts[tracker.RoleReviewer]
	if got := prompts[len(prompts)-1]; !strings.Contains(got, "at commit "+commit+";") || strings.Contains(got, "moved") {
		t.Fatalf("answer prompt %q: want the checkout's commit and no moved head", got)
	}

	pollReview(t, r, 1, "pushed", false, "running")
	userSays(t, r, id, "and now?")
	r.Ticks(t, 3)

	prompts = f.Prompts[tracker.RoleReviewer]
	got := prompts[len(prompts)-1]

	if !strings.Contains(got, "Mode: answer.") || !strings.Contains(got, "at commit "+commit+";") ||
		!strings.Contains(got, "The MR's head moved to pushed; this checkout does not hold it.") {
		t.Fatalf("answer prompt %q: want the checkout's commit and the moved head", got)
	}
}

func TestAnswerRepliesToTheQuestion(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)

	var told []string

	r.St.OnTell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	r.Ticks(t, 8)

	asked := userSays(t, r, id, "why is the retry a should?")
	r.Ticks(t, 4)
	wantReplied(t, r, id, asked)

	cs, err := r.T.Comments(t.Context(), id)
	noErr(t, err)

	if len(cs) != 2 || cs[1].Body != "the retry is untested" {
		t.Fatalf("conversation %+v, want the reviewer's reply as its report", cs)
	}

	if s := lastOfReview(t, r, id, tracker.StepAnswer); s.Result != tracker.ResDone || s.Output.Report == cs[1].Body {
		t.Fatalf("answer step %+v: its report would show the reply twice", s)
	}

	base := f.Answers[tracker.RoleReviewer]
	f.Answers[tracker.RoleReviewer] = func(p string) (answer, func()) {
		if answerMode(f) {
			return answer{Result: tracker.ResBlocked, Report: "rerun the review first"}, nil
		}

		return base(p)
	}

	userSays(t, r, id, "rerun it")
	r.Ticks(t, 3)

	if cs, _ = r.T.Comments(t.Context(), id); len(cs) != 3 || len(tracker.Unanswered(cs)) != 1 {
		t.Fatalf("conversation %+v, want the blocked question left unanswered", cs)
	}

	wantToldOnce(t, told, id)
	wantWaitingForAuthor(t, r, id)
}

func TestCommentDuringAnAnswerGetsItsOwn(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t)

	r.Ticks(t, 8)

	base := f.Answers[tracker.RoleReviewer]
	during := int64(0)

	f.Answers[tracker.RoleReviewer] = func(p string) (answer, func()) {
		if during == 0 && answerMode(f) {
			during = userSays(t, r, id, "and while you are at it?")
		}

		return base(p)
	}

	first := userSays(t, r, id, "why?")
	r.Ticks(t, 6)

	prompts := f.Prompts[tracker.RoleReviewer]
	if len(prompts) != 4 {
		t.Fatalf("the reviewer ran %d times, want a review, a refute and an answer for each round", len(prompts))
	}

	mine, other := fmt.Sprintf("Comment %d:", first), fmt.Sprintf("Comment %d:", during)
	if !strings.Contains(prompts[2], mine) || strings.Contains(prompts[2], other) {
		t.Fatalf("first answer prompt %q: want comment %d alone", prompts[2], first)
	}

	if !strings.Contains(prompts[3], mine) || !strings.Contains(prompts[3], other) {
		t.Fatalf("second answer prompt %q: want both comments, none was replied to yet", prompts[3])
	}

	wantReplied(t, r, id, first, during)
}
