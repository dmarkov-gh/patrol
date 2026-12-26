package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

const row = "  - {name: a, nick: Xx, kind: k, department: d, title: A}\n"

func TestParse(t *testing.T) {
	t.Parallel()

	good := "agents:\n" + row + "moved:\n  xx: pg\n"
	if _, err := parse([]byte(good)); err != nil {
		t.Fatalf("good file: %v", err)
	}

	for name, data := range map[string]string{
		"no kind":            "agents:\n  - {name: a, nick: Xx, department: d, title: A}\n",
		"no name":            "agents:\n  - {nick: Xx, kind: k, department: d, title: A}\n",
		"no department":      "agents:\n  - {name: a, nick: Xx, kind: k, title: A}\n",
		"no title":           "agents:\n  - {name: a, nick: Xx, kind: k, department: d}\n",
		"duplicate nick":     "agents:\n" + row + "  - {name: b, nick: xX, kind: k, department: d, title: B}\n",
		"duplicate name":     "agents:\n" + row + "  - {name: a, nick: Yy, kind: k, department: d, title: B}\n",
		"unknown key":        "agents:\n  - {name: a, nick: Xx, kind: k, department: d, title: A, bogus: 1}\n",
		"moved no nick":      "agents:\n" + row + "moved:\n  zz: pg\n",
		"area without nick":  "agents:\n  - {name: a, kind: k, department: d, area: {title: A, scope: any}}\n",
		"unknown panel":      "agents:\n  - {name: a, kind: k, department: d, title: A, panels: [nope]}\n",
		"unknown role":       "agents:\n  - {name: a, kind: k, department: d, title: A, roles: [nope]}\n",
		"unknown rules":      "agents:\n  - {name: a, kind: k, department: d, title: A, brief: {rules: nope}}\n",
		"unknown brief deep": "agents:\n  - {name: a, kind: k, department: d, title: A, brief: {deep: [nope]}}\n",
		"unknown brief docs": "agents:\n  - {name: a, kind: k, department: d, title: A, brief: {docs: [nope]}}\n",
	} {
		if _, err := parse([]byte(data)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestDocsExist(t *testing.T) {
	t.Parallel()

	for _, name := range Docs() {
		data, err := os.ReadFile(repotest.Path(DocPath(name)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if !strings.HasPrefix(string(data), "Owner:") {
			t.Errorf("%s: first line names no owner", DocPath(name))
		}
	}
}

func TestRowKeys(t *testing.T) {
	t.Parallel()

	area := "area: {title: A, scope: any}, "
	good := "agents:\n  - {name: a, nick: Xx, kind: k, department: d, " + area +
		"subscriptions: false}\n"

	tab, err := parse([]byte(good))
	if err != nil {
		t.Fatalf("row-level keys: %v", err)
	}

	if a := tab.Agents[0]; a.Subscriptions == nil || *a.Subscriptions {
		t.Errorf("decoded %+v", a)
	}

	for name, keys := range map[string]string{"subscriptions": "subscriptions: false"} {
		if _, err = parse([]byte("agents:\n  - {name: a, kind: k, department: d, title: A, " + keys + "}\n")); err == nil {
			t.Errorf("%s on a row without an area passed", name)
		}
	}
}

func TestRosterRoles(t *testing.T) {
	t.Parallel()

	noRoles := map[string]bool{
		"scout": true, "agent": true, "patrol": true,
		"shell": true, "user": true, "review": true, "rollout": true, "deputy": true,
	}

	for _, a := range All() {
		switch {
		case noRoles[a.Name]:
			if len(a.Roles) != 0 {
				t.Errorf("%s: roles %v, want none", a.Name, a.Roles)
			}
		case a.Model != "" || a.Name == "planner":
			if len(a.Roles) == 0 {
				t.Errorf("%s: no roles", a.Name)
			}
		}
	}
}

func TestPlannerRowNamesSkill(t *testing.T) {
	t.Parallel()

	p := Of("planner")
	if p.Nick == "" || p.Model != "" || Skill("planner") != "task-start" {
		t.Errorf("planner row = nick %q, model %q, skill %q", p.Nick, p.Model, p.Skill)
	}

	if _, err := os.Stat(repotest.Path(".claude", "skills", p.Skill, "SKILL.md")); err != nil {
		t.Errorf("skill file: %v", err)
	}

	if _, err := os.Stat(repotest.Path(".claude", "agents", "planner.md")); err == nil {
		t.Error("planner needs no agent file")
	}
}

func TestRowsMatchAgentFiles(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob(repotest.Path(".claude", "agents", "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("agent files: %v, %d found", err, len(files))
	}

	have := map[string]bool{}

	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		have[name] = true

		if a := Of(name); a.Model == "" || a.Effort == "" {
			t.Errorf("%s: its row needs a model and an effort", name)
		}
	}

	for _, a := range All() {
		if a.Model != "" && !have[a.Name] {
			t.Errorf("%s has a model but no .claude/agents file", a.Name)
		}
	}
}

// tree is a temp git tree holding the script and a copy of the source.
type tree struct {
	t    *testing.T
	root string
}

func (r tree) write(path, data string, mode os.FileMode) {
	r.t.Helper()

	full := filepath.Join(r.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}

	if err := os.WriteFile(full, []byte(data), mode); err != nil { //nolint:gosec // a temp dir
		r.t.Fatal(err)
	}
}

func (r tree) run(name string, args ...string) (string, error) {
	r.t.Helper()

	cmd := exec.CommandContext(r.t.Context(), name, args...)
	cmd.Dir = r.root
	out, err := cmd.CombinedOutput()

	return string(out), err
}

func (r tree) stage() {
	r.t.Helper()

	if out, err := r.run("git", "add", "-A"); err != nil {
		r.t.Fatalf("git add: %v\n%s", err, out)
	}
}

func newTree(t *testing.T) tree {
	t.Helper()

	robot, err := os.ReadFile(repotest.Path("scripts", "jobs", "prompts", "nicks"))
	if err != nil {
		t.Fatal(err)
	}

	r := tree{t: t, root: t.TempDir()}
	r.write("scripts/jobs/prompts/nicks", string(robot), 0o755)
	r.write("app/internal/agents/agents.yml", string(source), 0o644)
	r.write("a.txt", "clean\n", 0o644)

	if out, err := r.run("git", "init", "-q"); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	r.stage()

	return r
}

func TestRobot(t *testing.T) {
	t.Parallel()

	r := newTree(t)
	if out, err := r.run("zsh", "scripts/jobs/prompts/nicks"); err != nil {
		t.Fatalf("clean tree: %v\n%s", err, out)
	}

	r.write("b.txt", "x\nsee "+strings.ToUpper(Of("steward").Nick)+" here\n", 0o644)
	r.stage()

	out, err := r.run("zsh", "scripts/jobs/prompts/nicks")
	if err == nil || !strings.Contains(out, "b.txt:2:") {
		t.Fatalf("a nick in another file: err %v, out %q", err, out)
	}
}

func TestRobotSkipsGoSum(t *testing.T) {
	t.Parallel()

	r := newTree(t)
	line := "example.com/" + Of("steward").Nick + "suffix v1.0.0\n"

	for _, path := range []string{"go.sum", "app/go.sum", "tools/go.sum", "tools/go.mod"} {
		r.write(path, line, 0o644)
	}

	r.stage()

	if out, err := r.run("zsh", "scripts/jobs/prompts/nicks"); err != nil {
		t.Fatalf("a nick in go.sum or tools/go.mod: %v\n%s", err, out)
	}

	r.write("app/go.mod", line, 0o644)
	r.stage()

	out, err := r.run("zsh", "scripts/jobs/prompts/nicks")
	if err == nil || !strings.Contains(out, "app/go.mod:1:") || strings.Contains(out, "go.sum") || strings.Contains(out, "tools/go.mod") {
		t.Fatalf("the same line in go.mod: err %v, out %q", err, out)
	}
}

// make app-lint runs the script on the live tree: a go test of it would be cached on app/ alone.
func TestRobotSeesUntrackedFiles(t *testing.T) {
	t.Parallel()

	r := newTree(t)
	r.write(".gitignore", "ignored.txt\n", 0o644)
	r.stage()
	r.write("new.txt", Of("steward").Nick+"\n", 0o644)
	r.write("ignored.txt", Of("steward").Nick+"\n", 0o644)

	out, err := r.run("zsh", "scripts/jobs/prompts/nicks")
	if err == nil || !strings.Contains(out, "new.txt:1:") || strings.Contains(out, "ignored.txt") {
		t.Fatalf("a nick in an untracked file: err %v, out %q", err, out)
	}
}

func TestRobotCoversNewNick(t *testing.T) {
	t.Parallel()

	r := newTree(t)
	grown := strings.Replace(string(source), "agents:\n", "agents:\n  - {name: zz, nick: Fresh, kind: k, department: d, title: Z}\n", 1)
	r.write("app/internal/agents/agents.yml", grown, 0o644)
	r.write("c.txt", "a fresh start\n", 0o644)
	r.stage()

	out, err := r.run("zsh", "scripts/jobs/prompts/nicks")
	if err == nil || !strings.Contains(out, "c.txt:1:") {
		t.Fatalf("a nick added to the source: err %v, out %q", err, out)
	}
}
