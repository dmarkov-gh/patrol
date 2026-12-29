package issueflow

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

func TestPlannedTestsReturnCode(t *testing.T) {
	t.Parallel()

	const (
		goFile = "app/x/a_test.go"
		uiFile = "ui/src/a.test.tsx"
		head   = "package x\n\nimport \"testing\"\n\nfunc TestKept(t *testing.T) {}\n\nfunc TestOld(t *testing.T) {}\n\n"
		before = head + "func TestEdited(t *testing.T) {}\n"
		after  = head + "func TestEdited(t *testing.T) { t.Log() }\n\nfunc TestNew(t *testing.T) {}\n"
	)

	r, _, root := newRunner(t)
	ctx := hostCtx(t, r)

	put(t, filepath.Join(root, goFile), before)
	put(t, filepath.Join(root, uiFile), "old\n")
	put(t, filepath.Join(root, filepath.FromSlash("app/x/b_test.go")), "package x\n\nimport \"testing\"\n\nfunc TestRef(t *testing.T) {}\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "tests")

	id := fileBug(t, r, "row")
	wt := r.Worktree(id)

	g := groomed("a.go").Groom
	g.Fix = append(g.Fix,
		tracker.Fix{Path: goFile, Change: "TestKept and TestCard"})
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))

	put(t, filepath.Join(wt, goFile), after)

	end := func(step, role string, e tracker.End) {
		t.Helper()

		st, serr := r.t.StartStep(ctx, id, step, role, tracker.Tier{})
		noErr(t, serr)

		_, serr = r.t.EndStep(ctx, st.ID, &e)
		noErr(t, serr)
	}

	end(tracker.StepPlan, tracker.RoleArchitect, tracker.End{Result: tracker.ResPlan, Output: tracker.Output{Plan: &tracker.Plan{
		Files: []contract.File{
			{Path: goFile, Op: contract.OpChange,
				Change: "TestKept, TestEdited, TestNew, TestSaid and TestGone/case, following TestRef in app/x/b_test.go; TestAll* and TestMain"},
			{Path: uiFile, Op: contract.OpChange, Change: "a row"},
			{Path: "app/x/c_test.go", Op: contract.OpChange, Change: "Only if TestCond relies on it"},
			{Path: "app/x/d_test.go", Op: contract.OpDelete, Change: "drops TestDropped"},
			{Path: "app/x/b_old_test.go", Op: contract.OpRename, To: "app/x/e_test.go", Change: "moves"},
		},
		Tests: []contract.Test{{Name: "TestKept", Covers: "stays"}, {Name: "TestOld", Covers: "covers it already"}},
	}}})

	code := func(unmet ...string) tracker.Output {
		t.Helper()

		st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
		noErr(t, err)
		noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
		writeAnswer(t, r, &st, tracker.ResDone,
			&tracker.Output{Subject: "Draw a row", Unmet: unmet, MissingTests: []string{"TestForged"}})

		end := r.endOf(ctx, &st, tracker.KindIssue)
		if end.Result != tracker.ResDone {
			t.Fatalf("ended %s: %s", end.Result, end.Output.Report)
		}

		_, err = r.t.EndStep(ctx, st.ID, &end)
		noErr(t, err)

		return end.Output
	}

	// TestKept is there untouched: only an absent function or an unchanged planned file is missing.
	out := code("TestSaid: no way to reach it")
	if want := []string{"TestGone", "app/x/e_test.go", uiFile}; !slices.Equal(out.MissingTests, want) {
		t.Fatalf("missing %q, want %q", out.MissingTests, want)
	}

	brief, berr := r.t.Brief(ctx, id, tracker.RoleCoder)
	noErr(t, berr)

	for _, name := range out.MissingTests {
		if !strings.Contains(brief, "\n- "+name) {
			t.Errorf("no %s in the brief:\n%s", name, brief)
		}
	}

	put(t, filepath.Join(wt, uiFile), "new\n")

	out = code()
	want := []string{"planned test not written: TestGone", "TestSaid: no way to reach it",
		"planned test not written: app/x/e_test.go"}

	if !slices.Equal(out.Unmet, want) || len(out.MissingTests) != 0 {
		t.Errorf("second miss: unmet %q, missing %q", out.Unmet, out.MissingTests)
	}

	// A later groom replaces the plan with the card.
	end(tracker.StepGroom, tracker.RoleLead, tracker.End{Result: tracker.ResGroomed})

	if out = code(); !slices.Equal(out.MissingTests, []string{"TestCard"}) {
		t.Errorf("after a groom: missing %q", out.MissingTests)
	}
}
