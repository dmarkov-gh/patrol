package patrol

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/tracker"
)

const keeperChat = "chat-agent-keeper"

// keeperChatRun opens the keeper's chat run on p with sketch.
func keeperChatRun(t *testing.T, p *Patrol, sketch string) area.Run {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), "keeper", area.KindChat, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(t.Context(), run.ID, keeperChat))

	if sketch != "" {
		noErr(t, p.areaRuns().SetSketch(t.Context(), run.ID, sketch))
	}

	return run
}

// itemEventKinds are the kinds of the journal entries on items, sorted.
func itemEventKinds(t *testing.T, p *Patrol) []string {
	t.Helper()

	return eventRows(t, p, `SELECT kind FROM event WHERE item != 0 ORDER BY kind`)
}

// actJournal is each act.* and item entry as kind, item and text, sorted; ids, times and sessions aside.
func actJournal(t *testing.T, p *Patrol) []string {
	t.Helper()

	return eventRows(t, p, `SELECT kind || ' #' || item || ' ' || text FROM event
		WHERE kind LIKE 'act.%' OR item != 0 ORDER BY 1`)
}

func eventRows(t *testing.T, p *Patrol, query string) []string {
	t.Helper()

	rows, err := p.db.QueryContext(t.Context(), query)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var s string
		noErr(t, rows.Scan(&s))
		out = append(out, s)
	}

	noErr(t, rows.Err())

	return out
}

// stewardAnswer comments on and closes issue id, files an issue and retries the closed issue, which is refused.
func stewardAnswer(id int64) string {
	return fmt.Sprintf(`{"result":"findings","report":"triaged",`+
		`"issues":[{"kind":"bug","title":"Fix the store test","body":"FAIL x"}],"actions":[`+
		`{"item":%[1]d,"do":"comment","text":"which one?"},{"item":%[1]d,"do":"close","text":"superseded"},`+
		`{"item":%[1]d,"do":"retry","step":"triage","text":"again"}]}`, id)
}

func TestOneExecutorSameJournal(t *testing.T) {
	t.Parallel()

	ran, ctx := stewardPatrol(t), t.Context()
	answer := stewardAnswer(fileBug(t, ran, "Open"))

	run, err := ran.areaRuns().Start(ctx, area.Steward, area.KindCall, "h", nil)
	noErr(t, err)
	noErr(t, ran.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run)))
	noErr(t, os.MkdirAll(filepath.Dir(ran.areaLog(&run)), 0o755))
	noErr(t, os.WriteFile(ran.areaLog(&run), []byte(`{"type":"result","structured_output":`+answer+"}\n"), 0o600))
	noErr(t, ran.areaRunner().Tick(ctx, false))

	got, err := ran.areaRuns().Of(ctx, area.Steward, 1)
	if err != nil || len(got) != 1 || len(got[0].Outcome.Actions) != 2 || len(got[0].Outcome.Errors) != 1 {
		t.Fatalf("the run's outcome: %+v, %v", got, err)
	}

	msgs, err := ran.areaRuns().Messages(ctx, area.Steward, 10, true)
	noErr(t, err)

	i := slices.IndexFunc(msgs, func(m area.Message) bool { return strings.HasPrefix(m.Body, arearun.RefusedPrefix) })
	if i < 0 {
		t.Fatalf("the run's refusal: %+v", msgs)
	}

	refusal := msgs[i].Body

	want := actJournal(t, ran)
	if !slices.ContainsFunc(want, func(e string) bool { return strings.HasPrefix(e, "act.") }) {
		t.Fatalf("the run journals no act: %v", want)
	}

	for _, closing := range []bool{false, true} {
		p := stewardPatrol(t)
		fileBug(t, p, "Open")

		chat, serr := p.areaRuns().Start(ctx, area.Steward, area.KindChat, "h", nil)
		noErr(t, serr)
		noErr(t, p.areaRuns().SetSession(ctx, chat.ID, "chat-agent-steward"))

		reply := p.Act(ctx, &ActRequest{Session: "chat-agent-steward", Close: closing, Answer: json.RawMessage(answer)})
		if !reply.Taken || len(reply.Outcome.Actions) != 2 || reply.Refused != refusal {
			t.Errorf("close %v: reply %+v, want the run's refusal %q", closing, reply, refusal)
		}

		if j := actJournal(t, p); !slices.Equal(j, want) {
			t.Errorf("close %v: journal\n%v\nthe run's\n%v", closing, j, want)
		}
	}
}

func TestActRefusesBadAnswer(t *testing.T) {
	t.Parallel()

	const answer = `{"result":"findings","report":"r","issues":[{"kind":"bug","title":"Fix","body":"b"}]}`

	for _, c := range []struct{ name, session, sketch, answer, want string }{
		{"unknown field", keeperChat, "", `{"result":"findings","report":"r","note":"x"}`, "`note`"},
		{"block outside the outputs", keeperChat, "", `{"result":"findings","report":"r","instructions":[{"repo":"a","text":"t"}]}`, "`instructions`"},
		{"bad enum", keeperChat, "", `{"result":"maybe","report":"r"}`, "result"},
		{"not an agent chat", "DEMO-1", "", answer, ""},
		{"worktree chat", keeperChat, "--worktree /w", answer, ""},
	} {
		p := areaPatrol(t)
		run := keeperChatRun(t, p, c.sketch)

		reply := p.Act(t.Context(), &ActRequest{Session: c.session, Answer: json.RawMessage(c.answer)})
		if reply.Taken || !strings.Contains(reply.Refused, c.want) {
			t.Errorf("%s: reply %+v, want a refusal naming %q", c.name, reply, c.want)
		}

		got, err := p.openAreaRun(t.Context(), run.ID)
		if err != nil || len(got.Output.Issues) != 0 || len(got.Outcome.Issues) != 0 || len(itemEventKinds(t, p)) != 0 {
			t.Errorf("%s: a refused answer was carried out: %+v, %v", c.name, got, err)
		}
	}
}

func TestChatActsAccumulate(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	run := keeperChatRun(t, p, "")

	held, err := bus.Insert(ctx, p.db, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: keeperChat, Sender: "DEMO-1",
		Blocks: bus.TextBlocks("look"), Expects: bus.ExpectsAck, Transport: bus.TransportDelivered})
	noErr(t, err)

	sends := `{"to":"steward","text":"a"},{"to":"steward","text":"b"},{"to":"steward","text":"c"}`
	for i, title := range []string{"Fix one", "Fix two"} {
		answer := `{"result":"findings","report":"mid","issues":[{"kind":"bug","title":"` + title + `","body":"b"}],` +
			`"messages":[` + sends + `]}`
		if i == 1 {
			answer = strings.TrimSuffix(answer, "}") + fmt.Sprintf(`,"replies":{"%d":{"verdict":"read","text":""}}}`, held)
		}

		reply := p.Act(ctx, &ActRequest{Session: keeperChat, Answer: json.RawMessage(answer)})
		if !reply.Taken {
			t.Fatalf("act %s: %+v", title, reply)
		}

		if i == 1 && (len(reply.Outcome.Sent) != area.MaxSends-3 || !strings.Contains(reply.Refused, "at most")) {
			t.Fatalf("the second act's sends past MaxSends: %+v", reply)
		}
	}

	got, err := p.openAreaRun(ctx, run.ID)
	if err != nil || len(got.Output.Issues) != 2 || len(got.Outcome.Issues) != 2 || len(got.Outcome.Sent) != area.MaxSends ||
		got.Output.Report != "" {
		t.Fatalf("after two acts: %+v, %v", got, err)
	}

	var transport string
	noErr(t, p.db.QueryRowContext(ctx, `SELECT transport FROM delivery WHERE id = ?`, held).Scan(&transport))

	if transport != "read" {
		t.Errorf("the chat's reply left #%d %s, want read", held, transport)
	}

	reply := p.Act(t.Context(), &ActRequest{Session: keeperChat, Close: true, Answer: json.RawMessage(`{"result":"answer","report":"done"}`)})
	if !reply.Taken {
		t.Fatalf("close: %+v", reply)
	}

	got, err = p.openAreaRun(t.Context(), run.ID)
	if err != nil || len(got.Outcome.Issues) != 2 || got.Output.Report != "done" || got.Output.Result != area.ResAnswer {
		t.Fatalf("after the close: %+v, %v", got, err)
	}
}

// New issues reach the steward as triage messages that go ahead of its other queued messages and are never batched,
// whatever its intake; its run decides them through the executor, and the one it leaves out is lost.
func TestTriageDeliveryRunDecidesNewIssues(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	steward := &p.cfg.Areas[1]
	a, b := fileBug(t, p, "A"), fileBug(t, p, "B")

	if p.readIntake().On(ctx, area.Steward) {
		t.Fatal("the intake is on, want it off")
	}

	p.tell(ctx, area.Steward, "#9 needs you: coder blocked", bus.Topic{Item: 9})

	for _, id := range []int64{a, b, a} {
		p.tell(ctx, area.Steward, bus.TriageBody(id, "T"), bus.Topic{Item: id})
	}

	if pending, err := p.tracker.TriagePending(ctx, area.Steward, a); err != nil || !pending {
		t.Fatalf("triage of #%d pending %v, %v; want queued", a, pending, err)
	}

	kind, msgs, err := p.areaRunner().NextRun(ctx, steward)
	if err != nil || kind != area.KindMessage || len(msgs) != 3 {
		t.Fatalf("next %q with %d messages, %v; want a message run over the older message and the two triages", kind, len(msgs), err)
	}

	run, err := p.areaRuns().Start(ctx, area.Steward, area.KindMessage, "h", []int64{msgs[1].ID, msgs[2].ID})
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run)))

	if open, oerr := p.tracker.Triaging(ctx, area.Steward); oerr != nil || !slices.Equal(open, []int64{a, b}) {
		t.Fatalf("triaging %v, %v; want %d and %d", open, oerr, a, b)
	}

	answer := fmt.Sprintf(`{"result":"clean","report":"triaged","triage":[{"issue":%d,"result":"accept","report":"take it","level":"high"}]}`, a)

	noErr(t, os.MkdirAll(filepath.Dir(p.areaLog(&run)), 0o755))
	noErr(t, os.WriteFile(p.areaLog(&run), []byte(`{"type":"result","structured_output":`+answer+"}\n"), 0o600))
	noErr(t, p.areaRunner().Tick(ctx, false))

	wantTriageStep(t, p, a, tracker.ResAccept)
	wantTriageStep(t, p, b, tracker.ResLost)

	if got, gerr := p.tracker.Get(ctx, a); gerr != nil || got.Level != "high" {
		t.Errorf("#%d level %q, %v; want high", a, got.Level, gerr)
	}

	if pending, perr := p.tracker.TriagePending(ctx, area.Steward, a); perr != nil || pending {
		t.Errorf("triage of #%d pending %v, %v; want none after the run", a, pending, perr)
	}
}

func wantTriageStep(t *testing.T, p *Patrol, id int64, result string) {
	t.Helper()

	steps, err := p.tracker.Steps(t.Context(), id, 0)
	if err != nil || len(steps) != 1 || steps[0].Step != tracker.StepTriage || steps[0].Result != result {
		t.Errorf("#%d steps %+v, %v; want one triage %s", id, steps, err, result)
	}
}
