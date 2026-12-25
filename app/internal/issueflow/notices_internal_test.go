package issueflow

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/tracker"
)

func TestUnsentNoticeSurvivesRebuild(t *testing.T) {
	t.Parallel()

	r1, f, _ := newRunner(t)
	ctx, id := t.Context(), fileIssue(t, r1)

	var got []string

	tell := func(_ context.Context, _, text string, _ bus.Topic) { got = append(got, text) }
	stub(r1).tell = tell

	cctx, cancel := context.WithCancel(ctx)
	cancel()

	r1.Notify(cctx, id, "stuck", "")

	rows, err := r1.t.Unsent(ctx, tracker.UnsentNotice)
	if err != nil || len(rows) != 1 || len(got) != 0 {
		t.Fatalf("unsent %+v %v, told %q, want one queued notice and none told", rows, err, got)
	}

	r2 := restub(r1, f, &Config{}, nil)
	r2.RetryProblems(ctx)
	r2.RetryProblems(ctx)

	if want := []string{fmt.Sprintf("#%d needs you: stuck", id)}; !slices.Equal(got, want) {
		t.Fatalf("told %q, want %q", got, want)
	}
}

func TestNoticesSurviveRebuild(t *testing.T) {
	t.Parallel()

	r1, f, _ := newRunner(t)
	ctx, id := t.Context(), fileIssue(t, r1)

	var (
		mu    sync.Mutex
		tells int
	)

	tell := func(context.Context, string, string, bus.Topic) {
		mu.Lock()
		defer mu.Unlock()

		tells++
	}
	told := func() int {
		mu.Lock()
		defer mu.Unlock()

		return tells
	}
	notes := func(r *Runner) int {
		cs, err := r.t.Comments(ctx, id)
		noErr(t, err)

		return len(cs)
	}
	rebuild := func() *Runner { return restub(r1, f, &Config{}, nil) }

	stub(r1).tell = tell
	files := []string{"a.md", "b.md"}

	r1.Notify(ctx, id, "stuck", "")
	r1.problem(ctx, id, "boom")
	r1.land.NoteDirty(ctx, id, files)

	if !r1.DescribeFailure(ctx, id, "no title") || !r1.ReadyFailure(ctx, id, "no reviewer") || !r1.firstUnrelated(ctx, id) ||
		told() != 1 {
		t.Fatalf("first run: told %d, want 1 and the described, unready and orphaned facts new", told())
	}

	sent := notes(r1)
	r2 := rebuild()

	r2.Notify(ctx, id, "stuck", "")
	r2.land.NoteDirty(ctx, id, files)

	if r2.problem(ctx, id, "boom") || r2.DescribeFailure(ctx, id, "no title") || r2.ReadyFailure(ctx, id, "no reviewer") ||
		r2.firstUnrelated(ctx, id) || told() != 1 || notes(r2) != sent {
		t.Fatalf("rebuilt runner repeated a notice: told %d, notes %d, want 1 and %d", told(), notes(r2), sent)
	}

	r2.forget(ctx, id)

	r3 := rebuild()
	r3.Notify(ctx, id, "stuck", "")
	r3.land.NoteDirty(ctx, id, files)

	if !r3.problem(ctx, id, "boom") || !r3.DescribeFailure(ctx, id, "no title") || !r3.ReadyFailure(ctx, id, "no reviewer") ||
		!r3.firstUnrelated(ctx, id) || told() != 2 || notes(r3) != sent+1 {
		t.Fatalf("after forget: told %d, notes %d, want 2 and %d", told(), notes(r3), sent+1)
	}
}
