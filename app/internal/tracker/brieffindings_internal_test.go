package tracker

import (
	"strings"
	"testing"

	"patrol/internal/contract"
)

func TestCoderBriefTakesBothChecksOfTheRound(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	end := func(step, role, result string, findings ...contract.Finding) {
		st, err := s.StartStep(ctx, id, step, role, Tier{})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: result, Output: Output{Findings: findings}})
		noErr(t, err)
	}
	blocker := func(text string) contract.Finding {
		return contract.Finding{Severity: contract.SeverityBlocker, Path: "a.go", Line: 1, Text: text}
	}
	should := func(text string) contract.Finding {
		return contract.Finding{Severity: contract.SeverityShould, Path: "a.go", Line: 1, Text: text}
	}

	end(StepCode, RoleCoder, ResDone)
	end(StepDesign, RoleDesigner, ResFindings, blocker("old"))
	end(StepCode, RoleCoder, ResDone)
	end(StepReview, RoleReviewer, ResFindings, blocker("review"), blocker("shared"), should("both"))

	designer, err := s.Brief(ctx, id, RoleDesigner)
	noErr(t, err)

	if strings.Contains(designer, "— review") || strings.Contains(designer, "— shared") {
		t.Errorf("designer brief has the review round the coder has yet to answer:\n%s", designer)
	}

	end(StepDesign, RoleDesigner, ResFindings, blocker("design"), should("shared"), should("both"), should("pad"))

	brief, err := s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	for text, want := range map[string]int{"review": 1, "design": 1, "shared": 1, "both": 1, "pad": 1, "old": 0} {
		if got := strings.Count(brief+"\n", "a.go:1 — "+text+"\n"); got != want {
			t.Errorf("%q listed %d times, want %d", text, got, want)
		}
	}

	for _, title := range []string{"review round 1 blockers", "design round 2 blockers", "review round 1 shoulds", "design round 2 shoulds"} {
		if !strings.Contains(brief, title) {
			t.Errorf("coder brief lacks %q:\n%s", title, brief)
		}
	}

	if strings.Contains(brief, " · plan ") {
		t.Errorf("coder brief carries the shape line:\n%s", brief)
	}
}
