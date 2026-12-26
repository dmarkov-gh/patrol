package areabrief

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/area"
	"patrol/internal/areaplan"
	"patrol/internal/tracker"
)

// planRules lets any area agent keep plans in its folder and file their items.
const planRules = "\nPlans: a problem of your zone that needs several steps gets a plan, `plans/<slug>.md` in your folder, the " +
	"slug in lowercase and dashes. A single fix is a plain issue, not a plan. One problem has one plan and one owner, the " +
	"agent whose zone it is in.\n" +
	"- The page reads the file by its lines. On top `State: open`, `postponed` or `closed`, and `Goal:` with one sentence. " +
	"A postponed plan also has `Until:` on top, one sentence that reads after \"starts\": a date, `#ID` or condition, " +
	"as `Until: when #12 lands`. " +
	"Each item is a heading `## N. Title` whose number never changes, then what changes and these lines: `Waits:` what an " +
	"unfiled item waits for, `Filed: #ID` once filed, `Closed:` how an item with no issue was settled.\n" +
	"- File a plan's whole chain at once, in order, in `issues`: each entry with `item` (`<slug> N`), `after` the refs or " +
	"`#ID`s it waits on, each an earlier issue of this answer or of an earlier run, and `body` naming the plan and items, " +
	"with their context or the plan's file, what changes at `path:line` and what done looks like.\n" +
	"- The state of a filed item is the one listed here, from the database; the file never says it landed or was dropped.\n" +
	"- Before you file, read the other agents' open plan items, listed here when there are any: wait on one with its `#ID` " +
	"in `after`, or message its owner, and never file it again.\n" +
	"- patrol starts your run when an item of your plan lands, is dropped, is merged or fails a check: file or change what " +
	"follows, or close the plan with `State: closed`.\n"

// Plans writes the plan rules, the agent's own plan items with their database state and the other agents' open ones. Own
// items are the open ones, all of them on a deep pass; a message run of plan events alone lists only those plans, whole.
func (p *Brief) Plans(ctx context.Context, b *strings.Builder, agent, kind string, msgs []area.Message) error {
	b.WriteString(planRules)

	items, err := p.Tracker().PlanItems(ctx)
	if err != nil {
		return err
	}

	var only []string
	if kind == area.KindMessage {
		only = eventPlans(msgs)
	}

	var own, others []string

	has := map[[2]string]bool{}

	for i := range items {
		it := &items[i]
		key := [2]string{it.Owner(), it.Plan()}

		known, seen := has[key]
		if !seen {
			known = areaplan.Has(p.Root(), it.Owner(), it.Ref)
			has[key] = known
		}

		if !known {
			continue
		}

		open := slices.Contains(tracker.OpenStates(), it.State)

		switch {
		case it.Owner() != agent:
			if open {
				others = append(others, fmt.Sprintf("- #%d %s, %s: %s [%s]\n", it.ID, it.Owner(), it.Ref, it.Title, it.State))
			}
		case len(only) > 0:
			if slices.Contains(only, it.Plan()) {
				own = append(own, ownPlanItem(it))
			}
		case open || kind == area.KindDeep:
			own = append(own, ownPlanItem(it))
		}
	}

	if len(own) > 0 {
		b.WriteString("Your plan items:\n" + strings.Join(own, ""))
	}

	if len(others) > 0 {
		b.WriteString("Other agents' open plan items:\n" + strings.Join(others, ""))
	}

	return nil
}

func ownPlanItem(it *tracker.PlanItem) string {
	landed := ""
	if it.SHA != "" {
		landed = ", landed " + it.SHA
	}

	return fmt.Sprintf("- %s: #%d %s%s %s\n", it.Ref, it.ID, it.State, landed, it.Title)
}

// eventPlans are the plans msgs are about when patrol's plan events are all they hold; nil otherwise.
func eventPlans(msgs []area.Message) []string {
	var slugs []string

	for i := range msgs {
		slug, ok := areaplan.Of(msgs[i].Body)
		if !ok || msgs[i].Author != tracker.RolePatrol {
			return nil
		}

		slugs = append(slugs, slug)
	}

	return slugs
}
