package tracker

import "patrol/internal/bus"

// Names the page never reads; tygo skips this file, as its prefixes would pass for enums.

const (
	StepTriage = "triage"
	StepGroom  = "groom"
	StepPlan   = "plan"
	StepMockup = "mockup"
	StepCode   = "code"
	StepChecks = "checks"
	StepReview = "review"
	StepDesign = "design"

	StepDraft      = "draft"
	StepShip       = "ship"
	StepCI         = "ci"
	StepTeamReview = "team-review"
	StepMerged     = "merged"
	StepRollout    = "rollout"
	StepMake       = "make"
	StepTest       = "test"
	StepRefute     = "refute"
	StepPost       = "post"
	StepAnswer     = "answer"

	StepEdit       = "edit"
	StepAnswerEdit = "answer-edit"
)

// Step results.
const (
	ResDone     = "done"
	ResQuestion = "question"
	ResBlocked  = "blocked"
	ResPlan     = "plan"
	ResWontfix  = "wontfix"
	ResOpen     = "open"
	ResClean    = "clean"
	ResFindings = "findings"
	ResPassed   = "passed"
	ResFailed   = "failed"
	ResGroomed  = "groomed"
	ResMerge    = "merge"
	ResAccept   = "accept"
	ResBack     = "back"
	ResSplit    = "split"
	ResStopped  = "stopped"
	ResLost     = "lost"
	ResPushed   = "pushed"
	ResApproved = "approved"
	ResThreads  = "threads"
	ResMerged   = "merged"
	ResClosed   = "closed"
	ResPosted   = "posted"
	ResSkipped  = "skipped"
)

const (
	ActLand    = "land"
	ActApprove = "approve"
	ActRework  = "rework"
	ActDrop    = "drop"
	ActReply   = bus.ActionReply
	ActShip    = "ship"
	ActPost    = "post"
	ActDone    = "done"

	// ActContinue goes on with a capped check's rounds, ActAccept takes the change as it stands.
	ActContinue = "continue"
	ActAccept   = "accept"
	// ActDefer parks a part until Resume, or until the item or task its answer names closes.
	ActDefer = "defer"

	// TaskDone is the task stage that closes a deferred ref.
	TaskDone = "done"

	// AnswerClosed is the answer key of an ask a new attempt closed unanswered.
	AnswerClosed = bus.AnswerClosed

	// NoReviewer is the stored choice of no reviewer; the "-" keeps it apart from any username.
	NoReviewer = "-none"

	AuthorUser = "user"
	// AuthorDeputy signs an answer patrol gave on an approver's verdict or by rule, never the user's.
	AuthorDeputy = "deputy"
	// AuthorPlanner and AuthorChat sign the comments of a task's planner and research chat.
	AuthorPlanner = "planner"
	AuthorChat    = "chat"

	ArtShot     = "shot"
	ArtMockup   = "mockup"
	ArtProposed = "proposed"
	ArtLog      = "log"
	ArtDoc      = "doc"
)
