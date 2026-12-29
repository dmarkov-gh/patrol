package launch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Launch is one conversation of a session: a start, a resume of it, or a new one after a clear.
type Launch struct {
	ID         int64           `json:"id"`
	Session    string          `json:"session"`
	Kind       string          `json:"kind"`
	Task       string          `json:"task,omitempty"`
	ClaudeID   string          `json:"claude_id"`
	Profile    string          `json:"profile,omitempty"`
	Transcript string          `json:"transcript"`
	Model      string          `json:"model,omitempty"`
	Effort     string          `json:"effort,omitempty"`
	Started    int64           `json:"started"`
	Last       int64           `json:"last,omitempty"`
	Tokens     int             `json:"tokens"`
	Minutes    int             `json:"minutes"`
	Calls      map[string]Call `json:"calls,omitempty"`
	Usage      *Usage          `json:"usage,omitempty"` // nil: unknown
	Size       int64           `json:"-"`
	Done       bool            `json:"done,omitempty"`
	// Expected is what the launch asked for; Reported what its SessionStart said. Model stays the transcript's.
	Expected Facts `json:"expected"`
	Reported Facts `json:"reported"`
	// The transcript's tally when the launch started; Tokens, Minutes and Calls hold only what came past it.
	BaseTokens  int             `json:"-"`
	BaseMinutes int             `json:"-"`
	BaseCalls   map[string]Call `json:"-"`
	BaseUsage   *Usage          `json:"-"`
	// Log marks a Transcript that is the run's own output, truncated at its start; not stored.
	Log bool `json:"-"`
}

// Facts are what a launch's SessionStart can be checked by; "" is unknown.
type Facts struct {
	Cwd    string `json:"cwd,omitempty"`
	Agent  string `json:"agent,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Mode   string `json:"mode,omitempty"`
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func New(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

// Note records a launch, the transcript as it stands being its base; a resumed session reopens its row, base kept.
func (s *Store) Note(ctx context.Context, l *Launch) error {
	if err := s.closeEarlier(ctx, l); err != nil {
		return err
	}

	path := l.Transcript
	if l.Log {
		path = ""
	}

	base := Read(path)

	calls, err := json.Marshal(base.Calls)
	if err != nil {
		return fmt.Errorf("launch %s base calls: %w", l.Session, err)
	}

	baseUsage, err := json.Marshal(base.Usage)
	if err != nil {
		return fmt.Errorf("launch %s base usage: %w", l.Session, err)
	}

	expected, err := json.Marshal(l.Expected)
	if err != nil {
		return fmt.Errorf("launch %s expected: %w", l.Session, err)
	}

	_, err = s.db.ExecContext(ctx, `INSERT INTO launch (session, kind, task_key, claude_id, profile, transcript, model, effort, started,
			base_tokens, base_minutes, base_calls, base_usage, expected)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (session, claude_id) DO UPDATE SET done = 0, transcript = excluded.transcript,
			profile = excluded.profile, effort = coalesce(nullif(excluded.effort, ''), effort), expected = excluded.expected,
			reported = '{}'`,
		l.Session, l.Kind, l.Task, l.ClaudeID, l.Profile, l.Transcript, l.Model, l.Effort, s.now().Unix(),
		base.Tokens, base.Minutes, string(calls), string(baseUsage), string(expected))
	if err != nil {
		return fmt.Errorf("launch %s: %w", l.Session, err)
	}

	return nil
}

// Latest is the session's newest launch; false when it has none.
func (s *Store) Latest(ctx context.Context, session string) (Launch, bool, error) {
	list, err := s.list(ctx, `WHERE session = ? ORDER BY id DESC LIMIT 1`, session)
	if err != nil || len(list) == 0 {
		return Launch{}, false, err
	}

	return list[0], true, nil
}

// Of is the launch of the session's conversation claudeID; false when there is none.
func (s *Store) Of(ctx context.Context, session, claudeID string) (Launch, bool, error) {
	list, err := s.list(ctx, `WHERE session = ? AND claude_id = ?`, session, claudeID)
	if err != nil || len(list) == 0 {
		return Launch{}, false, err
	}

	return list[0], true, nil
}

// Report stores what the SessionStart of the session's conversation claudeID said.
func (s *Store) Report(ctx context.Context, session, claudeID string, f *Facts) error {
	b, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("launch %s reported: %w", session, err)
	}

	if _, err = s.db.ExecContext(ctx, `UPDATE launch SET reported = ? WHERE session = ? AND claude_id = ?`,
		string(b), session, claudeID); err != nil {
		return fmt.Errorf("launch %s reported: %w", session, err)
	}

	return nil
}

// Since are the launches started at or after since, oldest first.
func (s *Store) Since(ctx context.Context, since int64) ([]Launch, error) {
	return s.list(ctx, `WHERE started >= ? ORDER BY id`, since)
}

// ByTask are the task's launches of one kind, oldest first.
func (s *Store) ByTask(ctx context.Context, task, kind string) ([]Launch, error) {
	return s.list(ctx, `WHERE task_key = ? AND kind = ? ORDER BY id`, task, kind)
}

// Open are the launches not done, oldest first.
func (s *Store) Open(ctx context.Context) ([]Launch, error) {
	return s.list(ctx, `WHERE done = 0 ORDER BY id`)
}

// Collect rereads the transcripts that grew since the last read; a launch whose conversation is no longer live and
// did not grow is done.
func (s *Store) Collect(ctx context.Context, live func(session, claudeID string) bool) error {
	open, err := s.Open(ctx)
	if err != nil {
		return err
	}

	var errs []error

	for i := range open {
		errs = append(errs, s.collect(ctx, &open[i], live(open[i].Session, open[i].ClaudeID)))
	}

	return errors.Join(errs...)
}

// Recount rereads done launches started since, skipping gone transcripts and any launch with a later one of its
// conversation or transcript; it returns how many changed minutes.
func (s *Store) Recount(ctx context.Context, since int64) (int, error) {
	list, err := s.list(ctx, `WHERE done = 1 AND started >= ?
		AND (claude_id = '' OR id IN (SELECT max(id) FROM launch GROUP BY claude_id))
		AND id IN (SELECT max(id) FROM launch GROUP BY transcript) ORDER BY id`, since)
	if err != nil {
		return 0, err
	}

	var (
		errs    []error
		changed int
	)

	for i := range list {
		if _, err := os.Stat(list[i].Transcript); err != nil {
			continue
		}

		was, err := s.reread(ctx, &list[i], sizeOf(list[i].Transcript))
		errs = append(errs, err)

		if err == nil && was {
			changed++
		}
	}

	return changed, errors.Join(errs...)
}

// idle is a launch done and last written before the unix time ?1, of a session that is gone or ended.
const idle = `done = 1 AND max(last, started) < ?1
	AND NOT EXISTS (SELECT 1 FROM session s WHERE s.name = launch.session AND s.state <> 'ended')`

const endedTranscriptsSQL = `SELECT DISTINCT transcript FROM launch WHERE transcript <> '' AND ` + idle + `
		AND NOT EXISTS (SELECT 1 FROM session s WHERE s.claude_id = launch.claude_id AND s.claude_id <> '')
		AND NOT EXISTS (SELECT 1 FROM launch o WHERE o.transcript = launch.transcript AND NOT (o.done = 1 AND max(o.last, o.started) < ?1))
		ORDER BY transcript`

// EndedTranscripts are the transcript paths of idle launches that no live launch or session's claude_id still names.
func (s *Store) EndedTranscripts(ctx context.Context, before int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, endedTranscriptsSQL, before)
	if err != nil {
		return nil, fmt.Errorf("ended transcripts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var path string

		if err = rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("ended transcripts: %w", err)
		}

		out = append(out, path)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("ended transcripts: %w", err)
	}

	return out, nil
}

// StaleRows counts the idle launches PruneRows drops.
func (s *Store) StaleRows(ctx context.Context, before int64) (int64, error) {
	var n int64

	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM launch WHERE `+idle, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count idle launches: %w", err)
	}

	return n, nil
}

// PruneRows drops the idle launches before the unix time and returns how many.
func (s *Store) PruneRows(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM launch WHERE `+idle, before)
	if err != nil {
		return 0, fmt.Errorf("prune idle launches: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune idle launches: %w", err)
	}

	return n, nil
}

// closeEarlier reads and closes the open rows that would else take l's turns: the conversation's of other sessions, and
// for a log those of other conversations on its path.
func (s *Store) closeEarlier(ctx context.Context, l *Launch) error {
	log := ""
	if l.Log {
		log = l.Transcript
	}

	open, err := s.list(ctx, `WHERE done = 0 AND (claude_id = ? AND session <> ? OR ? <> '' AND transcript = ? AND claude_id <> ?)
		ORDER BY id`, l.ClaudeID, l.Session, log, log, l.ClaudeID)
	if err != nil {
		return err
	}

	for i := range open {
		if err := s.collect(ctx, &open[i], true); err != nil {
			return err
		}

		if _, err := s.db.ExecContext(ctx, `UPDATE launch SET done = 1 WHERE id = ?`, open[i].ID); err != nil {
			return fmt.Errorf("launch %d: %w", open[i].ID, err)
		}
	}

	return nil
}

func (s *Store) collect(ctx context.Context, l *Launch, live bool) error {
	size := sizeOf(l.Transcript)

	if size == l.Size {
		if live {
			return nil
		}

		_, err := s.db.ExecContext(ctx, `UPDATE launch SET done = 1 WHERE id = ?`, l.ID)
		if err != nil {
			return fmt.Errorf("launch %d: %w", l.ID, err)
		}

		return nil
	}

	_, err := s.reread(ctx, l, size)

	return err
}

// reread stores the transcript's tally past the base on l's row and reports whether its minutes changed.
func (s *Store) reread(ctx context.Context, l *Launch, size int64) (bool, error) {
	full := Read(l.Transcript)
	t := own(&full, l.BaseTokens, l.BaseMinutes, l.BaseCalls)

	calls, err := json.Marshal(t.Calls)
	if err != nil {
		return false, fmt.Errorf("launch %d calls: %w", l.ID, err)
	}

	usage := ""

	if u := ownUsage(&full, l); u != nil {
		raw, merr := json.Marshal(u)
		if merr != nil {
			return false, fmt.Errorf("launch %d usage: %w", l.ID, merr)
		}

		usage = string(raw)
	}

	_, err = s.db.ExecContext(ctx, `UPDATE launch SET model = coalesce(nullif(?, ''), model), last = ?, tokens = ?, minutes = ?,
		calls = ?, usage = ?, size = ? WHERE id = ?`, t.Model, t.Last, t.Tokens, t.Minutes, string(calls), usage, size, l.ID)
	if err != nil {
		return false, fmt.Errorf("launch %d: %w", l.ID, err)
	}

	return t.Minutes != l.Minutes, nil
}

// own is t past the base, clamped at zero so a shrunk transcript never gives a negative row.
func own(in *Tally, baseTokens, baseMinutes int, baseCalls map[string]Call) Tally {
	t := *in
	t.Tokens = max(0, t.Tokens-baseTokens)
	t.Minutes = max(0, t.Minutes-baseMinutes)

	calls := make(map[string]Call, len(t.Calls))

	for k, c := range t.Calls {
		b := baseCalls[k]
		if d := (Call{Calls: max(0, c.Calls-b.Calls), Tokens: max(0, c.Tokens-b.Tokens)}); d != (Call{}) {
			calls[k] = d
		}
	}

	t.Calls = calls

	return t
}

// ownUsage is the usage of t past l's base; nil when the base's is unknown, a row from before usage with a base of its
// own, so that earlier turns never count as its own. FirstPrompt is that of the first main request past the base's.
func ownUsage(t *Tally, l *Launch) *Usage {
	base := l.BaseUsage

	switch {
	case t.Usage == nil:
		return nil
	case base == nil && (l.BaseTokens != 0 || l.BaseMinutes != 0):
		return nil
	case base == nil:
		base = &Usage{CacheRead: new(0)}
	}

	u := *t.Usage

	if u.CacheRead != nil && base.CacheRead != nil {
		u.CacheRead = new(max(0, *u.CacheRead-*base.CacheRead))
	} else {
		u.CacheRead = nil
	}

	u.Input = max(0, u.Input-base.Input)
	u.CacheCreation = max(0, u.CacheCreation-base.CacheCreation)
	u.Output = max(0, u.Output-base.Output)
	u.Thinking = max(0, u.Thinking-base.Thinking)
	u.Requests = max(0, u.Requests-base.Requests)
	u.ToolCalls = max(0, u.ToolCalls-base.ToolCalls)
	u.ResultChars = max(0, u.ResultChars-base.ResultChars)
	u.FirstPrompt = 0

	if base.MainRequests < len(t.requests) {
		u.FirstPrompt = t.requests[base.MainRequests].Prompt()
	}

	// A continued conversation reads its own history from the cache.
	if base.MainRequests > 0 {
		u.FirstCacheRead = nil
	}

	u.MainRequests = max(0, u.MainRequests-base.MainRequests)

	return &u
}

// sizeOf is the bytes of the transcript and its subagents' transcripts, a cheap mark of growth.
func sizeOf(path string) int64 {
	var n int64

	if st, err := os.Stat(path); err == nil {
		n += st.Size()
	}

	subs, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "*.jsonl"))
	for _, f := range subs {
		if st, err := os.Stat(f); err == nil {
			n += st.Size()
		}
	}

	return n
}

const columns = `id, session, kind, task_key, claude_id, profile, transcript, model, effort, started, last, tokens, minutes, ` +
	`calls, size, done, base_tokens, base_minutes, base_calls, usage, base_usage, expected, reported`

func (s *Store) list(ctx context.Context, where string, args ...any) ([]Launch, error) {
	//nolint:gosec // where is one of this package's literals
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM launch `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("launches: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Launch

	for rows.Next() {
		var (
			l                Launch
			calls, baseCalls string
			usage, baseUsage string
			expect, report   string
		)

		if err = rows.Scan(&l.ID, &l.Session, &l.Kind, &l.Task, &l.ClaudeID, &l.Profile, &l.Transcript, &l.Model, &l.Effort, &l.Started,
			&l.Last, &l.Tokens, &l.Minutes, &calls, &l.Size, &l.Done, &l.BaseTokens, &l.BaseMinutes, &baseCalls, &usage, &baseUsage,
			&expect, &report); err != nil {
			return nil, fmt.Errorf("launches: %w", err)
		}

		if err = json.Unmarshal([]byte(expect), &l.Expected); err != nil {
			return nil, fmt.Errorf("launch %d expected: %w", l.ID, err)
		}

		if err = json.Unmarshal([]byte(report), &l.Reported); err != nil {
			return nil, fmt.Errorf("launch %d reported: %w", l.ID, err)
		}

		if err = json.Unmarshal([]byte(calls), &l.Calls); err != nil {
			return nil, fmt.Errorf("launch %d calls: %w", l.ID, err)
		}

		if err = json.Unmarshal([]byte(baseCalls), &l.BaseCalls); err != nil {
			return nil, fmt.Errorf("launch %d base calls: %w", l.ID, err)
		}

		if l.Usage, err = usageOf(usage); err != nil {
			return nil, fmt.Errorf("launch %d usage: %w", l.ID, err)
		}

		if l.BaseUsage, err = usageOf(baseUsage); err != nil {
			return nil, fmt.Errorf("launch %d base usage: %w", l.ID, err)
		}

		out = append(out, l)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("launches: %w", err)
	}

	return out, nil
}

// usageOf is the Usage a column holds; nil for an empty one.
func usageOf(raw string) (*Usage, error) {
	if raw == "" {
		return nil, nil //nolint:nilnil // an empty column is an unknown usage
	}

	var u Usage
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	return &u, nil
}
