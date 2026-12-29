package issues

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store"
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
	// held are the goroutines GoDrained and GoCut got, not yet run; readErrs the board reads as ReadFailed left them.
	held     []func()
	readErrs map[string]error
	// answer and answerErr are HeadlessAnswer's, asked what it got.
	answer    string
	answerErr error
	asked     []string
	// board replaces db for BoardTracker, unseen is the pull request PullSeen fails on, gh the calls of pushGH.
	board  *sql.DB
	unseen int
	gh     []string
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

func (h *fakeHost) IssueCommand(_ context.Context, cmd, arg string) error {
	return h.command("IssueCommand "+cmd, arg)
}

func (h *fakeHost) DeleteIssue(_ context.Context, arg string) error {
	return h.command("DeleteIssue", arg)
}

func (h *fakeHost) AgentLaunch(_ context.Context, cmd, arg string) error {
	return h.command("AgentLaunch "+cmd, arg)
}

func (h *fakeHost) IssueLanes(context.Context) ([]string, error) {
	h.calls = append(h.calls, "IssueLanes")

	return nil, nil
}

func (h *fakeHost) SweepIssueLanes(context.Context) (int, error) {
	h.calls = append(h.calls, "SweepIssueLanes")

	return 0, nil
}

func (h *fakeHost) QueueUnblocks(context.Context, store.Querier, *journal.Event) error {
	h.calls = append(h.calls, "QueueUnblocks")

	return nil
}

func (h *fakeHost) CheckNames(context.Context, string, string) error { return nil }

func (h *fakeHost) GoDrained(_ context.Context, cmd, url string, fn func()) {
	h.calls = append(h.calls, "GoDrained "+cmd+" "+url)
	h.held = append(h.held, fn)
}

func (h *fakeHost) GoCut(_ context.Context, name string, fn func()) {
	h.calls = append(h.calls, "GoCut "+name)
	h.held = append(h.held, fn)
}

func (h *fakeHost) ReadFailed(key string, err error) {
	if h.readErrs == nil {
		h.readErrs = map[string]error{}
	}

	h.readErrs[key] = err
}

func (h *fakeHost) HeadlessAnswer(_ context.Context, agent, prompt, _ string) (answer json.RawMessage, end string, err error) {
	h.asked = []string{agent, prompt}

	return json.RawMessage(h.answer), "no answer", h.answerErr
}

func (h *fakeHost) PullSeen(_ context.Context, number int, head, _ string) error {
	h.calls = append(h.calls, "PullSeen "+strconv.Itoa(number)+" "+head)
	if number == h.unseen {
		return errBoom
	}

	return nil
}

func (h *fakeHost) TakePull(_ context.Context, number int) error {
	return h.command("TakePull", strconv.Itoa(number))
}

func (h *fakeHost) BoardTracker() *tracker.Store {
	if h.board != nil {
		return tracker.New(h.board)
	}

	return h.Tracker()
}

func (h *fakeHost) SetDeputyLevel(_ context.Context, level string) error {
	return h.command("SetDeputyLevel", level)
}

func (h *fakeHost) AskDeputySummary(context.Context) error { return h.command("AskDeputySummary", "") }

func (h *fakeHost) ReadDeputySummary(_ context.Context, id int64) error {
	return h.command("ReadDeputySummary", strconv.FormatInt(id, 10))
}

func (h *fakeHost) TakeAsk(_ context.Context, id int64) error {
	return h.command("TakeAsk", strconv.FormatInt(id, 10))
}

func (h *fakeHost) DeputyPass(context.Context) error {
	h.calls = append(h.calls, "DeputyPass")

	return nil
}

func (h *fakeHost) ClassPass(context.Context) error {
	h.calls = append(h.calls, "ClassPass")

	return nil
}

func (h *fakeHost) NoteDeputyAnswer(context.Context, store.Querier, *journal.Event) error {
	h.calls = append(h.calls, "NoteDeputyAnswer")

	return nil
}

func (h *fakeHost) SidebarIssues(context.Context) []sdk.SidebarRow { return nil }

// pushGH is gh with the push right and no open pull request; it records its calls in h.
func (h *fakeHost) pushGH(_ context.Context, _ string, args ...string) ([]byte, error) {
	h.gh = append(h.gh, args[0])
	if args[0] == "api" {
		return []byte(`{"permissions":{"push":true}}`), nil
	}

	return []byte(`[]`), nil
}

func (h *fakeHost) command(name, arg string) error {
	h.calls = append(h.calls, name+" "+arg)

	return h.commandErr
}

func TestModuleBindsEveryRun(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	i := New(h, Config{Work: work, IssueKeep: time.Hour})
	i.gh = h.pushGH
	m := i.Module()

	jobs := make([]string, 0, len(m.Jobs))
	for _, j := range m.Jobs {
		jobs = append(jobs, j.ID)
	}

	if want := []string{JobIssuePrune, JobReleaseCheck, JobPulls, JobDeputy, JobClasses}; !slices.Equal(jobs, want) {
		t.Fatalf("jobs %q, want %q", jobs, want)
	}

	for _, j := range m.Jobs {
		if err := j.Run(t.Context()); err != nil {
			t.Errorf("job %s: %v", j.ID, err)
		}
	}

	if m.Sidebar == nil {
		t.Error("the sidebar rows have no source")
	}

	if !slices.Contains(h.gh, "pr") {
		t.Errorf("gh calls %v, want the list from pulls-check", h.gh)
	}

	for _, call := range []string{"DeputyPass", "ClassPass"} {
		if !slices.Contains(h.calls, call) {
			t.Errorf("calls %v, want %s from its job", h.calls, call)
		}
	}

	for _, c := range m.Commands {
		if c.Run == nil || !c.Page {
			t.Errorf("command %+v has no run or is not the page's", c)
		}
	}
}

func TestModuleBindsSubscription(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, IssueKeep: time.Hour}).Module()

	want := map[string]struct{ calls, ran []string }{
		tracker.EventState:       {calls: []string{"QueueUnblocks"}},
		tracker.EventAsked:       {ran: []string{JobDeputy}},
		tracker.EventDeputyLevel: {ran: []string{JobDeputy}},
		tracker.EventAnswered:    {calls: []string{"NoteDeputyAnswer"}},
	}
	if len(m.Subscriptions) != len(want) {
		t.Fatalf("subscriptions %+v, want %d", m.Subscriptions, len(want))
	}

	for _, s := range m.Subscriptions {
		h.calls, h.ran = nil, nil

		w, ok := want[s.Kind]
		if !ok || s.Run == nil {
			t.Fatalf("subscription %+v, want it known and bound", s)
		}

		if err := s.Run(t.Context(), h.db, &journal.Event{}); err != nil || !slices.Equal(h.calls, w.calls) || !slices.Equal(h.ran, w.ran) {
			t.Errorf("%s: %v, calls %v, ran %v; want %v and %v", s.Kind, err, h.calls, h.ran, w.calls, w.ran)
		}
	}

	for _, s := range Declaration().Subscriptions {
		if s.Run != nil {
			t.Errorf("Declaration binds the run of %s", s.Name)
		}
	}
}

func TestModuleBindsEveryClass(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, IssueKeep: time.Hour}).Module()

	for _, c := range m.Reclaim {
		if c.Held == nil || c.Drop == nil {
			t.Errorf("class %s has no run", c.Class)
		}
	}

	if !m.Reclaim[0].Settled || m.Reclaim[0].Keep != time.Hour {
		t.Errorf("issues class %+v, want settled with the issue keep", m.Reclaim[0])
	}
}

func classNamed(t *testing.T, m *features.Module, name string) features.Reclaim {
	t.Helper()

	i := slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Class == name })
	if i < 0 {
		t.Fatalf("no class %s", name)
	}

	return m.Reclaim[i]
}

// touch writes the file or dir name under dir last written age ago.
func touch(t *testing.T, dir, name string, age time.Duration) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestStewardScratchDropsOld(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work}).Module()
	c := classNamed(t, &m, classScratch)

	for name, age := range map[string]time.Duration{"issues/ask-1.md": 30 * 24 * time.Hour, "issues/shot-9/a.png": 30 * 24 * time.Hour,
		"issues/808-demo.txt": 30 * 24 * time.Hour, "issues/ask-2.md": time.Hour, "issues/main/x": 30 * 24 * time.Hour,
		"issues/lanes/i1/x": 30 * 24 * time.Hour, "issues/flaky/checks-1.json": 30 * 24 * time.Hour,
		"issues/flaky/flaky-1.log": 30 * 24 * time.Hour, "issues/flaky/checks-2.log": time.Hour} {
		touch(t, work, name, age)
	}

	// The shot dir itself is as old as its file.
	oldAt := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(work, "issues", "shot-9"), oldAt, oldAt); err != nil {
		t.Fatal(err)
	}

	got, err := c.Held(t.Context(), time.Now(), c.Keep)
	if err != nil || got.Count != 5 {
		t.Fatalf("held %+v, %v; want the five old entries", got, err)
	}

	if _, err = c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{"issues/ask-1.md": false, "issues/shot-9": false, "issues/808-demo.txt": false,
		"issues/ask-2.md": true, "issues/main": true, "issues/lanes": true, "issues/flaky/checks-1.json": false,
		"issues/flaky/flaky-1.log": false, "issues/flaky/checks-2.log": true} {
		if _, serr := os.Stat(filepath.Join(work, name)); (serr == nil) != want {
			t.Errorf("%s kept %t, want %t", name, serr == nil, want)
		}
	}
}

// addProposal stores a proposal in state decided at the unix time.
func addProposal(t *testing.T, h *fakeHost, state string, decided int64) {
	t.Helper()

	_, err := h.db.ExecContext(t.Context(), `INSERT INTO proposal (author, target, root, path, why, content, sha, state, created_at, decided_at)
		VALUES ('a', 'file', '/r', 'p', 'w', x'00', 's', ?, 1, ?)`, state, decided)
	if err != nil {
		t.Fatal(err)
	}
}

func TestProposalsDropSettledPastKeep(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, IssueKeep: time.Hour}).Module()
	c := classNamed(t, &m, classProposals)
	old, fresh := time.Now().Add(-2*time.Hour).Unix(), time.Now().Unix()

	addProposal(t, h, "applied", old)
	addProposal(t, h, "rejected", old)
	addProposal(t, h, "superseded", old)
	addProposal(t, h, "applied", fresh)
	addProposal(t, h, "open", 0)
	addProposal(t, h, "waiting", 0)

	// A rejected recommendation closes its key for 14 days, past any keep.
	_, err := h.db.ExecContext(t.Context(), `INSERT INTO proposal (author, target, root, path, why, content, sha, state, created_at,
		decided_at, setting) VALUES ('a', 'file', '/r', 'p', 'w', x'00', 's', 'rejected', 1, ?, 'docker.idle'),
		('a', 'file', '/r', 'p', 'w', x'00', 's', 'rejected', 1, ?, 'docker.retry')`, old, old-int64(15*24*time.Hour/time.Second))
	if err != nil {
		t.Fatal(err)
	}

	got, err := c.Held(t.Context(), time.Now(), c.Keep)
	if err != nil || got.Count != 4 {
		t.Fatalf("held %+v, %v; want the four old settled", got, err)
	}

	if _, err = c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	var left int
	if err = h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM proposal`).Scan(&left); err != nil || left != 4 {
		t.Errorf("%d proposals left, %v; want the fresh one, the closing rejection and the two live", left, err)
	}
}

func TestPruneJobDropsTheFeature(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, Config{}).Module()

	if err := m.Jobs[0].Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := []string{"Prune " + Name}; !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

func TestCommandsRunTheirJobs(t *testing.T) {
	t.Parallel()

	sessionJobs := []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock}
	withItems := append(slices.Clone(sessionJobs), dispatch.JobItemSteps)

	for _, c := range []struct {
		name, arg, call string
		ran             []string
	}{
		{CmdDelete, "7", "DeleteIssue 7", []string{dispatch.JobItemSteps}},
		{CmdPullTake, "7", "TakePull 7", []string{dispatch.JobItemSteps}},
		{CmdStop, "7 -- hung", "IssueCommand issue-stop 7 -- hung", withItems},
		{CmdReset, "7", "IssueCommand issue-reset 7", withItems},
		{CmdClose, "7 -- done", "IssueCommand issue-close 7 -- done", withItems},
		{CmdRetry, "7 code", "IssueCommand issue-retry 7 code", withItems},
		{CmdSkip, "7 design -- why", "IssueCommand issue-skip 7 design -- why", withItems},
		{CmdLevel, "7 high -- urgent", "IssueCommand issue-level 7 high -- urgent", withItems},
		{CmdLive, "7", "IssueCommand issue-live 7", withItems},
		{CmdSketch, "7", "AgentLaunch issue-sketch 7", sessionJobs},
		{CmdDeputy, "2", "SetDeputyLevel 2", []string{dispatch.JobItemSteps}},
		{CmdDeputySummary, "", "AskDeputySummary ", nil},
		{CmdDeputySummaryRead, "3", "ReadDeputySummary 3", nil},
		{CmdDeputyMine, "9", "TakeAsk 9", nil},
	} {
		for _, failing := range []bool{false, true} {
			h, _ := newHost(t)
			if failing {
				h.commandErr = errBoom
			}

			feature := New(h, Config{})
			feature.gh = h.pushGH
			m := feature.Module()

			i := slices.IndexFunc(m.Commands, func(x features.Command) bool { return x.Name == c.name })
			if i < 0 {
				t.Fatalf("no command %s", c.name)
			}

			quit, err := m.Commands[i].Run(t.Context(), c.arg)
			if quit || errors.Is(err, errBoom) != failing || (err != nil) != failing {
				t.Errorf("%s (failing %t): quit %t, err %v", c.name, failing, quit, err)
			}

			if !slices.Equal(h.calls, []string{c.call}) || !slices.Equal(h.ran, c.ran) {
				t.Errorf("%s (failing %t): calls %v, ran %v; want %q and %v", c.name, failing, h.calls, h.ran, c.call, c.ran)
			}
		}
	}

	for _, name := range []string{CmdDeputySummaryRead, CmdDeputyMine} {
		h, _ := newHost(t)
		if err := New(h, Config{}).run(t.Context(), name, "x"); !errors.Is(err, errBadArg) || len(h.calls) != 0 {
			t.Errorf("%s of a bad id: %v, calls %v", name, err, h.calls)
		}
	}
}
