package repotest_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

func TestTreeKey(t *testing.T) {
	t.Parallel()

	for first, want := range map[string]string{
		".claude":               "PATROL_TREE__claude",
		".claude/agents":        "PATROL_TREE__claude_agents",
		".claude/settings.json": "PATROL_TREE__claude",
		"ui":                    "PATROL_TREE_ui",
		"config.example.yml":    "PATROL_TREE_ROOT",
	} {
		if got := repotest.TreeKey(first); got != want {
			t.Errorf("TreeKey(%q) = %q, want %q", first, got, want)
		}
	}
}

func TestTreeKeysFollowOutsideFiles(t *testing.T) {
	t.Parallel()

	for _, tool := range []string{"git", "make", "shasum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}

	makefile, err := os.ReadFile(repotest.Path("Makefile"))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	put := func(name, text string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil { //nolint:gosec // a temp dir path
			t.Fatal(err)
		}
	}
	// An outer make's flags and keys would override the temp repo's.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "PATROL_TREE") || strings.HasPrefix(kv, "MAKE") ||
			strings.HasPrefix(kv, "MFLAGS=") || strings.HasPrefix(kv, "GIT_")
	})
	run := func(name string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir, cmd.Env = dir, env

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %q: %v\n%s", name, args, err, out)
		}

		return string(out)
	}
	keys := func() map[string]string {
		got := map[string]string{}

		for line := range strings.Lines(run("make", "-s", "-f", "Makefile", "-f", "keys.mk", "print-keys")) {
			name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			got[name] = value
		}

		return got
	}

	put("Makefile", string(makefile))
	put("keys.mk", "print-keys:\n\t@env | grep '^PATROL_TREE'\n")
	put("ui/a.ts", "a")
	put(".claude/agents/a.md", "a")
	run("git", "init", "-q")

	before := keys()

	for _, tc := range []struct{ name, text, key string }{
		{"ui/a.ts", "b", repotest.TreeEnv},
		{"newdir/a", "a", repotest.TreeEnv},
		{".claude/newdir/a", "a", repotest.TreeEnv},
		{"Makefile", string(makefile) + "# edited\n", "PATROL_TREE_ROOT"},
	} {
		put(tc.name, tc.text)

		after := keys()
		if after[tc.key] == "" || after[tc.key] == before[tc.key] {
			t.Errorf("writing %s left %s = %q", tc.name, tc.key, after[tc.key])
		}

		before = after
	}
}

func TestEveryTestPackageRunsThroughRepotest(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	// Not os.Root, whose ReadDir stats every entry, a built bundle's files among them.
	app := os.DirFS("../..")
	through := map[string]bool{}

	err := fs.WalkDir(app, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "dist") {
			return fs.SkipDir
		}

		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}

		data, err := fs.ReadFile(app, path)
		if err != nil {
			return err
		}

		file, err := parser.ParseFile(token.NewFileSet(), path, data, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse: %w", err)
		}

		dir := filepath.Dir(path)
		through[dir] = through[dir] || mainRunsThroughRepotest(file)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for dir, ok := range through {
		if !ok {
			t.Errorf("app/%s: its tests read by path past go test's cache; add main_internal_test.go with "+
				"func TestMain(m *testing.M) { os.Exit(repotest.Run(m)) }", dir)
		}
	}
}

// mainRunsThroughRepotest is whether the file's TestMain calls repotest.Run, itself or through flowtest.Main.
func mainRunsThroughRepotest(file *ast.File) bool {
	found := false

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "TestMain" || fn.Body == nil {
			continue
		}

		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}

			if pkg, ok := sel.X.(*ast.Ident); ok {
				name := pkg.Name + "." + sel.Sel.Name
				found = found || name == "repotest.Run" || name == "flowtest.Main"
			}

			return true
		})
	}

	return found
}

// rootLiteral is a test reaching above app/ by a literal path, which go test's cache would not recheck.
var rootLiteral = regexp.MustCompile(`"\.\./\.\./\.\./[A-Za-z_.][^.]|"\.\.", "\.\.", "\.\."`)

func TestTestsReachTheRootThroughRepotest(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	app := os.DirFS("../..")

	err := fs.WalkDir(app, ".", func(path string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() && d.Name() == "dist" {
			return fs.SkipDir
		}

		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") || strings.Contains(path, "repotest") {
			return err
		}

		data, err := fs.ReadFile(app, path)
		if err != nil {
			return err
		}

		if loc := rootLiteral.FindIndex(data); loc != nil {
			t.Errorf("%s reads above app/ by a literal path; use repotest.Path or repotest.RootOf: %s", path, data[loc[0]:loc[1]])
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
