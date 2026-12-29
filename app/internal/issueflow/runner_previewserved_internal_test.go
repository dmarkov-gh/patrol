package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/flow"
	"patrol/internal/journal"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestPreviewServedOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ids := []int64{uiIssue(t, r, f), uiIssue(t, r, f)}
	r.Running().Slots[tracker.KindIssue] = 2

	var (
		mu     sync.Mutex
		served = map[string]bool{}
		held   string
	)

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	stub(r).dumpPreview = func(context.Context) DumpStart {
		return func(_ context.Context, lane, _ string) string { return "Dump page of " + lane + "\n" }
	}
	stub(r).preview = func(_ context.Context, lane string, _ bool) (string, error) {
		mu.Lock()

		first := held == ""
		if first {
			held = lane
		}
		mu.Unlock()

		if first {
			<-release
		}

		mu.Lock()
		defer mu.Unlock()

		served[lane] = true

		return "Fixture page of " + lane + "\n", nil
	}

	other := func() bool {
		mu.Lock()
		defer mu.Unlock()

		return len(served) == 1
	}

	tickUntil(t, r, other)
	tickUntil(t, r, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return len(f.prompts["designer"]) > 0
	})

	free()
	r.flights.Wait()
	ticks(t, r, 4)

	r.mu.Lock()
	defer r.mu.Unlock()

	if held != Lane(ids[0]) && held != Lane(ids[1]) {
		t.Fatalf("held lane %q", held)
	}

	both := func(p string) bool {
		page := strings.Index(p, "Fixture page of "+held+"\n")

		return page >= 0 && strings.Index(p, "Dump page of "+held+"\n") > page
	}

	if !slices.ContainsFunc(f.prompts["designer"], both) {
		t.Fatalf("no designer prompt carries the held lane's pages: %q", f.prompts["designer"])
	}
}

func TestStopEndsServedPreview(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// rebuild is the build after the lane changed under the served pages; nil: the lane stays.
		rebuild func(ctx context.Context) error
	}{
		{name: "waiting for the step"},
		{name: "during a rebuild", rebuild: func(ctx context.Context) error {
			<-ctx.Done()

			return context.Cause(ctx)
		}},
		{name: "after a failed rebuild", rebuild: func(context.Context) error { return errNoAnswer }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := uiIssue(t, r, f)

			var ended []string

			stub(r).dumpPreview = func(context.Context) DumpStart {
				return func(_ context.Context, _, dir string) string {
					put(t, filepath.Join(dir, "dump.json"), "{}")

					return "Dump page\n"
				}
			}
			stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page\n", nil }
			stub(r).endPreview = func(_ context.Context, lane string, last bool) {
				ended = append(ended, lane+" "+strconv.FormatBool(last))
			}

			// The pages are served outside the tick and the step waits for the next one.
			r.mu.Lock()
			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)
			r.buildAway(t.Context(), &i, tracker.StepDesign, &previewDelay{})
			r.mu.Unlock()
			r.flights.Wait()

			dump := filepath.Join(r.dumpDir(id), "dump.json")
			if _, err = os.Stat(dump); err != nil {
				t.Fatalf("no dump served: %v", err)
			}

			ended = nil

			if tc.rebuild != nil {
				stub(r).buildPreview = func(ctx context.Context, _ string) error { return tc.rebuild(ctx) }

				r.mu.Lock()
				r.previewDue(t.Context(), &flow.Input{Item: i, Tree: "changed"}, tracker.StepDesign)
				r.mu.Unlock()
			}

			noErr(t, r.Close(t.Context(), id, "not needed"))
			r.flights.Wait()

			if !slices.Equal(ended, []string{Lane(id) + " true"}) {
				t.Errorf("EndPreview calls %q, want the lane's with last", ended)
			}

			if _, err = os.Stat(dump); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the dump stayed: %v", err)
			}
		})
	}
}

func TestBuildAwayLogsParts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		outcome string
		build   error
		cut     bool
		parts   string
	}{
		{outcome: "ready", parts: "pages 2s, diff 3s, shift 4s"},
		{outcome: "failed", build: errNoAnswer, parts: "pages 0s, diff 0s, shift 0s"},
		{outcome: "cut", cut: true, parts: "pages 0s, diff 0s, shift 0s"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := uiIssue(t, r, f)

			var (
				mu   sync.Mutex
				said []string
			)

			stub(r).say = func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()

				if line := fmt.Sprintf(format, args...); strings.HasPrefix(line, "preview prep") {
					said = append(said, line)
				}
			}
			stub(r).buildPreview = func(ctx context.Context, _ string) error {
				if tc.cut {
					<-ctx.Done()

					return context.Cause(ctx)
				}

				return tc.build
			}
			stub(r).sweep = func(context.Context, string) (Sweep, error) {
				return Sweep{Pages: 2 * time.Second, Diff: 3 * time.Second, Shift: 4 * time.Second}, errNoAnswer
			}

			r.mu.Lock()
			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)
			r.buildAway(t.Context(), &i, tracker.StepDesign, &previewDelay{})
			r.mu.Unlock()

			if tc.cut {
				r.stopBuild(t.Context(), id)
			}

			r.flights.Wait()

			mu.Lock()
			defer mu.Unlock()

			head := fmt.Sprintf("preview prep #%d %s %s:", id, tracker.StepDesign, tc.outcome)
			if len(said) != 1 || !strings.HasPrefix(said[0], head) || !strings.Contains(said[0], tc.parts) {
				t.Errorf("preparation lines %q, want one %q with %q", said, head, tc.parts)
			}

			db, err := storetest.Open(t, r.paths)
			noErr(t, err)

			events, err := journal.List(t.Context(), db, &journal.Query{Item: id, Kinds: []string{tracker.EventPrepared}})
			noErr(t, err)

			got := make([]string, 0, len(events))
			for k := range events {
				got = append(got, string(events[k].Payload))
			}

			want := fmt.Sprintf(`{"outcome":%q,"step":%q}`, tc.outcome, tracker.StepDesign)
			if !slices.Equal(got, []string{want}) {
				t.Errorf("preparation events %q of #%d, want %s", got, id, want)
			}
		})
	}
}

func TestPreviewDueSkipsConflictedMockup(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	i, err := r.t.Get(t.Context(), uiIssue(t, r, f))
	noErr(t, err)

	var built atomic.Int32

	stub(r).buildPreview = func(context.Context, string) error {
		built.Add(1)

		return nil
	}

	due := func(conflict ...string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return r.previewDue(t.Context(), &flow.Input{Item: i, Conflict: conflict}, tracker.StepMockup)
	}

	conflicted := due("ui/src/a.tsx")

	r.flights.Wait()

	if conflicted || built.Load() != 0 {
		t.Errorf("conflicted lane: due %v, %d builds, want none", conflicted, built.Load())
	}

	clean := due()

	r.flights.Wait()

	if !clean || built.Load() != 1 {
		t.Errorf("clean lane: due %v, %d builds, want one", clean, built.Load())
	}
}

func TestDesignStepNamesDumpPage(t *testing.T) {
	t.Parallel()

	prompts, dirs := runUIMajor(t, func(_, dir string) string { return "Dump page: http://d/patrol (dump: " + dir + "/dump.json)\n" })

	if len(prompts) == 0 || len(dirs) != len(prompts) {
		t.Fatalf("%d designer prompts for %d dumps", len(prompts), len(dirs))
	}

	for k, p := range prompts {
		fixture, dump := strings.Index(p, "Fixture page: http://x/patrol"), strings.Index(p, "Dump page: http://d/patrol (dump: "+dirs[k])

		if fixture < 0 || dump < fixture {
			t.Errorf("prompt %d lacks the dump lines after the fixture ones: %s", k, p)
		}

		if !strings.Contains(dirs[k], filepath.Join("issues", "dumps", "i")) {
			t.Errorf("dump dir %q is not the lane's dump dir", dirs[k])
		}
	}
}

func TestDumpFailureKeepsStep(t *testing.T) {
	t.Parallel()

	prompts, _ := runUIMajor(t, func(_, _ string) string { return "No dump page: patrol is not running; walk the fixture page only.\n" })

	if len(prompts) == 0 {
		t.Fatal("the designer step did not start")
	}

	for _, p := range prompts {
		if !strings.Contains(p, "No dump page: ") || !strings.Contains(p, "Fixture page: http://x/patrol") {
			t.Errorf("prompt lacks the failure line or the fixture page: %s", p)
		}
	}
}

func TestFailedPreviewStopsMainWhenAlone(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)

	var got []string

	stub(r).preview = func(context.Context, string, bool) (string, error) { return "", tracker.ErrInvalid }
	stub(r).endPreview = func(_ context.Context, lane string, last bool) { got = append(got, lane+" "+strconv.FormatBool(last)) }

	ticks(t, r, 6)

	if len(got) == 0 || got[0] != Lane(id)+" true" {
		t.Fatalf("EndPreview calls %q, want the lane's with last", got)
	}
}

// brokenPreview counts a runner's failing preview on a frozen clock: tries, failures and the errors logged for them.
type brokenPreview struct {
	now, attempts, fails, errs atomic.Int64
	fixed                      atomic.Bool
}

// breakPreview makes the preview's build or start, as failing says, fail until fixed.
func breakPreview(r *Runner, failing string) *brokenPreview {
	p := &brokenPreview{}
	p.now.Store(time.Now().UnixNano())

	r.Clock = func() time.Time { return time.Unix(0, p.now.Load()) }
	stub(r).errSink = func(_ context.Context, key string, _ int64, _, _ string, _ ...any) {
		if key == "runner-advance" {
			p.errs.Add(1)
		}
	}

	try := func(at string) error {
		if at != failing {
			return nil
		}

		p.attempts.Add(1)

		if p.fixed.Load() {
			return nil
		}

		p.fails.Add(1)

		return errNoAnswer
	}
	stub(r).buildPreview = func(context.Context, string) error { return try("build") }
	stub(r).preview = func(context.Context, string, bool) (string, error) {
		return "Fixture page: http://x/patrol\n", try("start")
	}

	return p
}

// ticksAway ticks eight times, waiting out each tick's flights.
func ticksAway(t *testing.T, r *Runner) {
	t.Helper()

	for range 8 {
		r.Tick(t.Context())
		r.flights.Wait()
	}
}

func TestFailedPreviewWaitsBeforeRetry(t *testing.T) {
	t.Parallel()

	for _, failing := range []string{"build", "start"} {
		t.Run(failing, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := uiIssue(t, r, f)
			p := breakPreview(r, failing)

			expect := func(when string, want int64) {
				t.Helper()

				ticksAway(t, r)

				if p.attempts.Load() != want || p.errs.Load() != p.fails.Load() {
					t.Fatalf("%s: %d attempts, %d errors for %d failures; want %d attempts",
						when, p.attempts.Load(), p.errs.Load(), p.fails.Load(), want)
				}
			}
			pass := func(d time.Duration) { p.now.Add(int64(d)) }

			expect("frozen clock", 1)

			if got := problems(t, r, id); !slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, "preview: ") }) {
				t.Fatalf("problems %q, want the preview's", got)
			}

			if r.flaggedProblem(id) == "" || slices.Contains(r.Holders, id) {
				t.Fatalf("flagged %q, holders %v; want the problem to stand and no slot", r.flaggedProblem(id), r.Holders)
			}

			pass(previewRetryFirst)
			expect("first pause over", 2)
			pass(previewRetryFirst)
			expect("within the doubled pause", 2)
			pass(previewRetryFirst)
			expect("doubled pause over", 3)

			noErr(t, r.t.Retry(t.Context(), id, tracker.RoleSteward, r.previewDelays[id].step, "", 0))
			expect("retry", 4)

			key := r.previewDelays[id]
			for range 8 {
				r.delayPreview(id, &key)
			}

			if got := r.previewDelays[id].wait; got != previewRetryMax {
				t.Fatalf("pause %v, want the cap %v", got, previewRetryMax)
			}

			put(t, filepath.Join(r.Worktree(id), "changed.txt"), "x\n")
			r.dropLane(id)
			expect("changed lane", 5)

			p.fixed.Store(true)
			pass(previewRetryMax)
			ticksAway(t, r)

			if !slices.Contains(f.ran, "designer") || len(r.previewDelays) != 0 {
				t.Fatalf("ran %v, delays %v; want the step started and no delay", f.ran, r.previewDelays)
			}
		})
	}
}

func TestDesignStepEndPathsEndPreview(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		end  func(ctx context.Context, r *Runner, i *tracker.Item) error
		want []string
	}{
		{"failed launch", func(ctx context.Context, r *Runner, i *tracker.Item) error {
			return r.start(ctx, i, &flow.Decision{Step: tracker.StepDesign, Role: tracker.RoleDesigner})
		}, []string{"true"}},
		{"failed rerun", func(ctx context.Context, r *Runner, i *tracker.Item) error {
			st, err := r.t.StartStep(ctx, i.ID, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{Model: "m"})
			if err != nil {
				return err
			}

			return r.Rerun(ctx, &st, "after a patrol restart", r.settleHooks())
		}, []string{"false", "true"}},
		{"new attempt", func(ctx context.Context, r *Runner, i *tracker.Item) error {
			st, err := r.t.StartStep(ctx, i.ID, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{Model: "m"})
			if err != nil {
				return err
			}

			st.Attempt = i.Attempt - 1
			if !r.Stale(ctx, &st, r.settleHooks()) {
				return tracker.ErrInvalid
			}

			return errNoAnswer
		}, []string{"true"}},
	} {
		r, f, _ := newRunner(t)
		ctx := t.Context()
		f.detachErr = errNoAnswer

		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
		noErr(t, err)

		for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
			noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}))
		}

		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		var got []string

		stub(r).preview = func(context.Context, string, bool) (string, error) { return "", nil }
		stub(r).endPreview = func(_ context.Context, _ string, last bool) { got = append(got, strconv.FormatBool(last)) }

		if err := tc.end(ctx, r, &i); !errors.Is(err, errNoAnswer) {
			t.Errorf("%s: err %v", tc.name, err)
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: EndPreview last %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestEndPreviewLastOnly(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	steps := make([]tracker.Step, 0, 2)

	for _, title := range []string{"a", "b"} {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
			if err = r.t.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}); err != nil {
				t.Fatal(err)
			}
		}

		st, err := r.t.StartStep(ctx, id, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{Model: "m"})
		if err != nil {
			t.Fatal(err)
		}

		steps = append(steps, st)
	}

	var got []string

	stub(r).endPreview = func(_ context.Context, lane string, last bool) { got = append(got, lane+" "+strconv.FormatBool(last)) }

	for k := range steps {
		_, err := r.t.EndStep(ctx, steps[k].ID, &tracker.End{Result: tracker.ResClean})
		if err != nil {
			t.Fatal(err)
		}

		r.stopPreview(ctx, &steps[k])
	}

	// A build before another issue's design step sweeps main's page, so main's stays up until it ends.
	r.building[99] = &previewRun{step: tracker.StepDesign}
	r.stopPreview(ctx, &steps[1])
	delete(r.building, 99)

	// So do a mockup's build and served pages waiting for their step.
	r.building[99] = &previewRun{step: tracker.StepMockup}
	r.stopPreview(ctx, &steps[1])
	delete(r.building, 99)

	r.served[99] = servedPreview{step: tracker.StepDesign}
	r.stopPreview(ctx, &steps[1])
	delete(r.served, 99)

	kept := Lane(steps[1].Item) + " false"

	want := []string{Lane(steps[0].Item) + " false", Lane(steps[1].Item) + " true", kept, kept, kept}
	if !slices.Equal(got, want) {
		t.Fatalf("EndPreview calls %q, want %q", got, want)
	}
}

func TestStopPreviewRemovesDump(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	for i, tc := range []struct {
		name    string
		step    string
		preview bool
		want    bool
	}{
		{"design", tracker.StepDesign, true, false},
		{"mockup", tracker.StepMockup, true, false},
		{"no callback", tracker.StepDesign, false, false},
		{"code", tracker.StepCode, true, true},
	} {
		st := &tracker.Step{ID: int64(i) + 100, Item: 1, Step: tc.step, Role: tracker.RoleDesigner}

		dir := r.runDir(st)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		dump, shot := filepath.Join(dir, "dump.json"), filepath.Join(dir, "shot.png")
		lane := filepath.Join(r.dumpDir(st.Item), "dump.json")
		noErr(t, os.MkdirAll(filepath.Dir(lane), 0o755))

		for _, f := range []string{dump, shot, lane} {
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		stub(r).endPreview = nil
		if tc.preview {
			stub(r).endPreview = func(context.Context, string, bool) {}
		}

		r.stopPreview(ctx, st)

		if _, err := os.Stat(dump); (err == nil) != tc.want {
			t.Errorf("%s: dump kept %v, want %v", tc.name, err == nil, tc.want)
		}

		if _, err := os.Stat(lane); (err == nil) != tc.want {
			t.Errorf("%s: lane dump kept %v, want %v", tc.name, err == nil, tc.want)
		}

		if _, err := os.Stat(shot); err != nil {
			t.Errorf("%s: shot gone: %v", tc.name, err)
		}
	}
}
