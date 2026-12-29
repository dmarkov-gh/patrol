package dashboard

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/gate"
	"patrol/internal/textcut"
	"patrol/internal/web"
)

const (
	talkLimit = 6
	talkText  = 120
	patrolCmd = "scripts/patrol "
)

// SessionTalk is the patrol calls with their answers and the messages to each session since span ago, newest first.
func SessionTalk(ctx context.Context, db *sql.DB, root string, now time.Time, span time.Duration) ([]web.TalkRow, error) {
	since := now.Add(-span).Unix()
	rootCmd := root + "/bin/patrol "

	out, err := talkRows(ctx, db, rootCmd, false, `SELECT at, session, command, verdict, reason, result FROM call
		WHERE at > ? AND session <> '' AND (verdict = ? OR substr(command, 1, length(?)) = ? OR substr(command, 1, length(?)) = ?)
		ORDER BY id DESC`, since, gate.Deny, patrolCmd, patrolCmd, rootCmd, rootCmd)
	if err != nil {
		return nil, err
	}

	in, err := talkRows(ctx, db, rootCmd, true, bus.SessionMail, since)
	if err != nil {
		return nil, err
	}

	rows := slices.Concat(out, in)
	slices.SortStableFunc(rows, func(x, y web.TalkRow) int { return cmp.Compare(y.At, x.At) })

	n := map[string]int{}

	return slices.DeleteFunc(rows, func(r web.TalkRow) bool {
		n[r.Session]++

		return n[r.Session] > talkLimit
	}), nil
}

// PatrolMail is what patrol told sessions since span ago, newest first, each with its target's kind and task.
func PatrolMail(ctx context.Context, db *sql.DB, now time.Time, span time.Duration) ([]web.MailRow, error) {
	rows, err := bus.MailFrom(ctx, db, patrolName, now.Add(-span).Unix(), talkLimit)
	if err != nil {
		return nil, fmt.Errorf("patrol mail: %w", err)
	}

	var out []web.MailRow

	for i := range rows {
		r := web.MailRow{At: rows[i].At, To: rows[i].To, Kind: rows[i].Kind, Task: rows[i].Task}
		r.Text = talkLine(strings.TrimPrefix(strings.TrimSpace(rows[i].Text), "patrol: "))
		out = append(out, r)
	}

	return out, nil
}

// EndedSessions are the sessions that ended since span ago, newest first.
func EndedSessions(ctx context.Context, db *sql.DB, now time.Time, span time.Duration) ([]web.EndedRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, kind, task_key, item_kind, ended_at FROM session WHERE ended_at > ?
		ORDER BY ended_at DESC LIMIT ?`, now.Add(-span).Unix(), talkLimit)
	if err != nil {
		return nil, fmt.Errorf("ended sessions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []web.EndedRow

	for rows.Next() {
		var r web.EndedRow

		if err = rows.Scan(&r.Name, &r.Kind, &r.Task, &r.Item, &r.At); err != nil {
			return nil, fmt.Errorf("ended sessions: %w", err)
		}

		out = append(out, r)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("ended sessions: %w", err)
	}

	return out, nil
}

// FeatureEnded lists a feature's sessions that ended within Span, at most Limit.
type FeatureEnded struct {
	DB       *sql.DB
	Manifest *features.Manifest
	Span     time.Duration
	Limit    int
}

// Ended is the sessions of feature that ended within Span, newest first.
func (l FeatureEnded) Ended(ctx context.Context, feature string) ([]web.EndedRow, error) {
	rows, err := l.DB.QueryContext(ctx, `SELECT name, kind, task_key, item_kind, ended_at FROM session WHERE ended_at > ?
		ORDER BY ended_at DESC`, time.Now().Add(-l.Span).Unix())
	if err != nil {
		return nil, fmt.Errorf("feature sessions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	out := []web.EndedRow{}

	for rows.Next() && len(out) < l.Limit {
		var r web.EndedRow

		if err = rows.Scan(&r.Name, &r.Kind, &r.Task, &r.Item, &r.At); err != nil {
			return nil, fmt.Errorf("feature sessions: %w", err)
		}

		if l.Manifest.OfSession(r.Name, r.Kind, r.Task, r.Item) == feature {
			out = append(out, r)
		}
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("feature sessions: %w", err)
	}

	return out, nil
}

// talkRows reads at, session, text (a message's sender follows its target), verdict, reason, result; in marks messages.
func talkRows(ctx context.Context, db *sql.DB, rootCmd string, in bool, query string, args ...any) ([]web.TalkRow, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("session talk: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []web.TalkRow

	for rows.Next() {
		var r web.TalkRow

		var verdict, reason, result string

		if in {
			err = rows.Scan(&r.At, &r.Session, &r.From, &r.Text, &reason, &result)
		} else {
			err = rows.Scan(&r.At, &r.Session, &r.Text, &verdict, &reason, &result)
		}

		if err != nil {
			return nil, fmt.Errorf("session talk: %w", err)
		}

		r.In = in
		r.Shell = !in && !strings.HasPrefix(r.Text, patrolCmd) && !strings.HasPrefix(r.Text, rootCmd)
		r.Text = talkLine(trimTalk(r.Text))

		if r.From == patrolName {
			r.From = ""
		}

		if verdict == gate.Deny {
			r.Answer, r.Denied = talkLine(reason), true
		} else {
			r.Answer = talkLine(dropStale(result))
		}

		out = append(out, r)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("session talk: %w", err)
	}

	return out, nil
}

// trimTalk drops what every row starts with: patrol's name on a message, the patrol binary on a command.
func trimTalk(s string) string {
	s = strings.TrimSpace(s)

	if i := strings.Index(s, "/bin/patrol "); i >= 0 && strings.HasPrefix(s, "/") {
		return s[i+len("/bin/patrol "):]
	}

	return strings.TrimPrefix(strings.TrimPrefix(s, patrolCmd), "patrol: ")
}

// dropStale removes the leading stale-build warning lines of a call's result.
func dropStale(s string) string {
	for {
		line, rest, _ := strings.Cut(s, "\n")
		if !strings.HasPrefix(line, "patrol: ") || !strings.HasSuffix(line, web.StaleTail) {
			return s
		}

		s = rest
	}
}

// talkLine keeps the first line of s, at most talkText runes of it.
func talkLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")

	return textcut.Ellipsis(s, talkText)
}
