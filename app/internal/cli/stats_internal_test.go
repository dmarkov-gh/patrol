package cli

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/launch"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// statsStore opens the store the stats commands read.
func statsStore(t *testing.T) (*Ctx, *sql.DB) {
	t.Helper()

	k, _ := jiraConfigCtx(t, `""`)

	db, err := storetest.Open(t, configPaths(t, k))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return k, db
}

// seedCauseRuns stores a steward run of two messages at older and a keeper run of none at now.
func seedCauseRuns(t *testing.T, db *sql.DB, older time.Time) {
	t.Helper()

	at := older
	runs := &area.Runs{DB: db, Now: func() time.Time { return at }}

	for _, c := range []struct {
		agent  string
		at     time.Time
		bodies []string
		tokens int
	}{
		{"steward", older, []string{"#5: merged", "#6: merged"}, 4000},
		{"keeper", time.Now(), nil, 0},
	} {
		at = c.at

		notes := make([]int64, 0, len(c.bodies))

		for _, body := range c.bodies {
			id, serr := runs.Say(t.Context(), c.agent, "patrol", body)
			if serr != nil {
				t.Fatal(serr)
			}

			notes = append(notes, id)
		}

		run, serr := runs.Start(t.Context(), c.agent, area.KindMessage, "h", notes)
		if serr != nil {
			t.Fatal(serr)
		}

		run.Result, run.Tokens = area.ResAnswer, c.tokens
		if serr = runs.End(t.Context(), &run); serr != nil {
			t.Fatal(serr)
		}
	}
}

//nolint:paralleltest // swaps os.Stdout and os.Stderr
func TestStatsStoredCausePerMessage(t *testing.T) {
	k, db := statsStore(t)
	older := time.Now().AddDate(0, 0, -3)

	seedCauseRuns(t, db, older)

	_, plain, _, err := runStatsStored(t, k, "-b", "cause")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"area:steward message/patrol", "2 messages", " 2.0 msg/run", "2.0k tokens/msg",
		"area:keeper message/-", "0 messages", " 0.0 msg/run"} {
		if !strings.Contains(plain, want) {
			t.Errorf("cause lacks %q:\n%s", want, plain)
		}
	}

	if strings.Contains(plain, older.In(time.Now().Location()).Format(time.DateOnly)) {
		t.Errorf("no date without --daily:\n%s", plain)
	}

	checkDailyCause(t, k, older)

	for _, args := range [][]string{{"--daily"}, {"-b", "role-model", "--daily"}, {"-b", "cause", "--usage"}} {
		if _, _, _, rerr := runStatsStored(t, k, args...); !errors.Is(rerr, errUsage) {
			t.Errorf("stats-stored %v: %v", args, rerr)
		}
	}
}

// checkDailyCause checks the `--daily` cause lines: one per day and agent, none with tokens per message for no messages.
func checkDailyCause(t *testing.T, k *Ctx, older time.Time) {
	t.Helper()

	_, daily, _, err := runStatsStored(t, k, "-b", "cause", "--daily")
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(daily), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], older.In(time.Now().Location()).Format(time.DateOnly)+" area:steward") ||
		!strings.HasPrefix(lines[1], time.Now().Format(time.DateOnly)+" area:keeper") {
		t.Errorf("--daily:\n%s", daily)
	}

	if !strings.Contains(lines[1], " - tokens/msg") {
		t.Errorf("a group without messages shows no tokens per message: %s", lines[1])
	}
}

// usageLine is a transcript line of one request with the given token counts.
func usageLine(id string, in, cc, cr, out, thinking int) string {
	return `{"type":"assistant","timestamp":"2026-01-02T03:04:05Z","version":"2.1.332","message":{"id":"` + id + `","model":"opus",` +
		`"usage":{"input_tokens":` + itoa(in) + `,"cache_creation_input_tokens":` + itoa(cc) + `,"cache_read_input_tokens":` +
		itoa(cr) + `,"output_tokens":` + itoa(out) + `,"output_tokens_details":{"thinking_tokens":` + itoa(thinking) + `}},` +
		`"content":[{"type":"tool_use","id":"u` + id + `","name":"Read","input":{}}]}}` + "\n"
}

// seedUsageLaunches stores two coder launches with transcripts, the second as a row from before usage was kept.
func seedUsageLaunches(t *testing.T, db *sql.DB) {
	t.Helper()

	launches := launch.New(db)
	dir := t.TempDir()

	for name, body := range map[string]string{
		"item:1:coder:1": usageLine("a", 2000, 1000, 5000, 3000, 500) + `{"type":"atis-latch","atis":"0123456789abcdef"}` + "\n",
		"item:2:coder:1": usageLine("b", 1000, 0, 3000, 1000, 0),
	} {
		path := filepath.Join(dir, strings.ReplaceAll(name, ":", "-")+".jsonl")
		if err := launches.Note(t.Context(), &launch.Launch{Session: name, Kind: "step", ClaudeID: name, Transcript: path}); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := launches.Collect(t.Context(), func(string, string) bool { return true }); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(t.Context(), `UPDATE launch SET usage = '' WHERE session = 'item:2:coder:1'`); err != nil {
		t.Fatal(err)
	}
}

//nolint:paralleltest // swaps os.Stdout and os.Stderr
func TestStatsStoredUsage(t *testing.T) {
	k, db := statsStore(t)

	seedUsageLaunches(t, db)

	_, plain, _, err := runStatsStored(t, k, "-b", "role-model")
	if err != nil || strings.Contains(plain, "of 2 launches") {
		t.Fatalf("without --usage: %q, %v", plain, err)
	}

	_, out, _, err := runStatsStored(t, k, "-b", "role-model", "--usage")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"1 of 2 launches", "input 2k", "cache creation 1k", "output 3k (thinking 0k)", "first prompt 8.0k",
		"first cache read 5.0k ×1", "tool calls/request 1.00", "cli 2.1.332 ×1", "latch 01234567 ×1"} {
		if !strings.Contains(out, want) {
			t.Errorf("--usage lacks %q:\n%s", want, out)
		}
	}
}

func TestUsageTextFirstCacheRead(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		usages []*launch.Usage
		want   string
	}{
		{[]*launch.Usage{{FirstCacheRead: new(0)}, {FirstCacheRead: new(9000)}, {}}, "first cache read 4.5k ×2"},
		{[]*launch.Usage{{}}, "first cache read - ·"},
		{[]*launch.Usage{{CacheRead: new(3000)}, {CacheRead: new(4000)}, {}}, "cache read 7k ×2"},
		{[]*launch.Usage{{}}, "cache read - ·"},
	} {
		if got := usageText(&statsRow{launches: len(c.usages), usages: c.usages}); !strings.Contains(got, c.want) {
			t.Errorf("usage text lacks %q: %s", c.want, got)
		}
	}
}

//nolint:paralleltest // swaps os.Stdout and os.Stderr
func TestStatsStoredChainParts(t *testing.T) {
	k, db := statsStore(t)
	ctx := t.Context()
	tr := tracker.New(db)

	ids, err := tr.FileParts(ctx, "T-1", "planner", []tracker.PartSpec{{Name: "api", Repo: "grp/svc", Branch: "T-1-api",
		Title: "Part api", Items: []string{"add the api file"}, DoneWhen: []string{"api exists"}, Size: tracker.SizeS}})
	if err != nil {
		t.Fatal(err)
	}

	if _, uerr := db.ExecContext(ctx, `UPDATE item SET state = 'working'`); uerr != nil {
		t.Fatal(uerr)
	}

	for range 2 {
		st, serr := tr.StartStep(ctx, ids[0], tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
		if serr != nil {
			t.Fatal(serr)
		}

		name := tracker.StepSession(ids[0], tracker.RoleCoder, st.ID)
		if nerr := launch.New(db).Note(ctx, &launch.Launch{Session: name, Kind: "step", ClaudeID: name}); nerr != nil {
			t.Fatal(nerr)
		}

		if _, eerr := tr.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone}); eerr != nil {
			t.Fatal(eerr)
		}

		if ferr := tr.SetFresh(ctx, st.ID, "ttl"); ferr != nil {
			t.Fatal(ferr)
		}
	}

	_, out, _, err := runStatsStored(t, k, "-b", "chain")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(out, "part coder") || !strings.Contains(out, "ttl 1") || strings.Contains(out, "landed") {
		t.Errorf("chain of a part:\n%s", out)
	}
}

//nolint:paralleltest // swaps os.Stdout and os.Stderr
func TestStatsStoredChainReviews(t *testing.T) {
	k, db := statsStore(t)
	ctx := t.Context()
	tr := tracker.New(db)

	ids, err := tr.FileParts(ctx, "T-1", "planner", []tracker.PartSpec{{Name: "api", Repo: "grp/svc", Branch: "T-1-api",
		Title: "Part api", Items: []string{"add the api file"}, DoneWhen: []string{"api exists"}, Size: tracker.SizeS}})
	if err != nil {
		t.Fatal(err)
	}

	if _, uerr := db.ExecContext(ctx, `UPDATE item SET state = 'working', kind = 'review', task = ''`); uerr != nil {
		t.Fatal(uerr)
	}

	for _, step := range []string{tracker.StepReview, tracker.StepRefute, tracker.StepReview} {
		st, serr := tr.StartStep(ctx, ids[0], step, tracker.RoleReviewer, tracker.Tier{})
		if serr != nil {
			t.Fatal(serr)
		}

		name := tracker.StepSession(ids[0], tracker.RoleReviewer, st.ID)
		if nerr := launch.New(db).Note(ctx, &launch.Launch{Session: name, Kind: "step", ClaudeID: name}); nerr != nil {
			t.Fatal(nerr)
		}

		if _, eerr := tr.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResFindings}); eerr != nil {
			t.Fatal(eerr)
		}

		// the next step is of a new attempt
		if _, uerr := db.ExecContext(ctx, `UPDATE item SET attempt = attempt + 1`); uerr != nil {
			t.Fatal(uerr)
		}
	}

	_, out, _, err := runStatsStored(t, k, "-b", "chain")
	if err != nil {
		t.Fatal(err)
	}

	row := strings.Fields(out)
	if strings.Join(row[:min(3, len(row))], " ") != "review reviewer 1" || strings.Contains(out, "landed") {
		t.Errorf("chain of a review:\n%s", out)
	}
}

func TestChainGroups(t *testing.T) {
	t.Parallel()

	issues := []chainFacts{
		{size: "S", weighted: 100000, minutes: 10, rounds: 1, state: tracker.StateDone},
		{size: "S", weighted: 200000, minutes: 20, rounds: 3, state: tracker.StateWontfix},
		{size: "S", weighted: 300000, minutes: 30, rounds: 3, state: tracker.StateLanded},
		{size: "M", weighted: 400000, minutes: 40, rounds: 2, state: tracker.StateWorking},
	}

	steps := []tracker.Step{
		{ID: 1, Role: "coder", Round: 2},
		{ID: 2, Role: "coder", Round: 2},
		{ID: 3, Role: "reviewer", Round: 1},
		{ID: 4, Role: "coder", Round: 1},
		{ID: 5, Role: "reviewer", Round: 2},
		{ID: 6, Role: "reviewer", Round: 3},
	}

	cacheOf := func(n int) *launch.Usage { return &launch.Usage{FirstCacheCreation: &n} }

	fresh := launch.Launch{Session: tracker.StepSession(1, "coder", 1), Tokens: 1000, BaseUsage: &launch.Usage{}, // resumed with a zeroed base
		Usage: cacheOf(20000)}
	fresh.Usage.Requests, fresh.Usage.ToolCalls = 10, 4

	resumed := launch.Launch{Session: tracker.StepSession(1, "coder", 2), Tokens: 3000, BaseTokens: 5, Usage: cacheOf(4000)}
	resumed.Usage.Requests, resumed.Usage.ToolCalls = 20, 8

	first := launch.Launch{Session: tracker.StepSession(1, "reviewer", 3), Tokens: 9000, BaseTokens: 5}
	early := launch.Launch{Session: tracker.StepSession(1, "coder", 4), Tokens: 9000, BaseTokens: 5}

	why := map[int64]string{1: "model", 2: "ttl", 5: "not_isolated"}
	refused := launch.Launch{Session: tracker.StepSession(1, "reviewer", 5)}
	unknown := launch.Launch{Session: tracker.StepSession(1, "reviewer", 6)}

	rows := slices.Concat(
		sizeRows(issues),
		roleRows(laterRounds(steps, why, []*launch.Launch{&fresh, &resumed, &first, &early, &refused, &unknown})),
	)

	want := []string{
		"S       2 landed · weighted tokens 200.0k · 20.0 min · 2.0 review rounds",
		"coder           2 rounds ≥2 · resumed 50.0% (1) · first cache creation 12.0k ×2 · " +
			"fresh ×1 tokens 1.0k requests 10.0 tool calls 4.0 · resumed ×1 tokens 3.0k requests 20.0 tool calls 8.0 · " +
			"fresh because model 1",
		"reviewer        2 rounds ≥2 · resumed 0.0% (0) · first cache creation - · " +
			"fresh ×2 tokens 0.0k requests 0.0 tool calls 0.0 · resumed ×0 tokens - requests - tool calls - · " +
			"fresh because not_isolated 1, unrecorded 1",
	}

	if !slices.Equal(rows, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
}

func TestWeighted(t *testing.T) {
	t.Parallel()

	usage := launch.Launch{Tokens: 7, Usage: &launch.Usage{Input: 100, CacheCreation: 200, Output: 300, CacheRead: new(1000)}}
	if got := weighted(&usage); got != 700 {
		t.Errorf("weighted with usage = %d, want 700", got)
	}

	if got := weighted(&launch.Launch{Tokens: 7}); got != 7 {
		t.Errorf("weighted without usage = %d, want 7", got)
	}
}

func TestHasBase(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		l    launch.Launch
		want bool
	}{
		{"none", launch.Launch{}, false},
		{"zero usage", launch.Launch{BaseUsage: &launch.Usage{}}, false},
		{"usage requests", launch.Launch{BaseUsage: &launch.Usage{Requests: 2}}, true},
		{"tokens", launch.Launch{BaseTokens: 5}, true},
		{"minutes", launch.Launch{BaseMinutes: 1}, true},
	}

	for _, c := range cases {
		if got := hasBase(&c.l); got != c.want {
			t.Errorf("%s: hasBase = %v, want %v", c.name, got, c.want)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
