// Package tasks is the tasks feature: the task, part, release and rollout commands, the task prune job and the classes
// of what finished tasks leave behind.
package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/disk"
	"patrol/sdk/rollouts"
	"patrol/sdk/store"
	"patrol/sdk/tasks"
	"patrol/sdk/tracker"
)

// Name is the tasks feature.
const Name = "tasks"

const (
	agentForeman   = "foreman"
	agentCoder     = "coder"
	agentLead      = "lead"
	agentReviewer  = "reviewer"
	agentTester    = "tester"
	agentPlanner   = "planner"
	agentChat      = "chat"
	agentSteward   = "steward"
	agentInspector = "inspector"
	agentEditor    = "editor"
)

// The event kinds the row and the board sections share.
const (
	eventAnswered = "ask.answered"
	plannerEvents = "planner.*"
	nextEvents    = "next_item.*"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 240

	return sdk.Entry{
		Caps:  []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order: order,
		What:  "The foreman's work on Jira tasks: planner and parts",
		Icon:  sdk.IconShip,
		Needs: []string{"claude", sdk.RoleTracker, sdk.RoleForge, "rollouts", "store"},
		Publishes: sdk.Kinds("tasks.pruned", eventAnswered, plannerEvents, nextEvents, "devkube.*",
			"adopt", "autopilot", "card", "chat", "comment", "conversation", "design", "devkube", "hold", "patrol", "purge",
			"retitle", "review", "task.session", "share", "stage", "steward", "worktree"),
		Settings: []string{"planner_timeout", "call_timeout", "mark_keep", "guide_after", "mark_grace", "stall_after", "ship_timeout",
			"watch_long_run", "empty_keep", "infra_reasons"},
		Lead:   agentForeman,
		Expert: agentForeman,
		Scripts: []sdk.Script{
			{Name: "stuck", Every: 1 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "health", Every: 1 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "load", Every: 24 * time.Hour, Timeout: time.Minute},
		},
		Deep:   24 * time.Hour,
		Route:  Name,
		Grants: grants(),
		Seats: []sdk.Seat{
			{Agent: agentCoder, Sets: []string{sdk.SetRead}},
			{Agent: agentReviewer, Sets: []string{sdk.SetRead}},
			{Agent: agentTester, Plugins: []string{"local@patrol-local"}, Sets: []string{sdk.SetRead}},
			{Agent: agentLead},
			{Agent: agentForeman, Outputs: []string{sdk.OutputTasks}},
		},
	}
}

// Usage groups the feature grants.
const (
	groupChat     = "chat"
	groupTask     = "task"
	groupWorktree = "worktree"
)

func grants() []sdk.Grant {
	expert, session, task := sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession), sdk.GrantSet(sdk.SetTask)
	planner, chat := sdk.GrantSession(sdk.SessionPlanner), sdk.GrantSession(sdk.SessionChat)
	research, reviewChat := sdk.GrantSession(sdk.SessionResearchChat), sdk.GrantSession(sdk.SessionReviewChat)
	agentChat, worktreeChat := sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionWorktreeChat)
	reposChat, lead := sdk.GrantSession(sdk.SessionReposChat), sdk.GrantSeat(agentLead, Name)

	taskOnly := []string{"task design", "task item done", "task item drop", "task item list", "task resume", "task set",
		"task share", "task sync"}
	coderOnly := []string{"worktree cherry-pick", "worktree chmod", "worktree fmt", "worktree import", "worktree mv",
		"worktree replace", "worktree restore", "worktree rm"}
	out := make([]sdk.Grant, 0, len(taskOnly)+len(coderOnly))

	for _, verb := range taskOnly {
		out = append(out, sdk.Grant{Verb: verb, To: []string{task}})
	}

	for _, verb := range coderOnly {
		out = append(out, sdk.Grant{Verb: verb, To: []string{sdk.GrantSeat(agentCoder, Name)}})
	}

	return append(out, []sdk.Grant{
		{Verb: "chat done", To: []string{chat, research, agentChat, worktreeChat, reposChat}},
		{Verb: "chat research", To: []string{chat, research}},
		{Verb: "check", To: []string{task, chat, worktreeChat, reposChat}},
		{Verb: "epic sync", To: []string{task, chat}},
		{Verb: "mr", To: []string{task, chat}},
		{Verb: "part comment", To: []string{planner, research}},
		{Verb: "part link", To: []string{task}},
		{Verb: "part retry", To: []string{research}},
		{Verb: "part show", To: []string{sdk.GrantSet(sdk.SetRead), expert, task}},
		{Verb: "send browse", To: []string{task, chat}},
		{Verb: "ship plan", To: []string{research}},
		{Verb: "task ask", To: []string{planner}},
		{Verb: "task clear", To: []string{planner}},
		{Verb: "task item add", To: []string{task, chat}},
		{Verb: "task log", To: []string{expert, session, lead}},
		{Verb: "task new", To: []string{task, chat, reposChat}},
		{Verb: "task purge", To: []string{planner}},
		{Verb: "task release", To: []string{planner}},
		{Verb: "task show", To: []string{expert, session, lead, reviewChat, sdk.GrantSession(sdk.SessionRollout)}},
		{Verb: "task start", To: []string{chat, reposChat}},
		{Verb: "task stop", To: []string{planner}},
		{Verb: "worktree add", To: []string{task, chat}},
		{Verb: "worktree forget", To: []string{task, chat}},
		{Verb: groupChat, Group: true, To: []string{chat}},
		{Verb: "epic", Group: true, To: []string{planner, research}},
		{Verb: "part", Group: true, To: []string{sdk.GrantKind(sdk.LaunchStep), planner, research}},
		{Verb: groupTask, Group: true, To: []string{planner, chat, research, reposChat}},
		{Verb: groupWorktree, Group: true, To: []string{planner, chat, research}},
	}...)
}

// The class names the module declares.
const (
	classCardDirs    = "card-dirs"
	classMarks       = "marks"
	classRollouts    = "rollouts"
	classRolloutLogs = "rollout-logs"
	classTasks       = "tasks"
	classDebriefs    = "debriefs"
	classScratch     = "task-scratch"
)

// looseFiles are the loose files patrol and its sessions leave in .run, run-relative.
func looseFiles() []string { return []string{"refresh-*.log", "issue-*.md", "renovator-*.md"} }

// scratch are the loose files and the dirs that hold sessions' drafts.
func scratch() []string {
	var out []string
	for _, f := range looseFiles() {
		out = append(out, ".run/"+f)
	}

	return append(out, "tasks/drafts", "tasks/say", "shared/tmp")
}

// Tasks is the module over h.
type Tasks struct {
	h Host
	c Config
}

// postMax caps the text a post tap sends, in runes.
const postMax = 1000

var errNoRun = errors.New("no run")

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	store.Pruner
	tasks.Commands
	tasks.Marks
	tasks.Rows
}

// Config is what the module reads of the site: Work is the card dir, RolloutKeep and MarkKeep the ages from which a
// finished rollout and a mark go.
type Config struct {
	Work        string
	Run         string
	Tasks       *tasks.Tasks
	Rollouts    *rollouts.Repository
	RolloutKeep time.Duration
	MarkKeep    time.Duration
}

// New is the module over h.
func New(h Host, c Config) *Tasks { return &Tasks{h: h, c: c} }

func taskCommands() []sdk.Command {
	task, mr := sdk.Field("task", sdk.ArgTask), sdk.Field("mr", sdk.ArgMR)
	onRepoBranch := []sdk.Arg{task, sdk.Field("repo", sdk.ArgPath), sdk.Field("branch", sdk.ArgPath)}
	onNextItem := []sdk.Arg{task, sdk.Field("id", sdk.ArgID), sdk.Flag("confirmed")}
	tier := []sdk.Arg{sdk.Pick("model"), sdk.Pick("effort")}
	releaseTag := sdk.Field("tag", sdk.ArgToken).Opt() // the site's tag format is checked when the command runs

	return slices.Concat(
		[]sdk.Command{
			sdk.PageCommand(sdk.CmdStart, task, sdk.Field("text", sdk.ArgText).Opt()), sdk.PageCommand(sdk.CmdStartAll),
			sdk.PageCommand(sdk.CmdTaskChat, slices.Concat([]sdk.Arg{task}, tier, []sdk.Arg{sdk.Pick("browser", "none", "chrome", "cmux")})...),
			sdk.PageCommand(sdk.CmdSeen, task, sdk.Field("upto", sdk.ArgID).Opt()),
			sdk.PageCommand(CmdDesignApprove, task, sdk.Field("hash", sdk.ArgDigest).Opt()),
			sdk.PageCommand(CmdReposChat, slices.Concat([]sdk.Arg{sdk.Field("repos", sdk.ArgPaths), sdk.Field("branch", sdk.ArgBranch).Opt()},
				tier, []sdk.Arg{sdk.Pick("browser", "cmux", "none")})...),
			sdk.PageCommand(sdk.CmdMerge, mr, sdk.Field("sha", sdk.ArgSHA), releaseTag, sdk.Flag("minor")),
			sdk.PageCommand(sdk.CmdTag, mr, releaseTag, sdk.Flag("minor")),
			sdk.PageCommand(sdk.CmdProd, mr, sdk.Field("version", sdk.ArgVersion)),
			sdk.PageCommand(sdk.CmdMRDraft, mr, sdk.Flag("draft")),
			sdk.PageCommand(sdk.CmdMRReviewers, mr, sdk.Field("names", sdk.ArgWord).Opt()),
			sdk.PageCommand(CmdResearchDelete, sdk.Field("slug", sdk.ArgSlug)),
		},
		sdk.PageCommandsWith(onRepoBranch, sdk.CmdConsole, CmdWorktreeRemove),
		sdk.PageCommandsWith(onNextItem, CmdItemDone, sdk.CmdItemDrop),
		sdk.PageCommandsWith([]sdk.Arg{task}, sdk.CmdRestart, sdk.CmdTaskResume, sdk.CmdHome, sdk.CmdCard, sdk.CmdDrop,
			sdk.CmdPurge, sdk.CmdRelease),
		sdk.PageCommandsWith([]sdk.Arg{mr}, sdk.CmdStage, sdk.CmdRebase, sdk.CmdUntrack),
	)
}

func requestCommands() []sdk.Command {
	id := sdk.Field("id", sdk.ArgID)

	return append(sdk.PageCommandsWith([]sdk.Arg{id}, CmdRequestStart, CmdRequestTask),
		sdk.PageCommand(CmdRequestDecline, id, sdk.Field("text", sdk.ArgText)))
}

func rolloutCommands() []sdk.Command {
	id := sdk.Field("id", sdk.ArgID)

	return slices.Concat(
		sdk.PageCommandsWith([]sdk.Arg{id}, sdk.CmdRolloutNow, sdk.CmdRolloutStop, sdk.CmdRolloutCancel, sdk.CmdRolloutDelete,
			sdk.CmdRolloutExtend, sdk.CmdRolloutSkip, CmdRolloutShell),
		[]sdk.Command{sdk.PageCommand(sdk.CmdRolloutRun, id, sdk.Field("durations", sdk.ArgDurations))},
	)
}

func partCommands() []sdk.Command {
	id := sdk.Field("id", sdk.ArgID)
	post := sdk.Field("text", sdk.ArgLine).Opt()
	post.Max = postMax

	return slices.Concat(
		[]sdk.Command{
			sdk.PageCommand(CmdShip, id, sdk.Field("reviewer", sdk.ArgName).Opt()), sdk.PageCommand(sdk.CmdPost, id, post),
			sdk.PageCommand(CmdPartSkip, id, sdk.Enum("step", tracker.PartSkipSteps()...), sdk.Field("text", sdk.ArgText)),
			sdk.PageCommand(sdk.CmdPartRetry, id, sdk.Enum("step", tracker.PartRouteSteps()...), sdk.Note()),
		},
		sdk.PageCommandsWith([]sdk.Arg{id, sdk.Note()}, sdk.CmdPartStop, sdk.CmdPartReset, CmdPartThreads),
		sdk.PageCommandsWith([]sdk.Arg{id}, sdk.CmdPartClose, CmdPartAccept),
	)
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{{ID: JobTaskPrune, Rank: 180, Class: sdk.JobClassLocal,
			Every: 10 * time.Minute, Timeout: 30 * time.Second,
			Label: "Task prune",
			Does: []string{"prunes finished rollouts", "drops old marks", "removes orphan rollout logs", "removes empty card dirs",
				"drops finished debriefs", "removes old task scratch"}}},
		Reclaim: []sdk.Reclaim{
			{Class: classCardDirs, What: "empty card dirs of tasks nothing holds", Owns: sdk.Owned{Entries: []string{"tasks/[A-Z]*-[0-9]*"}}},
			{Class: classMarks, What: "retry, refusal, CI and MR marks past their grace", Owns: sdk.Owned{Tables: []string{"mark"}}},
			{Class: classRollouts, What: "finished rollouts with their checks and MRs",
				Owns: sdk.Owned{Tables: []string{"rollout", "rollout_check", "rollout_mr"}}},
			{Class: classRolloutLogs, What: "rollout check logs with no rollout row", Owns: sdk.Owned{Entries: []string{".run/rollout"}}},
			{Class: classTasks, What: "finished tasks that task purge would remove, with their card dirs and worktrees", OnRequest: true,
				Owns: sdk.Owned{Tables: []string{"task", "task_item"}}},
			{Class: classDebriefs, What: "debriefs the steward finished, past their keep", Owns: sdk.Owned{Tables: []string{"debrief"}}},
			{Class: classScratch, What: "loose files in .run, tasks/drafts, tasks/say and shared/tmp past their keep",
				Owns: sdk.Owned{Entries: scratch()}},
		},
		Keeps: sdk.Owned{
			Tables:  []string{"task_item_dep", "worktree_base", "worktree_rebase", "devkube_lease", "devkube_wait", "mr_text"},
			Entries: []string{"tasks/epics", "tasks/research", ".run/devkube-auth", ".run/devkube-deploy"},
		},
		Commands: slices.Concat(taskCommands(), requestCommands(), rolloutCommands(), partCommands()),
		Sections: []sdk.BoardSection{
			{Key: "tasks", Routes: []string{sdk.AllRoutes}, Kinds: sectionKinds(), Keeper: true,
				Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicTasks, sdk.TopicSessions}},
			{Key: "groups", Routes: []string{sdk.AllRoutes}, Kinds: sectionKinds(), Keeper: true,
				Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicTasks, sdk.TopicSessions}},
			{Key: "open_epics", Routes: []string{Name}, Kinds: sectionKinds(), Keeper: true,
				Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicTasks, sdk.TopicSessions}},
			{Key: "task_queue", Routes: []string{Name}, Kinds: sectionKinds(), Keeper: true,
				Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicTasks, sdk.TopicSessions}},
			{Key: "chats", Routes: []string{Name}, Keeper: true, Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicSessions}},
			{Key: "research", Routes: []string{Name}, Keeper: true, Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicSessions}},
		},
		Targets: targets(),
		Switches: []sdk.Switch{{Key: "foreman-intake",
			Doc:     "Whether the foreman takes new parts of tasks into work; off also holds the next step of auto parts in work",
			Default: sdk.StateOff, Store: "patrol.db: intake", Advised: true,
			Values: sdk.Choices(sdk.CmdIntake, "state", map[string]string{"leader": agentForeman}, sdk.StateOn, sdk.StateOff)}},
	}
}

// The targets of the feature.
const (
	TargetRequest = "tasks.request"
	TargetGuide   = "tasks.guide"
	TargetTexts   = "tasks.texts"
	TargetReview  = "tasks.review"
)

func targets() []sdk.Target {
	return []sdk.Target{
		{ID: TargetRequest, Title: "Work request", Repos: sdk.ReposRequired, Lifecycle: sdk.LifecycleRequest,
			Does:    "Work asked of a repo: the foreman's deep pass proposes a task from it, and the task's MR marks it done",
			Readers: []sdk.TargetReader{{Agent: agentForeman, Run: sdk.RunDeep}},
			Proposers: []string{agentPlanner, agentChat, agentCoder, agentReviewer, agentSteward, agentForeman,
				agentInspector}},
		{ID: TargetGuide, Title: "Design guide", Repos: sdk.ReposRequired, Lifecycle: sdk.LifecycleRequest,
			Does:      "A small improvement of a repo: the planner reads it when it designs a task there and may add it to a part",
			Readers:   []sdk.TargetReader{{Agent: agentPlanner}},
			Proposers: []string{agentPlanner, agentForeman, agentInspector}},
		{ID: TargetTexts, Title: "Team texts", Repos: sdk.ReposOptional, Lifecycle: sdk.LifecycleStanding,
			Does:      "The editor reads it when it drafts a part's MR texts and replies: it changes their wording",
			Readers:   []sdk.TargetReader{{Agent: agentEditor, Kind: tracker.KindPart, Step: sdk.StepDraft}},
			Proposers: []string{agentForeman}},
		{ID: TargetReview, Title: "Part review", Repos: sdk.ReposOptional, Lifecycle: sdk.LifecycleStanding,
			Does:      "The reviewer reads it when it reviews a part of our own task: it changes what it flags",
			Readers:   []sdk.TargetReader{{Agent: agentReviewer, Kind: tracker.KindPart, Step: sdk.StepReview}},
			Proposers: []string{agentInspector}},
	}
}

// sectionKinds are the journal kinds that move the tasks, designs and groups sections.
func sectionKinds() []string {
	return []string{"item.*", "step.*", plannerEvents, nextEvents, eventAnswered}
}

// Module is Declaration with the runs, the classes and the sidebar rows set.
func (t *Tasks) Module() sdk.Module {
	m := Declaration()
	m.Sidebar = t.h.SidebarTasks

	m.Jobs[0].Run = func(ctx context.Context) error { return t.h.Prune(ctx, Name) }

	runs := t.runs()

	for i := range m.Commands {
		name := m.Commands[i].Name
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) {
			run, ok := runs[name]
			if !ok {
				return false, fmt.Errorf("%w: %s", errNoRun, name)
			}

			return false, run(ctx, arg)
		}
	}

	m.Switches[0].IsSet = sdk.SetByRow(t.h, Name, `SELECT count(*) FROM intake WHERE leader = ?`, agentForeman)
	m.Switches[0].InEffect = sdk.StateByRow(t.h, Name, `SELECT count(*) FROM intake WHERE leader = ? AND "on" = 1`, agentForeman)

	t.classes(m.Reclaim)

	return m
}

// runMap is the run of each command, by name.
type runMap map[string]func(context.Context, string) error

// each enters run under each of names; it gets the name it was called by.
func (m runMap) each(run func(ctx context.Context, cmd, arg string) error, names ...string) {
	for _, n := range names {
		m[n] = func(ctx context.Context, arg string) error { return run(ctx, n, arg) }
	}
}

// swept lists what a sweep removes of the scratch, older than keep.
func (t *Tasks) swept(keep time.Duration, now time.Time) []string {
	work := []string{"tasks/drafts/*", "tasks/say/*", "shared/tmp/*"}

	return append(sdk.Older(t.c.Run, looseFiles(), keep, now), sdk.Older(t.c.Work, work, keep, now)...)
}

func (t *Tasks) runs() runMap {
	m := runMap{}

	t.taskRuns(m)
	t.requestRuns(m)
	t.partRuns(m)
	t.releaseRuns(m)

	return m
}

// after runs the jobs a command changed, whether or not it failed.
func (t *Tasks) after(err error, jobs ...string) error {
	t.h.RunNow(jobs...)

	return err
}

// sessionJobs are the jobs that read the sessions and the workspaces, which a command on either runs.
func sessionJobs() []string {
	return []string{sdk.JobSessionUpkeep, sdk.JobWorkspacesDock}
}

func (t *Tasks) taskRuns(m runMap) {
	h := t.h

	m[sdk.CmdStart] = h.StartTask
	m[sdk.CmdStartAll] = func(ctx context.Context, _ string) error {
		h.StartAll(ctx)

		return nil
	}
	m.each(h.EndTask, sdk.CmdDrop, sdk.CmdPurge, sdk.CmdRelease)
	m[sdk.CmdRestart] = h.RestartTask
	m[sdk.CmdTaskChat] = h.ChatTask
	m[CmdReposChat] = func(ctx context.Context, arg string) error { return t.after(h.ReposChat(ctx, arg), sessionJobs()...) }
	m[sdk.CmdTaskResume] = h.ResumeTask
	m.each(h.ShowTask, sdk.CmdHome, sdk.CmdCard)
	m[sdk.CmdConsole] = h.Console
	m[CmdDesignApprove] = func(ctx context.Context, arg string) error {
		return t.after(h.ApproveDesign(ctx, arg), sessionJobs()...)
	}
	m[sdk.CmdSeen] = h.Seen
	m[CmdResearchDelete] = h.DeleteResearch
	m.each(h.CloseItem, CmdItemDone, sdk.CmdItemDrop)
	m[CmdWorktreeRemove] = func(ctx context.Context, arg string) error {
		return t.after(h.RemoveWorktree(ctx, arg), sdk.JobItemSteps)
	}
}

var errRequestArg = errors.New("bad argument")

// requestArg splits `ID[ -- TEXT]`.
func requestArg(arg string) (id int64, text string, err error) {
	head, text, _ := strings.Cut(arg, " -- ")

	id, err = strconv.ParseInt(head, 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("%w %q", errRequestArg, arg)
	}

	return id, strings.TrimSpace(text), nil
}

func (t *Tasks) requestRuns(m runMap) {
	start := func(run func(context.Context, int64) error) func(context.Context, string) error {
		return func(ctx context.Context, arg string) error {
			id, _, err := requestArg(arg)
			if err != nil {
				return err
			}

			return t.after(run(ctx, id), sessionJobs()...)
		}
	}

	m[CmdRequestStart], m[CmdRequestTask] = start(t.h.StartOffer), start(t.h.StartRequest)
	m[CmdRequestDecline] = func(ctx context.Context, arg string) error {
		id, reason, err := requestArg(arg)
		if err != nil {
			return err
		}

		if reason == "" {
			return fmt.Errorf("%w %q: no reason", errRequestArg, arg)
		}

		return t.h.DeclineOffer(ctx, id, reason)
	}
}

func (t *Tasks) partRuns(m runMap) {
	h := t.h
	partJobs := []string{sdk.JobSessionUpkeep, sdk.JobWorkspacesDock, sdk.JobItemSteps}

	m.each(func(ctx context.Context, cmd, arg string) error {
		return t.after(h.TapPart(ctx, cmd, arg), sdk.JobItemSteps)
	}, CmdShip, sdk.CmdPost)
	m.each(func(ctx context.Context, cmd, arg string) error {
		return t.after(h.PartCommand(ctx, cmd, arg), partJobs...)
	}, sdk.CmdPartStop, sdk.CmdPartReset, sdk.CmdPartClose, CmdPartAccept, CmdPartThreads)
	m[CmdPartSkip] = func(ctx context.Context, arg string) error { return t.after(h.SkipPart(ctx, arg), partJobs...) }
	m[sdk.CmdPartRetry] = func(ctx context.Context, arg string) error { return t.after(h.RetryPart(ctx, arg), partJobs...) }
}

func (t *Tasks) releaseRuns(m runMap) {
	h := t.h

	m.each(h.ReleaseCommand, sdk.CmdStage, sdk.CmdRebase, sdk.CmdMerge, sdk.CmdTag, sdk.CmdProd, sdk.CmdMRDraft,
		sdk.CmdMRReviewers)
	m[sdk.CmdUntrack] = h.Untrack
	m[CmdRolloutShell] = h.ShellRollout
	m.each(h.RolloutCommand, sdk.CmdRolloutNow, sdk.CmdRolloutStop, sdk.CmdRolloutCancel, sdk.CmdRolloutDelete,
		sdk.CmdRolloutExtend, sdk.CmdRolloutSkip)
	m[sdk.CmdRolloutRun] = h.PickRollout
}

// classes sets the Keep, Held and Drop of each class of rec.
func (t *Tasks) classes(rec []sdk.Reclaim) {
	for i := range rec {
		c := &rec[i]

		switch c.Class {
		case classCardDirs:
			t.cardDirs(c)
		case classMarks:
			t.marks(c)
		case classRollouts:
			t.rollouts(c)
		case classRolloutLogs:
			t.rolloutLogs(c)
		case classTasks:
			t.purgeable(c)
		case classDebriefs:
			t.debriefs(c)
		case classScratch:
			t.scratch(c)
		}
	}
}

func (t *Tasks) debriefs(c *sdk.Reclaim) {
	c.Keep = sdk.RowKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := tasks.StaleDebriefs(ctx, t.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.Held{Count: int(n)}, err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := tasks.PruneDebriefs(ctx, t.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.SweepText(int(n), "finished debriefs"), err
	}
}

func (t *Tasks) scratch(c *sdk.Reclaim) {
	c.Keep = sdk.ScratchKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		return held(ctx, t.swept(keep, now)), nil
	}
	c.Drop = func(_ context.Context, now time.Time, keep time.Duration) (string, error) {
		n := 0

		for _, p := range t.swept(keep, now) {
			if os.RemoveAll(p) == nil {
				n++
			}
		}

		return sdk.SweepText(n, "old task scratch files"), nil
	}
}

// held counts the paths and the bytes under them.
func held(ctx context.Context, files []string) sdk.Held {
	bytes, _ := disk.Bytes(ctx, files...)

	return sdk.Held{Count: len(files), Bytes: bytes}
}

func (t *Tasks) cardDirs(c *sdk.Reclaim) {
	c.Keep = tasks.EmptyKeep
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		keys, err := t.c.Tasks.EmptyDirs(ctx)

		dirs := make([]string, 0, len(keys))
		for _, k := range keys {
			dirs = append(dirs, filepath.Join(t.c.Work, k))
		}

		return held(ctx, dirs), err
	}
	c.Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		return t.h.SweepEmpty(ctx), nil
	}
}

func (t *Tasks) marks(c *sdk.Reclaim) {
	c.Keep = t.c.MarkKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := t.h.CountMarks(ctx, now, keep)

		return sdk.Held{Count: int(n)}, err
	}
	c.Drop = func(ctx context.Context, _ time.Time, keep time.Duration) (string, error) {
		return "", t.h.PruneMarks(ctx, keep)
	}
}

func (t *Tasks) rollouts(c *sdk.Reclaim) {
	c.Keep = t.c.RolloutKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := t.c.Rollouts.Finished(ctx, now.Add(-keep))

		return sdk.Held{Count: n}, err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := t.c.Rollouts.Prune(ctx, now.Add(-keep))

		return rolloutPruneText(n), err
	}
}

func (t *Tasks) rolloutLogs(c *sdk.Reclaim) {
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		logs, err := t.c.Rollouts.OrphanLogs(ctx, t.c.Run)

		return held(ctx, logs), err
	}
	c.Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		n, err := t.c.Rollouts.SweepLogs(ctx, t.c.Run)

		return sdk.SweepText(n, "orphan rollout logs"), err
	}
}

func (t *Tasks) purgeable(c *sdk.Reclaim) {
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		list, err := t.c.Tasks.Purgeable(ctx)

		var files []string
		for i := range list {
			files = append(files, list[i].Paths...)
		}

		h := held(ctx, files)
		h.Count = len(list)

		return h, err
	}
	c.Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		list, err := t.c.Tasks.Purgeable(ctx)
		errs := []error{err}
		n := 0

		for i := range list {
			if perr := t.c.Tasks.Purge(ctx, list[i].Key, false, false); perr != nil {
				errs = append(errs, perr)

				continue
			}

			n++
		}

		return sdk.SweepText(n, "finished tasks"), errors.Join(errs...)
	}
}

func rolloutPruneText(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "pruned 1 finished rollout"
	}

	return fmt.Sprintf("pruned %d finished rollouts", n)
}
