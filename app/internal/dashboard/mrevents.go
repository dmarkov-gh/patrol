package dashboard

import (
	"cmp"
	"slices"

	"patrol/internal/tasks"
	"patrol/internal/web"
)

const (
	feedFollow    = "follow"
	mrEventsShown = 20
)

// MREventKinds are the journal kinds of patrol acting on an MR.
func MREventKinds() []string {
	return []string{feedMR, kindAutopilot, feedFollow}
}

// MREvents is the board's MR events of feed, newest first, at most mrEventsShown.
func MREvents(feed []tasks.FeedEvent) []web.MREventRow {
	rows := make([]web.MREventRow, 0, len(feed))
	for i := range feed {
		e := &feed[i]
		rows = append(rows, web.MREventRow{At: e.At, Task: e.Task, Kind: e.Kind, Text: e.Text})
	}

	slices.SortStableFunc(rows, func(a, b web.MREventRow) int { return cmp.Compare(b.At, a.At) })

	return rows[:min(len(rows), mrEventsShown)]
}
