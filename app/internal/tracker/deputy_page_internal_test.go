package tracker

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"patrol/internal/journal"
)

// judged opens a run of guard on a new ask of a working issue and ends it.
func judged(t *testing.T, s *Store, title string, end *VerdictEnd) (item, ask int64) {
	t.Helper()

	item = watchWorking(t, s, title)
	ask = watchAsk(t, s, item, "land it?")
	run := openedVerdicts(t, s, []DeputyVerdict{verdictOf(item, ask, "guard")}, 1)
	_, err := s.EndVerdict(t.Context(), run[0].ID, end)
	noErr(t, err)

	return item, ask
}

// userSays answers the ask as the user and sets the answer beside its verdicts.
func userSays(t *testing.T, s *Store, ask int64, key string) {
	t.Helper()

	_, err := s.Answer(t.Context(), ask, key, "as I said")
	noErr(t, err)

	events, err := journal.List(t.Context(), s.db, &journal.Query{Kinds: []string{EventAnswered}})
	noErr(t, err)

	for k := range events {
		noErr(t, NoteDeputyAnswer(t.Context(), s.db, &events[k]))
	}
}

func dialogueOf(t *testing.T, s *Store, ask int64) DeputyDialogue {
	t.Helper()

	all, err := s.DeputyDialogues(t.Context(), 50)
	noErr(t, err)

	k := slices.IndexFunc(all, func(d DeputyDialogue) bool { return d.Ask == ask })
	if k < 0 {
		t.Fatalf("no dialogue of ask %d in %+v", ask, all)
	}

	return all[k]
}

func TestDeputyDialoguesHideVerdicts(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		answer func(t *testing.T, s *Store, ask int64)
		shown  bool
	}{
		"open": {func(*testing.T, *Store, int64) {}, false},
		"the user's": {func(t *testing.T, s *Store, ask int64) {
			t.Helper()
			userSays(t, s, ask, "a")
		}, true},
		"the deputy's": {func(t *testing.T, s *Store, ask int64) {
			t.Helper()
			noErr(t, s.SetDeputyLevel(t.Context(), 2))
			_, err := s.AnswerDeputy(t.Context(), ask, &DeputyAnswer{Key: "a", Tree: "t1", Basis: []string{"guard"}, Level: 2})
			noErr(t, err)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			_, ask := judged(t, s, "lands", &passedVerdict)
			c.answer(t, s, ask)

			d := dialogueOf(t, s, ask)
			if len(d.Runs) != 1 || d.Tokens != passedVerdict.Tokens || d.Runs[0].Approver != "guard" || d.Runs[0].Ended == 0 {
				t.Fatalf("dialogue %+v, want guard's ended run with its tokens", d)
			}

			r := d.Runs[0]
			told := r.Result != "" || r.Pick != "" || r.Action != "" || r.Reason != "" || len(r.Facts) > 0 || r.Matched
			full := r.Result == passedVerdict.Result && r.Pick == "a" && r.Reason == passedVerdict.Reason && len(r.Facts) == 1

			if r.Shown != c.shown || c.shown && !full || !c.shown && told {
				t.Errorf("run %+v, want its verdict shown %t", r, c.shown)
			}
		})
	}
}

func TestDeputyDialogueOutcomes(t *testing.T) {
	t.Parallel()

	reply := VerdictEnd{Result: "passed", Pick: "r", Action: ActReply, Reason: "it lacks a test"}
	unsure := VerdictEnd{Result: "unsure", Reason: "no idea"}

	for name, c := range map[string]struct {
		end    VerdictEnd
		answer string
		state  State
		want   string
	}{
		"no answer":                {passedVerdict, "", "", OutcomeOpen},
		"answered, not landed yet": {passedVerdict, "a", "", OutcomeOpen},
		"landed":                   {passedVerdict, "a", StateLanded, OutcomeLanded},
		"unsure and landed":        {unsure, "a", StateLanded, OutcomeLanded},
		"reworked":                 {reply, "r", "", OutcomeReworked},
		"the user's own way":       {passedVerdict, "r", "", OutcomeOtherwise},
		"closed with no land":      {unsure, "", StateWontfix, OutcomeClosed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s, ctx := newStore(t), t.Context()
			item := watchWorking(t, s, name)
			ask, err := s.AskUser(ctx, &Ask{Item: item, Question: "land it?", Options: []Option{
				{Key: "a", Label: "Land", Action: ActLand}, {Key: "r", Label: "Reply", Action: ActReply}}})
			noErr(t, err)

			run := openedVerdicts(t, s, []DeputyVerdict{verdictOf(item, ask, "guard")}, 1)
			_, err = s.EndVerdict(ctx, run[0].ID, &c.end)
			noErr(t, err)

			if c.answer != "" {
				userSays(t, s, ask, c.answer)
			}

			if c.state != "" {
				_, err = s.db.ExecContext(ctx, `UPDATE item SET state = ? WHERE id = ?`, c.state, item)
				noErr(t, err)
			}

			if d := dialogueOf(t, s, ask); d.Outcome != c.want {
				t.Errorf("outcome %q, want %q: %+v", d.Outcome, c.want, d)
			}
		})
	}
}

func TestDeputyLeft(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	item, other := watchWorking(t, s, "lands"), watchWorking(t, s, "stalls")
	ask := watchAsk(t, s, item, "land it?")
	tell := func(key, act, outcome, why string, item, ask int64) {
		t.Helper()

		ok, err := s.Tell(ctx, &DeputyTold{Key: key, Mode: ToldAct, Act: act, Outcome: outcome, Why: why, Item: item, Ask: ask})
		if err != nil || !ok {
			t.Fatalf("tell %s: %t, %v", key, ok, err)
		}
	}
	left := func(want ...string) {
		t.Helper()

		rows, err := s.DeputyLeft(ctx)
		noErr(t, err)

		got := make([]string, 0, len(rows))
		for k := range rows {
			got = append(got, rows[k].Why)
		}

		if !slices.Equal(got, want) {
			t.Errorf("left %q, want %q", got, want)
		}
	}

	tell("ask:1:card0:1", ToldAnswer, ToldLeft, "it takes level 2", item, ask)
	tell("ask:1:card1:1", ToldAnswer, ToldLeft, ErrDeputy.Error()+": guard is unsure\nmore", item, ask)
	tell("stall:2:0:code:0:act", ToldRetry, ToldDid, "no step", other, 0)
	tell("stall:2:0:code:0:act:left", ToldRetry, ToldLeft, "it stalled again", other, 0)
	tell("needs:2:5:act", ToldIdle, ToldLeft, "it asks for a key", other, 0)
	left("it asks for a key", "it stalled again", "guard is unsure")

	said, err := s.AddComment(ctx, item, AuthorUser, "wait", 0)
	noErr(t, err)
	tell(fmt.Sprintf("ask:1:held:check0:comment%d", said), ToldAnswer, ToldHeld, "a comment has no answer", item, ask)
	left("a comment has no answer", "it asks for a key", "it stalled again")

	_, err = s.AddComment(ctx, item, RoleSteward, "noted", said)
	noErr(t, err)
	left("it asks for a key", "it stalled again", "guard is unsure")

	userSays(t, s, ask, "a")
	left("it asks for a key", "it stalled again")

	fresh := file(t, s, "fresh")
	first, err := s.AddComment(ctx, fresh, AuthorUser, "why so", 0)
	noErr(t, err)
	second, err := s.AddComment(ctx, fresh, AuthorUser, "and this", 0)
	noErr(t, err)

	tell(fmt.Sprintf("comment:%d:act", first), ToldIdle, ToldLeft, "the first has no answer", fresh, 0)
	tell(fmt.Sprintf("comment:%d:act", second), ToldIdle, ToldLeft, "the second has no answer", fresh, 0)
	tell("new:3:5:act", ToldIdle, ToldLeft, "new for long", fresh, 0)
	left("new for long", "the second has no answer", "the first has no answer", "it asks for a key", "it stalled again")

	_, err = s.AddComment(ctx, fresh, RoleSteward, "because", first)
	noErr(t, err)
	left("new for long", "the second has no answer", "it asks for a key", "it stalled again")

	startWatched(t, s, other, StepCode)
	left("new for long", "the second has no answer")

	noErr(t, s.PutGroom(ctx, fresh, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.SetState(ctx, fresh, RolePatrol, StateWorking, Waiting{}))
	left("the second has no answer")

	noErr(t, s.SetState(ctx, fresh, RolePatrol, StateWontfix, Waiting{}))
	left()

	rows, err := s.DeputyToldRows(ctx, 50)
	noErr(t, err)

	if len(rows) != 6 || rows[0].Why != "new for long" || rows[5].Why != "no step" || rows[5].Title != "stalls" {
		t.Fatalf("told %+v, want the six records with no ask, newest first", rows)
	}
}

func TestDeputySpend(t *testing.T) {
	t.Parallel()

	zone := time.FixedZone("east", 3*3600)
	now := time.Date(2026, 3, 10, 9, 0, 0, 0, zone)
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 30, 0, 0, zone) }

	type run struct {
		ended  time.Time
		mode   string
		level  int
		tokens int64
	}

	measured := func(tokens ...int64) (out []LevelSpend) {
		for _, n := range tokens {
			out = append(out, LevelSpend{Tokens: n, Measured: n > 0})
		}

		return out
	}

	for name, c := range map[string]struct {
		runs  []run
		today int64
		want  []LevelSpend
	}{
		"no run": {nil, 0, measured(0, 0, 0)},
		"a trial measures every level": {[]run{{at(10, 1), ToldTrial, 1, 10}, {at(10, 2), ToldTrial, 3, 5}, {at(9, 23), ToldTrial, 2, 40}},
			15, measured(5, 25, 27)},
		"at level 1 the higher ones are not measured": {[]run{{at(10, 1), ToldAct, 1, 10}}, 10, measured(10, 0, 0)},
		"only a higher level ran":                     {[]run{{at(10, 1), ToldAct, 2, 10}}, 10, measured(0, 10, 0)},
		"over a week ago":                             {[]run{{at(3, 23), ToldTrial, 1, 10}}, 0, measured(0, 0, 0)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			item := watchWorking(t, s, "lands")

			for k, r := range c.runs {
				_, err := s.db.ExecContext(t.Context(), `INSERT INTO deputy_verdict (item, ask, approver, level, mode, tokens, started, ended)
					VALUES (?, ?, 'guard', ?, ?, ?, 1, ?)`, item, k+1, r.level, r.mode, r.tokens, r.ended.Unix())
				noErr(t, err)
			}

			got, err := s.DeputySpend(t.Context(), now)
			noErr(t, err)

			if got.Today != c.today || !slices.Equal(got.Levels, c.want) {
				t.Errorf("spend %+v, want %d today and %+v", got, c.today, c.want)
			}
		})
	}
}
