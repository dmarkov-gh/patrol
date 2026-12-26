package errors

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/bus"
	"patrol/sdk/journal"
	"patrol/sdk/store"
)

const (
	// JobHunt queues the mechanic's weekly bug hunt.
	JobHunt = "bug-hunt"

	kindHunt    = "errors.hunt"
	sectionHunt = "hunt"
	subHuntDone = "errors-hunt-done"
	keyAgent    = "agent"

	huntEvery = 7 * 24 * time.Hour
	// huntsShown are the ended hunts the page lists.
	huntsShown = 5
)

// The run results of a counted hunt.
const (
	resultClean    = "clean"
	resultFindings = "findings"
)

// The ends of a hunt that no run result names; endFailed is also a delivery's transport.
const (
	endFailed    = "failed"
	endCancelled = "cancelled"
	endRefused   = "refused"
	endGone      = "gone"
)

type (
	// hunt is a hunt row with the files it reads and, while it is open, the run that took its message.
	hunt struct {
		HuntRun

		message int64
		files   []huntFile
	}

	// huntRun is the area run that took a hunt's message; issues is a JSON list.
	huntRun struct {
		id, started, ended, tokens int64
		result, issues             string
	}

	// huntFile is the lines of one file a hunt reads; done says they reach its end.
	huntFile struct {
		pkg, path    string
		first, lines int
		done         bool
	}
)

// counted says the hunt's files are checked: its run gave an answer.
func (h *hunt) counted() bool { return countedResult(h.Result) }

func countedResult(result string) bool {
	return slices.Contains([]string{resultClean, resultFindings, "answer"}, result)
}

// hunt ends the open hunt whose run ended and queues the next one a week after the last, or at once for a forced run.
func (e *Errors) hunt(ctx context.Context) error {
	now := time.Now()
	db := e.h.Store(Name).Write()

	if err := db.Tx(ctx, func(ctx context.Context, tx store.Querier) error { return settleHunt(ctx, tx, now) }); err != nil {
		return err
	}

	hunts, err := readHunts(ctx, db)
	if err != nil {
		return err
	}

	if len(hunts) > 0 {
		last := &hunts[len(hunts)-1]
		if last.Ended == 0 || !sdk.Forced(ctx) && now.Before(time.Unix(last.At, 0).Add(huntEvery)) {
			return nil
		}
	}

	src, err := e.sources(ctx)
	if err != nil {
		return err
	}

	changes, err := src.changes(ctx, e.cfg.Root, changesSince(hunts, now))
	if err != nil {
		return err
	}

	files := pickHunt(src, hunts, changes, now, e.cfg.Lines)
	if len(files) == 0 {
		return nil
	}

	return db.Tx(ctx, func(ctx context.Context, tx store.Querier) error { return queueHunt(ctx, tx, src.head, files, now) })
}

// queueHunt writes the hunt of files at head and its message to the mechanic.
func queueHunt(ctx context.Context, q store.Querier, head string, files []huntFile, now time.Time) error {
	res, err := q.ExecContext(ctx, `INSERT INTO hunt (at, head, message) VALUES (?, ?, 0)`, now.Unix(), head)
	if err != nil {
		return fmt.Errorf("add hunt: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("add hunt: %w", err)
	}

	for i := range files {
		f := &files[i]

		done := 0
		if f.done {
			done = 1
		}

		if _, err = q.ExecContext(ctx, `INSERT INTO hunt_file (hunt, package, path, first, lines, done) VALUES (?, ?, ?, ?, ?, ?)`,
			id, f.pkg, f.path, f.first, f.lines, done); err != nil {
			return fmt.Errorf("add hunt %d: %w", id, err)
		}
	}

	msg, err := bus.QueueHunt(ctx, q, agentMechanic, id, huntText(head, files), now)
	if err != nil {
		return fmt.Errorf("queue hunt %d: %w", id, err)
	}

	if _, err = q.ExecContext(ctx, `UPDATE hunt SET message = ? WHERE id = ?`, msg, id); err != nil {
		return fmt.Errorf("queue hunt %d: %w", id, err)
	}

	return nil
}

// huntText names the packages, the commit and each file with its line range.
func huntText(head string, files []huntFile) string {
	var b strings.Builder

	fmt.Fprintf(&b, "read %s at commit %s, %d lines in all.\nFiles:", strings.Join(packagesOf(files), " and "), head, linesOf(files))

	for i := range files {
		f := &files[i]
		fmt.Fprintf(&b, "\n- %s, lines %d-%d", f.path, f.first, f.first+f.lines-1)
	}

	return b.String()
}

func packagesOf(files []huntFile) []string {
	var out []string

	for i := range files {
		if !slices.Contains(out, files[i].pkg) {
			out = append(out, files[i].pkg)
		}
	}

	return out
}

func linesOf(files []huntFile) int {
	n := 0
	for i := range files {
		n += files[i].lines
	}

	return n
}

// huntRunDone ends the open hunt when the ended run took its message.
func huntRunDone(ctx context.Context, q store.Querier, _ *journal.Event) error {
	return settleHunt(ctx, q, time.Now())
}

// settleHunt ends the open hunt by its message and run; a queued message and an open run leave it open.
func settleHunt(ctx context.Context, q store.Querier, now time.Time) error {
	var id, message int64

	err := q.QueryRowContext(ctx, `SELECT id, message FROM hunt WHERE ended = 0`).Scan(&id, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("open hunt: %w", err)
	}

	msg, found, run, err := takenBy(ctx, q, message)
	if err != nil {
		return fmt.Errorf("open hunt %d: %w", id, err)
	}

	var result string

	switch {
	case !found:
		result = endGone
	case msg.Transport == "queued" || run.id > 0 && run.ended == 0:
		return nil
	case strings.HasPrefix(msg.Reason, endRefused):
		result = endRefused
	case msg.Reason == endCancelled:
		result = endCancelled
	case msg.Transport == endFailed && !countedResult(run.result):
		result = cmp.Or(run.result, endFailed)
	case msg.Transport == endFailed:
		result = endFailed
	default:
		result = cmp.Or(run.result, endGone)
	}

	if _, err = q.ExecContext(ctx, `UPDATE hunt SET ended = ?, run = ?, result = ?, tokens = ?, issues = ? WHERE id = ?`,
		now.Unix(), run.id, result, run.tokens, run.issues, id); err != nil {
		return fmt.Errorf("end hunt %d: %w", id, err)
	}

	return nil
}

// takenBy is the hunt message id and the run that took it, zero with no issues when none did or its row is pruned.
func takenBy(ctx context.Context, q store.Querier, id int64) (msg bus.HuntMessage, found bool, run huntRun, err error) {
	none := huntRun{issues: "[]"}

	msg, found, err = bus.HuntMessageAt(ctx, q, id)
	if err != nil || msg.Run == 0 {
		return msg, found, none, err
	}

	err = q.QueryRowContext(ctx, `SELECT id, started, ended, COALESCE(result, ''), COALESCE(tokens, 0),
			COALESCE(json_extract(outcome, '$.issues'), '[]') FROM area_run WHERE id = ?`, msg.Run).
		Scan(&run.id, &run.started, &run.ended, &run.result, &run.tokens, &run.issues)
	if errors.Is(err, sql.ErrNoRows) {
		return msg, found, none, nil
	}

	if err != nil {
		return msg, found, none, fmt.Errorf("run %d: %w", msg.Run, err)
	}

	return msg, found, run, nil
}

// readHunts are the hunts with their files, oldest first; Run is 0 once the run's row is pruned.
func readHunts(ctx context.Context, q store.Querier) ([]hunt, error) {
	hunts, err := allRows(ctx, q, scanHunt, `SELECT h.id, h.at, h.head, h.message, h.ended, h.result,
			COALESCE(r.id, 0), COALESCE(r.started, 0), h.tokens, h.issues
		FROM hunt h LEFT JOIN area_run r ON r.id = h.run ORDER BY h.id`)
	if err != nil {
		return nil, fmt.Errorf("hunts: %w", err)
	}

	at := make(map[int64]int, len(hunts))
	for i := range hunts {
		at[hunts[i].ID] = i
	}

	type row struct {
		hunt int64
		file huntFile
	}

	files, err := allRows(ctx, q, func(rows *sql.Rows) (row, error) {
		var r row

		if serr := rows.Scan(&r.hunt, &r.file.pkg, &r.file.path, &r.file.first, &r.file.lines, &r.file.done); serr != nil {
			return r, fmt.Errorf("scan: %w", serr)
		}

		return r, nil
	}, `SELECT hunt, package, path, first, lines, done FROM hunt_file ORDER BY rowid`)
	if err != nil {
		return nil, fmt.Errorf("hunt files: %w", err)
	}

	for i := range files {
		if k, ok := at[files[i].hunt]; ok {
			hunts[k].files = append(hunts[k].files, files[i].file)
		}
	}

	for i := range hunts {
		h := &hunts[i]

		if h.Ended == 0 {
			_, _, run, rerr := takenBy(ctx, q, h.message)
			if rerr != nil {
				return nil, fmt.Errorf("hunt %d: %w", h.ID, rerr)
			}

			if run.ended == 0 {
				h.Run, h.Started = run.id, run.started
			}
		}

		h.Packages, h.Lines, h.State = packagesOf(h.files), linesOf(h.files), h.state()
	}

	return hunts, nil
}

func scanHunt(rows *sql.Rows) (hunt, error) {
	var (
		h      hunt
		issues string
	)

	if err := rows.Scan(&h.ID, &h.At, &h.Head, &h.message, &h.Ended, &h.Result, &h.Run, &h.Started, &h.Tokens, &issues); err != nil {
		return h, fmt.Errorf("scan: %w", err)
	}

	if err := json.Unmarshal([]byte(issues), &h.Issues); err != nil {
		return h, fmt.Errorf("issues of hunt %d: %w", h.ID, err)
	}

	return h, nil
}

func (h *hunt) state() string {
	switch {
	case h.Ended == 0 && h.Run > 0:
		return huntRunning
	case h.Ended == 0:
		return huntQueued
	case h.counted():
		return huntDone
	}

	return huntFailed
}

// allRows runs query and scans each row.
func allRows[T any](ctx context.Context, q store.Querier, scan func(*sql.Rows) (T, error), query string) ([]T, error) {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	var out []T

	for rows.Next() {
		v, serr := scan(rows)
		if serr != nil {
			return nil, serr
		}

		out = append(out, v)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}

	return out, nil
}

// buildHunt is the board's hunt section.
func (e *Errors) buildHunt(ctx context.Context) (any, error) {
	hunts, err := readHunts(ctx, e.h.Store(Name).Read())
	if err != nil {
		return nil, err
	}

	src, err := e.sources(ctx)
	if err != nil {
		return nil, err
	}

	return huntView(src, hunts, e.cfg.Lines), nil
}

func huntView(src *sourceTree, hunts []hunt, limit int) *HuntView {
	v := &HuntView{Limit: limit, Last: []HuntRun{}, Checked: []HuntPackage{}, Unchecked: []HuntPackage{}}

	if n := len(hunts); n > 0 {
		v.Next = time.Unix(hunts[n-1].At, 0).Add(huntEvery).Unix()

		if hunts[n-1].Ended == 0 {
			v.Open = &hunts[n-1].HuntRun
		}
	}

	last := map[string]*HuntRun{}

	for i := range slices.Backward(hunts) {
		h := &hunts[i]

		if h.Ended > 0 && len(v.Last) < huntsShown {
			v.Last = append(v.Last, h.HuntRun)
		}

		if !h.counted() {
			continue
		}

		for _, p := range h.Packages {
			if last[p] == nil {
				last[p] = &h.HuntRun
			}
		}
	}

	read := readingsOf(hunts)

	for _, name := range src.names() {
		files := src.packages[name]
		p := HuntPackage{Name: name, Files: len(files), Hunt: last[name]}

		for _, f := range files {
			p.Lines += f.lines

			if read[f.path].checked > 0 {
				p.Read++
			}
		}

		if p.Hunt == nil {
			v.Unchecked = append(v.Unchecked, p)
		} else {
			v.Checked = append(v.Checked, p)
		}
	}

	slices.SortStableFunc(v.Checked, func(a, b HuntPackage) int { return cmp.Compare(b.Hunt.ID, a.Hunt.ID) })

	return v
}
