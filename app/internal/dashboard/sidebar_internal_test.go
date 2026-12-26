package dashboard

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/repotest"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func syncFacts() []web.RepoFact {
	return []web.RepoFact{
		{Repo: "patrol", Path: "/r/patrol", Worktrees: []web.WorktreeFact{
			{Path: "/r/patrol/_work/issues/lanes/i1", Owner: "issue", Ref: "1"},
			{Path: "/r/patrol/_work/spare"},
		}},
		{Repo: "grp/svc", Path: "/r/grp/svc", Worktrees: []web.WorktreeFact{
			{Path: "/r/grp/svc/.claude/worktrees/AB-1-api", Owner: "part", Ref: "4"},
			{Path: "/r/grp/svc/.claude/worktrees/stray"},
			{Path: "/r/grp/svc/.claude/worktrees/with space"},
		}},
		{Repo: "grp/broken", Path: "/r/grp/broken", Error: "not a git repository"},
		{Repo: "grp/spaced", Path: "/r/grp/with space"},
		{Repo: "grp/missing", Path: "/r/grp/missing", NoCheckout: true},
	}
}

func TestFillMergeBlocked(t *testing.T) {
	t.Parallel()

	const (
		url     = "https://git.example/g/r/-/merge_requests/1"
		running = "https://git.example/g/r/-/merge_requests/3"
	)

	n := &Board{
		man: testMan,
		PartRows: map[string][]SidePart{"K-1": {
			{ID: 1, Step: labelAwaitMerge, MR: url},
			{ID: 2, Step: "code", MR: url},
			{ID: 3, Step: labelAwaitMerge, MR: "https://git.example/g/r/-/merge_requests/2"},
			{ID: 4, Step: labelAwaitMerge},
			{ID: 5, Step: labelAwaitMerge, MR: running},
		}},
		MRs: []mrwatch.MROut{
			{URL: url, MergeStatus: "discussions_not_resolved", Unresolved: 4},
			{URL: running, Pipeline: new("running")},
		},
	}

	var row sideTask

	row.fill(n, &tasks.Task{Key: "K-1"}, 0)

	got := make([]string, len(row.PartRows))
	for k, p := range row.PartRows {
		got[k] = p.Blocked
	}

	if want := []string{"no approval · 4 open threads", "", "", "", "ci"}; !slices.Equal(got, want) {
		t.Errorf("blocked %q, want %q", got, want)
	}

	if tone := row.PartRows[4].Tone; tone != features.ToneWork {
		t.Errorf("tone %q, want %q", tone, features.ToneWork)
	}

	if b := n.PartRows["K-1"][0].Blocked; b != "" {
		t.Errorf("board rows mutated: %q", b)
	}
}

func TestSidebarProdDeploy(t *testing.T) {
	t.Parallel()

	const url = "https://git.example/g/r/-/merge_requests/1"

	waits := release.Release{Key: "K-1", URL: url, Tag: "v1.2.0", Prod: release.ProdManual}
	untagged, deployed, foreign := waits, waits, waits
	untagged.Tag, deployed.Prod, foreign.Key = "", "success", "K-2"
	marked := SidePart{ID: 1, Step: labelProdWaits, Class: ClassYou, MR: url}
	open := SidePart{ID: 1, Step: labelAwaitMerge, MR: url}

	for _, c := range []struct {
		name            string
		release         release.Release
		parts           []SidePart
		want            []SidePart
		deploy, visible bool
	}{
		{"a part holds the MR", waits, []SidePart{open}, []SidePart{marked}, false, true},
		{"no part holds the MR", waits, nil, nil, true, true},
		{"untagged", untagged, []SidePart{open}, []SidePart{open}, false, false},
		{"not manual", deployed, []SidePart{open}, []SidePart{open}, false, false},
		{"another task", foreign, []SidePart{open}, []SidePart{open}, false, false},
	} {
		stage := "research"
		n := &Board{man: testMan, PartRows: map[string][]SidePart{"K-1": c.parts}, Releases: []release.Release{c.release}}

		var row sideTask

		row.fill(n, &tasks.Task{Key: "K-1", Stage: &stage, PlannerRan: true}, 0)

		if !slices.Equal(row.PartRows, c.want) || row.Deploy != c.deploy {
			t.Errorf("%s: parts %+v deploy %t, want %+v %t", c.name, row.PartRows, row.Deploy, c.want, c.deploy)
		}

		if c.visible && (!row.Visible || row.Idle) {
			t.Errorf("%s: visible %t idle %t", c.name, row.Visible, row.Idle)
		}

		if c.parts == nil {
			continue
		}

		if n.PartRows["K-1"][0] != open {
			t.Errorf("%s: board rows mutated: %+v", c.name, n.PartRows["K-1"][0])
		}
	}
}

func TestSyncTargets(t *testing.T) {
	t.Parallel()

	want := []SyncTarget{
		{Path: "/r/patrol/_work/spare", Kind: SyncWorktree, Repo: "patrol"},
		{Path: "/r/grp/svc", Kind: SyncCheckout, Repo: "grp/svc"},
		{Path: "/r/grp/svc/.claude/worktrees/stray", Kind: SyncWorktree, Repo: "grp/svc"},
	}

	if got := SyncTargets(syncFacts()); !slices.Equal(got, want) {
		t.Errorf("targets %v, want %v", got, want)
	}
}

func TestLeaderRows(t *testing.T) {
	t.Parallel()

	stop := features.SidebarAction{Label: "Stop intake", Icon: features.ActionPause, Command: "intake steward off"}
	start := features.SidebarAction{Label: "Start intake", Icon: features.ActionPlay, Command: "intake steward on"}

	for name, c := range map[string]struct {
		leader SideLeader
		tone   string
		signs  []features.SidebarSign
		sub    string
		item   features.SidebarAction
	}{
		"idle": {SideLeader{On: true}, features.ToneIdle, nil, "", stop},
		"held over asking": {SideLeader{On: true, Held: 2, Asking: 1, AskingIDs: []int64{5}, Queued: 3, Stuck: []SideStuck{{ID: 7}, {ID: 8}}},
			features.ToneFail, []features.SidebarSign{{Kind: features.SignHeld, Count: 2}, {Kind: features.SignQueued, Count: 3}}, "#7", stop},
		"asking over busy": {SideLeader{On: true, Asking: 4, Busy: 2, AskingIDs: []int64{1, 2, 3, 4}},
			features.ToneYou, []features.SidebarSign{{Kind: features.SignAsks, Count: 4}}, "#1 #2 #3 +1", stop},
		"busy":    {SideLeader{On: true, Busy: 2}, features.ToneWork, []features.SidebarSign{{Kind: features.SignWork, Count: 2}}, "", stop},
		"running": {SideLeader{On: true, Running: true}, features.ToneWork, nil, "", stop},
		"intake off": {SideLeader{Queued: 1}, features.ToneIdle,
			[]features.SidebarSign{{Kind: features.SignPaused}, {Kind: features.SignQueued, Count: 1}}, "", start},
	} {
		c.leader.Role = leader.Steward

		want := []features.SidebarRow{{Key: "l:steward", Shape: features.RowLeader, Tone: c.tone, Text: "Issues", Route: "issues", Signs: c.signs,
			Sub: c.sub, Menu: []features.SidebarAction{c.item}}}
		if got := IssueRows(&Board{Leaders: []SideLeader{c.leader}}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}
}

func TestLeaderRowNotLive(t *testing.T) {
	t.Parallel()

	for name, l := range map[string]SideLeader{
		"held":   {Held: 1, Stuck: []SideStuck{{ID: 7}}},
		"asking": {Asking: 2, AskingIDs: []int64{1, 2}},
	} {
		l.Role, l.On, l.Queued = leader.Foreman, true, 3
		n := &Board{man: testMan, Leaders: []SideLeader{l}, Features: []web.FeatureRow{{Name: "tasks"}}}

		got := leaderRow(n, leader.Foreman, tasksRoute, "Tasks")
		if got.Tone != features.ToneIdle || got.Sub != "" || len(got.Menu) != 1 ||
			!reflect.DeepEqual(got.Signs, []features.SidebarSign{{Kind: features.SignQueued, Count: 3}}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A leader's row stands alone while its intake is off or its feature is not live; before the first items pass the block shows.
func TestLeaderRowAlone(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		leaders  []SideLeader
		features []web.FeatureRow
		alone    bool
	}{
		"no state yet": {},
		"intake on":    {leaders: []SideLeader{{Role: leader.Foreman, On: true}, {Role: leader.Inspector, On: true}}},
		"intake off":   {leaders: []SideLeader{{Role: leader.Foreman}, {Role: leader.Inspector}}, alone: true},
		"not live":     {features: []web.FeatureRow{{Name: "tasks"}, {Name: "reviews"}}, alone: true},
		"not ready":    {features: []web.FeatureRow{{Name: "tasks", Live: true}, {Name: "reviews", Live: true}}},
	} {
		n := &Board{man: testMan, Leaders: c.leaders, Features: c.features, Reviews: []Review{{ID: "r1", Status: ReviewNew}},
			Tasks: []tasks.Task{{Key: "A-1", Stage: new(tasks.StageDesign)}}}

		for feature, rows := range map[string][]features.SidebarRow{"tasks": TaskRows(n), "reviews": ReviewRows(n)} {
			if got := len(rows) == 1; got != c.alone {
				t.Errorf("%s: %s rows %+v, want the leader alone %t", name, feature, rows, c.alone)
			}
		}
	}
}

func TestTaskRows(t *testing.T) {
	t.Parallel()

	code := SidePart{ID: 1, Name: "api", Repo: "grp/api", Branch: "A-9-api", Step: tracker.StepCode, Class: ClassWork}
	team := SidePart{ID: 2, Name: "web", Step: tracker.StepTeamReview, Class: ClassAway}
	merge := SidePart{ID: 3, Name: "docs", Step: labelAwaitMerge, Class: ClassAfter, MR: "https://git.example/g/r/-/merge_requests/1"}
	asks := SidePart{ID: 4, Name: "ops", Step: "asks you", Class: ClassYou}
	stalled := SidePart{ID: 5, Name: "ci", Step: tracker.StepPlan, Class: ClassStalled}

	draft := SidePart{ID: 6, Name: "app", Step: tracker.StepTeamReview, Class: ClassAway, MR: "https://git.example/g/r/-/merge_requests/2"}

	replies := SidePart{ID: 7, Name: "post", Step: tracker.StepTeamReview, Class: ClassYou, MR: "https://git.example/g/r/-/merge_requests/3"}

	n := &Board{man: testMan, Browse: "https://x/browse/",
		Tasks: []tasks.Task{
			{Key: "A-10", Stage: new(tasks.StageParts)},
			{Key: "A-9", Stage: new(tasks.StageParts), Planner: true},
			{Key: "B-1", Stage: new(tasks.StageParts), Stopped: true},
			{Key: "B-2", Stage: new(tasks.StageResearch), Chat: "chat-B-2"},
			{Key: "B-3", Stage: new(tasks.StageResearch)},
			{Key: "B-4", Stage: new(tasks.StageParts), Asks: true},
			{Key: "C-1", Stage: new(tasks.StageParts), Epic: true, Led: true, Children: []tasks.EpicChild{
				{Key: "C-2", Status: "Released"}, {Key: "C-3", BlockedBy: []string{"C-4"}}, {Key: "C-4"}, {Key: "C-5"}}},
		},
		Statuses: tasktracker.Statuses{Done: []string{"Released"}},
		PartAsks: map[string]int{"B-4": 1},
		PartRows: map[string][]SidePart{"A-9": {code, team, merge, stalled}, "A-10": {team, draft}, "B-1": {code}, "B-4": {asks, replies}},
		MRs:      []mrwatch.MROut{{URL: merge.MR}, {URL: draft.MR, Draft: true}, {URL: replies.MR, Reviewers: []string{"ann"}}},
		Sessions: []session.Session{{Name: "A-9", Kind: session.KindPlanner, Task: "A-9", Workspace: "WS-9", Surface: "S-9"},
			{Name: "chat-1", Kind: session.KindChat, Workspace: "WS-9", Surface: "S-1"},
			{Name: "chat-B-2", Kind: session.KindChat, Task: "B-2", Workspace: "WS-C", Surface: "S-C"}, {Name: "B-4", Kind: session.KindPlanner, Task: "B-4"}}}

	lines := func(rows []features.SidebarRow) (out []string) {
		for i := range rows {
			r := &rows[i]
			line := strings.Join([]string{r.Key, r.Shape, r.Tone, r.Text, r.Status, r.Sub, r.Route}, "|")

			if w := r.Workspace; w != nil {
				line += "|" + w.ID + "," + w.Mode + "," + w.Stop

				if w.Surface != "" {
					line += "," + w.Surface
				}
			}

			if len(r.Right) > 0 {
				line += fmt.Sprintf("|%v", r.Right)
			}

			out = append(out, line)
		}

		return out
	}

	head := "l:foreman|leader|idle|Tasks|||tasks"
	shown := []string{head, "t:A-9|task|work|A-9|||task/A-9|WS-9,bell,A-9,S-9", "p:2|part|team|web|team-review||task/A-9/part/2",
		"p:3|part|team|docs|no approval||task/A-9/part/3", "p:5|part|fail|ci|plan||task/A-9/part/5",
		"t:A-10|task|idle|A-10|||task/A-10|,,A-10", "p:2|part|team|web|team-review||task/A-10/part/2",
		"p:6|part|you|app|MR draft||task/A-10/part/6",
		"t:B-2|task|work|B-2|||task/B-2|,,B-2", "x:chat-B-2|||Research chat|||task/B-2|WS-C,row,",
		"t:B-4|task|you|B-4|||task/B-4|,,B-4|[{asks you you}]", "p:4|part|you|ops|asks you||task/B-4/part/4",
		"p:7|part|you|post|team-review||task/B-4/part/7",
		"t:C-1|task|idle|C-1|||task/C-1|,,C-1|[{1/4 idle} {next 4 idle}]"}

	if got := lines(shownRows(n, TaskRows(n), "")); !slices.Equal(got, shown) {
		t.Errorf("rows\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(shown, "\n     "))
	}

	if got := sharedTab(n, taskSession(n, session.KindChat, "B-2"), "WS-C"); got != "S-C" {
		t.Errorf("tab of a chat in patrol's workspace %q, want S-C", got)
	}

	for page, want := range map[string][]string{
		"task/A-9":        {"p:1|part|work|api|code||task/A-9/part/1"},
		"task/A-9/part/1": {"p:1|part|work|api|code||task/A-9/part/1"},
		"task/B-1":        {"t:B-1|task|idle|B-1|||task/B-1|,,B-1", "p:1|part|work|api|code||task/B-1/part/1"},
		"task/B-3":        {"t:B-3|task|work|B-3|||task/B-3|,,B-3"},
		"tasks":           nil,
	} {
		got := slices.DeleteFunc(lines(shownRows(n, TaskRows(n), page)), func(l string) bool { return slices.Contains(shown, l) })
		if !slices.Equal(got, want) {
			t.Errorf("page %s adds %q, want %q", page, got, want)
		}
	}

	rows := TaskRows(n)
	if want := []features.SidebarAction{{Label: "Copy A-9", Copy: "A-9"}, {Label: "Open in Jira", URL: "https://x/browse/A-9"}}; !slices.Equal(rows[1].Menu, want) {
		t.Errorf("task menu %+v, want %+v", rows[1].Menu, want)
	}

	if want := []features.SidebarAction{{Label: "Open in a terminal", Icon: features.ActionTerminal, Command: "console A-9 grp/api A-9-api"}}; !slices.Equal(rows[2].Menu, want) || len(rows[3].Menu) != 0 {
		t.Errorf("part menus %+v and %+v, want %+v and none", rows[2].Menu, rows[3].Menu, want)
	}

	st := tasktracker.Statuses{Start: "In Progress", Done: []string{"Released"}}
	status := func(s string) *string { return &s }

	for _, c := range []struct {
		key    string
		status *string
		stage  string
		want   bool
	}{
		{"H-1", status("Hold"), tasks.StageParts, false}, {"H-2", status("In Progress"), tasks.StageParts, true},
		{"H-3", nil, tasks.StageParts, true}, {"H-4", status("Released"), tasks.StageParts, true},
		{"H-5", status("Hold"), tasks.StageDone, false}, {"H-6", status("In Progress"), tasks.StageDone, true},
		{"H-7", nil, tasks.StageDone, true},
	} {
		task := &tasks.Task{Key: c.key, Stage: &c.stage, Status: c.status}
		if got := sideListed(task, &st, nil); got != c.want {
			t.Errorf("sideListed %s (%v) = %v, want %v", c.key, c.status, got, c.want)
		}
	}

	for _, task := range []*tasks.Task{
		{Key: "H-9", Status: status("Released"), Stage: status(tasks.StageDone)}, {Key: "H-10", Status: status("Released"), Epic: true, Led: true},
	} {
		if sideListed(task, &st, nil) || !sideListed(task, &st, []string{"Next item #1, tick or drop it: x"}) {
			t.Errorf("%s, closed in Jira, is not listed by its open Next item alone", task.Key)
		}
	}

	for child, want := range map[string]bool{"Released": true, "To Do": false} {
		epic := &tasks.Task{Key: "H-8", Epic: true, Led: true, Status: status("Hold"), Children: []tasks.EpicChild{{Status: child}}}
		if got := sideListed(epic, &st, nil); got != want {
			t.Errorf("sideListed epic with a %s child = %v, want %v", child, got, want)
		}
	}
}

func TestSidebarFieldsMatchTheScript(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(repotest.Path("cmux/patrol.js"))
	if err != nil {
		t.Fatal(err)
	}

	var keys []string

	for f := range reflect.TypeFor[Sidebar]().Fields() {
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		keys = append(keys, key)

		if !regexp.MustCompile(`\.` + key + `\b`).Match(data) {
			t.Errorf("patrol.js reads no %q", key)
		}
	}

	read := regexp.MustCompile(`\bboard\(\)\??\.(\w+)`).FindAllSubmatch(data, -1)
	if len(read) == 0 {
		t.Fatal("patrol.js reads nothing off the board")
	}

	for _, m := range read {
		if !slices.Contains(keys, string(m[1])) {
			t.Errorf("patrol.js reads %q, which Sidebar does not publish", m[1])
		}
	}
}

func TestSidebarSyncs(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, RepoFacts: syncFacts()}
	b.BridgeSurface = "S-bridge"

	s := sidebarOf(b)
	if s.BridgeSurface != "S-bridge" {
		t.Errorf("bridge surface %q, want S-bridge", s.BridgeSurface)
	}

	want := []string{"/r/patrol/_work/spare", "/r/grp/svc", "/r/grp/svc/.claude/worktrees/stray"}
	if !slices.Equal(s.Syncs, want) {
		t.Errorf("syncs %v, want %v", s.Syncs, want)
	}
}
