package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// hubRig is a hub over a counting dashboard and journal, running until the test ends.
type hubRig struct {
	s      *Server
	j      *headJournal
	builds atomic.Int64

	mu    sync.Mutex
	state string
}

func newHubRig(t *testing.T) *hubRig {
	t.Helper()

	r := &hubRig{s: seeded(t), j: &headJournal{}, state: "a"}
	r.s.OnDashboard(func(Want) Dashboard {
		r.builds.Add(1)

		r.mu.Lock()
		defer r.mu.Unlock()

		return Dashboard{State: r.state}
	}, nil)
	r.s.SetModules(nil, stateSection())
	r.s.OnJournal(r.j)

	go r.s.hub.run(t.Context())

	return r
}

func (r *hubRig) set(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.state = state
}

// stateSection is the one module section the hub tests' dashboards fill.
func stateSection() []features.BoardSection {
	return []features.BoardSection{{Key: "state", Routes: []string{features.AllRoutes}}}
}

// settle lets the hub's tick, journal watch and Push gap pass.
func settle() { time.Sleep(3 * journalWatch) }

// With no stream open the hub runs no board build and no journal query, whatever moves; a stream opening after a pause gets
// a board built then, and live updates after; the last one leaving stops builds.
func TestHubPausesAndResumes(t *testing.T) {
	t.Parallel()

	r := newHubRig(t)
	h := r.s.hub
	ctx := t.Context()

	for seq := int64(1); seq <= 3; seq++ {
		r.j.head.Store(seq)
		r.s.Push()
	}

	settle()

	if b, l := r.builds.Load(), r.j.lasts.Load(); b != 0 || l != 0 {
		t.Fatalf("an idle hub built %d boards and queried the journal %d times", b, l)
	}

	h.subscribe(nil)
	testkit.Eventually(t, "the first build", func() bool { return r.builds.Load() > 0 })
	h.unsubscribe(nil)
	settle()

	paused := r.builds.Load()

	r.set("b")
	r.j.head.Store(9)
	r.s.Push()
	settle()

	if got := r.builds.Load(); got != paused {
		t.Fatalf("the hub built %d boards while no stream was open", got-paused)
	}

	h.subscribe(nil)

	snap, fresh := h.current(ctx)
	if snap == nil || string(snap.keys["state"]) != `"b"` {
		t.Fatalf("a resumed stream got %v, want the board built after the pause", snap)
	}

	r.set("c")
	r.s.Push()
	testkit.Eventually(t, "the live update", func() bool { return closed(fresh) })

	snap, _ = h.current(ctx)
	if string(snap.keys["state"]) != `"c"` {
		t.Fatalf("live update carried %s, want \"c\"", snap.keys["state"])
	}

	h.unsubscribe(nil)
	settle()

	stopped, lasts := r.builds.Load(), r.j.lasts.Load()

	r.set("d")
	r.j.head.Store(10)
	r.s.Push()
	settle()

	if b, l := r.builds.Load(), r.j.lasts.Load(); b != stopped || l != lasts {
		t.Fatalf("the hub kept working after the last stream left: %d builds, %d queries", b-stopped, l-lasts)
	}
}

// headJournal is a journal whose head the test moves; emit adds an event of a kind, which After lists.
type headJournal struct {
	head, lasts atomic.Int64

	mu     sync.Mutex
	events []journal.Event
}

func (j *headJournal) After(_ context.Context, seq int64, limit int) ([]journal.Event, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	var out []journal.Event

	for i := range j.events {
		if j.events[i].Seq > seq && len(out) < limit {
			out = append(out, j.events[i])
		}
	}

	return out, nil
}

func (j *headJournal) Last(context.Context) (int64, error) {
	j.lasts.Add(1)

	return j.head.Load(), nil
}

func (j *headJournal) List(context.Context, *journal.Query) ([]journal.Event, error) { return nil, nil }

func (j *headJournal) Record(context.Context, *journal.Event) (int64, error) { return 0, nil }

func (j *headJournal) emit(kind string) {
	j.mu.Lock()
	defer j.mu.Unlock()

	seq := int64(len(j.events)) + 1
	j.events = append(j.events, journal.Event{Seq: seq, Kind: kind})
	j.head.Store(seq)
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// wireOf is the wire keys of a board whose steward leads cards and whose inspector leads review 9.
func wireOf(t *testing.T, cards ...tracker.ItemSummary) (keys, wire boardKeys) {
	t.Helper()

	d := Dashboard{State: "a", Leaders: []LeaderCard{{Role: "steward", Cards: cards},
		{Role: "inspector", Cards: []tracker.ItemSummary{{ID: 9, Kind: tracker.KindReview}}}}}

	raw, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}

	if keys, err = splitKeys(raw); err != nil {
		t.Fatal(err)
	}

	if wire, err = wireKeys(keys, nil); err != nil {
		t.Fatal(err)
	}

	return keys, wire
}

func TestWireKeysSplitsLeaderCards(t *testing.T) {
	t.Parallel()

	card := func(id int64, title string) tracker.ItemSummary { return tracker.ItemSummary{ID: id, Title: title} }
	keys, base := wireOf(t, card(1, "a"), card(2, "b"))

	var heads []struct {
		Role  string  `json:"role"`
		Cards []int64 `json:"cards"`
	}

	if err := json.Unmarshal(base[leadersKey], &heads); err != nil || len(heads) != 2 ||
		!slices.Equal(heads[0].Cards, []int64{1, 2}) || !slices.Equal(heads[1].Cards, []int64{9}) {
		t.Fatalf("heads %s, %v; want steward [1 2] and inspector [9]", base[leadersKey], err)
	}

	var one tracker.ItemSummary
	if err := json.Unmarshal(base["leaders/steward/2"], &one); err != nil || one.ID != 2 || one.Title != "b" {
		t.Fatalf("card key holds %s, %v", base["leaders/steward/2"], err)
	}

	if again, err := wireKeys(keys, &snapshot{keys: keys, wire: base}); err != nil || !maps.EqualFunc(again, base, sameJSON) {
		t.Errorf("an unchanged leaders key gave another split, %v", err)
	}

	for _, tc := range []struct {
		name     string
		cards    []tracker.ItemSummary
		set, del []string
	}{
		{"changed", []tracker.ItemSummary{card(1, "a2"), card(2, "b")}, []string{"leaders/steward/1"}, nil},
		{"added", []tracker.ItemSummary{card(1, "a"), card(2, "b"), card(3, "c")}, []string{leadersKey, "leaders/steward/3"}, nil},
		{"removed", []tracker.ItemSummary{card(1, "a")}, []string{leadersKey}, []string{"leaders/steward/2"}},
		{"moved", []tracker.ItemSummary{card(2, "b"), card(1, "a")}, []string{leadersKey}, nil},
		{"same", []tracker.ItemSummary{card(1, "a"), card(2, "b")}, nil, nil},
	} {
		_, cur := wireOf(t, tc.cards...)

		p := diffKeys(base, cur)
		if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, tc.set) || !slices.Equal(p.Del, tc.del) {
			t.Errorf("%s: set %v del %v, want %v and %v", tc.name, set, p.Del, tc.set, tc.del)
		}
	}
}

// Pages wake only when the board or the journal moved, and every page shares one build.
func TestHubPublishesOnlyChanges(t *testing.T) {
	t.Parallel()

	var builds atomic.Int64

	state := "a"
	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		builds.Add(1)

		return Dashboard{State: state}
	}, nil)
	s.SetModules(nil, stateSection())

	j := &headJournal{}
	s.OnJournal(j)

	ctx := t.Context()

	first, fresh := s.hub.current(ctx)
	if again, _ := s.hub.current(ctx); again != first || builds.Load() != 1 {
		t.Fatalf("a second page built again: %d builds", builds.Load())
	}

	s.hub.build(ctx, nil)

	if closed(fresh) {
		t.Fatal("an unchanged board woke the pages")
	}

	j.head.Store(7)
	s.hub.build(ctx, nil)

	if !closed(fresh) {
		t.Fatal("a new journal event did not wake the pages")
	}

	snap, fresh := s.hub.current(ctx)
	if snap.head != 7 {
		t.Fatalf("snapshot head %d, want 7", snap.head)
	}

	state = "b"

	s.hub.build(ctx, nil)

	if !closed(fresh) {
		t.Fatal("a changed board did not wake the pages")
	}
}

// fakeClock is a clock the test moves.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.t = c.t.Add(d)
}

// bubbleRig is a hub with one open stream in a synctest bubble; its dashboard records which of `state` and `tone` each build wanted.
type bubbleRig struct {
	s    *Server
	j    *headJournal
	stop func()

	mu    sync.Mutex
	wants [][2]bool
}

func newBubbleRig(t *testing.T, secs []features.BoardSection) *bubbleRig {
	t.Helper()

	r := &bubbleRig{s: seeded(t), j: &headJournal{}}
	r.s.OnDashboard(func(w Want) Dashboard {
		r.mu.Lock()
		defer r.mu.Unlock()

		r.wants = append(r.wants, [2]bool{w.Has("state"), w.Has("tone")})
		n := strconv.Itoa(len(r.wants))

		return Dashboard{State: "s" + n, Tone: Tone("t" + n)}
	}, nil)
	r.s.SetModules(nil, secs)
	r.s.OnJournal(r.j)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		r.s.hub.run(ctx)
		close(done)
	}()

	r.s.hub.subscribe(nil)

	r.stop = func() {
		cancel()
		<-done
	}

	synctest.Wait()

	return r
}

func (r *bubbleRig) built() [][2]bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.wants)
}

// key is the snapshot's bytes of a key.
func (r *bubbleRig) key(name string) string {
	r.s.hub.mu.Lock()
	defer r.s.hub.mu.Unlock()

	return string(r.s.hub.snap.keys[name])
}

func twoSections(state, tone *features.BoardSection) []features.BoardSection {
	state.Key, state.Routes, tone.Key, tone.Routes = "state", []string{features.AllRoutes}, "tone", []string{features.AllRoutes}

	return []features.BoardSection{*state, *tone}
}

// An idle minute, with no journal event, Push, Keeper move or stamp move, builds no section.
func TestHubIdleMinuteBuildsNothing(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var stamps atomic.Int64

		stamp := func(context.Context) (string, error) {
			stamps.Add(1)

			return "same", nil
		}
		r := newBubbleRig(t, twoSections(&features.BoardSection{Kinds: []string{"item.*"}, Stamp: stamp}, &features.BoardSection{Keeper: true}))

		if got := r.built(); len(got) != 1 {
			t.Fatalf("the first build made %v, want one", got)
		}

		before := stamps.Load()

		time.Sleep(time.Minute)
		synctest.Wait()

		if got := r.built(); len(got) != 1 {
			t.Errorf("an idle minute built %d more boards", len(got)-1)
		}

		if stamps.Load() == before {
			t.Error("the stamp was never read, so the idle minute proved nothing")
		}

		r.stop()
	})
}

// A journal event of a declared kind rebuilds its section alone and keeps the other's bytes in the snapshot.
func TestHubJournalKindRebuildsItsSection(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := newBubbleRig(t, twoSections(&features.BoardSection{Kinds: []string{"item.*"}}, &features.BoardSection{Kinds: []string{"mr"}}))
		tone := r.key("tone")

		r.j.emit("item.moved")
		time.Sleep(journalWatch)
		synctest.Wait()

		got := r.built()
		if len(got) != 2 || got[1] != [2]bool{true, false} {
			t.Fatalf("builds %v, want the second to want state alone", got)
		}

		if r.key("state") != `"s2"` || r.key("tone") != tone {
			t.Errorf("snapshot state %s tone %s, want a new state and the first tone %s", r.key("state"), r.key("tone"), tone)
		}

		r.j.emit("mr")
		time.Sleep(journalWatch)
		synctest.Wait()

		if got = r.built(); len(got) != 3 || got[2] != [2]bool{false, true} {
			t.Errorf("builds %v, want the third to want tone alone", got)
		}

		r.stop()
	})
}

// A section whose stamp moved is rebuilt on the next stamp read; one whose stamp stayed is not.
func TestHubStampMoveRebuildsItsSection(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var moving atomic.Int64

		r := newBubbleRig(t, twoSections(
			&features.BoardSection{Stamp: func(context.Context) (string, error) { return strconv.FormatInt(moving.Load(), 10), nil }},
			&features.BoardSection{Stamp: func(context.Context) (string, error) { return "same", nil }}))

		time.Sleep(3 * DefaultLimits().StampEvery)
		synctest.Wait()

		if got := r.built(); len(got) != 1 {
			t.Fatalf("an unmoved stamp rebuilt: %v", got)
		}

		moving.Store(1)
		time.Sleep(DefaultLimits().StampEvery)
		synctest.Wait()

		if got := r.built(); len(got) != 2 || got[1] != [2]bool{true, false} {
			t.Errorf("builds %v, want the second to want state alone", got)
		}

		r.stop()
	})
}

// A Keeper move rebuilds the sections the in-memory board moves and skips those that move by kinds or stamps.
func TestHubKeeperMovedRebuildsKeeperSections(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := newBubbleRig(t, twoSections(&features.BoardSection{Keeper: true}, &features.BoardSection{Kinds: []string{"mr"}}))

		r.s.KeeperMoved()
		time.Sleep(streamGap)
		synctest.Wait()

		if got := r.built(); len(got) != 2 || got[1] != [2]bool{true, false} {
			t.Errorf("builds %v, want the second to want state alone", got)
		}

		r.stop()
	})
}

// markedByOne is the sections one markPushed takes from all the moves; no hub runs, so none can take a move alone.
func markedByOne(t *testing.T, secs []features.BoardSection, moves ...[]features.Topic) map[string]bool {
	t.Helper()

	s := seeded(t)
	s.SetModules(nil, secs)

	for _, topics := range moves {
		s.KeeperMoved(topics...)
	}

	s.hub.markPushed()

	return s.hub.pending
}

// A Keeper move of one topic builds the Keeper sections that read it or name no topic, not one reading only another.
func TestMarkPushedKeeperTopic(t *testing.T) {
	t.Parallel()

	for name, reads := range map[string][]features.Topic{"nil": nil, "jobs": {features.TopicJobs}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				other := []features.Topic{features.TopicOther}
				r := newBubbleRig(t, twoSections(&features.BoardSection{Keeper: true, Reads: reads}, &features.BoardSection{Keeper: true, Reads: other}))

				r.s.KeeperMoved(features.TopicJobs)
				time.Sleep(streamGap)
				synctest.Wait()

				if got := r.built(); len(got) != 2 || got[1] != [2]bool{true, false} {
					t.Errorf("builds %v, want the second to want state alone", got)
				}

				r.stop()
			})

			secs := twoSections(&features.BoardSection{Keeper: true, Reads: reads}, &features.BoardSection{Keeper: true, Reads: []features.Topic{features.TopicOther}})
			got := markedByOne(t, secs, []features.Topic{features.TopicJobs}, []features.Topic{features.TopicOther})

			if !maps.Equal(got, map[string]bool{"state": true, "tone": true}) {
				t.Errorf("two moves marked %v, want both", got)
			}
		})
	}
}

// A Keeper move that names no topic builds every Keeper section, also after a move that named one.
func TestMarkPushedKeeperNoTopic(t *testing.T) {
	t.Parallel()

	sections := func() []features.BoardSection {
		return twoSections(&features.BoardSection{Keeper: true, Reads: []features.Topic{features.TopicJobs}},
			&features.BoardSection{Keeper: true, Reads: []features.Topic{features.TopicOther}})
	}

	synctest.Test(t, func(t *testing.T) {
		r := newBubbleRig(t, sections())

		r.s.KeeperMoved()
		time.Sleep(streamGap)
		synctest.Wait()

		if got := r.built(); len(got) != 2 || got[1] != [2]bool{true, true} {
			t.Errorf("builds %v, want the second to want both", got)
		}

		r.stop()
	})

	got := markedByOne(t, sections(), []features.Topic{features.TopicJobs}, nil)
	if !maps.Equal(got, map[string]bool{"state": true, "tone": true}) {
		t.Errorf("two moves marked %v, want both", got)
	}
}

// A patrol.error event marks the cards with the mechanic's run, causes and errors; a Keeper move not the cards.
func TestHubPatrolErrorMarksAreas(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		keys := []string{"areas", "mechanic_run", "causes", "errors", "other_jobs"}
		moved := []string{"patrol.error", "garage.seen"}
		all := []string{features.AllRoutes}

		secs := []features.BoardSection{
			{Key: "areas", Routes: all, Kinds: moved},
			{Key: "mechanic_run", Routes: all, Kinds: moved},
			{Key: "causes", Routes: all, Kinds: moved, Keeper: true},
			{Key: "errors", Routes: all, Kinds: moved, Keeper: true},
			{Key: "other_jobs", Routes: all, Keeper: true},
		}

		var (
			mu     sync.Mutex
			builds [][]string
		)

		s, j := seeded(t), &headJournal{}
		s.OnDashboard(func(w Want) Dashboard {
			mu.Lock()
			defer mu.Unlock()

			builds = append(builds, slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return !w.Has(k) }))

			return Dashboard{State: strconv.Itoa(len(builds))}
		}, nil)
		s.SetModules(nil, secs)
		s.OnJournal(j)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			s.hub.run(ctx)
			close(done)
		}()

		s.hub.subscribe(nil)
		synctest.Wait()

		last := func() []string {
			mu.Lock()
			defer mu.Unlock()

			return builds[len(builds)-1]
		}

		j.emit("patrol.error")
		time.Sleep(journalWatch)
		synctest.Wait()

		if want := []string{"areas", "mechanic_run", "causes", "errors"}; !slices.Equal(last(), want) {
			t.Errorf("a patrol.error event built %v, want %v", last(), want)
		}

		s.KeeperMoved()
		time.Sleep(streamGap)
		synctest.Wait()

		if want := []string{"causes", "errors", "other_jobs"}; !slices.Equal(last(), want) {
			t.Errorf("a Keeper move built %v, want %v", last(), want)
		}

		cancel()
		<-done
	})
}

// A Push rebuilds every wanted section.
func TestHubPushRebuildsEveryWantedSection(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := newBubbleRig(t, twoSections(&features.BoardSection{Keeper: true}, &features.BoardSection{Kinds: []string{"mr"}}))

		r.s.Push()
		time.Sleep(streamGap)
		synctest.Wait()

		if got := r.built(); len(got) != 2 || got[1] != [2]bool{true, true} {
			t.Errorf("builds %v, want the second to want both", got)
		}

		r.stop()
	})
}

// A Push of keys rebuilds only those sections; a full Push after it rebuilds every one.
func TestHubPushSectionsRebuildsOnlyThoseKeys(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := newBubbleRig(t, twoSections(&features.BoardSection{}, &features.BoardSection{}))

		for _, push := range []struct {
			keys []string
			want [2]bool
		}{
			{[]string{"tone"}, [2]bool{false, true}},
			{[]string{"state"}, [2]bool{true, false}},
			{[]string{"state", "tone"}, [2]bool{true, true}},
			{nil, [2]bool{true, true}},
		} {
			r.s.PushSections(push.keys...)
			time.Sleep(streamGap)
			synctest.Wait()

			got := r.built()
			if last := got[len(got)-1]; last != push.want {
				t.Errorf("PushSections(%v) built %v, want %v", push.keys, last, push.want)
			}
		}

		r.stop()
	})
}

// A slow build says so once a minute with the count since the last line and the worst build's sections; a quick build
// counts nothing.
func TestHubSlowBuildLine(t *testing.T) {
	t.Parallel()

	var (
		clock = &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		out   bytes.Buffer
		took  time.Duration
		name  string
	)

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		clock.add(took)

		return Dashboard{Sections: []Section{{Name: "tracker.Board", Took: 12 * time.Millisecond}, {Name: name, Took: 7 * time.Millisecond}}}
	}, nil)

	var outMu sync.Mutex

	s.OnSay(func(format string, args ...any) {
		outMu.Lock()
		defer outMu.Unlock()

		fmt.Fprintf(&out, format+"\n", args...)
	})

	h := s.hub
	h.now = clock.now

	ctx := t.Context()
	// build runs one build of ms milliseconds and returns what the hub said, with the buffer emptied.
	build := func(ms int, section string) string {
		took, name = time.Duration(ms)*time.Millisecond, section

		h.build(ctx, nil)

		defer out.Reset()

		return out.String()
	}

	first := build(250, "s250")
	wantLine(t, first, ": 1, worst 250ms: tracker.Board 12ms, s250 7ms, userActs ", ", fill ", ", encode ", ", unmarshal ", "; keys ")

	tail := first[strings.Index(first, "; keys ")+len("; keys "):]
	if got := strings.Count(tail, "="); got < 1 || got > slowKeyCount || !strings.HasSuffix(tail, "\n") {
		t.Fatalf("keys tail %q", tail)
	}

	for _, ms := range []int{260, 330, 245} {
		clock.add(time.Second)

		if got := build(ms, "s"+strconv.Itoa(ms)); got != "" {
			t.Fatalf("a slow build inside the minute said %q", got)
		}
	}

	clock.add(time.Minute)
	wantLine(t, build(250, "s250b"), ": 4, worst 330ms: ", "s330 7ms", "; keys ")

	clock.add(time.Minute)

	if got := build(100, "s100"); got != "" {
		t.Fatalf("a quick build said %q", got)
	}

	if last := s.BuildTimes().Last; last == nil || last.TookUS != (100*time.Millisecond).Microseconds() {
		t.Fatalf("last build %+v, want the quick one", last)
	}

	wantLine(t, build(250, "s250c"), ": 1, worst 250ms: ")
	wantNoSections(t)
}

// OnSlow runs once per printed slow line, outside the hub's lock, and not for a line slowEvery suppresses.
func TestSlowCallsOnSlow(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := seeded(t)
	h := s.hub
	h.now = clock.now

	var said, hooked int

	s.OnSay(func(string, ...any) { said++ })
	s.OnSlow(func() {
		if !h.mu.TryLock() {
			t.Error("the hook ran under the hub's lock")

			return
		}

		h.mu.Unlock()

		hooked++
	})

	h.slow(250*time.Millisecond, nil, nil)
	clock.add(time.Second)
	h.slow(260*time.Millisecond, nil, nil)

	if said != 1 || hooked != 1 {
		t.Fatalf("said %d, hooked %d; want one each, the second build inside slowEvery being quiet", said, hooked)
	}

	clock.add(time.Minute)
	h.slow(250*time.Millisecond, nil, nil)

	if said != 2 || hooked != 2 {
		t.Fatalf("said %d, hooked %d; want two each", said, hooked)
	}
}

// splitKeys of an encoded board gives the keys the v1 split gives, byte for byte, so the patch does not change.
func TestBuildSplitsKeysV2(t *testing.T) {
	t.Parallel()

	doc := json.RawMessage(`{"plan": [1,  2], "nested": {"x": null, "y": "z"}}`)
	d := Dashboard{State: "a", Talk: []TalkRow{{Text: "bad \xff\xfe bytes"}}, Tasks: []TaskCard{{
		Key: "A-1", Parts: []tracker.ItemView{{Docs: map[string]json.RawMessage{"groom": doc}}},
	}}}

	b, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}

	got, err := splitKeys(b)
	if err != nil {
		t.Fatal(err)
	}

	var want boardKeys
	if err = json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}

	if len(got) == 0 || !maps.EqualFunc(got, want, sameJSON) {
		t.Fatalf("v2 split differs from v1:\n%s\n%s", got, want)
	}

	if p := diffKeys(want, got); len(p.Set) != 0 || len(p.Del) != 0 {
		t.Fatalf("the split moves the patch: %+v", p)
	}
}

// A hub says to stderr until OnSay hands it a sink; OnSay(nil) keeps what it has, and a set sink is the only one written.
func TestHubSayDefault(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	if s.hub.say == nil {
		t.Fatal("a new hub has no say")
	}

	var got []string

	record := func(format string, args ...any) { got = append(got, fmt.Sprintf(format, args...)) }

	s.OnSay(record)
	s.OnSay(nil)

	s.hub.mu.Lock()
	s.hub.said = time.Time{}
	s.hub.mu.Unlock()
	s.hub.slow(slowBuild+time.Millisecond, []Section{{Name: "x", Took: time.Millisecond}}, nil)

	if len(got) != 1 || !strings.HasPrefix(got[0], "web: slow board builds since the last line: 1, worst ") ||
		strings.Contains(got[0], "; keys ") {
		t.Fatalf("the sink got %q", got)
	}
}

// biggestKeys lists the n biggest keys by encoded bytes, equal sizes by name.
func TestBiggestKeys(t *testing.T) {
	t.Parallel()

	keys := boardKeys{
		"b": json.RawMessage(`[1,2,3]`),
		"a": json.RawMessage(`[1,2,3]`),
		"c": json.RawMessage(`"long value here"`),
		"d": json.RawMessage(`1`),
	}

	for _, tc := range []struct {
		name string
		keys boardKeys
		n    int
		want []string
	}{
		{"order, ties by name", keys, 4, []string{"c=17", "a=7", "b=7", "d=1"}},
		{"cut to n", keys, 2, []string{"c=17", "a=7"}},
		{"fewer keys than n", keys, 9, []string{"c=17", "a=7", "b=7", "d=1"}},
		{"no keys", nil, 5, []string{}},
	} {
		if got := biggestKeys(tc.keys, tc.n); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A section with a Build sends its own value under its key, whatever the shared board holds there.
func TestHubSectionBuildOverridesKey(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: "shared", Tone: "accent"} }, nil)
	s.SetModules(nil, []features.BoardSection{
		{Key: "state", Routes: []string{features.AllRoutes}, Build: func(context.Context) (any, error) { return "built", nil }},
		{Key: "tone", Routes: []string{features.AllRoutes}},
	})

	snap, _ := s.hub.current(t.Context())
	if snap == nil || string(snap.keys["state"]) != `"built"` || string(snap.keys["tone"]) != `"accent"` {
		t.Fatalf("snapshot %v, want state built and tone from the board", snap)
	}
}

// A split key no section claims is left out of the snapshot and said once.
func TestHubDropsUnclaimedKey(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: "a", Tone: "accent"} }, nil)
	s.SetModules(nil, stateSection())

	ctx := t.Context()

	s.hub.build(ctx, nil)
	s.hub.build(ctx, nil)

	snap, _ := s.hub.current(ctx)
	if _, ok := snap.keys["tone"]; ok || snap.keys["state"] == nil {
		t.Fatalf("snapshot keys %v, want state without tone", slices.Sorted(maps.Keys(snap.keys)))
	}

	if !s.hub.unclaimed["tone"] || s.hub.unclaimed["state"] {
		t.Errorf("unclaimed keys said %v, want tone alone", s.hub.unclaimed)
	}
}

// With every key claimed and no Build, the snapshot is the board encoded and split, as before sections.
func TestHubKeysWithoutBuildEqualSplit(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		return Dashboard{State: "a", Tone: "accent", ContextSave: 80, Jobs: []Job{{Name: "mrs"}}, Alerts: []Alert{{Text: "x"}}}
	}, nil)

	keys := dashboardKeys(t)
	sections := make([]features.BoardSection, 0, len(keys))

	for _, key := range keys {
		sections = append(sections, features.BoardSection{Key: key, Routes: []string{features.AllRoutes}})
	}

	s.SetModules(nil, sections)

	d, _ := s.view(t.Context(), nil, []string{features.AllRoutes})

	b, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}

	want, err := splitKeys(b)
	if err != nil {
		t.Fatal(err)
	}

	snap, _ := s.hub.current(t.Context())
	if !maps.EqualFunc(snap.keys, want, sameJSON) {
		t.Errorf("snapshot keys %v, want %v", slices.Sorted(maps.Keys(snap.keys)), slices.Sorted(maps.Keys(want)))
	}
}

// A build's keys are splitKeys(encode(d)) byte for byte, omitted empty fields included.
func TestBuildKeysMatchWholeBoardEncode(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		return Dashboard{State: "a", Tone: "accent", ContextSave: 80, Jobs: []Job{{Name: "mrs"}}, Alerts: []Alert{{Text: "x"}}}
	}, nil)

	keys := dashboardKeys(t)
	sections := make([]features.BoardSection, 0, len(keys))

	for _, key := range keys {
		sections = append(sections, features.BoardSection{Key: key, Routes: []string{features.AllRoutes}})
	}

	s.SetModules(nil, sections)

	d, _ := s.view(t.Context(), nil, []string{features.AllRoutes})

	b, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}

	want, err := splitKeys(b)
	if err != nil {
		t.Fatal(err)
	}

	snap, _ := s.hub.current(t.Context())
	if len(snap.keys) == 0 || !maps.EqualFunc(snap.keys, want, sameJSON) {
		t.Errorf("snapshot keys differ from the split whole-board encoding:\n%v\n%v",
			slices.Sorted(maps.Keys(snap.keys)), slices.Sorted(maps.Keys(want)))
	}
}

// Keys of a snapshot keep their bytes when a later build reuses the hub's buffer.
func TestBuildKeysSurviveBufferReuse(t *testing.T) {
	t.Parallel()

	s := seeded(t)

	var mu sync.Mutex

	state := strings.Repeat("a", 64)

	s.OnDashboard(func(Want) Dashboard {
		mu.Lock()
		defer mu.Unlock()

		return Dashboard{State: state}
	}, nil)
	s.SetModules(nil, stateSection())

	first, _ := s.hub.current(t.Context())
	before := maps.Clone(first.keys)

	for k, v := range before {
		before[k] = bytes.Clone(v)
	}

	mu.Lock()
	state = strings.Repeat("b", 64)
	mu.Unlock()

	s.hub.build(t.Context(), nil)

	second, _ := s.hub.current(t.Context())
	if !maps.EqualFunc(first.keys, before, sameJSON) {
		t.Errorf("first snapshot changed after a second build: %s", first.keys["state"])
	}

	if bytes.Equal(second.keys["state"], first.keys["state"]) {
		t.Errorf("second build kept %s", second.keys["state"])
	}
}

// dashboardKeys are the json keys of Dashboard that are not the core's.
func dashboardKeys(t *testing.T) []string {
	t.Helper()

	var keys []string

	for field := range reflect.TypeFor[Dashboard]().Fields() {
		key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if key == "" || key == "-" || slices.ContainsFunc(CoreSections(), func(c features.BoardSection) bool { return c.Key == key }) {
			continue
		}

		keys = append(keys, key)
	}

	if len(keys) < 40 {
		t.Fatalf("found %d keys", len(keys))
	}

	return keys
}

// routeSections are the sections of a board that some routes read.
func routeSections() []features.BoardSection {
	every := []string{features.AllRoutes}

	return []features.BoardSection{
		{Key: "state", Routes: every}, {Key: "alerts", Routes: every}, {Key: "leaders", Routes: every},
		{Key: "mail", Routes: []string{"tasks", "patrol", "issues"}}, {Key: "chats", Routes: []string{"tasks"}},
		{Key: "rules", Routes: []string{"reviews"}}, {Key: "security", Routes: []string{"patrol"}},
		{Key: "awake", Routes: []string{"patrol"}},
	}
}

// The hub wants the keys of the open routes' union and the frame's.
func TestHubWantsUnionOfOpenRoutes(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.SetModules(nil, routeSections())

	h := s.hub
	h.subscribe([]string{"tasks"})
	h.subscribe([]string{"issues"})

	want, routes := h.wanted()
	if !slices.Equal(routes, []string{"issues", "tasks"}) {
		t.Fatalf("routes %v, want [issues tasks]", routes)
	}

	for key, ok := range map[string]bool{
		"token": true, "routes": true, "state": true, "leaders": true, "mail": true, "chats": true,
		"rules": false, "security": false, "awake": false,
	} {
		if got := want.Has(key); got != ok {
			t.Errorf("Has(%q) = %v, want %v", key, got, ok)
		}
	}

	h.unsubscribe([]string{"tasks"})

	if want, routes = h.wanted(); want.Has("chats") || !slices.Equal(routes, []string{"issues"}) {
		t.Errorf("after tasks left: chats wanted %v, routes %v", want.Has("chats"), routes)
	}
}

// A stream with no route, and one whose route no section names, wants every key.
func TestHubUnknownRouteWantsAll(t *testing.T) {
	t.Parallel()

	for name, routes := range map[string][]string{"no route": nil, "unnamed route": {"issues", "ui-kit"}, "all": {features.AllRoutes}} {
		s := seeded(t)
		s.SetModules(nil, routeSections())
		s.hub.subscribe(routes)

		want, got := s.hub.wanted()
		if !want.Has("rules") || !slices.Equal(got, []string{features.AllRoutes}) {
			t.Errorf("%s: rules wanted %v, routes %v, want every key and [*]", name, want.Has("rules"), got)
		}
	}
}

// A build that straddles a route move is dropped.
func TestHubDropsBuildAcrossRouteMove(t *testing.T) {
	t.Parallel()

	var (
		started = make(chan struct{})
		release = make(chan struct{})
		once    sync.Once
	)

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		once.Do(func() {
			close(started)
			<-release
		})

		return Dashboard{State: "a"}
	}, nil)
	s.SetModules(nil, routeSections())

	h := s.hub
	h.subscribe([]string{"issues"})

	done := make(chan struct{})

	go func() {
		h.build(t.Context(), nil)
		close(done)
	}()

	<-started
	h.subscribe([]string{"reviews"})
	close(release)
	<-done

	if h.snap != nil {
		t.Fatalf("a build for the old routes was published: %v", slices.Sorted(maps.Keys(h.snap.keys)))
	}
}

// syncRecorder is a stream's response, readable while the stream runs.
type syncRecorder struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	head http.Header
}

func (w *syncRecorder) Header() http.Header {
	if w.head == nil {
		w.head = http.Header{}
	}

	return w.head
}

func (w *syncRecorder) WriteHeader(int) {}

func (w *syncRecorder) Flush() {}

func (w *syncRecorder) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.Write(b)
}

func (w *syncRecorder) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.String()
}

// openStream runs a stream on the query, come in on entry, in the background; stop ends it.
func openStream(t *testing.T, s *Server, entry features.EntryPoint, query string) (out *syncRecorder, stop func()) {
	t.Helper()

	ctx, cancel := context.WithCancel(withEntry(t.Context(), entry))
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/patrol/api/stream?"+query, nil)
	out, done := &syncRecorder{}, make(chan struct{})

	go func() {
		s.stream(out, req)
		close(done)
	}()

	return out, func() {
		cancel()
		<-done
	}
}

// firstFrame is the board of a stream's first frame.
func firstFrame(t *testing.T, body string) boardKeys {
	t.Helper()

	_, rest, _ := strings.Cut(body, "data: ")
	frame, _, _ := strings.Cut(rest, "\n\n")

	keys, err := splitKeys([]byte(frame))
	if err != nil {
		t.Fatalf("first frame %q: %v", frame, err)
	}

	return keys
}

// lastPatch is the newest `patch` frame of a stream's body.
func lastPatch(t *testing.T, body string) boardPatch {
	t.Helper()

	at := strings.LastIndex(body, "event: patch\ndata: ")
	if at < 0 {
		return boardPatch{}
	}

	_, rest, _ := strings.Cut(body[at:], "data: ")
	frame, _, _ := strings.Cut(rest, "\n\n")

	var p boardPatch
	if err := json.Unmarshal([]byte(frame), &p); err != nil {
		t.Fatalf("patch %q: %v", frame, err)
	}

	return p
}

// With only the issues route open the view gets a Want refusing security and rules, and the first frame lacks them.
func TestStreamIssuesOnlySkipsSections(t *testing.T) {
	t.Parallel()

	var (
		mu    sync.Mutex
		wants []Want
	)

	s := seeded(t)
	s.OnDashboard(func(w Want) Dashboard {
		mu.Lock()
		defer mu.Unlock()

		wants = append(wants, w)

		return Dashboard{State: "a", Alerts: []Alert{{Text: "x"}}, Leaders: []LeaderCard{{Role: "steward"}}, Security: Security{OK: 1},
			Rules: []RuleRow{{ID: 1}}, Awake: &AwakeView{At: 1}}
	}, nil)
	s.SetModules(nil, routeSections())

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	w := &syncRecorder{}
	s.stream(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/patrol/api/stream?route=issues", nil))

	keys := firstFrame(t, w.String())
	for _, k := range []string{"rules", "awake", "security"} {
		if _, ok := keys[k]; ok {
			t.Errorf("the first frame holds %q, which no open route reads", k)
		}
	}

	for _, k := range []string{"token", "alerts", "leaders", "state"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("the first frame lacks %q", k)
		}
	}

	if got := string(keys["routes"]); got != `["issues"]` {
		t.Errorf("routes %s, want [\"issues\"]", got)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(wants) == 0 || wants[0].Has("security") || wants[0].Has("rules") || !wants[0].Has("alerts") {
		t.Errorf("the view got a Want that does not name the issues page's keys: %d calls", len(wants))
	}
}

// A stream opening on another route gets its keys, the open stream gets them as a patch, and they go when it leaves.
func TestStreamNewRouteGetsItsKeys(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: "a", Rules: []RuleRow{{ID: 1}}} }, nil)
	s.SetModules(nil, routeSections())
	s.OnJournal(&headJournal{})

	go s.hub.run(t.Context())

	issues, stopIssues := openStream(t, s, features.EntryLoopback, "route=issues")
	defer stopIssues()

	testkit.Eventually(t, "the issues frame", func() bool { return strings.Contains(issues.String(), "data: ") })

	if _, ok := firstFrame(t, issues.String())["rules"]; ok {
		t.Fatal("the issues stream got rules")
	}

	reviews, stopReviews := openStream(t, s, features.EntryLoopback, "route=reviews")

	testkit.Eventually(t, "the reviews frame", func() bool { return strings.Contains(reviews.String(), "data: ") })

	if got := firstFrame(t, reviews.String())["rules"]; got == nil {
		t.Fatal("the reviews stream's first frame lacks rules")
	}

	testkit.Eventually(t, "rules patched to the issues stream", func() bool { return lastPatch(t, issues.String()).Set["rules"] != nil })

	stopReviews()

	testkit.Eventually(t, "rules dropped from the issues stream", func() bool { return slices.Contains(lastPatch(t, issues.String()).Del, "rules") })
}

// A tailnet stream reads the pocket route whatever it asks: in its first frame and its patches only the keys whose
// sections name pocket, and no journal event, while a loopback stream gets them all.
func TestTailnetStreamCarriesOnlyPocket(t *testing.T) {
	t.Parallel()

	// What the board holds: intake on from 1, fields no phone gets from 2, a step of issue 11 running from 3.
	var phase atomic.Int64

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		at := phase.Load()
		lead := LeaderCard{Role: tracker.RoleSteward, Intake: at > 0, Cards: []tracker.ItemSummary{
			{ID: 11, Kind: tracker.KindIssue, State: tracker.StateWorking}, {ID: 12, Kind: tracker.KindIssue, State: tracker.StateNew}}}

		if at > 1 {
			lead.Busy, lead.Cards[0].Lane, lead.Cards[1].LiveTokens = 1, "/lanes/i11", 40
		}

		if at > 2 {
			lead.Cards[0].Trail = []tracker.StepHead{{ID: 3, Step: tracker.StepCode, Started: 5}}
		}

		return Dashboard{State: "a", Controls: []ControlRow{{}}, Commands: []CommandRow{{Cmd: "refresh"}},
			Leaders: []LeaderCard{lead}, Rules: []RuleRow{{ID: 1}}}
	}, nil)

	outcomes := []map[string]string{{"id": "b-1", "cmd": "merge"}, {"id": "b-2", "cmd": "seen"}, {"id": "b-3", "cmd": "gone"}}

	s.SetModules([]features.Command{features.PageCommand("merge"), features.PageCommand("seen").OnTailnet()}, []features.BoardSection{
		{Key: outcomesKey, Routes: []string{features.AllRoutes, pocketRoute},
			Build: func(context.Context) (any, error) { return outcomes, nil }},
		{Key: "commands", Routes: []string{features.AllRoutes}},
		{Key: "state", Routes: []string{features.AllRoutes}},
		{Key: "leaders", Routes: []string{features.AllRoutes, pocketRoute}},
		{Key: "rules", Routes: []string{"tasks"}},
	})

	j := &headJournal{}
	s.OnJournal(j)

	go s.hub.run(t.Context())

	desk, stopDesk := openStream(t, s, features.EntryLoopback, "")
	defer stopDesk()

	phone, stopPhone := openStream(t, s, features.EntryTailnet, "route=tasks")
	defer stopPhone()

	testkit.Eventually(t, "both first frames", func() bool {
		return strings.Contains(desk.String(), "data: ") && strings.Contains(phone.String(), "data: ")
	})

	first := firstFrame(t, phone.String())
	if got := string(first["routes"]); got != `["pocket"]` || first["leaders"] == nil {
		t.Errorf("tailnet routes %s, leaders %s", got, first["leaders"])
	}

	if got := string(first[outcomesKey]); got != `[{"cmd":"seen","id":"b-2"}]` {
		t.Errorf("tailnet outcomes %s, want the opened command's alone", got)
	}

	if got := string(firstFrame(t, desk.String())[outcomesKey]); strings.Count(got, `"cmd"`) != len(outcomes) {
		t.Errorf("loopback outcomes %s, want all", got)
	}

	for _, k := range []string{"token", "controls", "state", "rules", "commands"} {
		if _, ok := first[k]; ok {
			t.Errorf("the tailnet frame holds %q", k)
		}

		if _, ok := firstFrame(t, desk.String())[k]; !ok {
			t.Errorf("the loopback frame lacks %q", k)
		}
	}

	phase.Store(1)
	j.emit("item.moved")
	s.Push()

	testkit.Eventually(t, "the event on loopback and leaders patched on tailnet", func() bool {
		return strings.Contains(desk.String(), "event: event") && lastPatch(t, phone.String()).Set["leaders"] != nil
	})

	if p := lastPatch(t, phone.String()); len(p.Set) != 1 || len(p.Del) != 0 {
		t.Errorf("tailnet patch set %v del %v, want leaders alone", slices.Sorted(maps.Keys(p.Set)), p.Del)
	}

	phase.Store(2)
	s.Push()

	testkit.Eventually(t, "the withheld fields patched on loopback", func() bool {
		return lastPatch(t, desk.String()).Set[cardKey(tracker.RoleSteward, 12)] != nil
	})

	phase.Store(3)
	s.Push()

	card := cardKey(tracker.RoleSteward, 11)

	testkit.Eventually(t, "the step's start on tailnet", func() bool { return lastPatch(t, phone.String()).Set[card] != nil })

	if p := lastPatch(t, phone.String()); len(p.Set) != 1 || len(p.Del) != 0 || strings.Count(phone.String(), "event: patch") != 2 {
		t.Errorf("tailnet patches %s, want the head's and then %s alone", phone.String(), card)
	}

	if strings.Contains(phone.String(), "event: event") {
		t.Error("the tailnet stream got a journal event")
	}
}

// `after` starts the journal at its seq; a Last-Event-ID wins over it.
func TestJournalStartAfterQuery(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	j := &headJournal{}
	j.head.Store(9)
	s.OnJournal(j)

	for _, tc := range []struct {
		query, lastID string
		want          int64
	}{{"after=7", "", 7}, {"after=7", "3", 3}, {"after=x", "", 9}, {"", "", 9}} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/patrol/api/stream?"+tc.query, nil)
		if tc.lastID != "" {
			r.Header.Set("Last-Event-ID", tc.lastID)
		}

		if got := s.journalStart(r); got != tc.want {
			t.Errorf("after %q, Last-Event-ID %q: start %d, want %d", tc.query, tc.lastID, got, tc.want)
		}
	}
}

// wantLine fails unless got is one line holding every part.
func wantLine(t *testing.T, got string, parts ...string) {
	t.Helper()

	if strings.Count(got, "\n") != 1 {
		t.Fatalf("want one line, got %q", got)
	}

	for _, p := range parts {
		if !strings.Contains(got, p) {
			t.Fatalf("line %q lacks %q", got, p)
		}
	}
}

// wantNoSections fails when the section times reach the board sent to the page.
func wantNoSections(t *testing.T) {
	t.Helper()

	b, err := encode(Dashboard{Sections: []Section{{Name: "tracker.Board", Took: time.Second}}})
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(b), "Sections") || strings.Contains(string(b), "tracker.Board") {
		t.Fatalf("the sections reached the board: %s", b)
	}
}

func TestCanceled(t *testing.T) {
	t.Parallel()

	live := t.Context()
	done, cancel := context.WithCancel(context.WithoutCancel(live))
	cancel()

	for _, c := range []struct {
		stopped bool
		err     error
		want    bool
	}{
		{true, context.Canceled, true},
		{true, fmt.Errorf("pins: %w", context.Canceled), true},
		{false, context.Canceled, false},
		{true, errBoom, false},
	} {
		ctx := live
		if c.stopped {
			ctx = done
		}

		if got := canceled(ctx, c.err); got != c.want {
			t.Errorf("canceled(%v, %v) = %v", ctx.Err(), c.err, got)
		}
	}
}
