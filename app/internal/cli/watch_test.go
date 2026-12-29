package cli

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/contract"
	"patrol/internal/leader"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

type watchFixture struct {
	k        *Ctx
	ask, id  int64
	question string
	dump     func() string
}

// newWatchFixture is a database with a row for every section, and a work profile logged into the account "acct".
func newWatchFixture(t *testing.T) *watchFixture {
	t.Helper()

	k, _ := jiraConfigCtx(t, `""`)
	profile := t.TempDir()

	if err := os.WriteFile(filepath.Join(profile, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"acct"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(filepath.Dir(k.Root), "config.yml")

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	const work = "    work: # the profile of what touches the work repos\n      config_dir: \"\""

	if !strings.Contains(string(body), work) {
		t.Fatal("the example config has no work profile")
	}

	changed := strings.Replace(string(body), work, "    work:\n      config_dir: "+profile, 1)
	if err = os.WriteFile(path, []byte(changed), 0o600); err != nil { //nolint:gosec // test file in a temp dir
		t.Fatal(err)
	}

	k.Parser = config.Load(path)
	p := configPaths(t, k)

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	s := tracker.New(db)
	ctx := t.Context()

	must := func(err error) {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}
	}
	file := func(title string, work bool) int64 {
		id, ferr := s.File(ctx, &tracker.NewItem{Category: "bug", Origin: tracker.OriginUser, Title: title})
		must(ferr)

		if work {
			_, uerr := db.ExecContext(ctx, `UPDATE item SET state = ? WHERE id = ?`, tracker.StateWorking, id)
			must(uerr)
		}

		return id
	}

	s.SetClock(func() time.Time { return time.Now().Add(-2 * time.Hour) })

	old := file("old new one", false)
	_, err = s.AddComment(ctx, old, tracker.AuthorUser, "any news", 0)
	must(err)

	stuck := file("stuck", true)
	_, err = s.StartStep(ctx, stuck, tracker.StepCode, tracker.RoleSteward, tracker.Tier{})
	must(err)
	must(s.Problem(ctx, stuck, tracker.RolePatrol, "needs you: look"))

	idle := file("idle", true)
	must(s.Problem(ctx, idle, tracker.RolePatrol, "preview:\nexited"))
	must(s.SetDecision(ctx, idle, tracker.StepCode, tracker.ReasonProblem+"preview:\nexited", time.Now().Unix()))

	f := &watchFixture{k: k, question: strings.Repeat("q", 250) + " tail"}
	f.id = file("asking", true)
	f.ask, err = s.AskUser(ctx, &tracker.Ask{Item: f.id, Question: f.question,
		Findings: []contract.Finding{{Severity: contract.SeverityNit, Path: "a.go", Line: 4, Text: "read once"}},
		Options:  []tracker.Option{{Key: "a", Label: "Land it", Action: tracker.ActLand}}})
	must(err)

	must((&leader.Intake{DB: db}).Set(ctx, leader.Steward, true, tracker.AuthorUser))

	accounts := &usage.Accounts{DB: db}
	must(accounts.Record(ctx, "acct", usage.Limits{Status: "rejected", Rejected: true, Until: time.Now().Add(time.Hour).Unix()}))
	must(accounts.Record(ctx, "expired", usage.Limits{Status: "rejected", Rejected: true, Until: time.Now().Add(-time.Hour).Unix()}))

	f.dump = func() string {
		var out string

		must(db.QueryRowContext(ctx, `SELECT (SELECT total_changes()) || ' ' || (SELECT data_version FROM pragma_data_version)
			|| ' ' || (SELECT count(*) FROM event) || ' ' || (SELECT max(updated) FROM item)`).Scan(&out))

		return out
	}

	return f
}

func runRead(t *testing.T, k *Ctx, run func(*Ctx) error) (string, error) {
	t.Helper()

	var err error

	out := captureStdout(t, func() { err = run(k) })

	if k.app != nil {
		t.Error("the app was built")
	}

	return out, err
}

//nolint:paralleltest // swaps os.Stdout
func TestIssueWatchCommand(t *testing.T) {
	f := newWatchFixture(t)
	before := f.dump()

	text, err := runRead(t, f.k, (&IssueWatch{}).Run)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"time ", "steward intake: on\n", "rejected accounts:\n", "work", "asks:\n", "option key=a action=land switch=false",
		"unsettled by state:\n", "working by last step:\n", "code running: 1", "attention:\n", "stalled: preview: exited\n",
		"needs you:\n", "needs you: look",
		"new over 60m:\n", "unanswered comments:\n", "any news",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}

	if strings.Contains(text, "expired") || strings.Contains(text, " tail") {
		t.Errorf("text shows an expired limit or the uncut ask:\n%s", text)
	}

	raw, err := runRead(t, f.k, (&IssueWatch{JSON: true}).Run)
	if err != nil {
		t.Fatal(err)
	}

	assertWatchJSON(t, raw, f.ask)

	if after := f.dump(); after != before {
		t.Errorf("the database changed: %s, was %s", after, before)
	}
}

func assertWatchJSON(t *testing.T, raw string, ask int64) {
	t.Helper()

	var v watchView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}

	for name, ok := range map[string]bool{
		"time": v.At != 0, "intake": v.Intake.On,
		"rejected": len(v.Rejected) == 1 && strings.Contains(v.Rejected[0].Name, "work"),
		"asks":     len(v.Asks) == 1 && v.Asks[0].ID == ask && len(v.Asks[0].Text) == 200,
		"counts":   len(v.Counts) > 0, "working": len(v.Working) > 0, "attention": len(v.Attention) > 0,
		"needs you": len(v.NeedsYou) == 1, "stale": len(v.Stale) == 1, "comments": len(v.Comments) == 1,
		"options": strings.Contains(raw, `"switch":false,"on":false,"required":false`),
	} {
		if !ok {
			t.Errorf("%s: %s", name, raw)
		}
	}
}

//nolint:paralleltest // swaps os.Stdout
func TestItemAskCommand(t *testing.T) {
	f := newWatchFixture(t)
	before := f.dump()
	id := IssueID(f.ask)

	text, err := runRead(t, f.k, (&ItemAsk{Ask: id}).Run)
	if err != nil {
		t.Fatal(err)
	}

	want := "ask " + strconv.FormatInt(f.ask, 10) + " #" + strconv.FormatInt(f.id, 10) + "\n" + f.question +
		"\nfinding a.go:4 — read once" +
		"\noption key=a action=land switch=false on=false required=false: Land it\n"
	if text != want {
		t.Errorf("text %q, want %q", text, want)
	}

	raw, err := runRead(t, f.k, (&ItemAsk{JSON: true, Ask: id}).Run)
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]any
	if err = json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(slices.Sorted(maps.Keys(got)), []string{"findings", "id", "item", "options", "question"}) || got["question"] != f.question {
		t.Errorf("json: %s", raw)
	}

	assertUnknownAsk(t, f.k)

	if after := f.dump(); after != before {
		t.Errorf("the database changed: %s, was %s", after, before)
	}
}

func assertUnknownAsk(t *testing.T, k *Ctx) {
	t.Helper()

	_, err := runRead(t, k, (&ItemAsk{Ask: 999}).Run)

	var exit exitError
	if !errors.As(err, &exit) || exit.code != exitUsage || !errors.Is(err, tracker.ErrNoAsk) {
		t.Errorf("unknown ask: %v", err)
	}
}
