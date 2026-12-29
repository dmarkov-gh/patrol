package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/contract"
)

// PlannedPaths is the plans' paths and groomFiles' protected and risky ones; with no plan, all of groomFiles.
func PlannedPaths(steps []Step, groomFiles []string) []string {
	var planned []string

	found := false

	for k := range steps {
		if steps[k].Step != StepPlan || steps[k].Result != ResPlan || steps[k].Output.Plan == nil {
			continue
		}

		found = true

		planned = append(planned, steps[k].Output.Plan.Paths()...)
	}

	if !found {
		return groomFiles
	}

	for _, p := range groomFiles {
		if !Extendable(p) {
			planned = append(planned, p)
		}
	}

	return planned
}

// StillOutside are the paths the done code step code left outside the plan that nothing names by now; a groom after
// that step names its files even beside a plan.
func StillOutside(paths []string, steps []Step, groomFiles []string, code int64) []string {
	named := PlannedPaths(steps, groomFiles)
	if slices.ContainsFunc(steps, func(s Step) bool { return s.Step == StepGroom && s.Result == ResGroomed && s.ID > code }) {
		named = slices.Concat(named, groomFiles)
	}

	if len(named) == 0 {
		return paths
	}

	var out []string

	found := contract.Outside(paths, named, nil, Extendable)
	for k := range found {
		out = append(out, found[k].Path)
	}

	return out
}

// findingsSince is the ID of the last code step before the newest review or design step, 0 when none.
func findingsSince(steps []Step) int64 {
	newest := lastOf(steps, StepReview, StepDesign)
	if newest == nil {
		return 0
	}

	var code int64

	for k := range steps {
		if steps[k].Step == StepCode && steps[k].ID < newest.ID {
			code = steps[k].ID
		}
	}

	return code
}

// briefedRounds are the newest review and design rounds with findings since the code step before the newest of them.
func briefedRounds(steps []Step) []*Step {
	code := findingsSince(steps)

	var rounds []*Step

	for _, step := range []string{StepReview, StepDesign} {
		if c := lastOf(steps, step); c != nil && c.ID > code && c.Result == ResFindings {
			rounds = append(rounds, c)
		}
	}

	return rounds
}

// openRounds are the briefedRounds no done code step came after: the ones the coder has yet to answer.
func openRounds(steps []Step) []*Step {
	rounds := briefedRounds(steps)
	if code := lastDoneCode(steps); code != nil {
		rounds = slices.DeleteFunc(rounds, func(c *Step) bool { return c.ID < code.ID })
	}

	return rounds
}

// BriefedBlockers are the blockers the coder's brief lists to fix.
func BriefedBlockers(steps []Step) []contract.Finding {
	rounds := openRounds(steps)
	out := make([]contract.Finding, 0, len(rounds))

	for _, c := range rounds {
		out = append(out, contract.Only(c.Output.Findings, contract.SeverityBlocker)...)
	}

	return out
}

// BriefedRiders are the shoulds and nits the coder's brief lists to fix, without those in skip.
func BriefedRiders(steps []Step, skip []contract.Finding) []contract.Finding {
	rounds := openRounds(steps)
	out := make([]contract.Finding, 0, len(rounds))

	for _, c := range rounds {
		out = append(out, ridersOf(c, contract.SeverityShould, skip)...)
		out = append(out, ridersOf(c, contract.SeverityNit, skip)...)
	}

	return out
}

// ridersOf are the round's findings of sev that are neither routed nor in skip.
func ridersOf(c *Step, sev contract.Severity, skip []contract.Finding) []contract.Finding {
	return slices.DeleteFunc(contract.Only(c.Output.Findings, sev), func(f contract.Finding) bool {
		return f.Routed != "" || slices.ContainsFunc(skip, func(g contract.Finding) bool { return contract.SameFinding(&f, &g) })
	})
}

// codeEnded is the event seq at which the last done code step ended; 0 when none.
func (s *Store) codeEnded(ctx context.Context, id int64, steps []Step) (int64, error) {
	st := lastDoneCode(steps)
	if st == nil {
		return 0, nil
	}

	var seq int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM event WHERE item = ? AND kind = ? AND step = ?`,
		id, EventEnded, st.ID).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("code end of #%d: %w", id, err)
	}

	return seq, nil
}

// RequiredFindings are those the newest Rework since the last done code step picked to fix.
func (s *Store) RequiredFindings(ctx context.Context, id int64, steps []Step) ([]contract.Finding, error) {
	since, err := s.codeEnded(ctx, id, steps)
	if err != nil {
		return nil, err
	}

	var raw string

	err = s.db.QueryRowContext(ctx, `SELECT payload -> 'fix' FROM event WHERE item = ? AND kind = ? AND seq > ?
		AND json_array_length(payload, '$.fix') > 0 ORDER BY seq DESC LIMIT 1`, id, EventFindings, since).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	var out []contract.Finding
	if err == nil {
		err = json.Unmarshal([]byte(raw), &out)
	}

	if err != nil {
		return nil, fmt.Errorf("required findings of #%d: %w", id, err)
	}

	return out, nil
}
