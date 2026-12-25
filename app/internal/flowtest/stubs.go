package flowtest

import (
	"context"
	"time"

	"patrol/internal/bus"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// Stubs are the engine's board, gates, asks and steps as settable funcs; a nil func answers as the engine's no-op.
type Stubs struct {
	OnSay      func(format string, args ...any)
	OnSayItem  func(item int64, format string, args ...any)
	OnError    func(ctx context.Context, key string, item int64, task, format string, args ...any)
	OnWarn     func(key string, item int64, task, format string, args ...any)
	OnTell     func(ctx context.Context, leader, text string, about bus.Topic)
	OnNotReady func(kind tracker.Kind) string

	OnPaused       func(ctx context.Context, kind tracker.Kind) bool
	OnLive         func(kind tracker.Kind) bool
	OnReady        func(kind tracker.Kind) bool
	OnFrozen       func(ctx context.Context, kind tracker.Kind) bool
	OnFeatureReady func(feature string) bool
	OnHeld         func(ctx context.Context, task string) bool
	OnSketching    func(ctx context.Context, id int64) bool
	OnLeaderBusy   func(ctx context.Context, leader string) bool
	OnOverload     func() string
	OnTaskRun      func(ctx context.Context, task string) tracker.Run
	OnSetTaskRun   func(ctx context.Context, task string, run tracker.Run) error

	OnStepAsks       func(ctx context.Context, item int64) ([]tracker.StepAsk, error)
	OnFiledAsks      func(ctx context.Context, item int64) ([]tracker.FiledAsk, error)
	OnFileStepAsk    func(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error)
	OnCheckStepAsk   func(ctx context.Context, item int64, step string, a *tracker.StepAsk) error
	OnDropOverturned func(ctx context.Context, item int64) ([]int64, error)

	OnArmChecks func(ctx context.Context, item int64) error
	OnArmBound  func(ctx context.Context, item int64, bind string) error
	OnAskOff    func(ctx context.Context, agent string, i *tracker.Item, a *tracker.AskOff) error
	OnInstruct  func(ctx context.Context, agent, source, target string, repos []string, text, detail string) error
	OnRoute     func(ctx context.Context, agent, source, repo, text, detail string) (int64, error)
	// Targets are the ids every agent may propose into.
	Targets        []string
	OnInstructions func(ctx context.Context, agent string, i *tracker.Item) string

	OnSettings      func(role string) (string, error)
	OnStepProfile   func(ctx context.Context, i *tracker.Item) string
	OnNPMCI         func(ctx context.Context, ui string) error
	OnWake          func()
	OnAlive         func(s *session.Session) bool
	OnLongBuildWait func(session string, now time.Time) (time.Duration, bool)
	OnUsesDocker    func(repo, worktree string) bool
	OnDockerWaits   func(repo string) bool
	OnDockerUp      func(ctx context.Context) error
	OnTexts         func() flow.Texts
}

var (
	_ engine.Board = (*Stubs)(nil)
	_ engine.Gates = (*Stubs)(nil)
	_ engine.Asks  = (*Stubs)(nil)
	_ engine.Steps = (*Stubs)(nil)
)

func (s *Stubs) Sayf(format string, args ...any) {
	if s.OnSay != nil {
		s.OnSay(format, args...)
	}
}

func (s *Stubs) SayItemf(item int64, format string, args ...any) {
	if s.OnSayItem == nil {
		s.Sayf(format, args...)

		return
	}

	s.OnSayItem(item, format, args...)
}

func (s *Stubs) Errorf(ctx context.Context, key string, item int64, task, format string, args ...any) {
	if s.OnError == nil {
		s.Sayf(format, args...)

		return
	}

	s.OnError(ctx, key, item, task, format, args...)
}

func (s *Stubs) Warnf(key string, item int64, task, format string, args ...any) {
	if s.OnWarn == nil {
		s.Sayf(format, args...)

		return
	}

	s.OnWarn(key, item, task, format, args...)
}

func (s *Stubs) Tell(ctx context.Context, leader, text string, about bus.Topic) {
	if s.OnTell != nil {
		s.OnTell(ctx, leader, text, about)
	}
}

func (s *Stubs) NotReady(kind tracker.Kind) string { return or(s.OnNotReady, kind, "") }

func (s *Stubs) Paused(ctx context.Context, kind tracker.Kind) bool {
	return s.OnPaused != nil && s.OnPaused(ctx, kind)
}

func (s *Stubs) Live(kind tracker.Kind) bool  { return or(s.OnLive, kind, true) }
func (s *Stubs) Ready(kind tracker.Kind) bool { return or(s.OnReady, kind, true) }

func (s *Stubs) Frozen(ctx context.Context, kind tracker.Kind) bool {
	return s.OnFrozen != nil && s.OnFrozen(ctx, kind)
}

func (s *Stubs) FeatureReady(feature string) bool { return or(s.OnFeatureReady, feature, true) }

func (*Stubs) RoleProvider(role string) string { return "stub-" + role }

func (s *Stubs) Held(ctx context.Context, task string) bool {
	return s.OnHeld != nil && s.OnHeld(ctx, task)
}

func (s *Stubs) Sketching(ctx context.Context, id int64) bool {
	return s.OnSketching != nil && s.OnSketching(ctx, id)
}

func (s *Stubs) LeaderBusy(ctx context.Context, leader string) bool {
	return s.OnLeaderBusy != nil && s.OnLeaderBusy(ctx, leader)
}

func (s *Stubs) Overload() string {
	if s.OnOverload == nil {
		return ""
	}

	return s.OnOverload()
}

func (s *Stubs) TaskRun(ctx context.Context, task string) tracker.Run {
	if s.OnTaskRun == nil {
		return tracker.RunAuto
	}

	return s.OnTaskRun(ctx, task)
}

func (s *Stubs) SetTaskRun(ctx context.Context, task string, run tracker.Run) error {
	if s.OnSetTaskRun == nil {
		return nil
	}

	return s.OnSetTaskRun(ctx, task, run)
}

func (s *Stubs) StepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error) {
	if s.OnStepAsks == nil {
		return nil, nil
	}

	return s.OnStepAsks(ctx, item)
}

func (s *Stubs) FiledAsks(ctx context.Context, item int64) ([]tracker.FiledAsk, error) {
	if s.OnFiledAsks == nil {
		return nil, nil
	}

	return s.OnFiledAsks(ctx, item)
}

func (s *Stubs) FileStepAsk(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error) {
	if s.OnFileStepAsk == nil {
		return 0, nil
	}

	return s.OnFileStepAsk(ctx, item, run, a)
}

func (s *Stubs) CheckStepAsk(ctx context.Context, item int64, step string, a *tracker.StepAsk) error {
	if s.OnCheckStepAsk == nil {
		return nil
	}

	return s.OnCheckStepAsk(ctx, item, step, a)
}

func (s *Stubs) ArmChecks(ctx context.Context, item int64) error {
	if s.OnArmChecks == nil {
		return nil
	}

	return s.OnArmChecks(ctx, item)
}

func (s *Stubs) DropOverturned(ctx context.Context, item int64) ([]int64, error) {
	if s.OnDropOverturned == nil {
		return nil, nil
	}

	return s.OnDropOverturned(ctx, item)
}

func (s *Stubs) ArmBound(ctx context.Context, item int64, bind string) error {
	if s.OnArmBound == nil {
		return nil
	}

	return s.OnArmBound(ctx, item, bind)
}

func (s *Stubs) AskOff(ctx context.Context, agent, _ string, i *tracker.Item, a *tracker.AskOff) error {
	if s.OnAskOff == nil {
		return nil
	}

	return s.OnAskOff(ctx, agent, i, a)
}

func (s *Stubs) Instruct(ctx context.Context, agent, source, target string, repos []string, text, detail string) error {
	if s.OnInstruct == nil {
		return nil
	}

	return s.OnInstruct(ctx, agent, source, target, repos, text, detail)
}

func (s *Stubs) Route(ctx context.Context, agent, source, repo, text, detail string) (int64, error) {
	if s.OnRoute == nil {
		return 0, nil
	}

	return s.OnRoute(ctx, agent, source, repo, text, detail)
}

func (s *Stubs) Proposable(string) []string { return s.Targets }

func (s *Stubs) Instructions(ctx context.Context, agent, _ string, i *tracker.Item) string {
	if s.OnInstructions == nil {
		return ""
	}

	return s.OnInstructions(ctx, agent, i)
}

func (s *Stubs) Settings(role string, _ int64) (string, error) {
	if s.OnSettings == nil {
		return "", nil
	}

	return s.OnSettings(role)
}

func (s *Stubs) StepProfile(ctx context.Context, i *tracker.Item) string {
	if s.OnStepProfile == nil {
		return ""
	}

	return s.OnStepProfile(ctx, i)
}

func (s *Stubs) NPMCI(ctx context.Context, ui string) error {
	if s.OnNPMCI == nil {
		return nil
	}

	return s.OnNPMCI(ctx, ui)
}

func (s *Stubs) Wake() {
	if s.OnWake != nil {
		s.OnWake()
	}
}

func (s *Stubs) Alive(ss *session.Session) bool {
	if s.OnAlive == nil {
		return ss.Alive()
	}

	return s.OnAlive(ss)
}

func (s *Stubs) LongBuildWait(name string, now time.Time) (time.Duration, bool) {
	if s.OnLongBuildWait == nil {
		return 0, false
	}

	return s.OnLongBuildWait(name, now)
}

func (s *Stubs) UsesDocker(repo, worktree string) bool {
	return s.OnUsesDocker != nil && s.OnUsesDocker(repo, worktree)
}

func (s *Stubs) DockerWaits(repo string) bool { return or(s.OnDockerWaits, repo, true) }

func (s *Stubs) DockerUp(ctx context.Context) error {
	if s.OnDockerUp == nil {
		return nil
	}

	return s.OnDockerUp(ctx)
}

func (s *Stubs) Texts() flow.Texts {
	if s.OnTexts == nil {
		return flow.Texts{}
	}

	return s.OnTexts()
}

// or is fn(arg), else def when fn is nil.
func or[A, R any](fn func(A) R, arg A, def R) R {
	if fn == nil {
		return def
	}

	return fn(arg)
}
