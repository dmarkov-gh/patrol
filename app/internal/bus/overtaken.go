package bus

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/store"
)

// EndOvertaken cancels, with no message, the idle event subscriptions of kind whose Text starts with prefix and whose
// `new` match lacks the value now holds for their `section.key`.
func EndOvertaken(ctx context.Context, q store.Querier, kind, prefix string, now map[string]string, at int64) error {
	list, err := store.All(ctx, q, scanSubscription,
		`SELECT `+subColumns+` FROM subscription WHERE state = ? AND kind = ? AND fixed = 0 AND at = 0 AND due = 0`,
		subOpen, kind)
	if err != nil {
		return fmt.Errorf("overtaken subscriptions: %w", err)
	}

	for i := range list {
		s := &list[i]
		want := s.Match["new"]
		name := strings.Join(s.Match["section"], "") + "." + strings.Join(s.Match["key"], "")

		if !strings.HasPrefix(s.Text, prefix) || len(want) == 0 || slices.Contains(want, now[name]) {
			continue
		}

		_, err = store.Exec(ctx, q, `UPDATE subscription SET state = ?, reason = 'overtaken', closed_at = ? WHERE id = ?`,
			subCancelled, at, s.ID)
		if err != nil {
			return fmt.Errorf("end overtaken subscription %d: %w", s.ID, err)
		}
	}

	return nil
}
