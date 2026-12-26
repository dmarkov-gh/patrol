package tracker

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func TestUserBeat(t *testing.T) {
	t.Parallel()

	ctx, at := t.Context(), &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	start := time.Unix(1_000_000, 0)

	db, err := storetest.Open(t, at)
	noErr(t, err)

	s := New(db)

	for _, c := range []struct {
		after    time.Duration
		reopened bool
		back     bool
	}{{after: 0}, {after: AwayFor - time.Second}, {after: 2*AwayFor - time.Second, back: true}, {after: 2 * AwayFor},
		{after: 2*AwayFor + time.Minute, reopened: true}, {after: 4 * AwayFor, reopened: true, back: true}} {
		if c.reopened {
			noErr(t, db.Close())

			db, err = storetest.Open(t, at)
			noErr(t, err)

			s = New(db)
		}

		if back, berr := s.Beat(ctx, start.Add(c.after)); berr != nil || back != c.back {
			t.Errorf("a beat at %s: back %t, %v; want %t", c.after, back, berr, c.back)
		}
	}

	want := Presence{At: start.Add(4 * AwayFor).Unix(), BackAt: start.Add(4 * AwayFor).Unix(),
		AwaySince: start.Add(2*AwayFor + time.Minute).Unix()}
	if p, perr := s.Presence(ctx); perr != nil || p != want {
		t.Errorf("presence %+v, %v; want %+v", p, perr, want)
	}
}

func TestSummaryIntakeOff(t *testing.T) {
	t.Parallel()

	const (
		set  = `INSERT INTO intake (leader, "on", by, at) VALUES ('steward', %d, 'user', 100); DELETE FROM event WHERE kind GLOB 'intake.*'`
		turn = `INSERT INTO event (at, kind, actor, payload) VALUES (%d, 'intake.off', 'user', '{"leader":"steward"}')`
	)

	for name, c := range map[string]struct {
		stmt string
		want []SummaryOff
	}{
		"never set":                    {`SELECT 1`, []SummaryOff{{From: 1500, To: 3000}}},
		"on, its event dropped":        {fmt.Sprintf(set, 1), nil},
		"off, its event dropped":       {fmt.Sprintf(set, 0), []SummaryOff{{From: 1500, To: 3000, By: AuthorUser}}},
		"turned off in the window":     {fmt.Sprintf(turn, 2000), []SummaryOff{{From: 2000, To: 3000, By: AuthorUser}}},
		"turned off before the window": {fmt.Sprintf(turn, 1000), []SummaryOff{{From: 1500, To: 3000, By: AuthorUser}}},
		"turned off after the window":  {fmt.Sprintf(turn, 3000), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)

			noErr(t, s.change(t.Context(), func(tx *txn) error {
				_, err := tx.ExecContext(t.Context(), c.stmt)

				return err
			}))

			if d, err := s.SummaryData(t.Context(), 1500, 3000); err != nil || !slices.Equal(d.Off, c.want) {
				t.Errorf("off %+v, %v; want %+v", d.Off, err, c.want)
			}
		})
	}
}

func TestSummaryData(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	clock := int64(1000)

	s.SetClock(func() time.Time { return time.Unix(clock, 0) })

	land := func(title string) int64 {
		t.Helper()

		id := watchWorking(t, s, title)
		noErr(t, s.change(ctx, func(tx *txn) error { return tx.logLanded(ctx, id, "abc") }))

		return id
	}
	step := func(id int64, name, result string) {
		t.Helper()

		_, err := s.EndStep(ctx, startWatched(t, s, id, name), &End{Result: result, Output: Output{Report: "failed: make check-ui"}})
		noErr(t, err)
	}

	land("before the window")

	clock = 2000
	landed := land("No note, so its title")
	mine, his := watchWorking(t, s, "the deputy lands it"), watchWorking(t, s, "the user lands it")
	step(mine, StepChecks, ResFailed)

	mineAsk, hisAsk := watchAsk(t, s, mine, "land it?"), watchAsk(t, s, his, "land it?")

	noErr(t, s.SetDeputyLevel(ctx, 2))
	_, err := s.AnswerDeputy(ctx, mineAsk, &DeputyAnswer{Key: "a", Tree: "t1", Basis: []string{BasisRule}, Level: 1,
		Told: &DeputyTold{Key: "ask:1", Mode: ToldAct, Act: ToldAnswer, Outcome: ToldDid, Item: mine, Ask: mineAsk, Pick: "a"}})
	noErr(t, err)
	_, err = s.Answer(ctx, hisAsk, "a", "")
	noErr(t, err)
	noErr(t, s.SetDeputyLevel(ctx, 0))

	clock = 2100

	for _, id := range []int64{mine, his} {
		startWatched(t, s, id, StepCode)
	}

	left, leftAsk := judged(t, s, "left to the user", &passedVerdict)
	_, err = s.Tell(ctx, &DeputyTold{Key: "ask:9", Mode: ToldAct, Act: ToldAnswer, Outcome: ToldLeft, Item: left, Ask: leftAsk,
		Why: "it takes level 3"})
	noErr(t, err)

	noErr(t, s.change(ctx, func(tx *txn) error {
		_, xerr := tx.ExecContext(ctx, `INSERT INTO event (at, kind, actor, payload) VALUES
			(1700, 'intake.on', 'user', '{"leader":"steward"}'), (2000, 'intake.off', 'user', '{"leader":"steward"}'),
			(2100, 'intake.on', 'user', '{"leader":"foreman"}')`)

		return xerr
	}))

	d, err := s.SummaryData(ctx, 1500, 3000)
	noErr(t, err)

	if want := []SummaryOff{{From: 1500, To: 1700}, {From: 2000, To: 3000, By: AuthorUser}}; !slices.Equal(d.Off, want) {
		t.Errorf("the intake was off %+v, want %+v", d.Off, want)
	}

	if len(d.Landed) != 1 || d.Landed[0].Item != landed || d.Landed[0].Text != "No note, so its title" {
		t.Errorf("landed %+v, want #%d by its title", d.Landed, landed)
	}

	if len(d.Failed) != 1 || d.Failed[0].Item != mine || d.Failed[0].Text == "" {
		t.Errorf("failed checks %+v, want one of #%d with its report", d.Failed, mine)
	}

	if len(d.Rework) != 1 || d.Rework[0].Item != mine {
		t.Errorf("rework %+v, want #%d alone: the user landed the other", d.Rework, mine)
	}

	if len(d.Decided) != 1 || d.Decided[0].Ask != mineAsk || d.Decided[0].Label != "Land" || d.Decided[0].Grounds != "by rule" {
		t.Errorf("decided %+v, want ask %d by rule", d.Decided, mineAsk)
	}

	var open []SummaryAsk

	for _, a := range d.Asks {
		if a.Answered == 0 {
			open = append(open, a)
		}
	}

	if want := (SummaryAsk{Ask: leftAsk, Item: left, At: 2100, Title: "left to the user", Question: "land it?",
		Why: "it takes level 3"}); len(open) != 1 || open[0] != want {
		t.Errorf("waiting %+v, want %+v once and no verdict", open, want)
	}

	if len(d.Steps) != 3 {
		t.Errorf("steps %+v, want the checks and both code steps", d.Steps)
	}
}
