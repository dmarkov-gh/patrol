package boardhealth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/leader"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	maxExpectDays = 60
	readingSlack  = 1e-9
	hundredth     = 0.01
	taskOrigin    = "task:"
)

// ErrExpect is an expectation Health cannot check.
var ErrExpect = errors.New("refused expectation")

// written is a reading as a unit prints it: the number, then its suffix.
var written = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*([%hmkM]?)$`)

// CheckExpect is e with its label and its readings as Health prints them; it refuses a figure expectFigure
// does not have, a reading in another unit, a target no better than the start and a period out of bounds.
func CheckExpect(e *tracker.Expect) (*tracker.Expect, error) {
	f := expectFigure(e.Figure)
	if f == nil {
		return nil, fmt.Errorf("%w: Health has no figure %q to compare", ErrExpect, e.Figure)
	}

	if e.Days < 1 || e.Days > maxExpectDays {
		return nil, fmt.Errorf("%w: %d days, want 1 to %d", ErrExpect, e.Days, maxExpectDays)
	}

	from, ferr := f.read(e.From)
	to, terr := f.read(e.To)

	if err := errors.Join(ferr, terr); err != nil {
		return nil, err
	}

	out := &tracker.Expect{Figure: f.name, Label: f.fullLabel(), From: f.unit(from), To: f.unit(to), Days: e.Days}

	if f.gain(f.rounded(from), f.rounded(to)) <= readingSlack {
		return nil, fmt.Errorf("%w: %s from %s to %s is no gain", ErrExpect, f.name, out.From, out.To)
	}

	return out, nil
}

// FigureLines lists the figures an expectation may name with their last week's values, "" with none.
func FigureLines(ctx context.Context, q store.Querier, now time.Time) (string, error) {
	all, err := Readings(ctx, q, leader.Steward, now)
	if err != nil {
		return "", err
	}

	var out []string

	for k := range all {
		if r := &all[k]; r.Value != "" && expectFigure(r.Name) != nil {
			more := ""
			if r.More {
				more = " (more is better)"
			}

			out = append(out, "`"+r.Name+"` "+r.Value+more)
		}
	}

	return strings.Join(out, ", "), nil
}

// Expectations are those on the figure, with "" on any: the settled first, newest first, then the waiting by their due,
// those not landed last.
func Expectations(ctx context.Context, q store.Querier, name string) ([]tracker.Expected, error) {
	settled, err := tracker.ExpectRows(ctx, q, `e.verdict != '' AND ?1 IN ('', e.figure) ORDER BY e.settled DESC, e.item DESC`, name)
	if err != nil {
		return nil, err
	}

	waiting, err := tracker.ExpectRows(ctx, q, `e.verdict = '' AND ?1 IN ('', e.figure) AND (e.landed > 0 OR i.id IS NOT NULL)
		ORDER BY e.landed = 0, e.due, e.item`, name)
	if err != nil {
		return nil, err
	}

	return append(settled, waiting...), nil
}

// expectFigure is the steward's figure an expectation may name, nil for none. A sum is none, nor is a brought count: its
// days still grow after the due.
func expectFigure(name string) *figure {
	all := figures(leader.Steward)

	i := slices.IndexFunc(all, func(f figure) bool { return f.name == name && !f.total && !f.brought })
	if i < 0 {
		return nil
	}

	return &all[i]
}

func (f *figure) fullLabel() string {
	out := f.label
	if f.size != "" {
		out += " size " + f.size
	}

	switch f.group {
	case groupUI:
		out += " · with UI"
	case groupNoUI:
		out += " · no UI"
	}

	return out
}

// read parses a reading in the figure's unit.
func (f *figure) read(text string) (float64, error) {
	m := written.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return 0, fmt.Errorf("%w: %q is no reading of %s", ErrExpect, text, f.name)
	}

	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q: %w", ErrExpect, text, err)
	}

	v *= map[string]float64{"": 1, "%": hundredth, "h": time.Hour.Seconds(), "m": 1, "k": kilo, "M": mega}[m[2]]

	if want := unitOf(f.unit(v)); want != unitOf(m[2]) || want == "%" && v > 1+readingSlack {
		return 0, fmt.Errorf("%w: %q is no reading of %s, want one like %s", ErrExpect, text, f.name, f.unit(v))
	}

	return v, nil
}

// unitOf is the suffix of a reading; M counts as k.
func unitOf(reading string) string {
	return strings.Replace(strings.TrimLeft(reading, "0123456789."), "M", "k", 1)
}

// rounded is v as its reading shows it.
func (f *figure) rounded(v float64) float64 {
	if out, err := f.read(f.unit(v)); err == nil {
		return out
	}

	return v
}

// gain is how far to is from `from` on the good side, negative on the bad one.
func (f *figure) gain(from, to float64) float64 {
	if f.more {
		return to - from
	}

	return from - to
}

// verdict compares the figure's value with the expectation, both as Health prints them.
func (f *figure) verdict(e *tracker.Expect, value float64) (tracker.Gain, error) {
	from, ferr := f.read(e.From)
	to, terr := f.read(e.To)

	if err := errors.Join(ferr, terr); err != nil {
		return "", err
	}

	got := f.rounded(value)
	lost := -f.gain(from, got)

	switch {
	case f.gain(to, got) >= -readingSlack:
		return tracker.GainMet, nil
	case lost > readingSlack && lost >= betterBy*from-readingSlack:
		return tracker.GainWorse, nil
	}

	return tracker.GainMissed, nil
}

// settleExpects reads the figure of each due expectation over the days since its land and stores the verdict; one with
// too few samples waits its period once more. reaches says which area agents a worse verdict may be sent to.
func settleExpects(ctx context.Context, db *sql.DB, reaches func(string) bool, now time.Time) error {
	due, err := tracker.ExpectRows(ctx, db, `e.verdict = '' AND e.landed > 0 AND e.due <= ? ORDER BY e.due, e.item`, now.Unix())
	if err != nil {
		return err
	}

	var errs []error

	for k := range due {
		if serr := settleExpect(ctx, db, &due[k], reaches, now); serr != nil {
			errs = append(errs, fmt.Errorf("expectation of #%d: %w", due[k].Item, serr))
		}
	}

	return errors.Join(errs...)
}

func settleExpect(ctx context.Context, db *sql.DB, e *tracker.Expected, reaches func(string) bool, now time.Time) error {
	f := expectFigure(e.Figure)

	var s span

	if f != nil {
		days, err := storedDays(ctx, db, leader.Steward, e.Figure, (e.Landed/daySeconds+1)*daySeconds)
		if err != nil {
			return err
		}

		for _, d := range days {
			if d.day < e.Due {
				s.add(d.sum, d.n)
			}
		}

		if s.n < minSamples && !e.Extended {
			_, err = store.Exec(ctx, db, `UPDATE issue_expect SET extended = 1, due = due + days * ?, n = ?
				WHERE item = ? AND verdict = '' AND due = ?`, daySeconds, s.n, e.Item, e.Due)

			return err
		}
	}

	e.Verdict, e.N = tracker.GainScant, s.n

	if s.n > 0 {
		e.Value = f.text(s)
	}

	if s.n >= minSamples {
		var err error
		if e.Verdict, err = f.verdict(&e.Expect, s.value(false)); err != nil {
			return err
		}
	}

	return store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := store.Exec(ctx, tx, `UPDATE issue_expect SET verdict = ?, value = ?, n = ?, settled = ?, title = ?
			WHERE item = ? AND verdict = '' AND due = ?`, e.Verdict, e.Value, e.N, now.Unix(), e.Title, e.Item, e.Due)
		if err != nil {
			return err
		}

		if n, _ := res.RowsAffected(); n == 0 || e.Verdict != tracker.GainWorse {
			return nil
		}

		return tellFiler(ctx, tx, e, reaches, now)
	})
}

// tellFiler sends a worse verdict to whoever filed the issue, to the steward when that one takes no messages.
func tellFiler(ctx context.Context, tx *sql.Tx, e *tracker.Expected, reaches func(string) bool, now time.Time) error {
	row := &bus.Row{At: now.Unix(), Channel: bus.ChannelRun, Recipient: leader.Steward, Sender: bus.SubscriberPatrol,
		Expects: bus.ExpectsAnswer}

	area, isArea := strings.CutPrefix(e.Filer, tracker.OriginArea)
	task, isTask := strings.CutPrefix(e.Filer, taskOrigin)

	switch {
	case isArea && reaches != nil && reaches(area):
		row.Recipient = area
	case e.Filer == tracker.OriginUser:
		row.Channel, row.Recipient, row.Expects = bus.ChannelNote, bus.SubscriberUser, bus.ExpectsAck
	case isTask:
		var known bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task WHERE key = ?)`, task).Scan(&known); err != nil {
			return fmt.Errorf("task %s: %w", task, err)
		}

		if known {
			row.Channel, row.Recipient, row.Expects = bus.ChannelSession, task, bus.ExpectsAck
		}
	}

	row.Blocks = bus.TextBlocks(fmt.Sprintf("Issue #%d (%s) made its Health figure worse: %s was %s, promised %s, reads %s over %d samples "+
		"since the land. patrol reverts nothing; decide what to do about it.",
		e.Item, e.Title, e.Label, e.From, e.To, e.Value, e.N))

	if _, err := bus.Insert(ctx, tx, row); err != nil {
		return fmt.Errorf("tell %s: %w", row.Recipient, err)
	}

	return nil
}
