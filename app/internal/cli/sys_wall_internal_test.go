package cli

import (
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestPrintWallScripts(t *testing.T) {
	t.Parallel()

	lines := []tracker.WallLine{
		{Item: 1, Wall: 60, Cmds: map[string]int{"ui-check": 50}, Scripts: map[string]tracker.ScriptRun{
			"test":      {Script: "test", Seconds: 40.25, PeakMiB: 1500},
			"format":    {Script: "format", Seconds: 5},
			"lint":      {Script: "lint", Seconds: 30, PeakMiB: 900},
			"typecheck": {Script: "typecheck", Seconds: 12.5, PeakMiB: 800},
		}},
		{Item: 2, Wall: 30, Cmds: map[string]int{"app-test": 20}},
		{Item: 3, Wall: 40, Cmds: map[string]int{"app-test": 25}, Runs: 2, Shares: map[string]tracker.CmdShare{"app-test": {CPUs: 3, Runs: 2}}},
	}
	scripts := map[string]tracker.ScriptRun{
		"typecheck": {Seconds: 12.5, PeakMiB: 800}, "lint": {Seconds: 30, PeakMiB: 900},
		"format": {Seconds: 5}, "test": {Seconds: 40.25, PeakMiB: 1500},
	}

	var b strings.Builder

	printWall(&b, lines, map[string]float64{"app-test": 20, "ui-check": 50}, scripts, nil, 0, false, "")

	got := b.String()
	for _, want := range []string{
		" wall=60 waited=0 ui-check=50 typecheck=12.5/800MiB lint=30.0/900MiB format=5.0/unknown test=40.2/1500MiB\n",
		" wall=30 waited=0 app-test=20\n",
		" wall=40 waited=0 runs=2 app-test=25/3c\n",
		"  ui-check 50.0\n  typecheck 12.5 peak 800MiB\n  lint 30.0 peak 900MiB\n  format 5.0 peak unknown\n  test 40.2 peak 1500MiB\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

func TestPrintWallPackage(t *testing.T) {
	t.Parallel()

	lines := []tracker.WallLine{
		{Item: 1, Wall: 60, Pkg: &tracker.PackageTime{Pkg: "m/internal/runner", Build: 2.25, Link: 0, Run: 10}},
		{Item: 2, Wall: 30},
	}

	var b strings.Builder

	printWall(&b, lines, nil, nil, nil, 0, false, "m/internal/runner")

	out := b.String()
	for _, want := range []string{"package m/internal/runner:", "wall=60 waited=0 build=2.2 link=unknown run=10.0", "#2", "wall=30 waited=0 pkg=no-data"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
