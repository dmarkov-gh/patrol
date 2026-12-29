package issueflow

import (
	"testing"
	"time"

	"patrol/internal/tracker"
)

func TestDeputyPassWithoutALevel(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	land, _ := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")
	groom, _, _ := groomAsked(t, r, f)
	noErr(t, r.t.Problem(t.Context(), findingsLane(t, r), tracker.RolePatrol, "needs you: choose"))

	j := judges{}
	launched, ran := len(f.launched), len(f.ran)

	for _, ahead := range []time.Duration{0, 2 * time.Hour} {
		passAt(t, r, ahead, j.around(t))
	}

	var rows int

	noErr(t, dbOf(t, r).QueryRowContext(t.Context(),
		`SELECT (SELECT count(*) FROM deputy_told) + (SELECT count(*) FROM deputy_verdict)`).Scan(&rows))

	if rows != 0 || len(j.rows) != 0 || len(f.launched) != launched || len(f.ran) != ran {
		t.Errorf("%d rows, runs of %q, launched %v, ran %v; want nothing", rows, j.approvers(), f.launched[launched:], f.ran[ran:])
	}

	if !waitsAnswer(t, r, land) || !waitsAnswer(t, r, groom) {
		t.Error("the deputy answered an ask")
	}
}
