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
	"patrol/internal/store"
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
		Gateways        []string `yaml:"gateways"         doc:"repo-relative commands, such as local/bin/logs, that run plain like scripts/*"`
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

	// Call is one judged Bash tool call or one finished MCP call, which has no verdict; Result is the one-line summary of
	// what a patrol command printed.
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
		Env       *Snapshot `json:"env"`
		Tool      string    `json:"tool"`
		ToolUseID string    `json:"tool_use_id"`
		// Status is empty for a call with no outcome, else as Outcome's.
		Status      string        `json:"status"`
		ExitCode    sql.NullInt64 `json:"exit_code"`
		RunMS       sql.NullInt64 `json:"run_ms"`
		OutputBytes sql.NullInt64 `json:"output_bytes"`
		// InputBytes is the size of an MCP call's input; invalid for a Bash call.
		InputBytes sql.NullInt64 `json:"input_bytes"`
		// Kind and Target are empty for a row written before the columns and for a call that is not Bash.
		Kind   string `json:"kind"`
		Target string `json:"target"`
	}

	// CallFilter narrows ListBy, Page and Count; an empty field takes every call.
	CallFilter struct {
		Verdict, Session string
		Sessions         []string // one of them; nil takes every session, an empty list none
		Prefix           string   // the session name starts with it
		Kind, Target     string
		Status           string                    // an Outcome status, or StatusUnknown
		Text             string                    // the command holds it
		From, To         int64                     // unix, To exclusive
		Who              func(session string) bool // ListBy alone reads it
	}

	// CallCursor is a call's place in Page's order; the zero one is above the newest.
	CallCursor struct{ At, ID int64 }

	// Outcome is how a call ended: Status is one of the Status constants.
	Outcome struct {
		Status      string
		ExitCode    sql.NullInt64
		RunMS       sql.NullInt64
		OutputBytes sql.NullInt64
		Result      string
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

// The statuses of an Outcome.
const (
	StatusOK          = "ok"
	StatusFailed      = "failed"
	StatusInterrupted = "interrupted"
	StatusBackground  = "background"
)

// StatusUnknown filters for the calls not denied that have no outcome.
const StatusUnknown = "unknown"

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

	command, target := secret.Mask(c.Command), secret.Mask(c.Target)
	if command == secret.Redacted {
		target = ""
	}

	_, err := a.db.ExecContext(ctx, `INSERT INTO call (at, session, command, verdict, reason, result, took_ms, env, tool, tool_use_id,
		status, run_ms, input_bytes, kind, target) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.At, c.Session, command,
		c.Verdict, secret.Mask(c.Reason), secret.Mask(c.Result), c.TookMS, string(env), cmp.Or(c.Tool, toolBash), c.ToolUseID,
		c.Status, c.RunMS, c.InputBytes, c.Kind, target)
	if err != nil {
		return fmt.Errorf("record call: %w", err)
	}

	return nil
}

// Answer sets the outcome on the session's call with this tool use id, unless it was refused.
func (a *Audit) Answer(ctx context.Context, session, toolUseID string, o *Outcome) error {
	if toolUseID == "" {
		return nil
	}

	// `tool_use_id <> ''` lets SQLite use the partial index.
	_, err := a.db.ExecContext(ctx, `UPDATE call SET status = ?, exit_code = ?, run_ms = ?, output_bytes = ?, result = ?
		WHERE tool_use_id = ? AND tool_use_id <> '' AND session = ? AND verdict <> ?`,
		o.Status, o.ExitCode, o.RunMS, o.OutputBytes, secret.Mask(o.Result), toolUseID, session, Deny)
	if err != nil {
		return fmt.Errorf("answer call: %w", err)
	}

	return nil
}

const (
	toolBash   = "Bash"
	resultMax  = 120
	noOutput   = "no output"
	patrolBin  = "patrol"
	patrolPrev = "patrol.prev"  // the build a reload keeps beside bin/patrol
	patrolNext = "patrol.next." // the build a waiting reload keeps beside bin/patrol
	// patrolPreview is preview.FixtureBin's name, a whole patrol with the preview's fixtures.
	patrolPreview = "patrol-preview"
	patrolBase    = "patrol-base" // preview.BaseBin's name, the same binary of a lane's base
	// patrolLanded is preview.LandedBaseBin's name, the same binary of the commit before a land.
	patrolLanded = "patrol-landed"
	// BaseBinPrefix starts the name of a build of main kept in bin, its commit after it.
	BaseBinPrefix = "patrol.base."
	verbList      = "list"
	verbFind      = "find"
	verbShow      = "show"
	wordDB        = "db"
	filterOpen    = "open"
	stateField    = 2
)

// Summary is one line on what a patrol command printed: a listing as counts, else the first non-empty line of stdout or
// stderr; "" for `patrol db`, whose rows are data.
func Summary(command, stdout, stderr string) string {
	if w := patrolWords(command); len(w) > 0 && w[0] == wordDB {
		return ""
	}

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

// patrolWords are the words of command after the patrol binary, all of them without one.
func patrolWords(command string) []string {
	f := strings.Fields(command)
	if i := slices.IndexFunc(f, func(w string) bool { return path.Base(w) == patrolBin }); i >= 0 {
		f = f[i+1:]
	}

	return f
}

// issueListLabel names the total of an `issue list|find` call, empty for any other command.
func issueListLabel(command string) string {
	f := patrolWords(command)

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
	return a.ListBy(ctx, CallFilter{Verdict: verdict}, n)
}

// ListBy is the last n calls that match every set field of f, newest first.
func (a *Audit) ListBy(ctx context.Context, f CallFilter, n int) ([]Call, error) { //nolint:gocritic // a value, as a literal
	where, args, err := f.where()
	if err != nil {
		return nil, err
	}

	//nolint:gosec // where joins literal conditions, its values are named arguments
	rows, err := a.db.QueryContext(ctx, `SELECT `+callColumns+` FROM call`+where+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("list calls: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var calls []Call

	for len(calls) < n && rows.Next() {
		c, serr := scanCall(rows)
		if serr != nil {
			return nil, fmt.Errorf("list calls: %w", serr)
		}

		if f.Who == nil || f.Who(c.Session) {
			calls = append(calls, c)
		}
	}

	if rerr := rows.Err(); rerr != nil {
		return calls, fmt.Errorf("read audit calls: %w", rerr)
	}

	return calls, nil
}

// where is the WHERE clause of the set fields but Who, empty for none, with its named arguments.
func (f *CallFilter) where() (clause string, args []any, err error) {
	var conds []string

	add := func(cond, name string, v any) {
		conds = append(conds, cond)
		args = append(args, sql.Named(name, v))
	}

	match := func(cond, name, value string) {
		if value != "" {
			add(cond, name, value)
		}
	}

	match("verdict = @verdict", "verdict", f.Verdict)
	match("session = @session", "session", f.Session)
	match("substr(session, 1, length(@prefix)) = @prefix", "prefix", f.Prefix)
	match("kind = @kind", "kind", f.Kind)
	match("target = @target", "target", f.Target)
	match("instr(command, @text) > 0", "text", f.Text)

	switch f.Status {
	case "":
	case StatusUnknown:
		add("status = '' AND verdict <> @deny", "deny", Deny)
	default:
		add("status = @status", "status", f.Status)
	}

	if f.Sessions != nil {
		names, merr := json.Marshal(f.Sessions)
		if merr != nil {
			return "", nil, fmt.Errorf("list calls: %w", merr)
		}

		add("session IN (SELECT value FROM json_each(@sessions))", "sessions", string(names))
	}

	if f.From != 0 {
		add("at >= @from", "from", f.From)
	}

	if f.To != 0 {
		add("at < @to", "to", f.To)
	}

	if len(conds) == 0 {
		return "", nil, nil
	}

	return " WHERE " + strings.Join(conds, " AND "), args, nil
}

// Page is the newest n calls of f below before, by time then id.
func (a *Audit) Page(ctx context.Context, f *CallFilter, before CallCursor, n int) ([]Call, error) {
	where, args, err := f.where()
	if err != nil {
		return nil, err
	}

	if before != (CallCursor{}) {
		below := "(at, id) < (@before_at, @before_id)"
		if where == "" {
			where = " WHERE " + below
		} else {
			where += " AND " + below
		}

		args = append(args, sql.Named("before_at", before.At), sql.Named("before_id", before.ID))
	}

	// The index alone picks the ids, so a rare filter reads no other row of the table.
	calls, err := store.All(ctx, a.db, func(s store.Scanner) (Call, error) { return scanCall(s) },
		`SELECT `+callColumns+` FROM call WHERE id IN (SELECT id FROM call INDEXED BY call_page`+where+
			` ORDER BY at DESC, id DESC LIMIT @n) ORDER BY at DESC, id DESC`, append(args, sql.Named("n", n))...)
	if err != nil {
		return nil, fmt.Errorf("page calls: %w", err)
	}

	return calls, nil
}

// Count is the number of calls of f.
func (a *Audit) Count(ctx context.Context, f *CallFilter) (int, error) {
	where, args, err := f.where()
	if err != nil {
		return 0, err
	}

	var n int

	if err = a.db.QueryRowContext(ctx, `SELECT count(*) FROM call INDEXED BY call_page`+where, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count calls: %w", err)
	}

	return n, nil
}

// Sessions are the distinct session names of the calls, sorted; the calls of no session give "".
func (a *Audit) Sessions(ctx context.Context) ([]string, error) {
	// One index seek per name; DISTINCT would read every row.
	names, err := store.All(ctx, a.db, func(s store.Scanner) (string, error) {
		var name string

		err := s.Scan(&name)

		return name, err
	}, `WITH RECURSIVE names (name) AS (
			SELECT min(session) FROM call
			UNION ALL
			SELECT (SELECT min(session) FROM call WHERE session > name) FROM names WHERE name IS NOT NULL
		) SELECT name FROM names WHERE name IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("call sessions: %w", err)
	}

	return names, nil
}

const callColumns = "id, at, session, command, verdict, reason, result, took_ms, env, " +
	"tool, tool_use_id, status, exit_code, run_ms, output_bytes, input_bytes, kind, target"

// scanCall reads a row of callColumns; an empty env leaves Env nil.
func scanCall(row interface{ Scan(dest ...any) error }) (Call, error) {
	var (
		c   Call
		env string
	)

	if err := row.Scan(&c.ID, &c.At, &c.Session, &c.Command, &c.Verdict, &c.Reason, &c.Result, &c.TookMS, &env,
		&c.Tool, &c.ToolUseID, &c.Status, &c.ExitCode, &c.RunMS, &c.OutputBytes, &c.InputBytes,
		&c.Kind, &c.Target); err != nil {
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
