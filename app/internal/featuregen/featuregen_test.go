package featuregen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/featuregen"
)

func write(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSourceListsDeclarations(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "b-x", "x.go"), "package bx\n\nfunc Declaration() int { return 1 }\n")
	write(t, filepath.Join(dir, "a", "a.go"), "package a\n\nfunc Declaration() int { return 1 }\n")
	write(t, filepath.Join(dir, "c", "c.go"), "package c\n\ntype T struct{}\n\nfunc (T) Declaration() int { return 1 }\n")
	write(t, filepath.Join(dir, "c", "c_test.go"), "package c\n\nfunc Declaration() int { return 1 }\n")
	write(t, filepath.Join(dir, "plain.go"), "package plain\n")

	src, err := featuregen.Source(dir, "m/features")
	if err != nil {
		t.Fatal(err)
	}

	text := string(src)
	for _, want := range []string{`afeature "m/features/a"`, `bxfeature "m/features/b-x"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in\n%s", want, text)
		}
	}

	if strings.Contains(text, "m/features/c") {
		t.Errorf("folder c listed:\n%s", text)
	}

	if strings.Index(text, "afeature.Declaration()") > strings.Index(text, "bxfeature.Declaration()") {
		t.Errorf("not in folder order:\n%s", text)
	}
}
