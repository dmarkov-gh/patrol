package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// ClearLoop types `/clear` into a session whose clear is `clearing` and waits for SessionStart to end it.
type ClearLoop struct {
	Type    func(ctx context.Context, text string) error
	Pause   time.Duration
	Settle  time.Duration
	Poll    time.Duration
	Timeout time.Duration
	// Then is typed once the clear went through; empty for none.
	Then string
}

// ClearText says whether a requested clear runs now or waits for the turn end.
func ClearText(now bool) string {
	if now {
		return "clearing now"
	}

	return "clear queued for turn end"
}

func spawnClear(name string) error {
	cmd := exec.Command(os.Args[0], "hook", "clear-now", name) //nolint:gosec,noctx // our own binary, outlives the caller
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	err := cmd.Start()
	if err != nil {
		return fmt.Errorf("start clear %s: %w", name, err)
	}

	return nil
}

// SetClearStarter replaces the process StartClear runs, for tests.
func (m *Sessions) SetClearStarter(f func(name string) error) { m.startClear = f }

// StartClear runs a claimed clear in a detached process, as the keys must reach the prompt after the caller's turn; one
// that cannot start is rearmed.
func (m *Sessions) StartClear(ctx context.Context, name string) error {
	err := m.startClear(name)
	if err != nil {
		return errors.Join(err, m.Rearm(ctx, name))
	}

	return nil
}

// ClaimClear moves a `ready` clear to `clearing`, true for the one caller that did, so the Stop hook and the loop never
// both run it. A winding session is never claimed; idleOnly also skips one in a turn.
func (m *Sessions) ClaimClear(ctx context.Context, name string, idleOnly bool) (bool, error) {
	q := `UPDATE session SET clear = 'clearing' WHERE name = ? AND clear = 'ready' AND wind = '' AND workspace <> ''`
	if idleOnly {
		q += ` AND busy_at <> 0 AND busy_at <= idle_at`
	}

	res, err := m.db.ExecContext(ctx, q, name)
	if err != nil {
		return false, fmt.Errorf("claim clear %s: %w", name, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("claim clear %s: %w", name, err)
	}

	return n > 0, nil
}

// RequestClear runs the clear at once when the session is idle and reports it; a busy one keeps it `ready` for its
// Stop hook. One already `clearing` is left alone, so a repeated request never starts a second run.
func (m *Sessions) RequestClear(ctx context.Context, name string) (bool, error) {
	_, err := m.db.ExecContext(ctx, `UPDATE session SET clear = 'ready' WHERE name = ? AND clear <> 'clearing'`, name)
	if err != nil {
		return false, fmt.Errorf("request clear %s: %w", name, err)
	}

	s, err := m.Get(ctx, name)
	if err != nil || s == nil {
		return false, err
	}

	if s.Clear == clearClearing {
		return true, nil
	}

	if s.Busy() {
		return false, nil
	}

	ok, err := m.ClaimClear(ctx, name, true)
	if err != nil || !ok {
		return false, err
	}

	return true, m.StartClear(ctx, name)
}

// Rearm gives a clear that did not finish back to `ready`, so the next Stop retries; one that finished stays.
func (m *Sessions) Rearm(ctx context.Context, name string) error {
	_, err := m.db.ExecContext(ctx, `UPDATE session SET clear = 'ready' WHERE name = ? AND clear = 'clearing'`, name)
	if err != nil {
		return fmt.Errorf("rearm %s: %w", name, err)
	}

	return nil
}

// Clear reports whether the session was cleared. A turn that ended over a lost `/clear` retypes it.
func (m *Sessions) Clear(ctx context.Context, name string, l ClearLoop) (bool, error) {
	cleared, err := m.clear(ctx, name, l)

	return cleared, errors.Join(err, m.Rearm(ctx, name))
}

func (m *Sessions) clear(ctx context.Context, name string, l ClearLoop) (bool, error) {
	s, err := m.Get(ctx, name)
	if err != nil || s == nil {
		return false, err
	}

	idle := s.IdleAt

	for range m.waits.ClearAttempts {
		time.Sleep(l.Pause)

		cur, err := m.current(ctx, name)
		if cur == nil {
			return false, err
		}

		if cur.Clear == "" {
			return m.then(ctx, name, l)
		}

		if err := l.Type(ctx, "/clear"); err != nil {
			return false, err
		}

		var (
			retype, cleared bool
			werr            error
		)

		idle, retype, cleared, werr = m.waitClear(ctx, name, l, idle)
		if !retype {
			return cleared, werr
		}
	}

	return false, nil
}

// waitClear polls until the clear lands, then runs then; retype is a session that went idle again after idle without
// clearing, with its new idle time.
func (m *Sessions) waitClear(ctx context.Context, name string, l ClearLoop, idle int64) (next int64, retype, cleared bool, werr error) {
	for deadline := time.Now().Add(l.Timeout); time.Now().Before(deadline); {
		time.Sleep(l.Poll)

		cur, err := m.current(ctx, name)
		if cur == nil {
			return 0, false, false, err
		}

		switch {
		case cur.Clear == "":
			cleared, err = m.then(ctx, name, l)

			return 0, false, cleared, err
		case cur.IdleAt > idle:
			return cur.IdleAt, true, false, nil
		}
	}

	return 0, false, false, nil
}

// current is the session unless it is gone or winding down.
func (m *Sessions) current(ctx context.Context, name string) (*Session, error) {
	cur, err := m.Get(ctx, name)
	if err != nil || cur == nil || cur.Wind != "" {
		return nil, err
	}

	return cur, nil
}

// then types l.Then once the session settled and is not winding down.
func (m *Sessions) then(ctx context.Context, name string, l ClearLoop) (bool, error) {
	if l.Then == "" {
		return true, nil
	}

	time.Sleep(l.Settle)

	cur, err := m.Get(ctx, name)
	if err != nil || cur == nil || cur.Wind != "" {
		return false, err
	}

	return true, l.Type(ctx, l.Then)
}
