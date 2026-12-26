package machine

import (
	"context"
	"time"

	"patrol/internal/awake"
)

type (
	// Mode is the user's awake mode.
	Mode = awake.Mode
	// Exec runs a command and returns its stdout.
	Exec = awake.Exec
	// Holder is one process holding sleep assertions.
	Holder = awake.Holder
	// Battery is the battery's state.
	Battery = awake.Battery
	// UserHold is the user's hold by mode.
	UserHold = awake.UserHold
)

// The user's awake modes.
const (
	ModeOff     = awake.ModeOff
	ModeSystem  = awake.ModeSystem
	ModeDisplay = awake.ModeDisplay
)

// The causes a holder is recognised by.
const (
	CauseCmux   = awake.CauseCmux
	CausePatrol = awake.CausePatrol
	CauseMode   = awake.CauseMode
)

// NewUserHold is a UserHold that takes its hold with take.
func NewUserHold(take func(mode Mode, pid int, d time.Duration) (func(), error)) *UserHold {
	return awake.NewUserHold(take)
}

// HoldMode holds the Mac awake by mode for pid, for d or with no end.
func HoldMode(mode Mode, pid int, d time.Duration) (release func(), err error) {
	return awake.HoldMode(mode, pid, d)
}

// Parse lists the holders of sleep assertions in pmset's output.
func Parse(out []byte, now time.Time) ([]Holder, error) { return awake.Parse(out, now) }

// Classify sets each holder's cause.
func Classify(ctx context.Context, run Exec, holders []Holder) ([]Holder, error) {
	return awake.Classify(ctx, run, holders)
}

// Screen reads whether the session is locked and the main display is off.
func Screen(ctx context.Context, run Exec) (locked, displayOff bool, err error) {
	return awake.Screen(ctx, run)
}

// ReadBattery reads the battery.
func ReadBattery(ctx context.Context, run Exec) (Battery, error) { return awake.ReadBattery(ctx, run) }
