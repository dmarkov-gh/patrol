package dashboard

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/cmux"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

type (
	// Sidebar is the board as cmux/patrol.js reads it from patrol's workspace description, small enough for one cmux
	// event (16 KB); the planner stays the first key, which the sidebar finds it by.
	Sidebar struct {
		Name  string `json:"name"`
		State string `json:"state"`
		// Beat is the heartbeat, renewed every BeatEvery seconds.
		Beat      int64 `json:"beat"`
		BeatEvery int64 `json:"beat_every"`
		// Garage counts the Garage rows by kind.
		Garage  []SideGarage          `json:"garage,omitempty"`
		Actions map[string]SideAction `json:"actions,omitempty"`
		// Sessions are the chats without a task and every session a stop waits for.
		Sessions   []SideSession `json:"sessions,omitempty"`
		Stop       bool          `json:"stop,omitempty"`
		StopAfter  int64         `json:"stop_after"`
		Dashboard  bool          `json:"dashboard,omitempty"`
		Surface    string        `json:"surface,omitempty"`
		NoDockPage bool          `json:"no_dock_page,omitempty"`
		Page       string        `json:"page,omitempty"`
		BridgeTab  bool          `json:"bridge_tab,omitempty"`
		// BridgeSurface is the Bridge tab's surface id.
		BridgeSurface string `json:"bridge_surface,omitempty"`
		Stale         bool   `json:"stale,omitempty"`
		Ahead         int    `json:"ahead,omitempty"`
		Files         int    `json:"files,omitempty"`
		// Reload is the reload a land left pending.
		Reload *SideReload `json:"reload,omitempty"`
		// Worktrees are the worktrees with an owner or a devkube lease, for the workspace rows.
		Worktrees []SideWorktree `json:"worktrees,omitempty"`
		// Now is what each chat without a task did last, by session name.
		Now map[string]NowLine `json:"now,omitempty"`
		// Syncs are the folders a workspace row offers Sync on: a checkout or an unowned worktree.
		Syncs []string `json:"syncs,omitempty"`
		// Features are the rows the modules add: a block for each feature and the entries of the Features block.
		Features []features.SidebarRow `json:"features,omitempty"`
	}

	// SideAction is the State of a target's last command and when it changed.
	SideAction struct {
		State string `json:"state"`
		At    int64  `json:"at"`
	}

	// SideReload says whether the pending reload holds new work back.
	SideReload struct {
		Critical bool `json:"critical,omitempty"`
	}

	// SideSession is a running session; Wind and WindAt say a stop waits for it and since when.
	SideSession struct {
		Name      string       `json:"name"`
		Kind      session.Kind `json:"kind"`
		Task      string       `json:"task,omitempty"`
		Title     string       `json:"title,omitempty"`
		Workspace string       `json:"workspace,omitempty"`
		Surface   string       `json:"surface,omitempty"`
		Wind      string       `json:"wind,omitempty"`
		WindAt    int64        `json:"wind_at,omitempty"`
	}

	// SyncTarget is a folder `repo-sync` takes: Kind is SyncCheckout or SyncWorktree, Repo the checkout's repo.
	SyncTarget struct{ Path, Kind, Repo string }

	// sideTask is an active task's sidebar row: PlannerAsks is the planner's own question, Asks that or a part's or a due
	// release, Visible past research or moving, Idle shown but moved by nobody, Deploy a waiting prod deploy no part shows.
	sideTask struct {
		Key                            string
		PlannerAsks, Asks              bool
		Visible, Idle, Stopped, Deploy bool
		PartRows                       []SidePart
		// Progress are a led epic's closed tasks and its next one.
		Progress []string
	}

	// SideLeader is a leader's row: its intake, Used of Slots, Busy steps running, Asking the user, Queued messages.
	SideLeader struct {
		Role    string `json:"role"`
		Name    string `json:"name"`
		On      bool   `json:"on"`
		Slots   int    `json:"slots,omitempty"`
		Used    int    `json:"used,omitempty"`
		Busy    int    `json:"busy,omitempty"`
		Asking  int    `json:"asking,omitempty"`
		Queued  int    `json:"queued,omitempty"`
		Held    int    `json:"held,omitempty"`
		Running bool   `json:"running,omitempty"`
		// AskingIDs are the steward's issues waiting for the user, by id.
		AskingIDs []int64 `json:"asking_ids,omitempty"`
		// Holders are the refs of the items holding a slot; Used is their count.
		Holders []string `json:"holders,omitempty"`
		// Triaging are the new issues a running triage takes beside its own.
		Triaging []int64 `json:"triaging,omitempty"`
		// Stuck are the first held items with why; Held counts them all.
		Stuck []SideStuck `json:"stuck,omitempty"`
	}

	// SideGarage is the count N of the Garage rows of one Kind.
	SideGarage struct {
		Kind string `json:"kind"`
		N    int    `json:"n"`
	}

	// SideStuck is a held item the flow handed to its leader, with the reason cut to one line.
	SideStuck struct {
		ID     int64  `json:"id"`
		Reason string `json:"reason"`
	}

	// SideWorktree is a worktree's owner (task, part, issue or review, Ref its id, Task its task) and devkube namespace.
	SideWorktree struct {
		Path    string `json:"path"`
		Owner   string `json:"owner,omitempty"`
		Ref     string `json:"ref,omitempty"`
		Task    string `json:"task,omitempty"`
		Devkube string `json:"devkube,omitempty"`
	}
)

// The kinds of a SyncTarget.
const (
	SyncCheckout = "checkout"
	SyncWorktree = "worktree"
)

// SyncTargets lists the checkouts that read and exist, patrol's own left out, and the worktrees with no owner, a path with
// whitespace left out as a command takes no such argument.
func SyncTargets(facts []web.RepoFact) []SyncTarget {
	var out []SyncTarget

	add := func(path, kind, repo string) {
		if path != "" && !strings.ContainsAny(path, " \t\n") {
			out = append(out, SyncTarget{Path: path, Kind: kind, Repo: repo})
		}
	}

	for k := range facts {
		f := &facts[k]

		if f.Error == "" && !f.NoCheckout && f.Repo != patrolName {
			add(f.Path, SyncCheckout, f.Repo)
		}

		for _, w := range f.Worktrees {
			if w.Owner == "" {
				add(w.Path, SyncWorktree, f.Repo)
			}
		}
	}

	return out
}

const (
	jobOverdue = "overdue"
	askLabel   = "asks you"
	chatLabel  = "in chat"
	stuckShown = 3
	stuckRunes = 120
	askedShown = 3
	titleRunes = 40 // a review's title, just past the sidebar's width

	labelProdWaits = "ready for prod"
)

// The routes of the leaders' pages and of the pages their rows open or light for.
const (
	issuesRoute  = "issues"
	tasksRoute   = "tasks"
	reviewsRoute = "reviews"
	chatsRoute   = "chats"
	taskPages    = "task"
)

// NewStuck is a held item with its reason cut to the first line and stuckRunes runes.
func NewStuck(id int64, reason string) SideStuck {
	return SideStuck{ID: id, Reason: cutLine(reason, stuckRunes)}
}

// cutLine is the first line of s cut to n runes.
func cutLine(s string, n int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	r := []rune(strings.TrimSpace(line))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}

	return string(r)
}

// Stuck are the first stuckShown of items, which arrive sorted by id.
func Stuck(items []SideStuck) []SideStuck {
	return items[:min(len(items), stuckShown)]
}

func sidebarOf(n *Board) Sidebar {
	s := Sidebar{
		Name: n.Name, State: n.State, Beat: n.Beat, BeatEvery: n.BeatEvery,
		Stop: n.Stop != nil, StopAfter: n.StopAfter, Dashboard: n.Dashboard != "",
		Surface: n.Surface, NoDockPage: n.NoDockPage, Page: n.Page, BridgeTab: n.BridgeTab, BridgeSurface: n.BridgeSurface,
		Stale: n.Stale,
		Ahead: len(n.Ahead), Files: n.Files,
	}

	if n.Reload != nil {
		s.Reload = &SideReload{Critical: n.Reload.Critical}
	}

	for target := range n.Actions {
		if s.Actions == nil {
			s.Actions = map[string]SideAction{}
		}

		s.Actions[target] = SideAction{State: n.Actions[target].State, At: n.Actions[target].At}
	}

	sideSessions(n, &s)
	sideWorktrees(n, &s)

	for _, t := range SyncTargets(n.RepoFacts) {
		s.Syncs = append(s.Syncs, t.Path)
	}

	return s
}

// sideSessions keeps the chats without a task, with their Now lines, and the sessions a stop waits for.
func sideSessions(n *Board, s *Sidebar) {
	for k := range n.Sessions {
		x := &n.Sessions[k]
		chat := x.Kind == session.KindChat && x.Task == ""

		if chat || x.Wind != "" {
			s.Sessions = append(s.Sessions, SideSession{Name: x.Name, Kind: x.Kind, Task: x.Task, Title: x.Title,
				Workspace: x.Workspace, Surface: x.Surface, Wind: x.Wind, WindAt: x.WindAt})
		}

		if l, ok := n.Now[x.Name]; ok && chat {
			if s.Now == nil {
				s.Now = map[string]NowLine{}
			}

			s.Now[x.Name] = l
		}
	}
}

// sideWorktrees keeps the worktrees that have an owner or a devkube lease.
func sideWorktrees(n *Board, s *Sidebar) {
	for k := range n.RepoFacts {
		for _, w := range n.RepoFacts[k].Worktrees {
			if w.Owner != "" || w.Devkube != "" {
				s.Worktrees = append(s.Worktrees, SideWorktree{Path: w.Path, Owner: w.Owner, Ref: w.Ref, Task: w.Task,
					Devkube: w.Devkube})
			}
		}
	}
}

// shownRows are the rows the sidebar gets: no block row of a feature the user hid, no OnPage row whose page is not open, a
// part without its Lit, which cmux/patrol.js does not read.
func shownRows(n *Board, rows []features.SidebarRow, page string) []features.SidebarRow {
	hidden := map[string]bool{}
	for i := range n.Features {
		hidden[n.Features[i].Name] = n.Features[i].Sidebar == web.SidebarHidden
	}

	rows = slices.DeleteFunc(rows, func(r features.SidebarRow) bool {
		return !r.Entry && hidden[r.Feature] || r.OnPage && !r.Lights(page)
	})

	for i := range rows {
		if rows[i].Shape == features.RowPart {
			rows[i].Lit = nil
		}
	}

	return rows
}

// publishedLeader is the role's published state, nil before the first items pass.
func publishedLeader(n *Board, role string) *SideLeader {
	if i := slices.IndexFunc(n.Leaders, func(l SideLeader) bool { return l.Role == role }); i >= 0 {
		return &n.Leaders[i]
	}

	return nil
}

// blockOff says the leader's row stands alone: the feature it leads is not live or its intake is off.
func blockOff(n *Board, role string) bool {
	if l := publishedLeader(n, role); l != nil && !l.On {
		return true
	}

	return ledDown(n, role)
}

// ledDown says the feature the role leads is not live; a board with no features may have no manifest.
func ledDown(n *Board, role string) bool {
	return slices.ContainsFunc(n.Features, func(f web.FeatureRow) bool { return !f.Live && f.Name == n.man.LedBy(role) })
}

// leaderRow heads the block of the feature the role leads; before the first items pass it has no state and no menu.
func leaderRow(n *Board, role, route, text string) features.SidebarRow {
	row := features.SidebarRow{Key: "l:" + role, Shape: features.RowLeader, Tone: features.ToneIdle, Text: text, Route: route}

	l := publishedLeader(n, role)
	if l == nil {
		return row
	}

	sign := func(kind string, count int) {
		row.Signs = append(row.Signs, features.SidebarSign{Kind: kind, Count: count})
	}

	down := ledDown(n, role)

	switch {
	case l.Held > 0 && !down:
		row.Tone = features.ToneFail

		sign(features.SignHeld, l.Held)
	case l.Asking > 0 && !down:
		row.Tone = features.ToneYou

		sign(features.SignAsks, l.Asking)
	case l.Busy > 0:
		row.Tone = features.ToneWork

		sign(features.SignWork, l.Busy)
	case l.Running:
		row.Tone = features.ToneWork
	case !l.On:
		sign(features.SignPaused, 0)
	}

	if l.Queued > 0 {
		sign(features.SignQueued, l.Queued)
	}

	if !down {
		row.Sub = leaderLine(l)
	}

	item := features.SidebarAction{Label: "Start intake", Icon: features.ActionPlay, Command: dispatch.CmdIntake + " " + role + " on"}
	if l.On {
		item = features.SidebarAction{Label: "Stop intake", Icon: features.ActionPause, Command: dispatch.CmdIntake + " " + role + " off"}
	}

	row.Menu = []features.SidebarAction{item}

	return row
}

// leaderLine is the leader's first stuck item, else the first askedShown items waiting for the user: "#1 #2 #3 +1".
func leaderLine(l *SideLeader) string {
	if l.Held > 0 && len(l.Stuck) > 0 {
		return fmt.Sprintf("#%d", l.Stuck[0].ID)
	}

	shown := min(len(l.AskingIDs), askedShown)
	words := make([]string, 0, shown+1)

	for _, id := range l.AskingIDs[:shown] {
		words = append(words, fmt.Sprintf("#%d", id))
	}

	if rest := len(l.AskingIDs) - shown; rest > 0 {
		words = append(words, fmt.Sprintf("+%d", rest))
	}

	return strings.Join(words, " ")
}

// IssueRows is the steward's leader row.
func IssueRows(n *Board) []features.SidebarRow {
	return []features.SidebarRow{leaderRow(n, leader.Steward, issuesRoute, "Issues")}
}

// TaskRows are the foreman's leader row, then each listed task with its research chat and open parts.
func TaskRows(n *Board) []features.SidebarRow {
	head := leaderRow(n, leader.Foreman, tasksRoute, "Tasks")
	head.Lit = []string{tasksRoute, chatsRoute, taskPages}

	out := []features.SidebarRow{head}
	if blockOff(n, leader.Foreman) {
		return out
	}

	list := sideTasks(n)
	for k := range list {
		out = append(out, list[k].row(n))

		if chat, ok := list[k].chatRow(n); ok {
			out = append(out, chat)
		}

		for i := range list[k].PartRows {
			out = append(out, list[k].partRow(&list[k].PartRows[i]))
		}
	}

	return out
}

// sideTasks are the listed tasks by project and number.
func sideTasks(n *Board) []sideTask {
	pending := map[string]int{}
	for k := range n.Watch {
		pending[n.Watch[k].Key] = len(n.Watch[k].Pending)
	}

	var out []sideTask

	for k := range n.Tasks {
		t := &n.Tasks[k]
		if !sideListed(t, &n.Statuses, n.Holds[t.Key]) {
			continue
		}

		var row sideTask

		row.fill(n, t, pending[t.Key])
		out = append(out, row)
	}

	slices.SortStableFunc(out, func(a, b sideTask) int { return compareKeys(a.Key, b.Key) })

	return out
}

// compareKeys orders task keys by project, then by number, so ABC-999 stands before ABC-1000.
func compareKeys(a, b string) int {
	split := func(key string) (project string, number int) {
		i := strings.LastIndex(key, "-")
		number, _ = strconv.Atoi(key[i+1:])

		return key[:max(i, 0)], number
	}

	projectA, numberA := split(a)
	projectB, numberB := split(b)

	return cmp.Or(cmp.Compare(projectA, projectB), cmp.Compare(numberA, numberB), cmp.Compare(a, b))
}

// sideListed says the sidebar lists the task: it is done and not yet released with Jira status In Progress,
// or active with Jira status In Progress or done, or a finished epic, or one that waits for the user's tick.
func sideListed(t *tasks.Task, st *tasktracker.Statuses, holds []string) bool {
	if t.EpicFinished(st) || tickDue(t, st, holds) {
		return true
	}

	if releaseOpen(t, st) {
		status, _ := taskStatus(t, st.Start)

		return status == st.Start
	}

	if !tasks.Active(t) {
		return false
	}

	status, _ := taskStatus(t, st.Start)

	return status == st.Start || st.IsDone(status)
}

func (r *sideTask) fill(n *Board, t *tasks.Task, pending int) {
	r.Key, r.Stopped, r.PartRows = t.Key, t.Stopped, slices.Clone(n.PartRows[t.Key])
	r.PlannerAsks, r.Asks = t.Asks, t.Asks || n.PartAsks[t.Key] > 0

	for k := range r.PartRows {
		p := &r.PartRows[k]
		if p.Step != labelAwaitMerge && p.Step != tracker.StepTeamReview || p.MR == "" {
			continue
		}

		i := slices.IndexFunc(n.MRs, func(m mrwatch.MROut) bool { return m.URL == p.MR })

		switch {
		case i < 0:
		case p.Step == labelAwaitMerge:
			p.Blocked = mergeBlock(&n.MRs[i])
			_, p.Tone = pipelineState(&n.MRs[i])
		default:
			// A part of class you may wait for the user's answer, not for reviewers.
			label, tone := teamState(&n.MRs[i])
			if p.Class != ClassYou || label != labelAwaitReview && label != labelApprovalReset {
				p.Blocked, p.Tone = label, tone
			}
		}
	}

	r.Progress = epicProgress(t, &n.Statuses)

	r.Visible = taskVisible(t, r.PartRows, n.PartAsks[t.Key], pending)
	r.Idle = r.Visible && !t.Stopped && !taskMoved(t, r.PartRows, n.PartAsks[t.Key], pending)

	r.keepUnreleased(n, t)
	r.markProdDeploy(n, t.Key)
}

// markProdDeploy puts a prod deploy that waits for the user on the open parts holding its MR, else on the task.
func (r *sideTask) markProdDeploy(n *Board, key string) {
	for i := range n.Releases {
		rel := &n.Releases[i]
		if rel.Key != key || rel.Tag == "" || rel.Prod != release.ProdManual {
			continue
		}

		held := false

		for k := range r.PartRows {
			if p := &r.PartRows[k]; p.MR == rel.URL {
				p.Class, p.Step, p.Blocked, p.Tone, held = ClassYou, labelProdWaits, "", "", true
			}
		}

		r.Deploy = r.Deploy || !held
		r.Visible, r.Idle = true, false
	}
}

// keepUnreleased shows a done task until its release; it asks the user once the release or a tick is due.
func (r *sideTask) keepUnreleased(n *Board, t *tasks.Task) {
	holds := n.Holds[t.Key]

	due := tickDue(t, &n.Statuses, holds)
	if !due && !releaseOpen(t, &n.Statuses) {
		return
	}

	r.Visible, r.Idle = true, false
	r.Asks = r.Asks || due || releaseWaits(t, &n.Statuses, holds)
}

// epicProgress is "done/total" of a led epic's tasks, then the number of the first open one nothing blocks.
func epicProgress(t *tasks.Task, st *tasktracker.Statuses) []string {
	if !t.Led || len(t.Children) == 0 {
		return nil
	}

	done, next := t.Progress(st)

	out := []string{fmt.Sprintf("%d/%d", done, len(t.Children))}
	if next != nil {
		out = append(out, "next "+next.Key[strings.LastIndex(next.Key, "-")+1:])
	}

	return out
}

func (r *sideTask) route() string { return taskPages + "/" + r.Key }

// row is the task's key in its tone and, on the right, what no part under it shows.
func (r *sideTask) row(n *Board) features.SidebarRow {
	row := features.SidebarRow{Key: "t:" + r.Key, Shape: features.RowTask, Level: 1, Tone: features.ToneWork, Text: r.Key,
		Route: r.route(), Menu: []features.SidebarAction{{Label: "Copy " + r.Key, Copy: r.Key}}, OnPage: !r.Visible,
		Workspace: &features.SidebarWorkspace{Stop: r.Key}}

	switch {
	case r.Asks:
		row.Tone = features.ToneYou
	case r.Stopped || r.Idle:
		row.Tone = features.ToneIdle
	}

	partAsks := slices.ContainsFunc(r.PartRows, func(p SidePart) bool { return p.Class == ClassYou })

	if r.PlannerAsks || r.Asks && !partAsks {
		row.Right = append(row.Right, features.SidebarWord{Text: askLabel, Tone: features.ToneYou})
	}

	if r.Deploy {
		row.Right = append(row.Right, features.SidebarWord{Text: labelProdWaits, Tone: features.ToneYou})
	}

	for _, word := range r.Progress {
		row.Right = append(row.Right, features.SidebarWord{Text: word, Tone: features.ToneIdle})
	}

	if n.Browse != "" {
		row.Menu = append(row.Menu, features.SidebarAction{Label: "Open in Jira", URL: n.Browse + r.Key})
	}

	if s := taskSession(n, session.KindPlanner, r.Key); s != nil && s.Workspace != "" {
		row.Workspace.ID, row.Workspace.Mode = s.Workspace, features.WorkspaceBell
		row.Workspace.Surface = sharedTab(n, s, cmux.OwnWorkspace())
	}

	return row
}

// chatRow is the task's research chat, when it runs in a workspace.
func (r *sideTask) chatRow(n *Board) (features.SidebarRow, bool) {
	s := taskSession(n, session.KindChat, r.Key)
	if s == nil || s.Workspace == "" {
		return features.SidebarRow{}, false
	}

	return features.SidebarRow{Key: "x:" + s.Name, Level: 1, Text: "Research chat", Route: r.route(), OnPage: !r.Visible,
		Workspace: &features.SidebarWorkspace{ID: s.Workspace, Mode: features.WorkspaceRow,
			Surface: sharedTab(n, s, cmux.OwnWorkspace())}}, true
}

// sharedTab is the tab of s where patrol, in its workspace own, or another session shares its workspace, else "": a tab
// id on every row would not fit one cmux event, and alone s has the workspace's terminal.
func sharedTab(n *Board, s *session.Session, own string) string {
	if s.Workspace == own || slices.ContainsFunc(n.Sessions, func(x session.Session) bool {
		return x.Name != s.Name && x.Workspace == s.Workspace
	}) {
		return s.Surface
	}

	return ""
}

// taskSession is the task's running session of kind.
func taskSession(n *Board, kind session.Kind, key string) *session.Session {
	if i := slices.IndexFunc(n.Sessions, func(s session.Session) bool { return s.Kind == kind && s.Task == key }); i >= 0 {
		return &n.Sessions[i]
	}

	return nil
}

// partRow is an open part; a quiet one and each part of a task that is not visible show only on the task's pages.
func (r *sideTask) partRow(p *SidePart) features.SidebarRow {
	row := features.SidebarRow{Key: fmt.Sprintf("p:%d", p.ID), Shape: features.RowPart, Level: 1, Tone: partTone(p), Text: p.Name,
		Status: cmp.Or(p.Blocked, p.Step), Route: fmt.Sprintf("%s/part/%d", r.route(), p.ID)}

	if !r.Visible || quietPart(p) {
		row.OnPage, row.Lit = true, []string{r.route()}
	}

	if p.Repo != "" && p.Branch != "" {
		row.Menu = []features.SidebarAction{{Label: "Open in a terminal", Icon: features.ActionTerminal,
			Command: strings.Join([]string{dispatch.CmdConsole, r.Key, p.Repo, p.Branch}, " ")}}
	}

	return row
}

// quietPart says nobody but patrol has to act on the part.
func quietPart(p *SidePart) bool {
	return p.Class != ClassYou && p.Class != ClassStalled && p.Step != tracker.StepTeamReview && p.Step != labelAwaitMerge
}

// partTone is the sidebar's colour of a part's step.
func partTone(p *SidePart) string {
	switch {
	case p.Class == ClassYou:
		return features.ToneYou
	case p.Class == ClassStalled:
		return features.ToneFail
	case p.Tone != "":
		return p.Tone
	case p.Step == tracker.StepTeamReview || p.Blocked != "":
		return features.ToneTeam
	case p.Class == ClassWork || p.Class == ClassSoon:
		return features.ToneWork
	case p.Class == ClassAfter:
		return features.ToneDone
	}

	return features.ToneIdle
}

// ReviewListed reports whether the sidebar lists the review: it runs or waits for the user.
func ReviewListed(r *Review) bool { return r.Running || slices.Contains(reviewTodo(), r.Status) }

// ReviewRows are the inspector's leader row with its counts, then the reviews in work or waiting for the user.
func ReviewRows(n *Board) []features.SidebarRow {
	out := []features.SidebarRow{leaderRow(n, leader.Inspector, reviewsRoute, "Reviews")}
	if blockOff(n, leader.Inspector) {
		return out
	}

	fresh, auto := 0, 0

	for k := range n.Reviews {
		r := &n.Reviews[k]
		auto += boolN(r.Unseen)

		if !ReviewListed(r) || r.Draft {
			continue
		}

		fresh += boolN(r.Status == reviewNew || r.Status == reviewNewPush)

		out = append(out, reviewRow(r))
	}

	if fresh > 0 {
		out[0].Right = append(out[0].Right, features.SidebarWord{Text: fmt.Sprintf("%d new", fresh), Tone: features.ToneYou})
	}

	if auto > 0 {
		out[0].Right = append(out[0].Right, features.SidebarWord{Text: fmt.Sprintf("%d auto", auto), Tone: features.ToneClaude})
	}

	return out
}

func reviewRow(r *Review) features.SidebarRow {
	row := features.SidebarRow{Key: "r:" + r.ID, Level: 1, Tone: reviewTone(r.Status), Text: cutLine(r.Title, titleRunes),
		Sub: "!" + r.URL[strings.LastIndex(r.URL, "/")+1:], Status: r.Status, Route: reviewsRoute + "/" + r.ID,
		Menu: []features.SidebarAction{{Label: "Copy " + r.ID, Copy: r.ID}}}

	if repo := r.Repo[strings.LastIndex(r.Repo, "/")+1:]; repo != "" {
		row.Sub += " " + repo
	}

	if r.Status == ReviewPick {
		row.Status = askLabel
	}

	return row
}

// reviewTone is the sidebar's colour of a review's status.
func reviewTone(status string) string {
	switch status {
	case reviewNew, reviewNewPush, reviewFixesPushed, reviewAuthorReplied, reviewToSubmit:
		return features.ToneYou
	case reviewReviewing:
		return features.ToneClaude
	case reviewWaitingForFixes, reviewCommented:
		return features.ToneTeam
	case reviewApproved, ReviewDone:
		return features.ToneDone
	}

	return features.ToneIdle
}
