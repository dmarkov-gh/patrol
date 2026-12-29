package tracker

import (
	"context"
	"fmt"

	"patrol/internal/journal"
	"patrol/internal/store"
)

// The states of an issue's live page; LiveAsked is only an event's: the user asked for the page.
const (
	LiveUp       = "up"
	LiveStarting = "starting"
	LiveDown     = "down"
	LiveFailed   = "failed"
	LiveAsked    = "asked"
)

// LivePage is an issue's live page as the board shows it; Reason is why it is down or failed.
type LivePage struct {
	State  string `json:"state"`
	URL    string `json:"url,omitempty"` // while it is up
	Reason string `json:"reason,omitempty"`
}

// LivePage journals a change of the item's live page.
func (s *Store) LivePage(ctx context.Context, item int64, state, reason string) error {
	actor := RolePatrol
	if state == LiveAsked {
		actor = AuthorUser
	}

	_, err := journal.Record(ctx, s.db, &journal.Event{At: s.now().Unix(), Kind: EventLivePage, Actor: actor, Item: item,
		Text: reason, Payload: journal.JSON(LivePage{State: state})})
	if err != nil {
		return fmt.Errorf("live page of %d: %w", item, err)
	}

	return nil
}

// LivePageAsks is when the user last asked for the live page of each of the items; one never asked for is absent.
func (s *Store) LivePageAsks(ctx context.Context, items []int64) (map[int64]int64, error) {
	if len(items) == 0 {
		return map[int64]int64{}, nil
	}

	args := []any{EventLivePage, LiveAsked}
	for _, id := range items {
		args = append(args, id)
	}

	type ask struct{ item, at int64 }

	scan := func(r store.Scanner) (a ask, err error) { return a, r.Scan(&a.item, &a.at) }

	asks, err := store.All(ctx, s.db, scan, `SELECT item, max(at) FROM event WHERE kind = ? AND payload ->> 'state' = ?
		AND item IN (`+marks(len(items))+`) GROUP BY item`, args...)
	if err != nil {
		return nil, fmt.Errorf("live page asks: %w", err)
	}

	out := make(map[int64]int64, len(asks))
	for _, a := range asks {
		out[a.item] = a.at
	}

	return out, nil
}
