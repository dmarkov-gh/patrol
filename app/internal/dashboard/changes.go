package dashboard

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/leader"
	"patrol/internal/rollouts"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// Changes merges journal events and issues closed done into the newest n rows; a rollout line is cut at its verdict
// and a skipped rollout is dropped.
func Changes(events []tasks.FeedEvent, issues []tracker.ItemView, n int) []web.ChangeRow {
	var rows []web.ChangeRow

	for i := range events {
		if row, ok := changeRow(&events[i]); ok {
			rows = append(rows, row)
		}
	}

	for idx := range issues {
		i := &issues[idx]

		if i.State != tracker.StateDone || i.Closed == 0 {
			continue
		}

		head := i.Title
		if r := []rune(head); len(r) > headMax {
			head = string(r[:headMax]) + "…"
		}

		rows = append(rows, web.ChangeRow{At: i.Closed, Text: fmt.Sprintf("#%d landed: %s", i.ID, head), Issue: i.ID, Tone: toneDone})
	}

	slices.SortStableFunc(rows, func(a, b web.ChangeRow) int { return cmp.Compare(b.At, a.At) })

	return rows[:min(n, len(rows))]
}

// SplitChanges gives each change to its owner: an issue to the steward, a change of a task on the board to its row (the
// newest only), the rest to Patrol's list.
func SplitChanges(d *web.Dashboard, rows []web.ChangeRow) {
	onBoard := map[string]*web.TaskRow{}

	for g := range d.Groups {
		for i := range d.Groups[g].Tasks {
			t := &d.Groups[g].Tasks[i]
			onBoard[t.Key] = t
		}
	}

	for i := range rows {
		row := &rows[i]

		switch t := onBoard[row.Task]; {
		case row.Issue != 0:
			if c := d.Leader(leader.Steward); len(c.Landed) < feedShown {
				c.Landed = append(c.Landed, *row)
			}
		case t != nil:
			if t.Change == nil {
				t.Change = new(*row)
			}
		default:
			if len(d.Changes) < feedShown {
				d.Changes = append(d.Changes, *row)
			}
		}
	}
}

// changeRow is the feed row of a journal event, or false for one the feed drops.
func changeRow(e *tasks.FeedEvent) (web.ChangeRow, bool) {
	row := web.ChangeRow{At: e.At, Text: e.Text, Task: e.Task, Tone: toneIdle, Who: e.Who}

	switch e.Kind {
	case kindAutopilot:
		m := mergedRe.FindStringSubmatch(e.Text)
		if m == nil {
			return row, false
		}

		row.Text, row.Tone = m[1]+" merged", toneDone
	case feedRollout:
		ok := rolloutChange(&row, e.Text)

		return row, ok
	case feedMR:
		row.Tone = toneTeam
	case feedPurge:
		row.Text, row.Task, row.Key = "task purged", "", e.Task
	case feedDeploy, feedReview:
		row.Tone = userActTone(e.Kind, e.Text)
	}

	return row, true
}

// userActTone colours the user's finished deploy or review command by its verb.
func userActTone(kind, text string) web.Tone {
	verb, _, _ := strings.Cut(text, " ")

	switch {
	case kind == feedReview && verb == reviewApproved, verb == "merged", verb == "tagged":
		return toneDone
	case kind == feedReview:
		return toneYou
	case verb == "deployed":
		return toneWork
	}

	return toneIdle
}

// rolloutChange cuts a rollout line at its verdict and shows it as a deploy; a skipped rollout is dropped.
func rolloutChange(row *web.ChangeRow, text string) bool {
	row.Text = strings.TrimSpace(strings.TrimPrefix(text, "rollout:"))
	row.Text, _, _ = strings.Cut(row.Text, ":")
	row.Text = "deploy: " + row.Text

	switch f := strings.Fields(row.Text); f[len(f)-1] {
	case rollouts.OK:
		row.Tone = toneDone
	case rollouts.Off, rollouts.Error:
		row.Tone = toneFail
	case "skipped":
		return false
	}

	return true
}
