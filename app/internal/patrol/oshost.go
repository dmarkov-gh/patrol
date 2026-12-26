package patrol

import "context"

// Switched says the user turned the feature off.
func (p *Patrol) Switched(feature string) bool { return p.switched(feature) }

// DropRunnerAwake ends the runner's hold on the Mac until resume, nil without a runner.
func (p *Patrol) DropRunnerAwake() (resume func()) {
	if p.runner == nil {
		return nil
	}

	return p.runner.DropAwake()
}

// SetLowPower releases the sessions' run holds while on.
func (p *Patrol) SetLowPower(ctx context.Context, on bool) error {
	if p.sessions == nil {
		return nil
	}

	return p.sessions.SetLowPower(ctx, on)
}
