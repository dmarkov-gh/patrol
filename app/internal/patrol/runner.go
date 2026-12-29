package patrol

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/areamsg"
	"patrol/internal/boardhealth"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/queue"
	"patrol/internal/repocfg"
	"patrol/internal/selfrelease"
	"patrol/internal/session"
	"patrol/internal/tracker"
	build "patrol/internal/version"
	"patrol/internal/web"
)

// newRunner is the item runner on patrol's sessions, board, previews and task worktrees.
// stepInstructions is the instructions agent reads at step of item i.
func (p *Patrol) stepInstructions(ctx context.Context, agent, step string, i *tracker.Item) string {
	list, over, err := p.instructions.For(ctx, stepReader(agent, step, i))
	if err != nil {
		p.board.Errorf(ctx, "step-instructions", "  instructions for %s: %v", agent, err)
	}

	return instruction.Block(list, instruction.WayStep) + instruction.Over(over) + p.proposalBlock(ctx, agent, step, i)
}

// askedMax is the most lines of the index of what a repo was already asked.
const askedMax = 10

// proposalBlock tells a part's code step or a part or MR review the targets its agent may propose into, and what its repo was
// already asked.
func (p *Patrol) proposalBlock(ctx context.Context, agent, step string, i *tracker.Item) string {
	partCode := i.Kind == tracker.KindPart && step == tracker.StepCode
	review := step == tracker.StepReview && (i.Kind == tracker.KindPart || i.Kind == tracker.KindReview)
	targets := p.instructions.Proposable(agent)

	if !partCode && !review || len(targets) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("Targets of `instructions` you may propose into, with `repos` as each needs it:\n")

	for k := range targets {
		fmt.Fprintf(&b, "- `%s` (repos %s): %s\n", targets[k].ID, targets[k].Repos, targets[k].Does)
	}

	if i.Repo != "" {
		asked, err := p.instructions.Asked(ctx, []string{i.Repo}, askedMax)
		if err != nil {
			p.board.Errorf(ctx, "step-instructions", "  asked in %s: %v", i.Repo, err)
		}

		b.WriteString(instruction.AskedBlock(asked))
	}

	if review && i.Kind == tracker.KindPart {
		b.WriteString(p.filedFrom(ctx, i.ID))
	}

	return b.String()
}

// proposableIDs are the ids of the targets agent may propose into.
func (p *Patrol) proposableIDs(agent string) []string {
	if p.instructions == nil {
		return nil
	}

	list := p.instructions.Proposable(agent)
	ids := make([]string, len(list))

	for i := range list {
		ids[i] = list[i].ID
	}

	return ids
}

func stepLimits(steps map[string]leader.StepLimit) map[string]int {
	out := make(map[string]int, len(steps))
	for step, l := range steps {
		out[step] = l.Parallel
	}

	return out
}

// limitsOf are the limits the issues section and the leaders' settings give the runner.
func limitsOf(levels *queue.Config, l *leader.Config) *engine.Running {
	return &engine.Running{
		Slots: map[tracker.Kind]int{tracker.KindIssue: levels.Slots(), tracker.KindPart: l.Foreman.PartParallel,
			tracker.KindReview: l.Inspector.Slots},
		StepLimits: map[tracker.Kind]map[string]int{tracker.KindPart: stepLimits(l.Foreman.Steps),
			tracker.KindReview: stepLimits(l.Inspector.Steps)},
		Levels: levels,
	}
}

func (p *Patrol) newRunner() *issueflow.Runner {
	limits := limitsOf(p.levels(), &p.cfg.Leaders)
	c := &issueflow.Config{
		Board: runnerBoard{p}, Gates: runnerGates{p}, Previews: runnerPreviews{p}, Lands: runnerLands{p},
		Asks: runnerAsks{p}, Steps: runnerSteps{p}, Part: p.partDeps(), Review: p.reviewDeps(),
		LaneHost:    preview.LaneHost{Work: p.paths.Work},
		Pulls:       runnerPulls{root: p.paths.Root, run: selfrelease.GH},
		PageFormat:  pageFormat(),
		Tunables:    p.runnerTunables(),
		StepTimeout: p.cfg.Sessions.StepTimeout,
		ChecksIdle:  p.cfg.Sessions.ChecksIdle,
		ContextSave: p.cfg.Sessions.ContextSave,
		Limits:      p.cfg.Flow.For(tracker.KindIssue),
		PartLimits:  p.cfg.Flow.For(tracker.KindPart),
		Slots:       limits.Slots,
		Levels:      limits.Levels,
		StepLimits:  limits.StepLimits,
		LayoutRules: p.cfg.LayoutRules,
		Figures: func(ctx context.Context) (string, error) {
			return boardhealth.FigureLines(ctx, p.readDB(), time.Now())
		},
	}

	p.laneRules(c)

	return issueflow.Build(p.paths, p.tracker, p.sessions, c)
}

// repoChecks reads the entries file on each call, so an edit applies without a reload.
func (p *Patrol) repoChecks(repo string) ([]string, error) {
	entries, err := repocfg.LoadEntries(p.entriesPath())
	if err != nil {
		return nil, fmt.Errorf("checks of %s: %w", repo, err)
	}

	e, _ := entries.Of(repo)

	return e.Checks, nil
}

// stepReader is agent at step of item i, in the repo of a part or a review.
func stepReader(agent, step string, i *tracker.Item) *instruction.Reader {
	r := &instruction.Reader{Agent: agent, Kind: i.Kind, Step: step}
	if i.Kind != tracker.KindIssue && i.Repo != "" {
		r.Repos = []string{i.Repo}
	}

	return r
}

// filedStepAsks are the issue's filed asks and checks, open and settled.
func (p *Patrol) filedStepAsks(ctx context.Context, item int64) ([]tracker.FiledAsk, error) {
	return p.areaRuns().StepAsksOfItem(ctx, item)
}

// OpenStepAsks is the open step asks source of a runner built outside the loop.
func (p *Patrol) OpenStepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error) {
	return p.openStepAsks(ctx, item)
}

// openStepAsks are the issue's open asks and checks, each bound to a step of its flow.
func (p *Patrol) openStepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error) {
	list, err := p.areaRuns().OpenAsksOfItem(ctx, item)
	if err != nil {
		return nil, err
	}

	checks, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	if err != nil {
		return nil, err
	}

	out := make([]tracker.StepAsk, 0, len(list)+len(checks))
	for k := range list {
		out = append(out, tracker.StepAsk{ID: list[k].ID, Text: list[k].Text, Command: list[k].Command, Dir: list[k].Dir, Bind: list[k].Bind})
	}

	for k := range checks {
		c := &checks[k]
		out = append(out, tracker.StepAsk{ID: c.ID, Text: c.Text, Command: c.Command, Dir: c.Dir, Bind: c.Bind, Delay: c.Delay,
			On: c.On, Agent: c.Agent})
	}

	return out, nil
}

// dropOverturned closes the open asks and checks of lines an earlier groom card filed and the latest one does not;
// replacedOnly keeps those on a bind the latest card files no line on.
func (p *Patrol) dropOverturned(ctx context.Context, item int64, replacedOnly bool) ([]int64, error) {
	docs, err := p.tracker.Docs(ctx, item, tracker.DocGroom)
	if err != nil || len(docs) < 2 {
		return nil, err
	}

	var was, now []tracker.StepAsk

	for i := range docs {
		var g tracker.Groom
		if err := json.Unmarshal(docs[i].Body, &g); err != nil {
			return nil, fmt.Errorf("groom %d of #%d: %w", docs[i].Version, item, err)
		}

		if i == len(docs)-1 {
			now = g.StepAsks
		} else {
			was = append(was, g.StepAsks...)
		}
	}

	if replacedOnly {
		was = slices.DeleteFunc(was, func(w tracker.StepAsk) bool {
			return !slices.ContainsFunc(now, func(n tracker.StepAsk) bool { return n.Bind == w.Bind })
		})
	}

	return p.areaRuns().DropOverturned(ctx, item, was, now)
}

// armReload closes what the landed issues' later cards replaced, then arms their after:reload checks.
func (p *Patrol) armReload(ctx context.Context) error {
	items, err := p.tracker.List(ctx, tracker.Filter{States: []tracker.State{tracker.StateLanded}})
	errs := []error{err}

	for i := range items {
		ids, derr := p.dropOverturned(ctx, items[i].ID, true)
		errs = append(errs, derr)

		if len(ids) > 0 {
			p.board.Sayf("#%d: closed the asks and checks its newer card no longer files: %v", items[i].ID, ids)
		}
	}

	return errors.Join(append(errs, p.areaRuns().ArmReload(ctx))...)
}

// fileStepAsk keeps an ask a step or an approval files, an after:* or an agent's one as a check, and returns it; a
// duplicate returns 0, a check's new text by then added to the open one, except an approval's.
func (p *Patrol) fileStepAsk(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error) {
	var (
		id  int64
		err error
	)

	routed := p.routeStepAsk(ctx, item, a)
	a = &routed

	if tracker.IsAfter(a.Bind) || a.Agent != "" {
		id, err = p.areaRuns().AddItemCheck(ctx, item, run, cmp.Or(a.Agent, p.checkerOf(ctx, item)), a)
	} else {
		id, err = p.areaRuns().AddItemAsk(ctx, item, run, a)
	}

	if errors.Is(err, area.ErrDuplicateAsk) {
		return 0, nil
	}

	return id, err
}

// checkStepAsk refuses what fileStepAsk would, and a plan step's page look when a design step runs; it writes nothing.
func (p *Patrol) checkStepAsk(ctx context.Context, item int64, step string, a *tracker.StepAsk) error {
	routed := p.routeStepAsk(ctx, item, a)
	a = &routed

	agent := tracker.RoleSteward
	if tracker.IsAfter(a.Bind) || a.Agent != "" {
		agent = cmp.Or(a.Agent, p.checkerOf(ctx, item))
	}

	design := false
	if i, err := p.tracker.Get(ctx, item); err == nil && step == tracker.StepPlan {
		design = i.Shape.Design != "" && i.Shape.Design != tracker.DesignNone
	}

	return p.areaRuns().CheckStepAsk(ctx, item, agent, a, design)
}

// routeStepAsk gives a before:* ask that only runs a command to the checker, else the steward, when its run may run it.
func (p *Patrol) routeStepAsk(ctx context.Context, item int64, a *tracker.StepAsk) tracker.StepAsk {
	out := *a
	if p.commandAgentRun == nil || !strings.HasPrefix(a.Bind, "before:") || a.Agent != "" || a.Look || a.URL != "" ||
		len(a.Shots) > 0 || a.Approval {
		return out
	}

	for _, agent := range []string{p.checkerOf(ctx, item), tracker.RoleSteward} {
		if p.commandAgentRun(agent, a.Command) {
			out.Agent = agent

			break
		}
	}

	return out
}

// checkerOf is the area agent that filed the issue, else the steward.
func (p *Patrol) checkerOf(ctx context.Context, item int64) string {
	i, err := p.tracker.Get(ctx, item)
	if err != nil {
		return tracker.RoleSteward
	}

	if agent, ok := strings.CutPrefix(i.Origin, tracker.OriginArea); ok {
		if a, found := p.cfg.Areas.Get(agent); found && a.Rules == "" {
			return agent
		}
	}

	return tracker.RoleSteward
}

// stepAskOff asks the user to turn off the instruction a step of item i names, if it reaches agent at that step.
func (p *Patrol) stepAskOff(ctx context.Context, agent, step string, i *tracker.Item, a *tracker.AskOff) error {
	err := p.askOffBy(ctx, stepReader(agent, step, i), a.Instruction, a.Reason, a.Repo)

	for _, refusal := range []error{instruction.ErrNoInstruction, instruction.ErrNotReader, instruction.ErrNoAskOff,
		instruction.ErrAskState, instruction.ErrNotRepo, instruction.ErrText, instruction.ErrLong} {
		if errors.Is(err, refusal) {
			return issueflow.RefusedAskOff(err)
		}
	}

	return err
}

// askOffBy asks the user to turn off an instruction that reaches r.
func (p *Patrol) askOffBy(ctx context.Context, r *instruction.Reader, id int64, reason, repo string) error {
	if p.instructions == nil {
		return errNoInstructions
	}

	return p.instructions.AskOffBy(ctx, r, id, reason, repo)
}

var errNoInstructions = errors.New("no instructions")

// stepInstruct proposes a step's instruction into target for repos; one whose text is already live or proposed is no error.
func (p *Patrol) stepInstruct(ctx context.Context, agent, source, target string, repos []string, text, detail string) error {
	if p.instructions == nil {
		return errNoInstructions
	}

	_, err := p.instructions.Propose(ctx, agent, text, detail, target, repos, source)
	if errors.Is(err, instruction.ErrSame) {
		return nil
	}

	return err
}

// requestInstructions is the instruction target a part review's routed findings go into.
const requestInstructions = "tasks.request"

// stepRoute proposes a request of repo for a routed finding and returns its id; 0 when its text is already asked.
func (p *Patrol) stepRoute(ctx context.Context, agent, source, repo, text, detail string) (int64, error) {
	if p.instructions == nil {
		return 0, errNoInstructions
	}

	id, err := p.instructions.Propose(ctx, agent, text, detail, requestInstructions, []string{repo}, source)
	if errors.Is(err, instruction.ErrSame) {
		return 0, nil
	}

	return id, err
}

// filedFrom lists the requests filed from the part, whose marks are on other repos than the one already asked of.
func (p *Patrol) filedFrom(ctx context.Context, item int64) string {
	all, err := p.instructions.ListAll(ctx)
	if err != nil {
		p.board.Errorf(ctx, "step-instructions", "  filed from #%d: %v", item, err)
	}

	var b strings.Builder

	for k := range all {
		if all[k].Target == requestInstructions && strings.Contains(all[k].Detail, fmt.Sprintf("From #%d ", item)) {
			b.WriteString(instruction.AskedLine(&all[k]) + "\n")
		}
	}

	if b.Len() == 0 {
		return ""
	}

	return "Requests filed from this part; name one as a routed finding's `instruction`:\n" + b.String()
}

// intakePaused: nothing new is taken while the kind's feature is not ready or its leader's intake is off.
func (p *Patrol) intakePaused(ctx context.Context, kind tracker.Kind) bool {
	return !p.ready(p.manifest.OfItem(kind)) || p.intakeFrozen(ctx, kind)
}

// intakeFrozen: no step of an auto item of kind starts while its leader's intake is off or a land with the reload toggle on waits.
func (p *Patrol) intakeFrozen(ctx context.Context, kind tracker.Kind) bool {
	return p.reloadHolds() || !p.readIntake().On(ctx, tracker.LeaderOf(kind))
}

// taskHeld says the foreman holds the task's new parts; a failed read holds them too.
func (p *Patrol) taskHeld(ctx context.Context, task string) bool {
	if p.tasks == nil {
		return false
	}

	hold, err := p.tasks.Hold(ctx, task)

	return err != nil || hold != ""
}

// taskRun is the user's run of the task; a failed read leaves it to the intake.
func (p *Patrol) taskRun(ctx context.Context, task string) tracker.Run {
	if p.tasks == nil {
		return tracker.RunAuto
	}

	run, err := p.tasks.Run(ctx, task)
	if err != nil {
		return tracker.RunAuto
	}

	return run
}

func (p *Patrol) setTaskRun(ctx context.Context, task string, run tracker.Run) error {
	return p.tasks.SetRun(ctx, task, run, userName)
}

// taskStopped says the user stopped the task; a failed read does not block it.
func (p *Patrol) taskStopped(ctx context.Context, task string) bool {
	return p.taskRun(ctx, task) == tracker.RunStop
}

func (p *Patrol) intake() *leader.Intake { return &leader.Intake{DB: p.db, Now: time.Now} }

// readIntake reads on the read pool, so the board build never waits for the writer.
func (p *Patrol) readIntake() *leader.Intake { return &leader.Intake{DB: p.readDB(), Now: time.Now} }

// setIntake is `intake LEADER on|off`.
func (p *Patrol) setIntake(ctx context.Context, arg string) error {
	who, state, _ := strings.Cut(arg, " ")
	if !leader.IsLeader(who) || state != leader.StateOn && state != leader.StateOff {
		return fmt.Errorf("%s takes LEADER on|off, got %q", dispatch.CmdIntake, arg)
	}

	return p.intake().Set(ctx, who, state == leader.StateOn, userName)
}

// deploys says the repo's service runs on prod, as the board's last look at the envs found it.
func (p *Patrol) deploys(_ context.Context, repo string) (deploys, known bool) {
	if p.kube == nil {
		return false, false
	}

	p.board.View(func(n *dashboard.Board) {
		if n.Running == nil {
			return
		}

		known = true
		deploys = len(n.Running[path.Base(repo)][p.kube.Envs.Prod]) > 0
	})

	return deploys, known
}

// npmCI installs the locked page dependencies, scripts off, before an issue's code or checks step when they are stale.
func (p *Patrol) npmCI(ctx context.Context, ui string) error {
	ctx = proc.Failing(ctx, "npm-ci")

	cmd, err := p.previews.InstallCmd(ctx, ui)
	if err != nil {
		return proc.Report(ctx, fmt.Errorf("npm ci in %s: %w", ui, err))
	}

	if _, err = proc.RunOutput(ctx, "npm ci", cmd); err != nil {
		return fmt.Errorf("npm ci in %s: %w", ui, err)
	}

	return nil
}

// issueLanded writes the land's files.
func (p *Patrol) issueLanded(ctx context.Context, issue int64) {
	p.filesLanded(ctx, issue)
}

// runsLanded says this process runs the issue's landed commit: an ancestor of the build's, or a local/ one landed
// before this start of the build itself.
func (p *Patrol) runsLanded(ctx context.Context, i *tracker.Item) bool {
	if strings.HasPrefix(i.SHA, issueflow.LocalSHAPrefix) {
		at, err := p.tracker.LandedAt(ctx, i.ID)

		return err == nil && at > 0 && p.rolledBack == "" && !p.started.Before(time.Unix(at, 0))
	}

	rev := p.buildRev
	if rev == "" {
		rev, _ = build.Base()
	}

	if rev == "" || i.SHA == "" {
		return false
	}

	key := [2]string{i.SHA, rev}
	if v, hit := p.ancestors.Load(key); hit {
		return v == true
	}

	_, err := proc.Git(ctx, p.paths.Root, "merge-base", "--is-ancestor", i.SHA, rev)
	if err == nil || proc.ExitCode(err) == 1 {
		p.ancestors.Store(key, err == nil)
	}

	return err == nil
}

// landedChanges leaves a reload pending when a land changed reloadPaths; a land with the reload toggle on also holds new work and reloads.
func (p *Patrol) landedChanges(ctx context.Context, issue int64, changed []string, reload bool) {
	if !reload && !slices.ContainsFunc(changed, tracker.NeedsReload) {
		return
	}

	p.markReload(issue, reload)

	if reload {
		p.startExclusive(context.WithoutCancel(ctx), dispatch.CmdReload, "")
	}
}

// markReload records the reload the land of issue left pending, critical when it holds new work, and logs it.
func (p *Patrol) markReload(issue int64, critical bool) {
	var next *web.PendingReload

	for {
		prev := p.pendingReload.Load()
		next = &web.PendingReload{Since: time.Now().Unix(), Issue: issue, Critical: critical}

		if prev != nil {
			next.Since, next.Critical = prev.Since, critical || prev.Critical
		}

		if p.pendingReload.CompareAndSwap(prev, next) {
			break
		}
	}

	p.reloadFailed.Store(false)
	p.staleAt.Store(0)
	p.board.Update(func(n *dashboard.Board) { n.Reload = next })

	line := "reload pending: database migrated past this build"
	if issue != 0 {
		line = fmt.Sprintf("reload pending: #%d changed %s", issue, strings.Join(reloadPaths(), "/"))
	}

	if next.Critical {
		line += "; holding new work until the reload"
	}

	p.board.Sayf("%s", line)
}

// softenReload lifts the hold of a reload that did not run, unless a schema reload is pending; the Update button stays.
func (p *Patrol) softenReload() {
	if p.schemaPending() {
		return
	}

	for {
		prev := p.pendingReload.Load()
		if prev == nil || !prev.Critical {
			return
		}

		next := *prev
		next.Critical = false

		if p.pendingReload.CompareAndSwap(prev, &next) {
			p.board.Update(func(n *dashboard.Board) { n.Reload = &next })

			return
		}
	}
}

// reloadHolds says a land with the reload toggle on waits for its reload, so no new work starts.
func (p *Patrol) reloadHolds() bool {
	pr := p.pendingReload.Load()

	return pr != nil && pr.Critical
}

// reloadAwaited says a pending reload is still expected to run: the last one has not failed.
func (p *Patrol) reloadAwaited() bool {
	return p.pendingReload.Load() != nil && !p.reloadFailed.Load()
}

// tell queues a message for the leader agent; a user comment owes an answer, a notice ending as flow's Notice constants
// starts no run and waits for the next one, any other text owes only a read; about is the item or task it concerns.
func (p *Patrol) tell(ctx context.Context, to, text string, about bus.Topic) {
	var expects []bus.Expects

	switch {
	case areamsg.UserComment.MatchString(text):
		expects = append(expects, bus.ExpectsAnswer)
	case strings.HasSuffix(text, flow.NoticeNoRollout), strings.HasSuffix(text, flow.NoticeNothingToDecide):
		expects = append(expects, bus.ExpectsNone)
	}

	m := &tracker.Unsent{Kind: tracker.UnsentTell, To: to, Text: text, Item: about.Item, Task: about.Task, Step: about.Step}
	for _, e := range expects {
		m.Expects = append(m.Expects, string(e))
	}

	if p.queueTell(ctx, m) {
		p.dropUnsent(ctx, m)

		return
	}

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resendTimeout)
	defer cancel()

	if err := p.tracker.AddUnsent(sctx, m); err != nil {
		p.board.Errorf(ctx, "say", "  %s: keep unsent: %v", to, err)
	}
}

// resendTells queues the messages tell could not, in order, up to the first that fails again.
func (p *Patrol) resendTells(ctx context.Context) {
	pending, err := p.tracker.Unsent(ctx, tracker.UnsentTell)
	if err != nil {
		p.board.Errorf(ctx, "say", "  resend: %v", err)

		return
	}

	for i := range pending {
		if !p.queueTell(ctx, &pending[i]) {
			return
		}

		p.dropUnsent(ctx, &pending[i])
	}
}

// queueTell queues m unless it already waits, logging a failure.
func (p *Patrol) queueTell(ctx context.Context, m *tracker.Unsent) bool {
	expects := make([]bus.Expects, 0, len(m.Expects))
	for _, e := range m.Expects {
		expects = append(expects, bus.Expects(e))
	}

	about := bus.Topic{Item: m.Item, Task: m.Task, Step: m.Step}

	_, err := p.areaRuns().SayOnce(ctx, m.To, patrolName, m.Text, about, expects...)
	if err != nil {
		p.board.Errorf(ctx, "say", "  %s: say: %v", m.To, err)
	}

	return err == nil
}

func (p *Patrol) dropUnsent(ctx context.Context, m *tracker.Unsent) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resendTimeout)
	defer cancel()

	if err := p.tracker.DropUnsent(sctx, m); err != nil {
		p.board.Errorf(ctx, "say", "  %s: drop unsent: %v", m.To, err)
	}
}

// leaderBusy says the leader agent has a queued message or a run open.
func (p *Patrol) leaderBusy(ctx context.Context, agent string) bool {
	queued, running := p.areaLoad(ctx, agent)

	return queued > 0 || running
}

// stepExited has the items job run now, so the next step starts at once.
func (p *Patrol) stepExited() {
	if p.sched != nil {
		_ = p.sched.RunNow(dispatch.JobItemSteps)
	}
}

func (p *Patrol) stepAlive(s *session.Session) bool {
	if p.alive != nil {
		return p.alive(s)
	}

	return s.Alive()
}

// preview serves main's page beside the lane's, or main's alone, and names them for the designer. Main's page alone is
// as of the lane's base for a mockup, the running build's without a lane.
func (p *Patrol) preview(ctx context.Context, lane string, mainOnly bool) (string, error) {
	if !mainOnly || p.previewStart != nil {
		after, before, err := p.pages(ctx, lane)
		if err != nil {
			return "", err
		}

		return previewLines(after, before, mainOnly), nil
	}

	if err := p.previews.NewPreviewEpoch(); err != nil {
		return "", err
	}

	serve := p.mainPage
	if lane != "" {
		serve = p.basePage
	}

	before, err := serve(ctx, lane)

	return previewLines("", before, true), err
}

// pages serves main's page and the lane's, and returns their addresses.
func (p *Patrol) pages(ctx context.Context, lane string) (after, before string, err error) {
	if eerr := p.previews.NewPreviewEpoch(); eerr != nil {
		return "", "", eerr
	}

	if p.previewStart != nil {
		return p.previewStart(ctx, lane, true)
	}

	if before, err = p.basePage(ctx, lane); err != nil {
		return "", "", err
	}

	after, err = p.previews.StartStepPreview(ctx, lane)
	if err != nil {
		return "", "", err
	}

	return after, before, nil
}

// mainPage serves main's page beside the live one.
func (p *Patrol) mainPage(ctx context.Context, lane string) (string, error) {
	// A death of main's page is read before StartBeside overwrites its log.
	p.previews.ForgetEndedPreviews(lane)
	p.reportEndedPreviews(ctx, lane)

	bin, err := p.previewBinary(ctx)
	if err != nil {
		return "", err
	}

	return p.previews.StartBeside(ctx, bin)
}

// basePage serves main's page as of the lane's merge-base with main, which the lane's diff is taken against.
func (p *Patrol) basePage(ctx context.Context, lane string) (string, error) {
	p.previews.ForgetEndedPreviews(lane)
	p.reportEndedPreviews(ctx, lane)

	rev, err := proc.Git(ctx, p.previews.Worktree(lane), "merge-base", "refs/heads/main", "HEAD")
	if err != nil {
		return "", fmt.Errorf("base of lane %s: %w", lane, err)
	}

	if url := p.previews.BasePreview(lane, rev); url != "" {
		if pageAnswers(ctx, url) {
			return url, nil
		}

		p.board.Sayf("  main's page of lane %s does not answer: starting it again", lane)
	}

	// Held until the page serves, so no other lane renames its rev over the binary meanwhile.
	p.buildMu.Lock()
	defer p.buildMu.Unlock()

	bin, err := p.baseBinary(ctx, rev)
	if err != nil {
		return "", err
	}

	// A holder that ignores SIGTERM keeps the slot until ctx ends.
	ctx, cancel := context.WithTimeout(ctx, baseStartTimeout)
	defer cancel()

	return p.previews.StartBasePreview(ctx, lane, rev, bin)
}

const (
	baseStartTimeout  = time.Minute
	pageAnswerTimeout = 5 * time.Second
)

// pageAnswers says url gives any HTTP response in time.
func pageAnswers(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, pageAnswerTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return false
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}

	_ = resp.Body.Close()

	return true
}

// pageFormat is the designer's line naming main's page, ADDR standing for host:port.
func pageFormat() string { return previewLines("", web.PageURL("ADDR"), true) }

func previewLines(after, before string, mainOnly bool) string {
	if mainOnly {
		return fmt.Sprintf("Main's page as it is: %s\n", before)
	}

	return fmt.Sprintf("The page after the change: %s\nMain's page before it: %s\n", after, before)
}

// dumpPreview dumps the live board; what it returns writes the dump into dir and serves the lane's page on it. A failure
// leaves the fixture page and says so.
func (p *Patrol) dumpPreview(ctx context.Context) issueflow.DumpStart {
	d, derr := p.buildDump(ctx)

	return func(ctx context.Context, lane, dir string) string {
		if derr != nil {
			return noDumpPage(derr)
		}

		file, err := p.writeDump(dir, d)
		if err != nil {
			return noDumpPage(err)
		}

		url, err := p.startDumpLane(ctx, lane, file)
		if err != nil {
			return noDumpPage(err)
		}

		return fmt.Sprintf("The page on a fresh dump of the live board: %s (dump: %s). The URL carries a one-time key: open it "+
			"as is, first, in the browser REPL; the page then stays open in that browser for the rest of the step. The fixture "+
			"page above stays for armed, empty groups, errors and `asks you`.\n", url, file)
	}
}

func (p *Patrol) startDumpLane(ctx context.Context, lane, dump string) (string, error) {
	if p.dumpLaneStart != nil {
		return p.dumpLaneStart(ctx, lane, dump)
	}

	return p.previews.StartDumpPreview(ctx, lane, dump)
}

func noDumpPage(err error) string {
	if errors.Is(err, preview.ErrDumpUnfit) {
		return fmt.Sprintf("No dump page: %v. Update the worktree's base onto main, unless the change itself alters the dump's "+
			"shape; walk the fixture page only.\n", err)
	}

	return fmt.Sprintf("No dump page: %v; walk the fixture page only.\n", err)
}

// endPreview stops the lane's preview, and main's too when no other design or mockup step still shows it.
func (p *Patrol) endPreview(ctx context.Context, lane string, last bool) {
	if p.previewStop != nil {
		p.previewStop(ctx, lane, last)

		return
	}

	if err := p.previews.StopLane(ctx, lane, io.Discard); err != nil {
		p.board.Errorf(ctx, "stop-preview", "  steward: stop preview of %s: %v", lane, err)
	}

	if last {
		if err := preview.StopBeside(ctx, p.paths.Work, io.Discard); err != nil {
			p.board.Errorf(ctx, "stop-main-preview", "  steward: stop main's preview: %v", err)
		}
	}

	p.reportEndedPreviews(ctx, lane)
}

// reportEndedPreviews journals each preview of the lane, main's included, that ended on its own.
func (p *Patrol) reportEndedPreviews(ctx context.Context, lane string) {
	for _, e := range p.previews.EndedPreviews(lane) {
		p.board.Errorf(ctx, "preview-ended", "  steward: %s: %s preview ended on its own: %s; log %s", lane, e.Name, e.Reason, e.Log)
	}
}

// runnerTunables are the runner's waits and caps in effect.
func (p *Patrol) runnerTunables() issueflow.Tunables {
	t := &p.cfg.Tuning

	return issueflow.Tunables{ShipTimeout: t.ShipTimeout, PreviewBuildTimeout: t.PreviewBuildTimeout, IdleAfter: t.IdleAfter,
		LandRetryFirst: t.LandRetryFirst, LandRetryMax: t.LandRetryMax, LocalGitTimeout: t.LocalGitTimeout, LimitGrace: t.LimitGrace,
		FullOutputBytes: t.FullOutputBytes, LocalPatchCap: t.LocalPatchCap}
}
