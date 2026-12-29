package tracker

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	watchRunes   = 200
	watchLongRun = 40 * time.Minute
	watchStale   = time.Hour
	watchRunning = "running"
)

type (
	// Watch is the steward's issue queue at one moment; no section is nil.
	Watch struct {
		Asks      []WatchAsk       `json:"asks"`
		Counts    map[State]int    `json:"counts"`
		Working   []WatchGroup     `json:"working"`
		Attention []WatchAttention `json:"attention"`
		NeedsYou  []WatchProblem   `json:"needs_you"`
		Stale     []WatchNew       `json:"stale"`
		Comments  []WatchComment   `json:"comments"`
	}

	// WatchAsk is an open question, its text cut short.
	WatchAsk struct {
		ID      int64         `json:"id"`
		Item    int64         `json:"item"`
		State   State         `json:"state"`
		Title   string        `json:"title"`
		Text    string        `json:"text"`
		Options []WatchOption `json:"options"`
	}

	WatchOption struct {
		Key      string `json:"key"`
		Action   string `json:"action"`
		Switch   bool   `json:"switch"`
		On       bool   `json:"on"`
		Required bool   `json:"required"`
	}

	// WatchGroup counts working issues by their newest step; Step and Result are "" for those without one.
	WatchGroup struct {
		Step    string `json:"step"`
		Result  string `json:"result"`
		Count   int    `json:"count"`
		Minutes int64  `json:"minutes"`
	}

	// WatchAttention is an issue that needs a look; Reason is set for a stalled one, Minutes then its idle time.
	WatchAttention struct {
		Item    int64  `json:"item"`
		Run     Run    `json:"run"`
		Step    string `json:"step"`
		Result  string `json:"result"`
		Minutes int64  `json:"minutes"`
		Reason  string `json:"reason,omitempty"`
	}

	WatchProblem struct {
		Item    int64  `json:"item"`
		Minutes int64  `json:"minutes"`
		Text    string `json:"text"`
		At      int64  `json:"-"`
	}

	// WatchNew is an issue long in new: At its last move into new, else its creation, Minutes the age since At.
	WatchNew struct {
		Item    int64 `json:"item"`
		Minutes int64 `json:"minutes"`
		At      int64 `json:"-"`
	}

	WatchComment struct {
		ID      int64  `json:"id"`
		Item    int64  `json:"item"`
		State   State  `json:"state"`
		Minutes int64  `json:"minutes"`
		Text    string `json:"text"`
	}
)

// Watch reads the unsettled issues as of now; it writes nothing.
func (s *Store) Watch(ctx context.Context, now time.Time) (Watch, error) {
	w := Watch{Asks: []WatchAsk{}, Counts: map[State]int{}, Working: []WatchGroup{}, Attention: []WatchAttention{},
		NeedsYou: []WatchProblem{}, Stale: []WatchNew{}, Comments: []WatchComment{}}

	items, err := s.List(ctx, Filter{Kinds: []Kind{KindIssue}, States: OpenStates()})
	if err != nil {
		return w, err
	}

	groups := map[[2]string]WatchGroup{}

	for k := range items {
		i := &items[k]
		w.Counts[i.State]++

		if terr := s.watchTalk(ctx, &w, i, now); terr != nil {
			return w, terr
		}

		if nerr := s.watchNew(ctx, &w, i, now); nerr != nil {
			return w, nerr
		}

		if i.State != StateWorking {
			continue
		}

		if serr := s.watchStep(ctx, &w, groups, i, now); serr != nil {
			return w, serr
		}
	}

	w.Working = slices.AppendSeq(w.Working, maps.Values(groups))
	slices.SortFunc(w.Working, func(a, b WatchGroup) int {
		return cmp.Or(cmp.Compare(a.Step, b.Step), cmp.Compare(a.Result, b.Result))
	})

	stuck, err := s.stuck(ctx, s.db)
	if err != nil {
		return w, err
	}

	for _, si := range stuck {
		w.NeedsYou = append(w.NeedsYou,
			WatchProblem{Item: si.id, Minutes: minutesSince(now, si.at), Text: si.texts[0], At: si.at})
	}

	return w, nil
}

// watchNew adds an issue long in new to Stale.
func (s *Store) watchNew(ctx context.Context, w *Watch, i *Item, now time.Time) error {
	if i.State != StateNew {
		return nil
	}

	var at int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(at), 0) FROM event WHERE item = ? AND kind = ?
		AND payload ->> 'to' = ? AND payload ->> 'from' <> ?`, i.ID, EventState, StateNew, StateNew).Scan(&at)
	if err != nil {
		return fmt.Errorf("item %d in new: %w", i.ID, err)
	}

	at = cmp.Or(at, i.Created)
	if now.Sub(time.Unix(at, 0)) > watchStale {
		w.Stale = append(w.Stale, WatchNew{Item: i.ID, Minutes: minutesSince(now, at), At: at})
	}

	return nil
}

// watchTalk adds the issue's open asks and unanswered user comments.
func (s *Store) watchTalk(ctx context.Context, w *Watch, i *Item, now time.Time) error {
	asks, err := s.Asks(ctx, i.ID)
	if err != nil {
		return err
	}

	for k := range asks {
		a := &asks[k]
		if a.Answered != 0 {
			continue
		}

		text := []rune(a.Question)
		row := WatchAsk{ID: a.ID, Item: i.ID, State: i.State, Title: i.Title,
			Text: string(text[:min(len(text), watchRunes)]), Options: []WatchOption{}}

		for n := range a.Options {
			o := &a.Options[n]
			row.Options = append(row.Options,
				WatchOption{Key: o.Key, Action: o.Action, Switch: o.Switch, On: o.On, Required: o.Required})
		}

		w.Asks = append(w.Asks, row)
	}

	cs, err := s.Comments(ctx, i.ID)
	if err != nil {
		return err
	}

	for _, c := range Unanswered(cs) {
		w.Comments = append(w.Comments,
			WatchComment{ID: c.ID, Item: i.ID, State: i.State, Minutes: minutesSince(now, c.At), Text: c.Body})
	}

	return nil
}

// watchStep adds a working issue to its newest step's group and, when it needs attention, to Attention.
func (s *Store) watchStep(ctx context.Context, w *Watch, groups map[[2]string]WatchGroup, i *Item, now time.Time) error {
	steps, err := s.Steps(ctx, i.ID, 0)
	if err != nil {
		return fmt.Errorf("steps of #%d: %w", i.ID, err)
	}

	row := WatchAttention{Item: i.ID, Run: i.Run}
	long := false

	if len(steps) > 0 {
		last := &steps[len(steps)-1]
		row.Step, row.Result = last.Step, last.Result
		since := last.Ended

		if last.Ended == 0 {
			row.Result, since = watchRunning, last.Started
			long = now.Sub(time.Unix(since, 0)) > cmp.Or(s.watchLong, watchLongRun)
		}

		row.Minutes = minutesSince(now, since)
	}

	key := [2]string{row.Step, row.Result}
	g := groups[key]
	g.Step, g.Result, g.Count, g.Minutes = row.Step, row.Result, g.Count+1, max(g.Minutes, row.Minutes)
	groups[key] = g

	stall, err := s.Stalled(ctx, i, steps, now)
	if err != nil {
		return err
	}

	if stall != nil {
		row.Reason, row.Minutes = stall.Reason, minutesSince(now, stall.Since)
	}

	if i.Run == RunStop || row.Result == ResBlocked || row.Result == ResQuestion || long || stall != nil {
		w.Attention = append(w.Attention, row)
	}

	return nil
}

func minutesSince(now time.Time, at int64) int64 {
	return int64(now.Sub(time.Unix(at, 0)) / time.Minute)
}

// AskByID is the item ask of the id; ErrNoAsk for an unknown id, a task question and an expert call.
func (s *Store) AskByID(ctx context.Context, id int64) (Ask, error) {
	item, err := s.AskItem(ctx, id)
	if err != nil {
		return Ask{}, err
	}

	asks, err := s.Asks(ctx, item)
	if err != nil {
		return Ask{}, err
	}

	k := slices.IndexFunc(asks, func(a Ask) bool { return a.ID == id })
	if k < 0 {
		return Ask{}, fmt.Errorf("%w %d", ErrNoAsk, id)
	}

	return asks[k], nil
}
