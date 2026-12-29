package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
)

const (
	// KindPlannerAsked is the journal kind of a planner question.
	KindPlannerAsked = "planner.asked"
	// KindAskAnswered is the journal kind of the user's answer to a planner question; its text is the option's label or the
	// user's own words.
	KindAskAnswered = "ask.answered"

	actorChat = "chat"

	askMaxBytes   = 8000
	askMaxOptions = 6
	askLineMax    = 120
)

// The answer errors are the tracker's, so the page maps them like an ask's.
var (
	ErrAskInput  = errors.New("bad question")
	ErrAskOpen   = errors.New("the task has a question open")
	ErrNoAsk     = tracker.ErrNoAsk
	ErrAskClosed = tracker.ErrState
	ErrAskAnswer = tracker.ErrInvalid
)

// Ask is a question the planner puts to the user, with the options the page shows as buttons.
type Ask struct {
	ID         int64            `json:"id"`
	Task       string           `json:"task"`
	At         int64            `json:"at"`
	Question   string           `json:"question"`
	Options    []tracker.Option `json:"options"`
	Answered   int64            `json:"answered,omitempty"`
	AnswerKey  string           `json:"answer_key,omitempty"`
	AnswerText string           `json:"answer_text,omitempty"`
}

// WaitEnd says why a Wait returned.
type WaitEnd string

const (
	WaitMessages WaitEnd = "messages"
	WaitWind     WaitEnd = "wind"
	WaitNoAsk    WaitEnd = "no-ask"
	WaitTimeout  WaitEnd = "timeout"
)

func checkAskInput(question string, options []tracker.Option) error {
	if strings.TrimSpace(question) == "" || len(question) > askMaxBytes || !utf8.ValidString(question) {
		return fmt.Errorf("%w: a question of 1 to %d bytes", ErrAskInput, askMaxBytes)
	}

	if err := contract.CheckQuestion(question); err != nil {
		return fmt.Errorf("%w: %w", ErrAskInput, err)
	}

	if len(options) > askMaxOptions {
		return fmt.Errorf("%w: at most %d options", ErrAskInput, askMaxOptions)
	}

	keys, labels := map[string]bool{}, map[string]bool{}

	for _, o := range options {
		if o.Key == "" || strings.TrimSpace(o.Label) == "" || keys[o.Key] || labels[o.Label] {
			return fmt.Errorf("%w: option %q needs a unique key and label", ErrAskInput, o.Key)
		}

		keys[o.Key], labels[o.Label] = true, true
	}

	return nil
}

// Ask stores the planner's question with its options, closing the task's open one, and returns its id.
func (t *Tasks) Ask(ctx context.Context, key, question string, options []tracker.Option) (int64, error) {
	if err := t.askable(ctx, key, question, options); err != nil {
		return 0, err
	}

	return t.storeAsk(ctx, key, question, options, actorPlanner)
}

// AskFromChat stores the research chat's question while the chat is still open, as the chat's own; a task with a
// question open refuses it.
func (t *Tasks) AskFromChat(ctx context.Context, key, question string) (int64, error) {
	if err := checkAskInput(question, nil); err != nil {
		return 0, err
	}

	if !t.Known(ctx, key) {
		return 0, fmt.Errorf("%w %s", ErrNoTask, key)
	}

	open, err := t.openAsk(ctx, key)
	if err != nil {
		return 0, err
	}

	if open {
		return 0, fmt.Errorf("%w: %s", ErrAskOpen, key)
	}

	return t.storeAsk(ctx, key, question, nil, actorChat)
}

// HasOpenAsk tells whether a question of the task waits for the user.
func (t *Tasks) HasOpenAsk(ctx context.Context, key string) (bool, error) { return t.openAsk(ctx, key) }

// storeAsk writes the question as asked by actor, closing the task's open one.
func (t *Tasks) storeAsk(ctx context.Context, key, question string, options []tracker.Option, actor string) (int64, error) {
	q := &bus.QuestionBlock{Text: question, Options: options, Free: true}

	at := t.now().Unix()

	var id int64

	err := store.Tx(ctx, t.db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := bus.CloseQuestions(ctx, tx, bus.Topic{Task: key}, closedWhy, key, at)
		if err != nil {
			return err
		}

		id, err = bus.Insert(ctx, tx, &bus.Row{At: at, Channel: bus.ChannelNote, Recipient: actorUser, Sender: key,
			Blocks: bus.Blocks{Question: q}, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, Kind: bus.KindQuestion,
			Task: key})

		return err
	})
	if err != nil {
		return 0, fmt.Errorf("ask %s: %w", key, err)
	}

	_, err = journal.Record(ctx, t.db, &journal.Event{At: at, Kind: KindPlannerAsked, Actor: actor, Task: key,
		Text: askLine(question), Payload: json.RawMessage(fmt.Sprintf(`{"ask":%d}`, id))})
	if err != nil {
		return id, fmt.Errorf("log %s: %w", key, err)
	}

	return id, nil
}

// askable checks the question, the task and that its research chat is closed.
func (t *Tasks) askable(ctx context.Context, key, question string, options []tracker.Option) error {
	if err := checkAskInput(question, options); err != nil {
		return err
	}

	if !t.Known(ctx, key) {
		return fmt.Errorf("%w %s", ErrNoTask, key)
	}

	return t.ChatLock(ctx, key)
}

// askLine is the first line of s, cut to askLineMax bytes.
func askLine(s string) string {
	line := textcut.FirstLine(s)
	if len(line) > askLineMax {
		return textcut.Bytes(line, askLineMax) + "…"
	}

	return line
}

// Answer stores the user's answer, an option key of the question or free text, with its uploads, closes the question,
// sends the answer to the planner and logs it.
func (t *Tasks) Answer(ctx context.Context, key string, id int64, option, text string, ups ...bus.Upload) error {
	if err := t.ChatLock(ctx, key); err != nil {
		return err
	}

	a, err := t.ask(ctx, id)
	if err != nil {
		return err
	}

	text = strings.TrimSpace(text)

	said, err := a.said(key, option, text)
	if err != nil {
		return err
	}

	at := t.now().Unix()

	moved, err := bus.AnswerTaskQuestion(ctx, t.db, id, at)
	if err != nil {
		return fmt.Errorf("answer %d: %w", id, err)
	}

	if !moved {
		return fmt.Errorf("%w: question %d is answered", ErrAskClosed, id)
	}

	reply, _, err := t.sessions.Reply(ctx, &bus.ReplyRow{At: at, From: actorUser, To: key, Task: key, Key: option, ReplyTo: id,
		Body: answerPrefix(a.Question) + said}, ups...)
	if err != nil {
		return err
	}

	actor, name := journal.By(actorUser)

	_, err = journal.Record(ctx, t.db, &journal.Event{At: t.now().Unix(), Kind: KindAskAnswered, Actor: actor, Task: key,
		Text: said, Session: name, Payload: journal.JSON(messagePayload{Message: reply})})
	if err != nil {
		return fmt.Errorf("log %s: %w", key, err)
	}

	return nil
}

// closedWhy is the reason a question closed unanswered carries.
const closedWhy = "closed"

// CloseAsks closes the task's open question unanswered.
func (t *Tasks) CloseAsks(ctx context.Context, key string) error {
	n, err := bus.CloseQuestions(ctx, t.db, bus.Topic{Task: key}, closedWhy, key, t.now().Unix())
	if err != nil {
		return fmt.Errorf("close asks %s: %w", key, err)
	}

	if n == 0 {
		return nil
	}

	return t.Log(ctx, key, KindSession, "planner question closed unanswered")
}

// said is the answer as the planner reads it: the option's label, then the text; it refuses an answer the question cannot take.
func (a *Ask) said(key, option, text string) (string, error) {
	switch {
	case a.Task != key:
		return "", fmt.Errorf("%w %d", ErrNoAsk, a.ID)
	case a.Answered != 0:
		return "", fmt.Errorf("%w: question %d is answered", ErrAskClosed, a.ID)
	case option == "" && text == "":
		return "", fmt.Errorf("%w: pick an option or write a text", ErrAskAnswer)
	case option == "":
		return text, nil
	}

	i := slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Key == option })
	if i < 0 {
		return "", fmt.Errorf("%w: question %d has no option %q", ErrAskAnswer, a.ID, option)
	}

	return strings.TrimSpace(a.Options[i].Label + "\n" + text), nil
}

func askOf(x *bus.Question) (Ask, error) {
	a := Ask{ID: x.ID, Task: x.Task, At: x.At, Question: x.Body, Answered: x.Answered, AnswerKey: x.AnswerKey, AnswerText: x.ReplyBody}

	if err := json.Unmarshal([]byte(x.Options), &a.Options); err != nil {
		return Ask{}, fmt.Errorf("options: %w", err)
	}

	a.AnswerText = a.userText()

	return a, nil
}

func answerPrefix(question string) string {
	return fmt.Sprintf("Answer to the planner's question %q: ", askLine(question))
}

// userText is the user's own words in the reply body, without the question, the option's label and the files line.
func (a *Ask) userText() string {
	body, _, _ := strings.Cut(a.AnswerText, bus.FilesMark)

	rest, ok := strings.CutPrefix(body, answerPrefix(a.Question))
	if !ok {
		return body
	}

	if i := slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Key == a.AnswerKey }); i >= 0 {
		rest = strings.TrimPrefix(rest, a.Options[i].Label)
	}

	return strings.TrimSpace(rest)
}

func (t *Tasks) ask(ctx context.Context, id int64) (Ask, error) {
	x, err := bus.TaskQuestion(ctx, t.db, id)
	if errors.Is(err, store.ErrNotFound) {
		return Ask{}, fmt.Errorf("%w %d", ErrNoAsk, id)
	}

	if err != nil {
		return Ask{}, fmt.Errorf("question %d: %w", id, err)
	}

	return askOf(&x)
}

// Asks is the task's questions, oldest first.
func (t *Tasks) Asks(ctx context.Context, key string) ([]Ask, error) {
	rows, err := bus.TaskQuestions(ctx, t.db, key)
	if err != nil {
		return nil, fmt.Errorf("questions: %w", err)
	}

	var out []Ask

	for i := range rows {
		a, aerr := askOf(&rows[i])
		if aerr != nil {
			return nil, fmt.Errorf("questions: %w", aerr)
		}

		out = append(out, a)
	}

	return out, nil
}

func (t *Tasks) openAsk(ctx context.Context, key string) (bool, error) {
	open, err := bus.HasOpenQuestion(ctx, t.db, bus.Topic{Task: key})
	if err != nil {
		return false, fmt.Errorf("open ask %s: %w", key, err)
	}

	return open, nil
}

// wall is the time with no monotonic reading, which stands still while the machine sleeps.
func (t *Tasks) wall() time.Time {
	if t.wallNow != nil {
		return t.wallNow()
	}

	return time.Now().Round(0)
}

// Wait polls every poll, for up to wait on the wall clock, for the user's pending messages to the task's planner and claims
// them. It returns early when the planner is winding or when no question is open.
func (t *Tasks) Wait(ctx context.Context, key string, wait, poll time.Duration) ([]session.Event, WaitEnd, error) {
	deadline := t.wall().Add(wait)

	tick := time.NewTicker(poll)
	defer tick.Stop()

	for {
		events, end, err := t.waitOnce(ctx, key)
		if err != nil || end != "" {
			return events, end, err
		}

		select {
		case <-ctx.Done():
			return nil, "", fmt.Errorf("wait %s: %w", key, ctx.Err())
		case <-tick.C:
		}

		if !t.wall().Before(deadline) {
			return nil, WaitTimeout, nil
		}
	}
}

// takeUser claims the user's pending messages to the task's planner.
func (t *Tasks) takeUser(ctx context.Context, key string) ([]session.Event, error) {
	pending, err := t.sessions.Pending(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("wait %s: %w", key, err)
	}

	var got []session.Event

	for _, e := range pending {
		if e.Sender != actorUser {
			continue
		}

		if err = t.sessions.Delivered(ctx, e.ID); err != nil {
			return nil, fmt.Errorf("wait %s: %w", key, err)
		}

		got = append(got, e)
	}

	return got, nil
}

func (t *Tasks) waitOnce(ctx context.Context, key string) ([]session.Event, WaitEnd, error) {
	got, err := t.takeUser(ctx, key)
	if err != nil || len(got) > 0 {
		return got, WaitMessages, err
	}

	s, err := t.sessions.Get(ctx, key)
	if err != nil {
		return nil, "", fmt.Errorf("wait %s: %w", key, err)
	}

	if s != nil && s.Wind != "" {
		return nil, WaitWind, nil
	}

	open, err := t.openAsk(ctx, key)
	if err != nil {
		return nil, "", err
	}

	if !open {
		return nil, WaitNoAsk, nil
	}

	return nil, "", nil
}
