package tracker

import (
	"cmp"
	"context"
	"fmt"
)

// Usage is what the steps of one stage, role or model took.
type Usage struct {
	Steps   int `json:"steps"`
	Tokens  int `json:"tokens"`
	Minutes int `json:"minutes"`
}

func (u *Usage) add(o Usage) {
	u.Steps += o.Steps
	u.Tokens += o.Tokens
	u.Minutes += o.Minutes
}

// RuleCite is the design findings citing one rule: their count, and the newest's time, event and item.
type RuleCite struct {
	Rule  string `json:"rule"`
	Cites int    `json:"cites"`
	Last  int64  `json:"last"`
	Seq   int64  `json:"seq"`
	Item  int64  `json:"item"`
}

// AskWait is how long an ask waited for its answer; an open ask waits up to now.
type AskWait struct {
	ID   int64 `json:"id"`
	At   int64 `json:"at"`
	Wait int64 `json:"wait"`
	Open bool  `json:"open,omitempty"`
}

// Stats is what an item's steps, asks and state changes add up to; the summed Stats of a period has Item 0.
type Stats struct {
	Item     int64 `json:"item,omitempty"`
	Attempts int   `json:"attempts"`
	// Stages holds a stage's steps, which are its rounds, and its cost.
	Stages map[string]Usage `json:"stages"`
	Rounds int              `json:"rounds"`
	// Findings are the findings the review and design steps kept.
	Findings map[string]int `json:"findings"`
	// Changes are the answers that sent the item back to work: a rework or a reply.
	Changes int `json:"changes"`
	// States is the seconds spent in each state.
	States map[string]int64 `json:"states"`
	Asked  int              `json:"asked"`
	Asks   []AskWait        `json:"asks,omitempty"`
	// Wait is the seconds the user's asks waited, summed.
	Wait int64 `json:"wait"`
	// Current and Since, set on a card only, name the open state it left out of States; the open ask is left out of Wait.
	Current State            `json:"current,omitempty"`
	Since   int64            `json:"since,omitempty"`
	Tokens  int              `json:"tokens"`
	Minutes int              `json:"minutes"`
	Roles   map[string]Usage `json:"roles"`
	Models  map[string]Usage `json:"models"`
	// Experts are the expert calls made on the item by agent, outside Tokens and Minutes.
	Experts map[string]Usage `json:"experts"`
}

func newStats() Stats {
	return Stats{Stages: map[string]Usage{}, Findings: map[string]int{}, States: map[string]int64{},
		Roles: map[string]Usage{}, Models: map[string]Usage{}, Experts: map[string]Usage{}}
}

// Stats is the stats of each item, in the order of ids, counting an open state and an open ask up to now.
func (s *Store) Stats(ctx context.Context, ids ...int64) ([]Stats, error) {
	out := make([]Stats, 0, len(ids))

	for _, id := range ids {
		i, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}

		steps, err := s.AllSteps(ctx, id)
		if err != nil {
			return nil, err
		}

		asks, err := s.Asks(ctx, id)
		if err != nil {
			return nil, err
		}

		rows, err := s.statRows(ctx, id, idSet{})
		if err != nil {
			return nil, err
		}

		out = append(out, tally(&i, steps, asks, rows[id], s.now().Unix()))
	}

	return out, nil
}

// TaskExperts sums by agent the expert calls made on the task outside any item; an item's calls are in its Stats.
func (s *Store) TaskExperts(ctx context.Context, task string) (map[string]Usage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT coalesce(payload ->> 'agent', ''), coalesce(payload ->> 'tokens', 0),
		coalesce(payload ->> 'minutes', 0) FROM event WHERE kind = ? AND task = ? AND item = 0 ORDER BY seq`, EventExpert, task)
	if err != nil {
		return nil, fmt.Errorf("task experts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]Usage{}

	for rows.Next() {
		var (
			agent           string
			tokens, minutes int
		)

		if err = rows.Scan(&agent, &tokens, &minutes); err != nil {
			return nil, fmt.Errorf("task experts: %w", err)
		}

		addUsage(out, agent, Usage{Steps: 1, Tokens: tokens, Minutes: minutes})
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("task experts: %w", err)
	}

	return out, nil
}

// statRow is a state, answer or expert call row of the feed.
type statRow struct {
	kind, action, agent string
	to                  State
	at                  int64
	tokens, minutes     int
}

// statsQuery reads the stat rows of the items the filter keeps.
func statsQuery(kindColumn, filter string) string {
	return `SELECT item, kind, at, coalesce(payload ->> 'to', ''), coalesce(payload ->> 'action', ''),
		coalesce(payload ->> 'agent', ''), coalesce(payload ->> 'tokens', 0), coalesce(payload ->> 'minutes', 0)
		FROM event WHERE ` + kindColumn + ` IN (?, ?, ?) AND ` + filter + ` ORDER BY seq`
}

// statRows reads the state, answer and expert call rows of item id, or with id 0 of the items open selects.
func (s *Store) statRows(ctx context.Context, id int64, open idSet) (map[int64][]statRow, error) {
	filter, args := `item IN `+open.sql, open.args
	if id > 0 {
		open = oneItem(id)
		filter, args = `item = ?`, open.args
	}

	rows, err := s.db.QueryContext(ctx, statsQuery(open.kindColumn(), filter),
		append([]any{EventState, EventAnswered, EventExpert}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("stats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[int64][]statRow{}

	for rows.Next() {
		var (
			item int64
			r    statRow
		)

		if err = rows.Scan(&item, &r.kind, &r.at, &r.to, &r.action, &r.agent, &r.tokens, &r.minutes); err != nil {
			return nil, fmt.Errorf("stats: %w", err)
		}

		out[item] = append(out[item], r)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("stats: %w", err)
	}

	return out, nil
}

// tally sums an item's steps, asks and feed rows; now 0 stops the open state and ask at their start.
func tally(i *Item, steps []Step, asks []Ask, rows []statRow, now int64) Stats {
	st := newStats()
	st.Item, st.Attempts = i.ID, i.Attempt

	for k := range steps {
		sp := &steps[k]
		u := Usage{Steps: 1, Tokens: sp.Tokens, Minutes: sp.Minutes}

		addUsage(st.Stages, sp.Step, u)
		addUsage(st.Roles, sp.Role, u)
		addUsage(st.Models, sp.Model, u)

		st.Rounds++
		st.Tokens += sp.Tokens
		st.Minutes += sp.Minutes

		if sp.Step == StepReview || sp.Step == StepDesign {
			st.Findings[sp.Step] += len(sp.Output.Findings) + sp.settledFindings
		}
	}

	for k := range asks {
		a := &asks[k]
		w := AskWait{ID: a.ID, At: a.At, Wait: max(0, a.Answered-a.At)}

		if a.Answered == 0 {
			w.Wait, w.Open = 0, true
			if now > 0 {
				w.Wait = max(0, now-a.At)
			}
		}

		st.Asks = append(st.Asks, w)
		st.Wait += w.Wait
	}

	st.Asked = len(asks)

	st.feedStats(i, rows, now)

	return st
}

func addUsage(m map[string]Usage, key string, u Usage) {
	if key == "" {
		key = "-"
	}

	cur := m[key]
	cur.add(u)
	m[key] = cur
}

// feedStats adds the time in each state, the Change answers and the expert calls, read from the item's feed rows.
func (st *Stats) feedStats(i *Item, rows []statRow, now int64) {
	state, since := StateNew, i.Created

	for _, r := range rows {
		if r.kind == EventExpert {
			addUsage(st.Experts, r.agent, Usage{Steps: 1, Tokens: r.tokens, Minutes: r.minutes})

			continue
		}

		if r.kind == EventAnswered {
			if r.action == ActRework || r.action == ActReply {
				st.Changes++
			}

			continue
		}

		st.addState(state, r.at-since)

		state, since = r.to, r.at
	}

	if settled(state) {
		return
	}

	if now == 0 {
		st.Current, st.Since = state, since

		return
	}

	st.addState(state, cmp.Or(i.Closed, now)-since)
}

func (st *Stats) addState(state State, secs int64) {
	if secs > 0 {
		st.States[string(state)] += secs
	}
}
