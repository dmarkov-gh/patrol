package sandboxset

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

type decoded struct{ excluded, write, domains []string }

func decode(t *testing.T, s string) (d decoded, bind bool) {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	bind, _ = doc["sandbox"].(map[string]any)["network"].(map[string]any)["allowLocalBinding"].(bool)

	return decoded{
		list(doc, "sandbox", "excludedCommands"),
		list(doc, "sandbox", "filesystem", "allowWrite"),
		list(doc, "sandbox", "network", "allowedDomains"),
	}, bind
}

func TestSettingsMergesBothFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{
		"permissions":{"additionalDirectories":["/repos"],"deny":["Bash(x)"]},
		"sandbox":{"filesystem":{"denyWrite":["./a"]},"network":{"allowedDomains":["a.dev","b.dev"],"allowLocalBinding":true},"excludedCommands":["kubectl *"]}}`)
	write(t, filepath.Join(root, "local", "claude", "settings.json"), `{
		"permissions":{"additionalDirectories":["/repos","/more"]},
		"sandbox":{"network":{"allowedDomains":["b.dev","c.dev"]},"excludedCommands":["db *"],"filesystem":{"allowWrite":["/w"]}}}`)

	s, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	o, bind := decode(t, s)
	if want := []string{"a.dev", "b.dev", "c.dev"}; !slices.Equal(o.domains, want) {
		t.Errorf("domains %v, want %v", o.domains, want)
	}

	if want := []string{"kubectl *", "db *"}; !slices.Equal(o.excluded, want) {
		t.Errorf("excluded %v, want %v", o.excluded, want)
	}

	if want := []string{"/repos", "/w", "/more"}; !slices.Equal(o.write, want) {
		t.Errorf("allowWrite %v, want %v", o.write, want)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	if got, want := list(doc, "permissions", "additionalDirectories"), []string{"/repos", "/more"}; !slices.Equal(got, want) {
		t.Errorf("additionalDirectories %v, want %v", got, want)
	}

	if !bind {
		t.Error("allowLocalBinding not set")
	}

	for _, bad := range []string{`"./a"`, "Bash(x)"} {
		if strings.Contains(s, bad) {
			t.Errorf("%s copied: %s", bad, s)
		}
	}
}

func TestSettingsLocksPatrolFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	repos := filepath.Join(filepath.Dir(root), "repos")

	locked, err := Settings(testRoles, root, repos, nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(locked), &doc); err != nil {
		t.Fatal(err)
	}

	deny, denyWrite := list(doc, "permissions", "deny"), list(doc, "sandbox", "filesystem", "denyWrite")
	for _, want := range []string{"Edit(/" + root + "/app/**)", "Edit(/" + root + "/.claude/**)", "Edit(/" + root + "/Makefile)",
		"Edit(/" + repos + "/**)", "Edit(/" + root + "/_work/issues/build/**)", "Edit(/" + root + "/tools/**)"} {
		if !slices.Contains(deny, want) {
			t.Errorf("deny lacks %s: %v", want, deny)
		}
	}

	for _, want := range []string{filepath.Join(root, "scripts"), filepath.Join(root, "bin"), filepath.Join(root, "CLAUDE.md"),
		filepath.Join(root, "docs"), filepath.Join(root, "tools"), filepath.Join(root, "_work", ".git"), filepath.Join(root, "local", ".git"), filepath.Join(root, "_work", "issues", "build")} {
		if !slices.Contains(denyWrite, want) {
			t.Errorf("denyWrite lacks %s: %v", want, denyWrite)
		}
	}

	checkLocked(t, root, true, denyWrite, deny, ".git", "node_modules", "ui/node_modules", "_work/issues/lanes",
		"_work/node_modules", "_work/issues/node_modules", "_work/issues/batch", "_work/issues/main")

	for _, session := range []string{"chat-0102-1504", "chat-DEMO-1", "chat-review-7"} {
		s, serr := SettingsFor(testRoles, root, repos, session, nil)
		if serr != nil {
			t.Fatal(serr)
		}

		chatWrite, chatDeny := denied(t, s)
		checkLocked(t, root, true, chatWrite, chatDeny, "_work/issues/lanes", "_work/issues/batch", "_work/issues/main")
	}

	for _, f := range []string{"package.json", "tsconfig.json", "_work/package.json", "_work/tsconfig.json",
		"_work/issues/package.json", "_work/issues/tsconfig.json"} {
		p := filepath.Join(root, f)
		if !slices.Contains(denyWrite, p) || !slices.Contains(deny, "Edit(/"+p+")") {
			t.Errorf("%s not locked: %v %v", f, denyWrite, deny)
		}
	}

	for _, open := range []string{filepath.Join(root, "_work"), filepath.Join(root, "_work", "issues"), repos} {
		if slices.Contains(denyWrite, open) {
			t.Errorf("%s locked for Bash: %v", open, denyWrite)
		}
	}
}

func TestSettingsDenyHostCaches(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	write(t, filepath.Join(root, ".claude", "settings.json"), `{"sandbox":{"filesystem":{"allowWrite":["`+home+`/Library/Caches"]}}}`)

	caches := filepath.Join(home, "Library", "Caches", "patrol-host")
	tree := filepath.Join(lanes(root), "s7")

	for name, build := range map[string]func() (string, error){
		"settings":   func() (string, error) { return Settings(testRoles, root, "/repos", nil) },
		"coder step": func() (string, error) { return StepSettings(testRoles, root, "/repos", "coder", 7, nil) },
		"lead step":  func() (string, error) { return StepSettings(testRoles, root, "/repos", "lead", 7, nil) },
		"area run":   func() (string, error) { return SettingsFor(testRoles, root, "/repos", "area:keeper:1", nil) },
		"worktree chat": func() (string, error) {
			return WorktreeChatSettings(testRoles, root, "/repos", "chat-agent-coder", tree, nil)
		},
	} {
		s, err := build()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		var doc map[string]any
		if err = json.Unmarshal([]byte(s), &doc); err != nil {
			t.Fatal(err)
		}

		if denyWrite := list(doc, "sandbox", "filesystem", "denyWrite"); !slices.Contains(denyWrite, caches) {
			t.Errorf("%s: denyWrite lacks %s: %v", name, caches, denyWrite)
		}

		deny := list(doc, "permissions", "deny")
		for _, want := range []string{"Edit(/" + caches + ")", "Edit(/" + caches + "/**)"} {
			if !slices.Contains(deny, want) {
				t.Errorf("%s: deny lacks %s", name, want)
			}
		}
	}

	t.Setenv("HOME", "")

	if _, err := StepSettings(testRoles, root, "/repos", "coder", 7, nil); err == nil {
		t.Error("settings built without a home")
	}
}

func TestSettingsForLocksOtherAgentFolders(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	guard, keeper, all := filepath.Join(root, AgentDir("guard")), filepath.Join(root, AgentDir("keeper")),
		filepath.Join(root, AgentsDir)

	for _, c := range []struct {
		session                              string
		guardLocked, keeperLocked, allLocked bool
	}{
		{"area:guard:3", false, true, false},
		{"area:renovator:3", true, true, false},
		{"ask:guard:3", false, false, true},
		{"K-1", false, false, true},
		{"area:nobody:3", false, false, true},
		{"item:4:steward:1", false, false, true},
	} {
		s, err := SettingsFor(testRoles, root, "", c.session, nil)
		if err != nil {
			t.Fatal(err)
		}

		var doc map[string]any
		if err = json.Unmarshal([]byte(s), &doc); err != nil {
			t.Fatal(err)
		}

		denyWrite := list(doc, "sandbox", "filesystem", "denyWrite")
		deny := LockDeny(testRoles, root, "", c.session)

		for path, locked := range map[string]bool{guard: c.guardLocked, keeper: c.keeperLocked, all: c.allLocked} {
			if slices.Contains(denyWrite, path) != locked || slices.Contains(deny, "Edit(/"+path+"/**)") != locked {
				t.Errorf("%s: %s locked want %v: %v", c.session, path, locked, denyWrite)
			}
		}

		if !slices.Contains(denyWrite, filepath.Join(root, "app")) {
			t.Errorf("%s: app not locked: %v", c.session, denyWrite)
		}
	}
}

// checkLocked fails for each root-relative path whose lock in denyWrite and deny differs from want.
func checkLocked(t *testing.T, root string, want bool, denyWrite, deny []string, paths ...string) {
	t.Helper()

	for _, d := range paths {
		p := filepath.Join(root, d)
		if slices.Contains(denyWrite, p) != want || slices.Contains(deny, "Edit(/"+p+"/**)") != want {
			t.Errorf("%s locked want %v: %v %v", d, want, denyWrite, deny)
		}
	}
}

// tasksRoot is a root whose _work/_tasks holds the logs, a jobs dir and no database.
func tasksRoot(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	for _, name := range []string{"patrol.log", "patrol.log.1", "patrol.log.4", "jobs/x"} {
		write(t, filepath.Join(root, TasksDir, name), "x")
	}

	return root
}

func TestSettingsDenyTasksRead(t *testing.T) {
	t.Parallel()

	root := tasksRoot(t)

	for name, build := range map[string]func() (string, error){
		"Settings":       func() (string, error) { return Settings(testRoles, root, "", nil) },
		"SettingsFor":    func() (string, error) { return SettingsFor(testRoles, root, "", "chat-X", nil) },
		"StepSettings":   func() (string, error) { return StepSettings(testRoles, root, "", "designer", 7, nil) },
		"SketchSettings": func() (string, error) { return SketchSettings(testRoles, root, "", "chat-agent-designer", "s", nil) },
	} {
		s, err := build()
		if err != nil {
			t.Fatal(err)
		}

		var doc map[string]any
		if err = json.Unmarshal([]byte(s), &doc); err != nil {
			t.Fatal(err)
		}

		deny, denyRead := list(doc, "permissions", "deny"), list(doc, "sandbox", "filesystem", "denyRead")

		for _, f := range []string{"patrol.db", "patrol.db-wal", "patrol.db-shm", "backup", "devkube-auth", "remote-lan", "jobs"} {
			p := filepath.Join(root, TasksDir, f)
			if !slices.Contains(denyRead, p) || !slices.Contains(deny, "Read(/"+p+")") || !slices.Contains(deny, "Read(/"+p+"/**)") {
				t.Errorf("%s: %s not denied for Read: %v %v", name, f, deny, denyRead)
			}
		}
	}
}

func TestSettingsTasksReadableOpen(t *testing.T) {
	t.Parallel()

	root := tasksRoot(t)

	s, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"patrol.log", "patrol.log.1", "patrol.log.2", "patrol.log.3", "patrol.log.4"}; !slices.Equal(TasksReadable(), want) {
		t.Errorf("TasksReadable %v, want %v", TasksReadable(), want)
	}

	for _, name := range TasksReadable() {
		if strings.Contains(s, filepath.Join(root, TasksDir, name)) {
			t.Errorf("%s is denied: %s", name, s)
		}
	}

	if !strings.Contains(s, "Read(/"+filepath.Join(root, TasksDir, "jobs")+")") {
		t.Errorf("jobs is not denied: %s", s)
	}
}

func TestStepSettingsOpensOwnRuns(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)
	write(t, filepath.Join(root, AgentDir("designer"), "extra.txt"), "x")
	write(t, filepath.Join(root, RunDir("designer", "step-1"), "a.png"), "x")
	write(t, filepath.Join(root, AgentDir("stray"), "a"), "x")

	for _, lane := range []string{"i7", "s7", "i2"} {
		write(t, filepath.Join(lanes(root), lane, "a.go"), "x")
	}

	s, err := StepSettings(testRoles, root, "", "designer", 7, nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	denyWrite, deny := list(doc, "sandbox", "filesystem", "denyWrite"), list(doc, "permissions", "deny")
	own := AgentDir("designer")

	checkLocked(t, root, true, denyWrite, deny, AgentDir("renovator"), AgentDir("stray"), own+"/notes.md", own+"/files", own+"/plans",
		own+"/extra.txt", "app")
	checkLocked(t, root, false, denyWrite, deny, AgentsDir, own, own+"/runs", RunDir("designer", "step-1"))

	if !slices.Contains(deny, "Edit(/"+filepath.Join(root, own, "notes.md")+")") {
		t.Errorf("notes.md not denied as a file: %v", deny)
	}

	for role, lanesLocked := range map[string]bool{"lead": true, "reviewer": true, "designer": true, "coder": false} {
		s, err = StepSettings(testRoles, root, "", role, 7, nil)
		if err != nil {
			t.Fatal(err)
		}

		var step map[string]any
		if err = json.Unmarshal([]byte(s), &step); err != nil {
			t.Fatal(err)
		}

		denyWrite, deny = list(step, "sandbox", "filesystem", "denyWrite"), list(step, "permissions", "deny")

		checkLocked(t, root, true, denyWrite, deny, ".git", "node_modules", "ui/node_modules", "_work/issues/batch",
			"_work/issues/main")
		checkLocked(t, root, lanesLocked, denyWrite, deny, "_work/issues/lanes")
		checkLocked(t, root, false, denyWrite, deny, "_work/issues/lanes/i7")
		checkLocked(t, root, !lanesLocked, denyWrite, deny, "_work/issues/lanes/i2", "_work/issues/lanes/s7")
	}

	whole, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(whole, filepath.Join(root, AgentsDir)+`"`) {
		t.Errorf("Settings no longer locks AgentsDir whole: %s", whole)
	}
}

func TestStepSettingsDenyBesideGate(t *testing.T) {
	t.Parallel()

	root, repos := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	for _, f := range []string{"local/repos.md", "local/repositories.yaml", "_work/tasks/A-1/task.md", "_work/cmux/a",
		"_work/shared/make/a", "_work/issues/preview.lock", "_work/shared/items/7/a.md"} {
		write(t, filepath.Join(root, f), "x")
	}

	beside := []string{"local", "_work/tasks", "_work/cmux", "_work/shared/make", "_work/issues/preview.lock"}

	for _, entry := range []string{"", "_work/issues/proposed-7/a.md"} {
		open := []string{"_work", "_work/shared", "_work/shared/items", "_work/issues"}

		if entry != "" {
			write(t, filepath.Join(root, entry), "x")
			open = append(open, filepath.Dir(entry))
		}

		for _, role := range []string{"coder", "reviewer"} {
			s, err := StepSettings(testRoles, root, repos, role, 7, nil)
			if err != nil {
				t.Fatal(err)
			}

			denyWrite, deny := denied(t, s)

			checkLocked(t, root, true, denyWrite, deny, beside...)
			checkLocked(t, root, false, denyWrite, deny, open...)
			checkLocked(t, filepath.Dir(repos), true, denyWrite, deny, filepath.Base(repos))
		}
	}
}

func TestWriter(t *testing.T) {
	t.Parallel()

	for session, want := range map[string]string{"area:guard:3": "guard", "area:steward:1": "steward", "area:nobody:1": "",
		"area:planner:1": "", "ask:guard:3": "", "K-1": "", "item:4:steward:1": "", "area:": ""} {
		if got := Writer(session); got != want {
			t.Errorf("Writer(%s) = %q, want %q", session, got, want)
		}
	}

	if got := Writes("area:renovator:2"); got != "_work/team/renovator" {
		t.Errorf("Writes = %q", got)
	}

	for _, agent := range []string{"renovator", "designer"} {
		if got := PlansDir(agent); got != "_work/team/"+agent+"/plans" {
			t.Errorf("PlansDir(%s) = %s", agent, got)
		}
	}
}

func TestRunDir(t *testing.T) {
	t.Parallel()

	if got, want := RunDir("designer", "area-5"), "_work/team/designer/runs/area-5"; got != want {
		t.Errorf("RunDir = %q, want %q", got, want)
	}
}

func TestAgentChatWrites(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	for _, c := range []struct {
		session, writes string
	}{
		{"chat-agent-renovator", AgentDir("renovator")},
		{"chat-agent-coder", AgentDir("coder")},
		{"chat-agent-nobody", ""},
		{"chat-agent-", ""},
		{"chat-DEMO-1", ""},
		{"chat-0102-1504", ""},
	} {
		if got := Writes(c.session); got != c.writes {
			t.Errorf("Writes(%s) = %q, want %q", c.session, got, c.writes)
		}
	}

	own := AgentDir("renovator")
	beside := []string{"local", "_work/tasks", "_work/issues", AgentDir("keeper"), "notes.txt"}

	for _, f := range []string{"local/repos.md", "local/repositories.yaml", "_work/tasks/A-1/task.md",
		"_work/issues/lanes/i2/a.go", AgentDir("keeper") + "/notes.md", own + "/notes.md", "notes.txt"} {
		write(t, filepath.Join(root, f), "x")
	}

	repos := t.TempDir()

	for _, session := range []string{"chat-agent-renovator", "area:renovator:1"} {
		s, err := SettingsFor(testRoles, root, repos, session, nil)
		if err != nil {
			t.Fatal(err)
		}

		denyWrite, deny := denied(t, s)

		checkLocked(t, root, true, denyWrite, deny, beside...)
		checkLocked(t, root, false, denyWrite, deny, "_work", AgentsDir, own, own+"/notes.md")
		checkLocked(t, filepath.Dir(repos), true, denyWrite, deny, filepath.Base(repos))
	}
}

func TestAskSettings(t *testing.T) {
	t.Parallel()

	root, repos := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	for _, f := range []string{"local/repos.md", "_work/team/sage/notes.md", "notes.txt"} {
		write(t, filepath.Join(root, f), "x")
	}

	s, err := AskSettings(testRoles, root, repos, nil)
	if err != nil {
		t.Fatal(err)
	}

	denyWrite, deny := denied(t, s)

	checkLocked(t, root, true, denyWrite, deny, ".claude", "local", "_work", "notes.txt", "_work/issues/lanes")
	checkLocked(t, filepath.Dir(repos), true, denyWrite, deny, filepath.Base(repos))
}

func TestJudgeSettings(t *testing.T) {
	t.Parallel()

	root, repos, transcripts := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)
	write(t, filepath.Join(root, "local", "repos.md"), "x")

	ask, err := AskSettings(testRoles, root, repos, nil)
	if err != nil {
		t.Fatal(err)
	}

	s, err := JudgeSettings(testRoles, root, repos, []string{transcripts}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	denyRead, deny := list(doc, "sandbox", "filesystem", "denyRead"), list(doc, "permissions", "deny")

	work := filepath.Join(root, "_work")

	for _, p := range []string{filepath.Join(work, "issues"), filepath.Join(work, "team"), filepath.Join(work, "tasks"),
		filepath.Join(root, ".run"), transcripts} {
		if !slices.Contains(denyRead, p) || !slices.Contains(deny, "Read(/"+p+")") || !slices.Contains(deny, "Read(/"+p+"/**)") {
			t.Errorf("%s stays readable: denyRead %q, deny %q", p, denyRead, deny)
		}
	}

	if on, ok := doc["autoMemoryEnabled"].(bool); !ok || on {
		t.Errorf("auto memory %v, want it off", doc["autoMemoryEnabled"])
	}

	// The root's own instruction files stay: no pattern reaches outside _work.
	excludes := []string{work + "/**/CLAUDE.md", work + "/**/CLAUDE.local.md", work + "/**/AGENTS.md", work + "/**/.claude/**"}
	if got := list(doc, "claudeMdExcludes"); !slices.Equal(got, excludes) {
		t.Errorf("excluded instruction files %q, want %q", got, excludes)
	}

	askWrite, askDeny := denied(t, ask)
	judgeWrite, _ := denied(t, s)

	if !slices.Equal(judgeWrite, askWrite) || !slices.Equal(deny[:len(askDeny)], askDeny) {
		t.Errorf("denyWrite %q, deny %q; want all of an ask's: %q, %q", judgeWrite, deny, askWrite, askDeny)
	}
}

// denied are the sandbox denyWrite paths and the permission deny rules of settings s.
func denied(t *testing.T, s string) (denyWrite, deny []string) {
	t.Helper()

	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	return list(doc, "sandbox", "filesystem", "denyWrite"), list(doc, "permissions", "deny")
}

func TestSketchSettings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	sketch := filepath.Join(root, "_work", "issues", "lanes", "s5")
	for _, f := range []string{"app/main.go", "ui/src/a.tsx", "ui/package.json", "ui/index.html", "_work/issues/lanes/i2/app/b.go",
		"_work/issues/lanes/s5/app/c.go", "_work/issues/lanes/s5/ui/src/d.tsx", "_work/issues/lanes/s5/ui/package.json",
		"_work/issues/preview.lock", "_work/team/designer/notes.md", "_work/team/keeper/notes.md", "_work/tasks/T-1/task.md", "notes.txt"} {
		write(t, filepath.Join(root, f), "x")
	}

	s, err := SketchSettings(testRoles, root, "", "chat-agent-designer", filepath.Join(sketch, "ui"), nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	denyWrite, deny := list(doc, "sandbox", "filesystem", "denyWrite"), list(doc, "permissions", "deny")

	checkLocked(t, root, true, denyWrite, deny, "app", "ui", "notes.txt", ".claude", "_work/tasks", "_work/issues/lanes/i2",
		"_work/issues/preview.lock", "_work/issues/lanes/s5/app", "_work/issues/lanes/s5/ui/package.json",
		"_work/issues/lanes/s5/ui/index.html", AgentDir("keeper"))
	checkLocked(t, root, false, denyWrite, deny, "_work", "_work/issues", "_work/issues/lanes", "_work/issues/lanes/s5",
		"_work/issues/lanes/s5/ui", "_work/issues/lanes/s5/ui/src", AgentsDir, AgentDir("designer"), AgentDir("designer")+"/notes.md")

	plain, err := SettingsFor(testRoles, root, "", "chat-agent-designer", nil)
	if err != nil {
		t.Fatal(err)
	}

	denyWrite, deny = denied(t, plain)
	checkLocked(t, root, true, denyWrite, deny, "notes.txt", "_work/tasks", "_work/issues")
}

func TestWorktreeChatSettings(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	tree := filepath.Join(root, "_work", "issues", "lanes", "s7")
	for _, f := range []string{"app/main.go", "ui/src/a.tsx", "_work/issues/lanes/i2/app/b.go", "_work/issues/lanes/s7/app/c.go",
		"_work/issues/lanes/s7/ui/package.json", "_work/issues/lanes/s7/.git", "_work/issues/lanes/s7/.claude/settings.json",
		"_work/issues/lanes/s7/.claude/agents/coder.md", "_work/team/coder/notes.md", "_work/team/keeper/notes.md", "notes.txt"} {
		write(t, filepath.Join(root, f), "x")
	}

	s, err := WorktreeChatSettings(testRoles, root, "/repos", "chat-agent-coder", tree, nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	denyWrite, deny := list(doc, "sandbox", "filesystem", "denyWrite"), list(doc, "permissions", "deny")

	checkLocked(t, root, true, denyWrite, deny, "app", "ui", "notes.txt", ".claude", "_work/issues/lanes/i2", AgentDir("keeper"),
		"_work/issues/lanes/s7/.git", "_work/issues/lanes/s7/.claude/settings.json",
		"_work/issues/lanes/s7/.claude/settings.local.json", "_work/issues/lanes/s7/.mcp.json", "_work/issues/lanes/s7/local")
	checkLocked(t, root, false, denyWrite, deny, "_work/issues/lanes/s7", "_work/issues/lanes/s7/app",
		"_work/issues/lanes/s7/ui", "_work/issues/lanes/s7/ui/package.json", "_work/issues/lanes/s7/.claude",
		"_work/issues/lanes/s7/.claude/agents", AgentDir("coder"))

	if !slices.Contains(deny, "Edit(//repos/**)") {
		t.Errorf("REPOS is writable: %v", deny)
	}
}

func TestReposChatSettings(t *testing.T) {
	t.Parallel()

	root, repos := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	for _, f := range []string{"app/main.go", "_work/team/coder/notes.md", "_work/team/keeper/notes.md", "_work/tasks/A-1/task.md"} {
		write(t, filepath.Join(root, f), "x")
	}

	wt := "x/.claude/worktrees/feat/a"
	for _, f := range []string{"x/main.go", "x/.git/config", "x/.claude/settings.json", "x/.claude/worktrees/A-1/f.go",
		"x/.claude/worktrees/feat/b/f.go", wt + "/app/f.go", wt + "/.git", wt + "/.claude/settings.json", wt + "/.mcp.json",
		"g/y/.claude/worktrees/feat/a/f.go", "g/z/main.go", "other/main.go"} {
		write(t, filepath.Join(repos, f), "x")
	}

	trees := []string{filepath.Join(repos, wt), filepath.Join(repos, "g", "y", ".claude", "worktrees", "feat", "a")}

	s, err := ReposChatSettings(testRoles, root, repos, "chat-agent-coder", trees, nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err = json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	denyWrite, deny := list(doc, "sandbox", "filesystem", "denyWrite"), list(doc, "permissions", "deny")

	if slices.Contains(deny, "Edit(/"+repos+"/**)") {
		t.Errorf("REPOS is locked whole: %v", deny)
	}

	checkLocked(t, repos, true, denyWrite, deny, "x/main.go", "x/.git", "x/.claude/settings.json", "x/.claude/worktrees/A-1",
		"x/.claude/worktrees/feat/b", wt+"/.git", wt+"/.claude", wt+"/.mcp.json", "g/z", "other")
	checkLocked(t, repos, false, denyWrite, deny, wt, wt+"/app", "g/y/.claude/worktrees/feat/a", "x/.claude/worktrees")
	checkLocked(t, root, true, denyWrite, deny, "app", "_work/tasks", AgentDir("keeper"))
	checkLocked(t, root, false, denyWrite, deny, AgentDir("coder"))
}

func TestUnlockedHasNoLock(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	unlocked, err := Unlocked(root)
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"denyWrite", "denyRead", `"deny"`, "Read(", "_tasks"} {
		if strings.Contains(unlocked, bad) {
			t.Errorf("unlocked has %s: %s", bad, unlocked)
		}
	}
}

func TestSettingsMergesAutoMode(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"),
		`{"autoMode":{"environment":["$defaults","kind"],"allow":["$defaults","read"]}}`)
	write(t, filepath.Join(root, "local", "claude", "settings.json"),
		`{"autoMode":{"environment":["$defaults","site"],"soft_deny":["x"]}}`)

	s, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	if got, want := list(doc, "autoMode", "environment"), []string{"$defaults", "kind", "site"}; !slices.Equal(got, want) {
		t.Errorf("environment %v, want %v", got, want)
	}

	if got, want := list(doc, "autoMode", "allow"), []string{"$defaults", "read"}; !slices.Equal(got, want) {
		t.Errorf("allow %v, want %v", got, want)
	}

	if strings.Contains(s, "soft_deny") {
		t.Errorf("soft_deny copied: %s", s)
	}
}

func TestSettingsWithoutLocalFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{"sandbox":{"excludedCommands":["glab *"]}}`)

	s, err := Settings(testRoles, root, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	o, bind := decode(t, s)
	if !slices.Equal(o.excluded, []string{"glab *"}) || bind {
		t.Errorf("got %s", s)
	}

	if strings.Contains(s, "autoMode") {
		t.Errorf("autoMode emitted: %s", s)
	}
}

func TestSettingsPassesWeakerNetworkIsolation(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]bool{
		`{"sandbox":{"enableWeakerNetworkIsolation":true}}`:  true,
		`{"sandbox":{"enableWeakerNetworkIsolation":false}}`: false,
		`{"sandbox":{}}`: false,
	} {
		root := t.TempDir()
		write(t, filepath.Join(root, ".claude", "settings.json"), body)

		s, err := Settings(testRoles, root, "", nil)
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(s, `"enableWeakerNetworkIsolation":true`); got != want {
			t.Errorf("%s: passed %t, want %t: %s", body, got, want, s)
		}
	}
}

func TestSettingsLocalFalseOverridesTrue(t *testing.T) {
	t.Parallel()

	for local, want := range map[string]bool{
		`{"sandbox":{"enableWeakerNetworkIsolation":false}}`: false,
		`{}`: true,
	} {
		root := t.TempDir()
		write(t, filepath.Join(root, ".claude", "settings.json"), `{"sandbox":{"enableWeakerNetworkIsolation":true}}`)
		write(t, filepath.Join(root, "local", "claude", "settings.json"), local)

		s, err := Settings(testRoles, root, "", nil)
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(s, `"enableWeakerNetworkIsolation":true`); got != want {
			t.Errorf("local %s: passed %t, want %t: %s", local, got, want, s)
		}

		if !want && strings.Contains(s, "enableWeakerNetworkIsolation") {
			t.Errorf("local %s: key emitted: %s", local, s)
		}
	}
}

func TestSettingsMissingRepoFile(t *testing.T) {
	t.Parallel()

	if _, err := Settings(testRoles, t.TempDir(), "", nil); err == nil {
		t.Error("want an error without .claude/settings.json")
	}
}

func TestSettingsEnabledPlugins(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)

	plugins := map[string]bool{"a@m": false, "b@m": true}

	s, err := Settings(testRoles, root, "", plugins)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]json.RawMessage

	if err = json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}

	var enabled map[string]bool

	if err = json.Unmarshal(doc["enabledPlugins"], &enabled); err != nil || !maps.Equal(enabled, plugins) {
		t.Errorf("enabledPlugins %v %v, want %v", enabled, err, plugins)
	}

	s, err = SettingsFor(testRoles, root, "", "area:x:1", plugins)
	if err != nil || !strings.Contains(s, `"enabledPlugins":{"a@m":false,"b@m":true}`) {
		t.Errorf("SettingsFor: %v %s", err, s)
	}

	s, err = Settings(testRoles, root, "", nil)
	if err != nil || strings.Contains(s, "enabledPlugins") {
		t.Errorf("nil map: %v %s", err, s)
	}
}

func TestInstalled(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{"enabledPlugins":{"repo@m":false}}`)
	write(t, filepath.Join(root, "local", "claude", "settings.json"), `{"enabledPlugins":{"local@patrol-local":true}}`)

	dir := filepath.Join(t.TempDir(), "cfg")
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"), `{"version":2,"plugins":{"inst@m":[{}]}}`)
	write(t, filepath.Join(dir, "settings.json"), `{"enabledPlugins":{"user@m":true}}`)

	got := Installed(root, []string{dir, filepath.Join(t.TempDir(), "none")})

	want := slices.Concat(builtinPlugins(), []string{"inst@m", "local@patrol-local", "repo@m", "user@m"})
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("installed %v, want %v", got, want)
	}
}

func TestInstalledHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"home@m":true}}`)

	if got := Installed(t.TempDir(), nil); !slices.Contains(got, "home@m") {
		t.Errorf("home .claude not read: %v", got)
	}
}

func TestSettingsForOpensGrantedDocs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, ".claude", "settings.json"), `{}`)
	write(t, filepath.Join(root, "docs", "architecture.md"), "")
	write(t, filepath.Join(root, "docs", "sessions.md"), "")

	for _, c := range []struct {
		session            string
		docs, arch, others bool
	}{
		{"area:renovator:3", false, false, true},
		{"area:keeper:3", true, false, false},
	} {
		s, err := SettingsFor(testRoles, root, "", c.session, nil)
		if err != nil {
			t.Fatal(err)
		}

		var doc map[string]any
		if err = json.Unmarshal([]byte(s), &doc); err != nil {
			t.Fatal(err)
		}

		denyWrite := list(doc, "sandbox", "filesystem", "denyWrite")
		deny := LockDeny(testRoles, root, "", c.session)

		for path, locked := range map[string]bool{"docs": c.docs, "docs/architecture.md": c.arch, "docs/sessions.md": c.others} {
			p := filepath.Join(root, path)
			if slices.Contains(denyWrite, p) != locked || slices.Contains(deny, "Edit(/"+p+"/**)") != locked {
				t.Errorf("%s: %s locked want %v: %v %v", c.session, path, locked, denyWrite, deny)
			}
		}
	}
}

func TestDocsLocksSpareGrants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	for _, f := range []string{"docs/architecture.md", "docs/sessions.md", "docs/ui/design.md"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(root, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := docsLocks(root, nil); !slices.Equal(got, []string{"docs"}) {
		t.Errorf("no grant locks %v", got)
	}

	if got := docsLocks(root, []string{"docs/architecture.md"}); !slices.Equal(got, []string{"docs/sessions.md", "docs/ui"}) {
		t.Errorf("a grant locks %v", got)
	}

	if got := docsLocks(root, []string{"docs/ui/design.md"}); !slices.Equal(got, []string{"docs/architecture.md", "docs/sessions.md"}) {
		t.Errorf("a nested grant locks %v", got)
	}

	dirs := lockDirs(testRoles, root, "renovator", "")
	if slices.Contains(dirs, "docs") || !slices.Contains(dirs, "docs/sessions.md") || slices.Contains(dirs, "docs/architecture.md") {
		t.Errorf("the renovator's locks %v", dirs)
	}

	if dirs = lockDirs(testRoles, root, "guard", ""); !slices.Contains(dirs, "docs") {
		t.Errorf("guard's locks %v", dirs)
	}
}
