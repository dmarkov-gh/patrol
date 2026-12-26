// Package bus keeps deliveries (one row per message, with a transport and a conversation) and the subscriptions that create them.
package bus

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/store"
)

// The channel says who reads a row: a run, a session, the user's notes; an item's comments and a call have no queue.
const (
	ChannelRun     = "run"
	ChannelSession = "session"
	ChannelNote    = "note"
	ChannelItem    = "item"
	ChannelCall    = "call"
)

// Transport goes queued, delivered once handed over, then read once the recipient has it or failed once runs gave up.
const (
	TransportQueued    = "queued"
	TransportDelivered = "delivered"
	TransportRead      = "read"
	TransportFailed    = "failed"
)

// Conversation is where the question of a row of a ConversationKinds kind stands; other rows have none.
const (
	ConversationOpen     = "open"
	ConversationAnswered = "answered"
	ConversationClosed   = "closed"
)

// The kind says what a row is.
const (
	KindMessage  = "message"
	KindQuestion = "question"
	KindReply    = "reply"
	KindDeep     = "deep"
	KindAction   = "action"

	KindProposal    = "proposal"
	KindInstruction = "instruction"

	noObject = "{}"
)

// Unbound is the NotBefore of a row no time is set for yet: no run is handed it.
const Unbound int64 = math.MaxInt64

// Row is a message to write; zero Transport is queued, Kind message, Payload `{}`, NotBefore due at once, TakenByRun, Item, AboutRun none.
type Row struct {
	CauseEvent        int64
	CauseSubscription int64
	CauseDelivery     int64
	CauseStep         int64 // the item step that sent it
	NotBefore         int64
	At                int64
	Channel           string
	Recipient         string
	Sender            string
	Blocks            Blocks
	Expects           Expects
	Transport         string
	TakenByRun        int64
	AboutRun          int64
	Kind              string
	ReplyTo           int64
	Payload           string
	Item              int64
	Task              string
	Ref               string
}

// ErrExpects is an expectation other than answer, ack or none.
var ErrExpects = errors.New("unknown expectation")

// Insert refuses invalid blocks or expects, else writes r on q, so it joins the caller's transaction; it returns the new id.
func Insert(ctx context.Context, q store.Querier, r *Row) (int64, error) {
	if err := r.Blocks.Validate(r.Sender == SubscriberPatrol); err != nil {
		return 0, fmt.Errorf("deliver to %s: %w", r.Recipient, err)
	}

	if !slices.Contains([]Expects{ExpectsAnswer, ExpectsAck, ExpectsNone}, r.Expects) {
		return 0, fmt.Errorf("deliver to %s: %w %q", r.Recipient, ErrExpects, r.Expects)
	}

	b, err := withMeta(ctx, q, r)
	if err != nil {
		return 0, fmt.Errorf("deliver to %s: %w", r.Recipient, err)
	}

	blocks, err := json.Marshal(b)
	if err != nil {
		return 0, fmt.Errorf("deliver to %s: %w", r.Recipient, err)
	}

	transport, kind, payload := cmp.Or(r.Transport, TransportQueued), cmp.Or(r.Kind, KindMessage), cmp.Or(r.Payload, noObject)

	var (
		run, conversation any
		delivered, readAt int64
	)

	if r.TakenByRun != 0 {
		run = r.TakenByRun
	}

	if slices.Contains(ConversationKinds(), kind) {
		conversation = ConversationOpen
	}

	if transport != TransportQueued {
		delivered = r.At
	}

	if transport == TransportRead {
		readAt = r.At
	}

	res, err := store.Exec(ctx, q, `INSERT INTO delivery
		(at, channel, recipient, sender, body, blocks, expects, taken_by_run, transport, conversation, delivered_at, read_at,
		 cause_event, cause_subscription, cause_delivery, cause_step, kind, reply_to, item, task, about_run, ref, payload, not_before)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.At, r.Channel, r.Recipient, r.Sender, bodyText(b), string(blocks), string(r.Expects), run, transport, conversation,
		delivered, readAt, r.CauseEvent, r.CauseSubscription, r.CauseDelivery, r.CauseStep, kind, r.ReplyTo, r.Item, r.Task, r.AboutRun, r.Ref,
		payload, r.NotBefore)
	if err != nil {
		return 0, fmt.Errorf("deliver to %s: %w", r.Recipient, err)
	}

	id, _ := res.LastInsertId()

	return id, nil
}

// bodyText is b's Plain without its file refs, which Attach names, and without an answer that only picks an option.
//
//nolint:gocritic // a Blocks is passed as a value
func bodyText(b Blocks) string {
	b.Refs = slices.DeleteFunc(slices.Clone(b.Refs), func(r Ref) bool { return r.Kind == RefFile })

	if b.Answer != nil && strings.TrimSpace(b.Answer.Text) == "" {
		b.Answer = nil
	}

	return b.Plain()
}

// TextBlocks is a text block of markdown, none when it is blank.
func TextBlocks(markdown string) Blocks {
	markdown = strings.TrimSpace(markdown)
	if markdown == "" {
		return Blocks{}
	}

	return Blocks{Text: &Text{Markdown: markdown}}
}

// ExpectsFrom is a read for a message to the user and for patrol's, a subscription's and a job's notices, else an answer.
func ExpectsFrom(sender, recipient string) Expects {
	if recipient == SubscriberUser || sender == SubscriberPatrol || sender == SubAuthor || strings.HasPrefix(sender, JobAuthorPrefix) {
		return ExpectsAck
	}

	return ExpectsAnswer
}

// ReadsOnly tells a row that needs only a read: one expecting none, or an ack of a reply.
func ReadsOnly(e Expects, replyTo int64) bool {
	return e == ExpectsNone || e == ExpectsAck && replyTo > 0
}

// readOnly is ReadsOnly as a condition on the row.
const readOnly = `(expects = 'none' OR expects = 'ack' AND reply_to > 0)`

// UploadRefs are the file refs of ups under the names Attach stores them as.
func UploadRefs(ups []Upload) []Ref {
	refs := make([]Ref, len(ups))
	for i, u := range ups {
		refs[i] = Ref{Kind: RefFile, ID: storedName(i, u.Name), Name: u.Name, Media: u.Kind}
	}

	return refs
}

// ReplyRow is an answer from From to To; Key is the picked option, Item or Task and Ref name what was asked.
type ReplyRow struct {
	At        int64
	Channel   string
	From, To  string
	Body      string
	Key       string
	Refs      []Ref
	Facts     Facts
	Task      string
	Ref       string
	Transport string
	Item      int64
	ReplyTo   int64
	Payload   string
	// AboutRun is the area run the reply comes from.
	AboutRun int64
	Expects  Expects
}

// Reply writes r as a row of kind reply on q, expecting a read unless r.Expects says otherwise; it returns the new id.
func Reply(ctx context.Context, q store.Querier, r *ReplyRow) (int64, error) {
	b := TextBlocks(r.Body)
	b.Refs = r.Refs
	b.Facts = r.Facts

	if r.Key != "" {
		b.Answer = &Answer{Option: r.Key}
	}

	return Insert(ctx, q, &Row{At: r.At, Channel: r.Channel, Recipient: r.To, Sender: r.From, Blocks: b,
		Expects: cmp.Or(r.Expects, ExpectsAck), Transport: r.Transport, Kind: KindReply, ReplyTo: r.ReplyTo, Payload: r.Payload,
		Item: r.Item, Task: r.Task, Ref: r.Ref, AboutRun: r.AboutRun})
}

// AnswerAction takes an open action to answered, a check's or the user's row to read; false when it is no open action.
func AnswerAction(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET conversation = 'answered', answered_at = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END,
		transport = CASE WHEN channel = 'run' OR recipient = 'user' THEN 'read' ELSE transport END,
		read_at = CASE WHEN (channel = 'run' OR recipient = 'user') AND read_at = 0 THEN ? ELSE read_at END
		WHERE id = ? AND kind = 'action' AND conversation = 'open'`, at, at, at, id)
}

// Delivered takes a queued row to delivered; false when it is not queued.
func Delivered(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET transport = 'delivered', delivered_at = ? WHERE id = ? AND transport = 'queued'`, at, id)
}

// Topic names the item or task a row is about; Item wins when both are set.
type Topic struct {
	Item int64
	Task string
	// Step is the item step that sends the row, 0 for none; it names no subject.
	Step int64
}

// column is the delivery column that names t, with the value it holds.
func (t Topic) column() (name string, key any) {
	if t.Item != 0 {
		return "item", t.Item
	}

	return "task", t.Task
}

// The reasons a row closes or fails with.
const (
	ReasonItemSettled   = "item settled"
	ReasonItemDeleted   = "item deleted"
	ReasonTaskPurged    = "task purged"
	ReasonRecipientGone = "recipient gone"
	ReasonTaskDone      = "task done"
	ReasonLost          = "lost"
	ReasonCancelled     = "cancelled"
	ReasonAttempts      = "attempts"
)

// CloseQuestions closes the open questions about t with reason, by the member by, and reads those to the user; it returns how many.
func CloseQuestions(ctx context.Context, q store.Querier, t Topic, reason, by string, at int64) (int64, error) {
	column, key := t.column()

	return count(ctx, q, "close questions", `UPDATE delivery SET conversation = 'closed', closed_at = ?, reason = ?, closed_by = ?,
		transport = CASE WHEN recipient = 'user' THEN 'read' ELSE transport END,
		read_at = CASE WHEN recipient = 'user' AND read_at = 0 THEN ? ELSE read_at END
		WHERE kind = 'question' AND channel <> 'call' AND `+column+` = ? AND conversation = 'open'`, at, reason, by, at, key)
}

// CloseAbout closes and reads every open conversation about t but proposals, instructions and calls; it returns how many.
func CloseAbout(ctx context.Context, q store.Querier, t Topic, reason, by string, at int64) (int64, error) {
	column, key := t.column()

	return count(ctx, q, "close rows about "+column, `UPDATE delivery SET conversation = 'closed', closed_at = ?, reason = ?, closed_by = ?,
		transport = 'read', read_at = CASE WHEN read_at = 0 THEN ? ELSE read_at END,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE kind NOT IN ('proposal', 'instruction') AND channel <> 'call' AND `+column+` = ? AND conversation = 'open'`,
		at, reason, by, at, at, key)
}

// Close takes the open conversation of row id to closed with reason, by the member by, and the row to read; false when it is not open.
func Close(ctx context.Context, q store.Querier, id int64, reason, by string, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET conversation = 'closed', closed_at = ?, reason = ?, closed_by = ?,
		transport = 'read', read_at = ?, delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE id = ? AND conversation = 'open'`, at, reason, by, at, at, id)
}

// CloseTo reads, closed with why by by, the open rows of channel to recipients that have no conversation; it returns how many.
func CloseTo(ctx context.Context, q store.Querier, channel string, recipients []string, why, by string, at int64) (int64, error) {
	if len(recipients) == 0 {
		return 0, nil
	}

	args := []any{at, at, at, why, by, channel}
	for _, r := range recipients {
		args = append(args, r)
	}

	return count(ctx, q, "close deliveries", `UPDATE delivery SET transport = 'read', read_at = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END, closed_at = ?, reason = ?, closed_by = ?
		WHERE channel = ? AND transport IN ('queued', 'delivered') AND conversation IS NULL
			AND recipient IN (?`+strings.Repeat(`, ?`, len(recipients)-1)+`)`, args...)
}

// Attempted counts one more attempt on the rows ids and sets the time the next one is due.
func Attempted(ctx context.Context, q store.Querier, ids []int64, timeoutAt int64) error {
	if len(ids) == 0 {
		return nil
	}

	args := []any{timeoutAt}
	for _, id := range ids {
		args = append(args, id)
	}

	_, err := store.Exec(ctx, q, `UPDATE delivery SET attempts = attempts + 1, timeout_at = ?
		WHERE id IN (?`+strings.Repeat(`, ?`, len(ids)-1)+`)`, args...)
	if err != nil {
		return fmt.Errorf("attempted: %w", err)
	}

	return nil
}

// Requeue gives a delivered or read row back to the queue and counts the attempt.
func Requeue(ctx context.Context, q store.Querier, id int64) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET transport = 'queued', attempts = attempts + 1, delivered_at = 0, read_at = 0
		WHERE id = ? AND transport IN ('delivered', 'read')`, id)
	if err != nil {
		return fmt.Errorf("requeue %d: %w", id, err)
	}

	return nil
}

// RequeueRun queues every message the run took and still holds again without counting an attempt; it returns how many.
func RequeueRun(ctx context.Context, q store.Querier, run int64) (int64, error) {
	return count(ctx, q, fmt.Sprintf("requeue run %d", run), `UPDATE delivery SET transport = 'queued', taken_by_run = NULL,
		delivered_at = 0 WHERE channel = 'run' AND taken_by_run = ? AND transport = 'delivered'`, run)
}

// A run ends a message it took with one verdict.
const (
	VerdictAnswered  = "answered"
	VerdictRefused   = "refused"
	VerdictForwarded = "forwarded"
	VerdictClosed    = "closed"
	VerdictRead      = "read"
)

// Response is a run's verdict: By its agent, Run its id, Text the reply or reason, To and Channel a forward's target.
type Response struct {
	Verdict, Text, By, To, Channel string
	Option                         string
	Refs                           []Ref
	Facts                          Facts
	Run, At                        int64
	// SenderReads tells the sender reads a reply in its next run.
	SenderReads bool
}

var (
	ErrNotHeld = errors.New("not a delivered message of the run")
	ErrForward = errors.New("forward refused")
	ErrVerdict = errors.New("unknown verdict")
	ErrAnswer  = errors.New("answer does not fit the question")
)

// Respond ends the delivered run-channel row id of r.Run, but no open check, as r.Verdict says; it returns the forward's id, 0 else.
func Respond(ctx context.Context, q store.Querier, id int64, r *Response) (int64, error) {
	return respond(ctx, q, id, ChannelRun, `channel = 'run' AND taken_by_run = ?
		AND NOT (kind = 'action' AND conversation = 'open')`, r.Run, r)
}

// RespondSession is Respond for the delivered session row id of recipient; an open action's conversation ends too, but not by read.
func RespondSession(ctx context.Context, q store.Querier, id int64, recipient string, r *Response) (int64, error) {
	where := `channel = 'session' AND recipient = ?`
	if r.Verdict == VerdictRead {
		where += ` AND NOT (kind = 'action' AND conversation = 'open')`
	}

	forwarded, err := respond(ctx, q, id, ChannelSession, where, recipient, r)
	if err != nil {
		return 0, err
	}

	conversation := ConversationClosed
	if r.Verdict == VerdictAnswered {
		conversation = ConversationAnswered
	}

	_, err = store.Exec(ctx, q, `UPDATE delivery SET conversation = ? WHERE id = ? AND kind = 'action' AND conversation = 'open'`,
		conversation, id)
	if err != nil {
		return 0, fmt.Errorf("respond %d: %w", id, err)
	}

	return forwarded, nil
}

// respond ends the delivered row id that where, a condition with one argument holder, selects; replies go on replyChannel.
func respond(ctx context.Context, q store.Querier, id int64, replyChannel, where string, holder any, r *Response) (int64, error) {
	h, err := heldRow(ctx, q, id, where, holder, r)
	if err != nil {
		return 0, err
	}

	to := h.replyTarget(replyChannel, r)

	switch r.Verdict {
	case VerdictAnswered:
		return 0, answered(ctx, q, id, &to, r)
	case VerdictRefused:
		return 0, refused(ctx, q, id, &to, r)
	case VerdictClosed:
		return 0, closeHeld(ctx, q, id, "closed: "+r.Text, r)
	case VerdictForwarded:
		return forward(ctx, q, id, &h, r)
	case VerdictRead:
		_, err = store.Exec(ctx, q, `UPDATE delivery SET transport = 'read', read_at = ? WHERE id = ?`, r.At, id)
		if err != nil {
			return 0, fmt.Errorf("respond %d: %w", id, err)
		}

		return 0, nil
	default:
		return 0, fmt.Errorf("respond %d: %w %q", id, ErrVerdict, r.Verdict)
	}
}

// heldRow is the delivered row id that where selects, once r fits what it expects.
func heldRow(ctx context.Context, q store.Querier, id int64, where string, holder any, r *Response) (held, error) {
	h, err := store.One(ctx, q, scanHeld, `SELECT sender, blocks, expects, task, ref, kind, item, cause_delivery, cause_subscription
		FROM delivery WHERE id = ? AND transport = 'delivered' AND `+where, id, holder)
	if errors.Is(err, store.ErrNotFound) {
		return h, fmt.Errorf("respond %d: %w", id, ErrNotHeld)
	}

	if err != nil {
		return h, fmt.Errorf("respond %d: %w", id, err)
	}

	if err = r.Fits(h.expects, h.blocks.Question); err != nil {
		return h, fmt.Errorf("respond %d: %w", id, err)
	}

	return h, nil
}

// held is the row a run responds to.
type held struct {
	sender, task, ref, kind string
	expects                 Expects
	blocks                  Blocks
	item, cause             int64
	subscription            int64
}

// Fits checks r against what a row expects and its question q: an ack takes only read, an answer fits q's options.
// It returns ErrVerdict or ErrAnswer.
func (r *Response) Fits(expects Expects, q *QuestionBlock) error {
	if expects == ExpectsAck && r.Verdict != VerdictRead {
		return fmt.Errorf("%w %q on a message that expects an ack", ErrVerdict, r.Verdict)
	}

	if !slices.Contains([]string{VerdictAnswered, VerdictRefused, VerdictForwarded, VerdictClosed, VerdictRead}, r.Verdict) {
		return fmt.Errorf("%w %q", ErrVerdict, r.Verdict)
	}

	if r.Verdict != VerdictAnswered {
		return nil
	}

	if q != nil {
		return answerFits(q, r)
	}

	if r.Option != "" {
		return fmt.Errorf("%w: option %q on a message without a question", ErrAnswer, r.Option)
	}

	return nil
}

// answerFits tells whether the answered response r fits the options and text of q.
func answerFits(q *QuestionBlock, r *Response) error {
	keys := optionKeys(q)

	switch {
	case len(keys) > 0 && r.Option == "":
		return fmt.Errorf("%w: pick one of %s", ErrAnswer, strings.Join(keys, ", "))
	case r.Option != "" && !slices.Contains(keys, r.Option):
		return fmt.Errorf("%w: option %q is not one of %s", ErrAnswer, r.Option, strings.Join(keys, ", "))
	case len(keys) == 0 && q.Free && strings.TrimSpace(r.Text) == "":
		return fmt.Errorf("%w: the question needs a text", ErrAnswer)
	}

	return nil
}

func optionKeys(q *QuestionBlock) []string {
	keys := make([]string, len(q.Options))
	for i := range q.Options {
		keys[i] = q.Options[i].Key
	}

	return keys
}

func scanHeld(sc store.Scanner) (held, error) {
	var (
		h   held
		raw string
	)

	if err := sc.Scan(&h.sender, &raw, &h.expects, &h.task, &h.ref, &h.kind, &h.item, &h.cause, &h.subscription); err != nil {
		return h, err
	}

	if err := json.Unmarshal([]byte(raw), &h.blocks); err != nil {
		return h, fmt.Errorf("held blocks: %w", err)
	}

	return h, nil
}

// forward queues a copy of the held row id for r.To and closes id; it returns the copy's id.
func forward(ctx context.Context, q store.Querier, id int64, h *held, r *Response) (int64, error) {
	if r.To == "" || r.To == r.By || h.cause > 0 {
		return 0, fmt.Errorf("respond %d to %q: %w", id, r.To, ErrForward)
	}

	b := h.blocks
	b.Meta = nil

	if line := strings.TrimSpace(r.Text); line != "" {
		line = r.By + ": " + line
		if b.Text != nil {
			line = b.Text.Markdown + "\n\n" + line
		}

		b.Text = &Text{Markdown: line}
	}

	copied, err := Insert(ctx, q, &Row{At: r.At, Channel: r.Channel, Recipient: r.To, Sender: h.sender, Blocks: b, Expects: h.expects,
		Kind: h.kind, Task: h.task, Item: h.item, Ref: h.ref, CauseDelivery: id})
	if err != nil {
		return 0, err
	}

	return copied, closeHeld(ctx, q, id, "forwarded: "+r.To, r)
}

// replyTarget is where a run's reply goes: the held row's sender, or the run's own agent for a time-only subscription's row.
type replyTarget struct {
	name, channel, transport, task string
	item                           int64
	expects                        Expects
}

func (h *held) replyTarget(channel string, r *Response) replyTarget {
	if h.subscription > 0 {
		return replyTarget{name: r.By, channel: ChannelRun, expects: ExpectsNone, transport: TransportRead, task: h.task, item: h.item}
	}

	return replyTarget{name: h.sender, channel: channel, expects: ExpectsAck, transport: replyTransport(h.sender, r.SenderReads),
		task: h.task, item: h.item}
}

func answered(ctx context.Context, q store.Querier, id int64, to *replyTarget, r *Response) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET transport = 'read', read_at = ?, answered_at = ? WHERE id = ?`, r.At, r.At, id)
	if err != nil {
		return fmt.Errorf("respond %d: %w", id, err)
	}

	if strings.TrimSpace(r.Text) == "" && r.Option == "" && len(r.Refs) == 0 && len(r.Facts) == 0 {
		return nil
	}

	_, err = Reply(ctx, q, &ReplyRow{At: r.At, Channel: to.channel, From: r.By, To: to.name, Body: r.Text, Key: r.Option,
		Refs: r.Refs, Facts: r.Facts, ReplyTo: id, AboutRun: r.Run, Transport: to.transport, Expects: to.expects,
		Task: to.task, Item: to.item})

	return err
}

// replyTransport is the transport of a reply to to: delivered while the user or a sender that reads has not read it, else read.
func replyTransport(to string, reads bool) string {
	if to == SubscriberUser || reads {
		return TransportDelivered
	}

	return TransportRead
}

func refused(ctx context.Context, q store.Querier, id int64, to *replyTarget, r *Response) error {
	if err := closeHeld(ctx, q, id, "refused: "+r.Text, r); err != nil {
		return err
	}

	_, err := Reply(ctx, q, &ReplyRow{At: r.At, Channel: to.channel, From: r.By, To: to.name,
		Body: cmp.Or(strings.TrimSpace(r.Text), VerdictRefused), ReplyTo: id, AboutRun: r.Run, Transport: to.transport,
		Expects: to.expects, Payload: `{"verdict":"refused"}`, Task: to.task, Item: to.item})

	return err
}

func closeHeld(ctx context.Context, q store.Querier, id int64, reason string, r *Response) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET transport = 'read', read_at = ?, closed_at = ?, closed_by = ?, reason = ? WHERE id = ?`,
		r.At, r.At, r.By, reason, id)
	if err != nil {
		return fmt.Errorf("respond %d: %w", id, err)
	}

	return nil
}

// AnswerRun takes every delivered run-channel row of kind that run took to read and answered and returns how many.
func AnswerRun(ctx context.Context, q store.Querier, run int64, kind string, at int64) (int64, error) {
	return count(ctx, q, fmt.Sprintf("answer run %d", run), `UPDATE delivery SET transport = 'read', read_at = ?, answered_at = ?
		WHERE channel = 'run' AND taken_by_run = ? AND kind = ? AND transport = 'delivered'`, at, at, run, kind)
}

// AnswerRef takes the open conversation about ref to answered and returns its row's id; 0 when none is open.
func AnswerRef(ctx context.Context, q store.Querier, ref string, at int64) (int64, error) {
	id, err := store.One(ctx, q, func(sc store.Scanner) (int64, error) {
		var id int64

		err := sc.Scan(&id)

		return id, err
	}, `UPDATE delivery SET conversation = 'answered', answered_at = ?
		WHERE id = (SELECT id FROM delivery WHERE ref = ? AND conversation = 'open' ORDER BY id LIMIT 1)
		RETURNING id`, at, ref)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("answer %s: %w", ref, err)
	}

	return id, nil
}

// prunable are the ended rows of no live item or task, open conversation or open reply, without the answered decision
// asks and their replies; the bounds are failed and settled.
const prunable = `FROM delivery WHERE kind NOT IN ('proposal', 'instruction')
	AND id NOT IN (` + answeredDecisions + `) AND reply_to NOT IN (` + answeredDecisions + `)
	AND (item = 0 OR NOT EXISTS (SELECT 1 FROM item WHERE item.id = delivery.item))
	AND (task = '' OR NOT EXISTS (SELECT 1 FROM task WHERE task.key = delivery.task))
	AND id NOT IN (SELECT reply_to FROM delivery WHERE reply_to > 0 AND transport IN ('queued', 'delivered'))
	AND CASE
		WHEN COALESCE(conversation, '') = 'open' THEN 0
		WHEN transport = 'failed' OR reason = 'cancelled' THEN max(at, failed_at, closed_at) < ?
		WHEN conversation IN ('answered', 'closed') OR conversation IS NULL AND transport = 'read'
			THEN max(at, read_at, answered_at, closed_at) < ?
		ELSE 0 END`

// Stale counts the rows Prune drops.
func Stale(ctx context.Context, q store.Querier, settledBefore, failedBefore int64) (int64, error) {
	n, err := store.One(ctx, q, scanOne[int64], `SELECT count(*) `+prunable, failedBefore, settledBefore)
	if err != nil {
		return 0, fmt.Errorf("count prunable deliveries: %w", err)
	}

	return n, nil
}

// Prune drops the rows settled before settledBefore and those failed or cancelled before failedBefore; it returns how many.
func Prune(ctx context.Context, q store.Querier, settledBefore, failedBefore int64) (int64, error) {
	return count(ctx, q, "prune deliveries", `DELETE `+prunable, failedBefore, settledBefore)
}

// Retry queues the failed row id again, its attempts and error cleared; false when it is not failed.
func Retry(ctx context.Context, q store.Querier, id int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET transport = 'queued', attempts = 0, failed_at = 0, last_error = '', reason = '',
		taken_by_run = NULL, delivered_at = 0, read_at = 0, timeout_at = 0 WHERE id = ? AND transport = 'failed'`, id)
}

// Cancel ends the failed or open row id as read with reason cancelled, by the member by; false for a proposal, instruction, open user row.
func Cancel(ctx context.Context, q store.Querier, id int64, by string, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET transport = 'read', read_at = ?, closed_at = ?, reason = ?, closed_by = ?,
		conversation = CASE WHEN conversation IS NULL THEN NULL ELSE 'closed' END,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE id = ? AND kind NOT IN ('proposal', 'instruction')
			AND (transport = 'failed' OR recipient <> 'user' AND `+openDelivery+`)`,
		at, at, ReasonCancelled, by, at, id)
}

// Delete drops the settled, failed or cancelled row id; false when it is open, an open reply's target, a proposal or an instruction.
func Delete(ctx context.Context, q store.Querier, id int64) (bool, error) {
	return move(ctx, q, `DELETE FROM delivery WHERE id = ? AND kind NOT IN ('proposal', 'instruction')
		AND NOT (`+openDelivery+`) AND COALESCE(conversation, '') <> 'open'
		AND id NOT IN (SELECT reply_to FROM delivery WHERE reply_to > 0 AND transport IN ('queued', 'delivered'))`, id)
}

// FailedRow is a failed delivery as the Garage lists it.
type FailedRow struct {
	ID, At, FailedAt, Attempts            int64
	Channel, Recipient, Sender, LastError string
}

// FailedRows are the failed deliveries, oldest first.
func FailedRows(ctx context.Context, q store.Querier) ([]FailedRow, error) {
	rows, err := store.All(ctx, q, func(sc store.Scanner) (FailedRow, error) {
		var r FailedRow

		err := sc.Scan(&r.ID, &r.At, &r.FailedAt, &r.Attempts, &r.Channel, &r.Recipient, &r.Sender, &r.LastError)

		return r, err
	}, `SELECT id, at, failed_at, attempts, channel, recipient, sender, last_error FROM delivery WHERE transport = 'failed' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("failed deliveries: %w", err)
	}

	return rows, nil
}

// dirName is the folder of _work that holds a delivery's uploads, one numbered folder per row.
const dirName = "bus/deliveries"

// orphanGrace keeps OrphanDirs off a folder written just before its row commits.
const orphanGrace = time.Minute

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Upload is a file sent with a delivery; Kind is "image" or "doc".
type Upload struct {
	Kind, Name string
	Data       []byte
}

// File is a stored upload: its Kind, the name it came with and the name it is stored under in Dir.
type File struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	File string `json:"file"`
}

// The kinds of an upload.
const (
	UploadImage = "image"
	UploadDoc   = "doc"
)

// Dir is the folder that holds the uploads of delivery id.
func Dir(work string, id int64) string {
	return filepath.Join(work, dirName, strconv.FormatInt(id, 10))
}

// FilesMark starts the line Attach adds to a body to name the stored files.
const FilesMark = "\n\nFiles: "

// scanOne scans one column.
func scanOne[T any](sc store.Scanner) (T, error) {
	var v T

	err := sc.Scan(&v)

	return v, err
}

// storedName is the name upload i named name is stored under in Dir.
func storedName(i int, name string) string {
	base := strings.Trim(unsafeName.ReplaceAllString(filepath.Base(name), "_"), "._")
	if base == "" {
		base = "file"
	}

	return fmt.Sprintf("%d-%s", i+1, base)
}

// Attach stores ups in Dir, makes them the file refs of row id and ends its body with their paths from work's parent.
func Attach(ctx context.Context, q store.Querier, work string, id int64, ups []Upload) ([]File, error) {
	if len(ups) == 0 {
		return nil, nil
	}

	dir := Dir(work, id)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	refs := UploadRefs(ups)
	files := make([]File, 0, len(ups))
	paths := make([]string, 0, len(ups))

	for i, u := range ups {
		if err := os.WriteFile(filepath.Join(dir, refs[i].ID), u.Data, 0o600); err != nil {
			return nil, fmt.Errorf("delivery %d files: %w", id, err)
		}

		files = append(files, File{Kind: u.Kind, Name: u.Name, File: refs[i].ID})
		paths = append(paths, filepath.Join(filepath.Base(work), dirName, strconv.FormatInt(id, 10), refs[i].ID))
	}

	type row struct{ body, blocks string }

	got, err := store.One(ctx, q, func(sc store.Scanner) (row, error) {
		var r row

		serr := sc.Scan(&r.body, &r.blocks)

		return r, serr
	}, `SELECT body, blocks FROM delivery WHERE id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	var b Blocks
	if err = json.Unmarshal([]byte(got.blocks), &b); err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	b.Refs = append(slices.DeleteFunc(b.Refs, func(r Ref) bool { return r.Kind == RefFile }), refs...)

	raw, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	body := strings.TrimSpace(got.body + FilesMark + strings.Join(paths, ", "))

	if _, err = store.Exec(ctx, q, `UPDATE delivery SET blocks = ?, body = ? WHERE id = ?`, string(raw), body, id); err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	return files, nil
}

// filesOf is the JSON list of File that the file refs of the row under alias, "" or "d.", hold.
func filesOf(alias string) string {
	return `coalesce((SELECT json_group_array(json_object('kind', coalesce(f.value ->> 'media', ''),
			'name', coalesce(f.value ->> 'name', ''), 'file', f.value ->> 'id'))
		FROM json_each(` + alias + `blocks, '$.refs') f WHERE f.value ->> 'kind' = 'file'), '[]')`
}

// optionsOf is the JSON options of the row under alias: a reply's picked key as a one-item list, a question's options.
func optionsOf(alias string) string {
	return `CASE WHEN ` + alias + `kind = 'reply' THEN CASE WHEN ` + alias + `blocks ->> '$.answer.option' IS NULL THEN '[]'
			ELSE json_array(` + alias + `blocks ->> '$.answer.option') END
		ELSE coalesce(` + alias + `blocks -> '$.question.options', '[]') END`
}

// payloadOf is the payload of the row under alias, an action's with the command and dir of its command block.
func payloadOf(alias string) string {
	return `CASE WHEN ` + alias + `kind = 'action' THEN json_set(` + alias + `payload,
			'$.command', ` + commandOf(alias) + `, '$.dir', coalesce(` + alias + `blocks ->> '$.commands[0].dir', ''))
		ELSE ` + alias + `payload END`
}

// commandOf is the command of the row under alias, empty when it has no command block.
func commandOf(alias string) string {
	return `coalesce(` + alias + `blocks ->> '$.commands[0].command', '')`
}

// bodyOf is the text of the row under alias: a question's or a command's text block, else its body.
func bodyOf(alias string) string {
	return `coalesce(` + alias + `blocks ->> '$.question.text',
		CASE WHEN ` + alias + `blocks -> '$.commands' IS NOT NULL THEN coalesce(` + alias + `blocks ->> '$.text.markdown', '') END,
		` + alias + `body)`
}

// Files are the files of row id; none when there is no such row.
func Files(ctx context.Context, q store.Querier, id int64) ([]File, error) {
	raw, err := store.One(ctx, q, scanOne[string], `SELECT `+filesOf("")+` FROM delivery WHERE id = ?`, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	var files []File

	if err = json.Unmarshal([]byte(raw), &files); err != nil {
		return nil, fmt.Errorf("delivery %d files: %w", id, err)
	}

	return files, nil
}

// FileAt is the stored path and kind of file n (from 1) of row id in Dir; empty when there is no such file.
func FileAt(ctx context.Context, q store.Querier, work string, id int64, n int) (path, kind string, err error) {
	files, err := Files(ctx, q, id)
	if err != nil || n < 1 || n > len(files) {
		return "", "", err
	}

	f := files[n-1]

	return filepath.Join(Dir(work, id), filepath.Base(f.File)), f.Kind, nil
}

// ReplyOf is the id of the newest reply to row question; 0 when it has none.
func ReplyOf(ctx context.Context, q store.Querier, question int64) (int64, error) {
	id, err := store.One(ctx, q, scanOne[int64], `SELECT id FROM delivery WHERE kind = 'reply' AND reply_to = ? ORDER BY id DESC LIMIT 1`,
		question)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("reply to %d: %w", question, err)
	}

	return id, nil
}

// OrphanDirs are the numbered folders of Dir's parent that no delivery row owns, past a short grace.
func OrphanDirs(ctx context.Context, q store.Querier, work string) ([]string, error) {
	root := filepath.Join(work, dirName)

	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("delivery files: %w", err)
	}

	var out []string

	for _, e := range entries {
		id, perr := strconv.ParseInt(e.Name(), 10, 64)
		info, ierr := e.Info()

		if perr != nil || ierr != nil || !e.IsDir() || time.Since(info.ModTime()) < orphanGrace {
			continue
		}

		n, cerr := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery WHERE id = ?`, id)
		if cerr != nil {
			return nil, fmt.Errorf("delivery files: %w", cerr)
		}

		if n == 0 {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}

	return out, nil
}

// SweepDirs removes the OrphanDirs and returns how many.
func SweepDirs(ctx context.Context, q store.Querier, work string) (int, error) {
	dirs, err := OrphanDirs(ctx, q, work)
	if err != nil {
		return 0, err
	}

	var errs []error

	n := 0

	for _, d := range dirs {
		if rerr := os.RemoveAll(d); rerr != nil {
			errs = append(errs, rerr)

			continue
		}

		n++
	}

	return n, errors.Join(errs...)
}

// ConversationKinds are the kinds of row that carry a conversation.
func ConversationKinds() []string {
	return []string{KindQuestion, KindAction, KindProposal, KindInstruction}
}

// RunMessages is the condition for the rows a run reads (checks too), without the user's untaken item answers; alias is "" or "d.".
func RunMessages(alias string) string {
	return "(" + alias + "kind IN ('" + KindMessage + "', '" + KindAction + "') OR " + alias + "kind = '" + KindReply +
		"' AND (coalesce(" + alias + "taken_by_run, 0) != 0 OR " + alias + "reply_to NOT IN (SELECT id FROM delivery WHERE kind = '" +
		KindQuestion + "')))"
}

// userWait is the condition that a row waits for the user, from its not_before on; ToUser and every reader of that wait share it.
const userWait = `recipient = 'user' AND conversation = 'open' AND not_before <= unixepoch()`

// waitsForUser is userWait on the row under alias, "" or "d.".
func waitsForUser(alias string) string {
	return alias + strings.ReplaceAll(userWait, "AND ", "AND "+alias)
}

// Open is a row waiting for the user, with the state of its item and the task it belongs to.
type Open struct {
	ID, At    int64
	Kind      string
	Sender    string
	Body      string
	Options   string
	Payload   string
	Item      int64
	ItemKind  string
	ItemState string
	Task      string
	Ref       string
	AboutRun  int64
	Blocks    Blocks
	Expects   Expects
}

// userMessage is the condition that row d is a row to the user that asks only a read and the user has not read.
const userMessage = `d.recipient = 'user' AND d.expects <> 'answer' AND d.transport IN ('queued', 'delivered')`

// ToUser is every row that waits for the user, an unread message included, oldest first; a message is from its run's agent.
func ToUser(ctx context.Context, q store.Querier) ([]Open, error) {
	out, err := store.All(ctx, q, func(sc store.Scanner) (Open, error) {
		var o Open

		err := sc.Scan(&o.ID, &o.At, &o.Kind, &o.Sender, &o.Body, &o.Options, &o.Payload, &o.Item, &o.ItemKind, &o.ItemState,
			&o.Task, &o.Ref, &o.AboutRun, column(&o.Blocks), &o.Expects)

		return o, err
	}, `SELECT d.id, d.at, d.kind, coalesce(nullif(r.area, ''), d.sender), `+bodyOf("d.")+`, `+optionsOf("d.")+`, `+payloadOf("d.")+`, d.item,
		coalesce(i.kind, ''), coalesce(i.state, ''), coalesce(nullif(d.task, ''), i.task, ''), d.ref, d.about_run,
			d.blocks, d.expects
		FROM delivery d LEFT JOIN item i ON i.id = d.item LEFT JOIN area_run r ON r.id = d.about_run
		WHERE (`+waitsForUser("d.")+` OR `+userMessage+`)
		ORDER BY d.at, d.id`)
	if err != nil {
		return nil, fmt.Errorf("deliveries to the user: %w", err)
	}

	return out, nil
}

// Subject names the rows of Items, of the task Task, or those Agent sent or took; To, Kinds, the newest Limit and At narrow them.
type Subject struct {
	Items []int64
	Task  string
	Agent string
	To    string
	Kinds []string
	Limit int
	At    int64 // rows at or before this time; 0: any
}

// Thread is a row about a subject with the replies that answer it; Ended is when it was answered or closed, 0 while open.
type Thread struct {
	ID, At, Item, ReplyTo, AboutRun, Ended                   int64
	Channel, Kind, Sender, Recipient, Body, Options, Payload string
	Transport, Conversation, Reason, Task, Ref               string
	Blocks                                                   Blocks
	Expects                                                  Expects
	Replies                                                  []Thread
}

// ended is when the row under alias was answered, closed, failed or read; 0 while its conversation, or else its transport, is open.
func ended(alias string) string {
	return strings.NewReplacer("d.", alias).Replace(`CASE WHEN d.conversation = 'open' THEN 0
		WHEN d.conversation IS NULL AND d.transport IN ('queued', 'delivered') THEN 0
		WHEN d.conversation = 'answered' OR d.conversation IS NULL AND d.answered_at > 0 THEN d.answered_at
		WHEN d.closed_at > 0 THEN d.closed_at WHEN d.failed_at > 0 THEN d.failed_at ELSE d.read_at END`)
}

func threadColumns() string {
	return `d.id, d.at, d.item, d.reply_to, d.about_run, ` + ended("d.") + `,
		d.channel, d.kind, d.sender, d.recipient, ` + bodyOf("d.") + `, ` + optionsOf("d.") + `, ` + payloadOf("d.") + `,
		d.transport, coalesce(d.conversation, ''), d.reason,
		d.task, d.ref, d.blocks, d.expects`
}

func scanThread(sc store.Scanner) (Thread, error) {
	var t Thread

	err := sc.Scan(&t.ID, &t.At, &t.Item, &t.ReplyTo, &t.AboutRun, &t.Ended, &t.Channel, &t.Kind, &t.Sender, &t.Recipient,
		&t.Body, &t.Options, &t.Payload, &t.Transport, &t.Conversation, &t.Reason, &t.Task, &t.Ref, column(&t.Blocks), &t.Expects)

	return t, err
}

// match is the condition for the rows of s's items, task or agent and its arguments; empty for a subject naming none.
func (s *Subject) match() (where string, args []any) {
	var conds []string

	if len(s.Items) > 0 {
		conds = append(conds, `d.item IN (?`+strings.Repeat(`, ?`, len(s.Items)-1)+`)`)

		for _, id := range s.Items {
			args = append(args, id)
		}
	}

	if s.Task != "" {
		conds = append(conds, `d.task = ?`)
		args = append(args, s.Task)
	}

	if s.Agent != "" {
		conds = append(conds, `(d.sender = ? OR d.recipient = ?)`)
		args = append(args, s.Agent, s.Agent)
	}

	if len(conds) == 0 {
		return "", nil
	}

	return `(` + strings.Join(conds, ` OR `) + `)`, args
}

// About is the rows of a conversation kind or of an item's comments about s, oldest first, each with the replies that answer it;
// a reply is no row of its own, and a subject To the user leaves out the rows held from them.
//
//nolint:gocritic // a Subject is passed as a literal
func About(ctx context.Context, q store.Querier, s Subject) ([]Thread, error) {
	where, args := s.match()
	if where == "" {
		return nil, nil
	}

	kinds, comments := s.Kinds, ``
	if len(kinds) == 0 {
		kinds, comments = ConversationKinds(), ` OR d.channel = 'item'`
	}

	where += ` AND (d.kind IN (?` + strings.Repeat(`, ?`, len(kinds)-1) + `)` + comments + `)`

	for _, k := range kinds {
		args = append(args, k)
	}

	if s.To != "" {
		where += ` AND d.recipient = ?`

		args = append(args, s.To)
	}

	if s.To == SubscriberUser {
		where += ` AND d.not_before <= unixepoch()`
	}

	if s.At > 0 {
		where += ` AND d.at <= ?`

		args = append(args, s.At)
	}

	order := ` ORDER BY d.id`
	if s.Limit > 0 {
		order = ` ORDER BY d.id DESC LIMIT ?`

		args = append(args, s.Limit)
	}

	roots, err := store.All(ctx, q, scanThread, `SELECT `+threadColumns()+` FROM delivery d
		WHERE d.kind <> 'reply' AND d.channel <> 'call' AND `+where+order, args...)
	if err != nil {
		return nil, fmt.Errorf("deliveries about a subject: %w", err)
	}

	if s.Limit > 0 {
		slices.Reverse(roots)
	}

	return withReplies(ctx, q, roots)
}

// withReplies gives each of roots the replies that answer it.
func withReplies(ctx context.Context, q store.Querier, roots []Thread) ([]Thread, error) {
	if len(roots) == 0 {
		return roots, nil
	}

	args := make([]any, 0, len(roots))
	at := make(map[int64]int, len(roots))

	for i := range roots {
		args = append(args, roots[i].ID)
		at[roots[i].ID] = i
	}

	replies, err := store.All(ctx, q, scanThread, `SELECT `+threadColumns()+` FROM delivery d
		WHERE d.kind = 'reply' AND d.reply_to IN (?`+strings.Repeat(`, ?`, len(roots)-1)+`) ORDER BY d.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("replies: %w", err)
	}

	for i := range replies {
		roots[at[replies[i].ReplyTo]].Replies = append(roots[at[replies[i].ReplyTo]].Replies, replies[i])
	}

	return roots, nil
}

// AnswerClosed is the answer key of a question closed unanswered.
const AnswerClosed = "-"

// Question is a question row with the reply that answers it; Answered is 0 while it is open. A closed one reads
// AnswerKey AnswerClosed. ReplyBody, ReplyText and ReplyTree are the reply's body and its payload's text and tree;
// ReplySender is who answered an item's question and ReplyBasis the JSON basis of the deputy's answer, "" for none.
type Question struct {
	ID, Item, Step, At, Answered                                              int64
	Task, Body, Options, AnswerKey, ReplyBody, ReplyText, ReplyTree, Findings string
	ReplySender, ReplyBasis                                                   string
}

func taskQuestionQuery() string {
	return `SELECT q.id, q.task, q.at, ` + bodyOf("q.") + `, ` + optionsOf("q.") + `, ` + ended("q.") + `,
		CASE WHEN q.conversation = 'closed' THEN '` + AnswerClosed + `' ELSE coalesce(r.blocks ->> '$.answer.option', '') END,
		coalesce(r.body, '')
		FROM delivery q LEFT JOIN delivery r ON r.reply_to = q.id AND r.kind = 'reply'
		WHERE q.kind = 'question' AND q.channel <> 'call' AND q.task <> '' `
}

func scanTaskQuestion(sc store.Scanner) (Question, error) {
	var x Question

	err := sc.Scan(&x.ID, &x.Task, &x.At, &x.Body, &x.Options, &x.Answered, &x.AnswerKey, &x.ReplyBody)

	return x, err
}

// QuestionOf is the question block of the kind-question row id; store.ErrNotFound when the row is none or holds none.
func QuestionOf(ctx context.Context, q store.Querier, id int64) (QuestionBlock, error) {
	b, err := store.One(ctx, q, func(sc store.Scanner) (Blocks, error) {
		var b Blocks

		err := sc.Scan(column(&b))

		return b, err
	}, `SELECT blocks FROM delivery WHERE id = ? AND kind = 'question'`, id)
	if err != nil {
		return QuestionBlock{}, err
	}

	if b.Question == nil {
		return QuestionBlock{}, store.ErrNotFound
	}

	return *b.Question, nil
}

// TaskQuestion is the question row id of a task; store.ErrNotFound when there is none.
func TaskQuestion(ctx context.Context, q store.Querier, id int64) (Question, error) {
	return store.One(ctx, q, scanTaskQuestion, taskQuestionQuery()+`AND q.id = ?`, id)
}

// TaskQuestions are the questions of the task, oldest first.
func TaskQuestions(ctx context.Context, q store.Querier, task string) ([]Question, error) {
	return store.All(ctx, q, scanTaskQuestion, taskQuestionQuery()+`AND q.task = ? ORDER BY q.id`, task)
}

// ItemQuestions are the questions of the item, oldest first.
func ItemQuestions(ctx context.Context, q store.Querier, item int64) ([]Question, error) {
	return store.All(ctx, q, func(sc store.Scanner) (Question, error) {
		var x Question

		err := sc.Scan(&x.ID, &x.Item, &x.Step, &x.At, &x.Body, &x.Options, &x.Answered, &x.AnswerKey, &x.ReplyText, &x.ReplyTree,
			&x.Findings, &x.ReplySender, &x.ReplyBasis)

		return x, err
	}, `SELECT q.id, q.item, coalesce(q.payload ->> 'step', 0), q.at, `+bodyOf("q.")+`, `+optionsOf("q.")+`, `+ended("q.")+`,
		CASE WHEN q.conversation = 'open' THEN '' WHEN q.conversation = 'closed' THEN '`+AnswerClosed+`'
		     ELSE coalesce(r.blocks ->> '$.answer.option', '') END,
		coalesce(r.payload ->> 'text', ''), coalesce(r.payload ->> 'tree', ''), coalesce(q.payload -> 'findings', ''),
		coalesce(r.sender, ''), coalesce(r.payload -> 'basis', '')
		FROM delivery q LEFT JOIN delivery r ON r.reply_to = q.id AND r.kind = 'reply'
		WHERE q.kind = 'question' AND q.channel <> 'call' AND q.item > 0 AND q.item = ? ORDER BY q.id`, item)
}

// CallRow is an expert call's question row: its body and conversation, and the payload of the reply, "" while none.
type CallRow struct {
	Question, Conversation, Reply string
}

// Calls are the call-channel question rows among ids, by id, each with its reply.
func Calls(ctx context.Context, q store.Querier, ids []int64) (map[int64]CallRow, error) {
	if len(ids) == 0 {
		return map[int64]CallRow{}, nil
	}

	args := []any{ChannelCall}
	for _, id := range ids {
		args = append(args, id)
	}

	type row struct {
		CallRow

		id int64
	}

	rows, err := store.All(ctx, q, func(sc store.Scanner) (row, error) {
		var r row

		err := sc.Scan(&r.id, &r.Question, &r.Conversation, &r.Reply)

		return r, err
	}, `SELECT q.id, `+bodyOf("q.")+`, coalesce(q.conversation, ''), coalesce(r.payload, '')
		FROM delivery q LEFT JOIN delivery r ON r.reply_to = q.id AND r.kind = 'reply'
		WHERE q.kind = 'question' AND q.channel = ? AND q.id IN (?`+strings.Repeat(`, ?`, len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("call rows: %w", err)
	}

	out := make(map[int64]CallRow, len(rows))
	for i := range rows {
		out[rows[i].id] = rows[i].CallRow
	}

	return out, nil
}

// CheckCall is an answered expert call's question and answer.
type CheckCall struct{ Question, Answer string }

// CheckCalls are the item's calls from sender to recipient answered at or after since, in the order answered.
func CheckCalls(ctx context.Context, q store.Querier, item int64, sender, recipient string, since int64) ([]CheckCall, error) {
	calls, err := store.All(ctx, q, func(sc store.Scanner) (CheckCall, error) {
		var c CheckCall

		err := sc.Scan(&c.Question, &c.Answer)

		return c, err
	}, `SELECT `+bodyOf("q.")+`, `+bodyOf("r.")+`
		FROM delivery q JOIN delivery r ON r.reply_to = q.id AND r.kind = 'reply'
		WHERE q.kind = 'question' AND q.channel = ? AND q.item = ? AND q.sender = ? AND q.recipient = ? AND r.at >= ?
		ORDER BY r.id`, ChannelCall, item, sender, recipient, since)
	if err != nil {
		return nil, fmt.Errorf("calls of #%d: %w", item, err)
	}

	return calls, nil
}

// QuestionRow is the item, options and conversation of the item question id; store.ErrNotFound when there is none.
func QuestionRow(ctx context.Context, q store.Querier, id int64) (item int64, options, conversation string, err error) {
	type row struct {
		item                  int64
		options, conversation string
	}

	r, err := store.One(ctx, q, func(sc store.Scanner) (row, error) {
		var r row

		serr := sc.Scan(&r.item, &r.options, &r.conversation)

		return r, serr
	}, `SELECT item, `+optionsOf("")+`, conversation FROM delivery WHERE id = ? AND kind = 'question' AND item > 0`, id)

	return r.item, r.options, r.conversation, err
}

// QuestionStep is the step, result and attempt of the item_step row the question id follows; store.ErrNotFound when there is none.
func QuestionStep(ctx context.Context, q store.Querier, id int64) (step, result string, attempt int, err error) {
	type row struct {
		step, result string
		attempt      int
	}

	r, err := store.One(ctx, q, func(sc store.Scanner) (row, error) {
		var r row

		serr := sc.Scan(&r.step, &r.result, &r.attempt)

		return r, serr
	}, `SELECT s.step, s.result, s.attempt FROM delivery q JOIN item_step s ON s.id = q.payload ->> 'step'
		WHERE q.id = ? AND q.kind = 'question'`, id)

	return r.step, r.result, r.attempt, err
}

// HasOpenQuestion tells whether a question about t waits for the user.
func HasOpenQuestion(ctx context.Context, q store.Querier, t Topic) (bool, error) {
	column, key := t.column()

	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery
		WHERE kind = 'question' AND `+column+` = ? AND `+waitsForUser(""), key)
	if err != nil {
		return false, fmt.Errorf("open question: %w", err)
	}

	return n > 0, nil
}

// AnswerQuestion answers an open question, reading it when it is to the user or on the call channel; false when it is not open.
func AnswerQuestion(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET conversation = 'answered', answered_at = ?,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END,
		transport = CASE WHEN recipient = 'user' OR channel = 'call' THEN 'read' ELSE transport END,
		read_at = CASE WHEN (recipient = 'user' OR channel = 'call') AND read_at = 0 THEN ? ELSE read_at END
		WHERE id = ? AND kind = 'question' AND conversation = 'open'`, at, at, at, id)
}

// AnswerTaskQuestion takes an open question to answered (to the user: and read), leaving delivered_at; false when it is not open.
func AnswerTaskQuestion(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	return move(ctx, q, `UPDATE delivery SET conversation = 'answered', answered_at = ?,
		transport = CASE WHEN recipient = 'user' THEN 'read' ELSE transport END,
		read_at = CASE WHEN recipient = 'user' AND read_at = 0 THEN ? ELSE read_at END
		WHERE id = ? AND kind = 'question' AND conversation = 'open'`, at, at, id)
}

// OpenQuestionsOf is the subquery that counts the questions of the task in taskColumn that wait for the user.
func OpenQuestionsOf(taskColumn string) string {
	return `(SELECT count(*) FROM delivery q
			WHERE q.kind = 'question' AND q.task = ` + taskColumn + ` AND ` + waitsForUser("q.") + `)`
}

// LastQuestion is the id of the newest question about the item bound as its argument, 0 for none.
const LastQuestion = `coalesce((SELECT max(id) FROM delivery WHERE kind = 'question' AND channel <> 'call' AND item = ?), 0)`

// Action is a row of kind action to the user, with how the user settled it: State is open, done, refused or answered,
// and Answer the reply's text.
type Action struct {
	ID, Run, Item, At, AnsweredAt           int64
	Sender, Bind, Body, Command, Dir, Tried string
	State, Answer                           string
	URL                                     string // the `page` fact of the ask
	Shots                                   int    // its file refs
	Question                                *QuestionBlock
}

// ActionFilter narrows Actions: ID one row, Item the rows of an item, Agent the item-less rows the agent sent, Open the
// ones the user has not answered.
type ActionFilter struct {
	ID, Item int64
	Agent    string
	Open     bool
}

// Actions are the rows of kind action to the user that f selects, oldest first.
func Actions(ctx context.Context, q store.Querier, f ActionFilter) ([]Action, error) {
	where, args := ``, []any(nil)

	if f.Open {
		where += `AND ` + waitsForUser("a.") + ` `
	}

	if f.ID != 0 {
		where += `AND a.id = ? `

		args = append(args, f.ID)
	}

	if f.Agent != "" {
		where += `AND a.sender = ? AND a.item = 0 `

		args = append(args, f.Agent)
	}

	if f.Item != 0 {
		where += `AND a.item = ? `

		args = append(args, f.Item)
	}

	return store.All(ctx, q, func(sc store.Scanner) (Action, error) {
		var (
			a Action
			b Blocks
		)

		err := sc.Scan(&a.ID, &a.Sender, &a.Run, &a.Item, &a.Bind, &a.At, &a.Body, &a.Command, &a.Dir, &a.Tried, &a.State,
			&a.Answer, &a.AnsweredAt, &a.URL, &a.Shots, column(&b))
		a.Question = b.Question

		return a, err
	}, `SELECT a.id, a.sender, a.about_run, a.item, coalesce(json_extract(a.payload, '$.bind'), ''), a.at, `+bodyOf("a.")+`,
		`+commandOf("a.")+`, coalesce(a.blocks ->> '$.commands[0].dir', ''),
		coalesce(json_extract(a.payload, '$.tried'), ''),
		CASE WHEN a.conversation != 'answered' THEN 'open' ELSE CASE r.blocks ->> '$.answer.option'
			WHEN 'done' THEN 'done' WHEN 'refused' THEN 'refused' ELSE 'answered' END END,
		coalesce(json_extract(r.payload, '$.text'), ''), a.answered_at,
		coalesce(a.blocks ->> '$.facts.page', ''),
		(SELECT count(*) FROM json_each(a.blocks, '$.refs') WHERE value ->> '$.kind' = '`+RefFile+`'), a.blocks
		FROM delivery a LEFT JOIN delivery r ON r.reply_to = a.id AND r.kind = 'reply'
		WHERE a.kind = 'action' AND a.recipient = 'user' `+where+`ORDER BY a.id`, args...)
}

// OpenAction is the action id, with its Sender, Item, Bind, Body, Command, Dir and Question, while the user has not
// answered it, with held one not shown to them yet too; store.ErrNotFound when there is none.
func OpenAction(ctx context.Context, q store.Querier, id int64, held bool) (Action, error) {
	waits := waitsForUser("")
	if held {
		waits = `recipient = 'user' AND conversation = 'open'`
	}

	return store.One(ctx, q, func(sc store.Scanner) (Action, error) {
		var b Blocks

		a := Action{ID: id}

		err := sc.Scan(&a.Sender, &a.Item, &a.Bind, &a.Body, &a.Command, &a.Dir, column(&b))
		a.Question = b.Question

		return a, err
	}, `SELECT sender, item, coalesce(json_extract(payload, '$.bind'), ''), `+bodyOf("")+`,
		`+commandOf("")+`, coalesce(blocks ->> '$.commands[0].dir', ''), blocks
		FROM delivery WHERE id = ? AND kind = 'action' AND `+waits, id)
}

// OpenActionDup tells whether the item, or the agent for an item-less ask, has an open action to the user with the same
// command, or with the same text when neither has a command.
func OpenActionDup(ctx context.Context, q store.Querier, item int64, agent, command, text string) (bool, error) {
	owner, who := `item = ?`, any(item)
	if item == 0 {
		owner, who = `item = 0 AND sender = ?`, agent
	}

	open := `SELECT count(*) FROM delivery WHERE kind = 'action' AND ` + waitsForUser("") + ` AND `

	query, key := open+owner+` AND `+commandOf("")+` = '' AND `+bodyOf("")+` = ?`, text
	if command != "" {
		query, key = open+owner+` AND `+commandOf("")+` = ?`, command
	}

	n, err := store.One(ctx, q, scanOne[int], query, who, key)
	if err != nil {
		return false, fmt.Errorf("open actions: %w", err)
	}

	return n > 0, nil
}

// Check is an open action to an agent: a check it runs; Payload is its JSON.
type Check struct {
	ID, Item, At             int64
	Recipient, Body, Payload string
}

// OpenChecks are the actions to an agent not answered, which where, a suffix of conditions starting with AND and its
// arguments, narrows.
func OpenChecks(ctx context.Context, q store.Querier, where string, args ...any) ([]Check, error) {
	return store.All(ctx, q, func(sc store.Scanner) (Check, error) {
		var c Check

		err := sc.Scan(&c.ID, &c.Item, &c.At, &c.Recipient, &c.Body, &c.Payload)

		return c, err
	}, openChecksQuery(where), args...)
}

func openChecksQuery(where string) string {
	return `SELECT id, item, at, recipient, ` + bodyOf("") + `, ` + payloadOf("") + ` FROM delivery
		WHERE kind = 'action' AND recipient != 'user' AND conversation = 'open' ` + where
}

// CheckAnswered tells whether row id is an action to the agent recipient that is already answered.
func CheckAnswered(ctx context.Context, q store.Querier, id int64, recipient string) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery
		WHERE id = ? AND channel = 'run' AND kind = 'action' AND recipient = ? AND conversation = 'answered'`, id, recipient)
	if err != nil {
		return false, fmt.Errorf("answered check %d: %w", id, err)
	}

	return n > 0, nil
}

// StepAction is a bound action of an item, to the user or an agent: State is open, closed with no reply, else the
// reply's option, with reply as answered; Answer is the reply's text.
type StepAction struct {
	ID                                   int64
	Recipient, Bind, Body, State, Answer string
}

// ItemStepActions are the item's bound actions, open and settled, oldest first.
func ItemStepActions(ctx context.Context, q store.Querier, item int64) ([]StepAction, error) {
	return store.All(ctx, q, func(sc store.Scanner) (StepAction, error) {
		var a StepAction

		err := sc.Scan(&a.ID, &a.Recipient, &a.Bind, &a.Body, &a.State, &a.Answer)

		return a, err
	}, `SELECT a.id, a.recipient, a.payload ->> '$.bind', `+bodyOf("a.")+`,
		CASE WHEN a.conversation = 'open' THEN 'open' ELSE CASE coalesce(r.blocks ->> '$.answer.option', '')
			WHEN '' THEN 'closed' WHEN 'reply' THEN 'answered' ELSE r.blocks ->> '$.answer.option' END END,
		coalesce(r.payload ->> '$.text', '')
		FROM delivery a LEFT JOIN delivery r ON r.reply_to = a.id AND r.kind = 'reply'
		WHERE a.kind = 'action' AND a.item = ? AND coalesce(a.payload ->> '$.bind', '') != '' ORDER BY a.id`, item)
}

// CheckDup is an open check a new one duplicates; Taken says a run holds it, Approval that it is an approval's, On is its
// payload's `on` as JSON, empty for none.
type CheckDup struct {
	ID              int64
	Body, Command   string
	Taken, Approval bool
	On              string
}

// OpenCheckDups are the item's open checks with the same command, or on the same bind when either has no command, or with
// the same text when neither has one; those with the same command come first, then the oldest.
func OpenCheckDups(ctx context.Context, q store.Querier, item int64, command, bind, text string) ([]CheckDup, error) {
	list, err := store.All(ctx, q, func(sc store.Scanner) (CheckDup, error) {
		var d CheckDup

		err := sc.Scan(&d.ID, &d.Body, &d.Command, &d.Taken, &d.Approval, &d.On)

		return d, err
	}, `SELECT id, `+bodyOf("")+`, `+commandOf("")+`, taken_by_run IS NOT NULL, coalesce(json_extract(payload, '$.approval'), 0),
			coalesce(json_extract(payload, '$.on'), '')
		FROM delivery WHERE kind = 'action' AND recipient != 'user' AND conversation = 'open' AND item = ? AND (
			(? != '' AND `+commandOf("")+` = ?)
			OR (json_extract(payload, '$.bind') = ? AND (`+commandOf("")+` = '' OR ? = ''))
			OR (? = '' AND `+commandOf("")+` = '' AND `+bodyOf("")+` = ?))
		ORDER BY (? != '' AND `+commandOf("")+` = ?) DESC, id`,
		item, command, command, bind, command, command, text, command, command)
	if err != nil {
		return nil, fmt.Errorf("open checks of #%d: %w", item, err)
	}

	return list, nil
}

// ExtendCheck sets the text of the open check id, keeping its other blocks, payload and schedule.
func ExtendCheck(ctx context.Context, q store.Querier, id int64, text string) error {
	b, err := store.One(ctx, q, func(sc store.Scanner) (Blocks, error) {
		var b Blocks

		err := sc.Scan(column(&b))

		return b, err
	}, `SELECT blocks FROM delivery WHERE id = ? AND kind = 'action' AND conversation = 'open'`, id)
	if err != nil {
		return fmt.Errorf("extend check %d: %w", id, err)
	}

	b.Text = TextBlocks(text).Text

	blocks, err := json.Marshal(b)
	if err != nil {
		return fmt.Errorf("extend check %d: %w", id, err)
	}

	if _, err = store.Exec(ctx, q, `UPDATE delivery SET blocks = ?, body = ? WHERE id = ?`, string(blocks), bodyText(b), id); err != nil {
		return fmt.Errorf("extend check %d: %w", id, err)
	}

	return nil
}

// ArmCheck marks the open check id as having its event subscription: events past after count, and sub is the standing
// subscription of a counted one, else 0.
func ArmCheck(ctx context.Context, q store.Querier, id, after, sub int64) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET payload = json_set(payload, '$.armed', json('true'), '$.after', ?, '$.sub', ?)
		WHERE id = ? AND kind = 'action' AND conversation = 'open'`, after, sub, id)
	if err != nil {
		return fmt.Errorf("arm %d: %w", id, err)
	}

	return nil
}

// CountCheck adds the event seq to the counted ones of the open check id, once, and returns how many there are.
func CountCheck(ctx context.Context, q store.Querier, id, seq int64) (seen int, err error) {
	_, err = store.Exec(ctx, q, `UPDATE delivery
		SET payload = json_set(payload, '$.seen', json_insert(coalesce(json_extract(payload, '$.seen'), json('[]')), '$[#]', ?))
		WHERE id = ? AND kind = 'action' AND conversation = 'open'
			AND NOT EXISTS (SELECT 1 FROM json_each(payload, '$.seen') WHERE value = ?)`, seq, id, seq)
	if err != nil {
		return 0, fmt.Errorf("count of %d: %w", id, err)
	}

	seen, err = store.One(ctx, q, scanOne[int], `SELECT coalesce(json_array_length(payload, '$.seen'), 0) FROM delivery
		WHERE id = ?`, id)
	if err != nil {
		return 0, fmt.Errorf("count of %d: %w", id, err)
	}

	return seen, nil
}

// DueCheck queues the open check id for its agent's run from the unix time due on.
func DueCheck(ctx context.Context, q store.Querier, id, due int64) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET payload = json_set(payload, '$.due', ?), not_before = ?, transport = 'queued',
		taken_by_run = NULL, delivered_at = 0, read_at = 0, failed_at = 0, attempts = 0
		WHERE id = ? AND kind = 'action' AND conversation = 'open'`, due, due, id)
	if err != nil {
		return fmt.Errorf("due of %d: %w", id, err)
	}

	return nil
}

// RunMessage is a row of channel run; Files is its JSON list, Kind, Payload, Expects, ReplyTo and Question are the row's.
type RunMessage struct {
	ID, At, Run, Item       int64
	Recipient, Sender, Body string
	Files                   string
	Kind, Payload           string
	Expects                 Expects
	ReplyTo                 int64
	Question                *QuestionBlock
	Blocks                  Blocks
}

// RunsHeld is the condition on an area_run row's id that no row names it as the run that took it or that it is about.
const RunsHeld = `id NOT IN (SELECT taken_by_run FROM delivery WHERE taken_by_run > 0)
	AND id NOT IN (SELECT about_run FROM delivery WHERE about_run > 0)`

func scanRunMessage(sc store.Scanner) (RunMessage, error) {
	var (
		m        RunMessage
		question string
	)

	err := sc.Scan(&m.ID, &m.Recipient, &m.At, &m.Sender, &m.Body, &m.Run, &m.Files, &m.Kind, &m.Payload, &m.Item, &m.Expects,
		&m.ReplyTo, &question, column(&m.Blocks))
	if err != nil || question == "" {
		return m, err
	}

	m.Question = &QuestionBlock{}
	if err = json.Unmarshal([]byte(question), m.Question); err != nil {
		return m, fmt.Errorf("question of message %d: %w", m.ID, err)
	}

	return m, nil
}

func runMessageColumns() string {
	return `id, recipient, at, sender, ` + bodyOf("") + `, coalesce(taken_by_run, 0), ` + filesOf("") + `, kind, ` + payloadOf("") +
		`, item, expects, reply_to, coalesce(blocks ->> '$.question', ''), blocks`
}

// TakenBy are the messages run claimed, in the order sent.
func TakenBy(ctx context.Context, q store.Querier, run int64) ([]RunMessage, error) {
	return store.All(ctx, q, scanRunMessage, `SELECT `+runMessageColumns()+`
		FROM delivery WHERE channel = ? AND taken_by_run = ? AND `+RunMessages("")+` ORDER BY id`, ChannelRun, run)
}

// claimable is the condition that the row under alias, "" or "d.", is no closed check.
func claimable(alias string) string {
	return `(` + alias + `kind <> 'action' OR ` + alias + `conversation = 'open')`
}

// shown is the condition that a row is in the agent's history by the time bound: due, or deferred after an attempt.
const shown = `(not_before <= ? OR attempts > 0)`

// MessagesTo are the agent's newest n messages due by now or attempted, oldest first; queued is the first n open due ones
// no run took, in the order sent.
func MessagesTo(ctx context.Context, q store.Querier, agent string, n int, queued bool, now int64) ([]RunMessage, error) {
	due := shown
	if queued {
		due = `not_before <= ?`
	}

	query := `SELECT ` + runMessageColumns() + `
		FROM (SELECT id, recipient, at, sender, body, blocks, taken_by_run, kind, payload, item, expects, reply_to FROM delivery
		WHERE channel = ? AND recipient = ? AND ` + due + ` AND ` + RunMessages("")
	if queued {
		query += ` AND transport = 'queued' AND ` + claimable("") + ` ORDER BY ` + triageRow + ` DESC, id LIMIT ?) ORDER BY id`
	} else {
		query += ` ORDER BY id DESC LIMIT ?) ORDER BY id`
	}

	return store.All(ctx, q, scanRunMessage, query, ChannelRun, agent, now, n)
}

// MessagesBefore are the agent's newest n messages due by now or attempted and sent at or before at (0: any), oldest first.
func MessagesBefore(ctx context.Context, q store.Querier, agent string, at int64, n int, now int64) ([]RunMessage, error) {
	return store.All(ctx, q, scanRunMessage, `SELECT `+runMessageColumns()+`
		FROM (SELECT id, recipient, at, sender, body, blocks, taken_by_run, kind, payload, item, expects, reply_to FROM delivery
		WHERE channel = ? AND recipient = ? AND `+shown+` AND (? = 0 OR at <= ?) AND `+RunMessages("")+`
		ORDER BY id DESC LIMIT ?) ORDER BY id`, ChannelRun, agent, now, at, at, n)
}

// MessageCount counts the agent's messages due by now or attempted.
func MessageCount(ctx context.Context, q store.Querier, agent string, now int64) (int, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery
		WHERE channel = ? AND recipient = ? AND `+shown+` AND `+RunMessages(""),
		ChannelRun, agent, now)
	if err != nil {
		return 0, fmt.Errorf("messages to %s: %w", agent, err)
	}

	return n, nil
}

// FirstMessage is the id of the oldest message MessageCount counts, 0 when there is none.
func FirstMessage(ctx context.Context, q store.Querier, agent string, now int64) (int64, error) {
	n, err := store.One(ctx, q, scanOne[int64], `SELECT coalesce(min(id), 0) FROM delivery
		WHERE channel = ? AND recipient = ? AND `+shown+` AND `+RunMessages(""),
		ChannelRun, agent, now)
	if err != nil {
		return 0, fmt.Errorf("first message to %s: %w", agent, err)
	}

	return n, nil
}

// SentCount counts the actions the agent asked of the user and the messages it sent.
func SentCount(ctx context.Context, q store.Querier, agent string) (int, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT
		(SELECT count(*) FROM delivery d WHERE d.kind = ? AND d.channel <> 'call' AND d.recipient = ? AND d.sender = ?)
		+ (SELECT count(*) FROM delivery d JOIN area_run r ON r.id = d.about_run
			WHERE d.recipient = ? AND d.kind IN ('message', 'reply') AND d.conversation IS NULL
				AND d.transport IN ('queued', 'delivered', 'read') AND r.area = ?)`,
		KindAction, SubscriberUser, agent, SubscriberUser, agent)
	if err != nil {
		return 0, fmt.Errorf("sent by %s: %w", agent, err)
	}

	return n, nil
}

// MessageFiles is the recipient and the files list of run message id; store.ErrNotFound when there is none.
func MessageFiles(ctx context.Context, q store.Querier, id int64) (recipient, files string, err error) {
	m, err := store.One(ctx, q, func(sc store.Scanner) (RunMessage, error) {
		var m RunMessage

		serr := sc.Scan(&m.Recipient, &m.Files)

		return m, serr
	}, `SELECT recipient, `+filesOf("")+` FROM delivery WHERE id = ? AND channel = ? AND `+RunMessages(""), id, ChannelRun)

	return m.Recipient, m.Files, err
}

// QueuedFrom tells whether a queued message of sender with body about the topic waits for the agent.
func QueuedFrom(ctx context.Context, q store.Querier, agent, sender, body string, about Topic) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery WHERE channel = ? AND recipient = ? AND sender = ? AND body = ?
		AND item = ? AND task = ? AND transport = ? AND `+RunMessages(""), ChannelRun, agent, sender, strings.TrimSpace(body),
		about.Item, about.Task, TransportQueued)
	if err != nil {
		return false, fmt.Errorf("queued from %s: %w", sender, err)
	}

	return n > 0, nil
}

// DeepRow is a queued deep request with the HEAD its zone delta read, the deep job run that queued it and the reason an
// agent asked it for; no run takes it before NotBefore.
type DeepRow struct {
	ID                   int64
	Sender, Head, Reason string
	JobRun, NotBefore    int64
}

// QueuedDeep are the agent's queued deep requests, oldest first.
func QueuedDeep(ctx context.Context, q store.Querier, agent string) ([]DeepRow, error) {
	return store.All(ctx, q, func(sc store.Scanner) (DeepRow, error) {
		var r DeepRow

		err := sc.Scan(&r.ID, &r.Sender, &r.Head, &r.Reason, &r.JobRun, &r.NotBefore)

		return r, err
	}, `SELECT id, coalesce(sender, ''), coalesce(json_extract(payload, '$.head'), ''),
			coalesce(json_extract(payload, '$.reason'), ''), coalesce(json_extract(payload, '$.job_run'), 0), not_before
		FROM delivery WHERE channel = ? AND recipient = ? AND kind = ? AND transport = ? ORDER BY id`,
		ChannelRun, agent, KindDeep, TransportQueued)
}

// HeldSender is the sender of a delivery the run holds, "" for none: a deep one first, an agent's over the user's over
// patrol's, else the oldest.
func HeldSender(ctx context.Context, q store.Querier, run int64) (string, error) {
	sender, err := store.One(ctx, q, scanOne[string], `SELECT coalesce(sender, '') FROM delivery
		WHERE channel = ? AND taken_by_run = ?
		ORDER BY kind = ? DESC, kind = ? AND sender = ?, kind = ? AND sender = ?, id LIMIT 1`,
		ChannelRun, run, KindDeep, KindDeep, SubscriberPatrol, KindDeep, SubscriberUser)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("held sender of run %d: %w", run, err)
	}

	return sender, nil
}

// RewriteDeep gives the queued deep request id r's time, sender, body and payload, with no attempt and no delay.
func RewriteDeep(ctx context.Context, q store.Querier, id int64, r *Row) error {
	b, err := withMeta(ctx, q, r)
	if err != nil {
		return fmt.Errorf("rewrite deep %d: %w", id, err)
	}

	blocks, err := json.Marshal(b)
	if err != nil {
		return fmt.Errorf("rewrite deep %d: %w", id, err)
	}

	_, err = store.Exec(ctx, q, `UPDATE delivery SET at = ?, sender = ?, body = ?, blocks = ?, payload = ?,
			attempts = 0, not_before = 0
		WHERE id = ? AND kind = ? AND transport = ?`,
		r.At, r.Sender, bodyText(b), string(blocks), cmp.Or(r.Payload, noObject), id, KindDeep, TransportQueued)
	if err != nil {
		return fmt.Errorf("rewrite deep %d: %w", id, err)
	}

	return nil
}

// DeepTakers maps each of the deep job runs to the area run that took its deep request; one not taken is absent.
func DeepTakers(ctx context.Context, q store.Querier, jobRuns []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(jobRuns) == 0 {
		return out, nil
	}

	args := []any{ChannelRun, KindDeep}
	for _, id := range jobRuns {
		args = append(args, id)
	}

	type pair struct{ job, run int64 }

	list, err := store.All(ctx, q, func(sc store.Scanner) (pair, error) {
		var p pair

		err := sc.Scan(&p.job, &p.run)

		return p, err
	}, `SELECT json_extract(payload, '$.job_run'), taken_by_run FROM delivery WHERE channel = ? AND kind = ? AND taken_by_run > 0
		AND json_extract(payload, '$.job_run') IN (?`+strings.Repeat(", ?", len(jobRuns)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("deep takers: %w", err)
	}

	for _, p := range list {
		out[p.job] = p.run
	}

	return out, nil
}

// TakenDeep is the body of the deep request the run took; false when it took none.
func TakenDeep(ctx context.Context, q store.Querier, run int64) (body string, ok bool, err error) {
	body, err = store.One(ctx, q, scanOne[string], `SELECT coalesce(body, '') FROM delivery
		WHERE channel = ? AND kind = ? AND taken_by_run = ? ORDER BY id DESC LIMIT 1`, ChannelRun, KindDeep, run)
	if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	}

	if err != nil {
		return "", false, fmt.Errorf("taken deep of run %d: %w", run, err)
	}

	return body, true, nil
}

// TakenRuns are the ids of the runs a delivery took that are open or ended at or after since (0: open only).
func TakenRuns(ctx context.Context, q store.Querier, since int64) (map[int64]bool, error) {
	ids, err := store.All(ctx, q, scanOne[int64], `SELECT DISTINCT d.taken_by_run FROM delivery d JOIN area_run r ON r.id = d.taken_by_run
		WHERE r.ended = 0 OR (? > 0 AND r.ended >= ?)`, since, since)
	if err != nil {
		return nil, fmt.Errorf("taken runs: %w", err)
	}

	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}

	return out, nil
}

// TakenMessage is the sender and raw body of a delivery an agent run took.
type TakenMessage struct {
	Run          int64
	Sender, Body string
}

// TakenSince are the deliveries of any channel and kind that the area runs started since took.
func TakenSince(ctx context.Context, q store.Querier, since int64) ([]TakenMessage, error) {
	return store.All(ctx, q, func(sc store.Scanner) (TakenMessage, error) {
		var m TakenMessage

		err := sc.Scan(&m.Run, &m.Sender, &m.Body)

		return m, err
	}, `SELECT d.taken_by_run, coalesce(d.sender, ''), coalesce(d.body, '')
		FROM delivery d JOIN area_run a ON a.id = d.taken_by_run WHERE a.started >= ?`, since)
}

// ActionState is an action to the user with the agent that sent it and its conversation.
type ActionState struct {
	ID                   int64
	Sender, Conversation string
}

// ActionsToUser are the actions to the user sent from the unix time until the other, oldest first.
func ActionsToUser(ctx context.Context, q store.Querier, from, until int64) ([]ActionState, error) {
	return store.All(ctx, q, func(sc store.Scanner) (ActionState, error) {
		var a ActionState

		err := sc.Scan(&a.ID, &a.Sender, &a.Conversation)

		return a, err
	}, `SELECT id, sender, conversation FROM delivery
		WHERE kind = ? AND recipient = ? AND at >= ? AND at < ? ORDER BY id`, KindAction, SubscriberUser, from, until)
}

// Unanswered is a run message nobody answered; Exhausted tells it failed.
type Unanswered struct {
	ID        int64
	Recipient string
	Exhausted bool
}

// UnansweredFilter names the result of a run that answers.
type UnansweredFilter struct {
	Answer string
}

// owesAnswer is the condition that the run message under alias, "" or "d.", expects an answer: one with no conversation
// or a taken open check.
func owesAnswer(alias string) string {
	return RunMessages(alias) + ` AND ` + alias + `expects = 'answer' AND (` + alias + `conversation IS NULL OR ` + alias +
		`conversation = 'open' AND ` + alias + `taken_by_run IS NOT NULL)`
}

// FailedBy are the messages run took that failed, in the order sent.
func FailedBy(ctx context.Context, q store.Querier, run int64) ([]RunMessage, error) {
	return store.All(ctx, q, scanRunMessage, `SELECT `+runMessageColumns()+`
		FROM delivery WHERE channel = ? AND taken_by_run = ? AND transport = ? ORDER BY id`, ChannelRun, run, TransportFailed)
}

// UnansweredRunMessages are the messages to agents sent in [from, until) that expect an answer no run gave. Closed
// ones, runs ending Answer and replies no run took are left out.
func UnansweredRunMessages(ctx context.Context, q store.Querier, from, until int64, f UnansweredFilter) ([]Unanswered, error) {
	return store.All(ctx, q, func(sc store.Scanner) (Unanswered, error) {
		var (
			u      Unanswered
			failed int64
		)

		err := sc.Scan(&u.ID, &u.Recipient, &failed)
		u.Exhausted = failed != 0

		return u, err
	}, `SELECT d.id, d.recipient, d.transport = ?
		FROM delivery d LEFT JOIN area_run r ON r.id = d.taken_by_run
		WHERE d.channel = ? AND `+owesAnswer("d.")+`
		AND d.answered_at = 0 AND d.reason IN ('', '`+ReasonUnanswered+`')
		AND coalesce(r.result, '') != ?
		AND NOT (d.kind = 'reply' AND d.taken_by_run IS NULL) AND d.at >= ? AND d.at < ? ORDER BY d.id`,
		TransportFailed, ChannelRun, f.Answer, from, until)
}

// Comment is a row of channel item; Kind, Refs and FromPhone are its payload's, Refs a JSON list or empty.
type Comment struct {
	ID, Item, At, ReplyTo int64
	Sender, Body, Kind    string
	Refs                  string
	FromPhone             bool
}

// Comments are the item's comments, oldest first.
func Comments(ctx context.Context, q store.Querier, item int64) ([]Comment, error) {
	return store.All(ctx, q, func(sc store.Scanner) (Comment, error) {
		var c Comment

		err := sc.Scan(&c.ID, &c.Item, &c.At, &c.Sender, &c.Body, &c.ReplyTo, &c.Kind, &c.Refs, &c.FromPhone)

		return c, err
	}, `SELECT id, item, at, sender, body, reply_to,
		coalesce(json_extract(payload, '$.kind'), ''), coalesce(json_extract(payload, '$.refs'), ''),
		coalesce(json_extract(payload, '$.from_phone'), 0)
		FROM delivery WHERE channel = 'item' AND item = ? ORDER BY id`, item)
}

// CommentItem is the item of comment id; store.ErrNotFound when there is no such comment.
func CommentItem(ctx context.Context, q store.Querier, id int64) (int64, error) {
	return store.One(ctx, q, scanOne[int64], `SELECT item FROM delivery WHERE id = ? AND channel = 'item'`, id)
}

// Replied tells whether a comment replies to comment.
func Replied(ctx context.Context, q store.Querier, comment int64) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery WHERE channel = 'item' AND reply_to > 0 AND reply_to = ?`,
		comment)
	if err != nil {
		return false, fmt.Errorf("replies to comment %d: %w", comment, err)
	}

	return n > 0, nil
}

// PendingComment is a comment no later comment replies to, with the category of its item.
type PendingComment struct {
	ID, Item       int64
	Body, Category string
	FromPhone      bool
}

// UnansweredComments are the comments of sender, at or before the unix time, on issues in states that no comment replies
// to, oldest first.
func UnansweredComments(ctx context.Context, q store.Querier, states []string, sender string, before int64) ([]PendingComment, error) {
	if len(states) == 0 {
		return nil, nil
	}

	args := make([]any, 0, len(states))
	for _, s := range states {
		args = append(args, s)
	}

	args = append(args, sender, before)

	return store.All(ctx, q, func(sc store.Scanner) (PendingComment, error) {
		var c PendingComment

		err := sc.Scan(&c.ID, &c.Item, &c.Body, &c.Category, &c.FromPhone)

		return c, err
	}, `SELECT c.id, c.item, c.body, i.category, coalesce(json_extract(c.payload, '$.from_phone'), 0)
		FROM delivery c JOIN item i ON i.id = c.item
		WHERE c.channel = 'item' AND i.kind = 'issue' AND i.state IN (?`+strings.Repeat(`, ?`, len(states)-1)+`)
		AND c.sender = ? AND c.at <= ?
		AND NOT EXISTS (SELECT 1 FROM delivery r WHERE r.reply_to > 0 AND r.reply_to = c.id AND r.channel = 'item')
		ORDER BY c.id`, args...)
}

// DeleteOfTask drops every row of the task but the messages from patrol to an agent that wait or lack a read.
func DeleteOfTask(ctx context.Context, q store.Querier, task string) error {
	if _, err := store.Exec(ctx, q, `DELETE FROM delivery WHERE task = ? AND NOT (channel = ? AND kind = ? AND sender = ?
		AND transport IN (?, ?))`, task, ChannelRun, KindMessage, SubscriberPatrol, TransportQueued, TransportDelivered); err != nil {
		return fmt.Errorf("delete rows of %s: %w", task, err)
	}

	return nil
}

// DeleteOfItem drops the item's questions with their replies, and its comments.
func DeleteOfItem(ctx context.Context, q store.Querier, item int64) error {
	if _, err := store.Exec(ctx, q, `DELETE FROM delivery WHERE kind = 'reply'
		AND reply_to IN (SELECT id FROM delivery WHERE kind = 'question' AND item = ?)`, item); err != nil {
		return fmt.Errorf("prune replies: %w", err)
	}

	if _, err := store.Exec(ctx, q, `DELETE FROM delivery WHERE kind = 'question' AND item = ?`, item); err != nil {
		return fmt.Errorf("prune questions: %w", err)
	}

	if _, err := store.Exec(ctx, q, `DELETE FROM delivery WHERE channel = 'item' AND item = ?`, item); err != nil {
		return fmt.Errorf("prune comments: %w", err)
	}

	return nil
}

// SentSince tells whether sender sent a row of kind about the task at or after since.
func SentSince(ctx context.Context, q store.Querier, task, sender, kind string, since int64) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM delivery WHERE task = ? AND sender = ? AND kind = ? AND at >= ?`,
		task, sender, kind, since)
	if err != nil {
		return false, fmt.Errorf("rows sent: %w", err)
	}

	return n > 0, nil
}

// OpenRow is a queued or delivered row, as the page lists it.
type OpenRow struct {
	ID, At, Attempts, NotBefore                               int64
	DeliveredAt, ReadAt, AnsweredAt, ClosedAt, FailedAt       int64
	Recipient, Channel, Transport, Conversation, Sender, Body string
	Blocks                                                    Blocks
	Expects                                                   Expects
}

const openDelivery = `transport IN ('queued', 'delivered') AND (conversation IS NULL OR conversation = 'open')`

// LiveRows are the open rows due now and those read or failed since, but questions of items and cancelled rows.
func LiveRows(ctx context.Context, q store.Querier, since int64) ([]OpenRow, error) {
	return store.All(ctx, q, func(sc store.Scanner) (OpenRow, error) {
		var r OpenRow

		err := sc.Scan(&r.ID, &r.Recipient, &r.Channel, &r.Transport, &r.Conversation, &r.Sender, &r.Body, &r.At, &r.Attempts,
			&r.DeliveredAt, &r.ReadAt, &r.AnsweredAt, &r.ClosedAt, &r.FailedAt, column(&r.Blocks), &r.Expects)

		return r, err
	}, `SELECT id, recipient, channel, transport, coalesce(conversation, ''), sender, body, at, attempts,
			delivered_at, read_at, answered_at, closed_at, failed_at, blocks, expects FROM delivery
		WHERE NOT (kind = 'question' AND item > 0)
			AND ((`+openDelivery+` AND not_before <= unixepoch())
				OR (transport IN ('read', 'failed') AND reason <> 'cancelled' AND max(read_at, failed_at) >= ?))
		ORDER BY id`, since)
}

// DeliveryFilter narrows ListDeliveries by Kind, State (queued, delivered, read, failed, cancelled) and Item when set.
type DeliveryFilter struct {
	Kind, State string
	Item        int64
	// SettledSince is the unix time from which settled, failed and cancelled rows count; 0 lists the open rows only.
	SettledSince int64
}

// DeliveryEntry is a row of ListDeliveries with its causes: 0 when unset, the event's kind, item and task from the journal.
type DeliveryEntry struct {
	OpenRow

	Kind, Reason, ClosedBy, EventKind, EventTask, EventItemKind string
	CauseEvent, CauseSubscription, CauseDelivery, CauseStep     int64
	EventItem, Item                                             int64
}

// ListDeliveries lists the open rows and those of f's window but an item's questions, oldest first.
func ListDeliveries(ctx context.Context, q store.Querier, f DeliveryFilter) ([]DeliveryEntry, error) {
	where := []string{`NOT (d.kind = 'question' AND d.item > 0)`}
	args := []any{}

	const open = `d.transport IN ('queued', 'delivered') AND (d.conversation IS NULL OR d.conversation = 'open')`

	window := `(` + open + `)`

	if f.SettledSince > 0 {
		window = `(` + open + ` OR max(d.at, d.delivered_at, d.read_at, d.answered_at, d.closed_at, d.failed_at) >= ?)`

		args = append(args, f.SettledSince)
	}

	where = append(where, window)

	if f.Kind != "" {
		where = append(where, `d.kind = ?`)
		args = append(args, f.Kind)
	}

	if f.Item > 0 {
		where = append(where, `d.item = ?`)
		args = append(args, f.Item)
	}

	switch f.State {
	case "":
	case ReasonCancelled:
		where = append(where, `d.transport = 'read' AND d.reason = 'cancelled'`)
	case TransportRead:
		where = append(where, `d.transport = 'read' AND d.reason <> 'cancelled'`)
	default:
		where = append(where, `d.transport = ?`)
		args = append(args, f.State)
	}

	rows, err := store.All(ctx, q, func(sc store.Scanner) (DeliveryEntry, error) {
		var e DeliveryEntry

		err := sc.Scan(&e.ID, &e.Recipient, &e.Channel, &e.Transport, &e.Conversation, &e.Sender, &e.Body, &e.At, &e.Attempts,
			&e.DeliveredAt, &e.ReadAt, &e.AnsweredAt, &e.ClosedAt, &e.FailedAt, &e.NotBefore, column(&e.Blocks), &e.Expects,
			&e.Kind, &e.Reason, &e.ClosedBy, &e.CauseEvent, &e.CauseSubscription, &e.CauseDelivery, &e.CauseStep,
			&e.EventKind, &e.EventItem, &e.EventTask, &e.EventItemKind, &e.Item)

		return e, err
	}, `SELECT d.id, d.recipient, d.channel, d.transport, coalesce(d.conversation, ''), d.sender, d.body, d.at, d.attempts,
			d.delivered_at, d.read_at, d.answered_at, d.closed_at, d.failed_at, d.not_before, d.blocks, d.expects,
			d.kind, d.reason, d.closed_by, d.cause_event, d.cause_subscription, d.cause_delivery, d.cause_step,
			coalesce(e.kind, ''), coalesce(e.item, 0), coalesce(e.task, ''), coalesce(i.kind, ''), d.item
		FROM delivery d LEFT JOIN event e ON e.seq = d.cause_event AND d.cause_event > 0
			LEFT JOIN item i ON i.id = e.item AND e.item > 0
		WHERE `+strings.Join(where, " AND ")+` ORDER BY d.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}

	return rows, nil
}

// RunEventKeys are the payload keys of the events of kind behind the rows run took, oldest first, each once.
func RunEventKeys(ctx context.Context, q store.Querier, run int64, kind string) ([]string, error) {
	return store.All(ctx, q, scanOne[string],
		`SELECT DISTINCT coalesce(json_extract(e.payload, '$.key'), '') FROM delivery d JOIN event e ON e.seq = d.cause_event
		WHERE d.taken_by_run = ? AND d.cause_event > 0 AND e.kind = ? ORDER BY e.seq`, run, kind)
}

// Mail is a row a sender sent to a session, with the session's kind and task.
type Mail struct {
	At             int64
	To, Kind, Task string
	Text           string
}

// MailFrom are the newest limit session rows sender sent after the unix time, newest first.
func MailFrom(ctx context.Context, q store.Querier, sender string, since int64, limit int) ([]Mail, error) {
	return store.All(ctx, q, func(sc store.Scanner) (Mail, error) {
		var m Mail

		err := sc.Scan(&m.At, &m.To, &m.Kind, &m.Task, &m.Text)

		return m, err
	}, `SELECT e.at, e.recipient, COALESCE(s.kind, ''), COALESCE(s.task_key, ''), e.body
		FROM delivery e LEFT JOIN session s ON s.name = e.recipient
		WHERE e.channel = 'session' AND e.sender = ? AND e.at > ? ORDER BY e.at DESC LIMIT ?`, sender, since, limit)
}

// SessionRow is a row of channel session; DeliveredAt is 0 until it is handed over and TimeoutAt 0 for the channel's default.
type SessionRow struct {
	ID, At, DeliveredAt, Attempts, TimeoutAt int64
	Recipient, Sender, Body, Transport       string
}

// SessionRows are the rows of channel session that where, a condition on the row and its arguments, selects, oldest first.
func SessionRows(ctx context.Context, q store.Querier, where string, args ...any) ([]SessionRow, error) {
	return store.All(ctx, q, func(sc store.Scanner) (SessionRow, error) {
		var r SessionRow

		err := sc.Scan(&r.ID, &r.At, &r.Recipient, &r.Sender, &r.Body, &r.DeliveredAt, &r.Transport, &r.Attempts, &r.TimeoutAt)

		return r, err
	}, `SELECT id, at, recipient, sender, body, delivered_at, transport, attempts, timeout_at FROM delivery
		WHERE channel = ? AND `+where+` ORDER BY id`, append([]any{ChannelSession}, args...)...)
}

// SessionBody is the body of row id.
func SessionBody(ctx context.Context, q store.Querier, id int64) (string, error) {
	return store.One(ctx, q, scanOne[string], `SELECT body FROM delivery WHERE id = ?`, id)
}

// SessionMail selects the time, recipient, sender and body of the session rows after the bound unix time, newest first.
const SessionMail = `SELECT at, recipient, sender, body, '', '' FROM delivery
		WHERE channel = 'session' AND at > ? AND recipient <> '' ORDER BY id DESC`

// ItemTalkStamps is the subquery of each item's newest row id as talk and the sum of its rows' two axes as moved.
func ItemTalkStamps() string {
	return `(SELECT item, max(id) AS talk,
				sum(CASE transport WHEN 'delivered' THEN 1 WHEN 'read' THEN 2 WHEN 'failed' THEN 3 ELSE 0 END
					+ CASE conversation WHEN 'answered' THEN 4 WHEN 'closed' THEN 8 ELSE 0 END) AS moved
			FROM delivery WHERE item > 0 GROUP BY item)`
}

// CommentItems is the subquery of the item of each comment that where, a condition on item, selects.
func CommentItems(where string) string {
	return `SELECT item FROM delivery WHERE channel = 'item' AND ` + where
}

// CausedRunMessage is the table and condition of a LEFT JOIN to the run message under alias that the event seq caused;
// the recipient is its one argument.
func CausedRunMessage(alias, seq string) string {
	return fmt.Sprintf(`delivery %[1]s ON %[1]s.cause_event = %[2]s AND %[1]s.channel = 'run' AND %[1]s.recipient = ?`, alias, seq)
}

// QueuedTo is the subquery that counts the run messages queued and due for the recipient, its one argument.
func QueuedTo() string {
	return `(SELECT count(*) FROM delivery
			WHERE channel = 'run' AND recipient = ? AND transport = 'queued' AND not_before <= unixepoch() AND ` + claimable("") +
		` AND ` + RunMessages("") + `)`
}

// StampQuery is the query for the stamp of the rows where selects.
func StampQuery(where string) string {
	return `SELECT COUNT(*) || ':' || COALESCE(MAX(id), 0) || ':' || COALESCE(MAX(delivered_at), 0) || ':' || COALESCE(MAX(read_at), 0) ||
		':' || COALESCE(MAX(answered_at), 0) || ':' || COALESCE(MAX(closed_at), 0) || ':' || COALESCE(MAX(failed_at), 0)
		FROM delivery WHERE ` + where
}

// MovesStamp is the query for the stamp of the rows ToUser lists.
const MovesStamp = `SELECT COUNT(*) || ':' || COALESCE(MAX(d.id), 0) || ':' || COALESCE(SUM(d.id), 0) FROM delivery d
		WHERE (` + userWait + ` OR ` + userMessage + `)`

// UnansweredComment is the condition that the item in itemColumn holds a comment of the user's no later comment replies to;
// sender is bound as its one argument.
func UnansweredComment(itemColumn string) string {
	return fmt.Sprintf(`EXISTS (
			SELECT 1 FROM delivery c WHERE c.channel = 'item' AND c.item = %s AND c.sender = ?
			AND NOT EXISTS (SELECT 1 FROM delivery r WHERE r.reply_to > 0 AND r.reply_to = c.id AND r.channel = 'item'))`, itemColumn)
}

func count(ctx context.Context, q store.Querier, what, query string, args ...any) (int64, error) {
	res, err := store.Exec(ctx, q, query, args...)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}

	n, _ := res.RowsAffected()

	return n, nil
}

func move(ctx context.Context, q store.Querier, query string, args ...any) (bool, error) {
	res, err := store.Exec(ctx, q, query, args...)
	if err != nil {
		return false, fmt.Errorf("delivery: %w", err)
	}

	n, _ := res.RowsAffected()

	return n > 0, nil
}
