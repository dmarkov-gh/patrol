package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/gate"
	"patrol/internal/repotest"
	"patrol/internal/secret"
)

func TestAuditReplayArgs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args      []string
		def, want int
		bad       bool
	}{
		{nil, auditReplay, auditReplay, false}, {[]string{"50"}, auditReplay, 50, false},
		{nil, auditGroups, 100, false}, {[]string{"7"}, auditGroups, 7, false},
		{[]string{"0"}, auditReplay, 0, true}, {[]string{"x"}, auditGroups, 0, true},
		{[]string{"-3"}, auditReplay, 0, true}, {[]string{"5", "6"}, auditGroups, 0, true},
	} {
		got, err := replayArgs(tc.args, tc.def)
		if got != tc.want || errors.Is(err, errUsage) != tc.bad || (err != nil) != tc.bad {
			t.Errorf("%v: %d %v", tc.args, got, err)
		}
	}
}

func TestAuditGroupsOutput(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("я", auditReasonMax) + "TAIL"

	var out strings.Builder

	printRefusalGroups(&out, gate.GroupRefusals([]gate.Call{
		{ID: 12, Session: "item:3:coder:1", Command: "secretcmd", Reason: long + ". Rerun: `rerun-me`"},
		{ID: 11, Session: "item:3:coder:1", Command: "secretcmd", Reason: long},
	}))

	got := out.String()

	for _, want := range []string{"2 coder: " + strings.Repeat("я", auditReasonMax) + "\n", " #11 #12\n", "record show call"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}

	for _, bad := range []string{"secretcmd", "rerun-me", "TAIL"} {
		if strings.Contains(got, bad) {
			t.Errorf("output holds %q:\n%s", bad, got)
		}
	}
}

func TestAuditCallOutcome(t *testing.T) {
	t.Parallel()

	num := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }

	for _, c := range []struct {
		name string
		call gate.Call
		want string
	}{
		{"unanswered", gate.Call{Verdict: gate.Allow}, "unknown"},
		{"answered", gate.Call{Status: gate.StatusFailed, ExitCode: num(2), RunMS: num(31)}, "failed · exit 2 · ran 31ms"},
		{"no exit code", gate.Call{Status: gate.StatusBackground, RunMS: num(5)}, "background · ran 5ms"},
		{"denied", gate.Call{Verdict: gate.Deny, Reason: "nope"}, "nope"},
		{"mcp", gate.Call{Tool: "mcp__x__y", Status: gate.StatusOK, RunMS: num(4), InputBytes: num(12)}, "ok · ran 4ms · input 12B"},
	} {
		var out strings.Builder

		c.call.Command = "cmd"
		fprintAuditCall(&out, &c.call)

		got := strings.Split(strings.TrimSpace(out.String()), "\n")
		if strings.TrimSpace(got[len(got)-1]) != c.want {
			t.Errorf("%s: %q, want last line %q", c.name, got, c.want)
		}

		mcp := c.call.Tool != ""
		if strings.Contains(got[0], " mcp ") != mcp || strings.Contains(out.String(), "$ cmd") == mcp {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

// judgeRoot is a checkout root with the example config, its repos dir beside it and no database.
func judgeRoot(t *testing.T) (root string, parser func() (*config.YAML, error)) {
	t.Helper()

	example, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	root = filepath.Join(dir, "root")

	for _, d := range []string{filepath.Join(root, "_work", "issues", "lanes", "i1", "app"), filepath.Join(dir, "repos")} {
		if err = os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg := filepath.Join(root, "config.yml")
	body := strings.ReplaceAll(string(example), "repos: ../repos", "repos: "+filepath.Join(dir, "repos"))

	if err = os.WriteFile(cfg, []byte(body), 0o600); err != nil { //nolint:gosec // test file in a temp dir
		t.Fatal(err)
	}

	return root, config.Load(cfg)
}

type callLog struct{ calls []gate.Call }

func (l *callLog) Record(_ context.Context, c gate.Call) error { //nolint:gocritic // satisfies gate.Recorder
	c.ID = int64(len(l.calls) + 1)
	l.calls = append(l.calls, c)

	return nil
}

func TestAuditJudgeNoDatabase(t *testing.T) {
	t.Parallel()

	root, parser := judgeRoot(t)
	lane := filepath.Join(root, "_work", "issues", "lanes", "i1")
	calls := []gate.Call{
		{ID: 3, Session: "item:1:coder:1", Command: "git push", Env: &gate.Snapshot{Cwd: root, RootStep: true, StepLane: lane}},
		{ID: 4, Session: "chat-agent-coder", Command: secret.Redacted, Env: &gate.Snapshot{Cwd: root}},
		{ID: 5, Session: "chat-agent-coder", Command: "git status", Env: &gate.Snapshot{Cwd: lane, ChatTree: lane, Lane: lane}},
		{ID: 6, Session: "chat-agent-coder", Command: "git push"},
	}

	in, err := json.Marshal(calls)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err = auditJudge(t.Context(), root, parser, "", "", bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}

	var got []gate.Verdict
	if err = json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}

	if len(got) != 2 || got[0].ID != 3 || got[0].Verdict != gate.Deny || got[1].ID != 5 || got[1].Verdict == gate.Deny {
		t.Errorf("verdicts %+v", got)
	}

	if _, err = os.Stat(filepath.Join(root, ".run")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("audit judge made .run: %v", err)
	}

	if err = auditJudge(t.Context(), root, parser, "item:1:coder:1", "", bytes.NewReader(in), &out); !errors.Is(err, errJudgeSession) {
		t.Errorf("in a session: %v", err)
	}
}

func TestAuditReplayOutput(t *testing.T) {
	t.Parallel()

	root, parser := judgeRoot(t)
	lane := filepath.Join(root, "_work", "issues", "lanes", "i1")

	h, err := openHookConfig(root, parser)
	if err != nil {
		t.Fatal(err)
	}

	addr, err := h.web.Address()
	if err != nil {
		t.Fatal(err)
	}

	log := &callLog{}

	for _, c := range []struct {
		name, cwd, cmd string
		facts          func(*gate.Env)
	}{
		{"item:1:coder:1", root, "cd " + lane + " && git log -1", func(e *gate.Env) { e.RootStep, e.StepLane = true, lane }},
		{"item:1:coder:1", root, "touch " + filepath.Join(lane, "app", "x.go"), func(e *gate.Env) { e.RootStep, e.StepLane = true, lane }},
		{"chat-agent-coder", lane, "touch app/x.go", func(e *gate.Env) { e.ChatTree, e.Lane = lane, lane }},
		{"chat-agent-coder", lane, "touch " + filepath.Join(root, "app", "x.go"), func(e *gate.Env) { e.ChatTree, e.Lane = lane, lane }},
	} {
		env := judgeEnv(t.Context(), h, addr, c.name)
		c.facts(&env)

		in := fmt.Sprintf(`{"cwd":%q,"tool_name":"Bash","tool_input":{"command":%q}}`, c.cwd, c.cmd)

		var o, e bytes.Buffer
		if err = gate.BashHook(t.Context(), strings.NewReader(in), &o, &e, log, env, c.name, func() string { return c.cwd }); err != nil {
			t.Fatal(err)
		}
	}

	calls := append(slices.Clone(log.calls), gate.Call{ID: 9, Session: "item:1:coder:1", Command: "git push", Verdict: gate.Allow})

	env, err := replayEnv(t.Context(), root, parser, "")
	if err != nil {
		t.Fatal(err)
	}

	res := gate.Replay(calls, env)
	if len(res.NewlyAllowed)+len(res.NewlyRefused) != 0 || res.NoSnapshot != 1 {
		t.Errorf("replay %+v", res)
	}

	var out strings.Builder

	printReplay(&out, res)

	if !strings.Contains(out.String(), "no snapshot 1") {
		t.Errorf("output %q", out.String())
	}
}

func TestAuditArgs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args    []string
		verdict string
		n       int
	}{{nil, gate.Deny, auditTail}, {[]string{"all", "5"}, "", 5}, {[]string{"allow"}, gate.Allow, auditTail}} {
		if v, n, err := auditArgs(tc.args, gate.Deny); err != nil || v != tc.verdict || n != tc.n {
			t.Errorf("%v: %q %d %v", tc.args, v, n, err)
		}
	}
}

func TestAuditFilters(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		cmd  AuditCmd
		want gate.CallFilter
		bad  bool
	}{
		{cmd: AuditCmd{Kind: "logs", Target: "a"}, want: gate.CallFilter{Kind: "logs", Target: "a"}},
		{cmd: AuditCmd{Status: "unknown", Text: "x"}, want: gate.CallFilter{Status: "unknown", Text: "x"}},
		{cmd: AuditCmd{Session: "s", Item: 7}, want: gate.CallFilter{Session: "s", Prefix: "item:7:"}},
		{cmd: AuditCmd{Kind: "helm"}, bad: true},
		{cmd: AuditCmd{Status: "done"}, bad: true},
	} {
		got, err := c.cmd.filter("")
		if errors.Is(err, errUsage) != c.bad || got.Kind != c.want.Kind || got.Target != c.want.Target ||
			got.Status != c.want.Status || got.Text != c.want.Text || got.Session != c.want.Session || got.Prefix != c.want.Prefix {
			t.Errorf("%+v: %+v %v", c.cmd, got, err)
		}
	}

	for agent, session := range map[string]string{"coder": "chat-agent-coder", "planner": "DEMO-1"} {
		f, err := (&AuditCmd{Agent: agent}).filter("")
		if err != nil || f.Who == nil || !f.Who(session) || f.Who("item:1:reviewer:1") {
			t.Errorf("--agent %s misses %s: %v", agent, session, err)
		}
	}

	for _, c := range []AuditCmd{{Agent: "coder"}, {Kind: "git"}, {Target: "a"}, {Status: "ok"}, {Text: "x"}} {
		if !c.filtered() {
			t.Errorf("%+v searches only refusals", c)
		}

		c.Took, c.Days = true, 1
		if err := c.Run(nil); !errors.Is(err, errUsage) {
			t.Errorf("--took with %+v: %v", c, err)
		}

		c.Took, c.Args = false, []string{auditJudgeWord}
		if err := c.Run(nil); !errors.Is(err, errUsage) {
			t.Errorf("judge with %+v: %v", c, err)
		}
	}

	if (&AuditCmd{Session: "s", Item: 1}).filtered() {
		t.Error("--session and --item alone search all calls")
	}
}

func TestAuditCallKind(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		call gate.Call
		want string
	}{
		{gate.Call{Kind: "logs", Target: "test-stage"}, "#1 logs test-stage\n"},
		{gate.Call{Kind: "patrol"}, "#1 patrol\n"},
		{gate.Call{}, "#1 -\n"},
	} {
		var out strings.Builder

		c.call.ID = 1
		fprintAuditCall(&out, &c.call)

		if !strings.Contains(out.String(), c.want) {
			t.Errorf("%q lacks %q", out.String(), c.want)
		}
	}

	root, parser := judgeRoot(t)

	h, err := openHookConfig(root, parser)
	if err != nil {
		t.Fatal(err)
	}

	addr, err := h.web.Address()
	if err != nil {
		t.Fatal(err)
	}

	env, log := judgeEnv(t.Context(), h, addr, "s"), &callLog{}
	in := `{"tool_name":"Bash","tool_input":{"command":"scripts/patrol db stage/billing 'select 1'"}}`

	var o, e bytes.Buffer
	if err = gate.BashHook(t.Context(), strings.NewReader(in), &o, &e, log, env, "s", func() string { return root }); err != nil {
		t.Fatal(err)
	}

	if c := log.calls[0]; c.Kind != gate.KindDatabase || c.Target != "stage/billing" {
		t.Errorf("recorded %q %q", c.Kind, c.Target)
	}
}
