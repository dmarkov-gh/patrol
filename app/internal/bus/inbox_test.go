package bus_test

import (
	"database/sql"
	"errors"
	"slices"
	"testing"

	"patrol/internal/bus"
)

func TestSessionInboxReadOneSeesRow(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	in := bus.SessionInbox{}
	session := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession})
	note := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Transport: bus.TransportDelivered})
	queuedRun := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun})

	ok, err := in.ReadOne(ctx, db, session, 5)
	yes(t, ok, err)
	want(t, db, session, "delivered", 0)

	if got := line(t, db, `SELECT read_at FROM delivery WHERE id = ?`, session); got != "5" {
		t.Errorf("read_at %s; want 5", got)
	}

	for _, id := range []int64{note, queuedRun} {
		ok, err = in.ReadOne(ctx, db, id, 5)
		no(t, ok, err)
	}

	want(t, db, note, "delivered", 0)
	want(t, db, queuedRun, "queued", 0)
}

func TestSessionSeenMarkOneLeaveOne(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	marked := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})
	left := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})

	n, err := bus.SessionInbox{}.ReadTurn(ctx, db, "r", 5)
	count(t, n, err, 2)

	_, err = bus.RespondSession(ctx, db, marked, "r", &bus.Response{Verdict: bus.VerdictRead, By: "r", At: 6})
	if err != nil {
		t.Fatal(err)
	}

	want(t, db, marked, "read", 0)
	want(t, db, left, "delivered", 0)

	if got := line(t, db, `SELECT count(*) FROM delivery WHERE reply_to = ?`, marked); got != "0" {
		t.Errorf("read wrote %s reply rows; want none", got)
	}

	seen, err := bus.SessionInbox{}.Seen(ctx, db, "r")
	if want := []bus.Seen{{ID: left, Kind: bus.KindMessage, Sender: "s", Body: "b", Owes: true}}; err != nil || !slices.Equal(seen, want) {
		t.Fatalf("seen %v, %v; want %v", seen, err, want)
	}
}

func TestRespondSessionReadRefusesOpenAction(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	action := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered, Kind: bus.KindAction})

	_, err := bus.RespondSession(ctx, db, action, "r", &bus.Response{Verdict: bus.VerdictRead, By: "r", At: 6})
	if !errors.Is(err, bus.ErrNotHeld) {
		t.Fatalf("read of an open action: %v; want ErrNotHeld", err)
	}

	want(t, db, action, "delivered open", 0)
}

// takes puts a delivered run message of sender taken by run r.
func takes(t *testing.T, db *sql.DB, r int64, sender string, row *bus.Row) int64 {
	t.Helper()

	row.Channel, row.Recipient, row.Sender, row.Blocks = bus.ChannelRun, "a", sender, bus.TextBlocks("b")
	row.At, row.TakenByRun, row.Transport, row.Expects = 1, r, bus.TransportDelivered, bus.ExpectsFrom(sender, "a")

	id, err := bus.Insert(t.Context(), db, row)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// reads puts the rows to a that need only a read: a queued none row, a delivered ack reply and one taken by an ended run.
func reads(t *testing.T, db *sql.DB, origin, ended int64) []int64 {
	t.Helper()

	rows := []*bus.Row{
		{Expects: bus.ExpectsNone},
		{Expects: bus.ExpectsAck, Kind: bus.KindReply, ReplyTo: origin, Transport: bus.TransportDelivered},
		{Expects: bus.ExpectsAck, Kind: bus.KindReply, ReplyTo: origin, Transport: bus.TransportDelivered, TakenByRun: ended},
	}
	ids := make([]int64, 0, len(rows))

	for _, row := range rows {
		row.At, row.Channel, row.Recipient, row.Sender, row.Blocks = 1, bus.ChannelRun, "a", "b", bus.TextBlocks("r")

		id, err := bus.Insert(t.Context(), db, row)
		if err != nil {
			t.Fatal(err)
		}

		ids = append(ids, id)
	}

	return ids
}

func TestRunInboxReadOnlyRows(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	in := bus.RunInbox{}
	ended, r1, r2 := run(t, db), run(t, db), run(t, db)

	endRun(t, db, ended, "lost")

	origin := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Transport: bus.TransportRead})
	ids := reads(t, db, origin, ended)
	notice := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelRun, Expects: bus.ExpectsAck})

	n, err := in.ClaimReads(ctx, db, "r", r1, 2)
	count(t, n, err, 0)

	n, err = in.ClaimReads(ctx, db, "a", r1, 2)
	count(t, n, err, int64(len(ids)))
	want(t, db, notice, "queued", 0)

	n, err = in.Release(ctx, db, r1, 3, "run ended lost")
	count(t, n, err, 0)

	for _, id := range ids {
		want(t, db, id, "queued", 0)

		if got := line(t, db, `SELECT coalesce(taken_by_run, 0) FROM delivery WHERE id = ?`, id); got != "0" {
			t.Errorf("released row %d still taken by run %s", id, got)
		}
	}

	n, err = in.ClaimReads(ctx, db, "a", r2, 4)
	count(t, n, err, int64(len(ids)))

	n, err = in.Settle(ctx, db, r2, 5)
	count(t, n, err, 0)

	for _, id := range ids {
		want(t, db, id, "read", 0)

		if got := line(t, db, `SELECT reason || ' ' || failed_at FROM delivery WHERE id = ?`, id); got != " 0" {
			t.Errorf("settled row %d is %q; want it read, not failed", id, got)
		}
	}
}

func TestRunInboxSettleRequeuesOnce(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	in := bus.RunInbox{}
	r1, r2 := run(t, db), run(t, db)
	msg := takes(t, db, r1, "user", &bus.Row{})
	deep := takes(t, db, r1, "user", &bus.Row{Kind: bus.KindDeep})
	check := takes(t, db, r1, bus.SubscriberPatrol, &bus.Row{Kind: bus.KindAction, Payload: `{"command":"make x"}`})

	n, err := in.Settle(ctx, db, r1, 4)
	count(t, n, err, 3)
	want(t, db, msg, "queued", 1)
	want(t, db, deep, "queued", 1)
	want(t, db, check, "queued open", 1)

	for _, id := range []int64{msg, check} {
		ok, cerr := in.Claim(ctx, db, id, r2, 5)
		yes(t, ok, cerr)
	}

	n, err = in.Settle(ctx, db, r2, 6)
	count(t, n, err, 0)
	want(t, db, msg, "failed", 1)
	want(t, db, check, "failed open", 1)

	for _, id := range []int64{msg, check} {
		if got := line(t, db, `SELECT failed_at || ' ' || reason FROM delivery WHERE id = ?`, id); got != "6 unanswered" {
			t.Errorf("failed row %q; want its time and reason", got)
		}
	}
}

func TestRunSettleMarkOneLeaveOne(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r1 := run(t, db)
	marked := takes(t, db, r1, "user", &bus.Row{})
	left := takes(t, db, r1, bus.SubscriberPatrol, &bus.Row{})

	_, err := bus.Respond(ctx, db, marked, &bus.Response{Verdict: bus.VerdictRead, By: "a", Run: r1, At: 3})
	if err != nil {
		t.Fatal(err)
	}

	n, err := bus.RunInbox{}.Settle(ctx, db, r1, 4)
	count(t, n, err, 1)
	want(t, db, marked, "read", 0)
	want(t, db, left, "queued", 1)

	if got := line(t, db, `SELECT count(*) FROM delivery WHERE reply_to = ?`, marked); got != "0" {
		t.Errorf("read wrote %s reply rows; want none", got)
	}
}

func TestSettleLeavesAnsweredAndDeferredChecks(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r1 := run(t, db)
	answered := takes(t, db, r1, bus.SubscriberPatrol, &bus.Row{Kind: bus.KindAction})
	deferred := takes(t, db, r1, bus.SubscriberPatrol, &bus.Row{Kind: bus.KindAction})

	moved, err := bus.AnswerAction(ctx, db, answered, 3)
	yes(t, moved, err)

	if err = bus.DueCheck(ctx, db, deferred, 500); err != nil {
		t.Fatal(err)
	}

	n, err := bus.RunInbox{}.Settle(ctx, db, r1, 4)
	count(t, n, err, 0)
	want(t, db, answered, "read answered", 0)
	want(t, db, deferred, "queued open", 0)

	if got := line(t, db, `SELECT not_before FROM delivery WHERE id = ?`, deferred); got != "500" {
		t.Errorf("deferred check not_before %s, want 500", got)
	}
}

func TestRespondLeavesOpenCheck(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r1 := run(t, db)
	check := takes(t, db, r1, bus.SubscriberPatrol, &bus.Row{Kind: bus.KindAction})

	_, err := bus.Respond(ctx, db, check, &bus.Response{Verdict: bus.VerdictAnswered, By: "a", Run: r1, At: 4})
	if !errors.Is(err, bus.ErrNotHeld) {
		t.Fatalf("respond to an open check: %v, want ErrNotHeld", err)
	}

	want(t, db, check, "delivered open", 0)
}

func TestRunInboxReleaseFailsUnanswered(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	r1 := run(t, db)
	id := takes(t, db, r1, "user", &bus.Row{})

	n, err := bus.RunInbox{}.Release(ctx, db, r1, 4, "run 1 ended lost")
	count(t, n, err, 1)
	want(t, db, id, "queued", 1)

	r2 := run(t, db)
	ok, err := bus.RunInbox{}.Claim(ctx, db, id, r2, 5)
	yes(t, ok, err)

	n, err = bus.RunInbox{}.Release(ctx, db, r2, 6, "run 2 ended lost")
	count(t, n, err, 0)
	want(t, db, id, "failed", 1)

	if got := line(t, db, `SELECT failed_at || ' ' || last_error || ' ' || reason FROM delivery WHERE id = ?`, id); got != "6 run 2 ended lost unanswered" {
		t.Errorf("failed row %q; want its time, error and reason", got)
	}

	failed, err := bus.FailedBy(ctx, db, r2)
	if err != nil || len(failed) != 1 || failed[0].ID != id {
		t.Errorf("failed by run %v, %v; want row %d", failed, err, id)
	}
}

func TestUserInboxReadReply(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()

	id, err := bus.Reply(ctx, db, &bus.ReplyRow{At: 1, Channel: bus.ChannelRun, From: "a", To: bus.SubscriberUser, Body: "b",
		Transport: bus.TransportDelivered})
	if err != nil {
		t.Fatal(err)
	}

	got, err := bus.ToUser(ctx, db)
	if err != nil || len(got) != 1 || got[0].ID != id {
		t.Fatalf("to the user %+v, %v; want reply %d", got, err, id)
	}

	n, err := bus.UserInbox{}.Read(ctx, db, []int64{id}, 7)
	count(t, n, err, 1)
	want(t, db, id, "read", 0)

	if got, err = bus.ToUser(ctx, db); err != nil || len(got) != 0 {
		t.Errorf("to the user after Read %+v, %v; want none", got, err)
	}
}

func TestUserReadWritesNoDelivery(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()

	id, err := bus.Insert(ctx, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "a",
		Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered})
	if err != nil {
		t.Fatal(err)
	}

	rows := func() (n int) {
		t.Helper()

		if qerr := db.QueryRowContext(ctx, `SELECT count(*) FROM delivery`).Scan(&n); qerr != nil {
			t.Fatal(qerr)
		}

		return n
	}
	before := rows()

	n, err := bus.UserInbox{}.Read(ctx, db, []int64{id}, 7)
	count(t, n, err, 1)
	want(t, db, id, "read", 0)

	if after := rows(); after != before {
		t.Errorf("delivery rows %d after Read, %d before; want no new row", after, before)
	}

	var (
		events int
		msg    int64
	)

	err = db.QueryRowContext(ctx, `SELECT count(*), coalesce(max(json_extract(payload, '$.message')), 0) FROM event
		WHERE kind = 'say.read'`).Scan(&events, &msg)
	if err != nil || events != 1 || msg != id {
		t.Errorf("say.read events %d for message %d, %v; want one for %d", events, msg, err, id)
	}
}

func TestUserInboxReadsHandover(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	user := func(r *bus.Row) int64 {
		t.Helper()

		r.At, r.Recipient, r.Sender, r.Blocks, r.Expects = 1, bus.SubscriberUser, "s", bus.TextBlocks("b"), bus.ExpectsAnswer

		id, err := bus.Insert(ctx, db, r)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	handover := user(&bus.Row{Channel: bus.ChannelNote, Transport: bus.TransportDelivered})
	question := user(&bus.Row{Channel: bus.ChannelNote, Transport: bus.TransportDelivered, Kind: bus.KindQuestion})
	action := user(&bus.Row{Channel: bus.ChannelNote, Transport: bus.TransportDelivered, Kind: bus.KindAction})
	other := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Transport: bus.TransportDelivered})
	queued := user(&bus.Row{Channel: bus.ChannelNote})

	n, err := bus.UserInbox{}.Read(ctx, db, []int64{handover, question, action, other, queued}, 7)
	count(t, n, err, 2)
	want(t, db, handover, "read", 0)
	want(t, db, queued, "read", 0)
	want(t, db, question, "delivered open", 0)
	want(t, db, action, "delivered open", 0)
	want(t, db, other, "delivered", 0)

	n, err = bus.UserInbox{}.Read(ctx, db, nil, 8)
	count(t, n, err, 0)

	n, err = bus.UserInbox{}.Read(ctx, db, []int64{handover}, 8)
	count(t, n, err, 0)
}

func TestUserMessagesOfAgent(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()
	runOf := func(agent string) int64 {
		t.Helper()

		res, err := db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started) VALUES (?, 'chat', 1)`, agent)
		if err != nil {
			t.Fatal(err)
		}

		id, _ := res.LastInsertId()

		return id
	}

	handover := func(about int64, transport string, kind string) int64 {
		t.Helper()

		id, err := bus.Insert(ctx, db, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "s",
			Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer, AboutRun: about, Transport: transport, Kind: kind})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	mine, other := runOf("designer"), runOf("coder")
	open1 := handover(mine, bus.TransportDelivered, "")
	open2 := handover(mine, bus.TransportQueued, "")
	read := handover(mine, bus.TransportRead, "")
	handover(mine, bus.TransportDelivered, bus.KindQuestion)
	handover(other, bus.TransportDelivered, "")
	handover(0, bus.TransportDelivered, "")

	got, err := bus.UserMessages(ctx, db, "designer", 0, 10)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, 0, len(got))
	for i := range got {
		ids = append(ids, got[i].ID)
	}

	if want := []int64{open1, open2, read}; !slices.Equal(ids, want) {
		t.Fatalf("messages %v; want %v", ids, want)
	}

	got, err = bus.UserMessages(ctx, db, "designer", 0, 2)
	if err != nil || len(got) != 2 || got[0].ID != open2 || got[1].ID != read {
		t.Fatalf("newest two %+v, %v; want %d and %d", got, err, open2, read)
	}
}

func TestSeenOwesByExpects(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()

	row := func(kind, sender, conversation string, expects bus.Expects) int64 {
		id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered, Kind: kind, Expects: expects})

		_, err := db.ExecContext(ctx, `UPDATE delivery SET sender = ?, conversation = nullif(?, '') WHERE id = ?`, sender, conversation, id)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	owes := map[int64]bool{
		row(bus.KindMessage, "user", "", bus.ExpectsAnswer):               true,
		row(bus.KindAction, "user", "open", bus.ExpectsAnswer):            true,
		row(bus.KindAction, "user", "answered", bus.ExpectsAnswer):        false,
		row(bus.KindReply, "user", "", bus.ExpectsAck):                    false,
		row(bus.KindMessage, bus.JobAuthorPrefix+"x", "", bus.ExpectsAck): false,
		row(bus.KindMessage, bus.SubscriberPatrol, "", bus.ExpectsAck):    false,
		row(bus.KindMessage, bus.SubAuthor, "", bus.ExpectsAck):           false,
		row(bus.KindMessage, "keeper", "", bus.ExpectsNone):               false,
	}

	unseen := row(bus.KindMessage, "user", "", bus.ExpectsAnswer)
	ended := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportRead})

	n, err := bus.SessionInbox{}.ReadTurn(ctx, db, "r", 5)
	count(t, n, err, int64(len(owes)+1))

	if _, err = db.ExecContext(ctx, `UPDATE delivery SET read_at = 0 WHERE id = ?`, unseen); err != nil {
		t.Fatal(err)
	}

	seen, err := bus.SessionInbox{}.Seen(ctx, db, "r")
	if err != nil || len(seen) != len(owes) {
		t.Fatalf("seen %v, %v; want %d rows, not %d, %d", seen, err, len(owes), unseen, ended)
	}

	for _, r := range seen {
		if r.Owes != owes[r.ID] {
			t.Errorf("seen row %d (%s from %s) owes %v", r.ID, r.Kind, r.Sender, r.Owes)
		}
	}
}

func TestRespondSessionVerdicts(t *testing.T) {
	t.Parallel()

	db, ctx := open(t), t.Context()

	for _, c := range []struct{ verdict, text, to, outcome, children string }{
		{bus.VerdictAnswered, "done", "", "|9", "done reply session s read r"},
		{bus.VerdictRefused, "no", "", "refused: no|0", "no reply session s read r"},
		{bus.VerdictClosed, "stale", "", "closed: stale|0", ""},
		{bus.VerdictForwarded, "yours", "other", "forwarded: other|0", "b\n\nr: yours action session other queued s"},
	} {
		id := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered, Kind: bus.KindAction})

		_, err := bus.RespondSession(ctx, db, id, "r", &bus.Response{Verdict: c.verdict, Text: c.text, By: "r", To: c.to,
			Channel: bus.ChannelSession, At: 9})
		if err != nil {
			t.Fatalf("%s: %v", c.verdict, err)
		}

		axes := "read closed"
		if c.verdict == bus.VerdictAnswered {
			axes = "read answered"
		}

		want(t, db, id, axes, 0)

		got := line(t, db, `SELECT coalesce(reason, '') || '|' || answered_at FROM delivery WHERE id = ?`, id)
		if got != c.outcome {
			t.Errorf("%s ended as %q; want %q", c.verdict, got, c.outcome)
		}

		got = line(t, db, `SELECT coalesce(group_concat(body || ' ' || kind || ' ' || channel || ' ' || recipient || ' ' || transport
			|| ' ' || sender), '') FROM delivery WHERE reply_to = ?1 OR cause_delivery = ?1`, id)
		if got != c.children {
			t.Errorf("%s wrote %q; want %q", c.verdict, got, c.children)
		}
	}

	note := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})

	_, err := bus.RespondSession(ctx, db, note, "r", &bus.Response{Verdict: bus.VerdictRead, By: "r", At: 9})
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	want(t, db, note, "read", 0)

	if got := line(t, db, `SELECT coalesce(reason, '') || '|' || answered_at || '|' || read_at FROM delivery WHERE id = ?`, note); got != "|0|9" {
		t.Errorf("read ended as %q; want no reason, no answer and read_at 9", got)
	}

	other := put(t, db, &bus.Row{At: 1, Channel: bus.ChannelSession, Transport: bus.TransportDelivered})
	if _, err = db.ExecContext(ctx, `UPDATE delivery SET recipient = 'x' WHERE id = ?`, other); err != nil {
		t.Fatal(err)
	}

	_, err = bus.RespondSession(ctx, db, other, "r", &bus.Response{Verdict: bus.VerdictClosed, By: "r", At: 9})
	if !errors.Is(err, bus.ErrNotHeld) {
		t.Errorf("another recipient's row: %v; want ErrNotHeld", err)
	}
}
