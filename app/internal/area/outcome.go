package area

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// DropUnproved removes the issues whose body and the jobs whose why cite no ref of the digest, one line per drop.
func DropUnproved(q *Quality, o *Output) []string {
	refs := q.Refs()
	proved := func(text string) bool {
		return slices.ContainsFunc(Cited(text), func(ref string) bool { return refs[ref] })
	}

	var dropped []string

	o.Issues = slices.DeleteFunc(o.Issues, func(is Issue) bool {
		if !proved(is.Body) {
			dropped = append(dropped, fmt.Sprintf("issue %q not filed: its body cites no ref of the quality digest", is.Title))
		}

		return !proved(is.Body)
	})

	o.Jobs = slices.DeleteFunc(o.Jobs, func(j Job) bool {
		if !proved(j.Why) {
			dropped = append(dropped, fmt.Sprintf("job %q not filed: its why cites no ref of the quality digest", j.Name))
		}

		return !proved(j.Why)
	})

	return dropped
}

// JobIssue asks for a job an agent wants: jobs run unattended, so each lands through review.
func JobIssue(a *Area, j *Job) *tracker.NewItem {
	agent, feature := a.Agent, a.JobsFeature()
	body := fmt.Sprintf("%s\n\nAdd it as `%s/%s`, executable, and list it under `Scripts` of the %s feature's row with its "+
		"`Every` and `Timeout`:\n\n```zsh\n%s\n```", j.Why, Dir(feature), j.Name, feature, strings.TrimSpace(j.Script))

	return &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginArea + agent,
		Title: fmt.Sprintf("Add the %s job to the %s feature", j.Name, feature), Body: body}
}

func UnfitRefs(list []Unfit) string {
	refs := make([]string, len(list))
	for i := range list {
		refs[i] = fmt.Sprintf("Q%d", list[i].Message.ID)
	}

	return strings.Join(refs, ", ")
}

// UnansweredPrompt asks a resumed run for its whole answer again, a fitting `replies` entry for each of missing added.
func UnansweredPrompt(missing []Unfit) string {
	reasons := make([]string, len(missing))
	for i := range missing {
		reasons[i] = fmt.Sprintf("Q%d: %v", missing[i].Message.ID, missing[i].Why)
	}

	return "The `replies` entry of each message below is missing or does not fit it:\n" + strings.Join(reasons, "\n") +
		"\npatrol carried out nothing of that answer: return it whole again, its issues, jobs, asks and replies, " +
		"with a fitting `replies` entry for each of those messages."
}

// EmptyLog is the tail text of a run whose log is empty.
const EmptyLog = "empty log"

// RunReason says why a run ended: its report, claude's result or the log tail and whether claude started and gave
// structured output.
func RunReason(run *Run, log string) string {
	end, ok := ResultReason(log)
	if !ok {
		end = "log tail: " + cmp.Or(LogTail(log), EmptyLog)
	}

	started := "claude not started"
	if Started(log) {
		started = "claude started"
	}

	answer := "no structured output"
	if _, _, ok := Result(log); ok {
		answer = "structured output present"
	}

	reason := fmt.Sprintf("%s; %s; %s", started, answer, end)
	if run.Output.Report != "" {
		reason = run.Output.Report + "; " + reason
	}

	if AuthFailed(log) {
		reason = "claude auth error; " + reason
	}

	return reason
}
