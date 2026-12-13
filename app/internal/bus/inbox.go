package bus

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/store"
)

// SessionInbox is the inbox of the rows of channel session: typed through cmux, seen by the turn they start, read once marked.
type SessionInbox struct{}

// ReadOne takes a queued or delivered row to delivered with read_at set; false when it is neither.
func (SessionInbox) ReadOne(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET transport = 'delivered', read_at = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE id = ? AND channel = ? AND transport IN ('queued', 'delivered')`, at, at, id, ChannelSession)
}

// ReadTurn marks the recipient's delivered rows its current turn has read and returns how many; they stay delivered.
func (SessionInbox) ReadTurn(ctx context.Context, q store.Querier, recipient string, at int64) (int64, error) {
	return count(ctx, q, "read "+recipient, `UPDATE delivery SET read_at = ?
		WHERE channel = ? AND recipient = ? AND transport = 'delivered' AND read_at = 0`, at, ChannelSession, recipient)
}

// owesReply holds for a row that expects an answer and has no conversation or an open one.
const owesReply = `expects = 'answer' AND (conversation IS NULL OR conversation = 'open')`

// Seen is a row a session read and has not marked; Owes holds when it asks for a reply, not only a mark.
type Seen struct {
	ID                 int64
	Kind, Sender, Body string
	Owes               bool
}

// Seen lists the recipient's read, still delivered rows.
func (SessionInbox) Seen(ctx context.Context, q store.Querier, recipient string) ([]Seen, error) {
	rows, err := store.All(ctx, q, func(sc store.Scanner) (Seen, error) {
		var s Seen

		err := sc.Scan(&s.ID, &s.Kind, &s.Sender, &s.Body, &s.Owes)

		return s, err
	}, `SELECT id, kind, sender, body, (`+owesReply+`) FROM delivery
		WHERE channel = ? AND recipient = ? AND transport = 'delivered' AND read_at > 0 ORDER BY id`,
		ChannelSession, recipient)
	if err != nil {
		return nil, fmt.Errorf("seen %s: %w", recipient, err)
	}

	return rows, nil
}

// Ack takes a queued or delivered row to read; false when it is neither.
func (SessionInbox) Ack(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET transport = 'read', read_at = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE id = ? AND channel = ? AND transport IN ('queued', 'delivered')`, at, at, id, ChannelSession)
}

// Reopen gives the recipient's delivered rows under the attempts limit back to the queue; attempts stay.
func (SessionInbox) Reopen(ctx context.Context, q store.Querier, recipient string, attempts int) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET transport = 'queued', delivered_at = 0, read_at = 0
		WHERE channel = ? AND recipient = ? AND transport = 'delivered' AND attempts < ?`, ChannelSession, recipient, attempts)
	if err != nil {
		return fmt.Errorf("reopen %s: %w", recipient, err)
	}

	return nil
}

// ReasonUnanswered is the reason of a run message that failed and of a session action the sweep closed, both with no answer.
const ReasonUnanswered = "unanswered"

// RunInbox is the inbox of the rows of channel run: claimed by an agent run; a row the run leaves unnamed goes back to the
// queue once and then fails.
type RunInbox struct{}

// Claim hands a queued run message to run, delivered; false when another run took it, it is not yet due or its check is closed.
func (RunInbox) Claim(ctx context.Context, q store.Querier, id, run, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET transport = 'delivered', taken_by_run = ?, delivered_at = ?
		WHERE id = ? AND channel = ? AND transport = 'queued' AND not_before <= ? AND `+claimable(""), run, at, id, ChannelRun, at)
}

// ClaimReads hands run the agent's due rows that need only a read, queued, delivered untaken or left by an ended run;
// it returns how many.
func (RunInbox) ClaimReads(ctx context.Context, q store.Querier, agent string, run, at int64) (int64, error) {
	return count(ctx, q, fmt.Sprintf("claim reads of run %d", run), `UPDATE delivery SET transport = 'delivered', taken_by_run = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE channel = 'run' AND recipient = ? AND transport IN ('queued', 'delivered') AND not_before <= ?
			AND (taken_by_run IS NULL OR taken_by_run IN (SELECT id FROM area_run WHERE ended > 0))
			AND `+readOnly+` AND `+RunMessages(""), run, at, agent, at)
}

// Release queues the run's first-time messages again, attempt counted, and fails the others with why; a row that needs
// only a read goes back untaken, no attempt counted. It returns how many queued.
func (in RunInbox) Release(ctx context.Context, q store.Querier, run, at int64, why string) (int64, error) {
	_, err := count(ctx, q, fmt.Sprintf("release reads of run %d", run), `UPDATE delivery SET transport = 'queued',
		taken_by_run = NULL, delivered_at = 0
		WHERE channel = 'run' AND transport = 'delivered' AND taken_by_run = ? AND `+readOnly, run)
	if err != nil {
		return 0, err
	}

	return in.settle(ctx, q, run, at, why)
}

// Defer makes the run's rows that Release is about to requeue due no earlier than until.
func (RunInbox) Defer(ctx context.Context, q store.Querier, run, until int64) error {
	_, err := count(ctx, q, fmt.Sprintf("defer run %d", run), `UPDATE delivery SET not_before = ?
		WHERE channel = 'run' AND transport = 'delivered' AND taken_by_run = ? AND not_before < ?
			AND (attempts = 0 OR (`+readOnly+`))`, until, run, until)

	return err
}

// Settle reads the run's triage rows and rows that need only a read and puts its other delivered messages, which it did not name,
// through Release's requeue-once-then-fail; it returns how many queued.
func (in RunInbox) Settle(ctx context.Context, q store.Querier, run, at int64) (int64, error) {
	_, err := count(ctx, q, fmt.Sprintf("read run %d", run), `UPDATE delivery SET transport = 'read', read_at = ?
		WHERE channel = 'run' AND transport = 'delivered' AND taken_by_run = ? AND (`+readOnly+` OR `+triageRow+`)`, at, run)
	if err != nil {
		return 0, err
	}

	return in.settle(ctx, q, run, at, fmt.Sprintf("run %d ended without answering", run))
}

// settle requeues the delivered run messages of run that were never attempted and fails the rest of them with why,
// the rows that need only a read left out.
func (RunInbox) settle(ctx context.Context, q store.Querier, run, at int64, why string) (int64, error) {
	n, err := count(ctx, q, fmt.Sprintf("release run %d", run), `UPDATE delivery SET transport = 'queued', taken_by_run = NULL,
		attempts = attempts + 1, delivered_at = 0
		WHERE channel = 'run' AND transport = 'delivered' AND attempts = 0 AND NOT `+readOnly+` AND taken_by_run = ?`, run)
	if err != nil {
		return 0, err
	}

	_, err = count(ctx, q, fmt.Sprintf("fail run %d", run), `UPDATE delivery SET transport = 'failed', failed_at = ?, last_error = ?,
		reason = '`+ReasonUnanswered+`'
		WHERE channel = 'run' AND transport = 'delivered' AND NOT `+readOnly+` AND taken_by_run = ?`, at, why, run)

	return n, err
}

// UserInbox is the inbox of the user's messages: read when the user marks them read.
type UserInbox struct{}

// Read takes the open messages of ids that have no conversation to read and returns how many; a question or action keeps its state.
func (UserInbox) Read(ctx context.Context, q store.Querier, ids []int64, at int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	args := []any{at, at}
	for _, id := range ids {
		args = append(args, id)
	}

	return count(ctx, q, "read user rows", `UPDATE delivery SET transport = 'read', read_at = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE recipient = 'user' AND kind IN ('message', 'reply') AND conversation IS NULL AND transport IN ('queued', 'delivered')
			AND id IN (?`+strings.Repeat(`, ?`, len(ids)-1)+`)`, args...)
}

// UserMessages are the newest limit messages to the user about a run of agent sent at or before at (0: any), open and read, oldest first.
func UserMessages(ctx context.Context, q store.Querier, agent string, at int64, limit int) ([]Thread, error) {
	out, err := store.All(ctx, q, scanThread, `SELECT `+threadColumns()+` FROM delivery d JOIN area_run r ON r.id = d.about_run
		WHERE d.recipient = 'user' AND d.kind IN ('message', 'reply') AND d.conversation IS NULL
			AND d.transport IN ('queued', 'delivered', 'read') AND r.area = ? AND (? = 0 OR d.at <= ?)
		ORDER BY d.id DESC LIMIT ?`, agent, at, at, limit)
	if err != nil {
		return nil, fmt.Errorf("messages to the user from %s: %w", agent, err)
	}

	slices.Reverse(out)

	return out, nil
}
