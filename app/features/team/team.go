// Package team is the team feature: the item steps, the area runs, the pruning of step, area and ask logs, and the area, agent,
// intake and item commands.
package team

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/bus"
	"patrol/sdk/disk"
	"patrol/sdk/jobrun"
	"patrol/sdk/lifecycle"
	"patrol/sdk/store"
	"patrol/sdk/tracker"
)

// Name is the team feature.
const Name = "team"

const (
	agentSupervisor = "supervisor"
	wordAgent       = "agent"
	kindExpertCall  = "expert.call"
	kindsIntake     = "intake.*"
	kindsItem       = "item.*"
	kindsStep       = "step.*"
	kindsRule       = "review_rule.*"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 130

	return sdk.Entry{
		Caps:  []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order: order,
		Class: sdk.ClassCore,
		What:  "The members: item steps, area runs and the pruning of step, area and ask logs",
		Icon:  sdk.IconUsers,
		Publishes: append(sdk.Kinds("team.pruned", kindsItem, kindsStep, kindExpertCall, kindsIntake, "area.cleared", "chat.result"),
			sdk.Publish{Kind: tracker.EventState, Keys: []string{"from", "into", "to", "waiting"}},
			sdk.Publish{Kind: bus.EventRunDone, Keys: []string{wordAgent, "run", "kind", "result", "sender"}}),
		Hears: []sdk.Hear{{Kind: "job.failed", Match: []string{"owner"}, By: sdk.HearAgents}},
		Settings: []string{"area_parallel", "area_timeout", "step_log_keep", "leader_daily", "batch_quiet", "batch_max", "needs_quiet",
			"needs_max", "max_refusals", "first_recheck", "quality_window", "dump_keep"},
		Expert: agentSupervisor,
		Deep:   168 * time.Hour,
		Grants: grants(),
		Seats:  []sdk.Seat{{Agent: "lead"}, {Agent: "coder"}},
	}
}

func grants() []sdk.Grant {
	read, expert, session := sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession)
	lead, coder := sdk.GrantSeat("lead", Name), sdk.GrantSeat("coder", Name)
	agentChat, worktreeChat := sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionWorktreeChat)

	return []sdk.Grant{
		{Verb: "ask", To: []string{read, session, sdk.GrantKind(sdk.LaunchArea)}},
		{Verb: "area asks", To: []string{expert, lead, coder}},
		{Verb: "area list", To: []string{read, expert}},
		{Verb: "area say", To: []string{session}},
		{Verb: "area show", To: []string{expert, session, lead}},
		{Verb: "area subscriptions", To: []string{lead}},
		{Verb: "job runs", To: []string{expert, lead}},
		{Verb: "agent act", To: []string{agentChat}},
		{Verb: wordAgent, Group: true, To: []string{worktreeChat}},
		{Verb: "area", Group: true, To: []string{
			sdk.GrantKind(sdk.LaunchStep), sdk.GrantKind(sdk.LaunchAsk), sdk.GrantKind(sdk.LaunchArea), worktreeChat,
		}},
	}
}

// The item commands: the user's Resume tap on an item waiting for them and Skip to Land on an issue take `ID`; Start, Stop
// and Auto of an item's run take an issue or review `ID` or a task `KEY`.
const (
	CmdItemResume = "item-resume"
	CmdItemAccept = "item-accept"
	CmdItemStart  = "item-start"
	CmdItemStop   = "item-stop"
	CmdItemAuto   = "item-auto"
)

// The reclaim classes of the feature.
const (
	classStepLogs  = "step-logs"
	classAreaLogs  = "area-logs"
	classAskLogs   = "ask-logs"
	classAgentRuns = "agent-runs"
	classProposed  = "proposed"
	classJobRuns   = "job-runs"
	classAreaRuns  = "area-runs"
)

// askMax caps the text of an area ask's answer, in runes.
const askMax = 1000

// Host is what the module reads of the core and of the work modules until they have a module of their own.
type Host interface {
	sdk.CoreHost
	store.Pruner
	lifecycle.Stopper
	area.Runs
	area.Chats
	area.Steps
}

// Config is what the module reads of the site: Work is the card dir, ItemsTimeout the items job's budget for publishing and
// the rest the ages from which the classes go.
type Config struct {
	Work, Run                                                                string
	ItemsTimeout, StepLogKeep, JobRunKeep, AreaLogKeep, AskLogKeep, ShotKeep time.Duration
}

// Team is the module over h.
type Team struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c *Config) *Team {
	return &Team{h: h, c: *c}
}

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

func commands() []sdk.Command {
	id, name, run := sdk.Field("id", sdk.ArgID), sdk.Field("name", sdk.ArgName), sdk.Field("item", sdk.ArgItem)
	answer := sdk.Field("text", sdk.ArgText).Opt()
	answer.Max = askMax
	launch := []sdk.Arg{name, sdk.Pick("model"), sdk.Pick("effort"), sdk.Pick("session", "new")}

	return slices.Concat(
		[]sdk.Command{
			sdk.PageCommand(sdk.CmdAreaAsk, id, sdk.Enum("answer", "done", "refused", "reply", "option"),
				sdk.Field("option", sdk.ArgSlug).Opt(), answer),
			sdk.PageCommand(sdk.CmdAgentChat, append(slices.Clone(launch), sdk.Field("text", sdk.ArgText).Opt())...),
			sdk.PageCommand(sdk.CmdAgentSketch, launch...),
			sdk.PageCommand(sdk.CmdIntake, sdk.Enum("leader", "steward", "foreman", "inspector"), sdk.Enum("state", "on", "off")).
				SentBy("issues", "tasks", "reviews"),
		},
		sdk.PageCommandsWith([]sdk.Arg{name}, sdk.CmdAreaClear, sdk.CmdAreaDeep),
		sdk.PageCommandsWith([]sdk.Arg{id}, CmdItemResume, CmdItemAccept),
		sdk.PageCommandsWith([]sdk.Arg{run}, CmdItemStart, CmdItemStop, CmdItemAuto),
	)
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	everywhere := []string{sdk.AllRoutes}

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			job(&sdk.JobSpec{ID: sdk.JobItemSteps, Rank: 130, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: 30 * time.Second,
				Label: "Items", OwnDeadline: true,
				Does: []string{"advances item steps", "takes new items", "publishes leaders and reviews"}}),
			job(&sdk.JobSpec{ID: JobRuleCites, Rank: 205, Class: sdk.JobClassLocal,
				Every: time.Hour, Timeout: 30 * time.Second,
				Label: "Rule cites",
				Does:  []string{"reads the journaled rule cites", "counts them per design rule"}}),
			job(&sdk.JobSpec{ID: JobTeamPrune, Rank: 200, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Team prune",
				Does: []string{"cuts old step logs", "removes old area logs", "removes old ask logs", "removes old agent run dirs",
					"removes orphan proposed dirs", "drops old job runs", "drops old area runs"}}),
			job(&sdk.JobSpec{ID: sdk.JobAreas, Rank: 320, Class: sdk.JobClassLocal,
				Every: 30 * time.Second, Timeout: 30 * time.Second,
				Label: "Area agents", DuringStop: true,
				OwnDeadline: true, Does: []string{"settles ended area runs", "starts what area agents wait for"}}),
			job(&sdk.JobSpec{ID: JobAgentAct, Rank: 430, Class: sdk.JobClassLoop, Label: "Agent acts",
				Does: []string{"listens on the act socket", "carries out a chat's answer"}}),
			job(&sdk.JobSpec{ID: JobLandedPages, Rank: 435, Class: sdk.JobClassLoop, Label: "Landed pages",
				Does: []string{"listens on the landed socket", "serves pages to expert calls"}}),
		},
		Commands: commands(),
		Reclaim: []sdk.Reclaim{
			{Class: classStepLogs, What: "step logs of closed items beyond their last result, and their saved check output"},
			{Class: classAreaLogs, What: "area run logs", Owns: sdk.Owned{Entries: []string{".run/areas"}}},
			{Class: classAskLogs, What: "expert call logs", Owns: sdk.Owned{Entries: []string{".run/asks"}}},
			{Class: classAgentRuns, What: "run dirs of the agents"},
			{Class: classProposed, What: "proposed dirs of gone issues",
				Owns: sdk.Owned{Entries: []string{"issues/proposed-*"}}},
			{Class: classJobRuns, What: "finished job runs", Owns: sdk.Owned{Tables: []string{"job_run"}}},
			{Class: classAreaRuns, What: "ended area runs past their keep, but each area's newest and those a message or a clear names",
				Owns: sdk.Owned{Tables: []string{"area_run"}}},
		},
		Keeps: sdk.Owned{Tables: []string{"intake", "area_cleared", "run_first_output"}, Entries: []string{"team", ".run/jobs"}},
		Sections: []sdk.BoardSection{
			{
				Key: "leaders", Routes: everywhere, Kinds: []string{kindsItem, kindsStep, kindsIntake, kindExpertCall, kindsRule},
				Keeper: true, Reads: []sdk.Topic{sdk.TopicOther, sdk.TopicTasks},
			},
			{Key: "moves", Routes: everywhere, Kinds: []string{"say", "say.*"}},
			{Key: "areas", Routes: everywhere, Kinds: []string{"patrol.error", "garage.seen"}},
		},
	}
}

// Module is Declaration with the runs and the classes set.
func (t *Team) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		sdk.JobItemSteps: t.items,
		JobTeamPrune:     func(ctx context.Context) error { return t.h.Prune(ctx, Name) },
		JobRuleCites:     t.h.CountRuleCites,
		sdk.JobAreas:     t.areas,
		JobAgentAct:      t.h.ServeAgentActs,
		JobLandedPages:   t.h.ServeLandedPages,
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	for i := range m.Commands {
		name := m.Commands[i].Name
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, t.run(ctx, name, arg) }
	}

	t.classes(m.Reclaim)

	return m
}

// items ticks the runner on its own budgets, then publishes the steward's state under the job's timeout.
func (t *Team) items(ctx context.Context) error {
	// The tick first, so the sidebar shows the steps it started or ended now; it also takes the inspector's reviews.
	if !t.h.Stopping() {
		t.h.TickItems(ctx)
	}

	pctx, cancel := context.WithTimeout(ctx, t.c.ItemsTimeout)
	defer cancel()

	err := t.h.PublishItemSteps(pctx)
	if pctx.Err() != nil && ctx.Err() == nil {
		err = fmt.Errorf("timed out after %s", t.c.ItemsTimeout)
	}

	return err
}

// areas settles the area runs that ended and, unless stopping, starts what each idle area has waiting.
func (t *Team) areas(ctx context.Context) error {
	err := t.h.TickAreas(ctx, !t.h.Stopping())
	if err != nil {
		t.h.Failf(ctx, "areas", "areas: %v", err)
	}

	return err
}

// run runs the command name; a command that changed an item or a chat runs the jobs that read them.
func (t *Team) run(ctx context.Context, name, arg string) error {
	switch name {
	case sdk.CmdAreaAsk:
		return t.h.AnswerAsk(ctx, arg)
	case sdk.CmdAreaClear:
		return t.h.AreaClear(ctx, arg)
	case sdk.CmdAreaDeep:
		return t.h.AreaDeep(ctx, arg)
	case sdk.CmdIntake:
		return t.h.SetIntake(ctx, arg)
	case sdk.CmdAgentChat, sdk.CmdAgentSketch:
		return t.after(t.h.AgentLaunch(ctx, name, arg), sdk.JobSessionUpkeep, sdk.JobWorkspacesDock)
	case CmdItemResume:
		return t.after(t.h.ResumeItem(ctx, arg), sdk.JobItemSteps)
	case CmdItemAccept:
		return t.after(t.h.AcceptItem(ctx, arg), sdk.JobItemSteps)
	}

	return t.after(t.h.RunItem(ctx, name, arg), sdk.JobSessionUpkeep, sdk.JobWorkspacesDock, sdk.JobItemSteps)
}

// after runs the jobs a command changed, whether or not it failed.
func (t *Team) after(err error, jobs ...string) error {
	t.h.RunNow(jobs...)

	return err
}

// classes sets the Keep, Held and Drop of each class of rec, in Declaration's order.
func (t *Team) classes(rec []sdk.Reclaim) {
	state := t.c.Run

	byClass := map[string]*sdk.Reclaim{}
	for i := range rec {
		byClass[rec[i].Class] = &rec[i]
	}

	c := byClass[classStepLogs]
	c.Keep = t.c.StepLogKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		logs, err := t.h.StepLogs(ctx, now.Add(-keep).Unix())

		return held(ctx, logs), err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := t.h.TrimStepLogs(ctx, now.Add(-keep).Unix())

		return sdk.SweepText(n, "old step logs"), err
	}

	files(byClass[classAreaLogs], filepath.Join(state, "areas", "*.jsonl"), t.c.AreaLogKeep, "old area logs", olderFiles)
	files(byClass[classAskLogs], filepath.Join(state, "asks", "*.jsonl"), t.c.AskLogKeep, "old ask logs", olderFiles)
	files(byClass[classAgentRuns], filepath.Join(t.c.Work, "team", "*", "runs", "*"), t.c.ShotKeep, "old agent run dirs", olderDirs)

	c = byClass[classProposed]
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		dirs, err := t.h.OrphanProposed()

		return held(ctx, dirs), err
	}
	c.Drop = func(_ context.Context, _ time.Time, _ time.Duration) (string, error) {
		n, err := t.h.SweepProposed()

		return sdk.SweepText(n, "orphan proposed dirs"), err
	}

	c = byClass[classJobRuns]
	c.Keep = t.c.JobRunKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := jobrun.NewRepository(t.h.Store(Name).Write()).Stale(ctx, now.Add(-keep))

		return sdk.Held{Count: int(n)}, err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		_, err := jobrun.NewRepository(t.h.Store(Name).Write()).Prune(ctx, now.Add(-keep))

		return "", err
	}

	c = byClass[classAreaRuns]
	c.Keep = sdk.RowKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := area.StaleRuns(ctx, t.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.Held{Count: int(n)}, err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := area.PruneRuns(ctx, t.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.SweepText(int(n), "old area runs"), err
	}
}

// files makes c the class of the paths matching glob that are older than keep; list picks them.
func files(c *sdk.Reclaim, glob string, keep time.Duration, what string, list func(string, time.Duration) []string) {
	c.Keep = keep
	c.Held = func(ctx context.Context, _ time.Time, keep time.Duration) (sdk.Held, error) {
		return held(ctx, list(glob, keep)), nil
	}
	c.Drop = func(_ context.Context, _ time.Time, keep time.Duration) (string, error) {
		return sdk.SweepText(removeEach(list(glob, keep)), what), nil
	}
}

// held counts the paths and the bytes under them.
func held(ctx context.Context, paths []string) sdk.Held {
	size, _ := disk.Bytes(ctx, paths...)

	return sdk.Held{Count: len(paths), Bytes: size}
}

// olderFiles lists the files matching glob last written more than keep ago.
func olderFiles(glob string, keep time.Duration) []string {
	found, _ := filepath.Glob(glob)

	return slices.DeleteFunc(found, func(f string) bool {
		info, err := os.Stat(f)

		return err != nil || time.Since(info.ModTime()) <= keep
	})
}

// olderDirs lists the dirs matching glob last written more than keep ago.
func olderDirs(glob string, keep time.Duration) []string {
	found, _ := filepath.Glob(glob)

	return slices.DeleteFunc(found, func(d string) bool {
		info, err := os.Lstat(d)

		return err != nil || !info.IsDir() || time.Since(info.ModTime()) <= keep
	})
}

// removeEach removes each path with what it holds; it returns how many went.
func removeEach(paths []string) int {
	n := 0

	for _, path := range paths {
		if os.RemoveAll(path) == nil {
			n++
		}
	}

	return n
}
