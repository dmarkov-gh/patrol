package rollouts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"patrol/internal/store"
)

const (
	Deploying = "deploying"
	Choosing  = "choosing"
	Running   = "running"
	Stopped   = "stopped"
	Done      = "done"

	OK      = "ok"
	Off     = "off"
	Error   = "error"
	Skipped = "skipped"

	// Choice is the check a skip by the user leaves on a rollout that never ran.
	Choice = "choice"

	attempts = 2
	retry    = time.Minute
)

var (
	ErrUnknown   = errors.New("unknown rollout check")
	ErrNoRollout = errors.New("unknown rollout")
	ErrNotReady  = errors.New("rollout check not started or already recorded")
	ErrState     = errors.New("rollout cannot do that now")
	ErrVerdict   = errors.New("unknown check verdict")
	ErrStatus    = errors.New("unknown rollout status")
)

func verdicts() []string { return []string{OK, Off, Error, Skipped, Stopped} }

func statuses() []string { return []string{Deploying, Choosing, Running, Stopped, Done} }

type (
	Repository struct {
		db *sql.DB
	}

	// Deploy is what patrol saw start: a ref of a repo's service in an env.
	Deploy struct {
		Repo    string
		Service string
		Env     string
		Ref     string
		SHA     string
		JobURL  string
		Base    string
	}

	// MR is a task MR the deploy carries, with its card's rollout signals.
	MR struct {
		Key     string `json:"key"`
		URL     string `json:"url"`
		Signals string `json:"signals,omitempty"`
	}

	// Check is due at DueAt once scheduled; zero until the check before it passed.
	Check struct {
		RolloutID int64  `json:"-"`
		Name      string `json:"name"`
		Delay     int64  `json:"delay"`
		DueAt     int64  `json:"due_at"`
		StartedAt int64  `json:"started_at,omitempty"`
		Attempts  int    `json:"attempts,omitempty"`
		Verdict   string `json:"verdict,omitempty"`
		Text      string `json:"text,omitempty"`
		Report    string `json:"report,omitempty"`
		At        int64  `json:"at,omitempty"`
		Routed    bool   `json:"-"`
	}

	Rollout struct {
		ID       int64   `json:"id"`
		Repo     string  `json:"repo"`
		Service  string  `json:"service"`
		Env      string  `json:"env"`
		Ref      string  `json:"ref"`
		SHA      string  `json:"sha"`
		JobURL   string  `json:"job_url,omitempty"`
		Status   string  `json:"status"`
		DeployAt int64   `json:"deploy_at"`
		RunAt    int64   `json:"run_at,omitempty"`
		DoneAt   int64   `json:"done_at,omitempty"`
		ClaudeID string  `json:"claude_id,omitempty"`
		Profile  string  `json:"profile,omitempty"`
		Base     string  `json:"base,omitempty"`
		MRs      []MR    `json:"mrs"`
		Checks   []Check `json:"checks"`
	}

	// Offset is a check scheduled at run_at plus After.
	Offset struct {
		Name  string
		After time.Duration
	}
)

// Failed reports whether a check ended with a verdict other than ok or skipped.
func (o *Rollout) Failed() bool {
	return slices.ContainsFunc(o.Checks, func(c Check) bool {
		return c.Verdict != "" && c.Verdict != OK && c.Verdict != Skipped
	})
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// Open records a deploy, or links more MRs to one already recorded; a redeploy of a ref that never served starts over.
func (r *Repository) Open(ctx context.Context, d *Deploy, mrs []MR, now time.Time) (int64, error) {
	var id int64

	err := r.db.QueryRowContext(ctx,
		`INSERT INTO rollout (repo, service, env, ref, sha, job_url, status, deploy_at, base) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (env, service, ref, sha) DO UPDATE SET job_url = `+
			`CASE WHEN excluded.job_url = '' THEN rollout.job_url ELSE excluded.job_url END,
		   deploy_at = CASE WHEN rollout.status = 'stopped' AND rollout.run_at = 0 THEN excluded.deploy_at ELSE rollout.deploy_at END,
		   status = CASE WHEN rollout.status = 'stopped' AND rollout.run_at = 0 THEN 'deploying' ELSE rollout.status END,
		   base = CASE WHEN rollout.status = 'stopped' AND rollout.run_at = 0 THEN excluded.base ELSE rollout.base END
		 RETURNING id`,
		d.Repo, d.Service, d.Env, d.Ref, d.SHA, d.JobURL, Deploying, now.Unix(), d.Base).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("open rollout %s %s %s: %w", d.Env, d.Service, d.Ref, err)
	}

	_, err = r.db.ExecContext(ctx,
		`DELETE FROM rollout_check WHERE rollout_id = ? AND (SELECT status FROM rollout WHERE id = ?) = 'deploying'`, id, id)
	if err != nil {
		return 0, fmt.Errorf("reopen rollout %d: %w", id, err)
	}

	for _, m := range mrs {
		_, err = r.db.ExecContext(ctx,
			`INSERT INTO rollout_mr (rollout_id, task_key, mr_url, signals) VALUES (?, ?, ?, ?)
			 ON CONFLICT (rollout_id, mr_url) DO UPDATE SET signals = `+
				`CASE WHEN excluded.signals = '' THEN rollout_mr.signals ELSE excluded.signals END`,
			id, m.Key, m.URL, m.Signals)
		if err != nil {
			return 0, fmt.Errorf("link rollout %d to %s: %w", id, m.URL, err)
		}
	}

	return id, nil
}

// Stall stops a deploy that never served its ref with a verdict of its own; routed ones need no message.
func (r *Repository) Stall(ctx context.Context, id int64, verdict, text string, now time.Time, routed bool) error {
	return r.exec(ctx, fmt.Sprintf("stall rollout %d", id), []any{id, now.Unix(), verdict, text, routed},
		`INSERT OR REPLACE INTO rollout_check (rollout_id, name, due_at, started_at, verdict, text, at, routed) `+
			`VALUES (?1, 'deploy', ?2, ?2, ?3, ?4, ?2, ?5)`,
		`UPDATE rollout SET status = 'stopped' WHERE id = ?1`)
}

// Displace stops a deploy another ref replaced, skipping its unfinished checks; a redeploy starts it over.
func (r *Repository) Displace(ctx context.Context, id int64, text string, now time.Time) error {
	return r.exec(ctx, fmt.Sprintf("displace rollout %d", id), []any{id, now.Unix(), text},
		`UPDATE rollout_check SET verdict = 'skipped', text = ?3, at = ?2, routed = 1 WHERE rollout_id = ?1 AND verdict = ''`,
		`INSERT OR REPLACE INTO rollout_check (rollout_id, name, due_at, started_at, verdict, text, at, routed) `+
			`VALUES (?1, 'deploy', ?2, ?2, 'off', ?3, ?2, 0)`,
		`UPDATE rollout SET status = 'stopped', run_at = 0 WHERE id = ?1`)
}

// Wait marks a deploy that serves its ref as waiting for the user's pick of checks.
func (r *Repository) Wait(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE rollout SET status = ? WHERE id = ? AND status = ?`, Choosing, id, Deploying)
	if err != nil {
		return fmt.Errorf("wait rollout %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: rollout %d is not deploying", ErrState, id)
	}

	return nil
}

// Run starts the checks the user picked for a waiting deploy, counted from at; the first is due at its offset.
func (r *Repository) Run(ctx context.Context, id int64, at time.Time, offsets []Offset) error {
	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE rollout SET status = ?, run_at = ? WHERE id = ? AND status = ?`,
			Running, at.Unix(), id, Choosing)
		if err != nil {
			return fmt.Errorf("run rollout %d: %w", id, err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: rollout %d is not waiting for a pick", ErrState, id)
		}

		for i, o := range offsets {
			due := int64(0)
			if i == 0 {
				due = at.Add(o.After).Unix()
			}

			_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO rollout_check (rollout_id, name, delay, due_at) VALUES (?, ?, ?, ?)`,
				id, o.Name, int64(o.After/time.Second), due)
			if err != nil {
				return fmt.Errorf("schedule %s of rollout %d: %w", o.Name, id, err)
			}
		}

		return nil
	})
}

// Skip ends a waiting deploy without checks; its choice check, left unrouted, carries the skip to the parts.
func (r *Repository) Skip(ctx context.Context, id int64, now time.Time) error {
	o, err := r.Get(ctx, id)
	if err != nil {
		return err
	}

	if o.Status != Choosing {
		return fmt.Errorf("%w: rollout %d is %s", ErrState, id, o.Status)
	}

	return r.exec(ctx, fmt.Sprintf("skip rollout %d", id), []any{id, now.Unix()},
		`INSERT OR REPLACE INTO rollout_check (rollout_id, name, due_at, started_at, verdict, text, at, routed) `+
			`VALUES (?1, 'choice', ?2, ?2, 'skipped', 'skipped by the user', ?2, 0)`,
		`UPDATE rollout SET status = 'done', done_at = ?2 WHERE id = ?1`)
}

// SkippedByUser tells that the user skipped the rollout's checks.
func (o *Rollout) SkippedByUser() bool {
	return slices.ContainsFunc(o.Checks, func(c Check) bool { return c.Name == Choice && c.Verdict == Skipped })
}

func (r *Repository) Extend(ctx context.Context, id int64, offsets []Offset, now time.Time) error {
	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		runAt, pending, err := extendable(ctx, tx, id)
		if err != nil {
			return err
		}

		added, err := addChecks(ctx, tx, id, offsets)
		if err != nil {
			return err
		}

		if added == 0 {
			return fmt.Errorf("%w: rollout %d has these checks", ErrState, id)
		}

		if pending > 0 {
			return nil
		}

		return scheduleExtension(ctx, tx, id, now, runAt)
	})
}

// extendable reads a rollout that ran clean and is the latest of its service, with its count of pending checks.
func extendable(ctx context.Context, tx *sql.Tx, id int64) (runAt, pending int64, err error) {
	var bad, newer int64

	var status string

	err = tx.QueryRowContext(ctx,
		`SELECT o.status, o.run_at, (SELECT COUNT(*) FROM rollout_check WHERE rollout_id = o.id AND verdict NOT IN ('', 'ok')),
		   (SELECT COUNT(*) FROM rollout_check WHERE rollout_id = o.id AND verdict = ''),
		   (SELECT COUNT(*) FROM rollout n WHERE n.env = o.env AND n.service = o.service AND n.id > o.id AND n.run_at > 0)
		 FROM rollout o WHERE o.id = ?`, id).
		Scan(&status, &runAt, &bad, &pending, &newer)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, fmt.Errorf("%w: %d", ErrNoRollout, id)
	}

	if err != nil {
		return 0, 0, fmt.Errorf("extend rollout %d: %w", id, err)
	}

	if runAt == 0 || bad > 0 || newer > 0 || status != Running && status != Done {
		return 0, 0, fmt.Errorf("%w: rollout %d is %s", ErrState, id, status)
	}

	return runAt, pending, nil
}

func addChecks(ctx context.Context, tx *sql.Tx, id int64, offsets []Offset) (int, error) {
	added := 0

	for _, o := range offsets {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rollout_check (rollout_id, name, delay, due_at) VALUES (?, ?, ?, 0)`,
			id, o.Name, int64(o.After/time.Second))
		if err != nil {
			return 0, fmt.Errorf("add %s to rollout %d: %w", o.Name, id, err)
		}

		n, _ := res.RowsAffected()
		added += int(n)
	}

	return added, nil
}

func scheduleExtension(ctx context.Context, tx *sql.Tx, id int64, now time.Time, runAt int64) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE rollout_check SET due_at = MAX(?2, ?3 + delay)
		 WHERE rollout_id = ?1 AND name = `+
			`(SELECT name FROM rollout_check WHERE rollout_id = ?1 AND verdict = '' AND due_at = 0 ORDER BY delay LIMIT 1)`,
		id, now.Unix(), runAt)
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE rollout SET status = 'running', done_at = 0 WHERE id = ?`, id)
	}

	if err != nil {
		return fmt.Errorf("schedule extension of rollout %d: %w", id, err)
	}

	return nil
}

// Supersede ends an env's earlier deploys of the service once another ref runs there.
func (r *Repository) Supersede(ctx context.Context, env, service string, by int64, now time.Time) error {
	return r.exec(ctx, fmt.Sprintf("supersede %s %s", env, service), []any{now.Unix(), env, service, by},
		`UPDATE rollout_check SET verdict = 'skipped', text = 'superseded by #' || ?4, at = ?1
		 WHERE verdict = '' AND rollout_id IN (SELECT id FROM rollout WHERE env = ?2 AND service = ?3 AND id < ?4 AND status <> 'done')`,
		`UPDATE rollout SET status = 'done', done_at = ?1 WHERE env = ?2 AND service = ?3 AND id < ?4 AND status <> 'done'`)
}

// Overtaken skips one replaced deploy's pending checks and ends it, leaving the first check unrouted for one note.
func (r *Repository) Overtaken(ctx context.Context, id int64, text string, now time.Time) error {
	return r.exec(ctx, fmt.Sprintf("overtake rollout %d", id), []any{id, now.Unix(), text},
		`UPDATE rollout_check SET verdict = 'skipped', text = ?3, at = ?2, routed = 0 WHERE rollout_id = ?1 AND verdict = '' `+
			`AND name = (SELECT name FROM rollout_check WHERE rollout_id = ?1 AND verdict = '' ORDER BY delay, name LIMIT 1)`,
		`UPDATE rollout_check SET verdict = 'skipped', text = ?3, at = ?2, routed = 1 WHERE rollout_id = ?1 AND verdict = ''`,
		`UPDATE rollout SET status = 'done', done_at = ?2 WHERE id = ?1`)
}

// Due returns the scheduled checks of running deploys whose time came.
func (r *Repository) Due(ctx context.Context, now time.Time) ([]Check, error) {
	return r.checks(ctx, `SELECT c.rollout_id, c.name, c.due_at, c.started_at FROM rollout_check c JOIN rollout o ON o.id = c.rollout_id
		 WHERE o.status = 'running' AND c.verdict = '' AND c.started_at = 0 AND c.due_at > 0 AND c.due_at <= ?
		 ORDER BY c.due_at`, now.Unix())
}

// Stale returns the checks started before since that have no verdict yet.
func (r *Repository) Stale(ctx context.Context, since time.Time) ([]Check, error) {
	return r.checks(ctx,
		`SELECT rollout_id, name, due_at, started_at FROM rollout_check WHERE verdict = '' AND started_at > 0 AND started_at < ?`,
		since.Unix())
}

// RunNow brings a running deploy's scheduled check forward, or restarts a stopped one from where it stopped.
func (r *Repository) RunNow(ctx context.Context, id int64, now time.Time) error {
	o, err := r.Get(ctx, id)
	if err != nil {
		return err
	}

	what := fmt.Sprintf("run rollout %d now", id)

	switch {
	case o.Status == Running && o.Started() == nil:
		return r.exec(ctx, what, []any{id, now.Unix()},
			`UPDATE rollout_check SET due_at = ?2 WHERE rollout_id = ?1 AND verdict = '' AND started_at = 0 AND due_at > 0`)
	case o.Status == Stopped && o.RunAt == 0:
		return r.exec(ctx, what, []any{id, now.Unix()},
			`DELETE FROM rollout_check WHERE rollout_id = ?1`,
			`UPDATE rollout SET status = 'deploying', deploy_at = ?2, base = '' WHERE id = ?1`)
	case o.Status == Stopped:
		return r.exec(ctx, what, []any{id, now.Unix()},
			`UPDATE rollout_check SET verdict = '', text = '', report = '', at = 0, started_at = 0, attempts = 0, routed = 0, due_at = ?2
			 WHERE rollout_id = ?1 AND verdict IN ('off', 'error', 'stopped')`,
			`UPDATE rollout SET status = 'running' WHERE id = ?1`)
	}

	return fmt.Errorf("%w: rollout %d is %s", ErrState, id, o.Status)
}

// Start marks a check as handed to its session.
func (r *Repository) Start(ctx context.Context, id int64, name string, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE rollout_check SET started_at = ?, attempts = attempts + 1 WHERE rollout_id = ? AND name = ?`,
		now.Unix(), id, name)
	if err != nil {
		return fmt.Errorf("start check %d %s: %w", id, name, err)
	}

	return nil
}

// oneLine drops control characters and newlines.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}

		return c
	}, s)), " ")
}

// Record stores the verdict of a started check: text on one line, as the sidebar types it into patrol's terminal, and
// points as the report's markdown list. ok schedules the next check, off stops the deploy.
func (r *Repository) Record(ctx context.Context, id int64, name, verdict, text string, now time.Time, points ...string) error {
	if !slices.Contains(verdicts(), verdict) {
		return fmt.Errorf("record check %d %s: %w %q", id, name, ErrVerdict, verdict)
	}

	var report []string

	for _, p := range points {
		if p = oneLine(p); p != "" {
			report = append(report, "- "+p)
		}
	}

	res, err := r.db.ExecContext(ctx,
		`UPDATE rollout_check SET verdict = ?, text = ?, report = ?, at = ?
		 WHERE rollout_id = ? AND name = ? AND verdict = '' AND started_at > 0`,
		verdict, oneLine(text), strings.Join(report, "\n"), now.Unix(), id, name)
	if err != nil {
		return fmt.Errorf("record check %d %s: %w", id, name, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %d %s", ErrNotReady, id, name)
	}

	if verdict != OK {
		return r.setStatus(ctx, id, Stopped)
	}

	return r.exec(ctx, fmt.Sprintf("schedule after %d %s", id, name), []any{id, now.Unix()},
		`UPDATE rollout_check SET due_at = MAX(?2, (SELECT run_at FROM rollout WHERE id = ?1) + delay)
		 WHERE rollout_id = ?1 AND name = `+
			`(SELECT name FROM rollout_check WHERE rollout_id = ?1 AND verdict = '' AND due_at = 0 ORDER BY delay LIMIT 1)`,
		`UPDATE rollout SET status = 'done', done_at = ?2 WHERE id = ?1 AND status = 'running'
		   AND NOT EXISTS (SELECT 1 FROM rollout_check WHERE rollout_id = ?1 AND verdict = '')`)
}

// Retry puts a check whose session died or ran out of time back a minute later; the last attempt stops the deploy.
func (r *Repository) Retry(ctx context.Context, id int64, name, why string, now time.Time) error {
	return r.exec(ctx, fmt.Sprintf("retry check %d %s", id, name), []any{id, name, why, now.Unix(), now.Add(retry).Unix(), attempts},
		`UPDATE rollout SET status = 'stopped' WHERE id = ?1
		   AND EXISTS (SELECT 1 FROM rollout_check WHERE rollout_id = ?1 AND name = ?2 AND verdict = '' AND attempts >= ?6)`,
		`UPDATE rollout_check SET verdict = 'error', text = ?3, at = ?4 WHERE rollout_id = ?1 AND name = ?2 AND verdict = '' AND attempts >= ?6`,
		`UPDATE rollout_check SET started_at = 0, due_at = ?5, text = ?3 WHERE rollout_id = ?1 AND name = ?2 AND verdict = ''`)
}

// Requeue puts a started check back, still due at its original time, without spending its attempt; a late verdict is refused.
func (r *Repository) Requeue(ctx context.Context, id int64, name, why string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE rollout_check SET started_at = 0, text = ?, attempts = max(attempts - 1, 0)
		WHERE rollout_id = ? AND name = ? AND verdict = '' AND started_at > 0`, why, id, name)
	if err != nil {
		return fmt.Errorf("requeue check %d %s: %w", id, name, err)
	}

	return nil
}

// Started is the check whose session runs now.
func (o *Rollout) Started() *Check {
	for i, c := range o.Checks {
		if c.Verdict == "" && c.StartedAt > 0 {
			return &o.Checks[i]
		}
	}

	return nil
}

// Stop ends the running check by hand; the deploy stays stopped until run again or cancelled.
func (r *Repository) Stop(ctx context.Context, id int64, now time.Time) error {
	o, err := r.Get(ctx, id)
	if err != nil {
		return err
	}

	c := o.Started()
	if c == nil {
		return fmt.Errorf("%w: rollout %d runs no check", ErrState, id)
	}

	return r.exec(ctx, fmt.Sprintf("stop rollout %d", id), []any{id, c.Name, now.Unix()},
		`UPDATE rollout_check SET verdict = 'stopped', text = 'stopped by hand', at = ?3, routed = 1 WHERE rollout_id = ?1 AND name = ?2`,
		`UPDATE rollout SET status = 'stopped' WHERE id = ?1`)
}

// Cancel takes a deploy off the schedule, skipping its unfinished checks.
func (r *Repository) Cancel(ctx context.Context, id int64, now time.Time) error {
	o, err := r.Get(ctx, id)
	if err != nil {
		return err
	}

	if o.Status == Done {
		return fmt.Errorf("%w: rollout %d is done", ErrState, id)
	}

	// A deploy that never served has no checks; its cancel shows as one.
	return r.exec(ctx, fmt.Sprintf("cancel rollout %d", id), []any{id, now.Unix()},
		`UPDATE rollout_check SET verdict = 'skipped', text = 'cancelled', at = ?2 WHERE rollout_id = ?1 AND verdict = ''`,
		`INSERT OR IGNORE INTO rollout_check (rollout_id, name, due_at, started_at, verdict, text, at, routed)
		 SELECT ?1, 'deploy', ?2, ?2, 'skipped', 'cancelled', ?2, 1 WHERE NOT EXISTS (SELECT 1 FROM rollout_check WHERE rollout_id = ?1)`,
		`UPDATE rollout SET status = 'done', done_at = ?2 WHERE id = ?1`)
}

// Delete forgets a deploy and its checks.
func (r *Repository) Delete(ctx context.Context, id int64) error {
	return r.exec(ctx, fmt.Sprintf("delete rollout %d", id), []any{id},
		`DELETE FROM rollout_check WHERE rollout_id = ?1`,
		`DELETE FROM rollout_mr WHERE rollout_id = ?1`,
		`DELETE FROM rollout WHERE id = ?1`)
}

// Unrouted returns the verdicts patrol has not acted on yet, with their rollouts.
func (r *Repository) Unrouted(ctx context.Context) ([]*Rollout, error) {
	ids, err := r.unroutedIDs(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]*Rollout, 0, len(ids))

	for _, id := range ids {
		o, err := r.Get(ctx, id)
		if err != nil {
			return nil, err
		}

		out = append(out, o)
	}

	return out, nil
}

func (r *Repository) Routed(ctx context.Context, id int64, name string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE rollout_check SET routed = 1 WHERE rollout_id = ? AND name = ?`, id, name); err != nil {
		return fmt.Errorf("route check %d %s: %w", id, name, err)
	}

	return nil
}

// Converse keeps the conversation and its profile for the deploy's later checks, unless one is kept already.
func (r *Repository) Converse(ctx context.Context, id int64, claudeID, profile string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE rollout SET claude_id = ?, profile = ? WHERE id = ? AND claude_id = ''`,
		claudeID, profile, id); err != nil {
		return fmt.Errorf("keep rollout %d conversation: %w", id, err)
	}

	return nil
}

// Session names the session of the deploy's checks.
func (o *Rollout) Session() string {
	return "rollout:" + o.Service + ":" + o.Env + ":" + o.Ref
}

const rolloutColumns = `id, repo, service, env, ref, sha, job_url, status, deploy_at, run_at, done_at, claude_id, profile, base`

func scanRollout(s interface{ Scan(dest ...any) error }) (*Rollout, error) {
	var o Rollout

	err := s.Scan(&o.ID, &o.Repo, &o.Service, &o.Env, &o.Ref, &o.SHA, &o.JobURL, &o.Status,
		&o.DeployAt, &o.RunAt, &o.DoneAt, &o.ClaudeID, &o.Profile, &o.Base)
	if err != nil {
		return nil, fmt.Errorf("scan rollout: %w", err)
	}

	return &o, nil
}

// Get returns a rollout with its MRs and checks; ErrNoRollout when there is none.
func (r *Repository) Get(ctx context.Context, id int64) (*Rollout, error) {
	o, err := scanRollout(r.db.QueryRowContext(ctx, `SELECT `+rolloutColumns+` FROM rollout WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %d", ErrNoRollout, id)
	}

	if err != nil {
		return nil, err
	}

	return o, r.fill(ctx, o)
}

// List returns every rollout kept, newest first.
func (r *Repository) List(ctx context.Context) ([]*Rollout, error) {
	out, err := r.selectRollouts(ctx)
	if err != nil {
		return nil, err
	}

	for _, o := range out {
		if err := r.fill(ctx, o); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// Tracked tells whether a deploy of the task's service in env is recorded, so its card item needs no planner.
func (r *Repository) Tracked(ctx context.Context, key, env, service string) (bool, error) {
	return r.recorded(ctx, key, env, service, false)
}

// Live tells whether a deploy of the task's service in env is still deploying, choosing or running.
func (r *Repository) Live(ctx context.Context, key, env, service string) (bool, error) {
	return r.recorded(ctx, key, env, service, true)
}

// Unfinished lists the task's deploys that are not done, as "#ID env service status".
func (r *Repository) Unfinished(ctx context.Context, key string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT o.id, o.env, o.service, o.status FROM rollout o JOIN rollout_mr m ON m.rollout_id = o.id
		 WHERE m.task_key = ? AND o.status <> 'done' ORDER BY o.id`, key)
	if err != nil {
		return nil, fmt.Errorf("unfinished rollouts of %s: %w", key, err)
	}
	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var (
			id                   int64
			env, service, status string
		)

		if err = rows.Scan(&id, &env, &service, &status); err != nil {
			return nil, fmt.Errorf("scan rollout: %w", err)
		}

		out = append(out, fmt.Sprintf("#%d %s %s %s", id, env, service, status))
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read unfinished rollouts: %w", rerr)
	}

	return out, nil
}

// Finished counts the deploys done before before, which Prune drops.
func (r *Repository) Finished(ctx context.Context, before time.Time) (int, error) {
	var n int

	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rollout WHERE status = 'done' AND done_at < ?`, before.Unix()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count old rollouts: %w", err)
	}

	return n, nil
}

// Prune drops the deploys done before before; it returns how many.
func (r *Repository) Prune(ctx context.Context, before time.Time) (int, error) {
	n, err := r.Finished(ctx, before)
	if err != nil {
		return 0, err
	}

	err = r.exec(ctx, "prune rollouts", []any{before.Unix()},
		`DELETE FROM rollout_check WHERE rollout_id IN (SELECT id FROM rollout WHERE status = 'done' AND done_at < ?1)`,
		`DELETE FROM rollout_mr WHERE rollout_id IN (SELECT id FROM rollout WHERE status = 'done' AND done_at < ?1)`,
		`DELETE FROM rollout WHERE status = 'done' AND done_at < ?1`)

	return n, err
}

// OrphanLogs lists the check logs under .run/rollout whose rollout has no row.
// The files are listed before the ids are read, so the log of a rollout opened in between is not listed.
func (r *Repository) OrphanLogs(ctx context.Context, run string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(run, "rollout", "*-*.jsonl"))
	if err != nil {
		return nil, fmt.Errorf("list rollout logs: %w", err)
	}

	live, err := r.liveIDs(ctx)
	if err != nil {
		return nil, err
	}

	var orphans []string

	for _, f := range files {
		prefix, _, _ := strings.Cut(filepath.Base(f), "-")

		if id, perr := strconv.ParseInt(prefix, 10, 64); perr == nil && !live[id] {
			orphans = append(orphans, f)
		}
	}

	return orphans, nil
}

// SweepLogs removes the logs OrphanLogs lists and returns how many.
func (r *Repository) SweepLogs(ctx context.Context, run string) (int, error) {
	files, err := r.OrphanLogs(ctx, run)
	if err != nil {
		return 0, err
	}

	n := 0

	for _, f := range files {
		if rerr := os.Remove(f); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return n, fmt.Errorf("remove rollout log: %w", rerr)
		}

		n++
	}

	return n, nil
}

// recorded tells whether a deploy of the task's service in env is recorded; live asks for an unfinished one.
func (r *Repository) recorded(ctx context.Context, key, env, service string, live bool) (bool, error) {
	var n int

	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM rollout o JOIN rollout_mr m ON m.rollout_id = o.id WHERE m.task_key = ? AND o.env = ? AND o.service = ?
		 AND (NOT ? OR o.status IN (?, ?, ?))`,
		key, env, service, live, Deploying, Choosing, Running).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("recorded rollout %s %s %s: %w", key, env, service, err)
	}

	return n > 0, nil
}

func (r *Repository) liveIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM rollout`)
	if err != nil {
		return nil, fmt.Errorf("select rollouts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	live := map[int64]bool{}

	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan rollout: %w", err)
		}

		live[id] = true
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read rollouts: %w", err)
	}

	return live, nil
}

// exec runs the statements in one transaction, each with the same arguments.
func (r *Repository) exec(ctx context.Context, what string, args []any, qs ...string) error {
	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		for _, q := range qs {
			if _, err := tx.ExecContext(ctx, q, args...); err != nil {
				return fmt.Errorf("%s: %w", what, err)
			}
		}

		return nil
	})
}

func (r *Repository) checks(ctx context.Context, q string, args ...any) ([]Check, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("select checks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Check

	for rows.Next() {
		var c Check
		if err = rows.Scan(&c.RolloutID, &c.Name, &c.DueAt, &c.StartedAt); err != nil {
			return nil, fmt.Errorf("scan check: %w", err)
		}

		out = append(out, c)
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read checks: %w", rerr)
	}

	return out, nil
}

func (r *Repository) setStatus(ctx context.Context, id int64, status string) error {
	if !slices.Contains(statuses(), status) {
		return fmt.Errorf("rollout %d: %w %q", id, ErrStatus, status)
	}

	if _, err := r.db.ExecContext(ctx, `UPDATE rollout SET status = ? WHERE id = ?`, status, id); err != nil {
		return fmt.Errorf("rollout %d %s: %w", id, status, err)
	}

	return nil
}

// unroutedIDs closes its rows before Unrouted reads each rollout, as the connection takes one query at a time.
func (r *Repository) unroutedIDs(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT rollout_id FROM rollout_check WHERE verdict <> '' AND routed = 0 ORDER BY rollout_id`)
	if err != nil {
		return nil, fmt.Errorf("select unrouted checks: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var ids []int64

	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan rollout id: %w", err)
		}

		ids = append(ids, id)
	}

	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("select unrouted checks: %w", err)
	}

	return ids, nil
}

func (r *Repository) fill(ctx context.Context, o *Rollout) error {
	rows, err := r.db.QueryContext(ctx, `SELECT task_key, mr_url, signals FROM rollout_mr WHERE rollout_id = ? ORDER BY task_key`, o.ID)
	if err != nil {
		return fmt.Errorf("select rollout mrs: %w", err)
	}

	for rows.Next() {
		var m MR
		if err = rows.Scan(&m.Key, &m.URL, &m.Signals); err != nil {
			_ = rows.Close()

			return fmt.Errorf("scan rollout mr: %w", err)
		}

		o.MRs = append(o.MRs, m)
	}

	_ = rows.Close()

	if err = rows.Err(); err != nil {
		return fmt.Errorf("select rollout mrs: %w", err)
	}

	rows, err = r.db.QueryContext(ctx,
		`SELECT rollout_id, name, delay, due_at, started_at, attempts, verdict, text, report, at, routed FROM rollout_check
		 WHERE rollout_id = ? ORDER BY delay, due_at`, o.ID)
	if err != nil {
		return fmt.Errorf("select rollout checks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var c Check
		if err = rows.Scan(&c.RolloutID, &c.Name, &c.Delay, &c.DueAt, &c.StartedAt, &c.Attempts,
			&c.Verdict, &c.Text, &c.Report, &c.At, &c.Routed); err != nil {
			return fmt.Errorf("scan rollout check: %w", err)
		}

		o.Checks = append(o.Checks, c)
	}

	if rerr := rows.Err(); rerr != nil {
		return fmt.Errorf("read rollout rows: %w", rerr)
	}

	return nil
}

// selectRollouts closes its rows before List fills each rollout, as the connection takes one query at a time.
func (r *Repository) selectRollouts(ctx context.Context) ([]*Rollout, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+rolloutColumns+` FROM rollout ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("select rollouts: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []*Rollout

	for rows.Next() {
		o, serr := scanRollout(rows)
		if serr != nil {
			return nil, serr
		}

		out = append(out, o)
	}

	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("select rollouts: %w", err)
	}

	return out, nil
}
