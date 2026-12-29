package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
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

	"patrol/internal/area"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/remote"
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

// cardKey is the wire key of a leader's card.
func cardKey(role string, id int64) string {
	return fmt.Sprintf("%s/%s/%d", leadersKey, role, id)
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

	var roles []string
	if err := json.Unmarshal(base[leadersKey], &roles); err != nil || !slices.Equal(roles, []string{"steward", "inspector"}) {
		t.Fatalf("leaders %s, %v; want the roles in order", base[leadersKey], err)
	}

	for role, want := range map[string][]int64{"steward": {1, 2}, "inspector": {9}} {
		var head struct {
			Cards []int64 `json:"cards"`
		}

		if err := json.Unmarshal(base["leaders/"+role], &head); err != nil || !slices.Equal(head.Cards, want) {
			t.Fatalf("head %s holds %s, %v; want %v", role, base["leaders/"+role], err, want)
		}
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
		{"added", []tracker.ItemSummary{card(1, "a"), card(2, "b"), card(3, "c")},
			[]string{"leaders/steward", "leaders/steward/3"}, nil},
		{"removed", []tracker.ItemSummary{card(1, "a")}, []string{"leaders/steward"}, []string{"leaders/steward/2"}},
		{"moved", []tracker.ItemSummary{card(2, "b"), card(1, "a")}, []string{"leaders/steward"}, nil},
		{"same", []tracker.ItemSummary{card(1, "a"), card(2, "b")}, nil, nil},
	} {
		_, cur := wireOf(t, tc.cards...)

		p := diffKeys(base, cur)
		if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, tc.set) || !slices.Equal(p.Del, tc.del) {
			t.Errorf("%s: set %v del %v, want %v and %v", tc.name, set, p.Del, tc.set, tc.del)
		}
	}

	raw, err := encode(Dashboard{State: "a", Leaders: []LeaderCard{
		{Role: "steward", Cards: []tracker.ItemSummary{card(1, "a"), card(2, "b")}},
		{Role: "inspector", Last: "done", Cards: []tracker.ItemSummary{{ID: 9, Kind: tracker.KindReview}}},
	}})
	if err != nil {
		t.Fatal(err)
	}

	changed, err := splitKeys(raw)
	if err != nil {
		t.Fatal(err)
	}

	cur, err := wireKeys(changed, &snapshot{keys: keys, wire: base})
	if err != nil {
		t.Fatal(err)
	}

	if set := slices.Sorted(maps.Keys(diffKeys(base, cur).Set)); !slices.Equal(set, []string{"leaders/inspector"}) {
		t.Errorf("a changed head sets %v, want its own key alone", set)
	}
}

func TestWireKeysSplitsTasksAndAreas(t *testing.T) {
	t.Parallel()

	part := func(id int64, title string) tracker.ItemView {
		return tracker.ItemView{ID: id, Title: title}
	}
	task := func(stage string, parts ...tracker.ItemView) []TaskCard {
		return []TaskCard{{Key: "A-1", Stage: stage, Parts: parts}}
	}
	agent := func(name, profile string, runs ...area.Run) AreaCard {
		return AreaCard{Area: area.Area{Agent: name}, Profile: profile, Runs: runs}
	}
	run := func(id int64, kind string) area.Run { return area.Run{ID: id, Kind: kind} }
	split := func(tasks []TaskCard, areas ...AreaCard) (keys, wire boardKeys) {
		t.Helper()

		raw, err := encode(Dashboard{Tasks: tasks, Areas: areas})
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

	parts := []tracker.ItemView{part(1, "a"), part(2, "b")}
	runs := []area.Run{run(5, "a"), run(6, "b")}
	agents := []AreaCard{agent("guard", "", runs...), agent("scribe", "", run(7, "c"))}
	keys, base := split(task("new", parts...), agents...)

	for _, k := range []string{"tasks/A-1/1", "tasks/A-1/2", "areas/guard", "areas/scribe", "areas/guard/5"} {
		if base[k] == nil {
			t.Fatalf("no key %s", k)
		}
	}

	if again, err := wireKeys(keys, &snapshot{keys: keys, wire: base}); err != nil || !maps.EqualFunc(again, base, sameJSON) {
		t.Errorf("unchanged keys gave another split, %v", err)
	}

	for _, tc := range []struct {
		name     string
		tasks    []TaskCard
		areas    []AreaCard
		set, del []string
	}{
		{"part changed", task("new", part(1, "a2"), part(2, "b")), agents, []string{"tasks/A-1/1"}, nil},
		{"task changed", task("done", parts...), agents, []string{tasksKey}, nil},
		{"part added", task("new", part(1, "a"), part(2, "b"), part(3, "c")), agents,
			[]string{tasksKey, "tasks/A-1/3"}, nil},
		{"part removed", task("new", part(1, "a")), agents, []string{tasksKey}, []string{"tasks/A-1/2"}},
		{"part moved", task("new", part(2, "b"), part(1, "a")), agents, []string{tasksKey}, nil},
		{"agent changed", task("new", parts...), []AreaCard{agent("guard", "work", runs...), agents[1]},
			[]string{"areas/guard"}, nil},
		{"run changed", task("new", parts...), []AreaCard{agent("guard", "", run(5, "a2"), runs[1]), agents[1]},
			[]string{"areas/guard/5"}, nil},
		{"run added", task("new", parts...), []AreaCard{agent("guard", "", run(5, "a"), runs[1], run(8, "d")), agents[1]},
			[]string{"areas/guard", "areas/guard/8"}, nil},
		{"run removed", task("new", parts...), []AreaCard{agent("guard", "", runs[0]), agents[1]},
			[]string{"areas/guard"}, []string{"areas/guard/6"}},
		{"agent added", task("new", parts...), append(slices.Clone(agents), agent("sage", "")),
			[]string{areasKey, "areas/sage"}, nil},
		{"agent removed", task("new", parts...), agents[:1], []string{areasKey}, []string{"areas/scribe", "areas/scribe/7"}},
		{"agent moved", task("new", parts...), []AreaCard{agents[1], agents[0]}, []string{areasKey}, nil},
	} {
		_, cur := split(tc.tasks, tc.areas...)

		p := diffKeys(base, cur)
		if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, tc.set) || !slices.Equal(p.Del, tc.del) {
			t.Errorf("%s: set %v del %v, want %v and %v", tc.name, set, p.Del, tc.set, tc.del)
		}
	}

	if bytes.Contains(base["areas/guard"], []byte(`"sent"`)) {
		t.Errorf("an absent list became %s", base["areas/guard"])
	}
}

func TestWireKeysSplitsAreaMessages(t *testing.T) {
	t.Parallel()

	message := func(id int64, body string) area.Message { return area.Message{ID: id, Body: body} }
	said := func(id int64, text string) Said { return Said{ID: id, Text: text} }
	mail := func(messages []area.Message, sent ...Said) AreaCard {
		return AreaCard{Area: area.Area{Agent: "guard"}, Messages: messages, Sent: sent}
	}
	wireOf := func(card AreaCard) boardKeys {
		t.Helper()

		raw, err := encode(Dashboard{Areas: []AreaCard{card}})
		if err != nil {
			t.Fatal(err)
		}

		keys, err := splitKeys(raw)
		if err != nil {
			t.Fatal(err)
		}

		wire, err := wireKeys(keys, nil)
		if err != nil {
			t.Fatal(err)
		}

		return wire
	}

	messages := []area.Message{message(1, "a"), message(2, "b")}
	sent := []Said{said(3, "c"), said(4, "d")}
	base := wireOf(mail(messages, sent...))

	for _, tc := range []struct {
		name     string
		card     AreaCard
		set, del []string
	}{
		{"message changed", mail([]area.Message{message(1, "a2"), messages[1]}, sent...),
			[]string{"areas/guard/messages/1"}, nil},
		{"message added", mail(append(slices.Clone(messages), message(5, "e")), sent...),
			[]string{"areas/guard", "areas/guard/messages/5"}, nil},
		{"message removed", mail(messages[:1], sent...), []string{"areas/guard"}, []string{"areas/guard/messages/2"}},
		{"message moved", mail([]area.Message{messages[1], messages[0]}, sent...), []string{"areas/guard"}, nil},
		{"sent changed", mail(messages, said(3, "c2"), sent[1]), []string{"areas/guard/sent/3"}, nil},
		{"sent added", mail(messages, sent[0], sent[1], said(6, "f")),
			[]string{"areas/guard", "areas/guard/sent/6"}, nil},
		{"sent removed", mail(messages, sent[0]), []string{"areas/guard"}, []string{"areas/guard/sent/4"}},
		{"sent moved", mail(messages, sent[1], sent[0]), []string{"areas/guard"}, nil},
	} {
		p := diffKeys(base, wireOf(tc.card))
		if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, tc.set) || !slices.Equal(p.Del, tc.del) {
			t.Errorf("%s: set %v del %v, want %v and %v", tc.name, set, p.Del, tc.set, tc.del)
		}
	}

	long := strings.Repeat("я", 1500)

	longMessages := make([]area.Message, 0, 10)
	longSent := make([]Said, 0, 10)

	for id := range int64(10) {
		longMessages = append(longMessages, message(id+1, long))
		longSent = append(longSent, said(id+1, long))
	}

	base = wireOf(mail(longMessages, longSent...))
	head := mail(longMessages, longSent...)
	head.Profile = "work"
	oneMessage := slices.Clone(longMessages)
	oneMessage[0].Body += "!"
	oneSent := slices.Clone(longSent)
	oneSent[0].Text += "!"

	for name, card := range map[string]AreaCard{
		"head":    head,
		"message": mail(oneMessage, longSent...),
		"sent":    mail(longMessages, oneSent...),
	} {
		var n int
		for _, v := range diffKeys(base, wireOf(card)).Set {
			n += len(v)
		}

		if n == 0 || n >= 8<<10 {
			t.Errorf("a changed %s sends %d bytes, want under 8 KiB", name, n)
		}
	}
}

func TestWireKeysSplitsGroupsAndDeputy(t *testing.T) {
	t.Parallel()

	row := func(key, line string) TaskRow { return TaskRow{Key: key, Line: line} }
	groups := func(work, done []TaskRow) []TaskGroup {
		return []TaskGroup{{Name: "work", Tasks: work}, {Name: "done", Tasks: done}}
	}
	dialogue := func(ask int64, why string) DeputyDialogue { return DeputyDialogue{Ask: ask, Why: why} }
	decision := func(ask, id int64, act string) DeputyDecision { return DeputyDecision{Ask: ask, ID: id, Act: act} }
	deputy := func(history []DeputyDialogue, decisions ...DeputyDecision) *DeputyBoard {
		return &DeputyBoard{Level: "low", History: history, Decisions: decisions, Summaries: []DeputySummary{{ID: 8}, {ID: 7, Read: true}}}
	}
	read := deputy([]DeputyDialogue{dialogue(1, "a"), dialogue(2, "b")}, decision(4, 0, "a"), decision(0, 9, "b"))
	read.Summaries[0].Read = true
	split := func(g []TaskGroup, d *DeputyBoard) (keys, wire boardKeys) {
		t.Helper()

		raw, err := encode(Dashboard{Groups: g, Deputy: d})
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

	work, done := []TaskRow{row("A-1", "a"), row("A-2", "b")}, []TaskRow{row("A-3", "c")}
	history := []DeputyDialogue{dialogue(1, "a"), dialogue(2, "b")}
	decided := []DeputyDecision{decision(4, 0, "a"), decision(0, 9, "b")}
	keys, base := split(groups(work, done), deputy(history, decided...))

	for _, k := range []string{"groups/A-1", "groups/A-3", "deputy/1", "deputy/decisions/4",
		"deputy/decisions/record-9"} {
		if base[k] == nil {
			t.Fatalf("no key %s", k)
		}
	}

	if again, err := wireKeys(keys, &snapshot{keys: keys, wire: base}); err != nil || !maps.EqualFunc(again, base, sameJSON) {
		t.Errorf("unchanged keys gave another split, %v", err)
	}

	same := groups(work, done)

	for _, tc := range []struct {
		name     string
		groups   []TaskGroup
		deputy   *DeputyBoard
		set, del []string
	}{
		{"row changed", groups([]TaskRow{row("A-1", "a2"), work[1]}, done), deputy(history, decided...),
			[]string{"groups/A-1"}, nil},
		{"row removed", groups(work[:1], done), deputy(history, decided...),
			[]string{groupsKey}, []string{"groups/A-2"}},
		{"row moved", groups(work[:1], append(slices.Clone(done), work[1])), deputy(history, decided...),
			[]string{groupsKey}, nil},
		{"dialogue changed", same, deputy([]DeputyDialogue{dialogue(1, "a2"), history[1]}, decided...),
			[]string{"deputy/1"}, nil},
		{"dialogue added", same, deputy(append(slices.Clone(history), dialogue(5, "c")), decided...),
			[]string{deputyKey, "deputy/5"}, nil},
		{"dialogue removed", same, deputy(history[:1], decided...), []string{deputyKey}, []string{"deputy/2"}},
		{"dialogues moved", same, deputy([]DeputyDialogue{history[1], history[0]}, decided...),
			[]string{deputyKey}, nil},
		{"decision changed", same, deputy(history, decision(4, 0, "a2"), decided[1]),
			[]string{"deputy/decisions/4"}, nil},
		{"record changed", same, deputy(history, decided[0], decision(0, 9, "b2")),
			[]string{"deputy/decisions/record-9"}, nil},
		{"summary read", same, read, []string{"deputy/summaries/8"}, nil},
	} {
		_, cur := split(tc.groups, tc.deputy)

		p := diffKeys(base, cur)
		if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, tc.set) || !slices.Equal(p.Del, tc.del) {
			t.Errorf("%s: set %v del %v, want %v and %v", tc.name, set, p.Del, tc.set, tc.del)
		}
	}

	_, empty := split(nil, &DeputyBoard{})

	var head map[string]any
	if err := json.Unmarshal(empty[deputyKey], &head); err != nil || head["history"] != nil || head["decisions"] != nil {
		t.Errorf("absent lists became %s, %v", empty[deputyKey], err)
	}
}

func TestWireKeysSplitsJobsAndFeatures(t *testing.T) {
	t.Parallel()

	job := func(name string, state JobState) Job { return Job{Name: name, State: state} }
	feature := func(name string, now ...string) FeatureRow { return FeatureRow{Name: name, Now: now} }
	split := func(jobs []Job, features ...FeatureRow) (keys, wire boardKeys) {
		t.Helper()

		raw, err := encode(Dashboard{Jobs: jobs, Features: features})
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

	jobs := []Job{job("mr/poll", ""), job("jira/sync", "")}
	rows := []FeatureRow{feature("mr"), feature("jira")}
	keys, base := split(jobs, rows...)

	for _, k := range []string{"jobs/mr/poll", "jobs/jira/sync", "features/mr", "features/jira"} {
		if base[k] == nil {
			t.Fatalf("no key %s", k)
		}
	}

	if again, err := wireKeys(keys, &snapshot{keys: keys, wire: base}); err != nil || !maps.EqualFunc(again, base, sameJSON) {
		t.Errorf("unchanged keys gave another split, %v", err)
	}

	if _, none := split(jobs); none[featuresKey] != nil {
		t.Errorf("absent features are sent as %s", none[featuresKey])
	}

	running := []Job{job("mr/poll", "running"), jobs[1]}
	busy := []FeatureRow{feature("mr", "mr/poll"), rows[1]}
	ended := []FeatureRow{{Name: "mr", Recent: []EndedRow{{Name: "coder:1"}}}, rows[1]}
	described := []FeatureRow{{Name: "mr", What: "merge requests"}, rows[1]}

	for _, tc := range []struct {
		name     string
		jobs     []Job
		features []FeatureRow
		set, del []string
	}{
		{"job starts", running, busy, []string{"features/mr:work", "jobs/mr/poll"}, nil},
		{"recent changed", jobs, ended, []string{"features/mr:work"}, nil},
		{"static field changed", jobs, described, []string{"features/mr"}, nil},
		{"job added", append(slices.Clone(jobs), job("mr/sweep", "")), rows, []string{jobsKey, "jobs/mr/sweep"}, nil},
		{"job removed", jobs[:1], rows, []string{jobsKey}, []string{"jobs/jira/sync"}},
		{"job moved", []Job{jobs[1], jobs[0]}, rows, []string{jobsKey}, nil},
		{"feature added", jobs, append(slices.Clone(rows), feature("ci")), []string{featuresKey, "features/ci"}, nil},
		{"feature removed", jobs, rows[:1], []string{featuresKey}, []string{"features/jira"}},
		{"feature moved", jobs, []FeatureRow{rows[1], rows[0]}, []string{featuresKey}, nil},
	} {
		_, cur := split(tc.jobs, tc.features...)

		p := diffKeys(base, cur)
		if set := slices.Sorted(maps.Keys(p.Set)); !slices.Equal(set, tc.set) || !slices.Equal(p.Del, tc.del) {
			t.Errorf("%s: set %v del %v, want %v and %v", tc.name, set, p.Del, tc.set, tc.del)
		}

		// A job's end is its start undone, and drops the emptied work key.
		if tc.name == "job starts" {
			p := diffKeys(cur, base)
			set := slices.Sorted(maps.Keys(p.Set))

			if !slices.Equal(set, []string{"jobs/mr/poll"}) || !slices.Equal(p.Del, []string{"features/mr:work"}) {
				t.Errorf("job ends: set %v del %v", set, p.Del)
			}
		}
	}

	_, was := split(jobs, busy...)
	_, cur := split(jobs, rows[1])

	if del := diffKeys(was, cur).Del; !slices.Equal(del, []string{"features/mr", "features/mr:work"}) {
		t.Errorf("busy feature removed: del %v", del)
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

// What the desktop is sent is followed by one ping long before the idle one; a paired phone waits for the idle one.
func TestStreamPingsAfterFrame(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := newBubbleRig(t, twoSections(&features.BoardSection{Kinds: []string{"item.*"}}, &features.BoardSection{}))
		paired := withTransport(withDevice(t.Context(), &remote.Device{ID: 1}), remote.TransportLAN)
		desk, stopDesk := openStreamCtx(t.Context(), r.s, features.EntryLoopback, "route=tasks")
		phone, stopPhone := openStreamCtx(paired, r.s, features.EntryTailnet, "route=tasks")

		pings := func(want int, when string) {
			t.Helper()
			time.Sleep(2 * tailPing)
			synctest.Wait()

			if got := strings.Count(desk.String(), ": ping\n\n"); got != want {
				t.Errorf("%s: the desktop got %d pings, want %d", when, got, want)
			}

			if got := strings.Count(phone.String(), ": ping\n\n"); got != 0 {
				t.Errorf("%s: the phone got %d pings", when, got)
			}
		}

		pings(1, "after the board")
		pings(1, "with nothing sent since")

		r.j.emit("item.moved")
		time.Sleep(journalWatch)
		pings(2, "after the patch")

		for _, out := range []*syncRecorder{desk, phone} {
			if !strings.Contains(out.String(), "event: patch\n") {
				t.Error("no patch was sent")
			}
		}

		stopDesk()
		stopPhone()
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

// A section whose Build fails or does not encode keeps its last value while the others go out, in a partial and a
// full build; the hook hears the failure and the recovery once, and the failure builds nothing by itself.
func TestHubFailedSectionKeepsItsValue(t *testing.T) {
	t.Parallel()

	for name, bad := range map[string]func() (any, error){
		"error":       func() (any, error) { return nil, io.ErrUnexpectedEOF },
		"unencodable": func() (any, error) { return make(chan int), nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				var (
					failing           atomic.Bool
					xBuilds, okBuilds atomic.Int64
					mu                sync.Mutex
					told              []string
				)

				all := []string{features.AllRoutes}
				r := newBubbleRig(t, []features.BoardSection{
					{Key: "x", Routes: all, Build: func(context.Context) (any, error) {
						n := xBuilds.Add(1)

						if failing.Load() {
							return bad()
						}

						return n, nil
					}},
					{Key: "y", Routes: all, Build: func(context.Context) (any, error) { return okBuilds.Add(1), nil }},
					{Key: "never", Routes: all, Build: func(context.Context) (any, error) { return bad() }},
				})
				r.s.OnSectionErr(func(key string, err error) {
					mu.Lock()

					told = append(told, fmt.Sprintf("%s %t", key, err != nil))
					mu.Unlock()

					r.s.Push()
				})

				check := func(step, x, y string) {
					t.Helper()

					time.Sleep(time.Minute)
					synctest.Wait()

					if r.key("x") != x || r.key("y") != y || r.key("never") != "" {
						t.Errorf("%s: x %q y %q never %q, want x %q y %q", step, r.key("x"), r.key("y"), r.key("never"), x, y)
					}
				}

				check("first build", "1", "1")
				failing.Store(true)

				// The partial build fails x, whose Push then makes every section once.
				r.s.PushSections("x", "y")
				check("partial build", "1", "3")

				r.s.hub.subscribe([]string{"other"})
				check("full build after a route change", "1", "4")

				failing.Store(false)
				r.s.PushSections("y")
				check("recovery with another key's update", "6", "6")

				if xBuilds.Load() != 6 {
					t.Errorf("x built %d times, want 6", xBuilds.Load())
				}

				mu.Lock()
				defer mu.Unlock()

				if want := []string{"x true", "x false"}; !slices.Equal(told, want) {
					t.Errorf("the hook heard %v, want %v", told, want)
				}

				r.stop()
			})
		})
	}
}

// A section cancelled with its context is no failure: nothing is published and the build is made again.
func TestHubFailedSectionCancelled(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{} }, nil)
	s.SetModules(nil, []features.BoardSection{{Key: "x", Routes: []string{features.AllRoutes},
		Build: func(ctx context.Context) (any, error) { return nil, ctx.Err() }}})
	s.OnSectionErr(func(key string, err error) { t.Errorf("the hook heard %s %v", key, err) })
	s.hub.subscribe(nil)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.hub.build(ctx, nil)

	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	if s.hub.snap != nil || !s.hub.all {
		t.Errorf("snapshot %v, all %v, want none and a build to make again", s.hub.snap, s.hub.all)
	}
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

	return openStreamCtx(t.Context(), s, entry, query)
}

// openStreamCtx is openStream for a request whose context already holds its device and transport; accept is its
// Accept-Encoding.
func openStreamCtx(parent context.Context, s *Server, entry features.EntryPoint, query string, accept ...string) (out *syncRecorder, stop func()) {
	ctx, cancel := context.WithCancel(withEntry(parent, entry))
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/patrol/api/stream?"+query, nil)

	for _, a := range accept {
		req.Header.Add("Accept-Encoding", a)
	}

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

// wantFullFrame checks a full phone's first frame: the desktop's keys without its page token.
func wantFullFrame(t *testing.T, body string) {
	t.Helper()

	whole := firstFrame(t, body)
	for _, k := range []string{"controls", "state", "rules"} {
		if _, ok := whole[k]; !ok {
			t.Errorf("the full phone's frame lacks %q", k)
		}
	}

	if _, ok := whole[tokenKey]; ok {
		t.Error("the full phone's frame holds the desktop token")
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

// A stream opening on another route gets its keys; the open stream of the old route never does.
func TestStreamNewRouteGetsItsKeys(t *testing.T) {
	t.Parallel()

	var state atomic.Value

	state.Store("a")

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		now, _ := state.Load().(string)

		return Dashboard{State: now, Rules: []RuleRow{{ID: 1}}, Security: Security{OK: 1}}
	}, nil)
	s.SetModules(nil, routeSections())
	s.OnJournal(&headJournal{})

	go s.hub.run(t.Context())

	issues, stopIssues := openStream(t, s, features.EntryLoopback, "route=issues")
	defer stopIssues()

	testkit.Eventually(t, "the issues frame", func() bool { return strings.Contains(issues.String(), "data: ") })

	reviews, stopReviews := openStream(t, s, features.EntryLoopback, "route=reviews")
	defer stopReviews()

	testkit.Eventually(t, "the reviews frame", func() bool { return strings.Contains(reviews.String(), "data: ") })

	if got := firstFrame(t, reviews.String())["rules"]; got == nil {
		t.Fatal("the reviews stream's first frame lacks rules")
	}

	state.Store("b")
	s.Push()

	for name, out := range map[string]*syncRecorder{"issues": issues, "reviews": reviews} {
		testkit.Eventually(t, name+" patch", func() bool { return lastPatch(t, out.String()).Set["state"] != nil })
	}

	if got := issues.String(); strings.Contains(got, `"rules"`) || strings.Contains(got, `"security"`) {
		t.Errorf("the issues stream got another page's keys: %q", got)
	}

	if got := reviews.String(); strings.Contains(got, `"security"`) {
		t.Errorf("the reviews stream got another page's keys: %q", got)
	}
}

// Each stream holds its routes' keys, their elements and the shared ones, and names its routes; one with no route or an
// unknown one holds every key.
func TestStreamSendsItsOwnRoutes(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		return Dashboard{State: "a", Rules: []RuleRow{{ID: 1}}, Security: Security{OK: 1},
			Areas: []AreaCard{{Area: area.Area{Agent: "guard"}}}}
	}, nil)
	s.SetModules(nil, append(routeSections(), features.BoardSection{Key: areasKey, Routes: []string{"patrol"}}))

	paged := []string{"rules", "security", areasKey, areasKey + "/guard"}

	// The all-keys streams open first, so the later ones narrow a snapshot of every key.
	for _, tc := range []struct {
		query, routes string
		holds         []string
	}{
		{"", `["*"]`, paged},
		{"route=ui-kit", `["*"]`, paged},
		{"route=tasks", `["tasks"]`, nil},
		{"route=patrol", `["patrol"]`, []string{"security", areasKey, areasKey + "/guard"}},
		{"route=reviews&route=issues", `["issues","reviews"]`, []string{"rules"}},
	} {
		out, stop := openStream(t, s, features.EntryLoopback, tc.query)
		t.Cleanup(stop)
		testkit.Eventually(t, tc.query, func() bool { return strings.Contains(out.String(), "event: snapshot") })

		frame := firstFrame(t, out.String())
		if got := string(frame[routesKey]); got != tc.routes {
			t.Errorf("%q: routes %s, want %s", tc.query, got, tc.routes)
		}

		if frame["state"] == nil || frame[tokenKey] == nil {
			t.Errorf("%q: lacks a shared key", tc.query)
		}

		for _, k := range paged {
			if _, ok := frame[k]; ok != slices.Contains(tc.holds, k) {
				t.Errorf("%q: holds %q %v, want %v", tc.query, k, ok, !ok)
			}
		}
	}
}

// A paired phone on serve and on the LAN reads the stream of the route it asks, with journal events, without the
// desktop's page token; a loopback stream keeps the token.
func TestPairedPhoneGetsFullStream(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard {
		return Dashboard{State: "a", Controls: []ControlRow{{}}, Rules: []RuleRow{{ID: 1}}}
	}, nil)
	s.SetModules(nil, []features.BoardSection{
		{Key: "state", Routes: []string{features.AllRoutes}},
		{Key: "rules", Routes: []string{"tasks"}},
	})

	j := &headJournal{}
	s.OnJournal(j)

	go s.hub.run(t.Context())

	desk, stopDesk := openStream(t, s, features.EntryLoopback, "route=tasks")
	defer stopDesk()

	phones := map[remote.TransportName]*syncRecorder{}

	for _, via := range []remote.TransportName{remote.TransportServe, remote.TransportLAN} {
		paired := withTransport(withDevice(t.Context(), &remote.Device{ID: 1}), via)
		out, stop := openStreamCtx(paired, s, features.EntryTailnet, "route=tasks")
		t.Cleanup(stop)

		phones[via] = out
	}

	testkit.Eventually(t, "the first frames", func() bool {
		return strings.Contains(desk.String(), "data: ") && strings.Contains(phones[remote.TransportServe].String(), "data: ") &&
			strings.Contains(phones[remote.TransportLAN].String(), "data: ")
	})

	if _, ok := firstFrame(t, desk.String())[tokenKey]; !ok {
		t.Error("the loopback frame lacks the page token")
	}

	j.emit("item.moved")
	s.Push()

	for via, out := range phones {
		wantFullFrame(t, out.String())

		frame := firstFrame(t, out.String())
		if got := string(frame[routesKey]); got != `["tasks"]` {
			t.Errorf("%s: routes %s, want the asked one", via, got)
		}

		if frame["boot"] == nil || frame[tokenKey] != nil {
			t.Errorf("%s: want boot and no page token", via)
		}

		testkit.Eventually(t, string(via)+" journal event", func() bool { return strings.Contains(out.String(), "event: event") })
	}

	// The desktop's snapshot holds the token, which a phone's patch from it neither sets nor deletes.
	paired := withTransport(withDevice(t.Context(), &remote.Device{ID: 1}), remote.TransportLAN)
	again, stopAgain := openStreamCtx(paired, s, features.EntryTailnet, "route=tasks&have="+snapshotID(t, desk.String()))
	t.Cleanup(stopAgain)

	testkit.Eventually(t, "the phone's patched start", func() bool { return strings.Contains(again.String(), "event: snapshot") })

	if !strings.HasPrefix(again.String(), "event: patch\n") {
		t.Fatalf("the phone's stream did not start with a patch: %q", again.String())
	}

	if p := lastPatch(t, again.String()); p.Set[tokenKey] != nil || slices.Contains(p.Del, tokenKey) {
		t.Errorf("the phone's patch names the page token: %+v", p)
	}
}

// snapshotID is the id of the newest `snapshot` event of a stream's body.
func snapshotID(t *testing.T, body string) string {
	t.Helper()

	const event = "event: snapshot\ndata: "

	_, rest, ok := strings.CutLast(body, event)
	if !ok {
		t.Fatalf("no snapshot event in %q", body)
	}

	id, _, _ := strings.Cut(rest, "\n")

	return id
}

// A stream naming a snapshot, of another route set too, starts with a patch that gives the whole board.
func TestStreamStartsFromNamedSnapshot(t *testing.T) {
	t.Parallel()

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: "a", Rules: []RuleRow{{ID: 1}}} }, nil)
	s.SetModules(nil, routeSections())
	s.OnJournal(&headJournal{})

	go s.hub.run(t.Context())

	// open is a stream on query once it has named a snapshot.
	open := func(query string) (string, func()) {
		out, stop := openStream(t, s, features.EntryLoopback, query)
		testkit.Eventually(t, query, func() bool { return strings.Contains(out.String(), "event: snapshot") })

		return out.String(), stop
	}

	issues, stopIssues := open("route=issues")
	defer stopIssues()

	patched, stopPatched := open("route=reviews&have=" + snapshotID(t, issues))
	defer stopPatched()

	if !strings.HasPrefix(patched, "event: patch\n") || strings.Contains(patched, "id: ") {
		t.Fatalf("want a patch without an SSE id first, got %q", patched)
	}

	whole, stopWhole := open("route=reviews")
	defer stopWhole()

	board := firstFrame(t, issues)
	p := lastPatch(t, patched)
	maps.Copy(board, p.Set)

	for _, k := range p.Del {
		delete(board, k)
	}

	if want := firstFrame(t, whole); !maps.EqualFunc(board, want, sameJSON) {
		t.Errorf("base plus patch = %v, want %v", board, want)
	}

	same, stopSame := open("route=reviews&have=" + snapshotID(t, whole))
	defer stopSame()

	if empty := lastPatch(t, same); !strings.HasPrefix(same, "event: patch\n") || len(empty.Set)+len(empty.Del) != 0 {
		t.Errorf("an unchanged board: %q, want an empty patch and its snapshot", same)
	}

	// Both routes are open, so these two share a build.
	shared, stopShared := open("route=issues")

	name, other := snapshotID(t, shared), snapshotID(t, whole)
	build, _, _ := strings.Cut(name, ":")

	if name == other || !strings.HasPrefix(other, build+":") {
		t.Fatalf("snapshot names %q and %q, want one build named twice", name, other)
	}

	stopShared()

	again, stopAgain := open("route=reviews&have=" + name)
	defer stopAgain()

	board = firstFrame(t, shared)
	p = lastPatch(t, again)
	maps.Copy(board, p.Set)

	for _, k := range p.Del {
		delete(board, k)
	}

	if want := firstFrame(t, whole); !maps.EqualFunc(board, want, sameJSON) {
		t.Errorf("closed stream's base plus patch = %v, want %v", board, want)
	}
}

func TestStreamUnknownSnapshotGetsWholeBoard(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	var k keptSnapshots

	end := func(at time.Time, ids ...string) {
		s := k.stream()
		for _, id := range ids {
			s.add(id, boardKeys{"state": []byte(`"a"`)})
		}

		s.end(at)
	}

	end(now, "boot.1")

	for i := range keptClosed {
		end(now, "boot."+strconv.Itoa(i+2))
	}

	big := k.stream()
	big.add("boot.big", boardKeys{"state": make([]byte, keptBytes+1)})

	for _, tc := range []struct {
		id    string
		after time.Duration
		kept  bool
	}{
		{"boot.3", 0, true},
		{"boot.big", keptAge + time.Second, true},
		{"", 0, false},
		{"other.3", 0, false},
		{"boot.1", 0, false},
		{"boot.3", keptAge + time.Second, false},
	} {
		if _, ok := k.lookup(tc.id, now.Add(tc.after)); ok != tc.kept {
			t.Errorf("%q after %s: kept %v, want %v", tc.id, tc.after, ok, tc.kept)
		}
	}

	big.end(now)

	if _, ok := k.lookup("boot.big", now); ok {
		t.Error("a closed snapshot over the size limit is kept")
	}

	s := seeded(t)
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: "a"} }, nil)

	out, stop := openStream(t, s, features.EntryLoopback, "have=other.1")
	defer stop()

	testkit.Eventually(t, "the frame", func() bool { return strings.Contains(out.String(), "event: snapshot") })

	if !strings.HasPrefix(out.String(), "data: ") {
		t.Errorf("an unknown snapshot: %q, want the whole board", out.String())
	}
}

// A paired phone that accepts gzip reads each frame while the stream is open; every other stream stays plain, and the
// meter counts the phones apart, as sent.
func TestPairedPhoneGzip(t *testing.T) {
	t.Parallel()

	var patched atomic.Bool

	s := seeded(t)
	s.limits.StreamPing = 10 * time.Millisecond
	s.OnDashboard(func(Want) Dashboard { return Dashboard{State: strconv.FormatBool(patched.Load())} }, nil)
	s.SetModules(nil, []features.BoardSection{{Key: "state", Routes: []string{features.AllRoutes}}})

	j := &headJournal{}
	s.OnJournal(j)

	go s.hub.run(t.Context())

	paired := withTransport(withDevice(t.Context(), &remote.Device{ID: 1}), remote.TransportLAN)
	zipped, stopZipped := openStreamCtx(paired, s, features.EntryTailnet, "route=tasks", "br, gzip")
	bare, stopBare := openStreamCtx(paired, s, features.EntryTailnet, "route=tasks")
	refused, stopRefused := openStreamCtx(paired, s, features.EntryTailnet, "route=tasks", "gzip;q=0")
	desk, stopDesk := openStreamCtx(t.Context(), s, features.EntryLoopback, "route=tasks", "gzip")

	// What the client can decode of a stream that has not ended.
	decoded := func() string {
		zr, err := gzip.NewReader(strings.NewReader(zipped.String()))
		if err != nil {
			return ""
		}

		b, _ := io.ReadAll(zr)

		return string(b)
	}

	testkit.Eventually(t, "the board frame", func() bool { return strings.Contains(decoded(), "data: ") })

	patched.Store(true)
	j.emit("item.moved")
	s.Push()

	for _, frame := range []string{"event: patch\ndata: ", "event: event\ndata: ", ": ping\n\n"} {
		testkit.Eventually(t, frame, func() bool { return strings.Contains(decoded(), frame) })
	}

	for _, out := range []*syncRecorder{bare, refused, desk} {
		testkit.Eventually(t, "a plain board frame", func() bool { return strings.HasPrefix(out.String(), "data: ") })
	}

	stopZipped()
	stopBare()
	stopRefused()
	stopDesk()

	if got := zipped.Header().Get("Content-Encoding"); got != "gzip" {
		t.Errorf("Content-Encoding %q, want gzip", got)
	}

	for _, out := range []*syncRecorder{bare, refused, desk} {
		if got := out.Header().Get("Content-Encoding"); got != "" {
			t.Errorf("a plain stream has Content-Encoding %q", got)
		}
	}

	rows := s.StreamRates()
	phone := int64(len(zipped.String()) + len(bare.String()) + len(refused.String()))

	if len(rows) != 2 || rows[0].Phone || rows[0].Bytes != int64(len(desk.String())) || !rows[1].Phone || rows[1].Bytes != phone {
		t.Errorf("rates = %+v, want the Mac's %d bytes, then the phones' %d", rows, len(desk.String()), phone)
	}

	// The zipped first board is some of the phones' bytes: all they sent over the two plain first boards.
	zippedFirst := rows[1].FirstBytes - firstWrite(bare.String()) - firstWrite(refused.String())
	if rows[0].FirstBytes != firstWrite(desk.String()) || zippedFirst <= 0 || zippedFirst >= int64(len(zipped.String())) {
		t.Errorf("first bytes: rates = %+v, zipped %d", rows, zippedFirst)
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
