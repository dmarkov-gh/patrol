package issueflow

import (
	"context"
	"errors"
	"fmt"

	"patrol/internal/tracker"
)

// checkCauses checks the cause every groom of the answer names, a split's parts by the issue's category.
func (r *Runner) checkCauses(ctx context.Context, id int64, end *tracker.End) error {
	var grooms []*tracker.Groom

	switch end.Result {
	case tracker.ResGroomed:
		grooms = append(grooms, end.Output.Groom)
	case tracker.ResSplit:
		for k := range end.Output.Parts {
			grooms = append(grooms, end.Output.Parts[k].Groom)
		}
	}

	for _, g := range grooms {
		if g == nil {
			continue
		}

		err := r.t.CheckCause(ctx, id, g)
		if errors.Is(err, tracker.ErrInvalid) {
			return fmt.Errorf("%w: %w", errNoResult, err)
		}

		if err != nil {
			return err
		}
	}

	return nil
}
