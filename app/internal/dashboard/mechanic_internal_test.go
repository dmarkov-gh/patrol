package dashboard

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/web"
)

var mechanicNow = time.Unix(2_000_000, 0)

func putError(t *testing.T, db *sql.DB, key string, age time.Duration) int64 {
	t.Helper()

	seq, err := journal.Record(t.Context(), db, &journal.Event{Kind: EventError, Actor: "patrol", Text: key + " failed\nsecond line",
		At: mechanicNow.Add(-age).Unix(), Payload: journal.JSON(map[string]any{"key": key, "fingerprint": key})})
	if err != nil {
		t.Fatal(err)
	}

	return seq
}

// putRun inserts a mechanic run; an empty result leaves it open.
func putRun(t *testing.T, db *sql.DB, result, output, outcome string) int64 {
	t.Helper()

	var ended int64
	if result != "" {
		ended = mechanicNow.Unix() - 5
	}

	res, err := db.ExecContext(t.Context(), `INSERT INTO area_run (area, kind, started, ended, result, output, outcome)
		VALUES ('mechanic', 'message', ?, ?, ?, ?, ?)`, mechanicNow.Unix()-60, ended, result, output, outcome)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

func putMessage(t *testing.T, db *sql.DB, seq int64, transport string, run int64) {
	t.Helper()

	_, err := bus.Insert(t.Context(), db, &bus.Row{CauseEvent: seq, At: mechanicNow.Unix() - 30, Channel: "run", Recipient: "mechanic",
		Sender: "patrol", Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAck, Transport: transport, TakenByRun: run})
	if err != nil {
		t.Fatal(err)
	}
}

func takeKeys(takes []ErrorTake) []string {
	keys := make([]string, len(takes))
	for i := range takes {
		keys[i] = takes[i].Key
	}

	return keys
}

// seedTakes journals k1 twice (the newer one answered with an issue), k2 queued and seen, k3 with no message, k4 in an
// open run, and `old` past the window; it returns the seqs of the answered k1 and of k2.
func seedTakes(t *testing.T, db *sql.DB) (answered, queued int64) {
	t.Helper()

	putError(t, db, "k1", 100*time.Second)

	answered = putError(t, db, "k1", 50*time.Second)
	putMessage(t, db, answered, "read", putRun(t, db, area.ResFindings, `{"report":"the report","answer":"a note"}`, `{"issues":[5]}`))

	queued = putError(t, db, "k2", 40*time.Second)
	putMessage(t, db, queued, "queued", 0)

	putError(t, db, "k3", 30*time.Second)

	open := putError(t, db, "k4", 20*time.Second)
	putMessage(t, db, open, "delivered", putRun(t, db, "", "{}", "{}"))

	putError(t, db, "old", DefaultLimits().SeenFor+time.Minute)

	if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: EventGarageSeen, Actor: "user",
		Payload: journal.JSON(map[string]any{"seq": queued})}); err != nil {
		t.Fatal(err)
	}

	return answered, queued
}

func TestErrorTakesNewestPerKeyWithinWindow(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	answered, queued := seedTakes(t, db)

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"k4", "k3", "k2", "k1"}; !reflect.DeepEqual(takeKeys(got), want) {
		t.Fatalf("keys %v, want %v", takeKeys(got), want)
	}

	if got[3].Take.Seq != answered || got[3].Text != "k1 failed\nsecond line" {
		t.Errorf("k1 %+v, want the newer event", got[3])
	}

	if got[2].Take.Seq != queued || !got[2].Seen || got[3].Seen || got[0].Seen {
		t.Errorf("seen: k2 %t, k1 %t, k4 %t; want only k2", got[2].Seen, got[3].Seen, got[0].Seen)
	}
}

func TestErrorTakesItem(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if _, err := db.ExecContext(t.Context(), `INSERT INTO item (id, created, updated, kind, category, origin, task, repo, title)
		VALUES (7, 1, 1, 'part', '', 'planner', 'KEY-1', 'repo', 'a part')`); err != nil {
		t.Fatal(err)
	}

	seq, err := journal.Record(t.Context(), db, &journal.Event{Kind: EventError, Actor: "patrol", Text: "take failed",
		At: mechanicNow.Add(-time.Minute).Unix(), Item: 7, Task: "KEY-1",
		Payload: journal.JSON(map[string]any{"key": "runner-take", "fingerprint": "f"})})
	if err != nil {
		t.Fatal(err)
	}

	putError(t, db, "runner-tick", time.Minute)

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"runner-tick", "runner-take"}; !slices.Equal(takeKeys(got), want) {
		t.Fatalf("keys %v, want %v", takeKeys(got), want)
	}

	type named struct {
		Seq, Item      int64
		ItemKind, Task string
	}

	have := func(tk *ErrorTake) named { return named{tk.Take.Seq, tk.Item, tk.ItemKind, tk.Task} }

	if got[1].Take.Seq != seq || have(&got[1]) != (named{seq, 7, "part", "KEY-1"}) {
		t.Errorf("runner-take %+v, want item 7, kind part, task KEY-1", got[1])
	}

	if tk := got[0]; have(&tk) != (named{tk.Take.Seq, 0, "", ""}) {
		t.Errorf("runner-tick %+v, want no item", tk)
	}
}

func TestLinkMechanicCarriesItem(t *testing.T) {
	t.Parallel()

	takes := []ErrorTake{
		{Key: "matched", Item: 7, ItemKind: "part", Task: "KEY-1", Take: web.MechanicTake{Seq: 1}},
		{Key: "loose", Item: 9, ItemKind: "issue", Take: web.MechanicTake{Seq: 2}},
	}
	d := &web.Dashboard{Causes: []web.Cause{{Kind: causeJob, What: "w", Journal: "matched"}}}

	LinkMechanic(testMan, d, takes, nil)

	if c := d.Causes[0]; c.Item != 7 || c.ItemKind != "part" || c.Task != "KEY-1" {
		t.Errorf("matched cause item %d %q task %q, want 7 part KEY-1", c.Item, c.ItemKind, c.Task)
	}

	if len(d.Errors) != 1 || d.Errors[0].Item != 9 || d.Errors[0].ItemKind != "issue" {
		t.Errorf("error rows %+v, want one of item 9 of kind issue", d.Errors)
	}
}

func TestErrorTakesOverdue(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	put := func(key string, age time.Duration, overdue bool) {
		t.Helper()

		payload := map[string]any{"key": key, "fingerprint": fmt.Sprintf("%s-%d", key, age)}
		if overdue {
			payload["overdue"] = true
		}

		if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: EventError, Actor: "patrol", Text: key,
			At: mechanicNow.Add(-age).Unix(), Payload: journal.JSON(payload)}); err != nil {
			t.Fatal(err)
		}
	}

	put("stuck", 20*time.Second, true)
	put("plain", 20*time.Second, false)
	put("flipped", 40*time.Second, true)
	put("flipped", 10*time.Second, false)

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	flags := map[string]bool{}
	for i := range got {
		flags[got[i].Key] = got[i].Overdue
	}

	if want := map[string]bool{"stuck": true, "plain": false, "flipped": false}; !reflect.DeepEqual(flags, want) {
		t.Errorf("overdue flags %v, want %v", flags, want)
	}
}

func TestErrorTakesJoinDeliveryAndRun(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	seedTakes(t, db)

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	shapes := make([]string, 0, len(got))

	for i := range got {
		x := &got[i].Take
		shapes = append(shapes, fmt.Sprintf("%s: %q run %t ended %t %q %q %v", got[i].Key, x.Delivery, x.Run != 0, x.Ended != 0,
			x.Result, x.Note, x.Outcome.Issues))
	}

	want := []string{
		`k4: "delivered" run true ended false "" "" []`,
		`k3: "" run false ended false "" "" []`,
		`k2: "queued" run false ended false "" "" []`,
		`k1: "read" run true ended true "findings" "a note" [5]`,
	}
	if !reflect.DeepEqual(shapes, want) {
		t.Errorf("takes\n%s\nwant\n%s", strings.Join(shapes, "\n"), strings.Join(want, "\n"))
	}
}

func TestErrorTakesNoteFallsBackToReport(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	seq := putError(t, db, "k", time.Second)
	putMessage(t, db, seq, "read", putRun(t, db, area.ResClean, `{"report":"nothing to do"}`, "{}"))

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil || len(got) != 1 || got[0].Take.Note != "nothing to do" {
		t.Fatalf("takes %+v, err %v", got, err)
	}
}

func TestErrorTakesTwoVerdictsOneRun(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	run := putRun(t, db, area.ResClean, `{}`, "{}")
	ids := map[string]int64{}

	for _, key := range []string{"k1", "k2"} {
		seq := putError(t, db, key, time.Second)

		id, err := bus.Insert(t.Context(), db, &bus.Row{CauseEvent: seq, At: mechanicNow.Unix() - 30, Channel: "run",
			Recipient: "mechanic", Sender: "patrol", Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer, Transport: "read", TakenByRun: run})
		if err != nil {
			t.Fatal(err)
		}

		ids[key] = id
	}

	output := fmt.Sprintf(`{"report":"one line","replies":{"%d":{"verdict":"answered","text":"verdict one"},"%d":{"verdict":"answered","text":"verdict two"}}}`,
		ids["k1"], ids["k2"])
	if _, err := db.ExecContext(t.Context(), `UPDATE area_run SET output = ? WHERE id = ?`, output, run); err != nil {
		t.Fatal(err)
	}

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	notes := map[string]string{}
	for i := range got {
		notes[got[i].Key] = got[i].Take.Note
	}

	if notes["k1"] != "verdict one" || notes["k2"] != "verdict two" {
		t.Errorf("notes %v; want each error's own verdict text", notes)
	}
}

func TestScanTakeBrokenByMessage(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	run := putRun(t, db, area.ResFindings, `{"report":"r"}`, `{"issues":[5]}`)

	marked, other := putError(t, db, "marked", 20*time.Second), putError(t, db, "other", 10*time.Second)

	ids := make([]int64, 0, 2)

	for _, seq := range []int64{marked, other} {
		id, err := bus.Insert(t.Context(), db, &bus.Row{CauseEvent: seq, At: mechanicNow.Unix() - 30, Channel: "run",
			Recipient: "mechanic", Sender: "patrol", Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAck, Transport: "read", TakenByRun: run})
		if err != nil {
			t.Fatal(err)
		}

		ids = append(ids, id)
	}

	if _, err := db.ExecContext(t.Context(), `UPDATE area_run SET output = ? WHERE id = ?`,
		fmt.Sprintf(`{"report":"r","broken":[%d]}`, ids[0]), run); err != nil {
		t.Fatal(err)
	}

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	broken := map[string]bool{}
	for i := range got {
		broken[got[i].Key] = got[i].Take.Broken
	}

	if want := map[string]bool{"marked": true, "other": false}; !reflect.DeepEqual(broken, want) {
		t.Errorf("broken %v, want %v", broken, want)
	}
}

func TestErrorTakesDecodesRunOnce(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	run := putRun(t, db, area.ResFindings, `{"report":"r"}`, `{"issues":[5]}`)
	keys := []string{"a", "b", "c"}
	ids := make([]int64, len(keys))

	for i, key := range keys {
		id, err := bus.Insert(t.Context(), db, &bus.Row{CauseEvent: putError(t, db, key, time.Duration(30-i)*time.Second),
			At: mechanicNow.Unix() - 30, Channel: "run", Recipient: "mechanic", Sender: "patrol", Blocks: bus.TextBlocks("b"),
			Expects: bus.ExpectsAck, Transport: "read", TakenByRun: run})
		if err != nil {
			t.Fatal(err)
		}

		ids[i] = id
	}

	const answer = "overall"

	output := fmt.Sprintf(`{"report":"r","answer":%q,"replies":{"%d":{"verdict":"answered","text":"for a"},`+
		`"%d":{"verdict":"refused","text":"for b"}},"broken":[%d]}`, answer, ids[0], ids[1], ids[1])
	if _, err := db.ExecContext(t.Context(), `UPDATE area_run SET output = ? WHERE id = ?`, output, run); err != nil {
		t.Fatal(err)
	}

	putError(t, db, "lonely", time.Second)

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	type shape struct {
		note   string
		broken bool
		issues []int64
	}

	have := map[string]shape{}

	for i := range got {
		x := &got[i].Take
		have[got[i].Key] = shape{x.Note, x.Broken, x.Outcome.Issues}
	}

	want := map[string]shape{
		"a":      {"for a", false, []int64{5}},
		"b":      {"for b", true, []int64{5}},
		"c":      {answer, false, []int64{5}},
		"lonely": {"", false, nil},
	}

	if !reflect.DeepEqual(have, want) {
		t.Errorf("takes %+v, want %+v", have, want)
	}

	if _, err = db.ExecContext(t.Context(), `UPDATE area_run SET output = '{"report":5}' WHERE id = ?`, run); err != nil {
		t.Fatal(err)
	}

	if _, err = ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("run %d output", run)) {
		t.Errorf("bad output error %v, want run %d output", err, run)
	}
}

func TestErrorTakesStampMoves(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	stamp := func(now time.Time) string {
		t.Helper()

		s, err := ErrorTakesStamp(t.Context(), db, now, DefaultLimits().SeenFor)
		if err != nil {
			t.Fatal(err)
		}

		return s
	}

	putError(t, db, "k", time.Minute)

	base := stamp(mechanicNow)
	if again := stamp(mechanicNow); again != base {
		t.Errorf("repeated stamp %q, want %q", again, base)
	}

	other, err := journal.Record(t.Context(), db, &journal.Event{Kind: "other.kind", Actor: "patrol", At: mechanicNow.Unix()})
	if err != nil || other == 0 || stamp(mechanicNow) != base {
		t.Errorf("an unrelated event moved the stamp to %q, want %q (%v)", stamp(mechanicNow), base, err)
	}

	putError(t, db, "k2", 30*time.Second)

	withError := stamp(mechanicNow)
	if withError == base {
		t.Errorf("a new patrol.error left the stamp at %q", base)
	}

	if _, err = journal.Record(t.Context(), db, &journal.Event{Kind: EventGarageSeen, Actor: "user", At: mechanicNow.Unix(),
		Payload: journal.JSON(map[string]any{"seq": 1})}); err != nil {
		t.Fatal(err)
	}

	withSeen := stamp(mechanicNow)
	if withSeen == withError {
		t.Errorf("a new garage.seen left the stamp at %q", withError)
	}

	if left := stamp(mechanicNow.Add(DefaultLimits().SeenFor - 45*time.Second)); left == withSeen {
		t.Errorf("an event leaving the window left the stamp at %q", left)
	}
}

func TestRunErrorsKeysOfItsMessages(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	run := putRun(t, db, "", "{}", "{}")

	for _, key := range []string{"k1", "k2", "k1"} {
		putMessage(t, db, putError(t, db, key, time.Second), "delivered", run)
	}

	putMessage(t, db, 0, "delivered", run)

	got, err := RunErrors(t.Context(), db, run)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"k1", "k2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("errors %v, want %v", got, want)
	}
}

func linkTakes() []ErrorTake {
	take := func(seq, ended int64, issues ...int64) web.MechanicTake {
		t := web.MechanicTake{Seq: seq, Delivery: "read", Run: seq, Ended: ended, Outcome: area.Outcome{Issues: issues}}
		if ended > 0 {
			t.Result = area.ResClean
		}

		return t
	}

	return []ErrorTake{
		{Key: "a", Take: take(1, 9, 5)},
		{Key: "b", Take: take(2, 9)},
		{Key: "c", Take: take(3, 0)},
		{Key: "d", Take: take(4, 9)},
		{Key: "g", Take: take(5, 9), Seen: true},
		{Key: "x", Text: "x broke\nmore", Take: web.MechanicTake{Seq: 6, At: 77, Delivery: "queued"}},
		{Key: "y", Take: take(7, 9), Seen: true},
	}
}

func linkCauses() []web.Cause {
	fix := web.CauseFix{Kind: fixCheck, Name: "n"}

	return []web.Cause{
		{Kind: causeJob, What: "a", Journal: "a", Fix: fix},
		{Kind: causeJob, What: "b", Journal: "b", Fix: fix},
		{Kind: causeJob, What: "c", Journal: "c"},
		{Kind: causeJob, What: "d", Journal: "d"},
		{Kind: causeJob, What: "e", Journal: "e"},
		{Kind: causeDisk, What: "f", Journal: "disk:f", Fix: web.CauseFix{Kind: fixPanel, Name: "disk"}},
		{Kind: causeJob, What: "g", Journal: "g"},
		{Kind: causeAction, What: "h", Journal: "action:h"},
	}
}

func TestLinkMechanicGroupsCauses(t *testing.T) {
	t.Parallel()

	d := &web.Dashboard{Causes: linkCauses()}
	run := &web.MechanicRun{ID: 3}

	LinkMechanic(testMan, d, linkTakes(), run)

	groups := map[string]string{}
	for i := range d.Causes {
		groups[d.Causes[i].What] = d.Causes[i].Group
	}

	// g is dropped: its newest take is seen.
	want := map[string]string{"a": groupIssue, "b": groupFine, "c": groupPending, "d": groupFine, "e": groupPending, "f": groupPending,
		"h": groupPending}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("groups %v, want %v", groups, want)
	}

	if c := d.Causes[0]; c.Mechanic == nil || c.Mechanic.Seq != 1 {
		t.Errorf("cause a %+v, want its take", c)
	}

	if c := d.Causes[4]; c.Mechanic != nil {
		t.Errorf("cause e %+v, want no take", c)
	}

	if d.MechanicRun != run {
		t.Errorf("run %+v", d.MechanicRun)
	}
}

func TestLinkMechanicRowsOfUnmatchedTakes(t *testing.T) {
	t.Parallel()

	d := &web.Dashboard{Causes: linkCauses()}
	takes := linkTakes()

	LinkMechanic(testMan, d, takes, nil)

	take := web.MechanicTake{Seq: 6, At: 77, Delivery: "queued"}
	want := []web.Cause{{Kind: causeError, Feature: "errors", What: "x", Why: "x broke", Since: 77, Fix: web.CauseFix{Kind: fixNone}, Journal: "x",
		Group: groupPending, Mechanic: &take, Verdict: &web.Verdict{Kind: VerdictDiagnosing}}}

	if !reflect.DeepEqual(d.Errors, want) {
		t.Fatalf("errors %+v, want %+v", d.Errors, want)
	}

	LinkMechanic(testMan, d, takes, nil)

	if len(d.Causes) != 7 || len(d.Errors) != 1 {
		t.Errorf("a second link gave %d causes and %d errors, want 7 and 1", len(d.Causes), len(d.Errors))
	}
}

func TestLinkMechanicJoinsActionTake(t *testing.T) {
	t.Parallel()

	b := &Board{man: testMan, Actions: map[string]Action{"mr": {Cmd: "merge", State: ActionFailed, Error: "conflict"}}}
	d := &web.Dashboard{Causes: causesOf(b, jobRows(b))}
	take := web.MechanicTake{Seq: 1, Delivery: "read", Run: 1, Ended: 9}

	LinkMechanic(testMan, d, []ErrorTake{{Key: "action:mr", Take: take}}, nil)

	if len(d.Causes) != 1 || d.Causes[0].Mechanic == nil || d.Causes[0].Mechanic.Seq != 1 || len(d.Errors) != 0 {
		t.Errorf("causes %+v errors %+v, want the take on the action cause and no error row", d.Causes, d.Errors)
	}
}

func TestLinkMechanicWithoutTakesGroupsByVerdict(t *testing.T) {
	t.Parallel()

	check := web.Cause{Kind: causeCheck, Why: "down", Fix: web.CauseFix{Kind: fixCheck, Name: "n"}}
	check.Verdict = checkVerdict(&check, "")

	d := &web.Dashboard{Causes: []web.Cause{check, {Kind: causeJob, Journal: "job:x"}}}

	LinkMechanic(testMan, d, nil, nil)

	got := []string{d.Causes[0].Group, d.Causes[1].Group}
	if want := []string{groupFix, groupPending}; !slices.Equal(got, want) || d.Errors != nil || d.MechanicRun != nil {
		t.Errorf("groups %v, want %v", got, want)
	}
}

func TestLinkMechanicVerdicts(t *testing.T) {
	t.Parallel()

	ended := func(result string, out area.Outcome, note string) ErrorTake {
		return ErrorTake{Fine: 2, Take: web.MechanicTake{Seq: 1, Run: 4, Ended: 9, Result: result, Note: note, Outcome: out}}
	}

	broken := ended(area.ResFindings, area.Outcome{Issues: []int64{6}}, "")
	broken.Take.Broken = true

	takes := map[string]ErrorTake{
		"open":   {Take: web.MechanicTake{Seq: 2, Run: 4}},
		"failed": ended("timeout", area.Outcome{}, ""),
		"errors": ended(area.ResClean, area.Outcome{Errors: []string{"x"}}, ""),
		"bug":    ended(area.ResFindings, area.Outcome{Issues: []int64{7, 8}}, ""),
		"broken": broken,
		"user":   ended(area.ResAnswer, area.Outcome{Asks: []int64{3}}, ""),
		"fine":   ended(area.ResClean, area.Outcome{}, "transient"),
		"rule":   ended(area.ResClean, area.Outcome{Issues: []int64{9}}, ""),
	}

	list, causes := make([]ErrorTake, 0, len(takes)), make([]web.Cause, 0, len(takes))

	for key, t := range takes {
		t.Key = key
		list = append(list, t)
		causes = append(causes, web.Cause{Kind: causeJob, What: key, Journal: key})
	}

	rule := &web.Verdict{Kind: VerdictFine, Source: SourceRule, Text: "reruns by itself in 5m"}
	causes[slices.IndexFunc(causes, func(c web.Cause) bool { return c.What == "rule" })].Verdict = rule

	d := &web.Dashboard{Causes: causes, Moves: []web.Move{{ID: 3, Text: "restart docker"}}}

	LinkMechanic(testMan, d, list, nil)

	got := map[string]web.Verdict{}
	groups := map[string]string{}

	for i := range d.Causes {
		got[d.Causes[i].What], groups[d.Causes[i].What] = *d.Causes[i].Verdict, d.Causes[i].Group
	}

	want := map[string]web.Verdict{
		"open":   {Kind: VerdictDiagnosing},
		"failed": {Kind: VerdictDiagnosing, Text: "run #4 ended with timeout"},
		"errors": {Kind: VerdictDiagnosing, Text: "run #4 reported errors"},
		"bug":    {Kind: VerdictBug, Source: SourceMechanic, Issues: []int64{7, 8}},
		"broken": {Kind: VerdictBroken, Source: SourceMechanic, Issues: []int64{6}},
		"user":   {Kind: VerdictUser, Source: SourceMechanic, Ask: 3, Text: "restart docker"},
		"fine":   {Kind: VerdictFine, Source: SourceMechanic, Text: "transient", Repeats: 2},
		"rule":   *rule,
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("verdicts %+v\nwant %+v", got, want)
	}

	wantGroups := map[string]string{"open": groupPending, "failed": groupPending, "errors": groupPending, "bug": groupIssue,
		"broken": groupBroken, "user": groupFix, "fine": groupFine, "rule": groupFine}
	if !reflect.DeepEqual(groups, wantGroups) {
		t.Errorf("groups %v, want %v", groups, wantGroups)
	}
}

func TestGroupOfBroken(t *testing.T) {
	t.Parallel()

	for kind, want := range map[string]string{VerdictBroken: groupBroken, VerdictBug: groupIssue, VerdictDiagnosing: groupPending} {
		if got := groupOf(&web.Verdict{Kind: kind}); got != want {
			t.Errorf("%s: group %q, want %q", kind, got, want)
		}
	}
}

func TestLinkMechanicKeepsRuleVerdictOfBusCause(t *testing.T) {
	t.Parallel()

	rule := &web.Verdict{Kind: VerdictUser, Source: SourceRule, Text: "Retry queues it again, Cancel ends it"}
	d := &web.Dashboard{Causes: []web.Cause{{Kind: "delivery", What: "delivery 7 to keeper", Verdict: rule}}}

	LinkMechanic(testMan, d, nil, nil)

	if v := d.Causes[0].Verdict; v != rule || d.Causes[0].Group != groupFix {
		t.Errorf("verdict %+v group %q, want the user's by rule", v, d.Causes[0].Group)
	}
}

func TestErrorTakesFineCount(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	for i, why := range []string{"first", "second"} {
		seq := putError(t, db, "k", time.Duration(100-i*10)*time.Second)
		run := putRun(t, db, area.ResAnswer, "{}", "{}")
		putMessage(t, db, seq, "read", run)

		var msg int64
		if err := db.QueryRowContext(t.Context(), `SELECT id FROM delivery WHERE taken_by_run = ?`, run).Scan(&msg); err != nil {
			t.Fatal(err)
		}

		output := fmt.Sprintf(`{"replies":{"%d":{"verdict":"answered","text":%q}}}`, msg, why)
		if _, err := db.ExecContext(t.Context(), `UPDATE area_run SET output = ? WHERE id = ?`, output, run); err != nil {
			t.Fatal(err)
		}
	}

	putError(t, db, "other", 5*time.Second)

	got, err := ErrorTakes(t.Context(), db, "mechanic", mechanicNow, DefaultLimits().SeenFor)
	if err != nil {
		t.Fatal(err)
	}

	byKey := map[string]ErrorTake{}
	for i := range got {
		byKey[got[i].Key] = got[i]
	}

	if k := byKey["k"]; k.Fine != 2 || k.Take.Note != "second" {
		t.Errorf("k fine %d note %q, want 2 and the delivery's block", k.Fine, k.Take.Note)
	}

	if o := byKey["other"]; o.Fine != 0 {
		t.Errorf("other fine %d, want 0", o.Fine)
	}
}

func TestErrorTextNewestUnderKey(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	putError(t, db, "k", 30*time.Second)
	putError(t, db, "k", 10*time.Second)
	putError(t, db, "other", time.Second)

	got, err := ErrorText(t.Context(), db, "k")
	if err != nil || got != "k failed\nsecond line" {
		t.Errorf("text %q, err %v", got, err)
	}

	if _, err = ErrorText(t.Context(), db, "none"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown key: %v, want not found", err)
	}
}

func TestGarageCountsMatchesPanelKinds(t *testing.T) {
	t.Parallel()

	check := web.Cause{Kind: causeCheck, Why: "down", Fix: web.CauseFix{Kind: fixCheck, Name: "n"}}
	check.Verdict = checkVerdict(&check, "")

	brokenCause := web.Cause{Kind: causeJob, What: "z", Journal: "z"}
	brokenTake := ErrorTake{Key: "z", Take: web.MechanicTake{Seq: 8, Run: 8, Ended: 9, Result: area.ResFindings, Broken: true,
		Outcome: area.Outcome{Issues: []int64{4}}}}

	d := &web.Dashboard{Causes: append(linkCauses(), check, brokenCause)}

	LinkMechanic(testMan, d, append(linkTakes(), brokenTake), &web.MechanicRun{ID: 3, Errors: []string{"x"}})

	want := []SideGarage{{"broken", 1}, {"running", 2}, {"new", 3}, {"issue", 1}, {"fix", 1}, {"fine", 2}}
	if got := GarageCounts(d); !reflect.DeepEqual(got, want) {
		t.Errorf("counts %v, want %v: broken z, running c and x, new e f h, issue a, fix the check, fine b d; seen g and y not counted",
			got, want)
	}

	if got := GarageCounts(&web.Dashboard{}); got != nil {
		t.Errorf("empty counts %v, want none", got)
	}
}

func TestLinkMechanicErrorFeature(t *testing.T) {
	t.Parallel()

	d := &web.Dashboard{
		Jobs:      []web.Job{{Name: "sessions", Feature: "sessions"}},
		OtherJobs: []web.Job{{Name: "web", Feature: "errors", NoRefresh: true}, {Name: "keeper/check-app", Feature: "store"}},
	}
	takes := []ErrorTake{{Key: "job:sessions"}, {Key: "job:keeper/check-app"}, {Key: "job:web"}, {Key: "check:work-net"},
		{Key: "job:gone"}, {Key: "command:x"}}

	LinkMechanic(testMan, d, takes, nil)

	got := map[string][2]string{}
	for i := range d.Errors {
		got[d.Errors[i].Journal] = [2]string{d.Errors[i].Feature, d.Errors[i].Fix.Kind + ":" + d.Errors[i].Fix.Name}
	}

	want := map[string][2]string{
		"job:sessions":         {"sessions", "refresh:sessions"},
		"job:keeper/check-app": {"store", "refresh:keeper/check-app"},
		"job:web":              {"errors", "none:"},
		"check:work-net":       {"work-net", "none:"},
		"job:gone":             {"errors", "none:"},
		"command:x":            {"errors", "none:"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("error rows %v, want %v", got, want)
	}
}
