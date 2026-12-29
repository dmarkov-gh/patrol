//go:build preview

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/features"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/profile"
	"patrol/internal/tracker"
	"patrol/internal/vitals"
)

// stubReviews serves an empty review for every id.
type stubReviews struct{}

func (stubReviews) Review(_ context.Context, id string) (*ReviewDetail, error) {
	return &ReviewDetail{ID: id, Findings: []ReviewFinding{}}, nil
}

func (stubReviews) Post(context.Context, string, []int, map[int]string) (string, error) {
	return "", nil
}

func (stubReviews) SetFinding(context.Context, string, int, *string, *string) error { return nil }

// dumpServer is a server on the fixture board whose settled issues are lean, as the live board's are.
func dumpServer(t *testing.T) *Server {
	t.Helper()

	view, desk := Preview(testRoles, testMan, testAreas)

	s, err := New(&Config{Manifest: testMan, Addr: "127.0.0.1:7309"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnDashboard(func(Want) Dashboard {
		b := view()
		b.Token = "secret"

		for i := range b.Leaders {
			cards := make([]tracker.ItemSummary, len(b.Leaders[i].Cards))
			copy(cards, b.Leaders[i].Cards)

			for k := range cards {
				cards[k].Lean = cards[k].Kind == tracker.KindIssue && cards[k].Closed != 0
			}

			b.Leaders[i].Cards = cards
		}

		return b
	}, nil)
	s.OnDesk(desk)
	s.SetReviews(stubReviews{})

	if bus, ok := desk.(busSource); ok {
		s.OnDeliveries(bus)
		s.OnSubscriptions(bus)
	}

	if r, ok := desk.(Records); ok {
		s.OnRecords(r)
	}

	if j, ok := desk.(JournalSource); ok {
		s.OnReadJournal(j.ReadJournal())
	}

	return s
}

// checkDumpRecordKeys fails unless the dump's records are deliveries 1, 4 and 5, the newest events' and the newest subscriptions'.
func checkDumpRecordKeys(t *testing.T, d *Dump) {
	t.Helper()

	window := DefaultLimits().Window
	want := 3 + window + min(window, len(d.Subscriptions))

	if len(d.Records) != want || d.Records["delivery/1"] == nil || d.Records["delivery/4"] == nil || d.Records["delivery/5"] == nil ||
		d.Records["event/4021"] == nil || d.Records["subscription/36"] == nil {
		t.Fatalf("dump records %v, want deliveries 1, 4, 5 and the newest %d events and subscriptions", slices.Collect(maps.Keys(d.Records)), window)
	}
}

func checkDumpLineParts(t *testing.T, line string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(line, " "+part+" ") {
			t.Errorf("line %q lacks part %s", line, part)
		}
	}
}

func TestDumpSaysParts(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	var lines []string

	s.OnSay(func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) })

	if _, err := s.Dump(t.Context()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := s.Dump(ctx); err == nil {
		t.Fatal("a dump on a cancelled context passed")
	}

	if len(lines) != 2 {
		t.Fatalf("lines %q, want one per dump", lines)
	}

	checkDumpLineParts(t, lines[0], "board", "cards", "tasks", "banter", "memory", "runtime", "captures", "deliveries",
		"journal", "records", "job_runs", "event_records", "agent_plans", "tables", "subscriptions", "sections")

	if !strings.HasPrefix(lines[0], "web: dump took ") || strings.Contains(lines[0], "failed:") {
		t.Errorf("successful dump line %q", lines[0])
	}

	if !strings.Contains(lines[1], "failed: dump: context canceled: board ") || !strings.Contains(lines[1], " cards ") ||
		strings.Contains(lines[1], " subscriptions ") {
		t.Errorf("cancelled dump line %q", lines[1])
	}
}

func TestDumpRecords(t *testing.T) {
	t.Parallel()

	d, err := dumpServer(t).Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	checkDumpRecordKeys(t, d)

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"board", "issues", "tasks", "reviews"} {
		if !bytes.Contains(raw, []byte("\n\t\""+key+"\": ")) {
			t.Errorf("dump has no line starting the %q key", key)
		}
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	_, desk := DumpPreview(got)

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	r, ok := desk.(Records)
	if !ok {
		t.Fatal("the dump desk serves no records")
	}

	s.OnRecords(r)

	var rec RecordView

	getJSON(t, s, defaultAddr, "/patrol/api/record/delivery/1", &rec)

	if !reflect.DeepEqual(&rec, d.Records["delivery/1"]) {
		t.Errorf("served %+v, want the dump's %+v", rec, d.Records["delivery/1"])
	}

	var sub RecordView

	getJSON(t, s, defaultAddr, "/patrol/api/record/subscription/36", &sub)

	if !reflect.DeepEqual(&sub, d.Records["subscription/36"]) {
		t.Errorf("served %+v, want the dump's %+v", sub, d.Records["subscription/36"])
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/record/delivery/2", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("a record the dump lacks: %d, want 404", w.Code)
	}
}

func TestDumpJournalRoundTrip(t *testing.T) {
	t.Parallel()

	d, err := dumpServer(t).Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if fixture := previewEvents(d.Taken); len(d.Journal) != len(fixture) {
		t.Fatalf("dump journal %d events, want the server's %d", len(d.Journal), len(fixture))
	}

	checkDumpEventRecordKeys(t, d)

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	_, desk := DumpPreview(got)
	s := journalRoutes(t, desk)
	all := getJournal(t, s, "limit="+strconv.Itoa(journalMax))

	if !slices.Equal(seqsOf(all), seqsOf(d.Journal)) {
		t.Fatalf("served events %v, want the dump's %v", seqsOf(all), seqsOf(d.Journal))
	}

	newest := getJournal(t, s, "")
	if !slices.Equal(seqsOf(newest), seqsOf(d.Journal[len(d.Journal)-DefaultLimits().Window:])) {
		t.Errorf("newest page %v, want the dump's last %d", seqsOf(newest), DefaultLimits().Window)
	}

	checkDumpJournalFilters(t, s, d, all)
	checkDumpEventRecords(t, s, d)
}

// checkDumpEventRecordKeys fails unless the newest DefaultLimits().Window events of d have a stored record and no other does.
func checkDumpEventRecordKeys(t *testing.T, d *Dump) {
	t.Helper()

	for i := range d.Journal {
		_, stored := d.Records[recordKey("event", strconv.FormatInt(d.Journal[i].Seq, 10))]
		if want := i >= len(d.Journal)-DefaultLimits().Window; stored != want {
			t.Fatalf("event %d (%d of %d) has a stored record: %v, want %v", d.Journal[i].Seq, i, len(d.Journal), stored, want)
		}
	}
}

// checkDumpJournalFilters fails unless the dump's journal answers the page's filters, deliveries included.
func checkDumpJournalFilters(t *testing.T, s *Server, d *Dump, all []journal.Event) {
	t.Helper()

	failed := getJournal(t, s, "kind=job.failed&limit="+strconv.Itoa(journalMax))
	if len(failed) == 0 {
		t.Fatal("no job.failed events in the dump")
	}

	for i := range failed {
		if failed[i].Kind != "job.failed" || len(failed[i].Deliveries) != 2 {
			t.Errorf("event %d: %s with %d deliveries, want job.failed with 2", failed[i].Seq, failed[i].Kind, len(failed[i].Deliveries))
		}
	}

	checkDumpOf(t, s, d, all)

	quiet := getJournal(t, s, "task=DEMO-102&chatter=0&limit="+strconv.Itoa(journalMax))
	if len(quiet) == 0 || len(quiet) >= len(all) {
		t.Errorf("task and chatter %d events of %d", len(quiet), len(all))
	}

	for i := range quiet {
		if quiet[i].Task != "DEMO-102" || slices.Contains(journal.Chatter(), quiet[i].Kind) {
			t.Errorf("event %d (%s of %q) passed task and chatter", quiet[i].Seq, quiet[i].Kind, quiet[i].Task)
		}
	}
}

// checkDumpOf fails unless `of` selects the events of the board's review cards.
func checkDumpOf(t *testing.T, s *Server, d *Dump, all []journal.Event) {
	t.Helper()

	reviewItems := map[int64]bool{}

	for i := range d.Board.Leaders {
		cards := d.Board.Leaders[i].Cards

		for k := range cards {
			reviewItems[cards[k].ID] = reviewItems[cards[k].ID] || cards[k].Kind == tracker.KindReview
		}
	}

	want := 0

	for i := range all {
		if reviewItems[all[i].Item] {
			want++
		}
	}

	of := getJournal(t, s, "of="+testMan.OfItem(tracker.KindReview)+"&limit="+strconv.Itoa(journalMax))
	if want == 0 || len(of) != want {
		t.Errorf("`of` %d events, want the %d of the board's review cards", len(of), want)
	}
}

// checkDumpEventRecords fails unless the route serves a dumped event record as stored and the others from the journal.
func checkDumpEventRecords(t *testing.T, s *Server, d *Dump) {
	t.Helper()

	var rec RecordView

	getJSON(t, s, defaultAddr, "/patrol/api/record/event/4021", &rec)

	if !reflect.DeepEqual(&rec, d.Records["event/4021"]) {
		t.Errorf("served %+v, want the dump's %+v", rec, d.Records["event/4021"])
	}

	first := strconv.FormatInt(d.Journal[0].Seq, 10)

	getJSON(t, s, defaultAddr, "/patrol/api/record/event/"+first, &rec)

	if rec.ID != first || rec.Table != "event" {
		t.Errorf("event %s without a stored record: %+v", first, rec)
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/record/event/1", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("an event the dump lacks: %d, want 404", w.Code)
	}
}

func seqsOf(events []journal.Event) []int64 {
	seqs := make([]int64, len(events))
	for i := range events {
		seqs[i] = events[i].Seq
	}

	return seqs
}

func TestDumpWithoutJournal(t *testing.T) {
	t.Parallel()

	d, err := dumpServer(t).Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	d.Journal = nil

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Journal) != 0 {
		t.Fatalf("a dump without a journal decoded %d events", len(got.Journal))
	}

	_, desk := DumpPreview(got)
	events := getJournal(t, journalRoutes(t, desk), "limit="+strconv.Itoa(journalMax))

	if want := previewEvents(got.Taken); !slices.Equal(seqsOf(events), seqsOf(want)) {
		t.Errorf("served %d events, want the %d fixture events", len(events), len(want))
	}
}

// serveJobRuns is a server whose job-runs and record routes the desk answers.
func serveJobRuns(t *testing.T, desk Desk) *Server {
	t.Helper()

	jobs, okJobs := desk.(JobRuns)
	records, okRecords := desk.(Records)

	if !okJobs || !okRecords {
		t.Fatal("the desk serves no job runs or no records")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnJobRuns(jobs)
	s.OnRecords(records)

	return s
}

// checkDumpedJobRuns fails unless d holds the first page of the backup and guard/govulncheck jobs and the job_run of each run in them.
func checkDumpedJobRuns(t *testing.T, d *Dump) {
	t.Helper()

	backup, vuln := d.JobRuns["backup"], d.JobRuns["security/govulncheck"]
	if backup == nil || len(backup.Runs) != JobRunsPage || backup.Total != 25 || vuln == nil || len(vuln.Runs) != 3 {
		t.Fatalf("dump job runs %+v, want the first page of each listed job", d.JobRuns)
	}

	if d.Records["job_run/1025"] == nil || d.Records["job_run/2003"] == nil || d.Records["job_run/1005"] != nil {
		t.Fatalf("dump records %v, want the job_run of each listed run and no other", slices.Collect(maps.Keys(d.Records)))
	}
}

func TestDumpCarriesJobRuns(t *testing.T) {
	t.Parallel()

	_, fixture := Preview(testRoles, testMan, testAreas)

	jobs, ok := fixture.(JobRuns)
	if !ok {
		t.Fatal("the preview desk serves no job runs")
	}

	src := dumpServer(t)
	src.OnJobRuns(jobs)

	d, err := src.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	checkDumpedJobRuns(t, d)

	backup := d.JobRuns["backup"]
	_, desk := DumpPreview(d)
	s := serveJobRuns(t, desk)

	var page jobrun.Page

	getJSON(t, s, defaultAddr, "/patrol/api/job-runs?job=backup", &page)

	var rec RecordView

	getJSON(t, s, defaultAddr, "/patrol/api/record/job_run/1025", &rec)

	if !reflect.DeepEqual(&page, backup) || !reflect.DeepEqual(&rec, d.Records["job_run/1025"]) {
		t.Errorf("served %+v and %+v, want the dump's %+v and %+v", page, rec, backup, d.Records["job_run/1025"])
	}
}

func TestDumpCalls(t *testing.T) {
	t.Parallel()

	_, fixture := Preview(testRoles, testMan, testAreas)

	calls, ok := fixture.(Calls)
	if !ok {
		t.Fatal("the preview desk serves no calls")
	}

	src := dumpServer(t)
	src.OnCalls(calls)

	d, err := src.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	if d, err = ReadDump(path); err != nil {
		t.Fatal(err)
	}

	_, desk := DumpPreview(d)

	served, ok := desk.(Calls)
	if !ok {
		t.Fatal("the dump desk serves no calls")
	}

	page, err := served.Calls(t.Context(), &CallFilter{}, "", DefaultLimits().Window)
	if err != nil || len(page.Entries) != DefaultLimits().Window || !reflect.DeepEqual(page.Entries, d.Calls.Entries) {
		t.Fatalf("served %+v, %v, want the dump's %+v", page, err, d.Calls)
	}

	for i := range page.Entries {
		if key := recordKey("call", strconv.FormatInt(page.Entries[i].ID, 10)); d.Records[key] == nil {
			t.Errorf("the dump lacks record %s", key)
		}
	}
}

func TestDumpCarriesCheckRuns(t *testing.T) {
	t.Parallel()

	_, fixture := Preview(testRoles, testMan, testAreas)

	runs, ok := fixture.(CheckRuns)
	if !ok {
		t.Fatal("the preview desk serves no check runs")
	}

	src := dumpServer(t)
	src.OnCheckRuns(runs)

	d, err := src.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	internet, docker := d.CheckRuns["internet"], d.CheckRuns["docker"]
	if internet == nil || len(internet.Runs) != CheckRunsPage || internet.Total != 100 || docker == nil || docker.Total != 0 ||
		len(d.CheckRuns) != len(d.Board.Checks) {
		t.Fatalf("dump check runs %+v, want the first page of each board check", d.CheckRuns)
	}

	_, desk := DumpPreview(d)
	s := serveCheckRuns(t, desk)

	var page CheckRunPage

	getJSON(t, s, defaultAddr, "/patrol/api/check-runs?check=internet", &page)

	if !reflect.DeepEqual(&page, internet) {
		t.Errorf("served %+v, want the dump's %+v", page, internet)
	}
}

// flakyTables lists delivery and call, and fails to read the rows of call.
type flakyTables struct{}

func (flakyTables) Tables(context.Context) ([]TableInfo, error) {
	return []TableInfo{{Table: "call", Owner: "store"}, {Table: "delivery", Owner: "bus"}}, nil
}

func (flakyTables) TableRows(_ context.Context, table, _ string) (*TablePage, error) {
	if table == "call" {
		return nil, errNoFixture
	}

	return &TablePage{Rows: []TableRow{{ID: "7", Refs: []RecordRef{}}}, Total: 7}, nil
}

func TestDumpCarriesTables(t *testing.T) {
	t.Parallel()

	src := dumpServer(t)

	bare, err := src.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(bare.Tables) != 0 || len(bare.TablePages) != 0 {
		t.Errorf("no source: dump holds tables %v", bare.Tables)
	}

	src.OnTables(flakyTables{})

	d, err := src.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(d.Tables) != 1 || d.Tables[0].Table != "delivery" || d.TablePages["delivery"] == nil || d.TablePages["call"] != nil {
		t.Fatalf("dump tables %+v pages %v, want delivery only", d.Tables, d.TablePages)
	}
}

// truncatedRecords serves delivery 1 with a reply_to group of 3 whose first page holds 2.
type truncatedRecords struct{}

func (truncatedRecords) Record(_ context.Context, table, id string) (*RecordView, error) {
	ref := func(id string) RecordRef { return RecordRef{Table: "delivery", Column: "reply_to", ID: id} }

	return &RecordView{Table: table, ID: id, Owner: "bus", Fields: []RecordField{},
		In: []RecordIn{{Table: "delivery", Column: "reply_to", Total: 3, Refs: []RecordRef{ref("9"), ref("8")}}}}, nil
}

func (truncatedRecords) RecordIn(_ context.Context, _, _, _, _, before string) (*RecordPage, error) {
	if before != "8" {
		return nil, ErrNoRecord
	}

	return &RecordPage{Refs: []RecordRef{{Table: "delivery", Column: "reply_to", ID: "7"}}, Total: 3}, nil
}

func TestPreviewRecordInFromDump(t *testing.T) {
	t.Parallel()

	src := dumpServer(t)
	src.OnRecords(truncatedRecords{})

	d, err := src.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	const key = "delivery/1/in/delivery/reply_to"
	if p := d.RecordPages[key]; p == nil || p.Total != 3 || len(p.Refs) != 1 || p.Refs[0].ID != "7" {
		t.Fatalf("dump pages %+v, want the page after ref 8", d.RecordPages)
	}

	_, desk := DumpPreview(d)

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	r, ok := desk.(Records)
	if !ok {
		t.Fatal("the dump desk serves no records")
	}

	s.OnRecords(r)

	var page RecordPage

	getJSON(t, s, defaultAddr, "/patrol/api/record/delivery/1/in/delivery/reply_to?before=8", &page)

	if !reflect.DeepEqual(&page, d.RecordPages[key]) {
		t.Errorf("served %+v, want the dump's %+v", page, d.RecordPages[key])
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/record/event/1/in/delivery/reply_to?before=8", defaultAddr, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("a page the dump lacks: %d, want 404", w.Code)
	}
}

func banterDump(t *testing.T) *Dump {
	t.Helper()

	d, err := dumpServer(t).Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return d
}

func TestDumpBanterPages(t *testing.T) {
	t.Parallel()

	d := banterDump(t)

	if p := d.Banter[banterKey(area.Steward, "")]; p == nil || p.Before == "" {
		t.Fatalf("dump banter keys %v, want a first page of the steward with more below", slices.Collect(maps.Keys(d.Banter)))
	}

	first := feedPage(t, d, 97, "")
	if first.Before == "" {
		t.Fatalf("issue 97's first page %+v, want more below", first)
	}

	if second := feedPage(t, d, 97, first.Before); second.Total != first.Total || len(second.Entries) == 0 {
		t.Fatalf("issue 97's second page %+v", second)
	}
}

// feedPage is the page below before of the feed d holds of item id.
func feedPage(t *testing.T, d *Dump, id int64, before string) *BanterPage {
	t.Helper()

	f := d.Feeds[id]
	if f == nil {
		t.Fatalf("dump feeds %v lack item %d", slices.Collect(maps.Keys(d.Feeds)), id)
	}

	p, err := f.Page(before)
	if err != nil {
		t.Fatal(err)
	}

	return p
}

func TestDumpItemBanterAndBusWindows(t *testing.T) {
	t.Parallel()

	d := banterDump(t)

	if p := feedPage(t, d, 12, ""); p.Total < 2 {
		t.Fatalf("review 12's page %+v, want its comments", p)
	}

	first := feedPage(t, d, previewTalkPart, "")
	if first.Before == "" {
		t.Fatalf("the part's first page %+v, want more below", first)
	}

	_, desk := DumpPreview(d)

	if got, err := desk.IssueBanter(t.Context(), previewTalkPart, first.Before); err != nil || got.Total != first.Total || len(got.Entries) == 0 {
		t.Errorf("the dump desk served %+v, %v for the part's second page", got, err)
	}

	bus, ok := desk.(busSource)
	if !ok {
		t.Fatal("the dump desk serves no bus pages")
	}

	s, err := New(&Config{Manifest: testMan}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnDeliveries(bus)
	s.OnSubscriptions(bus)
	busWindows(t, s)
}

func TestDumpDeskServesBanter(t *testing.T) {
	t.Parallel()

	d := banterDump(t)
	first := feedPage(t, d, 97, "")
	_, desk := DumpPreview(d)

	for _, tc := range []struct {
		name   string
		read   func(before string) (*BanterPage, error)
		before string
		want   *BanterPage
	}{
		{"first", func(b string) (*BanterPage, error) { return desk.IssueBanter(t.Context(), 97, b) }, "", first},
		{"second", func(b string) (*BanterPage, error) { return desk.IssueBanter(t.Context(), 97, b) }, first.Before,
			feedPage(t, d, 97, first.Before)},
		{"area", func(b string) (*BanterPage, error) { return desk.AreaBanter(t.Context(), area.Steward, b) }, "",
			d.Banter[banterKey(area.Steward, "")]},
	} {
		got, err := tc.read(tc.before)
		gotJSON, gotErr := json.Marshal(got)
		wantJSON, wantErr := json.Marshal(tc.want)

		if failed := errors.Join(err, gotErr, wantErr); failed != nil || !bytes.Equal(gotJSON, wantJSON) {
			t.Errorf("%s served %s, %v; want the dump's %s", tc.name, gotJSON, failed, wantJSON)
		}
	}

	past, err := desk.IssueBanter(t.Context(), 97, "1:comment:1")
	if err != nil || len(past.Entries) != 0 || past.Total != first.Total {
		t.Errorf("a page past the end %+v, %v; want none of the first page's total", past, err)
	}

	if _, err = desk.IssueBanter(t.Context(), 99999, ""); err == nil {
		t.Error("an issue the dump lacks has a banter")
	}
}

func TestDumpDeskServesFigures(t *testing.T) {
	t.Parallel()

	d := banterDump(t)
	_, desk := DumpPreview(d)

	i := slices.IndexFunc(d.Board.Areas, func(c AreaCard) bool { return c.Area.Agent == area.Steward })
	if i < 0 || d.Board.Areas[i].Health == nil {
		t.Fatal("the dump has no health of the steward")
	}

	for _, f := range d.Board.Areas[i].Health.Figures {
		got, err := desk.HealthFigure(t.Context(), area.Steward, f.Name)
		empty := f.Value == "" && f.Usual == ""

		if err != nil || got.Figure != f || (len(got.Weeks) == 0) != empty {
			t.Errorf("%s: served %+v, %v", f.Name, got, err)
		}
	}

	if _, err := desk.HealthFigure(t.Context(), area.Steward, "nothing"); err == nil {
		t.Error("a figure the dump lacks has a detail")
	}
}

// zeroBanter clears the banter counter of every item view d holds.
func zeroBanter(d *Dump) {
	zero := func(views []tracker.ItemView) {
		for i := range views {
			views[i].Banter = 0
		}
	}

	for i := range d.Board.Leaders {
		cards := d.Board.Leaders[i].Cards
		for k := range cards {
			cards[k].Banter = 0
		}
	}

	for i := range d.Board.Tasks {
		zero(d.Board.Tasks[i].Parts)
	}

	for _, task := range d.Tasks {
		zero(task.Parts)
	}

	for id := range d.Issues {
		v := d.Issues[id]
		v.Banter = 0
		d.Issues[id] = v
	}
}

func TestDumpBuildsBanterFromFeeds(t *testing.T) {
	t.Parallel()

	d := banterDump(t)
	ids := []int64{97, previewTalkPart, 12}
	want := map[int64][]byte{}
	rows, lines := 0, 0

	for _, id := range ids {
		p := feedPage(t, d, id, "")
		want[id], _ = encode(p)

		for i := range p.Entries {
			if p.Entries[i].Row != nil {
				rows++
			}

			if p.Entries[i].Line != nil {
				lines++
			}
		}
	}

	if rows == 0 || lines == 0 {
		t.Fatalf("%d rows and %d lines in the fixture pages, want both", rows, lines)
	}

	// The fixture task details hold no parts, the live ones do.
	i := slices.IndexFunc(d.Board.Tasks, func(c TaskCard) bool { return len(c.Parts) > 0 })
	d.Tasks["DEMO-101"].Parts = slices.Clone(d.Board.Tasks[i].Parts)

	zeroBanter(d)

	got := roundTrip(t, d)
	view, desk := DumpPreview(got)

	for _, id := range ids {
		p, err := desk.IssueBanter(t.Context(), id, "")
		if err != nil {
			t.Fatal(err)
		}

		if have, _ := encode(p); !bytes.Equal(have, want[id]) {
			t.Errorf("item %d served %s, want %s", id, have, want[id])
		}
	}

	b := view()
	checkDumpCounters(t, &b, got, desk)
}

// checkDumpCounters fails unless every item view served that has a feed counts its banter.
func checkDumpCounters(t *testing.T, b *Dashboard, d *Dump, desk Desk) {
	t.Helper()

	one := func(where string, s *tracker.ItemSummary) int {
		if d.Feeds[s.ID] == nil {
			return 0
		}

		if s.Banter == 0 {
			t.Errorf("%s: item %d counts no banter", where, s.ID)
		}

		return 1
	}

	count := func(where string, views []tracker.ItemView) (n int) {
		for i := range views {
			n += one(where, &views[i].ItemSummary)
		}

		return n
	}

	cards, parts, details, issues := 0, 0, 0, 0

	for i := range b.Leaders {
		for k := range b.Leaders[i].Cards {
			cards += one("card", &b.Leaders[i].Cards[k])
		}
	}

	for i := range b.Tasks {
		parts += count("board part", b.Tasks[i].Parts)
	}

	for key := range d.Tasks {
		task, err := desk.Task(t.Context(), key)
		if err != nil {
			t.Fatal(err)
		}

		details += count("task part", task.Parts)
	}

	for id := range d.Issues {
		v, err := desk.IssueView(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}

		issues += count("issue view", []tracker.ItemView{v})
	}

	if cards == 0 || parts == 0 || details == 0 || issues == 0 {
		t.Errorf("checked %d cards, %d board parts, %d task parts, %d issue views, want each", cards, parts, details, issues)
	}
}

func TestDumpWithoutFeedSaysStale(t *testing.T) {
	t.Parallel()

	d := banterDump(t)
	old := feedPage(t, d, 97, "")
	delete(d.Feeds, 97)
	d.Banter["issue/97/"] = old

	_, desk := DumpPreview(roundTrip(t, d))

	if p, err := desk.IssueBanter(t.Context(), 97, ""); !errors.Is(err, errStaleDump) || p != nil {
		t.Errorf("banter without a feed: %+v, %v; want the stale dump error", p, err)
	}

	if f, err := desk.IssueFeed(t.Context(), 97); !errors.Is(err, errStaleDump) || f != nil {
		t.Errorf("a feed the dump lacks: %+v, %v; want the stale dump error", f, err)
	}
}

func TestDumpDeskHoldsNoDiff(t *testing.T) {
	t.Parallel()

	_, desk := DumpPreview(roundTrip(t, banterDump(t)))

	if d, err := desk.Diff(t.Context(), "DEMO-101", "patrol", "main", ""); !errors.Is(err, errNoDumpDiff) || d != nil {
		t.Errorf("task diff: %+v, %v; want the no-diff error", d, err)
	}

	if d, err := desk.IssueDiff(t.Context(), 97); !errors.Is(err, errNoDumpDiff) || d != nil {
		t.Errorf("issue diff: %+v, %v; want the no-diff error", d, err)
	}
}

func TestDumpRoundTrip(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	checkDumpContents(t, d)

	path := filepath.Join(t.TempDir(), "run", "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	want, _ := encode(d)
	if have, _ := encode(got); !bytes.Equal(have, want) {
		t.Error("the dump read back differs from the one written")
	}

	checkDumpPreview(t, got)
}

// checkDumpContents says the dump has no token, a full view of every lean issue card and a detail of every review card.
func checkDumpContents(t *testing.T, d *Dump) {
	t.Helper()

	if d.Board.Token != "" {
		t.Errorf("the dump holds the page token %q", d.Board.Token)
	}

	cards, reviews := countCards(t, d)

	if len(d.Issues) != cards {
		t.Errorf("%d issue views for %d leader cards", len(d.Issues), cards)
	}

	if reviews == 0 || len(d.Reviews) != reviews {
		t.Errorf("%d review details for %d review cards", len(d.Reviews), reviews)
	}

	if _, ok := d.Tasks["DEMO-101"]; !ok {
		t.Errorf("tasks %v lack DEMO-101", len(d.Tasks))
	}

	if len(d.Deliveries) == 0 || len(d.Subscriptions) == 0 {
		t.Errorf("%d deliveries and %d subscriptions in the dump", len(d.Deliveries), len(d.Subscriptions))
	}
}

// countCards counts the board's leader cards, each of which needs a full view, and its review cards; it checks an
// open issue, a settled one and an open review among them.
func countCards(t *testing.T, d *Dump) (all, reviews int) {
	t.Helper()

	seen := map[string]bool{}

	for i := range d.Board.Leaders {
		cards := d.Board.Leaders[i].Cards

		for k := range cards {
			c := &cards[k]
			all++
			reviews += boolInt(c.Kind == tracker.KindReview)

			v, ok := d.Issues[c.ID]
			if !ok || v.Kind != c.Kind {
				t.Errorf("%s %d has no full view", c.Kind, c.ID)

				continue
			}

			if len(v.Steps) > 0 {
				seen[string(c.Kind)+" "+strconv.FormatBool(c.Lean)] = true
			}
		}
	}

	for _, want := range []string{"issue false", "issue true", "review false"} {
		if !seen[want] {
			t.Errorf("no full view with steps for a leader card %q", want)
		}
	}

	return all, reviews
}

// checkDumpDecks says the board DumpPreview serves holds the decks the dump holds, and the dump holds some.
func checkDumpDecks(t *testing.T, served, dumped map[string][]DeckLine) {
	t.Helper()

	if len(dumped) == 0 || !reflect.DeepEqual(served, dumped) {
		t.Errorf("decks %v, want the dump's %v", served, dumped)
	}
}

func checkDumpPreview(t *testing.T, d *Dump) {
	t.Helper()

	view, desk := DumpPreview(d)

	b := view()
	if b.Version != d.Board.Version || len(b.Leaders) != len(d.Board.Leaders) {
		t.Errorf("board %q with %d leaders, want the dump's", b.Version, len(b.Leaders))
	}

	checkDumpDecks(t, b.Decks, d.Board.Decks)

	kinds := dumpItemKinds(d)

	for id := range d.Issues {
		want := d.Issues[id]
		if v, err := desk.IssueView(t.Context(), id); err != nil || v.ID != id || len(v.Steps) != len(want.Steps) {
			t.Errorf("issue %d: %v with %d steps, %v; want %d steps", id, v.ID, len(v.Steps), err, len(want.Steps))
		}

		if kinds[id] != string(want.Kind) {
			t.Errorf("item %d kind %q, want %q", id, kinds[id], want.Kind)
		}
	}

	if _, err := desk.IssueView(t.Context(), -1); err == nil {
		t.Error("an issue the dump lacks was served")
	}

	if task, err := desk.Task(t.Context(), "DEMO-101"); err != nil || task == nil {
		t.Errorf("task: %v", err)
	}

	if _, err := desk.Task(t.Context(), "NOPE-1"); err == nil {
		t.Error("a task the dump lacks was served")
	}

	checkDumpReviews(t, d, desk)
}

func checkDumpReviews(t *testing.T, d *Dump, desk Desk) {
	t.Helper()

	fx, ok := desk.(reviewFixtures)
	if !ok {
		t.Fatal("the dump desk serves no review")
	}

	for id := range d.Reviews {
		if fx.Review(id) == nil {
			t.Errorf("review %s missing", id)
		}
	}

	if fx.Review("nope") != nil {
		t.Error("a review the dump lacks was served")
	}

	if diff, err := desk.ReviewDiff(t.Context(), previewCutReview); err != nil || diff.Patch == "" || !diff.Truncated {
		t.Errorf("the stored review diff: %+v, %v", diff, err)
	}

	if diff, err := desk.ReviewDiff(t.Context(), previewUnreadReview); !errors.Is(err, errNoDumpDiff) || diff != nil {
		t.Errorf("a review diff the dump lacks: %+v, %v; want the no-diff error", diff, err)
	}
}

func TestDumpKeepsDocHistory(t *testing.T) {
	t.Parallel()

	d, err := dumpServer(t).Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	if n := len(got.Docs[97][tracker.DocGroom]); n != 2 {
		t.Fatalf("issue 97 keeps %d groom versions, want 2", n)
	}

	if n := len(got.Docs[previewLandedIssue][tracker.DocResult]); n != 1 {
		t.Errorf("the landed issue keeps %d results, want 1", n)
	}

	_, desk := DumpPreview(got)

	vs, err := desk.ItemDocs(t.Context(), 97, tracker.DocGroom)
	if err != nil || len(vs) != 2 || len(vs[1].Changes) == 0 || vs[1].At <= vs[0].At {
		t.Errorf("the dump desk serves %+v: %v", vs, err)
	}
}

func TestReadDumpRejectsForeignShape(t *testing.T) {
	t.Parallel()

	for name, text := range map[string]string{
		"wrong type": `{"taken":"now","board":{},"issues":{},"tasks":{},"reviews":{}}`,
		"not json":   `{`,
	} {
		path := filepath.Join(t.TempDir(), "dump.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, err := ReadDump(path); err == nil || !strings.Contains(err.Error(), "decode dump") {
			t.Errorf("%s: %v, want a decode error", name, err)
		}
	}

	if _, err := ReadDump(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Error("a missing file read")
	}
}

func TestReadDumpIgnoresUnknownFields(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "dump.json")
	text := `{"taken":7,"board":{"nope":{"a":1},"state":"then"},"issues":{},"tasks":{},"reviews":{},"extra":[1]}`

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	if d.Taken != 7 || d.Board.State != "then" {
		t.Errorf("taken %v, board state %q; want 7 and then", d.Taken, d.Board.State)
	}
}

func TestDumpBus(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	_, desk := DumpPreview(got)

	bus, ok := desk.(busSource)
	if !ok {
		t.Fatal("the dump desk serves no deliveries or subscriptions")
	}

	checkDumpDeliveries(t, bus, d.Deliveries)

	if subs, err := bus.Subscriptions(t.Context()); err != nil || len(subs) != len(d.Subscriptions) {
		t.Errorf("%d subscriptions, want %d: %v", len(subs), len(d.Subscriptions), err)
	}

	checkOlderDump(t)
}

// checkDumpDeliveries says each filter narrows what the dump holds to the rows it names, and the unfiltered answer holds all.
func checkDumpDeliveries(t *testing.T, bus busSource, held []DeliveryRow) {
	t.Helper()

	all, err := bus.Deliveries(t.Context(), DeliveryFilter{Settled: true, Runs: true})
	if err != nil || len(all) != len(held) {
		t.Fatalf("%d deliveries, want the dump's %d: %v", len(all), len(held), err)
	}

	for _, f := range []DeliveryFilter{{Member: "steward", Settled: true}, {Kind: "action", Settled: true, Runs: true},
		{State: "cancelled", Settled: true}, {}, {Runs: true}, {Member: "coder", State: "running", Runs: true}} {
		rows, err := bus.Deliveries(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}

		if len(rows) == 0 || len(rows) >= len(all) {
			t.Errorf("%+v: %d of %d rows", f, len(rows), len(all))
		}

		for i := range rows {
			checkDeliveryRow(t, f, &rows[i])
		}
	}
}

// checkDeliveryRow says r is one f lets through.
func checkDeliveryRow(t *testing.T, f DeliveryFilter, r *DeliveryRow) {
	t.Helper()

	if !deliveryMatches(r, f) {
		t.Errorf("%+v: row %d %s %s %s", f, r.ID, r.Member, r.Kind, r.State)
	}

	if !f.Runs && r.Source != "delivery" {
		t.Errorf("%+v: %s row %d without runs", f, r.Source, r.ID)
	}

	if !f.Settled && r.Source == "delivery" && r.Transport != "queued" && r.Transport != "delivered" {
		t.Errorf("%+v: %s row %d is settled", f, r.Transport, r.ID)
	}
}

// checkOlderDump says a dump without the deliveries and subscriptions still reads and answers empty lists.
func checkOlderDump(t *testing.T) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "old.json")
	if err := os.WriteFile(path, []byte(`{"taken":1,"board":{},"issues":{},"tasks":{},"reviews":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := ReadDump(path)
	if err != nil {
		t.Fatalf("an older dump: %v", err)
	}

	_, desk := DumpPreview(d)

	bus, ok := desk.(busSource)
	if !ok {
		t.Fatal("the dump desk serves no deliveries or subscriptions")
	}

	if rows, err := bus.Deliveries(t.Context(), DeliveryFilter{Settled: true, Runs: true}); err != nil || rows == nil || len(rows) != 0 {
		t.Errorf("older dump deliveries %v %v", rows, err)
	}

	if subs, err := bus.Subscriptions(t.Context()); err != nil || subs == nil || len(subs) != 0 {
		t.Errorf("older dump subscriptions %v %v", subs, err)
	}
}

func TestDumpRuntime(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	bare, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if bare.Runtime != nil {
		t.Fatalf("a dump without a reader holds %+v", bare.Runtime)
	}

	want := previewRuntime(time.Unix(1_700_000_000, 0).UTC())
	want.Goroutines, want.Funcs = 7, []vitals.Func{{Name: "main.main", Count: 7}}

	s.OnRuntime(func(context.Context) vitals.Reading { return want })

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	checkSameReading(t, d.Runtime, &want)

	path := filepath.Join(t.TempDir(), "dump.json")
	if err = WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	checkSameReading(t, got.Runtime, &want)

	served := serveDumpRuntime(t, got)
	checkSameReading(t, &served, &want)

	got.Runtime = nil

	served = serveDumpRuntime(t, got)
	checkRuntimeFixture(t, &served)
}

func TestDumpProfiles(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../profile/testdata")); err != nil {
		t.Fatal(err)
	}

	s.OnProfiles(profile.Store(dir))

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(d.Profiles) != 2 || len(d.Captures) != 2 || d.Captures[d.Profiles[0].Name].Against == nil {
		t.Fatalf("dump holds %+v, %d captures", d.Profiles, len(d.Captures))
	}

	got := roundTrip(t, d)
	if !reflect.DeepEqual(got.Profiles, d.Profiles) || !reflect.DeepEqual(got.Captures, d.Captures) {
		t.Errorf("round trip lost the captures: %+v", got.Profiles)
	}

	const host = "127.0.0.1:7315"

	_, desk := DumpPreview(got)

	var list []profile.Entry

	getJSON(t, previewProfilesServer(t, desk, host), host, "/patrol/api/profiles", &list)

	if !reflect.DeepEqual(list, d.Profiles) {
		t.Errorf("served %+v, want %+v", list, d.Profiles)
	}
}

// roundTrip writes d to a file and reads it back.
func roundTrip(t *testing.T, d *Dump) *Dump {
	t.Helper()

	path := filepath.Join(t.TempDir(), "dump.json")
	if err := WriteDump(path, d); err != nil {
		t.Fatal(err)
	}

	got, err := ReadDump(path)
	if err != nil {
		t.Fatal(err)
	}

	return got
}

func TestDumpWithoutProfilesServesFixture(t *testing.T) {
	t.Parallel()

	const host = "127.0.0.1:7316"

	d, err := dumpServer(t).Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(d.Profiles) != 0 || len(d.Captures) != 0 {
		t.Fatalf("a dump without a source holds %+v", d.Profiles)
	}

	_, desk := DumpPreview(roundTrip(t, d))

	checkCaptures(t, previewProfilesServer(t, desk, host), host)
}

func TestDumpCarriesMemory(t *testing.T) {
	t.Parallel()

	root := memoryFixture(t)
	s := dumpServer(t)
	s.OnTeam(root, nil)

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]map[string]string{
		"renovator": {"notes.md": "# Notes", "plans/team.md": "# Team"},
		"mechanic":  {"own.md": "own"},
	}
	if !reflect.DeepEqual(d.Memory, want) {
		t.Fatalf("dump memory %v, want %v", d.Memory, want)
	}

	got := roundTrip(t, d)
	wantAnswers := []string{`200 []`, `200 []`, `200 ["notes.md","plans/team.md"]`, "", "", "", "200 # Notes"}
	checkDumpMemory(t, got, t.TempDir(), wantAnswers)

	got.Memory = nil
	checkDumpMemory(t, got, root, []string{`200 []`, `200 []`, `200 []`})
}

// checkDumpMemory fails unless the first memory answers of the page d serves over root are want; "" is not checked.
func checkDumpMemory(t *testing.T, d *Dump, root string, want []string) {
	t.Helper()

	_, desk := DumpPreview(d)
	got := memoryAnswers(t, desk, root)

	for i := range want {
		if want[i] != "" && got[i] != want[i] {
			t.Errorf("answer %d: %q, want %q", i, got[i], want[i])
		}
	}
}

// serveDumpRuntime is the answer of /patrol/api/runtime on the page a dump serves, wired as cli/preview.go wires it.
func serveDumpRuntime(t *testing.T, d *Dump) vitals.Reading {
	t.Helper()

	const host = "127.0.0.1:7313"

	_, desk := DumpPreview(d)

	src, ok := desk.(runtimeSource)
	if !ok {
		t.Fatal("the dump desk serves no runtime")
	}

	s, err := New(&Config{Manifest: testMan, Addr: host}, nil)
	if err != nil {
		t.Fatal(err)
	}

	s.OnRuntime(src.Runtime)

	var r vitals.Reading

	getJSON(t, s, host, "/patrol/api/runtime", &r)

	return r
}

// checkSameReading says got is a Reading that encodes like want.
func checkSameReading(t *testing.T, got, want *vitals.Reading) {
	t.Helper()

	if got == nil {
		t.Fatal("no reading")
	}

	x, err := encode(got)
	if err != nil {
		t.Fatal(err)
	}

	y, err := encode(want)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(x, y) {
		t.Errorf("reading %s, want %s", x, y)
	}
}

func TestDumpRoute(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	w := do(t, s, http.MethodGet, "/patrol/api/dump", "127.0.0.1:7309", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("dump %d %s", w.Code, w.Body.String())
	}

	path := filepath.Join(t.TempDir(), "dump.json")
	if err := os.WriteFile(path, w.Body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ReadDump(path); err != nil {
		t.Errorf("the route's dump: %v", err)
	}

	bare, err := New(&Config{Manifest: testMan, Addr: "127.0.0.1:7310"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if w = do(t, bare, http.MethodGet, "/patrol/api/dump", "127.0.0.1:7310", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without a board: %d", w.Code)
	}
}

func TestDumpModuleSections(t *testing.T) {
	t.Parallel()

	built := func(v string, err error) []features.BoardSection {
		return []features.BoardSection{
			{Key: "held", Build: func(context.Context) (any, error) { return v, nil }},
			{Key: "broken", Build: func(context.Context) (any, error) { return v, err }},
			{Key: "shared"},
		}
	}

	s := dumpServer(t)
	s.SetModules(nil, built("live", errNoFixture))

	d, err := s.Dump(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	_, desk := DumpPreview(roundTrip(t, d))
	fixtures := built("fixture", nil)
	served := DeskSections(desk, fixtures)

	v, err := served[0].Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if b, err := encode(v); err != nil || string(b) != `"live"` {
		t.Errorf("served %s, %v; want the dumped value", b, err)
	}

	if served[1].Build != nil || served[2].Build != nil || fixtures[1].Build == nil {
		t.Error("want no Build for a section the dump lacks, on a copy")
	}

	_, plain := Preview(testRoles, testMan, testAreas)
	if kept := DeskSections(plain, fixtures); kept[1].Build == nil {
		t.Error("a desk without a dump lost a Build")
	}
}

// fakeCaptures lists n captures newest first and records each name opened.
type fakeCaptures struct {
	n      int
	opened []string
}

func (f *fakeCaptures) Entries() ([]profile.Entry, error) {
	out := make([]profile.Entry, 0, f.n)
	for i := f.n; i > 0; i-- {
		out = append(out, profile.Entry{Name: fmt.Sprintf("c%03d", i)})
	}

	return out, nil
}

func (f *fakeCaptures) Open(name string) (*profile.Opened, error) {
	f.opened = append(f.opened, name)

	return &profile.Opened{}, nil
}

func TestDumpCapsCaptures(t *testing.T) {
	t.Parallel()

	src := &fakeCaptures{n: DefaultLimits().DumpCaptures + 5}
	s := dumpServer(t)
	s.OnProfiles(src)

	d := &Dump{}
	s.dumpCaptures(d)

	if len(src.opened) != DefaultLimits().DumpCaptures || len(d.Profiles) != DefaultLimits().DumpCaptures || len(d.Captures) != DefaultLimits().DumpCaptures {
		t.Fatalf("opened %d, listed %d, held %d, want %d", len(src.opened), len(d.Profiles), len(d.Captures), DefaultLimits().DumpCaptures)
	}

	if d.Profiles[0].Name != "c025" || d.Profiles[DefaultLimits().DumpCaptures-1].Name != "c006" {
		t.Errorf("not the newest: %s .. %s", d.Profiles[0].Name, d.Profiles[DefaultLimits().DumpCaptures-1].Name)
	}

	for _, e := range d.Profiles {
		if d.Captures[e.Name] == nil {
			t.Errorf("listed %s is not held", e.Name)
		}
	}
}

func TestBoardBuildReadsNoRuntime(t *testing.T) {
	t.Parallel()

	s := dumpServer(t)

	var reads atomic.Int32

	s.OnRuntime(func(context.Context) vitals.Reading {
		reads.Add(1)

		return vitals.Reading{}
	})

	if w := do(t, s, http.MethodGet, "/patrol/api/board", "127.0.0.1:7309", "", nil); w.Code != http.StatusOK || reads.Load() != 0 {
		t.Fatalf("board: %d, %d runtime reads", w.Code, reads.Load())
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/dump", "127.0.0.1:7309", "", nil); w.Code != http.StatusOK || reads.Load() != 1 {
		t.Fatalf("dump: %d, %d runtime reads", w.Code, reads.Load())
	}

	if w := do(t, s, http.MethodGet, "/patrol/api/runtime", "127.0.0.1:7309", "", nil); w.Code != http.StatusOK || reads.Load() != 2 {
		t.Fatalf("runtime route: %d, %d reads", w.Code, reads.Load())
	}
}
