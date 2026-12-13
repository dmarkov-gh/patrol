package issueflow

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// sweptRun runs an issue whose coder edits ui/src/a.tsx and answers with designLines until its design step ends or the
// designer starts; the sweep answers as sw and err say.
func sweptRun(t *testing.T, designLines []string, sw Sweep, err error) (r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }

	var ends []string

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("ui/src/a.tsx"))
	out := tracker.Output{Subject: "Fix the view", Report: "done", DesignLines: designLines}
	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		return answer{Output: out, Result: tracker.ResDone}, func() { put(t, filepath.Join(r.Worktree(id), "ui", "src", "a.tsx"), "export {}\n") }
	}
	review, design := cleanReview(contract.ModeIssue), cleanReview(contract.ModeDesign)
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &review)
	f.answers[tracker.RoleDesigner] = ans(contract.VerdictApprove, &design)
	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }
	stub(r).endPreview = func(_ context.Context, lane string, _ bool) { ends = append(ends, lane) }
	stub(r).sweep = func(context.Context, string) (Sweep, error) { return sw, err }

	id, ferr := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	noErr(t, ferr)

	for range 12 {
		ticks(t, r, 1)
		r.flights.Wait()

		if slices.Contains(f.ran, tracker.RoleDesigner) ||
			slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step == tracker.StepDesign && s.Ended != 0 }) {
			break
		}
	}

	if !slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step == tracker.StepDesign }) {
		t.Fatalf("no design step: ran %v, steps %+v, problems %q", f.ran, allSteps(t, r, id), problems(t, r, id))
	}

	if !slices.Contains(f.ran, tracker.RoleDesigner) && !slices.Contains(ends, Lane(id)) {
		t.Errorf("the closed design step left the preview of %s running: ended %q", Lane(id), ends)
	}

	return r, f, id
}

func TestDesignPromptHoldsSweep(t *testing.T) {
	t.Parallel()

	_, f, _ := sweptRun(t, nil, foundSweep, nil)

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

func TestEmptySweepClosesDesign(t *testing.T) {
	t.Parallel()

	r, f, id := sweptRun(t, nil, emptySweep, nil)

	if slices.Contains(f.ran, tracker.RoleDesigner) {
		t.Fatalf("the designer ran on an empty sweep: %v", f.ran)
	}

	design := lastStep(t, r, id, tracker.StepDesign)
	if design.Result != tracker.ResClean || design.Tree == "" {
		t.Fatalf("design step %+v, want it clean on the lane's tree", design)
	}

	notes, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(notes, func(c tracker.Comment) bool {
		return c.Author == tracker.RolePatrol && strings.Contains(c.Body, fmt.Sprintf("round %d", design.Round))
	}) {
		t.Fatalf("no patrol note on the closed design step: %+v", notes)
	}
}

func TestEmptySweepKeepsDesigner(t *testing.T) {
	t.Parallel()

	_, f, _ := sweptRun(t, []string{"the view reads right"}, emptySweep, nil)

	if !slices.Contains(f.ran, tracker.RoleDesigner) {
		t.Fatalf("an empty sweep with design lines skipped the designer: %v", f.ran)
	}

	blocker := contract.Finding{Check: "layout", Severity: contract.SeverityBlocker, Text: "t"}

	for name, c := range map[string]struct {
		in   flow.Input
		want bool
	}{
		"nothing to look at": {flow.Input{Changed: []string{"ui/src/a.tsx"}}, true},
		"mockup":             {flow.Input{Item: tracker.Item{Shape: tracker.Shape{Design: tracker.DesignMockup}}}, false},
		"design lines": {flow.Input{Steps: []tracker.Step{{Step: tracker.StepCode, Ended: 1,
			Output: tracker.Output{DesignLines: []string{"x"}}}}}, false},
		"blocking design round": {flow.Input{Steps: []tracker.Step{{Step: tracker.StepDesign, Ended: 1,
			Output: tracker.Output{Findings: []contract.Finding{blocker}}}}}, false},
		"stylesheet": {flow.Input{Changed: []string{"ui/src/a.css"}}, false},
	} {
		if got := sweptClean(&c.in, &emptySweep); got != c.want {
			t.Errorf("%s: sweptClean %v, want %v", name, got, c.want)
		}
	}

	if sweptClean(&flow.Input{}, &foundSweep) || sweptClean(&flow.Input{}, nil) {
		t.Error("a found or missing sweep counts as clean")
	}
}

func TestSweepFailureLaunchesDesigner(t *testing.T) {
	t.Parallel()

	failure := errors.New("cmux is unavailable")
	r, f, id := sweptRun(t, nil, Sweep{}, failure)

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
