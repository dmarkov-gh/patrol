package tracker

import (
	"context"
	"fmt"
	"strings"
)

// NoticeKind names what a notice row remembers as already sent.
type NoticeKind string

// The notice kinds, one row per kind and item.
const (
	NoticeTold      NoticeKind = "told"
	NoticeFlagged   NoticeKind = "flagged"
	NoticeDirty     NoticeKind = "dirty"
	NoticeDescribed NoticeKind = "described"
	NoticeOrphaned  NoticeKind = "orphaned"
	NoticeUnready   NoticeKind = "unready"
	NoticeStalled   NoticeKind = "stalled"
)

// Notice is the text last sent of a kind for an item.
type Notice struct {
	Kind NoticeKind
	Item int64
	Text string
}

// UnsentKind names the message an unsent row holds.
type UnsentKind string

// The unsent kinds: a failed leader message, a failed feed write and a leader notice of an unreadable item.
const (
	UnsentTell    UnsentKind = "tell"
	UnsentProblem UnsentKind = "problem"
	UnsentNotice  UnsentKind = "notice"
)

// Unsent is a message that failed to send; Seq orders the queue, and the other fields but Expects are its key.
type Unsent struct {
	Seq        int64
	Kind       UnsentKind
	To         string
	Item       int64
	Task       string
	Step       int64
	Text, Hint string
	Expects    []string
}

// Notices reads every stored notice.
func (s *Store) Notices(ctx context.Context) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, item, text FROM notice ORDER BY kind, item`)
	if err != nil {
		return nil, fmt.Errorf("notices: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []Notice

	for rows.Next() {
		var n Notice
		if err = rows.Scan(&n.Kind, &n.Item, &n.Text); err != nil {
			return nil, fmt.Errorf("notices: %w", err)
		}

		out = append(out, n)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("notices: %w", err)
	}

	return out, nil
}

// Noticed says the text is the one last sent of a kind for an item.
func (s *Store) Noticed(ctx context.Context, kind NoticeKind, item int64, text string) (same bool, err error) {
	err = s.readDB().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notice WHERE kind = ? AND item = ? AND text = ?)`,
		kind, item, text).Scan(&same)
	if err != nil {
		return false, fmt.Errorf("noticed: %w", err)
	}

	return same, nil
}

// SetNotice stores the text last sent of a kind for an item; it writes only when the text changes.
func (s *Store) SetNotice(ctx context.Context, kind NoticeKind, item int64, text string) error {
	if same, err := s.Noticed(ctx, kind, item, text); err != nil || same {
		return err
	}

	_, err := s.db.ExecContext(ctx, `INSERT INTO notice (kind, item, text, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (kind, item) DO UPDATE SET text = excluded.text, at = excluded.at`, kind, item, text, s.now().Unix())
	if err != nil {
		return fmt.Errorf("set notice: %w", err)
	}

	return nil
}

// ClearNotices drops the item's notices of the kinds, every kind when none is named; it writes only when one exists.
func (s *Store) ClearNotices(ctx context.Context, item int64, kinds ...NoticeKind) error {
	where, args := `FROM notice WHERE item = ?`, []any{item}

	if len(kinds) > 0 {
		where += ` AND kind IN (?` + strings.Repeat(`, ?`, len(kinds)-1) + `)`

		for _, k := range kinds {
			args = append(args, k)
		}
	}

	exists, del := `SELECT EXISTS (SELECT 1 `+where+`)`, `DELETE `+where //nolint:gosec // only placeholders are joined

	var had bool
	if err := s.db.QueryRowContext(ctx, exists, args...).Scan(&had); err != nil {
		return fmt.Errorf("clear notices: %w", err)
	}

	if !had {
		return nil
	}

	if _, err := s.db.ExecContext(ctx, del, args...); err != nil {
		return fmt.Errorf("clear notices: %w", err)
	}

	return nil
}

// AddUnsent queues u at the end unless a row with its key waits.
func (s *Store) AddUnsent(ctx context.Context, u *Unsent) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO unsent (kind, to_agent, item, task, step, text, hint, expects, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Kind, u.To, u.Item, u.Task, u.Step, u.Text, u.Hint, strings.Join(u.Expects, ","), s.now().Unix())
	if err != nil {
		return fmt.Errorf("add unsent: %w", err)
	}

	return nil
}

// Unsent lists the queued messages of a kind in the order they were added.
func (s *Store) Unsent(ctx context.Context, kind UnsentKind) ([]Unsent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, kind, to_agent, item, task, step, text, hint, expects
		FROM unsent WHERE kind = ? ORDER BY seq`, kind)
	if err != nil {
		return nil, fmt.Errorf("unsent: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []Unsent

	for rows.Next() {
		var (
			u       Unsent
			expects string
		)

		if err = rows.Scan(&u.Seq, &u.Kind, &u.To, &u.Item, &u.Task, &u.Step, &u.Text, &u.Hint, &expects); err != nil {
			return nil, fmt.Errorf("unsent: %w", err)
		}

		if expects != "" {
			u.Expects = strings.Split(expects, ",")
		}

		out = append(out, u)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("unsent: %w", err)
	}

	return out, nil
}

// DropUnsent deletes the rows with u's key.
func (s *Store) DropUnsent(ctx context.Context, u *Unsent) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM unsent
		WHERE kind = ? AND to_agent = ? AND item = ? AND task = ? AND step = ? AND text = ? AND hint = ?`,
		u.Kind, u.To, u.Item, u.Task, u.Step, u.Text, u.Hint)
	if err != nil {
		return fmt.Errorf("drop unsent: %w", err)
	}

	return nil
}

// DropUnsentOf deletes the feed writes and notices queued for the item.
func (s *Store) DropUnsentOf(ctx context.Context, item int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM unsent WHERE item = ? AND kind IN (?, ?)`, item, UnsentProblem, UnsentNotice)
	if err != nil {
		return fmt.Errorf("drop unsent of: %w", err)
	}

	return nil
}
