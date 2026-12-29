package patrol

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/roles"
	"patrol/internal/store"
	"patrol/internal/supervise"
	"patrol/internal/web"
)

const (
	// ChecksTimeout bounds one pass over the checks; a check's timeout times its attempts must stay under it.
	ChecksTimeout = 10 * time.Second
	// checksIdle is the longest watchChecks sleeps, which also paces the usage feed.
	checksIdle = time.Minute

	// failChecksPass and failChecksApply are the problem keys of a failed checks pass and of a failed feature derivation.
	failChecksPass  = "checks-pass"
	failChecksApply = "checks-apply"
)

// beginChecks holds the features of unanswered checks, runs the modules' Switched hooks and starts watchChecks among
// the loops.
func (p *Patrol) beginChecks(ctx context.Context) {
	p.startChecks(ctx)
	p.switchModules(ctx, func(module string, err error) { p.board.Failf(ctx, module, "%v", err) })
	p.loops.Go("watch checks", supervise.Loop, func() { p.watchChecks(ctx) })
}

// watchChecks runs a pass over the due checks at once, then whenever the soonest check is due, a jobs hold ends,
// checksIdle passes or ForceChecks wakes it, until ctx ends.
func (p *Patrol) watchChecks(ctx context.Context) {
	for {
		p.checksPass(ctx, func(c context.Context) error { return p.runChecks(c, time.Now(), p.forceChecks.Swap(false)) })

		wait := checksIdle
		if next := p.reg.Next(time.Now()); next > 0 {
			wait = min(wait, next)
		}

		t := time.NewTimer(wait)

		select {
		case <-ctx.Done():
			t.Stop()

			return
		case <-p.checksWake:
			t.Stop()
		case <-t.C:
		}
	}
}

// checksPass runs pass under ChecksTimeout; its error, unless patrol's stop cut it, and a panic land on the board as
// problems, so the loop goes on.
func (p *Patrol) checksPass(ctx context.Context, pass func(context.Context) error) {
	p.guard(ctx, failChecksPass, func() {
		pctx, cancel := context.WithTimeout(ctx, ChecksTimeout)
		defer cancel()

		if err := pass(pctx); err != nil && !stopCut(ctx, err) {
			p.board.Failf(ctx, failChecksPass, "checks pass: %v", err)
		}
	})
}

// failApply puts a failed feature derivation on the board, unless ctx was cancelled.
func (p *Patrol) failApply(ctx context.Context, err error) {
	if err != nil && !cancelled(ctx) {
		p.board.Failf(ctx, failChecksApply, "checks apply: %v", err)
	}
}

// cancelled says ctx was cancelled; an expired deadline is not.
func cancelled(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// runChecks runs the registry, feeds the usage checks, ends the holds that are up and derives the features from the
// checks' states; a failed derivation goes to failApply.
func (p *Patrol) runChecks(ctx context.Context, now time.Time, force bool) error {
	p.syncRest(ctx)

	_, err := p.reg.Run(ctx, now, force)

	p.reg.Tick(now)

	err = errors.Join(err, p.feedUsage(ctx, now))
	p.failApply(ctx, p.applyChecks(ctx, now))

	return err
}

// freshenChecks reruns the stale checks the feature depends on and, when any ran, derives the features again.
func (p *Patrol) freshenChecks(ctx context.Context, feature string) {
	names := featureChecks(p.cfg.Features, feature)
	if len(names) == 0 {
		return
	}

	cctx, cancel := context.WithTimeout(ctx, ChecksTimeout)
	defer cancel()

	now := time.Now()

	if ran, _ := p.reg.RunStale(cctx, now, names); ran {
		p.reg.Tick(now)
		p.failApply(ctx, p.applyChecks(ctx, now))
	}
}

// featureChecks are the live and ready checks of the feature and of every feature it needs.
func featureChecks(fs map[string]Feature, name string) []string {
	var out []string

	seen := map[string]bool{}

	var walk func(string)

	walk = func(n string) {
		if seen[n] {
			return
		}

		seen[n] = true
		f := fs[n]
		out = append(append(out, f.Live...), f.Ready...)

		for _, need := range f.Needs {
			walk(need)
		}
	}

	walk(name)

	return uniq(out)
}

// syncRest rests the checks of the sleeping features and returns the features asleep.
func (p *Patrol) syncRest(ctx context.Context) map[string]time.Time {
	asleep := p.asleep(ctx)
	rest := maps.Clone(asleep)

	for name, at := range features.UserOff(ctx, p.db) {
		if old, ok := rest[name]; !ok || at.Before(old) {
			if rest == nil {
				rest = map[string]time.Time{}
			}

			rest[name] = at
		}
	}

	p.reg.Rest(restingChecks(p.cfg.Features, rest))

	return asleep
}

// featureState is a feature's state; Asleep is a power holding it down on purpose: live, not ready, held by no check.
type featureState struct {
	Live, Ready, Asleep bool
	// Hand: the user may start work by hand; ready, or live with only a usage threshold holding it.
	Hand bool
	// Pending: the holding check has not answered yet; the state is journaled and said only once it has.
	Pending bool
	// Holder is the check holding the feature back, or the why of an off local feature; empty while it is ready or asleep.
	Holder string
	// OffBy is the feature whose switch is off when this one is off by it, itself or through a need.
	OffBy string
	// New: the feature OffBy is new and waits for the user to turn it on.
	New bool
}

// asleepClosure is the features asleep with the time they fell asleep: those in asleep and, through needs, those that
// need one, each since the earliest of its chain.
func asleepClosure(fs map[string]Feature, asleep map[string]time.Time) map[string]time.Time {
	out := map[string]time.Time{}

	for name := range fs {
		if at, ok := sleptSince(fs, asleep, name, map[string]bool{}); ok {
			out[name] = at
		}
	}

	return out
}

func sleptSince(fs map[string]Feature, asleep map[string]time.Time, name string, path map[string]bool) (time.Time, bool) {
	if path[name] {
		return time.Time{}, false
	}

	path[name] = true
	defer delete(path, name)

	at, ok := asleep[name]

	for _, need := range fs[name].Needs {
		if t, nok := sleptSince(fs, asleep, need, path); nok && (!ok || t.Before(at)) {
			at, ok = t, true
		}
	}

	return at, ok
}

// restingChecks are the checks every feature naming them in live or ready is asleep for, each since the earliest sleep.
// A check no feature names, or one an awake feature names, keeps running.
func restingChecks(fs map[string]Feature, asleep map[string]time.Time) map[string]time.Time {
	closed := asleepClosure(fs, asleep)
	awake, since := map[string]bool{}, map[string]time.Time{}

	for name := range fs {
		at, slept := closed[name]

		for _, c := range slices.Concat(fs[name].Live, fs[name].Ready) {
			if !slept {
				awake[c] = true

				continue
			}

			if old, ok := since[c]; !ok || at.Before(old) {
				since[c] = at
			}
		}
	}

	for c := range awake {
		delete(since, c)
	}

	return since
}

// featureStates derives each feature's state from the checks; off holds one by its why, unready makes one not ready.
func featureStates(
	fs map[string]Feature, sts []checks.Status, asleep map[string]time.Time, off, unready map[string]string,
) map[string]featureState {
	held, unanswered := map[string]bool{}, map[string]bool{}

	for i := range sts {
		held[sts[i].Name] = holds(&sts[i])
		unanswered[sts[i].Name] = held[sts[i].Name] && sts[i].State == checks.Unknown
	}

	closed := asleepClosure(fs, asleep)
	e := &featureEval{fs: fs, held: held, asleep: closed, off: off, unready: unready, done: map[string]featureState{}}
	byHand := &featureEval{
		fs: fs, held: handHeld(fs, sts, held), asleep: closed, off: off, unready: unready, done: map[string]featureState{},
	}
	out := make(map[string]featureState, len(fs))

	for name := range fs {
		s := e.eval(name)
		s.Hand = byHand.eval(name).Ready
		s.Pending = unanswered[s.Holder]
		out[name] = s
	}

	return out
}

// handHeld is held without the usage checks a feature lists as ready checks: a threshold stops the automatic start only.
func handHeld(fs map[string]Feature, sts []checks.Status, held map[string]bool) map[string]bool {
	out := maps.Clone(held)

	for i := range sts {
		if sts[i].Type != checks.TypeUsage {
			continue
		}

		for name := range fs {
			if slices.Contains(fs[name].Ready, sts[i].Name) {
				out[sts[i].Name] = false
			}
		}
	}

	return out
}

// holds says the check keeps a feature down: down (a jobs, job or usage check) or not up (any other).
func holds(st *checks.Status) bool {
	switch st.Type {
	case checks.TypeUsage, checks.TypeJobs, checks.TypeJob:
		return st.State == checks.Down
	}

	return st.State != checks.Up
}

type featureEval struct {
	fs      map[string]Feature
	held    map[string]bool
	asleep  map[string]time.Time
	off     map[string]string
	unready map[string]string
	done    map[string]featureState
}

// eval is the state of a feature: live while its needs are live and its live checks up, ready while it is live, its needs
// are ready and its ready checks up. A cycle in needs, which validation refuses, counts as down.
func (e *featureEval) eval(name string) featureState {
	if s, ok := e.done[name]; ok {
		return s
	}

	if why, ok := e.off[name]; ok {
		e.done[name] = featureState{Holder: why}

		return e.done[name]
	}

	if _, ok := e.asleep[name]; ok {
		e.done[name] = featureState{Live: true, Asleep: true}

		return e.done[name]
	}

	e.done[name] = featureState{Holder: name}

	f := e.fs[name]

	s := e.liveOf(&f)
	if s.Live {
		s = e.readyOf(&f)
	}

	if why, ok := e.unready[name]; ok && s.Ready {
		s = featureState{Live: true, Holder: why}
	}

	e.done[name] = s

	return s
}

const unknownNeedHolder = "config: unknown need "

// unknownNeeds is the names of the needs the states say no feature declares.
func unknownNeeds(states map[string]featureState) map[string]bool {
	out := map[string]bool{}

	for _, s := range states {
		if need, ok := strings.CutPrefix(s.Holder, unknownNeedHolder); ok {
			out[need] = true
		}
	}

	return out
}

const needKeyPrefix = "feature-need:"

// reportUnknownNeeds lists each unknown need in Problems and drops those no longer in the config.
func (p *Patrol) reportUnknownNeeds(ctx context.Context, states map[string]featureState) {
	unknown := unknownNeeds(states)

	for need := range unknown {
		p.board.Failf(ctx, needKeyPrefix+need, "%s%s", unknownNeedHolder, need)
	}

	var gone []string

	p.board.View(func(n *dashboard.Board) {
		for key := range n.Problems {
			if need, ok := strings.CutPrefix(key, needKeyPrefix); ok && !unknown[need] {
				gone = append(gone, key)
			}
		}
	})

	for _, key := range gone {
		p.board.Dismiss(key)
	}
}

// liveOf is not live, held by the first need that is not live (or unknown) or else the first live check that holds.
func (e *featureEval) liveOf(f *Feature) featureState {
	for _, need := range f.Needs {
		if _, ok := e.fs[need]; !ok {
			return featureState{Holder: unknownNeedHolder + need}
		}

		if d := e.eval(need); !d.Live {
			return featureState{Holder: d.Holder}
		}
	}

	if h := e.firstHeld(f.Live); h != "" {
		return featureState{Holder: h}
	}

	return featureState{Live: true, Ready: true}
}

// readyOf is live, not ready when held by the first need that is not ready or else the first ready check that holds.
func (e *featureEval) readyOf(f *Feature) featureState {
	for _, need := range f.Needs {
		if _, ok := e.fs[need]; !ok {
			return featureState{Live: true, Holder: unknownNeedHolder + need}
		}

		if d := e.eval(need); !d.Ready {
			return featureState{Live: true, Holder: d.Holder}
		}
	}

	if h := e.firstHeld(f.Ready); h != "" {
		return featureState{Live: true, Holder: h}
	}

	return featureState{Live: true, Ready: true}
}

// firstHeld is the first of the checks that holds, "" when none does.
func (e *featureEval) firstHeld(names []string) string {
	for _, n := range names {
		if e.held[n] {
			return n
		}
	}

	return ""
}

// live says the feature takes new work and runs its jobs.
func (p *Patrol) live(feature string) bool {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	s, ok := p.feat[feature]

	return !ok || s.Live
}

// Live is live, for a feature module's host.
func (p *Patrol) Live(feature string) bool { return p.live(feature) }

// ready says the feature takes new work; a feature that is live and not ready finishes what it holds.
func (p *Patrol) ready(feature string) bool {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	s, ok := p.feat[feature]

	return !ok || s.Ready
}

// overload is the first down ready check of the feature that samples the Mac, while that feature is live and awake; ""
// for none.
func (p *Patrol) overload() string {
	name := p.manifest.OwnerOfJob(dispatch.JobMachine)

	p.pauseMu.Lock()
	s := p.feat[name]
	p.pauseMu.Unlock()

	if !s.Live || s.Asleep {
		return ""
	}

	sts := p.reg.Statuses()

	for _, check := range p.cfg.Features[name].Ready {
		if slices.ContainsFunc(sts, func(st checks.Status) bool { return st.Name == check && st.State == checks.Down }) {
			return check
		}
	}

	return ""
}

// hand says the user may start work of the feature by hand: it is ready, or only a usage threshold holds it.
func (p *Patrol) hand(feature string) bool {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	s, ok := p.feat[feature]

	return !ok || s.Hand
}

// setFeatures stores the features' states and puts them on the board when they changed.
func (p *Patrol) setFeatures(ctx context.Context, sts []checks.Status, asleep map[string]time.Time, now time.Time) error {
	off, userOff, isNew := p.offLocal(), features.UserOff(ctx, p.db), features.NewOff(ctx, p.db)

	for name := range userOff {
		if _, ok := off[name]; !ok {
			if off == nil {
				off = map[string]string{}
			}

			off[name] = features.OffWhy(name, isNew[name])
		}
	}

	states := featureStates(p.cfg.Features, sts, asleep, off, p.heldLocal())

	for name, root := range features.SwitchedBy(p.cfg.Features, userOff) {
		if _, ok := states[name]; ok {
			states[name] = featureState{OffBy: root, New: isNew[root]}
		}
	}

	for name := range p.waitingLocal() {
		if s, ok := states[name]; ok {
			s.Pending = true
			states[name] = s
		}
	}

	p.pauseMu.Lock()
	was := p.feat
	p.feat = states
	p.featSince = stampFeatures(was, states, p.featSince, now)
	since := p.featSince
	p.pauseMu.Unlock()

	p.reportUnknownNeeds(ctx, states)

	rows := featureRows(p.Roles(), p.manifest, p.cfg, states, since)
	mods, hidden := p.modules(), features.SidebarHidden(ctx, p.db)

	for i := range rows {
		rows[i].Profile = p.featureProfile(rows[i].Name)

		switch {
		case !mods.HasSidebar(rows[i].Name):
		case hidden[rows[i].Name]:
			rows[i].Sidebar = web.SidebarHidden
		default:
			rows[i].Sidebar = web.SidebarShown
		}
	}

	same := false

	p.board.View(func(n *dashboard.Board) {
		same = slices.EqualFunc(n.Features, rows, func(a, b web.FeatureRow) bool { return reflect.DeepEqual(a, b) })
	})

	if !same {
		p.board.Update(func(n *dashboard.Board) { n.Features = rows })
	}

	return p.sayTransitions(ctx, was, states)
}

// FeatureState is the journal kind of a feature changing its state word; its payload is feature, from, to and check.
const FeatureState = "feature.state"

// featureMove is the payload of a FeatureState event; Check is the holding check, empty when ready.
type featureMove struct {
	Feature string `json:"feature"`
	From    string `json:"from"`
	To      string `json:"to"`
	Check   string `json:"check"`
}

// The words of a feature's state in the journal.
const (
	wordAsleep = "asleep"
	wordReady  = "ready"
	wordLive   = "live"
	wordOff    = "off"
)

// featureWord is a state's word in the journal: asleep, ready, live (not ready) or off (not live).
func featureWord(s featureState) string {
	switch {
	case s.Asleep:
		return wordAsleep
	case s.Ready:
		return wordReady
	case s.Live:
		return wordLive
	}

	return wordOff
}

// wordState is the state a journal word stands for.
func wordState(word string) featureState {
	switch word {
	case wordAsleep:
		return featureState{Live: true, Asleep: true}
	case wordReady:
		return featureState{Live: true, Ready: true}
	case wordLive:
		return featureState{Live: true}
	}

	return featureState{}
}

// sayTransitions says what changed, skipping a Pending feature; a nil or Pending was takes its from word from the journal.
func (p *Patrol) sayTransitions(ctx context.Context, was, states map[string]featureState) error {
	var err error

	for _, name := range featureOrder(p.manifest, states) {
		if states[name].Pending {
			continue
		}

		w, known := was[name]
		if !known {
			w = featureState{Live: true, Ready: true}
		}

		err = errors.Join(err, p.sayFeature(ctx, name, w, was == nil, states[name]))
	}

	return err
}

// sayFeature says and journals one feature's move from w; fromJournal reads the from word from the journal.
func (p *Patrol) sayFeature(ctx context.Context, name string, w featureState, fromJournal bool, s featureState) error {
	heldOff := w.Pending && !w.Live
	from := featureWord(w)

	if w.Pending || fromJournal {
		var err error

		if from, err = p.lastFeatureWord(ctx, name); err != nil {
			return err
		}
	}

	if w.Pending {
		w = wordState(from)
	}

	err := p.sayTransition(ctx, name, w, s)

	if heldOff && s.Live && w.Live {
		p.runNetworkJobs(name)
	}

	if p.db == nil {
		return err
	}

	return errors.Join(err, p.recordFeature(ctx, name, from, s))
}

// runNetworkJobs runs the feature's held jobs staggered.
func (p *Patrol) runNetworkJobs(name string) {
	p.runStaggered(p.takeHeld(name))
}

// takeHeld returns the feature's jobs marked held and clears their marks.
func (p *Patrol) takeHeld(feature string) []string {
	var ids []string

	jobs := p.networkJobsOf(feature)

	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	for _, id := range jobs {
		if p.heldJobs[id] {
			ids = append(ids, id)
			delete(p.heldJobs, id)
		}
	}

	return ids
}

// lastFeatureWord is the `to` of the feature's last feature.state event, ready for none or without a journal.
func (p *Patrol) lastFeatureWord(ctx context.Context, name string) (string, error) {
	if p.db == nil {
		return wordReady, nil
	}

	events, err := journal.List(ctx, p.db, &journal.Query{Kinds: []string{FeatureState}, Payload: map[string]string{"feature": name},
		Newest: true, Limit: 1})
	if err != nil || len(events) == 0 {
		return wordReady, err
	}

	var last featureMove

	if err := json.Unmarshal(events[0].Payload, &last); err != nil {
		return wordReady, fmt.Errorf("read the last %s of %s: %w", FeatureState, name, err)
	}

	if last.To == "" {
		return wordReady, nil
	}

	return last.To, nil
}

// recordFeature journals the feature's move from word from to s, nothing when the word is the same.
func (p *Patrol) recordFeature(ctx context.Context, name, from string, s featureState) error {
	to := featureWord(s)
	if from == to {
		return nil
	}

	_, err := journal.Record(ctx, p.db, &journal.Event{Kind: FeatureState, Actor: "patrol",
		Payload: journal.JSON(featureMove{Feature: name, From: from, To: to, Check: s.Holder})})

	return err
}

// sayTransition says how one feature changed from was and acts on its network jobs.
func (p *Patrol) sayTransition(ctx context.Context, name string, was, s featureState) error {
	jobs := p.networkJobsOf(name)
	moved := len(jobs) > 0 && was.Live != s.Live

	// The steps the Mac held start now, not at the items job's next period.
	if !was.Ready && s.Ready && name == p.manifest.OwnerOfJob(dispatch.JobMachine) {
		p.stepExited()
	}

	switch {
	case moved && !s.Live:
		p.board.Sayf("%s held (%s)", name, s.Holder)

		if name == p.manifest.OwnerOfJob(dispatch.JobRepoFacts) {
			p.board.UpdateOf(features.TopicRepos, func(b *dashboard.Board) { b.RepoFacts = nil })
		}

		if slices.Contains(jobs, dispatch.JobRolloutChecks) {
			return p.release.RequeueChecks(ctx)
		}
	case moved:
		p.board.Sayf("%s back, checking", name)
		p.runNetworkJobs(name)
	case was.Ready != s.Ready || was.Asleep != s.Asleep:
		p.board.Sayf("%s", featureLine(name, s))
	}

	return nil
}

// networkJobsOf are the network and gated jobs that wait for the feature.
func (p *Patrol) networkJobsOf(feature string) []string {
	var ids []string

	for _, id := range p.modules().GatedIDs() {
		if declared, _ := p.modules().Job(id); p.manifest.OwnerOfJob(declared.ID) == feature {
			ids = append(ids, id)
		}
	}

	return ids
}

// featureLine says a feature took work again, went to sleep, or is held by its check.
func featureLine(name string, s featureState) string {
	switch {
	case s.Asleep:
		return name + " asleep"
	case s.Ready:
		return name + " ready"
	}

	return name + " not ready (" + s.Holder + ")"
}

// featureOrder lists the built-in features first, then any other by name.
func featureOrder(man *features.Manifest, states map[string]featureState) []string {
	names := make([]string, 0, len(states))

	for _, name := range man.Names() {
		if _, ok := states[name]; ok {
			names = append(names, name)
		}
	}

	var rest []string

	for name := range states {
		if !slices.Contains(names, name) {
			rest = append(rest, name)
		}
	}

	slices.Sort(rest)

	return append(names, rest...)
}

// stampFeatures is since with now for each feature that is new or whose live, ready or asleep changed from was.
func stampFeatures(was, states map[string]featureState, since map[string]int64, now time.Time) map[string]int64 {
	out := make(map[string]int64, len(states))

	for name, s := range states {
		w, known := was[name]
		stamp, stamped := since[name]

		if !known || !stamped || w.Live != s.Live || w.Ready != s.Ready || w.Asleep != s.Asleep {
			stamp = now.Unix()
		}

		out[name] = stamp
	}

	return out
}

// featureRows are the states as the board shows them, each on its manifest row; the jobs include the agents' scripts.
func featureRows(tb *roles.Table, man *features.Manifest, cfg *Config, states map[string]featureState,
	since map[string]int64,
) []web.FeatureRow {
	var set features.Set

	var values map[string]string

	var areas area.Areas

	var page iofs.FS

	if cfg != nil {
		set, values, areas, page = cfg.Features, tuningValues(&cfg.Tuning), cfg.Areas, cfg.UI.Page
	}

	rows := make([]web.FeatureRow, 0, len(states))
	pageOff := web.LocalPagesOff(page)

	for _, name := range featureOrder(man, states) {
		s := states[name]
		row := web.ManifestRow(tb, man, name, set)
		row.Live, row.Ready, row.Hand, row.Asleep, row.Holder, row.Action = s.Live, s.Ready, s.Hand, s.Asleep, s.Holder, checkAction(s.Holder)
		row.Since, row.PageWhy = since[name], pageOff[name]
		row.OffBy, row.New, row.Switch = s.OffBy, s.New, cfg != nil && features.Switchable(cfg.Features, name)

		for i := range row.Settings {
			row.Settings[i].Value = values[row.Settings[i].Key]
		}

		for i := range areas {
			for _, id := range areas[i].JobIDs() {
				if man.OwnerOfScript(areas[i].Agent, id) == name && !slices.Contains(row.Jobs, id) {
					row.Jobs = append(row.Jobs, id)
				}
			}
		}

		web.FillCrew(man, &row, areas)

		rows = append(rows, row)
	}

	return rows
}

// tuningValues are the tuning keys with their values as the Settings page shows them: a scalar short, a list in flow style.
func tuningValues(t *Tuning) map[string]string {
	var n yaml.Node
	if n.Encode(t) != nil {
		return nil
	}

	out := map[string]string{}

	for i := 0; i+1 < len(n.Content); i += 2 {
		v := n.Content[i+1]

		if v.Kind == yaml.ScalarNode {
			out[n.Content[i].Value] = shortValue(v.Value)

			continue
		}

		v.Style = yaml.FlowStyle

		if b, err := yaml.Marshal(v); err == nil {
			out[n.Content[i].Value] = strings.TrimSpace(string(b))
		}
	}

	return out
}

// shortValue is a duration without its zero minute or second tail, any other text as is.
func shortValue(v string) string {
	if d, err := time.ParseDuration(v); err == nil && v != "0" {
		return dashboard.ShortDuration(d)
	}

	return v
}

// fillFeatureWork gives each feature row of d the sessions and jobs working in it and its newest ended sessions.
func (p *Patrol) fillFeatureWork(d *web.Dashboard) { web.FillFeatureWork(p.manifest, d) }

// uniq drops the repeats of a list, keeping the first of each.
func uniq(list []string) []string {
	var out []string

	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}

	return out
}

// checkAction is the page command that clears the check holding a feature, "" when none does.
func checkAction(check string) string {
	if check == dispatch.CheckPlugins {
		return dispatch.CmdPlugins
	}

	return ""
}

// applyChecks saves the attempts, publishes the checks to the board and derives the features from their states.
func (p *Patrol) applyChecks(ctx context.Context, now time.Time) error {
	var saveErr error
	if attempts := p.reg.Attempts(); p.db != nil {
		saveErr = dashboard.SaveCheckRuns(ctx, p.db, attempts, dashboard.CheckRunKeep)
	}

	asleep := p.syncRest(ctx)
	sts := p.reg.Statuses()
	p.publishChecks(sts)

	return errors.Join(saveErr, p.setFeatures(ctx, sts, asleep, now))
}

// publishChecks puts the states on the board when they changed.
func (p *Patrol) publishChecks(sts []checks.Status) {
	rows := checkRows(sts, p.cfg.Features)
	same := false

	p.board.View(func(n *dashboard.Board) {
		same = slices.EqualFunc(n.Checks, rows, func(a, b web.CheckRow) bool { return reflect.DeepEqual(a, b) })
	})

	if !same {
		p.board.Update(func(n *dashboard.Board) { n.Checks = rows })
	}
}

// checkRows are the states as the board shows them, each with the features whose live or ready checks name it.
func checkRows(sts []checks.Status, fs map[string]Feature) []web.CheckRow {
	rows := make([]web.CheckRow, 0, len(sts))

	for i := range sts {
		st := &sts[i]

		var since, at, resting int64
		if !st.Since.IsZero() {
			since = st.Since.Unix()
		}

		if !st.At.IsZero() {
			at = st.At.Unix()
		}

		if !st.Resting.IsZero() {
			resting = st.Resting.Unix()
		}

		var feats []string

		for name := range fs {
			if slices.Contains(fs[name].Live, st.Name) || slices.Contains(fs[name].Ready, st.Name) {
				feats = append(feats, name)
			}
		}

		slices.Sort(feats)

		rows = append(rows, web.CheckRow{Name: st.Name, Type: st.Type, Target: st.Target, State: string(st.State), Since: since, At: at,
			Every: int64(st.Every / time.Second), Resting: resting, Features: feats, Output: st.Output})
	}

	return rows
}

// holder is why the feature is held back: the failing check, with its output when a usage check holds it.
func (p *Patrol) holder(feature string) string {
	p.pauseMu.Lock()
	s := p.feat[feature]
	p.pauseMu.Unlock()

	if why := features.OffWhy(s.OffBy, s.New); why != "" {
		return why
	}

	if s.Asleep {
		return feature + " asleep"
	}

	sts := p.reg.Statuses()
	for i := range sts {
		switch {
		case sts[i].Name != s.Holder:
		case sts[i].Type != checks.TypeUsage:
			return "check " + s.Holder + " fails"
		case sts[i].Output != "":
			return s.Holder + ": " + sts[i].Output
		}
	}

	return cmp.Or(s.Holder, feature+" is not ready")
}

// CheckReady refuses with ErrOffline when the feature states a running patrol saved say the feature is not ready.
func CheckReady(ctx context.Context, q store.Querier, feature string) error {
	if why := dashboard.FeatureWhy(ctx, q, feature, time.Now()); why != "" {
		return fmt.Errorf("%w (%s)", ErrOffline, why)
	}

	return nil
}

// runCheck runs the named check now and applies the features.
func (p *Patrol) runCheck(ctx context.Context, name string) error {
	now := time.Now()
	runErr := p.reg.RunOne(ctx, now, name)

	return errors.Join(wrapCheck(runErr), p.applyChecks(ctx, now))
}

func wrapCheck(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("check: %w", err)
}
