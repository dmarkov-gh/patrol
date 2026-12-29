package tracker

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
)

func boardCard(t *testing.T, s *Store, id int64) *ItemView {
	t.Helper()

	cards, err := s.Board(t.Context(), 0)
	noErr(t, err)

	for k := range cards {
		if cards[k].ID == id {
			return &cards[k]
		}
	}

	return nil
}

func cached(s *Store, id int64) bool {
	s.cardMu.Lock()
	defer s.cardMu.Unlock()

	_, ok := s.cardCache[id]

	return ok
}

func wantCached(t *testing.T, s *Store, want bool, ids ...int64) {
	t.Helper()

	for _, id := range ids {
		if cached(s, id) != want {
			t.Errorf("#%d cached %v, want %v", id, !want, want)
		}
	}
}

// rawAsk adds an open ask to the item and journals it, leaving the item row alone.
func rawAsk(t *testing.T, s *Store, id int64) (ask int64) {
	t.Helper()

	noErr(t, s.change(t.Context(), func(tx *txn) error {
		var err error

		ask, err = bus.Insert(t.Context(), tx.Tx, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: AuthorUser,
			Sender: RoleSteward, Transport: bus.TransportDelivered, Kind: bus.KindQuestion, Item: id, Expects: bus.ExpectsAnswer,
			Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "q", Options: []bus.Option{{Key: "A", Label: "ok", Action: "approve"}}}}})
		if err != nil {
			return err
		}

		return tx.log(t.Context(), EventAsked, RoleSteward, id, 0, map[string]any{keyAsk: ask})
	}))

	return ask
}

// doneWithStep takes an issue to done with a code step still running; it returns the issue and the step.
func doneWithStep(t *testing.T, s *Store) (id, step int64) {
	t.Helper()

	id = working(t, s)
	st := startedStep(t, s, id, StepCode, RoleCoder)

	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateDone, Waiting{}))

	return id, st.ID
}

var settledWrites = map[string]struct {
	write func(t *testing.T, s *Store, id int64)
	check func(c *ItemView) bool
}{
	"comment": {
		func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := s.AddComment(t.Context(), id, AuthorUser, "late", 0)
			noErr(t, err)
		},
		func(c *ItemView) bool { return c.Lean && c.Talk == 1 },
	},
	// A settled issue takes no ask through AskUser; the rows and the journal event are written as it does.
	"ask": {
		func(t *testing.T, s *Store, id int64) {
			t.Helper()

			rawAsk(t, s, id)
		},
		func(c *ItemView) bool { return c.Lean && c.Stats.Asked == 1 && c.Talk == 1 },
	},
	"answer": {
		func(t *testing.T, s *Store, id int64) {
			t.Helper()

			ask := rawAsk(t, s, id)

			if c := boardCard(t, s, id); c == nil || c.Stats.Asked != 1 {
				t.Fatalf("board with the ask: %+v", c)
			}

			noErr(t, s.change(t.Context(), func(tx *txn) error {
				_, err := tx.ExecContext(t.Context(), `UPDATE delivery SET conversation = 'answered', answered_at = 1 WHERE id = ?`, ask)
				if err != nil {
					return err
				}

				_, err = bus.Reply(t.Context(), tx.Tx, &bus.ReplyRow{At: 1, Channel: bus.ChannelRun, From: AuthorUser,
					To: RoleSteward, Key: "A", Item: id, ReplyTo: ask, Transport: bus.TransportRead})
				if err != nil {
					return err
				}

				return tx.log(t.Context(), EventAnswered, AuthorUser, id, 0, map[string]any{keyAsk: ask})
			}))
		},
		func(c *ItemView) bool { return c.Lean && c.Talk == 2 },
	},
	"doc version": {
		func(t *testing.T, s *Store, id int64) {
			t.Helper()

			noErr(t, s.PutDoc(t.Context(), id, RoleCoder, &Result{Subject: "first", Lines: []string{"l"}}))

			if c := boardCard(t, s, id); c == nil || !strings.Contains(string(c.Docs[DocResult]), "first") {
				t.Fatalf("board with the first version: %+v", c)
			}

			noErr(t, s.PutDoc(t.Context(), id, RoleCoder, &Result{Subject: "second", Lines: []string{"l"}}))
		},
		func(c *ItemView) bool { return strings.Contains(string(c.Docs[DocResult]), "second") },
	},
	"journal seq alone": {
		func(t *testing.T, s *Store, id int64) {
			t.Helper()

			noErr(t, s.change(t.Context(), func(tx *txn) error {
				_, err := tx.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, item) VALUES (1, 'item', ?, ?, 'quiet', 'read', ?)`,
					RoleSteward, AuthorUser, id)
				if err != nil {
					return err
				}

				return tx.log(t.Context(), EventComment, AuthorUser, id, 0, map[string]any{})
			}))
		},
		func(c *ItemView) bool { return c.Lean && c.Talk == 1 },
	},
}

func TestBoardCacheSeesSettledChanges(t *testing.T) {
	t.Parallel()

	for name, tc := range settledWrites {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			id := file(t, s, "x")
			finish(t, s, id)

			if c := boardCard(t, s, id); c == nil || !cached(s, id) {
				t.Fatalf("first board %+v, cached %v", c, cached(s, id))
			}

			tc.write(t, s, id)

			if c := boardCard(t, s, id); c == nil || !tc.check(c) {
				t.Fatalf("board after the write: %+v", c)
			}
		})
	}
}

func TestBoardCacheSeesNewComment(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := file(t, s, "x")
	finish(t, s, id)

	if c := boardCard(t, s, id); c == nil || !cached(s, id) || c.Talk != 0 {
		t.Fatalf("first board %+v, cached %v", c, cached(s, id))
	}

	before, err := s.cardStamps(t.Context(), []int64{id})
	noErr(t, err)

	_, err = s.AddComment(t.Context(), id, AuthorUser, "hi", 0)
	noErr(t, err)

	after, err := s.cardStamps(t.Context(), []int64{id})
	noErr(t, err)

	if after[id].seq <= before[id].seq || after[id].talk <= before[id].talk {
		t.Errorf("stamp %+v after the comment, was %+v", after[id], before[id])
	}

	if c := boardCard(t, s, id); c == nil || len(c.Comments)+c.Talk != 1 {
		t.Errorf("board after the comment: %+v", c)
	}
}

func TestBoardCacheSeesStepEnd(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, step := doneWithStep(t, s)

	cachedSteps := func() []Step {
		s.cardMu.Lock()
		defer s.cardMu.Unlock()

		return s.cardCache[id].view.Steps
	}

	if c := boardCard(t, s, id); c == nil || len(cachedSteps()) != 1 || cachedSteps()[0].Ended != 0 {
		t.Fatalf("first board %+v, cached steps %+v", c, cachedSteps())
	}

	_, err := s.EndStep(t.Context(), step, &End{Result: ResDone})
	noErr(t, err)

	if c := boardCard(t, s, id); c == nil || len(cachedSteps()) != 1 || cachedSteps()[0].Ended == 0 {
		t.Fatalf("board after the step ended %+v, cached steps %+v", c, cachedSteps())
	}
}

func TestBoardLeanIssueDropsStepsBodyFiles(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	id, err := s.File(ctx, &NewItem{Category: "bug", Origin: OriginUser, Title: "x", Body: "the body"})
	noErr(t, err)
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	st := startedStep(t, s, id, StepCode, RoleCoder)
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone})
	noErr(t, err)

	_, err = s.db.ExecContext(ctx, `UPDATE item SET files = '["a.go"]' WHERE id = ?`, id)
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}))

	for range 2 {
		if c := boardCard(t, s, id); !leanBare(c) || c.Talk != 1 {
			t.Fatalf("board card %+v", c)
		}
	}

	full, err := s.Issue(ctx, id)
	noErr(t, err)

	if len(full.Steps) != 1 || full.Body != "the body" || !reflect.DeepEqual(full.Files, []string{"a.go"}) {
		t.Fatalf("issue %+v", full)
	}
}

func leanBare(c *ItemView) bool {
	return c != nil && c.Lean && c.Steps == nil && c.Body == "" && c.Files == nil
}

func TestBoardCacheReadsOnlyChanged(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	done := file(t, s, "done")
	finish(t, s, done)

	open := working(t, s)
	unended, _ := doneWithStep(t, s)

	for _, id := range []int64{done, open, unended} {
		_, err := s.AddComment(ctx, id, AuthorUser, "hi", 0)
		noErr(t, err)
	}

	if _, err := s.Board(ctx, 0); err != nil {
		t.Fatal(err)
	}

	// A row changed behind the store's back moves no stamp, so only a card read again shows it gone.
	_, err := s.db.ExecContext(ctx, `UPDATE delivery SET channel = 'note' WHERE channel = 'item'`)
	noErr(t, err)

	// The unended issue's one talk is its running step.
	for id, want := range map[int64]int{done: 1, open: 1, unended: 1} {
		if c := boardCard(t, s, id); c == nil || len(c.Comments)+c.Talk != want {
			t.Errorf("#%d after the delete: %+v, want %d comments", id, c, want)
		}
	}
}

func TestBoardCacheDropsGone(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	reopened, deleted, pruned := file(t, s, "reopened"), file(t, s, "deleted"), file(t, s, "pruned")
	for _, id := range []int64{reopened, deleted, pruned} {
		finish(t, s, id)
	}

	if cards, err := s.Board(ctx, 0); err != nil || len(cards) != 3 {
		t.Fatalf("first board %d issues, %v", len(cards), err)
	}

	wantCached(t, s, true, reopened, deleted, pruned)
	noErr(t, s.SetState(ctx, reopened, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.Delete(ctx, t.TempDir(), deleted))

	if gone, err := s.Prune(ctx, t.TempDir(), KindIssue, s.now().Unix()+10, false); err != nil || len(gone) != 1 || gone[0] != pruned {
		t.Fatalf("pruned %v, %v, want only #%d", gone, err, pruned)
	}

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	if len(cards) != 1 || cards[0].ID != reopened || cards[0].State != StateGroomed {
		t.Fatalf("board after the changes: %+v", cards)
	}

	wantCached(t, s, true, reopened)
	wantCached(t, s, false, deleted, pruned)
}

func TestBoardCacheDropsReopenedAndAged(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	reopened, aged := file(t, s, "reopened"), file(t, s, "aged")
	finish(t, s, reopened)
	finish(t, s, aged)

	if _, err := s.Board(ctx, 0); err != nil {
		t.Fatal(err)
	}

	noErr(t, s.SetState(ctx, reopened, RolePatrol, StateGroomed, Waiting{}))

	cards, err := s.Board(ctx, s.now().Unix()+10)
	noErr(t, err)

	if len(cards) != 1 || cards[0].ID != reopened || cards[0].State != StateGroomed {
		t.Fatalf("board past the window: %+v", cards)
	}

	if !cached(s, reopened) || cached(s, aged) {
		t.Fatalf("cache lost #%d or still holds #%d", reopened, aged)
	}
}

func TestBoardCacheMatchesUncached(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	open := working(t, s)
	done := file(t, s, "done")
	finish(t, s, done)

	wontfix := file(t, s, "wontfix")
	noErr(t, s.SetState(ctx, wontfix, RolePatrol, StateWontfix, Waiting{}))

	merged := file(t, s, "merged")
	noErr(t, s.Merge(ctx, merged, open, RoleLead))

	withStep, _ := doneWithStep(t, s)
	idle := working(t, s)

	for _, id := range []int64{open, idle, done, wontfix, withStep} {
		_, err := s.AddComment(ctx, id, AuthorUser, "hi", 0)
		noErr(t, err)

		_, err = s.AddArtifact(ctx, &Artifact{Item: id, Kind: ArtLog, Path: "a.log"})
		noErr(t, err)
	}

	startedStep(t, s, open, StepCode, RoleCoder)

	warm := func() []ItemView {
		cards, err := s.Board(ctx, 0)
		noErr(t, err)

		return cards
	}

	warm()

	again := warm()
	fresh, err := New(s.db).Board(ctx, 0)
	noErr(t, err)

	if len(fresh) != 6 || !cached(s, idle) || !reflect.DeepEqual(again, fresh) {
		t.Fatalf("warm board:\n%+v\nfresh board:\n%+v", again, fresh)
	}
}

func TestBoardCacheCopies(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := file(t, s, "x")
	finish(t, s, id)

	open := working(t, s)

	for _, id := range []int64{id, open} {
		for range 3 {
			c := boardCard(t, s, id)
			if c == nil || c.Held != "" || c.Sketch != "" || c.SlotWait || c.NextStep != "" {
				t.Fatalf("card %+v carries an earlier caller's fields", c)
			}

			c.Held, c.Sketch, c.SlotWait, c.NextStep = "held", "due", true, "code"
		}
	}
}

func revOf(t *testing.T, s *Store, id int64) (rev int64) {
	t.Helper()

	noErr(t, s.db.QueryRowContext(t.Context(), `SELECT rev FROM item WHERE id = ?`, id).Scan(&rev))

	return rev
}

func cachedStep(s *Store, id int64) *Output {
	s.boardMu.Lock()
	defer s.boardMu.Unlock()

	return s.stepCache[id]
}

func stepReports(t *testing.T, s *Store, id int64) (got []string) {
	t.Helper()

	c := boardCard(t, s, id)
	if c == nil {
		t.Fatal("no card")
	}

	for k := range c.Steps {
		got = append(got, c.Steps[k].Output.Report)
	}

	return got
}

func wantItemCached(t *testing.T, s *Store, want bool, ids ...int64) {
	t.Helper()

	s.boardMu.Lock()
	defer s.boardMu.Unlock()

	for _, id := range ids {
		if _, ok := s.itemCache[id]; ok != want {
			t.Errorf("#%d in the item cache %v, want %v", id, ok, want)
		}
	}
}

func TestBoardReadsOnlyChangedRows(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	a, b := working(t, s), working(t, s)
	startedStep(t, s, a, StepCode, RoleCoder) // a running step keeps its card out of the card cache
	boardCard(t, s, a)

	s.boardMu.Lock()
	c := s.itemCache[a]
	c.item.Title = "from the cache"
	s.itemCache[a] = c
	s.boardMu.Unlock()

	_, err := s.db.ExecContext(ctx, `UPDATE item SET title = 'written' WHERE id = ?`, b)
	noErr(t, err)

	if got := boardCard(t, s, b); got == nil || got.Title != "written" {
		t.Fatalf("board after the write %+v, want the new row", got)
	}

	if got := boardCard(t, s, a); got == nil || got.Title != "from the cache" {
		t.Fatalf("board after another's write %+v, want the cached row", got)
	}
}

func TestItemRevMovesOnEveryUpdate(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	id := file(t, s, "x")
	finish(t, s, id)

	if c := boardCard(t, s, id); c == nil || c.SHA != "" || !cached(s, id) {
		t.Fatalf("first board %+v, cached %v", c, cached(s, id))
	}

	before := revOf(t, s, id)

	_, err := s.db.ExecContext(ctx, `UPDATE item SET sha = 'abc' WHERE id = ?`, id)
	noErr(t, err)

	if after := revOf(t, s, id); after != before+1 {
		t.Fatalf("rev %d after the update, was %d", after, before)
	}

	if c := boardCard(t, s, id); c == nil || c.SHA != "abc" {
		t.Fatalf("board after the update %+v", c)
	}
}

func TestBoardStepCacheEndedOnly(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	id := working(t, s)
	first := startedStep(t, s, id, StepCode, RoleCoder)
	_, err := s.EndStep(ctx, first.ID, &End{Result: ResDone, Output: Output{Report: "first"}})
	noErr(t, err)

	second := startedStep(t, s, id, StepCode, RoleCoder)
	noErr(t, s.SetStepOutput(ctx, second.ID, &Output{Report: "running"}))

	reports := func() []string { return stepReports(t, s, id) }

	if got := reports(); !reflect.DeepEqual(got, []string{"first", "running"}) {
		t.Fatalf("first board %v", got)
	}

	if cachedStep(s, first.ID) == nil || cachedStep(s, second.ID) != nil {
		t.Fatalf("cached ended %v, unended %v", cachedStep(s, first.ID), cachedStep(s, second.ID))
	}

	s.boardMu.Lock()
	s.stepCache[first.ID].Report = "from the cache"
	s.boardMu.Unlock()

	noErr(t, s.SetStepOutput(ctx, second.ID, &Output{Report: "running more"}))

	_, err = s.db.ExecContext(ctx, `UPDATE item_step SET tokens = 7 WHERE id = ?`, first.ID)
	noErr(t, err)

	if got := reports(); !reflect.DeepEqual(got, []string{"from the cache", "running more"}) {
		t.Fatalf("second board %v", got)
	}

	if c := boardCard(t, s, id); c.Steps[0].Tokens != 7 {
		t.Fatalf("tokens %d of the cached step, want 7 read again", c.Steps[0].Tokens)
	}

	_, err = s.EndStep(ctx, second.ID, &End{Result: ResDone, Output: Output{Report: "final"}})
	noErr(t, err)

	if got := reports(); !reflect.DeepEqual(got, []string{"from the cache", "final"}) {
		t.Fatalf("board after the end %v", got)
	}

	if o := cachedStep(s, second.ID); o == nil || o.Report != "final" {
		t.Fatalf("cached %v after the end", o)
	}
}

func TestBoardStepCacheSkipsSettled(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	id := working(t, s)
	st := startedStep(t, s, id, StepCode, RoleCoder)
	_, err := s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{Report: "full"}})
	noErr(t, err)

	boardCard(t, s, id)

	if cachedStep(s, st.ID) == nil {
		t.Fatal("ended step of an open issue not cached")
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}))
	boardCard(t, s, id)

	if cachedStep(s, st.ID) != nil {
		t.Fatal("step of a settled issue cached")
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}))

	if c := boardCard(t, s, id); c == nil || len(c.Steps) != 1 || c.Steps[0].Output.Report != "full" {
		t.Fatalf("board after the reopen %+v", c)
	}
}

func TestBoardCacheRefiledID(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	gone := file(t, s, "gone")
	finish(t, s, gone)

	if c := boardCard(t, s, gone); c == nil || c.Title != "gone" {
		t.Fatalf("first board %+v", c)
	}

	noErr(t, s.Delete(ctx, t.TempDir(), gone))

	later := s.now().Add(time.Hour)
	s.now = func() time.Time { return later }

	// A database restored from a copy that lacks the row hands out its id again.
	_, err := s.db.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = ? WHERE name = 'item'`, gone-1)
	noErr(t, err)

	if again := file(t, s, "refiled"); again != gone {
		t.Fatalf("refiled as #%d, want the freed #%d", again, gone)
	}

	// The refiled row's rev is the cached one, as if the writes had met it: only created tells the rows apart.
	s.boardMu.Lock()
	c := s.itemCache[gone]
	c.rev = revOf(t, s, gone)
	s.itemCache[gone] = c
	s.boardMu.Unlock()

	got := boardCard(t, s, gone)
	if got == nil || got.Title != "refiled" || got.Created != later.Unix() {
		t.Fatalf("board after the refile %+v, want the new row", got)
	}
}

func TestBoardCacheForgetsLeftWindow(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	id := working(t, s)
	st := startedStep(t, s, id, StepCode, RoleCoder)
	_, err := s.EndStep(ctx, st.ID, &End{Result: ResDone})
	noErr(t, err)

	aged := file(t, s, "aged")
	finish(t, s, aged)

	deleted := file(t, s, "deleted")
	finish(t, s, deleted)

	if cards, berr := s.Board(ctx, 0); berr != nil || len(cards) != 3 {
		t.Fatalf("first board %d issues, %v", len(cards), berr)
	}

	wantItemCached(t, s, true, id, aged, deleted)

	if cachedStep(s, st.ID) == nil {
		t.Fatal("first board left the ended step out of the cache")
	}

	noErr(t, s.Delete(ctx, t.TempDir(), deleted))

	_, err = s.Board(ctx, s.now().Unix()+10)
	noErr(t, err)

	wantItemCached(t, s, true, id)
	wantItemCached(t, s, false, aged, deleted)

	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}))

	_, err = s.Board(ctx, s.now().Unix()+10)
	noErr(t, err)

	wantItemCached(t, s, false, id)

	if cachedStep(s, st.ID) != nil {
		t.Fatal("the step is cached after its issue left the window")
	}
}

const poisoned = "poisoned"

// poison sets the title of the issue's cached card, which only a card served from the cache shows.
func poison(s *Store, id int64) {
	s.cardMu.Lock()
	defer s.cardMu.Unlock()

	c := s.cardCache[id]
	c.view.Title = poisoned
	s.cardCache[id] = c
}

func TestBoardCacheKeepsOpenCard(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	idle, running := working(t, s), working(t, s)
	startedStep(t, s, running, StepCode, RoleCoder)

	for range 2 {
		boardCard(t, s, idle)
		boardCard(t, s, running)
	}

	poison(s, idle)
	poison(s, running)

	if c := boardCard(t, s, idle); c == nil || c.Title != poisoned {
		t.Errorf("idle open card %+v, want the cached one", c)
	}

	if c := boardCard(t, s, running); c == nil || c.Title == poisoned || len(c.Steps) != 1 {
		t.Errorf("open card with a running step %+v, want it read again", c)
	}
}

// quietAsk adds an open question to the item without a journal event or a touch of its row.
func quietAsk(t *testing.T, s *Store, id int64) {
	t.Helper()

	noErr(t, s.change(t.Context(), func(tx *txn) error {
		_, err := bus.Insert(t.Context(), tx.Tx, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: AuthorUser,
			Sender: RoleSteward, Transport: bus.TransportDelivered, Kind: bus.KindQuestion, Item: id, Expects: bus.ExpectsAnswer,
			Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "q", Options: []bus.Option{{Key: "A", Label: "ok", Action: "approve"}}}}})

		return err
	}))
}

var openWrites = map[string]struct {
	setup   func(t *testing.T, s *Store, id int64)
	write   func(t *testing.T, s *Store, id int64)
	check   func(c *ItemView) bool
	running bool // setup leaves a step running, which keeps the card out of the cache
}{
	"row write": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := s.db.ExecContext(t.Context(), `UPDATE item SET sha = 'abc' WHERE id = ?`, id)
			noErr(t, err)
		},
		check: func(c *ItemView) bool { return c.SHA == "abc" },
	},
	"state": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			noErr(t, s.SetState(t.Context(), id, RolePatrol, StateLanded, Waiting{}))
		},
		check: func(c *ItemView) bool { return c.State == StateLanded },
	},
	"journal event alone": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			noErr(t, s.change(t.Context(), func(tx *txn) error {
				return tx.log(t.Context(), EventProblem, RolePatrol, id, 0, map[string]any{keyText: "late"})
			}))
		},
		check: func(c *ItemView) bool { return len(c.Events) > 0 && c.Events[len(c.Events)-1].Kind == EventProblem },
	},
	"step start": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			startedStep(t, s, id, StepCode, RoleCoder)
		},
		check: func(c *ItemView) bool { return len(c.Steps) == 1 && c.Steps[0].Ended == 0 },
	},
	"step end": {
		setup: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			startedStep(t, s, id, StepCode, RoleCoder)
		},
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			var step int64

			noErr(t, s.db.QueryRowContext(t.Context(), `SELECT id FROM item_step WHERE item = ?`, id).Scan(&step))

			_, err := s.EndStep(t.Context(), step, &End{Result: ResDone})
			noErr(t, err)
		},
		check:   func(c *ItemView) bool { return len(c.Steps) == 1 && c.Steps[0].Ended != 0 },
		running: true,
	},
	"new delivery": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := s.db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, item)
				VALUES (1, 'item', ?, ?, 'quiet', 'read', ?)`, RoleSteward, AuthorUser, id)
			noErr(t, err)
		},
		check: func(c *ItemView) bool { return len(c.Comments) == 1 },
	},
	"answered ask": {
		setup: quietAsk,
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := s.db.ExecContext(t.Context(), `UPDATE delivery SET conversation = 'answered', answered_at = 1 WHERE kind = 'question' AND item = ?`, id)
			noErr(t, err)
		},
		check: func(c *ItemView) bool { return len(c.Asks) == 1 && c.Asks[0].Answered != 0 },
	},
	"released ask": {
		setup: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			noErr(t, s.change(t.Context(), func(tx *txn) error {
				_, err := bus.Insert(t.Context(), tx.Tx, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: AuthorUser,
					Sender: RoleSteward, Transport: bus.TransportDelivered, Kind: bus.KindAction, Item: id, Expects: bus.ExpectsAnswer,
					Blocks: bus.TextBlocks("run it"), Payload: `{"bind":"before:review"}`, NotBefore: bus.Unbound})

				return err
			}))
		},
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := bus.ReleaseBound(t.Context(), s.db, id, "before:review", 1)
			noErr(t, err)
		},
		check: func(c *ItemView) bool { return len(c.Actions) == 1 && !c.Actions[0].Held },
	},
	"new doc": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			noErr(t, s.PutDoc(t.Context(), id, RoleCoder, &Result{Subject: "first", Lines: []string{"l"}}))
		},
		check: func(c *ItemView) bool { return strings.Contains(string(c.Docs[DocResult]), "first") },
	},
	"new artifact": {
		write: func(t *testing.T, s *Store, id int64) {
			t.Helper()

			_, err := s.AddArtifact(t.Context(), &Artifact{Item: id, Kind: ArtLog, Path: "a.log"})
			noErr(t, err)
		},
		check: func(c *ItemView) bool { return len(c.Artifacts) == 1 },
	},
}

func TestBoardCacheSeesOpenChanges(t *testing.T) {
	t.Parallel()

	for name, tc := range openWrites {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			id := working(t, s)

			if tc.setup != nil {
				tc.setup(t, s, id)
			}

			boardCard(t, s, id)
			poison(s, id)

			if c := boardCard(t, s, id); c == nil || (c.Title == poisoned) == tc.running {
				t.Fatalf("board before the write %+v, running step %v", c, tc.running)
			}

			tc.write(t, s, id)

			if c := boardCard(t, s, id); c == nil || c.Title == poisoned || !tc.check(c) {
				t.Fatalf("board after the write: %+v", c)
			}
		})
	}
}

func TestBoardItemsKeepUnchangedWindow(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	first := working(t, s)

	items, seen, err := s.boardItems(ctx, 0)
	noErr(t, err)

	again, seenAgain, err := s.boardItems(ctx, 0)
	noErr(t, err)

	if len(items) != 1 || &items[0] != &again[0] || &seen[0] != &seenAgain[0] {
		t.Fatalf("unchanged window gave new slices: %d items", len(items))
	}

	_, err = s.db.ExecContext(ctx, `UPDATE item SET title = 'written' WHERE id = ?`, first)
	noErr(t, err)

	written, seenWritten, err := s.boardItems(ctx, 0)
	noErr(t, err)

	if len(written) != 1 || written[0].Title != "written" {
		t.Fatalf("window after a row write: %+v", written)
	}

	if &written[0] == &items[0] || &seenWritten[0] == &seen[0] {
		t.Fatal("window after a row write reused the old slices")
	}
}

func fileReview(t *testing.T, s *Store, branch string) int64 {
	t.Helper()

	id, err := s.File(t.Context(), &NewItem{Kind: KindReview, Repo: "app", Branch: branch, Origin: OriginUser, Title: branch})
	noErr(t, err)

	return id
}

func reviewCards(t *testing.T, s *Store, since int64) map[int64]ItemView {
	t.Helper()

	cards, err := s.Cards(t.Context(), KindReview, since)
	noErr(t, err)

	out := make(map[int64]ItemView, len(cards))
	for k := range cards {
		out[cards[k].ID] = cards[k]
	}

	return out
}

func poisonReview(s *Store, id int64) {
	s.kindMu.Lock()
	defer s.kindMu.Unlock()

	c := s.kindCache[KindReview][id]
	c.view.Title = poisoned
	s.kindCache[KindReview][id] = c
}

func reviewCached(s *Store, id int64) bool {
	s.kindMu.Lock()
	defer s.kindMu.Unlock()

	_, ok := s.kindCache[KindReview][id]

	return ok
}

func TestCardsReviewCachedReadsNoRows(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	a, b := fileReview(t, s, "a"), fileReview(t, s, "b")

	reviewCards(t, s, 0)
	poisonReview(s, a)
	poisonReview(s, b)

	got := reviewCards(t, s, 0)
	if len(got) != 2 || got[a].Title != poisoned || got[b].Title != poisoned {
		t.Fatalf("second build %+v, want both from the cache", got)
	}
}

func TestCardsReviewRefillsOnMove(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	moved, quiet := fileReview(t, s, "moved"), fileReview(t, s, "quiet")

	_, err := s.db.ExecContext(ctx, `UPDATE item SET state = 'working' WHERE id = ?`, moved)
	noErr(t, err)

	for _, w := range []struct {
		name  string
		write func()
	}{
		{"comment", func() {
			_, cerr := s.AddComment(ctx, moved, AuthorUser, "late", 0)
			noErr(t, cerr)
		}},
		{"step", func() { startedStep(t, s, moved, StepReview, RoleReviewer) }},
		{"state", func() {
			_, uerr := s.db.ExecContext(ctx, `UPDATE item SET state = 'done' WHERE id = ?`, moved)
			noErr(t, uerr)
		}},
	} {
		name, write := w.name, w.write

		reviewCards(t, s, 0)
		poisonReview(s, moved)
		poisonReview(s, quiet)
		write()

		got := reviewCards(t, s, 0)
		if got[moved].Title == poisoned || got[quiet].Title != poisoned {
			t.Errorf("%s: moved %q, quiet %q, want only the moved one read again", name, got[moved].Title, got[quiet].Title)
		}
	}
}

func TestCardsReviewKeepsIssueCache(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	issue, review := working(t, s), fileReview(t, s, "r")

	boardCard(t, s, issue)
	reviewCards(t, s, 0)
	boardCard(t, s, issue)
	reviewCards(t, s, 0)

	wantCached(t, s, true, issue)

	if !reviewCached(s, review) || reviewCached(s, issue) {
		t.Fatalf("review cache holds #%d: %v, #%d: %v", review, reviewCached(s, review), issue, reviewCached(s, issue))
	}
}

func TestCardsReviewWindow(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	aged, kept := fileReview(t, s, "aged"), fileReview(t, s, "kept")

	reviewCards(t, s, 0)

	_, err := s.db.ExecContext(t.Context(), `UPDATE item SET state = 'done', closed = 1, unseen = 0 WHERE id = ?`, aged)
	noErr(t, err)

	got := reviewCards(t, s, 100)
	if _, ok := got[aged]; ok || len(got) != 1 || got[kept].ID != kept {
		t.Fatalf("window cards %+v, want only #%d", got, kept)
	}

	if reviewCached(s, aged) || !reviewCached(s, kept) {
		t.Fatalf("cache holds aged %v, kept %v", reviewCached(s, aged), reviewCached(s, kept))
	}

	_, err = s.db.ExecContext(t.Context(), `UPDATE item SET closed = 500 WHERE id = ?`, aged)
	noErr(t, err)

	if c, ok := reviewCards(t, s, 100)[aged]; !ok || !c.Lean {
		t.Fatalf("settled review in the window %+v %v, want a lean card", c, ok)
	}
}

func TestBoardItemsSeeNewIssue(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	first := working(t, s)

	_, _, err := s.boardItems(ctx, 0)
	noErr(t, err)

	second := working(t, s)

	grown, seen, err := s.boardItems(ctx, 0)
	noErr(t, err)

	if len(grown) != 2 || len(seen) != 2 || grown[0].ID != first || grown[1].ID != second {
		t.Fatalf("window after a new issue: %+v", grown)
	}
}
