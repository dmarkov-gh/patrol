package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
)

const (
	// ReasonOutsideTick is the decision of an item whose worktree patrol works on outside the tick.
	ReasonOutsideTick = "patrol works on its worktree outside the tick"
	// ReasonProblem starts the decision of an item its flagged problem holds.
	ReasonProblem = "problem: "

	// commentProblem is the problem of a user comment's hand-over, no failure.
	commentProblem = "needs you: user comment"

	watchIdle = 15 * time.Minute
)

// Stalled is the issue's stall as of now, nil for none; steps are all the item's. A wait for a slot, a limit, a land,
// another issue or the user, an ask listing the issue included, is none.
func (s *Store) Stalled(ctx context.Context, i *Item, steps []Step, now time.Time) (*Stall, error) {
	if i.Kind != KindIssue || i.State != StateWorking || i.Run == RunStop ||
		slices.ContainsFunc(steps, func(st Step) bool { return st.Ended == 0 }) {
		return nil, nil //nolint:nilnil // no stall
	}

	var ended int64
	for k := range steps {
		ended = max(ended, steps[k].Ended)
	}

	var moved, landWait int64

	// An open land wait counts as now.
	err := s.readDB().QueryRowContext(ctx, `SELECT (SELECT coalesce(max(at), 0) FROM event WHERE item = ? AND kind = ?
		AND payload ->> 'to' = ? AND payload ->> 'from' <> ?),
		coalesce((SELECT CASE ended WHEN 0 THEN ? ELSE ended END FROM item_land_wait WHERE item = ?), 0)`,
		i.ID, EventState, StateWorking, StateWorking, now.Unix(), i.ID).Scan(&moved, &landWait)
	if err != nil {
		return nil, fmt.Errorf("item %d in working: %w", i.ID, err)
	}

	since := cmp.Or(max(ended, moved, landWait), i.Created)
	if now.Sub(time.Unix(since, 0)) <= watchIdle {
		return nil, nil //nolint:nilnil // no stall
	}

	d, ok, err := s.Decision(ctx, i.ID)
	if err != nil || !ok || d.Reason != ReasonOutsideTick && !strings.HasPrefix(d.Reason, ReasonProblem) {
		return nil, err
	}

	reason, held := strings.CutPrefix(d.Reason, ReasonProblem)
	if !held {
		var problem string

		err = s.readDB().QueryRowContext(ctx, `SELECT text FROM event WHERE item = ? AND kind = ? AND at >= ? AND text <> ?
			ORDER BY seq DESC LIMIT 1`, i.ID, EventProblem, since, commentProblem).Scan(&problem)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("problem of #%d: %w", i.ID, err)
		}

		if problem == "" && now.Sub(time.Unix(d.At, 0)) <= watchIdle {
			return nil, nil //nolint:nilnil // no stall
		}

		reason = cmp.Or(problem, d.Reason)
	}

	if asked, werr := bus.WaitsListed(ctx, s.readDB(), i.ID); werr != nil || asked {
		return nil, werr
	}

	return &Stall{Since: since, Reason: reason}, nil
}
