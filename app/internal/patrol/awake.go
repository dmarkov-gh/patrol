package patrol

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/awake"
	"patrol/internal/dashboard"
	"patrol/internal/store"
	"patrol/internal/web"
)

const (
	// sinceDrift is how many seconds a holder's Since moves between readings of an unchanged holder: awake.Parse derives it from now.
	sinceDrift = 2
	modeOffArg = "off"
)

var errAwakeArg = errors.New("usage: awake-mode off|system|display HOURS")

// refreshAwake reads `pmset -g assertions` for what keeps the Mac awake, the user's mode, the lock and the display; it
// ends an expired mode. A failed read shows as the view's Error.
func (p *Patrol) refreshAwake(ctx context.Context) error {
	run := p.runOS()
	v := &web.AwakeView{At: time.Now().Unix()}
	errs := make([]error, 0, 3) //nolint:mnd // pmset, the mode, the screen

	out, err := run(ctx, "pmset", "-g", "assertions")
	if err == nil {
		var holders []awake.Holder

		if holders, err = awake.Parse(out, time.Now()); err == nil {
			v.Holders = make([]web.AwakeHolder, 0, len(holders))

			for _, h := range holders {
				v.Holders = append(v.Holders, web.AwakeHolder(h))
			}
		}
	}

	mode, until, merr := p.currentAwake(ctx)
	errs = append(errs, err, merr)
	v.Mode, v.Until = string(mode), until

	v.Locked, v.DisplayOff, err = awake.Screen(ctx, run)
	errs = append(errs, err)

	if err = errors.Join(errs...); err != nil {
		v.Error = strings.TrimSpace(err.Error())
	}

	publishAwake(p.board, v)

	return nil
}

// setAwakeMode runs `awake-mode MODE HOURS`: it keeps the mode for HOURS, 0 for no end, and holds the Mac awake by it.
func (p *Patrol) setAwakeMode(ctx context.Context, arg string) (bool, error) {
	fields := strings.Fields(arg)
	if len(fields) != 2 { //nolint:mnd // MODE HOURS
		return false, errAwakeArg
	}

	mode := awake.Mode(fields[0])

	switch fields[0] {
	case modeOffArg:
		mode = awake.ModeOff
	case string(awake.ModeSystem), string(awake.ModeDisplay):
	default:
		return false, errAwakeArg
	}

	hours, err := strconv.Atoi(fields[1])
	if err != nil || hours < 0 {
		return false, errAwakeArg
	}

	var until int64
	if mode != awake.ModeOff && hours > 0 {
		until = time.Now().Add(time.Duration(hours) * time.Hour).Unix()
	}

	if werr := p.writeAwakeMode(ctx, mode, until, userName); werr != nil {
		return false, werr
	}

	return false, errors.Join(p.holdAwake(mode, until), p.refreshAwake(ctx))
}

// restoreAwake takes the hold of the kept mode again for the time left, or ends a mode that expired while patrol was down.
func (p *Patrol) restoreAwake(ctx context.Context) {
	mode, until, err := p.currentAwake(ctx)
	if err == nil {
		err = p.holdAwake(mode, until)
	}

	if err != nil {
		p.board.Sayf("awake mode: %v", err)
	}
}

// currentAwake is the kept mode and its end, 0 for none; a mode past its end is written off first.
func (p *Patrol) currentAwake(ctx context.Context) (awake.Mode, int64, error) {
	if p.db == nil {
		return awake.ModeOff, 0, nil
	}

	var (
		mode  string
		until int64
	)

	err := p.db.QueryRowContext(ctx, `SELECT mode, until_at FROM awake_mode WHERE id = 1`).Scan(&mode, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return awake.ModeOff, 0, nil
	}

	if err != nil {
		return awake.ModeOff, 0, fmt.Errorf("read awake mode: %w", err)
	}

	if mode == string(awake.ModeOff) || until == 0 || until > time.Now().Unix() {
		return awake.Mode(mode), until, nil
	}

	if werr := p.writeAwakeMode(ctx, awake.ModeOff, 0, patrolName); werr != nil {
		return awake.Mode(mode), until, werr
	}

	return awake.ModeOff, 0, p.holdAwake(awake.ModeOff, 0)
}

func (p *Patrol) writeAwakeMode(ctx context.Context, mode awake.Mode, until int64, by string) error {
	err := store.Tx(ctx, p.db, func(ctx context.Context, tx *sql.Tx) error {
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

func (p *Patrol) holdAwake(mode awake.Mode, until int64) error {
	if p.userAwake == nil {
		return nil
	}

	var end time.Time
	if until > 0 {
		end = time.Unix(until, 0)
	}

	if err := p.userAwake.Set(mode, end); err != nil {
		return fmt.Errorf("keep the Mac awake: %w", err)
	}

	return nil
}

// runOS is osExec, else the command's stdout.
func (p *Patrol) runOS() awake.Exec {
	if p.osExec != nil {
		return p.osExec
	}

	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}
}

// publishAwake puts v on the board unless it differs from the board's view only by At or by a Since within sinceDrift.
func publishAwake(b *dashboard.Keeper, v *web.AwakeView) {
	same := false

	b.View(func(n *dashboard.Board) { same = sameAwake(n.Awake, v) })

	if !same {
		b.Update(func(n *dashboard.Board) { n.Awake = v })
	}
}

func sameAwake(a, b *web.AwakeView) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Error == b.Error && a.Mode == b.Mode && a.Until == b.Until && a.Locked == b.Locked && a.DisplayOff == b.DisplayOff &&
		slices.EqualFunc(a.Holders, b.Holders, func(x, y web.AwakeHolder) bool {
			d := x.Since - y.Since
			x.Since = y.Since

			return d >= -sinceDrift && d <= sinceDrift && reflect.DeepEqual(x, y)
		})
}
