package dashboard

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"patrol/internal/gate"
	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func callStatuses() []string {
	return []string{gate.StatusOK, gate.StatusFailed, gate.StatusInterrupted, gate.StatusBackground, web.CallDenied, gate.StatusUnknown}
}

// CallLog serves the Calls page.
type CallLog struct{ DB *sql.DB }

// Calls is the page of f's newest window calls below the cursor before, with their count.
func (l CallLog) Calls(ctx context.Context, f *web.CallFilter, before string, window int) (*web.CallPage, error) {
	at, id, err := web.ParseCallCursor(before)
	if err != nil {
		return nil, err
	}

	if f.Kind != "" && !slices.Contains(gate.Kinds(), f.Kind) {
		return nil, fmt.Errorf("%w: kind %q", web.ErrCallFilter, f.Kind)
	}

	if f.Status != "" && !slices.Contains(callStatuses(), f.Status) {
		return nil, fmt.Errorf("%w: status %q", web.ErrCallFilter, f.Status)
	}

	audit := gate.NewAudit(l.DB)
	by := gate.CallFilter{Session: f.Session, Kind: f.Kind, Target: f.Target, Status: f.Status, From: f.From, To: f.To}

	if f.Status == web.CallDenied {
		by.Status, by.Verdict = "", gate.Deny
	}

	if by.Sessions, err = l.sessions(ctx, audit, f); err != nil {
		return nil, err
	}

	total, err := audit.Count(ctx, &by)
	if err != nil {
		return nil, fmt.Errorf("calls: %w", err)
	}

	calls, err := audit.Page(ctx, &by, gate.CallCursor{At: at, ID: id}, window+1)
	if err != nil {
		return nil, fmt.Errorf("calls: %w", err)
	}

	page := &web.CallPage{Total: total, Window: window, Kinds: gate.Kinds(), Statuses: callStatuses()}

	if len(calls) > window {
		calls = calls[:window]
		page.Before = web.CallCursor(calls[window-1].At, calls[window-1].ID)
	}

	page.Entries, err = l.rows(ctx, calls)

	return page, err
}

// sessions are the names of the calls' sessions that fit the agent, the task and the item of f; nil when it sets none.
func (l CallLog) sessions(ctx context.Context, audit *gate.Audit, f *web.CallFilter) ([]string, error) {
	if f.Agent == "" && f.Task == "" && f.Item == 0 {
		return nil, nil
	}

	names, err := audit.Sessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("calls: %w", err)
	}

	ofTask := func(string) bool { return true }
	if f.Task != "" {
		if ofTask, err = l.taskSessions(ctx, f.Task); err != nil {
			return nil, err
		}
	}

	out := []string{}

	for _, name := range names {
		if f.Agent != "" && journal.CallActor(name) != f.Agent {
			continue
		}

		if s, _ := tracker.ParseSession(name); f.Item != 0 && s.Item != f.Item {
			continue
		}

		if ofTask(name) {
			out = append(out, name)
		}
	}

	return out, nil
}

// taskSessions tells the sessions of the task key: its rows of session, its planner and chat, the steps of its parts.
func (l CallLog) taskSessions(ctx context.Context, key string) (func(name string) bool, error) {
	named, err := store.All(ctx, l.DB, scanString, `SELECT name FROM session WHERE task_key = ?`, key)
	if err != nil {
		return nil, fmt.Errorf("sessions of %s: %w", key, err)
	}

	items, err := store.All(ctx, l.DB, func(s store.Scanner) (int64, error) {
		var id int64

		serr := s.Scan(&id)

		return id, serr
	}, `SELECT id FROM item WHERE task = ?`, key)
	if err != nil {
		return nil, fmt.Errorf("items of %s: %w", key, err)
	}

	return func(name string) bool {
		s, _ := tracker.ParseSession(name)

		return s.Key == key || slices.Contains(named, name) || s.Item != 0 && slices.Contains(items, s.Item)
	}, nil
}

func scanString(s store.Scanner) (string, error) {
	var v string

	err := s.Scan(&v)

	return v, err
}

// rows are the page's rows of calls.
func (l CallLog) rows(ctx context.Context, calls []gate.Call) ([]web.CallRow, error) {
	names := make([]string, 0, len(calls))
	for i := range calls {
		names = append(names, calls[i].Session)
	}

	owners, err := callOwners(ctx, l.DB, names)
	if err != nil {
		return nil, err
	}

	queries, err := callQueries(ctx, l.DB, calls)
	if err != nil {
		return nil, err
	}

	out := make([]web.CallRow, 0, len(calls))

	for i := range calls {
		c := &calls[i]
		o := owners[c.Session]
		r := web.CallRow{ID: c.ID, At: c.At, Session: c.Session, Who: journal.CallActor(c.Session), Tool: c.Tool, Kind: c.Kind,
			Target: c.Target, Command: c.Command, Status: cmp.Or(c.Status, gate.StatusUnknown), Item: o.item, ItemKind: o.kind,
			Task: o.task, Query: queries[c.ID]}

		if c.Verdict == gate.Deny {
			r.Status = web.CallDenied
		}

		if c.RunMS.Valid {
			r.RunMS = &c.RunMS.Int64
		}

		out = append(out, r)
	}

	return out, nil
}

// callQueries are the db_query ids of calls, by call id.
func callQueries(ctx context.Context, q store.Querier, calls []gate.Call) (map[int64]int64, error) {
	ids := make([]int64, len(calls))
	for i := range calls {
		ids[i] = calls[i].ID
	}

	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("call queries: %w", err)
	}

	rows, err := store.All(ctx, q, func(s store.Scanner) ([2]int64, error) {
		var r [2]int64

		serr := s.Scan(&r[0], &r[1])

		return r, serr
	}, `SELECT call_id, id FROM db_query WHERE call_id IS NOT NULL AND call_id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, fmt.Errorf("call queries: %w", err)
	}

	out := make(map[int64]int64, len(rows))
	for _, r := range rows {
		out[r[0]] = r[1]
	}

	return out, nil
}

// callOwner is the item of a step session, with its kind, and the task a session worked for; zero where there is none.
type callOwner struct {
	item       int64
	kind, task string
}

// links are the rows of the owner.
func (o callOwner) links() []web.RecordRef {
	var out []web.RecordRef

	add := func(table, column, id string) { out = append(out, web.RecordRef{Table: table, Column: column, ID: id}) }

	if o.item != 0 {
		add("item", "id", strconv.FormatInt(o.item, 10))
	}

	if o.task != "" {
		add("task", "key", o.task)
	}

	return out
}

// callOwners are the owners of sessions by name. The item comes from the name, as item_step.session has no index.
func callOwners(ctx context.Context, q store.Querier, sessions []string) (map[string]callOwner, error) {
	parsed := make(map[string]tracker.Session, len(sessions))
	ids := []int64{}

	for _, name := range sessions {
		s, _ := tracker.ParseSession(name)
		if _, ok := parsed[name]; !ok && s.Item != 0 {
			ids = append(ids, s.Item)
		}

		parsed[name] = s
	}

	items, err := itemOwners(ctx, q, ids)
	if err != nil {
		return nil, err
	}

	tasks, err := sessionTasks(ctx, q, sessions)
	if err != nil {
		return nil, err
	}

	out := make(map[string]callOwner, len(parsed))

	for name, s := range parsed {
		o := items[s.Item]
		o.task = cmp.Or(tasks[name], o.task, s.Key)
		out[name] = o
	}

	return out, nil
}

// itemOwners are the items of ids that exist.
func itemOwners(ctx context.Context, q store.Querier, ids []int64) (map[int64]callOwner, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("call items: %w", err)
	}

	rows, err := store.All(ctx, q, func(s store.Scanner) (callOwner, error) {
		var o callOwner

		serr := s.Scan(&o.item, &o.kind, &o.task)

		return o, serr
	}, `SELECT id, kind, task FROM item WHERE id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, fmt.Errorf("call items: %w", err)
	}

	out := make(map[int64]callOwner, len(rows))
	for _, o := range rows {
		out[o.item] = o
	}

	return out, nil
}

// sessionTasks are the tasks the rows of session name, by session.
func sessionTasks(ctx context.Context, q store.Querier, sessions []string) (map[string]string, error) {
	list, err := json.Marshal(sessions)
	if err != nil {
		return nil, fmt.Errorf("call tasks: %w", err)
	}

	rows, err := store.All(ctx, q, func(s store.Scanner) ([2]string, error) {
		var r [2]string

		serr := s.Scan(&r[0], &r[1])

		return r, serr
	}, `SELECT name, task_key FROM session WHERE name IN (SELECT value FROM json_each(?)) AND task_key <> ''`, string(list))
	if err != nil {
		return nil, fmt.Errorf("call tasks: %w", err)
	}

	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r[0]] = r[1]
	}

	return out, nil
}
