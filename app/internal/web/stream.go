package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/features"
)

const (
	journalWatch = 200 * time.Millisecond
	// streamGap holds a Push so a burst of changes builds once.
	streamGap  = 200 * time.Millisecond
	eventBatch = 200
	// slowBuild is the build time past which the hub says so.
	slowBuild = 200 * time.Millisecond
	// slowEvery is the least time between two slow-build lines.
	slowEvery    = time.Minute
	sectionRound = 100 * time.Microsecond
	// slowKeyCount is how many of the biggest keys the slow-build line names.
	slowKeyCount = 5
	// maxRoute and maxRoutes cap one stream's route names.
	maxRoute  = 64
	maxRoutes = 8
)

// boardKeys is the board as sent, by top-level key.
type boardKeys map[string]json.RawMessage

// splitKeys splits an encoded board by top-level key.
func splitKeys(b []byte) (boardKeys, error) {
	var keys boardKeys
	if err := jsonv2.Unmarshal(b, &keys, pageJSON); err != nil {
		return nil, fmt.Errorf("split board: %w", err)
	}

	return keys, nil
}

// boardPatch is what a `patch` event carries: the keys that changed and the ones gone.
type boardPatch struct {
	Set boardKeys `json:"set,omitempty"`
	Del []string  `json:"del,omitempty"`
}

// snapshot is one build of the board and the journal head it saw; wire is keys as the stream sends them.
type snapshot struct {
	// id names the snapshot to a later stream: the server's boot and a counter.
	id         string
	keys, wire boardKeys
	head       int64
}

// hub builds the board once per change, whatever process made it; each open page's stream sends its routes' keys of it.
type hub struct {
	s *Server
	// poke wakes the hub for a Push or a move of the in-memory board, which pushed and keeperMoved tell apart.
	poke chan struct{}

	// commands are the page commands by name with their fields, sections the board's keys; SetModules sets both.
	commands map[string]features.Command
	sections []features.BoardSection

	// change is notified when the subscriber count moves.
	change chan struct{}

	meter  streamMeter
	builds buildMeter

	mu    sync.Mutex
	snap  *snapshot
	fresh chan struct{} // closes when snap is replaced
	// published counts the snapshots for their ids; kept are the sent ones.
	published int64
	kept      keptSnapshots

	// buf is the board's encoding, kept across builds; bufMu guards it and the keys split from it.
	bufMu sync.Mutex
	buf   bytes.Buffer

	// failed is the last encode error said, so a board that keeps failing says it once; unclaimed the keys said to have no section.
	failed    string
	unclaimed map[string]bool
	// built is the last value of each Build section that encoded, broken the keys failing now; turns keeps
	// onSectionErr's calls in the order of the changes.
	built        map[string]json.RawMessage
	broken       map[string]bool
	onSectionErr func(key string, err error)
	turns        sync.Mutex
	// subs counts the open streams, routes them by page route; gen counts pauses and route moves, so a build across one is dropped.
	subs   int
	routes map[string]int
	gen    int
	dirty  bool
	// pending are the sections the next build makes, all of them when all is set; scanned is the journal seq whose kinds
	// were read, stamps the last stamp of each section.
	pending map[string]bool
	all     bool
	scanned int64
	stamps  map[string]string
	// pushed, keeperMoved, pushedKeys are what poke woke the hub for; keeperAll: a Keeper move named no topic, else keeperTopics.
	pushed, keeperMoved, keeperAll bool
	pushedKeys                     map[string]bool
	keeperTopics                   map[features.Topic]bool

	now func() time.Time
	say func(format string, args ...any)
	// onSlow runs with each printed slow-build line.
	onSlow func()
	// said is the time of the last slow-build line; slowN, slowWorst, slowSecs and slowKeys are the slow builds since it,
	// their worst time and the sections and biggest keys of that build.
	said      time.Time
	slowN     int
	slowWorst time.Duration
	slowSecs  []Section
	slowKeys  []string
}

func newHub(s *Server) *hub {
	return &hub{s: s, poke: make(chan struct{}, 1), change: make(chan struct{}, 1),
		fresh: make(chan struct{}), all: true, now: time.Now,
		say: func(format string, args ...any) { fmt.Fprintf(s.log, format+"\n", args...) }}
}

// sectionKeys takes each wanted section's key from its Build (its last value when that fails), else from the split
// board; a key no section claims is left out.
func (h *hub) sectionKeys(ctx context.Context, board []byte, want Want) (boardKeys, error) {
	split, err := splitKeys(board)
	if err != nil {
		return nil, err
	}

	keys := make(boardKeys, len(split))
	claimed := map[string]bool{}

	secs := h.s.boardSections()
	for i := range secs {
		sec := &secs[i]
		claimed[sec.Key] = true

		if !want.Has(sec.Key) {
			continue
		}

		if sec.Build == nil {
			if v, ok := split[sec.Key]; ok {
				keys[sec.Key] = v
			}

			continue
		}

		v, err := buildSection(ctx, sec)
		if canceled(ctx, err) {
			return nil, err
		}

		if v = h.sectionBuilt(sec.Key, v, err); v != nil {
			keys[sec.Key] = v
		}
	}

	h.sayUnclaimed(split, claimed)

	return keys, nil
}

// buildSection is the encoded value of a section's Build.
func buildSection(ctx context.Context, sec *features.BoardSection) (json.RawMessage, error) {
	v, err := sec.Build(ctx)
	if err != nil {
		return nil, fmt.Errorf("build board key %s: %w", sec.Key, err)
	}

	return encode(v)
}

// sectionBuilt keeps v, or on err answers with the value kept before; a key that starts or stops failing is told once.
func (h *hub) sectionBuilt(key string, v json.RawMessage, err error) json.RawMessage {
	h.turns.Lock()
	defer h.turns.Unlock()

	h.mu.Lock()

	turned := h.broken[key] != (err != nil)

	if err == nil {
		if h.built == nil {
			h.built = map[string]json.RawMessage{}
		}

		h.built[key] = v
		delete(h.broken, key)
	} else {
		v = h.built[key]

		if h.broken == nil {
			h.broken = map[string]bool{}
		}

		h.broken[key] = true

		if turned {
			fmt.Fprintf(h.s.log, "web: board key %q keeps its last value: %v\n", key, err)
		}
	}

	hook := h.onSectionErr
	h.mu.Unlock()

	// The hook calls Push, which takes mu.
	if turned && hook != nil {
		hook(key, err)
	}

	return v
}

// sayUnclaimed says each split key no section claims, once.
func (h *hub) sayUnclaimed(split boardKeys, claimed map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, k := range slices.Sorted(maps.Keys(split)) {
		if claimed[k] || h.unclaimed[k] {
			continue
		}

		if h.unclaimed == nil {
			h.unclaimed = map[string]bool{}
		}

		h.unclaimed[k] = true

		fmt.Fprintf(h.s.log, "web: board key %q has no section, so the page never gets it\n", k)
	}
}

// boardSections are the server's sections: its own, then the modules'.
func (s *Server) boardSections() []features.BoardSection {
	if s.hub.sections == nil {
		return CoreSections()
	}

	return s.hub.sections
}

// OnSay sets where the hub's slow-build line goes; nil keeps stderr.
func (s *Server) OnSay(say func(format string, args ...any)) {
	if say == nil {
		return
	}

	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	s.hub.say = say
}

// OnSectionErr sets a hook that runs when a section starts failing (its error) and when it builds again (nil).
func (s *Server) OnSectionErr(fn func(key string, err error)) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	s.hub.onSectionErr = fn
}

// OnSlow sets a hook that runs with each slow-build line, after it is printed.
func (s *Server) OnSlow(fn func()) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	s.hub.onSlow = fn
}

// Section is the time one part of a board build took.
type Section struct {
	Name string
	Took time.Duration
}

// Lap appends the time since start to secs as section name.
func Lap(secs *[]Section, name string, start time.Time) {
	*secs = append(*secs, Section{Name: name, Took: time.Since(start)})
}

// streamRoutes is the page routes a stream reads; none named means every key.
func streamRoutes(r *http.Request) []string {
	var routes []string

	for _, route := range r.URL.Query()["route"] {
		if route != "" && len(route) <= maxRoute && len(routes) < maxRoutes && !slices.Contains(routes, route) {
			routes = append(routes, route)
		}
	}

	return routesOrAll(routes)
}

func routesOrAll(routes []string) []string {
	if len(routes) == 0 {
		return []string{features.AllRoutes}
	}

	return routes
}

// subscribe counts one more open stream on routes; a route new to the union drops the snapshot.
func (h *hub) subscribe(routes []string) {
	h.mu.Lock()

	h.subs++

	if h.routes == nil {
		h.routes = map[string]int{}
	}

	for _, route := range routesOrAll(routes) {
		h.routes[route]++

		if h.routes[route] == 1 {
			h.moved()
		}
	}

	h.mu.Unlock()

	h.notify()
}

// unsubscribe counts one stream less; a route none holds drops the snapshot, and with no stream left the hub pauses.
func (h *hub) unsubscribe(routes []string) {
	h.mu.Lock()

	h.subs--

	for _, route := range routesOrAll(routes) {
		h.routes[route]--

		if h.routes[route] <= 0 {
			delete(h.routes, route)
			h.moved()
		}
	}

	if h.subs <= 0 {
		h.subs = 0
		h.moved()
	}

	h.mu.Unlock()

	h.notify()
}

// moved drops the snapshot and any build in flight, and has the next build make every section; mu is held.
func (h *hub) moved() {
	h.snap = nil
	h.gen++
	h.dirty = true
	h.all = true
}

// wanted is the Want of the open routes and those routes, sorted; no stream, AllRoutes or a route no section names wants every key.
func (h *hub) wanted() (want Want, routes []string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.wantedLocked()
}

func (h *hub) wantedLocked() (want Want, routes []string) {
	open := slices.Sorted(maps.Keys(h.routes))
	sections := h.s.boardSections()

	if !allNamed(sections, open) {
		return nil, []string{features.AllRoutes}
	}

	keys := make(map[string]bool, len(sections))

	for i := range sections {
		sec := &sections[i]
		keys[sec.Key] = keys[sec.Key] || slices.Contains(sec.Routes, features.AllRoutes) ||
			slices.ContainsFunc(sec.Routes, func(route string) bool { return h.routes[route] > 0 })
	}

	return func(key string) bool {
		v, ok := keys[key]

		return !ok || v
	}, open
}

// allNamed says some stream is open and a section names each open route.
func allNamed(sections []features.BoardSection, open []string) bool {
	named := map[string]bool{}

	for i := range sections {
		for _, route := range sections[i].Routes {
			named[route] = true
		}
	}

	return len(open) > 0 && !slices.ContainsFunc(open, func(route string) bool { return route == features.AllRoutes || !named[route] })
}

func (h *hub) notify() {
	select {
	case h.change <- struct{}{}:
	default:
	}
}

func (h *hub) subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.subs
}

// Push has every wanted section rebuilt now.
func (s *Server) Push() {
	if s.hub != nil {
		s.hub.signal(true)
	}
}

// PushSections has the sections under keys rebuilt now; no key is a full Push.
func (s *Server) PushSections(keys ...string) {
	if s.hub != nil {
		s.hub.signal(len(keys) == 0, keys...)
	}
}

// KeeperMoved has the sections the in-memory board moves rebuilt now; with topics, only those reading one of them.
func (s *Server) KeeperMoved(topics ...features.Topic) {
	if s.hub != nil {
		s.hub.signalKeeper(topics)
	}
}

// signal notes a Push (all) or a Push of keys and wakes the hub.
func (h *hub) signal(all bool, keys ...string) {
	h.mu.Lock()

	if all {
		h.pushed = true
	} else {
		if h.pushedKeys == nil {
			h.pushedKeys = map[string]bool{}
		}

		for _, k := range keys {
			h.pushedKeys[k] = true
		}
	}

	h.mu.Unlock()
	h.wake()
}

// signalKeeper notes a Keeper move of topics (none: every Keeper section) and wakes the hub.
func (h *hub) signalKeeper(topics []features.Topic) {
	h.mu.Lock()

	h.keeperMoved = true

	if len(topics) == 0 {
		h.keeperAll = true
	}

	if h.keeperTopics == nil {
		h.keeperTopics = map[features.Topic]bool{}
	}

	for _, t := range topics {
		h.keeperTopics[t] = true
	}

	h.mu.Unlock()
	h.wake()
}

func (h *hub) wake() {
	select {
	case h.poke <- struct{}{}:
	default:
	}
}

// markPushed has the next build make what the wake-ups moved: every section for a Push, else the Keeper's and the pushed keys'.
func (h *hub) markPushed() {
	h.mu.Lock()
	all, keeper, keys := h.pushed, h.keeperMoved, h.pushedKeys

	var topics []features.Topic

	if !h.keeperAll {
		topics = slices.Collect(maps.Keys(h.keeperTopics))
	}

	h.pushed, h.keeperMoved, h.keeperAll, h.pushedKeys, h.keeperTopics = false, false, false, nil, nil
	h.mu.Unlock()

	if all {
		h.markAll()

		return
	}

	if keeper {
		h.markWhere(func(s *features.BoardSection) bool { return s.MovedByTopics(topics) })
	}

	if len(keys) > 0 {
		h.mu.Lock()
		h.mark(slices.Collect(maps.Keys(keys))...)
		h.mu.Unlock()
	}
}

// run rebuilds the sections a Push, a journal event or a stamp moved while a stream is open, until ctx ends.
func (h *hub) run(ctx context.Context) {
	for h.idle(ctx) {
		if !h.serve(ctx) {
			return
		}
	}
}

// idle blocks until a stream is open, dropping the Pushes meanwhile; false once ctx ends.
func (h *hub) idle(ctx context.Context) bool {
	for h.subscribers() == 0 {
		select {
		case <-ctx.Done():
			return false
		case <-h.poke:
			h.mu.Lock()
			h.pushed, h.keeperMoved, h.keeperAll, h.pushedKeys, h.keeperTopics = false, false, false, nil, nil
			h.mu.Unlock()
		case <-h.change:
		}
	}

	return true
}

// serve builds until the last stream leaves (true) or ctx ends (false).
func (h *hub) serve(ctx context.Context) bool {
	watch, stamp := time.NewTicker(journalWatch), time.NewTicker(h.s.limits.StampEvery)
	defer watch.Stop()
	defer stamp.Stop()

	for h.subscribers() > 0 {
		h.build(ctx, h.take())

		if !h.wait(ctx, watch.C, stamp.C) {
			return false
		}
	}

	return ctx.Err() == nil
}

// take empties the pending sections; nil says every wanted section.
func (h *hub) take() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	pending := h.pending
	h.pending = nil

	if h.all || h.snap == nil {
		h.all = false

		return nil
	}

	if pending == nil {
		pending = map[string]bool{}
	}

	return pending
}

func (h *hub) markAll() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.all = true
}

// mark has the next build make the sections with these keys; mu is held.
func (h *hub) mark(keys ...string) {
	if h.pending == nil {
		h.pending = map[string]bool{}
	}

	for _, k := range keys {
		h.pending[k] = true
	}
}

// markWhere has the next build make each section moved says true of.
func (h *hub) markWhere(moved func(*features.BoardSection) bool) {
	sections := h.s.boardSections()

	h.mu.Lock()
	defer h.mu.Unlock()

	for i := range sections {
		if moved(&sections[i]) {
			h.mark(sections[i].Key)
		}
	}
}

// wait blocks until a section may have changed or the last stream left; false once ctx ends.
func (h *hub) wait(ctx context.Context, watch, stamp <-chan time.Time) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-h.change:
			if h.routesChanged() {
				return true
			}
		case <-h.poke:
			h.markPushed()

			return gap(ctx)
		case <-watch:
			if h.journalMoved(ctx) {
				return true
			}
		case <-stamp:
			if h.stampsMoved(ctx) {
				return true
			}
		}
	}
}

// journalMoved marks the sections the kinds of the new events move; true when the head moved, which the pages follow.
func (h *hub) journalMoved(ctx context.Context) bool {
	head := h.head(ctx)

	h.mu.Lock()
	from := h.scanned
	h.mu.Unlock()

	switch {
	case head == 0 || head == from:
		return false
	case head < from:
		h.markAll()
	default:
		kinds, ok := h.kindsSince(ctx, from, head)
		if !ok {
			h.markAll()
		}

		h.markWhere(func(s *features.BoardSection) bool { return slices.ContainsFunc(kinds, s.MovedBy) })
	}

	h.mu.Lock()
	h.scanned = head
	h.mu.Unlock()

	return true
}

// kindsSince lists the distinct kinds of the journal events after seq up to head; false when the journal cannot say.
func (h *hub) kindsSince(ctx context.Context, seq, head int64) ([]string, bool) {
	j := h.s.reads()
	if j == nil {
		return nil, false
	}

	seen := map[string]bool{}

	for seq < head {
		events, err := j.After(ctx, seq, eventBatch)
		if err != nil {
			return nil, false
		}

		if len(events) == 0 {
			break
		}

		for i := range events {
			seen[events[i].Kind] = true
			seq = events[i].Seq
		}
	}

	return slices.Sorted(maps.Keys(seen)), true
}

// stampsMoved marks each wanted section whose stamp differs from the last one kept.
func (h *hub) stampsMoved(ctx context.Context) bool {
	want, _ := h.wanted()
	moved := false

	secs := h.s.boardSections()
	for i := range secs {
		sec := &secs[i]
		if sec.Stamp == nil || !want.Has(sec.Key) {
			continue
		}

		v, err := sec.Stamp(ctx)
		if err != nil {
			continue
		}

		h.mu.Lock()

		if old, ok := h.stamps[sec.Key]; !ok || old != v {
			h.mark(sec.Key)

			moved = true
		}

		h.mu.Unlock()
	}

	return moved
}

// routesChanged says the last stream left or the open routes changed since the last build began.
func (h *hub) routesChanged() bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.subs == 0 || h.dirty
}

// gap holds a Push for streamGap; false once ctx ends.
func gap(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(streamGap):
		return true
	}
}

// head is the journal's newest seq, 0 without a journal.
func (h *hub) head(ctx context.Context) int64 {
	j := h.s.reads()
	if j == nil {
		return 0
	}

	seq, err := j.Last(ctx)
	if err != nil {
		return 0
	}

	return seq
}

// coreKey says the server fills the key in itself.
func coreKey(key string) bool {
	return slices.ContainsFunc(CoreSections(), func(c features.BoardSection) bool { return c.Key == key })
}

// made are the wanted keys a build of pending makes, the core's among them; nil pending makes every wanted key.
func made(sections []features.BoardSection, want Want, pending map[string]bool) map[string]bool {
	out := map[string]bool{}

	for i := range sections {
		if key := sections[i].Key; want.Has(key) && (pending == nil || pending[key] || coreKey(key)) {
			out[key] = true
		}
	}

	return out
}

// narrowed is the Want of a build that makes only the keys in made; a key no section claims keeps what want says.
func narrowed(sections []features.BoardSection, want Want, made, pending map[string]bool) Want {
	if pending == nil {
		return want
	}

	claimed := map[string]bool{}
	for i := range sections {
		claimed[sections[i].Key] = true
	}

	return func(key string) bool {
		if claimed[key] {
			return made[key]
		}

		return want.Has(key)
	}
}

// readStamps reads the stamp of each section in made that has one.
func readStamps(ctx context.Context, sections []features.BoardSection, made map[string]bool) map[string]string {
	out := map[string]string{}

	for i := range sections {
		if sec := &sections[i]; sec.Stamp != nil && made[sec.Key] {
			if v, err := sec.Stamp(ctx); err == nil {
				out[sec.Key] = v
			}
		}
	}

	return out
}

// onlyCore says every key in made is the core's, so the dashboard need not be built.
func onlyCore(made map[string]bool) bool {
	for key := range made {
		if !coreKey(key) {
			return false
		}
	}

	return true
}

// build makes the pending sections (nil: every wanted one) and publishes a snapshot when a key or the journal head moved.
func (h *hub) build(ctx context.Context, pending map[string]bool) {
	h.mu.Lock()
	gen := h.gen
	h.dirty = false

	if pending == nil {
		h.all, h.pending = false, nil
	}

	want, routes := h.wantedLocked()
	h.mu.Unlock()

	sections := h.s.boardSections()
	keysMade := made(sections, want, pending)
	narrow := narrowed(sections, want, keysMade, pending)

	head := h.head(ctx)
	stamps := readStamps(ctx, sections, keysMade)
	start := h.now()

	d, ok := h.render(ctx, narrow, routes, pending != nil && onlyCore(keysMade))
	if !ok {
		return
	}

	dropUnwanted(&d, sections, narrow)

	var keys boardKeys

	h.bufMu.Lock()

	t0 := h.now()
	h.buf.Reset()
	err := encodeTo(&h.buf, d)
	d.Sections = append(d.Sections, Section{Name: "encode", Took: h.now().Sub(t0)})

	t0 = h.now()

	if err == nil {
		keys, err = h.sectionKeys(ctx, h.buf.Bytes(), narrow)
	}

	h.bufMu.Unlock()

	d.Sections = append(d.Sections, Section{Name: "unmarshal", Took: h.now().Sub(t0)})

	took := h.now().Sub(start)
	h.builds.add(took, h.now(), d.Sections)

	if took > slowBuild {
		h.slow(took, d.Sections, keys)
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if gen != h.gen {
		return
	}

	if err != nil {
		h.failBuild(ctx, err, pending)

		return
	}

	h.failed = ""

	if pending != nil && h.snap == nil {
		h.all = true

		return
	}

	h.publish(&snapshot{keys: h.merged(keys, keysMade, pending), head: head}, stamps, pending == nil)

	// No wake: a failed section waits for the next update.
	for k := range h.broken {
		if keysMade[k] {
			h.mark(k)
		}
	}
}

// render is the dashboard for a build; a build of core keys alone skips the dashboard's own build.
func (h *hub) render(ctx context.Context, want Want, routes []string, core bool) (Dashboard, bool) {
	if core && h.s.dashboard != nil {
		var d Dashboard

		h.s.fill(ctx, &d, routes)

		return d, true
	}

	return h.s.view(ctx, want, routes)
}

// failBuild says a board that is not sent once and has the build's sections made again; mu is held.
func (h *hub) failBuild(ctx context.Context, err error, pending map[string]bool) {
	if canceled(ctx, err) {
		h.restore(pending)

		return
	}

	if msg := err.Error(); msg != h.failed {
		h.failed = msg
		fmt.Fprintln(h.s.log, "web: the board is not sent:", msg)
	}

	h.restore(pending)
}

// restore has the sections of a failed build made again; mu is held.
func (h *hub) restore(pending map[string]bool) {
	if pending == nil {
		h.all = true

		return
	}

	h.mark(slices.Collect(maps.Keys(pending))...)
}

// merged is a partial build's keys laid over the last snapshot's; mu is held.
func (h *hub) merged(keys boardKeys, keysMade, pending map[string]bool) boardKeys {
	if pending == nil || h.snap == nil {
		return keys
	}

	out := maps.Clone(h.snap.keys)

	for k := range keysMade {
		if v, ok := keys[k]; ok {
			out[k] = v
		} else {
			delete(out, k)
		}
	}

	return out
}

// publish keeps the stamps a build read and replaces the snapshot unless it holds the same keys and head; mu is held.
func (h *hub) publish(next *snapshot, stamps map[string]string, full bool) {
	if h.stamps == nil {
		h.stamps = map[string]string{}
	}

	maps.Copy(h.stamps, stamps)

	if full {
		h.scanned = next.head
	}

	if h.snap != nil && h.snap.head == next.head && maps.EqualFunc(h.snap.keys, next.keys, sameJSON) {
		return
	}

	wire, err := wireKeys(next.keys, h.snap)
	if err != nil {
		if msg := err.Error(); msg != h.failed {
			h.failed = msg
			fmt.Fprintln(h.s.log, "web: the board is not sent:", msg)
		}

		return
	}

	next.wire = wire
	h.published++
	next.id = h.s.cmdBoot + "." + strconv.FormatInt(h.published, 10)
	h.snap = next
	close(h.fresh)
	h.fresh = make(chan struct{})
}

// slow counts a build over slowBuild and says so at most once per slowEvery.
// The OnSlow hook runs after the line, outside the lock.
func (h *hub) slow(took time.Duration, secs []Section, keys boardKeys) {
	if hook := h.saySlow(took, secs, keys); hook != nil {
		hook()
	}
}

// saySlow is slow under the lock; it returns the OnSlow hook when it printed the line.
func (h *hub) saySlow(took time.Duration, secs []Section, keys boardKeys) func() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.slowN++

	if took > h.slowWorst {
		h.slowWorst, h.slowSecs, h.slowKeys = took, slices.Clone(secs), biggestKeys(keys, slowKeyCount)
	}

	if now := h.now(); !h.said.IsZero() && now.Sub(h.said) < slowEvery {
		return nil
	}

	parts := make([]string, 0, len(h.slowSecs))
	for _, s := range h.slowSecs {
		parts = append(parts, s.Name+" "+s.Took.Round(sectionRound).String())
	}

	line := fmt.Sprintf(SlowLinePrefix+"%d, worst %s: %s",
		h.slowN, h.slowWorst.Round(time.Millisecond), strings.Join(parts, ", "))
	if len(h.slowKeys) > 0 {
		line += "; keys " + strings.Join(h.slowKeys, ", ")
	}

	h.say("%s", line)

	h.said, h.slowN, h.slowWorst, h.slowSecs, h.slowKeys = h.now(), 0, 0, nil, nil

	return h.onSlow
}

// SlowLinePrefix starts the msg of the slow-build line.
const SlowLinePrefix = "web: slow board builds since the last line: "

var waitCount = regexp.MustCompile(` \(\d+ waits[^()]*\)$`)

// ParseSlowLine reads the sections of a slow-build line, summing a repeated name.
// It is false when msg is no such line or any part of its section list does not parse.
func ParseSlowLine(msg string) (map[string]time.Duration, bool) {
	rest, ok := strings.CutPrefix(msg, SlowLinePrefix)
	if !ok {
		return nil, false
	}

	_, list, ok := strings.Cut(rest, ": ")
	if !ok {
		return nil, false
	}

	list, _, _ = strings.Cut(list, "; keys ")
	out := map[string]time.Duration{}

	if list == "" {
		return out, true
	}

	for _, part := range splitSections(list) {
		name, value, ok := strings.CutLast(part, " ")
		if !ok {
			return nil, false
		}

		took, err := time.ParseDuration(value)
		name = waitCount.ReplaceAllString(name, "")

		if err != nil || name == "" {
			return nil, false
		}

		out[name] += took
	}

	return out, true
}

// splitSections splits on ", " outside parentheses: a section name may hold a comma inside them.
func splitSections(list string) []string {
	var parts []string

	depth, start := 0, 0

	for i := range len(list) {
		switch list[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 && strings.HasPrefix(list[i:], ", ") {
				parts = append(parts, list[start:i])
				start = i + len(", ")
			}
		}
	}

	return append(parts, strings.TrimPrefix(list[start:], " "))
}

// biggestKeys lists key=bytes of the n biggest keys, biggest first, equal sizes by key name.
func biggestKeys(keys boardKeys, n int) []string {
	names := slices.SortedFunc(maps.Keys(keys), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(keys[b]), len(keys[a])), cmp.Compare(a, b))
	})

	out := make([]string, 0, min(n, len(names)))
	for _, k := range names[:min(n, len(names))] {
		out = append(out, k+"="+strconv.Itoa(len(keys[k])))
	}

	return out
}

// current is the latest snapshot and a channel that closes when a newer one replaces it; the first stream after a
// pause builds it.
func (h *hub) current(ctx context.Context) (snap *snapshot, fresh <-chan struct{}) {
	h.mu.Lock()
	snap = h.snap
	h.mu.Unlock()

	if snap == nil {
		h.build(context.WithoutCancel(ctx), nil)
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	return h.snap, h.fresh
}

// stream sends the board each time it changes, then the journal events the page has not seen, as server-sent events.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")

	zip := pairedPhone(r.Context()) && acceptsGzip(r)
	if zip {
		w.Header().Set("Content-Encoding", "gzip")
	}

	s.streamTo(r.Context(), w, fl, s.journalStart(r), streamRoutes(r), r.URL.Query().Get("have"), zip)
}

func acceptsGzip(r *http.Request) bool {
	for _, v := range r.Header.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(v, ",") {
			name, param, _ := strings.Cut(part, ";")
			if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
				continue
			}

			q, ok := strings.CutPrefix(strings.TrimSpace(param), "q=")
			if !ok {
				return true
			}

			weight, err := strconv.ParseFloat(q, 64)

			return err != nil || weight > 0
		}
	}

	return false
}

// journalStart is the seq the stream's events follow: the one a reconnect names (Last-Event-ID, else `after`), else the
// newest, so a fresh page replays nothing.
func (s *Server) journalStart(r *http.Request) int64 {
	for _, v := range []string{r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")} {
		if seq, err := strconv.ParseInt(v, 10, 64); err == nil && seq >= 0 {
			return seq
		}
	}

	return s.hub.head(r.Context())
}

// streamTo starts with a patch from the snapshot have names while it is kept, else with the whole board.
func (s *Server) streamTo(ctx context.Context, w http.ResponseWriter, fl http.Flusher, seq int64, routes []string,
	have string, zip bool,
) {
	s.hub.subscribe(routes)
	defer s.hub.unsubscribe(routes)

	phone := pairedPhone(ctx)

	s.hub.meter.open(routes, phone, s.hub.now())
	defer func() { s.hub.meter.close(routes, phone, s.hub.now()) }()

	metered := &meteredWriter{ResponseWriter: w, meter: &s.hub.meter, routes: routes, phone: phone, now: s.hub.now}

	var out http.ResponseWriter = metered

	if zip {
		zs := newGzipStream(out, fl)
		// The client may be gone, so the trailer's error says nothing.
		defer func() { _ = zs.zw.Close() }()

		out, fl = zs, zs
	}

	ping := time.NewTicker(s.limits.StreamPing)
	defer ping.Stop()

	var last boardKeys

	view, own := s.streamView(ctx), s.routeView(routes)
	if base, ok := s.hub.kept.lookup(have, s.hub.now()); ok {
		last = view(base)
	}

	kept := s.hub.kept.stream()
	defer func() { kept.end(s.hub.now()) }()

	first := true

	for {
		snap, fresh := s.hub.current(ctx)

		if snap != nil {
			narrow := own.narrow(snap.wire)
			wire := view(narrow)
			// Kept before the write, so the page cannot name it sooner.
			name := func() string {
				id := own.name(snap.id)
				kept.add(id, narrow)

				return id
			}

			if !metered.sendBoard(out, fl, last, wire, first, name) {
				return
			}

			last, first = wire, false

			var sent bool
			if seq, sent = s.sendEvents(ctx, out, fl, seq, snap.head); !sent {
				return
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-ping.C:
			if !sendPing(out, fl) {
				return
			}
		case <-fresh:
		}
	}
}

// sendBoard sends the board, or a `patch` since last (empty only when first), with a `snapshot` event of name's id in
// the same write. set is the patch's keys, wrote says a frame went out, ok is false when the client is gone.
func sendBoard(w http.ResponseWriter, fl http.Flusher, last, cur boardKeys, first bool,
	name func() string,
) (set boardKeys, wrote, ok bool) {
	var frame []byte

	if last == nil {
		b, err := encode(cur)
		if err != nil {
			return nil, false, true
		}

		frame = append([]byte("data: "), b...)
	} else {
		p := diffKeys(last, cur)
		if !first && len(p.Set)+len(p.Del) == 0 {
			return nil, false, true
		}

		b, err := encode(p)
		if err != nil {
			return nil, false, true
		}

		frame = append([]byte("event: patch\ndata: "), b...)
		set = p.Set
	}

	// No SSE id: those are journal seqs.
	frame = append(frame, "\n\nevent: snapshot\ndata: "+name()+"\n\n"...)
	if _, err := w.Write(frame); err != nil {
		return nil, false, false
	}

	fl.Flush()

	return set, true, true
}

func sameJSON(a, b json.RawMessage) bool { return bytes.Equal(a, b) }

func diffKeys(last, cur boardKeys) boardPatch {
	var p boardPatch

	for k, v := range cur {
		if !bytes.Equal(last[k], v) {
			if p.Set == nil {
				p.Set = boardKeys{}
			}

			p.Set[k] = v
		}
	}

	for k := range last {
		if _, ok := cur[k]; !ok {
			p.Del = append(p.Del, k)
		}
	}

	slices.Sort(p.Del)

	return p
}

// sendEvents sends the journal after seq, up to head at least, as `event` frames whose id is their seq; false when the
// client is gone.
func (s *Server) sendEvents(ctx context.Context, w http.ResponseWriter, fl http.Flusher, seq, head int64) (int64, bool) {
	j := s.reads()

	for j != nil && seq < head {
		events, err := j.After(ctx, seq, eventBatch)
		if err != nil || len(events) == 0 {
			return seq, true
		}

		var buf bytes.Buffer

		for k := range events {
			b, merr := encode(&events[k])
			if merr == nil {
				fmt.Fprintf(&buf, "id: %d\nevent: event\ndata: %s\n\n", events[k].Seq, b)
			}

			seq = events[k].Seq
		}

		if _, err = w.Write(buf.Bytes()); err != nil {
			return seq, false
		}

		fl.Flush()
	}

	return seq, true
}

func sendPing(w http.ResponseWriter, fl http.Flusher) bool {
	if _, err := w.Write([]byte(": ping\n\n")); err != nil {
		return false
	}

	fl.Flush()

	return true
}
