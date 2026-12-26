package dashboard

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/store"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

var taskKeyRecipient = regexp.MustCompile(`^` + card.TaskKey + `$`)

// memberOf is the member whose Inbox a delivery to recipient belongs to: the agent of an agent, ask or item session,
// chat for a chat-KEY session, planner for a task key, else the recipient itself.
func memberOf(recipient string) string {
	parts := strings.Split(recipient, ":")

	switch {
	case len(parts) >= 3 && (parts[0] == "area" || parts[0] == "ask"):
		return parts[1]
	case len(parts) >= 4 && parts[0] == "item":
		return parts[2]
	case strings.HasPrefix(recipient, "chat-"):
		return "chat"
	case taskKeyRecipient.MatchString(recipient):
		return "planner"
	}

	return recipient
}

// DeliveryLog lists the deliveries; Limit is the attempts after which an open one is stuck, Now the clock (default time.Now).
type DeliveryLog struct {
	DB    store.Querier
	Limit int
	Now   func() time.Time
	Work  string
	// Settled is how far back the settled deliveries are listed and Live how long a read or failed one stays on the board;
	// zero takes the default.
	Settled, Live time.Duration
	// Held is why an open delivery waits, "" while it does not; nil for never.
	Held func(context.Context, *bus.OpenRow) string
}

// Deliveries are the open ones and, with f.Settled, those closed in the last day, oldest first; f.Runs adds steps and runs, newest first.
func (l DeliveryLog) Deliveries(ctx context.Context, f web.DeliveryFilter) ([]web.DeliveryRow, error) {
	bf := bus.DeliveryFilter{Kind: f.Kind, State: f.State, Item: f.Item}

	var since int64

	if f.Settled {
		now := time.Now
		if l.Now != nil {
			now = l.Now
		}

		since = now().Add(-cmp.Or(l.Settled, DefaultLimits().SettledWindow)).Unix()
		bf.SettledSince = since
	}

	list, err := bus.ListDeliveries(ctx, l.DB, bf)
	if err != nil {
		return nil, err
	}

	rows := make([]web.DeliveryRow, 0, len(list))

	for i := range list {
		e := &list[i]
		r := l.row(ctx, &e.OpenRow)

		if !matchMember(&r, f.Member) {
			continue
		}

		r.Kind, r.Reason, r.ClosedBy, r.Cause, r.Item = e.Kind, e.Reason, e.ClosedBy, cause(e), e.Item

		if e.Transport == bus.TransportRead && e.Reason == bus.ReasonCancelled {
			r.State = bus.ReasonCancelled
		}

		r.History = history(&e.OpenRow, r.Attempts)
		rows = append(rows, r)
	}

	if !f.Runs {
		return rows, nil
	}

	more, err := stepAndRunRows(ctx, l, f, since)
	if err != nil {
		return nil, err
	}

	rows = append(rows, more...)

	slices.Reverse(rows)
	slices.SortStableFunc(rows, func(a, b web.DeliveryRow) int { return cmp.Compare(b.At, a.At) })

	return rows, nil
}

const (
	sourceDelivery = "delivery"
	sourceStep     = "step"
	sourceRun      = "run"

	stateRunning = "running"
	stateStarted = "started"
	stateEnded   = "ended"
)

func matchMember(r *web.DeliveryRow, member string) bool {
	return member == "" || r.Member == member || r.Recipient == member
}

// stepsWanted is false for a filter step and run rows never match: an item's, or a kind other than step and run.
func stepsWanted(f *web.DeliveryFilter) bool {
	return f.Item == 0 && (f.Kind == "" || f.Kind == sourceStep || f.Kind == sourceRun)
}

// stepAndRunRows are the step and run rows that pass f, oldest first; since 0 keeps the open ones.
func stepAndRunRows(ctx context.Context, l DeliveryLog, f web.DeliveryFilter, since int64) ([]web.DeliveryRow, error) {
	if !stepsWanted(&f) {
		return nil, nil
	}

	steps, err := tracker.RecentSteps(ctx, l.DB, since)
	if err != nil {
		return nil, fmt.Errorf("deliveries: %w", err)
	}

	runs, err := area.RecentRuns(ctx, l.DB, since)
	if err != nil {
		return nil, fmt.Errorf("deliveries: %w", err)
	}

	taken, err := bus.TakenRuns(ctx, l.DB, since)
	if err != nil {
		return nil, fmt.Errorf("deliveries: %w", err)
	}

	var rows []web.DeliveryRow

	for i := range steps {
		rows = appendMatching(rows, stepRow(l.Work, &steps[i]), f)
	}

	for i := range runs {
		if !taken[runs[i].ID] {
			rows = appendMatching(rows, areaRunRow(&runs[i]), f)
		}
	}

	return rows, nil
}

func appendMatching(rows []web.DeliveryRow, r *web.DeliveryRow, f web.DeliveryFilter) []web.DeliveryRow {
	if (f.Kind != "" && f.Kind != r.Kind) || (f.State != "" && f.State != r.State) || !matchMember(r, f.Member) {
		return rows
	}

	return append(rows, *r)
}

func stepRow(work string, st *tracker.Step) *web.DeliveryRow {
	r := &web.DeliveryRow{ID: st.ID, Source: sourceStep, Kind: sourceStep, Sender: bus.SubscriberPatrol, Member: st.Role,
		Recipient: tracker.StepSession(st.Item, st.Role, st.ID), At: st.Started,
		Body: fmt.Sprintf("%s round %d · item #%d", st.Step, st.Round, st.Item),
		Log:  tracker.StepLog(work, st.Item, st.Attempt, st.Step, st.Round)}

	r.State, r.History = span(st.Started, st.Ended, st.Result)
	if st.Ended == 0 {
		r.Session = st.Session
	}

	return r
}

func areaRunRow(x *area.Run) *web.DeliveryRow {
	body := x.Kind
	if x.Head != "" {
		body += " · " + x.Head
	}

	r := &web.DeliveryRow{ID: x.ID, Source: sourceRun, Kind: sourceRun, Sender: bus.SubscriberPatrol, Member: x.Area, Recipient: x.Area,
		Body: body, At: x.Started}

	r.State, r.History = span(x.Started, x.Ended, x.Result)
	if x.Ended == 0 {
		r.Session = x.Session
	}

	return r
}

// span is the state of a step or run, running or its result, and its history: started, then ended.
func span(started, ended int64, result string) (string, []web.DeliveryStep) {
	if ended == 0 {
		return stateRunning, []web.DeliveryStep{{At: started, State: stateStarted}}
	}

	if result == "" {
		result = stateEnded
	}

	return result, []web.DeliveryStep{{At: started, State: stateStarted}, {At: ended, State: stateEnded}}
}

// LiveDeliveries is the board's open deliveries due now and those ended within the live window, not for the user, oldest first,
// without history.
func (l DeliveryLog) LiveDeliveries(ctx context.Context) ([]web.DeliveryRow, error) {
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}

	live, err := bus.LiveRows(ctx, l.DB, now().Add(-cmp.Or(l.Live, DefaultLimits().LiveResult)).Unix())
	if err != nil {
		return nil, fmt.Errorf("live deliveries: %w", err)
	}

	rows := make([]web.DeliveryRow, 0, len(live))

	for i := range live {
		if live[i].Recipient == "user" {
			continue
		}

		r := l.row(ctx, &live[i])

		switch live[i].Transport {
		case bus.TransportRead:
			r.Ended = live[i].ReadAt
		case bus.TransportFailed:
			r.Ended = live[i].FailedAt
		}

		rows = append(rows, r)
	}

	return rows, nil
}

func (l DeliveryLog) row(ctx context.Context, o *bus.OpenRow) web.DeliveryRow {
	r := web.DeliveryRow{ID: o.ID, Source: sourceDelivery, Recipient: o.Recipient, Channel: o.Channel, Transport: o.Transport,
		State: o.Transport, Conversation: o.Conversation, Sender: o.Sender, Body: o.Body, Blocks: o.Blocks, Expects: o.Expects, At: o.At,
		NotBefore: o.NotBefore, Attempts: int(o.Attempts), Limit: l.Limit, History: []web.DeliveryStep{}}
	r.Stuck = l.Limit > 0 && r.Attempts >= l.Limit && (o.Transport == bus.TransportQueued || o.Transport == bus.TransportDelivered)
	r.Member = memberOf(r.Recipient)

	if l.Held != nil {
		r.Held = l.Held(ctx, o)
	}

	return r
}

// causeEvent is the Kind of a DeliveryCause that is an event.
const causeEvent = "event"

// cause is the event, subscription, command delivery or step behind e, in that order; nil for none.
func cause(e *bus.DeliveryEntry) *web.DeliveryCause {
	switch {
	case e.CauseEvent > 0:
		return &web.DeliveryCause{Kind: causeEvent, ID: e.CauseEvent, Label: e.EventKind, Item: e.EventItem,
			ItemKind: e.EventItemKind, Task: e.EventTask, Subscription: e.CauseSubscription}
	case e.CauseSubscription > 0:
		return &web.DeliveryCause{Kind: bus.SubAuthor, ID: e.CauseSubscription}
	case e.CauseDelivery > 0:
		return &web.DeliveryCause{Kind: "command", ID: e.CauseDelivery}
	case e.CauseStep > 0:
		return &web.DeliveryCause{Kind: "step", ID: e.CauseStep, Item: e.Item}
	}

	return nil
}

// history is the row's transitions by time: queued at its start, then each of its other times that is set, the attempts on the last.
func history(o *bus.OpenRow, attempts int) []web.DeliveryStep {
	steps := []web.DeliveryStep{{At: o.At, State: "queued"}}

	for _, t := range []struct {
		state string
		at    int64
	}{{"delivered", o.DeliveredAt}, {"read", o.ReadAt}, {"answered", o.AnsweredAt}, {"closed", o.ClosedAt}, {"failed", o.FailedAt}} {
		if t.at > 0 {
			steps = append(steps, web.DeliveryStep{At: t.at, State: t.state})
		}
	}

	slices.SortStableFunc(steps, func(a, b web.DeliveryStep) int { return cmp.Compare(a.At, b.At) })

	steps[len(steps)-1].Attempts = attempts

	return steps
}
