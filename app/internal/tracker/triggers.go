package tracker

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"
)

type (
	// DepPackage is a Go package a package's tests depend on; Dir and Embeds are repo-relative.
	DepPackage struct {
		Pkg, Dir string
		Embeds   []string
	}

	// StepFiles are the files a checks step checked; an empty Source means they are unknown.
	StepFiles struct {
		Files  []string
		Source string
	}

	// TriggerLine is one step's changed Go package dirs under app/, whether the queried package reran, whether its own
	// files changed and the deps the change touched.
	TriggerLine struct {
		Changed    []string
		Source     string
		Reran, Own bool
		Triggers   []string
	}

	// TriggerRank is how many rerun steps a dep triggered.
	TriggerRank struct {
		Pkg   string
		Count int
	}

	// TriggerReport is the lines aligned with the steps, the ranking and the counts, a batch run counted once.
	TriggerReport struct {
		Lines                                   []TriggerLine
		Ranks                                   []TriggerRank
		Steps, Reran, Own, Unexplained, Unknown int
	}
)

const (
	// FilesRecorded marks files the step recorded itself.
	FilesRecorded = "recorded"
	// FilesLanded marks files of the commit the step's item landed as.
	FilesLanded = "landed"

	appDir = "app/"
	goExt  = ".go"
)

// RankTriggers maps each step's files, aligned with steps, to the deps of pkg, a full import path that is itself among
// deps, and ranks the deps by the steps that reran pkg.
func RankTriggers(steps []Step, pkg string, files []StepFiles, deps []DepPackage) (TriggerReport, error) {
	out := TriggerReport{Lines: make([]TriggerLine, len(steps))}

	_, times, err := WallPackage(steps, pkg)
	if err != nil {
		return out, err
	}

	counts := map[string]int{}
	batches := map[string]bool{}

	for i := range steps {
		l := triggerLine(pkg, files[i], deps)
		l.Reran = times[i] != nil
		out.Lines[i] = l

		if b := steps[i].Output.Batch; b != nil {
			if batches[b.Tip] {
				continue
			}

			batches[b.Tip] = true
		}

		out.Steps++

		if l.Source == "" {
			out.Unknown++
		}

		if !l.Reran {
			continue
		}

		out.Reran++

		if l.Source == "" {
			continue
		}

		if l.Own {
			out.Own++
		} else if len(l.Triggers) == 0 {
			out.Unexplained++
		}

		for _, p := range l.Triggers {
			counts[p]++
		}
	}

	for _, p := range slices.Sorted(maps.Keys(counts)) {
		out.Ranks = append(out.Ranks, TriggerRank{Pkg: p, Count: counts[p]})
	}

	slices.SortStableFunc(out.Ranks, func(a, b TriggerRank) int { return cmp.Compare(b.Count, a.Count) })

	return out, nil
}

func triggerLine(pkg string, files StepFiles, deps []DepPackage) TriggerLine {
	l := TriggerLine{Source: files.Source}
	changed := map[string]bool{}
	triggers := map[string]bool{}

	for _, f := range files.Files {
		dir := path.Dir(f)

		if rel, ok := strings.CutPrefix(f, appDir); ok && path.Ext(f) == goExt {
			changed[path.Dir(rel)] = true
		}

		for _, d := range deps {
			embedded := slices.Contains(d.Embeds, f)

			switch {
			case d.Pkg == pkg:
				l.Own = l.Own || embedded || dir == d.Dir || strings.HasPrefix(f, d.Dir+"/testdata/")
			case embedded || dir == d.Dir && path.Ext(f) == goExt && !strings.HasSuffix(f, "_test.go"):
				triggers[d.Pkg] = true
			}
		}
	}

	l.Changed = slices.Sorted(maps.Keys(changed))
	l.Triggers = slices.Sorted(maps.Keys(triggers))

	return l
}
