package patrol

import (
	"cmp"
	"context"
	"math"
	"slices"

	"patrol/internal/features"
)

// Registry is the modules a feature outside the core declares, their runs unchecked.
func Registry(man *features.Manifest, outer ...features.Module) (*features.Registry, error) {
	return features.NewRegistry(man, slices.Clone(outer), jobOrder(outer))
}

// jobSpecsOf are the specs of every job of the outer modules in start order.
func jobSpecsOf(man *features.Manifest, outer []features.Module) []features.JobSpec {
	reg, err := Registry(man, outer...)
	if err != nil {
		panic("modules: " + err.Error()) // a build defect every test hits
	}

	jobs := reg.Jobs()
	specs := make([]features.JobSpec, len(jobs))

	for i := range jobs {
		specs[i] = jobs[i].JobSpec
	}

	return specs
}

// modules is the registry of the used modules, each with its own runs.
func (p *Patrol) modules() *features.Registry {
	p.modOnce.Do(func() {
		reg, err := Registry(p.manifest, p.outer...)
		if err == nil {
			err = reg.CheckRuns()
		}

		if err != nil {
			panic("modules: " + err.Error()) // a build defect every test hits
		}

		p.mods = reg
	})

	return p.mods
}

// jobOrder is the start order of the outer modules' jobs: by Rank, the unranked after the ranked ones, the loops last.
func jobOrder(outer []features.Module) []string {
	var specs []features.JobSpec

	for i := range outer {
		for j := range outer[i].Jobs {
			specs = append(specs, outer[i].Jobs[j].JobSpec)
		}
	}

	slices.SortStableFunc(specs, func(a, b features.JobSpec) int {
		if la, lb := a.Class == features.JobClassLoop, b.Class == features.JobClassLoop; la != lb {
			if la {
				return 1
			}

			return -1
		}

		return cmp.Compare(rankKey(&a), rankKey(&b))
	})

	order := make([]string, len(specs))
	for i := range specs {
		order[i] = specs[i].ID
	}

	return order
}

// rankKey is the job's Rank, the unranked after every rank.
func rankKey(s *features.JobSpec) int {
	if s.Rank == 0 {
		return math.MaxInt
	}

	return s.Rank
}

// startModules runs the modules' Start hooks.
func (p *Patrol) startModules(ctx context.Context) {
	for i := range p.outer {
		if p.outer[i].Start != nil {
			p.outer[i].Start(ctx)
		}
	}
}

// switchModules runs the modules' Switched hooks and reports each error to fail.
func (p *Patrol) switchModules(ctx context.Context, fail func(module string, err error)) {
	for i := range p.outer {
		if p.outer[i].Switched == nil {
			continue
		}

		if err := p.outer[i].Switched(ctx); err != nil {
			fail(p.outer[i].Name, err)
		}
	}
}

// dropModules runs the modules' Drop hooks; resume takes their holds back.
func (p *Patrol) dropModules() (resume func()) {
	resumes := []func(){}

	for i := range p.outer {
		if p.outer[i].Drop != nil {
			resumes = append(resumes, p.outer[i].Drop())
		}
	}

	return func() {
		for _, r := range resumes {
			r()
		}
	}
}
