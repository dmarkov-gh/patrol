package web

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/profile"
	"patrol/internal/tracker"
	"patrol/internal/vitals"
)

var errNoBoard = errors.New("patrol is not running")

// The sources and transports of a delivery row.
const (
	sourceStep         = "step"
	sourceRun          = "run"
	sourceDelivery     = "delivery"
	transportQueued    = "queued"
	transportDelivered = "delivered"
	conversationOpen   = "open"
)

// Dump is what the page reads when it opens: the board, the full record of each leader card by id, every task
// the board names, every review card's detail, the bus pages' rows and the runtime Reading.
type Dump struct {
	Taken         int64                        `json:"taken"`
	Board         Dashboard                    `json:"board"`
	Issues        map[int64]tracker.ItemView   `json:"issues"`
	Tasks         map[string]*TaskDetail       `json:"tasks"`
	Reviews       map[string]*ReviewDetail     `json:"reviews"`
	ReviewDiffs   map[string]*Diff             `json:"review_diffs,omitempty"` // by review; none for one that cannot be read
	Deliveries    []DeliveryRow                `json:"deliveries"`
	Subscriptions []SubscriptionRow            `json:"subscriptions"`
	Records       map[string]*RecordView       `json:"records,omitempty"`      // by table/id
	RecordPages   map[string]*RecordPage       `json:"record_pages,omitempty"` // by table/id/in/src/col
	Calls         *CallPage                    `json:"calls,omitempty"`        // the newest window
	Plans         []Plan                       `json:"plans,omitempty"`
	JobRuns       map[string]*jobrun.Page      `json:"job_runs,omitempty"`   // by job
	CheckRuns     map[string]*CheckRunPage     `json:"check_runs,omitempty"` // by check
	Banter        map[string]*BanterPage       `json:"banter,omitempty"`     // by area/agent/before: the first two pages
	Feeds         map[int64]*BanterFeed        `json:"feeds,omitempty"`      // by item
	Tables        []TableInfo                  `json:"tables,omitempty"`
	TablePages    map[string]*TablePage        `json:"table_pages,omitempty"` // the first page by table
	Runtime       *vitals.Reading              `json:"runtime,omitempty"`
	Profiles      []profile.Entry              `json:"profiles,omitempty"`
	Captures      map[string]*profile.Opened   `json:"captures,omitempty"`
	Journal       []journal.Event              `json:"journal,omitempty"` // the newest journalMax events, oldest first, with deliveries
	Memory        map[string]map[string]string `json:"memory,omitempty"`  // by agent, then path

	// Docs are the versions of each issue's groom and result.
	Docs map[int64]map[string][]tracker.DocVersion `json:"docs"`
	// Sections are the values of the board sections that build their own, by key.
	Sections map[string]jsontext.Value `json:"sections,omitempty"`
}

// sectionDesk is a desk that replaces board sections with what it holds.
type sectionDesk interface {
	sections(secs []features.BoardSection) []features.BoardSection
}

// DeskSections is secs as desk serves them.
func DeskSections(desk Desk, secs []features.BoardSection) []features.BoardSection {
	if d, ok := desk.(sectionDesk); ok {
		return d.sections(secs)
	}

	return secs
}

// Dump reads the board as /patrol/api/board serves it, its token blanked, and the details the page loads from it;
// a detail that fails to load is left out.
func (s *Server) Dump(ctx context.Context) (_ *Dump, err error) {
	var secs []Section

	start := time.Now()

	defer func() { s.sayDump(time.Since(start), secs, err) }()

	board, ok := s.view(ctx, nil, []string{features.AllRoutes})

	Lap(&secs, "board", start)

	if !ok {
		return nil, errNoBoard
	}

	board.Token = ""

	d := &Dump{Taken: time.Now().Unix(), Board: board, Issues: map[int64]tracker.ItemView{},
		Tasks: map[string]*TaskDetail{}, Reviews: map[string]*ReviewDetail{}, Deliveries: []DeliveryRow{}, Subscriptions: []SubscriptionRow{},
		Docs: map[int64]map[string][]tracker.DocVersion{}}

	lap := time.Now()
	err = s.dumpCards(ctx, d, &board)

	Lap(&secs, "cards", lap)

	if err != nil {
		return nil, err
	}

	lap = time.Now()
	err = s.dumpTasks(ctx, d, &board)

	Lap(&secs, "tasks", lap)

	if err != nil {
		return nil, err
	}

	lap = time.Now()

	s.dumpBanter(ctx, d, &board)
	Lap(&secs, "banter", lap)

	lap = time.Now()

	s.dumpMemory(d)
	Lap(&secs, "memory", lap)

	err = s.dumpBus(ctx, d, &secs)
	if err != nil {
		return nil, err
	}

	return d, nil
}

// sayDump says how long a dump and each part it reached took.
func (s *Server) sayDump(took time.Duration, secs []Section, err error) {
	line := "web: dump took " + took.Round(sectionRound).String()
	if err != nil {
		line += ", failed: " + err.Error()
	}

	parts := make([]string, 0, len(secs))
	for _, sec := range secs {
		parts = append(parts, sec.Name+" "+sec.Took.Round(sectionRound).String())
	}

	s.hub.mu.Lock()
	say := s.hub.say
	s.hub.mu.Unlock()

	say("%s: %s", line, strings.Join(parts, ", "))
}

func (s *Server) dumpCards(ctx context.Context, d *Dump, b *Dashboard) error {
	for i := range b.Leaders {
		for k := range b.Leaders[i].Cards {
			if err := s.dumpCard(ctx, d, &b.Leaders[i].Cards[k]); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Server) dumpTasks(ctx context.Context, d *Dump, b *Dashboard) error {
	if s.desk == nil {
		return nil
	}

	for _, key := range taskKeys(b) {
		if t, err := s.desk.Task(ctx, key); err == nil {
			d.Tasks[key] = t
		} else if ctx.Err() != nil {
			return fmt.Errorf("dump: %w", ctx.Err())
		}
	}

	return nil
}

// dumpMemory adds every registry agent's memory files; one that fails to read is left out.
func (s *Server) dumpMemory(d *Dump) {
	src := s.memorySource()
	if src == nil {
		return
	}

	all := agents.All()

	for i := range all {
		name := all[i].Name

		for _, path := range src.MemoryList(name) {
			text, err := src.MemoryText(name, path)
			if err != nil {
				continue
			}

			if d.Memory == nil {
				d.Memory = map[string]map[string]string{}
			}

			if d.Memory[name] == nil {
				d.Memory[name] = map[string]string{}
			}

			d.Memory[name][path] = string(text)
		}
	}
}

func banterKey(agent, before string) string { return "area/" + agent + "/" + before }

// dumpBanter adds the banter feed of each card and part and the first two banter pages of each agent; one that fails
// to read is left out.
func (s *Server) dumpBanter(ctx context.Context, d *Dump, b *Dashboard) {
	if s.desk == nil {
		return
	}

	var ids []int64

	for i := range b.Leaders {
		for k := range b.Leaders[i].Cards {
			ids = append(ids, b.Leaders[i].Cards[k].ID)
		}
	}

	for i := range b.Tasks {
		for k := range b.Tasks[i].Parts {
			ids = append(ids, b.Tasks[i].Parts[k].ID)
		}
	}

	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}

		feed, err := s.desk.IssueFeed(ctx, id)
		if err != nil {
			continue
		}

		if d.Feeds == nil {
			d.Feeds = map[int64]*BanterFeed{}
		}

		d.Feeds[id] = feed
	}

	for i := range b.Areas {
		s.dumpAreaBanter(ctx, d, b.Areas[i].Area.Agent)
	}
}

func (s *Server) dumpAreaBanter(ctx context.Context, d *Dump, agent string) {
	before := ""

	for range 2 {
		if ctx.Err() != nil {
			return
		}

		page, err := s.desk.AreaBanter(ctx, agent, before)
		if err != nil {
			return
		}

		if d.Banter == nil {
			d.Banter = map[string]*BanterPage{}
		}

		d.Banter[banterKey(agent, before)] = page

		if before = page.Before; before == "" {
			return
		}
	}
}

// dumpBus adds deliveries (steps and runs included), subscriptions, journal, runtime, captures and sections; a failing one is left out.
func (s *Server) dumpBus(ctx context.Context, d *Dump, secs *[]Section) error {
	for _, part := range []struct {
		name string
		add  func(context.Context, *Dump)
	}{
		{"runtime", s.dumpRuntime},
		{"captures", func(_ context.Context, d *Dump) { s.dumpCaptures(d) }},
		{"deliveries", s.dumpDeliveries},
		{"journal", s.dumpJournal},
		{"records", s.dumpRecords},
		{"job_runs", s.dumpJobRuns},
		{"check_runs", s.dumpCheckRuns},
		{"event_records", s.dumpEventRecords},
		// dumpJobRuns stops at a count of records, so these come after it.
		{"calls", s.dumpCalls},
		{"agent_plans", s.dumpPlans},
		{"tables", s.dumpTables},
		{"subscriptions", s.dumpSubscriptions},
		{"sections", s.dumpSections},
	} {
		lap := time.Now()

		part.add(ctx, d)
		Lap(secs, part.name, lap)
	}

	if ctx.Err() != nil {
		return fmt.Errorf("dump: %w", ctx.Err())
	}

	return nil
}

func (s *Server) dumpRuntime(ctx context.Context, d *Dump) {
	if s.runtime != nil {
		r := s.runtime(ctx)
		d.Runtime = &r
	}
}

func (s *Server) dumpDeliveries(ctx context.Context, d *Dump) {
	if s.deliveries == nil {
		return
	}

	if rows, err := s.deliveries.Deliveries(ctx, DeliveryFilter{Settled: true, Runs: true}); err == nil && rows != nil {
		d.Deliveries = rows
	}
}

func (s *Server) dumpSubscriptions(ctx context.Context, d *Dump) {
	if s.subscriptions == nil {
		return
	}

	if rows, err := s.subscriptions.Subscriptions(ctx); err == nil && rows != nil {
		d.Subscriptions = rows
	}
}

// dumpSections adds the value of each board section that builds its own; one that fails is left out.
func (s *Server) dumpSections(ctx context.Context, d *Dump) {
	secs := s.boardSections()

	for i := range secs {
		if ctx.Err() != nil {
			return
		}

		if secs[i].Build == nil {
			continue
		}

		v, err := secs[i].Build(ctx)
		if err != nil {
			continue
		}

		b, err := encode(v)
		if err != nil {
			continue
		}

		if d.Sections == nil {
			d.Sections = map[string]jsontext.Value{}
		}

		d.Sections[secs[i].Key] = b
	}
}

// dumpRecords adds the records of the newest deliveries the dump carries; one that fails to read is left out.
func (s *Server) dumpRecords(ctx context.Context, d *Dump) {
	if s.records == nil {
		return
	}

	rows := slices.Clone(d.Deliveries)
	slices.SortStableFunc(rows, func(a, b DeliveryRow) int { return cmp.Compare(b.At, a.At) })

	for i := range rows {
		if len(d.Records) == s.limits.DumpRecords || ctx.Err() != nil {
			return
		}

		if rows[i].Source != sourceDelivery {
			continue
		}

		id := strconv.FormatInt(rows[i].ID, 10)
		if rec, err := s.records.Record(ctx, "delivery", id); err == nil {
			if d.Records == nil {
				d.Records = map[string]*RecordView{}
			}

			d.Records[recordKey("delivery", id)] = rec
			s.dumpRecordPages(ctx, d, rec)
		}
	}
}

// dumpJournal adds the newest journalMax events with their deliveries; a failing read leaves them out.
func (s *Server) dumpJournal(ctx context.Context, d *Dump) {
	j := s.reads()
	if j == nil {
		return
	}

	if events, err := j.List(ctx, &journal.Query{Newest: true, Deliveries: true, Limit: journalMax}); err == nil {
		d.Journal = events
	}
}

// dumpEventRecords adds the records of the newest s.limits.Window dumped events; one that fails to read is left out.
func (s *Server) dumpEventRecords(ctx context.Context, d *Dump) {
	if s.records == nil {
		return
	}

	for i := max(0, len(d.Journal)-s.limits.Window); i < len(d.Journal); i++ {
		if ctx.Err() != nil {
			return
		}

		id := strconv.FormatInt(d.Journal[i].Seq, 10)

		rec, err := s.records.Record(ctx, "event", id)
		if err != nil {
			continue
		}

		if d.Records == nil {
			d.Records = map[string]*RecordView{}
		}

		d.Records[recordKey("event", id)] = rec
	}
}

// dumpCalls adds the newest window of calls with the record of each; what fails to read is left out.
func (s *Server) dumpCalls(ctx context.Context, d *Dump) {
	if s.calls == nil {
		return
	}

	page, err := s.calls.Calls(ctx, &CallFilter{}, "", s.limits.Window)
	if err != nil {
		return
	}

	d.Calls = page

	if s.records == nil {
		return
	}

	for i := range page.Entries {
		id := strconv.FormatInt(page.Entries[i].ID, 10)

		rec, err := s.records.Record(ctx, "call", id)
		if err != nil {
			continue
		}

		if d.Records == nil {
			d.Records = map[string]*RecordView{}
		}

		d.Records[recordKey("call", id)] = rec
	}
}

// dumpRecordPages adds the page after the last ref of each truncated group of rec; one that fails to read is left out.
func (s *Server) dumpRecordPages(ctx context.Context, d *Dump, rec *RecordView) {
	for _, g := range rec.In {
		if g.Total <= len(g.Refs) || len(g.Refs) == 0 {
			continue
		}

		page, err := s.records.RecordIn(ctx, rec.Table, rec.ID, g.Table, g.Column, g.Refs[len(g.Refs)-1].ID)
		if err != nil {
			continue
		}

		if d.RecordPages == nil {
			d.RecordPages = map[string]*RecordPage{}
		}

		d.RecordPages[recordPageKey(rec.Table, rec.ID, g.Table, g.Column)] = page
	}
}

// dumpJobRuns adds each listed job's first page and its runs' job_run records; one that fails to read is left out.
func (s *Server) dumpJobRuns(ctx context.Context, d *Dump) {
	if s.jobRuns == nil {
		return
	}

	for _, name := range listedJobs(&d.Board) {
		if ctx.Err() != nil {
			return
		}

		page, err := s.jobRuns.JobRuns(ctx, name, 0)
		if err != nil {
			continue
		}

		if d.JobRuns == nil {
			d.JobRuns = map[string]*jobrun.Page{}
		}

		d.JobRuns[name] = page

		s.dumpJobRunRecords(ctx, d, page)
	}
}

// dumpCheckRuns adds the first attempts page of each board check; one that fails to read is left out.
func (s *Server) dumpCheckRuns(ctx context.Context, d *Dump) {
	if s.checkRuns == nil {
		return
	}

	for i := range d.Board.Checks {
		if ctx.Err() != nil {
			return
		}

		name := d.Board.Checks[i].Name

		page, err := s.checkRuns.CheckRuns(ctx, name, 0)
		if err != nil {
			continue
		}

		if d.CheckRuns == nil {
			d.CheckRuns = map[string]*CheckRunPage{}
		}

		d.CheckRuns[name] = page
	}
}

// listedJobs are the names of the jobs the board lists, its area cards' too, sorted.
func listedJobs(b *Dashboard) []string {
	set := map[string]bool{}

	for i := range b.Jobs {
		set[b.Jobs[i].Name] = true
	}

	for i := range b.OtherJobs {
		set[b.OtherJobs[i].Name] = true
	}

	for i := range b.Areas {
		for k := range b.Areas[i].Jobs {
			set[b.Areas[i].Jobs[k].Job] = true
		}
	}

	return slices.Sorted(maps.Keys(set))
}

// dumpJobRunRecords adds the job_run record of each run of page while the dump holds fewer than both caps' worth.
func (s *Server) dumpJobRunRecords(ctx context.Context, d *Dump, page *jobrun.Page) {
	if s.records == nil {
		return
	}

	for i := range page.Runs {
		if len(d.Records) >= s.limits.DumpJobRuns+s.limits.DumpRecords {
			return
		}

		id := strconv.FormatInt(page.Runs[i].ID, 10)

		rec, err := s.records.Record(ctx, "job_run", id)
		if err != nil {
			continue
		}

		if d.Records == nil {
			d.Records = map[string]*RecordView{}
		}

		d.Records[recordKey("job_run", id)] = rec
	}
}

// dumpTables adds the table list and each table's first page; a table that fails to read is left out.
func (s *Server) dumpTables(ctx context.Context, d *Dump) {
	if s.tables == nil {
		return
	}

	list, err := s.tables.Tables(ctx)
	if err != nil {
		return
	}

	for _, t := range list {
		if ctx.Err() != nil {
			return
		}

		page, err := s.tables.TableRows(ctx, t.Table, "")
		if err != nil {
			continue
		}

		if d.TablePages == nil {
			d.TablePages = map[string]*TablePage{}
		}

		d.Tables = append(d.Tables, t)
		d.TablePages[t.Table] = page
	}
}

func recordKey(table, id string) string { return table + "/" + id }

func recordPageKey(table, id, src, col string) string {
	return recordKey(table, id) + "/in/" + src + "/" + col
}

// dumpCaptures adds the capture list and the newest listed captures; one that fails to open is left out.
func (s *Server) dumpCaptures(d *Dump) {
	if s.profiles == nil {
		return
	}

	list, err := s.profiles.Entries()
	if err != nil || len(list) == 0 {
		return
	}

	list = list[:min(len(list), s.limits.DumpCaptures)]
	d.Captures = make(map[string]*profile.Opened, len(list))

	for _, e := range list {
		if o, err := s.profiles.Open(e.Name); err == nil {
			d.Profiles = append(d.Profiles, e)
			d.Captures[e.Name] = o
		}
	}
}

// dumpDocs adds the versions of an issue's groom and result; a kind that fails to load is left out.
func (s *Server) dumpDocs(ctx context.Context, d *Dump, id int64) {
	for _, kind := range []string{tracker.DocGroom, tracker.DocResult} {
		vs, err := s.desk.ItemDocs(ctx, id, kind)
		if err != nil || len(vs) == 0 {
			continue
		}

		if d.Docs[id] == nil {
			d.Docs[id] = map[string][]tracker.DocVersion{}
		}

		d.Docs[id][kind] = vs
	}
}

// dumpReviewDiff adds the diff of review id; one that cannot be read is left out.
func (s *Server) dumpReviewDiff(ctx context.Context, d *Dump, id int64) {
	if s.desk == nil {
		return
	}

	diff, err := s.desk.ReviewDiff(ctx, id)
	if err != nil || diff == nil {
		return
	}

	if d.ReviewDiffs == nil {
		d.ReviewDiffs = map[string]*Diff{}
	}

	d.ReviewDiffs[strconv.FormatInt(id, 10)] = diff
}

// dumpCard adds the detail the page loads for a card: an issue's view (lean ones) and doc versions, a review's detail.
func (s *Server) dumpCard(ctx context.Context, d *Dump, c *tracker.ItemSummary) error {
	if s.desk != nil {
		if v, err := s.desk.IssueView(ctx, c.ID); err == nil {
			d.Issues[c.ID] = v
		}
	}

	switch {
	case c.Kind == tracker.KindIssue && s.desk != nil:
		s.dumpDocs(ctx, d, c.ID)
	case c.Kind == tracker.KindReview && s.reviews != nil:
		id := strconv.FormatInt(c.ID, 10)

		if r, err := s.reviews.Review(ctx, id); err == nil && r != nil {
			d.Reviews[id] = r
		}

		s.dumpReviewDiff(ctx, d, c.ID)
	}

	if ctx.Err() != nil {
		return fmt.Errorf("dump: %w", ctx.Err())
	}

	return nil
}

// taskKeys are the tasks the board names, in its tasks and its groups.
func taskKeys(b *Dashboard) []string {
	seen := map[string]bool{}

	var keys []string

	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}

	for i := range b.Tasks {
		add(b.Tasks[i].Key)
	}

	for i := range b.Groups {
		for k := range b.Groups[i].Tasks {
			add(b.Groups[i].Tasks[k].Key)
		}
	}

	return keys
}

// WriteDump writes d to path through a temp file, so a reader never sees half of it. The file is multiline, so
// Read takes it in chunks.
func WriteDump(path string, d *Dump) error {
	b, err := json.Marshal(d, pageJSON, jsontext.Multiline(true))
	if err != nil {
		return fmt.Errorf("encode %T: %w", d, err)
	}

	if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("write dump: %w", err)
	}

	tmp := path + ".tmp"

	if err = os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("write dump: %w", err)
	}

	if err = os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)

		return fmt.Errorf("write dump: %w", err)
	}

	return nil
}

// ReadDump decodes the dump at path with this build's types; unknown fields are skipped, a value of another type fails it.
func ReadDump(path string) (*Dump, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read dump: %w", err)
	}

	d := &Dump{}
	if err = json.Unmarshal(b, d, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, fmt.Errorf("decode dump: %w", err)
	}

	return d, nil
}

// filterDeliveries narrows rows as the live log does; the order is by ID without Runs, newest first with them.
func filterDeliveries(rows []DeliveryRow, f DeliveryFilter) []DeliveryRow {
	out := make([]DeliveryRow, 0, len(rows))

	for i := range rows {
		if deliveryKept(&rows[i], f) {
			out = append(out, rows[i])
		}
	}

	if f.Runs {
		slices.SortStableFunc(out, func(a, b DeliveryRow) int { return cmp.Compare(b.At, a.At) })
	} else {
		slices.SortStableFunc(out, func(a, b DeliveryRow) int { return cmp.Compare(a.ID, b.ID) })
	}

	return out
}

func deliveryMatches(r *DeliveryRow, f DeliveryFilter) bool {
	if f.Member != "" && r.Member != f.Member && r.Recipient != f.Member {
		return false
	}

	if f.Item > 0 && r.Item != f.Item {
		return false
	}

	return (f.Kind == "" || r.Kind == f.Kind) && (f.State == "" || r.State == f.State)
}

func deliveryKept(r *DeliveryRow, f DeliveryFilter) bool {
	if !deliveryMatches(r, f) {
		return false
	}

	if r.Source == sourceStep || r.Source == sourceRun {
		return f.Runs && (f.Settled || r.State == string(ActStateRunning))
	}

	return f.Settled || openDelivery(r)
}

// openDelivery is a delivery queued or delivered whose conversation is not closed.
func openDelivery(r *DeliveryRow) bool {
	live := r.Transport == transportQueued || r.Transport == transportDelivered

	return live && (r.Conversation == "" || r.Conversation == conversationOpen)
}

// dumpJSON serves the dump as /patrol/api/dump.
func (s *Server) dumpJSON(w http.ResponseWriter, r *http.Request) {
	d, err := s.Dump(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)

		return
	}

	if d.Calls != nil && entryPointOf(r.Context()) != features.EntryLoopback {
		d.Calls = bareCalls(d.Calls)
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	s.writeJSON(w, d)
}
