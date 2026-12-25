package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/forge"
	"patrol/internal/logs"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

// KindSession is the journal kind of a task's planner and chat session events.
const KindSession = "task.session"

const gitLog = "log"

const flagRemotes = "--remotes"

const (
	gitAdd      = "add"
	gitCommit   = "commit"
	gitRebase   = "rebase"
	flagOneline = "--oneline"
)

const (
	severityError       = "error"
	severityWarn        = "warn"
	dirVendor           = "vendor"
	fileEnv             = ".env"
	fileNpmrc           = ".npmrc"
	flagQuiet           = "-q"
	argsEnd             = "--"
	flagMessage         = "-m"
	flagAll             = "-A"
	envGitEditor        = "GIT_EDITOR=true"
	envLiteralPathspecs = "GIT_LITERAL_PATHSPECS=1"
	parentDir           = ".."
	dotGit              = ".git"
	refHead             = "HEAD"
	flagNot             = "--not"
	remoteOrigin        = "origin"
	refOrigin           = "refs/remotes/origin/"
	kindFollow          = "follow"
	modeNew             = "new"
	modeReview          = "review"
	actorUser           = "user"
)

const (
	searchLimit  = 200
	shaShort     = 10
	cardLinesMax = 100
	dirMode      = 0o755
	fileMode     = 0o644
)

type (
	Tasks struct {
		paths    *paths.Paths
		db       *sql.DB
		sessions *session.Sessions
		gitlab   forge.Forge
		cards    *card.Cards
		// taskTracker is set by SetTaskTracker; nil answers every Jira call with tasktracker.ErrConfig.
		taskTracker tasktracker.Tracker
		worktree    *WorktreeConfig
		// emptyKeep and refreshTimeout are set by SetTimes; 0 is EmptyKeep and refreshTimeout.
		emptyKeep, refreshTimeout time.Duration
		checks                    *checks.Config
		now                       func() time.Time
		after                     func(time.Duration) <-chan time.Time // nil means time.After
		stderr                    io.Writer                            // nil means os.Stderr
		wallNow                   func() time.Time                     // nil means the system's wall clock

		repositories repocfg.Config

		mu          sync.Mutex
		uncommitted map[string]bool
	}

	Task struct {
		Key        string   `json:"key"`
		Summary    string   `json:"summary"`
		Status     *string  `json:"status"`
		Type       *string  `json:"type"`
		Epic       bool     `json:"epic"`
		Card       bool     `json:"card"`
		Planner    bool     `json:"planner"`
		PlannerRan bool     `json:"planner_ran,omitempty"` // a planner row exists, live or ended
		Steps      []string `json:"steps"`                 // the live step sessions of its parts
		// Worktrees are the card's open rows whose worktree is on disk.
		Worktrees []Worktree  `json:"worktrees"`
		Stage     *string     `json:"stage"`
		StageAt   *int64      `json:"stage_at"`
		Hold      string      `json:"hold,omitempty"`    // why the foreman holds its parts
		Asks      bool        `json:"asks,omitempty"`    // the planner asks the user a question
		Stopped   bool        `json:"stopped,omitempty"` // the user stopped it: no new work until they start it or set it to auto
		Run       tracker.Run `json:"run,omitempty"`     // the user's start or stop of the task, its planner and parts
		Chat      string      `json:"chat,omitempty"`    // the running research chat's session, which holds the task
		Led       bool        `json:"led,omitempty"`     // an epic card exists
		Cached    bool        `json:"-"`                 // the Jira cache holds the issue
		Foreign   bool        `json:"-"`                 // the user is neither assignee nor reporter of the Jira issue
		// EpicKey and EpicTitle are the task's epic, from Jira or else the card.
		EpicKey   string `json:"epic_key,omitempty"`
		EpicTitle string `json:"epic_title,omitempty"`
		// Priority is Jira's priority name and PriorityID its id; Created and Updated are unix seconds. Zero: unknown.
		Priority   string `json:"priority,omitempty"`
		PriorityID int    `json:"priority_id,omitempty"`
		Created    int64  `json:"created,omitempty"`
		Updated    int64  `json:"updated,omitempty"`
		// Children are a led epic's cached children in rank order.
		Children []EpicChild `json:"children,omitempty"`
		// Sessions are the task's planner, research chat and workers, live or not.
		Sessions []session.Session `json:"-"`
	}

	Worktree struct {
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
		Path   string `json:"path"`
	}

	issue struct {
		status, summary string
		typ             sql.NullString
		epic            bool
		epicKey         string
		epicTitle       string
		priority        string
		priorityID      int
		created         int64
		updated         int64
		foreign         bool
	}
)

// EpicFinished says a led epic of the user's, open in Jira and with no design pending, has children and all are done.
func (task *Task) EpicFinished(st *tasktracker.Statuses) bool {
	done := task.Status != nil && st.IsDone(*task.Status)
	if !task.Led || task.Foreign || len(task.Children) == 0 || done || task.Stage != nil && *task.Stage == StageDesign {
		return false
	}

	return !slices.ContainsFunc(task.Children, func(c EpicChild) bool { return !st.IsDone(c.Status) })
}

// SetLog sends the warning lines to l.
func (t *Tasks) SetLog(l *logs.Logger) { t.stderr = l }

func New(p *paths.Paths, db *sql.DB, s *session.Sessions, gl forge.Forge, c *card.Cards) *Tasks {
	return &Tasks{paths: p, db: db, sessions: s, gitlab: gl, cards: c, now: time.Now}
}

// SetTaskTracker sets the tracker the Jira reads and moves go through.
func (t *Tasks) SetTaskTracker(tt tasktracker.Tracker) { t.taskTracker = tt }

// RefreshJira caches my open issues, the status of every card's issue, and each issue's type once.
func (t *Tasks) RefreshJira(ctx context.Context) error {
	open, err := tasktracker.Search(ctx, t.taskTracker, t.cards.Tracker().OpenQuery, searchLimit)
	if err != nil {
		return err
	}

	cards, err := t.cards.Load(ctx)
	if err != nil {
		return err
	}

	closed, others, err := closedIssues(ctx, t.taskTracker, open, cards)
	if err != nil {
		return err
	}

	known, err := t.issues(ctx)
	if err != nil {
		return err
	}

	mine := []issueBatch{{open, true}, {closed, false}, {others, true}}

	// Fetched before the transaction, which would hold the database through every Jira get.
	types, err := issueTypes(ctx, t.taskTracker, mine, cards, known)
	if err != nil {
		return err
	}

	led, err := t.ledEpics()
	if err != nil {
		return err
	}

	epics, errs := t.readEpics(ctx, led)
	batches := slices.Concat(mine, []issueBatch{epicHeads(led, epics, mine, types, known)})

	if serr := t.storeIssues(ctx, batches, types, led, epics); serr != nil {
		return serr
	}

	t.mu.Lock()
	retry := slices.Collect(maps.Keys(t.uncommitted))
	t.mu.Unlock()

	followErrs, err := t.followStatus(ctx, batches, cards)
	if err != nil {
		return err
	}

	errs = append(errs, followErrs...)
	errs = append(errs, t.syncEpicCards(ctx, led, epics)...)

	for _, key := range retry {
		if err := t.CommitCard(ctx, key, "Update "+key+" card"); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

type issueBatch struct {
	issues []tasktracker.Task
	open   bool
}

// closedIssues fetches the issues of the cards that are not among my open ones: mine in closed, the rest in others.
func closedIssues(ctx context.Context, tt tasktracker.Tracker, open []tasktracker.Task, cards []card.Card,
) (closed, others []tasktracker.Task, err error) {
	found := map[string]bool{}
	for idx := range open {
		found[open[idx].Key] = true
	}

	var missing []string

	for i := range cards {
		c := &cards[i]

		if !found[c.Key] && !card.IsNoTask(c.Key) {
			missing = append(missing, c.Key)
		}
	}

	if len(missing) == 0 {
		return nil, nil, nil
	}

	closed, err = tasktracker.Search(ctx, tt, "key in ("+strings.Join(missing, ",")+")", len(missing))
	if err != nil {
		return nil, nil, err
	}

	for idx := range closed {
		found[closed[idx].Key] = true
	}

	missing = slices.DeleteFunc(missing, func(k string) bool { return found[k] })
	if len(missing) == 0 {
		return closed, nil, nil
	}

	others, err = tasktracker.Lookup(ctx, tt, missing)

	return closed, others, err
}

// issueTypes is each issue's type: the cached one, else Jira's for a cardless issue.
func issueTypes(ctx context.Context, tt tasktracker.Tracker, batches []issueBatch, cards []card.Card,
	known map[string]issue,
) (map[string]issue, error) {
	types := map[string]issue{}

	for _, b := range batches {
		for idx := range b.issues {
			i := &b.issues[idx]
			k := known[i.Key]
			// Only a cardless issue needs its type, to tell an epic from the sidebar's task list.
			if !k.typ.Valid && !slices.ContainsFunc(cards, func(c card.Card) bool { return c.Key == i.Key }) {
				name, epic, terr := tasktracker.Type(ctx, tt, i.Key)
				if terr != nil {
					return nil, terr
				}

				k.typ, k.epic = sql.NullString{String: name, Valid: name != ""}, epic
			}

			types[i.Key] = k
		}
	}

	return types, nil
}

// List joins the cached issues with the cards and the sessions; it touches no network.
func (t *Tasks) List(ctx context.Context) ([]Task, error) {
	issues, err := t.issues(ctx)
	if err != nil {
		return nil, err
	}

	cards, err := t.cards.Load(ctx)
	if err != nil {
		return nil, err
	}

	stages, err := t.stages(ctx)
	if err != nil {
		return nil, err
	}

	held, err := readKeyed(ctx, t.db, `SELECT substr(name, length('`+AutostartHoldMark+`') + 1), value FROM mark
		WHERE name LIKE '`+AutostartHoldMark+`%'`, [3]string{"select holds", "scan hold", "read holds"},
		func(reason *string) []any { return []any{reason} })
	if err != nil {
		return nil, err
	}

	sessions, err := t.sessions.List(ctx, `task_key != '' AND kind IN (?, ?, ?)`, session.KindPlanner, session.KindStep, session.KindChat)
	if err != nil {
		return nil, err
	}

	byTask := map[string][]session.Session{}
	for i := range sessions {
		byTask[sessions[i].Task] = append(byTask[sessions[i].Task], sessions[i])
	}

	children, err := t.epicChildren(ctx)
	if err != nil {
		return nil, err
	}

	keys, byKey := taskKeys(issues, cards)
	out := make([]Task, 0, len(keys))

	for _, k := range keys {
		i, hasIssue := issues[k]
		c, hasCard := byKey[k]

		task := t.taskOf(k, &i, hasIssue, &c, hasCard)
		if task.Epic && t.IsLedEpic(k) {
			task.Led, task.Children = true, children[k]
		}

		if s, ok := stages[k]; ok {
			task.Stage, task.StageAt, task.Hold, task.Asks = &s.stage, &s.at, s.hold, s.asks > 0
			task.Run, task.Stopped = s.run, s.run == tracker.RunStop
		} else {
			task.Hold = held[k]
		}

		addSessions(&task, byTask[k])

		out = append(out, task)
	}

	return out, nil
}

// epicHeads is the batch of the led epics the other batches lack, each typed as an epic; an epic whose read failed
// keeps its cached head.
func epicHeads(led []string, epics map[string]*tasktracker.Epic, batches []issueBatch, types, known map[string]issue) issueBatch {
	have := map[string]bool{}

	for _, b := range batches {
		for idx := range b.issues {
			have[b.issues[idx].Key] = true
		}
	}

	heads := issueBatch{open: true}

	for _, k := range led {
		if have[k] {
			continue
		}

		if e, ok := epics[k]; ok {
			heads.issues = append(heads.issues, e.Task)
			types[k] = issue{typ: sql.NullString{String: e.Type, Valid: e.Type != ""}, epic: true}
		} else if i, ok := known[k]; ok {
			heads.issues = append(heads.issues, tasktracker.Task{Key: k, Status: i.status, Summary: i.summary,
				EpicKey: i.epicKey, EpicSummary: i.epicTitle, Priority: i.priority, PriorityID: i.priorityID,
				Created: i.created, Updated: i.updated, Foreign: i.foreign})
			types[k] = i
		}
	}

	return heads
}

// syncEpicCards rewrites and commits the card of each epic read; every failure is collected.
func (t *Tasks) syncEpicCards(ctx context.Context, led []string, epics map[string]*tasktracker.Epic) []error {
	var errs []error

	for _, k := range led {
		e, ok := epics[k]
		if !ok {
			continue
		}

		changed, _, err := t.writeEpic(k, e.Children)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		if changed {
			if err := t.commitCard(ctx, "tasks/epics/"+k, "Sync "+k+" epic card"); err != nil {
				errs = append(errs, err)
			}
		}
	}

	return errs
}

// storeIssues replaces the issue cache, rank keeping the search order, and the children of the led epics.
func (t *Tasks) storeIssues(ctx context.Context, batches []issueBatch, types map[string]issue, led []string,
	epics map[string]*tasktracker.Epic,
) error {
	st := t.cards.Tracker().Statuses

	return store.Tx(ctx, t.db, func(ctx context.Context, tx *sql.Tx) error {
		if err := storeEpics(ctx, tx, led, epics, &st); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM jira_issue`); err != nil {
			return fmt.Errorf("delete issues: %w", err)
		}

		rank := 0

		for _, b := range batches {
			for idx := range b.issues {
				i := &b.issues[idx]
				rank++

				_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO jira_issue
					(key, status, summary, type, is_epic, open, rank, epic_key, epic_title, priority, priority_id, created, updated, foreign_owner)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, i.Key, i.Status, i.Summary, types[i.Key].typ, types[i.Key].epic,
					b.open && !st.IsDone(i.Status), rank, i.EpicKey, i.EpicSummary, i.Priority, i.PriorityID, i.Created, i.Updated, i.Foreign)
				if err != nil {
					return fmt.Errorf("insert issue: %w", err)
				}
			}
		}

		return nil
	})
}

// followStatus sets each card's Status to its issue's; a failed set stops it, a failed commit is collected.
func (t *Tasks) followStatus(ctx context.Context, batches []issueBatch, cards []card.Card) ([]error, error) {
	var errs []error

	for _, b := range batches {
		for n := range b.issues {
			i := &b.issues[n]

			for idx := range cards {
				c := &cards[idx]

				if c.Key != i.Key || c.Status == i.Status {
					continue
				}

				if err := t.cards.Set(ctx, c.Key, "status", i.Status); err != nil {
					return nil, err
				}

				if err := t.CommitCard(ctx, c.Key, "Follow Jira status of "+c.Key); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}

	return errs, nil
}

// taskKeys are the keys of the issues and cards, sorted once each, and the cards by key.
func taskKeys(issues map[string]issue, cards []card.Card) (keys []string, byKey map[string]card.Card) {
	byKey = map[string]card.Card{}

	keys = make([]string, 0, len(issues)+len(cards))
	for k := range issues {
		keys = append(keys, k)
	}

	for i := range cards {
		c := &cards[i]

		byKey[c.Key] = *c
		keys = append(keys, c.Key)
	}

	slices.Sort(keys)

	return slices.Compact(keys), byKey
}

// taskOf is the task of key from its cached issue and its card, either of which may be missing.
func (t *Tasks) taskOf(k string, i *issue, hasIssue bool, c *card.Card, hasCard bool) Task {
	task := Task{Key: k, Card: hasCard, Cached: hasIssue, Steps: []string{}, Worktrees: []Worktree{}}

	for _, w := range c.Worktrees {
		if p := t.Worktree(w.Repo, w.Branch); dirExists(p) {
			task.Worktrees = append(task.Worktrees, Worktree{Repo: w.Repo, Branch: w.Branch, Path: p})
		}
	}

	switch {
	case hasIssue:
		task.Summary, task.Status = i.summary, &i.status
	case hasCard:
		task.Summary = c.Title
		if c.Status != "" {
			task.Status = &c.Status
		}
	}

	if i.typ.Valid {
		task.Type = &i.typ.String
		task.Epic = i.epic
	}

	task.Priority, task.PriorityID, task.Created, task.Updated = i.priority, i.priorityID, i.created, i.updated
	task.Foreign = i.foreign

	task.EpicKey, task.EpicTitle = i.epicKey, i.epicTitle
	if task.EpicKey == "" {
		task.EpicKey, task.EpicTitle = c.Epic, c.EpicTitle
	}

	return task
}

// addSessions adds the task's own planner and worker sessions, and which of them are alive.
func addSessions(task *Task, sessions []session.Session) {
	for i := range sessions {
		s := &sessions[i]

		task.Sessions = append(task.Sessions, *s)
		task.mark(s)
	}
}

// mark notes what one of the task's sessions says of it: a planner that ran or lives, a live step, the open research chat.
func (task *Task) mark(s *session.Session) {
	switch {
	case s.Kind == session.KindChat && s.State == session.StateRunning && s.Name == session.TaskChatName(task.Key):
		task.Chat = s.Name
	case s.Kind == session.KindPlanner:
		task.PlannerRan, task.Planner = true, task.Planner || s.Alive()
	case s.Kind == session.KindStep && s.Alive():
		task.Steps = append(task.Steps, s.Name)
	}
}

func (t *Tasks) issues(ctx context.Context) (map[string]issue, error) {
	return readKeyed(ctx, t.db, `SELECT key, status, summary, type, is_epic, epic_key, epic_title, priority, priority_id, created, updated,
		foreign_owner FROM jira_issue`,
		[3]string{"select issues", "scan issue", "read issues"},
		func(i *issue) []any {
			return []any{
				&i.status, &i.summary, &i.typ, &i.epic, &i.epicKey, &i.epicTitle, &i.priority, &i.priorityID, &i.created, &i.updated,
				&i.foreign,
			}
		})
}

// readKeyed reads a query whose first column is a key into a map; cols points at the rest of a row's columns, and
// msgs prefix the query, scan and read errors.
func readKeyed[V any](ctx context.Context, db *sql.DB, query string, msgs [3]string, cols func(v *V) []any) (map[string]V, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", msgs[0], err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]V{}

	for rows.Next() {
		var (
			key string
			v   V
		)

		err = rows.Scan(append([]any{&key}, cols(&v)...)...)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", msgs[1], err)
		}

		out[key] = v
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("%s: %w", msgs[2], rerr)
	}

	return out, nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)

	return err == nil && fi.IsDir()
}
