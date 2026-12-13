package engine

import (
	"cmp"
	"time"
)

// Tunables are the values of the config's tasks, issues, sessions and repositories sections the runner reads; a zero field
// takes the default the runner's wiring hands in.
type Tunables struct {
	ShipTimeout         time.Duration // a ship or post
	PreviewBuildTimeout time.Duration
	IdleAfter           time.Duration
	LandRetryFirst      time.Duration
	LandRetryMax        time.Duration
	LocalGitTimeout     time.Duration
	LimitGrace          time.Duration
	FullOutputBytes     int
	LocalPatchCap       int
}

// WithDefaults is t with every zero field set to d's.
func (t *Tunables) WithDefaults(d *Tunables) Tunables {
	return Tunables{
		ShipTimeout: cmp.Or(t.ShipTimeout, d.ShipTimeout), PreviewBuildTimeout: cmp.Or(t.PreviewBuildTimeout, d.PreviewBuildTimeout),
		IdleAfter: cmp.Or(t.IdleAfter, d.IdleAfter), LandRetryFirst: cmp.Or(t.LandRetryFirst, d.LandRetryFirst),
		LandRetryMax: cmp.Or(t.LandRetryMax, d.LandRetryMax), LocalGitTimeout: cmp.Or(t.LocalGitTimeout, d.LocalGitTimeout),
		LimitGrace: cmp.Or(t.LimitGrace, d.LimitGrace), FullOutputBytes: cmp.Or(t.FullOutputBytes, d.FullOutputBytes),
		LocalPatchCap: cmp.Or(t.LocalPatchCap, d.LocalPatchCap),
	}
}
