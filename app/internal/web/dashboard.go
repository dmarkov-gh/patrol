package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/features"
	"patrol/internal/icon"
	"patrol/internal/jobrun"
	"patrol/internal/roles"
	"patrol/internal/roster"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

type (
	// Tone is the sidebar's color of a row by meaning.
	Tone string

	// ActState is where the last command of a row stands.
	ActState string

	// JobState is the state of a job row.
	JobState string

	// Can names an action a row's buttons may offer.
	Can string

	Dashboard struct {
		Token string `json:"token"`
		// Boot changes on each restart; a paired phone gets it without the token.
		Boot string `json:"boot"`
		// State is the header's state word, Tone its color; Step and Last are what patrol does and printed.
		State   string `json:"state"`
		Tone    Tone   `json:"tone"`
		Step    string `json:"step,omitempty"`
		Last    string `json:"last,omitempty"`
		Version string `json:"version"`
		// UI is the file name of the page bundle this patrol serves; a page running another one is older.
		UI   string `json:"ui,omitempty"`
		At   string `json:"at,omitempty"`
		Next string `json:"next,omitempty"`
		// Pause says what waits; the Features say why.
		Pause string `json:"pause,omitempty"`
		// Checks are the periodic checks, in the order of the checks section.
		Checks []CheckRow `json:"checks,omitempty"`
		// Features are what the checks gate, in the order of the built-in `features` names.
		Features []FeatureRow `json:"features,omitempty"`
		// Accounts are the Claude accounts' usage by profile, with the work that waits for a rejected limit.
		Accounts []AccountUsage `json:"accounts,omitempty"`
		// ContextSave is the context percent at which patrol asks a planner to save and clear.
		ContextSave int `json:"context_save"`
		// Shell is the shell of the user's terminal, the syntax a command block shows and copies.
		Shell string `json:"shell"`
		// Window is the rows one answer of a list holds and the page shows at first.
		Window int `json:"window"`
		// Chatter is the per-turn event kinds a timeline hides.
		Chatter []string `json:"chatter"`
		// Focus is the page route of the workspace on screen: task/KEY, reviews/ID; FocusSeq counts its
		// changes, so a repeated route still moves the page; FocusExact is an explicit show, followed unless the route is the same.
		Focus      string           `json:"focus,omitempty"`
		FocusSeq   int64            `json:"focus_seq,omitempty"`
		FocusExact bool             `json:"focus_exact,omitempty"`
		Registry   tracker.Registry `json:"registry"`
		// Controls are the issue controls of `Table.ControlList` in registry order.
		Controls []ControlRow `json:"controls"`
		// Leaders are the steward, foreman and inspector in that order.
		Leaders []LeaderCard `json:"leaders"`
		// Tasks is the foreman's board: the tasks in the start status with their parts.
		Tasks        []TaskCard       `json:"tasks"`
		Rules        []RuleRow        `json:"rules"`
		Areas        []AreaCard       `json:"areas"`
		Security     Security         `json:"security"`
		Instructions []InstructionRow `json:"instructions"`
		// Repos are the checkouts' paths, `patrol` first.
		Repos []string `json:"repos"`
		// Developers are the team's usernames, the rules' Authors list.
		Developers []string `json:"developers"`
		// RepoFacts are the repos' branches, state, worktree owners and registrations as the repos job last read them.
		RepoFacts      []RepoFact       `json:"repo_facts"`
		InstructionUse []InstructionUse `json:"instruction_use"`
		// InstructionTargets are the targets the features declare, what an instruction may name.
		InstructionTargets []InstructionTarget `json:"instruction_targets"`
		UserActs           []UserAct           `json:"user_acts,omitempty"`
		Alerts             []Alert             `json:"alerts"`
		ConfigPending      []string            `json:"config_pending,omitempty"` // the config.yml keys that wait for a reload
		Causes             []Cause             `json:"causes"`
		MechanicRun        *MechanicRun        `json:"mechanic_run,omitempty"`
		Errors             []Cause             `json:"errors,omitempty"` // the `patrol.error` rows no cause matches
		Jobs               []Job               `json:"jobs"`
		OtherJobs          []Job               `json:"other_jobs,omitempty"`
		Groups             []TaskGroup         `json:"groups"`
		OpenEpics          []OpenEpic          `json:"open_epics"`
		TaskQueue          []TaskQueueRow      `json:"task_queue"`
		Chats              []ChatRow           `json:"chats"`
		Devkubes           []DevkubeRow        `json:"devkubes,omitempty"`
		Plugins            []PluginVersion     `json:"plugins,omitempty"`
		Disk               []DiskClass         `json:"disk,omitempty"`
		Cleanup            []CleanupClass      `json:"cleanup,omitempty"`
		Reset              *ResetPlan          `json:"reset,omitempty"`
		Awake              *AwakeView          `json:"awake,omitempty"`
		Mac                *MacView            `json:"mac,omitempty"`
		Research           []ResearchRow       `json:"research"`
		Sessions           []SessionRow        `json:"sessions"`
		MRs                []MRRow             `json:"mrs"`
		Releases           []ReleaseRow        `json:"releases"`
		Rollouts           []RolloutRow        `json:"rollouts"`
		Changes            []ChangeRow         `json:"changes"`
		// AgentChats are the agents whose chat holds a conversation to continue.
		AgentChats []string `json:"agent_chats,omitempty"`
		// Proposals are the live ones of every owner: an open one waits for the user, a waiting one for its issue's land.
		Proposals []Proposal `json:"proposals"`
		// Moves are the deliveries waiting for the user, oldest first.
		Moves    []Move        `json:"moves"`
		Commands []CommandRow  `json:"commands"`
		Team     []roster.Dept `json:"team"`
		// Decks are the lines each member says when idle or away, by member name.
		Decks map[string][]DeckLine `json:"decks,omitempty"`
		// Mail and Ended are what patrol told sessions and the sessions that ended, lately, newest first.
		Mail  []MailRow  `json:"mail,omitempty"`
		Ended []EndedRow `json:"ended,omitempty"`
		// Talk is what sessions asked patrol and what came back, and what patrol and sessions sent them, lately, newest first.
		Talk []TalkRow `json:"talk,omitempty"`
		// Deliveries are the deliveries in motion not for the user, oldest first.
		Deliveries []DeliveryRow `json:"deliveries,omitempty"`
		// MREvents are what patrol did to MRs lately, newest first.
		MREvents []MREventRow `json:"mrevents,omitempty"`
		// Stale is set when main moved reloadPaths since this build.
		Stale bool `json:"stale,omitempty"`
		// Reload is the reload a land left pending; nil when none.
		Reload *PendingReload `json:"reload,omitempty"`
		// Ahead lists the commits under reloadPaths (app/, ui/, cmux/) that main has beyond this build and no issue note names.
		Ahead []AheadCommit `json:"ahead,omitempty"`
		// Deputy is what the deputy may answer, did and left to the user.
		Deputy *DeputyBoard `json:"deputy,omitempty"`
		// BuiltAt is the running build's commit time, unix seconds.
		BuiltAt int64 `json:"built_at,omitempty"`
		// Routes are the page routes this build holds the keys of; AllRoutes: every key.
		Routes []string `json:"routes"`
		// Sections are the build's section times, for the slow-build line; never sent.
		Sections []Section `json:"-"`
	}

	// Want says whether a board key is built; nil wants every key.
	Want func(key string) bool

	// PendingReload is a reload a land left for the user's Update; Critical holds new work until it runs.
	PendingReload struct {
		Since    int64 `json:"since"` // unix seconds
		Issue    int64 `json:"issue,omitempty"`
		Critical bool  `json:"critical,omitempty"`
	}

	// AheadCommit is a commit main has beyond the running build.
	AheadCommit struct {
		SHA     string `json:"sha"`
		Subject string `json:"subject"`
	}

	// DeputyBoard is the deputy at Level, "" while the user chose none and it is off; times are unix seconds and every list
	// is newest first.
	DeputyBoard struct {
		Level       string           `json:"level"`
		Levels      []DeputyLevelRow `json:"levels"`
		Judging     []DeputyRun      `json:"judging,omitempty"`
		Waiting     []DeputyWait     `json:"waiting,omitempty"`
		Decisions   []DeputyDecision `json:"decisions,omitempty"`
		TodayTokens int64            `json:"today_tokens"`
		History     []DeputyDialogue `json:"history,omitempty"`
		Summaries   []DeputySummary  `json:"summaries,omitempty"`
		// SummaryTokens is what today's summaries cost, apart from TodayTokens; SummaryOff is why none can be asked for now.
		SummaryTokens int64  `json:"summary_tokens,omitempty"`
		SummaryOff    string `json:"summary_off,omitempty"`
		// Recheck is guard's recheck of the deputy's Land answers, nil before the first issue counts.
		Recheck *DeputyRecheck `json:"recheck,omitempty"`
	}

	// DeputyRecheck is the newest recheck sent, with one row per issue: Checked have guard's answer, Waiting wait for it
	// since Sent and Lost got none. Counted of the Of issues of the next one are there.
	DeputyRecheck struct {
		Counted int                `json:"counted"`
		Of      int                `json:"of"`
		Checked int                `json:"checked,omitempty"`
		Wrong   int                `json:"wrong,omitempty"`
		Widened int                `json:"widened,omitempty"`
		Waiting int                `json:"waiting,omitempty"`
		Lost    int                `json:"lost,omitempty"`
		Sent    int64              `json:"sent,omitempty"`
		Rows    []DeputyRecheckRow `json:"rows,omitempty"`
	}

	// DeputyRecheckRow is an issue of a recheck: Answer is the deputy's newest option, Right, Widened and Why are guard's
	// words once Answered, and Filed is the issue of its finding.
	DeputyRecheckRow struct {
		Item     int64  `json:"item"`
		Title    string `json:"title"`
		Answer   string `json:"answer"`
		Answered int64  `json:"answered,omitempty"`
		Right    bool   `json:"right,omitempty"`
		Widened  bool   `json:"widened,omitempty"`
		Why      string `json:"why,omitempty"`
		Filed    int64  `json:"filed,omitempty"`
	}

	// DeputySummary is the deputy's text on what happened from Since to Until, written on the user's return or when asked:
	// Cause is return or asked, and Lines stand in the order of their sections.
	DeputySummary struct {
		ID      int64               `json:"id"`
		Since   int64               `json:"since"`
		Until   int64               `json:"until"`
		Cause   string              `json:"cause"`
		At      int64               `json:"at"`
		Writing bool                `json:"writing,omitempty"`
		Read    bool                `json:"read,omitempty"`
		Tokens  int64               `json:"tokens,omitempty"`
		Opening string              `json:"opening,omitempty"`
		Lines   []DeputySummaryLine `json:"lines,omitempty"`
	}

	// DeputySummaryLine is a line in the Section waiting, mistakes, landed, decided or stops: Grounds is what a decision
	// rests on, Reload that a land works after a reload, Plain that the words are patrol's own.
	DeputySummaryLine struct {
		Section string  `json:"section"`
		Text    string  `json:"text"`
		Items   []int64 `json:"items,omitempty"`
		Ask     int64   `json:"ask,omitempty"`
		At      int64   `json:"at"`
		Grounds string  `json:"grounds,omitempty"`
		Reload  bool    `json:"reload,omitempty"`
		Plain   bool    `json:"plain,omitempty"`
	}

	// DeputyLevelRow is a level the user may choose: what it answers beyond the one below, and what a day of it costs in
	// Tokens, unknown until Measured.
	DeputyLevelRow struct {
		Level    string `json:"level"`
		Does     string `json:"does"`
		Tokens   int64  `json:"tokens,omitempty"`
		Measured bool   `json:"measured,omitempty"`
	}

	// DeputyRun is a run of an approver in progress.
	DeputyRun struct {
		Ask      int64  `json:"ask"`
		Item     int64  `json:"item"`
		Title    string `json:"title"`
		Approver string `json:"approver"`
		Since    int64  `json:"since"`
	}

	// DeputyWait is an open ask no approver's run may start on yet, and Why.
	DeputyWait struct {
		Ask   int64  `json:"ask"`
		Item  int64  `json:"item"`
		Title string `json:"title"`
		Why   string `json:"why"`
		Since int64  `json:"since"`
	}

	// DeputyDecision is what was decided on an ask or in the record ID: Act is answer, retry or idle, Outcome did, would, left,
	// held, judged for an ask it only had judged, or closed for one that then closed; Result is of an approver that did not pass.
	DeputyDecision struct {
		ID      int64    `json:"id,omitempty"`
		Ask     int64    `json:"ask,omitempty"`
		Item    int64    `json:"item"`
		Title   string   `json:"title"`
		Step    string   `json:"step,omitempty"`
		Act     string   `json:"act"`
		Outcome string   `json:"outcome"`
		Hidden  bool     `json:"hidden,omitempty"`
		Pick    string   `json:"pick,omitempty"`
		Result  string   `json:"result,omitempty"`
		By      []string `json:"by,omitempty"`
		Why     string   `json:"why,omitempty"`
		Tokens  int64    `json:"tokens,omitempty"`
		At      int64    `json:"at"`
	}

	// DeputyDialogue is the deputy's way with one ask: By is who answered, Grounds what the deputy's answer rests on, and
	// Outcome open, landed, reworked, otherwise (the user answered against it) or closed.
	DeputyDialogue struct {
		Ask      int64           `json:"ask"`
		Item     int64           `json:"item"`
		Title    string          `json:"title"`
		Step     string          `json:"step,omitempty"`
		Question string          `json:"question,omitempty"`
		Asked    int64           `json:"asked,omitempty"`
		Verdicts []DeputyVerdict `json:"verdicts,omitempty"`
		Told     string          `json:"told,omitempty"` // the outcome of its newest record, with Why
		Why      string          `json:"why,omitempty"`
		Answered int64           `json:"answered,omitempty"`
		By       string          `json:"by,omitempty"`
		Grounds  string          `json:"grounds,omitempty"`
		Answer   string          `json:"answer,omitempty"`
		Text     string          `json:"text,omitempty"`
		Tokens   int64           `json:"tokens,omitempty"`
		Outcome  string          `json:"outcome"`
	}

	// DeputyVerdict is an approver's run on an ask; while Hidden its verdict waits for the user's answer.
	DeputyVerdict struct {
		Approver string       `json:"approver"`
		Level    int          `json:"level"`
		Started  int64        `json:"started"`
		Ended    int64        `json:"ended,omitempty"`
		Tokens   int64        `json:"tokens,omitempty"`
		Model    string       `json:"model,omitempty"`
		Hidden   bool         `json:"hidden,omitempty"`
		Result   string       `json:"result,omitempty"`
		Pick     string       `json:"pick,omitempty"`
		Note     string       `json:"note,omitempty"`
		Reason   string       `json:"reason,omitempty"`
		Facts    []DeputyFact `json:"facts,omitempty"`
	}

	// DeputyFact is what an approver read at Path.
	DeputyFact struct {
		Path string `json:"path"`
		Fact string `json:"fact"`
	}

	// Alert is a banner; one with an ID is a problem `dismiss ID` clears.
	Alert struct {
		ID   string `json:"id,omitempty"`
		Text string `json:"text"`
		Ts   int64  `json:"ts,omitempty"`
		// Notice marks a normal state the page lists with its text, outside Garage.
		Notice bool `json:"notice,omitempty"`
	}

	// Act is the last command patrol ran on a row: queued, running, done or failed.
	Act struct {
		Cmd   string   `json:"cmd"`
		State ActState `json:"state"`
		Error string   `json:"error,omitempty"`
	}

	// ControlRow is one issue control: its Line is what `patrol issue controls` prints in DOES, Who the members that may do it.
	ControlRow struct {
		Name string   `json:"name"`
		Does string   `json:"does"`
		Line string   `json:"line"`
		Page []string `json:"page"`
		Who  []string `json:"who"`
	}

	// NextRun is a leader's job or deep pass the page counts down to: At is its planned start (0 when none is
	// planned), Every a job's interval, Start and Ended the newest run's, Ended 0 while it runs.
	NextRun struct {
		Kind  string `json:"kind"`
		Name  string `json:"name"`
		Does  string `json:"does"`
		Every string `json:"every,omitempty"`
		At    int64  `json:"at,omitempty"`
		Start int64  `json:"start,omitempty"`
		Ended int64  `json:"ended,omitempty"`
	}

	// LeaderCard is a leader's head and board: its intake, Used of Slots (issues or reviews in work, active unheld
	// tasks), Busy steps running, its talk, and Cards, the items it leads that are open or
	// settled within issue_keep (issues, reviews; the foreman's parts sit in Tasks).
	LeaderCard struct {
		Role     string                `json:"role"`
		Name     string                `json:"name"`
		State    string                `json:"state,omitempty"`
		Tone     Tone                  `json:"tone,omitempty"`
		Intake   bool                  `json:"intake"`
		Slots    int                   `json:"slots"`
		Used     int                   `json:"used"`
		Busy     int                   `json:"busy"`
		Working  int                   `json:"working,omitempty"`
		Asking   int                   `json:"asking,omitempty"`
		InWork   int                   `json:"in_work,omitempty"` // issues taken and not yet landed or closed, slot or not
		Queued   int                   `json:"queued,omitempty"`  // messages no run took yet
		Running  bool                  `json:"running,omitempty"`
		Debriefs int                   `json:"debriefs,omitempty"`
		Last     string                `json:"last,omitempty"` // the last run's report
		Talk     []TalkRow             `json:"talk,omitempty"`
		Cards    []tracker.ItemSummary `json:"cards"` // the full records are at /patrol/api/issue/{id}
		// Holders are the refs of the items holding a slot: issue and review ids, task keys.
		Holders []string `json:"holders,omitempty"`
		// Next are the jobs and the deep pass the page counts down to.
		Next []NextRun `json:"next,omitempty"`
		// Triaging are the new issues a running triage takes beside its own.
		Triaging []int64 `json:"triaging,omitempty"`
		// Pending are the landed issues whose commit main has and the running build lacks.
		Pending []int64 `json:"pending,omitempty"`
		// Landed are the issues closed done, newest first.
		Landed []ChangeRow `json:"landed,omitempty"`
	}

	// TaskCard is a task on the foreman's board; Parts carry their column and route.
	TaskCard struct {
		Key     string             `json:"key"`
		Summary string             `json:"summary"`
		Stage   string             `json:"stage"`
		StageAt int64              `json:"stage_at,omitempty"`
		Hold    string             `json:"hold,omitempty"`
		Asks    bool               `json:"asks,omitempty"`
		Design  bool               `json:"design,omitempty"` // a design waits for the user's approval
		Planner bool               `json:"planner,omitempty"`
		Parts   []tracker.ItemView `json:"parts"`
	}

	// Move is a delivery waiting for the user: a question, an action, a proposal, an instruction or an unread message.
	// Ref names the proposal or instruction; Step, Bind, Command and Dir are what an item's question or action carries.
	Move struct {
		ID        int64            `json:"id"`
		At        int64            `json:"at"`
		Kind      string           `json:"kind"`
		Sender    string           `json:"sender"`
		Text      string           `json:"text"`
		Options   []tracker.Option `json:"options,omitempty"`
		Item      int64            `json:"item,omitempty"`
		ItemKind  string           `json:"item_kind,omitempty"`
		ItemState string           `json:"item_state,omitempty"`
		Task      string           `json:"task,omitempty"`
		Ref       string           `json:"ref,omitempty"`
		Step      int64            `json:"step,omitempty"`
		Bind      string           `json:"bind,omitempty"`
		Command   string           `json:"command,omitempty"`
		Dir       string           `json:"dir,omitempty"`
		Tried     string           `json:"tried,omitempty"` // what the agent ran before it asked
		Run       int64            `json:"run,omitempty"`
		Blocks    bus.Blocks       `json:"blocks,omitzero"`
		Expects   bus.Expects      `json:"expects,omitempty"`
	}

	// Said is an action or message an agent sent the user, with the user's answer; a message's State is open or read.
	Said struct {
		ID         int64       `json:"id"`
		At         int64       `json:"at"`
		AnsweredAt int64       `json:"answered_at,omitempty"`
		Run        int64       `json:"run,omitempty"`
		Kind       string      `json:"kind"`
		Text       string      `json:"text"`
		Command    string      `json:"command,omitempty"`
		Dir        string      `json:"dir,omitempty"`
		Bind       string      `json:"bind,omitempty"`
		State      string      `json:"state"`
		Answer     string      `json:"answer,omitempty"`
		Blocks     bus.Blocks  `json:"blocks,omitzero"`
		Expects    bus.Expects `json:"expects,omitempty"`
	}

	// PlannerAsk is a question the planner puts to the user; the page shows one button per option and a free-text answer.
	PlannerAsk struct {
		ID         int64            `json:"id"`
		At         int64            `json:"at"`
		Question   string           `json:"question"`
		Options    []tracker.Option `json:"options"`
		Answered   int64            `json:"answered,omitempty"`
		AnswerKey  string           `json:"answer_key,omitempty"`
		AnswerText string           `json:"answer_text,omitempty"`
	}

	// RuleRow is a review rule with the review items it matches now.
	RuleRow struct {
		ID      int64    `json:"id"`
		Authors []string `json:"authors"`
		Repos   []string `json:"repos"`
		Level   string   `json:"level"`
		Created int64    `json:"created"`
		Matched int      `json:"matched"`
		Notes   []string `json:"notes,omitempty"` // the repo names that match no repo
		// OverriddenBy is the id of the rule that takes all this rule's MRs.
		OverriddenBy int64 `json:"overridden_by,omitempty"`
	}

	// DeckLine is one line a member says when idle or away: a fact or a tip, Sub its small print.
	DeckLine struct {
		Text string `json:"text"`
		Sub  string `json:"sub,omitempty"`
	}

	// MailRow is a message patrol sent a session; Kind and Task are the target's, At epoch seconds.
	MailRow struct {
		At   int64  `json:"at"`
		To   string `json:"to"`
		Kind string `json:"kind,omitempty"`
		Task string `json:"task,omitempty"`
		Text string `json:"text"`
	}

	// EndedRow is a session that ended lately; At is epoch seconds.
	EndedRow struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
		Task string `json:"task,omitempty"`
		Item string `json:"item,omitempty"` // a step's item kind: issue, part, review
		At   int64  `json:"at"`
	}

	// TalkRow is a message to Session (In, From its sender) or a command it ran with Answer; Shell: not a patrol one.
	TalkRow struct {
		At      int64  `json:"at"`
		Session string `json:"session,omitempty"`
		In      bool   `json:"in,omitempty"`
		From    string `json:"from,omitempty"`
		Text    string `json:"text"`
		Answer  string `json:"answer,omitempty"`
		Denied  bool   `json:"denied,omitempty"`
		Shell   bool   `json:"shell,omitempty"`
	}

	// MREventRow is one journal row of patrol acting on an MR of Task.
	MREventRow struct {
		At   int64  `json:"at"`
		Task string `json:"task,omitempty"`
		Kind string `json:"kind"`
		Text string `json:"text"`
	}

	// InstructionTarget is a declared target: Does says who reads it, when and what it changes, Repos is none, optional or
	// required, Request marks work a task takes, Readers are the agents once each, Reads every agent with when it reads.
	InstructionTarget struct {
		ID      string              `json:"id"`
		Title   string              `json:"title"`
		Does    string              `json:"does"`
		Repos   string              `json:"repos"`
		Request bool                `json:"request,omitempty"`
		Readers []string            `json:"readers"`
		Reads   []InstructionReader `json:"reads"`
	}

	// InstructionReader is an agent and At, when it reads: `KIND STEP` of an item, `deep run`, `message run` or `session`.
	InstructionReader struct {
		Agent string `json:"agent"`
		At    string `json:"at"`
	}

	// InstructionRow is an instruction of target Target (empty: nobody reads it) for the repos of its Marks; Over: a reader
	// lacks room; Reason, Asker, Repo: the open ask; Start: a task may start from it; Guide: the planner reads it, no area run.
	InstructionRow struct {
		ID       int64             `json:"id"`
		Created  int64             `json:"created,omitempty"`
		Start    bool              `json:"start,omitempty"`
		Guide    bool              `json:"guide,omitempty"`
		Text     string            `json:"text"`
		Detail   string            `json:"detail,omitempty"`
		Target   string            `json:"target"`
		Source   string            `json:"source"`
		State    string            `json:"state"`
		AskOff   bool              `json:"ask_off,omitempty"`
		Asker    string            `json:"asker,omitempty"`
		Reason   string            `json:"reason,omitempty"`
		Repo     string            `json:"repo,omitempty"`
		Rejected string            `json:"rejected,omitempty"`
		Over     bool              `json:"over,omitempty"`
		Marks    []InstructionMark `json:"marks,omitempty"`
	}

	// InstructionMark is an instruction in one repo: open, held by the open Offer or the running Chat, taken by Task, or done with MR.
	InstructionMark struct {
		Repo  string `json:"repo"`
		Task  string `json:"task,omitempty"`
		MR    string `json:"mr,omitempty"`
		Done  bool   `json:"done,omitempty"`
		Note  string `json:"note,omitempty"`
		Offer int64  `json:"offer,omitempty"`
		Chat  string `json:"chat,omitempty"`
	}

	// InstructionUse is the bytes of Limit that Agent (page name Nick, critter Kind) is shown; Over: some live one did not fit.
	InstructionUse struct {
		Agent string   `json:"agent"`
		Nick  string   `json:"nick,omitempty"`
		Kind  string   `json:"kind,omitempty"`
		Roles []string `json:"roles,omitempty"`
		Used  int      `json:"used"`
		Limit int      `json:"limit"`
		Over  bool     `json:"over,omitempty"`
	}

	// BoardHealth is a leader's board figures and its standing findings, oldest first.
	BoardHealth struct {
		Figures  []HealthFigure  `json:"figures,omitempty"`
		Findings []HealthFinding `json:"findings,omitempty"`
		// Expected are the issues' expectations: the newest settled first, then those waiting for their due.
		Expected []tracker.Expected `json:"expected,omitempty"`
	}

	// HealthFigure is a figure of the last week beside its usual level, Group the issues it covers: Value is empty with no
	// sample in the week, Usual while the data is too little. More: more is better; Off: worse than usual.
	HealthFigure struct {
		Name   string `json:"name"`
		Label  string `json:"label"`
		Group  string `json:"group,omitempty"`
		Size   string `json:"size,omitempty"`
		Value  string `json:"value,omitempty"`
		Usual  string `json:"usual,omitempty"`
		More   bool   `json:"more,omitempty"`
		Off    bool   `json:"off,omitempty"`
		Better bool   `json:"better,omitempty"`
	}

	HealthFinding struct {
		Rule    string `json:"rule"`
		Subject string `json:"subject"`
		Text    string `json:"text"`
		Since   int64  `json:"since"`
	}

	// AreaCard is an agent of the registry with its jobs' last results, its newest runs and its messages, oldest first.
	AreaCard struct {
		Area area.Area `json:"area"`
		// Profile is the Claude profile the agent's runs and chat use.
		Profile string `json:"profile,omitempty"`
		// Every is the shortest interval of the agent's jobs, DeepEvery the deep pass's; empty for none.
		Every     string         `json:"every,omitempty"`
		DeepEvery string         `json:"deep_every,omitempty"`
		Jobs      []jobrun.Run   `json:"jobs,omitempty"`
		Runs      []area.Run     `json:"runs,omitempty"`
		Messages  []area.Message `json:"messages,omitempty"`
		// Sent are the agent's deliveries to the user with their answers, oldest first.
		Sent []Said `json:"sent,omitempty"`
		// DeepDue says a deep request is queued; Deep is the row of the agent's deep job.
		DeepDue bool `json:"deep_due,omitempty"`
		Deep    *Job `json:"deep,omitempty"`
		// Resets are the agent's context resets, oldest first.
		Resets        []AreaReset        `json:"resets,omitempty"`
		Subscriptions []AreaSubscription `json:"subscriptions,omitempty"`
		// Talk counts the runs, messages and sent deliveries past the clear; Window is how many of the newest the lists above hold.
		Talk   int `json:"talk,omitempty"`
		Window int `json:"window,omitempty"`
		// Oldest is the id of the agent's first message, 0 when none.
		Oldest int64 `json:"oldest,omitempty"`
		// Cites, on the designer's card, are the design rules findings cited in the last 30 days.
		Cites []tracker.RuleCite `json:"cites,omitempty"`
		// Classes, on the card of the agent with the classes panel, are the finding classes, the most met first.
		Classes []tracker.FindingClass `json:"classes,omitempty"`
		// Wait is the agent's queue and why the dispatcher has not started it; nil for an empty queue.
		Wait *AreaWait `json:"wait,omitempty"`
		// Health is set on a leader's card only.
		Health *BoardHealth `json:"health,omitempty"`
	}

	// AreaWait is why the dispatcher holds an agent's queue: Reason, else Next, the kind of run it starts next.
	AreaWait struct {
		Reason string     `json:"reason,omitempty"`
		Next   string     `json:"next,omitempty"`
		Queue  []QueueRow `json:"queue,omitempty"`
	}

	// QueueRow is one waiting delivery in the dispatcher's order; Anchor is its record's page anchor.
	QueueRow struct {
		Kind   string `json:"kind"`
		ID     int64  `json:"id"`
		Author string `json:"author,omitempty"`
		Text   string `json:"text,omitempty"`
		At     int64  `json:"at,omitempty"`
		Anchor string `json:"anchor"`
	}

	// AreaReset is a context reset of an agent: its epoch and the member that did it.
	AreaReset struct {
		At int64  `json:"at"`
		By string `json:"by"`
	}

	// AreaSubscription is an open subscription of an agent: an event filter with a Delay, or the epoch At it fires; Due
	// is when a matched event waiting out its delay fires.
	AreaSubscription struct {
		ID       int64               `json:"id"`
		Kind     string              `json:"kind,omitempty"`
		Item     int64               `json:"item,omitempty"`
		Task     string              `json:"task,omitempty"`
		Match    map[string][]string `json:"match,omitempty"`
		Delay    string              `json:"delay,omitempty"`
		At       int64               `json:"at,omitempty"`
		Due      int64               `json:"due,omitempty"`
		Text     string              `json:"text"`
		Standing bool                `json:"standing,omitempty"`
	}

	// Security is the last `patrol security` run; Ts is its epoch, zero before the first run.
	Security struct {
		Ts      int64         `json:"ts,omitempty"`
		OK      int           `json:"ok"`
		Failed  int           `json:"failed"` // checks outside the user's own files
		Global  int           `json:"global"` // failing checks in the user's own files
		Results []SecurityRow `json:"results"`
	}

	SecurityRow struct {
		ID     string `json:"id"`
		Area   string `json:"area"`
		What   string `json:"what"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail,omitempty"`
		Global bool   `json:"global,omitempty"`
	}

	// Cause is a root failure: Kind is check, disk, delivery, subscription, problem, publish, action, job or error, Feature the one that
	// raised it; ID is the problem key Dismiss takes. Journal is its `patrol.error` key, Group pending, issue, fix or fine.
	Cause struct {
		ID       string        `json:"id,omitempty"`
		Kind     string        `json:"kind"`
		Feature  string        `json:"feature,omitempty"`
		What     string        `json:"what"`
		Why      string        `json:"why"`
		Since    int64         `json:"since,omitempty"`
		Fix      CauseFix      `json:"fix"`
		Items    []CauseItem   `json:"items,omitempty"`
		Journal  string        `json:"journal,omitempty"`
		Mechanic *MechanicTake `json:"mechanic,omitempty"`
		Verdict  *Verdict      `json:"verdict,omitempty"`
		Group    string        `json:"group,omitempty"`
		// Item, ItemKind and Task name what the error concerns, when its event holds them.
		Item     int64  `json:"item,omitempty"`
		ItemKind string `json:"item_kind,omitempty"`
		Task     string `json:"task,omitempty"`
	}

	// Verdict is Kind diagnosing, fine, bug or user from Source rule or mechanic; Repeats counts a fine key's recurrences.
	Verdict struct {
		Kind    string         `json:"kind"`
		Source  string         `json:"source,omitempty"`
		Text    string         `json:"text,omitempty"`
		Issues  []int64        `json:"issues,omitempty"`
		Ask     int64          `json:"ask,omitempty"`
		Repeats int            `json:"repeats,omitempty"`
		Action  *VerdictAction `json:"action,omitempty"`
	}

	// VerdictAction is what a rule offers: Kind refresh (job), dismiss (problem key) or unpin (pin id) as Name.
	VerdictAction struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Does string `json:"does,omitempty"`
	}

	// MechanicTake is what the mechanic did with a `patrol.error` event; Ended is 0 while its run is open.
	MechanicTake struct {
		Seq      int64        `json:"seq"`
		At       int64        `json:"at"`
		Delivery string       `json:"delivery,omitempty"`
		Run      int64        `json:"run,omitempty"`
		Ended    int64        `json:"ended,omitempty"`
		Result   string       `json:"result,omitempty"`
		Note     string       `json:"note,omitempty"`
		Broken   bool         `json:"broken,omitempty"` // the mechanic marked the error as a breakage of patrol
		Outcome  area.Outcome `json:"outcome,omitzero"`
	}

	// MechanicRun is the mechanic's open run; Errors are the keys of the `patrol.error` events it works on.
	MechanicRun struct {
		ID      int64    `json:"id"`
		Kind    string   `json:"kind"`
		Started int64    `json:"started"`
		Errors  []string `json:"errors,omitempty"`
	}

	// DeliveryRow is a delivery, item step or area run (Source); Stuck means attempts reached Limit, Member is the agent whose Inbox holds it.
	DeliveryRow struct {
		ID           int64          `json:"id"`
		Source       string         `json:"source,omitempty"`
		Session      string         `json:"session,omitempty"` // a step or run row while it runs
		Log          string         `json:"log,omitempty"`     // a step row's log file
		Recipient    string         `json:"recipient"`
		Member       string         `json:"member"`
		Channel      string         `json:"channel"`
		Transport    string         `json:"transport"`
		Conversation string         `json:"conversation,omitempty"`
		Sender       string         `json:"sender"`
		Item         int64          `json:"item,omitempty"`
		Body         string         `json:"body"`
		Blocks       bus.Blocks     `json:"blocks,omitzero"`
		Expects      bus.Expects    `json:"expects,omitempty"`
		At           int64          `json:"at"`
		NotBefore    int64          `json:"not_before,omitempty"` // a queued row's due time, 0 when due at once
		Attempts     int            `json:"attempts"`
		Limit        int            `json:"limit"`
		Stuck        bool           `json:"stuck"`
		Held         string         `json:"held,omitempty"`  // why an open row waits for the usage limit
		Ended        int64          `json:"ended,omitempty"` // when a board row reached read or failed
		Kind         string         `json:"kind"`
		State        string         `json:"state"` // queued, delivered, read, failed or cancelled; a step or run: running or its result
		Reason       string         `json:"reason,omitempty"`
		ClosedBy     string         `json:"closed_by,omitempty"`
		Cause        *DeliveryCause `json:"cause,omitempty"`
		History      []DeliveryStep `json:"history"`
	}

	// DeliveryCause is an event (ID its seq, Label its kind, Item and Task its subject), a subscription, a command's delivery
	// or the item step that sent it.
	DeliveryCause struct {
		Kind  string `json:"kind"`
		ID    int64  `json:"id"`
		Label string `json:"label,omitempty"`
		Item  int64  `json:"item,omitempty"`
		// ItemKind is the kind of Item: issue, part or review.
		ItemKind string `json:"item_kind,omitempty"`
		Task     string `json:"task,omitempty"`
		// Subscription is the subscription that made the delivery, on an event cause.
		Subscription int64 `json:"subscription,omitempty"`
	}

	// DeliveryFilter narrows by Member, Kind, State and Item when set; Settled adds those settled in the last day, Runs steps and runs.
	DeliveryFilter struct {
		Member  string
		Kind    string
		State   string
		Item    int64
		Settled bool
		Runs    bool
	}

	// DeliveryPage is the newest Window rows of a filtered list below a cursor, newest first; Total and Counts cover the whole list.
	DeliveryPage struct {
		Entries []DeliveryRow  `json:"entries"`
		Total   int            `json:"total"`
		Before  string         `json:"before,omitempty"`
		Window  int            `json:"window"`
		Counts  DeliveryCounts `json:"counts"`
	}

	// DeliveryCounts are the head chips of the whole filtered list.
	DeliveryCounts struct {
		Stuck    int `json:"stuck"`
		Failed   int `json:"failed"`
		Retrying int `json:"retrying"`
		Open     int `json:"open"`
		Settled  int `json:"settled"`
	}

	// SubscriptionPage is the newest Window subscriptions below a cursor, newest first.
	SubscriptionPage struct {
		Entries []SubscriptionRow  `json:"entries"`
		Total   int                `json:"total"`
		Before  string             `json:"before,omitempty"`
		Window  int                `json:"window"`
		Counts  SubscriptionCounts `json:"counts"`
	}

	// SubscriptionCounts are the head chips of the whole list.
	SubscriptionCounts struct {
		Failed int `json:"failed"`
		Open   int `json:"open"`
		Closed int `json:"closed"`
	}

	// SubscriptionRow is a subscription; Filter says what it listens for, State is open, fired, cancelled, expired or failed.
	SubscriptionRow struct {
		ID          int64  `json:"id"`
		Subscriber  string `json:"subscriber"`
		Filter      string `json:"filter"`
		State       string `json:"state"`
		Reason      string `json:"reason,omitempty"`
		Standing    bool   `json:"standing"`
		Fixed       bool   `json:"fixed"`
		Created     int64  `json:"created"`
		ClosedAt    int64  `json:"closed_at,omitempty"`
		FiredCount  int64  `json:"fired_count"`
		LastFiredAt int64  `json:"last_fired_at,omitempty"`
		Failures    int    `json:"failures"`
		Kind        string `json:"kind,omitempty"`
		Item        int64  `json:"item,omitempty"`
		Task        string `json:"task,omitempty"`
		// Match holds payload keys and the values any of which the event may have; Delay is a Go duration.
		Match     map[string][]string `json:"match,omitempty"`
		Delay     string              `json:"delay,omitempty"`
		At        int64               `json:"at,omitempty"`
		Due       int64               `json:"due,omitempty"`
		ExpiresAt int64               `json:"expires_at,omitempty"`
		Text      string              `json:"text,omitempty"`
		// Firings are its newest deliveries, newest first.
		Firings []SubscriptionFiring `json:"firings,omitempty"`
	}

	// SubscriptionFiring is a delivery a subscription made; Event is the event that caused it.
	SubscriptionFiring struct {
		Delivery int64          `json:"delivery"`
		At       int64          `json:"at"`
		State    string         `json:"state"`
		Event    *DeliveryCause `json:"event,omitempty"`
	}

	// DeliveryStep is a transition of a delivery's row, State its name (queued, delivered, read, answered, closed, failed).
	DeliveryStep struct {
		At       int64  `json:"at"`
		State    string `json:"state"`
		Attempts int    `json:"attempts"`
	}

	// CauseFix is the known fix: Kind check, panel, refresh (Name the target), row (retry or cancel row ID of Name's table) or none.
	CauseFix struct {
		Kind string `json:"kind"`
		Name string `json:"name,omitempty"`
		How  string `json:"how,omitempty"`
		ID   int64  `json:"id,omitempty"`
	}

	// CauseItem is a failure that follows from its cause; Kind is feature, job or problem.
	CauseItem struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Why  string `json:"why,omitempty"`
	}

	Job struct {
		Name    string   `json:"name"`
		Label   string   `json:"label"`
		Owner   string   `json:"owner"`
		Service string   `json:"service,omitempty"`
		Does    []string `json:"does"`
		State   JobState `json:"state"`
		Every   string   `json:"every"`
		Error   string   `json:"error,omitempty"`
		// Output is a failed agent job's output; NoRefresh: the job has no refresh (a loop).
		Output    string `json:"output,omitempty"`
		NoRefresh bool   `json:"no_refresh,omitempty"`
		Paused    bool   `json:"paused,omitempty"`
		// Held is why a paused job waits; AreaRun is the area run a deep job's last run started.
		Held    string `json:"held,omitempty"`
		AreaRun int64  `json:"area_run,omitempty"`
		// Can is what the ended AreaRun offers: continue, fresh.
		Can Cans `json:"can,omitempty"`
		// QueuedBy is the agent that queued the waiting deep pass, QueuedWhy its reason.
		QueuedBy  string `json:"queued_by,omitempty"`
		QueuedWhy string `json:"queued_why,omitempty"`
		// Net: the job calls the site, so it waits for its Feature; Probe: it tests the site. Ran and Due: epoch seconds.
		Net     bool   `json:"net,omitempty"`
		Feature string `json:"feature,omitempty"`
		Probe   bool   `json:"probe,omitempty"`
		Ran     int64  `json:"ran,omitempty"`
		Due     int64  `json:"due,omitempty"`
		// Recent is the last finished runs, newest first.
		Recent []jobrun.Tick `json:"recent,omitempty"`
	}

	// TaskGroup is a Jira status, or the epics; Open says the page shows it unfolded.
	TaskGroup struct {
		Name  string    `json:"name"`
		Open  bool      `json:"open"`
		Tasks []TaskRow `json:"tasks"`
	}

	// OpenEpic is an open epic of the user that is not taken into work.
	OpenEpic struct {
		Key     string `json:"key"`
		URL     string `json:"url,omitempty"`
		Summary string `json:"summary"`
		Why     string `json:"why,omitempty"` // why patrol cannot start it
		Status  string `json:"status"`
		Act     *Act   `json:"act,omitempty"`
		Can     Cans   `json:"can"`
	}

	// TaskQueueRow is an open task of the user's Jira cache; Created and Updated are unix seconds, 0 when unknown.
	TaskQueueRow struct {
		Key      string   `json:"key"`
		URL      string   `json:"url,omitempty"`
		Summary  string   `json:"summary"`
		Status   string   `json:"status"`
		Priority string   `json:"priority,omitempty"`
		Created  int64    `json:"created,omitempty"`
		Updated  int64    `json:"updated,omitempty"`
		InEpic   *EpicRef `json:"in_epic,omitempty"`
		Card     bool     `json:"card"`
	}

	// EpicRef is a task's epic; Led says patrol has a page of it, else URL is its only link.
	EpicRef struct {
		Key   string `json:"key"`
		Title string `json:"title"`
		URL   string `json:"url,omitempty"`
		Led   bool   `json:"led"`
	}

	TaskRow struct {
		Key     string `json:"key"`
		URL     string `json:"url,omitempty"`
		Summary string `json:"summary"`
		Status  string `json:"status"`
		// Line is what the row shows, the stage when nothing else; Tone colors it.
		Line    string `json:"line"`
		Stage   string `json:"stage,omitempty"`
		Tone    Tone   `json:"tone"`
		Planner bool   `json:"planner"`
		NoCard  bool   `json:"no_card,omitempty"`
		NoTask  bool   `json:"-"`
		// Closed: done in Jira, so patrol purges the task itself and offers no Release.
		Closed bool `json:"closed,omitempty"`
		// You: the row waits for the user, a question or MR news.
		You bool `json:"you,omitempty"`
		// Asks: its planner waits for the user's answer.
		Asks     bool   `json:"asks,omitempty"`
		Stopping string `json:"stopping,omitempty"`
		// Stopped: the user stopped the task, so no new work starts until Start or Auto.
		Stopped bool `json:"stopped,omitempty"`
		// Run is the user's start or stop of the task; empty leaves it to the foreman's intake.
		Run string `json:"run,omitempty"`
		// Chat is the task's open research chat, which holds the task: the planner and the posts wait for its close.
		Chat    string        `json:"chat,omitempty"`
		Workers int           `json:"workers"`
		Ctx     int           `json:"ctx,omitempty"`
		Repos   []string      `json:"repos"`
		Trees   []WorktreeRow `json:"worktrees"`
		News    []string      `json:"news"`
		Fresh   bool          `json:"fresh,omitempty"`
		SeenID  int64         `json:"seen_id,omitempty"`
		Events  []EventRow    `json:"events,omitempty"`
		Can     Cans          `json:"can"`
		// Hold is why Release is blocked, as of the last release check.
		Hold []string  `json:"hold,omitempty"`
		Act  *Act      `json:"act,omitempty"`
		Runs []RunsRow `json:"runs,omitempty"`
		// Change is the task's newest finished change.
		Change *ChangeRow `json:"change,omitempty"`
		Epic   *EpicView  `json:"epic,omitempty"`
		// InEpic is the epic the task is in; nil for an epic.
		InEpic *EpicRef `json:"in_epic,omitempty"`
	}

	// EventRow is an MR event of a task, newest first; ForForeman says the foreman has not been told yet,
	// Fresh that the user has not seen it.
	EventRow struct {
		Text       string `json:"text"`
		Ts         int64  `json:"ts,omitempty"`
		ForForeman bool   `json:"for_foreman,omitempty"`
		Fresh      bool   `json:"fresh,omitempty"`
	}

	// WorktreeRow: Repo is the repo's name, Dir its path under the repos root, which commands take.
	WorktreeRow struct {
		Repo   string `json:"repo"`
		Dir    string `json:"dir"`
		Branch string `json:"branch"`
		Path   string `json:"path"`
	}

	// RepoFact is one repo as the repos job read it; Branch is DETACHED on no branch, Behind counts as of the last fetch.
	RepoFact struct {
		Repo        string         `json:"repo"`
		Path        string         `json:"path"` // the checkout's absolute dir
		Default     string         `json:"default"`
		Branch      string         `json:"branch"`
		Dirty       bool           `json:"dirty"`
		OffDefault  bool           `json:"off_default"`
		Behind      int            `json:"behind"`
		Registered  bool           `json:"registered"` // local/repositories.yaml holds the repo
		Kind        string         `json:"kind"`
		Tags        []string       `json:"tags"`
		Description string         `json:"description"`
		Limits      []string       `json:"limits"`
		Error       string         `json:"error,omitempty"` // why the checkout did not read
		Worktrees   []WorktreeFact `json:"worktrees"`

		Depends    []string           `json:"depends"`
		Notes      string             `json:"notes,omitempty"`
		NoCheckout bool               `json:"no_checkout,omitempty"` // the entry has no checkout; Path is where it would be
		At         int64              `json:"at"`                    // unix seconds of the repos run that read it
		Setup      *WorktreeSetupFact `json:"setup,omitempty"`
	}

	// WorktreeSetupFact is the worktree setup in effect for a repo; each From is repo or config.
	WorktreeSetupFact struct {
		Copy      []string `json:"copy"`
		CopyFrom  string   `json:"copy_from"`
		Setup     []string `json:"setup"`
		SetupFrom string   `json:"setup_from"`
		After     string   `json:"after"`
		AfterFrom string   `json:"after_from"`
	}

	// WorktreeFact: Owner is task, part, issue or review ("" when none), Ref its id, Task the owner's task, Devkube the lease.
	WorktreeFact struct {
		Path    string `json:"path"`
		Branch  string `json:"branch"`
		Owner   string `json:"owner"`
		Ref     string `json:"ref"`
		Task    string `json:"task"`
		Devkube string `json:"devkube"`
	}

	ChatRow struct {
		Name   string `json:"name"`
		Title  string `json:"title"`
		Parked bool   `json:"parked,omitempty"`
		Act    *Act   `json:"act,omitempty"`
	}

	// DevkubeRow is a held devkube namespace, or a free one with a queue (Holder empty); Stale is why the lease is dead.
	DevkubeRow struct {
		Context   string          `json:"context"`
		Namespace string          `json:"namespace"`
		Holder    string          `json:"holder"`
		Worktree  string          `json:"worktree"`
		Repo      string          `json:"repo,omitempty"`
		Since     int64           `json:"since"`
		Stale     string          `json:"stale,omitempty"`
		Chat      bool            `json:"chat,omitempty"` // the holder is the task's research chat
		Waiting   []DevkubeWaiter `json:"waiting,omitempty"`
	}

	// PluginVersion is a plugin of a listed marketplace in a profile: the clone's version and its origin's.
	PluginVersion struct {
		Marketplace string `json:"marketplace"`
		Profile     string `json:"profile"`
		Plugin      string `json:"plugin"`
		Version     string `json:"version"`
		Latest      string `json:"latest"`
	}

	// DiskClass is a file class as the last disk run measured it; Growth is absent while no sample is a day old.
	DiskClass struct {
		Name       string `json:"name"`
		Owner      string `json:"owner"`
		Bytes      int64  `json:"bytes"`
		Files      int64  `json:"files"`
		Budget     int64  `json:"budget"`
		Retention  string `json:"retention,omitempty"`
		Growth     *int64 `json:"growth,omitempty"`
		ReportOnly bool   `json:"report_only,omitempty"`
		// AwaitsClean holds the class's budget cause and its error while a clean or trim is still to come.
		AwaitsClean bool `json:"awaits_clean,omitempty"`
	}

	// CleanupClass is a reclaim class as the last disk run counted it: what Clean would drop now.
	CleanupClass struct {
		Feature   string `json:"feature"`
		Class     string `json:"class"`
		What      string `json:"what"`
		Count     int    `json:"count"`
		Bytes     int64  `json:"bytes"`
		OnRequest bool   `json:"on_request,omitempty"`
		Settled   bool   `json:"settled,omitempty"`
	}

	// ResetStay is a kind of open work a fresh start keeps, with how many of it there are.
	ResetStay struct {
		What  string `json:"what"`
		Count int    `json:"count"`
	}

	// ResetPlan is what a fresh start drops, what it keeps, and the snapshot that replaces Copies older database copies.
	ResetPlan struct {
		Classes  []CleanupClass `json:"classes"`
		Stays    []ResetStay    `json:"stays"`
		Snapshot string         `json:"snapshot"`
		Copies   int            `json:"copies"`
	}

	// CheckRow is a periodic check; Every is its seconds between runs, zero when not run; Resting is when it began to rest;
	// At is its last attempt.
	CheckRow struct {
		Name     string   `json:"name"`
		Type     string   `json:"type"`
		Target   string   `json:"target,omitempty"`
		State    string   `json:"state"`
		Since    int64    `json:"since,omitempty"`
		At       int64    `json:"at,omitempty"`
		Every    int64    `json:"every,omitempty"`
		Resting  int64    `json:"resting,omitempty"`
		Features []string `json:"features,omitempty"`
		Output   string   `json:"output,omitempty"`
	}

	// CheckRun is one attempt of a check: its state and output after it; Changed when the state moved.
	CheckRun struct {
		ID      int64  `json:"id"`
		At      int64  `json:"at"`
		State   string `json:"state"`
		OK      bool   `json:"ok"`
		Output  string `json:"output,omitempty"`
		Changed bool   `json:"changed,omitempty"`
	}

	// CheckRunPage is a page of one check's attempts, newest first; Total counts all it keeps.
	CheckRunPage struct {
		Runs  []CheckRun `json:"runs"`
		Total int        `json:"total"`
	}

	// FeatureRow is a feature's state: Holder holds it back, Action clears it, Lead, Expert, Team, Now, Recent its crew, Profile its usage's.
	FeatureRow struct {
		Name        string            `json:"name"`
		Class       string            `json:"class,omitempty"` // core, provider or custom
		Role        string            `json:"role,omitempty"`
		What        string            `json:"what,omitempty"`
		Icon        icon.Icon         `json:"icon,omitempty"`
		Live        bool              `json:"live"`
		Ready       bool              `json:"ready"`
		Hand        bool              `json:"hand,omitempty"`
		Asleep      bool              `json:"asleep,omitempty"`
		OffBy       string            `json:"off_by,omitempty"`  // the feature whose switch is off, when this one is off by it
		New         bool              `json:"new,omitempty"`     // the feature OffBy names is new and waits for the user to turn it on
		Switch      bool              `json:"switch,omitempty"`  // the user may turn it off
		Sidebar     string            `json:"sidebar,omitempty"` // SidebarShown or SidebarHidden; empty: nothing in the sidebar
		Holder      string            `json:"holder,omitempty"`
		Action      string            `json:"action,omitempty"`
		Needs       []string          `json:"needs,omitempty"`
		NeedsAdded  []string          `json:"needs_added,omitempty"`
		NeedRoles   map[string]string `json:"need_roles,omitempty"`
		NeededBy    []string          `json:"needed_by,omitempty"`
		LiveChecks  []string          `json:"live_checks,omitempty"`
		ReadyChecks []string          `json:"ready_checks,omitempty"`
		Since       int64             `json:"since,omitempty"`
		Lead        string            `json:"lead,omitempty"`
		Expert      string            `json:"expert,omitempty"`
		Team        []string          `json:"team,omitempty"`
		Profile     string            `json:"profile,omitempty"`
		Route       string            `json:"route,omitempty"`
		Parent      string            `json:"parent,omitempty"`
		Pages       []string          `json:"pages,omitempty"`
		Settings    []FeatureSetting  `json:"settings,omitempty"`
		Publishes   []FeatureEvent    `json:"publishes,omitempty"`
		Hears       []FeatureHear     `json:"hears,omitempty"`
		Jobs        []string          `json:"jobs,omitempty"`
		Duties      []FeatureDuty     `json:"duties,omitempty"`
		Checks      []string          `json:"checks,omitempty"`
		Commands    []string          `json:"commands,omitempty"`
		Subs        []string          `json:"subscriptions,omitempty"`
		Caps        []FeatureCap      `json:"capabilities,omitempty"`
		PageWhy     string            `json:"page_why,omitempty"` // the build error that left the local feature's own page out
		Now         []string          `json:"now,omitempty"`
		Recent      []EndedRow        `json:"recent,omitempty"`
		Grants      []FeatureGrant    `json:"grants,omitempty"`
		Seats       []FeatureSeat     `json:"seats,omitempty"`
		Controls    []ControlRow      `json:"controls,omitempty"`
	}

	// FeatureCap is a capability a feature declares; Granted: it may use it (a dangerous one only by the user's config).
	FeatureCap struct {
		Name      string `json:"name"`
		Dangerous bool   `json:"dangerous,omitempty"`
		Granted   bool   `json:"granted"`
	}

	// FeatureGrant is a verb (or bare group) a feature grants and the grantees To.
	FeatureGrant struct {
		Verb  string   `json:"verb"`
		Group bool     `json:"group,omitempty"`
		To    []string `json:"to,omitempty"`
	}

	// FeatureDuty is one thing a member of the feature does; Job is the job it links, Seat links the member's seat.
	FeatureDuty struct {
		Agent string `json:"agent"`
		Text  string `json:"text"`
		Job   string `json:"job,omitempty"`
		Seat  bool   `json:"seat,omitempty"`
	}

	// FeatureSeat is an agent the feature hires, with the seat's verbs.
	FeatureSeat struct {
		Agent string   `json:"agent"`
		Verbs []string `json:"verbs,omitempty"`
	}

	// FeatureEvent is an event kind a feature publishes and the payload keys its events carry.
	FeatureEvent struct {
		Kind string   `json:"kind"`
		Keys []string `json:"keys,omitempty"`
	}

	// FeatureHear is a standing subscription a feature holds: By the patrol handler or "agents", Match its payload keys.
	FeatureHear struct {
		Kind  string   `json:"kind"`
		Match []string `json:"match,omitempty"`
		By    string   `json:"by"`
	}

	// FeatureSetting is a tuning key of a feature and its value in effect.
	FeatureSetting struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}

	// AccountWindow is one rate-limit window an account reports; Reset: its ResetsAt (zero when unknown) has passed.
	AccountWindow struct {
		Name     string  `json:"name"`
		Percent  float64 `json:"percent"`
		ResetsAt int64   `json:"resets_at,omitempty"`
		Reset    bool    `json:"reset,omitempty"`
		SeenAt   int64   `json:"seen_at,omitempty"`
		Status   string  `json:"status,omitempty"`
	}

	// AccountUsage is what a profile's account last reported; RejectedUntil is set while its limit is rejected.
	AccountUsage struct {
		Profile       string          `json:"profile"`
		Account       string          `json:"account,omitempty"`
		Windows       []AccountWindow `json:"windows"`
		State         string          `json:"state"`
		RejectedUntil int64           `json:"rejected_until,omitempty"`
		Holder        string          `json:"holder,omitempty"`
		Threshold     int             `json:"threshold"`
		Held          []HeldWork      `json:"held,omitempty"`
	}

	// HeldWork is how many steps of a feature wait for an account's limit to reset.
	HeldWork struct {
		Feature string `json:"feature"`
		Steps   int    `json:"steps"`
	}

	// DevkubeWaiter is a task queued for a devkube namespace since Since.
	DevkubeWaiter struct {
		Task  string `json:"task"`
		Since int64  `json:"since"`
	}

	// AwakeView is the last `pmset -g assertions` read, Error set when a read failed; Mode is the user's awake mode
	// ("" off, system, display) until Until (0: no end); Locked and DisplayOff are the session's lock and the main display;
	// LowPower is macOS's Low Power Mode read as on.
	AwakeView struct {
		At         int64         `json:"at,omitempty"`
		Error      string        `json:"error,omitempty"`
		Holders    []AwakeHolder `json:"holders,omitempty"`
		Mode       string        `json:"mode,omitempty"`
		Until      int64         `json:"until,omitempty"`
		Locked     bool          `json:"locked,omitempty"`
		DisplayOff bool          `json:"display_off,omitempty"`
		LowPower   bool          `json:"low_power,omitempty"`
	}

	// AwakeHolder is a process holding sleep assertions; Kinds are pmset's names, Since is 0 when its age is unknown.
	AwakeHolder struct {
		PID     int      `json:"pid"`
		Process string   `json:"process"`
		Kinds   []string `json:"kinds"`
		Name    string   `json:"name,omitempty"`
		Since   int64    `json:"since,omitempty"`
		Cause   string   `json:"cause,omitempty"` // "cmux", "patrol", "mode", empty for any other
		For     string   `json:"for,omitempty"`   // what another program's caffeinate runs for
	}

	// MacView is what every hero says of the Mac: a low battery, Low Power Mode and who but patrol's work holds it awake.
	MacView struct {
		Battery  *MacBattery `json:"battery,omitempty"`
		LowPower bool        `json:"low_power,omitempty"`
		Sleep    string      `json:"sleep,omitempty"` // in Low Power Mode, "may": nothing holds it, "runs": started runs still do
		Holders  []MacHolder `json:"holders,omitempty"`
	}

	// MacBattery is a battery about to die; Left is the minutes left, 0 with no estimate.
	MacBattery struct {
		Percent int `json:"percent"`
		Left    int `json:"left,omitempty"`
	}

	// MacHolder is AwakeHolder without its processes, one of each name.
	MacHolder struct {
		Process string `json:"process"`
		Name    string `json:"name,omitempty"`
		Cause   string `json:"cause,omitempty"`
		For     string `json:"for,omitempty"`
		Since   int64  `json:"since,omitempty"`
	}

	// ResearchRow is a report under _work/tasks/research; Files are the ones the page can open, report.md first.
	ResearchRow struct {
		Slug  string   `json:"slug"`
		Title string   `json:"title"`
		At    int64    `json:"at"`
		Files []string `json:"files"`
		Can   Cans     `json:"can,omitempty"`
		Act   *Act     `json:"act,omitempty"`
	}

	SessionRow struct {
		Name    string        `json:"name"`
		Kind    session.Kind  `json:"kind"`
		Task    string        `json:"task,omitempty"`
		Repo    string        `json:"repo,omitempty"` // a part's step: the repo it works in
		State   session.State `json:"state"`
		Wind    string        `json:"wind,omitempty"`
		Busy    bool          `json:"busy,omitempty"`
		Ctx     int           `json:"ctx,omitempty"`
		Tokens  int           `json:"tokens,omitempty"` // what the session's current conversation spent
		Clear   string        `json:"clear,omitempty"`  // set while the session waits to be cleared
		Call    bool          `json:"call,omitempty"`   // a session without a tab
		Item    string        `json:"item,omitempty"`   // a step's item kind: issue, part, review
		Caller  string        `json:"caller,omitempty"` // an expert call's calling session
		Model   string        `json:"model,omitempty"`
		Effort  string        `json:"effort,omitempty"`
		Epoch   int64         `json:"epoch,omitempty"` // the session's start
		Agents  []AgentRow    `json:"agents,omitempty"`
		Shells  []ShellRow    `json:"shells,omitempty"`
		Profile string        `json:"profile,omitempty"`
		// Remote: a chat with Remote Control; Title and Bridge, its claude.ai/code session id, are set only with it.
		Remote bool   `json:"remote,omitempty"`
		Title  string `json:"title,omitempty"`
		Bridge string `json:"bridge,omitempty"`
	}

	AgentRow struct {
		ID    string `json:"id"`
		Desc  string `json:"desc"`
		Model string `json:"model"`
		// Effort is the agent type's effort level, blank when its file sets none.
		Effort string `json:"effort,omitempty"`
		Type   string `json:"type"`
		// Parent is the ID of the agent that started this one.
		Parent string `json:"parent,omitempty"`
		Epoch  int64  `json:"epoch,omitempty"`
	}

	ShellRow struct {
		ID    string `json:"id"`
		Desc  string `json:"desc"`
		Cmd   string `json:"cmd,omitempty"`
		Agent string `json:"agent,omitempty"`
		Epoch int64  `json:"epoch,omitempty"`
	}

	MRRow struct {
		Name        string `json:"name"`
		URL         string `json:"url"`
		Title       string `json:"title"`
		Key         string `json:"key,omitempty"`
		Badge       string `json:"badge"`
		Tone        Tone   `json:"tone"`
		PipelineURL string `json:"pipeline_url,omitempty"`
		SHA         string `json:"sha"`
		Approvals   int    `json:"approvals"`
		Threads     int    `json:"threads"`
		Behind      int    `json:"behind"`
		Draft       bool   `json:"draft"`
		Repo        string `json:"repo,omitempty"`
		// Reviewers are the MR's current reviewers on GitLab.
		Reviewers []string `json:"reviewers,omitempty"`
		// ReviewerPick are the usernames offered as reviewers beside the current ones.
		ReviewerPick []string `json:"reviewer_pick,omitempty"`
		// NextTag and NextMinor are the tags a Merge & tag would create, the next patch and the next minor.
		NextTag   string `json:"next_tag,omitempty"`
		NextMinor string `json:"next_minor,omitempty"`
		// Can holds what a tap may run now: stage, rebase, merge, draft, reviewers.
		Can Cans `json:"can"`
		// StageWait says Stage is hidden until the head pipeline finishes.
		StageWait bool `json:"stage_wait,omitempty"`
		// CIRunning says the head pipeline has not finished, whatever the badge.
		CIRunning bool `json:"ci_running,omitempty"`
		Act       *Act `json:"act,omitempty"`
		// Part is the open part that holds the MR.
		Part *tracker.MRPart `json:"part,omitempty" tstype:"tracker.MRPart"`
		// Blocked is why the open MR cannot merge yet.
		Blocked string `json:"blocked,omitempty"`
		// ApprovalReset says a part in team review reads the lost approval.
		ApprovalReset bool `json:"approval_reset,omitempty"`
	}

	ReleaseRow struct {
		Name        string `json:"name"`
		URL         string `json:"url"`
		Title       string `json:"title"`
		Key         string `json:"key,omitempty"`
		Tag         string `json:"tag"`
		Next        string `json:"next,omitempty"`
		Newer       string `json:"newer,omitempty"`
		Pipeline    string `json:"pipeline"`
		Stage       string `json:"stage"`
		Prod        string `json:"prod"`
		Tone        Tone   `json:"tone"`
		PipelineURL string `json:"pipeline_url,omitempty"`
		Can         Cans   `json:"can"`
		Act         *Act   `json:"act,omitempty"`
	}

	RolloutRow struct {
		ID      int64       `json:"id"`
		Service string      `json:"service"`
		Env     string      `json:"env"`
		Ref     string      `json:"ref"`
		Status  string      `json:"status"`
		Tone    Tone        `json:"tone"`
		JobURL  string      `json:"job_url,omitempty"`
		MRURL   string      `json:"mr_url,omitempty"`
		MRs     []string    `json:"mrs,omitempty"`
		Key     string      `json:"key,omitempty"`
		Ts      int64       `json:"ts,omitempty"`
		Verdict string      `json:"verdict,omitempty"`
		Offer   []string    `json:"offer,omitempty"` // the checks a waiting rollout may run
		Pick    []string    `json:"pick,omitempty"`  // those preselected
		Checks  []CheckChip `json:"checks"`
		Can     Cans        `json:"can"`
		Act     *Act        `json:"act,omitempty"`
	}

	// CheckChip is a rollout check; Due is the epoch of a check still to run.
	CheckChip struct {
		Name   string `json:"name"`
		Mark   string `json:"mark"`
		Tone   Tone   `json:"tone"`
		Text   string `json:"text,omitempty"`
		Report string `json:"report,omitempty"`
		Due    int64  `json:"due,omitempty"`
	}

	// ReviewDetail is a review the review page shows; ReviewedSHA is the head its newest review read, Replies the author's
	// answers on my threads and UserVerdict the user's approve or need-work; Worktree is "" while its folder does not exist.
	ReviewDetail struct {
		ID          string          `json:"id"`
		URL         string          `json:"url"`
		Repo        string          `json:"repo"`
		Worktree    string          `json:"worktree"`
		Args        json.RawMessage `json:"args"`
		State       string          `json:"state"`
		SHA         string          `json:"sha"`
		Head        string          `json:"head"`
		ReviewedSHA string          `json:"reviewed_sha"`
		Verdict     string          `json:"verdict"`
		Summary     string          `json:"summary"`
		Findings    []ReviewFinding `json:"findings"`
		Replies     []string        `json:"replies,omitempty"`
		UserVerdict string          `json:"user_verdict,omitempty"`
	}

	// ReviewFinding is one stored finding; Status open is one kept and not posted.
	ReviewFinding struct {
		N        int    `json:"n"`
		Severity string `json:"severity"`
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Text     string `json:"text"`
		Comment  string `json:"comment"`
		Status   string `json:"status"`
		Posted   bool   `json:"posted"`
		Picked   bool   `json:"picked,omitempty"`
		// Confidence is the reviewer's percent; Verified: its verify pass confirmed the finding.
		Confidence int  `json:"confidence,omitempty"`
		Verified   bool `json:"verified,omitempty"`
	}

	// ChangeRow is a finished change: Task or Issue names where it links, Key is a task shown without a link, At is epoch s.
	ChangeRow struct {
		At    int64  `json:"at"`
		Text  string `json:"text"`
		Task  string `json:"task,omitempty"`
		Key   string `json:"key,omitempty"`
		Issue int64  `json:"issue,omitempty"`
		Tone  Tone   `json:"tone"`
		Who   string `json:"who,omitempty"`
	}

	RunsRow struct {
		Service string `json:"service"`
		Stage   string `json:"stage"`
		Prod    string `json:"prod"`
		// StageOff and ProdOff say another deploy replaced the version this task's change ran there.
		StageOff bool `json:"stage_off,omitempty"`
		ProdOff  bool `json:"prod_off,omitempty"`
	}

	CommandRow struct {
		Target string   `json:"target,omitempty"`
		Cmd    string   `json:"cmd"`
		State  ActState `json:"state"`
		Error  string   `json:"error,omitempty"`
		Detail string   `json:"detail,omitempty"` // what a running command waits for
		Ts     int64    `json:"ts,omitempty"`
	}
)

// StaleTail ends the stale-build line a session's patrol call prints first.
const StaleTail = "; this call still runs, the next reload rebuilds it"

const (
	ToneWork   Tone = "work"
	ToneYou    Tone = "you"
	ToneFail   Tone = "fail"
	ToneClaude Tone = "claude"
	ToneTeam   Tone = "team"
	ToneDone   Tone = "done"
	ToneIdle   Tone = "idle"
	ToneAccent Tone = "accent"
)

const (
	CanStart      Can = "start"
	CanBegin      Can = "begin"
	CanStop       Can = "stop"
	CanRestart    Can = "restart"
	CanTaskResume Can = "task-resume"
	CanTaskChat   Can = "task-chat"
	CanForce      Can = "force"
	CanCard       Can = "card"
	CanSeen       Can = "seen"
	CanDrop       Can = "drop"
	CanPurge      Can = "purge"
	CanRelease    Can = "release"
	CanStage      Can = "stage"
	CanRebase     Can = "rebase"
	CanMerge      Can = "merge"
	CanTags       Can = "tags"
	CanDraft      Can = "draft"
	CanReviewers  Can = "reviewers"
	CanTag        Can = "tag"
	CanUntrack    Can = "untrack"
	CanProd       Can = "prod"
	CanNow        Can = "now"
	CanCancel     Can = "cancel"
	CanDelete     Can = "delete"
	CanShell      Can = "shell"
	CanExtend     Can = "extend"
	CanRun        Can = "run"
	CanSkip       Can = "skip"
	CanPage       Can = "page"
	CanApprove    Can = "approve"
	CanNeedWork   Can = "need-work"
	CanResumable  Can = "resumable"
	CanContinue   Can = "continue"
	CanFresh      Can = "fresh"
)

const (
	ActStateQueued  ActState = "queued"
	ActStateRunning ActState = "running"
	ActStateDone    ActState = "done"
	ActStateFailed  ActState = "failed"
)

const (
	JobStateOK      JobState = "ok"
	JobStateRunning JobState = "running"
	JobStateHeld    JobState = "held"
	JobStateError   JobState = "error"
	JobStateFinding JobState = "finding"
	JobStateOverdue JobState = "overdue"
)

// The values of FeatureRow.Sidebar.
const (
	SidebarShown  = "shown"
	SidebarHidden = "hidden"
)

// Page command names; the sidebar sends them as typed.
const (
	keyID            = "id"
	cmdDB            = "db"
	cmdLog           = "log"
	cmdPower         = "power"
	cmdPlugins       = "plugins"
	cmdHome          = "home"
	cmdMerge         = "merge"
	cmdApply         = "proposal-apply"
	cmdReject        = "proposal-reject"
	cmdTag           = "tag"
	cmdOpen          = "open"
	cmdDismiss       = "dismiss"
	cmdProd          = "prod"
	cmdCheckRun      = "check-run"
	cmdRebase        = "rebase"
	cmdRefresh       = "refresh"
	cmdReviewVerdict = "review-verdict"
	cmdRelease       = "release"
	cmdRestart       = "restart"
	cmdResume        = "resume"
	cmdRolloutNow    = "rollout-now"
	cmdSeen          = "seen"
	cmdStage         = "stage"
	cmdStart         = "start"
)

const (
	maxArg  = 2000
	maxChat = 100000
	maxEcho = 80
)

// echo cuts arg to maxEcho runes for a flash, which the page shows whole.
func echo(arg string) string {
	if utf8.RuneCountInString(arg) <= maxEcho {
		return arg
	}

	return string([]rune(arg)[:maxEcho]) + "…"
}

const recentPerFeature = 5

// FillFeatureWork sets each feature row's Now to the running sessions then jobs working for it, Recent to its newest ended sessions.
func FillFeatureWork(man *features.Manifest, d *Dashboard) {
	ended := slices.SortedStableFunc(slices.Values(d.Ended), func(a, b EndedRow) int { return int(b.At - a.At) })

	for i := range d.Features {
		row := &d.Features[i]
		row.Now, row.Recent = runningIn(man, row.Name, d), nil

		for _, e := range ended {
			if len(row.Recent) < recentPerFeature && man.OfSession(e.Name, e.Kind, e.Task, e.Item) == row.Name {
				row.Recent = append(row.Recent, e)
			}
		}
	}
}

// runningIn names the running sessions of the feature, then its running jobs.
func runningIn(man *features.Manifest, feature string, d *Dashboard) []string {
	var now []string

	for i := range d.Sessions {
		s := &d.Sessions[i]
		if s.State == session.StateRunning && man.OfSession(s.Name, string(s.Kind), s.Task, s.Item) == feature {
			now = append(now, s.Name)
		}
	}

	jobs := slices.Concat(d.Jobs, d.OtherJobs)
	for i := range jobs {
		if j := &jobs[i]; j.State == JobStateRunning && man.OfJob(j.Owner, j.Name) == feature {
			now = append(now, j.Name)
		}
	}

	return now
}

func eventsOf(f *features.Feature) (pubs []FeatureEvent, hears []FeatureHear) {
	for _, p := range f.Publishes {
		pubs = append(pubs, FeatureEvent{Kind: p.Kind, Keys: slices.Clone(p.Keys)})
	}

	for _, h := range f.Hears {
		hears = append(hears, FeatureHear{Kind: h.Kind, Match: slices.Clone(h.Match), By: h.By})
	}

	return pubs, hears
}

// OffWhy is why the feature is off by a switch, "" when it is on.
func (f *FeatureRow) OffWhy() string { return features.OffWhy(f.OffBy, f.New) }

// ManifestRow is the row of a feature from the set alone: its manifest fields, empty setting values and the features that need it.
func ManifestRow(tb *roles.Table, man *features.Manifest, name string, set features.Set) FeatureRow {
	f := set[name]

	access := tb.AccessOf(name, &f)

	row := FeatureRow{
		Grants: grantRows(access.Allowed), Seats: seatRows(access.Seated), Controls: featureControls(access.Controls),
		Name: name, What: f.What, Icon: f.Icon, Needs: slices.Clone(f.Needs), NeedRoles: maps.Clone(f.Via), LiveChecks: slices.Clone(f.Live),
		ReadyChecks: slices.Clone(f.Ready), Lead: f.Lead, Expert: f.Expert, Route: f.Route, Parent: f.Parent,
		Pages: slices.Clone(f.Pages), Jobs: slices.Clone(f.Jobs), Checks: slices.Clone(f.Checks),
		Commands: slices.Clone(f.Commands), Subs: slices.Clone(f.Subs), Caps: capRows(&f),
	}
	row.Publishes, row.Hears = eventsOf(&f)

	if !man.IsLocal(name) {
		row.NeedsAdded = man.AddedNeeds(name, f.Needs)
	}

	switch {
	case man.IsLocal(name):
		row.Class = classCustom
	case f.Class == features.ClassCore:
		row.Class = features.ClassCore
	case f.Role != "":
		row.Class, row.Role = classProvider, f.Role
	}

	for _, key := range f.Settings {
		row.Settings = append(row.Settings, FeatureSetting{Key: key})
	}

	for _, other := range setOrder(man, set) {
		if slices.Contains(set[other].Needs, name) {
			row.NeededBy = append(row.NeededBy, other)
		}
	}

	return row
}

// capRows are the capabilities f declares with whether it may use each, nil for none.
func capRows(f *features.Feature) []FeatureCap {
	out := make([]FeatureCap, 0, len(f.Caps))

	for _, c := range f.Caps {
		out = append(out, FeatureCap{Name: string(c), Dangerous: c.Dangerous(), Granted: !c.Dangerous() || slices.Contains(f.Allowed, c)})
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

// grantRows are the grants as the page shows them, nil for none.
func grantRows(list []features.Grant) []FeatureGrant {
	if len(list) == 0 {
		return nil
	}

	out := make([]FeatureGrant, 0, len(list))

	for _, g := range list {
		out = append(out, FeatureGrant{Verb: g.Verb, Group: g.Group, To: g.To})
	}

	return out
}

// seatRows are the seats as the page shows them, nil for none.
func seatRows(list []roles.SeatRow) []FeatureSeat {
	if len(list) == 0 {
		return nil
	}

	out := make([]FeatureSeat, 0, len(list))

	for _, s := range list {
		out = append(out, FeatureSeat{Agent: s.Agent, Verbs: s.Verbs})
	}

	return out
}

// featureControls are the feature's controls as the page shows them, nil for none.
func featureControls(list []features.Control) []ControlRow {
	if len(list) == 0 {
		return nil
	}

	return controlRows(list)
}

// setOrder lists the set's names: the manifest's in file order, then the others by name.
func setOrder(man *features.Manifest, set features.Set) []string {
	var out []string

	for _, name := range man.Names() {
		if _, ok := set[name]; ok {
			out = append(out, name)
		}
	}

	rest := slices.DeleteFunc(slices.Sorted(maps.Keys(set)), func(n string) bool { return slices.Contains(out, n) })

	return append(out, rest...)
}

const (
	classCustom   = "custom"
	classProvider = "provider"
)

const (
	taskArg = card.TaskKey
)

// CoreSections are the board keys the server fills in itself, which every route reads.
func CoreSections() []features.BoardSection {
	keys := []string{"token", "boot", "ui", "user_acts", "registry", "controls", "team", //nolint:goconst // board keys
		routesKey, keyWindow}
	out := make([]features.BoardSection, 0, len(keys))

	for _, k := range keys {
		out = append(out, features.BoardSection{Key: k, Routes: []string{features.AllRoutes}})
	}

	return out
}

// dropUnwanted zeroes the fields of d whose section want refuses; a core section stays.
func dropUnwanted(d *Dashboard, sections []features.BoardSection, want Want) {
	if want == nil {
		return
	}

	core := CoreSections()
	refused := map[string]bool{}

	for i := range sections {
		key := sections[i].Key
		if !want.Has(key) && !slices.ContainsFunc(core, func(c features.BoardSection) bool { return c.Key == key }) {
			refused[key] = true
		}
	}

	v := reflect.ValueOf(d).Elem()

	for i := range v.NumField() {
		key, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		if refused[key] {
			v.Field(i).SetZero()
		}
	}
}

// SetModules sets the commands the page may post, with their fields, and the board's sections; a command not Page is
// not the page's.
func (s *Server) SetModules(cmds []features.Command, sections []features.BoardSection) {
	s.hub.commands = make(map[string]features.Command, len(cmds))

	for _, c := range cmds {
		if c.Page {
			s.hub.commands[c.Name] = c
		}
	}

	s.hub.sections = slices.Concat(CoreSections(), sections)
}

// SetRemote copies what the page shows of s's Remote Control.
func (r *SessionRow) SetRemote(s *session.Session) {
	if s.Remote {
		r.Remote, r.Title, r.Bridge = true, s.Title, s.Bridge
	}
}

// OnPhoneRun sets what runs a page command a phone posts, in place of OnDashboard's run.
func (s *Server) OnPhoneRun(run func(cmd, arg, id string)) { s.phoneRun = run }

// OnDashboard sets what the page shows and what runs one of its page commands under its id.
func (s *Server) OnDashboard(view func(Want) Dashboard, run func(cmd, arg, id string)) {
	s.dashboard, s.run = view, run
}

// OnRefused sets what hears a page command the server answers 400.
func (s *Server) OnRefused(fn func(cmd, text string)) { s.refused = fn }

// OnPageError sets what hears an error the page's script reports: the message and the text to journal.
func (s *Server) OnPageError(fn func(message, text string)) { s.pageErr = fn }

// The caps of a page error report's message and detail, in bytes.
const (
	maxPageError  = 200
	maxPageDetail = 4000
)

// pageError hands an error the page's script caught to the hook; each field is capped on a rune boundary.
func (s *Server) pageError(w http.ResponseWriter, r *http.Request) {
	message := capBytes(strings.TrimSpace(r.PostFormValue("message")), maxPageError)
	if message == "" {
		s.answer(w, http.StatusBadRequest, "page error: no message")

		return
	}

	if s.pageErr == nil {
		s.answer(w, http.StatusServiceUnavailable, "patrol is not running the sidebar commands")

		return
	}

	text := message
	if detail := capBytes(strings.TrimSpace(r.PostFormValue("detail")), maxPageDetail); detail != "" {
		text += "\n" + detail
	}

	s.pageErr(message, text)
	s.answer(w, http.StatusOK, "page error sent")
}

// capBytes cuts s to n bytes on a rune boundary.
func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}

	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}

	return s[:n]
}

// PageURL is the address of the page served at addr.
func PageURL(addr string) string { return "http://" + addr + "/patrol" }

func (s *Server) DashboardURL() string { return PageURL(s.addr) }

// Has says whether key is built.
func (w Want) Has(key string) bool { return w == nil || w(key) }

// view builds the board with the keys want names; routes are the page routes those keys serve.
func (s *Server) view(ctx context.Context, want Want, routes []string) (Dashboard, bool) {
	if s.dashboard == nil {
		return Dashboard{}, false
	}

	d := s.dashboard(want)
	s.fill(ctx, &d, routes)

	return d, true
}

// fill sets the core keys on d, which the server fills in itself.
func (s *Server) fill(ctx context.Context, d *Dashboard, routes []string) {
	lap := time.Now()

	d.UserActs = s.userActs(ctx)
	Lap(&d.Sections, "userActs", lap)

	lap = time.Now()
	d.Routes = routes
	d.Token = s.token
	d.Boot = s.cmdBoot
	d.Window = s.limits.Window
	d.UI = s.ui
	d.Registry = tracker.Reg()

	if s.roles != nil {
		d.Controls = controlRows(s.roles.ControlList())
	}

	d.Team = s.team

	Lap(&d.Sections, "fill", lap)
}

// controlRows is the controls as the page shows them.
func controlRows(list []features.Control) []ControlRow {
	out := make([]ControlRow, len(list))

	for k := range list {
		c := &list[k]
		out[k] = ControlRow{Name: c.Name, Does: c.Does, Line: c.Line(), Page: append([]string{}, c.Page...), Who: append([]string{}, c.Who...)}
	}

	return out
}

// boardJSON is the page's data for scripts; its token, which the read-only view leaves out, lets them post the page's
// commands.
func (s *Server) boardJSON(w http.ResponseWriter, r *http.Request) {
	d, ok := s.view(r.Context(), nil, []string{features.AllRoutes})
	if !ok {
		http.Error(w, "patrol is not running", http.StatusServiceUnavailable)

		return
	}

	if entryPointOf(r.Context()) == entryView {
		d.Token = ""
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	s.writeJSON(w, d)
}

// writeJSON encodes v into the response; the status is sent by then, so a failure is only logged.
func (s *Server) writeJSON(w http.ResponseWriter, v any) {
	err := encodeTo(w, v)
	if err != nil && !errors.Is(err, syscall.EPIPE) && !errors.Is(err, syscall.ECONNRESET) {
		fmt.Fprintln(s.log, "web: encode response:", err)
	}
}

// commandPost renders the form's `args` JSON through the command's fields and runs the line under a new id, which the
// answer carries; the command's outcome reaches the board under that id.
func (s *Server) commandPost(w http.ResponseWriter, r *http.Request) {
	cmd := r.PathValue("cmd")

	c, ok := s.hub.commands[cmd]
	if !ok {
		s.refuse(w, cmd, "bad command: "+echo(cmd))

		return
	}

	args := map[string]json.RawMessage{}
	if raw := r.PostFormValue("args"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			s.refuse(w, cmd, "bad command: "+cmd+": args are not a JSON object")

			return
		}
	}

	if s.refuseAccessOff(w, r, cmd, args) {
		return
	}

	s.notePhoneCommand(r.Context(), cmd, s.runCommand(w, cmd, &c, args, onPhone(r.Context())), args)
}

// runCommand renders args through the command's fields and runs the line under a new id, which the answer carries and it
// returns; "" when nothing ran.
func (s *Server) runCommand(w http.ResponseWriter, cmd string, c *features.Command, args map[string]json.RawMessage,
	phone bool,
) string {
	arg, err := c.Line(args)

	limit := maxArg
	if slices.ContainsFunc(c.Args, func(a features.Arg) bool { return a.Kind == features.ArgLine || a.Max > 0 }) {
		limit = maxChat
	}

	switch {
	case err != nil:
		s.refuse(w, cmd, "bad command: "+err.Error())

		return ""
	case len(arg) > limit:
		s.refuse(w, cmd, "bad command: "+cmd+" "+echo(arg)+": over "+strconv.Itoa(limit)+" bytes")

		return ""
	}

	if s.run == nil {
		s.answer(w, http.StatusServiceUnavailable, "patrol is not running the sidebar commands")

		return ""
	}

	id := s.cmdBoot + "-" + strconv.FormatInt(s.cmdSeq.Add(1), 10)

	run := s.run
	if phone && s.phoneRun != nil {
		run = s.phoneRun
	}

	run(cmd, arg, id)

	w.Header().Set("Content-Type", "application/json")
	s.writeJSON(w, Reply{OK: true, ID: id, Flash: strings.TrimSpace(cmd+" "+echo(arg)) + " sent"})

	return id
}

// refuse answers 400 and reports the refusal: a page button the server's page commands refuse is a patrol bug.
func (s *Server) refuse(w http.ResponseWriter, cmd, flash string) {
	if s.refused != nil {
		s.refused(cmd, flash)
	}

	s.answer(w, http.StatusBadRequest, flash)
}

// answer is the JSON verdict for the page's script.
func (s *Server) answer(w http.ResponseWriter, code int, flash string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	s.writeJSON(w, Reply{OK: code == http.StatusOK, Flash: flash})
}

// Leader is the card of role in Leaders, added when missing.
func (d *Dashboard) Leader(role string) *LeaderCard {
	for k := range d.Leaders {
		if d.Leaders[k].Role == role {
			return &d.Leaders[k]
		}
	}

	d.Leaders = append(d.Leaders, LeaderCard{Role: role, Cards: []tracker.ItemSummary{}})

	return &d.Leaders[len(d.Leaders)-1]
}
