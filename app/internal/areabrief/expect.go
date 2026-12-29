package areabrief

import (
	"context"
	"fmt"
	"strings"
	"time"

	"patrol/internal/boardhealth"
)

const expectRule = "- `expect` of an `issues` entry, set on every issue filed for speed, tokens or quality: `figure` one of the " +
	"Health figures below, `from` its last week's value given there, `to` the value to reach in the same unit, `days` 1 to 60 " +
	"after the land, enough for 10 issues. patrol reads the figure then, records the outcome in Health and messages you only when it " +
	"got worse, so keep no subscription for it; one stays for a reading Health has no figure for. Figures: %s.\n"

// ExpectRule tells how an issue promises a gain and lists the figures it may name; nothing while Health has no value.
func (p *Brief) ExpectRule(ctx context.Context, b *strings.Builder) error {
	list, err := boardhealth.FigureLines(ctx, p.Runs().DB, time.Now())
	if err != nil || list == "" {
		return err
	}

	fmt.Fprintf(b, expectRule, list)

	return nil
}
