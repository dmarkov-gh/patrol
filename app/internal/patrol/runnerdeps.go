package patrol

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"patrol/internal/bus"
	"patrol/internal/checks"
	"patrol/internal/clusters"
	"patrol/internal/cmux"
	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/issueflow"
	"patrol/internal/mrwatch"
	"patrol/internal/partflow"
	"patrol/internal/preview"
	"patrol/internal/repocfg"
	"patrol/internal/reviewflow"
	"patrol/internal/session"
	"patrol/internal/standby"
	"patrol/internal/taskitem"
	"patrol/internal/tracker"
)

// runnerBoard is the board the runner writes its lines to, indented under the job's.
type runnerBoard struct{ p *Patrol }

func (b runnerBoard) Sayf(format string, args ...any) { b.p.board.Sayf("  "+format, args...) }

func (b runnerBoard) SayItemf(item int64, format string, args ...any) {
	b.p.board.SayFor(item, "  "+format, args...)
}

func (b runnerBoard) Errorf(ctx context.Context, key string, item int64, task, format string, args ...any) {
	b.p.board.ErrorfFor(ctx, key, item, task, "  "+format, args...)
}

func (b runnerBoard) Warnf(key string, item int64, task, format string, args ...any) {
	b.p.board.WarnfFor(key, item, task, "  "+format, args...)
}

func (b runnerBoard) Tell(ctx context.Context, leader, text string, about bus.Topic) {
	b.p.tell(ctx, leader, text, about)
}

func (b runnerBoard) NotReady(kind tracker.Kind) string { return b.p.holder(b.p.manifest.OfItem(kind)) }

type runnerGates struct{ p *Patrol }

func (g runnerGates) Paused(ctx context.Context, kind tracker.Kind) bool {
	return g.p.intakePaused(ctx, kind)
}
func (g runnerGates) Live(kind tracker.Kind) bool  { return g.p.live(g.p.manifest.OfItem(kind)) }
func (g runnerGates) Ready(kind tracker.Kind) bool { return g.p.ready(g.p.manifest.OfItem(kind)) }
func (g runnerGates) Frozen(ctx context.Context, kind tracker.Kind) bool {
	return g.p.intakeFrozen(ctx, kind)
}
func (g runnerGates) FeatureReady(feature string) bool           { return g.p.gate == nil || g.p.ready(feature) }
func (g runnerGates) RoleProvider(role string) string            { return g.p.manifest.OfRole(role) }
func (g runnerGates) Held(ctx context.Context, task string) bool { return g.p.taskHeld(ctx, task) }
func (g runnerGates) Sketching(ctx context.Context, id int64) bool {
	return g.p.areaChats().Sketching(ctx, id)
}
func (g runnerGates) LeaderBusy(ctx context.Context, leader string) bool {
	return g.p.leaderBusy(ctx, leader)
}
func (g runnerGates) Overload() string { return g.p.overload() }
func (g runnerGates) TaskRun(ctx context.Context, task string) tracker.Run {
	return g.p.taskRun(ctx, task)
}

func (g runnerGates) SetTaskRun(ctx context.Context, task string, run tracker.Run) error {
	return g.p.setTaskRun(ctx, task, run)
}

type runnerPreviews struct{ p *Patrol }

func (v runnerPreviews) Serves() bool { return true }

func (v runnerPreviews) Preview(ctx context.Context, lane string, mainOnly bool) (string, error) {
	return v.p.preview(ctx, lane, mainOnly)
}

func (v runnerPreviews) RunningPage(lane string) string { return v.p.previews.RunningLanePage(lane) }
func (v runnerPreviews) LivePage(lane string) string    { return v.p.previews.LivePage(lane) }

func (v runnerPreviews) StartLive(ctx context.Context, lane string) (string, error) {
	return v.p.previews.StartLivePage(ctx, lane)
}

func (v runnerPreviews) StopLive(ctx context.Context, lane string) error {
	return v.p.previews.StopLivePage(ctx, lane)
}

// LiveAddress is empty where previewStart replaces the previews.
func (v runnerPreviews) LiveAddress(lane string) (string, error) {
	if v.p.previewStart != nil {
		return "", nil
	}

	return v.p.previews.LiveURL(lane)
}

func (v runnerPreviews) LanePage(lane string) (string, error) {
	addr, err := v.p.previews.LanePage(lane)
	if err != nil {
		return "", err
	}

	return "http://" + addr + "/patrol", nil
}

func (v runnerPreviews) Ahead() bool { return true }

// Build builds nothing where previewStart replaces the previews.
func (v runnerPreviews) Build(ctx context.Context, lane string) error {
	if v.p.previewStart != nil {
		return nil
	}

	return v.p.previews.BuildPreview(ctx, lane)
}

func (v runnerPreviews) End(ctx context.Context, lane string, last bool) {
	v.p.endPreview(ctx, lane, last)
}
func (v runnerPreviews) Dump(ctx context.Context) issueflow.DumpStart { return v.p.dumpPreview(ctx) }

func (v runnerPreviews) Sweep(ctx context.Context, lane string, lines []issueflow.PairLine) (issueflow.Sweep, error) {
	return v.p.designSweep(ctx, lane, lines)
}

func (v runnerPreviews) SweepKey() string { return preview.SweepKey() }

type runnerLands struct{ p *Patrol }

func (l runnerLands) LocalRepo() bool { return l.p.tasks != nil }

func (l runnerLands) CommitLocal(ctx context.Context, rels []string, subject string) error {
	return l.p.tasks.CommitLocalFiles(ctx, rels, subject)
}

func (l runnerLands) CheckLocal(rel string, data []byte) error {
	if rel != repocfg.EntriesFile {
		return nil
	}

	_, err := repocfg.ParseEntries(data)

	return err
}

func (l runnerLands) Check(ctx context.Context, issue int64, wt string) error {
	return l.p.landCheck(ctx, issue, wt)
}

func (l runnerLands) Names(ctx context.Context, mode, arg string) error {
	return l.p.landNames(ctx, mode, arg)
}
func (l runnerLands) Landed(ctx context.Context, issue int64) { l.p.issueLanded(ctx, issue) }

func (l runnerLands) MainChanged(ctx context.Context, issue int64, changed []string, reload bool) {
	l.p.landedChanges(ctx, issue, changed, reload)
}

func (l runnerLands) ReloadPending() bool                             { return l.p.reloadAwaited() }
func (l runnerLands) Hot(ctx context.Context) bool                    { return l.p.machineHot(ctx) }
func (l runnerLands) Built(ctx context.Context, i *tracker.Item) bool { return l.p.runsLanded(ctx, i) }

func (l runnerLands) GateReplay(ctx context.Context, _ int64, wt string, changed []string) (tracker.GateReplay, error) {
	return l.p.gateReplay(ctx, wt, changed)
}

func (l runnerLands) AcceptsConfig(ctx context.Context, _ int64, wt string) (file string, accepted bool, err error) {
	return l.p.acceptsConfig(ctx, wt)
}

type runnerAsks struct{ p *Patrol }

func (a runnerAsks) StepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error) {
	return a.p.openStepAsks(ctx, item)
}

func (a runnerAsks) FiledAsks(ctx context.Context, item int64) ([]tracker.FiledAsk, error) {
	return a.p.filedStepAsks(ctx, item)
}

func (a runnerAsks) FileStepAsk(ctx context.Context, item, run int64, s *tracker.StepAsk) (int64, error) {
	return a.p.fileStepAsk(ctx, item, run, s)
}

func (a runnerAsks) CheckStepAsk(ctx context.Context, item int64, step string, s *tracker.StepAsk) error {
	return a.p.checkStepAsk(ctx, item, step, s)
}

func (a runnerAsks) DropOverturned(ctx context.Context, item int64) ([]int64, error) {
	return a.p.dropOverturned(ctx, item, false)
}

func (a runnerAsks) ArmChecks(ctx context.Context, item int64) error {
	return a.p.areaRuns().ArmLanded(ctx, item)
}

func (a runnerAsks) ArmBound(ctx context.Context, item int64, bind string) error {
	return a.p.areaRuns().ArmBound(ctx, item, bind)
}

func (a runnerAsks) AskOff(ctx context.Context, agent, step string, i *tracker.Item, off *tracker.AskOff) error {
	return a.p.stepAskOff(ctx, agent, step, i, off)
}

func (a runnerAsks) Instruct(ctx context.Context, agent, source, target string, repos []string, text, detail string) error {
	return a.p.stepInstruct(ctx, agent, source, target, repos, text, detail)
}

func (a runnerAsks) Route(ctx context.Context, agent, source, repo, text, detail string) (int64, error) {
	return a.p.stepRoute(ctx, agent, source, repo, text, detail)
}

func (a runnerAsks) Proposable(agent string) []string { return a.p.proposableIDs(agent) }

func (a runnerAsks) Instructions(ctx context.Context, agent, step string, i *tracker.Item) string {
	return a.p.stepInstructions(ctx, agent, step, i)
}

type runnerSteps struct{ p *Patrol }

func (s runnerSteps) StepProfile(ctx context.Context, i *tracker.Item) string {
	return s.p.analysisProfile(ctx, i)
}

func (s runnerSteps) NPMCI(ctx context.Context, ui string) error { return s.p.npmCI(ctx, ui) }
func (s runnerSteps) Wake()                                      { s.p.stepExited() }
func (s runnerSteps) Alive(ss *session.Session) bool             { return s.p.stepAlive(ss) }

func (s runnerSteps) LongBuildWait(name string, now time.Time) (time.Duration, bool) {
	return devkube.LongBuildWait(filepath.Join(s.p.paths.Work, "shared", "make"), name, now)
}

func (s runnerSteps) UsesDocker(repo, worktree string) bool {
	if s.p.gate == nil {
		return false
	}

	targets := slices.Clone(s.p.gate.TargetsOf(repo))

	// an unreadable entries file leaves the targets to answer; the checks step reports it
	entries, _ := s.p.repoChecks(repo)

	for _, c := range entries {
		argv, ok := repocfg.RunCommand(c)
		if !ok {
			continue
		}

		switch argv[0] {
		case "docker", "docker-compose":
			return true
		case "make":
			targets = append(targets, argv[1:]...)
		}
	}

	return containers.Uses(s.p.containers, worktree, targets)
}

func (s runnerSteps) DockerWaits(repo string) bool { return s.p.gate == nil || s.p.standby.Waits(repo) }
func (s runnerSteps) Texts() flow.Texts            { return s.p.draftTexts() }

func (s runnerSteps) DockerUp(ctx context.Context) error {
	fs, docker := s.p.Features(), s.p.manifest.OfRole(features.RoleRuntime)

	return standby.Wake(ctx, &standby.WakeOptions{
		Feature: docker,
		Unit: func(name string) standby.Unit {
			f := fs[name]

			return standby.Unit{Needs: f.Needs, Ready: f.Ready, Power: f.Power}
		},
		Off:   s.p.switchedBy(docker) != "",
		Store: standby.NewStore(s.p.db), Registry: checks.NewRegistry(s.p.checks, s.p.paths.Root),
		Kick: func() { s.p.RunNow(dispatch.JobPower) },
	})
}

// partKube is the kind cluster of the gate's contexts.
type partKube struct{ p *Patrol }

func (k partKube) Context() (string, error) {
	cluster, err := clusters.Name(k.p.cluster, k.p.gate.Contexts)

	return "kind-" + cluster, err
}

func (k partKube) Namespace(ctx context.Context, kctx, ns string) (devkube.NamespaceState, error) {
	return namespaceState(ctx, kctx, ns)
}

func (k partKube) LeaseStale(ctx context.Context) (judge func(devkube.Lease) string, stages map[string]string, err error) {
	return k.p.leaseJudge(ctx)
}

type partRepos struct{ p *Patrol }

func (r partRepos) Deploys(ctx context.Context, repo string) (deploys, known bool) {
	return r.p.deploys(ctx, repo)
}

func (r partRepos) Targets(repo string) []string {
	if r.p.gate == nil {
		return nil
	}

	return r.p.gate.Repositories.Of(repo).Make.Targets
}

func (r partRepos) Checks(repo string) ([]string, error) { return r.p.repoChecks(repo) }

func (r partRepos) NoReview(repo string) bool { return r.p.noReview(repo) }

func (r partRepos) Reviewers() []string {
	if r.p.gitlab == nil || r.p.tasks == nil {
		return nil
	}

	return r.p.gitlab.ShipReviewers()
}

type reviewMatch struct{ p *Patrol }

func (m reviewMatch) Match(ctx context.Context, i *tracker.Item) (string, bool) {
	return m.p.matchRule(ctx, i)
}

// partDeps are the part flow's reads of patrol; a missing tasks store, forge or gate leaves its no-op.
func (p *Patrol) partDeps() partflow.Deps {
	// Reads p.containers at call time: SetProviders runs after New builds the runner.
	d := partflow.Deps{Worker: partWorker{p}, Repos: partRepos{p},
		RemoveWatch: func(h *devkube.Host) ([]string, error) { return containers.RemoveArgv(p.containers, h) }}

	if p.tasks != nil {
		d.Worktrees, d.Lost = p.tasks, p.lostChanges
	}

	if p.tasks != nil && p.gitlab != nil {
		d.Forge = forge{tasks: p.tasks, gitlab: p.gitlab, pushed: p.rebasePushed, title: p.board.MRTitle,
			pipeline: p.mrPipeline, retried: mrwatch.NewRepository(p.db).Retried}
	}

	if p.gate != nil {
		d.MakeTargets, d.MakeAfterReview = p.gate.MakeTargets, p.gate.MakeAfterReview
		d.MakeOutputs, d.MakeFixes = p.gate.MakeOutputs, p.gate.MakeFixes
		d.Kube = partKube{p}
	}

	if p.db != nil && p.tasks != nil {
		d.Leases, d.Devkube = devkube.NewLeases(p.db, p.devkube), p.devkube
	}

	return d
}

// lostChanges files text on the part's task and, when newly filed, tells its planner and the user.
func (p *Patrol) lostChanges(ctx context.Context, i *tracker.Item, text string) error {
	items, err := p.tasks.Items(ctx, i.Task)
	if err != nil {
		return err
	}

	line := "Planner: " + text

	if slices.ContainsFunc(items, func(x taskitem.Item) bool { return x.State == taskitem.StateOpen && x.Text == line }) {
		return nil
	}

	if _, err := p.tasks.AddItem(ctx, i.Task, &taskitem.Item{Text: line}); err != nil {
		return err
	}

	// a retry would find the item and skip both, so a failed message only shows on the board
	if _, err := p.sessions.Say(ctx, i.Task, patrolName, text); err != nil {
		p.board.ErrorfFor(ctx, "lost-changes", i.ID, i.Task, "%s: tell the planner: %v", i.Task, err)
	}

	_ = cmux.Notify(ctx, patrolName, i.Task, text, "")

	return nil
}

func (p *Patrol) reviewDeps() reviewflow.Deps {
	d := reviewflow.Deps{Match: reviewMatch{p}}

	if p.reviews != nil {
		d.Reviewer = p.reviews
	}

	return d
}
