package tasks

import (
	"fmt"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

const (
	actorPatrol  = "patrol"
	actorPlanner = "planner"
)

// Step is what a stage means: whose move it is, what happens there and what moves the task on.
type Step struct {
	Actor string
	What  string
	Until string
}

// Flow is the task lifecycle the skills follow; `patrol flow` prints it and `patrol task show` the current stage.
func Flow() map[string]Step {
	return map[string]Step{
		StageResearch: {Actor: actorPlanner, What: "reads the issue, the card and the code through agents; writes Scope and Next",
			Until: "the planner stores a design of parts with `task design KEY -f _work/tasks/KEY/design.json`"},
		StageDesign: {Actor: actorUser, What: "approves the pending design of parts on the page; the planner then winds down",
			Until: "the approval files the parts; a redesign amends the unshipped ones and closes those it leaves out"},
		StageParts: {Actor: actorPatrol, What: "runs each part through its route, the foreman deciding what the flow hands it; " +
			"a part waits for the parts it comes after",
			Until: "every part is merged or wontfix"},
		StageRelease: {Actor: actorPatrol, What: "tracks the merged parts through stage and prod",
			Until: "every part is done or wontfix"},
		StageDone: {Actor: actorUser, What: "releases the Jira issue and purges the task", Until: "the purge"},
	}
}

// Routes are the steps of each item kind, in order, from the tracker's routes; a shape may skip some.
// A review's edit step is no move of a person and stays out.
func Routes() [][2]string {
	routes := tracker.Reg().Routes
	out := make([][2]string, 0, len(routes))

	for _, r := range routes {
		steps := slices.DeleteFunc(slices.Clone(r.Steps), func(s string) bool {
			return r.Kind == tracker.KindReview && s == tracker.StepEdit
		})
		out = append(out, [2]string{string(r.Kind), strings.Join(steps, " → ")})
	}

	return out
}

// FlowText renders the stages, then the routes.
func FlowText() string {
	var b strings.Builder

	flow := Flow()

	for _, name := range Stages() {
		s := flow[name]
		fmt.Fprintf(&b, "%-9s %-7s %s\n%-9s until: %s\n", name, s.Actor, s.What, "", s.Until)
	}

	b.WriteString("\nroutes:\n")

	for _, r := range Routes() {
		fmt.Fprintf(&b, "%-9s %s\n", r[0], r[1])
	}

	return b.String()
}

// StepText is the stage's lines for `task show`.
func StepText(stage string) string {
	s, ok := Flow()[stage]
	if !ok {
		return ""
	}

	return fmt.Sprintf("move: %s — %s\nuntil: %s", s.Actor, s.What, s.Until)
}
