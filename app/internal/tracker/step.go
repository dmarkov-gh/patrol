package tracker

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

	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/store"
)

var ErrNoStep = errors.New("no such step")

// resultsOf is what a step may end with besides stopped, lost and skipped; nil for an unknown step.
func resultsOf(step string) []string {
	checked, passed := []string{ResClean, ResFindings}, []string{ResPassed, ResFailed}

	return map[string][]string{
		StepTriage:     {ResAccept, ResMerge, ResWontfix, ResSplit},
		StepGroom:      {ResGroomed, ResBack, ResSplit, ResMerge, ResWontfix},
		StepPlan:       {ResPlan, ResWontfix, ResOpen},
		StepMockup:     {ResDone, ResQuestion},
		StepCode:       {ResDone, ResQuestion, ResBlocked},
		StepChecks:     {ResPassed, ResFailed, ResBlocked},
		StepReview:     checked,
		StepDesign:     checked,
		StepRefute:     checked,
		StepDraft:      {ResDone},
		StepShip:       {ResPushed, ResFailed},
		StepCI:         passed,
		StepRollout:    passed,
		StepMake:       passed,
		StepTest:       {ResPassed, ResFailed, ResBlocked},
		StepTeamReview: {ResApproved, ResThreads},
		StepMerged:     {ResMerged, ResClosed},
		StepPost:       {ResPosted, ResFailed, ResApproved}, // approved: nothing posted, my approval stands on the head
		StepAnswer:     {ResDone, ResBlocked},
		StepEdit:       {ResDone},
		StepAnswerEdit: {ResDone},
	}[step]
}

// ExtraFile is a file outside the plan the coder's done answer asks for.
type ExtraFile struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// The sources of a FileGrant: the briefed finding that named the file, the coder's own answer, or open, an issue's
// ordinary file.
const (
	GrantBlocker = "blocker"
	GrantPicked  = "user's pick"
	GrantShould  = "should"
	GrantCoder   = "coder"
	GrantOpen    = "open"
)

// FileGrant is why patrol allowed a file outside the plan.
type FileGrant struct {
	By  string `json:"by"`
	Why string `json:"why"`
}

// Output is what a step returned, each field set by the steps it belongs to.
type Output struct {
	Report  string `json:"report,omitempty"`
	Subject string `json:"subject,omitempty"`
	// Description is a draft's MR text; Replies its answers to sorted threads, or a post's posted ones.
	Description string             `json:"description,omitempty"`
	Replies     []Reply            `json:"replies,omitempty"`
	Gaps        []string           `json:"gaps,omitempty"` // draft: the weaknesses the change leaves
	Unmet       []string           `json:"unmet,omitempty"`
	DesignLines []string           `json:"design_lines,omitempty"` // code: done-when lines only the design step meets
	Removed     []string           `json:"removed,omitempty"`
	Granted     []string           `json:"granted,omitempty"`  // code: the files outside the plan patrol allowed
	Findings    []contract.Finding `json:"findings,omitempty"` // review and design: normalized, blockers first
	OK          []contract.OK      `json:"ok,omitempty"`
	Dropped     []contract.Finding `json:"dropped,omitempty"` // below the contract's confidence, or refuted
	Refuted     []contract.Refuted `json:"refuted,omitempty"` // refute: the findings it disproved
	Rules       []string           `json:"rules,omitempty"`
	Unrun       []Unrun            `json:"unrun,omitempty"` // review: the checks it meant to run and could not
	Question    string             `json:"question,omitempty"`
	Needs       []string           `json:"needs,omitempty"`        // code question: the repo-relative files outside the plan the coder needs
	Access      string             `json:"access,omitempty"`       // ci: the job token refusal, then the URL it could not access
	Log         string             `json:"log,omitempty"`          // checks: the failing output, trimmed, or a pass's timings
	MainRed     string             `json:"main_red,omitempty"`     // checks: the main commit that fails the same tests
	Flaky       []string           `json:"flaky,omitempty"`        // checks: the tests that failed and passed on their rerun
	Runs        []CheckRun         `json:"runs,omitempty"`         // checks: each command patrol ran itself
	Waited      int                `json:"waited,omitempty"`       // checks: seconds the step waited for a checks slot
	PeakMiB     int                `json:"peak_mib,omitempty"`     // checks: peak footprint of the commands running at once, 0 unknown
	Changed     []string           `json:"changed,omitempty"`      // checks: the files it checked; an issue's code: those it changed
	Lines       []string           `json:"lines,omitempty"`        // code: what works differently for the user
	ChangedNote string             `json:"changed_note,omitempty"` // code: the whole change in one sentence
	Conflict    []string           `json:"conflict,omitempty"`     // code: the files conflicting with main it was launched on
	SetAside    string             `json:"set_aside,omitempty"`    // code: the change hash of the lane a resolved conflict set aside
	Repatched   []string           `json:"repatched,omitempty"`    // code: the files the resolution patches differently
	Shots       []string           `json:"shots,omitempty"`
	ShotsNote   string             `json:"shots_note,omitempty"` // design: why patrol shot no pair, or how many views it left out
	Groom       *Groom             `json:"groom,omitempty"`
	Expect      *Expect            `json:"expect,omitempty"` // groomed: the gain the issue promises, nil keeps the filed one
	Plan        *Plan              `json:"plan,omitempty"`
	StepAsks    []StepAsk          `json:"step_asks,omitempty"`
	Handoff     *contract.Handoff  `json:"handoff,omitempty"`    // groom, plan, code, review, design: what the next launch needs
	Into        int64              `json:"into,omitempty"`       // triage: the issue a merge goes into; groom back: one with the same cause
	Deps        []int64            `json:"deps,omitempty"`       // triage: open issues that land first; groom back: those it waits for
	Related     []int64            `json:"related,omitempty"`    // triage
	CardAfter   []int64            `json:"card_after,omitempty"` // triage: deps that land before the groom
	Title       string             `json:"title,omitempty"`      // triage: the issue's title in the user's language
	Parts       []Split            `json:"parts,omitempty"`      // groom split: the two issues this one becomes
	Blocks      []int64            `json:"blocks,omitempty"`     // groomed: the open issues that wait for this one
	AskOff      []AskOff           `json:"ask_off,omitempty"`    // the instructions the step asks the user to turn off
	Answers     []int64            `json:"answers,omitempty"`    // answer: the user comments its prompt listed
	Foreign     bool               `json:"foreign,omitempty"`    // ship: pushed to an origin off GitLab
	Texts       []Rewrite          `json:"texts,omitempty"`      // edit and answer-edit: the editor's texts
	Reply       string             `json:"reply,omitempty"`      // answer: the reply the editor rewrites

	PageChecks []contract.PageCheck `json:"page_checks,omitempty"` // an issue's code and design: what each page line showed

	MissingTests []string `json:"missing_tests,omitempty"` // code: the planned tests left unwritten, set by patrol

	Checks   []TestCheck `json:"checks,omitempty"`       // test: what each check sent and got
	Reverted []string    `json:"reverted,omitempty"`     // test: the files the step edited and patrol restored
	Verified []int64     `json:"verified,omitempty"`     // triage and groom: deps whose live result the issue needs
	Level    string      `json:"level,omitempty"`        // triage: the issue's queue level, "" to keep the one it has
	Others   []Triaged   `json:"others,omitempty"`       // triage: its batch's other new issues, each decided
	Levels   []Leveled   `json:"levels,omitempty"`       // triage: the levels it set on its batch's groomed issues
	Unsure   bool        `json:"unsure,omitempty"`       // triage: a wontfix goes to the user instead of closing
	Approve  []string    `json:"approve,omitempty"`      // triage and groom: the approvals it adds, as BIND:BY
	Issues   []Aside     `json:"issues,omitempty"`       // groom: the issues it files for work outside its own
	Notes    []Note      `json:"patrol_notes,omitempty"` // the step's findings about patrol itself

	UserAction *UserAction `json:"user_action,omitempty"` // code: what a blocked step needs the user to do
	Batch      *BatchRun   `json:"batch,omitempty"`       // checks: the land batch run the step stands for
	Quick      bool        `json:"quick,omitempty"`       // checks: the quick round before review, not a full pass

	ExtraFiles []ExtraFile          `json:"extra_files,omitempty"` // code: the coder's files outside the plan
	GrantedBy  map[string]FileGrant `json:"granted_by,omitempty"`  // code: patrol's source and reason of each granted path

	// triage, a part's code step, a part or MR review: the repo instructions it proposes
	Instructions []RepoInstruction `json:"instructions,omitempty"`
}

// BatchRun is the land batch a checks step ran in: its members in pick order, the tip the checks ran on and its base.
type BatchRun struct {
	Members []int64 `json:"members"`
	Tip     string  `json:"tip"`
	Base    string  `json:"base"`
}

// RepoInstruction is an instruction a step proposes into Target, for Repos (paths under REPOS) when the target takes them.
type RepoInstruction struct {
	Target string   `json:"target"`
	Repos  []string `json:"repos,omitempty"`
	Text   string   `json:"text"`
	Detail string   `json:"detail,omitempty"`
}

// UserAction is an action only the user can take; Command and Dir are set when it is a command.
type UserAction struct {
	Text    string `json:"text"`
	Command string `json:"command,omitempty"`
	Dir     string `json:"dir,omitempty"`
}

// Triaged is a batch triage's decision on one more new issue, its fields those of a triage's answer.
type Triaged struct {
	Issue   int64   `json:"issue"`
	Result  string  `json:"result"`
	Report  string  `json:"report,omitempty"`
	Into    int64   `json:"into,omitempty"`
	Deps    []int64 `json:"deps,omitempty"`
	Related []int64 `json:"related,omitempty"`
	// CardAfter are the deps that land before the groom.
	CardAfter []int64  `json:"card_after,omitempty"`
	Verified  []int64  `json:"verified,omitempty"`
	Title     string   `json:"title,omitempty"`
	Level     string   `json:"level,omitempty"`
	Unsure    bool     `json:"unsure,omitempty"`
	Approve   []string `json:"approve,omitempty"`
	Parts     []Split  `json:"parts,omitempty"`

	Instructions []RepoInstruction `json:"instructions,omitempty"`
}

// Output is the answer t holds for its own issue.
func (t *Triaged) Output() Output {
	return Output{Report: t.Report, Into: t.Into, Deps: t.Deps, Related: t.Related, Verified: t.Verified, Title: t.Title,
		Level: t.Level, Unsure: t.Unsure, Approve: t.Approve, Parts: t.Parts, CardAfter: t.CardAfter,
		Instructions: t.Instructions}
}

// Leveled is a batch triage's level for a groomed issue, with its reason.
type Leveled struct {
	Issue int64  `json:"issue"`
	Level string `json:"level"`
	Why   string `json:"why"`
}

// Unrun is a check the reviewer meant to run in a repo and could not, with the cause in one line.
type Unrun struct {
	Repo  string `json:"repo"`
	Check string `json:"check"`
	Cause string `json:"cause"`
}

// CheckRun is one command of a checks step patrol ran: passed, failed, blocked (it did not run to an exit) or skipped.
type CheckRun struct {
	Cmd     string `json:"cmd"`
	Result  string `json:"result"`
	Seconds int    `json:"seconds,omitempty"`
	// Started is when the command started, unix seconds, without the wait for the dist gate; 0 for a skipped command and
	// for runs recorded before the field.
	Started int64 `json:"started,omitempty"`
	// CPUs are the cores the command started on and Runs the checks runs running then, its own included; 0 for a skipped
	// command and for runs recorded before the fields.
	CPUs int `json:"cpus,omitempty"`
	Runs int `json:"runs,omitempty"`
	// Limit is the checks.commands limit the command ran under, 0 without one and for older runs.
	Limit int `json:"limit,omitempty"`
	// Slept are the seconds the Mac slept during the command's last attempt, 0 below macsleep.Floor.
	Slept int `json:"slept,omitempty"`
	// PeakMiB is the peak footprint of the command's process tree, 0 when unknown.
	PeakMiB int `json:"peak_mib,omitempty"`
	// Tests are the slowest go tests of the command, Packages the build, link and run seconds of each package whose tests ran.
	Tests    []TestTime    `json:"tests,omitempty"`
	Packages []PackageTime `json:"packages,omitempty"`
	// Files are every vitest file of the command that ran, slowest first; the lean reads of Board leave them out.
	Files []FileTime `json:"files,omitempty"`
	// Red are the vitest files that failed in the command.
	Red []string `json:"red,omitempty"`
	// Scripts are the ui-check scripts of the command.
	Scripts []ScriptRun `json:"scripts,omitempty"`
}

// ScriptRun is one ui-check script's seconds and the peak RSS of its process tree, 0 when unknown.
type ScriptRun struct {
	Script  string  `json:"script"`
	Seconds float64 `json:"seconds"`
	PeakMiB int     `json:"peak_mib,omitempty"`
}

// FileTime is the milliseconds a vitest file took: environment setup, collect, its tests and the whole.
type FileTime struct {
	File        string `json:"file"`
	Environment int    `json:"environment"`
	Collect     int    `json:"collect"`
	Tests       int    `json:"tests"`
	Duration    int    `json:"duration"`
	Failed      bool   `json:"failed,omitempty"`
	// Failures are the failed tests of a failed file with their errors, Errors the file's own errors.
	Failures []TestFailure `json:"failures,omitempty"`
	Errors   []string      `json:"errors,omitempty"`
}

// TestFailure is a failed vitest test and its error text.
type TestFailure struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

// TestTime is one go test's run seconds.
type TestTime struct {
	Pkg     string  `json:"pkg"`
	Test    string  `json:"test"`
	Seconds float64 `json:"seconds"`
}

// PackageTime is the seconds a go test package took to build, link and run; build and link are 0 when unknown.
type PackageTime struct {
	Pkg   string  `json:"pkg"`
	Build float64 `json:"build,omitempty"`
	Link  float64 `json:"link,omitempty"`
	Run   float64 `json:"run"`
}

// TestCheck is one test check of a part and how it went in the devkube.
type TestCheck struct {
	Check   string `json:"check"`
	Sent    string `json:"sent"`
	Got     string `json:"got"`
	Verdict string `json:"verdict"`
}

// AskOff asks the user to turn an instruction off, or with Repo to drop that repo, for Reason.
type AskOff struct {
	Instruction int64  `json:"instruction"`
	Reason      string `json:"reason"`
	Repo        string `json:"repo,omitempty"`
}

// Note is a step's finding about patrol itself: kind is bug, friction, permission or knowledge.
type Note struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Reply is a drafted answer to one MR discussion.
type Reply struct {
	Thread   string `json:"thread"`
	Body     string `json:"body"`
	Open     bool   `json:"open,omitempty"`     // posted, the thread left unresolved
	Skip     bool   `json:"skip,omitempty"`     // not posted
	Resolved bool   `json:"resolved,omitempty"` // a post step resolved the thread
}

// Rewrite is the editor's text for the item numbered N, and its fix when the item has one.
type Rewrite struct {
	N    int    `json:"n"`
	Text string `json:"text"`
	Fix  string `json:"fix,omitempty"`
}

// Split is one issue a split files.
type Split struct {
	Title string  `json:"title"`
	Body  string  `json:"body"`
	Deps  []int64 `json:"deps"`            // the open issues this part waits on
	Level string  `json:"level,omitempty"` // a triage split: the part's queue level
	Groom *Groom  `json:"groom,omitempty"` // a groom split: the part's own card, which files it groomed
	// CardAfter are the deps of a triage split's part that land before its groom.
	CardAfter []int64 `json:"card_after,omitempty"`
	// After are the 1-based positions in the split's parts of the earlier ones that must land first.
	After []int `json:"after,omitempty"`
	// Blocks are the open issues, none past its code step, that wait for this part.
	Blocks []int64 `json:"blocks,omitempty"`
}

// Aside is an issue a step files beside its own for work outside it, which goes to triage.
type Aside struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// TreeEmpty is the Tree of a checkout with no change against its base.
const TreeEmpty = "empty"

// Step is one item_step row.
type Step struct {
	ID      int64  `json:"id"`
	Item    int64  `json:"item"`
	Attempt int    `json:"attempt"`
	Step    string `json:"step"`
	Round   int    `json:"round"`
	Role    string `json:"role"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Session string `json:"session,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended,omitempty"`
	Result  string `json:"result,omitempty"`
	Output  Output `json:"output"`
	Tree    string `json:"tree,omitempty"`
	Base    string `json:"base,omitempty"`
	Tokens  int    `json:"tokens,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Slept   int64  `json:"-"` // seconds the Mac slept while the step was open

	settledFindings int // the findings count of the Output Board dropped
}

// StartStep claims the next round of a step of a working item's current attempt.
func (s *Store) StartStep(ctx context.Context, id int64, step, role string, tier Tier) (Step, error) {
	return s.startStep(ctx, id, step, role, tier, false)
}

// StartQuickChecks is StartStep of patrol's checks, marked quick while open.
func (s *Store) StartQuickChecks(ctx context.Context, id int64) (Step, error) {
	return s.startStep(ctx, id, StepChecks, RolePatrol, Tier{}, true)
}

func (s *Store) startStep(ctx context.Context, id int64, step, role string, tier Tier, quick bool) (Step, error) {
	if resultsOf(step) == nil {
		return Step{}, invalid("step %q", step)
	}

	st := Step{Output: Output{Quick: quick}}

	raw, merr := json.Marshal(&st.Output)
	if merr != nil {
		return Step{}, fmt.Errorf("start %s: %w", step, merr)
	}

	err := s.change(ctx, func(t *txn) error {
		var state State

		err := t.QueryRowContext(ctx, `SELECT state, attempt FROM item WHERE id = ?`, id).Scan(&state, &st.Attempt)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w %d", ErrNoItem, id)
		}

		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if !stepAllowed(step, state) {
			return fmt.Errorf("%w: item %d is %s", ErrState, id, state)
		}

		err = t.QueryRowContext(ctx, `SELECT coalesce(max(round), 0) + 1 FROM item_step WHERE item = ? AND attempt = ? AND step = ?`,
			id, st.Attempt, step).Scan(&st.Round)
		if err != nil {
			return fmt.Errorf("round: %w", err)
		}

		res, err := t.ExecContext(ctx,
			`INSERT INTO item_step (item, attempt, step, round, role, model, effort, started, output) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, st.Attempt, step, st.Round, role, tier.Model, tier.Effort, t.at, string(raw))
		if err != nil {
			return fmt.Errorf("start %s: %w", step, err)
		}

		st.ID, _ = res.LastInsertId()
		st.Item, st.Step, st.Role, st.Model, st.Effort, st.Started = id, step, role, tier.Model, tier.Effort, t.at

		_, err = t.ExecContext(ctx, `UPDATE item SET move = '' WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("clear land move: %w", err)
		}

		err = t.touch(ctx, id)
		if err != nil {
			return err
		}

		return t.logStarted(ctx, &st)
	})

	return st, err
}

func (t *txn) logStarted(ctx context.Context, st *Step) error {
	return t.log(ctx, EventStarted, st.Role, st.Item, st.ID, map[string]any{keyStep: st.Step, "round": st.Round, "model": st.Model,
		"effort": st.Effort})
}

// stepAllowed says a step may start in a state: triage in new, groom before any attempt, answer beside a review, the rest in work.
func stepAllowed(step string, state State) bool {
	switch step {
	case StepTriage:
		return state == StateNew
	case StepGroom:
		return state == StateNew || state == StateGroomed || state == StateWaiting || state == StateWorking
	case StepAnswer, StepAnswerEdit:
		return state == StateNew || state == StateWorking || state == StateAsking || state == StateWaiting
	}

	return state == StateWorking
}

// RestartStep starts an open step over from now, in the same round, and returns that new start.
func (s *Store) RestartStep(ctx context.Context, stepID int64) (started int64, err error) {
	err = s.change(ctx, func(t *txn) error {
		st := Step{ID: stepID}

		scanErr := t.QueryRowContext(ctx, `UPDATE item_step SET started = ?, slept = 0, session = '', pid = 0 WHERE id = ? AND ended = 0
			RETURNING item, step, role, model, effort, round, started`, t.at, stepID).Scan(&st.Item, &st.Step, &st.Role, &st.Model,
			&st.Effort, &st.Round, &started)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return fmt.Errorf("%w %d (or ended)", ErrNoStep, stepID)
		}

		if scanErr != nil {
			return fmt.Errorf("restart step %d: %w", stepID, scanErr)
		}

		if _, execErr := t.ExecContext(ctx, `DELETE FROM step_sleep WHERE step = ?`, stepID); execErr != nil {
			return fmt.Errorf("restart step %d: %w", stepID, execErr)
		}

		return t.logStarted(ctx, &st)
	})

	return started, err
}

// SetSession records the session and pid running a step.
func (s *Store) SetSession(ctx context.Context, stepID int64, session string, pid int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE item_step SET session = ?, pid = ? WHERE id = ? AND ended = 0`, session, pid, stepID)
	if err != nil {
		return fmt.Errorf("step %d: %w", stepID, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w %d (or ended)", ErrNoStep, stepID)
	}

	return nil
}

// SetFresh records why a step started without its role's previous conversation.
func (s *Store) SetFresh(ctx context.Context, stepID int64, why string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE item_step SET fresh = ? WHERE id = ?`, why, stepID); err != nil {
		return fmt.Errorf("step %d fresh: %w", stepID, err)
	}

	return nil
}

// FreshWhy is the recorded reason of each of the item's steps that has one, by step id.
func (s *Store) FreshWhy(ctx context.Context, item int64) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, fresh FROM item_step WHERE item = ? AND fresh != ''`, item)
	if err != nil {
		return nil, fmt.Errorf("fresh steps of #%d: %w", item, err)
	}

	defer func() { _ = rows.Close() }()

	out := map[int64]string{}

	for rows.Next() {
		var (
			id  int64
			why string
		)

		if err := rows.Scan(&id, &why); err != nil {
			return nil, fmt.Errorf("fresh steps of #%d: %w", item, err)
		}

		out[id] = why
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("fresh steps of #%d: %w", item, err)
	}

	return out, nil
}

// SetStepOutput records what a running step has done so far, which a restart that cuts it off keeps.
func (s *Store) SetStepOutput(ctx context.Context, stepID int64, out *Output) error {
	raw, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("step %d output: %w", stepID, err)
	}

	res, err := s.db.ExecContext(ctx, `UPDATE item_step SET output = ? WHERE id = ? AND ended = 0`, string(raw), stepID)
	if err != nil {
		return fmt.Errorf("step %d output: %w", stepID, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w %d (or ended)", ErrNoStep, stepID)
	}

	return nil
}

// EditReplies sets the body, Open and Skip of the given threads' replies on the item's newest ended draft.
func (s *Store) EditReplies(ctx context.Context, item int64, replies []Reply) error {
	return s.change(ctx, func(t *txn) error {
		var (
			stepID int64
			raw    string
		)

		err := t.QueryRowContext(ctx, `SELECT id, output FROM item_step WHERE item = ? AND step = ? AND ended != 0
			ORDER BY id DESC LIMIT 1`, item, StepDraft).Scan(&stepID, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("#%d has no draft", item)
		}

		if err != nil {
			return fmt.Errorf("draft of %d: %w", item, err)
		}

		var out Output
		if err = json.Unmarshal([]byte(raw), &out); err != nil {
			return fmt.Errorf("draft of %d: %w", item, err)
		}

		if eerr := editReplies(item, out.Replies, replies); eerr != nil {
			return eerr
		}

		b, err := json.Marshal(&out)
		if err != nil {
			return fmt.Errorf("draft of %d: %w", item, err)
		}

		if _, err := t.ExecContext(ctx, `UPDATE item_step SET output = ? WHERE id = ?`, string(b), stepID); err != nil {
			return fmt.Errorf("draft of %d: %w", item, err)
		}

		return nil
	})
}

func editReplies(item int64, draft, edits []Reply) error {
	for _, rep := range edits {
		k := slices.IndexFunc(draft, func(r Reply) bool { return r.Thread == rep.Thread })

		switch {
		case k < 0:
			return invalid("#%d's draft has no reply to thread %q", item, rep.Thread)
		case !rep.Skip && strings.TrimSpace(rep.Body) == "":
			return invalid("#%d: an empty reply to thread %s", item, rep.Thread)
		}

		d := &draft[k]
		d.Open, d.Skip = rep.Open, rep.Skip

		// A skipped reply with no body means its thread is settled on the MR.
		if !rep.Skip || strings.TrimSpace(rep.Body) != "" {
			d.Body = rep.Body
		}
	}

	return nil
}

// EndStep records how a running step ended; it is false when the step had ended already.
func (s *Store) EndStep(ctx context.Context, stepID int64, e *End) (bool, error) {
	ended := false

	err := s.change(ctx, func(t *txn) error {
		var err error

		ended, err = t.endStep(ctx, stepID, e)

		return err
	})

	return ended, err
}

func endsWith(step, result string) bool {
	switch result {
	case ResStopped, ResLost:
		return true
	case ResSkipped:
		return PartSkippable(step)
	}

	return slices.Contains(resultsOf(step), result)
}

func (t *txn) endStep(ctx context.Context, stepID int64, e *End) (bool, error) {
	var item int64

	var step, role string

	err := t.QueryRowContext(ctx, `SELECT item, step, role FROM item_step WHERE id = ?`, stepID).Scan(&item, &step, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("%w %d", ErrNoStep, stepID)
	}

	if err != nil {
		return false, fmt.Errorf("step %d: %w", stepID, err)
	}

	if !endsWith(step, e.Result) {
		return false, invalid("%s result %q", step, e.Result)
	}

	raw, err := json.Marshal(e.Output)
	if err != nil {
		return false, fmt.Errorf("step %d output: %w", stepID, err)
	}

	res, err := t.ExecContext(ctx, `UPDATE item_step SET ended = ?, result = ?, output = ?, tree = ?, base = ?, tokens = ?, minutes = ?,
		model = coalesce(nullif(?, ''), model) WHERE id = ? AND ended = 0`, t.at, e.Result, string(raw), e.Tree, e.Base, e.Tokens,
		e.Minutes, e.Model, stepID)
	if err != nil {
		return false, fmt.Errorf("end step %d: %w", stepID, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}

	if terr := t.touch(ctx, item); terr != nil {
		return true, terr
	}

	if step == StepDesign {
		if cerr := t.logCites(ctx, role, item, stepID, e.Output.Findings); cerr != nil {
			return true, cerr
		}
	}

	if step == StepCode && e.Result == ResDone && len(e.Output.Granted) > 0 {
		gerr := t.log(ctx, EventGranted, role, item, stepID, map[string]any{"files": e.Output.Granted})
		if gerr != nil {
			return true, gerr
		}
	}

	return true, t.log(ctx, EventEnded, role, item, stepID, map[string]any{keyStep: step, "result": e.Result,
		"blockers": len(contract.Only(e.Output.Findings, contract.SeverityBlocker)), "tokens": e.Tokens, "minutes": e.Minutes})
}

const stepHead = `id, item, attempt, step, round, role, model, effort, session, pid, started, ended, result, slept`

// stepTail reads a step's tokens and minutes from its launch rows while it recorded none of its own.
const stepTail = `tree, base,
	CASE WHEN item_step.tokens = 0 AND item_step.minutes = 0 AND item_step.session != ''
		THEN coalesce((SELECT sum(launch.tokens) FROM launch WHERE launch.session = item_step.session), 0)
		ELSE item_step.tokens END,
	CASE WHEN item_step.tokens = 0 AND item_step.minutes = 0 AND item_step.session != ''
		THEN coalesce((SELECT sum(launch.minutes) FROM launch WHERE launch.session = item_step.session), 0)
		ELSE item_step.minutes END`

const stepColumns = stepHead + `, output, ` + stepTail

const settledItem = `item_step.item IN (SELECT id FROM item WHERE state IN ('done', 'wontfix', 'merged'))`

const settledOutput = `CASE WHEN json_extract(output, '$.foreign') THEN '{"foreign":true}' ELSE '{}' END`

const settledCount = `CASE WHEN ` + settledItem + ` AND item_step.step IN ('review', 'design')
		THEN coalesce(json_array_length(output, '$.findings'), 0) ELSE 0 END`

// boardColumns empty a settled item's output but its foreign flag, then add its dropped findings count.
const boardColumns = stepHead + `, CASE WHEN ` + settledItem + ` THEN ` + settledOutput + ` ELSE output END, ` + stepTail + `,
	` + settledCount

// issueColumns are boardColumns that also empty an ended step's output when its id is in the JSON array of the one placeholder.
const issueColumns = stepHead + `, CASE WHEN ` + settledItem + ` THEN ` + settledOutput + `
		WHEN item_step.ended != 0 AND item_step.id IN (SELECT value FROM json_each(?)) THEN '{}'
		ELSE output END, ` + stepTail + `,
	` + settledCount + `, CASE WHEN ` + settledItem + ` THEN 1 ELSE 0 END`

// Steps is the steps of the item's attempt (0: the current one), oldest first.
func (s *Store) Steps(ctx context.Context, id int64, attempt int) ([]Step, error) {
	if attempt == 0 {
		err := s.readDB().QueryRowContext(ctx, `SELECT attempt FROM item WHERE id = ?`, id).Scan(&attempt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w %d", ErrNoItem, id)
		}

		if err != nil {
			return nil, fmt.Errorf("item %d: %w", id, err)
		}
	}

	return s.stepList(ctx, `item = ? AND attempt = ?`, id, attempt)
}

// OpenSteps is the steps not yet ended, of every item.
func (s *Store) OpenSteps(ctx context.Context) ([]Step, error) { return s.stepList(ctx, `ended = 0`) }

// NeedsYouStale: an ask to the user is open, or the newest ended step ended after at and moved on.
func (s *Store) NeedsYouStale(ctx context.Context, id, at int64) (bool, error) {
	open, err := s.hasOpenAsk(ctx, id)
	if err != nil || open {
		return open, err
	}

	last, err := s.lastEnded(ctx, id)
	if err != nil {
		return false, err
	}

	if last == nil || last.Ended <= at {
		return false, nil
	}

	switch last.Result {
	case ResBlocked, ResQuestion, ResOpen, ResFailed:
		return false, nil
	}

	return true, nil
}

func (s *Store) lastEnded(ctx context.Context, id int64) (*Step, error) {
	steps, err := s.Steps(ctx, id, 0)
	if err != nil {
		return nil, err
	}

	var last *Step

	for k := range steps {
		if steps[k].Ended != 0 && (last == nil || steps[k].ID > last.ID) {
			last = &steps[k]
		}
	}

	return last, nil
}

func (s *Store) hasOpenAsk(ctx context.Context, id int64) (bool, error) {
	asks, err := s.Asks(ctx, id)
	if err != nil {
		return false, err
	}

	for k := range asks {
		if asks[k].Answered == 0 {
			return true, nil
		}
	}

	return false, nil
}

// RecentSteps is every open step and those ended at or after since (0: open only), oldest first, without output.
func RecentSteps(ctx context.Context, q store.Querier, since int64) ([]Step, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, item, attempt, step, round, role, session, started, ended, result FROM item_step
		WHERE ended = 0 OR (? > 0 AND ended >= ?) ORDER BY id`, since, since)
	if err != nil {
		return nil, fmt.Errorf("recent steps: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Step

	for rows.Next() {
		var st Step

		if err = rows.Scan(&st.ID, &st.Item, &st.Attempt, &st.Step, &st.Round, &st.Role, &st.Session, &st.Started, &st.Ended,
			&st.Result); err != nil {
			return nil, fmt.Errorf("recent steps: %w", err)
		}

		out = append(out, st)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("recent steps: %w", err)
	}

	return out, nil
}

// ClosedBefore is the ids of items of any kind closed before cutoff that have no step still running.
func (s *Store) ClosedBefore(ctx context.Context, cutoff int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM item WHERE state IN ('done', 'wontfix', 'merged') AND closed > 0 AND closed < ?
		AND NOT EXISTS (SELECT 1 FROM item_step WHERE item_step.item = item.id AND item_step.ended = 0) ORDER BY id`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("closed before: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []int64

	for rows.Next() {
		var id int64

		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("closed before: %w", err)
		}

		ids = append(ids, id)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("closed before: %w", err)
	}

	return ids, nil
}

// NewestStep is a part's newest step; Ended is 0 while it runs.
type NewestStep struct {
	Step  string
	Ended int64
}

// NewestSteps is the newest step of each open part that has one, by item id.
func (s *Store) NewestSteps(ctx context.Context) (map[int64]NewestStep, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item, step, ended FROM item_step
		WHERE id IN (SELECT max(s.id) FROM item_step s JOIN item i ON i.id = s.item
		WHERE i.kind = 'part' AND i.state NOT IN ('done', 'wontfix', 'merged') GROUP BY s.item)`)
	if err != nil {
		return nil, fmt.Errorf("newest steps: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[int64]NewestStep{}

	for rows.Next() {
		var (
			id int64
			n  NewestStep
		)

		if err = rows.Scan(&id, &n.Step, &n.Ended); err != nil {
			return nil, fmt.Errorf("newest steps: %w", err)
		}

		out[id] = n
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("newest steps: %w", err)
	}

	return out, nil
}

// TestOpen is the open parts whose newest step is a test step still running.
func (s *Store) TestOpen(ctx context.Context) (map[int64]bool, error) {
	newest, err := s.NewestSteps(ctx)
	if err != nil {
		return nil, err
	}

	out := map[int64]bool{}

	for id, n := range newest {
		if n.Step == StepTest && n.Ended == 0 {
			out[id] = true
		}
	}

	return out, nil
}

// PastChecks is the ended review and design steps of the item's attempts below attempt, oldest first.
func (s *Store) PastChecks(ctx context.Context, id int64, attempt int) ([]Step, error) {
	return s.stepList(ctx, `item = ? AND attempt < ? AND step IN (?, ?) AND ended != 0`, id, attempt, StepReview, StepDesign)
}

// AllSteps is every step of the item, oldest first.
func (s *Store) AllSteps(ctx context.Context, id int64) ([]Step, error) {
	return s.stepList(ctx, `item = ?`, id)
}

// runColumns are stepColumns that empty the output of an ended step but a draft, whose replies EditReplies rewrites,
// when its id is in the JSON array of the one placeholder.
const runColumns = stepHead + `, CASE WHEN item_step.ended != 0 AND item_step.step != '` + StepDraft + `'
		AND item_step.id IN (SELECT value FROM json_each(?)) THEN '{}' ELSE output END, ` + stepTail

// ItemSteps is every step of the item, oldest first, and its current attempt. The output of an ended step but a draft
// never changes, so it is decoded once and handed out as a shallow copy: callers must not write into it.
func (s *Store) ItemSteps(ctx context.Context, id int64) (steps []Step, attempt int, err error) {
	err = s.readDB().QueryRowContext(ctx, `SELECT attempt FROM item WHERE id = ?`, id).Scan(&attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return nil, 0, fmt.Errorf("item %d: %w", id, err)
	}

	s.runMu.Lock()
	known := maps.Clone(s.runSteps[id])
	s.runMu.Unlock()

	if known == nil {
		known = map[int64]*Output{}
	}

	ids, err := json.Marshal(append([]int64{}, slices.Collect(maps.Keys(known))...))
	if err != nil {
		return nil, 0, fmt.Errorf("steps: %w", err)
	}

	if steps, err = s.readSteps(ctx, runColumns, false, nil, `item = ?`, string(ids), id); err != nil {
		return nil, 0, err
	}

	keep := map[int64]*Output{}

	for k := range steps {
		st := &steps[k]
		if st.Ended == 0 || st.Step == StepDraft {
			continue
		}

		if out, ok := known[st.ID]; ok {
			st.Output = *out
		} else {
			out := st.Output
			known[st.ID] = &out
		}

		keep[st.ID] = known[st.ID]
	}

	s.runMu.Lock()
	s.runSteps[id] = keep
	s.runMu.Unlock()

	return steps, attempt, nil
}

// PruneStepMemo drops ItemSteps' outputs of every item not in open.
func (s *Store) PruneStepMemo(open []int64) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	maps.DeleteFunc(s.runSteps, func(id int64, _ map[int64]*Output) bool { return !slices.Contains(open, id) })
}

// OpenStep is a step not yet ended and the kind of its item.
type OpenStep struct {
	Item  int64
	Step  string
	Kind  Kind
	Quick bool // a quick checks round
}

// OpenStepKinds is OpenSteps without outputs, each with its item's kind, oldest first.
func (s *Store) OpenStepKinds(ctx context.Context) ([]OpenStep, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT item_step.item, item_step.step, item.kind,
		coalesce(json_extract(item_step.output, '$.quick'), 0) FROM item_step
		JOIN item ON item.id = item_step.item WHERE item_step.ended = 0 ORDER BY item_step.id`)
	if err != nil {
		return nil, fmt.Errorf("open steps: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []OpenStep

	for rows.Next() {
		var o OpenStep
		if err = rows.Scan(&o.Item, &o.Step, &o.Kind, &o.Quick); err != nil {
			return nil, fmt.Errorf("open steps: %w", err)
		}

		out = append(out, o)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("open steps: %w", err)
	}

	return out, nil
}

func (s *Store) stepList(ctx context.Context, where string, args ...any) ([]Step, error) {
	return s.readSteps(ctx, stepColumns, false, nil, where, args...)
}

// boardSteps is stepList with an empty Output for the steps of settled items, which carry settledFindings.
func (s *Store) boardSteps(ctx context.Context, where string, args ...any) ([]Step, error) {
	return s.readSteps(ctx, boardColumns, true, nil, where, args...)
}

// stepMemo holds the outputs of the ended steps of open issues: known the cache's, left out of the query; keep what it holds after.
type stepMemo struct {
	known, keep map[int64]*Output
}

// decode sets the step's Output from raw, or from the memo for an ended step of an open issue it holds; a nil memo only decodes.
func (m *stepMemo) decode(st *Step, raw string, open bool) error {
	keepable := m != nil && open && st.Ended != 0

	if keepable {
		if known, ok := m.known[st.ID]; ok {
			st.Output = *known
			m.keep[st.ID] = known

			return nil
		}
	}

	if err := json.Unmarshal([]byte(raw), &st.Output); err != nil {
		return fmt.Errorf("step %d output: %w", st.ID, err)
	}

	if keepable {
		kept := st.Output
		m.keep[st.ID] = &kept
	}

	return nil
}

// issueSteps is boardSteps for Board's issues, decoding the Output of an ended step of an open issue once.
func (s *Store) issueSteps(ctx context.Context, where string, args ...any) ([]Step, error) {
	s.boardMu.Lock()
	memo := &stepMemo{known: maps.Clone(s.stepCache), keep: map[int64]*Output{}}
	s.boardMu.Unlock()

	ids, err := json.Marshal(slices.Collect(maps.Keys(memo.known)))
	if err != nil {
		return nil, fmt.Errorf("steps: %w", err)
	}

	steps, err := s.readSteps(ctx, issueColumns, true, memo, where, append([]any{string(ids)}, args...)...)
	if err != nil {
		return nil, err
	}

	s.boardMu.Lock()
	s.stepCache = memo.keep
	s.boardMu.Unlock()

	return steps, nil
}

func (s *Store) readSteps(ctx context.Context, columns string, lean bool, memo *stepMemo, where string, args ...any) ([]Step, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT `+columns+` FROM item_step WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("steps: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Step

	for rows.Next() {
		var (
			st      Step
			raw     string
			settled int
		)

		dest := []any{&st.ID, &st.Item, &st.Attempt, &st.Step, &st.Round, &st.Role, &st.Model, &st.Effort, &st.Session, &st.PID,
			&st.Started, &st.Ended, &st.Result, &st.Slept, &raw, &st.Tree, &st.Base, &st.Tokens, &st.Minutes}
		if lean {
			dest = append(dest, &st.settledFindings)
		}

		if memo != nil {
			dest = append(dest, &settled)
		}

		err = rows.Scan(dest...)
		if err != nil {
			return nil, fmt.Errorf("steps: %w", err)
		}

		if derr := memo.decode(&st, raw, settled == 0); derr != nil {
			return nil, derr
		}

		if lean {
			// The runs array is shared with the memo, so the memo drops the files too.
			for k := range st.Output.Runs {
				st.Output.Runs[k].Files = nil
			}
		}

		out = append(out, st)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("steps: %w", err)
	}

	return out, nil
}

// SetLandMove records the move a land is making; SetLanded and the next StartStep clear it.
func (s *Store) SetLandMove(ctx context.Context, id int64, move string) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `UPDATE item SET move = ? WHERE id = ?`, move, id)
		if err != nil {
			return fmt.Errorf("land move: %w", err)
		}

		return t.touch(ctx, id)
	})
}

// SetSlotWaits replaces the items whose next step waits for a slot or its own limit; it touches no item.
func (s *Store) SetSlotWaits(ctx context.Context, waits map[int64]string) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_slot_wait`); err != nil {
			return fmt.Errorf("slot waits: %w", err)
		}

		for id, step := range waits {
			if _, err := tx.ExecContext(ctx, `INSERT INTO item_slot_wait (item, step) VALUES (?, ?)`, id, step); err != nil {
				return fmt.Errorf("slot wait of #%d: %w", id, err)
			}
		}

		return nil
	})
}

// SetLandWaits marks the lands waiting for another issue's land and ends at now every other open wait; it touches no item.
func (s *Store) SetLandWaits(ctx context.Context, ids []int64, now int64) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE item_land_wait SET ended = ? WHERE ended = 0`, now); err != nil {
			return fmt.Errorf("land waits: %w", err)
		}

		for _, id := range ids {
			_, err := tx.ExecContext(ctx,
				`INSERT INTO item_land_wait (item) VALUES (?) ON CONFLICT (item) DO UPDATE SET ended = 0`, id)
			if err != nil {
				return fmt.Errorf("land wait of #%d: %w", id, err)
			}
		}

		return nil
	})
}

// LandMarks are the issue holding the land ticket, 0 for none, the issues on the land path and those that land alone,
// sorted by id, the land batch, nil for none, the next batch's size, 0 for the configured one, the retry delay of each
// failed land and of the next batch, and the halves of a failed batch, first first.
type LandMarks struct {
	Ticket int64
	Path   []int64
	Solo   []int64
	Batch  *LandBatch
	Size   int
	Delays map[int64]LandDelay
	Delay  LandDelay
	Split  [][]int64
}

// LandDelay is when a failed land may run again and the wait that set it.
type LandDelay struct {
	At   time.Time
	Wait time.Duration
}

func (d LandDelay) stored() (at, wait int64) {
	if d.At.IsZero() {
		return 0, int64(d.Wait)
	}

	return d.At.UnixNano(), int64(d.Wait)
}

func storedDelay(at, wait int64) LandDelay {
	d := LandDelay{Wait: time.Duration(wait)}
	if at != 0 {
		d.At = time.Unix(0, at)
	}

	return d
}

// LandBatch is a land batch: its members in pick order, the tip its checks run on, its base on main, and whether main
// was moved to the tip.
type LandBatch struct {
	Members   []BatchMember
	Tip, Base string
	Forwarded bool
}

// BatchMember is one issue of a land batch: its commit on the tip, and its lane's tree and fork at the pick.
type BatchMember struct {
	Item             int64
	Pick, Tree, Fork string
}

// LandMarks reads the stored land marks.
func (s *Store) LandMarks(ctx context.Context) (LandMarks, error) {
	var m LandMarks

	rows, err := s.db.QueryContext(ctx, `SELECT item, path, ticket, solo, delay_at, delay_wait FROM item_land ORDER BY item`)
	if err != nil {
		return m, fmt.Errorf("land marks: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			id                 int64
			path, ticket, solo bool
			at, wait           int64
		)

		if err = rows.Scan(&id, &path, &ticket, &solo, &at, &wait); err != nil {
			return LandMarks{}, fmt.Errorf("land marks: %w", err)
		}

		m.add(id, [3]bool{path, ticket, solo}, storedDelay(at, wait))
	}

	if err = rows.Err(); err != nil {
		return LandMarks{}, fmt.Errorf("land marks: %w", err)
	}

	if berr := s.landBatch(ctx, &m); berr != nil {
		return LandMarks{}, berr
	}

	return m, nil
}

// add records an issue's stored marks: on the land path, holding the ticket, landing alone.
func (m *LandMarks) add(id int64, marks [3]bool, d LandDelay) {
	if d != (LandDelay{}) {
		if m.Delays == nil {
			m.Delays = map[int64]LandDelay{}
		}

		m.Delays[id] = d
	}

	if marks[0] {
		m.Path = append(m.Path, id)
	}

	if marks[1] {
		m.Ticket = id
	}

	if marks[2] {
		m.Solo = append(m.Solo, id)
	}
}

func (s *Store) landBatch(ctx context.Context, m *LandMarks) error {
	var (
		b        LandBatch
		at, wait int64
		split    string
	)

	err := s.db.QueryRowContext(ctx, `SELECT tip, base, size, forwarded, delay_at, delay_wait, split FROM land_batch WHERE id = 1`).
		Scan(&b.Tip, &b.Base, &m.Size, &b.Forwarded, &at, &wait, &split)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("land batch: %w", err)
	}

	m.Delay = storedDelay(at, wait)

	if split != "" {
		if err = json.Unmarshal([]byte(split), &m.Split); err != nil {
			return fmt.Errorf("land batch split: %w", err)
		}
	}

	if b.Tip == "" {
		return nil
	}

	rows, err := s.db.QueryContext(ctx, `SELECT item, pick, tree, fork FROM item_land_batch ORDER BY pos`)
	if err != nil {
		return fmt.Errorf("land batch: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var mb BatchMember
		if err = rows.Scan(&mb.Item, &mb.Pick, &mb.Tree, &mb.Fork); err != nil {
			return fmt.Errorf("land batch: %w", err)
		}

		b.Members = append(b.Members, mb)
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("land batch: %w", err)
	}

	m.Batch = &b

	return nil
}

// SetLandMarks replaces the stored land marks; it touches no item.
func (s *Store) SetLandMarks(ctx context.Context, m *LandMarks) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_land`); err != nil {
			return fmt.Errorf("land marks: %w", err)
		}

		ids := slices.Concat(m.Path, m.Solo)
		if m.Ticket != 0 {
			ids = append(ids, m.Ticket)
		}

		ids = slices.AppendSeq(ids, maps.Keys(m.Delays))
		slices.Sort(ids)

		const insert = `INSERT INTO item_land (item, path, ticket, solo, delay_at, delay_wait) VALUES (?, ?, ?, ?, ?, ?)`

		for _, id := range slices.Compact(ids) {
			at, wait := m.Delays[id].stored()

			if _, err := tx.ExecContext(ctx, insert, id, slices.Contains(m.Path, id), id == m.Ticket,
				slices.Contains(m.Solo, id), at, wait); err != nil {
				return fmt.Errorf("land marks of #%d: %w", id, err)
			}
		}

		return setLandBatch(ctx, tx, m)
	})
}

// noBatchRow says nothing of the land batch, its size, delay or split is worth a row.
func (m *LandMarks) noBatchRow(b *LandBatch) bool {
	return b.Tip == "" && m.Size == 0 && m.Delay == (LandDelay{}) && len(m.Split) == 0
}

func insertLandBatch(ctx context.Context, tx *sql.Tx, m *LandMarks, b *LandBatch) error {
	split := ""

	if len(m.Split) > 0 {
		raw, err := json.Marshal(m.Split)
		if err != nil {
			return fmt.Errorf("land batch split: %w", err)
		}

		split = string(raw)
	}

	at, wait := m.Delay.stored()

	_, err := tx.ExecContext(ctx,
		`INSERT INTO land_batch (id, tip, base, size, forwarded, delay_at, delay_wait, split) VALUES (1, ?, ?, ?, ?, ?, ?, ?)`,
		b.Tip, b.Base, m.Size, b.Forwarded, at, wait, split)
	if err != nil {
		return fmt.Errorf("land batch: %w", err)
	}

	return nil
}

func setLandBatch(ctx context.Context, tx *sql.Tx, m *LandMarks) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_land_batch`); err != nil {
		return fmt.Errorf("land batch: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM land_batch`); err != nil {
		return fmt.Errorf("land batch: %w", err)
	}

	b := m.Batch
	if b == nil {
		b = &LandBatch{}
	}

	if m.noBatchRow(b) {
		return nil
	}

	if err := insertLandBatch(ctx, tx, m, b); err != nil {
		return err
	}

	for k := range b.Members {
		mb := &b.Members[k]

		_, err := tx.ExecContext(ctx, `INSERT INTO item_land_batch (item, pos, pick, tree, fork) VALUES (?, ?, ?, ?, ?)`,
			mb.Item, k, mb.Pick, mb.Tree, mb.Fork)
		if err != nil {
			return fmt.Errorf("land batch member #%d: %w", mb.Item, err)
		}
	}

	return nil
}

// Landing is one item's land: its commit and whether patrol does not yet run it.
type Landing struct {
	ID          int64
	SHA         string
	AwaitsBuild bool
}

// SetLandedAll moves every issue to landed with its own commit in one transaction, so none is seen landed apart; the
// commit is in main, so any open state but merged may move.
func (s *Store) SetLandedAll(ctx context.Context, ls []Landing) error {
	for k := range ls {
		if ls[k].SHA == "" {
			return invalid("no sha")
		}
	}

	return s.change(ctx, func(t *txn) error {
		for k := range ls {
			l := &ls[k]

			if l.AwaitsBuild {
				if _, err := t.ExecContext(ctx, `UPDATE item SET awaits_build = 1 WHERE id = ?`, l.ID); err != nil {
					return fmt.Errorf("item %d awaits build: %w", l.ID, err)
				}
			}

			if _, err := t.ExecContext(ctx, `UPDATE item SET sha = ?, move = '' WHERE id = ?`, l.SHA, l.ID); err != nil {
				return fmt.Errorf("landed: %w", err)
			}

			if err := t.landFromOpen(ctx, l.ID); err != nil {
				return err
			}

			if err := t.landedPull(ctx, l.ID, l.SHA); err != nil {
				return err
			}

			if err := t.logLanded(ctx, l.ID, l.SHA); err != nil {
				return err
			}
		}

		return nil
	})
}

func (t *txn) landFromOpen(ctx context.Context, id int64) error {
	kind, from, err := t.kindState(ctx, id)
	if err != nil {
		return err
	}

	open := []State{StateNew, StateGroomed, StateWaiting, StateWorking, StateAsking}
	if kind != KindIssue || !slices.Contains(open, from) {
		return fmt.Errorf("%w: item %d %s -> %s", ErrState, id, from, StateLanded)
	}

	return t.writeState(ctx, id, RolePatrol, kind, from, StateLanded, Waiting{}, false)
}

// SetLanded records the commit an item landed as, drops its land intent and moves it to landed.
func (s *Store) SetLanded(ctx context.Context, id int64, sha string) error {
	if sha == "" {
		return invalid("no sha")
	}

	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `UPDATE item SET sha = ?, move = '' WHERE id = ?`, sha, id)
		if err != nil {
			return fmt.Errorf("landed: %w", err)
		}

		if _, err = t.ExecContext(ctx, `DELETE FROM land_intent WHERE item = ?`, id); err != nil {
			return fmt.Errorf("land intent: %w", err)
		}

		if perr := t.landedPull(ctx, id, sha); perr != nil {
			return perr
		}

		if serr := t.setState(ctx, id, RolePatrol, StateLanded, Waiting{}); serr != nil {
			return serr
		}

		return t.logLanded(ctx, id, sha)
	})
}

// MarkAwaitsBuild records that patrol does not yet run the commit id lands as.
func (s *Store) MarkAwaitsBuild(ctx context.Context, id int64) error {
	return s.setAwaitsBuild(ctx, id, true)
}

// ClearAwaitsBuild records that patrol runs the commit id landed as.
func (s *Store) ClearAwaitsBuild(ctx context.Context, id int64) error {
	return s.setAwaitsBuild(ctx, id, false)
}

func (s *Store) setAwaitsBuild(ctx context.Context, id int64, awaits bool) error {
	return s.change(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `UPDATE item SET awaits_build = ? WHERE id = ?`, awaits, id); err != nil {
			return fmt.Errorf("item %d awaits build: %w", id, err)
		}

		return nil
	})
}

// AwaitingBuild is the landed and done items whose commit patrol does not yet run.
func (s *Store) AwaitingBuild(ctx context.Context) ([]Item, error) {
	return s.items(ctx, `WHERE awaits_build = 1 AND state IN (?, ?) ORDER BY id`, StateLanded, StateDone)
}

// BuildFailed moves a landed issue back to working in the same attempt and journals the failed reload's text.
func (s *Store) BuildFailed(ctx context.Context, id int64, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return invalid("no build error")
	}

	return s.change(ctx, func(t *txn) error {
		var (
			st      State
			attempt int
		)

		if err := t.QueryRowContext(ctx, `SELECT state, attempt FROM item WHERE id = ?`, id).Scan(&st, &attempt); err != nil {
			return fmt.Errorf("build failed of #%d: %w", id, err)
		}

		if st != StateLanded {
			return fmt.Errorf("%w: #%d is %s, not landed", ErrState, id, st)
		}

		if err := t.moveState(ctx, id, RolePatrol, StateWorking, Waiting{}, true); err != nil {
			return err
		}

		return t.record(ctx, &journal.Event{At: t.at, Kind: EventBuildFailed, Actor: RolePatrol, Text: text, Item: id},
			map[string]any{keyAttempt: attempt})
	})
}

// BuildFailure is the text of the issue's newest failed reload in its current attempt; "" when a retry came after it.
func (s *Store) BuildFailure(ctx context.Context, id int64) (string, error) {
	var text string

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(e.text, '') FROM event e JOIN item i ON i.id = e.item
		WHERE e.item = ? AND e.kind = ? AND e.payload ->> 'attempt' = i.attempt
		AND e.seq > coalesce((SELECT max(seq) FROM event WHERE item = ? AND kind = ?), 0)
		ORDER BY e.seq DESC LIMIT 1`, id, EventBuildFailed, id, EventRetried).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("build failure of #%d: %w", id, err)
	}

	return text, nil
}

// LandedAt is when the item last moved to landed, unix seconds; 0 when it never did.
func (s *Store) LandedAt(ctx context.Context, id int64) (int64, error) {
	var at int64

	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(at), 0) FROM event WHERE item = ? AND kind = ?
		AND payload ->> 'to' = ?`, id, EventState, StateLanded).Scan(&at)
	if err != nil {
		return 0, fmt.Errorf("landed at of #%d: %w", id, err)
	}

	return at, nil
}
