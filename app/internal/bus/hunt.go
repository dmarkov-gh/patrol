package bus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"patrol/internal/store"
)

// huntHead opens the body of the message that asks for a bug hunt.
const huntHead = "Bug hunt #"

var huntBody = regexp.MustCompile(`^` + huntHead + `(\d+):`)

// HuntBody is the message that asks for hunt id; text names what it reads.
func HuntBody(id int64, text string) string {
	return fmt.Sprintf("%s%d: %s", huntHead, id, text)
}

// HuntID is the hunt a message asks for; false for any other body and for a sender other than patrol.
func HuntID(sender, body string) (int64, bool) {
	m := huntBody.FindStringSubmatch(body)
	if m == nil || sender != SubscriberPatrol {
		return 0, false
	}

	id, err := strconv.ParseInt(m[1], 10, 64)

	return id, err == nil
}

// HuntMessage is where a hunt's message stands; Run is the run that took it last, 0 for none.
type HuntMessage struct {
	Transport string
	Reason    string
	Run       int64
}

// HuntMessageAt reads the message id; false once its row is gone.
func HuntMessageAt(ctx context.Context, q store.Querier, id int64) (m HuntMessage, found bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT transport, coalesce(reason, ''), coalesce(taken_by_run, 0) FROM delivery WHERE id = ?`, id).
		Scan(&m.Transport, &m.Reason, &m.Run)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}

	if err != nil {
		return m, false, fmt.Errorf("hunt message %d: %w", id, err)
	}

	return m, true, nil
}

// QueueHunt queues hunt id for agent in q's transaction and returns the message's id.
func QueueHunt(ctx context.Context, q store.Querier, agent string, id int64, text string, at time.Time) (int64, error) {
	return Insert(ctx, q, &Row{At: at.Unix(), Channel: ChannelRun, Recipient: agent, Sender: SubscriberPatrol,
		Blocks: TextBlocks(HuntBody(id, text)), Expects: ExpectsAnswer})
}
