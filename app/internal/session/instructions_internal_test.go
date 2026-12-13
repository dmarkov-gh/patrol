package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func putFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()

	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readString(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func TestStepInstructionsPicksUnconditionalFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	taken := []string{
		"home/.claude/CLAUDE.md", "home/CLAUDE.md", "home/repo/CLAUDE.md", "home/repo/.claude/CLAUDE.md",
		"home/repo/.claude/rules/free.md", "home/repo/.claude/rules/sub/titled.md", "home/repo/CLAUDE.local.md",
	}
	left := []string{
		"home/.claude/rules/own.md", "home/repo/.claude/rules/scoped.md", "home/repo/.claude/rules/broken.md",
		"home/repo/.claude/rules/import.md", "home/repo/sub/CLAUDE.md",
	}
	bodies := map[string]string{
		"home/repo/CLAUDE.md":                   "mention `@human` and a@example.com\n```\n@types/node\n```\n",
		"home/repo/.claude/rules/sub/titled.md": "---\ntitle: x\n---\nbody of titled\n",
		"home/repo/.claude/rules/scoped.md":     "---\npaths:\n  - \"app/**\"\n---\nbody of scoped\n",
		"home/repo/.claude/rules/broken.md":     "---\npaths: **/*.go\n---\nbody of broken\n",
		"home/repo/.claude/rules/import.md":     "see @docs/more.md\nbody of import\n",
	}

	files := map[string]string{}
	for _, f := range append(slices.Clone(taken), left...) {
		files[f] = "body of " + f + "\n"
		if b, ok := bodies[f]; ok {
			files[f] = b
		}
	}

	putFiles(t, root, files)

	text, excluded, err := stepInstructions(filepath.Join(root, "home", ".claude"), filepath.Join(root, "home", "repo"), false)
	if err != nil {
		t.Fatal(err)
	}

	got := slices.DeleteFunc(excluded, func(f string) bool { return !strings.HasPrefix(f, root) })
	want := make([]string, len(taken))

	for i, f := range taken {
		want[i] = filepath.Join(root, f)
	}

	if !slices.Equal(got, want) {
		t.Fatalf("excluded\n%q\nwant\n%q", got, want)
	}

	for _, f := range taken {
		if !strings.Contains(text, strings.TrimSpace(files[f])) && !strings.HasSuffix(f, "titled.md") {
			t.Errorf("%s is not in the text", f)
		}
	}

	for _, s := range []string{"body of titled", "## user CLAUDE.md", "## .claude/rules/free.md", "## " + filepath.Join(root, "home", "CLAUDE.md")} {
		if !strings.Contains(text, s) {
			t.Errorf("no %q in the text", s)
		}
	}

	for _, s := range []string{"body of home/.claude/rules/own.md", "body of scoped", "body of broken", "body of import", "body of home/repo/sub", "title: x"} {
		if strings.Contains(text, s) {
			t.Errorf("%q is in the text", s)
		}
	}
}

func TestStepInstructionsSameAcrossWorktrees(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	files := map[string]string{"CLAUDE.md": "shared\n"}

	for _, w := range []string{"one", "two"} {
		files[w+"/CLAUDE.md"] = "project\n"
		files[w+"/.claude/rules/a.md"] = "rule\n"
	}

	putFiles(t, root, files)

	config := t.TempDir()
	text := func(w string) string {
		got, _, err := stepInstructions(config, filepath.Join(root, w), false)
		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(got, filepath.Join(root, w)) {
			t.Errorf("worktree path in the text:\n%s", got)
		}

		return got
	}

	if one, two := text("one"), text("two"); one == "" || one != two {
		t.Fatalf("texts differ:\n%s\n---\n%s", one, two)
	}
}

func TestStepInstructionsDedupsSymlinkedConfigDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	putFiles(t, root, map[string]string{"home/.claude/CLAUDE.md": "user memory\n", "home/repo/CLAUDE.md": "project\n"})

	config := filepath.Join(root, "cfg")
	if err := os.MkdirAll(config, 0o750); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(root, "home", ".claude", "CLAUDE.md")
	link := filepath.Join(config, "CLAUDE.md")

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	text, excluded, err := stepInstructions(config, filepath.Join(root, "home", "repo"), false)
	if err != nil {
		t.Fatal(err)
	}

	if n := strings.Count(text, "user memory"); n != 1 {
		t.Errorf("user memory in the text %d times:\n%s", n, text)
	}

	for _, f := range []string{link, target} {
		if !slices.Contains(excluded, f) {
			t.Errorf("%s is not excluded: %q", f, excluded)
		}
	}
}

func TestStepInstructionsDedupsSameBody(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	putFiles(t, root, map[string]string{
		"core/CLAUDE.md":                              "project\n",
		"core/.claude/rules/a.md":                     "rule\n",
		"core/.claude/worktrees/w/CLAUDE.md":          "project\n",
		"core/.claude/worktrees/w/.claude/rules/a.md": "rule\n",
	})

	text, excluded, err := stepInstructions(t.TempDir(), filepath.Join(root, "core", ".claude", "worktrees", "w"), false)
	if err != nil {
		t.Fatal(err)
	}

	for _, s := range []string{"project", "rule"} {
		if n := strings.Count(text, "\n"+s+"\n"); n != 1 {
			t.Errorf("%q in the text %d times:\n%s", s, n, text)
		}
	}

	for _, f := range []string{
		"core/CLAUDE.md", "core/.claude/rules/a.md", "core/.claude/worktrees/w/CLAUDE.md", "core/.claude/worktrees/w/.claude/rules/a.md",
	} {
		if !slices.Contains(excluded, filepath.Join(root, f)) {
			t.Errorf("%s is not excluded: %q", f, excluded)
		}
	}
}

// checkSettings wants the old exclude kept, the appended files added and the permissions intact.
func checkSettings(t *testing.T, doc, config, cwd string) {
	t.Helper()

	var set map[string]json.RawMessage
	if err := json.Unmarshal([]byte(doc), &set); err != nil {
		t.Fatal(err)
	}

	var excluded []string
	if err := json.Unmarshal(set[excludesKey], &excluded); err != nil {
		t.Fatal(err)
	}

	excluded = slices.DeleteFunc(excluded, func(p string) bool {
		return p != "/old" && !strings.HasPrefix(p, config) && !strings.HasPrefix(p, cwd)
	})
	if want := []string{"/old", filepath.Join(config, claudeMd), filepath.Join(cwd, claudeMd)}; !slices.Equal(excluded, want) {
		t.Errorf("excludes %q, want %q", excluded, want)
	}

	if got := string(set["permissions"]); got != `{"deny":["Edit(//x)"]}` {
		t.Errorf("permissions %s", got)
	}
}

// checkReviewStep wants a review step to take the user file and leave the checkout's to Claude Code.
func checkReviewStep(t *testing.T, m *Sessions, base []string, config, cwd string) {
	t.Helper()

	s := &Session{Name: "item:5:reviewer:2", Kind: KindStep, Item: itemReview, Cwd: cwd}

	got, err := m.withInstructions(s, base)
	if err != nil || len(got) != 7 {
		t.Fatalf("review step: %q, %v", got, err)
	}

	if strings.Contains(readString(t, got[4]), "checkout body") || strings.Contains(got[2], cwd) || !strings.Contains(got[2], config) {
		t.Errorf("review step takes the checkout's files: %q", got)
	}
}

func TestWithInstructionsItemStepOnly(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	config, cwd := t.TempDir(), t.TempDir()
	f.m.profiles = &Profiles{Dirs: dirs(RoutePatrol, config, RouteWork, config)}
	step := func() *Session { return &Session{Name: "item:6:coder:3", Kind: KindStep, Item: itemIssue, Cwd: cwd} }
	doc := `{"claudeMdExcludes":["/old"],"permissions":{"deny":["Edit(//x)"]}}`
	base := []string{"claude", settingsFlag, doc}

	got, err := f.m.withInstructions(step(), base)
	if err != nil || !slices.Equal(got, base) {
		t.Fatalf("no files: %q, %v", got, err)
	}

	putFiles(t, config, map[string]string{claudeMd: "user\n"})
	putFiles(t, cwd, map[string]string{claudeMd: "checkout body\n"})

	for _, s := range []*Session{
		{Name: "stray", Kind: KindStep, Cwd: cwd},
		{Name: "area:guard:2", Kind: KindChat, Cwd: cwd},
		{Name: "chat-1", Kind: KindChat, Cwd: cwd},
	} {
		if kept, kerr := f.m.withInstructions(s, base); kerr != nil || !slices.Equal(kept, base) {
			t.Errorf("%s: %q, %v", s.Name, kept, kerr)
		}
	}

	for _, name := range []string{"area:guard:2", "ask:sage:1"} {
		got, err := f.m.withInstructions(&Session{Name: name, Kind: KindStep, Cwd: cwd}, base)
		if err != nil || len(got) != 7 || got[3] != appendPromptFlag || got[5] != appendSubagentPromptFlag {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}

	checkReviewStep(t, f.m, base, config, cwd)

	checkInstructionSettings(t, f, step, doc, config, cwd)
}

func checkInstructionSettings(t *testing.T, f *fake, step func() *Session, doc, config, cwd string) {
	t.Helper()

	shared := filepath.Join(t.TempDir(), "worker.json")
	putFiles(t, filepath.Dir(shared), map[string]string{"worker.json": doc})

	for _, value := range []string{doc, shared} {
		args := []string{"claude", settingsFlag, value}

		got, err := f.m.withInstructions(step(), args)
		if err != nil {
			t.Fatal(err)
		}

		if len(got) != 7 || got[3] != appendPromptFlag || got[5] != appendSubagentPromptFlag || got[4] != got[6] {
			t.Fatalf("argv %q", got)
		}

		if text := readString(t, got[4]); !strings.Contains(text, "user") || !strings.Contains(text, "checkout body") {
			t.Errorf("instructions:\n%s", text)
		}

		out := got[2]
		if value == shared {
			if out == shared || args[2] != shared || readString(t, shared) != doc {
				t.Fatalf("shared settings touched: %q", got)
			}

			out = readString(t, out)
		}

		checkSettings(t, out, config, cwd)
	}
}
