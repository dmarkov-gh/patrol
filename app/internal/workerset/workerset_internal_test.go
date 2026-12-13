package workerset

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/perm"
	"patrol/internal/repotest"
)

func write(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil { //nolint:gosec // test temp path
		t.Fatal(err)
	}
}

func fixture(t *testing.T, tmpl string) string {
	t.Helper()

	root := filepath.Join(t.TempDir(), "planner")
	write(t, filepath.Join(root, ".claude", "worker", "settings.json"), tmpl)

	return root
}

func TestRender(t *testing.T) {
	t.Parallel()
	root := fixture(t, `{"a": {"cmd": "{{ROOT}}/bin/x", "up": "{{ROOT_PARENT}}", "repos": "{{REPOS}}"}, "permissions": {"allow": ["Bash(base)"]}, "sandbox": {"excludedCommands": ["x"]}}`)

	out, err := Render(root, `/r/"q"`, false)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{`"cmd": "` + root + `/bin/x"`, `"up": "` + filepath.Dir(root) + `"`, `"repos": "/r/\"q\""`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}

	write(t, filepath.Join(root, "local", "claude", "worker.json"),
		`{"permissions": {"allow": ["Bash(a)", "Bash(a)"]}, "sandbox": {"excludedCommands": ["x", "y"]}}`)

	out, err = Render(root, "/r", true)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{`"Bash(base)"`, `"Bash(a)"`, `"x"`, `"y"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("merged: missing %s in %s", want, out)
		}
	}

	if strings.Count(string(out), `"Bash(a)"`) != 1 {
		t.Errorf("duplicate: %s", out)
	}

	plain, err := Render(root, "/r", false)
	if err != nil || strings.Contains(string(plain), `"Bash(a)"`) {
		t.Errorf("without local: %v %s", err, plain)
	}
}

func TestRenderErrors(t *testing.T) {
	t.Parallel()
	root := fixture(t, `{"a": "{{ROOT}}"}`)

	if _, err := Render("/x y", "/r", false); !errors.Is(err, ErrRender) {
		t.Errorf("unsafe root: %v", err)
	}

	if _, err := Render(filepath.Join(root, "none"), "/r", false); !errors.Is(err, ErrRender) {
		t.Errorf("missing template: %v", err)
	}

	write(t, filepath.Join(root, ".claude", "worker", "settings.json"), `{"a": "{{OTHER}}"}`)

	if _, err := Render(root, "/r", false); !errors.Is(err, ErrRender) {
		t.Errorf("leftover: %v", err)
	}

	write(t, filepath.Join(root, ".claude", "worker", "settings.json"), `{"a": 1}`)
	write(t, filepath.Join(root, "local", "claude", "worker.json"), `{"a": `)

	if _, err := Render(root, "/r", true); !errors.Is(err, ErrRender) {
		t.Errorf("bad local: %v", err)
	}

	if _, err := Render(root, "/r", false); err != nil {
		t.Errorf("local ignored: %v", err)
	}
}

func TestWrite(t *testing.T) {
	t.Parallel()
	root := fixture(t, `{"a": "{{ROOT}}"}`)

	for range 2 {
		dst, err := Write(root, "/r", "coder", nil)
		if err != nil {
			t.Fatal(err)
		}

		if dst != filepath.Join(root, "bin", "worker-settings-coder.json") {
			t.Errorf("path %s", dst)
		}

		b, err := os.ReadFile(dst)
		if err != nil || !strings.Contains(string(b), root) {
			t.Errorf("content %v %s", err, b)
		}
	}

	entries, _ := os.ReadDir(filepath.Join(root, "bin"))
	if len(entries) != 1 {
		t.Errorf("temp files left: %v", entries)
	}
}

func TestRenderPluginsOff(t *testing.T) {
	t.Parallel()

	root := fixture(t, `{"enabledPlugins": {"old@m": false, "kept@m": true}, "a": 1}`)

	enabled := func(plugins map[string]bool) map[string]bool {
		t.Helper()

		out, err := render(root, "/r", true, plugins)
		if err != nil {
			t.Fatal(err)
		}

		var doc map[string]json.RawMessage

		if err = json.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}

		var enabled map[string]bool

		if err = json.Unmarshal(doc["enabledPlugins"], &enabled); err != nil {
			t.Fatal(err)
		}

		return enabled
	}

	got := enabled(map[string]bool{"kept@m": false, "new@m": false, "local@x": true})
	if want := map[string]bool{"old@m": false, "kept@m": false, "new@m": false, "local@x": true}; !maps.Equal(got, want) {
		t.Errorf("enabledPlugins %v, want %v", got, want)
	}

	if got, want := enabled(nil), map[string]bool{"old@m": false, "kept@m": true}; !maps.Equal(got, want) {
		t.Errorf("nil map: %v, want the template's %v", got, want)
	}
}

func TestWritePluginsOff(t *testing.T) {
	t.Parallel()

	root := fixture(t, `{"a": 1}`)

	dst, err := Write(root, "/r", "coder", map[string]bool{"x@m": false})
	if err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(dst)
	if err != nil || !strings.Contains(string(b), `"x@m": false`) {
		t.Errorf("written %v %s", err, b)
	}
}

func TestWriteRolesApart(t *testing.T) {
	t.Parallel()

	root := fixture(t, `{"a": 1}`)

	testerFile, err := Write(root, "/r", "tester", map[string]bool{"local@patrol-local": true})
	if err != nil {
		t.Fatal(err)
	}

	coder, err := Write(root, "/r", "coder", map[string]bool{"local@patrol-local": false})
	if err != nil {
		t.Fatal(err)
	}

	if testerFile == coder {
		t.Fatalf("one file %s for two roles", testerFile)
	}

	for path, want := range map[string]string{testerFile: `"local@patrol-local": true`, coder: `"local@patrol-local": false`} {
		b, rerr := os.ReadFile(path)
		if rerr != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s: %v %s, want %s", path, rerr, b, want)
		}
	}
}

func TestWriteBadRole(t *testing.T) {
	t.Parallel()

	root := fixture(t, `{"a": 1}`)

	for _, role := range []string{"a/b", "../x", "..", "", "Coder"} {
		if _, err := Write(root, "/r", role, nil); !errors.Is(err, ErrRender) {
			t.Errorf("role %q: %v", role, err)
		}
	}

	if _, err := os.Stat(filepath.Join(root, "bin")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("bin written: %v", err)
	}
}

func TestRepoTemplate(t *testing.T) {
	t.Parallel()

	src, err := os.ReadFile(repotest.Path(".claude", "worker", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(src), "/Users/") {
		t.Error("the template names a home directory")
	}

	root := fixture(t, string(src))

	out, err := Render(root, "/repos", true)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(out), root+"/bin/patrol hook bash") {
		t.Errorf("no hook bash command in %s", out)
	}

	if n := strings.Count(string(out), root+"/bin/patrol hook bash || {"); n != 2 {
		t.Errorf("%d hook bash commands carry the fallback, want 2, in %s", n, out)
	}

	if !strings.Contains(string(out), "exit 2; }") {
		t.Errorf("no exit 2 fallback in %s", out)
	}

	if !strings.Contains(string(out), root+"/bin/patrol hook ran") {
		t.Errorf("no hook ran command in %s", out)
	}

	checkDraftsRules(t, root, out)

	for _, name := range []string{"devkube-auth", "remote-lan"} {
		dir := root + "/.run/" + name
		for _, want := range []string{`"Read(/` + dir + `/**)"`, `"` + dir + `"`} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s is readable: no %s", name, want)
			}
		}
	}
}

// checkDraftsRules: a part's drafts dir under its task's card dir is writable, every other path under _work/issues
// and _work/shared/items stays denied, and `patrol propose` is allowed and runs outside the sandbox.
func checkDraftsRules(t *testing.T, root string, out []byte) {
	t.Helper()

	var doc struct {
		Permissions struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
		Sandbox struct {
			ExcludedCommands []string `json:"excludedCommands"` //nolint:tagliatelle // Claude settings key
		} `json:"sandbox"`
	}

	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}

	rules := perm.Compile([]perm.Source{{Name: "worker", Anchor: root, Data: out}}, filepath.Join(root, "wt"), root)
	work := filepath.Join(root, "_work")

	for path, denied := range map[string]bool{
		filepath.Join(work, "tasks", "K-1", "proposed-5", "a.md"): false,
		filepath.Join(work, "issues", "proposed-5", "a.md"):       true,
		filepath.Join(work, "issues", "planner", "a.md"):          true,
		filepath.Join(work, "shared", "items", "5", "a.md"):       true,
		filepath.Join(work, "tasks", "K-1", "task.md"):            true,
	} {
		if _, got := rules.Deny(path); got != denied {
			t.Errorf("%s denied = %v, want %v", path, got, denied)
		}
	}

	for _, want := range []string{"Edit(/" + root + "/_work/tasks/*/proposed-*/**)", "Bash(" + root + "/bin/patrol propose *)", "Bash(scripts/withdrafts *)", "Bash(scripts/onbase *)"} {
		if !slices.Contains(doc.Permissions.Allow, want) {
			t.Errorf("allow lacks %s", want)
		}
	}

	if !slices.Contains(doc.Permissions.Deny, "Edit(/"+root+"/_work/issues/**)") {
		t.Error("deny lacks the issues rule")
	}

	if !slices.Contains(doc.Sandbox.ExcludedCommands, root+"/bin/patrol propose *") {
		t.Errorf("excludedCommands lacks propose: %v", doc.Sandbox.ExcludedCommands)
	}

	checkUnsandboxed(t, root, doc.Permissions.Allow, doc.Sandbox.ExcludedCommands, "ask", "issue add", "repos-sync", "repos list", "repos show", "repos tags",
		"repos get", "proposal list", "proposal show", "area list", "issue all", "issue closed", "issue find", "issue groups",
		"issue list", "issue overlap", "issue show", "issue watch", "item ask", "item show", "part show", "review list",
		"review show", "checks main", "checks times", "checks wall")

	for _, verb := range []string{"repos list", "proposal list", "area list", "issue all", "issue closed", "issue groups",
		"issue list", "issue watch", "review list", "checks main", "checks times", "checks wall"} {
		cmd := root + "/bin/patrol " + verb
		if !slices.Contains(doc.Permissions.Allow, "Bash("+cmd+")") || !slices.Contains(doc.Sandbox.ExcludedCommands, cmd) {
			t.Errorf("bare patrol %s: allow %v, excludedCommands %v", verb, doc.Permissions.Allow, doc.Sandbox.ExcludedCommands)
		}
	}

	if !slices.Contains(doc.Permissions.Deny, "Bash(git -C *)") {
		t.Error("deny lacks git -C")
	}
}

func checkUnsandboxed(t *testing.T, root string, allow, excluded []string, verbs ...string) {
	t.Helper()

	for _, verb := range verbs {
		cmd := root + "/bin/patrol " + verb + " *"
		if !slices.Contains(allow, "Bash("+cmd+")") || !slices.Contains(excluded, cmd) {
			t.Errorf("patrol %s: allow %v, excludedCommands %v", verb, allow, excluded)
		}
	}
}

func TestLocalAllowlist(t *testing.T) {
	t.Parallel()
	root := fixture(t, `{"sandbox": {"enabled": true}}`)

	for key, doc := range map[string]string{
		"sandbox.enabled":         `{"sandbox": {"enabled": false}}`,
		"hooks":                   `{"hooks": {}}`,
		"statusLine":              `{"statusLine": {"type": "command"}}`,
		"disableAllHooks":         `{"disableAllHooks": true}`,
		"permissions.defaultMode": `{"permissions": {"defaultMode": "bypassPermissions"}}`,
		"env":                     `{"env": {"A": "b"}}`,
		"permissions.allow":       `{"permissions": {"allow": "Bash(x)"}}`,
	} {
		write(t, filepath.Join(root, "local", "claude", "worker.json"), doc)

		if _, err := Render(root, "/r", true); !errors.Is(err, ErrRender) || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", key, err)
		}
	}
}
