package rollouts_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	feature "patrol/features/rollouts"
	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/kube/kubetest"
	"patrol/internal/paths"
	"patrol/internal/release"
	"patrol/internal/roles/rolestest"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/sdk"
	"patrol/sdk/page"
	sdkrollouts "patrol/sdk/rollouts"
)

// fakeReleaseHost has only what these paths of the releaser call.
type fakeReleaseHost struct{ release.Host }

func (fakeReleaseHost) Sayf(string, ...any) {}

func (fakeReleaseHost) OpenRollouts(context.Context) ([]release.RolloutWait, error) { return nil, nil }

func (fakeReleaseHost) Go(context.Context, string, func()) {}

type fakeHost struct {
	board    *page.Keeper
	releaser *release.Releaser
	cards    *card.Cards
	live     bool
	ran      []string
	every    map[string]time.Duration
	paced    []string
}

func (h *fakeHost) Board() *page.Keeper { return h.board }

func (h *fakeHost) Live(string) bool { return h.live }

func (h *fakeHost) RunNow(ids ...string) { h.ran = append(h.ran, ids...) }

func (h *fakeHost) Releaser() *sdkrollouts.Releaser { return h.releaser }

func (h *fakeHost) LoadCards(ctx context.Context) ([]sdkrollouts.Card, error) {
	return h.cards.Load(ctx)
}

func (h *fakeHost) RolloutChat(*sdkrollouts.Rollout) bool { return false }

func (h *fakeHost) SetEvery(job string, d time.Duration) { h.every[job] = d }

func (h *fakeHost) PaceDeploys(_ context.Context, job string) { h.paced = append(h.paced, job) }

func (h *fakeHost) SetRolloutPublisher(func(context.Context) error) {}

// runOf is the run the module binds to job.
func runOf(t *testing.T, r *feature.Rollouts, job string) func(context.Context) error {
	t.Helper()

	jobs := r.Module().Jobs
	for i := range jobs {
		if jobs[i].ID == job && jobs[i].Run != nil {
			return jobs[i].Run
		}
	}

	t.Fatalf("no run of %s", job)

	return nil
}

func module(t *testing.T) (*feature.Rollouts, *fakeHost, *rollouts.Repository) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"),
		DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	repo := rollouts.NewRepository(db)
	cards := card.New(&card.Config{}, pp, db)
	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	cfg := &release.Config{RolloutParallel: 1, RolloutPace: release.Pace{Every: time.Minute, Quiet: time.Hour}}
	h := &fakeHost{board: dashboard.NewKeeper("", nil, nil), cards: cards, every: map[string]time.Duration{},
		releaser: release.New(cfg, fakeReleaseHost{}, kubetest.Default(nil), pp, cards,
			tasks.New(pp, db, sessions, nil, cards), sessions, nil, nil, repo)}

	return feature.New(h, feature.Config{Rollouts: repo}), h, repo
}

func TestRolloutChecksWaitForTasks(t *testing.T) {
	t.Parallel()

	r, h, repo := module(t)
	ctx := t.Context()
	at := time.Now().Add(-time.Minute)

	id, err := repo.Open(ctx, &rollouts.Deploy{Repo: "x/pictures", Service: "pictures", Env: "stage", Ref: "v1", SHA: "abc"}, nil, at)
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []func() error{
		func() error { return repo.Wait(ctx, id) },
		func() error { return repo.Run(ctx, id, at, []rollouts.Offset{{Name: "smoke"}}) },
	} {
		if serr := step(); serr != nil {
			t.Fatal(serr)
		}
	}

	attempts := func() int {
		t.Helper()

		o, gerr := repo.Get(ctx, id)
		if gerr != nil {
			t.Fatal(gerr)
		}

		return o.Checks[0].Attempts
	}

	checks := runOf(t, r, sdk.JobRolloutChecks)
	if err = checks(ctx); err != nil {
		t.Fatal(err)
	}

	if n := attempts(); n != 0 {
		t.Fatalf("a check started %d times while rollouts was not live", n)
	}

	if h.every[sdk.JobRolloutChecks] != time.Minute || !slices.Equal(h.paced, []string{sdk.JobRolloutChecks}) {
		t.Errorf("the run set intervals %v and paced %v", h.every, h.paced)
	}

	h.live = true
	// The launch itself has no agents here and may fail.
	_ = checks(ctx)

	if n := attempts(); n != 1 {
		t.Errorf("%d checks started while rollouts was live", n)
	}
}

func TestUnchangedRefreshesSkipUpdate(t *testing.T) {
	t.Parallel()

	r, h, _ := module(t)
	ctx := t.Context()

	deployed := runOf(t, r, sdk.JobDeployedRefs)

	updates := 0

	h.board.OnChange(func(...features.Topic) { updates++ })

	for _, c := range []struct {
		name   string
		run    func(context.Context) error
		change func(*page.Board)
		ran    []string
	}{
		{"rollouts", r.Publish, func(n *page.Board) { n.Rollouts = []*rollouts.Rollout{{}} }, nil},
		{"deployed refs", deployed,
			func(n *page.Board) { n.Running = map[string]map[string][]release.Runs{"svc": {"prod": nil}} },
			[]string{sdk.JobReleaseRows, sdk.JobRolloutChecks}},
		{"task runs", deployed,
			func(n *page.Board) { n.TaskRuns = map[string][]page.RunsRow{"DEMO-1": nil} }, nil},
	} {
		run := func() {
			t.Helper()

			if err := c.run(ctx); err != nil {
				t.Fatal(err)
			}
		}

		run()

		updates, h.ran = 0, nil

		run()

		if updates != 0 || len(h.ran) != 0 {
			t.Errorf("an unchanged %s refresh made %d updates and ran %v", c.name, updates, h.ran)
		}

		h.board.Update(c.change)

		updates = 0

		run()

		if updates != 1 || !slices.Equal(h.ran, c.ran) {
			t.Errorf("a changed %s refresh made %d updates and ran %v, want one and %v", c.name, updates, h.ran, c.ran)
		}
	}
}
