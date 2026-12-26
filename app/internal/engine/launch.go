package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"time"

	"patrol/internal/claude"
	"patrol/internal/cmux"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// Launch is what the item's flow adds to a step's launch.
type Launch struct {
	// Prompt is what the step's agent reads first.
	Prompt func(ctx context.Context, st *tracker.Step, i *tracker.Item) (string, error)
	// Argv is the step's claude argv under the role's sandbox settings.
	Argv func(ctx context.Context, kind tracker.Kind, st *tracker.Step, settings string) ([]string, error)
	// Prepare readies the step before its prompt; nil: the engine's Prepare.
	Prepare func(ctx context.Context, st *tracker.Step, i *tracker.Item) error
	// Session is the session the step runs as; nil: the engine's StepSession with no CPU cap.
	Session func(ctx context.Context, st *tracker.Step, i *tracker.Item, cwd string) (*session.Session, error)
}

// Start is what the item's flow adds to a step's start.
type Start struct {
	// Launch starts the step's session with the prompt's extra lines.
	Launch func(ctx context.Context, st *tracker.Step, extra string) error
	// Begun adds extra lines once the step's row exists; nil adds none.
	Begun func(ctx context.Context, st *tracker.Step) string
	// Failed undoes the flow's start work when the row or the launch fails; nil undoes none.
	Failed func(ctx context.Context, st *tracker.Step)
}

// StartStep starts the step d names on the item at its tier, ending it when its launch fails.
func (r *Engine) StartStep(ctx context.Context, i *tracker.Item, d *flow.Decision, extra string, s *Start) error {
	id := i.ID

	cfg := r.sessions.Models().AgentProfile(d.Role).Model
	tier := tracker.Tier{Model: cmp.Or(d.Tier.Model, cfg.Model), Effort: cmp.Or(d.Tier.Effort, cfg.Effort)}

	for _, m := range d.Moved {
		r.Note(ctx, id, flow.MovedNote(m))
	}

	failed := func(st *tracker.Step) {
		if s.Failed != nil {
			s.Failed(context.WithoutCancel(ctx), st)
		}
	}

	st, err := r.t.StartStep(ctx, id, d.Step, d.Role, tier)
	if err != nil {
		failed(&tracker.Step{Item: id, Step: d.Step})

		return err
	}

	if s.Begun != nil {
		extra += s.Begun(ctx, &st)
	}

	if lerr := s.Launch(ctx, &st, extra); lerr != nil {
		err = r.EndUnlaunched(ctx, st.ID, lerr)
		failed(&st)

		return err
	}

	r.Sayf("%s: #%d %s round %d started", tracker.LeaderOf(i.Kind), id, d.Step, st.Round)

	return nil
}

// LaunchStep starts a claimed step's session in the item's checkout.
func (r *Engine) LaunchStep(ctx context.Context, st *tracker.Step, l *Launch) error {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return err
	}

	co := r.Checkout(i.Kind)

	settings, err := co.Settings(st.Role, st.Item)
	if err != nil {
		return fmt.Errorf("step settings: %w", err)
	}

	prepare := l.Prepare
	if prepare == nil {
		prepare = r.Prepare
	}

	from := time.Now()
	derr := prepare(ctx, st, &i)

	r.TickStage("prepare", from)

	if derr != nil {
		return derr
	}

	from = time.Now()
	prompt, err := l.Prompt(ctx, st, &i)

	r.TickStage("prompt", from)

	if err != nil {
		return err
	}

	var s *session.Session

	from = time.Now()

	if l.Session != nil {
		s, err = l.Session(ctx, st, &i, co.Cwd(&i))
	} else {
		s, err = r.StepSession(ctx, st, &i, co.Cwd(&i), 0)
	}

	r.TickStage("session", from)

	if err != nil {
		return err
	}

	args, err := l.Argv(ctx, i.Kind, st, settings)
	if err != nil {
		return err
	}

	log, step, bg := r.StepLog(st), *st, context.WithoutCancel(ctx)
	exited := func() {
		r.slimLog(bg, &step, log)
		r.Wake()
	}

	if derr := r.sessions.Detached(ctx, s, args, prompt, log, exited); derr != nil {
		return derr
	}

	r.notePID(ctx, st, s.Name)

	return nil
}

// slimLog empties the images and tool result copies in the step's log; a failure leaves the step's end as it is.
func (r *Engine) slimLog(ctx context.Context, st *tracker.Step, log string) {
	if err := claude.SlimLog(log); err != nil {
		r.Errorf(ctx, "runner-step", err, "#%d %s: %v", st.Item, st.Step, err)
	}
}

// StepArgs is a step's claude argv: the role's agent, the step's model and effort else the configured ones, no
// permission prompts, the MCP flags mcp.
func StepArgs(tb *roles.Table, kind tracker.Kind, st *tracker.Step, settings string, cfg session.Model, mcp, targets []string,
) []string {
	return claude.Launch(tb, st.Role, claude.Headless, &claude.Params{Cause: roles.Step, Model: cmp.Or(st.Model, cfg.Model),
		Effort: cmp.Or(st.Effort, cfg.Effort), Name: SessionName(st), Schema: Schema(kind, st.Step, targets),
		Settings: settings, MCP: mcp, Stream: true})
}

// StepArgv is StepArgs with the role's configured MCP servers from patrol's .mcp.json, and a browser REPL if its agent holds browser tools.
func (r *Engine) StepArgv(ctx context.Context, kind tracker.Kind, st *tracker.Step, settings string) ([]string, error) {
	cfg := r.sessions.Models().AgentProfile(st.Role).Model

	browser, workspace := "", ""
	if session.AgentBrowser(r.paths.Root, st.Role) {
		browser = SessionName(st)
		workspace, _ = cmux.BrowserWorkspace(ctx) // cmux reports the failure; the step runs without the workspace
	}

	mcp, err := session.LaunchMCP(r.paths.Root, &session.LaunchSpec{Role: st.Role, Kind: roles.Step, Name: SessionName(st),
		Servers: cfg.MCP, Browser: browser, BrowserDir: r.BrowserDir(st), BrowserWorkspace: workspace})
	if err != nil {
		return nil, err
	}

	return StepArgs(r.sessions.Models().Roles(), kind, st, settings, cfg, mcp, r.asks.Proposable(BriefRole(st))), nil
}

// ItemSession is StepSession on the CPUs the levels give a step.
func (r *Engine) ItemSession(ctx context.Context, st *tracker.Step, i *tracker.Item, cwd string) (*session.Session, error) {
	return r.StepSession(ctx, st, i, cwd, r.Levels().StepCPUs(runtime.NumCPU()))
}

// launchItem starts a claimed part or review step's session in its checkout.
func (r *Engine) launchItem(ctx context.Context, st *tracker.Step, extra string) error {
	return r.LaunchStep(ctx, st, &Launch{
		Prompt: func(ctx context.Context, st *tracker.Step, i *tracker.Item) (string, error) {
			return r.ItemPrompt(ctx, st, i, extra)
		},
		Argv: r.StepArgv, Prepare: r.Prepare, Session: r.resumedSession,
	})
}

// resumedSession is ItemSession, a part's or review's chained step resuming its role's previous conversation.
func (r *Engine) resumedSession(ctx context.Context, st *tracker.Step, i *tracker.Item, cwd string,
) (*session.Session, error) {
	s, err := r.ItemSession(ctx, st, i, cwd)

	if err == nil && (i.Kind == tracker.KindPart || i.Kind == tracker.KindReview) && Chained(st.Step) {
		s.ClaudeID, s.Profile, err = r.ChainConversation(ctx, st)
	}

	return s, err
}

// notePID records the pid of the launched session on the step, when it has one.
func (r *Engine) notePID(ctx context.Context, st *tracker.Step, name string) {
	if cur, err := r.sessions.Get(ctx, name); err == nil && cur != nil && cur.PID > 0 {
		_ = r.t.SetSession(ctx, st.ID, name, cur.PID)
	}
}

// Prepare makes the step's dirs and captures a part's test step's start.
func (r *Engine) Prepare(ctx context.Context, st *tracker.Step, i *tracker.Item) error {
	if err := r.StepDirs(st); err != nil {
		return err
	}

	if st.Step == tracker.StepTest && i.Kind == tracker.KindPart {
		return r.parts.CaptureTest(ctx, st, i)
	}

	return nil
}

// StepSession is the session a step runs as, on cpus CPUs; an answer resumes the conversation it answers.
func (r *Engine) StepSession(ctx context.Context, st *tracker.Step, i *tracker.Item, cwd string, cpus int,
) (*session.Session, error) {
	s := &session.Session{
		Name: SessionName(st), Kind: session.KindStep, Cwd: cwd, Item: string(i.Kind),
		CPUs: cpus, Memory: r.Levels().MemoryLimit(),
	}

	if i.Kind == tracker.KindPart {
		s.Task, s.Repo, s.Branch = i.Task, i.Repo, i.Branch
	}

	var err error
	if st.Step == tracker.StepAnswer {
		s.ClaudeID, err = r.AnswerConversation(ctx, st.Item)
	}

	return s, err
}

// AnswerConversation is the conversation of the newest ended answer or review step, none past the newest review.
func (r *Engine) AnswerConversation(ctx context.Context, item int64) (string, error) {
	steps, err := r.t.AllSteps(ctx, item)
	if err != nil {
		return "", err
	}

	for k := range slices.Backward(steps) {
		st := &steps[k]
		if st.Ended == 0 || st.Step != tracker.StepAnswer && st.Step != tracker.StepReview {
			continue
		}

		s, gerr := r.sessions.Get(ctx, SessionName(st))
		if gerr != nil {
			return "", gerr
		}

		if s != nil && s.ClaudeID != "" {
			return s.ClaudeID, nil
		}

		if st.Step == tracker.StepReview {
			break
		}
	}

	return "", nil
}

// EndUnlaunched ends a step whose launch failed; one patrol's stop cut ends lost, so it reruns.
func (r *Engine) EndUnlaunched(ctx context.Context, step int64, lerr error) error {
	end := tracker.End{Result: tracker.ResStopped, Output: tracker.Output{Report: "could not start: " + lerr.Error()}}
	if errors.Is(lerr, proc.ErrStopped) {
		end = tracker.End{Result: tracker.ResLost, Output: tracker.Output{Report: "patrol stopped during the step's launch"}}
		lerr = nil
	}

	_, endErr := r.t.EndStep(ctx, step, &end)

	return errors.Join(lerr, endErr)
}

// SessionName is a step's session.
func SessionName(st *tracker.Step) string {
	return tracker.StepSession(st.Item, st.Role, st.ID)
}

// StepLog is the step's log; a test step that ran as dev-env keeps its old file name.
func (r *Engine) StepLog(st *tracker.Step) string {
	return tracker.StepLog(r.paths.Work, st.Item, st.Attempt, st.Step, st.Round)
}

// ShotsDir is where a step's shots are kept.
func (r *Engine) ShotsDir(st *tracker.Step) string {
	return filepath.Join(r.ItemDir(st.Item), "shots", fmt.Sprintf("%s-%d-%d", st.Step, st.Attempt, st.Round))
}

// RunDir is the folder a step's agent writes in.
func (r *Engine) RunDir(st *tracker.Step) string {
	return filepath.Join(r.paths.Root, sandboxset.RunDir(st.Role, "step-"+strconv.FormatInt(st.ID, 10)))
}

// BrowserDir is where a step's browser REPL starts: a mockup or design step's run dir, a test step's steps dir, else "".
func (r *Engine) BrowserDir(st *tracker.Step) string {
	switch st.Step {
	case tracker.StepMockup, tracker.StepDesign:
		return r.RunDir(st)
	case tracker.StepTest:
		dir := filepath.Join(r.ItemDir(st.Item), "steps")
		_ = os.MkdirAll(dir, 0o755)

		return dir
	}

	return ""
}

// StepDirs makes the step's log dir and, for a mockup or design step, its run and shots dirs.
func (r *Engine) StepDirs(st *tracker.Step) error {
	if err := os.MkdirAll(filepath.Dir(r.StepLog(st)), 0o755); err != nil {
		return fmt.Errorf("step log dir: %w", err)
	}

	if st.Step != tracker.StepMockup && st.Step != tracker.StepDesign {
		return nil
	}

	for _, dir := range []string{r.RunDir(st), r.ShotsDir(st)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("step dir: %w", err)
		}
	}

	return nil
}
