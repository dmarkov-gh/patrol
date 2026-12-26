//go:build preview

package web

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"patrol/internal/tracker"
)

// Plans answers the Plans source with the fixture or dumped plans.
func (d *previewDesk) Plans(context.Context) ([]Plan, error) { return d.plans, nil }

// previewPlanRef is the plan ref of the fixture issue id, of an area origin; empty for the others.
func previewPlanRef(id int64) string {
	return map[int64]string{90: "crew-tiles 3", 95: "worker-locks 2"}[id]
}

// previewPlans are the fixture plans in the order Plans lists them, over the fixture issues.
//
//nolint:goconst,mnd // canned fixture data
func previewPlans(now int64) []Plan {
	const (
		designer = "designer"
		guard    = "guard"
		hour     = 3600
		day      = 24 * hour
	)

	state := func(s tracker.State) string { return string(s) }

	plans := []Plan{
		{Agent: designer, Slug: "crew-tiles", State: "open", At: now - 6*day,
			Goal: "a crew tile says who works on what at any width of the page, and no title, name or state on it is cut, " +
				"covered by a button or pushed out of its tile",
			Items: []PlanEntry{
				{N: "1", Title: "Measure the tiles at every width", Done: true, Closed: "measured, no change needed"},
				{N: "2", Title: "Cut long commands at a word", Issue: 93, State: state(tracker.StateWontfix), Done: true},
				{N: "3", Title: "Wrap long titles", Issue: 90, State: state(tracker.StateWorking)},
				{N: "4", Title: "Keep the tile's height while its row of actions, its age and its state change under the pointer",
					Issue: 98, State: state(tracker.StateWaiting),
					Wait: &PlanWait{Kind: PlanWaitIssue, Text: "waits for #97, #99 to land", Issues: []int64{97, 99}}},
				{N: "5", Title: "Show the duty on its tile", Issue: 96, State: state(tracker.StateAsking),
					Wait: &PlanWait{Kind: PlanWaitUser, Text: "The duty stands at the board station with its name and age.", Ask: 11}},
				{N: "5b", Title: "Reconnect the tiles of a second tab", Issue: 106, State: state(tracker.StateLanded),
					Wait: &PlanWait{Kind: PlanWaitCheck, Text: "check after land", Agent: guard, Due: now + 3*hour}},
				{N: "6", Title: "Keep the critters while a step runs", Issue: 91, State: state(tracker.StateGroomed),
					Wait: &PlanWait{Kind: PlanWaitSlot, Text: "every slot is busy: 3 of 3 · 2 in the queue"}},
				{N: "7", Title: "Draw the tiles of a paired phone", Wait: &PlanWait{Kind: PlanWaitUnfiled, Text: "the reading of item 3"}},
				{N: "10", Title: "Drop the old strip", Wait: &PlanWait{Kind: PlanWaitUnfiled}},
			}},
		{Agent: guard, Slug: "worker-locks", State: "open", At: now - 2*day, Goal: "no step reads a secret it was not given",
			Items: []PlanEntry{
				{N: "1", Title: "Deny the local folder", Done: true, Closed: "#40 settled"},
				{N: "2", Title: "Lock _work/.git", Issue: 95, State: state(tracker.StateAsking),
					Wait: &PlanWait{Kind: PlanWaitUser, Text: "Deny the directory itself in .claude/worker/settings.json.", Ask: 10}},
				{N: "3", Title: "Judge env -S", Issue: 92, State: state(tracker.StateMerged), Done: true},
			}},
		{Agent: guard, Slug: "plain-git", State: "open", At: now - 5*hour, Items: []PlanEntry{
			{N: "1", Title: "Let a plain git log through", Issue: 99, State: state(tracker.StateGroomed),
				Wait: &PlanWait{Kind: PlanWaitOther, Text: "waits for guard's approval after groom"}},
		}},
		{Agent: designer, Slug: "spacing", State: "postponed", At: now - 9*day, Goal: "every panel keeps one padding",
			Until: "when the crew tiles plan closes", Items: []PlanEntry{
				{N: "1", Title: "List the panels with uneven padding", Wait: &PlanWait{Kind: PlanWaitUnfiled}},
				{N: "2", Title: "Move them to the shared card", Wait: &PlanWait{Kind: PlanWaitUnfiled}},
			}},
		{Agent: guard, Slug: "secret-scan", State: "postponed", At: now - 4*day, Goal: "no secret reaches a commit", Items: []PlanEntry{
			{N: "1", Title: "Scan a diff before the step ends", Wait: &PlanWait{Kind: PlanWaitUnfiled}},
		}},
		{Agent: designer, Slug: "stale-token", State: "closed", At: now - 3*day, Goal: "a restart never leaves a tab behind", Items: []PlanEntry{
			{N: "1", Title: "Take a new token after a restart", Issue: 94, State: state(tracker.StateDone), Done: true},
		}},
	}

	for i := range plans {
		plans[i].Total = len(plans[i].Items)

		for _, e := range plans[i].Items {
			if e.Done {
				plans[i].Closed++
			}
		}
	}

	return plans
}

// withPlanFiles adds the files of plans to memory, which keeps one it already holds.
func withPlanFiles(memory map[string]map[string]string, plans []Plan) map[string]map[string]string {
	out := maps.Clone(memory)

	for i := range plans {
		p := &plans[i]
		files := map[string]string{}

		var b strings.Builder

		fmt.Fprintf(&b, "# %s\n\nState: %s\n\nGoal: %s.\n", p.Slug, p.State, p.Goal)

		if p.Until != "" {
			fmt.Fprintf(&b, "\nUntil: %s.\n", p.Until)
		}

		for _, e := range p.Items {
			fmt.Fprintf(&b, "\n## %s. %s\n", e.N, e.Title)
		}

		files["plans/"+p.Slug+".md"] = b.String()
		maps.Copy(files, out[p.Agent])
		out[p.Agent] = files
	}

	return out
}
