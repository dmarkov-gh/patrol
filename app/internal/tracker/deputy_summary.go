package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"patrol/internal/store"
)

const (
	// EventDeputySummary journals a summary started, ended and read.
	EventDeputySummary = "deputy.summary"
	// AwayFor is the gap between two beats of the page that is a break of the user's.
	AwayFor = 3 * time.Hour
	// HereFor is how long after a beat of the page the user counts as here.
	HereFor = 10 * time.Minute
	// AnswerPause is how long an ask waits for a user who is here before the deputy takes it.
	AnswerPause = 60 * time.Second

	// SummaryReturn and SummaryAsked are why a summary is written.
	SummaryReturn = "return"
	SummaryAsked  = "asked"
)

// Presence is when the user was last on a patrol page, came back from the last break, left for it and asked for a
// summary; 0 for never.
type Presence struct{ At, BackAt, AwaySince, AskedAt int64 }

// Here says the user is at a patrol page now.
func (p Presence) Here(now time.Time) bool { return p.At != 0 && now.Sub(time.Unix(p.At, 0)) < HereFor }

// SummaryFact is one thing a summary tells: Section is where, Items and Ask what it links to, Grounds what a decision of
// the deputy's rests on. A Quiet one is no news: alone it starts no summary.
type SummaryFact struct {
	Key     string  `json:"key"`
	Section string  `json:"section"`
	Items   []int64 `json:"items,omitempty"`
	Ask     int64   `json:"ask,omitempty"`
	At      int64   `json:"at"`
	Text    string  `json:"text"`
	Grounds string  `json:"grounds,omitempty"`
	Reload  bool    `json:"reload,omitempty"`
	Quiet   bool    `json:"-"`
}

// SummaryLine is a line of a summary over the facts Keys; Plain is a line in patrol's own words.
type SummaryLine struct {
	Keys    []string `json:"keys"`
	Section string   `json:"section"`
	Text    string   `json:"text"`
	Items   []int64  `json:"items,omitempty"`
	Ask     int64    `json:"ask,omitempty"`
	At      int64    `json:"at"`
	Grounds string   `json:"grounds,omitempty"`
	Reload  bool     `json:"reload,omitempty"`
	Plain   bool     `json:"plain,omitempty"`
}

// DeputySummary is a summary of [Since, Until); Ended is 0 while it is written, ReadAt until the user read it.
type DeputySummary struct {
	SummaryEnd

	ID, Since, Until       int64
	Cause                  string
	Facts                  []SummaryFact
	Started, Ended, ReadAt int64
}

// SummaryEnd is what a summary's run ended with; EndWhy is why it gave no answer.
type SummaryEnd struct {
	Opening string
	Lines   []SummaryLine
	Tokens  int64
	EndWhy  string
}

// Beat stores a beat of the page and says whether it ends a break; the first beat ends none.
func (s *Store) Beat(ctx context.Context, now time.Time) (back bool, err error) {
	err = s.change(ctx, func(t *txn) error {
		p, perr := presence(ctx, t)
		if perr != nil {
			return perr
		}

		at := now.Unix()
		if back = p.At != 0 && at-p.At >= int64(AwayFor/time.Second); back {
			p.BackAt, p.AwaySince = at, p.At
		}

		_, perr = t.ExecContext(ctx, `INSERT INTO user_presence (id, at, back_at, away_since) VALUES (1, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET at = excluded.at, back_at = excluded.back_at, away_since = excluded.away_since`,
			max(at, p.At), p.BackAt, p.AwaySince)
		if perr != nil {
			return fmt.Errorf("beat of the page: %w", perr)
		}

		return nil
	})

	return back && err == nil, err
}

// Presence reads the stored presence of the user.
func (s *Store) Presence(ctx context.Context) (Presence, error) { return presence(ctx, s.readDB()) }

func presence(ctx context.Context, q store.Querier) (p Presence, err error) {
	err = q.QueryRowContext(ctx, `SELECT at, back_at, away_since, asked_at FROM user_presence WHERE id = 1`).
		Scan(&p.At, &p.BackAt, &p.AwaySince, &p.AskedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("presence of the user: %w", err)
	}

	return p, nil
}

// AskSummary stores that the user asked for a summary.
func (s *Store) AskSummary(ctx context.Context, now time.Time) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `INSERT INTO user_presence (id, asked_at) VALUES (1, ?)
			ON CONFLICT (id) DO UPDATE SET asked_at = excluded.asked_at`, now.Unix())
		if err != nil {
			return fmt.Errorf("ask for a summary: %w", err)
		}

		return nil
	})
}

// DropSummaryDue forgets the return and the ask of p, which start no summary.
func (s *Store) DropSummaryDue(ctx context.Context, p Presence) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `UPDATE user_presence SET back_at = iif(back_at <= ?, 0, back_at),
			asked_at = iif(asked_at <= ?, 0, asked_at) WHERE id = 1`, p.BackAt, p.AskedAt)
		if err != nil {
			return fmt.Errorf("drop the due summary: %w", err)
		}

		return nil
	})
}

// OpenSummary stores d as started and sets its ID and Started; false while another one is written.
func (s *Store) OpenSummary(ctx context.Context, d *DeputySummary) (opened bool, err error) {
	facts, err := json.Marshal(append([]SummaryFact{}, d.Facts...))
	if err != nil {
		return false, fmt.Errorf("facts of a summary: %w", err)
	}

	err = s.change(ctx, func(t *txn) error {
		serr := t.QueryRowContext(ctx, `INSERT INTO deputy_summary (since, until, cause, facts, started) SELECT ?, ?, ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM deputy_summary WHERE ended = 0) RETURNING id, started`,
			d.Since, d.Until, d.Cause, string(facts), d.Until).Scan(&d.ID, &d.Started)
		if errors.Is(serr, sql.ErrNoRows) {
			return nil
		}

		if serr != nil {
			return fmt.Errorf("open a summary: %w", serr)
		}

		opened = true

		return nil
	})

	return opened && err == nil, err
}

// EndSummary stores what the open summary id ended with; false when it had ended.
func (s *Store) EndSummary(ctx context.Context, id int64, end *SummaryEnd) (ended bool, err error) {
	lines, err := json.Marshal(append([]SummaryLine{}, end.Lines...))
	if err != nil {
		return false, fmt.Errorf("lines of summary %d: %w", id, err)
	}

	err = s.change(ctx, func(t *txn) error {
		res, uerr := t.ExecContext(ctx, `UPDATE deputy_summary SET opening = ?, lines = ?, tokens = ?, end_why = ?, ended = ?
			WHERE id = ? AND ended = 0`, end.Opening, string(lines), end.Tokens, end.EndWhy, t.at, id)
		if uerr != nil {
			return fmt.Errorf("end of summary %d: %w", id, uerr)
		}

		n, uerr := res.RowsAffected()
		if uerr != nil {
			return fmt.Errorf("end of summary %d: %w", id, uerr)
		}

		ended = n > 0

		return nil
	})

	return ended && err == nil, err
}

// FreeSummary deletes the open summary id, whose run gave nothing, so that it stays due.
func (s *Store) FreeSummary(ctx context.Context, id int64) error {
	return s.change(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `DELETE FROM deputy_summary WHERE id = ? AND ended = 0`, id); err != nil {
			return fmt.Errorf("free summary %d: %w", id, err)
		}

		return nil
	})
}

// ReadSummary marks the summary id read, and each unread one before it, whose window it covers.
func (s *Store) ReadSummary(ctx context.Context, id int64) error {
	return s.change(ctx, func(t *txn) error {
		var ended bool

		err := t.QueryRowContext(ctx, `SELECT ended > 0 FROM deputy_summary WHERE id = ?`, id).Scan(&ended)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !ended {
			return invalid("no written summary %d", id)
		}

		if err == nil {
			_, err = t.ExecContext(ctx, `UPDATE deputy_summary SET read_at = ? WHERE id <= ? AND ended > 0 AND read_at = 0`, t.at, id)
		}

		if err != nil {
			return fmt.Errorf("read summary %d: %w", id, err)
		}

		return nil
	})
}

// Summaries are the newest limit summaries, newest first.
func (s *Store) Summaries(ctx context.Context, limit int) ([]DeputySummary, error) {
	out, err := store.All(ctx, s.readDB(), func(r store.Scanner) (d DeputySummary, err error) {
		var facts, lines string

		serr := r.Scan(&d.ID, &d.Since, &d.Until, &d.Cause, &facts, &d.Opening, &lines, &d.Tokens, &d.EndWhy, &d.Started,
			&d.Ended, &d.ReadAt)
		if serr != nil {
			return d, serr
		}

		return d, errors.Join(json.Unmarshal([]byte(facts), &d.Facts), json.Unmarshal([]byte(lines), &d.Lines))
	}, `SELECT id, since, until, cause, facts, opening, lines, tokens, end_why, started, ended, read_at FROM deputy_summary
		ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("the deputy's summaries: %w", err)
	}

	return out, nil
}

// SummaryBounds are where the next summary starts, at the end of the newest one the user read or else at the start of the
// first, and where the newest one ends; 0 with none.
func (s *Store) SummaryBounds(ctx context.Context) (from, newest int64, err error) {
	err = s.readDB().QueryRowContext(ctx, `SELECT coalesce(max(until) FILTER (WHERE read_at > 0), min(since), 0),
		coalesce(max(until), 0) FROM deputy_summary`).Scan(&from, &newest)
	if err != nil {
		return 0, 0, fmt.Errorf("windows of the summaries: %w", err)
	}

	return from, newest, nil
}

// SummaryRuns is how many summaries started on the local day of now, and their tokens.
func (s *Store) SummaryRuns(ctx context.Context, now time.Time) (runs int, tokens int64, err error) {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	err = s.readDB().QueryRowContext(ctx, `SELECT count(*), coalesce(sum(tokens), 0) FROM deputy_summary
		WHERE started >= ? AND started < ?`, day.Unix(), day.AddDate(0, 0, 1).Unix()).Scan(&runs, &tokens)
	if err != nil {
		return 0, 0, fmt.Errorf("summaries of the day: %w", err)
	}

	return runs, tokens, nil
}

// SummaryCount is how many summaries are stored.
func (s *Store) SummaryCount(ctx context.Context) (n int, err error) {
	if err = s.readDB().QueryRowContext(ctx, `SELECT count(*) FROM deputy_summary`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count of the summaries: %w", err)
	}

	return n, nil
}

type (
	// SummaryData is what patrol stored of its own issues in [Since, Until), and what waits for the user at its end.
	SummaryData struct {
		Since, Until int64
		Landed       []SummaryEvent
		Decided      []DeputyDialogue // the asks the deputy answered itself
		Asks         []SummaryAsk     // each ask open at some time of the window
		Left         []DeputyLeft     // what the deputy left to the user with no ask, and still waits
		Failed       []SummaryEvent   // failed full checks steps
		Rework       []SummaryEvent   // code steps after the deputy's own Land
		Builds       []SummaryEvent   // failed reloads after a land
		Stalls       []DeputyToldRow  // the deputy's retries, and the stalls it left to the user
		Steps        []OverlapStep
		Open         []SummaryOpen
		Off          []SummaryOff     // when the steward's intake was off
		Findings     []SummaryFinding // filled by the caller
	}

	// SummaryEvent is one thing that happened to an issue; Passed says a failed check passed later.
	SummaryEvent struct {
		Item, At       int64
		Title, Text    string
		Reload, Passed bool
	}

	// SummaryAsk is an ask to the user; Why is what the deputy left it for, "" when it did not.
	SummaryAsk struct {
		Ask, Item, At, Answered    int64
		Title, Step, Question, Why string
	}

	// SummaryOpen is when an issue was open; To is 0 while it is.
	SummaryOpen struct{ Item, From, To int64 }

	// SummaryOff is a time in the window with the intake off; By is who turned it off, "" when unknown.
	SummaryOff struct {
		From, To int64
		By       string
	}

	// SummaryFinding is a standing finding of the board's health.
	SummaryFinding struct {
		Item  int64
		Text  string
		Since int64
	}
)

// SummaryData reads the window [since, until).
func (s *Store) SummaryData(ctx context.Context, since, until int64) (SummaryData, error) {
	d := SummaryData{Since: since, Until: until}

	var errs [9]error

	d.Landed, errs[0] = s.summaryEvents(ctx, `SELECT e.item, e.at, i.title, e.text, coalesce(e.payload ->> 'reload', 0), 0
		FROM event e JOIN item i ON i.id = e.item WHERE i.kind = ? AND e.kind = ? AND e.at >= ? AND e.at < ? ORDER BY e.seq DESC`,
		KindIssue, EventLanded, since, until)
	d.Failed, errs[1] = s.summaryEvents(ctx, `SELECT s.item, s.ended, i.title, coalesce(s.output ->> '$.report', ''), 0,
			EXISTS (SELECT 1 FROM item_step n WHERE n.item = s.item AND n.step = s.step AND n.id > s.id AND n.result = ?)
		FROM item_step s JOIN item i ON i.id = s.item WHERE i.kind = ? AND s.step = ? AND s.result = ? AND s.ended >= ? AND s.ended < ?
			AND coalesce(s.output ->> '$.quick', 0) = 0 ORDER BY s.id`,
		ResPassed, KindIssue, StepChecks, ResFailed, since, until)
	// The Land a code step comes after is the newest one answered before it.
	d.Rework, errs[2] = s.summaryEvents(ctx, `SELECT s.item, s.started, i.title, coalesce((SELECT p.step || ' ' || p.result
			FROM item_step p WHERE p.item = s.item AND p.id < s.id AND p.ended > 0 ORDER BY p.id DESC LIMIT 1), ''), 0, 0
		FROM item_step s JOIN item i ON i.id = s.item WHERE i.kind = ? AND s.step = ? AND s.started >= ? AND s.started < ?
			AND (SELECT e.actor FROM event e WHERE e.item = s.item AND e.kind = ? AND e.payload ->> 'action' = ? AND e.at <= s.started
				ORDER BY e.seq DESC LIMIT 1) = ? ORDER BY s.id`,
		KindIssue, StepCode, since, until, EventAnswered, ActLand, AuthorDeputy)
	d.Builds, errs[3] = s.summaryEvents(ctx, `SELECT e.item, e.at, i.title, e.text, 0, 0
		FROM event e JOIN item i ON i.id = e.item WHERE i.kind = ? AND e.kind = ? AND e.at >= ? AND e.at < ? ORDER BY e.seq`,
		KindIssue, EventBuildFailed, since, until)
	d.Stalls, errs[4] = store.All(ctx, s.readDB(), scanTold, toldQuery+`WHERE t.mode = ? AND t.act = ? AND t.at >= ? AND t.at < ?
		ORDER BY t.id`, ToldAct, ToldRetry, since, until)
	d.Open, errs[5] = store.All(ctx, s.readDB(), func(r store.Scanner) (o SummaryOpen, err error) {
		return o, r.Scan(&o.Item, &o.From, &o.To)
	}, `SELECT id, created, until FROM (SELECT id, created, CASE WHEN closed = 0 AND state != ?1 THEN 0 ELSE coalesce(
				(SELECT max(e.at) FROM event e WHERE e.item = item.id AND e.kind = ?2), nullif(closed, 0), updated) END AS until
			FROM item WHERE kind = ?3 AND created < ?4) WHERE until = 0 OR until > ?5 ORDER BY id`,
		StateLanded, EventLanded, KindIssue, until, since)
	d.Steps, errs[6] = s.StepsOverlapping(ctx, since, until)
	d.Decided, errs[7] = s.deputyDid(ctx, since, until)
	d.Off, errs[8] = s.intakeOff(ctx, since, until)

	if err := errors.Join(errs[:]...); err != nil {
		return d, fmt.Errorf("data of a summary: %w", err)
	}

	err := s.summaryAsks(ctx, &d)

	return d, err
}

func (s *Store) summaryEvents(ctx context.Context, query string, args ...any) ([]SummaryEvent, error) {
	return store.All(ctx, s.readDB(), func(r store.Scanner) (e SummaryEvent, err error) {
		return e, r.Scan(&e.Item, &e.At, &e.Title, &e.Text, &e.Reload, &e.Passed)
	}, query, args...)
}

// intakeOff is when the steward's intake was off in [since, until), oldest first. The journal drops old events: before
// the first kept one the intake was the opposite of it, and with none kept it is as its row says.
func (s *Store) intakeOff(ctx context.Context, since, until int64) ([]SummaryOff, error) {
	type turn struct {
		at int64
		on bool
		by string
	}

	scan := func(r store.Scanner) (t turn, err error) { return t, r.Scan(&t.at, &t.on, &t.by) }

	turns, err := store.All(ctx, s.readDB(), scan, `SELECT at, kind = 'intake.on', actor FROM event
		WHERE kind IN ('intake.on', 'intake.off') AND payload ->> 'leader' = ? ORDER BY seq`, RoleSteward)
	row, rerr := store.All(ctx, s.readDB(), scan, `SELECT 0, "on", by FROM intake WHERE leader = ?`, RoleSteward)

	if err = errors.Join(err, rerr); err != nil {
		return nil, fmt.Errorf("the intake of a summary: %w", err)
	}

	var (
		last turn
		out  []SummaryOff
	)

	switch {
	case len(turns) > 0:
		last.on = !turns[0].on
	case len(row) > 0:
		last = row[0]
	}

	for _, t := range append(turns, turn{at: until, on: true}) {
		if from, to := max(last.at, since), min(t.at, until); !last.on && to > from {
			out = append(out, SummaryOff{From: from, To: to, By: last.by})
		}

		last = t
	}

	return out, nil
}

// deputyDid are the asks the deputy answered itself in [since, until), newest first.
func (s *Store) deputyDid(ctx context.Context, since, until int64) ([]DeputyDialogue, error) {
	out, err := store.All(ctx, s.readDB(), scanDialogue, `SELECT ask, item, at FROM deputy_told
		WHERE ask > 0 AND mode = ? AND act = ? AND outcome = ? AND at >= ? AND at < ? ORDER BY at DESC, id DESC`,
		ToldAct, ToldAnswer, ToldDid, since, until)
	if err != nil {
		return nil, fmt.Errorf("what the deputy decided: %w", err)
	}

	return out, s.fillDialogues(ctx, out)
}

// summaryAsks fills d's Asks and Left, an ask the deputy left standing once with the reason.
func (s *Store) summaryAsks(ctx context.Context, d *SummaryData) error {
	left, err := s.DeputyLeft(ctx)
	if err != nil {
		return err
	}

	ids, err := store.All(ctx, s.readDB(), func(r store.Scanner) (id int64, err error) {
		err = r.Scan(&id)

		return id, err
	},
		`SELECT id FROM item WHERE kind = ?1 AND (state = ?2 OR id IN (SELECT item FROM event WHERE kind IN (?3, ?4) AND at >= ?5))`,
		KindIssue, StateAsking, EventAsked, EventAnswered, d.Since)
	if err != nil {
		return fmt.Errorf("asks of a summary: %w", err)
	}

	why := map[int64]string{}

	for k := range left {
		if left[k].Ask == 0 {
			if left[k].At < d.Until {
				d.Left = append(d.Left, left[k])
			}

			continue
		}

		why[left[k].Ask] = left[k].Why
		ids = append(ids, left[k].Item)
	}

	asks, err := s.asksOf(ctx, slices.Compact(slices.Sorted(slices.Values(ids))))
	if err != nil {
		return err
	}

	maps.DeleteFunc(asks, func(_ int64, a Ask) bool { return a.At >= d.Until || a.Answered != 0 && a.Answered <= d.Since })

	items, steps := make([]int64, 0, len(asks)), make([]int64, 0, len(asks))
	for id := range asks {
		items, steps = append(items, asks[id].Item), append(steps, asks[id].Step)
	}

	titles, terr := s.Titles(ctx, items)
	at, serr := s.stepsAt(ctx, steps)

	for _, id := range slices.Sorted(maps.Keys(asks)) {
		a := asks[id]
		d.Asks = append(d.Asks, SummaryAsk{Ask: a.ID, Item: a.Item, At: a.At, Answered: a.Answered, Title: titles[a.Item],
			Step: at[a.Step].step, Question: a.Question, Why: why[id]})
	}

	return errors.Join(terr, serr)
}
