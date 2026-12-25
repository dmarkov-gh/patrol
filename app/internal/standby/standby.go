// Package standby decides when the features with a power block start and stop, and runs the commands that do it.
package standby

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/checks"
	"patrol/internal/proc"
	"patrol/internal/repocfg"
	"patrol/internal/store"
)

const (
	dockerCLI = "docker"
	psCmd     = "ps"
)

// Verbs of a move.
const (
	VerbStart = "start"
	VerbStop  = "stop"
)

const (
	defaultIdle      = 30 * time.Minute
	defaultStartWait = 3 * time.Minute
	defaultRetry     = 5 * time.Minute
	defaultProbeWait = 20 * time.Second
	pollEvery        = 2 * time.Second
	pollSlices       = 10

	keyIdle      = "idle"
	keyStartWait = "start_wait"
	keyRetry     = "retry"
	keyProbeWait = "probe_wait"
)

var (
	ErrConfig    = errors.New("bad docker config")
	ErrUnmanaged = errors.New("not managed")
	ErrAuto      = errors.New("auto is on")
	ErrTimeout   = errors.New("not settled in time")
	ErrNoCommand = errors.New("no command")
)

type (
	// Config is the docker section; Repositories, set from the repositories section, names the repos whose steps run
	// without waiting for docker.
	Config struct {
		Start      []string      `yaml:"start"      doc:"argv that starts docker; both start and stop empty: docker is not managed"`
		Stop       []string      `yaml:"stop"       doc:"argv that stops docker"`
		Status     []string      `yaml:"status"     doc:"the built-in docker check's command; exit 0 is docker up"`
		Containers []string      `yaml:"containers" doc:"prints a line per running container; one, or a failure, keeps docker up"`
		Ps         []string      `yaml:"ps"         doc:"lists the containers for the Docker panel"`
		Stats      []string      `yaml:"stats"      doc:"reads the containers' CPU and memory"`
		Df         []string      `yaml:"df"         doc:"reads the panel's disk use"`
		Idle       time.Duration `yaml:"idle"       doc:"docker stops after this long with no need"`
		StartWait  time.Duration `yaml:"start_wait" doc:"how long a start, a stop and a command waiting for a unit take at most"`
		Retry      time.Duration `yaml:"retry"      doc:"an automatic start or stop that failed is tried again after this"`
		ProbeWait  time.Duration `yaml:"probe_wait" doc:"how long one status, containers or panel read may take"`

		Repositories repocfg.Config `yaml:"-"`
	}

	// Kind is the kind section.
	Kind struct {
		Cluster          string   `yaml:"cluster"           doc:"the cluster kind start and stop move; empty: the first kind-* context"`
		SystemNamespaces []string `yaml:"system_namespaces" doc:"namespaces kept off the kind panel"`
	}

	// Power is a feature's power block; Cluster names the kind cluster whose node facts and devkube leases the feature reads.
	Power struct {
		Start     []string      `yaml:"start,omitempty"      doc:"argv that starts the feature"`
		Stop      []string      `yaml:"stop,omitempty"       doc:"argv that stops the feature"`
		Keep      []string      `yaml:"keep,omitempty"       doc:"argv that keeps the feature awake while it prints a line or fails"`
		Idle      time.Duration `yaml:"idle,omitempty"       doc:"the feature stops after this long with no need"`
		StartWait time.Duration `yaml:"start_wait,omitempty" doc:"how long a start or a stop takes at most"`
		Retry     time.Duration `yaml:"retry,omitempty"      doc:"a failed automatic start or stop is tried again after this"`
		Switch    bool          `yaml:"switch,omitempty"     doc:"the feature has an on/off switch only: no start, no stop, no auto"`
		Cluster   string        `yaml:"-"`
	}

	// Node is a feature with a power block as Moves reads it: Needs are the features it needs, Need who needs it itself.
	Node struct {
		Name     string
		Needs    []string
		Power    Power
		On       bool
		Up, Kept bool
		Need     []string
		Row      Row
	}

	// Move is one start or stop; For is the feature it makes room for or brings up, empty for the feature's own.
	Move struct {
		Feature, Verb, For string
	}
)

// DefaultConfig is what the docker section decodes over: nothing managed.
func DefaultConfig() *Config {
	return &Config{
		Status: strings.Fields("docker info --format {{.ServerVersion}}"), Containers: []string{dockerCLI, psCmd, "-q"},
		Ps:    strings.Fields("docker ps -a --no-trunc --format json"),
		Stats: strings.Fields("docker stats --no-stream --format json"),
		Df:    strings.Fields("docker system df --format json"),
		Idle:  defaultIdle, StartWait: defaultStartWait, Retry: defaultRetry, ProbeWait: defaultProbeWait,
	}
}

// Initialize gives a kind section without system namespaces their defaults.
func (k *Kind) Initialize() error {
	if k.SystemNamespaces == nil {
		k.SystemNamespaces = []string{"kube-system", "kube-public", "kube-node-lease", "local-path-storage"}
	}

	return nil
}

// Validate refuses a section the watch cannot work from.
func (c *Config) Validate() error {
	if (len(c.Start) == 0) != (len(c.Stop) == 0) {
		return fmt.Errorf("%w: start and stop are set together or not at all", ErrConfig)
	}

	if len(c.Status) == 0 || len(c.Containers) == 0 {
		return fmt.Errorf("%w: status and containers need a command", ErrConfig)
	}

	if slices.ContainsFunc([][]string{c.Ps, c.Stats, c.Df}, func(argv []string) bool { return len(argv) == 0 }) {
		return fmt.Errorf("%w: ps, stats and df need a command", ErrConfig)
	}

	for name, d := range map[string]time.Duration{keyIdle: c.Idle, keyStartWait: c.StartWait, keyRetry: c.Retry, keyProbeWait: c.ProbeWait} {
		if d <= 0 {
			return fmt.Errorf("%w: %s must be above 0", ErrConfig, name)
		}
	}

	return nil
}

// Waits says a step of a part in repo waits for docker; a repo with docker.without does not.
func (c *Config) Waits(repo string) bool {
	return c == nil || !c.Repositories.Of(repo).Docker.Without
}

// DockerPower is the docker feature's power block: the section's start, stop and containers, and its times.
func (c *Config) DockerPower() *Power {
	if c == nil {
		return nil
	}

	return &Power{Start: slices.Clone(c.Start), Stop: slices.Clone(c.Stop), Keep: slices.Clone(c.Containers), Idle: c.Idle,
		StartWait: c.StartWait, Retry: c.Retry}
}

// Validate refuses start without stop and a negative time, and gives an unset time its default.
func (p *Power) Validate() error {
	if (len(p.Start) == 0) != (len(p.Stop) == 0) {
		return fmt.Errorf("%w: power start and stop are set together or not at all", ErrConfig)
	}

	if p.Switch && (len(p.Start) > 0 || len(p.Stop) > 0) {
		return fmt.Errorf("%w: a power switch takes no start or stop", ErrConfig)
	}

	for name, d := range map[string]time.Duration{keyIdle: p.Idle, keyStartWait: p.StartWait, keyRetry: p.Retry} {
		if d < 0 {
			return fmt.Errorf("%w: power %s must not be below 0", ErrConfig, name)
		}
	}

	p.Idle, p.StartWait, p.Retry = cmp.Or(p.Idle, defaultIdle), cmp.Or(p.StartWait, defaultStartWait), cmp.Or(p.Retry, defaultRetry)

	return nil
}

// Managed says patrol starts and stops the feature: it has start and stop.
func (p *Power) Managed() bool {
	return p != nil && len(p.Start) > 0 && len(p.Stop) > 0
}

// SwitchOnly says the feature has an on/off switch and nothing to start or stop.
func (p *Power) SwitchOnly() bool {
	return p != nil && p.Switch && !p.Managed()
}

// ReadsUp says every named check reads up in reg; a check reg lacks counts as up.
func ReadsUp(reg *checks.Registry, names []string) bool {
	sts := reg.Statuses()

	for _, name := range names {
		i := slices.IndexFunc(sts, func(s checks.Status) bool { return s.Name == name })
		if i >= 0 && sts[i].State != checks.Up {
			return false
		}
	}

	return true
}

// ReadsDown says some named check reads down in reg; an unanswered or missing one does not.
func ReadsDown(reg *checks.Registry, names []string) bool {
	return slices.ContainsFunc(reg.Statuses(), func(s checks.Status) bool {
		return s.State == checks.Down && slices.Contains(names, s.Name)
	})
}

// RunChecks runs the named checks now, resting ones too.
func RunChecks(ctx context.Context, reg *checks.Registry, names []string) {
	now := time.Now()

	for _, name := range names {
		_ = reg.RunOne(ctx, now, name)
	}
}

// graph is the nodes in needs order, each after the features it needs.
type graph struct {
	nodes []Node
	at    map[string]int
}

func newGraph(nodes []Node) *graph {
	g := &graph{at: map[string]int{}}

	byName := map[string]Node{}
	for i := range nodes {
		byName[nodes[i].Name] = nodes[i]
	}

	var visit func(name string, path map[string]bool)

	visit = func(name string, path map[string]bool) {
		n, ok := byName[name]
		if _, done := g.at[name]; done || !ok || path[name] {
			return
		}

		path[name] = true

		for _, need := range n.Needs {
			visit(need, path)
		}

		g.at[name] = len(g.nodes)
		g.nodes = append(g.nodes, n)
	}

	for i := range nodes {
		visit(nodes[i].Name, map[string]bool{})
	}

	return g
}

func (g *graph) node(name string) (*Node, bool) {
	i, ok := g.at[name]
	if !ok {
		return nil, false
	}

	return &g.nodes[i], true
}

// dependents are the nodes that name n in their needs.
func (g *graph) dependents(name string) []*Node {
	var out []*Node

	for i := range g.nodes {
		if slices.Contains(g.nodes[i].Needs, name) {
			out = append(out, &g.nodes[i])
		}
	}

	return out
}

// needsDeep are the nodes n needs, through their needs too, deepest first.
func (g *graph) needsDeep(n *Node) []*Node {
	var out []*Node

	var walk func(n *Node)

	walk = func(n *Node) {
		for _, name := range n.Needs {
			need, ok := g.node(name)
			if !ok || slices.Contains(out, need) {
				continue
			}

			walk(need)
			out = append(out, need)
		}
	}

	walk(n)

	return out
}

// dependentsDeep are the nodes that need n, through their dependents too, the outermost first.
func (g *graph) dependentsDeep(n *Node) []*Node {
	var out []*Node

	var walk func(n *Node)

	walk = func(n *Node) {
		for _, d := range g.dependents(n.Name) {
			if slices.Contains(out, d) {
				continue
			}

			walk(d)
			out = append(out, d)
		}
	}

	walk(n)

	return out
}

// Needed is who needs each node: its own need, and each node that needs it while that one is needed.
func Needed(nodes []Node) map[string][]string {
	g := newGraph(nodes)
	out := map[string][]string{}

	for i := len(g.nodes) - 1; i >= 0; i-- {
		n := &g.nodes[i]
		need := slices.Clone(n.Need)

		for _, d := range g.dependents(n.Name) {
			if len(out[d.Name]) > 0 && !slices.Contains(need, d.Name) {
				need = append(need, d.Name)
			}
		}

		out[n.Name] = need
	}

	return out
}

func (n *Node) retryWait(now time.Time) bool {
	return n.Row.Error != "" && now.Sub(n.Row.TriedAt) < n.Power.Retry
}

// Moves are the moves to run now, in order: taps while a feature's switch is off, ignoring retry; with it on, a needed
// feature starts once its needs are up or start, an idle one stops once no dependent is up and keep holds nothing.
func Moves(nodes []Node, now time.Time) []Move {
	g := newGraph(nodes)
	needed := Needed(nodes)

	moves := g.taps()
	moves = append(moves, g.autoStarts(needed, now)...)
	moves = append(moves, g.autoStops(needed, now)...)

	return dedupe(moves)
}

// taps are the tapped moves: a start brings up each need first, a stop takes down each dependent first.
func (g *graph) taps() []Move {
	var moves []Move

	for i := range g.nodes {
		n := &g.nodes[i]
		if n.On || !n.Power.Managed() {
			continue
		}

		switch {
		case n.Row.Requested == VerbStart && !n.Up:
			moves = append(moves, tapMoves(n, VerbStart, g.needsDeep(n), false)...)
		case n.Row.Requested == VerbStop && n.Up:
			moves = append(moves, tapMoves(n, VerbStop, g.dependentsDeep(n), true)...)
		}
	}

	return moves
}

// tapMoves move each managed node of first whose up is not yet as the verb leaves it, then n itself.
func tapMoves(n *Node, verb string, first []*Node, up bool) []Move {
	var moves []Move

	for _, m := range first {
		if m.Power.Managed() && m.Up == up {
			moves = append(moves, Move{Feature: m.Name, Verb: verb, For: n.Name})
		}
	}

	return append(moves, Move{Feature: n.Name, Verb: verb})
}

func (g *graph) autoStarts(needed map[string][]string, now time.Time) []Move {
	var moves []Move

	starting := map[string]bool{}

	for i := range g.nodes {
		n := &g.nodes[i]
		if !n.On || !n.Power.Managed() || len(needed[n.Name]) == 0 || n.Up || n.retryWait(now) || !g.needsUp(n, starting) {
			continue
		}

		moves = append(moves, Move{Feature: n.Name, Verb: VerbStart})
		starting[n.Name] = true
	}

	return moves
}

// needsUp says every node n needs is up or starts in this pass.
func (g *graph) needsUp(n *Node, starting map[string]bool) bool {
	for _, name := range n.Needs {
		if need, ok := g.node(name); ok && !need.Up && !starting[name] {
			return false
		}
	}

	return true
}

func (g *graph) autoStops(needed map[string][]string, now time.Time) []Move {
	var moves []Move

	for i := len(g.nodes) - 1; i >= 0; i-- {
		n := &g.nodes[i]
		if n.On && n.Power.Managed() && len(needed[n.Name]) == 0 && n.idle(now) && !g.dependentUp(n) {
			moves = append(moves, Move{Feature: n.Name, Verb: VerbStop})
		}
	}

	return moves
}

// idle says the node is up, its keep holds nothing and its idle time passed out of a retry wait.
func (n *Node) idle(now time.Time) bool {
	return n.Up && !n.Kept && !n.Row.NeededAt.IsZero() && now.Sub(n.Row.NeededAt) >= n.Power.Idle && !n.retryWait(now)
}

// dependentUp says a managed node that needs n is up.
func (g *graph) dependentUp(n *Node) bool {
	return slices.ContainsFunc(g.dependents(n.Name), func(d *Node) bool { return d.Power.Managed() && d.Up })
}

// dedupe drops a move whose feature and verb an earlier one already makes.
func dedupe(moves []Move) []Move {
	var out []Move

	for _, m := range moves {
		if !slices.ContainsFunc(out, func(o Move) bool { return o.Feature == m.Feature && o.Verb == m.Verb }) {
			out = append(out, m)
		}
	}

	return out
}

// Exec runs argv with no shell and returns its output.
type Exec func(ctx context.Context, argv []string) ([]byte, error)

func execProc(ctx context.Context, argv []string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, ErrNoCommand
	}

	return proc.Output(ctx, argv[0], argv[1:]...)
}

// Units runs the power commands and the docker probes through Exec; Config is the docker section.
type Units struct {
	Config *Config
	Exec   Exec
}

// Run runs argv with no shell, bounded by ctx alone.
func (u *Units) Run(ctx context.Context, argv []string) ([]byte, error) { return u.run(ctx, argv) }

// Lines counts the lines argv printed.
func (u *Units) Lines(ctx context.Context, argv []string) (int, error) {
	out, err := u.probe(ctx, argv)
	if err != nil {
		return 0, err
	}

	n := 0

	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}

	return n, nil
}

// Apply runs the power's start or stop argv, then polls settled until it holds, all within start_wait.
func (u *Units) Apply(ctx context.Context, pw *Power, verb string, settled func(context.Context) bool) error {
	if !pw.Managed() {
		return ErrUnmanaged
	}

	if verb != VerbStart && verb != VerbStop {
		return fmt.Errorf("%w: verb %q", ErrConfig, verb)
	}

	ctx, cancel := context.WithTimeout(ctx, pw.StartWait)
	defer cancel()

	argv := pw.Stop
	if verb == VerbStart {
		argv = pw.Start
	}

	if _, err := u.run(ctx, argv); err != nil || settled == nil {
		return err
	}

	if err := until(ctx, poll(pw.StartWait), settled); err != nil {
		return fmt.Errorf("%w within %s", err, pw.StartWait)
	}

	return nil
}

func (u *Units) run(ctx context.Context, argv []string) ([]byte, error) {
	if u.Exec != nil {
		return u.Exec(ctx, argv)
	}

	return execProc(ctx, argv)
}

func (u *Units) probeWait() time.Duration {
	if u.Config == nil {
		return defaultProbeWait
	}

	return cmp.Or(u.Config.ProbeWait, defaultProbeWait)
}

func (u *Units) probe(ctx context.Context, argv []string) ([]byte, error) {
	pctx, cancel := context.WithTimeout(ctx, u.probeWait())
	defer cancel()

	return u.run(pctx, argv)
}

// poll is the pause between two reads while a feature comes up or goes down: two seconds, less for a short wait.
func poll(wait time.Duration) time.Duration {
	return max(min(pollEvery, wait/pollSlices), time.Millisecond)
}

// until polls ok until it holds or ctx ends.
func until(ctx context.Context, every time.Duration, ok func(context.Context) bool) error {
	t := time.NewTicker(every)
	defer t.Stop()

	for {
		if ok(ctx) {
			return nil
		}

		select {
		case <-ctx.Done():
			return ErrTimeout
		case <-t.C:
		}
	}
}

// Switch is a feature's auto switch.
type Switch struct {
	On bool
	By string
	At int64
}

// Row is a feature's stored fields.
type Row struct {
	Switch

	Feature   string
	WantedAt  time.Time
	NeededAt  time.Time
	TriedAt   time.Time
	Requested string
	Error     string
	// SleptAt is when patrol stopped the feature or found it down and unneeded; zero while it is up.
	SleptAt time.Time
}

// Store keeps each feature's switch and power fields in the database.
type Store struct {
	db *sql.DB
	// Now is the clock; nil: time.Now.
	Now func() time.Time
}

// NewStore reads and writes the power table of db.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Get is the feature's switch; it is off until someone turns it on.
func (s *Store) Get(ctx context.Context, feature string) (Switch, error) {
	var w Switch

	err := s.db.QueryRowContext(ctx, `SELECT "on", by, at FROM power WHERE feature = ?`, feature).Scan(&w.On, &w.By, &w.At)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return w, fmt.Errorf("power %s: %w", feature, err)
	}

	return w, nil
}

// On says the feature's switch is on; a failed read says off.
func (s *Store) On(ctx context.Context, feature string) bool {
	w, err := s.Get(ctx, feature)

	return err == nil && w.On
}

// Set turns the feature's switch on or off; by is who asked. Turning it on drops its pending tap and starts its idle clock.
func (s *Store) Set(ctx context.Context, feature string, on bool, by string) error {
	err := store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var was bool

		err := tx.QueryRowContext(ctx, `SELECT "on" FROM power WHERE feature = ?`, feature).Scan(&was)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read: %w", err)
		}

		now := s.now().Unix()

		_, err = tx.ExecContext(ctx, `INSERT INTO power (feature, "on", by, at) VALUES (?, ?, ?, ?)
			ON CONFLICT (feature) DO UPDATE SET "on" = excluded."on", by = excluded.by, at = excluded.at`, feature, on, by, now)
		if err != nil {
			return fmt.Errorf("write: %w", err)
		}

		if on && !was {
			_, err = tx.ExecContext(ctx, `UPDATE power SET needed_at = ?, requested = '' WHERE feature = ?`, now, feature)
			if err != nil {
				return fmt.Errorf("start clock: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("power %s: %w", feature, err)
	}

	return nil
}

// Want records that a command needs the feature now.
func (s *Store) Want(ctx context.Context, feature string) error {
	return s.write(ctx, feature, colWanted, s.now().Unix())
}

// Request records a tap's start or stop of the feature; it refuses one while the feature's switch is on.
func (s *Store) Request(ctx context.Context, feature, verb string) error {
	if verb != VerbStart && verb != VerbStop {
		return fmt.Errorf("%w: %s %s", ErrConfig, verb, feature)
	}

	sw, err := s.Get(ctx, feature)
	if err != nil {
		return err
	}

	if sw.On {
		return fmt.Errorf("%w: turn it off to start or stop %s by hand", ErrAuto, feature)
	}

	return s.write(ctx, feature, colRequested, verb)
}

// Need sets when the feature was last needed.
func (s *Store) Need(ctx context.Context, feature string, at time.Time) error {
	return s.write(ctx, feature, colNeeded, at.Unix())
}

// Clear drops the feature's pending tap.
func (s *Store) Clear(ctx context.Context, feature string) error {
	return s.write(ctx, feature, colRequested, "")
}

// Failed records a failed move of the feature.
func (s *Store) Failed(ctx context.Context, feature string, at time.Time, msg string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO power (feature, tried_at, error) VALUES (?, ?, ?)
		ON CONFLICT (feature) DO UPDATE SET tried_at = excluded.tried_at, error = excluded.error`,
		feature, at.Unix(), msg)
	if err != nil {
		return fmt.Errorf("power %s: %w", feature, err)
	}

	return nil
}

// Succeeded drops the feature's last error.
func (s *Store) Succeeded(ctx context.Context, feature string) error {
	return s.write(ctx, feature, colError, "")
}

// Slept records when patrol stopped the feature on purpose; a zero at clears it.
func (s *Store) Slept(ctx context.Context, feature string, at time.Time) error {
	var v int64
	if !at.IsZero() {
		v = at.Unix()
	}

	return s.write(ctx, feature, colSlept, v)
}

// Rows are the stored fields of the features; a feature with no row has zero ones.
func (s *Store) Rows(ctx context.Context, features []string) (map[string]Row, error) {
	out := make(map[string]Row, len(features))
	for _, f := range features {
		out[f] = Row{Feature: f}
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT feature, "on", by, at, wanted_at, needed_at, requested, tried_at, error, slept_at FROM power`)
	if err != nil {
		return nil, fmt.Errorf("power: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			r                            Row
			wanted, needed, tried, slept int64
		)

		if err = rows.Scan(&r.Feature, &r.On, &r.By, &r.At, &wanted, &needed, &r.Requested, &tried, &r.Error, &slept); err != nil {
			return nil, fmt.Errorf("power: %w", err)
		}

		if _, ok := out[r.Feature]; !ok {
			continue
		}

		r.WantedAt, r.NeededAt, r.TriedAt, r.SleptAt = unixOrZero(wanted), unixOrZero(needed), unixOrZero(tried), unixOrZero(slept)
		out[r.Feature] = r
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("power: %w", err)
	}

	return out, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}

	return time.Now()
}

// Columns of power a single write sets.
const (
	colWanted    = "wanted_at"
	colNeeded    = "needed_at"
	colRequested = "requested"
	colError     = "error"
	colSlept     = "slept_at"
)

// writeSQL is the upsert of one column.
func writeSQL(col string) string {
	switch col {
	case colWanted:
		return `INSERT INTO power (feature, wanted_at) VALUES (?, ?)
			ON CONFLICT (feature) DO UPDATE SET wanted_at = excluded.wanted_at`
	case colNeeded:
		return `INSERT INTO power (feature, needed_at) VALUES (?, ?)
			ON CONFLICT (feature) DO UPDATE SET needed_at = excluded.needed_at`
	case colRequested:
		return `INSERT INTO power (feature, requested) VALUES (?, ?)
			ON CONFLICT (feature) DO UPDATE SET requested = excluded.requested`
	case colSlept:
		return `INSERT INTO power (feature, slept_at) VALUES (?, ?)
			ON CONFLICT (feature) DO UPDATE SET slept_at = excluded.slept_at`
	}

	return `INSERT INTO power (feature, error) VALUES (?, ?)
		ON CONFLICT (feature) DO UPDATE SET error = excluded.error`
}

// write sets one column of the feature's row, made when missing.
func (s *Store) write(ctx context.Context, feature, col string, v any) error {
	if _, err := s.db.ExecContext(ctx, writeSQL(col), feature, v); err != nil {
		return fmt.Errorf("power %s: %w", feature, err)
	}

	return nil
}

func unixOrZero(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}

	return time.Unix(sec, 0)
}
