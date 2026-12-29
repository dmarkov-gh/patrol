package dashboard

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/mrwatch"
	"patrol/internal/preview"
	"patrol/internal/release"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestTaskEventsDuplicates(t *testing.T) {
	t.Parallel()

	ev := taskEvents(&mrwatch.TaskOut{Fresh: []string{"d", "d"}, FreshAt: []int64{9_000, 9_500}, Pending: []string{"d"}, PendingAt: []int64{9_500}})

	if len(ev) != 2 || ev[0].Text != "d" || !ev[0].ForForeman || ev[1].ForForeman {
		t.Errorf("events %+v", ev)
	}
}

func TestTaskEventsFresh(t *testing.T) {
	t.Parallel()

	ev := taskEvents(&mrwatch.TaskOut{Fresh: []string{"a", "b"}, FreshAt: []int64{9_000, 9_100}, Pending: []string{"b", "c"}, PendingAt: []int64{9_100, 9_500}})

	got := map[string][2]bool{}
	fresh := 0

	for _, e := range ev {
		got[e.Text] = [2]bool{e.Fresh, e.ForForeman}

		if e.Fresh {
			fresh++
		}
	}

	want := map[string][2]bool{"a": {true, false}, "b": {true, true}, "c": {false, true}}
	if len(ev) != 3 || fresh != 2 || got["a"] != want["a"] || got["b"] != want["b"] || got["c"] != want["c"] {
		t.Errorf("events %+v", ev)
	}
}

func TestStartable(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Tasks = []tasks.Task{
		{Key: "DEMO-1", Status: new("In Progress")},
		{Key: "DEMO-2", Status: new("In Progress"), Planner: true, PlannerRan: true},
		{Key: "DEMO-3", Status: new("In Progress"), Epic: true},
		{Key: "DEMO-4", Status: new("Blocked")},
		{Key: "DEMO-5"},
		{Key: "DEMO-6", Status: new("In Progress")},
		{Key: "DEMO-7", Status: new("In Progress"), Stage: new(tasks.StageResearch)},
		{Key: "DEMO-8", Status: new("In Progress"), Stage: new(tasks.StageDesign)},
		{Key: "DEMO-9", Status: new("In Progress"), Stage: new(tasks.StageParts)},
		{Key: "DEMO-10", Status: new("In Progress"), Stage: new(tasks.StageRelease)},
		{Key: "DEMO-11", Status: new("In Progress"), Stage: new(tasks.StageDone)},
		{Key: "DEMO-12", Status: new("In Progress"), Stage: new(tasks.StageParts)},
		{Key: "DEMO-13", Status: new("In Progress"), Stage: new(tasks.StageResearch), PlannerRan: true},
	}
	b.Actions = map[string]Action{"DEMO-6": {Cmd: "start", State: "running"}}
	b.Watch = []mrwatch.TaskOut{{Key: "DEMO-12", Pending: []string{"a"}, PendingAt: []int64{9_000}}}

	keys := Startable(&b)
	slices.Sort(keys)

	if strings.Join(keys, " ") != "DEMO-1 DEMO-5 DEMO-7 DEMO-8" {
		t.Errorf("startable %v", keys)
	}

	for key, begin := range map[string]bool{"DEMO-7": true, "DEMO-8": true, "DEMO-9": false, "DEMO-10": false, "DEMO-11": false, "DEMO-12": false} {
		i := slices.IndexFunc(b.Tasks, func(t tasks.Task) bool { return t.Key == key })
		if _, row := taskRow(&b, &b.Tasks[i], taskInfo{}); !row.Can[dispatch.CmdStart] || row.Can[web.CanBegin] != begin {
			t.Errorf("%s can %v, want begin %v", key, row.Can, begin)
		}
	}

	if _, row := taskRow(&b, &b.Tasks[12], taskInfo{}); row.Can[dispatch.CmdStart] || row.Can[web.CanBegin] {
		t.Errorf("DEMO-13 ran planner, can %v", row.Can)
	}
}

func TestQueueRowsOrder(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Statuses = tasktracker.Statuses{Start: "In Progress", Done: []string{"Done"}}
	b.Tasks = []tasks.Task{
		{Key: "DEMO-1", Cached: true, Status: new("To Do"), PriorityID: 3, Priority: "Medium", Created: 100},
		{Key: "DEMO-2", Cached: true, Status: new("To Do"), Created: 50},
		{Key: "DEMO-3", Cached: true, Status: new("To Do"), PriorityID: 1, Priority: "High", Created: 300, EpicKey: "DEMO-9", EpicTitle: "E", Card: true},
		{Key: "DEMO-4", Cached: true, Status: new("To Do"), PriorityID: 1, Priority: "High", Created: 200},
		{Key: "DEMO-5", Cached: true, Epic: true, Status: new("To Do"), PriorityID: 1, Created: 1},
		{Key: "DEMO-6", Cached: true, Status: new("Done"), PriorityID: 1, Created: 1},
		{Key: "DEMO-7", Card: true, Status: new("To Do"), PriorityID: 1, Created: 1},
		{Key: "DEMO-9", Cached: true, Epic: true, Status: new("In Progress"), Led: true},
	}

	rows := queueRows(&b, "")
	keys := make([]string, 0, len(rows))

	for _, r := range rows {
		keys = append(keys, r.Key)
	}

	if want := []string{"DEMO-4", "DEMO-3", "DEMO-1", "DEMO-2"}; !slices.Equal(keys, want) {
		t.Fatalf("queue %v, want %v", keys, want)
	}

	if e := rows[1].InEpic; e == nil || e.Key != "DEMO-9" || !e.Led || !rows[1].Card || rows[0].InEpic != nil {
		t.Errorf("rows %+v", rows[:2])
	}
}

func TestOpenEpics(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Statuses = tasktracker.Statuses{Start: "In Progress", Done: []string{"Done"}}
	b.Tasks = []tasks.Task{
		{Key: "DEMO-1", Epic: true, Summary: "free", Status: new("To Do")},
		{Key: "DEMO-2", Epic: true, Status: new("Done")},
		{Key: "DEMO-3", Epic: true, Status: new("In Progress"), Planner: true, PlannerRan: true},
		{Key: "DEMO-4", Epic: true, Status: new("In Progress"), PlannerRan: true, Asks: true},
		{Key: "DEMO-5", Epic: true, Status: new("In Progress"), PlannerRan: true},
		{Key: "DEMO-6", Epic: true, Status: new("In Progress")},
		{Key: "DEMO-7", Epic: true, Status: new("To Do")},
		{Key: "DEMO-8", Epic: true, Status: new("To Do"), Chat: "chat-1"},
	}
	b.Actions = map[string]Action{"DEMO-6": {Cmd: "start", State: "queued"}}
	b.Sessions = []session.Session{{Name: "DEMO-7", Task: "DEMO-7", Wind: session.WindAsked}}

	open := map[string]string{}

	for _, e := range openEpics(&b, "") {
		open[e.Key] = e.Why

		if e.Can[dispatch.CmdStart] != (e.Why == "") {
			t.Errorf("%s: can %v, why %q", e.Key, e.Can, e.Why)
		}
	}

	want := map[string]string{"DEMO-1": "", "DEMO-5": "", "DEMO-6": "start is queued",
		"DEMO-7": "stopping: DEMO-7 saving", "DEMO-8": "its research chat is open"}
	if !maps.Equal(open, want) {
		t.Errorf("open epics %v, want %v", open, want)
	}

	var taken []string

	for _, g := range taskGroups(&b, nil, "") {
		for _, r := range g.Tasks {
			if g.Name != epicsGroup || r.Epic == nil || r.Can[dispatch.CmdStop] != r.Planner {
				t.Errorf("%s in %s: epic %v can %v", r.Key, g.Name, r.Epic, r.Can)
			}

			taken = append(taken, r.Key)
		}
	}

	slices.Sort(taken)

	if !slices.Equal(taken, []string{"DEMO-3", "DEMO-4"}) {
		t.Errorf("taken %v", taken)
	}

	if keys := Startable(&b); len(keys) != 0 {
		t.Errorf("startable %v", keys)
	}
}

// Release is offered with the planner running unless the last release check cached blockers, which the row carries.
func TestTaskRowsNameTheirEpic(t *testing.T) {
	t.Parallel()

	b := Board{man: testMan, Tasks: []tasks.Task{
		{Key: "DEMO-1", Epic: true, Led: true, EpicKey: "DEMO-9"},
		{Key: "DEMO-2", Epic: true},
		{Key: "DEMO-3", EpicKey: "DEMO-1", EpicTitle: "Led"},
		{Key: "DEMO-4", EpicKey: "DEMO-2", EpicTitle: "Not taken"},
		{Key: "DEMO-5"},
	}}

	got := map[string]*web.EpicRef{}

	for _, g := range taskGroups(&b, nil, "https://j/") {
		for i := range g.Tasks {
			got[g.Tasks[i].Key] = g.Tasks[i].InEpic
		}
	}

	want := map[string]*web.EpicRef{
		"DEMO-1": nil,
		"DEMO-3": {Key: "DEMO-1", Title: "Led", URL: "https://j/DEMO-1", Led: true},
		"DEMO-4": {Key: "DEMO-2", Title: "Not taken", URL: "https://j/DEMO-2"},
		"DEMO-5": nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs = %+v", got)
	}
}

func TestEndCanRelease(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	task := tasks.Task{Key: "DEMO-1", Status: new("In Progress"), Stage: new(tasks.StageRelease), Planner: true, Card: true}

	if _, row := taskRow(&b, &task, taskInfo{}); !row.Can[dispatch.CmdRelease] || len(row.Hold) != 0 {
		t.Errorf("no holds: can %v hold %q", row.Can[dispatch.CmdRelease], row.Hold)
	}

	b.Holds = map[string][]string{"DEMO-1": {"card Next item, planner ticks or drops it: - [ ] x"}}

	if _, row := taskRow(&b, &task, taskInfo{}); row.Can[dispatch.CmdRelease] || !slices.Equal(row.Hold, b.Holds["DEMO-1"]) {
		t.Errorf("holds: can %v hold %q", row.Can[dispatch.CmdRelease], row.Hold)
	}

	b.Holds, task.Foreign = nil, true

	if _, row := taskRow(&b, &task, taskInfo{}); row.Can[dispatch.CmdRelease] {
		t.Errorf("foreign task: can %v", row.Can)
	}

	done := tasks.Task{Key: "DEMO-1", Status: new("In Progress"), Stage: new(tasks.StageDone), Card: true, Foreign: true}
	if n := AsksYou([]tasks.Task{done}, nil, nil, nil, &b.Statuses); n != 0 {
		t.Errorf("foreign done task: %d asks", n)
	}

	task.Stage, task.Foreign = new(tasks.StageParts), false
	b.Holds = map[string][]string{}

	if _, row := taskRow(&b, &task, taskInfo{}); row.Can[dispatch.CmdRelease] || len(row.Hold) != 0 {
		t.Errorf("unreleasable stage: can %v hold %q", row.Can[dispatch.CmdRelease], row.Hold)
	}

	epicCanRelease(t)
}

// epicCanRelease checks the release and purge buttons of epic rows and the ask a finished one adds.
func epicCanRelease(t *testing.T) {
	t.Helper()

	done, open := []tasks.EpicChild{{Status: "Done"}}, []tasks.EpicChild{{Status: "Done"}, {Status: "To Do"}}

	for name, c := range map[string]struct {
		status, stage  string
		led            bool
		children       []tasks.EpicChild
		holds          []string
		release, purge bool
		asks           int
		foreign        bool
	}{
		"all done":       {status: "In Progress", led: true, children: done, release: true, asks: 1},
		"foreign":        {status: "In Progress", led: true, children: done, foreign: true},
		"foreign closed": {status: "Done", led: true, children: open, foreign: true, purge: true},
		"open child":     {status: "In Progress", led: true, children: open},
		"no children":    {status: "In Progress", led: true},
		"pending design": {status: "In Progress", stage: tasks.StageDesign, led: true, children: done},
		"held":           {status: "In Progress", led: true, children: done, holds: []string{"Next item #1"}, asks: 1},
		"closed in Jira": {status: "Done", led: true, children: done, purge: true},
		"closed, held":   {status: "Done", led: true, children: done, holds: []string{"Next item #1"}, asks: 1},
		"unled":          {status: "Done", children: done},
	} {
		st := tasktracker.Statuses{Start: "In Progress", Done: []string{"Done"}}
		epic := tasks.Task{Key: "DEMO-10", Epic: true, Led: c.led, Status: &c.status, Stage: &c.stage, Children: c.children, Planner: c.status != "Done", Foreign: c.foreign}

		b := newKeeper("").b
		b.Statuses, b.Holds = st, map[string][]string{"DEMO-10": c.holds}

		_, row := taskRow(&b, &epic, taskInfo{})
		if row.Can[dispatch.CmdRelease] != c.release || row.Can[dispatch.CmdPurge] != c.purge {
			t.Errorf("%s: can %v", name, row.Can)
		}

		if n := AsksYou([]tasks.Task{epic}, nil, nil, b.Holds, &st); n != c.asks {
			t.Errorf("%s: %d asks, want %d", name, n, c.asks)
		}
	}
}

type doneView struct {
	stage, line, label string
	tone               web.Tone
	release, purge     bool
	asks               int
}

// viewsOfDone checks that the row, task card and sidebar row of a done task agree on want.
func viewsOfDone(t *testing.T, holds []string, want *doneView) {
	t.Helper()

	st := tasktracker.Statuses{Start: "In Progress", Done: []string{"Done"}}
	task := tasks.Task{Key: "DEMO-1", Status: new("In Progress"), Stage: new(tasks.StageDone), Card: true}

	b := newKeeper("").b
	b.Statuses, b.Tasks = st, []tasks.Task{task}
	b.Holds = map[string][]string{"DEMO-1": holds}

	_, row := taskRow(&b, &task, taskInfo{})
	_, closed := taskRow(&b, &tasks.Task{Key: "DEMO-1", Status: new("Done"), Stage: new(tasks.StageDone)}, taskInfo{})
	got := doneView{stage: row.Stage, line: row.Line, tone: row.Tone, release: row.Can[dispatch.CmdRelease], purge: closed.Can[dispatch.CmdPurge],
		asks: AsksYou(b.Tasks, nil, nil, b.Holds, &st)}

	side := TaskRows(&b)
	if len(side) != 2 || side[1].OnPage || side[1].Tone == features.ToneIdle {
		t.Fatalf("holds %q: sidebar %+v", holds, side)
	}

	for _, w := range side[1].Right {
		got.label = w.Text
	}

	if got != *want {
		t.Errorf("holds %q: %+v, want %+v", holds, got, *want)
	}

	cards, err := TaskCards(b.Tasks, &st, b.Holds, nil)
	if err != nil || len(cards) != 1 || cards[0].Stage != want.stage {
		t.Errorf("holds %q: cards %+v %v", holds, cards, err)
	}

	b.Tasks[0].Asks = true

	asks := 1
	if want.release {
		asks = 2
	}

	if n := AsksYou(b.Tasks, nil, nil, b.Holds, &st); n != asks {
		t.Errorf("holds %q: %d asks with a planner ask, want %d", holds, n, asks)
	}
}

func TestHeldDoneTaskShownInWork(t *testing.T) {
	t.Parallel()

	viewsOfDone(t, []string{"open MR", "Next item #1, tick or drop it: x"},
		&doneView{stage: tasks.StageRelease, line: "tick Next item", tone: toneYou, label: askLabel, asks: 1})
	viewsOfDone(t, []string{"open MR"},
		&doneView{stage: tasks.StageRelease, line: "release held", tone: toneIdle})
	viewsOfDone(t, nil, &doneView{stage: tasks.StageDone, line: tasks.StageDone, label: askLabel, tone: toneDone, release: true,
		purge: true, asks: 1})

	b := newKeeper("").b
	b.Statuses = tasktracker.Statuses{Start: "In Progress", Done: []string{"Done"}}
	b.Holds = map[string][]string{"DEMO-1": {"Next item #1, tick or drop it: x"}}
	closed := tasks.Task{Key: "DEMO-1", Status: new("Done"), Stage: new(tasks.StageParts), Card: true}

	_, row := taskRow(&b, &closed, taskInfo{})
	if row.Stage != tasks.StageRelease || row.Line != nextLine || !row.You || !row.Closed || len(row.Hold) != 1 ||
		row.Can[dispatch.CmdRelease] || row.Can[dispatch.CmdPurge] {
		t.Errorf("closed in Jira: row %+v", row)
	}

	for _, asks := range []bool{false, true} {
		closed.Asks = asks

		if n := AsksYou([]tasks.Task{closed}, nil, nil, b.Holds, &b.Statuses); n != 1 {
			t.Errorf("closed in Jira, planner asks %v: %d asks, want 1", asks, n)
		}
	}
}

// The row carries the stage, which its line shows; a task with no row reads idle.
func TestTaskRowStageAndLine(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	task := tasks.Task{Key: "DEMO-1", Status: new("In Progress"), Stage: new(tasks.StageDesign), Planner: true}

	_, row := taskRow(&b, &task, taskInfo{})
	if row.Stage != tasks.StageDesign || row.Line != tasks.StageDesign || !row.You {
		t.Errorf("stage %q line %q you %v", row.Stage, row.Line, row.You)
	}

	task.Stage = nil

	_, row = taskRow(&b, &task, taskInfo{})
	if row.Line != "idle" {
		t.Errorf("line without a stage = %q", row.Line)
	}
}

func TestHeldTaskIsNotYourNext(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Statuses = tasktracker.Statuses{Start: "In Progress", Done: []string{"Done"}}
	b.Holds = map[string][]string{"DEMO-1": {"Next item #1 open"}}
	task := tasks.Task{Key: "DEMO-1", Status: new("Hold"), Stage: new(tasks.StageDone), Planner: true, Card: true}

	if _, row := taskRow(&b, &task, taskInfo{}); row.You || row.Tone != toneIdle {
		t.Errorf("held task: you %v tone %q", row.You, row.Tone)
	}

	task.Asks = true

	if _, row := taskRow(&b, &task, taskInfo{}); !row.You || !row.Asks {
		t.Errorf("held task with ask: you %v asks %v", row.You, row.Asks)
	}

	task.Asks, task.Status = false, new("In Progress")

	if _, row := taskRow(&b, &task, taskInfo{}); !row.You {
		t.Errorf("started task: you %v", row.You)
	}
}

func TestFreshEventsAreNews(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	task := tasks.Task{Key: "DEMO-1", Status: new("In Progress"), Stage: new(tasks.StageParts), Planner: true}
	b.Watch = []mrwatch.TaskOut{{Key: "DEMO-1", Fresh: []string{"a"}, FreshAt: []int64{9_000}}}

	_, row := taskRow(&b, &task, taskInfo{news: taskNews(&b)})

	if row.You || row.Asks || !row.Fresh || !slices.Equal(row.News, []string{"1 new"}) {
		t.Errorf("fresh-only task %+v", row)
	}
}

func TestAskWithoutRunningHQIsYourMove(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	task := tasks.Task{Key: "DEMO-1", Status: new("In Progress"), Stage: new(tasks.StageDesign), Planner: false, Asks: true}

	_, row := taskRow(&b, &task, taskInfo{})

	if !row.Asks || !row.You || row.Planner {
		t.Errorf("asking task without planner %+v", row)
	}
}

func dashboardBoard(now time.Time) Board {
	b := newKeeper("").b
	b.Tasks = []tasks.Task{
		{Key: "DEMO-1", Summary: "idle one", Status: new("In Progress")},
		{Key: "DEMO-2", Summary: "asks", Status: new("In Progress"), Stage: new(tasks.StageDesign), Planner: true, PlannerRan: true, Card: true, Asks: true,
			Worktrees: []tasks.Worktree{{Repo: "g/pictures"}, {Repo: "g/pictures"}}},
		{Key: "DEMO-3", Status: new("Blocked")},
		{Key: "DEMO-4", Status: new("In Progress"), Stage: new(tasks.StageDesign), Epic: true, Led: true, Children: []tasks.EpicChild{
			{Key: "DEMO-41", Status: "Done"},
			{Key: "DEMO-42", Status: "To Do", BlockedBy: []string{"DEMO-5"}},
			{Key: "DEMO-5", Status: "In Progress", Assignee: "Me", Mine: true},
		}},
		{Key: "DEMO-5", Status: new("Done"), Card: true},
		{Key: "DEMO-6", Status: new("In Progress"), Epic: true},
	}
	b.Sessions = []session.Session{{Name: "DEMO-2", Kind: session.KindPlanner, State: session.StateRunning, Workspace: "W"}, {Name: "chat-1", Kind: session.KindChat}}
	b.Steward = &preview.Status{Open: 1, Working: 1, Asking: 2}
	b.Usage.Ctx = map[string]int{"DEMO-2": 41}
	b.MRs = []mrwatch.MROut{{Name: "!1 pictures", Title: "Draft: [DEMO-2] Do it", Badge: "draft", Draft: true}, {Name: "!2 pictures", Title: "[DEMO-2] Ready", Ready: true}}
	b.Rollouts = []*rollouts.Rollout{{ID: 6, Status: "running", Checks: []rollouts.Check{{Name: "0m", Verdict: "off"}, {Name: "30m", DueAt: now.Unix() + 600}}}}
	b.Jobs[dispatch.JobJiraTasks].Error = "401"

	b.Watch = []mrwatch.TaskOut{
		{Key: "DEMO-1", Fresh: []string{"a", "b"}, FreshAt: []int64{9_000, 9_500}, Pending: []string{"b"}, PendingAt: []int64{9_500}},
		{Key: "DEMO-2", Fresh: []string{"x"}, FreshAt: []int64{9_000}},
	}

	return b
}

func checkTaskEvents(t *testing.T, d *web.Dashboard) {
	t.Helper()

	if ev := d.Groups[0].Tasks[1].Events; d.Groups[0].Tasks[1].Key != "DEMO-1" || len(ev) != 2 || ev[0].Text != "b" || !ev[0].ForForeman || ev[1].Text != "a" || ev[1].ForForeman || ev[1].Ts != 9_000 {
		t.Errorf("events %+v", d.Groups[0].Tasks[1])
	}
}

func checkTopTasks(t *testing.T, d *web.Dashboard) {
	t.Helper()

	if u := d.Groups[0].Tasks[0].URL; u != "https://jira.example/browse/DEMO-2" {
		t.Errorf("url %q", u)
	}

	if top := d.Groups[0].Tasks[0]; top.Key != "DEMO-2" || !top.Asks || !top.You {
		t.Errorf("asking task %+v", top)
	}

	if one := d.Groups[0].Tasks[1]; one.Asks || one.You {
		t.Errorf("fresh task %+v", one)
	}
}

func checkGroups(t *testing.T, d *web.Dashboard) {
	t.Helper()

	names := make([]string, 0, len(d.Groups))
	for _, g := range d.Groups {
		names = append(names, g.Name)
	}

	if !slices.Equal(names, []string{"In Progress", "Blocked", "Done", "Epics"}) || !d.Groups[0].Open || d.Groups[1].Open ||
		d.Groups[3].Tasks[0].Can["start"] {
		t.Fatalf("groups %+v", d.Groups)
	}

	epics := d.Groups[3].Tasks
	if len(epics) != 1 || epics[0].Key != "DEMO-4" || epics[0].Epic == nil {
		t.Fatalf("epics %+v, want only the led DEMO-4", epics)
	}

	v := epics[0].Epic
	if !v.Design || v.Total != 3 || v.Done != 1 || !v.Children[0].Done || !slices.Equal(v.Children[1].BlockedBy, []string{"DEMO-5"}) ||
		!v.Children[2].Card || v.Children[1].Card || !v.Children[2].Mine || !v.Children[2].Working || v.Children[1].Working {
		t.Errorf("epic view %+v", v)
	}
}

func checkTaskButtons(t *testing.T, d *web.Dashboard) {
	t.Helper()

	if c := d.Groups[0].Tasks[0].Can; !c["stop"] || c["start"] || c["purge"] || !d.Groups[2].Tasks[0].Can["purge"] {
		t.Errorf("task buttons %v, released %v", c, d.Groups[2].Tasks[0].Can)
	}

	if top := d.Groups[0].Tasks[0]; top.Key != "DEMO-2" || top.Tone != "you" || top.Ctx != 41 || len(top.Repos) != 1 {
		t.Errorf("top task %+v", top)
	}
}

func checkMRRows(t *testing.T, d *web.Dashboard) {
	t.Helper()

	if d.MRs[0].Title != "Ready" || d.MRs[0].Badge != "ready to merge" || !d.MRs[0].Can["merge"] || d.MRs[1].Title != "Do it" || d.MRs[1].Can["merge"] {
		t.Errorf("mrs %+v", d.MRs)
	}
}

func checkRolloutRow(t *testing.T, d *web.Dashboard) {
	t.Helper()

	if r := d.Rollouts[0]; r.Tone != "fail" || r.Checks[0].Mark != "✗" || r.Checks[1].Mark != "" || r.Checks[1].Due == 0 || !r.Can["now"] || !r.Can["shell"] {
		t.Errorf("rollout %+v", r)
	}
}

// checkExtend offers a later check only on the newest passed tag of a service that lacks it.
func checkExtend(t *testing.T, b *Board) {
	t.Helper()

	b.Rollouts = []*rollouts.Rollout{
		{ID: 7, Service: "a", Ref: "v1.2.3", Status: "done", RunAt: 1, Checks: []rollouts.Check{{Name: "0m", Verdict: "ok"}, {Name: "30m", Verdict: "ok"}}},
		{ID: 8, Service: "b", Ref: "DEMO-1", Status: "done", RunAt: 1, Checks: []rollouts.Check{{Name: "0m", Verdict: "ok"}}},
		{ID: 10, Service: "a", Ref: "v1.2.5", Status: "done", RunAt: 1},
		{ID: 9, Service: "c", Ref: "v1.2.4", Status: "done", RunAt: 1, Checks: []rollouts.Check{{Name: "0m", Verdict: "ok"}, {Name: "6h", Verdict: "ok"}}},
	}

	if r := Build(b, map[string][]string{"later": {"6h", "24h"}}, "https://jira.example/browse/", &release.Tagging{}).Rollouts; r[0].Can["extend"] || r[1].Can["extend"] || !r[2].Can["extend"] || r[3].Can["extend"] {
		t.Errorf("extend %v %v %v %v", r[0].Can, r[1].Can, r[2].Can, r[3].Can)
	}
}

// A waiting rollout is the user's move: it offers the choices and preselects its ref kind's set, and lists its MRs.
func TestChoosingRolloutRow(t *testing.T) {
	t.Parallel()

	checks := map[string][]string{"tag": {"0m", "30m"}, "branch": {"0m"}, "choices": {"0m", "30m", "1h"}, "later": {"6h"}}
	b := &Board{man: testMan, Rollouts: []*rollouts.Rollout{
		{ID: 1, Service: "a", Env: "stage", Ref: "v1.2.3", Status: rollouts.Choosing, DeployAt: 9_900,
			MRs: []rollouts.MR{{Key: "K-1", URL: "https://git.example/a/-/merge_requests/1"}, {Key: "K-2", URL: "https://git.example/a/-/merge_requests/2"}}},
		{ID: 2, Service: "b", Env: "stage", Ref: "K-1-x", Status: rollouts.Choosing},
		{ID: 3, Service: "c", Env: "stage", Ref: "v1.2.3", Status: rollouts.Running},
	}}

	got := Build(b, checks, "", &release.Tagging{}).Rollouts

	sum := func(r web.RolloutRow) string {
		return fmt.Sprintf("%s offer=%v pick=%v run=%v skip=%v mrs=%d first=%v key=%s", r.Tone, r.Offer, r.Pick, r.Can["run"], r.Can["skip"],
			len(r.MRs), len(r.MRs) == 0 || r.MRURL == r.MRs[0], r.Key)
	}

	for i, want := range []string{
		"you offer=[0m 30m 1h] pick=[0m 30m] run=true skip=true mrs=2 first=true key=K-1",
		"you offer=[0m 30m 1h] pick=[0m] run=true skip=true mrs=0 first=true key=",
		"work offer=[] pick=[] run=false skip=false mrs=0 first=true key=",
	} {
		if s := sum(got[i]); s != want {
			t.Errorf("row %d: %s, want %s", i, s, want)
		}
	}
}

func TestInstructionRows(t *testing.T) {
	t.Parallel()

	const all, work, ofPlanner, ofDeputy = "flow.all", "flow.work", "flow.session", "flow.deputy"

	targets := []features.Target{
		{ID: all, Title: "All", Does: "both read it", Repos: features.ReposNone, Lifecycle: features.LifecycleStanding,
			Readers: []features.TargetReader{{Agent: "coder", Kind: tracker.KindPart, Step: tracker.StepCode},
				{Agent: "coder", Kind: tracker.KindIssue, Step: tracker.StepCode}, {Agent: "planner"}}},
		{ID: work, Repos: features.ReposRequired, Lifecycle: features.LifecycleRequest,
			Readers: []features.TargetReader{{Agent: "foreman", Run: features.RunDeep}}},
		{ID: ofPlanner, Repos: features.ReposNone, Lifecycle: features.LifecycleStanding, Readers: []features.TargetReader{{Agent: "planner"}}},
		{ID: ofDeputy, Repos: features.ReposNone, Lifecycle: features.LifecycleStanding, Readers: []features.TargetReader{{Agent: "deputy"}}},
	}

	got := InstructionTargets(targets)

	want := web.InstructionTarget{ID: all, Title: "All", Does: "both read it", Repos: "none", Readers: []string{"coder", "planner"},
		Reads: []web.InstructionReader{{Agent: "coder", At: "part code"}, {Agent: "coder", At: "issue code"}, {Agent: "planner", At: "session"}}}
	if len(got) != 4 || !reflect.DeepEqual(got[0], want) || !got[1].Request || got[1].Repos != "required" ||
		!reflect.DeepEqual(got[1].Reads, []web.InstructionReader{{Agent: "foreman", At: "deep run"}}) ||
		!reflect.DeepEqual(got[3].Reads, []web.InstructionReader{{Agent: "deputy", At: "each ask it has judged"}}) {
		t.Errorf("targets %+v", got)
	}

	list := []instruction.Instruction{
		{ID: 1, Text: "a", Target: all, Source: "user", State: instruction.StateOn},
		{ID: 2, Text: "b", Target: work, Source: "steward", State: instruction.StateOn, AskOff: true,
			Marks: []instruction.Mark{{Repo: "x", Task: "A-1"}}},
		{ID: 3, Text: "c", Target: ofPlanner, Source: "user", State: instruction.StateOff},
		{ID: 4, Text: strings.Repeat("z", instruction.MaxText), Target: ofPlanner, Source: "user", State: instruction.StateOn},
		{ID: 5, Text: strings.Repeat("z", instruction.MaxText), Target: ofPlanner, Source: "user", State: instruction.StateOn},
		{ID: 6, Text: strings.Repeat("z", instruction.MaxText), Target: ofPlanner, Source: "user", State: instruction.StateOn},
		{ID: 7, Text: strings.Repeat("z", instruction.MaxText), Target: ofPlanner, Source: "user", State: instruction.StateOffAsked,
			Asker: "planner", Reason: "done", Repo: "x"},
		{ID: 8, Text: "late", Target: ofPlanner, Source: "user", State: instruction.StateOn, Rejected: "no"},
		{ID: 9, Text: "proposed", Target: ofPlanner, Source: "area:keeper", State: instruction.StateProposed, Asker: "keeper"},
		{ID: 10, Text: "free", Target: work, State: instruction.StateProposed, CreatedAt: 5, Marks: []instruction.Mark{{Repo: "x", Task: "A-1"}, {Repo: "y"}}},
		{ID: 11, Text: "held", Target: work, State: instruction.StateOn, Marks: []instruction.Mark{{Repo: "x", Offer: 3}, {Repo: "y", Chat: "chat-1"}}},
		{ID: 12, Text: "ask me", Target: ofDeputy, Source: "user", State: instruction.StateOn},
	}

	rows, use := InstructionRows(list, targets)

	checkInstructionRows(t, rows)
	checkInstructionUse(t, use)
}

func checkInstructionRows(t *testing.T, rows []web.InstructionRow) {
	t.Helper()

	if len(rows) != 12 || len(rows[1].Marks) != 1 || rows[1].Marks[0].Task != "A-1" || rows[1].Marks[0].Done || !rows[1].AskOff {
		t.Fatalf("rows %+v", rows)
	}

	if over := []bool{rows[0].Over, rows[2].Over, rows[7].Over, rows[8].Over}; !slices.Equal(over, []bool{false, false, true, false}) {
		t.Errorf("over %v: only a live instruction that does not fit is over", over)
	}

	if got, want := rows[6].Asker+"|"+rows[6].Reason+"|"+rows[6].Repo+"|"+rows[7].Rejected, "planner|done|x|no"; got != want {
		t.Errorf("ask fields %q, want %q", got, want)
	}

	if start := []bool{rows[0].Start, rows[1].Start, rows[9].Start, rows[10].Start}; !slices.Equal(start, []bool{false, false, true, false}) ||
		rows[9].Created != 5 {
		t.Errorf("start %v, created %d: only a request with a free repo starts a task", start, rows[9].Created)
	}

	if held := rows[10].Marks; held[0].Offer != 3 || held[1].Chat != "chat-1" {
		t.Errorf("held marks %+v", held)
	}
}

func checkInstructionUse(t *testing.T, use []web.InstructionUse) {
	t.Helper()

	names := make([]string, 0, len(use))
	meter := map[string]web.InstructionUse{}

	for _, u := range use {
		names = append(names, u.Agent)
		meter[u.Agent] = u
	}

	if !slices.Equal(names, instruction.Readers()) {
		t.Fatalf("meters %v, want %v", names, instruction.Readers())
	}

	if p := meter["planner"]; p.Used == 0 || p.Used > instruction.Limit || !p.Over {
		t.Errorf("planner meter %+v", p)
	}

	if c := meter["coder"]; c.Used == 0 || c.Over {
		t.Errorf("coder meter %+v", c)
	}

	if d := meter["deputy"]; d.Used == 0 || d.Over {
		t.Errorf("deputy meter %+v", d)
	}

	checkMeterAgents(t, meter)
}

func checkMeterAgents(t *testing.T, meter map[string]web.InstructionUse) {
	t.Helper()

	for name, u := range meter {
		if a := agents.Of(name); u.Nick != a.Nick || u.Kind != a.Kind || !slices.Equal(u.Roles, a.Roles) {
			t.Errorf("meter %+v, want nick %q kind %q roles %v", u, a.Nick, a.Kind, a.Roles)
		}
	}

	if meter["coder"].Nick == "" || len(meter["coder"].Roles) == 0 {
		t.Errorf("coder meter %+v carries no nick or roles", meter["coder"])
	}
}

func TestDashboardPaused(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Jobs[dispatch.JobMRFlows].Error = "boom"
	b.Features, b.Next = heldRows("work-net", "jira", "gitlab", "rollouts", "tasks", "reviews", "plugins"), "12:00"
	b.Checks = []web.CheckRow{{Name: "work-net", Type: "tcp", State: "down", Since: 9_000}}
	b.State = stateHeld

	d := Build(&b, nil, "", &release.Tagging{})
	if d.State != "held · jira, gitlab, rollouts, tasks, reviews, plugins: work-net" || d.Tone != "idle" || d.Next != "" || d.Pause != pauseNet {
		t.Errorf("paused: %q %q next %q pause %q", d.State, d.Tone, d.Next, d.Pause)
	}

	checkPausedJobs(t, &d, &b)
}

func TestPluginsHeldIsNotOffline(t *testing.T) {
	t.Parallel()

	rows := heldRows("work-net")
	rows[len(rows)-1] = web.FeatureRow{Name: "plugins", Live: true, Holder: dispatch.CheckPlugins, Action: dispatch.CmdPlugins}

	b := newKeeper("").b
	b.Features = rows

	if d := Build(&b, nil, "", &release.Tagging{}); strings.HasPrefix(d.State, stateHeld) {
		t.Errorf("hero state %q with only the plugins check down", d.State)
	}

	k := newKeeper("")
	k.Update(func(n *Board) { n.Features = rows })
	k.View(func(n *Board) {
		k.summarize(n)

		if n.State == stateHeld {
			t.Errorf("board state %q with only the plugins check down", n.State)
		}
	})
}

func TestDashboardLocked(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Features = heldRows("unlocked", "os", "tasks", "reviews")

	if d := Build(&b, nil, "", &release.Tagging{}); d.State != "held · os, tasks, reviews: unlocked" || d.Pause != pauseNet {
		t.Errorf("locked: state %q pause %q", d.State, d.Pause)
	}

	b.Features = heldRows("docker", "kind")

	if d := Build(&b, nil, "", &release.Tagging{}); d.Pause != "" {
		t.Errorf("a held feature of no network job: pause %q", d.Pause)
	}
}

func TestJobRowsOverdue(t *testing.T) {
	t.Parallel()

	now := time.Now()
	b := newKeeper("").b
	s := b.Jobs[dispatch.JobSessionUpkeep]
	s.Overdue, s.at, s.next = true, now.Add(-20*time.Minute), now.Add(-12*time.Minute)

	got := map[string]web.Job{}
	for _, row := range jobRows(&b) {
		got[row.Name] = row
	}

	want := web.Job{Name: dispatch.JobSessionUpkeep, State: jobOverdue, Ran: s.at.Unix(), Due: s.next.Unix()}
	if row := got[dispatch.JobSessionUpkeep]; row.State != want.State || row.Error != want.Error || row.Ran != want.Ran || row.Due != want.Due {
		t.Errorf("overdue row %+v, want %+v", row, want)
	}

	if idle := got[dispatch.JobItemSteps]; idle.Ran != 0 || idle.Due != 0 {
		t.Errorf("a job that never ran has epochs: %+v", idle)
	}
}

// Rows carry epochs and no age text: the page counts the age on its own clock.
func TestRolloutRowCheckChipDue(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Rollouts = []*rollouts.Rollout{{ID: 6, Status: "running", DeployAt: 8_000, Checks: []rollouts.Check{{Name: "30m", DueAt: 10_600}, {Name: "0m", Verdict: rollouts.OK, Report: "- pods"}}}}
	b.Actions = map[string]Action{"DEMO-1": {Cmd: "start", State: ActionRunning, At: 9_000}}
	b.Problems = map[string]*Problem{"gitlab": {Text: "502", At: 9_500, Count: 1}}

	d := Build(&b, nil, "", &release.Tagging{})

	chip := d.Rollouts[0].Checks[0]
	if chip.Due != 10_600 || chip.Mark != "" {
		t.Errorf("chip %+v", chip)
	}

	if done := d.Rollouts[0].Checks[1]; done.Report != "- pods" {
		t.Errorf("finished chip %+v", done)
	}

	if r := d.Rollouts[0]; r.Ts != 8_000 || d.Commands[0].Ts != 9_000 || d.Alerts[0].Ts != 9_500 {
		t.Errorf("epochs: rollout %d, command %d, alert %d", r.Ts, d.Commands[0].Ts, d.Alerts[0].Ts)
	}
}

func TestDashboardMarksNoticeAlerts(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Problems = map[string]*Problem{
		"gitlab":     {Text: "502", At: 9_500},
		"usage:work": {Text: "work account: 91%", At: 9_600, Alert: true},
	}

	d := Build(&b, nil, "", &release.Tagging{})

	want := []web.Alert{{ID: "gitlab", Text: "502", Ts: 9_500}, {ID: "usage:work", Text: "work account: 91%", Ts: 9_600, Notice: true}}
	if !slices.Equal(d.Alerts, want) {
		t.Errorf("alerts %+v, want %+v", d.Alerts, want)
	}

	if len(d.Causes) != 1 || d.Causes[0].ID != "gitlab" {
		t.Errorf("causes %+v, want only gitlab's", d.Causes)
	}
}

func TestJobRows(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b
	b.Features = heldRows("work-net", "issues", "jira", "gitlab", "rollouts", "tasks", "reviews", "plugins")

	rows, scheduled := jobRows(&b), testIDs((*JobSpec).Scheduled)
	if len(rows) != len(scheduled) {
		t.Fatalf("%d rows for %d scheduled jobs", len(rows), len(scheduled))
	}

	for _, row := range rows {
		spec := testSpec(row.Name)

		if row.Label != spec.Label || row.Service != spec.Service || !slices.Equal(row.Does, spec.Does) || len(row.Does) == 0 {
			t.Errorf("row %+v does not carry the table's label, service and does", row)
		}

		if row.Probe != (spec.Class == JobClassProbe) || row.Net != (spec.Class == JobClassNetwork) || row.Paused != row.Net {
			t.Errorf("row %+v of class %s: probe %v net %v paused %v", row.Name, spec.Class, row.Probe, row.Net, row.Paused)
		}
	}
}

func BenchmarkJobRows(b *testing.B) {
	board := newKeeper("").b

	for _, name := range testMan.Names() {
		board.Features = append(board.Features, web.FeatureRow{Name: name, Live: true, Ready: true})
	}

	b.ReportAllocs()

	for b.Loop() {
		jobRows(&board)
	}
}

func TestJobRowsNameTheirFeature(t *testing.T) {
	t.Parallel()

	b := newKeeper("").b

	for _, s := range b.Jobs {
		s.Owner = "steward"
	}

	for i, row := range jobRows(&b) {
		if want := testMan.OwnerOfJob(testJobs()[i].ID); row.Feature != want || row.Owner != "steward" {
			t.Errorf("row %s names feature %q and owner %q, want %q and steward", row.Name, row.Feature, row.Owner, want)
		}
	}
}

func TestSetJobOwners(t *testing.T) {
	t.Parallel()

	k := newKeeper("")
	k.SetJobOwners(map[string]string{dispatch.JobJiraTasks: "steward", "nosuch": "guard"})

	var got map[string]*JobState

	k.View(func(n *Board) { got = n.Jobs })

	if got[dispatch.JobJiraTasks].Owner != "steward" || got[dispatch.JobMRFlows].Owner != "" {
		t.Errorf("owners %q and %q, want steward and none", got[dispatch.JobJiraTasks].Owner, got[dispatch.JobMRFlows].Owner)
	}

	if _, ok := got["nosuch"]; ok {
		t.Error("an id without a board row got one")
	}
}

func TestLoopJobRows(t *testing.T) {
	t.Parallel()

	started := map[string]int64{dispatch.JobWeb: 700}

	owners, loops := map[string]string{}, testIDs(func(s *JobSpec) bool { return !s.Scheduled() })
	for _, id := range loops {
		owners[id] = "patrol"
	}

	rows := LoopJobRows(testMan, testJobs(), owners, started)
	if len(rows) != len(loops) {
		t.Fatalf("%d rows for %d loops", len(rows), len(loops))
	}

	for i, row := range rows {
		spec := testSpec(loops[i])

		want := web.Job{Name: spec.ID, Label: row.Label, Owner: "patrol", Feature: testMan.OwnerOfJob(spec.ID), Does: row.Does,
			State: web.JobStateRunning, Ran: started[row.Name], NoRefresh: true}
		if !reflect.DeepEqual(row, want) || row.Does == nil {
			t.Errorf("loop row %+v, want %+v", row, want)
		}
	}
}

func TestAgentJobRow(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		every time.Duration
		run   *jobrun.Run
		want  web.Job
	}{
		{"never ran", 6 * time.Hour, nil, web.Job{State: web.JobStateOK, Every: "6h"}},
		{"ok", time.Hour, &jobrun.Run{Started: 90, Output: "fine"}, web.Job{State: web.JobStateOK, Every: "1h", Ran: 90}},
		{"finding", time.Hour, &jobrun.Run{Started: 90, Exit: 3, Output: "GO-1"},
			web.Job{State: web.JobStateFinding, Every: "1h", Ran: 90, Output: "GO-1"}},
		{"crash", time.Hour, &jobrun.Run{Started: 90, Exit: 3, Error: "boom"},
			web.Job{State: web.JobStateError, Every: "1h", Ran: 90, Error: "boom"}},
		{"timeout", time.Hour, &jobrun.Run{Started: 90, Exit: jobrun.ExitLost, Error: "killed"},
			web.Job{State: web.JobStateError, Every: "1h", Ran: 90, Error: "killed"}},
		{"stderr only", time.Hour, &jobrun.Run{Started: 90, Error: "warn"},
			web.Job{State: web.JobStateOK, Every: "1h", Ran: 90, Error: "warn"}},
	}

	for _, c := range cases {
		got := AgentJobRow(testMan, "guard", "guard/security", c.every, c.run)
		if got.Does == nil {
			t.Errorf("%s: no does", c.name)
		}

		c.want.Name, c.want.Label, c.want.Owner, c.want.Feature = "guard/security", "security", "guard", "security"
		c.want.Does = got.Does

		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: row %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestDeepJobRow(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		run     *jobrun.Run
		held    string
		queued  []bus.DeepRow
		paused  bool
		area    int64
		state   web.JobState
		by, why string
	}{
		{name: "held", held: "intake off", queued: []bus.DeepRow{{Sender: "renovator", Reason: "rerun"}}, paused: true,
			state: web.JobStateOK, by: "renovator", why: "rerun"},
		{name: "queued", run: &jobrun.Run{ID: 4, Started: 90, Output: "queued", AreaRun: 12},
			queued: []bus.DeepRow{{Sender: bus.SubscriberPatrol}}, area: 12, state: web.JobStateOK},
		{name: "failed", run: &jobrun.Run{ID: 5, Started: 90, Exit: 1, Error: "git"}, state: web.JobStateError},
		{name: "behind patrol's", queued: []bus.DeepRow{{Sender: bus.SubscriberPatrol}, {Sender: "renovator", Reason: "rerun"}},
			state: web.JobStateOK, by: "renovator", why: "rerun"},
	} {
		got := DeepJobRow(testMan, "keeper", "store", 6*time.Hour, c.run, c.held, c.queued)
		if got.Name != "store/deep" || got.Every != "6h" || got.Paused != c.paused || got.Held != c.held || got.AreaRun != c.area ||
			got.State != c.state || got.QueuedBy != c.by || got.QueuedWhy != c.why {
			t.Errorf("%s: row %+v", c.name, got)
		}
	}
}

// checkPausedJobs: the network jobs of the tasks and reviews features show paused with their error, the rest run.
func checkPausedJobs(t *testing.T, d *web.Dashboard, b *Board) {
	t.Helper()

	if !slices.EqualFunc(d.Checks, b.Checks, func(x, y web.CheckRow) bool { return reflect.DeepEqual(x, y) }) {
		t.Errorf("checks %+v, want %+v", d.Checks, b.Checks)
	}

	for i := range d.Jobs {
		s := &d.Jobs[i]
		net := slices.Contains(testIDs(func(j *JobSpec) bool { return j.Class == JobClassNetwork }), s.Name)

		if want := net; s.Paused != want || s.Net != net ||
			(want && (s.State != stateHeld || s.Error != b.Jobs[s.Name].Error)) {
			t.Errorf("job %+v, paused want %v", s, want)
		}
	}
}

func TestDashboardResearch(t *testing.T) {
	t.Parallel()

	b := Board{
		Research: []ResearchReport{{Slug: "queue-lag", Title: "Why it lags", At: 5, Files: []string{"report.md"}},
			{Slug: "retries", Continue: true}},
		Actions: map[string]Action{"queue-lag": {Cmd: "research-delete", State: ActionRunning}},
	}

	d := Build(&b, nil, "", &release.Tagging{})
	if len(d.Research) != 2 || d.Research[0].Slug != "queue-lag" || d.Research[0].Title != "Why it lags" || d.Research[0].Act == nil {
		t.Fatalf("research rows: %+v", d.Research)
	}

	for i, kept := range []bool{false, true} {
		if can := d.Research[i].Can; can[web.CanContinue] != kept || !can[web.CanFresh] {
			t.Errorf("%s can %v, want continue %v and fresh", d.Research[i].Slug, can, kept)
		}
	}
}

func TestRolloutRowResult(t *testing.T) {
	t.Parallel()

	checked := []rollouts.Check{{Name: "0m", Verdict: rollouts.OK}}
	b := &Board{man: testMan, RolloutChats: map[int64]bool{1: true, 2: true, 4: true, 5: true}, Rollouts: []*rollouts.Rollout{
		{ID: 1, Service: "a", Status: rollouts.Done, Checks: checked},
		{ID: 2, Service: "b", Status: rollouts.Stopped, Checks: checked},
		{ID: 3, Service: "c", Status: rollouts.Done, Checks: checked},
		{ID: 4, Service: "d", Status: rollouts.Running, Checks: append(slices.Clone(checked), rollouts.Check{Name: "30m"})},
		{ID: 5, Service: "e", Status: rollouts.Running, Checks: []rollouts.Check{{Name: "0m"}}},
	}}

	want := map[int64][3]bool{1: {true, true, true}, 2: {true, true, true}, 3: {false, true, true},
		4: {false, true, false}, 5: {false, false, false}}

	for _, r := range Build(b, nil, "", &release.Tagging{}).Rollouts {
		if got := [3]bool{r.Can[web.CanContinue], r.Can[web.CanFresh], r.Can["delete"]}; got != want[r.ID] {
			t.Errorf("rollout %d continue, fresh, delete: %v, want %v", r.ID, got, want[r.ID])
		}
	}
}

func TestBuildRepoFacts(t *testing.T) {
	t.Parallel()

	d := Build(&Board{man: testMan}, nil, "", &release.Tagging{})
	if d.RepoFacts == nil || len(d.RepoFacts) != 0 || !slices.Equal(d.Repos, []string{"patrol"}) {
		t.Errorf("no facts: %#v, %v", d.RepoFacts, d.Repos)
	}

	b := Board{RepoFacts: []web.RepoFact{{Repo: "patrol"}, {Repo: "grp/a", Dirty: true}}}

	d = Build(&b, nil, "", &release.Tagging{})
	if !slices.Equal(d.Repos, []string{"patrol", "grp/a"}) || len(d.RepoFacts) != 2 || !d.RepoFacts[1].Dirty {
		t.Errorf("facts %+v, repos %v", d.RepoFacts, d.Repos)
	}

	d.RepoFacts[1].Dirty = false

	if !b.RepoFacts[1].Dirty {
		t.Error("the built page shares the board's facts")
	}
}

func TestDashboardPluginsName(t *testing.T) {
	t.Parallel()

	got := PluginLines([]web.PluginVersion{
		{Marketplace: "acme-market", Profile: "work", Plugin: "rules", Version: "1.5.0", Latest: "1.6.0"},
		{Marketplace: "other-market", Profile: "work", Plugin: "tools", Version: "v1", Latest: "v2"},
		{Marketplace: "acme-market", Profile: "patrol", Plugin: "rules", Version: "1.5.0", Latest: "1.6.0"},
		{Marketplace: "acme-market", Profile: "patrol", Plugin: "rules", Version: "1.5.0", Latest: "1.6.0"},
		{Marketplace: "acme-market", Profile: "work", Plugin: "tools", Version: "2.0", Latest: "2.0"},
		{Marketplace: "acme-market", Profile: "work", Plugin: "snippets"},
	})

	want := []string{"rules 1.5.0 -> 1.6.0 (acme-market, work, patrol)", "tools v1 -> v2 (other-market, work)"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	two := PluginLines([]web.PluginVersion{{Marketplace: "a", Profile: "work", Plugin: "p", Version: "1", Latest: "2"},
		{Marketplace: "b", Profile: "work", Plugin: "p", Version: "1", Latest: "2"}})
	if len(two) != 2 {
		t.Errorf("one plugin in two marketplaces: %q", two)
	}

	if none := PluginLines(nil); len(none) != 0 {
		t.Errorf("empty list: %q", none)
	}
}

func TestMRRowStageWait(t *testing.T) {
	t.Parallel()

	const url = "https://gitlab.test/g/x/-/merge_requests/7"

	tests := []struct {
		name    string
		rebase  bool
		act     map[string]Action
		want    bool
		wantCan bool
		edit    bool // draft and reviewers
	}{
		{"free", false, nil, true, false, true},
		{"rebase pending", true, nil, false, false, true},
		{"command running", false, map[string]Action{url: {Cmd: dispatch.CmdRebase, State: ActionRunning}}, false, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			b := &Board{man: testMan, Actions: tt.act}
			row := mrRow(b, &mrwatch.MROut{URL: url, Rebase: tt.rebase, StageWait: true})

			if row.StageWait != tt.want || row.Can[dispatch.CmdStage] != tt.wantCan {
				t.Errorf("StageWait=%v Can[stage]=%v, want %v %v", row.StageWait, row.Can[dispatch.CmdStage], tt.want, tt.wantCan)
			}

			if row.Can[web.CanDraft] != tt.edit || row.Can[web.CanReviewers] != tt.edit {
				t.Errorf("can %v, want draft and reviewers %v", row.Can, tt.edit)
			}
		})
	}
}

func TestMarkParts(t *testing.T) {
	t.Parallel()

	rows := []web.MRRow{
		{URL: "red", Badge: "CI failed", Tone: toneFail},
		{URL: "held", Badge: "2 threads", Tone: toneYou},
		{URL: "free", Badge: "1 thread", Tone: toneYou},
		{URL: "rebasing", Badge: "CI failed", Tone: toneFail, Can: map[web.Can]bool{dispatch.CmdRebase: true},
			Act: &web.Act{Cmd: dispatch.CmdRebase, State: web.ActState(ActionFailed)}},
	}
	MarkParts(rows, map[string]tracker.MRPart{"red": {ID: 1}, "held": {ID: 2, Step: tracker.StepCode},
		"rebasing": {ID: 3, Step: tracker.StepCode, Rebase: true}})

	for i := range rows {
		if r := &rows[i]; r.URL == "rebasing" && (r.Can[dispatch.CmdRebase] || r.Act != nil) {
			t.Errorf("rebasing row can %v, act %+v; want neither Rebase nor the failed act", r.Can, r.Act)
		}
	}

	got := make([]string, len(rows))

	for i := range rows {
		got[i] = fmt.Sprintf("%s %s %t", rows[i].URL, rows[i].Tone, rows[i].Part != nil)
	}

	if want := []string{"red fail true", "free you false", "held work true", "rebasing work true"}; !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
}

func TestMRRowFailedRebaseOfOldHead(t *testing.T) {
	t.Parallel()

	m := &mrwatch.MROut{URL: "u", SHA: "new"}

	for sha, shown := range map[string]bool{"old": false, "new": true} {
		b := &Board{man: testMan, Actions: map[string]Action{"u": {Cmd: dispatch.CmdRebase, State: ActionFailed, SHA: sha}}}
		if row := mrRow(b, m); (row.Act != nil) != shown {
			t.Errorf("failed on %s: act %+v, want shown %t", sha, row.Act, shown)
		}
	}
}

func TestMRRowCIRunning(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan}

	for name, tt := range map[string]struct {
		m    mrwatch.MROut
		want bool
	}{
		"draft running":   {mrwatch.MROut{Badge: "draft", Draft: true, Pipeline: new("running")}, true},
		"threads pending": {mrwatch.MROut{Badge: "2 threads", Threads: 2, Pipeline: new("pending")}, true},
		"finished":        {mrwatch.MROut{Badge: "draft", Draft: true, Pipeline: new("success")}, false},
		"no pipeline":     {mrwatch.MROut{Badge: "review"}, false},
	} {
		if row := mrRow(b, &tt.m); row.CIRunning != tt.want {
			t.Errorf("%s: CIRunning = %v", name, row.CIRunning)
		}
	}
}

func TestMRRowRepo(t *testing.T) {
	t.Parallel()

	m := &mrwatch.MROut{URL: "https://gitlab.test/g/x/-/merge_requests/7", Repo: "g/x", Reviewers: []string{"ann", "bob"}}
	row := mrRow(&Board{man: testMan}, m)

	if row.Repo != "g/x" || !slices.Equal(row.Reviewers, []string{"ann", "bob"}) {
		t.Errorf("repo %q, reviewers %v; want g/x with ann and bob", row.Repo, row.Reviewers)
	}

	if row.Blocked != "no approval" {
		t.Errorf("blocked %q, want no approval", row.Blocked)
	}
}

func TestDashboardOf(t *testing.T) {
	t.Parallel()

	now := time.Unix(10_000, 0)
	b := dashboardBoard(now)

	d := Build(&b, map[string][]string{"later": {"6h", "24h"}}, "https://jira.example/browse/", &release.Tagging{})

	checkTaskEvents(t, &d)
	checkTopTasks(t, &d)
	checkGroups(t, &d)
	checkTaskButtons(t, &d)
	checkMRRows(t, &d)
	checkRolloutRow(t, &d)
	checkExtend(t, &b)

	jira := d.Jobs[slices.IndexFunc(d.Jobs, func(j web.Job) bool { return j.Name == dispatch.JobJiraTasks })]
	if d.Sessions[1].Name != "chat-1" || jira.State != "error" {
		t.Errorf("sessions %+v jira %+v", d.Sessions, jira)
	}

	if c := d.Leader("steward"); c.Name != agents.Of("steward").Nick || c.State != "idle" || len(d.Leaders) != 3 {
		t.Errorf("steward %+v", c)
	}
}

func TestSplitChanges(t *testing.T) {
	t.Parallel()

	d := web.Dashboard{Groups: []web.TaskGroup{{Tasks: []web.TaskRow{{Key: "A-1"}}}}}
	rows := []web.ChangeRow{
		{At: 5, Text: "new", Task: "A-1"}, {At: 4, Text: "landed", Issue: 7, Task: "A-1"}, {At: 3, Text: "old", Task: "A-1"},
		{At: 2, Text: "gone", Task: "A-9"}, {At: 1, Text: "purged", Key: "A-2"},
	}

	SplitChanges(&d, rows)

	if c := d.Groups[0].Tasks[0].Change; c == nil || c.Text != "new" {
		t.Errorf("task change %+v", c)
	}

	if l := d.Leader("steward").Landed; len(l) != 1 || l[0].Issue != 7 {
		t.Errorf("landed %+v", l)
	}

	if len(d.Changes) != 2 || d.Changes[0].Text != "gone" {
		t.Errorf("changes %+v", d.Changes)
	}
}

func TestChangeRowActs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		kind, who, text string
		tone            web.Tone
	}{
		{PrunedKind("tasks"), patrolName, "pruned 2 finished rollouts", toneIdle},
		{feedReview, "user", "approved pictures!12", toneDone},
		{feedReview, "user", "asked for changes on pictures!12", toneYou},
		{feedDeploy, "user", "deployed !7 charts to stage", toneWork},
		{feedDeploy, "user", "merged !7 charts", toneDone},
		{feedDeploy, "user", "stopped rollout pictures prod v1.2.3", toneIdle},
	}

	for _, c := range cases {
		e := tasks.FeedEvent{At: 5, Kind: c.kind, Who: c.who, Text: c.text}

		row, ok := changeRow(&e)
		if !ok || row.Tone != c.tone || row.Who != c.who || row.Text != c.text || row.Task != "" {
			t.Errorf("%s %q: %+v %v, want tone %s", c.kind, c.text, row, ok, c.tone)
		}
	}
}

func TestReleaseRowUntrackTagged(t *testing.T) {
	t.Parallel()

	const url = "https://gitlab.test/g/x/-/merge_requests/7"

	rel := &release.Release{URL: url, Name: "!7 x", Tag: "v1.2.3"}

	if row := releaseRow(&Board{man: testMan}, rel); !row.Can[dispatch.CmdUntrack] {
		t.Errorf("tagged release: can untrack = false, want true")
	}

	busyBoard := &Board{man: testMan, Actions: map[string]Action{url: {Cmd: dispatch.CmdProd, State: ActionRunning}}}

	if row := releaseRow(busyBoard, rel); row.Can[dispatch.CmdUntrack] {
		t.Errorf("busy release: can untrack = true, want false")
	}
}
