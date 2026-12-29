package issueflow

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

func (s *stubs) LanePage(lane string) (string, error) {
	if s.lanePage == nil {
		return "", nil
	}

	return s.lanePage(lane)
}

// walked are the passed results of the page line groomed gives a UI card.
func walked() []contract.PageCheck { return []contract.PageCheck{{N: 2, Saw: "it", Passed: true}} }

func TestDoneLinesSettle(t *testing.T) {
	t.Parallel()

	bare, split := groomed("a.go"), &tracker.Output{Report: "two parts"}
	bare.Groom.DoneWhen[0].By = ""
	split.Parts = []tracker.Split{{Title: "one", Body: "b", Groom: groomed("a.go").Groom}, {Title: "two", Body: "b", Groom: bare.Groom}}

	failed := []contract.PageCheck{{N: 2, Saw: "an empty row"}}
	design := func(checks []contract.PageCheck, findings ...contract.Finding) *tracker.Output {
		out := cleanReview(contract.ModeDesign)
		out.PageChecks, out.Findings = checks, findings

		return &out
	}
	blocker := contract.Finding{Check: "states", Severity: contract.SeverityBlocker, Text: "empty", Confidence: 100, Verified: true}

	const (
		noResult = "no result for done_when line 2"
		pageless = "design on a card without page lines"
	)

	extra := []contract.PageCheck{{N: 1, Saw: "x"}, {N: 9}}

	for _, c := range []struct {
		name, step, role, result string
		out                      *tracker.Output
		want, why                string
		unmet                    []string
	}{
		{"groom without by", tracker.StepGroom, tracker.RoleLead, tracker.ResGroomed, bare, tracker.ResLost, "none of test", nil},
		{"split part without by", tracker.StepGroom, tracker.RoleLead, tracker.ResSplit, split, tracker.ResLost, `part "two"`, nil},
		{"code without a result", tracker.StepCode, tracker.RoleCoder, tracker.ResDone, &tracker.Output{Subject: "Draw a row"},
			tracker.ResLost, noResult, nil},
		{"code on a line of code", tracker.StepCode, tracker.RoleCoder, tracker.ResDone,
			&tracker.Output{Subject: "Draw a row", PageChecks: append(walked(), extra...)}, tracker.ResDone, "", nil},
		{pageless, tracker.StepDesign, tracker.RoleDesigner, contract.VerdictApprove, design(extra), tracker.ResClean, "", nil},
		{"code question", tracker.StepCode, tracker.RoleCoder, tracker.ResQuestion, &tracker.Output{Report: "which one?"},
			tracker.ResQuestion, "", nil},
		{"code passed", tracker.StepCode, tracker.RoleCoder, tracker.ResDone,
			&tracker.Output{Subject: "Draw a row", PageChecks: walked()}, tracker.ResDone, "", nil},
		{"code failed", tracker.StepCode, tracker.RoleCoder, tracker.ResDone,
			&tracker.Output{Subject: "Draw a row", PageChecks: failed}, tracker.ResDone, "", []string{"shows — an empty row"}},
		{"code failed and said so", tracker.StepCode, tracker.RoleCoder, tracker.ResDone,
			&tracker.Output{Subject: "Draw a row", PageChecks: failed, Unmet: []string{"shows: no row"}},
			tracker.ResDone, "", []string{"shows: no row"}},
		{"design without a result", tracker.StepDesign, tracker.RoleDesigner, contract.VerdictApprove, design(nil),
			tracker.ResLost, noResult, nil},
		{"design failed, no blocker", tracker.StepDesign, tracker.RoleDesigner, contract.VerdictApprove, design(failed),
			tracker.ResLost, errNoBlocker.Error(), nil},
		{"design failed", tracker.StepDesign, tracker.RoleDesigner, contract.VerdictNeedWork, design(failed, blocker),
			tracker.ResFindings, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := hostCtx(t, r)
			id := fileBug(t, r, "row")

			if c.step != tracker.StepGroom {
				fix := "ui/src/a.tsx"
				if c.name == pageless {
					fix = "a.go"
				}

				noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, groomed(fix).Groom))
				noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

				i, err := r.t.Get(ctx, id)
				noErr(t, err)
				noErr(t, r.Take(ctx, &i))
			}

			st, err := r.t.StartStep(ctx, id, c.step, c.role, tracker.Tier{})
			noErr(t, err)
			noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
			writeAnswer(t, r, &st, c.result, c.out)

			end := r.endOf(ctx, &st, tracker.KindIssue)
			if end.Result != c.want || !slices.Equal(end.Output.Unmet, c.unmet) {
				t.Errorf("ended %s, unmet %q, want %s, %q:\n%s", end.Result, end.Output.Unmet, c.want, c.unmet, end.Output.Report)
			}

			if c.want == tracker.ResLost && !strings.Contains(end.Output.Report, c.why) {
				t.Errorf("no %q in the report %q", c.why, end.Output.Report)
			}

			extraKept := slices.ContainsFunc(end.Output.PageChecks, func(p contract.PageCheck) bool { return p.N != 2 })
			if c.want != tracker.ResLost && extraKept {
				t.Errorf("an entry of no page line is kept: %+v", end.Output.PageChecks)
			}

			var g tracker.Groom
			if lerr := r.t.LatestInto(ctx, id, tracker.DocGroom, &g); c.step == tracker.StepGroom && !errors.Is(lerr, tracker.ErrNoDoc) {
				t.Errorf("a refused card is stored: %+v, %v", g, lerr)
			}
		})
	}
}

func TestAskListsPageLines(t *testing.T) {
	t.Parallel()

	const base = "http://127.0.0.1:9/patrol"

	line := tracker.DoneLine{Text: "shows", By: tracker.ByPage, Route: "#/a", State: "calm", Layout: tracker.LayoutBridge,
		Steps: "press j", See: "a row"}

	for _, c := range []struct {
		name, kind string
		live       bool
		fail       error
		has, lacks []string
	}{
		{"land on the live page", flow.AskFinal, true, nil, []string{"\n  - page: [`?state=calm#/a`](http://[::1]:1/patrol/?state=calm#/a)\n",
			"Open live page", "designer: passed — the row"}, []string{"steward -l", "```", base}},
		{"mockup on the live page", flow.AskMockup, true, nil, []string{"<http://[::1]:1/patrol/>", "](http://[::1]:1/patrol/?state=calm#/a)",
			"Open live page"}, []string{"steward -l", "running-page", "coder:"}},
		{"land", flow.AskFinal, false, nil, []string{"\n  - page: [`?state=calm#/a`](" + base + "?state=calm#/a)\n", "steward -l i1 preview", "press j", "see: a row",
			"coder: **not passed** — nothing", "designer: passed — the row"}, []string{"running-page", "Open live page"}},
		{"no address", flow.AskFinal, false, errNoAnswer, []string{"`?state=calm#/a`", "designer: passed"}, []string{"](", "steward -l"}},
		{"mockup", flow.AskMockup, false, nil, []string{"running-page", "`?state=calm#/a`", "see: a row"},
			[]string{"](", "steward -l", "coder:", "Open live page"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := t.Context()
			id := fileBug(t, r, "row")

			g := groomed("ui/src/a.tsx").Groom
			g.DoneWhen = []tracker.DoneLine{line}
			noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))
			noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

			if c.live {
				stub(r).live = &fakeLive{}
			}

			stub(r).runningPage = func(string) string { return "running-page" }
			stub(r).lanePage = func(string) (string, error) { return base, c.fail }

			// The results were given while the line stood second.
			result := func(saw string, passed bool) tracker.Output {
				return tracker.Output{PageChecks: []contract.PageCheck{{N: 2, Line: line.Text, Saw: saw, Passed: passed}}}
			}
			in := &flow.Input{Item: tracker.Item{ID: id}, Steps: []tracker.Step{
				{ID: 1, Step: tracker.StepCode, Result: tracker.ResDone, Ended: 1, Output: result("nothing", false)},
				{ID: 2, Step: tracker.StepDesign, Result: tracker.ResClean, Ended: 2, Output: result("the row", true)},
			}}
			noErr(t, r.ask(ctx, in, &flow.Decision{Ask: &flow.AskSpec{Kind: c.kind, Shots: true,
				Options: []tracker.Option{{Key: "Drop", Label: "Drop", Action: tracker.ActDrop}}}}))

			asks, err := r.t.Asks(ctx, id)
			if err != nil || len(asks) != 1 {
				t.Fatalf("asks %+v %v", asks, err)
			}

			got := asks[0].Question
			for _, want := range c.has {
				if !strings.Contains(got, want) {
					t.Errorf("no %q in:\n%s", want, got)
				}
			}

			for _, bad := range c.lacks {
				if strings.Contains(got, bad) {
					t.Errorf("%q in:\n%s", bad, got)
				}
			}
		})
	}
}
