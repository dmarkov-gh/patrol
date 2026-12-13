package tracker

import (
	"reflect"
	"slices"
	"testing"
)

const triggerTarget = "m/internal/runner"

func triggerDeps() []DepPackage {
	return []DepPackage{
		{Pkg: triggerTarget, Dir: "app/internal/runner", Embeds: []string{"app/assets/own.txt"}},
		{Pkg: "m/internal/a", Dir: "app/internal/a", Embeds: []string{"app/internal/a/sql/x.sql"}},
		{Pkg: "m/internal/b", Dir: "app/internal/b"},
	}
}

func TestTriggerMapping(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, file string
		own        bool
		triggers   []string
	}{
		{"go file", "app/internal/a/a.go", false, []string{"m/internal/a"}},
		{"deleted go file", "app/internal/b/gone.go", false, []string{"m/internal/b"}},
		{"embed", "app/internal/a/sql/x.sql", false, []string{"m/internal/a"}},
		{"dep's test", "app/internal/a/a_test.go", false, nil},
		{"outside deps", "app/internal/c/c.go", false, nil},
		{"subdir of a dep", "app/internal/b/sub/s.go", false, nil},
		{"own test", "app/internal/runner/r_test.go", true, nil},
		{"own testdata", "app/internal/runner/testdata/p/x.md", true, nil},
		{"own embed", "app/assets/own.txt", true, nil},
	} {
		got := triggerLine(triggerTarget, StepFiles{Files: []string{tc.file}, Source: FilesRecorded}, triggerDeps())
		if got.Own != tc.own || !slices.Equal(got.Triggers, tc.triggers) {
			t.Errorf("%s: own %t triggers %q, want %t %q", tc.name, got.Own, got.Triggers, tc.own, tc.triggers)
		}
	}
}

func TestRankTriggers(t *testing.T) {
	t.Parallel()

	step := func(reran bool, tip string) Step {
		var s Step
		if reran {
			s.Output.Runs = []CheckRun{{Packages: []PackageTime{{Pkg: triggerTarget, Run: 1}}}}
		}

		if tip != "" {
			s.Output.Batch = &BatchRun{Tip: tip}
		}

		return s
	}
	files := func(f ...string) StepFiles { return StepFiles{Files: f, Source: FilesRecorded} }

	const a, b = "app/internal/a/a.go", "app/internal/b/b.go"

	steps := []Step{step(true, ""), step(true, "t"), step(true, "t"), step(false, ""), step(true, ""), step(true, ""),
		step(true, "")}

	got, err := RankTriggers(steps, triggerTarget, []StepFiles{
		files(b, "app/internal/b/other.go"), files(a, b), files(a, b), files(a), {}, files("docs/x.md"),
		files("app/internal/runner/r.go"),
	}, triggerDeps())
	if err != nil {
		t.Fatal(err)
	}

	ranks := []TriggerRank{{Pkg: "m/internal/b", Count: 2}, {Pkg: "m/internal/a", Count: 1}}
	if !reflect.DeepEqual(got.Ranks, ranks) {
		t.Errorf("ranks %+v, want %+v", got.Ranks, ranks)
	}

	if got.Steps != 6 || got.Reran != 5 || got.Own != 1 || got.Unexplained != 1 || got.Unknown != 1 {
		t.Errorf("counts %+v", got)
	}

	if len(got.Lines) != len(steps) || got.Lines[3].Reran || !slices.Equal(got.Lines[1].Changed, []string{"internal/a", "internal/b"}) {
		t.Errorf("lines %+v", got.Lines)
	}
}
