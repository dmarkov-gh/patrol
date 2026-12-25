package dashboard

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/card"
	"patrol/internal/features"
	"patrol/internal/mrwatch"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

// Attention classes of a part by what it is doing; the sidebar shows work, you, soon and after, and hides away.
const (
	ClassWork  = "work"
	ClassYou   = "you"
	ClassSoon  = "soon"
	ClassAfter = "after"
	ClassAway  = "away"
	// ClassStalled is a part whose last step ended a while ago with nothing started after it.
	ClassStalled = "stalled"
)

const (
	labelAwaitMerge  = "awaits merge"
	labelAwaitReview = "awaits review"
	// labelApprovalReset is mirrored in ui/src/pages/task/part-route.ts.
	labelApprovalReset = "approval reset"
	// statusThreads is GitLab's merge status of an MR with unresolved threads.
	statusThreads = "discussions_not_resolved"
)

// stepClasses is the policy: the attention class of a part's current step; a part with no step is away.
func stepClasses() map[string]string {
	return map[string]string{
		tracker.StepPlan: ClassWork, tracker.StepCode: ClassWork, tracker.StepChecks: ClassWork, tracker.StepReview: ClassWork,
		tracker.StepMake: ClassWork, tracker.StepDraft: ClassWork, tracker.StepTest: ClassWork,
		tracker.StepShip: ClassYou, tracker.StepPost: ClassYou,
		tracker.StepCI:     ClassSoon,
		tracker.StepMerged: ClassAfter, tracker.StepRollout: ClassAfter,
		tracker.StepTeamReview: ClassAway,
	}
}

// SidePart is an open part of a task as the sidebar lists it.
type SidePart struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Step   string `json:"step"`
	Class  string `json:"class"`
	Repo   string `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
	MR     string `json:"-"`
	// Blocked is what keeps the part's MR from merging: "no approval · 4 open threads".
	Blocked string `json:"blocked,omitempty"`
	// Tone overrides the step's.
	Tone string `json:"-"`
}

// mergeBlock is the reasons an open MR cannot merge yet, joined by " · ", empty when it can; its pipeline alone, if any.
func mergeBlock(m *mrwatch.MROut) string {
	if label, _ := pipelineState(m); label != "" {
		return label
	}

	var out []string

	if m.Approvals == 0 && !m.NoReview {
		label := "no approval"
		if m.Unapproved {
			label = labelApprovalReset
		}

		out = append(out, label)
	}

	if m.MergeStatus == statusThreads {
		out = append(out, openThreads(m.Unresolved))
	}

	return strings.Join(out, " · ")
}

func openThreads(n int) string {
	word := "threads"
	if n == 1 {
		word = "thread"
	}

	return strconv.Itoa(n) + " open " + word
}

// pipelineState is the label and tone of an unfinished or failed MR pipeline, empty otherwise.
func pipelineState(m *mrwatch.MROut) (label, tone string) {
	switch deref(m.Pipeline) {
	case mrwatch.PipelineFailed, "canceled":
		return "ci failed", features.ToneFail
	case "created", "waiting_for_resource", "preparing", "pending", "running":
		return "ci", features.ToneWork
	}

	return "", ""
}

// teamState is the label and tone of a part in team review, by what its MR waits for.
func teamState(m *mrwatch.MROut) (label, tone string) {
	if m.Draft {
		return "MR draft", features.ToneYou
	}

	if label, tone = pipelineState(m); label != "" {
		return label, tone
	}

	switch {
	case m.Unresolved > 0:
		return openThreads(m.Unresolved), features.ToneTeam
	case m.Unapproved && m.Approvals == 0 && !m.NoReview:
		return labelApprovalReset, features.ToneTeam
	case len(m.Reviewers) == 0 && m.Approvals == 0 && !m.NoReview:
		return "no reviewer", features.ToneYou
	}

	return labelAwaitReview, features.ToneTeam
}

// stepLabel is what the sidebar calls a step: an open merged step is a wait, not a result.
func stepLabel(step string) string {
	if step == tracker.StepMerged {
		return labelAwaitMerge
	}

	return step
}

// NewSidePart classes an open part by its newest step; a part waiting for the user is you whatever its step.
func NewSidePart(x *tracker.Item, step tracker.NewestStep, now time.Time, stallAfter time.Duration) SidePart {
	p := SidePart{ID: x.ID, Name: cmp.Or(x.Name, x.Repo, strconv.FormatInt(x.ID, 10)), Step: step.Step, Class: ClassAway,
		Repo: x.Repo, Branch: x.Branch, MR: x.MR}

	switch {
	case x.State == tracker.StateAsking || x.State == tracker.StateWaiting && x.Waiting.Reason == tracker.WaitUserAction:
		p.Class = ClassYou
	case x.State == tracker.StateWaiting && x.Waiting.Reason == tracker.WaitDeferred:
	case step.Step == "":
		if x.State != tracker.StateNew && x.State != tracker.StateWaiting {
			p.Class = ClassWork
		}
	case step.Ended != 0 && now.Sub(time.Unix(step.Ended, 0)) > stallAfter:
		p.Class = ClassStalled
	default:
		p.Class = cmp.Or(stepClasses()[step.Step], ClassAway)
	}

	p.Step = stepLabel(step.Step)

	return p
}

// taskVisible says the sidebar shows the task: every task past research, and a research task with the planner, a step, an ask or
// pending events; a stopped task shows only while it asks the user.
func taskVisible(t *tasks.Task, parts []SidePart, partAsks, pending int) bool {
	asks := t.Asks || partAsks > 0
	if t.Stopped && !asks {
		return false
	}

	return taskMoved(t, parts, partAsks, pending) || deref(t.Stage) == tasks.StageParts
}

// taskMoved says somebody moves the task: the planner, a step, an ask, pending events, a design or release stage, or a part that
// is not away or stalled.
func taskMoved(t *tasks.Task, parts []SidePart, partAsks, pending int) bool {
	stage := deref(t.Stage)

	return t.Planner || t.Chat != "" || len(t.Steps) > 0 || t.Asks || partAsks > 0 || pending > 0 || stage == tasks.StageDesign ||
		stage == tasks.StageRelease || slices.ContainsFunc(parts, func(p SidePart) bool { return movingPart(&p) })
}

func movingPart(p *SidePart) bool { return p.Class != ClassAway && p.Class != ClassStalled }

// shownStage is the stage the views show: a done task with a hold, or one whose tick is due, is still in release, line
// saying what it waits on.
func shownStage(t *tasks.Task, st *tasktracker.Statuses, holds []string) (shown, line string) {
	stage := deref(t.Stage)
	if len(holds) == 0 || stage != tasks.StageDone && !tickDue(t, st, holds) {
		return stage, ""
	}

	if nextWaits(holds) {
		return tasks.StageRelease, nextLine
	}

	return tasks.StageRelease, "release held"
}

// nextLine is the line of a task held by open Next items.
const nextLine = "tick Next item"

// tickDue says the user's tick of an open Next item is due: the task is closed in Jira, a finished epic, or done in the
// start status.
func tickDue(t *tasks.Task, st *tasktracker.Statuses, holds []string) bool {
	if !nextWaits(holds) {
		return false
	}

	status, _ := taskStatus(t, st.Start)

	return st.IsDone(status) || t.EpicFinished(st) || deref(t.Stage) == tasks.StageDone && status == st.Start
}

// nextWaits says an open Next item holds the task.
func nextWaits(holds []string) bool {
	return slices.ContainsFunc(holds, func(h string) bool { return strings.HasPrefix(h, "Next item #") })
}

// releaseWaits says the user's Release click is due: the release is open and nothing holds it.
func releaseWaits(t *tasks.Task, st *tasktracker.Statuses, holds []string) bool {
	return releaseOpen(t, st) && len(holds) == 0
}

// releaseOpen says the user's task in the done stage or finished epic still has an open Jira status.
func releaseOpen(t *tasks.Task, st *tasktracker.Statuses) bool {
	if t.EpicFinished(st) {
		return true
	}

	if t.Foreign || deref(t.Stage) != tasks.StageDone || t.Epic || card.IsNoTask(t.Key) {
		return false
	}

	status, _ := taskStatus(t, st.Start)

	return !st.IsDone(status)
}
