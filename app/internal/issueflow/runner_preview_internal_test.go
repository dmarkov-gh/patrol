package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func TestSlowPreviewFailsOnlyItsIssue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	slow, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "slow"})
	if err != nil {
		t.Fatal(err)
	}

	fast, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "fast"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

	r.Running().Slots[tracker.KindIssue] = 2
	stub(r).preview = func(ctx context.Context, lane string, _ bool) (string, error) {
		if lane == Lane(slow) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("preview context has no deadline")
			}

			return "", context.DeadlineExceeded
		}

		return "Main's page as it is: http://x/patrol\n", nil
	}

	ticks(t, r, 6)

	got := problems(t, r, slow)
	if len(got) == 0 || slices.ContainsFunc(got, func(p string) bool { return !strings.Contains(p, "deadline exceeded") }) {
		t.Fatalf("slow issue problems %q", got)
	}

	if got = problems(t, r, fast); len(got) != 0 {
		t.Fatalf("fast issue got problems %q", got)
	}

	if !slices.Contains(f.ran, "designer") {
		t.Fatalf("the fast issue's step did not start: %v", f.ran)
	}
}

// tickUntil ticks, waiting for no flight, until done.
func tickUntil(t *testing.T, r *Runner, done func() bool) {
	t.Helper()

	testkit.Eventually(t, "ticks get there", func() bool {
		r.Tick(hostCtx(t, r))

		return done()
	})
}

func TestPreviewBuildOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	r.tun.PreviewBuildTimeout = 7 * time.Minute
	ctx := t.Context()
	ids := make([]int64, 2)

	for k, title := range []string{"slow", "fast"} {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		ids[k] = id
	}

	slow, fast := ids[0], ids[1]

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

	r.Running().Slots[tracker.KindIssue] = 2
	r.ItemWait = 20 * time.Second

	var (
		mu       sync.Mutex
		builds   int
		deadline time.Duration
		started  = map[string]int{} // slow's builds when the lane's first preview started
	)

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	stub(r).buildPreview = func(bctx context.Context, lane string) error {
		if lane != Lane(slow) {
			return nil
		}

		mu.Lock()
		builds++

		if d, ok := bctx.Deadline(); ok {
			deadline = time.Until(d)
		}
		mu.Unlock()

		<-release

		return nil
	}
	stub(r).preview = func(_ context.Context, lane string, _ bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()

		if _, ok := started[lane]; !ok {
			started[lane] = builds
		}

		return "Main's page as it is: http://x/patrol\n", nil
	}

	seen := func(lane string) bool {
		mu.Lock()
		defer mu.Unlock()

		_, ok := started[lane]

		return ok
	}

	tickUntil(t, r, func() bool {
		ok := seen(Lane(fast))

		mu.Lock()
		defer mu.Unlock()

		return ok && builds > 0
	})

	mu.Lock()
	_, early := started[Lane(slow)]
	left := deadline
	mu.Unlock()

	if early {
		t.Fatal("the slow issue's step started while its preview built")
	}

	if left <= r.ItemWait || left > r.tun.PreviewBuildTimeout {
		t.Fatalf("build deadline in %v; want past the item budget %v, within %v", left, r.ItemWait, r.tun.PreviewBuildTimeout)
	}

	if got := r.PreviewBuilds()[slow]; got != tracker.StepMockup {
		t.Fatalf("preview builds name %q for the slow issue while it builds, want mockup", got)
	}

	free()
	tickUntil(t, r, func() bool { return seen(Lane(slow)) })
	r.flights.Wait()

	if got, ok := r.PreviewBuilds()[slow]; ok {
		t.Fatalf("preview builds still name %q after the build", got)
	}

	mu.Lock()
	defer mu.Unlock()

	if started[Lane(slow)] != 1 {
		t.Fatalf("%d builds before the slow issue's designer, want 1", started[Lane(slow)])
	}
}

// uiIssue files an issue whose groom asks a mockup and design.
func uiIssue(t *testing.T, r *Runner, f *fakeSessions) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})
	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }

	return id
}

func TestPreviewRebuiltForChangedLane(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)

	var builds atomic.Int64

	stub(r).buildPreview = func(context.Context, string) error {
		if builds.Add(1) > 1 {
			return nil
		}

		// The lane changes under the first build, so no launch may use it up.
		return os.WriteFile(filepath.Join(r.Worktree(id), "changed.txt"), []byte("x\n"), 0o600)
	}
	stub(r).preview = func(context.Context, string, bool) (string, error) {
		return fmt.Sprintf("page-of-build=%d\n", builds.Load()), nil
	}

	ticks(t, r, 6)

	if got := f.prompts["designer"]; len(got) == 0 || !strings.Contains(got[0], "page-of-build=2\n") {
		t.Fatalf("designer prompts %q, want the first on the second build", got)
	}
}

func TestCloseStopsPreviewBuild(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)
	entered := make(chan struct{})

	var inWorktree atomic.Bool

	stub(r).buildPreview = func(ctx context.Context, _ string) error {
		close(entered)
		<-ctx.Done()

		_, err := os.Stat(r.Worktree(id))
		inWorktree.Store(err == nil)

		return context.Cause(ctx)
	}

	tickUntil(t, r, func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	if err := r.Close(t.Context(), id, "not needed"); err != nil {
		t.Fatal(err)
	}

	r.flights.Wait()

	if !inWorktree.Load() {
		t.Fatal("the worktree went before the build ended")
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems %q after the close", got)
	}

	if _, err := os.Stat(r.Worktree(id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worktree stat = %v, want it gone", err)
	}
}

// runUIMajor files an issue whose groom asks a mockup and design and ticks until the designer ran, answering with
// dump; it returns the designer's prompts and the dirs DumpPreview was asked for.
func runUIMajor(t *testing.T, dump func(lane, dir string) string) (prompts, dirs []string) {
	t.Helper()

	r, f, _ := newRunner(t)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }
	stub(r).dumpPreview = func(context.Context) DumpStart {
		return func(_ context.Context, lane, dir string) string {
			if lane != Lane(id) {
				t.Errorf("dump lane %q, want %q", lane, Lane(id))
			}

			dirs = append(dirs, dir)

			return dump(lane, dir)
		}
	}

	ticks(t, r, 6)

	return f.prompts["designer"], dirs
}

func TestSlowDumpRunsOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ids := []int64{uiIssue(t, r, f), uiIssue(t, r, f)}
	r.Running().Slots[tracker.KindIssue] = 2
	r.ItemWait = 20 * time.Second

	var (
		mu      sync.Mutex
		started = map[string]bool{}
		dumps   atomic.Int64
		bounded atomic.Bool
	)

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	stub(r).preview = func(_ context.Context, lane string, _ bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()

		started[lane] = true

		return "Fixture page: http://x/patrol\n", nil
	}
	stub(r).dumpPreview = func(ctx context.Context) DumpStart {
		if dumps.Add(1) == 1 {
			_, ok := ctx.Deadline()
			bounded.Store(ok)

			<-release
		}

		return func(_ context.Context, lane, _ string) string { return "Dump page of " + lane + "\n" }
	}

	seen := func() int {
		mu.Lock()
		defer mu.Unlock()

		return len(started)
	}

	tickUntil(t, r, func() bool { return seen() == 1 })

	// The held dump's issue is the one that has not started.
	mu.Lock()

	slow := Lane(ids[0])
	if started[slow] {
		slow = Lane(ids[1])
	}
	mu.Unlock()

	if bounded.Load() {
		t.Fatal("the item budget bounds the dump")
	}

	free()
	tickUntil(t, r, func() bool { return seen() == 2 })
	r.flights.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()

	if !slices.ContainsFunc(f.prompts["designer"], func(p string) bool { return strings.Contains(p, "Dump page of "+slow+"\n") }) {
		t.Fatalf("no designer prompt carries the held dump's lines: %q", f.prompts["designer"])
	}
}

func TestCloseStopsSlowDump(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)
	entered := make(chan struct{})

	var canceled atomic.Bool

	stub(r).dumpPreview = func(ctx context.Context) DumpStart {
		close(entered)
		<-ctx.Done()
		canceled.Store(true)

		return func(context.Context, string, string) string { return "" }
	}

	tickUntil(t, r, func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	if err := r.Close(t.Context(), id, "not needed"); err != nil {
		t.Fatal(err)
	}

	r.flights.Wait()

	if !canceled.Load() {
		t.Fatal("the close left the dump running")
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems %q after the close", got)
	}
}

func TestDumpStartsDuringBuild(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	entered := make(chan struct{})

	stub(r).dumpPreview = func(context.Context) DumpStart {
		close(entered)

		return nil
	}
	stub(r).buildPreview = func(ctx context.Context, _ string) error {
		select {
		case <-entered:
			return nil
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}

	bctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	_, _, err := r.buildParts(bctx, t.Context(), 1, builtAt{}, tracker.StepMockup, &prepTimes{})
	if err != nil {
		t.Fatalf("the dump did not start during the build: %v", err)
	}
}

func TestFailedBuildDropsDump(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	entered := make(chan struct{})

	var dumpEnd error

	stub(r).dumpPreview = func(ctx context.Context) DumpStart {
		close(entered)
		<-ctx.Done()
		dumpEnd = ctx.Err()

		return func(context.Context, string, string) string { return "" }
	}
	stub(r).buildPreview = func(ctx context.Context, _ string) error {
		select {
		case <-entered:
			return errNoAnswer
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}

	run, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	bctx, stop := context.WithTimeout(run, 10*time.Second)
	defer stop()

	dump, _, err := r.buildParts(bctx, run, 1, builtAt{}, tracker.StepMockup, &prepTimes{})
	if !errors.Is(err, errNoAnswer) || dump != nil {
		t.Errorf("error %v, dump kept %t; want the build's error and no dump", err, dump != nil)
	}

	if !errors.Is(dumpEnd, context.Canceled) {
		t.Errorf("the dump ended with %v, want canceled", dumpEnd)
	}
}
