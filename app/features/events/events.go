// Package events is the events feature: the journal, its prune, the board's publish loop, the command inbox and the Now lines.
package events

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/bus"
	"patrol/sdk/journal"
	"patrol/sdk/page"
	"patrol/sdk/store"
)

// Name is the events feature.
const Name = "events"

// The reclaim class of the feature.
const classJournal = "journal"

const (
	nowWatch    = 500 * time.Millisecond
	nowBatch    = 200
	routePatrol = "patrol"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 50

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		Class:     sdk.ClassCore,
		What:      "The journal and what reads it: the board description, dropped commands and the pruning of old events",
		Icon:      sdk.IconScrollText,
		Publishes: sdk.Kinds("events.pruned", "act.*"),
		Settings:  []string{"journal_keep", "chatter_keep"},
		Pages:     []string{"events"},
		Grants: []sdk.Grant{{Verb: "log", To: []string{
			sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession), sdk.GrantSeat("coder", Name),
			sdk.GrantSeat("lead", Name), sdk.GrantSeat("steward", Name), sdk.GrantSeat("architect", Name),
		}}},
		Seats: []sdk.Seat{
			{Agent: "architect"}, {Agent: "coder"}, {Agent: "lead"}, {Agent: "steward"},
		},
	}
}

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
	bus.Inbox
	store.Pruner
}

// Config is what the module reads of the site: the journal's keeps (0: defaults).
type Config struct {
	JournalKeep, ChatterKeep time.Duration
}

const defaultChatterKeep = 14 * 24 * time.Hour

// Events is the module over h.
type Events struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *Events { return &Events{h: h, c: c} }

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Declaration is the module with no run bound; the core's job order places its jobs.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			job(&sdk.JobSpec{ID: JobJournalPrune, Rank: 210, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Journal prune",
				Does:  []string{"drops old chatter", "drops lines past their keep"}}),
			job(&sdk.JobSpec{ID: JobPublish, Rank: 370, Class: sdk.JobClassLoop, Label: "Publish",
				Does: []string{"writes the board description", "beats while the board is idle"}}),
			job(&sdk.JobSpec{ID: JobInbox, Rank: 380, Class: sdk.JobClassLoop, Label: "Inbox",
				Does: []string{"reads dropped commands", "runs them as the terminal would"}}),
			job(&sdk.JobSpec{ID: JobJournal, Rank: 400, Class: sdk.JobClassLoop, Label: "Journal",
				Does: []string{"plays the journal", "fills the Now lines"}}),
		},
		Reclaim: []sdk.Reclaim{
			{Class: classJournal, What: "journal lines past their keep", Owns: sdk.Owned{Tables: []string{"event"}}},
		},
		Sections: []sdk.BoardSection{
			{Key: "changes", Routes: []string{routePatrol}, Kinds: []string{"item.*"}, KindsFrom: page.FeedKinds},
			{Key: keyOutcomes, Routes: []string{sdk.AllRoutes, "pocket"}, Kinds: []string{kindsAct}, View: []Outcome(nil)},
		},
	}
}

// The board key of the page commands' outcomes and the journal kinds that hold them.
const (
	keyOutcomes = "outcomes"
	kindsAct    = "act.*"
	actPrefix   = "act."
	actOK       = "ok"
)

// The outcomes the board keeps: the newest, within a window.
const (
	outcomeLimit  = 50
	outcomeWindow = 10 * time.Minute
)

// outcomes are the page commands' outcomes of the newest act events since the window before now, oldest first.
func outcomes(ctx context.Context, db store.Querier, now time.Time) ([]Outcome, error) {
	list, err := journal.List(ctx, db, &journal.Query{KindPrefixes: []string{actPrefix}, Limit: outcomeLimit, Newest: true})
	if err != nil {
		return nil, err
	}

	out := []Outcome{}
	since := now.Add(-outcomeWindow).Unix()

	for i := range list {
		var p struct {
			ID      string `json:"id"`
			Target  string `json:"target"`
			Outcome string `json:"outcome"`
		}

		if list[i].At < since || json.Unmarshal(list[i].Payload, &p) != nil || p.ID == "" {
			continue
		}

		o := Outcome{ID: p.ID, Cmd: strings.TrimPrefix(list[i].Kind, actPrefix), Target: p.Target, OK: p.Outcome == actOK, At: list[i].At}
		if !o.OK {
			o.Error = p.Outcome
		}

		out = append(out, o)
	}

	return out, nil
}

// Module is Declaration with the runs and the journal class set.
func (e *Events) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		JobJournalPrune: func(ctx context.Context) error { return e.h.Prune(ctx, Name) },
		JobPublish: func(ctx context.Context) error {
			e.h.Board().Publish(ctx)

			return nil
		},
		JobInbox: func(ctx context.Context) error {
			e.h.Inbox(ctx)

			return nil
		},
		JobJournal: func(ctx context.Context) error {
			e.play(ctx)

			return nil
		},
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	m.Reclaim[0].Keep = e.c.JournalKeep
	m.Sections[1].Build = func(ctx context.Context) (any, error) { return outcomes(ctx, e.h.Store(Name).Read(), time.Now()) }

	chatter := cmp.Or(e.c.ChatterKeep, defaultChatterKeep)

	m.Reclaim[0].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := journal.Stale(ctx, e.h.Store(Name).Read(), now, keep, chatter, bus.Unpassed)

		return sdk.Held{Count: int(n)}, err
	}
	m.Reclaim[0].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := journal.Prune(ctx, e.h.Store(Name).Write(), now, keep, chatter, bus.Unpassed)

		return sdk.SweepText(int(n), "old journal lines"), err
	}

	return m
}

// play plays the journal into the board's Now lines until ctx ends, so every row says what it does while it does it.
func (e *Events) play(ctx context.Context) {
	seq, _ := journal.Last(ctx, e.h.Store(Name).Read())
	calls, _ := journal.LastCall(ctx, e.h.Store(Name).Read())

	tick := time.NewTicker(nowWatch)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}

		list, err := journal.List(ctx, e.h.Store(Name).Read(), &journal.Query{After: seq, Limit: nowBatch})
		if err != nil {
			continue
		}

		if len(list) > 0 {
			seq = list[len(list)-1].Seq
		}

		// A call that is no journal row still shows on its session's Now line.
		if played, last, cerr := journal.CallEvents(ctx, e.h.Store(Name).Read(), calls, nowBatch); cerr == nil && len(played) > 0 {
			calls = last

			list = append(list, played...)

			slices.SortStableFunc(list, func(a, b journal.Event) int { return cmp.Compare(a.At, b.At) })
		}

		e.runDelivery(list)
		e.h.Board().PlayNow(list, time.Now())
	}
}

// runDelivery runs the jobs that deliver the messages list says were queued, once each.
func (e *Events) runDelivery(list []journal.Event) {
	if ids := deliveryJobs(list); len(ids) > 0 {
		e.h.RunNow(ids...)
	}
}

// deliveryJobs names the job of each channel a queued message in list is on: run → areas, session → sessions.
func deliveryJobs(list []journal.Event) []string {
	var ids []string

	for i := range list {
		if list[i].Kind != journal.Say && list[i].Kind != journal.SayQueued {
			continue
		}

		var p struct {
			Channel string `json:"channel"`
		}
		if json.Unmarshal(list[i].Payload, &p) != nil {
			continue
		}

		id := ""

		switch p.Channel {
		case "run":
			id = sdk.JobAreas
		case "session":
			id = sdk.JobSessionUpkeep
		}

		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	return ids
}
