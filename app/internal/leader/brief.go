package leader

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

// ActiveTask says the task is past research and not done: its parts are the foreman's.
func ActiveTask(t *tasks.Task) bool {
	s := stage(t)

	return t.Stage != nil && s != tasks.StageResearch && s != tasks.StageDone
}

func stage(t *tasks.Task) string {
	if t.Stage == nil {
		return ""
	}

	return *t.Stage
}

// IntakeBrief is a leader's brief line on its intake; off, nothing new is taken and no item's next step starts.
func IntakeBrief(on bool, slotsKey string, slots int) string {
	line := fmt.Sprintf("\nYour intake is %s; %s %d.\n", OnOff(on), slotsKey, slots)
	if on {
		return line
	}

	return line + "Nothing new is taken and no step of your items in work starts, until the user's Continue lets one go.\n"
}

// BriefTasks lists the active tasks with their stage, hold and parts; held is why the flow handed a part over.
func BriefTasks(b *strings.Builder, list []tasks.Task, parts map[string][]tracker.Item, held map[int64]string,
	on bool, slots int,
) {
	b.WriteString(IntakeBrief(on, "tasks.slots", slots) + "Active tasks:\n")

	active := 0

	for k := range list {
		t := &list[k]
		if !ActiveTask(t) {
			continue
		}

		active++

		fmt.Fprintf(b, "- %s %s [%s]", t.Key, t.Summary, stage(t))

		if t.Hold != "" {
			fmt.Fprintf(b, ", held: %s", t.Hold)
		}

		b.WriteString("\n")

		for j := range parts[t.Key] {
			x := &parts[t.Key][j]
			fmt.Fprintf(b, "  - #%d %s %s %s [%s%s]", x.ID, x.Name, x.Repo, x.Branch, x.State, WaitText(&x.Waiting))

			if why := held[x.ID]; why != "" {
				fmt.Fprintf(b, ", handed to you: %s", why)
			}

			b.WriteString("\n")
		}
	}

	if active == 0 {
		b.WriteString("none\n")
	}
}

func WaitText(w *tracker.Waiting) string {
	if w.Reason == "" {
		return ""
	}

	return strings.TrimSpace(" " + w.Reason + " " + w.Ref)
}

// BriefQueue lists, in Jira order, the issues a free slot would start: startable, no task row yet.
func BriefQueue(b *strings.Builder, list []tasks.Task, st *tasktracker.Statuses) {
	var queue []string

	for k := range list {
		t := &list[k]
		if t.Stage == nil && !t.Epic && t.Status != nil && st.IsStartable(*t.Status) {
			queue = append(queue, fmt.Sprintf("%s %s [%s]", t.Key, t.Summary, *t.Status))
		}
	}

	if len(queue) == 0 {
		b.WriteString("Autostart queue: empty.\n")

		return
	}

	fmt.Fprintf(b, "Autostart queue:\n- %s\n", strings.Join(queue, "\n- "))
}

// BriefEpics lists the led epics with their closed and total tasks and the next task nothing blocks; nothing without one.
func BriefEpics(b *strings.Builder, list []tasks.Task, st *tasktracker.Statuses) {
	var out strings.Builder

	for k := range list {
		t := &list[k]
		if !t.Epic || !t.Led {
			continue
		}

		done := 0

		var next *tasks.EpicChild

		open := 0

		for j := range t.Children {
			c := &t.Children[j]
			if st.IsDone(c.Status) {
				done++

				continue
			}

			open++

			if next == nil && len(c.BlockedBy) == 0 {
				next = c
			}
		}

		fmt.Fprintf(&out, "- %s %s: %d/%d done\n", t.Key, t.Summary, done, len(t.Children))

		switch {
		case next != nil:
			fmt.Fprintf(&out, "  next: %s %s [%s]\n", next.Key, next.Summary, next.Status)
		case open > 0:
			out.WriteString("  next: none, every open task is blocked\n")
		case len(t.Children) > 0:
			out.WriteString("  all done: offer the user to release the epic\n")
		}
	}

	if out.Len() > 0 {
		b.WriteString("Led epics:\n" + out.String())
	}
}

// BriefStuck names the open parts nothing moved for after.
func BriefStuck(b *strings.Builder, parts map[string][]tracker.Item, now time.Time, after time.Duration) {
	var stuck []string

	for _, list := range parts {
		for k := range list {
			x := &list[k]
			if x.Open() && now.Sub(time.Unix(x.Updated, 0)) > after {
				stuck = append(stuck, fmt.Sprintf("#%d %s of %s [%s], unchanged since %s", x.ID, x.Name, x.Task, x.State,
					time.Unix(x.Updated, 0).Format(time.DateTime)))
			}
		}
	}

	if len(stuck) == 0 {
		b.WriteString("No part is stuck.\n")

		return
	}

	fmt.Fprintf(b, "Stuck parts:\n- %s\n", strings.Join(stuck, "\n- "))
}

// BriefStuckStages names the active tasks outside the parts stage whose stage nothing moved for after.
func BriefStuckStages(b *strings.Builder, list []tasks.Task, now time.Time, after time.Duration) {
	var stuck []string

	for k := range list {
		t := &list[k]
		if !ActiveTask(t) || stage(t) == tasks.StageParts || t.Hold != "" || t.Asks || t.StageAt == nil {
			continue
		}

		if at := time.Unix(*t.StageAt, 0); now.Sub(at) > after {
			stuck = append(stuck, fmt.Sprintf("%s %s [%s], unchanged since %s", t.Key, t.Summary, stage(t), at.Format(time.DateTime)))
		}
	}

	if len(stuck) == 0 {
		b.WriteString("No stage is stuck.\n")

		return
	}

	fmt.Fprintf(b, "Stuck stages:\n- %s\n", strings.Join(stuck, "\n- "))
}

// BriefDrift names the active tasks whose Jira status disagrees with their stage.
func BriefDrift(b *strings.Builder, list []tasks.Task, parts map[string][]tracker.Item, st *tasktracker.Statuses) {
	var drift []string

	for k := range list {
		t := &list[k]
		if !ActiveTask(t) || t.Status == nil {
			continue
		}

		status := *t.Status

		switch {
		case st.IsDone(status) && openParts(parts[t.Key]):
			drift = append(drift, fmt.Sprintf("%s is %s in Jira with parts open", t.Key, status))
		case stage(t) == tasks.StageParts && status != cmp.Or(st.Start, status):
			drift = append(drift, fmt.Sprintf("%s is %s in Jira while its parts work", t.Key, status))
		}
	}

	if len(drift) == 0 {
		b.WriteString("No Jira drift.\n")

		return
	}

	fmt.Fprintf(b, "Jira drift:\n- %s\n", strings.Join(drift, "\n- "))
}

func openParts(list []tracker.Item) bool {
	for k := range list {
		if list[k].Open() {
			return true
		}
	}

	return false
}

func BriefRules(b *strings.Builder, rules []Rule, items []tracker.Item) {
	if len(rules) == 0 {
		b.WriteString("No review rule: patrol takes no MR on its own.\n")

		return
	}

	b.WriteString("Review rules:\n")

	matched := RuleMatches(rules, items)

	for k := range rules {
		fmt.Fprintf(b, "- %s; matches %d open\n", rules[k].String(), matched[rules[k].ID])
	}
}

// RuleMatches counts by rule id the reviews each rule takes.
func RuleMatches(rules []Rule, items []tracker.Item) map[int64]int {
	out := map[int64]int{}

	for j := range items {
		if m, ok := Match(rules, items[j].Extra.Author, items[j].Repo); ok {
			out[m.ID]++
		}
	}

	return out
}

// BriefReviews lists the open reviews; held is why the flow handed one over.
func BriefReviews(b *strings.Builder, items []tracker.Item, held map[int64]string) {
	if len(items) == 0 {
		b.WriteString("No review is open.\n")

		return
	}

	b.WriteString("Open reviews:\n")

	for k := range items {
		i := &items[k]
		fmt.Fprintf(b, "- #%d %s by %s in %s: %s [%s%s, level %s", i.ID, i.MR, i.Extra.Author, i.Repo, i.Title, i.State,
			WaitText(&i.Waiting), flow.Level(i))

		if i.Extra.Draft {
			b.WriteString(", draft")
		}

		if i.Extra.Pipeline != "" {
			fmt.Fprintf(b, ", pipeline %s", i.Extra.Pipeline)
		}

		b.WriteString("]")

		if why := held[i.ID]; why != "" {
			fmt.Fprintf(b, ", handed to you: %s", why)
		}

		b.WriteString("\n")
	}
}

const (
	briefFindingsMax = 60
	findingTextMax   = 300
	replyTextMax     = 200
)

// BriefFindings lists what the reviews found and their authors answered; nothing for an empty list.
func BriefFindings(b *strings.Builder, list []tracker.Reviewed) {
	if len(list) == 0 {
		return
	}

	b.WriteString("Review findings and author replies since your last deep pass:\n")

	shown, rest := 0, 0

	for k := range list {
		r := &list[k]
		n := min(len(r.Findings), briefFindingsMax-shown)
		shown, rest = shown+n, rest+len(r.Findings)-n

		if n == 0 && len(r.Findings) > 0 {
			continue
		}

		fmt.Fprintf(b, "- #%d %s in %s\n", r.Item, r.MR, r.Repo)

		for j := range r.Findings[:n] {
			f := &r.Findings[j]
			fmt.Fprintf(b, "  - finding %d, %s, %s: %s\n", f.N, f.Severity, cmp.Or(f.Status, "kept"), oneLine(f.Text, findingTextMax))
		}

		for _, reply := range r.Replies {
			fmt.Fprintf(b, "  - reply: %s\n", oneLine(reply, replyTextMax))
		}
	}

	if rest > 0 {
		fmt.Fprintf(b, "%d more findings: `scripts/patrol record rows item_finding`\n", rest)
	}
}

// oneLine is s on one line, cut to at most n bytes on a rune boundary with the cut marked.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}

	return strings.ToValidUTF8(s[:n], "") + "…"
}

// BriefStale names the reviews waiting for their author past after and the new MRs no rule takes.
func BriefStale(b *strings.Builder, items []tracker.Item, rules []Rule, now time.Time, after time.Duration) {
	var stale, untaken []string

	for k := range items {
		i := &items[k]

		switch _, ok := Match(rules, i.Extra.Author, i.Repo); {
		case i.State == tracker.StateWaiting && now.Sub(time.Unix(i.Updated, 0)) > after:
			stale = append(stale, fmt.Sprintf("#%d %s, waiting since %s", i.ID, i.MR, time.Unix(i.Updated, 0).Format(time.DateTime)))
		case i.State == tracker.StateNew && !ok:
			untaken = append(untaken, fmt.Sprintf("#%d %s by %s in %s", i.ID, i.MR, i.Extra.Author, i.Repo))
		}
	}

	if len(stale) == 0 {
		b.WriteString("No review waits long for its author.\n")
	} else {
		fmt.Fprintf(b, "Waiting long for the author:\n- %s\n", strings.Join(stale, "\n- "))
	}

	if len(untaken) > 0 {
		fmt.Fprintf(b, "New MRs no rule takes:\n- %s\n", strings.Join(untaken, "\n- "))
	}
}
