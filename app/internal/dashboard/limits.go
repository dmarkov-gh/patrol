package dashboard

import (
	"cmp"
	"time"
)

// Limits are the windows the board and its lists are cut by; a zero field takes its default.
type Limits struct {
	ActionKept      time.Duration // a finished action stays on its row
	FailedKept      time.Duration // a failed action stays on its row
	ProblemKept     time.Duration // a problem stays after it last recurred
	PublishThrottle time.Duration // the least gap between two board publishes
	Heartbeat       time.Duration // how often the board goes out unchanged; three missed ones read as a dead patrol
	StallAfter      time.Duration // a step with no output counts as stalled
	SeenFor         time.Duration // an error pair counts as seen after its newest event
	SettledWindow   time.Duration // the bus page lists settled deliveries this far back
	LiveResult      time.Duration // a read or failed delivery stays on the board
	ClosedWindow    time.Duration // the bus page lists closed subscriptions this far back
	NowKept         time.Duration // a row's latest event stays under it
	TalkSpan        time.Duration // how far back the talk, mail and ended rows reach
}

// The defaults of the limits; TestBoardDefaultsMatchTheConfigDefaults keeps them equal to the config's.
const (
	defaultActionKept      = 2 * time.Minute
	defaultProblemKept     = 15 * time.Minute
	defaultPublishThrottle = 250 * time.Millisecond
	defaultHeartbeat       = 30 * time.Second
	defaultSeenFor         = 7 * 24 * time.Hour
	defaultWindow          = 24 * time.Hour
	defaultLiveResult      = 30 * time.Second
	defaultNowKept         = 3 * time.Minute
)

// DefaultLimits are the limits of a board nobody tuned.
func DefaultLimits() Limits {
	return Limits{ActionKept: defaultActionKept, FailedKept: defaultProblemKept, ProblemKept: defaultProblemKept,
		PublishThrottle: defaultPublishThrottle, Heartbeat: defaultHeartbeat, StallAfter: defaultActionKept,
		SeenFor: defaultSeenFor, SettledWindow: defaultWindow, LiveResult: defaultLiveResult, ClosedWindow: defaultWindow,
		NowKept: defaultNowKept, TalkSpan: defaultNowKept}
}

// Filled is l with each zero field set to its default.
func (l *Limits) Filled() Limits {
	out, d := *l, DefaultLimits()

	for i, p := range out.fields() {
		*p = cmp.Or(*p, *d.fields()[i])
	}

	return out
}

func (l *Limits) fields() []*time.Duration {
	return []*time.Duration{&l.ActionKept, &l.FailedKept, &l.ProblemKept, &l.PublishThrottle, &l.Heartbeat, &l.StallAfter,
		&l.SeenFor, &l.SettledWindow, &l.LiveResult, &l.ClosedWindow, &l.NowKept, &l.TalkSpan}
}

// SetLimits sets the windows the board is cut by; a zero field keeps its default.
func (b *Keeper) SetLimits(l *Limits) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.lim = l.Filled()
	b.throttle = b.lim.PublishThrottle
	b.b.BeatEvery = int64(b.lim.Heartbeat / time.Second)
}
