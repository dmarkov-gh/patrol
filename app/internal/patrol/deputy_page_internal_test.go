package patrol

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/deputy"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/scheduler"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func deputyPatrol(t *testing.T) *Patrol {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &Patrol{paths: pp, db: db, tracker: tracker.New(db)}
}

func TestDeputyBoardHidesAVerdict(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		end                   tracker.VerdictEnd
		after                 func(t *testing.T, p *Patrol, row *tracker.DeputyVerdict)
		outcome, pick, result string
		hidden                bool
	}{
		"unsure, not answered": {tracker.VerdictEnd{Result: deputy.ResultUnsure, Reason: "no log"}, nil, outcomeJudged, "", "", true},
		"unsure, answered":     {tracker.VerdictEnd{Result: deputy.ResultUnsure, Reason: "no log"}, userLands, outcomeJudged, "", "unsure", false},
		"passed, answered": {tracker.VerdictEnd{Result: deputy.ResultPassed, Pick: "Land", Action: tracker.ActLand, Reason: "it holds"},
			userLands, outcomeJudged, "land it", "", false},
		"passed, closed": {tracker.VerdictEnd{Result: deputy.ResultPassed, Pick: "Land", Action: tracker.ActLand, Reason: "it holds"},
			func(t *testing.T, p *Patrol, row *tracker.DeputyVerdict) {
				t.Helper()
				noErrT(t, p.tracker.SetState(t.Context(), row.Item, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
			}, tracker.OutcomeClosed, "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx := deputyPatrol(t), t.Context()
			row := judgedAsk(t, p)
			_, err := p.tracker.EndVerdict(ctx, row.ID, &c.end)
			noErrT(t, err)

			if c.after != nil {
				c.after(t, p, row)
			}

			var d web.Dashboard

			p.deputyBoard(ctx, &d)

			if d.Deputy == nil || len(d.Deputy.Decisions) != 1 {
				t.Fatalf("deputy %+v, want one decision", d.Deputy)
			}

			x, shown := d.Deputy.Decisions[0], c.pick != "" || c.result != ""
			if x.Outcome != c.outcome || x.Hidden != c.hidden || x.Pick != c.pick || x.Result != c.result || (x.Why == c.end.Reason) != shown {
				t.Errorf("decision %+v, want %+v", x, c)
			}
		})
	}
}

// userLands answers the ask of row as the user and sets the answer beside its verdict.
func userLands(t *testing.T, p *Patrol, row *tracker.DeputyVerdict) {
	t.Helper()

	_, err := p.tracker.Answer(t.Context(), row.Ask, "Land", "")
	noErrT(t, err)

	events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{tracker.EventAnswered}})
	noErrT(t, err)

	for k := range events {
		noErrT(t, p.NoteDeputyAnswer(t.Context(), p.db, &events[k]))
	}
}

func TestDeputyWaitsOnReload(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	logOnFail(t, p)

	ctx := t.Context()
	want := func(when, why string) {
		t.Helper()

		if got := p.deputyHeldWhy(ctx); got != why {
			t.Errorf("%s: held %q, want %q", when, got, why)
		}
	}

	p.markReload(7, false)
	want("a plain pending reload", "")

	p.markReload(8, true)
	want("a critical pending reload", deputyWaitReload)

	p.reloadFailed.Store(true)
	p.softenReload()
	want("a failed reload", "")

	p.reloading.Store(true)
	want("a running reload", deputyWaitReload)

	item, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErrT(t, err)

	b, err := deputyPage(ctx, p.tracker, time.Now(), []issueflow.DeputyWait{{Ask: 1, Item: item, Since: 5, Why: deputyWaitReload}})
	noErrT(t, err)

	row := web.DeputyWait{Ask: 1, Item: item, Title: "typo", Why: deputyWaitReload, Since: 5}
	if len(b.Waiting) != 1 || b.Waiting[0] != row {
		t.Errorf("waiting %+v, want %+v", b.Waiting, row)
	}
}

// watchCard opens a page with the item's card; frame reads its stream to the next data with or without the text.
func watchCard(t *testing.T, p *Patrol, id int64) (frame func(when, text string, has bool)) {
	t.Helper()

	ctx := t.Context()
	addr := startWeb(t, p)
	p.web.OnDashboard(func(web.Want) web.Dashboard {
		var d web.Dashboard

		if v, verr := p.tracker.Issue(ctx, id); verr == nil {
			cards := []tracker.ItemView{v}
			p.markJudged(ctx, cards)
			d.Leader(leader.Steward).Cards = append(d.Leader(leader.Steward).Cards, cards[0].ItemSummary)
		}

		return d
	}, nil)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/patrol/api/stream", http.NoBody)
	noErr(t, err)
	resp, err := (&http.Client{Timeout: heldWriterWait}).Do(req)
	noErr(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })

	stream := bufio.NewReader(resp.Body)

	return func(when, text string, has bool) {
		t.Helper()

		for {
			line, rerr := stream.ReadString('\n')
			if rerr != nil {
				t.Fatalf("%s: the page got no such frame: %v", when, rerr)
			}

			if strings.HasPrefix(line, "data:") && strings.Contains(line, text) == has {
				return
			}
		}
	}
}

func TestDeputyMarksTheOpenAsk(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	p.runner = p.newRunner()
	ctx := t.Context()
	row := judgedAsk(t, p)

	id := fileBug(t, p, "waits")
	held, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErr(t, err)
	noErr(t, p.tracker.SetDeputyLevel(ctx, 1))
	frame := watchCard(t, p, id)

	frame("an open page", deputyWaitReload, false)
	p.reloading.Store(true)
	noErr(t, p.DeputyPass(ctx))
	frame("a new wait reason", deputyWaitReload, true)

	const onlyYou = "only you land it"

	tellLeft := func(item, ask int64) {
		t.Helper()

		_, terr := p.tracker.Tell(ctx, &tracker.DeputyTold{Key: tracker.TakenKey(ask) + ":left", Mode: tracker.ToldAct,
			Act: tracker.ToldAnswer, Outcome: tracker.ToldLeft, Why: onlyYou, Item: item, Ask: ask})
		noErr(t, terr)
	}
	tellLeft(row.Item, row.Ask)
	tellLeft(id, held)

	want := func(when string, item int64, judging bool, why, left string) {
		t.Helper()

		v, verr := p.tracker.Issue(ctx, item)
		noErr(t, verr)

		cards := []tracker.ItemView{v}
		p.markJudged(ctx, cards)

		if c := &cards[0]; c.Judging != judging || c.JudgeWait != why || c.JudgeLeft != left {
			t.Errorf("%s: judging %t, wait %q, left %q; want %t, %q, %q", when, c.Judging, c.JudgeWait, c.JudgeLeft, judging, why, left)
		}
	}

	want("an open run", row.Item, true, "", "")
	want("a held ask", id, false, deputyWaitReload, "")

	noErr(t, p.tracker.SetDeputyLevel(ctx, 0))
	noErr(t, p.DeputyPass(ctx))
	frame("a lifted wait reason", deputyWaitReload, false)

	noErr(t, p.tracker.FreeVerdict(ctx, row.ID))
	want("a freed run", row.Item, false, "", onlyYou)

	userLands(t, p, row)
	want("an answered ask", row.Item, false, "", "")

	left := fileBug(t, p, "left with no run")
	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: left, Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErr(t, err)
	tellLeft(left, ask)

	wantLeft := func(when, why string) {
		t.Helper()

		v, verr := p.tracker.Issue(ctx, left)
		noErr(t, verr)

		if !slices.ContainsFunc(v.Events, func(e journal.Event) bool { return e.Kind == tracker.EventDeputyTold }) {
			t.Errorf("%s: the card has no deputy.told event", when)
		}

		cards := []tracker.ItemView{v}
		p.markJudged(ctx, cards)

		if got := cards[0].JudgeLeft; got != why {
			t.Errorf("%s: left %q, want %q", when, got, why)
		}
	}

	wantLeft("a left ask", onlyYou)
	noErr(t, p.TakeAsk(withCommandID(ctx, "b2"), ask))
	wantLeft("a taken ask", "")

	secs := p.boardSections()
	for i := range secs {
		if secs[i].Key != "leaders" {
			continue
		}

		if !secs[i].MovedBy(tracker.EventDeputyVerdict) || !secs[i].MovedBy(tracker.EventDeputyTold) {
			t.Error("a run or a record leaves the cards as they were")
		}
	}
}

// groomAsk is the ask of a started issue's groom, which the steward judges for the deputy.
func groomAsk(t *testing.T, p *Patrol, title string) (item, ask int64) {
	t.Helper()

	ctx, id := t.Context(), fileBug(t, p, title)

	noErr(t, p.tracker.SetRun(ctx, id, tracker.AuthorUser, tracker.RunStart))
	noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}},
		Fix: []tracker.Fix{{Path: "docs/a.md", Change: "edit"}}}))
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := p.tracker.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)
	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResGroomed})
	noErr(t, err)

	ask, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Step: st.ID, Question: "start?", Options: []tracker.Option{
		{Key: "Go", Label: "start the work", Action: tracker.ActApprove}, {Key: "Rework", Label: "rework", Action: tracker.ActReply}}})
	noErr(t, err)

	return id, ask
}

func TestDeputyMarksDueAndTaken(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	p.runner = p.newRunner()
	ctx := t.Context()
	noErr(t, p.tracker.SetDeputyLevel(ctx, 1))

	row := judgedAsk(t, p)
	id, ask := groomAsk(t, p, "waits for the user")

	const dueField = `"judge_due"`

	frame := watchCard(t, p, id)
	frame("an open page", dueField, false)

	marks := func(p *Patrol, item int64) (due int64, judging, taken bool) {
		t.Helper()

		v, err := p.tracker.Issue(ctx, item)
		noErr(t, err)

		cards := []tracker.ItemView{v}
		p.markJudged(ctx, cards)

		if why := cards[0].JudgeWait; why != "" {
			t.Errorf("#%d waits: %q", item, why)
		}

		return cards[0].JudgeDue, cards[0].Judging, cards[0].AskTaken
	}

	_, err := p.tracker.Beat(ctx, time.Now())
	noErr(t, err)
	noErr(t, p.DeputyPass(ctx))
	frame("a new due time", dueField, true)

	a, err := p.tracker.AskByID(ctx, ask)
	noErr(t, err)

	if due, judging, taken := marks(p, id); due != a.At+int64(tracker.AnswerPause.Seconds()) || judging || taken {
		t.Errorf("in the pause: due %d of an ask at %d, judging %t, taken %t", due, a.At, judging, taken)
	}

	for _, n := range []int64{ask, row.Ask} {
		noErr(t, p.TakeAsk(withCommandID(ctx, "b1"), n))
	}

	again := *p //nolint:govet // a second process over the same database
	again.runner = again.newRunner()

	for when, at := range map[string]*Patrol{"at once": p, "in a new process": &again} {
		for _, item := range []int64{id, row.Item} {
			if due, judging, taken := marks(at, item); due != 0 || judging || !taken {
				t.Errorf("%s: #%d due %d, judging %t, taken %t; want it taken alone", when, item, due, judging, taken)
			}
		}
	}

	var d web.Dashboard

	p.deputyBoard(ctx, &d)

	if d.Deputy == nil || len(d.Deputy.Judging) != 0 || len(d.Deputy.Waiting) != 0 || len(d.Deputy.History) == 0 {
		t.Errorf("deputy %+v, want the taken ask's run in the history alone", d.Deputy)
	}
}

func TestDeputyWakesAtDue(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p, ctx := askingPatrol(t), t.Context()
		p.runner, p.sched = p.newRunner(), scheduler.New(ctx)
		noErr(t, p.tracker.SetDeputyLevel(ctx, 1))

		var runs atomic.Int32

		noErr(t, p.sched.Add(jobDeputy, func() time.Duration { return time.Hour }, func(context.Context) error {
			runs.Add(1)

			return nil
		}))

		want := func(when string, after time.Duration, n int32) {
			t.Helper()

			time.Sleep(after)
			synctest.Wait()

			if got := runs.Load(); got != n {
				t.Errorf("%s: %d runs, want %d", when, got, n)
			}
		}
		pass := func() {
			t.Helper()

			_, err := p.tracker.Beat(ctx, time.Now())
			noErr(t, err)
			noErr(t, p.DeputyPass(ctx))
		}

		const gap = 20 * time.Second

		_, first := groomAsk(t, p, "first")

		pass()
		want("before the first is due", gap, 0)

		_, second := groomAsk(t, p, "second")

		pass()
		want("at the first due time", tracker.AnswerPause-gap, 1)

		noErr(t, p.tracker.TakeAsk(ctx, first))
		pass()
		want("before the second is due", gap-time.Second, 1)
		want("at the second due time", time.Second, 2)

		noErr(t, p.tracker.TakeAsk(ctx, second))
		pass()
		want("with no due time", 2*tracker.AnswerPause, 2)
	})
}

func TestDeputyBoard(t *testing.T) {
	t.Parallel()

	p, ctx := deputyPatrol(t), t.Context()
	board := func() *web.DeputyBoard {
		t.Helper()

		var d web.Dashboard

		p.deputyBoard(ctx, &d)

		if d.Deputy == nil {
			t.Fatal("no deputy on the board")
		}

		return d.Deputy
	}

	if b := board(); b.Level != "" || len(b.Levels) != tracker.DeputyLevelMax+1 || b.Levels[1].Measured {
		t.Errorf("with no level chosen: %+v, want no level and nothing measured", b)
	}

	for n, want := range []string{"off", "1", "2", "3"} {
		noErrT(t, p.tracker.SetDeputyLevel(ctx, n))

		if b := board(); b.Level != want {
			t.Errorf("at %d: level %q, want %q", n, b.Level, want)
		}
	}

	item, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErrT(t, err)

	for ask := int64(1); ask <= deputyHistory+2; ask++ {
		_, err = p.tracker.Tell(ctx, &tracker.DeputyTold{Key: fmt.Sprintf("ask:%d:card0:1", ask), Mode: tracker.ToldAct,
			Act: tracker.ToldAnswer, Outcome: tracker.ToldLeft, Why: tracker.ErrDeputy.Error() + ": no rule for it", Item: item, Ask: ask})
		noErrT(t, err)
	}

	b := board()
	if len(b.History) != deputyHistory || len(b.Decisions) != deputyHistory {
		t.Fatalf("%d dialogues, %d decisions; want the history bound twice", len(b.History), len(b.Decisions))
	}

	if d := b.Decisions[0]; d.Outcome != tracker.ToldLeft || d.Why != "no rule for it" || d.Item != item || d.Title != "typo" {
		t.Errorf("decision %+v, want the reason alone on the issue", d)
	}

	// A record with no ask of a past day, newer than every ask but still not of today.
	_, err = p.tracker.Tell(ctx, &tracker.DeputyTold{Key: "stall", Mode: tracker.ToldAct, Act: tracker.ToldRetry,
		Outcome: tracker.ToldDid, Item: item})
	noErrT(t, err)
	_, err = p.db.ExecContext(ctx, `UPDATE deputy_told SET at = at - 172800 WHERE key LIKE 'ask:%'`)
	noErrT(t, err)
	_, err = p.db.ExecContext(ctx, `UPDATE deputy_told SET at = at - 86400 WHERE key = 'stall'`)
	noErrT(t, err)

	if b = board(); len(b.Decisions) != deputyHistory || b.Decisions[0].Ask != 0 || b.Decisions[0].Act != tracker.ToldRetry {
		t.Errorf("%d decisions, first %+v; want yesterday's retry among the bounded list", len(b.Decisions), b.Decisions[0])
	}

	if b.Recheck != nil {
		t.Errorf("recheck %+v before any issue counts", b.Recheck)
	}

	wantOldTrialRows(t, p, item, board)
}

// wantOldTrialRows stores rows of the mode `trial` and wants them in the history and the decisions.
func wantOldTrialRows(t *testing.T, p *Patrol, item int64, board func() *web.DeputyBoard) {
	t.Helper()

	ctx := t.Context()
	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: item, Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErrT(t, err)
	_, err = p.tracker.Tell(ctx, &tracker.DeputyTold{Key: "old", Mode: "trial", Act: tracker.ToldAnswer,
		Outcome: tracker.ToldWould, Pick: "Land", Item: item, Ask: ask})
	noErrT(t, err)
	_, err = p.db.ExecContext(ctx, `INSERT INTO deputy_verdict (item, ask, approver, level, mode, result, pick, started, ended)
		VALUES (?, ?, 'guard', 2, 'trial', 'passed', 'Land', unixepoch(), unixepoch())`, item, ask)
	noErrT(t, err)

	b := board()

	k := slices.IndexFunc(b.History, func(h web.DeputyDialogue) bool { return h.Ask == ask })
	if k < 0 || len(b.History[k].Verdicts) != 1 ||
		!slices.ContainsFunc(b.Decisions, func(d web.DeputyDecision) bool { return d.Ask == ask && d.Outcome == tracker.ToldWould }) {
		t.Errorf("the trial rows of ask %d: history %+v, decisions %+v", ask, b.History, b.Decisions)
	}
}

func TestDeputyBoardRecheck(t *testing.T) {
	t.Parallel()

	p, ctx := deputyPatrol(t), t.Context()

	_, err := p.db.ExecContext(ctx, `INSERT INTO deputy_recheck (item, ask, answers, at, title, settled, batch, sends, sent, answered, "right",
		widened, why, filed) VALUES
		(1, 1, '[{"option":"Rework"},{"option":"Land"}]', 1, 'one', 2, 5, 1, 3, 4, 0, 1, 'wrong', 8), (2, 2, '[]', 1, 'two', 2, 5, 1, 3, 4, 1, 0, 'ok', 0),
		(3, 3, '[]', 1, 'three', 2, 5, 1, 3, 0, 0, 0, '', 0), (4, 4, '[]', 1, 'four', 2, 5, 4, 3, 0, 0, 0, '', 0),
		(5, 5, '[]', 1, 'five', 2, 0, 0, 0, 0, 0, 0, '', 0), (6, 6, '[]', 1, 'six', 0, 0, 0, 0, 0, 0, 0, '', 0)`)
	noErrT(t, err)

	var d web.Dashboard

	p.deputyBoard(ctx, &d)

	if d.Deputy == nil {
		t.Fatal("no deputy on the board")
	}

	r := d.Deputy.Recheck
	if r == nil || r.Counted != 1 || r.Of != tracker.RecheckBatch || r.Checked != 2 || r.Wrong != 1 || r.Widened != 1 || r.Waiting != 1 ||
		r.Lost != 1 || r.Sent != 3 || len(r.Rows) != 4 {
		t.Fatalf("recheck %+v", r)
	}

	want := web.DeputyRecheckRow{Item: 1, Title: "one", Answer: "Land", Answered: 4, Widened: true, Why: "wrong", Filed: 8}
	if !slices.Contains(r.Rows, want) {
		t.Errorf("rows %+v lack %+v", r.Rows, want)
	}
}
