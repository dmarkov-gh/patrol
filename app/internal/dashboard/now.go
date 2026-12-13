package dashboard

import (
	"time"

	"patrol/internal/journal"
)

const (
	nowSteward = "steward"
)

// NowLine is what a row did last, as the sidebar shows it under the row.
type NowLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// PlayNow sets each row key's line from events and drops the stale ones; the board changes only when a line does.
func (b *Keeper) PlayNow(events []journal.Event, now time.Time) {
	stale := false

	b.View(func(n *Board) {
		for _, l := range n.Now {
			if now.Unix()-l.At > int64(b.lim.NowKept/time.Second) {
				stale = true
			}
		}
	})

	if len(events) == 0 && !stale {
		return
	}

	b.Update(func(n *Board) {
		if n.Now == nil {
			n.Now = map[string]NowLine{}
		}

		for k := range events {
			e := &events[k]
			for _, key := range nowKeys(e) {
				n.Now[key] = NowLine{Kind: e.Kind, Text: journal.Line(e), At: e.At}
			}
		}

		for key, l := range n.Now {
			if now.Unix()-l.At > int64(b.lim.NowKept/time.Second) {
				delete(n.Now, key)
			}
		}
	})
}

// nowKeys are the sidebar row keys an event shows under.
func nowKeys(e *journal.Event) []string {
	var out []string

	if e.Task != "" {
		out = append(out, e.Task)
	}

	if e.Item != 0 {
		out = append(out, nowSteward)
	}

	if e.Session != "" && e.Session != e.Task {
		out = append(out, e.Session)
	}

	return out
}
