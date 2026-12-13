package withdrafts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/proc"
)

// lane is a git repo with an app/ module whose tests read a file at the repo root.
func lane(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	files := map[string]string{
		"app/go.mod":      "module m\n\ngo 1.21\n",
		"app/p/p.go":      "package p\n",
		"app/p/p_test.go": "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestRule(t *testing.T) {\n\tb, err := os.ReadFile(\"../../rule.md\")\n\tif err != nil || string(b) != \"new\\n\" {\n\t\tt.Fatalf(\"rule %q %v\", b, err)\n\t}\n}\n\nfunc TestOther(t *testing.T) {}\n",
		"rule.md":         "old\n",
		"ignored.txt":     "x\n",
		".gitignore":      "ignored.txt\n",
	}

	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"}} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}

	return dir
}

func draft(t *testing.T, text string) string {
	t.Helper()

	f := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	return f
}

func status(t *testing.T, dir string) string {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "status", "--porcelain", "--ignored").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

func TestRunOverlaysDraftsAndLeavesNothing(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	dir := lane(t)
	before := status(t, dir)

	var out bytes.Buffer

	if err := Run(t.Context(), &Options{Lane: dir, Pkg: "./p", Tests: []string{"TestRule", "TestOther"}}, &out); err == nil {
		t.Fatalf("the old rule passed:\n%s", out.String())
	}

	out.Reset()

	o := &Options{Lane: dir, Pkg: "./p", Tests: []string{"TestRule"}, Drafts: map[string]string{"rule.md": draft(t, "new\n")}}
	if err := Run(t.Context(), o, &out); err != nil {
		t.Fatalf("with the draft: %v\n%s", err, out.String())
	}

	if !strings.Contains(out.String(), "draft over rule.md") {
		t.Errorf("output %q names no draft", out.String())
	}

	if got, _ := os.ReadFile(filepath.Join(dir, "rule.md")); string(got) != "old\n" {
		t.Errorf("the worktree's rule.md is %q", got)
	}

	if after := status(t, dir); after != before {
		t.Errorf("status changed: %q -> %q", before, after)
	}

	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("temp dir holds %v (%v)", left, err)
	}
}

func TestCopyTreePinsGit(t *testing.T) {
	t.Parallel()

	bin, dir := t.TempDir(), t.TempDir()
	rec := filepath.Join(bin, "rec")
	fake := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + rec + "\nenv >> " + rec + "\n"

	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err = copyTree(proc.WithBinary(t.Context(), "git", filepath.Join(bin, "git")), dir, root); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(string(got), "\n")
	for _, want := range []string{"core.fsmonitor=false", "-C", dir, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"} {
		if !slices.Contains(lines, want) {
			t.Errorf("git ran without %q:\n%s", want, got)
		}
	}

	if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "core.hooksPath=") }) {
		t.Errorf("git ran without core.hooksPath:\n%s", got)
	}
}

func TestRunArgs(t *testing.T) {
	t.Parallel()

	good := Options{Lane: "w", Pkg: "./p", Tests: []string{"TestA"}}

	for name, mut := range map[string]func(o *Options){
		"all packages": func(o *Options) { o.Pkg = "./..." },
		"parent":       func(o *Options) { o.Pkg = "./../x" },
		"flag":         func(o *Options) { o.Pkg = "-x" },
		"no test":      func(o *Options) { o.Tests = nil },
		"regexp":       func(o *Options) { o.Tests = []string{"Test.*"} },
		"not a test":   func(o *Options) { o.Tests = []string{"Helper"} },
		"escaping":     func(o *Options) { o.Drafts = map[string]string{"../x": "f"} },
		"absolute":     func(o *Options) { o.Drafts = map[string]string{"/etc/x": "f"} },
	} {
		o := good
		mut(&o)

		if err := Run(t.Context(), &o, &bytes.Buffer{}); !errors.Is(err, ErrArgs) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}
