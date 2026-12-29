package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func TestWeighted(t *testing.T) {
	t.Parallel()

	usage := Launch{Tokens: 7, Usage: &Usage{Input: 100, CacheCreation: 200, Output: 300, CacheRead: new(1000)}}
	if got := usage.Weighted(); got != 700 {
		t.Errorf("weighted with usage = %d, want 700", got)
	}

	if got := (&Launch{Tokens: 7}).Weighted(); got != 7 {
		t.Errorf("weighted without usage = %d, want 7", got)
	}
}

func put(t *testing.T, path string, lines ...string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	msgA1 = `{"type":"assistant","timestamp":"2026-11-01T10:00:00Z","message":{"id":"a","model":"claude-opus-5-5",` +
		`"usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":100,"cache_read_input_tokens":9999},` +
		`"content":[{"type":"tool_use","name":"Bash","input":{"command":"scripts/patrol ask sage -f q.md"}}]}}`
	msgA2 = `{"type":"assistant","timestamp":"2026-11-01T10:00:01Z","message":{"id":"a","model":"claude-opus-5-5",` +
		`"usage":{"input_tokens":10,"output_tokens":50,"cache_creation_input_tokens":100},` +
		`"content":[{"type":"tool_use","name":"Bash","input":{"command":"scripts/patrol ask sage -f q.md"}}]}}`
	msgB = `{"type":"assistant","timestamp":"2026-11-01T10:30:00Z","message":{"id":"b","model":"claude-sonnet-5-5",` +
		`"usage":{"input_tokens":1,"output_tokens":1,"cache_creation_input_tokens":0},"content":[]}}`
	turn = `{"type":"system","subtype":"turn_duration","durationMs":180000,"timestamp":"2026-11-01T10:30:01Z"}`
)

func TestReadTalliesTheConversationAndItsSubagents(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "c1.jsonl")
	put(t, path, msgA1, msgA2, msgB, turn, `not json`)
	put(t, filepath.Join(dir, "c1", "subagents", "agent-x.jsonl"),
		`{"type":"assistant","timestamp":"2026-11-01T10:31:00Z","message":{"id":"s","usage":{"input_tokens":1000}}}`)
	put(t, filepath.Join(dir, "c1", "subagents", "agent-x.meta.json"), `{"agentType":"Explore"}`)

	got := Read(path)

	if got.Tokens != 160+2+1000 || got.Model != "claude-opus-5-5" || got.Minutes != 3 {
		t.Fatalf("tally %+v", got)
	}

	if got.Calls["ask:sage"] != (Call{Calls: 1}) || got.Calls["Explore"] != (Call{Calls: 1, Tokens: 1000}) {
		t.Fatalf("calls %+v", got.Calls)
	}

	if got.Last == 0 {
		t.Fatal("no last")
	}

	if z := Read(filepath.Join(dir, "none.jsonl")); z.Tokens != 0 || len(z.Calls) != 0 {
		t.Fatalf("a missing transcript %+v", z)
	}
}

func userAt(at string) string {
	return `{"type":"user","timestamp":"` + at + `","message":{"content":"go"}}`
}

func sysAt(subtype, at string) string {
	return `{"type":"system","subtype":"` + subtype + `","timestamp":"` + at + `"}`
}

func TestHeadlessMinutesSkipSleepGaps(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sleep.jsonl")
	put(t, path,
		userAt("2026-11-01T10:00:00Z"), userAt("2026-11-01T10:01:00Z"), userAt("2026-11-01T10:02:00Z"),
		userAt("2026-11-01T10:03:00Z"),
		userAt("2026-11-01T10:43:00Z"), userAt("2026-11-01T10:44:00Z"), userAt("2026-11-01T10:45:00Z"),
		`{"type":"cost-state","totalDuration":2700000}`)

	if got := Read(path); got.Minutes != 5 {
		t.Fatalf("minutes %d", got.Minutes)
	}
}

func TestHeadlessMinutesSkipApiErrorRetries(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "retry.jsonl")
	put(t, path, userAt("2026-11-01T10:00:00Z"), userAt("2026-11-01T10:01:00Z"),
		sysAt("api_error", "2026-11-01T10:09:00Z"), userAt("2026-11-01T10:10:00Z"))

	if got := Read(path); got.Minutes != 2 {
		t.Fatalf("minutes %d", got.Minutes)
	}
}

func TestHeadlessMinutesKeepLongToolCall(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "tool.jsonl")
	put(t, path, userAt("2026-11-01T10:00:00Z"), userAt("2026-11-01T10:08:00Z"))

	if got := Read(path); got.Minutes != 8 {
		t.Fatalf("minutes %d", got.Minutes)
	}
}

func turnAt(at string, ms int) string {
	return `{"type":"system","subtype":"turn_duration","durationMs":` + strconv.Itoa(ms) + `,"timestamp":"` + at + `"}`
}

func TestReadCountsTheOpenTurn(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "open.jsonl")
	put(t, path, userAt("2026-11-01T10:00:00Z"), turnAt("2026-11-01T10:03:00Z", 180000), userAt("2026-11-01T11:00:00Z"),
		`{"type":"assistant","timestamp":"2026-11-01T11:20:00Z","message":{"id":"x","usage":{"input_tokens":1}}}`)

	if got := Read(path); got.Minutes != 3+20 {
		t.Fatalf("minutes %d", got.Minutes)
	}
}

func TestReadLeavesIdleTimeBetweenTurns(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "idle.jsonl")
	put(t, path, userAt("2026-11-01T10:00:00Z"), turnAt("2026-11-01T10:03:00Z", 180000), userAt("2026-11-01T11:00:00Z"),
		turnAt("2026-11-01T11:02:00Z", 120000))

	if got := Read(path); got.Minutes != 5 {
		t.Fatalf("minutes %d", got.Minutes)
	}

	open := filepath.Join(t.TempDir(), "noturn.jsonl")
	put(t, open, userAt("2026-11-01T10:00:00Z"), userAt("2026-11-01T10:05:00Z"), userAt("2026-11-01T10:30:00Z"))

	if got := Read(open); got.Minutes != 5 {
		t.Fatalf("a transcript without a finished turn keeps its active time: %d", got.Minutes)
	}
}

func store(t *testing.T) (s *Store, path string) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	s, path = New(db), filepath.Join(dir, "c.jsonl")

	err = s.Note(t.Context(), &Launch{Session: "K-1", Kind: "planner", Task: "K-1", ClaudeID: "c", Transcript: path, Model: "opus",
		Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}

	put(t, path, msgB)

	return s, path
}

func latest(t *testing.T, s *Store, collect, live bool) Launch {
	t.Helper()

	if collect {
		if err := s.Collect(t.Context(), func(string, string) bool { return live }); err != nil {
			t.Fatal(err)
		}
	}

	l, ok, err := s.Latest(t.Context(), "K-1")
	if err != nil || !ok {
		t.Fatalf("latest %t %v", ok, err)
	}

	return l
}

func TestCollectReadsGrowthAndClosesTheGone(t *testing.T) {
	t.Parallel()

	s, path := store(t)

	if l := latest(t, s, true, true); l.Tokens != 2 || l.Model != "claude-sonnet-5-5" || l.Effort != "high" || l.Done {
		t.Fatalf("after a read %+v", l)
	}

	put(t, path, msgB, msgA2)

	if l := latest(t, s, true, false); l.Tokens != 162 || l.Done {
		t.Fatalf("a grown transcript of a gone session is read before it closes: %+v", l)
	}

	if l := latest(t, s, true, false); !l.Done {
		t.Fatalf("not closed: %+v", l)
	}
}

func TestByTaskReadsOneKind(t *testing.T) {
	t.Parallel()

	s, path := store(t)

	for _, l := range []Launch{
		{Session: "item:1:coder:1", Kind: "step", Task: "K-1", ClaudeID: "s", Transcript: path},
		{Session: "K-2", Kind: "planner", Task: "K-2", ClaudeID: "h", Transcript: path},
	} {
		if err := s.Note(t.Context(), &l); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.ByTask(t.Context(), "K-1", "planner")
	if err != nil || len(got) != 1 || got[0].Session != "K-1" {
		t.Fatalf("by task %+v %v", got, err)
	}
}

func TestNoteStoresProfile(t *testing.T) {
	t.Parallel()

	s, path := store(t)

	if l := latest(t, s, false, false); l.Profile != "" {
		t.Fatalf("a launch without a profile: %+v", l)
	}

	if err := s.Note(t.Context(), &Launch{Session: "K-1", Kind: "planner", ClaudeID: "c", Profile: "work", Transcript: path}); err != nil {
		t.Fatal(err)
	}

	if l := latest(t, s, false, false); l.Profile != "work" || l.Transcript != path {
		t.Fatalf("a resume takes the profile: %+v", l)
	}

	if err := s.Note(t.Context(), &Launch{Session: "K-1", Kind: "planner", ClaudeID: "d", Profile: "patrol", Transcript: path}); err != nil {
		t.Fatal(err)
	}

	if l := latest(t, s, false, false); l.ClaudeID != "d" || l.Profile != "patrol" {
		t.Fatalf("a new conversation keeps its profile: %+v", l)
	}
}

func TestResumeReopensALaunch(t *testing.T) {
	t.Parallel()

	s, path := store(t)
	latest(t, s, true, false)
	latest(t, s, true, false)

	if err := s.Note(t.Context(), &Launch{Session: "K-1", Kind: "planner", ClaudeID: "c", Transcript: path}); err != nil {
		t.Fatal(err)
	}

	if l := latest(t, s, false, false); l.Done || l.Tokens != 2 || l.Effort != "high" {
		t.Fatalf("a resume reopens and keeps the tally: %+v", l)
	}
}

func TestNoteKeepsExpectedAndReported(t *testing.T) {
	t.Parallel()

	s, path := store(t)
	ctx := t.Context()

	first := Facts{Cwd: "/root", Agent: "coder", Model: "opus", Effort: "high", Mode: "auto"}
	if err := s.Note(ctx, &Launch{Session: "K-1", Kind: "planner", ClaudeID: "c", Transcript: path, Expected: first}); err != nil {
		t.Fatal(err)
	}

	if l, ok, err := s.Of(ctx, "K-1", "c"); err != nil || !ok || l.Expected != first {
		t.Fatalf("noted %+v %t %v", l.Expected, ok, err)
	}

	resumed := Facts{Cwd: "/root", Model: "sonnet"}
	if err := s.Note(ctx, &Launch{Session: "K-1", Kind: "planner", ClaudeID: "c", Transcript: path, Expected: resumed}); err != nil {
		t.Fatal(err)
	}

	latest(t, s, true, true)

	reported := Facts{Cwd: "/root", Model: "claude-sonnet-5-5", Mode: "auto"}
	if err := s.Report(ctx, "K-1", "c", &reported); err != nil {
		t.Fatal(err)
	}

	l, ok, err := s.Of(ctx, "K-1", "c")
	if err != nil || !ok || l.Expected != resumed || l.Reported != reported || l.Model != "claude-sonnet-5-5" {
		t.Fatalf("after a resume and a report %+v %t %v", l, ok, err)
	}

	relaunched := Facts{Cwd: "/root", Model: "haiku"}
	if err = s.Note(ctx, &Launch{Session: "K-1", Kind: "planner", ClaudeID: "c", Transcript: path, Expected: relaunched}); err != nil {
		t.Fatal(err)
	}

	if l, ok, err = s.Of(ctx, "K-1", "c"); err != nil || !ok || l.Expected != relaunched || l.Reported != (Facts{}) {
		t.Fatalf("after a relaunch %+v %t %v", l, ok, err)
	}

	if _, ok, err = s.Of(ctx, "K-1", "other"); ok || err != nil {
		t.Fatalf("another conversation %t %v", ok, err)
	}
}

func msg(id string, tokens int) string {
	return `{"type":"assistant","timestamp":"2026-11-01T10:00:00Z","message":{"id":"` + id + `","usage":{"input_tokens":` +
		strconv.Itoa(tokens) + `}}}`
}

func session(t *testing.T, s *Store, name string) Launch {
	t.Helper()

	l, ok, err := s.Latest(t.Context(), name)
	if err != nil || !ok {
		t.Fatalf("latest %s %t %v", name, ok, err)
	}

	return l
}

func note(t *testing.T, s *Store, name, path string) {
	t.Helper()

	if err := s.Note(t.Context(), &Launch{Session: name, Kind: "step", ClaudeID: "r", Transcript: path}); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, s *Store) {
	t.Helper()

	if err := s.Collect(t.Context(), func(string, string) bool { return true }); err != nil {
		t.Fatal(err)
	}
}

func TestResumedLaunchHoldsOnlyItsOwnTurns(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "r.jsonl")
	note(t, s, "item:1:coder:1", path)
	put(t, path, msg("1", 10), msg("2", 20))
	collect(t, s)

	note(t, s, "item:1:coder:2", path)
	put(t, path, msg("1", 10), msg("2", 20), msg("3", 300))
	collect(t, s)

	a, b := session(t, s, "item:1:coder:1"), session(t, s, "item:1:coder:2")
	if !a.Done || b.Tokens != 300 || b.BaseTokens != 30 {
		t.Fatalf("the resumed round holds earlier turns: %+v", b)
	}

	if a.Tokens+b.Tokens != Read(path).Tokens {
		t.Fatalf("rows %d + %d against the transcript's %d", a.Tokens, b.Tokens, Read(path).Tokens)
	}
}

func TestResumedPlanHoldsOnlyItsOwnTurns(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "g.jsonl")
	note(t, s, "item:1:lead:1", path)
	put(t, path, msg("1", 10), msg("2", 20))
	collect(t, s)

	note(t, s, "item:1:architect:2", path)
	put(t, path, msg("1", 10), msg("2", 20), msg("3", 300))
	collect(t, s)

	groom, plan := session(t, s, "item:1:lead:1"), session(t, s, "item:1:architect:2")
	if groom.Tokens != 30 || plan.Tokens != 300 || plan.BaseTokens != 30 {
		t.Fatalf("groom %d, plan %d on base %d; want 30, 300 on 30", groom.Tokens, plan.Tokens, plan.BaseTokens)
	}
}

func TestNoteBaseIsZeroWithoutTranscript(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "new.jsonl")
	note(t, s, "item:2:coder:1", path)

	if l := session(t, s, "item:2:coder:1"); l.BaseTokens != 0 || l.BaseMinutes != 0 || len(l.BaseCalls) != 0 {
		t.Fatalf("a missing transcript's base %+v", l)
	}

	put(t, path, msg("1", 10), msgA1)
	collect(t, s)

	if l, want := session(t, s, "item:2:coder:1"), Read(path); l.Tokens != want.Tokens || l.Calls["ask:sage"] != want.Calls["ask:sage"] {
		t.Fatalf("collect %+v against %+v", l, want)
	}
}

func TestReopenKeepsBase(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "re.jsonl")
	put(t, path, msg("1", 10))
	note(t, s, "item:3:coder:1", path)

	put(t, path, msg("1", 10), msg("2", 20))
	collect(t, s)
	put(t, path, msg("1", 10), msg("2", 20), msg("3", 40))
	note(t, s, "item:3:coder:1", path)
	collect(t, s)

	if l := session(t, s, "item:3:coder:1"); l.BaseTokens != 10 || l.Tokens != 60 {
		t.Fatalf("a reopen moved the base: %+v", l)
	}
}

func TestCollectClampsShrunkTranscript(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "shrunk.jsonl")
	put(t, path, msg("1", 10), msgA1, userAt("2026-11-01T09:00:00Z"), turnAt("2026-11-01T09:10:00Z", 600000))
	note(t, s, "item:4:coder:1", path)

	put(t, path, msg("1", 1))
	collect(t, s)

	l := session(t, s, "item:4:coder:1")
	if l.Tokens != 0 || l.Minutes != 0 || l.BaseTokens == 0 || l.BaseMinutes == 0 {
		t.Fatalf("a shrunk transcript %+v", l)
	}

	for k, c := range l.Calls {
		if c.Calls < 0 || c.Tokens < 0 {
			t.Fatalf("calls %s went negative: %+v", k, c)
		}
	}
}

// closedInflated is the store's row, done, with 999 minutes and 7 tokens stored.
func closedInflated(t *testing.T) (s *Store, path string) {
	t.Helper()

	s, path = store(t)
	latest(t, s, true, false)
	latest(t, s, true, false)

	if _, err := s.db.ExecContext(t.Context(), `UPDATE launch SET minutes = 999, tokens = 7 WHERE session = 'K-1'`); err != nil {
		t.Fatal(err)
	}

	return s, path
}

func TestRecountRereadsDoneRows(t *testing.T) {
	t.Parallel()

	s, path := closedInflated(t)
	put(t, path, userAt("2026-11-01T10:00:00Z"), userAt("2026-11-01T10:05:00Z"))

	n, err := s.Recount(t.Context(), 0)
	if err != nil || n != 1 {
		t.Fatalf("recount %d %v", n, err)
	}

	if l := latest(t, s, false, false); l.Minutes != 5 || l.Tokens != 0 || !l.Done {
		t.Fatalf("after recount %+v", l)
	}
}

func TestRecountKeepsRowWithoutTranscript(t *testing.T) {
	t.Parallel()

	s, path := closedInflated(t)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	n, err := s.Recount(t.Context(), 0)
	if err != nil || n != 0 {
		t.Fatalf("recount %d %v", n, err)
	}

	if l := latest(t, s, false, false); l.Minutes != 999 || l.Tokens != 7 {
		t.Fatalf("a gone transcript zeroed the row %+v", l)
	}
}

func TestRecountSkipsRowsBeforeSince(t *testing.T) {
	t.Parallel()

	s, path := closedInflated(t)
	put(t, path, userAt("2026-11-01T10:00:00Z"), userAt("2026-11-01T10:05:00Z"))

	n, err := s.Recount(t.Context(), latest(t, s, false, false).Started+1)
	if err != nil || n != 0 {
		t.Fatalf("recount %d %v", n, err)
	}

	if l := latest(t, s, false, false); l.Minutes != 999 || l.Tokens != 7 {
		t.Fatalf("an earlier row changed %+v", l)
	}
}

// twoDoneRounds is two done rows over one transcript.
func twoDoneRounds(t *testing.T) (s *Store, path string) {
	t.Helper()

	s, _ = store(t)
	path = filepath.Join(t.TempDir(), "r.jsonl")
	note(t, s, "item:1:coder:1", path)
	put(t, path, msg("1", 10), msg("2", 20))
	collect(t, s)

	note(t, s, "item:1:coder:2", path)
	put(t, path, msg("1", 10), msg("2", 20), msg("3", 300))

	for range 2 {
		if err := s.Collect(t.Context(), func(string, string) bool { return false }); err != nil {
			t.Fatal(err)
		}
	}

	return s, path
}

func execRows(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()

	if _, err := s.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func recount(t *testing.T, s *Store, since int64) {
	t.Helper()

	if _, err := s.Recount(t.Context(), since); err != nil {
		t.Fatal(err)
	}
}

func TestRecountLeavesAnEarlierRowOfAConversation(t *testing.T) {
	t.Parallel()

	s, path := twoDoneRounds(t)
	first := session(t, s, "item:1:coder:1")

	execRows(t, s, `UPDATE launch SET tokens = 7, minutes = 999 WHERE session = 'item:1:coder:2'`)
	recount(t, s, 0)

	a, b := session(t, s, "item:1:coder:1"), session(t, s, "item:1:coder:2")
	if !a.Done || !b.Done || a.Tokens != first.Tokens || a.Minutes != first.Minutes {
		t.Fatalf("the earlier row changed: %+v, was %+v", a, first)
	}

	if b.Tokens != 300 || b.Minutes == 999 || a.Tokens+b.Tokens != Read(path).Tokens {
		t.Fatalf("rows %d + %+v against the transcript's %d", a.Tokens, b, Read(path).Tokens)
	}

	execRows(t, s, `UPDATE launch SET started = ? WHERE session = 'item:1:coder:1'`, b.Started+100)
	recount(t, s, b.Started+100)

	if got := session(t, s, "item:1:coder:1"); got.Tokens != first.Tokens || got.Minutes != first.Minutes {
		t.Fatalf("alone in the window, the earlier row changed: %+v, was %+v", got, first)
	}

	// A log a later conversation reused.
	execRows(t, s, `UPDATE launch SET claude_id = 'earlier' WHERE session = 'item:1:coder:1'`)
	recount(t, s, 0)

	if got := session(t, s, "item:1:coder:1"); got.Tokens != first.Tokens || got.Minutes != first.Minutes {
		t.Fatalf("the earlier row of a transcript changed: %+v, was %+v", got, first)
	}
}

func TestReadTakesAStreamLogsResult(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "sage-1.jsonl")
	put(t, path,
		`{"type":"assistant","message":{"id":"a","model":"claude-opus-5-5","usage":{"input_tokens":2,"output_tokens":1}}}`,
		`{"type":"result","duration_ms":150000,"usage":{"input_tokens":10,"output_tokens":50,`+
			`"cache_creation_input_tokens":100,"cache_read_input_tokens":999}}`)

	got := Read(path)
	if got.Tokens != 160 || got.Minutes != 3 || got.Model != "claude-opus-5-5" {
		t.Fatalf("tally %+v", got)
	}

	if u := got.Usage; u.Input != 10 || u.Output != 50 || u.CacheCreation != 100 || *u.CacheRead != 999 {
		t.Fatalf("usage %+v", u)
	}
}

func TestEndedTranscriptsUsesTranscriptIndex(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+endedTranscriptsSQL, 0)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	var plan []string

	for rows.Next() {
		var id, parent, unused int

		var detail string

		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}

		plan = append(plan, detail)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(strings.Join(plan, "\n"), "launch_transcript") {
		t.Fatalf("plan %q does not use index launch_transcript", plan)
	}
}

func req(id string, in, cc, cr, out, thinking int, tools ...string) string {
	uses := make([]string, 0, len(tools))
	for _, tool := range tools {
		uses = append(uses, `{"type":"tool_use","id":"`+tool+`","name":"Read","input":{}}`)
	}

	return `{"type":"assistant","timestamp":"2026-11-01T10:00:00Z","version":"2.1.332","message":{"id":"` + id + `","usage":{` +
		`"input_tokens":` + strconv.Itoa(in) + `,"cache_creation_input_tokens":` + strconv.Itoa(cc) + `,"cache_read_input_tokens":` +
		strconv.Itoa(cr) + `,"output_tokens":` + strconv.Itoa(out) + `,"output_tokens_details":{"thinking_tokens":` +
		strconv.Itoa(thinking) + `}},"content":[` + strings.Join(uses, ",") + `]}}`
}

func results(parts ...string) string {
	return `{"type":"user","timestamp":"2026-11-01T10:00:00Z","message":{"content":[` + strings.Join(parts, ",") + `]}}`
}

func usageJSON(t *testing.T, u *Usage) string {
	t.Helper()

	b, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func TestReadBreaksDownUsage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "c.jsonl")
	put(t, path,
		`{"type":"atis-latch","atis":""}`, `{"type":"atis-latch","atis":"0123456789abcdef"}`,
		req("m1", 1, 1, 1, 1, 0, "t1"), // an earlier line of the message, replaced by the last
		req("m1", 10, 100, 500, 50, 20, "t1", "t2"), req("m1", 10, 100, 500, 50, 20, "t1", "t2"),
		results(`{"type":"tool_result","tool_use_id":"t1","content":"hello"}`,
			`{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"héllo!"},{"type":"image"}]}`),
		results(`{"type":"tool_result","tool_use_id":"t1","content":"hello"}`),
		req("m2", 1, 0, 700, 5, 0))
	put(t, filepath.Join(dir, "c", "subagents", "agent-x.jsonl"), req("s", 1000, 0, 7, 10, 3, "t9"),
		results(`{"type":"tool_result","tool_use_id":"t9","content":"four"}`))

	got := Read(path)
	want := &Usage{Input: 1011, CacheCreation: 100, CacheRead: new(1207), Output: 65, Thinking: 23, Requests: 3, ToolCalls: 3, ResultChars: 15,
		FirstPrompt: 610, FirstCacheRead: new(500), FirstCacheCreation: new(100), MainRequests: 2, CLI: "2.1.332", Latch: "0123456789abcdef"}

	if !reflect.DeepEqual(got.Usage, want) {
		t.Fatalf("usage %s, want %s", usageJSON(t, got.Usage), usageJSON(t, want))
	}

	if u := got.Usage; u.Input+u.CacheCreation+u.Output != got.Tokens {
		t.Fatalf("parts %d against tokens %d", u.Input+u.CacheCreation+u.Output, got.Tokens)
	}
}

func TestResumedLaunchHoldsOnlyItsOwnUsage(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "r.jsonl")
	note(t, s, "item:1:coder:1", path)
	put(t, path, req("1", 10, 0, 100, 5, 1, "a"))
	collect(t, s)

	note(t, s, "item:1:coder:2", path)
	put(t, path, req("1", 10, 0, 100, 5, 1, "a"), req("2", 3, 2, 400, 7, 2, "b", "c"))
	collect(t, s)

	a, b := session(t, s, "item:1:coder:1"), session(t, s, "item:1:coder:2")

	if a.Usage == nil || a.Usage.Input != 10 || a.Usage.FirstPrompt != 110 || !reflect.DeepEqual(a.Usage.FirstCacheRead, new(100)) ||
		!reflect.DeepEqual(a.Usage.CacheRead, new(100)) {
		t.Fatalf("first round %s", usageJSON(t, a.Usage))
	}

	wantB := &Usage{Input: 3, CacheCreation: 2, CacheRead: new(400), Output: 7, Thinking: 2, Requests: 1, ToolCalls: 2, FirstPrompt: 405, FirstCacheCreation: new(0),
		MainRequests: 1, CLI: "2.1.332"}
	if !reflect.DeepEqual(b.Usage, wantB) {
		t.Fatalf("resumed round %s, want %s", usageJSON(t, b.Usage), usageJSON(t, wantB))
	}
}

func TestUnknownBaseKeepsUsageEmpty(t *testing.T) {
	t.Parallel()

	s, _ := store(t)
	path := filepath.Join(t.TempDir(), "old.jsonl")
	put(t, path, req("1", 10, 0, 100, 5, 1))
	note(t, s, "item:3:coder:1", path)

	// A row from before the usage columns: a base of its own and no stored usage.
	execRows(t, s, `UPDATE launch SET base_usage = '', usage = '', base_tokens = 15, done = 1 WHERE session = 'item:3:coder:1'`)
	put(t, path, req("1", 10, 0, 100, 5, 1), req("2", 4, 0, 0, 1, 0))
	recount(t, s, 0)

	if l := session(t, s, "item:3:coder:1"); l.Usage != nil || l.Tokens != 5 {
		t.Fatalf("a row with an unknown base %+v", l)
	}

	execRows(t, s, `UPDATE launch SET base_tokens = 0, base_minutes = 0 WHERE session = 'item:3:coder:1'`)
	recount(t, s, 0)

	if l := session(t, s, "item:3:coder:1"); l.Usage == nil || l.Usage.Requests != 2 {
		t.Fatalf("a row with a zero base %+v", l)
	}

	// A base stored before cache_read existed leaves it unknown.
	execRows(t, s, `UPDATE launch SET base_usage = '{"main_requests":1}', base_tokens = 5 WHERE session = 'item:3:coder:1'`)
	put(t, path, req("1", 10, 0, 100, 5, 1), req("2", 4, 0, 0, 1, 0), req("3", 1, 0, 0, 1, 0))
	recount(t, s, 0)

	if l := session(t, s, "item:3:coder:1"); l.Usage == nil || l.Usage.CacheRead != nil {
		t.Fatalf("a row whose base has no cache read %+v", l)
	}
}
