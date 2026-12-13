package tracker

import (
	"cmp"
	"context"
	"fmt"
	"slices"
)

// Staffed is what the done issues whose role ran at one tier took, summed; an issue counts once per tier it ran.
type Staffed struct {
	Role         string `json:"role"`
	Tier         string `json:"tier"`
	Size         string `json:"size"`
	Issues       int    `json:"issues"`
	CodeRounds   int    `json:"code_rounds"`
	ReviewRounds int    `json:"review_rounds"`
	Retakes      int    `json:"retakes"` // issues taken into work more than once
	Experts      int    `json:"experts"`
	Tokens       int    `json:"tokens"`
}

// Staffing sums the issues done since by the tier each staffed role ran at, to show which tiers the work outgrew.
func (s *Store) Staffing(ctx context.Context, since int64) ([]Staffed, error) {
	ids, err := s.doneSince(ctx, since)
	if err != nil {
		return nil, err
	}

	byKey := map[[3]string]*Staffed{}

	for _, id := range ids {
		i, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}

		steps, err := s.AllSteps(ctx, id)
		if err != nil {
			return nil, err
		}

		rows, err := s.statRows(ctx, id, idSet{})
		if err != nil {
			return nil, err
		}

		st := tally(&i, steps, nil, rows[id], 0)

		for _, key := range staffedKeys(i.Size, steps) {
			r := byKey[key]
			if r == nil {
				r = &Staffed{Role: key[0], Tier: key[1], Size: key[2]}
				byKey[key] = r
			}

			r.add(&st)
		}
	}

	out := make([]Staffed, 0, len(byKey))
	for _, r := range byKey {
		out = append(out, *r)
	}

	slices.SortFunc(out, func(a, b Staffed) int {
		return cmp.Or(cmp.Compare(a.Role, b.Role), cmp.Compare(a.Tier, b.Tier), cmp.Compare(a.Size, b.Size))
	})

	return out, nil
}

func (r *Staffed) add(st *Stats) {
	r.Issues++
	r.CodeRounds += st.Stages[StepCode].Steps
	r.ReviewRounds += st.Stages[StepReview].Steps
	r.Tokens += st.Tokens

	if st.Attempts > 1 {
		r.Retakes++
	}

	for _, u := range st.Experts {
		r.Experts += u.Steps
	}
}

// staffedKeys are the distinct role, tier and size the item's staffed steps ran at.
func staffedKeys(size string, steps []Step) [][3]string {
	var out [][3]string

	for k := range steps {
		sp := &steps[k]
		if sp.Role != RoleArchitect && sp.Role != RoleCoder && sp.Role != RoleReviewer {
			continue
		}

		key := [3]string{sp.Role, Tier{Model: sp.Model, Effort: sp.Effort}.String(), size}
		if !slices.Contains(out, key) {
			out = append(out, key)
		}
	}

	return out
}

func (s *Store) doneSince(ctx context.Context, since int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM item WHERE kind = 'issue' AND state = ? AND closed >= ? ORDER BY id`, StateDone, since)
	if err != nil {
		return nil, fmt.Errorf("staffing: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []int64

	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("staffing: %w", err)
		}

		out = append(out, id)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("staffing: %w", err)
	}

	return out, nil
}
