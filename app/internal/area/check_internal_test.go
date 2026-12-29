package area

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/tracker"
)

const checkStart = int64(1_800_000_000)

func checkOK(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// clocked is Runs on the database of areaRuns with a clock the test sets.
func clocked(t *testing.T) (runs *Runs, now *int64) {
	t.Helper()

	at := checkStart
	runs = areaRuns(t)
	runs.Now = func() time.Time { return time.Unix(at, 0) }

	return runs, &at
}

func landCheck(delay string) *tracker.StepAsk {
	return &tracker.StepAsk{Text: "look at the log", Command: "grep x log", Dir: "/w", Bind: tracker.BindAfterLand, Delay: delay}
}

func mustCheck(t *testing.T, r *Runs, item int64, a *tracker.StepAsk) int64 {
	t.Helper()

	id, err := r.AddItemCheck(t.Context(), item, 0, tracker.RoleSteward, a)
	checkOK(t, err)

	return id
}

// wantNoUserAsk checks that no ask and no row waits for the user.
func wantNoUserAsk(t *testing.T, r *Runs) {
	t.Helper()

	asks, err := r.OpenAsks(t.Context())
	checkOK(t, err)

	rows, err := bus.ToUser(t.Context(), r.DB)
	checkOK(t, err)

	if len(asks)+len(rows) != 0 {
		t.Errorf("asks %+v and rows %+v wait for the user, want none", asks, rows)
	}
}

func TestHandRefused(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	r.Refused = func(_, command string) string {
		if strings.HasPrefix(command, "scripts/") {
			return command
		}

		return ""
	}
	add := func(item int64, command, dir, delay string) int64 {
		itemAt(t, r, item, tracker.StateLanded)

		a := landCheck(delay)
		a.Command, a.Dir = command, dir
		id := mustCheck(t, r, item, a)
		checkOK(t, r.ArmLanded(t.Context(), item))

		return id
	}

	due := add(5, "scripts/patrol security", "/w", "")
	later := add(6, "scripts/patrol security", "/w", "24h")
	granted := add(7, "grep x log", "/w", "")
	gone := add(8, "scripts/patrol security", "/gone", "")

	*now++

	r.CheckCommand = func(_, dir string) (string, error) {
		if dir == "/gone" {
			return dir, errors.New("no such dir")
		}

		return dir, nil
	}

	checkOK(t, r.HandRefused(t.Context(), tracker.RoleSteward))

	asks, err := r.OpenAsks(t.Context())
	checkOK(t, err)

	if len(asks) != 1 || asks[0].Command != "scripts/patrol security" || asks[0].Dir != "/w" {
		t.Fatalf("asks %+v, want the due check's command and dir", asks)
	}

	for id, open := range map[int64]bool{due: false, later: true, granted: true, gone: true} {
		if _, err = r.CheckByID(t.Context(), id); (err == nil) != open {
			t.Errorf("check %d: %v, want open %v", id, err, open)
		}
	}
}

func TestAddItemCheckMakesNoUserAsk(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	id := mustCheck(t, r, 5, landCheck("24h"))

	wantNoUserAsk(t, r)

	own, err := r.OpenAsksOfItem(t.Context(), 5)
	checkOK(t, err)

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	want := StoredCheck{ID: id, Item: 5, At: checkStart, Agent: tracker.RoleSteward, Text: "look at the log", Command: "grep x log",
		Dir: "/w", Bind: tracker.BindAfterLand, Delay: "24h"}
	if len(own) != 0 || !slices.Equal(checks, []StoredCheck{want}) {
		t.Errorf("asks of the issue %+v, checks %+v, want the check %+v only", own, checks, want)
	}
}

func TestAddItemCheckRefusesBadDelayAndDuplicate(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	r.Published = refusals
	itemAt(t, r, 5, tracker.StateGroomed)

	mustCheck(t, r, 5, landCheck("1h"))

	for name, c := range map[string]struct {
		agent string
		a     *tracker.StepAsk
		dup   bool
	}{
		"a delay that is no duration": {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand, Delay: "soon"}, false},
		"a negative delay":            {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand, Delay: "-1h"}, false},
		"the same command":            {tracker.RoleSteward, &tracker.StepAsk{Text: "other", Command: "grep x log", Bind: tracker.BindAfterReload}, true},
		"a bind of no step":           {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: "before:nope"}, false},
		"an agent with no area role":  {tracker.RoleCoder, &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand}, false},
		"no text":                     {tracker.RoleSteward, &tracker.StepAsk{Bind: tracker.BindAfterLand}, false},
		"on a before bind":            {tracker.RoleSteward, onCheck("before:code", "remote.refused", "", ""), false},
	} {
		_, err := r.AddItemCheck(t.Context(), 5, 0, c.agent, c.a)
		if err == nil || errors.Is(err, ErrDuplicateAsk) != c.dup {
			t.Errorf("%s: err %v, want a refusal (duplicate %v)", name, err, c.dup)
		}
	}

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	if len(checks) != 1 {
		t.Errorf("checks %+v, want the first only", checks)
	}
}

func TestCheckStepAsk(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	r.CheckCommand = func(command, dir string) (string, error) {
		if command == "bad" {
			return dir, errBadCommand
		}

		return dir, nil
	}

	for name, c := range map[string]struct {
		agent string
		a     *tracker.StepAsk
		ok    bool
	}{
		"an empty text":               {tracker.RoleSteward, &tracker.StepAsk{Bind: tracker.BindAfterLand}, false},
		"an empty ask text":           {tracker.RoleSteward, &tracker.StepAsk{Bind: "before:code"}, false},
		"a bad bind":                  {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: "sometime"}, false},
		"a bad delay":                 {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand, Delay: "soon"}, false},
		"a negative count":            {tracker.RoleSteward, countCheck(-1, "", ""), false},
		"an agent with no area role":  {tracker.RoleCoder, &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand}, false},
		"a refused command":           {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Command: "bad", Bind: "before:code"}, false},
		"a refused check command":     {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Command: "bad", Bind: tracker.BindAfterLand}, false},
		"a valid ask":                 {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Command: "ok", Bind: "before:code"}, true},
		"a valid check":               {tracker.RoleSteward, landCheck("1h"), true},
		"a look with nothing":         {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: "before:code", Look: true}, false},
		"a look with a url":           {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: "before:code", Look: true, URL: "http://localhost:5173/a"}, true},
		"a look with shots":           {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: "before:code", Look: true, Shots: []string{"a.png"}}, true},
		"a look with a non-http url":  {tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: "before:code", Look: true, URL: "file:///a"}, false},
		"a command in an ask's text":  {tracker.RoleSteward, &tracker.StepAsk{Text: captureAsk, Bind: "before:code"}, false},
		"a command in a check's text": {tracker.RoleSteward, &tracker.StepAsk{Text: captureAsk, Bind: tracker.BindAfterLand}, true},
		"backticked paths in an ask":  {tracker.RoleSteward, &tracker.StepAsk{Text: "Проверь `app/internal/area/ask.go` и `dir`", Bind: "before:code"}, true},
		"named commands in an ask": {tracker.RoleSteward, &tracker.StepAsk{
			Text: "Посмотри `git diff`, потом шаг вызовет `scripts/patrol propose`", Bind: "before:code",
		}, true},
		"flag spans in an ask": {tracker.RoleSteward, &tracker.StepAsk{
			Text: "Шаг смотрел `git -C /repo log` и гонял `go test ./...`", Bind: "before:code",
		}, true},
	} {
		if err := r.CheckStepAsk(t.Context(), 0, c.agent, c.a, false); (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok %v", name, err, c.ok)
		}
	}

	err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, &tracker.StepAsk{Text: captureAsk, Bind: "before:code"}, false)
	if !errors.Is(err, contract.ErrCommandText) || !strings.Contains(err.Error(), "`command`") || !strings.Contains(err.Error(), "`dir`") {
		t.Errorf("a command in an ask's text: %v, want the refusal naming the command and dir fields", err)
	}

	err = r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, &tracker.StepAsk{Text: captureAsk, Command: "bad", Bind: "before:code"}, false)
	if !errors.Is(err, errBadCommand) || errors.Is(err, contract.ErrCommandText) {
		t.Errorf("a refused command and a command in text: %v, want only the command refusal", err)
	}

	for bind, ok := range map[string]bool{
		"before:review": false, "before:design": false, "before:mockup": false, "before:code": true, tracker.BindAfterLand: true,
	} {
		a := &tracker.StepAsk{Text: "look at the page", Bind: bind}
		if err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, a, true); (err == nil) != ok {
			t.Errorf("design step, %s: err %v, want ok %v", bind, err, ok)
		}

		if err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, a, false); err != nil {
			t.Errorf("no design step, %s: %v", bind, err)
		}
	}

	var n int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery`).Scan(&n))

	if n != 0 {
		t.Errorf("%d deliveries, want none written", n)
	}
}

func TestAddItemCheckRefusedCommand(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	r.CheckCommand = func(command, dir string) (string, error) {
		if command == "grep x log" && dir == "/w" {
			return dir, errBadCommand
		}

		return dir, nil
	}

	var before int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery`).Scan(&before))

	if _, err := r.AddItemCheck(t.Context(), 5, 0, tracker.RoleSteward, landCheck("")); !errors.Is(err, errBadCommand) || !errors.Is(err, ErrAreas) {
		t.Errorf("err %v, want the refusal wrapped in ErrAreas", err)
	}

	var after int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery`).Scan(&after))

	if after != before {
		t.Errorf("%d deliveries, want %d: a refused check writes none", after, before)
	}

	mustCheck(t, r, 5, &tracker.StepAsk{Text: "no command", Bind: tracker.BindAfterLand})
}

func TestAddItemCheckRefusesSameBindWithoutCommand(t *testing.T) {
	t.Parallel()

	withCmd := &tracker.StepAsk{Text: "slow board builds", Command: "grep -n slow log", Bind: tracker.BindAfterReload}
	noCmd := &tracker.StepAsk{Text: "the board builds slowly", Bind: tracker.BindAfterReload}

	for name, c := range map[string][2]*tracker.StepAsk{
		"command first": {withCmd, noCmd},
		"command last":  {noCmd, withCmd},
	} {
		r, _ := clocked(t)
		itemAt(t, r, 5, tracker.StateGroomed)

		mustCheck(t, r, 5, c[0])

		if _, err := r.AddItemCheck(t.Context(), 5, 0, tracker.RoleSteward, c[1]); !errors.Is(err, ErrDuplicateAsk) {
			t.Errorf("%s: err %v, want ErrDuplicateAsk", name, err)
		}

		checks, err := r.OpenChecksOfItem(t.Context(), 5)
		checkOK(t, err)

		if len(checks) != 1 {
			t.Errorf("%s: checks %+v, want the first only", name, checks)
		}
	}
}

func TestAddItemCheckKeepsBeforeAndAfterApart(t *testing.T) {
	t.Parallel()

	before := &tracker.StepAsk{Text: "reproduce", Command: "grep x log", Bind: "before:code"}
	after := &tracker.StepAsk{Text: "verify", Command: "grep x log", Bind: tracker.BindAfterLand}

	for name, c := range map[string][2]*tracker.StepAsk{"before first": {before, after}, "after first": {after, before}} {
		r, _ := clocked(t)
		itemAt(t, r, 5, tracker.StateGroomed)

		mustCheck(t, r, 5, c[0])
		mustCheck(t, r, 5, c[1])

		checks, err := r.OpenChecksOfItem(t.Context(), 5)
		checkOK(t, err)

		if len(checks) != 2 || checks[0].Bind != c[0].Bind || checks[1].Bind != c[1].Bind {
			t.Errorf("%s: checks %+v, want one per bind", name, checks)
		}
	}
}

func TestAddItemCheckAllowsOtherBindOrCommand(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	mustCheck(t, r, 5, &tracker.StepAsk{Text: "slow board builds", Command: "grep -n slow log", Bind: tracker.BindAfterReload})
	mustCheck(t, r, 5, &tracker.StepAsk{Text: "look at the page", Bind: tracker.BindAfterLand})
	mustCheck(t, r, 5, &tracker.StepAsk{Text: "count errors", Command: "grep -c err log", Bind: tracker.BindAfterReload})
	mustCheck(t, r, 5, &tracker.StepAsk{Text: "on a refusal", Command: "grep -c err log", Bind: tracker.BindAfterReload,
		On: &tracker.EventBind{Kind: "remote.refused"}})

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	if len(checks) != 4 {
		t.Errorf("checks %+v, want all four", checks)
	}
}

func refusals(kind string) ([]string, bool) { return []string{"reason"}, kind == "remote.refused" }

func onCheck(bind, kind, key, delay string) *tracker.StepAsk {
	on := &tracker.EventBind{Kind: kind}
	if key != "" {
		on.Match = map[string][]string{key: {"origin"}}
	}

	return &tracker.StepAsk{Text: "read the refusal", Bind: bind, Delay: delay, On: on}
}

// armedOnEvent is a runner with one armed after:land check of #5 waiting for a refusal with reason origin.
func armedOnEvent(t *testing.T, delay string) (r *Runs, now *int64) {
	t.Helper()

	r, now = clocked(t)
	r.Published = refusals
	itemAt(t, r, 5, tracker.StateLanded)
	mustCheck(t, r, 5, onCheck(tracker.BindAfterLand, "remote.refused", "reason", delay))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	return r, now
}

// refuse journals a refusal with reason, delivers it and returns the check's due time.
func refuse(t *testing.T, r *Runs, reason string) int64 {
	t.Helper()

	_, err := r.DB.ExecContext(t.Context(), `INSERT INTO event (at, kind, actor, payload)
		VALUES (?, 'remote.refused', '', json_object('reason', ?))`,
		r.Now().Unix(), reason)
	checkOK(t, err)
	checkOK(t, r.Bus().Deliver(t.Context()))

	return openChecks(t, r)[0].Due
}

func TestCheckOnEventFiresOnFirstMatch(t *testing.T) {
	t.Parallel()

	r, now := armedOnEvent(t, "")
	checkOK(t, r.ArmLanded(t.Context(), 5))

	var subs int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM subscription WHERE text = ?`, handlerCheckEvent).Scan(&subs))

	if due := openChecks(t, r)[0].Due; subs != 1 || due != 0 {
		t.Fatalf("armed twice: %d subscriptions, due %d, want 1 and 0", subs, due)
	}

	if due := refuse(t, r, "token"); due != 0 {
		t.Errorf("due %d after another reason, want 0", due)
	}

	if due := refuse(t, r, "origin"); due != *now {
		t.Errorf("due %d after the event, want %d", due, *now)
	}
}

func TestCheckOnEventKeepsFallbackDelay(t *testing.T) {
	t.Parallel()

	r, now := armedOnEvent(t, "1h")

	if due := openChecks(t, r)[0].Due; due != *now+3600 {
		t.Fatalf("due %d once armed, want %d", due, *now+3600)
	}

	*now += 60
	if due := refuse(t, r, "origin"); due != *now {
		t.Errorf("due %d after an early event, want %d", due, *now)
	}

	r, now = armedOnEvent(t, "1h")
	due := *now + 3600

	*now = due + 60
	if got := refuse(t, r, "origin"); got != due {
		t.Errorf("due %d after an event past it, want %d", got, due)
	}
}

func TestCheckOnUnpublishedEvent(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct{ kind, key, delay, want string }{
		"an unpublished kind":  {"remote.added", "", "", unpublishedDelay},
		"an unknown match key": {"remote.refused", "added", "", unpublishedDelay},
		"a set delay":          {"remote.added", "", "1h", "1h"},
		"a published kind":     {"remote.refused", "reason", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, now := clocked(t)
			r.Published = refusals
			itemAt(t, r, 5, tracker.StateLanded)

			a := onCheck(tracker.BindAfterLand, c.kind, c.key, c.delay)
			checkOK(t, r.CheckStepAsk(t.Context(), 5, tracker.RoleSteward, a, false))
			mustCheck(t, r, 5, a)
			checkOK(t, r.ArmLanded(t.Context(), 5))

			delay, err := parseDelay(c.want)
			checkOK(t, err)

			fallback := int64(0)
			if c.want != "" {
				fallback = *now + int64(delay/time.Second)
			}

			if got := openChecks(t, r)[0]; got.Delay != c.want || got.Due != fallback {
				t.Fatalf("armed: delay %q due %d, want %q and %d", got.Delay, got.Due, c.want, fallback)
			}

			key := c.key
			if key == "" {
				key = "reason"
			}

			*now += 60
			_, err = r.DB.ExecContext(t.Context(), `INSERT INTO event (at, kind, actor, payload)
				VALUES (?, ?, '', json_object(?, 'origin'))`, *now, c.kind, key)
			checkOK(t, err)
			checkOK(t, r.Bus().Deliver(t.Context()))

			if due := openChecks(t, r)[0].Due; due != *now {
				t.Errorf("due %d after the event, want %d", due, *now)
			}
		})
	}
}

func countCheck(count int, delay, command string) *tracker.StepAsk {
	a := onCheck(tracker.BindAfterLand, "remote.refused", "", delay)
	a.Command, a.Dir, a.On.Count = command, "/w", count

	return a
}

func TestCheckOnCount(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	r.Published = refusals
	itemAt(t, r, 5, tracker.StateLanded)

	three := mustCheck(t, r, 5, countCheck(3, "1h", "grep a log"))
	two := mustCheck(t, r, 5, countCheck(2, "", "grep b log"))

	event := func() {
		t.Helper()

		_, err := r.DB.ExecContext(t.Context(), `INSERT INTO event (at, kind, actor, payload)
			VALUES (?, 'remote.refused', '', json_object('reason', 'origin'))`, r.Now().Unix())
		checkOK(t, err)
	}
	deliver := func() {
		t.Helper()

		checkOK(t, r.Bus().Deliver(t.Context()))
	}
	want := func(id int64, seen int, due int64) {
		t.Helper()

		c, err := r.CheckByID(t.Context(), id)
		checkOK(t, err)

		if c.Seen != seen || c.Due != due {
			t.Errorf("check %d: seen %d due %d, want %d and %d", id, c.Seen, c.Due, seen, due)
		}
	}
	subs := func(open int) {
		t.Helper()

		var n int

		checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM subscription WHERE text = ? AND state = 'open'`,
			handlerCheckEvent).Scan(&n))

		if n != open {
			t.Errorf("%d open subscriptions, want %d", n, open)
		}
	}

	event() // before the arm
	checkOK(t, r.ArmLanded(t.Context(), 5))

	fallback := *now + 3600

	deliver()
	want(three, 0, fallback)
	want(two, 0, 0)

	event()
	deliver()
	want(three, 1, fallback)
	want(two, 1, 0)

	// A restart: a new Runs on the same database, and an identical event.
	restarted := *r
	r = &restarted

	event()
	deliver()
	want(three, 2, fallback)
	want(two, 2, *now)
	subs(1)

	*now += 60

	event()
	deliver()
	want(three, 3, *now)
	want(two, 2, *now-60)
	subs(0)

	msgs := messagesAt(t, r, now, *now)
	if !slices.ContainsFunc(msgs, func(m Message) bool { return strings.Contains(m.Body, "3 of 3") }) {
		t.Errorf("messages %+v, want the count of the check", msgs)
	}

	itemAt(t, r, 6, tracker.StateLanded)

	closed := mustCheck(t, r, 6, countCheck(5, "", "grep c log"))
	checkOK(t, r.ArmLanded(t.Context(), 6))
	subs(1)

	_, _, err := r.CloseCheck(t.Context(), tracker.RoleSteward, 0, &CheckResult{ID: closed, Result: CheckPassed, Text: "seen"})
	checkOK(t, err)

	event()
	deliver()
	subs(0)
}

// openChecks are the open checks of #5, whose stored bodies must equal their texts.
func openChecks(t *testing.T, r *Runs) []StoredCheck {
	t.Helper()

	list, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	for k := range list {
		c := &list[k]

		var body string

		checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT body FROM delivery WHERE id = ?`, c.ID).Scan(&body))

		if !strings.HasPrefix(body, c.Text) {
			t.Errorf("check %d body %q, text %q", c.ID, body, c.Text)
		}
	}

	return list
}

func wantDup(t *testing.T, r *Runs, a *tracker.StepAsk) {
	t.Helper()

	if id, err := r.AddItemCheck(t.Context(), 5, 0, tracker.RoleSteward, a); id != 0 || !errors.Is(err, ErrDuplicateAsk) {
		t.Fatalf("%q: id %d, err %v, want ErrDuplicateAsk", a.Text, id, err)
	}
}

func TestAddItemCheckKeepsDuplicateText(t *testing.T) {
	t.Parallel()

	t.Run("added to the open check", testDuplicateTextAdded)
	t.Run("same command first", testDuplicateSameCommandFirst)
	t.Run("held by a run", testDuplicateOfHeldCheck)
	t.Run("approvals", testDuplicateOfApproval)
	t.Run("an empty dir as the root", testDuplicateEmptyDir)
}

func testDuplicateEmptyDir(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	r.CheckCommand = rootedCheck
	itemAt(t, r, 5, tracker.StateGroomed)
	mustCheck(t, r, 5, &tracker.StepAsk{Text: "bare", Bind: tracker.BindAfterLand})
	wantDup(t, r, &tracker.StepAsk{Text: "listed", Command: "ls", Bind: tracker.BindAfterLand})

	if got := openChecks(t, r); len(got) != 1 || !strings.Contains(got[0].Text, "Command: ls") ||
		!strings.HasSuffix(got[0].Text, "Directory: /root") {
		t.Errorf("checks %+v, want the root as the added command's directory", got)
	}
}

func testDuplicateTextAdded(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)
	mustCheck(t, r, 5, landCheck("1h"))

	noCmd := &tracker.StepAsk{Text: "the page loads", Bind: tracker.BindAfterLand}
	wantDup(t, r, noCmd)
	wantDup(t, r, &tracker.StepAsk{Text: "no errors", Command: "grep x log", Bind: tracker.BindAfterReload, Delay: "2h"})

	want := "look at the log\n\nAdded later (after:land); where it differs from the text above, this holds:\n\nthe page loads" +
		"\n\nAdded later (after:reload, delay 2h); where it differs from the text above, this holds:\n\nno errors"

	got := openChecks(t, r)
	if len(got) != 1 || got[0].Text != want || got[0].Command != "grep x log" || got[0].Dir != "/w" ||
		got[0].Bind != tracker.BindAfterLand || got[0].Delay != "1h" {
		t.Fatalf("checks %+v, want one with text %q", got, want)
	}

	wantDup(t, r, noCmd)
	wantDup(t, r, &tracker.StepAsk{Text: want, Bind: tracker.BindAfterLand})

	if got = openChecks(t, r); len(got) != 1 || got[0].Text != want {
		t.Fatalf("checks %+v after repeats, want no change", got)
	}

	wantDup(t, r, &tracker.StepAsk{Text: "the page", Bind: tracker.BindAfterLand})

	if got = openChecks(t, r); len(got) != 1 || !strings.HasSuffix(got[0].Text, "\n\nthe page") {
		t.Errorf("checks %+v, want a substring of an older text added", got)
	}

	mustCheck(t, r, 5, &tracker.StepAsk{Text: "bare", Bind: tracker.BindAfterReload})
	wantDup(t, r, &tracker.StepAsk{Text: "listed", Command: "ls", Dir: "/d", Bind: tracker.BindAfterReload, Delay: "3h"})

	want = "bare\n\nAdded later (after:reload, delay 3h); where it differs from the text above, this holds:\n\nlisted" +
		"\n\nCommand: ls\nDirectory: /d"

	if got = openChecks(t, r); len(got) != 2 || got[1].Text != want || got[1].Command != "" || got[1].Dir != "" || got[1].Delay != "" {
		t.Errorf("checks %+v, want a second one with text %q and no command or delay", got, want)
	}
}

func testDuplicateSameCommandFirst(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	bound := mustCheck(t, r, 5, &tracker.StepAsk{Text: "same bind", Command: "a", Bind: tracker.BindAfterReload})
	same := mustCheck(t, r, 5, &tracker.StepAsk{Text: "same command", Command: "b", Bind: tracker.BindAfterLand})
	wantDup(t, r, &tracker.StepAsk{Text: "more", Command: "b", Bind: tracker.BindAfterReload})

	got := openChecks(t, r)
	if len(got) != 2 || got[0].ID != bound || got[0].Text != "same bind" || got[1].ID != same ||
		!strings.HasSuffix(got[1].Text, "\n\nmore") {
		t.Errorf("checks %+v, want the text on the same command's", got)
	}
}

func testDuplicateOfHeldCheck(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	held := mustCheck(t, r, 5, landCheck(""))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	_, err := r.Start(t.Context(), tracker.RoleSteward, KindMessage, "", []int64{held})
	checkOK(t, err)

	next := &tracker.StepAsk{Text: "look", Bind: tracker.BindAfterLand}
	second := mustCheck(t, r, 5, next)
	wantDup(t, r, next)

	got := openChecks(t, r)
	if len(got) != 2 || got[0].Text != "look at the log" || got[1].ID != second || got[1].Text != "look" {
		t.Errorf("checks %+v, want the held one unchanged and one second", got)
	}
}

func testDuplicateOfApproval(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	approval := &tracker.StepAsk{Text: "approve the plan", Bind: "before:code", Approval: true}
	first := mustCheck(t, r, 5, approval)

	second := mustCheck(t, r, 5, &tracker.StepAsk{Text: "read the log", Bind: "before:code"})
	wantDup(t, r, &tracker.StepAsk{Text: "approve the change", Bind: "before:code", Approval: true})

	got := openChecks(t, r)
	if len(got) != 2 || got[0].ID != first || got[0].Text != approval.Text || got[1].ID != second || got[1].Text != "read the log" {
		t.Errorf("checks %+v, want both unchanged", got)
	}
}

// messagesAt sets the clock to the unix time and returns what the steward has waiting.
func messagesAt(t *testing.T, r *Runs, now *int64, at int64) []Message {
	t.Helper()

	*now = at

	list, err := r.Messages(t.Context(), tracker.RoleSteward, 10, true)
	checkOK(t, err)

	return list
}

func TestArmLandedWaitsForDelay(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck("24h"))
	mustCheck(t, r, 5, &tracker.StepAsk{Text: "after a reload", Bind: tracker.BindAfterReload})

	checkOK(t, r.ArmLanded(t.Context(), 5))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	if len(checks) != 2 || checks[0].Due != checkStart+24*3600 || checks[1].Due != 0 {
		t.Fatalf("checks %+v, want the land check due in a day and the reload one not armed", checks)
	}

	if list := messagesAt(t, r, now, checkStart+23*3600); len(list) != 0 {
		t.Fatalf("messages %+v an hour before the delay ends, want none", list)
	}

	list := messagesAt(t, r, now, checkStart+24*3600)
	if len(list) != 1 {
		t.Fatalf("messages %+v at the delay, want one", list)
	}

	for _, want := range []string{fmt.Sprintf("Check %d of issue #5", id), "grep x log", "/w"} {
		if !strings.Contains(list[0].Body, want) {
			t.Errorf("message %q lacks %q", list[0].Body, want)
		}
	}
}

func TestDropOverturned(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	old := &tracker.StepAsk{Text: "log in and see the node", Command: "rows --where kind=x", Bind: tracker.BindAfterReload}
	next := &tracker.StepAsk{Text: "open the served page", Command: "rows --where kind=x --json", Bind: tracker.BindAfterReload}
	kept := &tracker.StepAsk{Text: "read the log", Command: "grep x log", Bind: tracker.BindAfterLand}
	planned := &tracker.StepAsk{Text: "no card line names it", Command: "ls", Bind: tracker.BindAfterLand}

	stale := mustCheck(t, r, 5, old)
	merged := &tracker.StepAsk{Text: "groom line a plan added to", Bind: "before:review", Agent: tracker.RoleSteward}
	want := []int64{mustCheck(t, r, 5, next), mustCheck(t, r, 5, kept), mustCheck(t, r, 5, planned), mustCheck(t, r, 5, merged)}

	_, err := r.AddItemCheck(t.Context(), 5, 0, tracker.RoleSteward,
		&tracker.StepAsk{Text: "plan line", Bind: "before:review", Agent: tracker.RoleSteward})
	if !errors.Is(err, ErrDuplicateAsk) {
		t.Fatalf("plan line: %v, want it added to the groom check", err)
	}

	user := &tracker.StepAsk{Text: "apply the key", Bind: "before:code"}
	asked, err := r.AddItemAsk(t.Context(), 5, 0, user)
	checkOK(t, err)

	got, err := r.DropOverturned(t.Context(), 5, []tracker.StepAsk{*old, *kept, *user, *merged}, []tracker.StepAsk{*next, *kept})
	checkOK(t, err)

	if !slices.Equal(got, []int64{stale, asked}) {
		t.Errorf("dropped %v, want the old check %d and the user ask %d", got, stale, asked)
	}

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	left := make([]int64, 0, len(checks))
	for i := range checks {
		left = append(left, checks[i].ID)
	}

	if !slices.Equal(left, want) {
		t.Errorf("open checks %v, want %v", left, want)
	}
}

func TestArmReloadOnlyLandedIssues(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)
	itemAt(t, r, 6, tracker.StateGroomed)

	reload := &tracker.StepAsk{Text: "after a reload", Bind: tracker.BindAfterReload, Delay: "1h"}
	mustCheck(t, r, 5, reload)
	mustCheck(t, r, 6, reload)

	checkOK(t, r.ArmReload(t.Context()))

	*now += 600

	checkOK(t, r.ArmReload(t.Context()))

	for item, want := range map[int64]int64{5: checkStart + 3600, 6: 0} {
		checks, err := r.OpenChecksOfItem(t.Context(), item)
		checkOK(t, err)

		if len(checks) != 1 || checks[0].Due != want {
			t.Errorf("issue #%d: checks %+v, want due %d", item, checks, want)
		}
	}

	wantNoSubscription(t, r)
}

// wantNoSubscription checks that no subscription row exists.
func wantNoSubscription(t *testing.T, r *Runs) {
	t.Helper()

	var n int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM subscription WHERE state = 'open' AND at > 0`).Scan(&n))

	if n != 0 {
		t.Errorf("%d open time subscriptions, want none", n)
	}
}

// checkRow is the one delivery row of check id: its channel, transport, conversation and not_before.
func checkRow(t *testing.T, r *Runs, id int64) string {
	t.Helper()

	var row string

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT channel || ' ' || transport || ' ' || coalesce(conversation, '-') || ' ' || not_before
		FROM delivery WHERE id = ?`, id).Scan(&row))

	return row
}

func TestArmLandedQueuesCheckWithoutSubscription(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck("24h"))

	checkOK(t, r.ArmLanded(t.Context(), 5))

	if got, want := checkRow(t, r, id), fmt.Sprintf("run queued open %d", checkStart+24*3600); got != want {
		t.Errorf("check row %q, want %q", got, want)
	}

	wantNoSubscription(t, r)

	var rows int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE kind = 'action'`).Scan(&rows))

	if rows != 1 {
		t.Errorf("%d action rows, want the check's one", rows)
	}
}

func TestCheckNotHandedBeforeDue(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck("1h"))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	ctx := t.Context()
	in := bus.RunInbox{}

	*now = checkStart + 3599

	run, err := r.Start(ctx, tracker.RoleSteward, KindMessage, "", nil)
	checkOK(t, err)

	if ok, cerr := in.Claim(ctx, r.DB, id, run.ID, *now); cerr != nil || ok {
		t.Fatalf("claimed the check before it was due: %v, %v", ok, cerr)
	}

	if list := messagesAt(t, r, now, checkStart+3599); len(list) != 0 {
		t.Fatalf("messages %+v before the check is due, want none", list)
	}

	list := messagesAt(t, r, now, checkStart+3600)
	if len(list) != 1 || list[0].ID != id {
		t.Fatalf("messages %+v at the due time, want the check", list)
	}

	if ok, cerr := in.Claim(ctx, r.DB, id, run.ID, *now); cerr != nil || !ok {
		t.Fatalf("claim of the due check: %v, %v", ok, cerr)
	}

	taken, err := r.Taken(ctx, run.ID)
	checkOK(t, err)

	if len(taken) != 1 || !strings.Contains(taken[0].Body, fmt.Sprintf("`checks` with `id` %d", id)) ||
		!strings.Contains(taken[0].Body, "grep x log") || !strings.Contains(taken[0].Body, "/w") {
		t.Errorf("the run reads %+v, want the command, the directory and the id", taken)
	}
}

func TestUnboundCheckNeverHanded(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	id := mustCheck(t, r, 5, landCheck(""))

	if got, want := checkRow(t, r, id), fmt.Sprintf("run queued open %d", bus.Unbound); got != want {
		t.Errorf("check row %q, want %q", got, want)
	}

	*now = checkStart + 10*365*24*3600

	run, err := r.Start(t.Context(), tracker.RoleSteward, KindMessage, "", nil)
	checkOK(t, err)

	if ok, cerr := (bus.RunInbox{}).Claim(t.Context(), r.DB, id, run.ID, *now); cerr != nil || ok {
		t.Errorf("claimed an unbound check: %v, %v", ok, cerr)
	}

	if list := messagesAt(t, r, now, *now); len(list) != 0 {
		t.Errorf("messages %+v for an unbound check, want none", list)
	}
}

func TestRunWithoutCheckAnswerRedeliversThenFails(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	ctx := t.Context()
	itemAt(t, r, 5, tracker.StateLanded)

	var ids [3]int64

	for i, cmd := range []string{"grep a log", "grep b log", "grep c log"} {
		ids[i] = mustCheck(t, r, 5, &tracker.StepAsk{Text: "look " + cmd, Command: cmd, Dir: "/w", Bind: tracker.BindAfterLand})
	}

	unanswered, passed, deferred := ids[0], ids[1], ids[2]

	checkOK(t, r.ArmLanded(ctx, 5))

	run, err := r.Start(ctx, tracker.RoleSteward, KindMessage, "", ids[:])
	checkOK(t, err)

	later := checkStart + 3600
	_, _, err = r.CloseCheck(ctx, tracker.RoleSteward, run.ID, &CheckResult{ID: passed, Result: CheckPassed, Text: "clean"})
	checkOK(t, err)

	_, _, err = r.CloseCheck(ctx, tracker.RoleSteward, run.ID,
		&CheckResult{ID: deferred, Result: CheckLater, Text: "wait", At: time.Unix(later, 0).UTC().Format(time.RFC3339)})
	checkOK(t, err)

	run.Result = ResAnswer

	failed, err := r.Settle(ctx, &run)
	if err != nil || len(failed) != 0 {
		t.Fatalf("first settle failed %+v, %v", failed, err)
	}

	for id, want := range map[int64]struct {
		state    string
		attempts int
	}{unanswered: {"queued", 1}, passed: {"read answered", 0}, deferred: {"queued", 0}} {
		if state, attempts, taken := deliveryState(t, r, id); state != want.state || attempts != want.attempts || taken != 0 && id != passed {
			t.Errorf("check %d is %s, %d attempts, run %d; want %s, %d", id, state, attempts, taken, want.state, want.attempts)
		}
	}

	if got, want := checkRow(t, r, deferred), fmt.Sprintf("run queued open %d", later); got != want {
		t.Errorf("deferred check row %q, want %q", got, want)
	}

	checkOK(t, r.End(ctx, &run))

	second, err := r.Start(ctx, tracker.RoleSteward, KindMessage, "", []int64{unanswered})
	checkOK(t, err)

	second.Result = ResAnswer

	failed, err = r.Settle(ctx, &second)
	if err != nil || len(failed) != 1 || failed[0].ID != unanswered {
		t.Fatalf("second settle failed %+v, %v; want check %d", failed, err, unanswered)
	}

	if state, _, _ := deliveryState(t, r, unanswered); state != "failed" {
		t.Errorf("twice unanswered check is %s, want failed", state)
	}
}

func TestReplyVerdictDoesNotCloseCheck(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	run, err := r.Start(t.Context(), tracker.RoleSteward, KindMessage, "", []int64{id})
	checkOK(t, err)

	run.Result, run.Output.Replies = ResAnswer, answers(id)

	if errs := r.Answered(t.Context(), &run, noRoute); len(errs) != 1 || !errors.Is(errs[0], bus.ErrNotHeld) {
		t.Fatalf("answered %v, want the reply to the open check refused as not held", errs)
	}

	failed, err := r.Settle(t.Context(), &run)
	if err != nil || len(failed) != 0 {
		t.Fatalf("settle failed %+v, %v", failed, err)
	}

	if state, attempts, taken := deliveryState(t, r, id); state != "queued" || attempts != 1 || taken != 0 {
		t.Errorf("check replied to without checks is %s, %d attempts, run %d; want queued, 1, none", state, attempts, taken)
	}

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	if len(checks) != 1 {
		t.Errorf("open checks %+v, want the check still open", checks)
	}
}

func TestCloseCheckLeavesNothingOpen(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	later := checkStart + 7200
	res := &CheckResult{ID: id, Result: CheckLater, Text: "window open", At: time.Unix(later, 0).UTC().Format(time.RFC3339)}
	_, _, err := r.CloseCheck(t.Context(), tracker.RoleSteward, 3, res)
	checkOK(t, err)

	if got, want := checkRow(t, r, id), fmt.Sprintf("run queued open %d", later); got != want {
		t.Fatalf("after later: check row %q, want %q", got, want)
	}

	_, _, err = r.CloseCheck(t.Context(), tracker.RoleSteward, 3, &CheckResult{ID: id, Result: CheckPassed, Text: "clean"})
	checkOK(t, err)

	var open int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE id = ? AND (conversation = 'open' OR transport = 'queued')`,
		id).Scan(&open))

	if open != 0 {
		t.Errorf("the answered check is still open or queued")
	}

	wantNoSubscription(t, r)

	if list := messagesAt(t, r, now, later); len(list) != 0 {
		t.Errorf("messages %+v for an answered check, want none", list)
	}

	run, err := r.Start(t.Context(), tracker.RoleSteward, KindMessage, "", nil)
	checkOK(t, err)

	if ok, cerr := (bus.RunInbox{}).Claim(t.Context(), r.DB, id, run.ID, later); cerr != nil || ok {
		t.Errorf("claimed an answered check: %v, %v", ok, cerr)
	}
}

func TestCloseCheckPassedMakesNoAsk(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))

	item, ask, err := r.CloseCheck(t.Context(), tracker.RoleSteward, 3, &CheckResult{ID: id, Result: CheckPassed, Text: "log is clean"})
	checkOK(t, err)

	if item != 5 || ask != 0 {
		t.Errorf("item %d ask %d, want #5 and no ask", item, ask)
	}

	wantNoUserAsk(t, r)

	if _, _, err = r.CloseCheck(t.Context(), tracker.RoleSteward, 3, &CheckResult{ID: id, Result: CheckPassed, Text: "again"}); err == nil {
		t.Error("a closed check was closed again")
	}
}

func TestCloseCheckRefusals(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))

	for name, c := range map[string]struct {
		agent string
		res   CheckResult
	}{
		"another agent":         {"guard", CheckResult{ID: id, Result: CheckPassed, Text: "x"}},
		"a result of none":      {tracker.RoleSteward, CheckResult{ID: id, Result: "maybe", Text: "x"}},
		"no text":               {tracker.RoleSteward, CheckResult{ID: id, Result: CheckPassed}},
		"a check that is none":  {tracker.RoleSteward, CheckResult{ID: id + 100, Result: CheckPassed, Text: "x"}},
		"a result with no text": {tracker.RoleSteward, CheckResult{ID: id, Result: CheckUser, Text: " "}},
	} {
		if _, _, err := r.CloseCheck(t.Context(), c.agent, 3, &c.res); err == nil {
			t.Errorf("%s: the check was closed", name)
		}
	}

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	if len(checks) != 1 {
		t.Errorf("checks %+v, want the one still open", checks)
	}
}

func TestCloseCheckUserFilesAskWithWhatItTried(t *testing.T) {
	t.Parallel()

	refusing := func(_, dir string) (string, error) { return dir, errBadCommand }

	for name, c := range map[string]struct {
		command, dir         string
		check                CommandCheck
		wantCommand, wantDir string
		refused              bool
	}{
		"no command":          {check: rootedCheck},
		"a dir alone":         {dir: "rel", check: rootedCheck},
		"a command and a dir": {command: "make x", dir: "rel", check: rootedCheck, wantCommand: "make x", wantDir: "/abs/rel"},
		"a refused command":   {command: "make x", check: refusing, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _ := clocked(t)
			itemAt(t, r, 5, tracker.StateLanded)

			id := mustCheck(t, r, 5, &tracker.StepAsk{Text: "look at the page", Command: "open page", Dir: "/r",
				Bind: tracker.BindAfterLand})
			r.CheckCommand = c.check

			_, ask, err := r.CloseCheck(t.Context(), tracker.RoleSteward, 3, &CheckResult{ID: id, Result: CheckUser,
				Text: "no access to the page", Command: c.command, Dir: c.dir})
			if c.refused != errors.Is(err, errBadCommand) || !c.refused && err != nil {
				t.Fatalf("error %v, want refused %t", err, c.refused)
			}

			asks, err := r.OpenAsks(t.Context())
			checkOK(t, err)

			var want []StoredAsk
			if !c.refused {
				want = []StoredAsk{{ID: ask, Agent: tracker.RoleSteward, Run: 3, Item: 5, Bind: tracker.BindAfterLand, At: checkStart,
					Text: "look at the page", Command: c.wantCommand, Dir: c.wantDir, Tried: "no access to the page", State: AskOpen}}
			}

			if !slices.EqualFunc(asks, want, func(a, b StoredAsk) bool { return reflect.DeepEqual(a, b) }) {
				t.Errorf("asks %+v, want %+v", asks, want)
			}

			checks, err := r.OpenChecksOfItem(t.Context(), 5)
			checkOK(t, err)

			if open := len(checks) == 1; open != c.refused {
				t.Errorf("checks %+v, want open %t", checks, c.refused)
			}
		})
	}
}

func TestCloseCheckLaterReschedules(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))
	first, second := checkStart+3600, checkStart+7200

	for _, at := range []int64{first, second} {
		res := &CheckResult{ID: id, Result: CheckLater, Text: "window still open", At: time.Unix(at, 0).UTC().Format(time.RFC3339)}

		item, ask, err := r.CloseCheck(t.Context(), tracker.RoleSteward, 3, res)
		checkOK(t, err)

		if item != 5 || ask != 0 {
			t.Errorf("item %d ask %d, want #5 and no ask", item, ask)
		}

		checks, err := r.OpenChecksOfItem(t.Context(), 5)
		checkOK(t, err)

		if len(checks) != 1 || checks[0].Due != at {
			t.Fatalf("checks %+v, want the one open, due %d", checks, at)
		}
	}

	wantNoUserAsk(t, r)

	if list := messagesAt(t, r, now, first-1); len(list) != 0 {
		t.Errorf("messages %+v before the first retry time, want none", list)
	}

	if list := messagesAt(t, r, now, first); len(list) != 0 {
		t.Errorf("messages %+v at the superseded first time, want none", list)
	}

	if list := messagesAt(t, r, now, second); len(list) != 1 || !strings.Contains(list[0].Body, fmt.Sprintf("Check %d of issue #5", id)) {
		t.Errorf("messages %+v at the second retry time, want one naming the check", list)
	}
}

func TestCheckLaterTwiceOneRow(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))

	var at int64

	for _, d := range []int64{3600, 7200} {
		at = checkStart + d
		res := &CheckResult{ID: id, Result: CheckLater, Text: "still open", At: time.Unix(at, 0).UTC().Format(time.RFC3339)}
		_, _, err := r.CloseCheck(t.Context(), tracker.RoleSteward, 3, res)
		checkOK(t, err)
	}

	if got, want := checkRow(t, r, id), fmt.Sprintf("run queued open %d", at); got != want {
		t.Errorf("check row %q, want the second answer's %q", got, want)
	}

	var rows int

	checkOK(t, r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE kind = 'action'`).Scan(&rows))

	if rows != 1 {
		t.Errorf("%d action rows, want the one", rows)
	}

	wantNoSubscription(t, r)
}

func TestCloseCheckLaterRefusals(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)

	id := mustCheck(t, r, 5, landCheck(""))
	future := time.Unix(checkStart+3600, 0).UTC().Format(time.RFC3339)

	for name, c := range map[string]struct {
		agent string
		res   CheckResult
	}{
		"no at":         {tracker.RoleSteward, CheckResult{ID: id, Result: CheckLater, Text: "x"}},
		"unparsable at": {tracker.RoleSteward, CheckResult{ID: id, Result: CheckLater, Text: "x", At: "tonight"}},
		"past at":       {tracker.RoleSteward, CheckResult{ID: id, Result: CheckLater, Text: "x", At: time.Unix(checkStart-60, 0).UTC().Format(time.RFC3339)}},
		"now":           {tracker.RoleSteward, CheckResult{ID: id, Result: CheckLater, Text: "x", At: time.Unix(checkStart, 0).UTC().Format(time.RFC3339)}},
		"another agent": {"guard", CheckResult{ID: id, Result: CheckLater, Text: "x", At: future}},
	} {
		if _, _, err := r.CloseCheck(t.Context(), c.agent, 3, &c.res); err == nil {
			t.Errorf("%s: the check was rescheduled", name)
		}
	}

	checks, err := r.OpenChecksOfItem(t.Context(), 5)
	checkOK(t, err)

	if len(checks) != 1 || checks[0].Due != 0 {
		t.Errorf("checks %+v, want the one open with its old due", checks)
	}
}

func TestSchemaHasChecks(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{"keeper", Steward, Renovator} {
		s := Schema(agent, outputsOf(agent), testTargets)
		if !strings.Contains(s, `"checks"`) || !strings.Contains(s, `"passed","failed","user","later"`) || !strings.Contains(s, `"at"`) {
			t.Errorf("%s schema lacks checks: %s", agent, s)
		}
	}
}

func TestCommandParseRefusalDefersAfterLand(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	itemAt(t, r, 5, tracker.StateGroomed)

	r.CheckCommand = func(command, dir string) (string, error) {
		if command == "new flag" {
			return dir, fmt.Errorf("%w: unknown flag", ErrCommandParse)
		}

		return dir, errBadCommand
	}

	for bind, ok := range map[string]bool{"before:code": false, tracker.BindAfterLand: true, tracker.BindAfterReload: true} {
		a := &tracker.StepAsk{Text: "x", Command: "new flag", Bind: bind}
		if err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, a, false); (err == nil) != ok {
			t.Errorf("%s: err %v, want ok %v", bind, err, ok)
		}
	}

	if err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, &tracker.StepAsk{Text: "x", Command: "bad", Bind: tracker.BindAfterLand}, false); err == nil {
		t.Error("a non-parse refusal after land was accepted")
	}

	if _, err := r.AddItemCheck(t.Context(), 5, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "x", Command: "new flag", Bind: tracker.BindAfterLand}); err != nil {
		t.Errorf("AddItemCheck: %v", err)
	}
}

func TestCheckMessageRefusalLine(t *testing.T) {
	t.Parallel()

	with := checkMessage(&StoredCheck{ID: 1, Item: 2, Bind: tracker.BindAfterLand, Text: "t", Command: "scripts/patrol x"})
	if !strings.Contains(with, "never `passed`") {
		t.Errorf("message lacks the refusal line: %q", with)
	}

	if without := checkMessage(&StoredCheck{ID: 1, Item: 2, Bind: tracker.BindAfterLand, Text: "t"}); strings.Contains(without, "never `passed`") {
		t.Errorf("message without a command has the refusal line: %q", without)
	}

	for name, tc := range map[string]struct {
		check         StoredCheck
		held, regroom bool
	}{
		"steward":  {StoredCheck{Bind: "before:code", Agent: tracker.RoleSteward}, true, true},
		"keeper":   {StoredCheck{Bind: "before:code", Agent: "keeper"}, true, false},
		"approval": {StoredCheck{Bind: "before:code", Agent: tracker.RoleSteward, Approval: true}, false, false},
		"after":    {StoredCheck{Bind: tracker.BindAfterLand, Agent: tracker.RoleSteward}, false, false},
	} {
		got := checkMessage(&tc.check)
		if strings.Contains(got, "code step waits") != tc.held || strings.Contains(got, "step `groom`") != tc.regroom {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestCheckMessageNamesTheDesignerCall(t *testing.T) {
	t.Parallel()

	const call = "scripts/patrol ask designer --issue 2 "

	for _, tc := range []struct {
		agent, bind string
		want        bool
	}{
		{"keeper", tracker.BindAfterLand, true},
		{"keeper", tracker.BindAfterReload, true},
		{tracker.RoleDesigner, tracker.BindAfterLand, false},
		{"keeper", "before:design", false},
	} {
		msgs, err := messagesOf([]bus.RunMessage{{ID: 1, Item: 2, Kind: bus.KindAction, Recipient: tc.agent, Body: "look", Files: "[]",
			Payload: `{"bind":"` + tc.bind + `"}`}})
		if err != nil {
			t.Fatal(err)
		}

		if got := strings.Contains(msgs[0].Body, call); got != tc.want {
			t.Errorf("%s %s: names the designer call %v, want %v: %q", tc.agent, tc.bind, got, tc.want, msgs[0].Body)
		}

		for _, read := range []string{"record rows job_run --where job=", "record rows|show", "patrol log --level warn"} {
			if got := strings.Contains(msgs[0].Body, read); got != tc.want {
				t.Errorf("%s %s: names %q %v, want %v: %q", tc.agent, tc.bind, read, got, tc.want, msgs[0].Body)
			}
		}
	}
}

func TestCheckMessageCarriesDesignerAnswers(t *testing.T) {
	t.Parallel()

	r, now := clocked(t)
	itemAt(t, r, 5, tracker.StateLanded)
	mustCheck(t, r, 5, landCheck(""))
	checkOK(t, r.ArmLanded(t.Context(), 5))

	call := func(item, at int64, question, answer string) {
		t.Helper()

		id, err := bus.Insert(t.Context(), r.DB, &bus.Row{At: at, Channel: bus.ChannelCall, Kind: bus.KindQuestion,
			Transport: bus.TransportDelivered, Sender: tracker.RoleSteward, Recipient: tracker.RoleDesigner,
			Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: question, Free: true}}, Expects: bus.ExpectsAnswer, Item: item})
		checkOK(t, err)

		if answer == "" {
			return
		}

		_, err = bus.Reply(t.Context(), r.DB, &bus.ReplyRow{At: at, Channel: bus.ChannelCall, From: tracker.RoleDesigner,
			To: tracker.RoleSteward, Body: answer, Transport: bus.TransportRead, ReplyTo: id, Item: item})
		checkOK(t, err)
	}

	call(5, checkStart-1, "older question", "older answer")
	call(5, checkStart, "judged question", "judged answer")
	call(5, checkStart+1, "unanswered question", "")
	call(6, checkStart+1, "other question", "other answer")

	list := messagesAt(t, r, now, checkStart+2)
	if len(list) != 1 {
		t.Fatalf("messages %+v, want the check's one", list)
	}

	for text, want := range map[string]bool{
		"judged question": true, "judged answer": true, "older answer": false, "unanswered question": false, "other answer": false,
	} {
		if got := strings.Contains(list[0].Body, text); got != want {
			t.Errorf("%q in the message %v, want %v: %q", text, got, want, list[0].Body)
		}
	}
}

func TestCheckStoresTheCheckedDir(t *testing.T) {
	t.Parallel()

	r, _ := clocked(t)
	r.CheckCommand = rootedCheck

	itemAt(t, r, 5, tracker.StateGroomed)
	itemAt(t, r, 6, tracker.StateGroomed)

	for item, c := range map[int64]struct{ dir, want string }{5: {"rel", "/abs/rel"}, 6: {"", "/root"}} {
		id := mustCheck(t, r, item, &tracker.StepAsk{Text: "look", Command: "grep x log", Dir: c.dir, Bind: tracker.BindAfterLand})

		got, err := r.CheckByID(t.Context(), id)
		checkOK(t, err)

		if got.Dir != c.want {
			t.Errorf("dir %q: stored dir %q, want %q", c.dir, got.Dir, c.want)
		}
	}
}

// rootedCheck passes every command, an empty dir as the root /root.
func rootedCheck(_, dir string) (string, error) {
	if dir == "" {
		return "/root", nil
	}

	return "/abs/" + dir, nil
}
