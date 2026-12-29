package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/logs"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/release"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/usage"
	"patrol/internal/web"
)

var errWorkspaceClosed = errors.New("workspace closed")

func TestMarkRules(t *testing.T) {
	t.Parallel()

	rules := []leader.Rule{
		{ID: 1, Authors: []string{"ann"}, Level: tracker.LevelReview},
		{ID: 2, Authors: []string{"ann"}, Repos: []string{"core"}, Level: tracker.LevelComment},
	}
	card := func(author, repo string) tracker.ItemView {
		return tracker.ItemView{Repo: repo, Extra: tracker.Extra{Author: author}}
	}
	cards := []tracker.ItemView{card("ann", "core"), card("ann", "web"), card("bob", "core")}

	MarkRules(rules, cards)

	for k, want := range []int64{2, 1, 0} {
		if cards[k].Rule != want {
			t.Errorf("card %d: rule %d, want %d", k, cards[k].Rule, want)
		}
	}
}

func TestKeeperClearSendsEmptyDescription(t *testing.T) {
	t.Parallel()

	b := newKeeper("")

	var got []string

	b.SetDescribe(func(_ context.Context, d string) error {
		got = append(got, d)

		return errWorkspaceClosed
	})

	b.Clear(t.Context())

	if !slices.Equal(got, []string{""}) {
		t.Fatalf("descriptions sent %q, want one empty", got)
	}
}

func writeResearch(t *testing.T, work, slug, name, text string, at time.Time) {
	t.Helper()

	dir := filepath.Join(work, "tasks", "research", slug)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	f := filepath.Join(dir, name)
	if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(f, at, at); err != nil {
		t.Fatal(err)
	}
}

func readRecords(t *testing.T, path string) []map[string]any {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	recs := make([]map[string]any, 0, strings.Count(string(data), "\n"))

	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}

		recs = append(recs, rec)
	}

	return recs
}

func TestLogRecordLevels(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "patrol.log")
	b := NewKeeper("", testMan, nil)
	b.SetLogger(slog.New(logs.NewHandler(logs.NewFile(path), slog.LevelInfo)))

	b.Sayf("said %d", 1)
	b.Warnf("warned")
	b.Errorf(ctx, "k1", "errored")
	b.ErrorfFor(ctx, "k2", 7, "T-1", "errored for")
	b.Failf(ctx, "k3", "failed")
	b.logger.Load().Info("direct")

	want := []struct {
		level, msg, key, task string
		item                  float64
		source                bool
	}{
		{"INFO", "said 1", "", "", 0, false},
		{"WARN", "warned", "", "", 0, true},
		{"ERROR", "errored", "k1", "", 0, true},
		{"ERROR", "errored for", "k2", "T-1", 7, true},
		{"ERROR", "failed", "k3", "", 0, true},
		{"INFO", "direct", "", "", 0, false},
	}

	recs := readRecords(t, path)
	if len(recs) != len(want) {
		t.Fatalf("%d records; want %d: %v", len(recs), len(want), recs)
	}

	for i, w := range want {
		r := recs[i]
		key, _ := r["key"].(string)
		task, _ := r["task"].(string)
		item, _ := r["item"].(float64)
		got := []any{r["level"], r["msg"], key, task, item, r["source"] != nil}

		if r["time"] == nil || !slices.Equal(got, []any{w.level, w.msg, w.key, w.task, w.item, w.source}) {
			t.Fatalf("record %d = %v; want %+v", i, r, w)
		}
	}

	quiet := filepath.Join(t.TempDir(), "quiet.log")
	q := &Keeper{}
	q.SetLogger(slog.New(logs.NewHandler(logs.NewFile(quiet), slog.LevelWarn)))
	q.Sayf("dropped")
	q.Warnf("kept")

	if recs := readRecords(t, quiet); len(recs) != 1 || recs[0]["msg"] != "kept" {
		t.Fatalf("warn-level log = %v; want only the warning", recs)
	}
}

func TestResearchReports(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	now := time.Now()
	writeResearch(t, work, "old", "report.md", "intro\n# Why it lags\nbody\n", now.Add(-time.Hour))
	writeResearch(t, work, "old", "notes-a.md", "# not the title", now.Add(-time.Hour))
	writeResearch(t, work, "new", "report.md", "no heading here\n", now)
	writeResearch(t, work, "empty", "notes-a.md", "# only notes", now)

	got := ResearchReports(work)
	if len(got) != 2 {
		t.Fatalf("reports: %+v, want 2 (a dir without report.md is skipped)", got)
	}

	if got[0].Slug != "new" || got[0].Title != "new" || !slices.Equal(got[0].Files, []string{"report.md"}) {
		t.Errorf("newest: %+v", got[0])
	}

	if got[1].Slug != "old" || got[1].Title != "Why it lags" || !slices.Equal(got[1].Files, []string{"report.md", "notes-a.md"}) {
		t.Errorf("older: %+v", got[1])
	}

	if len(ResearchReports(t.TempDir())) != 0 {
		t.Error("reports without tasks/research")
	}
}

func TestBoardUpdateNotifies(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	n := 0
	b.onChange = func(...features.Topic) { n++ }
	b.Update(func(*Board) {})
	b.Update(func(*Board) {})

	if n != 2 {
		t.Fatalf("onChange calls = %d, want 2", n)
	}
}

func TestDismissAbsentKeyIsQuiet(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	n := 0
	b.onChange = func(...features.Topic) { n++ }
	b.Dismiss("absent")

	if n != 0 {
		t.Fatalf("onChange calls = %d, want 0", n)
	}
}

func TestDismissPresentKeyNotifies(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.Update(func(v *Board) { v.Problems = map[string]*Problem{"k": {}} })

	n := 0
	b.onChange = func(...features.Topic) { n++ }
	b.Dismiss("k")

	if n != 1 {
		t.Fatalf("onChange calls = %d, want 1", n)
	}

	b.View(func(v *Board) {
		if _, ok := v.Problems["k"]; ok {
			t.Fatal("key still in Problems")
		}
	})
}

func TestKeeperJobTopics(t *testing.T) {
	t.Parallel()

	b := newKeeper("")

	var got [][]features.Topic

	b.onChange = func(topics ...features.Topic) { got = append(got, topics) }

	b.Started(dispatch.JobItemSteps)
	b.Started(dispatch.JobMRFlows)
	b.Finished(dispatch.JobMRFlows, nil, time.Minute)
	b.AddJobs([]features.JobSpec{{ID: "extra", Class: features.JobClassNetwork}})
	b.SetJobOwners(map[string]string{dispatch.JobMRFlows: "patrol"})
	b.Update(func(*Board) {})

	jobs := []features.Topic{features.TopicJobs}
	want := [][]features.Topic{jobs, jobs, jobs, jobs, nil}

	if len(got) != len(want) {
		t.Fatalf("onChange calls %v, want %d (a local job's start calls none)", got, len(want))
	}

	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("call %d topics %v, want %v", i, got[i], want[i])
		}
	}
}

func TestKeeperLoadsPreviousBoard(t *testing.T) {
	t.Parallel()

	saved := filepath.Join(t.TempDir(), "patrol.json")
	old := `{"name":"patrol","version":"v1","plugins":["fix a bug","add a rule"],"plugins_name":"acme-market",` +
		`"plugins_version":"v1","plugins_latest":"v2","tasks":[{"key":"DEMO-1"}],"mrs":[{"url":"https://gitlab.test/x/-/merge_requests/3"}]}`

	if err := os.WriteFile(saved, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	k := newKeeper(saved)
	if v, ok := k.Load(); !ok || v != "v1" {
		t.Fatalf("load: %q %v", v, ok)
	}

	k.View(func(n *Board) {
		if len(n.Tasks) != 1 || n.Tasks[0].Key != "DEMO-1" || len(n.MRs) != 1 || len(n.Plugins) != 0 {
			t.Errorf("previous board: tasks %v, MRs %v, plugins %v", n.Tasks, n.MRs, n.Plugins)
		}
	})
}

func TestKeeperLoadsPlugins(t *testing.T) {
	t.Parallel()

	saved := filepath.Join(t.TempDir(), "patrol.json")
	next := `{"name":"patrol","version":"v2","plugin_versions":[{"marketplace":"acme-market","profile":"work","plugin":"rules",` +
		`"version":"1","latest":"2"}]}`

	if err := os.WriteFile(saved, []byte(next), 0o600); err != nil {
		t.Fatal(err)
	}

	k := newKeeper(saved)
	if _, ok := k.Load(); !ok {
		t.Fatal("load failed")
	}

	want := []web.PluginVersion{{Marketplace: "acme-market", Profile: "work", Plugin: "rules", Version: "1", Latest: "2"}}

	k.View(func(n *Board) {
		if !slices.Equal(n.Plugins, want) {
			t.Errorf("restored plugins: %v", n.Plugins)
		}
	})
}

func TestSetPage(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	n := 0
	b.onChange = func(...features.Topic) { n++ }

	for _, route := range []string{"tasks", "tasks", "task/K-1"} {
		b.SetPage(route)
	}

	if n != 2 {
		t.Errorf("updates = %d, want 2", n)
	}

	var got Sidebar

	b.View(func(x *Board) { got = sidebarOf(x) })

	if got.Page != "task/K-1" {
		t.Errorf("sidebar page %q", got.Page)
	}
}

var errKept = errors.New("kept")

func TestActionKeepsWholeError(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	reasons := "\n  " + strings.Repeat("a", 150) + "\n  " + strings.Repeat("b", 150)
	err := fmt.Errorf("%w:%s", errKept, reasons)
	b.Action("K", "release", ActionFailed, err)

	msg := err.Error()

	b.View(func(n *Board) {
		if got := n.Actions["K"].Error; got != msg {
			t.Errorf("Error = %q, want the whole %d bytes", got, len(msg))
		}
	})
}

func saveFeatures(t *testing.T, db *sql.DB, rows []web.FeatureRow, age time.Duration) time.Time {
	t.Helper()

	now := time.Now()
	if err := SaveFeatureStates(t.Context(), db, rows, now.Add(-age).Unix(), DefaultLimits().Heartbeat); err != nil {
		t.Fatal(err)
	}

	return now
}

func TestFeatureWhy(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if got := FeatureWhy(t.Context(), db, "tasks", time.Now()); got != "" {
		t.Errorf("empty table: %q", got)
	}

	beat := DefaultLimits().Heartbeat
	rows := []web.FeatureRow{
		{Name: "issues", Live: true, Ready: true},
		{Name: "tasks", Live: true, Holder: "work-net"},
		{Name: "reviews", OffBy: "you"},
		{Name: "kind", Live: true, Asleep: true},
	}

	for _, c := range []struct {
		name, feature string
		age           time.Duration
		want          string
	}{
		{"held", "tasks", beat, "work-net"},
		{"another feature ready", "issues", beat, ""},
		{"off", "reviews", beat, "turned off by you: you"},
		{"asleep", "kind", beat, "kind asleep"},
		{"stale", "tasks", 4 * beat, ""},
	} {
		now := saveFeatures(t, db, rows, c.age)

		if got := FeatureWhy(t.Context(), db, c.feature, now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLiveFeatures(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if _, live := LoadFeatureStates(t.Context(), db, time.Now()); live {
		t.Error("empty table is live")
	}

	for _, c := range []struct {
		age  time.Duration
		live bool
	}{{DefaultLimits().Heartbeat, true}, {4 * DefaultLimits().Heartbeat, false}} {
		now := saveFeatures(t, db, []web.FeatureRow{{Name: "tasks", Holder: "work-net"}}, c.age)

		rows, live := LoadFeatureStates(t.Context(), db, now)
		if live != c.live || (live && (len(rows) != 1 || rows[0].Holder != "work-net")) {
			t.Errorf("age %v: live=%v rows=%v", c.age, live, rows)
		}
	}

	now := saveFeatures(t, db, []web.FeatureRow{{Name: "issues"}}, 0)
	if rows, _ := LoadFeatureStates(t.Context(), db, now); len(rows) != 1 || rows[0].Name != "issues" {
		t.Errorf("a feature no longer published stays: %v", rows)
	}
}

func TestFeatureStateAgreesWithBoard(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	b := newKeeper(filepath.Join(t.TempDir(), "patrol.json"))
	b.SetJournal(db)
	b.Update(func(n *Board) {
		n.Features = []web.FeatureRow{{Name: "tasks", Live: true, Holder: "work-net"}, {Name: "issues", Live: true, Ready: true}}
		n.Checks = []web.CheckRow{{Name: "work-net", State: "unknown"}}
	})

	now := time.Now()
	b.publishOnce(t.Context(), now.Unix(), "", "")

	var page []web.FeatureRow

	b.View(func(n *Board) { page = slices.Clone(n.Features) })

	slices.SortFunc(page, func(a, b web.FeatureRow) int { return strings.Compare(a.Name, b.Name) })

	rows, live := LoadFeatureStates(t.Context(), db, now)
	if !live || !reflect.DeepEqual(rows, page) {
		t.Errorf("CLI rows %v (live %v), page rows %v", rows, live, page)
	}

	if got := FeatureWhy(t.Context(), db, "tasks", now); got != "work-net" {
		t.Errorf("why %q", got)
	}

	if got := LoadCheckStates(t.Context(), db); len(got) != 1 || got[0].State != "unknown" {
		t.Errorf("check states %+v", got)
	}
}

func TestRunningBuild(t *testing.T) {
	t.Parallel()

	now := time.Now()
	path := BoardPath(t.TempDir())

	if _, live := RunningBuild(path, now); live {
		t.Error("missing file is live")
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		age  time.Duration
		live bool
	}{
		{"fresh", DefaultLimits().Heartbeat, true},
		{"stale", 4 * DefaultLimits().Heartbeat, false},
	} {
		data := fmt.Sprintf(`{"version":"abc1234+ 10-25 10:00","beat":%d}`, now.Add(-c.age).Unix())
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}

		got, live := RunningBuild(path, now)
		if live != c.live || c.live && got != "abc1234+ 10-25 10:00" {
			t.Errorf("%s: %q, %v", c.name, got, live)
		}
	}
}

func TestSavedReload(t *testing.T) {
	t.Parallel()

	now := time.Now()
	path := BoardPath(t.TempDir())

	if SavedReload(path, now) != nil {
		t.Error("missing file has a pending reload")
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		body string
		age  time.Duration
		want *web.PendingReload
	}{
		{"live", `"reload":{"since":5,"issue":9,"critical":true},`, DefaultLimits().Heartbeat, &web.PendingReload{Since: 5, Issue: 9, Critical: true}},
		{"none", ``, DefaultLimits().Heartbeat, nil},
		{"stale board", `"reload":{"since":5},`, 4 * DefaultLimits().Heartbeat, nil},
	} {
		data := fmt.Sprintf(`{%s"beat":%d}`, c.body, now.Add(-c.age).Unix())
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}

		got := SavedReload(path, now)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestFeatureWhyAsleep(t *testing.T) {
	t.Parallel()

	rows := []web.FeatureRow{{Name: "kind", Live: true, Asleep: true}, {Name: "tasks", Live: true, Holder: "work-net"}}
	if got := heldText(rows); got != "tasks: work-net" {
		t.Errorf("held text %q, want the asleep feature left out", got)
	}

	if got := heldText(rows[:1]); got != "" {
		t.Errorf("asleep alone: %q", got)
	}
}

func TestHeldText(t *testing.T) {
	t.Parallel()

	rows := []web.FeatureRow{{Name: "issues", Live: true, Ready: true}, {Name: "tasks", Live: true, Holder: "work-net"},
		{Name: "reviews", Live: true, Holder: "work-net"}}

	if got := heldText(rows); got != "tasks, reviews: work-net" {
		t.Errorf("held text %q", got)
	}

	if got := heldText(rows[:1]); got != "" {
		t.Errorf("ready features: %q", got)
	}
}

// startPublish runs b.Publish until the test ends; call it after t.TempDir, so Publish returns before the dir is removed.
func startPublish(t *testing.T, b *Keeper) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		b.Publish(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func TestPublishSkipsUnchanged(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		b := newKeeper(filepath.Join(t.TempDir(), "patrol.json"))

		var sent atomic.Int32

		var last atomic.Value

		b.describe = func(_ context.Context, d string) error {
			sent.Add(1)
			last.Store(d)

			return nil
		}

		startPublish(t, b)

		settle := func() { time.Sleep(3 * DefaultLimits().PublishThrottle) }

		b.Update(func(*Board) {})
		settle()

		if got := sent.Load(); got != 1 {
			t.Fatalf("first publish = %d, want 1", got)
		}

		b.Update(func(*Board) {})
		b.Update(func(*Board) {})
		settle()

		if got := sent.Load(); got != 1 {
			t.Errorf("identical updates sent %d, want 1", got)
		}

		b.Update(func(n *Board) { n.Last = "line"; n.Usage = usage.Usage{Ctx: map[string]int{"a": 1}} })
		settle()

		if got := sent.Load(); got != 1 {
			t.Errorf("a field the sidebar never reads sent %d, want 1", got)
		}

		b.Update(func(n *Board) { n.StopAfter = 5 })
		settle()

		if got := sent.Load(); got != 2 {
			t.Errorf("a changed field sent %d, want 2", got)
		}

		d, _ := last.Load().(string)
		if !strings.HasPrefix(d, `{"name":"patrol"`) {
			t.Errorf("description %.40q lost its planner key", d)
		}
	})
}

func TestPublishPageSkipsThrottle(t *testing.T) {
	t.Parallel()
	b := newKeeper(filepath.Join(t.TempDir(), "patrol.json"))
	sent := make(chan string, 4)

	b.describe = func(_ context.Context, d string) error {
		sent <- d

		return nil
	}

	b.throttle = time.Hour

	startPublish(t, b)

	b.Update(func(n *Board) { n.StopAfter = 5 })
	<-sent

	b.SetPage("reviews")

	select {
	case d := <-sent:
		if !strings.Contains(d, `"reviews"`) {
			t.Errorf("page published without reviews: %.80q", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("page not published: urgent path did not skip the throttle")
	}
}

func TestSideWorktreesKeepsOwnedAndLeased(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, RepoFacts: []web.RepoFact{{Repo: "r", Worktrees: []web.WorktreeFact{
		{Path: "/r/free"},
		{Path: "/r/part", Owner: "part", Ref: "7", Task: "K-1"},
		{Path: "/r/lease", Devkube: "ns1"},
	}}}}

	s := sidebarOf(b)
	want := []SideWorktree{{Path: "/r/part", Owner: "part", Ref: "7", Task: "K-1"}, {Path: "/r/lease", Devkube: "ns1"}}

	if !slices.Equal(s.Worktrees, want) {
		t.Errorf("worktrees %+v, want %+v", s.Worktrees, want)
	}

	data, err := json.Marshal(sidebarOf(&Board{man: testMan}))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(data), "worktrees") {
		t.Errorf("empty sidebar holds worktrees: %s", data)
	}
}

// taskRowOf is the row of a visible task without a planner's workspace.
func taskRowOf(key, tone string, right ...features.SidebarWord) features.SidebarRow {
	return features.SidebarRow{Key: "t:" + key, Shape: features.RowTask, Level: 1, Tone: tone, Text: key, Right: right, Route: "task/" + key,
		Menu: []features.SidebarAction{{Label: "Copy " + key, Copy: key}}, Workspace: &features.SidebarWorkspace{Stop: key}}
}

func TestSidebarProjection(t *testing.T) {
	t.Parallel()

	start, stage, research := "In Progress", "parts", "research"
	b := &Board{man: testMan, Name: "patrol", Statuses: tasktracker.Statuses{Start: start},
		Tasks: []tasks.Task{{Key: "A-1", Summary: "one", Status: &start, Planner: true, PlannerRan: true, Stage: &stage}, {Key: "A-2", Status: &start},
			{Key: "A-3", Stage: &research, Hold: "why"},
			{Key: "A-6", Stage: &research, Asks: true}, {Key: "E-1", Status: &start, Epic: true}},
		PartAsks: map[string]int{"A-3": 2},
		Watch:    []mrwatch.TaskOut{{Key: "A-1", Fresh: []string{"pushed"}}},
		Reviews: []Review{{ID: "r1", URL: "https://h/g/svc/-/merge_requests/7", Title: "Add tags", Repo: "g/svc", Status: "new", Running: true},
			{ID: "r2", Status: "approved"}, {ID: "r3", URL: "https://h/g/svc/-/merge_requests/8", Title: strings.Repeat("é", 41), Repo: "g/svc", Status: ReviewPick},
			{ID: "r4", URL: "https://h/g/svc/-/merge_requests/9", Repo: "g/svc", Status: "new", Draft: true}},
		jobs: testJobs(),
		Jobs: map[string]*JobState{"mrs": {Error: "boom"}, "jira": {Overdue: true, stuck: true}, "rollouts": {Error: "x", Paused: true},
			"sessions": {}},
		Problems: map[string]*Problem{"a": {}}, Ahead: []web.AheadCommit{{}, {}}}

	if s := sidebarOf(b); s.Ahead != 2 {
		t.Errorf("ahead %d, want 2", s.Ahead)
	}

	rows := append(TaskRows(b), ReviewRows(b)...)
	want := []features.SidebarRow{
		{Key: "l:foreman", Shape: features.RowLeader, Tone: features.ToneIdle, Text: "Tasks", Route: "tasks", Lit: []string{"tasks", "chats", "task"}},
		taskRowOf("A-1", features.ToneWork),
		taskRowOf("A-3", features.ToneYou, features.SidebarWord{Text: askLabel, Tone: features.ToneYou}),
		taskRowOf("A-6", features.ToneYou, features.SidebarWord{Text: askLabel, Tone: features.ToneYou}),
		{Key: "l:inspector", Shape: features.RowLeader, Tone: features.ToneIdle, Text: "Reviews", Route: "reviews",
			Right: []features.SidebarWord{{Text: "1 new", Tone: features.ToneYou}}},
		{Key: "r:r1", Level: 1, Tone: features.ToneYou, Text: "Add tags", Sub: "!7 svc", Status: "new",
			Route: "reviews/r1", Menu: []features.SidebarAction{{Label: "Copy r1", Copy: "r1"}}},
		{Key: "r:r3", Level: 1, Tone: features.ToneYou, Text: strings.Repeat("é", 39) + "…", Sub: "!8 svc", Status: askLabel,
			Route: "reviews/r3", Menu: []features.SidebarAction{{Label: "Copy r3", Copy: "r3"}}},
	}

	if !reflect.DeepEqual(rows, want) {
		t.Errorf("sidebar rows\n got %+v\nwant %+v", rows, want)
	}

	for status, tone := range map[string]string{ReviewNew: features.ToneYou, ReviewPick: features.ToneYou, ReviewWorking: features.ToneClaude,
		ReviewAuthor: features.ToneTeam, ReviewApproved: features.ToneDone, ReviewSkipped: features.ToneIdle} {
		if rows := ReviewRows(&Board{man: testMan, Reviews: []Review{{ID: "1", Status: status, Running: true}}}); len(rows) != 2 || rows[1].Tone != tone {
			t.Errorf("a review %q gives %+v, want one row under the leader's in the tone %s", status, rows, tone)
		}
	}

	design, done, released := "design", "done", "Finished"
	list := append(slices.Clone(b.Tasks), tasks.Task{Key: "A-4", Stage: &design, Asks: true}, tasks.Task{Key: "A-5", Stage: &done, Asks: true},
		tasks.Task{Key: "A-7", Stage: &done, Status: &released}, tasks.Task{Key: "A-8", Stage: &design})
	st := &tasktracker.Statuses{Start: start, Done: []string{released}}

	if n := AsksYou(list, map[string]bool{"A-4": true}, map[string]int{"A-3": 2, "A-5": 1}, nil, st); n != 7 {
		t.Errorf("foreman asks %d, want 7: two parts, a design, three planner questions and one release", n)
	}
}

func TestAsksYouCountsQuestionOfReleasableTask(t *testing.T) {
	t.Parallel()

	start, done := "In Progress", "done"
	list := []tasks.Task{{Key: "A-1", Status: &start, Stage: &done, Asks: true}}

	if n := AsksYou(list, nil, nil, nil, &tasktracker.Statuses{Start: start, Done: []string{"Finished"}}); n != 2 {
		t.Errorf("foreman asks %d, want the release and the planner's question", n)
	}
}

func TestSidebarReleaseWaits(t *testing.T) {
	t.Parallel()

	start, done, released := "In Progress", "done", "Finished"
	b := &Board{man: testMan, Statuses: tasktracker.Statuses{Start: start, Done: []string{released}},
		Tasks: []tasks.Task{{Key: "A-1", Summary: "open", Status: &start, Stage: &done}, {Key: "A-2", Status: &released, Stage: &done},
			{Key: "A-3", Status: &released, Stage: &done}},
		Holds: map[string][]string{"A-3": {"Next item #1, tick or drop it: x"}}}

	asks := features.SidebarWord{Text: askLabel, Tone: features.ToneYou}
	got := TaskRows(b)[1:]
	want := []features.SidebarRow{taskRowOf("A-1", features.ToneYou, asks), taskRowOf("A-3", features.ToneYou, asks)}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("task rows\n got %+v\nwant %+v", got, want)
	}
}

func TestSidebarCountsUnseen(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, Reviews: []Review{{ID: "r1", Status: ReviewDone, Unseen: true}, {ID: "r2", Status: ReviewApproved, Unseen: true},
		{ID: "r3", Status: ReviewDone}, {ID: "r4", URL: "https://h/g/svc/-/merge_requests/8", Status: ReviewNew, Unseen: true}}}

	want := []features.SidebarWord{{Text: "1 new", Tone: features.ToneYou}, {Text: "3 auto", Tone: features.ToneClaude}}
	if rows := ReviewRows(b); len(rows) != 2 || !slices.Equal(rows[0].Right, want) {
		t.Errorf("rows %+v, want 3 unseen, only the new one listed", rows)
	}

	if rows := ReviewRows(&Board{man: testMan, Reviews: []Review{{ID: "r1", Status: ReviewDone}}}); len(rows[0].Right) != 0 {
		t.Errorf("words %+v with none unseen", rows[0].Right)
	}
}

func TestCommentedDoneReadsDone(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{"commented": ReviewDone, "auto": ReviewApproved} {
		i := &tracker.Item{State: tracker.StateDone, Extra: tracker.Extra{Auto: name == "auto", Commented: name == "commented", Unseen: true}}

		if r := ReviewOf(i, nil, false); r.Status != want || !r.Unseen {
			t.Errorf("%s: status %q unseen %t, want %q and unseen", name, r.Status, r.Unseen, want)
		}
	}
}

func TestSidebarFitsOneEvent(t *testing.T) {
	t.Parallel()

	start, long := "In Progress", strings.Repeat("summary ", 20)
	parts, research := tasks.StageParts, tasks.StageResearch
	b := &Board{man: testMan, Name: "patrol", Statuses: tasktracker.Statuses{Start: start}, Browse: "https://jira.example/browse/",
		Page: "task/DEMO-101", PartRows: map[string][]SidePart{},
		Features: []web.FeatureRow{{Name: "issues", Live: true, Ready: true}, {Name: "tasks", Live: true, Ready: true},
			{Name: "reviews", Live: true, Ready: true}},
		Leaders: []SideLeader{{Role: "steward", Name: "steward", On: true, Slots: 4, Used: 2, Busy: 2, Asking: 4, AskingIDs: []int64{801, 802, 803, 804},
			Queued: 2, Holders: []string{"805", "806"}},
			{Role: "foreman", Name: "foreman", On: true, Slots: 4, Used: 2, Busy: 2, Queued: 1, Holders: []string{"DEMO-101", "DEMO-102"}},
			{Role: "inspector", Name: "inspector", On: true, Asking: 1, Busy: 1, Holders: []string{"410"}}}}

	for i := range 60 {
		key, shown, chat := fmt.Sprintf("DEMO-%d", 100+i), i < 10, i == 8 || i == 9
		row := tasks.Task{Key: key, Summary: long, Status: &start, Stage: &research, PlannerRan: true}
		s := session.Session{Name: key, Kind: session.KindPlanner, Task: key,
			Workspace: fmt.Sprintf("0F221057-0320-41B7-8CB3-083C8D927D%02d", i), Surface: "83F4E6A4-5246-4DB8-A412-9CE7B059FA6C", Title: key}

		b.Watch = append(b.Watch, mrwatch.TaskOut{Key: key, Events: []string{long, long}, Fresh: []string{long}})

		if shown {
			row.Stage, row.Planner = &parts, !chat
			b.PartRows[key] = []SidePart{
				{ID: int64(900 + i), Name: "service", Step: tracker.StepTeamReview, Class: ClassAway, Repo: "group/service", Branch: key + "-part"},
				{ID: int64(950 + i), Name: "charts", Step: tracker.StepCode, Class: ClassWork, Repo: "group/charts", Branch: key + "-charts"}}
		}

		if chat {
			s.Name, s.Kind = "chat-"+key, session.KindChat
			row.Chat = s.Name
		}

		if shown {
			b.Sessions = append(b.Sessions, s)
		}

		b.Tasks = append(b.Tasks, row)
	}

	wts := make([]web.WorktreeFact, 0, 12)
	for i := range 12 {
		wts = append(wts, web.WorktreeFact{Path: fmt.Sprintf("/repos/group/service/.claude/worktrees/DEMO-%d-part", 100+i),
			Owner: "part", Ref: "123", Task: fmt.Sprintf("DEMO-%d", 100+i), Devkube: "ns1"})
	}

	b.RepoFacts = []web.RepoFact{{Repo: "group/service", Worktrees: wts}}

	for i := range 10 {
		b.Reviews = append(b.Reviews, Review{ID: fmt.Sprintf("41%d", i), URL: fmt.Sprintf("https://h/g/service/-/merge_requests/150%d", i),
			Title: long, Repo: "g/service", Status: reviewNew})
	}

	s := sidebarOf(b)

	for feature, rows := range map[string][]features.SidebarRow{"issues": IssueRows(b), "tasks": TaskRows(b), "reviews": ReviewRows(b)} {
		for i := range rows {
			rows[i].Feature = feature
		}

		s.Features = append(s.Features, shownRows(b, rows, s.Page)...)
	}

	if !slices.ContainsFunc(s.Features, func(r features.SidebarRow) bool { return r.Key == "p:951" && r.Lit == nil }) {
		t.Error("the open task's quiet part is not in the description, or carries a Lit no reader has")
	}

	for i := range 6 {
		s.Features = append(s.Features, features.SidebarRow{Feature: "backups", Tone: features.ToneWork, Text: "Copying the notes to the disk",
			Key: fmt.Sprintf("f:backups:copy-%d", i), Level: 1, Marks: []features.Mark{features.CountMark(12, features.ToneYou), features.FailMark(2)},
			Right: []features.SidebarWord{{Text: "40%", Tone: features.ToneWork}}, Sub: "notes to the disk", Status: "copying",
			Route: "patrol/feature/backups", Lit: []string{"patrol/feature/backups", "patrol/feature/disk"},
			Menu: []features.SidebarAction{{Label: "Copy the path", Copy: "/backups/notes"}, {Label: "Run now", Command: "backups-run"}}})
	}

	for i := range 10 {
		s.Features = append(s.Features, features.SidebarRow{Feature: "backups", Tone: features.ToneWork, Text: "Nightly copy to the backup",
			Key: fmt.Sprintf("pin:%d", i), Sub: "12 notes left, 2 failed", Marks: []features.Mark{features.CountMark(12, features.ToneYou)},
			Route: "patrol/feature/backups", Entry: true})
	}

	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("description with %d rows of features: %d bytes", len(s.Features), len(data))

	if !strings.HasPrefix(string(data), `{"name":"patrol"`) {
		t.Errorf("description %.40q lost its planner key", data)
	}

	if len(data) > 16<<10 {
		t.Errorf("sidebar is %d bytes, over one cmux event", len(data))
	}
}

func TestLocalJobStartDoesNotNotify(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	n := 0
	b.onChange = func(...features.Topic) { n++ }

	for _, id := range []string{dispatch.JobSessionUpkeep, dispatch.JobItemSteps, "layout", jobProbe} {
		b.Started(id)
	}

	if n != 0 || len(b.dirty) != 0 {
		t.Errorf("local starts notified %d, dirty %d", n, len(b.dirty))
	}

	b.Started(dispatch.JobMRFlows)

	if n != 1 {
		t.Errorf("mrs start notified %d, want 1", n)
	}
}

func TestLocalJobsDoNotSetChecking(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.Started(dispatch.JobItemSteps)
	b.Started("layout")

	b.View(func(n *Board) {
		b.summarize(n)

		if n.State != stateIdle || n.Step != "" {
			t.Errorf("local jobs running: state %q step %q", n.State, n.Step)
		}
	})

	b.Started(dispatch.JobMRFlows)
	b.View(func(n *Board) {
		b.summarize(n)

		if n.State != stateChecking || n.Step != "MRs…" {
			t.Errorf("mrs running: state %q step %q", n.State, n.Step)
		}
	})
}

// heldRows are the built-in features, the named ones not live and held by holder.
func heldRows(holder string, names ...string) []web.FeatureRow {
	rows := []web.FeatureRow{{Name: "store"}, {Name: "os"}, {Name: "issues"}, {Name: "jira"}, {Name: "gitlab"},
		{Name: "rollouts"}, {Name: "tasks"}, {Name: "reviews"}, {Name: "plugins"}, {Name: "repositories"}}

	for i := range rows {
		if slices.Contains(names, rows[i].Name) {
			rows[i].Holder = holder
		} else {
			rows[i].Live, rows[i].Ready = true, true
		}
	}

	return rows
}

func TestPausedJobFollowsItsFeature(t *testing.T) {
	t.Parallel()

	n := &Board{man: testMan, Features: heldRows("work-net", "jira", "gitlab", "rollouts", "tasks", "reviews", "plugins",
		"repositories")}

	for id, want := range map[string]bool{dispatch.JobMRFlows: true, dispatch.JobRolloutChecks: true, dispatch.JobReviewMRs: true, "plugins": true,
		dispatch.JobRepoFacts: true, dispatch.JobSessionUpkeep: false} {
		spec := testSpec(id)

		if got := pausedJob(n, &spec); got != want {
			t.Errorf("%s paused %v, want %v", id, got, want)
		}
	}

	spec := testSpec(dispatch.JobMRFlows)

	if pausedJob(&Board{man: testMan}, &spec) {
		t.Error("a feature without a row waits")
	}
}

func TestSummarizePaused(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.Update(func(n *Board) {
		n.Features = heldRows("work-net", "jira", "gitlab", "rollouts", "tasks", "reviews", "plugins")
		n.Jobs[dispatch.JobMRFlows].next = time.Now().Add(-time.Hour)
		n.Jobs[dispatch.JobMRFlows].Every = "1m"
		n.Jobs[dispatch.JobSessionUpkeep].next = time.Now().Add(-time.Hour)
		n.Jobs[dispatch.JobSessionUpkeep].Every = "1m"
		n.Jobs[jobProbe].next = time.Now().Add(-time.Hour)
		n.Jobs[jobProbe].Every = "1m"
	})

	b.View(func(n *Board) {
		b.summarize(n)

		if n.State != stateHeld || !n.Jobs[dispatch.JobMRFlows].Paused || n.Jobs[dispatch.JobMRFlows].Overdue ||
			n.Jobs[dispatch.JobSessionUpkeep].Paused || !n.Jobs[dispatch.JobSessionUpkeep].Overdue || n.Jobs[jobProbe].Paused || !n.Jobs["plugins"].Paused {
			t.Errorf("state %q, mrs %+v, sessions %+v, online %+v", n.State, n.Jobs[dispatch.JobMRFlows], n.Jobs[dispatch.JobSessionUpkeep], n.Jobs[jobProbe])
		}
	})
}

func TestLongRunNotOverdue(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.Update(func(n *Board) {
		s := n.Jobs[dispatch.JobAreas]
		s.next, s.Every, s.Running = time.Now().Add(-10*time.Minute), "1m", true
	})

	b.View(func(n *Board) {
		b.summarize(n)

		if n.Jobs[dispatch.JobAreas].Overdue {
			t.Error("an areas pass still running past its next time reads overdue")
		}
	})
}

func jobCauseKeys(b *Board) []string {
	var keys []string

	for _, c := range journaledCauses(b, jobRows(b)) {
		if strings.HasPrefix(c.key, "job:") {
			keys = append(keys, c.key)
		}
	}

	return keys
}

func jobCauseCount(b *Board) int {
	var n int

	causes := causesOf(b, jobRows(b))
	for i := range causes {
		if causes[i].Kind == causeJob {
			n++
		}
	}

	return n
}

func TestWakeAfterSleepNotStuck(t *testing.T) {
	t.Parallel()

	now := time.Now()
	b := newKeeper("").b
	b.scanned = now.Add(-11 * time.Hour)
	s := b.Jobs[dispatch.JobSessionUpkeep]
	s.next, s.Every = now.Add(-11*time.Hour), "1m"

	scanJobs(&b, now)

	if !s.Overdue || s.stuck || s.late != 0 {
		t.Fatalf("after the wake: overdue %v, stuck %v, late %v", s.Overdue, s.stuck, s.late)
	}

	if got := jobCauseKeys(&b); len(got) != 0 {
		t.Errorf("journaled job causes %v, want none", got)
	}

	if n := jobCauseCount(&b); n != 0 {
		t.Errorf("%d job causes after a wake, want none", n)
	}

	scanJobs(&b, now.Add(DefaultLimits().Heartbeat))

	if s.stuck {
		t.Error("the next scan after the wake counts the sleep")
	}
}

func TestStuckAfterThreePeriodsAwake(t *testing.T) {
	t.Parallel()

	const every = time.Minute

	start := time.Now()
	b := newKeeper("").b
	b.scanned = start
	s := b.Jobs[dispatch.JobSessionUpkeep]
	s.next, s.Every = start, every.String()

	now := start
	for now.Sub(start) < 3*every {
		now = now.Add(DefaultLimits().Heartbeat)
		scanJobs(&b, now)

		if s.stuck {
			t.Fatalf("stuck after %v, before 3 periods", now.Sub(start))
		}
	}

	now = now.Add(DefaultLimits().Heartbeat)
	scanJobs(&b, now)

	if !s.stuck {
		t.Fatalf("not stuck after %v, late %v", now.Sub(start), s.late)
	}

	if got, want := jobCauseKeys(&b), []string{"job:sessions"}; !reflect.DeepEqual(got, want) {
		t.Errorf("journaled job causes %v, want %v", got, want)
	}

	if n := jobCauseCount(&b); n != 1 {
		t.Errorf("%d job causes, want 1", n)
	}

	s.Running = true

	scanJobs(&b, now.Add(DefaultLimits().Heartbeat))

	if s.stuck || s.late != 0 {
		t.Errorf("a running job keeps late %v, stuck %v", s.late, s.stuck)
	}
}

func TestHeldSchedulerNotStuck(t *testing.T) {
	t.Parallel()

	const every = time.Minute

	k := newKeeper("")
	k.SetJobHold(func() (bool, time.Time) { return true, time.Time{} })
	k.Update(func(n *Board) {
		for _, id := range testIDs((*JobSpec).Scheduled) {
			n.Jobs[id].next, n.Jobs[id].Every = time.Now().Add(-time.Hour), every.String()
		}

		s := n.Jobs[dispatch.JobSessionUpkeep]
		s.Overdue, s.stuck, s.late = true, true, time.Hour
	})

	k.View(func(n *Board) {
		k.summarize(n)

		now := n.scanned
		for range 4 * int(every/DefaultLimits().Heartbeat) {
			now = now.Add(DefaultLimits().Heartbeat)
			scanJobs(n, now)
		}

		for _, id := range testIDs((*JobSpec).Scheduled) {
			if s := n.Jobs[id]; s.Overdue || s.stuck || s.late != 0 {
				t.Errorf("%s in a hold: overdue %v, stuck %v, late %v", id, s.Overdue, s.stuck, s.late)
			}
		}

		if got := jobCauseKeys(n); len(got) != 0 {
			t.Errorf("journaled job causes %v in a hold, want none", got)
		}

		if got := jobCauseCount(n); got != 0 {
			t.Errorf("%d job causes in a hold, want none", got)
		}
	})
}

func TestReleasedSchedulerStuckAgain(t *testing.T) {
	t.Parallel()

	const every = time.Minute

	released := time.Now()
	b := newKeeper("").b
	b.released = released
	b.scanned = released.Add(-DefaultLimits().Heartbeat)
	s := b.Jobs[dispatch.JobSessionUpkeep]
	s.next, s.Every = released.Add(-time.Hour), every.String()

	scanJobs(&b, released)

	if s.Overdue || s.stuck || s.late != 0 {
		t.Fatalf("at the release: overdue %v, stuck %v, late %v", s.Overdue, s.stuck, s.late)
	}

	now := released
	for now.Sub(released) < 3*every {
		now = now.Add(DefaultLimits().Heartbeat)
		scanJobs(&b, now)

		if want := now.Sub(released) > every; s.Overdue != want || s.stuck {
			t.Fatalf("%v after the release: overdue %v, want %v, stuck %v", now.Sub(released), s.Overdue, want, s.stuck)
		}
	}

	scanJobs(&b, now.Add(DefaultLimits().Heartbeat))

	if !s.stuck {
		t.Fatalf("not stuck after the release, late %v", s.late)
	}

	if got, want := jobCauseKeys(&b), []string{"job:sessions"}; !reflect.DeepEqual(got, want) {
		t.Errorf("journaled job causes %v, want %v", got, want)
	}
}

func TestUnseenHoldTrimsLate(t *testing.T) {
	t.Parallel()

	now := time.Now()
	b := newKeeper("").b
	b.scanned = now
	s := b.Jobs[dispatch.JobSessionUpkeep]
	s.next, s.Every, s.late, s.stuck = now.Add(-time.Hour), "1m", time.Hour, true
	b.released = now.Add(DefaultLimits().Heartbeat - time.Second)
	scanJobs(&b, now.Add(DefaultLimits().Heartbeat))

	if s.Overdue || s.stuck || s.late != time.Second {
		t.Errorf("after an unseen hold: overdue %v, stuck %v, late %v", s.Overdue, s.stuck, s.late)
	}
}

func TestSkippedTickNotOverdue(t *testing.T) {
	t.Parallel()

	const every = time.Minute

	k := newKeeper("")
	skipped := time.Now().Add(every)

	k.SetJobSkipped(func(string) time.Time { return skipped })
	k.Update(func(n *Board) {
		s := n.Jobs[dispatch.JobSessionUpkeep]
		s.next, s.Every = time.Now().Add(-time.Hour), every.String()
		s.Overdue, s.stuck, s.late = true, true, time.Hour
	})

	k.View(func(n *Board) {
		k.summarize(n)

		s := n.Jobs[dispatch.JobSessionUpkeep]
		if s.Overdue || s.stuck || s.late != 0 {
			t.Fatalf("after a skipped tick: overdue %v, stuck %v, late %v", s.Overdue, s.stuck, s.late)
		}

		scanJobs(n, skipped.Add(every+time.Second))

		if !s.Overdue {
			t.Error("a job not run past the skipped next is not overdue")
		}
	})
}

func TestFinishedClearsStuck(t *testing.T) {
	t.Parallel()

	k := newKeeper("")
	k.Update(func(n *Board) {
		n.Jobs[dispatch.JobSessionUpkeep].late, n.Jobs[dispatch.JobSessionUpkeep].stuck = time.Hour, true
	})
	k.Finished(dispatch.JobSessionUpkeep, nil, 24360230208*time.Nanosecond)

	k.View(func(n *Board) {
		if j := n.Jobs[dispatch.JobSessionUpkeep]; j.late != 0 || j.stuck || j.Every != "24s" {
			t.Errorf("finished job keeps late %v, stuck %v, every %q, want 24s", j.late, j.stuck, j.Every)
		}
	})
}

func TestStopHoldsEveryJobButTheDuringStopOnes(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.Update(func(n *Board) {
		n.Stop = &StopState{Since: 1}

		for _, id := range testIDs((*JobSpec).Scheduled) {
			n.Jobs[id].next = time.Now().Add(-time.Hour)
			n.Jobs[id].Every = "1m"
		}
	})

	b.View(func(n *Board) {
		b.summarize(n)

		for _, spec := range testJobs() {
			if !spec.Scheduled() {
				continue
			}

			if late := n.Jobs[spec.ID].Overdue; late != spec.DuringStop {
				t.Errorf("%s overdue %v during a stop, want %v", spec.ID, late, spec.DuringStop)
			}
		}
	})
}

func TestActionHeld(t *testing.T) {
	t.Parallel()

	old := time.Now().Add(-2 * DefaultLimits().ActionKept).Unix()
	n := &Board{
		man:      testMan,
		MRs:      []mrwatch.MROut{{URL: "u", SHA: "a"}},
		Releases: []release.Release{{URL: "r"}, {URL: "p", Tag: "v1", Prod: "manual"}},
	}

	tests := map[string]struct {
		a    Action
		url  string
		want bool
	}{
		"stage on same head": {Action{Cmd: "stage", State: "done", At: old, SHA: "a"}, "u", true},
		"rebase same head":   {Action{Cmd: "rebase", State: "done", At: old, SHA: "a"}, "u", true},
		"merge same head":    {Action{Cmd: "merge", State: "done", At: old, SHA: "a"}, "u", true},
		"head moved":         {Action{Cmd: "stage", State: "done", At: old, SHA: "b"}, "u", false},
		"failed":             {Action{Cmd: "stage", State: "failed", At: old, SHA: "a"}, "u", false},
		"MR gone":            {Action{Cmd: "stage", State: "done", At: old, SHA: "a"}, "gone", false},
		"tag still missing":  {Action{Cmd: "tag", State: "done", At: old}, "r", true},
		"tag arrived":        {Action{Cmd: "tag", State: "done", At: old}, "p", false},
		"prod still manual":  {Action{Cmd: "prod", State: "done", At: old}, "p", true},
		"prod played":        {Action{Cmd: "prod", State: "done", At: old}, "r", false},
	}

	for name, tt := range tests {
		if got := held(&tt.a, tt.url, n); got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

func TestBoardActionSHA(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.b.MRs = []mrwatch.MROut{{URL: "u", SHA: "a"}}
	b.Action("u", "stage", "queued", nil)
	b.Action("u", "stage", "running", nil)
	b.b.MRs[0].SHA = "b"
	b.Action("u", "stage", "done", nil)

	if got := b.b.Actions["u"]; got.SHA != "a" || got.State != "done" {
		t.Errorf("action %+v, want done on sha a", got)
	}
}

// journaled is a keeper whose failures go to a fresh database.
func journaled(t *testing.T) (*Keeper, *sql.DB) {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	b := newKeeper("")
	b.SetJournal(db)

	return b, db
}

func errorEvents(t *testing.T, db store.Querier) []journal.Event {
	t.Helper()

	events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{EventError}})
	if err != nil {
		t.Fatal(err)
	}

	return events
}

func TestAlertfListsWithoutJournal(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	path := filepath.Join(t.TempDir(), "patrol.log")
	b.SetLogger(slog.New(logs.NewHandler(logs.NewFile(path), slog.LevelInfo)))

	b.Alertf(t.Context(), "usage:work", "work account: %d%%", 91)

	recs := readRecords(t, path)
	if len(recs) != 1 || recs[0]["level"] != "WARN" || recs[0]["key"] != "usage:work" {
		t.Fatalf("records %v, want one WARN with the key", recs)
	}

	if src := fmt.Sprint(recs[0]["source"]); !strings.Contains(src, "board_internal_test.go") {
		t.Errorf("source %q, want the caller", src)
	}

	b.View(func(n *Board) {
		if p := n.Problems["usage:work"]; p == nil || !p.Alert || p.Text != "work account: 91%" {
			t.Errorf("problems %+v, want the alert", n.Problems)
		}
	})

	if events := errorEvents(t, db); len(events) != 0 {
		t.Errorf("events %+v, want none", events)
	}

	b.Dismiss("usage:work")
	b.View(func(n *Board) {
		if len(n.Problems) != 0 {
			t.Errorf("problems %+v after Dismiss", n.Problems)
		}
	})
}

func TestConfigPendingAlert(t *testing.T) {
	t.Parallel()

	b, _ := journaled(t)
	head := func() ([]web.Alert, []string) {
		d := &web.Dashboard{}

		b.View(func(n *Board) { dashboardHead(n, d) })

		return d.Alerts, d.ConfigPending
	}

	b.SetConfigPending([]string{"issues.cpus"})

	got, keys := head()
	if len(got) != 1 || got[0].ID != "" || !got[0].Notice || !strings.Contains(got[0].Text, "issues.cpus") {
		t.Fatalf("alerts %+v, want one notice without id naming the key", got)
	}

	if !slices.Equal(keys, []string{"issues.cpus"}) {
		t.Errorf("config_pending %v, want issues.cpus", keys)
	}

	b.SetConfigPending(nil)

	if got, keys = head(); len(got) != 0 || len(keys) != 0 {
		t.Errorf("alerts %+v and config_pending %v, want none", got, keys)
	}
}

func TestFailfRecordsOneEventPerFingerprint(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)

	for i := range 5 {
		b.Failf(t.Context(), "feed", "feed %d failed after %ds", i, i*7)
	}

	events := errorEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events %+v, want one", events)
	}

	want := `{"fingerprint":"` + journal.Fingerprint("feed 0 failed after 0s") + `","key":"feed","rule":""}`
	if e := events[0]; e.Text != "feed 0 failed after 0s" || e.Actor != "patrol" || string(e.Payload) != want {
		t.Errorf("event %+v, want payload %s", e, want)
	}
}

var errTimedOut = errors.New("timed out")

func TestPublishTimeoutRaisesAfterGrace(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	path := filepath.Join(t.TempDir(), "patrol.log")
	b.SetLogger(slog.New(logs.NewHandler(logs.NewFile(path), slog.LevelInfo)))

	var fail error

	b.describe = func(context.Context, string) error { return fail }
	timeout := fmt.Errorf("write request: %w", os.ErrDeadlineExceeded)

	publish := func(err error) {
		fail = err

		b.describeSide(t.Context(), "side")
	}
	check := func(step string, warns, errs, events int, listed bool) {
		t.Helper()

		levels := map[any]int{}

		for _, r := range readRecords(t, path) {
			if r["key"] == "publish" {
				levels[r["level"]]++
			}
		}

		if levels["WARN"] != warns || levels["ERROR"] != errs {
			t.Errorf("%s: records %v, want %d WARN and %d ERROR", step, levels, warns, errs)
		}

		got := errorEvents(t, db)
		if len(got) != events {
			t.Errorf("%s: events %+v, want %d", step, got, events)
		}

		for _, e := range got {
			if !strings.Contains(string(e.Payload), `"key":"publish"`) {
				t.Errorf("%s: event payload %s, want key publish", step, e.Payload)
			}
		}

		b.View(func(n *Board) {
			if (n.Problems["publish"] != nil) != listed || len(n.Problems) > 1 {
				t.Errorf("%s: problems %+v, want publish listed: %v", step, n.Problems, listed)
			}
		})
	}

	publish(timeout)
	publish(nil)
	check("one timeout", 1, 0, 0, false)

	publish(timeout)

	b.slowSince = b.slowSince.Add(-publishGrace)

	publish(timeout)
	check("past grace", 2, 1, 1, true)

	b.View(func(n *Board) { n.Problems["publish"].At = 0 })
	publish(timeout)
	check("raised streak", 3, 1, 1, true)

	b.View(func(n *Board) {
		if p := n.Problems["publish"]; p == nil || p.At == 0 {
			t.Errorf("problem %+v, want it refreshed", p)
		}
	})

	publish(nil)
	b.Dismiss("publish")
	publish(timeout)
	check("new streak", 4, 1, 1, false)

	publish(nil)
	publish(errTimedOut)
	check("other error", 4, 2, 2, true)
}

func TestPublishJournalsJobOnce(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.saved = filepath.Join(t.TempDir(), "patrol.json")
	b.describe = func(context.Context, string) error { return nil }
	b.Update(func(n *Board) { n.Jobs[dispatch.JobSessionUpkeep] = &JobState{} })
	b.Finished(dispatch.JobSessionUpkeep, fmt.Errorf("%w after 2m", errTimedOut), time.Minute)

	b.publishOnce(t.Context(), 1, "", "")
	b.publishOnce(t.Context(), 2, "", "")
	b.Finished(dispatch.JobSessionUpkeep, fmt.Errorf("%w after 5m", errTimedOut), time.Minute)
	b.publishOnce(t.Context(), 3, "", "")

	events := errorEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events %+v, want one", events)
	}

	want := `{"fingerprint":"` + journal.Fingerprint("Sessions: timed out after 2m") + `","key":"job:sessions","rule":"job"}`
	if string(events[0].Payload) != want {
		t.Errorf("payload %s, want %s", events[0].Payload, want)
	}
}

func TestPublishSidebarRows(t *testing.T) {
	t.Parallel()

	b, _ := journaled(t)
	b.saved = filepath.Join(t.TempDir(), "patrol.json")

	var got string

	b.describe = func(_ context.Context, d string) error {
		got = d

		return nil
	}

	b.publishOnce(t.Context(), 1, "", "")

	if strings.Contains(got, `"features"`) {
		t.Errorf("sidebar %s holds features with no source", got)
	}

	b.SetSidebarRows(func(context.Context) []features.SidebarRow {
		return []features.SidebarRow{{Feature: "dotfiles", Tone: features.ToneWork, Text: "syncing", Command: "dotfiles-sync"}}
	})
	b.publishOnce(t.Context(), 2, "", "")

	want := `"features":[{"feature":"dotfiles","tone":"work","text":"syncing","command":"dotfiles-sync"}]`
	if !strings.Contains(got, want) {
		t.Errorf("sidebar %s lacks %s", got, want)
	}

	b.Update(func(n *Board) {
		n.Features = []web.FeatureRow{{Name: "dotfiles", Live: true, Sidebar: web.SidebarHidden}}
	})
	b.publishOnce(t.Context(), 3, "", "")

	if strings.Contains(got, `"features"`) {
		t.Errorf("sidebar %s, want dotfiles hidden without its rows", got)
	}

	b.SetSidebarRows(func(context.Context) []features.SidebarRow {
		return []features.SidebarRow{{Feature: "dotfiles", Text: "block row"}, {Feature: "dotfiles", Text: "added row", Entry: true}}
	})
	b.publishOnce(t.Context(), 3, "", "")

	if strings.Contains(got, `"block row"`) || !strings.Contains(got, `"added row"`) {
		t.Errorf("sidebar %s, want a hidden feature's entry without its block row", got)
	}

	b.SetSidebarRows(func(context.Context) []features.SidebarRow {
		return []features.SidebarRow{{Feature: "backups", Text: "paged", Route: "patrol/feature/backups", OnPage: true}}
	})

	for _, c := range []struct {
		page  string
		shown bool
	}{
		{page: "patrol/feature/backups/runs", shown: true},
		{page: "patrol/feature/backups-old"},
		{page: "tasks"},
		{page: "patrol/feature/backups", shown: true},
	} {
		b.Update(func(n *Board) { n.Page = c.page })
		b.publishOnce(t.Context(), 4, "", "")

		if strings.Contains(got, `"paged"`) != c.shown {
			t.Errorf("%+v: sidebar %s", c, got)
		}
	}

	b.SetSidebarRows(func(context.Context) []features.SidebarRow { return nil })
	b.publishOnce(t.Context(), 5, "", "")

	if strings.Contains(got, `"features"`) {
		t.Errorf("sidebar %s holds features with no rows", got)
	}
}

func TestFailfCheckKeyNotJournaled(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.saved = filepath.Join(t.TempDir(), "patrol.json")
	b.describe = func(context.Context, string) error { return nil }

	b.Failf(t.Context(), "check:warn", "check warn: down")
	b.Failf(t.Context(), "feed", "disk full")

	b.View(func(n *Board) {
		if n.Problems["check:warn"] == nil {
			t.Errorf("problems %+v lack the check problem", n.Problems)
		}
	})

	if events := errorEvents(t, db); len(events) != 1 || !strings.Contains(string(events[0].Payload), `"key":"feed"`) {
		t.Fatalf("events %+v, want the feed one alone", events)
	}

	b.publishOnce(t.Context(), 1, "", "")
	b.publishOnce(t.Context(), 2, "", "")

	if got := len(errorEvents(t, db)); got != 2 {
		t.Errorf("events %d after publish, want 2: the unclaimed check problem once, feed not again", got)
	}

	held, hdb := journaled(t)
	held.saved = filepath.Join(t.TempDir(), "patrol.json")
	held.describe = func(context.Context, string) error { return nil }
	held.Update(func(n *Board) {
		n.Checks = []web.CheckRow{{Name: "work-net", State: "down"}}
		n.Features = []web.FeatureRow{{Name: "tasks", Holder: "work-net"}}
	})
	held.Failf(t.Context(), "check:work-net", "check work-net: down")
	held.publishOnce(t.Context(), 1, "", "")

	if got := len(errorEvents(t, hdb)); got != 0 {
		t.Errorf("events %d for a claimed check problem, want 0", got)
	}
}

func TestFailfNewTextUnderKnownKey(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.Failf(t.Context(), "feed", "disk full")
	b.Failf(t.Context(), "feed", "socket closed")

	if got := len(errorEvents(t, db)); got != 2 {
		t.Errorf("events %d, want 2", got)
	}

	b.View(func(n *Board) {
		if p := n.Problems["feed"]; len(n.Problems) != 1 || p.Count != 2 || p.Text != "socket closed" {
			t.Errorf("problems %+v", n.Problems)
		}
	})
}

func TestFailfAlternatingErrors(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)

	for i := range 6 {
		b.Failf(t.Context(), "feed", "%s", []string{"disk full", "socket closed"}[i%2])
	}

	if got := len(errorEvents(t, db)); got != 2 {
		t.Errorf("events %d, want 2", got)
	}
}

func TestRecordErrorSurvivesRestart(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.Failf(t.Context(), "feed", "disk full")

	again := newKeeper("")
	again.SetJournal(db)
	again.Failf(t.Context(), "feed", "disk full")
	again.Errorf(t.Context(), "feed", "disk full")

	if got := len(errorEvents(t, db)); got != 1 {
		t.Errorf("events %d, want 1", got)
	}
}

func TestRecordErrorWithinWindowWritesOnce(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.Errorf(t.Context(), "feed", "disk full")

	old := time.Now().Add(-DefaultLimits().SeenFor + time.Hour).Unix()
	if _, err := db.ExecContext(t.Context(), `UPDATE event SET at = ?`, old); err != nil {
		t.Fatal(err)
	}

	b.Errorf(t.Context(), "feed", "disk full")

	again := newKeeper("")
	again.SetJournal(db)
	again.Errorf(t.Context(), "feed", "disk full")

	if got := len(errorEvents(t, db)); got != 1 {
		t.Errorf("events %d, want 1", got)
	}
}

func TestRecordErrorAfterWindowWritesAgain(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.Errorf(t.Context(), "feed", "disk full")

	old := time.Now().Add(-DefaultLimits().SeenFor - time.Hour).Unix()
	if _, err := db.ExecContext(t.Context(), `UPDATE event SET at = ?`, old); err != nil {
		t.Fatal(err)
	}

	b.errMu.Lock()
	for pair := range b.errSeen {
		b.errSeen[pair] = time.Unix(old, 0)
	}
	b.errMu.Unlock()

	b.Errorf(t.Context(), "feed", "disk full")
	b.Errorf(t.Context(), "feed", "disk full")

	events := errorEvents(t, db)
	if len(events) != 2 {
		t.Fatalf("events %+v, want two", events)
	}

	var first, second struct {
		Previous int64 `json:"previous"`
	}

	if err := json.Unmarshal(events[0].Payload, &first); err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(events[1].Payload, &second); err != nil {
		t.Fatal(err)
	}

	if first.Previous != 0 || second.Previous != old {
		t.Errorf("previous %d then %d, want 0 then %d", first.Previous, second.Previous, old)
	}
}

func TestErrorfRecordsWithoutProblem(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	b.Errorf(t.Context(), "sidebar", "sidebar %d: gone", 3)
	b.Errorf(t.Context(), "sidebar", "sidebar %d: gone", 4)

	if got := len(errorEvents(t, db)); got != 1 {
		t.Errorf("events %d, want 1", got)
	}

	b.View(func(n *Board) {
		if len(n.Problems) != 0 {
			t.Errorf("problems %+v, want none", n.Problems)
		}
	})
}

func TestBoardSchemaMute(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	path := filepath.Join(t.TempDir(), "patrol.log")
	b.SetLog(path)

	logged := func() string {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}

		return string(data)
	}
	problems := func() (n int) {
		b.View(func(v *Board) { n = len(v.Problems) })

		return n
	}

	b.MuteSchema(true)
	b.Errorf(t.Context(), "runner-tick", "runner: no such column: hold")
	b.ErrorfFor(t.Context(), "runner-take", 1, "KEY-1", "take: no such table: item_hold")
	b.Failf(t.Context(), "job:sessions", "sessions: no such column: hold")
	b.Sayf("reviews: no such table: item_hold")

	if got := logged(); got != "" || len(errorEvents(t, db)) != 0 || problems() != 0 {
		t.Fatalf("muted: log %q, %d events, %d problems", got, len(errorEvents(t, db)), problems())
	}

	b.Errorf(t.Context(), "feed", "disk full")

	if !strings.Contains(logged(), "disk full") || len(errorEvents(t, db)) != 1 {
		t.Fatalf("muted, another error: log %q, %d events", logged(), len(errorEvents(t, db)))
	}

	b.MuteSchema(false)
	b.Errorf(t.Context(), "runner-tick", "runner: no such column: hold")

	if !strings.Contains(logged(), "no such column") || len(errorEvents(t, db)) != 2 {
		t.Errorf("unmuted: log %q, %d events", logged(), len(errorEvents(t, db)))
	}
}

// failOnce is a Querier whose next write fails, or with failRow its next one-row query.
type failOnce struct {
	store.Querier

	fail, failRow atomic.Bool
}

func (f *failOnce) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if f.failRow.CompareAndSwap(true, false) {
		var cancel context.CancelFunc

		ctx, cancel = context.WithCancel(ctx)
		cancel()
	}

	return f.Querier.QueryRowContext(ctx, query, args...)
}

func logHolds(t *testing.T, path string, wants ...string) {
	t.Helper()

	log, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range wants {
		if !strings.Contains(string(log), want) {
			t.Errorf("log %s, want %q", log, want)
		}
	}
}

func TestPendingErrorRetried(t *testing.T) {
	t.Parallel()

	for name, arm := range map[string]func(*failOnce){
		"look up": func(q *failOnce) { q.failRow.Store(true) },
		"record":  func(q *failOnce) { q.fail.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b, db := journaled(t)
			q := &failOnce{Querier: db}
			b.SetJournal(q)

			path := filepath.Join(t.TempDir(), "patrol.log")
			b.SetLogger(slog.New(logs.NewHandler(logs.NewFile(path), slog.LevelWarn)))
			arm(q)

			b.PageError(t.Context(), "page:k", "boom", "route: #/\nat x")

			if got := len(errorEvents(t, db)); got != 0 {
				t.Fatalf("events %d after a failure, want 0", got)
			}

			logHolds(t, path, "journal patrol.error of page:k: ", name, `"key":"page:k"`)

			b.retryErrors()
			b.retryErrors()
			b.PageError(t.Context(), "page:k", "boom", "route: #/\nat x")

			events := errorEvents(t, db)
			if len(events) != 1 {
				t.Fatalf("events %d, want 1", len(events))
			}

			var p struct {
				Key         string `json:"key"`
				Fingerprint string `json:"fingerprint"`
			}
			if err := json.Unmarshal(events[0].Payload, &p); err != nil {
				t.Fatal(err)
			}

			if want := journal.Fingerprint("page: boom\nat x"); p.Key != "page:k" || p.Fingerprint != want {
				t.Errorf("key %q fingerprint %q, want page:k and %q", p.Key, p.Fingerprint, want)
			}

			if want := "page: boom\nroute: #/\nat x"; events[0].Text != want {
				t.Errorf("text %q, want %q", events[0].Text, want)
			}
		})
	}
}

var errWrite = errors.New("disk I/O error")

func (f *failOnce) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if f.fail.CompareAndSwap(true, false) {
		return nil, errWrite
	}

	return f.Querier.ExecContext(ctx, query, args...)
}

func TestRecordErrorRetriesAfterFailedWrite(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	q := &failOnce{Querier: db}
	b.SetJournal(q)
	q.fail.Store(true)

	b.recordError(t.Context(), "feed", "disk full", "", 0, "", false)

	if got := len(errorEvents(t, db)); got != 0 {
		t.Fatalf("events %d after a failed write, want 0", got)
	}

	b.View(func(n *Board) {
		if len(n.Problems) != 0 {
			t.Errorf("a failed write listed %+v", n.Problems)
		}
	})

	b.recordError(t.Context(), "feed", "disk full", "", 0, "", false)
	b.recordError(t.Context(), "feed", "disk full", "", 0, "", false)

	if got := len(errorEvents(t, db)); got != 1 {
		t.Errorf("events %d after the repeat, want 1", got)
	}
}

func TestPageErrorFingerprintSkipsRouteAndTrail(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)
	stack := strings.Repeat("at x\n", pageIdentityCap)

	// The second report's longer lead leaves less of the stack under web's cap.
	b.PageError(t.Context(), "page:k", "boom", "route: #/\n"+stack)
	b.PageError(t.Context(), "page:k", "boom", "route: #/issues\nmeasured: Fold×2, ChipLine×1\n"+stack[:pageIdentityCap+10])
	b.PageError(t.Context(), "page:k", "boom", "route: #/\ncommits: last 60; own update: Looper×50\n"+stack)
	b.PageError(t.Context(), "page:k", "boom",
		"route: #/issues\nmeasured: Fold×2\ncommits: last 7; other renders: Child×3\n"+stack)

	events := errorEvents(t, db)
	if len(events) != 1 {
		t.Fatalf("events %d, want 1", len(events))
	}

	if !strings.HasPrefix(events[0].Text, "page: boom\nroute: #/\nat x") {
		t.Errorf("text %.60q, want the whole report", events[0].Text)
	}

	b.PageError(t.Context(), "page:k", "boom", "route: #/\nat y")

	if got := len(errorEvents(t, db)); got != 2 {
		t.Errorf("events %d after another stack, want 2", got)
	}
}

func TestRecordErrorCarriesItem(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)

	b.ErrorfFor(t.Context(), "runner-take", 42, "KEY-1", "foreman #42 take: boom")
	b.Errorf(t.Context(), "runner-tick", "runner: boom")

	got := map[string]journal.Event{}

	for _, e := range errorEvents(t, db) {
		var p struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatal(err)
		}

		got[p.Key] = e
	}

	if e := got["runner-take"]; e.Item != 42 || e.Task != "KEY-1" {
		t.Errorf("runner-take item %d task %q, want 42 and KEY-1", e.Item, e.Task)
	}

	if e := got["runner-tick"]; e.Item != 0 || e.Task != "" {
		t.Errorf("runner-tick item %d task %q, want none", e.Item, e.Task)
	}
}

func TestRecordErrorRule(t *testing.T) {
	t.Parallel()

	b, db := journaled(t)

	b.Errorf(t.Context(), "feed", "disk full")
	b.recordError(t.Context(), "job:sessions", "sessions: boom", "job", 0, "", true)

	rules, overdue, events := map[string]string{}, map[string]bool{}, errorEvents(t, db)

	for i := range events {
		var p struct {
			Key     string `json:"key"`
			Rule    string `json:"rule"`
			Overdue bool   `json:"overdue"`
		}
		if err := json.Unmarshal(events[i].Payload, &p); err != nil {
			t.Fatal(err)
		}

		rules[p.Key], overdue[p.Key] = p.Rule, p.Overdue
	}

	if want := map[string]string{"feed": "", "job:sessions": "job"}; !reflect.DeepEqual(rules, want) {
		t.Errorf("rules %v, want %v", rules, want)
	}

	if want := map[string]bool{"feed": false, "job:sessions": true}; !reflect.DeepEqual(overdue, want) {
		t.Errorf("overdue %v, want %v", overdue, want)
	}
}

func TestKeeperAddJobs(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	tick := JobSpec{ID: "sample/tick", Class: JobClassLocal, Label: "Tick", Does: []string{"one", "two"}}
	loop := JobSpec{ID: "sample/loop", Class: JobClassLoop, Label: "Loop"}

	b.AddJobs([]JobSpec{tick, loop, tick})
	b.Started(tick.ID)
	b.Finished(tick.ID, nil, time.Minute)

	b.View(func(n *Board) {
		if n.Jobs[tick.ID] == nil || n.Jobs[tick.ID].Running || n.Jobs[tick.ID].Every != "1m0s" {
			t.Errorf("the added job's state: %+v", n.Jobs[tick.ID])
		}

		if n.Jobs[loop.ID] != nil {
			t.Error("a loop got a job state")
		}

		if got := slices.IndexFunc(n.jobs, func(s JobSpec) bool { return s.ID == tick.ID }); got < len(testJobs()) {
			t.Errorf("the added job is at %d, want after the %d first", got, len(testJobs()))
		}

		if count := len(n.jobs) - len(testJobs()); count != 2 {
			t.Errorf("%d jobs added, want 2: a repeat enters once", count)
		}
	})
}

func TestFailfWithoutJournal(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	b.Failf(t.Context(), "feed", "disk full")
	b.Failf(t.Context(), "feed", "disk full")

	b.View(func(n *Board) {
		if p := n.Problems["feed"]; p == nil || p.Count != 2 || p.Text != "disk full" {
			t.Errorf("problems %+v", n.Problems)
		}
	})
}

var errGarageLink = errors.New("db down")

func TestSidebarGarageFromLink(t *testing.T) {
	t.Parallel()

	b, _ := journaled(t)
	b.saved = filepath.Join(t.TempDir(), "patrol.json")

	var got string

	b.describe = func(_ context.Context, d string) error {
		got = d

		return nil
	}

	b.Update(func(n *Board) {
		n.Problems = map[string]*Problem{"pipe-7": {Text: "pipe broke", At: time.Now().Unix()}}
	})

	b.publishOnce(t.Context(), 1, "", "")

	if !strings.Contains(got, `"garage":[{"kind":"new","n":1}]`) {
		t.Errorf("no link: sidebar %s, want one new", got)
	}

	b.SetGarageLink(func(_ context.Context, d *web.Dashboard) error {
		d.Causes[0].Group = groupFine

		return nil
	})
	b.publishOnce(t.Context(), 2, "", "")

	if !strings.Contains(got, `"garage":[{"kind":"fine","n":1}]`) {
		t.Errorf("link: sidebar %s, want one fine", got)
	}

	b.SetGarageLink(func(_ context.Context, d *web.Dashboard) error {
		d.Causes = nil

		return errGarageLink
	})
	b.publishOnce(t.Context(), 3, "", "")

	if !strings.Contains(got, `"garage":[{"kind":"new","n":1}]`) {
		t.Errorf("failing link: sidebar %s, want one new", got)
	}
}
