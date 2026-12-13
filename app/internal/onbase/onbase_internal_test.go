package onbase

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, dir, rel, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

const (
	baseCode = "package p\n\nfunc Double(n int) int { return n }\n"
	oldTest  = "package p\n\nimport \"testing\"\n\nfunc TestKept(t *testing.T) {}\n\nfunc TestGone(t *testing.T) {}\n"
)

// lane is a repo on main whose Double is wrong, its worktree holding the tests of the fix.
func lane(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	put(t, dir, "app/go.mod", "module m\n\ngo 1.21\n")
	put(t, dir, "app/p/p.go", baseCode)
	put(t, dir, "app/p/p_test.go", oldTest)
	put(t, dir, "app/p/gone_test.go", "package p\n\nimport \"testing\"\n\nfunc TestOldFile(t *testing.T) {}\n")
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "init")

	put(t, dir, "app/p/p.go", "package p\n\nfunc Double(n int) int { return 2 * n }\n\nfunc Triple(n int) int { return 3 * n }\n")
	put(t, dir, "app/p/p_test.go", "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n"+
		"func TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Fatal(\"Double(2) is not 4\")\n\t}\n}\n\n"+
		"func TestData(t *testing.T) {\n\tb, err := os.ReadFile(\"testdata/x.txt\")\n\tif err != nil || string(b) != \"new\" {\n\t\tt.Fatal(\"testdata\", string(b), err)\n\t}\n}\n\n"+
		"func TestPasses(t *testing.T) {}\n")
	put(t, dir, "app/p/testdata/x.txt", "new")
	put(t, dir, "app/p/new_test.go", "package p\n\nimport \"testing\"\n\nfunc TestNewFile(t *testing.T) { t.Fatal(\"fails on base\") }\n")

	if err := os.Remove(filepath.Join(dir, "app", "p", "gone_test.go")); err != nil {
		t.Fatal(err)
	}

	return dir
}

func status(t *testing.T, dir string) string {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "status", "--porcelain", "--ignored").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

func TestRunBaseCodeLaneTests(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	dir := lane(t)
	before := status(t, dir)

	var out bytes.Buffer

	err := Run(t.Context(), &Options{Lane: dir, Pkg: "./p", Tests: []string{"TestDouble", "TestNewFile"}}, &out)
	if err != nil {
		t.Fatalf("every test fails on base: %v\n%s", err, out.String())
	}

	got := out.String()
	for _, want := range []string{"taken from the worktree: app/p/p_test.go", "taken from the worktree: app/p/testdata/x.txt",
		"taken from the worktree: app/p/new_test.go", "removed app/p/gone_test.go", "TestDouble: failed", "Double(2) is not 4",
		"TestNewFile: failed"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}

	if after := status(t, dir); after != before {
		t.Errorf("the worktree changed: %q -> %q", before, after)
	}

	if left, rerr := os.ReadDir(tmp); rerr != nil || len(left) != 0 {
		t.Errorf("temp dir holds %v (%v)", left, rerr)
	}
}

func TestRunVerdicts(t *testing.T) {
	t.Parallel()

	dir := lane(t)

	var out bytes.Buffer

	err := Run(t.Context(), &Options{Lane: dir, Pkg: "./p", Tests: []string{"TestDouble", "TestPasses", "TestMissing", "TestData"}}, &out)
	if !errors.Is(err, ErrNotAllFailed) {
		t.Fatalf("err %v, want a test that did not fail", err)
	}

	for _, want := range []string{"TestDouble: failed", "TestPasses: passed", "TestMissing: did not run", "TestData: passed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunBuildFails(t *testing.T) {
	t.Parallel()

	dir := lane(t)
	put(t, dir, "app/p/new_test.go", "package p\n\nimport \"testing\"\n\nfunc TestNewFile(t *testing.T) { _ = Triple(1) }\n")

	var out bytes.Buffer

	err := Run(t.Context(), &Options{Lane: dir, Pkg: "./p", Tests: []string{"TestNewFile"}}, &out)
	if !errors.Is(err, ErrNoBuild) || !strings.Contains(out.String(), "undefined: Triple") || !strings.Contains(out.String(), "no test ran") {
		t.Errorf("err %v, output:\n%s", err, out.String())
	}
}

func TestRunArgs(t *testing.T) {
	t.Parallel()

	for name, o := range map[string]Options{
		"all":     {Lane: "w", Pkg: "./...", Tests: []string{"TestA"}},
		"parent":  {Lane: "w", Pkg: "./../x", Tests: []string{"TestA"}},
		"flag":    {Lane: "w", Pkg: "-x", Tests: []string{"TestA"}},
		"no test": {Lane: "w", Pkg: "./p"},
		"regexp":  {Lane: "w", Pkg: "./p", Tests: []string{"Test.*"}},
	} {
		if err := Run(t.Context(), &o, &bytes.Buffer{}); !errors.Is(err, ErrArgs) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}
