package autorebase

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/sdk"
	"patrol/sdk/page"
)

type mark struct {
	value string
	at    time.Time
}

// fakeHost is a host whose forge refuses to rebase the MRs of refuse; it holds goroutines until drained.
type fakeHost struct {
	board   *page.Keeper
	marks   map[string]mark
	broken  error
	refuse  map[string]bool
	asked   []string
	pending []func()
}

func (h *fakeHost) Board() *page.Keeper { return h.board }

func (h *fakeHost) NoRebase(repo string) (bool, error) { return repo == "svc/off", h.broken }

func (h *fakeHost) Mark(_ context.Context, name string) (string, error) {
	return h.marks[name].value, nil
}

func (h *fakeHost) MarkTime(_ context.Context, name string) (time.Time, bool, error) {
	m, ok := h.marks[name]

	return m.at, ok, nil
}

func (h *fakeHost) SetMark(_ context.Context, name, value string) error {
	h.marks[name] = mark{value, time.Now()}

	return nil
}

// FreshMR is what the forge knows of these MRs and the board does not yet.
func (h *fakeHost) FreshMR(_ context.Context, url string) (mr page.MR, why string, err error) {
	mr = page.MR{URL: url}

	switch url {
	case mrURL("12"):
		mr.Draft = true
	case mrURL("13"):
		running := "running"
		mr.Pipeline = &running
	case mrURL("14"):
		why = "nothing to rebase"
	}

	return mr, why, nil
}

func (h *fakeHost) RebaseMR(ctx context.Context, url string) (refused bool) {
	if ctx.Err() != nil {
		return false
	}

	iid := filepath.Base(url)
	h.asked = append(h.asked, iid)

	return h.refuse[iid]
}

func (h *fakeHost) GoDrained(_ context.Context, cmd, _ string, fn func()) {
	if cmd == sdk.CmdRebase {
		h.pending = append(h.pending, fn)
	}
}

// rebased drains the goroutines and returns the MRs asked to rebase since the last call, sorted.
func (h *fakeHost) rebased() []string {
	for _, fn := range h.pending {
		fn()
	}

	out := slices.Sorted(slices.Values(h.asked))
	h.asked, h.pending = nil, nil

	return out
}

func mrURL(iid string) string { return "https://gl.test/g/x/-/merge_requests/" + iid }

// trackerStore has a task DEMO-1 with a part an agent works on (MR 7) and one with a pending rebase (MR 8), and a
// stopped task DEMO-2.
func trackerStore(t *testing.T) Config {
	t.Helper()

	dir, ctx := t.TempDir(), t.Context()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"),
		DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	exec := func(query string, args ...any) {
		if _, err = db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec(`INSERT INTO task (key) VALUES ('DEMO-1')`)

	items := tracker.New(db)
	part := func(name string) tracker.PartSpec {
		return tracker.PartSpec{Name: name, Repo: "svc/api", Branch: "DEMO-1-" + name, Title: "Add " + name,
			Items: []string{"x"}, DoneWhen: []string{"y"}, Size: tracker.SizeM}
	}

	ids, err := items.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{part("api"), part("web")})
	if err != nil {
		t.Fatal(err)
	}

	for i, iid := range []string{"7", "8"} {
		if err = items.SetMR(ctx, ids[i], "user", mrURL(iid)); err != nil {
			t.Fatal(err)
		}
	}

	if err = items.SetState(ctx, ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	if _, err = items.StartStep(ctx, ids[0], tracker.StepCode, tracker.RoleCoder, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	exec(`INSERT INTO worktree_rebase (repo, branch) VALUES ('svc/api', 'DEMO-1-web')`)
	exec(`INSERT INTO task (key, run) VALUES ('DEMO-2', ?)`, tracker.RunStop)

	return Config{Tracker: items, Tasks: tasks.New(pp, db, nil, nil, nil), Every: time.Hour}
}

func TestAutoRebase(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		h := &fakeHost{board: dashboard.NewKeeper("", nil, nil), marks: map[string]mark{}, refuse: map[string]bool{"9": true}}
		a := New(h, trackerStore(t))

		running := "running"
		mr := func(iid string, change func(*page.MR)) page.MR {
			m := page.MR{URL: mrURL(iid), Key: "DEMO-1", Repo: "svc/api", Rebase: true, SHA: "a1"}
			if change != nil {
				change(&m)
			}

			return m
		}
		publish := func(head string) {
			mrs := []page.MR{
				mr("1", func(m *page.MR) { m.Approvals = 1 }),
				mr("2", func(m *page.MR) { m.Draft = true }),
				mr("3", func(m *page.MR) { m.Pipeline = &running }),
				mr("4", func(m *page.MR) { m.Rebase = false }),
				mr("5", func(m *page.MR) { m.Key = "" }),
				mr("6", func(m *page.MR) { m.Repo = "svc/off" }),
				mr("7", nil),
				mr("8", nil),
				mr("9", func(m *page.MR) { m.SHA = head }),
				mr("10", func(m *page.MR) { m.Key = "DEMO-2" }),
				mr("11", func(m *page.MR) { m.Repo = "" }),
				mr("12", nil),
				mr("13", nil),
				mr("14", nil),
			}

			h.board.Update(func(b *page.Board) { b.MRs = mrs })
		}
		run := func(step string, want ...string) {
			t.Helper()

			// The job's ctx ends before its rebases run.
			ctx, cancel := context.WithCancel(t.Context())
			err := a.Module().Jobs[0].Run(ctx)

			cancel()

			if got := h.rebased(); !slices.Equal(got, want) || !errors.Is(err, h.broken) {
				t.Errorf("%s: rebased %v (%v), want %v", step, got, err, want)
			}
		}

		publish("a1")

		h.broken = errors.New("broken entries file")

		run("broken entries file")

		h.broken = nil

		run("first sight")
		time.Sleep(time.Hour)
		run("a period later", "1", "9")
		run("within the period")
		time.Sleep(time.Hour)
		run("refused head", "1")

		// The name is in the database of a running patrol.
		if got := h.marks["auto-rebase:"+mrURL("9")]; got.value != "a1" || time.Since(got.at) > time.Minute {
			t.Errorf("refused head mark %+v, want a1 as of now", got)
		}

		time.Sleep(time.Hour)
		publish("b1")
		run("new head", "1", "9")
	})
}
