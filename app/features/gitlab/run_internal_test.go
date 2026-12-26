package gitlab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/forge"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/release"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/sdk"
	"patrol/sdk/page"
)

// parallelForge is all the releaser calls of the forge with no open MR.
type parallelForge struct{ forge.Forge }

func (parallelForge) Parallel() int { return 1 }

// fakeHost notes the calls of the MR run in order.
type fakeHost struct {
	Host

	board    *page.Keeper
	releaser *release.Releaser
	out      *mrwatch.Output
	watchErr error
	tellErr  error
	calls    []string
}

func (h *fakeHost) Board() *page.Keeper { return h.board }

func (h *fakeHost) Releaser() *release.Releaser { return h.releaser }

func (h *fakeHost) WatchMRs(context.Context) (*mrwatch.Output, error) {
	h.note("watch")

	return h.out, h.watchErr
}

func (h *fakeHost) SetEvery(job string, _ time.Duration) { h.note("every", job) }

func (h *fakeHost) RunNow(ids ...string) { h.note(append([]string{"run"}, ids...)...) }

func (h *fakeHost) Through() []string { return nil }

func (h *fakeHost) NoPipelineEnd() func(context.Context, string, bool, time.Duration) bool {
	h.note("noPipelines")

	return func(_ context.Context, url string, optional bool, _ time.Duration) bool {
		h.note("end", url, map[bool]string{true: "optional", false: "required"}[optional])

		return true
	}
}

func (h *fakeHost) PurgeDone(context.Context) { h.note("purge") }

func (h *fakeHost) DispatchEvents(context.Context, *mrwatch.Output) error {
	h.note("dispatch")

	return h.tellErr
}

func (h *fakeHost) note(call ...string) { h.calls = append(h.calls, strings.Join(call, " ")) }

func module(t *testing.T, entries string) (*GitLab, *fakeHost) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"),
		DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "repositories.yaml")
	if err = os.WriteFile(file, []byte(entries), 0o600); err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{}, pp, db)
	tk := tasks.New(pp, db, nil, nil, cards)
	h := &fakeHost{board: dashboard.NewKeeper("", nil, nil),
		releaser: release.New(&release.Config{}, nil, nil, pp, cards, tk, nil, parallelForge{}, nil, nil)}

	return New(h, Config{Tasks: tk, PaintTimeout: time.Minute, EntriesFile: file}), h
}

// mrRun is the run the module binds to the mrs job.
func mrRun(t *testing.T, g *GitLab) func(context.Context) error {
	t.Helper()

	jobs := g.Module().Jobs
	for i := range jobs {
		if jobs[i].ID == sdk.JobMRFlows && jobs[i].Run != nil {
			return jobs[i].Run
		}
	}

	t.Fatal("no run of the mrs job")

	return nil
}

func TestMRRunOrderAndErrors(t *testing.T) {
	t.Parallel()

	errWatch, errTell := errors.New("one MR failed"), errors.New("tell failed")
	out := &mrwatch.Output{
		Tasks: []mrwatch.TaskOut{{Key: "T-1"}},
		All: []mrwatch.MR{
			{URL: "u/1", Repo: "grp/svc", State: mrwatch.StateOpened, Key: "T-1"},
			{URL: "u/2", State: mrwatch.StateMerged},
		},
	}

	t.Run("partial failure", func(t *testing.T) {
		t.Parallel()

		g, h := module(t, "grp/svc: {ci_optional: true}\n")
		h.out, h.watchErr = out, errWatch

		err := mrRun(t, g)(t.Context())
		if !errors.Is(err, errWatch) || errors.Is(err, sdk.ErrAnswered) {
			t.Errorf("err = %v, want the watch failure alone", err)
		}

		want := []string{"watch", "every mrs", "run releases", "noPipelines", "end u/1 optional", "purge", "dispatch"}
		if !slices.Equal(h.calls, want) {
			t.Errorf("calls %q, want %q", h.calls, want)
		}

		h.board.View(func(n *page.Board) {
			if len(n.Watch) != 1 || len(n.Problems) != 0 {
				t.Errorf("board tasks %+v, problems %+v: want the rest published", n.Watch, n.Problems)
			}
		})
	})

	t.Run("paint order", func(t *testing.T) {
		t.Parallel()

		g, h := module(t, "not entries")
		h.out = out

		if err := mrRun(t, g)(t.Context()); err != nil {
			t.Errorf("a paint failure failed the run: %v", err)
		}

		h.board.View(func(n *page.Board) {
			p := n.Problems["paint"]
			if p == nil {
				t.Fatal("no paint problem")
			}

			undraft, sync, last := strings.Index(p.Text, "undraftReady"), strings.Index(p.Text, "SyncStages"),
				strings.Index(p.Text, "noPipelines")
			if undraft < 0 || sync < undraft || last < sync {
				t.Errorf("paint steps out of order: %s", p.Text)
			}
		})
	})

	t.Run("deadline after an answer", func(t *testing.T) {
		t.Parallel()

		g, h := module(t, "")
		h.out, h.tellErr = out, errTell

		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()

		if err := mrRun(t, g)(ctx); !errors.Is(err, sdk.ErrAnswered) || !errors.Is(err, errTell) {
			t.Errorf("err = %v, want ErrAnswered with the dispatch failure", err)
		}
	})

	t.Run("no answer", func(t *testing.T) {
		t.Parallel()

		g, h := module(t, "")
		h.watchErr = errWatch

		if err := mrRun(t, g)(t.Context()); !errors.Is(err, errWatch) || !slices.Equal(h.calls, []string{"watch"}) {
			t.Errorf("err = %v after %q, want the watch failure and no further step", err, h.calls)
		}
	})
}

func TestMRsEvery(t *testing.T) {
	t.Parallel()

	g := New(nil, Config{Every: 5 * time.Minute, Busy: time.Minute, Quiet: 15 * time.Minute})

	tests := map[string]struct {
		out  mrwatch.Output
		want time.Duration
	}{
		"CI running": {mrwatch.Output{MRs: []mrwatch.MROut{{Draft: true, Pipeline: new("running")}}}, time.Minute},
		"events":     {mrwatch.Output{Tasks: []mrwatch.TaskOut{{Events: []string{"x"}}}, MRs: []mrwatch.MROut{{Draft: true}}}, time.Minute},
		"all drafts": {mrwatch.Output{MRs: []mrwatch.MROut{{Draft: true, Pipeline: new("success")}}}, 15 * time.Minute},
		"in review":  {mrwatch.Output{MRs: []mrwatch.MROut{{Draft: true}, {Pipeline: new("success")}}}, 5 * time.Minute},
	}

	for name, tt := range tests {
		if got := g.mrsEvery(&tt.out); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
	}
}

func TestNoPipelinesSelect(t *testing.T) {
	t.Parallel()

	base := mrwatch.MR{State: "opened", Key: "T-1", FullSHA: "a", PipelineSHA: "a", Pipeline: new("running")}

	nilPipe, stale, merged, keyless := base, base, base, base
	nilPipe.Pipeline, nilPipe.PipelineSHA = nil, ""
	stale.PipelineSHA = "old"
	merged.State, merged.Pipeline = "merged", nil
	keyless.Key, keyless.Pipeline = "", nil

	for name, tt := range map[string]struct {
		mr   mrwatch.MR
		want bool
	}{
		"current pipeline": {base, false},
		"nil pipeline":     {nilPipe, true},
		"stale pipeline":   {stale, true},
		"merged":           {merged, false},
		"no key":           {keyless, false},
	} {
		if got := noPipeline(&tt.mr); got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

// An open draft is undrafted once its pipeline passed on the head, or with no pipeline where the branch runs no CI.
func TestNeedsUndraft(t *testing.T) {
	t.Parallel()

	passed := func(m mrwatch.MR) mrwatch.MR {
		m.State, m.Draft, m.Pipeline, m.PipelineSHA, m.FullSHA = "opened", true, new("success"), "a", "a"

		return m
	}

	running, stale, ready := passed(mrwatch.MR{}), passed(mrwatch.MR{}), passed(mrwatch.MR{})
	running.Pipeline = new("running")
	stale.PipelineSHA = "old"
	ready.Draft = false

	noPipe, closed := passed(mrwatch.MR{}), passed(mrwatch.MR{})
	noPipe.Pipeline, noPipe.PipelineSHA = nil, ""
	closed.Pipeline, closed.State = nil, "closed"

	for name, tt := range map[string]struct {
		mr      mrwatch.MR
		runsCI  bool
		want    bool
		wantAsk bool
	}{
		"passed":              {mr: passed(mrwatch.MR{}), runsCI: true, want: true},
		"running":             {mr: running, runsCI: false},
		"old head":            {mr: stale, runsCI: false},
		"not draft":           {mr: ready, runsCI: false},
		"no pipeline, no CI":  {mr: noPipe, runsCI: false, want: true, wantAsk: true},
		"no pipeline, CI":     {mr: noPipe, runsCI: true, wantAsk: true},
		"closed, no pipeline": {mr: closed, runsCI: false},
	} {
		asked := false

		got := needsUndraft(&tt.mr, func() bool {
			asked = true

			return tt.runsCI
		})
		if got != tt.want || asked != tt.wantAsk {
			t.Errorf("%s: %v asked %v, want %v asked %v", name, got, asked, tt.want, tt.wantAsk)
		}
	}
}

func TestPaintStepsOwnBudget(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var later []error

		next := func(ctx context.Context) error {
			later = append(later, ctx.Err())

			return nil
		}
		parent, cancel := context.WithCancel(t.Context())
		cancel()

		err := paintSteps(parent, 100*time.Millisecond,
			paintStep{"slow", func(ctx context.Context) error {
				<-ctx.Done()

				return nil
			}},
			paintStep{"second", next},
			paintStep{"third", next},
		)

		if len(later) != 2 || errors.Join(later...) != nil {
			t.Fatalf("later steps ran on %v", later)
		}

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}

		for _, want := range []string{"slow: context deadline exceeded", "slow 100ms", "second 0ms", "third 0ms"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error lacks %q: %v", want, err)
			}
		}
	})
}
