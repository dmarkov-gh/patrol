package tracker

import (
	"slices"
	"testing"
)

func TestReadyLands(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	type run struct {
		result  string
		out     Output
		attempt bool // a new attempt starts before the run
	}

	pass, fail := run{result: ResPassed}, run{result: ResFailed}

	for _, c := range []struct {
		name string
		runs []run
		want int // the index of the run that makes the issue ready, -1 for absent
	}{
		{"no checks", nil, -1},
		{"first pass", []run{pass, pass}, 0},
		{"own failure", []run{pass, fail}, -1},
		{"batch failure", []run{pass, {result: ResFailed, out: Output{Batch: &BatchRun{Tip: "a"}}}}, 0},
		{"main red", []run{pass, {result: ResFailed, out: Output{MainRed: "abc"}}}, 0},
		{"blocked", []run{pass, {result: ResBlocked}}, 0},
		{"pass after own failure", []run{pass, fail, pass}, 0},
		{"failure first", []run{fail, pass}, 1},
		{"older attempt", []run{pass, {result: ResBlocked, attempt: true}}, -1},
		{"new attempt", []run{pass, {result: ResPassed, attempt: true}}, 1},
	} {
		id := file(t, s, c.name)
		noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

		var steps []int64

		for _, x := range c.runs {
			if x.attempt {
				_, err := s.db.ExecContext(ctx, `UPDATE item SET attempt = attempt + 1 WHERE id = ?`, id)
				noErr(t, err)
			}

			st := startedStep(t, s, id, StepChecks, RolePatrol)
			_, err := s.EndStep(ctx, st.ID, &End{Result: x.result, Output: x.out})
			noErr(t, err)

			steps = append(steps, st.ID)
		}

		startedStep(t, s, id, StepChecks, RolePatrol) // a running step counts for nothing

		got, err := s.ReadyLands(ctx, []int64{id})
		noErr(t, err)

		want := int64(0)
		if c.want >= 0 {
			want = steps[c.want]
		}

		if got[id] != want || len(got) != len(slices.DeleteFunc([]int64{want}, func(n int64) bool { return n == 0 })) {
			t.Errorf("%s: ready %v, want step %d of %v", c.name, got, want, steps)
		}
	}
}
