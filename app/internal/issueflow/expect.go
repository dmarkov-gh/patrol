package issueflow

import (
	"context"
	"fmt"

	"patrol/internal/boardhealth"
	"patrol/internal/tracker"
)

// expectPrompt lists the Health figures a groom's `expect` may name and the expectation the issue carries.
func (r *Runner) expectPrompt(ctx context.Context, id int64) (string, error) {
	var out string

	if r.figures != nil {
		list, err := r.figures(ctx)
		if err != nil {
			return "", err
		}

		if list != "" {
			out = "Health figures an `expect` may name, with last week's values: " + list + ".\n"
		}
	}

	e, err := r.t.ExpectOf(ctx, id)
	if err != nil || e == nil {
		return out, err
	}

	return out + fmt.Sprintf("The issue carries `expect`: %#q from %s to %s, %d days after the land.\n", e.Figure, e.From, e.To, e.Days), nil
}

// putExpect stores the expectation a groom set or corrected; a refused one leaves the stored one and says so on the issue.
func (r *Runner) putExpect(ctx context.Context, id int64, e *tracker.Expect) {
	if e == nil {
		return
	}

	checked, err := boardhealth.CheckExpect(e)
	if err == nil {
		err = r.t.SetExpect(ctx, id, checked)
	}

	if err != nil {
		r.note(ctx, id, fmt.Sprintf("The groom's `expect` is not stored: %v.", err))
	}
}
