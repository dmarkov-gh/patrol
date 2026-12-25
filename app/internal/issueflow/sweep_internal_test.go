package issueflow

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const sweepFile = "/w/issues/sweeps/lane/preview-diff.txt"

var (
	emptySweep = Sweep{Report: "3 routes: 3 same, 0 differs, 0 failed\n3 routes: 0 shifted or failed\n", File: sweepFile, Empty: true}
	foundSweep = Sweep{Report: "differs #/a line 1\n3 routes: 2 same, 1 differs, 0 failed\n", File: sweepFile}
)

// sweptRun runs an issue whose coder edits ui/src/a.tsx until its designer starts; the sweep answers as sw and err say.
func sweptRun(t *testing.T, sw Sweep, err error) (r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("ui/src/a.tsx"))
	out := tracker.Output{Subject: "Fix the view", Report: "done"}
	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		return answer{Output: out, Result: tracker.ResDone}, func() { put(t, filepath.Join(r.Worktree(id), "ui", "src", "a.tsx"), "export {}\n") }
	}
	review, design := cleanReview(contract.ModeIssue), cleanReview(contract.ModeDesign)
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &review)
	f.answers[tracker.RoleDesigner] = ans(contract.VerdictApprove, &design)
	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }
	stub(r).endPreview = func(context.Context, string, bool) {}
	stub(r).sweep = func(context.Context, string) (Sweep, error) { return sw, err }

	id, ferr := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	noErr(t, ferr)

	for range 12 {
		ticks(t, r, 1)
		r.flights.Wait()

		if slices.Contains(f.ran, tracker.RoleDesigner) {
			return r, f, id
		}
	}

	t.Fatalf("the designer did not start: ran %v, steps %+v, problems %q", f.ran, allSteps(t, r, id), problems(t, r, id))

	return r, f, id
}

func TestDesignPromptHoldsSweep(t *testing.T) {
	t.Parallel()

	_, f, _ := sweptRun(t, foundSweep, nil)

	prompts := f.prompts[tracker.RoleDesigner]
	if len(prompts) == 0 {
		t.Fatalf("the designer did not start: %v", f.ran)
	}

	p := prompts[0]
	for _, want := range []string{sweepPrompt(&foundSweep, nil), "Fixture page: http://x/patrol"} {
		if !strings.Contains(p, want) {
			t.Errorf("the design prompt lacks %q:\n%s", want, p)
		}
	}
}

func TestStoredSweepSurvivesANewRunner(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	noErr(t, err)

	file := filepath.Join(t.TempDir(), "preview-diff.txt")
	want := Sweep{Report: foundSweep.Report, File: file}
	runs := 0
	stub(r).sweep = func(context.Context, string) (Sweep, error) {
		runs++

		put(t, file, want.Report)

		return want, nil
	}

	// prepare is the design step's sweep of a preparation by a runner made anew.
	prepare := func(tree, base, key string) *sweepResult {
		again := restub(r, f, &Config{}, func(st *stubs) { st.sweepKey = key })

		_, swept, perr := again.buildParts(t.Context(), t.Context(), id, builtAt{tree: tree, base: base},
			tracker.StepDesign, &prepTimes{})
		noErr(t, perr)

		return swept
	}

	for _, c := range []struct {
		name, tree, base, key string
		gone                  bool
		runs                  int
	}{
		{name: "first", tree: "t", base: "b", key: "k", runs: 1},
		{name: "same", tree: "t", base: "b", key: "k", runs: 1},
		{name: "tree", tree: "t2", base: "b", key: "k", runs: 2},
		{name: "base", tree: "t2", base: "b2", key: "k", runs: 3},
		{name: "scripts", tree: "t2", base: "b2", key: "k2", runs: 4},
		{name: "report gone", tree: "t2", base: "b2", key: "k2", gone: true, runs: 5},
	} {
		if c.gone {
			noErr(t, os.Remove(file))
		}

		got := prepare(c.tree, c.base, c.key)
		if got == nil || got.err != nil || got.sweep != want || runs != c.runs {
			t.Errorf("%s: sweep %+v after %d runs, want %d", c.name, got, runs, c.runs)
		}
	}
}

func TestEmptySweepNotesAndRunsDesigner(t *testing.T) {
	t.Parallel()

	r, _, id := sweptRun(t, emptySweep, nil)

	notes, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(notes, func(c tracker.Comment) bool {
		return c.Author == tracker.RolePatrol && strings.Contains(c.Body, "Design round 1:")
	}) {
		t.Fatalf("no patrol note on the design step the sweep would close: %+v", notes)
	}
}

func TestEmptySweepKeepsDesigner(t *testing.T) {
	t.Parallel()

	worktree := t.TempDir()
	put(t, filepath.Join(worktree, "ui", "src", "a.tsx"), "export {}\n")
	put(t, filepath.Join(worktree, "ui", "src", "styled.tsx"), "export const a = <i style={{ width: 1 }} />\n")

	blocker := contract.Finding{Check: "layout", Severity: contract.SeverityBlocker, Text: "t"}
	lined := tracker.Step{Step: tracker.StepCode, Ended: 1, Output: tracker.Output{DesignLines: []string{"x"}}}
	plain := tracker.Step{Step: tracker.StepCode, Ended: 1}
	clean := tracker.Step{Step: tracker.StepDesign, Ended: 1, Result: tracker.ResClean}
	found := tracker.Step{Step: tracker.StepDesign, Ended: 1, Result: tracker.ResFindings}
	blocked := found
	blocked.Output.Findings = []contract.Finding{blocker}

	changed := func(paths ...string) flow.Input { return flow.Input{Changed: paths} }
	after := func(steps ...tracker.Step) flow.Input { return flow.Input{Steps: steps} }

	for name, c := range map[string]struct {
		in   flow.Input
		want bool
	}{
		"nothing to look at":            {changed("ui/src/a.tsx"), true},
		"deleted tsx":                   {changed("ui/src/gone.tsx"), true},
		"mockup":                        {flow.Input{Item: tracker.Item{Shape: tracker.Shape{Design: tracker.DesignMockup}}}, false},
		"design lines":                  {after(lined), false},
		"lines of an earlier round":     {after(clean, lined, plain), false},
		"lines before a finding round":  {after(lined, found, plain), false},
		"lines before the clean design": {after(lined, clean, plain), true},
		"blocking design round":         {after(blocked), false},
		"stylesheet":                    {changed("ui/src/a.css"), false},
		"scene":                         {changed("ui/src/scene/a.ts"), false},
		"kit page":                      {changed("ui/src/pages/kit/a.ts"), false},
		"style attribute":               {changed("ui/src/a.tsx", "ui/src/styled.tsx"), false},
	} {
		if got := sweptClean(&c.in, &emptySweep, worktree); got != c.want {
			t.Errorf("%s: sweptClean %v, want %v", name, got, c.want)
		}
	}

	if sweptClean(&flow.Input{}, &foundSweep, worktree) || sweptClean(&flow.Input{}, nil, worktree) {
		t.Error("a found or missing sweep counts as clean")
	}
}

func TestSweepFailureLaunchesDesigner(t *testing.T) {
	t.Parallel()

	failure := errors.New("cmux is unavailable")
	r, f, id := sweptRun(t, Sweep{}, failure)

	prompts := f.prompts[tracker.RoleDesigner]
	if len(prompts) == 0 {
		t.Fatalf("the designer did not start after a failed sweep: %v", f.ran)
	}

	if !strings.Contains(prompts[0], sweepPrompt(nil, failure)) {
		t.Errorf("the design prompt lacks the no-report line:\n%s", prompts[0])
	}

	if slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step == tracker.StepDesign && s.Ended != 0 }) {
		t.Error("a failed sweep closed the design step")
	}

	rerun := designIssue(t, r, false)

	extra, err := r.rerunExtra(t.Context(), &rerun)
	noErr(t, err)

	if !strings.Contains(extra, sweepPrompt(nil, nil)) {
		t.Errorf("a rerun design step's prompt lacks the no-report line:\n%s", extra)
	}
}
