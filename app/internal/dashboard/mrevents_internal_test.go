package dashboard

import (
	"reflect"
	"testing"

	"patrol/internal/tasks"
)

func TestMREventKinds(t *testing.T) {
	t.Parallel()

	if got := MREventKinds(); !reflect.DeepEqual(got, []string{"mr", "autopilot", "follow"}) {
		t.Errorf("kinds %v", got)
	}
}

func TestMREventsNewestFirst(t *testing.T) {
	t.Parallel()

	feed := []tasks.FeedEvent{
		{Task: "A-1", At: 10, Kind: "mr", Text: "linked"},
		{Task: "A-2", At: 30, Kind: "autopilot", Text: "merged"},
		{Task: "A-3", At: 20, Kind: "follow", Text: "rebased"},
	}

	rows := MREvents(feed)

	order := make([]string, 0, len(rows))
	for _, r := range rows {
		order = append(order, r.Task)
	}

	if !reflect.DeepEqual(order, []string{"A-2", "A-3", "A-1"}) {
		t.Fatalf("order %v, want newest first", order)
	}

	if r := rows[0]; r.At != 30 || r.Kind != "autopilot" || r.Text != "merged" {
		t.Errorf("row %+v", r)
	}
}

func TestMREventsCapped(t *testing.T) {
	t.Parallel()

	many := make([]tasks.FeedEvent, mrEventsShown+5)
	for i := range many {
		many[i] = tasks.FeedEvent{At: int64(i), Kind: "mr"}
	}

	if got := MREvents(many); len(got) != mrEventsShown || got[0].At != int64(len(many)-1) {
		t.Errorf("%d rows, first at %d; want %d, the newest", len(got), got[0].At, mrEventsShown)
	}
}
