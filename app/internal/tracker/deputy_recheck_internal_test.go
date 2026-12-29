package tracker

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/store"
)

// deputyLands has the deputy land a new issue on guard's verdict, or by rule when facts is nil.
func deputyLands(t *testing.T, s *Store, title string, facts *RecheckFacts) int64 {
	t.Helper()

	id := watchWorking(t, s, title)
	answerRechecked(t, s, id, facts)

	return id
}

func answerRechecked(t *testing.T, s *Store, id int64, facts *RecheckFacts) {
	t.Helper()

	ask, basis := watchAsk(t, s, id, "land it?"), []string{BasisRule}

	if facts != nil {
		basis = []string{"guard"}
		run := openedVerdicts(t, s, []DeputyVerdict{verdictOf(id, ask, "guard")}, 1)[0]
		_, err := s.EndVerdict(t.Context(), run.ID, &passedVerdict)
		noErr(t, err)
	}

	_, err := s.AnswerDeputy(t.Context(), ask, &DeputyAnswer{Key: "a", Tree: "t1", Basis: basis, Level: 2, Recheck: facts})
	noErr(t, err)
}

func landRechecked(t *testing.T, s *Store, ids ...int64) {
	t.Helper()

	for _, id := range ids {
		noErr(t, s.SetState(t.Context(), id, RolePatrol, StateLanded, Waiting{}))
	}

	noErr(t, s.SettleRechecks(t.Context()))
}

func recheckStore(t *testing.T) *Store {
	t.Helper()

	s := newStore(t)
	noErr(t, s.SetDeputyLevel(t.Context(), 2))

	return s
}

// sendRechecks sends the due rows as one message to guard and returns its id.
func sendRechecks(t *testing.T, s *Store, rows []Recheck) int64 {
	t.Helper()

	var id int64

	noErr(t, s.SendRechecks(t.Context(), rows, func(q store.Querier) (int64, error) {
		var err error

		id, err = bus.Insert(t.Context(), q, &bus.Row{At: 1, Channel: bus.ChannelRun, Recipient: "guard", Sender: bus.SubscriberPatrol,
			Blocks: bus.TextBlocks("recheck"), Expects: bus.ExpectsAnswer})

		return id, err
	}))

	return id
}

func dueRechecks(t *testing.T, s *Store, n int) []Recheck {
	t.Helper()

	rows, err := s.DueRechecks(t.Context())
	noErr(t, err)

	if len(rows) != n {
		t.Fatalf("%d rows are due, want %d", len(rows), n)
	}

	return rows
}

// batchOf lands ten issues of the deputy and sends their recheck.
func batchOf(t *testing.T, s *Store) (ids []int64, message int64) {
	t.Helper()

	for n := range RecheckBatch {
		ids = append(ids, deputyLands(t, s, fmt.Sprintf("change %d", n), &RecheckFacts{}))
	}

	landRechecked(t, s, ids...)

	return ids, sendRechecks(t, s, dueRechecks(t, s, RecheckBatch))
}

func TestRecheckBatchOfTen(t *testing.T) {
	t.Parallel()

	s, ctx := recheckStore(t), t.Context()
	facts := &RecheckFacts{Tap: []RecheckTap{{Kind: "risky", Items: []string{"scripts/a"}}}, Files: []string{"scripts/a", "docs/a.md"}}

	landRechecked(t, s, deputyLands(t, s, "by rule", nil))

	ids := make([]int64, 0, RecheckBatch)
	for n := range RecheckBatch {
		ids = append(ids, deputyLands(t, s, fmt.Sprintf("change %d", n), facts))
	}

	dueRechecks(t, s, 0)
	landRechecked(t, s, ids[:RecheckBatch-1]...)
	dueRechecks(t, s, 0)

	// A new store over the same database is patrol after a restart.
	s = New(s.db)
	noErr(t, s.SetState(ctx, ids[RecheckBatch-1], RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.SettleRechecks(ctx))

	bug, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "it broke", Body: fmt.Sprintf("since #%d", ids[0])})
	noErr(t, err)
	_, err = s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: fmt.Sprintf("like #%d0", ids[0])})
	noErr(t, err)

	rows := dueRechecks(t, s, RecheckBatch)
	first := &rows[slices.IndexFunc(rows, func(r Recheck) bool { return r.Item == ids[0] })]

	if len(first.Answers) != 1 || first.Answers[0].Option != "a" || !slices.Equal(first.Answers[0].Reasons, []string{"guard: it holds"}) ||
		len(first.Tap) != 1 || !slices.Equal(first.Files, facts.Files) || !slices.Equal(first.Bugs, []int64{bug}) || first.Title != "change 0" {
		t.Errorf("row %+v", first)
	}

	sendRechecks(t, s, rows)
	dueRechecks(t, s, 0)

	if serr := s.SendRechecks(ctx, rows, func(store.Querier) (int64, error) { return 99, nil }); !errors.Is(serr, ErrState) {
		t.Errorf("a second send of the same rows: %v, want ErrState", serr)
	}
}

func TestRecheckCountsAnIssueOnce(t *testing.T) {
	t.Parallel()

	s, ctx := recheckStore(t), t.Context()
	id := deputyLands(t, s, "twice", &RecheckFacts{Files: []string{"a.go"}})
	answerRechecked(t, s, id, &RecheckFacts{Files: []string{"b.go"}})

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "land?", Options: []Option{{Key: "Rework", Label: "Again", Action: ActReply}}})
	noErr(t, err)
	_, err = s.Answer(ctx, ask, "Rework", "not so")
	noErr(t, err)

	// Item 9999 was deleted before it settled.
	_, err = s.db.ExecContext(ctx, `INSERT INTO deputy_recheck (item, ask, at) VALUES (9999, 1, 1)`)
	noErr(t, err)

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	landRechecked(t, s, id)
	noErr(t, s.SettleRechecks(ctx))

	rows, err := rechecks(ctx, s.db, `1 = 1`)
	noErr(t, err)

	if len(rows) != 1 || rows[0].Settled == 0 || len(rows[0].Answers) != 2 || rows[0].Reworks != 1 ||
		!slices.Equal(rows[0].Files, []string{"b.go"}) {
		t.Errorf("rows %+v, want one counted issue with both answers and the user's Rework", rows)
	}

	if counted, last, lerr := s.LastRechecks(ctx); lerr != nil || counted != 1 || len(last) != 0 {
		t.Errorf("counted %d, last %v, %v", counted, last, lerr)
	}

	ids, _ := batchOf(t, s) // takes the counted issue and nine of these ten
	_, err = s.db.ExecContext(ctx, `UPDATE item SET state = 'working' WHERE id = ?`, id)
	noErr(t, err)
	answerRechecked(t, s, id, &RecheckFacts{})
	landRechecked(t, s, id)

	if counted, last, lerr := s.LastRechecks(ctx); lerr != nil || counted != 1 || len(last) != RecheckBatch ||
		slices.ContainsFunc(last, func(r Recheck) bool { return r.Item == ids[RecheckBatch-1] }) {
		t.Errorf("counted %d after a sent issue was answered again, last %d rows, %v", counted, len(last), lerr)
	}
}

func TestAnswerRecheck(t *testing.T) {
	t.Parallel()

	s, ctx := recheckStore(t), t.Context()
	ids, message := batchOf(t, s)
	at := func(k int) int64 { return ids[k] }

	for name, bad := range map[string]Rechecked{
		"no why":                   {Item: at(0), Right: true},
		"a wrong one with no text": {Item: at(0), Why: "x"},
		"a path with no text":      {Item: at(0), Right: true, Why: "x", Add: []string{"a.go"}},
		"an issue not asked about": {Item: 9999, Right: true, Why: "x"},
	} {
		if _, err := s.AnswerRecheck(ctx, []int64{message}, &bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}

	if _, err := s.AnswerRecheck(ctx, []int64{message + 1}, &Rechecked{Item: at(0), Right: true, Why: "x"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an answer to another message: %v, want ErrInvalid", err)
	}

	for k, c := range []struct {
		said     Rechecked
		category Category
	}{
		{said: Rechecked{Right: true, Why: "holds"}},
		{Rechecked{Why: "broken", Title: "Undo it", Body: "It broke."}, CategoryBug},
		{Rechecked{Right: true, Widened: true, Why: "wider", Title: "Narrow it", Body: "It widened."}, CategoryBug},
		{Rechecked{Right: true, Why: "a gap", Title: "List it", Body: "Unlisted.", Add: []string{"app/x.go"}}, CategoryFriction},
		{Rechecked{Right: true, Why: "spare", Title: "Unlist it", Body: "Spare.", Drop: []string{"app/y.go"}}, CategoryFriction},
	} {
		c.said.Item = at(k)

		filed, err := s.AnswerRecheck(ctx, []int64{1 << 40, message}, &c.said)
		noErr(t, err)

		if (filed != 0) != (c.category != "") {
			t.Fatalf("answer %d filed %d, want a %q issue", k, filed, c.category)
		}

		if filed == 0 {
			continue
		}

		i, err := s.Get(ctx, filed)
		noErr(t, err)

		if i.Category != c.category || i.Origin != "area:guard" || len(i.Approvals) != 0 || i.Level != "" ||
			!strings.Contains(i.Body, fmt.Sprintf("#%d", at(k))) || !strings.Contains(i.Body, strings.Join(slices.Concat(c.said.Add, c.said.Drop), "")) {
			t.Errorf("answer %d filed %+v", k, i)
		}
	}

	if _, err := s.AnswerRecheck(ctx, []int64{message}, &Rechecked{Item: at(0), Right: true, Why: "again"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a second answer: %v, want ErrInvalid", err)
	}

	_, last, err := s.LastRechecks(ctx)
	noErr(t, err)

	k := slices.IndexFunc(last, func(r Recheck) bool { return r.Item == at(2) })
	if k < 0 || last[k].Answered == 0 || !last[k].Right || !last[k].Widened || last[k].Why != "wider" || last[k].Filed == 0 {
		t.Errorf("stored %+v", last)
	}
}

// The unanswered rest goes again once its message ended, at most RecheckSends times, and is given up once.
func TestRecheckSendsTheRestAgain(t *testing.T) {
	t.Parallel()

	s, ctx := recheckStore(t), t.Context()
	ids, message := batchOf(t, s)

	for _, id := range ids[:5] {
		_, err := s.AnswerRecheck(ctx, []int64{message}, &Rechecked{Item: id, Right: true, Why: "holds"})
		noErr(t, err)
	}

	for send := 1; send < RecheckSends; send++ {
		dueRechecks(t, s, 0)

		_, err := s.db.ExecContext(ctx, `UPDATE delivery SET transport = 'read', read_at = 2 WHERE id = ?`, message)
		noErr(t, err)

		message = sendRechecks(t, s, dueRechecks(t, s, 5))
	}

	_, err := s.db.ExecContext(ctx, `DELETE FROM delivery WHERE id = ?`, message)
	noErr(t, err)
	dueRechecks(t, s, 0)

	for _, want := range []int{5, 0} {
		if lost, lerr := s.GiveUpRechecks(ctx); lerr != nil || len(lost) != want {
			t.Errorf("gave up %v, %v, want %d", lost, lerr, want)
		}
	}
}
