package partflow

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	forgepkg "patrol/internal/forge"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

func TestMain(m *testing.M) { os.Exit(flowtest.Main(m)) }

// rig is the part flow on a flowtest harness, rebuilt on deps by with.
type rig struct {
	*flowtest.Harness

	f    *Flow
	st   *depStubs
	deps Deps
}

// newPart is a rig whose part flow runs on stubbed deps.
func newPart(tb testing.TB) *rig {
	tb.Helper()

	h := flowtest.New(tb, nil)
	r := &rig{Harness: h, st: &depStubs{worker: func(role string) (string, error) {
		return filepath.Join(h.Root, "bin", "worker-settings-"+role+".json"), nil
	}}}
	r.build()

	return r
}

// newRig is newPart and its sessions.
func newRig(tb testing.TB) (r *rig, f *flowtest.Sessions) {
	tb.Helper()

	r = newPart(tb)

	return r, r.F
}

func (r *rig) MREvent(ctx context.Context, url, kind, detail string) bool {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.MREvent(ctx, url, kind, detail)
}

func (r *rig) NoPipeline(ctx context.Context, url string, optional bool, grace time.Duration) bool {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.NoPipeline(ctx, url, optional, grace)
}

func (r *rig) RolloutEvent(ctx context.Context, url string, passed bool, detail string) bool {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.RolloutEvent(ctx, url, passed, detail)
}

func (r *rig) RolloutSkipped(ctx context.Context, url, detail string) bool {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.RolloutSkipped(ctx, url, detail)
}

func (r *rig) RolloutWaits(ctx context.Context) ([]RolloutWait, error) { return r.f.RolloutWaits(ctx) }

func (r *rig) RolloutAbandoned(ctx context.Context, url, reason string) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.RolloutAbandoned(ctx, url, reason)
}

func (r *rig) UserDraft(ctx context.Context, url string, draft bool) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.UserDraft(ctx, url, draft)
}

func (r *rig) UserReviewers(ctx context.Context, url string, names []string) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.UserReviewers(ctx, url, names)
}

func (r *rig) AcceptRollout(ctx context.Context, id int64) error {
	r.mu().Lock()
	defer r.mu().Unlock()

	return r.f.AcceptRollout(ctx, id)
}

// SkipStep is the user's skip of a step of the open part id.
func (r *rig) SkipStep(ctx context.Context, id int64, step, reason string) error {
	return r.E.SkipStep(ctx, id, step, reason, r.StopOpen())
}

func (r *rig) Input(ctx context.Context, i *tracker.Item) (*flow.Input, error) {
	return r.E.ItemInput(ctx, i)
}

func (r *rig) Tick(ctx context.Context) { r.E.Tick(ctx) }

// restart is r's flow on a new engine over its database, sessions and stubs, as patrol after a restart.
func (r *rig) restart() *rig {
	again := &rig{Harness: r.Restart(nil), st: r.st, deps: r.deps}
	again.build()

	return again
}

// mu is the engine's lock the runner holds around the flow's calls.
func (r *rig) mu() *sync.Mutex {
	mu, _ := r.E.Locks()

	return mu
}

type answer = engine.Answer

func ans(result string, out *tracker.Output) func(string) (answer, func()) {
	return flowtest.Ans(result, out)
}

// told keeps the texts told to the leaders.
func told(r *rig) *[]string {
	var got []string

	r.St.OnTell = func(_ context.Context, _, text string, _ bus.Topic) { got = append(got, text) }

	return &got
}

// toldCount is how many of the texts hold part.
func toldCount(tells *[]string, part string) int {
	return len(slices.DeleteFunc(slices.Clone(*tells), func(s string) bool { return !strings.Contains(s, part) }))
}

func mustContain(t *testing.T, what, text string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, text)
		}
	}
}

func stateOf(t *testing.T, r *rig, id int64) tracker.State {
	t.Helper()

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	return i.State
}

func openStepOf(tb testing.TB, r *rig, id int64, step, role string) tracker.Step {
	tb.Helper()

	st, err := r.T.StartStep(tb.Context(), id, step, role, tracker.Tier{})
	noErr(tb, err)

	return st
}

func filePart(t *testing.T, r *rig, name, size string) tracker.Item {
	t.Helper()

	ids, err := r.T.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: name, Repo: partRepo, Branch: "T-1-" + name,
		Title: "Part " + name, Items: []string{"add the " + name + " file"}, DoneWhen: []string{name + " exists"}, Size: size}})
	noErr(t, err)

	i, err := r.T.Get(t.Context(), ids[0])
	noErr(t, err)

	return i
}

// takePart files an M part and takes it, shaped from its spec; its rollout stays until it merges.
func takePart(t *testing.T, r *rig) tracker.Item {
	t.Helper()

	i := filePart(t, r, "api", tracker.SizeM)
	if !i.Shape.Plan || !i.Shape.Rollout || i.Shape.Ship != tracker.ShipTap {
		t.Fatalf("filed shape %+v, want a plan, a rollout and a Ship tap", i.Shape)
	}

	got := r.take(t, i.ID)
	if got.State != tracker.StateWorking || !got.Shape.Rollout {
		t.Fatalf("taken part %+v, want working with its rollout", got)
	}

	return got
}

const guideText = "Prefer the short word."

// guided gives the flow a writing guide and the languages of its texts.
func guided(r *rig) {
	r.St.OnTexts = func() flow.Texts { return flow.Texts{Guide: guideText, Team: "German"} }
}

var blocked = tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Path: "docs/a.md", Line: 1, Text: "nil deref"}}}

// with rebuilds the part flow on its deps as set changes them; the downs go back to the real ones.
func (r *rig) with(set func(d *Deps)) {
	set(&r.deps)
	r.build()
}

func (r *rig) build() {
	d := r.deps
	d.Forge, d.Worktrees, d.Kube, d.Worker, d.Repos = stubForge{r.st}, stubWorktrees{r.st}, stubKube{r.st}, r.st, stubRepos{r.st}
	r.f = New(r.E.PartHost(), &d)
	r.E.Handle(tracker.KindPart, r.f)
	r.E.MakeAfterReview = d.MakeAfterReview
	r.E.MakeRun = func(ctx context.Context, wt, target string, checks int64, log io.Writer) error {
		if r.st.makeRun == nil {
			return nil
		}

		return r.st.makeRun(ctx, wt, target, checks, log)
	}
}

// checksRan says the part id has a checks step patrol ran and ended.
func checksRan(t *testing.T, r *rig, id int64) bool {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	return slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepChecks && s.Role == tracker.RolePatrol && s.Ended != 0
	})
}

// depStubs are the part flow's deps as settable funcs; a nil one answers as the flow's no-op, but for the repo's checks,
// the JSON check, and a make run that passes.
type depStubs struct {
	makeRun     func(ctx context.Context, wt, target string, checks int64, log io.Writer) error
	forge       Forge
	worktrees   Worktrees
	worker      func(role string) (string, error)
	deploys     func(ctx context.Context, repo string) (deploys, known bool)
	repoTargets func(repo string) []string
	repoChecks  func(repo string) ([]string, error)
	noReview    func(repo string) bool
	reviewers   func() []string
	kubeContext func() (string, error)
	namespace   func(ctx context.Context, kctx, ns string) (devkube.NamespaceState, error)
	leaseStale  func(ctx context.Context) (func(devkube.Lease) string, map[string]string, error)
}

func (s *depStubs) Worker(role string) (string, error) {
	if s.worker == nil {
		return NoWorker{}.Worker(role)
	}

	return s.worker(role)
}

type stubForge struct{ s *depStubs }

func (f stubForge) Squash(ctx context.Context, key, repo, branch, subject string) (string, error) {
	return f.to().Squash(ctx, key, repo, branch, subject)
}

func (f stubForge) Push(ctx context.Context, key, repo, branch, expect string) error {
	return f.to().Push(ctx, key, repo, branch, expect)
}

func (f stubForge) OnGitLab(ctx context.Context, repo string) bool { return f.to().OnGitLab(ctx, repo) }

func (f stubForge) RunsCI(ctx context.Context, repo, branch string) bool {
	return f.to().RunsCI(ctx, repo, branch)
}

func (f stubForge) Ready(ctx context.Context, mr string, reviewers []string) error {
	return f.to().Ready(ctx, mr, reviewers)
}

func (f stubForge) Describe(ctx context.Context, mr, text string) error {
	return f.to().Describe(ctx, mr, text)
}

func (f stubForge) Retitle(ctx context.Context, key, repo, branch string) error {
	return f.to().Retitle(ctx, key, repo, branch)
}

func (f stubForge) KeptTitle(ctx context.Context, repo, branch, mr string) (string, error) {
	return f.to().KeptTitle(ctx, repo, branch, mr)
}

func (f stubForge) Reply(ctx context.Context, mr, discussion, body string) error {
	return f.to().Reply(ctx, mr, discussion, body)
}

func (f stubForge) Resolve(ctx context.Context, mr, discussion string) error {
	return f.to().Resolve(ctx, mr, discussion)
}

func (f stubForge) CurrentUser(ctx context.Context) (string, error) { return f.to().CurrentUser(ctx) }

func (f stubForge) Discussions(ctx context.Context, mr string) ([]forgepkg.Discussion, error) {
	return f.to().Discussions(ctx, mr)
}

func (f stubForge) RetryFailedJobs(ctx context.Context, mr string) error {
	return f.to().RetryFailedJobs(ctx, mr)
}

func (f stubForge) to() Forge {
	if f.s.forge == nil {
		return NoForge{}
	}

	return f.s.forge
}

type stubWorktrees struct{ s *depStubs }

func (w stubWorktrees) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	return w.to().CreateWorktree(ctx, repo, branch)
}

func (w stubWorktrees) SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error) {
	return w.to().SyncWorktree(ctx, repo, branch)
}

func (w stubWorktrees) Worktree(repo, branch string) string { return w.to().Worktree(repo, branch) }

func (w stubWorktrees) to() Worktrees {
	if w.s.worktrees == nil {
		return NoWorktrees{}
	}

	return w.s.worktrees
}

type stubKube struct{ s *depStubs }

func (k stubKube) Context() (string, error) {
	if k.s.kubeContext == nil {
		return NoKube{}.Context()
	}

	return k.s.kubeContext()
}

func (k stubKube) Namespace(ctx context.Context, kctx, ns string) (devkube.NamespaceState, error) {
	if k.s.namespace == nil {
		return devkube.NamespaceState{}, nil
	}

	return k.s.namespace(ctx, kctx, ns)
}

func (k stubKube) LeaseStale(ctx context.Context) (judge func(devkube.Lease) string, stages map[string]string, err error) {
	if k.s.leaseStale == nil {
		return nil, nil, nil
	}

	return k.s.leaseStale(ctx)
}

type stubRepos struct{ s *depStubs }

func (r stubRepos) Deploys(ctx context.Context, repo string) (deploys, known bool) {
	if r.s.deploys == nil {
		return NoRepos{}.Deploys(ctx, repo)
	}

	return r.s.deploys(ctx, repo)
}

func (r stubRepos) Targets(repo string) []string {
	if r.s.repoTargets == nil {
		return nil
	}

	return r.s.repoTargets(repo)
}

func (r stubRepos) Checks(repo string) ([]string, error) {
	if r.s.repoChecks == nil {
		return []string{repocfg.CheckJSON}, nil
	}

	return r.s.repoChecks(repo)
}

func (r stubRepos) NoReview(repo string) bool {
	return r.s.noReview != nil && r.s.noReview(repo)
}

func (r stubRepos) Reviewers() []string {
	if r.s.reviewers == nil {
		return nil
	}

	return r.s.reviewers()
}

// gitWorktrees adds a part's worktree off origin/main, as tasks.CreateWorktree does, without a fetch.
type gitWorktrees struct {
	repos string
	db    *sql.DB // takes the base SyncWorktree records
}

func (g gitWorktrees) Worktree(repo, branch string) string {
	return filepath.Join(g.repos, repo, ".claude", "worktrees", branch)
}

func (g gitWorktrees) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	dir = g.Worktree(repo, branch)
	if _, serr := os.Stat(dir); serr == nil {
		return dir, "", 0, nil
	}

	args := []string{"-C", filepath.Join(g.repos, repo), "worktree", "add", "-b", branch, dir, "origin/main"}
	if exec.CommandContext(ctx, "git", "-C", filepath.Join(g.repos, repo), "rev-parse", "-q", "--verify", "refs/heads/"+branch).Run() == nil {
		args = []string{"-C", filepath.Join(g.repos, repo), "worktree", "add", dir, branch}
	}

	out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %s", err, out)
	}

	return dir, "origin/main", 0, nil
}

func (g gitWorktrees) SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error) {
	return tasks.New(&paths.Paths{Repos: g.repos}, g.db, nil, nil, nil).SyncWorktree(ctx, repo, branch)
}

const partRepo = "grp/svc"

// partRepos gives r a REPOS dir holding a clone of a fresh origin, and the worker settings and brief templates.
func partRepos(t *testing.T, r *rig) (origin string) {
	t.Helper()

	tmpl := flowtest.Template()
	origin = filepath.Join(t.TempDir(), "origin.git")
	noErr(t, os.CopyFS(origin, os.DirFS(tmpl.Origin)))

	repos := t.TempDir()
	clone := filepath.Join(repos, partRepo)
	noErr(t, os.CopyFS(clone, os.DirFS(tmpl.Clone)))

	cfg := filepath.Join(clone, ".git", "config")

	text, err := os.ReadFile(cfg)
	noErr(t, err)
	//nolint:gosec // the test's own temp dir
	noErr(t, os.WriteFile(cfg, []byte(strings.ReplaceAll(string(text), tmpl.Origin, origin)), 0o600))

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	noErr(t, err)

	r.Paths.Repos, r.st.worktrees = repos, gitWorktrees{repos, db}

	put(t, filepath.Join(r.Root, ".claude", "worker", "settings.json"), `{"permissions": {"allow": []}}`+"\n")

	brief, err := os.ReadFile(repotest.Path(tracker.WorkerBrief))
	noErr(t, err)
	noErr(t, os.WriteFile(filepath.Join(r.Root, tracker.WorkerBrief), brief, 0o600)) //nolint:gosec // the test root

	return origin
}

const devkubeMakefile = "DEVKUBE_NAMESPACE := core\nDEVKUBE_SERVICE := api\ndevkube-up:\n\ttrue\ndevkube-deploy:\n\ttrue\ndevkube-down:\n\ttrue\n"

// devkubeRig is a part rig with devkube leases on its own database, a kind cluster that has no namespace, and a down
// that only logs.
func devkubeRig(t *testing.T) *rig {
	t.Helper()

	r := newPart(t)
	partRepos(t, r)

	db, err := storetest.Open(t, r.Paths)
	noErr(t, err)

	r.with(func(d *Deps) { d.Leases = devkube.NewLeases(db, nil) })
	r.st.kubeContext = func() (string, error) { return "kind-dev", nil }
	r.st.namespace = func(context.Context, string, string) (devkube.NamespaceState, error) {
		return devkube.NamespaceState{}, nil
	}
	r.st.leaseStale = func(context.Context) (func(devkube.Lease) string, map[string]string, error) {
		return func(devkube.Lease) string { return "" }, map[string]string{"T-1": "parts"}, nil
	}
	r.f.DevDown = func(_ context.Context, _, _ string, _ []string, log io.Writer) error {
		_, werr := fmt.Fprintln(log, "down")

		return werr
	}

	_, err = db.ExecContext(t.Context(), `INSERT INTO task (key, stage) VALUES ('T-1', 'parts')`)
	noErr(t, err)

	return r
}

// devkubeBare files and takes a part whose spec asks for devkube checks.
func devkubeBare(t *testing.T, r *rig, name string) tracker.Item {
	t.Helper()

	ids, err := r.T.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: name, Repo: partRepo, Branch: "T-1-" + name,
		Title: "Part " + name, Items: []string{"add " + name}, DoneWhen: []string{name + " exists"}, Size: tracker.SizeS,
		Test: []string{"POST /apps answers 201", "applications has no row without secret_id"}}})
	noErr(t, err)

	return r.take(t, ids[0])
}

// devkubePart is devkubeBare with a Makefile holding the devkube targets.
func devkubePart(t *testing.T, r *rig, name string) tracker.Item {
	t.Helper()

	i := devkubeBare(t, r, name)

	wt := r.f.Dir(&i)
	put(t, filepath.Join(wt, "Makefile"), devkubeMakefile)
	flowtest.Git(t, wt, "add", "Makefile")
	flowtest.Git(t, wt, "commit", "-q", "-m", "Add the Makefile")

	return i
}

// claim is a test step's claim as launches run it: the read outside the tick, the claim, and one more once the host
// worktree is made.
func (r *rig) claim(ctx context.Context, i *tracker.Item) (held bool, err error) {
	r.f.ClaimWaits(ctx, i)
	r.E.Flights().Wait()

	held, err = r.f.ClaimDevkube(ctx, i)
	r.E.Flights().Wait()

	if r.f.claims[i.ID] != nil {
		return r.f.ClaimDevkube(ctx, i)
	}

	return held, err
}

// take takes the part id as the user does and reads it back.
func (r *rig) take(t *testing.T, id int64) tracker.Item {
	t.Helper()

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)
	r.Take(t, &i)

	i, err = r.T.Get(t.Context(), id)
	noErr(t, err)

	return i
}

func wantPrompt(t *testing.T, prompt string, parts ...string) {
	t.Helper()

	for _, want := range parts {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}

func noErr(tb testing.TB, err error) {
	tb.Helper()
	flowtest.NoErr(tb, err)
}

func put(tb testing.TB, path, text string) {
	tb.Helper()
	flowtest.Put(tb, path, text)
}
