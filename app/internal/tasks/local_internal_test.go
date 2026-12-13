package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/proc"
)

func TestLocalPath(t *testing.T) {
	t.Parallel()

	local := "/planner/local"

	ok := map[string][2]string{
		"config.yml":               {"config.yml", "Update config.yml"},
		"local/config.yml":         {"config.yml", "Update config.yml"},
		"/planner/local/bin/db":    {"bin/db", "Update bin/db"},
		"./claude/settings.json":   {"claude/settings.json", "Update claude/settings.json"},
		"local/claude/../mcp.json": {"mcp.json", "Update mcp.json"},
	}

	for in, want := range ok {
		rel, subject, err := LocalPath(local, in)
		if err != nil || rel != want[0] || subject != want[1] {
			t.Errorf("%q: got %q %q %v", in, rel, subject, err)
		}
	}

	for _, in := range []string{"", ".", "..", "../x", "local/..", "local", "local/local", ".git", ".git/config", "local/.git/HEAD", "/planner/_work/x", "/planner/local/../x"} {
		if _, _, err := LocalPath(local, in); !errors.Is(err, ErrLocalPath) {
			t.Errorf("%q: got %v", in, err)
		}
	}
}

func writeLocalFiles(t *testing.T, dir string, names ...string) {
	t.Helper()

	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func commitLocalFatal(t *testing.T, tk *Tasks, path, subject string) {
	t.Helper()

	if err := tk.CommitLocal(t.Context(), path, subject); err != nil {
		t.Fatal(err)
	}
}

func checkLocalGit(t *testing.T, tk *Tasks, format, want string, args ...string) {
	t.Helper()

	got, err := proc.Git(t.Context(), tk.paths.Local, args...)
	if err != nil || got != want {
		t.Errorf(format, got, err)
	}
}

func TestLocalRepo(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	tk := &Tasks{paths: &paths.Paths{Local: filepath.Join(root, "local")}}
	ctx := t.Context()

	if err := tk.CommitLocal(ctx, "a", "Update a"); !errors.Is(err, ErrNoLocal) {
		t.Fatalf("before init: %v", err)
	}

	made, err := tk.InitLocal(ctx)
	if err != nil || !made {
		t.Fatalf("init: %v %v", made, err)
	}

	if made, err = tk.InitLocal(ctx); err != nil || made {
		t.Fatalf("second init: %v %v", made, err)
	}

	writeLocalFiles(t, tk.paths.Local, "a", "b")
	commitLocalFatal(t, tk, "a", "Update a")

	checkLocalGit(t, tk, "log: %q %v", "Update a\n\na\nInitialize repository", "log", "--format=%s", "--name-only") //nolint:dupword // file "a" follows subject "Update a"

	if err = tk.CommitLocal(ctx, "a", "Update a"); err != nil {
		t.Errorf("unchanged: %v", err)
	}

	writeLocalFiles(t, tk.paths.Local, "[ab]", "a2")
	commitLocalFatal(t, tk, "[ab]", "Update [ab]")

	checkLocalGit(t, tk, "literal pathspec: %q %v", "[ab]", "show", "--format=", "--name-only", "HEAD")
}

func TestCommitLocalFailureKeepsIndex(t *testing.T) {
	t.Parallel()

	tk := &Tasks{paths: &paths.Paths{Local: filepath.Join(t.TempDir(), "local")}}
	if _, err := tk.InitLocal(t.Context()); err != nil {
		t.Fatal(err)
	}

	writeLocalFiles(t, tk.paths.Local, "a")
	commitLocalFatal(t, tk, "a", "Update a")
	sh(t, tk.paths.Local, `echo staged > a && git add a && echo working > a && echo new > b
rm -f .git/COMMIT_EDITMSG && mkdir .git/COMMIT_EDITMSG`)

	index, err := proc.Git(t.Context(), tk.paths.Local, "ls-files", "--stage")
	if err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"a", "b"} {
		if err = tk.CommitLocal(t.Context(), rel, "Update "+rel); err == nil {
			t.Fatalf("%s committed", rel)
		}

		checkLocalGit(t, tk, "index: %q %v", index, "ls-files", "--stage")
	}
}

func TestSeedLocal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "local")

	put := func(p, s string) {
		t.Helper()

		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	put(filepath.Join(root, exampleDir, "claude", "settings.json"), `{"path": "{{ROOT}}/local"}`)
	put(filepath.Join(root, exampleDir, "config.yml"), "example")
	put(filepath.Join(dir, "config.yml"), "mine")

	if err := seedLocal(root, dir); err != nil {
		t.Fatal(err)
	}

	if b, _ := os.ReadFile(filepath.Join(dir, "claude", "settings.json")); string(b) != `{"path": "`+root+`/local"}` {
		t.Errorf("settings %q", b)
	}

	if b, _ := os.ReadFile(filepath.Join(dir, "config.yml")); string(b) != "mine" {
		t.Errorf("config overwritten: %q", b)
	}

	if err := seedLocal(t.TempDir(), dir); err != nil {
		t.Errorf("no example dir: %v", err)
	}
}

func TestSeedConfig(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "config.example.yml"), []byte("example"), 0o600); err != nil {
		t.Fatal(err)
	}

	for i, want := range []string{"# example", "# example"} {
		if seeded, err := seedConfig(root); err != nil || seeded != (i == 0) {
			t.Fatalf("round %d: seeded %t, %v", i, seeded, err)
		}

		if data, err := os.ReadFile(filepath.Join(root, "config.yml")); err != nil || string(data) != want {
			t.Fatalf("config.yml %q, %v", data, err)
		}

		if err := os.WriteFile(filepath.Join(root, "config.example.yml"), []byte("changed"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
