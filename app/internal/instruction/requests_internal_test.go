package instruction

import (
	"database/sql"
	"slices"
	"strconv"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/session"
	"patrol/internal/store"
)

func foremanDeep() *Reader { return &Reader{Agent: "foreman", Run: features.RunDeep, AllRepos: true} }

// putChat gives w the plain chat name in state.
func putChat(t *testing.T, w *Instructions, name string, state session.State) {
	t.Helper()

	noErr(t, w.sessions.Put(t.Context(), &session.Session{Name: name, Kind: session.KindChat, State: state}))
}

func wantFree(t *testing.T, w *Instructions, label string, want ...int64) {
	t.Helper()

	got, _, err := w.FreeFor(t.Context(), foremanDeep())
	if err != nil || !slices.Equal(ids(got), want) {
		t.Errorf("%s: free %v, %v; want %v", label, ids(got), err, want)
	}
}

// wantOffer fails unless offer id is in state and its question in conversation.
func wantOffer(t *testing.T, w *Instructions, id int64, state, conversation string) Offer {
	t.Helper()

	o, err := w.OfferByID(t.Context(), id)
	noErr(t, err)

	var got sql.NullString

	noErr(t, w.db.QueryRowContext(t.Context(), `SELECT max(conversation) FROM delivery WHERE ref = ?`, "offer:"+strconv.FormatInt(id, 10)).Scan(&got))

	if o.State != state || got.String != conversation {
		t.Errorf("offer %d is %s with its question %q, want %s and %q", id, o.State, got.String, state, conversation)
	}

	return o
}

func offer(t *testing.T, w *Instructions, requests ...int64) int64 {
	t.Helper()

	id, err := w.Offer(t.Context(), "foreman", "One task", "they are one change", requests)
	noErr(t, err)

	return id
}

func TestOfferHoldsItsRequests(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	targets := append(sample(), features.Target{ID: "flow.guide", Repos: features.ReposRequired, Lifecycle: features.LifecycleRequest,
		Readers: []features.TargetReader{{Agent: "planner"}}})
	w.SetTargets(targets)

	one, two, three := add(t, w, "one", aWork, false, "a"), add(t, w, "two", aWork, false, "a"), add(t, w, "three", aWork, false, "b")
	guide := add(t, w, "a guide", "flow.guide", false, "a")
	wantFree(t, w, "before the offer", one, two, three)

	id := offer(t, w, one, two, one)
	wantFree(t, w, "an open offer", three)

	if o := wantOffer(t, w, id, OfferOpen, "open"); !slices.Equal(ids(o.Requests), []int64{one, two}) || o.Why == "" {
		t.Errorf("offer %+v", o)
	}

	for label, list := range map[string][]int64{"held": {three, two}, "a guide": {guide}, "missing": {three, 99}} {
		if _, err := w.Offer(ctx, "foreman", "again", "why", list); err == nil {
			t.Errorf("%s: the offer was taken", label)
		}
	}

	_, err := w.Offer(ctx, "foreman", "none", "why", nil)
	wantErr(t, err, ErrNoRequest, "no request")
	wantFree(t, w, "refused offers", three)

	wantErr(t, w.StartOffer(ctx, 99), ErrNoOffer, "a missing offer")
	noErr(t, w.HoldOffer(ctx, id, "chat-1"))
	wantOffer(t, w, id, OfferOpen, "open")

	putChat(t, w, "chat-1", session.StateRunning)
	noErr(t, w.StartOffer(ctx, id))
	wantOffer(t, w, id, OfferStarted, "answered")

	again := New(w.paths, w.db, w.sessions)
	again.SetTargets(targets)
	wantFree(t, again, "a running chat after a restart", three)
	wantErr(t, again.Take(ctx, one, "A-1", "a", ""), ErrTaken, "a task's take from a running chat")

	putChat(t, w, "chat-1", session.StateParked)
	wantFree(t, w, "a parked chat", one, two, three)
	wantErr(t, w.StartOffer(ctx, id), ErrAskState, "a second start")
}

func TestDeclineOffer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	one, two := add(t, w, "one", aWork, true, "a"), add(t, w, "two", aWork, false, "a", "b")
	noErr(t, w.Take(ctx, two, "A-1", "b", ""))

	id := offer(t, w, one, two)
	noErr(t, w.AskOff(ctx, one, "coder", "done", ""))

	wantErr(t, w.DeclineOffer(ctx, id, " "), ErrText, "no reason")
	noErr(t, w.DeclineOffer(ctx, id, "the release tool does it"))

	if o := wantOffer(t, w, id, OfferDeclined, "answered"); o.Reason != "the release tool does it" {
		t.Errorf("offer %+v", o)
	}

	if x, _ := w.Get(ctx, one); x.State != StateOff || x.Rejected != "the release tool does it" || x.Asker != "" {
		t.Errorf("a request held whole: %+v", x)
	}

	x, _ := w.Get(ctx, two)
	if x.State != StateOn || x.Marks[0].DoneAt == 0 || x.Marks[0].Note != "declined: the release tool does it" || x.Marks[1].DoneAt != 0 {
		t.Errorf("a request with a repo taken: %+v", x)
	}

	wantFree(t, w, "declined")
	wantErr(t, w.DeclineOffer(ctx, id, "again"), ErrAskState, "a second No")

	states, err := store.All(ctx, w.db, func(sc store.Scanner) (s string, err error) {
		err = sc.Scan(&s)

		return s, err
	}, `SELECT actor || ' ' || json_extract(payload, '$.state') || ' ' || json_extract(payload, '$.requests') FROM event WHERE kind = ? ORDER BY seq`,
		EventOffer)
	if want := []string{"foreman open [1,2]", "user declined [1,2]"}; err != nil || !slices.Equal(states, want) {
		t.Errorf("events %q, %v; want %q", states, err, want)
	}
}

// guideSetup is w with a guide target and the guide period of a day.
func guideSetup(t *testing.T) (*Instructions, *time.Time) {
	t.Helper()

	w := newInstructions(t)
	w.SetTargets(append(sample(), features.Target{ID: "flow.guide", Repos: features.ReposRequired, Lifecycle: features.LifecycleRequest,
		Readers: []features.TargetReader{{Agent: "planner"}}}))
	w.SetGuideAfter(24 * time.Hour)

	at := time.Now()
	w.now = func() time.Time { return at }

	return w, &at
}

func wantGuides(t *testing.T, w *Instructions, label string, want ...int64) {
	t.Helper()

	_, got, err := w.FreeFor(t.Context(), foremanDeep())
	if err != nil || !slices.Equal(ids(got), want) {
		t.Errorf("%s: guides %v, %v; want %v", label, ids(got), err, want)
	}
}

func TestGuidesOfferedWhenAged(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w, at := guideSetup(t)

	old := add(t, w, "old guide", "flow.guide", false, "a")
	*at = at.Add(23 * time.Hour)
	fresh := add(t, w, "fresh guide", "flow.guide", false, "a")

	wantGuides(t, w, "all fresh")

	_, err := w.Offer(ctx, "foreman", "guides", "why", []int64{old})
	wantErr(t, err, ErrNotFree, "a fresh guide")

	*at = at.Add(2 * time.Hour)

	wantGuides(t, w, "the old one aged", old)

	id := offer(t, w, old)
	wantGuides(t, w, "held by an open offer")

	_, err = w.Offer(ctx, "foreman", "again", "why", []int64{old})
	wantErr(t, err, ErrNotFree, "a held guide")

	*at = at.Add(24 * time.Hour)

	wantGuides(t, w, "the open offer still holds the old one", fresh)
	wantOffer(t, w, id, OfferOpen, "open")
}

func TestNotNowKeepsGuide(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w, at := guideSetup(t)

	guide, request := add(t, w, "a guide", "flow.guide", false, "a"), add(t, w, "a request", aWork, false, "a")
	*at = at.Add(25 * time.Hour)

	id := offer(t, w, guide, request)
	noErr(t, w.DeclineOffer(ctx, id, "not now"))
	wantOffer(t, w, id, OfferDeclined, "answered")

	if x, _ := w.Get(ctx, guide); !x.Live() || x.Marks[0].DoneAt != 0 || x.Marks[0].SnoozedAt != at.Unix() || !x.Marks[0].Free() {
		t.Errorf("a guide after Not now: %+v", x)
	}

	if x, _ := w.Get(ctx, request); x.State != StateOff {
		t.Errorf("a request in the same offer: %+v", x)
	}

	wantGuides(t, w, "the period restarted")

	*at = at.Add(24 * time.Hour)

	wantGuides(t, w, "the period passed", guide)
}

func TestTakeChat(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	one, two, three := add(t, w, "one", aWork, false, "a", "b"), add(t, w, "two", aWork, false, "a"), add(t, w, "three", aWork, false, "a")
	noErr(t, w.Take(ctx, one, "A-1", "a", ""))

	id := offer(t, w, one)
	noErr(t, w.HoldOffer(ctx, id, "chat-1"))
	putChat(t, w, "chat-1", session.StateRunning)
	noErr(t, w.StartRequest(ctx, two, "chat-2"))
	putChat(t, w, "chat-2", session.StateRunning)
	wantFree(t, w, "both held", three)

	for range 2 {
		_, err := w.TakeChat(ctx, "chat-1", "A-2")
		noErr(t, err)
	}

	wantOffer(t, w, id, OfferStarted, "answered")

	x, _ := w.Get(ctx, one)
	y, _ := w.Get(ctx, two)

	if x.Marks[0].Task != "A-1" || x.Marks[1].Task != "A-2" || y.Marks[0].Task != "" || y.Marks[0].Chat != "chat-2" {
		t.Errorf("marks %+v and %+v", x.Marks, y.Marks)
	}

	if got, err := w.TakeChat(ctx, "chat-2", "A-3"); err != nil || !slices.Equal(got, []int64{two}) {
		t.Errorf("chat-2 took %v, %v", got, err)
	}

	if got, err := w.TakeChat(ctx, "chat-2", "A-4"); err != nil || len(got) != 0 {
		t.Errorf("a repeat took %v, %v", got, err)
	}

	wantFree(t, w, "taken", three)
}

func TestEmptyOfferCloses(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	for name, drop := range map[string]func(*Instructions, int64) error{
		"delete":  func(w *Instructions, id int64) error { return w.Delete(ctx, id) },
		"take":    func(w *Instructions, id int64) error { return w.Take(ctx, id, "A-1", "a", "") },
		"edit":    func(w *Instructions, id int64) error { return w.Edit(ctx, id, "x", "", aRule, []string{"a"}, false) },
		"ask-off": func(w *Instructions, id int64) error { return w.Approve(ctx, id) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := newInstructions(t)
			one, two := add(t, w, "one", aWork, true, "a"), add(t, w, "two", aWork, true, "a")
			id := offer(t, w, one, two)

			for _, x := range []int64{one, two} {
				wantOffer(t, w, id, OfferOpen, "open")

				if name == "ask-off" {
					noErr(t, w.AskOff(t.Context(), x, "coder", "done", ""))
				}

				noErr(t, drop(w, x))
			}

			wantOffer(t, w, id, OfferClosed, "answered")
		})
	}
}
