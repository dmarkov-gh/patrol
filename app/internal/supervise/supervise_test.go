package supervise_test

import (
	"bytes"
	"context"
	"errors"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"patrol/internal/supervise"
)

func TestNodeRunsAndWaits(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var n supervise.Node

		release := make(chan struct{})

		n.Go("one", supervise.Drain, func() { <-release })
		n.Go("two", supervise.Loop, func() {})

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if err := n.WaitCtx(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitCtx with a task running = %v, want context.Canceled", err)
		}

		close(release)
		n.Wait()

		if got := n.Running(); len(got) != 0 {
			t.Fatalf("Running after Wait = %+v", got)
		}

		var none *supervise.Node

		ran := make(chan struct{})

		none.Go("cli", supervise.Cut, func() { close(ran) })
		<-ran
	})
}

func TestGoLabelsTask(t *testing.T) {
	t.Parallel()

	var root supervise.Node

	release, started := make(chan struct{}), make(chan struct{}, 3)

	root.Child("labelloops").Go("events/play", supervise.Loop, func() {
		go func() {
			started <- struct{}{}

			<-release
		}()

		started <- struct{}{}

		<-release
	})
	root.Go("labeltop", supervise.Loop, func() {
		started <- struct{}{}

		<-release
	})

	for range 3 {
		<-started
	}

	var buf bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&buf, 1); err != nil {
		t.Fatal(err)
	}

	close(release)
	root.Wait()
	root.Child("labelloops").Wait()

	got := buf.String()
	if n := strings.Count(got, `"task":"labelloops/events/play"`); n < 2 {
		t.Errorf("goroutines labelled labelloops/events/play = %d, want the task and its child", n)
	}

	if !strings.Contains(got, `"task":"labeltop"`) {
		t.Errorf("goroutine profile lacks the label labeltop:\n%s", got)
	}
}

func TestNodeRunningListsSubtree(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var root, runner supervise.Node

		release := make(chan struct{})
		defer close(release)

		root.Adopt("runner", &runner)
		runner.Go("land #12", supervise.Drain, func() { <-release })
		root.Child("loops").Go("vitals", supervise.Loop, func() { <-release })
		root.Go("stop", supervise.Cut, func() { <-release })

		got := map[string]supervise.Class{}
		for _, task := range root.Running() {
			got[task.Name] = task.Class
		}

		want := map[string]supervise.Class{"runner/land #12": supervise.Drain, "loops/vitals": supervise.Loop, "stop": supervise.Cut}
		if len(got) != len(want) {
			t.Fatalf("Running = %v, want %v", got, want)
		}

		for name, class := range want {
			if c, ok := got[name]; !ok || c != class {
				t.Fatalf("Running = %v, want %v", got, want)
			}
		}
	})
}

func TestNodeDrainingSkipsCutAndLoop(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var root supervise.Node

		land, cut := make(chan struct{}), make(chan struct{})
		defer close(cut)

		flights := root.Child("runner")
		flights.Go("land #3", supervise.Drain, func() { <-land })
		flights.Go("warm main", supervise.Cut, func() { <-cut })
		root.Go("commands", supervise.Loop, func() { <-cut })

		names, changed := root.Draining()
		if !slices.Equal(names, []string{"runner/land #3"}) {
			t.Fatalf("Draining = %v, want the land only", names)
		}

		close(land)
		<-changed
		synctest.Wait()

		if names, _ = root.Draining(); len(names) != 0 {
			t.Fatalf("Draining after the land ended = %v", names)
		}
	})
}
