package dashboard

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/store"
	"patrol/internal/web"
)

// firingsPer is how many of its newest deliveries a subscription row lists.
const firingsPer = 20

// SubscriptionLog lists the subscriptions; Now is the clock (default time.Now).
type SubscriptionLog struct {
	DB  store.Querier
	Now func() time.Time
	// Closed is how far back the closed subscriptions are listed; zero takes the default.
	Closed time.Duration
}

// Subscriptions are the open and failed subscriptions and those closed in the last day, newest first.
func (l SubscriptionLog) Subscriptions(ctx context.Context) ([]web.SubscriptionRow, error) {
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}

	list, err := bus.ListSubscriptions(ctx, l.DB, now().Add(-cmp.Or(l.Closed, DefaultLimits().ClosedWindow)).Unix())
	if err != nil {
		return nil, err
	}

	ids := make([]int64, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}

	firings, err := bus.ListFirings(ctx, l.DB, ids, firingsPer)
	if err != nil {
		return nil, err
	}

	rows := make([]web.SubscriptionRow, len(list))

	for i := range list {
		s := &list[i]
		rows[i] = web.SubscriptionRow{ID: s.ID, Subscriber: s.Subscriber, Filter: filterText(s), State: s.State, Reason: s.Reason,
			Standing: s.Standing, Fixed: s.Fixed, Created: s.Created, ClosedAt: s.ClosedAt, FiredCount: s.FiredCount,
			LastFiredAt: s.LastFiredAt, Failures: s.Failures, Kind: s.Kind, Item: s.Item, Task: s.Task, Match: s.Match,
			At: s.At, Due: s.Due, ExpiresAt: s.ExpiresAt, Text: s.Text, Firings: firingRows(firings[s.ID])}

		if s.Delay > 0 {
			rows[i].Delay = s.Delay.String()
		}
	}

	return rows, nil
}

func firingRows(list []bus.Firing) []web.SubscriptionFiring {
	if len(list) == 0 {
		return nil
	}

	out := make([]web.SubscriptionFiring, len(list))

	for i := range list {
		f := &list[i]
		out[i] = web.SubscriptionFiring{Delivery: f.Delivery, At: f.At, State: f.State}

		if f.Event > 0 {
			out[i].Event = &web.DeliveryCause{Kind: causeEvent, ID: f.Event, Label: f.EventKind, Item: f.EventItem,
				ItemKind: f.EventItemKind, Task: f.EventTask}
		}
	}

	return out
}

// filterText is what s listens for: its kind, item, task, payload match and delay, or the time it fires.
func filterText(s *bus.Subscription) string {
	var parts []string

	if s.Kind != "" {
		parts = append(parts, s.Kind)
	}

	if s.Item != 0 {
		parts = append(parts, "item "+strconv.FormatInt(s.Item, 10))
	}

	if s.Task != "" {
		parts = append(parts, "task "+s.Task)
	}

	for _, k := range slices.Sorted(maps.Keys(s.Match)) {
		parts = append(parts, k+"="+strings.Join(s.Match[k], "|"))
	}

	if s.Delay > 0 {
		parts = append(parts, "delay "+s.Delay.String())
	}

	if s.At > 0 {
		parts = append(parts, "at "+time.Unix(s.At, 0).UTC().Format(time.RFC3339))
	}

	return strings.Join(parts, " ")
}
