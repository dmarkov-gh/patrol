package cli

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alecthomas/kong"

	appfeature "patrol/features/app"
	busfeature "patrol/features/bus"
	cmuxfeature "patrol/features/cmux"
	dbfeature "patrol/features/db"
	"patrol/features/docker"
	errorsfeature "patrol/features/errors"
	eventsfeature "patrol/features/events"
	gitlabfeature "patrol/features/gitlab"
	issuesfeature "patrol/features/issues"
	jirafeature "patrol/features/jira"
	kindfeature "patrol/features/kind"
	machinefeature "patrol/features/machine"
	netfeature "patrol/features/net"
	osfeature "patrol/features/os"
	pagefeature "patrol/features/page"
	"patrol/features/plugins"
	"patrol/features/prompts"
	remotefeature "patrol/features/remote"
	"patrol/features/repositories"
	reviewsfeature "patrol/features/reviews"
	rolloutsfeature "patrol/features/rollouts"
	"patrol/features/security"
	sessionsfeature "patrol/features/sessions"
	storefeature "patrol/features/store"
	tasksfeature "patrol/features/tasks"
	teamfeature "patrol/features/team"
	"patrol/features/usage"
	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/card"
	"patrol/internal/cmux"
	"patrol/internal/config"
	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/dockercli"
	"patrol/internal/gate"
	"patrol/internal/gitlab"
	"patrol/internal/instruction"
	"patrol/internal/jira"
	"patrol/internal/journal"
	"patrol/internal/kindcli"
	"patrol/internal/lang"
	"patrol/internal/launch"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/repotest"
	"patrol/internal/roles/rolestest"
	"patrol/internal/sandboxset"
	seclib "patrol/internal/security"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/version"
	"patrol/internal/web"
)

var errBoom = errors.New("boom")

var retiredWords = regexp.MustCompile(`\bHQ\b|[Rr]obot|\b[Ww]ake|patrol page|dev env|\b[Aa]reas?\b`)

func TestHelpHasNoRetiredWords(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	k, err := newParser(&CLI{})
	if err != nil {
		t.Fatal(err)
	}

	var walk func(path string, n *kong.Node)

	check := func(where, help string) {
		// "area role" names the role; the rest are command names.
		clean := strings.NewReplacer("area role", "", "patrol area", "", "area show", "", "area list", "", "area runs", "").Replace(help)
		if w := retiredWords.FindString(clean); w != "" {
			t.Errorf("%s: help holds %q: %s", where, w, help)
		}
	}

	walk = func(path string, n *kong.Node) {
		check(path, n.Help)

		for _, f := range n.Flags {
			check(path+" --"+f.Name, f.Help)
		}

		for _, p := range n.Positional {
			check(path+" "+p.Name, p.Help)
		}

		for _, c := range n.Children {
			walk(path+" "+c.Name, c)
		}
	}

	walk("patrol", k.Model.Node)
}

func captureStderr(t *testing.T, f func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	old := os.Stderr
	os.Stderr = w

	f()

	os.Stderr = old

	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

func TestWorkFilePathFromCurrentDir(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "_work")

	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{filepath.Join(work, "x.md"), filepath.Join(root, "out.md")} {
		if err := os.WriteFile(p, []byte("hi"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Chdir(root)

	got, err := (&Message{File: "_work/x.md"}).read(work)
	if err != nil || got != "hi" {
		t.Fatalf("_work/x.md = %q, %v", got, err)
	}

	if _, err = (&Message{File: "x.md"}).read(work); err == nil || strings.Contains(err.Error(), "outside") {
		t.Fatalf("x.md: want a missing-file error, got %v", err)
	}

	if _, err = (&Message{File: "out.md"}).read(work); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("out.md: want an outside refusal, got %v", err)
	}
}

func TestWorkFileRefusesSymlinks(t *testing.T) {
	t.Parallel()

	work := tasksFixture(t)

	for _, p := range []string{"card/task.md", "issues/x.md", "team/a/notes.md"} {
		got, err := readWorkFile(work, filepath.Join(work, p), "text file")
		wantRead(t, p, got, err)
	}

	got, err := readDraftFile(work, filepath.Join(work, "issues"), filepath.Join(work, "issues", "x.md"), "proposed file")
	wantRead(t, "issues/x.md", got, err)

	_, err = readDraftFile(work, filepath.Join(work, "issues"), filepath.Join(work, "card", "task.md"), "proposed file")
	if err == nil || !strings.Contains(err.Error(), "issues") {
		t.Errorf("file outside drafts: want a refusal naming drafts, got %v", err)
	}

	root, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}

	// A resolved path whose component is now a symlink stands for one swapped in before the open.
	for _, rel := range []string{"link-dir/x.md", "link-db"} {
		if _, err := readUnder(root, rel, rel, "text file"); err == nil {
			t.Errorf("%s swapped in after resolving: want a refusal", rel)
		}
	}
}

func wantRefused(t *testing.T, p string, err error) {
	t.Helper()

	var exit exitError
	if !errors.As(err, &exit) || exit.code != exitUsage || !strings.Contains(err.Error(), p) {
		t.Errorf("%s: want a usage refusal naming it, got %v", p, err)
	}
}

func wantRead(t *testing.T, p string, got []byte, err error) {
	t.Helper()

	if err != nil || string(got) != p {
		t.Errorf("%s = %q, %v", p, got, err)
	}
}

// tasksFixture is a _work dir with ordinary files and symlinks; each file holds its path.
func tasksFixture(t *testing.T) string {
	t.Helper()

	work := filepath.Join(t.TempDir(), "_work")

	for _, p := range []string{"card/task.md", "issues/x.md", "team/a/notes.md"} {
		file := filepath.Join(work, p)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(file, []byte(p), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for name, target := range map[string]string{"link-db": "card/task.md", "link-dir": "issues"} {
		if err := os.Symlink(filepath.Join(work, target), filepath.Join(work, name)); err != nil {
			t.Fatal(err)
		}
	}

	return work
}

//nolint:paralleltest // swaps os.Stderr
func TestRowResolveShortName(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "x", "demo-api", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	a := &app.App{Base: &app.Base{Paths: &paths.Paths{Repos: root}}}

	cases := []struct {
		repo, branch  string
		want, wantOut string
		fail          bool
	}{
		{"demo-api", "feature-x", "x/demo-api", "demo-api -> x/demo-api\n", false},
		{"x/demo-api", "feature-x", "x/demo-api", "", false},
		{"demo-api", "bad branch..", "", "", true},
	}

	for _, c := range cases {
		var (
			got string
			err error
		)

		out := captureStderr(t, func() {
			got, err = (&Row{Key: "AB-1", Repo: c.repo, Branch: c.branch}).resolve(t.Context(), a)
		})
		if (err != nil) != c.fail || (!c.fail && got != c.want) || out != c.wantOut {
			t.Errorf("resolve(%q, %q) = %q, %v, stderr %q", c.repo, c.branch, got, err, out)
		}
	}

	var key TaskKey
	if err := key.UnmarshalText([]byte("bad key")); err == nil {
		t.Error("a key with a space passed")
	}
}

//nolint:paralleltest // swaps os.Stderr
func TestResolveDesign(t *testing.T) {
	root := t.TempDir()

	for _, r := range []string{"gl/team/core", "gl/team/api", "gl/team/ui", "gl/other/api"} {
		if err := os.MkdirAll(filepath.Join(root, r, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	a := &app.App{Base: &app.Base{Paths: &paths.Paths{Repos: root}}, Tracker: tracker.New(nil),
		Devkube: &devkube.Config{Hosts: map[string]devkube.Host{"gl/team/ui": {Repo: "gl/team/core"}}}}

	part := func(name, repo, branch string) tracker.PartSpec {
		return tracker.PartSpec{
			Name: name, Repo: repo, Branch: branch, Title: "t", Items: []string{"i"}, DoneWhen: []string{"d"}, Size: "S",
		}
	}

	withUI := func(repo, ui string) []tracker.PartSpec {
		p := part("a", repo, "f-a")
		p.UI, p.Test = ui, []string{"the page opens"}

		return []tracker.PartSpec{p}
	}

	cases := []struct {
		name    string
		parts   []tracker.PartSpec
		want    string // the repos joined by a comma, or the start of the error
		wantOut string
	}{
		{"suffix", []tracker.PartSpec{part("a", "team/core", "f-a")}, "gl/team/core", "team/core -> gl/team/core\n"},
		{"full path", []tracker.PartSpec{part("a", "gl/team/core", "f-a")}, "gl/team/core", ""},
		{"ambiguous", []tracker.PartSpec{part("a", "core", "f-a"), part("b", "api", "f-b")}, "part b: ", "core -> gl/team/core\n"},
		{"unknown", []tracker.PartSpec{part("a", "nope", "f-a")}, "part a: ", ""},
		{
			"two spellings", []tracker.PartSpec{part("a", "team/core", "f-x"), part("b", "gl/team/core", "f-x")},
			"branch f-x in gl/team/core named twice", "team/core -> gl/team/core\n",
		},
		{"ui suffix", withUI("gl/team/core", "team/ui"), "gl/team/core+gl/team/ui", "team/ui -> gl/team/ui\n"},
		{"ui on another host", withUI("gl/team/api", "gl/team/ui"), "part a ui: ", ""},
		{"ui without an entry", withUI("gl/team/core", "gl/other/api"), "part a ui: ", ""},
	}

	for _, c := range cases {
		d := &tasks.Design{Parts: c.parts}

		var err error

		out := captureStderr(t, func() { err = resolveDesign(a, d) })

		var got []string

		for k := range d.Parts {
			repo := d.Parts[k].Repo
			if ui := d.Parts[k].UI; ui != "" {
				repo += "+" + ui
			}

			got = append(got, repo)
		}

		res := strings.Join(got, ",")
		if err != nil {
			res = err.Error()
		}

		if !strings.Contains(res, c.want) || (err != nil) != strings.Contains(c.want, " ") || out != c.wantOut {
			t.Errorf("%s: result %q, stderr %q", c.name, res, out)
		}
	}
}

// instructApp gives a the instructions of the tasks and reviews targets and a checkout of repo.
func instructApp(t *testing.T, a *app.App, repo string) {
	t.Helper()

	a.Paths.Repos = t.TempDir()

	if err := os.MkdirAll(filepath.Join(a.Paths.Repos, repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	a.Instructions = instruction.New(a.Paths, a.DB, a.Sessions)
	a.Instructions.SetTargets(slices.Concat(tasksfeature.Declaration().Targets, reviewsfeature.Declaration().Targets))
}

func TestMarkState(t *testing.T) {
	t.Parallel()

	for want, m := range map[string]instruction.Mark{
		markOpen:                         {},
		"taken by DEMO-1":                {Task: "DEMO-1"},
		"done u — tidied":                {Task: "DEMO-1", DoneAt: 1, MR: "u", Note: "tidied"},
		"offered to the user as task #2": {Offer: 2},
		"in chat chat-a":                 {Chat: "chat-a"},
	} {
		if got := markState(&m); got != want {
			t.Errorf("%+v is %q, want %q", m, got, want)
		}
	}
}

func TestCheckTakenRefusesARule(t *testing.T) {
	t.Parallel()

	const repo = "gl/team/core"

	ctx, a := t.Context(), stewardApp(t, "")
	instructApp(t, a, repo)

	for _, c := range []struct {
		target string
		want   error
	}{{tasksfeature.TargetRequest, nil}, {reviewsfeature.TargetReview, instruction.ErrNotRequest}} {
		id, err := a.Instructions.Add(ctx, "tidy", "", c.target, []string{repo}, "user", false)
		if err != nil {
			t.Fatal(err)
		}

		d := &tasks.Design{Parts: []tracker.PartSpec{{Name: "a", Repo: repo, Instructions: []int64{id}}}}
		if err = checkTaken(ctx, a, "DEMO-1", d); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.target, err, c.want)
		}
	}
}

func TestDropScratch(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	dir := filepath.Join(work, "issues")

	if err := os.MkdirAll(filepath.Join(dir, "lanes", "x"), 0o700); err != nil {
		t.Fatal(err)
	}

	write := func(p string) string {
		p = filepath.Join(work, p)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}

		return p
	}
	exists := func(p string) bool {
		_, err := os.Lstat(p)

		return err == nil
	}

	outside, nested, target := write("task.md"), write("issues/lanes/x/a.md"), write("issues/target.md")
	link := filepath.Join(dir, "link.md")

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{outside, nested, link} {
		dropScratch(work, p)

		if !exists(p) {
			t.Errorf("%s removed", p)
		}
	}

	if !exists(target) {
		t.Error("symlink target removed")
	}

	_ = os.Remove(link)

	plan, wip := write("issues/plan-7.md"), write("issues/wip-7.patch")
	for _, p := range []string{plan, wip} {
		dropScratch(work, p)

		if !exists(p) {
			t.Errorf("%s removed", p)
		}
	}

	dropScratch(work, target)

	if exists(target) {
		t.Error("top-level file kept")
	}
}

func TestBrowserHookRefusesUnreadableInput(t *testing.T) { //nolint:paralleltest // swaps os.Stdin and os.Stdout
	stopInput(t, "not json")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout := os.Stdout
	os.Stdout = w
	err = browserHook(t.Context(), &app.App{Base: &app.Base{}}, caller{})
	os.Stdout = stdout
	_ = w.Close()

	if err != nil {
		t.Fatal(err)
	}

	got, _ := io.ReadAll(r)
	if !strings.Contains(string(got), `"permissionDecision":"deny"`) {
		t.Errorf("not refused: %q", got)
	}
}

func TestBrowserHookNamesUnavailableCmux(t *testing.T) {
	const (
		gone = "Socket not found at /tmp/x/cmux.sock"
		away = "cmux is unavailable: "
		open = "page is not locked out of the browser"
	)

	a := stewardApp(t, "issues")
	ctx := t.Context()

	srv, err := web.New(&web.Config{Addr: diffLive}, nil)
	if err != nil {
		t.Fatal(err)
	}

	a.Web = srv

	id, err := a.Tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		if err = a.Tracker.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}

	st, err := a.Tracker.StartStep(ctx, id, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	name := tracker.StepSession(id, tracker.RoleDesigner, st.ID)

	t.Setenv("CMUX_WORKSPACE_ID", "ws")

	missing := testkit.FakeBin(ctx, t, "cmux", "#!/bin/sh\necho 'Error: "+gone+"'\nexit 1\n")
	broken := testkit.FakeBin(ctx, t, "cmux", "#!/bin/sh\necho boom >&2\nexit 1\n")
	fine := testkit.FakeBin(ctx, t, "cmux", "#!/bin/sh\necho '[\"http://127.0.0.1:7307\",\"http://localhost:7307\"]'\n")

	for _, c := range []struct {
		name         string
		ctx          context.Context //nolint:containedctx // the row's fake cmux
		reason       string
		denied, mark bool
	}{
		{"missing socket", missing, away, true, true},
		{"another error keeps the mark", broken, open, true, true},
		{"locked", fine, "", false, false},
		{"another error sets none", broken, open, true, false},
	} {
		stopInput(t, `{"tool_input":{"code":"await page.title()"}}`)

		got := captureStdout(t, func() {
			if herr := browserHook(c.ctx, a, caller{session: name}); herr != nil {
				t.Errorf("%s: %v", c.name, herr)
			}
		})

		if strings.Contains(got, `"deny"`) != c.denied || !strings.Contains(got, c.reason) {
			t.Errorf("%s: answered %q", c.name, got)
		}

		if blind, berr := a.Tracker.Blind(ctx, st.ID); berr != nil || blind != c.mark {
			t.Errorf("%s: blind %t (%v), want %t", c.name, blind, berr, c.mark)
		}
	}

	look := lookNote(func(ctx context.Context, err error) error { return noteLook(ctx, a, name, err) })

	for what, run := range map[string]func() error{
		"shift": func() error {
			return (&PreviewShift{Page: diffMain, Routes: []string{"#/x"}, look: look}).read(missing, diffLive, io.Discard)
		},
		"diff": func() error {
			return (&PreviewDiff{Before: diffMain, After: diffNew, look: look}).compare(missing, diffLive, io.Discard)
		},
	} {
		if err = a.Tracker.SetBlind(ctx, st.ID, false); err != nil {
			t.Fatal(err)
		}

		if got := run(); !errors.Is(got, cmux.ErrUnavailable) || !strings.Contains(got.Error(), away) || !strings.Contains(got.Error(), gone) {
			t.Errorf("preview %s: %v", what, got)
		}

		if blind, berr := a.Tracker.Blind(ctx, st.ID); berr != nil || !blind {
			t.Errorf("preview %s: blind %t (%v)", what, blind, berr)
		}
	}
}

func TestBrowserHookLocksInBrowserWorkspace(t *testing.T) {
	a := stewardApp(t, "issues")
	ctx := t.Context()

	srv, err := web.New(&web.Config{Addr: diffLive}, nil)
	if err != nil {
		t.Fatal(err)
	}

	a.Web = srv

	t.Setenv("CMUX_WORKSPACE_ID", "ws-own")

	for _, c := range []struct {
		name string
		kind session.Kind
		row  string
		want string
	}{
		{"headless", session.KindStep, "", "ws-b"},
		{"planner", session.KindPlanner, "", "ws-own"},
		{"moved planner", session.KindPlanner, "ws-patrol", "ws-patrol"},
	} {
		if err = a.Sessions.Put(ctx, &session.Session{Name: c.name, Kind: c.kind, Workspace: c.row, State: session.StateRunning}); err != nil {
			t.Fatal(err)
		}

		stopInput(t, `{"tool_input":{"code":"await page.title()"}}`)

		log := filepath.Join(t.TempDir(), "calls")
		fake := testkit.FakeBin(ctx, t, "cmux", "#!/bin/sh\necho \"$*\" >> '"+log+"'\n"+
			"[ \"$*\" = '--json workspace list' ] && echo '[{\"id\":\"ws-b\",\"title\":\"patrol browser\"}]' && exit 0\n"+
			"echo '[\"http://127.0.0.1:7307\",\"http://localhost:7307\"]'\n")

		got := captureStdout(t, func() {
			if herr := browserHook(fake, a, caller{session: c.name}); herr != nil {
				t.Errorf("%s: %v", c.name, herr)
			}
		})

		calls := fakeReplCalls(t, log)
		if strings.Contains(got, `"deny"`) || len(calls) == 0 ||
			!strings.Contains(calls[len(calls)-1], "--workspace "+c.want+" ") {
			t.Errorf("%s: answered %q, calls %q", c.name, got, calls)
		}
	}
}

func TestRunSections(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	runSections(&buf, []section{
		{"card", func() error {
			fmt.Fprintln(&buf, "body")

			return nil
		}},
		{"check", func() error { return errBoom }},
		{"mr", func() error {
			fmt.Fprintln(&buf, "none")

			return nil
		}},
	})

	if want := "== card\nbody\n== check\nerror: boom\n== mr\nnone\n"; buf.String() != want {
		t.Errorf("got %q, want %q", buf.String(), want)
	}
}

func TestRanSummary(t *testing.T) {
	t.Parallel()

	in := func(cmd, resp string) string {
		return `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"u1","duration_ms":7,` +
			`"tool_input":{"command":"` + cmd + `"},"tool_response":` + resp + `}`
	}
	fail := func(cmd, errText, more string) string {
		return `{"hook_event_name":"PostToolUseFailure","tool_name":"Bash","tool_use_id":"u1","duration_ms":7,` +
			`"tool_input":{"command":"` + cmd + `"},"error":"` + errText + `"` + more + `}`
	}
	out := `{"stdout":"#1 bug working S a\n#2 bug new S b\n","stderr":""}`
	num := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	none := sql.NullInt64{}
	ran := func(status string, exit, size sql.NullInt64, result string) gate.Outcome {
		return gate.Outcome{Status: status, ExitCode: exit, RunMS: num(7), OutputBytes: size, Result: result}
	}

	for _, c := range []struct {
		name, session, input string
		want                 gate.Outcome
	}{
		{"patrol call", "steward", in("scripts/patrol issue list", out), ran(gate.StatusOK, num(0), num(34), "2 open · 1 working")},
		{"root binary", "DEMO-1", in("/r/bin/patrol say X hi", `{"stdout":"sent"}`), ran(gate.StatusOK, num(0), num(4), "sent")},
		{"text response", "DEMO-1", in("scripts/patrol task show A", `"phase"`), ran(gate.StatusOK, num(0), num(5), "phase")},
		{"query", "steward", in("scripts/patrol db demo 'select 1'", `{"stdout":"a@b\n","stderr":""}`), ran(gate.StatusOK, num(0), num(4), "")},
		{"other command", "steward", in("git status", out), ran(gate.StatusOK, num(0), num(34), "")},
		{"reported exit", "steward", in("grep x y", `{"returnCodeInterpretation":"No matches found"}`),
			ran(gate.StatusOK, none, num(0), "")},
		{"persisted", "steward", in("make", `{"stdout":"ab","persistedOutputSize":90000}`), ran(gate.StatusOK, num(0), num(90000), "")},
		{"interrupted", "steward", in("make", `{"stdout":"ab","interrupted":true}`), ran(gate.StatusInterrupted, none, num(2), "")},
		{"background", "steward", in("scripts/patrol x", `{"backgroundTaskId":"b1"}`), ran(gate.StatusBackground, none, none, "")},
		{"timeout", "steward", in("make", `{"backgroundTaskId":"b1","timedOutAfterMs":5}`), ran(gate.StatusBackground, none, none, "")},
		{"failure", "steward", fail("make", `Exit code 2\nboom`, ""), ran(gate.StatusFailed, num(2), none, "")},
		{"patrol failure", "steward", fail("scripts/patrol x", `Exit code 1\nno such item`, ""),
			ran(gate.StatusFailed, num(1), none, "no such item")},
		{"stopped", "steward", fail("make", "stopped", `,"is_interrupt":true`), ran(gate.StatusInterrupted, none, none, "")},
		{"no session", "", in("scripts/patrol issue list", out), gate.Outcome{}},
		{"no id", "steward", `{"tool_name":"Bash"}`, gate.Outcome{}},
		{"not a call", "steward", `{"tool_name":"Read","tool_use_id":"u1"}`, gate.Outcome{}},
		{"bad input", "steward", `x`, gate.Outcome{}},
	} {
		id, got, ok := ranOutcome(strings.NewReader(c.input), c.session, "/r")
		if got != c.want || ok != (c.want.Status != "") || (ok && id != "u1") {
			t.Errorf("%s: %q %+v %t", c.name, id, got, ok)
		}
	}
}

func TestMCPRow(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	const tool = "mcp__pilot__jira_update_issue"

	audit := gate.NewAudit(db)

	for i, c := range []struct {
		name, event, tool, input, more, command, status string
	}{
		{"listed ids", "PostToolUse", tool,
			`{"issueKey":"DEMO-1","parent":{"key":"DEMO-2"},"fields":{"parent":{"key":"DEMO-3"}},"summary":"hidden"}`, "",
			tool + " issueKey=DEMO-1 parent.key=DEMO-2 fields.parent.key=DEMO-3", gate.StatusOK},
		{"url", "PostToolUse", "mcp__browser__tabs", `{"url":"https://hidden:hidden@example.com/a/b?q=hidden#hidden"}`, "",
			"mcp__browser__tabs url=example.com/a/b", gate.StatusOK},
		{"no host", "PostToolUse", "mcp__browser__tabs", `{"url":"hidden"}`, "", "mcp__browser__tabs", gate.StatusOK},
		{"unknown tool", "PostToolUse", "mcp__x__y", `{"key":"hidden"}`, "", "mcp__x__y", gate.StatusOK},
		{"free text", "PostToolUse", tool, `{"issueKey":"hidden words","project":{"key":"hidden"}}`, "", tool, gate.StatusOK},
		{"failed", "PostToolUseFailure", tool, `{"key":"DEMO-1"}`, `,"error":"hidden"`, tool + " key=DEMO-1", gate.StatusFailed},
		{"interrupted", "PostToolUseFailure", "mcp__x__y", `{}`, `,"is_interrupt":true`, "mcp__x__y", gate.StatusInterrupted},
	} {
		in := fmt.Sprintf(`{"hook_event_name":%q,"tool_name":%q,"tool_use_id":"u%d","duration_ms":7,"tool_input":%s,`+
			`"tool_response":{"content":"hidden"}%s}`, c.event, c.tool, i, c.input, c.more)

		call, ok := ranMCP([]byte(in), "steward")
		if !ok {
			t.Fatalf("%s: no row", c.name)
		}

		if err = audit.Record(t.Context(), call); err != nil {
			t.Fatal(err)
		}

		rows, lerr := audit.List(t.Context(), "", 1)
		if lerr != nil || len(rows) != 1 {
			t.Fatalf("%s: %v %v", c.name, rows, lerr)
		}

		got := rows[0]
		want := gate.Call{
			ID: got.ID, At: got.At, Session: "steward", Command: c.command, Tool: c.tool, ToolUseID: fmt.Sprintf("u%d", i),
			Status: c.status, RunMS: sql.NullInt64{Int64: 7, Valid: true},
			InputBytes: sql.NullInt64{Int64: int64(len(c.input)), Valid: true},
		}

		if got != want {
			t.Errorf("%s: %+v, want %+v", c.name, got, want)
		}
	}

	if _, ok := ranMCP([]byte(`{"tool_name":"mcp__x__y","tool_use_id":"u1"}`), ""); ok {
		t.Error("a row without a session")
	}
}

// stewardApp is an app with a steward on a fresh store, its work dir holding dir.
func stewardApp(t *testing.T, dir string) *app.App {
	t.Helper()

	root := t.TempDir()
	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), Run: filepath.Join(root, ".run"), DB: filepath.Join(t.TempDir(), "patrol.db")}

	if err := os.MkdirAll(filepath.Join(p.Work, dir), 0o700); err != nil {
		t.Fatal(err)
	}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(p, db).WithRoles(rolestest.Must())

	man, err := app.NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	return &app.App{Base: &app.Base{Paths: p, DB: db}, Manifest: man, Roles: rolestest.Must(), Previews: preview.New(p, db, nil), Sessions: sessions, Tracker: tracker.New(db),
		Tasks: tasks.New(p, db, sessions, nil, nil), Proposals: proposal.New(db), Gate: gate.DefaultConfig(),
		Containers: dockercli.Runtime{}, Cluster: kindcli.Cluster{}}
}

func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()

	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAddIssueImage(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")
	p := a.Paths
	png := "\x89PNG\r\n\x1a\nbody"

	outside := filepath.Join(p.Root, "shot.png")
	writeFiles(t, map[string]string{outside: png})

	if err := runArgs(t, a, "issue", "add", "-i", outside, "text"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("image outside the work dir: %v", err)
	}

	bad := filepath.Join(p.Work, "bad.txt")
	writeFiles(t, map[string]string{bad: "plain text"})

	if err := runArgs(t, a, "issue", "add", "-i", bad, "text"); !errors.Is(err, errImageType) {
		t.Fatalf("bad image: %v", err)
	}

	if list, _ := a.Tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}}); len(list) != 0 {
		t.Fatalf("a refused image filed %v", list)
	}

	inside := filepath.Join(p.Work, "shot.png")
	writeFiles(t, map[string]string{inside: png})

	if err := runArgs(t, a, "issue", "add", "-i", inside, "-k", "bug", "text"); err != nil {
		t.Fatal(err)
	}

	if got, _ := a.Tracker.Artifacts(ctx, 1); len(got) != 1 || got[0].Kind != tracker.ArtShot {
		t.Fatalf("images %v", got)
	}
}

type fakeDisk struct {
	lines []string
	err   error
}

func (f fakeDisk) DiskCheck(context.Context) ([]string, error) { return f.lines, f.err }

func TestDiskCheckExit(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	if err := runDiskCheck(t.Context(), fakeDisk{}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("clean tree: %v %q", err, out.String())
	}

	var ee exitError

	err := runDiskCheck(t.Context(), fakeDisk{lines: []string{"disk a", "disk b"}}, &out)
	if !errors.As(err, &ee) || ee.code != 1 || out.String() != "disk a\ndisk b\n" {
		t.Fatalf("failing tree: %v %q", err, out.String())
	}

	if err = runDiskCheck(t.Context(), fakeDisk{err: errBoom}, &out); !errors.Is(err, errBoom) || errors.As(err, &ee) && ee.code == 1 {
		t.Fatalf("scan error: %v", err)
	}
}

func TestAddIssueLeadingFlag(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")

	for _, args := range [][]string{{"-x", "text"}, {"-k", "bug", "-x", "text"}} {
		var ee exitError
		if err := runArgs(t, a, append([]string{"issue", "add"}, args...)...); !errors.As(err, &ee) || ee.code != 2 {
			t.Fatalf("%v: %v", args, err)
		}
	}

	if list, _ := a.Tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}}); len(list) != 0 {
		t.Fatalf("a leading flag filed %v", list)
	}

	file := filepath.Join(a.Paths.Work, "issue.txt")
	writeFiles(t, map[string]string{file: "from file\nbody\n"})

	if err := runArgs(t, a, "issue", "add", "-k", "bug", "plain", "text"); err != nil {
		t.Fatal(err)
	}

	if err := runArgs(t, a, "issue", "add", "-f", file); err != nil {
		t.Fatal(err)
	}

	if list, _ := a.Tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}}); len(list) != 2 {
		t.Fatalf("filed %v", list)
	}
}

func TestAddIssueJournalsTask(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")

	if err := runArgs(t, a, "issue", "add", "-t", "DEMO-1", "the page lags"); err != nil {
		t.Fatal(err)
	}

	got, err := a.Tasks.Journal(ctx, "DEMO-1", 5)
	if err != nil || len(got) != 1 || got[0].Kind != "steward" || got[0].Who != "user" || got[0].Text != "filed #1: the page lags" {
		t.Fatalf("journal %v, %v", got, err)
	}
}

func TestSetText(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ field, value, want string }{
		{"ship", "auto", "set ship auto"},
		{"merged", "!1 repo", "marked merged"},
		{"title", "", "cleared title"},
		{"title", "Fix \"it\"", `set title "Fix \"it\""`},
		{"title", strings.Repeat("x", maxSetText+5), `set title "` + strings.Repeat("x", maxSetText) + `…"`},
	} {
		if got := setText(c.field, c.value); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.field, c.value, got, c.want)
		}
	}
}

func TestIssueListClosed(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")

	for _, title := range []string{"open one", "closed one"} {
		if _, err := a.Tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: title}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := a.DB.ExecContext(ctx, `UPDATE item SET state = 'wontfix' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}

	closed, err := a.Tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: tracker.SettledStates()})
	if err != nil || len(closed) != 1 || closed[0].ID != 2 {
		t.Fatalf("closed %v, %v", closed, err)
	}
}

func TestIssueListLast(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	ctx := t.Context()
	a := stewardApp(t, "")

	for _, title := range []string{"one", "two", "three", "four", "five"} {
		if _, err := a.Tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: title}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := a.DB.ExecContext(ctx, `UPDATE item SET state = 'wontfix' WHERE id = 5`); err != nil {
		t.Fatal(err)
	}

	ids := func(args ...string) string {
		var err error

		out := captureStdout(t, func() { err = runArgs(t, a, append([]string{"issue", "list"}, args...)...) })
		if err != nil {
			t.Fatal(err)
		}

		var got []string

		for line := range strings.SplitSeq(out, "\n") {
			if w := strings.Fields(line); len(w) > 0 {
				got = append(got, w[0])
			}
		}

		return strings.Join(got, " ")
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"all", "--last", "2"}, "#4 #5"},
		{[]string{"--last", "2"}, "#3 #4"},
		{[]string{"all", "--since", "#2", "--last", "3"}, "#3 #4 #5"},
		{[]string{"all", "--since", "4", "--last", "3"}, "#4 #5"},
		{[]string{"all", "--last", "0"}, "#1 #2 #3 #4 #5"},
		{[]string{"all", "--since", "3"}, "#3 #4 #5"},
		{[]string{"--since", "3"}, "#3 #4"},
	} {
		if got := ids(c.args...); got != c.want {
			t.Errorf("issue list %v: %q, want %q", c.args, got, c.want)
		}
	}
}

func TestConfigCheckWarnsExitZero(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	file := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(file, []byte("app: {log: {level: info}}\nteam:\n  agents:\n    architect: {effort: high}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := (&ConfigCheck{File: file}).Run(&Ctx{as: &caller{}}); err != nil {
		t.Fatal(err)
	}

	y, err := config.Load(file)()
	if err != nil {
		t.Fatal(err)
	}

	w, err := app.Warnings(y)
	if err != nil || len(w) == 0 {
		t.Errorf("warnings %v, %v", w, err)
	}

	ex, err := config.Load(repotest.Path(config.ExampleName))()
	if err != nil {
		t.Fatal(err)
	}

	if err = app.Check(ex); err != nil {
		t.Error(err)
	}
}

func TestConfigCheckSessionReadsWorkOnly(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	root := t.TempDir()
	work := filepath.Join(root, paths.WorkDir)

	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	outside, db := filepath.Join(root, "outside.yml"), filepath.Join(root, ".run", "patrol.db")
	link, inside := filepath.Join(work, "link.yml"), filepath.Join(work, "config.yml")
	writeFiles(t, map[string]string{outside: "marker_key_zz: 1\n", db: "marker_key_zz: 1\n", inside: "app: {log: {level: info}}\n"})

	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	k := &Ctx{Root: root, as: &caller{session: "area:steward:1"}}

	for _, file := range []string{outside, db, link} {
		err := (&ConfigCheck{File: file}).Run(k)
		wantRefused(t, file, err)

		if err != nil && strings.Contains(err.Error(), "marker_key_zz") {
			t.Errorf("%s: the refusal echoes the file: %v", file, err)
		}
	}

	if err := (&ConfigCheck{File: inside}).Run(k); err != nil {
		t.Errorf("a file inside _work: %v", err)
	}
}

func TestTaskShareRefusesClosedFiles(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, ".")
	work := a.Paths.Work

	allowed, outside := filepath.Join(work, "allowed.md"), filepath.Join(a.Paths.Root, "outside.md")
	db, link := filepath.Join(a.Paths.Root, ".run", "patrol.db"), filepath.Join(work, "link.md")
	writeFiles(t, map[string]string{allowed: "a", outside: "o", db: "d"})

	if err := os.Symlink(db, link); err != nil {
		t.Fatal(err)
	}

	shared := filepath.Join(work, "tasks", "DEMO-1", tasks.SharedDir, "*")

	for _, file := range []string{outside, db, link} {
		wantRefused(t, file, runAs(t, a, "DEMO-1", "task", "share", "DEMO-1", allowed, file))

		if got, err := filepath.Glob(shared); err != nil || len(got) != 0 {
			t.Errorf("%s: shared %q, %v", file, got, err)
		}
	}

	if err := runAs(t, a, "DEMO-1", "task", "share", "DEMO-1", allowed); err != nil {
		t.Fatal(err)
	}

	if got, err := filepath.Glob(shared); err != nil || len(got) != 1 {
		t.Errorf("shared %q, %v", got, err)
	}
}

// TestConfigLoads decodes every section of config.example.yml strictly, and the example names every section.
func TestConfigLoads(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	y, err := config.Load(repotest.Path(config.ExampleName))()
	if err != nil {
		t.Fatal(err)
	}

	man, err := app.NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	pc, err := patrol.ReadConfig(y, man, docker.Declaration(), usage.Declaration(),
		plugins.Declaration(), repositories.Declaration(), kindfeature.Declaration(), prompts.Declaration(), security.Declaration(), eventsfeature.Declaration(), busfeature.Declaration(),
		storefeature.Declaration(), errorsfeature.Declaration(), cmuxfeature.Declaration(), pagefeature.Declaration(), appfeature.Declaration(),
		sessionsfeature.Declaration(), teamfeature.Declaration(), issuesfeature.Declaration(), reviewsfeature.Declaration(),
		tasksfeature.Declaration(), machinefeature.Declaration(), netfeature.Declaration(), osfeature.Declaration(),
		jirafeature.Declaration(), gitlabfeature.Declaration(), rolloutsfeature.Declaration(), remotefeature.Declaration(),
		dbfeature.Declaration())
	if err != nil || pc.Release.Labels.Version == "" || pc.Release.Version("v1.2.3") == nil {
		t.Errorf("patrol: %+v, %v", pc, err)
	}

	if err = app.Check(y); err != nil {
		t.Error(err)
	}

	testExampleChecksReal(t, y)

	bad, err := config.Bytes([]byte("nosuch: {x: 1}\n"))
	if err != nil {
		t.Fatal(err)
	}

	if err = app.Check(bad); !errors.Is(err, config.ErrKeys) {
		t.Errorf("an unknown key: %v", err)
	}
}

func testExampleChecksReal(t *testing.T, y config.Parser) {
	t.Helper()

	man, err := app.NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	chk, err := patrol.ReadChecks(man, y)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range chk.Names() {
		c := (*chk)[name]
		if strings.Contains(c.Target, ".example") || slices.ContainsFunc(c.Run, func(a string) bool { return strings.Contains(a, "CLUSTER") }) {
			t.Errorf("config.example.yml check %s holds a placeholder: %+v", name, c)
		}
	}
}

func TestExampleLanguages(t *testing.T) {
	t.Parallel()

	y, err := config.Load(repotest.Path(config.ExampleName))()
	if err != nil {
		t.Fatal(err)
	}

	tc, err := lang.ReadConfig(y, io.Discard)
	if err != nil || tc.Team != "English" || tc.Guide != "" {
		t.Errorf("languages: %+v, %v", tc, err)
	}

	var set map[string]any
	if err := y.Parse(&set, "app:languages"); err != nil || set["shell"] != lang.ShellZsh {
		t.Errorf("shell: %v, %v", set["shell"], err)
	}
}

// TestOldConfigRefused names the keys the feature layout refuses.
func TestOldConfigRefused(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	for data, want := range map[string]string{
		"logger: {level: warn}\n":                                  "unknown key logger",
		"log: {level: warn}\n":                                     "unknown key log: no feature of that name",
		"network: {reach: [a]}\n":                                  "unknown key network",
		"app: {paths: {work: _work}}\n":                            "unknown key app.paths.work",
		"gitlab: {team: {reviewers: [a]}}\n":                       "unknown key gitlab.team",
		"security: {sandbox: {pins: {root: {}}}}\n":                "pins.root is not patrol or part",
		"repositories: {worktree: {repos: {a: {}}}}\n":             "unknown key repositories.worktree.repos",
		"docker: {without: [a]}\n":                                 "unknown key docker.without",
		"repositories: {repos: {../a: {}}}\n":                      "not a path under the repos dir",
		"repositories: {repos: {a: {make: {targets: [Check]}}}}\n": "not a plain target name",
		"tasks: {make: {fixes: [check]}}\n":                        "not a make target of patrol",
		"areas: {guard: {deep: 2h}}\n":                             "unknown key areas",
		"leaders: {steward: {parallel: 4}}\n":                      "unknown key leaders",
		"tuning: {prune_every: 20m}\n":                             "unknown key tuning",
		"features: {issues: {needs: [net]}}\n":                     "unknown key features",
		"app: {checks: [{name: a, type: jobs}]}\n":                 "checks",
		"app: {languages: {user_guide: {stray: local/s.md}}}\n":    "languages.user_guide.stray",
		"issues: {route: x}\n":                                     "issues.route is fixed: the declaration of issues owns it",
		"issues: {nope: 1}\n":                                      "unknown key issues.nope",
		"app: {jobs: {mrs: {every: 1h}}}\n":                        "app.jobs.mrs is not a job of app",
		"team: {agents: {steward: {parallel: 4}}}\n":               "unknown key team.agents.steward.parallel",
		"issues: {limits: {rounds_steward: 6, rounds_user: 6}}\n":  "rounds_steward must be above 0 and below rounds_user",
		"team: {agents: {foreman: {slots: 3}}}\n":                  "unknown key team.agents.foreman.slots",
		"tasks: {limits: {ci_fails: 0}}\n":                         "tasks limits check_fails and ci_fails must be above 0",
	} {
		y, err := config.Bytes([]byte(data))
		if err == nil {
			err = app.Check(y)
		}

		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

// TestSiteConfigUnchanged: user_guide keys all, patrol and work pass with only a work profile listed, a map name too.
func TestSiteConfigUnchanged(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	for _, data := range []string{
		"app: {languages: {user_guide: {all: local/a.md, patrol: local/p.md, work: local/w.md}}}\nclaude: {profiles: {work: {config_dir: ~/.claude-x}}}\n",
		"app: {languages: {user_guide: {extra: local/x.md}}}\nclaude: {profiles: {extra: {config_dir: /x}}}\n",
	} {
		y, err := config.Bytes([]byte(data))
		if err == nil {
			err = app.Check(y)
		}

		if err != nil {
			t.Errorf("%q: %v", data, err)
		}
	}
}

// TestDockerConfigChecked refuses a docker section the watch cannot work from; an empty kind cluster takes a kind-* context.
func TestDockerConfigChecked(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	const (
		kube   = "rollouts: {kube: {clusters: {kind-dev: {env: stage}, kind-two: {env: stage}}}}\n"
		probes = "app: {checks: {docker: {type: cmd, run: [docker, info], every: 1m, timeout: 5s}, " +
			"kind: {type: cmd, run: [kubectl, get, nodes], every: 1m, timeout: 5s}}}\n"
	)

	for data, want := range map[string]string{
		"docker: {start: [a]}\n":             "start and stop",
		"docker: {stop: [a]}\n":              "start and stop",
		"docker: {idle: 0s}\n":               "idle must be above 0",
		"kind: {}\n":                         "config kind: cluster: ",
		"kind: {idle: 10m}\n" + kube:         "unknown key kind.idle",
		kube + "docker: {k8s: {kind: {}}}\n": "unknown key docker.k8s",
		"docker: {unknown: 1}\n":             "unknown key docker.unknown",
		"":                                   "",
		"docker: {start: [a], stop: [b]}\n" + probes: "",
		kube + "kind: {}\n" + probes:                 "",
		kube + "kind: {cluster: x}\n" + probes:       "",
	} {
		err := app.Check(&config.YAML{Data: []byte(data), Strict: true})

		switch {
		case want == "" && err != nil:
			t.Errorf("%q: refused: %v", data, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

// TestChecksConfigChecked refuses a check with no type or target and one the checks pass could not finish in time.
func TestChecksConfigChecked(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	const (
		tcp     = "app: {checks: {a: {type: tcp, target: 'h:22', every: 1m, "
		managed = "docker: {start: [a], stop: [b]}"
		named   = "tasks: {live: [a]}\n"
		kind    = "kind: {needs: [docker], ready: [kind], power: {start: [k, start], stop: [k, stop]}}\n"
	)

	for _, c := range []struct{ data, want string }{
		{"app: {checks: {a: {target: 'h:22', every: 1m}}}\n", "type is required"},
		{"app: {checks: {a: {type: tcp, every: 1m}}}\n", "needs a target"},
		{"app: {checks: {a: {type: http, every: 1m}}}\n", "needs a target URL"},
		{"app: {checks: {a: {type: cmd, every: 1m}}}\n", "run is required"},
		{named + tcp + "timeout: 6s, attempts: 2}}}\n", "not under the checks pass's limit"},
		{named + tcp + "timeout: 2s, attempts: 2}}}\n", ""},
		{tcp + "timeout: 2s}}}\n", "checks.a"},
		{"app: {checks: {a: {type: tcp, target: 'h:22', before: [poll], on_fail: warn}}}\n", ""},
		{"app: {checks: {docker: {type: tcp, target: 'h:22', every: 1m, timeout: 11s}}}\n", "not under the checks pass's limit"},
		{"tasks: {live: [nosuch, a]}\n" + tcp + "timeout: 2s}}}\n",
			`tasks names the check "nosuch"`},
		{"tasks: {live: [a]}\n" + tcp + "timeout: 2s}}}\n", ""},
		{"tasks: {live: [internet]}\n", ""},
		{"tasks: {live: [work-net]}\n", `names the check "work-net"`},
		{"issues: {needs: [nosuch]}\n", `issues.needs names the unknown feature "nosuch"`},
		{"issues: {needs: [jira]}\n", ""},
		{"issues: {needs: [claude/work]}\n", ""},
		{"issues: {needs: [jira]}\njira: {needs: [issues]}\n", "needs cycle jira → issues → jira"},
		{"docker: {needs: [kind]}\nkind: {needs: [docker]}\n", "needs cycle docker → kind → docker"},
		{"issues: {needs: [issues]}\n", "needs cycle issues → issues"},
		{managed + "\n", ""},
		{kind, `needs a check named "kind"`},
		{kind + "app: {checks: {kind: {type: cmd, run: [kubectl, get, nodes], every: 1m, timeout: 5s}}}\n", ""},
	} {
		data, want := c.data, c.want

		err := app.Check(&config.YAML{Data: []byte(data), Strict: true})

		switch {
		case want == "" && err != nil:
			t.Errorf("%q: refused: %v", data, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

func TestPrintText(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "local"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "local", "style.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	team := "Team texts: French, a reply in its thread's language first.\n"
	builtin := "Writing guide: built-in editor rules (pass it to the editor agent).\n"

	nushell := lang.Config{Shell: lang.ShellNushell}
	commands := lang.CommandLine()
	shell := team + builtin + lang.ShellLine(lang.ShellNushell) + commands
	blocks := "Jira description blocks, in order: `Why:`, `To do:`, `Beyond the task:`, `Affects:`.\n"

	for name, tc := range map[string]struct {
		cfg     lang.Config
		want    string
		session string
	}{
		"no guide": {cfg: lang.Config{}, want: team + builtin + commands},
		"guide": {cfg: lang.Config{Guide: "local/style.md"}, want: team + "Writing guide: built-in editor rules + " +
			filepath.Join(root, "local", "style.md") + " (pass it to the editor agent).\n" + commands},
		"missing file": {cfg: lang.Config{Guide: "local/none.md"}, want: team + builtin + commands},
		"zsh":          {cfg: lang.Config{Shell: lang.ShellZsh}, want: team + builtin + commands},
		"zsh step":     {cfg: lang.Config{Shell: lang.ShellZsh}, want: team + builtin + commands, session: "item:7:coder:2"},
		"nushell":      {cfg: nushell, want: shell},
		"nushell step": {cfg: nushell, want: shell, session: "item:7:coder:2"},
	} {
		var b strings.Builder

		tc.cfg.Team = "French"
		if err := tc.cfg.Initialize(); err != nil {
			t.Fatal(err)
		}

		printText(&b, root, &tc.cfg, &session.Session{Name: cmp.Or(tc.session, "T-1")}, "work")

		if tc.session == "" {
			tc.want += blocks
		}

		if b.String() != tc.want {
			t.Errorf("%s: %q, want %q", name, b.String(), tc.want)
		}
	}
}

func TestPrintTextInlinesUserGuide(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "local"), 0o755); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string]string{"all.md": "ALL\n", "patrol.md": "PATROL\n", "work.md": "WORK\n"} {
		if err := os.WriteFile(filepath.Join(root, "local", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cfg := &lang.Config{UserGuide: lang.UserGuide{"all": "local/all.md", "patrol": "local/patrol.md", "work": "local/work.md"}}

	for _, tc := range []struct{ name, session, profile, want string }{
		{"planner", "T-1", "work", "Guide for texts to the user:\nALL\n\nWORK\n"},
		{"area", "area:scribe:3", "patrol", "Guide for texts to the user:\nALL\n\nPATROL\n"},
		{"item step", "item:7:coder:2", "patrol", ""},
	} {
		var b strings.Builder

		printText(&b, root, cfg, &session.Session{Name: tc.session}, tc.profile)

		if got := b.String(); !strings.HasSuffix(got, tc.want) || tc.want == "" && strings.Contains(got, "ALL") {
			t.Errorf("%s: %q, want suffix %q", tc.name, got, tc.want)
		}
	}
}

func TestPrintBuild(t *testing.T) {
	t.Parallel()

	var b strings.Builder

	printBuild(&b)

	if got := b.String(); !strings.HasPrefix(got, "patrol build: ") || !strings.Contains(got, version.String()) {
		t.Errorf("%q", got)
	}
}

func TestGuideUnderLocal(t *testing.T) {
	t.Parallel()

	for _, style := range []string{"/etc/passwd", "style.md", "local/../x.md", "local", "../local/x.md"} {
		if err := (&lang.Config{Guide: style}).Validate(); !errors.Is(err, lang.ErrGuide) {
			t.Errorf("%q: %v", style, err)
		}
	}

	c := &lang.Config{Guide: "local/a/../s.md"}
	if err := c.Validate(); err != nil || c.Guide != "local/s.md" {
		t.Errorf("%+v, %v", c, err)
	}
}

func TestSidebarCmd(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(root, "cmux"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "cmux", "patrol.js"), []byte("const ROOT = \"\";\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &app.App{Base: &app.Base{Paths: &paths.Paths{Root: root}}}

	for _, args := range [][]string{{"sidebar"}, {"sidebar", "x"}, {"sidebar", "install", "x"}} {
		if err := runArgs(t, a, args...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}

	t.Setenv(session.Env, "KEY:repo")

	if err := runArgs(t, a, "sidebar", "install"); err == nil {
		t.Error("a worker installed the sidebar")
	}

	t.Setenv(session.Env, "")

	for range 2 {
		if err := runArgs(t, a, "sidebar", "install"); err != nil {
			t.Fatal(err)
		}
	}

	if b, err := os.ReadFile(filepath.Join(home, ".config", "cmux", "sidebars", "patrol.js")); err != nil || !strings.Contains(string(b), `const ROOT = "`+root+`";`) {
		t.Errorf("%v %q", err, b)
	}
}

func TestSidebarShotPatrolRefused(t *testing.T) {
	t.Parallel()

	err := runArgs(t, &app.App{}, "sidebar", "shot", "patrol", "--out", "_work/shots")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != exitUsage || !strings.Contains(err.Error(), "demo") {
		t.Errorf("sidebar shot patrol: %v", err)
	}
}

func TestSidebarShotOutOutsideWork(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	work := filepath.Join(root, "_work")
	lane := filepath.Join(work, "issues", "lanes", "i1")

	if err := os.MkdirAll(lane, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, out, from string
		ok              bool
	}{
		{"out under work", filepath.Join(work, "team", "designer", "runs", "s1"), "", true},
		{"out and lane", filepath.Join(work, "x"), lane, true},
		{"root as from", filepath.Join(work, "x"), root, true},
		{"out beside work", filepath.Join(root, "shots"), "", false},
		{"out above work", filepath.Join(work, "..", "x"), "", false},
		{"out escaping by dots", filepath.Join(work, "x", "..", "..", "y"), "", false},
		{"out elsewhere", t.TempDir(), "", false},
		{"from elsewhere", filepath.Join(work, "x"), t.TempDir(), false},
		{"from lanes dir", filepath.Join(work, "x"), filepath.Dir(lane), false},
		{"from inside a lane", filepath.Join(work, "x"), filepath.Join(lane, "app"), false},
		{"from a sibling of the lanes", filepath.Join(work, "x"), filepath.Join(work, "issues", "main"), false},
	} {
		_, _, err := shotDirs(root, work, c.out, c.from)
		if (err == nil) != c.ok || err != nil && !errors.Is(err, errShotDir) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestJiraCmdExitCodes(t *testing.T) {
	t.Parallel()

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/myself") {
			_, _ = io.WriteString(w, `{"accountId":"me"}`)

			return
		}

		_, _ = io.WriteString(w, `{"key":"DEMO-1","fields":{"project":{"Key":"DEMO"},"assignee":{"accountId":"other"},"issuetype":{"hierarchyLevel":0}}}`)
	})

	client := jira.NewWithHTTP(&jira.Config{Site: "https://jira.test", Project: "DEMO", EmailCmd: []string{"echo", "e"}, TokenCmd: []string{"echo", "t"}},
		&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			return w.Result(), nil
		})})

	for key, want := range map[string]int{"OT-1": 2, "DEMO-1": 3} {
		var ec exitError

		if err := runArgs(t, &app.App{TaskTracker: client}, "jira", "get", key); !errors.As(err, &ec) || ec.code != want {
			t.Errorf("get %s: %v, want exit %d", key, err, want)
		}
	}
}

// jiraConfigCtx is a Ctx whose config reads Jira at site, its email_cmd and token_cmd touching the returned files.
func jiraConfigCtx(t *testing.T, site string) (k *Ctx, markers []string) {
	t.Helper()

	example, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	markers = []string{filepath.Join(dir, "email-ran"), filepath.Join(dir, "token-ran")}
	body := strings.NewReplacer(
		"repos: ../repos", "repos: "+filepath.Join(dir, "repos"),
		"db: .run/patrol.db", "db: "+filepath.Join(dir, "db"),
		`site: ""`, "site: "+site,
		`project: ""`, "project: DEMO",
		"email_cmd: []", `email_cmd: [sh, -c, "touch `+markers[0]+`; echo e"]`,
		"token_cmd: []", `token_cmd: [sh, -c, "touch `+markers[1]+`; echo t"]`,
	).Replace(string(example))

	cfg := filepath.Join(dir, "config.yml")
	if err = os.WriteFile(cfg, []byte(body), 0o600); err != nil { //nolint:gosec // test file in a temp dir
		t.Fatal(err)
	}

	k = &Ctx{Context: t.Context(), Root: filepath.Join(dir, "root"), Parser: config.Load(cfg)}
	t.Cleanup(func() { _ = k.Close() })

	return k, markers
}

// noRunningPatrol points k's Jira channel at a socket nobody serves.
func noRunningPatrol(t *testing.T, k *Ctx) {
	t.Helper()

	k.jiraSocket = socketAt(filepath.Join(t.TempDir(), "jira.sock"))
}

// migratedJiraCtx is jiraConfigCtx with no running patrol and a migrated database, so a jira command builds the app.
func migratedJiraCtx(t *testing.T, site string) (k *Ctx, markers []string) {
	t.Helper()

	k, markers = jiraConfigCtx(t, site)
	noRunningPatrol(t, k)

	db := &paths.Paths{DB: filepath.Join(filepath.Dir(k.Root), "db")}
	if err := store.Migrate(t.Context(), db, t.TempDir(), "test"); err != nil {
		t.Fatal(err)
	}

	return k, markers
}

func TestJiraCmdSeedsHandedAuth(t *testing.T) {
	t.Parallel()

	const auth = "Basic aGFuZGVk"

	got := make(chan string, 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case got <- r.Header.Get("Authorization"):
		default:
		}

		_, _ = io.WriteString(w, `{"accountId":"me","displayName":"Me","emailAddress":"me@example.com"}`)
	}))
	t.Cleanup(site.Close)

	k, markers := migratedJiraCtx(t, site.URL)
	k.auth = auth

	if err := (&JiraMe{}).Run(k); err != nil {
		t.Fatal(err)
	}

	if a := <-got; a != auth {
		t.Errorf("Authorization = %q, want %q", a, auth)
	}

	for _, m := range markers {
		if _, err := os.Stat(m); err == nil {
			t.Errorf("a credential command ran: %s", m)
		}
	}
}

func TestJiraCmdBuildsClient(t *testing.T) {
	t.Parallel()

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"accountId":"me","displayName":"Me","emailAddress":"me@example.com"}`)
	}))
	t.Cleanup(site.Close)

	k, markers := migratedJiraCtx(t, site.URL)

	if err := (&JiraMe{}).Run(k); err != nil || k.app == nil || k.app.TaskTracker == nil {
		t.Fatalf("jira me did not build the client: %v", err)
	}

	for _, m := range markers {
		if _, err := os.Stat(m); err != nil {
			t.Errorf("credential command did not run: %v", err)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestIntakeRefusedInSession(t *testing.T) {
	t.Parallel()

	err := runAs(t, &app.App{Base: &app.Base{}}, "steward", "intake", "steward", "on")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "the page") {
		t.Fatalf("intake in a session: %v", err)
	}
}

func TestAreaClearRefusedInSession(t *testing.T) {
	t.Parallel()

	err := runAs(t, &app.App{Base: &app.Base{}}, "steward", "area", "clear", "keeper")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "the page") {
		t.Fatalf("area clear in a session: %v", err)
	}
}

func TestItemResumeRefusedInSession(t *testing.T) {
	t.Parallel()

	err := runAs(t, &app.App{Base: &app.Base{}}, "steward", "item", "resume", "4")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "the page") {
		t.Fatalf("item resume in a session: %v", err)
	}
}

func TestPartStopAndCloseRefusedInSession(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"part", "stop", "4"}, {"part", "close", "4"}} {
		err := runAs(t, &app.App{Base: &app.Base{}}, "steward", args...)

		var ee exitError
		if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "the page") {
			t.Fatalf("%v in a session: %v", args, err)
		}
	}
}

func TestTapRetryRefusedInSession(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"part", "retry", "4", "ship"}, {"review", "retry", "4", "post"}} {
		err := runAs(t, &app.App{Base: &app.Base{}}, "steward", args...)

		var ee exitError
		if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "the page") {
			t.Fatalf("%v in a session: %v", args, err)
		}
	}
}

// reviewedTwice brings issue 1 into work with a finished code round and two review rounds that found a blocker.
func reviewedTwice(t *testing.T, a *app.App) {
	t.Helper()

	ctx := t.Context()
	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}

	noErr(t, a.Tracker.PutGroom(ctx, 1, tracker.RoleLead, g))
	noErr(t, a.Tracker.SetState(ctx, 1, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	blocker := tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "x"}}}

	rounds := []struct {
		step, result string
		out          *tracker.Output
	}{
		{tracker.StepCode, tracker.ResDone, &tracker.Output{}},
		{tracker.StepReview, tracker.ResFindings, &blocker},
		{tracker.StepReview, tracker.ResFindings, &blocker},
	}

	for _, c := range rounds {
		st, err := a.Tracker.StartStep(ctx, 1, c.step, tracker.RoleReviewer, tracker.Tier{})
		noErr(t, err)

		_, err = a.Tracker.EndStep(ctx, st.ID, &tracker.End{Result: c.result, Output: *c.out})
		noErr(t, err)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func TestIssueDropDepRefusedInSession(t *testing.T) {
	a, _ := issueApp(t)
	ctx := t.Context()

	runIssue(t, a, "add", "dep")
	runIssue(t, a, "add", "waiter")

	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Deps: []int64{1},
		Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}

	noErr(t, a.Tracker.PutGroom(ctx, 2, tracker.RoleLead, g))
	noErr(t, a.Tracker.SetState(ctx, 1, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	t.Setenv(session.Env, "steward")

	err := runArgs(t, a, "issue", "drop-dep", "2", "1", "not", "needed")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("a session's drop-dep: %v", err)
	}

	if i, gerr := a.Tracker.Get(ctx, 2); gerr != nil || i.State != tracker.StateWaiting {
		t.Fatalf("the refused drop-dep changed the issue: %+v, %v", i, gerr)
	}

	t.Setenv(session.Env, "")
	noErr(t, runArgs(t, a, "issue", "drop-dep", "2", "1", "not", "needed"))

	i, err := a.Tracker.Get(ctx, 2)
	if err != nil || i.State != tracker.StateGroomed {
		t.Fatalf("the user's drop-dep left the issue %+v, %v", i, err)
	}
}

func TestIssueRetryRefusedAtTheSecondCap(t *testing.T) {
	a, _ := issueApp(t)
	ctx := t.Context()
	runIssue(t, a, "add", "x")

	a.Config = &config.YAML{Data: []byte("issues:\n  limits:\n    rounds_steward: 1\n    rounds_user: 2\n")}
	reviewedTwice(t, a)

	t.Setenv(session.Env, "steward")

	err := runArgs(t, a, "issue", "retry", "1", "review")

	var ee exitError
	if !errors.As(err, &ee) || ee.code != 2 || !strings.Contains(err.Error(), "reached 2 rounds") {
		t.Fatalf("a session's retry at the second cap: %v", err)
	}

	if step, _, _, rerr := a.Tracker.Retried(ctx, 1); rerr != nil || step != "" {
		t.Fatalf("the refused retry recorded %q, %v", step, rerr)
	}

	if err = runArgs(t, a, "issue", "retry", "1", "checks"); err != nil {
		t.Fatalf("a session's retry of checks: %v", err)
	}

	t.Setenv(session.Env, "")

	out := captureStdout(t, func() { err = runArgs(t, a, "issue", "retry", "1", "review") })
	if err != nil || !strings.Contains(out, "reruns review") {
		t.Fatalf("the user's own retry: %q %v", out, err)
	}
}

func stopInput(t *testing.T, input string) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	if _, err = w.WriteString(input); err != nil {
		t.Fatal(err)
	}

	_ = w.Close()

	old := os.Stdin
	os.Stdin = r

	t.Cleanup(func() { os.Stdin = old })
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	old := os.Stdout
	os.Stdout = w

	fn()

	os.Stdout = old
	_ = w.Close()

	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestAreaAsksPrintsApprovalWords(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	a, _ := issueApp(t)
	ctx, runs := t.Context(), &area.Runs{DB: a.DB, Now: time.Now}

	asked := func(title string) (item, ask int64) {
		item, err := a.Tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser,
			Title: title, Approvals: []tracker.Approval{{Bind: "before:code", By: tracker.ApproveUser}}})
		noErr(t, err)

		ask, err = runs.AddItemAsk(ctx, item, 0, &tracker.StepAsk{Text: title, Bind: "before:code"})
		noErr(t, err)
		noErr(t, runs.ArmBound(ctx, item, "before:code"))

		return item, ask
	}

	item, approval := asked("approval")
	_, other := asked("other")

	noErr(t, a.Tracker.OpenApproval(ctx, item, "before:code", 1, tracker.StepPlan, approval, ""))

	decision, err := runs.AddAsk(ctx, "keeper", 0, &area.Ask{Text: "columns?", Pick: "drop",
		Options: []area.AskOption{{Key: "keep", Label: "Keep them"}, {Key: "drop", Label: "Drop them"}}})
	noErr(t, err)

	list, err := runs.OpenAsks(ctx)
	noErr(t, err)

	out := captureStdout(t, func() {
		for i := range list {
			noErr(t, printAsk(ctx, a.Tracker, &list[i]))
		}
	})

	line := func(ask int64) string { return fmt.Sprintf("scripts/patrol area answer %d approve", ask) }
	if !strings.Contains(out, line(approval)) || strings.Contains(out, line(other)) {
		t.Errorf("area asks:\n%s", out)
	}

	for part, want := range map[string]int{"  keep  Keep them\n": 1, "  drop  Drop them  (": 1, " option KEY": 1,
		fmt.Sprintf("area answer %d option KEY", decision): 1} {
		if strings.Count(out, part) != want {
			t.Errorf("area asks holds %q %d times, want %d:\n%s", part, strings.Count(out, part), want, out)
		}
	}
}

// previewOf parses `preview ARGS` into the command.
func previewOf(t *testing.T, args ...string) (*PreviewServe, error) {
	t.Helper()

	var cli CLI

	k, err := newParser(&cli)
	if err != nil {
		t.Fatal(err)
	}

	kctx, _, err := parse(k, append([]string{"preview"}, args...))
	if kctx == nil {
		return nil, err
	}

	return &cli.Preview.Serve, nil
}

func TestPreviewTarget(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		addr string
		life time.Duration
		bad  bool
	}{
		{nil, "127.0.0.1:8001", 30 * time.Minute, false},
		{[]string{"--keep"}, "127.0.0.1:8001", 0, false},
		{[]string{"--for", "15m", "127.0.0.1:1"}, "127.0.0.1:1", 15 * time.Minute, false},
		{[]string{"--beside"}, "127.0.0.1:8003", 30 * time.Minute, false},
		{[]string{"--beside", "--dump", "d.json"}, "127.0.0.1:8036", 30 * time.Minute, false},
		{[]string{"--for", "soon"}, "", 0, true},
		{[]string{"--for"}, "", 0, true},
	} {
		s, err := previewOf(t, tc.args...)
		if tc.bad != (err != nil) {
			t.Errorf("%v: err %v", tc.args, err)

			continue
		}

		if tc.bad {
			continue
		}

		if addr, life := s.target("127.0.0.1:8000"); addr != tc.addr || life != tc.life {
			t.Errorf("%v: addr %s, life %v", tc.args, addr, life)
		}
	}
}

func TestPreviewHoldSlot(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		lock string
	}{
		{nil, "preview.lock"},
		{[]string{"--beside"}, "preview-beside.lock"},
		{[]string{"--beside", "--dump", "d.json"}, "preview-beside-dump.lock"},
	} {
		s, err := previewOf(t, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}

		work := filepath.Join(t.TempDir(), "_work")

		release, err := holdIn(t.Context(), work, s)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}

		locks, _ := filepath.Glob(filepath.Join(filepath.Dir(work), ".run", "steward", "*.lock"))

		release()

		if len(locks) != 1 || filepath.Base(locks[0]) != tc.lock {
			t.Errorf("%v: locks %v, want %s", tc.args, locks, tc.lock)
		}
	}
}

//nolint:paralleltest // replaces os.Stderr
func TestPreviewSaysWhyItEnded(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yml")

	if err := os.WriteFile(cfg, []byte("app: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	serve := &PreviewServe{For: 50 * time.Millisecond, Addr: "127.0.0.1:0"}

	var err error

	out := captureStderr(t, func() {
		err = serve.Run(&Ctx{Context: t.Context(), Root: dir, Parser: config.Load(cfg)})
	})

	if want := preview.PreviewEnded + "--for 50ms elapsed"; err != nil || !strings.Contains(out, want) {
		t.Errorf("run %v, stderr %q; want %q", err, out, want)
	}
}

func TestMainDumpPortPastLaneDumps(t *testing.T) {
	t.Parallel()

	if want := preview.DumpPreviewPort + preview.LanePreviewPorts; web.MainDumpPort != want {
		t.Errorf("MainDumpPort %d, want %d", web.MainDumpPort, want)
	}
}

func TestPreviewStopArgs(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"preview", "stop"}, {"preview", "stop", "--beside"}, {"preview", "stop", "--beside-dump"}} {
		if err := runArgs(t, nil, args...); !errors.Is(err, errNoConfig) {
			t.Errorf("%v: %v", args, err)
		}
	}

	if err := runArgs(t, nil, "preview", "stop", "x"); !errors.Is(err, errUsage) {
		t.Errorf("stop x: %v", err)
	}
}

func TestHoldMainPreviewLocks(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		args []string
		lock string
	}{
		{nil, "preview.lock"},
		{[]string{"--keep"}, "preview.lock"},
		{[]string{"--beside"}, "preview-beside.lock"},
		{[]string{"--keep", "--beside"}, "preview-beside.lock"},
		{[]string{"127.0.0.1:1"}, ""},
	} {
		dir := t.TempDir()
		cfg := filepath.Join(dir, "config.yml")
		body := "app:\n  paths:\n    repos: " + filepath.Join(dir, "repos") + "\n    db: " + filepath.Join(dir, "db") + "\n"

		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		s, err := previewOf(t, tc.args...)
		if err != nil {
			t.Fatal(err)
		}

		release, err := holdMainPreview(t.Context(), filepath.Join(dir, "root"), config.Load(cfg), s)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}

		for _, name := range []string{"preview.lock", "preview-beside.lock"} {
			if got, want := lockHeld(filepath.Join(dir, "root", ".run", "steward", name)), name == tc.lock; got != want {
				t.Errorf("%v: %s held %v, want %v", tc.args, name, got, want)
			}
		}

		release()
	}
}

func lockHeld(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return true
	}

	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

	return false
}

func sessionStartOut(t *testing.T, a *app.App) string {
	t.Helper()

	return captureStdout(t, func() {
		stopInput(t, `{}`)

		if err := runArgs(t, a, "hook", "session-start"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSessionStartWarnsOutsidePatrol(t *testing.T) {
	a := stewardApp(t, "")

	t.Setenv(launcherEnv, "")

	if out := sessionStartOut(t, a); !strings.Contains(out, "not started by patrol") ||
		!strings.Contains(out, "scripts/patrol claude") {
		t.Errorf("no warning: %q", out)
	}

	t.Setenv(launcherEnv, "1")

	if out := sessionStartOut(t, a); out != "" {
		t.Errorf("warned a patrol claude session: %q", out)
	}

	t.Setenv(launcherEnv, "")

	if err := a.Sessions.Put(t.Context(), &session.Session{Name: "chat-1", Kind: session.KindPlanner, State: session.StateEnded}); err != nil {
		t.Fatal(err)
	}

	t.Setenv(session.Env, "chat-1")

	if out := sessionStartOut(t, a); out != "" {
		t.Errorf("warned a patrol session: %q", out)
	}

	t.Setenv(session.Env, "purged-1")

	if out := sessionStartOut(t, a); out != "" {
		t.Errorf("warned a session without a row: %q", out)
	}
}

// openChat starts an open chat run of agent with the stored sketch flags and issue, and returns its id.
func openChat(t *testing.T, a *app.App, agent, sketch string, item int64) int64 {
	t.Helper()

	ctx := t.Context()
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	run, err := runs.Start(ctx, agent, area.KindChat, "head", nil)
	if err != nil {
		t.Fatal(err)
	}

	if sketch != "" {
		if err = runs.SetSketch(ctx, run.ID, sketch); err != nil {
			t.Fatal(err)
		}
	}

	if item != 0 {
		if err = runs.SetItem(ctx, run.ID, item); err != nil {
			t.Fatal(err)
		}
	}

	return run.ID
}

func TestStartConversationClearedChats(t *testing.T) { //nolint:paralleltest // swaps os.Stdout
	for _, tc := range []struct { //nolint:paralleltest // swaps os.Stdout
		name    string
		s       session.Session
		openRun bool
		agent   string
		sketch  string
		item    int64
		brief   bool
		want    string
		absent  string
	}{
		{name: "agent chat with a brief", s: session.Session{Name: "chat-agent-keeper", Kind: session.KindChat}, openRun: true,
			brief: true, want: "Then read _work/team/keeper/files/chat-brief-%d.md"},
		{name: "agent chat without a brief", s: session.Session{Name: "chat-agent-keeper", Kind: session.KindChat}, openRun: true,
			want: "Run `/agent-chat keeper` before anything else.", absent: "chat-brief"},
		{name: "agent chat", s: session.Session{Name: "chat-agent-keeper", Kind: session.KindChat, Browser: true}, openRun: true,
			want: "Run `/agent-chat keeper _work/team/keeper/runs/chat-%d` before anything else."},
		{name: "designer sketch", s: session.Session{Name: "chat-agent-designer", Kind: session.KindChat, Browser: true}, openRun: true,
			agent: "designer", sketch: " --sketch _work/issues/lanes/s7 http://localhost:5173",
			want: "Run `/agent-chat designer _work/team/designer/runs/chat-%d --sketch _work/issues/lanes/s7 http://localhost:5173` before anything else."},
		{name: "designer issue sketch", s: session.Session{Name: "chat-agent-designer", Kind: session.KindChat, Browser: true}, openRun: true,
			agent: "designer", sketch: " --sketch _work/issues/lanes/i7 http://localhost:5174 --issue 7", item: 7,
			want: "Run `/agent-chat designer _work/team/designer/runs/chat-%d --sketch _work/issues/lanes/i7 http://localhost:5174 --issue 7` before anything else."},
		{name: "agent chat without browser", s: session.Session{Name: "chat-agent-keeper", Kind: session.KindChat}, openRun: true,
			want: "Run `/agent-chat keeper` before anything else."},
		{name: "agent chat without open run", s: session.Session{Name: "chat-agent-keeper", Kind: session.KindChat, Browser: true},
			want: "Run `/agent-chat keeper` before anything else."},
		{name: "research chat", s: session.Session{Name: "chat-DEMO-1", Kind: session.KindChat, Task: "DEMO-1"},
			want: "Run `/task-chat DEMO-1` before anything else."},
		{name: "plain chat", s: session.Session{Name: "chat-a", Kind: session.KindChat}, absent: "Context was cleared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			a := stewardApp(t, "")
			s := tc.s
			s.State = session.StateRunning

			if err := a.Sessions.Put(ctx, &s); err != nil {
				t.Fatal(err)
			}

			want := tc.want

			if tc.openRun {
				id := openChat(t, a, cmp.Or(tc.agent, "keeper"), tc.sketch, tc.item)
				want = strings.Replace(want, "%d", strconv.FormatInt(id, 10), 1)

				if tc.brief {
					writeFiles(t, map[string]string{filepath.Join(a.Paths.Root, sandboxset.ChatBrief("keeper", id)): "brief"})
				}
			}

			out := captureStdout(t, func() {
				if err := startConversation(ctx, a, s.Name, &s, &hookInput{Source: sourceClear}); err != nil {
					t.Fatal(err)
				}
			})

			if tc.absent != "" && strings.Contains(out, tc.absent) {
				t.Errorf("printed %q: %q", tc.absent, out)
			}

			if want == "" {
				return
			}

			if !strings.Contains(out, "Context was cleared") || !strings.Contains(out, want) {
				t.Errorf("out %q lacks %q", out, want)
			}
		})
	}
}

func TestStaleGate(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir := t.TempDir()

	git := func(args ...string) string {
		t.Helper()

		out, err := proc.Git(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}

		return strings.TrimSpace(out)
	}

	commit := func(name string) {
		t.Helper()

		if err := os.MkdirAll(filepath.Join(dir, "app"), 0o750); err != nil {
			t.Fatal(err)
		}

		writeFiles(t, map[string]string{filepath.Join(dir, name): name})
		git("add", ".")
		git("commit", "-m", name)
	}

	git("init", "-q")
	commit("app/a.go")

	rev := git("rev-parse", "HEAD")

	commit("app/b.go")

	if got := staleGate(ctx, []string{"issue"}, "s1", dir, rev, false); !strings.Contains(got, "1 commit behind under app/") {
		t.Fatalf("behind build in a session: %q", got)
	}

	for _, name := range []string{"hook", "run", "version"} {
		if got := staleGate(ctx, []string{name}, "s1", dir, rev, false); got != "" {
			t.Fatalf("%s warned: %q", name, got)
		}
	}

	if got := staleGate(ctx, []string{"issue"}, "item:1:coder:1", dir, rev, false); got != "" {
		t.Fatalf("an item step warned: %q", got)
	}

	if got := staleGate(ctx, []string{"issue"}, "", dir, rev, false); got != "" {
		t.Fatalf("warned outside a session: %q", got)
	}

	if got := staleGate(ctx, nil, "s1", dir, rev, false); got != "" {
		t.Fatalf("warned without args: %q", got)
	}
}

func TestClaudeArgs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, ".claude")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	body := `{"sandbox":{"excludedCommands":["kubectl *"]}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := claudeArgs(root, []string{"--resume", "x"})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"claude", "--settings", got[2], "--resume", "x"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %q", got)
	}

	if !strings.Contains(got[2], "kubectl *") {
		t.Errorf("settings = %s", got[2])
	}
}

func TestClaudeCmdRefused(t *testing.T) {
	t.Setenv(session.Env, "chat-1")

	var ec exitError
	if err := claudeCmd(t.TempDir(), "", nil); !errors.As(err, &ec) || ec.code != 2 {
		t.Errorf("err = %v", err)
	}
}

func TestProfileConfigDir(t *testing.T) {
	t.Parallel()

	home, _ := os.UserHomeDir()
	both := "claude:\n  profiles:\n    patrol: {config_dir: ~/.claude-p}\n    work: {config_dir: /w}\n    extra: {config_dir: /x}\n"

	for _, c := range []struct {
		yml, profile, want string
		refused            bool
	}{
		{both, session.RoutePatrol, filepath.Join(home, ".claude-p"), false},
		{both, session.RouteWork, "/w", false},
		{both, "extra", "/x", false},
		{both, "stray", "", true},
		{"{}\n", session.RoutePatrol, "", false},
		{"{}\n", session.RouteWork, "", false},
	} {
		got, err := profileConfigDir(func() (*config.YAML, error) { return config.Bytes([]byte(c.yml)) }, c.profile)
		if (err != nil) != c.refused || got != c.want {
			t.Errorf("%q %s: %q, %v", c.yml, c.profile, got, err)
		}
	}
}

func TestMakeFromPartStep(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "x")
	a.Gate = &gate.Config{MakeAfterReview: []string{"e2e"}}
	ctx := t.Context()

	wt, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	other := t.TempDir()

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: wt, State: session.StateRunning},
		session.Session{Name: "item:5:reviewer:2", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: wt, State: session.StateRunning},
		session.Session{Name: "item:6:coder:1", Kind: session.KindStep, Cwd: a.Paths.Root, State: session.StateRunning})

	refused := func(name string, args ...string) {
		t.Helper()

		var ec exitError
		if _, _, err := makeWorktree(ctx, a, caller{session: name, dir: wt}, args); !errors.As(err, &ec) || ec.code != exitUsage {
			t.Errorf("%s make %v: err = %v, want a usage refusal", name, args, err)
		}
	}

	ran := func(name string, args ...string) {
		t.Helper()

		if w, rest, err := makeWorktree(ctx, a, caller{session: name, dir: wt}, args); err != nil || w != wt || len(rest) != 1 {
			t.Errorf("%s make %v: %q %v %v, want its worktree", name, args, w, rest, err)
		}
	}

	ran("item:5:coder:1", "vendor")
	ran("item:5:reviewer:2", "vendor")
	refused("item:5:reviewer:2", wt, "vendor")
	refused("item:5:coder:1", wt, "vendor")
	refused("item:5:reviewer:2", other, "vendor")
	refused("item:5:coder:1", "e2e")
	refused("item:6:coder:1", "vendor")

	var ec exitError
	if err := (&MakeCmd{Args: []string{"vendor"}, Checks: 5}).Run(&Ctx{as: &caller{session: "item:5:coder:1"}}); !errors.As(err, &ec) ||
		ec.code != exitUsage {
		t.Errorf("--checks from a session: err = %v, want a usage refusal", err)
	}
}

// hangingDiff is t's context with a diff that sleeps past any test.
func hangingDiff(t *testing.T) context.Context {
	t.Helper()

	return testkit.FakeBin(t.Context(), t, "diff", "#!/bin/sh\nexec sleep 30\n")
}

func TestCopyDiffHangTimesOut(t *testing.T) {
	t.Parallel()

	start := time.Now()

	if err := copyDiff(hangingDiff(t), gate.DefaultConfig(), t.TempDir(), t.TempDir(), 200*time.Millisecond, time.Time{}, false); err == nil {
		t.Error("err = nil, want timeout")
	}

	if time.Since(start) > 10*time.Second {
		t.Errorf("copyDiff took %s", time.Since(start))
	}
}

func writeTestFile(t *testing.T, p, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCopyDiffSkipsIgnoredAndCaps(t *testing.T) {
	t.Parallel()

	s, w := t.TempDir(), t.TempDir()

	if out, err := exec.CommandContext(t.Context(), "git", "-C", w, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	write := func(root, rel, body string) { writeTestFile(t, filepath.Join(root, rel), body) }

	write(w, ".gitignore", "/.runtime\n")
	write(s, ".gitignore", "/.runtime\n")
	write(w, ".runtime/cache.json", "old")
	write(s, ".runtime/cache.json", "new")
	write(s, ".runtime/fresh.json", "new")
	write(w, "src/a.php", "old")
	write(s, "src/a.php", "new")

	var buf strings.Builder
	if err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, time.Time{}, false); err != nil {
		t.Fatal(err)
	}

	got := buf.String()
	if strings.Contains(got, ".runtime") || !strings.Contains(got, "src/a.php") {
		t.Errorf("listing = %q", got)
	}

	write(w, "many/keep.txt", "x")

	for i := range copyDiffMaxLines + 5 {
		write(s, fmt.Sprintf("many/f%03d.txt", i), "x")
	}

	buf.Reset()

	if err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, time.Time{}, false); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if want := copyDiffMaxLines + 2; len(lines) != want || lines[len(lines)-1] != "… and 7 more" {
		t.Errorf("%d lines, last %q", len(lines), lines[len(lines)-1])
	}
}

func gitIn(t *testing.T, w string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", w}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestCopyDiffFixes(t *testing.T) {
	t.Parallel()

	s, w := t.TempDir(), t.TempDir()

	gitIn(t, w, "init", "-q")

	for _, rel := range []string{"src/a.php", "src/b.php", "Makefile", "x.mk", ".claude/y", ".runtime/z"} {
		writeTestFile(t, filepath.Join(w, rel), "old")
		writeTestFile(t, filepath.Join(s, rel), "new")
	}

	for _, root := range []string{w, s} {
		writeTestFile(t, filepath.Join(root, ".gitignore"), "/.runtime\n")
	}

	writeTestFile(t, filepath.Join(s, "src", "only.php"), "new")
	gitIn(t, w, "add", "-A")

	since := time.Now().Add(time.Hour)
	late := since.Add(time.Minute)

	if err := os.Chtimes(filepath.Join(w, "src", "b.php"), late, late); err != nil {
		t.Fatal(err)
	}

	var buf strings.Builder
	if err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, since, false); err != nil {
		t.Fatal(err)
	}

	for rel, want := range map[string]string{
		"src/a.php": "new", "src/b.php": "old", "Makefile": "old", "x.mk": "old", ".claude/y": "old", ".runtime/z": "old",
	} {
		if b, _ := os.ReadFile(filepath.Join(w, filepath.FromSlash(rel))); string(b) != want {
			t.Errorf("%s = %q, want %q", rel, b, want)
		}
	}

	if _, err := os.Stat(filepath.Join(w, "src", "only.php")); !os.IsNotExist(err) {
		t.Errorf("only-in-copy file written: %v", err)
	}

	checkFixListing(t, buf.String())
}

func TestCopyFixesSkipsSymlinkedParent(t *testing.T) {
	t.Parallel()

	for _, side := range []string{"w", "s"} {
		t.Run(side, func(t *testing.T) {
			t.Parallel()

			s, w, outside := t.TempDir(), t.TempDir(), t.TempDir()

			gitIn(t, w, "init", "-q")
			writeTestFile(t, filepath.Join(w, "d", "f"), "old")
			writeTestFile(t, filepath.Join(s, "d", "f"), "new")
			gitIn(t, w, "add", "-A")

			writeTestFile(t, filepath.Join(outside, "f"), "outside")

			link := filepath.Join(w, "d")
			if side == "s" {
				link = filepath.Join(s, "d")
			}

			if err := os.RemoveAll(link); err != nil {
				t.Fatal(err)
			}

			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}

			out := []byte("Files " + s + "/d/f and " + w + "/d/f differ\n")

			copied, err := copyFixes(t.Context(), gate.DefaultConfig(), s, w, out, time.Now().Add(time.Hour))
			if err != nil || len(copied) != 0 {
				t.Fatalf("copied = %v, err = %v", copied, err)
			}

			if b, _ := os.ReadFile(filepath.Join(outside, "f")); string(b) != "outside" {
				t.Errorf("file outside the worktree = %q", b)
			}

			if side == "s" {
				if b, _ := os.ReadFile(filepath.Join(w, "d", "f")); string(b) != "old" {
					t.Errorf("w/d/f = %q, want it untouched", b)
				}
			}
		})
	}
}

func checkFixListing(t *testing.T, out string) {
	t.Helper()

	head, listing, _ := strings.Cut(out, "changes are not copied back")
	if !strings.Contains(head, "copied back from the copy:\nsrc/a.php\n") || strings.Contains(head, "src/b.php") {
		t.Errorf("copied list = %q", head)
	}

	for _, rel := range []string{"src/b.php", "Makefile", "x.mk", ".claude/y", "only.php"} {
		if !strings.Contains(listing, rel) {
			t.Errorf("%s missing from the not-copied listing %q", rel, listing)
		}
	}

	if strings.Contains(listing, "src/a.php") || strings.Contains(listing, ".runtime") {
		t.Errorf("listing = %q", listing)
	}
}

func TestCopyDiffCheckFails(t *testing.T) {
	t.Parallel()

	s, w := t.TempDir(), t.TempDir()

	gitIn(t, w, "init", "-q")

	for _, rel := range []string{"src/a.php", "src/b.php", "Makefile", ".claude/y", ".runtime/z", "untracked.txt"} {
		writeTestFile(t, filepath.Join(w, rel), "old")
		writeTestFile(t, filepath.Join(s, rel), "new")
	}

	for _, root := range []string{w, s} {
		writeTestFile(t, filepath.Join(root, ".gitignore"), "/.runtime\n")
	}

	gitIn(t, w, "add", "--", ".gitignore", "src", "Makefile", ".claude")

	since := time.Now().Add(time.Hour)

	var buf strings.Builder

	err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, since, true)
	if !errors.Is(err, errFixesInCheck) || !strings.HasSuffix(err.Error(), ": src/a.php, src/b.php") {
		t.Errorf("err = %v, want errFixesInCheck naming both files", err)
	}

	for _, rel := range []string{"src/a.php", "src/b.php"} {
		if b, _ := os.ReadFile(filepath.Join(w, filepath.FromSlash(rel))); string(b) != "old" {
			t.Errorf("%s = %q, want it untouched", rel, b)
		}

		writeTestFile(t, filepath.Join(s, rel), "old")
	}

	if err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, since, true); err != nil {
		t.Errorf("protected, untracked and ignored paths alone: err = %v", err)
	}
}

func TestOutputsBackCheck(t *testing.T) {
	t.Parallel()

	s, w := t.TempDir(), t.TempDir()
	tracked := []string{"composer.lock", "go.mod", "go.sum"}
	module := filepath.Join("node_modules", "m", "index.js")

	gitIn(t, w, "init", "-q")

	for _, rel := range tracked {
		writeTestFile(t, filepath.Join(w, rel), "old")
		writeTestFile(t, filepath.Join(s, rel), "new")
	}

	for _, root := range []string{w, s} {
		writeTestFile(t, filepath.Join(root, ".gitignore"), "node_modules/\n")
	}

	gitIn(t, w, "add", "-A")
	writeTestFile(t, filepath.Join(s, module), "dep")

	outputs := append([]string{"node_modules", "absent"}, tracked...)

	if err := outputsBack(t.Context(), s, w, outputs, false, true); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(filepath.Join(w, module)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a failed run copied node_modules: %v", err)
	}

	if err := outputsBack(t.Context(), s, w, outputs, true, true); err != nil {
		t.Fatal(err)
	}

	if b, _ := os.ReadFile(filepath.Join(w, module)); string(b) != "dep" {
		t.Errorf("ignored output = %q, want it copied back", b)
	}

	checkUntouched(t, w, tracked)

	var buf strings.Builder

	err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, time.Time{}, true)
	if !errors.Is(err, errFixesInCheck) || !strings.HasSuffix(err.Error(), ": composer.lock, go.mod, go.sum") {
		t.Errorf("err = %v, want errFixesInCheck naming the tracked outputs", err)
	}
}

func checkUntouched(t *testing.T, w string, files []string) {
	t.Helper()

	for _, rel := range files {
		if b, _ := os.ReadFile(filepath.Join(w, rel)); string(b) != "old" {
			t.Errorf("%s = %q, want it untouched", rel, b)
		}
	}
}

func TestCopyDiffNoFixes(t *testing.T) {
	t.Parallel()

	s, w := t.TempDir(), t.TempDir()

	gitIn(t, w, "init", "-q")
	writeTestFile(t, filepath.Join(w, "a.php"), "old")
	writeTestFile(t, filepath.Join(s, "a.php"), "new")
	gitIn(t, w, "add", "-A")

	var buf strings.Builder
	if err := copyDiffTo(t.Context(), gate.DefaultConfig(), &buf, s, w, time.Minute, time.Time{}, false); err != nil {
		t.Fatal(err)
	}

	if b, _ := os.ReadFile(filepath.Join(w, "a.php")); string(b) != "old" {
		t.Errorf("a.php = %q, want it untouched", b)
	}

	if got := buf.String(); strings.Contains(got, "copied back from") || !strings.Contains(got, "a.php") {
		t.Errorf("listing = %q", got)
	}
}

func TestCopyDiffCancelNotTimeout(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(hangingDiff(t))
	time.AfterFunc(100*time.Millisecond, cancel)

	err := copyDiff(ctx, gate.DefaultConfig(), t.TempDir(), t.TempDir(), time.Minute, time.Time{}, false)
	if err == nil || errors.Is(err, errCopyDiffTimeout) || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestCopyDiffParentDeadlineNotTimeout(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(hangingDiff(t), 100*time.Millisecond)
	defer cancel()

	err := copyDiff(ctx, gate.DefaultConfig(), t.TempDir(), t.TempDir(), time.Minute, time.Time{}, false)
	if err == nil || errors.Is(err, errCopyDiffTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

func TestMakeInCopySweepsStale(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "shared", "make")
	stale := filepath.Join(dir, "stale")

	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}

	keep := 6 * time.Hour

	past := time.Now().Add(-2 * keep)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}

	_ = makeInCopy(t.Context(), caller{}, t.TempDir(), t.TempDir(), "nothing", nil, nil, dir, keep, nil, nil, false, nil, nil, nil, "", nil, makeWaits{gate: gate.DefaultConfig()}, false)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale copy kept: %v", err)
	}
}

func cacheWorktree(t *testing.T) string {
	t.Helper()

	w := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "-C", w, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	putFile(t, filepath.Join(w, ".gitignore"), ".runtime/\n")

	return w
}

func putFile(t *testing.T, path, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fileText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "<missing>"
	}

	return string(data)
}

func TestMoveCaches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		setup  func(t *testing.T, s, w string)
		caches []string
		want   string
	}{
		{"moved", func(t *testing.T, s, w string) {
			t.Helper()
			putFile(t, filepath.Join(s, ".runtime", "c"), "new")
			putFile(t, filepath.Join(w, ".runtime", "c"), "old")
		}, []string{".runtime"}, "new"},
		{"worktree lacks the directory", func(t *testing.T, s, _ string) {
			t.Helper()
			putFile(t, filepath.Join(s, ".runtime", "c"), "new")
		}, []string{".runtime"}, "new"},
		{"copy lacks the path", func(t *testing.T, _, w string) {
			t.Helper()
			putFile(t, filepath.Join(w, ".runtime", "c"), "old")
		}, []string{".runtime"}, "old"},
		{"git does not ignore it", func(t *testing.T, s, w string) {
			t.Helper()
			putFile(t, filepath.Join(s, "build", "c"), "new")
			putFile(t, filepath.Join(w, "build", "c"), "old")
		}, []string{"build"}, "old"},
		{"symlink in the copy", func(t *testing.T, s, w string) {
			t.Helper()
			putFile(t, filepath.Join(s, "elsewhere", "c"), "new")
			putFile(t, filepath.Join(w, ".runtime", "c"), "old")

			if err := os.Symlink(filepath.Join(s, "elsewhere"), filepath.Join(s, ".runtime")); err != nil {
				t.Fatal(err)
			}
		}, []string{".runtime"}, "old"},
		{"symlink inside the cache", func(t *testing.T, s, w string) {
			t.Helper()
			putFile(t, filepath.Join(s, ".runtime", "c"), "new")
			putFile(t, filepath.Join(w, ".runtime", "c"), "old")

			if err := os.Symlink("/etc", filepath.Join(s, ".runtime", "l")); err != nil {
				t.Fatal(err)
			}
		}, []string{".runtime"}, "old"},
		{"make file inside the cache", func(t *testing.T, s, w string) {
			t.Helper()
			putFile(t, filepath.Join(s, ".runtime", "c"), "new")
			putFile(t, filepath.Join(s, ".runtime", "x.mk"), "all:\n")
			putFile(t, filepath.Join(w, ".runtime", "c"), "old")
		}, []string{".runtime"}, "old"},
		{"nested path without its parent in the worktree", func(t *testing.T, s, _ string) {
			t.Helper()
			putFile(t, filepath.Join(s, ".runtime", "sub", "c"), "new")
		}, []string{".runtime/sub"}, "new"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s, w := t.TempDir(), cacheWorktree(t)
			tc.setup(t, s, w)

			path := filepath.Join(w, tc.caches[0], "c")

			moveCaches(t.Context(), s, w, tc.caches)

			if got := fileText(path); got != tc.want {
				t.Errorf("%s = %q, want %q", path, got, tc.want)
			}
		})
	}
}

func TestReachedExit(t *testing.T) {
	t.Parallel()

	failed := exec.CommandContext(t.Context(), "sh", "-c", "exit 3").Run()
	killed := exec.CommandContext(t.Context(), "sh", "-c", "kill -9 $$").Run()
	cancelled, cancel := context.WithCancel(t.Context())

	cancel()

	for _, tc := range []struct {
		name string
		ctx  context.Context //nolint:containedctx // table input
		err  error
		want bool
	}{
		{"success", t.Context(), nil, true},
		{"failed target", t.Context(), fmt.Errorf("make: %w", failed), true},
		{"killed by a signal", t.Context(), fmt.Errorf("make: %w", killed), false},
		{"cancelled", cancelled, nil, false},
		{"not started", t.Context(), errBoom, false},
	} {
		if got := reachedExit(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

const cacheMakefile = "ok:\n" +
	"\t@mkdir -p .runtime && if [ -f .runtime/c ]; then cp .runtime/c .runtime/seen; echo second > .runtime/c; " +
	"else echo first > .runtime/c; fi\n" +
	"bad:\n" +
	"\t@mkdir -p .runtime && echo bad > .runtime/c && exit 3\n"

func TestMakeInCopyReusesCache(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the copy is an APFS clone")
	}

	w, dir := cacheWorktree(t), filepath.Join(t.TempDir(), "shared", "make")
	putFile(t, filepath.Join(w, "Makefile"), cacheMakefile)

	run := func(target string) error {
		t.Helper()

		return makeInCopy(t.Context(), caller{}, w, w, target, nil, nil, dir, 6*time.Hour, nil, []string{".runtime"}, false, nil, nil, nil, "",
			nil, makeWaits{gate: gate.DefaultConfig()}, false)
	}

	if err := run("ok"); err != nil {
		t.Fatal(err)
	}

	if got := fileText(filepath.Join(w, ".runtime", "c")); got != "first\n" {
		t.Fatalf("after the first run: %q", got)
	}

	if err := run("ok"); err != nil {
		t.Fatal(err)
	}

	if got := fileText(filepath.Join(w, ".runtime", "seen")); got != "first\n" {
		t.Errorf("the second snapshot started with %q", got)
	}

	if err := run("bad"); err == nil {
		t.Fatal("bad target succeeded")
	}

	if got := fileText(filepath.Join(w, ".runtime", "c")); got != "bad\n" {
		t.Errorf("after a failed target: %q", got)
	}
}

func TestCopyOutputs(t *testing.T) {
	t.Parallel()

	s, w := t.TempDir(), t.TempDir()

	for _, f := range []struct{ dir, name, body string }{
		{s, "go.sum", "new"}, {s, "vendor/a/b.go", "pkg"}, {w, "go.sum", "old"}, {w, "vendor/stale.go", "x"}, {w, "keep.go", "k"},
	} {
		p := filepath.Join(f.dir, f.name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(f.body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := copyOutputs(s, w, []string{"go.mod", "go.sum", "vendor"}); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{"go.sum": "new", "vendor/a/b.go": "pkg", "keep.go": "k"} {
		if got, err := os.ReadFile(filepath.Join(w, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q %v, want %q", name, got, err, want)
		}
	}

	for _, gone := range []string{"vendor/stale.go", "go.mod"} {
		if _, err := os.Stat(filepath.Join(w, gone)); !os.IsNotExist(err) {
			t.Errorf("%s present: %v", gone, err)
		}
	}
}

func putSessions(t *testing.T, m *session.Sessions, list ...session.Session) {
	t.Helper()

	for i := range list {
		if err := m.Put(t.Context(), &list[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSayJournalsOnceOnTheTask(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, nil)

	putSessions(t, a.Sessions,
		session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning},
		session.Session{Name: "DEMO-1:sh", Kind: session.KindStep, Task: "DEMO-1", State: session.StateRunning},
		session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning})

	if err := runAs(t, a, "DEMO-1", "say", "DEMO-1:sh", "go\non "+strings.Repeat("я", 300)); err != nil {
		t.Fatal(err)
	}

	if err := runAs(t, a, "chat-a", "say", "DEMO-1", "hello"); err != nil {
		t.Fatal(err)
	}

	got, err := a.Tasks.Journal(ctx, "DEMO-1", 10)
	if err != nil {
		t.Fatal(err)
	}

	lines := make([]string, 0, len(got))

	for _, e := range got {
		if e.Kind == "mail" {
			lines = append(lines, e.Kind+" "+e.Who+": "+e.Text)
		}
	}

	want := []string{
		"mail planner: to DEMO-1:sh: go\non " + strings.Repeat("я", 300),
		"mail chat: to DEMO-1: hello",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("journal %q, want %q", lines, want)
	}
}

// The user's say to a task's planner is a note: one comment and one say. Others' says and the user's say to any other session
// journal no comment.
func TestSayNoteToHQ(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")

	putSessions(t, a.Sessions,
		session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateEnded},
		session.Session{Name: "DEMO-1:sh", Kind: session.KindStep, Task: "DEMO-1", State: session.StateRunning},
		session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning})

	count := func(kind string) int {
		t.Helper()

		var n int
		if err := a.DB.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE task = 'DEMO-1' AND kind = ?`, kind).Scan(&n); err != nil {
			t.Fatal(err)
		}

		return n
	}

	if err := runAs(t, a, "", "say", "DEMO-1", "what is the status?"); err != nil {
		t.Fatal(err)
	}

	if count("comment") != 1 || count("say") != 1 {
		t.Fatalf("user note: %d comments, %d says", count("comment"), count("say"))
	}

	if err := runAs(t, a, "", "say", "DEMO-1:sh", "go"); err != nil {
		t.Fatal(err)
	}

	if err := runAs(t, a, "chat-a", "say", "DEMO-1", "hello"); err != nil {
		t.Fatal(err)
	}

	if count("comment") != 1 || count("say") != 3 {
		t.Errorf("other says: %d comments, %d says", count("comment"), count("say"))
	}
}

func TestSayRefusesDeputy(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")

	putSessions(t, a.Sessions,
		session.Session{Name: "ask:guard:1", Kind: session.KindStep, State: session.StateRunning, Caller: tracker.AuthorDeputy},
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning})

	for _, from := range []string{"item:5:coder:1", ""} {
		for _, to := range []string{"deputy", "ask:guard:1"} {
			wantUsage(t, from+" to "+to, runAs(t, a, from, "say", to, "approve it"))
		}
	}

	var n int
	if err := a.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d messages stored, %v; want none", n, err)
	}
}

// chatApp is task DEMO-1 with an ended planner, its research chat running and a plain chat.
func chatApp(t *testing.T, browser bool) *app.App {
	t.Helper()

	a := stewardApp(t, "DEMO-1")

	putSessions(t, a.Sessions,
		session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateEnded, StartedAt: 1},
		session.Session{Name: "chat-DEMO-1", Kind: session.KindChat, Task: "DEMO-1", State: session.StateRunning, StartedAt: 100, Browser: browser},
		session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning})

	return a
}

// taskEvents is the kinds of the task's journal beyond the sessions' own rows.
func taskEvents(t *testing.T, a *app.App, key string) []string {
	t.Helper()

	events, err := a.Tasks.Journal(t.Context(), key, 20)
	if err != nil {
		t.Fatal(err)
	}

	var kinds []string

	for _, e := range events {
		if !strings.HasPrefix(e.Kind, "session.") {
			kinds = append(kinds, e.Kind)
		}
	}

	return kinds
}

func wantUsage(t *testing.T, what string, err error) {
	t.Helper()

	var ec exitError
	if !errors.Is(err, errUsage) && (!errors.As(err, &ec) || ec.code != exitUsage) {
		t.Errorf("%s: %v, want a usage error", what, err)
	}
}

func TestChatDoneOnlyFromItsChat(t *testing.T) {
	t.Parallel()

	a := chatApp(t, false)
	ctx := t.Context()

	plan := filepath.Join(a.Paths.Work, "tasks", "DEMO-1", "chat-result.md")
	writeFiles(t, map[string]string{plan: "the plan"})

	for _, from := range []string{"", "DEMO-1", "chat-gone"} {
		wantUsage(t, "chat done from "+from, runAs(t, a, from, "chat", "done", "-f", plan))
	}

	const research = "chat-DEMO-1"

	wantUsage(t, "research chat without -f", runAs(t, a, research, "chat", "done"))
	wantUsage(t, "research chat with another KEY", runAs(t, a, research, "chat", "done", "DEMO-2", "-f", plan))
	wantUsage(t, "chat research without a report", runAs(t, a, research, "chat", "research", "some-slug"))

	wantUsage(t, "plain chat with -f", runAs(t, a, "chat-a", "chat", "done", "-f", plan))

	if pending, err := a.Sessions.Pending(ctx, "DEMO-1"); err != nil || len(pending) != 0 {
		t.Errorf("a refused call stored %+v, %v", pending, err)
	}

	if kinds := taskEvents(t, a, "DEMO-1"); len(kinds) != 0 {
		t.Errorf("a refused call journaled %v", kinds)
	}
}

func TestChatResearchKeepsConversation(t *testing.T) {
	t.Parallel()

	a := chatApp(t, false)
	writeFiles(t, map[string]string{filepath.Join(a.Paths.Work, "tasks", "research", "queue-lag", "report.md"): "# Lag"})

	for chat, title := range map[string]string{"chat-a": "research: queue-lag", "chat-DEMO-1": ""} {
		if err := a.Sessions.Set(t.Context(), chat, map[string]any{"claude_id": "conv-" + chat}); err != nil {
			t.Fatal(err)
		}

		if err := runAs(t, a, chat, "chat", "research", "queue-lag"); err != nil {
			t.Fatal(err)
		}

		var kept string
		if err := a.DB.QueryRowContext(t.Context(), `SELECT claude_id FROM report_chat WHERE slug = 'queue-lag'`).Scan(&kept); err != nil {
			t.Fatal(err)
		}

		s, err := a.Sessions.Get(t.Context(), chat)
		if err != nil || s.Title != title || kept != "conv-"+chat {
			t.Errorf("%s: title %q, kept %q, %v; want title %q", chat, s.Title, kept, err, title)
		}
	}
}

// handOverOf runs the hand-over of c from the chat, never Run, whose closer spawns a detached patrol.
func handOverOf(t *testing.T, a *app.App, c *ChatDone, chat string) {
	t.Helper()

	s, err := a.Sessions.Get(t.Context(), chat)
	if err != nil || s == nil {
		t.Fatalf("session %s: %v, %v", chat, s, err)
	}

	closeChat, err := c.handOver(&Ctx{Context: t.Context(), app: a, acts: storeActs(a)}, a, s)
	if err != nil || closeChat == nil {
		t.Fatalf("hand-over from %s: %v", chat, err)
	}
}

// storeActs stands in for patrol's executor: it stores each answer on the chat's open run and carries out nothing.
func storeActs(a *app.App) func(context.Context, *patrol.ActRequest) (patrol.ActReply, error) {
	return func(ctx context.Context, r *patrol.ActRequest) (patrol.ActReply, error) {
		agent, _ := session.AgentChatOf(r.Session)
		runs := &area.Runs{DB: a.DB, Now: time.Now}

		run, err := openChatRun(ctx, runs, agent)
		if err != nil {
			return patrol.ActReply{}, err
		}

		var out area.Output
		if jerr := json.Unmarshal(r.Answer, &out); jerr != nil {
			return patrol.ActReply{}, jerr
		}

		return patrol.ActReply{Run: run.ID, Taken: true}, runs.Accumulate(ctx, run.ID, &out, &area.Outcome{})
	}
}

func TestChatDoneHandsResearchChatToTask(t *testing.T) {
	t.Parallel()

	a := chatApp(t, false)

	plan := filepath.Join(a.Paths.Work, "tasks", "DEMO-1", "chat-result.md")
	writeFiles(t, map[string]string{plan: "the plan"})
	handOverOf(t, a, &ChatDone{File: plan}, "chat-DEMO-1")

	var results, written int

	err := a.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery
		WHERE recipient = 'DEMO-1' AND sender = 'chat-DEMO-1' AND kind = 'message' AND task = 'DEMO-1' AND body = 'the plan'`).Scan(&results)
	if err != nil || results != 1 {
		t.Errorf("result deliveries %d, %v", results, err)
	}

	err = a.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE kind = 'chat.result'`).Scan(&written)
	if err != nil || written != 0 {
		t.Errorf("chat.result events %d, %v", written, err)
	}

	if pending, err := a.Sessions.Pending(t.Context(), "DEMO-1"); err != nil || len(pending) != 1 {
		t.Errorf("left %+v for the planner, %v", pending, err)
	}
}

func TestChatDonePlainChat(t *testing.T) {
	t.Parallel()

	const repo = "team/core"

	a := chatApp(t, false)
	instructApp(t, a, repo)

	held, err := a.Instructions.Add(t.Context(), "tidy", "", tasksfeature.TargetRequest, []string{repo}, "user", false)
	if err == nil {
		err = a.Instructions.StartRequest(t.Context(), held, "chat-a")
	}

	if err != nil {
		t.Fatal(err)
	}

	writeFiles(t, map[string]string{filepath.Join(a.Paths.Work, "tasks", "DEMO-1", "notes-origin.md"): "origin"})
	handOverOf(t, a, &ChatDone{Key: "DEMO-1"}, "chat-a")
	wantCommitted(t, a, "tasks/DEMO-1/notes-origin.md")

	if x, xerr := a.Instructions.Get(t.Context(), held); xerr != nil || x.Marks[0].Task != "DEMO-1" {
		t.Errorf("the chat's request %+v, %v; want it taken by DEMO-1", x.Marks, xerr)
	}

	events, err := a.Tasks.Journal(t.Context(), "DEMO-1", 20)
	if err != nil || !slices.ContainsFunc(events, func(e tasks.Event) bool { return strings.Contains(e.Text, "from chat-a") }) {
		t.Errorf("a chat that became the task journaled %+v, %v", events, err)
	}

	before := len(events)

	handOverOf(t, a, &ChatDone{}, "chat-a")

	if events, err = a.Tasks.Journal(t.Context(), "DEMO-1", 20); err != nil || len(events) != before {
		t.Errorf("a parked chat journaled %+v, %v", events, err)
	}
}

// wantCommitted expects path of _work to be in its HEAD, unchanged.
func wantCommitted(t *testing.T, a *app.App, path string) {
	t.Helper()

	gitIn(t, a.Paths.Work, "cat-file", "-e", "HEAD:"+path)
	gitIn(t, a.Paths.Work, "diff", "--quiet", "HEAD", "--", path)
}

// cmux shot runs from the research chat of its task with the browser box ticked, nowhere else.
func TestCmuxShotGate(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")

	ctx := testkit.FakeBin(t.Context(), t, "cmux", "#!/bin/sh\necho \"$*\" >> '"+calls+"'\nexit 0\n")

	closed := chatApp(t, false)

	for _, from := range []string{"", "DEMO-1", "chat-a", "chat-DEMO-2", "chat-DEMO-1"} {
		t.Setenv(session.Env, from)

		wantUsage(t, "cmux shot from "+from+" without the box", runArgsCtx(ctx, t, closed, "cmux", "shot", "DEMO-1"))
	}

	open := chatApp(t, true)

	for _, from := range []string{"", "DEMO-1", "chat-a", "chat-DEMO-2"} {
		t.Setenv(session.Env, from)

		wantUsage(t, "cmux shot from "+from, runArgsCtx(ctx, t, open, "cmux", "shot", "DEMO-1"))
	}

	if _, err := os.Stat(calls); err == nil {
		t.Fatal("cmux ran for a refused shot")
	}

	t.Setenv(session.Env, "chat-DEMO-1")

	if err := runArgsCtx(ctx, t, open, "cmux", "shot", "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(calls)
	line := strings.TrimSpace(string(got))
	prefix := "shot --out " + filepath.Join(open.Paths.Work, "tasks", "DEMO-1", "shots") + string(os.PathSeparator)

	if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, ".png") {
		t.Errorf("cmux argv %q, want %q….png", line, prefix)
	}

	if st, err := os.Stat(filepath.Join(open.Paths.Work, "tasks", "DEMO-1", "shots")); err != nil || !st.IsDir() {
		t.Errorf("no shots dir: %v", err)
	}
}

func TestPageViewGate(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	const link = "http://127.0.0.1:7362/patrol?k=0a"

	var asked []string

	views := func(_ context.Context, r *patrol.ViewRequest) (patrol.ViewReply, error) {
		asked = append(asked, r.Session)

		switch r.Session {
		case "chat-agent-designer":
			return patrol.ViewReply{URL: link}, nil
		case "chat-agent-renovator":
			return patrol.ViewReply{}, ErrNotRunning
		default:
			return patrol.ViewReply{Refused: "no page view"}, nil
		}
	}

	view := func(sess string) error {
		return (&PageView{}).Run(&Ctx{Context: t.Context(), as: &caller{session: sess}, views: views})
	}

	var err error

	out := captureStdout(t, func() { err = view("chat-agent-designer") })
	if err != nil || strings.TrimSpace(out) != link {
		t.Errorf("page view printed %q, %v", out, err)
	}

	for _, from := range []string{"chat-1", "DEMO-1", ""} {
		wantUsage(t, "page view from "+from, view(from))
	}

	if err = view("chat-agent-renovator"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("page view without patrol: %v", err)
	}

	if !slices.Equal(asked, []string{"chat-agent-designer", "chat-1", "DEMO-1", "", "chat-agent-renovator"}) {
		t.Errorf("asked for %q, want each caller's own session", asked)
	}
}

// The user's say to a task whose chat is open is refused and stored nowhere; another session's say waits for the planner.
func TestSayRefusedWhileChatOpen(t *testing.T) {
	t.Parallel()

	a := chatApp(t, false)
	ctx := t.Context()

	err := runAs(t, a, "", "say", "DEMO-1", "what is the status?")
	if err == nil || !strings.Contains(err.Error(), "research chat of DEMO-1") {
		t.Fatalf("the user's say: %v, want a refusal naming the chat", err)
	}

	if pending, perr := a.Sessions.Pending(ctx, "DEMO-1"); perr != nil || len(pending) != 0 {
		t.Errorf("the refused say was stored: %+v, %v", pending, perr)
	}

	if kinds := taskEvents(t, a, "DEMO-1"); len(kinds) != 0 {
		t.Errorf("the refused say was journaled: %v", kinds)
	}

	if err = runAs(t, a, "chat-a", "say", "DEMO-1", "hello"); err != nil {
		t.Fatal(err)
	}

	if pending, perr := a.Sessions.Pending(ctx, "DEMO-1"); perr != nil || len(pending) != 1 || pending[0].Sender != "chat-a" {
		t.Errorf("another session's say: %+v, %v", pending, perr)
	}
}

func TestSweepCopiesRemovesStale(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stale, fresh := filepath.Join(dir, "stale"), filepath.Join(dir, "fresh")

	for _, p := range []string{stale, fresh} {
		if err := os.MkdirAll(filepath.Join(p, "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}

	devkube.SweepCopies(dir, time.Hour, io.Discard)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale copy kept: %v", err)
	}

	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh copy removed: %v", err)
	}
}

// A merged task lists its open Next items as release holds in show and check; a task in another phase does not.
func TestHoldLines(t *testing.T) { //nolint:paralleltest // one scenario, step by step; swaps os.Stdout
	ctx := t.Context()
	a := stewardApp(t, "")
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)

	const (
		key  = "DEMO-1"
		open = "Next item #1, tick or drop it: demo-api MR !66"
	)

	if err := a.Cards.Create(ctx, &card.Card{Key: key, Title: "t"}, "Goal.\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Tasks.AddItem(ctx, key, &taskitem.Item{Text: "demo-api MR !66"}); err != nil {
		t.Fatal(err)
	}

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES (?, 'In Progress', 's', 0)`, key); err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		name, stage string
		closed      bool
		want        bool
	}{
		{"released task", tasks.StageRelease, false, true},
		{"task in parts", tasks.StageParts, false, false},
		{"done task with an open item", tasks.StageDone, false, true},
		{"ticked item", tasks.StageDone, true, false},
	}

	for _, s := range steps {
		if _, err := a.DB.ExecContext(ctx, `UPDATE task SET stage = ? WHERE key = ?`, s.stage, key); err != nil {
			t.Fatal(err)
		}

		if s.closed {
			if err := a.Tasks.CloseItem(ctx, key, 1, taskitem.StateDone, taskitem.ByPlanner, ""); err != nil {
				t.Fatal(err)
			}
		}

		for cmd, run := range map[string]func() error{
			"show":  func() error { return showTask(ctx, a, key) },
			"check": func() error { return runArgs(t, a, "check", key) },
		} {
			out := captureStdout(t, func() {
				if err := run(); err != nil {
					t.Error(err)
				}
			})

			if got := strings.Contains(out, "hold: "+open); got != s.want {
				t.Errorf("%s of a %s: holds %v, output %q", cmd, s.name, got, out)
			}

			if cmd != "show" || s.stage != tasks.StageDone {
				continue
			}

			move := tasks.StepText(s.stage)
			if s.want {
				move = "move: patrol — the task stays in work while a hold line below stands; the user ticks or drops its open " +
					"Next items\nuntil: the hold lines clear\n"
			}

			if !strings.Contains(out, move) {
				t.Errorf("show of a %s: want %q in %q", s.name, move, out)
			}
		}
	}
}

func TestTaskItemAddText(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	ctx := t.Context()
	a := stewardApp(t, "")
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)

	const (
		key  = "DEMO-1"
		text = "User, before the release:\ncheck #52"
		kept = "User, before the release: check #52"
	)

	if err := a.Cards.Create(ctx, &card.Card{Key: key, Title: "t"}, "Goal.\n"); err != nil {
		t.Fatal(err)
	}

	if err := runArgs(t, a, "task", "item", "add", key, "User,", "before"); !errors.Is(err, errUsage) {
		t.Errorf("unquoted: %v", err)
	}

	file := filepath.Join(a.Paths.Work, "item.txt")
	if err := os.MkdirAll(a.Paths.Work, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(file, []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	captureStdout(t, func() {
		for _, args := range [][]string{{text}, {"-f", file}} {
			if err := runArgs(t, a, append([]string{"task", "item", "add", key}, args...)...); err != nil {
				t.Errorf("%q: %v", args, err)
			}
		}
	})

	items, err := a.Tasks.Items(ctx, key)
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, len(items))
	for i := range items {
		got[i] = items[i].Text
	}

	if !slices.Equal(got, []string{kept, kept}) {
		t.Errorf("items %q", got)
	}
}

// show and resume list every part of the task, settled ones too, by the name `after` takes.
func TestShowListsParts(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	ctx := t.Context()
	a := stewardApp(t, "")
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)
	gl := gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}},
		&http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errBoom })})
	a.Watcher = mrwatch.New(a.Paths, a.Cards, gl, nil, a.DB)

	const (
		key = "DEMO-1"
		url = "https://git.example/core/-/merge_requests/7"
	)

	if err := a.Cards.Create(ctx, &card.Card{Key: key, Title: "t"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	file := func(repo, branch string) tracker.Item {
		t.Helper()

		it, err := a.Tracker.EnsurePart(ctx, key, repo, branch)
		if err != nil {
			t.Fatal(err)
		}

		return it
	}

	adopted := file("svc/core", "feature/x")
	bare := file("svc/api", key+"-api")
	merged := file("svc/web", key+"-web")
	wontfix := file("svc/old", key+"-old")

	if err := a.Tracker.SetMR(ctx, adopted.ID, "patrol", url); err != nil {
		t.Fatal(err)
	}

	if err := a.Tracker.SetMerged(ctx, merged.ID, "patrol", "abc123"); err != nil {
		t.Fatal(err)
	}

	if err := a.Tracker.SetState(ctx, wontfix.ID, "patrol", tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	want := []string{
		fmt.Sprintf("part core #%d new svc/core feature/x %s\n", adopted.ID, url),
		fmt.Sprintf("part api #%d new svc/api %s-api\n", bare.ID, key),
		fmt.Sprintf("part web #%d done svc/web %s-web\n", merged.ID, key),
		fmt.Sprintf("part old #%d wontfix svc/old %s-old\n", wontfix.ID, key),
	}

	for cmd, run := range map[string]func() error{
		"show":   func() error { return showTask(ctx, a, key) },
		"resume": func() error { return resumeTask(ctx, a, key) },
	} {
		out := captureStdout(t, func() {
			if err := run(); err != nil {
				t.Error(err)
			}
		})

		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no line %q in %q", cmd, w, out)
			}
		}
	}
}

func TestCommandGroupsParseBare(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"issue", "part", "review", "rollout", "instruction"} {
		k, err := newParser(&CLI{})
		if err != nil {
			t.Fatal(err)
		}

		if _, err := k.Parse([]string{name}); err != nil && strings.Contains(err.Error(), "unexpected argument") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCmuxGetParsesFlags(t *testing.T) {
	t.Parallel()

	cli := &CLI{}

	k, err := newParser(cli)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := k.Parse([]string{"cmux", "get", "list-workspaces", "--window", "W"}); err != nil {
		t.Fatal(err)
	}

	if cli.Cmux.Get.What != "list-workspaces" || !slices.Equal(cli.Cmux.Get.Args, []string{"--window", "W"}) {
		t.Errorf("parsed %q %q", cli.Cmux.Get.What, cli.Cmux.Get.Args)
	}
}

func TestSessionConfigRefusesConfigFlag(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		args    []string
		session string
		refused bool
	}{
		{[]string{"make", "vendor", "--config=/wt/evil.yml"}, "item:5:coder:1", true},
		{[]string{"-c", "/wt/evil.yml", "make", "vendor"}, "item:5:coder:1", true},
		{[]string{"-c/wt/evil.yml", "issue", "show", "5"}, "K-1", true},
		{[]string{"-c", "/wt/evil.yml", "make", "vendor"}, "", false},
		{[]string{"make", "vendor"}, "item:5:coder:1", false},
		{[]string{"-c", "/tmp/config1.yml", "hook", "bash"}, "K-1", false},
	} {
		var cli CLI

		k, err := newParser(&cli)
		if err != nil {
			t.Fatal(err)
		}

		kctx, _, err := parse(k, c.args)
		if kctx == nil {
			t.Fatalf("%v: %v", c.args, err)
		}

		if got := sessionConfig(cli.Config, c.session, kctx.Command()) != nil; got != c.refused {
			t.Errorf("%v in %q: refused=%t", c.args, c.session, got)
		}
	}
}

func taskApp(t *testing.T) *app.App {
	t.Helper()

	a := stewardApp(t, "")

	if _, err := a.DB.ExecContext(t.Context(), `INSERT INTO task (key) VALUES ('DEMO-1')`); err != nil {
		t.Fatal(err)
	}

	return a
}

func TestStopRecordsHQAnswer(t *testing.T) {
	t.Parallel()

	a := taskApp(t)
	ctx := t.Context()

	for _, s := range []*session.Session{
		{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning},
		{Name: "DEMO-1:pay", Kind: session.KindStep, Task: "DEMO-1", State: session.StateRunning},
	} {
		if err := a.Sessions.Put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	planner, step := &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1"}, &session.Session{Name: "DEMO-1:pay", Kind: session.KindStep, Task: "DEMO-1"}

	for _, c := range []struct {
		s    *session.Session
		last string
	}{{planner, "  \n"}, {step, "a step's last words"}, {planner, "The design is ready.\n"}} {
		if err := endStopTurn(ctx, a, c.s.Name, c.s, c.last); err != nil {
			t.Fatal(err)
		}
	}

	events, err := journal.List(ctx, a.DB, &journal.Query{Kinds: []string{tasks.KindPlannerAnswered}})
	if err != nil || len(events) != 1 ||
		[4]string{events[0].Actor, events[0].Session, events[0].Task, events[0].Text} != [4]string{"planner", "DEMO-1", "DEMO-1", "The design is ready."} {
		t.Fatalf("planner.answered %+v, %v", events, err)
	}
}

func TestStopKeepsOpenAsk(t *testing.T) {
	t.Parallel()

	a := taskApp(t)
	ctx := t.Context()
	planner := &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning}

	if err := a.Sessions.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Tasks.Ask(ctx, "DEMO-1", "Which one?", nil); err != nil {
		t.Fatal(err)
	}

	if err := endStopTurn(ctx, a, planner.Name, planner, "Waiting for your answer."); err != nil {
		t.Fatal(err)
	}

	if asks, err := a.Tasks.Asks(ctx, "DEMO-1"); err != nil || len(asks) != 1 || asks[0].Answered != 0 || asks[0].Question != "Which one?" {
		t.Fatalf("asks %+v, %v", asks, err)
	}
}

// waited is what `task ask` prints for the task's planner after a short wait.
func waited(t *testing.T, a *app.App) string {
	t.Helper()

	var out strings.Builder

	if err := waitAnswer(t.Context(), a.Tasks, "DEMO-1", 30*time.Millisecond, 5*time.Millisecond, &out); err != nil {
		t.Fatal(err)
	}

	return out.String()
}

func TestTaskAskWaitPrints(t *testing.T) {
	t.Parallel()

	a := taskApp(t)
	ctx := t.Context()

	planner := &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning}
	if err := a.Sessions.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if got := waited(t, a); !strings.Contains(got, "No question is open") {
		t.Fatalf("nothing open: %q", got)
	}

	id, err := a.Tasks.Ask(ctx, "DEMO-1", "Which one?", []tracker.Option{{Key: "a", Label: "A"}})
	if err != nil {
		t.Fatal(err)
	}

	if got := waited(t, a); !strings.Contains(got, "No answer yet: end your turn") {
		t.Fatalf("no answer: %q", got)
	}

	if err = a.Tasks.Answer(ctx, "DEMO-1", id, "a", ""); err != nil {
		t.Fatal(err)
	}

	if got := waited(t, a); !strings.Contains(got, " user: Answer to the planner's question") {
		t.Fatalf("answer: %q", got)
	}

	if _, err = a.Tasks.Ask(ctx, "DEMO-1", "Again?", nil); err != nil {
		t.Fatal(err)
	}

	planner.Wind = session.WindHeld
	if err = a.Sessions.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if got := waited(t, a); !strings.Contains(got, "Stop: end your turn now.") {
		t.Fatalf("winding: %q", got)
	}
}

func TestStopTaskMarksStoppedOnlyByUser(t *testing.T) {
	t.Parallel()

	for _, byUser := range []bool{true, false} {
		a := taskApp(t)

		if err := stopTask(t.Context(), a, "DEMO-1", byUser); err != nil {
			t.Fatal(err)
		}

		if got, err := a.Tasks.Stopped(t.Context(), "DEMO-1"); err != nil || got != byUser {
			t.Errorf("byUser=%v: stopped %v, %v", byUser, got, err)
		}
	}

	if err := stopTask(t.Context(), taskApp(t), "NONE-1", true); err != nil {
		t.Errorf("unknown task: %v", err)
	}
}

// runStatsStored parses args after `stats-stored` and runs the command, returning it and what it printed.
func runStatsStored(t *testing.T, k *Ctx, args ...string) (c StatsStoredCmd, out, warned string, err error) {
	t.Helper()

	var cli CLI

	p, perr := newParser(&cli)
	if perr != nil {
		t.Fatal(perr)
	}

	if kctx, _, e := parse(p, append([]string{"stats-stored"}, args...)); kctx == nil {
		t.Fatalf("stats-stored %v does not parse: %v", args, e)
	}

	warned = captureStderr(t, func() {
		out = captureStdout(t, func() { err = cli.StatsStored.Run(k) })
	})

	return cli.StatsStored, out, warned, err
}

func configPaths(t *testing.T, k *Ctx) *paths.Paths {
	t.Helper()

	cfg, err := k.Parser()
	if err != nil {
		t.Fatal(err)
	}

	pc, err := config.ReadOptional(cfg, "app:paths", paths.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}

	p, err := paths.New(paths.Root(k.Root), pc)
	if err != nil {
		t.Fatal(err)
	}

	return p
}

// statsByArgs are no flags and a `-b` for each value `stats` takes.
func statsByArgs(t *testing.T) [][]string {
	t.Helper()

	field, ok := reflect.TypeFor[StatsCmd]().FieldByName("By")
	if !ok {
		t.Fatal("StatsCmd has no By")
	}

	calls := [][]string{{}}
	for by := range strings.SplitSeq(field.Tag.Get("enum"), ",") {
		calls = append(calls, []string{"-b", by})
	}

	return calls
}

func assertStatsStored(t *testing.T, k *Ctx, args []string) {
	t.Helper()

	c, out, warned, err := runStatsStored(t, k, args...)
	if err != nil {
		t.Fatalf("stats-stored %v: %v", args, err)
	}

	if len(args) == 0 && (c.By != "kind" || c.Days != 7) {
		t.Errorf("defaults: by %q, days %d", c.By, c.Days)
	}

	if c.By == "kind" && !strings.Contains(out, "step:coder") {
		t.Errorf("stats-stored %v lacks the stored row: %q", args, out)
	}

	if !strings.Contains(warned, "stored figures") {
		t.Errorf("stats-stored %v: stderr %q", args, warned)
	}

	if k.app != nil {
		t.Fatalf("stats-stored %v built the app", args)
	}
}

// staleLaunch notes an open step launch of name, then grows its transcript past the stored row.
func staleLaunch(t *testing.T, launches *launch.Store, name string) launch.Launch {
	t.Helper()

	transcript := filepath.Join(t.TempDir(), "c.jsonl")
	if err := os.WriteFile(transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := launches.Note(t.Context(), &launch.Launch{Session: name, Kind: "step", ClaudeID: "c", Transcript: transcript}); err != nil {
		t.Fatal(err)
	}

	grown := `{"type":"assistant","timestamp":"2026-01-02T03:04:05Z","message":{"id":"m","model":"opus",` +
		`"usage":{"input_tokens":5000,"output_tokens":5000}}}` + "\n"
	if err := os.WriteFile(transcript, []byte(grown), 0o600); err != nil {
		t.Fatal(err)
	}

	row, _, err := launches.Latest(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}

	return row
}

//nolint:paralleltest // swaps os.Stdout and os.Stderr
func TestStatsStoredWritesNothing(t *testing.T) {
	k, _ := jiraConfigCtx(t, `""`)
	p := configPaths(t, k)

	if _, _, _, err := runStatsStored(t, k); err == nil {
		t.Fatal("no database: want an error")
	}

	if _, err := os.Stat(p.DB); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("database created: %v", err)
	}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	launches := launch.New(db)
	before := staleLaunch(t, launches, "item:1:coder:1")

	for _, args := range statsByArgs(t) {
		assertStatsStored(t, k, args)

		after, _, lerr := launches.Latest(t.Context(), before.Session)
		if lerr != nil {
			t.Fatal(lerr)
		}

		if !reflect.DeepEqual(after, before) {
			t.Errorf("stats-stored %v changed the row: %+v, was %+v", args, after, before)
		}
	}

	var cli CLI

	parser, err := newParser(&cli)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, perr := parse(parser, []string{"stats-stored", "--recount"}); perr == nil {
		t.Error("stats-stored --recount parses")
	}
}

func TestSecurityStored(t *testing.T) { //nolint:paralleltest // captures os.Stdout
	k, _ := jiraConfigCtx(t, `""`)

	db, err := storetest.Open(t, configPaths(t, k))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	run := func() (out string, err error) {
		out = captureStdout(t, func() { err = new(SecurityStoredCmd).Run(k) })

		return out, err
	}

	if out, rerr := run(); rerr != nil || !strings.Contains(out, "no security run") {
		t.Errorf("before a run: %q, %v", out, rerr)
	}

	at := time.Unix(1_800_000_000, 0)
	stored := []seclib.Result{{ID: "one", Area: "gate", What: "w", Detail: "broken"}}

	if err = seclib.Save(t.Context(), db, at, stored); err != nil {
		t.Fatal(err)
	}

	out, err := run()

	var exit exitError
	if !errors.As(err, &exit) || !strings.Contains(out, at.Format(time.RFC3339)) || !strings.Contains(out, "FAIL gate/one") {
		t.Errorf("stored: %q, %v", out, err)
	}

	after, rows, err := seclib.Load(t.Context(), db)
	if err != nil || !after.Equal(at) || len(rows) != 1 {
		t.Errorf("rows changed: %v %+v, %v", after, rows, err)
	}

	if k.app != nil {
		t.Error("security-stored built the app")
	}
}

func TestStatsByProfile(t *testing.T) {
	t.Parallel()

	c := &StatsCmd{By: "profile"}
	list := []launch.Launch{
		{Session: "K-1", Kind: "planner", Profile: session.RouteWork, Tokens: 3000},
		{Session: "item:1:coder:1", Kind: "step", Profile: session.RoutePatrol, Tokens: 1000},
		{Session: "K-2", Kind: "planner", Profile: session.RouteWork, Tokens: 2000},
		{Session: "chat-1", Kind: "chat", Tokens: 500},
	}

	rows := c.rows(list)
	got := make([]string, 0, len(rows))

	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s:%d:%d", r.key, r.launches, r.tokens))
	}

	if want := []string{"work:2:5000", "patrol:1:1000", "-:1:500"}; !slices.Equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}

func TestStatsByFeature(t *testing.T) {
	t.Parallel()

	c := &StatsCmd{By: "feature", kinds: map[int64]string{1: "issue", 2: "part", 3: "review"}}

	for _, tc := range []struct {
		l    launch.Launch
		want string
	}{
		{launch.Launch{Session: "item:1:coder:1", Kind: "step"}, "issues"},
		{launch.Launch{Session: "item:2:coder:1", Kind: "step"}, "tasks"},
		{launch.Launch{Session: "item:3:reviewer:1", Kind: "step"}, "reviews"},
		{launch.Launch{Session: "item:9:coder:1", Kind: "step"}, "-"},
		{launch.Launch{Session: "area:steward:1", Kind: "step"}, "issues"},
		{launch.Launch{Session: "area:foreman:2", Kind: "step"}, "tasks"},
		{launch.Launch{Session: "area:inspector:3", Kind: "step"}, "reviews"},
		{launch.Launch{Session: "area:keeper:4", Kind: "step"}, "store"},
		{launch.Launch{Session: "K-1", Kind: "planner"}, "tasks"},
		{launch.Launch{Session: "rollout:svc:prod:v1", Kind: "rollout"}, "tasks"},
		{launch.Launch{Session: "chat-K-1", Kind: "chat", Task: "K-1"}, "tasks"},
		{launch.Launch{Session: "chat-1", Kind: "chat"}, "-"},
		{launch.Launch{Session: "ask:sage:1", Kind: "step"}, "-"},
	} {
		if got := c.feature(&tc.l); got != tc.want {
			t.Errorf("%s: feature %q, want %q", tc.l.Session, got, tc.want)
		}
	}
}

func TestStatsByRoleModel(t *testing.T) {
	t.Parallel()

	c := &StatsCmd{By: "role-model"}
	list := []launch.Launch{
		{Session: "item:1:coder:1", Kind: "step", Model: "opus", Effort: "high", Tokens: 3000, Minutes: 4},
		{Session: "item:2:coder:1", Kind: "step", Model: "sonnet", Effort: "medium", Tokens: 2000, Minutes: 3},
		{Session: "item:3:coder:1", Kind: "step", Model: "opus", Effort: "high", Tokens: 1000, Minutes: 1},
		{Session: "ask:sage:1", Kind: "step", Model: "opus", Tokens: 500, Minutes: 1},
	}

	rows := c.rows(list)
	got := make([]string, 0, len(rows))

	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s:%d:%d:%d", r.key, r.launches, r.tokens, r.minutes))
	}

	want := []string{"step:coder opus/high:2:4000:5", "step:coder sonnet/medium:1:2000:3", "ask:sage opus:1:500:1"}
	if !slices.Equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}

func TestStatsSplitsAreaRunsByAgent(t *testing.T) {
	t.Parallel()

	list := []launch.Launch{
		{Session: "area:steward:1", Kind: "step", Model: "opus", Effort: "high", Tokens: 5000, Minutes: 6},
		{Session: "area:renovator:2", Kind: "step", Model: "sonnet", Effort: "medium", Tokens: 4000, Minutes: 5},
		{Session: "item:1:coder:1", Kind: "step", Model: "opus", Effort: "high", Tokens: 3000, Minutes: 4},
	}

	for _, tc := range []struct {
		by   string
		want []string
	}{
		{"kind", []string{"area:steward:1:5000", "area:renovator:1:4000", "step:coder:1:3000"}},
		{"role-model", []string{"area:steward opus/high:1:5000", "area:renovator sonnet/medium:1:4000", "step:coder opus/high:1:3000"}},
	} {
		rows := (&StatsCmd{By: tc.by}).rows(list)
		got := make([]string, 0, len(rows))

		for _, r := range rows {
			got = append(got, fmt.Sprintf("%s:%d:%d", r.key, r.launches, r.tokens))
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("by %s: rows %v, want %v", tc.by, got, tc.want)
		}
	}
}

func TestStatsSplitsChatsByKind(t *testing.T) {
	t.Parallel()

	list := []launch.Launch{
		{Session: "chat-DEMO-1", Kind: "chat", Model: "opus", Effort: "medium", Tokens: 5000, Minutes: 6},
		{Session: "chat-agent-designer", Kind: "chat", Model: "opus", Effort: "medium", Tokens: 4000, Minutes: 5},
		{Session: "chat-review-5", Kind: "chat", Model: "sonnet", Effort: "high", Tokens: 3000, Minutes: 4},
		{Session: "chat-0102-1504", Kind: "chat", Model: "sonnet", Effort: "high", Tokens: 2000, Minutes: 3},
	}

	for _, tc := range []struct {
		by   string
		want []string
	}{
		{"kind", []string{"research-chat:1:5000", "agent-chat:designer:1:4000", "review-chat:1:3000", "chat:1:2000"}},
		{"role-model", []string{
			"research-chat opus/medium:1:5000", "agent-chat:designer opus/medium:1:4000",
			"review-chat sonnet/high:1:3000", "chat sonnet/high:1:2000",
		}},
	} {
		rows := (&StatsCmd{By: tc.by}).rows(list)
		got := make([]string, 0, len(rows))

		for _, r := range rows {
			got = append(got, fmt.Sprintf("%s:%d:%d", r.key, r.launches, r.tokens))
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("by %s: rows %v, want %v", tc.by, got, tc.want)
		}
	}
}

func TestDevkubeVerbsParse(t *testing.T) {
	t.Parallel()

	for _, line := range []string{
		"devkube wait /work/tree", "devkube wait /work/tree api", "devkube logs /work/tree api --since 10m --tail 50",
		"devkube forward /work/tree api 80 8080", "devkube sql /work/tree demo-db SELECT-1 -d core -U app",
	} {
		var cli CLI

		k, err := newParser(&cli)
		if err != nil {
			t.Fatal(err)
		}

		if kctx, _, perr := parse(k, strings.Fields(line)); kctx == nil {
			t.Errorf("%q does not parse: %v", line, perr)
		}
	}
}

func TestStatsCountsEveryLaunchOfAConversation(t *testing.T) {
	t.Parallel()

	list := []launch.Launch{
		{Session: "item:7:reviewer:1", Kind: "step", Task: "K-1", ClaudeID: "c", Tokens: 1000, Minutes: 2,
			Calls: map[string]launch.Call{"Explore": {Calls: 1, Tokens: 100}}},
		{Session: "item:7:reviewer:2", Kind: "step", Task: "K-1", ClaudeID: "c", Tokens: 3000, Minutes: 5,
			Calls: map[string]launch.Call{"Explore": {Calls: 3, Tokens: 300}}},
		{Session: "item:7:reviewer:3", Kind: "step", Task: "K-1", ClaudeID: "c", Tokens: 2000, Minutes: 4,
			Calls: map[string]launch.Call{"Explore": {Calls: 2, Tokens: 200}}},
		{Session: "item:8:coder:1", Kind: "step", Task: "K-2", Tokens: 400, Minutes: 1},
		{Session: "item:8:coder:2", Kind: "step", Task: "K-2", Tokens: 400, Minutes: 1},
	}

	for _, tc := range []struct {
		by   string
		want []string
	}{
		{"kind", []string{"step:reviewer:3:6000:11:6", "step:coder:2:800:2:0"}},
		{"task", []string{"K-1:3:6000:11:6", "K-2:2:800:2:0"}},
		{"session", []string{
			"item:7:reviewer:2:1:3000:5:3", "item:7:reviewer:3:1:2000:4:2", "item:7:reviewer:1:1:1000:2:1",
			"item:8:coder:1:1:400:1:0", "item:8:coder:2:1:400:1:0",
		}},
		{"feature", []string{"issues:3:6000:11:6", "tasks:2:800:2:0"}},
	} {
		rows := (&StatsCmd{By: tc.by, kinds: map[int64]string{7: "issue", 8: "part"}}).rows(list)
		got := make([]string, 0, len(rows))

		for _, r := range rows {
			got = append(got, fmt.Sprintf("%s:%d:%d:%d:%d", r.key, r.launches, r.tokens, r.minutes, r.calls["Explore"].Calls))
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("by %s: rows %v, want %v", tc.by, got, tc.want)
		}
	}
}

// Every CLI verb of an issue control parses, and a session is refused it.
func TestControlVerbsParse(t *testing.T) {
	for _, c := range rolestest.Must().ControlList() {
		for _, verb := range c.CLI {
			var cli CLI

			k, err := newParser(&cli)
			if err != nil {
				t.Fatal(err)
			}

			k.Stdout, k.Stderr = io.Discard, io.Discard

			if _, _, perr := parse(k, append(strings.Fields(verb), "--help")); perr != nil {
				t.Errorf("control %s: %q does not parse: %v", c.Name, verb, perr)
			}
		}
	}

	t.Setenv(session.Env, "item:7:coder:1")

	if err := controlBy("level"); err == nil || !strings.Contains(err.Error(), "patrol issue controls") {
		t.Errorf("a session's level: %v, want refused with the controls named", err)
	}
}

func TestConfigErrorsNameKeysAsWritten(t *testing.T) { //nolint:paralleltest // app.Check writes the gate globals
	for data, want := range map[string]string{
		"store: {disk_free_warn: 10, disk_free_stop: 20}\n": "store.disk_free",
		"team: {agents: {steward: {parallel: 4}}}\n":        "team.agents.steward.parallel",
		"tasks: {slots: 0}\n":                               "tasks.slots",
	} {
		file := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}

		err := (&ConfigCheck{File: file}).Run(&Ctx{as: &caller{}})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "tuning.") {
			t.Errorf("%q: %v, want it to name %q", data, err, want)
		}
	}
}

func TestConfigShow(t *testing.T) { //nolint:paralleltest // swaps os.Stdout
	file := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(file, []byte("issues: {parallel: 3}\ntasks: {slots: 4}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	k := &Ctx{Parser: config.Load(file), as: &caller{}}

	out := captureStdout(t, func() { noErr(t, (&ConfigShow{Feature: "issues"}).Run(k)) })
	if !strings.Contains(out, "issues:\n") || !strings.Contains(out, "  parallel = 3  [config.yml]\n") || strings.Contains(out, "tasks:") {
		t.Errorf("show issues:\n%s", out)
	}

	out = captureStdout(t, func() { noErr(t, (&ConfigShow{Feature: "tasks"}).Run(k)) })
	if !strings.Contains(out, "  slots = 4  [config.yml, equal to the default]\n") || !strings.Contains(out, "part_parallel = 6  [default]") {
		t.Errorf("show tasks:\n%s", out)
	}
}
