package patrol

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/checks"
	"patrol/internal/cmux"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/store/storetest"
	"patrol/internal/web"
)

func listen(t *testing.T) net.Listener {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no local port in this sandbox: %v", err)
	}

	t.Cleanup(func() { _ = l.Close() })

	return l
}

// reachChecks are the unlocked check and a tcp network check on addr.
func reachChecks(addr string) string {
	return "{unlocked: {type: cmd, run: [scripts/unlocked], every: 1m, timeout: " + checkTimeout + "}, " +
		"work-net: {type: tcp, target: '" + addr + "', every: 1m, timeout: " + checkTimeout + "}}"
}

// closedAddr is outside the ephemeral range, so no parallel listen or loopback self-connect can take it.
const closedAddr = "127.0.0.1:1"

// checkState is the state the board shows for the check name.
func checkState(p *Patrol, name string) string {
	var state string

	p.board.View(func(n *dashboard.Board) {
		for i := range n.Checks {
			if n.Checks[i].Name == name {
				state = n.Checks[i].State
			}
		}
	})

	return state
}

func TestReachHoldsNetworkUntilProbed(t *testing.T) {
	t.Parallel()

	up := listen(t)
	p := pauseTestPatrol(t)
	useChecks(t, p, reachChecks(closedAddr))

	stubUnlocked(t, p, "locked")

	if err := p.runChecks(t.Context(), time.Now(), true); err != nil || !stateIs(p, "unlocked") {
		t.Fatalf("locked alone: err %v tasks down by %q", err, downBy(p, "tasks"))
	}

	stubUnlocked(t, p, "unlocked")

	if err := p.runChecks(t.Context(), time.Now(), true); err != nil || !stateIs(p, checks.WorkNet) {
		t.Fatalf("a check that does not answer: err %v tasks down by %q", err, downBy(p, "tasks"))
	}

	useChecks(t, p, reachChecks(up.Addr().String()))

	if err := p.runChecks(t.Context(), time.Now(), true); err != nil || !stateIs(p, "") {
		t.Errorf("an answering check: err %v tasks down by %q", err, downBy(p, "tasks"))
	}
}

func TestAwaitReachPublishesHolder(t *testing.T) {
	t.Parallel()

	up := listen(t)
	p := pauseTestPatrol(t)
	useChecks(t, p, reachChecks(closedAddr))
	stubUnlocked(t, p, "unlocked")

	p.startChecks(t.Context())

	if downBy(p, "tasks") != "unlocked" || checkState(p, "work-net") != "unknown" {
		t.Fatalf("no holder published before a run: down by %q check %q", downBy(p, "tasks"), checkState(p, "work-net"))
	}

	if err := p.runChecks(t.Context(), time.Now(), true); err != nil || downBy(p, "tasks") != checks.WorkNet ||
		checkState(p, "work-net") != "down" {
		t.Fatalf("a failing first run lost the holder: err %v down by %q", err, downBy(p, "tasks"))
	}

	useChecks(t, p, reachChecks(up.Addr().String()))

	if err := p.runChecks(t.Context(), time.Now(), true); err != nil || downBy(p, "tasks") != "" ||
		checkState(p, "work-net") != "up" {
		t.Errorf("an answering run kept the holder: err %v down by %q", err, downBy(p, "tasks"))
	}
}

func TestTimedOutKeepsInner(t *testing.T) {
	t.Parallel()

	inner := errors.New("first line\nsecond line")

	plain := timedOut(inner, false, time.Minute)
	if got, want := plain.Error(), "timed out after 1m0s: first line"; got != want {
		t.Fatalf("plain = %q, want %q", got, want)
	}

	slow := timedOut(inner, true, time.Minute)
	if !errors.Is(slow, errNoAnswer) || !strings.HasSuffix(slow.Error(), ": first line") || strings.Contains(slow.Error(), "second") {
		t.Fatalf("network = %q", slow)
	}

	answered := timedOut(errors.Join(inner, dispatch.ErrAnswered), true, time.Minute)
	if errors.Is(answered, errNoAnswer) || !strings.Contains(answered.Error(), "first line") {
		t.Fatalf("answered = %q", answered)
	}

	if got := timedOut(nil, false, time.Minute).Error(); got != "timed out after 1m0s" {
		t.Fatalf("nil = %q", got)
	}
}

func TestCheckReady(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()

	if err = CheckReady(ctx, db, "tasks"); err != nil {
		t.Errorf("empty table: %v", err)
	}

	write := func(ready bool, beat time.Time) {
		t.Helper()

		rows := []web.FeatureRow{{Name: "tasks", Live: true, Ready: ready, Holder: "work-net"}}
		if serr := dashboard.SaveFeatureStates(ctx, db, rows, beat.Unix(), 30*time.Second); serr != nil {
			t.Fatal(serr)
		}
	}

	write(false, time.Now())

	if err = CheckReady(ctx, db, "tasks"); !errors.Is(err, ErrOffline) || !strings.Contains(err.Error(), "work-net") {
		t.Errorf("held: %v", err)
	}

	if err = CheckReady(ctx, db, "issues"); err != nil {
		t.Errorf("another feature: %v", err)
	}

	write(false, time.Now().Add(-time.Hour))

	if err = CheckReady(ctx, db, "tasks"); err != nil {
		t.Errorf("stale row: %v", err)
	}

	write(true, time.Now())

	if err = CheckReady(ctx, db, "tasks"); err != nil {
		t.Errorf("ready: %v", err)
	}
}

const jobsCheck = "{failing: {type: jobs, fail_after: %d, hold: 1m, hold_max: 3m}}"

func TestNoteNetworkTrips(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	useChecks(t, p, fmt.Sprintf(jobsCheck, 2))

	ctx := t.Context()
	none := errNoAnswer

	p.noteNetwork(ctx, errors.New("bad token"))
	p.noteNetwork(ctx, none)

	if downBy(p, "tasks") != "" {
		t.Fatal("held before fail_after unanswered runs")
	}

	p.noteNetwork(ctx, none)

	if downBy(p, "tasks") != "failing" || downBy(p, "issues") != "" || checkState(p, "failing") != "down" {
		t.Fatalf("not held after fail_after: tasks down by %q", downBy(p, "tasks"))
	}

	if p.reg.Tick(time.Now()) || downBy(p, "tasks") != "failing" {
		t.Fatalf("hold ended early: %q", downBy(p, "tasks"))
	}
}

func TestNoteNetworkDoubles(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	useChecks(t, p, fmt.Sprintf(jobsCheck, 1))

	ctx := t.Context()
	none := errNoAnswer

	p.noteNetwork(ctx, none)

	for range 3 {
		liftHold(t, p)
		p.noteNetwork(ctx, none)

		if downBy(p, "tasks") != "failing" {
			t.Fatalf("the run after a hold: tasks down by %q", downBy(p, "tasks"))
		}
	}

	liftHold(t, p)
	p.noteNetwork(ctx, nil)

	if downBy(p, "tasks") != "" || checkState(p, "failing") != "up" {
		t.Errorf("an answer does not lift: tasks down by %q", downBy(p, "tasks"))
	}
}

// liftHold ends p's hold as if its time were up.
func liftHold(t *testing.T, p *Patrol) {
	t.Helper()

	if !p.reg.Tick(time.Now().Add(time.Hour)) {
		t.Fatal("no hold to lift")
	}

	if err := p.applyChecks(t.Context(), time.Now()); err != nil || downBy(p, "tasks") != "" {
		t.Fatalf("hold not lifted: %v %q", err, downBy(p, "tasks"))
	}
}

// boardCheck is the board's row of the check name.
func boardCheck(p *Patrol, name string) (row web.CheckRow) {
	p.board.View(func(n *dashboard.Board) {
		for i := range n.Checks {
			if n.Checks[i].Name == name {
				row = n.Checks[i]
			}
		}
	})

	return row
}

// fedChecks are the unlocked check and a network check that no probe runs: feedChecks sets their states.
const fedChecks = "{unlocked: {type: job}, work-net: {type: job}}"

// feedChecks sets the checks of states up or down in p's registry without a probe and derives the features.
func feedChecks(t *testing.T, p *Patrol, states map[string]bool) {
	t.Helper()

	now := time.Now()

	for name, ok := range states {
		if !p.reg.Feed(name, ok, "", now) {
			t.Fatalf("no fed check %q", name)
		}
	}

	noErr(t, p.applyChecks(t.Context(), now))
}

// downPatrol is a patrol whose work-net check is down and whose Mac is unlocked, both set without a probe.
func downPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := pauseTestPatrol(t)
	useChecks(t, p, fedChecks)
	feedChecks(t, p, map[string]bool{"unlocked": true, checks.WorkNet: false})

	if downBy(p, "tasks") != checks.WorkNet {
		t.Fatalf("down: %q", downBy(p, "tasks"))
	}

	return p
}

func TestCheckRunCommand(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	useChecks(t, p, "{unlocked: {type: job}, work-net: {type: tcp, target: '"+closedAddr+"', every: 1m, timeout: 500ms}}")
	p.startChecks(t.Context())

	if row := boardCheck(p, "work-net"); row.State != "unknown" || row.Every != 60 {
		t.Fatalf("before a run: %+v", row)
	}

	if _, err := p.command(t.Context(), "check-run", "work-net"); err != nil {
		t.Fatal(err)
	}

	row := boardCheck(p, "work-net")
	if row.State != "down" || row.Since == 0 || !slices.Equal(row.Features, []string{"work-net"}) {
		t.Errorf("the board's check: %+v", row)
	}

	if state := checkState(p, "unlocked"); state != "unknown" {
		t.Errorf("another check ran: unlocked %q", state)
	}

	feedChecks(t, p, map[string]bool{"unlocked": true})

	if downBy(p, "tasks") != checks.WorkNet || downBy(p, "reviews") != checks.WorkNet {
		t.Errorf("tasks down by %q, reviews by %q", downBy(p, "tasks"), downBy(p, "reviews"))
	}
}

func TestCheckRunRefused(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)

	if _, err := p.command(t.Context(), "check-run", "nosuch"); !errors.Is(err, checks.ErrUnknown) {
		t.Errorf("an unknown name: %v", err)
	}

	if _, err := p.command(t.Context(), "check-run", "failing"); !errors.Is(err, checks.ErrNotRun) {
		t.Errorf("a jobs check: %v", err)
	}
}

func TestRefuseOfflineOnDownCheck(t *testing.T) {
	t.Parallel()

	p := downPatrol(t)

	if err := p.refuseOffline(dispatch.CmdStart); !errors.Is(err, ErrOffline) {
		t.Errorf("starting a task while work-net is down: %v", err)
	}

	if err := p.refuseOffline(cmdReviewTake); !errors.Is(err, ErrOffline) {
		t.Errorf("taking a review while work-net is down: %v", err)
	}
}

func TestCheckRowsFeatures(t *testing.T) {
	t.Parallel()

	fs := map[string]Feature{
		"tasks":   {Live: []string{"internet", "work-net"}},
		"reviews": {Ready: []string{"work-net"}},
		"issues":  {Live: []string{"internet"}},
	}
	sts := []checks.Status{
		{Name: "work-net", Type: checks.TypeTCP, Every: 90 * time.Second, At: time.Unix(1700, 0)},
		{Name: "docker", Type: checks.TypeCmd, Every: time.Minute},
		{Name: "failing", Type: checks.TypeJobs},
	}

	rows := checkRows(sts, fs)
	if !slices.Equal(rows[0].Features, []string{"reviews", "tasks"}) || rows[0].Every != 90 || rows[0].At != 1700 {
		t.Errorf("work-net: %+v", rows[0])
	}

	if len(rows[1].Features) != 0 || rows[1].Every != 60 || rows[1].At != 0 {
		t.Errorf("docker: %+v", rows[1])
	}

	if rows[2].Every != 0 || rows[2].Features != nil {
		t.Errorf("jobs check: %+v", rows[2])
	}
}

// loopChecks are a work-net check on scripts/unlocked every second, a fed unlocked check and a jobs check held 3s.
const loopChecks = "{unlocked: {type: job}, work-net: {type: cmd, run: [scripts/unlocked], every: 1s, timeout: 500ms}, " +
	"failing: {type: jobs, fail_after: 1, hold: 3s, hold_max: 1m}}"

func TestChecksLoopLiftsHeldFeature(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := pauseTestPatrol(t)
		useChecks(t, p, loopChecks)
		stubUnlocked(t, p, "locked")
		feedChecks(t, p, map[string]bool{"unlocked": true})

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			p.watchChecks(ctx)
			close(done)
		}()

		defer func() {
			cancel()
			<-done
		}()

		synctest.Wait()

		if downBy(p, "tasks") != checks.WorkNet {
			t.Fatalf("a failing check: tasks down by %q", downBy(p, "tasks"))
		}

		stubUnlocked(t, p, "unlocked")
		time.Sleep(time.Second)
		synctest.Wait()

		if downBy(p, "tasks") != "" {
			t.Fatalf("one period after the check passes: tasks down by %q", downBy(p, "tasks"))
		}

		p.noteNetwork(ctx, errNoAnswer)

		if downBy(p, "tasks") != "failing" {
			t.Fatalf("an unanswered network job: tasks down by %q", downBy(p, "tasks"))
		}

		time.Sleep(4 * time.Second)
		synctest.Wait()

		if downBy(p, "tasks") != "" {
			t.Errorf("one period after the hold ends: tasks down by %q", downBy(p, "tasks"))
		}
	})
}

func TestNetworkJobRerunsStaleChecks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := pauseTestPatrol(t)
		useChecks(t, p, "{unlocked: {type: job}, work-net: {type: cmd, run: [scripts/unlocked], every: 1m, timeout: 500ms}, "+
			"other: {type: cmd, run: ['true'], every: 1m, timeout: 500ms}}")
		stubUnlocked(t, p, "locked")
		feedChecks(t, p, map[string]bool{"unlocked": true})

		past := time.Now().Add(-2 * time.Minute)
		noErr(t, p.runChecks(t.Context(), past, true))

		if downBy(p, featureGitlab) == "" {
			t.Fatal("gitlab live with work-net failing")
		}

		stubUnlocked(t, p, "unlocked")

		ran := 0

		runScheduled(t, p, dispatch.JobMRFlows, func(context.Context) error {
			ran++

			return nil
		})

		if ran != 1 || downBy(p, featureGitlab) != "" {
			t.Errorf("the gitlab job ran %d times, gitlab down by %q; want work-net rerun and the job run once", ran, downBy(p, featureGitlab))
		}

		if at := checkAt(p, "other"); !at.Equal(past) {
			t.Errorf("an unrelated overdue check ran at %s", at)
		}
	})
}

// hasProblem says the board lists a problem under key.
func hasProblem(p *Patrol, key string) bool {
	var ok bool

	p.board.View(func(n *dashboard.Board) { _, ok = n.Problems[key] })

	return ok
}

func TestChecksPassSurvivesPanic(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.checksPass(t.Context(), func(context.Context) error { panic("boom") })

	if !hasProblem(p, "panic:"+failChecksPass) {
		t.Fatal("a panicking pass left no panic:checks-pass problem")
	}

	ran := false

	p.checksPass(t.Context(), func(context.Context) error {
		ran = true

		return nil
	})

	if !ran {
		t.Error("the pass after a panic did not run")
	}
}

func TestChecksPassFailsKeyed(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := pauseTestPatrol(t)
		p.checksPass(t.Context(), func(context.Context) error { return errors.New("down") })

		if !hasProblem(p, failChecksPass) {
			t.Error("a failed pass left no checks-pass problem")
		}

		useChecks(t, p, "{unlocked: {type: job}, work-net: {type: cmd, run: [scripts/unlocked], every: 1m, timeout: 500ms}}")
		stubUnlocked(t, p, "locked")
		feedChecks(t, p, map[string]bool{"unlocked": true})
		noErr(t, p.db.Close())

		_ = p.runChecks(t.Context(), time.Now(), true)

		if !hasProblem(p, failChecksApply) {
			t.Error("a failed derivation left no checks-apply problem")
		}
	})
}

// errorEvents counts the patrol.error events in p's database.
func errorEvents(t *testing.T, p *Patrol) int {
	t.Helper()

	events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{dashboard.EventError}})
	noErr(t, err)

	return len(events)
}

func TestChecksPassStopped(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.board.SetJournal(p.db)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	p.checksPass(ctx, func(c context.Context) error {
		cancel()
		p.failApply(c, c.Err())

		return errors.Join(c.Err(), p.runChecks(c, time.Now(), true))
	})
	p.failApply(ctx, ctx.Err())
	// A stop ends the held checks before it cancels ctx.
	p.checksPass(t.Context(), func(context.Context) error { return fmt.Errorf("check: %w", proc.ErrStopped) })

	if hasProblem(p, failChecksPass) || hasProblem(p, failChecksApply) {
		t.Error("a pass cut by the stop left a problem")
	}

	if n := errorEvents(t, p); n != 0 {
		t.Errorf("%d patrol.error events after the stop, want none", n)
	}
}

func TestChecksPassTimeoutFails(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p := pauseTestPatrol(t)
		p.checksPass(t.Context(), func(c context.Context) error {
			<-c.Done()
			p.failApply(c, c.Err())

			return c.Err()
		})

		if !hasProblem(p, failChecksPass) || !hasProblem(p, failChecksApply) {
			t.Error("a pass past ChecksTimeout left no checks-pass or checks-apply problem")
		}
	})
}

func TestCmuxReportHungUp(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)

	run, stop := context.WithCancel(t.Context())
	defer stop()

	report := p.reportCmux(run)
	report("notify", cmux.ErrHungUp)

	if n := len(events()); n != 1 {
		t.Fatalf("%d patrol.error events for a hang-up while running, want 1", n)
	}

	stop()
	report("rename", cmux.ErrHungUp)

	if n := len(events()); n != 1 {
		t.Fatalf("%d patrol.error events after a hang-up in the stop, want 1", n)
	}

	report("send", errors.New("boom"))

	if n := len(events()); n != 2 {
		t.Errorf("%d patrol.error events after another failure in the stop, want 2", n)
	}
}

// checkAt is when the registry last ran the check name.
func checkAt(p *Patrol, name string) time.Time {
	sts := p.reg.Statuses()
	for i := range sts {
		if sts[i].Name == name {
			return sts[i].At
		}
	}

	return time.Time{}
}

func TestTakeEnvAcknowledgesReload(t *testing.T) {
	p := pauseTestPatrol(t)

	t.Setenv(reloadedEnv, "1")
	p.takeEnv(t.Context())

	if os.Getenv(reloadedEnv) != "" {
		t.Error("the reload mark stayed set")
	}
}
