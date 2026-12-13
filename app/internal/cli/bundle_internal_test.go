package cli

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestEntryClosure(t *testing.T) {
	t.Parallel()

	got, err := entryClosure([]bundleChunk{
		{File: "lazy.js"},
		{File: "b.js", Imports: []string{"a.js", "index.js"}},
		{File: "index.js", IsEntry: true, Imports: []string{"a.js", "b.js"}},
		{File: "a.js", Imports: []string{"c.js"}},
		{File: "c.js"},
	})
	if err != nil {
		t.Fatal(err)
	}

	files := make([]string, 0, len(got))
	for _, c := range got {
		files = append(files, c.File)
	}

	if want := []string{"index.js", "a.js", "b.js", "c.js"}; !slices.Equal(files, want) {
		t.Errorf("closure %v, want %v", files, want)
	}

	if _, err = entryClosure([]bundleChunk{{File: "a.js"}}); err == nil {
		t.Error("a map without an entry passes")
	}

	if _, err = entryClosure([]bundleChunk{{File: "a.js", IsEntry: true, Imports: []string{"gone.js"}}}); err == nil {
		t.Error("an unknown import passes")
	}
}

func TestBundleEntryMap(t *testing.T) {
	dir := t.TempDir()

	err := printEntry(io.Discard, io.Discard, dir)
	if err == nil || !strings.Contains(err.Error(), "`make ui-bundle` in "+dir) {
		t.Fatalf("missing map: %v", err)
	}

	const want = "index.js\n  ui/src/App.tsx\n  ui/src/main.tsx\n"

	source := writeBuild(t, dir)

	for _, c := range []struct {
		age   time.Duration
		stale bool
	}{{-time.Hour, false}, {time.Hour, true}} {
		at := time.Now().Add(c.age)
		if err = os.Chtimes(source, at, at); err != nil {
			t.Fatal(err)
		}

		var out, warn strings.Builder
		if err = printEntry(&out, &warn, dir); err != nil {
			t.Fatal(err)
		}

		if out.String() != want || strings.Contains(warn.String(), "older than ui/src") != c.stale {
			t.Errorf("source %v from the map: %q, warning %q", c.age, out.String(), warn.String())
		}
	}

	t.Chdir(filepath.Dir(dir))

	if err = (&BundleEntryCmd{From: filepath.Base(dir)}).Run(&Ctx{Root: t.TempDir()}); err != nil {
		t.Errorf("relative --from: %v", err)
	}
}

func TestBundleEntryDefaultsToBuildTree(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeBuild(t, filepath.Join(root, "_work", "issues", "build"))

	if err := (&BundleEntryCmd{}).Run(&Ctx{Root: root}); err != nil {
		t.Errorf("no --from with a build in the build tree: %v", err)
	}

	writeBuild(t, filepath.Join(root, "root-only"))

	if err := (&BundleEntryCmd{}).Run(&Ctx{Root: filepath.Join(root, "root-only")}); err == nil {
		t.Error("no --from read the root checkout's build")
	}
}

// writeBuild writes a source file and a chunk map under dir, and returns the source's path.
func writeBuild(t *testing.T, dir string) string {
	t.Helper()

	dist := filepath.Join(dir, "app", "internal", "web", "dist")
	src := filepath.Join(dir, "ui", "src")

	for _, d := range []string{dist, src} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	source := filepath.Join(src, "main.tsx")
	chunks := `[{"file":"index.js","isEntry":true,"imports":[],"modules":["ui/src/main.tsx","ui/src/App.tsx"]}]`

	for path, text := range map[string]string{source: "", filepath.Join(dist, "chunks.json"): chunks} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return source
}
