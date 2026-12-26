package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/expert"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/usage"
)

const usageChecks = "{usage-work: {type: usage, profile: work, threshold: 90}, limit-work: {type: usage, profile: work}}"

func accountPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := pauseTestPatrol(t)
	useChecks(t, p, usageChecks)
	p.cfg.Features = accountFeatures()
	p.board.SetJournal(p.db)

	return p
}

// noUsageError checks that work's usage alert journaled no failure and raised no Garage cause.
func noUsageError(t *testing.T, p *Patrol) {
	t.Helper()

	events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{dashboard.EventError}})
	noErr(t, err)

	if len(events) != 0 {
		t.Errorf("events %+v, want no %s", events, dashboard.EventError)
	}

	if c, ok := p.board.Cause(accountAlert + "work"); ok {
		t.Errorf("cause %+v, want none: usage is an alert", c)
	}
}

func fiveHour(percent float64, status string, resets time.Time) usage.Limits {
	return usage.Limits{Status: status, Windows: []usage.Window{{Name: "five_hour", Percent: percent, ResetsAt: resets.Unix(), Status: status}}}
}

func accountProblem(p *Patrol, profile string) (count int) {
	p.board.View(func(n *dashboard.Board) {
		if pr := n.Problems[accountAlert+profile]; pr != nil {
			count = pr.Count
		}
	})

	return count
}

// noUsageAsk checks that the usage alerts filed no ask for the user.
func noUsageAsk(t *testing.T, p *Patrol) {
	t.Helper()

	asks, err := p.areaRuns().OpenAsks(t.Context())
	noErr(t, err)

	if len(asks) != 0 {
		t.Errorf("asks %+v, want none: usage is a board alert", asks)
	}
}

func TestUsageThresholdNotReady(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	reset := time.Now().Add(time.Hour)

	p.NoteLimits(ctx, "work", "", fiveHour(91, "allowed_warning", reset))

	if !p.live("tasks") || p.ready("tasks") || !p.hand("tasks") {
		t.Fatalf("tasks live %v ready %v hand %v at 91%%, want live, not ready, by hand",
			p.live("tasks"), p.ready("tasks"), p.hand("tasks"))
	}

	if got := p.holder("tasks"); !strings.Contains(got, "usage-work") || !strings.Contains(got, "work five_hour 91%") {
		t.Errorf("holder %q, want the check and the account's window", got)
	}

	if !p.ready("issues") {
		t.Error("issues stopped by the work account")
	}

	p.NoteLimits(ctx, "work", "", fiveHour(92, "allowed_warning", reset))

	if n := accountProblem(p, "work"); n != 1 {
		t.Errorf("alert raised %d times, want once", n)
	}

	noUsageError(t, p)
	noUsageAsk(t, p)
}

func TestUsageRejectedNotLive(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	reset := time.Now().Add(time.Hour)

	rejected := fiveHour(100, usage.StatusRejected, reset)
	rejected.Rejected, rejected.Until = true, reset.Unix()
	p.NoteLimits(ctx, "work", "", rejected)

	for _, f := range []string{"tasks", "reviews"} {
		if p.live(f) || p.hand(f) {
			t.Errorf("%s live %v hand %v while rejected, want neither", f, p.live(f), p.hand(f))
		}
	}

	if got := p.holder("tasks"); !strings.Contains(got, "limit-work") || !strings.Contains(got, "work five_hour rejected, resets "+clock(reset.Unix())) {
		t.Errorf("holder %q, want the check, account, window and reset time", got)
	}

	if !p.live("issues") {
		t.Error("issues stopped by the work account")
	}

	if n := accountProblem(p, "work"); n != 1 {
		t.Fatalf("alert raised %d times, want once", n)
	}

	noUsageError(t, p)
	noUsageAsk(t, p)
}

func TestUsageRejectionLiftsAtReset(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	reset := time.Now().Add(time.Hour)

	rejected := fiveHour(100, usage.StatusRejected, reset)
	rejected.Rejected, rejected.Until = true, reset.Unix()
	p.NoteLimits(ctx, "work", "", rejected)

	_, err := p.db.ExecContext(ctx, `UPDATE account_limit SET rejected_until = ? WHERE account = 'work'`, time.Now().Add(-time.Second).Unix())
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE account_usage SET utilization = 3 WHERE account = 'work'`)
	noErr(t, err)
	noErr(t, p.runChecks(ctx, time.Now(), true))

	if !p.live("tasks") || !p.ready("tasks") {
		t.Error("tasks still held after the reset time")
	}

	if n := accountProblem(p, "work"); n != 0 {
		t.Errorf("alert still up after the lift: %d", n)
	}

	noUsageAsk(t, p)
}

func TestUsageVerdict(t *testing.T) {
	t.Parallel()

	now := time.Unix(1794320000, 0)
	later, earlier := now.Add(time.Hour).Unix(), now.Add(-time.Hour).Unix()
	usageCheck := &checks.Check{Type: checks.TypeUsage, Profile: "patrol", Threshold: 90}
	limitCheck := &checks.Check{Type: checks.TypeUsage, Profile: "patrol"}

	for _, c := range []struct {
		name string
		k    *checks.Check
		acc  usage.Account
		down bool
		out  string
	}{
		{"seven_day only, past the threshold", usageCheck, usage.Account{Windows: []usage.Window{{Name: "seven_day", Percent: 95, ResetsAt: later}}},
			true, "patrol seven_day 95%, resets " + clock(later)},
		{"a window under the threshold", usageCheck, usage.Account{Windows: []usage.Window{{Name: "five_hour", Percent: 89, ResetsAt: later}}},
			false, "five_hour 89%"},
		{"a window already reset", usageCheck, usage.Account{Windows: []usage.Window{{Name: "five_hour", Percent: 99, ResetsAt: earlier}}},
			false, "no usage seen"},
		{"no data", usageCheck, usage.Account{}, false, "no usage seen"},
		{"rejected until later", limitCheck, usage.Account{RejectedUntil: later, Windows: []usage.Window{
			{Name: "seven_day", Percent: 20, ResetsAt: later}, {Name: "five_hour", Percent: 100, ResetsAt: later, Status: "rejected"}}},
			true, "patrol five_hour rejected, resets " + clock(later)},
		{"rejection past", limitCheck, usage.Account{RejectedUntil: earlier}, false, "no usage seen"},
		{"a threshold never rejects the limit check", limitCheck, usage.Account{Windows: []usage.Window{{Name: "five_hour", Percent: 99, ResetsAt: later}}},
			false, "five_hour 99%"},
	} {
		down, out := usageVerdict(c.k, &c.acc, now)
		if down != c.down || out != c.out {
			t.Errorf("%s: %v %q, want %v %q", c.name, down, out, c.down, c.out)
		}
	}
}

func TestDeliveryHeld(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	p := accountPatrol(t)
	ctx := t.Context()
	useChecks(t, p, "{limit-work: {type: usage, profile: work}, limit-patrol: {type: usage, profile: patrol}}")
	p.sessions = session.New(p.paths, p.db).WithRoles(rolestest.Must())
	noErr(t, p.sessions.Put(ctx, &session.Session{Name: "KEY", Kind: session.KindPlanner, Task: "KEY", State: session.StateRunning}))

	run := bus.OpenRow{Recipient: "steward", Channel: bus.ChannelRun, Transport: bus.TransportQueued}
	note := bus.OpenRow{Recipient: "KEY", Channel: bus.ChannelSession, Transport: bus.TransportDelivered}

	if got := p.deliveryHeld(ctx, &note); got != "" {
		t.Errorf("held %q before any rejection", got)
	}

	reset := time.Now().Add(time.Hour).Unix()
	rejected := fiveHour(100, usage.StatusRejected, time.Unix(reset, 0))
	rejected.Rejected, rejected.Until = true, reset

	for _, profile := range []string{"work", "patrol"} {
		p.NoteLimits(ctx, profile, "", rejected)
	}

	for _, o := range []bus.OpenRow{run, note} {
		if got := p.deliveryHeld(ctx, &o); !strings.Contains(got, "rejected, resets "+clock(reset)) {
			t.Errorf("%s row held %q, want the reset time", o.Channel, got)
		}
	}

	toUser, later, settled := run, note, note
	toUser.Recipient = bus.SubscriberUser
	later.NotBefore = reset
	settled.Transport = bus.TransportRead

	for _, o := range []bus.OpenRow{toUser, later, settled} {
		if got := p.deliveryHeld(ctx, &o); got != "" {
			t.Errorf("row %+v held %q, want none", o, got)
		}
	}
}

func TestWindowsRow(t *testing.T) {
	t.Parallel()

	now := time.Unix(1794320000, 0)
	acc := &usage.Account{Windows: []usage.Window{
		{Name: "past", Percent: 50, ResetsAt: now.Add(-time.Minute).Unix(), SeenAt: 7},
		{Name: "ahead", Percent: 50, ResetsAt: now.Add(time.Hour).Unix()},
		{Name: "unknown", Percent: 50},
	}}

	got := windowsRow("work", acc, now).Windows
	if len(got) != 3 || !got[0].Reset || got[1].Reset || got[2].Reset || got[0].SeenAt != 7 {
		t.Errorf("windows = %+v, want only the first reset, with its SeenAt", got)
	}
}

func TestStatuslineFeedsTheAccount(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	profiles := &session.Profiles{Dirs: map[string]session.Profile{session.RoutePatrol: {ConfigDir: "/cfg/patrol"}, session.RouteWork: {ConfigDir: "/cfg/work"}}}
	p.sessions = session.NewWith(&paths.Paths{}, nil, rolestest.Must(), nil, profiles)

	p.noteStatusline(ctx, map[string]usage.Limits{
		"/cfg/work": {Seen: time.Now().Unix(), Windows: []usage.Window{{Name: "seven_day", Percent: 55, ResetsAt: time.Now().Add(time.Hour).Unix()}}},
	})

	got, err := p.accounts().Latest(ctx)
	noErr(t, err)

	if len(got) != 1 || got[0].Key != "dir:/cfg/work" || len(got[0].Windows) != 1 || got[0].Windows[0].Name != "seven_day" {
		t.Fatalf("accounts %+v, want the work dir's account with its seven_day window", got)
	}
}

func TestNoteLimitsCompleteReplaces(t *testing.T) {
	t.Parallel()

	weekly := usage.Window{Name: "seven_day", Percent: 18}

	for _, c := range []struct {
		name    string
		windows []usage.Window
		// age is how long before the complete read the 90% was seen.
		age time.Duration
	}{
		{"session at zero", []usage.Window{{Name: "five_hour"}, weekly}, time.Minute},
		{"no session row", []usage.Window{weekly}, time.Minute},
		{"no session row, same second", []usage.Window{weekly}, 0},
	} {
		p, ctx := accountPatrol(t), t.Context()
		seen := time.Now().Unix()
		stale := fiveHour(90, "", time.Now().Add(time.Hour))
		stale.Seen = seen - int64(c.age.Seconds())
		p.NoteLimits(ctx, "work", "", stale)
		p.NoteLimits(ctx, "work", "", usage.Limits{Seen: seen, Windows: []usage.Window{weekly}})

		if p.ready("tasks") {
			t.Fatalf("%s: tasks ready after an incomplete read, want the 90%% kept", c.name)
		}

		p.NoteLimits(ctx, "work", "", usage.Limits{Seen: seen, Complete: true, Windows: c.windows})

		if !p.ready("tasks") {
			t.Errorf("%s: tasks held by %q after the reset", c.name, p.holder("tasks"))
		}

		older := fiveHour(90, "", time.Now().Add(time.Hour))
		older.Seen = seen - 120
		p.NoteLimits(ctx, "work", "", older)
		p.NoteLimits(ctx, "patrol", "", usage.Limits{Complete: true, Windows: []usage.Window{weekly}})

		wantReset(t, p, c.name)
	}
}

// wantReset checks work's five_hour is zeroed and patrol, which never stored one, has no row for it.
func wantReset(t *testing.T, p *Patrol, name string) {
	t.Helper()

	got, err := p.accounts().Latest(t.Context())
	noErr(t, err)

	byKey := map[string][]usage.Window{}
	for _, a := range got {
		byKey[a.Key] = a.Windows
	}

	if w := byKey["work"]; len(w) != 2 || w[0].Name != "five_hour" || w[0].Percent != 0 || w[0].ResetsAt != 0 {
		t.Errorf("%s: work windows %+v, want five_hour at 0%% with no reset", name, w)
	}

	if w := byKey["patrol"]; len(w) != 1 {
		t.Errorf("%s: patrol windows %+v, want no five_hour row", name, w)
	}
}

func loginDir(t *testing.T, dir, uuid string) {
	t.Helper()
	noErr(t, os.MkdirAll(dir, 0o750))
	noErr(t, os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"`+uuid+`"}}`), 0o600))
}

func TestNoteLimitsRelogin(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	root := t.TempDir()
	patrolDir, workDir := filepath.Join(root, "patrol"), filepath.Join(root, "work")
	loginDir(t, patrolDir, "uuid-patrol")
	loginDir(t, workDir, "uuid-a")

	p.sessions = session.NewWith(&paths.Paths{}, nil, rolestest.Must(), nil,
		&session.Profiles{Dirs: map[string]session.Profile{session.RoutePatrol: {ConfigDir: patrolDir}, session.RouteWork: {ConfigDir: workDir}}})

	reset := time.Now().Add(time.Hour)
	launched := p.accountOf("work")

	loginDir(t, workDir, "uuid-b")

	p.NoteLimits(ctx, "work", launched, fiveHour(40, "allowed", reset))
	p.NoteLimits(ctx, "work", "", fiveHour(60, "allowed", reset))
	p.noteStatusline(ctx, map[string]usage.Limits{workDir: {Seen: time.Now().Unix(), Windows: []usage.Window{{Name: "seven_day", Percent: 7}}}})

	got, err := p.accounts().Latest(ctx)
	noErr(t, err)

	byKey := map[string]usage.Account{}
	for _, a := range got {
		byKey[a.Key] = a
	}

	if a := byKey["uuid-a"]; len(a.Windows) != 1 || a.Windows[0].Percent != 40 {
		t.Errorf("account a = %+v, want the run launched under it", a)
	}

	if b := byKey["uuid-b"]; len(b.Windows) != 2 {
		t.Errorf("account b = %+v, want the later run and the statusline", b)
	}

	if _, ok := byKey["work"]; ok {
		t.Error("limits filed under the profile name")
	}

	if acc := p.accountOf("work"); acc != "uuid-b" {
		t.Errorf("widget account = %q, want uuid-b", acc)
	}
}

func TestRefuseOfflineHand(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	reset := time.Now().Add(time.Hour)
	cmds := []string{dispatch.CmdStart, dispatch.CmdTaskChat, cmdReviewTake}

	p.NoteLimits(ctx, "work", "", fiveHour(95, "allowed_warning", reset))

	for _, cmd := range cmds {
		if err := p.refuseOffline(cmd); err != nil {
			t.Errorf("%s at the threshold: %v", cmd, err)
		}
	}

	rejected := fiveHour(100, usage.StatusRejected, reset)
	rejected.Rejected, rejected.Until = true, reset.Unix()
	p.NoteLimits(ctx, "work", "", rejected)

	for _, cmd := range cmds {
		if err := p.refuseOffline(cmd); !errors.Is(err, ErrOffline) || !strings.Contains(err.Error(), "limit-work") {
			t.Errorf("%s while rejected: %v, want ErrOffline naming limit-work", cmd, err)
		}
	}
}

func TestAskRefusedWhileLimited(t *testing.T) {
	t.Parallel()

	p, ctx := accountPatrol(t), t.Context()
	reset := time.Now().Add(time.Hour)
	root := t.TempDir()
	patrolDir, workDir := filepath.Join(root, "patrol"), filepath.Join(root, "work")
	loginDir(t, patrolDir, "uuid-patrol")
	loginDir(t, workDir, "uuid-work")

	p.cfg.Areas = area.Areas{{Agent: "mechanic", Scope: area.ScopePatrol}}
	p.sessions = session.NewWith(&paths.Paths{}, nil, rolestest.Must(), nil, &session.Profiles{
		Dirs:       map[string]session.Profile{session.RoutePatrol: {ConfigDir: patrolDir}, session.RouteWork: {ConfigDir: workDir}},
		WorkAgents: []string{"mechanic"},
	})

	rejected := fiveHour(100, usage.StatusRejected, reset)
	rejected.Rejected, rejected.Until = true, reset.Unix()
	p.NoteLimits(ctx, "work", "", rejected)

	dir := filepath.Join(p.paths.Root, ".claude", "agents")
	noErr(t, os.MkdirAll(dir, 0o750))
	noErr(t, os.WriteFile(filepath.Join(dir, "mechanic.md"), []byte("# mechanic\n"), 0o600))

	_, err := p.Ask(ctx, &expert.Caller{}, "mechanic", "", "why?")
	if !errors.Is(err, usage.ErrLimited) || !strings.Contains(err.Error(), clock(reset.Unix())) {
		t.Fatalf("Ask = %v, want ErrLimited naming %s", err, clock(reset.Unix()))
	}

	if _, ok := p.limitRejected(ctx, session.RoutePatrol); ok {
		t.Error("the patrol account counts as rejected")
	}
}
