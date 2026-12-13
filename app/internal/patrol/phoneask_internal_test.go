package patrol

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestPhoneAsk(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	d := desk{p: p}

	issue, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "Hero"})
	noErrT(t, err)

	st, err := p.tracker.StartStep(ctx, issue, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErrT(t, err)

	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResGroomed, Output: tracker.Output{Report: "Which?"}})
	noErrT(t, err)

	groom, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: issue, Step: st.ID, Question: "which?", Options: []tracker.Option{
		{Key: "Go", Label: "go", Action: tracker.ActApprove}, {Key: "Drop", Label: "drop", Action: tracker.ActDrop}}})
	noErrT(t, err)

	planner, err := p.tasks.Ask(ctx, "DEMO-1", "Which repo?", []tracker.Option{{Key: "api", Label: "the api"}})
	noErrT(t, err)

	plain, err := p.areaRuns().AddAsk(ctx, "keeper", 0, &area.Ask{Text: "free space on the disk"})
	noErrT(t, err)

	bound, err := p.areaRuns().AddAsk(ctx, "keeper", 0, &area.Ask{Text: "prune the worktrees", Command: "make prune", Dir: "/r"})
	noErrT(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE delivery SET payload = json_set(payload, '$.bind', 'before:code') WHERE id = ?`, bound)
	noErrT(t, err)

	want := func(id int64, actions []string, w *web.PhoneAsk) {
		t.Helper()

		a, aerr := d.PhoneAsk(ctx, id)
		noErrT(t, aerr)

		got := make([]string, 0, len(a.Question.Options))
		for _, o := range a.Question.Options {
			got = append(got, o.Action)
		}

		a.Question = bus.QuestionBlock{}
		if !reflect.DeepEqual(a, *w) || !slices.Equal(got, actions) {
			t.Errorf("ask %d: %+v with %q, want %+v with %q", id, a, got, *w, actions)
		}
	}

	want(groom, []string{tracker.ActApprove, tracker.ActDrop}, &web.PhoneAsk{Item: issue, Kind: tracker.KindIssue,
		Step: tracker.StepGroom, Open: true})
	want(planner, []string{""}, &web.PhoneAsk{Task: "DEMO-1", Open: true})
	want(plain, nil, &web.PhoneAsk{Open: true, Action: true})
	want(bound, nil, &web.PhoneAsk{Open: true, Action: true, Command: "make prune", Bind: "before:code"})

	noErrT(t, p.tasks.Answer(ctx, "DEMO-1", planner, "", "the api"))
	want(planner, []string{""}, &web.PhoneAsk{Task: "DEMO-1"})

	call := openedCall(t, p, "which way?", "ask:sage:1")

	for _, id := range []int64{call.Delivery, 9999} {
		if _, err := d.PhoneAsk(ctx, id); !errors.Is(err, tracker.ErrNoAsk) {
			t.Errorf("row %d: %v, want ErrNoAsk", id, err)
		}
	}
}
