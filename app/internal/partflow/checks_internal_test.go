package partflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/repocfg"
	"patrol/internal/tracker"
)

var errMakeExit = errors.New("exit 2")

// makeCall is one make run of a part's checks step: its target and the item it runs for.
type makeCall struct {
	target string
	checks int64
}

func TestPartChecksStep(t *testing.T) {
	t.Parallel()

	const narrowed = "patrol make: narrowed to 1 test files of the diff from abc, the full run is CI's: a.test.ts"

	var printed strings.Builder

	printed.WriteString("make log: /steps/make-1.log\n" + narrowed + "\n")

	for n := range 60 {
		fmt.Fprintf(&printed, "line %d\n", n)
	}

	printed.WriteString("exit code: 2\n--- FAIL: TestA\n")

	cases := []struct {
		name, leader  string
		listed        []string
		errs          map[string][]error // what each make run of a target returns, in turn
		out           string
		result        string
		calls         []string
		report, notIn []string
		log           []string
		artifacts     int
	}{
		{name: "listed", listed: []string{"lint", "test", "deploy", repocfg.CheckJSON}, result: tracker.ResPassed,
			calls:     []string{"lint", "test"},
			report:    []string{"make lint: exit 0", "make test: exit 0", "patrol checks json: exit 0", "git diff --check ", "deploy"},
			artifacts: 4},
		{name: "still running", listed: []string{"lint"}, result: tracker.ResPassed,
			errs:  map[string][]error{"lint": {engine.ErrMakeRunning, engine.ErrMakeRunning}},
			calls: []string{"lint", "lint", "lint"}, report: []string{"make lint: exit 0"}, artifacts: 2},
		{name: "failure", listed: []string{"lint", "test"}, result: tracker.ResFailed, out: printed.String(),
			errs:  map[string][]error{"lint": {errMakeExit}},
			calls: []string{"lint"}, report: []string{"make lint: failed", narrowed}, notIn: []string{"make test", "git diff"},
			log: []string{"make log: /steps/make-1.log", "line 0\n", "line 59", "exit code: 2", "--- FAIL: TestA"}, artifacts: 1},
		{name: "stale target", listed: []string{"lint", "test"}, result: tracker.ResBlocked,
			out:   "make: *** No rule to make target `lint'.  Stop.\n",
			errs:  map[string][]error{"lint": {errMakeExit}},
			calls: []string{"lint"}, notIn: []string{"make test", "git diff"}, artifacts: 1,
			report: []string{"make lint: failed", partRepo, "lint, test", "local/repositories.yaml", "config.yml"}},
		{name: "missing prerequisite", listed: []string{"lint"}, result: tracker.ResFailed,
			out:   "make: *** No rule to make target 'gen.go', needed by 'lint'.  Stop.\n",
			errs:  map[string][]error{"lint": {errMakeExit}},
			calls: []string{"lint"}, notIn: []string{"config.yml"}, artifacts: 1},
		{name: "run command", listed: []string{"run:true"}, result: tracker.ResPassed,
			report: []string{"true: exit 0", "git diff --check "}, artifacts: 2},
		{name: "none", listed: []string{repocfg.CheckNone}, result: tracker.ResPassed,
			report: []string{"git diff --check "}, artifacts: 1},
		{name: "run command fails", listed: []string{"run:false"}, result: tracker.ResFailed,
			report: []string{"false: exit 1"}, notIn: []string{"git diff"}, artifacts: 1},
		{name: "run command not found", listed: []string{"run:env patrol-no-such-tool"}, result: tracker.ResBlocked,
			report: []string{"exit 127", partRepo, "env patrol-no-such-tool", "local/repositories.yaml", "config.yml"},
			notIn:  []string{"git diff"}, artifacts: 1},
		{name: "no checks", result: tracker.ResPassed, report: []string{partRepo, "lists no checks", "git diff --check "},
			artifacts: 1},
		{name: "leader skip", listed: []string{"lint", "test"}, leader: "Skip `lint`: it fails on main too.",
			result: tracker.ResPassed, calls: []string{"test"},
			report: []string{"skipped by the leader: lint", "it fails on main too", "make test: exit 0"},
			notIn:  []string{"make lint"}, artifacts: 2},
		{name: "leader skip run command", listed: []string{"run:false"}, leader: "Skip `false`.",
			result: tracker.ResPassed, report: []string{"skipped by the leader: run:false"},
			notIn: []string{"false: exit"}, artifacts: 1},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, f := newRig(t)
			partRepos(t, r)
			setMakeTargets(r, []string{"lint", "test"})

			r.st.repoChecks = func(string) ([]string, error) { return c.listed, nil }
			calls := stubMake(r, c.out, c.errs)

			f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

			i := filePart(t, r, "api", tracker.SizeS)
			if c.leader != "" {
				i = r.take(t, i.ID)
				noErr(t, r.T.Retry(t.Context(), i.ID, tracker.RoleForeman, tracker.StepChecks, c.leader, 0))
			}

			for range 4 {
				r.Ticks(t, 1)

				if checksRan(t, r, i.ID) {
					break
				}
			}

			if c.result == tracker.ResBlocked {
				r.Ticks(t, 2)
			}

			if len(f.Ran) != 1 || f.Ran[0] != tracker.RoleCoder {
				t.Errorf("the tick launched %v, want the coder once", f.Ran)
			}

			st := lastChecks(t, r, i.ID)
			if st.Role != tracker.RolePatrol || st.Session != "" || st.Result != c.result {
				t.Fatalf("checks step %+v, want %s by patrol without a session", st, c.result)
			}

			wantCalls(t, *calls, c.calls, i.ID)
			mustContain(t, "checks report", st.Output.Report, c.report...)
			mustContain(t, "checks log", st.Output.Log, c.log...)
			lacks(t, "checks report", st.Output.Report, c.notIn...)
			wantLogs(t, r, &st, c.artifacts)
		})
	}
}

func TestPartChecksTakesACoderPass(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		taken bool
		// spoil changes what stands between the kept pass and the checks step.
		spoil func(t *testing.T, r *rig, id int64, wt string)
	}{
		{name: "equal tree", taken: true},
		{name: "changed byte", spoil: func(t *testing.T, _ *rig, _ int64, wt string) {
			t.Helper()
			noErr(t, os.WriteFile(filepath.Join(wt, "changed"), []byte("x"), 0o600))
		}},
		{name: "newer code step", spoil: func(t *testing.T, r *rig, id int64, _ string) {
			t.Helper()
			endPartStep(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{})
		}},
		{name: "checks rerun", spoil: func(t *testing.T, r *rig, id int64, _ string) {
			t.Helper()
			noErr(t, r.T.Retry(t.Context(), id, tracker.RoleForeman, tracker.StepChecks, "", 0))
		}},
		{name: "another target"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, f := newRig(t)
			partRepos(t, r)
			setMakeTargets(r, []string{"lint", "test"})

			log := filepath.Join(t.TempDir(), "make.log")
			noErr(t, os.WriteFile(log, []byte("coder's run\n"), 0o600))

			var id, code int64

			r.st.repoChecks = func(string) ([]string, error) {
				steps, err := r.T.Steps(t.Context(), id, 0)
				noErr(t, err)

				k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.Ended != 0 })
				if k < 0 || code != 0 {
					return []string{"lint"}, nil
				}

				code = steps[k].ID

				i, err := r.T.Get(t.Context(), id)
				noErr(t, err)

				wt := r.E.Checkout(i.Kind).Dir(&i)
				tree, err := engine.ScratchTree(t.Context(), wt)
				noErr(t, err)

				target := "lint"
				if c.name == "another target" {
					target = "test"
				}

				noErr(t, r.T.KeepMakePass(t.Context(), code, target, tree, log))

				if c.spoil != nil {
					c.spoil(t, r, id, wt)
				}

				return []string{"lint"}, nil
			}
			calls := stubMake(r, "", nil)

			f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})
			id = filePart(t, r, "api", tracker.SizeS).ID

			for range 4 {
				r.Ticks(t, 1)

				if checksRan(t, r, id) {
					break
				}
			}

			st := lastChecks(t, r, id)
			from := fmt.Sprintf("code step #%d ", code)

			if st.Result != tracker.ResPassed || code == 0 {
				t.Fatalf("checks step %+v after code step %d", st, code)
			}

			if c.taken {
				wantCalls(t, *calls, nil, id)
				mustContain(t, "checks report", st.Output.Report, from, filepath.Base(log))
				mustContain(t, "checks log", st.Output.Log, "coder's run")

				return
			}

			wantCalls(t, *calls, []string{"lint"}, id)
			lacks(t, "checks report", st.Output.Report, from)
		})
	}
}

// stubMake makes each make run write out and return the next of errs for its target, nil once they run out.
func stubMake(r *rig, out string, errs map[string][]error) *[]makeCall {
	var calls []makeCall

	r.st.makeRun = func(_ context.Context, _, target string, checks int64, log io.Writer) error {
		calls = append(calls, makeCall{target, checks})

		if _, err := io.WriteString(log, out); err != nil {
			return err
		}

		next := errs[target]
		if len(next) == 0 {
			return nil
		}

		errs[target] = next[1:]

		return next[0]
	}

	return &calls
}

func wantCalls(t *testing.T, calls []makeCall, want []string, id int64) {
	t.Helper()

	got := make([]string, 0, len(calls))

	for _, call := range calls {
		if got = append(got, call.target); call.checks != id {
			t.Errorf("make %s ran for item %d, want %d", call.target, call.checks, id)
		}
	}

	if !slices.Equal(got, want) {
		t.Errorf("make ran %v, want %v", got, want)
	}
}

// wantLogs checks st keeps n log artifacts beside the task card, the report naming them.
func wantLogs(t *testing.T, r *rig, st *tracker.Step, n int) {
	t.Helper()

	dir := filepath.Join(r.Paths.Cards(), "T-1")
	if rel, _ := filepath.Rel(r.Root, dir); n > 0 && !strings.Contains(st.Output.Report, ", log "+rel+"/checks-api-") {
		t.Errorf("checks report names no log under %s:\n%s", rel, st.Output.Report)
	}

	arts, err := r.T.Artifacts(t.Context(), st.Item)
	noErr(t, err)

	if got := len(slices.DeleteFunc(arts, func(a tracker.Artifact) bool {
		return a.Step != st.ID || a.Kind != tracker.ArtLog || filepath.Dir(a.Path) != dir
	})); got != n {
		t.Errorf("%d log artifacts of the checks step, want %d", got, n)
	}
}

// TestPartChecksTakesASlot: a part whose checks step runs holds its slot, so another part waits.
func TestPartChecksTakesASlot(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)
	r.E.Running().Slots[tracker.KindPart] = 1
	f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

	checking := r.take(t, filePart(t, r, "api", tracker.SizeS).ID)
	_, err := r.T.StartStep(t.Context(), checking.ID, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	next := filePart(t, r, "web", tracker.SizeS)
	r.Ticks(t, 2)

	if got, err := r.T.Get(t.Context(), next.ID); err != nil || got.State != tracker.StateNew || len(f.Ran) != 0 {
		t.Fatalf("a part started beside a running checks step in its one slot: %s %v, ran %v", got.State, err, f.Ran)
	}
}

// TestPartStepLimit: a step at its own limit makes another part wait, naming the holder, until the first one ends.
func TestPartStepLimit(t *testing.T) {
	t.Parallel()

	for _, step := range []string{tracker.StepCode, tracker.StepMake} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()

			r, f := newRig(t)
			partRepos(t, r)
			limits := *r.E.Running()
			limits.StepLimits = map[tracker.Kind]map[string]int{tracker.KindPart: {step: 1}}
			r.E.SetRunning(&limits)

			f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add web", Report: "done"})
			ctx := t.Context()

			first := r.take(t, filePart(t, r, "api", tracker.SizeS).ID)
			held := openStepOf(t, r, first.ID, step, tracker.RolePatrol)
			next := filePart(t, r, "web", tracker.SizeS)

			// A make follows other steps: the leader's retry asks for one.
			if step == tracker.StepMake {
				next = r.take(t, next.ID)
				next.Shape.Make = true
				noErr(t, r.T.SetShape(ctx, next.ID, &next.Shape))
				_, err := r.T.EndStep(ctx, openStepOf(t, r, next.ID, tracker.StepCode, tracker.RoleCoder).ID,
					&tracker.End{Result: tracker.ResDone})
				noErr(t, err)
				noErr(t, r.T.Retry(ctx, next.ID, tracker.RoleForeman, step, "", 0))
			}

			started := func() bool {
				got, err := r.T.Get(ctx, next.ID)
				noErr(t, err)

				// A make with no target in the repo leaves no step, only its shape.
				return len(f.Ran) > 0 || step == tracker.StepMake && !got.Shape.Make
			}

			r.Ticks(t, 2)

			d, _, err := r.T.Decision(ctx, next.ID)
			noErr(t, err)

			if want := "#" + strconv.FormatInt(first.ID, 10); started() || !strings.Contains(d.Reason, want) {
				t.Fatalf("beside a held %s step: ran %v, decision %q, want a wait naming %s", step, f.Ran, d.Reason, want)
			}

			_, err = r.T.EndStep(ctx, held.ID, &tracker.End{Result: tracker.ResStopped})
			noErr(t, err)
			noErr(t, r.E.CloseItem(ctx, &first, tracker.StateWontfix, ""))
			r.Ticks(t, 2)

			if !started() {
				t.Errorf("the %s step did not start after the holder's ended, ran %v", step, f.Ran)
			}
		})
	}
}

// TestPartChecksLeaderText: a checks retry text holds until a newer one, a retry without text keeps it.
func TestPartChecksLeaderText(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)
	setMakeTargets(r, []string{"lint", "test"})
	r.st.repoChecks = func(string) ([]string, error) { return []string{"lint", "test", repocfg.CheckJSON}, nil }

	i := takePart(t, r)
	ctx := t.Context()

	skipped := func(want ...string) {
		t.Helper()

		p, err := r.f.ChecksPlan(ctx, &i)
		noErr(t, err)

		if !slices.Equal(p.Skipped, want) || slices.ContainsFunc(want, func(s string) bool { return slices.Contains(p.Targets, s) }) {
			t.Errorf("plan %+v, want %v skipped", p, want)
		}
	}

	retry := func(text string) {
		noErr(t, r.T.Retry(ctx, i.ID, tracker.RoleForeman, tracker.StepChecks, text, 0))
	}

	skipped()
	retry("Skip `lint` and `patrol:json`.")
	skipped("lint", repocfg.CheckJSON)
	endPartStep(t, r, i.ID, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{})
	retry("")
	skipped("lint", repocfg.CheckJSON)
	retry("Skip `test` now.")
	skipped("test")
}

// lastChecks is the part's newest checks step.
func lastChecks(t *testing.T, r *rig, id int64) tracker.Step {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	for k := range slices.Backward(steps) {
		if steps[k].Step == tracker.StepChecks {
			return steps[k]
		}
	}

	t.Fatalf("no checks step: %+v", steps)

	return tracker.Step{}
}

func lacks(t *testing.T, what, text string, nots ...string) {
	t.Helper()

	for _, not := range nots {
		if strings.Contains(text, not) {
			t.Errorf("%s holds %q:\n%s", what, not, text)
		}
	}
}
