package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/engine"
	"patrol/internal/flow"
	forgepkg "patrol/internal/forge"
	"patrol/internal/partflow"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/reviewflow"
	"patrol/internal/reviews"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// stubs are a test runner's dependencies as settable funcs; a nil func answers as the dependency's no-op.
type stubs struct {
	say          func(format string, args ...any)
	sayItem      func(item int64, format string, args ...any)
	errSink      func(ctx context.Context, key string, item int64, task, format string, args ...any)
	warnSink     func(key string, item int64, task, format string, args ...any)
	tell         func(ctx context.Context, leader, text string, about bus.Topic)
	steward      func(ctx context.Context, id int64) []int64 // answers a triage message as the steward's run does, the issues it decided besides
	pending      []int64                                     // the triage messages sent since the last tick's end
	notReady     func(kind tracker.Kind) string
	paused       func(ctx context.Context, kind tracker.Kind) bool
	liveFn       func(kind tracker.Kind) bool
	readyFn      func(kind tracker.Kind) bool
	frozenFn     func(ctx context.Context, kind tracker.Kind) bool
	featureReady func(feature string) bool
	held         func(ctx context.Context, task string) bool
	sketching    func(ctx context.Context, id int64) bool
	leaderBusy   func(ctx context.Context, leader string) bool
	overload     func() string
	taskRun      func(ctx context.Context, task string) tracker.Run
	setTaskRun   func(ctx context.Context, task string, run tracker.Run) error

	preview      func(ctx context.Context, lane string, mainOnly bool) (string, error)
	runningPage  func(lane string) string
	live         *fakeLive // nil: the lanes have no live pages
	lanePage     func(lane string) (string, error)
	buildPreview func(ctx context.Context, lane string) error
	endPreview   func(ctx context.Context, lane string, last bool)
	dumpPreview  func(ctx context.Context) DumpStart
	sweep        func(ctx context.Context, lane string) (Sweep, error)
	sweepKey     string

	commitLocalFn func(ctx context.Context, rels []string, subject string) error
	checkLocalFn  func(rel string, data []byte) error
	landCheck     func(ctx context.Context, issue int64, worktree string) error
	landNames     func(ctx context.Context, mode, arg string) error
	landed        func(ctx context.Context, issue int64)
	mainChanged   func(ctx context.Context, issue int64, changed []string, reload bool)
	reloadPending func() bool
	builtFn       func(ctx context.Context, i *tracker.Item) bool
	gateReplay    func(ctx context.Context, issue int64, wt string, changed []string) (tracker.GateReplay, error)
	acceptsConfig func(ctx context.Context, issue int64, worktree string) (file string, accepted bool, err error)

	stepAsks       func(ctx context.Context, item int64) ([]tracker.StepAsk, error)
	filedAsks      func(ctx context.Context, item int64) ([]tracker.FiledAsk, error)
	fileStepAsk    func(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error)
	checkStepAsk   func(ctx context.Context, item int64, step string, a *tracker.StepAsk) error
	dropOverturned func(ctx context.Context, item int64) ([]int64, error)

	armChecks    func(ctx context.Context, item int64) error
	armBound     func(ctx context.Context, item int64, bind string) error
	askOff       func(ctx context.Context, agent string, i *tracker.Item, a *tracker.AskOff) error
	instruct     func(ctx context.Context, agent, source, target string, repos []string, text, detail string) error
	targets      []string
	routed       []string // the repo|text of each Route call
	instructions func(ctx context.Context, agent string, i *tracker.Item) string

	settings      func(role string) (string, error)
	stepProfile   func(ctx context.Context, i *tracker.Item) string
	npmCI         func(ctx context.Context, ui string) error
	wakeFn        func()
	aliveFn       func(s *session.Session) bool
	longBuildWait func(session string, now time.Time) (time.Duration, bool)
	usesDocker    func(repo, worktree string) bool
	dockerWaits   func(repo string) bool
	texts         func() flow.Texts

	dropLane func(ctx context.Context, lane string) error

	worker      func(role string) (string, error)
	forge       partflow.Forge
	worktrees   partflow.Worktrees
	deploys     func(ctx context.Context, repo string) (deploys, known bool)
	repoTargets func(repo string) []string
	repoChecks  func(repo string) ([]string, error)
	reviewers   func() []string
	kubeContext func() (string, error)
	namespace   func(ctx context.Context, kctx, ns string) (devkube.NamespaceState, error)
	leaseStale  func(ctx context.Context) (func(devkube.Lease) string, map[string]string, error)
	reviewer    reviewflow.Reviewer
	match       func(ctx context.Context, i *tracker.Item) (string, bool)

	part partflow.Deps // the part flow's value deps, which withPart changes
}

// checksRan says the part id has a checks step patrol ran and ended.
func checksRan(t *testing.T, r *Runner, id int64) bool {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	return slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepChecks && s.Role == tracker.RolePatrol && s.Ended != 0
	})
}

// stub is the stubs r was built on.
func stub(r *Runner) *stubs {
	st, _ := r.board.(*stubs)

	return st
}

// stubBuild is Build with every dependency c leaves nil on st.
func stubBuild(p *paths.Paths, t *tracker.Store, s Sessions, c *Config, st *stubs) *Runner {
	c.Board, c.Gates, c.Previews, c.Lands, c.Asks, c.Steps = st, st, st, st, st, st
	c.LaneHost = st
	st.part.Forge, st.part.Worktrees, st.part.Kube = stubForge{st}, stubWorktrees{st}, stubKube{st}
	st.part.Worker, st.part.Repos = st, stubRepos{st}
	c.Part = st.part
	c.Review = reviewflow.Deps{Reviewer: stubReviewer{st}, Match: st}

	if c.LaneHeld == nil {
		c.LaneHeld = stubLaneHeld
	}

	if c.UnlistedCalls == nil {
		c.UnlistedCalls = stubUnlistedCalls
	}

	r := Build(p, t, s, c)
	r.EndWait = time.Hour

	return r
}

// settle is the tick's settle of the open steps.
func (r *Runner) settle(ctx context.Context, restart bool) { r.Settle(ctx, restart, r.StepHooks()) }
func (r *Runner) settleHooks() *engine.Settle              { return r.StepHooks() }

// finish is finishFrom with the step's end read now.
func (r *Runner) finish(ctx context.Context, st *tracker.Step) error {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return err
	}

	f := r.readEnd(ctx, st, &i, false)

	return r.FinishFrom(ctx, st, &f, r.settleHooks())
}

func (r *Runner) stepLog(st *tracker.Step) string { return r.StepLog(st) }

// endOf is endFrom with the step's log and a code step's changed files read now.
func (r *Runner) endOf(ctx context.Context, st *tracker.Step, kind tracker.Kind) tracker.End {
	var f endFound

	f.Log, f.Logged = engine.ReadLog(r.stepLog(st))

	if st.Step == tracker.StepCode {
		if i, err := r.t.Get(ctx, st.Item); err == nil {
			f.Changed, _, _ = r.checkout(kind).State(ctx, &i)
		}
	}

	return r.EndFrom(ctx, st, kind, &f, r.settleHooks())
}

// outsidePlan is outsideOf the files the checkout changes now; a failed read finds none.
func (r *Runner) outsidePlan(ctx context.Context, id int64, kind tracker.Kind) []contract.Finding {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return nil
	}

	changed, _, err := r.checkout(kind).State(ctx, &i)
	if err != nil {
		return nil
	}

	findings, _, _ := r.OutsideOf(ctx, id, kind, changed, nil)

	return findings
}

// settleNow waits for e's flight, when there is one, and applies the ends that are done.
func settleNow(ctx context.Context, r *Runner, e *stepEnd) {
	if e == nil {
		return
	}

	r.WaitEnd(e.Item)
	r.ApplyEnds(ctx, func(ctx context.Context, e *stepEnd) { r.ApplyEnd(ctx, e, r.settleHooks()) })
}

// restub is a new runner over r's store on a copy of r's stubs that set, when given, changes.
func restub(r *Runner, s Sessions, c *Config, set func(st *stubs)) *Runner {
	st := *stub(r)
	if set != nil {
		set(&st)
	}

	return stubBuild(r.paths, r.t, s, c, &st)
}

// patrolBin is the patrol binary r's step prompts name.
func patrolBin(r *Runner) string { return filepath.Join(r.paths.Root, "bin", "patrol") }

// withPart rebuilds r's part flow on its stubs' value deps as set changes them.
func withPart(r *Runner, set func(d *partflow.Deps)) {
	st := stub(r)
	set(&st.part)
	r.setPart(&st.part)
}

func setAfterReview(r *Runner, targets []string) {
	withPart(r, func(d *partflow.Deps) { d.MakeAfterReview = targets })
}

func (s *stubs) Sayf(format string, args ...any) {
	if s.say != nil {
		s.say(format, args...)
	}
}

func (s *stubs) SayItemf(item int64, format string, args ...any) {
	if s.sayItem == nil {
		s.Sayf(format, args...)

		return
	}

	s.sayItem(item, format, args...)
}

func (s *stubs) Errorf(ctx context.Context, key string, item int64, task, format string, args ...any) {
	if s.errSink == nil {
		s.Sayf(format, args...)

		return
	}

	s.errSink(ctx, key, item, task, format, args...)
}

func (s *stubs) Warnf(key string, item int64, task, format string, args ...any) {
	if s.warnSink == nil {
		s.Sayf(format, args...)

		return
	}

	s.warnSink(key, item, task, format, args...)
}

// Tick is the engine's tick, then the steward's answers to the triage messages it sent.
func (r *Runner) Tick(ctx context.Context) {
	r.Engine.Tick(ctx)

	s := stub(r)
	pending := s.pending
	s.pending = nil

	handled := map[int64]bool{}

	for _, id := range pending {
		if !handled[id] {
			for _, other := range s.steward(ctx, id) {
				handled[other] = true
			}
		}
	}
}

func (s *stubs) Tell(ctx context.Context, leader, text string, about bus.Topic) {
	if id, ok := bus.TriageItem(text); ok && s.steward != nil {
		s.pending = append(s.pending, id)

		return
	}

	if s.tell != nil {
		s.tell(ctx, leader, text, about)
	}
}

func (s *stubs) NotReady(kind tracker.Kind) string {
	if s.notReady == nil {
		return ""
	}

	return s.notReady(kind)
}

func (s *stubs) Paused(ctx context.Context, kind tracker.Kind) bool {
	return s.paused != nil && s.paused(ctx, kind)
}

func (s *stubs) Live(kind tracker.Kind) bool  { return s.liveFn == nil || s.liveFn(kind) }
func (s *stubs) Ready(kind tracker.Kind) bool { return s.readyFn == nil || s.readyFn(kind) }

func (s *stubs) Frozen(ctx context.Context, kind tracker.Kind) bool {
	return s.frozenFn != nil && s.frozenFn(ctx, kind)
}

func (s *stubs) FeatureReady(feature string) bool {
	return s.featureReady == nil || s.featureReady(feature)
}
func (*stubs) RoleProvider(role string) string { return "stub-" + role }

func (s *stubs) Held(ctx context.Context, task string) bool {
	return s.held != nil && s.held(ctx, task)
}

func (s *stubs) Sketching(ctx context.Context, id int64) bool {
	return s.sketching != nil && s.sketching(ctx, id)
}

func (s *stubs) LeaderBusy(ctx context.Context, leader string) bool {
	return s.leaderBusy != nil && s.leaderBusy(ctx, leader)
}

func (s *stubs) Overload() string {
	if s.overload == nil {
		return ""
	}

	return s.overload()
}

func (s *stubs) TaskRun(ctx context.Context, task string) tracker.Run {
	if s.taskRun == nil {
		return tracker.RunAuto
	}

	return s.taskRun(ctx, task)
}

func (s *stubs) SetTaskRun(ctx context.Context, task string, run tracker.Run) error {
	if s.setTaskRun == nil {
		return nil
	}

	return s.setTaskRun(ctx, task, run)
}

func (s *stubs) Serves() bool { return s.preview != nil }

func (s *stubs) Preview(ctx context.Context, lane string, mainOnly bool) (string, error) {
	if s.preview == nil {
		return "", nil
	}

	return s.preview(ctx, lane, mainOnly)
}

func (s *stubs) RunningPage(lane string) string {
	if s.runningPage == nil {
		return ""
	}

	return s.runningPage(lane)
}

func (s *stubs) Ahead() bool { return s.buildPreview != nil || s.dumpPreview != nil || s.sweep != nil }

func (s *stubs) Sweep(ctx context.Context, lane string, _ []PairLine) (Sweep, error) {
	if s.sweep == nil {
		return Sweep{}, nil
	}

	return s.sweep(ctx, lane)
}

func (s *stubs) SweepKey() string { return s.sweepKey }

func (s *stubs) Build(ctx context.Context, lane string) error {
	if s.buildPreview == nil {
		return nil
	}

	return s.buildPreview(ctx, lane)
}

func (s *stubs) End(ctx context.Context, lane string, last bool) {
	if s.endPreview != nil {
		s.endPreview(ctx, lane, last)
	}
}

func (s *stubs) Dump(ctx context.Context) DumpStart {
	if s.dumpPreview == nil {
		return nil
	}

	return s.dumpPreview(ctx)
}

func (s *stubs) LocalRepo() bool { return s.commitLocalFn != nil }

func (s *stubs) CommitLocal(ctx context.Context, rels []string, subject string) error {
	if s.commitLocalFn == nil {
		return ErrNoLocalRepo
	}

	return s.commitLocalFn(ctx, rels, subject)
}

func (s *stubs) CheckLocal(rel string, data []byte) error {
	if s.checkLocalFn == nil {
		return nil
	}

	return s.checkLocalFn(rel, data)
}

func (s *stubs) Check(ctx context.Context, issue int64, wt string) error {
	if s.landCheck == nil {
		return nil
	}

	return s.landCheck(ctx, issue, wt)
}

func (s *stubs) Names(ctx context.Context, mode, arg string) error {
	if s.landNames == nil {
		return nil
	}

	return s.landNames(ctx, mode, arg)
}

func (s *stubs) Landed(ctx context.Context, issue int64) {
	if s.landed != nil {
		s.landed(ctx, issue)
	}
}

func (s *stubs) MainChanged(ctx context.Context, issue int64, changed []string, reload bool) {
	if s.mainChanged != nil {
		s.mainChanged(ctx, issue, changed, reload)
	}
}

func (s *stubs) ReloadPending() bool { return s.reloadPending != nil && s.reloadPending() }

func (s *stubs) Hot(context.Context) bool { return false }

func (s *stubs) Built(ctx context.Context, i *tracker.Item) bool {
	return s.builtFn == nil || s.builtFn(ctx, i)
}

func (s *stubs) GateReplay(ctx context.Context, issue int64, wt string, changed []string) (tracker.GateReplay, error) {
	if s.gateReplay == nil {
		return tracker.GateReplay{Judged: 1}, nil
	}

	return s.gateReplay(ctx, issue, wt, changed)
}

func (s *stubs) StepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error) {
	if s.stepAsks == nil {
		return nil, nil
	}

	return s.stepAsks(ctx, item)
}

func (s *stubs) FiledAsks(ctx context.Context, item int64) ([]tracker.FiledAsk, error) {
	if s.filedAsks == nil {
		return nil, nil
	}

	return s.filedAsks(ctx, item)
}

func (s *stubs) FileStepAsk(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error) {
	if s.fileStepAsk == nil {
		return 0, nil
	}

	return s.fileStepAsk(ctx, item, run, a)
}

func (s *stubs) CheckStepAsk(ctx context.Context, item int64, step string, a *tracker.StepAsk) error {
	if s.checkStepAsk == nil {
		return nil
	}

	return s.checkStepAsk(ctx, item, step, a)
}

func (s *stubs) ArmChecks(ctx context.Context, item int64) error {
	if s.armChecks == nil {
		return nil
	}

	return s.armChecks(ctx, item)
}

func (s *stubs) DropOverturned(ctx context.Context, item int64) ([]int64, error) {
	if s.dropOverturned == nil {
		return nil, nil
	}

	return s.dropOverturned(ctx, item)
}

func (s *stubs) ArmBound(ctx context.Context, item int64, bind string) error {
	if s.armBound == nil {
		return nil
	}

	return s.armBound(ctx, item, bind)
}

func (s *stubs) AskOff(ctx context.Context, agent, _ string, i *tracker.Item, a *tracker.AskOff) error {
	if s.askOff == nil {
		return nil
	}

	return s.askOff(ctx, agent, i, a)
}

func (s *stubs) Instruct(ctx context.Context, agent, source, target string, repos []string, text, detail string) error {
	if s.instruct == nil {
		return nil
	}

	return s.instruct(ctx, agent, source, target, repos, text, detail)
}

func (s *stubs) Route(_ context.Context, _, _, repo, text, _ string) (int64, error) {
	s.routed = append(s.routed, repo+"|"+text)

	return int64(len(s.routed)), nil
}

func (s *stubs) Proposable(string) []string { return s.targets }

func (s *stubs) Instructions(ctx context.Context, agent, _ string, i *tracker.Item) string {
	if s.instructions == nil {
		return ""
	}

	return s.instructions(ctx, agent, i)
}

func (s *stubs) Settings(role string, _ int64) (string, error) {
	if s.settings == nil {
		return "", nil
	}

	return s.settings(role)
}

func (s *stubs) StepProfile(ctx context.Context, i *tracker.Item) string {
	if s.stepProfile == nil {
		return ""
	}

	return s.stepProfile(ctx, i)
}

// ModulesStale reads the fixture's files only for a test that counts npm ci.
func (s *stubs) ModulesStale(ui string) bool {
	if s.npmCI == nil {
		return false
	}

	if _, err := os.Stat(filepath.Join(ui, "node_modules", ".bin", "vite")); err != nil {
		return true
	}

	lock, lerr := os.Stat(filepath.Join(ui, "package-lock.json"))
	installed, ierr := os.Stat(filepath.Join(ui, "node_modules", ".package-lock.json"))

	return lerr == nil && (ierr != nil || lock.ModTime().After(installed.ModTime()))
}

func (s *stubs) DropPreview(ctx context.Context, lane string) error {
	if s.dropLane == nil {
		return nil
	}

	return s.dropLane(ctx, lane)
}

func (s *stubs) NPMCI(ctx context.Context, ui string) error {
	if s.npmCI == nil {
		return nil
	}

	return s.npmCI(ctx, ui)
}

func (s *stubs) Wake() {
	if s.wakeFn != nil {
		s.wakeFn()
	}
}

func (s *stubs) Alive(ss *session.Session) bool {
	if s.aliveFn == nil {
		return ss.Alive()
	}

	return s.aliveFn(ss)
}

func (s *stubs) LongBuildWait(name string, now time.Time) (time.Duration, bool) {
	if s.longBuildWait == nil {
		return 0, false
	}

	return s.longBuildWait(name, now)
}

func (s *stubs) UsesDocker(repo, worktree string) bool {
	return s.usesDocker != nil && s.usesDocker(repo, worktree)
}

func (s *stubs) DockerWaits(repo string) bool { return s.dockerWaits == nil || s.dockerWaits(repo) }

func (*stubs) DockerUp(context.Context) error { return nil }

func (s *stubs) Texts() flow.Texts {
	if s.texts == nil {
		return flow.Texts{}
	}

	return s.texts()
}

func (s *stubs) Worker(role string) (string, error) {
	if s.worker == nil {
		return partflow.NoWorker{}.Worker(role)
	}

	return s.worker(role)
}

func (s *stubs) Match(ctx context.Context, i *tracker.Item) (string, bool) {
	if s.match == nil {
		return "", false
	}

	return s.match(ctx, i)
}

type stubForge struct{ s *stubs }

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

func (f stubForge) to() partflow.Forge {
	if f.s.forge == nil {
		return partflow.NoForge{}
	}

	return f.s.forge
}

type stubWorktrees struct{ s *stubs }

func (w stubWorktrees) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	return w.to().CreateWorktree(ctx, repo, branch)
}

func (w stubWorktrees) SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error) {
	return w.to().SyncWorktree(ctx, repo, branch)
}

func (w stubWorktrees) Worktree(repo, branch string) string { return w.to().Worktree(repo, branch) }

func (w stubWorktrees) to() partflow.Worktrees {
	if w.s.worktrees == nil {
		return partflow.NoWorktrees{}
	}

	return w.s.worktrees
}

type stubKube struct{ s *stubs }

func (k stubKube) Context() (string, error) {
	if k.s.kubeContext == nil {
		return partflow.NoKube{}.Context()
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

type stubRepos struct{ s *stubs }

func (r stubRepos) Deploys(ctx context.Context, repo string) (deploys, known bool) {
	if r.s.deploys == nil {
		return partflow.NoRepos{}.Deploys(ctx, repo)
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

func (stubRepos) NoReview(string) bool { return false }

func (r stubRepos) Reviewers() []string {
	if r.s.reviewers == nil {
		return nil
	}

	return r.s.reviewers()
}

type stubReviewer struct{ s *stubs }

func (v stubReviewer) Prepare(ctx context.Context, i *tracker.Item) (*reviews.Target, error) {
	return v.to().Prepare(ctx, i)
}

func (v stubReviewer) Dir(i *tracker.Item) string { return v.to().Dir(i) }

func (v stubReviewer) Remove(ctx context.Context, i *tracker.Item) error {
	return v.to().Remove(ctx, i)
}

func (v stubReviewer) Post(ctx context.Context, i *tracker.Item, fs []tracker.Finding, posted func(n int) error) error {
	return v.to().Post(ctx, i, fs, posted)
}

func (v stubReviewer) Approve(ctx context.Context, i *tracker.Item) error {
	return v.to().Approve(ctx, i)
}

func (v stubReviewer) Approved(ctx context.Context, i *tracker.Item) (bool, error) {
	return v.to().Approved(ctx, i)
}

func (v stubReviewer) RequestChanges(ctx context.Context, i *tracker.Item) error {
	return v.to().RequestChanges(ctx, i)
}

func (v stubReviewer) Replies(ctx context.Context, mr, author, since string) (notes []string, newest string, err error) {
	return v.to().Replies(ctx, mr, author, since)
}

func (v stubReviewer) to() reviewflow.Reviewer {
	if v.s.reviewer == nil {
		return reviewflow.NoReviewer{}
	}

	return v.s.reviewer
}

const testMR = "https://gitlab.example/grp/svc/-/merge_requests/7"

// fakeForge records its calls; a Push, a Reply to cut or a Resolve of cutResolve waits on entered and hold, the
// latter two then failing; Ready, Describe and a Resolve of failResolve fail as their fields say.
type fakeForge struct {
	calls        []string
	hold         chan struct{}
	entered      chan struct{}
	readyErrs    int
	describeErrs int
	replyErrs    int
	pushErrs     int
	cut          string
	landed       string // a Squash fails as landed at this sha
	pushed       string // a Squash fails as already pushed to the open MR at this sha
	foreign      bool
	noCI         bool
	cutResolve   string
	failResolve  string
	discussions  []forgepkg.Discussion
	readErr      error // CurrentUser and Discussions fail with it
	pushResolves bool  // a Push resolves every discussion
}

func (f *fakeForge) OnGitLab(context.Context, string) bool { return !f.foreign }

func (f *fakeForge) CurrentUser(context.Context) (string, error) { return "patrol", f.readErr }

func (f *fakeForge) Discussions(context.Context, string) ([]forgepkg.Discussion, error) {
	return f.discussions, f.readErr
}

func (f *fakeForge) RunsCI(context.Context, string, string) bool { return !f.noCI }

func (f *fakeForge) RetryFailedJobs(context.Context, string) error { return nil }

func (f *fakeForge) Squash(_ context.Context, _, _, _, subject string) (string, error) {
	f.calls = append(f.calls, "squash "+subject)

	if f.landed != "" {
		return "", &tasks.LandedError{Repo: partRepo, Branch: "T-1-api", SHA: f.landed}
	}

	if f.pushed != "" {
		return "", &tasks.PushedError{Repo: partRepo, Branch: "T-1-api", SHA: f.pushed, MR: testMR}
	}

	return "abc123", nil
}

func (f *fakeForge) Push(context.Context, string, string, string, string) error {
	if f.hold != nil && f.cut == "" && f.cutResolve == "" {
		f.entered <- struct{}{}

		<-f.hold
	}

	f.calls = append(f.calls, "push")

	if f.pushErrs > 0 {
		f.pushErrs--

		return errPush
	}

	if f.pushResolves {
		for _, d := range f.discussions {
			for k := range d.Notes {
				d.Notes[k].Resolved = true
			}
		}
	}

	return nil
}

var (
	errPush     = errors.New("push answer lost")
	errReply    = errors.New("reply refused")
	errReady    = errors.New("ready refused")
	errDescribe = errors.New("describe refused")
	errCut      = errors.New("patrol stopped")
	errResolve  = errors.New("resolve refused")
)

func (f *fakeForge) Ready(_ context.Context, _ string, reviewers []string) error {
	f.calls = append(f.calls, "ready "+strings.Join(reviewers, ","))

	if f.readyErrs > 0 {
		f.readyErrs--

		return errReady
	}

	return nil
}

func (f *fakeForge) Retitle(_ context.Context, _, _, branch string) error {
	f.calls = append(f.calls, "retitle "+branch)

	return nil
}

func (f *fakeForge) KeptTitle(context.Context, string, string, string) (string, error) {
	return "", nil
}

func (f *fakeForge) Describe(_ context.Context, _, text string) error {
	f.calls = append(f.calls, "describe "+text)

	if f.describeErrs > 0 {
		f.describeErrs--

		return errDescribe
	}

	return nil
}

func (f *fakeForge) Reply(_ context.Context, _, discussion, body string) error {
	if discussion == f.cut {
		f.cut = ""
		f.entered <- struct{}{}

		<-f.hold

		return errCut
	}

	if f.replyErrs > 0 {
		f.replyErrs--

		return errReply
	}

	f.calls = append(f.calls, "reply "+discussion+" "+body)

	return nil
}

func (f *fakeForge) Resolve(_ context.Context, _, discussion string) error {
	switch discussion {
	case f.cutResolve:
		f.cutResolve = ""
		f.entered <- struct{}{}

		<-f.hold

		return errCut
	case f.failResolve:
		f.failResolve = ""

		return errResolve
	}

	f.calls = append(f.calls, "resolve "+discussion)

	return nil
}

// cleanPartReview approves with every check of a part review read.
func cleanPartReview() func(string) (answer, func()) {
	checks := contract.Checks(contract.ModePart)
	ok := make([]contract.OK, 0, len(checks))

	for _, c := range checks {
		ok = append(ok, contract.OK{Check: c, Read: "read"})
	}

	return ans(contract.VerdictApprove, &tracker.Output{OK: ok, Report: "clean"})
}

// shipAsk runs an S part with a team review as spec says, through its steps to the Ship ask.
func shipAsk(t *testing.T, teamReview, deploys bool) (r *Runner, f *fakeSessions, ff *fakeForge, id int64, tells *[]string) {
	t.Helper()

	r, f, _ = newRunner(t)
	partRepos(t, r)

	ff = &fakeForge{}
	stub(r).forge = ff
	stub(r).deploys = func(context.Context, string) (bool, bool) { return deploys, true }
	tells = told(r)

	ids, err := r.t.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: "api", Repo: partRepo, Branch: "T-1-api",
		Title: "Part api", Items: []string{"add the api file"}, DoneWhen: []string{"api exists"}, Size: tracker.SizeS,
		TeamReview: &teamReview}})
	noErr(t, err)

	id = ids[0]
	noErr(t, r.t.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.Reviewer = "bob" }))

	wt := gitWorktrees{repos: r.paths.Repos}.Worktree(partRepo, "T-1-api")
	round := 0

	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		round++

		done := tracker.Output{Subject: "Add api", Report: "done"}

		return answer{Result: tracker.ResDone, Output: done}, func() {
			put(t, filepath.Join(wt, fmt.Sprintf("api%d.txt", round)), "api\n")
			git(t, wt, "add", "-A")
			git(t, wt, "commit", "-q", "-m", "Add api")
		}
	}
	f.answers[tracker.RoleReviewer] = cleanPartReview()
	f.answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Subject: "Add the api file", Report: "drafted",
		Description: "- adds the api file"})

	for range 8 {
		ticks(t, r, 1)

		if shipAskOpen(t, r, id) {
			break
		}
	}

	return r, f, ff, id, tells
}

func shipAskOpen(t *testing.T, r *Runner, id int64) bool {
	t.Helper()

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	return slices.ContainsFunc(asks, func(a tracker.Ask) bool {
		return a.Answered == 0 && slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip })
	})
}

func openAsk(t *testing.T, r *Runner, id int64, action string) tracker.Ask {
	t.Helper()

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	for k := range asks {
		if asks[k].Answered == 0 && slices.ContainsFunc(asks[k].Options, func(o tracker.Option) bool { return o.Action == action }) {
			return asks[k]
		}
	}

	t.Fatalf("no open %s ask on #%d: %+v", action, id, asks)

	return tracker.Ask{}
}

func lastStep(t *testing.T, r *Runner, id int64, step string) tracker.Step {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	if s := flow.LastEnded(steps, step); s != nil {
		return *s
	}

	t.Fatalf("#%d has no ended %s step", id, step)

	return tracker.Step{}
}

// answerShip answers the part's Ship ask without a tick.
func answerShip(t *testing.T, r *Runner, id int64) {
	t.Helper()

	a := openAsk(t, r, id, tracker.ActShip)
	key := a.Options[slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip })].Key

	_, err := r.t.Answer(t.Context(), a.ID, key, "")
	noErr(t, err)
}

func shipSteps(t *testing.T, r *Runner, id int64) []tracker.Step {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	return slices.DeleteFunc(steps, func(s tracker.Step) bool { return s.Step != tracker.StepShip })
}

// feedProblems is the problems on the item's feed, of any kind.
func feedProblems(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	events, err := r.t.Feed(t.Context(), id, 0, 1000)
	noErr(t, err)

	var out []string

	for k := range events {
		if e := &events[k]; e.Kind == tracker.EventProblem {
			out = append(out, e.Text)
		}
	}

	return out
}

func allSteps(t *testing.T, r *Runner, id int64) []tracker.Step {
	t.Helper()

	steps, err := r.t.AllSteps(t.Context(), id)
	noErr(t, err)

	return steps
}

// fakeReviewer checks every review out in one git dir and records what it posts.
type fakeReviewer struct {
	dir, head string
	posted    []string
	removed   []int64
	changes   int
	approved  int
	mine      bool // my approval stands on the MR
	failOnce  bool // the next Post fails after its first finding
}

func (f *fakeReviewer) Prepare(_ context.Context, i *tracker.Item) (*reviews.Target, error) {
	return &reviews.Target{URL: i.MR, Repo: i.Repo, Worktree: f.dir, Head: f.head, Base: f.head, Target: "main"}, nil
}

func (f *fakeReviewer) Dir(*tracker.Item) string { return f.dir }

func (f *fakeReviewer) Remove(_ context.Context, i *tracker.Item) error {
	f.removed = append(f.removed, i.ID)

	return nil
}

func (f *fakeReviewer) Post(_ context.Context, _ *tracker.Item, fs []tracker.Finding, posted func(int) error) error {
	for k := range fs {
		if f.failOnce && k == 1 {
			f.failOnce = false

			return errPost
		}

		f.posted = append(f.posted, fs[k].Text)

		if err := posted(fs[k].N); err != nil {
			return err
		}
	}

	return nil
}

var errPost = errors.New("post refused")

func (f *fakeReviewer) Approve(context.Context, *tracker.Item) error {
	f.approved++

	return nil
}

func (f *fakeReviewer) Approved(context.Context, *tracker.Item) (bool, error) { return f.mine, nil }

func (f *fakeReviewer) RequestChanges(context.Context, *tracker.Item) error {
	f.changes++

	return nil
}

func (f *fakeReviewer) Replies(_ context.Context, _, _, since string) (notes []string, newest string, err error) {
	return nil, since, nil
}

func reviewRunner(t *testing.T, level string) (*Runner, *fakeSessions, *fakeReviewer) {
	t.Helper()

	r, f, root := newRunner(t)
	fr := &fakeReviewer{dir: root, head: git(t, root, "rev-parse", "HEAD")}
	stub(r).reviewer, r.Running().Slots[tracker.KindReview] = fr, 2
	stub(r).match = func(context.Context, *tracker.Item) (string, bool) { return level, true }
	f.answers[tracker.RoleEditor] = editorWith(f, func(s string) string { return s })

	return r, f, fr
}

var (
	editedFinding = regexp.MustCompile("(?s)(\\d+)\\. \\[[^\\]]*\\] [^\\n]*\\ntext:\\n```\\n(.*?)\\n```")
	editedReply   = regexp.MustCompile("(?s)The reply to rewrite:\\n```\\n(.*?)\\n```")
)

// editorWith answers an edit step with each numbered finding's text through rewrite, an answer-edit step with the reply.
func editorWith(f *fakeSessions, rewrite func(string) string) func(string) (answer, func()) {
	return func(string) (answer, func()) {
		prompts := f.prompts[tracker.RoleEditor]
		prompt := prompts[len(prompts)-1]
		written := tracker.Output{Report: "written"}
		a := answer{Output: written, Result: tracker.ResDone}

		if m := editedReply.FindStringSubmatch(prompt); m != nil {
			a.Texts = []tracker.Rewrite{{N: 1, Text: rewrite(m[1])}}

			return a, nil
		}

		for _, m := range editedFinding.FindAllStringSubmatch(prompt, -1) {
			n, _ := strconv.Atoi(m[1])
			a.Texts = append(a.Texts, tracker.Rewrite{N: n, Text: rewrite(m[2])})
		}

		return a, nil
	}
}

func fileReview(t *testing.T, r *Runner, n int, head string) int64 {
	t.Helper()

	return pollReview(t, r, n, head, false, "success")
}

// pollReview is one poll that lists MR n at head with its draft flag and head pipeline.
func pollReview(t *testing.T, r *Runner, n int, head string, draft bool, pipeline string) int64 {
	t.Helper()

	id, _, err := r.t.UpsertReview(t.Context(), &tracker.MRReview{MR: fmt.Sprintf("https://h/g/svc/-/merge_requests/%d", n),
		Repo: "g/svc", Branch: "feat", Title: fmt.Sprintf("MR %d", n), Author: "ann", Head: head, Draft: draft, Pipeline: pipeline})
	noErr(t, err)

	return id
}

// mrReview answers a review in mode mr with the findings, every other check covered.
func mrReview(fs ...contract.Finding) answer {
	a := answer{Result: contract.VerdictNeedWork}
	a.Report, a.Findings = "read it", fs

	for _, c := range contract.Checks(contract.ModeMR) {
		if !slices.ContainsFunc(fs, func(f contract.Finding) bool { return f.Check == c }) {
			a.OK = append(a.OK, contract.OK{Check: c, Read: "the diff"})
		}
	}

	return a
}
