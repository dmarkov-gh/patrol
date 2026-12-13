package gate

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/config"
	"patrol/internal/kube"
	"patrol/internal/repocfg"
	"patrol/internal/secret"
)

type (
	Config struct {
		Make `yaml:"-"`

		// Prod are the kube contexts sessions may only read, none when there is no prod; Contexts the other ones they
		// may use; KubeGrants the classes by non-prod context; all come from rollouts.kube.clusters.
		Prod       []string            `yaml:"-"`
		Contexts   []string            `yaml:"-"`
		KubeGrants map[string][]string `yaml:"-"`

		MetricsPorts    []int    `yaml:"metrics_ports"    doc:"remote ports a prod port-forward may reach"`
		MetricsServices string   `yaml:"metrics_services" doc:"glob of the service names a prod port-forward may reach"`
		Gateways        []string `yaml:"gateways"         doc:"repo-relative commands, such as local/bin/db, that run plain like scripts/*"`
		DBGateway       string   `yaml:"db_gateway"       doc:"the gateway that reads a database"`
		Protected       []string `yaml:"protected"        doc:"file names a part's coder may not write, on top of the built-in ones"`

		// Repositories are the per-repo settings; their tasks.make.targets run through `patrol make` in that repo only.
		Repositories repocfg.Config `yaml:"-"`
	}

	// Make is the make section.
	Make struct {
		MakeTargets     []string            `yaml:"targets"      doc:"Makefile targets patrol make runs for a part's coder and checks step"`
		MakeAfterReview []string            `yaml:"after_review" doc:"targets that run the branch's code on the host, run after a part's review"`
		MakeOutputs     map[string][]string `yaml:"outputs"      doc:"paths a target's run copies back from the copy, by target"`
		MakeCaches      []string            `yaml:"caches"       doc:"git-ignored paths moved back from the copy after any target"`
		MakeFixes       []string            `yaml:"fixes"        doc:"targets whose edits to tracked files also come back"`
		MakeVars        []string            `yaml:"vars"         doc:"variable names patrol make T NAME=VALUE may pass"`

		MakeLong map[string]time.Duration `yaml:"long" doc:"targets a part's coder or checks step runs detached, each with its own timeout"`

		MakeSilence     time.Duration `yaml:"silence"      doc:"how long a make target may print nothing before it is stopped"`
		MakeLongWait    time.Duration `yaml:"long_wait"    doc:"how long a call waits for a detached long build before it hands the wait back"`
		MakeStopTimeout time.Duration `yaml:"stop_timeout" doc:"how long stopping a silent make run's processes and containers may take"`
	}

	// Call is one judged Bash tool call; Result is the one-line summary of what it printed, empty until it ran.
	Call struct {
		ID      int64  `json:"id"`
		At      int64  `json:"at"`
		Session string `json:"session"`
		Command string `json:"command"`
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
		Result  string `json:"result"`
		// TookMS is the hook's run time in ms; invalid for a row written before the column.
		TookMS sql.NullInt64 `json:"took_ms"`
		// Env is the session facts the call was judged with; nil for a row written before the column.
		Env *Snapshot `json:"env"`
	}

	Audit struct {
		db *sql.DB
	}

	// TookStat is the hook run times of one session's calls.
	TookStat struct {
		Session         string
		N               int
		MedianMS, P90MS int64
	}
)

// TookTotal names the last row of TookStats, over every session.
const TookTotal = "total"

const (
	percent   = 100
	medianPct = 50
	highPct   = 90
)

var (
	ErrConfig = errors.New("gate config")

	makeTarget = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	makeVar    = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// The waits of patrol make; the make section decodes over DefaultMake.
const (
	DefaultMakeSilence     = 8 * time.Minute
	DefaultMakeLongWait    = 9 * time.Minute
	DefaultMakeStopTimeout = 30 * time.Second
)

// DefaultMake is what the make section decodes over.
func DefaultMake() *Make {
	return &Make{MakeSilence: DefaultMakeSilence, MakeLongWait: DefaultMakeLongWait, MakeStopTimeout: DefaultMakeStopTimeout}
}

// DefaultConfig is what the gate section decodes over.
func DefaultConfig() *Config {
	return &Config{MetricsServices: DefaultMetricsServices, Protected: []string{".gitlab-ci.yml"}}
}

// NewConfig reads the gate, make and repositories sections with the kube contexts of k.
func NewConfig(p config.Parser, k *kube.Config) (*Config, error) {
	c, err := config.ReadOptional(p, "security:gate", DefaultConfig())
	if err != nil {
		return nil, err
	}

	m, err := config.ReadOptional(p, "tasks:make", DefaultMake())
	if err != nil {
		return nil, err
	}

	repos, err := config.ReadOptional(p, "repositories:repos", new(repocfg.Config))
	if err != nil {
		return nil, err
	}

	c.Make, c.Repositories = *m, *repos

	if err = c.validateMakeResults(); err != nil {
		return nil, fmt.Errorf("config make: %w", err)
	}

	c.Prod, c.Contexts, c.KubeGrants = k.Prod(), k.Other(), k.Grants()

	return c, nil
}

// Silence, LongWait and StopTimeout are the make waits, the defaults for a config that sets none.
func (c *Config) Silence() time.Duration { return cmp.Or(c.MakeSilence, DefaultMakeSilence) }

func (c *Config) LongWait() time.Duration { return cmp.Or(c.MakeLongWait, DefaultMakeLongWait) }

func (c *Config) StopTimeout() time.Duration {
	return cmp.Or(c.MakeStopTimeout, DefaultMakeStopTimeout)
}

// TargetsOf are the make targets `patrol make` runs in repo: tasks.make.targets and the repo's own.
func (c *Config) TargetsOf(repo string) []string {
	return slices.Concat(c.MakeTargets, c.Repositories.Of(repo).Make.Targets)
}

func (c *Config) Validate() error {
	if c.DBGateway != "" && !slices.Contains(c.Gateways, c.DBGateway) {
		c.Gateways = append(c.Gateways, c.DBGateway)
	}

	if err := c.validateMetrics(); err != nil {
		return err
	}

	if i := slices.IndexFunc(c.Protected, func(n string) bool { return n == "" || strings.ContainsAny(n, "/*?[") }); i >= 0 {
		return fmt.Errorf("%w: protected: %q is not a plain file name", ErrConfig, c.Protected[i])
	}

	return c.validateCommands()
}

func (c *Make) Validate() error { return c.validateMake() }

func (c *Make) validateMake() error {
	if i := slices.IndexFunc(c.MakeTargets, func(t string) bool { return !makeTarget.MatchString(t) }); i >= 0 {
		return fmt.Errorf("%w: targets: %q is not a plain target name", ErrConfig, c.MakeTargets[i])
	}

	if i := slices.IndexFunc(c.MakeAfterReview, func(t string) bool { return !makeTarget.MatchString(t) }); i >= 0 {
		return fmt.Errorf("%w: after_review: %q is not a plain target name", ErrConfig, c.MakeAfterReview[i])
	}

	if i := slices.IndexFunc(c.MakeVars, badMakeVar); i >= 0 {
		return fmt.Errorf("%w: vars: %q is not a plain variable name", ErrConfig, c.MakeVars[i])
	}

	return nil
}

// badMakeVar: n is no plain upper-case name, or one that steers make or the docker shim.
func badMakeVar(n string) bool {
	return !makeVar.MatchString(n) || strings.HasPrefix(n, "PATROL_MAKE_") ||
		slices.Contains([]string{"SHELL", "MAKEFLAGS", "MAKEFILES", "MAKE", "PATH"}, n)
}

// validateMakeResults checks fixes and outputs name make targets of patrol, a repo's own included.
func (c *Config) validateMakeResults() error {
	isTarget := func(t string) bool {
		return slices.Contains(c.MakeTargets, t) || slices.Contains(c.MakeAfterReview, t) || slices.Contains(c.Repositories.Targets(), t)
	}

	if i := slices.IndexFunc(c.MakeFixes, func(t string) bool { return !isTarget(t) }); i >= 0 {
		return fmt.Errorf("%w: fixes: %q is not a make target of patrol", ErrConfig, c.MakeFixes[i])
	}

	for target, outs := range c.MakeOutputs {
		if !isTarget(target) {
			return fmt.Errorf("%w: outputs: %q is not a make target of patrol", ErrConfig, target)
		}

		for _, o := range outs {
			if badMakePath(o) {
				return fmt.Errorf("%w: outputs: %q is not a clean worktree-relative path", ErrConfig, o)
			}
		}
	}

	for _, p := range c.MakeCaches {
		if badMakePath(p) {
			return fmt.Errorf("%w: caches: %q is not a clean worktree-relative path", ErrConfig, p)
		}
	}

	return c.validateMakeLong(isTarget)
}

// validateMakeLong refuses a long target also in fixes: its copied-back edits would change the tree its join reads.
func (c *Config) validateMakeLong(isTarget func(string) bool) error {
	if c.MakeSilence < 0 || c.MakeLongWait < 0 || c.MakeStopTimeout < 0 {
		return fmt.Errorf("%w: silence, long_wait and stop_timeout may not be negative", ErrConfig)
	}

	for _, target := range slices.Sorted(maps.Keys(c.MakeLong)) {
		switch {
		case !isTarget(target):
			return fmt.Errorf("%w: long: %q is not a make target of patrol", ErrConfig, target)
		case c.MakeLong[target] <= 0:
			return fmt.Errorf("%w: long: %q needs a timeout above 0", ErrConfig, target)
		case slices.Contains(c.MakeFixes, target):
			return fmt.Errorf("%w: long: %q is also in fixes", ErrConfig, target)
		}
	}

	return nil
}

func badMakePath(p string) bool {
	return p == "" || !filepath.IsLocal(p) || filepath.Clean(p) != p
}

func (c *Config) validateCommands() error {
	if err := c.validateMake(); err != nil {
		return err
	}

	if err := c.validateMakeResults(); err != nil {
		return err
	}

	for _, g := range c.Gateways {
		if !filepath.IsLocal(g) || filepath.Clean(g) != g || !strings.HasPrefix(g, "local/bin/") {
			return fmt.Errorf("%w: gateways: %q is not a clean path under local/bin/", ErrConfig, g)
		}
	}

	return nil
}

func (c *Config) validateMetrics() error {
	c.MetricsServices = cmp.Or(c.MetricsServices, DefaultMetricsServices)

	if strings.Trim(c.MetricsServices, "*") == "" {
		return fmt.Errorf("%w: metrics_services %q reaches every service", ErrConfig, c.MetricsServices)
	}

	if _, err := path.Match(c.MetricsServices, ""); err != nil {
		return fmt.Errorf("%w: metrics_services: %w", ErrConfig, err)
	}

	return nil
}

func NewAudit(db *sql.DB) *Audit { return &Audit{db: db} }

// StaleCalls counts the call rows before the unix time PruneCalls drops.
func StaleCalls(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	var n int64

	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM call WHERE at < ?`, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count calls: %w", err)
	}

	return n, nil
}

// PruneCalls drops the call rows before the unix time and returns how many.
func PruneCalls(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM call WHERE at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("prune calls: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune calls: %w", err)
	}

	return n, nil
}

// Record keeps the call; a command, reason or result that looks like a secret is stored as [redacted].
func (a *Audit) Record(ctx context.Context, c Call) error { //nolint:gocritic // satisfies Recorder
	var env []byte

	if c.Env != nil {
		var err error
		if env, err = json.Marshal(c.Env); err != nil {
			return fmt.Errorf("record call: %w", err)
		}
	}

	_, err := a.db.ExecContext(ctx, `INSERT INTO call (at, session, command, verdict, reason, result, took_ms, env)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, c.At, c.Session, secret.Mask(c.Command), c.Verdict, secret.Mask(c.Reason),
		secret.Mask(c.Result), c.TookMS, string(env))
	if err != nil {
		return fmt.Errorf("record call: %w", err)
	}

	return nil
}

// Answer sets result on the newest call of the session with this command that has none and was not refused.
func (a *Audit) Answer(ctx context.Context, session, command, result string) error {
	_, err := a.db.ExecContext(ctx, `UPDATE call SET result = ? WHERE id = (SELECT id FROM call
		WHERE session = ? AND command = ? AND result = '' AND verdict <> ? ORDER BY id DESC LIMIT 1)`,
		secret.Mask(result), session, secret.Mask(command), Deny)
	if err != nil {
		return fmt.Errorf("answer call: %w", err)
	}

	return nil
}

const (
	resultMax  = 120
	noOutput   = "no output"
	patrolBin  = "patrol"
	patrolPrev = "patrol.prev"  // the build a reload keeps beside bin/patrol
	patrolNext = "patrol.next." // the build a waiting reload keeps beside bin/patrol
	// patrolPreview is preview.FixtureBin's name, a whole patrol with the preview's fixtures.
	patrolPreview = "patrol-preview"
	patrolBase    = "patrol-base" // preview.BaseBin's name, the same binary of a lane's base
	verbList      = "list"
	verbFind      = "find"
	verbShow      = "show"
	filterOpen    = "open"
	stateField    = 2
)

// Summary is one line on what a patrol command printed: a listing as counts, else the first non-empty line of stdout or stderr.
func Summary(command, stdout, stderr string) string {
	if s := listing(command, stdout); s != "" {
		return s
	}

	for _, out := range []string{stdout, stderr} {
		for line := range strings.SplitSeq(out, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				return capRunes(line, resultMax)
			}
		}
	}

	return noOutput
}

// listing counts the issue lines of `issue list|find` by state word, the total under the filter's name.
func listing(command, stdout string) string {
	label := issueListLabel(command)
	if label == "" {
		return ""
	}

	n := map[string]int{}

	for line := range strings.SplitSeq(stdout, "\n") {
		if w := strings.Fields(line); len(w) > stateField && strings.HasPrefix(w[0], "#") {
			n[""]++
			n[w[stateField]]++
		}
	}

	if n[""] == 0 {
		return ""
	}

	parts := []string{fmt.Sprintf("%d %s", n[""], label)}

	for _, state := range []string{"working", "asking"} {
		if n[state] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[state], state))
		}
	}

	return strings.Join(parts, " · ")
}

// issueListLabel names the total of an `issue list|find` call, empty for any other command.
func issueListLabel(command string) string {
	f := strings.Fields(command)
	if i := slices.IndexFunc(f, func(w string) bool { return path.Base(w) == patrolBin }); i >= 0 {
		f = f[i+1:]
	}

	if len(f) < 2 || f[0] != wordIssue || (f[1] != verbList && f[1] != verbFind) {
		return ""
	}

	if f[1] == verbFind {
		return "found"
	}

	for _, w := range f[2:] {
		if w == "all" || w == "closed" {
			return w
		}
	}

	return filterOpen
}

func capRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}

	return s
}

// Refused are the calls with the ids and verdict Deny, in the order asked; an id with no such call is left out.
func (a *Audit) Refused(ctx context.Context, ids []int64) ([]Call, error) {
	out := make([]Call, 0, len(ids))

	for _, id := range ids {
		c, err := scanCall(a.db.QueryRowContext(ctx, `SELECT `+callColumns+` FROM call WHERE id = ? AND verdict = ?`, id, Deny))

		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, fmt.Errorf("read refused call %d: %w", id, err)
		default:
			out = append(out, c)
		}
	}

	return out, nil
}

// TookStats are the run times of the measured calls since the unix time, by session name, then TookTotal; none without such a call.
func (a *Audit) TookStats(ctx context.Context, sinceUnix int64) ([]TookStat, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT session, took_ms FROM call
		WHERE at >= ? AND took_ms IS NOT NULL ORDER BY took_ms`, sinceUnix)
	if err != nil {
		return nil, fmt.Errorf("read call times: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var all []int64

	bySession := map[string][]int64{}

	for rows.Next() {
		var (
			session string
			ms      int64
		)

		if err = rows.Scan(&session, &ms); err != nil {
			return nil, fmt.Errorf("scan call time: %w", err)
		}

		all = append(all, ms)
		bySession[session] = append(bySession[session], ms)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read call times: %w", err)
	}

	if len(all) == 0 {
		return nil, nil
	}

	stats := make([]TookStat, 0, len(bySession)+1)

	for _, s := range slices.Sorted(maps.Keys(bySession)) {
		stats = append(stats, tookStat(s, bySession[s]))
	}

	return append(stats, tookStat(TookTotal, all)), nil
}

// tookStat takes nearest-rank percentiles of ms, sorted ascending and not empty.
func tookStat(session string, ms []int64) TookStat {
	rank := func(p int) int64 { return ms[(len(ms)*p+percent-1)/percent-1] }

	return TookStat{Session: session, N: len(ms), MedianMS: rank(medianPct), P90MS: rank(highPct)}
}

// List is the last n calls, newest first; verdict "" takes every one, else only those with that verdict.
func (a *Audit) List(ctx context.Context, verdict string, n int) ([]Call, error) {
	return a.ListBy(ctx, verdict, "", "", n)
}

// ListBy is List narrowed to the session named exactly, and to the sessions whose name starts with prefix; "" takes all.
func (a *Audit) ListBy(ctx context.Context, verdict, session, prefix string, n int) ([]Call, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT `+callColumns+` FROM call
		WHERE (? = '' OR verdict = ?) AND (? = '' OR session = ?) AND (? = '' OR substr(session, 1, length(?)) = ?)
		ORDER BY id DESC LIMIT ?`, verdict, verdict, session, session, prefix, prefix, prefix, n)
	if err != nil {
		return nil, fmt.Errorf("list calls: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var calls []Call

	for rows.Next() {
		c, serr := scanCall(rows)
		if serr != nil {
			return nil, fmt.Errorf("list calls: %w", serr)
		}

		calls = append(calls, c)
	}

	if rerr := rows.Err(); rerr != nil {
		return calls, fmt.Errorf("read audit calls: %w", rerr)
	}

	return calls, nil
}

const callColumns = "id, at, session, command, verdict, reason, result, took_ms, env"

// scanCall reads a row of callColumns; an empty env leaves Env nil.
func scanCall(row interface{ Scan(dest ...any) error }) (Call, error) {
	var (
		c   Call
		env string
	)

	if err := row.Scan(&c.ID, &c.At, &c.Session, &c.Command, &c.Verdict, &c.Reason, &c.Result, &c.TookMS, &env); err != nil {
		return c, fmt.Errorf("scan: %w", err)
	}

	if env != "" {
		c.Env = new(Snapshot)
		if err := json.Unmarshal([]byte(env), c.Env); err != nil {
			return c, fmt.Errorf("call %d env: %w", c.ID, err)
		}
	}

	return c, nil
}
