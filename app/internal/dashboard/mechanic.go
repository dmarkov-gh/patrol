package dashboard

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/store"
	"patrol/internal/textcut"
	"patrol/internal/web"
)

// EventGarageSeen is the journal event of the user's "seen" on a Garage row; its payload `seq` names the `patrol.error` event.
const EventGarageSeen = "garage.seen"

// The groups of a Garage row.
const (
	groupPending = "pending"
	groupBroken  = "broken"
	groupIssue   = "issue"
	groupFix     = "fix"
	groupFine    = "fine"

	// errorTakeCap bounds the keys ErrorTakes returns, errorEventCap the events it reads.
	errorTakeCap  = 100
	errorEventCap = 1000
)

// ErrorTake is the newest `patrol.error` event under a key with what the mechanic did with it; Fine counts the key's fine ones.
type ErrorTake struct {
	Key, Text, Rule string
	Seen, Overdue   bool
	Fine            int
	Take            web.MechanicTake
	// Item, ItemKind and Task name what the error concerns; zero when the event holds none.
	Item           int64
	ItemKind, Task string

	msg int64 // the delivery id, used while ErrorTakes fills the notes
}

// ErrorTakes are the `patrol.error` events within seenFor, the newest per key first, each with its message to
// agent and the run behind it; Seen marks one a `garage.seen` event names.
func ErrorTakes(ctx context.Context, db *sql.DB, agent string, now time.Time, seenFor time.Duration) ([]ErrorTake, error) {
	since := now.Add(-seenFor).Unix()

	all, err := store.All(ctx, db, scanTake, `SELECT e.seq, e.at, e.text, coalesce(json_extract(e.payload, '$.key'), ''),
			coalesce(json_extract(e.payload, '$.rule'), ''), coalesce(json_extract(e.payload, '$.overdue'), 0),
			coalesce(d.transport, ''), coalesce(d.id, 0), coalesce(d.taken_by_run, 0), coalesce(r.ended, 0),
			coalesce(r.result, ''), coalesce(e.item, 0), coalesce(e.task, ''), coalesce(it.kind, '')
		FROM event e
		LEFT JOIN item it ON it.id = e.item
		LEFT JOIN `+bus.CausedRunMessage("d", "e.seq")+`
		LEFT JOIN area_run r ON r.id = d.taken_by_run
		WHERE e.kind = ? AND e.at >= ? ORDER BY e.seq DESC, d.id DESC LIMIT ?`, agent, EventError, since, errorEventCap)
	if err != nil {
		return nil, fmt.Errorf("error events: %w", err)
	}

	if ferr := fillRuns(ctx, db, all); ferr != nil {
		return nil, ferr
	}

	seen, err := store.All(ctx, db, scanOne[int64],
		`SELECT coalesce(json_extract(payload, '$.seq'), 0) FROM event WHERE kind = ? AND at >= ?`, EventGarageSeen, since)
	if err != nil {
		return nil, fmt.Errorf("seen events: %w", err)
	}

	return newestPerKey(all, seen), nil
}

// ErrorTakesStamp moves when a `patrol.error` or `garage.seen` event comes or leaves the seenFor window.
func ErrorTakesStamp(ctx context.Context, db *sql.DB, now time.Time, seenFor time.Duration) (string, error) {
	return store.One(ctx, db, scanOne[string],
		`SELECT COUNT(*) || ':' || COALESCE(MAX(seq), 0) FROM event WHERE kind IN (?, ?) AND at >= ?`,
		EventError, EventGarageSeen, now.Add(-seenFor).Unix())
}

// decodedRun is a run's output and outcome, decoded once for all the takes that name it.
type decodedRun struct {
	out     area.Output
	outcome area.Outcome
}

// fillRuns sets the note, broken flag and outcome of each take from its run, reading and decoding each run once.
func fillRuns(ctx context.Context, db *sql.DB, takes []ErrorTake) error {
	var ids []any

	seen := map[int64]bool{}

	for i := range takes {
		if id := takes[i].Take.Run; id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	runs, err := store.All(ctx, db, scanRun,
		`SELECT id, coalesce(output, '{}'), coalesce(outcome, '{}') FROM area_run WHERE id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`,
		ids...)
	if err != nil {
		return fmt.Errorf("error runs: %w", err)
	}

	byID := make(map[int64]*decodedRun, len(runs))
	for i := range runs {
		byID[runs[i].id] = &runs[i].decodedRun
	}

	for i := range takes {
		t := &takes[i]
		msg := t.msg
		t.msg = 0

		run := byID[t.Take.Run]
		if run == nil {
			continue
		}

		t.Take.Outcome = run.outcome
		t.Take.Note = cmp.Or(run.out.ReplyText(msg), run.out.Answer, run.out.Report)
		t.Take.Broken = msg != 0 && slices.Contains(run.out.Broken, msg)
	}

	return nil
}

type runRow struct {
	decodedRun

	id int64
}

func scanRun(s store.Scanner) (runRow, error) {
	var (
		r             runRow
		output, outco string
	)

	if err := s.Scan(&r.id, &output, &outco); err != nil {
		return r, err
	}

	if err := json.Unmarshal([]byte(output), &r.out); err != nil {
		return r, fmt.Errorf("run %d output: %w", r.id, err)
	}

	if err := json.Unmarshal([]byte(outco), &r.outcome); err != nil {
		return r, fmt.Errorf("run %d outcome: %w", r.id, err)
	}

	return r, nil
}

func scanOne[T any](s store.Scanner) (T, error) {
	var v T

	err := s.Scan(&v)

	return v, err
}

// scanTake reads a row of ErrorTakes' query; fillRuns adds the run's note, broken flag and outcome.
func scanTake(s store.Scanner) (ErrorTake, error) {
	var t ErrorTake

	err := s.Scan(&t.Take.Seq, &t.Take.At, &t.Text, &t.Key, &t.Rule, &t.Overdue, &t.Take.Delivery, &t.msg, &t.Take.Run, &t.Take.Ended,
		&t.Take.Result, &t.Item, &t.Task, &t.ItemKind)

	return t, err
}

// newestPerKey keeps the first take of each key, up to errorTakeCap, marks seen ones and counts each key's fine events.
func newestPerKey(all []ErrorTake, seen []int64) []ErrorTake {
	var out []ErrorTake

	keys, counted, fine := map[string]bool{}, map[int64]bool{}, map[string]int{}

	for i := range all {
		if t := &all[i]; fineTake(&t.Take) && !counted[t.Take.Seq] {
			counted[t.Take.Seq] = true
			fine[t.Key]++
		}
	}

	for i := range all {
		t := all[i]
		if t.Key == "" || keys[t.Key] {
			continue
		}

		keys[t.Key] = true
		t.Seen, t.Fine = slices.Contains(seen, t.Take.Seq), fine[t.Key]

		if out = append(out, t); len(out) == errorTakeCap {
			break
		}
	}

	return out
}

// RunErrors are the keys of the `patrol.error` events behind the messages of run, oldest first.
func RunErrors(ctx context.Context, db *sql.DB, run int64) ([]string, error) {
	keys, err := bus.RunEventKeys(ctx, db, run, EventError)
	if err != nil {
		return nil, fmt.Errorf("run %d errors: %w", run, err)
	}

	return slices.DeleteFunc(keys, func(k string) bool { return k == "" }), nil
}

// ErrorText is the text of the newest `patrol.error` event under key; store.ErrNotFound when there is none.
func ErrorText(ctx context.Context, db *sql.DB, key string) (string, error) {
	return store.One(ctx, db, scanOne[string],
		`SELECT text FROM event WHERE kind = ? AND json_extract(payload, '$.key') = ? ORDER BY seq DESC LIMIT 1`, EventError, key)
}

// LinkMechanic puts the mechanic's takes on the causes by journal key and drops a cause whose newest take is seen. A take
// no cause matches becomes a row of d.Errors. Each row gets its verdict (a rule's, else the mechanic's) and group.
func LinkMechanic(man *features.Manifest, d *web.Dashboard, takes []ErrorTake, run *web.MechanicRun) {
	d.MechanicRun = run
	d.Errors = nil

	byKey := make(map[string]*ErrorTake, len(takes))
	for i := range takes {
		byKey[takes[i].Key] = &takes[i]
	}

	matched := map[string]bool{}

	d.Causes = slices.DeleteFunc(d.Causes, func(c web.Cause) bool {
		t := byKey[c.Journal]
		if t == nil {
			return false
		}

		matched[c.Journal] = true

		return t.Seen
	})

	for i := range d.Causes {
		c := &d.Causes[i]

		t := byKey[c.Journal]
		if t != nil {
			take := t.Take
			c.Mechanic = &take
			c.Item, c.ItemKind, c.Task = t.Item, t.ItemKind, t.Task
		}

		c.Verdict = verdictOf(c, t, d.Moves)
		c.Group = groupOf(c.Verdict)
	}

	for i := range takes {
		t := &takes[i]
		if matched[t.Key] || t.Seen || t.Rule != "" {
			continue
		}

		take := t.Take
		feature, fix := errorOwner(man, d, t.Key)
		c := web.Cause{Kind: causeError, Feature: feature, What: t.Key, Why: textcut.FirstLine(t.Text), Since: t.Take.At, Fix: fix,
			Journal: t.Key, Mechanic: &take, Item: t.Item, ItemKind: t.ItemKind, Task: t.Task}
		c.Verdict = verdictOf(&c, t, d.Moves)
		c.Group = groupOf(c.Verdict)

		d.Errors = append(d.Errors, c)
	}
}

// errorOwner is the feature and fix of an error row no cause matches: `job:NAME` the job's feature with its refresh,
// `check:NAME` the check's owner, anything else errors.
func errorOwner(man *features.Manifest, d *web.Dashboard, key string) (feature string, fix web.CauseFix) {
	fix = web.CauseFix{Kind: fixNone}

	if name, ok := strings.CutPrefix(key, causeJob+":"); ok {
		jobs := slices.Concat(d.Jobs, d.OtherJobs)
		if i := slices.IndexFunc(jobs, func(j web.Job) bool { return j.Name == name }); i >= 0 {
			return cmp.Or(jobs[i].Feature, errorsFeature(man)), refreshFix(&jobs[i])
		}
	}

	if name, ok := strings.CutPrefix(key, checkPrefix); ok {
		return checkFeature(man, name), fix
	}

	return errorsFeature(man), fix
}

const (
	garageRunning = "running"
	garageNew     = "new"
)

// GarageCounts counts d's Garage rows by kind in the sidebar's order, as the page's Garage kinds them.
func GarageCounts(d *web.Dashboard) []SideGarage {
	counts := map[string]int{}

	count := func(rows []web.Cause) {
		for i := range rows {
			counts[garageKind(&rows[i], d.MechanicRun)]++
		}
	}

	count(d.Causes)
	count(d.Errors)

	var out []SideGarage

	for _, kind := range []string{groupBroken, garageRunning, garageNew, groupIssue, groupFix, groupFine} {
		if n := counts[kind]; n > 0 {
			out = append(out, SideGarage{Kind: kind, N: n})
		}
	}

	return out
}

func garageKind(c *web.Cause, run *web.MechanicRun) string {
	switch c.Group {
	case groupPending:
		if m := c.Mechanic; m != nil && m.Ended == 0 &&
			(m.Run != 0 || c.Journal != "" && run != nil && slices.Contains(run.Errors, c.Journal)) {
			return garageRunning
		}
	case groupBroken, groupIssue, groupFix, groupFine:
		return c.Group
	}

	return garageNew
}

// verdictOf is a rule's verdict of the row, else the mechanic's from its take, diagnosing before it has one.
func verdictOf(c *web.Cause, t *ErrorTake, asks []web.Move) *web.Verdict {
	if c.Verdict != nil && c.Verdict.Source == SourceRule {
		return c.Verdict
	}

	if c.Journal == "" {
		return nil
	}

	if t == nil {
		return &web.Verdict{Kind: VerdictDiagnosing}
	}

	v := mechanicVerdict(&t.Take, asks)
	if v.Kind == VerdictFine {
		v.Repeats = t.Fine
	}

	return &v
}

// groupOf sorts a row by its verdict: pending (diagnosing), broken, issue (a bug), fix (the user's), else fine.
func groupOf(v *web.Verdict) string {
	switch {
	case v == nil:
		return ""
	case v.Kind == VerdictDiagnosing:
		return groupPending
	case v.Kind == VerdictBroken:
		return groupBroken
	case v.Kind == VerdictBug:
		return groupIssue
	case v.Kind == VerdictUser:
		return groupFix
	}

	return groupFine
}
