package dashboard

import (
	"cmp"
	"slices"
	"strings"

	"patrol/internal/leader"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func onBoard(t *tasks.Task, st *tasktracker.Statuses) bool {
	return !t.Epic && t.Status != nil && *t.Status == st.Start
}

// BoardKeys are the keys of the tasks TaskCards shows.
func BoardKeys(list []tasks.Task, st *tasktracker.Statuses) []string {
	var keys []string

	for k := range list {
		if onBoard(&list[k], st) {
			keys = append(keys, list[k].Key)
		}
	}

	return keys
}

// TaskCards is the foreman's board: the tasks in the start status with their parts as chips, read by task.
func TaskCards(list []tasks.Task, st *tasktracker.Statuses, holds map[string][]string,
	chips map[string][]tracker.ItemView,
) ([]web.TaskCard, error) {
	out := []web.TaskCard{}

	for k := range list {
		t := &list[k]
		if !onBoard(t, st) {
			continue
		}

		parts := chips[t.Key]
		if parts == nil {
			parts = []tracker.ItemView{}
		}

		stage, _ := shownStage(t, st, holds[t.Key])

		c := web.TaskCard{Key: t.Key, Summary: t.Summary, Stage: stage, Hold: t.Hold, Asks: t.Asks, Planner: t.Planner, Parts: parts}
		if t.StageAt != nil {
			c.StageAt = *t.StageAt
		}

		out = append(out, c)
	}

	return out, nil
}

// MarkRules sets each card's Rule to the id of the rule that takes it; 0 when none does.
func MarkRules(rules []leader.Rule, cards []tracker.ItemView) {
	for k := range cards {
		if r, ok := leader.Match(rules, cards[k].Extra.Author, cards[k].Repo); ok {
			cards[k].Rule = r.ID
		}
	}
}

// RuleRows are the review rules with the open reviews each takes.
func RuleRows(rules []leader.Rule, cards []tracker.ItemView) []web.RuleRow {
	open := make([]tracker.Item, 0, len(cards))

	for k := range cards {
		if cards[k].Open() {
			open = append(open, cards[k].Item)
		}
	}

	matched := leader.RuleMatches(rules, open)
	over := leader.Overridden(rules)
	out := make([]web.RuleRow, 0, len(rules))

	for k := range rules {
		r := &rules[k]
		out = append(out, web.RuleRow{ID: r.ID, Authors: r.Authors, Repos: r.Repos, Level: r.Level, Created: r.Created,
			Matched: matched[r.ID], Notes: r.Notes, OverriddenBy: over[r.ID]})
	}

	return out
}

// FillLeaders gives the three leaders' cards, in Leaders order, the sidebar's counts and talk.
func FillLeaders(side []SideLeader, d *web.Dashboard, on func(role string) bool) {
	for _, role := range leader.Leaders() {
		c := d.Leader(role)
		c.Name, c.Intake = RoleName(role), on(role)

		for k := range side {
			if l := &side[k]; l.Role == role {
				c.Slots, c.Used, c.Busy, c.Asking, c.Queued, c.Running = l.Slots, l.Used, l.Busy, l.Asking, l.Queued, l.Running
				c.Holders, c.Triaging = l.Holders, l.Triaging
			}
		}

		c.Talk = leaderTalk(d.Talk, role)
	}

	slices.SortStableFunc(d.Leaders, func(a, b web.LeaderCard) int {
		return cmp.Compare(slices.Index(leader.Leaders(), a.Role), slices.Index(leader.Leaders(), b.Role))
	})
}

// TakenTasks are the keys of the tasks that hold one of tasks.slots: started, not done, not held or stopped.
func TakenTasks(list []tasks.Task) []string {
	var keys []string

	for k := range list {
		if tasks.Active(&list[k]) && list[k].Hold == "" && !list[k].Stopped {
			keys = append(keys, list[k].Key)
		}
	}

	return keys
}

// AsksYou counts the foreman's your-move rows as the page does: per open or held task its waiting design, each part waiting
// for the user and the planner's question or a due tick as one; a done task or finished epic waiting for its release,
// and with it the done task's open question.
func AsksYou(list []tasks.Task, designs map[string]bool, partAsks map[string]int, holds map[string][]string,
	st *tasktracker.Statuses,
) int {
	n := 0

	for k := range list {
		t := &list[k]
		if deref(t.Stage) == tasks.StageDone && len(holds[t.Key]) == 0 {
			if releaseWaits(t, st, nil) {
				n += 1 + boolN(t.Asks)
			}

			continue
		}

		n += boolN(t.EpicFinished(st) && len(holds[t.Key]) == 0)
		n += boolN(t.Asks || tickDue(t, st, holds[t.Key])) + boolN(designs[t.Key]) + partAsks[t.Key]
	}

	return n
}

func boolN(b bool) int {
	if b {
		return 1
	}

	return 0
}

func RoleName(role string) string {
	for _, r := range tracker.Reg().Roles {
		if r.Key == role {
			return r.Name
		}
	}

	return role
}

// leaderTalk is what the leader's runs said and heard.
func leaderTalk(talk []web.TalkRow, role string) []web.TalkRow {
	var out []web.TalkRow

	for _, r := range talk {
		if r.Session == role || strings.HasPrefix(r.Session, "area:"+role+":") {
			out = append(out, r)
		}
	}

	return out
}
