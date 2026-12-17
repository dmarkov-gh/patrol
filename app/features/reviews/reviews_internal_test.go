package reviews

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

var errBoom = errors.New("boom")

// fakeHost is the module's Host over a real database; it records the core calls in order.
type fakeHost struct {
	db         *sql.DB
	commandErr error

	calls []string
	ran   []string
}

func newHost(t *testing.T) (h *fakeHost, work string) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &fakeHost{db: db}, pp.Work
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}

func (h *fakeHost) CheckRegistry() *checks.Registry { return nil }

func (h *fakeHost) Ready(string) bool { return true }

func (h *fakeHost) Dismiss(string) {}

func (h *fakeHost) Push(...string) {}

func (h *fakeHost) RunNow(ids ...string) { h.ran = append(h.ran, ids...) }

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (h *fakeHost) Failf(context.Context, string, string, ...any) {}

func (h *fakeHost) Prune(_ context.Context, feature string) error {
	h.calls = append(h.calls, "Prune "+feature)

	return nil
}

func (h *fakeHost) Tracker() *tracker.Store { return tracker.New(h.db) }

func (h *fakeHost) RefreshReviews(context.Context) error { return h.command("RefreshReviews", "") }

func (h *fakeHost) ReviewCommand(_ context.Context, cmd, arg string) error {
	return h.command("ReviewCommand "+cmd, arg)
}

func (h *fakeHost) ReviewChat(_ context.Context, arg string) error {
	return h.command("ReviewChat", arg)
}

func (h *fakeHost) ShowReview(_ context.Context, arg string) error {
	return h.command("ShowReview", arg)
}

func (h *fakeHost) RetryReview(_ context.Context, arg string) error {
	return h.command("RetryReview", arg)
}

func (h *fakeHost) ReviewStep(_ context.Context, cmd, arg string) error {
	return h.command("ReviewStep "+cmd, arg)
}

func (h *fakeHost) SidebarReviews(context.Context) []sdk.SidebarRow { return nil }

func (h *fakeHost) command(name, arg string) error {
	h.calls = append(h.calls, name+" "+arg)

	return h.commandErr
}

func commandOf(t *testing.T, m *features.Module, name string) features.Command {
	t.Helper()

	i := slices.IndexFunc(m.Commands, func(x features.Command) bool { return x.Name == name })
	if i < 0 {
		t.Fatalf("no command %s", name)
	}

	return m.Commands[i]
}

func TestModuleBindsEveryRun(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, IssueKeep: time.Hour}).Module()
	jobs := make([]string, 0, len(m.Jobs))

	for _, j := range m.Jobs {
		jobs = append(jobs, j.ID)

		if j.Run == nil {
			t.Errorf("job %s has no run", j.ID)
		}
	}

	if want := []string{dispatch.JobReviewMRs, JobReviewPrune}; !slices.Equal(jobs, want) {
		t.Errorf("jobs %v, want %v", jobs, want)
	}

	for _, name := range []string{dispatch.CmdReviewPage, CmdChat, CmdTake, CmdRefresh, CmdConsole, CmdPick, CmdPost, CmdVerdict,
		CmdSeen, CmdRetry, CmdRuleAdd, CmdRuleEdit, CmdRuleDrop} {
		if c := commandOf(t, &m, name); c.Run == nil {
			t.Errorf("command %s has no run", name)
		}
	}

	if m.Sidebar == nil {
		t.Error("the module has no sidebar rows")
	}

	if c := commandOf(t, &m, CmdPost); c.Page {
		t.Errorf("review-post is a page command %+v, want none", c)
	}
}

func TestModuleDeclaresClassAndSections(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, IssueKeep: time.Hour}).Module()

	if len(m.Reclaim) != 1 || m.Reclaim[0].Class != classReviews || !m.Reclaim[0].Settled || m.Reclaim[0].Keep != time.Hour ||
		m.Reclaim[0].Held == nil || m.Reclaim[0].Drop == nil {
		t.Errorf("reclaim %+v, want the settled reviews class with its runs", m.Reclaim)
	}

	keys := make([]string, 0, len(m.Sections))
	for _, s := range m.Sections {
		keys = append(keys, s.Key)
	}

	if want := []string{"rules", "developers"}; !slices.Equal(keys, want) {
		t.Errorf("sections %v, want %v", keys, want)
	}
}

func TestJobsReachTheHost(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, Config{}).Module()

	for _, j := range m.Jobs {
		if err := j.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if want := []string{"RefreshReviews ", "Prune " + Name}; !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

func TestCommandsReachTheHost(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, arg, call string
		ran             []string
	}{
		{dispatch.CmdReviewPage, "ab", "ShowReview ab", nil},
		{CmdChat, "7", "ReviewChat 7", nil},
		{CmdTake, "7", "ReviewCommand review-take 7", nil},
		{CmdTake, "7 -- look at the lock", "ReviewCommand review-take 7 -- look at the lock", nil},
		{CmdRuleAdd, "comment a b", "ReviewCommand rule-add comment a b", nil},
		{CmdRuleEdit, "3 comment a b", "ReviewCommand rule-edit 3 comment a b", nil},
		{CmdRetry, "7 post", "RetryReview 7 post", []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock, dispatch.JobItemSteps}},
		{CmdStop, "7 -- hung", "ReviewStep review-stop 7 -- hung", []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock, dispatch.JobItemSteps}},
		{CmdReset, "7", "ReviewStep review-reset 7", []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock, dispatch.JobItemSteps}},
	} {
		for _, failing := range []bool{false, true} {
			h, _ := newHost(t)
			if failing {
				h.commandErr = errBoom
			}

			m := New(h, Config{}).Module()

			quit, err := commandOf(t, &m, c.name).Run(t.Context(), c.arg)
			if quit || errors.Is(err, errBoom) != failing || (err != nil) != failing {
				t.Errorf("%s (failing %t): quit %t, err %v", c.name, failing, quit, err)
			}

			if !slices.Equal(h.calls, []string{c.call}) || !slices.Equal(h.ran, c.ran) {
				t.Errorf("%s (failing %t): calls %v, ran %v; want %q and %v", c.name, failing, h.calls, h.ran, c.call, c.ran)
			}
		}
	}
}
