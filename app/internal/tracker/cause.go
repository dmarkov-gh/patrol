package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	causeOld     = "old"
	causeUnknown = "unknown"
)

// Misses are the checks that can have missed a bug.
func Misses() []string { return []string{"tests", "review", "design"} }

// CheckCause requires of a bug's groom the issue that brought it, `old` or `unknown`, and with an issue what missed it;
// the groom of another item loses both.
func (s *Store) CheckCause(ctx context.Context, id int64, g *Groom) error {
	var (
		category Category
		kept     int64
	)

	err := s.db.QueryRowContext(ctx, `SELECT category, caused_by FROM item WHERE id = ?`, id).Scan(&category, &kept)
	if err != nil {
		return fmt.Errorf("item %d: %w", id, err)
	}

	if category != CategoryBug {
		g.CausedBy, g.MissedBy = "", ""

		return nil
	}

	g.CausedBy = strings.TrimPrefix(strings.TrimSpace(g.CausedBy), "#")
	if g.CausedBy == causeOld || g.CausedBy == causeUnknown {
		return nil
	}

	cause, err := strconv.ParseInt(g.CausedBy, 10, 64)
	if err != nil || cause <= 0 {
		return invalid("caused_by %q of a bug: answer the number of the issue that brought it, %s or %s",
			g.CausedBy, causeOld, causeUnknown)
	}

	// A kept cause may be pruned since.
	if cause != kept {
		if err := s.checkLanded(ctx, id, cause); err != nil {
			return err
		}
	}

	if !slices.Contains(Misses(), g.MissedBy) {
		return invalid("missed_by %q: with caused_by #%d name what missed the bug: %s", g.MissedBy, cause,
			strings.Join(Misses(), ", "))
	}

	return nil
}

func (s *Store) checkLanded(ctx context.Context, id, cause int64) error {
	var sha string

	err := s.db.QueryRowContext(ctx, `SELECT sha FROM item WHERE id = ? AND id != ? AND kind = ?`, cause, id, KindIssue).Scan(&sha)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("item %d: %w", cause, err)
	}

	if sha == "" {
		return invalid("caused_by #%d is no other landed issue: answer one, %s for a deleted or older commit, or %s",
			cause, causeOld, causeUnknown)
	}

	return nil
}
