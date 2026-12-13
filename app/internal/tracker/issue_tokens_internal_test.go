package tracker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
)

func TestIssueTokensCountsAStoppedStepFromItsLaunches(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()

	src, err := os.ReadFile(repotest.Path("scripts", "jobs", "usage", "issue-tokens"))
	noErr(t, err)

	script := filepath.Join(root, "scripts", "jobs", "usage", "issue-tokens")
	noErr(t, os.MkdirAll(filepath.Dir(script), 0o750))
	noErr(t, os.WriteFile(script, src, 0o600)) //nolint:gosec // under the test's own temp dir
	noErr(t, os.MkdirAll(filepath.Join(root, ".run"), 0o750))

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(root, ".run", "patrol.db")})
	noErr(t, err)

	s := New(db)
	id := working(t, s)

	stored := startedStep(t, s, id, StepCode, RoleCoder)
	launchRow(t, s, StepSession(id, RoleCoder, stored.ID), "a", 5_000_000, 40)
	_, err = s.EndStep(ctx, stored.ID, &End{Result: ResDone, Tokens: 1_000_000, Minutes: 2})
	noErr(t, err)

	out, err := exec.CommandContext(ctx, "zsh", script).CombinedOutput()
	noErr(t, err)
	eq(t, "under the limit", string(out), "")

	stopped := startedStep(t, s, id, StepCode, RoleCoder)
	launchRow(t, s, StepSession(id, RoleCoder, stopped.ID), "b", 700_000, 30)
	launchRow(t, s, StepSession(id, RoleCoder, stopped.ID), "c", 600_000, 31)
	_, err = s.EndStep(ctx, stopped.ID, &End{Result: ResStopped})
	noErr(t, err)

	out, err = exec.CommandContext(ctx, "zsh", script).Output()
	if err == nil {
		t.Fatalf("over the limit exits 0: %s", out)
	}

	eq(t, "over the limit", string(out), "Open issues past 2M step tokens:\n#"+strconv.FormatInt(id, 10)+
		" working: 2300k tokens, 2 code rounds, x\n")
}
