package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Wind is how far a stop got with a session: held, asked to save, saved and ending at its turn end, turn ended, or
// to be ended now.
const (
	WindHeld  = "held"
	WindAsked = "asked"
	WindReady = "ready"
	WindDone  = "done"
	WindForce = "force"
)

const windEvery = 2 * time.Second

type windMove int

const (
	windWait windMove = iota
	windEnd
	windAsk
	windTurn
)

var (
	ErrNotWinding = errors.New("patrol is not stopping this session")
	ErrRefused    = errors.New("release refused")
)

// Busy: no turn is known to have ended since the last prompt.
func (s *Session) Busy() bool { return s.BusyAt == 0 || s.BusyAt > s.IdleAt }

// BackgroundTask is an entry of the Stop hook's background_tasks.
type BackgroundTask struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

const taskTeammate = "teammate"

// live: only a running or statusless task is in flight; completed, failed or killed ones are over.
func (t BackgroundTask) live() bool { return t.Status == "" || t.Status == "running" }

// InFlight: a teammate reports running while idle, and its wake-up starts a new turn anyway.
func InFlight(tasks []BackgroundTask) bool {
	return slices.ContainsFunc(tasks, func(t BackgroundTask) bool { return t.Type != taskTeammate && t.live() })
}

// InFlightAgents is InFlight without shells: a preview server never ends, so it cannot hold a clear.
func InFlightAgents(tasks []BackgroundTask) bool {
	return slices.ContainsFunc(tasks, func(t BackgroundTask) bool {
		return t.Type != taskTeammate && t.Type != "local_bash" && t.live()
	})
}

// windNext is a stop's next move for s.
func windNext(s *Session, alive bool) windMove {
	switch {
	case !alive || s.Wind == WindDone || s.Wind == WindForce:
		return windEnd
	case s.Wind != WindHeld:
		return windWait
	case s.Kind == KindPlanner && s.Workspace != "":
		return windAsk
	}

	return heldMove(s)
}

// heldMove is windNext for a held session that is not a planner with a tab.
func heldMove(s *Session) windMove {
	switch {
	case !s.Busy():
		return windEnd
	case s.Workspace == "":
		return windTurn
	default:
		return windAsk
	}
}

// Wind ends the named running sessions once each saved; ended reports each, midTurn
// when its turn was cut. It returns once all ended, or when ctx ends, which lets go of the rest.
func (m *Sessions) Wind(ctx context.Context, names []string, ended func(s Session, midTurn bool)) error {
	return m.wind(ctx, names, ended, false)
}

// WindRelease is Wind for a task being released: its planner saves nothing more and may refuse, which keeps every
// session running and returns ErrRefused with the reason.
func (m *Sessions) WindRelease(ctx context.Context, names []string, ended func(s Session, midTurn bool)) error {
	return m.wind(ctx, names, ended, true)
}

func (m *Sessions) wind(ctx context.Context, names []string, ended func(Session, bool), release bool) error {
	held, err := m.hold(ctx, names)
	if err != nil || len(held) == 0 {
		return err
	}

	tick := time.NewTicker(m.windPoll)
	defer tick.Stop()

	var last error

	for {
		held, err = m.windStep(ctx, held, ended, release)
		if errors.Is(err, ErrRefused) {
			return errors.Join(err, m.unhold(ctx, held))
		}

		if err != nil {
			last = err
		}

		if len(held) == 0 {
			return nil
		}

		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), last, m.unhold(ctx, held))
		case <-tick.C:
		}
	}
}

// hold marks the live sessions among names, so messages wait and no clear restarts a planner mid-stop.
func (m *Sessions) hold(ctx context.Context, names []string) ([]string, error) {
	var held []string

	for _, name := range names {
		s, err := m.Get(ctx, name)
		if err != nil {
			return held, err
		}

		switch {
		case s == nil || s.State != StateRunning:
		case !m.alive(s):
			err = m.kill(ctx, name)
		case s.Wind != "":
			held = append(held, name)
		default:
			err = m.Set(ctx, name, map[string]any{colWind: WindHeld, "wind_at": m.now().UnixMilli(), colClear: "", colWindNote: ""})
			held = append(held, name)
		}

		if err != nil {
			return held, err
		}
	}

	return held, nil
}

// unhold drops the marks and refusal notes of names.
func (m *Sessions) unhold(ctx context.Context, names []string) error {
	//nolint:gosec // only consts and placeholders are joined
	_, err := m.db.ExecContext(context.WithoutCancel(ctx),
		`UPDATE session SET wind = '', wind_note = '' WHERE state = ? AND name IN (`+marks(names)+`)`,
		append([]any{StateRunning}, anys(names)...)...)
	if err != nil {
		return fmt.Errorf("unhold: %w", err)
	}

	return nil
}

// refusal is the reason a listed running session gave to refuse the release, else "".
func refusal(list []Session) string {
	for i := range list {
		if s := &list[i]; s.State == StateRunning && s.Wind == "" && s.WindNote != "" {
			return s.WindNote
		}
	}

	return ""
}

func (m *Sessions) windStep(ctx context.Context, names []string, ended func(Session, bool), release bool) ([]string, error) {
	list, err := m.List(ctx, `name IN (`+marks(names)+`)`, anys(names)...)
	if err != nil {
		return names, err
	}

	if note := refusal(list); note != "" {
		return names, fmt.Errorf("%w: %s", ErrRefused, note)
	}

	alive := m.liveOnes(list)

	left, errs, toEnd := m.windMoves(ctx, list, alive, release)

	failed, kerrs := m.endAll(ctx, toEnd)
	errs = append(errs, kerrs...)

	for i := range toEnd {
		s := &toEnd[i]

		switch {
		case failed[s.Name]:
			left = append(left, s.Name)
		case ended != nil:
			ended(*s, alive[s.Name] && s.Wind != WindDone && s.Busy())
		}
	}

	return left, errors.Join(errs...)
}

// liveOnes says which sessions of list are alive.
func (m *Sessions) liveOnes(list []Session) map[string]bool {
	alive := map[string]bool{}

	for _, s := range list { //nolint:gocritic // copy is intended
		alive[s.Name] = m.alive(&s)
	}

	return alive
}

// windMoves makes each held session's next move; it returns those left held and those to end now.
func (m *Sessions) windMoves(
	ctx context.Context, list []Session, alive map[string]bool, release bool,
) (left []string, errs []error, toEnd []Session) {
	for _, s := range list { //nolint:gocritic // copy is intended
		// Ended by someone else: the user, a force, the sweep.
		if s.State != StateRunning || s.Wind == "" {
			continue
		}

		switch windNext(&s, alive[s.Name]) {
		case windEnd:
			toEnd = append(toEnd, s)

			continue
		case windAsk:
			if m.AnswerSchema(ctx, s.Name) != "" {
				errs = append(errs, m.Set(ctx, s.Name, map[string]any{colWind: WindReady}))

				break
			}

			errs = append(errs, m.askToStop(ctx, &s, release))
		case windTurn:
			errs = append(errs, m.Set(ctx, s.Name, map[string]any{colWind: WindReady}))
		case windWait:
		}

		left = append(left, s.Name)
	}

	return left, errs, toEnd
}

// endAll kills the sessions in parallel; failed names those it could not.
func (m *Sessions) endAll(ctx context.Context, toEnd []Session) (failed map[string]bool, errs []error) {
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)

	failed = map[string]bool{}

	for i := range toEnd {
		s := &toEnd[i]

		wg.Go(func() {
			if err := m.kill(ctx, s.Name); err != nil {
				mu.Lock()

				errs, failed[s.Name] = append(errs, err), true
				mu.Unlock()
			}
		})
	}

	wg.Wait()

	return failed, errs
}

// askToStop has the session save and run `patrol session saved`; one that cannot be messaged ends at its turn end.
func (m *Sessions) askToStop(ctx context.Context, s *Session, release bool) error {
	text := m.stopText(s, release)

	// Marked first: a quick `session saved` must not be overwritten.
	err := m.Set(ctx, s.Name, map[string]any{colWind: WindAsked})
	if err != nil {
		return err
	}

	if m.message(ctx, s.Target(), "patrol", text) == nil {
		m.Typed(ctx, s.Name, "patrol", text)

		return nil
	}

	return m.Set(ctx, s.Name, map[string]any{colWind: WindReady})
}

func (m *Sessions) stopText(s *Session, release bool) string {
	switch s.Kind {
	case KindPlanner:
		if release {
			return "patrol is releasing this task. Start nothing new and do " +
				"not save the card: it is purged. Run `scripts/patrol session saved` to end this session, or " +
				"`scripts/patrol session refuse 'REASON'` to keep it running and fail the release with REASON."
		}

		return "patrol is stopping this task. Start nothing new; " +
			"update task.md so a fresh session resumes the task from it alone; a user " +
			"prompt that came with this message is filed first with `scripts/patrol task item add` as " +
			"`user asked: <their words>` and what they answer; then run `scripts/patrol session saved`: patrol ends this session after that turn."
	case KindRollout, KindChat, KindStep:
	}

	bin := filepath.Join(m.paths.Root, "bin", "patrol")

	return fmt.Sprintf("patrol is stopping. At the next safe point stop and save what you have; "+
		"then run `%s session saved` as a bare command and end the turn.", bin)
}

// Force has the stops holding the named sessions end them now; it returns how many it marked.
func (m *Sessions) Force(ctx context.Context, names []string) (int64, error) {
	if len(names) == 0 {
		return 0, nil
	}

	//nolint:gosec // only consts and placeholders are joined
	res, err := m.db.ExecContext(ctx, `UPDATE session SET wind = ? WHERE wind != '' AND name IN (`+marks(names)+`)`,
		append([]any{WindForce}, anys(names)...)...)
	if err != nil {
		return 0, fmt.Errorf("force: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count forced: %w", err)
	}

	return n, nil
}

// Held lists the running sessions a stop still holds, which a new process resumes; the marks of ended ones are dropped.
func (m *Sessions) Held(ctx context.Context) ([]Session, error) {
	_, err := m.db.ExecContext(ctx, `UPDATE session SET wind = '' WHERE wind != '' AND state != ?`, StateRunning)
	if err != nil {
		return nil, fmt.Errorf("held: %w", err)
	}

	return m.List(ctx, `wind != '' AND state = ?`, StateRunning)
}

// ClearWind drops every stop mark, so a restart does not resume the stops of sessions left running.
func (m *Sessions) ClearWind(ctx context.Context) error {
	_, err := m.db.ExecContext(ctx, `UPDATE session SET wind = '' WHERE wind != ''`)
	if err != nil {
		return fmt.Errorf("clear wind: %w", err)
	}

	return nil
}

// Saved: the session a stop asked saved its state, so the stop ends it at this turn's end.
func (m *Sessions) Saved(ctx context.Context, name string) (*Session, error) {
	s, err := m.Get(ctx, name)
	if err != nil {
		return nil, err
	}

	if s == nil || s.Wind != WindAsked && s.Wind != WindHeld {
		return nil, ErrNotWinding
	}

	return s, m.Set(ctx, name, map[string]any{colWind: WindReady})
}

// Refuse: the session a release asked to end stays running; the hold is freed and the release fails with reason.
func (m *Sessions) Refuse(ctx context.Context, name, reason string) error {
	s, err := m.Get(ctx, name)
	if err != nil {
		return err
	}

	if s == nil || s.Wind != WindAsked && s.Wind != WindHeld {
		return ErrNotWinding
	}

	if reason = strings.TrimSpace(reason); reason == "" {
		reason = "no reason given"
	}

	return m.Set(ctx, name, map[string]any{colWind: "", colWindNote: reason})
}

// TurnStarted and TurnEnded record what the UserPromptSubmit and Stop hooks saw.
func (m *Sessions) TurnStarted(ctx context.Context, name string) error {
	return m.Set(ctx, name, map[string]any{"busy_at": m.now().UnixMilli()})
}

// TurnSeen stamps a turn cmux saw start, never lowering a newer busy_at nor landing before a later Stop; true when it moved.
func (m *Sessions) TurnSeen(ctx context.Context, name string, at int64) (bool, error) {
	res, err := m.db.ExecContext(ctx, `UPDATE session SET busy_at = ? WHERE name = ? AND busy_at < ? AND idle_at < ?`, at, name, at, at)
	if err != nil {
		return false, fmt.Errorf("turn seen: %w", err)
	}

	n, _ := res.RowsAffected()

	return n > 0, nil
}

func (m *Sessions) TurnEnded(ctx context.Context, s *Session) error {
	fields := map[string]any{"idle_at": m.now().UnixMilli()}
	if s.Wind == WindReady {
		fields[colWind] = WindDone
	}

	return m.Set(ctx, s.Name, fields)
}

func marks(names []string) string {
	return strings.TrimSuffix(strings.Repeat("?, ", len(names)), ", ")
}

func anys(names []string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}

	return out
}
