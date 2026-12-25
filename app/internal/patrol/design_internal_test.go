package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/contract"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/proposal"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func designPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)
	p.paths.Repos = filepath.Join(p.paths.Root, "repos")
	p.cards = card.New(&card.Config{}, p.paths, p.db)
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, nil)

	if err := os.MkdirAll(filepath.Join(p.paths.Repos, "svc", "api"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := p.db.ExecContext(t.Context(), `INSERT INTO task (key) VALUES ('DEMO-1')`); err != nil {
		t.Fatal(err)
	}

	return p
}

func partSpec(name, title string) tracker.PartSpec {
	return tracker.PartSpec{Name: name, Repo: "svc/api", Branch: "DEMO-1-" + name, Title: title, Items: []string{"x"},
		DoneWhen: []string{"y"}, Size: tracker.SizeM}
}

func TestDesignApproveDiff(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	first := &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API"), partSpec("db", "Add the table"),
		partSpec("old", "Keep the old path")}}
	if _, err := p.tasks.ProposeDesign(ctx, "DEMO-1", first); err != nil {
		t.Fatal(err)
	}

	byName := approved(t, p)
	if len(byName) != 3 {
		t.Fatalf("filed %v", byName)
	}

	if err := p.tracker.SetMR(ctx, byName["api"].ID, "user", "https://g/-/merge_requests/1"); err != nil {
		t.Fatal(err)
	}

	site := partSpec("web", "Add the page")
	site.After = []string{"db"}
	second := &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API"), partSpec("db", "Add the tables"), site}}

	diff, err := p.tasks.ProposeDesign(ctx, "DEMO-1", second)
	if err != nil || len(diff.File) != 1 || len(diff.Amend) != 1 || len(diff.Close) != 1 || diff.Close[0] != byName["old"].ID {
		t.Fatalf("redesign %+v %v", diff, err)
	}

	if st, _ := p.tasks.Stage(ctx, "DEMO-1"); st != tasks.StageDesign {
		t.Fatalf("stage %q while the redesign waits", st)
	}

	approved(t, p)
	checkRedesigned(t, p, byName)
}

// The approval waits for the task's research chat to close, so it takes the chat's final design.
func TestApproveDesignRefusedWhileChatOpen(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	if _, err := p.tasks.ProposeDesign(ctx, "DEMO-1", &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API")}}); err != nil {
		t.Fatal(err)
	}

	chat := &session.Session{Name: session.TaskChatName("DEMO-1"), Kind: session.KindChat, Task: "DEMO-1", State: session.StateRunning}
	if err := p.sessions.Put(ctx, chat); err != nil {
		t.Fatal(err)
	}

	if err := p.approveDesign(ctx, "DEMO-1"); !errors.Is(err, tasks.ErrChatOpen) {
		t.Fatalf("approval with the chat open: %v, want ErrChatOpen", err)
	}

	if got := partsByName(t, p); len(got) != 0 {
		t.Fatalf("a refused approval filed %v", got)
	}

	if err := p.sessions.Ended(ctx, chat.Name); err != nil {
		t.Fatal(err)
	}

	if got := approved(t, p); len(got) != 1 {
		t.Errorf("approval after the close filed %v", got)
	}
}

// approved approves the pending design and returns the parts by name.
func approved(t *testing.T, p *Patrol) map[string]tracker.Item {
	t.Helper()

	if err := p.approveDesign(t.Context(), "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	return partsByName(t, p)
}

func TestApproveDesignDropsClosedPart(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	first := &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API"), partSpec("db", "Add the table")}}

	if _, err := p.tasks.ProposeDesign(ctx, "DEMO-1", first); err != nil {
		t.Fatal(err)
	}

	byName := approved(t, p)
	second := &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API again"), partSpec("db", "Add the tables")}}

	if _, err := p.tasks.ProposeDesign(ctx, "DEMO-1", second); err != nil {
		t.Fatal(err)
	}

	if _, err := p.db.ExecContext(ctx, `UPDATE item SET state = 'done' WHERE id = ?`, byName["api"].ID); err != nil {
		t.Fatal(err)
	}

	pageShowsPruned(t, p)

	after := approved(t, p)
	if after["api"].Title != "Add the API" || after["db"].Title != "Add the tables" {
		t.Errorf("api %q, db %q; want the closed part kept and the other amended", after["api"].Title, after["db"].Title)
	}

	toldDropped(t, p, "api")
}

// A hash approves the split the board showed and no other: not one redesigned or one whose parts changed since.
func TestApproveDesignHash(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	propose := func(titles ...string) {
		d := &tasks.Design{}
		for i, name := range []string{"api", "db"} {
			d.Parts = append(d.Parts, partSpec(name, titles[i]))
		}

		_, err := p.tasks.ProposeDesign(ctx, "DEMO-1", d)
		noErrT(t, err)
	}
	shown := func() string {
		d, diff, err := p.tasks.PendingDesign(ctx, "DEMO-1")
		noErrT(t, err)

		return tasks.DesignHash(d, &diff)
	}
	refused := func(why, hash string) {
		before := partsByName(t, p)

		if err := p.approveDesign(ctx, "DEMO-1 "+hash); !errors.Is(err, tracker.ErrState) {
			t.Errorf("%s: %v, want ErrState", why, err)
		}

		after := partsByName(t, p)
		for name := range after {
			if after[name].Title != before[name].Title || after[name].State != before[name].State {
				t.Errorf("%s: part %s changed to %+v", why, name, after[name])
			}
		}

		if len(after) != len(before) {
			t.Errorf("%s: %d parts, had %d", why, len(after), len(before))
		}
	}

	propose("Add the API", "Add the table")

	old := shown()

	propose("Add the API", "Add the tables")
	refused("a redesign", old)

	noErrT(t, p.approveDesign(ctx, "DEMO-1 "+shown()))

	byName := partsByName(t, p)
	if len(byName) != 2 || byName["db"].Title != "Add the tables" {
		t.Fatalf("the shown split filed %v", byName)
	}

	refused("no pending design", old)

	propose("Add the API again", "Add the table again")

	old = shown()

	_, err := p.db.ExecContext(ctx, `UPDATE item SET state = 'done' WHERE id = ?`, byName["api"].ID)
	noErrT(t, err)

	pruned := shown()

	refused("a part closed since", old)

	noErrT(t, p.approveDesign(ctx, "DEMO-1 "+pruned))

	if after := partsByName(t, p); after["api"].Title != "Add the API" || after["db"].Title != "Add the table again" {
		t.Errorf("api %q, db %q; want the pruned split approved", after["api"].Title, after["db"].Title)
	}
}

// pageShowsPruned wants the task page to show the pending design without the closed part.
func pageShowsPruned(t *testing.T, p *Patrol) {
	t.Helper()

	p.web = &web.Server{}

	detail, err := desk{p: p}.Task(t.Context(), "DEMO-1")
	if err != nil || detail.Design == nil || len(detail.Design.Parts) != 1 || len(detail.Design.Amend) != 1 {
		t.Fatalf("task page before the approval: %+v %v", detail, err)
	}
}

func toldDropped(t *testing.T, p *Patrol, names string) {
	t.Helper()

	pending, err := p.sessions.Pending(t.Context(), "DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(pending, func(e session.Event) bool {
		return e.Sender == patrolName && e.Text == prunedText("DEMO-1", names)
	}) {
		t.Errorf("planner messages %+v, want the dropped part named", pending)
	}
}

// Approving an epic's tasks files no part, clears the design, keeps the planner's run and tells it to create the tasks.
func TestApproveEpicDesign(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	file := filepath.Join(p.paths.Work, "tasks", "epics", "DEMO-1", "epic.md")
	noErrT(t, os.MkdirAll(filepath.Dir(file), 0o755))
	noErrT(t, os.WriteFile(file, []byte("# DEMO-1\n"), 0o600))

	d := &tasks.Design{Tasks: []tasks.EpicTask{{Name: "api", Summary: "API", Description: "x"},
		{Name: "ui", Summary: "UI", Description: "y", After: []string{"api"}}}}
	noErrT(t, p.tasks.ProposeEpicDesign(ctx, "DEMO-1", d))

	ask, err := p.tasks.Ask(ctx, "DEMO-1", "Split it so?", nil)
	noErrT(t, err)
	noErrT(t, p.tasks.Answer(ctx, "DEMO-1", ask, "", "yes"))
	deliverUserNotes(t, p)

	p.web = &web.Server{}

	detail, err := desk{p: p}.Task(ctx, "DEMO-1")
	if err != nil || detail.Card != "# DEMO-1\n" || detail.Design == nil || len(detail.Design.Tasks) != 2 || detail.Design.Tasks[1].After[0] != "api" {
		t.Fatalf("task page of the epic: %+v %v", detail, err)
	}

	if got := approved(t, p); len(got) != 0 {
		t.Fatalf("an epic design filed parts %v", got)
	}

	if _, _, err = p.tasks.PendingDesign(ctx, "DEMO-1"); !errors.Is(err, tasks.ErrNoDesign) {
		t.Fatalf("design still pending: %v", err)
	}

	open, err := p.tasks.HasOpenAsk(ctx, "DEMO-1")
	if err != nil || open || p.taskStopped(ctx, "DEMO-1") {
		t.Fatalf("open ask %v %v, stopped %v", open, err, p.taskStopped(ctx, "DEMO-1"))
	}

	pending, err := p.sessions.Pending(ctx, "DEMO-1")
	noErrT(t, err)

	if n := slices.IndexFunc(pending, func(e session.Event) bool {
		return e.Sender == patrolName && e.Text == epicTasksText("DEMO-1", []string{"api", "ui"})
	}); n < 0 {
		t.Fatalf("planner messages %+v, want the tasks to create", pending)
	}
}

func TestApproveDesignTwiceIsNoop(t *testing.T) {
	t.Parallel()

	p := designPatrol(t)
	if _, err := p.tasks.ProposeDesign(t.Context(), "DEMO-1", &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API")}}); err != nil {
		t.Fatal(err)
	}

	first := approved(t, p)

	if err := p.approveDesign(t.Context(), "DEMO-1"); err != nil {
		t.Fatalf("repeat approval: %v", err)
	}

	if got := partsByName(t, p); len(got) != len(first) || got["api"].ID != first["api"].ID {
		t.Fatalf("repeat approval refiled: %v, was %v", got, first)
	}
}

func TestApproveDesignNoCard(t *testing.T) {
	t.Parallel()

	p := designPatrol(t)
	if _, err := p.tasks.ProposeDesign(t.Context(), "DEMO-1", &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API")}}); err != nil {
		t.Fatal(err)
	}

	approved(t, p)
}

func partsByName(t *testing.T, p *Patrol) map[string]tracker.Item {
	t.Helper()

	parts, err := p.tracker.Parts(t.Context(), "DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]tracker.Item{}
	for k := range parts {
		out[parts[k].Name] = parts[k]
	}

	return out
}

func checkRedesigned(t *testing.T, p *Patrol, before map[string]tracker.Item) {
	t.Helper()

	ctx := t.Context()
	after := partsByName(t, p)

	if after["old"].State != tracker.StateWontfix || after["api"].State != tracker.StateNew {
		t.Errorf("old %s, api %s; want the left-out part wontfix, the shipped one kept", after["old"].State, after["api"].State)
	}

	if s, _, err := p.tracker.Spec(ctx, before["db"].ID); err != nil || s.Title != "Add the tables" || after["db"].Title != "Add the tables" {
		t.Errorf("db amended %+v %q %v", s, after["db"].Title, err)
	}

	if w := after["web"]; w.State != tracker.StateWaiting || w.Waiting.Reason != tracker.WaitDep {
		t.Errorf("web %s %+v, want waiting on db", w.State, w.Waiting)
	}

	if _, _, err := p.tasks.PendingDesign(ctx, "DEMO-1"); err == nil {
		t.Error("the approved design still waits")
	}

	if st, _ := p.tasks.Stage(ctx, "DEMO-1"); st != tasks.StageParts {
		t.Errorf("stage %q, want parts", st)
	}
}

// askingPart files "api", leaves it asking with a ship and a done option, and returns its id and its ship ask's id.
func askingPart(t *testing.T, p *Patrol) (id, ask int64) {
	t.Helper()

	return askingPartWith(t, p, nil)
}

// askingPartWith is askingPart whose ship ask carries the findings.
func askingPartWith(t *testing.T, p *Patrol, findings []contract.Finding) (id, ask int64) {
	t.Helper()

	ctx := t.Context()

	if _, err := p.tasks.ProposeDesign(ctx, "DEMO-1", &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API")}}); err != nil {
		t.Fatal(err)
	}

	id = approved(t, p)["api"].ID

	if err := p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	opts := []tracker.Option{
		{Key: "Ship", Label: "ship", Action: tracker.ActShip},
		{Key: "Done", Label: "done", Action: tracker.ActDone},
		{Key: "Rework", Label: "rework", Action: tracker.ActRework},
	}
	if len(findings) > 0 {
		opts = []tracker.Option{
			{Key: "Ship", Label: "ship", Action: tracker.ActShip, Pick: []string{"anna"}},
			{Key: "Rework", Label: "rework", Action: tracker.ActReply},
		}
	}

	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "ship?", Findings: findings, Options: opts})
	if err != nil {
		t.Fatal(err)
	}

	return id, ask
}

// amendPending proposes a design that changes the title of "api".
func amendPending(t *testing.T, p *Patrol) {
	t.Helper()

	diff, err := p.tasks.ProposeDesign(t.Context(), "DEMO-1", &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API again")}})
	if err != nil || len(diff.Amend) != 1 {
		t.Fatalf("redesign %+v %v", diff, err)
	}
}

func TestApproveDesignAmendsAskingPart(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	id, ask := askingPart(t, p)

	amendPending(t, p)

	if err := p.approveDesign(ctx, "DEMO-1"); err != nil {
		t.Fatalf("approval over an asking part: %v", err)
	}

	if _, _, err := p.tasks.PendingDesign(ctx, "DEMO-1"); !errors.Is(err, tasks.ErrNoDesign) {
		t.Errorf("the approved design still waits: %v", err)
	}

	got, err := p.tracker.Get(ctx, id)
	if err != nil || got.State != tracker.StateWorking || got.Title != "Add the API again" {
		t.Errorf("part %s %q %v, want working with the new title", got.State, got.Title, err)
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil || len(asks) != 1 || asks[0].ID != ask || asks[0].AnswerKey != tracker.AnswerClosed {
		t.Errorf("asks %+v %v, want the ship ask closed", asks, err)
	}
}

// jiraMessages is the planner messages patrol left for DEMO-1 about the Jira description.
func jiraMessages(t *testing.T, p *Patrol) int {
	t.Helper()

	pending, err := p.sessions.Pending(t.Context(), "DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	n := 0

	for _, e := range pending {
		if e.Sender == patrolName && e.Text == jiraResyncText("DEMO-1") {
			n++
		}
	}

	return n
}

// An approved amend tells the planner once when Scope drifted from Jira, and says nothing without drift.
func TestApproveDesignTellsPlannerOnJiraDrift(t *testing.T) {
	t.Parallel()

	for _, drift := range []bool{false, true} {
		p, ctx := designPatrol(t), t.Context()

		noErrT(t, p.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "In Progress"},
			"goal\n\n## Scope\n\nIn: a\n\n## Next\n\n- [ ] x\n"))
		noErrT(t, p.cards.JiraSynced(ctx, "DEMO-1"))

		if drift {
			data, err := os.ReadFile(p.cards.File("DEMO-1"))
			noErrT(t, err)
			noErrT(t, os.WriteFile(p.cards.File("DEMO-1"), []byte(strings.Replace(string(data), "In: a", "In: b", 1)), 0o600)) //nolint:gosec // test temp path
		}

		askingPart(t, p)
		amendPending(t, p)
		noErrT(t, p.approveDesign(ctx, "DEMO-1"))

		want := 0
		if drift {
			want = 1
		}

		if got := jiraMessages(t, p); got != want {
			t.Errorf("drift %v: %d resync messages, want %d", drift, got, want)
		}
	}
}

func TestTapShipRefusedWhileAmended(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	p.web = &web.Server{}
	d := desk{p: p}
	id, ask := askingPart(t, p)

	amendPending(t, p)

	for _, key := range []string{"Done", "Ship"} {
		if err := d.Answer(ctx, ask, key, "", nil, nil); err == nil || !strings.Contains(err.Error(), "amended by the pending design") {
			t.Errorf("answer %s while amended: %v", key, err)
		}
	}

	if err := p.tapAsk(ctx, id, tracker.ActShip, ""); err == nil || !strings.Contains(err.Error(), "amended by the pending design") {
		t.Errorf("ship tap while amended: %v", err)
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil || len(asks) != 1 || asks[0].Answered != 0 {
		t.Fatalf("a refused tap answered the ask: %+v %v", asks, err)
	}

	if err = d.Answer(ctx, ask, "Rework", "again", nil, nil); err != nil {
		t.Errorf("rework while amended: %v", err)
	}
}

func TestTapShipRefusedWhileProposed(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	p.web = &web.Server{}
	p.proposals = proposal.New(p.db)
	d := desk{p: p}
	id, ask := askingPart(t, p)

	_, err := p.proposals.Add(ctx, &proposal.Draft{Task: "DEMO-1", Author: "coder", Target: proposal.Repo, Repo: "svc/api",
		Branch: "DEMO-1-api", Root: t.TempDir(), Path: "Makefile", Why: "test", Data: []byte("x:\n")})
	noErrT(t, err)

	const want = "apply or reject it first"

	if err = d.Answer(ctx, ask, "Ship", "", nil, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("answer Ship while proposed: %v", err)
	}

	if err = p.tapAsk(ctx, id, tracker.ActShip, ""); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ship tap while proposed: %v", err)
	}

	if err = d.Answer(ctx, ask, "Rework", "again", nil, nil); err != nil {
		t.Errorf("rework while proposed: %v", err)
	}
}

func TestTapShipWithoutDesign(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	p.web = &web.Server{}
	id, ask := askingPart(t, p)

	if err := (desk{p: p}).Answer(ctx, ask, "Done", "", nil, nil); err != nil {
		t.Errorf("done answer with no pending design: %v", err)
	}

	if amended, err := p.amendedBy(ctx, id); err != nil || amended {
		t.Errorf("amendedBy %v %v, want false", amended, err)
	}
}

func TestApproveDesignRefusedWhileReworking(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name               string
		note, running, ask bool
		want               string
	}{
		{name: "queued note", note: true, want: "the planner has an unread note"},
		{name: "running", running: true, want: "the planner is reworking the design"},
		{name: "waiting", running: true, ask: true, want: "the planner is reworking the design"},
		{name: "open question", ask: true, want: "answer the planner's question first"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p, ctx := designPatrol(t), t.Context()

			_, err := p.tasks.ProposeDesign(ctx, "DEMO-1", &tasks.Design{Parts: []tracker.PartSpec{partSpec("api", "Add the API")}})
			noErrT(t, err)
			_, err = p.sessions.Say(ctx, "DEMO-1", patrolName, "fyi")
			noErrT(t, err)

			if c.note {
				_, err = p.sessions.Say(ctx, "DEMO-1", userName, "redo it")
				noErrT(t, err)
			}

			if c.running {
				noErrT(t, p.sessions.Put(ctx, &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1",
					State: session.StateRunning}))
			}

			var ask int64
			if c.ask {
				ask, err = p.tasks.Ask(ctx, "DEMO-1", "Which repo?", nil)
				noErrT(t, err)
			}

			wantHeld(t, p, c.want, c.ask)

			if c.ask {
				noErrT(t, p.tasks.Answer(ctx, "DEMO-1", ask, "", "the api"))
			}

			deliverUserNotes(t, p)

			if c.running {
				noErrT(t, p.sessions.Ended(ctx, "DEMO-1"))
			}

			wantBoardDesign(t, p, true)

			if got := approved(t, p); len(got) != 1 {
				t.Errorf("approval once the block cleared filed %v", got)
			}

			wantBoardDesign(t, p, false)
		})
	}
}

// wantHeld wants the approval refused with why, nothing filed, the design pending and an asked question open.
func wantHeld(t *testing.T, p *Patrol, why string, asked bool) {
	t.Helper()

	ctx := t.Context()

	wantBoardDesign(t, p, false)

	if err := p.approveDesign(ctx, "DEMO-1"); !errors.Is(err, tracker.ErrState) || !strings.Contains(err.Error(), why) {
		t.Fatalf("approval: %v, want %q", err, why)
	}

	if got := partsByName(t, p); len(got) != 0 {
		t.Errorf("a refused approval filed %v", got)
	}

	if _, _, err := p.tasks.PendingDesign(ctx, "DEMO-1"); err != nil {
		t.Errorf("the design no longer waits: %v", err)
	}

	if open, err := p.tasks.HasOpenAsk(ctx, "DEMO-1"); err != nil || open != asked {
		t.Errorf("open question %v %v, want %v", open, err, asked)
	}
}

// wantBoardDesign wants the board's Design row of the task shown or not.
func wantBoardDesign(t *testing.T, p *Patrol, want bool) {
	t.Helper()

	if got, err := p.designWaits(t.Context(), "DEMO-1"); err != nil || got != want {
		t.Errorf("board design %v %v, want %v", got, err, want)
	}

	stage := tasks.StageDesign
	if got := p.waitingDesigns(t.Context(), []tasks.Task{{Key: "DEMO-1", Stage: &stage}})["DEMO-1"]; got != want {
		t.Errorf("waiting designs hold DEMO-1: %v, want %v", got, want)
	}
}

func TestBrokenDesignKeepsReviewBoard(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	_, err := p.db.ExecContext(ctx, `UPDATE task SET design = '[]' WHERE key = 'DEMO-1'`)
	noErrT(t, err)

	review, err := p.tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindReview, Repo: "svc/api",
		Origin: tracker.OriginUser, Title: "t"})
	noErrT(t, err)

	stage := tasks.StageDesign

	p.board.Update(func(n *dashboard.Board) {
		status := n.Statuses.Start
		n.Tasks = []tasks.Task{{Key: "DEMO-1", Status: &status, Stage: &stage}}
	})

	d := &web.Dashboard{Leaders: []web.LeaderCard{{Role: leader.Inspector}}}
	p.leaderBoard(ctx, d, time.Now(), nil)

	if cards := d.Leader(leader.Inspector).Cards; len(cards) != 1 || cards[0].ID != review {
		t.Errorf("inspector cards %+v, want review %d", cards, review)
	}

	if err := p.readErrs["leaders"]; err == nil || !strings.Contains(err.Error(), "design of DEMO-1") {
		t.Errorf("leaders section error %v, want the design of DEMO-1", err)
	}
}

func deliverUserNotes(t *testing.T, p *Patrol) {
	t.Helper()

	pending, err := p.sessions.Pending(t.Context(), "DEMO-1")
	noErrT(t, err)

	for _, e := range pending {
		if e.Sender == userName {
			noErrT(t, p.sessions.Delivered(t.Context(), e.ID))
		}
	}
}

func TestUserStopBlocksButPatrolStopDoesNot(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	p.sched = scheduler.New(t.Context())
	stopped := func() bool { return p.taskStopped(ctx, "DEMO-1") }

	if err := p.windDown(ctx); err != nil || stopped() {
		t.Fatalf("patrol's own stop: err %v, stopped %v", err, stopped())
	}

	if err := p.stop(ctx, "DEMO-1"); err != nil || !stopped() {
		t.Fatalf("the user's stop: err %v, stopped %v", err, stopped())
	}

	if err := p.windDown(ctx); err != nil || !stopped() {
		t.Fatalf("patrol's own stop: err %v, stopped %v", err, stopped())
	}

	if err := p.tasks.SetRun(ctx, "DEMO-1", tracker.RunAuto, "user"); err != nil || stopped() {
		t.Fatalf("resume: err %v, stopped %v", err, stopped())
	}
}
