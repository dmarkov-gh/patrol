package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

var errNoBlocker = errors.New("a page line did not pass and no finding is a blocker")

// checkDoneLines refuses a groom with a done_when line no check is named for, and a done code or a design answer
// without a result for each page line of the card in force. A line the coder did not pass joins its unmet ones.
func (r *Runner) checkDoneLines(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	switch {
	case st.Step == tracker.StepGroom:
		return checkGrooms(end)
	case st.Step == tracker.StepCode && end.Result == tracker.ResDone, st.Step == tracker.StepDesign:
	default:
		return nil
	}

	var g tracker.Groom
	if err := r.t.LatestInto(ctx, st.Item, tracker.DocGroom, &g); errors.Is(err, tracker.ErrNoDoc) {
		return nil
	} else if err != nil {
		return err
	}

	out := &end.Output

	checks, err := g.CheckPages(out.PageChecks)
	if err != nil {
		return err
	}

	out.PageChecks = checks

	for _, c := range out.PageChecks {
		switch {
		case c.Passed:
		case st.Step == tracker.StepDesign:
			if !contract.Blocking(out.Findings) {
				return fmt.Errorf("%w: %s", errNoBlocker, c.Line)
			}
		case !slices.ContainsFunc(out.Unmet, func(u string) bool { return strings.Contains(u, c.Line) }):
			out.Unmet = append(out.Unmet, c.Line+" — "+c.Saw)
		}
	}

	return nil
}

func checkGrooms(end *tracker.End) error {
	if end.Result == tracker.ResGroomed && end.Output.Groom != nil {
		return end.Output.Groom.CheckAnswered()
	}

	if end.Result != tracker.ResSplit {
		return nil
	}

	for k := range end.Output.Parts {
		p := &end.Output.Parts[k]
		if p.Groom == nil {
			continue
		}

		if err := p.Groom.CheckAnswered(); err != nil {
			return fmt.Errorf("part %q: %w", p.Title, err)
		}
	}

	return nil
}

// askTail is what stands under an ask's question: on a final ask the card's page lines with their results, on a mockup
// ask the page and the lines without, on any other ask with shots the page: the live one, else the running preview.
func (r *Runner) askTail(ctx context.Context, in *flow.Input, d *flow.Decision) string {
	var g tracker.Groom
	if err := r.t.LatestInto(ctx, in.Item.ID, tracker.DocGroom, &g); err != nil && !errors.Is(err, tracker.ErrNoDoc) {
		r.Errorf(ctx, "ask-page-lines", err, "page lines of #%d", in.Item.ID)
	}

	var live string
	if r.Levels().LivePages > 0 {
		live = r.liveAddress(ctx, in.Item.ID, &g)
	}

	if d.Ask.Kind == flow.AskFinal && g.HasPageLine() {
		return r.landPageList(ctx, in, &g, live)
	}

	var parts []string

	if d.Ask.Shots {
		if live != "" {
			parts = append(parts, flow.Template(engine.TextDemo)+" <"+live+">")
		} else if url := r.previews.RunningPage(Lane(in.Item.ID)); url != "" {
			parts = append(parts, flow.Template(engine.TextDemo)+" "+url)
		}
	}

	if d.Ask.Kind == flow.AskMockup {
		if list := engine.PageList(&g, live, "", nil, nil); list != "" {
			parts = append(parts, list)
		}
	}

	if live != "" && len(parts) > 0 {
		parts = append(parts, engine.StartLine())
	}

	return strings.Join(parts, "\n\n")
}

// landPageList links the page lines to the issue's live page, or to its preview when live is empty.
func (r *Runner) landPageList(ctx context.Context, in *flow.Input, g *tracker.Groom, live string) string {
	code, design := flow.LastEnded(in.Steps, tracker.StepCode), flow.LastEnded(in.Steps, tracker.StepDesign)
	if live != "" {
		return engine.PageList(g, live, engine.StartLine(), code, design)
	}

	lane := Lane(in.Item.ID)

	base, err := r.previews.LanePage(lane)
	if err != nil {
		r.Errorf(ctx, "ask-lane-page", err, "page address of #%d", in.Item.ID)

		base = ""
	}

	var start string
	if base != "" {
		start = engine.StartBlock("cd " + r.paths.Root + "\nscripts/patrol steward -l " + lane + " preview")
	}

	return engine.PageList(g, base, start, code, design)
}
