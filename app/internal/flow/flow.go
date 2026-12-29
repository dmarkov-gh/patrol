// Package flow decides an item's next move from its typed state; it does no IO, so every path is a table test.
package flow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ReviewSessions is what the review flow needs of patrol's sessions.
type ReviewSessions interface {
	Get(ctx context.Context, name string) (*session.Session, error)
	Models() *session.Models
	FolderProfile(path string) string
	Transcript(s *session.Session) string
	OpenReviewChat(ctx context.Context, id int64, cwd, claudeID, profile, prompt string, mdl session.Model) error
}

// Decision kinds.
const (
	Launch  = "launch" // run Step as Role at Tier
	AskUser = "ask"    // ask the user Ask
	Land    = "land"   // land the worktree as it stands
	Ship    = "ship"   // squash and push the part's branch
	Post    = "post"   // push the part's fixes and post the drafted replies
	Make    = "make"   // run the make_after_review targets on the part's worktree
	Await   = "await"  // open Step for the MR or rollout event that ends it
	Done    = "done"   // settle the part done
	Drop    = "drop"   // close as wontfix
	Leader  = "leader" // the kind's leader handles Reason
	Hold    = "hold"   // a step runs or the user has not answered
	Accept  = "accept" // take the issue as it stands: review and design are no longer required
	Wait    = "wait"   // the item waits for the user's action Reason
)

// Ask kinds: what an ask settles, told by the step it follows.
const (
	AskMockup  = "mockup"
	AskFinal   = "final"
	AskWontfix = "wontfix"
	AskGroom   = "groom"
	AskShip    = "ship"
	AskThreads = "threads"
	AskDone    = "done"
	AskCI      = "ci"
	AskBlocked = "blocked"
	AskTriage  = "triage"
	AskCap     = "cap"
	// AskPull asks to take a reviewed pull request, AskPullStuck what to do with one that cannot go on.
	AskPull      = "pull"
	AskPullStuck = "pull-stuck"
)

const (
	// ReasonDispute is the amend that puts a check's standing blockers to the lead.
	ReasonDispute = "dispute"
	// KeptCard ends the steward's reason when the lead's dispute amend kept the card.
	KeptCard = "the lead kept the card"
	// ReasonMainRed holds an issue whose checks fail only as main does, until main moves.
	ReasonMainRed = "main is red"
	// ReasonProposals is a part whose code round left proposed files open; it goes on once none is open.
	ReasonProposals = tracker.RefProposals
	// ReasonAwaitsBuild holds a landed breakage until patrol runs its commit.
	ReasonAwaitsBuild = "waits for a reload that runs its landed commit"
	// ReasonBuildFailed starts the steward's reason for a breakage whose reload failed; the error follows.
	ReasonBuildFailed = "the reload after its land failed: "
	// ReasonThreadsLeft starts the leader's work on the unsorted threads of a team review.
	ReasonThreadsLeft = "the team review left threads"
	// ReasonThreadsAnswered marks the message that relays the user's answer to the leader.
	ReasonThreadsAnswered = "the user answered the question threads"
	// ReasonSortReworked starts the leader's reason for the user's Rework of the thread sort; the user's text follows.
	ReasonSortReworked = "the user reworked the thread sort: "
	// ReasonReplayRuns holds an issue until the gate replay of its tree is stored.
	ReasonReplayRuns = "waits for the gate replay of its tree"
	// ReasonConfigRuns holds an issue until its worktree's build has judged config.yml as it is now.
	ReasonConfigRuns = "waits for its build to check config.yml"

	reasonWaiting = "waiting for the user"
	reasonRuns    = "a step runs"
	reasonComment = "user comment"
	reasonDropped = "the user dropped it"
)

// Resolution is a resolved conflict: the set-aside lane's change hash, and the conflicted files plus those the worktree
// now patches differently; both empty when the conflicted files are unknown.
type Resolution struct {
	Tree  string
	Files []string
}

// Input is everything the decision reads.
type Input struct {
	LandCover

	Item         tracker.Item
	Steps        []tracker.Step // the current attempt, oldest first
	Past         []tracker.Step // the ended review and design steps of earlier attempts
	Accepted     *tracker.Accepted
	Groom        *tracker.Step // the newest groomed step of any attempt; its asks go first, its start is when the card was last read
	RetryStep    string        // the step the steward or the user last asked to rerun
	RetriedAfter int64         // the newest step when they asked
	RetrySeq     int64         // the feed seq of that request
	Asks         []tracker.Ask
	StepAsks     []tracker.StepAsk // an issue's open asks to the user, each bound to a step
	Unanswered   []tracker.Comment
	Changed      []string // the worktree's files against main
	Stops        []string // changed files that are links or alter what stops tests
	StartsOn     []string // the new features the change adds that start on, or why they are not known
	Tree         string   // the worktree's tree as it stands
	Base         string   // the main commit an issue's worktree sits on; empty for a part
	SameReview   int64    // the newest review step whose snapshot, moved onto Base, is the tree with the same local/ edits; 0: none
	Conflict     []string // the worktree's files still holding a conflict with main
	Behind       bool     // main is not an ancestor of an issue's worktree HEAD
	Resolved     *Resolution
	Patches      map[string]FilePatch // every changed file by its path; nil when the diff was not read
	LandReload   bool                 // the newest answered Land had the reload toggle on
	LevelReload  bool                 // the issue's confirm level reloads patrol right after its land
	CardAt       int64                // when the newest groom was stored
	PlanAt       int64                // when the newest plan was stored
	WorkAt       int64                // when the newest groom version that added or changed a fix or done_when entry was stored
	Comments     []tracker.Comment
	Plain        []string          // the files outside git the land writes
	PlainSums    map[string]string // what each proposed file outside git holds, a config.yml not in Plain included
	Threads      *tracker.Threads  // a part's newest threads doc
	ThreadsAt    int64             // when it was stored
	// ResolvedThreads are the ids of the doc's threads settled on the MR, read only once a Post follows the thread round.
	ResolvedThreads []string
	// ThreadsUnread says the question threads' state on the MR is not read yet.
	ThreadsUnread bool
	Limits        Limits      // zero: DefaultLimits
	Bare          bool        // a part with no spec; the zero value means it has one
	Pick          []string    // the names the user must pick one from before a ship
	Proposals     int         // a part's proposals the user has neither applied nor rejected
	Moved         []MovedFile // an issue's waiting proposals of files outside git whose live file changed since
	RejectedAt    int64       // when the user last rejected one of a part's proposals
	AppliedAt     int64       // when a part's proposal was last applied and committed; 0 during a stopped rebase

	ChecksRetriedAfter int64 // the newest step when a leader's checks retry carried text; 0 for none
	AcceptRetrySeq     int64 // the feed seq of the newest retry not made by patrol, the only one that voids an accept
	OthersRetriedAfter int64 // the newest step when that retry was asked for; 0 for none
	UserRetriedAfter   int64 // the newest step when the user last asked to rerun code or review; 0 for none

	AcceptedNotes []contract.Finding // the findings the user accepted at a Ship or Land ask

	AwaitsBuild bool   // a landed breakage whose commit the running patrol lacks
	BuildFailed string // the error of the reload after the land, which no later retry has answered

	GateReplay *tracker.GateReplay // the gate replay of Tree; nil when there is none yet
	DeputyVoid bool                // the rules or the user's level no longer allow the newest answer, the deputy's Land

	ConfigPending bool // the build of Tree has not judged config.yml as it is now, so whether Plain holds it is unknown
	ConfigCard    bool // that build accepts it: the proposed config.yml stays a card for the user after the land

	Pull *tracker.Pull // the pull request the issue lands; nil for none

	PageFailed bool // the design step's preview failed to build or start at this tree

	Gates Gates // the runner's facts about Next's move, which only Decide reads

	grooms   []tracker.Step // the lead's steps withoutCard took out
	accepted bool           // an accept stands: the issue goes on as it stands, to the Land question
}

// AskSpec is a question for the user; the text is written from it, the options are fixed.
type AskSpec struct {
	Kind    string           `json:"kind"`
	Step    int64            `json:"step"`
	Options []tracker.Option `json:"options"`
	Shots   bool             `json:"shots"` // before/after or mockup shots go with it
	Reasons []Reason         `json:"reasons,omitempty"`
}

// Decision is the next move.
type Decision struct {
	Kind   string             `json:"kind"`
	Step   string             `json:"step,omitempty"`
	Role   string             `json:"role,omitempty"`
	Tier   tracker.Tier       `json:"tier,omitzero"` // zero fields take the agent's configured ones
	Ask    *AskSpec           `json:"ask,omitempty"`
	Reason string             `json:"reason,omitempty"`
	Notes  []contract.Finding `json:"notes,omitempty"` // shoulds and nits that ride along, never a round
	// Dispute is the blockers a dispute amend puts to the lead.
	Dispute []contract.Finding `json:"dispute,omitempty"`
	// Refresh moves the worktree onto main before the step: a rerun should see main's fixes.
	Refresh bool `json:"refresh,omitempty"`
	Queued  bool `json:"queued,omitempty"` // checks only the land ticket holder runs
	// Narrow is the files a review launch is limited to: conflict resolutions changed only these.
	Narrow []string `json:"narrow,omitempty"`
	// Chain is how many resolutions Narrow spans.
	Chain int `json:"chain,omitempty"`
	// Delta is the newest earlier review round with a verdict a review launch reads; with Whole empty it limits the
	// review to the change since that round.
	Delta *Delta `json:"delta,omitempty"`
	// Reload is a Land that reloads patrol right after it: the user answered Land with the reload toggle on.
	Reload bool `json:"reload,omitempty"`
	// UserAsk marks a Hold on an open before:* ask of the user, not an agent's check.
	UserAsk bool `json:"user_ask,omitempty"`
	// Bind is the bind of the ask or check a Hold waits on.
	Bind string `json:"bind,omitempty"`
	// Moved is the proposed files outside git that changed since, which a code launch in place of a review proposes again.
	Moved []MovedFile `json:"moved,omitempty"`
	// PastApproval is a review's Post the user let go out beside their own approval of the head.
	PastApproval bool `json:"past_approval,omitempty"`
	// Quick is a checks launch that runs only the quick set before review.
	Quick bool `json:"quick,omitempty"`
}

// MovedFile is a waiting proposal of a file outside git whose live file changed since it was proposed.
type MovedFile struct {
	Proposal int64
	Shown    string
}

// MovedNote is the patrol comment that says the file of the proposal moved; it starts with a prefix naming the proposal.
func MovedNote(m MovedFile) string {
	return movedPrefix(m.Proposal) + m.Shown + " changed since it was proposed: propose it again from the live file, " +
		"or withdraw the proposal."
}

func movedPrefix(id int64) string { return fmt.Sprintf("Proposal %d: ", id) }

// Cause names why the whole change is reviewed again.
type Cause string

// The causes; a conflict or a missing base also starts a new conversation.
const (
	CauseConflict Cause = "conflict"
	CauseNoBase   Cause = "no_base"
	CauseCard     Cause = "card"
	CauseAnswer   Cause = "answer"
)

// Delta is the newest earlier review round with a verdict: Base its main commit, Whole why all is reviewed again,
// CardSince its start when the card changed after it, Back why the change went back to code.
type Delta struct {
	Step     int64              `json:"step"`
	Round    int                `json:"round,omitempty"`
	Base     string             `json:"base,omitempty"`
	Findings []contract.Finding `json:"findings"`
	Routed   []contract.Finding `json:"routed,omitempty"` // of every earlier round, not to check or raise again
	Removed  []string           `json:"removed,omitempty"`
	Whole    string             `json:"whole,omitempty"`
	Cause    Cause              `json:"cause,omitempty"`
	Back     string             `json:"back,omitempty"`
	Last     bool               `json:"last,omitempty"` // the launch is the last review round before rounds_steward

	CardSince int64 `json:"card_since,omitempty"`
}

// Next is the item's next move.
func Next(in *Input) Decision {
	switch in.Item.Kind {
	case tracker.KindIssue:
		return nextIssue(in)
	case tracker.KindPart:
		return nextPart(in)
	case tracker.KindReview:
		return nextReview(in)
	}

	return Decision{Kind: Hold, Reason: fmt.Sprintf("no flow for a %q item", in.Item.Kind)}
}

func launch(in *Input, step string) Decision {
	d := Decision{Kind: Launch, Step: step, Role: roleOf(step)}
	sh := in.shape()
	d.Tier = sh.Tier(d.Role)

	// The editor's configured model serves edit and answer-edit; a part's draft writes its texts anew on opus.
	if step == tracker.StepDraft {
		d.Tier.Model = tracker.ReviewOpus
	}

	return d
}

// roleOf is the role that runs a step, "" for an unknown step.
func roleOf(step string) string {
	return map[string]string{
		tracker.StepTriage: tracker.RoleSteward, tracker.StepGroom: tracker.RoleLead, tracker.StepPlan: tracker.RoleArchitect,
		tracker.StepMockup: tracker.RoleDesigner, tracker.StepDesign: tracker.RoleDesigner,
		tracker.StepCode: tracker.RoleCoder, tracker.StepChecks: tracker.RolePatrol,
		tracker.StepReview: tracker.RoleReviewer, tracker.StepRefute: tracker.RoleReviewer, tracker.StepAnswer: tracker.RoleReviewer,
		tracker.StepTest: tracker.RoleTester, tracker.StepDraft: tracker.RoleEditor, tracker.StepEdit: tracker.RoleEditor,
		tracker.StepAnswerEdit: tracker.RoleEditor, tracker.StepShip: tracker.RolePatrol,
		tracker.StepPost: tracker.RolePatrol, tracker.StepCI: tracker.RolePatrol,
		tracker.StepTeamReview: tracker.RolePatrol, tracker.StepMerged: tracker.RolePatrol, tracker.StepRollout: tracker.RolePatrol,
		tracker.StepMake: tracker.RolePatrol,
	}[step]
}

func questionOf(question, report string) string {
	if strings.TrimSpace(question) != "" {
		return question
	}

	return report
}

// openText is the open plan's report and its options, one line.
func openText(last *tracker.Step) string {
	parts := []string{last.Output.Report}
	if p := last.Output.Plan; p != nil {
		parts = append(parts, p.Options...)
	}

	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }), "; ")
}
