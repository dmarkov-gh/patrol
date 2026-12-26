package patrol

import (
	"context"

	"patrol/internal/supervise"
)

// CheckNames runs the names check of mode on arg.
func (p *Patrol) CheckNames(ctx context.Context, mode, arg string) error {
	return p.namesRun(ctx, mode, arg)
}

// GoCut runs fn in a guarded goroutine a reload cuts.
func (p *Patrol) GoCut(ctx context.Context, name string, fn func()) {
	p.goGuarded(ctx, &p.sup, name, supervise.Cut, fn)
}

// ReadFailed keeps a board read's error under key for the alerts; nil clears it.
func (p *Patrol) ReadFailed(key string, err error) { p.sectionErr(key, err) }
