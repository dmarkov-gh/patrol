package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/journal"
	"patrol/internal/store"
)

// The outcomes of a DeputyDialogue.
const (
	OutcomeOpen      = "open"
	OutcomeLanded    = "landed"
	OutcomeReworked  = "reworked"
	OutcomeOtherwise = "otherwise" // the user answered against the verdicts or the pick by rule
	OutcomeClosed    = "closed"    // the ask or its issue closed with none of the others
)

// spendDays is how many local days, today included, a level's spend is averaged over.
const spendDays = 7

// DeputyRead is a run as the page may show it: while Shown is false its verdict is empty, for the user has not answered.
type DeputyRead struct {
	DeputyVerdict

	Shown, Matched bool
}

// DeputyDialogue is what the deputy did on one ask: the runs it asked, its newest Told record and the answer, whose Pick
// and Label are empty while the ask is open. Closed is an ask that ended with no answer.
type DeputyDialogue struct {
	Ask, Item, At, Asked, Answered       int64
	Title, Step, Question                string
	Runs                                 []DeputyRead
	Told                                 *DeputyTold
	By, Grounds, Pick, Label, AnswerText string
	Closed                               bool
	Tokens                               int64
	Outcome                              string
	options                              []Option
	action                               string
}

// LabelOf is the label of the ask's option key, "" for none.
func (d *DeputyDialogue) LabelOf(key string) string { return d.option(key).Label }

// JudgedAnew says an approver was asked after the deputy's record, which its verdict replaces.
func (d *DeputyDialogue) JudgedAnew() bool {
	return d.Told != nil && slices.ContainsFunc(d.Runs, func(r DeputyRead) bool { return r.Started > d.Told.At })
}

func (d *DeputyDialogue) option(key string) Option {
	if k := slices.IndexFunc(d.options, func(o Option) bool { return o.Key == key }); k >= 0 {
		return d.options[k]
	}

	return Option{}
}

// deputyItem is what the deputy's rows show of an item.
type deputyItem struct {
	id      int64
	title   string
	state   State
	attempt int
}

func idArgs(ids []int64) []any {
	out := make([]any, len(ids))
	for k, id := range ids {
		out[k] = id
	}

	return out
}

func (s *Store) deputyItems(ctx context.Context, ids []int64) (map[int64]deputyItem, error) {
	rows, err := store.All(ctx, s.readDB(), func(r store.Scanner) (i deputyItem, err error) {
		return i, r.Scan(&i.id, &i.title, &i.state, &i.attempt)
	}, `SELECT id, title, state, attempt FROM item WHERE id IN (`+marks(len(ids))+`)`, idArgs(ids)...)
	if err != nil {
		return nil, fmt.Errorf("the deputy's issues: %w", err)
	}

	out := make(map[int64]deputyItem, len(rows))
	for _, i := range rows {
		out[i.id] = i
	}

	return out, nil
}

// Titles are the titles of the items by id.
func (s *Store) Titles(ctx context.Context, ids []int64) (map[int64]string, error) {
	items, err := s.deputyItems(ctx, ids)
	out := make(map[int64]string, len(items))

	for id, i := range items {
		out[id] = i.title
	}

	return out, err
}

// asksOf are the asks of the items by ask id.
func (s *Store) asksOf(ctx context.Context, items []int64) (map[int64]Ask, error) {
	out := map[int64]Ask{}

	for _, id := range items {
		asks, err := s.Asks(ctx, id)
		if err != nil {
			return nil, err
		}

		for k := range asks {
			out[asks[k].ID] = asks[k]
		}
	}

	return out, nil
}

type stepAt struct {
	id      int64
	step    string
	attempt int
}

func (s *Store) stepsAt(ctx context.Context, ids []int64) (map[int64]stepAt, error) {
	rows, err := store.All(ctx, s.readDB(), func(r store.Scanner) (x stepAt, err error) {
		return x, r.Scan(&x.id, &x.step, &x.attempt)
	}, `SELECT id, step, attempt FROM item_step WHERE id IN (`+marks(len(ids))+`)`, idArgs(ids)...)
	if err != nil {
		return nil, fmt.Errorf("the steps of the deputy's asks: %w", err)
	}

	out := make(map[int64]stepAt, len(rows))
	for _, x := range rows {
		out[x.id] = x
	}

	return out, nil
}

// DeputyDialogues are the newest limit asks the deputy judged or told of, newest first.
func (s *Store) DeputyDialogues(ctx context.Context, limit int) ([]DeputyDialogue, error) {
	out, err := store.All(ctx, s.readDB(), scanDialogue, `SELECT ask, item, max(at) FROM (SELECT ask, item, started AS at FROM deputy_verdict
			UNION ALL SELECT ask, item, at FROM deputy_told WHERE ask > 0)
		GROUP BY ask ORDER BY max(at) DESC, ask DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("the deputy's dialogues: %w", err)
	}

	if err := s.fillDialogues(ctx, out); err != nil {
		return nil, err
	}

	return out, nil
}

// scanDialogue scans the ask, its item and its time; fillDialogues reads the rest.
func scanDialogue(r store.Scanner) (d DeputyDialogue, err error) {
	return d, r.Scan(&d.Ask, &d.Item, &d.At)
}

// fillDialogues reads the ask, the runs, the newest record and the outcome of each of the rows.
func (s *Store) fillDialogues(ctx context.Context, out []DeputyDialogue) error {
	ids, items := make([]int64, len(out)), map[int64]bool{}
	for k := range out {
		ids[k], items[out[k].Item] = out[k].Ask, true
	}

	itemIDs := slices.Sorted(maps.Keys(items))

	of, err := s.deputyItems(ctx, itemIDs)
	if err != nil {
		return err
	}

	asks, err := s.asksOf(ctx, itemIDs)
	if err != nil {
		return err
	}

	var byDeputy, stepIDs []int64

	for _, id := range ids {
		a := asks[id]
		stepIDs = append(stepIDs, a.Step)

		if a.By == AuthorDeputy {
			byDeputy = append(byDeputy, id)
		}
	}

	steps, err := s.stepsAt(ctx, stepIDs)
	if err != nil {
		return err
	}

	runs, err := s.deputyReads(ctx, ids, byDeputy)
	if err != nil {
		return err
	}

	told, err := s.toldOf(ctx, ids)
	if err != nil {
		return err
	}

	for k := range out {
		d := &out[k]
		a, i := asks[d.Ask], of[d.Item]
		step := steps[a.Step]

		d.Title, d.Step, d.Question, d.Asked, d.options = i.title, step.step, a.Question, a.At, a.Options
		d.Runs = runs[d.Ask]

		if t, ok := told[d.Ask]; ok {
			d.Told = &t.DeputyTold
		}

		for r := range d.Runs {
			d.Tokens += d.Runs[r].Tokens
		}

		d.answered(&a)
		d.Outcome = d.ended(i, step.attempt)
	}

	return nil
}

func (d *DeputyDialogue) answered(a *Ask) {
	if a.Answered == 0 {
		return
	}

	d.Answered = a.Answered

	if d.Closed = a.AnswerKey == bus.AnswerClosed; d.Closed {
		return
	}

	d.By, d.Grounds, d.Pick, d.AnswerText = a.By, a.Grounds(), a.AnswerKey, a.AnswerText
	d.Label, d.action = d.LabelOf(a.AnswerKey), d.option(a.AnswerKey).Action

	if d.By == "" {
		d.By = AuthorUser
	}
}

func (d *DeputyDialogue) ended(i deputyItem, attempt int) string {
	switch {
	case d.otherwise():
		return OutcomeOtherwise
	case d.action == ActReply || d.action == ActRework:
		return OutcomeReworked
	case i.state == StateLanded || i.state == StateDone:
		return OutcomeLanded
	case d.Answered != 0 && attempt > 0 && i.attempt > attempt:
		return OutcomeReworked
	case d.Closed || settled(i.state):
		return OutcomeClosed
	}

	return OutcomeOpen
}

// otherwise says the user's answer is none of the options the approvers passed, or not the one the rule would take; two
// lands are one answer.
func (d *DeputyDialogue) otherwise() bool {
	if d.By != AuthorUser {
		return false
	}

	passed, matched := false, false

	for k := range d.Runs {
		passed = passed || d.Runs[k].Result == "passed"
		matched = matched || d.Runs[k].Matched
	}

	if passed {
		return !matched
	}

	if d.Told == nil || d.Told.Outcome != ToldWould || d.Told.Pick == d.Pick {
		return false
	}

	return d.action != ActLand || d.option(d.Told.Pick).Action != ActLand
}

// deputyReads are the runs on the asks by ask, oldest first; a verdict is read only once the user has answered its ask
// or the ask is among byDeputy, which the deputy answered.
func (s *Store) deputyReads(ctx context.Context, asks, byDeputy []int64) (map[int64][]DeputyRead, error) {
	rows, err := store.All(ctx, s.readDB(), func(r store.Scanner) (v DeputyRead, err error) {
		var facts string

		serr := r.Scan(&v.ID, &v.Item, &v.Ask, &v.Approver, &v.Level, &v.Mode, &v.Tokens, &v.Model, &v.Started, &v.Ended, &v.Shown,
			&v.Matched, &v.Result, &v.Pick, &v.Action, &v.Note, &v.Decides, &v.Reason, &v.Why, &facts)
		if serr != nil {
			return v, serr
		}

		return v, json.Unmarshal([]byte(facts), &v.Facts)
	}, `WITH may AS (SELECT id, ended > 0 AND (answered_at > 0 OR ask IN (`+marks(len(byDeputy))+`)) AS shown FROM deputy_verdict)
		SELECT v.id, item, ask, approver, level, mode, tokens, model, started, ended, shown, iif(shown, matched = 1, 0),
			iif(shown, result, ''), iif(shown, pick, ''), iif(shown, action, ''), iif(shown, note, ''), iif(shown, decides, ''),
			iif(shown, reason, ''), iif(shown, end_why, ''), iif(shown, facts, '[]')
		FROM deputy_verdict v JOIN may ON may.id = v.id
		WHERE ask IN (`+marks(len(asks))+`) ORDER BY v.id`, append(idArgs(byDeputy), idArgs(asks)...)...)
	if err != nil {
		return nil, fmt.Errorf("the approvers' runs: %w", err)
	}

	out := map[int64][]DeputyRead{}
	for k := range rows {
		out[rows[k].Ask] = append(out[rows[k].Ask], rows[k])
	}

	return out, nil
}

// callVerdicts puts on each of the deputy's calls, under `verdict`, its ended run as deputyReads shows it.
func (s *Store) callVerdicts(ctx context.Context, calls []journal.Event) error {
	items := map[int64]bool{}

	for k := range calls {
		if calls[k].Actor == AuthorDeputy {
			items[calls[k].Item] = true
		}
	}

	if len(items) == 0 {
		return nil
	}

	asks, err := s.asksOf(ctx, slices.Sorted(maps.Keys(items)))
	if err != nil {
		return err
	}

	var byDeputy []int64

	for id := range asks {
		if asks[id].By == AuthorDeputy {
			byDeputy = append(byDeputy, id)
		}
	}

	reads, err := s.deputyReads(ctx, slices.Sorted(maps.Keys(asks)), byDeputy)
	if err != nil {
		return err
	}

	// A call is its run's by the session `ask:<approver>:<row id>` and the item.
	type run struct {
		session string
		item    int64
	}

	ended := map[run]DeputyRead{}

	for _, runs := range reads {
		for k := range runs {
			if v := &runs[k]; v.Ended != 0 {
				ended[run{fmt.Sprintf("ask:%s:%d", v.Approver, v.ID), v.Item}] = *v
			}
		}
	}

	for k := range calls {
		v, ok := ended[run{calls[k].Session, calls[k].Item}]
		if !ok || calls[k].Actor != AuthorDeputy {
			continue
		}

		var m map[string]any
		if uerr := json.Unmarshal(calls[k].Payload, &m); uerr != nil {
			return fmt.Errorf("call of event %d: %w", calls[k].Seq, uerr)
		}

		m["verdict"] = callVerdict{Hidden: !v.Shown, Result: v.Result, Pick: v.Pick, Note: v.Note, Reason: v.Reason,
			Why: v.Why, Decides: v.Decides, Closed: asks[v.Ask].AnswerKey == bus.AnswerClosed}

		if calls[k].Payload, err = json.Marshal(m); err != nil {
			return fmt.Errorf("call of event %d: %w", calls[k].Seq, err)
		}
	}

	return nil
}

// DeputyToldRow is a stored record of the deputy with its item's Title; its Why is the reason alone.
type DeputyToldRow struct {
	DeputyTold

	ID    int64
	Title string
}

const toldQuery = `SELECT t.id, t.key, t.mode, t.item, t.ask, t.act, t.outcome, t.pick, t.why, t.at, i.title
	FROM deputy_told t JOIN item i ON i.id = t.item `

func scanTold(r store.Scanner) (t DeputyToldRow, err error) {
	err = r.Scan(&t.ID, &t.Key, &t.Mode, &t.Item, &t.Ask, &t.Act, &t.Outcome, &t.Pick, &t.Why, &t.At, &t.Title)
	t.Why = ToldWhy(t.Why)

	return t, err
}

// ToldWhy is the first line of why without the words of the refusal it came from.
func ToldWhy(why string) string {
	why, _, _ = strings.Cut(strings.TrimSpace(why), "\n")

	for _, refused := range []error{ErrDeputyHeld, ErrDeputy} {
		why = strings.TrimPrefix(why, refused.Error()+": ")
	}

	return why
}

// toldOf is the newest record of each of the asks.
func (s *Store) toldOf(ctx context.Context, asks []int64) (map[int64]DeputyToldRow, error) {
	rows, err := store.All(ctx, s.readDB(), scanTold, toldQuery+`WHERE t.ask IN (`+marks(len(asks))+`) ORDER BY t.id`, idArgs(asks)...)
	if err != nil {
		return nil, fmt.Errorf("the deputy's records: %w", err)
	}

	out := make(map[int64]DeputyToldRow, len(rows))
	for k := range rows {
		out[rows[k].Ask] = rows[k]
	}

	return out, nil
}

// DeputyToldRows are the newest limit records with no ask, newest first.
func (s *Store) DeputyToldRows(ctx context.Context, limit int) ([]DeputyToldRow, error) {
	rows, err := store.All(ctx, s.readDB(), scanTold, toldQuery+`WHERE t.ask = 0 ORDER BY t.at DESC, t.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("the deputy's records: %w", err)
	}

	return rows, nil
}

// DeputyLeft is a record of what the deputy left to the user and still waits for them: an open ask by its Step and
// Question, or a stall or idle that stands.
type DeputyLeft struct {
	DeputyToldRow

	Step, Question string
}

// DeputyLeft are the records whose ask, or what they tell of an item, still waits for the user, newest first.
func (s *Store) DeputyLeft(ctx context.Context) ([]DeputyLeft, error) {
	open := OpenStates()

	args := make([]any, 0, len(open)+2) //nolint:mnd // the two states below

	for _, st := range open {
		args = append(args, st)
	}

	args = append(args, StateNew, StateWorking)

	// A run after the record says the ask is judged anew; a stall and a `needs you` stand until the issue's next step.
	rows, err := store.All(ctx, s.readDB(), scanTold, toldQuery+`WHERE i.state IN (`+marks(len(open))+`)
		AND NOT EXISTS (SELECT 1 FROM deputy_verdict v WHERE v.item = t.item AND v.ask = t.ask AND v.started > t.at)
		AND CASE WHEN t.ask > 0 OR t.key LIKE '`+toldComment+`%' THEN 1
			WHEN t.key LIKE 'new:%' THEN i.state = ?
			ELSE i.state = ? AND NOT EXISTS (SELECT 1 FROM item_step p WHERE p.item = t.item AND p.started >= t.at) END
		ORDER BY t.at DESC, t.id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("what the deputy left: %w", err)
	}

	if rows, err = s.unansweredTold(ctx, rows); err != nil {
		return nil, err
	}

	rows = newestTold(rows)

	items := map[int64]bool{}

	for k := range rows {
		if rows[k].Ask != 0 {
			items[rows[k].Item] = true
		}
	}

	asks, err := s.asksOf(ctx, slices.Sorted(maps.Keys(items)))
	if err != nil {
		return nil, err
	}

	var (
		out     []DeputyLeft
		stepIDs []int64
	)

	for k := range rows {
		a, ok := asks[rows[k].Ask]
		if rows[k].Ask != 0 && (!ok || a.Answered != 0) {
			continue
		}

		out, stepIDs = append(out, DeputyLeft{DeputyToldRow: rows[k], Question: a.Question}), append(stepIDs, a.Step)
	}

	steps, err := s.stepsAt(ctx, stepIDs)

	for k := range out {
		out[k].Step = steps[stepIDs[k]].step
	}

	return out, err
}

// toldComment starts the key of a record about a comment, before the comment's id.
const toldComment = "comment:"

// heldComment is the id of the comment a record is about or holds its ask for, "" for none.
func heldComment(t *DeputyToldRow) string {
	rest, about := strings.CutPrefix(t.Key, toldComment)
	if !about && t.Outcome == ToldHeld {
		_, rest, about = strings.Cut(t.Key, ":comment")
	}

	if !about {
		return ""
	}

	id, _, _ := strings.Cut(rest, ":")

	return id
}

// unansweredTold drops of the rows those about a comment that has its answer.
func (s *Store) unansweredTold(ctx context.Context, rows []DeputyToldRow) ([]DeputyToldRow, error) {
	open := map[string]bool{}

	for k := range rows {
		if heldComment(&rows[k]) == "" {
			continue
		}

		cs, err := s.Comments(ctx, rows[k].Item)
		if err != nil {
			return nil, err
		}

		for _, c := range Unanswered(cs) {
			open[strconv.FormatInt(c.ID, 10)] = true
		}
	}

	return slices.DeleteFunc(rows, func(t DeputyToldRow) bool {
		id := heldComment(&t)

		return id != "" && !open[id]
	}), nil
}

// newestTold keeps of the rows, newest first, the newest per subject, `ask:ID`, `stall:ITEM` and the like, when it leaves
// or holds.
func newestTold(rows []DeputyToldRow) []DeputyToldRow {
	seen := map[string]bool{}

	return slices.DeleteFunc(rows, func(t DeputyToldRow) bool {
		kind, rest, _ := strings.Cut(t.Key, ":")
		id, _, _ := strings.Cut(rest, ":")
		subject := kind + ":" + id
		older := seen[subject]
		seen[subject] = true

		return older || t.Outcome != ToldLeft && t.Outcome != ToldHeld
	})
}

// DeputySpend is the tokens of the runs ended today and, by level from 1, what a day of the level costs.
type DeputySpend struct {
	Today  int64
	Levels []LevelSpend
}

// LevelSpend is the tokens a day of a level and those below it cost; Measured is false when no run ended at them.
type LevelSpend struct {
	Tokens   int64
	Measured bool
}

// DeputySpend averages each level over the days of the last spendDays that measured it: a day of trial runs measures
// every level, any other day the levels its runs took.
func (s *Store) DeputySpend(ctx context.Context, now time.Time) (DeputySpend, error) {
	out := DeputySpend{Levels: make([]LevelSpend, DeputyLevelMax)}
	midnight := func(t time.Time, back int) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day()-back, 0, 0, 0, 0, now.Location())
	}

	type run struct {
		level         int
		mode          string
		tokens, ended int64
	}

	runs, err := store.All(ctx, s.readDB(), func(r store.Scanner) (x run, err error) {
		return x, r.Scan(&x.level, &x.mode, &x.tokens, &x.ended)
	}, `SELECT level, mode, tokens, ended FROM deputy_verdict WHERE ended >= ?`, midnight(now, spendDays-1).Unix())
	if err != nil {
		return out, errors.Join(errors.New("the deputy's tokens"), err)
	}

	reach := map[time.Time]int{}

	for _, x := range runs {
		day := midnight(time.Unix(x.ended, 0).In(now.Location()), 0)
		if day.Equal(midnight(now, 0)) {
			out.Today += x.tokens
		}

		if x.mode == ToldTrial {
			x.level = DeputyLevelMax
		}

		reach[day] = max(reach[day], x.level)
	}

	for k := range out.Levels {
		days := map[time.Time]bool{}

		for day, level := range reach {
			if level > k {
				days[day] = true
			}
		}

		for _, x := range runs {
			if x.level <= k+1 && days[midnight(time.Unix(x.ended, 0).In(now.Location()), 0)] {
				out.Levels[k].Measured = true
				out.Levels[k].Tokens += x.tokens
			}
		}

		if out.Levels[k].Measured {
			out.Levels[k].Tokens /= int64(len(days))
		}
	}

	return out, nil
}
