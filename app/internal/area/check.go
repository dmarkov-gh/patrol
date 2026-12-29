package area

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/proposal"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

// The results of a check, and the states a closed one shows as.
const (
	CheckPassed = tracker.CheckPassed
	CheckFailed = tracker.CheckFailed
	CheckUser   = tracker.CheckUser
	CheckLater  = tracker.CheckLater
)

// unpublishedDelay is the fallback of a check on an unpublished event, so a mistyped kind still gets checked.
const unpublishedDelay = "168h"

// StoredCheck is a check of an issue an agent runs once its bind and Delay are met; Due is 0 until the bind is.
type StoredCheck struct {
	ID      int64
	Item    int64
	At      int64
	Due     int64
	Agent   string
	Text    string
	Command string
	Dir     string
	Bind    string
	Delay   string
	On      *tracker.EventBind
	// Approval marks an approval's check.
	Approval bool
	// Seen counts the events of On that came; after is the journal seq at the bind.
	Seen  int
	after int64
}

// checkPayload is what a check's delivery carries in its payload; Command and Dir are read from its command block.
type checkPayload struct {
	Command string `json:"command,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Bind    string `json:"bind"`
	Delay   string `json:"delay,omitempty"`
	Due     int64  `json:"due,omitempty"`
	// On is the event the check waits for; Armed says its subscription is stored.
	On    *tracker.EventBind `json:"on,omitempty"`
	Armed bool               `json:"armed,omitempty"`
	// After is the journal seq at the arm, Sub the standing subscription of a count, Seen the seqs counted.
	After int64   `json:"after,omitempty"`
	Sub   int64   `json:"sub,omitempty"`
	Seen  []int64 `json:"seen,omitempty"`
	// Approval marks an approval's check, which takes no other text.
	Approval bool `json:"approval,omitempty"`
}

// AddItemCheck keeps a check of the issue for agent, run when a.Bind and a.Delay are met. A duplicate by
// bus.OpenCheckDups is ErrDuplicateAsk once its new text is added; held or approval ones take none, so it is filed.
func (r *Runs) AddItemCheck(ctx context.Context, item, run int64, agent string, a *tracker.StepAsk) (int64, error) {
	text, command, dir := strings.TrimSpace(a.Text), strings.TrimSpace(a.Command), strings.TrimSpace(a.Dir)

	if item <= 0 {
		return 0, fmt.Errorf("%w: a check needs an issue", ErrAreas)
	}

	if err := checkCheck(agent, a); err != nil {
		return 0, err
	}

	if err := r.checkEvent(a); err != nil {
		return 0, err
	}

	if err := needsDir(ctx, r.DB, agent, item, command, dir); err != nil {
		return 0, err
	}

	blocks, err := commandBlocks(text, command, dir, a.Bind, r.CheckCommand)
	if err != nil {
		return 0, err
	}

	if len(blocks.Commands) > 0 {
		dir = blocks.Commands[0].Dir
	}

	delay := a.Delay
	if delay == "" && a.On != nil && r.Published != nil && bus.CheckFilter(r.Published, a.On.Kind, a.On.Match) != nil {
		delay = unpublishedDelay
	}

	payload, err := json.Marshal(checkPayload{Bind: a.Bind, Delay: delay, On: a.On, Approval: a.Approval})
	if err != nil {
		return 0, fmt.Errorf("check of #%d: %w", item, err)
	}

	row := &bus.Row{At: r.Now().Unix(), Channel: bus.ChannelRun, Recipient: agent,
		Sender: bus.SubscriberPatrol, Blocks: blocks, Expects: bus.ExpectsAnswer,
		Kind: bus.KindAction, Item: item, AboutRun: run, Payload: string(payload), NotBefore: bus.Unbound}

	id, dup, err := r.keepCheck(ctx, row, a, text, command, dir)
	if err != nil {
		return 0, fmt.Errorf("check of #%d: %w", item, err)
	}

	if dup {
		return 0, fmt.Errorf("%w: %s", ErrDuplicateAsk, text)
	}

	return id, nil
}

// keepCheck inserts row as a new check, else says it is a dup of an open one, adding its text where one takes it.
func (r *Runs) keepCheck(ctx context.Context, row *bus.Row, a *tracker.StepAsk, text, command, dir string) (
	id int64, dup bool, err error,
) {
	err = store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		list, terr := bus.OpenCheckDups(ctx, tx, row.Item, command, a.Bind, text)
		if terr != nil {
			return terr
		}

		var to *bus.CheckDup

		list, terr = sameEvent(list, a.On)
		if terr != nil {
			return terr
		}

		if len(list) > 0 {
			to, dup = addTo(list, a.Approval, text)
		}

		switch {
		case to != nil:
			return bus.ExtendCheck(ctx, tx, to.ID, addedText(to, a, text, command, dir))
		case dup:
			return nil
		}

		id, terr = bus.Insert(ctx, tx, row)

		return terr
	})

	return id, dup, err
}

// sameEvent keeps the checks of list waiting for the same event as on, no event included.
func sameEvent(list []bus.CheckDup, on *tracker.EventBind) ([]bus.CheckDup, error) {
	var errs []error

	list = slices.DeleteFunc(list, func(d bus.CheckDup) bool {
		var other *tracker.EventBind

		if d.On != "" {
			errs = append(errs, json.Unmarshal([]byte(d.On), &other))
		}

		if on == nil || other == nil {
			return on != other
		}

		return on.Kind != other.Kind || max(on.Count, 1) != max(other.Count, 1) || !maps.EqualFunc(on.Match, other.Match, slices.Equal)
	})

	return list, errors.Join(errs...)
}

// addTo says what a new check does about the open ones it matches: dup files none, adding text to the check to when set.
func addTo(list []bus.CheckDup, approval bool, text string) (to *bus.CheckDup, dup bool) {
	if approval || slices.ContainsFunc(list, func(d bus.CheckDup) bool {
		return strings.Contains("\n\n"+d.Body+"\n\n", "\n\n"+text+"\n\n")
	}) {
		return nil, true
	}

	k := slices.IndexFunc(list, func(d bus.CheckDup) bool { return !d.Taken && !d.Approval })
	if k < 0 {
		return nil, false
	}

	return &list[k], true
}

// addedText is the text of the open check to with the new check a added.
func addedText(to *bus.CheckDup, a *tracker.StepAsk, text, command, dir string) string {
	bind := a.Bind
	if a.Delay != "" {
		bind += ", delay " + a.Delay
	}

	if a.On != nil {
		bind += ", on " + a.On.String()
	}

	out := fmt.Sprintf("%s\n\nAdded later (%s); where it differs from the text above, this holds:\n\n%s", to.Body, bind, text)

	if command != "" && command != to.Command {
		out += "\n\nCommand: " + command

		if dir != "" {
			out += "\nDirectory: " + dir
		}
	}

	return out
}

func designBind(bind string) bool {
	return slices.Contains([]string{"before:review", "before:design", "before:mockup"}, bind)
}

// checkCheck refuses a check with no text, a bad bind or delay, or an agent with no area role.
func checkCheck(agent string, a *tracker.StepAsk) error {
	switch {
	case strings.TrimSpace(a.Text) == "":
		return fmt.Errorf("%w: a check needs text", ErrAreas)
	case !bindFits(a):
		return fmt.Errorf("%w: a check binds %s, not %q", ErrAreas, strings.Join(tracker.Binds(), ", "), a.Bind)
	case agents.Of(agent).Area == nil:
		return fmt.Errorf("%w: %q has no area role to run a check", ErrAreas, agent)
	}

	if err := checkOn(a); err != nil {
		return err
	}

	_, err := parseDelay(a.Delay)

	return err
}

// checkOn refuses `on` of an ask that is no after:* one or names no kind.
func checkOn(a *tracker.StepAsk) error {
	switch {
	case a.On == nil:
		return nil
	case !tracker.IsAfter(a.Bind):
		return fmt.Errorf("%w: `on` is for after:land and after:reload, not %q", ErrAreas, a.Bind)
	case a.On.Kind == "":
		return fmt.Errorf("%w: `on` needs a kind", ErrAreas)
	case a.On.Count < 0:
		return fmt.Errorf("%w: `on` takes a count of zero or more, not %d", ErrAreas, a.On.Count)
	}

	return nil
}

// checkEvent refuses a malformed `on`; the issue may add its kind or keys, so publication is not checked.
func (r *Runs) checkEvent(a *tracker.StepAsk) error {
	if a.On == nil {
		return nil
	}

	if err := bus.CheckFilter(nil, a.On.Kind, a.On.Match); err != nil {
		return fmt.Errorf("%w: %w", ErrAreas, err)
	}

	return nil
}

// checkUserAsk refuses a before:* ask with a bad bind, no text or a look with neither shots nor a URL.
func checkUserAsk(a *tracker.StepAsk) error {
	if err := checkBind(a); err != nil {
		return err
	}

	if err := checkLook(a.Look, a.URL, a.Shots); err != nil {
		return err
	}

	if strings.TrimSpace(a.Text) == "" {
		return fmt.Errorf("%w: an ask needs text", ErrAreas)
	}

	return nil
}

// CheckStepAsk refuses what filing a would, a duplicate apart, and a page look for the user when design is set; a
// before:* ask for the user is also checked for a command in its text.
func (r *Runs) CheckStepAsk(ctx context.Context, item int64, agent string, a *tracker.StepAsk, design bool) error {
	if design && designBind(a.Bind) {
		return fmt.Errorf("%w: the design step checks how the page looks; put the check into the plan's design_checks, "+
			"not an ask the user answers (%q)", ErrAreas, a.Bind)
	}

	user := !tracker.IsAfter(a.Bind) && a.Agent == ""

	check := checkUserAsk
	if !user {
		check = func(a *tracker.StepAsk) error { return checkCheck(agent, a) }
	}

	if err := check(a); err != nil {
		return err
	}

	if err := r.checkEvent(a); err != nil {
		return err
	}

	command, dir := strings.TrimSpace(a.Command), strings.TrimSpace(a.Dir)
	if err := needsDir(ctx, r.DB, agent, item, command, dir); err != nil {
		return err
	}

	_, err := commandBlocks(strings.TrimSpace(a.Text), command, dir, a.Bind, r.CheckCommand)
	if err != nil || !user {
		return err
	}

	if err = contract.CheckAskText(a.Text); err != nil {
		return fmt.Errorf("%w: %w", ErrAreas, err)
	}

	return nil
}

// CommandCheck refuses a command block's command and dir before they are written, and returns the dir to store; nil
// checks nothing.
type CommandCheck func(command, dir string) (string, error)

// ErrCommandParse marks a check's refusal as the CLI parser's; an after:* bind defers it, the command runs on the landed build.
var ErrCommandParse = errors.New("the CLI parser refuses the command")

// commandBlocks are text and, when command is set, its command block once check has passed it.
func commandBlocks(text, command, dir, bind string, check CommandCheck) (bus.Blocks, error) {
	b := bus.TextBlocks(text)
	if command == "" {
		return b, nil
	}

	if check != nil {
		checked, err := check(command, dir)
		if err != nil && (!errors.Is(err, ErrCommandParse) || !tracker.IsAfter(bind)) {
			return bus.Blocks{}, fmt.Errorf("%w: %w", ErrAreas, err)
		}

		dir = checked
	}

	b.Commands = []bus.Command{{Command: command, Dir: dir, Bind: bind}}

	return b, nil
}

func parseDelay(delay string) (time.Duration, error) {
	if delay == "" {
		return 0, nil
	}

	d, err := time.ParseDuration(delay)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%w: delay %q is not a Go duration of zero or more", ErrAreas, delay)
	}

	return d, nil
}

// CheckByID is the open check id.
func (r *Runs) CheckByID(ctx context.Context, id int64) (StoredCheck, error) {
	list, err := r.checks(ctx, r.DB, `AND id = ?`, id)
	if err != nil {
		return StoredCheck{}, err
	}

	if len(list) == 0 {
		return StoredCheck{}, fmt.Errorf("%w: no open check %d", ErrAreas, id)
	}

	return list[0], nil
}

// OpenChecksOfItem are the issue's open checks, oldest first.
func (r *Runs) OpenChecksOfItem(ctx context.Context, item int64) ([]StoredCheck, error) {
	return r.checks(ctx, r.DB, `AND item = ? ORDER BY id`, item)
}

func (r *Runs) checks(ctx context.Context, q store.Querier, where string, args ...any) ([]StoredCheck, error) {
	rows, err := bus.OpenChecks(ctx, q, where, args...)
	if err != nil {
		return nil, fmt.Errorf("checks: %w", err)
	}

	var list []StoredCheck

	for i := range rows {
		c := StoredCheck{ID: rows[i].ID, Item: rows[i].Item, At: rows[i].At, Agent: rows[i].Recipient, Text: rows[i].Body}

		var p checkPayload
		if err = json.Unmarshal([]byte(rows[i].Payload), &p); err != nil {
			return nil, fmt.Errorf("checks: check %d: %w", c.ID, err)
		}

		c.Command, c.Dir, c.Bind, c.Delay, c.Due, c.On = p.Command, p.Dir, p.Bind, p.Delay, p.Due, p.On
		c.Seen, c.after, c.Approval = len(p.Seen), p.After, p.Approval

		list = append(list, c)
	}

	return list, nil
}

// ArmLanded sets the due time of the issue's open after:land checks to now plus their delay; their agent's run takes them then.
func (r *Runs) ArmLanded(ctx context.Context, item int64) error {
	return r.arm(ctx, tracker.BindAfterLand, `AND item = ?`, item)
}

// ArmBound shows the user the issue's asks held at bind, as the flow holds the issue on it. With none of the user's open
// there, it sets the due time of the issue's open checks bound at bind to now plus their delay, once.
func (r *Runs) ArmBound(ctx context.Context, item int64, bind string) error {
	if _, err := bus.ReleaseBound(ctx, r.DB, item, bind, r.Now().Unix()); err != nil {
		return err
	}

	asks, err := bus.Actions(ctx, r.DB, bus.ActionFilter{Open: true, Item: item})
	if err != nil {
		return fmt.Errorf("asks: %w", err)
	}

	if slices.ContainsFunc(asks, func(a bus.Action) bool { return a.Bind == bind }) {
		return nil
	}

	return r.arm(ctx, bind, `AND item = ?`, item)
}

// ArmReload does ArmLanded for the open after:reload checks of every landed issue.
func (r *Runs) ArmReload(ctx context.Context) error {
	return r.arm(ctx, tracker.BindAfterReload, `AND item IN (SELECT id FROM item WHERE state = ?)`, string(tracker.StateLanded))
}

// DropOverturned answers with no reply the item's open asks and checks that hold a line of was missing from now and no
// line of now, and returns their ids.
func (r *Runs) DropOverturned(ctx context.Context, item int64, was, now []tracker.StepAsk) ([]int64, error) {
	var gone []tracker.StepAsk

	for i := range was {
		if !slices.ContainsFunc(now, func(n tracker.StepAsk) bool { return sameLine(&was[i], &n) }) {
			gone = append(gone, was[i])
		}
	}

	if len(gone) == 0 {
		return nil, nil
	}

	var ids []int64

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		ids = nil

		open, err := r.openBound(ctx, tx, item)
		if err != nil {
			return err
		}

		for i := range open {
			if !overturned(&open[i], gone, now) {
				continue
			}

			moved, err := bus.AnswerAction(ctx, tx, open[i].ID, r.Now().Unix())
			if err != nil {
				return err
			}

			if moved {
				ids = append(ids, open[i].ID)
			}
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("drop the overturned asks of #%d: %w", item, err)
	}

	return ids, nil
}

// openBound are the item's open checks and bound user asks.
func (r *Runs) openBound(ctx context.Context, q store.Querier, item int64) ([]tracker.StepAsk, error) {
	checks, err := r.checks(ctx, q, `AND item = ? ORDER BY id`, item)
	if err != nil {
		return nil, err
	}

	asks, err := bus.Actions(ctx, q, bus.ActionFilter{Open: true, Item: item})
	if err != nil {
		return nil, fmt.Errorf("asks: %w", err)
	}

	var out []tracker.StepAsk

	for i := range checks {
		c := &checks[i]
		out = append(out, tracker.StepAsk{ID: c.ID, Text: c.Text, Command: c.Command, Bind: c.Bind})
	}

	for i := range asks {
		if a := &asks[i]; a.Bind != "" {
			out = append(out, tracker.StepAsk{ID: a.ID, Text: a.Body, Command: a.Command, Bind: a.Bind})
		}
	}

	return out, nil
}

func sameLine(a, b *tracker.StepAsk) bool {
	return strings.TrimSpace(a.Text) == strings.TrimSpace(b.Text) && a.Bind == b.Bind &&
		strings.TrimSpace(a.Command) == strings.TrimSpace(b.Command)
}

// overturned says each part of row, its first text and every one added later, holds a gone line, and row no line of now.
func overturned(row *tracker.StepAsk, gone, now []tracker.StepAsk) bool {
	for part := range strings.SplitSeq(row.Text, "\n\nAdded later (") {
		p := &tracker.StepAsk{Text: part}

		if !slices.ContainsFunc(gone, func(g tracker.StepAsk) bool { return p.Holds(&tracker.StepAsk{Text: g.Text}) }) {
			return false
		}
	}

	return !slices.ContainsFunc(now, func(n tracker.StepAsk) bool { return row.Holds(&n) })
}

func (r *Runs) arm(ctx context.Context, bind, where string, arg any) error {
	read := func(q store.Querier) ([]StoredCheck, error) {
		list, err := r.unarmed(ctx, q, `AND json_extract(payload, '$.bind') = ? `+where, bind, arg)
		if err != nil || len(list) == 0 || !afterLand(bind) {
			return list, err
		}

		held, err := proposal.HeldItems(ctx, q)

		return slices.DeleteFunc(list, func(c StoredCheck) bool { return slices.Contains(held, c.Item) }), err
	}

	if list, err := read(r.DB); err != nil || len(list) == 0 {
		return err
	}

	return store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		list, err := read(tx)
		if err != nil {
			return err
		}

		now := r.Now()

		var errs []error

		for i := range list {
			errs = append(errs, armCheck(ctx, tx, &list[i], now))
		}

		return errors.Join(errs...)
	})
}

func afterLand(bind string) bool {
	return bind == tracker.BindAfterLand || bind == tracker.BindAfterReload
}

// unarmed are the open checks whose bind is not met yet.
func (r *Runs) unarmed(ctx context.Context, q store.Querier, where string, args ...any) ([]StoredCheck, error) {
	return r.checks(ctx, q, `AND coalesce(json_extract(payload, '$.due'), 0) = 0
		AND coalesce(json_extract(payload, '$.armed'), 0) = 0 `+where+` ORDER BY id`, args...)
}

// DropHeld closes the issue's after:land and after:reload checks that wait for its values card as refused with the
// user's reason for rejecting the card, and returns their ids.
func (r *Runs) DropHeld(ctx context.Context, item int64, reason string) ([]int64, error) {
	if list, err := r.unarmed(ctx, r.DB, `AND item = ?`, item); err != nil || len(list) == 0 {
		return nil, err
	}

	text := r.rejectedText(reason)

	var ids []int64

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		ids = nil

		list, err := r.unarmed(ctx, tx, `AND item = ?`, item)
		if err != nil {
			return err
		}

		for i := range list {
			c := &list[i]
			if !afterLand(c.Bind) {
				continue
			}

			if err := r.replyCheck(ctx, tx, c, bus.SubscriberUser, bus.VerdictRefused, text, 0); err != nil {
				return err
			}

			ids = append(ids, c.ID)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("checks of #%d: %w", item, err)
	}

	return ids, nil
}

// rejectedText says why no agent runs a check of a rejected values card.
func (r *Runs) rejectedText(reason string) string {
	text := "Not run: you rejected the config.yml settings card of this issue"
	if r.russian() {
		text = "Не запускалась: ты отклонил карточку с настройками config.yml этой issue"
	}

	if reason = strings.TrimSpace(reason); reason != "" {
		return text + ": " + reason
	}

	return text + "."
}

// armCheck sets the due time of c to now plus its delay; one waiting for an event gets its subscription, standing for a
// count, and a due time only with a delay.
func armCheck(ctx context.Context, tx *sql.Tx, c *StoredCheck, now time.Time) error {
	delay, err := parseDelay(c.Delay)
	if err != nil {
		return err
	}

	if c.On != nil {
		if err = subscribeCheck(ctx, tx, c, now.Unix()); err != nil {
			return fmt.Errorf("check %d: %w", c.ID, err)
		}

		if c.Delay == "" {
			return nil
		}
	}

	return scheduleCheck(ctx, tx, c, now.Add(delay).Unix())
}

// subscribeCheck stores the subscription to the event c waits for.
func subscribeCheck(ctx context.Context, tx *sql.Tx, c *StoredCheck, now int64) error {
	s := &bus.Subscription{Subscriber: bus.SubscriberPatrol, Kind: c.On.Kind, Match: c.On.Match, Text: handlerCheckEvent,
		Standing: c.On.Count > 1}

	after, err := journal.Last(ctx, tx)
	if err != nil {
		return err
	}

	sub, err := bus.SubscribeOn(ctx, tx, s, now)
	if err != nil {
		return err
	}

	if !s.Standing {
		sub = 0
	}

	return bus.ArmCheck(ctx, tx, c.ID, after, sub)
}

// onCheckEvent makes due now each armed check waiting for e, or its Nth such event, that is unbound or due later.
func (r *Runs) onCheckEvent(ctx context.Context, q store.Querier, e *journal.Event) error {
	list, err := r.checks(ctx, q, `AND json_extract(payload, '$.armed') = 1 ORDER BY id`)
	if err != nil {
		return err
	}

	now := r.Now().Unix()

	var errs []error

	for i := range list {
		c := &list[i]
		if c.On == nil || e.Seq <= c.after || !bus.EventFits(c.On.Kind, c.On.Match, e) {
			continue
		}

		errs = append(errs, checkEventCame(ctx, q, c, e.Seq, now))
	}

	errs = append(errs, bus.CancelSpentCheckSubs(ctx, q, handlerCheckEvent, now))

	return errors.Join(errs...)
}

// checkEventCame counts the event seq for c and schedules c at now once it has all it waits for.
func checkEventCame(ctx context.Context, q store.Querier, c *StoredCheck, seq, now int64) error {
	if n := c.On.Count; n > 1 {
		if c.Seen >= n {
			return nil
		}

		seen, err := bus.CountCheck(ctx, q, c.ID, seq)
		if err != nil {
			return fmt.Errorf("check %d: %w", c.ID, err)
		}

		if seen < n {
			return nil
		}
	}

	if c.Due != 0 && c.Due <= now {
		return nil
	}

	return scheduleCheck(ctx, q, c, now)
}

// scheduleCheck queues c for its agent's run from due on.
func scheduleCheck(ctx context.Context, q store.Querier, c *StoredCheck, due int64) error {
	if err := bus.DueCheck(ctx, q, c.ID, due); err != nil {
		return fmt.Errorf("check %d: %w", c.ID, err)
	}

	return nil
}

// checkMessage is the text a run reads for a check.
func checkMessage(c *StoredCheck) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Check %d of issue #%d (%s): %s", c.ID, c.Item, c.Bind, c.Text)

	if c.Command != "" {
		fmt.Fprintf(&b, "\nCommand: %s", c.Command)

		if c.Dir != "" {
			fmt.Fprintf(&b, "\nDirectory: %s", c.Dir)
		}

		b.WriteString("\nIf `scripts/patrol` refuses the command, find the right call with `--help` and name both the refusal " +
			"and that call in the result; if the check still cannot be run, answer `failed` or `user` with the refusal, never `passed`.")
	}

	if c.On != nil && c.On.Count > 1 {
		fmt.Fprintf(&b, "\n%d of %d %s events came since the bind; do not count them again.", c.Seen, c.On.Count, c.On.Kind)
	}

	fmt.Fprintf(&b, "\nRun it yourself, read-only, and answer in `checks` with `id` %d", c.ID)

	switch {
	case !tracker.IsAfter(c.Bind):
		if !c.Approval {
			writeHeldStep(&b, c)
		}
	case c.Agent == tracker.RoleDesigner:
		b.WriteString("\nYour run cannot read patrol's live state: never answer `passed` on a part of the check that needs it.")
	default:
		b.WriteString("\nRead what patrol did without the page: a job's runs with `scripts/patrol record rows job_run " +
			"--where job=NAME --columns job,started,ended,status,error`, stored rows with `scripts/patrol record rows|show`, " +
			"errors and refusals with `scripts/patrol log --level warn`.")
		fmt.Fprintf(&b, "\nA browser look at the landed change goes to `scripts/patrol ask designer --issue %d -f FILE`, one "+
			"issue per call; the call gets the page with the land and the page before it, on fixture data: it judges only "+
			"how the change looks, never live state.", c.Item)
	}

	b.WriteString("\nOn `user`, put what the user must run in `command` and `dir`, else leave both empty; the check's is not copied.")

	return b.String()
}

// writeHeldStep says what the step a before:* check holds waits for, and how a result against the card keeps it held.
func writeHeldStep(b *strings.Builder, c *StoredCheck) {
	fmt.Fprintf(b, "\nThe issue's %s step waits for this answer, and `passed` and `failed` both let it start. If the result "+
		"overturns the card, ", strings.TrimPrefix(c.Bind, "before:"))

	if c.Agent == tracker.RoleSteward {
		b.WriteString("rerun the groom in this same answer (`actions` `retry`, step `groom`) with what you saw in `text`, " +
			"and answer the check `later`.")

		return
	}

	b.WriteString("answer `user`.")
}

// addDesignerAnswers ends each check message with the designer's answers its agent got on the issue since the check fell due.
func (r *Runs) addDesignerAnswers(ctx context.Context, msgs []Message) error {
	for i := range msgs {
		m := &msgs[i]
		if m.CheckBind == "" {
			continue
		}

		calls, err := bus.CheckCalls(ctx, r.DB, m.checkItem, m.Area, tracker.RoleDesigner, m.checkDue)
		if err != nil {
			return fmt.Errorf("check %d: %w", m.ID, err)
		}

		if len(calls) == 0 {
			continue
		}

		var b strings.Builder

		b.WriteString(m.Body)
		b.WriteString("\n\nThe designer already answered these calls on the issue since the check fell due; " +
			"ask only about the points these answers do not judge.")

		for _, c := range calls {
			fmt.Fprintf(&b, "\n\nQuestion: %s\nAnswer: %s", c.Question, c.Answer)
		}

		m.Body = b.String()
	}

	return nil
}

// CloseCheck closes an open check of agent with its result and returns its issue; a user result also asks the user (0
// when the issue has it open), a later one keeps it open, due at c.At. Another agent's or a closed check is refused.
func (r *Runs) CloseCheck(ctx context.Context, agent string, run int64, c *CheckResult) (item, ask int64, err error) {
	text := strings.TrimSpace(c.Text)

	switch {
	case c.Result != CheckPassed && c.Result != CheckFailed && c.Result != CheckUser && c.Result != CheckLater:
		return 0, 0, fmt.Errorf("%w: a check result is passed, failed, user or later, not %q", ErrAreas, c.Result)
	case text == "":
		return 0, 0, fmt.Errorf("%w: check %d needs text: what you ran and saw", ErrAreas, c.ID)
	}

	if at, perr := time.Parse(time.RFC3339, c.At); c.Result == CheckLater && (perr != nil || !at.After(r.Now())) {
		return 0, 0, fmt.Errorf("%w: check %d later needs an `at` in RFC3339 after now, not %q", ErrAreas, c.ID, c.At)
	}

	err = store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		var cerr error

		item, ask, cerr = r.closeCheck(ctx, tx, agent, run, c, text)

		return cerr
	})
	if err != nil {
		return 0, 0, fmt.Errorf("close check %d: %w", c.ID, err)
	}

	return item, ask, nil
}

// HandRefused closes as the user's each due open check of agent whose command its run may not run; one the user's ask
// refuses stays open for the run.
func (r *Runs) HandRefused(ctx context.Context, agent string) error {
	if r.Refused == nil {
		return nil
	}

	list, err := r.checks(ctx, r.DB, `ORDER BY id`)
	if err != nil {
		return err
	}

	now := r.Now().Unix()

	for i := range list {
		c := &list[i]
		if c.Agent != agent || c.Due <= 0 || c.Due > now {
			continue
		}

		call := r.Refused(agent, c.Command)
		if call == "" {
			continue
		}

		res := &CheckResult{ID: c.ID, Result: CheckUser, Text: r.handText(call), Command: c.Command, Dir: c.Dir}
		if _, _, err = r.CloseCheck(ctx, agent, 0, res); err != nil && !errors.Is(err, ErrAreas) {
			return err
		}
	}

	return nil
}

// handText says why the user gets a check no run was started for.
func (r *Runs) handText(call string) string {
	if r.russian() {
		//nolint:gocritic // a Markdown code span
		return fmt.Sprintf("Gate не даст агенту выполнить `%s`, поэтому проверка твоя: выполни команду сам.", call)
	}

	//nolint:gocritic // a Markdown code span
	return fmt.Sprintf("The gate refuses `%s` to the agent's run, so the check is yours: run the command yourself.", call)
}

func (r *Runs) russian() bool {
	return r.Language != nil && strings.EqualFold(strings.TrimSpace(r.Language()), "russian")
}

// CheckAnswered tells whether id is a check of agent that is already answered.
func (r *Runs) CheckAnswered(ctx context.Context, agent string, id int64) (bool, error) {
	return bus.CheckAnswered(ctx, r.DB, id, agent)
}

// NoteClosed records the answer c to a check in o: a later one closes nothing, a user one carries its ask.
func (o *Outcome) NoteClosed(c *CheckResult, ask int64) {
	if c.Result != CheckLater {
		o.Checks = append(o.Checks, c.ID)
	}

	if ask > 0 {
		o.Asks = append(o.Asks, ask)
	}
}

func (r *Runs) openCheck(ctx context.Context, tx *sql.Tx, agent string, id int64) (*StoredCheck, error) {
	list, err := r.checks(ctx, tx, `AND id = ?`, id)
	if err != nil {
		return nil, err
	}

	if len(list) == 0 || list[0].Agent != agent {
		return nil, fmt.Errorf("%w: no open check %d of %s", ErrAreas, id, agent)
	}

	return &list[0], nil
}

// replyCheck answers the open check k with result and text.
func (r *Runs) replyCheck(ctx context.Context, tx *sql.Tx, k *StoredCheck, from, result, text string, run int64) error {
	now := r.Now().Unix()

	if moved, err := bus.AnswerAction(ctx, tx, k.ID, now); err != nil || !moved {
		return errors.Join(err, fmt.Errorf("%w: no open check %d of %s", ErrAreas, k.ID, k.Agent))
	}

	payload, err := json.Marshal(map[string]string{keyText: text})
	if err != nil {
		return fmt.Errorf("check %d: %w", k.ID, err)
	}

	_, err = bus.Reply(ctx, tx, &bus.ReplyRow{At: now, Channel: bus.ChannelNote, From: from, To: bus.SubscriberPatrol,
		Body: text, Key: result, Item: k.Item, ReplyTo: k.ID, Payload: string(payload), Transport: bus.TransportRead, AboutRun: run})

	return err
}

func (r *Runs) closeCheck(ctx context.Context, tx *sql.Tx, agent string, run int64, c *CheckResult, text string) (
	item, ask int64, err error,
) {
	k, err := r.openCheck(ctx, tx, agent, c.ID)
	if err != nil {
		return 0, 0, err
	}

	now := r.Now().Unix()

	if c.Result == CheckLater {
		at, _ := time.Parse(time.RFC3339, c.At)

		return k.Item, 0, scheduleCheck(ctx, tx, k, at.Unix())
	}

	if rerr := r.replyCheck(ctx, tx, k, agent, c.Result, text, run); rerr != nil {
		return 0, 0, rerr
	}

	if c.Result != CheckUser {
		return k.Item, 0, nil
	}

	if derr := needsDir(ctx, tx, tracker.RoleSteward, k.Item, c.Command, c.Dir); derr != nil {
		return 0, 0, derr
	}

	user := &tracker.StepAsk{Text: k.Text, Command: c.Command, Dir: c.Dir, Bind: k.Bind}

	ask, err = addItemAsk(ctx, tx, now, k.Item, run, user, text, r.CheckCommand, askHold{})
	if errors.Is(err, ErrDuplicateAsk) {
		return k.Item, 0, nil
	}

	return k.Item, ask, err
}
