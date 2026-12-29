package tracker

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
)

func TestChecksTimeJob(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()

	src, err := os.ReadFile(repotest.Path("scripts", "jobs", "usage", "checks-time"))
	noErr(t, err)

	script := filepath.Join(root, "scripts", "jobs", "usage", "checks-time")
	noErr(t, os.MkdirAll(filepath.Dir(script), 0o750))
	noErr(t, os.WriteFile(script, src, 0o600)) //nolint:gosec // under the test's own temp dir
	noErr(t, os.MkdirAll(filepath.Join(root, ".run"), 0o750))

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(root, ".run", "patrol.db")})
	noErr(t, err)

	s := New(db)
	id := working(t, s)

	ran := func(n, wall, limit int, batch *BatchRun) {
		t.Helper()

		for range n {
			st := startedStep(t, s, id, StepChecks, RolePatrol)
			_, err := s.EndStep(ctx, st.ID, &End{Result: ResPassed,
				Output: Output{Batch: batch, Runs: []CheckRun{{Cmd: "app-test", Seconds: 100, Limit: limit}}}})
			noErr(t, err)
			_, err = s.db.ExecContext(ctx, `UPDATE item_step SET started = 1000, ended = ? WHERE id = ?`, 1000+wall, st.ID)
			noErr(t, err)
		}
	}
	passed := func(n, wall, limit int) {
		t.Helper()
		ran(n, wall, limit, nil)
	}
	wantFail := func(what string, fail bool) {
		t.Helper()

		out, err := exec.CommandContext(ctx, "zsh", script).CombinedOutput()
		if (err != nil) != fail || (len(out) > 0) != fail {
			t.Errorf("%s: %v %q, want failure %v", what, err, out, fail)
		}
	}

	passed(10, 200, 0)
	wantFail("over 180s without a limit", true)

	ran(11, 1000, 1, &BatchRun{Tip: "base"})
	passed(9, 300, 1)
	wantFail("10 under the limit", false)

	passed(9, 300, 1)
	wantFail("19 under the limit", false)

	passed(1, 300, 1)
	passed(10, 360, 1)
	wantFail("1.2 times the first 20", false)

	passed(10, 361, 1)
	wantFail("over 1.2 times the first 20", true)

	passed(10, 170, 0)
	wantFail("back without a limit, under 180s", false)

	ran(6, 500, 0, &BatchRun{Tip: "last"})
	wantFail("a batch run once in the last 10", false)
}
