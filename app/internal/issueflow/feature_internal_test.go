package issueflow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func TestTickWorkNetDown(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelComment)
	partRepos(t, r)

	ctx := t.Context()
	part := takePart(t, r)

	st, err := r.t.StartStep(ctx, part.ID, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.StepDirs(&st))

	review := fileReview(t, r, 1, fr.head)

	stub(r).readyFn = func(kind tracker.Kind) bool { return kind == tracker.KindIssue }
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	_, err = r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	ticks(t, r, 3)

	if !slices.Contains(f.ran, tracker.RoleSteward) || !slices.Contains(f.ran, tracker.RoleLead) {
		t.Errorf("ran %v: the issue's steps must start and advance", f.ran)
	}

	if slices.Contains(f.ran, tracker.RoleCoder) || slices.Contains(f.ran, tracker.RoleReviewer) {
		t.Errorf("ran %v: a part and a review take nothing new", f.ran)
	}

	if got := stateOf(t, r, review); got != tracker.StateNew {
		t.Errorf("review is %s, want it untaken", got)
	}

	open, err := r.t.OpenSteps(ctx)
	noErr(t, err)

	if slices.ContainsFunc(open, func(s tracker.Step) bool { return s.ID == st.ID }) {
		t.Errorf("open steps %+v: the part's running step must settle", open)
	}
}

func TestTickNotLive(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	running := true
	f.live = true
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	stub(r).aliveFn = func(*session.Session) bool { return running }

	_, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	ticks(t, r, 2)

	ran := len(f.ran)
	if ran != 2 {
		t.Fatalf("ran %v, want the triage and the lead step started", f.ran)
	}

	stub(r).liveFn = func(tracker.Kind) bool { return false }

	_, err = r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "another typo"})
	noErr(t, err)

	ticks(t, r, 3)

	open, err := r.t.OpenSteps(ctx)
	if err != nil || len(open) != 1 || len(f.stops) != 0 || len(f.ran) != ran {
		t.Fatalf("open steps %+v %v, stops %v, ran %v: the running step goes on and nothing starts", open, err, f.stops, f.ran)
	}

	running = false

	taken, _ := ans(tracker.ResGroomed, groomed("docs/a.md"))("")

	put(t, r.stepLog(&open[0]), resultLog(t, false, &taken))

	ticks(t, r, 1)

	if open, err = r.t.OpenSteps(ctx); err != nil || len(open) != 0 || len(f.ran) != ran {
		t.Fatalf("open steps %+v %v, ran %v: the ended step settles and nothing starts", open, err, f.ran)
	}
}

func TestCutStepKeepsAttempt(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	before, err := r.t.Get(ctx, id)
	noErr(t, err)

	st, err := r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.StepDirs(&st))
	put(t, r.stepLog(&st), "")

	live := false
	stub(r).liveFn = func(tracker.Kind) bool { return live }
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	r.settle(ctx, false)

	wantSteps(t, r, id, 0, "")

	if len(f.ran) != 0 {
		t.Fatalf("ran %v: a cut step starts nothing while its kind is not live", f.ran)
	}

	live = true

	r.settle(ctx, false)

	if len(f.ran) != 1 || f.ran[0] != tracker.RoleLead {
		t.Fatalf("ran %v, want the cut step rerun once live", f.ran)
	}

	r.settle(ctx, false)
	wantSteps(t, r, id, st.Round, tracker.ResGroomed)

	if after, gerr := r.t.Get(ctx, id); gerr != nil || after.Attempt != before.Attempt {
		t.Fatalf("attempt %d -> %d %v: the rerun spends none", before.Attempt, after.Attempt, gerr)
	}
}

// wantSteps wants the item's one step, in round when it has ended, open with an empty result: no lost row came of it.
func wantSteps(t *testing.T, r *Runner, id int64, round int, result string) {
	t.Helper()

	steps, err := r.t.AllSteps(t.Context(), id)
	if err != nil || len(steps) != 1 || steps[0].Result != result || result != "" && steps[0].Round != round {
		t.Fatalf("steps %+v %v, want one with result %q", steps, err, result)
	}
}

func TestCutShort(t *testing.T) {
	t.Parallel()

	line := func(a answer) string {
		out, err := json.Marshal(a)
		noErr(t, err)

		res, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(out)})
		noErr(t, err)

		return string(res) + "\n"
	}

	for _, c := range []struct {
		name, log string
		want      bool
	}{
		{"no log", "", true},
		{"blocked", line(answer{Result: tracker.ResBlocked}), true},
		{"a result the step lacks", line(answer{Result: tracker.ResPassed}), true},
		{"done", line(answer{Result: tracker.ResDone}), false},
	} {
		path := filepath.Join(t.TempDir(), "step.jsonl")
		if c.log != "" {
			noErr(t, os.WriteFile(path, []byte(c.log), 0o600))
		}

		if got := engine.CutShort(path, engine.Results(tracker.StepCode)); got != c.want {
			t.Errorf("%s: cutShort = %v, want %v", c.name, got, c.want)
		}
	}
}
