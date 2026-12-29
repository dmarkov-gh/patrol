package issueflow

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/journal"
	"patrol/internal/queue"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// fakeLive are the live pages of the stubs' lanes: they outlive a runner, as the real ones do.
type fakeLive struct {
	mu     sync.Mutex
	up     map[string]bool
	starts int
	fail   error
}

const fakeLiveURL = "http://[::1]:1/patrol/"

func (f *fakeLive) set(lane string, up bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.up == nil {
		f.up = map[string]bool{}
	}

	f.up[lane] = up
}

func (s *stubs) StartLive(_ context.Context, lane string) (string, error) {
	s.live.mu.Lock()
	s.live.starts++
	err := s.live.fail
	s.live.mu.Unlock()

	if err != nil {
		return "", err
	}

	s.live.set(lane, true)

	return fakeLiveURL, nil
}

func (s *stubs) StopLive(_ context.Context, lane string) error {
	if s.live != nil {
		s.live.set(lane, false)
	}

	return nil
}

func (s *stubs) LivePage(lane string) string {
	if s.live == nil {
		return ""
	}

	s.live.mu.Lock()
	defer s.live.mu.Unlock()

	if !s.live.up[lane] {
		return ""
	}

	return fakeLiveURL
}

func (s *stubs) LiveAddress(string) (string, error) {
	if s.live == nil {
		return "", nil
	}

	return fakeLiveURL, nil
}

func (*stubs) EndPreview(context.Context, string) error { return nil }

// liveIssue is an issue in work with a worktree whose groom fixes path.
func liveIssue(t *testing.T, r *Runner, path string) int64 {
	t.Helper()

	id := fileBug(t, r, path)
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groomed(path).Groom))
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	put(t, filepath.Join(r.Worktree(id), ".git"), "")

	return id
}

func runStep(t *testing.T, r *Runner, id int64, step string) (end func()) {
	t.Helper()

	st, err := r.t.StartStep(t.Context(), id, step, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	return func() {
		t.Helper()

		_, err := r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Draw a row"}})
		noErr(t, err)
	}
}

// livePass runs the pass until it starts and stops no more, and returns the issues whose page is up.
func livePass(t *testing.T, r *Runner) []int64 {
	t.Helper()

	idle := func() bool {
		r.toldMu.Lock()
		defer r.toldMu.Unlock()

		return len(r.live.moving) == 0
	}

	for range 3 {
		list, err := r.t.List(t.Context(), openItems())
		noErr(t, err)

		r.mu.Lock()
		r.keepLivePages(t.Context(), list)
		r.mu.Unlock()
		testkit.Eventually(t, "the live pages settle", idle)
	}

	var up []int64

	for id, p := range r.LivePages() {
		if (p.State == tracker.LiveUp) != (stub(r).LivePage(Lane(id)) != "") {
			t.Errorf("#%d shows %+v, up %q", id, p, stub(r).LivePage(Lane(id)))
		}

		if p.State == tracker.LiveUp {
			up = append(up, id)
		}
	}

	slices.Sort(up)

	return up
}

func wantUp(t *testing.T, r *Runner, when string, want ...int64) {
	t.Helper()

	if got := livePass(t, r); !slices.Equal(got, want) {
		t.Errorf("%s: live pages of %v, want %v", when, got, want)
	}
}

// liveClock sets r's clock, moved by the returned func.
func liveClock(r *Runner) (pass func(time.Duration)) {
	now := time.Now()
	r.Clock = func() time.Time { return now }
	r.t.SetClock(r.Clock)

	return func(d time.Duration) { now = now.Add(d) }
}

func liveStates(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	events, err := journal.List(t.Context(), db, &journal.Query{Item: id, Kinds: []string{tracker.EventLivePage}})
	noErr(t, err)

	states := make([]string, 0, len(events))

	for k := range events {
		var p tracker.LivePage
		noErr(t, json.Unmarshal(events[k].Payload, &p))
		states = append(states, p.State)
	}

	return states
}

func TestLivePagesFollowTheIssue(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	live, sketching := &fakeLive{}, false
	st := stub(r)
	st.live, st.sketching = live, func(context.Context, int64) bool { return sketching }
	pass := liveClock(r)

	id, plain := liveIssue(t, r, "ui/src/a.tsx"), liveIssue(t, r, "app/a.go")

	runStep(t, r, plain, tracker.StepCode)
	wantUp(t, r, "before the code step")

	end := runStep(t, r, id, tracker.StepCode)
	wantUp(t, r, "in the first code step", id)
	end()
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{}))
	wantUp(t, r, "while it asks", id)

	for _, reason := range []string{tracker.WaitSlot, tracker.WaitDep, tracker.WaitUserAction} {
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: reason}))
		wantUp(t, r, "while it waits for "+reason, id)
	}

	live.set(Lane(id), false)
	noErr(t, r.OpenLivePage(ctx, id))
	live.set(Lane(id), true)

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	runStep(t, r, id, tracker.StepCode)()

	again := restub(r, r.sessions, &Config{}, nil)
	again.Clock = r.Clock
	wantUp(t, again, "in the next round after a reload", id)

	if live.starts != 1 {
		t.Errorf("%d starts, want the one page kept", live.starts)
	}

	live.set(Lane(id), false)
	wantUp(t, again, "right after it died")
	pass(previewRetryFirst)
	wantUp(t, again, "past the pause", id)

	sketching = true

	wantUp(t, again, "while a Sketch has it", id)

	sketching = false

	ui := filepath.Join(r.Worktree(id), "ui")
	put(t, filepath.Join(ui, "package.json"), "{}")

	stub(again).npmCI = func(_ context.Context, ui string) error {
		if stub(again).LivePage(Lane(id)) != "" {
			t.Error("the modules change under a live page")
		}

		put(t, filepath.Join(ui, "node_modules", ".bin", "vite"), "")

		return os.WriteFile(filepath.Join(ui, "node_modules", ".package-lock.json"), nil, 0o600)
	}

	noErr(t, again.laneModules(ctx, r.Worktree(id)))
	wantUp(t, again, "with its new modules", id)

	noErr(t, again.Close(ctx, id, "no longer wanted"))

	if live.up[Lane(id)] {
		t.Error("the page outlived its issue")
	}

	wantUp(t, again, "after the close")

	if _, ok := again.LivePages()[id]; ok {
		t.Error("a closed issue shows a live page")
	}

	want := []string{"up", "asked", "failed", "up", "down", "up", "down"}
	if got := liveStates(t, r, id); !slices.Equal(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
}

func TestLivePagesLimit(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	stub(r).live = &fakeLive{}
	pass := liveClock(r)

	ids := make([]int64, 3)
	for k := range ids {
		ids[k] = liveIssue(t, r, "ui/src/a.tsx")
		runStep(t, r, ids[k], tracker.StepCode)()
		pass(time.Minute)
	}

	wantUp(t, r, "two of three", ids[1], ids[2])

	if p := r.LivePages()[ids[0]]; p.State != tracker.LiveDown {
		t.Errorf("the page over the limit shows %+v", p)
	}

	noErr(t, r.OpenLivePage(ctx, ids[0]))
	wantUp(t, r, "after the press", ids[0], ids[2])

	runStep(t, r, ids[1], tracker.StepCode)
	runStep(t, r, ids[2], tracker.StepCode)

	again := restub(r, r.sessions, &Config{}, nil)
	again.Clock = r.Clock
	wantUp(t, again, "the press outranks running steps after a reload", ids[0], ids[2])

	limit := func(n int) {
		levels := queue.Default()
		levels.LivePages = n
		again.SetRunning(&engine.Running{Levels: levels})
	}

	limit(1)
	wantUp(t, again, "limit 1", ids[0])
	limit(3)
	wantUp(t, again, "limit 3", ids...)
	limit(0)
	wantUp(t, again, "limit 0")

	if n := len(again.LivePages()); n != 0 {
		t.Errorf("%d issues show a live page with the limit 0", n)
	}

	if err := again.OpenLivePage(ctx, ids[0]); !errors.Is(err, tracker.ErrState) {
		t.Errorf("a press with the limit 0: %v", err)
	}

	limit(1)

	if err := again.OpenLivePage(ctx, liveIssue(t, r, "app/a.go")); !errors.Is(err, tracker.ErrState) {
		t.Errorf("a press on an issue off the page: %v", err)
	}
}

func TestLivePageStartRetries(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	live := &fakeLive{fail: errors.New("vite is broken")}
	stub(r).live = live
	pass := liveClock(r)
	id := liveIssue(t, r, "ui/src/a.tsx")
	runStep(t, r, id, tracker.StepMockup)()

	want := func(when string, starts int) {
		t.Helper()
		wantUp(t, r, when)

		if p := r.LivePages()[id]; live.starts != starts || p.State != tracker.LiveFailed || !strings.Contains(p.Reason, "broken") {
			t.Errorf("%s: %d starts, shows %+v; want %d and the failure", when, live.starts, p, starts)
		}
	}

	want("the first failure", 1)
	pass(previewRetryFirst)
	want("the second", 2)
	pass(previewRetryFirst)
	want("half of the longer pause", 2)
	noErr(t, r.OpenLivePage(t.Context(), id))
	want("the user's press starts it at once", 3)

	live.fail = nil

	pass(previewRetryMax)
	wantUp(t, r, "once it is mended", id)

	if got, want := liveStates(t, r, id), []string{"failed", "failed", "asked", "failed", "up"}; !slices.Equal(got, want) {
		t.Errorf("recorded %q, want %q", got, want)
	}
}
