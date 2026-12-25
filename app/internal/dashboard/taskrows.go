package dashboard

import (
	"cmp"
	"fmt"
	"path"
	"slices"

	"patrol/internal/card"
	"patrol/internal/dispatch"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/tasks"
	"patrol/internal/web"
)

func taskGroups(b *Board, ctx map[string]int, browse string) []web.TaskGroup {
	news := taskNews(b)

	groups := map[string][]web.TaskRow{}
	wind := winding(b)
	carded := map[string]bool{}
	taken := map[string]bool{}

	for i := range b.Tasks {
		t := &b.Tasks[i]
		carded[t.Key] = t.Card
		taken[t.Key] = t.Epic && epicTaken(t)
	}

	for i := range b.Tasks {
		t := &b.Tasks[i]
		if t.Epic && !epicTaken(t) {
			continue
		}

		group, row := taskRow(b, t, taskInfo{ctx: ctx, news: news, wind: wind, browse: browse, taken: taken})
		if t.Epic {
			row.Epic = epicView(b, t.Children, carded, browse)
			row.Epic.Design = deref(t.Stage) == tasks.StageDesign // only a stored, unapproved tasks design sets this stage
		}

		groups[group] = append(groups[group], row)
	}

	var out []web.TaskGroup

	for _, s := range groupNames(groups, b.Statuses.Order) {
		if rows := groups[s]; len(rows) > 0 {
			slices.SortStableFunc(rows, func(x, y web.TaskRow) int {
				return cmp.Or(-cmp.Compare(boolInt(x.Planner), boolInt(y.Planner)), cmp.Compare(toneRank(x.Tone), toneRank(y.Tone)))
			})

			out = append(out, web.TaskGroup{Name: s, Open: s == b.Statuses.Start, Tasks: rows})
		}
	}

	return out
}

// epicTaken: an epic with a card, a live planner or an open question.
func epicTaken(t *tasks.Task) bool {
	return t.Led || t.Planner || t.Asks
}

// openEpics are the epics not taken and not done in Jira.
func openEpics(b *Board, browse string) []web.OpenEpic {
	wind := winding(b)
	out := []web.OpenEpic{}

	for i := range b.Tasks {
		t := &b.Tasks[i]
		status, _ := taskStatus(t, b.Statuses.Start)

		if !t.Epic || epicTaken(t) || b.Statuses.IsDone(status) {
			continue
		}

		why := startWhy(b, t, wind)
		out = append(out, web.OpenEpic{Key: t.Key, URL: browseOf(browse, t.Key), Summary: cmp.Or(t.Summary, t.Key),
			Why: why, Status: status, Act: actOf(b.Actions, t.Key), Can: web.Cans{dispatch.CmdStart: why == ""}})
	}

	return out
}

// startWhy is why patrol cannot start the task now; "" when it can.
func startWhy(b *Board, t *tasks.Task, wind map[string]string) string {
	switch {
	case busy(b.Actions, t.Key):
		a := b.Actions[t.Key]

		return a.Cmd + " is " + a.State
	case wind[t.Key] != "":
		return "stopping: " + wind[t.Key]
	case t.Chat != "":
		return "its research chat is open"
	}

	return ""
}

// winding is what each task with a stopping session says of it.
func winding(b *Board) map[string]string {
	wind := map[string]string{}

	for i := range b.Sessions {
		s := &b.Sessions[i]

		if s.Task != "" && s.Wind != "" {
			wind[s.Task] = cmp.Or(wind[s.Task], s.Name+" "+cmp.Or(stopState()[s.Wind], s.Wind))
		}
	}

	return wind
}

// epicView is a taken epic's progress and child rows, in rank order.
func epicView(b *Board, children []tasks.EpicChild, carded map[string]bool, browse string) *web.EpicView {
	v := &web.EpicView{Total: len(children), Children: make([]web.EpicChildRow, 0, len(children))}

	for _, c := range children {
		done := b.Statuses.IsDone(c.Status)
		if done {
			v.Done++
		}

		v.Children = append(v.Children, web.EpicChildRow{Key: c.Key, URL: browseOf(browse, c.Key), Summary: c.Summary,
			Status: c.Status, Assignee: c.Assignee, Mine: c.Mine, Working: c.Status == b.Statuses.Start, Done: done, Card: carded[c.Key],
			BlockedBy: append([]string{}, c.BlockedBy...)})
	}

	return v
}

// taskInfo is what a task row takes from beyond its task.
type taskInfo struct {
	ctx    map[string]int
	news   map[string][]string
	wind   map[string]string
	browse string
	taken  map[string]bool // the taken epics
}

// taskNews are each task's unseen and pending event counts.
func taskNews(b *Board) map[string][]string {
	news := map[string][]string{}

	for i := range b.Watch {
		w := &b.Watch[i]

		if len(w.Fresh) > 0 {
			news[w.Key] = append(news[w.Key], fmt.Sprintf("%d new", len(w.Fresh)))
		}

		if len(w.Pending) > 0 {
			news[w.Key] = append(news[w.Key], fmt.Sprintf("%d for foreman", len(w.Pending)))
		}
	}

	return news
}

// groupNames are the statuses in their order, then any other, then the epics.
func groupNames(groups map[string][]web.TaskRow, order []string) []string {
	names := slices.Clone(order)

	for _, s := range append(slices.DeleteFunc(sortedKeys(groups), func(s string) bool { return s == epicsGroup }), epicsGroup) {
		if !slices.Contains(names, s) {
			names = append(names, s)
		}
	}

	return names
}

// taskRow is a task's row and the group it goes in.
func taskRow(b *Board, t *tasks.Task, in taskInfo) (string, web.TaskRow) {
	status, group := taskStatus(t, b.Statuses.Start)
	stage := deref(t.Stage)
	shown, waits := shownStage(t, &b.Statuses, b.Holds[t.Key])
	row := web.TaskRow{Key: t.Key, URL: browseOf(in.browse, t.Key), Summary: cmp.Or(t.Summary, t.Key), Status: status,
		Line: cmp.Or(waits, shown, string(toneIdle)), Stage: shown, Tone: cmp.Or(stageTone()[shown], toneIdle), Planner: t.Planner,
		NoCard: !t.Card, Stopped: t.Stopped, Run: string(t.Run), Chat: t.Chat,
		NoTask: card.IsNoTask(t.Key), Closed: b.Statuses.IsDone(status), Stopping: in.wind[t.Key], Workers: len(t.Steps), Ctx: in.ctx[t.Key],
		News: in.news[t.Key], Act: actOf(b.Actions, t.Key), Runs: b.TaskRuns[t.Key]}

	taskWatch(b, &row)

	if !t.Epic && t.EpicKey != "" {
		row.InEpic = &web.EpicRef{Key: t.EpicKey, Title: t.EpicTitle, URL: browseOf(in.browse, t.EpicKey), Led: in.taken[t.EpicKey]}
	}

	if waits != "" {
		row.Tone = toneIdle

		if tickDue(t, &b.Statuses, b.Holds[t.Key]) {
			row.Tone = toneYou
		}
	}

	if t.Chat != "" {
		row.Tone, row.Line = toneWork, chatLabel
	}

	if t.Asks {
		row.Tone, row.Line = toneYou, askLabel
	}

	row.Asks = t.Asks
	row.You = row.Tone == toneYou

	if row.NoTask {
		row.URL = ""
	}

	for _, w := range t.Worktrees {
		if repo := path.Base(w.Repo); !slices.Contains(row.Repos, repo) {
			row.Repos = append(row.Repos, repo)
		}

		row.Trees = append(row.Trees, web.WorktreeRow{Repo: path.Base(w.Repo), Dir: w.Repo, Branch: w.Branch, Path: w.Path})
	}

	if waits != "" || slices.Contains(release.Releasable(), stage) || t.EpicFinished(&b.Statuses) {
		row.Hold = b.Holds[t.Key]
	}

	row.Can = taskCan(b, t, &row, status, stage)

	return group, row
}

// taskCan is which buttons a task row offers.
func taskCan(b *Board, t *tasks.Task, row *web.TaskRow, status, stage string) map[web.Can]bool {
	free := !busy(b.Actions, t.Key) && row.Stopping == ""
	idle := free && row.Chat == "" // an open research chat holds the task: no start, chat, drop, purge or release
	can := map[web.Can]bool{
		dispatch.CmdStart: !t.PlannerRan && idle && !t.Epic, dispatch.CmdRestart: row.Planner && free, dispatch.CmdForce: row.Stopping != "",
		dispatch.CmdTaskChat: !row.Planner && idle && !t.Epic,
		dispatch.CmdCard:     t.Card, dispatch.CmdSeen: row.Fresh,
	}
	stopCan(can, t, row, free, stage)
	endCan(can, row, idle, b.Statuses.IsDone(status), stage, row.Hold)
	can[dispatch.CmdRelease] = can[dispatch.CmdRelease] && !t.Foreign

	// A running planner does not forbid an epic's release, which ends it.
	if t.Epic {
		can[dispatch.CmdRelease] = t.EpicFinished(&b.Statuses) && idle && len(row.Hold) == 0
		can[dispatch.CmdPurge] = can[dispatch.CmdPurge] && t.Led
	}

	return can
}

// stopCan adds stop, resume and begin: a stopped task comes back by Continue once the planner ran, else by Start.
func stopCan(can map[web.Can]bool, t *tasks.Task, row *web.TaskRow, free bool, stage string) {
	early := slices.Contains([]string{"", tasks.StageResearch, tasks.StageDesign}, stage)

	can[dispatch.CmdStop] = free && (!t.Epic || epicTaken(t)) && !t.Stopped && (row.Planner || tasks.Active(t))
	can[dispatch.CmdTaskResume] = t.Stopped && free && (t.PlannerRan || !early)
	can[web.CanBegin] = can[dispatch.CmdStart] && early
}

// taskStatus is the task's Jira status, start when unset, and the group it shows in.
func taskStatus(t *tasks.Task, start string) (status, group string) {
	status = start
	if t.Status != nil && *t.Status != "" && *t.Status != start {
		status = *t.Status
	}

	group = status
	if t.Epic {
		group = epicsGroup
	}

	return status, group
}

// endCan adds the drop, purge and release buttons; drop and purge need the planner off, purge and release no cached blocker.
func endCan(can map[web.Can]bool, row *web.TaskRow, free, closed bool, stage string, holds []string) {
	can[dispatch.CmdDrop] = row.NoTask && !row.Planner && free
	unheld := !row.NoTask && free && len(holds) == 0
	can[dispatch.CmdPurge] = unheld && !row.Planner && closed
	can[dispatch.CmdRelease] = unheld && !closed && slices.Contains(release.Releasable(), stage)
}

// taskWatch adds the task's MR events to its row; pending ones wait for the foreman, never calling the planner.
func taskWatch(b *Board, row *web.TaskRow) {
	for i := range b.Watch {
		w := &b.Watch[i]

		if w.Key == row.Key {
			row.Fresh, row.Events = len(w.Fresh) > 0, taskEvents(w)
			row.SeenID = slices.Max(append([]int64{0}, w.FreshID...))
		}
	}
}

// Startable are the keys of the In Progress tasks the planner never ran for and whose design is not yet approved.
func Startable(b *Board) []string {
	var keys []string

	for _, g := range taskGroups(b, nil, "") {
		if g.Name != b.Statuses.Start {
			continue
		}

		for i := range g.Tasks {
			r := &g.Tasks[i]

			if r.Can[web.CanBegin] && !r.Stopped {
				keys = append(keys, r.Key)
			}
		}
	}

	return keys
}

// taskEvents merges the unseen and the pending events of a task, newest first.
func taskEvents(w *mrwatch.TaskOut) []web.EventRow {
	at := func(times []int64, i int) int64 {
		if i < len(times) {
			return times[i]
		}

		return 0
	}

	type ev struct {
		row web.EventRow
		at  int64
	}

	var all []ev

	left := slices.Clone(w.Pending)

	forForeman := make([]bool, len(w.Fresh))

	for i := len(w.Fresh) - 1; i >= 0; i-- {
		if j := slices.Index(left, w.Fresh[i]); j >= 0 {
			left = slices.Delete(left, j, j+1)
			forForeman[i] = true
		}
	}

	for i, text := range w.Fresh {
		all = append(all, ev{web.EventRow{Text: text, ForForeman: forForeman[i], Fresh: true}, at(w.FreshAt, i)})
	}

	for i, text := range w.Pending {
		if j := slices.Index(left, text); j >= 0 {
			left = slices.Delete(left, j, j+1)

			all = append(all, ev{web.EventRow{Text: text, ForForeman: true}, at(w.PendingAt, i)})
		}
	}

	slices.Reverse(all)
	slices.SortStableFunc(all, func(x, y ev) int { return -cmp.Compare(x.at, y.at) })

	out := slices.Grow([]web.EventRow(nil), len(all))

	for _, e := range all {
		e.row.Ts = e.at
		out = append(out, e.row)
	}

	return out
}

// PlannerAsk is the page's form of a planner question; nil stays nil.
func PlannerAsk(a *tasks.Ask) *web.PlannerAsk {
	if a == nil {
		return nil
	}

	return &web.PlannerAsk{ID: a.ID, At: a.At, Question: a.Question, Options: a.Options, Answered: a.Answered,
		AnswerKey: a.AnswerKey, AnswerText: a.AnswerText}
}
