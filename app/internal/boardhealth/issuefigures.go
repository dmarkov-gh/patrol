package boardhealth

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/launch"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	groupUI   = "UI"
	groupNoUI = "no UI"

	kilo = 1e3
	mega = 1e6
)

// landed are the done issues with a code step, closed since the day ?2; ui: the shape has a design.
const landed = `WITH landed AS (SELECT i.id, i.closed / 86400 * 86400 AS day, i.created, i.size,
		coalesce(nullif(i.shape ->> 'design', ''), '` + tracker.DesignNone + `') != '` + tracker.DesignNone + `' AS ui
	FROM item i WHERE i.kind = ?1 AND i.state = '` + string(tracker.StateDone) + `' AND i.closed >= ?2
		AND EXISTS (SELECT 1 FROM item_step s WHERE s.item = i.id AND s.step = '` + tracker.StepCode + `')) `

// The values of a landed issue l.
const (
	ownTime = `(SELECT coalesce(sum(max(0, s.ended - s.started - s.slept - coalesce(s.output ->> 'waited', 0))), 0) / 60.0
		FROM item_step s WHERE s.item = l.id AND s.ended > 0)`
	codeRounds = `(SELECT count(*) FROM item_step s WHERE s.item = l.id AND s.step = '` + tracker.StepCode + `')`
	questions  = `(SELECT count(*) FROM event e WHERE e.item = l.id AND e.kind = '` + tracker.EventAnswered +
		`' AND e.actor = '` + tracker.AuthorUser + `')`
	reworks = `(SELECT count(*) FROM event e WHERE e.item = l.id AND e.kind = '` + tracker.EventAnswered +
		`' AND e.actor = '` + tracker.AuthorUser + `' AND e.payload ->> 'key' = '` + tracker.KeyRework + `')`
)

// firstClean is 1 when the first step of l that gave a verdict found no blocker or should, NULL with no such step.
func firstClean(step string) string {
	return `(SELECT NOT EXISTS (SELECT 1 FROM json_each(s.output, '$.findings') f
			WHERE f.value ->> 'severity' IN ('` + string(contract.SeverityBlocker) + `', '` + string(contract.SeverityShould) + `'))
		FROM item_step s WHERE s.item = l.id AND s.step = '` + step + `' AND s.ended > 0
			AND s.result IN ('` + tracker.ResClean + `', '` + tracker.ResFindings + `') ORDER BY s.id LIMIT 1)`
}

// issueFigures are the figures of landed issues, those with UI apart from those without.
func issueFigures() []figure {
	spent := &spentTokens{}
	out := groupFigures(spent, groupUI, "-ui", "l.ui")

	return append(out, groupFigures(spent, groupNoUI, "-no-ui", "NOT l.ui")...)
}

func groupFigures(spent *spentTokens, group, suffix, where string) []figure {
	per := func(value string) string {
		return landed + `SELECT id, day, v FROM (SELECT l.id, l.day, ` + value + ` AS v FROM landed l WHERE ` + where + `) WHERE v IS NOT NULL`
	}

	out := []figure{
		{name: "own-time", label: "own time", what: "the mean own time of the steps", unit: minutes, query: per(ownTime)},
		{name: "code-rounds", label: "code rounds", what: "the mean count of code rounds", unit: fine, query: per(codeRounds)},
		{name: "first-review", label: "first review", what: "the share of first reviews with no blocker or should",
			more: true, unit: percent, query: per(firstClean(tracker.StepReview))},
		{name: "questions", label: "your answers", what: "the mean count of the user's answers", unit: fine, query: per(questions)},
		{name: "reworks", label: "your Rework", what: "the mean count of the user's Reworks", unit: fine, query: per(reworks)},
	}

	if group == groupUI {
		out = append(out, figure{name: "first-design", label: "first design", what: "the share of first designs with no blocker or should",
			more: true, unit: percent, query: per(firstClean(tracker.StepDesign))})
	}

	for _, size := range []string{tracker.SizeS, tracker.SizeM, tracker.SizeL} {
		out = append(out, figure{name: "tokens-" + strings.ToLower(size), label: "tokens", size: size,
			what: "the mean tokens at size " + size, unit: tokens,
			source: spent.source(landed + `SELECT l.id, l.day, 0 FROM landed l WHERE ` + where + ` AND l.size = '` + size + `'`)})
	}

	for k := range out {
		out[k].name += suffix
		out[k].group = group
	}

	return out
}

func minutes(v float64) string { return plain(v) + "m" }
func fine(v float64) string    { return strconv.FormatFloat(v, 'f', 2, 64) }

func tokens(v float64) string {
	if v >= mega {
		return plain(v/mega) + "M"
	}

	return fmt.Sprintf("%.0fk", v/kilo)
}

// spentTokens are the weighted tokens by issue of the issues landed since a day, read once for the figures of one list.
type spentTokens struct {
	from int64
	by   map[int64]float64
}

func (t *spentTokens) read(ctx context.Context, db *sql.DB, from int64) error {
	if t.by != nil && t.from == from {
		return nil
	}

	since, err := store.One(ctx, db, row(func(at *int64) []any { return []any{at} }),
		landed+`SELECT coalesce(min(created), 0) FROM landed`, tracker.KindIssue, from)
	if err != nil {
		return fmt.Errorf("the oldest landed issue: %w", err)
	}

	list, err := launch.New(db).Since(ctx, since)
	if err != nil {
		return err
	}

	t.from, t.by = from, map[int64]float64{}

	for k := range list {
		if n, ok := tracker.ParseStepSession(list[k].Session); ok {
			t.by[n.Item] += float64(list[k].Weighted())
		}
	}

	return nil
}

// source gives the issues of the query their tokens; one with no launch has no sample.
func (t *spentTokens) source(query string) func(context.Context, *sql.DB, int64) ([]sample, error) {
	return func(ctx context.Context, db *sql.DB, from int64) ([]sample, error) {
		issues, err := querySamples(ctx, db, query, tracker.KindIssue, from)
		if err != nil || len(issues) == 0 {
			return nil, err
		}

		if err := t.read(ctx, db, from); err != nil {
			return nil, err
		}

		var out []sample

		for _, i := range issues {
			if v, ok := t.by[i.item]; ok {
				out = append(out, sample{item: i.item, day: i.day, value: v})
			}
		}

		return out, nil
	}
}
