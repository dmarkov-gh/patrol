package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
)

// ask inserts a delivery, so a push can mark it, and answers it as a row that waits since since.
func (rig *pushRig) ask(t *testing.T, id int64, since time.Time) Row {
	t.Helper()

	if _, err := rig.db.ExecContext(t.Context(), `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport)
		VALUES (?, ?, 'note', 'user', 'keeper', 'secret agent text', 'delivered') ON CONFLICT (id) DO NOTHING`,
		id, since.Unix()); err != nil {
		t.Fatal(err)
	}

	return Row{ID: id, Since: since.Unix(), Item: 1518, Kind: "action", ItemKind: "issue", Action: "land"}
}

func (rig *pushRig) notifyRows(t *testing.T, present bool, rows ...Row) int {
	t.Helper()

	before := rig.apple.count()
	if err := rig.Notify(t.Context(), rows, present, ServeTransport(entryHost)); err != nil {
		t.Fatal(err)
	}

	return rig.apple.count() - before
}

func (rig *pushRig) pushError(t *testing.T, id int64) string {
	t.Helper()

	view, err := rig.View(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return view.Pushed[id].Failed
}

func TestNotifyAfterAMinuteOnce(t *testing.T) {
	t.Parallel()

	rig := newPushRig(t)
	dev := rig.subscribed(t, pushEndpoint)
	now := rig.now()

	early := rig.ask(t, 1, now)
	if n := rig.notifyRows(t, false, early); n != 0 {
		t.Errorf("a young row: %d pushes", n)
	}

	rig.clock.add(notifyAfter)

	// The first is answered before its minute ends.
	if n := rig.notifyRows(t, false); n != 0 {
		t.Errorf("an answered row: %d pushes", n)
	}

	first, second := rig.ask(t, 2, now), rig.ask(t, 3, rig.now())
	if n := rig.notifyRows(t, true, first, second); n != 0 {
		t.Errorf("present: %d pushes", n)
	}

	if n := rig.notifyRows(t, false, first, second); n != 1 {
		t.Fatalf("two rows: %d pushes", n)
	}

	if marked := rig.count(t, `SELECT count(*) FROM remote_push_row`); marked != 2 {
		t.Errorf("marked %d rows", marked)
	}

	again := NewDevices(rig.st, rig.record, rig.changed, rig.now)
	again.push, rig.Devices = rig.push, again

	rig.clock.add(notifyAfter)

	if n := rig.notifyRows(t, false, first, second); n != 0 {
		t.Errorf("after a restart: %d pushes", n)
	}

	rig.clock.add(issuesGap)

	third := rig.ask(t, 4, rig.now().Add(-notifyAfter))
	rig.apple.status = http.StatusInternalServerError

	if n := rig.notifyRows(t, false, first, third); n != 1 || rig.pushError(t, dev.ID) == "" {
		t.Errorf("a failure: %d pushes, error %q", n, rig.pushError(t, dev.ID))
	}

	rig.apple.status = http.StatusCreated

	rig.clock.add(retryAfter - time.Second)

	if n := rig.notifyRows(t, false, first, third); n != 0 {
		t.Errorf("before the retry: %d pushes", n)
	}

	rig.clock.add(time.Second)

	if n := rig.notifyRows(t, false, first, third); n != 1 || rig.pushError(t, dev.ID) != "" {
		t.Errorf("the retry: %d pushes, error %q", n, rig.pushError(t, dev.ID))
	}

	wantPushEvent(t, rig, pushFailed, 1)
	wantPushEvent(t, rig, pushSent, 2)
}

func TestNotifyHeld(t *testing.T) {
	t.Parallel()

	rig := newPushRig(t)
	rig.subscribed(t, pushEndpoint)

	since := rig.now().Add(-notifyAfter)
	sent, held := rig.ask(t, 1, since), rig.ask(t, 2, since)
	held.Held = true

	badge := func(want string) {
		t.Helper()

		var got struct {
			Notification map[string]string `json:"notification"`
		}
		if err := json.Unmarshal(rig.apple.lastMessage(t), &got); err != nil {
			t.Fatal(err)
		}

		if got.Notification["app_badge"] != want {
			t.Errorf("badge %q, want %q", got.Notification["app_badge"], want)
		}
	}

	if n := rig.notifyRows(t, false, sent, held); n != 1 {
		t.Fatalf("with a held row: %d pushes", n)
	}

	badge("1")
	rig.clock.add(issuesGap)

	if n := rig.notifyRows(t, false, sent, held); n != 0 {
		t.Errorf("still held: %d pushes", n)
	}

	held.Held = false

	if n := rig.notifyRows(t, false, sent, held); n != 1 {
		t.Fatalf("no longer held: %d pushes", n)
	}

	badge("2")

	if marked := rig.count(t, `SELECT count(*) FROM remote_push_row`); marked != 2 {
		t.Errorf("marked %d rows", marked)
	}

	for want, r := range map[string]Row{
		groupTasks: {Kind: "instruction", Offer: true},
		"":         {Kind: "instruction"},
	} {
		if got := r.Feature(); got != want {
			t.Errorf("%+v: feature %q, want %q", r, got, want)
		}
	}

	if got := (&Row{Kind: "proposal", ItemKind: itemIssue}).Feature(); got != "" {
		t.Errorf("a proposal: feature %q", got)
	}
}

func TestNotifyGap(t *testing.T) {
	t.Parallel()

	rig := newPushRig(t)
	dev := rig.subscribed(t, pushEndpoint)

	var id int64

	row := func(itemKind string) Row {
		id++
		r := rig.ask(t, id, rig.now().Add(-notifyAfter))
		r.ItemKind = itemKind

		return r
	}
	push := func(name string, rows []Row, sent int, groups ...string) {
		t.Helper()

		seen := len(rig.sentGroups(t))
		n := rig.notifyRows(t, false, rows...)

		got := rig.sentGroups(t)[seen:]
		if want := min(sent, 1); n != want || len(got) != want {
			t.Fatalf("%s: %d pushes, events %v", name, n, got)
		}

		if sent > 0 && (got[0].Rows != sent || !slices.Equal(got[0].Groups, groups)) {
			t.Errorf("%s: %+v, want %d rows of %v", name, got[0], sent, groups)
		}
	}

	rows := []Row{row(itemIssue)}
	push("an issue row", rows, 1, groupIssues)

	rows = append(rows, row("part"), row("review"))
	push("other groups", rows, 2, groupReviews, groupTasks)

	issue, untyped, task, review, answered := row(itemIssue), row(""), row("part"), row("review"), row("part")
	rows = append(rows, issue, untyped, task, review, answered)
	push("all held", rows, 0)

	again := NewDevices(rig.st, rig.record, rig.changed, rig.now)
	again.push, rig.Devices = rig.push, again

	rig.clock.add(reviewsGap - time.Second)
	push("before the reviews gap", rows, 0)
	rig.clock.add(time.Second)
	push("the reviews gap", rows, 1, groupReviews)

	rows = rows[:len(rows)-1]

	rig.clock.add(tasksGap - reviewsGap - time.Second)
	push("before the issues gap", rows, 0)
	rig.clock.add(time.Second)
	push("the issues gap", rows, 3, groupIssues, groupTasks)

	rig.clock.add(issuesGap)

	young := rig.ask(t, 100, rig.now())
	push("a quiet type, a young row", append(rows, young), 0)
	rig.clock.add(notifyAfter)
	push("a quiet type", append(rows, young), 1, groupIssues)

	rig.clock.add(dev.Until().Sub(rig.now()) - warnBefore - time.Minute)

	rows = append(rows, young, row(itemIssue))
	push("before the warning", rows, 1, groupIssues)
	rig.clock.add(time.Minute)

	if n := rig.notifyRows(t, false, append(rows, row(itemIssue))...); n != 1 {
		t.Errorf("the warning in a gap: %d pushes", n)
	}
}

type rowsEvent struct {
	Outcome string   `json:"outcome"`
	What    string   `json:"what"`
	Rows    int      `json:"rows"`
	Groups  []string `json:"groups"`
}

// sentGroups are the sent rows events, the oldest first.
func (rig *pushRig) sentGroups(t *testing.T) []rowsEvent {
	t.Helper()

	stored, err := journal.List(t.Context(), rig.db, &journal.Query{})
	if err != nil {
		t.Fatal(err)
	}

	var out []rowsEvent

	all := slices.Concat(stored, rig.events)
	for i := range all {
		var p rowsEvent
		if all[i].Kind == KindPush && json.Unmarshal(all[i].Payload, &p) == nil && p.Outcome == pushSent && p.What == sentRows {
			out = append(out, p)
		}
	}

	return out
}

// unmarkable is a PushStore that cannot write a mark.
type unmarkable struct{ PushStore }

var errNoMark = errors.New("no mark")

func (unmarkable) Mark(context.Context, []int64, int64) error { return errNoMark }

func TestNotifyFailedMarkSendsNothing(t *testing.T) {
	t.Parallel()

	rig := newPushRig(t)
	rig.subscribed(t, pushEndpoint)
	row := rig.ask(t, 1, rig.now().Add(-notifyAfter))
	rig.push.st = unmarkable{rig.push.st}

	before := rig.apple.count()

	for range 2 {
		if err := rig.Notify(t.Context(), []Row{row}, false, ServeTransport(entryHost)); !errors.Is(err, errNoMark) {
			t.Errorf("notify: %v", err)
		}
	}

	if n := rig.apple.count() - before; n != 0 {
		t.Errorf("an unmarked row: %d pushes", n)
	}
}

// wantPushEvent fails unless an event of outcome counts rows rows.
func wantPushEvent(t *testing.T, rig *pushRig, outcome string, rows int) {
	t.Helper()

	stored, err := journal.List(t.Context(), rig.db, &journal.Query{})
	if err != nil {
		t.Fatal(err)
	}

	all := slices.Concat(stored, rig.events)
	for i := range all {
		e := &all[i]

		var p struct {
			Outcome string `json:"outcome"`
			What    string `json:"what"`
			Rows    int    `json:"rows"`
		}
		if e.Kind == KindPush && json.Unmarshal(e.Payload, &p) == nil && p.Outcome == outcome && p.What == sentRows &&
			p.Rows == rows {
			return
		}
	}

	t.Errorf("no %s event of %d rows", outcome, rows)
}

func TestNotifyText(t *testing.T) {
	t.Parallel()

	const navigate = "https://" + entryHost + "/patrol?from=push&row=7"

	row := func(sender, itemKind, kind, action string) Row {
		return Row{ID: 7, Item: 1518, Sender: sender, ItemKind: itemKind, Kind: kind, Action: action}
	}
	land := row("steward", "issue", "action", "land")
	secret := row("nobody", "review", "question", "DROP the repo")

	actions := []string{"land", "ship", "post", "approve", "continue", ""}
	many := make([]Row, 0, 2*len(actions))

	for _, action := range actions {
		many = append(many, row("lead", "issue", "question", action), row("lead", "part", "question", action))
	}

	for name, c := range map[string]struct {
		rows []Row
		body string
	}{
		"land":     {rows: []Row{land}, body: "issues: steward asks to land"},
		"ship":     {rows: []Row{row("coder", "part", "action", "ship")}, body: "tasks: coder asks to ship"},
		"post":     {rows: []Row{row("reviewer", "review", "question", "post")}, body: "reviews: reviewer asks to post"},
		"approve":  {rows: []Row{row("lead", "", "question", "approve")}, body: "lead asks for approval"},
		"continue": {rows: []Row{row("lead", "", "question", "continue")}, body: "lead asks to continue"},
		"action":   {rows: []Row{row("guard", "", "action", "")}, body: "guard needs an action from you"},
		"proposal": {rows: []Row{row("scribe", "", "proposal", "")}, body: "scribe has a proposal"},
		"instruction": {rows: []Row{row("keeper", "", "instruction", "")},
			body: "keeper has an instruction"},
		"task question": {rows: []Row{{ID: 7, Sender: "planner", Kind: "question", Task: true}},
			body: "tasks: planner has a question"},
		"unknown sender": {rows: []Row{secret}, body: "reviews: patrol has a question"},
		"session sender": {rows: []Row{row("item:7:coder:1", "issue", "proposal", "")},
			body: "issues: coder has a proposal"},
		"task key sender": {rows: []Row{row("ACME-1", "", "instruction", "")}, body: "planner has an instruction"},
		"several": {rows: []Row{land, secret, land},
			body: "3 waiting: issues: steward asks to land ×2; reviews: patrol has a question"},
		"capped": {rows: many, body: "12 waiting: issues: lead asks to land; tasks: lead asks to land; " +
			"issues: lead asks to ship; tasks: lead asks to ship; issues: lead asks to post; " +
			"tasks: lead asks to post; issues: lead asks for approval; tasks: lead asks for approval; " +
			"issues: lead asks to continue; tasks: lead asks to continue; …"},
	} {
		b, err := rowsMessage(entryHost, c.rows, 3)
		if err != nil {
			t.Fatal(err)
		}

		var m struct {
			Notification map[string]string `json:"notification"`
		}
		if err = json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}

		n := m.Notification
		if n["title"] != pushTitle || n["body"] != c.body || n["navigate"] != navigate || n["app_badge"] != "3" {
			t.Errorf("%s: %v", name, n)
		}

		for _, secret := range []string{"ACME", "DROP"} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds %s: %s", name, secret, b)
			}
		}
	}
}

func TestNotifyExpiryOnce(t *testing.T) {
	t.Parallel()

	rig := newPushRig(t)
	dev := rig.subscribed(t, pushEndpoint)

	rig.clock.add(dev.Until().Sub(rig.now()) - warnBefore - time.Second)

	if n := rig.notifyRows(t, false); n != 0 {
		t.Errorf("over a day left: %d pushes", n)
	}

	rig.clock.add(time.Second)

	if n := rig.notifyRows(t, true); n != 0 {
		t.Errorf("present: %d pushes", n)
	}

	if n := rig.notifyRows(t, false); n != 1 {
		t.Errorf("a day before the end: %d pushes", n)
	}

	rig.clock.add(time.Hour)

	if n := rig.notifyRows(t, false); n != 0 {
		t.Errorf("warned twice: %d pushes", n)
	}
}
