package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/standby"
	"patrol/sdk/tracker"
)

const (
	stateStarting = "starting"
	stateStopping = "stopping"

	// userName is who a tap of the page writes the switch as.
	userName = "user"
)

// powerPass is what one power run read: the features with power in needs order, who needs each, and the panel's counts.
type powerPass struct {
	nodes  []standby.Node
	needed map[string][]string
	facts  map[string]unitFacts
}

type unitFacts struct{ containers, nodesUp, nodes int }

func (s *powerPass) node(name string) *standby.Node {
	for i := range s.nodes {
		if s.nodes[i].Name == name {
			return &s.nodes[i]
		}
	}

	return nil
}

func (s *powerPass) managed() bool {
	return slices.ContainsFunc(s.nodes, func(n standby.Node) bool { return n.Power.Managed() })
}

func (s *powerPass) names() []string {
	out := make([]string, 0, len(s.nodes))
	for i := range s.nodes {
		out = append(out, s.nodes[i].Name)
	}

	return out
}

// moved sets what a succeeded move leaves: the feature up or down, and a stop takes down every feature needing it.
func (s *powerPass) moved(m standby.Move) {
	up := map[string]bool{}

	for i := range s.nodes {
		n := &s.nodes[i]
		if n.Name == m.Feature {
			n.Up = m.Verb == standby.VerbStart
		}

		for _, need := range n.Needs {
			if !up[need] {
				n.Up = false
			}
		}

		up[n.Name] = n.Up
	}
}

func (d *Docker) powerStore() *standby.Store { return standby.NewStore(d.h.Store(Name).Write()) }

func (d *Docker) powerUnits() *standby.Units {
	return &standby.Units{Config: d.c.Standby, Exec: d.c.Exec}
}

// powerFeatures are the features with a power block, each after the ones it needs.
func (d *Docker) powerFeatures() []string {
	fs := d.h.Features()

	var out []string

	var visit func(name string, path []string)

	visit = func(name string, path []string) {
		f, ok := fs[name]
		if !ok || f.Power == nil || slices.Contains(out, name) || slices.Contains(path, name) {
			return
		}

		for _, need := range f.Needs {
			visit(need, append(path, name))
		}

		out = append(out, name)
	}

	for _, name := range slices.Sorted(maps.Keys(fs)) {
		visit(name, nil)
	}

	return out
}

// powerNeeds are the features with power among f's needs.
func (d *Docker) powerNeeds(f *sdk.Entry) []string {
	fs := d.h.Features()

	return slices.DeleteFunc(slices.Clone(f.Needs), func(need string) bool { return fs[need].Power == nil })
}

// setPower is `power on|off FEATURE`, or `power start|stop FEATURE` while that feature's switch is off.
func (d *Docker) setPower(ctx context.Context, arg string) error {
	verb, name, _ := strings.Cut(arg, " ")

	f := d.h.Features()[name]
	if f.Power == nil {
		return fmt.Errorf("%s takes on|off|start|stop and a feature with power, got %q", CmdPower, arg)
	}

	onOff := verb == sdk.StateOn || verb == sdk.StateOff
	if !f.Power.Managed() && (!f.Power.SwitchOnly() || !onOff) {
		return fmt.Errorf("%w: %s", standby.ErrUnmanaged, name)
	}

	store := d.powerStore()

	switch verb {
	case sdk.StateOn, sdk.StateOff:
		return store.Set(ctx, name, verb == sdk.StateOn, userName)
	case standby.VerbStart, standby.VerbStop:
		if err := store.Request(ctx, name, verb); err != nil {
			return err
		}

		if verb == standby.VerbStart {
			return store.Need(ctx, name, time.Now())
		}

		return nil
	}

	return fmt.Errorf("%s takes on|off|start|stop and a feature with power, got %q", CmdPower, arg)
}

// refreshPower reads the features with power, works out who needs them, starts what is needed and stops what idles;
// a feature whose switch is off runs only the moves the user tapped.
func (d *Docker) refreshPower(ctx context.Context) error {
	if d.h.Store(Name) == nil {
		return nil
	}

	store, now := d.powerStore(), time.Now()
	names := d.powerFeatures()

	rows, err := store.Rows(ctx, names)
	if err != nil {
		return err
	}

	d.sweepOrphans(ctx, now)

	pass := d.readPower(ctx, names, rows, now)

	if !pass.managed() {
		d.publishPower(pass, nil, now)

		return nil
	}

	if serr := d.settlePower(ctx, store, pass, now); serr != nil {
		return serr
	}

	moves := standby.Moves(pass.nodes, now)

	d.publishPower(pass, moves, now)

	done := d.applyPower(ctx, store, pass, moves, now)
	err = clearRequests(ctx, store, pass.nodes)

	if len(moves) > 0 {
		d.afterMoves(ctx, store, pass, done)
	}

	return err
}

// readPower builds a node per feature: up while its power needs are up and its ready checks read up, which an asleep
// feature runs now, as its checks rest; keep is read while it is up.
func (d *Docker) readPower(ctx context.Context, names []string, rows map[string]standby.Row, now time.Time) *powerPass {
	pass := &powerPass{facts: map[string]unitFacts{}}
	units, fs := d.powerUnits(), d.h.Features()
	off := sdk.FeatureSwitchedBy(fs, sdk.FeatureUserOff(ctx, d.h.Store(Name).Write()))
	read := slices.ContainsFunc(names, func(name string) bool { return fs[name].Power.Managed() })

	for _, name := range names {
		f := fs[name]
		row := rows[name]

		if _, turnedOff := off[name]; turnedOff {
			row.On, row.Requested = false, ""
		}

		n := standby.Node{Name: name, Needs: d.powerNeeds(&f), Power: *f.Power, On: row.On, Row: row}

		if read {
			d.readNode(ctx, units, pass, &n, f.Ready, now)
		}

		pass.nodes = append(pass.nodes, n)
	}

	pass.needed = standby.Needed(pass.nodes)

	return pass
}

func (d *Docker) readNode(ctx context.Context, units *standby.Units, pass *powerPass, n *standby.Node, ready []string,
	now time.Time,
) {
	needsUp, reg := pass.needsUp(n), d.h.CheckRegistry()

	if needsUp && !n.Row.SleptAt.IsZero() {
		standby.RunChecks(ctx, reg, ready)
	}

	n.Up = needsUp && standby.ReadsUp(reg, ready)
	pass.facts[n.Name] = readFacts(ctx, units, n, needsUp)

	if n.Power.Managed() {
		n.Need = d.ownNeed(ctx, n, now)
	}
}

// needsUp says every feature n needs reads up.
func (s *powerPass) needsUp(n *standby.Node) bool {
	for _, need := range n.Needs {
		if m := s.node(need); m == nil || !m.Up {
			return false
		}
	}

	return true
}

// readFacts reads keep while the feature is up, which keeps it while it prints a line or fails, and the cluster's nodes
// while its needs are up.
func readFacts(ctx context.Context, units *standby.Units, n *standby.Node, needsUp bool) unitFacts {
	fx := unitFacts{}

	if n.Up && len(n.Power.Keep) > 0 {
		count, err := units.Lines(ctx, n.Power.Keep)
		fx.containers, n.Kept = count, err != nil || count > 0
	}

	if needsUp && n.Power.Cluster != "" {
		fx.nodesUp, fx.nodes, _ = units.NodeCounts(ctx, n.Power.Cluster)
	}

	return fx
}

// ownNeed is who needs the feature itself: the parts waiting for it, docker's parts with a step that needs it, the
// devkube leases on a kind cluster, and a command that wanted it lately.
func (d *Docker) ownNeed(ctx context.Context, n *standby.Node, now time.Time) []string {
	var need []string

	if n.Power.Cluster != "" {
		need = d.h.LeaseNeeds(ctx, n.Power.Cluster)
	}

	lists := [][]tracker.Item{d.h.WaitingParts(ctx, n.Name)}
	if n.Name == Name {
		lists = [][]tracker.Item{d.h.DockerSteps(ctx), lists[0]}
	}

	need = append(need, taskNames(lists...)...)

	if recent(n.Row.WantedAt, now, n.Power.StartWait) {
		need = append(need, "a command")
	}

	return need
}

// afterMoves publishes the features as the succeeded moves left them, reruns the checks and wakes the items once one started.
func (d *Docker) afterMoves(ctx context.Context, store *standby.Store, pass *powerPass, done []standby.Move) {
	started := false

	for _, m := range done {
		pass.moved(m)

		started = started || m.Verb == standby.VerbStart
	}

	if fresh, err := store.Rows(ctx, pass.names()); err == nil {
		for i := range pass.nodes {
			pass.nodes[i].Row = fresh[pass.nodes[i].Name]
			pass.nodes[i].On = pass.nodes[i].Row.On
		}

		d.publishPower(pass, nil, time.Now())
	}

	d.h.ForceChecks()

	if started {
		d.h.RunNow(sdk.JobItemSteps, JobDockerUsage, JobDockerDisk)
	}
}

func (d *Docker) publishPower(pass *powerPass, moves []standby.Move, now time.Time) {
	view := powerView(pass, moves, now)

	d.mu.Lock()

	unchanged := reflect.DeepEqual(d.power, view)
	if !unchanged {
		d.power = view
	}

	d.mu.Unlock()

	if !unchanged {
		d.h.Push(KeyPower)
	}
}

// clearRequests drops each tap the pass served or refused.
func clearRequests(ctx context.Context, store *standby.Store, nodes []standby.Node) error {
	var err error

	for i := range nodes {
		if nodes[i].Row.Requested != "" {
			err = errors.Join(err, store.Clear(ctx, nodes[i].Name))
		}
	}

	return err
}

// settlePower refreshes the idle clocks of features in use or down, ends the sleep of a feature that is up, a start
// outside patrol included, drops the error of one that is as its need asks and marks one down and unneeded asleep.
func (d *Docker) settlePower(ctx context.Context, store *standby.Store, pass *powerPass, now time.Time) error {
	for i := range pass.nodes {
		n := &pass.nodes[i]
		if !n.Power.Managed() {
			continue
		}

		if err := d.settleNode(ctx, store, n, len(pass.needed[n.Name]) > 0, now); err != nil {
			return err
		}
	}

	return nil
}

func (d *Docker) settleNode(ctx context.Context, store *standby.Store, n *standby.Node, needed bool, now time.Time) error {
	if needed || !n.Up || n.Row.NeededAt.IsZero() {
		if err := store.Need(ctx, n.Name, now); err != nil {
			return err
		}

		n.Row.NeededAt = now
	}

	if err := d.wakeNode(ctx, store, n); err != nil {
		return err
	}

	if err := d.endError(ctx, store, n, needed); err != nil {
		return err
	}

	return d.sleepDown(ctx, store, n, needed, now)
}

// endError drops the feature's error: with the switch on, a failure ends once the feature is as its need asks; with it
// off, a move that succeeds ends it.
func (d *Docker) endError(ctx context.Context, store *standby.Store, n *standby.Node, needed bool) error {
	if n.Row.Error == "" || !n.On || n.Up != needed {
		return nil
	}

	if err := store.Succeeded(ctx, n.Name); err != nil {
		return err
	}

	d.h.Dismiss(powerKey(n.Name))

	n.Row.Error = ""

	return nil
}

// sleepDown marks asleep a feature whose ready check reads down while nothing needs it, whoever stopped it.
func (d *Docker) sleepDown(ctx context.Context, store *standby.Store, n *standby.Node, needed bool, now time.Time) error {
	if !n.On || needed || n.Up || n.Row.Error != "" || !n.Row.SleptAt.IsZero() ||
		!standby.ReadsDown(d.h.CheckRegistry(), d.h.Features()[n.Name].Ready) {
		return nil
	}

	if err := store.Slept(ctx, n.Name, now); err != nil {
		return err
	}

	n.Row.SleptAt = now

	_ = d.h.ApplyChecks(ctx, now)

	return nil
}

// wakeNode ends the sleep of a feature that reads up, a start outside patrol included, and has the checks run again.
func (d *Docker) wakeNode(ctx context.Context, store *standby.Store, n *standby.Node) error {
	if !n.Up || n.Row.SleptAt.IsZero() {
		return nil
	}

	if err := store.Slept(ctx, n.Name, time.Time{}); err != nil {
		return err
	}

	n.Row.SleptAt = time.Time{}

	d.h.ForceChecks()

	return nil
}

func powerKey(feature string) string { return "power:" + feature }

// applyPower runs the moves in order and stops at the first failure, which it records and reports; it returns the moves
// done. A move is done once the feature's ready checks, run now, read as it asks.
func (d *Docker) applyPower(ctx context.Context, store *standby.Store, pass *powerPass, moves []standby.Move, now time.Time,
) (done []standby.Move) {
	units := d.powerUnits()

	for _, m := range moves {
		n := pass.node(m.Feature)

		stopping := m.Verb == standby.VerbStop
		if stopping {
			d.markGoingAsleep(m.Feature, now)
			_ = d.h.ApplyChecks(ctx, now)
		}

		err := units.Apply(ctx, &n.Power, m.Verb, d.settled(m))
		if err == nil {
			_ = store.Succeeded(ctx, m.Feature)
			_ = store.Slept(ctx, m.Feature, sleptAt(m, now))
		}

		if stopping {
			d.markGoingAsleep(m.Feature, time.Time{})
		}

		if err != nil {
			if stopping {
				_ = d.h.ApplyChecks(ctx, now)
			}

			msg := fmt.Sprintf("%s %s: %v", m.Verb, m.Feature, err)
			_ = store.Failed(ctx, m.Feature, now, msg)
			d.h.Failf(ctx, powerKey(m.Feature), "power: %s", msg)

			return done
		}

		d.h.Dismiss(powerKey(m.Feature))

		done = append(done, m)
	}

	return done
}

// markGoingAsleep marks the feature's stop in flight since at; a zero at clears the mark.
func (d *Docker) markGoingAsleep(feature string, at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if at.IsZero() {
		delete(d.going, feature)

		return
	}

	if d.going == nil {
		d.going = map[string]time.Time{}
	}

	d.going[feature] = at
}

// settled says the move's feature reads as the move asks, its ready checks run now; nil for a feature without one.
func (d *Docker) settled(m standby.Move) func(context.Context) bool {
	ready := d.h.Features()[m.Feature].Ready
	if len(ready) == 0 {
		return nil
	}

	return func(ctx context.Context) bool {
		reg := d.h.CheckRegistry()
		standby.RunChecks(ctx, reg, ready)

		return standby.ReadsUp(reg, ready) == (m.Verb == standby.VerbStart)
	}
}

// sleptAt is when a succeeded move left its feature asleep: now for a stop, zero for a start.
func sleptAt(m standby.Move, now time.Time) time.Time {
	if m.Verb == standby.VerbStop {
		return now
	}

	return time.Time{}
}

// Asleep are the managed features stopped on purpose, down and unneeded, or being stopped, each since then.
func (d *Docker) Asleep(ctx context.Context) map[string]time.Time {
	out := d.slept(ctx)

	d.mu.Lock()
	defer d.mu.Unlock()

	for name, at := range d.going {
		if prev, ok := out[name]; !ok || at.Before(prev) {
			if out == nil {
				out = map[string]time.Time{}
			}

			out[name] = at
		}
	}

	return out
}

func (d *Docker) slept(ctx context.Context) map[string]time.Time {
	if d.h.Store(Name) == nil {
		return nil
	}

	fs := d.h.Features()

	names := slices.DeleteFunc(d.powerFeatures(), func(name string) bool { return !fs[name].Power.Managed() })
	if len(names) == 0 {
		return nil
	}

	rows, err := d.powerStore().Rows(ctx, names)
	if err != nil {
		return nil
	}

	out := map[string]time.Time{}

	for _, name := range names {
		if at := rows[name].SleptAt; !at.IsZero() {
			out[name] = at
		}
	}

	return out
}

func recent(at, now time.Time, within time.Duration) bool {
	return !at.IsZero() && now.Sub(at) <= within
}

// taskNames are the distinct tasks of the parts.
func taskNames(lists ...[]tracker.Item) []string {
	var out []string

	for _, list := range lists {
		for k := range list {
			if s := cmp.Or(list[k].Task, list[k].Name, list[k].Repo); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}

	return out
}

// powerView is the panel's rows; moves name the features that start or stop now.
func powerView(pass *powerPass, moves []standby.Move, now time.Time) *PowerView {
	v := &PowerView{}

	for i := range pass.nodes {
		n := &pass.nodes[i]
		fx := pass.facts[n.Name]
		unit := PowerUnit{Name: n.Name, On: n.Row.On, By: n.Row.By, At: n.Row.At, Managed: n.Power.Managed(), Error: n.Row.Error,
			Containers: fx.containers, Switch: n.Power.SwitchOnly()}

		if unit.Managed {
			fillUnit(&unit, n, pass.needed[n.Name], fx, moves, now)
		}

		v.Units = append(v.Units, unit)
	}

	return v
}

// fillUnit sets what a managed feature needs, costs and does now.
func fillUnit(unit *PowerUnit, n *standby.Node, needs []string, fx unitFacts, moves []standby.Move, now time.Time) {
	unit.Needs = needs
	unit.StopAt = stopAt(n, len(needs) > 0)
	unit.Idle = int64(n.Power.Idle / time.Second)

	if n.Power.Cluster != "" {
		unit.Cluster = n.Power.Cluster
		unit.NodesUp, unit.Nodes = fx.nodesUp, fx.nodes
	}

	if unit.Moving = movingState(moves, n.Name); unit.Moving != "" {
		unit.MovedAt = now.Unix()
	}

	if n.Row.Error != "" {
		unit.Verb, _, _ = strings.Cut(n.Row.Error, " ")
		if unit.Verb != standby.VerbStart && unit.Verb != standby.VerbStop {
			unit.Verb = ""
		}

		if n.On && !n.Row.TriedAt.IsZero() {
			unit.RetryAt = n.Row.TriedAt.Add(n.Power.Retry).Unix()
		}
	}
}

// movingState is starting or stopping while a move of the feature runs, else empty.
func movingState(moves []standby.Move, feature string) string {
	for _, m := range moves {
		if m.Feature != feature {
			continue
		}

		if m.Verb == standby.VerbStart {
			return stateStarting
		}

		return stateStopping
	}

	return ""
}

// stopAt is when the feature's idle time ends, 0 while its switch is off, it is needed, down or kept.
func stopAt(n *standby.Node, needed bool) int64 {
	if !n.On || needed || n.Row.NeededAt.IsZero() || !n.Up || n.Kept {
		return 0
	}

	return n.Row.NeededAt.Add(n.Power.Idle).Unix()
}
