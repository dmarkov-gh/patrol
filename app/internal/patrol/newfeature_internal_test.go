package patrol

import (
	"maps"
	"slices"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/web"
)

func TestNewFeatureWaitsOverReload(t *testing.T) {
	t.Parallel()

	fs := map[string]Feature{"os": {}, featureGitlab: {}, "jira": {}, "mine": {Needs: []string{featureGitlab}}}
	isNew := func(p *Patrol) (out []string) {
		p.board.View(func(b *dashboard.Board) {
			for _, r := range b.Features {
				if r.New {
					out = append(out, r.Name+" by "+r.OffBy)
				}
			}
		})

		slices.Sort(out)

		return out
	}

	p, _, _ := gitlabPatrol(t)
	ctx, db := t.Context(), p.db

	_, err := db.ExecContext(ctx, `INSERT INTO feature_known (feature, at) VALUES ('os', 1)`)
	noErr(t, err)

	want := []string{"gitlab by gitlab", "jira by jira", "mine by gitlab"}
	start := func(p *Patrol) {
		p.db, p.cfg.Features = db, maps.Clone(fs)
		noErr(t, p.syncKnown(ctx))
		p.startChecks(ctx)

		if got := isNew(p); !slices.Equal(got, want) {
			t.Fatalf("new %q, want %q", got, want)
		}

		holdGitlab(t, p)
	}

	start(p)

	next, _, ran := gitlabPatrol(t)
	start(next)

	if why := next.blocked("mine"); why != features.OffWhy(featureGitlab, true) || next.holder(featureGitlab) != why {
		t.Errorf("why off: %q and %q, want new", why, next.holder(featureGitlab))
	}

	for id, n := range ran {
		if n.Load() != 0 {
			t.Errorf("%s ran while its feature waits", id)
		}
	}

	noErr(t, next.Switch(ctx, "on "+featureGitlab))
	waitGitlabRan(t, ran)

	noErr(t, next.Switch(ctx, "off jira"))

	if got := isNew(next); len(got) != 0 || !next.switched("jira") || next.switched("mine") {
		t.Errorf("new %q, jira off %v, mine off %v; want jira off by the user alone", got, next.switched("jira"), next.switched("mine"))
	}

	next.board.View(func(b *dashboard.Board) {
		if i := slices.IndexFunc(b.Features, func(r web.FeatureRow) bool { return r.Name == "jira" }); i < 0 ||
			b.Features[i].OffWhy() != features.OffWhy("jira", false) {
			t.Errorf("jira is not turned off by the user: %+v", b.Features)
		}
	})
}
