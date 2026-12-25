package lintstale_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/lintstale"
)

func TestLintAllTakesStampedPackages(t *testing.T) {
	t.Parallel()

	stamps := t.TempDir()
	pkgs := []lintstale.Package{{Dir: "./a", Key: "a"}, {Dir: "./b", Key: "b"}}

	if err := lintstale.Mark(stamps, pkgs[:1]); err != nil {
		t.Fatal(err)
	}

	if got := lintstale.Due(stamps, pkgs, true); !slices.Equal(got, pkgs) {
		t.Errorf("all: %v, want both", got)
	}

	if got := lintstale.Due(stamps, pkgs, false); !slices.Equal(got, pkgs[1:]) {
		t.Errorf("stale only: %v, want ./b", got)
	}
}

// tree is a module on disk: write sets a file, stale lists the stale package dirs and stamps every one.
func tree(t *testing.T) (write func(rel, body string), stale func() []string) {
	t.Helper()

	root, stamps := t.TempDir(), t.TempDir()
	write = func(rel, body string) {
		t.Helper()

		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stale = func() []string {
		t.Helper()

		pkgs, err := lintstale.Packages(root)
		if err != nil {
			t.Fatal(err)
		}

		left := lintstale.Stale(stamps, pkgs)
		dirs := make([]string, 0, len(left))

		for _, p := range left {
			dirs = append(dirs, p.Dir)
		}

		if err = lintstale.Mark(stamps, pkgs); err != nil {
			t.Fatal(err)
		}

		return dirs
	}

	write("go.mod", "module m\n")

	return write, stale
}

func TestAnAPIChangeMakesImportersStale(t *testing.T) {
	t.Parallel()

	write, stale := tree(t)

	// b imports a, c reaches a only through b's embedding type, d imports a from a test alone.
	write("b/b.go", "package b\n\nimport \"m/a\"\n\ntype B struct{ a.T }\n")
	write("c/c.go", "package c\n\nimport \"m/b\"\n\nvar C b.B\n")
	write("d/d.go", "package d\n")
	write("d/d_test.go", "package d_test\n\nimport _ \"m/a\"\n")

	const (
		head = "package a\n\ntype T struct {\n\tn inner\n}\n\ntype inner struct{ x int }\n\n"
		tail = "const (\n\tone = iota\n\tTwo\n)\n\nfunc F() int { return 1 }\n"
	)

	write("a/a.go", head+tail)
	stale()

	all := []string{"./a", "./b", "./c", "./d"}
	own := []string{"./a"}

	for _, step := range []struct {
		name, file, body string
		want             []string
	}{
		{"body", "a/a.go", head + strings.Replace(tail, "return 1", "return 2", 1), own},
		{"comment and layout", "a/a.go", "// Package a.\n" + head + "// F.\n" + strings.Replace(tail, "{ return 1 }", "{\n\treturn 2\n}", 1), own},
		{"unreached unexported", "a/a.go", head + tail + "\ntype other struct{ y int }\n\nfunc g(o other) {}\n", own},
		{"test file", "a/a_test.go", "package a\n\nfunc Helper() {}\n", own},
		{"signature", "a/a.go", head + strings.Replace(tail, "F() int", "F() int64", 1), all},
		{"reached unexported type", "a/a.go", strings.Replace(head, "x int", "x, y int", 1) + tail, all},
		{"const block", "a/a.go", head + strings.Replace(tail, "\tone", "\t_ = iota\n\tone", 1), all},
		{"deprecation", "a/a.go", head + strings.Replace(tail, "func F", "// Deprecated: gone.\nfunc F", 1), all},
	} {
		write(step.file, step.body)

		if got := stale(); !slices.Equal(got, step.want) {
			t.Errorf("%s: %v, want %v", step.name, got, step.want)
		}
	}
}

func TestOnlyAPackagesOwnFilesMakeItStale(t *testing.T) {
	t.Parallel()

	write, stale := tree(t)

	write("a/a.go", "package a\n")
	write("b/b.go", "package b\n")
	write("b/testdata/x.go", "package x\n")

	if got := stale(); len(got) != 2 {
		t.Fatalf("first run: %v, want ./a and ./b", got)
	}

	write("a/a.go", "package a // changed\n")

	if got := stale(); len(got) != 1 || got[0] != "./a" {
		t.Errorf("after an edit of a: %v, want ./a", got)
	}

	write(".golangci.yml", "version: 2\n")

	if got := stale(); len(got) != 2 {
		t.Errorf("after a config edit: %v, want both", got)
	}
}
