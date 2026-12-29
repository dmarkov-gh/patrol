// Package issues is the issues feature: the pruning of settled issues and their leftovers and the issue commands.
package issues

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/disk"
	"patrol/sdk/issues"
	"patrol/sdk/journal"
	"patrol/sdk/preview"
	"patrol/sdk/proposal"
	"patrol/sdk/selfrelease"
	sdksession "patrol/sdk/session"
	"patrol/sdk/store"
	"patrol/sdk/tracker"
)

// Name is the issues feature.
const Name = "issues"

const (
	agentSteward    = "steward"
	agentArchitect  = "architect"
	agentCoder      = "coder"
	agentLead       = "lead"
	agentReviewer   = "reviewer"
	agentDesigner   = "designer"
	agentSupervisor = "supervisor"
	agentDeputy     = "deputy"
	agentGuard      = "guard"
	agentEditor     = "editor"
	// subUnblocks hears an issue landing, which unblocks the issues after it, and settling; keyTo is the item.state key.
	subUnblocks = "unblocks"
	keyTo       = "to"
	keyState    = "state"
	// subDeputyAsk and subDeputyLevel wake the deputy on a new ask and on a new level, subDeputyAnswer hears the user's answer.
	subDeputyAsk    = "deputy-ask"
	subDeputyLevel  = "deputy-level"
	subDeputyAnswer = "deputy-answer"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 200

	return sdk.Entry{
		Caps:  []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order: order,
		What:  "The steward's work on patrol's own issues",
		Icon:  sdk.IconHardHat,
		Needs: []string{"net", "claude", "store"},
		Publishes: append(sdk.Kinds(append([]string{"issues.pruned", "patrol.main-checked", kindPulls, kindPullLanded,
			tracker.EventDeputyLevel, tracker.EventDeputyTold, tracker.EventDeputyVerdict}, releaseKinds()...)...),
			sdk.Publish{Kind: tracker.EventPrepared, Keys: []string{"step", "outcome"}},
			sdk.Publish{Kind: tracker.EventLivePage, Keys: []string{keyState}},
			sdk.Publish{Kind: tracker.EventDeputySummary, Keys: []string{keyState}},
			sdk.Publish{Kind: tracker.EventDeputyRecheck, Keys: []string{keyState}},
			sdk.Publish{Kind: tracker.EventFindingClass, Keys: []string{keyState}}),
		Hears: []sdk.Hear{{Kind: tracker.EventState, Match: []string{keyTo}, By: subUnblocks},
			{Kind: tracker.EventAsked, By: subDeputyAsk}, {Kind: tracker.EventDeputyLevel, By: subDeputyLevel},
			{Kind: tracker.EventAnswered, By: subDeputyAnswer}},
		Settings: []string{"issue_keep", "land_files_wait", "head_ttl", "preview_build_timeout", "idle_after", "land_retry_first",
			"land_retry_max", "local_git_timeout", "full_output_bytes", "local_patch_cap", "preview_life",
			"preview_ready_wait", "layout_rules"},
		Lead:   agentSteward,
		Expert: agentSteward,
		Scripts: []sdk.Script{
			{Name: "board", Every: 1 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "groups", Every: 6 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "health", Every: 1 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "load", Every: 24 * time.Hour, Timeout: time.Minute},
		},
		Deep:     72 * time.Hour,
		Route:    Name,
		Grants:   grants(),
		Seats:    seats(),
		Controls: controls(),
	}
}

// seats hire the issue agents, each with the read set; the steward's area run also marks landed issues checked, guard's
// answers the rechecks of the deputy and supervisor's the finding classes.
func seats() []sdk.Seat {
	names := []string{agentSteward, agentDesigner, agentLead, agentArchitect, agentCoder, agentReviewer}
	answers := []sdk.Seat{{Agent: agentGuard, Outputs: []string{sdk.OutputDeputyRechecked}},
		{Agent: agentSupervisor, Outputs: []string{sdk.OutputFindingClasses}}}
	out := make([]sdk.Seat, 0, len(names)+len(answers))

	for _, agent := range names {
		s := sdk.Seat{Agent: agent, Sets: []string{sdk.SetRead}}
		if agent == agentSteward {
			s.Outputs = []string{sdk.OutputLandedChecked, sdk.OutputTriage}
		}

		out = append(out, s)
	}

	return append(out, answers...)
}

func grants() []sdk.Grant {
	read, expert, session := sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession)
	rollout := sdk.GrantSession(sdk.SessionRollout)
	chats := []string{
		sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionPlanner),
		sdk.GrantSession(sdk.SessionReposChat), sdk.GrantSession(sdk.SessionResearchChat),
		sdk.GrantSession(sdk.SessionReviewChat), sdk.GrantSession(sdk.SessionWorktreeChat),
	}

	return []sdk.Grant{
		{Verb: "issue add", To: []string{read, session, rollout}},
		{Verb: "issue all", To: []string{read, expert}},
		{Verb: "issue closed", To: []string{read, expert}},
		{Verb: "issue controls", To: []string{read, expert, session}},
		{Verb: "issue find", To: []string{read, expert, session}},
		{Verb: "issue groups", To: []string{read}},
		{Verb: "issue list", To: []string{read, expert, session}},
		{Verb: "issue overlap", To: []string{read, expert}},
		{Verb: "issue show", To: []string{read, expert, session}},
		{Verb: "issue staffing", To: []string{expert}},
		{Verb: "issue watch", To: []string{read, expert, session}},
		{Verb: "item ask", To: []string{read, expert, session}},
		{Verb: "item show", To: []string{read, expert}},
		{Verb: "steward debrief [KEY]", To: []string{expert}},
		{Verb: "proposal list", To: []string{read, expert, session}},
		{Verb: "proposal show", To: []string{read, expert, session}},
		{Verb: "proposal withdraw", To: []string{session, sdk.GrantSeat(agentCoder, Name)}},
		{Verb: "propose", To: []string{session, sdk.GrantKind(sdk.LaunchArea), sdk.GrantSeat(agentCoder, Name)}},
		{Verb: "issue", Group: true, To: append([]string{
			sdk.GrantKind(sdk.LaunchStep), sdk.GrantKind(sdk.LaunchAsk), sdk.GrantKind(sdk.LaunchArea), rollout,
		}, chats...)},
		{Verb: groupProposal, Group: true, To: append([]string{sdk.GrantKind(sdk.LaunchStep)}, chats...)},
	}
}

const groupProposal = "proposal"

// controls are who may do what to an issue, read by the gate, the CLI, the steward's actions and `issue controls`. Page:
// the user's tap; CLI: the verbs the user alone runs; Steward: its action, or `triage RESULT`.
//
//nolint:goconst // a control names its page command, CLI verb and steward action by its own words
func controls() []sdk.Control {
	user, steward, author, patrol := sdk.WhoUser, sdk.WhoSteward, sdk.WhoAuthor, sdk.WhoPatrol

	return []sdk.Control{
		{
			Name: "intake", Does: "turns the steward's intake on or off; patrol turns it off while a feature it needs is down",
			Page: []string{"intake"}, CLI: []string{"intake"}, Who: []string{user, patrol},
		},
		{
			Name: "run", Does: "Start, Stop or Auto in any open state; Start takes the issue past the intake",
			Page: []string{"item-start", "item-stop", "item-auto"}, Who: []string{user},
		},
		{Name: "stop-step", Does: "stops the running step now", Page: []string{CmdStop}, CLI: []string{"issue stop"}, Who: []string{user}},
		{
			Name: "level", Does: "sets the queue level; no agent changes the user's, the author only proposes one",
			Page: []string{CmdLevel}, CLI: []string{"issue level"}, Steward: "level", Who: []string{user, steward, author},
		},
		{
			Name: "retry", Does: "reruns a step", Page: []string{CmdRetry}, CLI: []string{"issue retry"}, Steward: "retry",
			Who: []string{user, steward, patrol},
		},
		{
			Name: "reset", Does: "sends the issue back to groom with a comment for the lead", Page: []string{CmdReset},
			Steward: "retry", Who: []string{user, steward},
		},
		{
			Name: "comment", Does: "adds to the issue's conversation", CLI: []string{"issue comment"}, Steward: "comment",
			Who: []string{user, steward, author},
		},
		{
			Name: "close", Does: "closes the issue as wontfix", Page: []string{CmdClose}, CLI: []string{"issue close"},
			Steward: "close", Who: []string{user, steward},
		},
		{
			Name: "merge", Does: "closes the issue into another whose code step is not done; the steward as a triage result, " +
				"and on call for a theme group",
			CLI: []string{"issue merge"}, Steward: "merge", Who: []string{user, steward},
		},
		{
			Name: "accept", Does: "takes the issue as it stands; the user's Skip to Land also stops review and design",
			Page: []string{"item-accept"}, CLI: []string{"issue accept"}, Steward: "accept", Who: []string{user, steward},
		},
		{
			Name: "skip", Does: "skips the issue's design or review check with a reason", Page: []string{CmdSkip},
			CLI: []string{"issue skip"}, Who: []string{user},
		},
		{
			Name: "drop-dep", Does: "drops a dep that is wontfix, merged, missing or closes a dep cycle", CLI: []string{"issue drop-dep"},
			Steward: "drop-dep", Who: []string{user, steward, patrol},
		},
		{
			Name: "dep", Does: "makes the issue wait for an open issue it needs; its stopped step reruns once that lands",
			Steward: "dep", Who: []string{steward},
		},
		{
			Name: "land", Does: "lands the issue; patrol lands an auto one itself, a tap one waits for the user's Land",
			Who: []string{user, patrol},
		},
		{
			Name: "take-pull", Does: "files a pull request of patrol's repository as an issue: a review of its diff, then the user's question",
			Page: []string{CmdPullTake}, Who: []string{user},
		},
		{Name: "sketch", Does: "opens the designer's chat on the issue's worktree", Page: []string{CmdSketch}, Who: []string{user}},
		{Name: "live-page", Does: "starts the issue's stopped live page", Page: []string{CmdLive}, Who: []string{user}},
		{Name: "delete", Does: "erases a closed issue and its files", Page: []string{CmdDelete}, Who: []string{user}},
		{Name: "deputy", Does: "sets which asks the deputy answers: off, 1, 2 or 3", Page: []string{CmdDeputy}, Who: []string{user}},
		{
			Name: "deputy-summary", Does: "asks for a summary of what happened since the last one you read, and marks one read",
			Page: []string{CmdDeputySummary, CmdDeputySummaryRead},
			Who:  []string{user},
		},
		{
			Name: "deputy-mine", Does: "keeps a question for you to answer: the deputy neither judges nor answers it",
			Page: []string{CmdDeputyMine}, Who: []string{user},
		},
	}
}

// The commands of the deputy's summaries, `deputy-summary` and `deputy-summary-read ID`, and `deputy-mine ID`, which keeps
// the ask ID for the user.
const (
	CmdDeputyMine        = "deputy-mine"
	CmdDeputySummary     = "deputy-summary"
	CmdDeputySummaryRead = "deputy-summary-read"
)

// The issue commands, `issue-close ID -- TEXT` and the like, `pull-take NUMBER`, which files a pull request,
// `patrol-release TAG NOTES`, which releases patrol's main, `patrol-release-text`, which has editor write its notes, and
// `deputy LEVEL`, which sets the deputy's level.
const (
	CmdDeputy       = "deputy"
	CmdPullTake     = "pull-take"
	CmdRelease      = "patrol-release"
	CmdReleaseText  = "patrol-release-text"
	CmdDelete       = "issue-delete"
	CmdStop         = "issue-stop"
	CmdReset        = "issue-reset"
	CmdClose        = "issue-close"
	CmdRetry        = "issue-retry"
	CmdSkip         = "issue-skip"
	CmdLevel        = "issue-level"
	CmdLive         = "issue-live"
	CmdSketch       = "issue-sketch"
	CmdWorktreeChat = "worktree-chat"
)

// The reclaim classes of the feature.
const (
	classIssues    = "issues"
	classItemDirs  = "item-dirs"
	classItemShots = "item-shots"
	classWorktrees = "issue-worktrees"
	classPreviews  = "preview-files"
	classProposals = "proposals"
	classScratch   = "steward-scratch"
)

// shotKeep is how long a settled issue keeps its step screenshots.
const shotKeep = 48 * time.Hour

// scratch are the steward sessions' loose files in issues and the check logs of main in issues/flaky.
func scratch() []string {
	return []string{"issues/ask-*.md", "issues/shot*", "issues/[0-9]*-*", "issues/i[0-9]*-*", "issues/issue-*.md",
		"issues/prompt-*.md", "issues/fix-*", "issues/notes", "issues/planner", "issues/comment-*.md",
		"issues/flaky/checks-*", "issues/flaky/flaky-*"}
}

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	store.Pruner
	tracker.Items
	area.Chats
	issues.Service
	selfrelease.Host
	sdksession.Headless
}

// Config is what the module reads of the site: Work is the card dir, Root patrol's checkout, IssueKeep the age from which
// a settled issue goes.
type Config struct {
	Work, Root string
	IssueKeep  time.Duration
}

// Issues is the module over h.
type Issues struct {
	h Host
	c Config
	// releasing is set while a release of patrol's main runs, writingText while editor writes a release text.
	releasing, writingText atomic.Bool
	// gh reads the pull requests; tests replace it.
	gh selfrelease.Runner
}

// New is the module over h.
func New(h Host, c Config) *Issues { return &Issues{h: h, c: c, gh: selfrelease.GH} }

func commands() []sdk.Command {
	id, text := sdk.Field("id", sdk.ArgID), sdk.Field("text", sdk.ArgText)

	return []sdk.Command{
		sdk.PageCommand(CmdClose, id, text), sdk.PageCommand(CmdSkip, id, sdk.Enum("step", "design", "review"), text),
		sdk.PageCommand(CmdRetry, id, sdk.Enum("step", "triage", "groom", "plan", "mockup", "code", "checks", "review", "design"), sdk.Note()),
		sdk.PageCommand(CmdStop, id, sdk.Note()), sdk.PageCommand(CmdReset, id, sdk.Note()),
		sdk.PageCommand(CmdLevel, id, sdk.Field("level", sdk.ArgSlug), sdk.Note()), sdk.PageCommand(CmdLive, id),
		sdk.PageCommand(CmdSketch, id, sdk.Pick("model"), sdk.Pick("effort"), sdk.Pick("session", "new")),
		sdk.PageCommand(CmdWorktreeChat, sdk.Field("branch", sdk.ArgBranch).Opt(), sdk.Pick("model"), sdk.Pick("effort"),
			sdk.Pick("browser", "cmux", "none")),
		sdk.PageCommand(CmdDelete, id),
		sdk.PageCommand(CmdPullTake, sdk.Field("number", sdk.ArgID)),
		sdk.PageCommand(CmdRelease, sdk.Field("version", sdk.ArgVersion), sdk.Field("notes", sdk.ArgLine).Opt()),
		sdk.PageCommand(CmdReleaseText),
		sdk.PageCommand(CmdDeputy, sdk.Enum("level", "off", "1", "2", "3")),
		sdk.PageCommand(CmdDeputySummary), sdk.PageCommand(CmdDeputySummaryRead, id),
		sdk.PageCommand(CmdDeputyMine, id),
	}
}

// keyDeputy is the board key of the deputy, kindItems every event of an item.
const (
	keyDeputy = "deputy"
	kindItems = "item.*"
)

// keyRelease is the board key of patrol's own release.
const keyRelease = "patrol_release"

// keyPulls and kindPulls are the board key and the event of patrol's open pull requests, kindPullLanded the event of one
// that reached main.
const (
	keyPulls       = "patrol_pulls"
	kindPulls      = "patrol.pulls"
	kindPullLanded = tracker.EventPullLanded
)

// releaseKinds are the events of a release of patrol's main and of its text.
func releaseKinds() []string {
	return []string{"patrol.release-started", "patrol.release-refused", "patrol.release-failed", "patrol.release-pushed",
		"patrol.release-checked", "patrol.release-published", "patrol.release-publish-failed", "patrol.release-pull-closed",
		"patrol.release-text-started", "patrol.release-text-written", "patrol.release-text-failed"}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			{ID: JobIssuePrune, Rank: 160, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Issue prune",
				Does: []string{"prunes closed issues", "removes orphan item dirs", "removes orphan lane previews", "drops settled proposals",
					"removes old steward scratch", "removes closed issues' old shots"}},
			{ID: JobReleaseCheck, Rank: 165, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: time.Minute,
				Label: "Release check",
				Does: []string{"reads a pushed release's check", "records its GitHub state", "creates the GitHub Release",
					"closes released pull requests"}},
			{ID: JobPulls, Rank: 166, Class: sdk.JobClassLocal,
				Every: 5 * time.Minute, Timeout: time.Minute,
				Label: "Pulls check",
				Does:  []string{"reads open pull requests", "reads each head's check"}},
			{ID: JobDeputy, Rank: 167, Class: sdk.JobClassLocal,
				Every: 5 * time.Minute, Timeout: time.Minute,
				Label: "Deputy",
				Does: []string{"has approvers judge asks", "answers by rule or verdict", "leaves the rest to the user",
					"writes a summary after a break", "has guard recheck every 10 lands"}},
			{ID: JobClasses, Rank: 168, Class: sdk.JobClassLocal,
				Every: 24 * time.Hour, Timeout: time.Minute,
				Label: "Finding classes",
				Does: []string{"collects findings, failed checks", "counts those that repeat", "sends supervisor classes weekly",
					"recounts 14 days after a land"}},
		},
		Sections: []sdk.BoardSection{
			{Key: keyRelease, Routes: []string{sdk.AllRoutes}, Kinds: append(releaseKinds(), kindItems),
				View: (*PatrolRelease)(nil)},
			{Key: keyPulls, Routes: []string{Name}, Kinds: []string{kindPulls, kindPullLanded, kindItems},
				View: []PatrolPull(nil)},
			{Key: keyDeputy, Routes: []string{Name}, Kinds: []string{"deputy.*", kindItems}},
		},
		Reclaim: []sdk.Reclaim{
			{Class: classIssues, What: "settled issues with their rows, events and item dirs, and events of gone items", Settled: true,
				Owns: sdk.Owned{Tables: []string{"item", "item_doc", "item_step", "item_artifact", "item_finding", "item_early",
					"item_slot_wait", "item_decision", "item_land_wait", "item_land", "item_land_batch", "item_flight", "item_pull", "land_intent",
					"step_retry", "step_cut", "item_failure", "item_failed_run", "main_filed", "make_pass", "item_sweep"}}},
			{Class: classItemDirs, What: "item dirs with no item row", Owns: sdk.Owned{Entries: []string{"shared/items"}}},
			{Class: classItemShots, What: "step screenshots of issues closed past their keep", Settled: true},
			{Class: classWorktrees, What: "worktrees and branches of gone or settled issues", Owns: sdk.Owned{Entries: []string{"issues/lanes"}}},
			{Class: classPreviews, What: "preview logs and locks with no worktree dir",
				Owns: sdk.Owned{Entries: []string{".run/steward"}}},
			{Class: classProposals, What: "applied, rejected and superseded proposals past their keep",
				Owns: sdk.Owned{Tables: []string{"proposal"}}},
			{Class: classScratch, What: "loose files of the steward's sessions in issues and old check logs in issues/flaky, past their keep",
				Owns: sdk.Owned{Entries: scratch()}},
		},
		Keeps: sdk.Owned{Tables: []string{"land_batch", "notice", "unsent", "step_sleep", "deputy_level",
			"deputy_told", "deputy_verdict", "deputy_summary", "deputy_recheck", "user_presence", "board_finding", "board_figure",
			"finding_class", "finding_hit", "issue_expect"},
			Entries: []string{"issues", "issues/.claude", "issues/.DS_Store", "issues/main", "issues/main.lock", "issues/flaky",
				"issues/batch", "issues/idle"}},
		Subscriptions: []sdk.Subscription{{Name: subUnblocks, Kind: tracker.EventState,
			Match: map[string][]string{keyTo: {string(tracker.StateLanded), string(tracker.StateDone), string(tracker.StateWontfix),
				string(tracker.StateMerged)}}},
			{Name: subDeputyAsk, Kind: tracker.EventAsked}, {Name: subDeputyLevel, Kind: tracker.EventDeputyLevel},
			{Name: subDeputyAnswer, Kind: tracker.EventAnswered}},
		Commands: commands(),
		Targets:  targets(),
		Switches: []sdk.Switch{
			{Key: keyIntake, Doc: "Whether the steward takes new issues into work; off also holds the next step of auto issues in work",
				Default: sdk.StateOff, Store: "patrol.db: intake", Advised: true,
				Values: sdk.Choices(sdk.CmdIntake, "state", map[string]string{"leader": agentSteward}, sdk.StateOn, sdk.StateOff)},
			{Key: keyDeputyLevel, Doc: "Which asks the deputy answers for you; it is off until you choose a level",
				Store:  "patrol.db: deputy_level",
				Values: append([]sdk.Choice{{}}, sdk.Choices(CmdDeputy, "level", nil, "off", "1", "2", "3")...)},
		},
	}
}

// The keys of the feature's switches.
const (
	keyIntake      = "steward-intake"
	keyDeputyLevel = "deputy-level"
)

// The targets of the feature.
const (
	TargetTriage = "issues.triage"
	TargetReview = "issues.review"
	TargetDeputy = "issues.deputy"
)

func targets() []sdk.Target {
	return []sdk.Target{
		{ID: TargetTriage, Title: "Issue triage", Repos: sdk.ReposNone, Lifecycle: sdk.LifecycleStanding,
			Does: "The steward reads it when it triages a new patrol issue or a message: it changes what it takes into work and how",
			Readers: []sdk.TargetReader{{Agent: agentSteward, Kind: tracker.KindIssue, Step: sdk.StepTriage},
				{Agent: agentSteward, Run: sdk.RunMessage}},
			Proposers: []string{agentSteward, agentSupervisor}},
		{ID: TargetReview, Title: "Issue review", Repos: sdk.ReposNone, Lifecycle: sdk.LifecycleStanding,
			Does:    "The reviewer reads it when it reviews the code of a patrol issue: it changes what it flags",
			Readers: []sdk.TargetReader{{Agent: agentReviewer, Kind: tracker.KindIssue, Step: sdk.StepReview}}},
		{ID: TargetDeputy, Title: "Deputy rules", Repos: sdk.ReposNone, Lifecycle: sdk.LifecycleStanding,
			Does: "The deputy reads it on each ask it has judged and passes it to the approvers it calls: it binds their " +
				"verdicts; answers by rule alone do not read it",
			Readers: []sdk.TargetReader{{Agent: agentDeputy}}},
	}
}

// Module is Declaration with the runs, the classes and the sidebar rows set.
func (i *Issues) Module() sdk.Module {
	m := Declaration()
	m.Sidebar = i.h.SidebarIssues

	runs := map[string]func(context.Context) error{
		JobIssuePrune:   func(ctx context.Context) error { return i.h.Prune(ctx, Name) },
		JobReleaseCheck: i.checkRelease,
		JobPulls:        i.checkPulls,
		JobDeputy:       i.h.DeputyPass,
		JobClasses:      i.h.ClassPass,
	}

	for k := range m.Jobs {
		m.Jobs[k].Run = runs[m.Jobs[k].ID]
	}

	for k := range m.Commands {
		name := m.Commands[k].Name
		m.Commands[k].Run = func(ctx context.Context, arg string) (bool, error) { return false, i.run(ctx, name, arg) }
	}

	for k := range m.Subscriptions {
		switch m.Subscriptions[k].Name {
		case subUnblocks:
			m.Subscriptions[k].Run = i.h.QueueUnblocks
		case subDeputyAsk, subDeputyLevel:
			m.Subscriptions[k].Run = i.wakeDeputy
		case subDeputyAnswer:
			m.Subscriptions[k].Run = i.h.NoteDeputyAnswer
		}
	}

	for k := range m.Sections {
		switch m.Sections[k].Key {
		case keyRelease:
			m.Sections[k].Build = i.releaseBlock
		case keyPulls:
			m.Sections[k].Build = i.pullsBlock
		}
	}

	for k := range m.Switches {
		switch m.Switches[k].Key {
		case keyIntake:
			m.Switches[k].IsSet = sdk.SetByRow(i.h, Name, `SELECT count(*) FROM intake WHERE leader = ?`, agentSteward)
			m.Switches[k].InEffect = sdk.StateByRow(i.h, Name, `SELECT count(*) FROM intake WHERE leader = ? AND "on" = 1`, agentSteward)
		case keyDeputyLevel:
			m.Switches[k].Value = i.deputyLevel
			m.Switches[k].IsSet = func(ctx context.Context) (bool, error) {
				level, err := i.deputyLevel(ctx)

				return level != "", err
			}
		}
	}

	i.classes(m.Reclaim)

	return m
}

// deputyLevel is the level the user chose, "" without one.
func (i *Issues) deputyLevel(ctx context.Context) (string, error) {
	s := i.h.Store(Name)
	if s == nil {
		return "", nil
	}

	var level int

	err := s.Read().QueryRowContext(ctx, `SELECT level FROM deputy_level`).Scan(&level)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("deputy level: %w", err)
	case level == 0:
		return sdk.StateOff, nil
	}

	return strconv.Itoa(level), nil
}

// wakeDeputy only wakes the job, as it runs in the transaction that delivers the event.
func (i *Issues) wakeDeputy(context.Context, store.Querier, *journal.Event) error {
	i.h.RunNow(JobDeputy)

	return nil
}

// run runs the command name, then the jobs that read what it changed, whether or not it failed.
func (i *Issues) run(ctx context.Context, name, arg string) error {
	switch name {
	case CmdDelete:
		return i.after(i.h.DeleteIssue(ctx, arg), sdk.JobItemSteps)
	case CmdPullTake:
		return i.after(i.takePull(ctx, arg), sdk.JobItemSteps)
	case CmdSketch, CmdWorktreeChat:
		return i.after(i.h.AgentLaunch(ctx, name, arg), sdk.JobSessionUpkeep, sdk.JobWorkspacesDock)
	case CmdRelease:
		tag, notes, _ := strings.Cut(strings.TrimSpace(arg), " ")

		return i.release(ctx, tag, notes)
	case CmdReleaseText:
		return i.writeReleaseText(ctx)
	case CmdDeputy:
		return i.after(i.h.SetDeputyLevel(ctx, arg), sdk.JobItemSteps)
	case CmdDeputySummary:
		return i.h.AskDeputySummary(ctx)
	case CmdDeputySummaryRead, CmdDeputyMine:
		id, err := deputyID(arg)
		if err != nil {
			return err
		}

		if name == CmdDeputyMine {
			return i.h.TakeAsk(ctx, id)
		}

		return i.h.ReadDeputySummary(ctx, id)
	}

	return i.after(i.h.IssueCommand(ctx, name, arg), sdk.JobSessionUpkeep, sdk.JobWorkspacesDock, sdk.JobItemSteps)
}

var errBadArg = errors.New("bad argument")

func deputyID(arg string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w %q: %w", errBadArg, arg, err)
	}

	return id, nil
}

func (i *Issues) after(err error, jobs ...string) error {
	i.h.RunNow(jobs...)

	return err
}

// classes sets the Keep, Held and Drop of each class of rec, in Declaration's order.
func (i *Issues) classes(rec []sdk.Reclaim) {
	byClass := map[string]*sdk.Reclaim{}
	for k := range rec {
		byClass[rec[k].Class] = &rec[k]
	}

	c := byClass[classIssues]
	c.Keep = i.c.IssueKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		ids, err := i.h.Tracker().Settled(ctx, tracker.KindIssue, settledCutoff(now, keep), keep < 0)
		h := held(ctx, i.itemDirs(ids))

		events, eerr := i.h.Tracker().OrphanEvents(ctx)
		h.Count += events

		return h, errors.Join(err, eerr)
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		gone, err := i.h.Tracker().Prune(ctx, i.c.Work, tracker.KindIssue, settledCutoff(now, keep), keep < 0)

		return sdk.PrunedText(gone, "closed issue"), err
	}

	c = byClass[classItemDirs]
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		ids, err := i.h.Tracker().OrphanDirs(ctx, i.c.Work)

		return held(ctx, i.itemDirs(ids)), err
	}
	c.Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		dirs, err := i.h.Tracker().SweepDirs(ctx, i.c.Work)

		return sdk.SweepText(len(dirs), "orphan item dirs"), err
	}

	c = byClass[classWorktrees]
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		dirs, err := i.h.IssueLanes(ctx)

		return held(ctx, dirs), err
	}
	c.Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		n, err := i.h.SweepIssueLanes(ctx)

		return sdk.SweepText(n, "orphan lane dirs"), err
	}

	c = byClass[classPreviews]
	c.Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		return held(ctx, preview.OrphanLaneFiles(i.c.Work)), nil
	}
	c.Drop = func(ctx context.Context, _ time.Time, _ time.Duration) (string, error) {
		n, err := preview.SweepLaneFiles(ctx, i.c.Work)

		return sdk.SweepText(n, "orphan lane preview files"), err
	}

	i.shotClass(byClass[classItemShots])
	i.proposalClass(byClass[classProposals])
	i.scratchClass(byClass[classScratch])
}

func (i *Issues) shotClass(c *sdk.Reclaim) {
	c.Keep = shotKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		ids, err := i.h.Tracker().ShotDirs(ctx, i.c.Work, settledCutoff(now, keep))
		dirs := i.itemDirs(ids)

		for k := range dirs {
			dirs[k] = filepath.Join(dirs[k], "shots")
		}

		return held(ctx, dirs), err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		ids, err := i.h.Tracker().PruneShots(ctx, i.c.Work, settledCutoff(now, keep))

		return sdk.SweepText(len(ids), "closed issues' shot dirs"), err
	}
}

func (i *Issues) proposalClass(c *sdk.Reclaim) {
	c.Keep = i.c.IssueKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := proposal.StaleSettled(ctx, i.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.Held{Count: int(n)}, err
	}
	c.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := proposal.PruneSettled(ctx, i.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.SweepText(int(n), "settled proposals"), err
	}
}

func (i *Issues) scratchClass(c *sdk.Reclaim) {
	c.Keep = sdk.ScratchKeep
	c.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		return held(ctx, sdk.Older(i.c.Work, scratch(), keep, now)), nil
	}
	c.Drop = func(_ context.Context, now time.Time, keep time.Duration) (string, error) {
		n := 0

		for _, p := range sdk.Older(i.c.Work, scratch(), keep, now) {
			if os.RemoveAll(p) == nil {
				n++
			}
		}

		return sdk.SweepText(n, "old steward scratch files"), nil
	}
}

// itemDirs are the item dirs of ids.
func (i *Issues) itemDirs(ids []int64) []string {
	dirs := make([]string, 0, len(ids))
	for _, id := range ids {
		dirs = append(dirs, tracker.ItemDir(i.c.Work, id))
	}

	return dirs
}

// held counts the paths and the bytes under them.
func held(ctx context.Context, paths []string) sdk.Held {
	size, _ := disk.Bytes(ctx, paths...)

	return sdk.Held{Count: len(paths), Bytes: size}
}

// settledCutoff is the second before which an item counts as settled; a zero keep takes every item settled so far.
func settledCutoff(now time.Time, keep time.Duration) int64 {
	if keep <= 0 {
		return now.Unix() + 1
	}

	return now.Add(-keep).Unix()
}
