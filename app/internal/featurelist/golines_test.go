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

// lineAllowlist holds the non-test Go files, relative to app/, still over maxGoLines; it only shrinks.
var lineAllowlist = []string{
	"internal/area/run.go",
	"internal/bus/delivery.go",
	"internal/bus/subscription.go",
	"internal/cli/devkube.go",
	"internal/cli/hook.go",
	"internal/cli/make.go",
	"internal/cli/sys.go",
	"internal/cmux/cmux.go",
	"internal/dashboard/board.go",
	"internal/devkube/devkube.go",
	"internal/features/features.go",
	"internal/gate/browser.go",
	"internal/gate/hook.go",
	"internal/gate/shellast.go",
	"internal/gate/writes.go",
	"internal/instruction/instruction.go",
	"internal/patrol/commands.go",
	"internal/patrol/patrol.go",
	"internal/patrol/pause.go",
	"internal/preview/previewlock.go",
	"internal/release/release.go",
	"internal/release/rollout.go",
	"internal/issueflow/lane.go",
	"internal/issueflow/runner.go",
	"internal/session/session.go",
	"internal/tasks/worktree.go",
	"internal/tracker/board.go",
	"internal/tracker/doc.go",
	"internal/tracker/item.go",
	"internal/tracker/step.go",
	"internal/tracker/tracker.go",
	"internal/web/dashboard.go",
	"internal/web/desk.go",
	"internal/web/preview.go",
	"internal/web/stream.go",
	"internal/web/web.go",
}

const maxGoLines = 1000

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

// lineFaults lists the files over maxGoLines missing from allow and the entries of allow that are not over it.
func lineFaults(lines map[string]int, allow []string) []string {
	var faults []string

	for rel, n := range lines {
		if n > maxGoLines && !slices.Contains(allow, rel) {
			faults = append(faults, fmt.Sprintf("%s has %d lines, over %d; split it", rel, n, maxGoLines))
		}
	}

	for _, rel := range allow {
		if lines[rel] <= maxGoLines {
			faults = append(faults, fmt.Sprintf("%s is in lineAllowlist but is not over %d lines or is gone; "+
				"remove it from the list", rel, maxGoLines))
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
		allow []string
		want  int
	}{
		{"at limit", map[string]int{"a.go": 1000}, nil, 0},
		{"over limit", map[string]int{"a.go": 1001}, nil, 1},
		{"listed", map[string]int{"a.go": 1001}, []string{"a.go"}, 0},
		{"listed but shrunk", map[string]int{"a.go": 1000}, []string{"a.go"}, 1},
		{"listed but gone", nil, []string{"a.go"}, 1},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			if got := lineFaults(c.lines, c.allow); len(got) != c.want {
				t.Errorf("lineFaults = %q, want %d faults", got, c.want)
			}
		})
	}
}
