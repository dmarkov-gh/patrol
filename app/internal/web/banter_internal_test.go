package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"patrol/internal/area"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

func keysOf(p *BanterPage) []string {
	out := make([]string, 0, len(p.Entries))
	for i := range p.Entries {
		out = append(out, p.Entries[i].Key)
	}

	return out
}

// pagesOf reads every page of an issue banter, newest first, and the pages' sizes.
func pagesOf(t *testing.T, v *tracker.ItemView) (keys []string, sizes []int) {
	t.Helper()

	before := ""

	for range 20 {
		p, err := IssueBanter(v, nil, nil, before, DefaultLimits().Window)
		if err != nil {
			t.Fatal(err)
		}

		keys, sizes = append(keys, keysOf(p)...), append(sizes, len(p.Entries))

		if before = p.Before; before == "" {
			return keys, sizes
		}
	}

	t.Fatal("the pages never end")

	return nil, nil
}

// commentKeys are the keys of comments `from` down to `to`, newest first.
func commentKeys(from, to int) []string {
	var out []string
	for id := from; id >= to; id-- {
		out = append(out, fmt.Sprintf("comment:%d", id))
	}

	return out
}

func TestIssueBanterWindow(t *testing.T) {
	t.Parallel()

	v := &tracker.ItemView{}
	for i := range 50 {
		v.Comments = append(v.Comments, tracker.Comment{ID: int64(i + 1), At: int64(i + 1), Author: "user", Body: "x"})
	}

	first, err := IssueBanter(v, nil, nil, "", DefaultLimits().Window)
	if err != nil {
		t.Fatal(err)
	}

	if got := keysOf(first); !slices.Equal(got, commentKeys(50, 51-DefaultLimits().Window)) {
		t.Fatalf("first page %v, want the newest %d", got, DefaultLimits().Window)
	}

	cursor := fmt.Sprintf("%d:comment:%d", 51-DefaultLimits().Window, 51-DefaultLimits().Window)
	if got, want := [3]any{first.Total, first.Window, first.Before}, [3]any{50, DefaultLimits().Window, cursor}; got != want {
		t.Fatalf("first page total, window, cursor %v, want %v", got, want)
	}

	second, err := IssueBanter(v, nil, nil, first.Before, DefaultLimits().Window)
	if err != nil {
		t.Fatal(err)
	}

	if got := keysOf(second); !slices.Equal(got, commentKeys(50-DefaultLimits().Window, 51-2*DefaultLimits().Window)) || second.Total != 50 {
		t.Fatalf("second page %v of %d, want the next %d of 50", got, second.Total, DefaultLimits().Window)
	}

	keys, sizes := pagesOf(t, v)
	if !slices.Equal(sizes, []int{DefaultLimits().Window, DefaultLimits().Window, DefaultLimits().Window, DefaultLimits().Window, DefaultLimits().Window}) ||
		!slices.Equal(keys, commentKeys(50, 1)) {
		t.Fatalf("pages of %v hold %v, want every comment once", sizes, keys)
	}
}

func TestWindowRows(t *testing.T) {
	t.Parallel()

	rows := make([]SubscriptionRow, 0, 7)
	for id := int64(1); id <= 7; id++ {
		rows = append(rows, SubscriptionRow{ID: id})
	}

	for name, c := range map[string]struct {
		rows   []SubscriptionRow
		before string
		want   []int64
		next   string
	}{
		"newest page":      {rows, "", []int64{7, 6, 5}, "5:subscription:5"},
		"second page":      {rows, "5:subscription:5", []int64{4, 3, 2}, "2:subscription:2"},
		"last page":        {rows, "2:subscription:2", []int64{1}, ""},
		"a full last page": {rows[:3], "", []int64{3, 2, 1}, ""},
		"no rows":          {rows[:0], "", []int64{}, ""},
	} {
		page, next, err := windowRows(c.rows, c.before, 3, subscriptionEntry)

		ids := make([]int64, 0, len(page))
		for i := range page {
			ids = append(ids, page[i].ID)
		}

		if err != nil || page == nil || !slices.Equal(ids, c.want) || next != c.next {
			t.Errorf("%s: %v next %q %v, want %v next %q", name, ids, next, err, c.want, c.next)
		}
	}

	if _, _, err := windowRows(rows, "x", 3, subscriptionEntry); !errors.Is(err, errBanterCursor) {
		t.Errorf("a malformed cursor: %v, want errBanterCursor", err)
	}
}

func TestPartBanterFeed(t *testing.T) {
	t.Parallel()

	event := func(seq, at int64, kind, payload string) journal.Event {
		return journal.Event{Seq: seq, At: at, Kind: kind, Payload: json.RawMessage(payload)}
	}

	v := &tracker.ItemView{
		Kind:     tracker.KindPart,
		Comments: []tracker.Comment{{ID: 1, At: 100, Author: "user"}, {ID: 2, At: 200, Author: "foreman", Kind: tracker.CmtMerged}},
		Steps:    []tracker.Step{{ID: 5, Step: tracker.StepCode, Started: 30, Ended: 40}},
		Asks:     []tracker.Ask{{ID: 3, At: 50}},
		Events: []journal.Event{
			event(1, 60, tracker.EventComment, `{}`),
			event(2, 201, tracker.EventState, `{"from":"working","to":"merged","into":7}`),
			event(3, 70, tracker.EventState, `{"from":"new","to":"working"}`),
		},
	}

	p, err := IssueBanter(v, nil, nil, "", DefaultLimits().Window)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"comment:2", "comment:1", "event:3", "ask:3", "step:5"}
	if got := keysOf(p); !slices.Equal(got, want) || p.Total != len(want) {
		t.Fatalf("part banter %v of %d, want %v without the comment event and the merge echo", got, p.Total, want)
	}
}

func TestReviewBanterDropsUnchangedReview(t *testing.T) {
	t.Parallel()

	event := func(seq, at int64, payload string) journal.Event {
		return journal.Event{Seq: seq, At: at, Kind: tracker.EventReview, Payload: json.RawMessage(payload)}
	}

	v := &tracker.ItemView{
		Kind: tracker.KindReview,
		Events: []journal.Event{
			event(1, 10, `{"verdict":"approved"}`),
			event(2, 20, `{"verdict":"approved","unseen":3}`),
			event(3, 30, `{"verdict":"approved","draft":true}`),
		},
	}

	p, err := IssueBanter(v, nil, nil, "", DefaultLimits().Window)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"event:3", "event:1"}
	if got := keysOf(p); !slices.Equal(got, want) || p.Total != len(want) {
		t.Fatalf("review banter %v of %d, want %v without the unchanged review event", got, p.Total, want)
	}
}

func TestIssueBanterCursorTies(t *testing.T) {
	t.Parallel()

	v := &tracker.ItemView{}

	for i := range 25 {
		id := int64(i + 1)
		v.Comments = append(v.Comments, tracker.Comment{ID: id, At: 100, Author: "user"})
		v.Asks = append(v.Asks, tracker.Ask{ID: id, At: 100})
		v.Steps = append(v.Steps, tracker.Step{ID: id, Started: 100, Ended: 100, Step: tracker.StepCode})
	}

	keys, _ := pagesOf(t, v)

	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}

	if len(keys) != 75 || len(seen) != 75 {
		t.Fatalf("%d entries, %d distinct, want 75 of each", len(keys), len(seen))
	}

	if keys[0] != "step:25" || keys[74] != "ask:1" {
		t.Fatalf("ties run from %q to %q", keys[0], keys[74])
	}
}

func TestIssueBanterFilters(t *testing.T) {
	t.Parallel()

	event := func(seq, at int64, kind, payload string) journal.Event {
		return journal.Event{Seq: seq, At: at, Kind: kind, Payload: json.RawMessage(payload)}
	}

	v := &tracker.ItemView{
		Kind:     tracker.KindIssue,
		Comments: []tracker.Comment{{ID: 1, At: 100, Author: "user"}, {ID: 2, At: 200, Author: "steward", Kind: tracker.CmtMerged}},
		Steps: []tracker.Step{{ID: 1, Step: tracker.StepGroom, Started: 10}, {ID: 2, Step: tracker.StepGroom, Started: 10, Ended: 20},
			{ID: 3, Step: tracker.StepCode, Started: 30}},
		Asks: []tracker.Ask{{ID: 1, At: 40, AnswerKey: "Land", Answered: 50}, {ID: 2, At: 60, AnswerKey: tracker.AnswerClosed, Answered: 70},
			{ID: 3, At: 80}},
		Actions: []tracker.Action{{ID: 1, At: 90, State: "open"}, {ID: 2, At: 91, AnsweredAt: 95, State: "done"},
			{ID: 3, At: 92, AnsweredAt: 96, State: "done", Agent: "checker"}},
		Events: []journal.Event{
			event(1, 11, tracker.EventGroomed, `{"version":1}`),
			event(2, 12, tracker.EventDoc, `{"kind":"groom","version":1}`),
			event(3, 13, tracker.EventDoc, `{"kind":"result","version":1}`),
			event(4, 14, tracker.EventDoc, `{"kind":"plan","version":1}`),
			event(5, 201, tracker.EventState, `{"from":"working","to":"merged","into":7}`),
			event(6, 150, tracker.EventState, `{"from":"new","to":"working"}`),
			event(7, 500, tracker.EventState, `{"from":"working","to":"merged","into":8}`),
		},
		Calls: []journal.Event{event(8, 300, "call", `{}`)},
	}
	groom := []tracker.DocVersion{{Version: 1, At: 16, Body: json.RawMessage(`{"cause":"c","fix":[],"done_when":[]}`)},
		{Version: 2, At: 17, Body: json.RawMessage(`{"size":"S"}`)}}
	result := []tracker.DocVersion{{Version: 1, At: 18, Body: json.RawMessage(`{"lines":["a"]}`)}}

	var got []string

	total := 0

	for before, n := "", 0; n == 0 || before != ""; n++ {
		p, err := IssueBanter(v, groom, result, before, DefaultLimits().Window)
		if err != nil {
			t.Fatal(err)
		}

		got, total, before = append(got, keysOf(p)...), p.Total, p.Before
	}

	for _, k := range []string{"step:1", "event:1", "event:2", "event:3", "event:5", "ask-reply:2", "action:1", "action:3", "action-reply:3", "groom:2"} {
		if slices.Contains(got, k) {
			t.Errorf("%s is in the banter %v", k, got)
		}
	}

	for _, k := range []string{"step:2", "step:3", "event:4", "event:6", "event:7", "ask-reply:1", "ask:2", "comment:2", "action:2", "action-reply:2",
		"groom:1", "result:1", "call:8"} {
		if !slices.Contains(got, k) {
			t.Errorf("%s is missing from the banter %v", k, got)
		}
	}

	if total != len(got) {
		t.Errorf("total %d for %d entries", total, len(got))
	}
}

func TestAreaBanterOrder(t *testing.T) {
	t.Parallel()

	runs := []area.Run{{ID: 1, Started: 10}, {ID: 2, Started: 20}, {ID: 3, Started: 30}}
	msgs := []area.Message{{ID: 1, At: 9, Run: 1}, {ID: 2, At: 19, Run: 2}, {ID: 3, At: 30, Run: 3}}
	sent := []Said{{ID: 1, At: 15, Run: 1}, {ID: 2, At: 35, Run: 3}, {ID: 3, At: 36}}

	p, err := AreaBanter(runs, msgs, sent, 9, "", DefaultLimits().Window)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"said:3", "said:2", "run:3", "message:3", "run:2", "message:2", "said:1", "run:1", "message:1"}
	if got := keysOf(p); !slices.Equal(got, want) || p.Total != 9 {
		t.Fatalf("banter %v total %d, want %v of 9", got, p.Total, want)
	}

	if p.Before != "" {
		t.Errorf("a short page has the cursor %q", p.Before)
	}

	p, err = AreaBanter(runs, msgs, sent, 10, "30:run:3", DefaultLimits().Window)
	if err != nil || len(p.Entries) != 6 || p.Entries[0].Key != "message:3" {
		t.Fatalf("below run 3: %v, %v", keysOf(p), err)
	}

	if _, err = AreaBanter(nil, nil, nil, 0, "30:run", DefaultLimits().Window); err == nil {
		t.Error("a malformed cursor passed")
	}
}
