package dashboard

import (
	"cmp"
	"slices"

	"patrol/internal/web"
)

// queueRows are the open tasks of the user's cache, epics left out: the highest priority first, the older first within
// one, tasks without a priority or a creation time last.
func queueRows(b *Board, browse string) []web.TaskQueueRow {
	taken := map[string]bool{}

	for i := range b.Tasks {
		t := &b.Tasks[i]
		taken[t.Key] = t.Epic && epicTaken(t)
	}

	type ranked struct {
		row web.TaskQueueRow
		id  int
	}

	var list []ranked

	for i := range b.Tasks {
		t := &b.Tasks[i]
		status, _ := taskStatus(t, b.Statuses.Start)

		if !t.Cached || t.Epic || b.Statuses.IsDone(status) {
			continue
		}

		row := web.TaskQueueRow{Key: t.Key, URL: browseOf(browse, t.Key), Summary: cmp.Or(t.Summary, t.Key), Status: status,
			Priority: t.Priority, Created: t.Created, Updated: t.Updated, Card: t.Card}
		if t.EpicKey != "" {
			row.InEpic = &web.EpicRef{Key: t.EpicKey, Title: t.EpicTitle, URL: browseOf(browse, t.EpicKey), Led: taken[t.EpicKey]}
		}

		list = append(list, ranked{row, t.PriorityID})
	}

	// zeroLast orders a positive value before 0, which means unknown.
	zeroLast := func(a, c int64) int {
		if (a == 0) != (c == 0) {
			if a == 0 {
				return 1
			}

			return -1
		}

		return cmp.Compare(a, c)
	}

	slices.SortStableFunc(list, func(a, c ranked) int {
		return cmp.Or(zeroLast(int64(a.id), int64(c.id)), zeroLast(a.row.Created, c.row.Created), cmp.Compare(a.row.Key, c.row.Key))
	})

	out := make([]web.TaskQueueRow, 0, len(list))
	for _, r := range list {
		out = append(out, r.row)
	}

	return out
}
