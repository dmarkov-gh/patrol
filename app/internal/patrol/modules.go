package patrol

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"

	"patrol/internal/dispatch"
	"patrol/internal/features"
)

// Registry is the modules a feature outside the core declares, with no runs bound.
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

// modules is the registry of the used modules with this patrol's runs bound to the jobs and classes they declare.
func (p *Patrol) modules() *features.Registry {
	p.modOnce.Do(func() {
		reg, err := Registry(p.manifest, p.outer...)
		if err == nil {
			jobs, cmds, reclaims := p.jobRuns(), p.commandRuns(), p.reclaimRuns()
			maps.DeleteFunc(jobs, func(id string, _ func(context.Context) error) bool {
				_, ok := reg.Job(id)

				return !ok
			})
			maps.DeleteFunc(cmds, func(name string, _ func(context.Context, string) (bool, error)) bool {
				_, ok := reg.Command(name)

				return !ok
			})
			maps.DeleteFunc(reclaims, func(name string, _ features.Reclaim) bool {
				_, ok := reg.Class(name)

				return !ok
			})

			reg, err = reg.Bind(jobs, cmds, reclaims)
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

// commandRuns are the run of every command the core binds, by name.
func (p *Patrol) commandRuns() map[string]func(context.Context, string) (bool, error) {
	return map[string]func(context.Context, string) (bool, error){
		dispatch.CmdAwakeMode: p.setAwakeMode,
	}
}
