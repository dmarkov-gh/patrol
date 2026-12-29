package patrol

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/jobrun"
	"patrol/internal/leader"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestMemoStampReadsOncePerTTL(t *testing.T) {
	t.Parallel()

	calls := 0
	f := func(context.Context) (string, error) {
		calls++

		return "s", nil
	}

	long := memoStamp(f, time.Hour)
	for range 3 {
		if got, err := long(t.Context()); err != nil || got != "s" {
			t.Fatalf("stamp = %q, %v", got, err)
		}
	}

	if calls != 1 {
		t.Errorf("calls within ttl = %d, want 1", calls)
	}

	calls = 0
	none := memoStamp(f, 0)

	for range 3 {
		_, _ = none(t.Context())
	}

	if calls != 3 {
		t.Errorf("calls with ttl 0 = %d, want 3", calls)
	}
}

var errBusy = errors.New("busy")

func TestMemoStampKeepsNoError(t *testing.T) {
	t.Parallel()

	calls := 0
	f := func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return "", errBusy
		}

		return "s", nil
	}

	memo := memoStamp(f, time.Hour)
	if _, err := memo(t.Context()); err == nil {
		t.Fatal("error not returned")
	}

	if got, err := memo(t.Context()); err != nil || got != "s" || calls != 2 {
		t.Errorf("after error: %q, %v, %d calls; want a retry", got, err, calls)
	}
}

func areasStamps(t *testing.T, p *Patrol) map[string]func(context.Context) (string, error) {
	t.Helper()

	stamps := map[string]func(context.Context) (string, error){}

	secs := p.boardSections()
	for i := range secs {
		s := &secs[i]
		switch s.Key {
		case keyAreas, keyMechanicRun, keyOtherJobs, keyCauses, keyErrors:
			stamps[s.Key] = s.Stamp
		}
	}

	if len(stamps) != 5 {
		t.Fatalf("sections with an areas stamp = %d, want 5", len(stamps))
	}

	return stamps
}

func TestBoardSectionsShareAreasStamp(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := t.Context()
	stamps := areasStamps(t, p)

	first, err := stamps[keyAreas](ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = p.db.ExecContext(ctx, `INSERT INTO job_run (job, owner, feature, started) VALUES ('store/check-app', 'keeper', 'f', 1)`); err != nil {
		t.Fatal(err)
	}

	for key, stamp := range stamps {
		if got, serr := stamp(ctx); serr != nil || got != first {
			t.Errorf("%s stamp = %q, %v; want the kept %q: areasStamp ran again", key, got, serr, first)
		}
	}

	fresh, err := p.areasStamp(ctx)
	if err != nil || fresh == first {
		t.Errorf("areasStamp after an insert = %q, %v; want it to move", fresh, err)
	}
}

func areasStampOf(t *testing.T, p *Patrol) string {
	t.Helper()

	s, err := p.areasStamp(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func TestAreasStampIgnoresPatrolJobRuns(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	before := areasStampOf(t, p)

	_, err := p.db.ExecContext(t.Context(),
		`INSERT INTO job_run (id, job, owner, feature, started, ended, status) VALUES (1, 'refresh', 'patrol', 'f', 10, 11, 'done')`)
	if err != nil {
		t.Fatal(err)
	}

	if got := areasStampOf(t, p); got != before {
		t.Errorf("areasStamp after a patrol job's run = %q, want the kept %q", got, before)
	}
}

func TestAreasStampMovesOnRuleCites(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	before := areasStampOf(t, p)

	_, err := p.db.ExecContext(ctx, `INSERT INTO event (at, kind, actor, text, payload)
		VALUES (unixepoch(), ?, 'designer', 'x', '{"rule":"one-row","item":7}')`, tracker.EventCited)
	if err != nil {
		t.Fatal(err)
	}

	if err = p.CountRuleCites(ctx); err != nil {
		t.Fatal(err)
	}

	if got := areasStampOf(t, p); got == before {
		t.Errorf("areasStamp %q did not move on a recount", got)
	}

	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: tracker.RoleDesigner})

	d := &web.Dashboard{}
	if _, err = p.areaBoard().Cards(ctx, d, p.areaRuns(), p.scripts(), p.db); err != nil {
		t.Fatal(err)
	}

	i := slices.IndexFunc(d.Areas, func(c web.AreaCard) bool { return c.Area.Agent == tracker.RoleDesigner })
	if i < 0 || len(d.Areas[i].Cites) != 1 || d.Areas[i].Cites[0].Rule != "one-row" {
		t.Errorf("the designer's card holds no cite of one-row: %d of %d cards", i, len(d.Areas))
	}
}

func TestLeaderCardsCarryHealth(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Areas = []area.Area{{Agent: leader.Steward}, {Agent: tracker.RoleDesigner}}

	for _, q := range []string{
		`INSERT INTO board_finding (leader, rule, subject, text, since) VALUES ('steward', 'all-wait', 'board', 'stuck', 7)`,
		`INSERT INTO board_figure (leader, name, day, sum, n) VALUES ('steward', 'rounds', unixepoch() / 86400 * 86400, 6, 2)`,
		`INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days, landed, due)
			VALUES (5, 'waits', 'user', 'rounds', 'rounds per item', '3.0', '2.0', 7, 1, 9)`,
		`INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days, landed, due, verdict, value, n, settled)
			VALUES (4, 'gone', 'user', 'rounds', 'rounds per item', '4.0', '3.0', 7, 1, 8, 'met', '3.0', 12, 8)`,
	} {
		if _, err := p.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	d := &web.Dashboard{}
	if _, err := p.areaBoard().Cards(ctx, d, p.areaRuns(), p.scripts(), p.db); err != nil {
		t.Fatal(err)
	}

	want := &web.BoardHealth{
		Figures:  []web.HealthFigure{{Name: "rounds", Label: "rounds per item", Value: "3.0"}},
		Findings: []web.HealthFinding{{Rule: "all-wait", Subject: "board", Text: "stuck", Since: 7}},
		Expected: []tracker.Expected{
			{Figure: "rounds", Label: "rounds per item", From: "4.0", To: "3.0", Days: 7, Item: 4, Title: "gone",
				Filer: "user", Landed: 1, Due: 8, Verdict: tracker.GainMet, Value: "3.0", N: 12, Settled: 8, Gone: true},
			{Figure: "rounds", Label: "rounds per item", From: "3.0", To: "2.0", Days: 7, Item: 5, Title: "waits",
				Filer: "user", Landed: 1, Due: 9, Gone: true},
		},
	}
	if len(d.Areas) != 2 || !reflect.DeepEqual(d.Areas[0].Health, want) || d.Areas[1].Health != nil {
		t.Errorf("cards %+v, want the health on the steward's only", d.Areas)
	}
}

func TestAreasStampMovesOnAgentMoves(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	loops := p.modules().LoopIDs()
	if len(loops) == 0 {
		t.Fatal("no loop job to start")
	}

	seen := map[string]bool{areasStampOf(t, p): true}
	moves := func(what string) {
		t.Helper()

		s := areasStampOf(t, p)
		if seen[s] {
			t.Errorf("areasStamp %q did not move on %s", s, what)
		}

		seen[s] = true
	}

	exec := func(q string, args ...any) {
		t.Helper()

		if _, err := p.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec(`INSERT INTO job_run (id, job, owner, feature, started) VALUES (1, 'store/check-app', 'keeper', 'f', 10)`)
	moves("an agent job's run")
	exec(`UPDATE job_run SET ended = 30, status = 'done' WHERE id = 1`)
	moves("the end of an agent job's run")
	exec(`INSERT INTO job_run (id, job, owner, feature, started) VALUES (2, ?, 'patrol', 'f', 40)`, loops[0])
	moves("a loop's start")
	exec(`INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days) VALUES (5, 'a', 'user', 'rounds', 'l', '3.0', '2.0', 7)`)
	moves("an expectation")
	exec(`UPDATE issue_expect SET landed = 1, due = 9`)
	moves("its land")
	exec(`UPDATE issue_expect SET verdict = 'met', settled = 9`)
	moves("its verdict")

	if _, err := p.areaRuns().Start(ctx, "keeper", area.KindDeep, "h", nil); err != nil {
		t.Fatal(err)
	}

	moves("an area run")

	_, err := bus.Insert(ctx, p.db, &bus.Row{At: 50, Channel: "run", Recipient: "keeper", Sender: "patrol", Blocks: bus.TextBlocks("b"),
		Expects: bus.ExpectsAck, Transport: "queued"})
	if err != nil {
		t.Fatal(err)
	}

	moves("a run delivery")
}

func TestJobRunStampUsesIndex(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := t.Context()

	rows, err := p.db.QueryContext(ctx, `EXPLAIN QUERY PLAN `+agentJobRunStamp([]string{"store/check-app", "store/disk"}))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var id, parent, unused int

		var detail string
		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(detail, "SCAN job_run") {
			t.Errorf("plan scans the table: %s", detail)
		}
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestJobRunStampMoves(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := t.Context()

	stamp := func() string {
		t.Helper()

		var s string
		if err := p.db.QueryRowContext(ctx, agentJobRunStamp([]string{"store/check-app", "store/disk"})).Scan(&s); err != nil {
			t.Fatal(err)
		}

		return s
	}

	exec := func(q string) {
		t.Helper()

		if _, err := p.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	seen := map[string]bool{stamp(): true}
	moves := func(what string) {
		t.Helper()

		s := stamp()
		if seen[s] {
			t.Errorf("stamp %q did not move on %s", s, what)
		}

		seen[s] = true
	}

	exec(`INSERT INTO job_run (id, job, owner, feature, started, ended, status) VALUES (1, 'store/disk', 'keeper', 'f', 10, 11, 'done')`)
	moves("insert")
	exec(`INSERT INTO job_run (id, job, owner, feature, started) VALUES (2, 'store/check-app', 'keeper', 'f', 20)`)
	moves("second insert")
	exec(`UPDATE job_run SET ended = 30, status = 'done' WHERE id = 2`)
	moves("end")
	exec(`INSERT INTO job_run (id, job, owner, feature, started, ended, status) VALUES (3, 'store/check-app', 'keeper', 'f', 1000, 1001, 'done')`)
	moves("third insert")

	// Run 1 is the newest of its job, so it stays and the oldest id, the newest id and the newest end do not change.
	n, err := jobrun.NewRepository(p.db).Prune(ctx, time.Unix(500, 0))
	if err != nil || n != 1 {
		t.Fatalf("prune = %d, %v; want run 2 only", n, err)
	}

	moves("prune")
}
