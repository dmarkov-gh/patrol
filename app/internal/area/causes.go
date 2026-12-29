package area

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/store"
)

// Cause is what started the runs of one agent: their kind and the kind of message they took.
type Cause struct {
	Day      string
	Area     string
	Kind     string
	Cause    string
	Runs     int
	Messages int
	Tokens   int
	// Noop and NoopTokens count the runs whose output carried no act, and their tokens.
	Noop       int
	NoopTokens int
}

// noop reports whether out did nothing: no action of any kind and only read or closed replies.
func noop(out *Output) bool {
	if len(out.Actions)+len(out.Issues)+len(out.Instructions)+len(out.AskOff)+len(out.Asks)+len(out.Checks)+
		len(out.Messages)+len(out.Deep)+len(out.Subscribe)+len(out.Unsubscribe)+len(out.Jobs)+len(out.Broken)+
		len(out.Triage)+len(out.Levels)+len(out.LandedChecked)+len(out.Tasks)+len(out.DeputyRechecked)+
		len(out.FindingClasses) > 0 {
		return false
	}

	for _, r := range out.Replies {
		if r.Verdict != bus.VerdictRead && r.Verdict != bus.VerdictClosed {
			return false
		}
	}

	return true
}

const (
	causeUser     = "user"
	causeNeedsYou = "needs-you"
	causeSage     = "sage"
	causeUnblock  = "unblock"
	causeCI       = "ci"
	causePatrol   = "patrol"
	causeSub      = "subscription"
	causeJob      = "job"
	causeOther    = "other"
)

// causeOrder ranks a message's class; a run takes the lowest-ranked class among its messages.
func causeOrder() []string {
	return []string{causeUser, causeNeedsYou, causeSage, causeUnblock, causeCI, causePatrol, causeSub, causeJob, causeOther}
}

// messageCause classes a message by its sender and text.
func messageCause(sender, body string) string {
	lower := strings.ToLower(body)

	switch {
	case sender == bus.SubscriberUser:
		return causeUser
	case sender == bus.SubAuthor:
		return causeSub
	case strings.HasPrefix(sender, bus.JobAuthorPrefix):
		return causeJob
	case sender != bus.SubscriberPatrol:
		return causeOther
	case strings.Contains(lower, "needs you"):
		return causeNeedsYou
	case strings.Contains(lower, "sage"):
		return causeSage
	case strings.Contains(lower, "unblock"):
		return causeUnblock
	case strings.Contains(lower, "ci ") || strings.Contains(lower, "pipeline"):
		return causeCI
	}

	return causePatrol
}

// classify is the lowest-ranked class among the messages run took, empty with none, and their count.
func classify(taken []bus.TakenMessage, run int64) (cause string, messages int) {
	order := causeOrder()
	best := len(order)

	for _, m := range taken {
		if m.Run != run || m.Sender == "" {
			continue
		}

		messages++
		best = min(best, slices.Index(order, messageCause(m.Sender, m.Body)))
	}

	if messages > 0 {
		cause = order[best]
	}

	return cause, messages
}

// Causes counts the runs started since by area, kind and the class of the messages they took, most tokens first. With
// a day location it also splits them by the day they started there, oldest day first.
func (r *Runs) Causes(ctx context.Context, since int64, day *time.Location) ([]*Cause, error) {
	type run struct {
		id, started int64
		area, kind  string
		tokens      int
		cause       string
		messages    int
		noop        bool
	}

	runs, err := store.All(ctx, r.DB, func(sc store.Scanner) (run, error) {
		var (
			x   run
			raw string
		)

		if serr := sc.Scan(&x.id, &x.started, &x.area, &x.kind, &x.tokens, &x.cause, &x.messages, &raw); serr != nil {
			return x, serr
		}

		var out Output

		x.noop = raw != "" && json.Unmarshal([]byte(raw), &out) == nil && noop(&out)

		return x, nil
	}, `SELECT id, started, area, kind, tokens, cause, messages, output FROM area_run WHERE started >= ?`, since)
	if err != nil {
		return nil, fmt.Errorf("area run causes: %w", err)
	}

	taken, err := bus.TakenSince(ctx, r.DB, since)
	if err != nil {
		return nil, fmt.Errorf("area run causes: %w", err)
	}

	sums := map[string]*Cause{}

	for _, x := range runs {
		cause, messages := x.cause, x.messages
		if cause == "" {
			cause, messages = classify(taken, x.id)
		}

		cause = cmp.Or(cause, "-")

		date := ""
		if day != nil {
			date = time.Unix(x.started, 0).In(day).Format(time.DateOnly)
		}

		key := date + "\x00" + x.area + "\x00" + x.kind + "\x00" + cause

		c := sums[key]
		if c == nil {
			c = &Cause{Day: date, Area: x.area, Kind: x.kind, Cause: cause}
			sums[key] = c
		}

		c.Runs++
		c.Messages += messages
		c.Tokens += x.tokens

		if x.noop {
			c.Noop++
			c.NoopTokens += x.tokens
		}
	}

	return slices.SortedFunc(maps.Values(sums), func(a, b *Cause) int {
		return cmp.Or(strings.Compare(a.Day, b.Day), b.Tokens-a.Tokens, cmp.Compare(b.Runs, a.Runs),
			strings.Compare(a.Area+a.Kind+a.Cause, b.Area+b.Kind+b.Cause))
	}), nil
}
