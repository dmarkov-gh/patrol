package patrol

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/featurelist"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/launch"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/roles"
	"patrol/internal/roles/rolestest"
	"patrol/internal/security"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// heldWriterWait stays below pauseTestPatrol's boardLimit, so a build waiting for the held writer trips it first.
const heldWriterWait = time.Minute

// userDeliveries are the ids of the open deliveries to the user a board test files, one of each kind.
type userDeliveries struct{ planner, item, agent, prop, instr int64 }

func fileUserDeliveries(t *testing.T, p *Patrol) userDeliveries {
	t.Helper()

	ctx := t.Context()

	p.board.Update(func(n *dashboard.Board) { n.Tasks = []tasks.Task{{Key: "K-1", Asks: true}, {Key: "K-2"}} })

	if _, err := p.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1'), ('K-2')`); err != nil {
		t.Fatal(err)
	}

	planner, err := p.tasks.Ask(ctx, "K-2", "Which one?", []tracker.Option{{Key: "a", Label: "A"}})
	if err != nil {
		t.Fatal(err)
	}

	put := func(r *bus.Row) int64 {
		r.Channel, r.Recipient, r.At, r.Expects = bus.ChannelNote, "user", 5, bus.ExpectsAnswer

		id, derr := bus.Insert(ctx, p.db, r)
		if derr != nil {
			t.Fatal(derr)
		}

		return id
	}

	ids := userDeliveries{planner: planner}
	ids.item = put(&bus.Row{Sender: "steward", Kind: bus.KindQuestion, Item: 7, Transport: bus.TransportDelivered, Payload: `{"step":3}`,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "land?", Options: []bus.Option{{Key: "a", Label: "A", Action: "land"}}}}})
	ids.agent = put(&bus.Row{Sender: "keeper", Kind: bus.KindAction, Transport: bus.TransportDelivered,
		Blocks: bus.Blocks{Text: &bus.Text{Markdown: "prune"}, Commands: []bus.Command{{Command: "make x", Dir: "/w"}}}})
	ids.prop = put(&bus.Row{Sender: "K-1:repo", Kind: bus.KindProposal, Transport: bus.TransportRead, Ref: "proposal:4",
		Blocks: bus.TextBlocks("why")})
	ids.instr = put(&bus.Row{Sender: "keeper", Kind: bus.KindInstruction, Transport: bus.TransportRead, Ref: "instruction:2",
		Blocks: bus.TextBlocks("be brief")})

	done := put(&bus.Row{Sender: "keeper", Kind: bus.KindAction, Transport: bus.TransportDelivered, Blocks: bus.TextBlocks("done already")})
	put(&bus.Row{Sender: "keeper", Kind: bus.KindQuestion, Item: 8, Transport: bus.TransportDelivered,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "gone"}}})

	if ok, err := bus.AnswerAction(ctx, p.db, done, 6); err != nil || !ok {
		t.Fatal(ok, err)
	}

	if _, err := bus.CloseQuestions(ctx, p.db, bus.Topic{Item: 8}, "closed", "patrol", 6); err != nil {
		t.Fatal(err)
	}

	return ids
}

// wantMoveText checks that the item question keeps its text and option, the agent ask its text and dir.
func wantMoveText(t *testing.T, item, agent *web.Move) {
	t.Helper()

	if item.Text != "land?" || len(item.Options) != 1 || item.Options[0].Key != "a" || item.Options[0].Action != "land" ||
		agent.Text != "prune" || agent.Dir != "/w" {
		t.Errorf("item move %+v, agent move %+v; want their text, options, command and dir", item, agent)
	}
}

func TestBoardMovesFromDeliveries(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()
	ids := fileUserDeliveries(t, p)
	planner := ids.planner

	moves, err := p.userMoves(ctx)
	if err != nil {
		t.Fatal(err)
	}

	got := map[int64]web.Move{}
	for _, m := range moves {
		got[m.ID] = m
	}

	if len(moves) != 5 || got[planner].Task != "K-2" || len(got[planner].Options) != 1 || got[ids.item].Item != 7 ||
		got[ids.item].Step != 3 || got[ids.agent].Command != "make x" || got[ids.prop].Ref != "proposal:4" ||
		got[ids.instr].Ref != "instruction:2" {
		t.Fatalf("moves %+v", moves)
	}

	item, agent := got[ids.item], got[ids.agent]
	wantMoveText(t, &item, &agent)

	asks := func() (flags [2]bool) {
		p.board.View(func(b *dashboard.Board) { flags = [2]bool{b.Tasks[0].Asks, b.Tasks[1].Asks} })

		return flags
	}

	if asks() != [2]bool{false, true} {
		t.Errorf("task flags %v; want only K-2 asking", asks())
	}

	if _, err = p.db.ExecContext(ctx, `UPDATE delivery SET conversation = 'answered' WHERE id = ?`, planner); err != nil {
		t.Fatal(err)
	}

	if moves, err = p.userMoves(ctx); err != nil || len(moves) != 4 || asks() != [2]bool{false, false} {
		t.Errorf("after the answer: %d moves, flags %v, err %v", len(moves), asks(), err)
	}

	if _, err = p.db.ExecContext(ctx, `ALTER TABLE delivery RENAME COLUMN blocks TO blocks_gone`); err != nil {
		t.Fatal(err)
	}

	if _, err = p.userMoves(ctx); err == nil {
		t.Error("a failed read reported no error")
	}
}

func TestDBWaitSection(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	since := markOf(p.db)
	if sec := p.dbWait(since); sec.Name != "db wait (0 waits, all goroutines)" || sec.Took != 0 {
		t.Fatalf("no wait: %+v", sec)
	}

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}

	waits := p.db.Stats().WaitCount
	done := make(chan error, 1)

	go func() {
		_, qerr := p.db.ExecContext(ctx, `SELECT 1`)
		done <- qerr
	}()

	for p.db.Stats().WaitCount == waits {
		time.Sleep(time.Millisecond)
	}

	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if sec := p.dbWait(since); sec.Name != "db wait (1 waits, all goroutines)" || sec.Took <= 0 {
		t.Errorf("waited: %+v", sec)
	}
}

func TestDBWaitSectionCountsWaits(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}

	since := markOf(p.db)
	done := make(chan error, 2)

	for range 2 {
		go func() {
			_, qerr := p.db.ExecContext(ctx, `SELECT 1`)
			done <- qerr
		}()
	}

	for p.db.Stats().WaitCount < since.count+2 {
		time.Sleep(time.Millisecond)
	}

	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err = <-done; err != nil {
			t.Fatal(err)
		}
	}

	if sec := p.dbWait(since); sec.Name != "db wait (2 waits, all goroutines)" {
		t.Errorf("section %+v, want two waits counted", sec)
	}
}

func TestDashboardReadsBoardOnReadPool(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)

	ro, err := storetest.OpenRead(t, p.paths)
	if err != nil {
		t.Fatal(err)
	}

	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.instructions = instruction.New(p.paths, p.db, p.sessions)
	p.ro, p.boardTracker = ro, tracker.New(ro)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	p.tracker.SetClock(func() time.Time { return time.Now().Add(-time.Hour) })

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "on the writer"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = p.db.ExecContext(t.Context(), `UPDATE item SET state = ? WHERE id = ?`, tracker.StateWorking, id); err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetDecision(t.Context(), id, tracker.StepCode, tracker.ReasonProblem+"preview", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}

	d := p.dashboard(t.Context(), nil)

	if !slices.ContainsFunc(d.Sections, func(s web.Section) bool { return strings.HasPrefix(s.Name, "db read wait (") }) ||
		!slices.ContainsFunc(d.Sections, func(s web.Section) bool { return strings.HasPrefix(s.Name, "db wait (") }) {
		t.Errorf("sections %+v lack db wait and db read wait", d.Sections)
	}

	if cards := d.Leader(leader.Steward).Cards; len(cards) != 1 || cards[0].Title != "on the writer" {
		t.Errorf("steward cards %+v, want the issue filed on the writer", cards)
	} else if cards[0].Stalled == nil {
		t.Errorf("steward card %+v, want the stalled issue marked", cards[0])
	}

	if p.ro.Stats().OpenConnections == 0 {
		t.Error("the build never read on the pool")
	}
}

// While the writer's only connection is held, the page `wireWeb` wires answers the journal, deliveries and feature-ended
// reads without a writer wait; the hub and stream reads are covered by TestWebReadsSkipWriterJournal.
func TestWebReadsSkipHeldWriter(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	ro, err := storetest.OpenRead(t, p.paths)
	if err != nil {
		t.Fatal(err)
	}

	p.ro = ro

	addr := startWeb(t, p)

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	client := &http.Client{Timeout: heldWriterWait}

	for _, path := range []string{"/patrol/api/journal", "/patrol/api/deliveries", "/patrol/api/feature/events/sessions"} {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, http.NoBody)
		if rerr != nil {
			t.Fatal(rerr)
		}

		resp, rerr := client.Do(req)
		if rerr != nil {
			t.Fatalf("%s waits for the writer's connection: %v", path, rerr)
		}

		if _, rerr = resp.Body.Read(make([]byte, 1)); rerr != nil {
			t.Errorf("%s sent nothing: %v", path, rerr)
		}

		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s on %s status %d", path, addr, resp.StatusCode)
		}

		_ = resp.Body.Close()
	}
}

func TestFeatureSessionsRouteWithEndedSession(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.EndedSpan = time.Hour

	now := time.Now().Unix()
	if _, err := p.db.ExecContext(ctx, `INSERT INTO session (name, kind, state, task_key, started_at, ended_at) VALUES ('c1', 'chat', 'ended', 'K-1', ?, ?)`,
		now-60, now-30); err != nil {
		t.Fatal(err)
	}

	addr := startWeb(t, p)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/patrol/api/feature/events/sessions", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := (&http.Client{Timeout: heldWriterWait}).Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status %d, want 200", resp.StatusCode)
	}
}

// startWeb serves p.web on a loopback listener bound once and returns its address.
func startWeb(t *testing.T, p *Patrol) string {
	t.Helper()

	ctx := t.Context()

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := ln.Addr().String()

	srv, err := web.New(&web.Config{Addr: addr, Open: true}, nil)
	if err != nil {
		t.Fatal(err)
	}

	p.web = srv
	p.wireWeb(ctx)

	go func() { _ = srv.Serve(ctx, ln) }()

	return addr
}

func TestDashboardCarriesChatter(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.instructions = instruction.New(p.paths, p.db, p.sessions)

	if d := p.dashboard(t.Context(), nil); !slices.Equal(d.Chatter, journal.Chatter()) {
		t.Errorf("chatter %v, want %v", d.Chatter, journal.Chatter())
	}
}

// A build for every key runs its independent sections at once; under -race it finds no shared write.
//

func TestDashboardSectionsInParallel(t *testing.T) {
	t.Parallel()

	p, ctx := pauseTestPatrol(t), t.Context()

	ro, err := storetest.OpenRead(t, p.paths)
	if err != nil {
		t.Fatal(err)
	}

	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.instructions = instruction.New(p.paths, p.db, p.sessions)
	p.ro, p.boardTracker = ro, tracker.New(ro)
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: leader.Steward, Title: "Steward", Scope: area.ScopeAny, Deep: time.Hour})

	if _, err = p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "filed"}); err != nil {
		t.Fatal(err)
	}

	if err = security.Save(ctx, p.db, time.Now(), []security.Result{{ID: "x", Area: "gate", What: "a check", OK: true}}); err != nil {
		t.Fatal(err)
	}

	d := p.dashboard(t.Context(), nil)

	if cards := d.Leader(leader.Steward).Cards; len(cards) != 1 || cards[0].Title != "filed" {
		t.Errorf("steward cards %+v, want the filed issue", cards)
	}

	if len(d.Security.Results) != 1 {
		t.Errorf("security %+v, want the saved result", d.Security)
	}

	if !slices.ContainsFunc(d.Areas, func(a web.AreaCard) bool { return a.Area.Agent == leader.Steward }) {
		t.Errorf("areas %+v lack the steward's", d.Areas)
	}

	for _, name := range []string{"tracker.Board", "areas", "security", "leaderBoard"} {
		if n := countSections(d.Sections, name); n != 1 {
			t.Errorf("section %s appears %d times in %+v, want once", name, n, d.Sections)
		}
	}
}

// While the writer's only connection is held, a build wanting `leaders` still ends and reads the intake on the pool.
func TestDashboardLeadersReadPool(t *testing.T) {
	t.Parallel()

	p, ctx := pauseTestPatrol(t), t.Context()

	ro, err := storetest.OpenRead(t, p.paths)
	if err != nil {
		t.Fatal(err)
	}

	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.instructions = instruction.New(p.paths, p.db, p.sessions)
	p.ro, p.boardTracker = ro, tracker.New(ro)

	if err = p.intake().Set(ctx, leader.Steward, true, userName); err != nil {
		t.Fatal(err)
	}

	conn, err := p.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	built := make(chan web.Dashboard, 1)

	go func() { built <- p.dashboard(t.Context(), func(key string) bool { return key == "leaders" }) }()

	select {
	case d := <-built:
		if !d.Leader(leader.Steward).Intake {
			t.Errorf("steward intake off, want the pool's row (on)")
		}
	case <-time.After(heldWriterWait):
		t.Fatal("the build waits for the writer's connection")
	}
}

// The steward card's build reads the queue, the designer's runs and the live tokens through the read pool, never the writer.
func TestStewardCardSkipsWriter(t *testing.T) {
	t.Parallel()

	p, ctx := pauseTestPatrol(t), t.Context()

	ro, err := storetest.OpenRead(t, p.paths)
	noErr(t, err)

	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.ro, p.boardTracker = ro, tracker.New(ro)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "board build"})
	noErr(t, err)

	groom := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "docs/a.md", Change: "edit"}}}
	noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, groom))
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := p.tracker.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	noErr(t, launch.New(p.db).Note(ctx, &launch.Launch{Session: issueflow.SessionName(&st), Kind: "step", ClaudeID: "c1"}))

	run, err := p.areaRuns().Start(ctx, agentDesigner, area.KindChat, "sketch", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetItem(ctx, run.ID, id))

	conn, err := p.db.Conn(ctx)
	noErr(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	waits := p.db.Stats().WaitCount
	built := make(chan web.Dashboard, 1)

	go func() { built <- p.dashboard(t.Context(), func(key string) bool { return key == "leaders" }) }()

	select {
	case <-built:
	case <-time.After(heldWriterWait):
		t.Fatal("the build waits for the writer's connection")
	}

	if got := p.db.Stats().WaitCount; got != waits {
		t.Errorf("writer pool wait count %d after the build, want %d", got, waits)
	}
}

// The in-work count takes issues ever taken and not landed or closed, whatever their state now.
func TestStewardCardCountsInWork(t *testing.T) {
	t.Parallel()

	p, ctx := pauseTestPatrol(t), t.Context()
	p.tracker = tracker.New(p.db)

	file := func(title string) int64 {
		id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		noErr(t, err)

		return id
	}

	take := func(id int64, to tracker.State) {
		groom := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "docs/a.md", Change: "edit"}}}
		noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, groom))
		noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

		if to != tracker.StateWorking {
			noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, to, tracker.Waiting{}))
		}
	}

	working, asking, regroomed, never, landed := file("w"), file("a"), file("g"), file("n"), file("l")

	take(working, tracker.StateWorking)
	take(asking, tracker.StateAsking)
	take(regroomed, tracker.StateGroomed)
	take(landed, tracker.StateLanded)

	issues := make([]tracker.ItemView, 0, 5)

	for _, id := range []int64{working, asking, regroomed, never, landed} {
		it, err := p.tracker.Get(ctx, id)
		noErr(t, err)

		issues = append(issues, tracker.ItemView{Item: it})
	}

	if got := p.inWork(ctx, issues); got != 3 {
		t.Errorf("in work %d, want 3: working, asking and regroomed", got)
	}
}

// writerHeld names the longest Tx hold on the writer once, then starts over.
func TestDbWaitNamesWriterHolder(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)

	err := store.Tx(t.Context(), p.db, func(context.Context, *sql.Tx) error {
		time.Sleep(30 * time.Millisecond)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	sec, ok := p.writerHeld()
	if !ok || !strings.HasPrefix(sec.Name, "writer held by ") || !strings.Contains(sec.Name, "TestDbWaitNamesWriterHolder") ||
		sec.Took < 30*time.Millisecond {
		t.Errorf("writer held %+v (%v), want this test's name and at least 30ms", sec, ok)
	}

	if sec, ok = p.writerHeld(); ok {
		t.Errorf("second reading %+v, want none", sec)
	}
}

func countSections(secs []web.Section, name string) int {
	return len(slices.DeleteFunc(slices.Clone(secs), func(s web.Section) bool { return s.Name != name }))
}

// The board build skips the sections a Want refuses and still fills the leaders.
func TestDashboardSkipsUnwantedSections(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.instructions = instruction.New(p.paths, p.db, p.sessions)

	saved := []security.Result{{ID: "x", Area: "gate", What: "a check", OK: true}}
	if err := security.Save(t.Context(), p.db, time.Now(), saved); err != nil {
		t.Fatal(err)
	}

	if d := p.dashboard(t.Context(), nil); len(d.Security.Results) != 1 {
		t.Fatalf("a build for every key holds security %+v, want the saved result", d.Security)
	}

	only := func(key string) bool { return !slices.Contains([]string{"security", "rules", "developers"}, key) }

	d := p.dashboard(t.Context(), only)
	if len(d.Security.Results) != 0 || len(d.Rules) != 0 || len(d.Developers) != 0 {
		t.Errorf("unwanted sections built: security %+v, rules %v, developers %v", d.Security, d.Rules, d.Developers)
	}

	if len(d.Leaders) == 0 || len(d.Sections) == 0 {
		t.Errorf("the shared sections are gone: %d leaders, %d section times", len(d.Leaders), len(d.Sections))
	}

	if slices.ContainsFunc(d.Sections, func(s web.Section) bool { return s.Name == "security" }) {
		t.Error("the security build ran for a Want refusing it")
	}
}

// A build for one key runs only the reads that fill it.
func TestDashboardSkipsUnwantedReads(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker, p.sessions = tracker.New(p.db), session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.instructions = instruction.New(p.paths, p.db, p.sessions)

	d := p.dashboard(t.Context(), func(key string) bool { return key == "sessions" })

	for _, lap := range []string{"tracker.Board", "userMoves", "areas", "leaderBoard", "tasks.Feed", "instructions", "proposals", "SessionTalk"} {
		if slices.ContainsFunc(d.Sections, func(s web.Section) bool { return s.Name == lap }) {
			t.Errorf("a build of sessions ran %s", lap)
		}
	}

	if !slices.ContainsFunc(d.Sections, func(s web.Section) bool { return s.Name == "liveSessions" }) {
		t.Errorf("a build of sessions skipped liveSessions: %+v", d.Sections)
	}
}

// boardTailPatrol is areaPatrol with a run of the keeper's job, one of a loop and a `patrol.error` event under the key boom.
func boardTailPatrol(t *testing.T) (p *Patrol, loop string) {
	t.Helper()

	p = areaPatrol(t)
	p.cfg.Outer = featurelist.Declarations()

	loops := p.modules().LoopIDs()
	if len(loops) == 0 {
		t.Fatal("no loop job")
	}

	for _, r := range []struct {
		job, owner string
		started    int64
	}{{"store/check-app", "keeper", 10}, {loops[0], "patrol", 77}} {
		_, err := p.db.ExecContext(t.Context(),
			`INSERT INTO job_run (job, owner, feature, started, ended, status) VALUES (?, ?, 'f', ?, ?, 'done')`, r.job, r.owner, r.started, r.started+1)
		if err != nil {
			t.Fatal(err)
		}
	}

	_, err := journal.Record(t.Context(), p.db, &journal.Event{Kind: dashboard.EventError, Actor: "patrol", Text: "boom failed",
		At: time.Now().Unix(), Payload: journal.JSON(map[string]any{"key": "boom", "fingerprint": "boom"})})
	if err != nil {
		t.Fatal(err)
	}

	return p, loops[0]
}

// wantJobRow fails unless rows hold a row of the job name that ran at ran.
func wantJobRow(t *testing.T, rows []web.Job, name string, ran int64) {
	t.Helper()

	if i := slices.IndexFunc(rows, func(j web.Job) bool { return j.Name == name }); i < 0 || rows[i].Ran != ran {
		t.Errorf("job rows %+v, want %s that ran at %d", rows, name, ran)
	}
}

// A build for the causes and errors keys reads the agents' job rows and the mechanic's takes, not the agents' cards.
func TestBoardTailCausesWithoutCards(t *testing.T) {
	t.Parallel()

	p, loop := boardTailPatrol(t)
	d := &web.Dashboard{Causes: []web.Cause{{Kind: "error", What: "boom", Journal: "boom"}}}

	var secs []web.Section

	p.boardTail(t.Context(), d, func(key string) bool { return key == "causes" || key == "errors" }, &secs)

	if len(d.Areas) != 0 {
		t.Errorf("areas %+v built for the causes and errors keys", d.Areas)
	}

	wantJobRow(t, d.OtherJobs, "store/check-app", 10)
	wantJobRow(t, d.OtherJobs, loop, 77)

	if c := d.Causes[0]; c.Mechanic == nil || c.Verdict == nil {
		t.Errorf("cause %+v lacks the mechanic's take", c)
	}

	if countSections(secs, "areas") != 0 || countSections(secs, "other_jobs") != 1 || countSections(secs, "mechanic") != 1 {
		t.Errorf("sections %+v, want other_jobs and mechanic only", secs)
	}

	wantLaps(t, secs, map[string]int{"other_jobs latest": 1, "other_jobs loops": 1, "other_jobs ticks": 1})
}

// A board build fills Recent of the rows of d.Jobs and d.OtherJobs with at most 20 ticks.
func TestDashboardJobRecentOnReadPool(t *testing.T) {
	t.Parallel()

	p, loop := boardTailPatrol(t)

	for _, job := range []string{"store/check-app", "sessions"} {
		for i := range 25 {
			_, err := p.db.ExecContext(t.Context(), `INSERT INTO job_run (job, owner, feature, started, ended, status, took)
				VALUES (?, 'keeper', 'f', ?, ?, 'done', 5)`, job, 100+i, 101+i)
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	d := &web.Dashboard{Jobs: []web.Job{{Name: "sessions"}}}

	var secs []web.Section

	p.boardTail(t.Context(), d, func(key string) bool { return key == "areas" || key == "other_jobs" }, &secs)

	wantRecent(t, d.Jobs, "sessions", 20)
	wantRecent(t, d.OtherJobs, "store/check-app", 20)
	wantRecent(t, d.OtherJobs, loop, 1)
}

// wantRecent fails unless the row of the job name in rows holds n ticks, the newest an ok run of 5 ms.
func wantRecent(t *testing.T, rows []web.Job, name string, n int) {
	t.Helper()

	i := slices.IndexFunc(rows, func(j web.Job) bool { return j.Name == name })
	if i < 0 || len(rows[i].Recent) != n || rows[i].Recent[0].Status != "ok" {
		t.Fatalf("job rows %+v, want %s with %d ticks", rows, name, n)
	}
}

// A build for the areas key reads the cards, which hold the jobs' last runs, and the job rows, not the mechanic's takes.
func TestBoardTailAreasHoldJobs(t *testing.T) {
	t.Parallel()

	p, _ := boardTailPatrol(t)
	d := &web.Dashboard{}

	var secs []web.Section

	p.boardTail(t.Context(), d, func(key string) bool { return key == "areas" }, &secs)

	if len(d.Areas) != 1 || len(d.Areas[0].Jobs) != 1 || d.Areas[0].Jobs[0].Job != "store/check-app" {
		t.Fatalf("areas %+v, want the keeper's card holding its job's run", d.Areas)
	}

	wantJobRow(t, d.OtherJobs, "store/check-app", 10)

	if countSections(secs, "areas") != 1 || countSections(secs, "other_jobs") != 1 || countSections(secs, "mechanic") != 0 {
		t.Errorf("sections %+v, want areas and other_jobs only", secs)
	}

	wantLaps(t, secs, map[string]int{"other_jobs latest": 0, "other_jobs loops": 1, "other_jobs ticks": 1})
}

// wantLaps fails unless secs hold each named section the given number of times.
func wantLaps(t *testing.T, secs []web.Section, want map[string]int) {
	t.Helper()

	for name, n := range want {
		if got := countSections(secs, name); got != n {
			t.Errorf("sections %+v hold %s %d times, want %d", secs, name, got, n)
		}
	}
}

// A build without the cards gives each job row of several areas its own latest run.
func TestBoardTailOtherJobsOfSeveralAreas(t *testing.T) {
	t.Parallel()

	p, _ := boardTailPatrol(t)
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "guard", Jobs: []area.AgentJob{{Feature: "security", Name: "vuln", Every: time.Hour}}})

	for _, r := range []struct {
		job     string
		started int64
	}{{"security/vuln", 30}, {"security/vuln", 40}, {"store/disk", 50}} {
		_, err := p.db.ExecContext(t.Context(),
			`INSERT INTO job_run (job, owner, feature, started, ended, status) VALUES (?, 'o', 'f', ?, ?, 'done')`, r.job, r.started, r.started+1)
		if err != nil {
			t.Fatal(err)
		}
	}

	d := &web.Dashboard{}

	var secs []web.Section

	p.boardTail(t.Context(), d, func(key string) bool { return key == "other_jobs" }, &secs)

	wantJobRow(t, d.OtherJobs, "store/check-app", 10)
	wantJobRow(t, d.OtherJobs, "store/disk", 50)
	wantJobRow(t, d.OtherJobs, "security/vuln", 40)
	wantLaps(t, secs, map[string]int{"other_jobs": 1, "other_jobs latest": 1})
}

func TestBoardTailBuildsDeliveriesAndMREventsOnlyWanted(t *testing.T) {
	t.Parallel()

	p, _ := boardTailPatrol(t)
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, nil)

	if _, err := p.db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, attempts)
		VALUES (100, 'session', 'DEMO-1', 'patrol', 'b', 'queued', 0)`); err != nil {
		t.Fatal(err)
	}

	if _, err := journal.Record(t.Context(), p.db, &journal.Event{Kind: "autopilot", Actor: "patrol", Task: "DEMO-1",
		Text: "svc!1 merged", At: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		key                  string
		deliveries, mrevents int
	}{{"talk", 0, 0}, {"deliveries", 1, 0}, {"mrevents", 0, 1}} {
		d := &web.Dashboard{}

		var secs []web.Section

		p.boardTail(t.Context(), d, func(key string) bool { return key == c.key }, &secs)

		if len(d.Deliveries) != c.deliveries || len(d.MREvents) != c.mrevents {
			t.Errorf("want %s: deliveries %+v, MR events %+v", c.key, d.Deliveries, d.MREvents)
		}
	}
}

func TestLiveSessionsAgentEffort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: session.New(&paths.Paths{Root: t.TempDir()}, nil).WithRoles(rolestest.Must())}
	live := []session.Session{{Name: "planner-1", Kind: session.KindPlanner, ClaudeID: "c1"}}
	d := &web.Dashboard{Sessions: []web.SessionRow{{Name: "planner-1"}}}

	dir := filepath.Join(strings.TrimSuffix(p.sessions.Transcript(&live[0]), ".jsonl"), "subagents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	for name, text := range map[string]string{"agent-a.meta.json": `{"description":"groom","agentType":"lead"}`, "agent-a.jsonl": "{}"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	p.liveSessions(d, live)

	want := p.sessions.Models().AgentProfile("lead").Model.Effort
	if got := d.Sessions[0].Agents; len(got) != 1 || want == "" || got[0].Type != "lead" || got[0].Effort != want {
		t.Errorf("lead agent row %+v", got)
	}
}

func TestLiveSessionsListsSteps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: session.New(&paths.Paths{Root: t.TempDir()}, nil).WithRoles(rolestest.Must())}
	live := []session.Session{
		{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning, Workspace: "workspace:1", Profile: "work"},
		{Name: "item:7:coder:3", Kind: session.KindStep, State: session.StateRunning, Item: "issue", Profile: "patrol"},
	}
	d := &web.Dashboard{Sessions: []web.SessionRow{{Name: "chat-1", Kind: session.KindChat}}}

	p.liveSessions(d, live)

	if len(d.Sessions) != 2 || d.Sessions[1].Name != "item:7:coder:3" || d.Sessions[1].Kind != session.KindStep {
		t.Fatalf("sessions %+v", d.Sessions)
	}

	if d.Sessions[0].Profile != "work" || d.Sessions[1].Profile != "patrol" {
		t.Errorf("profiles %q, %q", d.Sessions[0].Profile, d.Sessions[1].Profile)
	}

	if want := p.sessions.Models().AgentProfile("coder").Model.Model; d.Sessions[1].Model != want {
		t.Errorf("step model %q, want %q", d.Sessions[1].Model, want)
	}

	if r := d.Sessions[1]; !r.Call || r.Item != "issue" {
		t.Errorf("step row %+v", r)
	}

	if d.Sessions[0].Call {
		t.Errorf("chat row %+v", d.Sessions[0])
	}
}

func TestLiveSessionsCarriesCaller(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: session.New(&paths.Paths{Root: t.TempDir()}, nil).WithRoles(rolestest.Must())}
	live := []session.Session{
		{Name: "ask:sage:1", Kind: session.KindStep, State: session.StateRunning, Caller: "item:7:coder:3"},
		{Name: "ask:sage:2", Kind: session.KindStep, State: session.StateRunning, Caller: "K-1"},
	}
	d := &web.Dashboard{Sessions: []web.SessionRow{{Name: "ask:sage:1", Kind: session.KindStep}}}

	p.liveSessions(d, live)

	if len(d.Sessions) != 2 || d.Sessions[0].Caller != "item:7:coder:3" || d.Sessions[1].Caller != "K-1" {
		t.Fatalf("sessions %+v", d.Sessions)
	}
}

func TestLiveSessionsListsRollout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: session.New(&paths.Paths{Root: t.TempDir()}, nil).WithRoles(rolestest.Must())}
	live := []session.Session{
		{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning, Workspace: "workspace:1"},
		{Name: "rollout:svc:env:ref", Kind: session.KindRollout, State: session.StateRunning},
	}
	d := &web.Dashboard{Sessions: []web.SessionRow{{Name: "chat-1", Kind: session.KindChat}}}

	p.liveSessions(d, live)

	if len(d.Sessions) != 2 || d.Sessions[1].Name != "rollout:svc:env:ref" || d.Sessions[1].Kind != session.KindRollout || !d.Sessions[1].Call {
		t.Fatalf("sessions %+v", d.Sessions)
	}

	if d.Sessions[0].Call {
		t.Errorf("chat row %+v", d.Sessions[0])
	}
}

func TestLiveSessionsListsOnCallHQ(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sessions: session.New(&paths.Paths{Root: t.TempDir()}, nil).WithRoles(rolestest.Must())}
	live := []session.Session{
		{Name: "KK-1", Kind: session.KindPlanner, Task: "KK-1", State: session.StateRunning},
		{Name: "KK-2", Kind: session.KindPlanner, Task: "KK-2", State: session.StateRunning, Workspace: "workspace:1"},
		{Name: "KK-3", Kind: session.KindPlanner, Task: "KK-3", State: session.StateRunning},
	}
	d := &web.Dashboard{Sessions: []web.SessionRow{{Name: "KK-2", Kind: session.KindPlanner}, {Name: "KK-3", Kind: session.KindPlanner}}}

	p.liveSessions(d, live)

	if len(d.Sessions) != 3 {
		t.Fatalf("sessions %+v", d.Sessions)
	}

	got := map[string]web.SessionRow{}
	for _, r := range d.Sessions {
		got[r.Name] = r
	}

	if r := got["KK-1"]; !r.Call || r.Task != "KK-1" || r.Model != p.sessions.Models().AgentProfile(roles.Planner).Model.Model {
		t.Errorf("on-call row %+v", r)
	}

	if got["KK-2"].Call {
		t.Errorf("tab planner row %+v", got["KK-2"])
	}

	if !got["KK-3"].Call {
		t.Errorf("board row of an on-call run %+v", got["KK-3"])
	}
}

func TestFillLaunches(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	for _, l := range []struct {
		session, claude, model string
		tokens, done           int
	}{
		{"K-1", "c1", "old", 10, 0},
		{"K-1", "c2", "new", 20, 0},
		{"K-1", "c3", "gone", 30, 1},
		{"K-2", "c4", "opus", 40, 0},
		{"K-3", "c5", "opus", 50, 1},
	} {
		if _, err := p.db.ExecContext(t.Context(), `INSERT INTO launch (session, kind, claude_id, transcript, model, tokens, done, started)
			VALUES (?, 'planner', ?, '', ?, ?, ?, 1)`, l.session, l.claude, l.model, l.tokens, l.done); err != nil {
			t.Fatal(err)
		}
	}

	d := &web.Dashboard{Sessions: []web.SessionRow{{Name: "K-1"}, {Name: "K-2", Model: "sonnet"}, {Name: "K-3"}, {Name: "K-4"}}}
	p.fillLaunches(t.Context(), d)

	for i, want := range []struct {
		tokens int
		model  string
	}{{20, "new"}, {40, "sonnet"}, {0, ""}, {0, ""}} {
		if got := d.Sessions[i]; got.Tokens != want.tokens || got.Model != want.model {
			t.Errorf("%s: %d tokens, model %q; want %+v", got.Name, got.Tokens, got.Model, want)
		}
	}
}

// pushSecretsHidden fails when a record or a row of the push tables serves the endpoint, a key of the phone or the VAPID
// key.
func pushSecretsHidden(t *testing.T, p *Patrol, l *dashboard.RecordLog) {
	t.Helper()

	for _, q := range []string{`INSERT INTO remote_push_key (id, private_key) VALUES (1, CAST('vapid-secret' AS BLOB))`,
		`INSERT INTO remote_push (device_id, endpoint, p256dh, auth) SELECT id, 'https://web.push.apple.com/endpoint-secret',
			CAST('point-secret' AS BLOB), CAST('auth-secret' AS BLOB) FROM remote_devices`} {
		if _, err := p.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	for table, columns := range map[string][]string{"remote_push": {"endpoint", "p256dh", "auth"}, "remote_push_key": {"private_key"}} {
		rec, err := l.Record(t.Context(), table, "1")
		if err != nil {
			t.Fatal(err)
		}

		rows, err := l.TableRows(t.Context(), table, "")
		if err != nil || len(rows.Rows) != 1 {
			t.Fatalf("%s: rows %+v, %v", table, rows, err)
		}

		served, err := json.Marshal([]any{rec, rows})
		if err != nil {
			t.Fatal(err)
		}

		for _, secret := range []string{"vapid-secret", "endpoint-secret", "point-secret", "auth-secret"} {
			if strings.Contains(string(served), secret) || strings.Contains(string(served), base64.StdEncoding.EncodeToString([]byte(secret))) {
				t.Errorf("%s serves %s: %s", table, secret, served)
			}
		}

		for _, c := range columns {
			if _, err = l.SelectRows(t.Context(), table, dashboard.RowQuery{Columns: []string{c}}); !errors.Is(err, web.ErrNoRecord) {
				t.Errorf("%s.%s: %v, want ErrNoRecord", table, c, err)
			}
		}
	}
}

func TestRecordsHideProcessCommands(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	if _, err := p.db.ExecContext(t.Context(), `INSERT INTO machine_proc (at, pid, ppid, cpu, rss, elapsed, command)
		VALUES (1, 2, 1, 0.5, 10, 3, 'secret argv')`); err != nil {
		t.Fatal(err)
	}

	const hash = "f00dfeedf00dfeedf00dfeedf00dfeed"
	if _, err := p.db.ExecContext(t.Context(), `INSERT INTO remote_devices (token_hash, login, node, created, last_seen)
		VALUES (?, 'alice@example.com', '100.88.3.44', 1, 1)`, hash); err != nil {
		t.Fatal(err)
	}

	l := p.Records()
	verdict := []string{"result", "pick", "action", "note", "decides", "reason", "facts", "end_why"}

	if !slices.Equal(l.Deny["machine_proc"], []string{"command"}) || !slices.Equal(l.Deny["remote_devices"], []string{"token_hash"}) ||
		!slices.Equal(l.Deny["deputy_verdict"], verdict) || len(l.Deny) != 5 {
		t.Fatalf("deny %v", l.Deny)
	}

	pushSecretsHidden(t, p, &l)

	rec, err := l.Record(t.Context(), "remote_devices", "1")
	if err != nil {
		t.Fatal(err)
	}

	rows, err := l.TableRows(t.Context(), "remote_devices", "")
	if err != nil {
		t.Fatal(err)
	}

	recJSON, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}

	rowsJSON, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(recJSON), "alice@example.com") || strings.Contains(string(recJSON)+string(rowsJSON), hash) {
		t.Errorf("record %s, rows %s", recJSON, rowsJSON)
	}

	for kind, q := range map[string]dashboard.RowQuery{
		"where":   {Where: []dashboard.ColumnValue{{Column: "command", Value: "x"}}},
		"columns": {Columns: []string{"command"}},
	} {
		if _, err = l.SelectRows(t.Context(), "machine_proc", q); !errors.Is(err, web.ErrNoRecord) {
			t.Errorf("%s: %v, want ErrNoRecord", kind, err)
		}
	}

	page, err := l.SelectRows(t.Context(), "machine_proc", dashboard.RowQuery{Columns: []string{"pid"}})
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("rows %+v, %v", page, err)
	}

	for _, f := range page.Rows[0].Fields {
		if f.Name == "command" || strings.Contains(string(f.Value), "secret") {
			t.Errorf("served %s = %s", f.Name, f.Value)
		}
	}
}
