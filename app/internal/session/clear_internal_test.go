package session

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func clearFixture(t *testing.T) (*fake, *[]string, *sync.Mutex, ClearLoop) {
	t.Helper()

	f := newFake(t)

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Clear: "clearing"}, true, false)

	if err := f.m.Set(t.Context(), "KEY", map[string]any{"clear": "clearing", "idle_at": 100}); err != nil {
		t.Fatal(err)
	}

	var (
		mu    sync.Mutex
		typed []string
	)

	l := ClearLoop{
		Pause: time.Millisecond, Settle: time.Millisecond, Poll: 5 * time.Millisecond, Timeout: time.Second,
		Then: "/task-start KEY",
		Type: func(_ context.Context, text string) error {
			mu.Lock()
			defer mu.Unlock()

			typed = append(typed, text)

			return nil
		},
	}

	return f, &typed, &mu, l
}

func waitTyped(t *testing.T, typed *[]string, mu *sync.Mutex, n int) {
	t.Helper()

	for range 200 {
		mu.Lock()
		got := len(*typed)
		mu.Unlock()

		if got >= n {
			return
		}

		time.Sleep(5 * time.Millisecond)
	}

	t.Fatalf("typed %v, want %d", *typed, n)
}

func TestClearRetypes(t *testing.T) {
	t.Parallel()
	f, typed, mu, l := clearFixture(t)
	ctx := t.Context()

	done := make(chan bool)

	go func() {
		ok, err := f.m.Clear(ctx, "KEY", l)
		if err != nil {
			t.Error(err)
		}

		done <- ok
	}()

	waitTyped(t, typed, mu, 1)

	if err := f.m.Set(ctx, "KEY", map[string]any{"idle_at": 200}); err != nil {
		t.Fatal(err)
	}

	waitTyped(t, typed, mu, 2)

	if err := f.m.Set(ctx, "KEY", map[string]any{"clear": ""}); err != nil {
		t.Fatal(err)
	}

	if !<-done {
		t.Error("not cleared")
	}

	mu.Lock()
	defer mu.Unlock()

	if got := *typed; len(got) != 3 || got[0] != "/clear" || got[1] != "/clear" || got[2] != "/task-start KEY" {
		t.Errorf("typed %v", got)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "" {
		t.Errorf("clear %q", s.Clear)
	}
}

func TestClearTimesOut(t *testing.T) {
	t.Parallel()
	f, typed, _, l := clearFixture(t)
	ctx := t.Context()
	l.Timeout = 50 * time.Millisecond

	ok, err := f.m.Clear(ctx, "KEY", l)
	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}

	if len(*typed) != 1 || (*typed)[0] != "/clear" {
		t.Errorf("typed %v", *typed)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "ready" {
		t.Errorf("clear %q", s.Clear)
	}
}

func TestRearmKeepsCleared(t *testing.T) {
	t.Parallel()
	f, _, _, _ := clearFixture(t) //nolint:dogsled // the test needs only the fake
	ctx := t.Context()

	if err := f.m.Set(ctx, "KEY", map[string]any{"clear": ""}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Rearm(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "" {
		t.Errorf("clear %q", s.Clear)
	}
}

func TestClearStopsOnWind(t *testing.T) {
	t.Parallel()
	f, typed, _, l := clearFixture(t)
	ctx := t.Context()

	if err := f.m.Set(ctx, "KEY", map[string]any{"wind": "held", "clear": ""}); err != nil {
		t.Fatal(err)
	}

	ok, err := f.m.Clear(ctx, "KEY", l)
	if err != nil || ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}

	if len(*typed) != 0 {
		t.Errorf("typed %v", *typed)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "" {
		t.Errorf("clear %q", s.Clear)
	}
}

// counted replaces the clear process with a counter of the starts.
func counted(f *fake) *atomic.Int32 {
	var n atomic.Int32

	f.m.SetClearStarter(func(string) error {
		n.Add(1)

		return nil
	})

	return &n
}

func TestRequestClearIdleRunsNow(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()
	n := counted(f)

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	now, err := f.m.RequestClear(ctx, "KEY")
	if err != nil || !now {
		t.Fatalf("now %v, err %v", now, err)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "clearing" || n.Load() != 1 {
		t.Errorf("clear %q after %d starts", s.Clear, n.Load())
	}
}

func TestRequestClearBusyWaits(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()
	n := counted(f)

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, true)

	now, err := f.m.RequestClear(ctx, "KEY")
	if err != nil || now {
		t.Fatalf("now %v, err %v", now, err)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "ready" || n.Load() != 0 {
		t.Errorf("clear %q after %d starts", s.Clear, n.Load())
	}
}

func TestRequestClearTwiceStartsOnce(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()
	n := counted(f)

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	for range 2 {
		now, err := f.m.RequestClear(ctx, "KEY")
		if err != nil || !now {
			t.Fatalf("now %v, err %v", now, err)
		}
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "clearing" || n.Load() != 1 {
		t.Errorf("clear %q after %d starts", s.Clear, n.Load())
	}
}

func TestRequestClearRearmsWhenStartFails(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.m.SetClearStarter(func(string) error { return errors.New("no fork") })
	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if _, err := f.m.RequestClear(ctx, "KEY"); err == nil {
		t.Fatal("want the start error")
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.Clear != "ready" {
		t.Errorf("clear %q", s.Clear)
	}
}

func TestClaimClearRunsOnce(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Clear: "ready"}, true, false)

	var (
		wg   sync.WaitGroup
		won  atomic.Int32
		race = func(idleOnly bool) {
			defer wg.Done()

			ok, err := f.m.ClaimClear(ctx, "KEY", idleOnly)
			if err != nil {
				t.Error(err)
			}

			if ok {
				won.Add(1)
			}
		}
	)

	wg.Add(2)

	go race(false)
	go race(true)

	wg.Wait()

	if won.Load() != 1 {
		t.Errorf("%d claims won, want 1", won.Load())
	}
}

func TestClaimClearSkipsWindingAndBusy(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "WIND", Kind: KindPlanner, Task: "WIND", Clear: "ready", Wind: WindHeld}, true, false)
	f.put(t, Session{Name: "BUSY", Kind: KindPlanner, Task: "BUSY", Clear: "ready"}, true, true)

	for _, c := range []struct {
		name     string
		idleOnly bool
	}{{"WIND", false}, {"WIND", true}, {"BUSY", true}} {
		if ok, err := f.m.ClaimClear(ctx, c.name, c.idleOnly); err != nil || ok {
			t.Errorf("%s idleOnly %v: ok %v, err %v", c.name, c.idleOnly, ok, err)
		}
	}

	if ok, err := f.m.ClaimClear(ctx, "BUSY", false); err != nil || !ok {
		t.Errorf("busy at its turn end: ok %v, err %v", ok, err)
	}
}
