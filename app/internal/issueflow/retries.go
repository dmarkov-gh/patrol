package issueflow

import (
	"context"

	"patrol/internal/tracker"
)

// savedFailure is the issue's stored rebase conflict; a store error is logged and read as none.
func (r *Runner) savedFailure(ctx context.Context, id int64) (failure, bool) {
	f, ok, err := r.t.Failure(ctx, id)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "steward: #%d failure: %v", id, err)

		return failure{}, false
	}

	return failure{kind: f.Kind, main: f.Main, tree: f.Tree, retryStep: f.RetryStep, retryAfter: f.RetryAfter,
		retrySeq: f.RetrySeq}, ok
}

func (r *Runner) storeFailure(ctx context.Context, id int64, f *failure) {
	err := r.t.SetFailure(ctx, id, &tracker.Failure{Kind: f.kind, Main: f.main, Tree: f.tree, RetryStep: f.retryStep,
		RetryAfter: f.retryAfter, RetrySeq: f.retrySeq})
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "steward: #%d failure: %v", id, err)
	}
}
