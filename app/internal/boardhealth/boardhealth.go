// Package boardhealth checks a leader's board for circles, idling and figures off the board's own usual level.
package boardhealth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/engine"
	"patrol/internal/leader"
	"patrol/internal/partflow"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	needsYou  = "needs you: "
	beatSpan  = 300 // seconds of one bucket of job runs
	lookBack  = 24 * time.Hour
	timeStyle = "01-02 15:04"
)

type (
	// State is what the database does not hold of the leader's board.
	State struct {
		Ready    bool          // the leader's feature is ready
		Limited  bool          // a usage limit holds
		Slots    int           // how many items of the kind may be in work, 0 for no bound
		HoldTake []string      // the levels whose open issues hold the others' takes
		Rules    []leader.Rule // the inspector's rules, which say what new reviews it takes
	}

	// Board is a leader's open items and what the rules read of them.
	Board struct {
		leader   string
		kind     tracker.Kind
		state    State
		now      time.Time
		on       bool
		running  bool
		idle     int64   // since when nothing of the kind has run with the intake on
		beats    []int64 // the starts of the job run buckets since idle
		breakage []int64 // the open issues of a HoldTake level
		mainFix  []int64
		exempt   []int64 // the breakages, the main fixes and the deps they wait on
		items    []boardItem
		problems []repeat
		retries  []repeat
		rounds   []round
		figures  []figureWeeks
	}

	boardItem struct {
		tracker.Item

		held    bool // the part's task is on hold
		spec    bool
		awaits  bool  // an open step only awaits something outside patrol
		waited  int64 // when it last went to waiting, else its update
		decided tracker.Decided
		asks    []ask
	}

	ask struct {
		at   int64
		text string
	}

	// repeat is one thing that came n times to an item, first at since.
	repeat struct {
		item  int64
		what  string
		n     int
		since int64
	}

	round struct {
		item, started     int64
		step, tree, brief string
		round             int
	}
)

// Load reads the leader's board.
func Load(ctx context.Context, q store.Querier, who string, st State, now time.Time) (*Board, error) {
	b := &Board{leader: who, kind: tracker.KindOf(who), state: st, now: now}

	for _, part := range []func(context.Context, store.Querier) error{
		b.loadItems, b.loadAsks, b.loadRepeats, b.loadRounds, b.loadIdle, b.loadFigures,
	} {
		if err := part(ctx, q); err != nil {
			return nil, fmt.Errorf("board of the %s: %w", who, err)
		}
	}

	return b, nil
}

func (b *Board) loadItems(ctx context.Context, q store.Querier) error {
	items, err := store.All(ctx, q, func(sc store.Scanner) (boardItem, error) {
		var (
			i         boardItem
			approvals string
			mainRed   bool
		)

		i.Kind = b.kind

		err := sc.Scan(&i.ID, &i.Title, &i.State, &i.Waiting.Reason, &i.Updated, &i.Run, &i.held, &approvals, &i.Repo, &i.Extra.Author,
			&i.Extra.Draft, &i.Extra.Pipeline, &mainRed, &i.decided.Reason, &i.spec, &i.Level, &i.Waiting.Ref, &i.waited)
		if err != nil {
			return i, err
		}

		if mainRed && i.State != tracker.StateLanded {
			b.mainFix = append(b.mainFix, i.ID)
		}

		if slices.Contains(b.state.HoldTake, i.Level) && i.State != tracker.StateNew && i.State != tracker.StateLanded {
			b.breakage = append(b.breakage, i.ID)
		}

		if err = json.Unmarshal([]byte(approvals), &i.Approvals); err != nil {
			return i, fmt.Errorf("approvals of #%d: %w", i.ID, err)
		}

		return i, nil
	}, `SELECT i.id, i.title, i.state, i.waiting_reason, i.updated, CASE i.kind WHEN 'part' THEN coalesce(t.run, '') ELSE i.run END,
			coalesce(t.hold, '') != '', i.approvals, i.repo, i.author, i.draft, i.pipeline, i.main_red != '[]', coalesce(d.reason, ''),
			EXISTS (SELECT 1 FROM item_doc o WHERE o.item = i.id AND o.kind = ?), i.level, i.waiting_ref,
			coalesce((SELECT max(e.at) FROM event e WHERE e.item = i.id AND e.kind = ? AND e.payload ->> 'to' = ?), i.updated)
		FROM item i LEFT JOIN task t ON t.key = i.task LEFT JOIN item_decision d ON d.item = i.id
		WHERE i.kind = ? AND i.state IN (SELECT value FROM json_each(?)) ORDER BY i.id`,
		tracker.DocSpec, tracker.EventState, tracker.StateWaiting, b.kind, jsonOf(tracker.OpenStates()))
	if err != nil {
		return fmt.Errorf("items: %w", err)
	}

	b.items = items

	list := make([]tracker.Item, len(items))
	for k := range items {
		list[k] = items[k].Item
	}

	b.exempt = slices.Concat(b.breakage, b.mainFix)
	b.exempt = append(b.exempt, tracker.DepsOf(list, b.exempt)...)

	return nil
}

// loadAsks gives each item the questions and actions that wait for the user on it, and one that waits for the user's
// action its proposals too, else its wait itself.
func (b *Board) loadAsks(ctx context.Context, q store.Querier) error {
	open, err := bus.ToUser(ctx, q)
	if err != nil {
		return fmt.Errorf("asks: %w", err)
	}

	for k := range open {
		o := &open[k]
		if o.Kind != bus.KindQuestion && o.Kind != bus.KindAction && o.Kind != bus.KindProposal {
			continue
		}

		var p struct {
			Waits []int64 `json:"waits"`
		}

		if o.Payload != "" {
			if err = json.Unmarshal([]byte(o.Payload), &p); err != nil {
				return fmt.Errorf("ask %d: %w", o.ID, err)
			}
		}

		for n := range b.items {
			i := &b.items[n]
			if (i.ID == o.Item || slices.Contains(p.Waits, i.ID)) && (o.Kind != bus.KindProposal || i.needsAction()) {
				i.asks = append(i.asks, ask{at: o.At, text: clip(o.Body)})
			}
		}
	}

	for n := range b.items {
		if i := &b.items[n]; i.needsAction() && len(i.asks) == 0 {
			i.asks = []ask{{at: i.waited, text: "the user's action: " + clip(i.Waiting.Ref)}}
		}
	}

	return nil
}

func (b *Board) loadRepeats(ctx context.Context, q store.Querier) error {
	scan := row(func(r *repeat) []any { return []any{&r.item, &r.what, &r.n, &r.since} })
	open := jsonOf(tracker.OpenStates())

	var err error

	b.problems, err = store.All(ctx, q, scan, `SELECT e.item, e.text, count(*), min(e.at) FROM event e JOIN item i ON i.id = e.item
		WHERE i.kind = ? AND i.state IN (SELECT value FROM json_each(?)) AND e.kind = ? AND e.text LIKE ? AND e.text != ?
		GROUP BY e.item, e.text ORDER BY e.item, min(e.seq)`,
		b.kind, open, tracker.EventProblem, needsYou+"%", needsYou+engine.UserComment)
	if err != nil {
		return fmt.Errorf("problems: %w", err)
	}

	// Only failed rounds count, each once; a user's textless retry of a stopped one is patrol's own rerun.
	b.retries, err = store.All(ctx, q, scan, `SELECT e.item, e.payload ->> 'step', count(DISTINCT s.id), min(e.at)
		FROM event e JOIN item i ON i.id = e.item JOIN item_step s ON s.id = (SELECT max(r.id) FROM item_step r
			WHERE r.item = e.item AND r.step = e.payload ->> 'step' AND r.id <= e.payload ->> 'after')
		WHERE i.kind = ? AND i.state IN (SELECT value FROM json_each(?)) AND e.kind = ? AND e.actor IN (?, ?)
			AND s.result IN (?, ?, ?, ?) AND NOT (e.actor = ? AND coalesce(e.payload ->> 'text', '') = '' AND s.result = ?)
		GROUP BY 1, 2 ORDER BY 1, min(e.seq)`,
		b.kind, open, tracker.EventRetried, tracker.AuthorUser, b.leader,
		tracker.ResFailed, tracker.ResBlocked, tracker.ResLost, tracker.ResStopped, tracker.AuthorUser, tracker.ResStopped)
	if err != nil {
		return fmt.Errorf("retries: %w", err)
	}

	return nil
}

func (b *Board) loadRounds(ctx context.Context, q store.Querier) error {
	var err error

	b.rounds, err = store.All(ctx, q, row(func(r *round) []any {
		return []any{&r.item, &r.step, &r.round, &r.tree, &r.brief, &r.started}
	}), `SELECT s.item, s.step, s.round, s.tree, s.brief, s.started FROM item_step s JOIN item i ON i.id = s.item AND i.attempt = s.attempt
		WHERE i.kind = ? AND i.state IN (SELECT value FROM json_each(?)) AND s.ended > 0 AND s.result NOT IN (?, ?)
		ORDER BY s.item, s.step, s.id`,
		b.kind, jsonOf(tracker.OpenStates()), tracker.ResStopped, tracker.ResLost)
	if err != nil {
		return fmt.Errorf("rounds: %w", err)
	}

	return nil
}

func (b *Board) loadIdle(ctx context.Context, q store.Querier) error {
	since, err := store.One(ctx, q, row(func(at *int64) []any { return []any{&b.on, at, &b.running} }),
		`SELECT coalesce((SELECT "on" FROM intake WHERE leader = ?1), 0), coalesce((SELECT at FROM intake WHERE leader = ?1), 0),
			EXISTS (SELECT 1 FROM item_flight f JOIN item i ON i.id = f.item WHERE i.kind = ?2)`, b.leader, b.kind)
	if err != nil {
		return fmt.Errorf("intake: %w", err)
	}

	type last struct {
		item, ended int64
		step        string
	}

	steps, err := store.All(ctx, q, row(func(l *last) []any { return []any{&l.item, &l.step, &l.ended} }),
		`SELECT s.item, s.step, s.ended FROM item_step s JOIN item i ON i.id = s.item
			WHERE i.kind = ? AND (s.ended = 0 OR s.ended > ?)`, b.kind, b.now.Add(-lookBack).Unix())
	if err != nil {
		return fmt.Errorf("steps: %w", err)
	}

	b.idle = max(since, b.now.Add(-lookBack).Unix())

	for _, s := range steps {
		switch {
		case !partflow.Awaited(s.step):
			b.running = b.running || s.ended == 0
			b.idle = max(b.idle, s.ended)
		case s.ended == 0:
			if n := slices.IndexFunc(b.items, func(i boardItem) bool { return i.ID == s.item }); n >= 0 {
				b.items[n].awaits = true
			}
		}
	}

	b.beats, err = store.All(ctx, q, row(func(at *int64) []any { return []any{at} }),
		`SELECT DISTINCT started / ?1 * ?1 FROM job_run WHERE started >= ?2 AND started <= ?3`, beatSpan, b.idle, b.now.Unix())
	if err != nil {
		return fmt.Errorf("job runs: %w", err)
	}

	return nil
}

// Standing is the leader's stored findings, oldest first.
func Standing(ctx context.Context, q store.Querier, who string) ([]Finding, error) {
	out, err := store.All(ctx, q, row(func(f *Finding) []any {
		return []any{&f.Rule, &f.Subject, &f.Item, &f.Text, &f.Since}
	}), `SELECT rule, subject, coalesce(item, 0), text, since FROM board_finding WHERE leader = ? ORDER BY since, id`, who)
	if err != nil {
		return nil, fmt.Errorf("findings of the %s: %w", who, err)
	}

	return out, nil
}

// Record stores the board's figures and findings and hands the new findings to tell; a failed tell leaves the findings
// as they were.
func Record(ctx context.Context, db *sql.DB, who string, st State, now time.Time, tell func([]Finding) error) error {
	if err := saveFigures(ctx, db, who, now); err != nil {
		return err
	}

	b, err := Load(ctx, db, who, st, now)
	if err != nil {
		return err
	}

	found := b.check()

	return store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		stored, err := Standing(ctx, tx, who)
		if err != nil {
			return err
		}

		fresh, err := settle(ctx, tx, who, stored, found)
		if err != nil || len(fresh) == 0 {
			return err
		}

		return tell(fresh)
	})
}

// settle makes the stored findings those found and returns the ones not stored before.
func settle(ctx context.Context, tx *sql.Tx, who string, stored, found []Finding) ([]Finding, error) {
	var (
		errs  []error
		fresh []Finding
	)

	exec := func(query string, args ...any) {
		if _, err := store.Exec(ctx, tx, query, args...); err != nil {
			errs = append(errs, fmt.Errorf("store a finding of the %s: %w", who, err))
		}
	}

	for k := range stored {
		if f := &stored[k]; !slices.ContainsFunc(found, f.same) {
			exec(`DELETE FROM board_finding WHERE leader = ? AND rule = ? AND subject = ?`, who, f.Rule, f.Subject)
		}
	}

	for k := range found {
		f := &found[k]
		if slices.ContainsFunc(stored, f.same) {
			exec(`UPDATE board_finding SET text = ? WHERE leader = ? AND rule = ? AND subject = ?`, f.Text, who, f.Rule, f.Subject)

			continue
		}

		exec(`INSERT INTO board_finding (leader, rule, subject, item, text, since) VALUES (?, ?, ?, nullif(?, 0), ?, ?)`,
			who, f.Rule, f.Subject, f.Item, f.Text, f.Since)

		fresh = append(fresh, *f)
	}

	return fresh, errors.Join(errs...)
}

// row scans a row into the fields of a new T.
func row[T any](fields func(*T) []any) func(store.Scanner) (T, error) {
	return func(sc store.Scanner) (T, error) {
		var v T

		err := sc.Scan(fields(&v)...)

		return v, err
	}
}

func jsonOf[T ~string](list []T) string {
	out, _ := json.Marshal(list) //nolint:errchkjson // strings

	return string(out)
}

// clip is the text's first line, cut to a readable length.
func clip(s string) string {
	const limit = 200

	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(line); len(r) > limit {
		return string(r[:limit]) + "…"
	}

	return line
}

func clock(at int64) string { return time.Unix(at, 0).Format(timeStyle) }
