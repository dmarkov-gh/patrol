package area

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
)

const (
	qFrom  = 1000
	qUntil = 2000
)

// seedRun inserts a renovator run, ended unless result is empty.
func seedRun(t *testing.T, r *Runs, kind string, started int64, result, outcome string, tokens, minutes int) int64 {
	t.Helper()

	ended := started + 60
	if result == "" {
		ended = 0
	}

	res, err := r.DB.ExecContext(t.Context(), `INSERT INTO area_run (area, kind, started, ended, result, outcome, tokens, minutes)
		VALUES ('renovator', ?, ?, ?, ?, ?, ?, ?)`, kind, started, ended, result, outcome, tokens, minutes)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

func seedIssue(t *testing.T, r *Runs, origin, state string, closed int64) int64 {
	t.Helper()

	res, err := r.DB.ExecContext(t.Context(), `INSERT INTO item (created, updated, kind, category, origin, title, state, closed)
		VALUES (1, 1, 'issue', 'friction', ?, 'x', ?, ?)`, origin, state, closed)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

func seedDelivery(t *testing.T, r *Runs, row *bus.Row, attempts int) int64 {
	t.Helper()

	id, err := bus.Insert(t.Context(), r.DB, row)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.DB.ExecContext(t.Context(), `UPDATE delivery SET attempts = ? WHERE id = ?`, attempts, id); err != nil {
		t.Fatal(err)
	}

	return id
}

// seedAnswered is seedDelivery for a row a run answered at its time.
func seedAnswered(t *testing.T, r *Runs, row *bus.Row, attempts int) int64 {
	t.Helper()

	id := seedDelivery(t, r, row, attempts)

	if _, err := r.DB.ExecContext(t.Context(), `UPDATE delivery SET answered_at = at WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	return id
}

// seedAsk stores a keeper's ask in state at at: open or answered.
func seedAsk(t *testing.T, r *Runs, state string, at int64) int64 {
	t.Helper()

	id, err := bus.Insert(t.Context(), r.DB, &bus.Row{At: at, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser,
		Sender: "keeper", Blocks: bus.TextBlocks("n"), Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, Kind: bus.KindAction})
	if err != nil {
		t.Fatal(err)
	}

	if state != AskOpen {
		if _, err = bus.AnswerAction(t.Context(), r.DB, id, at); err != nil {
			t.Fatal(err)
		}
	}

	return id
}

// message is a message to the guard.
func message(sender, transport string, at int64) *bus.Row {
	return &bus.Row{At: at, Channel: bus.ChannelRun, Recipient: "guard", Sender: sender, Blocks: bus.TextBlocks("m"),
		Expects: bus.ExpectsFrom(sender, "guard"), Transport: transport}
}

// failTwice has two guard runs take message id and end with a timeout, each followed by its Release.
func failTwice(t *testing.T, r *Runs, id int64) {
	t.Helper()

	for range 2 {
		run, err := r.Start(t.Context(), "guard", KindMessage, "h", []int64{id})
		if err != nil {
			t.Fatal(err)
		}

		run.Result = EndTimeout
		if err = r.End(t.Context(), &run); err != nil {
			t.Fatal(err)
		}

		if _, err = r.Release(t.Context(), run.ID, run.Result, 0); err != nil {
			t.Fatal(err)
		}
	}
}

// takenBy has a guard run take message id and end with result, the message left delivered.
func takenBy(t *testing.T, r *Runs, id int64, result string) {
	t.Helper()

	run, err := r.Start(t.Context(), "guard", KindMessage, "h", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	run.Result = result
	if err = r.End(t.Context(), &run); err != nil {
		t.Fatal(err)
	}
}

type seeded struct {
	emptyClean, emptyFindings int64
	done, wontfix             []int64
	stewardDone, gone         int64
	answered, open            int64
	unanswered, exhausted     int64
	// patrolServed are patrol messages whose run ended with a result; patrolFailed timed out and patrolNew waits, all ack.
	patrolServed            []int64
	patrolFailed, patrolNew int64
	// answeredOther are user and subscription messages whose run ended answer or findings; userClean stays unanswered.
	answeredOther []int64
	userClean     int64
}

// seedPatrolMessages adds patrol's own messages to the guard: three whose run ended answer, clean and findings, one whose
// run timed out and one no run took.
func seedPatrolMessages(t *testing.T, r *Runs, s *seeded) {
	t.Helper()

	for _, result := range []string{ResAnswer, ResClean, ResFindings} {
		id := seedDelivery(t, r, message(bus.SubscriberPatrol, bus.TransportQueued, 1250), 0)
		takenBy(t, r, id, result)

		s.patrolServed = append(s.patrolServed, id)
	}

	s.patrolFailed = seedDelivery(t, r, message(bus.SubscriberPatrol, bus.TransportQueued, 1260), 0)
	takenBy(t, r, s.patrolFailed, EndTimeout)

	s.patrolNew = seedDelivery(t, r, message(bus.SubscriberPatrol, bus.TransportQueued, 1270), 0)
}

// seedOtherMessages adds to the guard a user and a subscription message whose run ended answer, a subscription message
// whose run ended findings, and a user message whose run ended clean.
func seedOtherMessages(t *testing.T, r *Runs, s *seeded) {
	t.Helper()

	for _, sender := range []string{"user", bus.SubAuthor} {
		id := seedDelivery(t, r, message(sender, bus.TransportQueued, 1280), 0)
		takenBy(t, r, id, ResAnswer)

		s.answeredOther = append(s.answeredOther, id)
	}

	id := seedDelivery(t, r, message(bus.SubAuthor, bus.TransportQueued, 1285), 0)
	takenBy(t, r, id, ResFindings)

	s.answeredOther = append(s.answeredOther, id)

	s.userClean = seedDelivery(t, r, message("user", bus.TransportQueued, 1290), 0)
	takenBy(t, r, s.userClean, ResClean)
}

func seedQuality(t *testing.T, r *Runs) seeded {
	t.Helper()

	var s seeded

	seedRun(t, r, KindDeep, 1100, ResFindings, `{"issues":[5]}`, 100, 2)
	s.emptyClean = seedRun(t, r, KindDeep, 1200, ResClean, `{}`, 50, 1)
	s.emptyFindings = seedRun(t, r, KindDeep, 1300, ResFindings, `{"errors":["dropped"]}`, 70, 3)
	seedRun(t, r, KindCall, 1400, ResClean, `{}`, 10, 1)
	seedRun(t, r, KindMessage, 1500, ResAnswer, `{}`, 20, 1)
	seedRun(t, r, KindDeep, 1600, EndTimeout, `{}`, 5, 1)
	seedRun(t, r, KindDeep, 900, ResClean, `{}`, 1000, 10)
	seedRun(t, r, KindDeep, qUntil, ResClean, `{}`, 1000, 10)
	seedRun(t, r, KindDeep, 1700, "", `{}`, 1000, 10)

	s.done = append(s.done, seedIssue(t, r, "area:renovator", "done", 1100), seedIssue(t, r, "area:renovator", "done", 1200))
	s.wontfix = append(s.wontfix, seedIssue(t, r, "area:renovator", "wontfix", 1300))
	seedIssue(t, r, "area:renovator", "wontfix", 2500)
	seedIssue(t, r, "area:renovator", "working", 0)
	seedIssue(t, r, "user", "done", 1100)
	s.stewardDone = seedIssue(t, r, "area:steward", "done", 1100)
	s.gone = seedIssue(t, r, "area:verifier", "wontfix", 1100)

	seedAsk(t, r, AskDone, 1100)
	s.answered = seedAsk(t, r, AskRefused, 1200)
	s.open = seedAsk(t, r, AskOpen, 1300)
	seedAsk(t, r, AskOpen, 500)

	s.unanswered = seedDelivery(t, r, message("user", bus.TransportRead, 1100), 1)
	s.exhausted = seedDelivery(t, r, message("user", bus.TransportQueued, 1200), 0)
	failTwice(t, r, s.exhausted)
	seedPatrolMessages(t, r, &s)
	seedOtherMessages(t, r, &s)
	seedAnswered(t, r, message("user", bus.TransportRead, 1300), 0)
	seedDelivery(t, r, message(bus.JobAuthor(7), bus.TransportRead, 1400), 0)
	seedDelivery(t, r, message("user", bus.TransportRead, qUntil), 0)

	return s
}

func TestQualityCounts(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	s := seedQuality(t, r)

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	want := []AgentQuality{
		{
			Agent: "guard", Runs: map[string]int{}, Exhausted: []int64{s.exhausted},
			Unanswered: []int64{s.unanswered, s.exhausted, s.userClean},
		},
		{Agent: "keeper", Runs: map[string]int{}, Answered: 2, Open: []int64{s.open}},
		{
			Agent: "renovator", Runs: map[string]int{KindDeep: 4, KindCall: 1, KindMessage: 1}, Tokens: 255, Minutes: 9, Deep: 3,
			EmptyDeep: []int64{s.emptyClean, s.emptyFindings}, Done: s.done, Wontfix: s.wontfix,
		},
		{Agent: "steward", Runs: map[string]int{}, Done: []int64{s.stewardDone}},
	}
	if !reflect.DeepEqual(q.Agents, want) {
		t.Fatalf("agents\n%+v\nwant\n%+v", q.Agents, want)
	}

	out := q.Render()
	for _, want := range []string{"## renovator", "call 1, deep 4, message 1", "255 tokens, 9 minutes", "empty 2",
		fmt.Sprintf("run %d", s.emptyClean), fmt.Sprintf("#%d", s.wontfix[0]), fmt.Sprintf("ask %d", s.open),
		fmt.Sprintf("Q%d", s.exhausted), fmt.Sprintf("done 2 (#%d, #%d), wontfix 1", s.done[0], s.done[1])} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}

	checkQualityHidden(t, q, &s)
}

// checkQualityHidden checks that the digest shows neither the agent outside the registry nor an answered ask's id.
func checkQualityHidden(t *testing.T, q *Quality, s *seeded) {
	t.Helper()

	out, refs := q.Render(), q.Refs()

	for _, absent := range []string{"verifier", refAsk(s.answered), refIssue(s.gone)} {
		if strings.Contains(out, absent) || refs[absent] {
			t.Errorf("render or refs hold %q:\n%s", absent, out)
		}
	}

	if !strings.Contains(out, "answered 2,") {
		t.Errorf("render lacks the answered count:\n%s", out)
	}
}

func TestQualityMessagesSkipPatrolNotices(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	s := seedQuality(t, r)

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	refs, out := q.Refs(), q.Render()

	for _, id := range append(slices.Clone(s.patrolServed), s.patrolFailed, s.patrolNew) {
		if refs[refMessage(id)] {
			t.Errorf("patrol message %d, which expects a read, is cited:\n%s", id, out)
		}
	}

	for _, id := range []int64{s.unanswered} {
		if !refs[refMessage(id)] {
			t.Errorf("message %d is unanswered but has no ref:\n%s", id, out)
		}
	}
}

func TestQualitySkipsAgentReplies(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)

	reply := func(subject int64, expects bus.Expects) int64 {
		row := message("keeper", bus.TransportRead, 1100)
		row.Kind, row.AboutRun, row.Expects = bus.KindReply, subject, expects

		return seedDelivery(t, r, row, 0)
	}

	agentReply, takenAck := reply(5, bus.ExpectsAck), reply(0, bus.ExpectsAck)
	bareAnswer, takenAnswer := reply(0, bus.ExpectsAnswer), reply(0, bus.ExpectsAnswer)
	plain := seedDelivery(t, r, message("user", bus.TransportRead, 1100), 0)

	taken := seedRun(t, r, KindMessage, 1100, EndNoAnswer, `{}`, 10, 1)
	for _, id := range []int64{takenAck, takenAnswer} {
		if _, err := r.DB.ExecContext(t.Context(), `UPDATE delivery SET taken_by_run = ? WHERE id = ?`, taken, id); err != nil {
			t.Fatal(err)
		}
	}

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	refs := q.Refs()

	for _, id := range []int64{agentReply, takenAck, bareAnswer} {
		if refs[refMessage(id)] {
			t.Errorf("reply %d is cited as unanswered", id)
		}
	}

	for _, id := range []int64{takenAnswer, plain} {
		if !refs[refMessage(id)] {
			t.Errorf("message %d is unanswered but has no ref", id)
		}
	}
}

func TestQualityMessagesSkipAnsweredRuns(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	s := seedQuality(t, r)

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	refs, out := q.Refs(), q.Render()

	for _, id := range s.answeredOther {
		if refs[refMessage(id)] {
			t.Errorf("message %d whose run ended answer is cited:\n%s", id, out)
		}
	}

	if !refs[refMessage(s.userClean)] {
		t.Errorf("user message %d whose run ended clean has no ref:\n%s", s.userClean, out)
	}
}

func TestQualityMessagesSkipClosed(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	listed := seedDelivery(t, r, message("user", bus.TransportQueued, 1100), 0)
	takenBy(t, r, listed, EndTimeout)

	closed := seedDelivery(t, r, message("user", bus.TransportQueued, 1200), 0)
	takenBy(t, r, closed, EndTimeout)

	exhausted := seedDelivery(t, r, message("user", bus.TransportQueued, 1300), 0)
	failTwice(t, r, exhausted)

	for _, id := range []int64{closed, exhausted} {
		if _, err := r.DB.ExecContext(t.Context(), `UPDATE delivery SET reason = 'why' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	want := []AgentQuality{{Agent: "guard", Runs: map[string]int{}, Unanswered: []int64{listed}}}
	if !reflect.DeepEqual(q.Agents, want) {
		t.Fatalf("agents\n%+v\nwant\n%+v", q.Agents, want)
	}

	refs, out := q.Refs(), q.Render()
	if !refs[refMessage(listed)] || refs[refMessage(closed)] || refs[refMessage(exhausted)] {
		t.Errorf("refs %v:\n%s", refs, out)
	}

	for _, id := range []int64{closed, exhausted} {
		if strings.Contains(out, fmt.Sprintf("Q%d", id)) {
			t.Errorf("render cites closed message %d:\n%s", id, out)
		}
	}
}

func TestQualityMessagesExhaustedFailed(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	failed := seedDelivery(t, r, message("user", bus.TransportQueued, 1100), 0)
	failTwice(t, r, failed)

	once := seedDelivery(t, r, message("user", bus.TransportQueued, 1200), 0)
	takenBy(t, r, once, EndTimeout)

	named := seedAnswered(t, r, message("user", bus.TransportQueued, 1300), 0)
	failTwice(t, r, named)

	closed := seedDelivery(t, r, message("user", bus.TransportQueued, 1400), 0)
	failTwice(t, r, closed)

	if _, err := r.DB.ExecContext(t.Context(), `UPDATE delivery SET reason = 'gone' WHERE id = ?`, closed); err != nil {
		t.Fatal(err)
	}

	var got string
	if err := r.DB.QueryRowContext(t.Context(), `SELECT group_concat(transport, ' ') FROM (SELECT transport FROM delivery
		WHERE id IN (?, ?) ORDER BY id)`, failed, once).Scan(&got); err != nil || got != "failed delivered" {
		t.Fatalf("transports %q, %v; want the twice-failed row failed and the once-taken one delivered", got, err)
	}

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	want := []AgentQuality{{Agent: "guard", Runs: map[string]int{}, Exhausted: []int64{failed}, Unanswered: []int64{failed, once}}}
	if !reflect.DeepEqual(q.Agents, want) {
		t.Fatalf("agents\n%+v\nwant\n%+v", q.Agents, want)
	}
}

func TestQualityWindow(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	seedQuality(t, r)

	q, err := r.Quality(t.Context(), 5000, 6000)
	if err != nil {
		t.Fatal(err)
	}

	if len(q.Agents) != 0 || q.Render() != "" || len(q.Refs()) != 0 {
		t.Fatalf("a window past every row gave %+v", q)
	}
}

func renovatorRow(t *testing.T, q *Quality) *AgentQuality {
	t.Helper()

	for i := range q.Agents {
		if q.Agents[i].Agent == "renovator" {
			return &q.Agents[i]
		}
	}

	t.Fatalf("no renovator row: %+v", q.Agents)

	return nil
}

func TestQualityAskedDeepNotEmpty(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	now := time.Unix(1100, 0)
	r.Now = func() time.Time { return now }

	queueDeep(t, r, "renovator", bus.SubscriberUser)

	asked := cleanDeepPass(t, r)
	if err := r.AnswerDeep(ctx, asked.ID); err != nil {
		t.Fatal(err)
	}

	planned := cleanDeepPass(t, r)
	if !asked.Asked || planned.Asked {
		t.Errorf("asked %v, planned %v", asked.Asked, planned.Asked)
	}

	checkOneAskedPass(t, r, planned.ID)

	dropped, err := bus.Prune(ctx, r.DB, qUntil, qUntil)
	if err != nil || dropped != 1 {
		t.Fatalf("pruned %d, %v; want the deep request", dropped, err)
	}

	checkOneAskedPass(t, r, planned.ID)
}

// cleanDeepPass starts a renovator deep run and ends it clean.
func cleanDeepPass(t *testing.T, r *Runs) Run {
	t.Helper()

	run, err := r.Start(t.Context(), "renovator", KindDeep, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	run.Result = ResClean
	if err = r.End(t.Context(), &run); err != nil {
		t.Fatal(err)
	}

	return run
}

// checkOneAskedPass wants one asked deep pass and one empty planned one in the digest.
func checkOneAskedPass(t *testing.T, r *Runs, planned int64) {
	t.Helper()

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	got := renovatorRow(t, q)
	if got.Runs[KindDeep] != 2 || got.Deep != 1 || got.AskedDeep != 1 || !slices.Equal(got.EmptyDeep, []int64{planned}) {
		t.Errorf("runs %v, deep %d, asked %d, empty %v; want 2, 1, 1, [%d]", got.Runs, got.Deep, got.AskedDeep, got.EmptyDeep,
			planned)
	}

	if out := q.Render(); !strings.Contains(out, "deep passes: 1, empty 1") || !strings.Contains(out, "asked 1") {
		t.Errorf("render:\n%s", out)
	}
}

func TestQualityRefsMatchRender(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	firstWontfix := seedIssue(t, r, "area:renovator", "wontfix", 1100)
	firstDone := seedIssue(t, r, "area:renovator", "done", 1100)

	for range qualityListMax + 4 {
		seedIssue(t, r, "area:renovator", "wontfix", 1100)
		seedIssue(t, r, "area:renovator", "done", 1100)
	}

	q, err := r.Quality(t.Context(), qFrom, qUntil)
	if err != nil {
		t.Fatal(err)
	}

	refs, out := q.Refs(), q.Render()
	if len(refs) != 2*qualityListMax || refs[refIssue(firstWontfix)] || refs[refIssue(firstDone)] ||
		strings.Count(out, "newest 20 of 25") != 2 || !strings.Contains(out, "asked 0") {
		t.Fatalf("%d refs:\n%s", len(refs), out)
	}

	printed := map[string]bool{}
	for _, ref := range Cited(out) {
		printed[ref] = true
	}

	if !maps.Equal(printed, refs) {
		t.Errorf("render prints %v, refs hold %v", printed, refs)
	}
}

func TestCitedNormalisesRefs(t *testing.T) {
	t.Parallel()

	got := Cited("Run 5 and ASK  3 show #7; q9 and Q10, runs 4 and rerun")
	if want := []string{"run 5", "ask 3", "#7", "Q9", "Q10"}; !slices.Equal(got, want) {
		t.Errorf("cited %v, want %v", got, want)
	}
}
