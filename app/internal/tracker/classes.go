package tracker

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/store"
)

// EventFindingClass journals a finding class that changed its state.
const EventFindingClass = "issues.classes"

const (
	// ClassSends is how many messages one class may take.
	ClassSends = 3
	// ClassTexts is how many findings of a class its message shows.
	ClassTexts = 5

	// classHits is how many ungrouped findings one message lists.
	classHits  = 200
	classAgent = "supervisor"

	kindRule  = "rule"
	kindCheck = "check"
	kindTest  = "test"
	kindNamed = "named"

	// checkSaid is the check name of what the designer named in its answer's rules.
	checkSaid = "rules"
	checkUX   = "ux"

	classHour   = 3600
	classWindow = 14 * 24 * classHour
	classKeep   = 2 * classWindow
	// classEvery is an hour short of a week, as the daily pass drifts.
	classEvery = 7*24*classHour - classHour
	mergeDepth = 20
)

// FindingHit is one finding of an issue's step; Class is 0 while nobody grouped it.
type FindingHit struct {
	ID, Item, Step, Class int64
	Source, Check, Text   string
	Severity              contract.Severity
	At                    int64

	message int64
}

// DueClass is a class to send with its newest findings.
type DueClass struct {
	FindingClass

	Hits []FindingHit
}

// ClassBatch is what one message to supervisor holds: the due classes, the named ones and the ungrouped findings, Left
// of which did not fit.
type ClassBatch struct {
	Due   []DueClass
	Named []FindingClass
	Hits  []FindingHit
	Left  int
}

// Empty says there is nothing to send.
func (b *ClassBatch) Empty() bool { return len(b.Due)+len(b.Hits) == 0 }

// ClassAnswer is supervisor's answer on one class: Refs are the ungrouped findings it takes, Title and Body its issue,
// Why the reason to file none.
type ClassAnswer struct {
	Key   string  `json:"key"`
	Name  string  `json:"name,omitempty"`
	Refs  []int64 `json:"refs,omitempty"`
	Title string  `json:"title,omitempty"`
	Body  string  `json:"body,omitempty"`
	Why   string  `json:"why,omitempty"`
}

// foundHit is a finding with the class it names; no key for one that names none.
type foundHit struct {
	FindingHit

	key, kind string
}

// CollectFindings copies the findings of the issues' steps that ended in the last 14 days, counts the classes again and
// drops what is past its keep; failed reads the failed go tests of a stored checks log.
func (s *Store) CollectFindings(ctx context.Context, failed func(log string) []string) error {
	now := s.now().Unix()

	found, err := s.foundSince(ctx, now-classWindow, failed)
	if err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		known, kerr := findingClasses(ctx, t, `1`)
		if kerr != nil {
			return kerr
		}

		byKey := make(map[string]*FindingClass, len(known))
		for k := range known {
			byKey[known[k].Key] = &known[k]
		}

		for k := range found {
			if herr := t.addHit(ctx, byKey, &found[k]); herr != nil {
				return herr
			}
		}

		return t.sweepClasses(ctx)
	})
}

// sweepClasses drops the findings past their keep and the classes left without one, then counts the rest.
func (t *txn) sweepClasses(ctx context.Context) error {
	if _, err := t.ExecContext(ctx, `DELETE FROM finding_hit WHERE at < ?`, t.at-classKeep); err != nil {
		return fmt.Errorf("old findings: %w", err)
	}

	_, err := t.ExecContext(ctx, `DELETE FROM finding_class WHERE state = ? AND count_only = 0
		AND NOT EXISTS (SELECT 1 FROM finding_hit h WHERE h.class = finding_class.id)`, ClassStateCounted)
	if err != nil {
		return fmt.Errorf("empty finding classes: %w", err)
	}

	return t.countClasses(ctx)
}

// countClasses sets each class's issues of the last 14 days.
func (t *txn) countClasses(ctx context.Context) error {
	_, err := t.ExecContext(ctx, `UPDATE finding_class SET issues = c.n, updated = ?
		FROM (SELECT id, (SELECT count(DISTINCT h.item) FROM finding_hit h WHERE h.class = finding_class.id AND h.at >= ?) AS n
			FROM finding_class) c
		WHERE c.id = finding_class.id AND issues != c.n`, t.at, t.at-classWindow)
	if err != nil {
		return fmt.Errorf("count the finding classes: %w", err)
	}

	return nil
}

// foundStep is what an ended step found.
type foundStep struct {
	item, id, ended int64
	step, log       string
	findings        store.JSON[[]contract.Finding]
	rules           store.JSON[[]string]
	flaky, red      store.JSON[[]string]
}

// foundSince are the findings of the issue steps that ended at or after since, of the checks only failures of the
// issue's own.
func (s *Store) foundSince(ctx context.Context, since int64, failed func(log string) []string) ([]foundHit, error) {
	steps, err := store.All(ctx, s.db, func(r store.Scanner) (x foundStep, err error) {
		err = r.Scan(&x.item, &x.id, &x.ended, &x.step, &x.log, &x.findings, &x.rules, &x.flaky, &x.red)

		return x, err
	}, `SELECT s.item, s.id, s.ended, s.step, coalesce(s.output ->> '$.log', ''), coalesce(s.output -> '$.findings', '[]'),
			coalesce(s.output -> '$.rules', '[]'), coalesce(s.output -> '$.flaky', '[]'),
			(SELECT json_group_array(red.value) FROM json_each(s.output, '$.runs') run, json_each(run.value, '$.red') red)
		FROM item_step s JOIN item i ON i.id = s.item
		WHERE i.kind = ? AND s.ended >= ? AND (s.step IN (?, ?, ?)
			OR s.step = ? AND s.result = ? AND coalesce(s.output ->> '$.main_red', '') = '' AND s.output -> '$.batch' IS NULL)
		ORDER BY s.id`, KindIssue, since, StepReview, StepDesign, StepMockup, StepChecks, ResFailed)
	if err != nil {
		return nil, fmt.Errorf("findings of the steps: %w", err)
	}

	var out []foundHit

	for k := range steps {
		if steps[k].step == StepChecks {
			out = append(out, steps[k].tests(failed)...)
		} else {
			out = append(out, steps[k].said()...)
		}
	}

	return out, nil
}

func (x *foundStep) hit(check, text string) FindingHit {
	return FindingHit{Item: x.item, Step: x.id, Source: x.step, Check: check, Text: strings.TrimSpace(text), At: x.ended}
}

// tests are the failed go tests and vitest files of a checks step, without the flaky ones.
func (x *foundStep) tests(failed func(log string) []string) []foundHit {
	names := slices.Concat(failed(x.log), x.red.V)
	slices.Sort(names)

	var out []foundHit

	for _, name := range slices.Compact(names) {
		if !slices.Contains(x.flaky.V, name) {
			out = append(out, foundHit{FindingHit: x.hit(StepChecks, name), key: name, kind: kindTest})
		}
	}

	return out
}

// said are the findings of a review, design or mockup step, one per rule a finding cites, and the rules it names.
func (x *foundStep) said() []foundHit {
	var out []foundHit

	for k := range x.findings.V {
		f := &x.findings.V[k]

		h := x.hit(f.Check, f.Text)
		h.Severity = f.Severity

		if f.Check != contract.CheckDesignMD && f.Check != checkUX {
			out = append(out, foundHit{FindingHit: h, key: f.Check, kind: kindCheck})

			continue
		}

		rules := citedRules(f.Text)
		for _, rule := range rules {
			out = append(out, foundHit{FindingHit: h, key: rule, kind: kindRule})
		}

		if len(rules) == 0 {
			out = append(out, foundHit{FindingHit: h})
		}
	}

	for _, rule := range x.rules.V {
		out = append(out, foundHit{FindingHit: x.hit(checkSaid, rule)})
	}

	return out
}

// addHit stores h in its class, which a rule or a test makes and a check only joins; a finding met again moves its time.
func (t *txn) addHit(ctx context.Context, known map[string]*FindingClass, h *foundHit) error {
	if h.Text == "" {
		return nil
	}

	class, err := t.classOf(ctx, known, h)
	if err != nil {
		return err
	}

	// A finding without a class of its own may have been grouped by supervisor since.
	res, err := t.ExecContext(ctx, `UPDATE finding_hit SET step = CASE WHEN at < ? THEN ? ELSE step END, at = max(at, ?)
		WHERE item = ? AND source = ? AND check_name = ? AND text = ? AND (class = ? OR ? = 0)`,
		h.At, h.Step, h.At, h.Item, h.Source, h.Check, h.Text, class, class)
	if err != nil {
		return fmt.Errorf("finding of #%d: %w", h.Item, err)
	}

	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}

	_, err = t.ExecContext(ctx, `INSERT INTO finding_hit (item, step, class, source, check_name, severity, text, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, h.Item, h.Step, class, h.Source, h.Check, h.Severity, h.Text, h.At)
	if err != nil {
		return fmt.Errorf("finding of #%d: %w", h.Item, err)
	}

	return nil
}

func (t *txn) classOf(ctx context.Context, known map[string]*FindingClass, h *foundHit) (int64, error) {
	c := known[h.key]

	switch {
	case h.key == "" || h.kind == kindCheck && (c == nil || c.Kind != kindCheck):
		return 0, nil
	case c != nil:
		return c.ID, nil
	}

	id, err := t.newClass(ctx, h.key, h.kind, "")
	if err != nil {
		return 0, err
	}

	known[h.key] = &FindingClass{ID: id, Key: h.key, Kind: h.kind}

	return id, nil
}

func (t *txn) newClass(ctx context.Context, key, kind, name string) (int64, error) {
	res, err := t.ExecContext(ctx, `INSERT INTO finding_class (key, kind, name, updated) VALUES (?, ?, ?, ?)`, key, kind, name, t.at)
	if err != nil {
		return 0, fmt.Errorf("finding class %s: %w", key, err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("finding class %s: %w", key, err)
	}

	return id, nil
}

// SettleClasses follows the issues of the classes to their land and counts a class again 14 days after it: one met in no
// fewer issues than when it was sent returns.
func (s *Store) SettleClasses(ctx context.Context) error {
	return s.change(ctx, func(t *txn) error {
		filed, err := findingClasses(ctx, t, `state = ? AND count_only = 0`, ClassStateFiled)
		if err != nil {
			return err
		}

		for k := range filed {
			if serr := t.settleClass(ctx, &filed[k]); serr != nil {
				return serr
			}
		}

		// Its own message or a later one took each finding from before the recount, else a named class may still grow.
		due, err := findingClasses(ctx, t, `state = ? AND count_only = 0 AND landed BETWEEN 1 AND ? AND (kind != ? OR NOT EXISTS (
			SELECT 1 FROM finding_hit h WHERE `+ungrouped("h.")+` AND h.at > finding_class.landed AND h.at <= finding_class.landed + ?
				AND (h.message = 0 OR NOT `+bus.MessageEnded("h.message")+`)))`,
			ClassStateFiled, t.at-classWindow, kindNamed, classWindow)
		if err != nil {
			return err
		}

		for k := range due {
			if rerr := t.recountClass(ctx, &due[k]); rerr != nil {
				return rerr
			}
		}

		_, err = t.ExecContext(ctx, returnClass+` WHERE state = ? AND count_only = 0 AND issues >= before`,
			ClassStateReturned, t.at, ClassStateResolved)
		if err != nil {
			return fmt.Errorf("resolved finding classes: %w", err)
		}

		return nil
	})
}

const returnClass = `UPDATE finding_class SET state = ?, updated = ?, was = filed, filed = 0, landed = 0, message = 0, sends = 0, why = ''`

// ungrouped is the condition that a finding of no class is worth a message: more than a nit, or a rule the designer named.
func ungrouped(alias string) string {
	return alias + `class = 0 AND (` + alias + `severity IN ('blocker', 'should', 'question') OR ` +
		alias + `check_name = '` + checkSaid + `')`
}

// settleClass sets the land time of the class's issue, following a merge, and dismisses a class whose issue closed
// without a land.
func (t *txn) settleClass(ctx context.Context, c *FindingClass) error {
	type issue struct {
		id, landed int64
		state      State
	}

	i, err := store.One(ctx, t, func(r store.Scanner) (x issue, err error) {
		err = r.Scan(&x.id, &x.state, &x.landed)

		return x, err
	}, `WITH RECURSIVE m (id, n) AS (SELECT ?, 0
			UNION ALL SELECT i.merged_into, m.n + 1 FROM item i JOIN m ON i.id = m.id WHERE i.merged_into IS NOT NULL AND m.n < ?)
		SELECT m.id, coalesce(i.state, ''),
			coalesce((SELECT max(at) FROM event e WHERE e.item = m.id AND e.kind = ?), nullif(i.closed, 0), i.updated, 0)
		FROM m LEFT JOIN item i ON i.id = m.id ORDER BY m.n DESC LIMIT 1`, c.Filed, mergeDepth, EventLanded)
	if err != nil {
		return fmt.Errorf("issue of finding class %s: %w", c.Key, err)
	}

	state, landed, why := ClassStateFiled, i.landed, ""

	switch {
	case i.state == StateLanded || i.state == StateDone:
	case i.state == "" && c.Landed > 0:
		landed = c.Landed
	case i.state == "" || i.state == StateWontfix:
		state, landed, why = ClassStateDismissed, 0, fmt.Sprintf("#%d closed without a land", i.id)
	default:
		landed = 0
	}

	if state == c.State && landed == c.Landed && i.id == c.Filed {
		return nil
	}

	_, err = t.ExecContext(ctx, `UPDATE finding_class SET state = ?, filed = ?, landed = ?, why = ?, updated = ? WHERE id = ?`,
		state, i.id, landed, why, t.at, c.ID)
	if err != nil {
		return fmt.Errorf("finding class %s: %w", c.Key, err)
	}

	return nil
}

// recountClass compares the issues of the 14 days after the land with the count at the send.
func (t *txn) recountClass(ctx context.Context, c *FindingClass) error {
	var n int

	err := t.QueryRowContext(ctx, `SELECT count(DISTINCT item) FROM finding_hit WHERE class = ? AND at > ? AND at <= ?`,
		c.ID, c.Landed, c.Landed+classWindow).Scan(&n)
	if err != nil {
		return fmt.Errorf("recount finding class %s: %w", c.Key, err)
	}

	query, args := `UPDATE finding_class SET state = ?, updated = ?`, []any{ClassStateResolved, t.at}
	if n >= c.Before {
		query, args = returnClass, []any{ClassStateReturned, t.at}
	}

	if _, err = t.ExecContext(ctx, query+`, issues = ? WHERE id = ?`, append(args, n, c.ID)...); err != nil {
		return fmt.Errorf("finding class %s: %w", c.Key, err)
	}

	return nil
}

// lostClass is the condition that a sent class got no answer from its newest message, which ended.
func lostClass() string { return `state = 'sent' AND ` + bus.MessageEnded("message") }

// classTurn is whether a message may go now, since when it reads the ungrouped findings and whether it takes all of them.
type classTurn struct {
	may, all bool
	since    int64
}

func (s *Store) classTurn(ctx context.Context) (classTurn, error) {
	var (
		open, lost  bool
		last, waits int64
		now         = s.now().Unix()
	)

	err := s.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM (SELECT message FROM finding_hit WHERE message > 0 UNION SELECT message FROM finding_class WHERE state = 'sent') m
			WHERE NOT `+bus.MessageEnded("m.message")+`),
		EXISTS (SELECT 1 FROM finding_class WHERE `+lostClass()+` AND sends < ?),
		max(coalesce((SELECT max(sent) FROM finding_hit), 0), coalesce((SELECT max(sent) FROM finding_class), 0)),
		coalesce((SELECT min(landed) FROM finding_class c WHERE kind = ? AND state = ? AND landed BETWEEN 1 AND ? AND EXISTS (
			SELECT 1 FROM finding_hit h WHERE `+ungrouped("h.")+` AND h.message = 0 AND h.at > c.landed AND h.at <= c.landed + ?)), 0)`,
		ClassSends, kindNamed, ClassStateFiled, now-classWindow, classWindow).Scan(&open, &lost, &last, &waits)
	if err != nil {
		return classTurn{}, fmt.Errorf("finding classes: %w", err)
	}

	turn := classTurn{may: !open && (lost || waits > 0 || now-last >= classEvery), all: waits > 0, since: now - classWindow}
	if turn.all {
		turn.since = waits
	}

	return turn, nil
}

// DueClasses is what the next message holds: the classes of three issues or more, the returned ones and those a message
// left unanswered, and the ungrouped findings of a check that repeats; empty while a message is on its way or the last
// went less than a week ago, unless one was lost or a named class waits for its recount.
func (s *Store) DueClasses(ctx context.Context) (ClassBatch, error) {
	var b ClassBatch

	turn, err := s.classTurn(ctx)
	if err != nil || !turn.may {
		return b, err
	}

	due, err := findingClasses(ctx, s.db, `count_only = 0 AND (state = ? AND issues >= ? OR state = ? OR `+lostClass()+` AND sends < ?)
		ORDER BY state = ? DESC, issues DESC, key`, ClassStateCounted, ClassIssues, ClassStateReturned, ClassSends, ClassStateReturned)
	if err != nil {
		return b, err
	}

	if ferr := s.fillItems(ctx, due); ferr != nil {
		return b, ferr
	}

	for k := range due {
		hits, herr := findingHits(ctx, s.db, `class = ? ORDER BY at DESC, id DESC LIMIT ?`, due[k].ID, ClassTexts)
		if herr != nil {
			return b, herr
		}

		b.Due = append(b.Due, DueClass{FindingClass: due[k], Hits: hits})
	}

	if b.Named, err = findingClasses(ctx, s.db, `kind = ? AND state != ? ORDER BY key`, kindNamed, ClassStateDismissed); err != nil {
		return b, err
	}

	hits, err := findingHits(ctx, s.db, ungrouped("")+` AND at >= ? ORDER BY message != 0, at, id`, turn.since)
	if err != nil {
		return b, err
	}

	hits = repeated(hits, turn.all)
	b.Hits = hits[:min(classHits, len(hits))]
	b.Left = len(hits) - len(b.Hits)

	return b, nil
}

// repeated keeps the findings of a check that three issues met, or all of them, and the designer's rules, each check only
// with a finding never sent.
func repeated(hits []FindingHit, all bool) []FindingHit {
	issues, fresh := map[string]map[int64]bool{}, map[string]bool{}

	for k := range hits {
		h := &hits[k]
		if issues[h.Check] == nil {
			issues[h.Check] = map[int64]bool{}
		}

		issues[h.Check][h.Item] = true
		fresh[h.Check] = fresh[h.Check] || h.message == 0
	}

	return slices.DeleteFunc(hits, func(h FindingHit) bool {
		return !fresh[h.Check] || !all && h.Check != checkSaid && len(issues[h.Check]) < ClassIssues
	})
}

// SendClasses sends the batch with send, which returns the message's id, and ties its classes and findings to it, all or
// none.
func (s *Store) SendClasses(ctx context.Context, b *ClassBatch, send func(store.Querier) (int64, error)) error {
	return s.change(ctx, func(t *txn) error {
		id, err := send(t.Tx)
		if err != nil {
			return err
		}

		if id == 0 {
			return fmt.Errorf("%w: the finding classes were not sent", ErrState)
		}

		for k := range b.Due {
			c := &b.Due[k]

			res, uerr := t.ExecContext(ctx, `UPDATE finding_class SET state = ?, message = ?, sends = sends + 1, sent = ?,
				before = max(before, issues), updated = ? WHERE id = ? AND state = ? AND message = ?`,
				ClassStateSent, id, t.at, t.at, c.ID, c.State, c.message)
			if uerr != nil {
				return fmt.Errorf("finding class %s: %w", c.Key, uerr)
			}

			if n, _ := res.RowsAffected(); n != 1 {
				return fmt.Errorf("%w: finding class %s moved on", ErrState, c.Key)
			}
		}

		for k := range b.Hits {
			if _, uerr := t.ExecContext(ctx, `UPDATE finding_hit SET message = ?, sent = ? WHERE id = ?`, id, t.at, b.Hits[k].ID); uerr != nil {
				return fmt.Errorf("finding %d: %w", b.Hits[k].ID, uerr)
			}
		}

		return nil
	})
}

// GiveUpClasses dismisses the classes whose last message ended without an answer and returns their keys.
func (s *Store) GiveUpClasses(ctx context.Context) (keys []string, err error) {
	err = s.change(ctx, func(t *txn) error {
		rows, qerr := findingClasses(ctx, t, lostClass()+` AND sends >= ? ORDER BY key`, ClassSends)
		if qerr != nil {
			return qerr
		}

		for k := range rows {
			if derr := t.dismissClass(ctx, &rows[k], fmt.Sprintf("no answer to %d messages", ClassSends)); derr != nil {
				return derr
			}

			keys = append(keys, rows[k].Key)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return keys, nil
}

func (t *txn) dismissClass(ctx context.Context, c *FindingClass, why string) error {
	_, err := t.ExecContext(ctx, `UPDATE finding_class SET state = ?, why = ?, updated = ? WHERE id = ?`, ClassStateDismissed, why, t.at, c.ID)
	if err != nil {
		return fmt.Errorf("finding class %s: %w", c.Key, err)
	}

	return nil
}

var classSlug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// AnswerClass stores supervisor's answer on a class of the messages its run took: it groups the refs, files the class's
// issue, whose id it returns, or dismisses the class. The issue carries no approval.
func (s *Store) AnswerClass(ctx context.Context, messages []int64, a *ClassAnswer) (filed int64, err error) {
	said := ClassAnswer{Key: strings.TrimSpace(a.Key), Name: strings.TrimSpace(a.Name), Refs: a.Refs,
		Title: strings.TrimSpace(a.Title), Body: strings.TrimSpace(a.Body), Why: strings.TrimSpace(a.Why)}

	switch {
	case said.Title != "" && said.Body == "":
		return 0, invalid("the issue has no body")
	case said.Title == "" && said.Why == "" && len(said.Refs) == 0:
		return 0, invalid("the answer has no issue, no why and no refs")
	}

	err = s.change(ctx, func(t *txn) error {
		c, cerr := t.answeredClass(ctx, messages, &said)
		if cerr != nil || said.Title == "" && said.Why == "" {
			return cerr
		}

		if said.Title == "" {
			return t.dismissClass(ctx, c, said.Why)
		}

		filed, cerr = t.fileClass(ctx, c, &said)

		return cerr
	})
	if err != nil {
		return 0, err
	}

	return filed, nil
}

// answeredClass is the class a decides on, with a's refs in it; a new key makes a named class.
func (t *txn) answeredClass(ctx context.Context, messages []int64, a *ClassAnswer) (*FindingClass, error) {
	rows, err := findingClasses(ctx, t, `key = ?`, a.Key)
	if err != nil {
		return nil, err
	}

	decides := a.Title != "" || a.Why != ""

	if len(rows) == 0 {
		if !classSlug.MatchString(a.Key) || !decides {
			return nil, invalid("a new class takes a key in lowercase and dashes, refs, and an issue or a why")
		}

		c := FindingClass{Key: a.Key, Kind: kindNamed, Name: a.Name}
		if c.ID, err = t.newClass(ctx, c.Key, c.Kind, c.Name); err != nil {
			return nil, err
		}

		if terr := t.takeRefs(ctx, messages, &c, a.Refs); terr != nil {
			return nil, terr
		}

		if len(c.Items) < ClassIssues {
			return nil, invalid("the refs span %d issues, a class takes %d", len(c.Items), ClassIssues)
		}

		return &c, nil
	}

	c := &rows[0]

	switch {
	case len(a.Refs) > 0 && c.Kind != kindNamed:
		return nil, invalid("only a named class takes refs")
	case decides && c.State == ClassStateFiled:
		return nil, invalid("#%d is its issue already", c.Filed)
	case decides && (c.State != ClassStateSent || !slices.Contains(messages, c.message)):
		return nil, invalid("no message of this run waits for an answer on it")
	}

	return c, t.takeRefs(ctx, messages, c, a.Refs)
}

// takeRefs moves the ungrouped findings refs of the run's messages into c and sets c's issues.
func (t *txn) takeRefs(ctx context.Context, messages []int64, c *FindingClass, refs []int64) error {
	for _, ref := range refs {
		hits, err := findingHits(ctx, t, `id = ?`, ref)
		if err != nil {
			return err
		}

		if len(hits) == 0 || hits[0].Class != 0 || !slices.Contains(messages, hits[0].message) {
			return invalid("%d is no ungrouped finding of this run's messages", ref)
		}

		if _, err = t.ExecContext(ctx, `UPDATE finding_hit SET class = ? WHERE id = ?`, c.ID, ref); err != nil {
			return fmt.Errorf("finding %d: %w", ref, err)
		}
	}

	items, err := classItems(ctx, t, `class = ? AND at >= ?`, c.ID, t.at-classWindow)
	if err != nil {
		return err
	}

	c.Items = items[c.ID]

	return t.countClasses(ctx)
}

func (t *txn) fileClass(ctx context.Context, c *FindingClass, a *ClassAnswer) (int64, error) {
	items := make([]string, 0, len(c.Items))
	for _, id := range c.Items {
		items = append(items, fmt.Sprintf("#%d", id))
	}

	body := fmt.Sprintf("%s\n\nFinding class %#q, met in %s.", a.Body, c.Key, strings.Join(items, ", "))
	if c.Was != 0 {
		body += fmt.Sprintf(" The rule of #%d did not help.", c.Was)
	}

	id, err := t.file(ctx, &NewItem{Category: CategoryFriction, Origin: OriginArea + classAgent, Title: a.Title, Body: body})
	if err != nil {
		return 0, err
	}

	_, err = t.ExecContext(ctx, `UPDATE finding_class SET state = ?, filed = ?, landed = 0, why = '', updated = ?,
		before = CASE before WHEN 0 THEN issues ELSE before END WHERE id = ?`, ClassStateFiled, id, t.at, c.ID)
	if err != nil {
		return 0, fmt.Errorf("finding class %s: %w", c.Key, err)
	}

	return id, nil
}

// FindingClasses are all the classes with their issues of the last 14 days, the most met first.
func (s *Store) FindingClasses(ctx context.Context) ([]FindingClass, error) {
	rows, err := findingClasses(ctx, s.readDB(), `1 ORDER BY issues DESC, key`)
	if err != nil {
		return nil, err
	}

	return rows, s.fillItems(ctx, rows)
}

func (s *Store) fillItems(ctx context.Context, rows []FindingClass) error {
	items, err := classItems(ctx, s.readDB(), `class > 0 AND at >= ?`, s.now().Unix()-classWindow)
	if err != nil {
		return err
	}

	for k := range rows {
		rows[k].Items = items[rows[k].ID]
	}

	return nil
}

// classItems are the issues of the findings where holds, by class.
func classItems(ctx context.Context, q store.Querier, where string, args ...any) (map[int64][]int64, error) {
	type pair struct{ class, item int64 }

	pairs, err := store.All(ctx, q, func(r store.Scanner) (x pair, err error) {
		err = r.Scan(&x.class, &x.item)

		return x, err
	}, `SELECT DISTINCT class, item FROM finding_hit WHERE `+where+` ORDER BY class, item`, args...)
	if err != nil {
		return nil, fmt.Errorf("issues of the finding classes: %w", err)
	}

	out := map[int64][]int64{}
	for _, p := range pairs {
		out[p.class] = append(out[p.class], p.item)
	}

	return out, nil
}

func findingClasses(ctx context.Context, q store.Querier, where string, args ...any) ([]FindingClass, error) {
	rows, err := store.All(ctx, q, func(r store.Scanner) (c FindingClass, err error) {
		err = r.Scan(&c.ID, &c.Key, &c.Kind, &c.Name, &c.CountOnly, &c.State, &c.Issues, &c.Before, &c.message, &c.Sent, &c.Filed,
			&c.Was, &c.Landed, &c.Why)

		return c, err
	}, `SELECT id, key, kind, name, count_only, state, issues, before, message, sent, filed, was, landed, why
		FROM finding_class WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("finding classes: %w", err)
	}

	return rows, nil
}

func findingHits(ctx context.Context, q store.Querier, where string, args ...any) ([]FindingHit, error) {
	rows, err := store.All(ctx, q, func(r store.Scanner) (h FindingHit, err error) {
		err = r.Scan(&h.ID, &h.Item, &h.Step, &h.Class, &h.Source, &h.Check, &h.Severity, &h.Text, &h.At, &h.message)

		return h, err
	}, `SELECT id, item, step, class, source, check_name, severity, text, at, message FROM finding_hit WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("findings: %w", err)
	}

	return rows, nil
}
