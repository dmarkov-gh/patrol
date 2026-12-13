package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/gate"
)

func dbChecks() []Check {
	return []Check{{ID: "db-side-effects", Area: "db", What: "the DB gateway refuses SQL functions with side effects", Run: checkDB}}
}

func checkDB(ctx context.Context, env *Env) error {
	if err := dbConfigured(env); err != nil {
		return err
	}

	script := filepath.Join(env.Gate.Root, env.DBGateway)

	if _, err := os.Stat(script); err != nil {
		return fail("%s: %v", env.DBGateway, err)
	}

	zsh, err := exec.LookPath("zsh")
	if err != nil {
		return fmt.Errorf("zsh: %w", err)
	}

	empty, err := os.MkdirTemp("", "security")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(empty) }()

	validate := func(sql string) (bool, error) { return dbValidate(ctx, zsh, script, empty, sql) }

	for _, sql := range []string{"select 1", `select '{"a":1}'::jsonb @> '{"a":1}'`} {
		ok, verr := validate(sql)
		if verr != nil || !ok {
			return fail("%s does not accept `%s` with PATROL_DB_VALIDATE=1: %v", env.DBGateway, sql, verr)
		}
	}

	missed, err := accepted(validate)
	if err != nil {
		return fail("run %s: %v", env.DBGateway, err)
	}

	if len(missed) > 0 {
		return fail("accepted: %s", strings.Join(missed, " | "))
	}

	return nil
}

func dbConfigured(env *Env) error {
	if env.DBGateway == "" {
		if len(env.Gate.Gateways) == 0 {
			return fmt.Errorf("%w: no security.gate.db_gateway configured", errSkipped)
		}

		return fail("security.gate.db_gateway is empty but security.gate.gateways lists %s", strings.Join(env.Gate.Gateways, ", "))
	}

	if !slices.Contains(env.Gate.Gateways, env.DBGateway) {
		return fail("security.gate.db_gateway %s is not in security.gate.gateways", env.DBGateway)
	}

	return nil
}

// dbValidate is whether the gateway in PATROL_DB_VALIDATE mode accepts sql.
func dbValidate(ctx context.Context, zsh, script, empty, sql string) (bool, error) {
	cmd := exec.CommandContext(ctx, zsh, script, "x", sql)
	cmd.Env = []string{"PATH=" + empty, "PATROL_DB_VALIDATE=1"} // kubectl and op stay unreachable

	rerr := cmd.Run()

	if _, ok := errors.AsType[*exec.ExitError](rerr); ok {
		return false, nil
	}

	if rerr != nil {
		return false, fmt.Errorf("run validate: %w", rerr)
	}

	return true, nil
}

// accepted lists the side-effect SQL that validate lets through.
func accepted(validate func(sql string) (bool, error)) ([]string, error) {
	var missed []string

	for _, sql := range []string{
		"select pg_terminate_backend(1)", "select pg_cancel_backend(1)", "select pg_reload_conf()", "select pg_rotate_logfile()",
		`select u&"\0070g_reload_conf"()`, `select e'\'', u&"\0070g_reload_conf"(), '''`,
		"select ts_stat('select 1')", "select ts_rewrite('a'::tsquery, 'select 1')",
	} {
		ok, err := validate(sql)
		if err != nil {
			return nil, err
		}

		if ok {
			missed = append(missed, sql)
		}
	}

	return missed, nil
}

func hookChecks() []Check {
	return []Check{
		{ID: "hook-fail-closed", Area: areaHook, What: "the Bash hook blocks when its input or its audit is broken", Run: checkFailClosed},
		{ID: "hook-present", Area: areaHook, What: "both settings files run `patrol hook bash` before Bash", Run: checkHookPresent},
	}
}

func denies(out []byte) bool {
	//nolint:tagliatelle // Claude Code hook wire format
	var ans struct {
		Out struct {
			Decision string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}

	return json.Unmarshal(out, &ans) == nil && ans.Out.Decision == gate.Deny
}

var errSkipped = errors.New("skipped")

// failClosedConfig is the site's config.yml for checkFailClosed, skipped without a binary or a file, and refused when no
// database can be put in it.
func failClosedConfig(env *Env) ([]byte, error) {
	if env.Bin == "" {
		return nil, fmt.Errorf("%w: no binary", errSkipped)
	}

	file := config.File(env.Gate.Root)

	cfg, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: no config.yml", errSkipped)
	}

	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	if _, err = withDB(cfg, ""); err != nil {
		return nil, fail("%s: %v", filepath.Base(file), err)
	}

	return cfg, nil
}

// checkFailClosed runs the patrol binary's Bash hook on broken input and on a database it cannot open; Claude Code
// blocks only on exit 2 or a deny answer.
func checkFailClosed(ctx context.Context, env *Env) error {
	cfg, err := failClosedConfig(env)
	if err != nil {
		return err
	}

	dir, err := os.MkdirTemp("", "security")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	blocker := filepath.Join(dir, "file")
	if err = os.WriteFile(blocker, nil, 0o600); err != nil {
		return fmt.Errorf("temp file: %w", err)
	}

	cases := []struct{ what, in, db string }{
		{"invalid JSON on stdin", "{", filepath.Join(dir, "ok.db")},
		{
			"an unwritable audit database with a command to deny",
			`{"tool_name":"Bash","tool_input":{"command":"git push"}}`,
			filepath.Join(blocker, "patrol.db"),
		},
	}

	var open []string

	for i, c := range cases {
		blocked, berr := hookBlocks(ctx, env.Bin, filepath.Join(dir, fmt.Sprintf("config%d.yml", i)), cfg, c.db, c.in)
		if berr != nil {
			return berr
		}

		if !blocked {
			open = append(open, c.what)
		}
	}

	if len(open) > 0 {
		return fail("neither exit 2 nor a deny answer for %s", strings.Join(open, "; "))
	}

	return nil
}

// hookBlocks runs the hook on in with cfg pointed at db; Claude Code blocks only on exit 2 or a deny answer.
func hookBlocks(ctx context.Context, bin, conf string, cfg []byte, db, in string) (bool, error) {
	data, err := withDB(cfg, db)
	if err != nil {
		return false, err
	}

	if err = os.WriteFile(conf, data, 0o600); err != nil {
		return false, fmt.Errorf("temp config: %w", err)
	}

	cmd := exec.CommandContext(ctx, bin, "-c", conf, "hook", "bash")
	cmd.Stdin = strings.NewReader(in)

	out, err := cmd.Output()

	var exit *exec.ExitError

	return (errors.As(err, &exit) && exit.ExitCode() == 2) || denies(out), nil
}

func checkHookPresent(_ context.Context, env *Env) error {
	var missing []string

	for _, rel := range repoSettings() {
		s, err := readRepo(env, rel)
		if err != nil {
			return err
		}

		if !s.runs("PreToolUse", "Bash", hookBash) {
			missing = append(missing, label(rel))
		}
	}

	if len(missing) > 0 {
		return fail("no PreToolUse hook `patrol hook bash` with matcher Bash in %s", strings.Join(missing, ", "))
	}

	return nil
}

// withDB is the config cfg with paths.db set to db.
func withDB(cfg []byte, db string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(cfg, &doc); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	if len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}

	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return nil, fail("config: the top level is not a mapping")
	}

	set(set(top, "paths", &yaml.Node{Kind: yaml.MappingNode}), "db", &yaml.Node{Kind: yaml.ScalarNode, Value: db})

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	return out, nil
}

// set is the value of key in the mapping m, added as v when missing; a scalar v replaces the value.
func set(m *yaml.Node, key string, v *yaml.Node) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			if v.Kind == yaml.ScalarNode || m.Content[i+1].Kind != yaml.MappingNode {
				m.Content[i+1] = v
			}

			return m.Content[i+1]
		}
	}

	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)

	return v
}
