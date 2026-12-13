package dashboard

import (
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/session"
)

// Each row shows its latest event for a while; the sidebar carries only the rows it shows.
func TestNowLines(t *testing.T) {
	t.Parallel()

	b := newKeeper("")
	now := time.Now()

	b.PlayNow([]journal.Event{
		{Kind: "session.busy", At: now.Unix(), Task: "K-1", Session: "K-1:pay"},
		{Kind: "say", At: now.Unix(), Actor: "planner", Text: "go", Task: "K-1", Session: "K-1:pay"},
		{Kind: "item.state", At: now.Add(-time.Hour).Unix(), Item: 3},
	}, now)

	b.View(func(n *Board) {
		if n.Now["K-1"].Kind != "say" || n.Now["K-1:pay"].Text != "planner → K-1:pay: go" {
			t.Errorf("task and session keys: %+v", n.Now)
		}

		if _, ok := n.Now[nowSteward]; ok {
			t.Errorf("an hour-old line stayed: %+v", n.Now)
		}
	})

	b.Update(func(n *Board) {
		line := NowLine{Kind: "say", At: now.Unix()}
		n.Sessions = []session.Session{{Name: "K-1:pay", Kind: session.KindPlanner, Task: "K-1"},
			{Name: "chat-1", Kind: session.KindChat}, {Name: "chat-K-1", Kind: session.KindChat, Task: "K-1"}}
		n.Now["gone"], n.Now["chat-1"], n.Now["chat-K-1"] = line, line, line
	})

	b.View(func(n *Board) {
		s := sidebarOf(n)
		if _, ok := s.Now["chat-1"]; !ok || len(s.Now) != 1 || len(s.Sessions) != 1 {
			t.Errorf("sidebar now %+v of %+v, want only the chat without a task", s.Now, s.Sessions)
		}
	})
}
