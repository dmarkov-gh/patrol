package area

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/leader"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	AskOpen     = "open"
	AskDone     = "done"
	AskRefused  = "refused"
	AskAnswered = "answered"

	VerdictDone    = "done"
	VerdictRefused = "refused"
	VerdictReply   = "reply"
	VerdictOption  = "option" // the verdict on a decision ask, `option KEY`

	factPage = "page" // the fact of an ask's blocks that holds the URL of the page it is about

	minOptions, maxOptions = 2, 4
)

var optionKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ErrDuplicateAsk is an ask the agent, or the issue, already has open.
var ErrDuplicateAsk = fmt.Errorf("%w: the agent has this ask open", ErrAreas)

// StoredAsk is an ask to the user, open until they answer it: an agent's, or an issue's bound to a step of its flow.
type StoredAsk struct {
	ID         int64  `json:"id"`
	Agent      string `json:"agent"`
	Run        int64  `json:"run"`
	Item       int64  `json:"item,omitempty"`
	Bind       string `json:"bind,omitempty"`
	At         int64  `json:"at"`
	Text       string `json:"text"`
	Command    string `json:"command"`
	Dir        string `json:"dir"`
	Tried      string `json:"tried,omitempty"` // what the agent ran before it asked
	State      string `json:"state"`
	Answer     string `json:"answer"`
	AnsweredAt int64  `json:"answered_at"`
	URL        string `json:"url,omitempty"`   // the page the ask is about, kept up until the answer
	Shots      int    `json:"shots,omitempty"` // its file refs: shots of the page
	// Options are a decision ask's answers and Pick the key of the one the agent recommends.
	Options []AskOption `json:"options,omitempty"`
	Pick    string      `json:"pick,omitempty"`
	Held    bool        `json:"held,omitempty"` // not shown to the user until the flow holds on its bind
}

// askPayload is what an ask's action carries in its payload.
type askPayload struct {
	Bind   string  `json:"bind"`
	Tried  string  `json:"tried,omitempty"`
	Waits  []int64 `json:"waits,omitempty"`
	Landed int64   `json:"landed,omitempty"`
}

// AddAsk keeps a run's ask for the user; one the agent has open already is refused, and so is a second open decision
// ask or one the user answered. An ask with a command in its text is filed as is, the refusal set on a.TextRefused.
func (r *Runs) AddAsk(ctx context.Context, agent string, run int64, a *Ask) (int64, error) {
	if err := needsDir(ctx, r.DB, agent, 0, a.Command, a.Dir); err != nil {
		return 0, err
	}

	refused := contract.CheckAskText(strings.TrimSpace(a.Text))

	at, hold := r.Now().Unix(), askHold{work: r.Work}

	var id int64

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		if a.Replaces > 0 {
			if err := closeReplaced(ctx, tx, at, agent, a.Replaces); err != nil {
				return err
			}
		}

		var aerr error

		id, aerr = addBoundAsk(ctx, tx, at, agent, run, 0, "", "", r.CheckCommand, a, hold)

		return aerr
	})
	if err != nil {
		return 0, err
	}

	a.TextRefused = refused

	return id, nil
}

// checkDecision refuses a decision ask, one with options, whose options, pick or other fields do not fit, and a pick or
// landed without options.
func checkDecision(a *Ask, item int64) error {
	bad := ""

	switch n := len(a.Options); {
	case n == 0 && (a.Pick != "" || a.Landed != 0):
		bad = "`pick` and `landed` go with `options`"
	case n == 0:
		return nil
	case n < minOptions || n > maxOptions:
		bad = fmt.Sprintf("a decision ask has %d to %d options, not %d", minOptions, maxOptions, n)
	case item != 0:
		bad = "an item's ask takes no options"
	case strings.TrimSpace(a.Command) != "":
		bad = "a decision ask has no command: ask for the run in another ask"
	case a.Landed != 0 && strings.TrimSpace(a.URL) == "":
		bad = "a decision about a landed change carries the `url` of its page"
	}

	if bad != "" {
		return fmt.Errorf("%w: %s", ErrAreas, bad)
	}

	seen := map[string]bool{}

	for _, o := range a.Options {
		switch {
		case !optionKey.MatchString(o.Key) || slices.Contains([]string{VerdictDone, VerdictRefused, VerdictReply}, o.Key):
			return fmt.Errorf("%w: option key %q is lower-case letters, digits, - and _, and not done, refused or reply", ErrAreas, o.Key)
		case seen[o.Key]:
			return fmt.Errorf("%w: two options have the key %q", ErrAreas, o.Key)
		case strings.TrimSpace(o.Label) == "":
			return fmt.Errorf("%w: option %q has no label", ErrAreas, o.Key)
		}

		seen[o.Key] = true
	}

	if !seen[a.Pick] {
		return fmt.Errorf("%w: `pick` %q is not the key of an option: name the one you recommend", ErrAreas, a.Pick)
	}

	return nil
}

// admitDecision refuses a decision ask while the agent has one open and one whose text the user answered; it returns
// the ask's not_before.
func admitDecision(ctx context.Context, q store.Querier, agent, text string, a *Ask) (int64, error) {
	open, err := bus.OpenDecision(ctx, q, agent)
	if err != nil {
		return 0, err
	}

	if open != 0 {
		return 0, fmt.Errorf("%w: your decision ask %d is still open: wait for its answer, or set `replaces` to %d", ErrAreas,
			open, open)
	}

	answered, err := bus.DecisionAnswered(ctx, q, agent, text)
	if err != nil {
		return 0, err
	}

	if answered {
		return 0, fmt.Errorf("%w: the user has answered this decision ask, it is not filed again: %s", ErrAreas, text)
	}

	if a.Landed == 0 {
		return 0, nil
	}

	return landedFrom(ctx, q, a.Landed)
}

// landedFrom is the not_before of an ask about the landed change of issue id: bus.Unbound until the running build holds it.
func landedFrom(ctx context.Context, q store.Querier, id int64) (int64, error) {
	var (
		state  string
		awaits bool
	)

	err := q.QueryRowContext(ctx, `SELECT state, awaits_build FROM item WHERE id = ? AND kind = ?`, id, tracker.KindIssue).
		Scan(&state, &awaits)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("issue #%d: %w", id, err)
	}

	if state != string(tracker.StateLanded) && state != string(tracker.StateDone) {
		return 0, fmt.Errorf("%w: `landed` names issue #%d, which has not landed", ErrAreas, id)
	}

	if awaits {
		return bus.Unbound, nil
	}

	return 0, nil
}

// ReleaseLanded shows the user the held decision asks whose landed change the running build holds; it returns how many.
func (r *Runs) ReleaseLanded(ctx context.Context) (int64, error) {
	return bus.ReleaseLanded(ctx, r.DB, r.Now().Unix())
}

// closeReplaced closes the agent's own open ask id, a held one too, with no answer and no message.
func closeReplaced(ctx context.Context, tx *sql.Tx, at int64, agent string, id int64) error {
	old, err := readOpenAsk(ctx, tx, id, true)
	if err != nil {
		return err
	}

	if old.Item != 0 || old.Agent != agent {
		return fmt.Errorf("%w: ask %d is not an open ask of %s", ErrAreas, id, agent)
	}

	if moved, aerr := bus.AnswerAction(ctx, tx, id, at); aerr != nil || !moved {
		return errors.Join(aerr, fmt.Errorf("%w: no open ask %d", ErrAreas, id))
	}

	return nil
}

// AddItemAsk keeps an ask the issue's flow waits for at a.Bind, filed as the steward; a bind the flow lacks, or an ask
// the issue has open already, is refused, and so is a shell command in the text of one not Approval. One bound before a
// step is held from the user until ArmBound, an Approval not.
func (r *Runs) AddItemAsk(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error) {
	if err := needsDir(ctx, r.DB, tracker.RoleSteward, item, a.Command, a.Dir); err != nil {
		return 0, err
	}

	hold := askHold{work: r.Work, rule: contract.CheckAskText}

	switch {
	case a.Approval:
		hold.rule = nil
	case strings.HasPrefix(a.Bind, tracker.BindBefore):
		hold.notBefore = bus.Unbound
	}

	return addItemAsk(ctx, r.DB, r.Now().Unix(), item, run, a, "", r.CheckCommand, hold)
}

// AddChatAsk keeps a chat's question for the user: the agent's own for item 0, else one on the item with no bind.
func (r *Runs) AddChatAsk(ctx context.Context, agent string, run, item int64, a *Ask) (int64, error) {
	if err := needsDir(ctx, r.DB, agent, item, a.Command, a.Dir); err != nil {
		return 0, err
	}

	return addBoundAsk(ctx, r.DB, r.Now().Unix(), agent, run, item, "", "", r.CheckCommand, a,
		askHold{rule: contract.CheckQuestion})
}

// needsDir refuses a command with no dir on a part, whose command runs in the part's worktree, and from the foreman
// on anything but an issue, whose command runs from patrol's root.
func needsDir(ctx context.Context, q store.Querier, agent string, item int64, command, dir string) error {
	if strings.TrimSpace(command) == "" || strings.TrimSpace(dir) != "" || agent != leader.Foreman && item <= 0 {
		return nil
	}

	var kind, task, repo string

	if item > 0 {
		err := q.QueryRowContext(ctx, `SELECT kind, COALESCE(task, ''), COALESCE(repo, '') FROM item WHERE id = ?`, item).
			Scan(&kind, &task, &repo)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("item #%d: %w", item, err)
		}
	}

	if tracker.Kind(kind) == tracker.KindIssue || agent != leader.Foreman && tracker.Kind(kind) != tracker.KindPart {
		return nil
	}

	where := "the part's worktree"
	if task != "" && repo != "" {
		where = fmt.Sprintf("the worktree of task %s's part on %s", task, repo)
	}

	return fmt.Errorf("%w: the command %q has no `dir`; set `dir` to %s, the absolute path it runs in", ErrAreas,
		strings.TrimSpace(command), where)
}

// addItemAsk is AddItemAsk on q, with what the agent tried.
func addItemAsk(ctx context.Context, q store.Querier, at, item, run int64, a *tracker.StepAsk, tried string,
	check CommandCheck, hold askHold,
) (int64, error) {
	if item <= 0 {
		return 0, fmt.Errorf("%w: an issue ask needs an issue", ErrAreas)
	}

	if err := checkBind(a); err != nil {
		return 0, err
	}

	return addBoundAsk(ctx, q, at, tracker.RoleSteward, run, item, a.Bind, tried, check,
		&Ask{Text: a.Text, Command: a.Command, Dir: a.Dir, Look: a.Look, URL: a.URL, Shots: a.Shots, Files: a.Files},
		hold)
}

// askHold keeps an ask until notBefore, names the subscription that caused it, the work dir for its shots and the rule
// its text passes first; a nil rule checks nothing.
type askHold struct {
	notBefore, causeSubscription int64
	work                         string
	rule                         func(text string) error
}

// checkLook refuses a look ask with no shots and no URL, and a URL that is no http(s) page.
func checkLook(look bool, url string, shots []string) error {
	if url = strings.TrimSpace(url); url != "" {
		if u, err := neturl.Parse(url); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("%w: url %q is no http(s) page", ErrAreas, url)
		}
	}

	if look && url == "" && len(shots) == 0 {
		return fmt.Errorf("%w: an ask about how the page looks carries its shots or the url of a page you keep up until the "+
			"answer; else check it yourself, or ask the designer with `patrol ask designer`", ErrAreas)
	}

	return nil
}

// bindFits says the ask's bind is a value of Binds, or for an approval's one of ApprovalBinds.
func bindFits(a *tracker.StepAsk) bool {
	return tracker.ValidBind(a.Bind) || a.Approval && slices.Contains(tracker.ApprovalBinds(), a.Bind)
}

// checkBind refuses an ask's bind that is no after:* or before: a step of the flow.
func checkBind(a *tracker.StepAsk) error {
	if !bindFits(a) {
		return fmt.Errorf("%w: bind %q is after:land, after:reload or before: a step of the flow", ErrAreas, a.Bind)
	}

	return checkOn(a)
}

// questionOf is a decision ask's text and options as the question block that stands for its text.
func questionOf(text string, a *Ask) *bus.QuestionBlock {
	q := &bus.QuestionBlock{Text: text, Pick: a.Pick, Free: true}
	for _, o := range a.Options {
		q.Options = append(q.Options, bus.Option{Key: o.Key, Label: strings.TrimSpace(o.Label)})
	}

	return q
}

// askBlocks are the ask's text or question, command and page URL, once its look and command have passed.
func askBlocks(text, command, dir, bind string, check CommandCheck, a *Ask) (bus.Blocks, error) {
	shots := make([]string, len(a.Files))
	for i := range a.Files {
		shots[i] = a.Files[i].Name
	}

	if err := checkLook(a.Look, a.URL, shots); err != nil {
		return bus.Blocks{}, err
	}

	blocks, err := commandBlocks(text, command, dir, bind, check)
	if err != nil {
		return bus.Blocks{}, err
	}

	if len(a.Options) > 0 {
		blocks.Text, blocks.Question = nil, questionOf(text, a)
	}

	if page := strings.TrimSpace(a.URL); page != "" {
		blocks.Facts = bus.Facts{factPage: page}
	}

	return blocks, nil
}

// addBoundAsk writes the ask on q, so it joins the caller's transaction. A duplicate is the same command, or the same
// text when there is no command, among the item's open asks, else among the agent's.
func addBoundAsk(ctx context.Context, q store.Querier, at int64, agent string, run, item int64, bind, tried string,
	check CommandCheck, a *Ask, hold askHold,
) (int64, error) {
	text, command, dir := strings.TrimSpace(a.Text), strings.TrimSpace(a.Command), strings.TrimSpace(a.Dir)
	if text == "" {
		return 0, fmt.Errorf("%w: an ask needs text", ErrAreas)
	}

	if hold.rule != nil {
		if err := hold.rule(text); err != nil {
			return 0, fmt.Errorf("%w: %w", ErrAreas, err)
		}
	}

	if err := checkDecision(a, item); err != nil {
		return 0, err
	}

	blocks, err := askBlocks(text, command, dir, bind, check, a)
	if err != nil {
		return 0, err
	}

	if len(a.Options) > 0 {
		if hold.notBefore, err = admitDecision(ctx, q, agent, text, a); err != nil {
			return 0, err
		}
	}

	dup, err := bus.OpenActionDup(ctx, q, item, agent, command, text)
	if err != nil {
		return 0, fmt.Errorf("ask of %s: %w", agent, err)
	}

	if dup {
		return 0, fmt.Errorf("%w: %s", ErrDuplicateAsk, text)
	}

	payload, err := json.Marshal(askPayload{Bind: bind, Tried: strings.TrimSpace(tried), Waits: a.Waits, Landed: a.Landed})
	if err != nil {
		return 0, fmt.Errorf("ask of %s: %w", agent, err)
	}

	id, err := bus.Insert(ctx, q, &bus.Row{At: at, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser,
		Sender: agent, Blocks: blocks, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered,
		Kind: bus.KindAction, Item: item, AboutRun: run, Payload: string(payload), NotBefore: hold.notBefore,
		CauseSubscription: hold.causeSubscription})
	if err != nil {
		return 0, fmt.Errorf("ask of %s: %w", agent, err)
	}

	if hold.work != "" {
		if _, err = bus.Attach(ctx, q, hold.work, id, a.Files); err != nil {
			return 0, fmt.Errorf("ask of %s: %w", agent, err)
		}
	}

	return id, nil
}

// OpenAsks are the asks the user has not answered, oldest first, for `patrol area asks`.
func (r *Runs) OpenAsks(ctx context.Context) ([]StoredAsk, error) {
	return r.asks(ctx, bus.ActionFilter{Open: true})
}

// OpenAsksOf are the agent's own open asks, an issue's left out, oldest first.
func (r *Runs) OpenAsksOf(ctx context.Context, agent string) ([]StoredAsk, error) {
	return r.asks(ctx, bus.ActionFilter{Open: true, Agent: agent})
}

// OpenAsksOfItem are the issue's open asks, oldest first.
func (r *Runs) OpenAsksOfItem(ctx context.Context, item int64) ([]StoredAsk, error) {
	return r.asks(ctx, bus.ActionFilter{Open: true, Item: item})
}

// StepAsksOfItem are the issue's filed step asks and checks, open and settled, oldest first.
func (r *Runs) StepAsksOfItem(ctx context.Context, item int64) ([]tracker.FiledAsk, error) {
	rows, err := bus.ItemStepActions(ctx, r.DB, item)
	if err != nil {
		return nil, fmt.Errorf("step asks of #%d: %w", item, err)
	}

	out := make([]tracker.FiledAsk, len(rows))
	for i := range rows {
		a := &rows[i]
		out[i] = tracker.FiledAsk{ID: a.ID, Recipient: a.Recipient, Bind: a.Bind, Text: a.Body, State: a.State, Answer: a.Answer}
	}

	return out, nil
}

// AskByID is the ask, open or answered.
func (r *Runs) AskByID(ctx context.Context, id int64) (StoredAsk, error) {
	list, err := r.asks(ctx, bus.ActionFilter{ID: id})
	if err != nil {
		return StoredAsk{}, err
	}

	if len(list) == 0 {
		return StoredAsk{}, fmt.Errorf("%w: no ask %d", ErrAreas, id)
	}

	return list[0], nil
}

func (r *Runs) asks(ctx context.Context, f bus.ActionFilter) ([]StoredAsk, error) {
	rows, err := bus.Actions(ctx, r.DB, f)
	if err != nil {
		return nil, fmt.Errorf("asks: %w", err)
	}

	var out []StoredAsk

	for i := range rows {
		a := &rows[i]

		s := StoredAsk{ID: a.ID, Agent: a.Sender, Run: a.Run, Item: a.Item, Bind: a.Bind, At: a.At, Text: a.Body,
			Command: a.Command, Dir: a.Dir, Tried: a.Tried, State: a.State, Answer: a.Answer, AnsweredAt: a.AnsweredAt,
			URL: a.URL, Shots: a.Shots, Held: a.Held}
		s.setOptions(a.Question)

		out = append(out, s)
	}

	return out, nil
}

// setOptions sets the options and the pick of a decision ask's question; a nil one has none.
func (a *StoredAsk) setOptions(q *bus.QuestionBlock) {
	if q == nil {
		return
	}

	a.Pick = q.Pick
	for i := range q.Options {
		a.Options = append(a.Options, AskOption{Key: q.Options[i].Key, Label: q.Options[i].Label})
	}
}

// answer is the user's answer to an ask: the state it closes in, the key of the reply and its text.
type answer struct{ state, key, text string }

// readAnswer is the verdict `done`, `refused`, `reply` with text or `option KEY` as an answer.
func readAnswer(verdict, text string) (answer, error) {
	word, key, _ := strings.Cut(verdict, " ")
	text = strings.TrimSpace(text)

	switch {
	case word == VerdictOption && key != "":
		return answer{AskAnswered, key, text}, nil
	case word == VerdictOption:
		return answer{}, fmt.Errorf("%w: option needs the key of an option", ErrAreas)
	case verdict == VerdictDone:
		return answer{AskDone, VerdictDone, text}, nil
	case verdict == VerdictRefused:
		return answer{AskRefused, VerdictRefused, text}, nil
	case verdict == VerdictReply && text == "":
		return answer{}, fmt.Errorf("%w: a reply needs text", ErrAreas)
	case verdict == VerdictReply:
		return answer{AskAnswered, VerdictReply, text}, nil
	}

	return answer{}, fmt.Errorf("%w: verdict %q is done, refused, reply or option KEY", ErrAreas, verdict)
}

// fit refuses done on a decision ask and an option the ask does not offer, and puts a picked option's label before the text.
func (w *answer) fit(a *StoredAsk) error {
	switch w.key {
	case VerdictRefused, VerdictReply:
		return nil
	case VerdictDone:
		if len(a.Options) > 0 {
			return fmt.Errorf("%w: ask %d is a decision: answer option KEY, reply or refused", ErrAreas, a.ID)
		}

		return nil
	}

	i := slices.IndexFunc(a.Options, func(o AskOption) bool { return o.Key == w.key })
	if i < 0 {
		return fmt.Errorf("%w: ask %d has no option %q", ErrAreas, a.ID, w.key)
	}

	if w.text != "" {
		w.text = ": " + w.text
	}

	w.text = a.Options[i].Label + w.text

	return nil
}

// Answer closes an open ask with the user's verdict, `done`, `refused`, `reply` with text or a decision ask's
// `option KEY`, and tells the agent that owns it in a message.
func (r *Runs) Answer(ctx context.Context, id int64, verdict, text string) error {
	given, err := readAnswer(verdict, text)
	if err != nil {
		return err
	}

	return store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		a, err := readOpenAsk(ctx, tx, id, false)
		if err != nil {
			return err
		}

		w := given
		if err := w.fit(&a); err != nil {
			return err
		}

		if refused := requireLanded(ctx, tx, &a); refused != nil {
			return refused
		}

		now := r.Now().Unix()

		if moved, aerr := bus.AnswerAction(ctx, tx, id, now); aerr != nil || !moved {
			return errors.Join(aerr, fmt.Errorf("%w: no open ask %d", ErrAreas, id))
		}

		return notifyAnswer(ctx, tx, now, &a, &w)
	})
}

// readOpenAsk is the ask's action while the user has not answered it; held finds one not shown to them yet too.
func readOpenAsk(ctx context.Context, tx *sql.Tx, id int64, held bool) (StoredAsk, error) {
	a := StoredAsk{ID: id}

	open, err := bus.OpenAction(ctx, tx, id, held)
	if errors.Is(err, store.ErrNotFound) {
		return a, fmt.Errorf("%w: no open ask %d", ErrAreas, id)
	}

	if err != nil {
		return a, fmt.Errorf("ask %d: %w", id, err)
	}

	a.Agent, a.Item, a.Bind, a.Text, a.Command, a.Dir = open.Sender, open.Item, open.Bind, open.Body, open.Command, open.Dir
	a.setOptions(open.Question)

	return a, nil
}

// requireLanded refuses an after:* ask whose issue is not in state landed: it is asked once the change is in.
func requireLanded(ctx context.Context, tx *sql.Tx, a *StoredAsk) error {
	if !tracker.IsAfter(a.Bind) {
		return nil
	}

	state, err := itemState(ctx, tx, a.Item)
	if err != nil {
		return err
	}

	if state != string(tracker.StateLanded) {
		return fmt.Errorf("%w: issue #%d has not landed yet", ErrAreas, a.Item)
	}

	return nil
}

// itemState is the item's state; empty for no such item.
func itemState(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
	var state string

	err := tx.QueryRowContext(ctx, `SELECT state FROM item WHERE id = ?`, id).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("issue #%d: %w", id, err)
	}

	return state, nil
}

// itemKind is the item's kind; empty for no such item.
func itemKind(ctx context.Context, q store.Querier, id int64) (tracker.Kind, error) {
	var kind string

	err := q.QueryRowContext(ctx, `SELECT kind FROM item WHERE id = ?`, id).Scan(&kind)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("issue #%d: %w", id, err)
	}

	return tracker.Kind(kind), nil
}

// notifyAnswer replies to the agent that owns the ask, an item's ask to the item's leader; an answer nobody acts on is read.
func notifyAnswer(ctx context.Context, tx *sql.Tx, now int64, a *StoredAsk, w *answer) error {
	to, body, st := a.Agent, answerMessage(a, w), bus.TransportQueued

	switch {
	case a.Item > 0 && w.state == AskDone:
		st = bus.TransportRead
	case a.Item > 0:
		inWork, err := beforeInWork(ctx, tx, a)
		if err != nil {
			return err
		}

		kind, err := itemKind(ctx, tx, a.Item)
		if err != nil {
			return err
		}

		to, body = tracker.LeaderOf(kind), itemAnswerMessage(a, w.state, w.text, inWork)

		if inWork {
			st = bus.TransportRead
		}
	case agents.Of(a.Agent).Area == nil:
		st = bus.TransportRead
	}

	payload, err := json.Marshal(map[string]string{keyText: w.text})
	if err != nil {
		return fmt.Errorf("ask %d: %w", a.ID, err)
	}

	expects := bus.ExpectsAck
	if st == bus.TransportQueued {
		expects = bus.ExpectsAnswer
	}

	_, err = bus.Reply(ctx, tx, &bus.ReplyRow{At: now, Channel: bus.ChannelRun, From: bus.SubscriberUser, To: to,
		Body: body, Key: w.key, Item: a.Item, ReplyTo: a.ID, Payload: string(payload), Transport: st, Expects: expects})

	return err
}

// beforeInWork says the ask is bound before a step and its issue is working or asking.
func beforeInWork(ctx context.Context, tx *sql.Tx, a *StoredAsk) (bool, error) {
	if !strings.HasPrefix(a.Bind, tracker.BindBefore) {
		return false, nil
	}

	state, err := itemState(ctx, tx, a.Item)
	if err != nil {
		return false, err
	}

	return state == string(tracker.StateWorking) || state == string(tracker.StateAsking), nil
}

// itemAnswerMessage tells the item's leader the user did not do an item's ask, or answered it with text.
func itemAnswerMessage(a *StoredAsk, state, text string, inWork bool) string {
	var b strings.Builder

	if a.Bind == "" {
		fmt.Fprintf(&b, "Item #%d: the user's answer to the question a chat left on it (ask %d, %s): %s", a.Item, a.ID, a.Text, state)

		if text != "" {
			fmt.Fprintf(&b, ": %s", text)
		}

		return b.String()
	}

	fmt.Fprintf(&b, "Issue #%d: ask %d (%s), bound %s: %s", a.Item, a.ID, a.Text, a.Bind, state)

	if text != "" {
		fmt.Fprintf(&b, ": %s", text)
	}

	switch {
	case tracker.IsAfter(a.Bind):
		b.WriteString(". The issue is landed and closes as done; check the result.")
	case inWork:
		b.WriteString(". The answer is the user's comment on the issue and holds its next step: rerun groom to change the card, " +
			"answer the comment to go on, or close the issue.")
	default:
		b.WriteString(". The issue waits for you: change its card, or close it.")
	}

	return b.String()
}

// answerMessage tells the agent how its ask ended, in the state it closed in.
func answerMessage(a *StoredAsk, w *answer) string {
	var b strings.Builder

	said := w.state
	if len(a.Options) > 0 && w.key != VerdictReply && w.key != VerdictRefused {
		said = "the user chose option " + w.key
	}

	fmt.Fprintf(&b, "Ask %d (%s", a.ID, a.Text)

	if a.Command != "" {
		fmt.Fprintf(&b, ", command %s", a.Command)

		if a.Dir != "" {
			fmt.Fprintf(&b, " in %s", a.Dir)
		}
	}

	fmt.Fprintf(&b, "): %s", said)

	if w.text != "" {
		fmt.Fprintf(&b, ": %s", w.text)
	}

	if len(a.Options) > 0 {
		b.WriteString(". The answer approves no land, mockup, proposal or right, and the question is not asked again. " +
			"Update notes.md and act on the answer.")

		return b.String()
	}

	b.WriteString(". Update notes.md; verify the result where needed and file a new ask if it is not done.")

	return b.String()
}
