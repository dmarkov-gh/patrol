package checks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/checkprofile"
	"patrol/internal/engine"
	"patrol/internal/tracker"
)

const stressTestFile = "app/internal/x/x_test.go"

// stressChecks runs a lane's checks for the changed file, a new test in the worktree when test, every command failing
// when failing, and stressRun returning err; it gives the end and the options stressRun got.
func stressChecks(t *testing.T, changed string, test, failing bool, err error) (tracker.End, []checkprofile.StressOptions) {
	t.Helper()

	r, _, root := newChecks(t)
	ctx := t.Context()

	if failing {
		r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
			fmt.Fprintln(out, "lint")

			return 1, nil
		}
	}

	id, ferr := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "Stress"})
	noErr(t, ferr)

	item, gerr := r.t.Get(ctx, id)
	noErr(t, gerr)

	wt := worktree(r, id)
	git(t, root, "worktree", "add", "-q", "-b", "steward-"+engine.Lane(id), wt, "main")

	if test {
		put(t, filepath.Join(wt, stressTestFile), "package x\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
	}

	var got []checkprofile.StressOptions

	r.Stress = func(_ context.Context, o checkprofile.StressOptions, w io.Writer) error {
		got = append(got, o)

		_, _ = fmt.Fprintln(w, "flaked-on-run-2")

		return err
	}

	return r.Lane(ctx, &item, wt, Commands(wt, []string{changed}, nil), time.Minute), got
}

func TestStressTouchedFailsChecks(t *testing.T) {
	t.Parallel()

	end, got := stressChecks(t, stressTestFile, true, false, checkprofile.ErrFailed)

	if end.Result != tracker.ResFailed {
		t.Fatalf("result %s %q, want failed", end.Result, end.Output.Report)
	}

	for what, text := range map[string]string{"report": end.Output.Report, "log": end.Output.Log} {
		if !strings.Contains(text, "flaked-on-run-2") {
			t.Errorf("the %s lacks the stress output: %q", what, text)
		}
	}

	if len(end.Output.Flaky) != 0 {
		t.Errorf("flaky %v, want none: a stress failure is the change's", end.Output.Flaky)
	}

	if len(got) != 1 {
		t.Fatalf("stress ran %d times, want 1", len(got))
	}

	if o := got[0]; !stressedNew(&o) {
		t.Errorf("stress options %+v, want ./internal/x, TestNew only, 3 runs", o)
	}
}

func stressedNew(o *checkprofile.StressOptions) bool {
	return o.Pkg == "./internal/x" && o.Count == 3 && o.Parallel >= 1 && slices.Equal(o.Only, []string{"TestNew"}) &&
		o.Run.String() == "^(TestNew)$"
}

func TestStressTouchedBlocked(t *testing.T) {
	t.Parallel()

	end, _ := stressChecks(t, stressTestFile, true, false, errors.New("build: boom"))
	if end.Result != tracker.ResBlocked || !strings.Contains(end.Output.Report, "boom") {
		t.Errorf("result %s %q, want blocked by the build error", end.Result, end.Output.Report)
	}
}

func TestStressTouchedSkipped(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		changed       string
		test, failing bool
		result        string
	}{
		"no touched test":  {"app/internal/x/x.go", false, false, tracker.ResPassed},
		"no app-test step": {"docs/a.md", true, false, tracker.ResPassed},
		"a failed command": {stressTestFile, true, true, tracker.ResFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			end, got := stressChecks(t, c.changed, c.test, c.failing, checkprofile.ErrFailed)

			if len(got) != 0 || end.Result != c.result || strings.Contains(end.Output.Report, "stress") {
				t.Errorf("stress ran %d times, result %s %q, want no run and %s", len(got), end.Result, end.Output.Report, c.result)
			}
		})
	}
}
