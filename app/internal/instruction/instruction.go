// Package instruction keeps the user's standing instructions for agents, each targeting agents by name and repos; an agent
// proposes one and asks the user to turn it off, and the user decides.
package instruction

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/logs"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

// Targets are `repo:<path>` and `agent:<name>` items; RepoPatrol is patrol's own repo, which no part works in.
const (
	RepoPatrol = "patrol"

	prefixRepo  = "repo:"
	prefixAgent = "agent:"
	everyone    = "everyone"
	userActor   = "user"
)

// The agents patrol launches that no role of agents.yml names: the planner, a chat without a task and a rollout check.
const (
	AgentPlanner = "planner"
	AgentChat    = "chat"
	AgentRollout = "rollout"
)

// The states of an instruction: an agent proposes it, the user turns it on, an agent asks to turn it off, the user agrees.
const (
	StateProposed = "proposed"
	StateOn       = "on"
	StateOffAsked = "off-asked"
	StateOff      = "off"
)

// EventChanged is the journal kind of every change of state.
const EventChanged = "instruction.changed"

const bytesPerKB = 1024

type (
	Instructions struct {
		paths    *paths.Paths
		db       *sql.DB
		sessions *session.Sessions
		now      func() time.Time
		warn     func(error)
		// log takes the warnings; nil writes os.Stderr.
		log *logs.Logger
		// alive tells whether a session's claude runs; tests replace it.
		alive func(*session.Session) bool
	}

	Instruction struct {
		ID     int64  `json:"id"`
		Text   string `json:"text"`
		Detail string `json:"detail,omitempty"`
		Target string `json:"target"`
		Source string `json:"source"`
		State  string `json:"state"`
		// AskOff lets an agent ask the user to turn it off once its work is done.
		AskOff bool `json:"ask_off,omitempty"`
		// Reason, Asker and Repo are the open ask's: why, by whom and for which repo (empty: the whole instruction). A
		// proposal keeps its proposer in Asker.
		Reason string `json:"reason,omitempty"`
		Asker  string `json:"asker,omitempty"`
		Repo   string `json:"repo,omitempty"`
		// Rejected is why the user rejected the last proposal or ask.
		Rejected  string `json:"rejected,omitempty"`
		CreatedAt int64  `json:"created_at"`
		UpdatedAt int64  `json:"updated_at"`
		Marks     []Mark `json:"marks,omitempty"`
		// Via is the target items that reached the reader; For fills it.
		Via string `json:"-"`
	}

	// Mark is a repo instruction's state in one repo: open, taken by Task, or done with MR.
	Mark struct {
		Repo   string `json:"repo"`
		Task   string `json:"task,omitempty"`
		MR     string `json:"mr,omitempty"`
		DoneAt int64  `json:"done_at,omitempty"`
		Note   string `json:"note,omitempty"`
	}

	// Reader is an agent and the repos it works in.
	Reader struct {
		Agent string
		Repos []string
	}
)

// Live reports whether the instruction binds its readers: it is on, or the user has not yet agreed to turn it off.
func (x *Instruction) Live() bool { return x.State == StateOn || x.State == StateOffAsked }

// Limit is the most bytes of live instructions one agent is shown, MaxDetail of a detail; MaxText is in characters.
const (
	Limit     = 2048
	MaxText   = contract.MaxInstructionText
	MaxDetail = 8192
)

var (
	ErrNoInstruction = errors.New("no instruction")
	ErrTarget        = errors.New("bad target")
	ErrText          = errors.New("empty text")
	ErrLong          = fmt.Errorf("text over %d characters", MaxText)
	ErrDetail        = fmt.Errorf("detail over %d bytes", MaxDetail)
	ErrTaken         = errors.New("taken")
	ErrNotRepo       = errors.New("repo not open in the instruction")
	ErrDone          = errors.New("already done in that repo")
	ErrInactive      = errors.New("instruction is not on")
	ErrNoAskOff      = errors.New("the instruction does not allow asking to turn it off")
	ErrAskState      = errors.New("not in a state for that")
	ErrNotReader     = errors.New("the instruction is not for this reader")
	ErrSame          = errors.New("a live or proposed instruction has this text; add the repos to its target")
)

// Readers are the agents patrol launches: those with a role, a chat and a rollout check.
func Readers() []string {
	var out []string

	rows := agents.All()
	for i := range rows {
		if a := &rows[i]; len(a.Roles) > 0 || a.Name == AgentChat || a.Name == AgentRollout {
			out = append(out, a.Name)
		}
	}

	return out
}

func New(p *paths.Paths, db *sql.DB, s *session.Sessions) *Instructions {
	w := &Instructions{paths: p, db: db, sessions: s, now: time.Now, alive: (*session.Session).Alive}
	w.warn = func(err error) { fmt.Fprintln(w.log, "instruction: "+err.Error()) }

	return w
}

// SetLog sends the warnings to l.
func (w *Instructions) SetLog(l *logs.Logger) { w.log = l }

// clean collapses whitespace, drops control characters and checks the length.
func clean(text string) (string, error) {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}

		return r
	}, text)), " ")

	switch {
	case text == "":
		return "", ErrText
	case utf8.RuneCountInString(text) > MaxText:
		return "", ErrLong
	}

	return text, nil
}

// cleanNote is clean that lets an empty note clear it.
func cleanNote(note string) (string, error) {
	if strings.TrimSpace(note) == "" {
		return "", nil
	}

	return clean(note)
}

func cleanDetail(detail string) (string, error) {
	detail = strings.TrimSpace(detail)
	if len(detail) > MaxDetail {
		return "", ErrDetail
	}

	return detail, nil
}

// Target checks a target and returns it in canonical form: `repo:<path>` and `agent:<name>` items separated by a space,
// none for everyone.
func (w *Instructions) Target(target string) (string, error) {
	var out []string

	for it := range strings.FieldsSeq(target) {
		item, err := checkItem(w.paths, it)
		if err != nil {
			return "", err
		}

		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}

	return strings.Join(out, " "), nil
}

// checkItem refuses a target item that names no known agent, no repo under REPOS and not patrol's own; it returns the
// item with a repo's full path.
func checkItem(p *paths.Paths, it string) (string, error) {
	const usage = "empty, or repo:<path> and agent:<name> items"

	switch {
	case strings.HasPrefix(it, prefixAgent):
		if !slices.Contains(Readers(), strings.TrimPrefix(it, prefixAgent)) {
			return "", fmt.Errorf("%w %q: %s; agents: %s", ErrTarget, it, usage, strings.Join(Readers(), " "))
		}
	case strings.HasPrefix(it, prefixRepo):
		repo := strings.TrimPrefix(it, prefixRepo)
		if filepath.Clean(repo) != repo || filepath.IsAbs(repo) {
			return "", fmt.Errorf("%w %q: %s", ErrTarget, it, usage)
		}

		if repo == RepoPatrol {
			return it, nil
		}

		full, err := p.Resolve(repo)
		if err != nil {
			return "", fmt.Errorf("%w %q: %w%s", ErrTarget, it, err, listCheckouts(p, err))
		}

		return prefixRepo + full, nil
	default:
		return "", fmt.Errorf("%w %q: %s", ErrTarget, it, usage)
	}

	return it, nil
}

// listCheckouts names the valid repo paths after a refusal that has not already listed its matches.
func listCheckouts(p *paths.Paths, err error) string {
	if strings.Contains(err.Error(), ": matches ") {
		return ""
	}

	all, cerr := p.Checkouts()
	if cerr != nil || len(all) == 0 {
		return ""
	}

	return "; repos: " + strings.Join(all, " ")
}

// targetAgents are the names of a target's agent items.
func targetAgents(target string) []string {
	var out []string

	for it := range strings.FieldsSeq(target) {
		if a, ok := strings.CutPrefix(it, prefixAgent); ok {
			out = append(out, a)
		}
	}

	return out
}

// repos are the paths of a target's repo items.
func repos(target string) []string {
	var out []string

	for it := range strings.FieldsSeq(target) {
		if r, ok := strings.CutPrefix(it, prefixRepo); ok {
			out = append(out, r)
		}
	}

	return out
}

// Add stores an instruction: the user's is on and tells the running sessions it reaches, any other is proposed to the user.
// source is `user`, `area:<agent>`, a task key, a leader's name or a session's.
func (w *Instructions) Add(ctx context.Context, text, detail, target, source string, askOff bool) (int64, error) {
	text, err := clean(text)
	if err != nil {
		return 0, err
	}

	if detail, err = cleanDetail(detail); err != nil {
		return 0, err
	}

	target, err = w.Target(target)
	if err != nil {
		return 0, err
	}

	if serr := w.notSame(ctx, text); serr != nil {
		return 0, serr
	}

	state, asker := StateOn, ""
	if source != userActor {
		state, asker = StateProposed, strings.TrimPrefix(source, tracker.OriginArea)
	}

	var id int64

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) (terr error) {
		x := Instruction{Text: text, Detail: detail, Target: target, Source: source, State: state, AskOff: askOff, Asker: asker}
		id, terr = w.insert(ctx, tx, &x)

		return terr
	})
	if err != nil {
		return 0, fmt.Errorf("add instruction: %w", err)
	}

	if state == StateOn {
		x := Instruction{ID: id, Source: source, Text: text, Detail: detail, State: state, AskOff: askOff}

		w.tell(ctx, w.audience(ctx, target, nil), changed(&x))
	}

	return id, nil
}

// markedRepos closes its rows before syncMarks writes on the same transaction.
func markedRepos(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT repo FROM instruction_repo WHERE instruction_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("select marked repos: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var have []string

	for rows.Next() {
		var r string

		err = rows.Scan(&r)
		if err != nil {
			return nil, fmt.Errorf("scan marked repo: %w", err)
		}

		have = append(have, r)
	}

	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("read marked repos: %w", err)
	}

	return have, nil
}

// Edit changes an instruction's text, detail, target and ask-off flag; each session the old or the new target reaches
// hears of it while it binds.
func (w *Instructions) Edit(ctx context.Context, id int64, text, detail, target string, askOff bool) error {
	text, detail, target, err := w.checkEdit(text, detail, target)
	if err != nil {
		return err
	}

	old, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		_, eerr := tx.ExecContext(ctx, `UPDATE instruction SET text = ?, detail = ?, target = ?, ask_off = ?, updated_at = ? WHERE id = ?`,
			text, detail, target, askOff, w.now().Unix(), id)
		if eerr != nil {
			return fmt.Errorf("update instruction: %w", eerr)
		}

		return w.syncMarks(ctx, tx, id, target)
	})
	if err != nil {
		return fmt.Errorf("edit instruction %d: %w", id, err)
	}

	nw, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	w.tellDiff(ctx, &old, &nw)

	return nil
}

// The keys of the reply that answers an instruction's delivery.
const (
	verdictApproved = "approved"
	verdictRejected = "rejected"
)

func ref(id int64) string { return fmt.Sprintf("instruction:%d", id) }

func openAsk(ctx context.Context, tx *sql.Tx, at, id int64, sender, body string) error {
	_, err := bus.Insert(ctx, tx, &bus.Row{At: at, Channel: bus.ChannelNote, Recipient: userActor, Sender: sender,
		Blocks: bus.TextBlocks(body), Expects: bus.ExpectsAnswer, Transport: bus.TransportRead, Kind: bus.KindInstruction,
		Ref: ref(id)})
	if err != nil {
		return fmt.Errorf("instruction %d: %w", id, err)
	}

	return nil
}

// closeAsk answers x's open delivery; a verdict also replies from actor to the asker.
func closeAsk(ctx context.Context, tx *sql.Tx, at int64, x *Instruction, actor, verdict, body string) error {
	id, err := bus.AnswerRef(ctx, tx, ref(x.ID), at)
	if err != nil || id == 0 || verdict == "" || x.Asker == "" {
		return err
	}

	_, err = bus.Reply(ctx, tx, &bus.ReplyRow{At: at, Channel: bus.ChannelNote, From: actor, To: x.Asker,
		Body: body, Key: verdict, Ref: ref(x.ID), Transport: bus.TransportRead, ReplyTo: id})
	if err != nil {
		return fmt.Errorf("instruction %d: %w", x.ID, err)
	}

	return nil
}

// swapAsk answers the delivery of x leaving proposed or off-asked and opens one for x reaching off-asked.
func swapAsk(ctx context.Context, tx *sql.Tx, at int64, x *Instruction, to, actor, verdict, reason string) error {
	if x.State == StateProposed || x.State == StateOffAsked {
		if err := closeAsk(ctx, tx, at, x, actor, verdict, reason); err != nil {
			return err
		}
	}

	if to != StateOffAsked {
		return nil
	}

	return openAsk(ctx, tx, at, x.ID, actor, cmp.Or(strings.TrimSpace(reason), x.Text))
}

// changeState moves x to state to at time at on tx and records the event; set and args are more columns.
func changeState(ctx context.Context, tx *sql.Tx, at int64, x *Instruction, to, actor, repo, reason, set string, args ...any) error {
	return decideState(ctx, tx, at, x, to, actor, repo, reason, "", set, args...)
}

// decideState is changeState for the user's verdict on a proposal or an ask: it also replies to the asker with verdict.
func decideState(ctx context.Context, tx *sql.Tx, at int64, x *Instruction, to, actor, repo, reason, verdict, set string,
	args ...any,
) error {
	//nolint:gosec // only consts are joined
	res, err := tx.ExecContext(ctx, `UPDATE instruction SET state = ?, updated_at = ?`+set+` WHERE id = ? AND state = ?`,
		append(append([]any{to, at}, args...), x.ID, x.State)...)
	if err != nil {
		return fmt.Errorf("change instruction %d: %w", x.ID, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("instruction %d: %w", x.ID, ErrAskState)
	}

	if serr := swapAsk(ctx, tx, at, x, to, actor, verdict, reason); serr != nil {
		return serr
	}

	return recordChange(ctx, tx, at, x.ID, x.State, to, actor, repo, reason)
}

func recordChange(ctx context.Context, tx *sql.Tx, at, id int64, from, to, who, repo, reason string) error {
	actor, by := journal.By(who)

	_, err := journal.Record(ctx, tx, &journal.Event{At: at, Kind: EventChanged, Actor: actor, Session: by, Text: reason,
		Payload: journal.JSON(map[string]any{"instruction": id, "from": from, "to": to, "repo": repo, "reason": reason})})

	return err
}

// AskOff asks the user to turn an instruction off, or with repo to drop that repo; asker is who asks and reason why.
func (w *Instructions) AskOff(ctx context.Context, id int64, asker, reason, repo string) error {
	reason, err := clean(reason)
	if err != nil {
		return err
	}

	x, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case !x.AskOff:
		return fmt.Errorf("instruction %d: %w", id, ErrNoAskOff)
	case x.State != StateOn:
		return fmt.Errorf("instruction %d is %s: %w", id, x.State, ErrAskState)
	case repo != "" && !slices.ContainsFunc(x.Marks, func(m Mark) bool { return m.Repo == repo && m.DoneAt == 0 }):
		return fmt.Errorf("instruction %d, %s: %w", id, repo, ErrNotRepo)
	}

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		return changeState(ctx, tx, w.now().Unix(), &x, StateOffAsked, asker, repo, reason,
			`, reason = ?, asker = ?, repo = ?, rejected = ''`, reason, asker, repo)
	})
	if err != nil {
		return fmt.Errorf("ask off instruction %d: %w", id, err)
	}

	return nil
}

// AskOffBy is AskOff for an instruction that reaches reader; the reader asks.
func (w *Instructions) AskOffBy(ctx context.Context, r Reader, id int64, reason, repo string) error {
	x, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	if _, ok := reaches(x.Target, r); !ok {
		return fmt.Errorf("instruction %d, %s: %w", id, r.Agent, ErrNotReader)
	}

	return w.AskOff(ctx, id, r.Agent, reason, repo)
}

// AskOffSession is AskOff for a session whose instruction reaches the agent it runs as.
func (w *Instructions) AskOffSession(ctx context.Context, s *session.Session, id int64, reason, repo string) error {
	r, ok, err := w.readerOf(ctx, s)
	if err != nil {
		return err
	}

	x, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	if _, reached := reaches(x.Target, r); !ok || !reached {
		return fmt.Errorf("instruction %d, session %s: %w", id, s.Name, ErrNotReader)
	}

	return w.AskOff(ctx, id, s.Name, reason, repo)
}

// Approve is the user's yes: a proposal turns on; an ask turns the instruction off, or with a repo drops that repo and
// turns it off only when no repo is left.
func (w *Instructions) Approve(ctx context.Context, id int64) error {
	old, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	switch old.State {
	case StateProposed:
		err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
			return decideState(ctx, tx, w.now().Unix(), &old, StateOn, userActor, "", "", verdictApproved, `, rejected = ''`)
		})
	case StateOffAsked:
		err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error { return approveAsk(ctx, tx, w.now().Unix(), &old) })
	default:
		return fmt.Errorf("instruction %d is %s: %w", id, old.State, ErrAskState)
	}

	if err != nil {
		return fmt.Errorf("approve instruction %d: %w", id, err)
	}

	nw, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	w.tellDiff(ctx, &old, &nw)

	return nil
}

// approveAsk agrees to x's ask at time at: the ask's repo is done, and x is off when no repo is left.
func approveAsk(ctx context.Context, tx *sql.Tx, at int64, x *Instruction) error {
	to := StateOff

	if x.Repo != "" {
		_, err := tx.ExecContext(ctx, `UPDATE instruction_repo SET done_at = ? WHERE instruction_id = ? AND repo = ? AND done_at = 0`,
			at, x.ID, x.Repo)
		if err != nil {
			return fmt.Errorf("mark instruction repo done: %w", err)
		}

		var left int

		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM instruction_repo WHERE instruction_id = ? AND done_at = 0`, x.ID).Scan(&left)
		if err != nil {
			return fmt.Errorf("count open repos: %w", err)
		}

		if left > 0 {
			to = StateOn
		}
	}

	return decideState(ctx, tx, at, x, to, userActor, x.Repo, x.Reason, verdictApproved, `, reason = '', asker = '', repo = ''`)
}

// Reject is the user's no with a reason: a proposal turns off, an ask leaves the instruction on. asker, who proposed or
// asked, is told at once when it is a running session.
func (w *Instructions) Reject(ctx context.Context, id int64, reason string) (asker string, err error) {
	reason, err = clean(reason)
	if err != nil {
		return "", err
	}

	x, err := w.Get(ctx, id)
	if err != nil {
		return "", err
	}

	var (
		to, what string
		set      = `, rejected = ?`
	)

	switch x.State {
	case StateProposed:
		to, what = StateOff, "your proposal"
	case StateOffAsked:
		to, what, set = StateOn, "your ask to turn it off", `, rejected = ?, reason = '', asker = '', repo = ''`
	default:
		return "", fmt.Errorf("instruction %d is %s: %w", id, x.State, ErrAskState)
	}

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		return decideState(ctx, tx, w.now().Unix(), &x, to, userActor, x.Repo, reason, verdictRejected, set, reason)
	})
	if err != nil {
		return "", fmt.Errorf("reject instruction %d: %w", id, err)
	}

	w.tellAsker(ctx, x.Asker, fmt.Sprintf("instruction #%d: the user rejected %s: %s", id, what, reason))

	return x.Asker, nil
}

func (w *Instructions) Delete(ctx context.Context, id int64) error {
	old, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, eerr := tx.ExecContext(ctx, `DELETE FROM instruction_repo WHERE instruction_id = ?`, id); eerr != nil {
			return fmt.Errorf("delete instruction repos: %w", eerr)
		}

		_, eerr := tx.ExecContext(ctx, `DELETE FROM instruction WHERE id = ?`, id)
		if eerr != nil {
			return fmt.Errorf("delete row: %w", eerr)
		}

		_, eerr = bus.AnswerRef(ctx, tx, ref(id), w.now().Unix())

		return eerr
	})
	if err != nil {
		return fmt.Errorf("delete instruction %d: %w", id, err)
	}

	if !old.Live() {
		return nil
	}

	w.tell(ctx, w.audience(ctx, old.Target, old.Marks), removed(id))

	return nil
}

const columns = `id, text, detail, target, source, state, ask_off, reason, asker, repo, rejected, created_at, updated_at`

func scanInstruction(row interface{ Scan(dest ...any) error }) (Instruction, error) {
	var x Instruction

	err := row.Scan(&x.ID, &x.Text, &x.Detail, &x.Target, &x.Source, &x.State, &x.AskOff, &x.Reason, &x.Asker, &x.Repo,
		&x.Rejected, &x.CreatedAt, &x.UpdatedAt)

	return x, err
}

func (w *Instructions) Get(ctx context.Context, id int64) (Instruction, error) {
	x, err := scanInstruction(w.db.QueryRowContext(ctx, `SELECT `+columns+` FROM instruction WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return x, fmt.Errorf("%w %d", ErrNoInstruction, id)
	}

	if err != nil {
		return x, fmt.Errorf("instruction %d: %w", id, err)
	}

	list := []Instruction{x}
	if err := w.marks(ctx, list); err != nil {
		return x, err
	}

	return list[0], nil
}

// List is the instructions that bind: on, or asked off and not yet agreed.
func (w *Instructions) List(ctx context.Context) ([]Instruction, error) {
	return w.list(ctx, `WHERE state IN ('on', 'off-asked')`)
}

// ListAll is every instruction, off ones included, oldest first.
func (w *Instructions) ListAll(ctx context.Context) ([]Instruction, error) { return w.list(ctx, ``) }

// Open is the live repo instructions with a repo among repos not yet done there, oldest first.
func (w *Instructions) Open(ctx context.Context, repos ...string) ([]Instruction, error) {
	all, err := w.List(ctx)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(all, func(x Instruction) bool { return !openFor(&x, repos) }), nil
}

func openFor(x *Instruction, repos []string) bool {
	for _, m := range x.Marks {
		if m.DoneAt == 0 && slices.Contains(repos, m.Repo) {
			return true
		}
	}

	return false
}

// Take records that task works on a repo instruction in repo, with note when given; a repo already done stays so.
func (w *Instructions) Take(ctx context.Context, id int64, task, repo, note string) error {
	note, err := cleanNote(note)
	if err != nil {
		return err
	}

	x, err := w.Get(ctx, id)
	if err != nil {
		return err
	}

	if !x.Live() {
		return fmt.Errorf("instruction %d: %w", id, ErrInactive)
	}

	i := slices.IndexFunc(x.Marks, func(m Mark) bool { return m.Repo == repo })
	if i < 0 {
		return fmt.Errorf("instruction %d, %s: %w", id, repo, ErrNotRepo)
	}

	if x.Marks[i].DoneAt != 0 {
		return fmt.Errorf("instruction %d, %s: %w", id, repo, ErrDone)
	}

	if t := x.Marks[i].Task; t != "" && t != task {
		return fmt.Errorf("instruction %d, %s: %w by %s", id, repo, ErrTaken, t)
	}

	res, err := w.db.ExecContext(ctx, `UPDATE instruction_repo SET task_key = ?, note = CASE WHEN ? = '' THEN note ELSE ? END `+
		`WHERE instruction_id = ? AND repo = ? AND (task_key = '' OR task_key = ?)`,
		task, note, note, id, repo, task)
	if err != nil {
		return fmt.Errorf("take instruction %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("instruction %d, %s: %w by %s", id, repo, ErrTaken, x.Marks[i].Task)
	}

	return nil
}

// SetNote sets the note of an instruction's mark in repo; an empty note clears it.
func (w *Instructions) SetNote(ctx context.Context, id int64, repo, note string) error {
	note, err := cleanNote(note)
	if err != nil {
		return err
	}

	res, err := w.db.ExecContext(ctx, `UPDATE instruction_repo SET note = ? WHERE instruction_id = ? AND repo = ?`, note, id, repo)
	if err != nil {
		return fmt.Errorf("note instruction %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		if _, err = w.Get(ctx, id); err != nil {
			return err
		}

		return fmt.Errorf("instruction %d, %s: %w", id, repo, ErrNotRepo)
	}

	return nil
}

// reaches reports whether an instruction with target is for reader and returns the target items that reached it: agents
// narrow who reads it, repos where, and both must match; an empty target reaches everyone.
func reaches(target string, r Reader) (via string, ok bool) {
	named, inRepos := targetAgents(target), repos(target)
	if len(named) == 0 && len(inRepos) == 0 {
		return everyone, true
	}

	var hit []string

	if len(named) > 0 {
		if !slices.Contains(named, r.Agent) {
			return "", false
		}

		hit = append(hit, prefixAgent+r.Agent)
	}

	if len(inRepos) > 0 {
		before := len(hit)

		for _, p := range inRepos {
			if slices.Contains(r.Repos, p) {
				hit = append(hit, prefixRepo+p)
			}
		}

		if len(hit) == before {
			return "", false
		}
	}

	return strings.Join(hit, " "), true
}

// For is the instructions of every state reader reads, live ones first and each oldest first, up to Limit bytes; over are
// the live ids from the first that did not fit.
func (w *Instructions) For(ctx context.Context, r Reader) ([]Instruction, []int64, error) {
	all, err := w.ListAll(ctx)
	if err != nil {
		return nil, nil, err
	}

	out, over, _ := pick(all, r)

	return out, over, nil
}

// pick is For over a list; size is the bytes that fit. Live instructions are counted against Limit and go over it;
// proposed and off ones follow within what is left. A live one is hidden from a repo it is done in.
func pick(all []Instruction, r Reader) (out []Instruction, over []int64, size int) {
	var (
		rest  []Instruction
		total int
	)

	for i := range all {
		x := all[i]

		rr := r
		if x.Live() {
			rr.Repos = openRepos(r.Repos, x.Marks)
		}

		via, ok := reaches(x.Target, rr)
		if !ok {
			continue
		}

		x.Via = via

		if !x.Live() {
			rest = append(rest, x)

			continue
		}

		total += len(line(&x, WaySession))
		if len(over) > 0 || total > Limit {
			over = append(over, x.ID)

			continue
		}

		out = append(out, x)
		size = total
	}

	if len(over) > 0 {
		return out, over, size
	}

	for i := range rest {
		if n := len(line(&rest[i], WaySession)); size+n <= Limit {
			out = append(out, rest[i])
			size += n
		}
	}

	return out, over, size
}

// Use is the most bytes of instructions each agent reads over the repos any target names and over none; over holds the
// live instructions that miss the limit for any agent, and agentsOver those agents.
func Use(list []Instruction) (use map[string]int, over map[int64]bool, agentsOver map[string]bool) {
	repoOf := make([]string, 0, len(list))

	for i := range list {
		repoOf = append(repoOf, repos(list[i].Target)...)
	}

	repoOf = slices.Compact(slices.Sorted(slices.Values(repoOf)))
	sets := make([][]string, 1, len(repoOf)+1)

	for _, r := range repoOf {
		sets = append(sets, []string{r})
	}

	use, over, agentsOver = map[string]int{}, map[int64]bool{}, map[string]bool{}

	for _, agent := range Readers() {
		for _, rs := range sets {
			_, miss, size := pick(list, Reader{Agent: agent, Repos: rs})
			use[agent] = max(use[agent], size)

			for _, id := range miss {
				over[id] = true
				agentsOver[agent] = true
			}
		}
	}

	return use, over, agentsOver
}

// Way is how a reader gets its instructions and asks one off: a session runs patrol, a step returns a field, a leader or
// a pick answers as its rules say, an expert only reads.
type Way int

const (
	WaySession Way = iota
	WayStep
	WayRules
	WayRead
)

func line(x *Instruction, way Way) string { return fmt.Sprintf("- #%d %s\n", x.ID, describe(x, way)) }

// describe is the instruction without its id: state, text, address, author and what the reader may do with it.
func describe(x *Instruction, way Way) string {
	var b strings.Builder

	fmt.Fprintf(&b, "[%s] %s (", x.State, x.Text)

	if x.Via != "" {
		b.WriteString("to " + x.Via + ", ")
	}

	b.WriteString("by " + x.Source + ")")

	if x.Detail != "" && way == WaySession {
		b.WriteString(" [detail]")
	}

	if x.AskOff && x.State == StateOn && way != WayRead {
		b.WriteString(" [may ask off]")
	}

	switch {
	case x.Rejected != "" && x.State == StateOn:
		b.WriteString(" [ask-off rejected: " + x.Rejected + "]")
	case x.Rejected != "":
		b.WriteString(" [rejected: " + x.Rejected + "]")
	}

	return b.String()
}

func changed(x *Instruction) string {
	return fmt.Sprintf("instruction #%d changed: %s", x.ID, describe(x, WaySession))
}

func removed(id int64) string { return fmt.Sprintf("instruction #%d removed", id) }

// Over is the line telling a session of the instructions that did not fit; empty when none.
func Over(over []int64) string {
	if len(over) == 0 {
		return ""
	}

	var ids []string
	for _, id := range over {
		ids = append(ids, fmt.Sprintf("#%d", id))
	}

	return fmt.Sprintf("instructions %s over the %d KB limit; the user sees them on the page\n", strings.Join(ids, ", "), Limit/bytesPerKB)
}

const header = "Instructions, each with its state, whom it is for and who wrote it: follow those `on` and `off-asked`; " +
	"ask the user only before you act against one of these. " +
	"An `off` one binds nothing and forbids nothing: use its text as reference only."

// Block is the instructions as a reader of way gets them, with a header that says what to follow and how to ask one off.
func Block(list []Instruction, way Way) string {
	if len(list) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString(header + "\n")

	if way == WaySession && slices.ContainsFunc(list, func(x Instruction) bool { return x.Detail != "" }) {
		b.WriteString("`scripts/patrol instruction show ID` prints the detail of one marked [detail].\n")
	}

	if slices.ContainsFunc(list, func(x Instruction) bool { return x.AskOff && x.State == StateOn }) {
		switch way {
		case WaySession:
			b.WriteString("When the work of one marked [may ask off] is done, run " +
				"`scripts/patrol instruction ask-off ID [--repo REPO] REASON…`; the user decides. " +
				"A repo instruction takes the repo it is done in.\n")
		case WayStep:
			b.WriteString("When the work of one marked [may ask off] is done, return it in the answer's `ask_off` as " +
				"{\"instruction\": ID, \"reason\": \"…\", \"repo\": \"…\"}, the repo only for a repo instruction; the user decides.\n")
		case WayRules, WayRead:
		}
	}

	for i := range list {
		b.WriteString(line(&list[i], way))
	}

	return b.String()
}

// ForSession is For a session's reader; other sessions read theirs in their brief.
func (w *Instructions) ForSession(ctx context.Context, s *session.Session) ([]Instruction, []int64, error) {
	r, ok, err := w.readerOf(ctx, s)
	if err != nil || !ok {
		return nil, nil, err
	}

	return w.For(ctx, r)
}

// insert stores x with its repo marks and, for a proposal, the delivery that asks the user; it returns the new id.
func (w *Instructions) insert(ctx context.Context, tx *sql.Tx, x *Instruction) (int64, error) {
	now := w.now().Unix()

	res, err := tx.ExecContext(ctx, `INSERT INTO instruction (text, detail, target, source, state, ask_off, asker, created_at, updated_at) `+
		`VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, x.Text, x.Detail, x.Target, x.Source, x.State, x.AskOff, x.Asker, now, now)
	if err != nil {
		return 0, fmt.Errorf("insert instruction: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read instruction id: %w", err)
	}

	if x.State == StateProposed {
		if aerr := openAsk(ctx, tx, now, id, x.Asker, x.Text); aerr != nil {
			return 0, aerr
		}
	}

	return id, w.syncMarks(ctx, tx, id, x.Target)
}

// readerOf is the reader a session is: the planner and a task's research chat as planner with the task's repos, a chat, a rollout
// check; other sessions read theirs in their brief.
func (w *Instructions) readerOf(ctx context.Context, s *session.Session) (Reader, bool, error) {
	switch s.Kind {
	case session.KindPlanner:
		return w.plannerOf(ctx, s.Task)
	case session.KindChat:
		if s.Task != "" {
			return w.plannerOf(ctx, s.Task)
		}

		return Reader{Agent: AgentChat}, true, nil
	case session.KindRollout:
		return Reader{Agent: AgentRollout}, true, nil
	case session.KindStep:
	}

	return Reader{}, false, nil
}

func (w *Instructions) plannerOf(ctx context.Context, task string) (Reader, bool, error) {
	rs, err := w.taskRepos(ctx, task)
	if err != nil {
		return Reader{}, false, err
	}

	return Reader{Agent: AgentPlanner, Repos: rs}, true, nil
}

// tellDiff tells the audience of a live instruction its new text, and those it no longer reaches that it is removed.
func (w *Instructions) tellDiff(ctx context.Context, old, nw *Instruction) {
	var was, now []recipient

	if old.Live() {
		was = w.audience(ctx, old.Target, old.Marks)
	}

	if nw.Live() {
		now = w.audience(ctx, nw.Target, nw.Marks)
		w.tell(ctx, now, changed(nw))
	}

	w.tell(ctx, slices.DeleteFunc(was, func(a recipient) bool {
		return slices.ContainsFunc(now, func(b recipient) bool { return a.name == b.name })
	}), removed(nw.ID))
}

// checkEdit cleans an edit's text and detail and resolves its target.
func (w *Instructions) checkEdit(text, detail, target string) (cleanText, cleanDetailText, resolved string, err error) {
	if cleanText, err = clean(text); err != nil {
		return "", "", "", err
	}

	if cleanDetailText, err = cleanDetail(detail); err != nil {
		return "", "", "", err
	}

	if resolved, err = w.Target(target); err != nil {
		return "", "", "", err
	}

	return cleanText, cleanDetailText, resolved, nil
}

// syncMarks makes the marks match the repos of target, keeping those of repos that stay.
func (w *Instructions) syncMarks(ctx context.Context, tx *sql.Tx, id int64, target string) error {
	want := repos(target)

	have, err := markedRepos(ctx, tx, id)
	if err != nil {
		return err
	}

	for _, r := range have {
		if !slices.Contains(want, r) {
			if _, err = tx.ExecContext(ctx, `DELETE FROM instruction_repo WHERE instruction_id = ? AND repo = ?`, id, r); err != nil {
				return fmt.Errorf("delete instruction repo: %w", err)
			}
		}
	}

	for _, r := range want {
		if !slices.Contains(have, r) {
			if _, err = tx.ExecContext(ctx, `INSERT INTO instruction_repo (instruction_id, repo) VALUES (?, ?)`, id, r); err != nil {
				return fmt.Errorf("insert instruction repo: %w", err)
			}
		}
	}

	return nil
}

func (w *Instructions) list(ctx context.Context, where string) ([]Instruction, error) {
	out, err := w.selectInstructions(ctx, where)
	if err != nil {
		return nil, err
	}

	return out, w.marks(ctx, out)
}

// selectInstructions closes its rows before list reads the marks, as the connection takes one query at a time.
func (w *Instructions) selectInstructions(ctx context.Context, where string) ([]Instruction, error) {
	//nolint:gosec // only consts and placeholders are joined
	rows, err := w.db.QueryContext(ctx, `SELECT `+columns+` FROM instruction `+where+` ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("instructions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []Instruction

	for rows.Next() {
		x, serr := scanInstruction(rows)
		if serr != nil {
			return nil, fmt.Errorf("scan instruction: %w", serr)
		}

		out = append(out, x)
	}

	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("instructions: %w", err)
	}

	return out, nil
}

func (w *Instructions) marks(ctx context.Context, list []Instruction) error {
	rows, err := w.db.QueryContext(ctx,
		`SELECT instruction_id, repo, task_key, mr_url, done_at, note FROM instruction_repo ORDER BY instruction_id, repo`)
	if err != nil {
		return fmt.Errorf("instruction marks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	at := map[int64]int{}

	for i := range list {
		x := &list[i]

		at[x.ID] = i
	}

	for rows.Next() {
		var (
			id int64
			m  Mark
		)

		if err = rows.Scan(&id, &m.Repo, &m.Task, &m.MR, &m.DoneAt, &m.Note); err != nil {
			return fmt.Errorf("scan mark: %w", err)
		}

		if i, ok := at[id]; ok {
			list[i].Marks = append(list[i].Marks, m)
		}
	}

	if rerr := rows.Err(); rerr != nil {
		return fmt.Errorf("read instruction marks: %w", rerr)
	}

	return nil
}

func (w *Instructions) taskRepos(ctx context.Context, task string) ([]string, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT DISTINCT repo FROM item
		WHERE kind = 'part' AND task = ? AND state NOT IN ('done', 'wontfix')`, task)
	if err != nil {
		return nil, fmt.Errorf("repos of %s: %w", task, err)
	}
	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var r string

		if err = rows.Scan(&r); err != nil {
			return nil, fmt.Errorf("scan repo: %w", err)
		}

		out = append(out, r)
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read task repos: %w", rerr)
	}

	return out, nil
}

// recipient is a running session an instruction reaches.
type recipient struct {
	name string
}

// audience is the live sessions an instruction with target reaches, minus repos done in marks, sorted by name.
func (w *Instructions) audience(ctx context.Context, target string, marks []Mark) []recipient {
	if w.sessions == nil {
		return nil
	}

	// A task's research chat hears nothing unasked.
	running, err := w.sessions.List(ctx, `state = ? AND (kind != ? OR task_key = '')`, session.StateRunning, session.KindChat)
	if err != nil {
		w.warn(err)

		return nil
	}

	var out []recipient

	for i := range running {
		s := &running[i]

		if !w.alive(s) {
			continue
		}

		r, ok, rerr := w.readerOf(ctx, s)
		if rerr != nil {
			w.warn(rerr)

			continue
		}

		r.Repos = openRepos(r.Repos, marks)

		if _, reached := reaches(target, r); ok && reached {
			out = append(out, recipient{s.Name})
		}
	}

	slices.SortFunc(out, func(a, b recipient) int { return strings.Compare(a.name, b.name) })

	return out
}

// openRepos are rs without the repos done in marks.
func openRepos(rs []string, marks []Mark) []string {
	return slices.DeleteFunc(slices.Clone(rs), func(r string) bool {
		return slices.ContainsFunc(marks, func(m Mark) bool { return m.Repo == r && m.DoneAt != 0 })
	})
}

// tell sends each session its text; a failed delivery is only warned of.
func (w *Instructions) tell(ctx context.Context, to []recipient, text string) {
	for _, r := range to {
		if _, err := w.sessions.Say(ctx, r.name, "instruction", text); err != nil {
			w.warn(err)
		}
	}
}

// tellAsker tells a running session of the verdict on its proposal or ask; any other asker finds it in its next brief.
func (w *Instructions) tellAsker(ctx context.Context, asker, text string) {
	if w.sessions == nil || asker == "" {
		return
	}

	s, err := w.sessions.Get(ctx, asker)
	if err != nil {
		w.warn(err)

		return
	}

	if s == nil || s.State != session.StateRunning || !w.alive(s) {
		return
	}

	w.tell(ctx, []recipient{{s.Name}}, text)
}

func (w *Instructions) notSame(ctx context.Context, text string) error {
	var id int64

	err := w.db.QueryRowContext(ctx, `SELECT id FROM instruction WHERE state != 'off' AND text = ?`, text).Scan(&id)
	switch {
	case err == nil:
		return fmt.Errorf("%w: #%d", ErrSame, id)
	case errors.Is(err, sql.ErrNoRows):
		return nil
	default:
		return fmt.Errorf("find same instruction: %w", err)
	}
}
