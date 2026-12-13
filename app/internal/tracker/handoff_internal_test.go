package tracker

import (
	"strings"
	"testing"

	"patrol/internal/contract"
)

func TestBriefHandoffs(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	end := func(step, role, result, mark string) {
		t.Helper()

		st, err := s.StartStep(ctx, id, step, role, Tier{})
		noErr(t, err)

		out := Output{Handoff: &contract.Handoff{Reads: []string{mark + ".go:1"}, Decisions: []string{mark + " decided"},
			State: mark + " state", Left: []string{mark + " left"}}}
		_, err = s.EndStep(ctx, st.ID, &End{Result: result, Output: out})
		noErr(t, err)
	}

	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	end(StepGroom, RoleLead, ResGroomed, "lead")
	end(StepCode, RoleCoder, ResDone, "coder1")
	end(StepCode, RoleCoder, ResDone, "coder2")
	end(StepReview, RoleReviewer, ResClean, "reviewer")

	for _, c := range []struct {
		role string
		want []string
		not  []string
	}{
		{RoleCoder, []string{"lead.go:1", "coder2 decided"}, []string{"coder1", "reviewer"}},
		{RoleReviewer, []string{"lead.go:1", "coder2 left", "reviewer state"}, []string{"coder1"}},
	} {
		b, err := s.Brief(ctx, id, c.role)
		noErr(t, err)

		for _, w := range c.want {
			if !strings.Contains(b, w) {
				t.Errorf("%s brief lacks %q:\n%s", c.role, w, b)
			}
		}

		for _, w := range c.not {
			if strings.Contains(b, w) {
				t.Errorf("%s brief holds %q:\n%s", c.role, w, b)
			}
		}
	}
}
