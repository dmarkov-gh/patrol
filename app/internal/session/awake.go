package session

import (
	"context"
	"log/slog"
	"time"

	"patrol/internal/awake"
	"patrol/internal/proc"
)

// readLowPower reads macOS's Low Power Mode; unread counts as off.
func readLowPower(ctx context.Context) bool {
	on, _ := awake.LowPower(ctx, proc.Output)

	return on != nil && *on
}

// holdAwake holds the Mac awake with take for name's claude; a failed hold is only logged.
func (m *Sessions) holdAwake(take func(int) (func(), error), name string, pid int) (release func()) {
	release, err := take(pid)
	if err != nil {
		slog.Warn("keep the Mac awake", "session", name, "err", err)

		return func() {}
	}

	return release
}

// SetLowPower releases the run holds while on; once off, the live headless runs are held again.
func (m *Sessions) SetLowPower(ctx context.Context, on bool) error {
	m.holdMu.Lock()
	defer m.holdMu.Unlock()

	if on {
		for _, release := range m.holds {
			release()
		}

		clear(m.holds)
		m.low = &on

		return nil
	}

	if m.low != nil && !*m.low {
		return nil
	}

	running, err := m.List(ctx, `state = ? AND workspace = '' AND surface = ''`, StateRunning)
	if err != nil {
		m.low = nil

		return err
	}

	m.low = &on

	for i := range running {
		if s := &running[i]; m.alive(s) {
			m.takeRunHold(s.Name, s.PID)
		}
	}

	return nil
}

// holdRunFor holds the Mac awake for name's detached run; ended, called at its exit, forgets the hold once it is over.
func (m *Sessions) holdRunFor(ctx context.Context, name string, pid int) (ended func()) {
	m.holdMu.Lock()
	defer m.holdMu.Unlock()

	// A CLI process gets no SetLowPower; its reading stays out of low, so SetLowPower(false) still takes the holds.
	var on bool
	if m.low != nil {
		on = *m.low
	} else {
		on = m.readLowPower(ctx)
	}

	if !on {
		m.takeRunHold(name, pid)
	}

	return func() {
		time.AfterFunc(awake.LingerFor, func() {
			m.holdMu.Lock()
			defer m.holdMu.Unlock()

			delete(m.holds, pid)
		})
	}
}

// takeRunHold takes one run hold per pid; holdMu is held.
func (m *Sessions) takeRunHold(name string, pid int) {
	if _, held := m.holds[pid]; held {
		return
	}

	release, err := m.holdRun(pid)
	if err != nil {
		slog.Warn("keep the Mac awake", "session", name, "err", err)

		return
	}

	if m.holds == nil {
		m.holds = map[int]func(){}
	}

	m.holds[pid] = release
}
