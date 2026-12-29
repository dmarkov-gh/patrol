package issueflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

const sweepFile = "/w/issues/sweeps/lane/preview-diff.txt"

var (
	emptySweep = Sweep{Report: "3 routes: 3 same, 0 differs, 0 failed\n3 routes: 0 shifted or failed\n", File: sweepFile, Empty: true}
	foundSweep = Sweep{Report: "differs #/a line 1\n3 routes: 2 same, 1 differs, 0 failed\n", File: sweepFile}
)

// sweptRun runs an issue whose coder edits ui/src/a.tsx until its designer starts; the sweep answers as sw and err say,
// under the enforced layout rules.
func sweptRun(t *testing.T, sw *Sweep, err error, enforced ...string) (r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	r.layoutRules = enforced
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("ui/src/a.tsx"))
	out := tracker.Output{Subject: "Fix the view", Report: "done", PageChecks: walked()}
	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		return answer{Output: out, Result: tracker.ResDone}, func() { put(t, filepath.Join(r.Worktree(id), "ui", "src", "a.tsx"), "export {}\n") }
	}
	review, design := cleanReview(contract.ModeIssue), cleanReview(contract.ModeDesign)
	design.PageChecks = walked()
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &review)
	f.answers[tracker.RoleDesigner] = ans(contract.VerdictApprove, &design)
	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }
	stub(r).endPreview = func(context.Context, string, bool) {}
	stub(r).sweep = func(context.Context, string) (Sweep, error) { return *sw, err }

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

	_, f, _ := sweptRun(t, &foundSweep, nil)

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
		gone, lines           bool
		runs                  int
	}{
		{name: "first", tree: "t", base: "b", key: "k", runs: 1},
		{name: "same", tree: "t", base: "b", key: "k", runs: 1},
		{name: "tree", tree: "t2", base: "b", key: "k", runs: 2},
		{name: "base", tree: "t2", base: "b2", key: "k", runs: 3},
		{name: "scripts", tree: "t2", base: "b2", key: "k2", runs: 4},
		{name: "report gone", tree: "t2", base: "b2", key: "k2", gone: true, runs: 5},
		{name: "page lines", tree: "t2", base: "b2", key: "k2", lines: true, runs: 6},
	} {
		if c.gone {
			noErr(t, os.Remove(file))
		}

		if c.lines {
			noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groomed("ui/src/a.tsx").Groom))
		}

		got := prepare(c.tree, c.base, c.key)
		if got == nil || got.err != nil || got.sweep != want || runs != c.runs {
			t.Errorf("%s: sweep %+v after %d runs, want %d", c.name, got, runs, c.runs)
		}
	}
}

func TestLayoutShadowAndEnforced(t *testing.T) {
	t.Parallel()

	breach := func(rule, route, size string) LayoutBreach {
		return LayoutBreach{Rule: rule, Route: route, Size: size, Element: rule + "-element", What: "is wrong"}
	}
	rep := &LayoutReport{Failed: []string{"#/b: boom"}, Diff: 61 * time.Second, Shift: 47 * time.Second, Breaches: []LayoutBreach{
		breach(LayoutTitle, "#/a", "390x844"), breach(LayoutTitle, "#/a", "1280x800"), breach(LayoutRow, "#/c", "390x844")}}

	for name, c := range map[string]struct {
		enforced    []string
		found       []string // what the finding holds, none for a clean step
		noted, kept []string // what the note holds and lacks
	}{
		"shadow": {noted: []string{"Design round 1", "title-element", "#/a 390x844", "#/a 1280x800", "row-element", "#/b: boom", "1m1s", "47s"}},
		"enforced": {enforced: []string{LayoutTitle}, found: []string{"title-wrap · #/a · ", "title-element", "#/a 1280x800"},
			noted: []string{"Design round 1", "row-element"}, kept: []string{"title-element"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sw := emptySweep
			sw.File = filepath.Join(t.TempDir(), "preview-diff.txt")
			put(t, sw.File, "")
			noErr(t, WriteLayout(sw.File, rep))

			r, f, id := sweptRun(t, &sw, nil, c.enforced...)

			if p := f.prompts[tracker.RoleDesigner][0]; strings.Contains(p, "-element") ||
				strings.Contains(p, "`title-wrap`") != (len(c.enforced) > 0) {
				t.Errorf("the design prompt names a breach, or the wrong rules as patrol's:\n%s", p)
			}

			notes, err := r.t.Comments(t.Context(), id)
			noErr(t, err)

			k := slices.IndexFunc(notes, func(n tracker.Comment) bool { return n.Kind == tracker.CmtLayout })
			if k < 0 {
				t.Fatalf("no note on the layout: %+v", notes)
			}

			wantHeld(t, notes[k].Body, c.noted, c.kept)

			for _, role := range []string{tracker.RoleDesigner, tracker.RoleCoder, tracker.RoleReviewer} {
				brief, berr := r.t.Brief(t.Context(), id, role)
				noErr(t, berr)
				wantHeld(t, brief, nil, []string{"-element"})
			}

			design := endedDesign(t, r, id)

			if len(c.found) == 0 {
				if design.Result != tracker.ResClean || len(design.Output.Findings) != 0 {
					t.Errorf("a shadow breach changed the design step: %s %+v", design.Result, design.Output.Findings)
				}

				return
			}

			if design.Result != tracker.ResFindings || len(design.Output.Findings) != 1 {
				t.Fatalf("design %s %+v, want one finding", design.Result, design.Output.Findings)
			}

			if g := design.Output.Findings[0]; g.Check != "layout" || g.Severity != contract.SeverityShould {
				t.Errorf("finding %+v", g)
			}

			wantHeld(t, design.Output.Findings[0].Text, c.found, nil)
		})
	}
}

// endedDesign ticks until the issue's design step ends.
func endedDesign(t *testing.T, r *Runner, id int64) tracker.Step {
	t.Helper()

	for range 6 {
		ticks(t, r, 1)
		r.flights.Wait()

		steps := allSteps(t, r, id)
		if i := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepDesign && s.Ended != 0 }); i >= 0 {
			return steps[i]
		}
	}

	t.Fatal("the design step did not end")

	return tracker.Step{}
}

// wantHeld checks that text holds each of has and none of lacks.
func wantHeld(t *testing.T, text string, has, lacks []string) {
	t.Helper()

	for _, s := range has {
		if !strings.Contains(text, s) {
			t.Errorf("no %q in:\n%s", s, text)
		}
	}

	for _, s := range lacks {
		if strings.Contains(text, s) {
			t.Errorf("%q in:\n%s", s, text)
		}
	}
}

func TestPartialSweepNotesUnread(t *testing.T) {
	t.Parallel()

	partial := foundSweep
	partial.Unread = "design sweep: 1 of 3 routes not read: #/b"
	partial.Report = partial.Unread + "\n" + partial.Report

	r, f, id := sweptRun(t, &partial, nil)

	if p := f.prompts[tracker.RoleDesigner][0]; !strings.Contains(p, partial.Unread) {
		t.Errorf("the design prompt lacks the unread routes:\n%s", p)
	}

	notes, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(notes, func(c tracker.Comment) bool { return strings.Contains(c.Body, partial.Unread) }) {
		t.Errorf("no note on the unread routes: %+v", notes)
	}

	if kept, ok, serr := r.t.StoredSweep(t.Context(), id); !ok || serr != nil || kept.Report != partial.Report {
		t.Errorf("the partial sweep is not stored: %+v %v %v", kept, ok, serr)
	}
}

// wantUnreadSweep runs a design step whose sweep read too few routes: the issue is noted and nothing is stored.
func wantUnreadSweep(t *testing.T) {
	t.Helper()

	unread := fmt.Errorf("2 of 3 %w", ErrSweepUnread)
	r, f, id := sweptRun(t, &Sweep{}, unread)

	if p := f.prompts[tracker.RoleDesigner][0]; !strings.Contains(p, sweepPrompt(nil, unread)) ||
		sweepPrompt(nil, unread) == sweepPrompt(nil, errors.New(unread.Error())) {
		t.Errorf("the design prompt does not say the unread sweep is no check:\n%s", p)
	}

	notes, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(notes, func(c tracker.Comment) bool { return strings.Contains(c.Body, unread.Error()) }) {
		t.Errorf("no note on the unread sweep: %+v", notes)
	}

	if _, ok, serr := r.t.StoredSweep(t.Context(), id); ok || serr != nil {
		t.Errorf("an unread sweep is stored: %v %v", ok, serr)
	}
}

func TestSweepFailureLaunchesDesigner(t *testing.T) {
	t.Parallel()

	wantUnreadSweep(t)

	failure := errors.New("cmux is unavailable")
	r, f, id := sweptRun(t, &Sweep{}, failure)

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
