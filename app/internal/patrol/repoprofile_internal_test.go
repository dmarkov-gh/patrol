package patrol

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// reposPatrol is a patrol with a tracker and sessions routing by the folders.
func reposPatrol(t *testing.T, folders ...session.Folder) *Patrol {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{
		Root: filepath.Join(dir, "root"), Local: filepath.Join(dir, "root", "local"), Repos: filepath.Join(dir, "repos"),
		DB: filepath.Join(dir, "patrol.db"),
	}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	profiles := &session.Profiles{}
	if err = profiles.SetFolders(folders); err != nil {
		t.Fatal(err)
	}

	return &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, paths: pp, tracker: tracker.New(db), sessions: session.NewWith(pp, db, rolestest.Must(), session.NewModels().WithRoles(rolestest.Must()), profiles)}
}

func TestAnalysisProfile(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	p := reposPatrol(t,
		session.Folder{Path: "../repos/grp/mine", Name: "personal", Profile: session.RoutePatrol},
		session.Folder{Path: "../repos/grp/mine/work", Name: "nested", Profile: session.RouteWork},
	)

	profile := func(origin, ref string) string {
		t.Helper()

		id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryKnowledge, Origin: origin, Title: "t", PlanRef: ref})
		if err != nil {
			t.Fatal(err)
		}

		i, err := p.tracker.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}

		return p.analysisProfile(ctx, &i)
	}

	for ref, want := range map[string]string{
		repocfg.RefBootstrap: session.RouteWork, "repos:new grp/new": session.RouteWork, "repos:new grp/job": session.RouteWork,
		"repos:analyze grp/job 1": session.RouteWork, "repos:new grp/mine": session.RoutePatrol,
		"repos:analyze grp/mine 2": session.RoutePatrol, "repos:new grp/mine/work": session.RouteWork, "repos:new grp/minefield": session.RouteWork,
		"repos:gone grp/old": "", "other ref": "", "": "",
	} {
		if got := profile(tracker.OriginSteward, ref); got != want {
			t.Errorf("ref %q: profile %q, want %q", ref, got, want)
		}
	}

	if got := profile(tracker.OriginUser, repocfg.RefBootstrap); got != "" {
		t.Errorf("a user's issue: profile %q", got)
	}
}

func TestJobHeldGated(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.feat = map[string]featureState{"repositories": {Holder: "x"}, "docker": {Holder: "x"}}

	repos, _ := specOf(dispatch.JobRepoFacts)
	power, _ := specOf(dispatch.JobPower)

	if !p.jobHeld(&repos, false) {
		t.Error("the repos job runs while its feature is not live")
	}

	if p.jobHeld(&repos, true) {
		t.Error("a forced repos run is held")
	}

	if p.jobHeld(&power, false) {
		t.Error("the power job, which is not gated, is held")
	}

	p.feat["repositories"] = featureState{Live: true, Ready: true}

	if p.jobHeld(&repos, false) {
		t.Error("the repos job is held while its feature is live")
	}
}

func TestRepositoriesOffClearsFacts(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	usedRegistry(t, p)
	p.board.Update(func(b *dashboard.Board) { b.RepoFacts = []web.RepoFact{{Repo: "patrol"}} })

	var ran atomic.Int64

	noErr(t, p.sched.Add(dispatch.JobRepoFacts, func() time.Duration { return time.Hour }, func(context.Context) error {
		ran.Add(1)

		return nil
	}))

	live := map[string]featureState{"repositories": {Live: true, Ready: true}}
	down := map[string]featureState{"repositories": {Holder: "patrol"}}
	ctx := t.Context()

	noErr(t, p.sayTransitions(ctx, live, live))

	facts := func() (n int) {
		p.board.View(func(b *dashboard.Board) { n = len(b.RepoFacts) })

		return n
	}

	if facts() != 1 {
		t.Fatalf("facts cleared without a transition")
	}

	noErr(t, p.sayTransitions(ctx, live, down))

	if facts() != 0 {
		t.Errorf("%d facts while the feature is not live", facts())
	}

	p.pauseMu.Lock()
	p.feat = down
	p.pauseMu.Unlock()

	spec, _ := specOf(dispatch.JobRepoFacts)
	if !p.jobHeld(&spec, false) {
		t.Fatal("the repos job runs while its feature is not live")
	}

	noErr(t, p.sayTransitions(ctx, down, live))
	testkit.Eventually(t, "the repos job runs when its feature comes back", func() bool { return ran.Load() >= 1 })

	var items atomic.Int64

	noErr(t, p.sched.Add(dispatch.JobItemSteps, func() time.Duration { return time.Hour }, func(context.Context) error {
		items.Add(1)

		return nil
	}))

	mac := p.manifest.OwnerOfJob(dispatch.JobMachine)
	noErr(t, p.sayTransitions(ctx, map[string]featureState{mac: {Live: true}}, map[string]featureState{mac: {Live: true, Ready: true}}))
	testkit.Eventually(t, "the items job runs when the Mac is ready again", func() bool { return items.Load() >= 1 })
	noErr(t, p.sched.Stop(ctx))

	if ran.Load() != 1 {
		t.Errorf("the job ran %d times when its feature came back, want 1", ran.Load())
	}
}
