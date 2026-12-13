package card

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/taskitem"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

const (
	colTitle    = "title"
	colShipAuto = "ship_auto"
)

const (
	colStatus = "status"
	colMerged = "merged"
)

const colLinks = "links"

const (
	// NoTaskPrefix starts the key of a card without a Jira issue.
	NoTaskPrefix = tracker.NoTaskPrefix
	// JiraKey matches a Jira issue key, without a group.
	JiraKey = tracker.JiraKey
	// TaskKey matches a task key in one group.
	TaskKey = tracker.TaskKey
)

// IsNoTask: the key is a card without a Jira issue.
func IsNoTask(key string) bool { return strings.HasPrefix(key, NoTaskPrefix) }

const colEpic = "epic"

type (
	Card struct {
		Key       string
		Title     string
		Status    string
		Epic      string
		EpicTitle string
		Links     string
		ShipAuto  bool
		// JiraScope is ScopeHash of the card when its Jira description was last written; empty until then.
		JiraScope string
		// Merged is the card's own text of the Merged line; merged rows follow it.
		Merged  string
		Changed time.Time
		// Rows are the open rows with an MR; Worktrees every open row; Done the merged or closed ones.
		Rows      []Row
		Worktrees []Row
		Done      []Row
		Items     []taskitem.Item
		// Rollouts are the open rollout items; Rollout counts those no recorded deploy tracks yet.
		Rollout  int
		Rollouts []RolloutItem
	}

	// Row is a card's view of one part item.
	Row struct {
		URL      string
		Repo     string
		Branch   string
		State    string
		MergeSHA string
	}

	// RolloutItem is an open rollout item of the table; Part is a `KEY-<part>` branch and Text its signals.
	RolloutItem struct {
		ID                       int64
		Env, Service, Part, Text string
	}

	Config struct {
		Tracker tasktracker.Settings
	}

	Cards struct {
		cfg   *Config
		paths *paths.Paths
		db    *sql.DB
		parts *tracker.Store
		items *taskitem.Store
		// mu orders imports and renders, which patrol's jobs run concurrently.
		mu sync.Mutex
		// beforeVerify runs in render between reading the prose and checking it again; tests set it.
		beforeVerify func()
	}
)

const (
	// End closes the header patrol renders; everything after it is the planner's.
	End = "<!-- /patrol -->"
	// Note tells an editor where the header comes from.
	Note = "<!-- patrol renders everything up to /patrol from patrol.db: " +
		"change it with `patrol task set`, `patrol task item` and `patrol worktree` -->"

	actorPatrol = "patrol"

	renderTries = 3

	Open   = "open"
	Merged = "merged"
	Closed = "closed"
)

var (
	ErrNoCard = errors.New("no card")

	cardKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

func New(cfg *Config, p *paths.Paths, db *sql.DB) *Cards {
	cfg.Tracker.Statuses.Defaults()

	return &Cards{cfg: cfg, paths: p, db: db, parts: tracker.New(db), items: taskitem.New(db)}
}

// BrowseURL is the issue link prefix, empty while the tracker has no site.
func (s *Cards) BrowseURL() string {
	if s.cfg.Tracker.Site == "" {
		return ""
	}

	return strings.TrimRight(s.cfg.Tracker.Site, "/") + "/browse/"
}

func (s *Cards) JiraSite() string {
	return s.cfg.Tracker.Site
}

// Tracker is the task tracker's settings.
func (s *Cards) Tracker() tasktracker.Settings {
	return s.cfg.Tracker
}

func (s *Cards) File(key string) string {
	return filepath.Join(s.paths.Cards(), key, "task.md")
}

// Load is every card, repairing a task.md that lost its header first.
func (s *Cards) Load(ctx context.Context) ([]Card, error) {
	err := s.Repair(ctx)
	if err != nil {
		return nil, err
	}

	return s.query(ctx, `card = 1`)
}

// Read is one card; ErrNoCard when the task has none.
func (s *Cards) Read(ctx context.Context, key string) (Card, error) {
	cards, err := s.query(ctx, `card = 1 AND key = ?`, key)
	if err != nil {
		return Card{}, err
	}

	if len(cards) == 0 {
		return Card{}, fmt.Errorf("%w for %s", ErrNoCard, key)
	}

	return cards[0], nil
}

// Prose is the card's text after its header.
func (s *Cards) Prose(key string) (string, error) {
	data, err := os.ReadFile(s.File(key))
	if err != nil {
		return "", fmt.Errorf("read card: %w", err)
	}

	_, prose, ok := strings.Cut(string(data), End+"\n")
	if !ok {
		return "", fmt.Errorf("%w header in %s", ErrNoCard, s.File(key))
	}

	return prose, nil
}

// Render rewrites the card's header from the database and keeps its prose.
func (s *Cards) Render(ctx context.Context, key string) error {
	c, err := s.Read(ctx, key)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	unlock, err := s.lock(key)
	if err != nil {
		return err
	}
	defer unlock()

	return s.render(&c)
}

// Edit rewrites the card's text with fn under the render lock and reports whether the text changed.
func (s *Cards) Edit(key string, fn func(text string) string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	unlock, err := s.lock(key)
	if err != nil {
		return false, err
	}
	defer unlock()

	data, err := os.ReadFile(s.File(key))
	if err != nil {
		return false, fmt.Errorf("read card: %w", err)
	}

	out := fn(string(data))
	if out == string(data) {
		return false, nil
	}

	return true, s.write(key, out)
}

// mrLink is `[!N](url)` for a GitLab MR, `[MR N](url)` for a Bitbucket one, else the url as is.
func mrLink(url string) string {
	switch {
	case url == "":
		return ""
	case strings.Contains(url, "/-/merge_requests/"):
		return "[!" + url[strings.LastIndex(url, "/")+1:] + "](" + url + ")"
	case strings.Contains(url, "/pull-requests/"):
		id, _, _ := strings.Cut(url[strings.Index(url, "/pull-requests/")+len("/pull-requests/"):], "/")
		if id != "" && strings.Trim(id, "0123456789") == "" {
			return "[MR " + id + "](" + url + ")"
		}
	}

	return "[link](" + url + ")"
}

func or(s, def string) string {
	if s == "" {
		return def
	}

	return s
}

// Create writes a card; a task.md on disk keeps its text and prose is ignored, a card row refuses.
func (s *Cards) Create(ctx context.Context, c *Card, prose string) error {
	_, err := s.Read(ctx, c.Key)
	if err == nil {
		return fmt.Errorf("%s exists", s.File(c.Key))
	}

	if !errors.Is(err, ErrNoCard) {
		return err
	}

	_, err = s.db.ExecContext(ctx, `INSERT INTO task (key, card, title, status, epic, epic_title, links, ship_auto, merged)
		VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET card = 1, title = excluded.title, status = excluded.status, epic = excluded.epic,
		  epic_title = excluded.epic_title, links = excluded.links, ship_auto = excluded.ship_auto, merged = excluded.merged`,
		c.Key, c.Title, c.Status, c.Epic, c.EpicTitle, c.Links, c.ShipAuto, c.Merged)
	if err != nil {
		return fmt.Errorf("create card %s: %w", c.Key, err)
	}

	for _, r := range append(slices.Clone(c.Worktrees), c.Done...) {
		if err = s.putRow(ctx, c.Key, &r); err != nil {
			return fmt.Errorf("put row %s %s: %w", r.Repo, r.Branch, err)
		}
	}

	stored, err := s.Read(ctx, c.Key)
	if err != nil {
		return err
	}

	if _, err = os.Stat(s.File(c.Key)); err == nil {
		s.mu.Lock()
		defer s.mu.Unlock()

		unlock, lerr := s.lock(c.Key)
		if lerr != nil {
			return lerr
		}
		defer unlock()

		return s.render(&stored)
	}

	return s.write(c.Key, s.header(&stored)+"\n"+strings.TrimLeft(prose, "\n"))
}

// TitleOf is the title in a card header's first line, `# KEY — title` or `# [KEY](url) — title`; empty when none.
func TitleOf(text string) string {
	first, _, _ := strings.Cut(text, "\n")

	_, title, ok := strings.Cut(first, " — ")
	if !ok || !strings.HasPrefix(first, "# ") {
		return ""
	}

	return strings.TrimSpace(title)
}

// OldTitle is the title in the key's task.md; empty when it is unreadable or has none.
func (s *Cards) OldTitle(key string) string {
	data, err := os.ReadFile(s.File(key))
	if err != nil {
		return ""
	}

	return TitleOf(string(data))
}

// Fields are the card columns `patrol task set` changes.
func Fields() map[string]string {
	return map[string]string{"title": colTitle, "status": colStatus, "epic": colEpic,
		"epic-title": "epic_title", "links": colLinks, "ship": colShipAuto, "merged": colMerged}
}

// Set changes one header field and renders the card.
func (s *Cards) Set(ctx context.Context, key, field, value string) error {
	col, ok := Fields()[field]
	if !ok {
		return fmt.Errorf("%w field %q", ErrNoCard, field)
	}

	var v any = value
	if col == colShipAuto {
		v = value == "auto"
	}

	//nolint:gosec // col is a Fields() column const
	res, err := s.db.ExecContext(ctx, `UPDATE task SET `+col+` = ? WHERE key = ? AND card = 1`, v, key)
	if err != nil {
		return fmt.Errorf("set %s: %w", field, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w for %s", ErrNoCard, key)
	}

	return s.Render(ctx, key)
}

// ScopeHash identifies the prose's `## Scope` section; empty without one.
func ScopeHash(prose string) string {
	_, scope, ok := strings.Cut("\n"+prose, "\n## Scope\n")
	if !ok {
		return ""
	}

	if i := strings.Index(scope, "\n## "); i >= 0 {
		scope = scope[:i]
	}

	sum := sha256.Sum256([]byte(strings.TrimSpace(scope)))

	return hex.EncodeToString(sum[:6])
}

// JiraSynced records that the Jira description now follows the card's Scope.
func (s *Cards) JiraSynced(ctx context.Context, key string) error {
	prose, err := s.Prose(key)
	if err != nil {
		return err
	}

	h := ScopeHash(prose)
	if h == "" {
		return fmt.Errorf("%w: no ## Scope in %s", ErrNoCard, s.File(key))
	}

	res, err := s.db.ExecContext(ctx, `UPDATE task SET jira_scope = ? WHERE key = ? AND card = 1`, h, key)
	if err != nil {
		return fmt.Errorf("jira-synced: %w", err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w for %s", ErrNoCard, key)
	}

	return nil
}

// JiraDrift tells whether Scope changed since the Jira description was written; a NOTASK card never drifts.
func (s *Cards) JiraDrift(c *Card) bool {
	if IsNoTask(c.Key) {
		return false
	}

	prose, err := s.Prose(c.Key)
	if err != nil {
		return false
	}

	return ScopeHash(prose) != c.JiraScope
}

// SetRow files the task's part on the row's repo and branch when it has none, sets its MR and state (an empty field
// keeps the stored one) and renders the card.
func (s *Cards) SetRow(ctx context.Context, key string, r *Row) error {
	if err := s.putRow(ctx, key, r); err != nil {
		return fmt.Errorf("put row %s %s: %w", r.Repo, r.Branch, err)
	}

	return s.Render(ctx, key)
}

// DeleteRow drops the row's part, and renders the card.
func (s *Cards) DeleteRow(ctx context.Context, key, repo, branch string) error {
	err := s.parts.DropParts(ctx, key, repo, branch)
	if err != nil {
		return fmt.Errorf("delete row: %w", err)
	}

	return s.Render(ctx, key)
}

// Forget drops the card's parts and marks the task cardless.
func (s *Cards) Forget(ctx context.Context, key string) error {
	err := s.parts.DropParts(ctx, key, "", "")
	if err == nil {
		_, err = s.db.ExecContext(ctx, `UPDATE task SET card = 0 WHERE key = ?`, key)
	}

	if err != nil {
		return fmt.Errorf("forget card %s: %w", key, err)
	}

	return nil
}

func (s *Cards) putRow(ctx context.Context, key string, r *Row) error {
	p, err := s.parts.EnsurePart(ctx, key, r.Repo, r.Branch)
	if err != nil {
		return err
	}

	if r.URL != "" && r.URL != p.MR {
		if merr := s.parts.SetMR(ctx, p.ID, actorPatrol, r.URL); merr != nil {
			return merr
		}
	}

	switch r.State {
	case Merged:
		return s.parts.SetMerged(ctx, p.ID, actorPatrol, r.MergeSHA)
	case Closed:
		if p.State != tracker.StateWontfix {
			return s.parts.SetState(ctx, p.ID, actorPatrol, tracker.StateWontfix, tracker.Waiting{})
		}
	default:
		if !p.Open() {
			return s.parts.SetState(ctx, p.ID, actorPatrol, tracker.StateNew, tracker.Waiting{})
		}
	}

	return nil
}

func (s *Cards) query(ctx context.Context, where string, args ...any) ([]Card, error) {
	cards, err := s.selectCards(ctx, where, args...)
	if err != nil {
		return nil, err
	}

	for i := range cards {
		err = s.fill(ctx, &cards[i])
		if err != nil {
			return nil, err
		}
	}

	return cards, nil
}

// selectCards closes its rows before the caller fills the cards, as the connection takes one query at a time.
func (s *Cards) selectCards(ctx context.Context, where string, args ...any) ([]Card, error) {
	//nolint:gosec // only consts and placeholders are joined
	rows, err := s.db.QueryContext(ctx, `SELECT key, title, status, epic, epic_title, links, ship_auto, merged, jira_scope `+
		`FROM task WHERE `+where+` ORDER BY key`, args...)
	if err != nil {
		return nil, fmt.Errorf("select cards: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var cards []Card

	for rows.Next() {
		var c Card

		err = rows.Scan(&c.Key, &c.Title, &c.Status, &c.Epic, &c.EpicTitle, &c.Links, &c.ShipAuto, &c.Merged, &c.JiraScope)
		if err != nil {
			return nil, fmt.Errorf("scan card: %w", err)
		}

		cards = append(cards, c)
	}

	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("cards: %w", err)
	}

	return cards, nil
}

func (s *Cards) fill(ctx context.Context, c *Card) error {
	if err := s.fillRows(ctx, c); err != nil {
		return err
	}

	if info, err := os.Stat(s.File(c.Key)); err == nil {
		c.Changed = info.ModTime()
	}

	return s.fillItems(ctx, c)
}

func (s *Cards) fillItems(ctx context.Context, c *Card) error {
	items, err := s.items.List(ctx, c.Key)
	if err != nil {
		return err
	}

	c.Items = items

	deploys := rollouts.NewRepository(s.db)

	for i := range items {
		it := &items[i]

		if it.State != taskitem.StateOpen || it.Kind != taskitem.KindRollout {
			continue
		}

		c.Rollouts = append(c.Rollouts, RolloutItem{ID: it.ID, Env: it.Env, Service: it.Service, Part: it.Part, Text: it.Text})

		if !hasMerged(c, it.Service) {
			continue
		}

		tracked, terr := deploys.Tracked(ctx, c.Key, it.Env, it.Service)
		if terr != nil {
			return terr
		}

		if !tracked {
			c.Rollout++
		}
	}

	return nil
}

// hasMerged: a merged row of the service's repo.
func hasMerged(c *Card, service string) bool {
	return slices.ContainsFunc(c.Done, func(r Row) bool {
		return r.State == Merged && path.Base(r.Repo) == service
	})
}

func (s *Cards) fillRows(ctx context.Context, c *Card) error {
	parts, err := s.parts.Parts(ctx, c.Key)
	if err != nil {
		return fmt.Errorf("rows of %s: %w", c.Key, err)
	}

	for k := range parts {
		r := RowOf(&parts[k])

		switch {
		case r.State != Open:
			c.Done = append(c.Done, r)
		case r.URL != "":
			c.Rows = append(c.Rows, r)
			c.Worktrees = append(c.Worktrees, r)
		default:
			c.Worktrees = append(c.Worktrees, r)
		}
	}

	return nil
}

// RowOf is the part's row: done, or open with its merge commit, reads merged; wontfix closed.
func RowOf(p *tracker.Item) Row {
	state := Open

	switch {
	case p.State == tracker.StateDone || p.Open() && p.SHA != "":
		state = Merged
	case p.State == tracker.StateWontfix:
		state = Closed
	}

	return Row{URL: p.MR, Repo: p.Repo, Branch: p.Branch, State: state, MergeSHA: p.SHA}
}

// render keeps the prose; a card file that lost its header marker gets the header above all of its text.
// A render whose prose changed under it builds the text again, renderTries times at most.
func (s *Cards) render(c *Card) error {
	for range renderTries {
		prose, err := s.proseOnDisk(c.Key)
		if err != nil {
			return err
		}

		if s.beforeVerify != nil {
			s.beforeVerify()
		}

		now, err := s.proseOnDisk(c.Key)
		if err != nil {
			return err
		}

		if proseHash(now) == proseHash(prose) {
			return s.write(c.Key, s.header(c)+prose)
		}
	}

	return fmt.Errorf("render card %s: prose keeps changing", c.Key)
}

// proseOnDisk is the text below the header; a file without the marker is all prose, a missing file has none.
func (s *Cards) proseOnDisk(key string) (string, error) {
	data, err := os.ReadFile(s.File(key))

	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("read card: %w", err)
	}

	_, prose, ok := strings.Cut(string(data), End+"\n")
	if !ok {
		prose = "\n" + string(data)
	}

	return prose, nil
}

func proseHash(text string) [32]byte {
	return sha256.Sum256([]byte(text))
}

// lock holds the card dir's flock, which orders renders across processes.
func (s *Cards) lock(key string) (func(), error) {
	if !cardKey.MatchString(key) {
		return nil, fmt.Errorf("%w key %q", ErrNoCard, key)
	}

	dir := filepath.Dir(s.File(key))

	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		return nil, fmt.Errorf("card dir: %w", err)
	}

	f, err := os.OpenFile(filepath.Join(dir, ".task.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open card lock: %w", err)
	}

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	if err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("lock card: %w", err)
	}

	return func() { _ = f.Close() }, nil
}

func (s *Cards) write(key, text string) error {
	if !cardKey.MatchString(key) {
		return fmt.Errorf("%w key %q", ErrNoCard, key)
	}

	dir := filepath.Dir(s.File(key))

	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		return fmt.Errorf("card dir: %w", err)
	}

	f, err := os.CreateTemp(dir, filepath.Base(s.File(key))+".*.tmp")
	if err != nil {
		return fmt.Errorf("write card: %w", err)
	}

	_, err = f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Rename(f.Name(), s.File(key))
	}

	if err != nil {
		_ = os.Remove(f.Name())

		return fmt.Errorf("write card: %w", err)
	}

	return nil
}

func (s *Cards) header(c *Card) string {
	var b strings.Builder

	if IsNoTask(c.Key) || s.BrowseURL() == "" {
		fmt.Fprintf(&b, "# %s — %s\n", c.Key, c.Title)
	} else {
		fmt.Fprintf(&b, "# [%s](%s%s) — %s\n", c.Key, s.BrowseURL(), c.Key, c.Title)
	}

	b.WriteString(Note + "\n\n| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Status | %s |\n", or(c.Status, "—"))

	if c.Epic != "" {
		fmt.Fprintf(&b, "| Epic | %s %s |\n", s.epicLink(c.Epic), c.EpicTitle)
	}

	if c.Links != "" {
		fmt.Fprintf(&b, "| Links | %s |\n", c.Links)
	}

	if c.ShipAuto {
		b.WriteString("| Ship | auto — push without the push gate |\n")
	}

	b.WriteString("\n| Repo | Branch | MR |\n|---|---|---|\n")

	for _, r := range c.Worktrees {
		fmt.Fprintf(&b, "| `%s` | `%s` | %s |\n", r.Repo, r.Branch, mrLink(r.URL))
	}

	if merged := mergedLinks(c); len(merged) > 0 {
		b.WriteString("\nMerged: " + strings.Join(merged, ", ") + "\n")
	}

	b.WriteString(nextSection(c.Items))
	b.WriteString(End + "\n")

	return b.String()
}

// nextSection is the `## Next` checklist of the items not dropped; empty without any.
func nextSection(items []taskitem.Item) string {
	var b strings.Builder

	for i := range items {
		it := &items[i]

		if it.State == taskitem.StateDropped {
			continue
		}

		if b.Len() == 0 {
			b.WriteString("\n## Next\n\n")
		}

		mark := " "
		if it.State == taskitem.StateDone {
			mark = "x"
		}

		fmt.Fprintf(&b, "- [%s] %s (#%d)\n", mark, ItemLine(it), it.ID)
	}

	return b.String()
}

// ItemLine is the item's text, a rollout item's behind `rollout: ENV SERVICE (PART)`.
func ItemLine(it *taskitem.Item) string {
	if it.Kind != taskitem.KindRollout {
		return it.Text
	}

	line := "rollout: " + it.Env + " " + it.Service
	if it.Part != "" {
		line += " (" + it.Part + ")"
	}

	if it.Text != "" {
		line += " — " + it.Text
	}

	return line
}

func (s *Cards) epicLink(key string) string {
	link := s.BrowseURL() + key
	if _, err := os.Stat(filepath.Join(s.paths.Work, "tasks", "epics", key, "epic.md")); err == nil {
		link = "../epics/" + key + "/epic.md"
	}

	if link == "" {
		return key
	}

	return "[" + key + "](" + link + ")"
}

func mergedLinks(c *Card) []string {
	var merged []string
	if c.Merged != "" {
		merged = append(merged, c.Merged)
	}

	for _, r := range c.Done {
		if r.URL != "" {
			merged = append(merged, mrLink(r.URL)+map[bool]string{true: " (closed)"}[r.State == Closed])
		}
	}

	return merged
}

// KeyOfBranch is the key of the card that is the longest prefix of branch, as `KEY` or `KEY-…`.
func KeyOfBranch(cards []Card, branch string) string {
	best := ""

	for i := range cards {
		c := &cards[i]

		if (branch == c.Key || strings.HasPrefix(branch, c.Key+"-")) && len(c.Key) > len(best) {
			best = c.Key
		}
	}

	return best
}
