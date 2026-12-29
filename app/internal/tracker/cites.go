package tracker

import (
	"cmp"
	"context"
	"regexp"
	"slices"

	"patrol/internal/contract"
	"patrol/internal/journal"
)

// citedRule is a rule id opening a design-md or ux finding's text or a text merged into it after "; ".
var citedRule = regexp.MustCompile("(?:^|; )`?([a-z][a-z0-9-]*)`? · ")

// citedRules are the rule ids text cites, sorted.
func citedRules(text string) []string {
	matches := citedRule.FindAllStringSubmatch(text, -1)

	rules := make([]string, 0, len(matches))
	for _, m := range matches {
		rules = append(rules, m[1])
	}

	slices.Sort(rules)

	return slices.Compact(rules)
}

// logCites journals the design rules the findings cite, on no item: deleting the item keeps them for journal_keep.
func (t *txn) logCites(ctx context.Context, role string, item, step int64, findings []contract.Finding) error {
	for i := range findings {
		f := &findings[i]

		if f.Check != contract.CheckDesignMD {
			continue
		}

		for _, rule := range citedRules(f.Text) {
			err := t.record(ctx, &journal.Event{At: t.at, Kind: EventCited, Actor: role, Text: f.Text},
				map[string]any{"rule": rule, "item": item, keyStep: step})
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// DesignCites counts by rule the cites journaled at or after since, each with its newest, whose Item is 0 once deleted.
func (s *Store) DesignCites(ctx context.Context, since int64) ([]RuleCite, error) {
	by := map[string]RuleCite{}

	err := s.eachRow(ctx, `SELECT payload ->> 'rule', at, seq,
		coalesce((SELECT id FROM item WHERE item.id = event.payload ->> 'item'), 0) FROM event
		WHERE kind = ? AND at >= ? ORDER BY at, seq`, []any{EventCited, since}, func(scan func(...any) error) error {
		var c RuleCite
		if err := scan(&c.Rule, &c.Last, &c.Seq, &c.Item); err != nil {
			return err
		}

		c.Cites = by[c.Rule].Cites + 1
		by[c.Rule] = c

		return nil
	})
	if err != nil {
		return nil, err
	}

	out := make([]RuleCite, 0, len(by))
	for _, c := range by {
		out = append(out, c)
	}

	slices.SortFunc(out, func(a, b RuleCite) int { return cmp.Compare(a.Rule, b.Rule) })

	return out, nil
}
