package cli

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/launch"
)

const compareTime = "2006-01-02 15:04"

// printCompare prints a line per group of the window from since and the one as long before it, current/previous.
func (c *StatsCmd) printCompare(list []launch.Launch, since int64) {
	var current, previous []launch.Launch

	for i := range list {
		if list[i].Started >= since {
			current = append(current, list[i])
		} else {
			previous = append(previous, list[i])
		}
	}

	now, before := c.rowsByKey(current), c.rowsByKey(previous)
	keys := maps.Clone(now)
	maps.Copy(keys, before)

	row := func(m map[string]*statsRow, key string) *statsRow { return cmp.Or(m[key], &statsRow{}) }

	start := time.Unix(since, 0).Format(compareTime)
	fmt.Printf("current %s to now / previous %s to %s\n", start, time.Unix(c.from(since), 0).Format(compareTime), start)

	for _, key := range slices.SortedFunc(maps.Keys(keys), func(x, y string) int {
		return cmp.Or(row(now, y).tokens-row(now, x).tokens, row(before, y).tokens-row(before, x).tokens, strings.Compare(x, y))
	}) {
		r, p := row(now, key), row(before, key)

		fmt.Printf("%-28s %4d/%d launches · %7dk/%dk tokens · %5dm/%dm · %s/%s tokens/launch%s\n", key, r.launches, p.launches,
			r.tokens/kiloTokens, p.tokens/kiloTokens, r.minutes, p.minutes, meanK(r.tokens, r.launches), meanK(p.tokens, p.launches),
			grownText(r, p))
	}
}

// from is the start of what a report reads: since, or with --compare the start of the window before it.
func (c *StatsCmd) from(since int64) int64 {
	if !c.Compare {
		return since
	}

	return time.Unix(since, 0).AddDate(0, 0, -c.Days).Unix()
}

func (c *StatsCmd) rowsByKey(list []launch.Launch) map[string]*statsRow {
	out := map[string]*statsRow{}
	for _, r := range c.rows(list) {
		out[r.key] = r
	}

	return out
}

// grownText names the figures of r that are at least 1.5 times those of p; a zero in p marks nothing.
func grownText(r, p *statsRow) string {
	grew := func(cur, prev int) bool { return prev > 0 && 2*cur >= 3*prev }

	var names []string

	if grew(r.launches, p.launches) {
		names = append(names, "launches")
	}

	if grew(r.tokens, p.tokens) {
		names = append(names, "tokens")
	}

	if grew(r.minutes, p.minutes) {
		names = append(names, "minutes")
	}

	// tokens per launch, cross-multiplied to stay unrounded
	if r.launches > 0 && grew(r.tokens*p.launches, p.tokens*r.launches) {
		names = append(names, "tokens/launch")
	}

	if len(names) == 0 {
		return ""
	}

	return " · 1.5× up: " + strings.Join(names, ", ")
}
