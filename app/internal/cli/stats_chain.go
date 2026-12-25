package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"patrol/internal/launch"
	"patrol/internal/tracker"
)

const cacheReadWeight = 0.1

// chainFacts is what the window shows of one issue: weighted tokens, minutes and review rounds.
type chainFacts struct {
	size                      string
	weighted, minutes, rounds int
	state                     tracker.State
}

// roleFacts is one launch of a step's round >= 2; cacheCreation is nil when the launch does not know it.
type roleFacts struct {
	role                        string
	why                         string // why its step started fresh; "" when unrecorded
	resumed                     bool
	cacheCreation               *int
	tokens, requests, toolCalls int
}

// printChains prints the landed issues' spend per size, then per role of issues, parts and reviews how the rounds >= 2
// resumed.
func (c *StatsCmd) printChains(ctx context.Context, list []launch.Launch, tr *tracker.Store) error {
	byItem := map[int64][]*launch.Launch{}

	for i := range list {
		n, ok := tracker.ParseStepSession(list[i].Session)
		if ok {
			byItem[n.Item] = append(byItem[n.Item], &list[i])
		}
	}

	var (
		facts []chainFacts
		roles []roleFacts
	)

	for _, id := range slices.Sorted(maps.Keys(byItem)) {
		item, err := tr.Get(ctx, id)

		switch {
		case errors.Is(err, tracker.ErrNoItem):
			continue
		case err != nil:
			return err
		case item.Kind != tracker.KindIssue && item.Kind != tracker.KindPart && item.Kind != tracker.KindReview:
			continue
		}

		steps, err := tr.AllSteps(ctx, id)
		if err != nil {
			return err
		}

		why, err := tr.FreshWhy(ctx, id)
		if err != nil {
			return err
		}

		prefix := ""

		switch item.Kind {
		case tracker.KindPart:
			prefix = "part "
		case tracker.KindReview:
			prefix, steps = "review ", reviewRounds(steps)
		case tracker.KindIssue:
			facts = append(facts, issueFacts(&item, steps, byItem[id]))
		}

		later := laterRounds(steps, why, byItem[id])
		for i := range later {
			later[i].role = prefix + later[i].role
		}

		roles = append(roles, later...)
	}

	for _, row := range slices.Concat(sizeRows(facts), roleRows(roles)) {
		fmt.Println(row)
	}

	return nil
}

// issueFacts sums an issue's launches in the window and counts its review steps.
func issueFacts(item *tracker.Item, steps []tracker.Step, launches []*launch.Launch) chainFacts {
	f := chainFacts{size: item.Size, state: item.State}

	for i := range steps {
		if steps[i].Step == tracker.StepReview {
			f.rounds++
		}
	}

	for _, l := range launches {
		f.weighted += weighted(l)
		f.minutes += l.Minutes
	}

	return f
}

// weighted is input + cache creation + output + 0.1 x cache read; a launch without usage counts its Tokens.
func weighted(l *launch.Launch) int {
	u := l.Usage
	if u == nil {
		return l.Tokens
	}

	return u.Input + u.CacheCreation + u.Output + int(math.Round(cacheReadWeight*float64(valueOr(u.CacheRead))))
}

// reviewRounds are a review item's review steps, Round numbered across attempts.
func reviewRounds(steps []tracker.Step) []tracker.Step {
	var out []tracker.Step

	for i := range steps {
		if steps[i].Step != tracker.StepReview {
			continue
		}

		s := steps[i]
		s.Round = len(out) + 1
		out = append(out, s)
	}

	return out
}

// laterRounds are the launches of an item's steps of round >= 2, by the role of their step.
func laterRounds(steps []tracker.Step, why map[int64]string, launches []*launch.Launch) []roleFacts {
	round := map[int64]tracker.Step{}
	for i := range steps {
		round[steps[i].ID] = steps[i]
	}

	var out []roleFacts

	for _, l := range launches {
		n, ok := tracker.ParseStepSession(l.Session)
		if !ok {
			continue
		}

		s, known := round[n.Step]
		if !known || s.Round < 2 {
			continue
		}

		r := roleFacts{role: s.Role, why: why[s.ID], resumed: hasBase(l), tokens: l.Tokens}

		if l.Usage != nil {
			r.cacheCreation, r.requests, r.toolCalls = l.Usage.FirstCacheCreation, l.Usage.Requests, l.Usage.ToolCalls
		}

		out = append(out, r)
	}

	return out
}

func valueOr(p *int) int {
	if p == nil {
		return 0
	}

	return *p
}

// hasBase tells a launch that resumed a transcript; one whose base is all zero started fresh.
func hasBase(l *launch.Launch) bool {
	return (l.BaseUsage != nil && l.BaseUsage.Requests > 0) || l.BaseTokens > 0 || l.BaseMinutes > 0
}

// sizeRows is a line per size, S, M, L, then none and the rest sorted, of the issues that landed.
func sizeRows(facts []chainFacts) []string {
	groups := map[string][]chainFacts{}

	for _, f := range facts {
		if f.state != tracker.StateDone && f.state != tracker.StateLanded {
			continue
		}

		size := f.size
		if size == "" {
			size = featureNone
		}

		groups[size] = append(groups[size], f)
	}

	rows := []string{}
	order := slices.Concat([]string{"S", "M", "L", featureNone}, slices.Sorted(maps.Keys(groups)))

	for _, size := range order {
		group, ok := groups[size]
		if !ok {
			continue
		}

		delete(groups, size)

		var tokens, minutes, rounds int

		for _, f := range group {
			tokens += f.weighted
			minutes += f.minutes
			rounds += f.rounds
		}

		rows = append(rows, fmt.Sprintf("%-4s %4d landed · weighted tokens %s · %s min · %s review rounds",
			size, len(group), meanK(tokens, len(group)), mean(minutes, len(group)), mean(rounds, len(group))))
	}

	return rows
}

// roleRows is a line per role of the rounds >= 2: the share that resumed, the first request's cache creation, and the
// means of fresh and resumed launches, and the fresh ones by reason.
func roleRows(rows []roleFacts) []string {
	groups := map[string][]roleFacts{}
	for _, r := range rows {
		groups[r.role] = append(groups[r.role], r)
	}

	out := make([]string, 0, len(groups))

	for _, role := range slices.Sorted(maps.Keys(groups)) {
		group := groups[role]

		var (
			resumed, cache, known int
			fresh, again          []roleFacts
		)

		for _, r := range group {
			if r.resumed {
				resumed++

				again = append(again, r)
			} else {
				fresh = append(fresh, r)
			}

			if r.cacheCreation != nil {
				cache += *r.cacheCreation
				known++
			}
		}

		cacheText := "-"
		if known > 0 {
			cacheText = fmt.Sprintf("%s ×%d", meanK(cache, known), known)
		}

		out = append(out, strings.TrimSpace(fmt.Sprintf("%-12s %4d rounds ≥2 · resumed %s%% (%d) · first cache creation %s · fresh %s · resumed %s%s",
			role, len(group), mean(resumed*percent, len(group)), resumed, cacheText, roleMeans(fresh), roleMeans(again),
			freshReasons(fresh))))
	}

	return out
}

// freshReasons counts the fresh launches by reason, sorted by name; "" for none.
func freshReasons(fresh []roleFacts) string {
	counts := map[string]int{}
	for _, r := range fresh {
		counts[cmp.Or(r.why, "unrecorded")]++
	}

	parts := make([]string, 0, len(counts))
	for _, why := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, fmt.Sprintf("%s %d", why, counts[why]))
	}

	if len(parts) == 0 {
		return ""
	}

	return " · fresh because " + strings.Join(parts, ", ")
}

func roleMeans(group []roleFacts) string {
	var tokens, requests, calls int

	for _, r := range group {
		tokens += r.tokens
		requests += r.requests
		calls += r.toolCalls
	}

	n := len(group)

	return fmt.Sprintf("×%d tokens %s requests %s tool calls %s", n, meanK(tokens, n), mean(requests, n), mean(calls, n))
}

func mean(sum, n int) string {
	if n == 0 {
		return "-"
	}

	return fmt.Sprintf("%.1f", float64(sum)/float64(n))
}
