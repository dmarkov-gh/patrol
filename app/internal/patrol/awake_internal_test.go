package patrol

import (
	"context"
	"testing"
	"time"

	"patrol/internal/awake"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/web"
)

type awakeTake struct {
	mode awake.Mode
	d    time.Duration
}

// awakeRig counts the user holds its patrols take and answers the os commands as a locked Mac with its screen off.
type awakeRig struct {
	takes []awakeTake
	held  int
}

func (r *awakeRig) use(p *Patrol) *Patrol {
	p.board = dashboard.NewKeeper("", testManifest(), testSpecs())
	p.userAwake = awake.NewUserHold(func(mode awake.Mode, _ int, d time.Duration) (func(), error) {
		r.takes = append(r.takes, awakeTake{mode, d})
		r.held++

		return func() { r.held-- }, nil
	})
	p.osExec = func(_ context.Context, name string, _ ...string) ([]byte, error) {
		switch name {
		case "ioreg":
			return []byte(`"IOConsoleLocked" = Yes`), nil
		case "osascript":
			return []byte("1\n"), nil
		}

		return []byte("Listed by owning process:\n"), nil
	}

	return p
}

func awakeOf(p *Patrol) (v web.AwakeView) {
	p.board.View(func(n *dashboard.Board) { v = *n.Awake })

	return v
}

func awakeRow(t *testing.T, p *Patrol) (mode string, until int64) {
	t.Helper()

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT mode, until_at FROM awake_mode WHERE id = 1`).Scan(&mode, &until))

	return mode, until
}

func TestAwakeMode(t *testing.T) {
	t.Parallel()

	r := &awakeRig{}
	ctx := t.Context()
	p := r.use(movePatrol(t))

	_, err := p.setAwakeMode(ctx, "display 4")
	noErr(t, err)

	mode, until := awakeRow(t, p)
	if left := until - time.Now().Unix(); mode != "display" || left < 4*3600-5 || left > 4*3600 {
		t.Fatalf("row %q until %d, want display in 4h", mode, until)
	}

	if len(r.takes) != 1 || r.takes[0].mode != awake.ModeDisplay || r.takes[0].d < 4*time.Hour-5*time.Second || r.held != 1 {
		t.Fatalf("takes %+v, %d held", r.takes, r.held)
	}

	if v := awakeOf(p); v.Mode != "display" || v.Until != until || !v.Locked || !v.DisplayOff || v.Error != "" {
		t.Fatalf("view %+v", v)
	}

	n := r.use(&Patrol{manifest: testManifest(), db: p.db, cfg: p.cfg})
	n.restoreAwake(ctx)

	if len(r.takes) != 2 || r.takes[1].mode != awake.ModeDisplay || r.held != 2 {
		t.Fatalf("after restart: takes %+v, %d held", r.takes, r.held)
	}

	_, err = p.db.ExecContext(ctx, `UPDATE awake_mode SET until_at = ? WHERE id = 1`, time.Now().Unix()-1)
	noErr(t, err)
	noErr(t, n.refreshAwake(ctx))

	if mode, until = awakeRow(t, p); mode != "" || until != 0 || r.held != 1 || awakeOf(n).Mode != "" {
		t.Fatalf("expired: row %q until %d, %d held, view %+v", mode, until, r.held, awakeOf(n))
	}
}

func TestAwakeCommands(t *testing.T) {
	t.Parallel()

	r := &awakeRig{}
	p := r.use(movePatrol(t))

	for _, arg := range []string{"system 0", "off 0"} {
		_, err := p.setAwakeMode(t.Context(), arg)
		noErr(t, err)
	}

	if mode, until := awakeRow(t, p); mode != "" || until != 0 || len(r.takes) != 1 || r.held != 0 {
		t.Fatalf("off: row %q until %d, takes %+v, %d held", mode, until, r.takes, r.held)
	}

	for _, arg := range []string{"", "awake 1", "system x", "system -1"} {
		if _, err := p.setAwakeMode(t.Context(), arg); err == nil {
			t.Errorf("awake-mode %q ran", arg)
		}
	}

	if key, lock := actionKey(dispatch.CmdAwakeMode, "system 1"); key != dispatch.CmdAwakeMode || lock {
		t.Errorf("actionKey(%s) = %q, %v", dispatch.CmdAwakeMode, key, lock)
	}
}
