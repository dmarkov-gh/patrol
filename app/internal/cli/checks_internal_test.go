package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/machine"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestFirstStart(t *testing.T) {
	t.Parallel()

	restarts := make([]int64, 0, 15)
	for at := int64(1500); at >= 100; at -= 100 {
		restarts = append(restarts, at)
	}

	for _, tc := range []struct {
		after, want int64
		ok          bool
	}{
		{150, 200, true},
		{300, 300, true},
		{1501, 0, false},
	} {
		if got, ok := firstStart(restarts, tc.after); got != tc.want || ok != tc.ok {
			t.Errorf("after %d: %d %t, want %d %t", tc.after, got, ok, tc.want, tc.ok)
		}
	}
}

func TestChecksWallTriggerFiles(t *testing.T) {
	t.Parallel()

	if err := (&ChecksWall{Triggers: true}).Run(&Ctx{}); !errors.Is(err, errUsage) {
		t.Errorf("--triggers without --pkg: %v", err)
	}

	a := stewardApp(t, "x")
	s, root, ctx := a.Tracker, a.Paths.Root, t.Context()
	gitInit(t, root, "2026-01-01T00:00:00Z")

	commit := func(name string) string {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}

		gitAt(t, root, "2026-01-02T00:00:00Z", "add", name)
		gitAt(t, root, "2026-01-02T00:00:00Z", "commit", "-q", "-m", name)

		sha, err := proc.Git(ctx, root, "rev-parse", "HEAD")
		if err != nil {
			t.Fatal(err)
		}

		return sha
	}
	landed := func(sha string) int64 {
		item, err := s.File(ctx, &tracker.NewItem{Category: "bug", Origin: tracker.OriginUser, Title: "x"})
		if err != nil {
			t.Fatal(err)
		}

		if sha == "" {
			return item
		}

		groom := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}
		if err = s.PutGroom(ctx, item, tracker.RoleLead, groom); err != nil {
			t.Fatal(err)
		}

		if err = s.SetState(ctx, item, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}

		if err = s.SetLanded(ctx, item, sha); err != nil {
			t.Fatal(err)
		}

		return item
	}

	one, two := landed(commit("one.go")), landed(commit("two.go"))
	open, lost := landed(""), landed(strings.Repeat("0", 40))
	batch := func(members ...int64) tracker.Step {
		return tracker.Step{Item: members[0], Output: tracker.Output{Batch: &tracker.BatchRun{Members: members}}}
	}

	got, err := stepFiles(ctx, s, root, []tracker.Step{
		{Item: one, Output: tracker.Output{Changed: []string{"kept.go"}}}, {Item: one}, batch(one, two),
		{Item: open}, batch(one, open), {Item: lost},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []tracker.StepFiles{
		{Files: []string{"kept.go"}, Source: tracker.FilesRecorded},
		{Files: []string{"one.go"}, Source: tracker.FilesLanded},
		{Files: []string{"one.go", "two.go"}, Source: tracker.FilesLanded},
		{}, {}, {},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files %+v, want %+v", got, want)
	}

	for name, text := range map[string]string{
		"go.mod":                "module m\n\ngo 1.24\n",
		"internal/a/a.go":       "package a\n",
		"internal/r/r.go":       "package r\n\nimport _ \"m/internal/a\"\n",
		"internal/r/r_test.go":  "package r_test\n\nimport (\n\t_ \"embed\"\n\n\t_ \"m/internal/r\"\n)\n\n//go:embed x.txt\nvar _ string\n",
		"internal/r/x.txt":      "x\n",
		"internal/unused/u.go":  "package unused\n",
		"internal/a/a_embed.go": "package a\n\nimport _ \"embed\"\n\n//go:embed y.txt\nvar _ string\n",
		"internal/a/y.txt":      "y\n",
		"internal/a/a_test.go":  "package a\n",
	} {
		file := filepath.Join(root, "app", name)
		if err = os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}

		if err = os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// goDeps itself uses the host cache, which a test cannot write.
	out, err := exec.CommandContext(ctx, "go", goListArgs(root, "./internal/r")...).Output()
	if err != nil {
		t.Fatal(err)
	}

	full, deps, err := parseDeps(out, "./internal/r")
	if err != nil {
		t.Fatal(err)
	}

	wantDeps := []tracker.DepPackage{
		{Pkg: "m/internal/a", Dir: "app/internal/a", Embeds: []string{"app/internal/a/y.txt"}},
		{Pkg: "m/internal/r", Dir: "app/internal/r", Embeds: []string{"app/internal/r/x.txt"}},
	}
	if full != "m/internal/r" || !reflect.DeepEqual(deps, wantDeps) {
		t.Errorf("deps of %s: %+v, want %+v", full, deps, wantDeps)
	}
}

func TestChecksLowPower(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	repo := machine.NewRepository(db)
	// Step 1 has an on sample just before it, step 2 an off one, step 3 an unread one alone.
	for at, on := range map[int64]*bool{970: new(true), 2010: new(false), 3010: nil} {
		insertSample(t, repo, &machine.Sample{At: time.Unix(at, 0), LowPower: on})
	}

	steps := []tracker.Step{{Item: 3, Started: 3000, Ended: 3100}, {Item: 2, Started: 2000, Ended: 2100},
		{Item: 1, Started: 1000, Ended: 1100}}

	on, unread, err := lowPowerSteps(t.Context(), repo, steps)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(on, []bool{false, false, true}) || unread != 1 {
		t.Fatalf("low power %v, %d unread", on, unread)
	}

	lines, medians, scripts := tracker.AggregateWall(steps)
	for i := range lines {
		lines[i].LowPower = on[i]
	}

	var wall, times strings.Builder

	printWall(&wall, lines, medians, scripts, nil, 0, false, "")
	printLowPowerUnread(&wall, unread, len(steps))
	printLowPowerTimes(&times, steps, on, unread)

	for line := range strings.SplitSeq(wall.String(), "\n") {
		if strings.HasPrefix(line, "  #") && strings.HasSuffix(line, " low-power") != strings.HasPrefix(line, "  #1 ") {
			t.Errorf("wall line marked wrong: %q", line)
		}
	}

	for name, got := range map[string]string{"wall": wall.String(), "times": times.String()} {
		if !strings.Contains(got, " 1 of 3 ") {
			t.Errorf("%s does not count the unread step: %s", name, got)
		}
	}

	if !strings.Contains(times.String(), ": #1\n") {
		t.Errorf("times: %s", times.String())
	}
}

func TestChecksTimesSteps(t *testing.T) {
	t.Parallel()

	s := stewardApp(t, "x").Tracker
	ctx := t.Context()

	item, err := s.File(ctx, &tracker.NewItem{Category: "bug", Origin: tracker.OriginUser, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	groom := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}
	if err := s.PutGroom(ctx, item, tracker.RoleLead, groom); err != nil {
		t.Fatal(err)
	}

	if err := s.SetState(ctx, item, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	run := func(result string) int64 {
		st, err := s.StartStep(ctx, item, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
		if err != nil {
			t.Fatal(err)
		}

		if _, err = s.EndStep(ctx, st.ID, &tracker.End{Result: result}); err != nil {
			t.Fatal(err)
		}

		return st.ID
	}

	a := run(tracker.ResPassed)
	failed := run(tracker.ResFailed)
	b := run(tracker.ResPassed)

	for _, tc := range []struct {
		name  string
		cmd   ChecksTimes
		after int64
		want  []int64
	}{
		{"no flags", ChecksTimes{Last: 10}, 0, []int64{b, failed, a}},
		{"after", ChecksTimes{Last: 10}, 1, []int64{b, a}},
		{"after, first one", ChecksTimes{Last: 1, Oldest: true}, 1, []int64{a}},
		{"oldest", ChecksTimes{Last: 10, Oldest: true}, 0, []int64{a, b}},
	} {
		steps, err := tc.cmd.steps(ctx, s, tc.after)
		if err != nil {
			t.Fatal(err)
		}

		got := make([]int64, 0, len(steps))
		for i := range steps {
			got = append(got, steps[i].ID)
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
