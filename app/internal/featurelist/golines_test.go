package featurelist_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

// lineAllowlist maps each non-test Go file, relative to app/, still over maxGoLines to the most lines it may have;
// files only leave it and bounds only go down.
var lineAllowlist = map[string]int{
	"internal/area/run.go":                1400,
	"internal/bus/delivery.go":            2400,
	"internal/bus/subscription.go":        1200,
	"internal/cli/devkube.go":             1500,
	"internal/cli/hook.go":                1500,
	"internal/cli/make.go":                1300,
	"internal/cli/sys.go":                 1500,
	"internal/cmux/cmux.go":               1500,
	"internal/dashboard/board.go":         1700,
	"internal/devkube/devkube.go":         1500,
	"internal/features/features.go":       1200,
	"internal/gate/browser.go":            1700,
	"internal/gate/hook.go":               2900,
	"internal/gate/shellast.go":           1400,
	"internal/gate/writes.go":             1900,
	"internal/instruction/instruction.go": 1300,
	"internal/issueflow/lane.go":          2500,
	"internal/issueflow/runner.go":        3300,
	"internal/patrol/commands.go":         1400,
	"internal/patrol/patrol.go":           1300,
	"internal/patrol/pause.go":            1100,
	"internal/preview/previewlock.go":     1200,
	"internal/release/release.go":         1500,
	"internal/release/rollout.go":         1600,
	"internal/session/session.go":         1200,
	"internal/tasks/worktree.go":          1200,
	"internal/tracker/board.go":           1700,
	"internal/tracker/doc.go":             1600,
	"internal/tracker/item.go":            1400,
	"internal/tracker/step.go":            1700,
	"internal/tracker/tracker.go":         1500,
	"internal/web/dashboard.go":           2200,
	"internal/web/desk.go":                1100,
	"internal/web/preview.go":             4700,
	"internal/web/stream.go":              1400,
	"internal/web/web.go":                 1200,
}

const (
	maxGoLines = 1000
	// boundStep is what a bound is rounded up to, and the most a file may stay under it.
	boundStep = 100
)

// longGoFiles maps each non-test Go file of app/ over maxGoLines, relative to app/, to its line count.
func longGoFiles() (map[string]int, error) {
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
		case d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go"):
			return nil
		}

		data, rerr := fs.ReadFile(app, path)
		if rerr != nil {
			return rerr
		}

		if n := bytes.Count(data, []byte("\n")); n > maxGoLines {
			long[path] = n
		}

		return nil
	})

	return long, err
}

// lineFaults lists the files over maxGoLines missing from allow, and the entries of allow whose file is over its
// bound, more than boundStep under it, or not over maxGoLines.
func lineFaults(lines, allow map[string]int) []string {
	var faults []string

	for rel, n := range lines {
		if _, listed := allow[rel]; n > maxGoLines && !listed {
			faults = append(faults, fmt.Sprintf("%s has %d lines, over %d; split it", rel, n, maxGoLines))
		}
	}

	for rel, bound := range allow {
		switch n := lines[rel]; {
		case n <= maxGoLines:
			faults = append(faults, fmt.Sprintf("%s is in lineAllowlist but is not over %d lines or is gone; "+
				"remove it from the list", rel, maxGoLines))
		case n > bound:
			faults = append(faults, fmt.Sprintf("%s has %d lines, over its bound %d; put the new code into another "+
				"file of the same package and do not raise the bound, also when only the merge of two worktrees "+
				"broke it", rel, n, bound))
		case bound-n > boundStep:
			faults = append(faults, fmt.Sprintf("%s has %d lines, more than %d under its bound %d; lower the bound "+
				"to %d", rel, n, boundStep, bound, (n+boundStep-1)/boundStep*boundStep))
		}
	}

	slices.Sort(faults)

	return faults
}

func TestNoGoFileOver1000Lines(t *testing.T) {
	t.Parallel()

	long, err := longGoFiles()
	if err != nil {
		t.Fatal(err)
	}

	for _, fault := range lineFaults(long, lineAllowlist) {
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

			if got := lineFaults(c.lines, c.allow); len(got) != c.want {
				t.Errorf("lineFaults = %q, want %d faults", got, c.want)
			}
		})
	}
}
