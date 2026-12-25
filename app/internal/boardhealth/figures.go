package boardhealth

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"time"

	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	overUsual  = 1.5 // times the usual figure
	weekDays   = 7
	weeks      = 5 // the last one and those before it
	minWeeks   = 3 // before the last one
	minSamples = 10
	freshDays  = 2 // counted anew; an older day is kept as first stored
	daySeconds = int64(24 * 60 * 60)
)

type (
	// figure is a number of the board, read per UTC day as day, sum and n.
	figure struct {
		name  string
		label string
		what  string
		total bool // the figure is the sum, not the mean
		unit  func(float64) string
		query string // of ?1 the kind and ?2 the first day
	}

	span struct {
		sum float64
		n   int
	}

	figureWeeks struct {
		figure

		weeks [weeks]span // the last week first
	}

	// Reading is a figure of the last week beside its usual level; both are "" while the data is too little.
	Reading struct {
		Name, Label, Value, Usual string
		Off                       bool
	}
)

// taken joins each item with when it was first taken into work.
const taken = ` JOIN (SELECT item, min(at) AS at FROM event WHERE kind = '` + tracker.EventState + `' AND payload ->> 'to' = '` +
	string(tracker.StateWorking) + `' GROUP BY item) w ON w.item = i.id `

func figures() []figure {
	return []figure{
		{name: "rounds", label: "rounds per item", what: "the count of step rounds of an item", unit: plain,
			query: `SELECT i.closed / 86400 * 86400, sum((SELECT count(*) FROM item_step s WHERE s.item = i.id)), count(*)
				FROM item i` + taken + `WHERE i.kind = ?1 AND i.closed >= ?2 GROUP BY 1`},
		{name: "failed-checks", label: "failed checks", what: "the share of failed checks", unit: percent,
			query: `SELECT s.ended / 86400 * 86400, sum(s.result = '` + tracker.ResFailed + `'), count(*)
				FROM item_step s JOIN item i ON i.id = s.item
				WHERE i.kind = ?1 AND s.step = '` + tracker.StepChecks + `' AND s.ended >= ?2
					AND s.result IN ('` + tracker.ResPassed + `', '` + tracker.ResFailed + `') GROUP BY 1`},
		{name: "take-to-close", label: "take to close", what: "the time from the take to the close", unit: hours,
			query: `SELECT i.closed / 86400 * 86400, sum(coalesce((SELECT max(e.at) FROM event e WHERE e.item = i.id
					AND e.kind = '` + tracker.EventState + `' AND e.payload ->> 'to' = '` + string(tracker.StateLanded) + `'), i.closed) - w.at), count(*)
				FROM item i` + taken + `WHERE i.kind = ?1 AND i.closed >= ?2 GROUP BY 1`},
		{name: "queue-growth", label: "queue growth", what: "the growth of the queue", total: true, unit: signed,
			query: `SELECT day, sum(d), count(*) FROM (
					SELECT created / 86400 * 86400 AS day, 1 AS d FROM item WHERE kind = ?1 AND created >= ?2
					UNION ALL SELECT closed / 86400 * 86400, -1 FROM item WHERE kind = ?1 AND closed >= ?2)
				GROUP BY day`},
	}
}

func plain(v float64) string   { return strconv.FormatFloat(v, 'f', 1, 64) }
func percent(v float64) string { return fmt.Sprintf("%.0f%%", 100*v) } //nolint:mnd // percent
func hours(v float64) string   { return plain(v/time.Hour.Seconds()) + "h" }

func signed(v float64) string {
	out := strconv.FormatFloat(v, 'f', -1, 64)
	if v > 0 {
		return "+" + out
	}

	return out
}

// Readings are the leader's figures that have a sample in any compared week.
func Readings(ctx context.Context, q store.Querier, who string, now time.Time) ([]Reading, error) {
	b := &Board{leader: who, now: now}
	if err := b.loadFigures(ctx, q); err != nil {
		return nil, fmt.Errorf("readings of the %s: %w", who, err)
	}

	var out []Reading

	for k := range b.figures {
		w := &b.figures[k]
		if !slices.ContainsFunc(w.weeks[:], func(s span) bool { return s.n > 0 }) {
			continue
		}

		r := Reading{Name: w.name, Label: w.label}
		if usual, ok := w.usual(); ok {
			r.Value, r.Usual = w.unit(w.weeks[0].value(w.total)), w.unit(usual)
			_, r.Off = w.off()
		}

		out = append(out, r)
	}

	return out, nil
}

func firstDay(now time.Time, days int) int64 {
	return (now.Unix()/daySeconds - int64(days) + 1) * daySeconds
}

// saveFigures stores the days of the compared weeks: the fresh ones anew, an older one only when it is missing, as its
// items may be pruned.
func saveFigures(ctx context.Context, db *sql.DB, who string, now time.Time) error {
	err := store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := store.Exec(ctx, tx, `DELETE FROM board_figure WHERE leader = ? AND day >= ?`, who, firstDay(now, freshDays))
		if err != nil {
			return err
		}

		for _, f := range figures() {
			_, err = store.Exec(ctx, tx, `INSERT INTO board_figure (day, sum, n, leader, name)
				WITH q (day, sum, n) AS (`+f.query+`) SELECT day, sum, n, ?3, ?4 FROM q WHERE true ON CONFLICT DO NOTHING`,
				tracker.KindOf(who), firstDay(now, weeks*weekDays), who, f.name)
			if err != nil {
				return fmt.Errorf("%s: %w", f.name, err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("figures of the %s: %w", who, err)
	}

	return nil
}

func (b *Board) loadFigures(ctx context.Context, q store.Querier) error {
	type stored struct {
		span

		name string
		day  int64
	}

	rows, err := store.All(ctx, q, row(func(s *stored) []any { return []any{&s.name, &s.day, &s.sum, &s.n} }),
		`SELECT name, day, sum, n FROM board_figure WHERE leader = ? AND day >= ?`, b.leader, firstDay(b.now, weeks*weekDays))
	if err != nil {
		return fmt.Errorf("figures: %w", err)
	}

	for _, f := range figures() {
		w := figureWeeks{figure: f}

		for _, r := range rows {
			week := (firstDay(b.now, 1) - r.day) / daySeconds / weekDays
			if r.name == f.name && week >= 0 && week < weeks {
				w.weeks[week].sum += r.sum
				w.weeks[week].n += r.n
			}
		}

		b.figures = append(b.figures, w)
	}

	return nil
}

func (s span) value(total bool) float64 {
	if total {
		return s.sum
	}

	return s.sum / float64(s.n)
}

// before are the values of the earlier weeks with a sample, ascending.
func (w *figureWeeks) before() []float64 {
	var out []float64

	for _, s := range w.weeks[1:] {
		if s.n > 0 {
			out = append(out, s.value(w.total))
		}
	}

	slices.Sort(out)

	return out
}

// usual is the median of the earlier weeks; false while the data is too little.
func (w *figureWeeks) usual() (float64, bool) {
	before := w.before()
	if len(before) < minWeeks || w.weeks[0].n < minSamples {
		return 0, false
	}

	mid := len(before) / 2 //nolint:mnd // the middle
	if len(before)%2 == 0 {
		return (before[mid-1] + before[mid]) / 2, true //nolint:mnd // the mean of two
	}

	return before[mid], true
}

// off says the last week is above each earlier one and over overUsual times the usual figure.
func (w *figureWeeks) off() (usual float64, off bool) {
	usual, ok := w.usual()
	if !ok {
		return 0, false
	}

	last := w.weeks[0].value(w.total)

	return usual, last > 0 && last > overUsual*usual && last > slices.Max(w.before())
}
