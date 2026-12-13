package checks

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/tracker"
)

const (
	// loadMedianSteps is how many passed checks of issues a command's median is taken over.
	loadMedianSteps = 20
	loadTime        = "2006-01-02 15:04:05Z"
	loadNothing     = "- nothing overlapped\n"
	loadUnread      = "- could not be read\n"
)

// fileFound files the flaky tests of a checks run on tree that began at started, each with what ran beside it; from is
// its item, 0 for main's.
func (r *Checks) fileFound(
	ctx context.Context, from int64, tree checkedTree, started time.Time, runs []tracker.CheckRun, found []*flakyFound,
) {
	if len(found) == 0 {
		return
	}

	// A run past its timeout has an expired ctx.
	ctx = context.WithoutCancel(ctx)
	r.fileFlaky(ctx, from, tree, found, r.loadSection(ctx, from, started, runs))
}

// loadSection is the steps and main's checks that ran from started to now, and the run's command times beside their medians.
func (r *Checks) loadSection(ctx context.Context, from int64, started time.Time, runs []tracker.CheckRun) string {
	now := time.Now()

	return "What ran beside these checks, from " + started.UTC().Format(loadTime) + " to " + now.UTC().Format(loadTime) + ".\n\n" +
		"Item steps:\n" + r.loadSteps(ctx, from, started.Unix(), now.Unix()) + "\n" +
		"Checks of main:\n" + r.loadMain(ctx, from, started.Unix()) + "\n" +
		"Commands of this run:\n" + r.loadCommands(ctx, from, runs)
}

func (r *Checks) loadFailed(ctx context.Context, from int64, err error) {
	r.e.Errorf(ctx, "runner-main", err, "steward: #%d flaky load: %v", from, err)
}

func (r *Checks) loadSteps(ctx context.Context, from, start, now int64) string {
	// Step times are whole seconds: one begun in the current second overlaps.
	steps, err := r.t.StepsOverlapping(ctx, start, now+1)
	if err != nil {
		r.loadFailed(ctx, from, err)

		return loadUnread
	}

	waiting := []string{tracker.StepCI, tracker.StepTeamReview, tracker.StepMerged}

	var b strings.Builder

	for _, s := range steps {
		own := from != 0 && s.Item == from && s.Step == tracker.StepChecks && s.Ended == 0
		if own || slices.Contains(waiting, s.Step) {
			continue
		}

		end, until := "still running", now
		if s.Ended != 0 {
			end, until = "ended "+loadStamp(s.Ended), min(s.Ended, now)
		}

		fmt.Fprintf(&b, "- #%d %s, step %s (%s): started %s, %s, %ds overlap\n", s.Item, s.Kind, s.Step, s.Role,
			loadStamp(s.Started), end, max(until-max(s.Started, start), 0))
	}

	if b.Len() == 0 {
		return loadNothing
	}

	return b.String()
}

func loadStamp(at int64) string { return time.Unix(at, 0).UTC().Format(loadTime) }

func (r *Checks) loadMain(ctx context.Context, from, start int64) string {
	// Read before the events, so a run that ends between the two reads still shows.
	r.mu.Lock()
	since := r.mainSince
	r.mu.Unlock()

	var b strings.Builder

	checks, err := r.t.MainChecksSince(ctx, start)
	if err != nil {
		r.loadFailed(ctx, from, err)
		b.WriteString(loadUnread)
	}

	for _, c := range checks {
		fmt.Fprintf(&b, "- ended %s: %s after %d min\n", loadStamp(c.At), c.Result, c.Minutes)
	}

	if from != 0 && !since.IsZero() {
		fmt.Fprintf(&b, "- still running, started %s\n", loadStamp(since.Unix()))
	}

	if b.Len() == 0 {
		return loadNothing
	}

	return b.String()
}

func (r *Checks) loadCommands(ctx context.Context, from int64, runs []tracker.CheckRun) string {
	steps, err := r.t.CheckStepsBetween(ctx, loadMedianSteps, 0, 0, false)
	if err != nil {
		r.loadFailed(ctx, from, err)
	}

	_, medians, _ := tracker.AggregateWall(steps)

	var b strings.Builder

	for k := range runs {
		c := &runs[k]
		if c.Result == "" || c.Result == tracker.ResSkipped {
			continue
		}

		key := tracker.WallKey(c.Cmd)
		note := "no median"

		if m, ok := medians[key]; ok {
			note = "median " + secs(m) + "s"
		} else if err != nil {
			note = "its median could not be read"
		}

		fmt.Fprintf(&b, "- %s: %ds, %s\n", key, c.Seconds, note)
	}

	if b.Len() == 0 {
		return "- none ran\n"
	}

	return b.String()
}
