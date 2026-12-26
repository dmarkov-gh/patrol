package os

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/awake"
	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/release"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/page"
	"patrol/sdk/sdktest"
)

type awakeTake struct {
	mode awake.Mode
	d    time.Duration
}

// fakeHost counts the runner's holds and keeps what the sessions were told; off is the user's switch.
type fakeHost struct {
	db          *sql.DB
	board       *dashboard.Keeper
	runner      *awake.Keeper
	off, low    bool
	runnerHolds int
}

func (h *fakeHost) Board() *page.Keeper { return h.board }

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore(Name, h.db)
}

func (h *fakeHost) Switched(string) bool { return h.off }

func (h *fakeHost) DropRunnerAwake() (resume func()) { return h.runner.Drop() }

func (h *fakeHost) SetLowPower(_ context.Context, on bool) error {
	h.low = on

	return nil
}

// awakeRig counts the user holds its modules take and answers the os commands as a locked Mac with its screen off.
type awakeRig struct {
	host  *fakeHost
	takes []awakeTake
	held  int
	// lowPower is the mode script's reply, "" for a failed read.
	lowPower string
	// pmset is its reply, "" for no holder; pmsetErr and psErr fail those commands.
	pmset           string
	pmsetErr, psErr error
	// batt is the battery's reply, "" for a Mac on mains; battErr fails it.
	batt    string
	battErr error
}

func newRig(t *testing.T) *awakeRig {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	noErr(t, err)

	h := &fakeHost{db: db, board: dashboard.NewKeeper("", nil, nil)}
	h.runner = awake.NewKeeper(func(int) (func(), error) {
		h.runnerHolds++

		return func() { h.runnerHolds-- }, nil
	})

	return &awakeRig{host: h}
}

// module is a module over the rig's host, with a user hold of its own.
func (r *awakeRig) module() *OS {
	hold := awake.NewUserHold(func(mode awake.Mode, _ int, d time.Duration) (func(), error) {
		r.takes = append(r.takes, awakeTake{mode, d})
		r.held++

		return func() { r.held-- }, nil
	})

	return New(r.host, Config{Hold: hold, Exec: r.exec})
}

func (r *awakeRig) exec(_ context.Context, name string, args ...string) ([]byte, error) {
	if strings.Contains(strings.Join(args, " "), "isLowPowerModeEnabled") {
		if r.lowPower == "" {
			return nil, errors.ErrUnsupported
		}

		return []byte(r.lowPower + "\n"), nil
	}

	if name == "pmset" && slices.Contains(args, "batt") {
		return []byte(cmp.Or(r.batt, "Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t10%; charging; 1:05 remaining present: true\n")),
			r.battErr
	}

	switch name {
	case "ioreg":
		return []byte(`"IOConsoleLocked" = Yes`), nil
	case "osascript":
		return []byte("1\n"), nil
	case "ps":
		return nil, r.psErr
	}

	return []byte("Listed by owning process:\n" + r.pmset), r.pmsetErr
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func (r *awakeRig) view() (v page.AwakeView) {
	r.host.board.View(func(n *page.Board) { v = *n.Awake })

	return v
}

func (r *awakeRig) mac() (v *page.MacView) {
	r.host.board.View(func(n *page.Board) { v = n.Mac })

	return v
}

func (r *awakeRig) row(t *testing.T) (mode string, until int64) {
	t.Helper()

	noErr(t, r.host.db.QueryRowContext(t.Context(), `SELECT mode, until_at FROM awake_mode WHERE id = 1`).Scan(&mode, &until))

	return mode, until
}

func TestAwakeMode(t *testing.T) {
	t.Parallel()

	r := newRig(t)
	ctx := t.Context()
	o := r.module()

	_, err := o.Module().Commands[0].Run(ctx, "display 4")
	noErr(t, err)

	mode, until := r.row(t)
	if left := until - time.Now().Unix(); mode != "display" || left < 4*3600-5 || left > 4*3600 {
		t.Fatalf("row %q until %d, want display in 4h", mode, until)
	}

	if len(r.takes) != 1 || r.takes[0].mode != awake.ModeDisplay || r.takes[0].d < 4*time.Hour-5*time.Second || r.held != 1 {
		t.Fatalf("takes %+v, %d held", r.takes, r.held)
	}

	if v := r.view(); v.Mode != "display" || v.Until != until || !v.Locked || !v.DisplayOff || v.Error != "" {
		t.Fatalf("view %+v", v)
	}

	n := r.module().Module()
	n.Start(ctx)

	if len(r.takes) != 2 || r.takes[1].mode != awake.ModeDisplay || r.held != 2 {
		t.Fatalf("after restart: takes %+v, %d held", r.takes, r.held)
	}

	_, err = r.host.db.ExecContext(ctx, `UPDATE awake_mode SET until_at = ? WHERE id = 1`, time.Now().Unix()-1)
	noErr(t, err)
	noErr(t, n.Jobs[0].Run(ctx))

	if mode, until = r.row(t); mode != "" || until != 0 || r.held != 1 || r.view().Mode != "" {
		t.Fatalf("expired: row %q until %d, %d held, view %+v", mode, until, r.held, r.view())
	}
}

func TestModuleDrop(t *testing.T) {
	t.Parallel()

	r := newRig(t)
	o := r.module()

	_, err := o.setMode(t.Context(), "system 0")
	noErr(t, err)

	resume := o.Module().Drop()

	if r.held != 0 {
		t.Fatalf("%d held after the drop", r.held)
	}

	resume()

	if r.held != 1 {
		t.Fatalf("%d held after the resume", r.held)
	}
}

func TestRefreshAwakeLowPower(t *testing.T) {
	t.Parallel()

	r := newRig(t)
	o := r.module()

	for _, c := range []struct {
		reply string
		want  bool
	}{{"true", true}, {"false", false}, {"true", true}, {"", false}, {"yes", false}} {
		r.lowPower = c.reply

		noErr(t, o.refresh(t.Context()))

		if v := r.view(); v.LowPower != c.want || v.Error != "" {
			t.Errorf("reply %q: low power %v, error %q, want %v and none", c.reply, v.LowPower, v.Error, c.want)
		}
	}
}

func TestLowPowerDropsHolds(t *testing.T) {
	t.Parallel()

	r := newRig(t)
	r.lowPower = "true"
	o := r.module()

	defer r.host.runner.Hold()()

	// The user's Awake mode holds through every reading.
	noErr(t, o.hold(awake.ModeSystem, 0))

	want := func(step string, n int) {
		t.Helper()

		if r.host.runnerHolds != n || r.host.low != (n == 0) || r.held != 1 {
			t.Fatalf("%s: %d runner holds, want %d; sessions told %v; %d user holds, want 1",
				step, r.host.runnerHolds, n, r.host.low, r.held)
		}
	}

	noErr(t, o.applyLowPower(t.Context(), o.lowPowerOn(t.Context())))
	want("low power on", 0)

	for _, c := range []struct {
		reply string
		held  int
	}{{"true", 0}, {"false", 1}, {"true", 0}, {"", 1}, {"true", 0}} {
		r.lowPower = c.reply

		noErr(t, o.refresh(t.Context()))
		want("reply "+c.reply, c.held)
	}

	noErr(t, o.Module().Switched(t.Context()))
	want("switched on", 0)

	r.host.off = true

	noErr(t, o.Module().Switched(t.Context()))
	want("reader switched off", 1)
	noErr(t, o.refresh(t.Context()))
	want("switched off, mode on", 1)
}

func TestRefreshAwakeErrors(t *testing.T) {
	t.Parallel()

	r := newRig(t)
	r.pmset = "   pid 7(caffeinate): [0x1] 00:00:01 PreventSystemSleep named: \"x\"\n"
	o := r.module()

	r.psErr = errors.New("ps refused")

	noErr(t, o.refresh(t.Context()))

	if v := r.view(); !strings.Contains(v.Error, "ps refused") || len(v.Holders) != 1 || v.Holders[0].Cause != "" {
		t.Errorf("failed ps: %+v", v)
	}

	r.psErr, r.pmsetErr = nil, errors.New("pmset refused")

	noErr(t, o.refresh(t.Context()))

	if v := r.view(); !strings.Contains(v.Error, "pmset refused") || len(v.Holders) != 0 {
		t.Errorf("failed pmset: %+v", v)
	}

	r.pmsetErr, r.battErr = nil, errors.New("batt refused")
	r.pmset, r.lowPower = cmuxHolds, "true"

	noErr(t, o.refresh(t.Context()))

	if v := r.view(); !strings.Contains(v.Error, "batt refused") {
		t.Errorf("failed battery: %+v", v)
	}

	if m := r.mac(); m == nil || m.Battery != nil || !m.LowPower || len(m.Holders) != 1 {
		t.Errorf("failed battery: mac %+v, want the mode and the holder", m)
	}
}

const cmuxHolds = "   pid 7(cmux): [0x1] 00:00:09 PreventUserIdleSystemSleep named: \"cmux Keep Mac Awake\"\n"

func TestMacView(t *testing.T) {
	t.Parallel()

	const now = 1_800_000_000

	holder := func(process, cause string, age int64) page.AwakeHolder {
		return page.AwakeHolder{Process: process, Cause: cause, Since: now - age}
	}
	row := func(process, cause string, age int64) page.MacHolder {
		return page.MacHolder{Process: process, Cause: cause, Since: now - age}
	}
	unmarked := holder("caffeinate", "", 900)
	unknown := page.AwakeHolder{Process: "player"}
	low := func(percent, left int) *page.MacView {
		return &page.MacView{Battery: &page.MacBattery{Percent: percent, Left: left}}
	}

	for _, c := range []struct {
		name    string
		battery awake.Battery
		low     bool
		failed  bool
		holders []page.AwakeHolder
		want    *page.MacView
	}{
		{name: "nothing to say"},
		{name: "20 %", battery: awake.Battery{Present: true, OnBattery: true, Percent: 20}, want: low(20, 0)},
		{name: "21 %", battery: awake.Battery{Present: true, OnBattery: true, Percent: 21}},
		{name: "30 min", battery: awake.Battery{Present: true, OnBattery: true, Percent: 50, Left: 30}, want: low(50, 30)},
		{name: "31 min", battery: awake.Battery{Present: true, OnBattery: true, Percent: 50, Left: 31}},
		{name: "on mains", battery: awake.Battery{Present: true, Percent: 5, Left: 10}},
		{name: "no battery", battery: awake.Battery{OnBattery: true}},
		{
			name:    "cmux and the mode at once, another program after 10 min",
			holders: []page.AwakeHolder{holder("player", "", 599), holder("rsync", "", 600), holder("caffeinate", "mode", 1), holder("cmux", "cmux", 0)},
			want:    &page.MacView{Holders: []page.MacHolder{row("cmux", "cmux", 0), row("caffeinate", "mode", 1), row("rsync", "", 600)}},
		},
		{
			name:    "the oldest of one name, the oldest first",
			holders: []page.AwakeHolder{holder("a", "", 700), holder("b", "", 800), holder("a", "", 900)},
			want:    &page.MacView{Holders: []page.MacHolder{row("a", "", 900), row("b", "", 800)}},
		},
		{name: "an unknown age and patrol's", holders: []page.AwakeHolder{unknown, holder("caffeinate", "patrol", 9000)}},
		{name: "low power, nothing holds", low: true, want: &page.MacView{LowPower: true, Sleep: "may"}},
		{
			name: "low power, a run holds", low: true, holders: []page.AwakeHolder{holder("caffeinate", "patrol", 60)},
			want: &page.MacView{LowPower: true, Sleep: "runs"},
		},
		{name: "low power, a young holder", low: true, holders: []page.AwakeHolder{holder("player", "", 5)}, want: &page.MacView{LowPower: true}},
		{name: "low power, holders unread", low: true, failed: true, want: &page.MacView{LowPower: true}},
		{name: "an unmarked caffeinate", holders: []page.AwakeHolder{unmarked}, want: &page.MacView{Holders: []page.MacHolder{row("caffeinate", "", 900)}}},
		{name: "an unmarked caffeinate after a failed ps", failed: true, holders: []page.AwakeHolder{unmarked}},
	} {
		if got := macView(&page.AwakeView{LowPower: c.low, Holders: c.holders}, c.battery, !c.failed, now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestMacKey(t *testing.T) {
	t.Parallel()

	routes := map[string][]string{}

	for _, s := range Declaration().Sections {
		routes[s.Key] = s.Routes
	}

	if !slices.Equal(routes["mac"], []string{"*"}) || !slices.Equal(routes["awake"], []string{"patrol"}) {
		t.Errorf("mac goes to %q, awake to %q", routes["mac"], routes["awake"])
	}

	r := newRig(t)
	r.pmset = cmuxHolds
	o := r.module()

	noErr(t, o.refresh(t.Context()))

	first := r.mac()
	if first == nil || len(first.Holders) != 1 || first.Holders[0].Cause != awake.CauseCmux {
		t.Fatalf("mac %+v, want cmux's hold", first)
	}

	r.host.board.View(func(n *page.Board) {
		if d := dashboard.Build(n, nil, "", &release.Tagging{}); !reflect.DeepEqual(d.Mac, first) {
			t.Errorf("the page gets %+v, want %+v", d.Mac, first)
		}
	})

	r.pmset = strings.Replace(cmuxHolds, "00:00:09", "00:00:10", 1)

	noErr(t, o.refresh(t.Context()))

	if r.mac() != first {
		t.Error("the same content was published again")
	}

	r.batt = "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t18%; discharging; 0:25 remaining present: true\n"

	noErr(t, o.refresh(t.Context()))

	if m := r.mac(); m == nil || m.Battery == nil || *m.Battery != (page.MacBattery{Percent: 18, Left: 25}) {
		t.Errorf("mac %+v, want the low battery", m)
	}

	r.host.off = true

	noErr(t, o.Module().Switched(t.Context()))

	if m := r.mac(); m != nil {
		t.Errorf("switched off: mac %+v", m)
	}

	noErr(t, o.refresh(t.Context()))

	if m := r.mac(); m != nil {
		t.Errorf("a run after the switch: mac %+v", m)
	}
}

func TestAwakeCommands(t *testing.T) {
	t.Parallel()

	r := newRig(t)
	o := r.module()

	for _, arg := range []string{"system 0", "off 0"} {
		_, err := o.setMode(t.Context(), arg)
		noErr(t, err)
	}

	if mode, until := r.row(t); mode != "" || until != 0 || len(r.takes) != 1 || r.held != 0 {
		t.Fatalf("off: row %q until %d, takes %+v, %d held", mode, until, r.takes, r.held)
	}

	for _, arg := range []string{"", "awake 1", "system x", "system -1"} {
		if _, err := o.setMode(t.Context(), arg); err == nil {
			t.Errorf("awake-mode %q ran", arg)
		}
	}

	r.host.db = nil

	if _, err := o.setMode(t.Context(), "system 0"); !errors.Is(err, errNoStore) {
		t.Errorf("without a database: %v", err)
	}
}

func TestPublishAwakeSkipsSame(t *testing.T) {
	t.Parallel()

	b := dashboard.NewKeeper("", nil, nil)
	calls := 0

	b.OnChange(func(...sdk.Topic) { calls++ })

	view := func(at, since int64, name string) *page.AwakeView {
		return &page.AwakeView{At: at, Holders: []page.AwakeHolder{{PID: 1, Process: name, Kinds: []string{"PreventUserIdleSystemSleep"}, Since: since}}}
	}

	for _, c := range []struct {
		name  string
		v     *page.AwakeView
		calls int
	}{
		{"first", view(100, 50, "caffeinate"), 1},
		{"only At and a 1 s drift", view(130, 51, "caffeinate"), 1},
		{"a 5 s drift", view(160, 56, "caffeinate"), 2},
		{"another holder", view(190, 56, "other"), 3},
		{"an error", &page.AwakeView{At: 220, Error: "pmset failed"}, 4},
		{"a mode", &page.AwakeView{At: 250, Error: "pmset failed", Mode: "system"}, 5},
		{"its end", &page.AwakeView{At: 280, Error: "pmset failed", Mode: "system", Until: 900}, 6},
		{"locked", &page.AwakeView{At: 310, Error: "pmset failed", Mode: "system", Until: 900, Locked: true}, 7},
		{"screen off", &page.AwakeView{At: 340, Error: "pmset failed", Mode: "system", Until: 900, Locked: true, DisplayOff: true}, 8},
		{"only At", &page.AwakeView{At: 370, Error: "pmset failed", Mode: "system", Until: 900, Locked: true, DisplayOff: true}, 8},
		{"low power", &page.AwakeView{At: 400, Error: "pmset failed", Mode: "system", Until: 900, Locked: true, DisplayOff: true,
			LowPower: true}, 9},
	} {
		publishAwake(b, c.v)

		if calls != c.calls {
			t.Errorf("%s: %d updates, want %d", c.name, calls, c.calls)
		}
	}
}
