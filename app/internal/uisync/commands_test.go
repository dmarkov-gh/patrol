// Package uisync_test checks ui/ sources against Go declarations.
package uisync_test

import (
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/patrol"
	"patrol/internal/repotest"
)

// testRegistry is the core's modules with the outer modules declared, no runs bound.
func testRegistry(t *testing.T) *features.Registry {
	t.Helper()

	man, err := featurelist.Manifest(nil)
	if err != nil {
		t.Fatal(err)
	}

	reg, err := patrol.Registry(man, featurelist.Declarations()...)
	if err != nil {
		t.Fatal(err)
	}

	return reg
}

// uiCommands maps each command name the UI sources post to a file that does.
func uiCommands(t *testing.T) map[string]string {
	t.Helper()

	direct := regexp.MustCompile(`(?:\brun\(|\buseAction\(|\bcmd=\{?|\bcmd: )\s*['"]([a-z][a-z-]*)['"]`)
	braced := regexp.MustCompile(`\bcmd=\{([^}]*)\}`)
	literal := regexp.MustCompile(`['"]([a-z][a-z-]*)['"]`)
	source := regexp.MustCompile(`\.tsx?$`)
	used := map[string]string{}

	root, err := os.OpenRoot(repotest.Path("ui", "src"))
	if err != nil {
		t.Fatal(err)
	}

	defer root.Close()

	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !source.MatchString(path) {
			return err
		}

		src, err := fs.ReadFile(root.FS(), path)
		if err != nil {
			return err
		}

		for _, m := range direct.FindAllSubmatch(src, -1) {
			used[string(m[1])] = path
		}

		for _, b := range braced.FindAllSubmatch(src, -1) {
			for _, m := range literal.FindAllSubmatch(b[1], -1) {
				used[string(m[1])] = path
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return used
}

func TestUICommandsArePageCommands(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	used := uiCommands(t)
	if len(used) < 20 {
		t.Fatalf("found only %d UI commands: %v", len(used), used)
	}

	pages := map[string]bool{}
	for _, c := range testRegistry(t).PageCommands() {
		pages[c.Name] = true
	}

	for cmd, path := range used {
		if !pages[cmd] {
			t.Errorf("UI posts %q (%s) but no module declares it as a page command", cmd, path)
		}
	}
}

// readSources writes the non-test sources of ui/src/dir to src, only the files named when any are.
func readSources(t *testing.T, dir string, src *strings.Builder, only ...string) {
	t.Helper()

	root, err := os.OpenRoot(repotest.Path("ui", "src", dir))
	if err != nil {
		t.Fatal(err)
	}

	defer root.Close()

	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") || strings.Contains(path, ".test.") ||
			len(only) > 0 && !slices.Contains(only, path) {
			return err
		}

		data, rerr := fs.ReadFile(root.FS(), path)
		src.Write(data)

		return rerr
	})
	if err != nil {
		t.Fatal(err)
	}
}

// frameSource is the page's frame: the shell, its scene, the live feed and the stores that derive the board's marks.
func frameSource(t *testing.T) string {
	t.Helper()

	var src strings.Builder

	for _, dir := range []string{"app", "scene", "crew", "live"} {
		readSources(t, dir, &src)
	}

	readSources(t, "lib", &src, "board.ts", "store.ts", "cards.ts", "events.ts")

	return src.String()
}

// TestFrameKeysReachEveryRoute: a key the page's frame (the shell, the board's derived marks, the stores) reads is
// sent on every route.
func TestFrameKeysReachEveryRoute(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	src := frameSource(t)

	var found int

	// live/ reads a journal event's own deliveries, not the board's.
	notBoard := map[string]bool{"deliveries": true}

	for _, s := range testRegistry(t).Sections() {
		if notBoard[s.Key] || !regexp.MustCompile(`\??\.`+s.Key+`\b`).MatchString(src) {
			continue
		}

		found++

		if !slices.Contains(s.Routes, features.AllRoutes) {
			t.Errorf("the frame reads board key %q, but it is sent on %v only", s.Key, s.Routes)
		}
	}

	if found < 15 {
		t.Errorf("found only %d frame keys", found)
	}
}
