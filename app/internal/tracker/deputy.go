package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/store"
)

const (
	// EventDeputyLevel journals a change of the deputy's level.
	EventDeputyLevel = "deputy.level"
	// EventDeputyTold journals what the deputy did, would do or left to the user.
	EventDeputyTold = "deputy.told"
	// EventDeputyVerdict journals an approver's run asked, ended and, after the user's answer alone, compared with it.
	EventDeputyVerdict = "deputy.verdict"
	// DeputyLevelMax is the highest level the deputy answers at; 0 is off.
	DeputyLevelMax = 3
	// BasisRule is the basis of an answer no approver gave.
	BasisRule = "rule"

	keyBasis = "basis"

	// WhyTaken is the record's reason of an ask the user took.
	WhyTaken = "you answer it yourself"
)

// The modes, acts and outcomes of a DeputyTold.
const (
	ToldTrial = "trial"
	ToldAct   = "act"

	ToldAnswer = "answer"
	ToldRetry  = "retry"
	ToldIdle   = "idle"

	ToldWould = "would"
	ToldDid   = "did"
	ToldLeft  = "left"
	ToldHeld  = "held"
)

var (
	// ErrDeputy refuses an answer the deputy may not give: the ask stays the user's.
	ErrDeputy = errors.New("the ask stays the user's")
	// ErrDeputyHeld refuses the deputy on an item with an unanswered user comment.
	ErrDeputyHeld = fmt.Errorf("%w while the item is held", ErrDeputy)
)

// DeputyLevel is the level the user chose for the deputy; while Chosen is false the trial runs and it answers nothing.
type DeputyLevel struct {
	Chosen bool
	Level  int
	At     int64
}

// DeputyLevel reads the deputy's level.
func (s *Store) DeputyLevel(ctx context.Context) (DeputyLevel, error) {
	return deputyLevel(ctx, s.db)
}

func deputyLevel(ctx context.Context, q store.Querier) (DeputyLevel, error) {
	l := DeputyLevel{Chosen: true}

	err := q.QueryRowContext(ctx, `SELECT level, at FROM deputy_level WHERE id = 1`).Scan(&l.Level, &l.At)
	if errors.Is(err, sql.ErrNoRows) {
		return DeputyLevel{}, nil
	}

	if err != nil {
		return DeputyLevel{}, fmt.Errorf("deputy level: %w", err)
	}

	return l, nil
}

// SetDeputyLevel stores the level the user chose, 0 for off.
func (s *Store) SetDeputyLevel(ctx context.Context, level int) error {
	if level < 0 || level > DeputyLevelMax {
		return invalid("deputy level %d", level)
	}

	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `INSERT INTO deputy_level (id, level, by, at) VALUES (1, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET level = excluded.level, by = excluded.by, at = excluded.at`, level, AuthorUser, t.at)
		if err != nil {
			return fmt.Errorf("deputy level: %w", err)
		}

		return nil
	})
}

// DeputyAnswer is an answer of the deputy at the Level its rule takes: Basis is the approvers whose verdicts it rests
// on, or BasisRule alone; Tree is the change hash a Land holds for; Told, when set, is stored with the answer.
type DeputyAnswer struct {
	Key, Text, Tree string
	Basis           []string
	Level           int
	Told            *DeputyTold
}

func deputyBases() []string { return []string{RoleSteward, "guard", RoleSage, AuthorDeputy} }

// AnswerDeputy records the deputy's option on an open ask while the user's level still allows it and nothing holds its
// item.
func (s *Store) AnswerDeputy(ctx context.Context, askID int64, a *DeputyAnswer) (Option, error) {
	byRule := len(a.Basis) == 1 && a.Basis[0] == BasisRule
	named := len(a.Basis) > 0 && !slices.ContainsFunc(a.Basis, func(b string) bool { return !slices.Contains(deputyBases(), b) })

	if !byRule && !named {
		return Option{}, invalid("deputy basis %q", a.Basis)
	}

	return s.answer(ctx, askID, &answerOf{by: AuthorDeputy, key: a.Key, text: a.Text, tree: a.Tree, basis: a.Basis,
		check: func(ctx context.Context, t *txn, o *Option) error {
			if err := deputyMay(ctx, t, a, o); err != nil {
				return err
			}

			item, _, err := t.openOption(ctx, askID, a.Key)
			if err != nil {
				return err
			}

			if ferr := deputyFree(ctx, t, item); ferr != nil {
				return ferr
			}

			switch taken, terr := isTold(ctx, t, TakenKey(askID)); {
			case terr != nil:
				return terr
			case taken:
				return fmt.Errorf("%w: the user answers ask %d", ErrDeputy, askID)
			case a.Told == nil:
				return nil
			}

			_, err = t.tell(ctx, a.Told)

			return err
		}})
}

// DeputyHold is what keeps the deputy off an item: an unanswered user comment.
type DeputyHold struct{ Comment int64 }

// DeputyHold is the oldest hold of the item, nil for none.
func (s *Store) DeputyHold(ctx context.Context, item int64) (*DeputyHold, error) {
	return deputyHeld(ctx, s.db, item)
}

func deputyHeld(ctx context.Context, q store.Querier, item int64) (*DeputyHold, error) {
	cs, err := comments(ctx, q, item)
	if err != nil {
		return nil, err
	}

	if open := Unanswered(cs); len(open) > 0 {
		return &DeputyHold{Comment: open[0].ID}, nil
	}

	return nil, nil //nolint:nilnil // nil is the item without a hold
}

// deputyFree refuses with ErrDeputyHeld an item that is held or whose holds cannot be read.
func deputyFree(ctx context.Context, t *txn, item int64) error {
	h, err := deputyHeld(ctx, t, item)

	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrDeputyHeld, err)
	case h == nil:
		return nil
	}

	return fmt.Errorf("%w: comment %d of #%d has no answer", ErrDeputyHeld, h.Comment, item)
}

// DeputyTold is one record of the deputy, stored once per Key: on trial or acting, about an answer to Ask, a retry or
// an idle steward.
type DeputyTold struct {
	Key, Mode, Act, Outcome, Pick, Why string
	Item, Ask, At                      int64
}

// Told says a record of the key is stored.
func (s *Store) Told(ctx context.Context, key string) (bool, error) {
	return isTold(ctx, s.db, key)
}

func isTold(ctx context.Context, q store.Querier, key string) (bool, error) {
	var n int

	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM deputy_told WHERE key = ?`, key).Scan(&n); err != nil {
		return false, fmt.Errorf("deputy told %s: %w", key, err)
	}

	return n > 0, nil
}

// TakenKey is the key of the record that the user answers the ask, which keeps the deputy off it.
func TakenKey(ask int64) string { return fmt.Sprintf("ask:%d:mine", ask) }

// TakeAsk keeps an issue's open ask for the user: the deputy neither judges nor answers it, and the verdict of a run
// already going answers nothing. A second take changes nothing.
func (s *Store) TakeAsk(ctx context.Context, ask int64) error {
	return s.change(ctx, func(t *txn) error {
		item, _, conversation, err := bus.QuestionRow(ctx, t.Tx, ask)

		switch {
		case errors.Is(err, store.ErrNotFound):
			return fmt.Errorf("%w %d", ErrNoAsk, ask)
		case err != nil:
			return fmt.Errorf("take of ask %d: %w", ask, err)
		case conversation != bus.ConversationOpen:
			return fmt.Errorf("%w: ask %d is answered", ErrState, ask)
		}

		kind, _, err := t.kindState(ctx, item)
		if err != nil {
			return err
		}

		if kind != KindIssue {
			return invalid("ask %d is of %s #%d, which the deputy never answers", ask, kind, item)
		}

		level, err := deputyLevel(ctx, t)
		if err != nil {
			return err
		}

		mode := ToldTrial
		if level.Chosen {
			mode = ToldAct
		}

		_, err = t.tell(ctx, &DeputyTold{Key: TakenKey(ask), Mode: mode, Act: ToldAnswer, Outcome: ToldLeft, Item: item, Ask: ask,
			Why: WhyTaken})

		return err
	})
}

// TakenAsks are those of the asks the user answers himself.
func (s *Store) TakenAsks(ctx context.Context, asks []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(asks))
	if len(asks) == 0 {
		return out, nil
	}

	keys := make([]any, 0, len(asks))
	for _, id := range asks {
		keys = append(keys, TakenKey(id))
	}

	scan := func(r store.Scanner) (id int64, err error) {
		err = r.Scan(&id)

		return id, err
	}

	rows, err := store.All(ctx, s.readDB(), scan,
		`SELECT ask FROM deputy_told WHERE key IN (`+marks(len(keys))+`)`, keys...)
	if err != nil {
		return nil, fmt.Errorf("asks the user took: %w", err)
	}

	for _, id := range rows {
		out[id] = true
	}

	return out, nil
}

// Tell stores d; false when its key is stored already.
func (s *Store) Tell(ctx context.Context, d *DeputyTold) (told bool, err error) {
	err = s.change(ctx, func(t *txn) error {
		told, err = t.tell(ctx, d)

		return err
	})

	return told, err
}

func (t *txn) tell(ctx context.Context, d *DeputyTold) (bool, error) {
	res, err := t.ExecContext(ctx, `INSERT INTO deputy_told (key, mode, item, ask, act, outcome, pick, why, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (key) DO NOTHING`,
		d.Key, d.Mode, d.Item, d.Ask, d.Act, d.Outcome, d.Pick, d.Why, t.at)
	if err != nil {
		return false, fmt.Errorf("deputy told %s: %w", d.Key, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("deputy told %s: %w", d.Key, err)
	}

	return n > 0, nil
}

// DeputyRetried is when the deputy last retried the item, 0 for never.
func (s *Store) DeputyRetried(ctx context.Context, item int64) (at int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT coalesce(max(at), 0) FROM deputy_told WHERE item = ? AND act = ? AND outcome = ?`,
		item, ToldRetry, ToldDid).Scan(&at)
	if err != nil {
		return 0, fmt.Errorf("deputy retries of #%d: %w", item, err)
	}

	return at, nil
}

// RetryDeputy stores the deputy's retry d of a working issue's stalled step and drops what keeps the step from running;
// false when the key is stored already.
func (s *Store) RetryDeputy(ctx context.Context, step string, d *DeputyTold) (told bool, err error) {
	err = s.change(ctx, func(t *txn) error {
		l, lerr := deputyLevel(ctx, t)
		if lerr != nil {
			return lerr
		}

		if !l.Chosen || l.Level < 1 {
			return fmt.Errorf("%w: the deputy retries nothing at this level", ErrDeputy)
		}

		if serr := t.stalled(ctx, d.Item); serr != nil {
			return serr
		}

		if herr := deputyFree(ctx, t, d.Item); herr != nil {
			return herr
		}

		if told, err = t.tell(ctx, d); err != nil || !told || step != StepChecks {
			return err
		}

		return t.dropFailedReplay(ctx, d.Item)
	})

	return told, err
}

// stalled refuses an item that is no working issue or has an open step.
func (t *txn) stalled(ctx context.Context, id int64) error {
	kind, state, err := t.kindState(ctx, id)
	if err != nil {
		return err
	}

	var open int

	if err = t.QueryRowContext(ctx, `SELECT count(*) FROM item_step WHERE item = ? AND ended = 0`, id).Scan(&open); err != nil {
		return fmt.Errorf("open steps of #%d: %w", id, err)
	}

	if kind != KindIssue || state != StateWorking || open > 0 {
		return fmt.Errorf("%w: %s #%d is %s with %d open steps", ErrState, kind, id, state, open)
	}

	return nil
}

// DeputyOffer is an option of an ask an approver may pick.
type DeputyOffer struct {
	Key    string `json:"key"`
	Action string `json:"action"`
}

// DeputyFact is one thing an approver rests its verdict on, and the path it read it at.
type DeputyFact struct {
	Path string `json:"path"`
	Fact string `json:"fact"`
}

// DeputyVerdict is one run of an approver on an ask at the Tree and the Card version it read, Panel how many approvers the
// ask takes; Ended is 0 while it runs.
type DeputyVerdict struct {
	VerdictEnd

	ID, Item, Ask, Card int64
	Approver            string
	Level, Panel        int
	Mode, Tree          string
	Offers              []DeputyOffer
	Started, Ended      int64
}

// VerdictEnd is what a run ended with: the option it took, Note the text of a reply, Why patrol's reason to end it unsure.
type VerdictEnd struct {
	Result, Pick, Action, Note, Decides, Reason, Why string
	Facts                                            []DeputyFact
	Tokens                                           int64
	Model                                            string
}

// callVerdict is a run as the payload of its expert call carries it to the feed.
type callVerdict struct {
	Hidden  bool   `json:"hidden"`
	Closed  bool   `json:"closed"`
	Result  string `json:"result"`
	Pick    string `json:"pick"`
	Note    string `json:"note"`
	Reason  string `json:"reason"`
	Why     string `json:"why"`
	Decides string `json:"decides"`
}

// errVerdictOpen rolls back the rows of an ask that one of its approvers has already or that needs none.
var errVerdictOpen = errors.New("the approver has a verdict on this version")

// OpenVerdicts opens the rows of an open ask's approvers, all or none; none when one is stored already, the ask has an
// answer or the user took it.
func (s *Store) OpenVerdicts(ctx context.Context, rows []DeputyVerdict) (opened []DeputyVerdict, err error) {
	err = s.change(ctx, func(t *txn) error {
		opened = slices.Clone(rows)

		for k := range opened {
			if oerr := t.openVerdict(ctx, &opened[k]); oerr != nil {
				return oerr
			}
		}

		return nil
	})
	if errors.Is(err, errVerdictOpen) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return opened, nil
}

func (t *txn) openVerdict(ctx context.Context, v *DeputyVerdict) error {
	_, _, conversation, err := bus.QuestionRow(ctx, t.Tx, v.Ask)
	if err != nil {
		return fmt.Errorf("verdict on ask %d: %w", v.Ask, err)
	}

	taken, err := isTold(ctx, t, TakenKey(v.Ask))
	if err != nil {
		return err
	}

	if taken || conversation != bus.ConversationOpen {
		return errVerdictOpen
	}

	offers, err := json.Marshal(append([]DeputyOffer{}, v.Offers...))
	if err != nil {
		return fmt.Errorf("offers of ask %d: %w", v.Ask, err)
	}

	res, err := t.ExecContext(ctx, `INSERT INTO deputy_verdict (item, ask, approver, level, panel, mode, tree, card, offers, started)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (ask, approver, tree, card) DO NOTHING`,
		v.Item, v.Ask, v.Approver, v.Level, max(v.Panel, 1), v.Mode, v.Tree, v.Card, string(offers), t.at)
	if err != nil {
		return fmt.Errorf("verdict on ask %d: %w", v.Ask, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("verdict on ask %d: %w", v.Ask, err)
	}

	if n == 0 {
		return errVerdictOpen
	}

	v.Started = t.at

	if v.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("verdict on ask %d: %w", v.Ask, err)
	}

	return nil
}

// EndVerdict stores what the open run id ended with and compares it with the user's answer; false when it had ended.
func (s *Store) EndVerdict(ctx context.Context, id int64, end *VerdictEnd) (ended bool, err error) {
	facts, err := json.Marshal(append([]DeputyFact{}, end.Facts...))
	if err != nil {
		return false, fmt.Errorf("facts of verdict %d: %w", id, err)
	}

	err = s.change(ctx, func(t *txn) error {
		var ask int64

		uerr := t.QueryRowContext(ctx, `UPDATE deputy_verdict SET result = ?, pick = ?, action = ?, note = ?, decides = ?,
			reason = ?, facts = ?, tokens = ?, model = ?, end_why = ?, ended = ? WHERE id = ? AND ended = 0 RETURNING ask`,
			end.Result, end.Pick, end.Action, end.Note, end.Decides, end.Reason, string(facts), end.Tokens, end.Model, end.Why,
			t.at, id).Scan(&ask)
		if errors.Is(uerr, sql.ErrNoRows) {
			return nil
		}

		if uerr != nil {
			return fmt.Errorf("end of verdict %d: %w", id, uerr)
		}

		ended = true

		return compareVerdicts(ctx, t.Tx, ask)
	})

	return ended && err == nil, err
}

// FreeVerdict deletes the open row of a run that never started, so a later pass opens it again.
func (s *Store) FreeVerdict(ctx context.Context, id int64) error {
	return s.change(ctx, func(t *txn) error {
		var (
			item, ask int64
			approver  string
		)

		err := t.QueryRowContext(ctx, `DELETE FROM deputy_verdict WHERE id = ? AND ended = 0 RETURNING item, ask, approver`,
			id).Scan(&item, &ask, &approver)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("free verdict %d: %w", id, err)
		}

		return t.log(ctx, EventDeputyVerdict, AuthorDeputy, item, 0, map[string]any{"ask": ask, "approver": approver, "state": "freed"})
	})
}

// Verdicts are the runs on the ask, oldest first.
func (s *Store) Verdicts(ctx context.Context, ask int64) ([]DeputyVerdict, error) {
	return verdicts(ctx, s.db, `ask = ?`, ask)
}

// OpenRuns are the runs that have not ended, oldest first.
func (s *Store) OpenRuns(ctx context.Context) ([]DeputyVerdict, error) {
	return verdicts(ctx, s.db, `ended = 0`)
}

func verdicts(ctx context.Context, q store.Querier, where string, args ...any) ([]DeputyVerdict, error) {
	return store.All(ctx, q, func(r store.Scanner) (v DeputyVerdict, err error) {
		var offers, facts string

		serr := r.Scan(&v.ID, &v.Item, &v.Ask, &v.Approver, &v.Level, &v.Panel, &v.Mode, &v.Tree, &v.Card, &offers, &v.Result,
			&v.Pick, &v.Action, &v.Note, &v.Decides, &v.Reason, &facts, &v.Tokens, &v.Model, &v.Why, &v.Started, &v.Ended)
		if serr != nil {
			return v, serr
		}

		return v, errors.Join(json.Unmarshal([]byte(offers), &v.Offers), json.Unmarshal([]byte(facts), &v.Facts))
	}, `SELECT id, item, ask, approver, level, panel, mode, tree, card, offers, result, pick, action, note, decides, reason,
		facts, tokens, model, end_why, started, ended FROM deputy_verdict WHERE `+where+` ORDER BY id`, args...)
}

// NoteDeputyAnswer sets the user's answer of the event e beside the verdicts on its ask and compares them; an answer of
// the deputy is not compared. It writes through q.
func NoteDeputyAnswer(ctx context.Context, q store.Querier, e *journal.Event) error {
	if e.Kind != EventAnswered || e.Actor != AuthorUser {
		return nil
	}

	var said struct {
		Ask    int64  `json:"ask"`
		Key    string `json:"key"`
		Action string `json:"action"`
	}

	if err := json.Unmarshal(e.Payload, &said); err != nil {
		return fmt.Errorf("answer of event %d: %w", e.Seq, err)
	}

	_, err := q.ExecContext(ctx, `UPDATE deputy_verdict SET answer_key = ?, answer_action = ?, answered_at = ?
		WHERE ask = ? AND answered_at = 0`, said.Key, said.Action, e.At, said.Ask)
	if err != nil {
		return fmt.Errorf("answer beside the verdicts on ask %d: %w", said.Ask, err)
	}

	return compareVerdicts(ctx, q, said.Ask)
}

// compareVerdicts marks each ended verdict on an answered ask once: whether it matched the answer, two lands being one
// answer, and whether it came after it.
func compareVerdicts(ctx context.Context, q store.Querier, ask int64) error {
	_, err := q.ExecContext(ctx, `UPDATE deputy_verdict SET
		matched = result = 'passed' AND (pick = answer_key OR action = 'land' AND answer_action = 'land'), late = ended > answered_at
		WHERE ask = ? AND ended > 0 AND answered_at > 0 AND matched < 0`, ask)
	if err != nil {
		return fmt.Errorf("compare the verdicts on ask %d: %w", ask, err)
	}

	return nil
}

func deputyMay(ctx context.Context, t *txn, a *DeputyAnswer, o *Option) error {
	l, err := deputyLevel(ctx, t)

	switch {
	case err != nil:
		return err
	case !l.Chosen:
		return fmt.Errorf("%w: the deputy is on trial", ErrDeputy)
	case l.Level == 0:
		return fmt.Errorf("%w: the deputy is off", ErrDeputy)
	case a.Level < 1 || a.Level > l.Level:
		return fmt.Errorf("%w: it takes level %d, the deputy is at %d", ErrDeputy, a.Level, l.Level)
	case !slices.Contains([]string{ActLand, ActApprove, ActRework, ActReply, ActContinue}, o.Action):
		return fmt.Errorf("%w: %s", ErrDeputy, o.Action)
	case o.Action == ActLand && a.Tree == "":
		return fmt.Errorf("%w: its land names no tree", ErrDeputy)
	}

	return nil
}

// AnsweredBy says who answered: `user`, `deputy, on guard's verdict` or `deputy, by rule`.
func (a *Ask) AnsweredBy() string {
	if a.By != AuthorDeputy {
		return AuthorUser
	}

	return AuthorDeputy + ", " + a.grounds(func(id string) string { return id })
}

// Grounds are what the deputy's answer rests on, approvers named by nick, `by rule`, or "" for the user's.
func (a *Ask) Grounds() string {
	return a.grounds(func(id string) string { return cmp.Or(agents.Of(id).Nick, id) })
}

func (a *Ask) grounds(name func(string) string) string {
	if a.By != AuthorDeputy {
		return ""
	}

	if len(a.Basis) == 0 || slices.Contains(a.Basis, BasisRule) {
		return "by rule"
	}

	names := make([]string, 0, len(a.Basis))
	for _, b := range a.Basis {
		names = append(names, name(b)+"'s")
	}

	verdict := " verdict"
	if len(names) > 1 {
		verdict = " verdicts"
	}

	return "on " + strings.Join(names, " and ") + verdict
}

// answerOf is an answer as an ask stores it, by its author by; check, when set, refuses it in the answer's transaction.
type answerOf struct {
	by, key, text, tree string
	basis               []string
	fixed, accepted     []contract.Finding
	files               []Files
	check               func(ctx context.Context, t *txn, o *Option) error
}

func (a *answerOf) allowed(ctx context.Context, t *txn, o *Option) error {
	if a.check == nil {
		return nil
	}

	return a.check(ctx, t, o)
}

// event is the payload the answer's event carries.
func (a *answerOf) event(askID int64, action string) map[string]any {
	out := map[string]any{keyAsk: askID, "key": a.key, "action": action}
	if len(a.basis) > 0 {
		out[keyBasis] = a.basis
	}

	return out
}

// replyAnswer writes the answer as a read reply to the item's leader, which the flow acts on through handBack.
func (t *txn) replyAnswer(ctx context.Context, item, askID int64, o *Option, a *answerOf, text string) error {
	kind, _, err := t.kindState(ctx, item)
	if err != nil {
		return err
	}

	body := o.Label
	if text != "" {
		body += ": " + text
	}

	said := map[string]any{keyText: text}
	if a.tree != "" {
		said["tree"] = a.tree
	}

	if len(a.basis) > 0 {
		said[keyBasis] = a.basis
	}

	payload, err := json.Marshal(said)
	if err != nil {
		return fmt.Errorf("reply payload: %w", err)
	}

	_, err = bus.Reply(ctx, t.Tx, &bus.ReplyRow{At: t.at, Channel: bus.ChannelRun, From: a.by, To: LeaderOf(kind),
		Body: body, Key: o.Key, Item: item, ReplyTo: askID, Payload: string(payload), Transport: bus.TransportRead})

	return err
}

// basisOf is the basis a reply carries, nil for the user's.
func basisOf(r *bus.Thread) []string {
	var carried struct {
		Basis []string `json:"basis"`
	}

	if err := json.Unmarshal([]byte(r.Payload), &carried); err != nil {
		return nil
	}

	return carried.Basis
}
