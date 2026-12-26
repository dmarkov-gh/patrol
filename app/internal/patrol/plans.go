package patrol

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/areaplan"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// planKey is a plan by its owner and slug.
type planKey struct{ agent, slug string }

// Plans joins the plan files of every agent with the issues filed for their items.
func (p *Patrol) Plans(ctx context.Context) ([]web.Plan, error) {
	files, err := areaplan.List(p.paths.Root)
	if err != nil || len(files) == 0 {
		return nil, err
	}

	filed, err := p.boardStore().PlanItems(ctx)
	if err != nil {
		return nil, err
	}

	issues, err := p.boardStore().Board(ctx, time.Now().Add(-p.cfg.IssueKeep).Unix())
	if err != nil {
		return nil, fmt.Errorf("plans: %w", err)
	}

	if p.runner != nil {
		p.runnerFields(ctx, issues)
	}

	views := make(map[int64]*tracker.ItemView, len(issues))
	for k := range issues {
		views[issues[k].ID] = &issues[k]
	}

	byPlan := map[planKey][]tracker.PlanItem{}

	for _, it := range filed {
		key := planKey{it.Owner(), it.Plan()}
		byPlan[key] = append(byPlan[key], it)
	}

	out := make([]web.Plan, len(files))
	for k := range files {
		out[k] = planOf(&files[k], byPlan[planKey{files[k].Agent, files[k].Slug}], views)
	}

	slices.SortStableFunc(out, func(a, b web.Plan) int {
		return cmp.Or(cmp.Compare(planRank(a.State), planRank(b.State)), cmp.Compare(a.At, b.At))
	})

	return out, nil
}

func planRank(state string) int {
	return slices.Index([]string{areaplan.StateOpen, areaplan.StatePostponed, areaplan.StateClosed}, state)
}

// planOf is f's plan with the issues filed for it; views are the board's, which hold every open one.
func planOf(f *areaplan.File, filed []tracker.PlanItem, views map[int64]*tracker.ItemView) web.Plan {
	pl := web.Plan{Agent: f.Agent, Slug: f.Slug, Goal: f.Goal, State: f.State, Until: f.Until, Items: make([]web.PlanEntry, 0, len(f.Items))}

	for _, e := range f.Items {
		item := web.PlanEntry{N: e.N, Title: e.Title}

		it := issueOf(&e, filed, views)

		switch {
		case it != nil:
			fileEntry(&item, it, views[it.ID])
		case e.Closed != "":
			item.Done, item.Closed = true, e.Closed
		case e.Filed != 0:
			item.Done, item.Closed = true, fmt.Sprintf("#%d settled", e.Filed)
		default:
			item.Wait = &web.PlanWait{Kind: web.PlanWaitUnfiled, Text: e.Waits}
		}

		pl.Items = append(pl.Items, item)
	}

	for k := range filed {
		it := &filed[k]
		pl.At = max(pl.At, it.Updated)

		n := planNumber(it.Ref)
		if !slices.ContainsFunc(pl.Items, func(e web.PlanEntry) bool { return e.N == n }) {
			item := web.PlanEntry{N: n, Title: it.Title}
			fileEntry(&item, it, views[it.ID])
			pl.Items = append(pl.Items, item)
		}
	}

	if len(filed) == 0 {
		pl.At = f.Modified.Unix()
	}

	slices.SortStableFunc(pl.Items, func(a, b web.PlanEntry) int { return areaplan.CompareN(a.N, b.N) })

	pl.Total = len(pl.Items)

	for k := range pl.Items {
		if pl.Items[k].Done {
			pl.Closed++
		}
	}

	return pl
}

// issueOf is the issue of file item e: the one filed with its ref, else the one the file names, which may hold several
// items; nil for none, as patrol deletes an issue some time after it settles.
func issueOf(e *areaplan.Entry, filed []tracker.PlanItem, views map[int64]*tracker.ItemView) *tracker.PlanItem {
	if k := slices.IndexFunc(filed, func(it tracker.PlanItem) bool { return planNumber(it.Ref) == e.N }); k >= 0 {
		return &filed[k]
	}

	if k := slices.IndexFunc(filed, func(it tracker.PlanItem) bool { return it.ID == e.Filed }); k >= 0 {
		return &filed[k]
	}

	if v := views[e.Filed]; v != nil {
		return &tracker.PlanItem{Title: v.Title, ID: v.ID, State: v.State}
	}

	return nil
}

// planNumber is N of a plan ref `<slug> N`.
func planNumber(ref string) string {
	_, n, _ := strings.Cut(strings.TrimSpace(ref), " ")

	return strings.TrimSpace(n)
}

// fileEntry sets what the database holds of item e: its issue, the state and the wait; v is nil for an issue off the board.
func fileEntry(e *web.PlanEntry, it *tracker.PlanItem, v *tracker.ItemView) {
	e.Issue, e.State = it.ID, string(it.State)

	switch {
	case !slices.Contains(tracker.OpenStates(), it.State):
		e.Done = true
	case v == nil:
	case it.State == tracker.StateLanded:
		e.Wait = planWait(v)
		e.Done = e.Wait == nil
	default:
		e.Wait = planWait(v)
	}
}

// planWait is what open issue v waits for, nil while it moves; the user's own wait comes before any other.
func planWait(v *tracker.ItemView) *web.PlanWait {
	if w := userWait(v); w != nil {
		return w
	}

	if v.State == tracker.StateLanded {
		return checkWait(v)
	}

	if v.Wait == "" {
		return nil
	}

	w := &web.PlanWait{Kind: web.PlanWaitOther, Text: v.Wait}

	switch {
	case v.Preparing != "":
	case len(v.HeldFor) > 0:
		w.Kind, w.Issues = web.PlanWaitIssue, v.HeldFor
	case v.State == tracker.StateWaiting && v.Waiting.Reason == tracker.WaitDep:
		w.Kind, w.Issues = web.PlanWaitIssue, issueIDs(v.Waiting.Ref)
	case v.SlotWait, v.LimitWait, v.State == tracker.StateWaiting && v.Waiting.Reason == tracker.WaitSlot,
		v.State == tracker.StateGroomed && !slices.ContainsFunc(v.Approvals, func(a tracker.Approval) bool { return a.Open }):
		w.Kind = web.PlanWaitSlot
	}

	return w
}

// userWait is the user's answer or action v waits for, nil for none; Ask stays 0 where the user acts on the issue's files.
func userWait(v *tracker.ItemView) *web.PlanWait {
	w := &web.PlanWait{Kind: web.PlanWaitUser}

	for k := range v.Approvals {
		if a := &v.Approvals[k]; a.Open && (a.By == tracker.ApproveUser || a.Handed) {
			w.Ask, w.Text = a.Ask, "approval "+strings.Replace(a.Bind, ":", " ", 1)

			return w
		}
	}

	for k := range v.Asks {
		if a := &v.Asks[k]; a.Answered == 0 {
			w.Ask, w.Text = a.ID, firstLine(a.Question)

			return w
		}
	}

	for k := range v.Actions {
		if a := &v.Actions[k]; a.State == bindOpen && a.Agent == "" {
			w.Ask, w.Text = a.ID, firstLine(a.Text)

			return w
		}
	}

	if v.State == tracker.StateAsking || v.State == tracker.StateWaiting && v.Waiting.Reason == tracker.WaitUserAction {
		w.Text = strings.TrimPrefix(v.Waiting.Ref, "waits for ")

		return w
	}

	return nil
}

// bindOpen is the State of an action or check not yet settled.
const bindOpen = "open"

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")

	return line
}

// checkWait is the open after-land check of v due first, one with no time yet last; nil for none.
func checkWait(v *tracker.ItemView) *web.PlanWait {
	var first *tracker.Action

	for k := range v.Actions {
		a := &v.Actions[k]
		if a.State != bindOpen || !tracker.IsAfter(a.Bind) {
			continue
		}

		if first == nil || a.Due != 0 && (first.Due == 0 || a.Due < first.Due) {
			first = a
		}
	}

	if first == nil {
		return nil
	}

	return &web.PlanWait{Kind: web.PlanWaitCheck, Text: "check " + strings.Replace(first.Bind, ":", " ", 1), Due: first.Due,
		Agent: first.Agent}
}

// issueIDs are the ids of a dep wait's `#4 #5`.
func issueIDs(ref string) []int64 {
	var ids []int64

	for w := range strings.FieldsSeq(ref) {
		if n, err := strconv.ParseInt(strings.TrimPrefix(w, "#"), 10, 64); err == nil {
			ids = append(ids, n)
		}
	}

	return ids
}

// markPlans sets Plan on each of issues an agent filed for an item of a plan it still keeps.
func (p *Patrol) markPlans(issues []tracker.ItemView) {
	kept := map[planKey]bool{}

	for k := range issues {
		c := &issues[k]
		c.Plan = ""

		agent, ok := strings.CutPrefix(c.Origin, tracker.OriginArea)
		if !ok || c.PlanRef == "" {
			continue
		}

		key := planKey{agent, tracker.PlanSlug(c.PlanRef)}

		has, seen := kept[key]
		if !seen {
			has = areaplan.Has(p.paths.Root, agent, c.PlanRef)
			kept[key] = has
		}

		if has {
			c.Plan = c.PlanRef
		}
	}
}
