//go:build preview

package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/features"
	"patrol/internal/instruction"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/preview"
	"patrol/internal/profile"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/vitals"
)

var errNoFixture = errors.New("no such fixture")

// previewDesk serves canned task and diff data for the fixture board's keys and drops what the page sends.
type previewDesk struct {
	mu            sync.Mutex
	instructions  []InstructionRow
	use           map[string]int // bytes a saved instruction adds to a session kind's share
	keys          []string
	issues        []tracker.ItemView
	cards         []tracker.ItemView // the fixture parts and reviews, whose banter the item route pages
	history       map[int64]map[string][]tracker.DocVersion
	areas         []AreaCard // the fixture agents whose banter the area route pages
	shots         []string   // the fixture screenshots and doc the shared files serve
	docs          []string
	deliveries    []DeliveryRow
	subscriptions []SubscriptionRow
	records       map[string]*RecordView // by table/id
	recordPages   map[string]*RecordPage
	calls         *CallPage                // every call it holds, newest first
	jobRuns       map[string]*jobrun.Page  // dumped first pages, by job
	jobFixture    map[string][]jobrun.Run  // fixture runs, newest first, by job
	checkRuns     map[string]*CheckRunPage // dumped first pages, by check
	checkFixture  map[string][]CheckRun    // fixture attempts, newest first, by check
	tables        []TableInfo
	tablePages    map[string]*TablePage // the first page by table
	runtime       vitals.Reading
	profiles      []profile.Entry
	captures      map[string]*profile.Opened
	journal       []journal.Event              // oldest first
	itemKinds     map[int64]string             // the kind of each item the journal names
	memory        map[string]map[string]string // agent -> path -> text
	plans         []Plan
}

// MemoryList answers the AgentMemory source with the sorted names of the agent's files.
func (d *previewDesk) MemoryList(agent string) []string {
	return slices.Sorted(maps.Keys(d.memory[agent]))
}

// MemoryText answers the AgentMemory source with one of the agent's files.
func (d *previewDesk) MemoryText(agent, path string) ([]byte, error) {
	if text, ok := d.memory[agent][path]; ok {
		return []byte(text), nil
	}

	return nil, fmt.Errorf("%w: %s %s", errNoFixture, agent, path)
}

func previewMemory() map[string]map[string]string {
	return map[string]map[string]string{
		"steward": {
			"notes.md": "# Notes\n\n- Check for an open issue on the same cause before filing a new one.\n",
		},
		"designer": {
			"notes.md":         "# Notes\n\n- Shoot the page in both themes before a verdict.\n",
			"plans/spacing.md": "# Spacing\n\n1. List the panels with uneven padding.\n2. Move them to the shared card.\n",
		},
	}
}

var errPreviewJournal = errors.New("the preview journal takes no writes")

// previewEventLog is the journal a desk serves for reading.
type previewEventLog struct {
	events    []journal.Event
	itemKinds map[int64]string
}

func (j previewEventLog) List(_ context.Context, q *journal.Query) ([]journal.Event, error) {
	return filterJournal(j.events, q, j.itemKinds), nil
}

// After is the events past seq, at most limit, without deliveries.
func (j previewEventLog) After(_ context.Context, seq int64, limit int) ([]journal.Event, error) {
	return filterJournal(j.events, &journal.Query{After: seq, Limit: limit}, nil), nil
}

func (j previewEventLog) Last(context.Context) (int64, error) {
	if len(j.events) == 0 {
		return 0, nil
	}

	return j.events[len(j.events)-1].Seq, nil
}

func (previewEventLog) Record(context.Context, *journal.Event) (int64, error) {
	return 0, errPreviewJournal
}

// ReadJournal answers the JournalSource from the fixture or dumped events.
func (d *previewDesk) ReadJournal() Journal {
	return previewEventLog{events: d.journal, itemKinds: d.itemKinds}
}

// Runtime answers the Runtime source from the fixture Reading.
func (d *previewDesk) Runtime(context.Context) vitals.Reading { return d.runtime }

// RuntimeHistory answers a day of minutes ending at the fixture Reading, with one reload in it.
func (d *previewDesk) RuntimeHistory() vitals.Day {
	end := d.runtime.At.Unix()
	day := vitals.Day{Starts: []int64{end - 9*3600, end - 3*3600}}

	for k := range 24 * 60 {
		at := end - int64(24*60-1-k)*60
		wave := float64(k%180) / 180

		day.Points = append(day.Points, vitals.Point{At: at, Goroutines: 300 + int(120*wave), HeapLive: uint64(40<<20) + uint64(20<<20*wave),
			AllocRate: 2e6 + 3e6*wave, PoolWaits: int64(k / 6), LongestHoldMS: int64(20 + 400*wave*wave)})
	}

	return day
}

// Entries answers the Profiles source with the fixture captures, newest first.
func (d *previewDesk) Entries() ([]profile.Entry, error) {
	return append([]profile.Entry{}, d.profiles...), nil
}

// Open answers the Profiles source with the fixture capture name.
func (d *previewDesk) Open(name string) (*profile.Opened, error) {
	if o, ok := d.captures[name]; ok {
		return o, nil
	}

	return nil, fmt.Errorf("%w: %q", profile.ErrNoCapture, name)
}

// previewProfiles are four captures newest first: long reasons, a DB-wait group first, one writer wait growing, the oldest alone.
func previewProfiles(now time.Time) (list []profile.Entry, opened map[string]*profile.Opened) {
	type snap struct {
		ago    time.Duration
		reason string
		stats  [2][5]int64 // writer, read: InUse, Idle, OpenConnections, WaitCount, WaitDuration
	}

	const ms = int64(time.Millisecond)

	snaps := []snap{
		{4 * time.Minute, "slow-board: the board took 2.4s to build while the writer held items.advance", [2][5]int64{{1, 0, 1, 412, 3870 * ms}, {2, 3, 5, 3, 12 * ms}}},
		{19 * time.Minute, "slow-board: 1.8s", [2][5]int64{{1, 0, 1, 380, 3100 * ms}, {1, 4, 5, 3, 12 * ms}}},
		{47 * time.Minute, "slow-board: 2.1s while the mrs job refreshed every open merge request", [2][5]int64{{1, 0, 1, 301, 2400 * ms}, {3, 2, 5, 2, 9 * ms}}},
		{3 * time.Hour, "slow-board: 1.6s", [2][5]int64{{0, 1, 1, 120, 900 * ms}, {0, 5, 5, 0, 0}}},
	}

	groups := func(db int) []profile.Group {
		return []profile.Group{
			{Count: db, Wait: "sync.Cond.Wait", DBWait: true, Stack: []string{
				"database/sql.(*DB).conn", "database/sql.(*DB).begin", "patrol/internal/store.(*Conn).Write",
				"patrol/internal/tracker.(*Items).advance", "patrol/internal/session.(*Runner).step"}},
			{Count: 41, Wait: "select", Stack: []string{"patrol/internal/web.(*Server).stream", "net/http.(*conn).serve"}},
			{Count: 28, Wait: "IO wait", Stack: []string{"internal/poll.(*FD).Read", "net.(*conn).Read", "net/http.(*conn).serve"}},
			{Count: 9, Wait: "sleep", Stack: []string{"time.Sleep", "patrol/internal/jobrun.(*Scheduler).run"}},
		}
	}

	pools := func(cur, prev *snap) []profile.PoolDiff {
		names, fields := [2]string{"writer", "read"}, [5]string{"InUse", "Idle", "OpenConnections", "WaitCount", "WaitDuration"}
		out := make([]profile.PoolDiff, 0, len(names)*len(fields))

		for p := range names {
			for f := range fields {
				d := profile.PoolDiff{Pool: names[p], Field: fields[f], Cur: cur.stats[p][f]}
				if prev != nil {
					d.Prev, d.Delta = prev.stats[p][f], cur.stats[p][f]-prev.stats[p][f]
				}

				out = append(out, d)
			}
		}

		return out
	}

	entries := make([]profile.Entry, len(snaps))

	for i := range snaps {
		at := now.Add(-snaps[i].ago).UTC()
		entries[i] = profile.Entry{Name: at.Format("20060102T150405Z") + "-slow-board", At: at.Format(time.RFC3339), Reason: snaps[i].reason}
	}

	captures := make(map[string]*profile.Opened, len(snaps))

	for i, e := range entries {
		o := &profile.Opened{Name: e.Name, At: e.At, Reason: e.Reason, Groups: groups(8 - 2*i)}

		if i+1 < len(snaps) {
			against := entries[i+1]
			o.Against, o.Pools = &against, pools(&snaps[i], &snaps[i+1])
		} else {
			o.Pools = pools(&snaps[i], nil)
		}

		captures[e.Name] = o
	}

	return entries, captures
}

// previewRuntime is a Reading at now: function groups summing to Goroutines, a saturated writer pool, holds, busy jobs and long caller labels.
func previewRuntime(now time.Time) vitals.Reading {
	funcs := []vitals.Func{
		{Name: "patrol/internal/web.(*Server).stream", Count: 41},
		{Name: "net/http.(*conn).serve", Count: 28},
		{Name: "patrol/internal/session.(*Runner).watch", Count: 17},
		{Name: "database/sql.(*DB).connectionOpener", Count: 2},
		{Name: "patrol/internal/jobrun.(*Scheduler).run", Count: 9},
		{Name: "os/exec.(*Cmd).watchCtx", Count: 6},
		{Name: "patrol/internal/bus.(*Hub).serve", Count: 4},
		{Name: "patrol/internal/jobrun.(*Scheduler).dispatchDueJobs.func2", Count: 3},
		{Name: "patrol/internal/preview.(*Runner).loop", Count: 3},
		{Name: "os/signal.loop", Count: 1},
		{Name: "patrol/internal/vitals.(*Sampler).Read", Count: 1},
		{Name: "patrol/internal/web.(*Server).Run", Count: 1},
		{Name: "time.goFunc", Count: 1},
	}

	total := 0
	for _, f := range funcs {
		total += f.Count
	}

	return vitals.Reading{
		At: now, UptimeS: 93600, Goroutines: total, Funcs: funcs,
		Pools: map[string]vitals.Pool{
			"writer": {Max: 1, Open: 1, InUse: 1, Waits: 412, WaitMS: 3870},
			"read":   {Max: 8, Open: 5, InUse: 2, Idle: 3, Waits: 3, WaitMS: 12},
		},
		HeapLive: 96 << 20, AllocRate: 18 << 20, GCCPU: 0.021,
		Busy: []string{"items", "mrs", "jira", "sessions"},
		Queries: map[string][]vitals.Query{
			"writer": {
				{Label: "tracker.(*Store).advanceItemWithJournal.func1", Count: 1840, TotalUS: 6_200_000, LongestUS: 410_000},
				{Label: "items.(*Store).claim", Count: 930, TotalUS: 2_400_000, LongestUS: 180_000},
				{Label: "mrs.(*Syncer).refresh", Count: 412, TotalUS: 1_100_000, LongestUS: 95_000},
				{Label: "journal.append", Count: 5200, TotalUS: 830_000, LongestUS: 12_000},
				{Label: "sessions.touch", Count: 760, TotalUS: 240_000, LongestUS: 8_000},
			},
			"read": {
				{Label: "web.(*Server).dashboardRows", Count: 2300, TotalUS: 1_900_000, LongestUS: 64_000},
				{Label: "tracker.(*Store).listItemsWithLatestStep.func2", Count: 640, TotalUS: 720_000, LongestUS: 31_000},
				{Label: "bus.(*Hub).pending", Count: 3100, TotalUS: 410_000, LongestUS: 5_000},
				{Label: "items.(*Store).get", Count: 870, TotalUS: 96_000, LongestUS: 2_000},
			},
		},
		Writer: []vitals.Hold{
			{Label: "items.advance", AgeMS: 1840, At: now.Add(-1840 * time.Millisecond), Open: true},
			{Label: "tracker.(*Store).advanceItemWithJournalTx", AgeMS: 1210, At: now.Add(-4 * time.Second)},
			{Label: "mrs.refresh", AgeMS: 960, At: now.Add(-9 * time.Second)},
			{Label: "journal.append", AgeMS: 140, At: now.Add(-21 * time.Second)},
		},
		Streams: []vitals.StreamRate{
			{
				Routes: []string{"*"}, Open: 2, Opens: 12, Bytes: 48 << 20, FirstBytes: 7 << 20, OpenS: 7200,
				PatchedOpens: 8, PatchedBytes: 600 << 10,
				PerMin: 349 << 10, PatchBytes: 180 << 20,
				Keys: []vitals.KeyBytes{
					{Key: "tasks", Bytes: 90 << 20},
					{Key: "areas", Bytes: 60 << 20},
					{Key: "leaders", Bytes: 14 << 20},
					{Key: "issues", Bytes: 9 << 20},
					{Key: "reviews", Bytes: 3 << 20},
				},
				Wire: []vitals.WireKey{
					{Key: "tasks", Bytes: 40 << 20, Sends: 2100},
					{Key: "areas/guard", Bytes: 22 << 20, Sends: 1400},
					{Key: "leaders/steward/812", Bytes: 8 << 20, Sends: 960},
					{Key: "leaders", Bytes: 6 << 20, Sends: 1800},
					{Key: "features/mr", Bytes: 2 << 20, Sends: 310},
				},
			},
			{
				Routes: []string{"*"}, Phone: true, Open: 1, Opens: 4, Bytes: 6 << 20, FirstBytes: 2 << 20, OpenS: 3600,
				PatchedOpens: 2, PatchedBytes: 90 << 10,
				PerMin: 68 << 10, PatchBytes: 21 << 20,
				Keys: []vitals.KeyBytes{{Key: "tasks", Bytes: 12 << 20}, {Key: "areas", Bytes: 7 << 20}},
				Wire: []vitals.WireKey{
					{Key: "tasks", Bytes: 12 << 20, Sends: 640},
					{Key: "areas/guard", Bytes: 7 << 20, Sends: 420},
				},
			},
			{
				Routes: []string{"lesson-reconciliation-sandbox", "merge-request-discussions", "release-rollouts"},
				Open:   1, Opens: 1, Bytes: 900 << 10, FirstBytes: 300 << 10, OpenS: 3600, PerMin: 10 << 10,
				PatchedOpens: 0, PatchedBytes: 0,
				PatchBytes: 2 << 20,
				Keys:       []vitals.KeyBytes{{Key: "leaders", Bytes: 2 << 20}},
				Wire: []vitals.WireKey{
					{Key: "features/lesson-reconciliation-sandbox-release-rollouts", Bytes: 2 << 20, Sends: 90},
				},
			},
		},
		StreamPerMin: 778 << 10,
		Builds: vitals.Builds{
			Count: 214,
			Last:  &vitals.Build{TookUS: 38_000, At: now.Add(-2 * time.Minute)},
			Worst: &vitals.Build{TookUS: 1_039_000, At: now.Add(-40 * time.Minute), Sections: []vitals.BuildSection{
				{Name: "areas", TookUS: 878_000},
				{Name: "issues", TookUS: 96_000},
				{Name: "tasks", TookUS: 41_000},
				{Name: "reviews", TookUS: 17_000},
				{Name: "events", TookUS: 6_200},
				{Name: "releases", TookUS: 400},
				{Name: "knowledge", TookUS: 300},
			}},
		},
	}
}

// Deliveries answers the Deliveries source from the fixture rows.
func (d *previewDesk) Deliveries(_ context.Context, f DeliveryFilter) ([]DeliveryRow, error) {
	return filterDeliveries(d.deliveries, f), nil
}

// Subscriptions answers the Subscriptions source from the fixture rows.
func (d *previewDesk) Subscriptions(context.Context) ([]SubscriptionRow, error) {
	return append([]SubscriptionRow{}, d.subscriptions...), nil
}

// Record answers the Records source from the stored records, else an event's from the journal.
func (d *previewDesk) Record(_ context.Context, table, id string) (*RecordView, error) {
	if r, ok := d.records[recordKey(table, id)]; ok {
		return r, nil
	}

	if seq, err := strconv.ParseInt(id, 10, 64); err == nil && table == "event" {
		if i, ok := slices.BinarySearchFunc(d.journal, seq, func(e journal.Event, s int64) int { return cmp.Compare(e.Seq, s) }); ok {
			return eventRecord(&d.journal[i]), nil
		}
	}

	return nil, fmt.Errorf("%w: %s/%s", ErrNoRecord, table, id)
}

// RecordIn answers the paged read from the dumped pages, else from the fixture record's group.
func (d *previewDesk) RecordIn(_ context.Context, table, id, src, col, before string) (*RecordPage, error) {
	if p, ok := d.recordPages[recordPageKey(table, id, src, col)]; ok && before != "" {
		return p, nil
	}

	if r, ok := d.records[recordKey(table, id)]; ok {
		for _, g := range r.In {
			if g.Table == src && g.Column == col {
				return fixturePage(g, before), nil
			}
		}
	}

	return nil, fmt.Errorf("%w: %s.%s in %s/%s", ErrNoRecord, src, col, table, id)
}

// JobRuns answers the JobRuns source from the dumped first page, else the fixture runs; an unknown job has no runs.
func (d *previewDesk) JobRuns(_ context.Context, job string, before int64) (*jobrun.Page, error) {
	if p, ok := d.jobRuns[job]; ok {
		if before == 0 {
			return p, nil
		}

		return &jobrun.Page{Runs: []jobrun.Run{}, Total: p.Total}, nil
	}

	runs := d.jobFixture[job]
	page := &jobrun.Page{Runs: []jobrun.Run{}, Total: len(runs)}

	for i := range runs {
		if len(page.Runs) < JobRunsPage && (before == 0 || runs[i].ID < before) {
			page.Runs = append(page.Runs, runs[i])
		}
	}

	return page, nil
}

// CheckRuns answers the CheckRuns source from the dumped first page, else the fixture attempts; an unknown check has none.
func (d *previewDesk) CheckRuns(_ context.Context, check string, before int64) (*CheckRunPage, error) {
	if p, ok := d.checkRuns[check]; ok {
		if before == 0 {
			return p, nil
		}

		return &CheckRunPage{Runs: []CheckRun{}, Total: p.Total}, nil
	}

	runs := d.checkFixture[check]
	page := &CheckRunPage{Runs: []CheckRun{}, Total: len(runs)}

	for i := range runs {
		if len(page.Runs) < CheckRunsPage && (before == 0 || runs[i].ID < before) {
			page.Runs = append(page.Runs, runs[i])
		}
	}

	return page, nil
}

// previewCheckRuns are the fixture attempts, newest first, by check: internet's 100 with one drop and its recovery,
// and work-net's 5 since it went down; each check's newest is its board row's At and its change its Since.
func previewCheckRuns(now int64) map[string][]CheckRun {
	const internetRuns, dropAt, backAt, workNetRuns = 100, 7, 4, 5

	internet := make([]CheckRun, 0, internetRuns)

	for i := range internetRuns {
		r := CheckRun{ID: int64(5000 - i), At: now - 12 - int64(i)*60, State: "up", OK: true}

		switch {
		case i == backAt:
			r.Changed = true
		case i > backAt && i <= dropAt:
			r.State, r.OK, r.Output = "down", false, "dial tcp: lookup api.anthropic.com: no such host"
			r.Changed = i == dropAt
		}

		internet = append(internet, r)
	}

	workNet := make([]CheckRun, 0, workNetRuns)

	for i := range workNetRuns {
		workNet = append(workNet, CheckRun{ID: int64(6005 - i), At: now - 19 - int64(i)*70, State: "down",
			Output: "dial tcp 10.0.0.12:443: i/o timeout", Changed: i == workNetRuns-1})
	}

	return map[string][]CheckRun{"internet": internet, "work-net": workNet}
}

// fixturePage is the refs of g below before, capped, and g's total.
func fixturePage(g RecordIn, before string) *RecordPage {
	page := &RecordPage{Refs: []RecordRef{}, Total: g.Total}

	for _, ref := range g.Refs {
		if len(page.Refs) < previewRecordInLimit && (before == "" || refBelow(ref.ID, before)) {
			page.Refs = append(page.Refs, ref)
		}
	}

	return page
}

const (
	previewRecordInLimit  = 50
	previewTableRowsLimit = 10
)

// refBelow is whether id is a smaller number than before; false when either is no number.
func refBelow(id, before string) bool {
	a, errA := strconv.ParseInt(id, 10, 64)
	b, errB := strconv.ParseInt(before, 10, 64)

	return errA == nil && errB == nil && a < b
}

// previewDeliveryRecord is the `delivery` record of the previewDeliveries row r, failed or cancelled.
func previewDeliveryRecord(r *DeliveryRow, _ int64) *RecordView {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }

	conversation := jsontext.Value("null")
	if r.Conversation != "" {
		conversation = str(r.Conversation)
	}

	task := "DEMO-101"
	if r.Cause != nil && r.Cause.Task != "" {
		task = r.Cause.Task
	}

	item := RecordField{Name: "item", Type: "INTEGER", Value: num(r.Item)}
	if r.Item != 0 {
		item.Ref = &RecordRef{Table: "item", Column: "id", ID: strconv.FormatInt(r.Item, 10)}
	}

	fields := []RecordField{
		{Name: "id", Type: "INTEGER", Value: num(r.ID)},
		{Name: "at", Type: "INTEGER", Value: num(r.At)},
		{Name: "channel", Type: "TEXT", Value: str(r.Channel)},
		{Name: "recipient", Type: "TEXT", Value: str(r.Recipient)},
		{Name: "sender", Type: "TEXT", Value: str(r.Sender)},
		{Name: "body", Type: "TEXT", Value: str(r.Body)},
		{Name: "transport", Type: "TEXT", Value: str(r.Transport)},
		{Name: "conversation", Type: "TEXT", Value: conversation},
		{Name: "attempts", Type: "INTEGER", Value: num(int64(r.Attempts))},
		{Name: "kind", Type: "TEXT", Value: str(r.Kind)},
		item,
		{Name: "task", Type: "TEXT", Value: str(task), Ref: &RecordRef{Table: "task", Column: "key", ID: task}},
	}

	switch r.State {
	case "failed":
		fields = append(fields,
			RecordField{Name: "reason", Type: "TEXT", Value: str(r.Reason)},
			RecordField{Name: "last_error", Type: "TEXT", Value: str("no session for " + r.Recipient)})
	case "cancelled":
		fields = append(fields,
			RecordField{Name: "closed_by", Type: "TEXT", Value: str(r.ClosedBy)},
			RecordField{Name: "reason", Type: "TEXT", Value: str(r.Reason)})
	}

	return &RecordView{Table: "delivery", ID: strconv.FormatInt(r.ID, 10), Owner: "bus", Fields: fields, In: []RecordIn{}}
}

// previewMR is the fixture MR that has a record.
const previewMR = "https://gitlab.example/acme/pictures/-/merge_requests/7"

// previewRecords are delivery 1 of previewDeliveries, its first failed and cancelled rows, the cause event 4021 of delivery 1, MR previewMR and the fixture calls.
func previewRecords(now int64) map[string]*RecordView {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }
	ref := func(table, column, id string) *RecordRef { return &RecordRef{Table: table, Column: column, ID: id} }
	in := func(table, column, id string) RecordIn {
		return RecordIn{Table: table, Column: column, Total: 1, Refs: []RecordRef{*ref(table, column, id)}}
	}
	at := now - 10*60

	delivery := &RecordView{Table: "delivery", ID: "1", Owner: "bus", Fields: []RecordField{
		{Name: "id", Type: "INTEGER", Value: num(1)},
		{Name: "at", Type: "INTEGER", Value: num(at)},
		{Name: "channel", Type: "TEXT", Value: str("run")},
		{Name: "recipient", Type: "TEXT", Value: str("area:steward:11")},
		{Name: "sender", Type: "TEXT", Value: str("foreman")},
		{Name: "body", Type: "TEXT", Value: str("DEMO-100: message needs a look (case 1)")},
		{Name: "taken_by_run", Type: "INTEGER", Value: num(11), Ref: ref("area_run", "id", "11")},
		{Name: "transport", Type: "TEXT", Value: str("queued")},
		{Name: "conversation", Type: "TEXT", Value: jsontext.Value("null")},
		{Name: "attempts", Type: "INTEGER", Value: num(3)},
		{Name: "cause_event", Type: "INTEGER", Value: num(4021), Ref: ref("event", "seq", "4021")},
		{Name: "kind", Type: "TEXT", Value: str("message")},
		{Name: "reply_to", Type: "INTEGER", Value: num(0)},
		{Name: "item", Type: "INTEGER", Value: num(63), Ref: ref("item", "id", "63")},
		{Name: "task", Type: "TEXT", Value: str("DEMO-101"), Ref: ref("task", "key", "DEMO-101")},
		{Name: "payload", Type: "json", Value: jsontext.Value(`{"job":"ci-watch","exit":1}`)},
		{Name: "blocks", Type: "json", Value: jsontext.Value(`{"text":{"markdown":"DEMO-100: message needs a look (case 1)"},"question":{"text":"Retry the pipeline?","options":["retry","skip"]}}`)},
		{Name: "expects", Type: "TEXT", Value: str("answer")},
		{Name: "about_run", Type: "INTEGER", Value: num(11), Ref: ref("area_run", "id", "11")},
		{Name: "last_error", Type: "TEXT", Value: str("no session for area:steward:11")},
		{Name: "not_before", Type: "INTEGER", Value: num(at + 60)},
		{Name: "timeout_at", Type: "INTEGER", Value: num(now + 3600)},
	}, In: []RecordIn{in("delivery", "reply_to", "5")}}

	event := &RecordView{Table: "event", ID: "4021", Owner: "events", Fields: []RecordField{
		{Name: "seq", Type: "INTEGER", Value: num(4021)},
		{Name: "at", Type: "INTEGER", Value: num(at - 5)},
		{Name: "kind", Type: "TEXT", Value: str("job.failed")},
		{Name: "actor", Type: "TEXT", Value: str("patrol")},
		{Name: "text", Type: "TEXT", Value: str("ci-watch exited 1")},
		{Name: "item", Type: "INTEGER", Value: num(63), Ref: ref("item", "id", "63")},
		{Name: "step", Type: "INTEGER", Value: num(0)},
		{Name: "task", Type: "TEXT", Value: str("DEMO-101"), Ref: ref("task", "key", "DEMO-101")},
		{Name: "session", Type: "TEXT", Value: str("")},
		{Name: "payload", Type: "json", Value: jsontext.Value(`{"job":"ci-watch","exit":1,"output":"pipeline 812 failed"}`)},
	}, In: []RecordIn{in("delivery", "cause_event", "1"), in("subscription", "seq", "12")}}

	mr := &RecordView{Table: "mr", ID: previewMR, Owner: "gitlab", Fields: []RecordField{
		{Name: "url", Type: "TEXT", Value: str(previewMR)},
		{Name: "state", Type: "TEXT", Value: str("opened")},
		{Name: "sha", Type: "TEXT", Value: str("3f9c2a7d41b85e06c9a1f4d2b7e8305a6c1d9e42")},
		{Name: "pipeline", Type: "TEXT", Value: str("success")},
		{Name: "pipeline_id", Type: "INTEGER", Value: num(812)},
		{Name: "merge_status", Type: "TEXT", Value: str("mergeable")},
		{Name: "approved_by", Type: "json", Value: jsontext.Value(`["reviewer"]`)},
		{Name: "todo", Type: "json", Value: jsontext.Value(`["Answer the thread on pictures/retry.go: the retry budget is read on every attempt, so a config reload changes it in the middle of a poster's retries."]`)},
		{Name: "unapproved", Type: "json", Value: jsontext.Value(`[]`)},
	}, In: []RecordIn{}}

	recs := map[string]*RecordView{recordKey("delivery", "1"): delivery, recordKey("event", "4021"): event,
		recordKey("mr", previewMR): mr}
	addCallRecords(recs, previewCalls(now).Entries)
	addQueryRecords(recs, now)

	deliveries := previewDeliveries(now)
	for _, state := range []string{"failed", "cancelled"} {
		for i := range deliveries {
			if deliveries[i].Source == "delivery" && deliveries[i].State == state {
				recs[recordKey("delivery", strconv.FormatInt(deliveries[i].ID, 10))] = previewDeliveryRecord(&deliveries[i], now)

				break
			}
		}
	}

	for _, runs := range previewJobRuns(now) {
		for i := range runs {
			id := strconv.FormatInt(runs[i].ID, 10)
			recs[recordKey("job_run", id)] = previewJobRunRecord(&runs[i])
		}
	}

	rows := previewSubscriptions(now)
	for i := range rows {
		recs[recordKey("subscription", strconv.FormatInt(rows[i].ID, 10))] = previewSubscriptionRecord(&rows[i])
	}

	return recs
}

// previewCallQuery is the query of the fixture `patrol db` call.
const previewCallQuery = 21

// addQueryRecords adds the db_query rows the fixture queries block and call link to.
func addQueryRecords(recs map[string]*RecordView, now int64) {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }

	const task, chat = "DEMO-101", "chat-1"

	for _, q := range []struct {
		id, ago               int64
		target, session, task string
		status                string
		call                  int64
	}{
		{23, 8, "pictures", chat, "", "running", 0},
		{22, 40, "orders", task, task, "running", 0},
		{previewCallQuery, 14 * 60, "orders", task, task, "ok", 76},
		{20, 3600, "pictures", "rollout:pictures:stage:v1.2.3", "", "error", 0},
		{19, 2 * 3600, "orders", chat, "", "timeout", 0},
		{18, 3 * 3600, "orders", task, task, "cancelled", 0},
		{17, 4 * 3600, "pictures", "", "", "refused", 0},
		{16, 86400, "orders", chat, "", "lost", 0},
	} {
		field := func(name, table, column, value string, v jsontext.Value) RecordField {
			f := RecordField{Name: name, Type: "TEXT", Value: v}
			if value != "" {
				f.Ref = &RecordRef{Table: table, Column: column, ID: value}
			}

			return f
		}

		call := RecordField{Name: "call_id", Type: "INTEGER", Value: jsontext.Value("null")}
		if q.call != 0 {
			id := strconv.FormatInt(q.call, 10)
			call = RecordField{Name: "call_id", Type: "INTEGER", Value: num(q.call), Ref: &RecordRef{Table: "call", Column: "id", ID: id}}
		}

		id := strconv.FormatInt(q.id, 10)
		recs[recordKey("db_query", id)] = &RecordView{Table: "db_query", ID: id, Owner: "store", Fields: []RecordField{
			{Name: "id", Type: "INTEGER", Value: num(q.id)},
			{Name: "target", Type: "TEXT", Value: str(q.target)},
			field("session", "session", "name", q.session, str(q.session)),
			field("task", "task", "key", q.task, str(q.task)),
			call,
			{Name: "sql", Type: "TEXT", Value: str("SELECT id, status, created_at FROM orders ORDER BY created_at DESC LIMIT 50")},
			{Name: "at", Type: "INTEGER", Value: num(now - q.ago)},
			{Name: "status", Type: "TEXT", Value: str(q.status)},
		}, In: []RecordIn{}}
	}
}

// previewSubscriptionRecord is the subscription row of a fixture subscription.
func previewSubscriptionRecord(r *SubscriptionRow) *RecordView {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }
	flag := func(b bool) jsontext.Value { return num(map[bool]int64{false: 0, true: 1}[b]) }

	match := jsontext.Value("{}")

	if len(r.Match) > 0 {
		if b, err := json.Marshal(r.Match); err == nil {
			match = b
		}
	}

	var delay int64

	if d, err := time.ParseDuration(r.Delay); err == nil {
		delay = int64(d / time.Second)
	}

	item := RecordField{Name: "item", Type: "INTEGER", Value: num(r.Item)}
	if r.Item != 0 {
		item.Ref = &RecordRef{Table: "item", Column: "id", ID: strconv.FormatInt(r.Item, 10)}
	}

	task := RecordField{Name: "task", Type: "TEXT", Value: str(r.Task)}
	if r.Task != "" {
		task.Ref = &RecordRef{Table: "task", Column: "key", ID: r.Task}
	}

	return &RecordView{Table: "subscription", ID: strconv.FormatInt(r.ID, 10), Owner: "bus", Fields: []RecordField{
		{Name: "id", Type: "INTEGER", Value: num(r.ID)},
		{Name: "subscriber", Type: "TEXT", Value: str(r.Subscriber)},
		{Name: "kind", Type: "TEXT", Value: str(r.Kind)},
		item,
		task,
		{Name: "match", Type: "json", Value: match},
		{Name: "delay", Type: "INTEGER", Value: num(delay)},
		{Name: "at", Type: "INTEGER", Value: num(r.At)},
		{Name: "text", Type: "TEXT", Value: str(r.Text)},
		{Name: "standing", Type: "INTEGER", Value: flag(r.Standing)},
		{Name: "seq", Type: "INTEGER", Value: num(0)},
		{Name: "state", Type: "TEXT", Value: str(r.State)},
		{Name: "due", Type: "INTEGER", Value: num(r.Due)},
		{Name: "created", Type: "INTEGER", Value: num(r.Created)},
		{Name: "fingerprint", Type: "TEXT", Value: str("")},
		{Name: "fixed", Type: "INTEGER", Value: flag(r.Fixed)},
		{Name: "closed_at", Type: "INTEGER", Value: num(r.ClosedAt)},
		{Name: "reason", Type: "TEXT", Value: str(r.Reason)},
		{Name: "fired_count", Type: "INTEGER", Value: num(r.FiredCount)},
		{Name: "last_fired_at", Type: "INTEGER", Value: num(r.LastFiredAt)},
		{Name: "failures", Type: "INTEGER", Value: num(int64(r.Failures))},
		{Name: "expires_at", Type: "INTEGER", Value: num(r.ExpiresAt)},
	}, In: []RecordIn{}}
}

// eventRecord is the `event` record of e, its item and task as refs.
func eventRecord(e *journal.Event) *RecordView {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }

	payload := jsontext.Value("{}")
	if len(e.Payload) > 0 {
		payload = e.Payload
	}

	item := RecordField{Name: "item", Type: "INTEGER", Value: num(e.Item)}
	if e.Item != 0 {
		item.Ref = &RecordRef{Table: "item", Column: "id", ID: strconv.FormatInt(e.Item, 10)}
	}

	task := RecordField{Name: "task", Type: "TEXT", Value: str(e.Task)}
	if e.Task != "" {
		task.Ref = &RecordRef{Table: "task", Column: "key", ID: e.Task}
	}

	return &RecordView{Table: "event", ID: strconv.FormatInt(e.Seq, 10), Owner: "events", Fields: []RecordField{
		{Name: "seq", Type: "INTEGER", Value: num(e.Seq)},
		{Name: "at", Type: "INTEGER", Value: num(e.At)},
		{Name: "kind", Type: "TEXT", Value: str(e.Kind)},
		{Name: "actor", Type: "TEXT", Value: str(e.Actor)},
		{Name: "text", Type: "TEXT", Value: str(e.Text)},
		item,
		{Name: "step", Type: "INTEGER", Value: num(e.Step)},
		task,
		{Name: "session", Type: "TEXT", Value: str(e.Session)},
		{Name: "payload", Type: "json", Value: payload},
	}, In: []RecordIn{}}
}

// previewItemKinds is the kind of each item previewEvents names.
func previewItemKinds() map[int64]string {
	return map[int64]string{
		63: "part", 201: "part", 202: "part", 203: "part", 207: "part",
		90: "issue", 94: "issue", 97: "issue", 101: "issue",
		7: "review",
	}
}

// previewEvents are 120 events oldest first, seq 3902 to 4021, the last the cause of delivery 1; the failing job's carry deliveries.
func previewEvents(now int64) []journal.Event {
	const (
		count   = 120
		lastSeq = 4021
		cycle   = 16
	)

	steps := [cycle]journal.Event{
		{Kind: "item.state", Actor: "foreman", Item: 201, Task: "DEMO-101", Payload: json.RawMessage(`{"from":"coding","to":"checks"}`)},
		{Kind: journal.SessionBusy, Actor: "coder", Session: "item:203:coder:1", Item: 203, Task: "DEMO-101", Payload: json.RawMessage(`{"model":"sonnet"}`)},
		{Kind: journal.CallAllowed, Actor: "coder", Session: "item:203:coder:1", Item: 203, Task: "DEMO-101", Text: "git status --short", Payload: json.RawMessage(`{"call":77}`)},
		{Kind: journal.CallPassed, Actor: "coder", Session: "item:203:coder:1", Item: 203, Task: "DEMO-101", Text: "make check", Payload: json.RawMessage(`{"call":78}`)},
		{Kind: journal.SessionIdle, Actor: "coder", Session: "item:203:coder:1", Item: 203, Task: "DEMO-101", Payload: json.RawMessage(`{"model":"sonnet"}`)},
		{Kind: journal.SayQueued, Actor: "foreman", Session: "DEMO-102", Task: "DEMO-102", Text: "!8 pictures is behind main", Payload: json.RawMessage(`{"to":"DEMO-102"}`)},
		{Kind: journal.SayDelivered, Actor: "foreman", Session: "DEMO-102", Task: "DEMO-102", Text: "!8 pictures is behind main", Payload: json.RawMessage(`{"to":"DEMO-102"}`)},
		{Kind: "job.failed", Actor: "patrol", Item: 63, Task: "DEMO-101", Text: "ci-watch exited 1",
			Payload: json.RawMessage(`{"job":"ci-watch","exit":1,"output":"pipeline 812 failed"}`)},
		{Kind: "item.filed", Actor: "user", Item: 101, Text: "Header nav should follow the hand", Payload: json.RawMessage(`{"category":"friction"}`)},
		{Kind: "item.comment", Actor: "user", Item: 97, Text: "Keep the holder only while the issue is open", Payload: json.RawMessage(`{"author":"user"}`)},
		{Kind: "feature.state", Actor: "patrol", Text: "ready"},
		{Kind: "item.review", Actor: "inspector", Item: 7, Text: "2 findings for the user's pick", Payload: json.RawMessage(`{"level":"review","findings":2}`)},
		{Kind: journal.CallDenied, Actor: "reviewer", Session: "item:202:reviewer:1", Item: 202, Task: "DEMO-102", Text: "git push origin main", Payload: json.RawMessage(`{"call":79}`)},
		{Kind: journal.SessionRunning, Actor: "steward", Session: "area:steward:11", Item: 94, Payload: json.RawMessage(`{"model":"opus"}`)},
		{Kind: "item.mr", Actor: "patrol", Item: 202, Task: "DEMO-102", Text: "!8 pictures: followed the GitLab rebase", Payload: json.RawMessage(`{"mr":8}`)},
		{Kind: journal.SayRead, Actor: "foreman", Session: "DEMO-101", Task: "DEMO-101", Text: "!7 pictures has 2 new threads", Payload: json.RawMessage(`{"to":"DEMO-101"}`)},
	}
	named := []string{"tasks", "reviews", "bus", "store"}

	events := make([]journal.Event, count)

	for i := range events {
		e := steps[i%cycle]
		e.Seq = lastSeq - int64(count-1-i)
		e.At = now - 605 - int64(count-1-i)*180

		switch e.Kind {
		case "feature.state":
			e.Payload = journal.JSON(map[string]string{"feature": named[i/cycle%len(named)], "state": "ready"})
		case "job.failed":
			e.Deliveries = []journal.Delivery{
				{Recipient: "area:steward:11", Channel: "run", Transport: "queued", Attempts: 3},
				{Recipient: "area:foreman:7", Channel: "run", Transport: "read", Attempts: 1},
			}
		case journal.SayQueued:
			e.Deliveries = []journal.Delivery{{Recipient: "DEMO-102", Channel: "session", Transport: "delivered", Attempts: 1}}
		case "item.review":
			e.Deliveries = []journal.Delivery{{Recipient: "user", Channel: "run", Transport: "queued", Conversation: "open"}}
		}

		events[i] = e
	}

	return events
}

// previewJobRunRecord is the job_run row of a fixture run.
func previewJobRunRecord(r *jobrun.Run) *RecordView {
	num := func(v int64) jsontext.Value { return jsontext.Value(strconv.FormatInt(v, 10)) }
	str := func(v string) jsontext.Value { return jsontext.Value(strconv.Quote(v)) }

	status := jobrun.StatusDone

	switch {
	case r.Exit == jobrun.ExitLost:
		status = jobrun.StatusLost
	case r.Exit != 0:
		status = jobrun.StatusFailed
	}

	return &RecordView{Table: "job_run", ID: strconv.FormatInt(r.ID, 10), Owner: "jobs", Fields: []RecordField{
		{Name: "id", Type: "INTEGER", Value: num(r.ID)},
		{Name: "job", Type: "TEXT", Value: str(r.Job)},
		{Name: "owner", Type: "TEXT", Value: str(r.Owner)},
		{Name: "started", Type: "INTEGER", Value: num(r.Started)},
		{Name: "ended", Type: "INTEGER", Value: num(r.Ended)},
		{Name: "took", Type: "INTEGER", Value: num(r.Ended - r.Started)},
		{Name: "status", Type: "TEXT", Value: str(status)},
		{Name: "error", Type: "TEXT", Value: str(r.Error)},
		{Name: "exit", Type: "INTEGER", Value: num(int64(max(r.Exit, 0)))},
		{Name: "output", Type: "TEXT", Value: str(r.Output)},
	}, In: []RecordIn{}}
}

// previewJobRuns are the fixture runs, newest first, by job: 25 of the failing backup job and 3 of a failing agent script.
func previewJobRuns(now int64) map[string][]jobrun.Run {
	backup := make([]jobrun.Run, 0, 25)

	for i := range 25 {
		started := now - int64(i+1)*3600
		r := jobrun.Run{ID: int64(1025 - i), Job: "backup", Owner: "patrol", Started: started, Ended: started + 4}

		switch {
		case i%5 == 1:
			r.Exit, r.Error, r.Output = 1, "backup: no space left on device", "copy patrol.db: write: no space left on device"
		case i%7 == 3:
			r.Exit, r.Error = jobrun.ExitLost, "patrol restarted while the job ran"
		}

		backup = append(backup, r)
	}

	vuln := make([]jobrun.Run, 0, 3)

	for i := range 3 {
		started := now - int64(i+1)*6*3600
		vuln = append(vuln, jobrun.Run{ID: int64(2003 - i), Job: "security/govulncheck", Owner: "guard", Started: started, Ended: started + 2, Exit: 3,
			Output: "GO-2025-0001: vulnerable module in app/go.mod\nGO-2025-0002: vulnerable module in app/go.mod"})
	}

	return map[string][]jobrun.Run{"backup": backup, "security/govulncheck": vuln}
}

// Tables answers the Tables source from the dumped list, else the fixture tables.
func (d *previewDesk) Tables(context.Context) ([]TableInfo, error) {
	if len(d.tables) > 0 {
		return slices.Clone(d.tables), nil
	}

	return previewTables(), nil
}

// TableRows answers the first page from the dump, else from the fixture rows below before.
func (d *previewDesk) TableRows(_ context.Context, table, before string) (*TablePage, error) {
	if p, ok := d.tablePages[table]; ok && before == "" {
		return p, nil
	}

	rows, ok := previewTableRows()[table]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoRecord, table)
	}

	page := &TablePage{Rows: []TableRow{}, Total: len(rows)}

	for _, row := range rows {
		if len(page.Rows) < previewTableRowsLimit && (before == "" || refBelow(row.ID, before)) {
			page.Rows = append(page.Rows, row)
		}
	}

	return page, nil
}

// previewTables are fixture tables with their owners, and one that no feature owns.
func previewTables() []TableInfo {
	rows := previewTableRows()
	info := func(table, owner string, bytes int64) TableInfo {
		return TableInfo{Table: table, Owner: owner, Rows: int64(len(rows[table])), Bytes: bytes}
	}

	return []TableInfo{
		info("call", "store", 96<<10), info("delivery", "bus", 480<<10), info("event", "events", 2<<20),
		info("scratch_notes", "", 8<<10),
	}
}

// previewTableRows are the rows of each fixture table, newest first, pointing at the fixture records.
func previewTableRows() map[string][]TableRow {
	ref := func(table, column, id string) RecordRef { return RecordRef{Table: table, Column: column, ID: id} }
	rows := func(newest, count int, refs func(id string) []RecordRef) []TableRow {
		out := make([]TableRow, 0, count)

		for id := newest; id > newest-count; id-- {
			s := strconv.Itoa(id)
			out = append(out, TableRow{ID: s, Refs: refs(s)})
		}

		return out
	}

	return map[string][]TableRow{
		"call": rows(77, 77, func(string) []RecordRef { return []RecordRef{ref("session", "name", "item:203:coder:1")} }),
		"delivery": rows(60, 60, func(string) []RecordRef {
			return []RecordRef{ref("event", "seq", "4021"), ref("item", "id", "63"), ref("task", "key", "DEMO-101")}
		}),
		"event":         rows(4021, 3, func(string) []RecordRef { return []RecordRef{ref("item", "id", "63")} }),
		"scratch_notes": rows(2, 2, func(string) []RecordRef { return []RecordRef{} }),
	}
}

// The names of the before, after and variant shots of a designer step, beside the numbered images.
const (
	beforeShot = "before-view.png"
	afterShot  = "after-view.png"
	variantA   = "variant-a-view.png"
	variantB   = "variant-b-view.png"
	variantC   = "variant-c-view.png"
)

// gridShots are the mockup shots of two views at two widths.
func gridShots() []string {
	return []string{
		"before-issues-1280.png", "variant-a-issues-1280.png", "variant-b-issues-1280.png", "variant-c-issues-1280.png",
		"before-issues-390.png", "variant-a-issues-390.png", "variant-b-issues-390.png", "variant-c-issues-390.png",
		"before-issue-390.png", "variant-a-issue-390.png",
	}
}

func shotPNG(c color.RGBA, width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))

	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{c.R, c.G, c.B - uint8(x/8), 0xff})
		}
	}

	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return nil
	}

	return b.Bytes()
}

// keepFile leaves path holding data; the rename keeps a parallel reader from seeing part of it.
func keepFile(path string, data []byte) bool {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return true
	}

	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return false
	}

	_, err = f.Write(data)
	if errors.Join(err, f.Close()) == nil && os.Rename(f.Name(), path) == nil {
		return true
	}

	_ = os.Remove(f.Name())

	return false
}

// previewAttachments writes issue 91's fixture screenshots and doc to the one temp dir every call reuses.
func previewAttachments() (images, docs []string) {
	dir := filepath.Join(os.TempDir(), "patrol-preview-fixtures")
	if os.MkdirAll(dir, 0o700) != nil {
		return nil, nil
	}

	colors := []color.RGBA{{0x2f, 0x6f, 0xd0, 0xff}, {0x2e, 0x9e, 0x5b, 0xff}, {0xc8, 0x4b, 0x3c, 0xff}}
	shots := make([][]byte, len(colors))

	for i, c := range colors {
		shots[i] = shotPNG(c, 1200, 800)
		if path := filepath.Join(dir, fmt.Sprintf("%d.png", i+1)); keepFile(path, shots[i]) {
			images = append(images, path)
		}
	}

	for i, name := range []string{beforeShot, afterShot} {
		keepFile(filepath.Join(dir, name), shots[i])
	}

	for i, name := range []string{variantA, variantB, variantC} {
		keepFile(filepath.Join(dir, name), shots[i])
	}

	for i, name := range gridShots() {
		width, height := 1200, 800
		if strings.HasSuffix(name, "-390.png") {
			width, height = 390, 844
		}

		keepFile(filepath.Join(dir, name), shotPNG(colors[i%len(colors)], width, height))
	}

	doc := filepath.Join(dir, "d1.md")
	if keepFile(doc, []byte("# Design run\n\n- the **panel** overflows at 430px\n- `Cmd` height differs\n")) {
		docs = append(docs, doc)
	}

	return images, docs
}

func can(names ...Can) map[Can]bool {
	m := make(map[Can]bool, len(names))
	for _, n := range names {
		m[n] = true
	}

	return m
}

// Preview is a fixture board with every state the page draws and a desk behind it, for a page that needs no patrol;
// areas are the agents of the registry patrol runs.
func Preview(tb *roles.Table, man *features.Manifest, areas area.Areas) (func() Dashboard, Desk) {
	const mr = "https://gitlab.example/acme/pictures/-/merge_requests/"

	now := PreviewNow()

	images, docs := previewAttachments()

	issues, history := previewIssueSet(images, docs)
	reviews := previewReviewCards(now)
	maps.Copy(history, previewPartDocs(now))
	maps.Copy(history, previewReviewDocs(now))

	instructions := previewInstructions(mr, now)
	groups := previewGroups(now)

	sessions := previewSessions()

	board := Dashboard{
		State: "running", Tone: "work", Step: "jira", Last: "jira: 12 issues", Version: "preview", BuiltAt: now - 5*86400 - 43200,
		Ahead: []AheadCommit{{SHA: "2f70f08a1c4e9b3d5f6071829384756a0b1c2d3e", Subject: "Run a steward issue through one pipeline agent"}}, Reload: &PendingReload{Since: now - 600, Issue: 95, Critical: true}, At: "12:00:00", Next: "12:00:30", ContextSave: 60, Shell: "zsh", Focus: "task/DEMO-101",
		Deputy:       previewDeputy(now),
		Instructions: instructions, Repos: []string{"patrol", "group/gateway", "group/lesson", "group/pictures"}, Areas: previewAreas(now, areas), Registry: tracker.Reg(),
		Security: previewSecurity(now), Leaders: previewLeaders(now, issues, reviews), Tasks: previewTasks(now),
		Rules: []RuleRow{{ID: 1, Authors: []string{"alice"}, Repos: []string{}, Level: "comment", Created: now - 86400, Matched: 1},
			{ID: 2, Authors: []string{"alice"}, Repos: []string{"group/lesson"}, Level: "approve", Created: now - 3600, OverriddenBy: 1}},
		Moves:     append(append(previewMoves(now), previewSwitchMove(now)), previewCardMoves(now)...),
		Proposals: slices.Concat(previewRecommended(now), []Proposal{previewSwitch(man, now)}, previewConfigs(now), previewCards(now)),
		InstructionUse: []InstructionUse{previewUse("mechanic", 2048, true), previewUse("steward", 160, false),
			previewUse("editor", 410, false), previewUse("reviewer", 120, false), previewUse("inspector", 60, false),
			previewUse("foreman", 0, false), previewUse("planner", 0, false), previewUse("deputy", 200, false)},
		InstructionTargets: previewTargets(),
		Alerts: []Alert{{ID: "gitlab", Text: "gitlab: 502 from the API", Ts: now - 60}, {Text: "cmux is not reachable"},
			{ID: "usage:work", Text: "usage: work account: work five_hour 91%; nothing new starts by itself", Ts: now - 300, Notice: true}},
		Causes: previewCauses(man, now), Errors: previewErrors(now), MechanicRun: previewRun(now),
		Checks: previewChecks(now), Features: previewFeatures(tb, man, now), Accounts: previewAccounts(now),
		Jobs: previewJobs(man, now), OtherJobs: previewOtherJobs(man, now),
		Mail: []MailRow{{At: now - 15, To: "DEMO-101", Kind: "planner", Task: "DEMO-101",
			Text: "DEMO-101: !7 pictures CI passed; deploy: stage v1.2.3 started"}},
		Ended: []EndedRow{{Name: "item:203:coder:1", Kind: "step", Task: "DEMO-101", Item: "part", At: now - 40},
			{Name: "area:steward:11", Kind: "step", At: now - 300}, {Name: "item:96:coder:1", Kind: "step", Item: "issue", At: now - 900}},
		Talk:   previewTalk(now),
		Groups: groups, OpenEpics: previewOpenEpics(), TaskQueue: previewQueue(now),
		Chats: []ChatRow{
			{Name: "chat-1", Title: "Why does the stage queue lag"},
			{Name: "chat-3", Title: "Draft the rollout note"},
			{Name: "chat-2", Title: "Parked idea", Parked: true, Act: &Act{Cmd: "resume", State: "running"}},
		},
		Research: []ResearchRow{
			{Slug: "queue-lag", Title: "Why the stage queue lags", At: now - 3600, Files: []string{"report.md", "notes-consumer.md"},
				Can: can(CanContinue, CanFresh)},
			{Slug: "retry-policy", Title: "Retry policy of the poster client", At: now - 3*86400, Files: []string{"report.md"}, Can: can(CanFresh)},
		},
		Sessions: sessions,
		MRs: []MRRow{
			{Name: "!7 pictures", URL: mr + "7", Title: "Retry the poster on a timeout", Key: "DEMO-101", Repo: "group/pictures", Badge: "ready", Tone: "done", PipelineURL: mr + "7/pipelines", SHA: "0123456789abcdef0123456789abcdef01234567",
				Approvals: 1, NextTag: "v1.4.3", NextMinor: "v1.5.0", ReviewerPick: []string{"ann", "bob", "carol"}, Can: can("stage", "merge", "tags", "draft", "reviewers")},
			{Name: "!25 posters", URL: "https://gitlab.example/acme/posters/-/merge_requests/25", Title: "Draft: Poster retry", Key: "DEMO-101", Repo: "group/posters", Badge: "CI running", Tone: "work", Part: &tracker.MRPart{ID: 202, Step: tracker.StepCode}, SHA: "3123456789abcdef0123456789abcdef01234567", Threads: 1, CIRunning: true,
				Draft: true, Reviewers: []string{"ann", "bob"}, ReviewerPick: []string{"ann", "bob", "carol"}, Can: can("draft", "reviewers")},
			{Name: "!8 pictures", URL: mr + "8", Title: "Draft: split the lesson", Key: "DEMO-101", Repo: "group/pictures", Badge: "2 threads", Tone: "work", Part: &tracker.MRPart{ID: 205, Step: tracker.StepMerged}, SHA: "1123456789abcdef0123456789abcdef01234567", Threads: 2, Behind: 3, Draft: true,
				CIRunning: true, Can: can("rebase"), Act: &Act{Cmd: "rebase", State: "running"}, Blocked: "no approval"},
			{Name: "!13 pictures", URL: mr + "13", Title: "Count the retries", Key: "DEMO-101", Repo: "group/pictures", Badge: "review", Tone: "work", Part: &tracker.MRPart{ID: 209, Step: tracker.StepTeamReview}, SHA: "6123456789abcdef0123456789abcdef01234567",
				Reviewers: []string{"ann"}, ReviewerPick: []string{"ann", "bob", "carol"}, Can: can("draft", "reviewers"), Blocked: "approval reset", ApprovalReset: true},
			{Name: "!12 pictures", URL: mr + "12", Title: "Describe the retry budget", Key: "DEMO-101", Repo: "group/pictures", Badge: "3 threads", Tone: "work", Part: &tracker.MRPart{ID: 206, Step: tracker.StepShip, Asks: true}, SHA: "5123456789abcdef0123456789abcdef01234567", Threads: 3, Can: can()},
			{Name: "!11 pictures", URL: mr + "11", Title: "Move the lesson types", Key: "DEMO-102", Repo: "group/pictures", Badge: "review", Tone: "work", Part: &tracker.MRPart{ID: 203, Step: tracker.StepCode, Rebase: true}, SHA: "4123456789abcdef0123456789abcdef01234567", Behind: 5, Can: can()},
			{Name: "!9 pictures", URL: mr + "9", Title: "Fix the flaky test", Key: "DEMO-103", Repo: "group/pictures", Badge: "CI failed", Tone: "fail", Part: &tracker.MRPart{ID: 204, Step: tracker.StepCode}, SHA: "2123456789abcdef0123456789abcdef01234567", Threads: 1,
				ReviewerPick: []string{"ann", "bob", "carol"}, Can: can("draft", "reviewers"), Act: &Act{Cmd: "stage", State: "failed", Error: "pipeline is not green"}},
		},
		Releases: []ReleaseRow{
			{Name: "!5 pictures", URL: mr + "5", Title: "Retry budget for posters", Key: "DEMO-101", Tag: "v1.2.1", Pipeline: "success", Stage: "success", Prod: "success", Tone: "work", Can: can()},
			{Name: "!6 pictures", URL: mr + "6", Title: "Add the poster report", Key: "DEMO-106", Tag: "v1.2.3", Next: "v1.2.4", Newer: "v1.3.0", Pipeline: "success", Stage: "deployed", Prod: "not yet", Tone: "you",
				PipelineURL: mr + "6/pipelines", Can: can("tag", "prod", "untrack"), Act: &Act{Cmd: "prod", State: "queued"}},
			{Name: "!4 posters", URL: "https://gitlab.example/acme/posters/-/merge_requests/4", Title: "Ship the export", Tag: "v0.9.0", Pipeline: "success", Stage: "failed", Prod: "", Tone: "fail", Can: can()},
			{Name: "!3 ui", URL: "https://gitlab.example/acme/ui/-/merge_requests/3", Title: "Theme tweak", Tag: "v0.4.1", Pipeline: "running", Stage: "deploying", Prod: "", Tone: "work", Can: can()},
		},
		Rollouts: []RolloutRow{
			{ID: 1, Service: "pictures", Env: "stage", Ref: "v1.2.3", Status: "running", Tone: "work", JobURL: mr + "6/jobs/1", MRURL: mr + "6", Key: "DEMO-106", Ts: previewAgo("4m"),
				Checks: []CheckChip{{Name: "pods", Mark: "✓", Tone: "done"}, {Name: "logs", Mark: "…", Tone: "work"}, {Name: "metrics", Mark: "✗", Tone: "fail", Text: "error rate 4x"}, {Name: "6h", Tone: "idle", Due: now + 6*3600}, {Name: "24h", Mark: "", Tone: "idle"}, {Name: "db", Mark: "!", Tone: "fail", Text: "check errored"}, {Name: "cache", Mark: "–", Tone: "idle"}},
				Can:    can("now", "stop", "shell", "extend", "cancel"), Act: &Act{Cmd: "rollout-now", State: "running"}},
			{ID: 7, Service: "pictures", Env: "stage", Ref: "v1.2.4", Status: "choosing", Tone: "you", MRURL: mr + "6", MRs: []string{mr + "6"}, Key: "DEMO-106", Ts: previewAgo("2m"),
				Offer: []string{"0m", "30m", "1h", "4h", "12h", "24h"}, Pick: []string{"0m", "30m"}, Can: can("run", "skip", "cancel")},
			{ID: 6, Service: "posters", Env: "stage", Ref: "v2.0.1", Status: "stopped", Tone: "fail", Ts: previewAgo("9m"), Verdict: "error rate 4x", Can: can("delete")},
			{ID: 3, Service: "pictures", Env: "stage", Ref: "v1.2.1", Status: "done", Tone: "idle", MRURL: mr + "5", Key: "DEMO-101", Ts: previewAgo("3d"), Can: can()},
			{ID: 4, Service: "pictures", Env: "prod", Ref: "v1.2.1", Status: "done", Tone: "idle", MRURL: mr + "5", Key: "DEMO-101", Ts: previewAgo("2d"), Can: can()},
			{ID: 8, Service: "pictures", Env: "prod", Ref: "v1.2.1", Status: "done", Tone: "fail", MRURL: mr + "5", Key: "DEMO-101", Ts: previewAgo("1d"),
				Verdict: "error rate 3x after the deploy: 3/3 pods ready with no restarts, p95 went from 120ms to 410ms, " +
					"POST /pictures answers 500 on 4% of requests, 212 ERROR lines say the poster client timed out, " +
					"consumer lag is flat and the migration Job completed",
				Checks: []CheckChip{
					{Name: "pods", Mark: "✓", Tone: "done", Text: "all pods are ready", Report: "- **pods**: 3/3 ready, image tag v1.2.1\n" +
						"- **logs**: no new WARN or ERROR group"},
					{Name: "metrics", Mark: "✗", Tone: "fail", Text: "error rate 3x", Report: "- **error rate**: 4% on POST /pictures, 1.3% before\n" +
						"- **p95**: 410ms, 120ms before\n- **ERROR**: poster client timeout, 212 lines"},
				}, Can: can("delete", CanContinue, CanFresh)},
			{ID: 5, Service: "pictures", Env: "stage", Ref: "DEMO-101-retry", Status: "running", Tone: "work", MRURL: mr + "7", Key: "DEMO-101", Ts: previewAgo("1m"), Can: can()},
			{ID: 2, Service: "posters", Env: "prod", Ref: "v2.0.0", Status: "done", Tone: "done", Ts: previewAgo("2h"), Verdict: "healthy: no new errors", Checks: []CheckChip{{Name: "pods", Mark: "✓", Tone: "done"}}, Can: can("delete", CanFresh)},
		},
		Changes: []ChangeRow{{At: now - 30, Text: "!8 pictures: followed the GitLab rebase", Key: "DEMO-102", Tone: "done", Who: "patrol"},
			{At: now - 600, Text: "approved pictures!12", Tone: "done", Who: "user"},
			{At: now - 1500, Text: "stopped rollout posters stage v2.0.1", Tone: "idle", Who: "user"},
			{At: now - 3600, Text: "pruned 3 closed issues (#80, #81, #82)", Tone: "idle", Who: "patrol"},
			{At: now - 7200, Text: "pruned review lesson!21 and its worktree", Tone: "idle", Who: "patrol"},
			{At: now - 9000, Text: "asked for changes on posters!24", Tone: "you", Who: "user"},
			{At: now - 20000, Text: "swept empty card dir DEMO-7", Tone: "idle", Who: "patrol"},
			{At: now - 50000, Text: "pruned 2 finished rollouts", Tone: "idle", Who: "patrol"},
			{At: now - 200000, Text: "task purged", Key: "DEMO-99", Tone: "idle", Who: "steward"}},
		Commands: []CommandRow{
			{Target: "DEMO-103", Cmd: "start", State: "failed", Error: "no workspace", Ts: now - 60},
			{Target: "pictures!24", Cmd: "rebase", State: "failed", Error: "gitlab: 409 conflict", Ts: now - 540},
			{Cmd: "refresh", State: "running", Ts: now - 60},
			{Target: "DEMO-101", Cmd: "home", State: "running", Ts: now - 60},
		},
		Devkubes:  previewDevkubes(now),
		RepoFacts: previewRepoFacts(now),
		Plugins:   previewPlugins(),
		Disk:      previewDisk(),
		Cleanup:   previewCleanup(),
		Reset:     previewReset(),
		Awake:     previewAwake(now),
		Mac:       previewMac(now),
		Decks:     previewDecks(),
	}

	FillFeatureWork(man, &board)

	profiles, captures := previewProfiles(time.Unix(now, 0))

	desk := &previewDesk{
		profiles:      profiles,
		captures:      captures,
		instructions:  instructions,
		use:           map[string]int{},
		issues:        issues,
		cards:         previewBanterCards(&board, reviews, now),
		history:       history,
		areas:         board.Areas,
		shots:         images,
		docs:          docs,
		deliveries:    previewDeliveries(now),
		subscriptions: previewSubscriptions(now),
		records:       previewRecords(now),
		calls:         previewCalls(now),
		jobFixture:    previewJobRuns(now),
		checkFixture:  previewCheckRuns(now),
		journal:       previewEvents(now),
		itemKinds:     previewItemKinds(),
		runtime:       previewRuntime(time.Unix(now, 0)),
		plans:         previewPlans(now),
		memory:        withPlanFiles(previewMemory(), previewPlans(now)),
		keys:          []string{"DEMO-100", "DEMO-101", "DEMO-102", "DEMO-103", "DEMO-104", "DEMO-105", "DEMO-106", "DEMO-107", "DEMO-108", "DEMO-109", "DEMO-110", "DEMO-111", "DEMO-112", "DEMO-113", "DEMO-114", "DEMO-115", "DEMO-117", "DEMO-118", "NOTASK-chat-fix"},
	}

	return previewBoard(&board, desk), desk
}

// previewBoard serves board with the instructions the desk holds and the bytes they add.
func previewBoard(board *Dashboard, desk *previewDesk) func() Dashboard {
	return func() Dashboard {
		desk.mu.Lock()
		defer desk.mu.Unlock()

		b := *board
		b.Instructions = slices.Clone(desk.instructions)
		b.InstructionUse = slices.Clone(board.InstructionUse)

		for i := range b.InstructionUse {
			b.InstructionUse[i].Used += desk.use[b.InstructionUse[i].Agent]
		}

		return b
	}
}

const previewPanel = "panel"

// previewCauses are the sample site's root causes, one for each kind of verdict and each rule.
func previewCauses(man *features.Manifest, now int64) []Cause {
	none := CauseFix{Kind: "none"}

	return []Cause{
		{ID: "reload", Kind: "problem", Feature: "errors", What: "reload", Why: "the new build failed to start", Since: now - 1800, Fix: none, Journal: "reload",
			Group: "broken", Verdict: &Verdict{Kind: "broken", Source: "mechanic", Issues: []int64{812}},
			Mechanic: &MechanicTake{Seq: 20, At: now - 1700, Delivery: "answered", Run: 37, Ended: now - 1600, Result: area.ResFindings,
				Note: "The reload ran a binary that fails on a migration; patrol stays on the old build.", Broken: true,
				Outcome: area.Outcome{Issues: []int64{812}}}},
		{Kind: "check", Feature: "work-net", What: "check work-net", Why: "dial tcp: i/o timeout", Since: now - 300, Fix: CauseFix{Kind: "check", Name: "work-net"},
			Group: "fix", Verdict: &Verdict{Kind: "user", Source: "rule", Text: "fix its cause, then Run check re-tests it"},
			Items: []CauseItem{{Kind: "job", Name: "jira", Why: "jira: connection refused"}}},
		{Kind: "disk", Feature: "store", What: "lanes", Why: "6G of 5G", Fix: CauseFix{Kind: previewPanel, Name: "disk"}, Journal: "disk:lanes", Group: "fine",
			Verdict:  &Verdict{Kind: "fine", Source: "mechanic", Text: "A lane in flight holds the space; the next prune clears it.", Repeats: 2},
			Mechanic: &MechanicTake{Seq: 29, At: now - 2000, Delivery: "answered", Run: 36, Ended: now - 1900, Result: area.ResClean}},
		{Kind: "disk", Feature: "store", What: "free", Why: "29% free, below 33%", Fix: CauseFix{Kind: previewPanel, Name: "disk"}, Journal: "disk:free",
			Group: "fix", Verdict: &Verdict{Kind: "user", Source: "rule", Text: "free space on the disk; below 25% patrol starts no new work"}},
		{Kind: "delivery", Feature: "bus", What: "delivery 7 to DEMO-1", Why: "not read after 3 attempts (from foreman)", Since: now - 900,
			Fix: CauseFix{Kind: "row", Name: "delivery", ID: 7}, Group: "fix",
			Verdict: &Verdict{Kind: "user", Source: "rule", Text: "Retry queues it again, Cancel ends it"}},
		{Kind: "job", Feature: man.OwnerOfJob("sessions"), What: "Sessions", Why: "tmux: no server running", Since: now - 120,
			Fix: CauseFix{Kind: "refresh", Name: "sessions"}, Journal: "job:sessions", Group: "fine",
			Verdict: &Verdict{Kind: "fine", Source: "rule", Text: "reruns by itself in 30s",
				Action: &VerdictAction{Kind: cmdRefresh, Name: "sessions", Does: "runs the job now"}}},
		{ID: "gitlab", Kind: "problem", Feature: "errors", What: "gitlab", Why: "gitlab: 502 from the API", Since: now - 3600, Fix: none, Journal: "gitlab",
			Group: "issue", Verdict: &Verdict{Kind: "bug", Source: "mechanic", Issues: []int64{799}},
			Mechanic: &MechanicTake{Seq: 22, At: now - 3500, Delivery: "answered", Run: 38, Ended: now - 3300,
				Result: area.ResFindings, Outcome: area.Outcome{Issues: []int64{799}}}},
		{Kind: "action", Feature: "errors", What: "merge DEMO-101", Why: "merge conflict", Since: now - 700, Fix: none, Journal: "action:DEMO-101", Group: "fix",
			Verdict: &Verdict{Kind: "user", Source: "mechanic", Ask: 3, Text: "The branch conflicts with main; rebase it by hand."},
			Mechanic: &MechanicTake{Seq: 33, At: now - 650, Delivery: "answered", Run: 39, Ended: now - 600, Result: area.ResAnswer,
				Outcome: area.Outcome{Asks: []int64{3}}}},
	}
}

func previewRun(now int64) *MechanicRun {
	return &MechanicRun{ID: 41, Kind: area.KindMessage, Started: now - 95, Errors: []string{"command:session-stop"}}
}

// previewErrors are the `patrol.error` rows no cause matches.
func previewErrors(now int64) []Cause {
	// The last four name what they concern: an issue, a review, a part and a task alone.
	return []Cause{
		{Kind: "error", Feature: "errors", What: "command:session-stop", Why: "session-stop: unknown session", Since: now - 90,
			Fix: CauseFix{Kind: "none"}, Journal: "command:session-stop", Group: "pending", Verdict: &Verdict{Kind: "diagnosing"},
			Mechanic: &MechanicTake{Seq: 36, At: now - 90, Delivery: "read", Run: 41}},
		previewItemError(now, 40, "runner-land", "steward #41: land failed", 41, "issue", ""),
		previewItemError(now, 41, "runner-take", "inspector #52 take: no worktree", 52, "review", ""),
		previewItemError(now, 42, "runner-advance", "foreman #63: step failed", 63, "part", "DEMO-1"),
		previewItemError(now, 43, "runner-release", "runner: tag refused", 0, "", "DEMO-2"),
	}
}

// previewItemError is an error row waiting for the mechanic, with the item and task its event names.
func previewItemError(now, seq int64, key, why string, item int64, kind, task string) Cause {
	return Cause{Kind: "error", Feature: "errors", What: key, Why: why, Since: now - 80, Fix: CauseFix{Kind: "none"}, Journal: key,
		Group: "pending", Verdict: &Verdict{Kind: "diagnosing"}, Mechanic: &MechanicTake{Seq: seq, At: now - 80, Delivery: "queued"},
		Item: item, ItemKind: kind, Task: task}
}

// previewChecks are the sample site's checks, one that no feature needs, each last tried a few seconds apart.
func previewChecks(now int64) []CheckRow {
	rows := previewCheckRows(now)
	for i := range rows {
		rows[i].At = now - 12 - int64(i)*7
	}

	return rows
}

func previewCheckRows(now int64) []CheckRow {
	return []CheckRow{
		{Name: "internet", Type: "tcp", Target: "api.anthropic.com:443", State: "up", Since: now - 252, Every: 60,
			Features: []string{"net"}},
		{Name: "work-net", Type: "tcp", Target: "gitlab.example:443", State: "down", Since: now - 299, Every: 60,
			Features: []string{"work-net"}},
		{Name: "docker", Type: "cmd", Target: "docker info", State: "down", Since: now - 600, Every: 300},
		{Name: "claude", Type: "cmd", Target: "claude --version", State: "up", Since: now - 86400, Every: 600,
			Features: []string{"claude"}, Output: "2.1.0 (Claude Code)"},
		{Name: "unlocked", Type: "cmd", Target: "scripts/unlocked", State: "up", Since: now - 7200, Every: 30,
			Features: []string{"os"}, Output: "unlocked"},
		{Name: cmdPlugins, Type: "job", State: "down", Since: now - 900, Features: []string{cmdPlugins},
			Output: "example-rules 1.5.0 -> 1.6.0 (acme-marketplace, patrol, work); review-tools 0.4.0 -> 0.5.0 (acme-tools, work)"},
		{Name: "disk-free", Type: "job", State: "up", Since: now - 86400, Features: []string{"store"}, Output: "29% free, 290G of 1T"},
		{Name: "cpu", Type: "job", State: "up", Since: now - 3600, Features: []string{"machine"},
			Output: "P cluster 42% active, limit 95%"},
		{Name: "memory", Type: "job", State: "up", Since: now - 3600, Features: []string{"machine"},
			Output: "swap 1.7 GiB, limit 8 GiB; pressure 26%, limit 70%"},
		{Name: "thermal", Type: "job", State: "up", Since: now - 3600, Features: []string{"machine"},
			Output: "CPU 61°C, limit 95°C"},
		{Name: "usage-patrol", Type: "usage", Target: "patrol >=90%", State: "up", Since: now - 3600, Features: []string{"claude/patrol"}},
		{Name: "limit-patrol", Type: "usage", Target: "patrol rejected", State: "up", Since: now - 3600, Features: []string{"claude/patrol"}},
		{Name: "usage-work", Type: "usage", Target: "work >=90%", State: "down", Since: now - 1800, Features: []string{"claude/work"},
			Output: "work five_hour 100%"},
		{Name: "limit-work", Type: "usage", Target: "work rejected", State: "down", Since: now - 1800, Features: []string{"claude/work"},
			Output: "work five_hour rejected"},
		{Name: "usage-extra", Type: "usage", Target: "extra >=90%", State: "down", Since: now - 600, Features: []string{"claude/extra"},
			Output: "extra five_hour 91%"},
		{Name: "limit-extra", Type: "usage", Target: "extra rejected", State: "up", Since: now - 3600, Features: []string{"claude/extra"}},
		{Name: "usage-ultra", Type: "usage", Target: "ultra >=90%", State: "up", Since: now - 3600, Features: []string{"claude/ultra"}},
		{Name: "limit-ultra", Type: "usage", Target: "ultra rejected", State: "up", Since: now - 3600, Features: []string{"claude/ultra"}},
	}
}

// previewAccountProfiles are the sample site's profiles: patrol is fine, work is rejected, extra is near its limit,
// ultra has weekly windows only.
func previewAccountProfiles() []string { return []string{"patrol", "work", "extra", "ultra"} }

// previewAccounts are the usage of the four sample profiles.
func previewAccounts(now int64) []AccountUsage {
	win := func(name string, pct float64, status string) AccountWindow {
		return AccountWindow{Name: name, Percent: pct, ResetsAt: now + 3*3600, SeenAt: now - 60, Status: status}
	}

	return []AccountUsage{
		{Profile: "patrol", Account: "3f2a9c1e-0000-4000-8000-000000000000", State: "ok", Threshold: 90,
			Windows: []AccountWindow{win("five_hour", 38, ""), win("seven_day", 12, ""), win("seven_day_overage_included", 4, "")}},
		{Profile: "work", Account: "dir:/Users/dev/.claude-second", State: "rejected", Threshold: 90, RejectedUntil: now + 2*3600,
			Holder:  "limit-work: work five_hour rejected",
			Windows: []AccountWindow{win("five_hour", 100, "rejected"), win("seven_day", 87, "")},
			Held:    []HeldWork{{Feature: "tasks", Steps: 3}, {Feature: "reviews", Steps: 1}}},
		{Profile: "extra", Account: "dir:/Users/dev/.claude-extra", State: "near", Threshold: 90,
			Holder:  "usage-extra: extra five_hour 91%",
			Windows: []AccountWindow{win("five_hour", 91, ""), win("seven_day", 40, "")}},
		{Profile: "ultra", Account: "dir:/Users/dev/.claude-ultra", State: "ok", Threshold: 90,
			Windows: []AccountWindow{win("seven_day", 22, ""), win("seven_day_overage_included", 9, "")}},
	}
}

// previewSubFeatures are the sub-features of claude, one per sample profile; work is held by its rejected limit.
func previewSubFeatures(tb *roles.Table, man *features.Manifest, now int64, set features.Set) []FeatureRow {
	rows := make([]FeatureRow, 0, len(previewAccountProfiles()))

	for _, p := range previewAccountProfiles() {
		row := ManifestRow(tb, man, "claude/"+p, set)
		row.Profile, row.Live, row.Ready, row.Since = p, true, true, now-3600

		switch p {
		case "work":
			row.Live, row.Ready, row.Holder, row.Since = false, false, "limit-work", now-1800
		case "extra":
			row.Ready, row.Holder, row.Since = false, "usage-extra", now-600
		}

		rows = append(rows, row)
	}

	return rows
}

// previewFeatures are the sample site's features; gitlab and rollouts are live, so Your move shows their rows.
func previewFeatures(tb *roles.Table, man *features.Manifest, now int64) []FeatureRow {
	set := man.Builtin()
	other := previewOtherJobs(man, now)

	for _, p := range previewAccountProfiles() {
		set["claude/"+p] = features.Feature{
			What: "The " + p + " Claude account's limit and usage", Icon: "KeyRound", Parent: "claude", Needs: []string{"claude"},
			Live: []string{"limit-" + p}, Ready: []string{"usage-" + p}, Checks: []string{"usage-" + p, "limit-" + p},
		}
	}

	// state is a sample feature's state; a feature not listed is live and ready for a day.
	type state struct {
		live, ready bool
		holder      string
		action      string
		since       int64
	}

	// A built-in set names no expert without an area, which is all WithFeatures refuses.
	areas, err := area.Builtin().WithFeatures(set)
	if err != nil {
		areas = nil
	}

	states := map[string]state{
		"os":       {live: true, ready: true, since: now - 7200},
		"work-net": {holder: "work-net", since: now - 300},
		"issues":   {live: true, ready: true, since: now - 86400},
		"tasks":    {live: true, ready: true, since: now - 86400},
		"reviews":  {live: true, ready: true, since: now - 86400},
		"jira":     {live: true, ready: true, since: now - 300},
		"docker":   {live: true, ready: true, since: now - 600},
		"kind":     {live: true, ready: true, since: now - 600},
		cmdPlugins: {live: true, holder: cmdPlugins, action: cmdPlugins, since: now - 900},
	}
	values := map[string]string{
		"queued_grace": "2m", "delivery_attempts": "3", "subscription_failures": "5", "job_output": "65536", "job_handover_wait": "30s", "job_run_keep": "168h",
		"disk_classes": "[lanes, transcripts]", "disk_free_warn": "33", "disk_free_stop": "25", "area_parallel": "2", "area_timeout": "30m", "step_log_keep": "168h",
		"issue_keep": "168h", "rollout_ping": "10m", "ci_grace": "5m", "planner_timeout": "10m",
		"machine_cpu_stop": "95", "machine_swap_stop": "8", "machine_pressure_stop": "70", "machine_temp_stop": "95",
		"error_repeat": "3", "hunt_lines": "4000", "hunt_model": "opus", "journal_keep": "720h", "chatter_keep": "24h", "delivery_keep": "168h", "delivery_failed_keep": "168h", "action_ttl": "24h", "call_keep": "720h",
		"build_timeout": "3m", "runtime_reply_wait": "5s", "start_gap": "300ms", "start_limit": "3", "shutdown_wait": "30s", "loops_wait": "3s",
		"schema_retry_base": "30s", "schema_retry_max": "10m", "dump_timeout": "20s", "dump_retry_timeout": "2m", "warm_timeout": "15m",
		"run_row_timeout": "5s", "late_row_timeout": "30s", "local_every": "10m", "inbox_every": "2s", "max_patch": "204800",
		"ended_span": "24h", "land_files_wait": "5m", "head_ttl": "30s", "call_timeout": "30s", "mark_keep": "720h", "guide_after": "720h", "mark_grace": "24h",
		"stall_after": "2m", "leader_daily": "24h", "batch_quiet": "4m", "batch_max": "30m", "needs_quiet": "2m", "needs_max": "10m",
		"max_refusals": "20", "first_recheck": "168h", "quality_window": "720h", "dump_keep": "6h", "rollout_repeat": "24h",
		"usage_threshold": "90", "seen_for": "168h", "settled_window": "24h", "live_result": "30s", "closed_window": "24h",
		"backup_keep": "3", "checks_timeout": "20s", "cli_timeout": "30s", "disk_sample_keep": "2160h", "dock_every": "5m", "empty_keep": "24h",
		"event_keep": "720h", "events_retry": "10s", "events_timeout": "5s", "full_output_bytes": "67108864", "git_timeout": "2m", "gone_grace": "24h",
		"idle_after":       "5m",
		"infra_reasons":    "[runner_system_failure, stuck_or_timeout_failure, scheduler_failure, api_failure, runner_unsupported, helm_release_busy]",
		"land_retry_first": "30s", "land_retry_max": "5m", "launch_row_keep": "8760h", "limit_grace": "5m", "local_git_timeout": "30s",
		"layout_rules": "[]", "local_patch_cap": "100000", "machine_sample_keep": "168h", "macmon_timeout": "5s", "modules_timeout": "5m", "notify_timeout": "5s",
		"pilot_timeout": "2m", "preview_build_timeout": "5m", "preview_life": "15m", "preview_ready_wait": "20s", "probe_timeout": "3s",
		"profile_command_span": "60s", "profile_gap": "5m", "profile_span": "5s", "refresh_timeout": "30m", "repl_timeout": "20s", "retries": "3",
		"ship_timeout": "20m", "socket_timeout": "10s", "statusline_keep": "168h", "sync_parallel": "12", "tick_stale_after": "30s",
		"usage_probe_attempts": "3", "usage_probe_timeout": "40s", "vacuum_free": "0.2", "watch_long_run": "40m", "work_loose_max": "10240",
	}

	rows := make([]FeatureRow, 0, len(set))

	for _, name := range man.Names() {
		row := ManifestRow(tb, man, name, set)

		s, ok := states[name]
		if !ok {
			s = state{live: true, ready: true, since: now - 86400}
		}

		row.Live, row.Ready, row.Holder, row.Action, row.Since = s.live, s.ready, s.holder, s.action, s.since

		row.Switch = features.Switchable(set, name)

		switch name {
		case "issues", "tasks":
			row.Sidebar = SidebarShown
		case "reviews":
			row.Sidebar = SidebarHidden
		}

		for i := range row.Settings {
			row.Settings[i].Value = values[row.Settings[i].Key]
		}

		for i := range other {
			if other[i].Feature == name && other[i].Owner != "patrol" {
				row.Jobs = append(row.Jobs, other[i].Name)
			}
		}

		if name == "app" {
			row.Seats = append(row.Seats, FeatureSeat{Agent: "scribe"})
		}

		FillCrew(man, &row, areas)

		rows = append(rows, row)
	}

	rows = append(rows, previewSubFeatures(tb, man, now, set)...)

	return previewSwitched(rows, set, now)
}

// previewLinkedJobs adds to jobs, for each feature an expert has, the job its crew duty links that jobs lacks.
func previewLinkedJobs(man *features.Manifest, now int64, jobs []Job) []Job {
	areas, err := area.Builtin().WithFeatures(man.Builtin())
	if err != nil {
		return jobs
	}

	listed := func(id string) bool { return slices.ContainsFunc(jobs, func(j Job) bool { return j.Name == id }) }

	for i := range areas {
		x := &areas[i]
		linked := map[string]bool{}

		for _, sc := range x.Jobs {
			if linked[sc.Feature] {
				continue
			}

			linked[sc.Feature] = true

			if id := sc.ID(); !listed(id) {
				jobs = append(jobs, Job{Name: id, Label: sc.Name, Owner: x.Agent, Feature: sc.Feature, State: JobStateOK,
					Every: previewSpan(sc.Every), Does: []string{"runs a script of " + x.Agent}, Ran: now - 86400, NoRefresh: true})
			}
		}

		if id := x.DeepJobID(); id != "" && !linked[x.DeepFeature] && !listed(id) {
			j := previewDeep(now, x)
			j.Feature = x.DeepFeature
			jobs = append(jobs, *j)
		}
	}

	return jobs
}

// previewOtherJobs are two loops, three agent jobs (one passed, one found something, one never ran) and the jobs crew duties link.
func previewOtherJobs(man *features.Manifest, now int64) []Job {
	loop := func(name, label string, does ...string) Job {
		return Job{Name: name, Label: label, Owner: "patrol", Feature: man.OwnerOfJob(name), Does: does, State: JobStateRunning,
			Ran: now - 86400, NoRefresh: true}
	}
	agent := func(feature, owner, name, every string, ran int64) Job {
		id := feature + "/" + name

		return Job{Name: id, Label: name, Owner: owner, Feature: man.OwnerOfScript(owner, id), State: JobStateOK, Every: every,
			Does: []string{"runs a script of " + owner, "reports a failure"}, Ran: ran, NoRefresh: true}
	}

	failed := agent("security", "guard", "govulncheck", "6h", now-3*3600)
	failed.State = JobStateFinding
	failed.Output = "GO-2025-0001: vulnerable module in app/go.mod\nGO-2025-0002: vulnerable module in app/go.mod"

	return previewLinkedJobs(man, now, []Job{
		loop("publish", "Publish", "pushes board changes", "beats while the board is idle"),
		loop("web", "Web", "serves the page", "streams the board"),
		agent("store", "keeper", "cards", "6h", now-5*3600),
		failed,
		agent("deps", "curator", "go-outdated", "1d", 0),
	})
}

// previewJobs lists every job in table order; items runs, backup fails, layout is overdue.
func previewJobs(man *features.Manifest, now int64) []Job {
	type spec struct {
		name, label, service, every string
		secs                        int64
		net, probe                  bool
		does                        []string
	}

	specs := []spec{
		{"sessions", "Sessions", "", "30s", 30, false, false, []string{"sweeps sessions", "delivers messages", "nudges", "clears idle",
			"fills task lists", "checks holds", "checks devkube leases"}},
		{"workspaces", "Dock", "", "30s", 30, false, false, []string{"checks the Dock is shown", "checks it holds the page"}},
		{"context", "Context", "", "1m", 60, false, false, []string{"reads each session's context", "asks to save past the limit"}},
		{"launches", "Launches", "", "1m", 60, false, false, []string{"reads transcripts", "sums tokens and minutes"}},
		{"usage-probe", "Usage probe", "", "30m", 1800, true, false, []string{"reads limits with /usage", "makes no model turn", "records their windows"}},
		{"jira", "Jira", "Jira", "15m", 900, true, false, []string{"fetches tasks", "retries worktree cleanup"}},
		{"reviews", "Reviews", "GitLab", "15m", 900, true, false, []string{"files MRs to review", "settles gone ones", "forwards authors' replies"}},
		{"mrs", "MRs", "GitLab", "5m", 300, true, false, []string{"reads MRs and CI", "moves part flows", "undrafts passed drafts", "purges done tasks"}},
		{"auto-rebase", "Auto rebase", "GitLab", "30m", 1800, true, false, []string{"rebases MRs that are behind", "skips drafts and working parts"}},
		{cmdPlugins, "Plugins", "", "1h", 3600, true, false, []string{"reads the marketplaces", "counts plugins behind"}},
		{"turns", "Missed turns", "", "1m", 60, false, false, []string{"reads the cmux hook log", "stamps turns hooks missed"}},
		{"rollouts", "Rollouts", "Kubernetes", "1m", 60, true, false, []string{"follows open rollouts", "publishes their status"}},
		{"releases", "Releases", "GitLab", "2m", 120, true, false, []string{"builds release rows", "updates holds"}},
		{"items", "Items", "", "1m", 60, false, false, []string{"advances item steps", "takes new items", "publishes leaders and reviews"}},
		{"deployed", "Deployed", "Kubernetes", "2m", 120, true, false, []string{"reads what each env runs", "fills task run rows"}},
		{"layout", "Layout", "", "5m", 300, false, false, []string{"keeps workspace titles", "moves tabs back"}},
		{"issue-prune", "Issue prune", "", "10m", 600, false, false, []string{"prunes closed issues", "removes orphan item dirs",
			"removes orphan lane previews", "drops settled proposals", "removes old steward scratch",
			"removes closed issues' old shots"}},
		{"release-check", "Release check", "", "1m", 60, false, false, []string{"reads a pushed release's check", "records its GitHub state", "creates the GitHub Release", "closes released pull requests"}},
		{"pulls-check", "Pulls check", "", "5m", 300, false, false, []string{"reads open pull requests", "reads each head's check"}},
		{"deputy", "Deputy", "", "5m", 300, false, false, []string{"has approvers judge asks", "answers by rule or verdict", "leaves the rest to the user", "writes a summary after a break", "has guard recheck every 10 lands"}},
		{"finding-classes", "Finding classes", "", "24h", 86400, false, false, []string{"collects findings, failed checks", "counts those that repeat", "sends supervisor classes weekly", "recounts 14 days after a land"}},
		{"review-prune", "Review prune", "", "10m", 600, false, false, []string{"prunes settled reviews", "removes their item dirs"}},
		{"task-prune", "Task prune", "", "10m", 600, false, false, []string{"prunes finished rollouts", "drops old marks",
			"removes orphan rollout logs", "removes empty card dirs", "drops finished debriefs", "removes old task scratch"}},
		{"session-prune", "Session prune", "", "10m", 600, false, false, []string{"removes old launch scripts",
			"drops ended sessions", "drops idle launches", "removes ended transcripts"}},
		{"team-prune", "Team prune", "", "10m", 600, false, false, []string{"cuts old step logs", "removes old area logs",
			"removes old ask logs", "removes old agent run dirs", "removes orphan proposed dirs", "drops old job runs",
			"drops old area runs"}},
		{"rule-cites", "Rule cites", "", "1h", 3600, false, false, []string{"reads the journaled rule cites", "counts them per design rule"}},
		{"journal-prune", "Journal prune", "", "10m", 600, false, false, []string{"drops old chatter", "drops lines past their keep"}},
		{"bus-prune", "Bus prune", "", "10m", 600, false, false, []string{"drops settled deliveries", "drops closed subscriptions"}},
		{"store-prune", "Store prune", "", "10m", 600, false, false, []string{"removes old make copies", "keeps what a run still uses",
			"drops old call rows", "drops old disk samples", "compacts the database", "packs the loose git objects"}},
		{"backup", "Backup", "", "1h", 3600, false, false, []string{"copies the database daily", "keeps the last 7 copies"}},
		{"disk", "Disk", "", "1h", 3600, false, false, []string{"measures file classes", "drops old samples"}},
		{cmdPower, "Power", "", "30s", 30, false, false, []string{"reads the features with power", "starts what is needed", "stops what idles"}},
		{"docker-usage", "Docker usage", "", "1m", 60, false, false, []string{"reads containers and stats", "reads kind namespaces"}},
		{"docker-disk", "Docker disk", "", "15m", 900, false, false, []string{"reads docker disk use", "reads reclaimable space"}},
		{"awake", "Awake", "", "1m", 60, false, false, []string{"reads sleep assertions", "lists what keeps the Mac awake",
			"reads the lock and the display", "reads the battery", "ends an expired mode"}},
		{"machine", "Machine", "", "30s", 30, false, false, []string{"samples CPU, power and RAM", "names the heaviest processes",
			"drops samples past 7 days"}},
		{"config-check", "Config check", "", "1m", 60, false, false, []string{"watches config.yml for edits", "runs config check on a change"}},
		{"areas", "Area agents", "", "30s", 30, false, false, []string{"settles ended area runs", "starts what area agents wait for"}},
		{"repos", "Repos", "", "2m", 120, false, false, []string{"reads checkouts and worktrees", "maps worktrees to owners",
			"files new and gone repo issues"}},
		{"bus", "Bus", "", "1m", 60, false, false, []string{"closes ended deliveries", "fails deliveries out of attempts",
			"lists failed rows"}},
		{"disk-free", "Disk free", "", "1m", 60, false, false, []string{"reads the free share of the disk", "holds new work when it is low"}},
		{"cache-clean", "Cache clean", "", "1h", 3600, false, false, []string{"empties a cache past its budget", "trims a Go cache past its budget", "leaves report-only classes"}},
		{"bug-hunt", "Bug hunt", "", "1h", 3600, false, false, []string{"picks the packages to read", "queues the weekly bug hunt", "marks what a hunt checked"}},
		{"prompt-audit", "Prompt audit", "", "1h", 3600, false, false, []string{"reads the newest models", "asks for a prompt audit"}},
	}

	jobs := make([]Job, 0, len(specs))

	for _, s := range specs {
		ran, state := int64(20), JobStateOK

		switch s.name {
		case "items":
			ran, state = 50, JobStateRunning
		case "backup":
			ran, state = 300, JobStateError
		case "layout":
			ran, state = 1200, JobStateOverdue
		}

		j := Job{Name: s.name, Label: s.label, Owner: "patrol", Service: s.service, Does: s.does, State: state, Every: s.every,
			Net: s.net, Feature: man.OwnerOfJob(s.name), Probe: s.probe, Ran: now - ran, Due: now - ran + s.secs}

		if state == JobStateError {
			j.Error = "backup: no space left on device"
		}

		j.Recent = previewTicks(s.name)
		jobs = append(jobs, j)
	}

	return jobs
}

// previewTicks gives sessions all ok runs, items a mix of all four tones, backup all failed ones; other jobs have none.
func previewTicks(name string) []jobrun.Tick {
	switch name {
	case "sessions":
		ticks := make([]jobrun.Tick, 20)
		for i := range ticks {
			ticks[i] = jobrun.Tick{ID: int64(900 - i), Status: "ok", Took: int64(120 + i%3*10)}
		}

		return ticks
	case "items":
		tones := []string{"ok", "ok", "fail", "ok", "timeout", "ok", "ok", "lost", "ok", "ok"}
		took := []int64{800, 1200, 300, 4500, 60000, 900, 700, 0, 2500, 1100}
		ticks := make([]jobrun.Tick, 20)

		for i := range ticks {
			ticks[i] = jobrun.Tick{ID: int64(800 - i), Status: tones[i%len(tones)], Took: took[(i*3)%len(took)]}
		}

		return ticks
	case "backup":
		ticks := make([]jobrun.Tick, 20)
		for i := range ticks {
			ticks[i] = jobrun.Tick{ID: int64(700 - i), Status: "fail", Took: int64(2000 + i*100)}
		}

		return ticks
	}

	return nil
}

// previewPlugins: one marketplace in two profiles, with a plugin behind and one without a version.
func previewPlugins() []PluginVersion {
	profiles := []string{"patrol", "work"}
	plugins := [][3]string{{"rules", "1.5.0", "1.6.0"}, {"tools", "2.0.1", "2.0.1"}, {"snippets", "", ""}}
	list := make([]PluginVersion, 0, len(profiles)*len(plugins))

	for _, profile := range profiles {
		for _, p := range plugins {
			list = append(list, PluginVersion{Marketplace: "acme-marketplace", Profile: profile, Plugin: p[0],
				Version: p[1], Latest: p[2]})
		}
	}

	return list
}

// previewDevkubes: a held namespace, one with a queue, a stale lease on a long namespace and a free one with a queue.
func previewDevkubes(now int64) []DevkubeRow {
	ago := func(minutes int64) int64 { return now - minutes*60 }

	return []DevkubeRow{
		{Context: "kind-dev", Namespace: "pictures", Holder: "DEMO-101", Repo: "pictures", Since: ago(120),
			Worktree: "/repos/pictures/.claude/worktrees/DEMO-101-retry"},
		{Context: "kind-dev", Namespace: "posters", Holder: "DEMO-102", Repo: "posters", Since: ago(180),
			Worktree: "/repos/posters/.claude/worktrees/DEMO-102-export",
			Waiting:  []DevkubeWaiter{{Task: "DEMO-105", Since: ago(60)}, {Task: "DEMO-101", Since: ago(40)}}},
		{Context: "kind-dev", Namespace: "lesson-reconciliation-sandbox-eu-central", Holder: "DEMO-099", Repo: "lesson",
			Worktree: "/repos/lesson/.claude/worktrees/DEMO-099-sizes", Since: ago(1440), Stale: "planner ended",
			Waiting: []DevkubeWaiter{{Task: "DEMO-103", Since: ago(15)}}},
		{Context: "kind-dev", Namespace: "gate", Since: ago(30), Waiting: []DevkubeWaiter{{Task: "DEMO-104", Since: ago(30)}}},
	}
}

// previewRepoFacts: one repo of each state, worktrees of each owner, one under a devkube lease, then previewManyRepos.
func previewRepoFacts(now int64) []RepoFact {
	at := now - 300
	setup := &WorktreeSetupFact{Copy: []string{".env", "vendor"}, CopyFrom: "config", Setup: []string{"make", "setup"}, SetupFrom: "repo",
		After: ".gitlab-ci.yml", AfterFrom: "config"}
	configSetup := &WorktreeSetupFact{Copy: []string{".env", "vendor"}, CopyFrom: "config", Setup: []string{"make", "setup"},
		SetupFrom: "config", After: ".gitlab-ci.yml", AfterFrom: "config"}

	return append([]RepoFact{
		{Repo: "patrol", Path: "/repos/patrol", Default: "main", Branch: "main", Registered: true, Kind: "personal",
			Tags: []string{"tooling"}, Description: "Task manager that drives the work repos", Limits: []string{}, Depends: []string{}, At: at,
			Worktrees: []WorktreeFact{{Path: "/w/issues/lanes/i12", Branch: "steward-i12", Owner: "issue", Ref: "12"}}},
		{Repo: "group/pictures", Path: "/repos/group/pictures", Default: "main", Branch: "main", Behind: 2, Registered: true, Kind: "work",
			Tags: []string{"backend", "go"}, Description: "Picture service", Limits: []string{"prod deploys need an approval"},
			Depends: []string{"group/lesson", "group/gateway"}, Notes: "Run `make setup` after a fresh checkout.", At: at, Setup: setup,
			Worktrees: []WorktreeFact{{Path: "/repos/group/pictures/.claude/worktrees/DEMO-101-retry", Branch: "DEMO-101-retry",
				Owner: "part", Ref: "31", Task: "DEMO-101", Devkube: "pictures"}}},
		{Repo: "group/posters", Path: "/repos/group/posters", Default: "main", Branch: "main", Registered: true, Kind: "work",
			Tags: []string{"backend"}, Description: "Poster export", Limits: []string{}, Depends: []string{"group/pictures"}, At: at,
			Setup: configSetup, Worktrees: []WorktreeFact{
				{Path: "/repos/group/posters/.claude/worktrees/DEMO-102-export", Branch: "DEMO-102-export", Owner: "task", Ref: "DEMO-102",
					Task: "DEMO-102", Devkube: "posters"},
				{Path: "/repos/group/posters/.claude/worktrees/review-41", Branch: "DETACHED", Owner: "review", Ref: "41"},
				{Path: "/repos/group/posters/.claude/worktrees/stray", Branch: "DETACHED"}}},
		{Repo: "group/lesson", Path: "/repos/group/lesson", Default: "main", Branch: "DETACHED", Dirty: true, OffDefault: true,
			Tags: []string{}, Limits: []string{}, Depends: []string{}, At: at, Setup: configSetup,
			Worktrees: []WorktreeFact{{Path: "/repos/group/lesson/.claude/worktrees/old-experiment", Branch: "old-experiment"}}},
		{Repo: "group/gateway", Path: "/repos/group/gateway", Registered: true, Kind: "work", Tags: []string{}, Limits: []string{},
			Depends: []string{}, Worktrees: []WorktreeFact{}, At: at, Setup: configSetup,
			Error: "git fail   group/gateway: not a git repository"},
		{Repo: "group/docs", Path: "/repos/group/docs", Default: "main", Branch: "main", Registered: true, Tags: []string{},
			Limits: []string{}, Depends: []string{}, Worktrees: []WorktreeFact{}, At: at, Setup: configSetup},
		{Repo: "group/sandbox", Path: "/repos/group/sandbox", Default: "main", Branch: "main", Tags: []string{}, Limits: []string{},
			Depends: []string{}, Worktrees: []WorktreeFact{}, At: at, Setup: configSetup},
		{Repo: "gitlab/acme", Path: "/repos/gitlab/acme", Registered: true, Kind: "work", Tags: []string{"archive"},
			Description: "Acme service, not cloned here", Limits: []string{"no push rights"}, Depends: []string{"group/pictures"},
			Worktrees: []WorktreeFact{}, NoCheckout: true, At: at, Setup: configSetup},
	}, previewManyRepos(at, configSetup)...)
}

// previewDecks are the idle lines of the steward, the renovator and the user: a fact, a tip and the break line.
func previewDecks() map[string][]DeckLine {
	tip := DeckLine{Text: "A groomed issue with a size and a done-when list lands in one round instead of three", Sub: "tip"}

	return map[string][]DeckLine{
		"steward":   {{Text: "3 issues landed today"}, tip},
		"renovator": {{Text: "2 runs today"}, tip},
		"user":      {{Text: "95 minutes in chat today", Sub: "Time for a break"}},
	}
}

// previewAwake has a holder of each cause, patrol's three with one of the display only, the display mode for 3h, the Mac
// locked and its screen off.
func previewAwake(now int64) *AwakeView {
	const (
		modeLeft = 3 * 3600
		tool     = "caffeinate command-line tool"
		idle     = "PreventUserIdleSystemSleep"
		display  = "PreventUserIdleDisplaySleep"
		cmux     = "cmux"
	)

	caffeinate := func(pid int, cause, runsFor string, age int64, kinds ...string) AwakeHolder {
		return AwakeHolder{PID: pid, Process: "caffeinate", Name: tool, Since: now - age, Kinds: kinds, Cause: cause, For: runsFor}
	}

	return &AwakeView{At: now - 20, Mode: "display", Until: now + modeLeft, Locked: true, DisplayOff: true, LowPower: true, Holders: []AwakeHolder{
		{PID: 700, Process: cmux, Name: "cmux Keep Mac Awake", Since: now - 2152, Kinds: []string{idle}, Cause: cmux},
		caffeinate(1201, "patrol", "", 340, idle),
		caffeinate(1202, "patrol", "", 95, idle),
		caffeinate(1203, "patrol", "", 8, display),
		caffeinate(1234, "mode", "", 9500, idle, display, "PreventSystemSleep"),
		caffeinate(2001, "", "rsync", 610, idle),
		caffeinate(2002, "", "", 45, idle),
		{PID: 421, Process: "sharingd", Name: "Handoff", Since: now - 12, Kinds: []string{idle}},
	}}
}

// previewMac is previewAwake's holders without patrol's and the young ones, over a low battery.
func previewMac(now int64) *MacView {
	const (
		runs  = "runs"
		young = 600
	)

	v := &MacView{Battery: &MacBattery{Percent: 12, Left: 25}, LowPower: true, Sleep: runs}

	for _, h := range previewAwake(now).Holders {
		if h.Cause != "patrol" && now-h.Since >= young {
			v.Holders = append(v.Holders, MacHolder{Process: h.Process, Name: h.Name, Cause: h.Cause, For: h.For, Since: h.Since})
		}
	}

	return v
}

// previewDisk: a class under its budget, one past it, one without a day-old sample and a report-only one past its budget.
func previewDisk() []DiskClass {
	const (
		mb = int64(1) << 20
		gb = int64(1) << 30
	)

	return []DiskClass{
		{Name: "item-logs", Owner: "step runner", Bytes: 2 * gb, Files: 5400, Budget: 3 * gb, Growth: new(220 * mb)},
		{Name: "lanes", Owner: "steward", Bytes: 6 * gb, Files: 210000, Budget: 5 * gb, Growth: new(gb)},
		{Name: "make", Owner: "patrol make", Bytes: 300 * mb, Files: 9000, Budget: 2 * gb, Retention: "6h"},
		{Name: "transcripts", Owner: "claude", Bytes: 18 * gb, Files: 41000, Budget: 15 * gb, Growth: new(300 * mb), ReportOnly: true},
	}
}

// previewCleanup: classes with counts and sizes, one empty and the tasks class on request.
func previewCleanup() []CleanupClass {
	const (
		kb = int64(1) << 10
		mb = int64(1) << 20
	)

	return []CleanupClass{
		{Feature: "issues", Class: "issues", What: "settled issues with their rows, events and item dirs", Count: 42, Bytes: 38 * mb, Settled: true},
		{Feature: "reviews", Class: "reviews", What: "settled reviews with their rows and item dirs", Count: 17, Bytes: 6 * mb, Settled: true},
		{Feature: "tasks", Class: "tasks", What: "finished tasks that task purge would remove", Count: 5, Bytes: 112 * mb, OnRequest: true},
		{Feature: "team", Class: "step-logs", What: "step logs of closed items beyond their last result", Count: 230, Bytes: 640 * kb},
		{Feature: "bus", Class: "delivery-files", What: "delivery file dirs with no delivery row", Count: 3, Bytes: 2 * mb},
		{Feature: "store", Class: "backups", What: "dated database copies past the newest three", Count: 0},
	}
}

// previewReset: every class at no keep, what stays and the snapshot that replaces the database copies.
func previewReset() *ResetPlan {
	classes := previewCleanup()
	for i := range classes {
		if classes[i].Class == "backups" {
			classes[i].Count, classes[i].Bytes = 3, 90<<20
		}
	}

	return &ResetPlan{
		Classes: classes,
		Stays: []ResetStay{{What: "tasks", Count: 6}, {What: "open issues", Count: 4}, {What: "parts not settled", Count: 3},
			{What: "open reviews", Count: 2}, {What: "open Next items", Count: 11}, {What: "open subscriptions", Count: 7},
			{What: "worktrees of open issues, parts and reviews", Count: 5}},
		Snapshot: "/work/.run/backup/patrol-fresh-2026-11-17.db",
		Copies:   3,
	}
}

// previewDeliveries are 40 deliveries of every state and kind and eight step and run rows, all within the settled day.
func previewDeliveries(now int64) []DeliveryRow {
	type to struct{ recipient, member string }

	targets := []to{{"area:steward:11", "steward"}, {"item:203:coder:1", "coder"}, {"DEMO-101", "planner"}, {"chat-1", "chat"},
		{"area:foreman:7", "foreman"}, {"ask:sage:3", "sage"}, {"area:inspector:5", "inspector"}, {"user", "user"}}
	kinds := []string{"message", "question", "reply", "action", "proposal", "instruction", "deep"}
	states := []string{"queued", "delivered", "read", "failed", "cancelled", "read", "queued", "delivered"}
	causes := []*DeliveryCause{
		{Kind: "event", ID: 4021, Label: "job.failed", Item: 63, ItemKind: "part", Task: "DEMO-101", Subscription: 12},
		{Kind: "subscription", ID: 12},
		{Kind: "command", ID: 9},
		nil,
	}

	items := []int64{97, 0, 90, 0, 0}
	rows := make([]DeliveryRow, 0, 48)

	for k := range 40 {
		t := targets[k%len(targets)]
		state := states[(k+k/8)%len(states)]
		at := now - int64(10+k*25)*60

		r := DeliveryRow{ID: int64(k + 1), Source: "delivery", Recipient: t.recipient, Member: t.member, Channel: "run", Transport: state, State: state,
			Sender: "foreman", Body: fmt.Sprintf("DEMO-%d: %s needs a look (case %d)", 100+k%7, kinds[k%len(kinds)], k+1), At: at, Attempts: 1 + k%2,
			Limit: 3, Kind: kinds[k%len(kinds)], Cause: causes[k%len(causes)], Item: items[k%len(items)]}
		r.History = []DeliveryStep{{At: at, State: "queued"}}

		if k%4 == 0 {
			r.Blocks = bus.Blocks{Text: &bus.Text{Markdown: r.Body}, Refs: []bus.Ref{{Kind: bus.RefItem, ID: strconv.Itoa(100 + k%7)}}}
			r.Expects = bus.ExpectsAck
		}

		switch state {
		case "queued":
			r.Attempts = 0
			r.NotBefore = previewDue(k, now)
		case "delivered":
			r.History = append(r.History, DeliveryStep{At: at + 30, State: "delivered"})
			r.Conversation = previewConversation(r.Kind)
		case "read":
			r.History = append(r.History, DeliveryStep{At: at + 30, State: "delivered"}, DeliveryStep{At: at + 90, State: "read"})
		case "failed":
			r.Reason = "attempts"
			r.History = append(r.History, DeliveryStep{At: at + 600, State: "failed"})
		case "cancelled":
			r.Transport, r.Reason, r.ClosedBy = "read", "cancelled", "user"
			r.History = append(r.History, DeliveryStep{At: at + 120, State: "closed"})
		}

		if r.Kind == "question" && state == "read" {
			r.Conversation = "answered"
			r.History = append(r.History, DeliveryStep{At: at + 300, State: "answered"})
		}

		r.History[len(r.History)-1].Attempts = r.Attempts
		rows = append(rows, r)
	}

	rows[4].Blocks = bus.Blocks{Commands: []bus.Command{{Command: "scripts/patrol checks tasks\nscripts/patrol checks deliveries\nscripts/patrol checks jobs\nscripts/patrol checks agents\nscripts/patrol checks events\nscripts/patrol checks sessions", Dir: "/work/patrol"}}}

	rows[6].Held = "patrol rejected, resets " + time.Unix(now+3600, 0).Format("15:04")

	previewStick(&rows[0], "queued")
	previewStick(&rows[7], "delivered")

	return append(rows, previewRuns(now)...)
}

// previewDue gives every other queued row a due time 15 hours ahead.
func previewDue(k int, now int64) int64 {
	if k%2 == 1 {
		return now + 15*3600
	}

	return 0
}

// previewConversation leaves a delivered reply's conversation open.
func previewConversation(kind string) string {
	if kind == "reply" {
		return "open"
	}

	return ""
}

// previewStick makes r an open row at its attempt limit, still in state.
func previewStick(r *DeliveryRow, state string) {
	r.State, r.Transport, r.Attempts, r.Stuck = state, state, r.Limit, true
	r.History = []DeliveryStep{{At: r.At, State: "queued"}}

	if state == "delivered" {
		r.History = append(r.History, DeliveryStep{At: r.At + 30, State: "delivered"})
	}

	r.History[len(r.History)-1].Attempts = r.Attempts
}

// previewRuns are step and run rows: two running with a session, the rest ended with a result.
func previewRuns(now int64) []DeliveryRow {
	type span struct {
		source, recipient, member, body, state string
		started, ended                         int64 // minutes ago
	}

	spans := []span{
		{"step", "item:203:coder:1", "coder", "code round 1 · item #203", "running", 12, 0},
		{"run", "steward", "steward", "message · issue #41 landed", "running", 3, 0},
		{"step", "item:203:reviewer:1", "reviewer", "review round 1 · item #203", "done", 95, 80},
		{"step", "item:96:coder:1", "coder", "code round 2 · item #96", "failed", 240, 200},
		{"run", "foreman", "foreman", "deep · part #31", "findings", 600, 570},
		{"run", "inspector", "inspector", "message · review #52", "answered", 130, 125},
		{"run", "mechanic", "mechanic", "message · 3 errors", "clean", 70, 66},
	}

	rows := make([]DeliveryRow, 0, len(spans))

	for k, s := range spans {
		at := now - s.started*60
		r := DeliveryRow{ID: int64(1000 + k), Source: s.source, Kind: s.source, Recipient: s.recipient, Member: s.member, Sender: "patrol",
			Body: s.body, At: at, State: s.state, History: []DeliveryStep{{At: at, State: "started"}}}

		if s.source == "step" {
			r.Log = fmt.Sprintf("/work/shared/items/203/steps/%d.log", k)
		}

		if s.ended == 0 {
			r.Session = s.recipient
		} else {
			r.History = append(r.History, DeliveryStep{At: now - s.ended*60, State: "ended"})
		}

		rows = append(rows, r)
	}

	return rows
}

// previewSubscriptions are 36 subscriptions, newest first, in every state, standing and one-shot.
func previewSubscriptions(now int64) []SubscriptionRow {
	subscribers := []string{"steward", "foreman", "inspector", "mechanic", "user", "patrol"}
	filters := []string{"job.failed", "item.settled item 97", "patrol.error", "part.merged task DEMO-101", "review.new repo=group/pictures",
		"delay 5m", "at 2026-11-22T12:00:00Z", "job.failed name=jira|reviews"}
	states := []string{"open", "open", "fired", "failed", "cancelled", "expired"}
	texts := []string{"A job of yours failed with output its last run did not print.",
		"Issue #97 settled; update its plan items and drop the ones it finished, then say what is left.",
		"patrol logged an error you own: read it and file an issue when it repeats.",
		"Part merged: check the task's Next items and tick the one this part finished."}

	rows := make([]SubscriptionRow, 0, 36)

	for k := range 36 {
		state := states[k%len(states)]
		created := now - int64(k)*2400

		r := SubscriptionRow{ID: int64(36 - k), Subscriber: subscribers[k%len(subscribers)], Filter: filters[k%len(filters)], State: state,
			Standing: k%3 == 0 && state != "fired" && state != "expired", Fixed: k%7 == 0, Created: created,
			Text: texts[k%len(texts)]}

		previewSubscriptionFilter(&r, k, created)

		switch state {
		case "open":
			if r.Standing {
				r.FiredCount, r.LastFiredAt = int64(1+k%5), created+900
			}
		case "fired":
			r.FiredCount, r.LastFiredAt, r.ClosedAt = 1, created+600, created+600
		case "failed":
			r.Failures, r.Reason = 1+k%4, "subscriber unreachable"
		case "cancelled":
			r.ClosedAt, r.Reason = created+300, "cancelled"
		case "expired":
			r.ClosedAt, r.Reason = created+3600, "expired"
		}

		r.Firings = previewFirings(&r, int(r.FiredCount))
		rows = append(rows, r)
	}

	return rows
}

// previewSubscriptionFilter sets the fields of r its filter text names, by the filter's index k.
func previewSubscriptionFilter(r *SubscriptionRow, k int, created int64) {
	switch k % 8 {
	case 0:
		r.Kind = "job.failed"
	case 1:
		r.Kind, r.Item, r.Delay = "item.settled", 97, "30s"
	case 2:
		r.Kind = "patrol.error"
	case 3:
		r.Kind, r.Task = "part.merged", "DEMO-101"
	case 4:
		r.Kind, r.Match = "review.new", map[string][]string{"repo": {"group/pictures"}}
	case 5:
		r.Delay = "5m0s"
	case 6:
		r.At, r.ExpiresAt = created+7200, created+86400
	case 7:
		r.Kind, r.Match, r.Due = "job.failed", map[string][]string{"name": {"jira", "reviews"}}, created+300
	}
}

// previewFirings are the n newest deliveries r made, in states that vary and with event causes, one of them without an item.
func previewFirings(r *SubscriptionRow, n int) []SubscriptionFiring {
	if n == 0 {
		return nil
	}

	states := []string{"read", "failed", "cancelled", "delivered"}
	out := make([]SubscriptionFiring, 0, n)

	for j := range n {
		f := SubscriptionFiring{Delivery: r.ID*100 + int64(n-j), At: r.LastFiredAt - int64(j)*600, State: states[j%len(states)]}

		switch j % 3 {
		case 0:
			f.Event = &DeliveryCause{Kind: "event", ID: 4000 + r.ID*10 + int64(j), Label: "job.failed", Item: 63, ItemKind: "part",
				Task: "DEMO-101", Subscription: r.ID}
		case 1:
			f.Event = &DeliveryCause{Kind: "event", ID: 4000 + r.ID*10 + int64(j), Label: "note", Task: "DEMO-101", Subscription: r.ID}
		}

		out = append(out, f)
	}

	return out
}

// PreviewNow is the unix time the fixtures count from: the clock patrol hands the server, else the current one.
func PreviewNow() int64 {
	if t, err := strconv.ParseInt(os.Getenv(preview.PreviewClockEnv), 10, 64); err == nil {
		return t
	}

	return time.Now().Unix()
}

// previewAgo is the unix time an age like "2h" ago.
func previewAgo(age string) int64 {
	if age == "" {
		return 0
	}

	n, err := strconv.Atoi(age[:len(age)-1])
	if err != nil {
		return 0
	}

	unit := map[byte]int64{'s': 1, 'm': 60, 'h': 3600, 'd': 86400}[age[len(age)-1]]

	return PreviewNow() - int64(n)*unit
}

// fixtureIssue is one issue of the fixture board, its times as ages.
type fixtureIssue struct {
	id                      int64
	origin, title           string
	kind                    tracker.Category
	state                   tracker.State
	body, size, age, closed string
	sketch                  string
	shape                   tracker.Shape
	waiting                 tracker.Waiting
	whyWait                 string // the card's Wait of a dep wait
	groom                   *tracker.Groom
	grooms                  []*tracker.Groom // the versions before groom, oldest first
	steps                   []fixtureStep
	ask                     *tracker.Ask
	comments                []tracker.Comment
	result                  *tracker.Result
	landed                  string
	into                    int64
	parent, filedBy         int64 // the issue it is a part of, the issue whose step filed it
	filedStep               string
	causedBy                int64 // the issue that brought this bug
	missedBy                string
	attached                bool
	limitWait               bool // the next step waits for its step's own limit
	breakage                bool
	frozen                  string // the step its next move waits to start
	preparing               string // the step whose preview patrol builds now
	live                    *tracker.LivePage
	heldFor                 []int64 // the open breakage it is held for
	stalled                 *tracker.Stall
	events                  []fixtureEvent
	calls                   []fixtureEvent
	approvals               []tracker.Approval
	actions                 []tracker.Action
	phone                   bool // the user filed it from a phone
	awaitsBuild             bool // patrol does not yet run its commit
	judging                 bool // an approver runs on ask
	judgeWait               string
	judgeLeft               string
	judgeDue                int64 // when the deputy may take ask
	taken                   bool  // the user answers ask
	replay                  *tracker.GateReplay
}

// previewDefaults are the defaults a fixture land changes: a duration, a list and a secret.
func previewDefaults() []tracker.DefaultChange {
	return []tracker.DefaultChange{
		{Feature: "issues", Key: "stuck_after", Was: "1h", Value: "2h", Builtin: "2h", Store: "config.yml",
			Doc: "how long a step runs before it counts as stuck"},
		{Feature: "store", Key: "disk_classes[logs].keep", Was: "[errors, audit]", Value: "[errors]", Builtin: "[errors]",
			Store: "config.yml", Doc: "what the sweep of this class keeps"},
		{Feature: "gitlab", Key: "token", Was: "<redacted>", Value: "<redacted>", Builtin: "<redacted>", Store: "config.yml",
			Doc: "the access token of the forge"},
		{Feature: "app", Key: "log.file", Value: "patrol.log", Builtin: "patrol.log", Store: "config.yml",
			Doc: "where the log goes"},
	}
}

// previewGateLeft is why the deputy left a fixture ask.
const previewGateLeft = "the change touches the gate, changes its verdicts or its replay failed, so only you land it"

// previewApprovalAsk is the id of the user's open approval ask, a move of previewMoves.
const previewApprovalAsk = 44

// previewLandCheck is the id of the after-land check handed to the user, a move of previewMoves.
const previewLandCheck = 45

// previewApprovals are the approvals of the fixture issue id.
func previewApprovals(id int64) []tracker.Approval {
	return map[int64][]tracker.Approval{
		99: {
			{Bind: tracker.BindAfterGroom, By: "guard", Asked: 1, Step: tracker.StepGroom, Ask: 301, Open: true},
			{Bind: "before:code", By: tracker.ApproveUser},
		},
		96: {
			{Bind: tracker.BindAfterGroom, By: "guard", Asked: 1, Step: tracker.StepGroom, Ask: 302, Answer: "approve"},
			{Bind: "before:code", By: tracker.ApproveUser, Asked: 9601, Step: tracker.StepMockup, Ask: previewApprovalAsk, Open: true},
			{Bind: "before:review", By: "guard"},
		},
		94: {
			{Bind: "before:checks", By: "guard", Asked: 9400, Step: tracker.StepCode, Ask: 303, Answer: "rework"},
			{Bind: "before:review", By: tracker.ApproveUser, Asked: 9400, Step: tracker.StepCode, Ask: 304, Answer: "approve"},
			{Bind: tracker.BindBeforeLand, By: "guard", Asked: 9402, Step: tracker.StepReview, Ask: 305, Answer: tracker.ApprovalGiven},
		},
		104: {
			{Bind: tracker.BindBeforeLand, By: "guard", Asked: 10402, Step: tracker.StepReview, Ask: 306, Answer: "moved"},
		},
	}[id]
}

// fixtureEvent is a feed row of the issue made `age` ago; payload is its JSON object.
type fixtureEvent struct {
	kind, actor, age, text string
	payload                string
}

// feed are the journal rows of events, numbered from first.
func (f *fixtureIssue) feed(events []fixtureEvent, first int) []journal.Event {
	out := make([]journal.Event, 0, len(events))
	for k, e := range events {
		out = append(out, journal.Event{Seq: f.id*100 + int64(first+k), At: previewAgo(e.age), Kind: e.kind, Actor: e.actor, Text: e.text, Item: f.id,
			Payload: json.RawMessage(e.payload)})
	}

	return out
}

// previewDraftGroom is an earlier version of g: another cause, one fix path fewer or changed, another done-when line.
func previewDraftGroom(g *tracker.Groom) *tracker.Groom {
	d := *g
	d.Cause = "The worktree stays held after the drop."
	d.Fix = slices.Clone(g.Fix)
	d.DoneWhen = previewDone("the drop releases the worktree")

	if n := len(d.Fix); n > 1 {
		d.Fix = d.Fix[:n-1]
	} else if n == 1 {
		d.Fix[0].Change = "read the token again"
	}

	return &d
}

// fixtureStep is a step ended `age` ago, or running when result is empty.
type fixtureStep struct {
	step, role, model, result, age string
	round, tokens, minutes         int
	out                            tracker.Output
	sides                          bool // a design step's shots are the before and after pair
	variants                       bool // a mockup step's shots are the before one and three variants
	grid                           bool // a mockup step's shots are gridShots
}

func (f *fixtureIssue) card(images, docs []string) tracker.ItemView {
	c := tracker.ItemView{
		ID: f.id, Kind: tracker.KindIssue, Category: f.kind, Origin: f.origin, Title: f.title, Body: f.body, State: f.state,
		Size: f.size, Shape: f.shape, Waiting: f.waiting, Created: previewAgo(f.age), Updated: previewAgo(f.age), Closed: previewAgo(f.closed),
		Sketch: f.sketch, SHA: f.landed, MergedInto: f.into, Parent: f.parent, FiledBy: f.filedBy, FiledStep: f.filedStep, Attempt: 1, Files: []string{}, Docs: map[string]json.RawMessage{},
		CausedBy: f.causedBy, MissedBy: f.missedBy,
		LimitWait: f.limitWait, SlotWait: f.limitWait, Breakage: f.breakage, Frozen: f.frozen, HeldFor: f.heldFor,
		Approvals: f.approvals, Wait: f.whyWait, Preparing: f.preparing, FromPhone: f.phone, LivePage: f.live,
		AwaitsBuild: f.awaitsBuild, Plan: previewPlanRef(f.id), Judging: f.judging, JudgeWait: f.judgeWait,
		JudgeDue: f.judgeDue, AskTaken: f.taken, JudgeLeft: f.judgeLeft, Stalled: f.stalled,
	}

	if f.replay != nil {
		c.Extra.GateReplay = f.replay
	}

	if f.limitWait {
		c.NextStep, c.Wait = tracker.StepChecks, "the checks step waits for its own limit: 2 of 2 busy, held by #1385, #1407"
		c.Decided = &tracker.Decided{Step: tracker.StepChecks, Reason: c.Wait, At: previewAgo("4m")}
	}

	if f.groom != nil {
		c.Docs[tracker.DocGroom] = rawJSON(f.groom)
		for _, fix := range f.groom.Fix {
			c.Files = append(c.Files, fix.Path)
		}
	}

	if f.result != nil {
		c.Docs[tracker.DocResult] = rawJSON(f.result)
	}

	for k := range f.steps {
		s := &f.steps[k]

		st := tracker.Step{ID: f.id*100 + int64(k), Item: f.id, Attempt: 1, Step: s.step, Round: max(s.round, 1), Role: s.role,
			Model: s.model, Started: previewAgo(s.age) - int64(s.minutes)*60, Result: s.result, Output: s.out, Tokens: s.tokens,
			Minutes: s.minutes}
		if s.result != "" {
			st.Ended = previewAgo(s.age)
		}

		c.Artifacts = append(c.Artifacts, stepShots(&st, images, s)...)
		c.Steps = append(c.Steps, st)
	}

	if f.ask != nil {
		a := *f.ask
		a.Item, a.Step = f.id, c.Steps[len(c.Steps)-1].ID
		c.Asks = []tracker.Ask{a}
	}

	c.Comments = f.comments
	c.Actions = f.actions
	c.Events = f.feed(f.events, 0)
	c.Calls = f.feed(f.calls, len(f.events))

	if f.attached {
		c.Artifacts = append(c.Artifacts, uploads(f.id, c.Created, images, docs)...)
	}

	c.Banter = tracker.BanterRows(&c)
	tracker.Summarize(&c)

	return c
}

func stepShots(st *tracker.Step, images []string, s *fixtureStep) []tracker.Artifact {
	kind := tracker.ArtShot

	switch st.Step {
	case tracker.StepMockup:
		kind = tracker.ArtMockup
	case tracker.StepDesign:
	default:
		return nil
	}

	var names []string

	switch {
	case s.sides:
		names = []string{beforeShot, afterShot}
	case s.variants:
		names = []string{beforeShot, variantA, variantB, variantC}
	case s.grid:
		names = gridShots()
	}

	paths := images
	if names != nil {
		if len(images) == 0 {
			return nil
		}

		paths = make([]string, len(names))
		for n, name := range names {
			paths[n] = filepath.Join(filepath.Dir(images[0]), name)
		}
	}

	out := make([]tracker.Artifact, 0, len(paths))
	for n, img := range paths {
		out = append(out, tracker.Artifact{ID: st.ID*10 + int64(n), Item: st.Item, Step: st.ID, Kind: kind, Path: img})
	}

	return out
}

func uploads(id, at int64, images, docs []string) []tracker.Artifact {
	out := make([]tracker.Artifact, 0, len(images)+len(docs))
	for n, p := range images {
		out = append(out, tracker.Artifact{ID: id*1000 + int64(n), Item: id, Kind: tracker.ArtShot, Path: p, At: at})
	}

	for n, p := range docs {
		out = append(out, tracker.Artifact{ID: id*1000 + 100 + int64(n), Item: id, Kind: tracker.ArtDoc, Path: p, Label: filepath.Base(p), At: at})
	}

	return out
}

func rawJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}

	return raw
}

func previewShapes() (small, ui, major tracker.Shape) {
	return tracker.Shape{Review: tracker.ReviewSonnet, Rounds: 1, Design: tracker.DesignNone, Land: tracker.LandAuto},
		tracker.Shape{Plan: true, Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignCheck, Land: tracker.LandAuto},
		tracker.Shape{Plan: true, Review: tracker.ReviewOpus, Rounds: 3, Design: tracker.DesignMockup, Land: tracker.LandAuto}
}

func previewGroom(size string, files ...string) *tracker.Groom {
	g := &tracker.Groom{Cause: "The refusal drops the command it judged.", Size: size, DoneWhen: previewDone("the refusal names the command")}
	for _, p := range files {
		g.Fix = append(g.Fix, tracker.Fix{Path: p, Change: "name the command"})
	}

	return g
}

// The bulk fixtures: the real board holds about this many open and settled issues.
const (
	previewBulkStart   = 1000
	previewBulkOpen    = 100
	previewBulkSettled = 450
)

// previewBulk is open queued issues, then settled ones, with ids from start and titles longer than a line at 430px.
func previewBulk(start int64, open, settled int) []fixtureIssue {
	kinds := []tracker.Category{tracker.CategoryBug, tracker.CategoryFriction, tracker.CategorySecurity}
	origins := []string{"user", "steward", "task:DEMO-104", "review:930", "area:designer", "area:mechanic"}
	subjects := []string{
		"The Board cuts the title of a queued issue and hides its author behind the kind badge",
		"A refusal of the bash gate names no command when the pipe holds more than one stage",
		"Worktree holder keeps the edits of a dropped issue until patrol restarts and finds no issue",
		"Crew tiles on the wide page wrap a long member nick over the status dot at four columns",
		"app/internal/runner/worktree_holder_cleanup_after_a_dropped_issue_with_edits_test.go fails",
	}
	small, _, _ := previewShapes()
	out := make([]fixtureIssue, 0, open+settled)

	for k := range open + settled {
		n := k % len(subjects)
		f := fixtureIssue{
			id: start + int64(k), kind: kinds[k%len(kinds)], origin: origins[k%len(origins)],
			title: fmt.Sprintf("%s (case %d)", subjects[n], k+1),
		}

		switch {
		case k < open && k%2 == 0:
			f.state, f.age = tracker.StateNew, fmt.Sprintf("%dm", 1+k)
		case k < open:
			f.state, f.age, f.size, f.shape = tracker.StateGroomed, fmt.Sprintf("%dh", 1+k/4), tracker.SizeS, small
			f.groom = previewGroom(tracker.SizeS, "app/internal/web/preview.go")
		default:
			j := k - open
			f.age, f.closed = fmt.Sprintf("%dd", 1+j/20+1), fmt.Sprintf("%dh", 1+j*3)

			switch j % 3 {
			case 0:
				f.state, f.landed, f.shape = tracker.StateDone, "9287475", small
				f.result = &tracker.Result{Subject: "Keep the page token across restarts", Lines: []string{"the page token survives a restart"}}
			case 1:
				f.state = tracker.StateWontfix
			default:
				f.state, f.into = tracker.StateMerged, 99
			}
		}

		out = append(out, f)
	}

	return out
}

// previewChatter is n comments on an item, oldest first, a banter longer than one window with the ones around it.
func previewChatter(item, now int64, n int) []tracker.Comment {
	out := make([]tracker.Comment, 0, n)

	for k := range n {
		author := "user"
		if k%2 == 1 {
			author = tracker.RoleLead
		}

		out = append(out, tracker.Comment{ID: int64(10 + k), Item: item, At: now - 86400 + int64(k)*900, Author: author,
			Body: fmt.Sprintf("Note %d on the holder: %s", k+1, strings.Repeat("it stays held. ", 1+k%3))})
	}

	return out
}

// previewIssueSet covers every issue state and step the page draws, with every version of each issue's groom and result.
func previewIssueSet(images, docs []string) (cards []tracker.ItemView, history map[int64]map[string][]tracker.DocVersion) {
	small, ui, major := previewShapes()
	now := PreviewNow()
	final := func(reloadOn bool) []tracker.Option {
		return []tracker.Option{{Key: "Land", Label: "merge the change", Action: tracker.ActLand},
			{Key: "Land and reload", Label: "reload patrol right after the land", Action: tracker.ActLand, Switch: true, On: reloadOn},
			{Key: "Rework", Label: "send it back with a comment", Action: tracker.ActReply}, {Key: "Drop", Label: "close the issue", Action: tracker.ActDrop}}
	}
	mockup := []tracker.Option{{Key: "Approve", Label: "use this mockup", Action: tracker.ActApprove},
		{Key: "Change", Label: "send it back with a comment", Action: tracker.ActReply}, {Key: "Drop", Label: "close the issue", Action: tracker.ActDrop}}

	env := &issueEnv{small: small, ui: ui, major: major, now: now, final: final, mockup: mockup}
	fixtures := slices.Concat(previewIssuesOpen(env), previewIssuesLater(env), previewPullIssues(now))

	cards = make([]tracker.ItemView, 0, len(fixtures)+previewBulkOpen+previewBulkSettled)

	fixtures = slices.Concat(fixtures, previewBulk(previewBulkStart, previewBulkOpen, previewBulkSettled))
	history = make(map[int64]map[string][]tracker.DocVersion, len(fixtures))
	expected := previewExpectedByItem(now)

	for k := range fixtures {
		f := &fixtures[k]
		if f.groom != nil && (f.id == 97 || f.id == previewLandedIssue) {
			f.grooms = []*tracker.Groom{previewDraftGroom(f.groom)}
		}

		card := f.card(images, docs)
		card.Expect = expected[f.id]
		cards = append(cards, card)
		history[f.id] = f.history()
	}

	return cards, history
}

// issueEnv is what the issue fixtures draw on.
type issueEnv struct {
	small, ui, major tracker.Shape
	now              int64
	final            func(reloadOn bool) []tracker.Option
	mockup           []tracker.Option
}

// previewIssuesOpen are the issues from the new one to the one in work.
func previewIssuesOpen(e *issueEnv) []fixtureIssue {
	small, ui, now := e.small, e.ui, e.now

	return []fixtureIssue{
		{id: 101, kind: tracker.CategoryFriction, origin: "user", title: "Header nav should follow the hand", state: tracker.StateNew, age: "2m", phone: true,
			body:  "A second tap on a nav tab scrolls its page to the top. It should keep the scroll and the open description.",
			steps: []fixtureStep{{step: tracker.StepGroom, role: tracker.RoleLead, age: "1m"}}},
		{id: previewGroomIssue, kind: tracker.CategoryFriction, origin: "user", title: "Badge counts the folded rows too", state: tracker.StateAsking, age: "45m",
			steps: []fixtureStep{{step: tracker.StepGroom, role: tracker.RoleLead, model: "opus", result: tracker.ResQuestion, age: "30m", minutes: 2, tokens: 40000}},
			ask:   previewGroomAsk(now - 1800)},
		{id: 100, kind: tracker.CategoryBug, origin: "task:DEMO-104", title: "repos-sync wants the full repo path", state: tracker.StateNew, age: "5m"},
		{id: 99, kind: tracker.CategoryBug, origin: "review:930", title: "Hook refuses a plain git log", state: tracker.StateGroomed, size: tracker.SizeS,
			age: "1h", shape: small, groom: previewGroom(tracker.SizeS, "app/internal/gate/hook.go"), causedBy: 84, missedBy: tracker.Misses()[0],
			whyWait: "waits for guard's approval after groom", approvals: previewApprovals(99)},
		{id: 98, kind: tracker.CategoryFriction, origin: "area:mechanic", title: "Coder retries a denied Edit", state: tracker.StateWaiting, size: tracker.SizeM,
			age: "3h", shape: ui, waiting: tracker.Waiting{Reason: tracker.WaitDep, Ref: "#97 #99"},
			whyWait: "waits for #99 to be done, #97 to land", groom: previewGroom(tracker.SizeM, ".claude/worker/brief.md")},
		{id: 97, kind: tracker.CategoryBug, origin: "steward", title: "Worktree holder keeps a dropped issue's edits", state: tracker.StateWorking, size: tracker.SizeM,
			age: "40m", sketch: "busy", shape: ui, attached: true,
			body: "A dropped issue leaves its worktree held, so the next issue starts on edits nobody wants.\n\n" +
				"1. Drop an issue in `code` with edits in its worktree.\n2. Start another issue.\n3. The holder still names the dropped one.\n\n" +
				"The edits stay under `app/internal/runner/testdata/worktree_holder_cleanup_after_a_dropped_issue_with_edits/expected.golden.json`.\n\n" +
				"```\nrunner: worktree steward-i96: held by issue 96, which is wontfix; the edits of 12 files were kept and no session will commit them\n" +
				"runner: start code of issue 97: worktree busy\n```\n\n" +
				strings.Repeat("The board shows the worktree as held until patrol restarts. ", 8),
			groom: previewGroom(tracker.SizeM, "app/internal/runner/worktree.go", "ui/src/pages/steward/board.tsx",
				"app/internal/runner/holder.go", "app/internal/runner/holder_test.go", "app/internal/tracker/state.go", "app/internal/tracker/state_test.go",
				"app/internal/web/preview.go", "ui/src/pages/steward/issue-card.tsx", "ui/src/pages/steward/shared.tsx", "ui/src/lib/cards.ts",
				"ui/src/lib/types.ts", "docs/ui/design.md"),
			comments: append(previewChatter(97, now, 18), tracker.Comment{ID: 4, At: now - 1800, Author: "user", FromPhone: true, Body: strings.Repeat("The holder is kept after the issue is dropped, so the next issue that takes the same worktree starts on edits nobody wants. ", 4) +
				"\n\n" + strings.Repeat("It should release the worktree with the drop, and the board should stop showing the worktree as held. ", 5) +
				"\n\n" + strings.Repeat("Check the restart case too: patrol comes back up and finds the holder with no issue behind it. ", 5)}),
			steps: []fixtureStep{
				{step: tracker.StepTriage, role: tracker.RoleLead, model: "sonnet", result: tracker.ResAccept, age: "39m", minutes: 1, tokens: 12000,
					out: tracker.Output{Report: "A real bug: the drop never reaches the holder. No open issue covers it."}},
				{step: tracker.StepGroom, role: tracker.RoleLead, model: "opus", result: tracker.ResGroomed, age: "38m", minutes: 1, tokens: 52000,
					out: tracker.Output{Report: "The drop closes the issue and leaves the holder row.\n\n- `worktree.go` releases the worktree with the drop\n- the board stops showing it as held"}},
				{step: tracker.StepPlan, role: tracker.RoleArchitect, model: "sonnet", result: tracker.ResPlan, age: "35m", minutes: 2, tokens: 41000},
				{step: tracker.StepMockup, role: tracker.RoleDesigner, model: "opus", result: tracker.ResDone, age: "34m", minutes: 1, tokens: 38000, variants: true},
				{step: tracker.StepMockup, role: tracker.RoleDesigner, model: "opus", result: tracker.ResDone, age: "33m", minutes: 1, round: 2, tokens: 21000},
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "25m", minutes: 8, tokens: 120000,
					out: tracker.Output{Subject: "Drop a worktree's holder with its edits"}},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "22m", minutes: 2},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResFindings, age: "18m", minutes: 3, tokens: 70000,
					out: tracker.Output{Findings: []contract.Finding{{Check: "correctness", Severity: contract.SeverityBlocker, Path: "app/internal/runner/worktree.go", Line: 88, Text: "a failed remove keeps the branch", Confidence: 95, Verified: true}}}},
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", round: 2, age: "5m"},
			},
			actions: []tracker.Action{{ID: 49, At: now - 900, Text: "Run the old binary once before the review.",
				Bind: "before:review", Command: "make run", Dir: "/repo", State: "open", Held: true}},
			events: []fixtureEvent{
				{kind: tracker.EventGroomed, actor: tracker.RoleLead, age: "39m", payload: `{"version":1,"size":"M"}`},
				{kind: tracker.EventState, actor: tracker.RolePatrol, age: "37m", payload: `{"from":"groomed","to":"working","waiting":{}}`},
				{kind: tracker.EventDoc, actor: tracker.RoleArchitect, age: "34m", payload: `{"kind":"plan","version":1}`},
				{kind: tracker.EventProblem, actor: tracker.RolePatrol, age: "20m", text: "checks: rerun after a patrol restart", payload: `{}`},
				{kind: tracker.EventRetried, actor: "user", age: "6m", payload: `{"step":"code","after":4}`},
				{kind: tracker.EventProblem, actor: tracker.RolePatrol, age: "4m", text: "needs you: review found the same blocker twice", payload: `{}`},
			}},
	}
}

func previewGuardCheck(now int64) []tracker.Action {
	return []tracker.Action{{ID: 46, At: now - 7200, Text: "Start `preview selfdiff`, reload a second tab and see it reconnect.",
		Command: "make check", Dir: "/repo", Bind: "after:land", State: "open", Agent: "guard", Due: now + 2*86400,
		On: &tracker.EventBind{Kind: tracker.EventPrepared, Count: 10}, Seen: 4}}
}

// previewIssuesLater are the issues in work, waiting, held and settled.
func previewIssuesLater(e *issueEnv) []fixtureIssue {
	small, ui, major, now, final, mockup := e.small, e.ui, e.major, e.now, e.final, e.mockup
	raised := small
	raised.Review = tracker.ReviewNone

	return []fixtureIssue{
		{id: 90, kind: tracker.CategoryFriction, origin: "area:designer", title: "Crew tiles cut long titles at wide", state: tracker.StateWorking,
			size: tracker.SizeS, age: "25m", sketch: "open", shape: raised, groom: previewGroom(tracker.SizeS, "ui/src/crew/tiles.tsx"),
			events: []fixtureEvent{{kind: tracker.EventGranted, actor: tracker.RoleCoder, age: "10m",
				payload: `{"files":["ui/src/features/crew/tiles-overflow-title.test.tsx","app/internal/web/preview_fixtures_crew_tiles.go"]}`}},
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "haiku", result: tracker.ResDone, age: "12m", minutes: 3, tokens: 30000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "8m", minutes: 1},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", age: "1m"},
			}},
		{id: 104, kind: tracker.CategoryBug, origin: "steward", title: "Checks run twice on a rebased lane", state: tracker.StateWorking,
			size: tracker.SizeS, age: "30m", shape: small, breakage: true, groom: previewGroom(tracker.SizeS, "app/internal/runner/checks.go"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "16m", minutes: 4, tokens: 40000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "12m", minutes: 1},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "sonnet", result: tracker.ResClean, age: "9m", minutes: 2, tokens: 30000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, age: "1m"},
			},
			approvals: previewApprovals(104)},
		{id: 107, kind: tracker.CategoryFriction, origin: "user", title: "Queued rows lose their age at narrow", state: tracker.StateWorking,
			size: tracker.SizeS, age: "40m", shape: small, frozen: tracker.StepChecks, heldFor: []int64{104},
			groom: previewGroom(tracker.SizeS, "ui/src/pages/leader/board.tsx"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "3m", minutes: 5, tokens: 45000},
			}},
		{id: 105, kind: tracker.CategoryBug, origin: "steward", title: "Preview keeps a stale port after a stop", state: tracker.StateWorking,
			size: tracker.SizeS, age: "28m", shape: small, limitWait: true, groom: previewGroom(tracker.SizeS, "app/internal/runner/preview.go"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "5m", minutes: 3, tokens: 35000},
			}},
		{id: 108, kind: tracker.CategoryFriction, origin: "user", title: "Duty station hides the age of its duty", state: tracker.StateWorking,
			size: tracker.SizeS, age: "50m", shape: ui, groom: previewGroom(tracker.SizeS, "ui/src/pages/steward/hero.tsx"),
			stalled: &tracker.Stall{Since: now - 1200, Reason: "preview: preview exited: exit status 2"},
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "40m", minutes: 4, tokens: 40000},
				{step: tracker.StepMockup, role: tracker.RoleDesigner, model: "opus", result: tracker.ResDone, age: "20m", minutes: 5, tokens: 80000,
					out: tracker.Output{Report: "The age of the duty sits under its name on the board station."}},
			},
			ask: &tracker.Ask{ID: 15, At: now - 1200, Question: "The age of the duty sits under its name on the board station.", Options: mockup,
				Answered: now - 600, AnswerKey: "Approve", By: tracker.AuthorDeputy, Basis: []string{tracker.AuthorDeputy}},
			calls: []fixtureEvent{{kind: tracker.EventExpert, actor: tracker.AuthorDeputy, age: "10m",
				payload: fmt.Sprintf(`{"agent":%q,"model":%q,"tokens":42000,"minutes":2,"verdict":{"result":"passed",`+
					`"pick":"use this mockup","reason":"The age reads at every width and nothing else moves","decides":"no"}}`,
					tracker.AuthorDeputy, agents.Of(tracker.AuthorDeputy).Model)}}},
		{id: 110, kind: tracker.CategoryFriction, origin: "user", title: "Hero keeps room for the mini strip", state: tracker.StateWorking,
			size: tracker.SizeS, age: "12m", shape: ui, preparing: tracker.StepDesign, whyWait: "builds the preview before the design step",
			live:  &tracker.LivePage{State: tracker.LiveStarting},
			groom: previewGroom(tracker.SizeS, "ui/src/pages/steward/hero.tsx"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "6m", minutes: 3, tokens: 40000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "4m", minutes: 1},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "1m", minutes: 1, tokens: 39000},
			}},
		{id: 96, kind: tracker.CategoryFriction, origin: "user", title: "Steward hero shows the running duty", state: tracker.StateAsking, size: tracker.SizeL,
			age: "2h", sketch: "due", shape: major, groom: previewPageGroom(tracker.SizeL),
			live: &tracker.LivePage{State: tracker.LiveUp, URL: previewMockupLive},
			steps: []fixtureStep{
				{step: tracker.StepPlan, role: tracker.RoleArchitect, model: "opus", result: tracker.ResPlan, age: "100m", minutes: 3, tokens: 60000},
				{step: tracker.StepMockup, role: tracker.RoleDesigner, model: "opus", result: tracker.ResDone, age: "20m", minutes: 6, tokens: 90000,
					out: tracker.Output{Report: "The duty stands at the board station with its name and age."}},
			},
			ask: &tracker.Ask{ID: 11, At: now - 1200, Question: previewMockupQuestion("The duty stands at the board station with its name and age."),
				Options: mockup}, approvals: previewApprovals(96),
			judging: true, events: []fixtureEvent{{kind: tracker.EventDeputyVerdict, actor: tracker.AuthorDeputy, age: "2m",
				payload: `{"ask":11,"approver":"sage","state":"asked"}`}}},
		{id: 103, kind: tracker.CategoryFriction, origin: "user", title: "Steward hero shows the running duty at wide", state: tracker.StateAsking,
			size: tracker.SizeM, age: "90m", sketch: "open", shape: ui, groom: previewGroom(tracker.SizeM, "ui/src/pages/steward/hero.tsx"),
			steps: []fixtureStep{{step: tracker.StepMockup, role: tracker.RoleDesigner, age: "15m", result: tracker.ResDone}},
			ask:   &tracker.Ask{ID: 14, At: now - 900, Question: "The chat is open to redraw the mockup.", Options: mockup}},
		{id: 85, kind: tracker.CategoryFriction, origin: "user", title: "Duty age has three places to stand", state: tracker.StateAsking,
			size: tracker.SizeM, age: "35m", shape: ui, groom: previewGroom(tracker.SizeM, "ui/src/pages/steward/hero.tsx"),
			live: &tracker.LivePage{State: tracker.LiveFailed, Reason: "the preview binary did not build"},
			steps: []fixtureStep{{step: tracker.StepMockup, role: tracker.RoleDesigner, model: "opus", result: tracker.ResQuestion, age: "10m",
				minutes: 6, tokens: 90000, grid: true}},
			ask: &tracker.Ask{ID: 18, At: now - 600, Question: "Where does the duty age stand?\n- A: under the name\n- B: beside the name\n- C: in the corner",
				Options: []tracker.Option{{Key: "A", Label: "under the name", Action: tracker.ActReply},
					{Key: "B", Label: "beside the name", Action: tracker.ActReply}, {Key: "C", Label: "in the corner", Action: tracker.ActReply}}}},
		{id: 95, kind: tracker.CategorySecurity, origin: "area:guard", title: "Workers can rename _work/.git", state: tracker.StateAsking, size: tracker.SizeS,
			age: "3h", shape: tracker.Shape{Review: tracker.ReviewOpus, Rounds: 1, Design: tracker.DesignNone, Land: tracker.LandTap, Reload: true},
			groom: previewGroom(tracker.SizeS, ".claude/worker/settings.json"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "50m", minutes: 4, tokens: 50000,
					out: tracker.Output{Subject: "Deny moving _work/.git", Lines: []string{"a worker can no longer move _work/.git"}}},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "45m", minutes: 1},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "40m", minutes: 2, tokens: 55000,
					out: tracker.Output{Findings: []contract.Finding{{Check: "prose", Severity: contract.SeverityNit, Text: "the rule could name .git.bak too", Confidence: 85}}}},
			},
			ask: &tracker.Ask{ID: 10, At: now - 2400, Question: "Deny the directory itself in .claude/worker/settings.json.\n- the rule could name .git.bak too" + previewCardLine(),
				Options: final(true)}, taken: true},
		{id: 102, kind: tracker.CategoryBug, origin: "steward", title: "Land leaves the reload to the Update button", state: tracker.StateAsking, size: tracker.SizeS,
			age: "20m", shape: small, groom: previewGroom(tracker.SizeS, "app/internal/patrol/runner.go"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "18m", minutes: 4, tokens: 45000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "14m", minutes: 1},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "sonnet", result: tracker.ResClean, age: "10m", minutes: 2, tokens: 30000},
			},
			replay: &tracker.GateReplay{Judged: 1, DefaultsError: "the build of main failed"},
			ask: &tracker.Ask{ID: 13, At: now - 15, Question: previewDefaultsQuestion("the values were not compared: the build of main failed, tree 1f2e3d4c"),
				Options: final(false), Findings: []contract.Finding{
					{Severity: contract.SeverityShould, Path: "app/internal/runner/land.go", Line: 41, Text: "the retry has no test"},
					{Severity: contract.SeverityNit, Path: "app/internal/runner/land.go", Line: 57, Text: "rename the flag to stale"},
					{Text: "not checked: the toggle reads well on a phone"},
					{Severity: contract.SeverityShould, Path: "docs/guide.md", Line: 3, Text: "the guide still names the old flag",
						Routed: "instruction #13", Instruction: 13},
				}}, judgeDue: now - 15 + int64(tracker.AnswerPause.Seconds())},
		{id: 109, kind: tracker.CategoryFriction, origin: "user", title: "Steward hero keeps the duty age", state: tracker.StateAsking, size: tracker.SizeM,
			age: "40m", shape: tracker.Shape{Plan: true, Review: tracker.ReviewOpus, Rounds: 1, Design: tracker.DesignCheck, Land: tracker.LandTap},
			groom: previewPageGroom(tracker.SizeM), live: &tracker.LivePage{State: tracker.LiveDown, Reason: "over the limit of 2 live pages"},
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "30m", minutes: 5, tokens: 60000,
					out: previewPageCode()},
				{step: tracker.StepDesign, role: tracker.RoleDesigner, model: "opus", result: tracker.ResDone, age: "22m", minutes: 3, tokens: 40000,
					sides: true, out: previewPageDesign()},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "18m", minutes: 1},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "12m", minutes: 2, tokens: 40000},
			},
			ask: &tracker.Ask{ID: 16, At: now - 600, Question: previewPageQuestion(),
				Options: final(false)}, judgeWait: "waits for patrol's reload",
			replay: &tracker.GateReplay{Judged: 1, Defaults: previewDefaults()}},
		{id: 89, kind: tracker.CategoryBug, origin: "steward", title: "Land refuses a docs-only diff", state: tracker.StateAsking, size: tracker.SizeM,
			age: "4h", shape: ui, groom: previewGroom(tracker.SizeM, "app/internal/runner/land.go"),
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "90m", minutes: 6, tokens: 80000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "85m", minutes: 2},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResFindings, age: "80m", minutes: 3, tokens: 70000,
					out: tracker.Output{Findings: []contract.Finding{{Check: "correctness", Severity: contract.SeverityBlocker, Path: "app/internal/runner/land.go", Line: 41,
						Text: "a docs-only diff skips the stale-checks rerun", Confidence: 90, Verified: true}}}},
			},
			judgeLeft: previewGateLeft,
			events: []fixtureEvent{{kind: tracker.EventDeputyTold, actor: tracker.AuthorDeputy, age: "9m",
				payload: `{"ask":12,"act":"answer","outcome":"left","why":"` + previewGateLeft + `"}`}},
			ask: &tracker.Ask{ID: 12, At: now - 600, Question: "review reached 6 rounds.\n\n\xe2\x81\xa4Continue goes on and counts the rounds anew; Skip to Land stops review and design, " +
				"checks still run, and the findings go to a new issue.\xe2\x81\xa4\n\n\xe2\x81\xa3Blockers still standing:\xe2\x81\xa3\n- app/internal/runner/land.go:41 — a docs-only diff skips the stale-checks rerun",
				Options: []tracker.Option{{Key: "Continue", Label: "go on with the rounds", Action: tracker.ActContinue},
					{Key: "Skip to Land", Label: "stop review and design", Action: tracker.ActAccept}}},
			comments: []tracker.Comment{{ID: 31, At: now - 3000, Author: "patrol", Kind: tracker.CmtDep, Refs: []int64{99}, Body: "Waits for #99: the guard approval lands first"}}},
		{id: 94, kind: tracker.CategoryBug, origin: "user", title: "Stale token after restart", state: tracker.StateDone, size: tracker.SizeS,
			age: "1d", closed: "2h", landed: "9287475", shape: small, groom: previewGroom(tracker.SizeS, "app/internal/web/web.go"),
			result: &tracker.Result{Subject: "Keep the page token across restarts",
				Lines:       []string{"the page token survives a patrol restart", "an old tab reconnects without a reload"},
				ChangedNote: "An open tab now stays signed in after a restart"},
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "3h", minutes: 5, tokens: 60000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "170m", minutes: 2},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "sonnet", result: tracker.ResClean, age: "160m", minutes: 2, tokens: 30000},
			},
			approvals: previewApprovals(94)},
		{id: 106, kind: tracker.CategoryBug, origin: "user", title: "Stale token after restart on a second tab", state: tracker.StateLanded, size: tracker.SizeS,
			age: "1d", landed: "9287475", shape: small, groom: previewGroom(tracker.SizeS, "app/internal/web/web.go"), awaitsBuild: true,
			result: &tracker.Result{Subject: "Keep the page token across restarts",
				Lines:       []string{"the page token survives a patrol restart", "an old tab reconnects without a reload"},
				ChangedNote: "A second tab now reconnects by itself after a restart"},
			steps: []fixtureStep{
				{step: tracker.StepCode, role: tracker.RoleCoder, model: "sonnet", result: tracker.ResDone, age: "3h", minutes: 5, tokens: 60000},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "170m", minutes: 2},
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "sonnet", result: tracker.ResClean, age: "160m", minutes: 2, tokens: 30000},
			},
			actions: previewGuardCheck(now)},
		{id: 84, kind: tracker.CategoryBug, origin: "user", title: "A paired phone keeps the old token", state: tracker.StateLanded, size: tracker.SizeS,
			age: "2d", landed: "9287475", shape: small,
			actions: []tracker.Action{{ID: previewLandCheck, At: now - 3600, Text: "Open the page on the phone and see it reconnect.",
				Bind: "after:land", State: "open", Tried: "no phone is paired here"}}},
		{id: 93, kind: tracker.CategoryFriction, origin: "steward", title: "Audit log truncates long commands", state: tracker.StateWontfix, age: "2d", closed: "1d",
			comments: []tracker.Comment{{ID: 3, At: now - 86400, Author: "lead", Body: "Already fixed: the log keeps the whole command."}}},
		{id: 88, kind: tracker.CategoryBug, origin: "steward", title: "Land refuses a docs-only diff: the gate", state: tracker.StateNew, age: "20m",
			parent: 89, filedBy: 89, filedStep: tracker.StepGroom},
		{id: 87, kind: tracker.CategoryBug, origin: "steward", title: "Land refuses a docs-only diff: the message", state: tracker.StateNew, age: "20m",
			parent: 89, filedBy: 89, filedStep: tracker.StepGroom},
		{id: 86, kind: tracker.CategoryFriction, origin: "steward", title: "Gate texts say a refusal twice", state: tracker.StateNew, age: "25m",
			filedBy: 89, filedStep: tracker.StepGroom},
		{id: 92, kind: tracker.CategorySecurity, origin: "steward", title: "gate never judges env -S", state: tracker.StateMerged, age: "1d", closed: "20h", into: 99},
		{id: 91, kind: tracker.CategoryBug, origin: "user", title: "Board critters vanish while a step runs", state: tracker.StateGroomed, size: tracker.SizeM,
			age: "30m", shape: ui, groom: previewGroom(tracker.SizeM, "ui/src/pages/steward/board.tsx"), attached: true,
			heldFor: []int64{104}, whyWait: "held until breakage #104 lands",
			comments: []tracker.Comment{{ID: 1, At: now - 1500, Author: "user", Body: "They should stand on the card while it runs."},
				{ID: 2, At: now - 1200, Author: "steward", Body: "Seen: the board reads no step rows. Grooming it.", ReplyTo: 1}}},
	}
}

const (
	previewPullAsks  = 112 // the issue of the pull request that waits for the user's decision
	previewPullStuck = 113 // the issue of the pull request whose checks failed

	previewPullQueued  = 114
	previewPullChecked = 115 // the issue of the pull request whose checks run
	previewPullLanded  = 116

	previewPullSHA = "5c1d0e7"
)

// previewPullIssues are the issues of the taken pull requests, one per state of a row.
func previewPullIssues(now int64) []fixtureIssue {
	shape := tracker.Shape{Pull: true, Review: tracker.ReviewOpus, Design: tracker.DesignNone, Land: tracker.LandAuto}
	review := "It retries a clone once after a lost connection, and its checks read a new script."
	refuse := tracker.Option{Key: "Refuse", Label: "Close the issue; the pull request stays open on GitHub", Action: tracker.ActDrop}

	return []fixtureIssue{
		{id: previewPullAsks, kind: tracker.CategoryFriction, origin: "user", title: "Pull request #13 by hubot", state: tracker.StateAsking,
			age: "30m", body: previewPullURL + "13", shape: shape,
			steps: []fixtureStep{{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "8m", minutes: 3,
				tokens: 60000, out: tracker.Output{Report: review}}},
			ask: &tracker.Ask{ID: 19, At: now - 480, Question: "\xe2\x81\xa4Take pull request 13 into the local main?\xe2\x81\xa4\n\n" +
				"[#13](" + previewPullURL + "13) `Retry a clone that lost the connection` by `hubot`\nGitHub check: passed, head `a1b2c3d4e5`\n\n" +
				"\xe2\x81\xa3Review:\xe2\x81\xa3\n\n" + review + "\n\n" +
				"\xe2\x81\xa3Agent, script and CI files (3):\xe2\x81\xa3\n- `.claude/agents/coder.md` +4 −1\n- `.github/workflows/ci.yml` +6 −2\n- `scripts/clone-retry` +18 −0\n\n" +
				"\xe2\x81\xa3Build and dependency files (1):\xe2\x81\xa3\n- `app/go.mod` +1 −0\n\nOther changed files: 2.\n\n" +
				"After Accept its code runs on this Mac with all your rights: in the checks, then in patrol after a reload. " +
				"A new push to the pull request asks you again.",
				Options: []tracker.Option{{Key: "Accept", Label: "Run its checks and land it in the local main", Action: tracker.ActApprove}, refuse}}},
		{id: previewPullStuck, kind: tracker.CategoryFriction, origin: "user", title: "Pull request #9 by octocat", state: tracker.StateAsking,
			age: "2h", body: previewPullURL + "9", shape: shape,
			steps: []fixtureStep{
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "70m", minutes: 2, tokens: 40000,
					out: tracker.Output{Report: "It adds the last run to the job row."}},
				{step: tracker.StepCode, role: tracker.RolePatrol, result: tracker.ResDone, age: "20m",
					out: tracker.Output{Report: "Pull request 9 is on main in the worktree; its checks follow."}},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResFailed, age: "15m", minutes: 4,
					out: tracker.Output{Report: "ui-check failed", Log: "FAIL src/features/issues/issues.test.tsx\n  expected one line, got two"}},
			},
			ask: &tracker.Ask{ID: 20, At: now - 900, Question: "\xe2\x81\xa4Pull request 9 is stuck after its checks step.\xe2\x81\xa4\n\n" +
				"[#9](" + previewPullURL + "9) `Show the job's last run beside its period and keep the row on one line at any width` by `octocat`\n" +
				"GitHub check: passed, head `0f9e8d7c6b`\n\nui-check failed\n\n" +
				"```\nFAIL src/features/issues/issues.test.tsx\n  expected one line, got two\n```\n\n" +
				"Nothing of it is in main, and no coder fixes a pull request.",
				Options: []tracker.Option{{Key: "Retry checks", Label: "Put its change on main again and run the checks", Action: tracker.ActContinue}, refuse}}},
		{id: previewPullQueued, kind: tracker.CategoryFriction, origin: "user", title: "Pull request #7 by monalisa", state: tracker.StateGroomed,
			age: "1m", body: previewPullURL + "7", shape: shape},
		{id: previewPullChecked, kind: tracker.CategoryFriction, origin: "user", title: "Pull request #5 by hubot", state: tracker.StateWorking,
			age: "20m", body: previewPullURL + "5", shape: shape,
			steps: []fixtureStep{
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "15m", minutes: 2, tokens: 30000,
					out: tracker.Output{Report: "It bumps one dependency."}},
				{step: tracker.StepCode, role: tracker.RolePatrol, result: tracker.ResDone, age: "3m",
					out: tracker.Output{Report: "Pull request 5 is on main in the worktree; its checks follow."}},
				{step: tracker.StepChecks, role: tracker.RolePatrol, age: "2m"},
			}},
		{id: previewPullLanded, kind: tracker.CategoryFriction, origin: "user", title: "Pull request #4 by monalisa", state: tracker.StateLanded,
			age: "5h", landed: previewPullSHA, body: previewPullURL + "4", shape: shape,
			result: &tracker.Result{Subject: "Say which port is taken (#4)"},
			steps: []fixtureStep{
				{step: tracker.StepReview, role: tracker.RoleReviewer, model: "opus", result: tracker.ResClean, age: "4h", minutes: 2, tokens: 30000,
					out: tracker.Output{Report: "It names the port in the error."}},
				{step: tracker.StepCode, role: tracker.RolePatrol, result: tracker.ResDone, age: "3h"},
				{step: tracker.StepChecks, role: tracker.RolePatrol, result: tracker.ResPassed, age: "3h", minutes: 4},
			}},
	}
}

// previewTalk is the steward's rows with a pair of a planner, a coder, a review and a rollout, newest first.
func previewTalk(now int64) []TalkRow {
	return append([]TalkRow(nil),
		TalkRow{At: now - 8, Session: "DEMO-101", Text: "task show DEMO-101", Answer: "stage parts · 2 parts"},
		TalkRow{At: now - 12, Session: "DEMO-101:pictures", Text: "make check-app", Answer: "ok · 41 tests passed"},
		TalkRow{At: now - 16, Session: "review:7", Text: "review findings 7", Answer: "3 open findings"},
		TalkRow{At: now - 24, Session: "rollout:pictures:stage:v1.2.3", Text: "rollout check pictures stage",
			Answer: "pods ok: 3/3 ready"},
		TalkRow{At: now - 30, Session: "DEMO-101", In: true, From: "DEMO-101:pictures", Text: "plan step 2 is done"},
	)
}

const previewPullURL = "https://github.com/octo/patrol/pull/"

// previewDeputy is the deputy at level 2 with a run in progress, each outcome, a verdict still hidden and every list.
func previewDeputy(now int64) *DeputyBoard {
	const titleRename, titleDuty = "Workers can rename _work/.git", "Duty station hides the age of its duty"

	nick := agents.Of(tracker.AuthorDeputy).Nick

	verdict := func(by string, level int, ago, tokens int64, pick, reason string, facts ...DeputyFact) DeputyVerdict {
		return DeputyVerdict{Approver: by, Level: level, Started: now - ago - 120, Ended: now - ago, Tokens: tokens, Result: "passed",
			Model: agents.Of(by).Model, Pick: pick, Reason: reason, Facts: facts}
	}

	return &DeputyBoard{
		Level: "2",
		Levels: []DeputyLevelRow{
			{Level: "off", Does: "Every ask stays yours"},
			{Level: "1", Does: "S and M grooms on steward's verdict, plain lands by rule", Tokens: 38000, Measured: true},
			{Level: "2", Does: "L grooms and step questions on steward's verdict; every other land with no path of rights on " + nick +
				"'s own verdict", Tokens: 112000, Measured: true},
			{Level: "3", Does: "On " + nick + "'s own verdict: lands with paths of rights off the short list, disputed designs, mockups, " +
				"capped rounds and stuck steps"},
		},
		Judging: []DeputyRun{{Ask: 11, Item: 96, Title: "Steward hero shows the running duty", Approver: tracker.AuthorDeputy,
			Since: now - 140}},
		Waiting: []DeputyWait{{Ask: 16, Item: 109, Title: "Board drops a group on reload", Why: "waits for patrol's reload",
			Since: now - 90}},
		Decisions: []DeputyDecision{
			{Ask: 11, Item: 96, Title: "Steward hero shows the running duty", Step: tracker.StepMockup, Act: tracker.ToldAnswer,
				Outcome: "judged", Hidden: true, By: []string{tracker.AuthorDeputy}, Tokens: 21000, At: now - 140},
			{Ask: 15, Item: 108, Title: titleDuty, Step: tracker.StepMockup, Act: tracker.ToldAnswer, Outcome: tracker.ToldDid,
				Pick: "use this mockup", By: []string{tracker.AuthorDeputy}, Why: "The age reads at every width and nothing else moves",
				Tokens: 42000, At: now - 600},
			{Ask: 10, Item: 95, Title: titleRename, Step: tracker.StepReview, Act: tracker.ToldAnswer, Outcome: tracker.ToldLeft,
				By: []string{tracker.AuthorDeputy}, Why: tracker.WhyTaken, Tokens: 19000, At: now - 2200},
			{Ask: 17, Item: 110, Title: "Hook names the command it refuses", Step: tracker.StepReview, Act: tracker.ToldAnswer,
				Outcome: tracker.ToldLeft, Why: "app/internal/gate/hook.go: it is on the short list of paths only you land", At: now - 2400},
			{Ask: 18, Item: 111, Title: "Sweep drops old shots by age", Step: tracker.StepReview, Act: tracker.ToldAnswer,
				Outcome: tracker.ToldLeft, By: []string{tracker.AuthorDeputy}, Why: "deputy is unsure", Tokens: 24000, At: now - 2600},
			{ID: 8, Item: 98, Title: "Coder retries a denied Edit", Act: tracker.ToldIdle, Outcome: tracker.ToldLeft,
				Why: "comment 41 has no answer for 25 min", At: now - 3000},
			{ID: 7, Item: 105, Title: "Preview keeps a stale port after a stop", Step: tracker.StepChecks, Act: tracker.ToldRetry,
				Outcome: tracker.ToldDid, Why: "no step for 24 min", At: now - 4100},
			{Ask: 9, Item: 99, Title: "Hook refuses a plain git log", Step: tracker.StepGroom, Act: tracker.ToldAnswer, Outcome: tracker.ToldDid,
				Pick: "start the work", By: []string{tracker.RoleSteward}, Why: "The fix is one pattern and its test", Tokens: 14000, At: now - 5200},
			{Ask: 7, Item: 94, Title: "Landed rows keep their spinner", Step: tracker.StepReview, Act: tracker.ToldAnswer,
				Outcome: tracker.ToldDid, Pick: "merge the change", Why: "by rule at level 1", At: now - 89900},
			{ID: 6, Item: 92, Title: "Lane keeps a dead preview", Step: tracker.StepCode, Act: tracker.ToldRetry, Outcome: tracker.ToldDid,
				Why: "no step for 31 min", At: now - 93000},
			{Ask: 6, Item: 93, Title: "The wait line says who holds the lane", Step: tracker.StepReview, Act: tracker.ToldAnswer,
				Outcome: tracker.ToldDid, Pick: "send it back with a comment", By: []string{tracker.AuthorDeputy},
				Why: "The new script is not in the allowlist test", Tokens: 31000, At: now - 97000},
			{ID: 5, Item: 97, Title: "A new issue waits with the intake on", Act: tracker.ToldIdle, Outcome: tracker.ToldWould,
				Why: "new for 40 min with the intake on", At: now - 130000},
			{Ask: 5, Item: 91, Title: "Old groups show an empty head", Step: tracker.StepGroom, Act: tracker.ToldAnswer,
				Outcome: "judged", Pick: "start the work", By: []string{tracker.RoleSteward}, Why: "Small and clear", Tokens: 12000, At: now - 179000},
			{ID: 4, Item: 90, Title: "Crew tiles cut long titles at wide", Step: tracker.StepGroom, Act: tracker.ToldRetry,
				Outcome: tracker.ToldDid, Why: "no step for 22 min", At: now - 3*86400},
			{Ask: 3, Item: 89, Title: "The groom names its files twice", Step: tracker.StepGroom, Act: tracker.ToldAnswer,
				Outcome: tracker.ToldLeft, Why: "the user approves the issue after its groom", At: now - 260000},
		},
		TodayTokens: 96000,
		History: []DeputyDialogue{
			{Ask: 11, Item: 96, Title: "Steward hero shows the running duty", Step: tracker.StepMockup, Asked: now - 1200, Tokens: 21000,
				Question: "The duty stands at the board station with its name and age.",
				Verdicts: []DeputyVerdict{{Approver: tracker.AuthorDeputy, Level: 3, Started: now - 140, Hidden: true}},
				Outcome:  tracker.OutcomeOpen},
			{Ask: 10, Item: 95, Title: titleRename, Step: tracker.StepReview, Asked: now - 2500, Tokens: 19000,
				Question: "Land the deny rule?", Told: tracker.ToldLeft, Why: tracker.WhyTaken,
				Verdicts: []DeputyVerdict{{Approver: tracker.AuthorDeputy, Level: 2, Started: now - 2420, Ended: now - 2300, Tokens: 19000,
					Hidden: true}},
				Outcome: tracker.OutcomeOpen},
			{Ask: 17, Item: 110, Title: "Hook names the command it refuses", Step: tracker.StepReview, Asked: now - 2450,
				Question: "Land the change?", Told: tracker.ToldLeft,
				Why: "app/internal/gate/hook.go: it is on the short list of paths only you land", Outcome: tracker.OutcomeOpen},
			{Ask: 18, Item: 111, Title: "Sweep drops old shots by age", Step: tracker.StepReview, Asked: now - 2900, Tokens: 24000,
				Question: "Land the change?", Told: tracker.ToldLeft, Why: "deputy is unsure",
				Verdicts: []DeputyVerdict{verdict(tracker.AuthorDeputy, 2, 2610, 24000, "unsure", "No fact says whether an open ask still needs the shot",
					DeputyFact{Path: "app/internal/sweep/shots.go", Fact: "it reads the age alone"})},
				Outcome: tracker.OutcomeOpen},
			{Ask: 15, Item: 108, Title: titleDuty, Step: tracker.StepMockup, Asked: now - 1200, Tokens: 42000,
				Question: "The age of the duty sits under its name on the board station.",
				Verdicts: []DeputyVerdict{verdict(tracker.AuthorDeputy, 3, 620, 42000, "use this mockup", "The age reads at every width and nothing else moves",
					DeputyFact{Path: "docs/ui/pages/hero.md", Fact: "a station line has one row"}, DeputyFact{Path: "shot 1", Fact: "the age is under the name"})},
				Told: tracker.ToldDid, Why: "on the verdict of deputy at level 3", Answered: now - 600, By: tracker.AuthorDeputy,
				Grounds: "on " + nick + "'s verdict", Answer: "use this mockup", Outcome: tracker.OutcomeOpen},
			{Ask: 9, Item: 99, Title: "Hook refuses a plain git log", Step: tracker.StepGroom, Asked: now - 5400, Tokens: 14000,
				Question: "Start the work on this card?",
				Verdicts: []DeputyVerdict{verdict(tracker.RoleSteward, 1, 5210, 14000, "start the work", "The fix is one pattern and its test")},
				Told:     tracker.ToldDid, Answered: now - 5200, By: tracker.AuthorDeputy, Grounds: "on steward's verdict", Answer: "start the work",
				Outcome: tracker.OutcomeLanded},
			{Ask: 7, Item: 94, Title: "Landed rows keep their spinner", Step: tracker.StepReview, Asked: now - 90000, Tokens: 0,
				Question: "Land the change?", Told: tracker.ToldDid, Why: "by rule at level 1", Answered: now - 89900, By: tracker.AuthorDeputy,
				Grounds: "by rule", Answer: "merge the change", Outcome: tracker.OutcomeLanded},
			{Ask: 6, Item: 93, Title: "The wait line says who holds the lane", Step: tracker.StepReview, Asked: now - 98000, Tokens: 31000,
				Question: "Land the change?",
				Verdicts: []DeputyVerdict{verdict(tracker.AuthorDeputy, 2, 97000, 31000, "send it back with a comment",
					"The new script is not in the allowlist test", DeputyFact{Path: "scripts/lane", Fact: "it is new and no test names it"})},
				Told: tracker.ToldDid, Answered: now - 96900, By: tracker.AuthorDeputy, Grounds: "on " + nick + "'s verdict",
				Answer: "send it back with a comment", Text: "Add scripts/lane to the allowlist test", Outcome: tracker.OutcomeReworked},
			{Ask: 5, Item: 91, Title: "Old groups show an empty head", Step: tracker.StepGroom, Asked: now - 180000, Tokens: 12000,
				Question: "Start the work on this card?",
				Verdicts: []DeputyVerdict{verdict(tracker.RoleSteward, 1, 179000, 12000, "start the work", "Small and clear")},
				Answered: now - 170000, By: tracker.AuthorUser, Answer: "close the issue", Outcome: tracker.OutcomeOtherwise},
			{Ask: 3, Item: 89, Title: "The groom names its files twice", Step: tracker.StepGroom, Asked: now - 260000,
				Question: "Start the work on this card?", Told: tracker.ToldLeft, Why: "the user approves the issue after its groom",
				Answered: now - 255000, By: tracker.AuthorUser, Answer: "start the work", Outcome: tracker.OutcomeLanded},
		},
		Summaries:     previewSummaries(now),
		SummaryTokens: 6000,
		SummaryOff:    "nothing new since the last one",
		Recheck:       previewRecheck(now),
	}
}

// previewSummaries is an unread summary with every section and three read ones, the oldest without an opening.
func previewSummaries(now int64) []DeputySummary {
	const (
		waiting, mistakes, landed = "waiting", "mistakes", "landed"
		decided, stops            = "decided", "stops"
	)

	written := now - 720

	return []DeputySummary{
		{ID: 4, Since: written - 9*3600, Until: written, Cause: tracker.SummaryReturn, At: written, Tokens: 6000,
			Opening: "While the Sloth on the Throne lay in his rest, my eye did not close: the works are done, yet after my own Land one deed was cast back to rework.",
			Lines: []DeputySummaryLine{
				{Section: waiting, Items: []int64{103}, Ask: 14, At: now - 6*3600, Text: "Your will alone chooses the mockup for the duty in the wide hero"},
				{Section: waiting, Items: []int64{95}, Ask: 10, At: now - 4*3600, Text: "None but you may allow this Land: it changes a deny rule"},
				{Section: mistakes, Items: []int64{93}, At: now - 5*3600, Text: "I landed it, and in vain: the reviewer cast it back, for the new script is not in the allowlist test"},
				{Section: mistakes, Items: []int64{105}, At: now - 7*3600, Text: "The checks fell 2 times on make check-ui; on the last they stood"},
				{Section: mistakes, Items: []int64{92}, At: now - 8*3600, Plain: true, Text: "Lane keeps a dead preview: code retried, no step for 31 min"},
				{Section: landed, Items: []int64{94}, At: now - 3*3600, Reload: true, Text: "The spinner of a landed row is silenced"},
				{Section: landed, Items: []int64{99}, At: now - 4*3600, Text: "The hook bars a plain git log no more"},
				{Section: landed, Items: []int64{91, 90}, At: now - 5*3600, Reload: true, Text: "Old groups show no empty head, and #90 keeps long titles whole"},
				{Section: landed, Items: []int64{89}, At: now - 6*3600, Text: "The groom names each file but once"},
				{Section: landed, Items: []int64{97}, At: now - 6*3600, Text: "A new issue waits no longer while the intake is on"},
				{Section: landed, Items: []int64{98}, At: now - 7*3600, Plain: true, Text: "Coder retries a denied Edit"},
				{Section: decided, Items: []int64{99}, Ask: 9, At: now - 5*3600, Text: "By my word the work began", Grounds: "on steward's verdict"},
				{Section: decided, Items: []int64{94}, Ask: 7, At: now - 6*3600, Text: "By my word it landed as it is", Grounds: "by rule"},
				{Section: decided, Items: []int64{93}, Ask: 6, At: now - 7*3600, Text: "By my word it went back with a comment",
					Grounds: "on " + agents.Of(tracker.AuthorDeputy).Nick + "'s verdict"},
				{Section: stops, Items: []int64{103, 95}, At: now - 4*3600, Text: "3h 10m the works stood in silence and waited for your answers on #103 and #95."},
				{Section: stops, Items: []int64{96, 108}, At: now - 8*3600, Plain: true, Text: "45m with no step: patrol stored no reason"},
			}},
		{ID: 3, Since: now - 34*3600, Until: now - 30*3600, Cause: tracker.SummaryReturn, At: now - 30*3600, Read: true, Tokens: 5200,
			Opening: "The watch was short, and one check fell upon it.",
			Lines: []DeputySummaryLine{
				{Section: mistakes, Items: []int64{92}, At: now - 32*3600, Text: "The checks fell once on make lint and have not passed since"},
				{Section: landed, Items: []int64{91}, At: now - 31*3600, Text: "Old groups show no empty head"},
				{Section: landed, Items: []int64{90}, At: now - 33*3600, Text: "The crew tiles keep long titles whole"},
			}},
		{ID: 2, Since: now - 63*3600, Until: now - 52*3600, Cause: tracker.SummaryReturn, At: now - 52*3600, Read: true, Tokens: 4800,
			Opening: "He on the Branch may rest: the night took little.",
			Lines: []DeputySummaryLine{
				{Section: landed, Items: []int64{89}, At: now - 60*3600, Reload: true, Text: "The groom names each file but once"},
				{Section: stops, Items: []int64{93}, At: now - 57*3600, Text: "2h the works stood: #93 waited for a slot"},
			}},
		{ID: 1, Since: now - 80*3600, Until: now - 76*3600, Cause: tracker.SummaryAsked, At: now - 76*3600, Read: true,
			Lines: []DeputySummaryLine{
				{Section: landed, Items: []int64{88}, At: now - 78*3600, Plain: true, Text: "The board keeps its place after a reload"},
			}},
	}
}

func previewSecurity(now int64) Security {
	return Security{Ts: now - 3*3600, OK: 2, Failed: 1, Global: 1, Results: []SecurityRow{
		{ID: "S1", Area: "settings", What: "No wildcard Bash allow", OK: true},
		{ID: "S2", Area: "hooks", What: "The bash gate is wired", OK: true},
		{ID: "S3", Area: "git", What: "Hooks path is not overridden", OK: false, Detail: "core.hooksPath is set\nin the worktree config"},
		{ID: "S4", Area: "user", What: "Global settings deny secrets", OK: false, Global: true, Detail: "~/.claude/settings.json lacks a deny"},
	}}
}

// previewLeaders are the three leaders: the steward busy and asking, the foreman with a full slot, the inspector stopped.
func previewLeaders(now int64, issues, reviews []tracker.ItemView) []LeaderCard {
	return []LeaderCard{
		{Role: "steward", Name: agents.Of("steward").Nick, State: "asks you", Tone: "you", Intake: true, Slots: 6, Used: 2, Busy: 2,
			Holders: []string{"97", "90"}, Triaging: []int64{100}, Working: 2, Asking: 2, InWork: 4, Running: true, Debriefs: 2, Pending: []int64{94}, Cards: tracker.Summaries(issues),
			Next: []NextRun{
				{Kind: "job", Name: "board", Does: "Checks the board of issues for drift", Every: "1h", At: now + 20, Start: now - 3600, Ended: now - 3590},
				{Kind: "deep", Name: "deep pass", Does: "Reads its whole zone and files what it finds"},
			},
			Last:   "#90 reruns review: the blocker is the stale fixture, not the gate",
			Landed: []ChangeRow{{At: now - 7200, Text: "#94 landed: Keep the page token across restarts", Issue: 94, Tone: "done"}}},
		{Role: "foreman", Name: agents.Of("foreman").Nick, Intake: true, Slots: 4, Used: 2, Busy: 2, Queued: 1,
			Holders: []string{"DEMO-101", "DEMO-103"}, Cards: []tracker.ItemSummary{},
			Next: []NextRun{
				{Kind: "job", Name: "stuck", Does: "Looks for tasks and parts that stand still", Every: "1h", At: now + 25, Start: now - 3600, Ended: now - 3595},
				{Kind: "deep", Name: "deep pass", Does: "Reads its whole zone and files what it finds", Start: now - 86400, Ended: now - 85800},
			},
			Talk: []TalkRow{{At: now - 40, Session: "foreman", In: true, From: "patrol", Text: "DEMO-101: !7 pictures has 2 new threads"}}},
		{Role: "inspector", Name: agents.Of("inspector").Nick, Slots: 2, Used: 1, Holders: []string{"7"}, Cards: tracker.Summaries(reviews),
			Next: []NextRun{
				{Kind: "job", Name: "reviews", Does: "Looks for reviews that stand still", Every: "1h", At: now + 30, Start: now - 3600, Ended: now - 3590},
				{Kind: "deep", Name: "deep pass", Does: "Reads its whole zone and files what it finds", At: now + 5000},
			}},
	}
}

func previewRetrySpec() tracker.PartSpec {
	return tracker.PartSpec{Name: "retry", Title: "retry",
		Items:    []string{"Retry a poster that times out, up to the retry budget", "Keep the poster id stable across retries"},
		DoneWhen: []string{"A timed-out poster is retried and settles once", "No retry past the budget"},
		Size:     tracker.SizeM}
}

// previewRetryPlans are two versions of the retry part's plan: the second differs in its cause and in one file.
func previewRetryPlans() []*tracker.Plan {
	settle := contract.File{Path: "pictures/retry_test.go", Op: contract.OpChange, Change: "settle once, stop at the budget"}
	tests := []contract.Test{{Name: "TestRetryBudget", Covers: "no retry past the budget"}}
	not := []string{"Change the poster id scheme"}

	return []*tracker.Plan{
		{Cause: "pictures/retry.go:41 retries a timed-out poster with no budget", Tests: tests, NotDoing: not,
			Files: []contract.File{{Path: "pictures/retry.go", Op: contract.OpChange, Change: "loop until the poster settles"}, settle}},
		{Cause: "pictures/retry.go:57 reads the retry budget on every attempt", Tests: tests, NotDoing: not,
			Files: []contract.File{{Path: "pictures/retry.go", Op: contract.OpChange, Change: "loop on the budget, read once"}, settle}},
	}
}

// previewPartDocs is the retry part's spec and every version of its plan, each plan version with its changes.
func previewPartDocs(now int64) map[int64]map[string][]tracker.DocVersion {
	created := now - 3*3600
	out := map[string][]tracker.DocVersion{
		tracker.DocSpec: {{Version: 1, At: created + 60, Actor: "planner", Body: rawJSON(previewRetrySpec())}},
	}

	var prev *tracker.Plan

	for i, p := range previewRetryPlans() {
		v := tracker.DocVersion{Version: i + 1, At: created + 600 + int64(i)*3600, Actor: tracker.RoleArchitect, Body: rawJSON(p)}
		if prev != nil {
			v.Changes = tracker.PlanChanges(prev, p)
		}

		prev = p

		out[tracker.DocPlan] = append(out[tracker.DocPlan], v)
	}

	return map[int64]map[string][]tracker.DocVersion{201: out}
}

// previewTasks is the foreman's board, the In progress tasks: DEMO-101's parts run a step, ask to ship and to post, and
// DEMO-109's design waits for approval.
func previewTasks(now int64) []TaskCard {
	part := func(id int64, name, repo, branch string, state tracker.State, at int, steps ...tracker.Step) tracker.ItemView {
		c := tracker.ItemView{ID: id, Kind: tracker.KindPart, Task: "DEMO-101", Name: name, Repo: repo, Title: name, State: state,
			Branch: branch, Created: now - 3*3600, Updated: now - 600, Attempt: 1,
			Shape: tracker.Shape{Plan: true, Review: tracker.ReviewSonnet, Rollout: true}, Steps: steps}
		c.Route = tracker.RouteOf(c.Kind, &c.Shape, c.State, []tracker.Step{{Step: tracker.Route(c.Kind, &c.Shape)[at]}}, nil)
		c.Column = tracker.ColumnOf(&c)

		return c
	}
	ask := func(item int64, question, act string) []tracker.Ask {
		return []tracker.Ask{{ID: item, Item: item, At: now - 300, Question: question, Options: []tracker.Option{
			{Key: act, Label: act, Action: act}, {Key: "Rework", Label: "Rework with a note", Action: "reply"}}}}
	}

	retry := part(201, "retry", "gitlab/acme/go/pictures", "DEMO-101-retry", tracker.StateAsking, 5,
		tracker.Step{ID: 2011, Item: 201, Attempt: 1, Step: tracker.StepDraft, Round: 1, Role: tracker.RoleEditor,
			Started: now - 3100, Ended: now - 3000, Result: tracker.ResDone, Output: tracker.Output{
				Subject:     "pictures: retry a timed-out poster",
				Description: "Retry a timed-out poster up to the budget; the poster id stays stable."}})
	retry.MR = "https://gitlab.example/acme/pictures/-/merge_requests/7"
	retry.Asks = ask(201, "Ship the MR? Checks and review passed.", tracker.ActShip)
	retry.Decided = &tracker.Decided{Step: tracker.StepShip, Reason: "asks the user: ship", At: now - 300}
	retry.Asks[0].Findings = []contract.Finding{
		{Severity: contract.SeverityShould, Path: "pictures/retry.go", Line: 57, Text: "The retry budget is read on every attempt."},
		{Severity: contract.SeverityNit, Path: "pictures/retry_test.go", Line: 12, Text: "The helper name hides what it waits for."},
		{Severity: contract.SeverityNit, Path: "CLAUDE.md", Line: 19, Text: "The decisions log has no line for the retry budget.",
			Routed: "gitlab/acme/go/posters", Instruction: 12},
		{Severity: contract.SeverityShould, Text: "not met: A poster that times out five times is marked failed."},
		{Severity: contract.SeverityShould, Text: "not checked: The retry count reads at a glance on the poster's row."},
	}
	plans := previewRetryPlans()
	retry.Docs = map[string]json.RawMessage{tracker.DocSpec: rawJSON(previewRetrySpec()),
		tracker.DocPlan: rawJSON(plans[len(plans)-1])}
	poster := part(202, "poster", "gitlab/acme/go/posters", "DEMO-101-poster-with-a-long-branch-name", tracker.StateWorking, 1,
		tracker.Step{ID: 2021, Item: 202, Attempt: 1, Step: tracker.StepCode, Round: 1, Role: tracker.RoleCoder, Model: "sonnet",
			Started: now - 1800, Ended: now - 1500, Result: "done", Tokens: 52000, Minutes: 5},
		tracker.Step{ID: 2022, Item: 202, Attempt: 1, Step: tracker.StepCode, Round: 2, Role: tracker.RoleCoder, Model: "sonnet",
			Started: now - 900})
	poster.MR = "https://gitlab.example/acme/posters/-/merge_requests/25"
	lesson := part(203, "lesson", "gitlab/acme/go/lesson", "DEMO-101-lesson", tracker.StateAsking, 6,
		tracker.Step{ID: 2031, Item: 203, Attempt: 1, Step: tracker.StepDraft, Round: 1, Role: tracker.RoleEditor,
			Started: now - 400, Ended: now - 350, Result: tracker.ResDone, Output: tracker.Output{Replies: []tracker.Reply{
				{Thread: "3f2a9c1e7b4d", Body: "Capped at five attempts, then the poster fails for good."},
				{Thread: "8b1e0d6a2c9f", Body: "Renamed to total."},
				{Thread: "c4d7e2b9a1f0", Body: "Failed attempts are not kept, only the last result.", Skip: true, Open: true},
				{Thread: "5a7f3c0b8e21", Skip: true}}}})
	lesson.Asks = ask(203, "4 threads on !26 lesson: post the drafted replies?", tracker.ActPost)
	lesson.Docs = map[string]json.RawMessage{tracker.DocThreads: rawJSON(tracker.Threads{Threads: []tracker.Thread{
		{ID: "3f2a9c1e7b4d", Fix: true, Note: "The retry loop has no budget.", Path: "lesson/retry.go", Line: 42, Author: "anna"},
		{ID: "8b1e0d6a2c9f", Note: "Rename the sum to total.", Path: "lesson/report.go", Line: 18, Author: "otto"},
		{ID: "c4d7e2b9a1f0", Question: true, Note: "Only you know whether failed attempts must be kept for audit.",
			Text: "Do we keep failed attempts?", Path: "lesson/lesson.go", Line: 7, Author: "anna"},
		{ID: "5a7f3c0b8e21", Note: "Document the budget.", Path: "lesson/budget.go", Line: 3, Author: "otto"}}})}
	// A Post form after an earlier Post: one reply posted, one question with no draft.
	backoff := part(207, "backoff", "gitlab/acme/go/lesson", "DEMO-101-backoff", tracker.StateAsking, 6,
		tracker.Step{ID: 2071, Item: 207, Attempt: 1, Step: tracker.StepDraft, Round: 1, Role: tracker.RoleEditor,
			Started: now - 500, Ended: now - 450, Result: tracker.ResDone,
			Output: tracker.Output{Replies: []tracker.Reply{{Thread: "1d9e4b7a0c52", Body: "The delay now doubles."}}}},
		tracker.Step{ID: 2072, Item: 207, Attempt: 1, Step: tracker.StepPost, Round: 1, Role: tracker.RolePatrol,
			Started: now - 420, Ended: now - 410, Result: tracker.ResPosted,
			Output: tracker.Output{Replies: []tracker.Reply{{Thread: "1d9e4b7a0c52", Body: "The delay now doubles."}}}})
	backoff.Asks = ask(207, "The Post left a question for you on !27.", tracker.ActPost)
	backoff.Docs = map[string]json.RawMessage{tracker.DocThreads: rawJSON(tracker.Threads{Threads: []tracker.Thread{
		{ID: "1d9e4b7a0c52", Note: "Back off between attempts.", Path: "lesson/backoff.go", Line: 12, Author: "otto"},
		{ID: "6c2f8a3d5e90", Question: true, Note: "Only you know the longest delay users accept.",
			Text: "How long may the last retry wait?", Path: "lesson/backoff.go", Line: 30, Author: "anna"}}})}
	report := part(205, "report", "gitlab/acme/go/pictures", "DEMO-101-report", tracker.StateWorking, 0,
		tracker.Step{ID: 2051, Item: 205, Attempt: 1, Step: tracker.StepShip, Round: 1, Role: tracker.RolePatrol,
			Started: now - 2600, Ended: now - 2500, Result: tracker.ResPushed},
		tracker.Step{ID: 2052, Item: 205, Attempt: 1, Step: tracker.StepCI, Round: 1, Role: tracker.RolePatrol,
			Started: now - 2500, Ended: now - 2000, Result: tracker.ResPassed},
		tracker.Step{ID: 2053, Item: 205, Attempt: 1, Step: tracker.StepMerged, Round: 1, Role: tracker.RolePatrol,
			Started: now - 2000})
	report.MR = "https://gitlab.example/acme/pictures/-/merge_requests/8"
	report.Route = tracker.RouteOf(report.Kind, &report.Shape, report.State, report.Steps, nil)
	report.Column = tracker.ColumnOf(&report)
	notes := part(206, "notes", "gitlab/acme/go/pictures", "DEMO-101-notes", tracker.StateAsking, 5,
		tracker.Step{ID: 2061, Item: 206, Attempt: 1, Step: tracker.StepDraft, Round: 2, Role: tracker.RoleEditor,
			Started: now - 800, Ended: now - 700, Result: tracker.ResDone,
			Output: tracker.Output{Subject: "pictures: describe the retry budget"}})
	notes.MR = "https://gitlab.example/acme/pictures/-/merge_requests/12"
	notes.Asks = ask(206, "Ship the rework to the MR? Checks and review passed.", tracker.ActShip)
	lint := part(208, "lint", "gitlab/acme/go/pictures", "DEMO-101-lint", tracker.StateWaiting, 1,
		tracker.Step{ID: 2081, Item: 208, Attempt: 1, Step: tracker.StepCode, Round: 1, Role: tracker.RoleCoder,
			Started: now - 900, Ended: now - 700, Result: tracker.ResDone})
	lint.Waiting = tracker.Waiting{Reason: tracker.WaitUserAction, Ref: tracker.RefProposals}
	// In team review after its approval was reset.
	audit := part(209, "audit", "gitlab/acme/go/pictures", "DEMO-101-audit", tracker.StateWorking, 0,
		tracker.Step{ID: 2091, Item: 209, Attempt: 1, Step: tracker.StepCI, Round: 1, Role: tracker.RolePatrol,
			Started: now - 2400, Ended: now - 2100, Result: tracker.ResPassed},
		tracker.Step{ID: 2092, Item: 209, Attempt: 1, Step: tracker.StepTeamReview, Round: 1, Role: tracker.RolePatrol,
			Started: now - 2100})
	audit.MR = "https://gitlab.example/acme/pictures/-/merge_requests/13"
	audit.Shape.TeamReview = true
	audit.Route = tracker.RouteOf(audit.Kind, &audit.Shape, audit.State, audit.Steps, nil)
	audit.Column = tracker.ColumnOf(&audit)
	card := func(key, summary, stage string) TaskCard {
		return TaskCard{Key: key, Summary: summary, Stage: stage, StageAt: now - 7200, Parts: []tracker.ItemView{}}
	}
	pipeline := part(204, "pipeline", "gitlab/acme/go/pictures", "DEMO-103-pipeline", tracker.StateWaiting, 1,
		tracker.Step{ID: 2041, Item: 204, Attempt: 1, Step: tracker.StepPlan, Round: 1, Role: tracker.RoleArchitect,
			Started: now - 2400, Ended: now - 2100, Result: tracker.ResPlan})
	pipeline.Task, pipeline.Waiting = "DEMO-103", tracker.Waiting{Reason: tracker.WaitFeature, Ref: "docker"}
	pipeline.MR = "https://gitlab.example/acme/pictures/-/merge_requests/9"
	pipeline.Decided = &tracker.Decided{Step: tracker.StepCode, Reason: "the code step waits for docker to be ready", At: now - 2000}
	pipeline.Banter = tracker.BanterRows(&pipeline)
	failed := card("DEMO-103", "Fix the failed pipeline", "parts")
	failed.Parts = []tracker.ItemView{pipeline}

	for _, c := range []*tracker.ItemView{&retry, &poster, &lesson, &report, &notes, &backoff, &lint, &audit} {
		c.Banter = tracker.BanterRows(c)
		tracker.Summarize(c)
	}

	return []TaskCard{
		{Key: "DEMO-101", Summary: "Retry the poster on a timeout", Stage: "parts", StageAt: now - 3600, Planner: true,
			Parts: []tracker.ItemView{retry, poster, lesson, report, notes, backoff, lint, audit}},
		{Key: "DEMO-102", Summary: "Ask the user before a prod tag", Stage: "design", StageAt: now - 600, Asks: true,
			Planner: true, Parts: []tracker.ItemView{}},
		{Key: "DEMO-109", Summary: "Split the poster report", Stage: "design", StageAt: now - 900, Design: true,
			Parts: []tracker.ItemView{}},
		failed,
		{Key: "DEMO-104", Summary: "Review the claude plan", Stage: "research", StageAt: now - 1200, Planner: true, Parts: []tracker.ItemView{}},
		card("DEMO-105", "Team waits on a rollout", "release"),
		card("DEMO-106", "Done and merged", "release"),
		card("DEMO-117", "Ship the poster digest", "release"),
		card("DEMO-107", "Nothing happens here", "research"),
		card("NOTASK-chat-fix", "A card without a Jira issue", "research"),
	}
}

const (
	previewSettingID = 6 + iota
	previewStaleSettingID
	previewBrokenSettingID
	previewLandedConfigID
	previewWaitingConfigID
)

const previewSlotsDoc = "most of the step at once; 0: only the slots bound it; land: 1, or 0 for off"

// previewChange is a key of config.yml a demo proposal sets.
func previewChange(feature, key, was, value, builtin, doc string) SettingChange {
	return SettingChange{Feature: feature, Was: was, Key: key, Value: value, Set: true, Default: value == builtin, Builtin: builtin,
		Doc: doc, Store: "config.yml"}
}

// previewBudget is a key only the issue's build knows.
func previewBudget() SettingChange {
	return SettingChange{Feature: "issues", Key: "retry_budget", Value: "3", Set: true, Builtin: "1", New: true,
		Doc: "how many times a failed step runs again", Store: "config.yml"}
}

const previewBudgetPatch = "diff --git a/w/patrol/config.yml b/w/patrol/config.yml\n--- a/w/patrol/config.yml\n+++ b/w/patrol/config.yml\n" +
	"@@ -1,3 +1,4 @@\n issues:\n   parallel: 2\n+  retry_budget: 3\n   steps:\n"

// previewConfigs are a config.yml its issue's land did not write and an applied one that waits for a reload.
func previewConfigs(now int64) []Proposal {
	idle := previewChange("docker", "idle", "30m", "45m", "30m", "how long docker may sit unused before patrol stops it")
	idle.Pending = true

	return []Proposal{
		{ID: previewLandedConfigID, Owner: "issue:97", Author: "item:97:coder:2", Target: "file", Path: "/w/patrol/config.yml",
			File: "w/patrol/config.yml", Why: "set the retry budget", State: "open", At: now - 3000, Stale: true, Current: strings.Repeat("c", 64),
			Patch: previewBudgetPatch, Changes: &ProposalChanges{Rows: []SettingChange{previewBudget()}}},
		{ID: previewWaitingConfigID, Owner: "patrol", Author: "area:keeper:9", Target: "file", Path: "/Users/demo/patrol/config.yml",
			Why: "docker.idle: 30m → 45m", State: "applied", At: now - 3600,
			Patch: "diff --git a/config.yml b/config.yml\n--- a/config.yml\n+++ b/config.yml\n@@ -7,2 +7,2 @@\n docker:\n" +
				"-  idle: 30m\n+  idle: 45m\n",
			Changes: &ProposalChanges{Rows: []SettingChange{idle}},
			Setting: &ProposalSetting{Agent: "keeper", Key: "docker.idle", Value: "45m", Doc: idle.Doc,
				Why: "Containers stop between two checks.", Reading: "scripts/patrol log: 11 cold starts today",
				Expect: "fewer cold starts", Risk: "idle containers hold memory", ReadAfter: "24h"}},
	}
}

// previewRecommended are agents' recommendations: an open one, one whose file changed since and one with no value.
func previewRecommended(now int64) []Proposal {
	rec := func(id int64, key string, s ProposalSetting) Proposal {
		s.Agent, s.Key, s.ReadAfter = "keeper", key, "24h"

		return Proposal{ID: id, Owner: "patrol", Author: "area:keeper:9", Target: "file",
			Path: "/Users/demo/patrol/config.yml", Why: key, State: "open", At: now - 3600, Setting: &s}
	}
	stale := rec(previewStaleSettingID, "issues.steps.code.parallel", ProposalSetting{Value: "2", Doc: previewSlotsDoc,
		Why: "Code steps crowd the cores.", Reading: "scripts/patrol checks times: median 9m",
		Expect: "checks end sooner", Risk: "issues queue for the code step"})
	stale.Stale, stale.Current = true, strings.Repeat("e", 64)
	stale.Patch = "diff --git a/config.yml b/config.yml\n--- a/config.yml\n+++ b/config.yml\n@@ -3 +3,2 @@\n   steps:\n" +
		"+    code: {parallel: 2}\n"
	slots := previewChange("issues", "steps.code.parallel", "", "2", "0", previewSlotsDoc)
	slots.Live = true
	stale.Changes = &ProposalChanges{Rows: []SettingChange{slots}}
	broken := rec(previewBrokenSettingID, "kind.idle", ProposalSetting{Value: "45m", Doc: "how long kind may sit unused before patrol stops it",
		Why: "The cluster stops between two rollouts.", Reading: "scripts/patrol log: 4 cold starts today",
		Expect: "fewer cold starts", Risk: "an idle cluster holds memory"})
	broken.Error = "config.yml: line 4: mapping values are not allowed in this context"

	return []Proposal{stale, broken, {ID: previewSettingID, Owner: "patrol", Author: "area:renovator:4", Target: "file",
		Path: "/Users/demo/patrol/config.yml", Why: "issues.parallel: 2 → 3", State: "open", At: now - 240,
		Current: strings.Repeat("d", 64),
		Patch: "diff --git a/config.yml b/config.yml\n--- a/config.yml\n+++ b/config.yml\n@@ -1,2 +1,2 @@\n issues:\n" +
			"-  parallel: 2 # issues in work at once\n+  parallel: 3 # issues in work at once\n",
		Changes: &ProposalChanges{Rows: []SettingChange{previewChange("issues", "parallel", "2", "3", "0", "the shared slots the issues' steps take; 0 takes 4")}},
		Setting: &ProposalSetting{Agent: "renovator", Key: "issues.parallel", Now: "2", Value: "3",
			Doc: "the shared slots the issues' steps take; 0 takes 4",
			Why: "Issues wait for a slot while the machine is free.", Reading: "scripts/patrol issue list: 14 queued, median wait 3h 40m",
			Expect: "the median wait for a slot falls below 1h 30m", Risk: "three coders at once take more memory", ReadAfter: "24h"}}}
}

// previewMoves are the deliveries the demo board holds for the user.
func previewMoves(now int64) []Move {
	ruling := func(id int64) Move {
		return Move{ID: 100 + id, At: now - 900, Kind: "instruction", Sender: "demo", Text: "instruction", Ref: fmt.Sprintf("instruction:%d", id)}
	}

	return []Move{
		{ID: 1, At: now - 3*3600, Kind: "action", Sender: "guard", Run: 7,
			Text: "Your ~/.claude/settings.json allows Bash(*) for every project; no gate can narrow that."},
		{ID: 2, At: now - 1500, Kind: "action", Sender: "keeper", Run: 9, Text: "Five worktrees of purged tasks wait in REPOS; prune the clean ones.",
			Command: "scripts/patrol worktree prune --apply", Dir: "/Users/demo/patrol"},
		{ID: 3, At: now - 600, Kind: "action", Sender: "mechanic", Run: 39, Text: "The branch of DEMO-101 conflicts with main; rebase it by hand.",
			Command: "git rebase main", Dir: "/Users/demo/space/lesson"},
		previewAsk(now - 240), previewGroomMove(now - 1800), previewDecision(now - 420),
		{ID: previewApprovalAsk, At: now - 180, Kind: "action", Sender: "steward", Item: 96, ItemKind: "issue", ItemState: "asking",
			Bind: "before:code", Text: "Approve the mockup of the duty station before the code step starts."},
		{ID: previewLandCheck, At: now - 3600, Kind: "action", Sender: "steward", Item: 84, ItemKind: "issue", ItemState: string(tracker.StateLanded),
			Bind: "after:land", Text: "Open the page on the phone and see it reconnect.", Tried: "no phone is paired here"},
		{ID: 43, At: now - 200, Kind: "message", Sender: "keeper", Run: 9, Text: "Pruned five worktrees; one needs you.",
			Blocks: previewBlocks(now - 200), Expects: bus.ExpectsAck},
		{ID: 42, At: now - 500, Kind: "proposal", Sender: "DEMO-101:pictures", Text: "run the retry tests on their own", Task: "DEMO-101", Ref: "proposal:3"},
		{ID: 44, At: now - 240, Kind: "proposal", Sender: "area:renovator:4", Text: "issues.parallel: 2 → 3",
			Ref: fmt.Sprintf("proposal:%d", previewSettingID)},
		{ID: 45, At: now - 3600, Kind: "proposal", Sender: "area:keeper:9", Text: "issues.steps.code.parallel",
			Ref: fmt.Sprintf("proposal:%d", previewStaleSettingID)},
		{ID: 46, At: now - 3600, Kind: "proposal", Sender: "area:keeper:9", Text: "kind.idle",
			Ref: fmt.Sprintf("proposal:%d", previewBrokenSettingID)},
		{ID: 47, At: now - 3000, Kind: "proposal", Sender: "item:97:coder:2", Text: "set the retry budget", Item: 97, ItemKind: "issue",
			Ref: fmt.Sprintf("proposal:%d", previewLandedConfigID)},
		ruling(7), ruling(9), ruling(10), ruling(11), ruling(14), previewOfferMove(now - 2*24*3600), previewGuideOfferMove(now - 3*24*3600),
	}
}

// previewGroomIssue is the fixture issue whose groom asks the user.
const previewGroomIssue = 111

func previewGroomAsk(at int64) *tracker.Ask {
	return &tracker.Ask{ID: 17, At: at, Question: "The badge counts the rows in sight, or every row that waits?", Options: []tracker.Option{
		{Key: "Go", Label: "Do it as the groom proposes", Action: tracker.ActApprove},
		{Key: "Rework", Label: "Rework the card as the reply box says", Action: tracker.ActReply},
		{Key: "Drop", Label: "close the issue", Action: tracker.ActDrop}}}
}

func previewGroomMove(at int64) Move {
	a := previewGroomAsk(at)
	q := bus.QuestionBlock{Text: a.Question, Free: true}

	for _, o := range a.Options {
		q.Options = append(q.Options, bus.Option{Key: o.Key, Label: o.Label, Action: o.Action})
	}

	return Move{ID: a.ID, At: at, Kind: bus.KindQuestion, Sender: "steward", Text: a.Question, Item: previewGroomIssue, ItemKind: "issue", ItemState: "asking",
		Step: previewGroomIssue * 100, Options: a.Options, Blocks: bus.Blocks{Question: &q}, Expects: bus.ExpectsAnswer}
}

func previewAsk(at int64) Move {
	q := bus.QuestionBlock{Text: "Tag the pictures service for prod now, or wait for the lesson part?", Free: true,
		Options: []bus.Option{{Key: "now", Label: "Tag now"}, {Key: "wait", Label: "Wait for the lesson"},
			{Key: "other", Label: "Something else", Action: bus.ActionReply}}}

	return Move{ID: 41, At: at, Kind: "question", Sender: "DEMO-102", Task: "DEMO-102", Text: q.Text,
		Options: []tracker.Option{{Key: "now", Label: "Tag now"}, {Key: "wait", Label: "Wait for the lesson"}},
		Blocks:  bus.Blocks{Question: &q}, Expects: bus.ExpectsAnswer}
}

// previewDecision is the designer's decision ask about a page, one of its options long.
func previewDecision(at int64) Move {
	q := bus.QuestionBlock{Text: "The Board groups issues by state now. Which grouping stays?", Pick: "state", Free: true,
		Options: []bus.Option{{Key: "state", Label: "By state"}, {Key: "level", Label: "By level"},
			{Key: "both", Label: "By state, with a switch in the head row that groups the same rows by level and keeps the choice across visits"}}}

	return Move{ID: 48, At: at, Kind: bus.KindAction, Sender: "designer", Run: 12, Text: q.Text, Options: q.Options,
		Blocks:  bus.Blocks{Question: &q, Facts: bus.Facts{"page": "http://localhost:5173/#/patrol/issues"}},
		Expects: bus.ExpectsAnswer}
}

// previewBlocks is a message holding every block type; its meta lists six files.
func previewBlocks(at int64) bus.Blocks {
	return bus.Blocks{
		Text:     &bus.Text{Markdown: "Pruned **five** worktrees of purged tasks; the lesson one still holds a branch."},
		Refs:     []bus.Ref{{Kind: bus.RefItem, ID: "1387"}, {Kind: bus.RefTask, ID: "DEMO-101"}},
		Facts:    bus.Facts{"pruned": "5", "kept": "1"},
		Commands: []bus.Command{{Command: "scripts/patrol worktree prune --apply", Dir: "/Users/demo/patrol"}},
		Meta: &bus.Meta{At: at, Model: "opus", Tokens: 41000, Minutes: 12, Branch: "steward-i1387",
			Files: []string{"app/a.go", "app/b.go", "app/c.go", "app/d.go", "ui/e.tsx", "ui/f.tsx"}},
	}
}

func previewUse(agent string, used int, over bool) InstructionUse {
	a := agents.Of(agent)

	return InstructionUse{Agent: agent, Nick: a.Nick, Kind: a.Kind, Roles: a.Roles, Used: used, Limit: 2048, Over: over}
}

// The ids of the preview's targets its instructions name.
const (
	previewTriage  = "issues.triage"
	previewRequest = "tasks.request"
	previewTexts   = "tasks.texts"
	previewRules   = "issues.deputy"
)

// previewTargets are the targets the built-in features declare, with shorter texts.
func previewTargets() []InstructionTarget {
	const none, optional, required = "none", "optional", "required"

	return []InstructionTarget{
		{ID: previewTriage, Title: "Issue triage", Does: "The steward reads it when it triages a new patrol issue or a message",
			Repos: none, Readers: []string{"steward"},
			Reads: []InstructionReader{{Agent: "steward", At: "issue triage"}, {Agent: "steward", At: "message run"}}},
		{ID: "issues.review", Title: "Issue review", Does: "The reviewer reads it when it reviews the code of a patrol issue",
			Repos: none, Readers: []string{"reviewer"}, Reads: []InstructionReader{{Agent: "reviewer", At: "issue review"}}},
		{ID: previewRules, Title: "Deputy rules",
			Does:  "The deputy reads it on each ask it has judged and passes it to the approvers it calls; answers by rule alone do not read it",
			Repos: none, Readers: []string{"deputy"}, Reads: []InstructionReader{{Agent: "deputy", At: "each ask it has judged"}}},
		{ID: "errors.triage", Title: "Error triage", Does: "The mechanic reads it when it answers a message and in its deep pass",
			Repos: none, Readers: []string{"mechanic"},
			Reads: []InstructionReader{{Agent: "mechanic", At: "message run"}, {Agent: "mechanic", At: "deep run"}}},
		{ID: previewRequest, Title: "Work request", Does: "Work asked of a repo: the foreman's deep pass proposes a task from it, and the task's MR marks it done",
			Repos: required, Request: true, Readers: []string{"foreman"}, Reads: []InstructionReader{{Agent: "foreman", At: "deep run"}}},
		{ID: "tasks.guide", Title: "Design guide", Does: "A small improvement of a repo: the planner reads it when it designs a task there",
			Repos: required, Request: true, Readers: []string{"planner"}, Reads: []InstructionReader{{Agent: "planner", At: "session"}}},
		{ID: previewTexts, Title: "Team texts", Does: "The editor reads it when it drafts a part's MR texts and replies",
			Repos: optional, Readers: []string{"editor"}, Reads: []InstructionReader{{Agent: "editor", At: "session"}}},
		{ID: "tasks.review", Title: "Part review", Does: "The reviewer reads it when it reviews a part of our own task",
			Repos: optional, Readers: []string{"reviewer"}, Reads: []InstructionReader{{Agent: "reviewer", At: "part review"}}},
		{ID: "reviews.review", Title: "MR review", Does: "The reviewer reads it when it reviews another person's MR, the inspector in its deep pass",
			Repos: optional, Readers: []string{"reviewer", "inspector"},
			Reads: []InstructionReader{{Agent: "reviewer", At: "review pass"}, {Agent: "inspector", At: "deep run"}}},
	}
}

func previewInstructions(mr string, now int64) []InstructionRow {
	rows := []InstructionRow{
		{ID: 1, Text: "Keep answers short.", Target: previewTexts, Source: "user", State: "on"},
		{ID: 2, Text: "Keep the steward's commit subjects under 60 bytes.", Target: previewTriage, Source: "user", State: "on"},
		{ID: 3, Text: "Run the linter before the plan goes to review.", Source: "user", State: "off", Rejected: "it has no target"},
		{ID: 4, Text: "Replace the old logger with the shared one.",
			Detail: "Recipe:\n\n1. Swap `log.Old` for `log.New`.\n2. Drop the local helpers.\n\nSee the `pictures` MR for the shape of the change.", Target: previewRequest, Source: "steward", State: "on", Start: true,
			Marks: []InstructionMark{{Repo: "gitlab/acme/go/pictures", Done: true, MR: mr + "6"}, {Repo: "gitlab/acme/go/lesson", Task: "DEMO-101", Note: "needs the new proto first"}, {Repo: "gitlab/acme/go/posters", Note: "blocked: waits for the lesson"}, {Repo: "gitlab/acme/go/common", Done: true, MR: mr + "7"}, {Repo: "gitlab/acme/go/gateway", Task: "DEMO-102"}, {Repo: "gitlab/acme/go/reports"}}},
		{ID: 5, Text: strings.Repeat("A long standing request that no longer fits in the share of a mechanic's run. ", 6), Target: "errors.triage", Source: "user", State: "on", Over: true},
		{ID: 6, Text: "Take UI/UX first", Target: previewTriage, Source: "user", State: "on", AskOff: true},
		{ID: 7, Text: "Re-run the rollout checks of pictures", Target: "tasks.guide", Source: "user", State: "off-asked", AskOff: true, Asker: "DEMO-101",
			Reason: "re-ran stage and prod checks, all green", Marks: previewMarks([]string{"group/pictures"})},
		{ID: 8, Text: "Take the docs issues only", Target: previewTriage, Source: "user", State: "on", AskOff: true, Rejected: "the docs issues are not done yet"},
		{ID: 9, Text: "Take #94 first", Target: previewTriage, Source: "user", State: "off-asked", AskOff: true, Asker: "steward", Reason: "took #94 into work"},
		{ID: 10, Text: "Quote the failing job in every CI note.", Target: previewTexts, Source: "area:foreman", State: "proposed", Asker: "foreman"},
		{ID: 11, Text: "Move the poster client to the shared retry helper.", Target: previewRequest, Source: "user", State: "off-asked",
			AskOff: true, Asker: "coder", Repo: "group/lesson", Reason: "done in lesson, pictures still calls it",
			Marks: []InstructionMark{{Repo: "group/pictures", Task: "DEMO-101"}, {Repo: "group/lesson", Done: true, MR: mr + "6"}}},
		{ID: 12, Text: "Reserve the poster before the upload, so a retry sends no second one.", Target: previewRequest, Source: "DEMO-101", State: "on",
			Marks: []InstructionMark{{Repo: "group/pictures", Offer: previewOffer}}},
		{ID: 13, Text: "Time out a stuck upload after a minute.", Target: previewRequest, Source: "area:mechanic", State: "on",
			Marks: []InstructionMark{{Repo: "group/pictures", Offer: previewOffer}}},
		{ID: 14, Text: "Drop the reports table nobody reads.", Target: previewRequest, Source: "DEMO-102", State: "proposed", Asker: "DEMO-102", Start: true,
			Marks: []InstructionMark{{Repo: "group/reports"}}},
		{ID: 15, Text: "Log the id of the poster with every retry.", Target: previewRequest, Source: "DEMO-102", State: "on",
			Marks: []InstructionMark{{Repo: "group/posters", Chat: "chat-1"}}},
		{ID: 16, Text: "Rename the poster package.", Target: previewRequest, Source: "DEMO-101", State: "off", Rejected: "the old name stays until the next major",
			Marks: []InstructionMark{{Repo: "group/posters"}}},
		{ID: 17, Text: "Replace the hand-written retry loop with the shared helper.", Target: "tasks.guide", Source: "planner", State: "on", Guide: true,
			Marks: []InstructionMark{{Repo: "group/lesson", Offer: previewGuideOffer}}},
		{ID: 18, Text: "Drop the unused poster flags.", Target: "tasks.guide", Source: "planner", State: "on", Guide: true,
			Marks: []InstructionMark{{Repo: "group/lesson", Offer: previewGuideOffer}}},
		{ID: 19, Text: "A change of a page alone lands without waiting for me when its design check passed.", Target: previewRules, Source: "user", State: "on"},
		{ID: 20, Text: "No new dependency without my word.", Target: previewRules, Source: "user", State: "on"},
		{ID: 21, Text: "A mockup without the dark theme goes back for that shot.", Target: previewRules, Source: "steward", State: "proposed", Asker: "steward"},
	}

	for i := range rows {
		rows[i].Created = now - int64(len(rows)-i)*12*3600
	}

	return rows
}

// previewOffer is the fixture's open offer of a task.
const previewOffer = 1

// previewGuideOffer is the fixture's open offer of two guides, answered Not now.
const previewGuideOffer = 2

// previewOfferMove is the foreman's offer of one task over the requests 12 and 13.
func previewOfferMove(at int64) Move {
	const title = "Make the poster upload safe to retry"

	return Move{ID: 120, At: at, Kind: bus.KindInstruction, Sender: "foreman", Text: title, Ref: fmt.Sprintf("offer:%d", previewOffer),
		Expects: bus.ExpectsAnswer, Blocks: bus.Blocks{Text: &bus.Text{Markdown: title},
			Facts: bus.Facts{instruction.FactWhy: "Both requests change the same upload path, and one change settles them."}}}
}

// previewGuideOfferMove is the foreman's offer of the guides 17 and 18, untaken for long.
func previewGuideOfferMove(at int64) Move {
	const title = "Tidy the poster retry code"

	return Move{ID: 121, At: at, Kind: bus.KindInstruction, Sender: "foreman", Text: title, Ref: fmt.Sprintf("offer:%d", previewGuideOffer),
		Expects: bus.ExpectsAnswer, Blocks: bus.Blocks{Text: &bus.Text{Markdown: title},
			Facts: bus.Facts{instruction.FactWhy: "Both guides wait in lesson for over a month and touch the same code."}}}
}

func previewGroups(now int64) []TaskGroup {
	return []TaskGroup{
		{Name: "In Progress", Open: true, Tasks: []TaskRow{
			{Key: "DEMO-101", URL: "https://jira.example/browse/DEMO-101", Summary: "Retry the poster on a timeout", Status: "In Progress", Line: "parts", Stage: "parts", Tone: "work", Planner: true,
				Workers: 2, Ctx: 55, Repos: []string{"pictures", "posters"}, Trees: []WorktreeRow{{Repo: "pictures", Dir: "acme/pictures", Branch: "DEMO-101-retry", Path: "/w/pictures"}, {Repo: "posters", Dir: "acme/posters", Branch: "DEMO-101-poster-with-a-long-branch-name", Path: "/w/posters"}},
				News: []string{}, Can: can("stop", "card", "restart"), Act: &Act{Cmd: "restart", State: "running"},
				Runs:   []RunsRow{{Service: "pictures", Stage: "v1.2.3", Prod: "v1.2.2", ProdOff: true}, {Service: "posters", Stage: "v2.0.0", Prod: "v2.0.0"}},
				Change: &ChangeRow{At: now - 120, Text: "deploy: stage pictures v1.2.3 pods ok: 3/3 ready", Task: "DEMO-101", Tone: "done"},
				InEpic: previewInEpic()},
			{Key: "DEMO-102", Summary: "Ask the user before a prod tag", Status: "In Progress", Line: "design", Stage: "design", Tone: "you", Planner: true, You: true, Asks: true, Fresh: true, Workers: 0,
				Repos: []string{"pictures"}, News: []string{"2 new"},
				Events: []EventRow{{Text: "pictures!7: alice opened a thread", Ts: previewAgo("3m"), Fresh: true}, {Text: "pictures: plan question", Ts: previewAgo("9m"), ForForeman: true}, {Text: "pictures!7: CI passed", Ts: previewAgo("20m"), Fresh: true}},
				Can:    can("stop", "seen", "home"),
				InEpic: &EpicRef{Key: "DEMO-131", URL: "https://jira.example/browse/DEMO-131", Title: previewOpenEpics()[1].Summary},
				Act:    &Act{Cmd: "seen", State: "queued"},
				Change: &ChangeRow{At: now - 3000, Text: "!8 pictures opened, linked", Task: "DEMO-102", Tone: "team"}},
			{Key: "DEMO-109", Summary: "Split the poster report", Status: "In Progress", Line: "design", Stage: "design", Tone: "you", You: true,
				Repos: []string{"pictures"}, News: []string{}, Can: can("start", "stop", "card", "task-chat")},
			{Key: "DEMO-103", Summary: "Fix the failed pipeline", Status: "In Progress", Line: "parts", Stage: "parts", Tone: "fail", Planner: false, Repos: []string{"pictures"}, News: []string{},
				Can: can("start", "stop", "card", "force", "task-chat"), Act: &Act{Cmd: "start", State: "failed", Error: "no workspace to open the tab in"}},
			{Key: "DEMO-111", Summary: "Work out the poster plan with the user", Status: "In Progress", Line: "in chat", Stage: "research", Tone: "claude", Chat: "chat-DEMO-111",
				Repos: []string{"pictures"}, News: []string{}, Can: can("stop", "card")},
			{Key: "DEMO-104", Summary: "Review the claude plan", Status: "In Progress", Line: "research", Stage: "research", Tone: "claude", Planner: true, Stopping: "saving the card", Workers: 1,
				Repos: []string{"pictures"}, News: []string{}, Can: can("force")},
			{Key: "DEMO-105", Summary: "Team waits on a rollout", Status: "In Progress", Line: "rollout", Tone: "idle", Planner: false, Repos: []string{"ui"}, News: []string{"1 for foreman"}, Can: can("stop", "card", "purge")},
			{Key: "DEMO-106", Summary: "Done and merged", Status: "In Progress", Line: "release", Stage: "release", Tone: "done", Planner: false, Repos: []string{"pictures"}, News: []string{},
				Can: can("release", "stop", "purge"), Act: &Act{Cmd: "release", State: "done"},
				Runs: []RunsRow{{Service: "pictures", Stage: "v1.2.3", Prod: "v1.2.2"}}},
			{Key: "DEMO-117", Summary: "Ship the poster digest", Status: "In Progress", Line: "tick Next item", Stage: "release", Tone: "you", You: true,
				Repos: []string{"pictures"}, News: []string{}, Can: can("card", "task-chat"),
				Hold: []string{"Next item #6, tick or drop it: Tell support about the digest", "Next item #7, tick or drop it: Turn the old digest off next month",
					"Next item #8, tick or drop it: rollout: prod pictures — no send errors"}},
			{Key: "DEMO-108", Summary: "Stopped by the user", Status: "In Progress", Line: "parts", Stage: "parts", Tone: "idle", Stopped: true, Repos: []string{"pictures"}, News: []string{},
				Can: can("card", "task-resume")},
			{Key: "DEMO-107", Summary: "Nothing happens here", Status: "In Progress", Line: "idle", Tone: "idle", Planner: false, NoCard: true, Repos: []string{}, News: []string{}, Can: can("start", "begin", "task-chat"),
				InEpic: previewInEpic()},
			{Key: "NOTASK-chat-fix", Summary: "A card without a Jira issue", Status: "In Progress", Line: "idle", Tone: "idle", NoTask: true, Fresh: true, Repos: []string{}, News: []string{},
				Can: can("start", "begin", "card", "drop")},
		}},
		{Name: "To Do", Open: false, Tasks: []TaskRow{
			{Key: "DEMO-110", Summary: "Fresh from Jira", Status: "To Do", Line: "no card yet", Tone: "idle", Fresh: true, Repos: []string{}, News: []string{}, Can: can("start", "begin")},
		}},
		{Name: "Finished", Open: false, Tasks: []TaskRow{
			{Key: "DEMO-118", Summary: "Drop the lesson thumbnails", Status: "Finished", Closed: true, Line: "tick Next item", Stage: "release", Tone: "you", You: true,
				Repos: []string{}, News: []string{}, Can: can("card", "task-chat"), Hold: []string{"Next item #9, tick or drop it: Delete the thumbnail bucket"}},
		}},
		{Name: "Epics", Open: false, Tasks: []TaskRow{
			{Key: "DEMO-112", Summary: "Lesson rework", Status: "In Progress", Line: "design", Stage: "design", Tone: "you", You: true,
				Repos: []string{}, News: []string{}, Can: can(), Epic: &EpicView{Design: true, Total: 1, Children: []EpicChildRow{
					{Key: "DEMO-125", Summary: "Keep the lesson rows per poster", Status: "To Do", BlockedBy: []string{}},
				}}},
			{Key: "DEMO-100", Summary: "Posters epic", Status: "In Progress", Line: "idle", Tone: "idle", Repos: []string{}, News: []string{}, Can: can(),
				Epic: previewEpic()},
			{Key: "DEMO-113", Summary: "Move every poster retry, export and lesson report to the new delivery pipeline", Status: "In Progress",
				Line: "idle", Tone: "idle", Repos: []string{}, News: []string{}, Can: can("release"), Epic: previewDoneEpic()},
			{Key: "DEMO-114", Summary: "Retire the old poster queue", Status: "Finished", Closed: true, Line: "idle", Tone: "idle", Repos: []string{}, News: []string{},
				Can: can("purge"), Epic: previewDoneEpic()},
			{Key: "DEMO-115", Summary: "Name the lesson statuses", Status: "In Progress", Line: "tick Next item", Stage: "release", Tone: "you", You: true, Repos: []string{}, News: []string{},
				Can: can(), Hold: []string{"Next item #1, tick or drop it: tell support"}, Epic: previewDoneEpic()},
		}},
	}
}

func previewOpenEpics() []OpenEpic {
	return []OpenEpic{
		{Key: "DEMO-130", URL: "https://jira.example/browse/DEMO-130", Summary: "Lesson export", Status: "To Do", Can: can("start")},
		{Key: "DEMO-131", URL: "https://jira.example/browse/DEMO-131", Status: "Backlog", Can: can(),
			Why:     "stopping: DEMO-131-planner-of-the-delivery-pipeline finishing its turn",
			Summary: "Move every poster retry, export and lesson report to the new delivery pipeline"},
	}
}

// previewQueue: highest priority first, the older first within one, the unprioritized last.
func previewQueue(at int64) []TaskQueueRow {
	const day = 24 * 3600

	epic := previewInEpic()

	return []TaskQueueRow{
		{Key: "DEMO-140", URL: "https://jira.example/browse/DEMO-140", Summary: "Poster export fails on large lessons", Status: "In Progress",
			Priority: "Highest", Created: at - 21*day, Updated: at - 2*3600, InEpic: epic, Card: true},
		{Key: "DEMO-141", URL: "https://jira.example/browse/DEMO-141", Summary: "Retry the lesson report after a timeout", Status: "To Do",
			Priority: "High", Created: at - 9*day, Updated: at - 3*day, InEpic: epic},
		{Key: "DEMO-142", URL: "https://jira.example/browse/DEMO-142", Status: "To Do", Priority: "High", Created: at - 2*day, Updated: at - 40*60,
			Summary: "Move every poster retry, export and lesson report to the new delivery pipeline"},
		{Key: "DEMO-143", URL: "https://jira.example/browse/DEMO-143", Summary: "Update the poster icons", Status: "Backlog",
			Priority: "Low", Created: at - 60*day, Updated: at - 14*day},
		{Key: "DEMO-144", URL: "https://jira.example/browse/DEMO-144", Summary: "Triage the lesson feedback", Status: "Inbox",
			Created: at - 3600, Updated: at - 600},
	}
}

func previewInEpic() *EpicRef {
	return &EpicRef{Key: "DEMO-100", Title: "Posters epic", URL: "https://jira.example/browse/DEMO-100", Led: true}
}

// previewDoneEpic is an epic with its one task done.
func previewDoneEpic() *EpicView {
	return &EpicView{Done: 1, Total: 1, Children: []EpicChildRow{
		{Key: "DEMO-126", Summary: "Drop the old poster queue", Status: "Finished", Done: true, BlockedBy: []string{}},
	}}
}

// previewEpic: 2 of 6 done; the user's child with a card, another person's, an unassigned one it blocks, the user's To Do.
func previewEpic() *EpicView {
	return &EpicView{Done: 2, Total: 6, Children: []EpicChildRow{
		{Key: "DEMO-101", Summary: "Retry the poster on a timeout", Status: "In Progress", Assignee: "Me", Mine: true, Working: true, Card: true, BlockedBy: []string{}},
		{Key: "DEMO-121", Summary: "Export the posters to the lesson", Status: "In Progress", Assignee: "Alice", Working: true, BlockedBy: []string{}},
		{Key: "DEMO-122", Summary: "Show the poster retries to support", Status: "To Do", BlockedBy: []string{"DEMO-101"}},
		{Key: "DEMO-110", Summary: "Fresh from Jira", Status: "To Do", Assignee: "Me", Mine: true, BlockedBy: []string{}},
		{Key: "DEMO-123", Summary: "Name the poster statuses", Status: "Finished", Assignee: "Me", Mine: true, Done: true, BlockedBy: []string{}},
		{Key: "DEMO-124", Summary: "Drop the old poster cron", Status: "Finished", Assignee: "Alice", Done: true, BlockedBy: []string{}},
	}}
}

func previewSessions() []SessionRow {
	subs := []AgentRow{
		{ID: "a1", Desc: "Code the retry budget", Model: "opus", Type: "general-purpose", Epoch: previewAgo("3m")},
		{ID: "a2", Desc: "#89 review the branch", Model: "opus", Type: "general-purpose", Epoch: previewAgo("2m")},
		{ID: "a3", Desc: "Search the hooks", Model: "haiku", Type: "Explore", Epoch: previewAgo("1m")},
		{ID: "a5", Desc: "Review the branch against plan-89", Model: "opus", Type: "general-purpose", Epoch: previewAgo("1m")},
		{ID: "a4", Desc: "Worker or planner: who proposes a Makefile change?", Model: "opus", Type: "sage", Epoch: previewAgo("30s")},
		{ID: "a6", Desc: "#89 Check #/issues at 430", Model: "opus", Type: "designer", Epoch: previewAgo("1m")},
		{ID: "a12", Desc: "#89 Fix the retry findings", Model: "sonnet", Type: "coder", Epoch: previewAgo("2m")},
		{ID: "a10", Desc: "#94 architect plan", Model: "opus", Type: "architect", Epoch: previewAgo("1m")},
		{ID: "a9", Desc: "#95 lead groom new issues", Model: "opus", Type: "lead", Epoch: previewAgo("1m")},
	}

	sessions := []SessionRow{
		{Name: "area:steward:12", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("1m"), Tokens: 18_000, Model: "sonnet", Call: true},
		{Name: "area:designer:10", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("10m"), Model: "opus", Call: true},
		{Name: "item:97:coder:2", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("2m"), Model: "sonnet", Call: true, Item: "issue"},
		{Name: "item:90:reviewer:1", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("1m"), Model: "opus", Call: true, Item: "issue"},
		{Name: "item:101:lead:1", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("1m"), Model: "sonnet", Call: true, Item: "issue"},
		{Name: "ask:sage:3", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("30s"), Model: "opus", Call: true},
		{Name: "DEMO-101", Kind: "planner", Task: "DEMO-101", State: "running", Busy: true, Epoch: previewAgo("1h"), Ctx: 55, Tokens: 412_000, Call: true,
			Agents: []AgentRow{subs[0],
				{ID: "c2", Desc: "Find the retry callers", Model: "haiku", Type: "Explore", Epoch: previewAgo("1m")},
				{ID: "c3", Desc: "Retry the poster or fail it?", Model: "opus", Type: "sage", Epoch: previewAgo("40s")}},
			Shells: []ShellRow{{ID: "c4", Desc: "shell", Cmd: "go test ./pictures/...", Epoch: previewAgo("6m")}}},
		{Name: "item:201:coder:1", Kind: "step", Task: "DEMO-101", State: "running", Epoch: previewAgo("50m"), Ctx: 85, Tokens: 1_240_000, Model: "sonnet", Call: true, Item: "part"},
		{Name: "item:202:coder:1", Kind: "step", Task: "DEMO-101", State: "running", Busy: true, Epoch: previewAgo("20m"), Ctx: 30, Tokens: 96_000, Model: "sonnet", Call: true, Item: "part"},
		{Name: "DEMO-102", Kind: "planner", Task: "DEMO-102", State: "running", Epoch: previewAgo("3h"), Wind: "saving", Call: true},
		{Name: "item:13:reviewer:1", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("4m"), Ctx: 22, Tokens: 61_000, Model: "opus", Call: true, Item: "review"},
		{Name: "item:14:reviewer:2", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("1m"), Model: "opus", Call: true, Item: "review"},
		{Name: "item:31:reviewer:90", Kind: "step", State: "running", Busy: true, Epoch: previewAgo("10m"), Call: true, Item: "review", Agents: []AgentRow{
			{ID: "r1", Desc: "Search the diff for leftovers", Model: "haiku", Type: "Explore", Epoch: previewAgo("2m")},
			{ID: "r2", Desc: "Is the new hook gated?", Model: "opus", Type: "sage", Epoch: previewAgo("1m")}},
			Shells: []ShellRow{{ID: "r3", Desc: "shell", Cmd: "git diff main --stat", Epoch: previewAgo("3m")}}},
		{Name: "rollout:pictures:stage:v1.2.3", Kind: "rollout", State: "running", Epoch: previewAgo("4m"), Call: true},
		{Name: "chat-DEMO-111", Kind: "chat", Task: "DEMO-111", State: "running", Busy: true, Epoch: previewAgo("12m"),
			Remote: true, Title: "research: example-observability", Bridge: "session_demo", Profile: "work"},
		{Name: "chat-1", Kind: "chat", State: "running", Epoch: previewAgo("7m"), Remote: true, Title: "new chat", Profile: "patrol"},
		{Name: "chat-2", Kind: "chat", State: "parked", Epoch: previewAgo("3h"), Profile: "work"},
		{Name: "chat-3", Kind: "chat", State: "running", Epoch: previewAgo("20m"), Remote: true,
			Title: "A long chat about retries of failed poster renders and the budget each customer gets", Profile: "work"},
		{Name: "chat-4", Kind: "chat", State: "running", Epoch: previewAgo("25m"), Remote: true, Title: "review !42 pictures",
			Profile: "work"},
	}

	previewFill(sessions)

	return sessions
}

// previewFill gives the fixture sessions the model and effort the board carries.
func previewFill(sessions []SessionRow) {
	models := map[session.Kind][2]string{"planner": {"opus", ""}, "step": {"opus", ""},
		"chat": {"opus", ""}, "rollout": {"sonnet", ""}}
	efforts := map[string]string{"architect": "high", "lead": "high", "designer": "high", "sage": "high", "pipeline": "medium", "coder": "low"}

	for i := range sessions {
		s := &sessions[i]

		model := models[s.Kind]
		if s.Kind == "step" {
			model = [2]string{s.Model, ""}
		}

		s.Model, s.Effort = model[0], model[1]

		for a := range s.Agents {
			s.Agents[a].Effort = efforts[s.Agents[a].Type]
		}
	}
}

// previewDesigns are the splits that wait for approval on the demo board's tasks, by task key.
func previewDesigns() map[string]PendingDesign {
	teamReview := false

	return map[string]PendingDesign{"DEMO-109": {Parts: []tracker.PartSpec{
		{Name: "pictures", Repo: "gitlab/acme/go/pictures", Title: "Retry budget in the poster client", Size: "M",
			Items:    []string{"retry once within the budget", "read the budget per customer"},
			DoneWhen: []string{"a poster over the budget fails without a second call", "a customer without a budget keeps one try"},
			Test:     []string{"a timed out poster settles on the retry"}},
		{Name: "lesson", Repo: "gitlab/acme/go/lesson", Title: "A retry row per poster", Size: "S", After: []string{"pictures"},
			Branch: "DEMO-109-lesson", AfterItems: []int64{4}, TeamReview: &teamReview, Instructions: []int64{12},
			DoneWhen: []string{"each retry leaves one `poster_retry` row"}},
	}, File: []string{"pictures", "lesson"}, Hash: strings.Repeat("0a", 32)}}
}

func (d *previewDesk) Task(_ context.Context, key string) (*TaskDetail, error) {
	if !slices.Contains(d.keys, key) {
		return nil, fmt.Errorf("%w: %s", errNoFixture, key)
	}

	trees := map[string][]Tree{
		"DEMO-101": {{Dir: "acme/pictures", Branch: "DEMO-101-retry", Adds: 5, Dels: 1}, {Dir: "acme/posters", Branch: "DEMO-101-poster-with-a-long-branch-name"}},
		"DEMO-102": {{Dir: "acme/pictures", Branch: "DEMO-102-ask", Adds: 5, Dels: 1}},
	}

	var design *PendingDesign
	if split, ok := previewDesigns()[key]; ok {
		design = &split
	}

	if key == "DEMO-112" {
		design = &PendingDesign{Parts: []tracker.PartSpec{}, Tasks: []DesignTask{
			{Name: "lesson-rows", Summary: "Write a lesson row per poster", Description: "Each poster writes **one** row; retries update it."},
			{Name: "lesson-report", Summary: "Report the lesson per customer", Description: "A daily report from the rows.", After: []string{"lesson-rows"}},
			{Name: "drop-old-lesson", Summary: "Drop the old lesson table", Description: "Once the report reads the rows.", After: []string{"lesson-report", "DEMO-125"}},
		}}
	}

	var (
		asks []PlannerAsk
		call string
	)

	askedAt := PreviewNow() - 240

	if key == "DEMO-102" {
		m := previewAsk(askedAt)
		asks, call = []PlannerAsk{{ID: m.ID, At: m.At, Question: m.Text, Options: m.Options}}, "waiting"
	}

	events := previewJournal(askedAt)

	if key == "DEMO-111" || key == "DEMO-103" {
		call = map[bool]string{true: "locked"}[key == "DEMO-111"]

		events = append(events, JournalEvent{At: 1760000490, Kind: "chat.result", Who: "chat",
			Text: "Plan agreed: pictures gets the retry budget, lesson a retry row per poster. Design stored for approval."})
	}

	return &TaskDetail{
		Stage:        map[string]string{"DEMO-101": "parts", "DEMO-102": "design", "DEMO-103": "parts", "DEMO-109": "design", "DEMO-111": "research", "DEMO-112": "design"}[key],
		Asks:         asks,
		Call:         call,
		Design:       design,
		Items:        previewItems(key),
		CanEditItems: slices.Contains([]string{"DEMO-101", "DEMO-115", "DEMO-117", "DEMO-118"}, key),
		Trees:        trees[key],
		Key:          key,
		Card:         "# " + key + "\n\n## Scope\n\n- retry the poster\n- keep the lesson intact\n\n```go\nfunc retry() {}\n```\n",
		Files:        []CardFile{{Name: "task.md", Size: 1200, At: 1760000000}, {Name: "plan-pictures.md", Size: 3400, At: 1760000100}},
		Journal:      events,
		News: []JournalEvent{{At: 1760000250, Kind: "MR", Text: "pictures!7: CI passed", Who: "patrol"},
			{At: 1760000260, Kind: "MR", Text: "pictures!7: alice opened a thread", Who: "patrol"}},
		Shared: []SharedFile{{Name: "1760000300-you-stage.log", Who: "you", At: 1760000300, Size: 2048},
			{Name: "1760000400-planner-budget.png", Who: "planner", At: 1760000400, Size: 40960, Image: true}},
		Proposals: previewProposals(key),
	}, nil
}

// previewItems: DEMO-101 has open, rollout and closed Next items; DEMO-102's are held while the planner works; those of
// DEMO-115, DEMO-117 and DEMO-118 hold a finished epic, a done task and one closed in Jira.
func previewItems(key string) []TaskItem {
	switch key {
	case "DEMO-101":
		return []TaskItem{
			{ID: 1, Kind: "plain", Text: "Check the retry budget on stage", State: "open"},
			{ID: 2, Kind: "rollout", Env: "stage", Service: "pictures", Part: "pictures", Text: "pictures on stage", State: "open"},
			{ID: 3, Kind: "plain", Text: "Ask the lesson owners about the proto", State: "done", ClosedBy: "user", ClosedAt: 1760000200},
			{ID: 4, Kind: "plain", Text: "Backfill the old posters", State: "dropped", ClosedBy: "planner", ClosedAt: 1760000300},
		}
	case "DEMO-102":
		return []TaskItem{{ID: 5, Kind: "plain", Text: "Confirm the prod window", State: "open"}}
	case "DEMO-115":
		return []TaskItem{{ID: 1, Kind: "plain", Text: "tell support", State: "open"}}
	case "DEMO-117":
		return []TaskItem{
			{ID: 6, Kind: "plain", Text: "Tell support about the digest", State: "open"},
			{ID: 7, Kind: "plain", Text: "Turn the old digest off next month", State: "open"},
			{ID: 8, Kind: "rollout", Env: "prod", Service: "pictures", Text: "no send errors", State: "open"},
			{ID: 10, Kind: "plain", Text: "Ask the lesson owners about the proto", State: "done", ClosedBy: "user", ClosedAt: 1760000200},
		}
	case "DEMO-118":
		return []TaskItem{{ID: 9, Kind: "plain", Text: "Delete the thumbnail bucket", State: "open"}}
	}

	return nil
}

func previewJournal(askedAt int64) []JournalEvent {
	return []JournalEvent{
		{At: 1760000100, Kind: "task.session", Text: "item:201:coder:1 started", Who: "patrol"},
		{At: 1760000150, Kind: "mail", Text: "to DEMO-101: plan ready for review", Who: "coder"},
		{At: 1760000160, Kind: "mail", Text: "to DEMO-101:pictures: plan approved, go", Who: "planner"},
		{At: 1760000200, Kind: "patrol", Text: "asked the planner to save and clear (context 82%)", Who: "patrol"},
		{At: 1760000300, Kind: "comment", Text: "Here is the log from stage; the retry fires twice."},
		{At: 1760000400, Kind: "share", Text: "The retry budget as the page will show it."},
		{At: askedAt, Kind: "planner.asked", Text: "Tag the pictures service for prod now, or wait for the lesson part?", Who: "planner"},
		{At: 1760000450, Kind: "mr", Text: "replied on !7 pictures", Who: "planner"},
		{At: 1760000460, Kind: "jira", Text: "commented on DEMO-101", Who: "planner"},
		{At: 1760000470, Kind: "deploy", Text: "deployed !7 pictures to stage", Who: "user"},
		{At: 1760000480, Kind: "task.session", Text: "item:202:coder:1 ended", Who: "patrol"},
	}
}

func previewProposals(key string) []Proposal {
	if key != "DEMO-101" {
		return nil
	}

	return []Proposal{{ID: 3, Owner: "task:DEMO-101", Author: "DEMO-101:pictures", Target: "repo", Repo: "acme/pictures",
		Branch: "DEMO-101-retry", Path: "Makefile", Why: "run the retry tests on their own", State: "open", At: 1760000500,
		Current: strings.Repeat("a", 64), Patch: "diff --git a/Makefile b/Makefile\n--- a/Makefile\n+++ b/Makefile\n" +
			"@@ -1,3 +1,4 @@\n test:\n \tgo test ./...\n+\tgo test -run Retry ./poster/...\n lint:\n"},
		{ID: 4, Owner: "task:DEMO-101", Author: "DEMO-101:notes", Target: "repo", Repo: "gitlab/acme/go/pictures",
			Branch: "DEMO-101-notes", Path: ".golangci.yml", Why: "lint the notes package", State: "open", At: 1760000510,
			Current: strings.Repeat("b", 64), Patch: "diff --git a/.golangci.yml b/.golangci.yml\n--- a/.golangci.yml\n" +
				"+++ b/.golangci.yml\n@@ -1,2 +1,3 @@\n linters:\n   default: standard\n+  enable: [revive]\n"},
		{ID: 5, Owner: "task:DEMO-101", Author: "DEMO-101:lint", Target: "repo", Repo: "gitlab/acme/go/pictures",
			Branch: "DEMO-101-lint", Path: ".gitlab-ci.yml", Why: "run the linter in CI", State: "open", At: 1760000520,
			Current: strings.Repeat("c", 64), Patch: "diff --git a/.gitlab-ci.yml b/.gitlab-ci.yml\n--- a/.gitlab-ci.yml\n" +
				"+++ b/.gitlab-ci.yml\n@@ -1,2 +1,3 @@\n lint:\n   script:\n+    - make lint\n"}}
}

func (d *previewDesk) CommentTask(context.Context, string, string, []tracker.Blob, []tracker.Blob) error {
	return nil
}

func (d *previewDesk) AnswerTask(context.Context, string, int64, string, string, []tracker.Blob, []tracker.Blob) error {
	return nil
}

func (d *previewDesk) DeliveryFile(int64, int) (path, kind string) {
	return "", ""
}

func (d *previewDesk) PostReplies(context.Context, int64, []tracker.Reply, string) error {
	return nil
}

func (d *previewDesk) ShipPart(context.Context, int64, []string, bool, string, []int, []int, tracker.MRText, []tracker.Blob,
	[]tracker.Blob,
) error {
	return nil
}

func (d *previewDesk) SharedFile(_, name string) (path string, isImage bool) {
	if strings.HasSuffix(name, ".png") && len(d.shots) > 0 {
		return d.shots[0], true
	}

	if len(d.docs) > 0 {
		return d.docs[0], false
	}

	return "", false
}

// Review serves the fixture reviews: 7 has findings of each state, 8 none, 15 two open ones while its chat is open, 16
// two picked ones, ready to post.
func (d *previewDesk) Review(id string) *ReviewDetail {
	const mr = "https://gitlab.example/acme/pictures/-/merge_requests/"

	switch id {
	case "11":
		return &ReviewDetail{ID: "11", URL: mr + "24", Repo: "posters", State: "done", SHA: "fedcba987654", Head: "fedcba987654", ReviewedSHA: "abcdef012345", Verdict: "need-work",
			Summary: "### What it changes\n\n- splits the poster job into fetch and send",
			Findings: []ReviewFinding{
				{N: 1, Severity: "blocker", Path: "poster/send.go", Line: 20, Text: "A failed send is lost.", Status: "fixed", Posted: true},
				{N: 2, Severity: "should", Path: "poster/fetch.go", Line: 8, Text: "Page the fetch.", Status: "open", Posted: true},
			}}
	case "7", "12", "13", "14":
		return &ReviewDetail{ID: id, URL: mr + "20", Repo: "pictures", State: "done", SHA: "0123456789ab", Head: "0123456789ab", ReviewedSHA: "0123456789ab", Verdict: "need-work",
			Summary: "### What it changes\n\n- adds a retry budget to the poster job\n- moves the backoff into `retry.go`\n\nThe budget is never reset between jobs.",
			Findings: []ReviewFinding{
				{N: 1, Severity: "blocker", Path: "poster/retry.go", Line: 41, Text: "The budget is shared by every job, so one slow poster starves the rest.", Status: "open", Confidence: 95, Verified: true},
				{N: 2, Severity: "should", Path: "poster/job.go", Line: 12, Text: "Log the attempt number.", Comment: "Please log the attempt number with the job id.", Status: "open"},
				{N: 3, Severity: "nit", Path: "poster/job.go", Line: 77, Text: "Name the constant.", Status: "dropped"},
				{N: 4, Severity: "question", Path: "poster/retry.go", Line: 9, Text: "Can the jitter be negative?", Status: "open", Confidence: 80},
				{N: 5, Severity: "nit", Path: "README.md", Line: 3, Text: "Typo.", Status: "open", Posted: true},
			}}
	case "16":
		return &ReviewDetail{ID: "16", URL: mr + "43", Repo: "pictures", State: "asking", SHA: "7c8d9e0f1a2b", Head: "7c8d9e0f1a2b", ReviewedSHA: "7c8d9e0f1a2b", Verdict: "need-work",
			Summary: "### What it changes\n\n- pages the picture list",
			Findings: []ReviewFinding{
				{N: 1, Severity: "should", Path: "list/page.go", Line: 22, Text: "The last page repeats a picture.", Comment: "The last page repeats the picture that ends the one before it.", Status: "open", Picked: true, Confidence: 90, Verified: true},
				{N: 2, Severity: "nit", Path: "list/page.go", Line: 40, Text: "Name the page size.", Status: "open", Picked: true},
				{N: 3, Severity: "nit", Path: "list/list.go", Line: 7, Text: "Drop the empty line.", Status: "open"},
			}}
	case "8":
		return &ReviewDetail{ID: "8", URL: mr + "21", Repo: "lesson", State: "idle", Findings: []ReviewFinding{}}
	case "15":
		return &ReviewDetail{ID: "15", URL: mr + "31", Repo: "pictures", State: "done", SHA: "5a6b7c8d9e0f", Head: "5a6b7c8d9e0f", ReviewedSHA: "5a6b7c8d9e0f", Verdict: "need-work",
			Summary: "### What it changes\n\n- rounds every fee once, at the end of the sum",
			Findings: []ReviewFinding{
				{N: 1, Severity: "blocker", Path: "sizes/round.go", Line: 14, Text: "A size split across parts is rounded twice.", Status: "open"},
				{N: 2, Severity: "should", Path: "sizes/round.go", Line: 30, Text: "Name the rounding mode.", Status: "open"},
			}}
	}

	return nil
}

func (d *previewDesk) File(_ context.Context, key, _ string) (string, error) {
	if !slices.Contains(d.keys, key) {
		return "", fmt.Errorf("%w: %s", errNoFixture, key)
	}

	return "1. change the retry\n2. test it\n", nil
}

func (d *previewDesk) ResearchFile(slug, name string) (string, error) {
	if slug != "queue-lag" && slug != "retry-policy" {
		return "", fmt.Errorf("%w: %s", errNoFixture, slug)
	}

	return "# Why the stage queue lags\n\nThe consumer batches **250** messages and commits after each batch.\n\nSee " + name + ".\n", nil
}

func (d *previewDesk) Diff(_ context.Context, key, repo, branch, scope string) (*Diff, error) {
	if !slices.Contains(d.keys, key) {
		return nil, fmt.Errorf("%w: %s", errNoFixture, key)
	}

	if scope == "" {
		scope = "round"
	}

	base := "main"
	if scope == "round" {
		base = "89abcde"
	}

	return &Diff{
		Repo: repo, Branch: branch, Base: base, Scope: Scope(scope), Pushed: "89abcde", Dirty: true, Truncated: key == "DEMO-102", Untracked: []string{"notes.txt"},
		Commits: []Commit{{SHA: "0123456", Author: "claude", At: 1760000300, Subject: "Retry the poster"}},
		Patch: "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,4 @@\n package x\n-func f() {}\n+func f() {\n+\tretry()\n+}\n" +
			"diff --git a/retry.go b/retry.go\nnew file mode 100644\n--- /dev/null\n+++ b/retry.go\n@@ -0,0 +1,2 @@\n+package x\n+func retry() {}\n" +
			"diff --git a/old.go b/new.go\nsimilarity index 100%\nrename from old.go\nrename to new.go\n",
	}, nil
}

const (
	previewLandedIssue = 94  // its proposals show landed, applied and one the land did not write
	previewUnreadIssue = 102 // its config.yml has no rows
	previewOtherIssue  = 109 // its config.yml changes no key
)

// IssueDiff serves the fixture task diff as the issue's lane, with a lane proposal and a config.yml, waiting.
func (d *previewDesk) IssueDiff(ctx context.Context, id int64) (*Diff, error) {
	out, err := d.Diff(ctx, "DEMO-101", "patrol", fmt.Sprintf("steward-i%d", id), "branch")
	if out == nil {
		return nil, err
	}

	out.Pushed = ""
	owner, author := fmt.Sprintf("issue:%d", id), fmt.Sprintf("item:%d:coder:2", id)
	lane := Proposal{ID: 21, Owner: owner, Author: author, Target: "lane", Path: "retry.go", File: "retry.go",
		Why: "the retry helper is shared", State: "waiting", At: previewAgo("12m")}
	conf := Proposal{ID: 22, Owner: owner, Author: author, Target: "file", Path: "/w/patrol/config.yml",
		File: "w/patrol/config.yml", Why: "set the retry budget", State: "waiting", At: previewAgo("11m"), Patch: previewBudgetPatch,
		Changes: &ProposalChanges{Rows: []SettingChange{}, Waits: "The rows come after the code step."}}

	switch id {
	case previewUnreadIssue:
		conf.Changes = &ProposalChanges{Rows: []SettingChange{}, Error: "This issue's build does not read this file, so there are no rows."}
	case previewOtherIssue:
		conf.Why, conf.Patch = "say what the slots are", "diff --git a/w/patrol/config.yml b/w/patrol/config.yml\n--- a/w/patrol/config.yml\n"+
			"+++ b/w/patrol/config.yml\n@@ -1,2 +1,3 @@\n+# slots of the steward\n issues:\n   parallel: 2\n"
		conf.Changes = &ProposalChanges{Rows: []SettingChange{}, Other: true}
	}

	out.Proposed = []Proposal{lane, conf}

	if id == previewLandedIssue {
		slots := previewChange("issues", "steps.code.parallel", "", "2", "0", previewSlotsDoc)
		slots.Live = true
		conf.Changes = &ProposalChanges{Other: true, Rows: []SettingChange{
			previewChange("app", "log.level", "WARN", "INFO", "INFO", "log level: debug, info, warn or error"), slots, previewBudget(),
			{Feature: "steward", Key: "duty_hours", Was: "8h", Gone: true, Store: "config.yml"}}}
		conf.Patch += "@@ -9,3 +10,2 @@\n steward:\n-  duty_hours: 8h\n   duty: true\n"
		lane.State, conf.State = "applied", "applied"
		out.Proposed = []Proposal{lane, conf, {ID: 23, Owner: owner, Author: author, Target: "file", Path: "~/.claude/settings.json",
			File: "~/.claude/settings.json", Why: "allow the retry tests", State: "open", Failed: "write ~/.claude/settings.json: permission denied", At: previewAgo("10m"), Current: strings.Repeat("b", 64)}}
		out.Patch += "diff --git a/~/.claude/settings.json b/~/.claude/settings.json\n--- a/~/.claude/settings.json\n+++ b/~/.claude/settings.json\n" +
			"@@ -1,3 +1,4 @@\n {\n   \"permissions\": {\n+    \"allow\": [\"Bash(make test)\"],\n   }\n"
	}

	out.Proposed = previewCardDiff(id, out.Proposed)

	return out, err
}

var errPreviewNoBase = errors.New("no base commit to compare with: patrol has not checked the MR out yet")

// The fixture review never checked out, whose diff cannot be read, and the one whose diff is cut.
const (
	previewUnreadReview = 8
	previewCutReview    = 12
)

// ReviewDiff serves a small patch, with markup in it, as the MR of a fixture review.
func (d *previewDesk) ReviewDiff(_ context.Context, id int64) (*Diff, error) {
	if d.Review(strconv.FormatInt(id, 10)) == nil {
		return nil, tracker.ErrNoItem
	}

	if id == previewUnreadReview {
		return nil, errPreviewNoBase
	}

	return &Diff{
		Repo: "pictures", Branch: "retry-budget", Base: "89abcde", Scope: ScopeBranch, Truncated: id == previewCutReview,
		Commits: []Commit{{SHA: "0123456", Author: "alice", At: 1760000300, Subject: "Add a retry budget"}},
		Patch: "diff --git a/poster/retry.go b/poster/retry.go\n--- a/poster/retry.go\n+++ b/poster/retry.go\n@@ -8,4 +8,6 @@ package poster\n type budget struct {\n-\tleft int\n+\tleft  int\n+\tlabel string // <b onclick=\"alert(1)\">budget</b>\n+\tstep  int\n }\n" +
			"diff --git a/poster/job.go b/poster/job.go\n--- a/poster/job.go\n+++ b/poster/job.go\n@@ -10,3 +10,4 @@\n func run() {\n+\tspend(1)\n \tsend()\n }\n" +
			"diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1,2 @@\n # Poster\n+<script>retry()</script>\n",
	}, nil
}

func (d *previewDesk) IssueView(_ context.Context, id int64) (tracker.ItemView, error) {
	for k := range d.issues {
		if d.issues[k].ID == id {
			return d.issues[k], nil
		}
	}

	for k := range d.cards {
		if d.cards[k].ID == id && d.cards[k].Kind == tracker.KindReview {
			return d.cards[k], nil
		}
	}

	return tracker.ItemView{}, tracker.ErrNoItem
}

const previewTalkPart = 201 // the retry part, whose banter spans more than one page

// previewBanterCards are the fixture parts and reviews; the retry part has two pages of comments.
func previewBanterCards(b *Dashboard, reviews []tracker.ItemView, now int64) []tracker.ItemView {
	var out []tracker.ItemView

	for i := range b.Tasks {
		out = append(out, b.Tasks[i].Parts...)
	}

	out = append(out, reviews...)

	for i := range out {
		if out[i].ID != previewTalkPart {
			continue
		}

		for n := range int64(DefaultLimits().Window + 5) {
			author := tracker.AuthorUser
			if n%2 == 1 {
				author = tracker.RoleForeman
			}

			out[i].Comments = append(out[i].Comments, tracker.Comment{ID: 900 + n, Item: out[i].ID, At: now - 7200 + 60*n,
				Author: author, Body: fmt.Sprintf("Retry budget note %d.", n+1)})
		}
	}

	return out
}

// IssueBanter pages the banter of a fixture issue, part or review.
func (d *previewDesk) IssueBanter(ctx context.Context, id int64, before string) (*BanterPage, error) {
	f, err := d.IssueFeed(ctx, id)
	if err != nil {
		return nil, err
	}

	return f.Page(before)
}

// IssueFeed is the banter feed of a fixture issue, part or review.
func (d *previewDesk) IssueFeed(ctx context.Context, id int64) (*BanterFeed, error) {
	v, err := d.banterView(ctx, id)
	if err != nil {
		return nil, err
	}

	f := &BanterFeed{View: v, Window: DefaultLimits().Window}
	if v.Kind != tracker.KindIssue {
		return f, nil
	}

	if f.Groom, err = d.ItemDocs(ctx, id, tracker.DocGroom); err != nil {
		return nil, err
	}

	if f.Result, err = d.ItemDocs(ctx, id, tracker.DocResult); err != nil {
		return nil, err
	}

	return f, nil
}

// AreaBanter pages the banter of a fixture agent.
func (d *previewDesk) AreaBanter(_ context.Context, agent, before string) (*BanterPage, error) {
	i := slices.IndexFunc(d.areas, func(c AreaCard) bool { return c.Area.Agent == agent })
	if i < 0 {
		return nil, ErrNoArea
	}

	c := &d.areas[i]

	return AreaBanter(c.Runs, c.Messages, c.Sent, c.Talk, before, DefaultLimits().Window)
}

func (d *previewDesk) ItemDocs(ctx context.Context, id int64, kind string) ([]tracker.DocVersion, error) {
	if vs := d.history[id][kind]; len(vs) > 0 {
		return vs, nil
	}

	v, err := d.IssueView(ctx, id)

	return latestVersion(&v, kind), err
}

// latestVersion is the view's latest document of kind as a single version, dated by the view.
func latestVersion(v *tracker.ItemView, kind string) []tracker.DocVersion {
	body, ok := v.Docs[kind]
	if !ok {
		return []tracker.DocVersion{}
	}

	at := cmp.Or(v.Updated, v.Created)
	if kind == tracker.DocResult && v.Closed != 0 {
		at = v.Closed
	}

	return []tracker.DocVersion{{Version: 1, At: at, Body: body}}
}

func (d *previewDesk) Question(_ context.Context, id int64) (bus.QuestionBlock, error) {
	if ask := previewAsk(0); id == ask.ID {
		return *ask.Blocks.Question, nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	// An ask of the fixture issues offers its own options; any other id offers every option the fixtures hold.
	own, all := bus.QuestionBlock{Text: "?", Free: true}, bus.QuestionBlock{Text: "?", Free: true}
	seen, found := map[string]bool{}, false

	for i := range d.issues {
		for j := range d.issues[i].Asks {
			a := &d.issues[i].Asks[j]

			for _, o := range a.Options {
				opt := bus.Option{Key: o.Key, Label: o.Label, Action: o.Action}
				if a.ID == id {
					own.Options, found = append(own.Options, opt), true
				}

				if !seen[o.Key] {
					seen[o.Key] = true

					all.Options = append(all.Options, opt)
				}
			}
		}
	}

	if found {
		return own, nil
	}

	return all, nil
}

func (d *previewDesk) Answer(context.Context, int64, string, string, []tracker.Blob, []tracker.Blob) error {
	return nil
}

func (d *previewDesk) AnswerPicked(context.Context, int64, string, string, []int, []int, []tracker.Blob, []tracker.Blob) error {
	return nil
}

func previewMarks(repos []string) []InstructionMark {
	out := make([]InstructionMark, len(repos))
	for i, r := range repos {
		out[i].Repo = r
	}

	return out
}

func (d *previewDesk) AddInstruction(_ context.Context, text, detail, target string, repos []string, askOff bool) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	id := int64(1)
	for i := range d.instructions {
		id = max(id, d.instructions[i].ID+1)
	}

	d.instructions = append(d.instructions, InstructionRow{ID: id, Text: text, Detail: detail, Target: target, Source: "user", State: "on",
		AskOff: askOff, Marks: previewMarks(repos), Created: PreviewNow(), Start: target == previewRequest})
	d.share(target, len(text))

	return id, nil
}

func (d *previewDesk) EditInstruction(_ context.Context, id int64, text, detail, target string, repos []string, askOff bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	i := slices.IndexFunc(d.instructions, func(w InstructionRow) bool { return w.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: %d", errNoFixture, id)
	}

	w := &d.instructions[i]
	d.share(w.Target, -len(w.Text))
	d.share(target, len(text))

	was := w.Marks
	w.Text, w.Detail, w.Target, w.AskOff, w.Marks = text, detail, target, askOff, previewMarks(repos)

	for k := range w.Marks {
		if j := slices.IndexFunc(was, func(m InstructionMark) bool { return m.Repo == w.Marks[k].Repo }); j >= 0 {
			w.Marks[k] = was[j]
		}
	}

	return nil
}

func (d *previewDesk) NoteInstruction(context.Context, int64, string, string) error { return nil }

func (d *previewDesk) ApproveInstruction(context.Context, int64) error { return nil }

func (d *previewDesk) RejectInstruction(context.Context, int64, string) error { return nil }

func (d *previewDesk) DeleteInstruction(context.Context, int64) error { return nil }

func (d *previewDesk) NewIssue(context.Context, tracker.Category, string, []tracker.Blob, []tracker.Blob, bool) (int64, error) {
	return 96, nil
}

func (d *previewDesk) CommentIssue(context.Context, int64, string, []tracker.Blob, []tracker.Blob, bool) (int64, error) {
	return 3, nil
}

func (d *previewDesk) SayArea(context.Context, string, string, []tracker.Blob, []tracker.Blob) error {
	return nil
}

func (d *previewDesk) AreaFile(int64, int) (path, kind string) { return "", "" }

func (d *previewDesk) ChatFiles(images, docs []tracker.Blob) ([]string, error) {
	out := make([]string, 0, len(images)+len(docs))
	for _, b := range slices.Concat(images, docs) {
		out = append(out, "_work/shared/tmp/1-"+b.Name)
	}

	return out, nil
}

func (d *previewDesk) IssueFile(id, aid int64) (path, kind string) {
	for k := range d.issues {
		for _, a := range d.issues[k].Artifacts {
			if a.Item == id && a.ID == aid {
				return a.Path, a.Kind
			}
		}
	}

	return "", ""
}

// sections adds the Status rows of the sample local feature dotfiles: a row of each tone, a linked one, one with detail.
func (d *previewDesk) sections(secs []features.BoardSection) []features.BoardSection {
	rows := []features.PageRow{
		{Tone: "idle", Text: "Nothing to do"},
		{Tone: "work", Text: "Syncing", Detail: "3 files"},
		{Tone: "you", Text: "Needs a decision", Link: "#/tasks"},
		{Tone: "fail", Text: "Last run failed", Detail: "exit 2", Link: "https://example.test/runs/7"},
		{Tone: "done", Text: "Up to date"},
	}

	out := append(slices.Clone(secs), features.PageSection("dotfiles", func(context.Context) []features.PageRow { return rows }))
	if i := slices.IndexFunc(out, func(s features.BoardSection) bool { return s.Key == "remote" }); i >= 0 {
		out[i].Build = func(context.Context) (any, error) { return previewRemote(), nil }
	}

	return out
}

// previewRemote is the remote feature's view with serve forwarding the host to another long target, a phone with a
// passkey and notifications on, one without, one on the LAN, a desktop browser, a pairing a phone claimed and the LAN entry on.
func previewRemote() map[string]any {
	const cli, addr = "/Applications/Tailscale.app/Contents/MacOS/Tailscale", "127.0.0.1:7306"

	now := PreviewNow()

	return map[string]any{
		"state": "running", "enabled": true, "host": "patrol.tail0.ts.net", "addr": addr, "serve": "elsewhere",
		"serve_target": "http://127.0.0.1:3000/grafana/d/remote-overview/tailnet-entry-points?orgId=1&refresh=30s",
		"on":           cli + " serve --bg --https=443 http://" + addr, "off": cli + " serve --https=443 off",
		"devices": []map[string]any{
			{"id": 1, "kind": "phone", "transport": "serve", "name": "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15",
				"login": "alice@example.com", "node": "100.88.3.44", "created": now - 9*86400, "last_seen": now - 300, "until": now + 7*86400 - 300, "passkey": true,
				"push":       true,
				"push_error": "the notification was not sent: Apple's push service did not answer in time"},
			{"id": 2, "kind": "phone", "transport": "serve", "name": "Mozilla/5.0 (Linux; Android 15; Pixel 9)", "login": "alice@example.com",
				"node": "100.101.7.12", "created": now - 20*86400, "last_seen": now - 8*86400, "until": now - 86400,
				"passkey": false},
			{"id": 3, "kind": "desktop", "name": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
				"transport": "", "login": "", "node": "loopback", "created": now - 2*86400, "last_seen": now - 60, "until": now + 7*86400 - 60,
				"passkey": false},
			{"id": 4, "kind": "phone", "transport": "lan", "name": "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15",
				"login": "", "node": "192.168.1.23", "created": now - 2*86400, "last_seen": now - 300,
				"until": now + 3*86400 - 300, "passkey": true},
		},
		"pairing": map[string]any{"open": true, "transport": "serve", "expires": now + 90,
			"claim": map[string]any{"id": "preview-claim", "login": "alice@example.com", "node": "100.64.12.9", "at": now - 30,
				"name": "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15"}},
		"lan": map[string]any{"made": true, "name": "mac-studio.local", "ends": now + 816*86400, "ca": "cGF0cm9sIHByZXZpZXcgQ0E=",
			"reveal": "/usr/bin/open -R /Users/alice/patrol/.run/remote-lan/ca.cer", "steps": []map[string]any{},
			"entry": map[string]any{"on": true, "state": "running", "address": "https://mac-studio.local:7443",
				"listen": "192.168.1.20:7443", "interface": "en0", "why": ""}},
	}
}

// share adds n bytes to the agents an instruction with this target names, or to every metered one when it names none.
func (d *previewDesk) share(target string, n int) {
	for _, t := range previewTargets() {
		if t.ID != target || t.Request {
			continue
		}

		for _, agent := range t.Readers {
			d.use[agent] += n
		}
	}
}

// banterView is the fixture issue, part or review the banter route pages.
func (d *previewDesk) banterView(ctx context.Context, id int64) (tracker.ItemView, error) {
	if i := slices.IndexFunc(d.cards, func(c tracker.ItemView) bool { return c.ID == id }); i >= 0 {
		return d.cards[i], nil
	}

	return d.IssueView(ctx, id)
}

// previewAreas is every agent of the registry, each with its intervals and, for some, a state the page draws: a failing
// job and a call run that filed, a conversation, a clean deep pass, a steward run that acted and a queued hand-off.
func previewAreas(now int64, areas area.Areas) []AreaCard {
	shown := previewAreaStates(now)
	cards := make([]AreaCard, 0, len(areas))

	for i := range areas {
		c := shown[areas[i].Agent]
		c.Area, c.Every, c.DeepEvery = areas[i], previewSpan(areas[i].Every()), previewSpan(areas[i].Deep)
		c.Talk, c.Window = len(c.Runs)+len(c.Messages)+len(c.Sent), DefaultLimits().Window
		c.Oldest = 0

		if areas[i].Agent == tracker.RoleDesigner {
			c.Cites = []tracker.RuleCite{
				{Rule: "free-width-first", Cites: 4, Last: now - 7200, Seq: 12, Item: 118},
				{Rule: "narrow-first", Cites: 2, Last: now - 86400, Seq: 9, Item: 117},
				{Rule: "one-separator", Cites: 1, Last: now - 6*86400, Seq: 4, Item: 112},
			}
		}

		if slices.Contains(areas[i].Panels, agents.PanelClasses) {
			c.Classes = previewClasses(now)
		}

		if areas[i].Deep > 0 {
			c.Deep = previewDeep(now, &areas[i])
		}

		for j := range c.Messages {
			if id := c.Messages[j].ID; c.Oldest == 0 || id < c.Oldest {
				c.Oldest = id
			}
		}

		cards = append(cards, c)
	}

	return cards
}

// previewDeep is the agent's deep job row: the steward's held by its intake, the designer's linked to its deep run 10.
func previewDeep(now int64, a *area.Area) *Job {
	j := &Job{Name: a.DeepJobID(), Label: area.DeepJob, Owner: a.Agent, State: JobStateOK,
		Every: previewSpan(a.Deep), Does: []string{"decides the deep pass is due", "collects the zone delta", "queues the deep pass"}}

	switch a.Agent {
	case area.Steward:
		j.Paused, j.Held = true, "intake off"
		j.QueuedBy = "renovator"
		j.QueuedWhy = "The shared brief changed: read your zone again and report each rule of your prompt that no longer holds."
	case "designer":
		j.Ran, j.AreaRun, j.Can = now-610, 10, can(CanContinue, CanFresh)
	case "guard":
		j.Ran, j.AreaRun, j.Can = now-3*3600, 7, can(CanFresh)
	}

	return j
}

// previewSpan is an interval as the page reads it: whole days, else hours.
func previewSpan(d time.Duration) string {
	switch {
	case d == 0:
		return ""
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}

	return fmt.Sprintf("%dh", d/time.Hour)
}

// previewTurns are a banter longer than one window: n finished runs of agent, each answering the message before it, oldest first.
func previewTurns(now int64, agent string, n int) (runs []area.Run, msgs []area.Message) {
	for k := range n {
		id, at := int64(100+k), now-86400+int64(k)*600

		msgs = append(msgs, area.Message{ID: id, Area: agent, At: at, Author: "patrol", Body: fmt.Sprintf("#%d needs you: user comment", 200+k), Run: id})
		runs = append(runs, area.Run{ID: id, Area: agent, Kind: area.KindMessage, Started: at + 10, Ended: at + 70, Result: area.ResAnswer,
			Tokens: 12000, Minutes: 1, Output: area.Output{Result: area.ResAnswer, Report: fmt.Sprintf("#%d answered", 200+k)}})
	}

	return runs, msgs
}

// previewBroken are two ended runs of agent, ids id and id+1: one timed out, one on a failed job.
func previewBroken(now, id int64, agent string) []area.Run {
	return []area.Run{
		{ID: id, Area: agent, Kind: area.KindMessage, Started: now - 800, Ended: now - 700, Result: area.EndTimeout},
		{ID: id + 1, Area: agent, Kind: area.KindCall, Started: now - 600, Ended: now - 500, Result: area.ResAnswer,
			Tokens: 21000, Minutes: 2, Output: area.Output{Result: area.ResAnswer, Report: "the job failed on a full disk; it passes now"}},
	}
}

func previewAreaStates(now int64) map[string]AreaCard {
	ok := func(id int64, agent, job string, age int64) jobrun.Run {
		return jobrun.Run{ID: id, Job: job, Owner: agent, Started: now - age, Ended: now - age + 20}
	}

	var older struct {
		runs []area.Run
		msgs []area.Message
	}

	older.runs, older.msgs = previewTurns(now, area.Steward, 22)

	return map[string]AreaCard{
		"guard": {
			Jobs: []jobrun.Run{
				{ID: 31, Job: "security/govulncheck", Owner: "guard", Started: now - 3*3600, Ended: now - 3*3600 + 2, Exit: 3, Fresh: true,
					Output: "Vulnerability #1: GO-2026-4410\n  Found in: golang.org/x/net@v0.44.0"},
				{ID: 32, Job: "security/security", Owner: "guard", Started: now - 3*3600 + 2, Ended: now - 3*3600 + 2},
			},
			Runs: []area.Run{{ID: 7, Area: "guard", Kind: area.KindCall, Started: now - 3*3600 + 30, Ended: now - 3*3600 + 400,
				Result: area.ResFindings, Tokens: 84000, Minutes: 6,
				Output:  area.Output{Result: area.ResFindings, Report: "golang.org/x/net has an advisory; filed #95"},
				Outcome: area.Outcome{Issues: []int64{95}}}},
		},
		"keeper": {
			DeepDue: true,
			Wait: &AreaWait{Reason: "deep slots full (2 of 2)", Queue: []QueueRow{
				{Kind: "message", ID: 4, Author: "user", Text: "Why does patrol.db grow so fast?", At: now - 1800, Anchor: "message-4"},
				{Kind: "finding", ID: 8, Author: "job:keeper/disk", Text: "disk: 91% of the volume is used", At: now - 900, Anchor: "message-8"},
				{Kind: "deep", ID: 3, Author: "user", Text: "deep pass", Anchor: "panel-jobs"},
			}},
			Jobs: []jobrun.Run{ok(33, "keeper", "store/cards", 5*3600)},
			Subscriptions: []AreaSubscription{{ID: 7, Kind: "item.state", Item: 106, Match: map[string][]string{"to": {"done", "wontfix"}},
				Standing: true, Text: "prune the worktree once it closes"}},
			Messages: []area.Message{{ID: 4, Area: "keeper", At: now - 1800, Author: "user", Body: "Why does patrol.db grow so fast?", Run: 9}},
			Runs: []area.Run{{ID: 9, Area: "keeper", Kind: area.KindMessage, Started: now - 1790, Ended: now - 1500,
				Result: area.ResAnswer, Tokens: 41000, Minutes: 5, Output: area.Output{Result: area.ResAnswer, Report: "answered",
					Answer: "The event table keeps every journal line; issue_keep prunes issues, not events."}}},
		},
		"curator":  {Jobs: []jobrun.Run{ok(34, "curator", "deps/go-outdated", 26*3600)}},
		"scribe":   {Jobs: []jobrun.Run{ok(35, "scribe", "prompts/nicks", 2*3600)}},
		"designer": {Runs: []area.Run{{ID: 10, Area: "designer", Kind: area.KindDeep, Started: now - 600}}},
		tracker.RoleForeman: {
			Health: &BoardHealth{Figures: previewForemanFigures()},
			Messages: []area.Message{{ID: 12, Area: tracker.RoleForeman, At: now - 1500, Author: "patrol",
				Body: "DEMO-101: !7 pictures has 2 new threads", Run: 13}},
			Runs: append([]area.Run{
				{ID: 13, Area: tracker.RoleForeman, Kind: area.KindMessage, Started: now - 1490, Ended: now - 1400,
					Result: area.ResAnswer, Tokens: 38000, Minutes: 1,
					Output: area.Output{Result: area.ResAnswer, Report: "lesson drafts the thread replies; asks you to post them"}},
				{ID: 14, Area: tracker.RoleForeman, Kind: area.KindDeep, Started: now - 120},
			}, previewBroken(now, 17, tracker.RoleForeman)...),
		},
		tracker.RoleInspector: {
			DeepDue: true,
			Runs:    previewBroken(now, 19, tracker.RoleInspector),
			Health: &BoardHealth{
				Figures: []HealthFigure{{Name: "rounds", Label: "rounds per item"}, {Name: "take-to-close", Label: "take to close"}},
				Findings: []HealthFinding{{Rule: "retried-twice", Subject: "#13 review",
					Text: "#13: the review step was retried 2 times since " + previewClock(now-3*3600), Since: now - 3*3600}},
			},
		},
		area.Steward: {
			DeepDue: true,
			Health:  previewStewardHealth(now),
			Messages: append(older.msgs, []area.Message{
				{ID: 5, Area: area.Steward, At: now - 1200, Author: "patrol", Body: "#90 needs you: review still blocked after 3 rounds", Run: 11},
				{ID: 6, Area: area.Steward, At: now - 60, Author: "patrol", Body: "#96 needs you: user comment",
					Blocks: previewBlocks(now - 60), Expects: bus.ExpectsAnswer},
			}...),
			Runs: append(append(older.runs, area.Run{ID: 11, Area: area.Steward, Kind: area.KindMessage, Started: now - 1190, Ended: now - 900,
				Result: area.ResAnswer, Tokens: 63000, Minutes: 5,
				Output: area.Output{Result: area.ResAnswer, Report: "#90 reruns review: the blocker is the stale fixture, not the gate",
					Answer:  "Q5: the blocker is the stale fixture; a retry is queued.",
					Actions: []area.Action{{Item: 90, Do: area.DoRetry, Step: "review", Text: "the fixture is stale; check the gate"}}},
				Outcome: area.Outcome{Actions: []string{"#90 reruns review"}, DocCommit: "2f70f08a1c4e9b3d",
					DocDiff: "diff --git a/docs/review.md b/docs/review.md\n@@ -1 +1 @@\n-Old line.\n+A stale fixture blocks review.\n"}}), previewBroken(now, 15, area.Steward)...),
		},
	}
}

func previewClock(at int64) string { return time.Unix(at, 0).Format("01-02 15:04") }

// previewMRText is the fixture MR description of MR n.
func previewMRText(n string) string {
	return "Adds a retry budget to the poster job (!" + n + ").\n\nCloses ART-" + n + "."
}

// previewReviewDocs is the MR description versions of the fixture reviews, review 7's changed once.
func previewReviewDocs(now int64) map[int64]map[string][]tracker.DocVersion {
	v := func(n int, at int64, text string) tracker.DocVersion {
		return tracker.DocVersion{Version: n, At: at, Actor: tracker.RolePatrol, Body: rawJSON(text)}
	}

	out := map[int64]map[string][]tracker.DocVersion{
		7: {tracker.DocDescription: {
			v(1, now-7*3600, "Batches the lesson writes.\n\nCloses ART-41."),
			v(2, now-2*3600, "Batches the lesson writes in groups of 100 and flushes on shutdown.\n\nCloses ART-41."),
		}},
	}

	for id, n := range map[int64]string{8: "95", 11: "24", 12: "88", 13: "92", 14: "77", 15: "31", 16: "43"} {
		out[id] = map[string][]tracker.DocVersion{tracker.DocDescription: {v(1, now-id*3600, previewMRText(n))}}
	}

	return out
}

// previewReviewCards is the inspector's board: a review in each column; 7, 8 and 11 to 16 have fixture pages; 13 carries `rule #1`, the rest no rule;
// 7 asks with none picked, 16 with two picked; 13 and 15 have a disabled action, as a step runs and the chat is open.
func previewReviewCards(now int64) []tracker.ItemView {
	const mr = "https://gitlab.example/acme/pictures/-/merge_requests/"

	card := func(id int64, n, title, repo, author, level string, state tracker.State, col, step string) tracker.ItemView {
		c := tracker.ItemView{ID: id, Kind: tracker.KindReview, Title: title, Repo: repo, MR: mr + n, State: state,
			Created: now - id*3600, Updated: now - 600, Shape: tracker.Shape{Level: level},
			Extra: tracker.Extra{Author: author}, Column: col, Attempt: 1}

		var steps []tracker.Step
		if step != "" {
			steps = []tracker.Step{{Step: step, Ended: now}}
		}

		if state == tracker.StateWorking {
			steps = []tracker.Step{{ID: id * 100, Item: id, Attempt: 1, Step: step, Round: 1, Role: tracker.RoleReviewer,
				Model: "opus", Started: now - 240}}
			c.Steps = steps
		} else if step != "" {
			c.Steps = []tracker.Step{{ID: id * 100, Item: id, Attempt: 1, Step: tracker.StepReview, Round: 1,
				Role: tracker.RoleReviewer, Model: "opus", Started: now - 900, Ended: now - 600, Result: tracker.ResDone}}

			if step != tracker.StepReview {
				c.Steps = append(c.Steps, tracker.Step{ID: id*100 + 1, Item: id, Attempt: 1, Step: step, Round: 1,
					Role: tracker.RolePatrol, Started: now - 600, Ended: now - 300, Result: tracker.ResDone})
			}
		}

		c.Route = tracker.RouteOf(c.Kind, &c.Shape, c.State, steps, nil)
		c.Docs = map[string]json.RawMessage{tracker.DocDescription: rawJSON(previewMRText(n))}

		return c
	}

	auto := card(11, "24", "Bump the client", "posters", "anna", tracker.LevelApprove, tracker.StateDone, tracker.ColVerdict,
		tracker.StepPost)
	auto.Extra.Auto, auto.Extra.Unseen = true, true
	auto.Extra.Replies = []string{"anna on d24: The new client drops the `v1` header, is that fine for the importer?"}
	auto.Extra.ReplyAt = time.Unix(now-120, 0).UTC().Format(time.RFC3339)
	commented := card(12, "88", "Rename the lesson table", "lesson", "anna", tracker.LevelComment, tracker.StateWaiting,
		tracker.ColCommented, tracker.StepPost)
	commented.Extra.Commented, commented.Extra.Unseen = true, true
	author := card(14, "77", "Drop the v1 webhook", "core", "mallory", tracker.LevelReview, tracker.StateWaiting,
		tracker.ColAuthor, tracker.StepPost)
	author.Waiting = tracker.Waiting{Reason: tracker.WaitAuthor}
	author.Extra.Replies = []string{"mallory on d77: The last `v1` client moved in May.",
		"mallory on d78: The handler stays until the importer is off it, the date is in the description."}
	author.Extra.RepliesRead = 1
	author.Extra.ReplyAt = time.Unix(now-240, 0).UTC().Format(time.RFC3339)
	author.Steps = append(author.Steps, tracker.Step{ID: 1402, Item: 14, Attempt: 1, Step: tracker.StepAnswer, Round: 1,
		Role: tracker.RoleReviewer, Model: "opus", Started: now - 60})
	author.Comments = []tracker.Comment{{ID: 1, Item: 14, At: now - 90, Author: tracker.AuthorUser,
		Body: "Why is dropping the v1 webhook safe for the clients still on it?"}}
	commented.Comments = []tracker.Comment{
		{ID: 2, Item: 12, At: now - 400, Author: tracker.AuthorUser, Body: "Does the rename touch the lesson view?"},
		{ID: 3, Item: 12, At: now - 340, Author: tracker.RoleReviewer, ReplyTo: 2,
			Body: "No: the view reads the table through `lesson_entries`, which keeps its name."}}
	pick := card(7, "41", "Batch the lesson writes", "core", "alice", tracker.LevelReview, tracker.StateAsking,
		tracker.ColPick, tracker.StepReview)
	pick.Findings = map[string]int{"blocker": 1, "should": 2, "nit": 2}
	pickOptions := []tracker.Option{
		{Key: "Post", Label: "post the picked findings", Action: tracker.ActPost},
		{Key: "Again", Label: "review again with your words", Action: tracker.ActReply},
		{Key: "Done", Label: "post nothing", Action: tracker.ActDrop}}
	pick.Asks = []tracker.Ask{{ID: 70, Item: 7, Step: 700, At: now - 300, Question: "Needs work: the retry loop can drop a poster.\n\nThe change batches lesson writes, and one blocker and two shoulds stand. " +
		"The batch commits before the retry budget is checked.\nA failed batch leaves its entries half written.", Options: pickOptions}}
	pick.Decided = &tracker.Decided{Step: tracker.StepPost, Reason: "asks the user: pick", At: now - 300}
	ready := card(16, "43", "Page the picture list", "pictures", "bob", tracker.LevelReview, tracker.StateAsking,
		tracker.ColPick, tracker.StepReview)
	ready.Findings = map[string]int{"should": 1, "nit": 2}
	ready.Asks = []tracker.Ask{{ID: 160, Item: 16, Step: 1600, At: now - 240, Options: pickOptions,
		Question: "Needs work: the last page repeats a picture.\n\nOne should and two nits stand; the two worth posting are picked."}}
	ready.Decided = &tracker.Decided{Step: tracker.StepPost, Reason: "asks the user: pick", At: now - 240}

	draft := card(8, "95", "Cache the sizes", "core", "olivia", "", tracker.StateNew, tracker.ColNew, "")
	draft.Extra.Draft, draft.Extra.Pipeline = true, "running"
	working := card(13, "92", "Add a retry budget", "pictures", "alice", tracker.LevelReview, tracker.StateWorking,
		tracker.ColReviewing, tracker.StepReview)
	working.Extra.Pipeline, working.Rule = "running", 1
	pick.Extra.Pipeline, author.Extra.Pipeline, auto.Extra.Pipeline = "failed", "success", "success"
	chat := card(15, "31", "Round the sizes once", "pictures", "olivia", tracker.LevelReview, tracker.StateWorking,
		tracker.ColReviewing, tracker.StepReview)
	chat.Steps[0].Ended, chat.Steps[0].Result = now-420, tracker.ResFindings
	chat.Decided = &tracker.Decided{Step: tracker.StepDraft, Reason: "the review's chat is open", At: now - 360}

	cards := []tracker.ItemView{draft, working, pick, commented, author, auto, chat, ready}
	for k := range cards {
		cards[k].Banter = tracker.BanterRows(&cards[k])
		tracker.Summarize(&cards[k])
	}

	return cards
}
