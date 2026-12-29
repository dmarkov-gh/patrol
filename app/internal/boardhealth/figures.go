package boardhealth

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"patrol/internal/leader"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	overUsual  = 1.5 // times the usual figure
	worseBy    = 2   // events off the usual figure; one event over a usual of 0 is no finding
	betterBy   = 0.1 // of the usual figure
	weekDays   = 7
	weeks      = 5 // the last one and those before it
	minWeeks   = 3 // before the last one
	minSamples = tracker.ExpectSamples
	freshDays  = 2 // counted anew; an older day is kept as first stored
	daySeconds = int64(24 * 60 * 60)
)

// ErrNoFigure is the answer to a name no figure of the leader has.
var ErrNoFigure = errors.New("no such figure")

type (
	// sample is one value of a figure on the UTC day it counts for.
	sample struct {
		item, day int64
		value     float64
	}

	// figure is a number of the board over its samples.
	figure struct {
		name  string
		label string
		group string // the issues it covers, "" for all
		size  string
		what  string
		total bool // the figure is the sum, not the mean
		more  bool // more is better
		// brought counts what the samples brought: a week reads `N of M`, a stored day only grows and the last week is
		// never better, as it is still collecting.
		brought bool
		unit    func(float64) string
		query   string // the item, day and value of each sample, of ?1 the kind and ?2 the first day
		// source gives the samples in place of the query.
		source func(ctx context.Context, db *sql.DB, from int64) ([]sample, error)
	}

	span struct {
		sum float64
		n   int
	}

	figureWeeks struct {
		figure

		weeks [weeks]span // the last week first
	}

	storedDay struct {
		span

		name string
		day  int64
	}

	// Reading is a figure of the last week beside its usual level: Value is "" with no sample in the week, Usual while the
	// data is too little. More: more is better; Off and Better: worse and better than usual.
	Reading struct {
		Name, Label, Group, Size, Value, Usual string
		More, Off, Better                      bool
	}

	// Detail is a figure with its weeks since the first stored day, the last one first.
	Detail struct {
		Reading  Reading
		Weeks    []Week
		Expected []tracker.Expected
	}

	// Week is the figure from the day From up to To, over N samples; Gone of them are of deleted items, the rest of Items.
	Week struct {
		From, To int64
		Value    string
		N, Gone  int
		Items    []WeekItem
	}

	// WeekItem is an item with its own value of the figure.
	WeekItem struct {
		ID           int64
		Title, Value string
	}
)

// taken joins each item with when it was first taken into work.
const taken = ` JOIN (SELECT item, min(at) AS at FROM event WHERE kind = '` + tracker.EventState + `' AND payload ->> 'to' = '` +
	string(tracker.StateWorking) + `' GROUP BY item) w ON w.item = i.id `

// landedAt is when the item i last landed.
const landedAt = `(SELECT max(e.at) FROM event e WHERE e.item = i.id AND e.kind = '` + tracker.EventState +
	`' AND e.payload ->> 'to' = '` + string(tracker.StateLanded) + `')`

func figures(who string) []figure {
	out := []figure{
		{name: "rounds", label: "rounds per item", what: "the count of step rounds of an item", unit: plain,
			query: `SELECT i.id, i.closed / 86400 * 86400, (SELECT count(*) FROM item_step s WHERE s.item = i.id)
				FROM item i` + taken + `WHERE i.kind = ?1 AND i.closed >= ?2`},
		{name: "failed-checks", label: "failed checks", what: "the share of failed checks", unit: percent,
			query: `SELECT i.id, s.ended / 86400 * 86400, s.result = '` + tracker.ResFailed + `'
				FROM item_step s JOIN item i ON i.id = s.item
				WHERE i.kind = ?1 AND s.step = '` + tracker.StepChecks + `' AND s.ended >= ?2
					AND s.result IN ('` + tracker.ResPassed + `', '` + tracker.ResFailed + `')`},
		{name: "take-to-close", label: "take to close", what: "the time from the take to the close", unit: hours,
			query: `SELECT i.id, i.closed / 86400 * 86400, coalesce(` + landedAt + `, i.closed) - w.at
				FROM item i` + taken + `WHERE i.kind = ?1 AND i.closed >= ?2`},
		{name: "queue-growth", label: "queue growth", what: "the growth of the queue", total: true, unit: signed,
			query: `SELECT id, created / 86400 * 86400, 1 FROM item WHERE kind = ?1 AND created >= ?2
				UNION ALL SELECT id, gone / 86400 * 86400, -1 FROM (SELECT i.id, coalesce(` + landedAt + `, nullif(i.closed, 0)) AS gone
					FROM item i WHERE i.kind = ?1 AND (i.closed > 0 OR i.state = '` + string(tracker.StateLanded) + `')) WHERE gone >= ?2`},
	}

	if who == leader.Steward {
		out = append(out, issueFigures()...)
		out = append(out, bugsBrought())
	}

	return out
}

const bugsFigure = "bugs"

// bugsBrought counts the bugs each landed issue brought, on the day it landed.
func bugsBrought() figure {
	return figure{name: bugsFigure, label: "bugs brought", what: "the count of bugs brought by landed issues", brought: true,
		unit: func(v float64) string { return percent(v) + " of landed" },
		query: `SELECT id, at / 86400 * 86400, bugs FROM (SELECT i.id,
				coalesce((SELECT max(e.at) FROM event e WHERE e.item = i.id AND e.kind = '` + tracker.EventLanded + `'), i.closed) AS at,
				(SELECT count(*) FROM item b WHERE b.caused_by = i.id AND b.state NOT IN ('` + string(tracker.StateMerged) + `', '` +
			string(tracker.StateWontfix) + `')) AS bugs
			FROM item i WHERE i.kind = ?1 AND i.sha != '') WHERE at >= ?2`}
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

// samples are the figure's from the first day on.
func (f *figure) samples(ctx context.Context, db *sql.DB, kind tracker.Kind, from int64) ([]sample, error) {
	if f.source != nil {
		return f.source(ctx, db, from)
	}

	return querySamples(ctx, db, f.query, kind, from)
}

func querySamples(ctx context.Context, db *sql.DB, query string, kind tracker.Kind, from int64) ([]sample, error) {
	return store.All(ctx, db, row(func(s *sample) []any { return []any{&s.item, &s.day, &s.value} }), query, kind, from)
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
		if slices.ContainsFunc(w.weeks[:], func(s span) bool { return s.n > 0 }) {
			out = append(out, w.reading())
		}
	}

	return out, nil
}

func (w *figureWeeks) reading() Reading {
	r := Reading{Name: w.name, Label: w.label, Group: w.group, Size: w.size, Value: w.text(w.weeks[0]), More: w.more}

	if usual, ok := w.usual(); ok {
		r.Usual = w.unit(usual)
	}

	_, r.Off, r.Better = w.trend()

	return r
}

// text is the span's value in the figure's unit, "" with no sample.
func (f *figure) text(s span) string {
	if s.n == 0 {
		return ""
	}

	if f.brought {
		return fmt.Sprintf("%.0f of %d", s.sum, s.n)
	}

	return f.unit(s.value(f.total))
}

// FigureDetail is one figure of the leader by week, with the items whose samples still exist.
func FigureDetail(ctx context.Context, db *sql.DB, who, name string, now time.Time) (*Detail, error) {
	all := figures(who)

	i := slices.IndexFunc(all, func(f figure) bool { return f.name == name })
	if i < 0 {
		return nil, fmt.Errorf("%w: %s of the %s", ErrNoFigure, name, who)
	}

	f := &all[i]

	days, err := storedDays(ctx, db, who, name, 0)
	if err != nil {
		return nil, err
	}

	w := figureWeeks{figure: *f}
	w.fill(days, now)

	out := &Detail{Reading: w.reading()}

	if who == leader.Steward {
		if out.Expected, err = Expectations(ctx, db, name); err != nil {
			return nil, err
		}
	}

	if len(days) == 0 {
		return out, nil
	}

	first := slices.MinFunc(days, func(x, y storedDay) int { return cmp.Compare(x.day, y.day) }).day

	samples, err := f.samples(ctx, db, tracker.KindOf(who), first)
	if err != nil {
		return nil, fmt.Errorf("samples of %s: %w", name, err)
	}

	spans := make([]span, weekOf(first, now)+1)

	for _, d := range days {
		if k := weekOf(d.day, now); k >= 0 {
			spans[k].add(d.sum, d.n)
		}
	}

	live := make([][]sample, len(spans))

	for _, s := range samples {
		if k := weekOf(s.day, now); k >= 0 {
			live[k] = append(live[k], s)
		}
	}

	titles, err := titlesOf(ctx, db, samples)
	if err != nil {
		return nil, err
	}

	for k, s := range spans {
		from := firstDay(now, (k+1)*weekDays)
		out.Weeks = append(out.Weeks, Week{From: from, To: from + weekDays*daySeconds, Value: f.text(s), N: s.n,
			Gone: max(0, s.n-len(live[k])), Items: f.items(live[k], titles)})
	}

	return out, nil
}

type titled struct {
	id, closed int64
	title      string
}

// titlesOf are the items of the samples, the newest close first.
func titlesOf(ctx context.Context, db *sql.DB, samples []sample) ([]titled, error) {
	ids := map[int64]bool{}
	for _, s := range samples {
		ids[s.item] = true
	}

	out, err := store.All(ctx, db, row(func(t *titled) []any { return []any{&t.id, &t.closed, &t.title} }),
		`SELECT id, closed, title FROM item WHERE id IN (SELECT value FROM json_each(?)) ORDER BY closed DESC, id DESC`,
		store.JSON[[]int64]{V: slices.Collect(maps.Keys(ids))})
	if err != nil {
		return nil, fmt.Errorf("titles: %w", err)
	}

	return out, nil
}

// items are those of a week's samples, in the order of the titles.
func (f *figure) items(samples []sample, titles []titled) []WeekItem {
	by := map[int64]*span{}

	for _, s := range samples {
		if by[s.item] == nil {
			by[s.item] = &span{}
		}

		by[s.item].add(s.value, 1)
	}

	var out []WeekItem

	for _, t := range titles {
		s := by[t.id]
		if s == nil || f.brought && s.sum == 0 {
			continue
		}

		value := f.text(*s)
		if f.brought {
			value = fmt.Sprintf("%.0f", s.sum)
		}

		out = append(out, WeekItem{ID: t.id, Title: t.title, Value: value})
	}

	return out
}

func firstDay(now time.Time, days int) int64 {
	return (now.Unix()/daySeconds - int64(days) + 1) * daySeconds
}

// weekOf is how many weeks before the last one the day falls, negative for a day to come.
func weekOf(day int64, now time.Time) int {
	ahead := firstDay(now, 1) - day
	if ahead < 0 {
		return -1
	}

	return int(ahead / daySeconds / weekDays)
}

// saveFigures stores the days of the compared weeks: the fresh ones anew, an older one only when it is missing, as its
// items may be pruned; a brought figure's day only grows.
func saveFigures(ctx context.Context, db *sql.DB, who string, now time.Time) error {
	all := figures(who)
	days := make([]map[int64]*span, len(all))

	for k := range all {
		samples, err := all[k].samples(ctx, db, tracker.KindOf(who), firstDay(now, weeks*weekDays))
		if err != nil {
			return fmt.Errorf("figures of the %s: %s: %w", who, all[k].name, err)
		}

		days[k] = map[int64]*span{}

		for _, s := range samples {
			if days[k][s.day] == nil {
				days[k][s.day] = &span{}
			}

			days[k][s.day].add(s.value, 1)
		}
	}

	err := store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := store.Exec(ctx, tx, `DELETE FROM board_figure WHERE leader = ? AND day >= ? AND name != ?`,
			who, firstDay(now, freshDays), bugsFigure)
		if err != nil {
			return err
		}

		for k := range all {
			insert := `INSERT INTO board_figure (leader, name, day, sum, n) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`
			if all[k].brought {
				insert = `INSERT INTO board_figure (leader, name, day, sum, n) VALUES (?, ?, ?, ?, ?)
					ON CONFLICT (leader, name, day) DO UPDATE SET sum = max(sum, excluded.sum), n = max(n, excluded.n)`
			}

			for day, s := range days[k] {
				_, err = store.Exec(ctx, tx, insert, who, all[k].name, day, s.sum, s.n)
				if err != nil {
					return fmt.Errorf("%s: %w", all[k].name, err)
				}
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("figures of the %s: %w", who, err)
	}

	return nil
}

// storedDays are the leader's stored days since from, of the one figure name or, with "", of all.
func storedDays(ctx context.Context, q store.Querier, who, name string, from int64) ([]storedDay, error) {
	out, err := store.All(ctx, q, row(func(s *storedDay) []any { return []any{&s.name, &s.day, &s.sum, &s.n} }),
		`SELECT name, day, sum, n FROM board_figure WHERE leader = ?1 AND day >= ?2 AND ?3 IN ('', name)`, who, from, name)
	if err != nil {
		return nil, fmt.Errorf("figures: %w", err)
	}

	return out, nil
}

func (b *Board) loadFigures(ctx context.Context, q store.Querier) error {
	days, err := storedDays(ctx, q, b.leader, "", firstDay(b.now, weeks*weekDays))
	if err != nil {
		return err
	}

	for _, f := range figures(b.leader) {
		w := figureWeeks{figure: f}
		w.fill(days, b.now)
		b.figures = append(b.figures, w)
	}

	return nil
}

// fill adds the figure's own days to their weeks.
func (w *figureWeeks) fill(days []storedDay, now time.Time) {
	for _, d := range days {
		if k := weekOf(d.day, now); d.name == w.name && k >= 0 && k < weeks {
			w.weeks[k].add(d.sum, d.n)
		}
	}
}

func (s *span) add(sum float64, n int) {
	s.sum += sum
	s.n += n
}

func (s *span) value(total bool) float64 {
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

// trend says the last week is past each earlier one: on the bad side of the usual figure by over overUsual times and
// worseBy events, or on the good side by betterBy of it. A share or mean over a usual of 0 is never worse.
func (w *figureWeeks) trend() (usual float64, worse, better bool) {
	usual, ok := w.usual()
	if !ok {
		return 0, false, false
	}

	last, before := w.weeks[0].value(w.total), w.before()
	above, below := last > slices.Max(before), last < slices.Min(before)
	moved := math.Abs(last-usual) >= betterBy*math.Abs(usual)

	expected := usual
	if !w.total {
		expected *= float64(w.weeks[0].n)
	}

	enough := math.Abs(w.weeks[0].sum-expected) >= worseBy-1e-9 //nolint:mnd // float error

	if w.more {
		return usual, enough && below && overUsual*last < usual, above && moved
	}

	based := w.total || usual != 0

	return usual, based && enough && above && last > 0 && last > overUsual*usual, below && moved && !w.brought
}
