package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/expert"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func issueApp(t *testing.T) (a *app.App, dir string) {
	t.Helper()

	a = stewardApp(t, "issues")

	return a, filepath.Join(a.Paths.Work, "issues")
}

func runIssue(t *testing.T, a *app.App, args ...string) string {
	t.Helper()

	var err error

	out := captureStdout(t, func() { err = runArgs(t, a, append([]string{"issue"}, args...)...) })
	if err != nil {
		t.Fatalf("issue %v: %v", args, err)
	}

	return out
}

func TestIssueShowChecks(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	ctx := t.Context()

	runIssue(t, a, "add", "-k", "bug", "count the preparations")

	runs := &area.Runs{DB: a.DB, Now: time.Now}
	check, err := runs.AddItemCheck(ctx, 1, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "look", Bind: tracker.BindAfterLand,
		Delay: "24h", On: &tracker.EventBind{Kind: tracker.EventPrepared, Count: 10}})
	noErr(t, err)

	seen, err := bus.CountCheck(ctx, a.DB, check, 3)
	if err != nil || seen != 1 {
		t.Fatalf("counted %d, %v, want 1", seen, err)
	}

	id := strconv.FormatInt(check, 10)
	if out := runIssue(t, a, "show", "1"); !strings.Contains(out, "check "+id+" after:land, delay 24h, on preview.prepared ×10, 1 of 10") {
		t.Errorf("show: %q lacks the check", out)
	}

	var v issueDetail

	noErr(t, json.Unmarshal([]byte(runIssue(t, a, "show", "1", "--json")), &v))

	if len(v.Checks) != 1 || v.Checks[0].On == nil || v.Checks[0].On.Count != 10 || v.Checks[0].Seen != "1 of 10" {
		t.Errorf("show --json checks %+v", v.Checks)
	}

	cards, err := a.Tracker.Cards(ctx, tracker.KindIssue, 0)
	noErr(t, err)

	if len(cards) != 1 || len(cards[0].Actions) != 1 || cards[0].Actions[0].Seen != 1 || cards[0].Actions[0].On.Count != 10 {
		t.Errorf("cards %+v, want the action with 1 of 10", cards)
	}
}

func TestIssueCLI(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, dir := issueApp(t)
	body := filepath.Join(dir, "new.md")
	writeFiles(t, map[string]string{body: "Land refused for a docs-only diff\nseen on #917"})
	gitIn(t, a.Paths.Root, "init", "-q")

	type row struct {
		args []string
		want string
	}

	run := func(rows ...row) {
		t.Helper()

		for _, c := range rows {
			if out := runIssue(t, a, c.args...); !strings.Contains(out, c.want) {
				t.Fatalf("issue %v: %q lacks %q", c.args, out, c.want)
			}
		}
	}

	run(
		row{[]string{"add", "-k", "bug", "-f", body}, "filed #1 for the steward\n"},
		row{[]string{"add", "-k", "bug", "-f", body}, "#1 already filed for the steward\n"},
		row{[]string{"add", "-t", "DEMO-1", "second"}, "filed #2"},
	)

	groom := &tracker.Groom{Cause: "design derived from text", Size: tracker.SizeM, DoneWhen: []tracker.DoneLine{{Text: "lands"}},
		Fix: []tracker.Fix{{Path: "ui/src/a.tsx", Change: "x"}}}
	if err := a.Tracker.PutGroom(t.Context(), 1, tracker.RoleLead, groom); err != nil {
		t.Fatal(err)
	}

	run(
		row{[]string{}, "#1 bug groomed M Land refused"},
		row{[]string{}, "#2 friction new - second"},
		row{[]string{"show", "1"}, "shape: plan false · architect sonnet · coder sonnet · review sonnet×2 · design check · land auto"},
		row{[]string{"show", "--json", "2"}, `"origin": "task:DEMO-1"`},
		row{[]string{"find", "DOCS-ONLY"}, "#1 bug"},
		row{[]string{"comment", "1", "why?"}, "comment 1 on #1"},
		row{[]string{"merge", "2", "1"}, "#2 merged into #1"},
	)
}

func TestIssueCloseFreesPreviewPort(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	gitIn(t, a.Paths.Root, "init", "-q")
	runIssue(t, a, "add", "x")

	ports := filepath.Join(a.Paths.Run, "steward", "preview-ports")
	writeFiles(t, map[string]string{ports: issueflow.Lane(1) + " 0\ni999 1\n"})

	runIssue(t, a, "close", "1", "wontfix", "x")

	left, err := os.ReadFile(ports)
	noErr(t, err)

	if string(left) != "i999 1\n" {
		t.Errorf("ports file %q, want only the other lane's line", left)
	}
}

// regroomedIssue is issue #1 with two groom versions.
func regroomedIssue(t *testing.T) *app.App {
	t.Helper()

	a, _ := issueApp(t)
	runIssue(t, a, "add", "x")

	first := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "one"}}, Fix: []tracker.Fix{{Path: "a.go", Change: "x"}}}
	second := &tracker.Groom{Cause: "c2", Size: tracker.SizeM, DoneWhen: []tracker.DoneLine{{Text: "one"}, {Text: "two"}},
		Fix: []tracker.Fix{{Path: "a.go", Change: "x"}, {Path: "b.go", Change: "y"}}}

	noErr(t, a.Tracker.PutGroom(t.Context(), 1, tracker.RoleLead, first))
	noErr(t, a.Tracker.PutGroom(t.Context(), 1, tracker.RoleLead, second))

	return a
}

func TestIssueOverlap(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a := regroomedIssue(t)
	runIssue(t, a, "add", "y")
	noErr(t, a.Tracker.PutGroom(t.Context(), 2, tracker.RoleLead, &tracker.Groom{Cause: "c", Size: tracker.SizeS,
		DoneWhen: []tracker.DoneLine{{Text: "one"}}, Fix: []tracker.Fix{{Path: "b.go", Change: "x"}}}))

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"overlap", "2", "a.go"}, "- #1 (groomed): a.go\n"},
		{[]string{"overlap", "2"}, "- #1 (groomed): b.go\n"},
		{[]string{"overlap", "2", "z.go"}, "no open issue shares these files\n"},
	} {
		if out := runIssue(t, a, c.args...); out != c.want {
			t.Errorf("issue %v: %q, want %q", c.args, out, c.want)
		}
	}

	if err := runArgs(t, a, "issue", "overlap", "99"); err == nil {
		t.Error("overlap of a missing issue")
	}

	parts, err := a.Tracker.FileParts(t.Context(), "K-1", "planner", []tracker.PartSpec{{Name: "api", Repo: "app",
		Branch: "K-1-api", Title: "Добавить lint", Items: []string{"a"}, DoneWhen: []string{"Работает"}, Size: tracker.SizeS}})
	noErr(t, err)

	if err = runArgs(t, a, "issue", "overlap", strconv.FormatInt(parts[0], 10)); !errors.Is(err, errOtherKind) {
		t.Errorf("overlap of a part: %v", err)
	}
}

func TestIssueShowDocs(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a := regroomedIssue(t)
	noErr(t, a.Tracker.PutDoc(t.Context(), 1, tracker.RoleArchitect, &tracker.Plan{Cause: "a.go:1", NoTests: "n", Files: []contract.File{
		{Path: "a.go", Op: contract.OpChange, Change: "stage one\nstop past 30"},
		{Path: "old.go", Op: contract.OpRename, To: "new.go", Change: "move it"},
	}}))
	expertCall(t, a, "which way?\nfacts", &expert.Answer{Result: expert.ResAnswer, Answer: "keep it"})
	expertCall(t, a, "and then?", nil)

	planAndCalls := []string{"plan v1:\n", "  change a.go: stage one\n    stop past 30\n", "  rename old.go -> new.go: move it\n",
		": which way?\n", "keep it", ": and then?\n", expert.EndNoAnswer}

	out := runIssue(t, a, "show", "--docs", "1")
	for _, want := range append([]string{"groom v1 ", "groom v2 ", " " + tracker.RoleLead + "\n", "  cause changed\n", "  fix + b.go\n",
		"  done when + two\n", "  size S -> M\n", "groom v2: c2\n  fix a.go: x\n"}, planAndCalls...) {
		if !strings.Contains(out, want) {
			t.Fatalf("show --docs lacks %q: %s", want, out)
		}
	}

	cid, err := a.Tracker.AddPhoneComment(t.Context(), 1, "smaller, please")
	noErr(t, err)

	plain := runIssue(t, a, "show", "1")
	if strings.Contains(plain, "groom v1 ") || !strings.Contains(plain, "groom v2: c2") ||
		!strings.Contains(plain, "comment "+strconv.FormatInt(cid, 10)+" user, from the phone: smaller, please\n") {
		t.Fatalf("show without --docs: %s", plain)
	}

	for _, gone := range planAndCalls {
		if strings.Contains(plain, gone) {
			t.Fatalf("show without --docs has %q: %s", gone, plain)
		}
	}

	var v issueDetail
	noErr(t, json.Unmarshal([]byte(runIssue(t, a, "show", "--docs", "--json", "1")), &v))

	if len(v.Calls) != 2 {
		t.Fatalf("calls %+v", v.Calls)
	}

	var c expert.Call
	noErr(t, json.Unmarshal(v.Calls[0].Payload, &c))

	if c.Question != "which way?\nfacts" || c.Answer == nil || c.Answer.Answer != "keep it" {
		t.Fatalf("call %+v", c)
	}
}

// expertCall records an ended expert call on issue #1, its question and answer in delivery rows; a nil answer is none.
func expertCall(t *testing.T, a *app.App, question string, answer *expert.Answer) {
	t.Helper()

	ctx := t.Context()
	c := &expert.Call{Agent: expert.Sage, Caller: expert.Caller{Item: 1}, Question: question, Answer: answer}

	var err error

	c.Delivery, err = bus.Insert(ctx, a.DB, &bus.Row{At: 5, Channel: bus.ChannelCall, Kind: bus.KindQuestion,
		Transport: bus.TransportDelivered, Sender: tracker.RoleArchitect, Recipient: c.Agent, Item: 1,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: question, Free: true}}, Expects: bus.ExpectsAnswer})
	noErr(t, err)

	if answer == nil {
		c.End = expert.EndNoAnswer
		_, err = bus.Close(ctx, a.DB, c.Delivery, c.End, bus.SubscriberPatrol, 9)
		noErr(t, err)
	} else {
		_, err = bus.Reply(ctx, a.DB, &bus.ReplyRow{At: 8, Channel: bus.ChannelCall, From: c.Agent, To: tracker.RoleArchitect,
			ReplyTo: c.Delivery, Body: answer.Answer, Payload: string(journal.JSON(answer)), Transport: bus.TransportRead, Item: 1})
		noErr(t, err)

		_, err = bus.AnswerQuestion(ctx, a.DB, c.Delivery, 8)
		noErr(t, err)
	}

	_, err = journal.Record(ctx, a.DB, c.Event("ask:sage:1"))
	noErr(t, err)
}

func TestIssueShowDocsJSON(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a := regroomedIssue(t)

	if p := runIssue(t, a, "show", "--json", "1"); strings.Contains(p, `"history"`) {
		t.Fatalf("history without --docs: %s", p)
	}

	var v issueDetail
	noErr(t, json.Unmarshal([]byte(runIssue(t, a, "show", "--docs", "--json", "1")), &v))

	if h := v.History[tracker.DocGroom]; len(h) != 2 || h[0].Changes != nil || len(h[1].Changes) != 4 {
		t.Fatalf("history %+v", v.History)
	}
}

// checkStepLines checks the two lines of `show --steps`: the finished code step and the running review step.
func checkStepLines(t *testing.T, lines []string, firstID, secondID int64) {
	t.Helper()

	for _, want := range []string{"#1 step " + strconv.FormatInt(firstID, 10) + " " + tracker.StepCode, "done", "tree treehash1234567890",
		"base basehash1234567890"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("first line lacks %q: %s", want, lines[0])
		}
	}

	for _, want := range []string{"step " + strconv.FormatInt(secondID, 10) + " " + tracker.StepReview, "running", "tree -", "base -", "to -"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("second line lacks %q: %s", want, lines[1])
		}
	}
}

// checkStepRows checks the JSON rows of `show --steps`.
func checkStepRows(t *testing.T, a *app.App) {
	t.Helper()

	var rows []map[string]any
	noErr(t, json.Unmarshal([]byte(runIssue(t, a, "show", "--steps", "--json", "1")), &rows))

	if len(rows) != 2 || rows[0]["tree"] != "treehash1234567890" || rows[1]["ended"] != float64(0) {
		t.Fatalf("show --steps --json: %v", rows)
	}

	for _, r := range rows {
		if _, has := r["output"]; has || len(r) != 10 {
			t.Fatalf("a row has output or lacks a key: %v", r)
		}
	}
}

func TestIssueShowSteps(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a := regroomedIssue(t)
	ctx := t.Context()

	noErr(t, a.Tracker.SetState(ctx, 1, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	first, err := a.Tracker.StartStep(ctx, 1, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	_, err = a.Tracker.EndStep(ctx, first.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Report: "SECRET REPORT"},
		Tree: "treehash1234567890", Base: "basehash1234567890"})
	noErr(t, err)

	second, err := a.Tracker.StartStep(ctx, 1, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)

	out := runIssue(t, a, "show", "--steps", "1")
	lines := strings.Split(strings.TrimSpace(out), "\n")

	if len(lines) != 2 || strings.Contains(out, "SECRET REPORT") || strings.Contains(out, "groom") {
		t.Fatalf("show --steps: %q", out)
	}

	checkStepLines(t, lines, first.ID, second.ID)
	checkStepRows(t, a)

	var exit exitError
	if err := runArgs(t, a, "item", "show", "--steps", "9999"); !errors.As(err, &exit) || exit.code != exitUsage {
		t.Fatalf("item show --steps of an unknown item: %v", err)
	}
}

func TestIssueShowProposals(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	runIssue(t, a, "add", "x")
	runIssue(t, a, "add", "y")

	root := t.TempDir()
	add := func(issue int64, path, data string) int64 {
		t.Helper()

		p, err := a.Proposals.Add(t.Context(), &proposal.Draft{Issue: issue, Author: "user", Target: proposal.Local, Root: root,
			Path: path, Why: "w", Data: []byte(data)})
		noErr(t, err)

		return p.ID
	}

	old := add(1, "a.md", "one")
	live := add(1, "a.md", "two")
	add(2, "other.md", "x")

	want := []proposalRef{
		{ID: old, State: proposal.Superseded, Path: "local/a.md"},
		{ID: live, State: proposal.Waiting, Path: "local/a.md"},
	}

	out := runIssue(t, a, "show", "1")

	lines := "proposal " + strconv.FormatInt(old, 10) + " superseded local/a.md\n" +
		"proposal " + strconv.FormatInt(live, 10) + " waiting local/a.md\n"
	if !strings.Contains(out, lines) || strings.Contains(out, "other.md") {
		t.Fatalf("show: %s", out)
	}

	var v issueDetail
	noErr(t, json.Unmarshal([]byte(runIssue(t, a, "show", "--json", "1")), &v))

	if !slices.Equal(v.Proposals, want) {
		t.Fatalf("proposals %+v", v.Proposals)
	}
}

func TestIssueCLIRefusals(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	runIssue(t, a, "add", "x")

	for _, args := range [][]string{
		{"add", "-k", "nope", "x"},
		{"show", "9"},
		{"merge", "1", "1"},
	} {
		var exit exitError
		if err := runArgs(t, a, append([]string{"issue"}, args...)...); !errors.As(err, &exit) || exit.code != 2 {
			t.Fatalf("issue %v: %v", args, err)
		}
	}

	for _, args := range [][]string{{"deploy"}, {"add"}, {"close", "1", "done", "x"}} {
		if err := runArgs(t, a, append([]string{"issue"}, args...)...); !errors.Is(err, errUsage) {
			t.Fatalf("issue %v: %v", args, err)
		}
	}
}

func TestItemAnswerRefusals(t *testing.T) {
	t.Setenv(session.Env, "")

	_, a := builtApp(t)
	ctx := t.Context()
	runIssue(t, a, "add", "x")

	_, err := a.DB.ExecContext(ctx, `INSERT INTO task (key) VALUES ('DEMO-1')`)
	noErr(t, err)
	part, err := a.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: "task:DEMO-1", Title: "a part", Task: "DEMO-1",
		Repo: "svc/api", Branch: "DEMO-1-api"})
	noErr(t, err)
	noErr(t, a.Tracker.SetState(ctx, part, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	ask, err := a.Tracker.AskUser(ctx, &tracker.Ask{Item: part, Question: "ship?",
		Options: []tracker.Option{{Key: "Ship", Label: "ship", Action: tracker.ActLand}}})
	noErr(t, err)
	pr, err := a.Proposals.Add(ctx, &proposal.Draft{Task: "DEMO-1", Author: "coder", Target: proposal.Repo, Repo: "svc/api",
		Branch: "DEMO-1-api", Root: t.TempDir(), Path: "Makefile", Why: "test", Data: []byte("x:\n")})
	noErr(t, err)

	err = runOwn(t, a, "item", "answer", strconv.FormatInt(ask, 10), "Ship")
	if err == nil || !strings.Contains(err.Error(), "#"+strconv.FormatInt(part, 10)) {
		t.Fatalf("answer while proposed: %v", err)
	}

	if asks, aerr := a.Tracker.Asks(ctx, part); aerr != nil || len(asks) != 1 || asks[0].Answered != 0 {
		t.Fatalf("a refused answer closed the ask: %+v %v", asks, aerr)
	}

	_, err = a.Proposals.Reject(ctx, pr.ID, "")
	noErr(t, err)
	noErr(t, runOwn(t, a, "item", "answer", strconv.FormatInt(ask, 10), "Ship"))

	if asks, aerr := a.Tracker.Asks(ctx, part); aerr != nil || len(asks) != 1 || asks[0].Answered == 0 {
		t.Fatalf("an answer from the user's terminal: %+v %v", asks, aerr)
	}

	for _, args := range [][]string{{"answer", "999", "A"}, {"resume", "9"}} {
		var exit exitError
		if err := runOwn(t, a, append([]string{"item"}, args...)...); !errors.As(err, &exit) || exit.code != 2 ||
			!strings.Contains(err.Error(), args[1]) {
			t.Fatalf("item %v: %v", args, err)
		}
	}

	for _, args := range [][]string{{"add", "x"}, {"list"}, {"comment", "1", "x"}, {"retry", "1"}, {"close", "1", "wontfix", "x"}} {
		if err := runArgs(t, a, append([]string{"item"}, args...)...); !errors.Is(err, errUsage) {
			t.Fatalf("item %v: %v", args, err)
		}
	}
}

func TestItemShowEveryKind(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	ctx := t.Context()

	runIssue(t, a, "add", "an issue")

	part, err := a.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: "task:DEMO-1", Title: "a part", Task: "DEMO-1",
		Repo: "svc"})
	noErr(t, err)

	review, err := a.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindReview, Origin: tracker.OriginArea + tracker.RoleInspector,
		Title: "a review", Repo: "svc", Branch: "b"})
	noErr(t, err)

	show := func(args ...string) string {
		t.Helper()

		var err error

		out := captureStdout(t, func() { err = runArgs(t, a, args...) })
		if err != nil || out == "" {
			t.Fatalf("%v: %q, %v", args, out, err)
		}

		return out
	}

	for kind, id := range map[string]string{"issue": "1", "part": strconv.FormatInt(part, 10), "review": strconv.FormatInt(review, 10)} {
		if got, want := show("item", "show", id), show(kind, "show", id); got != want {
			t.Errorf("item show %s: %q, %s show: %q", id, got, kind, want)
		}

		got, want := show("item", "show", "--json", id), show(kind, "show", "--json", id)
		if got != want || !json.Valid([]byte(got)) {
			t.Errorf("item show --json %s: %q, %s show: %q", id, got, kind, want)
		}
	}

	var exit exitError
	if err := runArgs(t, a, "item", "show", "9999"); !errors.As(err, &exit) || exit.code != exitUsage {
		t.Fatalf("item show of an unknown item: %v", err)
	}
}

func TestKindRefusal(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	ctx := t.Context()

	runIssue(t, a, "add", "an issue")

	part, err := a.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: "task:DEMO-1", Title: "a part", Task: "DEMO-1",
		Repo: "svc"})
	if err != nil {
		t.Fatal(err)
	}

	review, err := a.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindReview, Origin: tracker.OriginArea + tracker.RoleInspector,
		Title: "a review", Repo: "svc", Branch: "b"})
	if err != nil {
		t.Fatal(err)
	}

	id := func(n int64) string { return strconv.FormatInt(n, 10) }

	for _, args := range [][]string{
		{"issue", "show", id(part)}, {"issue", "comment", id(part), "x"}, {"issue", "retry", id(part), "code"},
		{"issue", "close", id(part), "wontfix", "x"}, {"issue", "merge", id(part), "1"}, {"issue", "merge", "1", id(review)},
		{"part", "show", "1"}, {"part", "comment", "1", "x"}, {"part", "retry", "1"}, {"part", "show", id(review)},
		{"review", "show", "1"}, {"review", "comment", "1", "x"}, {"review", "retry", "1"}, {"review", "show", id(part)},
	} {
		var exit exitError
		if err := runArgs(t, a, args...); !errors.As(err, &exit) || exit.code != 2 || !strings.Contains(err.Error(), "use `patrol") {
			t.Errorf("%v: %v", args, err)
		}
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"issue", "show", "1"}, "an issue"},
		{[]string{"part", "show", id(part)}, "a part"},
		{[]string{"review", "show", id(review)}, "a review"},
		{[]string{"part", "comment", id(part), "hello"}, "on #" + id(part)},
		{[]string{"review", "comment", id(review), "hello"}, "on #" + id(review)},
	} {
		var err error

		out := captureStdout(t, func() { err = runArgs(t, a, c.args...) })
		if err != nil || !strings.Contains(out, c.want) {
			t.Errorf("%v: %q, %v", c.args, out, err)
		}
	}
}

func TestRetryEnumsMatchRoutes(t *testing.T) {
	t.Parallel()

	routes := map[tracker.Kind][]string{}
	for _, r := range tracker.Reg().Routes {
		routes[r.Kind] = slices.DeleteFunc(slices.Clone(r.Steps), func(s string) bool {
			return r.Kind == tracker.KindReview && s == tracker.StepEdit
		})
	}

	for kind, typ := range map[tracker.Kind]reflect.Type{
		tracker.KindIssue:  reflect.TypeFor[IssueRetry](),
		tracker.KindPart:   reflect.TypeFor[PartRetry](),
		tracker.KindReview: reflect.TypeFor[ReviewRetry](),
	} {
		f, ok := typ.FieldByName("Step")
		if !ok {
			t.Fatalf("%s retry has no Step", kind)
		}

		if got := strings.Split(f.Tag.Get("enum"), ","); !slices.Equal(got, routes[kind]) {
			t.Errorf("%s retry steps %v, route %v", kind, got, routes[kind])
		}
	}
}

// researchChatParts opens the research chat of K-1 and files a part in work for K-1 and for K-2.
func researchChatParts(t *testing.T) (a *app.App, own, other int64) {
	t.Helper()

	a, _ = issueApp(t)
	ctx := t.Context()

	noErr(t, a.Sessions.Put(ctx, &session.Session{Name: "chat-K-1", Kind: session.KindChat, Task: "K-1", State: session.StateRunning}))

	file := func(task string) int64 {
		it, err := a.Tracker.EnsurePart(ctx, task, "svc/core", task+"-b")
		noErr(t, err)
		noErr(t, a.Tracker.SetState(ctx, it.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

		return it.ID
	}

	return a, file("K-1"), file("K-2")
}

func TestPartRetryFromResearchChatOwnTask(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, own, _ := researchChatParts(t)

	var err error

	id := strconv.FormatInt(own, 10)

	out := captureStdout(t, func() { err = runAs(t, a, "chat-K-1", "part", "retry", id, "code", "-m", "rework the loop") })
	if err != nil || !strings.Contains(out, "reruns code") {
		t.Fatalf("the research chat's retry of its own part: %q %v", out, err)
	}

	if step, _, _, rerr := a.Tracker.Retried(t.Context(), own); rerr != nil || step != tracker.StepCode {
		t.Fatalf("retried %q, %v", step, rerr)
	}

	cs, err := a.Tracker.Comments(t.Context(), own)
	if err != nil || !slices.ContainsFunc(cs, func(c tracker.Comment) bool {
		return c.Author == tracker.AuthorUser && c.Body == "rework the loop"
	}) {
		t.Fatalf("the note is not the user's comment: %+v, %v", cs, err)
	}
}

func TestPartCommentFromChatTellsForeman(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, own, _ := researchChatParts(t)

	var err error

	id := strconv.FormatInt(own, 10)

	captureStdout(t, func() { err = runAs(t, a, "chat-K-1", "part", "comment", id, "rework the loop") })
	noErr(t, err)

	runs := &area.Runs{DB: a.DB, Now: time.Now}

	msgs, err := runs.Messages(t.Context(), tracker.RoleForeman, 10, false)
	if err != nil || len(msgs) != 1 || msgs[0].Author != "chat-K-1" || !strings.Contains(msgs[0].Body, "#"+id) {
		t.Fatalf("the foreman's messages: %+v, %v", msgs, err)
	}

	talk, err := a.Tracker.Comments(t.Context(), own)
	if err != nil || len(talk) != 1 || talk[0].Author != tracker.AuthorChat {
		t.Fatalf("stored comments %+v, %v: want one by chat", talk, err)
	}
}

func TestPartCommentFromPlannerTellsForeman(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	ctx := t.Context()

	noErr(t, a.Sessions.Put(ctx, &session.Session{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", State: session.StateRunning}))

	it, err := a.Tracker.EnsurePart(ctx, "K-1", "svc/core", "K-1-b")
	noErr(t, err)
	noErr(t, a.Tracker.SetState(ctx, it.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	id := strconv.FormatInt(it.ID, 10)
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	comment := func(want int, tells bool) {
		t.Helper()

		var cerr error

		out := captureStdout(t, func() { cerr = runAs(t, a, "K-1", "part", "comment", id, "rework the loop") })
		noErr(t, cerr)

		msgs, merr := runs.Messages(ctx, tracker.RoleForeman, 10, false)
		if merr != nil || len(msgs) != want {
			t.Fatalf("the foreman's messages, want %d: %+v, %v", want, msgs, merr)
		}

		cid := strings.Fields(out)[1]

		talk, terr := a.Tracker.Comments(ctx, it.ID)
		if terr != nil || len(talk) == 0 || talk[len(talk)-1].Author != tracker.AuthorPlanner {
			t.Fatalf("stored comments %+v, %v: want the last by planner", talk, terr)
		}

		told := slices.ContainsFunc(msgs, func(m area.Message) bool {
			return m.Author == "K-1" && strings.Contains(m.Body, "#"+id+" (comment "+cid+")")
		})

		if told != tells {
			t.Fatalf("comment %s told the foreman %v: %+v", cid, told, msgs)
		}
	}

	comment(1, true)

	ask, err := a.Tracker.AskUser(ctx, &tracker.Ask{Item: it.ID, Question: "which way?",
		Options: []tracker.Option{{Key: "a", Label: "rework", Action: tracker.ActRework}}})
	noErr(t, err)
	comment(1, false)

	_, err = a.Tracker.Answer(ctx, ask, "a", "the other one")
	noErr(t, err)
	comment(2, true)
}

func TestPartRetryFromResearchChatOtherTask(t *testing.T) {
	t.Parallel()

	a, own, other := researchChatParts(t)

	err := runAs(t, a, "chat-K-1", "part", "retry", strconv.FormatInt(other, 10), "code", "-m", "x")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != exitUsage || !strings.Contains(err.Error(), "K-2") {
		t.Fatalf("the research chat's retry of another task's part: %v", err)
	}

	if step, _, _, rerr := a.Tracker.Retried(t.Context(), other); rerr != nil || step != "" {
		t.Fatalf("the refused retry recorded %q, %v", step, rerr)
	}

	err = runAs(t, a, "chat-K-1", "part", "retry", strconv.FormatInt(own, 10), "ship")
	if !errors.As(err, &ee) || ee.code != exitUsage || !strings.Contains(err.Error(), "the page") {
		t.Fatalf("the research chat's retry of ship: %v", err)
	}
}

func TestPartShowDocsThreads(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	review := func(round int, lines ...string) tracker.Step {
		return tracker.Step{Step: tracker.StepTeamReview, Attempt: 1, Round: round, Result: tracker.ResThreads,
			Output: tracker.Output{Report: "threads:\n" + strings.Join(lines, "\n")}}
	}
	post := tracker.Step{Step: tracker.StepPost, Result: tracker.ResPosted, Output: tracker.Output{Replies: []tracker.Reply{
		{Thread: "d1", Body: "fixed in the loop\nsee the helper"}, {Thread: "d3", Body: "skipped", Skip: true}}}}
	steps := []tracker.Step{
		review(1, "- discussion d1 by ann at a.go:3: use the budget "+strings.Repeat("long ", 120), "- discussion d2 by bob: rename it"),
		post,
		post,
		review(2, "- discussion d3 by cy at b.go:9: nit", "- discussion d4 by dee: why"),
	}

	out := captureStdout(t, func() { printThreads(steps) })

	for _, want := range []string{"team review, attempt 1 round 1:", "team review, attempt 1 round 2:", "- discussion d1 by ann at a.go:3: use the budget",
		"- discussion d2 by bob: rename it", "- discussion d3 by cy at b.go:9: nit", "- discussion d4 by dee: why",
		"  reply: fixed in the loop\n    see the helper\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	if n := strings.Count(out, "fixed in the loop"); n != 1 {
		t.Errorf("the reply printed %d times, want once", n)
	}

	if strings.Contains(out, "skipped") || !strings.Contains(out, strings.Repeat("long ", 120)) {
		t.Errorf("a skipped reply printed or the thread was cut:\n%s", out)
	}
}

func TestPrintIssueThreads(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	lines := []string{"- discussion d1 by ann at a.go:3: use the budget", "- discussion d2 by bob: rename it"}
	v := &issueDetail{Steps: []tracker.Step{{Step: tracker.StepTeamReview, Attempt: 1, Round: 1, Result: tracker.ResThreads,
		Output: tracker.Output{Report: strings.Join(lines, "\n")}}}}

	out := captureStdout(t, func() { printIssue(v) })

	for _, want := range lines {
		if !strings.Contains(out, "\n"+want+"\n") {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCommentAuthorOnlyResearchChatSignsChat(t *testing.T) {
	t.Parallel()

	a, _ := issueApp(t)
	ctx := t.Context()

	noErr(t, a.Sessions.Put(ctx, &session.Session{Name: session.TaskChatName("K-1"), Kind: session.KindChat, Task: "K-1", State: session.StateRunning}))
	noErr(t, a.Sessions.Put(ctx, &session.Session{Name: "chat-agent-coder", Kind: session.KindChat, Task: "K-1", State: session.StateRunning}))

	got, err := commentAuthor(ctx, a, caller{session: session.TaskChatName("K-1")}, tracker.KindPart)
	if err != nil || got != tracker.AuthorChat {
		t.Errorf("research chat signs %q, %v", got, err)
	}

	got, err = commentAuthor(ctx, a, caller{session: "chat-agent-coder"}, tracker.KindPart)
	if err != nil || got == tracker.AuthorChat {
		t.Errorf("an agent chat signs %q, %v", got, err)
	}
}
