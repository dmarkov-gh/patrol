package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/store"
)

var ErrNoAsk = errors.New("no such ask")

func authors() []string {
	return append([]string{AuthorUser, RoleSteward, RoleForeman, RoleInspector, RolePatrol}, Roles()...)
}

func actions() []string {
	return []string{ActLand, ActApprove, ActRework, ActDrop, ActReply, ActShip, ActPost, ActDone, ActContinue, ActAccept, ActDefer}
}

func artKinds() []string { return []string{ArtShot, ArtMockup, ArtProposed, ArtLog, ArtDoc} }

// Option is one lettered answer to an ask; Action is what the flow does on it.
type Option = bus.Option

// Ask is one question to the user.
type Ask struct {
	ID         int64    `json:"id"`
	Item       int64    `json:"item"`
	Step       int64    `json:"step,omitempty"`
	At         int64    `json:"at"`
	Question   string   `json:"question"`
	Options    []Option `json:"options"`
	Answered   int64    `json:"answered,omitempty"`
	AnswerKey  string   `json:"answer_key,omitempty"`
	AnswerText string   `json:"answer_text,omitempty"`
	Tree       string   `json:"-"` // the change hash a phone's or the deputy's Land holds for; empty for an answer from the Mac
	// By is who answered, AuthorUser or AuthorDeputy, and Basis whose verdicts the deputy's answer rests on.
	By    string   `json:"answered_by,omitempty"`
	Basis []string `json:"basis,omitempty"`
	// Findings are the notes a ship or land ask puts to the user's fix or accept pick, one each.
	Findings []contract.Finding `json:"findings,omitempty"`
}

// CommentKind is what a patrol-written comment is; the page draws it as a label.
type CommentKind string

// The kinds of a patrol-written comment.
const (
	CmtRewrote  CommentKind = "rewrote"
	CmtHolds    CommentKind = "holds"
	CmtSplit    CommentKind = "split"
	CmtMerged   CommentKind = "merged"
	CmtUnstuck  CommentKind = "unstuck"
	CmtLeftAsIs CommentKind = "left-as-is"
	CmtRerun    CommentKind = "rerun"
	CmtDep      CommentKind = "dep"
)

func commentKinds() []CommentKind {
	return []CommentKind{CmtRewrote, CmtHolds, CmtSplit, CmtMerged, CmtUnstuck, CmtLeftAsIs, CmtRerun, CmtDep}
}

// Comment is one line of an item's conversation.
type Comment struct {
	ID      int64       `json:"id"`
	Item    int64       `json:"item"`
	At      int64       `json:"at"`
	Author  string      `json:"author"`
	Body    string      `json:"body"`
	ReplyTo int64       `json:"reply_to,omitempty"`
	Kind    CommentKind `json:"kind,omitempty"`
	// Refs are the item ids a kinded comment names.
	Refs      []int64     `json:"refs,omitempty"`
	Blocks    *bus.Blocks `json:"blocks,omitempty"`
	FromPhone bool        `json:"from_phone,omitempty"` // the user wrote it on a paired phone
}

// Artifact is a file of an item: a shot, mockup, proposed file, log or document.
type Artifact struct {
	ID   int64 `json:"id"`
	Item int64 `json:"item"`
	Step int64 `json:"step,omitempty"`
	// Comment and Ask are the user's comment or answered ask an upload came with; neither for the filing's.
	Comment int64  `json:"comment,omitempty"`
	Ask     int64  `json:"ask,omitempty"`
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Label   string `json:"label,omitempty"`
	At      int64  `json:"at"`
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}

	return id
}

// AskUser stores a question with its options and moves the item to asking.
func (s *Store) AskUser(ctx context.Context, a *Ask) (int64, error) {
	err := checkAsk(a)
	if err != nil {
		return 0, err
	}

	q := &bus.QuestionBlock{Text: a.Question, Options: a.Options}

	var id int64

	err = s.change(ctx, func(t *txn) error {
		pay := map[string]any{"step": a.Step}
		if len(a.Findings) > 0 {
			pay["findings"] = a.Findings
		}

		payload, perr := json.Marshal(pay)
		if perr != nil {
			return fmt.Errorf("ask step: %w", perr)
		}

		kind, _, kerr := t.kindState(ctx, a.Item)
		if kerr != nil {
			return kerr
		}

		var insErr error

		id, insErr = bus.Insert(ctx, t.Tx, &bus.Row{At: t.at, Channel: bus.ChannelNote, Recipient: AuthorUser,
			Sender: LeaderOf(kind), Blocks: bus.Blocks{Question: q}, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered,
			Kind: bus.KindQuestion, Payload: string(payload), Item: a.Item})
		if insErr != nil {
			return fmt.Errorf("ask: %w", insErr)
		}

		insErr = t.log(ctx, EventAsked, RoleSteward, a.Item, a.Step, map[string]any{keyAsk: id})
		if insErr != nil {
			return insErr
		}

		return t.setState(ctx, a.Item, RoleSteward, StateAsking, Waiting{})
	})

	return id, err
}

func checkAsk(a *Ask) error {
	if strings.TrimSpace(a.Question) == "" || len(a.Options) == 0 {
		return invalid("an ask needs a question and an option")
	}

	seen := map[string]bool{}

	for k, o := range a.Options {
		if o.Key == "" || seen[o.Key] || !slices.Contains(actions(), o.Action) || strings.TrimSpace(o.Label) == "" || !switchOK(a.Options, k) {
			return invalid("option %+v", o)
		}

		seen[o.Key] = true
	}

	return nil
}

// switchOK says option k is no switch, or a switch after a landing option; On and Required need a switch, Required needs On.
func switchOK(opts []Option, k int) bool {
	o := &opts[k]

	if !o.Switch {
		return !o.On && !o.Required
	}

	return k > 0 && opts[k-1].Action == ActLand && (o.On || !o.Required)
}

// Answer records the user's option, with any text, on an open ask; it returns the option.
func (s *Store) Answer(ctx context.Context, askID int64, key, text string, files ...Files) (Option, error) {
	return s.AnswerPicked(ctx, askID, key, text, nil, nil, files...)
}

// AnswerPicked is Answer that also journals the findings the user picked to fix and those accepted.
func (s *Store) AnswerPicked(
	ctx context.Context, askID int64, key, text string, fixed, accepted []contract.Finding, files ...Files,
) (Option, error) {
	return s.answer(ctx, askID, &answerOf{by: AuthorUser, key: key, text: text, fixed: fixed, accepted: accepted, files: files})
}

func (s *Store) answer(ctx context.Context, askID int64, a *answerOf) (Option, error) {
	var picked Option

	text := strings.TrimSpace(a.text)

	err := s.change(ctx, func(t *txn) error {
		item, opt, err := t.openOption(ctx, askID, a.key)
		if err != nil {
			return err
		}

		picked = opt

		if cerr := a.allowed(ctx, t, &picked); cerr != nil {
			return cerr
		}

		if cerr := checkText(&picked, text); cerr != nil {
			return cerr
		}

		ref := ""
		if picked.Action == ActDefer {
			if ref, err = t.deferRef(ctx, item, text); err != nil {
				return err
			}
		}

		_, err = bus.AnswerQuestion(ctx, t.Tx, askID, t.at)
		if err != nil {
			return fmt.Errorf("answer %d: %w", askID, err)
		}

		if rerr := t.setReviewer(ctx, item, &picked, text); rerr != nil {
			return rerr
		}

		// The Land ask's Rework option carries ActReply.
		if picked.Action == ActRework || picked.Action == ActReply {
			if rerr := t.dropFailedReplay(ctx, item); rerr != nil {
				return rerr
			}
		}

		err = t.log(ctx, EventAnswered, a.by, item, 0, a.event(askID, picked.Action))
		if err != nil {
			return err
		}

		if ferr := t.logPicks(ctx, item, askID, a); ferr != nil {
			return ferr
		}

		if rerr := t.replyAnswer(ctx, item, askID, &picked, a, text); rerr != nil {
			return rerr
		}

		if ferr := t.attachReply(ctx, item, askID, a.files); ferr != nil {
			return ferr
		}

		return t.handBack(ctx, item, askID, a.by, picked.Action, ref)
	})

	return picked, err
}

// logPicks journals the findings the answer picked to fix and those accepted.
func (t *txn) logPicks(ctx context.Context, item, askID int64, a *answerOf) error {
	if len(a.fixed)+len(a.accepted) == 0 {
		return nil
	}

	return t.log(ctx, EventFindings, a.by, item, 0, map[string]any{keyAsk: askID, "findings": a.accepted, "fix": a.fixed})
}

func checkText(o *Option, text string) error {
	switch {
	case o.Action == ActReply && text == "":
		return invalid("option %q needs a text", o.Key)
	case o.Action == ActShip:
		return checkReviewers(o.Pick, text)
	}

	return nil
}

// setReviewer records the names a ship option was answered with as the item's reviewers.
func (t *txn) setReviewer(ctx context.Context, item int64, o *Option, text string) error {
	if o.Action != ActShip || text == "" {
		return nil
	}

	if text != NoReviewer {
		text = ReviewerText((&Extra{Reviewer: text}).Reviewers())
	}

	if _, err := t.ExecContext(ctx, `UPDATE item SET reviewer = ?, updated = ? WHERE id = ?`, text, t.at, item); err != nil {
		return fmt.Errorf("item %d reviewer: %w", item, err)
	}

	return nil
}

// handBack returns an item asking until by answered to the flow, an issue via a free slot unless slotless; an intake
// reply reruns its step and a deferral waits on ref.
func (t *txn) handBack(ctx context.Context, item, askID int64, by, action, ref string) error {
	kind, st, err := t.kindState(ctx, item)
	if err != nil || st != StateAsking {
		return err
	}

	if action == ActDefer {
		return t.setState(ctx, item, by, StateWaiting, Waiting{Reason: WaitDeferred, Ref: ref})
	}

	back := func() error {
		if kind == KindIssue {
			free, ferr := t.slotless(ctx, item, askID, action)
			if ferr != nil {
				return ferr
			}

			if !free {
				return t.setState(ctx, item, by, StateWaiting, Waiting{Reason: WaitSlot})
			}
		}

		return t.setState(ctx, item, by, StateWorking, Waiting{})
	}

	if action != ActReply {
		return back()
	}

	step, err := t.intakeRerun(ctx, askID)
	if err != nil {
		return err
	}

	if step == "" {
		return back()
	}

	if serr := t.setState(ctx, item, by, StateNew, Waiting{}); serr != nil {
		return serr
	}

	return t.markRetried(ctx, item, by, step)
}

// slotless says the answer starts no step that takes a slot: a land, a drop, or a mockup-only issue's approved mockup.
func (t *txn) slotless(ctx context.Context, item, askID int64, action string) (bool, error) {
	if action != ActApprove {
		return action == ActLand || action == ActDrop, nil
	}

	step, _, _, err := bus.QuestionStep(ctx, t.Tx, askID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("ask %d step: %w", askID, err)
	}

	if step != StepMockup {
		return false, nil
	}

	i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, item))
	if err != nil {
		return false, fmt.Errorf("item %d: %w", item, err)
	}

	return i.Shape.MockupOnly, nil
}

// intakeRerun is the intake step a reply to the ask reruns: its triage, or a first-attempt groom that answered wontfix.
func (t *txn) intakeRerun(ctx context.Context, askID int64) (string, error) {
	step, result, attempt, err := bus.QuestionStep(ctx, t.Tx, askID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("ask %d step: %w", askID, err)
	}

	if step == StepTriage || step == StepGroom && attempt == 0 && result == ResWontfix {
		return step, nil
	}

	return "", nil
}

// openOption is the item of an unanswered ask and its option key.
func (t *txn) openOption(ctx context.Context, askID int64, key string) (item int64, picked Option, err error) {
	var opts []Option

	item, raw, conversation, err := bus.QuestionRow(ctx, t.Tx, askID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, Option{}, fmt.Errorf("%w %d", ErrNoAsk, askID)
	}

	if err != nil {
		return 0, Option{}, fmt.Errorf("ask %d: %w", askID, err)
	}

	if conversation != bus.ConversationOpen {
		return 0, Option{}, fmt.Errorf("%w: ask %d is answered", ErrState, askID)
	}

	if err = json.Unmarshal([]byte(raw), &opts); err != nil {
		return 0, Option{}, fmt.Errorf("ask %d: %w", askID, err)
	}

	i := slices.IndexFunc(opts, func(o Option) bool { return o.Key == key })
	if i < 0 {
		return 0, Option{}, invalid("ask %d has no option %q", askID, key)
	}

	return item, opts[i], nil
}

// AskItem is the item an ask belongs to.
func (s *Store) AskItem(ctx context.Context, askID int64) (int64, error) {
	item, _, _, err := bus.QuestionRow(ctx, s.db, askID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, fmt.Errorf("%w %d", ErrNoAsk, askID)
	}

	if err != nil {
		return 0, fmt.Errorf("ask %d: %w", askID, err)
	}

	return item, nil
}

// askOfQuestion is the ask a question row of an item reads as.
func askOfQuestion(x *bus.Question) (Ask, error) {
	a := Ask{ID: x.ID, Item: x.Item, Step: x.Step, At: x.At, Question: x.Body, Answered: x.Answered, AnswerKey: x.AnswerKey,
		AnswerText: x.ReplyText, Tree: x.ReplyTree, By: x.ReplySender}

	if err := json.Unmarshal([]byte(x.Options), &a.Options); err != nil {
		return Ask{}, fmt.Errorf("ask %d: %w", a.ID, err)
	}

	if x.ReplyBasis != "" {
		if err := json.Unmarshal([]byte(x.ReplyBasis), &a.Basis); err != nil {
			return Ask{}, fmt.Errorf("ask %d basis: %w", a.ID, err)
		}
	}

	if x.Findings != "" {
		if err := json.Unmarshal([]byte(x.Findings), &a.Findings); err != nil {
			return Ask{}, fmt.Errorf("ask %d findings: %w", a.ID, err)
		}
	}

	return a, nil
}

// Asks is the item's asks, oldest first.
func (s *Store) Asks(ctx context.Context, id int64) ([]Ask, error) {
	rows, err := bus.ItemQuestions(ctx, s.db, id)
	if err != nil {
		return nil, fmt.Errorf("asks of #%d: %w", id, err)
	}

	var out []Ask

	for i := range rows {
		a, serr := askOfQuestion(&rows[i])
		if serr != nil {
			return nil, fmt.Errorf("asks of #%d: %w", id, serr)
		}

		out = append(out, a)
	}

	return out, nil
}

// AddComment appends to the item's conversation; replyTo names the comment it answers.
func (s *Store) AddComment(ctx context.Context, id int64, author, body string, replyTo int64) (int64, error) {
	if !slices.Contains(authors(), author) && author != AuthorPlanner && author != AuthorChat {
		return 0, invalid("author %q", author)
	}

	body = strings.TrimSpace(body)
	if body == "" {
		return 0, invalid("empty comment")
	}

	var cid int64

	err := s.change(ctx, func(t *txn) (err error) {
		cid, err = t.addComment(ctx, id, author, body, replyTo)

		return err
	})

	return cid, err
}

// AddCommentKind appends a comment of a kind naming the items in refs; its body may be empty.
func (s *Store) AddCommentKind(ctx context.Context, id int64, author string, kind CommentKind, refs []int64, body string) (int64, error) {
	if !slices.Contains(authors(), author) {
		return 0, invalid("author %q", author)
	}

	if !slices.Contains(commentKinds(), kind) {
		return 0, invalid("comment kind %q", kind)
	}

	body = strings.TrimSpace(body)

	var cid int64

	err := s.change(ctx, func(t *txn) (err error) {
		cid, err = t.addKindedComment(ctx, id, author, kind, refs, body, 0)

		return err
	})

	return cid, err
}

// addComment inserts a checked plain comment and journals it.
func (t *txn) addComment(ctx context.Context, id int64, author, body string, replyTo int64) (int64, error) {
	return t.addKindedComment(ctx, id, author, "", nil, body, replyTo)
}

// addKindedComment inserts a checked comment and journals it.
func (t *txn) addKindedComment(
	ctx context.Context, id int64, author string, kind CommentKind, refs []int64, body string, replyTo int64,
) (int64, error) {
	return t.insertComment(ctx, id, author, commentPayload{Kind: kind, Refs: refs}, body, replyTo)
}

func (t *txn) insertComment(ctx context.Context, id int64, author string, p commentPayload, body string, replyTo int64) (int64, error) {
	err := t.touch(ctx, id)
	if err != nil {
		return 0, err
	}

	if replyTo != 0 {
		of, oerr := bus.CommentItem(ctx, t.Tx, replyTo)
		if oerr != nil || of != id {
			return 0, invalid("comment %d is not on #%d", replyTo, id)
		}
	}

	var (
		ikind Kind
		task  string
	)

	err = t.QueryRowContext(ctx, `SELECT kind, task FROM item WHERE id = ?`, id).Scan(&ikind, &task)
	if err != nil {
		return 0, fmt.Errorf("comment item %d: %w", id, err)
	}

	payload, err := json.Marshal(p)
	if err != nil {
		return 0, fmt.Errorf("comment payload: %w", err)
	}

	to := AuthorUser
	if author == AuthorUser {
		to = LeaderOf(ikind)
	}

	cid, err := bus.Insert(ctx, t.Tx, &bus.Row{At: t.at, Channel: bus.ChannelItem, Recipient: to, Sender: author,
		Blocks: bus.TextBlocks(body), Expects: bus.ExpectsNone, Transport: bus.TransportRead, ReplyTo: replyTo, Item: id, Task: task,
		Payload: string(payload)})
	if err != nil {
		return 0, fmt.Errorf("comment: %w", err)
	}

	return cid, t.log(ctx, EventComment, author, id, 0, map[string]any{"comment": cid, "reply_to": replyTo})
}

// commentPayload is what a comment's delivery keeps besides the row's columns; unset keys stay out.
type commentPayload struct {
	Kind      CommentKind `json:"kind,omitempty"`
	Refs      []int64     `json:"refs,omitempty"`
	FromPhone bool        `json:"from_phone,omitempty"`
}

// Tag is "[kind #a #b]" of a kinded comment, else "".
func (c *Comment) Tag() string {
	if c.Kind == "" {
		return ""
	}

	var tag strings.Builder

	tag.WriteString("[" + string(c.Kind))

	for _, r := range c.Refs {
		tag.WriteString(" #" + strconv.FormatInt(r, 10))
	}

	tag.WriteString("]")

	return tag.String()
}

func commentOfRow(r *bus.Comment) (Comment, error) {
	c := Comment{ID: r.ID, Item: r.Item, At: r.At, Author: r.Sender, Body: r.Body, ReplyTo: r.ReplyTo, Kind: CommentKind(r.Kind),
		FromPhone: r.FromPhone}

	if r.Refs != "" {
		if err := json.Unmarshal([]byte(r.Refs), &c.Refs); err != nil {
			return c, fmt.Errorf("comment %d refs: %w", c.ID, err)
		}
	}

	return c, nil
}

const (
	openAction     = "open"
	doneAction     = "done"
	refusedAction  = "refused"
	answeredAction = "answered"
)

// CheckPassed, CheckFailed and CheckUser are the State of a closed check; CheckLater leaves it open.
const (
	CheckPassed = "passed"
	CheckFailed = "failed"
	CheckUser   = "user"
	CheckLater  = "later"
)

// Action is what an item waits for the user to do, or for Agent to check; State is open, done, refused or answered.
type Action struct {
	ID         int64  `json:"id"`
	At         int64  `json:"at"`
	AnsweredAt int64  `json:"answered_at,omitempty"`
	Text       string `json:"text"`
	Command    string `json:"command,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Bind       string `json:"bind,omitempty"`
	State      string `json:"state"`
	Answer     string `json:"answer,omitempty"`
	Agent      string `json:"agent,omitempty"` // the checker of a check; empty for an ask to the user
	Delay      string `json:"delay,omitempty"`
	Due        int64  `json:"due,omitempty"` // when a check runs, once its bind is met
	Tried      string `json:"tried,omitempty"`
	// On is the event a check waits for, Seen how many of its count came.
	On   *EventBind `json:"on,omitempty"`
	Seen int        `json:"seen,omitempty"`
}

func firstReply(th *bus.Thread) bus.Thread {
	if len(th.Replies) == 0 {
		return bus.Thread{}
	}

	return th.Replies[0]
}

// askOf is the item question th with its answer.
func askOf(th *bus.Thread) (Ask, error) {
	a := Ask{ID: th.ID, Item: th.Item, At: th.At, Question: th.Body, Answered: th.Ended}

	if err := json.Unmarshal([]byte(th.Options), &a.Options); err != nil {
		return a, fmt.Errorf("ask %d: %w", a.ID, err)
	}

	var carried struct {
		Step     int64              `json:"step"`
		Findings []contract.Finding `json:"findings"`
	}

	if err := json.Unmarshal([]byte(th.Payload), &carried); err != nil {
		return a, fmt.Errorf("ask %d: %w", a.ID, err)
	}

	a.Step = carried.Step
	a.Findings = carried.Findings

	r := firstReply(th)

	switch th.Conversation {
	case bus.ConversationOpen:
	case bus.ConversationClosed:
		a.AnswerKey = AnswerClosed
	default:
		var keys []string
		if err := json.Unmarshal([]byte(r.Options), &keys); err == nil && len(keys) > 0 {
			a.AnswerKey = keys[0]
		}

		a.AnswerText, a.By, a.Basis = textOf(&r), r.Sender, basisOf(&r)
	}

	return a, nil
}

func textOf(r *bus.Thread) string {
	var carried struct {
		Text string `json:"text"`
	}

	if err := json.Unmarshal([]byte(r.Payload), &carried); err != nil {
		return ""
	}

	return carried.Text
}

// actionOf is the item action th with how the user settled it.
func actionOf(th *bus.Thread) (Action, error) {
	a := Action{ID: th.ID, At: th.At, AnsweredAt: th.Ended, Text: th.Body, State: openAction}

	var carried struct {
		Command string     `json:"command"`
		Dir     string     `json:"dir"`
		Bind    string     `json:"bind"`
		Delay   string     `json:"delay"`
		Due     int64      `json:"due"`
		Tried   string     `json:"tried"`
		On      *EventBind `json:"on"`
		Seen    []int64    `json:"seen"`
	}

	if err := json.Unmarshal([]byte(th.Payload), &carried); err != nil {
		return a, fmt.Errorf("action %d: %w", a.ID, err)
	}

	a.Command, a.Dir, a.Bind, a.Delay, a.Due, a.Tried = carried.Command, carried.Dir, carried.Bind, carried.Delay, carried.Due,
		carried.Tried
	a.On, a.Seen = carried.On, len(carried.Seen)

	if th.Recipient != AuthorUser {
		a.Agent = th.Recipient
	}

	if th.Conversation == bus.ConversationOpen {
		return a, nil
	}

	r := firstReply(th)
	a.State, a.Answer = answeredAction, textOf(&r)

	var keys []string
	if err := json.Unmarshal([]byte(r.Options), &keys); err == nil && len(keys) > 0 &&
		slices.Contains([]string{doneAction, refusedAction, CheckPassed, CheckFailed, CheckUser}, keys[0]) {
		a.State = keys[0]
	}

	return a, nil
}

func commentOf(th *bus.Thread) (Comment, error) {
	c := Comment{ID: th.ID, Item: th.Item, At: th.At, Author: th.Sender, Body: th.Body, ReplyTo: th.ReplyTo,
		Blocks: &th.Blocks}

	var carried commentPayload
	if err := json.Unmarshal([]byte(th.Payload), &carried); err != nil {
		return c, fmt.Errorf("comment %d: %w", c.ID, err)
	}

	c.Kind, c.Refs, c.FromPhone = carried.Kind, carried.Refs, carried.FromPhone

	return c, nil
}

// Comments is the item's conversation, oldest first.
func (s *Store) Comments(ctx context.Context, id int64) ([]Comment, error) {
	return comments(ctx, s.db, id)
}

func comments(ctx context.Context, q store.Querier, id int64) ([]Comment, error) {
	rows, err := bus.Comments(ctx, q, id)
	if err != nil {
		return nil, fmt.Errorf("comments of #%d: %w", id, err)
	}

	var out []Comment

	for i := range rows {
		c, serr := commentOfRow(&rows[i])
		if serr != nil {
			return nil, fmt.Errorf("comments of #%d: %w", id, serr)
		}

		out = append(out, c)
	}

	return out, nil
}

// SettledUnanswered is the merged issues holding a user comment no later comment replies to, oldest first.
func (s *Store) SettledUnanswered(ctx context.Context) ([]int64, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT i.id FROM item i
		WHERE i.kind = 'issue' AND i.state = ? AND `+bus.UnansweredComment("i.id")+`
		ORDER BY i.id`, StateMerged, AuthorUser)
	if err != nil {
		return nil, fmt.Errorf("settled comments: %w", err)
	}

	return scanIDs(rows, "settled comments")
}

// OpenUnanswered is the open items with an unanswered user comment, but reviews past their review step (the reviewer answers).
func (s *Store) OpenUnanswered(ctx context.Context) ([]int64, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT i.id FROM item i
		WHERE i.kind IN (?, ?, ?) AND i.state IN (?, ?, ?, ?, ?) AND `+bus.UnansweredComment("i.id")+`
		AND NOT (i.kind = ? AND EXISTS (SELECT 1 FROM item_step s WHERE s.item = i.id AND s.step = ?))
		ORDER BY i.id`, KindIssue, KindPart, KindReview, StateNew, StateGroomed, StateWaiting, StateWorking, StateAsking, AuthorUser,
		KindReview, StepReview)
	if err != nil {
		return nil, fmt.Errorf("open comments: %w", err)
	}

	return scanIDs(rows, "open comments")
}

// IdleUnanswered is the new or waiting parts and reviews holding a user comment no later comment replies to, oldest first.
func (s *Store) IdleUnanswered(ctx context.Context) ([]int64, error) {
	//nolint:gosec // UnansweredComment joins only a column name
	rows, err := s.db.QueryContext(ctx, `SELECT i.id FROM item i
		WHERE i.kind IN (?, ?) AND i.state IN (?, ?) AND `+bus.UnansweredComment("i.id")+`
		ORDER BY i.id`, KindPart, KindReview, StateNew, StateWaiting, AuthorUser)
	if err != nil {
		return nil, fmt.Errorf("idle comments: %w", err)
	}

	return scanIDs(rows, "idle comments")
}

func scanIDs(rows *sql.Rows, what string) ([]int64, error) {
	defer func() { _ = rows.Close() }()

	var out []int64

	for rows.Next() {
		var id int64

		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}

		out = append(out, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}

	return out, nil
}

// commentSettle is how long a comment waits before it is filed, as its files land after its row.
const commentSettle = 10 * time.Second

// FollowUp is the issue Child filed from user comment Comment on the landed, done or wontfix issue Parent.
type FollowUp struct{ Parent, Comment, Child int64 }

// FileFollowUps files a child issue of each settled unanswered user comment on a landed, done or wontfix issue, one transaction each.
func (s *Store) FileFollowUps(ctx context.Context) ([]FollowUp, error) {
	rows, err := bus.UnansweredComments(ctx, s.db, []string{string(StateLanded), string(StateDone), string(StateWontfix)},
		AuthorUser, s.now().Add(-commentSettle).Unix())
	if err != nil {
		return nil, fmt.Errorf("follow-ups: %w", err)
	}

	var out []FollowUp

	for i := range rows {
		f := FollowUp{Comment: rows[i].ID, Parent: rows[i].Item}

		err = s.change(ctx, func(t *txn) error {
			var ferr error

			f.Child, ferr = t.followUp(ctx, &rows[i])

			return ferr
		})
		if err != nil {
			return out, err
		}

		if f.Child != 0 {
			out = append(out, f)
		}
	}

	return out, nil
}

func (t *txn) followUp(ctx context.Context, c *bus.PendingComment) (int64, error) {
	replied, err := bus.Replied(ctx, t.Tx, c.ID)
	if err != nil {
		return 0, fmt.Errorf("follow-up of comment %d: %w", c.ID, err)
	}

	if replied {
		return 0, nil
	}

	title, _, _ := strings.Cut(c.Body, "\n")

	child, err := t.file(ctx, &NewItem{Category: Category(c.Category), Origin: OriginUser, Parent: c.Item, Title: title,
		Body: fmt.Sprintf("%s\n\nFiled from comment %d on #%d", c.Body, c.ID, c.Item), FromPhone: c.FromPhone})
	if err != nil {
		return 0, err
	}

	_, err = t.addComment(ctx, c.Item, RolePatrol, fmt.Sprintf("Filed #%d from this comment.", child), c.ID)

	return child, err
}

// Unanswered is the user's comments no later comment replies to.
func Unanswered(cs []Comment) []Comment {
	replied := map[int64]bool{}

	for i := range cs {
		if cs[i].ReplyTo != 0 {
			replied[cs[i].ReplyTo] = true
		}
	}

	return slices.DeleteFunc(slices.Clone(cs), func(c Comment) bool { return c.Author != AuthorUser || replied[c.ID] })
}

// AddArtifact records a file of an item.
func (s *Store) AddArtifact(ctx context.Context, a *Artifact) (int64, error) {
	if !slices.Contains(artKinds(), a.Kind) {
		return 0, invalid("artifact kind %q", a.Kind)
	}

	if strings.TrimSpace(a.Path) == "" {
		return 0, invalid("artifact has no path")
	}

	var id int64

	err := s.change(ctx, func(t *txn) error {
		var err error

		id, err = t.addArtifact(ctx, a)

		return err
	})

	return id, err
}

func (t *txn) addArtifact(ctx context.Context, a *Artifact) (int64, error) {
	if err := t.touch(ctx, a.Item); err != nil {
		return 0, err
	}

	res, err := t.ExecContext(ctx, `INSERT INTO item_artifact (item, step, comment, ask, kind, path, label, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, a.Item, nullID(a.Step), nullID(a.Comment), nullID(a.Ask), a.Kind, a.Path, a.Label, t.at)
	if err != nil {
		return 0, fmt.Errorf("artifact: %w", err)
	}

	id, _ := res.LastInsertId()

	return id, t.log(ctx, EventArtifact, RolePatrol, a.Item, a.Step, map[string]any{"artifact": id, keyKind: a.Kind})
}

// Artifacts is the item's files, oldest first.
func (s *Store) Artifacts(ctx context.Context, id int64) ([]Artifact, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, item, coalesce(step, 0), coalesce(comment, 0), coalesce(ask, 0), kind, path, label, at
		FROM item_artifact WHERE item = ? ORDER BY id`, id)
	if err != nil {
		return nil, fmt.Errorf("artifacts of #%d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	var out []Artifact

	for rows.Next() {
		var a Artifact

		err = rows.Scan(&a.ID, &a.Item, &a.Step, &a.Comment, &a.Ask, &a.Kind, &a.Path, &a.Label, &a.At)
		if err != nil {
			return nil, fmt.Errorf("artifacts of #%d: %w", id, err)
		}

		out = append(out, a)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("artifacts of #%d: %w", id, err)
	}

	return out, nil
}
