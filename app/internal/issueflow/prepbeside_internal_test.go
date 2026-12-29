package issueflow

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// besideIssue files an issue whose coder edits file, its review and design clean; build answers each preview build by
// its number, which the served page names.
func besideIssue(t *testing.T, file string, build func(ctx context.Context, r *Runner, id, n int64) error) (
	r *Runner, f *fakeSessions, id int64, builds *atomic.Int64,
) {
	t.Helper()

	r, f, _ = newRunner(t)
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }
	builds = &atomic.Int64{}

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed(file))

	var seen []contract.PageCheck
	if tracker.DesignPath(file) {
		seen = walked()
	}

	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		return answer{Subject: "Fix the view", Report: "done", Result: tracker.ResDone, PageChecks: seen},
			func() { put(t, filepath.Join(r.Worktree(id), filepath.FromSlash(file)), "export {}\n") }
	}
	review, design := cleanReview(contract.ModeIssue), cleanReview(contract.ModeDesign)
	design.PageChecks = seen
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &review)
	f.answers[tracker.RoleDesigner] = ans(contract.VerdictApprove, &design)

	stub(r).buildPreview = func(ctx context.Context, _ string) error { return build(ctx, r, id, builds.Add(1)) }
	stub(r).preview = func(context.Context, string, bool) (string, error) {
		return fmt.Sprintf("page-of-build=%d\n", builds.Load()), nil
	}
	stub(r).endPreview = func(context.Context, string, bool) {}
	stub(r).sweep = func(context.Context, string) (Sweep, error) { return foundSweep, nil }

	return r, f, id, builds
}

func TestPrepBesideReview(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	r, f, id, builds := besideIssue(t, "ui/src/a.tsx", func(context.Context, *Runner, int64, int64) error {
		<-release

		return nil
	})

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	tickUntil(t, r, func() bool { return r.PreviewBuilds()[id] == tracker.StepDesign })

	reviewed := slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool {
		return s.Step == tracker.StepReview && s.Result == tracker.ResClean
	})

	r.mu.Lock()
	early := slices.Contains(f.ran, tracker.RoleDesigner)
	r.mu.Unlock()

	if !reviewed || early || builds.Load() != 1 {
		t.Fatalf("review clean %v, designer ran %v, %d builds while the build runs; want the verdict in, no designer, one build",
			reviewed, early, builds.Load())
	}

	free()
	tickUntil(t, r, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return slices.Contains(f.ran, tracker.RoleDesigner)
	})
	r.flights.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()

	if p := f.prompts[tracker.RoleDesigner][0]; builds.Load() != 1 || !strings.Contains(p, "page-of-build=1\n") ||
		!strings.Contains(p, sweepPrompt(&foundSweep, nil)) {
		t.Fatalf("%d builds, design prompt %q; want the pages and the sweep of the one build", builds.Load(), p)
	}
}

// shouldReview is a review round with one should.
func shouldReview() *tracker.Output {
	found := cleanReview(contract.ModeIssue)
	found.OK = found.OK[1:]
	found.Findings = []contract.Finding{{Check: contract.Checks(contract.ModeIssue)[0], Severity: contract.SeverityShould,
		Path: "ui/src/a.tsx", Line: 1, Text: "wrong", Fix: "right", Confidence: 100, Verified: true}}

	return &found
}

// A page that fails to build, beside the review and at the design step, sends the review's findings to code alone.
func TestReviewFindingsPageFailed(t *testing.T) {
	t.Parallel()

	r, f, id, builds := besideIssue(t, "ui/src/a.tsx", func(context.Context, *Runner, int64, int64) error { return errNoAnswer })
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictNeedWork, shouldReview())

	codes := func() int {
		n := 0

		for _, s := range allSteps(t, r, id) {
			if s.Step == tracker.StepCode && s.Ended != 0 {
				n++
			}
		}

		return n
	}

	for range 20 {
		ticks(t, r, 1)

		if codes() > 1 {
			break
		}
	}

	if codes() != 2 || builds.Load() != 2 || slices.Contains(f.ran, tracker.RoleDesigner) {
		t.Fatalf("%d code steps after %d builds, ran %v; want a second code step after two builds, no designer",
			codes(), builds.Load(), f.ran)
	}
}

// besideSentBack has a retry of code follow the review while its preparation runs.
func besideSentBack(t *testing.T) {
	t.Helper()

	var canceled atomic.Bool

	r, f, id, _ := besideIssue(t, "ui/src/a.tsx", func(ctx context.Context, _ *Runner, _, n int64) error {
		if n > 1 {
			return nil
		}

		<-ctx.Done()
		canceled.Store(true)

		return context.Cause(ctx)
	})
	t.Cleanup(r.flights.Wait)

	review := ans(contract.VerdictNeedWork, shouldReview())
	f.answers[tracker.RoleReviewer] = func(st string) (answer, func()) {
		a, _ := review(st)

		return a, func() {
			noErr(t, r.t.Retry(context.WithoutCancel(t.Context()), id, tracker.RoleSteward, tracker.StepCode, "", 0))
		}
	}

	code, rounds := f.answers[tracker.RoleCoder], 0
	cutFirst := false
	f.answers[tracker.RoleCoder] = func(st string) (answer, func()) {
		rounds++
		if rounds == 2 {
			r.toldMu.Lock()
			_, built := r.prebuilt[id]
			_, served := r.served[id]
			_, swept := r.sweeps[id]
			cutFirst = canceled.Load() && r.building[id] == nil && !built && !served && !swept
			r.toldMu.Unlock()
		}

		return code(st)
	}

	tickUntil(t, r, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return rounds >= 2
	})

	r.mu.Lock()
	defer r.mu.Unlock()

	if !cutFirst {
		t.Fatal("the second code round started with the preparation of the first one's tree running or stored")
	}
}

func TestPrepBesideReviewCut(t *testing.T) {
	t.Parallel()

	t.Run("sent back to code", func(t *testing.T) {
		t.Parallel()
		besideSentBack(t)
	})

	for _, tc := range []struct {
		name, file string
		build      func(ctx context.Context, r *Runner, id, n int64) error
		builds     int64
		design     bool
	}{
		{name: "no design", file: "app/a.txt.go", build: func(context.Context, *Runner, int64, int64) error { return nil }},
		{name: "another tree", file: "ui/src/a.tsx", builds: 2, design: true,
			build: func(_ context.Context, r *Runner, id, n int64) error {
				if n > 1 {
					return nil
				}

				return os.WriteFile(filepath.Join(r.Worktree(id), "changed.txt"), []byte("x\n"), 0o600)
			}},
		{name: "failed", file: "ui/src/a.tsx", builds: 2, design: true,
			build: func(_ context.Context, _ *Runner, _, n int64) error {
				if n > 1 {
					return nil
				}

				return errNoAnswer
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, f, id, builds := besideIssue(t, tc.file, tc.build)

			for range 14 {
				ticks(t, r, 1)

				if slices.Contains(f.ran, tracker.RoleDesigner) {
					break
				}
			}

			prompts := f.prompts[tracker.RoleDesigner]
			if !slices.Contains(f.ran, tracker.RoleReviewer) || builds.Load() != tc.builds || len(prompts) > 0 != tc.design {
				t.Fatalf("ran %v with %d builds; want the review, %d builds, design %v", f.ran, builds.Load(), tc.builds, tc.design)
			}

			if tc.design && !strings.Contains(prompts[0], "page-of-build=2\n") {
				t.Errorf("design prompt %q, want the second build's page", prompts[0])
			}

			if got := problems(t, r, id); len(got) != 0 {
				t.Errorf("problems %q, want none", got)
			}
		})
	}
}
