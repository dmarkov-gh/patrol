package lintstale_test

import (
	"os"
	"path/filepath"
	"slices"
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

func TestOnlyAPackagesOwnFilesMakeItStale(t *testing.T) {
	t.Parallel()

	root, stamps := t.TempDir(), t.TempDir()
	write := func(rel, body string) {
		t.Helper()

		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stale := func() []string {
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
