package area

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// SetFirstOutput stores the first output of a run about to be resumed, kept until the run ends.
func (r *Runs) SetFirstOutput(ctx context.Context, run int64, out *Output) error {
	raw, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("first output of run %d: %w", run, err)
	}

	const q = `INSERT INTO run_first_output (run, output) VALUES (?, ?) ON CONFLICT (run) DO UPDATE SET output = excluded.output`

	if _, err = r.DB.ExecContext(ctx, q, run, string(raw)); err != nil {
		return fmt.Errorf("first output of run %d: %w", run, err)
	}

	return nil
}

// FirstOutput is the first output of a resumed run, nil for a run not resumed.
func (r *Runs) FirstOutput(ctx context.Context, run int64) (*Output, error) {
	var raw string

	err := r.DB.QueryRowContext(ctx, `SELECT output FROM run_first_output WHERE run = ?`, run).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // a run not resumed has none
	}

	if err != nil {
		return nil, fmt.Errorf("first output of run %d: %w", run, err)
	}

	var out Output
	if err = json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("first output of run %d: %w", run, err)
	}

	return &out, nil
}

// DropFirstOutput forgets the first output of a run.
func (r *Runs) DropFirstOutput(ctx context.Context, run int64) error {
	if _, err := r.DB.ExecContext(ctx, `DELETE FROM run_first_output WHERE run = ?`, run); err != nil {
		return fmt.Errorf("first output of run %d: %w", run, err)
	}

	return nil
}
