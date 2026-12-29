package bus

import "strings"

// aboutQuery reads the roots About answers for s, newest first under a Limit, and its arguments; empty for a subject naming none.
func aboutQuery(s *Subject) (query string, args []any) {
	where, args := s.match()
	if where == "" {
		return "", nil
	}

	kinds, comments := s.Kinds, ``
	if len(kinds) == 0 {
		kinds, comments = ConversationKinds(), ` OR d.channel = 'item'`
	}

	where += ` AND (d.kind IN (?` + strings.Repeat(`, ?`, len(kinds)-1) + `)` + comments + `)`

	for _, k := range kinds {
		args = append(args, k)
	}

	if s.To != "" {
		where += ` AND d.recipient = ?`

		args = append(args, s.To)
	}

	if s.To == SubscriberUser {
		where += ` AND d.not_before <= unixepoch()`
	}

	if s.At > 0 {
		where += ` AND d.at <= ?`

		args = append(args, s.At)
	}

	order := ` ORDER BY d.id`
	if s.Limit > 0 {
		order = ` ORDER BY d.id DESC LIMIT ?`

		args = append(args, s.Limit)
	}

	return `SELECT ` + threadColumns() + ` FROM delivery d
		WHERE d.kind <> 'reply' AND d.channel <> 'call' AND ` + where + order, args
}

// repliesQuery reads the replies to n rows, oldest first; reply_to > 0 lets SQLite use the partial index.
func repliesQuery(n int) string {
	return `SELECT ` + threadColumns() + ` FROM delivery d
		WHERE d.kind = 'reply' AND d.reply_to > 0 AND d.reply_to IN (?` + strings.Repeat(`, ?`, n-1) + `) ORDER BY d.id`
}
