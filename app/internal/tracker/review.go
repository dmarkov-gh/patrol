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

	"patrol/internal/contract"
	"patrol/internal/forge"
)

// Extra is an item's MR facts and what patrol and the user did on it.
type Extra struct {
	Author  string `json:"author,omitempty"`
	Head    string `json:"head,omitempty"`     // the MR's head as the last poll saw it
	Base    string `json:"base,omitempty"`     // where the head left the target branch, at the last prepare
	ReplyAt string `json:"reply_at,omitempty"` // the newest reply read: told the inspector or given a review step
	Auto    bool   `json:"auto,omitempty"`     // patrol approved it under an approve rule
	// Commented says patrol posted under a comment rule; Unseen, that a rule acted and the user has not seen it.
	Commented bool `json:"commented,omitempty"`
	Unseen    bool `json:"unseen,omitempty"`
	// Replies are the answers on my threads and the author's comments, oldest first; RepliesRead, which SetExtra does not
	// write, is how many of them a finished review step has covered.
	Replies     []string `json:"replies,omitempty"`
	RepliesRead int      `json:"replies_read,omitempty"`
	Verdict     string   `json:"verdict,omitempty"` // the user's approve or need-work
	Ready       bool     `json:"ready,omitempty"`   // a part's MR is out of draft
	// KeepDraft holds a part's MR in draft until the user marks it ready.
	KeepDraft bool `json:"keep_draft,omitempty"`
	// Described is the description patrol last wrote to a part's MR.
	Described string `json:"described,omitempty"`
	// Reviewer is the comma-joined usernames a part's MR goes to, or NoReviewer: picked from a pool by code, else by
	// the user at Ship. Read it through Reviewers.
	Reviewer string `json:"reviewer,omitempty"`
	// Draft and Pipeline are a review MR's draft flag and head pipeline status as the last poll saw them.
	Draft    bool   `json:"draft,omitempty"`
	Pipeline string `json:"pipeline,omitempty"`
	// Skips are the steps of a part the user skipped, each with the user's reason.
	Skips map[string]string `json:"skips,omitempty"`
	// GateReplay is an issue's gate replay of the tree it judged.
	GateReplay *GateReplay `json:"gate_replay,omitempty"`
}

// Reviewers are the usernames of Reviewer; nil for none or NoReviewer.
func (x *Extra) Reviewers() []string {
	var names []string

	for name := range strings.SplitSeq(x.Reviewer, ",") {
		if name = strings.TrimSpace(name); name != "" && name != NoReviewer {
			names = append(names, name)
		}
	}

	return names
}

// Unread are the replies no finished review step has covered.
func (x *Extra) Unread() []string {
	return x.Replies[min(max(x.RepliesRead, 0), len(x.Replies)):]
}

// ReviewerText is names as Extra.Reviewer stores them.
func ReviewerText(names []string) string {
	return strings.Join(names, ",")
}

// checkReviewers checks a ship answer's text against the option's pick: NoReviewer alone, or distinct names of it.
func checkReviewers(pick []string, text string) error {
	if (text == "" && len(pick) == 0) || (text == NoReviewer && len(pick) > 0) {
		return nil
	}

	names := strings.Split(text, ",")
	for i, name := range names {
		name = strings.TrimSpace(name)
		if len(pick) == 0 || name == "" || name == NoReviewer || !slices.Contains(pick, name) ||
			slices.ContainsFunc(names[:i], func(n string) bool { return strings.TrimSpace(n) == name }) {
			return invalid("option takes names of %v, not %q", pick, text)
		}
	}

	return nil
}

// GateReplay is the gate verdicts of recent audited calls, the worktree's build against the running one (Commit);
// Skipped calls are redacted or lack their session facts, and Error is a failed build or replay, whose lists say nothing.
type GateReplay struct {
	Tree         string      `json:"tree"`
	Commit       string      `json:"commit,omitempty"`
	Judged       int         `json:"judged"`
	Skipped      int         `json:"skipped"`
	NewlyAllowed []GateDrift `json:"newly_allowed,omitempty"`
	NewlyRefused []GateDrift `json:"newly_refused,omitempty"`
	Error        string      `json:"error,omitempty"`
	// Defaults are the config keys whose value in effect differs between the worktree's build and its main;
	// DefaultsError says they were not compared.
	Defaults      []DefaultChange `json:"defaults,omitempty"`
	DefaultsError string          `json:"defaults_error,omitempty"`
	DefaultsMS    int64           `json:"defaults_ms,omitempty"`
}

// DefaultChange is a config key with another value in effect: Was by the build of main, Value by the worktree's.
type DefaultChange struct {
	Feature string `json:"feature"`
	Key     string `json:"key"`
	Was     string `json:"was"`
	Value   string `json:"value"`
	Builtin string `json:"builtin"`
	Doc     string `json:"doc,omitempty"`
	Zero    string `json:"zero,omitempty"`
	Store   string `json:"store"`
	Set     bool   `json:"set"`
}

// GateDrift is a command the two builds judge otherwise: Was the running one's verdict, Now and Reason the worktree's.
type GateDrift struct {
	Command string `json:"command"`
	Was     string `json:"was"`
	Now     string `json:"now"`
	Reason  string `json:"reason,omitempty"`
}

// Finding statuses of a review.
const (
	FindingKept    = ""
	FindingPicked  = "picked"
	FindingPosted  = "posted"
	FindingDropped = "dropped"
	FindingRefuted = "refuted"
)

// Finding is one stored finding of a review, numbered from 1 per item.
type Finding struct {
	contract.Finding

	N      int    `json:"n"`
	Step   int64  `json:"step"`
	Status string `json:"status"`
}

// MRReview is an MR to review as the poll saw it; Rebased says its new head carries the old head's patches.
type MRReview struct {
	MR, Repo, Branch, Title, Author, Head string
	Rebased                               bool
	Draft                                 bool
	Pipeline                              string // the head pipeline's status; "" without one
	Approved                              bool   // the user approved the MR in GitLab; not stored
}

// EventReview is a review's MR facts changing.
const EventReview = "item.review"

// UpsertReview files the MR as a new review or updates the open one; a new head starts a new attempt, or holds the
// review while its MR is gated until a later poll finds it clear; pushed says an attempt started.
func (s *Store) UpsertReview(ctx context.Context, m *MRReview) (id int64, pushed bool, err error) {
	err = s.change(ctx, func(t *txn) error {
		i, ferr := t.reviewOf(ctx, m.MR)
		if errors.Is(ferr, ErrNoItem) {
			id, ferr = t.fileReview(ctx, m)

			return ferr
		}

		if ferr != nil {
			return ferr
		}

		id = i.ID
		pushed, ferr = t.updateReview(ctx, &i, m)

		return ferr
	})

	return id, pushed, err
}

func (t *txn) updateReview(ctx context.Context, i *Item, m *MRReview) (bool, error) {
	moved := i.Extra.Head != "" && i.Extra.Head != m.Head && !m.Rebased
	sha := reviewedAfter(i, m)
	pipeline := pipelineAfter(i, m)

	i.Extra.Author, i.Extra.Head, i.Extra.Draft, i.Extra.Pipeline = m.Author, m.Head, m.Draft, pipeline

	if moved {
		i.Extra.Auto, i.Extra.Commented, i.Extra.Unseen, i.Extra.Verdict = false, false, false, ""
	}

	x := &i.Extra

	// A review not yet started follows its checkout; a started one keeps the worktree its repo placed.
	if i.State == StateNew && m.Repo != "" {
		i.Repo = m.Repo
	}

	if _, err := t.ExecContext(ctx, `UPDATE item SET title = ?, repo = ?, branch = ?, sha = ?, author = ?, head = ?, draft = ?,
		pipeline = ?, auto = ?, commented = ?, unseen = ?, verdict = ?, updated = ? WHERE id = ?`, cmp.Or(m.Title, i.Title),
		i.Repo, m.Branch, sha, m.Author, m.Head, m.Draft, pipeline, x.Auto, x.Commented, x.Unseen, x.Verdict, t.at,
		i.ID); err != nil {
		return false, fmt.Errorf("review %d: %w", i.ID, err)
	}

	return t.afterPoll(ctx, i, moved)
}

// afterPoll holds the review while its MR is gated, releases it when clear, and leaves a user-stopped one alone.
func (t *txn) afterPoll(ctx context.Context, i *Item, moved bool) (bool, error) {
	gated := i.Extra.WaitsOnMR()

	switch {
	case i.State == StateWontfix:
		return false, t.setState(ctx, i.ID, RolePatrol, StateNew, Waiting{})
	case i.waitsFor(WaitUserAction):
		return false, nil
	case i.waitsFor(WaitMR):
		return t.releaseReview(ctx, i, gated)
	case moved && gated:
		return false, t.holdReview(ctx, i)
	case moved:
		return t.pushed(ctx, i)
	case i.Extra.Draft && i.holdsOnDraft():
		return false, t.holdReview(ctx, i)
	}

	return false, nil
}

func (i *Item) waitsFor(reason string) bool {
	return i.State == StateWaiting && i.Waiting.Reason == reason
}

// releaseReview takes a review waiting for its MR back to work once the MR is clear.
func (t *txn) releaseReview(ctx context.Context, i *Item, gated bool) (bool, error) {
	if gated {
		return false, nil
	}

	return true, t.setState(ctx, i.ID, RolePatrol, StateWorking, Waiting{})
}

// holdsOnDraft says a review in work at a level that posts or approves stops when its MR turns draft; a pick at level
// review stays with the user.
func (i *Item) holdsOnDraft() bool {
	return (i.State == StateWorking || i.State == StateAsking) && i.Shape.Level != "" && i.Shape.Level != LevelReview
}

// pipelineAfter is the pipeline status to store: a head with none seen for the first time is pending, as its pipeline
// may not have started; the same head with none again has no CI.
func pipelineAfter(i *Item, m *MRReview) string {
	if m.Pipeline != "" {
		return m.Pipeline
	}

	if i != nil && i.Extra.Head == m.Head {
		return ""
	}

	return forge.StatusPending
}

// holdReview leaves a taken review waiting for its MR's draft, unfinished or failed pipeline; asks close and a running attempt goes stale.
func (t *txn) holdReview(ctx context.Context, i *Item) error {
	if i.State == StateNew {
		return nil
	}

	if err := t.setState(ctx, i.ID, RolePatrol, StateWaiting, Waiting{Reason: WaitMR, Ref: i.MR}); err != nil {
		return err
	}

	if i.State == StateWorking || i.State == StateAsking {
		if _, err := t.ExecContext(ctx, `UPDATE item SET attempt = attempt + 1, move = '' WHERE id = ?`, i.ID); err != nil {
			return fmt.Errorf("review %d: %w", i.ID, err)
		}
	}

	return t.closeQuestions(ctx, i.ID)
}

// WaitsOnMR says the MR is a draft or its head pipeline has not finished or has failed.
func (x *Extra) WaitsOnMR() bool {
	return x.Draft || x.Pipeline == forge.StatusFailed || x.Pipeline != "" && !forge.PipelineFinished(x.Pipeline)
}

// pushed starts a new attempt in work of a taken review whose head moved; false for a new one.
func (t *txn) pushed(ctx context.Context, i *Item) (bool, error) {
	switch i.State { //nolint:exhaustive // a new review is reviewed at its head when taken
	case StateWaiting, StateDone:
		return true, t.setState(ctx, i.ID, RolePatrol, StateWorking, Waiting{})
	case StateWorking, StateAsking:
		return true, t.restart(ctx, i)
	}

	return false, nil
}

// restart starts a new attempt of a review in work; the runner stops the steps the old one left running.
func (t *txn) restart(ctx context.Context, i *Item) error {
	if _, err := t.ExecContext(ctx, `UPDATE item SET state = ?, attempt = attempt + 1, move = '', updated = ? WHERE id = ?`,
		StateWorking, t.at, i.ID); err != nil {
		return fmt.Errorf("review %d: %w", i.ID, err)
	}

	if err := t.closeQuestions(ctx, i.ID); err != nil {
		return fmt.Errorf("review %d: %w", i.ID, err)
	}

	return t.log(ctx, EventState, RolePatrol, i.ID, 0, map[string]any{keyFrom: i.State, keyTo: StateWorking, keyWaiting: Waiting{}})
}

// ReviewAgain is the user's new attempt at level review of a review that is done or waits for its author. Auto and an
// approve verdict stay: they mark an approval that stands on the MR.
func (s *Store) ReviewAgain(ctx context.Context, id int64, note string) error {
	return s.change(ctx, func(t *txn) error {
		i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, id))
		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if !i.Again() {
			return fmt.Errorf("%w: #%d is a %s, not a review done or waiting for its author", ErrState, id,
				strings.TrimSpace(fmt.Sprintf("%s %s %s", i.Kind, i.State, i.Waiting.Reason)))
		}

		i.Shape.Level = LevelReview
		if serr := t.setShape(ctx, id, &i.Shape); serr != nil {
			return serr
		}

		if _, err = t.ExecContext(ctx, `UPDATE item SET commented = 0, unseen = 0,
			verdict = CASE WHEN verdict = ? THEN '' ELSE verdict END WHERE id = ?`, contract.VerdictNeedWork, id); err != nil {
			return fmt.Errorf("review %d: %w", id, err)
		}

		if serr := t.setState(ctx, id, AuthorUser, StateWorking, Waiting{}); serr != nil {
			return serr
		}

		return t.startByHand(ctx, id, note)
	})
}

// Again says the user may start the review again: it is done or waits for its author.
func (i *Item) Again() bool {
	return i.Kind == KindReview && (i.State == StateDone || i.waitsFor(WaitAuthor))
}

// StartByHand pins a review the user took against the intake and keeps their note, when any, answered by patrol.
func (s *Store) StartByHand(ctx context.Context, id int64, note string) error {
	return s.change(ctx, func(t *txn) error { return t.startByHand(ctx, id, note) })
}

func (t *txn) startByHand(ctx context.Context, id int64, note string) error {
	if _, err := t.ExecContext(ctx, `UPDATE item SET run = ?, updated = ? WHERE id = ?`, RunStart, t.at, id); err != nil {
		return fmt.Errorf("review %d: %w", id, err)
	}

	if err := t.log(ctx, EventControl, AuthorUser, id, 0, map[string]any{keyRun: RunStart}); err != nil {
		return err
	}

	if note = strings.TrimSpace(note); note == "" {
		return nil
	}

	return t.answerRetry(ctx, id, AuthorUser, StepReview, note, 0)
}

// reviewedAfter is the head the review read once the poll's head came: a rebase that kept the patches keeps it read.
func reviewedAfter(i *Item, m *MRReview) string {
	if m.Rebased && i.SHA != "" && i.SHA == i.Extra.Head {
		return m.Head
	}

	return i.SHA
}

// ReviewByMR is the newest review of the MR.
func (s *Store) ReviewByMR(ctx context.Context, mr string) (Item, error) {
	var i Item

	err := s.change(ctx, func(t *txn) error {
		var err error

		i, err = t.reviewOf(ctx, mr)

		return err
	})

	return i, err
}

// reviewOf is the newest review of the MR.
func (t *txn) reviewOf(ctx context.Context, mr string) (Item, error) {
	i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE kind = 'review' AND mr = ?
		ORDER BY id DESC LIMIT 1`, mr))
	if errors.Is(err, sql.ErrNoRows) {
		return i, fmt.Errorf("%w: review of %s", ErrNoItem, mr)
	}

	if err != nil {
		return i, fmt.Errorf("review of %s: %w", mr, err)
	}

	return i, nil
}

func (t *txn) fileReview(ctx context.Context, m *MRReview) (int64, error) {
	id, err := t.file(ctx, &NewItem{Kind: KindReview, Origin: OriginArea + RoleInspector, Repo: m.Repo, Branch: m.Branch,
		Title: m.Title})
	if err != nil {
		return 0, err
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET mr = ?, author = ?, head = ?, draft = ?, pipeline = ? WHERE id = ?`, m.MR,
		m.Author, m.Head, m.Draft, pipelineAfter(nil, m), id); err != nil {
		return 0, fmt.Errorf("review %d: %w", id, err)
	}

	return id, nil
}

func repliesJSON(x *Extra) string {
	if x.Replies == nil {
		return "[]"
	}

	raw, _ := json.Marshal(x.Replies) //nolint:errchkjson // plain strings

	return string(raw)
}

func gateReplayJSON(x *Extra) string {
	if x.GateReplay == nil {
		return ""
	}

	raw, _ := json.Marshal(x.GateReplay) //nolint:errchkjson // plain strings and ints

	return string(raw)
}

func skipsJSON(x *Extra) string {
	if x.Skips == nil {
		return "{}"
	}

	raw, _ := json.Marshal(x.Skips) //nolint:errchkjson // plain strings

	return string(raw)
}

// SetExtra rewrites an item's extra through fn.
func (s *Store) SetExtra(ctx context.Context, id int64, actor string, fn func(*Extra)) error {
	return s.change(ctx, func(t *txn) error {
		i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, id))
		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		fn(&i.Extra)

		x := &i.Extra
		if _, err = t.ExecContext(ctx, `UPDATE item SET author = ?, head = ?, base = ?, reply_at = ?, replies = ?, verdict = ?,
			auto = ?, commented = ?, unseen = ?, ready = ?, draft = ?, pipeline = ?, reviewer = ?, described = ?, skips = ?,
			gate_replay = ?, keep_draft = ?, updated = ? WHERE id = ?`, x.Author, x.Head, x.Base, x.ReplyAt, repliesJSON(x), x.Verdict,
			x.Auto, x.Commented, x.Unseen, x.Ready, x.Draft, x.Pipeline, x.Reviewer, x.Described, skipsJSON(x), gateReplayJSON(x),
			x.KeepDraft, t.at, id); err != nil {
			return fmt.Errorf("item %d extra: %w", id, err)
		}

		return t.log(ctx, EventReview, actor, id, 0, i.Extra)
	})
}

// setReviewed records the head and the replies a review step read: the next one reviews only what came after them. The
// step's brief stored its replies before the step read them.
func (t *txn) setReviewed(ctx context.Context, id int64, sha string) error {
	if _, err := t.ExecContext(ctx, `UPDATE item SET sha = ?, replies_read = json_array_length(replies), updated = ?
		WHERE id = ? AND kind = 'review'`, sha, t.at, id); err != nil {
		return fmt.Errorf("review %d: %w", id, err)
	}

	return nil
}

// dropFailedReplay clears an item's stored gate replay when it failed, so the next tick replays the tree again.
func (t *txn) dropFailedReplay(ctx context.Context, id int64) error {
	if _, err := t.ExecContext(ctx, `UPDATE item SET gate_replay = '', updated = ? WHERE id = ?
		AND CASE WHEN gate_replay = '' THEN 0
			ELSE coalesce(json_extract(gate_replay, '$.error'), json_extract(gate_replay, '$.defaults_error'), '') != '' END`,
		t.at, id); err != nil {
		return fmt.Errorf("item %d gate replay: %w", id, err)
	}

	return nil
}

// EndReview ends a review's review step and, when it read the change, stores its findings and the head it read, at once.
func (s *Store) EndReview(ctx context.Context, st *Step, e *End) (bool, error) {
	ended := false

	err := s.change(ctx, func(t *txn) error {
		var err error

		if ended, err = t.endStep(ctx, st.ID, e); err != nil || !ended || e.Result != ResClean && e.Result != ResFindings {
			return err
		}

		if perr := t.putFindings(ctx, st.Item, st.ID, e.Output.Findings); perr != nil {
			return perr
		}

		return t.setReviewed(ctx, st.Item, e.Tree)
	})

	return ended, err
}

// GoneReviews settles the open reviews whose MR left the list: an untaken one wontfix, one waiting for its author done.
func (s *Store) GoneReviews(ctx context.Context, listed []string) ([]int64, error) {
	open, err := s.List(ctx, Filter{Kinds: []Kind{KindReview}, States: []State{StateNew, StateWaiting}})
	if err != nil {
		return nil, err
	}

	var gone []int64

	for k := range open {
		i := &open[k]
		if slices.Contains(listed, i.MR) {
			continue
		}

		if serr := s.SettleReview(ctx, i); serr != nil {
			return gone, serr
		}

		gone = append(gone, i.ID)
	}

	return gone, nil
}

// SettleReview closes an untaken review wontfix and one waiting for its author done; any other item is left as it is.
func (s *Store) SettleReview(ctx context.Context, i *Item) error {
	if i.Kind != KindReview {
		return nil
	}

	switch i.State { //nolint:exhaustive // any other state is not settled
	case StateNew:
		return s.SetState(ctx, i.ID, RolePatrol, StateWontfix, Waiting{})
	case StateWaiting:
		return s.SetState(ctx, i.ID, RolePatrol, StateDone, Waiting{})
	}

	return nil
}

// putFindings replaces the item's unposted open findings with a review step's. A number is never reused, and one the
// user or a refute settled is not stored again.
func (t *txn) putFindings(ctx context.Context, id, step int64, fs []contract.Finding) error {
	var n int
	if err := t.QueryRowContext(ctx, `SELECT coalesce(max(n), 0) FROM item_finding WHERE item = ?`, id).Scan(&n); err != nil {
		return fmt.Errorf("findings of %d: %w", id, err)
	}

	if _, err := t.ExecContext(ctx, `DELETE FROM item_finding WHERE item = ? AND status IN ('', 'picked')`, id); err != nil {
		return fmt.Errorf("findings of %d: %w", id, err)
	}

	settled, err := t.settledFindings(ctx, id)
	if err != nil {
		return err
	}

	for k := range fs {
		f := &fs[k]

		if slices.ContainsFunc(settled, func(g contract.Finding) bool { return contract.SameFinding(f, &g) }) {
			continue
		}

		n++

		_, err = t.ExecContext(ctx, `INSERT INTO item_finding (item, n, step, "check", severity, path, line, text, fix,
			confidence, verified) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, n, step, f.Check, f.Severity, f.Path, f.Line,
			f.Text, f.Fix, f.Confidence, f.Verified)
		if err != nil {
			return fmt.Errorf("finding %d of %d: %w", n, id, err)
		}
	}

	return nil
}

// settledFindings is what SameFinding reads of the item's posted, dropped and refuted findings.
func (t *txn) settledFindings(ctx context.Context, id int64) ([]contract.Finding, error) {
	rows, err := t.QueryContext(ctx, `SELECT severity, path, text FROM item_finding WHERE item = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("findings of %d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	var out []contract.Finding

	for rows.Next() {
		var f contract.Finding
		if err = rows.Scan(&f.Severity, &f.Path, &f.Text); err != nil {
			return nil, fmt.Errorf("findings of %d: %w", id, err)
		}

		out = append(out, f)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("findings of %d: %w", id, err)
	}

	return out, nil
}

// Findings is a review's stored findings in order; step 0 takes every step's.
func (s *Store) Findings(ctx context.Context, id, step int64) ([]Finding, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n, step, "check", severity, path, line, text, fix, confidence, verified, status
		FROM item_finding WHERE item = ? AND (? = 0 OR step = ?) ORDER BY n`, id, step, step)
	if err != nil {
		return nil, fmt.Errorf("findings of %d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	var out []Finding

	for rows.Next() {
		var f Finding

		if err = rows.Scan(&f.N, &f.Step, &f.Check, &f.Severity, &f.Path, &f.Line, &f.Text, &f.Fix, &f.Confidence, &f.Verified,
			&f.Status); err != nil {
			return nil, fmt.Errorf("findings of %d: %w", id, err)
		}

		out = append(out, f)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("findings of %d: %w", id, err)
	}

	return out, nil
}

// Reviewed is one review's news: the author's replies and the findings its review steps stored.
type Reviewed struct {
	Item     int64
	MR, Repo string
	Replies  []string
	Findings []Finding
}

// ReviewedSince lists the reviews with findings of a review step ended since the time or a reply that new, newest first;
// a review with only the reply has no findings.
func (s *Store) ReviewedSince(ctx context.Context, since int64) ([]Reviewed, error) {
	var out []Reviewed

	err := s.eachRow(ctx, `SELECT i.id, i.mr, i.repo, i.replies, coalesce(f.n, 0), coalesce(f.severity, ''),
			coalesce(f.text, ''), coalesce(f.status, '')
		FROM item i
		LEFT JOIN (item_finding f JOIN item_step s ON s.id = f.step AND s.step = ? AND s.ended >= ?) ON f.item = i.id
		WHERE i.kind = 'review' AND (f.n IS NOT NULL OR unixepoch(i.reply_at) >= ?)
		ORDER BY max(coalesce(max(s.ended) OVER (PARTITION BY i.id), 0), coalesce(unixepoch(i.reply_at), 0)) DESC,
			i.id DESC, f.n`, []any{StepReview, since, since}, func(scan func(...any) error) error {
		var (
			r       Reviewed
			f       Finding
			replies string
		)

		if err := scan(&r.Item, &r.MR, &r.Repo, &replies, &f.N, &f.Severity, &f.Text, &f.Status); err != nil {
			return err
		}

		if len(out) == 0 || out[len(out)-1].Item != r.Item {
			if err := json.Unmarshal([]byte(replies), &r.Replies); err != nil {
				return fmt.Errorf("replies of %d: %w", r.Item, err)
			}

			out = append(out, r)
		}

		if f.N > 0 {
			last := &out[len(out)-1]
			last.Findings = append(last.Findings, f)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reviewed since %d: %w", since, err)
	}

	return out, nil
}

// SetFindings moves the numbered findings to status; a posted one stays posted.
func (s *Store) SetFindings(ctx context.Context, id int64, ns []int, status string) error {
	if !slices.Contains([]string{FindingKept, FindingPicked, FindingPosted, FindingDropped, FindingRefuted}, status) {
		return invalid("finding status %q", status)
	}

	return s.change(ctx, func(t *txn) error {
		for _, n := range ns {
			res, err := t.ExecContext(ctx, `UPDATE item_finding SET status = ? WHERE item = ? AND n = ? AND status != 'posted'`,
				status, id, n)
			if err != nil {
				return fmt.Errorf("finding %d of %d: %w", n, id, err)
			}

			if k, _ := res.RowsAffected(); k == 0 {
				return invalid("#%d has no finding %d to set %s", id, n, cmp.Or(status, "kept"))
			}
		}

		return nil
	})
}

// EditFinding rewrites a finding's text before it is posted.
func (s *Store) EditFinding(ctx context.Context, id int64, n int, text string) error {
	return s.change(ctx, func(t *txn) error {
		res, err := t.ExecContext(ctx, `UPDATE item_finding SET text = ? WHERE item = ? AND n = ? AND status != 'posted'`, text, id, n)
		if err != nil {
			return fmt.Errorf("finding %d of %d: %w", n, id, err)
		}

		if k, _ := res.RowsAffected(); k == 0 {
			return invalid("#%d has no finding %d to edit", id, n)
		}

		return nil
	})
}

// RewriteFinding sets a finding's text and, when fix is not empty, its fix, unless it is posted.
func (s *Store) RewriteFinding(ctx context.Context, id int64, n int, text, fix string) error {
	return s.change(ctx, func(t *txn) error {
		res, err := t.ExecContext(ctx, `UPDATE item_finding SET text = ?, fix = coalesce(nullif(?, ''), fix)
			WHERE item = ? AND n = ? AND status != 'posted'`, text, fix, id, n)
		if err != nil {
			return fmt.Errorf("finding %d of %d: %w", n, id, err)
		}

		if k, _ := res.RowsAffected(); k == 0 {
			return invalid("#%d has no finding %d to rewrite", id, n)
		}

		return nil
	})
}

// Pick makes exactly the numbered findings of the review picked, the others it had picked kept.
func (s *Store) Pick(ctx context.Context, id int64, ns []int) error {
	return s.change(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `UPDATE item_finding SET status = '' WHERE item = ? AND status = 'picked'`, id); err != nil {
			return fmt.Errorf("picks of %d: %w", id, err)
		}

		for _, n := range ns {
			res, err := t.ExecContext(ctx, `UPDATE item_finding SET status = 'picked' WHERE item = ? AND n = ? AND status IN ('', 'picked')`,
				id, n)
			if err != nil {
				return fmt.Errorf("pick %d of %d: %w", n, id, err)
			}

			if k, _ := res.RowsAffected(); k == 0 {
				return invalid("#%d has no finding %d to pick", id, n)
			}
		}

		return nil
	})
}
