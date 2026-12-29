package tracker

import "testing"

func TestRetriedByUserAfter(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	want := func(want int64) {
		t.Helper()

		got, err := s.RetriedByUserAfter(ctx, id)
		noErr(t, err)

		if got != want {
			t.Errorf("retried by user after %d, want %d", got, want)
		}
	}

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RolePatrol, StepCode, "", 0))
	noErr(t, s.Retry(ctx, id, RoleSteward, StepReview, "", 0))
	noErr(t, s.Retry(ctx, id, AuthorUser, StepChecks, "", 0))
	want(0)

	noErr(t, s.Retry(ctx, id, AuthorUser, StepReview, "", 0))
	want(code.ID)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "", 0))
	want(code.ID)
}
