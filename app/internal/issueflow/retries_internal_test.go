package issueflow

import (
	"context"
	"sync/atomic"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// rebuilt is a second Runner over r's paths, tracker and sessions: a reload.
func rebuilt(r *Runner, f *fakeSessions) *Runner {
	st := stub(r)
	r2 := stubBuild(r.paths, r.t, f, &Config{Proposals: r.proposals, Awake: r.Keeper},
		&stubs{settings: st.settings, worker: st.worker, aliveFn: st.aliveFn, steward: f.Triage})
	f.r = r2
	r2.checks.Exec = passMake

	return r2
}

func TestRetriesSurviveRebuild(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	ctx := t.Context()
	id := st.Item

	noErr(t, r.t.MarkAPIRetried(ctx, st.ID))
	noErr(t, r.t.MarkCut(ctx, st.ID))

	fail, err := r.failureOf(ctx, kindRerun, &flow.Input{})
	noErr(t, err)

	fail.retryStep = "code"
	r.storeFailure(ctx, id, &fail)

	r2 := rebuilt(r, f)

	if !r2.stuck(ctx, id, &fail) {
		t.Error("the rebuilt runner forgot the rebase conflict")
	}

	if cut, err := r2.t.TakeCut(ctx, st.ID); err != nil || !cut {
		t.Errorf("cut mark %t, %v", cut, err)
	}

	put(t, r2.stepLog(&st), apiErrorLog)
	ageLog(t, r2.stepLog(&st), limitGrace+1)
	r2.settle(ctx, false)

	got := onlyStep(t, r2, id)
	if got.Result != tracker.ResLost || len(f.ran) != 0 {
		t.Errorf("step %q, ran %v, want lost with no second rerun", got.Result, f.ran)
	}
}

// writeProof counts the errors r reports and returns a function that runs each statement on r's database, where
// a table turned into a view still reads and any write to it fails.
func writeProof(t *testing.T, r *Runner) (errs *atomic.Int32, exec func(...string)) {
	t.Helper()

	errs = &atomic.Int32{}
	stub(r).errSink = func(context.Context, string, int64, string, string, ...any) { errs.Add(1) }

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	return errs, func(stmts ...string) {
		t.Helper()

		for _, q := range stmts {
			if _, err := db.ExecContext(t.Context(), q); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestNoFailureNoWrite(t *testing.T) {
	t.Parallel()

	r, _, st := openGroom(t)
	errs, exec := writeProof(t, r)

	exec(`DROP TABLE item_failure`, `CREATE VIEW item_failure AS
SELECT 0 AS item, '' AS kind, '' AS main_head, '' AS tree, '' AS retry_step, 0 AS retry_after, 0 AS retry_seq WHERE 0`)

	r.keepFailure(t.Context(), st.Item, &flow.Decision{})

	if n := errs.Load(); n != 0 {
		t.Errorf("%d errors: a decide on an issue with no failure wrote to item_failure", n)
	}
}

func TestHeldCutStepMarkedOnce(t *testing.T) {
	t.Parallel()

	r, _, st := openGroom(t)
	ctx := t.Context()
	errs, exec := writeProof(t, r)

	stub(r).liveFn = func(tracker.Kind) bool { return false }

	put(t, r.stepLog(&st), apiErrorLog)

	if again, hold := r.CutByOutage(ctx, &st, engine.Results(st.Step)); again || !hold {
		t.Fatalf("again %t, hold %t, want the step held", again, hold)
	}

	exec(`CREATE TABLE step_retry_copy AS SELECT step, api, cut, blind FROM step_retry`, `DROP TABLE step_retry`,
		`CREATE VIEW step_retry AS SELECT step, api, cut, blind FROM step_retry_copy`)

	if again, hold := r.CutByOutage(ctx, &st, engine.Results(st.Step)); again || !hold {
		t.Fatalf("again %t, hold %t, want the step held again", again, hold)
	}

	if n := errs.Load(); n != 0 {
		t.Errorf("%d errors: a held cut step already marked was written again", n)
	}
}

// cutAndRebuild leaves a make step cut while the checks are stopped, rebuilds the runner and returns it with the step's item.
func cutAndRebuild(t *testing.T) (r2 *Runner, id int64) {
	t.Helper()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "cut"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RoleLead, tracker.StateGroomed, tracker.Waiting{}))

	item, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &item))

	st, err := r.t.StartStep(ctx, id, tracker.StepMake, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	r.StopChecks(t.Context())

	end := tracker.End{Result: tracker.ResPassed, Minutes: 7}

	var cut atomic.Bool

	cut.Store(true)

	if !r.KeepCut(ctx, &cut, id, st.ID, tracker.StepMake, &end) {
		t.Fatal("keepCut did not keep the step open")
	}

	r2 = rebuilt(r, f)

	if open, err := r2.t.OpenSteps(ctx); err != nil || len(open) != 1 {
		t.Fatalf("open steps %d, %v: the rebuild ended the cut step", len(open), err)
	}

	return r2, id
}

func TestCutStepsSurviveRebuild(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(*Runner){
		"resume":  func(r *Runner) { r.ResumeChecks(t.Context()) },
		"recover": func(r *Runner) { r.Recover(t.Context()) },
	} {
		r2, id := cutAndRebuild(t)
		end(r2)

		got := onlyStep(t, r2, id)
		if got.Result != tracker.ResLost || got.Minutes != 7 || got.Output.Report != "patrol stopped during the make" {
			t.Errorf("%s: step %q, %d min, report %q", name, got.Result, got.Minutes, got.Output.Report)
		}

		if left, err := r2.t.TakeCutSteps(t.Context()); err != nil || len(left) != 0 {
			t.Errorf("%s: cut rows %v, %v left", name, left, err)
		}
	}
}
