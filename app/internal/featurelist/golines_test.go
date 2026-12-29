package featurelist_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/linecap"
	"patrol/internal/repotest"
)

// boundStep is what a bound is rounded up to, and the most a file may stay under it. Listed files only leave
// bounds.json and bounds only go down.
const boundStep = 100

func lineBounds(t *testing.T) *linecap.Bounds {
	t.Helper()

	bounds, err := linecap.Load(repotest.RootOf("app"))
	if err != nil {
		t.Fatal(err)
	}

	return bounds
}

// longGoFiles maps each Go file of app/ over linecap.Max, relative to app/, to its line count: the _test.go files when
// tests is set, else the others.
func longGoFiles(tests bool) (map[string]int, error) {
	long := map[string]int{}
	app := os.DirFS(appDir)
	skipped := []string{"testdata", "node_modules", "vendor"}

	err := fs.WalkDir(app, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		name := d.Name()

		switch {
		case d.IsDir() && slices.Contains(skipped, name):
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") != tests:
			return nil
		}

		data, rerr := fs.ReadFile(app, path)
		if rerr != nil {
			return rerr
		}

		if n := bytes.Count(data, []byte("\n")); n > linecap.Max {
			long[path] = n
		}

		return nil
	})

	return long, err
}

// longUIFiles is longGoFiles for the .ts and .tsx files of ui/src, the generated api dir aside, relative to the repo
// root.
func longUIFiles() (map[string]int, error) {
	long := map[string]int{}
	src := os.DirFS(repotest.Path("ui", "src"))

	err := fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		switch ext := filepath.Ext(path); {
		case d.IsDir() && path == "api":
			return fs.SkipDir
		case d.IsDir() || (ext != ".ts" && ext != ".tsx"):
			return nil
		}

		data, rerr := fs.ReadFile(src, path)
		if rerr != nil {
			return rerr
		}

		if n := bytes.Count(data, []byte("\n")); n > linecap.Max {
			long["ui/src/"+path] = n
		}

		return nil
	})

	return long, err
}

// lineFaults lists the files over their bound, and the listed files more than boundStep under it or not over
// linecap.Max.
func lineFaults(lines map[string]int, section linecap.Section) []string {
	var faults []string

	for rel, n := range lines {
		if fault := section.Over(rel, n); fault != "" {
			faults = append(faults, fault)
		}
	}

	for rel, bound := range section.Bounds {
		switch n := lines[rel]; {
		case n <= linecap.Max:
			faults = append(faults, fmt.Sprintf("%s is in bounds.json but is not over %d lines or is gone; "+
				"remove it from the list", rel, linecap.Max))
		case bound-n > boundStep:
			faults = append(faults, fmt.Sprintf("%s has %d lines, more than %d under its bound %d in bounds.json; "+
				"lower the bound to %d", rel, n, boundStep, bound, (n+boundStep-1)/boundStep*boundStep))
		}
	}

	slices.Sort(faults)

	return faults
}

func TestNoGoFileOver1000Lines(t *testing.T) {
	t.Parallel()

	long, err := longGoFiles(false)
	if err != nil {
		t.Fatal(err)
	}

	for _, fault := range lineFaults(long, lineBounds(t).Go) {
		t.Error(fault)
	}
}

func TestNoGoTestFileOver1000Lines(t *testing.T) {
	t.Parallel()

	long, err := longGoFiles(true)
	if err != nil {
		t.Fatal(err)
	}

	for _, fault := range lineFaults(long, lineBounds(t).GoTest) {
		t.Error(fault)
	}
}

func TestNoUIFileOver1000Lines(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	long, err := longUIFiles()
	if err != nil {
		t.Fatal(err)
	}

	for _, fault := range lineFaults(long, lineBounds(t).UI) {
		t.Error(fault)
	}
}

func TestLineFaults(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		lines map[string]int
		allow map[string]int
		want  int
	}{
		{"at limit", map[string]int{"a.go": 1000}, nil, 0},
		{"over limit", map[string]int{"a.go": 1001}, nil, 1},
		{"at bound", map[string]int{"a.go": 1200}, map[string]int{"a.go": 1200}, 0},
		{"over bound", map[string]int{"a.go": 1201}, map[string]int{"a.go": 1200}, 1},
		{"step under bound", map[string]int{"a.go": 1100}, map[string]int{"a.go": 1200}, 0},
		{"bound too high", map[string]int{"a.go": 1099}, map[string]int{"a.go": 1200}, 1},
		{"listed but shrunk", map[string]int{"a.go": 1000}, map[string]int{"a.go": 1100}, 1},
		{"listed but gone", nil, map[string]int{"a.go": 1100}, 1},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			if got := lineFaults(c.lines, linecap.Section{Bounds: c.allow}); len(got) != c.want {
				t.Errorf("lineFaults = %q, want %d faults", got, c.want)
			}
		})
	}
}
