// Package proposal keeps the files a session may not write itself, byte for byte as proposed, until the user applies
// or rejects each on the page.
package proposal

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"patrol/internal/bus"
	"patrol/internal/journal"
	"patrol/internal/store"
)

type (
	// Target is how a proposal is written: Repo a task worktree, Lane a steward issue's lane and Local the local/ repo
	// get a commit; Plain, a file outside git or ignored by it, gets a .bak.
	Target string

	// State: Waiting lands with its steward issue; the user decides an Open one.
	State string
)

const (
	Repo  Target = "repo"
	Lane  Target = "lane"
	Local Target = "local"
	Plain Target = "file"

	Open       State = "open"
	Waiting    State = "waiting"
	Applied    State = "applied"
	Rejected   State = "rejected"
	Superseded State = "superseded"
)

// Git says the target is a git repo, where a commit is the record and the way back; the others get a .bak.
func (t Target) Git() bool { return t == Repo || t == Lane || t == Local }

func (t Target) valid() bool {
	switch t {
	case Repo, Lane, Local, Plain:
		return true
	}

	return false
}

const (
	// MaxBytes bounds one proposed file.
	MaxBytes = 1 << 20
	// MaxWhy bounds the reason.
	MaxWhy = 300
	// ConfigFile is the site config under the patrol root, which a fresh build checks.
	ConfigFile = "config.yml"
	// Bak is the suffix of the copy a non-git target keeps of the file it replaced.
	Bak = ".bak"
)

// Journal kinds.
const (
	KindAdded      = "proposal.added"
	KindApplied    = "proposal.applied"
	KindRejected   = "proposal.rejected"
	KindSuperseded = "proposal.superseded"
)

var (
	ErrNoProposal = errors.New("no such proposal")
	ErrBadPath    = errors.New("bad path: want a relative path inside the target, not .git")
	ErrWhy        = fmt.Errorf("give the reason in one line of at most %d bytes", MaxWhy)
	ErrBig        = fmt.Errorf("file over %d bytes", MaxBytes)
	ErrSame       = errors.New("the file already holds these bytes")
	ErrOwner      = errors.New("a proposal belongs to one task or one issue")
	ErrDecided    = errors.New("already decided")
	ErrWaiting    = errors.New("lands with its steward issue")
	ErrMoved      = errors.New("the file changed since the page showed it; look at the new diff")
	ErrNotFile    = errors.New("not a regular file")
	ErrGone       = errors.New("the target is gone; reject the proposal")
	ErrOpenKey    = errors.New("a recommendation of the key is open")
	ErrClosedKey  = errors.New("a recommendation of the key was rejected in the last 14 days")
)

type Proposal struct {
	ID        int64  `json:"id"`
	Task      string `json:"task,omitempty"`
	Issue     int64  `json:"issue,omitempty"`
	Author    string `json:"author"`
	Target    Target `json:"target"`
	Repo      string `json:"repo,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Root      string `json:"root"`
	Path      string `json:"path"`
	Why       string `json:"why"`
	SHA       string `json:"sha"`
	Base      string `json:"base,omitempty"`
	Fork      string `json:"fork,omitempty"`
	Exec      bool   `json:"exec,omitempty"`
	State     State  `json:"state"`
	Note      string `json:"note,omitempty"`
	CreatedAt int64  `json:"created_at"`
	DecidedAt int64  `json:"decided_at,omitempty"`
	// Setting is the key of a recommendation, a dotted one of config.yml or a switch's without a dot; "" for a proposed file.
	Setting        string          `json:"setting,omitempty"`
	Recommendation *Recommendation `json:"recommendation,omitempty"`
	// Card marks a config.yml whose values the user decides after the land; Based says the file it was made against is kept.
	Card  bool `json:"card,omitempty"`
	Based bool `json:"based,omitempty"`
	// CheckTree and CheckFile are the worktree's tree and the file hash its build was asked about.
	CheckTree string `json:"check_tree,omitempty"`
	CheckFile string `json:"check_file,omitempty"`
	// AgreedAt is when the user applied an open proposal that waits for a reload to be written.
	AgreedAt int64 `json:"agreed_at,omitempty"`

	base string // the file read at Add, stored when Based
}

// Recommendation is an agent's case for a setting's value, each text in its own words.
type Recommendation struct {
	Agent     string `json:"agent"`
	Value     string `json:"value"`
	Why       string `json:"why"`
	Reading   string `json:"reading"`
	Expect    string `json:"expect"`
	Risk      string `json:"risk"`
	ReadAfter string `json:"read_after"`
	// Entry are the built-in values of the key's map entry, written with it when the file lacks the entry.
	Entry map[string]string `json:"entry,omitempty"`
	// Was is a switch's value in effect at the filing, Command the command line that sets Value.
	Was     string `json:"was,omitempty"`
	Command string `json:"command,omitempty"`
}

// SettingClosed is how long a rejected recommendation closes its key.
const SettingClosed = 14 * 24 * time.Hour

// Draft is a proposal before it is stored; Base and SHA are read, not given.
type Draft struct {
	Task, Author string
	Issue        int64
	Target       Target
	Repo, Branch string
	Root, Path   string
	Why          string
	Fork         string
	Data         []byte
	Exec         bool
	Delete       bool
	// Direct keeps an issue's proposal Open for the user instead of waiting for the issue's land.
	Direct bool

	Setting        string
	Recommendation *Recommendation
}

// Deletes says the proposal removes its file: its hash is "", what Current gives for a missing file.
func (p *Proposal) Deletes() bool { return p.SHA == "" }

// Display is the file as the user knows it: the repo path, local/…, or a file's full path with ~ for home; of a switch
// its key.
func (p *Proposal) Display() string {
	if p.IsSwitch() {
		return p.Setting
	}

	switch p.Target {
	case Local:
		return "local/" + p.Path
	case Plain:
		full := filepath.Join(p.Root, p.Path)
		if home, err := os.UserHomeDir(); err == nil {
			if rel, rerr := filepath.Rel(home, full); rerr == nil && filepath.IsLocal(rel) {
				return "~/" + rel
			}
		}

		return full
	case Repo, Lane:
	}

	return p.Path
}

// Owner is `task:KEY`, `issue:ID` or patrol for its own.
func (p *Proposal) Owner() string {
	switch {
	case p.Task != "":
		return "task:" + p.Task
	case p.Issue != 0:
		return fmt.Sprintf("issue:%d", p.Issue)
	}

	return "patrol"
}

type Store struct {
	db  *sql.DB
	now func() time.Time
	// cardless says the database lacks the columns of a values card.
	cardless bool
}

func New(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func Sum(data []byte) string {
	s := sha256.Sum256(data)

	return hex.EncodeToString(s[:])
}

// Dropped are the non-blank lines now has more of than old and than data, in now's order.
func Dropped(old, now, data []byte) []string {
	count := func(b []byte) map[string]int {
		m := map[string]int{}
		for line := range strings.SplitSeq(string(b), "\n") {
			m[line]++
		}

		return m
	}

	was, has, kept := count(old), count(now), count(data)

	var out []string

	taken := map[string]int{}

	for line := range strings.SplitSeq(string(now), "\n") {
		if strings.TrimSpace(line) == "" || taken[line] >= min(has[line]-was[line], has[line]-kept[line]) {
			continue
		}

		taken[line]++

		out = append(out, line)
	}

	return out
}

// CleanPath refuses a path that is absolute, leaves its root or reaches into a .git dir.
func CleanPath(rel string) (string, error) {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" || filepath.IsAbs(rel) || rel != filepath.ToSlash(filepath.Clean(rel)) ||
		strings.ContainsFunc(rel, unicode.IsControl) {
		return "", fmt.Errorf("%w: %q", ErrBadPath, rel)
	}

	for part := range strings.SplitSeq(rel, "/") {
		if part == ".." || strings.EqualFold(part, ".git") {
			return "", fmt.Errorf("%w: %q", ErrBadPath, rel)
		}
	}

	return rel, nil
}

func cleanWhy(why string) (string, error) {
	why = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}

		return r
	}, why)), " ")

	if why == "" || len(why) > MaxWhy {
		return "", ErrWhy
	}

	return why, nil
}

// clean is the draft's path and reason as stored, or why it cannot be.
func (d *Draft) clean() (rel, why string, err error) {
	if d.Task != "" && d.Issue != 0 || !d.Target.valid() {
		return "", "", ErrOwner
	}

	if len(d.Data) > MaxBytes {
		return "", "", ErrBig
	}

	if rel, err = CleanPath(d.Path); err != nil {
		return "", "", err
	}

	why, err = cleanWhy(d.Why)

	return rel, why, err
}

// Add stores d as its owner's one live proposal for its file, superseding a live one. An issue's waits for the issue's
// land unless Direct. A returned Superseded proposal means nothing new was stored.
func (s *Store) Add(ctx context.Context, d *Draft) (*Proposal, error) {
	rel, why, err := d.clean()
	if err != nil {
		return nil, err
	}

	old, base, err := Current(d.Root, rel)
	if err != nil {
		return nil, err
	}

	p := &Proposal{
		Task: d.Task, Issue: d.Issue, Author: d.Author, Target: d.Target, Repo: d.Repo, Branch: d.Branch,
		Root: d.Root, Path: rel, Why: why, SHA: Sum(d.Data), Base: base, Fork: d.Fork, Exec: d.Exec, State: Open,
		CreatedAt: s.now().Unix(), Setting: d.Setting, Recommendation: d.Recommendation,
	}

	content := d.Data
	if d.Delete {
		p.SHA, p.Exec, content = "", false, nil
	}

	if content == nil {
		content = []byte{}
	}

	if p.SHA == base {
		return s.supersedeStale(ctx, p)
	}

	if d.Issue != 0 && !d.Direct {
		p.State = Waiting
	}

	if p.keepsBase() {
		p.base, p.Based = string(old), len(old) > 0
	}

	err = store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error { return s.insert(ctx, tx, p, content) })

	return p, err
}

const columns = `id, task, item, author, target, repo, branch, root, path, why, sha, base, exec, state, note,
	created_at, decided_at, fork, setting, recommendation`

func scan(sc store.Scanner) (*Proposal, error) {
	var (
		p   Proposal
		rec string
	)

	err := sc.Scan(&p.ID, &p.Task, &p.Issue, &p.Author, &p.Target, &p.Repo, &p.Branch, &p.Root, &p.Path, &p.Why,
		&p.SHA, &p.Base, &p.Exec, &p.State, &p.Note, &p.CreatedAt, &p.DecidedAt, &p.Fork, &p.Setting, &rec,
		&p.Card, &p.Based, &p.CheckTree, &p.CheckFile, &p.AgreedAt)
	if err != nil {
		return nil, fmt.Errorf("scan proposal: %w", err)
	}

	if rec != "" {
		if err = json.Unmarshal([]byte(rec), &p.Recommendation); err != nil {
			return nil, fmt.Errorf("recommendation of proposal %d: %w", p.ID, err)
		}
	}

	return &p, nil
}

// SettingBlocked refuses a key with an open recommendation, or one rejected within SettingClosed.
func (s *Store) SettingBlocked(ctx context.Context, q store.Querier, key string) error {
	states, err := store.All(ctx, q, func(sc store.Scanner) (State, error) {
		var st State

		err := sc.Scan(&st)

		return st, err
	}, `SELECT state FROM proposal WHERE setting = ? AND (state IN ('open', 'waiting') OR state = 'rejected' AND decided_at > ?)`,
		key, s.now().Add(-SettingClosed).Unix())

	switch {
	case err != nil:
		return fmt.Errorf("recommendations of %s: %w", key, err)
	case slices.Contains(states, Open) || slices.Contains(states, Waiting):
		return ErrOpenKey
	case len(states) > 0:
		return ErrClosedKey
	}

	return nil
}

// Querier is the store's database, for a read outside a transaction.
func (s *Store) Querier() store.Querier { return s.db }

func (s *Store) Get(ctx context.Context, id int64) (*Proposal, error) {
	p, err := store.One(ctx, s.db, scan, `SELECT `+s.columns()+` FROM proposal WHERE id = ?`, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %d", ErrNoProposal, id)
	}

	return p, err
}

// Content is the proposed bytes, checked against the stored hash; a deletion has none.
func (s *Store) Content(ctx context.Context, p *Proposal) ([]byte, error) {
	if p.Deletes() {
		return nil, nil
	}

	data, err := store.One(ctx, s.db, func(sc store.Scanner) ([]byte, error) {
		var b []byte

		err := sc.Scan(&b)

		return b, err
	}, `SELECT content FROM proposal WHERE id = ?`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("content of proposal %d: %w", p.ID, err)
	}

	if Sum(data) != p.SHA {
		return nil, fmt.Errorf("content of proposal %d does not match its hash", p.ID)
	}

	return data, nil
}

// Filter selects proposals; zero fields do not filter, and no State means the live ones.
type Filter struct {
	Task   string
	Issue  int64
	Patrol bool
	States []State
}

func (s *Store) List(ctx context.Context, f Filter) ([]*Proposal, error) {
	q, args := `SELECT `+s.columns()+` FROM proposal WHERE 1`, []any{}

	switch {
	case f.Task != "":
		q, args = q+` AND task = ?`, append(args, f.Task)
	case f.Issue != 0:
		q, args = q+` AND item = ?`, append(args, f.Issue)
	case f.Patrol:
		q += ` AND task = '' AND item = 0`
	}

	states := f.States
	if len(states) == 0 {
		states = []State{Open, Waiting}
	}

	q += ` AND state IN (?` + strings.Repeat(`, ?`, len(states)-1) + `)`
	for _, st := range states {
		args = append(args, st)
	}

	return store.All(ctx, s.db, scan, q+` ORDER BY id`, args...)
}

// Applied are the hashes of the bytes the user applied to each path of a task worktree.
func (s *Store) Applied(ctx context.Context, task, repo, branch string) (map[string][]string, error) {
	type row struct{ path, sha string }

	rows, err := store.All(ctx, s.db, func(sc store.Scanner) (row, error) {
		var r row

		return r, sc.Scan(&r.path, &r.sha)
	}, `SELECT path, sha FROM proposal WHERE task = ? AND target = 'repo' AND repo = ? AND branch = ? AND state = 'applied' AND sha != ''`,
		task, repo, branch)
	if err != nil {
		return nil, fmt.Errorf("applied proposals: %w", err)
	}

	out := map[string][]string{}
	for _, r := range rows {
		out[r.path] = append(out[r.path], r.sha)
	}

	return out, nil
}

// Reject is the user's no to an open proposal; a waiting one goes with its issue.
func (s *Store) Reject(ctx context.Context, id int64, note string) (*Proposal, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	return p, s.decide(ctx, p, Rejected, "user", strings.TrimSpace(note), Open)
}

// Withdraw is the author's own no to its live proposal; a lane one is refused, as WithdrawLane restores its file.
func (s *Store) Withdraw(ctx context.Context, id int64, owner string) (*Proposal, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if p.Owner() != owner || p.Target == Lane {
		return nil, fmt.Errorf("%w: proposal %d is not yours to withdraw", ErrOwner, id)
	}

	return p, s.decide(ctx, p, Rejected, p.Author, "withdrawn", Open, Waiting)
}

// RejectLane is the steward's no to a waiting lane proposal of issue; restore runs first and its error keeps it waiting.
func (s *Store) RejectLane(ctx context.Context, issue, id int64, note string, restore func(*Proposal) error) (
	*Proposal, error,
) {
	p, err := s.restoreLane(ctx, issue, id, restore)
	if err != nil {
		return nil, err
	}

	return p, s.decide(ctx, p, Rejected, "steward", strings.TrimSpace(note), Waiting)
}

// WithdrawLane is RejectLane by the proposal's own author.
func (s *Store) WithdrawLane(ctx context.Context, issue, id int64, restore func(*Proposal) error) (*Proposal, error) {
	p, err := s.restoreLane(ctx, issue, id, restore)
	if err != nil {
		return nil, err
	}

	return p, s.decide(ctx, p, Rejected, p.Author, "withdrawn", Waiting)
}

// AfterReload is the note of a landed file the running build refuses.
const AfterReload = "the running bin/patrol refuses it; the next reload or start writes it once its new build accepts it"

// Landed settles an issue's waiting proposals at its land: the lane ones and the local/ ones it wrote are applied, the
// rest opens for the user.
func (s *Store) Landed(ctx context.Context, issue int64, sha string) error {
	list, err := s.List(ctx, Filter{Issue: issue, States: []State{Waiting}})
	if err != nil {
		return err
	}

	unwritten := map[int64]bool{}

	for _, p := range list {
		if p.Target != Local {
			continue
		}

		_, cur, cerr := Current(p.Root, p.Path)
		if cerr != nil {
			return cerr
		}

		unwritten[p.ID] = cur == p.Base && cur != p.SHA
	}

	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		for _, p := range list {
			to, note := Open, ""

			switch {
			case unwritten[p.ID]:
				note = AfterReload
			case p.Target == Lane || p.Target == Local:
				to, note = Applied, "landed "+sha
			}

			if derr := s.decideTx(ctx, tx, p, to, "steward", note, Waiting); derr != nil {
				return derr
			}
		}

		return nil
	})
}

// Fail keeps why an open proposal was not written in its note, which the next decision replaces.
func (s *Store) Fail(ctx context.Context, id int64, why string) error {
	_, err := store.Exec(ctx, s.db, `UPDATE proposal SET note = ? WHERE id = ? AND state = ?`, why, id, Open)

	return err
}

// Drop rejects an owner's proposals in f.States, the live ones by default, as when its issue goes back to groomed or
// its task is purged.
func (s *Store) Drop(ctx context.Context, f Filter, note string) error {
	list, err := s.List(ctx, Filter{Task: f.Task, Issue: f.Issue, States: f.States})
	if err != nil {
		return err
	}

	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		for _, p := range list {
			if derr := s.decideTx(ctx, tx, p, Rejected, "patrol", note, p.State); derr != nil {
				return derr
			}
		}

		return nil
	})
}

// A rejected recommendation stays while it closes its key.
const settled = `FROM proposal WHERE state IN ('applied', 'rejected', 'superseded') AND decided_at > 0 AND decided_at < ?
	AND NOT (setting != '' AND state = 'rejected' AND decided_at > ?)`

func settledArgs(before int64) []any { return []any{before, time.Now().Add(-SettingClosed).Unix()} }

// StaleSettled counts the decided proposals decided before the unix time, which PruneSettled drops.
func StaleSettled(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	var n int64

	if err := db.QueryRowContext(ctx, `SELECT count(*) `+settled, settledArgs(before)...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count settled proposals: %w", err)
	}

	return n, nil
}

// PruneSettled drops the applied, rejected and superseded proposals decided before the unix time and returns how many.
func PruneSettled(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE `+settled, settledArgs(before)...)
	if err != nil {
		return 0, fmt.Errorf("prune settled proposals: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune settled proposals: %w", err)
	}

	return n, nil
}

// Supersede moves one waiting lane proposal to Superseded.
func (s *Store) Supersede(ctx context.Context, id int64, actor, note string) error {
	p, err := s.Get(ctx, id)
	if err != nil {
		return err
	}

	if p.Target != Lane {
		return fmt.Errorf("%w: proposal %d is not a lane proposal", ErrOwner, id)
	}

	return s.decide(ctx, p, Superseded, actor, note, Waiting)
}

// Repropose supersedes the waiting lane proposal id with note and stores in its place a waiting one of the same file,
// holding data, or its deletion, against base. The worktree stays as it is.
func (s *Store) Repropose(ctx context.Context, id int64, note, base string, data []byte, del, exec bool) (*Proposal, error) {
	old, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if old.Target != Lane {
		return nil, fmt.Errorf("%w: proposal %d is not a lane proposal", ErrOwner, id)
	}

	if len(data) > MaxBytes {
		return nil, ErrBig
	}

	p := *old
	p.ID, p.State, p.Note, p.DecidedAt, p.CreatedAt = 0, Waiting, "", 0, s.now().Unix()
	p.SHA, p.Base, p.Exec = Sum(data), base, exec

	if del {
		p.SHA, p.Exec, data = "", false, nil
	}

	if data == nil {
		data = []byte{}
	}

	err = store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if derr := s.decideTx(ctx, tx, old, Superseded, "patrol", note, Waiting); derr != nil {
			return derr
		}

		return s.insert(ctx, tx, &p, data)
	})
	if err != nil {
		return nil, err
	}

	return &p, nil
}

// File is a waiting proposal's path, bytes, hashes and the name the user knows it by; Delete says it removes the file.
type File struct {
	ID                     int64
	Path, Shown, Base, SHA string
	Data                   []byte
	Exec, Delete           bool
}

// Files are the issue's waiting proposals for target, one per path.
func (s *Store) Files(ctx context.Context, issue int64, target Target) ([]File, error) {
	list, err := s.List(ctx, Filter{Issue: issue, States: []State{Waiting}})
	if err != nil {
		return nil, err
	}

	var out []File

	for _, p := range list {
		if p.Target != target {
			continue
		}

		data, cerr := s.Content(ctx, p)
		if cerr != nil {
			return nil, cerr
		}

		out = append(out, File{ID: p.ID, Path: p.Path, Shown: p.Display(), Base: p.Base, SHA: p.SHA, Data: data,
			Exec: p.Exec, Delete: p.Deletes()})
	}

	return out, nil
}

// restoreLane runs restore on a waiting lane proposal of issue.
func (s *Store) restoreLane(ctx context.Context, issue, id int64, restore func(*Proposal) error) (*Proposal, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if p.Issue != issue || p.Target != Lane {
		return nil, fmt.Errorf("%w: proposal %d is not a lane proposal of issue %d", ErrOwner, id, issue)
	}

	if p.State != Waiting {
		return nil, fmt.Errorf("%w: proposal %d is %s", ErrDecided, id, p.State)
	}

	return p, restore(p)
}

// insert supersedes the live proposals of p's file and setting, stores p and asks the user about it when it is Open. A
// recommendation of a blocked key is refused instead.
func (s *Store) insert(ctx context.Context, tx *sql.Tx, p *Proposal, content []byte) error {
	const same = `state IN ('open', 'waiting') AND task = ? AND item = ? AND target = ? AND root = ? AND path = ?
		AND setting = ?`

	rec := ""

	if p.Setting != "" {
		if err := s.SettingBlocked(ctx, tx, p.Setting); err != nil {
			return err
		}

		raw, err := json.Marshal(p.Recommendation)
		if err != nil {
			return fmt.Errorf("add proposal: %w", err)
		}

		rec = string(raw)
	}

	old, err := store.All(ctx, tx, scan, `SELECT `+s.columns()+` FROM proposal WHERE `+same,
		p.Task, p.Issue, p.Target, p.Root, p.Path, p.Setting)
	if err != nil {
		return fmt.Errorf("supersede: %w", err)
	}

	if _, err = store.Exec(ctx, tx, `UPDATE proposal SET state = 'superseded', decided_at = ? WHERE `+same,
		p.CreatedAt, p.Task, p.Issue, p.Target, p.Root, p.Path, p.Setting); err != nil {
		return fmt.Errorf("supersede: %w", err)
	}

	res, err := store.Exec(ctx, tx, `INSERT INTO proposal (task, item, author, target, repo, branch, root, path, why,
		content, sha, base, fork, exec, state, created_at, setting, recommendation, base_content)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Task, p.Issue, p.Author, p.Target, p.Repo, p.Branch, p.Root, p.Path, p.Why, content, p.SHA, p.Base,
		p.Fork, p.Exec, p.State, p.CreatedAt, p.Setting, rec, []byte(p.base))
	if err != nil {
		return fmt.Errorf("add proposal: %w", err)
	}

	if p.ID, err = res.LastInsertId(); err != nil {
		return fmt.Errorf("add proposal: %w", err)
	}

	if aerr := s.asks(ctx, tx, p, old); aerr != nil {
		return aerr
	}

	text := p.Display() + ": " + p.Why
	if p.IsSwitch() {
		text = p.Why // it starts with the key
	}

	return s.record(ctx, tx, p, KindAdded, p.Author, text)
}

// asks answers the deliveries of the proposals p superseded and, when p is Open, writes its own.
func (s *Store) asks(ctx context.Context, tx *sql.Tx, p *Proposal, old []*Proposal) error {
	for _, o := range old {
		err := s.closeAsk(ctx, tx, o, Superseded, p.Author, fmt.Sprintf("superseded by #%d", p.ID))
		if err != nil {
			return err
		}
	}

	if p.State != Open {
		return nil
	}

	return s.openAsk(ctx, tx, p)
}

func (s *Store) record(ctx context.Context, q store.Querier, p *Proposal, kind, who, text string) error {
	actor, session := journal.By(who)

	_, err := journal.Record(ctx, q, &journal.Event{
		At: s.now().Unix(), Kind: kind, Actor: actor, Session: session, Text: text, Task: p.Task, Item: p.Issue,
		Payload: journal.JSON(map[string]any{"proposal": p.ID, "target": p.Target, "path": p.Display()}),
	})

	return err
}

// supersedeStale supersedes the issue's lane proposal for p's file and returns it, else ErrSame.
func (s *Store) supersedeStale(ctx context.Context, p *Proposal) (*Proposal, error) {
	same := fmt.Errorf("%w: %s", ErrSame, p.Display())
	if p.Target != Lane || p.Issue == 0 {
		return nil, same
	}

	list, err := s.List(ctx, Filter{Issue: p.Issue})
	if err != nil {
		return nil, err
	}

	for _, old := range list {
		if old.Target != Lane || old.Root != p.Root || old.Path != p.Path || old.SHA == p.SHA {
			continue
		}

		err = s.decide(ctx, old, Superseded, p.Author, "worktree file stands", Open, Waiting)

		return old, err
	}

	return nil, same
}

// decide moves a proposal from one of states to the next state and journals it.
func (s *Store) decide(ctx context.Context, p *Proposal, to State, actor, note string, from ...State) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		return s.decideTx(ctx, tx, p, to, actor, note, from...)
	})
}

func (s *Store) decideTx(ctx context.Context, tx *sql.Tx, p *Proposal, to State, actor, note string, from ...State) error {
	return s.settle(ctx, tx, p, to, actor, note, "", from...)
}

// settle is decideTx that also stores the patch an apply wrote.
func (s *Store) settle(ctx context.Context, tx *sql.Tx, p *Proposal, to State, actor, note, patch string,
	from ...State,
) error {
	at := s.now().Unix()
	set := `state = ?, note = ?, decided_at = ?, applied_patch = ?`

	if to != Open && !s.cardless {
		// Only a card the user was asked about settles its issue's checks.
		set += `, card = (card AND state = 'open')`
	}

	q := `UPDATE proposal SET ` + set + ` WHERE id = ? AND state IN (?` + strings.Repeat(`, ?`, len(from)-1) + `)`

	head := []any{to, note, at, patch, p.ID}
	args := make([]any, 0, len(head)+len(from))
	args = append(args, head...)

	for _, st := range from {
		args = append(args, st)
	}

	res, err := store.Exec(ctx, tx, q, args...)
	if err != nil {
		return fmt.Errorf("proposal %d: %w", p.ID, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: proposal %d", ErrDecided, p.ID)
	}

	p.State, p.Note, p.DecidedAt = to, note, at

	kind := KindApplied

	switch to {
	case Rejected:
		kind = KindRejected
	case Superseded:
		kind = KindSuperseded
	case Open, Waiting, Applied, agreed:
	}

	if to == Open {
		return s.openAsk(ctx, tx, p)
	}

	if cerr := s.closeAsk(ctx, tx, p, to, actor, note); cerr != nil {
		return cerr
	}

	text := p.Display()
	if note != "" {
		text += ": " + note
	}

	return s.record(ctx, tx, p, kind, actor, text)
}

func ref(id int64) string { return fmt.Sprintf("proposal:%d", id) }

// openAsk writes the delivery that asks the user to decide an Open proposal.
func (s *Store) openAsk(ctx context.Context, tx *sql.Tx, p *Proposal) error {
	_, err := bus.Insert(ctx, tx, &bus.Row{At: s.now().Unix(), Channel: bus.ChannelNote, Recipient: "user",
		Sender: p.Author, Blocks: bus.TextBlocks(p.Why), Expects: bus.ExpectsAnswer, Transport: bus.TransportRead,
		Kind: bus.KindProposal, Item: p.Issue, Task: p.Task, Ref: ref(p.ID)})
	if err != nil {
		return fmt.Errorf("proposal %d: %w", p.ID, err)
	}

	return nil
}

// closeAsk answers p's open delivery, if any, with a reply from actor to the author naming the state p moved to.
func (s *Store) closeAsk(ctx context.Context, tx *sql.Tx, p *Proposal, to State, actor, note string) error {
	at := s.now().Unix()

	id, err := bus.AnswerRef(ctx, tx, ref(p.ID), at)
	if err != nil || id == 0 {
		return err
	}

	_, err = bus.Reply(ctx, tx, &bus.ReplyRow{At: at, Channel: bus.ChannelNote, From: actor, To: p.Author,
		Body: note, Key: string(to), Task: p.Task, Ref: ref(p.ID), Transport: bus.TransportRead, Item: p.Issue, ReplyTo: id})
	if err != nil {
		return fmt.Errorf("proposal %d: %w", p.ID, err)
	}

	return nil
}
