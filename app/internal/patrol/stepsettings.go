package patrol

import (
	"patrol/internal/roles"
	"patrol/internal/session"
)

// stepSettings is the settings of a step of role on item: a part's worker settings path when worker.
func (p *Patrol) stepSettings(worker bool) func(role string, item int64) (string, error) {
	return func(role string, item int64) (string, error) {
		r, err := p.sessions.Resolve(&session.LaunchSpec{Role: role, Kind: roles.Step, Item: item, Worker: worker})

		return r.Settings, err
	}
}

func (s runnerSteps) Settings(role string, item int64) (string, error) {
	return s.p.stepSettings(false)(role, item)
}

type partWorker struct{ p *Patrol }

func (w partWorker) Worker(role string) (string, error) { return w.p.stepSettings(true)(role, 0) }
