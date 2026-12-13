package area

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"patrol/internal/agents"
)

// With is a with the area keys of the agents rows applied; a row setting one for an agent without an agent, an unknown
// job, and a job interval or timeout not above 0 are refused.
func (a Areas) With(rows map[string]agents.Settings) (Areas, error) {
	out := slices.Clone(a)

	for _, name := range slices.Sorted(maps.Keys(rows)) {
		v := rows[name]
		if !v.SetsArea() {
			continue
		}

		i := slices.IndexFunc(out, func(x Area) bool { return x.Agent == name })
		if i < 0 {
			return nil, fmt.Errorf("%w: team.agents.%s: no such area; areas: %s", ErrAreas, name, strings.Join(a.Agents(), ", "))
		}

		x := &out[i]

		if v.Deep != nil {
			if *v.Deep < 0 {
				return nil, fmt.Errorf("%w: agents.%s.deep: %s is negative", ErrAreas, name, *v.Deep)
			}

			x.Deep = *v.Deep
		}

		if err := x.withJobs(v.Jobs); err != nil {
			return nil, err
		}

		if v.Subscriptions != nil {
			x.NoSubscriptions = !*v.Subscriptions
		}
	}

	return out, nil
}

func (x *Area) withJobs(o map[string]agents.JobOverride) error {
	x.Jobs = slices.Clone(x.Jobs)

	for _, job := range slices.Sorted(maps.Keys(o)) {
		i := slices.IndexFunc(x.Jobs, func(j AgentJob) bool { return j.Name == job })
		if i < 0 {
			return fmt.Errorf("%w: team.agents.%s.jobs.%s: no such job", ErrAreas, x.Agent, job)
		}

		v, j := o[job], &x.Jobs[i]

		if v.Every != nil {
			if *v.Every <= 0 {
				return fmt.Errorf("%w: team.agents.%s.jobs.%s.every: only an interval above 0 is taken", ErrAreas, x.Agent, job)
			}

			j.Every = *v.Every
		}

		if v.Timeout != nil {
			if *v.Timeout <= 0 {
				return fmt.Errorf("%w: team.agents.%s.jobs.%s.timeout: only a timeout above 0 is taken", ErrAreas, x.Agent, job)
			}

			j.Timeout = *v.Timeout
		}
	}

	return nil
}
