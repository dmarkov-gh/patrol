package claude_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/agents"
	"patrol/internal/claude"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/roles"
	"patrol/internal/roles/rolestest"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

var update = flag.Bool("update", false, "rewrite testdata/launch")

const goldenDir = "testdata/launch"

// golden is one resolved launch as its file under goldenDir holds it.
type golden struct {
	Argv            []string        `json:"argv"`
	Cwd             string          `json:"cwd,omitempty"`
	Tools           []string        `json:"tools,omitempty"`
	DisallowedTools []string        `json:"disallowed_tools,omitempty"`
	Dropped         []string        `json:"dropped,omitempty"`
	MCP             []string        `json:"mcp,omitempty"`
	DeniedSkills    []string        `json:"denied_skills,omitempty"`
	Plugins         map[string]bool `json:"plugins,omitempty"`
	AllowWrite      []string        `json:"allow_write,omitempty"`
	DenyWrite       []string        `json:"deny_write,omitempty"`
	DenyRead        []string        `json:"deny_read,omitempty"`
	Settings        any             `json:"settings,omitempty"`
}

// fixture is the machine every launch resolves on: a root of the tracked settings and agent files, REPOS with one tree.
type fixture struct {
	env    session.LaunchEnv
	models *session.Models
	tree   string // a worktree under REPOS
}

// installed are the plugins the fixture's config dirs install.
func installed() []string { return []string{"cc-plugin-sec-default@builtin", "local@patrol-local"} }

func newFixture(t *testing.T) *fixture {
	t.Helper()

	repo, err := filepath.Abs(repotest.RootOf(".claude/agents", ".claude/settings.json", ".claude/worker"))
	if err != nil {
		t.Fatal(err)
	}

	root, repos := t.TempDir(), t.TempDir()
	f := &fixture{env: session.LaunchEnv{Root: root, Repos: repos, Installed: installed(), Roles: rolestest.Table(t)}, models: session.NewModels().WithRoles(rolestest.Table(t)),
		tree: filepath.Join(repos, "svc-T-1")}

	agentFiles, err := filepath.Glob(filepath.Join(repo, ".claude", "agents", "*.md"))
	if err != nil {
		t.Fatal(err)
	}

	for _, src := range append(agentFiles, filepath.Join(repo, ".claude", "settings.json"),
		filepath.Join(repo, ".claude", "worker", "settings.json")) {
		rel, _ := filepath.Rel(repo, src)
		copyFile(t, src, filepath.Join(root, rel))
	}

	for _, dir := range []string{"bin", "docs", "_work/issues/lanes/i1", "_work/issues/lanes/i2", "_work/issues/sketch-1/ui"} {
		mkdir(t, filepath.Join(root, dir))
	}

	for _, doc := range []string{"architecture.md", "sessions.md"} {
		if err = os.WriteFile(filepath.Join(root, "docs", doc), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mkdir(t, f.tree)
	writeMCP(t, root, f.models)

	return f
}

func mkdir(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()

	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}

	mkdir(t, filepath.Dir(dst))

	if err = os.WriteFile(dst, b, 0o644); err != nil { //nolint:gosec // dst is a tracked file's path under t.TempDir
		t.Fatal(err)
	}
}

// writeMCP writes a .mcp.json with each server the default models name.
func writeMCP(t *testing.T, root string, m *session.Models) {
	t.Helper()

	servers := map[string]any{}

	for _, list := range [][]string{m.Planner.MCP, m.Chat.MCP, m.Rollout.MCP} {
		for _, s := range list {
			servers[s] = map[string]any{"command": s}
		}
	}

	for name := range m.Agents {
		for _, s := range m.Agents[name].MCP {
			servers[s] = map[string]any{"command": s}
		}
	}

	b, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(filepath.Join(root, ".mcp.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// site is one launch patrol makes: its golden's key (else the resolved role, kind, mode and variant), its agent
// (the --agent flag), mode, model, spec and stream-json output; an agent chat's agent runs without its frontmatter tools.
type site struct {
	key, variant, agent string
	mode                claude.Mode
	model               session.Model
	spec                session.LaunchSpec
	stream, chat        bool
}

// runKinds are the headless kinds an agent's registry roles launch it in.
func runKinds(registry []string) []roles.Kind {
	var out []roles.Kind

	for role, kind := range map[string]roles.Kind{agents.RoleStep: roles.Step, agents.RoleExpert: roles.Ask, agents.RoleArea: roles.Area} {
		if slices.Contains(registry, role) {
			out = append(out, kind)
		}
	}

	return out
}

// partRoles are the agents of a part's plan, code, review, test and draft steps, which run on worker settings.
func partRoles() []string {
	return []string{tracker.RoleArchitect, tracker.RoleCoder, tracker.RoleReviewer, tracker.RoleTester, tracker.RoleEditor}
}

func runName(agent string, kind roles.Kind) string {
	switch kind {
	case roles.Step:
		return tracker.StepSession(1, agent, 1)
	case roles.Ask:
		return "ask:" + agent + ":1"
	case roles.Area, roles.Session:
	}

	return "area:" + agent + ":1"
}

func (f *fixture) agentLaunches() []site {
	var out []site

	for _, agent := range rolestest.Must().AgentNames() {
		for _, kind := range runKinds(agents.Of(agent).Roles) {
			out = append(out, f.run(agent, kind, false))
		}
	}

	for _, agent := range partRoles() {
		out = append(out, f.run(agent, roles.Step, true))
	}

	return out
}

func (f *fixture) run(agent string, kind roles.Kind, worker bool) site {
	name := runName(agent, kind)
	l := site{key: agent + "." + string(kind) + "." + string(claude.Headless), agent: agent, mode: claude.Headless,
		model: f.models.AgentProfile(agent).Model, stream: true,
		spec: session.LaunchSpec{Role: agent, Kind: kind, Name: name, Worker: worker}}

	switch {
	case worker:
		l.key += ".part"
		l.spec.Cwd = f.tree
	case kind == roles.Step:
		l.spec.Item = 1
	}

	l.spec.Servers = l.model.MCP

	if session.AgentBrowser(f.env.Root, agent) {
		l.spec.Browser, l.spec.BrowserDir = name, filepath.Join(f.env.Root, sandboxset.RunDir(agent, "run"))
	}

	return l
}

func (f *fixture) sessionLaunches() []site {
	root, chat, m := f.env.Root, f.models.Chat, f.models
	agentChat := func(agent string) session.Model { return m.AgentProfile(agent).Model }
	spec := func(role, name string, servers []string) session.LaunchSpec {
		return session.LaunchSpec{Role: role, Kind: roles.Session, Name: name, Servers: servers}
	}
	browse := func(s session.LaunchSpec, dir string) session.LaunchSpec {
		s.Browser, s.BrowserDir = s.Name, dir

		return s
	}
	scoped := func(s session.LaunchSpec, sc session.ChatScope) session.LaunchSpec {
		s.Scope = sc

		return s
	}

	return []site{
		{mode: claude.Headless, model: m.Planner, stream: true, spec: spec(roles.Planner, "K-1", m.Planner.MCP)},
		{mode: claude.Headless, model: m.Rollout, stream: true, spec: browse(spec(roles.Rollout, "rollout:svc:stage:v1", m.Rollout.MCP), "")},
		{mode: claude.Interactive, model: chat, spec: browse(spec(roles.Chat, "chat-0101-0000", chat.MCP), "")},
		{mode: claude.Interactive, model: chat, spec: spec(roles.ResearchChat, "chat-K-1", chat.MCP)},
		{mode: claude.Headless, model: chat, spec: spec(roles.ResearchChat, "chat-K-1", chat.MCP)},
		{agent: "renovator", chat: true, mode: claude.Interactive, model: agentChat("renovator"), spec: spec("renovator", "chat-agent-renovator", agentChat("renovator").MCP)},
		{agent: "renovator", chat: true, mode: claude.Headless, model: agentChat("renovator"), spec: spec("renovator", "chat-agent-renovator", agentChat("renovator").MCP)},
		{variant: "sketch", agent: "designer", chat: true, mode: claude.Interactive, model: agentChat("designer"), spec: scoped(browse(spec("designer",
			"chat-agent-designer", agentChat("designer").MCP), filepath.Join(root, sandboxset.RunDir("designer", "chat-1"))),
			session.ChatScope{UI: filepath.Join(root, "_work", "issues", "sketch-1", "ui")})},
		{agent: "coder", chat: true, mode: claude.Interactive, model: agentChat("coder"), spec: scoped(spec("coder", "chat-agent-coder",
			agentChat("coder").MCP), session.ChatScope{Tree: filepath.Join(root, "_work", "issues", "lanes", "i1")})},
		{agent: "coder", chat: true, mode: claude.Interactive, model: agentChat("coder"), spec: scoped(spec("coder", "chat-agent-coder",
			agentChat("coder").MCP), session.ChatScope{Trees: []string{f.tree}})},
		{agent: "reviewer", mode: claude.Interactive, model: agentChat("reviewer"), spec: func() session.LaunchSpec {
			s := spec(roles.ReviewChat, "chat-review-1", agentChat("reviewer").MCP)
			s.Cwd = f.tree

			return s
		}()},
	}
}

// resolve is l's golden: its spec resolved on the fixture, the argv built from it.
func (f *fixture) resolve(t *testing.T, l *site) (string, golden) {
	t.Helper()

	r, err := session.Resolve(&f.env, &l.spec)
	if err != nil {
		t.Fatalf("%s %s: %v", l.spec.Role, l.spec.Kind, err)
	}

	key := l.key
	if key == "" {
		key = strings.Join(slices.DeleteFunc([]string{r.Role, string(l.spec.Kind), string(l.mode), l.variant},
			func(s string) bool { return s == "" }), ".")
	}

	settings := "SETTINGS"
	if l.spec.Worker {
		settings = r.Settings
	}

	p := claude.Params{Cause: l.spec.Kind, Model: l.model.Model, Effort: l.model.Effort, Name: l.spec.Name, Settings: settings,
		MCP: r.MCP, Browser: l.spec.Browser != "", Stream: l.stream}
	if l.spec.Kind != roles.Session {
		p.Schema = "SCHEMA"
	} else {
		p.Role = r.Role
	}

	g := golden{Argv: claude.Launch(rolestest.Table(t), l.agent, l.mode, &p), Cwd: r.Cwd, Plugins: r.Plugins, MCP: slices.Clone(l.spec.Servers)}
	if l.spec.Browser != "" {
		g.MCP = append(g.MCP, "browser")
	}

	row := rolestest.Table(t).For(cmp.Or(r.Role, l.agent), l.spec.Kind)

	g.Dropped = slices.Clone(row.Drop)
	if l.spec.Browser == "" {
		g.Dropped = append(g.Dropped, row.DropWithoutBrowser...)
	}

	if !l.spec.Worker {
		g.DeniedSkills = row.DenySkills
	}

	if l.agent != "" && !l.chat {
		g.Tools, g.DisallowedTools = agentTools(t, filepath.Join(f.env.Root, ".claude", "agents", l.agent+".md"))
	}

	g.Settings = settingsDoc(t, r.Settings, l.spec.Worker)
	g.AllowWrite, g.DenyWrite, g.DenyRead = sandboxPaths(g.Settings)

	return key, g
}

// agentTools are the tools and disallowedTools of the agent file's front matter.
func agentTools(t *testing.T, file string) (tools, disallowed []string) {
	t.Helper()

	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	parts := bytes.SplitN(b, []byte("---\n"), 3)
	if len(parts) < 3 {
		t.Fatalf("%s: no front matter", file)
	}

	var front map[string]any
	if err = yaml.Unmarshal(parts[1], &front); err != nil {
		t.Fatalf("%s: %v", file, err)
	}

	return splitTools(front["tools"]), splitTools(front["disallowedTools"])
}

func splitTools(v any) []string {
	var out []string

	s, _ := v.(string)
	for tool := range strings.SplitSeq(s, ",") {
		if tool = strings.TrimSpace(tool); tool != "" {
			out = append(out, tool)
		}
	}

	return out
}

// settingsDoc is the settings JSON, a worker's read from its file.
func settingsDoc(t *testing.T, settings string, worker bool) any {
	t.Helper()

	b := []byte(settings)

	if worker {
		var err error
		if b, err = os.ReadFile(settings); err != nil {
			t.Fatal(err)
		}
	}

	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("settings %q: %v", settings, err)
	}

	return doc
}

func sandboxPaths(doc any) (allow, denyWrite, denyRead []string) {
	m, _ := doc.(map[string]any)
	sb, _ := m["sandbox"].(map[string]any)
	fs, _ := sb["filesystem"].(map[string]any)

	strs := func(key string) []string {
		var out []string

		list, _ := fs[key].([]any)
		for _, v := range list {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}

		return out
	}

	return strs("allowWrite"), strs("denyWrite"), strs("denyRead")
}

func (f *fixture) launches(t *testing.T) map[string]golden {
	t.Helper()

	out := map[string]golden{"usage": {Argv: claude.Usage("")}, "user": {Argv: claude.User("SETTINGS", []string{"--resume", "ID"})}}

	sites := slices.Concat(f.agentLaunches(), f.sessionLaunches())
	for i := range sites {
		key, g := f.resolve(t, &sites[i])
		if _, dup := out[key]; dup {
			t.Fatalf("two launches named %s", key)
		}

		out[key] = g
	}

	return out
}

// placeholders turn the machine's paths into names, longest first.
func (f *fixture) placeholders(t *testing.T) *strings.Replacer {
	t.Helper()

	cache, err := proc.HostCacheRoot()
	if err != nil {
		t.Fatal(err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	pairs := [][2]string{{f.env.Root, "ROOT"}, {f.env.Repos, "REPOS"}, {filepath.Dir(f.env.Root), "ROOT_PARENT"},
		{cache, "HOSTCACHE"}, {home, "HOME"}, {filepath.Clean(os.TempDir()), "TMPDIR"}}
	slices.SortStableFunc(pairs, func(a, b [2]string) int { return len(b[0]) - len(a[0]) })

	args := make([]string, 0, 2*len(pairs))
	for _, p := range pairs {
		args = append(args, p[0], p[1])
	}

	return strings.NewReplacer(args...)
}

func encode(t *testing.T, g *golden, r *strings.Replacer) []byte {
	t.Helper()

	var b bytes.Buffer

	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)

	if err := enc.Encode(g); err != nil {
		t.Fatal(err)
	}

	return []byte(r.Replace(b.String()))
}

func readGolden(t *testing.T) map[string][]byte {
	t.Helper()

	files, err := filepath.Glob(filepath.Join(goldenDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}

	out := map[string][]byte{}

	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		out[strings.TrimSuffix(filepath.Base(file), ".json")] = b
	}

	return out
}

func writeGolden(t *testing.T, got map[string][]byte) {
	t.Helper()

	if err := os.RemoveAll(goldenDir); err != nil {
		t.Fatal(err)
	}

	mkdir(t, goldenDir)

	for key, b := range got {
		if err := os.WriteFile(filepath.Join(goldenDir, key+".json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLaunchGolden(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	r := f.placeholders(t)
	got := map[string][]byte{}

	for key, g := range f.launches(t) {
		got[key] = encode(t, &g, r)
	}

	if *update {
		writeGolden(t, got)
	}

	want := readGolden(t)

	for _, key := range slices.Sorted(maps.Keys(got)) {
		w, ok := want[key]
		if !ok {
			t.Errorf("%s: no golden file; rerun with -update", key)
		} else if !bytes.Equal(got[key], w) {
			t.Errorf("%s: stale golden file; rerun with -update\n got %s\nwant %s", key, got[key], w)
		}
	}

	for key := range want {
		if _, ok := got[key]; !ok {
			t.Errorf("%s: golden file without a launch", key)
		}
	}
}

func TestLaunchOmitsUnsetFlags(t *testing.T) {
	t.Parallel()

	p := claude.Params{Cause: roles.Session, Role: roles.Chat, Name: "NAME", Settings: "SETTINGS"}

	for _, mode := range []claude.Mode{claude.Headless, claude.Interactive} {
		got := claude.Launch(rolestest.Table(t), "", mode, &p)
		for _, f := range []string{claude.FlagAgent, claude.FlagModel, claude.FlagEffort, "--json-schema", "--output-format"} {
			if slices.Contains(got, f) {
				t.Errorf("%s: %s in %q", mode, f, got)
			}
		}
	}
}
