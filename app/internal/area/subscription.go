package area

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"patrol/internal/bus"
	"patrol/internal/store"
)

// Subscription is the open subscription of agent that w asks for; a bad delay or time, or an at or expiry past now, is refused.
func (w *SubscribeRequest) Subscription(agent string, now time.Time) (*bus.Subscription, error) {
	s := &bus.Subscription{Subscriber: agent, Kind: w.Kind, Item: w.Item, Task: w.Task, Match: w.Match, Text: w.Text,
		Standing: w.Standing}

	if w.Delay != "" {
		d, err := time.ParseDuration(w.Delay)
		if err != nil {
			return nil, fmt.Errorf("%w: delay: %w", bus.ErrSubscription, err)
		}

		s.Delay = d
	}

	if w.At != "" {
		at, err := time.Parse(time.RFC3339, w.At)
		if err != nil {
			return nil, fmt.Errorf("%w: at: %w", bus.ErrSubscription, err)
		}

		if !at.After(now) {
			return nil, fmt.Errorf("%w: at %s is not in the future", bus.ErrSubscription, w.At)
		}

		s.At = at.Unix()
	}

	if w.Expires != "" {
		expires, err := time.Parse(time.RFC3339, w.Expires)
		if err != nil {
			return nil, fmt.Errorf("%w: expires: %w", bus.ErrSubscription, err)
		}

		if !expires.After(now) {
			return nil, fmt.Errorf("%w: expires %s is not in the future", bus.ErrSubscription, w.Expires)
		}

		s.ExpiresAt = expires.Unix()
	}

	if err := s.Check(); err != nil {
		return nil, err
	}

	return s, nil
}

// handlerCheckEvent names the `patrol` handler of the events checks wait for.
const handlerCheckEvent = "check-event"

// Bus is the subscription store of r: its DB, clock and `patrol` handlers, asking the user through the agent's deduping ask.
func (r *Runs) Bus() *bus.Subs {
	handlers := map[string]bus.Handler{handlerCheckEvent: r.onCheckEvent}
	maps.Copy(handlers, r.Handlers)

	return &bus.Subs{DB: r.DB, Now: r.Now, Handlers: handlers, AskUser: askUser, FailLimit: r.FailLimit, OnFailed: r.OnFailed,
		Published: r.Published}
}

func askUser(ctx context.Context, q store.Querier, a bus.UserAsk) error {
	_, err := addBoundAsk(ctx, q, a.At, bus.SubAuthor, 0, 0, "", "", nil, &Ask{Text: a.Body},
		askHold{notBefore: a.NotBefore, causeSubscription: a.Subscription})
	if errors.Is(err, ErrDuplicateAsk) {
		return nil
	}

	return err
}
