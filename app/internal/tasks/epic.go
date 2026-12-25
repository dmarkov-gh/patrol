package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"patrol/internal/card"
	"patrol/internal/store"
	"patrol/internal/tasktracker"
)

// EpicChild is a cached child of a led epic; BlockedBy are its open blockers' keys.
type EpicChild struct {
	Key       string   `json:"key"`
	Summary   string   `json:"summary"`
	Status    string   `json:"status"`
	Assignee  string   `json:"assignee"`
	Mine      bool     `json:"mine"`
	BlockedBy []string `json:"blocked_by"`
}

// Progress counts the closed children; next is the first open one nothing blocks, nil without one.
func (t *Task) Progress(st *tasktracker.Statuses) (done int, next *EpicChild) {
	for i := range t.Children {
		switch c := &t.Children[i]; {
		case st.IsDone(c.Status):
			done++
		case next == nil && len(c.BlockedBy) == 0:
			next = c
		}
	}

	return done, next
}

var (
	ErrNoEpic = errors.New("no epic card")

	epicKey = regexp.MustCompile(`^` + card.JiraKey + `$`)
	// epicRow takes the key from a table row's first cell and the note from its last.
	epicRow = regexp.MustCompile(`^\| \[?(` + card.JiraKey + `)\]?(?:\([^)]*\))? .*\| ([^|]*)\|$`)
)

func (t *Tasks) epicFile(key string) string {
	return filepath.Join(t.paths.Work, "tasks", "epics", key, "epic.md")
}

// IsLedEpic says the key has an epic card, which makes patrol lead the epic.
func (t *Tasks) IsLedEpic(key string) bool {
	if !epicKey.MatchString(key) {
		return false
	}

	_, err := os.Stat(t.epicFile(key))

	return err == nil
}

// ledEpics are the keys of the epic cards.
func (t *Tasks) ledEpics() ([]string, error) {
	files, err := filepath.Glob(t.epicFile("*"))
	if err != nil {
		return nil, fmt.Errorf("glob epics: %w", err)
	}

	var keys []string

	for _, f := range files {
		if k := filepath.Base(filepath.Dir(f)); epicKey.MatchString(k) {
			keys = append(keys, k)
		}
	}

	sort.Strings(keys)

	return keys, nil
}

// readEpics reads every led epic; a failed read is left out and its error returned beside the rest.
func (t *Tasks) readEpics(ctx context.Context, led []string) (map[string]*tasktracker.Epic, []error) {
	out := map[string]*tasktracker.Epic{}

	var errs []error

	for _, k := range led {
		e, err := tasktracker.ReadEpic(ctx, t.taskTracker, k)
		if err != nil {
			errs = append(errs, fmt.Errorf("epic %s: %w", k, err))

			continue
		}

		out[k] = e
	}

	return out, errs
}

// storeEpic replaces the cached children of the epic.
func storeEpic(ctx context.Context, tx *sql.Tx, e *tasktracker.Epic, st *tasktracker.Statuses) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM jira_epic_child WHERE epic = ?`, e.Key); err != nil {
		return fmt.Errorf("delete children of %s: %w", e.Key, err)
	}

	for i := range e.Children {
		c := &e.Children[i]

		blocked, err := json.Marshal(openBlockers(c, st))
		if err != nil {
			return fmt.Errorf("blockers of %s: %w", c.Key, err)
		}

		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO jira_epic_child
			(key, epic, summary, status, assignee, mine, blocked_by, rank) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			c.Key, e.Key, c.Summary, c.Status, c.Assignee, c.Mine, string(blocked), i)
		if err != nil {
			return fmt.Errorf("insert child %s: %w", c.Key, err)
		}
	}

	return nil
}

// storeEpics drops the children of the epics no longer led and replaces those of the epics read.
func storeEpics(ctx context.Context, tx *sql.Tx, led []string, epics map[string]*tasktracker.Epic, st *tasktracker.Statuses) error {
	keys, err := json.Marshal(led)
	if err != nil {
		return fmt.Errorf("led epics: %w", err)
	}

	_, err = tx.ExecContext(ctx, `DELETE FROM jira_epic_child WHERE epic NOT IN (SELECT value FROM json_each(?))`, string(keys))
	if err != nil {
		return fmt.Errorf("delete unled children: %w", err)
	}

	for _, k := range led {
		if e, ok := epics[k]; ok {
			if err := storeEpic(ctx, tx, e, st); err != nil {
				return err
			}
		}
	}

	return nil
}

func openBlockers(c *tasktracker.Child, st *tasktracker.Statuses) []string {
	out := []string{}

	for i := range c.Blockers {
		b := &c.Blockers[i]
		if !st.IsDone(b.Status) {
			out = append(out, b.Key)
		}
	}

	return out
}

// epicChildren are the cached children by epic, in rank order.
func (t *Tasks) epicChildren(ctx context.Context) (map[string][]EpicChild, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT epic, key, summary, status, assignee, mine, blocked_by
		FROM jira_epic_child ORDER BY epic, rank`)
	if err != nil {
		return nil, fmt.Errorf("select children: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string][]EpicChild{}

	for rows.Next() {
		var (
			epic, blocked string
			c             EpicChild
		)

		if err := rows.Scan(&epic, &c.Key, &c.Summary, &c.Status, &c.Assignee, &c.Mine, &blocked); err != nil {
			return nil, fmt.Errorf("scan child: %w", err)
		}

		if err := json.Unmarshal([]byte(blocked), &c.BlockedBy); err != nil {
			return nil, fmt.Errorf("blockers of %s: %w", c.Key, err)
		}

		out[epic] = append(out[epic], c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read children: %w", err)
	}

	return out, nil
}

// SyncEpic reads the epic from Jira, caches its children and rewrites the `## Tasks` table of its card.
func (t *Tasks) SyncEpic(ctx context.Context, epic string) (string, error) {
	if !t.IsLedEpic(epic) {
		return "", fmt.Errorf("%w: %s", ErrNoEpic, t.epicFile(epic))
	}

	e, err := tasktracker.ReadEpic(ctx, t.taskTracker, epic)
	if err != nil {
		return "", err
	}

	st := t.cards.Tracker().Statuses

	err = store.Tx(ctx, t.db, func(ctx context.Context, tx *sql.Tx) error { return storeEpic(ctx, tx, e, &st) })
	if err != nil {
		return "", err
	}

	_, counts, err := t.writeEpic(epic, e.Children)

	return counts, err
}

// writeEpic renders the epic card from the children and reports whether the file changed.
func (t *Tasks) writeEpic(epic string, children []tasktracker.Child) (changed bool, counts string, err error) {
	file := t.epicFile(epic)

	data, err := os.ReadFile(file)
	if err != nil {
		return false, "", fmt.Errorf("%w: %s", ErrNoEpic, file)
	}

	out, counts := renderEpic(string(data), children, func(key string) bool {
		_, serr := os.Stat(filepath.Join(t.paths.Cards(), key, "task.md"))

		return serr == nil
	}, t.cards.JiraSite(), new(t.cards.Tracker().Statuses))

	if out == string(data) {
		return false, counts, nil
	}

	if err := os.WriteFile(file, []byte(out), fileMode); err != nil {
		return false, "", fmt.Errorf("epic %s: %w", epic, err)
	}

	return true, counts, nil
}

// renderEpic replaces the text from `## Tasks` to the end of the `Released:` paragraph.
func renderEpic(
	text string, children []tasktracker.Child, hasCard func(string) bool, site string, st *tasktracker.Statuses,
) (rendered, counts string) {
	notes := epicNotes(text)
	head, tail := epicEnds(text)

	var (
		b             strings.Builder
		released      []string
		open, blocked int
	)

	b.WriteString(head)
	b.WriteString("## Tasks\n\n| Task | Assignee | Status | Blocked by | Card | Note |\n|---|---|---|---|---|---|\n")

	for i := range children {
		c := &children[i]

		if st.IsDone(c.Status) {
			released = append(released, c.Key+" "+c.Summary)

			continue
		}

		open++

		if len(openBlockers(c, st)) > 0 {
			blocked++
		}

		b.WriteString(epicTaskLine(c, notes[c.Key], hasCard(c.Key), site, st))
	}

	sort.Strings(released)
	b.WriteString("\nReleased: " + strings.Join(released, "; ") + "\n")

	if tail != "" {
		b.WriteString("\n" + tail)
	}

	return b.String(), fmt.Sprintf("%d open, %d blocked, %d released", open, blocked, len(released))
}

// epicNotes are the Note cells of the epic's task table by key.
func epicNotes(text string) map[string]string {
	notes := map[string]string{}

	for line := range strings.SplitSeq(text, "\n") {
		if m := epicRow.FindStringSubmatch(line); m != nil {
			notes[m[1]] = strings.TrimSpace(m[2])
		}
	}

	return notes
}

// epicEnds are the text above `## Tasks` and the planner's text after the Released paragraph.
func epicEnds(text string) (head, tail string) {
	head, rest, ok := strings.Cut(text, "## Tasks\n")
	if !ok {
		return strings.TrimRight(text, "\n") + "\n\n", ""
	}

	// Everything after the Released paragraph is the planner's.
	if i := strings.Index(rest, "\nReleased:"); i >= 0 {
		after := rest[i+1:]
		if _, after0, ok := strings.Cut(after, "\n\n"); ok {
			tail = after0
		}
	} else if i := strings.Index(rest, "\n\n## "); i >= 0 {
		tail = rest[i+2:]
	}

	return head, tail
}

// epicTaskLine is the table row of an open child.
func epicTaskLine(c *tasktracker.Child, note string, hasCard bool, site string, st *tasktracker.Statuses) string {
	link := ""

	if hasCard {
		link = epicCardRef(c.Key)
	}

	key := c.Key
	if site != "" {
		key = fmt.Sprintf("[%s](%s/browse/%s)", c.Key, site, c.Key)
	}

	who := c.Assignee
	if who == "" {
		who = "—"
	}

	return fmt.Sprintf("| %s %s | %s | %s | %s | %s | %s |\n",
		key, c.Summary, who, c.Status, strings.Join(openBlockers(c, st), ", "), link, note)
}
