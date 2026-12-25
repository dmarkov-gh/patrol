package tracker

import (
	"strings"
	"testing"

	"patrol/internal/contract"
)

func TestBriefKey(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	keyed := func() string {
		t.Helper()

		text, key, err := s.KeyedBrief(ctx, id, RoleCoder)
		noErr(t, err)

		plain, err := s.Brief(ctx, id, RoleCoder)
		noErr(t, err)

		if key == "" || text != plain {
			t.Fatalf("key %q, texts equal %t", key, text == plain)
		}

		return key
	}
	review := func(state string) {
		t.Helper()

		st, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
		noErr(t, err)
		noErr(t, s.SetBrief(ctx, st.ID, keyed()))
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{Handoff: &contract.Handoff{State: state}}})
		noErr(t, err)

		st, err = s.StartStep(ctx, id, StepReview, RoleReviewer, Tier{})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResFindings, Output: Output{Findings: []contract.Finding{
			{Severity: contract.SeverityBlocker, Path: "a.go", Text: "nil"}}}})
		noErr(t, err)
	}

	review("first")

	first := keyed()

	review("second")

	_, err := s.AddComment(ctx, id, RolePatrol, "restarted", 0)
	noErr(t, err)

	if keyed() != first {
		t.Error("an equal rerun moved the key")
	}

	_, err = s.AddComment(ctx, id, RoleSteward, "look at b.go", 0)
	noErr(t, err)

	told := keyed()
	if told == first {
		t.Error("the leader's comment kept the key")
	}

	noErr(t, s.PutDoc(ctx, id, RoleArchitect, testPlan("one", "a.go")))

	if keyed() == told {
		t.Error("a changed plan kept the key")
	}
}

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
