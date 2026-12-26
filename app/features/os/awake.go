package os

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/sdk/machine"
	"patrol/sdk/page"
	sdkstore "patrol/sdk/store"
)

const (
	// sinceDrift is how many seconds an unchanged holder's Since moves between readings, which derive it from now.
	sinceDrift = 2
	modeOffArg = "off"

	byUser   = "user"
	byPatrol = "patrol"

	lowPercent = 20
	lowMinutes = 30
	// foreignHeld is how many seconds another program holds the Mac before the heroes name it.
	foreignHeld = 10 * 60

	sleepMay  = "may"
	sleepRuns = "runs"

	caffeinateProcess = "caffeinate"

	lowPowerName = "Low Power Mode"
)

var (
	errAwakeArg = errors.New("usage: awake-mode off|system|display HOURS")
	errNoStore  = errors.New("write awake mode: no database")
)

// lowPowerDrop is the drop of the runner's hold while Low Power Mode is on.
type lowPowerDrop struct {
	mu     sync.Mutex
	resume func() // nil while nothing is dropped
}

// applyLowPower ends patrol's holds while on and takes them again once not; a switched off reader of the mode reads as
// not on.
func (o *OS) applyLowPower(ctx context.Context, on bool) error {
	o.low.mu.Lock()
	defer o.low.mu.Unlock()

	on = on && !o.h.Switched(Name)

	switch {
	case on && o.low.resume == nil:
		o.low.resume = o.h.DropRunnerAwake()
	case !on && o.low.resume != nil:
		o.low.resume()
		o.low.resume = nil
	}

	return o.h.SetLowPower(ctx, on)
}

// lowPowerOn is macOS's Low Power Mode; unread counts as off.
func (o *OS) lowPowerOn(ctx context.Context) bool {
	on, _ := machine.LowPower(ctx, o.run())

	return on != nil && *on
}

// endLowPower takes the holds back and clears the heroes' view of the Mac when their reader is switched off: nothing else
// would.
func (o *OS) endLowPower(ctx context.Context) error {
	if !o.h.Switched(Name) {
		return nil
	}

	o.publishMac(nil)

	if err := o.applyLowPower(ctx, false); err != nil {
		return fmt.Errorf("%s: %w", lowPowerName, err)
	}

	return nil
}

// refresh applies Low Power Mode, reads what keeps the Mac awake, the user's mode, the lock, the display and the battery,
// and ends an expired mode; a failed read shows as the view's Error.
func (o *OS) refresh(ctx context.Context) error {
	run := o.run()
	v := &page.AwakeView{At: time.Now().Unix()}
	errs := make([]error, 0, 5) //nolint:mnd // the holds, pmset, the mode, the screen, the battery

	// Applied before pmset, so the holders read follow it.
	v.LowPower = o.lowPowerOn(ctx)
	errs = append(errs, o.applyLowPower(ctx, v.LowPower))

	out, err := run(ctx, "pmset", "-g", "assertions")
	if err == nil {
		var holders []machine.Holder

		if holders, err = machine.Parse(out, time.Now()); err == nil {
			holders, err = machine.Classify(ctx, run, holders)
			v.Holders = make([]page.AwakeHolder, 0, len(holders))

			for _, h := range holders {
				v.Holders = append(v.Holders, page.AwakeHolder{
					PID: h.PID, Process: h.Process, Kinds: h.Kinds, Name: h.Name, Since: h.Since, Cause: h.Cause, For: h.For,
				})
			}
		}
	}

	held := err == nil

	mode, until, merr := o.currentMode(ctx)
	errs = append(errs, err, merr)
	v.Mode, v.Until = string(mode), until

	v.Locked, v.DisplayOff, err = machine.Screen(ctx, run)
	battery, berr := machine.ReadBattery(ctx, run)
	errs = append(errs, err, berr)

	if err = errors.Join(errs...); err != nil {
		v.Error = strings.TrimSpace(err.Error())
	}

	publishAwake(o.h.Board(), v)
	o.publishMac(macView(v, battery, held, v.At))

	return nil
}

// setMode runs `awake-mode MODE HOURS`: it keeps the mode for HOURS, 0 for no end, and holds the Mac awake by it.
func (o *OS) setMode(ctx context.Context, arg string) (bool, error) {
	fields := strings.Fields(arg)
	if len(fields) != 2 { //nolint:mnd // MODE HOURS
		return false, errAwakeArg
	}

	mode := machine.Mode(fields[0])

	switch fields[0] {
	case modeOffArg:
		mode = machine.ModeOff
	case string(machine.ModeSystem), string(machine.ModeDisplay):
	default:
		return false, errAwakeArg
	}

	hours, err := strconv.Atoi(fields[1])
	if err != nil || hours < 0 {
		return false, errAwakeArg
	}

	var until int64
	if mode != machine.ModeOff && hours > 0 {
		until = time.Now().Add(time.Duration(hours) * time.Hour).Unix()
	}

	if werr := o.writeMode(ctx, mode, until, byUser); werr != nil {
		return false, werr
	}

	return false, errors.Join(o.hold(mode, until), o.refresh(ctx))
}

// restore applies Low Power Mode, so a start takes no hold the mode forbids, then holds the kept mode again for the time
// left, or ends one that expired while patrol was down.
func (o *OS) restore(ctx context.Context) {
	if err := o.applyLowPower(ctx, o.lowPowerOn(ctx)); err != nil {
		o.h.Board().Failf(ctx, "low-power", "%s: %v", lowPowerName, err)
	}

	mode, until, err := o.currentMode(ctx)
	if err == nil {
		err = o.hold(mode, until)
	}

	if err != nil {
		o.h.Board().Sayf("awake mode: %v", err)
	}
}

// currentMode is the kept mode and its end, 0 for none; a mode past its end is written off first.
func (o *OS) currentMode(ctx context.Context) (kept machine.Mode, end int64, err error) {
	s := o.h.Store(Name)
	if s == nil {
		return machine.ModeOff, 0, nil
	}

	var (
		mode  string
		until int64
	)

	err = s.Write().QueryRowContext(ctx, `SELECT mode, until_at FROM awake_mode WHERE id = 1`).Scan(&mode, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return machine.ModeOff, 0, nil
	}

	if err != nil {
		return machine.ModeOff, 0, fmt.Errorf("read awake mode: %w", err)
	}

	if mode == string(machine.ModeOff) || until == 0 || until > time.Now().Unix() {
		return machine.Mode(mode), until, nil
	}

	if werr := o.writeMode(ctx, machine.ModeOff, 0, byPatrol); werr != nil {
		return machine.Mode(mode), until, werr
	}

	return machine.ModeOff, 0, o.hold(machine.ModeOff, 0)
}

func (o *OS) writeMode(ctx context.Context, mode machine.Mode, until int64, by string) error {
	s := o.h.Store(Name)
	if s == nil {
		return errNoStore
	}

	err := s.Write().Tx(ctx, func(ctx context.Context, tx sdkstore.Querier) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO awake_mode (id, mode, until_at, by, at) VALUES (1, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET mode = excluded.mode, until_at = excluded.until_at, by = excluded.by, at = excluded.at`,
			string(mode), until, by, time.Now().Unix())
		if err != nil {
			return fmt.Errorf("upsert: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("write awake mode: %w", err)
	}

	return nil
}

func (o *OS) hold(mode machine.Mode, until int64) error {
	if o.c.Hold == nil {
		return nil
	}

	var end time.Time
	if until > 0 {
		end = time.Unix(until, 0)
	}

	if err := o.c.Hold.Set(mode, end); err != nil {
		return fmt.Errorf("keep the Mac awake: %w", err)
	}

	return nil
}

// drop gives up the user's hold until resume.
func (o *OS) drop() (resume func()) {
	if o.c.Hold == nil {
		return func() {}
	}

	return o.c.Hold.Drop()
}

// run is Config.Exec, else the command's stdout.
func (o *OS) run() machine.Exec {
	if o.c.Exec != nil {
		return o.c.Exec
	}

	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}
}

// publishAwake puts v on the board unless it differs from the board's view only by At or by a Since within sinceDrift.
func publishAwake(b *page.Keeper, v *page.AwakeView) {
	same := false

	b.View(func(n *page.Board) { same = sameAwake(n.Awake, v) })

	if !same {
		b.Update(func(n *page.Board) { n.Awake = v })
	}
}

func sameAwake(a, b *page.AwakeView) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Error == b.Error && a.Mode == b.Mode && a.Until == b.Until && a.Locked == b.Locked && a.DisplayOff == b.DisplayOff &&
		a.LowPower == b.LowPower && slices.EqualFunc(a.Holders, b.Holders, func(x, y page.AwakeHolder) bool {
		near := sameSince(x.Since, y.Since)
		x.Since = y.Since

		return near && reflect.DeepEqual(x, y)
	})
}

func sameSince(a, b int64) bool {
	d := a - b

	return d >= -sinceDrift && d <= sinceDrift
}

// macView is what the heroes say of v and b, nil for nothing; held says the holders were read and classified.
func macView(v *page.AwakeView, b machine.Battery, held bool, now int64) *page.MacView {
	m := page.MacView{LowPower: v.LowPower, Holders: foreignHolders(v.Holders, held, now)}

	if b.Present && b.OnBattery && (b.Percent <= lowPercent || b.Left > 0 && b.Left <= lowMinutes) {
		m.Battery = &page.MacBattery{Percent: b.Percent, Left: b.Left}
	}

	if v.LowPower && held {
		switch {
		case slices.ContainsFunc(v.Holders, func(h page.AwakeHolder) bool { return h.Cause == machine.CausePatrol }):
			m.Sleep = sleepRuns
		case len(v.Holders) == 0:
			m.Sleep = sleepMay
		}
	}

	if m.Battery == nil && !m.LowPower && len(m.Holders) == 0 {
		return nil
	}

	return &m
}

// foreignHolders lists the holders but patrol's: cmux and the user's mode at once, any other once it has held for
// foreignHeld. A caffeinate that was not classified is left out: it may be patrol's.
func foreignHolders(holders []page.AwakeHolder, classified bool, now int64) []page.MacHolder {
	var out []page.MacHolder

	for _, h := range holders {
		switch h.Cause {
		case machine.CausePatrol:
			continue
		case machine.CauseCmux, machine.CauseMode:
		default:
			if h.Since == 0 || now-h.Since < foreignHeld || !classified && h.Process == caffeinateProcess {
				continue
			}
		}

		row := page.MacHolder{Process: h.Process, Name: h.Name, Cause: h.Cause, For: h.For, Since: h.Since}

		i := slices.IndexFunc(out, func(o page.MacHolder) bool {
			o.Since = row.Since

			return o == row
		})
		if i < 0 {
			out = append(out, row)

			continue
		}

		if out[i].Since == 0 || row.Since > 0 && row.Since < out[i].Since {
			out[i].Since = row.Since
		}
	}

	slices.SortStableFunc(out, func(a, b page.MacHolder) int {
		return cmp.Or(cmp.Compare(causeRank(a.Cause), causeRank(b.Cause)), cmp.Compare(a.Since, b.Since))
	})

	return out
}

func causeRank(cause string) int {
	switch cause {
	case machine.CauseCmux:
		return 0
	case machine.CauseMode:
		return 1
	}

	return 2 //nolint:mnd // after cmux and the mode
}

// publishMac puts v on the board, nil once its reader is switched off, unless it differs only by a Since within sinceDrift.
func (o *OS) publishMac(v *page.MacView) {
	// With the switch read under it, a job run in flight cannot bring back what endLowPower cleared.
	o.low.mu.Lock()
	defer o.low.mu.Unlock()

	if o.h.Switched(Name) {
		v = nil
	}

	b := o.h.Board()
	same := false

	b.View(func(n *page.Board) { same = sameMac(n.Mac, v) })

	if !same {
		b.Update(func(n *page.Board) { n.Mac = v })
	}
}

func sameMac(a, b *page.MacView) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.LowPower == b.LowPower && a.Sleep == b.Sleep && reflect.DeepEqual(a.Battery, b.Battery) &&
		slices.EqualFunc(a.Holders, b.Holders, func(x, y page.MacHolder) bool {
			near := sameSince(x.Since, y.Since)
			x.Since = y.Since

			return near && x == y
		})
}
