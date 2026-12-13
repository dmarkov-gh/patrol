package bus

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"patrol/internal/store"
)

// Lookup is what the sweep asks of the rest of the app: which recipients, items and tasks still exist.
type Lookup interface {
	AgentKnown(name string) bool
	SessionExists(ctx context.Context, name string) (bool, error)
	ItemState(ctx context.Context, id int64) (state string, found bool, err error)
	TaskStage(ctx context.Context, key string) (stage string, stageAt int64, found bool, err error)
}

// SweepLimits are the attempts after which a row fails and the TTLs of a call row and a read session action.
type SweepLimits struct {
	Attempts int
	CallTTL  time.Duration
	// ActionTTL counts from the read.
	ActionTTL time.Duration
}

const (
	sweepBy = SubscriberPatrol
	// tidyTag starts the message that asks a done task's planner to close its Next items.
	tidyTag     = "Next items:"
	rolloutMark = "rollout:"
	stageDone   = "done"
	// goneGrace keeps the sweep off a row to a recipient that may be about to start.
	goneGrace = time.Minute
)

// sweepRow is an open row the sweep looks at.
type sweepRow struct {
	id, at, attempts, timeoutAt, item int64
	readAt                            int64
	task, channel, kind               string
	recipient, sender                 string
	transport                         string
	body                              string
	conversation                      bool
}

// settledItem says an item's state is one that ends its rows.
func settledItem(state string) bool {
	return state == "done" || state == "wontfix" || state == "merged"
}

// Sweep takes one pass over the open rows, proposals and instructions apart: it closes those whose recipient, item or task is
// gone and fails those out of attempts. It returns how many rows each reason took.
func Sweep(ctx context.Context, q store.Querier, l Lookup, lim SweepLimits, now int64) (map[string]int64, error) {
	rows, err := store.All(ctx, q, func(sc store.Scanner) (sweepRow, error) {
		var r sweepRow

		var conv string

		err := sc.Scan(&r.id, &r.at, &r.attempts, &r.timeoutAt, &r.item, &r.task, &r.channel, &r.kind, &r.readAt, &r.recipient, &r.sender,
			&r.transport, &conv, &r.body)
		r.conversation = conv == ConversationOpen

		return r, err
	}, `SELECT id, at, attempts, timeout_at, item, task, channel, kind, read_at, recipient, sender, transport,
			COALESCE(conversation, ''), substr(body, 1, ?)
		FROM delivery WHERE kind NOT IN ('proposal', 'instruction') AND (transport IN ('queued', 'delivered') OR conversation = 'open')
		ORDER BY id`, len(tidyTag))
	if err != nil {
		return nil, fmt.Errorf("open deliveries: %w", err)
	}

	s := &sweep{q: q, l: l, lim: lim, now: now, counts: map[string]int64{}, items: map[int64]string{}, tasks: map[string]taskInfo{},
		topics: map[Topic]bool{}, recipients: map[string]bool{}}

	for i := range rows {
		s.errs = append(s.errs, s.row(ctx, &rows[i]))
	}

	return s.counts, errors.Join(s.errs...)
}

type taskInfo struct {
	stage string
	at    int64
	found bool
}

// sweep is one pass: the answers it already has and the counts it keeps.
type sweep struct {
	q      store.Querier
	l      Lookup
	lim    SweepLimits
	now    int64
	counts map[string]int64
	errs   []error
	items  map[int64]string
	tasks  map[string]taskInfo
	// topics holds the topics whose open conversations were closed already.
	topics map[Topic]bool
	// recipients says, by channel/name, whether a run row's agent or a session row's session exists.
	recipients map[string]bool
}

// row applies the first rule that holds for r.
func (s *sweep) row(ctx context.Context, r *sweepRow) error {
	if r.channel == ChannelCall {
		return s.lost(ctx, r)
	}

	if gone, err := s.recipientGone(ctx, r); gone || err != nil {
		return err
	}

	if ended, err := s.subjectEnded(ctx, r); ended || err != nil {
		return err
	}

	if done, err := s.expired(ctx, r); done || err != nil {
		return err
	}

	if s.spent(r) {
		return s.fail(ctx, r)
	}

	return nil
}

// expired applies the TTL rule: an unanswered session action.
func (s *sweep) expired(ctx context.Context, r *sweepRow) (bool, error) {
	return s.unanswered(ctx, r)
}

// unanswered closes a session action that was read longer than the action TTL ago and has no answer.
func (s *sweep) unanswered(ctx context.Context, r *sweepRow) (bool, error) {
	if s.lim.ActionTTL <= 0 || r.channel != ChannelSession || r.kind != KindAction || r.transport != TransportDelivered ||
		!r.conversation || r.readAt <= 0 || r.readAt+int64(s.lim.ActionTTL/time.Second) > s.now {
		return false, nil
	}

	return true, s.closeRow(ctx, r, ReasonUnanswered)
}

// spent says an open row is at the attempt limit and the timeout of its last attempt has passed.
func (s *sweep) spent(r *sweepRow) bool {
	open := r.transport == TransportQueued || r.transport == TransportDelivered

	return open && s.lim.Attempts > 0 && r.attempts >= int64(s.lim.Attempts) && r.timeoutAt <= s.now
}

// lost closes a call row older than the call TTL: the ask that held it died.
func (s *sweep) lost(ctx context.Context, r *sweepRow) error {
	if s.lim.CallTTL <= 0 || r.at+int64(s.lim.CallTTL/time.Second) > s.now || !r.conversation {
		return nil
	}

	ok, err := Close(ctx, s.q, r.id, ReasonLost, sweepBy, s.now)
	if ok {
		s.counts[ReasonLost]++
	}

	return err
}

// fail takes a row out of attempts to failed: unanswered when its session saw it, else attempts.
func (s *sweep) fail(ctx context.Context, r *sweepRow) error {
	reason, lastError := ReasonAttempts, "not read after %d attempts"
	if r.channel == ChannelSession && r.readAt > 0 {
		reason, lastError = ReasonUnanswered, "not marked after %d attempts"
	}

	n, err := count(ctx, s.q, fmt.Sprintf("fail delivery %d", r.id), `UPDATE delivery SET transport = 'failed', failed_at = ?, last_error = ?,
		reason = ? WHERE id = ? AND transport IN ('queued', 'delivered')`,
		s.now, fmt.Sprintf(lastError, r.attempts), reason, r.id)
	s.counts[reason] += n

	return err
}

// recipientGone closes the row when its recipient is an agent or a session that does not exist; the user is never gone.
func (s *sweep) recipientGone(ctx context.Context, r *sweepRow) (bool, error) {
	if r.recipient == SubscriberUser || r.at+int64(goneGrace/time.Second) > s.now || r.channel != ChannelRun && r.channel != ChannelSession {
		return false, nil
	}

	lives, err := s.recipientLives(ctx, r)
	if lives || err != nil {
		return false, err
	}

	return true, s.closeRow(ctx, r, ReasonRecipientGone)
}

// recipientLives says the agent of a run row or the session of a session row exists.
func (s *sweep) recipientLives(ctx context.Context, r *sweepRow) (bool, error) {
	known, seen := s.recipients[r.channel+"/"+r.recipient]
	if seen {
		return known, nil
	}

	if r.channel == ChannelRun {
		known = s.l.AgentKnown(r.recipient)
	} else {
		var err error

		if known, err = s.sessionLives(ctx, r.recipient); err != nil {
			return false, err
		}
	}

	s.recipients[r.channel+"/"+r.recipient] = known

	return known, nil
}

// sessionLives: the session has a row, or the name is a live task's planner or chat that has not started yet.
func (s *sweep) sessionLives(ctx context.Context, name string) (bool, error) {
	ok, err := s.l.SessionExists(ctx, name)
	if err != nil || ok {
		return ok, err
	}

	t, err := s.task(ctx, strings.TrimPrefix(name, "chat-"))

	return t.found, err
}

func (s *sweep) task(ctx context.Context, key string) (taskInfo, error) {
	if t, ok := s.tasks[key]; ok {
		return t, nil
	}

	stage, at, found, err := s.l.TaskStage(ctx, key)
	if err != nil {
		return taskInfo{}, fmt.Errorf("task %s: %w", key, err)
	}

	t := taskInfo{stage: stage, at: at, found: found}
	s.tasks[key] = t

	return t, nil
}

// subjectEnded closes the row, or the open conversations about its topic, when its item or task has ended.
func (s *sweep) subjectEnded(ctx context.Context, r *sweepRow) (bool, error) {
	switch {
	case r.item != 0:
		return s.itemEnded(ctx, r)
	case r.task != "":
		return s.taskEnded(ctx, r)
	}

	return false, nil
}

func (s *sweep) itemEnded(ctx context.Context, r *sweepRow) (bool, error) {
	state, ok := s.items[r.item]
	if !ok {
		got, found, err := s.l.ItemState(ctx, r.item)
		if err != nil {
			return false, fmt.Errorf("item %d: %w", r.item, err)
		}

		if found {
			state = got
		}

		s.items[r.item] = state
	}

	switch {
	case state == "":
		return s.closeTopic(ctx, r, Topic{Item: r.item}, ReasonItemDeleted)
	case settledItem(state):
		return s.closeTopic(ctx, r, Topic{Item: r.item}, ReasonItemSettled)
	}

	return false, nil
}

func (s *sweep) taskEnded(ctx context.Context, r *sweepRow) (bool, error) {
	t, err := s.task(ctx, r.task)
	if err != nil {
		return false, err
	}

	switch {
	case !t.found:
		return s.closeTopic(ctx, r, Topic{Task: r.task}, ReasonTaskPurged)
	case t.stage == stageDone:
		return s.closeDone(ctx, r, t.at)
	}

	return false, nil
}

// closeTopic closes the open conversations about the topic once; the row is ended when it holds one.
func (s *sweep) closeTopic(ctx context.Context, r *sweepRow, t Topic, reason string) (bool, error) {
	if !s.topics[t] {
		s.topics[t] = true

		n, err := CloseAbout(ctx, s.q, t, reason, sweepBy, s.now)
		s.counts[reason] += n

		if err != nil {
			return r.conversation, err
		}
	}

	return r.conversation, nil
}

// closeDone closes a row about a done task that was created before the task reached done, but not the message that asks its
// planner to close the Next items, a rollout's or a reply to the user.
func (s *sweep) closeDone(ctx context.Context, r *sweepRow, stageAt int64) (bool, error) {
	tidy := r.sender == SubscriberPatrol && strings.HasPrefix(r.body, tidyTag)
	rollout := strings.HasPrefix(r.recipient, rolloutMark) || strings.HasPrefix(r.sender, rolloutMark)
	userReply := r.kind == KindReply && r.recipient == SubscriberUser

	if r.at >= stageAt || tidy || rollout || userReply {
		return false, nil
	}

	return true, s.closeRow(ctx, r, ReasonTaskDone)
}

// closeRow reads the row, closing its conversation when it has one, with reason.
func (s *sweep) closeRow(ctx context.Context, r *sweepRow, reason string) error {
	n, err := count(ctx, s.q, fmt.Sprintf("close delivery %d", r.id), `UPDATE delivery SET transport = 'read',
		read_at = CASE WHEN read_at = 0 THEN ? ELSE read_at END, delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END,
		conversation = CASE WHEN conversation IS NULL THEN NULL ELSE 'closed' END, closed_at = ?, reason = ?, closed_by = ?
		WHERE id = ? AND (transport IN ('queued', 'delivered') OR conversation = 'open')`,
		s.now, s.now, s.now, reason, sweepBy, r.id)
	s.counts[reason] += n

	return err
}
