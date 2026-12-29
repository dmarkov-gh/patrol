package issueflow

import (
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/issueflow/checks"
	"patrol/internal/tracker"
)

var (
	plannedFile = regexp.MustCompile(`[\w./*@-]*[\w*-](?:_test\.go|\.test\.tsx?)\b`)
	plannedName = regexp.MustCompile(`\bTest[A-Z0-9_]\w*\*?`)
	// conditionalRow starts the change of a row the plan lets stay untouched.
	conditionalRow = regexp.MustCompile(`(?i)^\s*(?:only if|only when|if|unless)\b`)
)

// testsIn are the test functions and test files text names; wildcards, TestMain and local/ files are none.
func testsIn(text string) []string {
	var out []string

	for _, f := range plannedFile.FindAllString(text, -1) {
		if !strings.Contains(f, "*") && !strings.HasPrefix(f, "local/") {
			out = append(out, f)
		}
	}

	for _, n := range plannedName.FindAllString(plannedFile.ReplaceAllString(text, " "), -1) {
		if !strings.HasSuffix(n, "*") && n != "TestMain" {
			out = append(out, n)
		}
	}

	return out
}

// plannedTests are the tests the plan names, or the card with no plan in force, and the card's test lines.
func plannedTests(g *tracker.Groom, p *tracker.Plan) checks.Planned {
	var out checks.Planned

	row := func(file, change string) {
		if strings.HasPrefix(file, "local/") || !slices.Contains(testsIn(file), file) || conditionalRow.MatchString(change) {
			return
		}

		// a test file to write has its own row: one a change only mentions is not planned
		out.Touch = append(append(out.Touch, file), slices.DeleteFunc(testsIn(change), plannedFile.MatchString)...)
	}

	tests := g.Tests

	if p == nil {
		for _, f := range g.Fix {
			row(path.Clean(f.Path), f.Change)
		}
	} else {
		tests = p.Tests

		for _, f := range p.Files {
			if f.Op == contract.OpRename {
				row(f.To, f.Change)
			} else if f.Op != contract.OpDelete {
				row(f.Path, f.Change)
			}
		}
	}

	for _, t := range tests {
		out.Exist = append(out.Exist, testsIn(t.Name)...)
	}

	for k := range g.DoneWhen {
		if l := &g.DoneWhen[k]; l.By == tracker.ByTest {
			out.Exist = append(out.Exist, testsIn(l.Test)...)
		}
	}

	return out
}

// planInForce is the newest plan step's plan, nil when there is none or a later groom replaced it.
func planInForce(steps []tracker.Step) *tracker.Plan {
	for k := range slices.Backward(steps) {
		switch st := &steps[k]; {
		case st.Step == tracker.StepGroom && st.Result == tracker.ResGroomed:
			return nil
		case st.Step == tracker.StepPlan && st.Output.Plan != nil:
			return st.Output.Plan
		}
	}

	return nil
}

// names says line mentions the test name, a file also by its base name.
func names(line, name string) bool {
	return slices.ContainsFunc([]string{name, path.Base(name)}, func(n string) bool {
		return regexp.MustCompile(`(?:^|\W)` + regexp.QuoteMeta(n) + `(?:\W|$)`).MatchString(line)
	})
}

// checkPlannedTests sends a done code answer back once per planned test it neither wrote nor named in unmet; the next
// miss of that test joins unmet.
func (r *Runner) checkPlannedTests(ctx context.Context, st *tracker.Step, end *tracker.End) {
	missing, steps, err := r.missingTests(ctx, st.Item)
	if err != nil {
		r.Errorf(ctx, "planned-tests", err, "planned tests of #%d", st.Item)

		return
	}

	out := &end.Output
	mentions := func(name string) func(string) bool { return func(line string) bool { return names(line, name) } }

	for _, name := range missing {
		if slices.ContainsFunc(out.Unmet, mentions(name)) {
			continue
		}

		var said string

		returned := false

		for k := range steps {
			s := &steps[k]
			if s.ID == st.ID || s.Step != tracker.StepCode || s.Result != tracker.ResDone {
				continue
			}

			if i := slices.IndexFunc(s.Output.Unmet, mentions(name)); i >= 0 {
				said = s.Output.Unmet[i]
			}

			returned = returned || slices.Contains(s.Output.MissingTests, name)
		}

		switch {
		case said != "":
			out.Unmet = append(out.Unmet, said)
		case returned:
			out.Unmet = append(out.Unmet, "planned test not written: "+name)
		default:
			out.MissingTests = append(out.MissingTests, name)
		}
	}
}

// missingTests are the planned tests the issue's worktree lacks, with its steps.
func (r *Runner) missingTests(ctx context.Context, id int64) ([]string, []tracker.Step, error) {
	var g tracker.Groom
	if err := r.t.LatestInto(ctx, id, tracker.DocGroom, &g); err != nil && !errors.Is(err, tracker.ErrNoDoc) {
		return nil, nil, err
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return nil, nil, err
	}

	missing, err := r.checks.MissingTests(ctx, r.Worktree(id), plannedTests(&g, planInForce(steps)))

	return missing, steps, err
}
