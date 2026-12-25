package devkube

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/proc"
)

const (
	waitTimeout = "--timeout=180s"
	// DefaultTail is how many log lines `devkube logs` shows unless asked for fewer.
	DefaultTail = 200
	// MaxTail is the most log lines `devkube logs` shows.
	MaxTail = 2000
	// DefaultSince is how far back `devkube logs` reads unless asked for less.
	DefaultSince = "5m"
	sqlTimeout   = "30s"
	psqlFile     = "-f"
	maxPort      = 65535
)

var (
	kubeName   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)
	kubeCtx    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@:/-]*$`)
	sinceValue = regexp.MustCompile(`^[1-9]\d{0,3}[smh]$`)
	pgName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,62}$`)

	// sqlDeny is the db gateway's deny list; the keywords of a write are matched on the code, not the values.
	sqlDeny = regexp.MustCompile(`read[\s_]+write|transaction_read_only|set_config|characteristics|program|lo_(export|import)|` +
		`pg_(read|write|ls)_|pg_(cancel|terminate)_backend|pg_reload_conf|pg_rotate_logfile|pg_switch_wal|pg_promote|` +
		`pg_create_restore_point|pg_log_backend_memory_contexts|pg_stat_reset|pg_stat_statements_reset|query_to_xml|dblink|` +
		`(^|[^a-z0-9_])ts_(stat|rewrite)|(^|[^a-z0-9_])(copy|commit|rollback|abort|begin|savepoint)([^a-z0-9_]|$)`)
	sqlWrite = regexp.MustCompile(`(^|[^a-z0-9_])(insert|update|delete|truncate|drop|alter|create|grant|revoke|vacuum|reindex|` +
		`cluster|refresh|set|reset|do|call|lock|notify|listen|merge|prepare|execute|discard|into)([^a-z0-9_]|$)`)
)

func kubeBase(kctx, ns string) ([]string, error) {
	if !kubeCtx.MatchString(kctx) {
		return nil, bad("kube context", kctx)
	}

	if !kubeName.MatchString(ns) {
		return nil, bad("namespace", ns)
	}

	return []string{"kubectl", "--context=" + kctx, "--namespace=" + ns}, nil
}

// NamespaceArgv is the argv that prints the phase and creation time of namespace ns of the kube context.
func NamespaceArgv(kctx, ns string) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	return append(argv[:len(argv)-1], "get", "namespace", ns, "-o", "jsonpath={.status.phase} {.metadata.creationTimestamp}"), nil
}

// NamespaceState is what the cluster says of a namespace; the zero value is an absent one.
type NamespaceState struct {
	Exists, Terminating bool
	Created             string
}

// ParseNamespace reads the output of NamespaceArgv.
func ParseNamespace(out string) NamespaceState {
	f := strings.Fields(out)
	if len(f) == 0 {
		return NamespaceState{}
	}

	s := NamespaceState{Exists: true, Terminating: f[0] == "Terminating"}
	if len(f) > 1 {
		s.Created = f[1]
	}

	return s
}

// ExistsArgv is the argv that prints the name of deployment svc of the namespace, and nothing when it is absent.
func ExistsArgv(kctx, ns, svc string) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	if !kubeName.MatchString(svc) {
		return nil, bad("service", svc)
	}

	return append(argv, "get", "deploy/"+svc, "--ignore-not-found", "-o", "name"), nil
}

// WaitArgv is the argv that waits until deployment svc of the namespace is rolled out, or every deployment is available
// when svc is empty.
func WaitArgv(kctx, ns, svc string) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	if svc == "" {
		return append(argv, "wait", "--for=condition=Available", "deploy", "--all", waitTimeout), nil
	}

	if !kubeName.MatchString(svc) {
		return nil, bad("service", svc)
	}

	return append(argv, "rollout", "status", "deploy/"+svc, waitTimeout), nil
}

// LogsArgv is the argv that reads the last tail lines of deployment svc, or of job svc when job is set, from the last
// since (like 5m); zero values take the defaults.
func LogsArgv(kctx, ns, svc, since string, tail int, job bool) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	if !kubeName.MatchString(svc) {
		return nil, bad("service", svc)
	}

	if since == "" {
		since = DefaultSince
	}

	if !sinceValue.MatchString(since) {
		return nil, bad("since", since)
	}

	if tail == 0 {
		tail = DefaultTail
	}

	if tail < 0 || tail > MaxTail {
		return nil, fmt.Errorf("%w (allowed: 1-%d)", bad("tail", strconv.Itoa(tail)), MaxTail)
	}

	kind := "deploy/"
	if job {
		kind = "job/"
	}

	return append(argv, "logs", kind+svc, "--since="+since, "--tail="+strconv.Itoa(tail)), nil
}

// JobsArgv is the argv that lists the jobs of the namespace as JSON.
func JobsArgv(kctx, ns string) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	return append(argv, "get", "jobs", "-o", "json"), nil
}

// DeleteJobsArgv is the argv that deletes the jobs of a kind- namespace and waits until they are gone.
func DeleteJobsArgv(kctx, ns string, jobs []string) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	if !strings.HasPrefix(kctx, "kind-") {
		return nil, bad("kube context", kctx)
	}

	if len(jobs) == 0 {
		return nil, bad("jobs", "none")
	}

	argv = append(argv, "delete", "job")

	for _, j := range jobs {
		if !kubeName.MatchString(j) {
			return nil, bad("job", j)
		}

		argv = append(argv, j)
	}

	return append(argv, "--ignore-not-found", "--wait=true", waitTimeout), nil
}

// FailedMigrations are the names of the failed `-migrations` jobs in the JSON of JobsArgv.
func FailedMigrations(jobsJSON []byte) ([]string, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}

	if err := json.Unmarshal(jobsJSON, &list); err != nil {
		return nil, fmt.Errorf("read the jobs list: %w", err)
	}

	var out []string

	for i := range list.Items {
		j := &list.Items[i]
		if !strings.HasSuffix(j.Metadata.Name, "-migrations") {
			continue
		}

		for _, c := range j.Status.Conditions {
			if c.Type == "Failed" && c.Status == "True" {
				out = append(out, j.Metadata.Name)

				break
			}
		}
	}

	return out, nil
}

// ForwardArgv is the argv that forwards the loopback ports local to the remote ports of Kubernetes service svc.
func ForwardArgv(kctx, ns, svc string, local, remote []int) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	if !kubeName.MatchString(svc) {
		return nil, bad("service", svc)
	}

	if len(local) == 0 || len(local) != len(remote) {
		return nil, bad("ports", fmt.Sprint(local, remote))
	}

	argv = append(argv, "port-forward", "--address", "127.0.0.1", "svc/"+svc)

	for i := range local {
		if remote[i] < 1 || remote[i] > maxPort || local[i] < 1 || local[i] > maxPort {
			return nil, bad("port", fmt.Sprint(local[i], remote[i]))
		}

		argv = append(argv, strconv.Itoa(local[i])+":"+strconv.Itoa(remote[i]))
	}

	return argv, nil
}

// FreePorts picks n distinct loopback ports in the configured range that nothing listens on.
func (c *Config) FreePorts(ctx context.Context, n int) ([]int, error) {
	size := c.Ports.Last - c.Ports.First + 1
	start := rand.IntN(size) //nolint:gosec // spreads concurrent steps over the range

	var (
		out []int
		lc  net.ListenConfig
	)

	for k := range size {
		p := c.Ports.First + (start+k)%size

		l, err := lc.Listen(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err != nil {
			continue
		}

		_ = l.Close()

		out = append(out, p)
		if len(out) == n {
			return out, nil
		}
	}

	return nil, fmt.Errorf("%w: no %d free ports in %s", ErrArg, n, c.Ports)
}

// SQLArgv is the argv that runs psql on deployment deploy: read-only on SQLInput, or script as `-c` with write (kind- only).
func SQLArgv(kctx, ns, deploy, db, user, script string, write bool) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	if write && !strings.HasPrefix(kctx, "kind-") {
		return nil, bad("kube context", kctx)
	}

	if !kubeName.MatchString(deploy) {
		return nil, bad("deployment", deploy)
	}

	for _, v := range []string{db, user} {
		if !pgName.MatchString(v) {
			return nil, bad("database or user", v)
		}
	}

	opts := "-c default_transaction_read_only=on -c standard_conforming_strings=on -c statement_timeout=" + sqlTimeout
	tail := []string{psqlFile, "-"}

	if write {
		opts = "-c standard_conforming_strings=on -c statement_timeout=" + sqlTimeout
		tail = []string{"-c", script}
	}

	argv = append(argv, "exec", "-i", "deploy/"+deploy, "--", "env", "PGOPTIONS="+opts,
		"psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-A", "-F", "\t", "-P", "footer=off", "-U", user, "-d", db)

	return append(argv, tail...), nil
}

// ExecArgv is the argv that runs cmd in a pod of deployment deploy, without a shell (kind- only); stdin passes it in.
func ExecArgv(kctx, ns, deploy string, cmd []string, stdin bool) ([]string, error) {
	return podArgv(kctx, ns, deploy, cmd, nil, stdin)
}

// RedisArgv is the argv that runs redis-cli with cmd on deployment deploy (kind- only); CheckRedis vets cmd.
func RedisArgv(kctx, ns, deploy string, cmd []string) ([]string, error) {
	if err := CheckRedis(cmd); err != nil {
		return nil, err
	}

	return podArgv(kctx, ns, deploy, cmd, []string{"redis-cli"}, false)
}

func podArgv(kctx, ns, deploy string, cmd, prefix []string, stdin bool) ([]string, error) {
	argv, err := kubeBase(kctx, ns)
	if err != nil {
		return nil, err
	}

	switch {
	case !strings.HasPrefix(kctx, "kind-"):
		return nil, bad("kube context", kctx)
	case !kubeName.MatchString(deploy):
		return nil, bad("deployment", deploy)
	case len(cmd) == 0 || cmd[0] == "":
		return nil, bad("command", "empty")
	}

	argv = append(argv, "exec")
	if stdin {
		argv = append(argv, "-i")
	}

	argv = append(argv, "deploy/"+deploy, "--")

	return append(append(argv, prefix...), cmd...), nil
}

// redisDeny are the redis commands CheckRedis refuses: they wipe or reconfigure the server, or block the call.
func redisDeny() []string {
	return strings.Fields("flushall flushdb config shutdown debug replicaof slaveof module acl save bgsave " +
		"bgrewriteaof migrate monitor subscribe psubscribe blpop brpop eval evalsha eval_ro evalsha_ro fcall fcall_ro script function")
}

// CheckRedis refuses an empty cmd, a first word starting with `-` (a redis-cli option) and one, in any case, that
// wipes, reconfigures, runs a script or blocks.
func CheckRedis(cmd []string) error {
	if len(cmd) == 0 || strings.TrimSpace(cmd[0]) == "" {
		return bad("redis command", "empty")
	}

	if strings.HasPrefix(strings.TrimSpace(cmd[0]), "-") {
		return bad("redis command", "redis-cli options are not allowed")
	}

	if word := strings.ToLower(strings.TrimSpace(cmd[0])); slices.Contains(redisDeny(), word) {
		return bad("redis command", word+" is not allowed")
	}

	return nil
}

// DBDefault is the database and user of deployment deploy: its name before `-postgres`, else postgres.
func DBDefault(deploy string) string {
	if name, ok := strings.CutSuffix(deploy, "-postgres"); ok && name != "" {
		return name
	}

	return "postgres"
}

// SQLInput is the stdin of the read-only SQLArgv for an accepted statement: a READ ONLY transaction.
func SQLInput(sql string) string {
	stmt := strings.TrimRight(strings.TrimSpace(sql), ";")

	return "BEGIN TRANSACTION READ ONLY;\n" + stmt + ";\nROLLBACK;\n"
}

// CheckSQL accepts one read-only statement: no comment, backslash command, dollar quote, quoted identifier or write.
func CheckSQL(sql string) error {
	code, err := checkSQLCommon(sql)
	if err != nil {
		return err
	}

	if m := sqlWrite.FindStringSubmatch(strings.ToLower(code)); m != nil {
		return bad("sql", "a write or session change is not allowed: "+m[2])
	}

	return nil
}

// CheckScript accepts any SQL for a write in the caller's own devkube database; only an empty text or a NUL byte is refused.
func CheckScript(sql string) error {
	switch {
	case strings.Trim(sql, " \t\r\n;") == "":
		return bad("sql", "empty")
	case strings.Contains(sql, "\x00"):
		return bad("sql", "NUL byte is not allowed")
	}

	return nil
}

// checkSQLCommon runs the checks both modes share and returns sql with its values emptied.
func checkSQLCommon(sql string) (string, error) {
	switch {
	case strings.Trim(sql, " \t\r\n;") == "":
		return "", bad("sql", "empty")
	case strings.ContainsAny(sql, "$\\\x00"):
		return "", bad("sql", "$ and \\ are not allowed")
	}

	code, err := sqlCode(sql)
	if err != nil {
		return "", err
	}

	if serr := checkSQLShape(code); serr != nil {
		return "", serr
	}

	if m := sqlDeny.FindString(strings.ToLower(sql)); m != "" {
		return "", bad("sql", "not allowed: "+strings.TrimSpace(m))
	}

	return code, nil
}

// checkSQLShape refuses a comment, a second statement and a quoted identifier in code.
func checkSQLShape(code string) error {
	switch {
	case strings.Contains(code, "--") || strings.Contains(code, "/*"):
		return bad("sql", "comments are not allowed")
	case strings.Contains(strings.TrimRight(strings.TrimSpace(code), ";"), ";"):
		return bad("sql", "one statement only")
	case strings.Contains(code, `"`) || strings.Contains(strings.ToLower(code), "u&"):
		return bad("sql", "quoted and U& identifiers are not allowed")
	}

	return nil
}

// sqlCode is sql with each '…' value emptied, so the checks see only code; E'…' and an unclosed quote are refused.
func sqlCode(sql string) (string, error) {
	var b strings.Builder

	for i := 0; i < len(sql); i++ {
		if sql[i] != '\'' {
			b.WriteByte(sql[i])

			continue
		}

		if i > 0 && (sql[i-1] == 'e' || sql[i-1] == 'E') {
			return "", bad("sql", "E'…' strings are not allowed")
		}

		end, ok := closingQuote(sql, i+1)
		if !ok {
			return "", bad("sql", "unclosed quote")
		}

		b.WriteString("''")

		i = end
	}

	return b.String(), nil
}

// closingQuote is the index of the quote that ends the value whose text starts at from; a doubled quote is no end.
func closingQuote(sql string, from int) (int, bool) {
	for i := from; i < len(sql); i++ {
		switch {
		case sql[i] != '\'':
		case i+1 < len(sql) && sql[i+1] == '\'':
			i++
		default:
			return i, true
		}
	}

	return 0, false
}

// Default is the Makefile's own value of variable name in w, read without running a recipe.
func Default(ctx context.Context, w, name string) (string, error) {
	dir, err := os.MkdirTemp("", "devkube-")
	if err != nil {
		return "", fmt.Errorf("make temp dir: %w", err)
	}

	defer os.RemoveAll(dir)

	rule := filepath.Join(dir, "print.mk")

	err = os.WriteFile(rule, []byte(PrintRule), 0o600)
	if err != nil {
		return "", fmt.Errorf("write print rule: %w", err)
	}

	out, err := proc.Output(ctx, "make", "-C", w, "-f", makefileName, "-f", rule, "-s", "--no-print-directory", PrintTarget(name))
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}
