package featurelist_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

// sleepAllowlist holds the test files, relative to app/, that still wait on real time; it only shrinks.
var sleepAllowlist = []string{
	"features/cmux/cmux_internal_test.go",
	"features/machine/machine_internal_test.go",
	"features/store/store_internal_test.go",
	"internal/awake/awake_internal_test.go",
	"internal/checks/checks_test.go",
	"internal/cli/devkube_lease_test.go",
	"internal/cli/make_internal_test.go",
	"internal/cli/make_related_internal_test.go",
	"internal/cli/preview_internal_test.go",
	"internal/cli/previewdiff_internal_test.go",
	"internal/cli/sys_quit_internal_test.go",
	"internal/cmux/cmux_internal_test.go",
	"internal/dashboard/board_internal_test.go",
	"internal/devkube/devkube_internal_test.go",
	"internal/diskuse/diskuse_internal_test.go",
	"internal/gitlab/client_internal_test.go",
	"internal/partflow/ship_internal_test.go",
	"internal/patrol/dashboard_internal_test.go",
	"internal/patrol/patrol_internal_test.go",
	"internal/patrol/proposals_internal_test.go",
	"internal/patrol/resume_internal_test.go",
	"internal/patrol/steward_internal_test.go",
	"internal/proc/held_internal_test.go",
	"internal/proc/proc_internal_test.go",
	"internal/reviews/reviews_internal_test.go",
	"internal/issueflow/checks/exec_internal_test.go",
	"internal/issueflow/checks/marks_internal_test.go",
	"internal/issueflow/repo_internal_test.go",
	"internal/scheduler/scheduler_internal_test.go",
	"internal/session/clear_internal_test.go",
	"internal/session/wind_internal_test.go",
	"internal/store/hold_internal_test.go",
	"internal/store/store_internal_test.go",
	"internal/tasks/call_internal_test.go",
	"internal/tasktracker/serve_internal_test.go",
	"internal/vitals/vitals_internal_test.go",
	"internal/web/stream_internal_test.go",
}

const (
	appDir     = "../.."
	kitDir     = "internal/testkit"
	sleepFixES = "fixture_test.go"
)

var realTimeWaits = map[string]bool{"Sleep": true, "After": true, "NewTimer": true, "Tick": true}

// sleepFaults lists the real-time waits of f outside a synctest.Test closure.
func sleepFaults(fset *token.FileSet, f *ast.File) []string {
	var faults []string

	var visit func(n ast.Node) bool

	visit = func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}

		pkg, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}

		switch {
		case pkg.Name == "synctest" && sel.Sel.Name == "Test":
			for _, arg := range call.Args {
				if _, lit := arg.(*ast.FuncLit); !lit {
					ast.Inspect(arg, visit)
				}
			}

			return false
		case pkg.Name == "time" && realTimeWaits[sel.Sel.Name]:
			faults = append(faults, fmt.Sprintf("%s: time.%s", fset.Position(call.Pos()), sel.Sel.Name))
		}

		return true
	}

	ast.Inspect(f, visit)

	return faults
}

// sleepHits maps each test file of app/ outside testkit, relative to app/, to its real-time waits.
func sleepHits() (map[string][]string, error) {
	fset := token.NewFileSet()
	hits := map[string][]string{}

	err := filepath.WalkDir(appDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(appDir, path)
		rel = filepath.ToSlash(rel)

		switch {
		case d.IsDir() && (rel == kitDir || d.Name() == "testdata" || d.Name() == "node_modules"):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(rel, "_test.go"):
			return nil
		}

		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}

		if faults := sleepFaults(fset, f); len(faults) > 0 {
			hits[rel] = faults
		}

		return nil
	})

	return hits, err
}

func TestNoRealTimeWaitsInTests(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	const hint = "wait through internal/testkit, and run code with timers under testing/synctest (synctest.Test)"

	hits, err := sleepHits()
	if err != nil {
		t.Fatal(err)
	}

	for rel, faults := range hits {
		if !slices.Contains(sleepAllowlist, rel) {
			t.Errorf("%s waits on real time (%s); %s", rel, faults[0], hint)
		}
	}

	for _, rel := range sleepAllowlist {
		if hits[rel] == nil {
			t.Errorf("%s is in sleepAllowlist but has no real-time wait or is gone; remove it from the list", rel)
		}
	}
}

func TestSleepFaults(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, src string
		want      int
	}{
		{"sleep", `func f() { time.Sleep(1) }`, 1},
		{"after", `func f() { <-time.After(1) }`, 1},
		{"new timer", `func f() { time.NewTimer(1) }`, 1},
		{"tick", `func f() { <-time.Tick(1) }`, 1},
		{"inside synctest", `func f(t *testing.T) { synctest.Test(t, func(t *testing.T) { time.Sleep(1) }) }`, 0},
		{"beside synctest", `func f(t *testing.T) { synctest.Test(t, func(t *testing.T) {}); time.Sleep(1) }`, 1},
		{"other package", `func f() { clock.Sleep(1) }`, 0},
		{"testkit", `func f(t *testing.T) { testkit.Eventually(t, 1, 1, nil) }`, 0},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			fset := token.NewFileSet()

			f, err := parser.ParseFile(fset, sleepFixES, "package fixture\n"+c.src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}

			if got := sleepFaults(fset, f); len(got) != c.want {
				t.Errorf("sleepFaults = %q, want %d faults", got, c.want)
			}
		})
	}
}
