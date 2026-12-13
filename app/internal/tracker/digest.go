package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"patrol/internal/journal"
	"patrol/internal/store"
)

// Unblocks is the steward's line for e, an item landing: `#N landed SHA` and ` may unblock #M` for each stuck issue whose
// text names a path or test the commit changed (touched); "" for no match. It reads only through q.
func (s *Store) Unblocks(
	ctx context.Context, q store.Querier, e *journal.Event, touched func(ctx context.Context, sha string) []string,
) (string, error) {
	if e.Kind != EventState || e.Actor == RoleSteward {
		return "", nil
	}

	var p struct {
		To State `json:"to"`
	}

	_ = json.Unmarshal(e.Payload, &p)

	if p.To != StateLanded {
		return "", nil
	}

	var sha string

	err := q.QueryRowContext(ctx, `SELECT sha FROM item WHERE id = ?`, e.Item).Scan(&sha)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("item %d sha: %w", e.Item, err)
	}

	if sha == "" {
		return "", nil
	}

	stuck, err := s.stuck(ctx, q)
	if err != nil {
		return "", err
	}

	may := unblocks(stuck, e.Item, touched(ctx, sha))
	if may == "" {
		return "", nil
	}

	return fmt.Sprintf("#%d landed %s%s", e.Item, sha, may), nil
}

// stuckItem is a working item, the texts that say what stops it and when its problem was journaled.
type stuckItem struct {
	id    int64
	at    int64
	texts []string
}

// stuck is the working issues with a `needs you:` problem newer than their last step start: that text and the last ended step's report.
func (s *Store) stuck(ctx context.Context, q store.Querier) ([]stuckItem, error) {
	ids, err := store.All(ctx, q, func(sc store.Scanner) (int64, error) {
		var id int64

		err := sc.Scan(&id)

		return id, err
	}, `SELECT id FROM item WHERE kind = 'issue' AND state = ? ORDER BY id`, StateWorking)
	if err != nil {
		return nil, fmt.Errorf("working issues: %w", err)
	}

	var out []stuckItem

	for _, id := range ids {
		var (
			at   int64
			text string
		)

		err = q.QueryRowContext(ctx, `SELECT at, text FROM event WHERE item = ? AND kind = ?
			AND text LIKE 'needs you:%'
			AND seq > coalesce((SELECT max(seq) FROM event WHERE item = ? AND kind = ?), 0)
			ORDER BY seq DESC LIMIT 1`, id, EventProblem, id, EventStarted).Scan(&at, &text)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("item %d problem: %w", id, err)
		}

		texts := []string{text}

		var report string

		err = q.QueryRowContext(ctx, `SELECT coalesce(json_extract(output, '$.report'), '') FROM item_step
			WHERE item = ? AND attempt = (SELECT attempt FROM item WHERE id = ?) AND ended != 0 ORDER BY id DESC LIMIT 1`,
			id, id).Scan(&report)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("item %d last step: %w", id, err)
		}

		if err == nil {
			texts = append(texts, report)
		}

		out = append(out, stuckItem{id: id, at: at, texts: texts})
	}

	return out, nil
}

// unblocks is ` may unblock #M` for each item but the landed one whose texts name a token.
func unblocks(stuck []stuckItem, landed int64, tokens []string) string {
	var b strings.Builder

	for _, si := range stuck {
		if si.id == landed || !namesAny(si.texts, tokens) {
			continue
		}

		fmt.Fprintf(&b, " may unblock #%d", si.id)
	}

	return b.String()
}

func namesAny(texts, tokens []string) bool {
	for _, tok := range tokens {
		for _, text := range texts {
			if tok != "" && strings.Contains(text, tok) {
				return true
			}
		}
	}

	return false
}
