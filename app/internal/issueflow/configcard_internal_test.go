package issueflow

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proposal"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func (s *stubs) AcceptsConfig(ctx context.Context, issue int64, worktree string) (file string, accepted bool, err error) {
	if s.acceptsConfig == nil {
		return "", false, nil
	}

	return s.acceptsConfig(ctx, issue, worktree)
}

// configLane is an accepted lane whose coder proposed config.yml and whose build answers what accepts holds.
func configLane(t *testing.T, accepts *atomic.Bool) (r *Runner, root string, id, pid int64) {
	t.Helper()

	r, f, root := newRunner(t)
	declineChildren(f)

	put(t, filepath.Join(root, proposal.ConfigFile), "a: 1\n")

	stub(r).acceptsConfig = func(context.Context, int64, string) (string, bool, error) {
		_, now, err := proposal.Current(root, proposal.ConfigFile)

		return now, accepts.Load(), err
	}

	id = passedLane(t, r, &phoneRounds{}, judgedFile, "one\n")

	p, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: id, Author: "item:1:coder:1", Target: proposal.Plain,
		Root: root, Path: proposal.ConfigFile, Why: "key", Data: []byte("a: 1\nb: 2\n")})
	noErr(t, err)

	noErr(t, r.t.SetDeputyLevel(t.Context(), 2))

	return r, root, id, p.ID
}

func landAsked(t *testing.T, r *Runner, id int64, n int) tracker.Ask {
	t.Helper()

	var asks []tracker.Ask

	testkit.Eventually(t, "the Land question", func() bool {
		ticks(t, r, 1)
		asks = asksOf(t, r, id)

		return len(asks) >= n
	})

	return asks[n-1]
}

func TestConfigCardLeavesTheLandToTheDeputy(t *testing.T) {
	t.Parallel()

	var accepts atomic.Bool

	accepts.Store(true)

	r, root, id, pid := configLane(t, &accepts)
	ask := landAsked(t, r, id, 1)

	mustContain(t, "the Land question", ask.Question, engine.TextConfigCard)

	head := git(t, root, "rev-parse", "main")
	noErr(t, r.AnswerDeputy(hostCtx(t, r), ask.ID, "Land", "", deputyPassed(t, r, id, ask.ID)))

	testkit.Eventually(t, "the land", func() bool {
		ticks(t, r, 1)

		return stateOf(t, r, id) == tracker.StateDone
	})

	p, err := store(t, r).Get(t.Context(), pid)
	noErr(t, err)

	if !p.Card || git(t, root, "rev-parse", "main") == head || len(asksOf(t, r, id)) != 1 {
		t.Errorf("proposal %+v, asks %+v; want a values card and the land on the deputy's answer", p, asksOf(t, r, id))
	}
}

func TestRefusedConfigStaysWithTheLand(t *testing.T) {
	t.Parallel()

	for name, atAsk := range map[string]bool{"refused at the ask": false, "refused once the file changed": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var accepts atomic.Bool

			accepts.Store(atAsk)

			r, root, id, _ := configLane(t, &accepts)
			ask := landAsked(t, r, id, 1)

			if got := strings.Contains(ask.Question, engine.TextConfigCard); got != atAsk {
				t.Fatalf("the question names the card: %t, want %t:\n%s", got, atAsk, ask.Question)
			}

			if atAsk {
				accepts.Store(false)
				put(t, filepath.Join(root, proposal.ConfigFile), "a: 1\nold: 1\n")
			}

			var err error

			testkit.Eventually(t, "the config check", func() bool {
				err = r.AnswerDeputy(hostCtx(t, r), ask.ID, "Land", "", deputyPassed(t, r, id, ask.ID))

				return !errors.Is(err, ErrFlight)
			})

			if err == nil {
				t.Fatal("the deputy landed a config.yml the build needs")
			}

			i, gerr := r.t.Get(t.Context(), id)
			noErr(t, gerr)

			in := &flow.Input{Item: i, Tree: treeOf(t, r, id)}
			noErr(t, r.plainFiles(t.Context(), in))
			noErr(t, r.configCardOf(t.Context(), in))

			if len(in.Plain) != 1 || in.ConfigCard || in.ConfigPending {
				t.Errorf("input %+v, want config.yml among the land's files", in)
			}
		})
	}
}

func TestInterruptedConfigCheckStoresNothing(t *testing.T) {
	t.Parallel()

	var accepts atomic.Bool

	r, _, id, pid := configLane(t, &accepts)
	stub(r).acceptsConfig = func(context.Context, int64, string) (string, bool, error) {
		return "", false, context.DeadlineExceeded
	}

	if err := r.configCard(hostCtx(t, r), id, treeOf(t, r, id)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("config check: %v, want its error", err)
	}

	p, err := store(t, r).Get(t.Context(), pid)
	noErr(t, err)

	if p.Card || p.CheckTree != "" {
		t.Errorf("proposal %+v, want no stored check", p)
	}
}
