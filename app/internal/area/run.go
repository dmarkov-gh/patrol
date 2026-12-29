package area

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

const (
	KindCall    = "call"    // jobs failed with output their last run did not print
	KindDeep    = "deep"    // the agent's deep job queued it, on its interval, the user's ▶ or an agent's `deep`
	KindMessage = "message" // someone wrote to the area
	KindChat    = "chat"    // the user talks to the agent in its chat; the run stays open while the chat does

	ResClean    = "clean"
	ResFindings = "findings"
	ResAnswer   = "answer"

	EndTimeout    = "timeout"
	EndTokens     = "tokens"
	EndNoAnswer   = "no answer"
	EndNotStarted = "not started" // the log has no init line: claude never started
	EndLost       = "lost"
	EndClosed     = "closed"  // a chat that closed without a result
	EndLimited    = "limited" // the account's usage limit was rejected; the messages wait for its reset

	// MaxSends is how many entries of a run's messages patrol sends.
	MaxSends = 5

	// Steward is the area of this repo's issues; its runs also act on them.
	Steward = "steward"

	DoRetry   = "retry"
	DoClose   = "close"
	DoComment = "comment"
	DoAsk     = "ask"
	// DoThreads, DoHold, DoUnhold and DoRebase are the foreman's own: sort threads, hold or release a task, rebase a pushed part.
	DoThreads = "threads"
	DoHold    = "hold"
	DoUnhold  = "unhold"
	DoRebase  = "rebase"
	// DoReject is the steward's own: cancel a waiting lane proposal of an issue.
	DoReject = "reject"
	// DoAccept is the steward's own: take an issue as it stands, its review and design no longer required.
	DoAccept = "accept"
	// DoDropDep is the steward's own: remove a closed dep, or one that closes a cycle, from a waiting issue, `dep` its id and `text` why.
	DoDropDep = "drop-dep"
	// DoDep is the steward's own: make an issue wait for an open one it needs, `dep` its id and `text` why.
	DoDep = "dep"
	// DoAskOff is any leader's: ask the user to turn off an instruction it reads, `instruction` its id, `text` why, `repo` its repo.
	DoAskOff = "ask-off"
	// DoAskUser is the steward's own: put a step's question to the user with options.
	DoAskUser = "ask-user"
	// DoLevel is the steward's own: set an open issue's queue level, `level` its name and `text` why.
	DoLevel = "level"
	// DoMerge is the steward's own: merge `item` of a theme group into `into`, its first, `text` the theme.
	DoMerge = "merge"
)

type (
	// Output is what an agent run answers; patrol carries it out.
	Output struct {
		Result       string             `json:"result"`
		Report       string             `json:"report"`
		Answer       string             `json:"answer,omitempty"`
		Issues       []Issue            `json:"issues,omitempty"`
		Instructions []Instruction      `json:"instructions,omitempty"`
		AskOff       []tracker.AskOff   `json:"ask_off,omitempty"`
		Asks         []Ask              `json:"asks,omitempty"`
		Checks       []CheckResult      `json:"checks,omitempty"`
		Broken       []int64            `json:"broken,omitempty"` // the messages the mechanic marks as a breakage of patrol itself
		Messages     []Send             `json:"messages,omitempty"`
		Jobs         []Job              `json:"jobs,omitempty"`
		Actions      []Action           `json:"actions,omitempty"`
		Subscribe    []SubscribeRequest `json:"subscribe,omitempty"`
		Unsubscribe  []int64            `json:"unsubscribe,omitempty"`
		Replies      map[string]Reply   `json:"replies,omitempty"` // one per message the run took, by id

		LandedChecked []int64 `json:"landed_checked,omitempty"` // the landed issues whose done_when lines the steward checked

		Deep []DeepRequest `json:"deep,omitempty"`

		Tasks []TaskOffer `json:"tasks,omitempty"`

		Settings []SettingAdvice `json:"settings,omitempty"`

		// Triage decides the new issues handed over; Levels sets or revises the levels of groomed ones.
		Triage []tracker.Triaged `json:"triage,omitempty"`
		Levels []tracker.Leveled `json:"levels,omitempty"`

		DeputyRechecked []tracker.Rechecked   `json:"deputy_rechecked,omitempty"`
		FindingClasses  []tracker.ClassAnswer `json:"finding_classes,omitempty"`
	}

	// DeepRequest asks for a deep pass of Agent, Reason why.
	DeepRequest struct {
		Agent  string `json:"agent"`
		Reason string `json:"reason"`
	}

	// SettingAdvice recommends Value of Key, a config.yml key or a marked switch's; ReadAfter is how long after it runs to
	// read again.
	SettingAdvice struct {
		Key       string `json:"key"`
		Value     string `json:"value"`
		Why       string `json:"why"`
		Reading   string `json:"reading"`
		Expect    string `json:"expect"`
		Risk      string `json:"risk"`
		ReadAfter string `json:"read_after"`
	}

	// TaskOffer is a task proposed to the user from the requests of those ids.
	TaskOffer struct {
		Title    string  `json:"title"`
		Why      string  `json:"why"`
		Requests []int64 `json:"requests"`
	}

	// Reply is a run's verdict on one message: Text the answer or the reason, To a forward's agent, Answer, Refs and Facts its blocks.
	Reply struct {
		Verdict string      `json:"verdict"`
		Text    string      `json:"text"`
		To      string      `json:"to,omitempty"`
		Answer  *bus.Answer `json:"answer,omitempty"`
		Refs    []bus.Ref   `json:"refs,omitempty"`
		Facts   bus.Facts   `json:"facts,omitempty"`
	}

	// SubscribeRequest asks for a message: Delay after a filtered event, or at At with no filter; Expires closes it unfired. Times: RFC 3339.
	SubscribeRequest struct {
		Kind     string              `json:"kind,omitempty"`
		Item     int64               `json:"item,omitempty"`
		Task     string              `json:"task,omitempty"`
		Match    map[string][]string `json:"match,omitempty"`
		Delay    string              `json:"delay,omitempty"`
		At       string              `json:"at,omitempty"`
		Expires  string              `json:"expires,omitempty"`
		Text     string              `json:"text"`
		Standing bool                `json:"standing,omitempty"`
	}

	// Action is what a leader has patrol do with an item: rerun a step with a note, close it wontfix, comment, ask the sage
	// or an instruction off; the foreman also sorts threads, holds a task, rebases a pushed part; the steward cancels a proposal.
	Action struct {
		Item        int64            `json:"item,omitempty"`
		Do          string           `json:"do"`
		Step        string           `json:"step,omitempty"`
		Text        string           `json:"text"`
		Reply       int64            `json:"reply,omitempty"`
		Threads     *tracker.Threads `json:"threads,omitempty"`
		Task        string           `json:"task,omitempty"`
		Proposal    int64            `json:"proposal,omitempty"`
		Dep         int64            `json:"dep,omitempty"`
		Into        int64            `json:"into,omitempty"`
		Instruction int64            `json:"instruction,omitempty"`
		Repo        string           `json:"repo,omitempty"`
		Level       string           `json:"level,omitempty"`
		Options     []AskOption      `json:"options,omitempty"`
		// Files are the steward's retry's files outside the plan its decision adds: nil not stated, empty none.
		Files []string `json:"files,omitzero"`
	}

	// AskOption is one answer an ask-user or a decision ask offers.
	AskOption struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}

	Issue struct {
		Kind  string   `json:"kind"`
		Title string   `json:"title"`
		Body  string   `json:"body"`
		Shots []string `json:"shots,omitempty"`
		// Item is the issue's plan ref, `<slug> N`; After the refs or `#ID`s of open issues it waits on.
		Item  string   `json:"item,omitempty"`
		After []string `json:"after,omitempty"`
		// Level is the creator's proposal of the issue's queue level, which the steward may change.
		Level string `json:"level,omitempty"`
		// Approve are the issue's approvals as `BIND:BY`, such as after:groom:user.
		Approve []string `json:"approve,omitempty"`
		// Refusals are the `patrol audit` ids of the refused calls the issue is about; patrol attaches their commands.
		Refusals []int64 `json:"refusals,omitempty"`
		// Expect is the gain the issue promises by a Health figure.
		Expect *tracker.Expect `json:"expect,omitempty"`
	}

	// Instruction is a proposal into Target, for Repos when the target takes them.
	Instruction struct {
		Target string   `json:"target"`
		Repos  []string `json:"repos,omitempty"`
		Text   string   `json:"text"`
		Detail string   `json:"detail,omitempty"`
	}

	// Ask is an action only the user can take: Text what and why, Command what to run, Dir where it runs from, Waits the
	// issues that cannot go on until the answer. One with Options is a decision ask: the user picks one or writes back.
	Ask struct {
		Text    string  `json:"text"`
		Command string  `json:"command,omitempty"`
		Dir     string  `json:"dir,omitempty"`
		Waits   []int64 `json:"waits,omitempty"`
		// Replaces is the id of the agent's own open ask this one replaces; patrol closes it.
		Replaces int64 `json:"replaces,omitempty"`
		// Look marks an ask about how the page looks: it carries Shots (paths in the run's dir) or the URL of a page kept up.
		Look  bool         `json:"look,omitempty"`
		URL   string       `json:"url,omitempty"`
		Shots []string     `json:"shots,omitempty"`
		Files []bus.Upload `json:"-"` // the checked Shots, read by patrol
		// Options are a decision ask's 2 to 4 answers and Pick the key of the one the agent recommends.
		Options []AskOption `json:"options,omitempty"`
		Pick    string      `json:"pick,omitempty"`
		// Landed is the issue whose landed change a decision ask is about; the user sees it once the running build holds the land.
		Landed int64 `json:"landed,omitempty"`
		// TextRefused is the command-in-text refusal of an ask AddAsk filed as is.
		TextRefused error `json:"-"`
	}

	// CheckResult answers a check: passed, failed (files an issue from Title and Body), user, or later (open, retried at At).
	CheckResult struct {
		ID     int64  `json:"id"`
		Result string `json:"result"`
		Text   string `json:"text"` // what it ran and saw; a user result's is what it tried
		At     string `json:"at,omitempty"`
		Title  string `json:"title,omitempty"`
		Body   string `json:"body,omitempty"`
		// Command and Dir are what the user must run for a user result, and where.
		Command string `json:"command,omitempty"`
		Dir     string `json:"dir,omitempty"`
	}

	// Send is a message to another agent or a task's planner, To its name or task key.
	Send struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}

	// Job is a job the area wants; it lands only through an issue, as jobs run unattended.
	Job struct {
		Name   string `json:"name"`
		Why    string `json:"why"`
		Script string `json:"script"`
	}

	// Outcome is what patrol did with an Output.
	Outcome struct {
		Issues       []int64  `json:"issues,omitempty"`
		Instructions []int64  `json:"instructions,omitempty"`
		Asks         []int64  `json:"asks,omitempty"`
		Checks       []int64  `json:"checks,omitempty"`
		Sent         []string `json:"sent,omitempty"`
		Subscribe    []int64  `json:"subscribe,omitempty"`
		Actions      []string `json:"actions,omitempty"`
		Errors       []string `json:"errors,omitempty"`
		// Settings are the proposals of the recommendations filed.
		Settings []int64 `json:"settings,omitempty"`
		// Acted are the items a leader's action changed without error.
		Acted []int64 `json:"acted,omitempty"`
		// DocCommit is the commit of the doc files the run wrote and DocDiff its diff.
		DocCommit string `json:"doc_commit,omitempty"`
		DocDiff   string `json:"doc_diff,omitempty"`
	}

	Run struct {
		ID      int64   `json:"id"`
		Area    string  `json:"area"`
		Kind    string  `json:"kind"`
		Session string  `json:"session,omitempty"`
		Item    int64   `json:"item,omitempty"` // the issue a designer's sketch chat works on
		Sketch  string  `json:"sketch,omitempty"`
		Head    string  `json:"head,omitempty"`
		Started int64   `json:"started"`
		Ended   int64   `json:"ended,omitempty"`
		Result  string  `json:"result,omitempty"`
		Output  Output  `json:"output"`
		Outcome Outcome `json:"outcome"`
		Tokens  int     `json:"tokens,omitempty"`
		Minutes int     `json:"minutes,omitempty"`
		// Daily marks the leader's deep pass that was given its once-a-day lists.
		Daily bool `json:"-"`
		// Asked marks the deep pass that took the user's request.
		Asked bool `json:"-"`
	}

	Message struct {
		ID     int64         `json:"id"`
		Area   string        `json:"area"`
		At     int64         `json:"at"`
		Author string        `json:"author"`
		Body   string        `json:"body"`
		Run    int64         `json:"run,omitempty"`
		Files  []MessageFile `json:"files,omitempty"`
		Blocks bus.Blocks    `json:"blocks,omitzero"`
		// Expects and ReplyTo are the row's; they tell a time-only subscription's row from one that needs only a read.
		Expects bus.Expects `json:"expects,omitempty"`
		ReplyTo int64       `json:"-"`
		// Question is the row's question block, whose options an answer picks from.
		Question *bus.QuestionBlock `json:"-"`
		// CheckBind is the bind of the check the message carries, "" for any other message.
		CheckBind string `json:"-"`
		checkItem int64
		checkDue  int64
	}

	// Cleared is the agent's cutoff: runs with an id at or below Run and messages those runs took are hidden.
	Cleared struct {
		Run int64 `json:"run"`
	}

	// MessageFile is a file sent with a message: its Kind ("image" or "doc"), the name it came with and the name it is
	// stored under in FilesDir.
	MessageFile struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		File string `json:"file"`
	}
)

// FilesDir is where the files sent to the area are stored.
func FilesDir(work, agent string) string {
	return filepath.Join(work, "team", agent, "files")
}

var ErrBusy = errors.New("the agent has a run open")

// Start opens a run of the area; a second open run is refused. The messages it takes are claimed with it.
func (r *Runs) Start(ctx context.Context, agent, kind, head string, messages []int64) (Run, error) {
	run := Run{Area: agent, Kind: kind, Head: head, Started: r.Now().Unix()}

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		var open int

		err := tx.QueryRowContext(ctx, `SELECT count(*) FROM area_run WHERE area = ? AND ended = 0`, agent).Scan(&open)
		if err != nil {
			return fmt.Errorf("count open: %w", err)
		}

		if open > 0 {
			return fmt.Errorf("%w: %s", ErrBusy, agent)
		}

		res, err := tx.ExecContext(ctx, `INSERT INTO area_run (area, kind, head, started) VALUES (?, ?, ?, ?)`, agent, kind, head, run.Started)
		if err != nil {
			return fmt.Errorf("insert: %w", err)
		}

		run.ID, _ = res.LastInsertId()

		err = claim(ctx, tx, &run, messages)
		if err != nil {
			return err
		}

		return storeCause(ctx, tx, &run)
	})
	if errors.Is(err, ErrBusy) {
		return run, err
	}

	if err != nil {
		return run, fmt.Errorf("area run: %w", err)
	}

	return run, nil
}

// storeCause keeps what the run took on its row: a requeued or deleted delivery loses its link to the run.
func storeCause(ctx context.Context, tx *sql.Tx, run *Run) error {
	taken, err := bus.TakenSince(ctx, tx, run.Started)
	if err != nil {
		return err
	}

	cause, messages := classify(taken, run.ID)

	if _, err = tx.ExecContext(ctx, `UPDATE area_run SET cause = ?, messages = ? WHERE id = ?`, cause, messages, run.ID); err != nil {
		return fmt.Errorf("cause: %w", err)
	}

	return nil
}

// Supersede closes the queued message id as cancelled by patrol, no run taking it.
func (r *Runs) Supersede(ctx context.Context, id int64) error {
	if _, err := bus.Cancel(ctx, r.DB, id, bus.SubscriberPatrol, r.Now().Unix()); err != nil {
		return fmt.Errorf("message %d: %w", id, err)
	}

	return nil
}

// Release gives the messages of a run that ended why back to the queue once, due no earlier than notBefore (0: at once);
// the ones that failed before fail and are returned.
func (r *Runs) Release(ctx context.Context, run int64, why string, notBefore int64) ([]Message, error) {
	in := bus.RunInbox{}

	var out []Message

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		if notBefore > 0 {
			if derr := in.Defer(ctx, tx, run, notBefore); derr != nil {
				return derr
			}
		}

		_, rerr := in.Release(ctx, tx, run, r.Now().Unix(), fmt.Sprintf("run %d ended %s", run, why))
		if rerr != nil {
			return rerr
		}

		out, rerr = failedBy(ctx, tx, run)

		return rerr
	})
	if err != nil {
		return nil, fmt.Errorf("area run %d: %w", run, err)
	}

	return out, nil
}

// failedBy returns the messages run took that failed in tx.
func failedBy(ctx context.Context, tx *sql.Tx, run int64) ([]Message, error) {
	rows, err := bus.FailedBy(ctx, tx, run)
	if err != nil {
		return nil, err
	}

	var out []Message

	for i := range rows {
		out = append(out, Message{ID: rows[i].ID, Area: rows[i].Recipient, At: rows[i].At, Author: rows[i].Sender, Body: rows[i].Body,
			Run: run})
	}

	return out, nil
}

// Requeue gives every message the run took back to the queue, no attempt counted.
func (r *Runs) Requeue(ctx context.Context, run int64) error {
	if _, err := bus.RequeueRun(ctx, r.DB, run); err != nil {
		return fmt.Errorf("area run %d: %w", run, err)
	}

	return nil
}

// Settle ends the messages a run with a result left unnamed: each requeues once, then fails and returns.
func (r *Runs) Settle(ctx context.Context, run *Run) ([]Message, error) {
	in := bus.RunInbox{}

	var out []Message

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		_, serr := in.Settle(ctx, tx, run.ID, r.Now().Unix())
		if serr != nil {
			return serr
		}

		out, serr = failedBy(ctx, tx, run.ID)

		return serr
	})
	if err != nil {
		return nil, fmt.Errorf("area run %d: %w", run.ID, err)
	}

	return out, nil
}

// Answered ends each taken message the run's replies name as its verdict says; an unfit or failed reply is returned, its
// message left for Settle.
func (r *Runs) Answered(ctx context.Context, run *Run, route func(to string) (string, error)) []error {
	taken, err := r.Taken(ctx, run.ID)
	if err != nil {
		return []error{err}
	}

	var skipped []error

	now := r.Now().Unix()

	reads := map[string]bool{}
	for i := range taken {
		if _, ok := reads[taken[i].Author]; !ok {
			_, notArea := route(taken[i].Author)
			reads[taken[i].Author] = notArea == nil
		}
	}

	err = store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		for i := range taken {
			m := &taken[i]

			reply, ok := run.Output.Replies[strconv.FormatInt(m.ID, 10)]
			if !ok || run.owesNoReply(m) {
				continue
			}

			skip, rerr := respond(ctx, tx, run, m, &reply, route, reads[m.Author], now)
			if rerr != nil {
				return rerr
			}

			if skip != nil {
				skipped = append(skipped, skip)
			}
		}

		return nil
	})
	if err != nil {
		return append(skipped, fmt.Errorf("area run %d: %w", run.ID, err))
	}

	return skipped
}

func (run *Run) owesNoReply(m *Message) bool {
	_, triage := bus.TriageItem(m.Body)

	return m.ReadsOnly() || triage || slices.Contains(run.Outcome.Checks, m.ID)
}

// response is the verdict, text, target and blocks reply gives bus.
func (reply *Reply) response() bus.Response {
	resp := bus.Response{Verdict: reply.Verdict, Text: reply.Text, To: reply.To, Refs: reply.Refs, Facts: reply.Facts}

	if reply.Answer != nil {
		resp.Option = reply.Answer.Option
		resp.Text = cmp.Or(reply.Text, reply.Answer.Text)
	}

	return resp
}

var (
	errNoReply = errors.New("no entry")
	errNoText  = errors.New("no text")
)

// fits checks reply against m, which owes one; a forward's target is left to route.
func (reply *Reply) fits(m *Message) error {
	resp := reply.response()
	if err := resp.Fits(m.Expects, m.Question); err != nil {
		return err
	}

	if resp.Verdict == bus.VerdictRead {
		if m.Expects != bus.ExpectsAck {
			return fmt.Errorf("%w %q on a message that expects an answer", bus.ErrVerdict, resp.Verdict)
		}

		return nil
	}

	if strings.TrimSpace(resp.Text) == "" && (m.Question == nil || len(m.Question.Options) == 0) {
		return fmt.Errorf("%w for %q", errNoText, resp.Verdict)
	}

	return nil
}

// respond applies one reply to m, read by its sender's next run when reads; skip is a reply that cannot apply, err a
// database failure.
func respond(ctx context.Context, tx *sql.Tx, run *Run, m *Message, reply *Reply, route func(to string) (string, error),
	reads bool, now int64) (skip, err error) {
	if ferr := reply.fits(m); ferr != nil {
		return fmt.Errorf("message %d: %w", m.ID, ferr), nil
	}

	resp := reply.response()
	resp.By, resp.Run, resp.At, resp.SenderReads = run.Area, run.ID, now, reads

	if reply.Verdict == bus.VerdictForwarded {
		channel, rerr := route(reply.To)
		if rerr != nil {
			return fmt.Errorf("message %d: %w", m.ID, rerr), nil
		}

		resp.Channel = channel
	}

	_, err = bus.Respond(ctx, tx, m.ID, &resp)
	if errors.Is(err, bus.ErrNotHeld) || errors.Is(err, bus.ErrForward) || errors.Is(err, bus.ErrVerdict) || errors.Is(err, bus.ErrAnswer) {
		return err, nil
	}

	return nil, err
}

// ReplyText is the text of the answered or refused reply to message id, empty when it has none.
func (o *Output) ReplyText(id int64) string {
	reply := o.Replies[strconv.FormatInt(id, 10)]
	if reply.Verdict == bus.VerdictAnswered || reply.Verdict == bus.VerdictRefused {
		return reply.response().Text
	}

	return ""
}

// claim gives the run the messages it takes; a deep run also takes the user's request for one.
func claim(ctx context.Context, tx *sql.Tx, run *Run, messages []int64) error {
	in := bus.RunInbox{}

	var err error

	for _, id := range messages {
		if _, err = in.Claim(ctx, tx, id, run.ID, run.Started); err != nil {
			return err
		}
	}

	if run.Kind == KindDeep {
		take := func(id int64) (bool, error) { return in.Claim(ctx, tx, id, run.ID, run.Started) }
		if derr := claimDeep(ctx, tx, run, take); derr != nil {
			return derr
		}
	}

	if run.Kind == KindMessage || run.Kind == KindCall || run.Kind == KindDeep {
		_, err = in.ClaimReads(ctx, tx, run.Area, run.ID, run.Started)
	}

	return err
}

// claimDeep takes the queued deep requests and marks a run that got one from the user as asked.
func claimDeep(ctx context.Context, tx *sql.Tx, run *Run, take func(id int64) (bool, error)) error {
	queued, err := bus.QueuedDeep(ctx, tx, run.Area)
	if err != nil {
		return err
	}

	for i := range queued {
		ok, cerr := take(queued[i].ID)
		if cerr != nil {
			return cerr
		}

		run.Asked = run.Asked || ok && queued[i].Sender == bus.SubscriberUser
	}

	if !run.Asked {
		return nil
	}

	if _, err = tx.ExecContext(ctx, `UPDATE area_run SET asked = 1 WHERE id = ?`, run.ID); err != nil {
		return fmt.Errorf("asked: %w", err)
	}

	return nil
}

// SetSession names the session a run's claude runs as.
func (r *Runs) SetSession(ctx context.Context, id int64, session string) error {
	if _, err := r.DB.ExecContext(ctx, `UPDATE area_run SET session = ? WHERE id = ?`, session, id); err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	return nil
}

// SetItem names the issue a run's sketch chat works on.
func (r *Runs) SetItem(ctx context.Context, id, item int64) error {
	if _, err := r.DB.ExecContext(ctx, `UPDATE area_run SET item = ? WHERE id = ?`, item, id); err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	return nil
}

// SetSketch stores the sketch flags a run's chat was launched with.
func (r *Runs) SetSketch(ctx context.Context, id int64, words string) error {
	if _, err := r.DB.ExecContext(ctx, `UPDATE area_run SET sketch = ? WHERE id = ?`, words, id); err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	return nil
}

// ErrNoOpenRun is a SetReport on a run that is not open.
var ErrNoOpenRun = errors.New("no such open run")

// SetReport stores the text as the report of the open run, answered; the run's end keeps it.
func (r *Runs) SetReport(ctx context.Context, id int64, text string) error {
	out, err := json.Marshal(Output{Result: ResAnswer, Report: text})
	if err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	res, err := r.DB.ExecContext(ctx, `UPDATE area_run SET output = ? WHERE id = ? AND ended = 0`, string(out), id)
	if err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("area run %d: %w", id, ErrNoOpenRun)
	}

	return nil
}

// Accumulate adds out and o to the output and outcome of the open run id; an out with a report sets the run's result
// and report. ErrNoOpenRun: the run ended.
func (r *Runs) Accumulate(ctx context.Context, id int64, out *Output, o *Outcome) error {
	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		var rawOut, rawDone string

		err := tx.QueryRowContext(ctx, `SELECT output, outcome FROM area_run WHERE id = ? AND ended = 0`, id).Scan(&rawOut, &rawDone)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoOpenRun
		}

		var (
			cur  Output
			done Outcome
		)

		err = errors.Join(err, json.Unmarshal([]byte(rawOut), &cur), json.Unmarshal([]byte(rawDone), &done))
		if err != nil {
			return err
		}

		cur.add(out)
		done.add(o)

		newOut, err := json.Marshal(cur)
		if err != nil {
			return fmt.Errorf("output: %w", err)
		}

		newDone, err := json.Marshal(done)
		if err != nil {
			return fmt.Errorf("outcome: %w", err)
		}

		const update = `UPDATE area_run SET output = ?, outcome = ? WHERE id = ?`
		if _, err = tx.ExecContext(ctx, update, string(newOut), string(newDone), id); err != nil {
			return fmt.Errorf("store: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	return nil
}

// add appends out's blocks to o's; a report replaces o's result and report.
func (o *Output) add(out *Output) {
	if out.Report != "" {
		o.Result, o.Report = out.Result, out.Report
	}

	o.Answer = cmp.Or(out.Answer, o.Answer)
	o.Issues, o.Instructions = append(o.Issues, out.Issues...), append(o.Instructions, out.Instructions...)
	o.AskOff, o.Asks, o.Checks = append(o.AskOff, out.AskOff...), append(o.Asks, out.Asks...), append(o.Checks, out.Checks...)
	o.Broken, o.Messages, o.Jobs = append(o.Broken, out.Broken...), append(o.Messages, out.Messages...), append(o.Jobs, out.Jobs...)
	o.Actions, o.Subscribe = append(o.Actions, out.Actions...), append(o.Subscribe, out.Subscribe...)
	o.Unsubscribe, o.Deep = append(o.Unsubscribe, out.Unsubscribe...), append(o.Deep, out.Deep...)
	o.LandedChecked, o.Tasks = append(o.LandedChecked, out.LandedChecked...), append(o.Tasks, out.Tasks...)
	o.Triage, o.Levels = append(o.Triage, out.Triage...), append(o.Levels, out.Levels...)
	o.Settings, o.DeputyRechecked = append(o.Settings, out.Settings...), append(o.DeputyRechecked, out.DeputyRechecked...)
	o.FindingClasses = append(o.FindingClasses, out.FindingClasses...)

	for k, v := range out.Replies {
		if o.Replies == nil {
			o.Replies = map[string]Reply{}
		}

		o.Replies[k] = v
	}
}

func (o *Outcome) add(more *Outcome) {
	for _, id := range more.Issues {
		if !slices.Contains(o.Issues, id) {
			o.Issues = append(o.Issues, id)
		}
	}

	o.Instructions = append(o.Instructions, more.Instructions...)
	o.Asks, o.Checks, o.Sent = append(o.Asks, more.Asks...), append(o.Checks, more.Checks...), append(o.Sent, more.Sent...)
	o.Subscribe, o.Actions = append(o.Subscribe, more.Subscribe...), append(o.Actions, more.Actions...)
	o.Errors, o.Acted = append(o.Errors, more.Errors...), append(o.Acted, more.Acted...)
	o.Settings = append(o.Settings, more.Settings...)
	o.DocCommit, o.DocDiff = cmp.Or(more.DocCommit, o.DocCommit), cmp.Or(more.DocDiff, o.DocDiff)
}

// AnswerSession ends each `#ID` delivery to session that out's replies name, as its verdict says; route gives a
// forward's channel. A reply that cannot apply is returned.
func (r *Runs) AnswerSession(ctx context.Context, session string, out *Output, route func(to string) (string, error)) []error {
	var errs []error

	now := r.Now().Unix()

	for _, key := range slices.Sorted(maps.Keys(out.Replies)) {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			errs = append(errs, fmt.Errorf("reply %q: not a message number", key))

			continue
		}

		reply := out.Replies[key]
		resp := reply.response()
		resp.By, resp.At = session, now

		if reply.Verdict == bus.VerdictForwarded {
			if resp.Channel, err = route(reply.To); err != nil {
				errs = append(errs, fmt.Errorf("message %d: %w", id, err))

				continue
			}
		}

		if _, err = bus.RespondSession(ctx, r.DB, id, session, &resp); err != nil {
			errs = append(errs, fmt.Errorf("message %d: %w", id, err))
		}
	}

	return errs
}

// End closes a run with its result, output and what patrol did with it.
func (r *Runs) End(ctx context.Context, run *Run) error {
	out, err := json.Marshal(run.Output)
	if err != nil {
		return fmt.Errorf("area run %d: %w", run.ID, err)
	}

	done, err := json.Marshal(run.Outcome)
	if err != nil {
		return fmt.Errorf("area run %d: %w", run.ID, err)
	}

	run.Ended = r.Now().Unix()

	err = store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		res, xerr := tx.ExecContext(ctx, `UPDATE area_run SET ended = ?, result = ?, output = ?, outcome = ?, tokens = ?, minutes = ?
			WHERE id = ? AND ended = 0`, run.Ended, run.Result, string(out), string(done), run.Tokens, run.Minutes, run.ID)
		if xerr != nil {
			return fmt.Errorf("update: %w", xerr)
		}

		if _, xerr = tx.ExecContext(ctx, `DELETE FROM run_first_output WHERE run = ?`, run.ID); xerr != nil {
			return fmt.Errorf("first output: %w", xerr)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}

		return recordDone(ctx, tx, run)
	})
	if err != nil {
		return fmt.Errorf("area run %d: %w", run.ID, err)
	}

	return nil
}

// recordDone journals the run's end with the sender of the delivery it still holds.
func recordDone(ctx context.Context, tx *sql.Tx, run *Run) error {
	sender, err := bus.HeldSender(ctx, tx, run.ID)
	if err != nil {
		return err
	}

	_, err = journal.Record(ctx, tx, &journal.Event{At: run.Ended, Kind: bus.EventRunDone, Actor: bus.SubscriberPatrol,
		Payload: journal.JSON(map[string]any{keyAgent: run.Area, "run": run.ID, keyKind: run.Kind, keyResult: run.Result,
			"sender": sender})})

	return err
}

// Open are the runs not ended, of every agent.
func (r *Runs) Open(ctx context.Context) ([]Run, error) {
	return r.list(ctx, `WHERE ended = 0 ORDER BY id`)
}

// Of are the agent's newest n runs, newest first.
func (r *Runs) Of(ctx context.Context, agent string, n int) ([]Run, error) {
	return r.list(ctx, `WHERE area = ? ORDER BY id DESC LIMIT ?`, agent, n)
}

// Page are the agent's newest n runs that started at or before at (0: any), newest first.
func (r *Runs) Page(ctx context.Context, agent string, at int64, n int) ([]Run, error) {
	return r.list(ctx, `WHERE area = ? AND (? = 0 OR started <= ?) ORDER BY id DESC LIMIT ?`, agent, at, at, n)
}

// MessagesBefore are the agent's newest n messages sent at or before at (0: any), oldest first.
func (r *Runs) MessagesBefore(ctx context.Context, agent string, at int64, n int) ([]Message, error) {
	rows, err := bus.MessagesBefore(ctx, r.DB, agent, at, n, r.Now().Unix())
	if err != nil {
		return nil, fmt.Errorf("messages to %s: %w", agent, err)
	}

	out, err := messagesOf(rows)
	if err != nil {
		return nil, fmt.Errorf("messages to %s: %w", agent, err)
	}

	return out, nil
}

// Talk counts the agent's runs, messages and sent deliveries.
func (r *Runs) Talk(ctx context.Context, agent string) (int, error) {
	var runs int

	if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM area_run WHERE area = ?`, agent).Scan(&runs); err != nil {
		return 0, fmt.Errorf("runs of %s: %w", agent, err)
	}

	msgs, err := bus.MessageCount(ctx, r.DB, agent, r.Now().Unix())
	if err != nil {
		return 0, fmt.Errorf("talk of %s: %w", agent, err)
	}

	sent, err := bus.SentCount(ctx, r.DB, agent)
	if err != nil {
		return 0, fmt.Errorf("talk of %s: %w", agent, err)
	}

	return runs + msgs + sent, nil
}

// FirstMessage is the id of the agent's oldest message, 0 when it has none.
func (r *Runs) FirstMessage(ctx context.Context, agent string) (int64, error) {
	return bus.FirstMessage(ctx, r.DB, agent, r.Now().Unix())
}

// endedRuns are the ended runs but each agent's newest of a kind, which LastStart reads, and those a delivery or a clear names.
const endedRuns = `FROM area_run WHERE ended > 0 AND ended < ? AND id NOT IN (SELECT max(id) FROM area_run GROUP BY area, kind)
	AND ` + bus.RunsHeld + `
	AND id NOT IN (SELECT run FROM area_cleared)`

// StaleRuns counts the runs PruneRuns drops.
func StaleRuns(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	var n int64

	if err := db.QueryRowContext(ctx, `SELECT count(*) `+endedRuns, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count ended area runs: %w", err)
	}

	return n, nil
}

// PruneRuns drops the runs that ended before the unix time and returns how many.
func PruneRuns(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE `+endedRuns, before)
	if err != nil {
		return 0, fmt.Errorf("prune ended area runs: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune ended area runs: %w", err)
	}

	return n, nil
}

// LastStart is when the agent's last run of kind started, 0 for never.
func (r *Runs) LastStart(ctx context.Context, agent, kind string) (int64, error) {
	var at int64

	err := r.DB.QueryRowContext(ctx, `SELECT coalesce(max(started), 0) FROM area_run WHERE area = ? AND kind = ?`, agent, kind).
		Scan(&at)
	if err != nil {
		return 0, fmt.Errorf("area runs of %s: %w", agent, err)
	}

	return at, nil
}

// LastResult is the result of the agent's newest ended run with an id below before, empty when none.
func (r *Runs) LastResult(ctx context.Context, agent string, before int64) (string, error) {
	var res string

	err := r.DB.QueryRowContext(ctx, `SELECT result FROM area_run WHERE area = ? AND ended > 0 AND id < ? ORDER BY id DESC LIMIT 1`,
		agent, before).Scan(&res)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("area runs of %s: %w", agent, err)
	}

	return res, nil
}

// QueueDeep queues a deep pass of the agent from sender: delta body, an agent's reason, the deep job run and its HEAD.
// While one is queued it returns that one's id, unless sender outranks it: the user over an agent over patrol.
func (r *Runs) QueueDeep(ctx context.Context, agent, sender, body, reason string, jobRun int64, head string) (id int64,
	queued bool, err error) {
	payload, err := json.Marshal(map[string]any{"job_run": jobRun, "head": head, keyReason: reason})
	if err != nil {
		return 0, false, fmt.Errorf("queue deep %s: %w", agent, err)
	}

	err = store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		waiting, werr := bus.QueuedDeep(ctx, tx, agent)
		if werr != nil {
			return werr
		}

		row := &bus.Row{At: r.Now().Unix(), Channel: bus.ChannelRun, Recipient: agent, Sender: sender,
			Blocks: bus.TextBlocks(body), Expects: bus.ExpectsAnswer, Kind: bus.KindDeep, Payload: string(payload)}

		id, queued, werr = putDeep(ctx, tx, waiting, row)

		return werr
	})
	if err != nil {
		return 0, false, fmt.Errorf("queue deep %s: %w", agent, err)
	}

	return id, queued, nil
}

// putDeep inserts row while no deep request waits, rewrites the waiting one when row outranks it, else keeps it.
func putDeep(ctx context.Context, tx *sql.Tx, waiting []bus.DeepRow, row *bus.Row) (id int64, queued bool, err error) {
	switch {
	case len(waiting) == 0:
		id, err = bus.Insert(ctx, tx, row)
	case deepRank(row.Sender) > deepRank(waiting[0].Sender):
		id, err = waiting[0].ID, bus.RewriteDeep(ctx, tx, waiting[0].ID, row)
	default:
		return waiting[0].ID, false, nil
	}

	if err != nil {
		return 0, false, err
	}

	return id, true, nil
}

// The ranks of a deep request's sender, lowest first.
const (
	rankPatrol = iota
	rankAgent
	rankUser
)

func deepRank(sender string) int {
	switch sender {
	case bus.SubscriberPatrol:
		return rankPatrol
	case bus.SubscriberUser:
		return rankUser
	}

	return rankAgent
}

// QueuedDeep are the agent's queued deep requests, oldest first.
func (r *Runs) QueuedDeep(ctx context.Context, agent string) ([]bus.DeepRow, error) {
	list, err := bus.QueuedDeep(ctx, r.DB, agent)
	if err != nil {
		return nil, fmt.Errorf("queued deep %s: %w", agent, err)
	}

	return list, nil
}

// DeepAsked tells whether a queued deep pass of the area waits for its start.
func (r *Runs) DeepAsked(ctx context.Context, agent string) (bool, error) {
	list, err := r.QueuedDeep(ctx, agent)

	return len(list) > 0, err
}

// DeepHead is the HEAD the zone delta of the agent's oldest queued deep request read; empty when none names one.
func (r *Runs) DeepHead(ctx context.Context, agent string) (string, error) {
	list, err := r.QueuedDeep(ctx, agent)
	if err != nil || len(list) == 0 {
		return "", err
	}

	return list[0].Head, nil
}

// DeepDelta is the zone delta of the deep request the run took; false when it took none.
func (r *Runs) DeepDelta(ctx context.Context, run int64) (body string, ok bool, err error) {
	return bus.TakenDeep(ctx, r.DB, run)
}

// AnswerDeep marks the deep requests the run took answered.
func (r *Runs) AnswerDeep(ctx context.Context, run int64) error {
	if _, err := bus.AnswerRun(ctx, r.DB, run, bus.KindDeep, r.Now().Unix()); err != nil {
		return fmt.Errorf("area run %d: %w", run, err)
	}

	return nil
}

// LastDeep is the agent's newest ended deep run with an answer; false when it has none.
func (r *Runs) LastDeep(ctx context.Context, agent string) (Run, bool, error) {
	list, err := r.list(ctx, `WHERE area = ? AND kind = ? AND result IN (?, ?) ORDER BY id DESC LIMIT 1`, agent, KindDeep,
		ResClean, ResFindings)
	if err != nil || len(list) == 0 {
		return Run{}, false, err
	}

	return list[0], true, nil
}

// ByID is the run id; false when it is gone.
func (r *Runs) ByID(ctx context.Context, id int64) (Run, bool, error) {
	list, err := r.list(ctx, `WHERE id = ?`, id)
	if err != nil || len(list) == 0 {
		return Run{}, false, err
	}

	return list[0], true, nil
}

// SetDaily marks a deep run as the one given its daily lists.
func (r *Runs) SetDaily(ctx context.Context, id int64) error {
	if _, err := r.DB.ExecContext(ctx, `UPDATE area_run SET daily = 1 WHERE id = ?`, id); err != nil {
		return fmt.Errorf("area run %d: %w", id, err)
	}

	return nil
}

// LastDaily is the agent's newest deep run marked daily that ended with an answer; false when it has none.
func (r *Runs) LastDaily(ctx context.Context, agent string) (Run, bool, error) {
	list, err := r.list(ctx, `WHERE area = ? AND kind = ? AND daily = 1 AND result IN (?, ?) ORDER BY id DESC LIMIT 1`, agent,
		KindDeep, ResClean, ResFindings)
	if err != nil || len(list) == 0 {
		return Run{}, false, err
	}

	return list[0], true, nil
}

// Say queues a message to the area, with the files already stored in FilesDir.
func (r *Runs) Say(ctx context.Context, agent, author, body string, files ...MessageFile) (int64, error) {
	return insertMessage(ctx, r.DB, r.Now().Unix(), agent, author, body, files, 0, bus.Topic{})
}

// SayAnswer is Say for a message that owes an answer whoever sends it, so it starts the agent's run.
func (r *Runs) SayAnswer(ctx context.Context, agent, author, body string) (int64, error) {
	return insertMessage(ctx, r.DB, r.Now().Unix(), agent, author, body, nil, 0, bus.Topic{}, bus.ExpectsAnswer)
}

// insertMessage writes a message on q, so it joins the caller's transaction; event is the journal event behind it, 0 for none.
func insertMessage(ctx context.Context, q store.Querier, at int64, agent, author, body string, files []MessageFile,
	event int64, about bus.Topic, expects ...bus.Expects) (int64, error) {
	want := bus.ExpectsFrom(author, agent)
	if len(expects) > 0 {
		want = expects[0]
	}

	b := bus.TextBlocks(body)
	for _, f := range files {
		b.Refs = append(b.Refs, bus.Ref{Kind: bus.RefFile, ID: f.File, Name: f.Name, Media: f.Kind})
	}

	return bus.Insert(ctx, q, &bus.Row{At: at, Channel: bus.ChannelRun, Recipient: agent, Sender: author, Blocks: b,
		Expects: want, CauseEvent: event, CauseStep: about.Step, Item: about.Item, Task: about.Task})
}

// MessageFiles are the files of message id and the area it was sent to; no agent when there is no such message.
func (r *Runs) MessageFiles(ctx context.Context, id int64) (agent string, files []MessageFile, err error) {
	agent, list, err := bus.MessageFiles(ctx, r.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil, nil
	}

	if err != nil {
		return "", nil, fmt.Errorf("message %d: %w", id, err)
	}

	if err = json.Unmarshal([]byte(list), &files); err != nil {
		return "", nil, fmt.Errorf("message %d: %w", id, err)
	}

	return agent, files, nil
}

// SayOnce queues body about the topic unless the same body from author about it still waits; 0 when it does. expects
// overrides the sender's usual one.
func (r *Runs) SayOnce(ctx context.Context, agent, author, body string, about bus.Topic, expects ...bus.Expects) (int64, error) {
	return r.SayOnceOn(ctx, r.DB, agent, author, body, about, expects...)
}

// SayOnceOn is SayOnce on q, so it joins the caller's transaction.
func (r *Runs) SayOnceOn(ctx context.Context, q store.Querier, agent, author, body string, about bus.Topic,
	expects ...bus.Expects) (int64, error) {
	waits, err := bus.QueuedFrom(ctx, q, agent, author, body, about)
	if err != nil {
		return 0, fmt.Errorf("message to %s: %w", agent, err)
	}

	if waits {
		return 0, nil
	}

	return insertMessage(ctx, q, r.Now().Unix(), agent, author, body, nil, 0, about, expects...)
}

// Messages are the agent's newest n messages, oldest first; queued is the first n no run took, in the order sent.
func (r *Runs) Messages(ctx context.Context, agent string, n int, queued bool) ([]Message, error) {
	rows, err := bus.MessagesTo(ctx, r.DB, agent, n, queued, r.Now().Unix())
	if err != nil {
		return nil, fmt.Errorf("messages to %s: %w", agent, err)
	}

	out, err := messagesOf(rows)
	if err != nil {
		return nil, fmt.Errorf("messages to %s: %w", agent, err)
	}

	if queued {
		if err = r.addDesignerAnswers(ctx, out); err != nil {
			return nil, fmt.Errorf("messages to %s: %w", agent, err)
		}
	}

	return out, nil
}

// Taken are the messages the run claimed, in the order sent.
func (r *Runs) Taken(ctx context.Context, run int64) ([]Message, error) {
	rows, err := bus.TakenBy(ctx, r.DB, run)
	if err != nil {
		return nil, fmt.Errorf("messages of run %d: %w", run, err)
	}

	out, err := messagesOf(rows)
	if err != nil {
		return nil, fmt.Errorf("messages of run %d: %w", run, err)
	}

	return out, nil
}

// Unanswered are the messages the run took that owe a reply its output's replies lack or give unfit.
func (r *Runs) Unanswered(ctx context.Context, run *Run) ([]Unfit, error) {
	taken, err := r.Taken(ctx, run.ID)
	if err != nil {
		return nil, err
	}

	var out []Unfit

	for i := range taken {
		m := &taken[i]
		if run.owesNoReply(m) {
			continue
		}

		why := errNoReply
		if reply, ok := run.Output.Replies[strconv.FormatInt(m.ID, 10)]; ok {
			why = reply.fits(m)
		}

		if why != nil {
			out = append(out, Unfit{Message: *m, Why: why})
		}
	}

	return out, nil
}

func messagesOf(rows []bus.RunMessage) ([]Message, error) {
	var out []Message

	for i := range rows {
		m := Message{ID: rows[i].ID, Area: rows[i].Recipient, At: rows[i].At, Author: rows[i].Sender, Body: rows[i].Body, Run: rows[i].Run,
			Expects: rows[i].Expects, ReplyTo: rows[i].ReplyTo, Question: rows[i].Question, Blocks: rows[i].Blocks}

		if err := json.Unmarshal([]byte(rows[i].Files), &m.Files); err != nil {
			return nil, err //nolint:wrapcheck // the caller wraps it
		}

		if rows[i].Kind == bus.KindAction {
			var p checkPayload
			if err := json.Unmarshal([]byte(rows[i].Payload), &p); err != nil {
				return nil, err //nolint:wrapcheck // the caller wraps it
			}

			m.Body = checkMessage(&StoredCheck{ID: rows[i].ID, Item: rows[i].Item, Agent: rows[i].Recipient, Text: rows[i].Body,
				Command: p.Command, Dir: p.Dir, Bind: p.Bind, On: p.On, Seen: len(p.Seen), Approval: p.Approval})
			m.CheckBind, m.checkItem, m.checkDue = p.Bind, rows[i].Item, p.Due
		}

		out = append(out, m)
	}

	return out, nil
}

// ReadsOnly tells a message that needs only a read: it starts no run and owes no reply.
func (m *Message) ReadsOnly() bool { return bus.ReadsOnly(m.Expects, m.ReplyTo) }

// Clear hides the conversation up to the agent's newest ended run; no row goes and the cutoff never drops.
func (r *Runs) Clear(ctx context.Context, agent, by string) error {
	_, err := r.DB.ExecContext(ctx, `INSERT INTO area_cleared (area, run, at, by)
		SELECT ?, coalesce(max(id), 0), ?, ? FROM area_run WHERE area = ? AND ended != 0
		ON CONFLICT (area) DO UPDATE SET run = max(run, excluded.run), at = excluded.at, by = excluded.by`,
		agent, r.Now().Unix(), by, agent)
	if err != nil {
		return fmt.Errorf("clear %s: %w", agent, err)
	}

	return nil
}

// Hides tells a message taken by a run at or below the cutoff; a queued one is never hidden.
func (c Cleared) Hides(m *Message) bool { return m.Run > 0 && m.Run <= c.Run }

// ClearedOf is the agent's cutoff; zero when it was never cleared.
func (r *Runs) ClearedOf(ctx context.Context, agent string) (Cleared, error) {
	var c Cleared

	err := r.DB.QueryRowContext(ctx, `SELECT run FROM area_cleared WHERE area = ?`, agent).Scan(&c.Run)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Cleared{}, fmt.Errorf("cleared %s: %w", agent, err)
	}

	return c, nil
}

const areaRunColumns = `id, area, kind, session, item, sketch, head, started, ended, result, output, outcome, tokens, minutes, daily, asked`

// RecentRuns are the runs but chat's that are open or ended at or after since (0: open only), oldest first.
func RecentRuns(ctx context.Context, q store.Querier, since int64) ([]Run, error) {
	return listRuns(ctx, q, `WHERE kind != ? AND (ended = 0 OR (? > 0 AND ended >= ?)) ORDER BY id`, KindChat, since, since)
}

func (r *Runs) list(ctx context.Context, where string, args ...any) ([]Run, error) {
	return listRuns(ctx, r.DB, where, args...)
}

func listRuns(ctx context.Context, q store.Querier, where string, args ...any) ([]Run, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+areaRunColumns+` FROM area_run `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("area runs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Run

	for rows.Next() {
		var (
			x             Run
			output, outco string
		)

		if err = rows.Scan(&x.ID, &x.Area, &x.Kind, &x.Session, &x.Item, &x.Sketch, &x.Head, &x.Started, &x.Ended, &x.Result, &output, &outco,
			&x.Tokens, &x.Minutes, &x.Daily, &x.Asked); err != nil {
			return nil, fmt.Errorf("area runs: %w", err)
		}

		if err = json.Unmarshal([]byte(output), &x.Output); err != nil {
			return nil, fmt.Errorf("area run %d: %w", x.ID, err)
		}

		if err = json.Unmarshal([]byte(outco), &x.Outcome); err != nil {
			return nil, fmt.Errorf("area run %d: %w", x.ID, err)
		}

		out = append(out, x)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("area runs: %w", err)
	}

	return out, nil
}
