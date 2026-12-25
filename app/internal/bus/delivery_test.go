package bus_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

func open(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func put(t *testing.T, db *sql.DB, r *bus.Row) int64 {
	t.Helper()

	r.Recipient, r.Sender = "r", "s"
	if r.Blocks.Text == nil {
		r.Blocks.Text = &bus.Text{Markdown: "b"}
	}

	if r.Expects == "" {
		r.Expects = bus.ExpectsAnswer
	}

	id, err := bus.Insert(t.Context(), db, r)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// want checks the row's axes, its transport and, after a space, its conversation when it has one, and its attempts.
func want(t *testing.T, db *sql.DB, id int64, axes string, attempts int) {
	t.Helper()

	var (
		got string
		n   int
	)

	if err := db.QueryRowContext(t.Context(), `SELECT transport || coalesce(' ' || conversation, ''), attempts FROM delivery WHERE id = ?`,
		id).Scan(&got, &n); err != nil {
		t.Fatal(err)
	}

	if got != axes || n != attempts {
		t.Errorf("row %d is %s with %d attempts; want %s, %d", id, got, n, axes, attempts)
	}
}

// line reads one text column of row id.
func line(t *testing.T, db *sql.DB, query string, id int64) string {
	t.Helper()

	var s string
	if err := db.QueryRowContext(t.Context(), query, id).Scan(&s); err != nil {
		t.Fatal(err)
	}

	return s
}

func TestReplyColumns(t *testing.T) {
	t.Parallel()

	db := open(t)

	id, err := bus.Reply(t.Context(), db, &bus.ReplyRow{At: 7, Channel: bus.ChannelRun, From: "user", To: "keeper",
		Body: "ok", Key: "yes", Item: 3, Task: "K-1", Ref: "area_ask:9", ReplyTo: 4, Transport: bus.TransportRead})
	if err != nil {
		t.Fatal(err)
	}

	plain := put(t, db, &bus.Row{At: 8, Channel: bus.ChannelRun})

	bare, err := bus.Reply(t.Context(), db, &bus.ReplyRow{At: 9, Channel: bus.ChannelRun, From: "user", To: "keeper", Key: "no"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = bus.Reply(t.Context(), db, &bus.ReplyRow{At: 9, Channel: bus.ChannelRun, From: "user", To: "keeper"}); !errors.Is(err, bus.ErrBlock) {
		t.Errorf("empty reply: %v; want %v", err, bus.ErrBlock)
	}

	type cols struct {
		kind, blocks, expects, body, task, ref, transport string
		item, replyTo, readAt                             int64
	}

	read := func(id int64) (c cols) {
		err := db.QueryRowContext(t.Context(), `SELECT kind, blocks, expects, body, task, ref, transport, item, reply_to, read_at
			FROM delivery WHERE id = ?`, id).Scan(&c.kind, &c.blocks, &c.expects, &c.body, &c.task, &c.ref, &c.transport, &c.item,
			&c.replyTo, &c.readAt)
		if err != nil {
			t.Fatal(err)
		}

		return c
	}

	w := cols{"reply", `{"text":{"markdown":"ok"},"answer":{"option":"yes"},"meta":{"at":7}}`, "ack", "ok", "K-1", "area_ask:9", "read", 3, 4, 7}
	if got := read(id); got != w {
		t.Errorf("reply row %+v, want %+v", got, w)
	}

	if got, w := read(bare), (cols{"reply", `{"answer":{"option":"no"},"meta":{"at":9}}`, "ack", "", "", "", "queued", 0, 0, 0}); got != w {
		t.Errorf("bare reply row %+v, want %+v", got, w)
	}

	if got, w := read(plain), (cols{"message", `{"text":{"markdown":"b"},"meta":{"at":8}}`, "answer", "b", "", "", "queued", 0, 0, 0}); got != w {
		t.Errorf("plain row %+v, want %+v", got, w)
	}
}

func TestInsertPayloadAboutRun(t *testing.T) {
	t.Parallel()

	db := open(t)
	plain := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote})
	action := put(t, db, &bus.Row{At: 2, Channel: bus.ChannelNote, Kind: bus.KindAction, AboutRun: 6,
		Payload: `{"command":"make"}`})

	reply, err := bus.Reply(t.Context(), db, &bus.ReplyRow{At: 3, Channel: bus.ChannelRun, From: "user", To: "r",
		Body: "ok", ReplyTo: action, Payload: `{"text":"ok"}`})
	if err != nil {
		t.Fatal(err)
	}

	for id, w := range map[int64]struct {
		payload string
		about   int64
	}{plain: {"{}", 0}, action: {`{"command":"make"}`, 6}, reply: {`{"text":"ok"}`, 0}} {
		var (
			payload string
			about   int64
		)

		err = db.QueryRowContext(t.Context(), `SELECT payload, about_run FROM delivery WHERE id = ?`, id).Scan(&payload, &about)
		if err != nil || payload != w.payload || about != w.about {
			t.Errorf("row %d: payload %q, about_run %d, %v; want %q, %d", id, payload, about, err, w.payload, w.about)
		}
	}
}

func TestReplyAboutRun(t *testing.T) {
	t.Parallel()

	db := open(t)

	id, err := bus.Reply(t.Context(), db, &bus.ReplyRow{At: 1, Channel: bus.ChannelRun, From: "guard", To: "keeper",
		Body: "ok", AboutRun: 12, Transport: bus.TransportRead})
	if err != nil {
		t.Fatal(err)
	}

	var about int64
	if err = db.QueryRowContext(t.Context(), `SELECT about_run FROM delivery WHERE id = ?`, id).Scan(&about); err != nil || about != 12 {
		t.Errorf("about_run %d, %v; want 12", about, err)
	}
}

func TestInsertConversationByKind(t *testing.T) {
	t.Parallel()

	db := open(t)

	for _, k := range bus.ConversationKinds() {
		id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: k, Transport: bus.TransportDelivered})
		want(t, db, id, "delivered open", 0)
	}

	for _, k := range []string{bus.KindMessage, bus.KindReply, bus.KindDeep} {
		id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Kind: k})
		want(t, db, id, "queued", 0)
	}

	for _, q := range []string{
		`INSERT INTO delivery (at, channel, recipient, sender, body, kind) VALUES (1, 'note', 'user', 's', 'b', 'question')`,
		`INSERT INTO delivery (at, channel, recipient, sender, body, kind, conversation) VALUES (1, 'run', 'r', 's', 'b', 'message', 'open')`,
		`INSERT INTO delivery (at, channel, recipient, sender, body, kind, transport) VALUES (1, 'run', 'r', 's', 'b', 'message', 'acked')`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err == nil {
			t.Errorf("%s went through; want the CHECK to refuse it", q)
		}
	}
}

func TestAnswerAction(t *testing.T) {
	t.Parallel()

	db := open(t)
	open1 := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindAction, Transport: bus.TransportDelivered})
	queued := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindAction})
	message := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Transport: bus.TransportDelivered})

	ok, err := bus.AnswerAction(t.Context(), db, open1, 5)
	yes(t, ok, err)
	want(t, db, open1, "delivered answered", 0)

	var answeredAt int64
	if err = db.QueryRowContext(t.Context(), `SELECT answered_at FROM delivery WHERE id = ?`, open1).Scan(&answeredAt); err != nil || answeredAt != 5 {
		t.Errorf("answered_at %d, %v", answeredAt, err)
	}

	ok, err = bus.AnswerAction(t.Context(), db, open1, 6)
	no(t, ok, err)

	ok, err = bus.AnswerAction(t.Context(), db, message, 6)
	no(t, ok, err)
	want(t, db, message, "delivered", 0)

	ok, err = bus.AnswerAction(t.Context(), db, queued, 6)
	yes(t, ok, err)
	want(t, db, queued, "queued answered", 0)
}

func run(t *testing.T, db *sql.DB) int64 {
	t.Helper()

	res, err := db.ExecContext(t.Context(), `INSERT INTO area_run (area, kind, started) VALUES ('a', 'message', 1)`)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

// takenRun inserts a run of an agent started and ended as given, and a delivery that took it when taken.
func takenRun(t *testing.T, db *sql.DB, area string, started, ended int64, taken bool) int64 {
	t.Helper()

	result := ""
	if ended > 0 {
		result = "clean"
	}

	res, err := db.ExecContext(t.Context(), `INSERT INTO area_run (area, kind, started, ended, result) VALUES (?, 'message', ?, ?, ?)`,
		area, started, ended, result)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	if taken {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, taken_by_run)
			VALUES (1, 'run', ?, 's', 'b', 'delivered', ?)`, area, id); err != nil {
			t.Fatal(err)
		}
	}

	return id
}

func TestTakenRuns(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	ids := map[string]int64{
		"open":   takenRun(t, db, "open", 50, 0, true),
		"recent": takenRun(t, db, "recent", 30, 60, true),
		"old":    takenRun(t, db, "old", 10, 20, true),
		"free":   takenRun(t, db, "free", 40, 0, false),
	}

	for since, wantNames := range map[int64][]string{0: {"open"}, 60: {"open", "recent"}, 20: {"open", "recent", "old"}, 61: {"open"}} {
		got, err := bus.TakenRuns(ctx, db, since)
		if err != nil {
			t.Fatal(err)
		}

		if len(got) != len(wantNames) {
			t.Errorf("since %d: %v, want %v", since, got, wantNames)
		}

		for _, name := range wantNames {
			if !got[ids[name]] {
				t.Errorf("since %d: %v lacks %s", since, got, name)
			}
		}
	}
}

func yes(t *testing.T, ok bool, err error) {
	t.Helper()

	if err != nil || !ok {
		t.Fatalf("transition refused: %v, %v", ok, err)
	}
}

func count(t *testing.T, n int64, err error, want int64) {
	t.Helper()

	if err != nil || n != want {
		t.Fatalf("changed %d rows, %v; want %d", n, err, want)
	}
}

func no(t *testing.T, ok bool, err error) {
	t.Helper()

	if err != nil || ok {
		t.Fatalf("transition went through: %v, %v", ok, err)
	}
}

// closed is the reason, closer and closing time of row id, space-joined.
func closed(t *testing.T, db *sql.DB, id int64) string {
	t.Helper()

	return line(t, db, `SELECT reason || ' ' || closed_by || ' ' || closed_at FROM delivery WHERE id = ?`, id)
}

func TestCloseSetsReasonAndCloser(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()

	add := func(channel, recipient, transport string) int64 {
		id, err := bus.Insert(ctx, db, &bus.Row{At: 1, Channel: channel, Recipient: recipient, Sender: "s", Blocks: bus.TextBlocks("b"),
			Expects: bus.ExpectsAnswer, Transport: transport})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	queued := add(bus.ChannelSession, "K-1", bus.TransportQueued)
	delivered := add(bus.ChannelSession, "chat-K-1", bus.TransportDelivered)
	other := add(bus.ChannelSession, "K-2", bus.TransportQueued)
	runRow := add(bus.ChannelRun, "K-1", bus.TransportQueued)
	read := add(bus.ChannelSession, "K-1", bus.TransportRead)

	n, err := bus.CloseTo(ctx, db, bus.ChannelSession, []string{"K-1", "chat-K-1"}, "gone", "patrol", 9)
	count(t, n, err, 2)

	for id, w := range map[int64]string{queued: "read", delivered: "read", other: "queued", runRow: "queued", read: "read"} {
		want(t, db, id, w, 0)
	}

	for id, w := range map[int64]string{queued: "gone patrol 9", delivered: "gone patrol 9", other: "  0", read: "  0"} {
		if got := closed(t, db, id); got != w {
			t.Errorf("row %d closed %q; want %q", id, got, w)
		}
	}

	n, err = bus.CloseTo(ctx, db, bus.ChannelSession, nil, "gone", "patrol", 9)
	count(t, n, err, 0)

	question := func(item int64, task string) int64 {
		return put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindQuestion, Item: item, Task: task,
			Transport: bus.TransportDelivered})
	}

	itemQ, itemQueued, answered := question(5, ""), put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindQuestion, Item: 5}),
		question(5, "")
	otherItem, taskQ, otherTask := question(6, ""), question(0, "K-1"), question(0, "K-2")
	action := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindAction, Item: 5})

	ok, err := bus.AnswerQuestion(ctx, db, answered, 2)
	yes(t, ok, err)

	n, err = bus.CloseQuestions(ctx, db, bus.Topic{Item: 5}, "closed", "patrol", 9)
	count(t, n, err, 2)
	want(t, db, itemQ, "delivered closed", 0)
	want(t, db, itemQueued, "queued closed", 0)
	want(t, db, answered, "delivered answered", 0)
	want(t, db, otherItem, "delivered open", 0)
	want(t, db, action, "queued open", 0)

	n, err = bus.CloseQuestions(ctx, db, bus.Topic{Task: "K-1"}, "superseded", "K-1", 10)
	count(t, n, err, 1)
	want(t, db, taskQ, "delivered closed", 0)
	want(t, db, otherTask, "delivered open", 0)

	for id, w := range map[int64]string{itemQ: "closed patrol 9", taskQ: "superseded K-1 10", answered: "  0"} {
		if got := closed(t, db, id); got != w {
			t.Errorf("row %d closed %q; want %q", id, got, w)
		}
	}
}

func TestCloseAboutClosesEveryOpenConversation(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	add := func(kind, channel string, item int64) int64 {
		return put(t, db, &bus.Row{At: 1, Channel: channel, Kind: kind, Item: item})
	}

	question, action := add(bus.KindQuestion, bus.ChannelNote, 5), add(bus.KindAction, bus.ChannelNote, 5)
	check := add(bus.KindAction, bus.ChannelRun, 5)
	proposal, instruction := add(bus.KindProposal, bus.ChannelNote, 5), add(bus.KindInstruction, bus.ChannelNote, 5)
	call, other := add(bus.KindQuestion, bus.ChannelCall, 5), add(bus.KindQuestion, bus.ChannelNote, 6)

	n, err := bus.CloseAbout(ctx, db, bus.Topic{Item: 5}, bus.ReasonItemSettled, "patrol", 9)
	count(t, n, err, 3)

	for _, id := range []int64{question, action, check} {
		want(t, db, id, "read closed", 0)

		if got := closed(t, db, id); got != "item settled patrol 9" {
			t.Errorf("row %d closed %q", id, got)
		}
	}

	for _, id := range []int64{proposal, instruction, call, other} {
		want(t, db, id, "queued open", 0)
	}
}

func TestCloseQuestionsLeavesActions(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	question := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindQuestion, Item: 5})
	action := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: bus.KindAction, Item: 5})

	n, err := bus.CloseQuestions(ctx, db, bus.Topic{Item: 5}, "closed", "patrol", 9)
	count(t, n, err, 1)
	want(t, db, question, "queued closed", 0)
	want(t, db, action, "queued open", 0)
}

func TestSessionTransitions(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession})
	want(t, db, id, "queued", 0)

	ok, err := bus.Delivered(ctx, db, id, 5)
	yes(t, ok, err)
	want(t, db, id, "delivered", 0)

	ok, err = bus.Delivered(ctx, db, id, 6)
	no(t, ok, err)

	if err = bus.Requeue(ctx, db, id); err != nil {
		t.Fatal(err)
	}

	want(t, db, id, "queued", 1)

	ok, err = bus.Delivered(ctx, db, id, 7)
	yes(t, ok, err)

	in := bus.SessionInbox{}

	n, err := in.ReadTurn(ctx, db, "r", 8)
	count(t, n, err, 1)
	want(t, db, id, "delivered", 1)

	if _, err = bus.RespondSession(ctx, db, id, "r", &bus.Response{Verdict: bus.VerdictRead, By: "r", At: 8}); err != nil {
		t.Fatal(err)
	}

	want(t, db, id, "read", 1)

	ok, err = in.Ack(ctx, db, id, 9)
	no(t, ok, err)

	var delivered, read int64
	if err = db.QueryRowContext(ctx, `SELECT delivered_at, read_at FROM delivery WHERE id = ?`, id).Scan(&delivered, &read); err != nil ||
		delivered != 7 || read != 8 {
		t.Errorf("delivered_at %d, read_at %d, %v; want 7, 8", delivered, read, err)
	}
}

func TestReplayReadsAQueuedRow(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession})

	note := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote})

	ok, err := bus.SessionInbox{}.Ack(ctx, db, note, 4)
	no(t, ok, err)

	ok, err = bus.SessionInbox{}.Ack(ctx, db, id, 4)
	yes(t, ok, err)
	want(t, db, id, "read", 0)

	var delivered int64
	if err = db.QueryRowContext(ctx, `SELECT delivered_at FROM delivery WHERE id = ?`, id).Scan(&delivered); err != nil || delivered != 4 {
		t.Errorf("delivered_at %d, %v; want 4", delivered, err)
	}

	if err = bus.Requeue(ctx, db, id); err != nil {
		t.Fatal(err)
	}

	want(t, db, id, "queued", 1)
}

// claim hands each of ids to run r at 3.
func claim(ctx context.Context, t *testing.T, db *sql.DB, r int64, ids ...int64) {
	t.Helper()

	for _, id := range ids {
		ok, err := bus.RunInbox{}.Claim(ctx, db, id, r, 3)
		yes(t, ok, err)
	}
}

func TestRequeueRun(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	first, second := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun}), put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun})
	r1 := run(t, db)

	claim(ctx, t, db, r1, first, second)

	if _, err := (bus.RunInbox{}).Release(ctx, db, r1, 4, "run ended timeout"); err != nil {
		t.Fatal(err)
	}

	r2 := run(t, db)
	claim(ctx, t, db, r2, first)

	n, err := bus.RequeueRun(ctx, db, r2)
	count(t, n, err, 1)
	want(t, db, first, "queued", 1)
	want(t, db, second, "queued", 1)

	if got := line(t, db, `SELECT coalesce(taken_by_run, 0) FROM delivery WHERE id = ?`, first); got != "0" {
		t.Errorf("requeued row still taken by run %s", got)
	}

	n, err = bus.RequeueRun(ctx, db, r2)
	count(t, n, err, 0)
}

func TestUnansweredRunMessagesListsTakenOpenCheck(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r1 := run(t, db)
	taken := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Kind: bus.KindAction, TakenByRun: r1, Transport: bus.TransportDelivered})
	closed := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Kind: bus.KindAction, TakenByRun: r1, Transport: bus.TransportDelivered})
	put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Kind: bus.KindAction, NotBefore: bus.Unbound})

	moved, err := bus.AnswerAction(ctx, db, closed, 2)
	yes(t, moved, err)

	got, err := bus.UnansweredRunMessages(ctx, db, 0, 10, bus.UnansweredFilter{Answer: "answer"})
	if err != nil || len(got) != 1 || got[0].ID != taken {
		t.Errorf("unanswered %+v, %v; want only the taken open check %d", got, err, taken)
	}
}

// endRun ends run r with result.
func endRun(t *testing.T, db *sql.DB, r int64, result string) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), `UPDATE area_run SET ended = 5, result = ? WHERE id = ?`, result, r); err != nil {
		t.Fatal(err)
	}
}

func TestUnansweredRunMessagesByExpects(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	clean, answer := run(t, db), run(t, db)
	served := taken(ctx, t, db, answer, &bus.Row{})
	owed := taken(ctx, t, db, clean, &bus.Row{})
	check := taken(ctx, t, db, clean, &bus.Row{Kind: bus.KindAction})

	for _, r := range []int64{clean, answer} {
		for _, e := range []bus.Expects{bus.ExpectsAck, bus.ExpectsNone} {
			taken(ctx, t, db, r, &bus.Row{Expects: e})
			taken(ctx, t, db, r, &bus.Row{Expects: e, Kind: bus.KindReply, ReplyTo: served})
		}
	}

	endRun(t, db, clean, "clean")
	endRun(t, db, answer, "answer")

	got, err := bus.UnansweredRunMessages(ctx, db, 0, 10, bus.UnansweredFilter{Answer: "answer"})
	if err != nil || len(got) != 2 || got[0].ID != owed || got[1].ID != check {
		t.Errorf("unanswered %+v, %v; want the answer row %d and the open check %d", got, err, owed, check)
	}
}

func TestExpectsFromRecipient(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		sender, recipient string
		want              bus.Expects
	}{
		{"keeper", bus.SubscriberUser, bus.ExpectsAck},
		{"chat-agent-x", bus.SubscriberUser, bus.ExpectsAck},
		{"keeper", "guard", bus.ExpectsAnswer},
		{bus.SubscriberUser, "guard", bus.ExpectsAnswer},
		{bus.SubscriberPatrol, "guard", bus.ExpectsAck},
		{bus.SubAuthor, "guard", bus.ExpectsAck},
		{bus.JobAuthor(7), "guard", bus.ExpectsAck},
	} {
		if got := bus.ExpectsFrom(c.sender, c.recipient); got != c.want {
			t.Errorf("ExpectsFrom(%q, %q) = %q; want %q", c.sender, c.recipient, got, c.want)
		}
	}
}

func TestDueCheckAndClaimNotBefore(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	check := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Kind: bus.KindAction, NotBefore: bus.Unbound,
		Blocks: bus.Blocks{Commands: []bus.Command{{Command: "make x"}}}})
	r1 := run(t, db)

	ok, err := bus.RunInbox{}.Claim(ctx, db, check, r1, 1<<40)
	no(t, ok, err)

	if err = bus.DueCheck(ctx, db, check, 100); err != nil {
		t.Fatal(err)
	}

	got, err := bus.MessagesTo(ctx, db, "r", 10, true, 99)
	if err != nil || len(got) != 0 {
		t.Fatalf("messages before not_before: %+v, %v; want none", got, err)
	}

	ok, err = bus.RunInbox{}.Claim(ctx, db, check, r1, 99)
	no(t, ok, err)

	if got, err = bus.MessagesTo(ctx, db, "r", 10, true, 100); err != nil || len(got) != 1 || got[0].Kind != bus.KindAction ||
		got[0].Payload != `{"due":100,"command":"make x","dir":""}` || got[0].Body != "b" {
		t.Fatalf("messages at not_before: %+v, %v; want the check with its payload", got, err)
	}

	ok, err = bus.RunInbox{}.Claim(ctx, db, check, r1, 100)
	yes(t, ok, err)
	want(t, db, check, "delivered open", 0)

	if err = bus.DueCheck(ctx, db, check, 200); err != nil {
		t.Fatal(err)
	}

	want(t, db, check, "queued open", 0)

	if got := line(t, db, `SELECT coalesce(taken_by_run, 0) || ' ' || not_before || ' ' || delivered_at FROM delivery WHERE id = ?`,
		check); got != "0 200 0" {
		t.Errorf("requeued check %q, want %q", got, "0 200 0")
	}

	moved, err := bus.AnswerAction(ctx, db, check, 300)
	yes(t, moved, err)
	want(t, db, check, "read answered", 0)

	if err = bus.DueCheck(ctx, db, check, 400); err != nil {
		t.Fatal(err)
	}

	want(t, db, check, "read answered", 0)

	ok, err = bus.RunInbox{}.Claim(ctx, db, check, r1, 500)
	no(t, ok, err)
}

func TestRunMessageTransport(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	first, second := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun}), put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun})
	r1, r2 := run(t, db), run(t, db)

	claim(ctx, t, db, r1, first)
	want(t, db, first, "delivered", 0)

	if got := line(t, db, `SELECT taken_by_run FROM delivery WHERE id = ?`, first); got != strconv.FormatInt(r1, 10) {
		t.Errorf("taken_by_run %s; want %d", got, r1)
	}

	ok, err := bus.RunInbox{}.Claim(ctx, db, first, r2, 3)
	no(t, ok, err)

	claim(ctx, t, db, r1, second)

	n, err := bus.RunInbox{}.Release(ctx, db, r1, 4, "run 1 ended timeout")
	if err != nil || n != 2 {
		t.Fatalf("released %d, %v", n, err)
	}

	want(t, db, first, "queued", 1)

	claim(ctx, t, db, r2, first)

	n, err = bus.RunInbox{}.Release(ctx, db, r2, 6, "run 2 ended lost")
	if err != nil || n != 0 {
		t.Fatalf("released again %d, %v", n, err)
	}

	want(t, db, first, "failed", 1)

	if got := line(t, db, `SELECT failed_at || ' ' || last_error || ' ' || reason FROM delivery WHERE id = ?`, first); got != "6 run 2 ended lost unanswered" {
		t.Errorf("failed row %q; want its time, error and reason", got)
	}

	r3 := run(t, db)
	third := put(t, db, &bus.Row{At: 2, Channel: bus.ChannelRun})
	claim(ctx, t, db, r3, second, third)

	answer := func(run, id int64) error {
		_, rerr := bus.Respond(ctx, db, id, &bus.Response{Verdict: bus.VerdictAnswered, By: "a", Run: run, At: 7})

		return rerr
	}

	if err = answer(r1, second); !errors.Is(err, bus.ErrNotHeld) {
		t.Fatalf("answered for another run: %v", err)
	}

	if err = answer(r3, first); !errors.Is(err, bus.ErrNotHeld) {
		t.Fatalf("answered a row the run does not hold: %v", err)
	}

	if err = answer(r3, second); err != nil {
		t.Fatalf("answered: %v", err)
	}

	if err = answer(r3, second); !errors.Is(err, bus.ErrNotHeld) {
		t.Fatalf("answered a read row: %v", err)
	}

	want(t, db, second, "read", 1)
	want(t, db, third, "delivered", 0)

	if got := line(t, db, `SELECT answered_at || ' ' || read_at FROM delivery WHERE id = ?`, second); got != "7 7" {
		t.Errorf("answered row %q; want answered and read at 7", got)
	}

	n, err = bus.RunInbox{}.Settle(ctx, db, r3, 8)
	count(t, n, err, 1)
	want(t, db, third, "queued", 1)

	n, err = bus.RunInbox{}.Settle(ctx, db, r3, 9)
	count(t, n, err, 0)
}

// taken is a run-channel message from sender "s" that run r holds delivered.
func taken(ctx context.Context, t *testing.T, db *sql.DB, r int64, row *bus.Row) int64 {
	t.Helper()

	row.Channel, row.At = bus.ChannelRun, 1
	id := put(t, db, row)
	claim(ctx, t, db, r, id)

	return id
}

func TestRespondVerdicts(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)
	res := func(id int64, verdict, text, to string) int64 {
		t.Helper()

		forward, err := bus.Respond(ctx, db, id, &bus.Response{Verdict: verdict, Text: text, By: "a", To: to, Channel: bus.ChannelRun, Run: r, At: 9})
		if err != nil {
			t.Fatal(err)
		}

		return forward
	}
	end := func(id int64) string {
		return line(t, db, `SELECT transport || ' ' || answered_at || ' ' || closed_at || ' ' || closed_by || ' [' || reason || '] ' || cause_delivery
			FROM delivery WHERE id = ?`, id)
	}
	reply := func(id int64) string {
		return line(t, db, `SELECT coalesce(group_concat(recipient || ' ' || sender || ' ' || body || ' ' || payload || ' ' || transport || ' ' || about_run), '')
			FROM delivery WHERE kind = 'reply' AND reply_to = ?`, id)
	}

	answered := taken(ctx, t, db, r, &bus.Row{})
	res(answered, bus.VerdictAnswered, "yes", "")

	if got := end(answered); got != "read 9 0  [] 0" {
		t.Errorf("answered row %q", got)
	}

	if got, w := reply(answered), "s a yes {} read "+strconv.FormatInt(r, 10); got != w {
		t.Errorf("answered reply %q; want %q", got, w)
	}

	refused := taken(ctx, t, db, r, &bus.Row{})
	res(refused, bus.VerdictRefused, "not mine", "")

	if got := end(refused); got != "read 0 9 a [refused: not mine] 0" {
		t.Errorf("refused row %q", got)
	}

	if got, w := reply(refused), "s a not mine "+`{"verdict":"refused"}`+" read "+strconv.FormatInt(r, 10); got != w {
		t.Errorf("refused reply %q; want %q", got, w)
	}

	stale := taken(ctx, t, db, r, &bus.Row{})
	res(stale, bus.VerdictClosed, "stale", "")

	if got := end(stale); got != "read 0 9 a [closed: stale] 0" {
		t.Errorf("closed row %q", got)
	}

	if got := reply(stale); got != "" {
		t.Errorf("closed row sent a reply %q", got)
	}

	fwd := taken(ctx, t, db, r, &bus.Row{Task: "K-1", Ref: "x", Item: 4})
	forward := res(fwd, bus.VerdictForwarded, "see this", "b")

	if got := end(fwd); got != "read 0 9 a [forwarded: b] 0" {
		t.Errorf("forwarded row %q", got)
	}

	if got, w := end(forward), "queued 0 0  [] "+strconv.FormatInt(fwd, 10); got != w {
		t.Errorf("forward row %q; want %q", got, w)
	}

	got := line(t, db, `SELECT channel || ' ' || recipient || ' ' || sender || ' ' || replace(body, char(10), '|') || ' ' || task || ' ' || ref || ' ' || item
		FROM delivery WHERE id = ?`, forward)
	if w := "run b s b||a: see this K-1 x 4"; got != w {
		t.Errorf("forward content %q; want %q", got, w)
	}

	if got := reply(fwd); got != "" {
		t.Errorf("forward sent a reply %q", got)
	}
}

func TestRespondReplyToUserDelivered(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)

	for verdict, text := range map[string]string{bus.VerdictAnswered: "yes", bus.VerdictRefused: "no"} {
		held := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "a", Sender: bus.SubscriberUser, Task: "K-1", Item: 7, At: 1})
		claim(ctx, t, db, r, held)

		_, err := bus.Respond(ctx, db, held, &bus.Response{Verdict: verdict, Text: text, By: "a", Channel: bus.ChannelRun, Run: r, At: 9})
		if err != nil {
			t.Fatal(err)
		}

		id, err := bus.ReplyOf(ctx, db, held)
		if err != nil || id == 0 {
			t.Fatalf("%s: reply %d, %v", verdict, id, err)
		}

		want(t, db, id, "delivered", 0)

		if got := line(t, db, `SELECT task || ' ' || item FROM delivery WHERE id = ?`, id); got != "K-1 7" {
			t.Errorf("%s reply is about %q; want the held row's task and item", verdict, got)
		}
	}

	toUser, err := bus.ToUser(ctx, db)
	if err != nil || len(toUser) != 2 || toUser[0].Kind != bus.KindReply || toUser[1].Kind != bus.KindReply {
		t.Errorf("to the user %+v, %v; want both replies", toUser, err)
	}

	msgs, err := bus.UserMessages(ctx, db, "a", 0, 10)
	if err != nil || len(msgs) != 2 {
		t.Errorf("messages to the user %+v, %v; want both replies", msgs, err)
	}
}

func TestRespondReplyToAgentDelivered(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)

	for _, c := range []struct {
		verdict   string
		reads     bool
		transport string
	}{
		{bus.VerdictAnswered, true, "delivered"},
		{bus.VerdictRefused, true, "delivered"},
		{bus.VerdictAnswered, false, "read"},
		{bus.VerdictRefused, false, "read"},
	} {
		held := taken(ctx, t, db, r, &bus.Row{})

		_, err := bus.Respond(ctx, db, held, &bus.Response{Verdict: c.verdict, Text: "yes", By: "a", Channel: bus.ChannelRun, Run: r,
			At: 9, SenderReads: c.reads})
		if err != nil {
			t.Fatal(err)
		}

		id, err := bus.ReplyOf(ctx, db, held)
		if err != nil || id == 0 {
			t.Fatalf("reply %d, %v", id, err)
		}

		want(t, db, id, c.transport, 0)

		if got := line(t, db, `SELECT expects || ' ' || recipient || ' ' || coalesce(taken_by_run, 0) FROM delivery WHERE id = ?`, id); got != "ack s 0" {
			t.Errorf("%s reply, sender reads %v: %q; want an untaken ack to the sender", c.verdict, c.reads, got)
		}
	}

	if toUser, err := bus.ToUser(ctx, db); err != nil || len(toUser) != 0 {
		t.Errorf("to the user %+v, %v; want none", toUser, err)
	}
}

func TestRespondWakeReplyToSelf(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)

	for _, verdict := range []string{bus.VerdictAnswered, bus.VerdictRefused} {
		ack := taken(ctx, t, db, r, &bus.Row{CauseSubscription: 3, Expects: bus.ExpectsAck})

		_, err := bus.Respond(ctx, db, ack, &bus.Response{Verdict: verdict, Text: "noted", By: "keeper", Channel: bus.ChannelRun, Run: r, At: 9})
		if !errors.Is(err, bus.ErrVerdict) {
			t.Errorf("%s on a wake that expects an ack: %v; want ErrVerdict", verdict, err)
		}

		held := taken(ctx, t, db, r, &bus.Row{CauseSubscription: 3, Expects: bus.ExpectsAnswer})

		_, err = bus.Respond(ctx, db, held, &bus.Response{Verdict: verdict, Text: "noted", By: "keeper", Channel: bus.ChannelRun, Run: r,
			At: 9, SenderReads: true})
		if err != nil {
			t.Fatal(err)
		}

		id, err := bus.ReplyOf(ctx, db, held)
		if err != nil || id == 0 {
			t.Fatalf("%s: reply %d, %v", verdict, id, err)
		}

		want(t, db, id, "read", 0)

		if got := line(t, db, `SELECT channel || ' ' || sender || '>' || recipient || ' ' || expects FROM delivery WHERE id = ?`, id); got != "run keeper>keeper none" {
			t.Errorf("%s reply %q; want the run's own agent, expecting none", verdict, got)
		}
	}

	if got := line(t, db, `SELECT count(*) FROM delivery WHERE kind = 'reply' AND recipient <> 'keeper' AND id > ?`, 0); got != "0" {
		t.Errorf("%s replies went to the wake's sender", got)
	}
}

func TestRespondAnswerChecked(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)
	q := bus.Blocks{Question: &bus.QuestionBlock{Text: "which?", Options: []bus.Option{{Key: "a", Label: "A"}, {Key: "b", Label: "B"}}}}

	for name, option := range map[string]string{"no option": "", "foreign key": "c"} {
		held := taken(ctx, t, db, r, &bus.Row{Expects: bus.ExpectsAnswer, Blocks: q})

		_, err := bus.Respond(ctx, db, held, &bus.Response{Verdict: bus.VerdictAnswered, Option: option, By: "a", Run: r, At: 9})
		if !errors.Is(err, bus.ErrAnswer) {
			t.Errorf("%s: %v; want ErrAnswer", name, err)
		}

		want(t, db, held, "delivered", 0)
	}

	held := taken(ctx, t, db, r, &bus.Row{Expects: bus.ExpectsAnswer, Blocks: q})

	_, err := bus.Respond(ctx, db, held, &bus.Response{Verdict: bus.VerdictAnswered, Option: "b", By: "a", Run: r, At: 9})
	if err != nil {
		t.Fatal(err)
	}

	id, err := bus.ReplyOf(ctx, db, held)
	if err != nil || id == 0 {
		t.Fatalf("reply %d, %v", id, err)
	}

	if got := line(t, db, `SELECT blocks ->> '$.answer.option' FROM delivery WHERE id = ?`, id); got != "b" {
		t.Errorf("reply option %q; want b", got)
	}

	free := bus.Blocks{Question: &bus.QuestionBlock{Text: "why?", Free: true}}
	held = taken(ctx, t, db, r, &bus.Row{Expects: bus.ExpectsAnswer, Blocks: free})

	_, err = bus.Respond(ctx, db, held, &bus.Response{Verdict: bus.VerdictAnswered, By: "a", Run: r, At: 9})
	if !errors.Is(err, bus.ErrAnswer) {
		t.Errorf("empty text to a free question: %v; want ErrAnswer", err)
	}
}

func TestRespondAckOnlyRead(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)

	for _, verdict := range []string{bus.VerdictAnswered, bus.VerdictRefused, bus.VerdictClosed} {
		held := taken(ctx, t, db, r, &bus.Row{Expects: bus.ExpectsAck})

		_, err := bus.Respond(ctx, db, held, &bus.Response{Verdict: verdict, Text: "x", By: "a", Run: r, At: 9})
		if !errors.Is(err, bus.ErrVerdict) {
			t.Errorf("%s on an ack: %v; want ErrVerdict", verdict, err)
		}

		want(t, db, held, "delivered", 0)
	}

	held := taken(ctx, t, db, r, &bus.Row{Expects: bus.ExpectsAck})

	if _, err := bus.Respond(ctx, db, held, &bus.Response{Verdict: bus.VerdictRead, By: "a", Run: r, At: 9}); err != nil {
		t.Fatal(err)
	}

	want(t, db, held, "read", 0)
}

func TestRespondRefusesForwardLoop(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r := run(t, db)
	forward := func(id int64, to string) error {
		_, err := bus.Respond(ctx, db, id, &bus.Response{Verdict: bus.VerdictForwarded, By: "a", To: to, Channel: bus.ChannelRun, Run: r, At: 9})

		return err
	}

	self := taken(ctx, t, db, r, &bus.Row{})
	if err := forward(self, "a"); !errors.Is(err, bus.ErrForward) {
		t.Fatalf("forward to the agent itself: %v", err)
	}

	want(t, db, self, "delivered", 0)

	origin := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun})
	again := taken(ctx, t, db, r, &bus.Row{CauseDelivery: origin})

	if err := forward(again, "b"); !errors.Is(err, bus.ErrForward) {
		t.Fatalf("forward of a forward: %v", err)
	}

	want(t, db, again, "delivered", 0)

	if n := line(t, db, `SELECT count(*) FROM delivery WHERE cause_delivery = ?`, again); n != "0" {
		t.Errorf("a refused forward queued %s rows", n)
	}
}

func TestNoteBelongsToNoSessionOrRun(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Transport: bus.TransportDelivered})
	want(t, db, id, "delivered", 0)

	ok, err := bus.SessionInbox{}.Ack(ctx, db, id, 3)
	no(t, ok, err)

	ok, err = bus.RunInbox{}.Claim(ctx, db, id, run(t, db), 4)
	no(t, ok, err)
	want(t, db, id, "delivered", 0)
}

func TestReadAndAckRead(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	first := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})
	second := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})
	queued := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession})
	note := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Transport: bus.TransportDelivered})

	other, err := bus.Insert(ctx, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: "o", Sender: "s", Blocks: bus.TextBlocks("b"),
		Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered})
	if err != nil {
		t.Fatal(err)
	}

	in := bus.SessionInbox{}

	n, err := in.ReadTurn(ctx, db, "r", 5)
	if err != nil || n != 2 {
		t.Fatalf("read %d, %v; want the two delivered rows", n, err)
	}

	late := put(t, db, &bus.Row{At: 2, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})

	for _, id := range []int64{first, second} {
		if _, err = bus.RespondSession(ctx, db, id, "r", &bus.Response{Verdict: bus.VerdictRead, By: "r", At: 6}); err != nil {
			t.Fatal(err)
		}
	}

	want(t, db, first, "read", 0)
	want(t, db, second, "read", 0)
	want(t, db, late, "delivered", 0)
	want(t, db, queued, "queued", 0)
	want(t, db, note, "delivered", 0)
	want(t, db, other, "delivered", 0)

	ok, err := in.ReadOne(ctx, db, note, 7)
	no(t, ok, err)

	ok, err = in.ReadOne(ctx, db, first, 7)
	no(t, ok, err)

	ok, err = in.ReadOne(ctx, db, queued, 7)
	yes(t, ok, err)
	want(t, db, queued, "delivered", 0)

	if err = in.Reopen(ctx, db, "r", 3); err != nil {
		t.Fatal(err)
	}

	want(t, db, queued, "queued", 0)
	want(t, db, late, "queued", 0)
	want(t, db, first, "read", 0)
	want(t, db, note, "delivered", 0)
	want(t, db, other, "delivered", 0)

	if err = bus.Attempted(ctx, db, []int64{queued, late}, 99); err != nil {
		t.Fatal(err)
	}

	want(t, db, queued, "queued", 1)
	want(t, db, late, "queued", 1)
	want(t, db, other, "delivered", 0)

	var timeout int64
	if err = db.QueryRowContext(ctx, `SELECT timeout_at FROM delivery WHERE id = ?`, late).Scan(&timeout); err != nil || timeout != 99 {
		t.Errorf("timeout_at %d, %v; want 99", timeout, err)
	}
}

func TestInsertSubjectColumns(t *testing.T) {
	t.Parallel()

	db := open(t)
	full := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Kind: "question", Item: 3, Task: "K-1", AboutRun: 7, Ref: "proposal:2"})
	plain := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote})

	type shape struct {
		kind, task, ref string
		item, about     int64
	}

	read := func(id int64) (s shape) {
		t.Helper()

		err := db.QueryRowContext(t.Context(), `SELECT kind, item, task, about_run, ref FROM delivery WHERE id = ?`, id).
			Scan(&s.kind, &s.item, &s.task, &s.about, &s.ref)
		if err != nil {
			t.Fatal(err)
		}

		return s
	}

	if got, want := read(full), (shape{"question", "K-1", "proposal:2", 3, 7}); got != want {
		t.Errorf("full row %+v; want %+v", got, want)
	}

	if got, want := read(plain), (shape{kind: "message"}); got != want {
		t.Errorf("plain row %+v; want %+v", got, want)
	}
}

func TestAnswerRef(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	id := put(t, db, &bus.Row{Channel: bus.ChannelNote, Kind: bus.KindProposal, Ref: "proposal:1", Transport: bus.TransportRead})
	reply := put(t, db, &bus.Row{Channel: bus.ChannelNote, Kind: bus.KindReply, Ref: "proposal:1", Transport: bus.TransportRead})

	got, err := bus.AnswerRef(ctx, db, "proposal:1", 5)
	if err != nil || got != id {
		t.Fatalf("open row: %d, %v; want %d", got, err, id)
	}

	want(t, db, id, "read answered", 0)
	want(t, db, reply, "read", 0)

	for _, ref := range []string{"proposal:1", "proposal:2"} {
		if got, err = bus.AnswerRef(ctx, db, ref, 6); err != nil || got != 0 {
			t.Errorf("%s: %d, %v; want 0", ref, got, err)
		}
	}
}

func TestPruneKeeps(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	const old = 100

	note := func(kind, ref, transport string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "keeper", Kind: kind, Ref: ref,
			Transport: transport, At: old})
	}
	run := func(transport string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Sender: "user", Transport: transport, At: old})
	}

	root := run(bus.TransportRead)
	answeredIns := note(bus.KindInstruction, "instruction:2", bus.TransportRead)

	if _, err := db.ExecContext(ctx, `INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (3, 1, 1, 'bug', 'user', 'T', 'working')`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	decision := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "keeper", Kind: bus.KindAction,
		Transport: bus.TransportDelivered, At: old, Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "which?"}}})

	keep := []int64{
		decision,
		ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Kind: bus.KindReply, ReplyTo: decision,
			Transport: bus.TransportRead, At: old}),
		note(bus.KindProposal, "proposal:1", bus.TransportRead),
		note(bus.KindInstruction, "instruction:1", bus.TransportRead),
		note(bus.KindQuestion, "", bus.TransportDelivered),
		note(bus.KindAction, "", bus.TransportDelivered),
		run(bus.TransportDelivered),
		run(bus.TransportQueued),
		root,
		answeredIns,
		ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Transport: bus.TransportRead, Item: 3, At: old}),
		ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Transport: bus.TransportRead, Task: "K-1", At: old}),
		ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Kind: bus.KindReply, ReplyTo: root, At: old}),
		ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Transport: bus.TransportRead, At: old + 200000}),
	}

	answeredAction := note(bus.KindAction, "", bus.TransportDelivered)
	closedQ := note(bus.KindQuestion, "", bus.TransportDelivered)
	failedMsg := run(bus.TransportFailed)
	cancelled := run(bus.TransportFailed)
	session := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Transport: bus.TransportRead, At: old})
	goneItem := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Transport: bus.TransportRead, Item: 4, At: old})
	goneTask := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Transport: bus.TransportRead, Task: "K-9", At: old})
	gone := []int64{answeredAction, closedQ, failedMsg, cancelled, session, run(bus.TransportRead), goneItem, goneTask}

	if _, err := bus.AnswerRef(ctx, db, "instruction:2", old+1); err != nil {
		t.Fatal(err)
	}

	for _, id := range []int64{answeredAction, decision} {
		if ok, err := bus.AnswerAction(ctx, db, id, old+1); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}

	if _, err := db.ExecContext(ctx, `UPDATE delivery SET conversation = 'closed', reason = 'gone' WHERE id = ?`, closedQ); err != nil {
		t.Fatal(err)
	}

	ok, err := bus.Cancel(ctx, db, cancelled, "user", old+1)
	yes(t, ok, err)

	before := int64(old + 100000)

	if n, serr := bus.Stale(ctx, db, before, before); serr != nil || n != int64(len(gone)) {
		t.Fatalf("stale: %d, %v; want %d", n, serr, len(gone))
	}

	if n, perr := bus.Prune(ctx, db, before, before); perr != nil || n != int64(len(gone)) {
		t.Fatalf("pruned: %d, %v; want %d", n, perr, len(gone))
	}

	for _, id := range keep {
		if got := line(t, db, `SELECT count(*) FROM delivery WHERE id = ?`, id); got != "1" {
			t.Errorf("row %d pruned; want it kept", id)
		}
	}

	for _, id := range gone {
		if got := line(t, db, `SELECT count(*) FROM delivery WHERE id = ?`, id); got != "0" {
			t.Errorf("row %d kept; want it pruned", id)
		}
	}
}

func TestDeleteOfTaskKeepsUnreadPatrolMessage(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	row := func(sender, transport string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "foreman", Sender: sender, Transport: transport, Task: "K-1", At: 100})
	}

	queued, delivered := row(bus.SubscriberPatrol, bus.TransportQueued), row(bus.SubscriberPatrol, bus.TransportDelivered)
	read, other := row(bus.SubscriberPatrol, bus.TransportRead), row("foreman", bus.TransportQueued)

	if err := bus.DeleteOfTask(ctx, db, "K-1"); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]string{queued: "1", delivered: "1", read: "0", other: "0"} {
		if got := line(t, db, `SELECT count(*) FROM delivery WHERE id = ?`, id); got != want {
			t.Errorf("row %d: %s rows left, want %s", id, got, want)
		}
	}
}

func TestQueuedFromKeysOnTopic(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "steward", Sender: bus.SubscriberPatrol, Item: 3, At: 100,
		Blocks: bus.TextBlocks("same")})

	for about, want := range map[bus.Topic]bool{{Item: 3}: true, {Item: 4}: false, {}: false, {Item: 3, Task: "K-1"}: false} {
		got, err := bus.QueuedFrom(ctx, db, "steward", bus.SubscriberPatrol, "same", about)
		if err != nil || got != want {
			t.Errorf("queued about %+v: %v, %v; want %v", about, got, err, want)
		}
	}
}

func TestPruneBoundsSettledAndFailedApart(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	row := func(transport string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Sender: "user", Transport: transport, At: 500})
	}

	settled, cancelled := row(bus.TransportRead), row(bus.TransportFailed)
	row(bus.TransportFailed)

	ok, err := bus.Cancel(ctx, db, cancelled, "user", 500)
	yes(t, ok, err)

	if n, serr := bus.Stale(ctx, db, 400, 600); serr != nil || n != 2 {
		t.Fatalf("stale with a later failed bound: %d, %v; want the failed and the cancelled row", n, serr)
	}

	n, err := bus.Prune(ctx, db, 400, 600)
	count(t, n, err, 2)

	var left string
	if err = db.QueryRowContext(ctx, `SELECT group_concat(id) FROM delivery`).Scan(&left); err != nil || left != strconv.FormatInt(settled, 10) {
		t.Errorf("rows left %q, %v; want the settled row %d", left, err, settled)
	}

	n, err = bus.Prune(ctx, db, 600, 400)
	count(t, n, err, 1)
}

func TestRetryAndCancelDelivery(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	failedRow := func(kind string) int64 {
		id := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Sender: "user", Kind: kind, Transport: bus.TransportFailed, At: 1})
		if _, err := db.ExecContext(ctx, `UPDATE delivery SET attempts = 3, failed_at = 5, last_error = 'boom', reason = 'attempts'
			WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}

		return id
	}

	retried, cancelled, asked := failedRow(bus.KindMessage), failedRow(bus.KindMessage), failedRow(bus.KindQuestion)
	queued := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: 1})

	rows, err := bus.FailedRows(ctx, db)
	if err != nil || len(rows) != 3 || rows[0].ID != retried || rows[0].LastError != "boom" || rows[0].FailedAt != 5 || rows[0].Attempts != 3 {
		t.Fatalf("failed rows %+v, %v; want the three failed ones, oldest first", rows, err)
	}

	ok, err := bus.Retry(ctx, db, retried)
	yes(t, ok, err)
	want(t, db, retried, "queued", 0)

	if got := line(t, db, `SELECT last_error || '|' || reason || '|' || failed_at FROM delivery WHERE id = ?`, retried); got != "||0" {
		t.Errorf("retried row keeps %q; want its failure cleared", got)
	}

	ok, err = bus.Retry(ctx, db, retried)
	no(t, ok, err)

	ok, err = bus.Retry(ctx, db, queued)
	no(t, ok, err)

	ok, err = bus.Cancel(ctx, db, cancelled, "user", 9)
	yes(t, ok, err)
	want(t, db, cancelled, "read", 3)

	if got := line(t, db, `SELECT reason || ' ' || closed_by || ' ' || closed_at FROM delivery WHERE id = ?`, cancelled); got != "cancelled user 9" {
		t.Errorf("cancelled row is %q; want reason, closer and time", got)
	}

	ok, err = bus.Cancel(ctx, db, asked, "user", 9)
	yes(t, ok, err)
	want(t, db, asked, "read closed", 3)

	ok, err = bus.Cancel(ctx, db, cancelled, "user", 10)
	no(t, ok, err)

	if rows, err = bus.FailedRows(ctx, db); err != nil || len(rows) != 0 {
		t.Errorf("failed rows %+v, %v; want none", rows, err)
	}
}

func TestCancelOpenRow(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	queued := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: 1})
	asked := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "keeper", Kind: bus.KindQuestion, At: 1})
	toUser := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Kind: bus.KindQuestion, At: 1})
	message := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", At: 1})
	proposal := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Kind: bus.KindProposal, At: 1})
	instruction := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Kind: bus.KindInstruction, At: 1,
		Transport: bus.TransportFailed})

	ok, err := bus.Cancel(ctx, db, queued, "user", 9)
	yes(t, ok, err)
	want(t, db, queued, "read", 0)

	if got := closed(t, db, queued); got != "cancelled user 9" {
		t.Errorf("cancelled row is %q; want reason, closer and time", got)
	}

	ok, err = bus.Cancel(ctx, db, asked, "user", 9)
	yes(t, ok, err)
	want(t, db, asked, "read closed", 0)

	for _, id := range []int64{toUser, message, proposal, instruction, queued} {
		ok, err = bus.Cancel(ctx, db, id, "user", 10)
		no(t, ok, err)
	}
}

func TestAnswerReadsUserRows(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	add := func(to, kind, task string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: to, Kind: kind, Task: task, Transport: bus.TransportDelivered, At: 1})
	}

	question, taskQuestion, action := add("user", bus.KindQuestion, ""), add("user", bus.KindQuestion, "K-1"), add("user", bus.KindAction, "")
	closedQuestion, agentQuestion := add("user", bus.KindQuestion, "K-2"), add("keeper", bus.KindQuestion, "")

	ok, err := bus.AnswerQuestion(ctx, db, question, 5)
	yes(t, ok, err)

	ok, err = bus.AnswerTaskQuestion(ctx, db, taskQuestion, 6)
	yes(t, ok, err)

	ok, err = bus.AnswerAction(ctx, db, action, 7)
	yes(t, ok, err)

	n, err := bus.CloseQuestions(ctx, db, bus.Topic{Task: "K-2"}, "closed", "patrol", 8)
	count(t, n, err, 1)

	ok, err = bus.AnswerQuestion(ctx, db, agentQuestion, 9)
	yes(t, ok, err)

	for id, w := range map[int64]string{question: "read answered", taskQuestion: "read answered", action: "read answered",
		closedQuestion: "read closed", agentQuestion: "delivered answered"} {
		want(t, db, id, w, 0)
	}

	for id, w := range map[int64]string{question: "5", taskQuestion: "6", action: "7", closedQuestion: "8", agentQuestion: "0"} {
		if got := line(t, db, `SELECT read_at FROM delivery WHERE id = ?`, id); got != w {
			t.Errorf("row %d read_at %q; want %q", id, got, w)
		}
	}
}

func TestToUserListsOpenMessages(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	res, err := db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started) VALUES ('designer', 'chat', 1)`)
	if err != nil {
		t.Fatal(err)
	}

	runID, _ := res.LastInsertId()

	open := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "chat-agent-designer", AboutRun: runID,
		Transport: bus.TransportDelivered, At: 1})
	queued := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "patrol", At: 2})
	read := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "patrol", Transport: bus.TransportRead, At: 3})
	toAgent := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Sender: "patrol", Transport: bus.TransportDelivered, At: 4})

	got, err := bus.ToUser(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || got[0].ID != open || got[0].Sender != "designer" || got[1].ID != queued || got[1].Sender != "patrol" {
		t.Fatalf("to the user %+v; want the delivered message from designer and the queued one from patrol, not %d or %d", got, read, toAgent)
	}

	n, err := bus.UserInbox{}.Read(ctx, db, []int64{open}, 5)
	count(t, n, err, 1)

	if got, err = bus.ToUser(ctx, db); err != nil || len(got) != 1 || got[0].ID != queued {
		t.Errorf("to the user after Read %+v, %v; want only %d", got, err, queued)
	}
}

func TestToUserByExpects(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	to := func(kind string, expects bus.Expects, transport string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "keeper", Kind: kind, Expects: expects,
			Transport: transport, At: 1})
	}

	listed := make([]int64, 0, 2+len(bus.ConversationKinds()))
	listed = append(listed, to(bus.KindMessage, bus.ExpectsAck, bus.TransportDelivered),
		to(bus.KindReply, bus.ExpectsAck, bus.TransportQueued))

	for _, k := range bus.ConversationKinds() {
		listed = append(listed, to(k, bus.ExpectsAnswer, bus.TransportDelivered))
	}

	read := to(bus.KindMessage, bus.ExpectsAck, bus.TransportRead)
	answered := to(bus.KindQuestion, bus.ExpectsAnswer, bus.TransportDelivered)

	if ok, err := bus.AnswerQuestion(ctx, db, answered, 2); err != nil || !ok {
		t.Fatal(ok, err)
	}

	got, err := bus.ToUser(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, len(got))
	for i := range got {
		ids[i] = got[i].ID
	}

	if !slices.Equal(ids, listed) {
		t.Errorf("to the user %v; want %v, not %d or %d", ids, listed, read, answered)
	}

	sum := int64(0)
	for _, id := range listed {
		sum += id
	}

	if got, w := line(t, db, bus.MovesStamp+` AND id > ?`, 0), strconv.Itoa(len(listed))+":"+strconv.FormatInt(slices.Max(listed), 10)+":"+
		strconv.FormatInt(sum, 10); got != w {
		t.Errorf("MovesStamp %q; want %q", got, w)
	}
}

func TestToUserHoldsAnActionUntilItsNotBefore(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	ask := func(notBefore int64) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "keeper", Kind: bus.KindAction,
			Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, At: 1, NotBefore: notBefore})
	}

	later, due := ask(time.Now().Unix()+3600), ask(time.Now().Unix()-3600)

	got, err := bus.ToUser(ctx, db)
	if err != nil || len(got) != 1 || got[0].ID != due {
		t.Fatalf("to the user %+v, %v; want only the due %d, not %d", got, err, due, later)
	}

	if got, w := line(t, db, bus.MovesStamp+` AND id > ?`, 0), "1:"+strconv.FormatInt(due, 10)+":"+strconv.FormatInt(due, 10); got != w {
		t.Errorf("MovesStamp %q; want %q", got, w)
	}

	if _, err = db.ExecContext(ctx, `UPDATE delivery SET not_before = 0 WHERE id = ?`, later); err != nil {
		t.Fatal(err)
	}

	if got, err = bus.ToUser(ctx, db); err != nil || len(got) != 2 {
		t.Errorf("to the user %+v, %v; want both once due", got, err)
	}
}

func TestFirstMessage(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	now := time.Now().Unix()
	send := func(to string, notBefore int64) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: to, Sender: "user", Kind: bus.KindMessage,
			Transport: bus.TransportQueued, At: 1, NotBefore: notBefore})
	}

	send("other", 0)
	send("keeper", now+3600)
	first := send("keeper", 0)
	send("keeper", 0)

	got, err := bus.FirstMessage(ctx, db, "keeper", now)
	if err != nil || got != first {
		t.Errorf("first message %d, %v; want %d", got, err, first)
	}

	if got, err = bus.FirstMessage(ctx, db, "nobody", now); err != nil || got != 0 {
		t.Errorf("first message of an agent without any %d, %v; want 0", got, err)
	}
}

func TestDeleteRefusesOpenRow(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	row := func(r *bus.Row) int64 {
		r.Channel, r.Recipient, r.At = bus.ChannelRun, "keeper", 1

		return ins(t, db, r)
	}

	settled, failed := row(&bus.Row{Transport: bus.TransportRead}), row(&bus.Row{Transport: bus.TransportFailed})
	cancelled := row(&bus.Row{})
	open, asked := row(&bus.Row{}), row(&bus.Row{Kind: bus.KindQuestion})
	target := row(&bus.Row{Transport: bus.TransportRead})
	row(&bus.Row{Kind: bus.KindReply, ReplyTo: target})
	instruction := row(&bus.Row{Kind: bus.KindInstruction, Transport: bus.TransportRead})

	ok, err := bus.Cancel(ctx, db, cancelled, "user", 9)
	yes(t, ok, err)

	for _, id := range []int64{settled, failed, cancelled} {
		ok, err = bus.Delete(ctx, db, id)
		yes(t, ok, err)
	}

	for _, id := range []int64{open, asked, target, instruction} {
		ok, err = bus.Delete(ctx, db, id)
		no(t, ok, err)
	}

	ok, err = bus.Delete(ctx, db, settled)
	no(t, ok, err)
}

func TestListDeliveriesWindowAndFilters(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `INSERT INTO event (seq, at, kind, actor, item, task) VALUES (900, 5, 'job.failed', 'patrol', 7, 'K-1')`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO item (id, created, updated, kind, category, origin, repo, title) VALUES (7, 1, 1, 'review', '', 'user', 'r', 't')`); err != nil {
		t.Fatal(err)
	}

	open := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: 10, CauseEvent: 900})
	fresh := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: 5000, Transport: bus.TransportRead, CauseSubscription: 3})
	old := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: 10, Transport: bus.TransportRead})
	failed := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: 6000, Transport: bus.TransportFailed, CauseDelivery: old})
	itemAsk := ins(t, db, &bus.Row{Channel: bus.ChannelItem, Recipient: "user", Kind: bus.KindQuestion, Item: 4, At: 6000})

	ids := func(f bus.DeliveryFilter) []int64 {
		list, err := bus.ListDeliveries(ctx, db, f)
		if err != nil {
			t.Fatal(err)
		}

		out := make([]int64, len(list))
		for i := range list {
			out[i] = list[i].ID
		}

		return out
	}

	if got := ids(bus.DeliveryFilter{}); !slices.Equal(got, []int64{open}) {
		t.Errorf("open only %v, want %d", got, open)
	}

	if got := ids(bus.DeliveryFilter{SettledSince: 1000}); !slices.Equal(got, []int64{open, fresh, failed}) {
		t.Errorf("window %v, want the open, fresh and failed rows without %d or the item's question %d", got, old, itemAsk)
	}

	if got := ids(bus.DeliveryFilter{SettledSince: 1000, State: bus.TransportFailed}); !slices.Equal(got, []int64{failed}) {
		t.Errorf("failed state %v, want %d", got, failed)
	}

	if got := ids(bus.DeliveryFilter{SettledSince: 1000, State: bus.TransportRead, Kind: bus.KindMessage}); !slices.Equal(got, []int64{fresh}) {
		t.Errorf("read messages %v, want %d", got, fresh)
	}

	if got := ids(bus.DeliveryFilter{SettledSince: 1000, Kind: bus.KindAction}); len(got) != 0 {
		t.Errorf("action kind %v, want none", got)
	}

	list, err := bus.ListDeliveries(ctx, db, bus.DeliveryFilter{SettledSince: 1000})
	if err != nil {
		t.Fatal(err)
	}

	if e := list[0]; e.CauseEvent != 900 || e.EventKind != "job.failed" || e.EventItem != 7 || e.EventItemKind != "review" || e.EventTask != "K-1" {
		t.Errorf("open row cause %+v, want event 900 read back", e)
	}

	if list[1].CauseSubscription != 3 || list[2].CauseDelivery != old {
		t.Errorf("causes %d, %d; want subscription 3 and delivery %d", list[1].CauseSubscription, list[2].CauseDelivery, old)
	}
}

func TestReopenSkipsSpentRows(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	fresh := put(t, db, &bus.Row{Channel: bus.ChannelSession, Transport: bus.TransportDelivered, At: 1})
	spent := put(t, db, &bus.Row{Channel: bus.ChannelSession, Transport: bus.TransportDelivered, At: 1})

	for range 3 {
		if err := bus.Attempted(ctx, db, []int64{spent}, 9); err != nil {
			t.Fatal(err)
		}
	}

	if err := (bus.SessionInbox{}).Reopen(ctx, db, "r", 3); err != nil {
		t.Fatal(err)
	}

	want(t, db, fresh, "queued", 0)
	want(t, db, spent, "delivered", 3)
}

// ins writes r as it is, its recipient and sender kept.
func ins(t *testing.T, db *sql.DB, r *bus.Row) int64 {
	t.Helper()

	if r.Blocks.Text == nil && r.Blocks.Question == nil && r.Blocks.Answer == nil {
		r.Blocks.Text = &bus.Text{Markdown: "b"}
	}

	if r.Expects == "" {
		r.Expects = bus.ExpectsFrom(r.Sender, r.Recipient)
	}

	if slices.Contains(bus.ConversationKinds(), r.Kind) {
		r.Expects = bus.ExpectsAnswer
	}

	id, err := bus.Insert(t.Context(), db, r)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestToUserHasEveryUserKind(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	want := map[string]int64{}

	for _, k := range bus.ConversationKinds() {
		want[k] = ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "s", Kind: k, Transport: bus.TransportDelivered,
			Task: "K-1", Item: 4})
	}

	answered := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Kind: bus.KindQuestion, Transport: bus.TransportDelivered})
	closed := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Kind: bus.KindQuestion, Transport: bus.TransportDelivered})

	if ok, err := bus.AnswerQuestion(ctx, db, answered, 2); err != nil || !ok {
		t.Fatal(ok, err)
	}

	if _, err := db.ExecContext(ctx, `UPDATE delivery SET conversation = 'closed', reason = 'closed' WHERE id = ?`, closed); err != nil {
		t.Fatal(err)
	}

	message := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "chat-agent-x", Kind: bus.KindMessage,
		Transport: bus.TransportDelivered})
	ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Sender: "user", Kind: bus.KindQuestion, Transport: bus.TransportDelivered})
	ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", Sender: "user", Kind: bus.KindReply, ReplyTo: want["action"]})

	got, err := bus.ToUser(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != len(want)+1 {
		t.Fatalf("%d rows %+v; want one of each of %v and the message, not %d or %d", len(got), got, bus.ConversationKinds(), answered,
			closed)
	}

	for _, o := range got {
		if o.ID == message {
			continue
		}

		if want[o.Kind] != o.ID || o.Task != "K-1" || o.Item != 4 {
			t.Errorf("row %+v; want id %d of its kind, task K-1 and item 4", o, want[o.Kind])
		}
	}
}

// waits are rows to the user, open or not, and an agent's check: actions on items 3 (open) and 4 (closed), questions of
// K-1 (open) and K-2 (answered), a check on item 5.
type waits struct{ question, action, answered, closedAction, check int64 }

func seedWaits(t *testing.T, db *sql.DB) waits {
	t.Helper()

	ctx := t.Context()
	note := func(to, from, kind, task string, item int64, command string) int64 {
		b := bus.TextBlocks("b")
		if command != "" {
			b.Commands = []bus.Command{{Command: command}}
		}

		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: to, Sender: from, Kind: kind, Transport: bus.TransportDelivered,
			Task: task, Item: item, Blocks: b})
	}

	w := waits{
		question:     note("user", "K-1", bus.KindQuestion, "K-1", 0, ""),
		action:       note("user", "keeper", bus.KindAction, "", 3, "make x"),
		answered:     note("user", "K-2", bus.KindQuestion, "K-2", 0, ""),
		closedAction: note("user", "keeper", bus.KindAction, "", 4, "make y"),
		check:        note("keeper", "patrol", bus.KindAction, "", 5, "make z"),
	}

	if ok, err := bus.AnswerQuestion(ctx, db, w.answered, 2); err != nil || !ok {
		t.Fatal(ok, err)
	}

	if _, err := db.ExecContext(ctx, `UPDATE delivery SET conversation = 'closed' WHERE id = ?`, w.closedAction); err != nil {
		t.Fatal(err)
	}

	return w
}

func TestToUserIsTheOneWait(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()
	w := seedWaits(t, db)

	open, err := bus.ToUser(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, 0, len(open))
	for _, o := range open {
		ids = append(ids, o.ID)
	}

	if !slices.Equal(ids, []int64{w.question, w.action}) {
		t.Errorf("ToUser %v; want %d and %d", ids, w.question, w.action)
	}

	if got := line(t, db, bus.MovesStamp+` AND id > ?`, 0); got != "2:"+strconv.FormatInt(w.action, 10)+":"+
		strconv.FormatInt(w.question+w.action, 10) {
		t.Errorf("MovesStamp %q; want the two open rows", got)
	}

	actions, err := bus.Actions(ctx, db, bus.ActionFilter{Open: true})
	if err != nil || len(actions) != 1 || actions[0].ID != w.action {
		t.Errorf("open actions %+v, %v; want %d", actions, err, w.action)
	}

	checks, err := bus.OpenChecks(ctx, db, "")
	if err != nil || len(checks) != 1 || checks[0].ID != w.check {
		t.Errorf("open checks %+v, %v; want %d", checks, err, w.check)
	}
}

func TestOpenReadersShareTheWait(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()
	w := seedWaits(t, db)

	for id, open := range map[int64]bool{w.action: true, w.closedAction: false, w.check: false} {
		if _, err := bus.OpenAction(ctx, db, id, false); (err == nil) != open {
			t.Errorf("OpenAction %d: %v; want open %v", id, err, open)
		}
	}

	for item, open := range map[int64]bool{3: true, 4: false, 5: false} {
		cmd := map[int64]string{3: "make x", 4: "make y", 5: "make z"}[item]
		if dup, err := bus.OpenActionDup(ctx, db, item, "keeper", cmd, ""); err != nil || dup != open {
			t.Errorf("OpenActionDup item %d: %v, %v; want %v", item, dup, err, open)
		}
	}

	for task, open := range map[string]bool{"K-1": true, "K-2": false} {
		if has, err := bus.HasOpenQuestion(ctx, db, bus.Topic{Task: task}); err != nil || has != open {
			t.Errorf("HasOpenQuestion %s: %v, %v; want %v", task, has, err, open)
		}

		var n int
		if err := db.QueryRowContext(ctx, `SELECT `+bus.OpenQuestionsOf("?"), task).Scan(&n); err != nil || (n == 1) != open {
			t.Errorf("OpenQuestionsOf %s: %d, %v; want open %v", task, n, err, open)
		}
	}
}

func TestAboutCarriesReplies(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	ask := func(r *bus.Row) int64 {
		r.Channel = bus.ChannelNote

		id := ins(t, db, r)

		if _, err := db.ExecContext(ctx, `UPDATE delivery SET conversation = 'answered', answered_at = 2 WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}

		ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "steward", Sender: "user", Kind: bus.KindReply, ReplyTo: id,
			Blocks: bus.TextBlocks("ok"), Item: r.Item, Transport: bus.TransportRead})

		return id
	}

	item := ask(&bus.Row{Recipient: "user", Sender: "steward", Kind: bus.KindQuestion, Item: 5})
	action := ask(&bus.Row{Recipient: "user", Sender: "keeper", Kind: bus.KindAction, Item: 5})
	task := ask(&bus.Row{Recipient: "user", Sender: "K-1", Kind: bus.KindQuestion, Task: "K-1"})
	agent := ask(&bus.Row{Recipient: "user", Sender: "keeper", Kind: bus.KindAction})
	comment := ins(t, db, &bus.Row{Channel: bus.ChannelItem, Recipient: "steward", Sender: "user", Item: 5, Transport: bus.TransportRead})

	ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Sender: "other", Kind: bus.KindAction, Item: 9})

	ids := func(list []bus.Thread) []int64 {
		out := make([]int64, 0, len(list))

		for _, th := range list {
			out = append(out, th.ID)

			if len(th.Replies) != 1 && th.ID != comment {
				t.Errorf("row %d has %d replies; want 1", th.ID, len(th.Replies))
			}

			if th.ID != comment && (th.Conversation != bus.ConversationAnswered || th.Ended != 2) {
				t.Errorf("row %d is %q ended %d; want answered at 2", th.ID, th.Conversation, th.Ended)
			}
		}

		return out
	}

	for name, c := range map[string]struct {
		s    bus.Subject
		want []int64
	}{
		"item":  {bus.Subject{Items: []int64{5}}, []int64{item, action, comment}},
		"task":  {bus.Subject{Task: "K-1"}, []int64{task}},
		"agent": {bus.Subject{Agent: "keeper", To: "user"}, []int64{action, agent}},
	} {
		got, err := bus.About(ctx, db, c.s)
		if err != nil {
			t.Fatal(err)
		}

		if g := ids(got); !slices.Equal(g, c.want) {
			t.Errorf("%s: rows %v; want %v", name, g, c.want)
		}
	}

	newest, err := bus.About(ctx, db, bus.Subject{Agent: "keeper", To: "user", Kinds: []string{bus.KindAction}, Limit: 1})
	if err != nil || len(newest) != 1 || newest[0].ID != agent || len(newest[0].Replies) != 1 {
		t.Errorf("newest action of keeper: %+v, %v; want %d with its reply", newest, err, agent)
	}

	if got, err := bus.About(ctx, db, bus.Subject{}); err != nil || len(got) != 0 {
		t.Errorf("no subject: %v, %v; want none", got, err)
	}
}

func TestAttachSetsFileRefs(t *testing.T) {
	t.Parallel()

	db, work := open(t), filepath.Join(t.TempDir(), "_work")
	id := put(t, db, &bus.Row{Blocks: bus.Blocks{Refs: []bus.Ref{{Kind: bus.RefItem, ID: "7"}, {Kind: bus.RefFile, ID: "old"}}}})

	files, err := bus.Attach(t.Context(), db, work, id, []bus.Upload{
		{Kind: "image", Name: "my shot.png", Data: []byte("png")}, {Kind: "doc", Name: "../notes.md", Data: []byte("# notes")}})
	if err != nil {
		t.Fatal(err)
	}

	want := []bus.File{{Kind: "image", Name: "my shot.png", File: "1-my_shot.png"}, {Kind: "doc", Name: "../notes.md", File: "2-notes.md"}}
	if !slices.Equal(files, want) {
		t.Errorf("files %+v; want %+v", files, want)
	}

	if b, rerr := os.ReadFile(filepath.Join(bus.Dir(work, id), "2-notes.md")); rerr != nil || string(b) != "# notes" {
		t.Errorf("stored doc %q, %v", b, rerr)
	}

	var body string
	if err = db.QueryRowContext(t.Context(), `SELECT body FROM delivery WHERE id = ?`, id).Scan(&body); err != nil {
		t.Fatal(err)
	}

	prefix := filepath.Join("_work", "bus", "deliveries", strconv.FormatInt(id, 10))
	if want := "b\n\nitem 7\n\nFiles: " + filepath.Join(prefix, "1-my_shot.png") + ", " + filepath.Join(prefix, "2-notes.md"); body != want {
		t.Errorf("body %q; want %q", body, want)
	}

	if got, gerr := bus.Files(t.Context(), db, id); gerr != nil || !slices.Equal(got, files) {
		t.Errorf("Files %+v, %v", got, gerr)
	}

	refs := line(t, db, `SELECT blocks -> '$.refs' FROM delivery WHERE id = ?`, id)
	if want := `[{"kind":"item","id":"7"},{"kind":"file","id":"1-my_shot.png","name":"my shot.png","media":"image"},` +
		`{"kind":"file","id":"2-notes.md","name":"../notes.md","media":"doc"}]`; refs != want {
		t.Errorf("refs %s; want %s", refs, want)
	}
}

func TestInsertRefusesBadBlocks(t *testing.T) {
	t.Parallel()

	db := open(t)
	row := func(sender string, b bus.Blocks, e bus.Expects) error {
		_, err := bus.Insert(t.Context(), db, &bus.Row{At: 1, Channel: bus.ChannelRun, Recipient: "r", Sender: sender, Blocks: b, Expects: e})

		return err
	}

	meta := bus.Blocks{Text: &bus.Text{Markdown: "m"}, Meta: &bus.Meta{Model: "opus"}}

	for name, c := range map[string]struct {
		err    error
		sender string
		b      bus.Blocks
		e      bus.Expects
	}{
		"empty":            {bus.ErrBlock, "s", bus.Blocks{}, bus.ExpectsAnswer},
		"invalid":          {bus.ErrBlock, "s", bus.Blocks{Question: &bus.QuestionBlock{Text: "q", Options: []bus.Option{{Key: "a"}}}}, bus.ExpectsAnswer},
		"meta of an agent": {bus.ErrBlock, "keeper", meta, bus.ExpectsAck},
		"no expects":       {bus.ErrExpects, "s", bus.TextBlocks("t"), ""},
		"unknown expects":  {bus.ErrExpects, "s", bus.TextBlocks("t"), "maybe"},
	} {
		if err := row(c.sender, c.b, c.e); !errors.Is(err, c.err) {
			t.Errorf("%s: %v; want %v", name, err, c.err)
		}
	}

	if err := row(bus.SubscriberPatrol, meta, bus.ExpectsAck); err != nil {
		t.Errorf("meta of patrol: %v", err)
	}

	b := bus.Blocks{Text: &bus.Text{Markdown: "see"}, Commands: []bus.Command{{Command: "make x", Dir: "/w"}},
		Refs: []bus.Ref{{Kind: bus.RefItem, ID: "3"}, {Kind: bus.RefFile, ID: "1-a.png"}}}

	id, err := bus.Insert(t.Context(), db, &bus.Row{At: 1, Channel: bus.ChannelRun, Recipient: "r", Sender: "s", Blocks: b,
		Expects: bus.ExpectsNone})
	if err != nil {
		t.Fatal(err)
	}

	if got, want := line(t, db, `SELECT body || '|' || expects FROM delivery WHERE id = ?`, id), "see\n\nitem 3\n\nmake x (in /w)|none"; got != want {
		t.Errorf("body %q; want %q", got, want)
	}
}

//nolint:gocyclo // one check per reader of the question
func TestQuestionRoundTrip(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	opts := []bus.Option{{Key: "a", Label: "Land", Action: "land"}, {Key: "b", Label: "Drop"}}
	raw := `[{"key":"a","label":"Land","action":"land"},{"key":"b","label":"Drop"}]`
	ask := func(item int64, task string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "steward", Kind: bus.KindQuestion,
			Transport: bus.TransportDelivered, Item: item, Task: task, Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "Land?", Options: opts}}})
	}

	item, task := ask(5, ""), ask(0, "K-1")

	if got := line(t, db, `SELECT body FROM delivery WHERE id = ?`, item); got != "Land?\na) Land\nb) Drop" {
		t.Errorf("body %q; want the question and its options", got)
	}

	open, err := bus.ToUser(ctx, db)
	if err != nil || len(open) != 2 || open[0].Body != "Land?" || open[0].Options != raw {
		t.Fatalf("ToUser %+v, %v; want the question text and options", open, err)
	}

	for _, id := range []int64{item, task} {
		if ok, aerr := bus.AnswerQuestion(ctx, db, id, 3); aerr != nil || !ok {
			t.Fatal(ok, aerr)
		}

		ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "steward", Sender: "user", Kind: bus.KindReply, ReplyTo: id,
			Blocks: bus.Blocks{Text: &bus.Text{Markdown: "Land: now"}, Answer: &bus.Answer{Option: "a"}}, Transport: bus.TransportRead})
	}

	threads, err := bus.About(ctx, db, bus.Subject{Items: []int64{5}})
	if err != nil || len(threads) != 1 || threads[0].Body != "Land?" || threads[0].Options != raw ||
		len(threads[0].Replies) != 1 || threads[0].Replies[0].Options != `["a"]` || threads[0].Replies[0].Body != "Land: now" {
		t.Errorf("About %+v, %v; want the question with its answered reply", threads, err)
	}

	asks, err := bus.ItemQuestions(ctx, db, 5)
	if err != nil || len(asks) != 1 || asks[0].Body != "Land?" || asks[0].Options != raw || asks[0].AnswerKey != "a" {
		t.Errorf("ItemQuestions %+v, %v", asks, err)
	}

	q, err := bus.TaskQuestion(ctx, db, task)
	if err != nil || q.Body != "Land?" || q.Options != raw || q.AnswerKey != "a" || q.ReplyBody != "Land: now" {
		t.Errorf("TaskQuestion %+v, %v", q, err)
	}
}

func TestFileAt(t *testing.T) {
	t.Parallel()

	db, work := open(t), filepath.Join(t.TempDir(), "_work")
	id := put(t, db, &bus.Row{})

	if _, err := bus.Attach(t.Context(), db, work, id, []bus.Upload{{Kind: "image", Name: "a.png", Data: []byte("x")},
		{Kind: "doc", Name: "b.md", Data: []byte("y")}}); err != nil {
		t.Fatal(err)
	}

	path, kind, err := bus.FileAt(t.Context(), db, work, id, 2)
	if want := filepath.Join(bus.Dir(work, id), "2-b.md"); err != nil || path != want || kind != "doc" {
		t.Errorf("file 2: %q %q, %v; want %q doc", path, kind, err, want)
	}

	for _, c := range []struct {
		id int64
		n  int
	}{{id, 0}, {id, 3}, {id, -1}, {id + 100, 1}} {
		if path, kind, err = bus.FileAt(t.Context(), db, work, c.id, c.n); path != "" || kind != "" || err != nil {
			t.Errorf("file %d of %d: %q %q, %v; want none", c.n, c.id, path, kind, err)
		}
	}
}

func TestReplyOf(t *testing.T) {
	t.Parallel()

	db := open(t)
	question := put(t, db, &bus.Row{Kind: bus.KindQuestion})

	if id, err := bus.ReplyOf(t.Context(), db, question); err != nil || id != 0 {
		t.Fatalf("no reply: %d, %v", id, err)
	}

	var newest int64

	for range 2 {
		var err error

		newest, err = bus.Reply(t.Context(), db, &bus.ReplyRow{At: 1, Channel: bus.ChannelNote, From: "user", To: "r",
			Body: "ok", ReplyTo: question})
		if err != nil {
			t.Fatal(err)
		}
	}

	if id, err := bus.ReplyOf(t.Context(), db, question); err != nil || id != newest {
		t.Errorf("reply %d, %v; want %d", id, err, newest)
	}
}

func TestSweepDirsDropsOrphans(t *testing.T) {
	t.Parallel()

	db, work := open(t), t.TempDir()
	owned := put(t, db, &bus.Row{})

	old := time.Now().Add(-time.Hour)
	root := filepath.Join(work, "bus", "deliveries")

	for _, name := range []string{strconv.FormatInt(owned, 10), "9999", "notes"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.MkdirAll(filepath.Join(root, "8888"), 0o755); err != nil {
		t.Fatal(err)
	}

	dirs, err := bus.OrphanDirs(t.Context(), db, work)
	if want := []string{filepath.Join(root, "9999")}; err != nil || !slices.Equal(dirs, want) {
		t.Fatalf("orphans %v, %v; want %v", dirs, err, want)
	}

	n, err := bus.SweepDirs(t.Context(), db, work)
	if err != nil || n != 1 {
		t.Fatalf("swept %d, %v; want 1", n, err)
	}

	for name, exists := range map[string]bool{strconv.FormatInt(owned, 10): true, "9999": false, "8888": true, "notes": true} {
		if _, serr := os.Stat(filepath.Join(root, name)); (serr == nil) != exists {
			t.Errorf("dir %s exists %v, want %v", name, serr == nil, exists)
		}
	}
}

func TestCloseRow(t *testing.T) {
	t.Parallel()

	db := open(t)
	id := put(t, db, &bus.Row{At: 5, Channel: bus.ChannelCall, Kind: bus.KindQuestion, Transport: bus.TransportDelivered, Item: 3})

	if ok, err := bus.Close(t.Context(), db, id, "timeout", "patrol", 9); err != nil || !ok {
		t.Fatalf("close open: %v, %v", ok, err)
	}

	want(t, db, id, "read closed", 0)

	type cols struct {
		reason, by                    string
		closedAt, readAt, deliveredAt int64
	}

	var c cols
	if err := db.QueryRowContext(t.Context(), `SELECT reason, closed_by, closed_at, read_at, delivered_at FROM delivery WHERE id = ?`,
		id).Scan(&c.reason, &c.by, &c.closedAt, &c.readAt, &c.deliveredAt); err != nil {
		t.Fatal(err)
	}

	if c != (cols{"timeout", "patrol", 9, 9, 5}) {
		t.Errorf("closed row %+v", c)
	}

	if ok, err := bus.Close(t.Context(), db, id, "tokens", "patrol", 11); err != nil || ok {
		t.Errorf("closing a closed row: %v, %v", ok, err)
	}

	msg := put(t, db, &bus.Row{At: 5, Channel: bus.ChannelCall})
	if ok, err := bus.Close(t.Context(), db, msg, "timeout", "patrol", 9); err != nil || ok {
		t.Errorf("closing a row with no conversation: %v, %v", ok, err)
	}
}

// callQuestions are open call-channel questions about item 3 and task K-1.
func callQuestions(t *testing.T) (db *sql.DB, item, task int64) {
	t.Helper()

	db = open(t)
	item = put(t, db, &bus.Row{At: 5, Channel: bus.ChannelCall, Kind: bus.KindQuestion, Transport: bus.TransportDelivered, Item: 3})
	task = put(t, db, &bus.Row{At: 6, Channel: bus.ChannelCall, Kind: bus.KindQuestion, Transport: bus.TransportDelivered, Task: "K-1"})

	return db, item, task
}

func TestCallChannelNotAsk(t *testing.T) {
	t.Parallel()

	db, _, task := callQuestions(t)
	ctx := t.Context()

	if got, err := bus.ItemQuestions(ctx, db, 3); err != nil || len(got) != 0 {
		t.Errorf("item questions %v, %v", got, err)
	}

	if got, err := bus.TaskQuestions(ctx, db, "K-1"); err != nil || len(got) != 0 {
		t.Errorf("task questions %v, %v", got, err)
	}

	if _, err := bus.TaskQuestion(ctx, db, task); err == nil {
		t.Error("a call is a task question")
	}

	if last := line(t, db, `SELECT `+bus.LastQuestion, 3); last != "0" {
		t.Errorf("last question %s", last)
	}
}

func TestCallChannelNotAbout(t *testing.T) {
	t.Parallel()

	db, item, task := callQuestions(t)
	ctx := t.Context()

	for _, s := range []bus.Subject{{Items: []int64{3}}, {Task: "K-1"}} {
		if got, err := bus.About(ctx, db, s); err != nil || len(got) != 0 {
			t.Errorf("about %+v: %v, %v", s, got, err)
		}
	}

	for _, topic := range []bus.Topic{{Item: 3}, {Task: "K-1"}} {
		if n, err := bus.CloseQuestions(ctx, db, topic, "closed", "patrol", 9); err != nil || n != 0 {
			t.Errorf("closed %d about %+v, %v", n, topic, err)
		}
	}

	want(t, db, item, "delivered open", 0)
	want(t, db, task, "delivered open", 0)
}

func TestCalls(t *testing.T) {
	t.Parallel()

	db := open(t)
	ctx := t.Context()

	answered := put(t, db, &bus.Row{At: 5, Channel: bus.ChannelCall, Kind: bus.KindQuestion, Transport: bus.TransportDelivered, Item: 3})
	closed := put(t, db, &bus.Row{At: 6, Channel: bus.ChannelCall, Kind: bus.KindQuestion, Transport: bus.TransportDelivered, Item: 3})
	ask := put(t, db, &bus.Row{At: 7, Channel: bus.ChannelRun, Kind: bus.KindQuestion, Item: 3})

	if _, err := bus.Reply(ctx, db, &bus.ReplyRow{At: 8, Channel: bus.ChannelCall, From: "sage", To: "s", Body: "A", ReplyTo: answered,
		Payload: `{"answer":"A"}`, Transport: bus.TransportRead}); err != nil {
		t.Fatal(err)
	}

	if ok, err := bus.AnswerQuestion(ctx, db, answered, 8); err != nil || !ok {
		t.Fatal(ok, err)
	}

	if ok, err := bus.Close(ctx, db, closed, "timeout", "patrol", 9); err != nil || !ok {
		t.Fatal(ok, err)
	}

	got, err := bus.Calls(ctx, db, []int64{answered, closed, ask})
	if err != nil {
		t.Fatal(err)
	}

	w := map[int64]bus.CallRow{answered: {Question: "b", Conversation: "answered", Reply: `{"answer":"A"}`},
		closed: {Question: "b", Conversation: "closed"}}
	if len(got) != len(w) || got[answered] != w[answered] || got[closed] != w[closed] {
		t.Errorf("calls %+v, want %+v", got, w)
	}
}

func TestQuestionOf(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	want := bus.QuestionBlock{Text: "Land?", Free: true, Options: []bus.Option{{Key: "a", Label: "Land", Action: bus.ActionReply}}}
	ask := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "steward", Kind: bus.KindQuestion,
		Transport: bus.TransportDelivered, Blocks: bus.Blocks{Question: &want}})
	msg := put(t, db, &bus.Row{Kind: bus.KindMessage})

	got, err := bus.QuestionOf(ctx, db, ask)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("QuestionOf %+v, %v; want %+v", got, err, want)
	}

	for _, id := range []int64{msg, 999} {
		if _, err = bus.QuestionOf(ctx, db, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("QuestionOf %d: %v, want ErrNotFound", id, err)
		}
	}
}

func TestRowsCarryBlocks(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	b := bus.Blocks{Text: &bus.Text{Markdown: "hi"}, Refs: []bus.Ref{{Kind: bus.RefItem, ID: "7"}}, Facts: bus.Facts{"k": "v"}}
	ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "keeper", Kind: bus.KindMessage, Item: 5,
		Blocks: b, Expects: bus.ExpectsAck, Transport: bus.TransportDelivered})
	ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "r", Sender: "s", Kind: bus.KindMessage, Blocks: b, Expects: bus.ExpectsAnswer})

	// patrol adds meta on insert; the writer's blocks are what the readers compare.
	same := func(got bus.Blocks) bool {
		return got.Text != nil && got.Text.Markdown == "hi" && reflect.DeepEqual(got.Refs, b.Refs) && reflect.DeepEqual(got.Facts, b.Facts)
	}

	open, err := bus.ToUser(ctx, db)
	if err != nil || len(open) != 1 || !same(open[0].Blocks) || open[0].Expects != bus.ExpectsAck {
		t.Errorf("ToUser %+v, %v", open, err)
	}

	threads, err := bus.About(ctx, db, bus.Subject{Items: []int64{5}, Kinds: []string{bus.KindMessage}})
	if err != nil || len(threads) != 1 || !same(threads[0].Blocks) || threads[0].Expects != bus.ExpectsAck {
		t.Errorf("About %+v, %v", threads, err)
	}

	msgs, err := bus.MessagesTo(ctx, db, "r", 10, true, 1<<40)
	if err != nil || len(msgs) != 1 || !same(msgs[0].Blocks) || msgs[0].Expects != bus.ExpectsAnswer {
		t.Errorf("MessagesTo %+v, %v", msgs, err)
	}
}
