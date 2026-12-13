package patrol

import (
	"context"
	"path/filepath"
	"strings"

	"patrol/internal/repocfg"
	"patrol/internal/tracker"
)

func (p *Patrol) entriesPath() string { return filepath.Join(p.paths.Local, repocfg.EntriesFile) }

// analysisProfile is the profile of the folders entry for the repo of a bootstrap, new-repo or re-analysis issue, the
// Repos folder for a bootstrap; "" leaves the routing to the default.
func (p *Patrol) analysisProfile(ctx context.Context, i *tracker.Item) string {
	if i.Origin != tracker.OriginSteward || p.tracker == nil || p.sessions == nil || p.paths == nil {
		return ""
	}

	filed, err := p.tracker.Filed(ctx, i.ID)
	if err != nil {
		return ""
	}

	return p.refProfile(strings.Fields(filed.Ref))
}

func (p *Patrol) refProfile(f []string) string {
	switch {
	case len(f) == 0:
		return ""
	case f[0] == repocfg.RefBootstrap:
		return p.sessions.FolderProfile(p.paths.Repos)
	case (f[0] == repocfg.RefNew || f[0] == repocfg.RefAnalyze) && len(f) > 1:
		return p.sessions.FolderProfile(filepath.Join(p.paths.Repos, f[1]))
	}

	return ""
}
