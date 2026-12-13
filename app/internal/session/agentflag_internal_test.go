package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/sandboxset"
)

func agentsOf(t *testing.T, models *Models) map[string]map[string]any {
	t.Helper()

	return agentsAs(t, models, "")
}

func agentsAs(t *testing.T, models *Models, writer string) map[string]map[string]any {
	t.Helper()

	js, err := agentsJSON(repotest.Path(".claude", "agents"), "", models, writer, "")
	if err != nil {
		t.Fatal(err)
	}

	var out map[string]map[string]any
	if err := json.Unmarshal([]byte(js), &out); err != nil {
		t.Fatal(err)
	}

	return out
}

func TestAgentsJSONFrontmatter(t *testing.T) {
	t.Parallel()

	out := agentsOf(t, testModels())

	files, _ := filepath.Glob(repotest.Path(".claude", "agents", "*.md"))
	if len(out) != len(files) || len(files) == 0 {
		t.Fatalf("%d entries for %d files", len(out), len(files))
	}

	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		checkAgentDef(t, name, f, out[name])
	}
}

func checkAgentDef(t *testing.T, name, file string, def map[string]any) {
	t.Helper()

	b, _ := os.ReadFile(file)
	_, body, _ := strings.Cut(string(b[4:]), "\n---\n")

	if def["prompt"] != body {
		t.Errorf("%s: prompt is not the body", name)
	}

	for _, k := range []string{"name", keySkills} {
		if _, ok := def[k]; ok {
			t.Errorf("%s: %s kept", name, k)
		}
	}

	keys, _, err := frontmatter(file)
	if err != nil {
		t.Fatal(err)
	}

	for _, skill := range listValue(keys[keySkills]) {
		if _, _, err := frontmatter(repotest.Path(".claude", keySkills, skill, "SKILL.md")); err != nil {
			t.Errorf("%s: skill %s: %v", name, skill, err)
		}
	}

	for _, k := range []string{"tools", "disallowedTools"} {
		if v, ok := def[k]; ok {
			if _, isList := v.([]any); !isList {
				t.Errorf("%s: %s is %T", name, k, v)
			}
		}
	}

	for _, k := range []string{"description", "model"} {
		if def[k] == nil {
			t.Errorf("%s: no %s", name, k)
		}
	}
}

func listOf(def map[string]any, key string) []string {
	items, _ := def[key].([]any)
	out := make([]string, 0, len(items))

	for _, v := range items {
		s, _ := v.(string)
		out = append(out, s)
	}

	return out
}

func TestAgentsJSONWidensOnlyTheAreaRun(t *testing.T) {
	t.Parallel()

	models := testModels()
	base := agentsOf(t, models)

	for session, writer := range map[string]string{"area:guard:1": "guard", "area:steward:2": "steward",
		"ask:guard:1": "", "item:4:steward:1": "", "K-1": ""} {
		if got := sandboxset.Writer(session); got != writer {
			t.Fatalf("Writer(%s) = %q, want %q", session, got, writer)
		}

		for name, def := range agentsAs(t, models, sandboxset.Writer(session)) {
			tools, off := listOf(def, "tools"), listOf(def, "disallowedTools")

			if name != writer {
				if !slices.Equal(tools, listOf(base[name], "tools")) || !slices.Equal(off, listOf(base[name], "disallowedTools")) {
					t.Errorf("%s as %s: tools %v, disallowed %v changed", name, session, tools, off)
				}

				continue
			}

			for _, w := range []string{"Edit", "Write"} {
				if !slices.Contains(tools, w) || slices.Contains(off, w) {
					t.Errorf("%s as %s: %s not allowed: tools %v, disallowed %v", name, session, w, tools, off)
				}
			}
		}
	}
}

func TestAgentsJSONFitsArgLimit(t *testing.T) {
	t.Parallel()

	const argMargin = 16 << 10

	models := testModels()
	defs := agentsOf(t, models)
	writers := make([]string, 1, len(defs)+1)

	for name := range defs {
		writers = append(writers, name)
	}

	longest := 0

	for _, writer := range writers {
		js, err := agentsJSON(repotest.Path(".claude", "agents"), "", models, writer, writer, append(chatAgents(), writer)...)
		if err != nil {
			t.Fatal(err)
		}

		var inline map[string]any
		if err := json.Unmarshal([]byte(js), &inline); err != nil {
			t.Fatal(err)
		}

		for _, name := range chatAgents() {
			if _, ok := inline[name]; !ok {
				t.Fatalf("chat agent %s has no file", name)
			}
		}

		longest = max(longest, len(js))
	}

	if allowed := maxArgBytes - argMargin; longest > allowed {
		t.Errorf("--agents JSON is %d bytes, %d allowed under cmux's cap of %d per argument: "+
			"shorten the editor, reviewer or sage agent file, a chat agent's file or skills, or shrink chatAgents",
			longest, allowed, maxArgBytes)
	}
}

func TestAgentsFlagEveryAgent(t *testing.T) {
	t.Parallel()

	models := testModels()
	models.Agents["lead"] = AgentModel{Model: Model{Model: "haiku", Effort: "low"}}
	out := agentsOf(t, models)

	for name, want := range models.Agents {
		def, ok := out[name]
		if !ok {
			t.Errorf("%s: missing", name)

			continue
		}

		if def["model"] != want.Model.Model || def["effort"] != want.Effort {
			t.Errorf("%s: %v %v, want %v", name, def["model"], def["effort"], want)
		}
	}

	if len(out) != len(models.Agents) {
		t.Errorf("%d agents, %d configured", len(out), len(models.Agents))
	}
}

func TestWithAgentsByCwd(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, ".claude", "agents")

	writeAgent(t, dir, "lead.md", "---\nname: lead\ndescription: d\n---\nbody\n")

	m := &Sessions{roles: testRoles, paths: &paths.Paths{Root: root, Run: filepath.Join(root, ".run")}}
	unflagged := func(what, cwd string) {
		args, err := m.withAgents(&Session{Kind: KindChat, Cwd: cwd}, []string{"claude"}, false)
		if err != nil || !slices.Equal(args, []string{"claude"}) {
			t.Errorf("%s: %v %v", what, args, err)
		}
	}

	unflagged("no listed agent", root)
	writeAgent(t, dir, "sage.md", "---\nname: sage\ndescription: d\ntools: Read, Bash\n---\nbody\n")

	for _, kind := range []Kind{KindStep, KindPlanner, KindChat, KindRollout} {
		args, err := m.withAgents(&Session{Kind: kind, Cwd: root}, []string{"claude"}, false)
		if err != nil || len(args) != 3 || args[1] != agentsFlag ||
			!strings.HasPrefix(args[2], `{"sage":`) || strings.Contains(args[2], `"lead":`) {
			t.Errorf("%s: %v %v", kind, args, err)
		}
	}

	unflagged("chat in a worktree", filepath.Join(root, "wt"))
}

func TestWithAgentsForAPartStep(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeSkilledAgent(t, root, "coder")

	m := &Sessions{roles: testRoles, paths: &paths.Paths{Root: root, Work: t.TempDir(), Run: t.TempDir()}}

	args, err := m.withAgents(&Session{Name: "item:1:coder:1", Kind: KindStep, Cwd: filepath.Join(root, "wt")},
		[]string{"claude"}, true)

	want := filepath.Join(m.paths.Run, "launch", "item_1_coder_1.agents.json")
	if err != nil || !slices.Equal(args, []string{"claude", agentsFlag, want}) {
		t.Errorf("part step in a worktree: %v %v", args, err)
	}

	if b, err := os.ReadFile(want); err != nil || strings.Contains(string(b), skillBody) {
		t.Errorf("part step's agents %q, %v: want no skill body", b, err)
	}
}

func TestAgentsJSONOwnChatAgent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, ".claude", "agents")

	writeSkilledAgent(t, root, "coder")
	writeAgent(t, dir, "coder.md", "---\nname: coder\ndescription: d\nmodel: opus\neffort: high\ntools: Read, Bash\n"+
		"disallowedTools: Skill\nskills:\n  - add\n---\nbody\n")
	writeAgent(t, dir, "sage.md", "---\nname: sage\ndescription: d\ntools: Read, Bash\ndisallowedTools: Edit\n---\nbody\n")

	m := &Sessions{roles: testRoles, paths: &paths.Paths{Root: root, Work: t.TempDir(), Run: t.TempDir()}}

	defs := func(name string, headless bool) map[string]map[string]any {
		args, err := m.withAgents(&Session{Name: name, Kind: KindChat, Cwd: root}, []string{"claude"}, headless)
		if err != nil || len(args) != 3 {
			t.Fatalf("%s headless %v: %v %v", name, headless, args, err)
		}

		js := args[2]
		if headless {
			b, rerr := os.ReadFile(js)
			if rerr != nil {
				t.Fatal(rerr)
			}

			js = string(b)
		}

		var out map[string]map[string]any
		if err := json.Unmarshal([]byte(js), &out); err != nil {
			t.Fatal(err)
		}

		return out
	}

	for _, headless := range []bool{false, true} {
		own, other := defs("chat-agent-coder", headless), defs("chat-0101-0000", headless)

		coder := own["coder"]
		for _, k := range []string{"tools", "disallowedTools", "model", "effort", keySkills} {
			if _, ok := coder[k]; ok {
				t.Errorf("headless %v: coder keeps %s: %v", headless, k, coder)
			}
		}

		if prompt, _ := coder["prompt"].(string); !strings.Contains(prompt, skillBody) {
			t.Errorf("headless %v: coder prompt %q lacks its skill", headless, prompt)
		}

		if a, b := listOf(own["sage"], "tools"), listOf(other["sage"], "tools"); !slices.Equal(a, b) || len(a) == 0 {
			t.Errorf("headless %v: sage tools %v, want %v", headless, a, b)
		}
	}
}

const skillBody = "skill-body"

// writeSkilledAgent writes under root the agent name, listing the skill add, and that skill.
func writeSkilledAgent(t *testing.T, root, name string) {
	t.Helper()

	writeAgent(t, filepath.Join(root, ".claude", "agents"), name+".md",
		"---\nname: "+name+"\ndescription: d\nskills:\n  - add\n---\nbody\n")
	writeAgent(t, filepath.Join(root, ".claude", keySkills, "add"), "SKILL.md",
		"---\nname: add\ndescription: skill-head\n---\n"+skillBody+"\n")
}

func TestAgentsJSONSkipsBadFrontmatter(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeAgent(t, dir, "bad.md", "no frontmatter")
	writeAgent(t, dir, "ok.md", "---\ndescription: d\nskills: gone, torn\n---\nbody\n")

	skills := t.TempDir()
	writeAgent(t, filepath.Join(skills, "torn"), "SKILL.md", "no frontmatter")

	js, err := agentsJSON(dir, skills, testModels(), "", "")
	if err != nil || !strings.Contains(js, `"prompt":"body\n"`) || strings.Contains(js, `"bad":`) {
		t.Errorf("got %q, %v", js, err)
	}
}

func TestDetachedCarriesAgents(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	writeAgent(t, filepath.Join(m.paths.Root, ".claude", "agents"), "lead.md",
		"---\nname: lead\ndescription: d\n---\n"+strings.Repeat("b", maxArgBytes+1)+"\n")

	out := filepath.Join(t.TempDir(), "argv")
	exited := make(chan struct{}, 1)
	s := &Session{Name: "item:1:lead:1", Kind: KindStep, Cwd: m.paths.Root}
	args := []string{"sh", "-c", `printf '%s\n' "$@" > ` + out, "sh"}

	if err := m.Detached(t.Context(), s, args, "prompt", filepath.Join(t.TempDir(), "log"), func() { exited <- struct{}{} }); err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)

	if js := agentsArgFile(t, m, out); len(js) <= maxArgBytes || !strings.Contains(js, `"lead":`) {
		t.Errorf("agents file of %d bytes", len(js))
	}
}

// agentsArgFile is the content of item:1:lead:1's agents file, whose path must follow --agents in the argv saved at out.
func agentsArgFile(t *testing.T, m *Sessions, out string) string {
	t.Helper()

	argv, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(m.paths.Run, "launch", "item_1_lead_1.agents.json")
	if !strings.Contains(string(argv), agentsFlag+"\n"+file+"\n") {
		t.Fatalf("argv %q lacks %s", argv, file)
	}

	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func TestExecCarriesAgents(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	writeSkilledAgent(t, m.paths.Root, "lead")

	out := filepath.Join(t.TempDir(), "argv")
	s := &Session{Name: "item:1:lead:1", Kind: KindStep, Cwd: m.paths.Root}
	args := []string{"sh", "-c", `printf '%s\n' "$@" > ` + out, "sh"}

	if err := m.Exec(t.Context(), s, args, "prompt"); err != nil {
		t.Fatal(err)
	}

	if js := agentsArgFile(t, m, out); !strings.Contains(js, `"prompt":"body\n\n`+skillBody) || strings.Contains(js, "skill-head") {
		t.Errorf("agents file %q", js)
	}
}

func writeAgent(t *testing.T, dir, name, body string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
