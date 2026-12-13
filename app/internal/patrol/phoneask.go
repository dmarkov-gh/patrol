package patrol

import (
	"context"
	"errors"
	"fmt"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/store"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// PhoneAsk is the stored ask id, an open action, an item's question or the planner's; tracker.ErrNoAsk for any other row.
func (d desk) PhoneAsk(ctx context.Context, id int64) (web.PhoneAsk, error) {
	for _, read := range []func(context.Context, int64) (web.PhoneAsk, error){d.actionAsk, d.itemAsk, d.plannerAsk} {
		if a, err := read(ctx, id); !errors.Is(err, store.ErrNotFound) {
			return a, err
		}
	}

	return web.PhoneAsk{}, fmt.Errorf("%w %d", tracker.ErrNoAsk, id)
}

func (d desk) actionAsk(ctx context.Context, id int64) (web.PhoneAsk, error) {
	a, err := bus.OpenAction(ctx, d.p.db, id)
	if err != nil {
		return web.PhoneAsk{}, err
	}

	return web.PhoneAsk{Item: a.Item, Open: true, Action: true, Bind: a.Bind, Command: a.Command}, nil
}

// itemAsk is an item's question; a question without a step has Step "".
func (d desk) itemAsk(ctx context.Context, id int64) (web.PhoneAsk, error) {
	item, _, conversation, err := bus.QuestionRow(ctx, d.p.db, id)
	if err != nil {
		return web.PhoneAsk{}, err
	}

	calls, err := bus.Calls(ctx, d.p.db, []int64{id})
	if err != nil {
		return web.PhoneAsk{}, err
	}

	if _, call := calls[id]; call {
		return web.PhoneAsk{}, store.ErrNotFound
	}

	step, _, _, err := bus.QuestionStep(ctx, d.p.db, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return web.PhoneAsk{}, err
	}

	i, err := d.p.tracker.Get(ctx, item)
	if err != nil {
		return web.PhoneAsk{}, err
	}

	q, err := bus.QuestionOf(ctx, d.p.db, id)

	return web.PhoneAsk{Item: item, Kind: i.Kind, Step: step, Open: conversation == bus.ConversationOpen, Question: q}, err
}

// PhoneLand is the change of an issue's land ask, each step told by its report and findings' counts alone.
func (d desk) PhoneLand(ctx context.Context, ask int64) (web.PhoneLand, error) {
	l, err := d.p.runner.PhoneLand(ctx, ask)
	if err != nil {
		return web.PhoneLand{}, err
	}

	out := web.PhoneLand{Tree: l.Tree, Behind: l.Behind, Files: l.Files, Report: phoneReport(l.Code), Checks: phoneReport(l.Checks)}
	if l.Refused != nil {
		out.Refused = l.Refused.Error()
	}

	if l.Review != nil {
		count := func(s contract.Severity) int { return len(contract.Only(l.Review.Output.Findings, s)) }
		out.Review = &web.PhoneReview{At: l.Review.Ended, Blockers: count(contract.SeverityBlocker),
			Shoulds: count(contract.SeverityShould), Nits: count(contract.SeverityNit)}
	}

	return out, nil
}

func phoneReport(st *tracker.Step) *web.PhoneReport {
	if st == nil {
		return nil
	}

	return &web.PhoneReport{At: st.Ended, Result: st.Result, Text: st.Output.Report}
}

// AnswerLand has the runner store a phone's Land and act on it now.
func (d desk) AnswerLand(ctx context.Context, ask int64, key, tree string) error {
	if err := d.mayAnswer(ctx, ask, key); err != nil {
		return err
	}

	err := d.p.runner.AnswerPhoneLand(ctx, ask, key, tree)

	d.answered()

	return err
}

// mayAnswer refuses the option of an ask whose part was amended since, or whose Sketch is open.
func (d desk) mayAnswer(ctx context.Context, ask int64, key string) error {
	if err := d.p.refuseAmendedAnswer(ctx, ask, key); err != nil {
		return err
	}

	return d.p.areaChats().RefuseSketchAnswer(ctx, ask)
}

// answered wakes the runner and the page after an answer.
func (d desk) answered() {
	d.p.stepExited()
	d.p.web.Push()
}

func (d desk) plannerAsk(ctx context.Context, id int64) (web.PhoneAsk, error) {
	row, err := bus.TaskQuestion(ctx, d.p.db, id)
	if err != nil {
		return web.PhoneAsk{}, err
	}

	q, err := bus.QuestionOf(ctx, d.p.db, id)

	return web.PhoneAsk{Task: row.Task, Open: row.Answered == 0, Question: q}, err
}
