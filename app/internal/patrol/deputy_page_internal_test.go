package patrol

import (
	"fmt"
	"testing"

	"patrol/internal/deputy"
	"patrol/internal/journal"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestDeputyBoardHidesAVerdict(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		end                   tracker.VerdictEnd
		after                 func(t *testing.T, p *Patrol, row *tracker.DeputyVerdict)
		outcome, pick, result string
		hidden                bool
	}{
		"unsure, not answered": {tracker.VerdictEnd{Result: deputy.ResultUnsure, Reason: "no log"}, nil, outcomeJudged, "", "", true},
		"unsure, answered":     {tracker.VerdictEnd{Result: deputy.ResultUnsure, Reason: "no log"}, userLands, outcomeJudged, "", "unsure", false},
		"passed, answered": {tracker.VerdictEnd{Result: deputy.ResultPassed, Pick: "Land", Action: tracker.ActLand, Reason: "it holds"},
			userLands, outcomeJudged, "land it", "", false},
		"passed, closed": {tracker.VerdictEnd{Result: deputy.ResultPassed, Pick: "Land", Action: tracker.ActLand, Reason: "it holds"},
			func(t *testing.T, p *Patrol, row *tracker.DeputyVerdict) {
				t.Helper()
				noErrT(t, p.tracker.SetState(t.Context(), row.Item, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
			}, tracker.OutcomeClosed, "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx := pullsPatrol(t), t.Context()
			row := judgedAsk(t, p)
			_, err := p.tracker.EndVerdict(ctx, row.ID, &c.end)
			noErrT(t, err)

			if c.after != nil {
				c.after(t, p, row)
			}

			var d web.Dashboard

			p.deputyBoard(ctx, &d)

			if d.Deputy == nil || len(d.Deputy.Decisions) != 1 {
				t.Fatalf("deputy %+v, want one decision", d.Deputy)
			}

			x, shown := d.Deputy.Decisions[0], c.pick != "" || c.result != ""
			if x.Outcome != c.outcome || x.Hidden != c.hidden || x.Pick != c.pick || x.Result != c.result || (x.Why == c.end.Reason) != shown {
				t.Errorf("decision %+v, want %+v", x, c)
			}
		})
	}
}

// userLands answers the ask of row as the user and sets the answer beside its verdict.
func userLands(t *testing.T, p *Patrol, row *tracker.DeputyVerdict) {
	t.Helper()

	_, err := p.tracker.Answer(t.Context(), row.Ask, "Land", "")
	noErrT(t, err)

	events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{tracker.EventAnswered}})
	noErrT(t, err)

	for k := range events {
		noErrT(t, p.NoteDeputyAnswer(t.Context(), p.db, &events[k]))
	}
}

func TestDeputyBoard(t *testing.T) {
	t.Parallel()

	p, ctx := pullsPatrol(t), t.Context()
	board := func() *web.DeputyBoard {
		t.Helper()

		var d web.Dashboard

		p.deputyBoard(ctx, &d)

		if d.Deputy == nil {
			t.Fatal("no deputy on the board")
		}

		return d.Deputy
	}

	if b := board(); !b.Trial || b.Level != "" || len(b.Levels) != tracker.DeputyLevelMax+1 || b.Levels[1].Measured {
		t.Errorf("with no level chosen: %+v, want an unmeasured trial", b)
	}

	for n, want := range []string{"off", "1", "2", "3"} {
		noErrT(t, p.tracker.SetDeputyLevel(ctx, n))

		if b := board(); b.Trial || b.Level != want {
			t.Errorf("at %d: trial %t, level %q, want %q", n, b.Trial, b.Level, want)
		}
	}

	item, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErrT(t, err)

	for ask := int64(1); ask <= deputyHistory+2; ask++ {
		_, err = p.tracker.Tell(ctx, &tracker.DeputyTold{Key: fmt.Sprintf("ask:%d:card0:1", ask), Mode: tracker.ToldAct,
			Act: tracker.ToldAnswer, Outcome: tracker.ToldLeft, Why: tracker.ErrDeputy.Error() + ": no rule for it", Item: item, Ask: ask})
		noErrT(t, err)
	}

	b := board()
	if len(b.History) != deputyHistory || len(b.Decisions) != deputyHistory || len(b.Left) != 0 {
		t.Fatalf("%d dialogues, %d decisions, %d left; want the history bound twice and none left without an open ask",
			len(b.History), len(b.Decisions), len(b.Left))
	}

	if d := b.Decisions[0]; d.Outcome != tracker.ToldLeft || d.Why != "no rule for it" || d.Item != item || d.Title != "typo" {
		t.Errorf("decision %+v, want the reason alone on the issue", d)
	}

	// A record with no ask of a past day, newer than every ask but still not of today.
	_, err = p.tracker.Tell(ctx, &tracker.DeputyTold{Key: "stall", Mode: tracker.ToldAct, Act: tracker.ToldRetry,
		Outcome: tracker.ToldDid, Item: item})
	noErrT(t, err)
	_, err = p.db.ExecContext(ctx, `UPDATE deputy_told SET at = at - 172800 WHERE key LIKE 'ask:%'`)
	noErrT(t, err)
	_, err = p.db.ExecContext(ctx, `UPDATE deputy_told SET at = at - 86400 WHERE key = 'stall'`)
	noErrT(t, err)

	if b = board(); len(b.Decisions) != deputyHistory || b.Decisions[0].Ask != 0 || b.Decisions[0].Act != tracker.ToldRetry {
		t.Errorf("%d decisions, first %+v; want yesterday's retry among the bounded list", len(b.Decisions), b.Decisions[0])
	}
}
