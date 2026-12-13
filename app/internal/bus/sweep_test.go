package bus_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"patrol/internal/bus"
)

const (
	sweepNow = 100_000
	sweepOld = sweepNow - 3600
)

type taskAt struct {
	stage string
	at    int64
}

// lookup answers the sweep from maps; what a map lacks does not exist.
type lookup struct {
	agents   map[string]bool
	sessions map[string]bool
	items    map[int64]string
	tasks    map[string]taskAt
}

func (l lookup) AgentKnown(name string) bool { return l.agents[name] }

func (l lookup) SessionExists(_ context.Context, name string) (bool, error) {
	return l.sessions[name], nil
}

func (l lookup) ItemState(_ context.Context, id int64) (state string, found bool, err error) {
	state, found = l.items[id]

	return state, found, nil
}

func (l lookup) TaskStage(_ context.Context, key string) (stage string, stageAt int64, found bool, err error) {
	t, ok := l.tasks[key]

	return t.stage, t.at, ok, nil
}

func sweep(t *testing.T, db *sql.DB, l lookup) map[string]int64 {
	t.Helper()

	counts, err := bus.Sweep(t.Context(), db, l, bus.SweepLimits{Attempts: 3, CallTTL: 10 * time.Minute, ActionTTL: time.Hour}, sweepNow)
	if err != nil {
		t.Fatal(err)
	}

	return counts
}

// ended reads how row id ended: its reason and who closed it, empty while it is open.
func ended(t *testing.T, db *sql.DB, id int64) string {
	t.Helper()

	return line(t, db, `SELECT reason || '|' || closed_by FROM delivery WHERE id = ?`, id)
}

// open says row id is still open: queued or delivered, or a conversation not closed.
func isOpen(t *testing.T, db *sql.DB, id int64) bool {
	t.Helper()

	return line(t, db, `SELECT transport IN ('queued', 'delivered') OR coalesce(conversation, '') = 'open' FROM delivery WHERE id = ?`, id) == "1"
}

func question(t *testing.T, db *sql.DB, r *bus.Row) int64 {
	t.Helper()

	r.Kind, r.Transport = bus.KindQuestion, bus.TransportDelivered

	return ins(t, db, r)
}

func TestSweepClosesRunRowToUnknownAgent(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{agents: map[string]bool{"keeper": true}}

	known := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "keeper", At: sweepOld})
	gone := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "ghost", At: sweepOld})
	asked := question(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "ghost", At: sweepOld})
	fresh := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "ghost", At: sweepNow - 5})

	counts := sweep(t, db, l)

	if counts[bus.ReasonRecipientGone] != 2 {
		t.Errorf("counts %v; want two rows of recipient gone", counts)
	}

	for _, id := range []int64{gone, asked} {
		if got := ended(t, db, id); got != "recipient gone|patrol" || isOpen(t, db, id) {
			t.Errorf("row %d ended %q; want it closed as recipient gone by patrol", id, got)
		}
	}

	want(t, db, asked, "read closed", 0)

	for _, id := range []int64{known, fresh} {
		if !isOpen(t, db, id) {
			t.Errorf("row %d closed; want it open", id)
		}
	}
}

func TestSweepClosesSessionRowWithoutSession(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{sessions: map[string]bool{"alive": true}, tasks: map[string]taskAt{"K-9": {stage: "parts"}}}

	row := func(to string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: to, Sender: "patrol", At: sweepOld})
	}

	gone, alive := row("item:4:coder:1"), row("alive")
	planner, chat := row("K-9"), row("chat-K-9")
	note := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", At: sweepOld})
	reply := row(bus.SubscriberUser)

	counts := sweep(t, db, l)

	if counts[bus.ReasonRecipientGone] != 1 || ended(t, db, gone) != "recipient gone|patrol" || isOpen(t, db, gone) {
		t.Errorf("counts %v, row %q; want the row to the missing session closed", counts, ended(t, db, gone))
	}

	for _, id := range []int64{alive, planner, chat, note, reply} {
		if !isOpen(t, db, id) {
			t.Errorf("row %d closed; want it open", id)
		}
	}
}

func TestSweepClosesRowsAboutSettledOrDeletedItem(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{items: map[int64]string{5: "done", 7: "working"}}

	settled := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Item: 5, At: sweepOld})
	deleted := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Item: 6, At: sweepOld})
	live := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Item: 7, At: sweepOld})
	message := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Item: 5, Transport: bus.TransportDelivered, At: sweepOld})
	call := question(t, db, &bus.Row{Channel: bus.ChannelCall, Recipient: "mechanic", Item: 5, At: sweepNow - 5})

	counts := sweep(t, db, l)

	if counts[bus.ReasonItemSettled] != 1 || counts[bus.ReasonItemDeleted] != 1 {
		t.Errorf("counts %v; want one row per reason", counts)
	}

	if got := ended(t, db, settled); got != "item settled|patrol" {
		t.Errorf("row about a settled item ended %q", got)
	}

	if got := ended(t, db, deleted); got != "item deleted|patrol" {
		t.Errorf("row about a deleted item ended %q", got)
	}

	for _, id := range []int64{live, message, call} {
		if !isOpen(t, db, id) {
			t.Errorf("row %d closed; want it open", id)
		}
	}
}

func TestSweepKeepsPatrolMessageOfEndedItem(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{agents: map[string]bool{"foreman": true}, items: map[int64]string{5: "done"}}

	done := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "foreman", Sender: bus.SubscriberPatrol, Item: 5, At: sweepNow - 5})
	deleted := ins(t, db, &bus.Row{Channel: bus.ChannelRun, Recipient: "foreman", Sender: bus.SubscriberPatrol, Item: 6, At: sweepNow - 5})

	sweep(t, db, l)

	for _, id := range []int64{done, deleted} {
		if !isOpen(t, db, id) {
			t.Errorf("row %d closed; want it queued", id)
		}
	}
}

func TestSweepClosesRowsAboutPurgedTask(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{tasks: map[string]taskAt{"K-2": {stage: "parts"}}}

	purged := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Task: "K-1", At: sweepOld})
	live := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Task: "K-2", At: sweepOld})

	counts := sweep(t, db, l)

	if counts[bus.ReasonTaskPurged] != 1 || ended(t, db, purged) != "task purged|patrol" || !isOpen(t, db, live) {
		t.Errorf("counts %v, purged %q; want only the row about the purged task closed", counts, ended(t, db, purged))
	}
}

func TestSweepClosesDoneTaskRowsBeforeStageAt(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{sessions: map[string]bool{"K-2": true}, tasks: map[string]taskAt{"K-2": {stage: "done", at: sweepOld + 100}}}

	before := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Task: "K-2", At: sweepOld})
	message := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "K-2", Sender: "user", Task: "K-2", Transport: bus.TransportDelivered,
		At: sweepOld})
	after := question(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: "user", Task: "K-2", At: sweepOld + 200})
	reply := ins(t, db, &bus.Row{Channel: bus.ChannelNote, Kind: bus.KindReply, Recipient: "user", Sender: "K-2", Task: "K-2",
		Transport: bus.TransportDelivered, At: sweepOld})

	counts := sweep(t, db, l)

	want(t, db, reply, "delivered", 0)

	if counts[bus.ReasonTaskDone] != 2 {
		t.Errorf("counts %v; want the two rows from before the stage", counts)
	}

	for _, id := range []int64{before, message} {
		if got := ended(t, db, id); got != "task done|patrol" || isOpen(t, db, id) {
			t.Errorf("row %d ended %q; want it closed as task done", id, got)
		}
	}

	if !isOpen(t, db, after) {
		t.Error("a row from after the task reached done was closed")
	}
}

func TestSweepKeepsTidyMessageOfDoneTask(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{sessions: map[string]bool{"K-2": true}, tasks: map[string]taskAt{"K-2": {stage: "done", at: sweepNow}}}

	tidy := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "K-2", Sender: "patrol", Task: "K-2",
		Blocks: bus.TextBlocks("Next items: Jira status of K-2 is now Done. Check how the task stands"), Transport: bus.TransportDelivered,
		At: sweepOld})

	counts := sweep(t, db, l)

	if counts[bus.ReasonTaskDone] != 0 || !isOpen(t, db, tidy) {
		t.Errorf("counts %v, tidy row %q; want the Next items message kept open", counts, ended(t, db, tidy))
	}
}

func TestSweepKeepsRolloutRowsOfDoneTask(t *testing.T) {
	t.Parallel()

	db := open(t)
	rollout := "rollout:svc:prod:abc"
	l := lookup{sessions: map[string]bool{"K-2": true, rollout: true}, tasks: map[string]taskAt{"K-2": {stage: "done", at: sweepNow}}}

	to := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: rollout, Sender: "patrol", Task: "K-2",
		Transport: bus.TransportDelivered, At: sweepOld})
	from := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "K-2", Sender: rollout, Task: "K-2",
		Transport: bus.TransportDelivered, At: sweepOld})

	counts := sweep(t, db, l)

	if counts[bus.ReasonTaskDone] != 0 || !isOpen(t, db, to) || !isOpen(t, db, from) {
		t.Errorf("counts %v; want the rows to and from the rollout kept open", counts)
	}
}

func TestSweepFailsRowsOutOfAttempts(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{sessions: map[string]bool{"r": true}}
	ctx := t.Context()

	spent := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Transport: bus.TransportDelivered, At: sweepOld})
	left := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Transport: bus.TransportDelivered, At: sweepOld})
	waiting := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Transport: bus.TransportDelivered, At: sweepOld})

	for range 3 {
		if err := bus.Attempted(ctx, db, []int64{spent}, 9); err != nil {
			t.Fatal(err)
		}

		if err := bus.Attempted(ctx, db, []int64{waiting}, sweepNow+60); err != nil {
			t.Fatal(err)
		}
	}

	if err := bus.Attempted(ctx, db, []int64{left}, 9); err != nil {
		t.Fatal(err)
	}

	counts := sweep(t, db, l)

	if counts[bus.ReasonAttempts] != 1 {
		t.Errorf("counts %v; want one row failed", counts)
	}

	want(t, db, spent, "failed", 3)
	want(t, db, left, "delivered", 1)
	want(t, db, waiting, "delivered", 3)

	if got := line(t, db, `SELECT last_error || '|' || reason || '|' || failed_at FROM delivery WHERE id = ?`, spent); got != "not read after 3 attempts|attempts|100000" {
		t.Errorf("failed row is %q; want its error, reason and time", got)
	}

	if again := sweep(t, db, l); again[bus.ReasonAttempts] != 0 {
		t.Errorf("a second pass counts %v; want none", again)
	}
}

func TestSweepFailsSeenSessionRowUnanswered(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{sessions: map[string]bool{"r": true}}
	ctx := t.Context()

	seen := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Transport: bus.TransportDelivered, At: sweepOld})
	unseen := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Transport: bus.TransportDelivered, At: sweepOld})

	if _, err := db.ExecContext(ctx, `UPDATE delivery SET read_at = ? WHERE id = ?`, sweepOld, seen); err != nil {
		t.Fatal(err)
	}

	for range 3 {
		if err := bus.Attempted(ctx, db, []int64{seen, unseen}, 9); err != nil {
			t.Fatal(err)
		}
	}

	counts := sweep(t, db, l)

	if counts[bus.ReasonUnanswered] != 1 || counts[bus.ReasonAttempts] != 1 {
		t.Errorf("counts %v; want one row unanswered and one out of attempts", counts)
	}

	want(t, db, seen, "failed", 3)
	want(t, db, unseen, "failed", 3)

	if got := line(t, db, `SELECT last_error || '|' || reason FROM delivery WHERE id = ?`, seen); got != "not marked after 3 attempts|unanswered" {
		t.Errorf("seen row is %q; want its error and reason unanswered", got)
	}

	if got := line(t, db, `SELECT reason FROM delivery WHERE id = ?`, unseen); got != "attempts" {
		t.Errorf("unseen row reason %q; want attempts", got)
	}
}

func TestSweepClosesUnansweredSessionAction(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{sessions: map[string]bool{"r": true}}

	add := func(kind string, readAt int64) int64 {
		id := ins(t, db, &bus.Row{Channel: bus.ChannelSession, Recipient: "r", Sender: "patrol", Kind: kind,
			Transport: bus.TransportDelivered, At: sweepNow - 48*3600})

		if readAt > 0 {
			if _, err := (bus.SessionInbox{}).ReadOne(t.Context(), db, id, readAt); err != nil {
				t.Fatal(err)
			}
		}

		return id
	}

	stale := add(bus.KindAction, sweepNow-2*3600)
	recent := add(bus.KindAction, sweepNow-60)
	unread := add(bus.KindAction, 0)
	message := add(bus.KindMessage, sweepNow-2*3600)

	counts := sweep(t, db, l)

	if counts[bus.ReasonUnanswered] != 1 {
		t.Errorf("counts %v; want one unanswered action", counts)
	}

	if got := ended(t, db, stale); got != "unanswered|patrol" || isOpen(t, db, stale) {
		t.Errorf("action read long ago ended %q; want it closed as unanswered by patrol", got)
	}

	want(t, db, stale, "read closed", 0)

	for _, id := range []int64{recent, unread, message} {
		if !isOpen(t, db, id) {
			t.Errorf("row %d closed; want it open", id)
		}
	}

	if again := sweep(t, db, l); again[bus.ReasonUnanswered] != 0 {
		t.Errorf("a second pass counts %v; want none", again)
	}
}

func TestSweepLeavesOldUserMessages(t *testing.T) {
	t.Parallel()

	db := open(t)

	add := func(kind string) int64 {
		return ins(t, db, &bus.Row{Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "patrol", Kind: kind,
			Transport: bus.TransportDelivered, At: 1})
	}

	message, action := add(bus.KindMessage), add(bus.KindAction)

	counts := sweep(t, db, lookup{})
	if len(counts) != 0 {
		t.Errorf("counts %v; want none", counts)
	}

	want(t, db, message, "delivered", 0)
	want(t, db, action, "delivered open", 0)
}

func TestSweepClosesLostCall(t *testing.T) {
	t.Parallel()

	db := open(t)
	l := lookup{}

	lost := question(t, db, &bus.Row{Channel: bus.ChannelCall, Recipient: "mechanic", Sender: "user", At: sweepNow - 11*60})
	young := question(t, db, &bus.Row{Channel: bus.ChannelCall, Recipient: "mechanic", Sender: "user", At: sweepNow - 9*60})

	counts := sweep(t, db, l)

	if counts[bus.ReasonLost] != 1 {
		t.Errorf("counts %v; want one lost call", counts)
	}

	if got := ended(t, db, lost); got != "lost|patrol" || isOpen(t, db, lost) {
		t.Errorf("old call ended %q; want it closed as lost by patrol", got)
	}

	if !isOpen(t, db, young) {
		t.Error("a call younger than the TTL was closed")
	}
}
