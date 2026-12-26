package reviewflow

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	"patrol/internal/reviews"
	"patrol/internal/tracker"
)

func TestMain(m *testing.M) { os.Exit(flowtest.Main(m)) }

// rig is the review flow on a flowtest harness.
type rig struct {
	*flowtest.Harness

	f  *Flow
	st *stubs
}

// newReview is a rig whose rules start each review at level and whose reviewer checks it out in the harness root.
func newReview(tb testing.TB, level string) (*rig, *flowtest.Sessions, *fakeReviewer) {
	tb.Helper()

	h := flowtest.New(tb, nil)
	fr := &fakeReviewer{dir: h.Root, head: flowtest.Git(tb, h.Root, "rev-parse", "HEAD")}
	st := &stubs{reviewer: fr, match: func(context.Context, *tracker.Item) (string, bool) { return level, true }}

	r := &rig{Harness: h, st: st, f: New(h.E.ReviewHost(), Deps{Reviewer: stubReviewer{st}, Match: st})}
	h.E.Handle(tracker.KindReview, r.f)
	h.E.Running().Slots[tracker.KindReview] = 2
	h.F.Answers[tracker.RoleEditor] = editorWith(h.F, func(s string) string { return s })

	return r, h.F, fr
}

// stubs are the review flow's deps as settable fields; a nil one answers as the flow's No* fallback.
type stubs struct {
	reviewer Reviewer
	match    func(ctx context.Context, i *tracker.Item) (level string, ok bool)
}

func (s *stubs) Match(ctx context.Context, i *tracker.Item) (level string, ok bool) {
	if s.match == nil {
		return NoMatch{}.Match(ctx, i)
	}

	return s.match(ctx, i)
}

type stubReviewer struct{ s *stubs }

func (v stubReviewer) Prepare(ctx context.Context, i *tracker.Item) (*reviews.Target, error) {
	return v.to().Prepare(ctx, i)
}

func (v stubReviewer) Dir(i *tracker.Item) string { return v.to().Dir(i) }

func (v stubReviewer) Remove(ctx context.Context, i *tracker.Item) error {
	return v.to().Remove(ctx, i)
}

func (v stubReviewer) Post(ctx context.Context, i *tracker.Item, fs []tracker.Finding, posted func(int) error) error {
	return v.to().Post(ctx, i, fs, posted)
}

func (v stubReviewer) Approve(ctx context.Context, i *tracker.Item) error {
	return v.to().Approve(ctx, i)
}

func (v stubReviewer) Approved(ctx context.Context, i *tracker.Item) (bool, error) {
	return v.to().Approved(ctx, i)
}

func (v stubReviewer) RequestChanges(ctx context.Context, i *tracker.Item) error {
	return v.to().RequestChanges(ctx, i)
}

func (v stubReviewer) Replies(ctx context.Context, mr, author, since string) (notes []string, newest string, err error) {
	return v.to().Replies(ctx, mr, author, since)
}

func (v stubReviewer) to() Reviewer {
	if v.s.reviewer == nil {
		return NoReviewer{}
	}

	return v.s.reviewer
}

func (r *rig) TakeReview(ctx context.Context, id int64, note string) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.Take(ctx, id, note)
}

func (r *rig) Verdict(ctx context.Context, id int64, verdict string) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.Verdict(ctx, id, verdict)
}

func (r *rig) Reapprove(ctx context.Context, id int64) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.Reapprove(ctx, id)
}

func (r *rig) SettleApproved(ctx context.Context, id int64) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.SettleApproved(ctx, id)
}

func (r *rig) OpenReviewChat(ctx context.Context, id int64, t tracker.Tier) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.OpenChat(ctx, id, t)
}

// mu is the engine's lock the runner holds around the flow's calls.
func (r *rig) mu() *sync.Mutex {
	mu, _ := r.E.Locks()

	return mu
}

type answer = engine.Answer

func ans(result string, out *tracker.Output) func(string) (answer, func()) {
	return flowtest.Ans(result, out)
}

const guideText = "Prefer the short word."

// guided gives the flow a writing guide and the languages of its texts.
func guided(r *rig) {
	r.St.OnTexts = func() flow.Texts { return flow.Texts{Guide: guideText, Team: "German"} }
}

func openAsk(t *testing.T, r *rig, id int64, action string) tracker.Ask {
	t.Helper()

	asks, err := r.T.Asks(t.Context(), id)
	noErr(t, err)

	for k := range asks {
		for _, o := range asks[k].Options {
			if asks[k].Answered == 0 && o.Action == action {
				return asks[k]
			}
		}
	}

	t.Fatalf("no open %s ask on #%d: %+v", action, id, asks)

	return tracker.Ask{}
}

// tap answers the open ask's action option and runs a tick.
func tap(t *testing.T, r *rig, id int64, action string) {
	t.Helper()

	a := openAsk(t, r, id, action)

	for _, o := range a.Options {
		if o.Action == action {
			_, err := r.T.Answer(t.Context(), a.ID, o.Key, "")
			noErr(t, err)
		}
	}

	r.Ticks(t, 1)
}

// sinkKeys has r journal its errors into keys and print its lines into said.
func sinkKeys(r *rig) (keys, said *[]string) {
	var mu sync.Mutex

	keys, said = &[]string{}, &[]string{}
	r.St.OnError = func(_ context.Context, key string, _ int64, _, _ string, _ ...any) {
		mu.Lock()
		defer mu.Unlock()

		*keys = append(*keys, key)
	}
	r.St.OnSay = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()

		*said = append(*said, fmt.Sprintf(format, args...))
	}

	return keys, said
}

// feedProblems is the problems on the item's feed, of any kind.
func feedProblems(t *testing.T, r *rig, id int64) []string {
	t.Helper()

	events, err := r.T.Feed(t.Context(), id, 0, 1000)
	noErr(t, err)

	var out []string

	for k := range events {
		if e := &events[k]; e.Kind == tracker.EventProblem {
			out = append(out, e.Text)
		}
	}

	return out
}

func onlyStep(t *testing.T, r *rig, id int64) tracker.Step {
	t.Helper()

	steps, err := r.T.AllSteps(t.Context(), id)
	if err != nil || len(steps) != 1 {
		t.Fatalf("steps %+v %v", steps, err)
	}

	return steps[0]
}

// requireNoProblem wants no problem flagged on the item.
func requireNoProblem(t *testing.T, r *rig, id int64) {
	t.Helper()

	notices, err := r.T.Notices(t.Context())
	noErr(t, err)

	for _, n := range notices {
		if n.Item == id && n.Kind == tracker.NoticeFlagged {
			t.Errorf("a stopped run recorded a problem: %s", n.Text)
		}
	}
}

func noErr(tb testing.TB, err error) {
	tb.Helper()
	flowtest.NoErr(tb, err)
}
