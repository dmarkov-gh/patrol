// Package tracker is the typed item store: items, their documents, steps, asks, comments and artifacts,
// with every change journaled in the change's own transaction.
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
	"sync"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/store"
)

var (
	ErrNoItem  = errors.New("no such item")
	ErrInvalid = errors.New("invalid")
	ErrState   = errors.New("not allowed in this state")
)

// Roles and the journal's item events.
const (
	RoleSteward   = "steward"
	RoleLead      = "lead"
	RoleArchitect = "architect"
	RoleCoder     = "coder"
	RoleReviewer  = "reviewer"
	RoleDesigner  = "designer"
	RoleSage      = "sage"
	RolePatrol    = "patrol"
	RoleForeman   = "foreman"
	RoleInspector = "inspector"
	RoleEditor    = "editor"
	RoleTester    = "tester"

	EventFiled     = "item.filed"
	EventGroomed   = "item.groomed"
	EventState     = "item.state"
	EventComment   = "item.comment"
	EventAsked     = "item.asked"
	EventAnswered  = "item.answered"
	EventArtifact  = "item.artifact"
	EventDoc       = "item.doc"
	EventRetried   = "item.retried"
	EventAccepted  = "item.accepted"
	EventFindings  = "item.findings"
	EventProblem   = "item.problem"
	EventRebased   = "item.rebased"
	EventStarted   = "step.started"
	EventEnded     = "step.ended"
	EventCited     = "step.cited"
	EventGranted   = "item.files_granted"
	EventRestarted = "patrol.restarted"
	EventMainRun   = "patrol.main-checked"
	EventExpert    = "expert.call"
	// EventPrepared is an ended preview preparation of a step, a kind checks count.
	EventPrepared = "preview.prepared"
	// EventLivePage is a change of an issue's live page, or the user's ask for it.
	EventLivePage = "issue.live_page"

	keyFrom     = "from"
	keyTo       = "to"
	keyKind     = "kind"
	keyCategory = "category"
	keyVersion  = "version"
	keyStep     = "step"
	keyAsk      = "ask"
	keyAfter    = "after"
	keyText     = "text"
	keyTitle    = "title"
	keySize     = "size"
	keyShape    = "shape"
	keyWaiting  = "waiting"
	keyAttempt  = "attempt"
	keyOutcome  = "outcome"
)

// Roles are the agents a brief is written for.
func Roles() []string {
	return []string{RoleLead, RoleArchitect, RoleCoder, RoleReviewer, RoleDesigner, RoleSage, RoleEditor}
}

type Store struct {
	db     *sql.DB
	ro     *sql.DB
	now    func() time.Time
	bounds Bounds
	// noReview says whether a repo's MRs go without reviewer and approval; nil: none does.
	noReview func(repo string) bool
	// watchLong is how long a running step may run before Watch calls it long; 0: watchLongRun.
	watchLong time.Duration
	icons     func() (taken, free []string)
	lang      func() string

	cardMu    sync.Mutex
	cardCache map[int64]cachedCard // Board's filled cards of issues, open and settled

	kindMu    sync.Mutex
	kindCache map[Kind]map[int64]cachedCard // Cards' filled cards by kind and id

	boardMu   sync.Mutex
	itemCache map[int64]cachedItem // Board's issue rows by id
	stepCache map[int64]*Output    // Board's outputs of the ended steps of open issues by step id
	lastRevs  []itemRev            // the window of Board's last build, with its rows and the revs they were seen at
	lastItems []Item
	lastSeen  []itemRev

	chipMu    sync.Mutex
	chipCache map[int64]cachedChip // PartChipsOf's chips of parts by part id

	runMu    sync.Mutex
	runSteps map[int64]map[int64]*Output // ItemSteps' outputs of ended non-draft steps, by item and step id
}

// cachedCard is an issue's card with the item rev, created and stamp it was filled at.
type cachedCard struct {
	view         ItemView
	rev, created int64
	stamp        cardStamp
}

// cachedItem is an issue row with the rev and created it was read at; a row's rev moves on every write to it.
type cachedItem struct {
	item         Item
	rev, created int64
}

func New(db *sql.DB) *Store {
	return &Store{db: db, now: time.Now, cardCache: map[int64]cachedCard{},
		kindCache: map[Kind]map[int64]cachedCard{}, itemCache: map[int64]cachedItem{},
		stepCache: map[int64]*Output{}, chipCache: map[int64]cachedChip{}, runSteps: map[int64]map[int64]*Output{}}
}

// SetClock replaces the store's clock; tests step it instead of sleeping.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// SetBounds sets the config's bounds a groom's staffing is clamped to.
func (s *Store) SetBounds(b Bounds) { s.bounds = b }

// SetNoReview sets the check of a repo whose parts get no team review.
func (s *Store) SetNoReview(fn func(repo string) bool) { s.noReview = fn }

// SetWatchLongRun sets how long a running step may run before the watch calls it long; 0 is watchLongRun.
func (s *Store) SetWatchLongRun(d time.Duration) { s.watchLong = d }

// UseIcons sets the source of the taken and free feature icons a brief lists.
func (s *Store) UseIcons(f func() (taken, free []string)) { s.icons = f }

// UseLanguage sets the source of the user's language, whose script rule groom and part titles pass.
func (s *Store) UseLanguage(f func() string) { s.lang = f }

// UserLanguage is the user's language; "" without UseLanguage.
func (s *Store) UserLanguage() string { return s.userLanguage() }

// OnReadDB sets the read pool for the reads that must not hold the writer.
func (s *Store) OnReadDB(ro *sql.DB) { s.ro = ro }

// EventBuildFailed sends a landed breakage back to work: the reload after its land failed.
const EventBuildFailed = "item.build_failed"

// EventConfigChanged is a setting whose value differs from the one the last start ran.
const EventConfigChanged = "config.changed"

// EventLanded is a land: the text is its changed note or title, the payload sha, reload and changed_note.
const EventLanded = "item.landed"

// events are the kinds the tracker journals.
func events() []string {
	return []string{EventFiled, EventGroomed, EventState, EventComment, EventAsked, EventAnswered, EventArtifact,
		EventDoc, EventRetried, EventAccepted, EventFindings, EventProblem, EventRebased, EventStarted, EventEnded, EventRestarted,
		EventMainRun, EventMR, EventBuildFailed, EventCited, EventGranted, EventConfigChanged, EventLanded}
}

// retryAllowed: any step of an item in work or of a part waiting for the user, a regroom of a groomed or waiting one,
// the intake of a new one, of an issue the user resumes and a triage again of a groomed or dep-waiting issue; a waiting
// issue's work step would never run.
func retryAllowed(kind Kind, step string, state State, reason string) bool {
	switch state {
	case StateWorking:
		return true
	case StateNew:
		return step == StepTriage || step == StepGroom
	case StateWaiting:
		return waitingRetry(kind, step, reason)
	case StateGroomed:
		return step == StepGroom || kind == KindIssue && step == StepTriage
	case StateAsking, StateLanded, StateDone, StateWontfix, StateMerged:
	}

	return false
}

func waitingRetry(kind Kind, step, reason string) bool {
	if kind == KindIssue {
		return step == StepGroom || step == StepTriage && (reason == WaitUserAction || reason == WaitDep)
	}

	return reason == WaitUserAction || step == StepGroom
}

// MarkRetried records that actor reruns step of a working item, or regrooms a taken one at its next attempt; the flow
// counts rounds anew from it.
func (s *Store) MarkRetried(ctx context.Context, id int64, actor, step string) error {
	return s.Retry(ctx, id, actor, step, "", 0)
}

// Retry is MarkRetried that also answers the user's comments from before `before` (0: all) in one transaction.
func (s *Store) Retry(ctx context.Context, id int64, actor, step, text string, before int64) error {
	return retry(ctx, s, id, actor, step, text, before, func(*txn) error { return nil })
}

// RetryTeamReview reruns the team review of a part whose review was skipped or never ran: it turns the review back on
// and, when detail is not empty, keeps it as the threads the review ends with.
func (s *Store) RetryTeamReview(ctx context.Context, id int64, actor, text, detail string, before int64) error {
	return retry(ctx, s, id, actor, StepTeamReview, text, before, func(t *txn) error {
		return t.reopenTeamReview(ctx, id, detail)
	})
}

// ReopenTeamReview stops the part's open wait for a team review that ends with the threads in detail; unlike
// RetryTeamReview it answers no comment of the user.
func (s *Store) ReopenTeamReview(ctx context.Context, id int64, detail string) error {
	return s.change(ctx, func(t *txn) error {
		if err := t.markRetried(ctx, id, RolePatrol, StepTeamReview); err != nil {
			return err
		}

		return t.reopenTeamReview(ctx, id, detail)
	})
}

// retry is Retry that runs prepare after the retry's checks and before its event.
func retry(ctx context.Context, s *Store, id int64, actor, step, text string, before int64, prepare func(*txn) error) error {
	if !slices.Contains(authors(), actor) {
		return invalid("author %q", actor)
	}

	text = strings.TrimSpace(text)

	return s.change(ctx, func(t *txn) error {
		if err := t.markRetriedText(ctx, id, actor, step, text); err != nil {
			return err
		}

		if err := prepare(t); err != nil {
			return err
		}

		if step == StepChecks {
			if err := t.dropFailedReplay(ctx, id); err != nil {
				return err
			}
		}

		return t.answerRetry(ctx, id, actor, step, text, before)
	})
}

// AnswerOpen replies as who to the item's unanswered user comments from before `before` (0: all) in one transaction,
// the first reply holding text and the rest pointing to it; it returns how many it answered.
func (s *Store) AnswerOpen(ctx context.Context, id int64, who, text string, before int64) (int, error) {
	if !slices.Contains(authors(), who) {
		return 0, invalid("author %q", who)
	}

	text = strings.TrimSpace(text)
	if text == "" {
		return 0, invalid("the reply has no text")
	}

	var n int

	err := s.change(ctx, func(t *txn) error {
		all, err := comments(ctx, t, id)
		if err != nil {
			return err
		}

		open := slices.DeleteFunc(Unanswered(all), func(c Comment) bool { return before != 0 && c.At >= before })
		n = len(open)

		return t.answerAll(ctx, id, who, "Answered above.", text, open)
	})
	if err != nil {
		return 0, err
	}

	return n, nil
}

// ReplyOpen replies as who to comment replyTo and answers the item's other unanswered user comments from before
// `before` (0: all) with "Answered above." in one transaction; it returns the reply's id.
func (s *Store) ReplyOpen(ctx context.Context, id int64, who, text string, replyTo, before int64) (int64, error) {
	if !slices.Contains(authors(), who) {
		return 0, invalid("author %q", who)
	}

	text = strings.TrimSpace(text)
	if text == "" {
		return 0, invalid("empty comment")
	}

	var cid int64

	err := s.change(ctx, func(t *txn) (err error) {
		if cid, err = t.addComment(ctx, id, who, text, replyTo); err != nil {
			return err
		}

		all, err := comments(ctx, t, id)
		if err != nil {
			return err
		}

		open := slices.DeleteFunc(Unanswered(all), func(c Comment) bool { return before != 0 && c.At >= before })

		return t.answerAll(ctx, id, who, "Answered above.", "", open)
	})

	return cid, err
}

func replyAuthor(actor string) string {
	if actor == AuthorUser {
		return RolePatrol
	}

	return actor
}

// problemMax caps a problem's text; it is one line on the page.
const problemMax = 300

// problemText is the one line a problem's text is stored as.
func problemText(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "", invalid("empty problem")
	}

	if r := []rune(text); len(r) > problemMax {
		text = string(r[:problemMax-1]) + "…"
	}

	return text, nil
}

// Problem records on the item's feed a failure actor met while moving it, as one line.
func (s *Store) Problem(ctx context.Context, id int64, actor, text string) error {
	text, err := problemText(text)
	if err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		return t.record(ctx, &journal.Event{At: t.at, Kind: EventProblem, Actor: actor, Text: text, Item: id}, nil)
	})
}

// Rebased records on the item's feed that patrol moved its worktree onto main, as one line.
func (s *Store) Rebased(ctx context.Context, id int64, text string) error {
	text, err := problemText(text)
	if err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		return t.record(ctx, &journal.Event{At: t.at, Kind: EventRebased, Actor: RolePatrol, Text: text, Item: id}, nil)
	})
}

// ProblemStands says the feed holds the problem since the item last moved (start, answer, retry, accept) and the user's last comment.
func (s *Store) ProblemStands(ctx context.Context, id int64, text string, comment bool) (bool, error) {
	text, err := problemText(text)
	if err != nil {
		return false, err
	}

	byUser := 0
	if comment {
		byUser = 1
	}

	var stands bool

	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM event p
		WHERE p.item = ? AND p.kind = ? AND p.text = ?
		AND p.seq > coalesce((SELECT max(seq) FROM event WHERE item = ? AND kind IN (?, ?, ?, ?)), 0)
		AND (? = 0 OR p.seq > coalesce((SELECT max(seq) FROM event WHERE item = ? AND kind = ? AND actor = ?), 0)))`,
		id, EventProblem, text, id, EventStarted, EventAnswered, EventRetried, EventAccepted,
		byUser, id, EventComment, AuthorUser).Scan(&stands)
	if err != nil {
		return false, fmt.Errorf("problem of #%d: %w", id, err)
	}

	return stands, nil
}

// Retried is the step of the item's newest rerun, the newest step when it was asked for and its feed seq; "" for none.
func (s *Store) Retried(ctx context.Context, id int64) (step string, after, seq int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT seq, coalesce(payload ->> 'step', ''), coalesce(payload ->> 'after', 0) FROM event
		WHERE item = ? AND kind = ? ORDER BY seq DESC LIMIT 1`, id, EventRetried).Scan(&seq, &step, &after)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, 0, nil
	}

	if err != nil {
		return "", 0, 0, fmt.Errorf("retried: %w", err)
	}

	return step, after, seq, nil
}

// Rerun is one retry of a step: who asked and the text they gave, "" for none.
type Rerun struct {
	Actor, Text string
}

// Reruns is the item's reruns of step asked for when the newest step was `after` or a later one, oldest first.
func (s *Store) Reruns(ctx context.Context, id int64, step string, after int64) ([]Rerun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT actor, coalesce(payload ->> 'text', '') FROM event
		WHERE item = ? AND kind = ? AND payload ->> 'step' = ? AND coalesce(payload ->> 'after', 0) >= ? ORDER BY seq`,
		id, EventRetried, step, after)
	if err != nil {
		return nil, fmt.Errorf("%s retries of #%d: %w", step, id, err)
	}

	defer func() { _ = rows.Close() }()

	var out []Rerun

	for rows.Next() {
		var re Rerun

		if err := rows.Scan(&re.Actor, &re.Text); err != nil {
			return nil, fmt.Errorf("%s retries of #%d: %w", step, id, err)
		}

		out = append(out, re)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s retries of #%d: %w", step, id, err)
	}

	return out, nil
}

// RetriedByOthers is the feed seq of the item's newest rerun not made by patrol; 0 for none.
func (s *Store) RetriedByOthers(ctx context.Context, id int64) (int64, error) {
	var seq int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM event WHERE item = ? AND kind = ? AND actor <> ?`,
		id, EventRetried, RolePatrol).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("retried by others: %w", err)
	}

	return seq, nil
}

// RetriedByOthersAfter is the item's newest step when its newest rerun not made by patrol was asked for; 0 for none.
func (s *Store) RetriedByOthersAfter(ctx context.Context, id int64) (int64, error) {
	var after int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(payload ->> 'after', 0) FROM event
		WHERE item = ? AND kind = ? AND actor <> ? ORDER BY seq DESC LIMIT 1`, id, EventRetried, RolePatrol).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("retried by others after: %w", err)
	}

	return after, nil
}

// RetriedByUserAfter is the newest step when a code or review rerun by neither patrol nor the steward was asked for;
// 0 for none.
func (s *Store) RetriedByUserAfter(ctx context.Context, id int64) (int64, error) {
	var after int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(payload ->> 'after'), 0) FROM event WHERE item = ? AND kind = ?
		AND actor NOT IN (?, ?) AND payload ->> 'step' IN (?, ?)`,
		id, EventRetried, RolePatrol, RoleSteward, StepCode, StepReview).Scan(&after)
	if err != nil {
		return 0, fmt.Errorf("retried by user after #%d: %w", id, err)
	}

	return after, nil
}

// ThreadsSuperseded is the newest code retry's text and whether a plan doc came after the item's newest threads doc.
func (s *Store) ThreadsSuperseded(ctx context.Context, id int64) (retry string, plan bool, err error) {
	var seq int64

	err = s.db.QueryRowContext(ctx, `SELECT seq FROM event WHERE item = ? AND kind = ? AND payload ->> 'kind' = ?
		ORDER BY seq DESC LIMIT 1`, id, EventDoc, DocThreads).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}

	if err != nil {
		return "", false, fmt.Errorf("threads of #%d: %w", id, err)
	}

	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM event WHERE item = ? AND kind = ? AND seq > ?
		AND payload ->> 'kind' = ?)`, id, EventDoc, seq, DocPlan).Scan(&plan)
	if err != nil {
		return "", false, fmt.Errorf("plan of #%d: %w", id, err)
	}

	err = s.db.QueryRowContext(ctx, `SELECT payload ->> 'text' FROM event WHERE item = ? AND kind = ? AND seq > ?
		AND payload ->> 'step' = ? AND coalesce(payload ->> 'text', '') <> '' ORDER BY seq DESC LIMIT 1`,
		id, EventRetried, seq, StepCode).Scan(&retry)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, fmt.Errorf("retry of #%d: %w", id, err)
	}

	return retry, plan, nil
}

// ChecksRetryText is the text of the item's newest checks retry made after its newest code step; "" for none.
func (s *Store) ChecksRetryText(ctx context.Context, id int64) (string, error) {
	var text string

	err := s.db.QueryRowContext(ctx, `SELECT payload ->> 'text' FROM event WHERE item = ? AND kind = ?
		AND payload ->> 'step' = ? AND coalesce(payload ->> 'text', '') <> ''
		AND coalesce(payload ->> 'after', 0) >= coalesce((SELECT max(id) FROM item_step WHERE item = ? AND step = ?), 0)
		ORDER BY seq DESC LIMIT 1`, id, EventRetried, StepChecks, id, StepCode).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("checks retry of #%d: %w", id, err)
	}

	return text, nil
}

// ChecksSkipText is the text of the item's newest checks retry that carried one, whatever code steps ran since; "" for none.
func (s *Store) ChecksSkipText(ctx context.Context, id int64) (string, error) {
	var text string

	err := s.db.QueryRowContext(ctx, `SELECT payload ->> 'text' FROM event WHERE item = ? AND kind = ?
		AND payload ->> 'step' = ? AND coalesce(payload ->> 'text', '') <> '' ORDER BY seq DESC LIMIT 1`,
		id, EventRetried, StepChecks).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("checks skip of #%d: %w", id, err)
	}

	return text, nil
}

// ChecksRetriedAfter is the newest step when a checks retry that carried text was asked for; 0 for none.
func (s *Store) ChecksRetriedAfter(ctx context.Context, id int64) (int64, error) {
	var after int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(payload ->> 'after'), 0) FROM event WHERE item = ? AND kind = ?
		AND payload ->> 'step' = ? AND coalesce(payload ->> 'text', '') <> ''`, id, EventRetried, StepChecks).Scan(&after)
	if err != nil {
		return 0, fmt.Errorf("checks retried after #%d: %w", id, err)
	}

	return after, nil
}

// Restarted records that patrol came up as version, which ran as was before ("" for unknown).
func (s *Store) Restarted(ctx context.Context, version, was string) error {
	return s.change(ctx, func(t *txn) error {
		return t.log(ctx, EventRestarted, RolePatrol, 0, 0, map[string]string{keyVersion: version, "was": was})
	})
}

// Restarts are the times of the last limit loop starts, newest first.
func (s *Store) Restarts(ctx context.Context, limit int) ([]int64, error) {
	es, err := journal.List(ctx, s.db, &journal.Query{Kinds: []string{EventRestarted}, Limit: limit, Newest: true})
	if err != nil {
		return nil, fmt.Errorf("restarts: %w", err)
	}

	at := make([]int64, 0, len(es))
	for i := range slices.Backward(es) {
		at = append(at, es[i].At)
	}

	return at, nil
}

// MainChecked records a checks run patrol made on main's head: the line text and the run's result, report and timings.
func (s *Store) MainChecked(ctx context.Context, head, text string, end *End) (event int64, err error) {
	err = s.change(ctx, func(t *txn) error {
		e := &journal.Event{At: t.at, Kind: EventMainRun, Actor: RolePatrol, Text: text}
		runs := slices.Clone(end.Output.Runs)

		for k := range runs {
			runs[k].Files = nil
		}

		if rerr := t.record(ctx, e, struct {
			Head    string     `json:"head"`
			Result  string     `json:"result"`
			Report  string     `json:"report"`
			Runs    []CheckRun `json:"runs"`
			Minutes int        `json:"minutes"`
			Flaky   []string   `json:"flaky,omitempty"`
		}{head, end.Result, end.Output.Report, runs, end.Minutes, end.Output.Flaky}); rerr != nil {
			return rerr
		}

		event = e.Seq

		return nil
	})

	return event, err
}

// warmUITreeMark names the mark of WarmUITree; no prune of marks may match it.
const warmUITreeMark = "warm-ui-tree"

// WarmUITree is the ui/ tree id of main's last settled UI run, "" before the first.
func (s *Store) WarmUITree(ctx context.Context) (string, error) {
	var tree string

	err := s.db.QueryRowContext(ctx, `SELECT value FROM mark WHERE name = ?`, warmUITreeMark).Scan(&tree)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("warm ui tree: %w", err)
	}

	return tree, nil
}

// SetWarmUITree records tree as the ui/ tree id of main's last settled UI run.
func (s *Store) SetWarmUITree(ctx context.Context, tree string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`,
		warmUITreeMark, tree, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("set warm ui tree: %w", err)
	}

	return nil
}

// warmGoHeadMark names the mark of WarmGoHead; no prune of marks may match it.
const warmGoHeadMark = "warm-go-head"

// WarmGoHead is the last main head a land gave a tree the Go checks had passed on, "" before the first.
func (s *Store) WarmGoHead(ctx context.Context) (string, error) {
	var head string

	err := s.db.QueryRowContext(ctx, `SELECT value FROM mark WHERE name = ?`, warmGoHeadMark).Scan(&head)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("warm go head: %w", err)
	}

	return head, nil
}

// SetWarmGoHead records head as a main head whose Go checks need no warm run.
func (s *Store) SetWarmGoHead(ctx context.Context, head string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`,
		warmGoHeadMark, head, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("set warm go head: %w", err)
	}

	return nil
}

// warmLintMark names the mark of WarmLint; no prune of marks may match it.
const warmLintMark = "warm-lint"

// WarmLint is the last main head the full lint judged and the start of its last counted run, "" and 0 before the first.
func (s *Store) WarmLint(ctx context.Context) (head string, at int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value, at FROM mark WHERE name = ?`, warmLintMark).Scan(&head, &at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", 0, fmt.Errorf("warm lint: %w", err)
	}

	return head, at, nil
}

// SetWarmLint records head as the last main head the full lint judged and at as its last counted run's start.
func (s *Store) SetWarmLint(ctx context.Context, head string, at int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`,
		warmLintMark, head, at)
	if err != nil {
		return fmt.Errorf("set warm lint: %w", err)
	}

	return nil
}

// Feed is the item events of the item (0: every item) after seq, oldest first, at most limit (0: all).
func (s *Store) Feed(ctx context.Context, item, after int64, limit int) ([]journal.Event, error) {
	return journal.List(ctx, s.db, &journal.Query{After: after, Item: item, Kinds: events(), Limit: limit})
}

// Prepared journals an ended preview preparation of the item's step.
func (s *Store) Prepared(ctx context.Context, item int64, step, outcome string) error {
	_, err := journal.Record(ctx, s.db, &journal.Event{At: s.now().Unix(), Kind: EventPrepared, Actor: RolePatrol, Item: item,
		Payload: journal.JSON(map[string]string{keyStep: step, keyOutcome: outcome})})
	if err != nil {
		return fmt.Errorf("item %d: %w", item, err)
	}

	return nil
}

type txn struct {
	*sql.Tx

	at       int64
	bounds   Bounds
	noReview func(repo string) bool
}

// Accepted is an issue's newest accept: its feed seq, its attempt, the newest step and ask then, who and why.
type Accepted struct {
	Seq, After, Ask int64
	Attempt         int
	Actor, Text     string
}

// Acceptance is what Accept records: the actor and why, the comments from before Before (0: all) it answers, and the
// child issue holding the accepted findings, nil for none.
type Acceptance struct {
	Actor, Text string
	Before      int64
	Child       *NewItem
}

// Accept records that actor took the issue as it stands and returns the child's id: open asks close, comments are
// answered and a user-stopped issue returns to work in the same attempt.
func (s *Store) Accept(ctx context.Context, id int64, a *Acceptance) (child int64, err error) {
	if !slices.Contains(authors(), a.Actor) {
		return 0, invalid("author %q", a.Actor)
	}

	err = s.change(ctx, func(t *txn) error {
		var cerr error

		child, cerr = t.accept(ctx, id, a)

		return cerr
	})

	return child, err
}

func (t *txn) accept(ctx context.Context, id int64, a *Acceptance) (int64, error) {
	state, attempt, err := t.acceptable(ctx, id)
	if err != nil {
		return 0, err
	}

	if serr := t.settleAsks(ctx, id, a, state); serr != nil {
		return 0, serr
	}

	var child int64

	if a.Child != nil {
		if child, err = t.file(ctx, a.Child); err != nil {
			return 0, err
		}
	}

	var after, ask int64

	err = t.QueryRowContext(ctx, `SELECT coalesce((SELECT max(id) FROM item_step WHERE item = ?), 0),
		`+bus.LastQuestion, id, id).Scan(&after, &ask)
	if err != nil {
		return 0, fmt.Errorf("item %d steps: %w", id, err)
	}

	if terr := t.touch(ctx, id); terr != nil {
		return 0, terr
	}

	first, _, _ := strings.Cut(strings.TrimSpace(a.Text), "\n")
	payload := map[string]any{keyAttempt: attempt, keyAfter: after, keyAsk: ask, "child": child, keyText: strings.TrimSpace(first)}

	return child, t.log(ctx, EventAccepted, a.Actor, id, 0, payload)
}

// acceptable is the state and attempt of an issue in work, asking or waiting for the user.
func (t *txn) acceptable(ctx context.Context, id int64) (state State, attempt int, err error) {
	var (
		kind   Kind
		reason string
	)

	err = t.QueryRowContext(ctx, `SELECT kind, state, waiting_reason, attempt FROM item WHERE id = ?`, id).
		Scan(&kind, &state, &reason, &attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return "", 0, fmt.Errorf("item %d: %w", id, err)
	}

	if !acceptAllowed(kind, state, reason) {
		return "", 0, fmt.Errorf("%w: #%d is %s", ErrState, id, state)
	}

	return state, attempt, nil
}

// settleAsks closes the open asks, answers the comments and puts a stopped issue back to work in its attempt.
func (t *txn) settleAsks(ctx context.Context, id int64, a *Acceptance, state State) error {
	if err := t.closeQuestions(ctx, id); err != nil {
		return err
	}

	if aerr := t.answerBefore(ctx, id, a); aerr != nil {
		return aerr
	}

	if state == StateWorking {
		return nil
	}

	return t.setStateKeep(ctx, id, a.Actor, StateWorking, Waiting{})
}

// closeQuestions leaves the open questions of an item unanswerable; they read AnswerKey `-`.
func (t *txn) closeQuestions(ctx context.Context, id int64) error {
	_, err := bus.CloseQuestions(ctx, t, bus.Topic{Item: id}, "closed", "patrol", t.at)
	if err != nil {
		return fmt.Errorf("item %d questions: %w", id, err)
	}

	return nil
}

// closeSettled closes every open question, action and check of an item that ends, with reason.
func (t *txn) closeSettled(ctx context.Context, id int64, reason string) error {
	if _, err := bus.CloseAbout(ctx, t, bus.Topic{Item: id}, reason, RolePatrol, t.at); err != nil {
		return fmt.Errorf("item %d rows: %w", id, err)
	}

	return nil
}

// closeAsks is closeQuestions for the callers that name asks.
func (t *txn) closeAsks(ctx context.Context, id int64) error { return t.closeQuestions(ctx, id) }

// acceptAllowed: an issue in work, asking or waiting for the user.
func acceptAllowed(kind Kind, state State, reason string) bool {
	if kind != KindIssue {
		return false
	}

	return state == StateWorking || state == StateAsking || state == StateWaiting && reason == WaitUserAction
}

// answerBefore answers the user's comments from before a.Before as Retry does; a text with none to answer is the actor's comment.
func (t *txn) answerBefore(ctx context.Context, id int64, a *Acceptance) error {
	text := strings.TrimSpace(a.Text)

	all, err := comments(ctx, t, id)
	if err != nil {
		return err
	}

	open := slices.DeleteFunc(Unanswered(all), func(c Comment) bool { return a.Before != 0 && c.At >= a.Before })
	if len(open) == 0 {
		if text == "" {
			return nil
		}

		_, err = t.addComment(ctx, id, a.Actor, text, 0)

		return err
	}

	return t.answerAll(ctx, id, replyAuthor(a.Actor), "Skipped to Land.", text, open)
}

// Accepted is the item's newest accept, nil for none.
func (s *Store) Accepted(ctx context.Context, id int64) (*Accepted, error) {
	var a Accepted

	err := s.db.QueryRowContext(ctx, `SELECT seq, coalesce(payload ->> 'attempt', 0), coalesce(payload ->> 'after', 0),
		coalesce(payload ->> 'ask', 0), actor, coalesce(payload ->> 'text', '') FROM event WHERE item = ? AND kind = ?
		ORDER BY seq DESC LIMIT 1`, id, EventAccepted).
		Scan(&a.Seq, &a.Attempt, &a.After, &a.Ask, &a.Actor, &a.Text)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // no accept is no error
	}

	if err != nil {
		return nil, fmt.Errorf("accepted: %w", err)
	}

	return &a, nil
}

// AcceptedFindings are the findings the user accepted at a Ship or Land ask, oldest first.
func (s *Store) AcceptedFindings(ctx context.Context, id int64) ([]contract.Finding, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT coalesce(payload -> 'findings', '') FROM event
		WHERE item = ? AND kind = ? ORDER BY seq`, id, EventFindings)
	if err != nil {
		return nil, fmt.Errorf("accepted findings of #%d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	var out []contract.Finding

	for rows.Next() {
		var raw string

		if err = rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("accepted findings of #%d: %w", id, err)
		}

		var fs []contract.Finding
		if raw != "" {
			if err = json.Unmarshal([]byte(raw), &fs); err != nil {
				return nil, fmt.Errorf("accepted findings of #%d: %w", id, err)
			}
		}

		out = append(out, fs...)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("accepted findings of #%d: %w", id, err)
	}

	return out, nil
}

// Ahead are the resumed issues: ones the user resumed that have started no step since.
func (s *Store) Ahead(ctx context.Context) (resumed []int64, err error) {
	return s.ids(ctx, `SELECT i.id FROM item i
		JOIN event r ON r.seq = (SELECT max(seq) FROM event WHERE item = i.id AND kind = ? AND actor = ?
			AND payload ->> 'from' = 'waiting' AND payload ->> 'to' = 'groomed')
		WHERE i.kind = 'issue' AND i.state IN ('groomed', 'working')
		AND NOT EXISTS (SELECT 1 FROM event WHERE item = i.id AND kind = ? AND seq > r.seq) ORDER BY i.id`,
		EventState, AuthorUser, EventStarted)
}

// Leveled are the open issues past their groom whose level is one of levels, by id.
func (s *Store) Leveled(ctx context.Context, levels []string) ([]int64, error) {
	if len(levels) == 0 {
		return nil, nil
	}

	names, err := json.Marshal(levels)
	if err != nil {
		return nil, fmt.Errorf("leveled: %w", err)
	}

	return s.ids(ctx, `SELECT id FROM item WHERE kind = 'issue' AND state IN ('groomed', 'waiting', 'working', 'asking')
		AND level IN (SELECT value FROM json_each(?)) ORDER BY id`, string(names))
}

// FirstTakes is the journal seq of each issue's first move to working; an issue never taken is absent.
func (s *Store) FirstTakes(ctx context.Context, ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(ids) == 0 {
		return out, nil
	}

	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("first takes: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT item, min(seq) FROM event
		WHERE kind = ? AND payload ->> 'to' = ? AND item IN (SELECT value FROM json_each(?)) GROUP BY item`,
		EventState, StateWorking, string(list))
	if err != nil {
		return nil, fmt.Errorf("first takes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var id, seq int64

		if err = rows.Scan(&id, &seq); err != nil {
			return nil, fmt.Errorf("first takes: %w", err)
		}

		out[id] = seq
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("first takes: %w", err)
	}

	return out, nil
}

// LastTriage is when the newest triage step started, 0 for none.
func (s *Store) LastTriage(ctx context.Context) (int64, error) {
	var at int64

	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(started), 0) FROM item_step WHERE step = ?`, StepTriage).Scan(&at); err != nil {
		return 0, fmt.Errorf("last triage: %w", err)
	}

	return at, nil
}

// TriagePending says agent holds a triage message of issue id that no run has finished.
func (s *Store) TriagePending(ctx context.Context, agent string, id int64) (bool, error) {
	return bus.TriagePending(ctx, s.db, agent, id)
}

// Triaging are the issues an open run of agent triages, sorted.
func (s *Store) Triaging(ctx context.Context, agent string) ([]int64, error) {
	return bus.Triaging(ctx, s.db, agent)
}

// GroomedSince are the open issues past their intake whose first groom ended at since or later.
func (s *Store) GroomedSince(ctx context.Context, since int64) ([]int64, error) {
	return s.ids(ctx, `SELECT DISTINCT i.id FROM item i JOIN item_step s ON s.item = i.id
		WHERE i.kind = 'issue' AND i.state IN ('groomed', 'waiting', 'working', 'asking')
		AND s.step = ? AND s.attempt = 0 AND s.result = ? AND s.ended >= ? ORDER BY i.id`, StepGroom, ResGroomed, since)
}

func (s *Store) readDB() *sql.DB {
	if s.ro != nil {
		return s.ro
	}

	return s.db
}

func (s *Store) ids(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("ahead: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []int64

	for rows.Next() {
		var id int64

		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("ahead: %w", err)
		}

		out = append(out, id)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("ahead: %w", err)
	}

	return out, nil
}

func (s *Store) change(ctx context.Context, fn func(*txn) error) error {
	return store.Tx(ctx, s.db, func(_ context.Context, tx *sql.Tx) error {
		return fn(&txn{Tx: tx, at: s.now().Unix(), bounds: s.bounds, noReview: s.noReview})
	})
}

// answerAll replies to each comment; the first reply holds text when there is one.
func (t *txn) answerAll(ctx context.Context, id int64, who, line, text string, open []Comment) error {
	for k := range open {
		body := line
		if k == 0 && text != "" {
			body = text
		}

		if _, err := t.addComment(ctx, id, who, body, open[k].ID); err != nil {
			return err
		}
	}

	return nil
}

// answerRetry answers the item's open comments from before `before` for a retry of step; the text goes to the first.
func (t *txn) answerRetry(ctx context.Context, id int64, actor, step, text string, before int64) error {
	// The user's own note is their comment, which patrol answers: a reply by the user would stay open.
	if actor == AuthorUser && text != "" {
		if _, err := t.addComment(ctx, id, actor, text, 0); err != nil {
			return err
		}

		text = ""
	}

	all, err := comments(ctx, t, id)
	if err != nil {
		return err
	}

	open := slices.DeleteFunc(Unanswered(all), func(c Comment) bool { return before != 0 && c.At >= before })
	if len(open) == 0 && text != "" {
		_, err = t.addKindedComment(ctx, id, actor, CmtRerun, nil, text, 0)

		return err
	}

	return t.answerAll(ctx, id, replyAuthor(actor), "Rerunning "+step+".", text, open)
}

// reopenTeamReview turns the part's team review back on and keeps detail, when set, as the threads it ends with.
func (t *txn) reopenTeamReview(ctx context.Context, id int64, detail string) error {
	i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, id))
	if err != nil {
		return fmt.Errorf("item %d: %w", id, err)
	}

	if i.Kind != KindPart {
		return invalid("#%d is no part", id)
	}

	i.Shape.TeamReview = true

	if err = t.setShape(ctx, id, &i.Shape); err != nil || detail == "" {
		return err
	}

	raw, err := json.Marshal(Output{Report: detail})
	if err != nil {
		return fmt.Errorf("early %s of %d: %w", StepTeamReview, id, err)
	}

	_, err = t.ExecContext(ctx, `INSERT INTO item_early (item, step, result, output, at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (item, step) DO UPDATE SET result = excluded.result, output = excluded.output, at = excluded.at
		WHERE NOT (item_early.result = ? AND excluded.result = ?)`, id, StepTeamReview, ResThreads, string(raw), t.at,
		ResThreads, ResApproved)
	if err != nil {
		return fmt.Errorf("keep early %s of %d: %w", StepTeamReview, id, err)
	}

	return nil
}

func (t *txn) markRetried(ctx context.Context, id int64, actor, step string) error {
	return t.markRetriedText(ctx, id, actor, step, "")
}

// retryOf is what a retry reads of its item.
type retryOf struct {
	kind    Kind
	state   State
	reason  string
	attempt int
}

// markRetriedText is markRetried that keeps a non-empty text on the event.
func (t *txn) markRetriedText(ctx context.Context, id int64, actor, step, text string) error {
	var c retryOf

	err := t.QueryRowContext(ctx, `SELECT kind, state, waiting_reason, attempt FROM item WHERE id = ?`, id).
		Scan(&c.kind, &c.state, &c.reason, &c.attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return fmt.Errorf("item %d: %w", id, err)
	}

	var ship []int64

	if !retryAllowed(c.kind, step, c.state, c.reason) {
		if ship, err = t.replaceableShip(ctx, id, actor, step, &c); err != nil {
			return err
		}

		if len(ship) == 0 {
			return fmt.Errorf("%w: %s does not run on #%d while it is %s", ErrState, step, id,
				strings.TrimSpace(string(c.state)+" "+c.reason))
		}
	}

	if rerr := t.refuseOpenChecks(ctx, id, step); rerr != nil {
		return rerr
	}

	if serr := t.stopAwaits(ctx, id, c.kind, step); serr != nil {
		return serr
	}

	if berr := t.backToTriage(ctx, id, actor, step, &c); berr != nil {
		return berr
	}

	if rerr := t.replaceShip(ctx, id, actor, step, ship); rerr != nil {
		return rerr
	}

	var after int64

	err = t.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM item_step WHERE item = ?`, id).Scan(&after)
	if err != nil {
		return fmt.Errorf("item %d steps: %w", id, err)
	}

	if err := t.touch(ctx, id); err != nil {
		return err
	}

	payload := map[string]any{keyStep: step, keyAfter: after}
	if text != "" {
		payload[keyText] = text
	}

	return t.log(ctx, EventRetried, actor, id, 0, payload)
}

// replaceableShip is the open asks a foreman's plan or code retry of an asking part replaces: none unless all offer Ship.
func (t *txn) replaceableShip(ctx context.Context, id int64, actor, step string, c *retryOf) ([]int64, error) {
	if actor != RoleForeman || c.kind != KindPart || c.state != StateAsking || step != StepPlan && step != StepCode {
		return nil, nil
	}

	rows, err := bus.ItemQuestions(ctx, t, id)
	if err != nil {
		return nil, fmt.Errorf("asks of #%d: %w", id, err)
	}

	var ship []int64

	for i := range rows {
		a, aerr := askOfQuestion(&rows[i])
		if aerr != nil {
			return nil, fmt.Errorf("asks of #%d: %w", id, aerr)
		}

		if a.Answered != 0 {
			continue
		}

		if !slices.ContainsFunc(a.Options, func(o Option) bool { return o.Action == ActShip }) {
			return nil, nil
		}

		ship = append(ship, a.ID)
	}

	return ship, nil
}

// replaceShip closes the Ship asks a retry of step replaces and puts the part back to work.
func (t *txn) replaceShip(ctx context.Context, id int64, actor, step string, asks []int64) error {
	for _, ask := range asks {
		if _, err := bus.Close(ctx, t, ask, "a retry of "+step+" replaced it", actor, t.at); err != nil {
			return fmt.Errorf("close ask %d: %w", ask, err)
		}

		body := fmt.Sprintf("The retry of %s replaced Ship ask %d: the old diff is not shipped.", step, ask)
		if _, err := t.addComment(ctx, id, RolePatrol, body, 0); err != nil {
			return err
		}
	}

	if len(asks) == 0 {
		return nil
	}

	return t.setState(ctx, id, actor, StateWorking, Waiting{})
}

// refuseOpenChecks refuses a retry of checks while the item's checks run: nothing cancels the open step.
func (t *txn) refuseOpenChecks(ctx context.Context, id int64, step string) error {
	if step != StepChecks {
		return nil
	}

	var open int64

	err := t.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM item_step WHERE item = ? AND step = ? AND ended = 0`,
		id, StepChecks).Scan(&open)
	if err != nil {
		return fmt.Errorf("item %d open checks: %w", id, err)
	}

	if open != 0 {
		return fmt.Errorf("%w: checks of #%d still run as step %d; retry once it ends", ErrState, id, open)
	}

	return nil
}

// backToTriage makes a groomed or dep-waiting issue new again for a triage; one past an attempt, whose intake steps
// a new triage would not join, is refused.
func (t *txn) backToTriage(ctx context.Context, id int64, actor, step string, c *retryOf) error {
	if c.kind != KindIssue || step != StepTriage || c.state != StateGroomed && (c.state != StateWaiting || c.reason != WaitDep) {
		return nil
	}

	if c.attempt > 0 {
		return fmt.Errorf("%w: #%d was in work: retry groom instead", ErrState, id)
	}

	return t.setState(ctx, id, actor, StateNew, Waiting{})
}

// stopAwaits ends the open ci, team review and merged steps of a part whose code, plan or team review is retried: the
// flow holds a part for any open one. A part whose MR merged refuses the retry with ErrState.
func (t *txn) stopAwaits(ctx context.Context, id int64, kind Kind, step string) error {
	if kind != KindPart || step != StepCode && step != StepPlan && step != StepTeamReview {
		return nil
	}

	var merged int

	err := t.QueryRowContext(ctx, `SELECT count(*) FROM item_step WHERE item = ? AND step = ? AND result = ?`,
		id, StepMerged, ResMerged).Scan(&merged)
	if err != nil {
		return fmt.Errorf("item %d merged steps: %w", id, err)
	}

	if merged > 0 {
		return fmt.Errorf("%w: %s does not run on #%d: its MR merged", ErrState, step, id)
	}

	open, err := t.openWaits(ctx, id)
	if err != nil {
		return err
	}

	for _, sid := range open {
		end := &End{Result: ResStopped, Output: Output{Report: "a retry of " + step + " replaced this wait"}}
		if _, err = t.endStep(ctx, sid, end); err != nil {
			return err
		}
	}

	return nil
}

// openWaits is the ids of the item's open ci, team review and merged steps.
func (t *txn) openWaits(ctx context.Context, id int64) ([]int64, error) {
	rs, err := t.QueryContext(ctx, `SELECT id FROM item_step WHERE item = ? AND ended = 0 AND step IN (?, ?, ?) ORDER BY id`,
		id, StepCI, StepTeamReview, StepMerged)
	if err != nil {
		return nil, fmt.Errorf("item %d open waits: %w", id, err)
	}

	defer rs.Close()

	var open []int64

	for rs.Next() {
		var sid int64
		if err = rs.Scan(&sid); err != nil {
			return nil, fmt.Errorf("item %d open waits: %w", id, err)
		}

		open = append(open, sid)
	}

	if err = rs.Err(); err != nil {
		return nil, fmt.Errorf("item %d open waits: %w", id, err)
	}

	return open, nil
}

func (t *txn) log(ctx context.Context, kind, actor string, item, step int64, payload any) error {
	return t.record(ctx, &journal.Event{At: t.at, Kind: kind, Actor: actor, Item: item, Step: step}, payload)
}

// logTask journals on the task's journal too; a part's events go there.
func (t *txn) logTask(ctx context.Context, kind, actor, task string, item int64, payload any) error {
	return t.record(ctx, &journal.Event{At: t.at, Kind: kind, Actor: actor, Task: task, Item: item}, payload)
}

func (t *txn) record(ctx context.Context, e *journal.Event, payload any) error {
	if payload != nil {
		e.Payload = journal.JSON(payload)
	}

	actor, session := journal.By(e.Actor)
	e.Actor, e.Session = actor, cmp.Or(e.Session, session)

	seq, err := journal.Record(ctx, t.Tx, e)
	e.Seq = seq

	return err
}

func (t *txn) touch(ctx context.Context, id int64) error {
	res, err := t.ExecContext(ctx, `UPDATE item SET updated = ? WHERE id = ?`, t.at, id)
	if err != nil {
		return fmt.Errorf("item %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w %d", ErrNoItem, id)
	}

	return nil
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// userLanguage is the user's language; "" without UseLanguage, which turns the script rule off.
func (s *Store) userLanguage() string {
	if s.lang == nil {
		return ""
	}

	return s.lang()
}
