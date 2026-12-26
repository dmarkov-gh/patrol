package tracker

import (
	"cmp"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// userComment holds the item and returns what lifts the hold.
func userComment(t *testing.T, s *Store, item int64) (lift func()) {
	t.Helper()

	id, err := s.AddComment(t.Context(), item, AuthorUser, "wait with it", 0)
	noErr(t, err)

	return func() {
		_, err := s.AddComment(t.Context(), item, RoleSteward, "it waited", id)
		noErr(t, err)
	}
}

func toldRows(t *testing.T, s *Store) int {
	t.Helper()

	var n int

	noErr(t, s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM deputy_told`).Scan(&n))

	return n
}

func TestAnswerDeputyHeld(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	item := watchWorking(t, s, "lands")
	ask := watchAsk(t, s, item, "land it?")

	noErr(t, s.SetDeputyLevel(ctx, 1))

	lift := userComment(t, s, item)
	answer := DeputyAnswer{Key: "a", Tree: "t1", Basis: []string{BasisRule}, Level: 1, Told: &DeputyTold{Key: "ask",
		Mode: ToldAct, Act: ToldAnswer, Outcome: ToldDid, Item: item, Ask: ask, Pick: "a"}}

	if _, err := s.AnswerDeputy(ctx, ask, &answer); !errors.Is(err, ErrDeputyHeld) || !errors.Is(err, ErrDeputy) {
		t.Fatalf("a held answer: %v, want ErrDeputyHeld", err)
	}

	if a, err := s.AskByID(ctx, ask); err != nil || a.Answered != 0 || toldRows(t, s) != 0 {
		t.Fatalf("after the refusal: ask %+v, %d told rows, %v", a, toldRows(t, s), err)
	}

	lift()

	if h, err := s.DeputyHold(ctx, item); err != nil || h != nil {
		t.Fatalf("hold after the lift: %+v, %v", h, err)
	}

	_, err := s.AnswerDeputy(ctx, ask, &answer)
	noErr(t, err)

	if a, aerr := s.AskByID(ctx, ask); aerr != nil || a.By != AuthorDeputy || toldRows(t, s) != 1 {
		t.Errorf("after the lift: ask %+v, %d told rows, %v", a, toldRows(t, s), aerr)
	}
}

func stallTold(item int64) *DeputyTold {
	return &DeputyTold{Key: "stall", Mode: ToldAct, Act: ToldRetry, Outcome: ToldDid, Pick: StepChecks, Item: item}
}

func TestRetryDeputyRefused(t *testing.T) {
	t.Parallel()

	type setup func(t *testing.T, s *Store, item int64)

	at := func(level int, next setup) setup {
		return func(t *testing.T, s *Store, item int64) {
			t.Helper()
			noErr(t, s.SetDeputyLevel(t.Context(), level))

			if next != nil {
				next(t, s, item)
			}
		}
	}

	cases := map[string]struct {
		setup setup
		want  error
	}{
		"no level": {func(*testing.T, *Store, int64) {}, ErrDeputy},
		"off":      {at(0, nil), ErrDeputy},
		"an open step": {at(1, func(t *testing.T, s *Store, item int64) {
			t.Helper()
			startWatched(t, s, item, StepCode)
		}), ErrState},
		"out of work": {at(1, func(t *testing.T, s *Store, item int64) {
			t.Helper()
			noErr(t, s.SetState(t.Context(), item, RolePatrol, StateWontfix, Waiting{}))
		}), ErrState},
	}

	cases["a user comment"] = struct {
		setup setup
		want  error
	}{at(1, func(t *testing.T, s *Store, item int64) {
		t.Helper()
		userComment(t, s, item)
	}), ErrDeputyHeld}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			item := watchWorking(t, s, "stalls")
			c.setup(t, s, item)

			if told, err := s.RetryDeputy(t.Context(), StepChecks, stallTold(item)); told || !errors.Is(err, c.want) {
				t.Errorf("retry: %t, %v, want %v", told, err, c.want)
			}

			if n := toldRows(t, s); n != 0 {
				t.Errorf("%d told rows after the refusal", n)
			}
		})
	}
}

func TestRetryDeputy(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	item := watchWorking(t, s, "stalls")
	failed := func(x *Extra) { x.GateReplay = &GateReplay{Error: "no build"} }
	replay := func() *GateReplay {
		t.Helper()

		i, err := s.Get(ctx, item)
		noErr(t, err)

		return i.Extra.GateReplay
	}

	noErr(t, s.SetDeputyLevel(ctx, 1))
	noErr(t, s.Retry(ctx, item, AuthorUser, StepCode, "", 0))
	noErr(t, s.SetExtra(ctx, item, RolePatrol, failed))

	type retried struct {
		step                         string
		after, seq, others, othersAt int64
	}

	reads := func() (r retried) {
		t.Helper()

		var err error

		r.step, r.after, r.seq, err = s.Retried(ctx, item)
		noErr(t, err)
		r.others, err = s.RetriedByOthers(ctx, item)
		noErr(t, err)
		r.othersAt, err = s.RetriedByOthersAfter(ctx, item)
		noErr(t, err)

		return r
	}
	before := reads()

	if told, err := s.RetryDeputy(ctx, StepChecks, stallTold(item)); err != nil || !told || replay() != nil {
		t.Fatalf("retry: %t, %v, replay %+v", told, err, replay())
	}

	if after := reads(); after != before {
		t.Errorf("the flow reads %+v after the retry, %+v before", after, before)
	}

	if at, err := s.DeputyRetried(ctx, item); err != nil || at == 0 {
		t.Errorf("last retry at %d, %v", at, err)
	}

	events, err := journal.List(ctx, s.db, &journal.Query{Kinds: []string{EventDeputyTold}})
	noErr(t, err)

	if len(events) != 1 || events[0].Actor != AuthorDeputy || events[0].Item != item {
		t.Errorf("events %+v, want one of the deputy on #%d", events, item)
	}

	noErr(t, s.SetExtra(ctx, item, RolePatrol, failed))

	if told, rerr := s.RetryDeputy(ctx, StepChecks, stallTold(item)); rerr != nil || told || replay() == nil || toldRows(t, s) != 1 {
		t.Errorf("the same key again: %t, %v, replay %+v, %d rows", told, rerr, replay(), toldRows(t, s))
	}
}

// verdictOf is an unopened row of the approver on the ask.
func verdictOf(item, ask int64, approver string) DeputyVerdict {
	return DeputyVerdict{Item: item, Ask: ask, Approver: approver, Level: 2, Mode: ToldTrial, Tree: "t1", Card: 3,
		Offers: []DeputyOffer{{Key: "a", Action: ActLand}}}
}

var passedVerdict = VerdictEnd{Result: "passed", Pick: "a", Action: ActLand, Decides: "no", Reason: "it holds", Tokens: 7,
	Facts: []DeputyFact{{Path: "docs/a.md", Fact: "one line"}}}

func verdictEvents(t *testing.T, s *Store) []string {
	t.Helper()

	events, err := journal.List(t.Context(), s.db, &journal.Query{Kinds: []string{EventDeputyVerdict}})
	noErr(t, err)
	slices.SortFunc(events, func(a, b journal.Event) int { return cmp.Compare(a.Seq, b.Seq) })

	out := make([]string, 0, len(events))

	for k := range events {
		if events[k].Actor != AuthorDeputy {
			t.Errorf("event %+v is not the deputy's", events[k])
		}

		out = append(out, string(events[k].Payload))
	}

	return out
}

// openedVerdicts opens the rows and fails unless n of them open, each with its own id and start.
func openedVerdicts(t *testing.T, s *Store, rows []DeputyVerdict, n int) []DeputyVerdict {
	t.Helper()

	opened, err := s.OpenVerdicts(t.Context(), rows)
	noErr(t, err)

	ids := map[int64]bool{}

	for k := range opened {
		if opened[k].Started != 0 {
			ids[opened[k].ID] = true
		}
	}

	if len(opened) != n || len(ids) != n || ids[0] {
		t.Fatalf("opened %+v, want %d rows", opened, n)
	}

	return opened
}

func TestVerdictRows(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	item := watchWorking(t, s, "lands")
	ask := watchAsk(t, s, item, "land it?")
	pair := []DeputyVerdict{verdictOf(item, ask, "guard"), verdictOf(item, ask, RoleSage)}

	freed := openedVerdicts(t, s, pair, 2)[0].ID
	noErr(t, s.FreeVerdict(ctx, freed))
	openedVerdicts(t, s, pair, 0) // sage's row stands

	again := openedVerdicts(t, s, pair[:1], 1)
	if again[0].ID == freed {
		t.Errorf("the freed id %d came back", freed)
	}

	for _, c := range []struct {
		end   VerdictEnd
		ended bool
	}{{passedVerdict, true}, {VerdictEnd{Result: "unsure"}, false}} {
		if ended, eerr := s.EndVerdict(ctx, again[0].ID, &c.end); eerr != nil || ended != c.ended {
			t.Fatalf("end with %q: %t, %v, want %t", c.end.Result, ended, eerr, c.ended)
		}
	}

	noErr(t, s.FreeVerdict(ctx, again[0].ID))

	rows, err := s.Verdicts(ctx, ask)
	noErr(t, err)

	if len(rows) != 2 || rows[1].Ended == 0 || !reflect.DeepEqual(rows[1].VerdictEnd, passedVerdict) ||
		!slices.Equal(rows[1].Offers, pair[0].Offers) || rows[1].Tree != "t1" || rows[1].Card != 3 {
		t.Errorf("rows %+v, want sage's open and guard's passed", rows)
	}

	if open, oerr := s.OpenRuns(ctx); oerr != nil || len(open) != 1 || open[0].Approver != RoleSage {
		t.Errorf("open runs %+v, %v, want sage's", open, oerr)
	}

	if got := verdictEvents(t, s); len(got) != 5 || !strings.Contains(got[2], `"freed"`) || slices.ContainsFunc(got, func(p string) bool {
		return strings.Contains(p, "result") || strings.Contains(p, "pick") || strings.Contains(p, "reason")
	}) {
		t.Errorf("events %q, want three rows asked, one freed and one ended with no verdict in them", got)
	}
}

func TestDeputyOwnVerdict(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	item := watchWorking(t, s, "lands")
	ask := watchAsk(t, s, item, "land it?")
	opened := openedVerdicts(t, s, []DeputyVerdict{verdictOf(item, ask, AuthorDeputy)}, 1)

	_, err := s.EndVerdict(ctx, opened[0].ID, &VerdictEnd{Result: "passed", Pick: "a", Model: "opus"})
	noErr(t, err)

	if rows, verr := s.Verdicts(ctx, ask); verr != nil || len(rows) != 1 || rows[0].Model != "opus" {
		t.Fatalf("rows %+v, %v, want the deputy's with its model", rows, verr)
	}

	noErr(t, s.SetDeputyLevel(ctx, DeputyLevelMax))

	_, err = s.AnswerDeputy(ctx, ask, &DeputyAnswer{Key: "a", Tree: "t1", Basis: []string{AuthorDeputy}, Level: DeputyLevelMax})
	noErr(t, err)
}

func TestVerdictComparedWithAnswer(t *testing.T) {
	t.Parallel()

	const (
		first = "first"
		late  = "late"
	)

	unsure := VerdictEnd{Result: "unsure", Reason: "no idea"}
	approve := VerdictEnd{Result: "passed", Pick: "b", Action: ActApprove, Reason: "it holds"}
	land2 := VerdictEnd{Result: "passed", Pick: "a2", Action: ActLand, Reason: "it holds"}

	for name, c := range map[string]struct {
		end           VerdictEnd
		when          string // the run's end against the answer
		deputy        bool   // the deputy answers
		matched, late int
	}{
		"the same key":            {passedVerdict, first, false, 1, 0},
		"the same key, after it":  {passedVerdict, late, false, 1, 1},
		"two lands":               {land2, first, false, 1, 0},
		"another option":          {approve, first, false, 0, 0},
		"unsure":                  {unsure, first, false, 0, 0},
		"unsure, after it":        {unsure, late, false, 0, 1},
		"the deputy's own answer": {passedVerdict, first, true, -1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s, ctx := newStore(t), t.Context()
			now := time.Unix(1_800_000_000, 0)

			s.SetClock(func() time.Time { return now })

			item := watchWorking(t, s, "lands")
			ask := watchAsk(t, s, item, "land it?")

			opened, err := s.OpenVerdicts(ctx, []DeputyVerdict{verdictOf(item, ask, "guard")})
			noErr(t, err)

			end := func() {
				now = now.Add(time.Minute)
				_, eerr := s.EndVerdict(ctx, opened[0].ID, &c.end)
				noErr(t, eerr)
			}
			answer := func() {
				now = now.Add(time.Minute)

				if c.deputy {
					noErr(t, s.SetDeputyLevel(ctx, 1))
					_, aerr := s.AnswerDeputy(ctx, ask, &DeputyAnswer{Key: "a", Tree: "t1", Basis: []string{BasisRule}, Level: 1})
					noErr(t, aerr)
				} else {
					_, aerr := s.Answer(ctx, ask, "a", "")
					noErr(t, aerr)
				}

				events, lerr := journal.List(ctx, s.db, &journal.Query{Kinds: []string{EventAnswered}})
				noErr(t, lerr)

				for range 2 {
					noErr(t, NoteDeputyAnswer(ctx, s.db, &events[0]))
				}
			}

			if c.when == first {
				end()
				answer()
			} else {
				answer()

				if got := verdictEvents(t, s); len(got) != 1 {
					t.Errorf("events %q before the run ended, want only the row asked", got)
				}

				end()
			}

			var matched, isLate int

			noErr(t, s.db.QueryRowContext(ctx, `SELECT matched, late FROM deputy_verdict`).Scan(&matched, &isLate))

			if matched != c.matched || isLate != c.late {
				t.Errorf("matched %d, late %d; want %d and %d", matched, isLate, c.matched, c.late)
			}

			compared := slices.DeleteFunc(verdictEvents(t, s), func(p string) bool { return !strings.Contains(p, `"compared"`) })

			if c.deputy != (len(compared) == 0) || !c.deputy && (len(compared) != 1 || !strings.Contains(compared[0], c.end.Reason)) {
				t.Errorf("compared events %q, want one with the reason after the user's answer alone", compared)
			}
		})
	}

	s := newStore(t)
	item := watchWorking(t, s, "answered")
	ask := watchAsk(t, s, item, "land it?")

	_, err := s.Answer(t.Context(), ask, "a", "")
	noErr(t, err)

	if opened, oerr := s.OpenVerdicts(t.Context(), []DeputyVerdict{verdictOf(item, ask, "guard")}); oerr != nil || len(opened) != 0 {
		t.Errorf("opened %+v, %v on an answered ask, want none", opened, oerr)
	}
}

func TestTakeAsk(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	item := watchWorking(t, s, "lands")
	ask := watchAsk(t, s, item, "land it?")

	noErr(t, s.SetDeputyLevel(ctx, 2))

	run := openedVerdicts(t, s, []DeputyVerdict{verdictOf(item, ask, "guard")}, 1)[0]

	for range 2 {
		noErr(t, s.TakeAsk(ctx, ask))
	}

	if n := toldRows(t, s); n != 1 {
		t.Errorf("%d told rows after two takes, want 1", n)
	}

	if taken, err := s.TakenAsks(ctx, []int64{ask, ask + 1}); err != nil || len(taken) != 1 || !taken[ask] {
		t.Errorf("taken %v, %v, want ask %d", taken, err, ask)
	}

	ended, err := s.EndVerdict(ctx, run.ID, &passedVerdict)
	noErr(t, err)

	if rows, verr := s.Verdicts(ctx, ask); verr != nil || !ended || rows[0].Pick != passedVerdict.Pick {
		t.Errorf("rows %+v, %v, want the verdict of the run stored", rows, verr)
	}

	openedVerdicts(t, s, []DeputyVerdict{verdictOf(item, ask, RoleSage)}, 0)

	for _, by := range []string{"guard", BasisRule} {
		_, err = s.AnswerDeputy(ctx, ask, &DeputyAnswer{Key: "a", Tree: "t1", Basis: []string{by}, Level: 1})
		if a, aerr := s.AskByID(ctx, ask); !errors.Is(err, ErrDeputy) || aerr != nil || a.Answered != 0 {
			t.Errorf("an answer on %s: %v, ask %+v, %v; want ErrDeputy and the ask open", by, err, a, aerr)
		}
	}

	_, err = s.Answer(ctx, ask, "a", "")
	noErr(t, err)

	if err = s.TakeAsk(ctx, ask); !errors.Is(err, ErrState) {
		t.Errorf("a take of an answered ask: %v, want ErrState", err)
	}

	if err = s.TakeAsk(ctx, ask+100); !errors.Is(err, ErrNoAsk) {
		t.Errorf("a take of an unknown ask: %v, want ErrNoAsk", err)
	}
}

func TestDeputyStateSurvivesReopen(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	open := func() *Store {
		t.Helper()

		db, err := storetest.Open(t, p)
		noErr(t, err)

		return New(db)
	}

	s := open()
	item := watchWorking(t, s, "kept")
	told := stallTold(item)

	if ok, terr := s.Tell(ctx, told); terr != nil || !ok {
		t.Fatalf("tell: %t, %v", ok, terr)
	}

	ask := watchAsk(t, s, item, "land it?")
	noErr(t, s.TakeAsk(ctx, ask))
	noErr(t, s.db.Close())

	s = open()

	if taken, terr := s.TakenAsks(ctx, []int64{ask}); terr != nil || !taken[ask] {
		t.Errorf("the take: %v, %v", taken, terr)
	}

	if ok, terr := s.Told(ctx, told.Key); terr != nil || !ok {
		t.Errorf("the told key: %t, %v", ok, terr)
	}

	if ok, terr := s.Tell(ctx, told); terr != nil || ok || toldRows(t, s) != 2 {
		t.Errorf("tell again: %t, %v, %d rows", ok, terr, toldRows(t, s))
	}
}
