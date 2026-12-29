package tracker

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func timesStep(runs ...CheckRun) Step { return Step{Output: Output{Runs: runs}} }

func TestAggregateTimes(t *testing.T) {
	t.Parallel()

	steps := []Step{
		timesStep(CheckRun{
			Packages: []PackageTime{{Pkg: "a", Build: 2, Link: 0, Run: 10}, {Pkg: "b", Run: 1}},
			Tests:    []TestTime{{Pkg: "a", Test: "T1", Seconds: 3}, {Pkg: "a", Test: "T2", Seconds: 9}},
			Files:    []FileTime{{File: "x.test.ts", Environment: 100, Collect: 200, Tests: 300, Duration: 600}},
		}),
		timesStep(CheckRun{
			Packages: []PackageTime{{Pkg: "a", Build: 4, Link: 0, Run: 20}},
			Tests:    []TestTime{{Pkg: "a", Test: "T1", Seconds: 5}},
			Files:    []FileTime{{File: "x.test.ts", Environment: 300, Collect: 200, Tests: 100, Duration: 400}, {File: "y.test.ts", Duration: 900}},
		}),
		timesStep(),
		timesStep(CheckRun{Packages: []PackageTime{{Pkg: "a", Build: 6, Run: 15}}}),
	}

	got := AggregateTimes(steps)

	if got.Steps != 4 {
		t.Fatalf("steps %d", got.Steps)
	}

	checkPackageTimes(t, got.Packages)
	checkTestTimes(t, got.Tests)
	checkFileTimes(t, got.Files)
}

func checkPackageTimes(t *testing.T, pkgs []PackageStat) {
	t.Helper()

	want := []PackageStat{
		{Pkg: "a", Runs: 3, BuildMedian: 4, BuildMax: 6, RunMedian: 15, RunMax: 20},
		{Pkg: "b", Runs: 1, RunMedian: 1, RunMax: 1},
	}

	if !slices.Equal(pkgs, want) {
		t.Fatalf("packages %+v, want %+v", pkgs, want)
	}
}

func checkTestTimes(t *testing.T, tests []TestStat) {
	t.Helper()

	if len(tests) != 2 || tests[0].Test != "T2" || tests[1].Test != "T1" {
		t.Fatalf("test order %+v", tests)
	}

	if t1 := tests[1]; t1.Runs != 2 || t1.Median != 4 || t1.Max != 5 {
		t.Fatalf("T1 %+v", t1)
	}
}

func checkFileTimes(t *testing.T, files []FileStat) {
	t.Helper()

	want := []FileStat{
		{File: "y.test.ts", Runs: 1, DurationMedian: 900, DurationMax: 900},
		{File: "x.test.ts", Runs: 2, EnvMedian: 200, EnvMax: 300, CollectMedian: 200, CollectMax: 200,
			TestsMedian: 200, TestsMax: 300, DurationMedian: 500, DurationMax: 600},
	}

	if !slices.Equal(files, want) {
		t.Fatalf("files %+v, want %+v", files, want)
	}
}

func TestAggregateTimesCountsAKeyOncePerStep(t *testing.T) {
	t.Parallel()

	pkgs := []PackageTime{{Pkg: "a", Run: 1}}
	got := AggregateTimes([]Step{timesStep(
		CheckRun{Packages: pkgs, Tests: []TestTime{{Pkg: "a", Test: "T", Seconds: 2}}},
		CheckRun{Packages: pkgs, Tests: []TestTime{{Pkg: "a", Test: "T", Seconds: 4}}},
	)})

	if len(got.Tests) != 1 || got.Tests[0].Runs != 1 || got.Tests[0].Median != 4 {
		t.Fatalf("tests %+v", got.Tests)
	}

	if empty := AggregateTimes(nil); empty.Steps != 0 || len(empty.Tests) != 0 {
		t.Fatalf("empty %+v", empty)
	}
}

func TestAggregateTimesSkipsCachedTests(t *testing.T) {
	t.Parallel()

	got := AggregateTimes([]Step{
		timesStep(CheckRun{Packages: []PackageTime{{Pkg: "a", Run: 1}}, Tests: []TestTime{{Pkg: "a", Test: "T", Seconds: 2}}}),
		timesStep(
			CheckRun{Tests: []TestTime{{Pkg: "a", Test: "T", Seconds: 40}}},
			CheckRun{Packages: []PackageTime{{Pkg: "a", Run: 1}}},
		),
	})

	want := []TestStat{{Pkg: "a", Test: "T", Runs: 1, Median: 2, Max: 2}}
	if !slices.Equal(got.Tests, want) {
		t.Fatalf("tests %+v, want %+v", got.Tests, want)
	}
}

func TestCheckStepsLimit(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	issue := working(t, s)

	ids := make([]int64, 0, 3)

	for range 3 {
		st, err := s.StartStep(ctx, issue, StepChecks, RolePatrol, Tier{})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResPassed})
		noErr(t, err)

		ids = append(ids, st.ID)
	}

	_, err := s.StartStep(ctx, issue, StepChecks, RolePatrol, Tier{})
	noErr(t, err)

	code, err := s.StartStep(ctx, issue, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)

	quick, err := s.StartStep(ctx, issue, StepChecks, RolePatrol, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, quick.ID, &End{Result: ResPassed, Output: Output{Quick: true}})
	noErr(t, err)

	got, err := s.CheckSteps(ctx, 2)
	noErr(t, err)

	gotIDs := make([]int64, 0, len(got))
	for _, st := range got {
		gotIDs = append(gotIDs, st.ID)
	}

	if want := []int64{ids[2], ids[1]}; !slices.Equal(gotIDs, want) {
		t.Fatalf("steps %v, want %v", gotIDs, want)
	}

	all, err := s.CheckSteps(ctx, 10)
	noErr(t, err)

	if len(all) != 3 {
		t.Fatalf("all %d", len(all))
	}
}

func TestCodeSteps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	var now int64

	s.SetClock(func() time.Time { return time.Unix(now, 0) })

	issue := working(t, s)
	part, perr := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, perr)
	noErr(t, s.SetState(ctx, part, RolePatrol, StateWorking, Waiting{}))

	run := func(item int64, step, role, result string, end int64) int64 {
		now = end - 5
		st, err := s.StartStep(ctx, item, step, role, Tier{})
		noErr(t, err)

		now = end
		_, err = s.EndStep(ctx, st.ID, &End{Result: result})
		noErr(t, err)

		return st.ID
	}

	a := run(issue, StepCode, RoleCoder, ResDone, 1000)
	b := run(issue, StepCode, RoleCoder, ResBlocked, 3000)
	c := run(issue, StepCode, RoleCoder, ResDone, 2000)
	run(issue, StepChecks, RolePatrol, ResPassed, 2500)
	run(part, StepCode, RoleCoder, ResDone, 2600)

	_, err := s.StartStep(ctx, issue, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	for _, tc := range []struct {
		name          string
		after, before int64
		n             int
		want          []int64
	}{
		{"open", 0, 0, 10, []int64{b, c, a}},
		{"limit", 0, 0, 2, []int64{b, c}},
		{"after inclusive", 2000, 0, 10, []int64{b, c}},
		{"before exclusive", 0, 2000, 10, []int64{a}},
		{"none", 5000, 0, 10, []int64{}},
		{"no limit", 0, 0, 0, []int64{}},
	} {
		got, err := s.CodeSteps(ctx, tc.n, tc.after, tc.before)
		noErr(t, err)

		ids := make([]int64, 0, len(got))
		for _, st := range got {
			ids = append(ids, st.ID)
		}

		if !slices.Equal(ids, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, ids, tc.want)
		}
	}
}

func TestAggregateWall(t *testing.T) {
	t.Parallel()

	ui := func(seconds int, scripts ...ScriptRun) CheckRun {
		return CheckRun{Cmd: "ui-check", Seconds: seconds, Scripts: scripts}
	}
	steps := []Step{
		{Item: 1, Started: 100, Ended: 160, Output: Output{Waited: 5, PeakMiB: 1000, Runs: []CheckRun{
			{Cmd: "app-test", Seconds: 30, CPUs: 3, Runs: 2, PeakMiB: 600},
			{Cmd: "app-test", PeakMiB: 800},
			ui(10, ScriptRun{Script: "lint", Seconds: 4, PeakMiB: 900}, ScriptRun{Script: "test", Seconds: 8}),
			ui(0, ScriptRun{Script: "lint", Seconds: 2.5, PeakMiB: 700}),
		}}},
		{Item: 2, Started: 200, Ended: 290, Output: Output{Runs: []CheckRun{
			{Cmd: "app-test", Seconds: 50},
			ui(0, ScriptRun{Script: "lint", Seconds: 10.5}, ScriptRun{Script: "test", Seconds: 2}),
		}}},
		{Item: 3, Started: 300, Ended: 330, Output: Output{PeakMiB: 2000, Runs: []CheckRun{
			{Cmd: "app-test", Seconds: 40, PeakMiB: 400},
		}}},
	}

	lines, med, scripts := AggregateWall(steps)

	want := []WallLine{
		{Item: 1, Ended: 160, Wall: 60, Waited: 5, Cmds: map[string]int{"app-test": 30, "ui-check": 10},
			Shares: map[string]CmdShare{"app-test": {CPUs: 3, Runs: 2}}, Runs: 2, Peak: 1000,
			Peaks: map[string]int{"app-test": 800}, Scripts: map[string]ScriptRun{
				"lint": {Script: "lint", Seconds: 6.5, PeakMiB: 900}, "test": {Script: "test", Seconds: 8},
			}},
		{Item: 2, Ended: 290, Wall: 90, Cmds: map[string]int{"app-test": 50}, Scripts: map[string]ScriptRun{
			"lint": {Script: "lint", Seconds: 10.5}, "test": {Script: "test", Seconds: 2},
		}},
		{Item: 3, Ended: 330, Wall: 30, Cmds: map[string]int{"app-test": 40}, Peak: 2000, Peaks: map[string]int{"app-test": 400}},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines %+v", lines)
	}

	if peaks, run := WallPeaks(lines); run != 1500 || !reflect.DeepEqual(peaks, map[string]int{"app-test": 600}) {
		t.Fatalf("median peaks %v, run %d", peaks, run)
	}

	if !reflect.DeepEqual(med, map[string]float64{"app-test": 40, "ui-check": 10}) {
		t.Fatalf("medians %v", med)
	}

	wantScripts := map[string]ScriptRun{
		"lint": {Script: "lint", Seconds: 8.5, PeakMiB: 900}, "test": {Script: "test", Seconds: 5},
	}
	if !reflect.DeepEqual(scripts, wantScripts) {
		t.Fatalf("script medians %v", scripts)
	}

	lines, med, scripts = AggregateWall(nil)
	if len(lines) != 0 || len(med) != 0 || len(scripts) != 0 {
		t.Fatalf("empty: %v %v %v", lines, med, scripts)
	}
}

func TestAggregateWallKeysMakeByTarget(t *testing.T) {
	t.Parallel()

	steps := []Step{
		timesStep(
			CheckRun{Cmd: "make -C /w/lanes/i1 app-test", Seconds: 30},
			CheckRun{Cmd: `make -C /w/lanes/i1 UI_RELATED="src/a.ts src/b.ts" ui-check`, Seconds: 10},
			CheckRun{Cmd: "npm --prefix /w/lanes/i1 test", Seconds: 7},
		),
		timesStep(
			CheckRun{Cmd: "make -C /w/lanes/i2 app-test", Seconds: 40},
			CheckRun{Cmd: "make -C /w/lanes/i2 app-test", Seconds: 20},
			CheckRun{Cmd: "make -C /w/lanes/i2 ui-check", Seconds: 20},
		),
	}

	lines, med, _ := AggregateWall(steps)

	if got := lines[1].Cmds; !reflect.DeepEqual(got, map[string]int{"app-test": 60, "ui-check": 20}) {
		t.Fatalf("cmds %v", got)
	}

	want := map[string]float64{"app-test": 45, "ui-check": 15, "npm --prefix /w/lanes/i1 test": 7}
	if !reflect.DeepEqual(med, want) {
		t.Fatalf("medians %v", med)
	}
}

func TestStepsOverlapping(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	var now int64

	s.SetClock(func() time.Time { return time.Unix(now, 0) })

	issue := working(t, s)

	run := func(step, role string, start, end int64) {
		now = start
		st, err := s.StartStep(ctx, issue, step, role, Tier{})
		noErr(t, err)

		if end != 0 {
			now = end
			_, err = s.EndStep(ctx, st.ID, &End{Result: resultsOf(step)[0]})
			noErr(t, err)
		}
	}

	run(StepCode, RoleCoder, 100, 200) // ends at the window's start
	run(StepChecks, RolePatrol, 150, 250)
	run(StepCode, RoleCoder, 300, 600)
	run(StepReview, RoleReviewer, 350, 0)
	run(StepShip, RolePatrol, 500, 0) // starts at the window's end

	got, err := s.StepsOverlapping(ctx, 200, 500)
	noErr(t, err)

	want := []OverlapStep{
		{Item: issue, Kind: KindIssue, Step: StepChecks, Role: RolePatrol, Started: 150, Ended: 250},
		{Item: issue, Kind: KindIssue, Step: StepCode, Role: RoleCoder, Started: 300, Ended: 600},
		{Item: issue, Kind: KindIssue, Step: StepReview, Role: RoleReviewer, Started: 350},
	}
	if !slices.Equal(got, want) {
		t.Errorf("steps %+v, want %+v", got, want)
	}

	for at, res := range []string{ResFailed, ResPassed, ResBlocked} {
		now = int64(100 * (at + 1))
		_, merr := s.MainChecked(ctx, "head", "checked", &End{Result: res, Minutes: at})
		noErr(t, merr)
	}

	checks, err := s.MainChecksSince(ctx, 200)
	noErr(t, err)

	if wantMain := []MainCheck{{At: 200, Result: ResPassed, Minutes: 1}, {At: 300, Result: ResBlocked, Minutes: 2}}; !slices.Equal(checks, wantMain) {
		t.Errorf("main checks %+v, want %+v", checks, wantMain)
	}
}

func TestCheckStepsBetween(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	var now int64

	s.SetClock(func() time.Time { return time.Unix(now, 0) })

	issue := working(t, s)
	ends := map[int64]int64{}

	run := func(step, role, result string, end int64) int64 {
		now = end - 5
		st, err := s.StartStep(ctx, issue, step, role, Tier{})
		noErr(t, err)

		now = end
		_, err = s.EndStep(ctx, st.ID, &End{Result: result})
		noErr(t, err)

		ends[st.ID] = end

		return st.ID
	}

	a := run(StepChecks, RolePatrol, ResPassed, 1000)
	b := run(StepChecks, RolePatrol, ResPassed, 2000)
	c := run(StepChecks, RolePatrol, ResPassed, 3000)
	run(StepChecks, RolePatrol, ResFailed, 2500)
	run(StepCode, RoleCoder, ResDone, 2600)

	now = 3500
	quick, err := s.StartStep(ctx, issue, StepChecks, RolePatrol, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, quick.ID, &End{Result: ResPassed, Output: Output{Quick: true}})
	noErr(t, err)

	ids := func(after, before int64, n int, oldest bool) []int64 {
		got, err := s.CheckStepsBetween(ctx, n, after, before, oldest)
		noErr(t, err)

		out := make([]int64, 0, len(got))
		for _, st := range got {
			out = append(out, st.ID)
		}

		return out
	}

	for _, tc := range []struct {
		name          string
		after, before int64
		n             int
		oldest        bool
		want          []int64
	}{
		{"open", 0, 0, 10, false, []int64{c, b, a}},
		{"limit", 0, 0, 2, false, []int64{c, b}},
		{"after inclusive", 2000, 0, 10, false, []int64{c, b}},
		{"before exclusive", 0, 2000, 10, false, []int64{a}},
		{"window", 1000, 3000, 10, false, []int64{b, a}},
		{"none", 5000, 0, 10, false, []int64{}},
		{"oldest", 0, 0, 10, true, []int64{a, b, c}},
		{"oldest after", 1500, 0, 1, true, []int64{b}},
		{"oldest first n", 1000, 0, 2, true, []int64{a, b}},
	} {
		if got := ids(tc.after, tc.before, tc.n, tc.oldest); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestWallPackage(t *testing.T) {
	t.Parallel()

	steps := wallSteps()

	full, times, err := WallPackage(steps, "internal/runner")
	if err != nil || full != "m/internal/runner" || times[1] != nil {
		t.Fatalf("got %q %+v %v", full, times, err)
	}

	if want := (PackageTime{Pkg: "m/internal/runner", Build: 4, Link: 3, Run: 10}); times[0] == nil || *times[0] != want {
		t.Fatalf("times %+v, want %+v", times[0], want)
	}
}

func TestWallPackageSuffixes(t *testing.T) {
	t.Parallel()

	steps := wallSteps()

	if _, times, _ := WallPackage(steps, "runner"); times[0] == nil {
		t.Error("a suffix after a slash does not match")
	}

	if _, times, _ := WallPackage(steps, "nner"); times[0] != nil {
		t.Error("a suffix inside a name matches")
	}

	if full, times, err := WallPackage(steps, "nothing"); err != nil || full != "" || times[0] != nil || times[1] != nil {
		t.Errorf("no match: %q %+v %v", full, times, err)
	}
}

func TestWallPackageAmbiguousSuffix(t *testing.T) {
	t.Parallel()

	steps := append(wallSteps(), timesStep(CheckRun{Packages: []PackageTime{{Pkg: "m/x/internal/runner", Run: 1}}}))

	if _, _, err := WallPackage(steps, "internal/runner"); !errors.Is(err, errAmbiguousPackage) {
		t.Errorf("an ambiguous suffix: %v, want errAmbiguousPackage", err)
	}
}

func wallSteps() []Step {
	return []Step{
		timesStep(CheckRun{Packages: []PackageTime{{Pkg: "m/internal/runner", Build: 2, Link: 0, Run: 10}}},
			CheckRun{Packages: []PackageTime{{Pkg: "m/internal/runner", Build: 4, Link: 3, Run: 8}}}),
		timesStep(CheckRun{Packages: []PackageTime{{Pkg: "m/internal/other", Run: 1}}}),
	}
}

// sampleStore holds seven checks steps, three of them in a sample; last is the newest of those.
func sampleStore(t *testing.T) (s *Store, last int64) {
	t.Helper()

	s = newStore(t)
	ctx := t.Context()

	step := func(role, result string, started, ended int64, waited int) int64 {
		id := file(t, s, "x")
		res, err := s.db.ExecContext(ctx, `INSERT INTO item_step (item, attempt, step, round, role, started, ended, result, output)
			VALUES (?, 0, 'checks', 1, ?, ?, ?, ?, json_object('waited', ?))`, id, role, started, ended, result, waited)
		noErr(t, err)

		sid, _ := res.LastInsertId()

		return sid
	}

	step(RolePatrol, ResPassed, 100, 150, 0)        // wall 50
	step(RolePatrol, ResPassed, 100, 180, 10)       // wall 70
	step(RoleReviewer, ResPassed, 100, 900, 0)      // another role
	step(RolePatrol, ResFailed, 100, 900, 0)        // failed
	step(RolePatrol, "", 100, 0, 0)                 // not ended
	last = step(RolePatrol, ResPassed, 200, 230, 0) // wall 30, newest full id

	quick := step(RolePatrol, ResPassed, 300, 305, 0)
	_, err := s.db.ExecContext(ctx, `UPDATE item_step SET output = json_object('quick', json('true')) WHERE id = ?`, quick)
	noErr(t, err)

	return s, last
}

func TestCheckSample(t *testing.T) {
	t.Parallel()

	s, last := sampleStore(t)
	ctx := t.Context()

	all, err := s.CheckSample(ctx, 20, 0)
	noErr(t, err)

	if len(all.Steps) != 3 || all.Matching != 3 || all.Steps[0].Step != last {
		t.Fatalf("sample %+v", all)
	}

	if all.Steps[0].Wall != 30 || all.Steps[1].Wall != 70 || all.Median != 50 || all.Max != 70 {
		t.Errorf("walls %d %d, median %d max %d, want 30 70, 50 and 70", all.Steps[0].Wall, all.Steps[1].Wall, all.Median, all.Max)
	}

	limit := func(step int64, limit int) {
		_, err = s.db.ExecContext(ctx, `UPDATE item_step SET output = json_set(output, '$.runs', json_array(json_object('limit', ?)))
			WHERE id = ?`, limit, step)
		noErr(t, err)
	}

	for _, newest := range []int{1, 0} {
		limit(last, newest)

		var one CheckSample

		one, err = s.CheckSample(ctx, 20, 0)
		noErr(t, err)

		want := 1
		if newest == 0 {
			want = 3
		}

		if len(one.Steps) != want || one.Matching != want || one.Steps[0].Step != last {
			t.Errorf("newest under limit %d: %+v, want %d steps", newest, one, want)
		}
	}

	limit(all.Steps[1].Step, 1)

	mixed, err := s.CheckSample(ctx, 20, 0)
	noErr(t, err)

	if len(mixed.Steps) != 2 || mixed.Matching != 2 || mixed.Median != 50 || mixed.Max != 50 {
		t.Errorf("unlimited newest over a limited one: %+v", mixed)
	}

	_, err = s.db.ExecContext(ctx, `UPDATE item_step SET output = json_set(output, '$.batch', json_object('tip', 'abc'))
		WHERE id IN (?, ?)`, mixed.Steps[0].Step, mixed.Steps[1].Step)
	noErr(t, err)

	batch, err := s.CheckSample(ctx, 20, 0)
	noErr(t, err)

	if len(batch.Steps) != 1 || batch.Matching != 1 || batch.Steps[0].Step != last {
		t.Errorf("one batch run: %+v", batch)
	}
}

func TestCheckSampleBounds(t *testing.T) {
	t.Parallel()

	s, last := sampleStore(t)
	ctx := t.Context()

	one, err := s.CheckSample(ctx, 1, 0)
	noErr(t, err)

	if len(one.Steps) != 1 || one.Matching != 3 || one.Steps[0].Step != last {
		t.Errorf("limited sample %+v", one)
	}

	late, err := s.CheckSample(ctx, 20, 150)
	noErr(t, err)

	if len(late.Steps) != 1 || late.Steps[0].Step != last || late.Matching != 1 {
		t.Errorf("started-after sample %+v", late)
	}

	even, err := s.CheckSample(ctx, 2, 0)
	noErr(t, err)

	if even.Median != 70 {
		t.Errorf("median of 2 walls (30, 70) = %d, want the upper middle 70", even.Median)
	}

	none, err := s.CheckSample(ctx, 20, 1000)
	noErr(t, err)

	if len(none.Steps) != 0 || none.Median != 0 {
		t.Errorf("empty sample %+v", none)
	}
}

func TestLandedCommitAt(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id, other := file(t, s, "a"), file(t, s, "b")

	_, err := s.db.ExecContext(ctx, `UPDATE item SET sha = ? WHERE id = ?`, "abcdef1234", id)
	noErr(t, err)
	_, err = s.db.ExecContext(ctx, `UPDATE item SET sha = ? WHERE id = ?`, "1111111222", other)
	noErr(t, err)
	_, err = s.db.ExecContext(ctx, `INSERT INTO event (at, kind, item, actor, payload) VALUES (777, ?, ?, 'patrol', json_object('to', ?))`, EventState, id, StateLanded)
	noErr(t, err)

	for _, sha := range []string{"abcdef1", "abcdef1234", "abcdef12345678901234567890"} {
		if at, lerr := s.LandedCommitAt(ctx, sha); lerr != nil || at != 777 {
			t.Errorf("%s: %d, %v", sha, at, lerr)
		}
	}

	for _, sha := range []string{"abcde", "ffffffff", "1111111222", "%%%%%%%", "_______", "abc%ef1"} {
		if _, lerr := s.LandedCommitAt(ctx, sha); lerr == nil {
			t.Errorf("%s: no error", sha)
		}
	}
}

func TestFilesStayOutOfBoardAndMainEvent(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id := working(t, s)
	files := []FileTime{{File: "src/a.test.ts", Duration: 5}, {File: "src/b.test.ts", Duration: 4}}
	out := Output{Runs: []CheckRun{{Cmd: "make ui-check", Result: ResPassed, Files: files}}}

	st, err := s.StartStep(ctx, id, StepChecks, RolePatrol, Tier{})
	noErr(t, err)

	_, err = s.EndStep(ctx, st.ID, &End{Result: ResPassed, Output: out})
	noErr(t, err)

	for range 2 {
		cards, berr := s.Board(ctx, 0)
		noErr(t, berr)

		card := cardOf(t, cards, id)
		if len(card.Steps) == 0 || len(card.Steps[0].Output.Runs) == 0 || card.Steps[0].Output.Runs[0].Files != nil {
			t.Fatalf("the board's steps carry files: %+v", card.Steps)
		}
	}

	checked, err := s.CheckSteps(ctx, 5)
	noErr(t, err)

	if len(checked) != 1 || len(checked[0].Output.Runs[0].Files) != 2 {
		t.Fatalf("CheckSteps %+v, want both files", checked)
	}

	end := &End{Result: ResPassed, Output: out}
	event, err := s.MainChecked(ctx, "head", "checked", end)
	noErr(t, err)

	if event == 0 || len(end.Output.Runs[0].Files) != 2 {
		t.Errorf("the caller's runs lost their files: event %d, %+v", event, end.Output.Runs)
	}

	var payload string

	noErr(t, s.db.QueryRowContext(ctx, `SELECT payload FROM event WHERE seq = ?`, event).Scan(&payload))

	if strings.Contains(payload, "src/a.test.ts") {
		t.Errorf("the event payload holds the files: %s", payload)
	}
}

func TestMainRuns(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	if got, err := s.MainRuns(ctx, 5); err != nil || len(got) != 0 {
		t.Fatalf("empty journal: %v %v", got, err)
	}

	for k, head := range []string{"aaa", "bbb", "ccc"} {
		end := &End{Result: ResPassed, Minutes: k, Output: Output{Runs: []CheckRun{
			{Cmd: "make app-test", Result: ResPassed, Seconds: 7, Started: int64(1000 + k)}, {Cmd: "make app-lint", Result: ResSkipped}}}}
		_, err := s.MainChecked(ctx, head, "checked", end)
		noErr(t, err)
	}

	wantMainRuns(t, s)
}

func wantMainRuns(t *testing.T, s *Store) {
	t.Helper()

	got, err := s.MainRuns(t.Context(), 2)
	noErr(t, err)

	if len(got) != 2 || got[0].Head != "ccc" || got[1].Head != "bbb" || got[0].Minutes != 2 || got[0].Result != ResPassed {
		t.Fatalf("runs %+v, want ccc then bbb", got)
	}

	if r := got[0].Runs; len(r) != 2 || r[0].Started != 1002 || r[0].Seconds != 7 || r[1].Started != 0 {
		t.Errorf("commands %+v", r)
	}
}
