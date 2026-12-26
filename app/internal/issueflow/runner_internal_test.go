package issueflow

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/awake"
	"patrol/internal/bus"
	"patrol/internal/checkout"
	"patrol/internal/contract"
	"patrol/internal/devkube"
	"patrol/internal/engine"
	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	"patrol/internal/issueflow/land"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/repocfg"
	"patrol/internal/repotest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func TestMain(m *testing.M) {
	os.Exit(repotest.InTwo(func() int { return flowtest.Main(m) }))
}

// git runs git outside proc's config gate, stderr in its output.
func git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()

	out, err := exec.CommandContext(tb.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		tb.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func put(tb testing.TB, path, text string) {
	tb.Helper()
	flowtest.Put(tb, path, text)
}

var errNoAnswer = errors.New("no answer")

// fakeSessions answers each step at once: act edits the worktree, the answer goes to the log as claude's result line.
type fakeSessions struct {
	t         testing.TB
	r         *Runner
	answers   map[string]func(st string) (answer, func())
	ran       []string
	prompts   map[string][]string // the prompts each role was given
	launched  []session.Session
	argv      [][]string // the claude argv of each launch
	models    *session.Models
	live      bool       // every launched step runs on
	stopMu    sync.Mutex // end flights stop sessions concurrently
	stops     []string
	stopErr   error             // what Stop answers
	stopHook  func(name string) // runs in Stop before it answers
	rows      map[string]*session.Session
	percent   map[string]int    // context percent per session name
	logs      map[string]string // the conversation log path per claude id; an id with none has no log
	chats     []openedChat
	folders   map[string]string // the profile of each folder; any other path is on work
	probed    []string          // the profile of each Transcript probe
	host      *proc.Host        // the Host hostCtx hands the runners built on f
	detachErr error             // fails every launch when set
}

// Triage answers the triage message of issue id as the steward's delivery run does: its answer for the steward role is
// the decision on that issue, its `others` and `levels` further ones, carried out through the runner.
func (f *fakeSessions) Triage(ctx context.Context, id int64) (others []int64) {
	f.ran = append(f.ran, tracker.RoleSteward)

	if f.prompts == nil {
		f.prompts = map[string][]string{}
	}

	card, _ := f.r.t.Brief(ctx, id, tracker.RoleSteward)
	f.prompts[tracker.RoleSteward] = append(f.prompts[tracker.RoleSteward], bus.TriageBody(id, "")+"\n"+card)

	answers := f.answers[tracker.RoleSteward]
	if answers == nil {
		f.t.Errorf("%v for %s", errNoAnswer, tracker.RoleSteward)

		return nil
	}

	a, act := answers(fmt.Sprintf("item:%d:%s:0", id, tracker.RoleSteward))
	if act != nil {
		act()
	}

	own := tracker.Triaged{Issue: id, Result: a.Result, Report: a.Report, Into: a.Into, Deps: a.Deps, Related: a.Related,
		CardAfter: a.CardAfter, Verified: a.Verified, Title: a.Title, Level: a.Level, Unsure: a.Unsure, Approve: a.Approve,
		Parts: a.Parts, Instructions: a.Instructions}
	got := TriageAnswer{Decisions: append([]tracker.Triaged{own}, a.Others...), Levels: a.Levels, Delivered: []int64{id}}

	for k := range a.Others {
		others = append(others, a.Others[k].Issue)
	}

	got.Delivered = append(got.Delivered, others...)

	if _, err := f.r.ApplyTriage(ctx, &got); err != nil {
		f.t.Logf("triage #%d: %v", id, err)
	}

	return others
}

func (f *fakeSessions) FolderProfile(path string) string {
	best, profile := -1, session.RouteWork

	for dir, p := range f.folders {
		if strings.HasPrefix(path, dir) && len(dir) > best {
			best, profile = len(dir), p
		}
	}

	return profile
}

// openedChat is a review chat the fake opened.
type openedChat struct {
	id                             int64
	cwd, claudeID, profile, prompt string
}

func (f *fakeSessions) ContextPercent(s *session.Session, _ string) int { return f.percent[s.Name] }

func (f *fakeSessions) Transcript(s *session.Session) string {
	f.probed = append(f.probed, s.Profile)

	if p, ok := f.logs[s.ClaudeID]; ok {
		return p
	}

	return filepath.Join(os.TempDir(), "no-such-log", s.ClaudeID)
}

func (f *fakeSessions) OpenReviewChat(_ context.Context, id int64, cwd, claudeID, profile, prompt string, _ session.Model) error {
	f.chats = append(f.chats, openedChat{id: id, cwd: cwd, claudeID: claudeID, profile: profile, prompt: prompt})

	if f.rows == nil {
		f.rows = map[string]*session.Session{}
	}

	name := session.ReviewChatName(id)
	f.rows[name] = &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: cwd, ClaudeID: claudeID,
		StartedAt: time.Now().Unix()}

	return nil
}

func (f *fakeSessions) Detached(_ context.Context, s *session.Session, args []string, prompt, log string, _ func()) error {
	if f.detachErr != nil {
		return f.detachErr
	}

	role := ""

	for k := range args {
		if args[k] == "--agent" {
			role = args[k+1]
		}
	}

	f.ran = append(f.ran, role)
	f.launched = append(f.launched, *s)
	f.argv = append(f.argv, args)

	if f.prompts == nil {
		f.prompts = map[string][]string{}
	}

	f.prompts[role] = append(f.prompts[role], prompt)

	answers := f.answers[role]
	if answers == nil {
		err := fmt.Errorf("%w for %s (%s)", errNoAnswer, role, s.Name)
		f.t.Errorf("%v", err)

		return err
	}

	a, act := answers(s.Name)
	if act != nil {
		act()
	}

	if f.live {
		return nil
	}

	out, err := json.Marshal(a)
	if err != nil {
		return err
	}

	line, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(out)})
	if err != nil {
		return err
	}

	return os.WriteFile(log, append(line, '\n'), 0o600)
}

func (f *fakeSessions) Get(_ context.Context, name string) (*session.Session, error) {
	if s := f.rows[name]; s != nil {
		return s, nil
	}

	if f.live {
		return &session.Session{Name: name, PID: 1, State: session.StateRunning}, nil
	}

	return nil, nil //nolint:nilnil // no session, as Sessions.Get
}

func (f *fakeSessions) Models() *session.Models {
	if f.models != nil {
		return f.models
	}

	return session.NewModels().WithRoles(flowtest.Roles())
}

func (f *fakeSessions) Stop(_ context.Context, name string) error {
	if f.stopHook != nil {
		f.stopHook(name)
	}

	f.stopMu.Lock()
	defer f.stopMu.Unlock()

	f.stops = append(f.stops, name)

	return f.stopErr
}

func newRunner(tb testing.TB) (r *Runner, f *fakeSessions, root string) {
	tb.Helper()

	root = tb.TempDir()
	if err := os.CopyFS(root, os.DirFS(flowtest.Template().Repo)); err != nil {
		tb.Fatal(err)
	}

	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), Run: filepath.Join(root, ".run"), DB: filepath.Join(tb.TempDir(), "patrol.db")}

	db, err := storetest.Open(tb, p)
	if err != nil {
		tb.Fatal(err)
	}

	f = &fakeSessions{t: tb, host: proc.NewTestHost(), answers: map[string]func(string) (answer, func()){
		tracker.RoleSteward: ans(tracker.ResAccept, &tracker.Output{Report: "take it"}),
	}}

	runs := &taskRuns{m: map[string]tracker.Run{}}
	st := &stubs{settings: func(string) (string, error) { return "settings.json", nil },
		worker: func(role string) (string, error) {
			return filepath.Join(root, "bin", "worker-settings-"+role+".json"), nil
		},
		taskRun: runs.get, setTaskRun: runs.set}
	r = stubBuild(p, tracker.New(db), f, &Config{Proposals: proposal.New(db),
		Awake: awake.NewKeeper(func(int) (func(), error) { return func() {}, nil })}, st)
	f.r = r
	stub(r).steward = f.Triage
	r.checks.Exec = passMake
	r.addLane = flowtest.AddLane

	return r, f, root
}

// steppedClock puts r's store on a clock that moves only when the returned func is called, by two seconds.
func steppedClock(r *Runner) (step func()) {
	var off atomic.Int64

	base := time.Now()

	r.t.SetClock(func() time.Time { return base.Add(time.Duration(off.Load()) * time.Second) })

	return func() { off.Add(2) }
}

// taskRuns keeps the tests' task runs in memory.
type taskRuns struct {
	mu sync.Mutex
	m  map[string]tracker.Run
}

func (c *taskRuns) get(_ context.Context, task string) tracker.Run {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.m[task]
}

func (c *taskRuns) set(_ context.Context, task string, run tracker.Run) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.m[task] = run

	return nil
}

// passMake passes make, which the test repo has nothing for, and runs every other check.
func passMake(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
	if argv[0] == "make" {
		return 0, nil
	}

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = out, out

	if err := cmd.Run(); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			return ee.ExitCode(), nil
		}

		return 0, err
	}

	return 0, nil
}

func ans(result string, out *tracker.Output) func(string) (answer, func()) {
	return flowtest.Ans(result, out)
}

func groomed(fix ...string) *tracker.Output {
	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []string{"works"}}
	for _, p := range fix {
		g.Fix = append(g.Fix, tracker.Fix{Path: p, Change: "edit"})
	}

	return &tracker.Output{Report: "groomed", Groom: g}
}

func ticks(t *testing.T, r *Runner, n int) {
	t.Helper()

	ticksIn(hostCtx(t, r), t, r, n)
}

// hostCtx is t.Context() with the one proc.Host of r's fake sessions, so its git checks stay cached between calls.
func hostCtx(tb testing.TB, r *Runner) context.Context {
	tb.Helper()

	f, ok := r.sessions.(*fakeSessions)
	if !ok {
		return tb.Context()
	}

	return proc.With(tb.Context(), f.host)
}

func TestHostCtxKeepsRunnerHost(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	fresh := Build(r.paths, r.t, f, &Config{})

	for _, other := range []*Runner{r, fresh} {
		if proc.From(hostCtx(t, other)) != f.host {
			t.Error("hostCtx left the runner's Host")
		}
	}

	if ctx := hostCtx(t, &Runner{}); ctx != t.Context() {
		t.Errorf("hostCtx without fake sessions = %v, want t.Context()", ctx)
	}
}

func TestIntakeSkipsAnIssueClosedSinceTheList(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := hostCtx(t, r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	stale, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.triageOther(ctx, &tracker.Triaged{Issue: id, Result: tracker.ResWontfix, Report: "repeat"}))

	r.intakeNext(ctx, []tracker.Item{stale}, &pool{})

	got, err := r.t.Get(ctx, id)
	noErr(t, err)

	if p := problems(t, r, id); got.State != tracker.StateWontfix || len(p) > 0 {
		t.Fatalf("#%d %s with problems %q, want wontfix and none", id, got.State, p)
	}
}

// ticksIn is ticks under ctx.
func ticksIn(ctx context.Context, tb testing.TB, r *Runner, n int) {
	tb.Helper()

	for range n {
		r.Tick(ctx)
		r.flights.Wait()
	}
}

// advanceRead is advance after a synchronous lane read, as a snapshot miss leaves the move to a read flight.
func advanceRead(t *testing.T, r *Runner, i *tracker.Item, free bool) (string, error) {
	t.Helper()

	_, err := r.Input(hostCtx(t, r), i)
	noErr(t, err)

	if i.Kind != tracker.KindIssue {
		return r.Advance(hostCtx(t, r), i, free)
	}

	return r.advance(hostCtx(t, r), i, free)
}

func TestRunsAnIssueToLand(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", ChangedNote: "docs read right"},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	ticks(t, r, 6)

	if got := strings.Join(f.ran, " "); got != "steward lead coder" {
		t.Fatalf("ran %q: a prose S skips the review", got)
	}

	checkLanded(t, r, root, id)

	for _, args := range f.argv {
		if !slices.Contains(args, "--strict-mcp-config") || slices.Contains(args, "--mcp-config") {
			t.Errorf("%s step argv %q: want strict MCP with no server", flagAfter(args, "--agent"), args)
		}
	}
}

// stepAskStore keeps the step asks the runner files and reads back, as patrol's area store does.
type stepAskStore struct {
	mu   sync.Mutex
	open []tracker.StepAsk
	item int64
}

func (s *stepAskStore) file(_ context.Context, item, _ int64, a *tracker.StepAsk) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if slices.ContainsFunc(s.open, func(o tracker.StepAsk) bool { return o.Text == a.Text }) {
		return 0, nil
	}

	s.item = item
	id := int64(len(s.open) + 1)
	s.open = append(s.open, tracker.StepAsk{ID: id, Text: a.Text, Command: a.Command, Dir: a.Dir, Bind: a.Bind, Agent: a.Agent, Approval: a.Approval})

	return id, nil
}

func (s *stepAskStore) list(context.Context, int64) ([]tracker.StepAsk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.open), nil
}

func (s *stepAskStore) answer(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.open = nil

	return nil
}

// boundIssue is a filed issue whose groom returns a step ask bound at bind; the coder edits docs/a.md.
func boundIssue(t *testing.T, bind string) (r *Runner, f *fakeSessions, id int64, store *stepAskStore) {
	t.Helper()

	r, f, _ = newRunner(t)
	store = &stepAskStore{}
	stub(r).stepAsks, stub(r).fileStepAsk = store.list, store.file

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if err != nil {
		t.Fatal(err)
	}

	out := groomed("docs/a.md")
	out.Groom.StepAsks = []tracker.StepAsk{{Text: "apply the migration", Command: "make migrate", Dir: "/repo", Bind: bind}}

	f.answers["lead"] = ans(tracker.ResGroomed, out)
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	return r, f, id, store
}

func TestStepAsksFiledFromGroomAndPlan(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	store := &stepAskStore{}
	stub(r).fileStepAsk = store.file

	asks := []tracker.StepAsk{{Text: "run it", Bind: tracker.BindAfterLand}}
	st := &tracker.Step{ID: 9, Item: 4}

	for _, c := range []struct {
		name   string
		step   string
		result string
		kind   tracker.Kind
		out    tracker.Output
		want   int
	}{
		{"groomed groom", tracker.StepGroom, tracker.ResGroomed, tracker.KindIssue, tracker.Output{Groom: &tracker.Groom{StepAsks: asks}}, 1},
		{"same groom again", tracker.StepGroom, tracker.ResGroomed, tracker.KindIssue, tracker.Output{Groom: &tracker.Groom{StepAsks: asks}}, 1},
		{"a groom sent back", tracker.StepGroom, tracker.ResBack, tracker.KindIssue, tracker.Output{Groom: &tracker.Groom{StepAsks: asks}}, 1},
		{"plan of an issue", tracker.StepPlan, tracker.ResPlan, tracker.KindIssue,
			tracker.Output{StepAsks: []tracker.StepAsk{{Text: "check the flag", Bind: "before:code"}}}, 2},
		{"plan of a part", tracker.StepPlan, tracker.ResPlan, tracker.KindPart,
			tracker.Output{StepAsks: []tracker.StepAsk{{Text: "other", Bind: "before:code"}}}, 2},
	} {
		st.Step = c.step
		r.fileStepAsks(t.Context(), st, c.kind, &tracker.End{Result: c.result, Output: c.out})

		if len(store.open) != c.want {
			t.Errorf("%s: %d asks filed, want %d", c.name, len(store.open), c.want)
		}
	}

	if store.item != 4 || store.open[0].Bind != tracker.BindAfterLand || store.open[1].Bind != "before:code" {
		t.Errorf("filed %+v for #%d", store.open, store.item)
	}
}

func TestAmendDropsStepAsksBeforeFiling(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var calls []string

	stub(r).fileStepAsk = func(context.Context, int64, int64, *tracker.StepAsk) (int64, error) {
		calls = append(calls, "file")

		return 1, nil
	}
	stub(r).dropOverturned = func(context.Context, int64) ([]int64, error) {
		calls = append(calls, "drop")

		return nil, nil
	}

	end := &tracker.End{Result: tracker.ResGroomed, Output: tracker.Output{Groom: &tracker.Groom{
		StepAsks: []tracker.StepAsk{{Text: "run it", Bind: tracker.BindAfterLand}},
	}}}

	for attempt, want := range [][]string{{"file"}, {"drop", "file"}} {
		calls = nil

		r.fileStepAsks(t.Context(), &tracker.Step{ID: 9, Item: 4, Step: tracker.StepGroom, Attempt: attempt}, tracker.KindIssue, end)

		if !slices.Equal(calls, want) {
			t.Errorf("attempt %d: %v, want %v", attempt, calls, want)
		}
	}
}

func TestLandArmsChecksAndHolds(t *testing.T) {
	t.Parallel()

	for _, bind := range []string{tracker.BindAfterLand, tracker.BindAfterReload} {
		r, _, id, store := boundIssue(t, bind)

		var armed []int64

		stub(r).armChecks = func(_ context.Context, item int64) error {
			armed = append(armed, item)

			return nil
		}

		ticks(t, r, 8)

		i, err := r.t.Get(t.Context(), id)
		if err != nil || i.State != tracker.StateLanded || i.SHA == "" || len(armed) == 0 || armed[0] != id {
			t.Fatalf("%s: %+v %v, armed %v, want landed and armed for #%d", bind, i, err, armed, id)
		}

		requireLaneGone(t, r, id)

		noErr(t, store.answer(t.Context()))
		ticks(t, r, 1)

		if i, err = r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone {
			t.Fatalf("%s: after the check closed: %+v %v, want done", bind, i, err)
		}
	}
}

func requireLaneGone(t *testing.T, r *Runner, id int64) {
	t.Helper()

	if _, err := os.Stat(r.Worktree(id)); !os.IsNotExist(err) {
		t.Fatalf("lane dir of the landed issue: %v, want removed", err)
	}

	if out, err := proc.Git(t.Context(), r.paths.Root, "branch", "--list", Branch(id)); err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("branch %s of the landed issue: %q %v, want gone", Branch(id), out, err)
	}
}

func TestBeforeCodeAskHoldsTheCoder(t *testing.T) {
	t.Parallel()

	r, f, id, store := boundIssue(t, "before:code")

	ticks(t, r, 4)

	if got := strings.Join(f.ran, " "); got != "steward lead" {
		t.Fatalf("ran %q with the ask open, want no coder", got)
	}

	noErr(t, store.answer(t.Context()))
	ticks(t, r, 6)

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone || !slices.Contains(f.ran, "coder") {
		t.Fatalf("after the answer: %+v %v, ran %v", i, err, f.ran)
	}
}

// userComments are the bodies of the issue's comments the user wrote.
func userComments(t *testing.T, r *Runner, id int64) []tracker.Comment {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	return slices.DeleteFunc(cs, func(c tracker.Comment) bool { return c.Author != tracker.AuthorUser })
}

func TestAnswerItemAskRefusedHandsToSteward(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		verdict, text string
		want          []string
	}{
		{"refused", "", []string{"Refused the ask bound before:code."}},
		{"refused", "not now", []string{"not now"}},
		{"done", "", nil},
	} {
		r, f, id, store := boundIssue(t, "before:code")

		ticks(t, r, 4)

		noErr(t, r.AnswerItemAsk(t.Context(), id, 1, "before:code", c.verdict, c.text, store.answer))

		i, err := r.t.Get(t.Context(), id)
		if err != nil || i.State != tracker.StateWorking {
			t.Fatalf("%s %q: %+v %v, want working", c.verdict, c.text, i, err)
		}

		got := make([]string, 0, 1)

		for _, cm := range userComments(t, r, id) {
			got = append(got, cm.Body)
		}

		if !slices.Equal(got, c.want) {
			t.Errorf("%s %q: user comments %q, want %q", c.verdict, c.text, got, c.want)
		}

		if c.want != nil {
			ticks(t, r, 3)

			if slices.Contains(f.ran, "coder") {
				t.Errorf("%s %q: the coder ran over the unanswered comment: %v", c.verdict, c.text, f.ran)
			}
		}
	}
}

func TestAnswerItemAskStewardAnswerGoesOn(t *testing.T) {
	t.Parallel()

	r, f, id, store := boundIssue(t, "before:code")
	tells := told(r)

	ticks(t, r, 4)

	noErr(t, r.AnswerItemAsk(t.Context(), id, 1, "before:code", "reply", "go ahead", store.answer))
	ticks(t, r, 2)

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateWorking {
		t.Fatalf("after the reply: %+v %v, want working", i, err)
	}

	cs := userComments(t, r, id)
	if len(cs) != 1 || cs[0].Body != "go ahead" || slices.Contains(f.ran, "coder") || toldCount(tells, "user comment") != 1 {
		t.Fatalf("user comments %+v, ran %v, told %q, want the reply, no coder and the steward told once", cs, f.ran, *tells)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	comment(t, r, id, tracker.RoleSteward, "ok, go on", cs[0].ID)
	ticks(t, r, 6)

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone || !slices.Contains(f.ran, "coder") {
		t.Fatalf("after the steward's answer: %+v %v, ran %v", i, err, f.ran)
	}
}

func TestSchemaStepAsks(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		kind tracker.Kind
		step string
		want bool
	}{
		{tracker.KindIssue, tracker.StepGroom, true},
		{tracker.KindIssue, tracker.StepPlan, true},
		{tracker.KindPart, tracker.StepPlan, false},
		{tracker.KindIssue, tracker.StepCode, false},
	} {
		schema := engine.Schema(c.kind, c.step, testTargets)
		got := strings.Contains(schema, `"step_asks"`)

		if got != c.want || got && !strings.Contains(schema, `"count"`) {
			t.Errorf("%s %s: step_asks present %v with a count, want %v", c.kind, c.step, got, c.want)
		}
	}

	for _, c := range []struct {
		kind tracker.Kind
		step string
	}{{tracker.KindIssue, tracker.StepCode}, {tracker.KindPart, tracker.StepCode}, {tracker.KindReview, tracker.StepReview}} {
		var s struct {
			Required   []string       `json:"required"`
			Properties map[string]any `json:"properties"`
		}

		noErr(t, json.Unmarshal([]byte(engine.Schema(c.kind, c.step, testTargets)), &s))

		if _, ok := s.Properties["patrol_notes"]; !ok || slices.Contains(s.Required, "patrol_notes") {
			t.Errorf("%s %s: patrol_notes missing or required: %v", c.kind, c.step, s)
		}
	}

	for _, step := range []string{tracker.StepGroom, tracker.StepPlan} {
		s := engine.Schema(tracker.KindIssue, step, testTargets)
		for _, want := range []string{"before:code", "after:land", "after:reload", `"delay"`} {
			if !strings.Contains(s, want) {
				t.Errorf("%s schema lacks %s: %s", step, want, s)
			}
		}
	}
}

func TestSchemaUserAction(t *testing.T) {
	t.Parallel()

	for _, kind := range []tracker.Kind{tracker.KindIssue, tracker.KindPart} {
		var s struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Required   []string       `json:"required"`
				Properties map[string]any `json:"properties"`
			} `json:"properties"`
		}

		noErr(t, json.Unmarshal([]byte(engine.Schema(kind, tracker.StepCode, testTargets)), &s))

		a := s.Properties["user_action"]
		if !slices.Equal(a.Required, []string{"text"}) || len(a.Properties) != 3 || slices.Contains(s.Required, "user_action") {
			t.Errorf("%s: user_action %+v, required %v", kind, a, s.Required)
		}
	}
}

func TestHandOverCarriesUserAction(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	tells := told(r)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	noErr(t, err)

	action := &tracker.UserAction{Text: "restore the prompt", Command: "git checkout HEAD -- a.md", Dir: "/lane"}
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "stuck", UserAction: action})

	ticks(t, r, 6)

	if r.Held()[id] != blockedReason || len(*tells) != 1 {
		t.Fatalf("not held as blocked: held %v, told %q", r.Held(), *tells)
	}

	for _, want := range []string{action.Text, action.Command, action.Dir, fmt.Sprintf("naming #%d", id)} {
		if !strings.Contains((*tells)[0], want) {
			t.Errorf("the leader's message lacks %q: %q", want, (*tells)[0])
		}
	}

	if got := problems(t, r, id); !slices.Equal(got, []string{"needs you: " + blockedReason}) {
		t.Errorf("problems %q", got)
	}

	comment(t, r, id, tracker.AuthorUser, "done", 0)
	ticks(t, r, 1)

	if len(*tells) != 2 || !strings.Contains((*tells)[1], "user comment") || strings.Contains((*tells)[1], "has to act") {
		t.Errorf("the comment's message repeats the action: %q", *tells)
	}
}

func TestReadLogTakesTheInitModel(t *testing.T) {
	t.Parallel()

	log := filepath.Join(t.TempDir(), "step.jsonl")
	put(t, log, `{"type":"system","subtype":"hook_started"}
{"type":"system","subtype":"init","model":"claude-haiku-5-5"}
{"type":"result","result":"","structured_output":{"result":"passed"},`+
		`"usage":{"input_tokens":1,"output_tokens":20,"cache_creation_input_tokens":300,"cache_read_input_tokens":4000}}
`)

	res, found := engine.ReadLog(log)
	if !found || res.Model != "claude-haiku-5-5" || res.Answer == nil || res.Answer.Result != tracker.ResPassed || res.Tokens != 321 {
		t.Fatalf("log %+v found %v", res, found)
	}
}

func TestRestartRerunsTheCutStepInItsRound(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	r.Recover(ctx)
	r.settle(ctx, false)

	steps, err := r.t.AllSteps(ctx, id)
	if err != nil || len(steps) != 1 || steps[0].Round != 1 || steps[0].Result != tracker.ResGroomed {
		t.Fatalf("steps %+v %v", steps, err)
	}
}

func TestStepLogFindsOldDevkubeFile(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	dir := filepath.Join(r.ItemDir(7), "steps")
	newLog, oldLog := filepath.Join(dir, "1-test-1.jsonl"), filepath.Join(dir, "1-dev-env-1.jsonl")
	st := tracker.Step{Item: 7, Step: tracker.StepTest, Attempt: 1, Round: 1}

	if got := r.stepLog(&st); got != newLog {
		t.Errorf("no file: %s, want %s", got, newLog)
	}

	put(t, oldLog, "")

	if got := r.stepLog(&st); got != oldLog {
		t.Errorf("old file only: %s, want %s", got, oldLog)
	}

	other := tracker.Step{Item: 7, Step: tracker.StepCode, Attempt: 1, Round: 1}
	if got := r.stepLog(&other); got != filepath.Join(dir, "1-code-1.jsonl") {
		t.Errorf("another step: %s", got)
	}

	put(t, newLog, "")

	if got := r.stepLog(&st); got != newLog {
		t.Errorf("both files: %s, want %s", got, newLog)
	}
}

func TestRestartAdoptsAStepWhoseClaudeRuns(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	st, err := r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.t.SetSession(ctx, st.ID, SessionName(&st), 4242))
	noErr(t, r.StepDirs(&st))
	put(t, r.stepLog(&st), "")

	running := true
	stub(r).aliveFn = func(s *session.Session) bool { return running && s.PID == 4242 }

	r.Recover(ctx)

	if len(f.ran) != 0 {
		t.Fatalf("a step whose claude runs was launched again: %v", f.ran)
	}

	steps, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	if len(steps) != 1 || steps[0].Ended != 0 {
		t.Fatalf("steps %+v, want the step still open", steps)
	}

	running = false
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	r.Recover(ctx)
	r.settle(ctx, false)

	steps, err = r.t.AllSteps(ctx, id)
	noErr(t, err)

	if len(steps) != 1 || steps[0].Result != tracker.ResGroomed {
		t.Fatalf("steps %+v, want the gone step rerun in its round", steps)
	}
}

func TestOfflineTickSettlesAndHolds(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	_, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	ticks(t, r, 1)

	if got := strings.Join(f.ran, " "); got != "steward" {
		t.Fatalf("the first tick ran %q, want the steward step started", got)
	}

	offline := true
	stub(r).readyFn = func(tracker.Kind) bool { return !offline }

	ready, waiter := groomedAndReleased(t, r)

	ticks(t, r, 3)

	if got := strings.Join(f.ran, " "); got != "steward" {
		t.Errorf("offline ticks ran %q: nothing may advance or be taken", got)
	}

	wantState(t, r, ready, tracker.StateGroomed)
	wantState(t, r, waiter, tracker.StateWaiting)

	if open, oerr := r.t.OpenSteps(ctx); oerr != nil || len(open) != 0 {
		t.Errorf("open steps %+v %v: the ended step must settle offline", open, oerr)
	}

	if _, busy, waiting := r.Slots(tracker.KindIssue); busy != 0 || len(waiting) != 0 {
		t.Errorf("slots busy %d waiting %v: the settled step must free its slot", busy, waiting)
	}

	offline = false
	r.Running().Slots[tracker.KindIssue] = 2

	ticks(t, r, 1)

	if !slices.Contains(f.ran, "lead") {
		t.Errorf("ran %q after the site came back, want the lead step", strings.Join(f.ran, " "))
	}

	if n := countWorking(t, r, ready, waiter); n != 1 {
		t.Errorf("%d of the groomed and released issues are working online, want the one slot the groom leaves", n)
	}
}

func wantState(t *testing.T, r *Runner, id int64, want tracker.State) {
	t.Helper()

	if got := stateOf(t, r, id); got != want {
		t.Errorf("issue #%d is %s offline, want %s", id, got, want)
	}
}

func countWorking(t *testing.T, r *Runner, ids ...int64) int {
	t.Helper()

	n := 0

	for _, id := range ids {
		if stateOf(t, r, id) == tracker.StateWorking {
			n++
		}
	}

	return n
}

// groomedAndReleased files a groomed issue and a waiting one whose dep is done.
func groomedAndReleased(t *testing.T, r *Runner) (ready, waiter int64) {
	t.Helper()
	ctx := t.Context()

	ready, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "ready"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.t.PutGroom(ctx, ready, tracker.RoleLead, groomed("docs/b.md").Groom); err != nil {
		t.Fatal(err)
	}

	waiter, dep := waitingOn(t, r)

	if err = r.t.PutGroom(ctx, dep, tracker.RoleLead, groomed("docs/c.md").Groom); err != nil {
		t.Fatal(err)
	}

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		if err = r.t.SetState(ctx, dep, tracker.RolePatrol, to, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}

	return ready, waiter
}

func logSteps(t *testing.T, r *Runner, id int64) {
	t.Helper()

	steps, err := r.t.AllSteps(t.Context(), id)
	if err != nil {
		t.Logf("steps: %v", err)
	}

	for i := range steps {
		s := &steps[i]
		t.Logf("step %s round %d role %s result %q ended %d output %+v", s.Step, s.Round, s.Role, s.Result, s.Ended, s.Output)
	}
}

func checkLanded(t *testing.T, r *Runner, root string, id int64) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	if err != nil || i.State != tracker.StateDone || i.SHA == "" {
		logSteps(t, r, id)
		t.Fatalf("issue %+v %v", i, err)
	}

	if got := git(t, root, "log", "-1", "--format=%s"); got != "Fix docs typo" {
		t.Fatalf("main head %q", got)
	}

	if got := git(t, root, "show", "main:docs/a.md"); got != "b" {
		t.Fatalf("main docs %q", got)
	}

	if _, err = os.Stat(r.Worktree(id)); !os.IsNotExist(err) {
		t.Fatal("worktree left after land", err)
	}

	var res tracker.Result
	if err = r.t.LatestInto(t.Context(), id, tracker.DocResult, &res); err != nil || !slices.Contains(append(res.Lines, res.ChangedNote), "docs read right") {
		t.Fatalf("result %+v %v", res, err)
	}
}

func TestProposedSymlinkRefused(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)

	put(t, filepath.Join(root, "secret.txt"), "token\n")
	noErr(t, r.createWorktree(t.Context(), &tracker.Item{ID: 7}))

	dir := filepath.Join(r.Worktree(7), ".claude")
	noErr(t, os.MkdirAll(dir, 0o700))
	noErr(t, os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(dir, "leak.md")))

	if err := writeFile(r.Worktree(7), &proposal.File{Path: ".claude/leak.md", Data: []byte("x")}); !errors.Is(err, tracker.ErrInvalid) {
		t.Fatalf("wrote through a symlink: %v", err)
	}

	if got, _ := os.ReadFile(filepath.Join(root, "secret.txt")); string(got) != "token\n" {
		t.Fatalf("secret %q", got)
	}
}

func TestLandRebasesWhenMainMoved(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/b.md"))
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Add b"})

	runs := 0
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) {
		runs++
		if runs > 1 {
			return 0, nil
		}

		put(t, filepath.Join(r.Worktree(id), "docs", "b.md"), "b\n")
		put(t, filepath.Join(root, "docs", "c.md"), "c\n")
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "user commit")

		return 0, nil
	}

	ticks(t, r, 12)

	if got := git(t, root, "log", "--format=%s", "-2"); got != "Add b\nuser commit" {
		t.Fatalf("main log %q", got)
	}

	if runs != 2 {
		t.Fatalf("checks ran %d times: a rebase onto a moved main reruns them once", runs)
	}
}

func TestAnsweredLandSurvivesMainMove(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "agent rule"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed(".claude/agents/coder.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the coder its worktree"},
			func() { proposeLane(t, r, id, ".claude/agents/coder.md", "rule\n") }
	}

	ticks(t, r, 8)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || stateOf(t, r, id) != tracker.StateAsking {
		t.Fatalf("asks %v %v, state %s", asks, err, stateOf(t, r, id))
	}

	if _, err = r.t.Answer(ctx, asks[0].ID, "Land", ""); err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(root, "docs", "c.md"), "c\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "user commit")

	ticks(t, r, 4)

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" {
		t.Fatalf("the answered Land did not land after main moved: %q", got)
	}

	if asks, _ = r.t.Asks(ctx, id); len(asks) != 1 {
		t.Fatalf("Land was asked again: %d asks", len(asks))
	}
}

func TestAnsweredLandSurvivesShiftedContext(t *testing.T) {
	t.Parallel()

	const shifted, clashing = "one\n2\n3\n4\n5\n", "1\n2\nmain\n4\n5\n"

	const both = "1\n2\nboth\n4\n5\n"

	for name, c := range map[string]landCase{
		"passed checks":                   {main: shifted, landed: true},
		"failed checks and a fix":         {main: shifted, fails: true, coder: []string{"1\n2\nfixed\n4\n5\n"}},
		"a conflict, then checks and fix": {main: clashing, fails: true, coder: []string{both, "1\n2\nfixed\n4\n5\n"}},
		"a conflict, patrol's retry":      {main: clashing, coder: []string{both}, retry: tracker.RolePatrol, landed: true},
		"a conflict, a retry and a new file": {main: clashing, coder: []string{both}, retry: tracker.RoleSteward,
			added: "docs/e.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			answeredLandAfterMainMoved(t, &c)
		})
	}
}

type landCase struct {
	main         string
	fails        bool     // the first full checks after Land
	coder        []string // docs/d.md as each code round after the first leaves it
	retry, added string   // who retries code after Land; the file the next code round adds
	landed       bool
}

// answeredLandAfterMainMoved answers Land, moves main's docs/d.md and fails unless the change lands with that one ask
// when landed, else is asked about again with main untouched.
func answeredLandAfterMainMoved(t *testing.T, c *landCase) {
	t.Helper()

	r, f, root := newRunner(t)
	ctx := t.Context()

	put(t, filepath.Join(root, "docs", "d.md"), "1\n2\n3\n4\n5\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "doc")

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "agent rule"})
	noErr(t, err)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	i.Shape.Review = tracker.ReviewSonnet
	noErr(t, r.t.SetShape(ctx, id, &i.Shape))

	f.answers["lead"] = ans(tracker.ResGroomed, groomed(".claude/agents/coder.md", "docs/d.md"))
	f.answers["reviewer"] = ans(tracker.ResClean, &tracker.Output{})

	docs := append([]string{"1\n2\nthree\n4\n5\n"}, c.coder...)
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the coder its worktree"}, func() {
			put(t, filepath.Join(r.Worktree(id), "docs", "d.md"), docs[0])
			docs = docs[1:]

			if len(docs) == len(c.coder) {
				proposeLane(t, r, id, ".claude/agents/coder.md", "rule\n")
			} else if c.added != "" {
				put(t, filepath.Join(r.Worktree(id), c.added), "new\n")
			}
		}
	}

	ticks(t, r, 8)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || stateOf(t, r, id) != tracker.StateAsking {
		logSteps(t, r, id)
		t.Fatalf("asks %v %v, state %s", asks, err, stateOf(t, r, id))
	}

	var failing atomic.Bool

	failing.Store(c.fails)

	r.checks.Exec = func(_ context.Context, wt string, _ []string, _ io.Writer) (int, error) {
		if wt == r.Worktree(id) && failing.CompareAndSwap(true, false) {
			return 1, nil
		}

		return 0, nil
	}

	_, err = r.t.Answer(ctx, asks[0].ID, "Land", "")
	noErr(t, err)

	put(t, filepath.Join(root, "docs", "d.md"), c.main)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "user commit")

	head := git(t, root, "rev-parse", "main")

	if c.retry != "" {
		noErr(t, r.t.Retry(ctx, id, c.retry, tracker.StepCode, "go on", 0))
	}

	ticks(t, r, 12)

	if !c.landed {
		asks = asksOf(t, r, id)
		if len(asks) != 2 || asks[1].Answered != 0 || git(t, root, "rev-parse", "main") != head {
			logSteps(t, r, id)
			t.Fatalf("asks %+v, want a second Land question and main untouched", asks)
		}

		steps, err := r.t.Steps(ctx, id, 100)
		noErr(t, err)
		slices.SortFunc(steps, func(a, b tracker.Step) int { return cmp.Compare(a.ID, b.ID) })

		last := func(step string) int64 {
			var at int64

			for k := range steps {
				if steps[k].Step == step && steps[k].Ended != 0 {
					at = steps[k].ID
				}
			}

			return at
		}

		if last(tracker.StepReview) < last(tracker.StepCode) {
			logSteps(t, r, id)
			t.Fatal("asked again with no review of the new code")
		}

		return
	}

	want := "one\n2\nthree\n4\n5"
	if len(c.coder) > 0 {
		want = strings.TrimSuffix(c.coder[len(c.coder)-1], "\n")
	}

	if got := git(t, root, "show", "main:docs/d.md"); got != want {
		logSteps(t, r, id)
		t.Fatalf("the answered Land did not land after the context moved: %q", got)
	}

	if asks, _ = r.t.Asks(ctx, id); len(asks) != 1 {
		t.Fatalf("Land was asked again: %d asks", len(asks))
	}
}

func TestPatchIDIgnoresPositions(t *testing.T) {
	t.Parallel()

	a := "diff --git a/x b/x\nindex 1111111..2222222 100644\n--- a/x\n+++ b/x\n@@ -1,2 +1,3 @@ func f\n a\n+b\n"
	moved := "diff --git a/x b/x\nindex 3333333..4444444 100644\n--- a/x\n+++ b/x\n@@ -10,2 +10,3 @@ func g\n a\n+b\n"
	changed := "diff --git a/x b/x\nindex 1111111..2222222 100644\n--- a/x\n+++ b/x\n@@ -1,2 +1,3 @@ func f\n a\n+c\n"

	if patchID(a) != patchID(moved) {
		t.Fatal("a moved hunk changed the id")
	}

	if patchID(a) == patchID(changed) {
		t.Fatal("a changed hunk kept the id")
	}
}

func TestQuestionListsRemovals(t *testing.T) {
	t.Parallel()

	in := &flow.Input{Steps: []tracker.Step{
		{ID: 3, Step: tracker.StepCode, Result: tracker.ResDone, Ended: 31, Output: tracker.Output{Removed: []string{"stale rule"}}},
		{ID: 4, Step: tracker.StepReview, Ended: 41, Output: tracker.Output{Removed: []string{"old hook"}}},
		{ID: 5, Step: tracker.StepCode, Result: tracker.ResDone, Ended: 51, Output: tracker.Output{
			Report: "Done.", Removed: []string{"strict repo check"}}},
	}}
	d := &flow.Decision{Notes: []contract.Finding{{Text: "add tests"}}, Ask: &flow.AskSpec{Step: 5}}

	if got, want := engine.Question(in, d), "Done.\n- add tests\n\n"+flow.Template("The change takes out:")+"\n- strict repo check"; got != want {
		t.Fatalf("question:\n%s\nwant:\n%s", got, want)
	}

	in.Steps = in.Steps[:2]
	in.Steps[0].Output.Report = "Coded."
	d = &flow.Decision{Ask: &flow.AskSpec{Step: 3}}

	want := "Coded.\n\n" + flow.Template("The review found removals nobody asked for:") + "\n- old hook\n\n" +
		flow.Template("The change takes out:") + "\n- stale rule"
	if got := engine.Question(in, d); got != want {
		t.Fatalf("question:\n%s\nwant:\n%s", got, want)
	}

	d = &flow.Decision{Notes: []contract.Finding{{Text: "run:\n```\ncd /repo\nmake x\n```"}}, Ask: &flow.AskSpec{Step: 3}}
	in.Steps[1].Output.Removed = nil
	in.Steps[0].Output.Removed = nil

	if got, want := engine.Question(in, d), "Coded.\n- run:\n  ```\n  cd /repo\n  make x\n  ```"; got != want {
		t.Fatalf("a note with a fenced block:\n%s\nwant:\n%s", got, want)
	}

	groom := &tracker.Step{Output: tracker.Output{Report: "Groomed.", Groom: &tracker.Groom{Asks: []string{"run:\n```\nmake x\n```"}}}}
	if got, want := engine.StepHead(groom), "Groomed.\n- run:\n  ```\n  make x\n  ```"; got != want {
		t.Fatalf("a groom ask with a fenced block:\n%s\nwant:\n%s", got, want)
	}
}

func TestFinalQuestionLeadsWithReasons(t *testing.T) {
	t.Parallel()

	in := &flow.Input{Steps: []tracker.Step{
		{ID: 5, Step: tracker.StepReview, Output: tracker.Output{Report: "all done-when met, no notes"}},
	}}
	d := &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskFinal, Step: 5, Reasons: []flow.Reason{
		{Kind: flow.ReasonProtected, Items: []string{".claude/a.md"}},
		{Kind: flow.ReasonLandTap},
		{Kind: flow.ReasonMockup},
		{Kind: flow.ReasonUnmet, Items: []string{"fresh clone"}},
		{Kind: flow.ReasonRemoved, Items: []string{"old check"}},
		{Kind: flow.ReasonUnasked, Items: []string{"dropped rule"}},
	}}}

	want := []string{flow.Lead("This change needs your decision."), flow.Template("The review found removals nobody asked for:") + "\n- dropped rule",
		flow.Template("The change takes out:") + "\n- old check", flow.Template("Not landing on my own because:"),
		"Protected files changed:" + flow.TemplateMark + "\n  - .claude/a.md",
		"only on your approval", "mockup needs", "Done-when lines not met:" + flow.TemplateMark + "\n  - fresh clone",
		flow.Template(engine.TextDecideUnchecked),
		flow.Template("The last step reports:") + "\n\nall done-when met, no notes"}
	got := engine.Question(in, d)

	if !strings.HasPrefix(got, want[0]) || !strings.HasSuffix(got, "all done-when met, no notes") {
		t.Fatalf("the lead line must lead and the report follow:\n%s", got)
	}

	prev := -1

	for _, w := range want {
		at := strings.Index(got, w)
		if at <= prev {
			t.Fatalf("%q missing or out of order in:\n%s", w, got)
		}

		prev = at
	}

	if strings.Count(got, "old check") != 1 {
		t.Fatalf("removed item must appear once:\n%s", got)
	}

	for k := range d.Ask.Reasons {
		if !named(got, &d.Ask.Reasons[k]) {
			t.Errorf("reason %s not named by its ask:\n%s", d.Ask.Reasons[k].Kind, got)
		}
	}
}

func TestFinalAskMarksTemplate(t *testing.T) {
	t.Parallel()

	in := &flow.Input{Steps: []tracker.Step{
		{ID: 5, Step: tracker.StepReview, Output: tracker.Output{Report: "all done-when met"}},
	}}
	d := &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskFinal, Step: 5, Reasons: []flow.Reason{
		{Kind: flow.ReasonUnasked, Items: []string{"dropped rule"}},
		{Kind: flow.ReasonUnmet, Items: []string{"fresh clone"}},
	}}}
	got := engine.Question(in, d)

	passed := *in
	passed.Steps = append(slices.Clone(in.Steps), tracker.Step{ID: 6, Step: tracker.StepChecks, Result: tracker.ResPassed})
	mustContain(t, "after passed checks", engine.Question(&passed, d), flow.Template(engine.TextDecide))

	bare := &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskFinal, Step: 5}}
	mustContain(t, "a question with no reasons", engine.Question(in, bare), flow.Template(engine.TextDecideUnchecked))

	mustContain(t, "marked phrases", got,
		flow.Lead(engine.TextNeedsYou), flow.Template(engine.TextUnasked), flow.Template(engine.TextOther),
		flow.Template(engine.TextDecideUnchecked), flow.Template(engine.TextReport),
		flow.Template(engine.ReasonTexts()[flow.ReasonUnmet]))

	for _, plain := range []string{"dropped rule", "fresh clone", "all done-when met"} {
		at := strings.Index(got, plain)
		if at < 0 || strings.HasPrefix(got[at-len(flow.TemplateMark):], flow.TemplateMark) || strings.HasPrefix(got[at+len(plain):], flow.TemplateMark) {
			t.Errorf("%q is not plain text in:\n%s", plain, got)
		}
	}

	stripped := strings.NewReplacer(flow.TemplateMark, "", flow.LeadMark, "").Replace(got)
	if strings.Contains(stripped, flow.TemplateMark) || !strings.Contains(stripped, engine.TextNeedsYou+"\n\n"+engine.TextUnasked+"\n- dropped rule") {
		t.Errorf("stripping the marks does not give the plain text:\n%s", stripped)
	}
}

func TestCodePromptListsPreviousRemoved(t *testing.T) {
	t.Parallel()

	if got := removedPrompt([]tracker.Step{{Step: tracker.StepCode}}); got != "" {
		t.Fatalf("first round: %q", got)
	}

	steps := []tracker.Step{
		{ID: 1, Step: tracker.StepCode, Result: tracker.ResDone, Ended: 2, Output: tracker.Output{Removed: []string{"old hook"}}},
		{ID: 2, Step: tracker.StepReview, Ended: 3},
		{ID: 3, Step: tracker.StepCode},
	}

	got := removedPrompt(steps)
	mustContain(t, "later round", got, "- old hook")

	steps[0].Output.Removed = nil

	if removedPrompt(steps) == "" {
		t.Error("an empty list gets no prompt")
	}
}

func TestCodePromptNamesTheSketch(t *testing.T) {
	t.Parallel()

	steps := []tracker.Step{
		{ID: 1, Step: tracker.StepMockup, Result: tracker.ResDone, Ended: 2, Tree: "t1"},
		{ID: 2, Step: tracker.StepCode},
	}

	got := sketchPrompt(steps)
	mustContain(t, "sketch", got, "docs/ui/design.md")
}

func TestCodePromptWithoutSketchHasNoSketchLine(t *testing.T) {
	t.Parallel()

	if got := sketchPrompt([]tracker.Step{{Step: tracker.StepCode}}); got != "" {
		t.Fatalf("no mockup: %q", got)
	}

	plain := []tracker.Step{{ID: 1, Step: tracker.StepMockup, Result: tracker.ResDone, Ended: 2}}
	if got := sketchPrompt(plain); got != "" {
		t.Fatalf("plain mockup: %q", got)
	}

	empty := []tracker.Step{{ID: 1, Step: tracker.StepMockup, Result: tracker.ResDone, Ended: 2, Tree: tracker.TreeEmpty}}
	if got := sketchPrompt(empty); got != "" {
		t.Fatalf("empty-tree mockup: %q", got)
	}
}

func TestCodePromptNamesMainRed(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	own := queuedIssue(t, r, "Repair main", "TestOwn")
	plain := queuedIssue(t, r, mainRedTitle+"TestPlain")
	settled := queuedIssue(t, r, "Repair it", "TestSettled")
	noErr(t, r.t.Merge(ctx, settled, plain, tracker.RolePatrol))

	got, err := r.mainRedPrompt(ctx, own)
	noErr(t, err)

	if got != "" {
		t.Fatalf("none known: %q", got)
	}

	fix := queuedIssue(t, r, mainRedTitle+"TestEarly, TestLate", "TestEarly", "TestLate")
	noErr(t, r.t.SetTitle(ctx, fix, tracker.RoleSteward, "Fix main"))
	listed := fmt.Sprintf("#%d: TestEarly, TestLate\n", fix)

	got, err = r.codePrompt(ctx, &tracker.Step{Item: plain, Step: tracker.StepCode}, r.Worktree(plain))
	noErr(t, err)
	mustContain(t, "code prompt", got, listed, fmt.Sprintf("#%d: TestOwn\n", own))

	for _, absent := range []string{"TestPlain", "TestSettled"} {
		if strings.Contains(got, absent) {
			t.Errorf("code prompt names %s:\n%s", absent, got)
		}
	}

	got, err = r.mainRedPrompt(ctx, own)
	noErr(t, err)
	mustContain(t, "main-red issue", got, listed)

	if strings.Contains(got, "TestOwn") {
		t.Errorf("a main-red issue is listed:\n%s", got)
	}
}

func TestStuckIssueFreesItsSlot(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	put(t, filepath.Join(root, "docs", "b.md"), "a\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "b")

	stuck, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	next, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "b"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = func(name string) (answer, func()) {
		if strings.HasPrefix(name, "item:"+strconv.FormatInt(stuck, 10)+":") {
			return answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}, nil
		}

		return answer{Result: tracker.ResGroomed, Output: *groomed("docs/b.md")}, nil
	}
	f.answers["coder"] = func(name string) (answer, func()) {
		id := stuck
		if !strings.HasPrefix(name, "item:"+strconv.FormatInt(stuck, 10)+":") {
			id = next
		}

		return answer{Result: tracker.ResDone, Subject: "Fix docs"},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "b.md"), "b\n") }
	}
	r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		if slices.Contains(argv, r.Worktree(stuck)) {
			return 1, nil
		}

		return 0, nil
	}

	ticks(t, r, 20)

	if i, gerr := r.t.Get(ctx, next); gerr != nil || i.State != tracker.StateDone {
		t.Fatalf("the next issue waited behind one handed to the steward: %+v %v", i, gerr)
	}
}

func TestGroomAsksBeforeCode(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	// An answer with text in a later second than the card has the lead amend it first; that amend asks nothing.
	g := groomed("docs/a.md")
	g.Groom.Asks = []string{"fix b.md too?"}
	f.answers["lead"] = func(string) (answer, func()) {
		a := answer{Result: tracker.ResGroomed, Output: *g}
		g = groomed("docs/a.md")

		return a, nil
	}
	f.answers["coder"] = ans(tracker.ResQuestion, &tracker.Output{Report: "?"})

	ticks(t, r, 4)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || !strings.Contains(asks[0].Question, "- fix b.md too?") {
		t.Fatalf("groom asks not put to the user: %+v %v", asks, err)
	}

	if strings.Contains(strings.Join(f.ran, " "), "coder") {
		t.Fatalf("coded before the answer: %v", f.ran)
	}

	if _, err = r.t.Answer(ctx, asks[0].ID, "Rework", "only a.md"); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 3)

	if p := f.prompts["coder"]; len(p) != 1 || !strings.Contains(p[0], "only a.md") {
		t.Fatalf("no code after the answer: %v", f.ran)
	}
}

func TestCodeQuestionSettlesByRetryOrAsk(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResQuestion, &tracker.Output{Report: "a or b?"})

	ticks(t, r, 5)

	if p := f.prompts["coder"]; len(p) != 1 || !flow.Questioned(r.Held()[id]) {
		t.Fatalf("coder ran %d times, held %q; want one question held for the leader", len(p), r.Held()[id])
	}

	noErr(t, r.t.Retry(ctx, id, "steward", tracker.StepCode, "take a", 0))
	ticks(t, r, 2)
	wantCoderPrompt(t, f, 2, "take a")

	opts := []tracker.Option{{Key: "A", Label: "take a (my pick)"}, {Key: "B", Label: "take b"}}
	noErr(t, r.AskQuestion(ctx, id, "a or b?", opts, false))

	ask := wantQuestionAsk(t, r, id)

	if err = r.AskQuestion(ctx, id, "again?", opts, false); !errors.Is(err, errNoQuestion) {
		t.Fatalf("second ask: %v, want errNoQuestion", err)
	}

	ticks(t, r, 2)

	if p := f.prompts["coder"]; len(p) != 2 || stateOf(t, r, id) != tracker.StateAsking {
		t.Fatalf("%d coder runs, state %s before the answer; want 2, asking", len(p), stateOf(t, r, id))
	}

	_, err = r.t.Answer(ctx, ask.ID, "B", "take b after all")
	noErr(t, err)
	ticks(t, r, 3)
	wantCoderPrompt(t, f, 3, "take b after all")
}

func TestCodeQuestionRegroomGoesOn(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResQuestion, &tracker.Output{Report: "a or b?"})

	ticks(t, r, 5)

	if p := f.prompts["coder"]; len(p) != 1 || !flow.Questioned(r.Held()[id]) {
		t.Fatalf("coder ran %d times, held %q; want one question held for the leader", len(p), r.Held()[id])
	}

	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "stuck"})

	noErr(t, r.t.Retry(ctx, id, tracker.RoleSteward, tracker.StepGroom, "take a", 0))
	ticks(t, r, 4)
	wantCoderPrompt(t, f, 2, "take a")

	if held := r.Held()[id]; len(f.prompts["lead"]) != 2 || flow.Questioned(held) {
		t.Fatalf("%d grooms, held %q; want the old question gone after the regroom", len(f.prompts["lead"]), held)
	}
}

func TestAskStuckAsksOnNewestStep(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Report: "done"})

	ticks(t, r, 5)

	if s := stateOf(t, r, id); s != tracker.StateWorking {
		t.Fatalf("state %s, want working", s)
	}

	noErr(t, r.AskStuck(ctx, id, "no action"))

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || len(asks[0].Options) != 2 || asks[0].Options[1].Action != tracker.ActDrop {
		t.Fatalf("asks %+v %v, want one with Reply and Drop", asks, err)
	}

	if err = r.AskStuck(ctx, id, "again"); err == nil {
		t.Fatal("second ask on the same step was accepted")
	}
}

func TestAskDemoLink(t *testing.T) {
	t.Parallel()

	const url = "http://127.0.0.1:9/patrol"

	live := func(string) string { return url }

	for _, c := range []struct {
		name  string
		shots bool
		page  func(string) string
		want  bool
	}{
		{"live with shots", true, live, true},
		{"no server", true, func(string) string { return "" }, false},
		{"no shots", false, live, false},
		{"no hook", true, nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := t.Context()

			id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
			noErr(t, err)

			stub(r).livePage = c.page
			in := &flow.Input{Item: tracker.Item{ID: id}}
			d := &flow.Decision{Ask: &flow.AskSpec{Kind: flow.AskFinal, Shots: c.shots,
				Options: []tracker.Option{{Key: "Drop", Label: "Drop", Action: tracker.ActDrop}}}}
			noErr(t, r.ask(ctx, in, d))

			asks, err := r.t.Asks(ctx, id)
			if err != nil || len(asks) != 1 {
				t.Fatalf("asks %+v %v", asks, err)
			}

			if got := strings.Contains(asks[0].Question, url); got != c.want {
				t.Errorf("question has the demo url %v, want %v:\n%s", got, c.want, asks[0].Question)
			}
		})
	}
}

func TestLandAskCarriesNotesAsFindings(t *testing.T) {
	t.Parallel()

	note := contract.Finding{Severity: contract.SeverityNit, Path: "a.go", Line: 4, Text: "read once"}
	drop := tracker.Option{Key: "Drop", Label: "Drop", Action: tracker.ActDrop}

	for _, c := range []struct {
		name    string
		options []tracker.Option
		picked  bool
	}{
		{"with a reply option", []tracker.Option{drop, {Key: "Rework", Label: "Rework", Action: tracker.ActReply}}, true},
		{"without one", []tracker.Option{drop}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := t.Context()

			id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
			noErr(t, err)

			in := &flow.Input{Item: tracker.Item{ID: id}}
			d := &flow.Decision{Notes: []contract.Finding{note}, Ask: &flow.AskSpec{Kind: flow.AskFinal, Options: c.options}}
			noErr(t, r.ask(ctx, in, d))

			asks, err := r.t.Asks(ctx, id)
			if err != nil || len(asks) != 1 {
				t.Fatalf("asks %+v %v", asks, err)
			}

			listed := strings.Contains(asks[0].Question, note.Text)
			if listed == c.picked || (len(asks[0].Findings) == 1) != c.picked {
				t.Errorf("findings %+v, question:\n%s", asks[0].Findings, asks[0].Question)
			}
		})
	}
}

func TestBlockedAnsweredDoneGoesToChecks(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "stuck"})

	ticks(t, r, 5)
	noErr(t, r.AskStuck(ctx, id, "stuck"))

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 {
		t.Fatalf("asks %+v %v, want one", asks, err)
	}

	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Report: "done"})

	_, err = r.t.Answer(ctx, asks[0].ID, asks[0].Options[0].Key, "go on")
	noErr(t, err)

	ticks(t, r, 6)

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	if !slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
		t.Errorf("steps %+v, want checks after the coder's done", steps)
	}

	if asks, err = r.t.Asks(ctx, id); err != nil || len(asks) != 1 {
		t.Errorf("asks %+v %v, want the one answered ask only", asks, err)
	}
}

// wantCoderPrompt wants n coder runs, the last one's prompt holding text.
func wantCoderPrompt(t *testing.T, f *fakeSessions, n int, text string) {
	t.Helper()

	if p := f.prompts["coder"]; len(p) != n || !strings.Contains(p[n-1], text) {
		t.Fatalf("%d coder prompts, want %d, the last holding %q", len(p), n, text)
	}
}

// wantQuestionAsk wants the issue's one ask, the leader's options A and B as replies, then Drop.
func wantQuestionAsk(t *testing.T, r *Runner, id int64) tracker.Ask {
	t.Helper()

	asks, err := r.t.Asks(t.Context(), id)
	if err != nil || len(asks) != 1 {
		t.Fatalf("asks %+v %v", asks, err)
	}

	keys := make([]string, 0, len(asks[0].Options))
	for _, o := range asks[0].Options {
		keys = append(keys, o.Key+":"+o.Action)
	}

	if want := []string{"A:" + tracker.ActReply, "B:" + tracker.ActReply, "Drop:" + tracker.ActDrop}; !slices.Equal(keys, want) {
		t.Fatalf("options %v, want %v", keys, want)
	}

	return asks[0]
}

func TestAnswersWaitForASlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ids := answeredGrooms(t, r, f, "a", "b", "c")

	for _, id := range ids {
		wantSlotWaiting(t, r, id)
	}

	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = 2
	ticks(t, r, 1)

	if got := countWorking(t, r, ids...); got != 2 || stateOf(t, r, ids[2]) != tracker.StateWaiting {
		t.Fatalf("%d working after one tick, want the two earliest resumed into the two free slots", got)
	}

	ticks(t, r, 2)

	limit, busy, waiting := r.Slots(tracker.KindIssue)
	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n != 2 || limit != 2 || busy != 2 ||
		!slices.Equal(waiting, ids[2:]) {
		t.Fatalf("coders %d, slots %d/%d, waiting %v; want 2 coders and #%d waiting", n, busy, limit, waiting, ids[2])
	}

	r.Running().Slots[tracker.KindIssue] = 3
	ticks(t, r, 2)

	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n != 3 {
		t.Fatalf("coders %d after a slot freed, want 3: %v", n, f.ran)
	}
}

func wantSlotWaiting(t *testing.T, r *Runner, id int64) {
	t.Helper()

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitSlot {
		t.Fatalf("#%d: %+v %v, want waiting slot", id, i, err)
	}
}

// liveRunner is a runner whose launched steps stay open, with n groomed issues and limit issue slots.
func liveRunner(t *testing.T, limit, n int) (r *Runner, f *fakeSessions, ids []int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = limit

	for range n {
		ids = append(ids, groomedIssue(t, r))
	}

	return r, f, ids
}

func TestParallelOneKeepsOneIssueWorking(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 1, 3)

	for tick := 1; tick <= 5; tick++ {
		ticks(t, r, 1)

		if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
			t.Fatalf("after tick %d: working %v, want only #%d", tick, got, ids[0])
		}
	}
}

// askedIssue asks the user about the first of two groomed issues while its coder runs; the second is then taken.
func askedIssue(t *testing.T, limit int) (r *Runner, f *fakeSessions, ids []int64, ask int64) {
	t.Helper()

	r, f, ids = liveRunner(t, limit, 2)
	ticks(t, r, 2)

	ask, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: ids[0], Question: "which way?", Options: []tracker.Option{
		{Key: "Answer", Label: "reply", Action: tracker.ActReply},
	}})
	noErr(t, err)

	ticks(t, r, 1)

	if got := stateOf(t, r, ids[0]); got != tracker.StateAsking {
		t.Fatalf("#%d is %s, want asking", ids[0], got)
	}

	return r, f, ids, ask
}

// storedSlotWaits is the item_slot_wait rows as item to step.
func storedSlotWaits(t *testing.T, r *Runner) map[int64]string {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	rows, err := db.QueryContext(t.Context(), `SELECT item, step FROM item_slot_wait`)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	out := map[int64]string{}

	for rows.Next() {
		var (
			id   int64
			step string
		)

		noErr(t, rows.Scan(&id, &step))
		out[id] = step
	}

	noErr(t, rows.Err())

	return out
}

func TestTickStoresSlotWaits(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	r.Running().Slots[tracker.KindIssue] = 2
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 1}

	stale := groomedIssue(t, r)
	noErr(t, r.t.SetSlotWaits(t.Context(), map[int64]string{stale: tracker.StepChecks}))
	ticks(t, r, 1)

	if got := storedSlotWaits(t, r); got[stale] == tracker.StepChecks {
		t.Fatalf("stored %v after the first tick, want the stale row cleared", got)
	}

	noErr(t, r.t.SetState(t.Context(), stale, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	limitIssue(t, r, tracker.StepCode)

	ids := []int64{groomedIssue(t, r), groomedIssue(t, r)}
	for _, id := range ids {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	ticks(t, r, 1)

	got := storedSlotWaits(t, r)
	if !maps.Equal(got, r.NextSteps()) || got[ids[0]] != tracker.StepCode || got[ids[1]] != tracker.StepCode {
		t.Fatalf("stored %v, next steps %v; want #%d and #%d waiting for code", got, r.NextSteps(), ids[0], ids[1])
	}

	if _, heavy := r.LimitHolds(); len(heavy) == 0 || len(r.SlotHolders()) != 2 {
		t.Fatalf("heavy waits %v, holders %v; want a step limit wait and a full pool", heavy, r.SlotHolders())
	}

	r.Running().Slots[tracker.KindIssue] = 4
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 4}

	ticks(t, r, 2)

	if got = storedSlotWaits(t, r); len(got) != 0 {
		t.Fatalf("stored %v once the waits ended, want none", got)
	}
}

// storedLandWaits is the item_land_wait rows as item to the wait's end.
func storedLandWaits(t *testing.T, r *Runner) map[int64]int64 {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	rows, err := db.QueryContext(t.Context(), `SELECT item, ended FROM item_land_wait`)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	out := map[int64]int64{}

	for rows.Next() {
		var id, ended int64

		noErr(t, rows.Scan(&id, &ended))
		out[id] = ended
	}

	noErr(t, rows.Err())

	return out
}

func TestTickStoresLandWaits(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	stale := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), stale, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.SetLandWaits(t.Context(), []int64{stale}, 1))
	ticks(t, r, 1)

	if got := storedLandWaits(t, r); len(got) != 1 || got[stale] == 0 {
		t.Fatalf("stored %v after the first tick, want the leftover wait of #%d ended", got, stale)
	}

	held := func(id int64, changed ...string) {
		t.Helper()

		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		in := &flow.Input{Item: i, Changed: changed}
		if kind := landAwayOf(t.Context(), r, in, &flow.Decision{Kind: flow.Land}); kind != flow.Hold {
			t.Fatalf("land of #%d answered %q, want it held", id, kind)
		}
	}

	queued, delayed, barred := groomedIssue(t, r), groomedIssue(t, r), groomedIssue(t, r)
	holder := takeLane(t, r)

	r.land.DelayLand(delayed)
	held(delayed)
	r.land.Hold(stale)
	held(queued)
	r.land.Release(stale)
	r.land.Yield(holder, 1)
	r.land.Yield(holder, 2)
	held(barred, "go.mod")
	r.storeLandWaits(t.Context(), r.landWait)

	got := storedLandWaits(t, r)
	if !maps.Equal(got, map[int64]int64{stale: got[stale], queued: 0, barred: 0}) {
		t.Fatalf("stored %v, want #%d and #%d waiting beside #%d and no row for #%d", got, queued, barred, stale, delayed)
	}

	for _, id := range []int64{holder, queued, delayed, barred} {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	}

	ticks(t, r, 1)

	if got = storedLandWaits(t, r); got[queued] == 0 || got[barred] == 0 {
		t.Fatalf("stored %v once the waits ended, want #%d and #%d ended", got, queued, barred)
	}

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	_, err = db.ExecContext(t.Context(), `UPDATE item_land_wait SET ended = 1 WHERE item = ?`, queued)
	noErr(t, err)
	ticks(t, r, 2)

	if got = storedLandWaits(t, r); got[queued] != 1 {
		t.Fatalf("stored %v after later ticks, want the end of #%d kept", got, queued)
	}
}

func TestAskingIssueFreesItsSlot(t *testing.T) {
	t.Parallel()

	r, _, ids, _ := askedIssue(t, 1)

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[1:]) {
		t.Fatalf("working %v, want #%d taken once #%d asks", got, ids[1], ids[0])
	}
}

func TestAnsweredIssueWaitsForASlot(t *testing.T) {
	t.Parallel()

	r, f, ids, ask := askedIssue(t, 1)
	ctx := t.Context()

	f.live = true

	ticks(t, r, 1)

	extra := groomedIssue(t, r)
	before, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	marker := filepath.Join(r.Worktree(ids[0]), "docs", "marker.md")
	put(t, marker, "kept\n")

	_, err = r.t.Answer(ctx, ask, "Answer", "go on")
	noErr(t, err)

	ticks(t, r, 3)

	i, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	_, _, waiting := r.Slots(tracker.KindIssue)
	if i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitSlot || !slices.Contains(waiting, ids[0]) {
		t.Fatalf("#%d: %s %+v, waiting %v; want waiting slot while #%d works", ids[0], i.State, i.Waiting, waiting, ids[1])
	}

	noErr(t, r.t.SetState(ctx, ids[1], tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	ticks(t, r, 1)

	i, err = r.t.Get(ctx, ids[0])
	noErr(t, err)

	if i.State != tracker.StateWorking || i.Attempt != before.Attempt || stateOf(t, r, extra) != tracker.StateGroomed {
		t.Fatalf("#%d: %s attempt %d (was %d), #%d %s; want the answered issue back first, same attempt",
			ids[0], i.State, i.Attempt, before.Attempt, extra, stateOf(t, r, extra))
	}

	if _, err = os.Stat(marker); err != nil {
		t.Fatalf("the worktree was recreated: %v", err)
	}
}

// slotWaiting files an issue that was answered out of asking and waits for a slot.
func slotWaiting(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{}))
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitSlot}))

	return id
}

// refusingAsks has the runner's move on every issue fail with a state refusal.
func refusingAsks(r *Runner) {
	stub(r).stepAsks = func(context.Context, int64) ([]tracker.StepAsk, error) {
		return nil, fmt.Errorf("%w: item is waiting", tracker.ErrState)
	}
}

func TestAdvanceOneStateMovedUnderTick(t *testing.T) {
	t.Parallel()

	r, _, ids, ask := askedIssue(t, 1)
	ctx := t.Context()
	keys, _ := sinkKeys(r)

	snapshot, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	_, err = r.t.Answer(ctx, ask, "Answer", "go on")
	noErr(t, err)

	if got := stateOf(t, r, ids[0]); got != tracker.StateWaiting {
		t.Fatalf("#%d is %s, want waiting", ids[0], got)
	}

	before := problems(t, r, ids[0])

	refusingAsks(r)
	r.advanceOne(hostCtx(t, r), &snapshot, true)

	if got := problems(t, r, ids[0]); len(*keys) != 0 || !slices.Equal(got, before) {
		t.Fatalf("errors %v, problems %q (were %q): want none new for an item that moved under the tick", *keys, got, before)
	}
}

func TestAdvanceOneStateRefusalReported(t *testing.T) {
	t.Parallel()

	r, _, ids, _ := askedIssue(t, 2)
	ctx := t.Context()
	keys, _ := sinkKeys(r)

	snapshot, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	before := problems(t, r, ids[0])

	refusingAsks(r)
	r.advanceOne(hostCtx(t, r), &snapshot, true)

	if got := problems(t, r, ids[0]); !slices.Equal(*keys, []string{"runner-advance"}) || len(got) != len(before)+1 {
		t.Fatalf("errors %v, problems %q (were %q): want one runner-advance and one new problem", *keys, got, before)
	}
}

// wantStepsKept wants id's coder the one open step and none stopped.
func wantStepsKept(t *testing.T, r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	open, err := r.t.OpenSteps(t.Context())
	if err != nil || len(open) != 1 || open[0].Item != id || len(f.stops) != 0 {
		t.Fatalf("open steps %+v %v, stops %v: want #%d's step running and none stopped", open, err, f.stops, id)
	}
}

func TestWaiterTakenAfterFinish(t *testing.T) {
	t.Parallel()

	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprintf("intake off %v", paused), func(t *testing.T) {
			t.Parallel()

			r, f, ids := groomedRunner(t, 2)
			f.live = true
			f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
			stub(r).aliveFn = func(*session.Session) bool { return true }
			r.Running().Slots[tracker.KindIssue] = 1

			ticks(t, r, 3)

			if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
				t.Fatalf("working %v; want #%d", got, ids[0])
			}

			waiter := slotWaiting(t, r)

			if paused {
				stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
			}

			ticks(t, r, 3)
			wantStepsKept(t, r, f, ids[0])

			noErr(t, r.t.SetState(t.Context(), ids[0], tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
			ticks(t, r, 2)

			// The slot waiter fills the one slot: the groomed one is not taken.
			if got := workingIDs(t, r, append(ids, waiter)); !slices.Equal(got, []int64{waiter}) || stateOf(t, r, ids[1]) != tracker.StateGroomed {
				t.Fatalf("working %v, #%d %s; want the waiter #%d resumed first", got, ids[1], stateOf(t, r, ids[1]), waiter)
			}
		})
	}
}

// answeredGrooms files an issue per title and runs each to a groom ask the user then answered Go.
func answeredGrooms(t *testing.T, r *Runner, f *fakeSessions, titles ...string) []int64 {
	t.Helper()

	ctx := t.Context()
	ids := make([]int64, 0, len(titles))

	for _, title := range titles {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		ids = append(ids, id)
	}

	g := groomed("docs/a.md")
	g.Groom.Asks = []string{"sure?"}
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["coder"] = ans(tracker.ResQuestion, &tracker.Output{Report: "?"})

	r.Running().Slots[tracker.KindIssue] = len(titles)
	ticks(t, r, 3*len(titles))

	for _, id := range ids {
		asks, err := r.t.Asks(ctx, id)
		if err != nil || len(asks) != 1 {
			t.Fatalf("#%d asks %+v %v", id, asks, err)
		}

		if _, err = r.t.Answer(ctx, asks[0].ID, "Go", ""); err != nil {
			t.Fatal(err)
		}
	}

	return ids
}

func TestRetryKeepsTheWorktree(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "lint"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs"}, func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}
	r.checks.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		fmt.Fprintln(out, "lint")

		return 1, nil
	}

	ticks(t, r, 12)

	if r.Held()[id] == "" {
		t.Fatalf("three failed checks are not held for the steward: %v", f.ran)
	}

	if got := problems(t, r, id); len(got) != 1 || !strings.HasPrefix(got[0], "needs you: ") {
		t.Fatalf("the held issue's problems: %q", got)
	}

	if err = r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepCode); err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(root, "docs", "c.md"), "fix on main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "fix on main")

	ran := len(f.ran)
	r.checks.Exec = r.checks.RunArgv

	ticks(t, r, 1)

	if got := f.ran[ran:]; len(got) == 0 || got[0] != "coder" || r.Held()[id] != "" {
		t.Fatalf("retry ran %v, held %q", got, r.Held()[id])
	}

	checkOnMain(t, r.Worktree(id), root)
}

// problems are the texts of the issue's problem events on the board, oldest first.
func problems(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	card, err := r.t.Issue(t.Context(), id)
	if errors.Is(err, tracker.ErrNoItem) {
		return nil
	}

	if err != nil {
		t.Fatal(err)
	}

	var out []string

	for i := range card.Events {
		e := &card.Events[i]

		if e.Kind == tracker.EventProblem {
			out = append(out, e.Text)
		}
	}

	return out
}

func TestProblemIsRecordedOncePerText(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	r.problem(ctx, id, "take: no room")
	r.problem(ctx, id, "take: no room")
	r.problem(ctx, id, "land:\nmain  moved")
	r.forget(ctx, id)
	r.problem(ctx, id, "take: no room")

	want := []string{"take: no room", "land: main moved", "take: no room"}
	if got := problems(t, r, id); !slices.Equal(got, want) {
		t.Fatalf("problems %q, want %q", got, want)
	}
}

func TestProblemRetriedAfterFailedWrite(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	tells := told(r)

	db, err := storetest.Open(t, r.paths)
	if err != nil {
		t.Fatal(err)
	}

	r.t = tracker.New(db)

	var ids [3]int64
	for k := range ids {
		if ids[k], err = r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"}); err != nil {
			t.Fatal(err)
		}
	}

	for _, q := range []string{`CREATE TABLE feed_gate (down INTEGER)`,
		`CREATE TRIGGER feed_down BEFORE INSERT ON event WHEN EXISTS (SELECT 1 FROM feed_gate) BEGIN SELECT RAISE(ABORT, 'feed down'); END`,
		`INSERT INTO feed_gate VALUES (1)`} {
		if _, err = db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	if !r.problem(ctx, ids[0], "take: no room") {
		t.Fatal("a failed write is still a new problem")
	}

	r.problem(ctx, ids[1], "take: forgotten")
	r.problem(ctx, ids[2], "take: unstuck")
	r.RetryProblems(ctx)
	r.unflag(ctx, ids[0])
	r.forget(ctx, ids[1])
	r.unstick(ctx, ids[2])
	r.handOver(ctx, ids[0], "stuck", "")

	if _, err = db.ExecContext(ctx, `DELETE FROM feed_gate`); err != nil {
		t.Fatal(err)
	}

	r.handOver(ctx, ids[0], "stuck", "")

	if len(*tells) != 1 {
		t.Fatalf("told %q, want one notice while the text was pending", *tells)
	}

	r.RetryProblems(ctx)
	r.RetryProblems(ctx)

	got := [][]string{problems(t, r, ids[0]), problems(t, r, ids[1]), problems(t, r, ids[2])}
	if want := [][]string{{"take: no room", "needs you: stuck"}, nil, nil}; !reflect.DeepEqual(got, want) {
		t.Fatalf("problems %q, want %q", got, want)
	}

	if told := []string{fmt.Sprintf("#%d needs you: stuck", ids[0])}; !slices.Equal(*tells, told) {
		t.Fatalf("told %q, want %q", *tells, told)
	}
}

// waitingOn is an issue waiting on a new dep, which it returns too.
func waitingOn(t *testing.T, r *Runner) (id, dep int64) {
	t.Helper()
	ctx := t.Context()

	dep, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "dep"})
	if err != nil {
		t.Fatal(err)
	}

	id, err = r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "waiter"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("docs/a.md").Groom
	g.Deps = []int64{dep}

	if err = r.t.PutGroom(ctx, id, tracker.RoleLead, g); err != nil {
		t.Fatal(err)
	}

	if stateOf(t, r, id) != tracker.StateWaiting {
		t.Fatalf("issue is %s, want waiting", stateOf(t, r, id))
	}

	return id, dep
}

func TestTickReleasesWaitingIssue(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id, dep := waitingOn(t, r)

	if err := r.t.PutGroom(ctx, dep, tracker.RoleLead, groomed("docs/b.md").Groom); err != nil {
		t.Fatal(err)
	}

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		if err := r.t.SetState(ctx, dep, tracker.RolePatrol, to, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}

	ticks(t, r, 1)

	if got := stateOf(t, r, id); got != tracker.StateWorking {
		t.Fatalf("released issue is %s, want working", got)
	}
}

func TestTickFlagsWontfixDep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	tells := told(r)
	id, dep := waitingOn(t, r)

	if err := r.t.SetState(t.Context(), dep, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 2)

	text := fmt.Sprintf("waiting on #%d, which is wontfix", dep)
	if got := problems(t, r, id); !slices.Equal(got, []string{"needs you: " + text}) {
		t.Fatalf("problems %q, want %q", got, "needs you: "+text)
	}

	if want := fmt.Sprintf("#%d needs you: %s", id, text); !slices.Equal(*tells, []string{want}) {
		t.Fatalf("told %q, want %q", *tells, want)
	}

	if got := stateOf(t, r, id); got != tracker.StateWaiting {
		t.Fatalf("issue is %s, want waiting", got)
	}
}

func TestReloadKeepsStuckDepQuiet(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id, dep := waitingOn(t, r)

	if err := r.t.SetState(t.Context(), dep, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 1)

	again := restub(r, f, &Config{}, func(st *stubs) {
		st.settings = func(string) (string, error) { return "settings.json", nil }
	})
	f.r = again
	tells := told(again)

	ticks(t, again, 2)

	if got := problems(t, again, id); len(got) != 1 {
		t.Fatalf("problems %q, want one", got)
	}

	if len(*tells) != 0 {
		t.Fatalf("told %q, want nothing", *tells)
	}
}

// filedWaiter is an issue waiting on a dep both filed with it and in its accepted triage, and the dep.
func filedWaiter(t *testing.T, r *Runner) (id, dep int64) {
	t.Helper()

	ctx := t.Context()
	file := func(n *tracker.NewItem) int64 {
		i, err := r.t.File(ctx, n)
		noErr(t, err)

		return i
	}

	dep = file(&tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "dep"})
	id = file(&tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "waiter", Deps: []int64{dep}})

	st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "ok", Deps: []int64{dep}}})
	noErr(t, err)

	g := groomed("docs/a.md").Groom
	noErr(t, r.triageLinks(ctx, id, g))

	if !slices.Equal(g.Deps, []int64{dep}) {
		t.Fatalf("before the drop deps %v, want [%d]", g.Deps, dep)
	}

	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))

	return id, dep
}

func TestFirstGroomDepsHoldTheIssue(t *testing.T) {
	t.Parallel()

	for name, verified := range map[string]bool{"landed": false, "verified": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := t.Context()
			dep := groomedIssue(t, r)
			id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "waiter"})
			noErr(t, err)

			st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
			noErr(t, err)

			_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResAccept,
				Output: tracker.Output{Report: "ok", Related: []int64{dep}}})
			noErr(t, err)

			refusesDep(t, r, id, dep+1000)
			refusesDep(t, r, id, id)

			end := &tracker.End{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}
			end.Output.Deps = []int64{dep}
			want := tracker.StateGroomed

			if verified {
				end.Output.Verified, want = []int64{dep}, tracker.StateWaiting
			}

			noErr(t, r.applyGroom(ctx, &tracker.Step{Item: id}, end))

			var g tracker.Groom
			noErr(t, r.t.LatestInto(ctx, id, tracker.DocGroom, &g))

			if !slices.Equal(g.Deps, []int64{dep}) || stateOf(t, r, id) != tracker.StateWaiting {
				t.Fatalf("deps %v, issue %s, want waiting on %d", g.Deps, stateOf(t, r, id), dep)
			}

			moveDep(t, r, dep, id, tracker.StateWorking, tracker.StateWaiting)
			moveDep(t, r, dep, id, tracker.StateLanded, want)
			moveDep(t, r, dep, id, tracker.StateDone, tracker.StateGroomed)

			steps, err := r.t.Steps(ctx, id, 0)
			noErr(t, err)

			if len(steps) != 1 {
				t.Fatalf("steps %+v, want the triage only", steps)
			}
		})
	}
}

// refusesDep wants a first groom of id naming dep refused with an error that says why.
func refusesDep(t *testing.T, r *Runner, id, dep int64) {
	t.Helper()

	end := &tracker.End{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}
	end.Output.Deps = []int64{dep}

	why := strconv.FormatInt(dep, 10)
	if dep == id {
		why = "itself"
	}

	err := r.applyGroom(t.Context(), &tracker.Step{Item: id}, end)
	if err == nil || !strings.Contains(err.Error(), why) || stateOf(t, r, id) == tracker.StateGroomed {
		t.Fatalf("dep %d: error %v, issue %s", dep, err, stateOf(t, r, id))
	}
}

// moveDep moves dep to a state, releases deps and wants the waiter in want.
func moveDep(t *testing.T, r *Runner, dep, waiter int64, to, want tracker.State) {
	t.Helper()

	noErr(t, r.t.SetState(t.Context(), dep, tracker.RolePatrol, to, tracker.Waiting{}))

	_, err := r.t.ReleaseDeps(t.Context())
	noErr(t, err)

	if got := stateOf(t, r, waiter); got != want {
		t.Fatalf("dep %s: waiter %s, want %s", to, got, want)
	}
}

func TestTriageLinksVerified(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	file := func(title string, deps ...int64) int64 {
		i, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title, Deps: deps})
		noErr(t, err)

		return i
	}

	first, second, stray := file("first"), file("second"), file("stray")
	id := file("waiter", first, second)

	st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResAccept,
		Output: tracker.Output{Report: "ok", Deps: []int64{first}, Verified: []int64{first, stray}}})
	noErr(t, err)

	step := &tracker.Step{Item: id}
	end := &tracker.End{Result: tracker.ResGroomed,
		Output: tracker.Output{Report: "ok", Groom: groomed("docs/a.md").Groom, Verified: []int64{second, stray}}}
	end.Output.Groom.Deps = []int64{second}

	noErr(t, r.applyGroom(ctx, step, end))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if !slices.Equal(i.Verified, []int64{first, second}) {
		t.Fatalf("verified %v, want [%d %d]", i.Verified, first, second)
	}
}

func TestRegroomKeepsDepDroppedThroughMerged(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	file := func(n *tracker.NewItem) int64 {
		i, err := r.t.File(ctx, n)
		noErr(t, err)

		return i
	}

	dead := file(&tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "dead"})
	merged := file(&tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "merged"})
	id := file(&tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "waiter", Deps: []int64{merged}})

	noErr(t, r.t.Merge(ctx, merged, dead, tracker.RoleSteward))

	st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "ok", Deps: []int64{merged}}})
	noErr(t, err)

	g := groomed("docs/a.md").Groom
	g.Deps = []int64{merged}

	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))
	noErr(t, r.t.SetState(ctx, dead, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.DropDep(ctx, id, dead, tracker.AuthorUser, "not needed"))

	g = groomed("docs/a.md").Groom
	noErr(t, r.triageLinks(ctx, id, g))

	if len(g.Deps) != 0 || !slices.Equal(g.DroppedDeps, []int64{dead}) {
		t.Fatalf("deps %v dropped %v, want none and [%d]", g.Deps, g.DroppedDeps, dead)
	}
}

func TestRegroomKeepsDroppedDep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id, dep := filedWaiter(t, r)

	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.DropDep(ctx, id, dep, tracker.AuthorUser, "not needed"))

	g := groomed("docs/a.md").Groom
	g.Deps = []int64{dep}
	noErr(t, r.triageLinks(ctx, id, g))

	if len(g.Deps) != 0 || !slices.Equal(g.DroppedDeps, []int64{dep}) {
		t.Fatalf("deps %v dropped %v, want none and [%d]", g.Deps, g.DroppedDeps, dep)
	}

	amended := groomed("docs/a.md").Groom
	amended.Cause = "rewritten"

	end := &tracker.End{Result: tracker.ResGroomed, Output: tracker.Output{Report: "rewrote", Groom: amended}}
	noErr(t, r.applyAmend(ctx, id, end))

	var now tracker.Groom
	noErr(t, r.t.LatestInto(ctx, id, tracker.DocGroom, &now))

	if !slices.Equal(now.DroppedDeps, []int64{dep}) {
		t.Fatalf("dropped %v after the amend, want [%d]", now.DroppedDeps, dep)
	}
}

func TestApplyAmendKeepsDroppedAndAddsDeps(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id, dropped := filedWaiter(t, r)

	noErr(t, r.t.SetState(ctx, dropped, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.DropDep(ctx, id, dropped, tracker.AuthorUser, "not needed"))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	extra, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "extra"})
	noErr(t, err)

	amended := groomed("docs/a.md").Groom
	end := &tracker.End{Result: tracker.ResGroomed,
		Output: tracker.Output{Report: "waits", Groom: amended, Deps: []int64{extra, dropped}}}
	noErr(t, r.applyAmend(ctx, id, end))

	var now tracker.Groom
	noErr(t, r.t.LatestInto(ctx, id, tracker.DocGroom, &now))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if !slices.Equal(now.Deps, []int64{extra}) || !slices.Equal(now.DroppedDeps, []int64{dropped}) ||
		i.State != tracker.StateWaiting || i.Waiting.Ref != fmt.Sprintf("#%d", extra) {
		t.Fatalf("deps %v dropped %v, issue %+v", now.Deps, now.DroppedDeps, i)
	}
}

func TestRewrittenCardRecodes(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	step := steppedClock(r)
	id := groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	step()

	code, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(ctx, code.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Report: "ok"}})
	noErr(t, err)

	next := func() flow.Decision {
		t.Helper()

		i, gerr := r.t.Get(ctx, id)
		noErr(t, gerr)

		in, ierr := r.Input(ctx, &i)
		noErr(t, ierr)

		return flow.Next(in)
	}

	if d := next(); d.Step == tracker.StepCode {
		t.Fatalf("before the amend: %+v", d)
	}

	step()

	amended := groomed("docs/b.md").Groom
	amended.DoneWhen = append(amended.DoneWhen, "works anew")
	noErr(t, r.applyAmend(ctx, id, &tracker.End{Result: tracker.ResGroomed,
		Output: tracker.Output{Report: "rewrote", Groom: amended}}))

	if d := next(); d.Kind != flow.Launch || d.Step != tracker.StepCode {
		t.Fatalf("after the amend: %+v, want code", d)
	}
}

// landNew takes a new issue to landed.
func landNew(t *testing.T, r *Runner, id int64) {
	t.Helper()

	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groomed("docs/a.md").Groom))

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded} {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, to, tracker.Waiting{}))
	}
}

func landAndRelease(t *testing.T, r *Runner, id int64) {
	t.Helper()

	landNew(t, r, id)

	_, err := r.t.ReleaseDeps(t.Context())
	noErr(t, err)
}

func TestResumedPastDepStaysOut(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	first, second, third, id := fileIssue(t, r), fileIssue(t, r), fileIssue(t, r), fileIssue(t, r)

	g := groomed("docs/a.md").Groom
	g.Deps = []int64{first, second}
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))
	noErr(t, r.Resume(ctx, id))
	r.flights.Wait()

	brief, err := r.t.Brief(ctx, id, tracker.RoleLead)
	noErr(t, err)

	if strings.Contains(brief, "\ndeps: ") {
		t.Fatalf("the brief lists passed deps:\n%s", brief)
	}

	wantState(t, r, id, tracker.StateWorking)

	var was tracker.Groom
	noErr(t, r.t.LatestInto(ctx, id, tracker.DocGroom, &was))

	_, err = r.t.Amend(ctx, id, tracker.RoleSteward, &was, []int64{third})
	noErr(t, err)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.Waiting.Ref != fmt.Sprintf("#%d", third) {
		t.Fatalf("issue %s %+v, want waiting on #%d alone", i.State, i.Waiting, third)
	}

	landAndRelease(t, r, third)
	wantState(t, r, id, tracker.StateGroomed)
	landAndRelease(t, r, first)
	wantState(t, r, id, tracker.StateGroomed)
}

func TestAmendDropsUnnamedOpenDep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	open, done, landed, extra, id := fileIssue(t, r), fileIssue(t, r), fileIssue(t, r), fileIssue(t, r), fileIssue(t, r)

	landNew(t, r, done)
	noErr(t, r.t.SetState(ctx, done, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}))
	landNew(t, r, landed)

	g := groomed("docs/a.md").Groom
	g.Deps = []int64{open, done, landed}
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	end := &tracker.End{Result: tracker.ResGroomed,
		Output: tracker.Output{Report: "rewrote", Groom: groomed("docs/a.md").Groom, Deps: []int64{extra}}}
	noErr(t, r.applyAmend(ctx, id, end))

	var now tracker.Groom
	noErr(t, r.t.LatestInto(ctx, id, tracker.DocGroom, &now))

	if !slices.Equal(now.Deps, []int64{done, landed, extra}) {
		t.Fatalf("deps %v, want [%d %d %d]", now.Deps, done, landed, extra)
	}

	landAndRelease(t, r, extra)
	wantState(t, r, id, tracker.StateGroomed)
}

func TestRegroomSkipsPassedDep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id, dep := filedWaiter(t, r)

	noErr(t, r.t.PassWaited(ctx, id))

	g := groomed("docs/a.md").Groom
	noErr(t, r.triageLinks(ctx, id, g))

	if len(g.Deps) != 0 || len(g.DroppedDeps) != 0 {
		t.Fatalf("deps %v dropped %v, want none", g.Deps, g.DroppedDeps)
	}

	noErr(t, r.triageLinks(ctx, id, g, dep))

	if !slices.Equal(g.Deps, []int64{dep}) {
		t.Fatalf("named again deps %v, want [%d]", g.Deps, dep)
	}
}

func TestAmendBackWithDepWaits(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	dep, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "dep"})
	noErr(t, err)

	st := &tracker.Step{Item: id, Attempt: 1, Step: tracker.StepGroom}
	end := &tracker.End{Result: tracker.ResBack, Output: tracker.Output{Report: "needs dep", Deps: []int64{dep}}}
	noErr(t, r.applyGroom(ctx, st, end))

	var now tracker.Groom
	noErr(t, r.t.LatestInto(ctx, id, tracker.DocGroom, &now))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if end.Result != tracker.ResGroomed || end.Output.Groom != nil {
		t.Fatalf("step ended %s with groom %v, want groomed without one", end.Result, end.Output.Groom)
	}

	if !slices.Equal(now.Deps, []int64{dep}) || now.DoneWhen[0] != "works" ||
		i.State != tracker.StateWaiting || i.Waiting.Ref != fmt.Sprintf("#%d", dep) {
		t.Fatalf("deps %v, issue %+v", now.Deps, i)
	}
}

func TestAmendBackWithDoneDepStaysBack(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id, dep := groomedIssue(t, r), groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	st := &tracker.Step{Item: id, Attempt: 1, Step: tracker.StepGroom}
	end := &tracker.End{Result: tracker.ResBack, Output: tracker.Output{Report: "stale", Deps: []int64{dep}}}
	noErr(t, r.applyGroom(ctx, st, end))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if end.Result != tracker.ResBack || len(end.Output.Deps) != 0 || i.State != tracker.StateWorking {
		t.Fatalf("step ended %s with deps %v, issue %s", end.Result, end.Output.Deps, i.State)
	}
}

func TestDropKeepsIssueFiles(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	if err != nil {
		t.Fatal(err)
	}

	upload := filepath.Join(r.ItemDir(id), "files", "now.png")
	put(t, upload, "png")

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "stuck"})

	ticks(t, r, 3)

	dropped := droppedLanes(r)

	if err = r.Drop(ctx, id); err != nil {
		t.Fatal(err)
	}

	if _, err = os.Stat(upload); err != nil {
		t.Fatalf("drop lost the upload: %v", err)
	}

	requireDropped(t, *dropped, Lane(id))

	if _, err = os.Stat(r.Worktree(id)); err == nil {
		t.Fatal("drop kept the worktree")
	}
}

// settleComments ages every comment past the window a user comment waits before it is filed.
func settleComments(t *testing.T, r *Runner) {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(), `UPDATE delivery SET at = at - 60 WHERE channel = 'item'`); err != nil {
		t.Fatal(err)
	}
}

// childrenOf are the issues filed with parent id as their parent.
func childrenOf(t *testing.T, r *Runner, id int64) []tracker.Item {
	t.Helper()

	all, err := r.t.List(t.Context(), tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	if err != nil {
		t.Fatal(err)
	}

	return slices.DeleteFunc(all, func(i tracker.Item) bool { return i.Parent != id })
}

func wontfixIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "no"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.t.SetState(t.Context(), id, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	return id
}

// declineChildren has the steward answer a triage with wontfix and the lead send an issue back.
func declineChildren(f *fakeSessions) {
	f.answers[tracker.RoleSteward] = ans(tracker.ResWontfix, &tracker.Output{Report: "by design"})
	f.answers["lead"] = ans(tracker.ResBack, &tracker.Output{Report: "does not reproduce"})
}

func TestCommentOnSettledIssueFilesChild(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	declineChildren(f)

	done := doneIssue(t, r)

	first := comment(t, r, done, tracker.AuthorUser, "why is it slow?\nsee the file", 0)

	err := r.t.Attach(t.Context(), r.paths.Work, done, tracker.Owner{Comment: first}, nil,
		[]tracker.Blob{{Name: "trace.txt", Data: []byte("slow")}})
	if err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 1)

	if kids := childrenOf(t, r, done); len(kids) != 0 {
		t.Fatalf("a fresh comment filed %v", kids)
	}

	settleComments(t, r)
	ticks(t, r, 1)

	kids := childrenOf(t, r, done)
	if len(kids) != 1 {
		t.Fatalf("children of #%d: %v", done, kids)
	}

	k := kids[0]

	wantBody := fmt.Sprintf("why is it slow?\nsee the file\n\nFiled from comment %d on #%d", first, done)
	if k.Title != "why is it slow?" || k.Body != wantBody || k.Origin != tracker.OriginUser || k.State != tracker.StateNew {
		t.Fatalf("child %+v", k)
	}

	wantFile(t, r, k.ID, "trace.txt", "slow")
	wantReply(t, r, done, first, k.ID)
}

// wantReply checks patrol's reply to the comment names the child.
func wantReply(t *testing.T, r *Runner, id, cid, child int64) {
	t.Helper()

	talk, err := r.t.Comments(t.Context(), id)
	if err != nil || len(talk) != 2 || talk[1].Author != tracker.RolePatrol || talk[1].ReplyTo != cid ||
		!strings.Contains(talk[1].Body, fmt.Sprintf("#%d", child)) {
		t.Fatalf("conversation %+v, %v", talk, err)
	}
}

// wantFile checks the item holds one document of that name and content.
func wantFile(t *testing.T, r *Runner, id int64, name, content string) {
	t.Helper()

	arts, err := r.t.Artifacts(t.Context(), id)
	if err != nil || len(arts) != 1 || arts[0].Kind != tracker.ArtDoc || arts[0].Label != name {
		t.Fatalf("files of #%d: %+v, %v", id, arts, err)
	}

	if data, rerr := os.ReadFile(arts[0].Path); rerr != nil || string(data) != content {
		t.Fatalf("file %q, %v", data, rerr)
	}
}

func TestSettledIssueFilesEachCommentOnceAndStays(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	declineChildren(f)

	var told []string

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	done, lost := doneIssue(t, r), wontfixIssue(t, r)

	comment(t, r, done, tracker.AuthorUser, "why is it slow?", 0)
	comment(t, r, lost, tracker.AuthorUser, "reopen this", 0)
	comment(t, r, lost, tracker.RoleSteward, "an earlier reply", 0)

	settleComments(t, r)
	ticks(t, r, 4)

	if len(childrenOf(t, r, done)) != 1 || len(childrenOf(t, r, lost)) != 1 {
		t.Fatalf("children: %v %v", childrenOf(t, r, done), childrenOf(t, r, lost))
	}

	if stateOf(t, r, done) != tracker.StateDone || stateOf(t, r, lost) != tracker.StateWontfix || len(told) != 0 {
		t.Fatalf("states %s %s, told %q", stateOf(t, r, done), stateOf(t, r, lost), told)
	}

	comment(t, r, done, tracker.AuthorUser, "and another thing", 0)
	settleComments(t, r)
	ticks(t, r, 2)

	if len(childrenOf(t, r, done)) != 2 || len(childrenOf(t, r, lost)) != 1 {
		t.Fatalf("a later comment filed %v %v", childrenOf(t, r, done), childrenOf(t, r, lost))
	}

	if err := r.Drop(t.Context(), done); err != nil || stateOf(t, r, done) != tracker.StateGroomed {
		t.Fatalf("dropped done issue: %s, %v", stateOf(t, r, done), err)
	}
}

func TestCommentOnMergedIssueReachesTheSteward(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	var told []string

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	file := func(title string) int64 {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	into, id := file("keep"), file("dup")
	if err := r.t.Merge(ctx, id, into, tracker.RoleSteward); err != nil {
		t.Fatal(err)
	}

	cid := comment(t, r, id, tracker.AuthorUser, "one more thing", 0)

	settleComments(t, r)
	ticks(t, r, 3)

	want := fmt.Sprintf("#%d needs you: user comment", id)
	if !slices.Equal(told, []string{want}) || r.Held()[id] != "user comment" {
		t.Fatalf("told %q, held %v", told, r.Held())
	}

	if got := problems(t, r, id); !slices.Equal(got, []string{"needs you: user comment"}) {
		t.Fatalf("problems %q", got)
	}

	if kids := childrenOf(t, r, id); len(kids) != 0 {
		t.Fatalf("a merged issue filed %v", kids)
	}

	comment(t, r, id, tracker.RoleSteward, "merged already", cid)
	ticks(t, r, 1)

	if _, held := r.Held()[id]; held {
		t.Fatalf("answered issue held: %v", r.Held())
	}
}

// askedChild is a child of a done issue whose triage the steward declined: it waits asking for the user.
func askedChild(t *testing.T, r *Runner, f *fakeSessions) tracker.Item {
	t.Helper()

	declineChildren(f)

	parent := doneIssue(t, r)
	comment(t, r, parent, tracker.AuthorUser, "is this a bug?", 0)
	settleComments(t, r)
	ticks(t, r, 4)

	kids := childrenOf(t, r, parent)
	if len(kids) != 1 {
		t.Fatalf("children %v", kids)
	}

	return kids[0]
}

func waitingAsk(t *testing.T, r *Runner, id int64) tracker.Ask {
	t.Helper()

	asks, err := r.t.Asks(t.Context(), id)
	if err != nil || len(asks) == 0 || asks[len(asks)-1].Answered != 0 {
		t.Fatalf("asks of #%d: %+v, %v", id, asks, err)
	}

	return asks[len(asks)-1]
}

func TestChildTriageWontfixAsks(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	child := askedChild(t, r, f)

	if child.State != tracker.StateAsking {
		t.Fatalf("child %s, want asking", child.State)
	}

	ask := waitingAsk(t, r, child.ID)
	keys := []string{ask.Options[0].Key, ask.Options[1].Key}

	if ask.Question != "by design" || !slices.Equal(keys, []string{"Answer", "Drop"}) {
		t.Fatalf("ask %q %q", ask.Question, keys)
	}

	ticks(t, r, 3)

	if got := problems(t, r, child.ID); len(got) != 0 {
		t.Fatalf("problems of an asking child: %q", got)
	}
}

func TestChildAnswerReturnsToTriage(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	child := askedChild(t, r, f)
	ask := waitingAsk(t, r, child.ID)

	if _, err := r.t.Answer(t.Context(), ask.ID, "Answer", "it crashes for me"); err != nil || stateOf(t, r, child.ID) != tracker.StateNew {
		t.Fatalf("answered child: %s, %v", stateOf(t, r, child.ID), err)
	}

	ticks(t, r, 3)

	if got := strings.Fields(stepSeq(t, r, child.ID)); !slices.Equal(got, []string{"triage:wontfix", "triage:wontfix"}) {
		t.Fatalf("steps %q", got)
	}

	last := f.prompts[tracker.RoleSteward][len(f.prompts[tracker.RoleSteward])-1]
	if !strings.Contains(last, "it crashes for me") {
		t.Fatalf("the second triage brief lacks the answer:\n%s", last)
	}

	if stateOf(t, r, child.ID) != tracker.StateAsking || waitingAsk(t, r, child.ID).ID == ask.ID {
		t.Fatalf("a second wontfix did not ask again: %s", stateOf(t, r, child.ID))
	}
}

func TestChildDropClosesWontfix(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	child := askedChild(t, r, f)

	if _, err := r.t.Answer(t.Context(), waitingAsk(t, r, child.ID).ID, "Drop", ""); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 2)

	if got := stateOf(t, r, child.ID); got != tracker.StateWontfix {
		t.Fatalf("dropped child %s", got)
	}

	if got := problems(t, r, child.ID); len(got) != 0 {
		t.Fatalf("problems of a dropped child: %q", got)
	}
}

func TestDropClosesWithFullPool(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.answers["lead"] = ans(tracker.ResWontfix, &tracker.Output{Report: "done already?", Unsure: true})
	id := fileIssue(t, r)

	ticks(t, r, 4)

	ask := waitingAsk(t, r, id).ID
	steps := stepSeq(t, r, id)

	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = 1
	other := groomedIssue(t, r)

	ticks(t, r, 3)
	wantStepsKept(t, r, f, other)

	_, err := r.t.Answer(t.Context(), ask, "Drop", "")
	noErr(t, err)

	ticks(t, r, 1)

	if got := stateOf(t, r, id); got != tracker.StateWontfix {
		t.Fatalf("dropped issue %s with a full pool", got)
	}

	if got := stepSeq(t, r, id); got != steps {
		t.Fatalf("steps %q, before the answer %q", got, steps)
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems of a dropped issue: %q", got)
	}

	if n := len(f.prompts[tracker.RoleSteward]); n != 1 || r.Held()[id] != "" {
		t.Fatalf("steward ran %d times, held %q: want its triage alone and no handover", n, r.Held()[id])
	}

	wantStepsKept(t, r, f, other)
}

func TestAnswerGroomWontfixRegrooms(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.answers["lead"] = ans(tracker.ResWontfix, &tracker.Output{Report: "done already?", Unsure: true})
	id := fileIssue(t, r)

	ticks(t, r, 4)

	first := waitingAsk(t, r, id).ID
	if _, err := r.t.Answer(t.Context(), first, "Answer", "it still crashes"); err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, r, id); got != tracker.StateNew {
		t.Fatalf("answered issue %s", got)
	}

	ticks(t, r, 3)

	want := "triage:accept" + strings.Repeat(" groom:wontfix", 2)
	if got := stepSeq(t, r, id); got != want {
		t.Fatalf("steps %q", got)
	}

	lead := f.prompts["lead"]
	if last := lead[len(lead)-1]; !strings.Contains(last, "it still crashes") {
		t.Fatalf("the regroom brief:\n%s", last)
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems: %q", got)
	}

	if held := r.Held()[id]; held != "" || len(f.prompts[tracker.RoleSteward]) != 1 {
		t.Fatalf("held %q, steward ran %d times: want no handover", held, len(f.prompts[tracker.RoleSteward]))
	}

	if next := waitingAsk(t, r, id).ID; next == first {
		t.Fatalf("no new ask after the regroom")
	}
}

func TestChildAcceptedAfterAnswerGoesToGroom(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	child := askedChild(t, r, f)

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept, &tracker.Output{Report: "a bug after all"})

	if _, err := r.t.Answer(t.Context(), waitingAsk(t, r, child.ID).ID, "Answer", "it crashes for me"); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 4)

	if got := stepSeq(t, r, child.ID); !strings.HasPrefix(got, "triage:wontfix triage:accept groom:") {
		t.Fatalf("steps %q", got)
	}
}

func TestTriageWontfixClosesAnIssueWithoutAUserParent(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	parent := doneIssue(t, r)

	file := func(origin string, parent int64) int64 {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: origin, Parent: parent, Title: "t"})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	plain, byTheSteward := file(tracker.OriginUser, 0), file(tracker.OriginSteward, parent)

	ticks(t, r, 6)

	for _, id := range []int64{plain, byTheSteward} {
		if got := stateOf(t, r, id); got != tracker.StateWontfix {
			t.Errorf("#%d %s, want wontfix", id, got)
		}
	}
}

func doneIssue(t *testing.T, r *Runner) int64 {
	t.Helper()
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.t.PutGroom(ctx, id, tracker.RoleLead, groomed("docs/a.md").Groom); err != nil {
		t.Fatal(err)
	}

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		if err = r.t.SetState(ctx, id, tracker.RolePatrol, to, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}

	return id
}

func comment(t *testing.T, r *Runner, id int64, author, body string, replyTo int64) int64 {
	t.Helper()

	cid, err := r.t.AddComment(t.Context(), id, author, body, replyTo)
	if err != nil {
		t.Fatal(err)
	}

	return cid
}

func stateOf(t *testing.T, r *Runner, id int64) tracker.State {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	return i.State
}

// conflictLane makes a lane whose edit of docs/a.md conflicts with a later commit on main.
func conflictLane(t *testing.T, r *Runner, root string) int64 {
	t.Helper()

	id := takeLane(t, r)

	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "lane\n")
	mainEdits(t, root)

	return id
}

// commitLane makes the lane's next commit: each file holds its own name.
func commitLane(t *testing.T, r *Runner, id int64, files ...string) {
	t.Helper()

	wt := r.Worktree(id)

	for _, f := range files {
		put(t, filepath.Join(wt, f), f+"\n")
	}

	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane "+files[0])
}

// takeLane takes a new issue and returns its id.
func takeLane(tb testing.TB, r *Runner) int64 {
	tb.Helper()

	ctx := hostCtx(tb, r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		tb.Fatal(err)
	}

	i, err := r.t.Get(ctx, id)
	if err != nil {
		tb.Fatal(err)
	}

	if err = r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}); err != nil {
		tb.Fatal(err)
	}

	if err = r.Take(ctx, &i); err != nil {
		tb.Fatal(err)
	}

	return id
}

func mainEdits(t *testing.T, root string) {
	t.Helper()

	put(t, filepath.Join(root, "docs", "a.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")
}

// checkConflict says err is a conflict on docs/a.md left in the worktree: markers, an unmerged index, no rebase running.
func checkConflict(t *testing.T, r *Runner, root string, id int64, err error) {
	t.Helper()

	ce, ok := errors.AsType[*ConflictError](err)
	if !ok || !errors.Is(err, ErrConflict) || !slices.Equal(ce.Files, []string{"docs/a.md"}) {
		t.Fatalf("error %v, want a conflict on docs/a.md", err)
	}

	wt := r.Worktree(id)

	if got := git(t, wt, "diff", "--name-only", "--diff-filter=U"); got != "docs/a.md" {
		t.Fatalf("unmerged files %q", got)
	}

	if data, rerr := os.ReadFile(filepath.Join(wt, "docs", "a.md")); rerr != nil || !hasMarkers(data) {
		t.Fatalf("no conflict markers: %q %v", data, rerr)
	}

	if git(t, wt, "rev-parse", "HEAD") != git(t, root, "rev-parse", "main") {
		t.Fatal("the worktree is not at main")
	}

	for _, name := range []string{"rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "sequencer"} {
		if inGitDir(t, wt, name) {
			t.Fatalf("%s in progress", name)
		}
	}
}

func inGitDir(t *testing.T, wt, name string) bool {
	t.Helper()

	p := git(t, wt, "rev-parse", "--git-path", name)
	if !filepath.IsAbs(p) {
		p = filepath.Join(wt, p)
	}

	_, err := os.Stat(p)

	return err == nil
}

func TestRefreshRefusesUnmergedWorktree(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := conflictLane(t, r, root)

	checkConflict(t, r, root, id, r.refresh(t.Context(), id))

	wt := r.Worktree(id)
	head := git(t, wt, "rev-parse", "HEAD")

	checkConflict(t, r, root, id, r.refresh(t.Context(), id))

	if got := git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Fatalf("refresh wrote a commit: %s, was %s", got, head)
	}
}

// checksRetried is an issue whose lane edits docs/<name>.md and whose next move is checks, refreshed onto main.
func checksRetried(t *testing.T, r *Runner, name string) int64 {
	t.Helper()

	id := takeLane(t, r)

	put(t, filepath.Join(r.Worktree(id), "docs", name+".md"), "lane\n")
	retryAfterCode(t, r, id)

	return id
}

// tickHoldingMain ticks while the test holds the main lock, as a land moving main does, and fails when the tick waits
// for it; release lets the lock go.
func tickHoldingMain(t *testing.T, r *Runner) (release func()) {
	t.Helper()

	unlock, err := r.lockMain()
	noErr(t, err)

	once := sync.OnceFunc(unlock)
	t.Cleanup(once)

	done := make(chan struct{})

	go func() {
		r.Tick(hostCtx(t, r))
		close(done)
	}()

	if !testkit.Await(t, "the tick returns without waiting for a refresh", done) {
		once()
		t.FailNow()
	}

	readsSettled(t, r)

	return once
}

// readsSettled waits until each lane read the tick left to a flight has moved its issue.
func readsSettled(t *testing.T, r *Runner) {
	t.Helper()

	testkit.Eventually(t, "the lane reads settle", func() bool {
		r.toldMu.Lock()
		defer r.toldMu.Unlock()

		return len(r.reads)+len(r.readEnds) == 0
	})
}

func flying(r *Runner, id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.inflight[id]
}

// wantChecksOnMain wants the issue's checks to have run on a lane that sits on main's head with its edit kept.
func wantChecksOnMain(t *testing.T, r *Runner, root string, id int64, file string) {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	head := git(t, root, "rev-parse", mainBranch)
	last := steps[len(steps)-1]

	if last.Step != tracker.StepChecks || last.Base != head {
		t.Fatalf("#%d last step %s on base %q, want checks on main %s", id, last.Step, last.Base, head)
	}

	wt := r.Worktree(id)

	if base := git(t, wt, "merge-base", mainBranch, "HEAD"); base != head {
		t.Errorf("#%d lane sits on %s, want %s", id, base, head)
	}

	if got := git(t, wt, "diff", "--name-only", mainBranch); got != file {
		t.Errorf("#%d lane changes %q, want %s", id, got, file)
	}
}

func TestRefreshRunsBeforeChecksOutsideTheTick(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := checksRetried(t, r, "b")

	put(t, filepath.Join(root, "docs", "c.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	release := tickHoldingMain(t, r)

	if !flying(r, id) {
		t.Fatal("the refresh does not run outside the tick")
	}

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	if last := steps[len(steps)-1]; last.Step == tracker.StepChecks {
		t.Fatal("checks started before the refresh")
	}

	release()
	r.flights.Wait()

	wantChecksOnMain(t, r, root, id, "docs/b.md")
}

func TestMainRedRerunsChecksAfterRebase(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)

	put(t, filepath.Join(r.Worktree(id), "docs", "b.md"), "lane\n")

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	red := git(t, root, "rev-parse", mainBranch)

	endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, tree, &tracker.Output{})
	endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResFailed, tree, &tracker.Output{MainRed: red})

	moveMain(t, root, "docs/c.md", "main\n")

	release := tickHoldingMain(t, r)

	if !flying(r, id) {
		t.Fatal("the refresh does not run outside the tick")
	}

	release()
	r.flights.Wait()

	wantChecksOnMain(t, r, root, id, "docs/b.md")
}

// depStopped is an issue in work whose lane edits file, its checks blocked after a done code step, waiting on dep.
func depStopped(t *testing.T, r *Runner, size, file string) (id, dep int64) {
	t.Helper()

	ctx := t.Context()
	step := steppedClock(r)

	id = fileIssue(t, r)
	g := groomed(file).Groom
	g.Size = size
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, g))

	if size != tracker.SizeS {
		noErr(t, r.t.PutDoc(ctx, id, tracker.RoleArchitect, &tracker.Plan{Cause: "a.go:1", NoTests: "fixture",
			Files: []contract.File{{Path: file, Op: "change", Change: "edit"}}}))
	}

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))
	put(t, filepath.Join(r.Worktree(id), file), "lane\n")
	step()

	for _, round := range [][3]string{{tracker.StepCode, tracker.RoleCoder, tracker.ResDone},
		{tracker.StepChecks, tracker.RolePatrol, tracker.ResBlocked}} {
		st := openStepOf(t, r, id, round[0], round[1])
		_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: round[2]})
		noErr(t, err)
		step()
	}

	dep = queuedIssue(t, r, "the part")
	noErr(t, r.AddDep(ctx, id, dep, tracker.RoleSteward, "the part lands the helper"))
	step()

	return id, dep
}

// landDep lands dep with main moved by file and releases its waiter.
func landDep(t *testing.T, r *Runner, root string, dep int64, file string) {
	t.Helper()

	moveMain(t, root, file, "dep\n")

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		noErr(t, r.t.SetState(t.Context(), dep, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	_, err := r.t.ReleaseDeps(t.Context())
	noErr(t, err)
}

// takeReleased takes the released issue and returns the attempt it left and the one it is in.
func takeReleased(t *testing.T, r *Runner, id int64) (left, now int) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)
	noErr(t, r.Take(t.Context(), &i))

	taken, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	return i.Attempt, taken.Attempt
}

func stepNames(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	out := make([]string, 0, len(steps))

	for k := range steps {
		out = append(out, steps[k].Step)
	}

	return out
}

func TestDepResumesStoppedChecks(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id, dep := depStopped(t, r, tracker.SizeS, "docs/b.md")
	landDep(t, r, root, dep, "docs/c.md")

	if left, now := takeReleased(t, r, id); now != left {
		t.Fatalf("attempt %d, want %d kept", now, left)
	}

	ticks(t, r, 1)

	want := []string{tracker.StepCode, tracker.StepChecks, tracker.StepChecks}
	if got := stepNames(t, r, id); !slices.Equal(got, want) {
		t.Fatalf("steps %q, want %q", got, want)
	}

	wantChecksOnMain(t, r, root, id, "docs/b.md")
}

func TestDepStartsOver(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(t *testing.T, r *Runner, id int64){
		"a changed card": func(t *testing.T, r *Runner, id int64) {
			t.Helper()

			var g tracker.Groom
			noErr(t, r.t.LatestInto(t.Context(), id, tracker.DocGroom, &g))
			g.DoneWhen = []string{"works twice"}
			_, err := r.t.Amend(t.Context(), id, tracker.RoleSteward, &g, nil)
			noErr(t, err)
		},
		"an empty worktree": func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			noErr(t, os.Remove(filepath.Join(r.Worktree(id), "app", "b.go")))
		},
		"a removed worktree": func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			noErr(t, r.removeWorktree(t.Context(), id))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			id, dep := depStopped(t, r, tracker.SizeL, "app/b.go")
			landDep(t, r, root, dep, "docs/c.md")
			change(t, r, id)

			if left, now := takeReleased(t, r, id); now != left+1 {
				t.Fatalf("attempt %d after %d, want a new one", now, left)
			}

			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)
			in, err := r.Input(hostCtx(t, r), &i)
			noErr(t, err)

			if d := flow.Next(in); d.Kind != flow.Launch || d.Step != tracker.StepPlan {
				t.Fatalf("%+v, want the plan step", d)
			}
		})
	}
}

func TestDepResumeConflict(t *testing.T) {
	t.Parallel()

	t.Run("replans", func(t *testing.T) {
		t.Parallel()

		r, f, root := newRunner(t)
		id, dep := depStopped(t, r, tracker.SizeL, "docs/a.md")
		landDep(t, r, root, dep, "docs/a.md")

		f.answers[tracker.RoleArchitect] = ans(tracker.ResBlocked, &tracker.Output{Report: "stop"})

		if left, now := takeReleased(t, r, id); now != left {
			t.Fatalf("attempt %d, want %d kept", now, left)
		}

		ticks(t, r, 2)

		want := []string{tracker.StepCode, tracker.StepChecks, tracker.StepPlan}
		if got := stepNames(t, r, id); !slices.Equal(got, want) {
			t.Fatalf("steps %q, want %q", got, want)
		}
	})

	t.Run("an unmerged lane stays so", func(t *testing.T) {
		t.Parallel()

		r, _, root := newRunner(t)
		id, dep := depStopped(t, r, tracker.SizeL, "docs/a.md")
		landDep(t, r, root, dep, "docs/a.md")

		if err := r.refresh(t.Context(), id); !errors.Is(err, ErrConflict) {
			t.Fatalf("refresh %v, want a conflict", err)
		}

		takeReleased(t, r, id)

		if got := git(t, r.Worktree(id), "diff", "--name-only", "--diff-filter=U"); got != "docs/a.md" {
			t.Fatalf("unmerged files %q", got)
		}
	})
}

func TestRefreshAbortsUnfinishedCherryPick(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	wt := r.Worktree(id)

	git(t, wt, "switch", "-q", "-c", "side")
	commitLane(t, r, id, "docs/x.md")
	put(t, filepath.Join(wt, "docs", "x.md"), "side\n")
	git(t, wt, "commit", "-q", "-am", "side edit")
	git(t, wt, "switch", "-q", "-C", "lane", "HEAD~1")
	put(t, filepath.Join(wt, "docs", "x.md"), "lane\n")
	git(t, wt, "commit", "-q", "-am", "lane edit")

	if err := exec.CommandContext(t.Context(), "git", "-C", wt, "cherry-pick", "side").Run(); err == nil {
		t.Fatal("the cherry-pick did not conflict")
	}

	put(t, filepath.Join(root, "docs", "m.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	noErr(t, r.refresh(t.Context(), id))

	if op, err := abortStaleOp(t.Context(), wt); err != nil || op != "" {
		t.Fatalf("op %q, err %v after the refresh", op, err)
	}

	if base, head := git(t, wt, "merge-base", mainBranch, "HEAD"), git(t, root, "rev-parse", mainBranch); base != head {
		t.Fatalf("lane sits on %s, want main %s", base, head)
	}

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(cs, func(c tracker.Comment) bool { return strings.Contains(c.Body, "cherry-pick") }) {
		t.Fatalf("no event names the cherry-pick: %+v", cs)
	}
}

func TestTwoLanesRefreshTogether(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	r.Running().Slots[tracker.KindIssue] = 2
	a, b := checksRetried(t, r, "b"), checksRetried(t, r, "c")
	unqueue(t, r, a, b)

	put(t, filepath.Join(root, "docs", "d.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	release := tickHoldingMain(t, r)

	if !flying(r, a) || !flying(r, b) {
		t.Fatalf("both refreshes should be in flight: #%d %v, #%d %v", a, flying(r, a), b, flying(r, b))
	}

	release()
	r.flights.Wait()

	wantChecksOnMain(t, r, root, a, "docs/b.md")
	wantChecksOnMain(t, r, root, b, "docs/c.md")
}

func TestLandDuringARefreshKeepsTheLane(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := checksRetried(t, r, "b")

	put(t, filepath.Join(root, "docs", "c.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	release := tickHoldingMain(t, r)

	put(t, filepath.Join(root, "docs", "d.md"), "landed\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "another issue lands")

	release()
	r.flights.Wait()

	wantChecksOnMain(t, r, root, id, "docs/b.md")

	if got := git(t, r.Worktree(id), "diff", "--name-only", "--diff-filter=U"); got != "" {
		t.Fatalf("unmerged files %q", got)
	}
}

func TestResolutionListsOnlyChangedFiles(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	commitLane(t, r, id, "docs/b.md")
	mainEdits(t, root)

	checkConflict(t, r, root, id, r.refresh(ctx, id))

	wt := r.Worktree(id)

	if got, want := git(t, wt, "rev-parse", conflictMark(id)), git(t, wt, "rev-parse", conflictRef(id)); got != want {
		t.Fatalf("mark %s, set-aside commit %s", got, want)
	}

	put(t, filepath.Join(wt, "docs", "a.md"), "both\n")
	put(t, filepath.Join(wt, "docs", "e.md"), "extra\n")

	if left, err := r.resolveConflict(ctx, id); err != nil || len(left) != 0 {
		t.Fatalf("resolve %q %v", left, err)
	}

	res, err := r.resolution(ctx, id, nil)
	if err != nil || res == nil {
		t.Fatalf("resolution %+v %v", res, err)
	}

	slices.Sort(res.Files)

	if want := []string{"docs/a.md", "docs/e.md"}; !slices.Equal(res.Files, want) {
		t.Fatalf("resolved files %q, want %q", res.Files, want)
	}
}

func TestCleanLandRebaseSetsNoConflictMark(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/b.md")
	put(t, filepath.Join(root, "docs", "d.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	if err := r.rebaseMove(ctx, id, r.Worktree(id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("rebase %v, want a clean move", err)
	}

	wt := r.Worktree(id)
	git(t, wt, "rev-parse", "--verify", conflictRef(id))

	if res, err := r.resolution(ctx, id, nil); err != nil || res != nil {
		t.Fatalf("a clean rebase resolved %+v %v", res, err)
	}
}

func TestNarrowedReviewPromptNamesResolvedFiles(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	if got := r.narrowPrompt(ctx, &flow.Decision{}, 7); got != "" {
		t.Fatalf("a whole review got %q", got)
	}

	d := &flow.Decision{Narrow: []string{"docs/a.md", "app/b.go"}, Delta: &flow.Delta{Round: 1,
		Findings: []contract.Finding{{Severity: contract.SeverityNit, Path: "c.go", Line: 3, Text: "stale name"}}}}
	wt := r.Worktree(7)
	delta, _ := r.deltaPrompt(ctx, d, &tracker.Item{ID: 7, Kind: tracker.KindIssue})
	got := r.narrowPrompt(ctx, d, 7) + delta

	for _, want := range []string{
		"- docs/a.md\n- app/b.go", "git -C " + wt + " show " + conflictRef(7) + ":<path>", "- nit: c.go:3 — stale name",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
}

var resolutionDiff = regexp.MustCompile("`git -C (\\S+) diff (\\S+) -- <path>`")

// resolutionDiffOf runs the diff command the narrowed review prompt gives for path.
func resolutionDiffOf(t *testing.T, r *Runner, id int64, path string) string {
	t.Helper()

	prompt := r.narrowPrompt(t.Context(), &flow.Decision{Narrow: []string{path}}, id)

	m := resolutionDiff.FindStringSubmatch(prompt)
	if m == nil {
		t.Fatalf("the prompt gives no diff command:\n%s", prompt)
	}

	return git(t, m[1], "diff", m[2], "--", path)
}

// wantResolutionOnly checks the prompt's diff of docs/a.md and of the staged new docs/e.md is the resolution alone.
func wantResolutionOnly(t *testing.T, r *Runner, id int64, when string) {
	t.Helper()

	a := resolutionDiffOf(t, r, id, "docs/a.md")
	if !strings.Contains(a, "+both") || !strings.Contains(a, "-<<<<<<<") || strings.Contains(a, "c.md") {
		t.Errorf("%s: a.md diff is not the resolution alone:\n%s", when, a)
	}

	e := resolutionDiffOf(t, r, id, "docs/e.md")
	if !strings.Contains(e, "+extra") || strings.Contains(e, "deleted file") || strings.Contains(e, "-extra") {
		t.Errorf("%s: a staged new file shows as deleted or unchanged:\n%s", when, e)
	}
}

func TestNarrowedReviewDiffShowsOnlyResolution(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	mainEdits(t, root)

	checkConflict(t, r, root, id, r.refresh(ctx, id))

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "docs", "a.md"), "both\n")
	put(t, filepath.Join(wt, "docs", "e.md"), "extra\n")

	if left, err := r.resolveConflict(ctx, id); err != nil || len(left) != 0 {
		t.Fatalf("resolve %q %v", left, err)
	}

	check := func(when string) { wantResolutionOnly(t, r, id, when) }

	check("on the main it was picked onto")

	moveMain(t, root, "docs/c.md", "later main\n")
	noErr(t, r.refresh(ctx, id))

	if base := r.resolutionBase(ctx, id); base == "" || base == markersRef(id) {
		t.Fatalf("resolution base %q after main moved, want a carried snapshot", base)
	}

	check("after main moved on")

	if all := git(t, wt, "diff", r.resolutionBase(ctx, id)); strings.Contains(all, "later main") {
		t.Errorf("the diff holds main's later change:\n%s", all)
	}
}

func TestNarrowedReviewWithoutSnapshotWarns(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	mainEdits(t, root)
	checkConflict(t, r, root, id, r.refresh(ctx, id))

	if base := r.resolutionBase(ctx, id); base != markersRef(id) {
		t.Fatalf("resolution base %q, want the markers ref", base)
	}

	git(t, r.Worktree(id), "update-ref", "-d", markersRef(id))

	if base := r.resolutionBase(ctx, id); base != "" {
		t.Fatalf("resolution base %q with no snapshot", base)
	}

	prompt := r.narrowPrompt(ctx, &flow.Decision{Narrow: []string{"docs/a.md"}}, id)
	mustContain(t, "prompt", prompt, "also holds main's changes")

	if strings.Contains(prompt, "What the resolution changed") {
		t.Errorf("prompt names a diff as the resolution: %s", prompt)
	}
}

func TestMarkReviewedSnapshotsTree(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	wt := r.Worktree(id)

	commitLane(t, r, id, "docs/a.md")
	put(t, filepath.Join(wt, "docs", "new.md"), "new\n")

	head := git(t, wt, "rev-parse", "HEAD")

	i := &tracker.Item{ID: id, Kind: tracker.KindIssue}
	if err := r.MarkReviewed(ctx, i, 5); err != nil {
		t.Fatal(err)
	}

	if got := git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD moved to %s, was %s", got, head)
	}

	if got, want := git(t, wt, "rev-parse", reviewedRef(id)+"^{tree}"), git(t, wt, "write-tree"); got != want {
		t.Fatalf("snapshot tree %s, worktree tree %s", got, want)
	}

	if !r.ReviewedBy(ctx, i, 5) || r.ReviewedBy(ctx, i, 6) {
		t.Fatal("the snapshot must name step 5 only")
	}

	commitLane(t, r, id, "docs/b.md")

	if got := git(t, wt, "diff", "--name-only", reviewedRef(id)); got != "docs/b.md" {
		t.Fatalf("delta files %q, want only docs/b.md", got)
	}

	if err := r.removeWorktree(ctx, id); err != nil {
		t.Fatal(err)
	}

	if _, err := proc.Git(ctx, r.paths.Root, "rev-parse", "--verify", "--quiet", reviewedRef(id)); err == nil {
		t.Fatal("removing the worktree kept the reviewed ref")
	}
}

func TestRemoveWorktreeDropsPreviewFiles(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	dropped := droppedLanes(r)

	if err := r.removeWorktree(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	requireDropped(t, *dropped, Lane(id))
}

// droppedLanes records the lanes whose preview r drops from now on.
func droppedLanes(r *Runner) *[]string {
	lanes := new([]string)
	stub(r).dropLane = func(_ context.Context, lane string) error {
		*lanes = append(*lanes, lane)

		return nil
	}

	return lanes
}

func requireDropped(t *testing.T, got []string, want ...string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Errorf("dropped the previews of %v, want %v", got, want)
	}
}

func dangling(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(r.paths.Root, ".git", "worktrees", Lane(id))+"\n")
	put(t, filepath.Join(wt, "file"), "x\n")

	return wt
}

func fileIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestRemoveWorktreeUnregisteredDir(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := fileIssue(t, r)
	wt := dangling(t, r, id)

	if err := r.removeWorktree(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the unregistered lane dir stayed")
	}
}

func requireLandedSwept(t *testing.T, r *Runner, id int64) {
	t.Helper()

	if _, err := os.Stat(r.Worktree(id)); err == nil {
		t.Error("the landed issue's worktree stayed")
	}

	if _, err := proc.Git(t.Context(), r.paths.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+Branch(id)); err == nil {
		t.Error("the landed issue's branch stayed")
	}

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateLanded {
		t.Errorf("landed issue is %v after the sweep, err %v", i, err)
	}
}

func TestOrphanLanesListsWhatSweepRemoves(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	wontfix := fileIssue(t, r)
	noErr(t, r.t.SetState(ctx, wontfix, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	open := fileIssue(t, r)
	closed := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, closed, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	landed := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, landed, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))

	working := takeLane(t, r)

	const missing = int64(9999)

	dirs := map[int64]string{wontfix: dangling(t, r, wontfix), open: dangling(t, r, open), missing: dangling(t, r, missing)}
	sketch := SketchDir(r.paths.Work, 7)
	put(t, filepath.Join(sketch, "file"), "x\n")

	ids, err := r.OrphanLanes(ctx)
	noErr(t, err)

	slices.Sort(ids)

	if want := []int64{wontfix, landed, missing}; !slices.Equal(ids, want) {
		t.Fatalf("listed %v, want %v: a landed issue's lane, a settled or gone issue's unregistered one, not an open or registered one", ids, want)
	}

	for id, dir := range dirs {
		if _, serr := os.Stat(dir); serr != nil {
			t.Errorf("listing removed the lane dir of #%d", id)
		}
	}

	if n, serr := r.SweepLanes(ctx); serr != nil || n != len(ids) {
		t.Fatalf("swept %d %v, want the %d listed", n, serr, len(ids))
	}

	if left, lerr := r.OrphanLanes(ctx); lerr != nil || len(left) != 0 {
		t.Errorf("listed %v %v after the sweep", left, lerr)
	}

	requireLandedSwept(t, r, landed)

	kept := map[string]string{"open issue's lane dir": dirs[open], "registered worktree of a closed issue": r.Worktree(closed),
		"registered worktree of a working issue": r.Worktree(working), "sketch": sketch}
	for name, dir := range kept {
		if _, serr := os.Stat(dir); serr != nil {
			t.Errorf("%s went: %v", name, serr)
		}
	}
}

func TestSweepLanesCountsWhenPreviewDropFails(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id := fileIssue(t, r)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	dir := dangling(t, r, id)

	failed := errors.New("preview stays")
	stub(r).dropLane = func(context.Context, string) error { return failed }

	n, err := r.SweepLanes(ctx)
	if !errors.Is(err, failed) || n != 1 {
		t.Fatalf("swept %d, %v; want the removed lane dir counted with the preview error", n, err)
	}

	if _, serr := os.Stat(dir); serr == nil {
		t.Error("the lane dir stayed")
	}
}

func issueRefs(id int64) []string {
	return []string{conflictRef(id), conflictMark(id), markersRef(id), reviewedRef(id), unrelatedRef(id), answeredRef(id)}
}

// leftovers gives the issue refs and proposed dirs, and returns the paths of the dirs.
func leftovers(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	for _, ref := range issueRefs(id) {
		git(t, r.paths.Root, "update-ref", ref, "HEAD")
	}

	put(t, filepath.Join(r.proposedDir(id), "a"), "")
	put(t, filepath.Join(r.proposedLocalDir(id), "a"), "")

	return []string{r.proposedDir(id), r.proposedLocalDir(id)}
}

func requireCleared(t *testing.T, r *Runner, id int64, files ...string) {
	t.Helper()

	for _, f := range append(files, r.Worktree(id)) {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s stayed", f)
		}
	}

	if refs := git(t, r.paths.Root, append([]string{"for-each-ref", "refs/heads/" + Branch(id)}, issueRefs(id)...)...); refs != "" {
		t.Errorf("refs of #%d stayed: %s", id, refs)
	}
}

func TestRemoveWorktreeGoesOnAfterGitRemoveFails(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	files := leftovers(t, r, id)

	realGit, err := exec.LookPath("git")
	noErr(t, err)

	script := "#!/bin/sh\ncase \" $* \" in\n*\" worktree remove \"*)\n\trm -rf '" +
		filepath.Join(r.paths.Root, ".git", "worktrees", Lane(id)) +
		"'\n\techo 'error: failed to delete: Directory not empty' >&2\n\texit 255\n\t;;\nesac\nexec '" + realGit + "' \"$@\"\n"
	ctx := testkit.FakeBin(t.Context(), t, "git", script)
	dropped := droppedLanes(r)

	noErr(t, r.removeWorktree(ctx, id))
	requireCleared(t, r, id, files...)
	requireDropped(t, *dropped, Lane(id))
}

func TestRemoveWorktreeConcurrently(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	files := leftovers(t, r, id)

	var inFlight, overlaps atomic.Int32

	stub(r).dropLane = func(context.Context, string) error {
		if inFlight.Add(1) > 1 {
			overlaps.Add(1)
		}

		defer inFlight.Add(-1)

		// Widens the window an unserialized call would overlap in.
		_, err := proc.Git(t.Context(), r.paths.Root, "rev-parse", "HEAD")

		return err
	}

	errs := make([]error, 6)

	var wg sync.WaitGroup

	for k := range errs {
		wg.Go(func() { errs[k] = r.removeWorktree(t.Context(), id) })
	}

	wg.Wait()

	noErr(t, errors.Join(errs...))
	requireCleared(t, r, id, files...)

	if n := overlaps.Load(); n != 0 {
		t.Errorf("%d removals of one issue ran beside another", n)
	}
}

func TestRemoveWorktreeBranchAlreadyGone(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	files := leftovers(t, r, id)

	realGit, err := exec.LookPath("git")
	noErr(t, err)

	script := "#!/bin/sh\ncase \" $* \" in\n*\" branch -D \"*)\n\t'" + realGit + "' \"$@\" >/dev/null\n\t;;\nesac\nexec '" +
		realGit + "' \"$@\"\n"
	ctx := testkit.FakeBin(t.Context(), t, "git", script)
	dropped := droppedLanes(r)

	noErr(t, r.removeWorktree(ctx, id))
	requireCleared(t, r, id, files...)
	requireDropped(t, *dropped, Lane(id))
}

func TestRemoveWorktreeBranchDropFails(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)

	realGit, err := exec.LookPath("git")
	noErr(t, err)

	script := "#!/bin/sh\ncase \" $* \" in\n*\" branch -D \"*)\n\techo 'error: refused' >&2\n\texit 1\n\t;;\nesac\nexec '" +
		realGit + "' \"$@\"\n"
	ctx := testkit.FakeBin(t.Context(), t, "git", script)

	if err = r.removeWorktree(ctx, id); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("#%d", id)) {
		t.Fatalf("removal with a refused branch drop: %v, want an error naming #%d", err, id)
	}

	git(t, r.paths.Root, "rev-parse", "--verify", "refs/heads/"+Branch(id))
}

func TestSweepLanesFinishesUndeletableLane(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	files := leftovers(t, r, id)
	locked := filepath.Join(r.Worktree(id), "locked")
	put(t, filepath.Join(locked, "file"), "x\n")

	unlock := func() { _ = os.Chmod(locked, 0o700) }

	noErr(t, os.Chmod(locked, 0o500))
	t.Cleanup(unlock)

	if err := r.removeWorktree(ctx, id); err == nil {
		t.Fatal("removing an undeletable lane dir returned no error")
	}

	unlock()

	dropped := droppedLanes(r)

	if n, err := r.SweepLanes(ctx); err != nil || n != 1 {
		t.Fatalf("swept %d, %v; want 1", n, err)
	}

	requireCleared(t, r, id, files...)
	requireDropped(t, *dropped, Lane(id))
}

func TestSweepLanesDropsLeftoverBranch(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	wontfix, landed, open := fileIssue(t, r), takeLane(t, r), fileIssue(t, r)
	noErr(t, r.t.SetState(ctx, wontfix, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, landed, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))
	git(t, root, "worktree", "remove", "--force", r.Worktree(landed))
	noErr(t, os.RemoveAll(filepath.Dir(r.Worktree(landed))))

	const missing = int64(9999)

	for _, id := range []int64{wontfix, open, missing} {
		git(t, root, "branch", Branch(id))
	}

	ids, err := r.OrphanLanes(ctx)
	noErr(t, err)

	if want := []int64{wontfix, landed, missing}; !slices.Equal(ids, want) {
		t.Fatalf("listed %v, want %v", ids, want)
	}

	if n, serr := r.SweepLanes(ctx); serr != nil || n != len(ids) {
		t.Fatalf("swept %d %v, want %d", n, serr, len(ids))
	}

	for _, id := range ids {
		requireCleared(t, r, id)
	}

	git(t, root, "rev-parse", "--verify", "refs/heads/"+Branch(open))
}

func TestOrphanProposedListsWhatSweepRemoves(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	dir := filepath.Join(r.paths.Work, "issues")

	put(t, filepath.Join(r.proposedDir(id), "a"), "")
	put(t, filepath.Join(dir, "proposed-9999", "a"), "")
	put(t, filepath.Join(dir, "proposed-x", "a"), "")

	got, err := r.OrphanProposed()
	if want := []string{filepath.Join(dir, "proposed-9999")}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("listed %v %v, want %v", got, err, want)
	}

	if _, serr := os.Stat(filepath.Join(dir, "proposed-9999")); serr != nil {
		t.Error("listing removed the dir")
	}

	n, err := r.SweepProposed()
	if err != nil {
		t.Fatal(err)
	}

	if n != 1 {
		t.Errorf("swept %d dirs, want 1", n)
	}

	for d, want := range map[string]bool{r.proposedDir(id): true, filepath.Join(dir, "proposed-9999"): false,
		filepath.Join(dir, "proposed-x"): true} {
		if _, err := os.Stat(d); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", filepath.Base(d), err == nil, want)
		}
	}
}

func TestDeltaPromptNamesRefAndFindings(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	wt := r.Worktree(id)
	delta := &flow.Decision{Delta: &flow.Delta{Step: 5, Round: 1, Removed: []string{"the old flag"}, Back: "the checks failed",
		Routed:   []contract.Finding{{Path: "b.md", Line: 19, Text: "no log line", Routed: "docs", Instruction: 7}},
		Findings: []contract.Finding{{Severity: contract.SeverityShould, Path: "a.go", Line: 3, Text: "nil deref"}}}}

	i := &tracker.Item{ID: id, Kind: tracker.KindIssue}
	if err := r.MarkReviewed(ctx, i, 5); err != nil {
		t.Fatal(err)
	}

	got, fresh := r.deltaPrompt(ctx, delta, i)
	if fresh != "" {
		t.Errorf("a delta review starts fresh: %q", fresh)
	}

	for _, want := range []string{"Delta review:", "git -C " + wt + " diff " + reviewedRef(id), "- should: a.go:3 — nil deref",
		"Why the change went back to code after it: the checks failed", "- the old flag",
		"- routed to docs, instruction #7: b.md:19 — no log line"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}

	if got, _ = r.deltaPrompt(ctx, &flow.Decision{}, i); got != "" {
		t.Errorf("a decision without a delta got %q", got)
	}
}

func TestDeltaPromptAsksForTheWholeChange(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	i := &tracker.Item{ID: id, Kind: tracker.KindIssue}
	delta := &flow.Decision{Delta: &flow.Delta{Step: 6, Round: 1,
		Findings: []contract.Finding{{Severity: contract.SeverityShould, Path: "a.go", Line: 3, Text: "nil deref"}}}}

	noErr(t, r.MarkReviewed(ctx, i, 5))

	const noneRemoved = "Its `removed` is empty, so yours starts from an empty list"

	if got, fresh := r.deltaPrompt(ctx, delta, i); fresh != "no_snapshot" || strings.Contains(got, "Delta review:") ||
		!strings.Contains(got, "Review the whole change") || !strings.Contains(got, "nil deref") {
		t.Errorf("a ref of another round: %q (%q), want the whole change with the earlier findings", got, fresh)
	}

	delta.Delta.Step, delta.Delta.Whole, delta.Delta.Findings = 5, "the card changed after that round", nil
	delta.Delta.Cause = flow.CauseCard

	got, _ := r.deltaPrompt(ctx, delta, i)
	wantWholeReview(t, got, "the card changed after that round", reviewedRef(id)+"`, no diff base",
		"left nothing to settle", noneRemoved)

	wt := r.Worktree(id)
	base, err := r.laneBase(ctx, wt)
	noErr(t, err)

	delta.Delta.Base = base

	got, fresh := r.deltaPrompt(ctx, delta, i)
	wantWholeReview(t, got, "`git -C "+wt+" diff "+reviewedRef(id)+"`", "`git -C "+wt+" status` lists new files",
		"does not limit the review")

	if fresh != "" {
		t.Errorf("a changed card with a snapshot starts fresh: %q", fresh)
	}

	if strings.Contains(got, "no diff base") {
		t.Errorf("a whole review with a base denies its diff:\n%s", got)
	}

	delta.Narrow = []string{"a.go"}

	if got, fresh = r.deltaPrompt(ctx, delta, i); fresh != "conflict" || strings.Contains(got, "Review the whole change") ||
		!strings.Contains(got, "Earlier review round 1") || !strings.Contains(got, noneRemoved) {
		t.Errorf("a narrowed review: %q (%q), want only the earlier round and its empty `removed`", got, fresh)
	}
}

func TestDeltaPromptShowsTheCardDiff(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	i := &tracker.Item{ID: id, Kind: tracker.KindIssue}

	at := time.Now().Add(time.Hour)
	groom := func(done string) {
		at = at.Add(time.Minute)

		r.t.SetClock(func() time.Time { return at })
		noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, &tracker.Groom{Size: tracker.SizeS, Cause: "same cause",
			Fix: []tracker.Fix{{Path: "a.go", Change: "fix it"}}, DoneWhen: []string{done}}))
	}

	groom("the old line")

	delta := &flow.Decision{Delta: &flow.Delta{Step: 5, Round: 1, Whole: "the card changed after that round",
		Cause: flow.CauseCard, CardSince: at.Unix()}}

	groom("the new line")

	got, _ := r.deltaPrompt(ctx, delta, i)
	wantWholeReview(t, got, "- done when: the old line", "+ done when: the new line")

	if strings.Contains(got, "same cause") {
		t.Errorf("an unchanged field is shown:\n%s", got)
	}

	delta.Delta.CardSince = at.Unix()

	groom("the new line")

	got, _ = r.deltaPrompt(ctx, delta, i)
	wantWholeReview(t, got, "did not change")
}

func wantWholeReview(t *testing.T, prompt string, wants ...string) {
	t.Helper()

	for _, want := range append(wants, "Review the whole change") {
		if strings.Contains(prompt, "Delta review:") || !strings.Contains(prompt, want) {
			t.Errorf("a whole review lacks %q or limits it:\n%s", want, prompt)
		}
	}
}

func TestReviewWithoutAVerdictKeepsTheSnapshot(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	i := &tracker.Item{ID: id, Kind: tracker.KindIssue}
	noErr(t, r.MarkReviewed(ctx, i, 5))
	r.SnapshotReviewed(ctx, &tracker.Step{ID: 6, Item: id, Step: tracker.StepReview}, i, tracker.ResLost, &endFound{})

	if !r.ReviewedBy(ctx, i, 5) {
		t.Fatal("a lost review round dropped the snapshot of the round before it")
	}
}

func TestDeltaPromptCarriesTheSnapshotAcrossARebase(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	wt := r.Worktree(id)

	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix docs"})

	commitLane(t, r, id, "docs/a.md")

	base, err := r.laneBase(ctx, wt)
	noErr(t, err)
	noErr(t, r.MarkReviewed(ctx, &tracker.Item{ID: id, Kind: tracker.KindIssue}, 5))

	put(t, filepath.Join(root, "docs", "main.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")
	commitLane(t, r, id, "docs/b.md")
	noErr(t, r.refresh(ctx, id))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	for _, whole := range []string{"", "the card changed after that round"} {
		d := &flow.Decision{Delta: &flow.Delta{Step: 5, Base: base, Whole: whole}}
		if !r.snapshotDue(ctx, &i, d) {
			t.Fatalf("whole %q: a moved base carries no snapshot", whole)
		}

		r.flights.Wait()

		if r.snapshotDue(ctx, &i, d) {
			t.Fatalf("whole %q: a carried snapshot is carried again", whole)
		}

		got, _ := r.deltaPrompt(ctx, d, &i)
		if strings.Contains(got, "Delta review:") != (whole == "") {
			t.Fatalf("whole %q: wrong review scope:\n%s", whole, got)
		}

		_, rest, ok := strings.Cut(got, "git -C "+wt+" diff ")
		if !ok || strings.HasPrefix(rest, reviewedRef(id)) {
			t.Fatalf("whole %q: the prompt does not name a moved snapshot:\n%s", whole, got)
		}

		moved, _, _ := strings.Cut(rest, "`")
		if files := git(t, wt, "diff", "--name-only", moved); files != "docs/b.md" {
			t.Fatalf("whole %q: delta files %q, want only docs/b.md", whole, files)
		}
	}
}

func TestSameReviewAcrossARebase(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})

	lines := func(third, fifth string) string { return "1\n2\n" + third + "\n4\n" + fifth + "\n6\n7\n8\n9\n" }
	onMain := func(text string) {
		put(t, filepath.Join(root, "docs", "ctx.md"), text)
		git(t, root, "add", "docs/ctx.md")
		git(t, root, "commit", "-q", "-m", "main edit")
	}

	onMain(lines("3", "5"))

	id := takeLane(t, r)
	edit := func(third, fifth string) {
		put(t, filepath.Join(r.Worktree(id), "docs", "ctx.md"), lines(third, fifth))
	}
	edit("3", "lane")

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	tree, base, _ := r.treeAndBase(ctx, &i)
	noErr(t, r.MarkReviewed(ctx, &i, 5))

	review := tracker.Step{ID: 5, Step: tracker.StepReview, Result: tracker.ResClean, Round: 1, Tree: tree, Base: base, Ended: 1}
	read := func() *flow.Input {
		t.Helper()

		in := &flow.Input{Item: i, Steps: []tracker.Step{review}}
		noErr(t, r.treeFrom(ctx, in, r.readLane))

		return in
	}

	onMain(lines("main", "5"))
	noErr(t, r.refresh(ctx, id))

	moved := read()
	if moved.Tree == tree || moved.SameReview != review.ID {
		t.Fatalf("moved context: tree changed %t, same review %d", moved.Tree != tree, moved.SameReview)
	}

	edit("main", "lane again")

	if got := read().SameReview; got != 0 {
		t.Fatalf("a further edit keeps review %d", got)
	}

	edit("main", "lane")

	if got := read().SameReview; got != review.ID {
		t.Fatalf("the edit undone: same review %d", got)
	}

	onMain(lines("main", "clash"))

	clash := *moved
	clash.Base = git(t, root, "rev-parse", "main")
	same, err := r.sameReview(ctx, &clash, nil)
	noErr(t, err)

	if same != 0 {
		t.Fatalf("a snapshot that conflicts keeps review %d", same)
	}

	proposeLocal(t, r, id, "claude/a.md", "new\n")

	if got := read().SameReview; got != 0 {
		t.Fatalf("a changed local/ proposal keeps review %d", got)
	}
}

func TestRefreshKeepsEveryLaneCommitInAConflict(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	commitLane(t, r, id, "docs/b.md")
	commitLane(t, r, id, "docs/c.md")
	mainEdits(t, root)

	checkConflict(t, r, root, id, r.refresh(t.Context(), id))

	wt := r.Worktree(id)

	if got := git(t, wt, "diff", "--cached", "--name-only", "--diff-filter=A"); got != "docs/b.md\ndocs/c.md" {
		t.Fatalf("staged lane files %q", got)
	}

	if got := git(t, wt, "ls-tree", "-r", "--name-only", conflictRef(id)); got != ".gitignore\ndocs/a.md\ndocs/b.md\ndocs/c.md" {
		t.Fatalf("conflict ref tree %q", got)
	}
}

func TestRefreshKeepsEveryLaneCommitWhenClean(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	commitLane(t, r, id, "docs/b.md")
	commitLane(t, r, id, "docs/c.md")
	put(t, filepath.Join(root, "docs", "d.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	if err := r.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	wt := r.Worktree(id)

	if git(t, wt, "rev-parse", "HEAD") != git(t, root, "rev-parse", "main") {
		t.Fatal("the worktree is not at main")
	}

	if got := git(t, wt, "diff", "--cached", "--name-only"); got != "docs/a.md\ndocs/b.md\ndocs/c.md" {
		t.Fatalf("staged lane files %q", got)
	}
}

func TestLandLeavesTheConflict(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := conflictLane(t, r, root)

	_, err := r.land.Commit(t.Context(), id, "Fix docs", laneChecks(t, r, id))
	checkConflict(t, r, root, id, err)
}

func TestLandSquashesSeveralCommitsAndEdits(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	before := git(t, root, "rev-list", "--count", "main")

	commitLane(t, r, id, "docs/one.md")
	commitLane(t, r, id, "docs/two.md")
	put(t, filepath.Join(r.Worktree(id), "docs", "three.md"), "three\n")

	sha, err := r.land.Commit(t.Context(), id, "Add three files", laneChecks(t, r, id))
	noErr(t, err)

	if got := git(t, root, "rev-parse", "--short", "main"); got != sha {
		t.Fatalf("land returned %q, main is at %q", sha, got)
	}

	if git(t, root, "rev-list", "--count", "main~1") != before {
		t.Fatalf("main did not gain exactly one commit over %s", before)
	}

	if got := git(t, root, "show", "--format=%s", "--name-only", "main"); got != "Add three files\n\ndocs/one.md\ndocs/three.md\ndocs/two.md" {
		t.Fatalf("the commit holds %q", got)
	}
}

// queuedLane is a working issue whose change of file is coded and reviewed clean, so its queued checks are next.
func queuedLane(t *testing.T, r *Runner, file string) int64 {
	t.Helper()

	id := takeLane(t, r)
	commitLane(t, r, id, file)
	reviewClean(t, r, id)
	replayedClean(t, r, id)

	return id
}

// replayedClean stores a gate replay with no drift for the lane's tree as it stands.
func replayedClean(t *testing.T, r *Runner, id int64) {
	t.Helper()

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)
	noErr(t, r.t.SetExtra(t.Context(), id, tracker.RolePatrol, func(x *tracker.Extra) { x.GateReplay = &tracker.GateReplay{Tree: tree, Judged: 1} }))
}

// checkResults are the results of the issue's checks steps, oldest first.
func checkResults(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	var out []string

	steps := allSteps(t, r, id)
	for k := range steps {
		if steps[k].Step == tracker.StepChecks {
			out = append(out, steps[k].Result)
		}
	}

	return out
}

// wantChecks fails unless the issue's checks steps ended as want.
func wantChecks(t *testing.T, r *Runner, id int64, want ...string) {
	t.Helper()

	if got := checkResults(t, r, id); !slices.Equal(got, want) {
		t.Fatalf("checks of #%d %q, want %q", id, got, want)
	}
}

func TestQueuedChecksWaitForLandTicket(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	busy := takeLane(t, r)
	id := queuedLane(t, r, "docs/one.md")
	fork := git(t, r.Worktree(id), "merge-base", mainBranch, "HEAD")

	moveMain(t, root, "docs/other.md", "other\n")
	standStill(r, busy)
	r.land.Hold(busy)
	ticks(t, r, 2)
	wantChecks(t, r, id)

	if got := git(t, r.Worktree(id), "merge-base", mainBranch, "HEAD"); got != fork {
		t.Errorf("a waiting issue was rebased onto %s", got)
	}

	if held := r.SlotHolders(); slices.Contains(held, id) {
		t.Errorf("slot holders %v, want none for the waiting #%d", held, id)
	}

	if end, ok := storedLandWaits(t, r)[id]; !ok || end != 0 {
		t.Errorf("land wait of #%d stored %t, ended at %d; want it open", id, ok, end)
	}

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	stub(r).sketching = nil

	r.mu.Lock()
	why := r.idleReason(ctx, &i)
	r.mu.Unlock()

	mustContain(t, "idle reason", why, "the land waits for the land ticket of #"+strconv.FormatInt(busy, 10))

	standStill(r, busy)
	r.land.Release(busy)
	ticks(t, r, 3)
	wantChecks(t, r, id, tracker.ResPassed)

	if got := stateOf(t, r, id); got != tracker.StateDone {
		t.Fatalf("#%d %s, want it landed after one run", id, got)
	}
}

func TestFailedQueuedChecksFreeTheTicket(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	first, second := queuedLane(t, r, "docs/one.md"), queuedLane(t, r, "docs/two.md")

	var failed atomic.Bool

	r.checks.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		if failed.CompareAndSwap(false, true) {
			return 1, nil
		}

		return passMake(ctx, "", argv, out)
	}

	ticks(t, r, 4)

	if got := checkResults(t, r, first); len(got) != 1 || got[0] != tracker.ResFailed {
		first, second = second, first
	}

	wantChecks(t, r, first, tracker.ResFailed)
	wantChecks(t, r, second, tracker.ResPassed)

	if !slices.Contains(launchedFor(f, first), "coder") {
		t.Errorf("launched for #%d %v, want its coder", first, launchedFor(f, first))
	}

	if r.land.HoldsTicket(first) || stateOf(t, r, second) != tracker.StateDone {
		t.Fatalf("#%d holds the ticket %t, #%d %s; want the next issue landed", first, r.land.HoldsTicket(first), second,
			stateOf(t, r, second))
	}
}

func TestFailedRefreshFreesTheTicket(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := queuedLane(t, r, "docs/one.md")
	other := takeLane(t, r)

	moveMain(t, root, "docs/other.md", "other\n")

	// A directory in the message file's place fails the refresh's commit.
	msg := git(t, r.Worktree(id), "rev-parse", "--path-format=absolute", "--git-path", "COMMIT_EDITMSG")
	noErr(t, os.RemoveAll(msg))
	noErr(t, os.Mkdir(msg, 0o750))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	advance := func() string {
		r.mu.Lock()
		r.Waiting, r.Slotless, r.landWait = map[int64]string{}, map[int64]bool{}, map[int64]bool{}
		kind, aerr := advanceRead(t, r, &i, true)
		r.mu.Unlock()
		noErr(t, aerr)
		r.flights.Wait()

		return kind
	}

	advance()

	if r.land.HoldsTicket(id) || !r.land.Delayed(id) || len(problems(t, r, id)) == 0 {
		t.Fatalf("ticket held %t, delayed %t, problems %q; want a released ticket and a delayed retry", r.land.HoldsTicket(id),
			r.land.Delayed(id), problems(t, r, id))
	}

	if kind := advance(); kind != flow.Hold || !r.land.Delayed(id) || r.land.HoldsTicket(id) {
		t.Fatalf("retry %q, delayed %t, ticket held %t; want it held for the delay", kind, r.land.Delayed(id), r.land.HoldsTicket(id))
	}

	j, err := r.t.Get(ctx, other)
	noErr(t, err)

	if !takeTicketOf(ctx, r, &flow.Input{Item: j}) {
		t.Fatal("another issue cannot take the ticket")
	}

	wantChecks(t, r, id)
}

func TestBreakageBarsQueuedChecks(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := queuedLane(t, r, "docs/one.md")

	r.breakage, r.breakLand = []int64{id + 100}, true

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.mu.Lock()
	_, err = r.advance(hostCtx(t, r), &i, true)
	r.mu.Unlock()
	noErr(t, err)
	r.flights.Wait()

	if r.land.HoldsTicket(id) || !r.breakHeld[id] {
		t.Fatalf("ticket held %t, held for the breakage %t; want the queued checks barred", r.land.HoldsTicket(id), r.breakHeld[id])
	}

	wantChecks(t, r, id)
}

func TestLandAfterMainMovedAsideRechecks(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := queuedLane(t, r, "docs/one.md")

	ticks(t, r, 1)
	wantChecks(t, r, id, tracker.ResPassed)
	moveMain(t, root, "docs/other.md", "other\n")
	ticks(t, r, 1)

	if got := git(t, root, "log", "--format=%s", "-1", mainBranch); stateOf(t, r, id) == tracker.StateDone || !r.land.HoldsTicket(id) {
		t.Fatalf("main at %q, #%d %s, ticket held %t; want a recheck first", got, id, stateOf(t, r, id), r.land.HoldsTicket(id))
	}

	ticks(t, r, 3)
	wantChecks(t, r, id, tracker.ResPassed, tracker.ResPassed)

	if got := stateOf(t, r, id); got != tracker.StateDone {
		t.Fatalf("#%d %s, want it landed after the recheck", id, got)
	}

	checks := slices.DeleteFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step != tracker.StepChecks })
	if base := git(t, root, "rev-parse", mainBranch+"^"); checks[1].Base != base {
		t.Fatalf("the recheck ran on %s, the land on %s", checks[1].Base, base)
	}
}

func TestLandRetriedAfterMainMovedLeavesOneLaneCommit(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/one.md")
	put(t, filepath.Join(root, "Makefile"), "other:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "user commit")

	before := git(t, root, "rev-list", "--count", "main")

	r.land.Hold(id)

	if _, err := r.land.Commit(t.Context(), id, "Add one", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("first land %v", err)
	}

	other := takeLane(t, r)
	if _, err := r.land.Commit(t.Context(), other, "Add other", laneChecks(t, r, other)); !errors.Is(err, land.ErrQueued) {
		t.Fatalf("another issue's land while the rebased one rechecks: %v", err)
	}

	_, err := r.land.Commit(t.Context(), id, "Add one", laneChecks(t, r, id))
	noErr(t, err)

	if git(t, root, "rev-list", "--count", "main~1") != before {
		t.Fatalf("main did not gain exactly one commit over %s", before)
	}

	if got := git(t, root, "log", "--format=%s", "-2"); got != "Add one\nuser commit" {
		t.Fatalf("main log %q", got)
	}
}

func TestLandOfAnUnchangedLaneAddsNoCommit(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	head := git(t, root, "rev-parse", "main")

	sha, err := r.land.Commit(t.Context(), id, "Nothing", laneChecks(t, r, id))
	noErr(t, err)

	if got := git(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("main moved from %s to %s", head, got)
	}

	if want := git(t, root, "rev-parse", "--short", "main"); sha != want {
		t.Fatalf("land returned %q, want main's %q", sha, want)
	}
}

func TestResolveConflictRefusesMarkers(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := conflictLane(t, r, root)

	checkConflict(t, r, root, id, r.refresh(ctx, id))

	left, err := r.resolveConflict(ctx, id)
	if err != nil || !slices.Equal(left, []string{"docs/a.md"}) || len(r.conflicted(ctx, id)) != 1 {
		t.Fatalf("left %v %v, unmerged %v", left, err, r.conflicted(ctx, id))
	}

	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "both\n")

	if left, err = r.resolveConflict(ctx, id); err != nil || len(left) != 0 || len(r.conflicted(ctx, id)) != 0 {
		t.Fatalf("left %v %v, unmerged %v", left, err, r.conflicted(ctx, id))
	}

	if _, err = r.land.Commit(ctx, id, "Fix docs", laneChecks(t, r, id)); err != nil {
		t.Fatal(err)
	}

	if got := git(t, root, "show", "main:docs/a.md"); got != "both" {
		t.Fatalf("main docs %q", got)
	}
}

// retryAfterCode ends a coder round and has the steward ask for a rerun of the checks.
func retryAfterCode(t *testing.T, r *Runner, id int64) {
	t.Helper()

	ctx := t.Context()

	st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone}); err != nil {
		t.Fatal(err)
	}

	if err = r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepChecks); err != nil {
		t.Fatal(err)
	}
}

func TestInputKeepsOthersRetryUnderPatrolRetry(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	retryAfterCode(t, r, id)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	before, err := r.Input(ctx, &i)
	noErr(t, err)

	steward := before.Steps[len(before.Steps)-1].ID

	st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)
	noErr(t, r.t.MarkRetried(ctx, id, tracker.RolePatrol, tracker.StepCode))

	in, err := r.Input(ctx, &i)
	noErr(t, err)

	if in.OthersRetriedAfter != steward || in.RetriedAfter != st.ID {
		t.Fatalf("others %d, any %d; want %d and %d", in.OthersRetriedAfter, in.RetriedAfter, steward, st.ID)
	}
}

func TestRetryOnAConflictLaunchesTheCoder(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	id := conflictLane(t, r, root)

	retryAfterCode(t, r, id)

	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix docs"})

	i, err := r.t.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if kind, aerr := advanceRead(t, r, &i, true); aerr != nil || kind != flow.Launch {
		t.Fatalf("advance %q %v, held %q", kind, aerr, r.Held()[id])
	}

	r.flights.Wait()
	ticks(t, r, 1) // the queued checks' move leaves the conflict coder to the next tick

	prompts := f.prompts["coder"]
	if len(prompts) != 1 || !strings.Contains(prompts[0], "docs/a.md") || !strings.Contains(prompts[0], "conflict markers") {
		t.Fatalf("coder prompts %q", prompts)
	}

	if got := problems(t, r, id); len(got) != 0 || r.Held()[id] != "" {
		t.Fatalf("a conflict reached the steward: %q %q", got, r.Held()[id])
	}

	if len(r.conflicted(ctx, id)) != 1 {
		t.Fatal("the conflict is not left in the worktree")
	}
}

func TestResolvedLaneMovesOntoMainBeforeAStep(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, ended, retry, role, result string
	}{
		{"lost code", tracker.ResLost, "", "coder", tracker.ResDone},
		{"blocked code retried", tracker.ResBlocked, tracker.StepCode, "coder", tracker.ResDone},
		{"review", tracker.ResBlocked, tracker.StepReview, "reviewer", tracker.ResClean},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, f, root := newRunner(t)
			ctx := t.Context()
			id := conflictLane(t, r, root)

			checkConflict(t, r, root, id, r.refresh(ctx, id))
			put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "both\n")
			moveMain(t, root, "docs/newer.md", "newer\n")

			st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
			noErr(t, err)

			_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: c.ended})
			noErr(t, err)

			if c.retry != "" {
				noErr(t, r.t.MarkRetried(ctx, id, tracker.RoleSteward, c.retry))
			}

			var seen []string

			f.answers["reviewer"] = ans(tracker.ResClean, &tracker.Output{})
			f.answers[c.role] = func(string) (answer, func()) {
				return answer{Result: c.result, Subject: "Fix docs"}, func() {
					_, serr := os.Stat(filepath.Join(r.Worktree(id), "docs", "newer.md"))
					seen = append(seen, fmt.Sprintf("on main %t, unmerged %d", serr == nil, len(r.conflicted(ctx, id))))
				}
			}

			ticks(t, r, 4)

			if len(f.ran) == 0 || f.ran[0] != c.role || len(seen) == 0 || seen[0] != "on main true, unmerged 0" {
				t.Fatalf("ran %q, saw %q, held %q", f.ran, seen, r.Held()[id])
			}
		})
	}
}

// landsThroughAConflict runs an issue to its land while main edits the same lines; the second coder writes resolved, if any.
func landsThroughAConflict(t *testing.T, resolved string) (r *Runner, f *fakeSessions, root string, id int64) {
	t.Helper()

	r, f, root = newRunner(t)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	calls := 0
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		calls++

		if calls > 1 && resolved == "" {
			return answer{Result: tracker.ResDone, Subject: "Fix docs typo"}, nil
		}

		if calls > 1 {
			return answer{Result: tracker.ResDone, Subject: "Fix docs typo"},
				func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), resolved) }
		}

		return answer{Result: tracker.ResDone, Subject: "Fix docs typo"}, func() {
			put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "lane\n")
			mainEdits(t, root)
		}
	}

	ticks(t, r, 14)

	return r, f, root, id
}

func TestLandConflictIsResolvedByTheCoder(t *testing.T) {
	t.Parallel()

	r, f, root, id := landsThroughAConflict(t, "both\n")

	if got := git(t, root, "show", "main:docs/a.md"); got != "both" {
		t.Fatalf("main docs %q", got)
	}

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone {
		t.Fatalf("issue %+v %v", i, err)
	}

	if want := []string{"steward", "lead", "coder", "coder"}; !slices.Equal(f.ran, want) {
		t.Fatalf("ran %q: the conflict goes to the coder before any checks run", f.ran)
	}

	if p := f.prompts["coder"]; len(p) != 2 || !strings.Contains(p[1], "docs/a.md") || strings.Contains(p[0], "conflict markers") {
		t.Fatalf("coder prompts %q", p)
	}
}

func TestMarkersLeftGoToTheSteward(t *testing.T) {
	t.Parallel()

	r, f, _, id := landsThroughAConflict(t, "")

	if held := r.Held()[id]; !strings.Contains(held, "docs/a.md") {
		t.Fatalf("held %q", held)
	}

	if want := []string{"steward", "lead", "coder", "coder"}; !slices.Equal(f.ran, want) {
		t.Fatalf("ran %q: checks ran on a tree with markers", f.ran)
	}

	if len(r.conflicted(t.Context(), id)) != 1 {
		t.Fatal("the unresolved file is gone")
	}
}

// approvalLane is a lane editing a protected file and the conflicting docs/a.md, with a Land answer that named the
// protected file; approved reads the reasons that answer covers now, and resolve settles the conflict with main.
func approvalLane(t *testing.T) (in *flow.Input, wt string, approved func() ([]flow.Reason, bool), resolve func()) {
	t.Helper()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := conflictLane(t, r, root)
	wt = r.Worktree(id)

	put(t, filepath.Join(wt, ".claude", "a.md"), "rule\n")

	in = &flow.Input{
		Item:  tracker.Item{ID: id},
		Steps: []tracker.Step{{ID: 5, Step: tracker.StepReview}, {ID: 6, Step: tracker.StepCode}},
		Asks: []tracker.Ask{{Step: 5, Answered: 1, AnswerKey: "Land", Options: []tracker.Option{{Key: "Land", Action: tracker.ActLand}},
			Question: "Protected files changed:\n  - .claude/a.md"}},
	}

	approved = func() ([]flow.Reason, bool) {
		t.Helper()

		var err error
		if in.Changed, _, err = r.state(ctx, id); err != nil {
			t.Fatal(err)
		}

		return r.approvedOf(ctx, in)
	}

	resolve = func() {
		t.Helper()

		if err := r.refresh(ctx, id); !errors.Is(err, ErrConflict) {
			t.Fatalf("refresh %v", err)
		}

		put(t, filepath.Join(wt, "docs", "a.md"), "both\n")

		if left, err := r.resolveConflict(ctx, id); err != nil || len(left) != 0 {
			t.Fatalf("left %v %v", left, err)
		}
	}

	return in, wt, approved, resolve
}

func TestApprovedOfNeedsAConflictAfterTheAnswer(t *testing.T) {
	t.Parallel()

	in, _, approved, resolve := approvalLane(t)

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("approved with no conflict behind it: %+v %t", got, carried)
	}

	resolve()

	if got, carried := approved(); len(got) != 1 || got[0].Kind != flow.ReasonProtected || !carried {
		t.Fatalf("approved %+v %t", got, carried)
	}

	in.Asks[0].AnswerKey = "Rework"

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("an answer other than Land carried over: %+v %t", got, carried)
	}

	in.Asks[0].AnswerKey = "Land"
	in.Asks[0].Answered = 1 << 40

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("an answer newer than the conflict carried over: %+v %t", got, carried)
	}
}

// afterLand appends a finished step of the lane that started after the Land answer.
func afterLand(in *flow.Input, id int64, step, result string, findings ...contract.Finding) {
	in.Steps = append(in.Steps, tracker.Step{ID: id, Step: step, Result: result, Started: 2, Ended: 3,
		Output: tracker.Output{Findings: findings}})
}

func TestApprovedOfDropsALandAfterABlockedRound(t *testing.T) {
	t.Parallel()

	in, _, approved, resolve := approvalLane(t)

	in.Item.Kind, in.Item.Shape.Review = tracker.KindIssue, tracker.ReviewOpus
	in.Steps[0].Ended, in.Steps[1].Ended = 1, 1

	resolve()
	afterLand(in, 7, tracker.StepReview, tracker.ResFindings, contract.Finding{Severity: contract.SeverityBlocker, Text: "x"})
	afterLand(in, 8, tracker.StepCode, tracker.ResDone)
	afterLand(in, 9, tracker.StepChecks, tracker.ResPassed)

	var carried bool
	if in.Approved, carried = approved(); len(in.Approved) != 0 || carried {
		t.Fatalf("a Land stood after a blocked round: %+v %t", in.Approved, carried)
	}

	if d := flow.Next(in); d.Kind != flow.Launch || d.Step != tracker.StepReview {
		t.Fatalf("passed checks over a blocked round: %+v", d)
	}

	afterLand(in, 10, tracker.StepReview, tracker.ResClean)

	if in.Approved, in.Carried = approved(); len(in.Approved) != 0 || in.Carried {
		t.Fatalf("a Land stood after clean rounds that followed a blocked one: %+v %t", in.Approved, in.Carried)
	}

	if d := flow.Next(in); d.Kind != flow.AskUser {
		t.Fatalf("no Land question after the clean round: %+v", d)
	}
}

func TestApprovedOfKeepsALandAcrossCleanRounds(t *testing.T) {
	t.Parallel()

	in, _, approved, resolve := approvalLane(t)

	resolve()

	in.Steps = append(in.Steps, tracker.Step{ID: 4, Step: tracker.StepReview, Started: 0, Ended: 0,
		Output: tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "x"}}}})
	afterLand(in, 7, tracker.StepReview, tracker.ResClean, contract.Finding{Severity: contract.SeverityShould, Text: "y"})
	afterLand(in, 8, tracker.StepDesign, tracker.ResClean)

	if got, carried := approved(); len(got) != 1 || !carried {
		t.Fatalf("a Land lost to a round without blockers: %+v %t", got, carried)
	}

	afterLand(in, 9, tracker.StepChecks, tracker.ResFailed)
	in.Steps[len(in.Steps)-1].Output.MainRed = "red"
	afterLand(in, 10, tracker.StepCode, tracker.ResDone)
	in.Steps[len(in.Steps)-1].Output.Conflict = []string{"docs/a.md"}

	if got, carried := approved(); len(got) != 1 || !carried {
		t.Fatalf("a Land lost to a red main and a conflict resolution: %+v %t", got, carried)
	}

	in.CardAt = 2

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a Land crossed a code step under a newer card: %+v %t", got, carried)
	}

	in.CardAt = 0

	afterLand(in, 11, tracker.StepCode, tracker.ResDone)

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a Land crossed a code step with no conflict: %+v %t", got, carried)
	}
}

func TestApprovedOfDropsFilesTheCoderChanged(t *testing.T) {
	t.Parallel()

	_, wt, approved, resolve := approvalLane(t)

	resolve()

	put(t, filepath.Join(wt, ".claude", "a.md"), "rule\nmore\n")

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a protected file the coder changed stayed approved: %+v %t", got, carried)
	}

	put(t, filepath.Join(wt, ".claude", "a.md"), "rule\n")
	put(t, filepath.Join(wt, "CLAUDE.md"), "new\n")

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a path the question did not name was approved: %+v %t", got, carried)
	}
}

const nineLines = "1\n2\n3\n4\n5\n6\n7\n8\n9\n"

// rebaseLane edits the last line of docs/a.md and .claude/a.md; moveMain edits the sixth line of a file on main.
func rebaseLane(t *testing.T) (r *Runner, id int64, in *flow.Input, moveMain func(file string), approved func() ([]flow.Reason, bool)) {
	t.Helper()

	r, _, root := newRunner(t)
	ctx := t.Context()

	put(t, filepath.Join(root, "docs", "a.md"), nineLines)
	put(t, filepath.Join(root, ".claude", "a.md"), nineLines)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "nine lines")

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "edit"})
	if err != nil {
		t.Fatal(err)
	}

	i, err := r.t.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if err = r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	if err = r.Take(ctx, &i); err != nil {
		t.Fatal(err)
	}

	const edited = "1\n2\n3\n4\n5\n6\n7\n8\nlane\n"

	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), edited)
	proposeLane(t, r, id, ".claude/a.md", edited)

	in = &flow.Input{
		Item:  tracker.Item{ID: id},
		Steps: []tracker.Step{{ID: 5, Step: tracker.StepReview}},
		Asks: []tracker.Ask{{Step: 5, Answered: 1, AnswerKey: "Land", Options: []tracker.Option{{Key: "Land", Action: tracker.ActLand}},
			Question: "Protected files changed:\n  - .claude/a.md"}},
	}

	moveMain = func(file string) {
		t.Helper()

		put(t, filepath.Join(root, file), "1\n2\n3\n4\n5\nmain\n7\n8\n9\n")
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "main edit")
	}

	approved = func() ([]flow.Reason, bool) {
		t.Helper()

		var err error
		if in.Changed, _, err = r.state(ctx, id); err != nil {
			t.Fatal(err)
		}

		return r.approvedOf(ctx, in)
	}

	return r, id, in, moveMain, approved
}

func TestApprovedOfCarriesACleanRebase(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, approved := rebaseLane(t)

	moveMain("docs/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	if got, carried := approved(); len(got) != 1 || got[0].Kind != flow.ReasonProtected || !carried {
		t.Fatalf("a clean rebase lost the answered Land: %+v %t", got, carried)
	}
}

func landMoveOf(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	return i.Move
}

func TestLandClearsItsMove(t *testing.T) {
	t.Parallel()

	r, id, in, _, _ := rebaseLane(t)

	if _, err := r.land.Issue(t.Context(), withChecks(t, r, in), &flow.Decision{Kind: flow.Land}); err != nil {
		t.Fatal(err)
	}

	if got := landMoveOf(t, r, id); got != "" {
		t.Fatalf("land move %q after the land", got)
	}
}

func TestLandIssueNamesTheRebaseAndTheNextStepClearsIt(t *testing.T) {
	t.Parallel()

	r, id, in, moveMain, _ := rebaseLane(t)
	ctx := t.Context()

	moveMain("docs/a.md")

	if _, err := r.land.Issue(ctx, withChecks(t, r, in), &flow.Decision{Kind: flow.Launch}); err != nil {
		t.Fatal(err)
	}

	if got := landMoveOf(t, r, id); got != "" {
		t.Fatalf("land move %q after the rebase", got)
	}

	if _, err := r.t.StartStep(ctx, id, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	if got := landMoveOf(t, r, id); got != "" {
		t.Fatalf("land move %q after the next step started", got)
	}
}

//nolint:dogsled // the test needs only the runner and the issue's input
func TestLandTakesSubjectAfterRetitle(t *testing.T) {
	t.Parallel()

	r, _, in, _, _ := rebaseLane(t)

	in.Steps = []tracker.Step{
		{ID: 1, Step: tracker.StepCode, Result: tracker.ResDone, Output: tracker.Output{Subject: "Add tsnet transport"}},
		{ID: 2, Step: tracker.StepGroom, Result: tracker.ResDone, Output: tracker.Output{Title: "Add serve transport"}},
		{ID: 3, Step: tracker.StepCode, Result: tracker.ResDone, Output: tracker.Output{Subject: "Add serve transport"}},
	}

	if _, err := r.land.Issue(t.Context(), withChecks(t, r, in), &flow.Decision{Kind: flow.Land}); err != nil {
		t.Fatal(err)
	}

	if got := git(t, r.paths.Root, "log", "--format=%s", "-1", "main"); got != "Add serve transport" {
		t.Fatalf("main head subject %q", got)
	}
}

func TestLandRefusesNames(t *testing.T) {
	t.Parallel()

	r, f, local, in := dirtyLandLane(t)
	ctx := t.Context()
	root, id := r.paths.Root, in.Item.ID

	commitLane(t, r, id, "docs/one.md")
	put(t, filepath.Join(root, "docs", "other.md"), "other\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "user commit")

	head := git(t, root, "rev-parse", "main")

	var (
		refusal error
		checked string
	)

	stub(r).landNames = func(_ context.Context, mode, arg string) error {
		if mode != namesCommit {
			return nil
		}

		checked = arg

		return refusal
	}

	unmoved := func(what string) {
		t.Helper()
		wantUnlanded(t, what, root, head, local)
	}

	broken := context.DeadlineExceeded
	refusal = broken

	if _, err := r.land.Commit(ctx, id, "Add one", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("a land on a moved main: %v", err)
	}

	if _, err := r.land.Commit(ctx, id, "Add one", laneChecks(t, r, id)); !errors.Is(err, broken) {
		t.Fatalf("a failed check: %v", err)
	}

	unmoved("a failed check after a clean rebase")

	if parent := git(t, root, "rev-parse", checked+"~1"); parent != head {
		t.Fatalf("checked %s sits on %s, not the rebased tip on %s", checked, parent, head)
	}

	if r.land.SendBack(ctx, id, broken) {
		t.Fatal("a failed check sent the issue back")
	}

	refusal = &NamesError{Lines: "commit abc: diff holds a name"}

	kind, err := r.land.Issue(ctx, withChecks(t, r, in), &flow.Decision{Kind: flow.Land})
	if err != nil || kind != flow.Launch {
		t.Fatalf("landIssue %q %v", kind, err)
	}

	unmoved("a hit")

	wantSentBackForNames(t, r, id)
	wantCoderOnAdvance(t, r, f, id)

	refusal = nil

	_, err = r.land.Commit(ctx, id, "Add one", laneChecks(t, r, id))
	noErr(t, err)

	if got := git(t, root, "rev-parse", "main"); got != checked {
		t.Fatalf("merged %s, checked %s", got, checked)
	}
}

func wantUnlanded(t *testing.T, what, root, head, local string) {
	t.Helper()

	if got := git(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("%s: main moved to %s", what, got)
	}

	if got := git(t, local, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("%s: %s local commits", what, got)
	}
}

func wantSentBackForNames(t *testing.T, r *Runner, id int64) {
	t.Helper()

	notes := patrolNotes(t, r, id)
	if len(notes) != 1 {
		t.Fatalf("notes %q", notes)
	}

	mustContain(t, "note", notes[0], "commit abc: diff holds a name", "local/public-names")

	if step, _, _, err := r.t.Retried(t.Context(), id); err != nil || step != tracker.StepCode {
		t.Fatalf("retry %q %v, want the code rerun marked", step, err)
	}
}

func TestLandSubjectSkipsNames(t *testing.T) {
	t.Parallel()

	const bad = "zzfakename"

	code := func(subject string) tracker.Step {
		return tracker.Step{Step: tracker.StepCode, Result: tracker.ResDone, Output: tracker.Output{Subject: subject}}
	}
	clean := func(s string) bool { return !strings.Contains(s, bad) }

	got, passed := land.Subject(&flow.Input{Steps: []tracker.Step{code("Add " + bad), code("Fix " + bad)}}, clean)
	if got != "Fix "+bad || passed {
		t.Fatalf("none clean: %q %t", got, passed)
	}

	for _, tc := range []struct {
		name  string
		steps []tracker.Step
	}{
		{"a later clean subject", []tracker.Step{code("Add " + bad), code("Add feature")}},
		{"no clean subject", []tracker.Step{code("Add " + bad)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, _, in, _, _ := rebaseLane(t)
			in.Steps = tc.steps

			var said []string

			stub(r).say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
			stub(r).landNames = func(_ context.Context, mode, arg string) error {
				if mode == namesCommit {
					arg = git(t, r.paths.Root, "log", "--format=%s", "-1", arg)
				}

				if clean(arg) {
					return nil
				}

				return &NamesError{Lines: "text holds a name"}
			}

			_, err := r.land.Issue(t.Context(), withChecks(t, r, in), &flow.Decision{Kind: flow.Land})
			noErr(t, err)

			if log := strings.Join(said, "\n"); !strings.Contains(log, "landing") || strings.Contains(log, bad) {
				t.Fatalf("log %q", log)
			}

			if head := git(t, r.paths.Root, "log", "--format=%s", "-1", "main"); (head == "Add feature") != (len(tc.steps) == 2) ||
				!clean(head) {
				t.Fatalf("main head subject %q", head)
			}
		})
	}
}

func TestApprovedOfDropsAGuardedFileTheRebaseChanged(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, approved := rebaseLane(t)

	moveMain(".claude/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a protected file whose patch changed stayed approved: %+v %t", got, carried)
	}
}

func TestApprovedOfNeedsAnAnsweredLandForACleanRebase(t *testing.T) {
	t.Parallel()

	r, id, in, moveMain, approved := rebaseLane(t)

	moveMain("docs/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	in.Asks[0].AnswerKey = "Rework"

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("an answer other than Land carried over: %+v %t", got, carried)
	}

	in.Asks[0].AnswerKey = "Land"
	in.Asks[0].Answered = 1 << 40

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("an answer newer than the rebase carried over: %+v %t", got, carried)
	}

	in.Asks = nil

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("no answer carried over: %+v %t", got, carried)
	}
}

func TestApprovedOfIgnoresARefreshRebase(t *testing.T) {
	t.Parallel()

	r, id, in, moveMain, approved := rebaseLane(t)

	moveMain("docs/a.md")

	if err := r.refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a rerun rebase carried an answer over: %+v %t", got, carried)
	}

	moveMain("docs/b.md")

	_, err := r.refreshKeeping(t.Context(), id, answeredRef(id))
	noErr(t, err)

	if got, carried := approved(); len(got) == 0 || !carried {
		t.Fatalf("a kept answered change carried nothing: %+v %t", got, carried)
	}

	in.Steps = append(in.Steps, tracker.Step{ID: 6, Step: tracker.StepCode, Result: tracker.ResDone})

	if got, carried := approved(); len(got) != 0 || carried {
		t.Fatalf("a code step after the ask kept the answer: %+v %t", got, carried)
	}
}

// endLaneStep records a step of the lane that ended on the lane as it stands.
func endLaneStep(t *testing.T, r *Runner, id int64, step, role, result string) {
	t.Helper()

	ctx := t.Context()

	st, err := r.t.StartStep(ctx, id, step, role, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	_, tree, err := r.state(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	base, err := r.laneBase(ctx, r.Worktree(id))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: result, Tree: tree, Base: base}); err != nil {
		t.Fatal(err)
	}
}

func laneInput(t *testing.T, r *Runner, id int64) *flow.Input {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	in, err := r.Input(hostCtx(t, r), &i)
	if err != nil {
		t.Fatal(err)
	}

	return in
}

// landsOrAsks is a land, or the Land question a change that needs the user's tap gets.
func landsOrAsks(d *flow.Decision) bool {
	return d.Kind == flow.Land || asksFinal(d)
}

func asksFinal(d *flow.Decision) bool { return d.Kind == flow.AskUser && d.Ask.Kind == flow.AskFinal }

func launchesChecks(d *flow.Decision) bool {
	return d.Kind == flow.Launch && d.Step == tracker.StepChecks
}

func TestLandMovedKeepsTreeAndChangesBase(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, _ := rebaseLane(t)

	endLaneStep(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone)
	endLaneStep(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed)
	endLaneStep(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean)

	before := laneInput(t, r, id)
	if d := flow.Next(before); launchesChecks(&d) {
		t.Fatalf("checks passed on the lane as it stands: %+v", d)
	}

	moveMain("Makefile")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	after := laneInput(t, r, id)
	if after.Tree != before.Tree || after.Base == before.Base || after.Base == "" {
		t.Fatalf("tree %q then %q, base %q then %q", before.Tree, after.Tree, before.Base, after.Base)
	}

	if d := flow.Next(after); flow.PassedChecks(after) != nil || d.Kind == flow.Land {
		t.Fatalf("a rebased lane kept its checks: %+v", d)
	}

	endLaneStep(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed)

	again := laneInput(t, r, id)
	if d := flow.Next(again); d.Kind == flow.Launch {
		t.Fatalf("the rerun checks did not carry the review: %+v", d)
	}

	if d := flow.Next(again); !landsOrAsks(&d) {
		t.Fatalf("not landable after the rerun: %+v", d)
	}
}

// laneChecks is a passed checks step on the worktree as it stands.
func laneChecks(t *testing.T, r *Runner, id int64) *tracker.Step {
	t.Helper()

	tree, base, _ := r.treeAndBase(t.Context(), &tracker.Item{ID: id, Kind: tracker.KindIssue})

	return &tracker.Step{ID: 1000, Step: tracker.StepChecks, Result: tracker.ResPassed, Tree: tree, Base: base}
}

// withChecks gives in the worktree's tree and base and a checks step passed on them.
func withChecks(t *testing.T, r *Runner, in *flow.Input) *flow.Input {
	t.Helper()

	c := laneChecks(t, r, in.Item.ID)
	in.Tree, in.Base = c.Tree, c.Base
	in.Steps = append(in.Steps, *c)

	return in
}

// wantRecheckOnly fails if the issue's land left a failure, note or retry, or its next move is no checks run.
func wantRecheckOnly(t *testing.T, r *Runner, id int64) {
	t.Helper()

	_, failed := r.savedFailure(t.Context(), id)

	if got, notes := problems(t, r, id), patrolNotes(t, r, id); len(got)+len(notes) != 0 || failed || r.land.Delayed(id) {
		t.Fatalf("problems %q, notes %q, failed %t, delayed %t", got, notes, failed, r.land.Delayed(id))
	}

	if step, _, _, err := r.t.Retried(t.Context(), id); err != nil || step != "" {
		t.Fatalf("retry %q %v, want none", step, err)
	}

	next := laneInput(t, r, id)
	next.Item.Shape.Review = tracker.ReviewNone
	next.Item.Extra.Skips = map[string]string{tracker.StepReview: "not under test"}

	if d := flow.Next(next); !launchesChecks(&d) && !asksFinal(&d) {
		t.Fatalf("next decision %+v, want checks or the Land question", d)
	}
}

func TestLandRefusesAChangedLane(t *testing.T) {
	t.Parallel()

	laneFile := func(r *Runner, id int64) string { return filepath.Join(r.Worktree(id), "docs", "one.md") }
	nothing := func(*testing.T, *Runner, int64) {}

	for name, tc := range map[string]struct {
		file, proposed bool
		change         func(t *testing.T, r *Runner, id int64)
		noChecks       bool
		differs        string
	}{
		"a file edited": {file: true, differs: ": tree ", change: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			put(t, laneFile(r, id), "edited\n")
		}},
		"refreshed onto a moved main": {file: true, differs: ": base ", change: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			moveMain(t, r.paths.Root, "docs/other.md", "other\n")
			noErr(t, r.refresh(t.Context(), id))
		}},
		"reverted to empty": {file: true, differs: ": tree ", change: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			noErr(t, os.Remove(laneFile(r, id)))
		}},
		"another local proposal beside a file": {file: true, proposed: true, differs: ": tree ",
			change: func(t *testing.T, r *Runner, id int64) {
				t.Helper()
				proposeLocal(t, r, id, "claude/a.md", "other\n")
			}},
		"another proposal of a local-only change": {proposed: true, differs: ": tree ",
			change: func(t *testing.T, r *Runner, id int64) {
				t.Helper()
				proposeLocal(t, r, id, "claude/a.md", "other\n")
			}},
		"no checks step": {file: true, noChecks: true, differs: ": no passed checks step", change: nothing},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, local, in := dirtyLandLane(t)
			ctx := t.Context()
			id, root := in.Item.ID, r.paths.Root

			if !tc.proposed {
				withdrawAll(t, r, id)
			}

			if tc.file {
				put(t, laneFile(r, id), "one\n")
			}

			endLaneStep(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone)

			if !tc.noChecks {
				endLaneStep(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed)
			}

			before := laneInput(t, r, id)
			tc.change(t, r, id)
			head := git(t, root, "rev-parse", "main")

			var said []string

			stub(r).say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }

			kind, err := r.land.Issue(ctx, before, &flow.Decision{Kind: flow.Land})
			if err != nil || kind != flow.Land || len(f.ran) != 0 {
				t.Fatalf("landIssue %q %v, ran %v", kind, err, f.ran)
			}

			wantUnlanded(t, name, root, head, local)
			mustContain(t, "board", strings.Join(said, "\n"), "#"+strconv.FormatInt(id, 10)+" did not land",
				land.ErrStale.Error()+tc.differs)
			wantRecheckOnly(t, r, id)
		})
	}

	t.Run("unmerged", wantUnmergedRefused)
}

// withdrawAll withdraws every proposal of the issue.
func withdrawAll(t *testing.T, r *Runner, id int64) {
	t.Helper()

	ps, err := store(t, r).List(t.Context(), proposal.Filter{Issue: id})
	noErr(t, err)

	for k := range ps {
		_, err = store(t, r).Withdraw(t.Context(), ps[k].ID, "issue:"+strconv.FormatInt(id, 10))
		noErr(t, err)
	}
}

func wantUnmergedRefused(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := conflictLane(t, r, root)
	checked := laneChecks(t, r, id)

	checkConflict(t, r, root, id, r.refresh(t.Context(), id))

	head := git(t, root, "rev-parse", "main")

	if _, err := r.land.Commit(t.Context(), id, "Fix docs", checked); !errors.Is(err, land.ErrStale) {
		t.Fatalf("land %v", err)
	}

	if got := git(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("main moved to %s", got)
	}

	if got := git(t, r.Worktree(id), "diff", "--name-only", "--diff-filter=U"); got != "docs/a.md" {
		t.Fatalf("unmerged files %q", got)
	}
}

// landedSteps: an older review with blockers, the code round that fixed them and the checks a Land was asked on.
func landedSteps(tree string) []tracker.Step {
	return []tracker.Step{
		{ID: 3, Step: tracker.StepReview, Result: tracker.ResFindings, Started: 30, Ended: 31,
			Output: tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}}},
		{ID: 4, Step: tracker.StepCode, Result: tracker.ResDone, Started: 40, Ended: 41},
		{ID: 5, Step: tracker.StepChecks, Result: tracker.ResPassed, Started: 50, Ended: 51, Tree: tree},
	}
}

func landOn(id, step, at int64, question string) tracker.Ask {
	return tracker.Ask{ID: id, Step: step, Answered: at, AnswerKey: "Land", Question: question,
		Options: []tracker.Option{{Key: "Land", Action: tracker.ActLand}}}
}

// issueInput is the flow's view of the lane with the change and tree as they stand.
func issueInput(t *testing.T, r *Runner, id int64, steps []tracker.Step, asks ...tracker.Ask) *flow.Input {
	t.Helper()

	in := &flow.Input{
		Item: tracker.Item{ID: id, Kind: tracker.KindIssue, State: tracker.StateWorking,
			Shape: tracker.Shape{Review: tracker.ReviewSonnet, Rounds: 1, Design: tracker.DesignNone, Land: tracker.LandAuto}},
		Steps: steps, Asks: asks,
	}

	var err error

	in.Changed, in.Tree, err = r.state(t.Context(), id)
	noErr(t, err)

	return in
}

func wantLands(t *testing.T, r *Runner, in *flow.Input) {
	t.Helper()

	in.Approved, in.Carried = r.approvedOf(t.Context(), in)

	if d := flow.Next(in); d.Kind != flow.Land {
		t.Fatalf("decision %+v, want Land with no question and no review", d)
	}
}

func TestApprovedOfCarriesALandOnTheCurrentTree(t *testing.T) {
	t.Parallel()

	r, id, _, _, _ := rebaseLane(t) //nolint:dogsled // the test needs only the runner and the issue
	tree := issueInput(t, r, id, nil).Tree
	in := issueInput(t, r, id, landedSteps(tree), landOn(1, 5, 100, ""))

	got, carried := r.approvedOf(t.Context(), in)
	if want := flow.TapReasons(in); len(want) == 0 || fmt.Sprint(got) != fmt.Sprint(want) || !carried {
		t.Fatalf("approved %+v %t, want every tap reason %+v carried", got, carried, want)
	}

	wantLands(t, r, in)
}

func TestLandThroughACleanRebaseNeedsNoSecondTap(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, _ := rebaseLane(t)
	before := issueInput(t, r, id, nil).Tree

	moveMain("docs/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	in := issueInput(t, r, id, landedSteps(before), landOn(1, 5, 100, "Protected files changed:\n  - .claude/a.md"))
	if in.Tree == before {
		t.Fatal("the rebase left the tree as it was")
	}

	in.Steps = append(in.Steps, tracker.Step{ID: 6, Step: tracker.StepChecks, Result: tracker.ResPassed, Started: 60, Ended: 61, Tree: in.Tree})

	wantLands(t, r, in)
}

func TestApprovedOfKeepsAReasonNamedInAnEarlierLand(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, _ := rebaseLane(t)

	moveMain("docs/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	asks := []tracker.Ask{landOn(1, 4, 100, "Protected files changed:\n  - .claude/a.md"), landOn(2, 5, 101, "")}

	got, carried := r.approvedOf(t.Context(), issueInput(t, r, id, landedSteps(""), asks...))
	if len(got) != 1 || got[0].Kind != flow.ReasonProtected || !carried {
		t.Fatalf("a reason an earlier Land named: %+v %t", got, carried)
	}
}

func TestApprovedOfStopsEarlierLandsAtAnotherAnswer(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, _ := rebaseLane(t)

	moveMain("docs/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	named := "Protected files changed:\n  - .claude/a.md"
	rework := tracker.Ask{ID: 2, Step: 5, Answered: 101, AnswerKey: "Rework", Options: []tracker.Option{{Key: "Rework", Action: tracker.ActReply}}}

	for name, asks := range map[string][]tracker.Ask{
		"a Rework between":          {landOn(1, 4, 100, named), rework, landOn(3, 5, 102, "")},
		"a step not of the attempt": {landOn(1, 99, 100, named), landOn(2, 5, 101, "")},
	} {
		got, carried := r.approvedOf(t.Context(), issueInput(t, r, id, landedSteps(""), asks...))
		if len(got) != 0 || carried {
			t.Errorf("%s: an earlier Land named a reason: %+v %t", name, got, carried)
		}
	}
}

func TestApprovedOfAsksAgainWhenAnEarlierLandsPatchChanged(t *testing.T) {
	t.Parallel()

	r, id, _, moveMain, _ := rebaseLane(t)

	moveMain(".claude/a.md")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	asks := []tracker.Ask{landOn(1, 4, 100, "Protected files changed:\n  - .claude/a.md"), landOn(2, 5, 101, "")}

	got, carried := r.approvedOf(t.Context(), issueInput(t, r, id, landedSteps(""), asks...))
	if len(got) != 0 || carried {
		t.Fatalf("a protected file whose patch changed stayed approved: %+v %t", got, carried)
	}
}

// patrolNotes are the bodies of the issue's comments, each by patrol and none awaiting an answer.
func patrolNotes(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	if un := tracker.Unanswered(cs); len(un) != 0 {
		t.Fatalf("patrol comments await an answer: %+v", un)
	}

	out := make([]string, 0, len(cs))

	for _, c := range cs {
		if c.Author != tracker.RolePatrol {
			t.Fatalf("comment by %q: %q", c.Author, c.Body)
		}

		out = append(out, c.Body)
	}

	return out
}

// rebasedEvents are the texts of the item's rebase events, and fails on any patrol comment.
func rebasedEvents(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	if notes := patrolNotes(t, r, id); len(notes) != 0 {
		t.Fatalf("a rebase left comments %q", notes)
	}

	feed, err := r.t.Feed(t.Context(), id, 0, 100)
	noErr(t, err)

	var out []string

	for k := range feed {
		if feed[k].Kind == tracker.EventRebased {
			out = append(out, feed[k].Text)
		}
	}

	return out
}

func TestCleanRebaseLeavesAnEvent(t *testing.T) {
	t.Parallel()

	for name, rebase := range map[string]func(r *Runner, id int64) error{
		"land": func(r *Runner, id int64) error {
			_, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id))

			return err
		},
		"refresh": func(r *Runner, id int64) error { return r.refresh(t.Context(), id) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, id, _, moveMain, _ := rebaseLane(t)

			moveMain("docs/c.md")

			want := "onto main at " + git(t, r.paths.Root, "rev-parse", "--short", "main") + "; main changed: docs/c.md"

			if err := rebase(r, id); err != nil && !errors.Is(err, ErrMoved) {
				t.Fatal(err)
			}

			if got := rebasedEvents(t, r, id); !slices.Equal(got, []string{want}) {
				t.Fatalf("events %q, want %q", got, want)
			}
		})
	}
}

func TestCleanRebaseEventCapsTheFileList(t *testing.T) {
	t.Parallel()

	r, id, _, _, _ := rebaseLane(t) //nolint:dogsled // the test needs only the runner and the issue

	for i := range noteFiles + 2 {
		moveMain(t, r.paths.Root, fmt.Sprintf("docs/m%02d.md", i), "x\n")
	}

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v", err)
	}

	events := rebasedEvents(t, r, id)
	if len(events) != 1 || !strings.HasSuffix(events[0], "docs/m09.md and 2 more") {
		t.Fatalf("events %q", events)
	}
}

func TestConflictingRebaseLeavesAPatrolNote(t *testing.T) {
	t.Parallel()

	r, id, _, _, _ := rebaseLane(t) //nolint:dogsled // the test needs only the runner and the issue

	moveMain(t, r.paths.Root, "docs/a.md", "1\n2\n3\n4\n5\n6\n7\n8\nmain\n")

	if _, err := r.land.Commit(t.Context(), id, "edit", laneChecks(t, r, id)); !errors.Is(err, ErrConflict) {
		t.Fatalf("land %v", err)
	}

	want := "Patrol could not rebase onto main at " + git(t, r.paths.Root, "rev-parse", "--short", "main") +
		": conflict in docs/a.md; the coder resolves it"
	if got := patrolNotes(t, r, id); !slices.Equal(got, []string{want}) {
		t.Fatalf("notes %q, want %q", got, want)
	}
}

func TestCoderResolutionLeavesAPatrolNote(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		conflicts []string
		want      string
	}{
		"none changed":    {[]string{"docs/a.md"}, "The coder resolved the conflict in docs/a.md; no protected or risky file changed"},
		"protected patch": {[]string{"docs/a.md", ".claude/a.md"}, "The coder resolved the conflict in .claude/a.md, docs/a.md; protected or risky files whose patch changed: .claude/a.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, id, _, _, _ := rebaseLane(t)

			for _, p := range tc.conflicts {
				moveMain(t, r.paths.Root, p, "1\n2\n3\n4\n5\n6\n7\n8\nmain\n")
			}

			before := laneChecks(t, r, id)
			if _, err := r.land.Commit(t.Context(), id, "edit", before); !errors.Is(err, ErrConflict) {
				t.Fatalf("land %v", err)
			}

			for _, p := range tc.conflicts {
				put(t, filepath.Join(r.Worktree(id), p), "both\n")
			}

			st := &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder, Round: 1}

			end := applied(t, r, st)
			if end.Result != tracker.ResDone {
				t.Fatalf("end %+v", end)
			}

			want := slices.Sorted(slices.Values(tc.conflicts))
			if got := slices.Sorted(slices.Values(end.Output.Repatched)); end.Output.SetAside != before.Tree || !slices.Equal(got, want) {
				t.Errorf("set aside %q repatched %q, want %q %q", end.Output.SetAside, got, before.Tree, want)
			}

			notes := patrolNotes(t, r, id)
			if len(notes) < 2 || notes[len(notes)-1] != tc.want {
				t.Fatalf("notes %q, want the last to be %q", notes, tc.want)
			}
		})
	}
}

// checkOnMain says the worktree is main with its docs/a.md edit on top.
func checkOnMain(t *testing.T, wt, root string) {
	t.Helper()

	if _, err := os.Stat(filepath.Join(wt, "docs", "c.md")); err != nil {
		t.Fatalf("main's fix is not in the worktree: %v", err)
	}

	if git(t, wt, "rev-parse", "HEAD") != git(t, root, "rev-parse", "main") || git(t, wt, "diff", "--name-only", "main") != "docs/a.md" {
		t.Fatal("the worktree is not main plus its edit")
	}
}

func TestSlowPreviewFailsOnlyItsIssue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	slow, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "slow"})
	if err != nil {
		t.Fatal(err)
	}

	fast, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "fast"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

	r.Running().Slots[tracker.KindIssue] = 2
	stub(r).preview = func(ctx context.Context, lane string, _ bool) (string, error) {
		if lane == Lane(slow) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("preview context has no deadline")
			}

			return "", context.DeadlineExceeded
		}

		return "Main's page as it is: http://x/patrol\n", nil
	}

	ticks(t, r, 6)

	got := problems(t, r, slow)
	if len(got) == 0 || slices.ContainsFunc(got, func(p string) bool { return !strings.Contains(p, "deadline exceeded") }) {
		t.Fatalf("slow issue problems %q", got)
	}

	if got = problems(t, r, fast); len(got) != 0 {
		t.Fatalf("fast issue got problems %q", got)
	}

	if !slices.Contains(f.ran, "designer") {
		t.Fatalf("the fast issue's step did not start: %v", f.ran)
	}
}

// tickUntil ticks, waiting for no flight, until done.
func tickUntil(t *testing.T, r *Runner, done func() bool) {
	t.Helper()

	testkit.Eventually(t, "ticks get there", func() bool {
		r.Tick(hostCtx(t, r))

		return done()
	})
}

func TestPreviewBuildOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	r.tun.PreviewBuildTimeout = 7 * time.Minute
	ctx := t.Context()
	ids := make([]int64, 2)

	for k, title := range []string{"slow", "fast"} {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		ids[k] = id
	}

	slow, fast := ids[0], ids[1]

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

	r.Running().Slots[tracker.KindIssue] = 2
	r.ItemWait = 20 * time.Second

	var (
		mu       sync.Mutex
		builds   int
		deadline time.Duration
		started  = map[string]int{} // slow's builds when the lane's first preview started
	)

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	stub(r).buildPreview = func(bctx context.Context, lane string) error {
		if lane != Lane(slow) {
			return nil
		}

		mu.Lock()
		builds++

		if d, ok := bctx.Deadline(); ok {
			deadline = time.Until(d)
		}
		mu.Unlock()

		<-release

		return nil
	}
	stub(r).preview = func(_ context.Context, lane string, _ bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()

		if _, ok := started[lane]; !ok {
			started[lane] = builds
		}

		return "Main's page as it is: http://x/patrol\n", nil
	}

	seen := func(lane string) bool {
		mu.Lock()
		defer mu.Unlock()

		_, ok := started[lane]

		return ok
	}

	tickUntil(t, r, func() bool {
		ok := seen(Lane(fast))

		mu.Lock()
		defer mu.Unlock()

		return ok && builds > 0
	})

	mu.Lock()
	_, early := started[Lane(slow)]
	left := deadline
	mu.Unlock()

	if early {
		t.Fatal("the slow issue's step started while its preview built")
	}

	if left <= r.ItemWait || left > r.tun.PreviewBuildTimeout {
		t.Fatalf("build deadline in %v; want past the item budget %v, within %v", left, r.ItemWait, r.tun.PreviewBuildTimeout)
	}

	if got := r.PreviewBuilds()[slow]; got != tracker.StepMockup {
		t.Fatalf("preview builds name %q for the slow issue while it builds, want mockup", got)
	}

	free()
	tickUntil(t, r, func() bool { return seen(Lane(slow)) })

	if got, ok := r.PreviewBuilds()[slow]; ok {
		t.Fatalf("preview builds still name %q after the build", got)
	}

	mu.Lock()
	defer mu.Unlock()

	if started[Lane(slow)] != 1 {
		t.Fatalf("%d builds before the slow issue's designer, want 1", started[Lane(slow)])
	}
}

// uiIssue files an issue whose groom asks a mockup and design.
func uiIssue(t *testing.T, r *Runner, f *fakeSessions) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})
	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }

	return id
}

func TestPreviewRebuiltForChangedLane(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)

	var builds atomic.Int64

	stub(r).buildPreview = func(context.Context, string) error {
		if builds.Add(1) > 1 {
			return nil
		}

		// The lane changes under the first build, so no launch may use it up.
		return os.WriteFile(filepath.Join(r.Worktree(id), "changed.txt"), []byte("x\n"), 0o600)
	}
	stub(r).preview = func(context.Context, string, bool) (string, error) {
		return fmt.Sprintf("page-of-build=%d\n", builds.Load()), nil
	}

	ticks(t, r, 6)

	if got := f.prompts["designer"]; len(got) == 0 || !strings.Contains(got[0], "page-of-build=2\n") {
		t.Fatalf("designer prompts %q, want the first on the second build", got)
	}
}

func TestCloseStopsPreviewBuild(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)
	entered := make(chan struct{})

	var inWorktree atomic.Bool

	stub(r).buildPreview = func(ctx context.Context, _ string) error {
		close(entered)
		<-ctx.Done()

		_, err := os.Stat(r.Worktree(id))
		inWorktree.Store(err == nil)

		return context.Cause(ctx)
	}

	tickUntil(t, r, func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	if err := r.Close(t.Context(), id, "not needed"); err != nil {
		t.Fatal(err)
	}

	r.flights.Wait()

	if !inWorktree.Load() {
		t.Fatal("the worktree went before the build ended")
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems %q after the close", got)
	}

	if _, err := os.Stat(r.Worktree(id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worktree stat = %v, want it gone", err)
	}
}

// runUIMajor files an issue whose groom asks a mockup and design and ticks until the designer ran, answering with
// dump; it returns the designer's prompts and the dirs DumpPreview was asked for.
func runUIMajor(t *testing.T, dump func(lane, dir string) string) (prompts, dirs []string) {
	t.Helper()

	r, f, _ := newRunner(t)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)
	f.answers["designer"] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page: http://x/patrol\n", nil }
	stub(r).dumpPreview = func(context.Context) DumpStart {
		return func(_ context.Context, lane, dir string) string {
			if lane != Lane(id) {
				t.Errorf("dump lane %q, want %q", lane, Lane(id))
			}

			dirs = append(dirs, dir)

			return dump(lane, dir)
		}
	}

	ticks(t, r, 6)

	return f.prompts["designer"], dirs
}

func TestSlowDumpRunsOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ids := []int64{uiIssue(t, r, f), uiIssue(t, r, f)}
	r.Running().Slots[tracker.KindIssue] = 2
	r.ItemWait = 20 * time.Second

	var (
		mu      sync.Mutex
		started = map[string]bool{}
		dumps   atomic.Int64
		bounded atomic.Bool
	)

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	stub(r).preview = func(_ context.Context, lane string, _ bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()

		started[lane] = true

		return "Fixture page: http://x/patrol\n", nil
	}
	stub(r).dumpPreview = func(ctx context.Context) DumpStart {
		if dumps.Add(1) == 1 {
			_, ok := ctx.Deadline()
			bounded.Store(ok)

			<-release
		}

		return func(_ context.Context, lane, _ string) string { return "Dump page of " + lane + "\n" }
	}

	seen := func() int {
		mu.Lock()
		defer mu.Unlock()

		return len(started)
	}

	tickUntil(t, r, func() bool { return seen() == 1 })

	// The held dump's issue is the one that has not started.
	mu.Lock()

	slow := Lane(ids[0])
	if started[slow] {
		slow = Lane(ids[1])
	}
	mu.Unlock()

	if bounded.Load() {
		t.Fatal("the item budget bounds the dump")
	}

	free()
	tickUntil(t, r, func() bool { return seen() == 2 })
	r.flights.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()

	if !slices.ContainsFunc(f.prompts["designer"], func(p string) bool { return strings.Contains(p, "Dump page of "+slow+"\n") }) {
		t.Fatalf("no designer prompt carries the held dump's lines: %q", f.prompts["designer"])
	}
}

func TestCloseStopsSlowDump(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)
	entered := make(chan struct{})

	var canceled atomic.Bool

	stub(r).dumpPreview = func(ctx context.Context) DumpStart {
		close(entered)
		<-ctx.Done()
		canceled.Store(true)

		return func(context.Context, string, string) string { return "" }
	}

	tickUntil(t, r, func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	if err := r.Close(t.Context(), id, "not needed"); err != nil {
		t.Fatal(err)
	}

	r.flights.Wait()

	if !canceled.Load() {
		t.Fatal("the close left the dump running")
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems %q after the close", got)
	}
}

func TestPreviewServedOutsideTick(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ids := []int64{uiIssue(t, r, f), uiIssue(t, r, f)}
	r.Running().Slots[tracker.KindIssue] = 2

	var (
		mu     sync.Mutex
		served = map[string]bool{}
		held   string
	)

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })

	t.Cleanup(func() {
		free()
		r.flights.Wait()
	})

	stub(r).dumpPreview = func(context.Context) DumpStart {
		return func(_ context.Context, lane, _ string) string { return "Dump page of " + lane + "\n" }
	}
	stub(r).preview = func(_ context.Context, lane string, _ bool) (string, error) {
		mu.Lock()

		first := held == ""
		if first {
			held = lane
		}
		mu.Unlock()

		if first {
			<-release
		}

		mu.Lock()
		defer mu.Unlock()

		served[lane] = true

		return "Fixture page of " + lane + "\n", nil
	}

	other := func() bool {
		mu.Lock()
		defer mu.Unlock()

		return len(served) == 1
	}

	tickUntil(t, r, other)
	tickUntil(t, r, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return len(f.prompts["designer"]) > 0
	})

	free()
	r.flights.Wait()
	ticks(t, r, 4)

	r.mu.Lock()
	defer r.mu.Unlock()

	if held != Lane(ids[0]) && held != Lane(ids[1]) {
		t.Fatalf("held lane %q", held)
	}

	both := func(p string) bool {
		page := strings.Index(p, "Fixture page of "+held+"\n")

		return page >= 0 && strings.Index(p, "Dump page of "+held+"\n") > page
	}

	if !slices.ContainsFunc(f.prompts["designer"], both) {
		t.Fatalf("no designer prompt carries the held lane's pages: %q", f.prompts["designer"])
	}
}

func TestStopEndsServedPreview(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// rebuild is the build after the lane changed under the served pages; nil: the lane stays.
		rebuild func(ctx context.Context) error
	}{
		{name: "waiting for the step"},
		{name: "during a rebuild", rebuild: func(ctx context.Context) error {
			<-ctx.Done()

			return context.Cause(ctx)
		}},
		{name: "after a failed rebuild", rebuild: func(context.Context) error { return errNoAnswer }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := uiIssue(t, r, f)

			var ended []string

			stub(r).dumpPreview = func(context.Context) DumpStart {
				return func(_ context.Context, _, dir string) string {
					put(t, filepath.Join(dir, "dump.json"), "{}")

					return "Dump page\n"
				}
			}
			stub(r).preview = func(context.Context, string, bool) (string, error) { return "Fixture page\n", nil }
			stub(r).endPreview = func(_ context.Context, lane string, last bool) {
				ended = append(ended, lane+" "+strconv.FormatBool(last))
			}

			// The pages are served outside the tick and the step waits for the next one.
			r.mu.Lock()
			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)
			r.buildAway(t.Context(), &i, tracker.StepDesign, &previewDelay{})
			r.mu.Unlock()
			r.flights.Wait()

			dump := filepath.Join(r.dumpDir(id), "dump.json")
			if _, err = os.Stat(dump); err != nil {
				t.Fatalf("no dump served: %v", err)
			}

			ended = nil

			if tc.rebuild != nil {
				stub(r).buildPreview = func(ctx context.Context, _ string) error { return tc.rebuild(ctx) }

				r.mu.Lock()
				r.previewDue(t.Context(), &flow.Input{Item: i, Tree: "changed"}, tracker.StepDesign)
				r.mu.Unlock()
			}

			noErr(t, r.Close(t.Context(), id, "not needed"))
			r.flights.Wait()

			if !slices.Equal(ended, []string{Lane(id) + " true"}) {
				t.Errorf("EndPreview calls %q, want the lane's with last", ended)
			}

			if _, err = os.Stat(dump); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the dump stayed: %v", err)
			}
		})
	}
}

func TestBuildAwayLogsParts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		outcome string
		build   error
		cut     bool
		parts   string
	}{
		{outcome: "ready", parts: "pages 2s, diff 3s, shift 4s"},
		{outcome: "failed", build: errNoAnswer, parts: "pages 0s, diff 0s, shift 0s"},
		{outcome: "cut", cut: true, parts: "pages 0s, diff 0s, shift 0s"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := uiIssue(t, r, f)

			var (
				mu   sync.Mutex
				said []string
			)

			stub(r).say = func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()

				if line := fmt.Sprintf(format, args...); strings.HasPrefix(line, "preview prep") {
					said = append(said, line)
				}
			}
			stub(r).buildPreview = func(ctx context.Context, _ string) error {
				if tc.cut {
					<-ctx.Done()

					return context.Cause(ctx)
				}

				return tc.build
			}
			stub(r).sweep = func(context.Context, string) (Sweep, error) {
				return Sweep{Pages: 2 * time.Second, Diff: 3 * time.Second, Shift: 4 * time.Second}, errNoAnswer
			}

			r.mu.Lock()
			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)
			r.buildAway(t.Context(), &i, tracker.StepDesign, &previewDelay{})
			r.mu.Unlock()

			if tc.cut {
				r.stopBuild(t.Context(), id)
			}

			r.flights.Wait()

			mu.Lock()
			defer mu.Unlock()

			head := fmt.Sprintf("preview prep #%d %s %s:", id, tracker.StepDesign, tc.outcome)
			if len(said) != 1 || !strings.HasPrefix(said[0], head) || !strings.Contains(said[0], tc.parts) {
				t.Errorf("preparation lines %q, want one %q with %q", said, head, tc.parts)
			}

			db, err := storetest.Open(t, r.paths)
			noErr(t, err)

			events, err := journal.List(t.Context(), db, &journal.Query{Item: id, Kinds: []string{tracker.EventPrepared}})
			noErr(t, err)

			got := make([]string, 0, len(events))
			for k := range events {
				got = append(got, string(events[k].Payload))
			}

			want := fmt.Sprintf(`{"outcome":%q,"step":%q}`, tc.outcome, tracker.StepDesign)
			if !slices.Equal(got, []string{want}) {
				t.Errorf("preparation events %q of #%d, want %s", got, id, want)
			}
		})
	}
}

func TestPreviewDueSkipsConflictedMockup(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	i, err := r.t.Get(t.Context(), uiIssue(t, r, f))
	noErr(t, err)

	var built atomic.Int32

	stub(r).buildPreview = func(context.Context, string) error {
		built.Add(1)

		return nil
	}

	due := func(conflict ...string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return r.previewDue(t.Context(), &flow.Input{Item: i, Conflict: conflict}, tracker.StepMockup)
	}

	conflicted := due("ui/src/a.tsx")

	r.flights.Wait()

	if conflicted || built.Load() != 0 {
		t.Errorf("conflicted lane: due %v, %d builds, want none", conflicted, built.Load())
	}

	clean := due()

	r.flights.Wait()

	if !clean || built.Load() != 1 {
		t.Errorf("clean lane: due %v, %d builds, want one", clean, built.Load())
	}
}

func TestDesignStepNamesDumpPage(t *testing.T) {
	t.Parallel()

	prompts, dirs := runUIMajor(t, func(_, dir string) string { return "Dump page: http://d/patrol (dump: " + dir + "/dump.json)\n" })

	if len(prompts) == 0 || len(dirs) != len(prompts) {
		t.Fatalf("%d designer prompts for %d dumps", len(prompts), len(dirs))
	}

	for k, p := range prompts {
		fixture, dump := strings.Index(p, "Fixture page: http://x/patrol"), strings.Index(p, "Dump page: http://d/patrol (dump: "+dirs[k])

		if fixture < 0 || dump < fixture {
			t.Errorf("prompt %d lacks the dump lines after the fixture ones: %s", k, p)
		}

		if !strings.Contains(dirs[k], filepath.Join("issues", "dumps", "i")) {
			t.Errorf("dump dir %q is not the lane's dump dir", dirs[k])
		}
	}
}

func TestDumpFailureKeepsStep(t *testing.T) {
	t.Parallel()

	prompts, _ := runUIMajor(t, func(_, _ string) string { return "No dump page: patrol is not running; walk the fixture page only.\n" })

	if len(prompts) == 0 {
		t.Fatal("the designer step did not start")
	}

	for _, p := range prompts {
		if !strings.Contains(p, "No dump page: ") || !strings.Contains(p, "Fixture page: http://x/patrol") {
			t.Errorf("prompt lacks the failure line or the fixture page: %s", p)
		}
	}
}

func TestFailedPreviewStopsMainWhenAlone(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("ui/src/a.tsx")
	g.Groom.UIMajor = true
	f.answers["lead"] = ans(tracker.ResGroomed, g)

	var got []string

	stub(r).preview = func(context.Context, string, bool) (string, error) { return "", tracker.ErrInvalid }
	stub(r).endPreview = func(_ context.Context, lane string, last bool) { got = append(got, lane+" "+strconv.FormatBool(last)) }

	ticks(t, r, 6)

	if len(got) == 0 || got[0] != Lane(id)+" true" {
		t.Fatalf("EndPreview calls %q, want the lane's with last", got)
	}
}

// brokenPreview counts a runner's failing preview on a frozen clock: tries, failures and the errors logged for them.
type brokenPreview struct {
	now, attempts, fails, errs atomic.Int64
	fixed                      atomic.Bool
}

// breakPreview makes the preview's build or start, as failing says, fail until fixed.
func breakPreview(r *Runner, failing string) *brokenPreview {
	p := &brokenPreview{}
	p.now.Store(time.Now().UnixNano())

	r.Clock = func() time.Time { return time.Unix(0, p.now.Load()) }
	stub(r).errSink = func(_ context.Context, key string, _ int64, _, _ string, _ ...any) {
		if key == "runner-advance" {
			p.errs.Add(1)
		}
	}

	try := func(at string) error {
		if at != failing {
			return nil
		}

		p.attempts.Add(1)

		if p.fixed.Load() {
			return nil
		}

		p.fails.Add(1)

		return errNoAnswer
	}
	stub(r).buildPreview = func(context.Context, string) error { return try("build") }
	stub(r).preview = func(context.Context, string, bool) (string, error) {
		return "Fixture page: http://x/patrol\n", try("start")
	}

	return p
}

// ticksAway ticks eight times, waiting out each tick's flights.
func ticksAway(t *testing.T, r *Runner) {
	t.Helper()

	for range 8 {
		r.Tick(t.Context())
		r.flights.Wait()
	}
}

func TestFailedPreviewWaitsBeforeRetry(t *testing.T) {
	t.Parallel()

	for _, failing := range []string{"build", "start"} {
		t.Run(failing, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := uiIssue(t, r, f)
			p := breakPreview(r, failing)

			expect := func(when string, want int64) {
				t.Helper()

				ticksAway(t, r)

				if p.attempts.Load() != want || p.errs.Load() != p.fails.Load() {
					t.Fatalf("%s: %d attempts, %d errors for %d failures; want %d attempts",
						when, p.attempts.Load(), p.errs.Load(), p.fails.Load(), want)
				}
			}
			pass := func(d time.Duration) { p.now.Add(int64(d)) }

			expect("frozen clock", 1)

			if got := problems(t, r, id); !slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, "preview: ") }) {
				t.Fatalf("problems %q, want the preview's", got)
			}

			if r.flaggedProblem(id) == "" || slices.Contains(r.Holders, id) {
				t.Fatalf("flagged %q, holders %v; want the problem to stand and no slot", r.flaggedProblem(id), r.Holders)
			}

			pass(previewRetryFirst)
			expect("first pause over", 2)
			pass(previewRetryFirst)
			expect("within the doubled pause", 2)
			pass(previewRetryFirst)
			expect("doubled pause over", 3)

			noErr(t, r.t.Retry(t.Context(), id, tracker.RoleSteward, r.previewDelays[id].step, "", 0))
			expect("retry", 4)

			key := r.previewDelays[id]
			for range 8 {
				r.delayPreview(id, &key)
			}

			if got := r.previewDelays[id].wait; got != previewRetryMax {
				t.Fatalf("pause %v, want the cap %v", got, previewRetryMax)
			}

			put(t, filepath.Join(r.Worktree(id), "changed.txt"), "x\n")
			r.dropLane(id)
			expect("changed lane", 5)

			p.fixed.Store(true)
			pass(previewRetryMax)
			ticksAway(t, r)

			if !slices.Contains(f.ran, "designer") || len(r.previewDelays) != 0 {
				t.Fatalf("ran %v, delays %v; want the step started and no delay", f.ran, r.previewDelays)
			}
		})
	}
}

func TestDesignStepEndPathsEndPreview(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		end  func(ctx context.Context, r *Runner, i *tracker.Item) error
		want []string
	}{
		{"failed launch", func(ctx context.Context, r *Runner, i *tracker.Item) error {
			return r.start(ctx, i, &flow.Decision{Step: tracker.StepDesign, Role: tracker.RoleDesigner})
		}, []string{"true"}},
		{"failed rerun", func(ctx context.Context, r *Runner, i *tracker.Item) error {
			st, err := r.t.StartStep(ctx, i.ID, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{Model: "m"})
			if err != nil {
				return err
			}

			return r.Rerun(ctx, &st, "after a patrol restart", r.settleHooks())
		}, []string{"false", "true"}},
		{"new attempt", func(ctx context.Context, r *Runner, i *tracker.Item) error {
			st, err := r.t.StartStep(ctx, i.ID, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{Model: "m"})
			if err != nil {
				return err
			}

			st.Attempt = i.Attempt - 1
			if !r.Stale(ctx, &st, r.settleHooks()) {
				return tracker.ErrInvalid
			}

			return errNoAnswer
		}, []string{"true"}},
	} {
		r, f, _ := newRunner(t)
		ctx := t.Context()
		f.detachErr = errNoAnswer

		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a"})
		noErr(t, err)

		for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
			noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}))
		}

		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		var got []string

		stub(r).preview = func(context.Context, string, bool) (string, error) { return "", nil }
		stub(r).endPreview = func(_ context.Context, _ string, last bool) { got = append(got, strconv.FormatBool(last)) }

		if err := tc.end(ctx, r, &i); !errors.Is(err, errNoAnswer) {
			t.Errorf("%s: err %v", tc.name, err)
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: EndPreview last %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestEndPreviewLastOnly(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	steps := make([]tracker.Step, 0, 2)

	for _, title := range []string{"a", "b"} {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
			if err = r.t.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}); err != nil {
				t.Fatal(err)
			}
		}

		st, err := r.t.StartStep(ctx, id, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{Model: "m"})
		if err != nil {
			t.Fatal(err)
		}

		steps = append(steps, st)
	}

	var got []string

	stub(r).endPreview = func(_ context.Context, lane string, last bool) { got = append(got, lane+" "+strconv.FormatBool(last)) }

	for k := range steps {
		_, err := r.t.EndStep(ctx, steps[k].ID, &tracker.End{Result: tracker.ResClean})
		if err != nil {
			t.Fatal(err)
		}

		r.stopPreview(ctx, &steps[k])
	}

	// A build before another issue's design step sweeps main's page, so main's stays up until it ends.
	r.building[99] = &previewRun{step: tracker.StepDesign}
	r.stopPreview(ctx, &steps[1])
	delete(r.building, 99)

	// So do a mockup's build and served pages waiting for their step.
	r.building[99] = &previewRun{step: tracker.StepMockup}
	r.stopPreview(ctx, &steps[1])
	delete(r.building, 99)

	r.served[99] = servedPreview{step: tracker.StepDesign}
	r.stopPreview(ctx, &steps[1])
	delete(r.served, 99)

	kept := Lane(steps[1].Item) + " false"

	want := []string{Lane(steps[0].Item) + " false", Lane(steps[1].Item) + " true", kept, kept, kept}
	if !slices.Equal(got, want) {
		t.Fatalf("EndPreview calls %q, want %q", got, want)
	}
}

func TestStopPreviewRemovesDump(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	for i, tc := range []struct {
		name    string
		step    string
		preview bool
		want    bool
	}{
		{"design", tracker.StepDesign, true, false},
		{"mockup", tracker.StepMockup, true, false},
		{"no callback", tracker.StepDesign, false, false},
		{"code", tracker.StepCode, true, true},
	} {
		st := &tracker.Step{ID: int64(i) + 100, Item: 1, Step: tc.step, Role: tracker.RoleDesigner}

		dir := r.runDir(st)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		dump, shot := filepath.Join(dir, "dump.json"), filepath.Join(dir, "shot.png")
		lane := filepath.Join(r.dumpDir(st.Item), "dump.json")
		noErr(t, os.MkdirAll(filepath.Dir(lane), 0o755))

		for _, f := range []string{dump, shot, lane} {
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		stub(r).endPreview = nil
		if tc.preview {
			stub(r).endPreview = func(context.Context, string, bool) {}
		}

		r.stopPreview(ctx, st)

		if _, err := os.Stat(dump); (err == nil) != tc.want {
			t.Errorf("%s: dump kept %v, want %v", tc.name, err == nil, tc.want)
		}

		if _, err := os.Stat(lane); (err == nil) != tc.want {
			t.Errorf("%s: lane dump kept %v, want %v", tc.name, err == nil, tc.want)
		}

		if _, err := os.Stat(shot); err != nil {
			t.Errorf("%s: shot gone: %v", tc.name, err)
		}
	}
}

// told keeps the texts of the steward notices.
func told(r *Runner) *[]string {
	var got []string

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) { got = append(got, text) }

	return &got
}

func moveMain(t *testing.T, root, file, text string) {
	t.Helper()
	put(t, filepath.Join(root, file), text)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edits "+file)
}

// answeredLand is a runner whose issue, changing a protected file, waits to land after the user answered Land.
func answeredLand(t *testing.T) (r *Runner, root string, id int64, tells *[]string) {
	t.Helper()

	r, f, root := newRunner(t)
	ctx := t.Context()
	tells = told(r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "agent rule"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed(".claude/agents/coder.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the coder its worktree"},
			func() { proposeLane(t, r, id, ".claude/agents/coder.md", "rule\n") }
	}

	ticks(t, r, 8)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 {
		t.Fatalf("asks %v %v", asks, err)
	}

	if _, err = r.t.Answer(ctx, asks[0].ID, "Land", ""); err != nil {
		t.Fatal(err)
	}

	return r, root, id, tells
}

func TestLandOffMainNotifiesOnce(t *testing.T) {
	t.Parallel()

	r, root, id, tells := answeredLand(t)

	git(t, root, "checkout", "-q", "-b", "other")
	ticks(t, r, 5)

	got := append(problems(t, r, id), *tells...)
	if len(got) != 2 || !strings.HasPrefix(got[0], "land: ") || !strings.Contains(got[1], "not on main") {
		t.Fatalf("problems and notices %q", got)
	}
}

// failingLand is an answered land that failed once off main, counting wakes and the board's error lines of the issue from there.
func failingLand(t *testing.T) (r *Runner, root string, id int64, wakes, errLines *int) {
	t.Helper()

	r, root, id, _ = answeredLand(t)
	wakes, errLines = new(int), new(int)
	prefix := fmt.Sprintf("steward #%d:", id)

	stub(r).wakeFn = func() { *wakes++ }
	stub(r).say = func(format string, args ...any) {
		if strings.HasPrefix(fmt.Sprintf(format, args...), prefix) {
			*errLines++
		}
	}

	git(t, root, "checkout", "-q", "-b", "other")

	for range 6 {
		ticks(t, r, 1)

		if *errLines > 0 {
			break
		}
	}

	if *errLines != 1 {
		t.Fatalf("%d error lines after the first attempt", *errLines)
	}

	*wakes, *errLines = 0, 0

	return r, root, id, wakes, errLines
}

// expireLandDelay returns the issue's wait and makes its next land attempt due.
func expireLandDelay(t *testing.T, r *Runner, id int64) time.Duration {
	t.Helper()

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	d, ok := r.land.Seam().Delays[id]
	if !ok {
		t.Fatal("no land delay")
	}

	r.land.Seam().Delays[id] = landDelay{At: time.Now().Add(-time.Second), Wait: d.Wait}

	return d.Wait
}

func TestFailedLandRetriesAfterDelayAndDoubles(t *testing.T) {
	t.Parallel()

	r, _, id, wakes, errLines := failingLand(t)

	ticks(t, r, 5)

	if *wakes != 0 || *errLines != 0 {
		t.Fatalf("within the delay: %d wakes, %d error lines", *wakes, *errLines)
	}

	if !r.land.Delayed(id) {
		t.Fatal("the land is not delayed")
	}

	waits := make([]time.Duration, 0, 6)

	for range 6 {
		waits = append(waits, expireLandDelay(t, r, id))

		ticks(t, r, 1)
	}

	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	if !slices.Equal(waits, want) {
		t.Fatalf("waits %v, want %v", waits, want)
	}

	if *errLines != 6 {
		t.Fatalf("%d attempts, want 6", *errLines)
	}
}

func TestFailedLandLandsOnceCauseIsFixed(t *testing.T) {
	t.Parallel()

	r, root, id, wakes, errLines := failingLand(t)

	git(t, root, "checkout", "-q", "main")
	ticks(t, r, 1)

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State == tracker.StateDone {
		t.Fatalf("the land ran within its delay: %+v %v", i, err)
	}

	expireLandDelay(t, r, id)
	ticks(t, r, 1)

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone {
		t.Fatalf("issue %+v %v", i, err)
	}

	r.toldMu.Lock()
	_, kept := r.land.Seam().Delays[id]
	r.toldMu.Unlock()

	if kept || *errLines != 0 || *wakes == 0 {
		t.Fatalf("delay kept %v, error lines %d, wakes %d", kept, *errLines, *wakes)
	}
}

func TestLandDelayDroppedOnAnotherMove(t *testing.T) {
	t.Parallel()

	r, _, id, wakes, _ := failingLand(t)

	if *wakes != 0 {
		t.Fatalf("%d wakes", *wakes)
	}

	r.keepFailure(t.Context(), id, &flow.Decision{Kind: flow.Land})

	if !r.land.Delayed(id) {
		t.Fatal("a Land decision dropped the delay")
	}

	r.keepFailure(t.Context(), id, &flow.Decision{Kind: flow.Launch, Refresh: true})

	if r.land.Delayed(id) {
		t.Fatal("a launch kept the delay")
	}

	ticks(t, r, 1)
	r.forget(t.Context(), id)

	if r.land.Delayed(id) {
		t.Fatal("forget kept the delay")
	}
}

func TestLandConflictLeavesTheSteward(t *testing.T) {
	t.Parallel()

	r, root, id, tells := answeredLand(t)

	moveMain(t, root, ".claude/agents/coder.md", "other\n")
	ticks(t, r, 1)

	if got := append(problems(t, r, id), *tells...); len(got) != 0 {
		t.Fatalf("a land conflict reached the steward: %q", got)
	}

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateWorking {
		t.Fatalf("issue %+v %v", i, err)
	}
}

func TestRebaseConflictNamesTheFile(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.createWorktree(ctx, &tracker.Item{ID: id}); err != nil {
		t.Fatal(err)
	}

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "docs", "a.md"), "lane\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane")
	moveMain(t, root, "docs/a.md", "main\n")

	err = r.rebase(ctx, id, wt)
	if !errors.Is(err, ErrConflict) || !strings.HasSuffix(err.Error(), ": docs/a.md") {
		t.Fatalf("rebase error %v", err)
	}
}

// localRepo makes root/local a repo of the files and has the runner commit through git, as tasks.CommitLocal does.
func localRepo(t *testing.T, r *Runner, root string, files map[string]string) string {
	t.Helper()

	dir := filepath.Join(root, "local")
	git(t, root, "init", "-q", "-b", "main", "local")

	for rel, text := range files {
		put(t, filepath.Join(dir, rel), text)
	}

	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "seed")

	stub(r).commitLocalFn = func(_ context.Context, rels []string, subject string) error {
		git(t, dir, append([]string{"add", "--"}, rels...)...)
		git(t, dir, append([]string{"commit", "-q", "-m", subject, "--"}, rels...)...)

		return nil
	}

	return dir
}

func store(t *testing.T, r *Runner) *proposal.Store {
	t.Helper()

	s, ok := r.proposals.(*proposal.Store)
	if !ok {
		t.Fatal("no proposal store")
	}

	return s
}

// propose files a waiting proposal of issue id as its coder does, and syncs it as the code step's end does.
func propose(t *testing.T, r *Runner, id int64, target proposal.Target, rel, text string, executable bool) int64 {
	t.Helper()

	root := r.Worktree(id)
	if target == proposal.Local {
		root = r.localDir()
	}

	p, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: id, Author: "item:1:coder:1",
		Target: target, Root: root, Path: rel, Why: "why", Data: []byte(text), Exec: executable})
	noErr(t, err)
	noErr(t, r.syncProposed(t.Context(), id))

	return p.ID
}

func proposeLocal(t *testing.T, r *Runner, id int64, rel, text string) int64 {
	t.Helper()

	return propose(t, r, id, proposal.Local, rel, text, false)
}

func proposeLane(t *testing.T, r *Runner, id int64, rel, text string) {
	t.Helper()

	propose(t, r, id, proposal.Lane, rel, text, false)
}

func noErr(tb testing.TB, err error) {
	tb.Helper()
	flowtest.NoErr(tb, err)
}

// localLane is a runner with a local repo holding claude/a.md, and an issue 7 lane that has read it.
func localLane(t *testing.T) (r *Runner, root, local string) {
	t.Helper()

	r, _, root = newRunner(t)
	local = localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})

	// A land stores its intent on the issue's row.
	for id := int64(0); id < 7; {
		var err error

		id, err = r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "local"})
		noErr(t, err)
	}

	noErr(t, r.createWorktree(t.Context(), &tracker.Item{ID: 7}))
	noErr(t, r.recordLocalBase(t.Context(), 7))

	return r, root, local
}

func mustContain(t *testing.T, what, text string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, text)
		}
	}
}

func TestLocalPatchShowsAgainstHead(t *testing.T) {
	t.Parallel()

	r, _, _ := localLane(t)
	ctx := t.Context()

	proposeLocal(t, r, 7, "claude/a.md", "new\n")
	proposeLocal(t, r, 7, "claude/b.md", "fresh\n")

	patch, err := r.LocalPatch(ctx, 7)
	noErr(t, err)
	mustContain(t, "patch", patch, "diff --git a/local/claude/a.md b/local/claude/a.md", "-old\n", "+new\n", "new file mode",
		"+++ b/local/claude/b.md", "+fresh\n")

	prompt, err := r.localPatchPrompt(ctx, 7)
	noErr(t, err)
	mustContain(t, "review prompt", prompt, "```diff\ndiff --git a/local/claude/a.md")
}

func TestLocalChangeEntersTheState(t *testing.T) {
	t.Parallel()

	r, _, _ := localLane(t)
	ctx := t.Context()

	proposeLocal(t, r, 7, "claude/a.md", "new\n")
	proposeLocal(t, r, 7, "claude/b.md", "fresh\n")

	changed, tree, err := r.state(ctx, 7)
	noErr(t, err)

	if !slices.Equal(changed, []string{"local/claude/a.md", "local/claude/b.md"}) || tree == "empty" {
		t.Fatalf("state %v %q", changed, tree)
	}

	newer := proposeLocal(t, r, 7, "claude/a.md", "newer\n")

	_, again, err := r.state(ctx, 7)
	noErr(t, err)

	if again == tree {
		t.Fatal("the tree hash held when the proposed local file changed")
	}

	_, err = store(t, r).Withdraw(ctx, newer, "issue:7")
	noErr(t, err)
	noErr(t, r.syncProposed(ctx, 7))

	changed, _, err = r.state(ctx, 7)
	noErr(t, err)

	if !slices.Equal(changed, []string{"local/claude/b.md"}) {
		t.Fatalf("a rejected proposal counts as a change: %v", changed)
	}
}

func TestSyncProposedKeepsLocalOutOfTheLane(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	noErr(t, r.createWorktree(t.Context(), &tracker.Item{ID: 7}))

	proposeLane(t, r, 7, ".claude/agents/x.md", "rule\n")
	proposeLocal(t, r, 7, "claude/a.md", "new\n")

	if _, err := os.Stat(filepath.Join(r.Worktree(7), ".claude", "agents", "x.md")); err != nil {
		t.Fatalf(".claude file not copied: %v", err)
	}

	if _, err := os.Stat(filepath.Join(r.Worktree(7), "local")); !os.IsNotExist(err) {
		t.Fatalf("a local/ file entered the lane: %v", err)
	}

	if _, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: 7, Author: "user", Target: proposal.Local,
		Root: r.localDir(), Path: ".git/hooks/pre-commit", Why: "why", Data: []byte("x\n")}); !errors.Is(err, proposal.ErrBadPath) {
		t.Fatalf("a path inside .git passed: %v", err)
	}
}

func TestSyncLaneHoldsASiteName(t *testing.T) {
	t.Parallel()

	for name, site := range map[string][]string{"listed": {".gitlab-ci.yml"}, "unlisted": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			r.protected = site
			ctx := t.Context()

			noErr(t, r.createWorktree(ctx, &tracker.Item{ID: 7}))

			_, err := store(t, r).Add(ctx, &proposal.Draft{Issue: 7, Author: "item:1:coder:1", Target: proposal.Lane,
				Root: r.Worktree(7), Path: ".gitlab-ci.yml", Why: "why", Data: []byte("ci\n")})
			noErr(t, err)

			err = r.syncProposed(ctx, 7)
			if site == nil {
				if !errors.Is(err, tracker.ErrInvalid) {
					t.Fatalf("an unlisted name synced: %v", err)
				}

				return
			}

			noErr(t, err)

			if got, rerr := os.ReadFile(filepath.Join(r.Worktree(7), ".gitlab-ci.yml")); rerr != nil || string(got) != "ci\n" {
				t.Fatalf("the worktree file is %q %v", got, rerr)
			}
		})
	}
}

func TestSyncProposedKeepsTheFileAfterLaneSupersede(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	noErr(t, r.createWorktree(ctx, &tracker.Item{ID: 7}))
	r.flights.Wait()

	proposeLane(t, r, 7, ".claude/agents/x.md", "stale\n")

	file := filepath.Join(r.Worktree(7), ".claude", "agents", "x.md")
	noErr(t, os.WriteFile(file, []byte("mine\n"), 0o600))

	p, err := store(t, r).Add(ctx, &proposal.Draft{Issue: 7, Author: "item:1:coder:2", Target: proposal.Lane,
		Root: r.Worktree(7), Path: ".claude/agents/x.md", Why: "why", Data: []byte("mine\n")})
	noErr(t, err)

	if p.State != proposal.Superseded {
		t.Fatalf("state %s", p.State)
	}

	noErr(t, r.syncProposed(ctx, 7))

	got, err := os.ReadFile(file)
	if err != nil || string(got) != "mine\n" {
		t.Fatalf("the worktree file is %q %v", got, err)
	}
}

// staleLane is an issue whose worktree holds .claude/agents/x.md "old", proposed over as "new" and synced.
func staleLane(t *testing.T) (r *Runner, id int64, file string, pid int64) {
	t.Helper()

	r, _, _ = newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.createWorktree(ctx, &i))
	r.flights.Wait()

	file = filepath.Join(r.Worktree(id), ".claude", "agents", "x.md")
	noErr(t, os.MkdirAll(filepath.Dir(file), 0o755))
	noErr(t, os.WriteFile(file, []byte("old\n"), 0o600))

	pid = propose(t, r, id, proposal.Lane, ".claude/agents/x.md", "new\n", false)

	return r, id, file, pid
}

func assertSuperseded(t *testing.T, r *Runner, id, pid int64, file, want string) {
	t.Helper()

	got, err := os.ReadFile(file)
	if err != nil || string(got) != want {
		t.Fatalf("the worktree file is %q %v", got, err)
	}

	p, err := store(t, r).Get(t.Context(), pid)
	noErr(t, err)

	if p.State != proposal.Superseded {
		t.Fatalf("state %s", p.State)
	}

	next := waitingBytes(t, r, id, ".claude/agents/x.md", want)

	notes := patrolNotes(t, r, id)
	if len(notes) != 1 {
		t.Fatalf("notes %q", notes)
	}

	mustContain(t, "note", notes[0], ".claude/agents/x.md", fmt.Sprintf("#%d", next))
}

// waitingBytes is the id of the issue's one waiting lane proposal, which writes want to rel.
func waitingBytes(t *testing.T, r *Runner, id int64, rel, want string) int64 {
	t.Helper()

	files, err := store(t, r).Files(t.Context(), id, proposal.Lane)
	if err != nil || len(files) != 1 || files[0].Path != rel || string(files[0].Data) != want {
		t.Fatalf("waiting %+v %v, want %s holding %q", files, err, rel, want)
	}

	return files[0].ID
}

func TestSyncLaneWritesFreshProposal(t *testing.T) {
	t.Parallel()

	r, id, file, pid := staleLane(t)
	ctx := t.Context()

	got, err := os.ReadFile(file)
	if err != nil || string(got) != "new\n" {
		t.Fatalf("the proposal was not written: %q %v", got, err)
	}

	noErr(t, r.syncProposed(ctx, id))

	noErr(t, os.WriteFile(file, []byte("old\n"), 0o600))
	noErr(t, r.syncProposed(ctx, id))

	got, err = os.ReadFile(file)
	if err != nil || string(got) != "new\n" {
		t.Fatalf("the proposal was not written over its base: %q %v", got, err)
	}

	p, err := store(t, r).Get(ctx, pid)
	noErr(t, err)

	if p.State != proposal.Waiting || len(patrolNotes(t, r, id)) != 0 {
		t.Fatalf("state %s, notes %q", p.State, patrolNotes(t, r, id))
	}
}

func TestSyncLaneSupersedesChangedFile(t *testing.T) {
	t.Parallel()

	for name, text := range map[string]string{"edited": "mine\n", "rebased": "moved by main\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, id, file, pid := staleLane(t)

			noErr(t, os.WriteFile(file, []byte(text), 0o600))
			noErr(t, r.syncProposed(t.Context(), id))

			assertSuperseded(t, r, id, pid, file, text)
		})
	}
}

const (
	rebasedPath   = ".claude/agents/x.md"
	rebasedEdited = "mine\n\ntwo\n\nthree\n"
)

type rebaseCase struct {
	file, main                     string
	unsynced, conflict, superseded bool
	// outside, when set, gets a hard link to the draft before the rebase.
	outside string
}

func TestRebaseDraftRefreshLeavesHardlinkedFile(t *testing.T) {
	t.Parallel()

	c := rebaseCase{file: rebasedPath, main: "one\n\ntwo\n\nmain\n", outside: filepath.Join(t.TempDir(), "out")}
	r, id, _, draft := rebasedLane(t, &c)

	want, err := os.ReadFile(filepath.Join(r.Worktree(id), rebasedPath))
	noErr(t, err)

	wantBytes(t, c.outside, rebasedEdited)
	wantBytes(t, draft, string(want))
}

func TestSyncLaneLeavesHardlinkedFile(t *testing.T) {
	t.Parallel()

	r, id, file, _ := staleLane(t)
	outside := filepath.Join(t.TempDir(), "out")

	noErr(t, os.WriteFile(file, []byte("old\n"), 0o600))
	noErr(t, os.Link(file, outside))
	noErr(t, r.syncProposed(t.Context(), id))

	wantBytes(t, outside, "old\n")
	wantBytes(t, file, "new\n")
}

func wantBytes(t *testing.T, path, want string) {
	t.Helper()

	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s is %q %v, want %q", path, got, err, want)
	}
}

func TestRebaseSupersedesLaneProposalAndRefreshesDraft(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]rebaseCase{
		"clean":     {file: rebasedPath, main: "one\n\ntwo\n\nmain\n", superseded: true},
		"conflict":  {file: rebasedPath, main: "theirs\n\ntwo\n\nthree\n", conflict: true, superseded: true},
		"untouched": {file: "docs/other.md", main: "main\n"},
		"unsynced":  {file: rebasedPath, main: "one\n\ntwo\n\nmain\n", unsynced: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, id, pid, draft := rebasedLane(t, &c)

			p, err := store(t, r).Get(t.Context(), pid)
			noErr(t, err)

			got, err := os.ReadFile(draft)
			noErr(t, err)

			wt := r.Worktree(id)
			prompt, err := r.codePrompt(t.Context(), &tracker.Step{Item: id, Step: tracker.StepCode}, wt)
			noErr(t, err)

			stands := filepath.Join(wt, rebasedPath) + " now stands"
			notes := strings.Join(commentBodies(t, r, id), "\n")

			if !c.superseded {
				if p.State != proposal.Waiting || string(got) != rebasedEdited || strings.Contains(notes+prompt, stands) {
					t.Fatalf("state %s, draft %q, notes %q", p.State, got, notes)
				}

				return
			}

			want, err := os.ReadFile(filepath.Join(wt, rebasedPath))
			noErr(t, err)

			if p.State != proposal.Superseded || p.Note != noteRebased {
				t.Fatalf("state %s %q", p.State, p.Note)
			}

			if !bytes.Equal(got, want) || string(got) == rebasedEdited {
				t.Fatalf("draft %q, file %q", got, want)
			}

			mustContain(t, "note", notes, stands, draft)

			if c.conflict {
				mustContain(t, "prompt", prompt, stands)

				if files, ferr := store(t, r).Files(t.Context(), id, proposal.Lane); ferr != nil || len(files) != 0 {
					t.Fatalf("a conflicted file was proposed: %+v %v", files, ferr)
				}

				return
			}

			waitingBytes(t, r, id, rebasedPath, string(want))
		})
	}
}

// rebasedLane proposes rebasedEdited in a lane, keeps a draft of it and refreshes the lane after c's edit of main.
func rebasedLane(t *testing.T, c *rebaseCase) (r *Runner, id, pid int64, draft string) {
	t.Helper()

	r, _, root := newRunner(t)
	ctx := t.Context()

	moveMain(t, root, rebasedPath, "one\n\ntwo\n\nthree\n")

	id = takeLane(t, r)
	r.flights.Wait()

	if c.unsynced {
		p, err := store(t, r).Add(ctx, &proposal.Draft{Issue: id, Author: "item:1:coder:1", Target: proposal.Lane,
			Root: r.Worktree(id), Path: rebasedPath, Why: "why", Data: []byte(rebasedEdited)})
		noErr(t, err)

		pid = p.ID
	} else {
		pid = propose(t, r, id, proposal.Lane, rebasedPath, rebasedEdited, false)
	}

	draft = filepath.Join(r.proposedDir(id), "sub", "x.md")
	put(t, draft, rebasedEdited)

	if c.outside != "" {
		noErr(t, os.Link(draft, c.outside))
	}

	moveMain(t, root, c.file, c.main)

	err := r.refresh(ctx, id)
	if _, conflict := errors.AsType[*ConflictError](err); conflict != c.conflict || !conflict && err != nil {
		t.Fatalf("refresh %v", err)
	}

	return r, id, pid, draft
}

func commentBodies(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Body)
	}

	return out
}

func TestSyncProposedCopiesTheWorkerBrief(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.createWorktree(ctx, &i))

	proposeLane(t, r, id, ".claude/worker/brief.md", "brief\n")

	got, err := os.ReadFile(filepath.Join(r.Worktree(id), ".claude", "worker", "brief.md"))
	if err != nil || string(got) != "brief\n" {
		t.Fatalf("brief.md not copied: %q %v", got, err)
	}

	_, err = store(t, r).Add(ctx, &proposal.Draft{Issue: id, Author: "user", Target: proposal.Lane,
		Root: r.Worktree(id), Path: "app/x.go", Why: "why", Data: []byte("package x\n")})
	noErr(t, err)

	if err = r.syncProposed(ctx, id); !errors.Is(err, tracker.ErrInvalid) {
		t.Fatalf("an unprotected path passed: %v", err)
	}

	st := &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder, Round: 1}

	prompt, err := r.prompt(ctx, st, &tracker.Item{ID: st.Item, Kind: tracker.KindIssue}, "")
	noErr(t, err)
	mustContain(t, "code-step prompt", prompt, tracker.WorkerBrief+" is not protected: edit it in the worktree")
}

// localCheckExit runs the local/ check of issue 7 and returns its exit status.
func localCheckExit(t *testing.T, r *Runner) int {
	t.Helper()

	edits, err := r.localEdits(t.Context(), 7)
	noErr(t, err)

	cmds, err := r.localChecks(7, edits)
	if err != nil || len(cmds) != 1 {
		t.Fatalf("checks %v %v", cmds, err)
	}

	err = exec.CommandContext(t.Context(), cmds[0].Argv[0], cmds[0].Argv[1:]...).Run()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode()
	}

	return 0
}

func TestLocalChecksFailOnWhitespace(t *testing.T) {
	t.Parallel()

	r, _, _ := localLane(t)

	proposeLocal(t, r, 7, "claude/a.md", "new\n")

	if got := localCheckExit(t, r); got != 1 {
		t.Fatalf("clean change exits %d", got)
	}

	aID := proposeLocal(t, r, 7, "claude/a.md", "new  \n")

	if got := localCheckExit(t, r); got < 2 {
		t.Fatalf("trailing whitespace exits %d", got)
	}

	_, err := store(t, r).Withdraw(t.Context(), aID, "issue:7")
	noErr(t, err)
	proposeLocal(t, r, 7, "claude/n.md", "fresh  \n")

	if got := localCheckExit(t, r); got < 2 {
		t.Fatalf("a new file with trailing whitespace exits %d", got)
	}
}

func TestLandWritesALocalOnlyChangeIntoTheLocalRepo(t *testing.T) {
	t.Parallel()

	r, root, local := localLane(t)
	ctx := t.Context()

	proposeLocal(t, r, 7, "claude/a.md", "new\n")

	mainBefore := git(t, root, "rev-parse", "main")

	sha, err := r.land.Commit(ctx, 7, "Tell the rule", laneChecks(t, r, 7))
	noErr(t, err)

	if got := git(t, root, "rev-parse", "main"); got != mainBefore {
		t.Fatalf("main moved for a local-only change: %s -> %s", mainBefore, got)
	}

	if got := git(t, local, "log", "-1", "--format=%s"); got != "Tell the rule" || git(t, local, "rev-list", "--count", "HEAD") != "2" {
		t.Fatalf("local head %q", got)
	}

	if got := git(t, local, "show", "HEAD:claude/a.md"); got != "new" || sha != LocalSHAPrefix+git(t, local, "rev-parse", "--short", "HEAD") {
		t.Fatalf("local file %q, land returned %q", got, sha)
	}

	landed, err := r.LandedLocalPatch(ctx, 7)
	noErr(t, err)
	mustContain(t, "landed patch", landed, "+++ b/local/claude/a.md", "+new")
}

func TestLandLeavesARefusedLocalFile(t *testing.T) {
	t.Parallel()

	const old = "gitlab/a/b:\n  checks: ['" + repocfg.CheckNone + "']\n"

	for name, others := range map[string]bool{"beside another file": true, "the only change": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			ctx := t.Context()

			soloLands(r)

			local := localRepo(t, r, root, map[string]string{"claude/a.md": "old\n", repocfg.EntriesFile: old})
			stub(r).checkLocalFn = func(rel string, data []byte) error {
				if rel != repocfg.EntriesFile {
					return nil
				}

				_, err := repocfg.ParseEntries(data)

				return err
			}
			head := git(t, local, "rev-parse", "HEAD")

			id := takeLane(t, r)
			noErr(t, r.recordLocalBase(ctx, id))

			entries := proposeLocal(t, r, id, repocfg.EntriesFile, old+"  no_such_key: true\n")

			var other int64
			if others {
				other = proposeLocal(t, r, id, "claude/a.md", "new\n")
			}

			reviewClean(t, r, id)

			mainHead := git(t, root, "rev-parse", "main")

			faultAt(r, "land-local", 1)
			ticks(t, r, 3)

			asks, err := r.t.Asks(ctx, id)
			if err != nil || len(asks) != 1 {
				t.Fatalf("asks %v %v", asks, err)
			}

			_, err = r.t.Answer(ctx, asks[0].ID, "Land", "")
			noErr(t, err)
			ticks(t, r, 2)
			reloadLand(t, r)
			r.land.ClearDelay(id)
			ticks(t, r, 4)

			_, err = repocfg.LoadEntries(filepath.Join(local, repocfg.EntriesFile))
			noErr(t, err)

			i, err := r.t.Get(ctx, id)
			noErr(t, err)

			p, err := store(t, r).Get(ctx, entries)
			noErr(t, err)

			if i.State != tracker.StateDone || p.State != proposal.Open || p.Note != proposal.AfterReload {
				t.Fatalf("#%d %s, proposal %s %q", id, i.State, p.State, p.Note)
			}

			commits := git(t, local, "rev-list", "--count", head+"..HEAD")
			if !others {
				if commits != "0" || git(t, root, "rev-parse", i.SHA) != mainHead {
					t.Fatalf("%s local commits, recorded as %q", commits, i.SHA)
				}

				return
			}

			applied, err := store(t, r).Get(ctx, other)
			noErr(t, err)

			if commits != "1" || git(t, local, "show", "HEAD:claude/a.md") != "new" || applied.State != proposal.Applied {
				t.Fatalf("%s local commits, the other proposal %s", commits, applied.State)
			}
		})
	}
}

func TestLandRefusesAMovedLocalFile(t *testing.T) {
	t.Parallel()

	r, _, local := localLane(t)
	ctx := t.Context()

	proposeLocal(t, r, 7, "claude/a.md", "new\n")

	refused := func(what, commits string, files func(error) ([]string, bool)) {
		t.Helper()

		_, err := r.land.Commit(ctx, 7, "Tell the rule", laneChecks(t, r, 7))
		if got, ok := files(err); !ok || !slices.Equal(got, []string{"local/claude/a.md"}) {
			t.Fatalf("%s: land returned %v", what, err)
		}

		if got := git(t, local, "rev-list", "--count", "HEAD"); got != commits {
			t.Fatalf("%s: %s commits", what, got)
		}
	}

	put(t, filepath.Join(local, "claude", "a.md"), "edited\n")
	refused("uncommitted edit", "1", func(err error) ([]string, bool) {
		e, ok := errors.AsType[*LocalDirtyError](err)
		if !ok {
			return nil, false
		}

		return e.Files, true
	})

	git(t, local, "add", "-A")
	git(t, local, "commit", "-q", "-m", "someone else")
	refused("new commit", "2", func(err error) ([]string, bool) {
		e, ok := errors.AsType[*LocalMovedError](err)
		if !ok {
			return nil, false
		}

		return e.Files, true
	})

	if got := git(t, local, "show", "HEAD:claude/a.md"); got != "edited" {
		t.Fatalf("the refused land overwrote the live file: %q", got)
	}

	noErr(t, r.recordLocalBase(ctx, 7))

	_, err := r.land.Commit(ctx, 7, "Tell the rule", laneChecks(t, r, 7))
	noErr(t, err)
}

// dirtyLandLane is an issue at its land with a proposed local/ change and a live repo.
func dirtyLandLane(t *testing.T) (r *Runner, f *fakeSessions, local string, in *flow.Input) {
	t.Helper()

	r, f, root := newRunner(t)
	ctx := t.Context()
	local = localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "rule"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RoleLead, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))
	noErr(t, r.recordLocalBase(ctx, id))

	proposeLocal(t, r, id, "claude/a.md", "new\n")

	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Tell the rule"})

	return r, f, local, &flow.Input{Item: i}
}

func TestLandWaitsForADirtyLocalFile(t *testing.T) {
	t.Parallel()

	r, f, local, in := dirtyLandLane(t)
	ctx := t.Context()
	id := in.Item.ID
	file := filepath.Join(local, "claude", "a.md")

	var told []string

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	tick := func(what string, want error) {
		t.Helper()

		kind, err := r.land.Issue(ctx, in, &flow.Decision{Kind: flow.Land})
		if !errors.Is(err, want) || kind != flow.Land || len(f.ran) != 0 {
			t.Fatalf("%s: landIssue %q %v, ran %v", what, kind, err, f.ran)
		}
	}

	notes := func(want int) {
		t.Helper()

		if got := patrolNotes(t, r, id); len(got) != want || !strings.Contains(got[0], "local/claude/a.md") {
			t.Fatalf("want %d notes, got %q", want, got)
		}
	}

	withChecks(t, r, in)
	put(t, file, "edited\n")
	tick("dirty", errLandWaits)
	notes(1)

	tick("still dirty", errLandWaits)
	notes(1)

	_, failed := r.savedFailure(ctx, id)

	if len(told)+len(r.flagged) != 0 || failed {
		t.Fatalf("told %q, flagged %v, failed %t", told, r.flagged, failed)
	}

	git(t, local, "checkout", "--", "claude/a.md")
	tick("reverted", nil)

	requireLanded(t, r, local, id)
}

// ticketOf is the land ticket outcome DecideMove gives a land of in as the runner reads it now.
func ticketOf(ctx context.Context, r *Runner, in *flow.Input) string {
	in.Gates.Land = r.landGate(ctx, in)

	return flow.DecideMove(in, &flow.Decision{Kind: flow.Land}).Effects.Ticket
}

// takeTicketOf is takeTicket of ticketOf.
func takeTicketOf(ctx context.Context, r *Runner, in *flow.Input) bool {
	return r.takeTicket(in.Item.ID, ticketOf(ctx, r, in))
}

// landAwayOf is landAway of the move d with ticketOf's outcome.
func landAwayOf(ctx context.Context, r *Runner, in *flow.Input, d *flow.Decision) string {
	f := flow.Final{Move: *d, Effects: flow.Effects{Ticket: ticketOf(ctx, r, in)}}

	return r.landAway(ctx, in, &f)
}

// landAwayOnce runs one landAway to its end and returns what it answered, counting wakes into wakes.
func landAwayOnce(t *testing.T, r *Runner, in *flow.Input, wakes *int) string {
	t.Helper()

	stub(r).wakeFn = func() { *wakes++ }
	kind := landAwayOf(t.Context(), r, in, &flow.Decision{Kind: flow.Land})

	r.flights.Wait()

	return kind
}

func TestDirtyLandHeldWithinDelay(t *testing.T) {
	t.Parallel()

	r, f, local, in := dirtyLandLane(t)
	id := in.Item.ID

	withChecks(t, r, in)
	put(t, filepath.Join(local, "claude", "a.md"), "edited\n")

	var wakes int

	landAwayOnce(t, r, in, &wakes)

	if wakes != 0 || !r.land.Delayed(id) || len(f.ran) != 0 {
		t.Fatalf("wakes %d, delayed %v, ran %v", wakes, r.land.Delayed(id), f.ran)
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems %q", got)
	}

	if kind := landAwayOnce(t, r, in, &wakes); kind != flow.Hold {
		t.Fatalf("a land within the delay answered %q", kind)
	}

	if wakes != 0 || len(patrolNotes(t, r, id)) != 1 {
		t.Fatalf("wakes %d, notes %q", wakes, patrolNotes(t, r, id))
	}
}

func TestDirtyLandFreesLandTicket(t *testing.T) {
	t.Parallel()

	r, _, local, in := dirtyLandLane(t)
	ctx := t.Context()
	id := in.Item.ID
	second := takeLane(t, r)
	commitLane(t, r, second, "docs/two.md")
	withChecks(t, r, in)

	put(t, filepath.Join(local, "claude", "a.md"), "edited\n")

	r.land.SetClaimLocked(id, nil, false)

	var wakes int

	landAwayOnce(t, r, in, &wakes)

	free := func(when string) {
		t.Helper()

		if r.land.Queued(0) || r.land.ClaimHolder() != 0 {
			t.Fatalf("%s: ticket held %t, claim of #%d; want both free", when, r.land.Queued(0), r.land.ClaimHolder())
		}
	}

	free("after the refused land")

	i, err := r.t.Get(ctx, second)
	noErr(t, err)

	next := withChecks(t, r, &flow.Input{Item: i})
	if kind := landAwayOnce(t, r, next, &wakes); kind != flow.Land || stateOf(t, r, second) != tracker.StateDone {
		t.Fatalf("second land %q, #%d %s; want it landed", kind, second, stateOf(t, r, second))
	}

	expireLandDelay(t, r, id)

	if kind := landAwayOnce(t, r, in, &wakes); kind != flow.Hold {
		t.Fatalf("a land over a dirty file answered %q", kind)
	}

	if takeTicketOf(ctx, r, in) {
		t.Fatal("queued checks took the ticket over a dirty file")
	}

	free("with the file still dirty")
}

func TestDirtyLandLandsAfterRevert(t *testing.T) {
	t.Parallel()

	r, _, local, in := dirtyLandLane(t)
	id := in.Item.ID

	withChecks(t, r, in)
	put(t, filepath.Join(local, "claude", "a.md"), "edited\n")

	var wakes int

	landAwayOnce(t, r, in, &wakes)

	git(t, local, "checkout", "--", "claude/a.md")
	expireLandDelay(t, r, id)
	landAwayOnce(t, r, in, &wakes)

	requireLanded(t, r, local, id)

	r.toldMu.Lock()
	_, kept := r.land.Seam().Delays[id]
	r.toldMu.Unlock()

	if kept || wakes == 0 {
		t.Fatalf("delay kept %v, wakes %d", kept, wakes)
	}
}

func TestStuckLandWaitsWithoutWake(t *testing.T) {
	t.Parallel()

	r, _, _, in := dirtyLandLane(t)
	ctx := t.Context()
	id := in.Item.ID

	fail, err := r.failureOf(ctx, kindLand, in)
	noErr(t, err)

	r.storeFailure(ctx, id, &fail)

	var wakes int

	landAwayOnce(t, r, in, &wakes)

	if wakes != 0 || r.land.Delayed(id) {
		t.Fatalf("wakes %d, delayed %v", wakes, r.land.Delayed(id))
	}

	if got := problems(t, r, id); len(got) != 0 {
		t.Fatalf("problems %q", got)
	}

	if i, err := r.t.Get(ctx, id); err != nil || i.State == tracker.StateDone {
		t.Fatalf("a stuck land ran: %+v %v", i, err)
	}
}

func TestMovedLandStillWakes(t *testing.T) {
	t.Parallel()

	r, _, in, moveMain, _ := rebaseLane(t)

	moveMain("docs/a.md")

	var wakes int

	landAwayOnce(t, r, withChecks(t, r, in), &wakes)

	if wakes == 0 {
		t.Fatal("a land answered ErrMoved did not wake the tick")
	}
}

func requireLanded(t *testing.T, r *Runner, local string, id int64) {
	t.Helper()

	if got := git(t, local, "show", "HEAD:claude/a.md"); got != "new" {
		t.Fatalf("the land did not commit the proposal: %q", got)
	}

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone {
		t.Fatalf("issue %+v, %v", i, err)
	}
}

func TestDirtyLocalNoteRepeatsOnlyForNewFiles(t *testing.T) {
	t.Parallel()

	r, _, _, in := dirtyLandLane(t)
	ctx := t.Context()
	id := in.Item.ID

	r.land.NoteDirty(ctx, id, []string{"local/a.md"})
	r.land.NoteDirty(ctx, id, []string{"local/a.md"})
	r.land.NoteDirty(ctx, id, []string{"local/a.md", "local/b.md"})
	r.land.ClearDirty(ctx, id)
	r.land.NoteDirty(ctx, id, []string{"local/a.md", "local/b.md"})

	if notes := patrolNotes(t, r, id); len(notes) != 3 {
		t.Fatalf("notes %q", notes)
	}
}

func TestLandRefusalLeavesANoteAndRelaunchesTheCoder(t *testing.T) {
	t.Parallel()

	r, f, local, in := dirtyLandLane(t)
	ctx := t.Context()

	put(t, filepath.Join(local, "claude", "a.md"), "edited\n")
	git(t, local, "add", "-A")
	git(t, local, "commit", "-q", "-m", "someone else")

	kind, err := r.land.Issue(ctx, withChecks(t, r, in), &flow.Decision{Kind: flow.Land})
	if err != nil || kind != flow.Launch || len(f.ran) != 0 {
		t.Fatalf("landIssue %q %v, ran %v", kind, err, f.ran)
	}

	if notes := patrolNotes(t, r, in.Item.ID); len(notes) != 1 || !strings.Contains(notes[0], "local/claude/a.md") {
		t.Fatalf("notes %q", notes)
	}

	if step, _, _, rerr := r.t.Retried(ctx, in.Item.ID); rerr != nil || step != tracker.StepCode {
		t.Fatalf("retry %q %v, want the code rerun marked", step, rerr)
	}

	wantCoderOnAdvance(t, r, f, in.Item.ID)
}

// wantCoderOnAdvance says the issue's advance with a free seat launches its coder.
func wantCoderOnAdvance(t *testing.T, r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if kind, aerr := advanceRead(t, r, &i, true); aerr != nil || kind != flow.Launch {
		t.Fatalf("advance with a seat %q %v", kind, aerr)
	}

	r.flights.Wait()

	if !slices.Equal(f.ran, []string{"coder"}) {
		t.Fatalf("ran %v, want the coder from the advance", f.ran)
	}
}

func TestLandConflictCoderWaitsSeat(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	id := conflictLane(t, r, root)
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix docs"})

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.land.Seam().Path[id] = true
	r.land.Hold(id)

	kind, err := r.land.Issue(ctx, withChecks(t, r, &flow.Input{Item: i}), &flow.Decision{Kind: flow.Land})
	if err != nil || kind != flow.Launch || len(f.ran) != 0 {
		t.Fatalf("landIssue %q %v, ran %v; want no coder from the land", kind, err, f.ran)
	}

	wantLandHeld(t, r, id, "after the conflict")

	if kind, err = advanceRead(t, r, &i, false); err != nil || kind != engine.WaitSlot || len(f.ran) != 0 {
		t.Fatalf("advance with no seat %q %v, ran %v; want the coder waiting a slot", kind, err, f.ran)
	}

	wantLandYielded(t, r, id, "while the coder waits")

	if !r.unseated[id] {
		t.Fatalf("unseated %v; want the waiting coder to take its slot from the pool", r.unseated)
	}

	wantCoderOnAdvance(t, r, f, id)
	wantLandYielded(t, r, id, "after the conflict coder started")
}

// wantLandYielded fails unless the issue is on the land path with the land ticket free.
func wantLandYielded(t *testing.T, r *Runner, id int64, when string) {
	t.Helper()

	if !r.land.OnPath(id) || r.land.Queued(0) {
		t.Fatalf("%s: on the land path %t, ticket held %t; want #%d on it and the ticket free", when, r.land.OnPath(id), r.land.Queued(0), id)
	}
}

func TestConflictReleasesLandTicket(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	first := conflictLane(t, r, root)
	second := takeLane(t, r)
	commitLane(t, r, second, "docs/two.md")

	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix docs"})

	in := func(id int64) *flow.Input {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		return &flow.Input{Item: i}
	}

	r.land.Seam().Path[first] = true
	r.land.Hold(first)

	kind, err := r.land.Issue(ctx, withChecks(t, r, in(first)), &flow.Decision{Kind: flow.Land})
	if err != nil || kind != flow.Launch {
		t.Fatalf("first land %q %v, want its conflict coder next", kind, err)
	}

	i := in(first).Item
	if kind, err = advanceRead(t, r, &i, false); err != nil || kind != engine.WaitSlot || len(f.ran) != 0 {
		t.Fatalf("advance with no seat %q %v, ran %v; want the coder waiting a slot", kind, err, f.ran)
	}

	if kind = landAwayOf(ctx, r, withChecks(t, r, in(second)), &flow.Decision{Kind: flow.Land}); kind != flow.Land {
		t.Fatalf("second land %q while #%d resolves its conflict, want it landing", kind, first)
	}

	r.flights.Wait()

	if got := stateOf(t, r, second); got != tracker.StateDone {
		t.Fatalf("#%d %s, want it landed", second, got)
	}

	if got := git(t, root, "show", "main:docs/two.md"); got != "docs/two.md" {
		t.Fatalf("main docs/two.md %q", got)
	}

	running := &flow.Decision{Kind: flow.Hold}
	r.land.Keep(in(first), running)
	r.markLandPath(first, in(first), running)
	wantLandYielded(t, r, first, "while the coder runs")
}

func TestRepeatConflictKeepsLandTicket(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	first, second := takeLane(t, r), takeLane(t, r)
	put(t, filepath.Join(r.Worktree(first), "docs", "a.md"), "lane\n")

	item := func(id int64) tracker.Item {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		return i
	}

	move := func(code int64, conflict bool, d flow.Decision) {
		in := &flow.Input{Item: item(first)}
		if code != 0 {
			in.Steps = []tracker.Step{{ID: code, Step: tracker.StepCode, Result: tracker.ResDone}}
		}

		if conflict {
			in.Conflict = []string{"docs/a.md"}
		}

		r.land.Keep(in, &d)
		r.markLandPath(first, in, &d)
	}

	launch := func(step string) flow.Decision { return flow.Decision{Kind: flow.Launch, Step: step} }

	want := func(claim, ticket int64, when string) {
		t.Helper()
		wantClaim(t, r, claim, ticket, when)
	}

	r.land.Seam().Path[first] = true
	r.land.Hold(first)

	move(1, true, launch(tracker.StepCode))
	want(0, 0, "first conflict")
	move(1, true, launch(tracker.StepCode))
	want(0, 0, "same conflict, next tick")

	r.land.Hold(second)
	move(2, true, launch(tracker.StepCode))
	want(first, second, "repeat conflict, ticket taken")
	r.land.Release(second)
	move(2, true, launch(tracker.StepCode))
	want(first, 0, "repeat conflict, ticket free")

	move(3, false, flow.Decision{Kind: flow.Hold})
	want(first, 0, "hold")

	move(3, false, flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks, Queued: true})
	want(first, 0, "queued checks")

	for _, step := range []string{tracker.StepChecks, tracker.StepReview, tracker.StepDesign} {
		move(3, false, launch(step))
		want(first, 0, step)
	}

	if r.land.OnPath(first) {
		t.Fatal("on the land path after the design launch")
	}

	move(3, true, launch(tracker.StepCode))
	want(first, 0, "conflict off the land path")

	overlap := &flow.Input{Item: item(second), Changed: []string{"docs/a.md"}}
	if kind := landAwayOf(ctx, r, overlap, &flow.Decision{Kind: flow.Land}); kind != flow.Hold {
		t.Fatalf("second land %q, want it held while #%d keeps the claim", kind, first)
	}

	for when, d := range map[string]flow.Decision{
		"code without a conflict": launch(tracker.StepCode),
		"leader move":             {Kind: flow.Leader},
		"user ask":                {Kind: flow.AskUser},
	} {
		r.land.Yield(first, 5)
		want(first, 0, "claim before "+when)
		r.land.Hold(first)
		move(4, false, d)
		want(0, 0, when)
	}

	r.land.Yield(first, 5)
	noErr(t, r.t.SetState(ctx, first, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{}))
	r.pruneMainHeld([]tracker.Item{item(first)})
	want(0, 0, "pruned out of work")

	if _, kept := r.land.Seam().Yield[first]; !kept {
		t.Fatal("pruning dropped the entry of an open issue")
	}

	r.pruneMainHeld(nil)

	if _, kept := r.land.Seam().Yield[first]; kept {
		t.Fatal("pruning kept the entry of a closed issue")
	}
}

func TestRepeatClaimLetsDisjointLand(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	wide := conflictLane(t, r, root)

	if err := r.refresh(ctx, wide); err == nil || len(r.conflicted(ctx, wide)) == 0 {
		t.Fatalf("refresh %v, want a conflict left in the worktree", err)
	}

	r.land.Yield(wide, 1)
	r.land.Yield(wide, 2)

	lane := func(file string) int64 {
		id := takeLane(t, r)
		commitLane(t, r, id, file)

		return id
	}

	tryLand := func(id int64, file, want string) {
		t.Helper()

		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		in := &flow.Input{Item: i, Changed: []string{file}}
		if want == flow.Land {
			withChecks(t, r, in)
		}

		if kind := landAwayOf(ctx, r, in, &flow.Decision{Kind: flow.Land}); kind != want {
			t.Fatalf("land of #%d changing %s %q, want %q", id, file, kind, want)
		}
	}

	claimed := func(want int64) {
		t.Helper()

		if got := r.land.ClaimHolder(); got != want {
			t.Fatalf("claim of #%d, want #%d", got, want)
		}
	}

	tryLand(takeLane(t, r), "app/go.mod", flow.Hold)

	overlap := takeLane(t, r)
	r.land.Hold(overlap)
	tryLand(overlap, "docs/a.md", flow.Hold)

	if r.land.Queued(0) {
		t.Fatalf("#%d kept the ticket it cannot land with", overlap)
	}

	disjoint := lane("docs/two.md")
	tryLand(disjoint, "docs/two.md", flow.Land)
	r.flights.Wait()

	if got := stateOf(t, r, disjoint); got != tracker.StateDone {
		t.Fatalf("#%d %s, want it landed beside the claim", disjoint, got)
	}

	claimed(wide)

	resolveAsBoth(t, r, wide)
	noErr(t, r.refresh(ctx, wide))

	busy, third := takeLane(t, r), lane("docs/three.md")
	r.land.Hold(busy)
	tryLand(wide, "docs/a.md", flow.Hold)
	tryLand(busy, "docs/busy.md", flow.Land)
	r.flights.Wait()

	r.land.Hold(busy)
	tryLand(wide, "docs/a.md", flow.Hold)
	r.land.Release(busy)
	tryLand(third, "docs/three.md", flow.Hold)

	var during bool

	stub(r).landCheck = func(context.Context, int64, string) error {
		during = r.land.Queued(third)

		return nil
	}

	tryLand(wide, "docs/a.md", flow.Land)
	r.flights.Wait()

	if !during || stateOf(t, r, wide) != tracker.StateDone {
		t.Fatalf("ticket held during the land %t, #%d %s; want the claim holder to take it and land", during, wide, stateOf(t, r, wide))
	}

	claimed(0)
}

// resolveAsBoth settles the lane's conflict in docs/a.md.
func resolveAsBoth(t *testing.T, r *Runner, id int64) {
	t.Helper()

	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "both\n")

	if left, err := r.resolveConflict(t.Context(), id); err != nil || len(left) > 0 {
		t.Fatalf("resolve %v %v", left, err)
	}
}

// The moves of a conflict history beside the actor of a code retry.
const (
	cleanCode    = "clean"
	conflictCode = "conflict"
	pendingMove  = "pending"
	askMove      = "ask"
	openCode     = "open code"
)

// doneCode ends a new code step as done, launched on a conflict or not.
func doneCode(t *testing.T, r *Runner, id int64, conflict bool) int64 {
	t.Helper()

	out := tracker.Output{}
	if conflict {
		out.Conflict = []string{"docs/a.md"}
	}

	st := openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)
	_, err := r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResDone, Output: out})
	noErr(t, err)

	return st.ID
}

// replayConflicts makes the moves on a lane main conflicts with; it returns the first clean code step and the newest one.
func replayConflicts(t *testing.T, r *Runner, id int64, moves []string) (first, newest int64) {
	t.Helper()

	ctx := t.Context()

	for _, m := range moves {
		switch m {
		case cleanCode, conflictCode:
			newest = doneCode(t, r, id, m == conflictCode)
			if m == cleanCode && first == 0 {
				first = newest
			}
		case openCode:
			openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)
		case pendingMove:
			if err := r.refresh(ctx, id); err == nil {
				t.Fatal("refresh left no conflict")
			}
		case askMove:
			_, err := r.t.AskUser(ctx, &tracker.Ask{Item: id, Step: newest, Question: "Land?",
				Options: []tracker.Option{{Key: "a", Label: "Land", Action: tracker.ActLand}}})
			noErr(t, err)
		default:
			noErr(t, r.t.MarkRetried(ctx, id, m, tracker.StepCode))
		}
	}

	return first, newest
}

func TestRepeatClaimSurvivesReload(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name   string
		moves  []string
		claims bool
	}{
		{"one conflict", []string{cleanCode, conflictCode}, false},
		{"repeat", []string{cleanCode, conflictCode, conflictCode}, true},
		{"pending repeat", []string{cleanCode, conflictCode, pendingMove}, true},
		{"patrol's own retry", []string{cleanCode, conflictCode, conflictCode, tracker.RolePatrol}, true},
		{"code without a conflict", []string{cleanCode, conflictCode, conflictCode, cleanCode}, false},
		{"open code without a conflict", []string{cleanCode, conflictCode, conflictCode, openCode}, false},
		{"user ask", []string{cleanCode, conflictCode, conflictCode, askMove}, false},
		{"leader retry after the conflict", []string{cleanCode, conflictCode, conflictCode, tracker.RoleSteward}, false},
		{"leader retry that launched it", []string{cleanCode, conflictCode, tracker.RoleSteward, conflictCode}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, f, root := newRunner(t)
			ctx := t.Context()
			id := conflictLane(t, r, root)

			first, newest := replayConflicts(t, r, id, c.moves)

			fresh := reloaded(t, r, f)

			want := int64(0)
			if c.claims {
				want = id
			}

			if got := fresh.land.ClaimHolder(); got != want {
				t.Fatalf("claim of #%d, want #%d", got, want)
			}

			if got, kept := fresh.land.Seam().Yield[id]; !kept || got != first {
				t.Fatalf("first conflict after step %d (kept %t), want %d", got, kept, first)
			}

			if len(c.moves) != 2 {
				return
			}

			i, err := r.t.Get(ctx, id)
			noErr(t, err)

			fresh.land.Seam().Path[id] = true
			fresh.land.Keep(&flow.Input{Item: i, Conflict: []string{"docs/a.md"},
				Steps: []tracker.Step{{ID: newest, Step: tracker.StepCode, Result: tracker.ResDone}}},
				&flow.Decision{Kind: flow.Launch, Step: tracker.StepCode})

			if got := fresh.land.ClaimHolder(); got != id {
				t.Fatalf("next conflict: claim of #%d, want it a repeat of #%d", got, id)
			}
		})
	}

	t.Run("older conflicts of a landed issue", wantClaimOfWorkingIssue)
}

func TestLandTicketSurvivesReload(t *testing.T) {
	t.Parallel()

	t.Run("holder and land path", wantLandMarksReloaded)
	t.Run("holder out of work", wantStaleTicketCleared)
	t.Run("holder with stale checks", wantStaleHolderRechecks)

	for _, c := range []struct {
		name string
		err  error
	}{
		{"landed", nil},
		{"sent back", &NamesError{Lines: "a line"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantReleasedTicketGone(t, c.err)
		})
	}
}

func wantStaleHolderRechecks(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	id := queuedLane(t, r, "docs/one.md")

	ticks(t, r, 1)
	moveMain(t, root, "docs/other.md", "other\n")
	ticks(t, r, 1)
	wantStoredTicket(t, r, id)
	wantChecks(t, r, id, tracker.ResPassed)

	moved := git(t, root, "rev-parse", mainBranch)
	fresh := reloaded(t, r, f)
	fresh.checks.Exec = passMake

	ticks(t, fresh, 1)
	wantChecks(t, fresh, id, tracker.ResPassed, tracker.ResPassed)

	if got := git(t, root, "rev-parse", mainBranch); got != moved {
		t.Fatalf("main moved to %s before the recheck", got)
	}

	ticks(t, fresh, 2)

	if got := stateOf(t, fresh, id); got != tracker.StateDone {
		t.Fatalf("#%d %s, want it landed after the recheck", id, got)
	}
}

// tickStores runs a tick over list, none of it advancing, which stores the land marks.
func tickStores(t *testing.T, r *Runner, list []tracker.Item) {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	for k := range list {
		r.inflight[list[k].ID] = true
	}

	r.AdvanceAll(hostCtx(t, r), list, map[tracker.Kind]int{}, nil)
	clear(r.inflight)
}

func wantLandMarksReloaded(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	id := conflictLane(t, r, root)
	first, _ := replayConflicts(t, r, id, []string{cleanCode, conflictCode})
	other := takeLane(t, r)

	r = reloaded(t, r, f)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.markLandPath(id, &flow.Input{Item: i}, &flow.Decision{Kind: flow.Land})
	r.land.Hold(id)
	tickStores(t, r, []tracker.Item{i})

	fresh := reloaded(t, r, f)

	wantLandHeld(t, fresh, id, "after the reload")

	if want := map[int64]int64{id: first}; !maps.Equal(r.land.Seam().Yield, want) || !maps.Equal(fresh.land.Seam().Yield, want) {
		t.Fatalf("landYield %v before the reload, %v after, want %v", r.land.Seam().Yield, fresh.land.Seam().Yield, want)
	}

	j, err := fresh.t.Get(ctx, other)
	noErr(t, err)

	if kind := landAwayOf(ctx, fresh, &flow.Input{Item: j}, &flow.Decision{Kind: flow.Land}); kind != flow.Hold {
		t.Fatalf("another issue's land %q, want it held", kind)
	}

	i, err = fresh.t.Get(ctx, id)
	noErr(t, err)

	if got := fresh.workingIDs(ctx, []tracker.Item{i, j}); !slices.Equal(got, []int64{other}) {
		t.Fatalf("slot holders %v, want #%d alone", got, other)
	}
}

func wantStaleTicketCleared(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	gone, other := takeLane(t, r), takeLane(t, r)

	r = reloaded(t, r, f)
	r.land.Hold(gone)
	tickStores(t, r, []tracker.Item{{ID: gone, Kind: tracker.KindIssue, State: tracker.StateWorking}})
	wantStoredTicket(t, r, gone)

	noErr(t, r.t.SetState(ctx, gone, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	fresh := reloaded(t, r, f)

	if !fresh.land.Queued(other) {
		t.Fatal("the stored ticket was not restored")
	}

	tickStores(t, fresh, nil)

	m, err := fresh.t.LandMarks(ctx)
	noErr(t, err)

	if m.Ticket != 0 || len(m.Path) != 0 || fresh.land.Queued(other) {
		t.Fatalf("stored %+v, ticket held %t; want no marks", m, fresh.land.Queued(other))
	}
}

// wantReleasedTicketGone lands an issue, its flight ending in landErr, and wants no ticket after a reload with no tick.
func wantReleasedTicketGone(t *testing.T, landErr error) {
	t.Helper()

	r, f, _, in := dirtyLandLane(t)
	ctx := t.Context()
	id := in.Item.ID
	stub(r).landNames = func(context.Context, string, string) error { return landErr }

	commitLane(t, r, id, "docs/one.md")
	withChecks(t, r, in)

	r.mu.Lock()
	r.land.Restore(ctx)
	r.markLandPath(id, in, &flow.Decision{Kind: flow.Land})
	r.land.Hold(id)
	r.mu.Unlock()
	tickStores(t, r, []tracker.Item{{ID: id, Kind: tracker.KindIssue, State: tracker.StateWorking}})
	wantStoredTicket(t, r, id)

	var wakes int

	if kind := landAwayOnce(t, r, in, &wakes); kind != flow.Land || wakes == 0 {
		t.Fatalf("land %q, wakes %d; want a flight that ended", kind, wakes)
	}

	fresh := reloaded(t, r, f)

	// a landed issue stays on the land path until a tick prunes it
	if sentBack := landErr != nil; fresh.land.Queued(0) || sentBack && fresh.land.OnPath(id) {
		t.Fatalf("ticket held %t, on the land path %t after the release", fresh.land.Queued(0), fresh.land.OnPath(id))
	}

	if got := stateOf(t, fresh, id); (got == tracker.StateDone) != (landErr == nil) {
		t.Fatalf("state %s after a land ending in %v", got, landErr)
	}
}

// wantStoredTicket fails unless the stored land ticket is of id.
func wantStoredTicket(t *testing.T, r *Runner, id int64) {
	t.Helper()

	m, err := r.t.LandMarks(t.Context())
	noErr(t, err)

	if m.Ticket != id {
		t.Fatalf("stored ticket of #%d, want #%d", m.Ticket, id)
	}
}

// reloaded is a new runner over r's store after its first tick's start.
func reloaded(t *testing.T, r *Runner, f *fakeSessions) *Runner {
	t.Helper()

	fresh := restub(r, f, &Config{}, nil)

	fresh.mu.Lock()
	defer fresh.mu.Unlock()

	if _, _, _, ok := fresh.StartTick(t.Context()); !ok {
		t.Fatal("the first tick stopped at its start")
	}

	return fresh
}

func wantClaimOfWorkingIssue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	moves := []string{cleanCode, conflictCode, conflictCode}

	landed := takeLane(t, r)
	first, _ := replayConflicts(t, r, landed, moves)
	noErr(t, r.t.SetLanded(t.Context(), landed, "abc1234"))

	working := takeLane(t, r)
	replayConflicts(t, r, working, moves)

	fresh := reloaded(t, r, f)

	if got := fresh.land.ClaimHolder(); got != working {
		t.Fatalf("claim of #%d, want #%d in work, not landed #%d", got, working, landed)
	}

	if got, kept := fresh.land.Seam().Yield[landed]; !kept || got != first {
		t.Fatalf("landed #%d: first conflict after step %d (kept %t), want %d", landed, got, kept, first)
	}
}

func TestRepeatClaimHoldsSharedLocalFile(t *testing.T) {
	t.Parallel()

	r, _, _ := localLane(t)
	ctx := t.Context()

	const holder = 7

	proposeLocal(t, r, holder, "claude/a.md", "new\n")
	r.land.Yield(holder, 1)
	r.land.Yield(holder, 2)

	other := takeLane(t, r)
	i, err := r.t.Get(ctx, other)
	noErr(t, err)

	in := &flow.Input{Item: i, Changed: []string{"local/claude/a.md"}}
	if kind := landAwayOf(ctx, r, in, &flow.Decision{Kind: flow.Land}); kind != flow.Hold {
		t.Fatalf("land with the same local/ file %q, want it held", kind)
	}

	if r.land.ClaimBars(ctx, other, []string{"local/claude/b.md"}) {
		t.Fatal("the claim bars another local/ file")
	}
}

// wantClaim fails unless the claim and the land ticket are of the issues named, 0 for none.
func wantClaim(t *testing.T, r *Runner, claim, ticket int64, when string) {
	t.Helper()

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if holder, _ := r.land.ClaimLocked(); holder != claim || *r.land.Seam().Ticket != ticket {
		t.Fatalf("%s: claim of #%d, ticket of #%d, want #%d and #%d", when, holder, *r.land.Seam().Ticket, claim, ticket)
	}
}

// wantLandHeld fails unless the issue is on the land path holding the land ticket.
func wantLandHeld(t *testing.T, r *Runner, id int64, when string) {
	t.Helper()

	if !r.land.OnPath(id) || r.land.Queued(id) || !r.land.Queued(0) {
		t.Fatalf("%s: on the land path %t, ticket held %t; want #%d on it with the ticket", when, r.land.OnPath(id), r.land.Queued(0), id)
	}
}

// landAskedBesideBusy runs an issue with a protected file to its Land ask, then fills the one issue slot with another
// issue's running coder; it returns the asking issue, the busy one and the ask.
func landAskedBesideBusy(t *testing.T) (r *Runner, root string, id, busy, ask int64) {
	t.Helper()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "agent rule"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed(".claude/agents/coder.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the coder its worktree"},
			func() { proposeLane(t, r, id, ".claude/agents/coder.md", "rule\n") }
	}

	ticks(t, r, 8)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || stateOf(t, r, id) != tracker.StateAsking {
		t.Fatalf("asks %v %v, want the Land ask", asks, err)
	}

	r.Running().Slots[tracker.KindIssue] = 1
	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})

	busy = groomedIssue(t, r)
	b, err := r.t.Get(ctx, busy)
	noErr(t, err)
	noErr(t, r.Take(ctx, &b))
	ticks(t, r, 1)

	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n != 2 {
		t.Fatalf("ran %v, want the busy issue's coder running", f.ran)
	}

	return r, root, id, busy, asks[0].ID
}

func TestLandTakesNoSeat(t *testing.T) {
	t.Parallel()

	r, root, id, busy, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	var seen [][]int64

	stub(r).landCheck = func(cctx context.Context, _ int64, _ string) error {
		list, err := r.t.List(cctx, openItems())
		noErr(t, err)

		seen = append(seen, r.workingIDs(cctx, list))

		return nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)

	if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != tracker.StateWorking || i.Waiting != (tracker.Waiting{}) {
		t.Fatalf("answered #%d: %+v %v, want working at once", id, i, gerr)
	}

	ticks(t, r, 2)

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main %q, #%d %s; want it landed with the slot full", got, id, stateOf(t, r, id))
	}

	if len(seen) == 0 || slices.ContainsFunc(seen, func(ids []int64) bool { return !slices.Equal(ids, []int64{busy}) }) {
		t.Fatalf("issues holding a slot during the land %v, want only #%d", seen, busy)
	}
}

func TestLandStaleChecksWaitsForSeat(t *testing.T) {
	t.Parallel()

	r, _, id, busy, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	var seen [][]int64

	r.checks.Exec = func(cctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		list, err := r.t.List(cctx, openItems())
		noErr(t, err)

		seen = append(seen, r.workingIDs(cctx, list))

		return 0, nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)
	unqueue(t, r, id) // the land path's checks take no slot

	ticks(t, r, 2)

	wantSlotsWithin(t, r)

	if _, _, waiting := r.Slots(tracker.KindIssue); len(seen) != 0 || r.NextSteps()[id] != tracker.StepChecks ||
		!slices.Contains(waiting, id) {
		t.Fatalf("checks ran %v, next %v, waiting %v; want #%d's rerun waiting with no step open", seen, r.NextSteps(), waiting, id)
	}

	queued := groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	ticks(t, r, 1)

	if len(seen) != 1 || !slices.Contains(seen[0], id) || stateOf(t, r, queued) != tracker.StateGroomed {
		t.Fatalf("holders during the checks %v, #%d %s; want #%d's rerun in the freed slot before the pick",
			seen, queued, stateOf(t, r, queued), id)
	}

	ticks(t, r, 1)

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	checks := slices.DeleteFunc(steps, func(s tracker.Step) bool {
		return s.Step != tracker.StepChecks || s.Result != tracker.ResPassed || s.Output.Quick
	})
	if len(checks) != 1 || stateOf(t, r, id) == tracker.StateDone {
		t.Fatalf("passed checks %d, #%d %s; want one full run and the land held for its approval", len(checks), id, stateOf(t, r, id))
	}
}

// landMovedBesideBusy answers Land on an issue beside another issue's running coder in the one slot, after main moved a
// build file, so the land rebases and its checks rerun.
func landMovedBesideBusy(t *testing.T) (r *Runner, root string, id, busy int64, seen *landSeen) {
	t.Helper()

	r, root, id, busy, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	got := &landSeen{}

	r.checks.Exec = func(cctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		list, err := r.t.List(cctx, openItems())
		noErr(t, err)

		got.holders = append(got.holders, r.workingIDs(cctx, list))

		r.mu.Lock()
		got.inWork = append(got.inWork, r.issuesInWork(cctx, list))
		r.mu.Unlock()

		return 0, nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)

	put(t, filepath.Join(root, "Makefile"), "other:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "user commit")

	return r, root, id, busy, got
}

// landSeen is what each check command of a land's rerun saw: the issues holding a slot and the count of issues in work.
type landSeen struct {
	holders [][]int64
	inWork  []int
}

// wantSlotsWithin fails when the issue pool counts more busy slots or holders than its limit.
func wantSlotsWithin(t *testing.T, r *Runner) {
	t.Helper()

	if limit, busy, _ := r.Slots(tracker.KindIssue); busy > limit || len(r.SlotHolders()) > busy {
		t.Fatalf("issue slots %d/%d, holders %v; want busy within the limit", busy, limit, r.SlotHolders())
	}
}

func TestLandRecheckHoldsSlot(t *testing.T) {
	t.Parallel()

	t.Run("in a slot", landRecheckInSlot)
	t.Run("outside the limits", landRecheckOutside)
}

func landRecheckOutside(t *testing.T) {
	t.Parallel()

	r, root, id, busy, seen := landMovedBesideBusy(t)

	for range 3 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)
	}

	if len(seen.holders) == 0 || slices.ContainsFunc(seen.holders, func(ids []int64) bool { return !slices.Equal(ids, []int64{busy}) }) {
		t.Fatalf("issues holding a slot during the rerun %v, want only the busy #%d beside #%d", seen.holders, busy, id)
	}

	if !slices.Equal(slices.Compact(seen.inWork), []int{1}) {
		t.Fatalf("issues in work during the rerun of #%d %v, want the busy #%d alone", id, seen.inWork, busy)
	}

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main %q, #%d %s; want it landed after the rerun", got, id, stateOf(t, r, id))
	}

	if stateOf(t, r, busy) != tracker.StateWorking {
		t.Fatalf("busy #%d %s, want it working through the land", busy, stateOf(t, r, busy))
	}
}

// wantRerunSeen fails unless every check of the rerun saw id holding a slot and counted in work.
func wantRerunSeen(t *testing.T, seen *landSeen, id int64) {
	t.Helper()

	if len(seen.holders) == 0 || slices.ContainsFunc(seen.holders, func(ids []int64) bool { return !slices.Contains(ids, id) }) {
		t.Fatalf("issues holding a slot during the rerun %v, want #%d among them", seen.holders, id)
	}

	if !slices.Equal(slices.Compact(seen.inWork), []int{1}) {
		t.Fatalf("issues in work during the rerun %v, want the rerun counted", seen.inWork)
	}
}

func landRecheckInSlot(t *testing.T) {
	t.Parallel()

	r, root, id, busy, seen := landMovedBesideBusy(t)
	ctx := t.Context()
	r.Levels().Steps[queue.StepLand] = queue.Step{}

	for range 3 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)
	}

	if len(seen.holders) != 0 || r.NextSteps()[id] != tracker.StepChecks || !r.land.OnPath(id) {
		t.Fatalf("checks ran %v, next %v, on the land path %t; want the rerun on the moved main waiting for the busy slot",
			seen.holders, r.NextSteps(), r.land.OnPath(id))
	}

	noErr(t, r.t.SetState(ctx, busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	for range 3 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)
	}

	wantRerunSeen(t, seen, id)

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main %q, #%d %s; want it landed after the rerun", got, id, stateOf(t, r, id))
	}
}

func TestOneLandPathAtATime(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	first, second := takeLane(t, r), takeLane(t, r)
	commitLane(t, r, second, "docs/two.md")

	in := func(id int64) *flow.Input {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		return &flow.Input{Item: i}
	}

	r.land.Hold(first)

	if kind := landAwayOf(ctx, r, in(second), &flow.Decision{Kind: flow.Land}); kind != flow.Hold || r.landing[second] {
		t.Fatalf("second land %q, landing %t; want it held while #%d is on the land path", kind, r.landing[second], first)
	}

	r.land.Keep(in(first), &flow.Decision{Kind: flow.Launch, Step: tracker.StepCode})

	var during bool

	stub(r).landCheck = func(context.Context, int64, string) error {
		during = r.land.Queued(first)

		return nil
	}

	if kind := landAwayOf(ctx, r, withChecks(t, r, in(second)), &flow.Decision{Kind: flow.Land}); kind != flow.Land {
		t.Fatalf("second land %q once #%d left the land path, want it landing", kind, first)
	}

	r.flights.Wait()

	if !during || r.land.Queued(first) || stateOf(t, r, second) != tracker.StateDone {
		t.Fatalf("first held during the land %t, after %t, #%d %s; want the ticket held until #%d landed",
			during, r.land.Queued(first), second, stateOf(t, r, second), second)
	}

	if got := git(t, root, "show", "main:docs/two.md"); got != "docs/two.md" {
		t.Fatalf("main docs/two.md %q", got)
	}
}

// slotOrder is one issue slot held by a running coder and, waiting for it, an issue on the land path, an issue in work
// back from a hold, a new issue, a groomed one and main's warm run.
type slotOrder struct {
	r                               *Runner
	f                               *fakeSessions
	busy, land, back, fresh, queued int64
}

func slotOrderRunner(t *testing.T) *slotOrder {
	t.Helper()

	r, f, ids := liveRunner(t, 1, 1)
	o := &slotOrder{r: r, f: f, busy: ids[0]}
	f.answers[tracker.RoleLead] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	ticks(t, r, 2)

	if got := launchedFor(f, o.busy); !slices.Equal(got, []string{tracker.RoleCoder}) {
		t.Fatalf("busy #%d launched %v, want its coder", o.busy, got)
	}

	o.land, o.back = takeLane(t, r), takeLane(t, r)

	r.toldMu.Lock()
	r.land.Seam().Path[o.land], r.unseated[o.land], r.unseated[o.back] = true, true, true
	r.toldMu.Unlock()

	o.fresh, o.queued = fileIssue(t, r), groomedIssue(t, r)

	put(t, filepath.Join(r.paths.Root, "Makefile"), "check-app:\n")
	r.checks.QueueWarm(false)

	return o
}

func TestFreeSlotOrder(t *testing.T) {
	t.Parallel()

	o := slotOrderRunner(t)
	r, f, busy, lander, back, fresh, queued := o.r, o.f, o.busy, o.land, o.back, o.fresh, o.queued
	ctx := t.Context()

	next := func(closed int64, want string) {
		t.Helper()

		noErr(t, r.t.SetState(ctx, closed, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
		ticks(t, r, 1)
		wantSlotsWithin(t, r)

		got := map[string]bool{"land": len(launchedFor(f, lander)) > 0, "back": len(launchedFor(f, back)) > 0}
		order := []string{"land", "back"}
		at := slices.Index(order, want)

		for k, step := range order {
			if got[step] != (k <= at) {
				t.Fatalf("after #%d freed its slot: %v; want the slot to go to %s", closed, got, want)
			}
		}
	}

	ticks(t, r, 1)

	if len(launchedFor(f, lander)) != 0 || len(launchedFor(f, back)) != 0 {
		t.Fatal("a step that takes a slot started while the one slot was busy")
	}

	if triageOf(t, r, fresh) == "" || r.checks.Due() || stateOf(t, r, queued) != tracker.StateGroomed {
		t.Fatalf("triage %q, warm due %v, #%d %s; want the triage and the warm run outside the slot and no take into the busy one",
			triageOf(t, r, fresh), r.checks.Due(), queued, stateOf(t, r, queued))
	}

	next(busy, "land")
	next(lander, "back")
}

func TestBusyNeverExceedsParallel(t *testing.T) {
	t.Parallel()

	r, f, _ := liveRunner(t, 2, 3)
	ctx := t.Context()
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	for range 2 {
		fileIssue(t, r)
	}

	put(t, filepath.Join(r.paths.Root, "Makefile"), "check-app:\n")
	r.checks.QueueWarm(false)

	for tick := range 10 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)

		open, err := r.t.OpenSteps(ctx)
		noErr(t, err)

		list, err := r.t.List(ctx, openItems())
		noErr(t, err)

		running := 0

		for k := range list {
			if list[k].Kind == tracker.KindIssue && slices.ContainsFunc(open, func(s tracker.Step) bool {
				return s.Item == list[k].ID && r.lvl().TakesSlot(s.Step)
			}) {
				running++
			}
		}

		if running > 2 {
			t.Fatalf("tick %d: %d issues run a step that takes a slot, want at most 2", tick, running)
		}

		if holders := r.SlotHolders(); len(holders) > 0 && tick%2 == 1 {
			noErr(t, r.t.SetState(ctx, holders[0], tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
		}
	}
}

func TestRunsALocalOnlyIssueToTheLocalRepo(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	local := localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "site rule"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("local/claude/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the rule"}, func() { proposeLocal(t, r, id, "claude/a.md", "new\n") }
	}

	var (
		checkedMu sync.Mutex
		checked   []string
	)

	r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		checkedMu.Lock()
		defer checkedMu.Unlock()

		checked = append(checked, strings.Join(argv, " "))

		return 0, nil
	}

	mainBefore := git(t, root, "rev-parse", "main")

	ticks(t, r, 6)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 {
		t.Fatalf("a local change did not ask: %v %v", asks, err)
	}

	mustContain(t, "coder prompt", f.prompts["coder"][0], "the live file ("+local+"/…")

	if len(checked) != 0 {
		t.Fatalf("checks %q before the Land answer", checked)
	}

	_, err = r.t.Answer(ctx, asks[0].ID, "Land", "")
	noErr(t, err)
	ticks(t, r, 4)

	if len(checked) != 1 || !strings.HasPrefix(checked[0], "git diff --no-index --check "+filepath.Join(local, "claude", "a.md")+" ") {
		t.Fatalf("checks %q", checked)
	}

	if got := git(t, local, "log", "-1", "--format=%s"); got != "Tell the rule" {
		t.Fatalf("local head %q", got)
	}

	if got := git(t, root, "rev-parse", "main"); got != mainBefore {
		t.Fatal("a local-only land moved main")
	}

	if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != tracker.StateDone || i.SHA == "" {
		t.Fatalf("issue %+v %v", i, gerr)
	}
}

func TestLandCommitsSeveralLocalFilesAsOneCommit(t *testing.T) {
	t.Parallel()

	r, root, local := localLane(t)
	ctx := t.Context()

	proposeLocal(t, r, 7, "claude/a.md", "new\n")
	proposeLocal(t, r, 7, "claude/b.md", "fresh\n")
	proposeLocal(t, r, 7, "docs/c.md", "third\n")

	mainBefore := git(t, root, "rev-parse", "main")

	sha, err := r.land.Commit(ctx, 7, "Tell the rules", laneChecks(t, r, 7))
	noErr(t, err)

	if sha != LocalSHAPrefix+git(t, local, "rev-parse", "--short", "HEAD") || git(t, root, "rev-parse", "main") != mainBefore {
		t.Fatalf("land returned %q", sha)
	}

	if got := git(t, local, "rev-list", "--count", "HEAD"); got != "2" {
		t.Fatalf("%s commits for one land", got)
	}

	if got := git(t, local, "show", "--name-only", "--format=%s", "HEAD"); got != "Tell the rules\n\nclaude/a.md\nclaude/b.md\ndocs/c.md" {
		t.Fatalf("commit %q", got)
	}
}

func TestLandRefusesAProposedGitPathAndWritesNothing(t *testing.T) {
	t.Parallel()

	r, _, local := localLane(t)

	_, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: 7, Author: "user", Target: proposal.Local,
		Root: local, Path: ".git/hooks/pre-commit", Why: "why", Data: []byte("#!/bin/sh\ntouch pwned\n")})
	if !errors.Is(err, proposal.ErrBadPath) {
		t.Fatalf("propose returned %v", err)
	}

	if _, serr := os.Stat(filepath.Join(local, ".git", "hooks", "pre-commit")); serr == nil {
		t.Fatal("a hook was written")
	}

	if got := git(t, local, "show", "HEAD:claude/a.md"); got != "old" {
		t.Fatalf("live file %q", got)
	}
}

func TestLandKeepsTheExecutableBitOfANewFile(t *testing.T) {
	t.Parallel()

	r, _, local := localLane(t)

	propose(t, r, 7, proposal.Local, "bin/tool", "#!/bin/sh\n", true)

	patch, err := r.LocalPatch(t.Context(), 7)
	noErr(t, err)
	mustContain(t, "patch", patch, "new file mode 100755")

	_, err = r.land.Commit(t.Context(), 7, "Add a tool", laneChecks(t, r, 7))
	noErr(t, err)

	if got := git(t, local, "ls-tree", "HEAD", "bin/tool"); !strings.HasPrefix(got, "100755 ") {
		t.Fatalf("committed as %q", got)
	}
}

func TestLandDoesNotMakeDirsThroughALinkOutsideLocal(t *testing.T) {
	t.Parallel()

	r, _, local := localLane(t)
	outside := t.TempDir()

	noErr(t, os.Symlink(outside, filepath.Join(local, "out")))
	git(t, local, "add", "-A")
	git(t, local, "commit", "-q", "-m", "link")
	noErr(t, r.recordLocalBase(t.Context(), 7))

	if _, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: 7, Author: "user", Target: proposal.Local,
		Root: local, Path: "out/deep/er/x.md", Why: "why", Data: []byte("x\n")}); err == nil {
		t.Fatal("proposed through a link out of local/")
	}

	if _, err := os.Stat(filepath.Join(outside, "deep")); err == nil {
		t.Fatal("a directory was made outside local/")
	}
}

func TestLocalChecksQuoteTheFileNames(t *testing.T) {
	t.Parallel()

	r, _, _ := localLane(t)

	proposeLocal(t, r, 7, "claude/a b;touch pwned.md", "new  \n")

	edits, err := r.localEdits(t.Context(), 7)
	noErr(t, err)

	cmds, err := r.localChecks(7, edits)
	noErr(t, err)
	mustContain(t, "command", cmds[0].String(), "a b;touch pwned.md'")

	if got := localCheckExit(t, r); got < 2 {
		t.Fatalf("trailing whitespace exits %d", got)
	}
}

var errHook = errors.New("hook failed")

func TestLandKeepsTheMainCommitWhenTheLocalStepFails(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	local := localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "both"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RoleLead, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))
	noErr(t, r.recordLocalBase(ctx, id))

	put(t, filepath.Join(r.Worktree(id), "docs", "n.md"), "n\n")
	proposeLocal(t, r, id, "claude/a.md", "new\n")

	commit := stub(r).commitLocalFn
	stub(r).commitLocalFn = func(context.Context, []string, string) error { return errHook }

	if _, lerr := r.land.Commit(ctx, id, "Both", laneChecks(t, r, id)); !errors.Is(lerr, errHook) {
		t.Fatalf("land returned %v", lerr)
	}

	if got := git(t, local, "status", "--porcelain"); got != "" {
		t.Fatalf("live local/ left dirty:\n%s", got)
	}

	stub(r).commitLocalFn = commit

	sha, err := r.land.Commit(ctx, id, "Both", laneChecks(t, r, id))
	noErr(t, err)

	if want := git(t, root, "rev-parse", "--short", "main"); sha != want {
		t.Fatalf("land returned %q, main is %q", sha, want)
	}

	if got := git(t, local, "log", "-1", "--format=%s"); got != "Both" {
		t.Fatalf("local head %q", got)
	}
}

func TestRegroomRewritesTheCard(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "which file?"})

	ticks(t, r, 6)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md", "docs/b.md"))

	if err = r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepGroom); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 2)

	d, err := r.t.LatestDoc(ctx, id, tracker.DocGroom)
	if err != nil || d.Version != 2 {
		t.Fatalf("groom %+v %v, want version 2", d, err)
	}

	if leads := f.prompts["lead"]; len(leads) != 2 || !strings.Contains(leads[1], "Amend: ") {
		t.Fatalf("lead prompts %q", leads)
	}

	if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != tracker.StateWorking {
		t.Fatalf("issue %+v %v", i, gerr)
	}
}

func TestStewardRegroomRerunsCodeOnStaleUnmet(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	tells := told(r)
	step := steppedClock(r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	coder := func(body string, unmet ...string) func(string) (answer, func()) {
		return func(string) (answer, func()) {
			a := answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}, Unmet: unmet}

			return a, func() { put(t, filepath.Join(r.Worktree(id), "app", "a.go"), body) }
		}
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("app/a.go"))
	clean := cleanReview(contract.ModeIssue)
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &clean)
	f.answers["coder"] = coder("package a\n", "old line")

	step()
	ticks(t, r, 8)

	const told1 = "code left done-when lines unmet: old line"
	if toldCount(tells, told1) != 1 {
		t.Fatalf("held %v, told %q: want the unmet line handed over once", r.Held(), *tells)
	}

	next := groomed("app/a.go")
	next.Groom.DoneWhen = []string{"works anew"}
	f.answers["lead"] = ans(tracker.ResGroomed, next)
	f.answers["coder"] = coder("package a // c\n")

	step()
	noErr(t, r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepGroom))

	ran := len(f.ran)

	ticks(t, r, 8)

	if got := f.ran[ran:]; !slices.Contains(got, "coder") || toldCount(tells, told1) != 1 {
		t.Fatalf("ran %v, told %q: want the coder again and no second unmet message", got, *tells)
	}

	if got := git(t, root, "show", "main:app/a.go"); got != "package a // c" || !slices.Contains(f.ran[ran:], "reviewer") {
		logSteps(t, r, id)
		t.Fatalf("main holds %q, ran %v: want the rerun reviewed and landed", got, f.ran[ran:])
	}
}

func TestStewardRegroomRerunsBlockedCode(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	step := steppedClock(r)
	id, tells := blockedIssue(t, r, f)

	next := groomed("docs/a.md")
	next.Groom.DoneWhen = []string{"works anew"}
	f.answers["lead"] = ans(tracker.ResGroomed, next)
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs", Lines: []string{"docs read right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	step()
	noErr(t, r.t.MarkRetried(t.Context(), id, tracker.RoleSteward, tracker.StepGroom))

	ran := len(f.ran)

	ticks(t, r, 3)

	if got := f.ran[ran:]; !slices.Contains(got, "coder") || toldCount(tells, "needs you: coder blocked") != 1 {
		t.Fatalf("ran %v, told %q: want the coder again and no second blocked message", got, *tells)
	}
}

// A user comment posted while the first groom runs is read by a second groom, once the groom ended in an earlier attempt.
func TestCommentDuringGroomAmendsTheCard(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	var cid int64

	step := steppedClock(r)

	f.answers["lead"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}, func() {
			step()

			cid = comment(t, r, id, tracker.AuthorUser, "also docs/b.md", 0)
		}
	}
	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "which file?"})

	ticks(t, r, 3)

	if leads := f.prompts["lead"]; len(leads) != 1 || stateOf(t, r, id) != tracker.StateWorking {
		t.Fatalf("lead prompts %q, state %v: want one groom and the issue taken", leads, stateOf(t, r, id))
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md", "docs/b.md"))

	comment(t, r, id, tracker.RoleSteward, "noted", cid)
	ticks(t, r, 6)

	leads := f.prompts["lead"]
	if len(leads) != 2 || !strings.Contains(leads[1], "Amend: ") {
		t.Fatalf("lead prompts %q: want the comment read by a second groom", leads)
	}

	if want := fmt.Sprintf("- comment %d by user: also docs/b.md\n", cid); !strings.Contains(leads[1], want) {
		t.Fatalf("amend prompt %q lacks %q", leads[1], want)
	}

	if len(f.ran) < 4 || !slices.Equal(f.ran[:3], []string{"steward", "lead", "lead"}) || f.ran[3] != "coder" {
		t.Fatalf("ran %q: want the second groom before any plan or code", f.ran)
	}

	groomLoadedAfterWork(t, r, id)
}

func groomLoadedAfterWork(t *testing.T, r *Runner, id int64) {
	t.Helper()

	d, err := r.t.LatestDoc(t.Context(), id, tracker.DocGroom)
	if err != nil || d.Version != 2 {
		t.Fatalf("groom %+v %v, want version 2", d, err)
	}

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in, err := r.Input(hostCtx(t, r), &i)
	noErr(t, err)

	if in.Groom == nil || !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode }) {
		t.Fatalf("groom %+v, steps %+v: want the groom loaded after a work step", in.Groom, in.Steps)
	}
}

var errUnknownKey = errors.New("unknown key app.x")

func TestRefusedConfigSendsTheLandBack(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs"}, func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	refuse := true

	var landed []int64

	stub(r).landCheck = func(context.Context, int64, string) error {
		if refuse {
			return errUnknownKey
		}

		return nil
	}
	stub(r).landed = func(_ context.Context, issue int64) { landed = append(landed, issue) }

	ticks(t, r, 7)

	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n < 2 || len(landed) != 0 {
		t.Fatalf("coders %d, landed %v: want the refused land back at the coder", n, landed)
	}

	if notes := patrolNotes(t, r, id); !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "unknown key app.x") }) {
		t.Fatalf("notes %q", notes)
	}

	refuse = false

	ticks(t, r, 6)

	if len(landed) != 1 || landed[0] != id || git(t, root, "show", "main:docs/a.md") != "b" {
		t.Fatalf("landed %v", landed)
	}
}

func TestTickClearsAwaitsBuild(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		path   string
		awaits bool
	}{
		{"app/a.md", true},
		{"docs/a.md", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			ctx := t.Context()
			built := false
			stub(r).builtFn = func(context.Context, *tracker.Item) bool { return built }

			id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "dep"})
			noErr(t, err)

			f.answers["lead"] = ans(tracker.ResGroomed, groomed(tc.path))
			f.answers["coder"] = func(string) (answer, func()) {
				return answer{Result: tracker.ResDone, Subject: "Change a file"},
					func() { put(t, filepath.Join(r.Worktree(id), tc.path), "b\n") }
			}

			ticks(t, r, 12)

			if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != tracker.StateDone {
				t.Fatalf("%+v %v, ran %v, want done", i, gerr, f.ran)
			}

			waiter, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "waiter"})
			noErr(t, err)
			noErr(t, r.t.MarkVerified(ctx, waiter, []int64{id}))
			_, err = r.t.WaitBack(ctx, waiter, tracker.RoleLead, []int64{id})
			noErr(t, err)

			want := 0
			if tc.awaits {
				want = 1
			}

			requireUnbuilt := func(n int) {
				t.Helper()

				items, lerr := r.t.AwaitingBuild(ctx)
				noErr(t, lerr)

				if len(items) != n {
					t.Fatalf("%d items await a build, want %d", len(items), n)
				}
			}

			requireUnbuilt(want)
			r.clearBuilt(ctx)
			r.ReleaseDeps(ctx)
			requireUnbuilt(want)

			i, err := r.t.Get(ctx, waiter)
			noErr(t, err)

			if (i.State == tracker.StateWaiting) != tc.awaits {
				t.Fatalf("waiter is %s with the build missing", i.State)
			}

			built = true

			r.clearBuilt(ctx)
			r.ReleaseDeps(ctx)
			requireUnbuilt(0)

			if i, err = r.t.Get(ctx, waiter); err != nil || i.State == tracker.StateWaiting {
				t.Fatalf("waiter %+v %v, want released", i, err)
			}
		})
	}
}

func TestLandCallsMainChangedAfterClose(t *testing.T) {
	t.Parallel()

	t.Run("an auto land passes no reload", autoLandCallsMainChanged)
	t.Run("a Land answer with the reload toggle on passes reload", landAndReloadCallsMainChanged)
	t.Run("a failed lane cleanup still tells", failedCloseCallsMainChanged)
}

func failedCloseCallsMainChanged(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	failed := errors.New("preview stays")
	calls := 0
	// No tick takes the queued run.
	stub(r).reloadPending = func() bool { return true }
	stub(r).dropLane = func(context.Context, string) error { return failed }
	stub(r).mainChanged = func(context.Context, int64, []string, bool) { calls++ }

	err = r.land.CloseLanded(ctx, &flow.Input{Item: i, Changed: []string{"docs/a.md"}}, &flow.Decision{})
	if !errors.Is(err, failed) || calls != 1 {
		t.Fatalf("close returned %v with %d MainChanged calls, want the cleanup error and one call", err, calls)
	}

	if !r.checks.Due() {
		t.Error("no warm run due after a land whose cleanup failed")
	}
}

func autoLandCallsMainChanged(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs"}, func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	refuse := true

	var (
		calls [][]string
		state []tracker.State
	)

	// No tick takes the queued run.
	stub(r).reloadPending = func() bool { return true }

	stub(r).landCheck = func(context.Context, int64, string) error {
		if refuse {
			return errUnknownKey
		}

		return nil
	}
	stub(r).mainChanged = func(ctx context.Context, issue int64, changed []string, reload bool) {
		i, gerr := r.t.Get(ctx, id)
		noErr(t, gerr)

		if issue != id || reload {
			t.Errorf("MainChanged for #%d, reload %v; want #%d and an auto land without reload", issue, reload, id)
		}

		if r.checks.Due() {
			t.Error("the warm run is due before MainChanged marked the reload")
		}

		calls = append(calls, changed)
		state = append(state, i.State)
	}

	ticks(t, r, 6)

	if len(calls) != 0 {
		t.Fatalf("MainChanged ran for a refused land: %v", calls)
	}

	refuse = false

	ticks(t, r, 6)

	if len(calls) != 1 || !slices.Equal(calls[0], []string{"docs/a.md"}) || state[0] != tracker.StateDone {
		t.Fatalf("MainChanged calls %v in states %v, want one with docs/a.md after done", calls, state)
	}

	if !r.checks.Due() {
		t.Fatal("no warm run due after the land")
	}
}

func landAndReloadCallsMainChanged(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	noErr(t, err)

	lead := groomed("docs/a.md")
	lead.Groom.Staffing = &tracker.Staffing{Reload: true}

	f.answers["lead"] = ans(tracker.ResGroomed, lead)
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs"}, func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	var reloads []bool

	stub(r).mainChanged = func(_ context.Context, issue int64, _ []string, reload bool) {
		if issue != id {
			t.Errorf("MainChanged for #%d, want #%d", issue, id)
		}

		reloads = append(reloads, reload)
	}

	ticks(t, r, 6)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || !slices.ContainsFunc(asks[0].Options, func(o tracker.Option) bool { return o.Key == flow.KeyLandReload && o.Switch && o.On }) {
		t.Fatalf("a reload issue asks without the reload toggle on: %+v %v", asks, err)
	}

	if len(reloads) != 0 {
		t.Fatalf("MainChanged ran before the answer: %v", reloads)
	}

	_, err = r.t.Answer(ctx, asks[0].ID, flow.KeyLandReload, "")
	noErr(t, err)

	ticks(t, r, 6)

	if !slices.Equal(reloads, []bool{true}) {
		t.Fatalf("MainChanged reload flags %v, want one true", reloads)
	}
}

func TestTriageSettlesWhatItDoesNotTake(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	file := func(title string) int64 {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	keep, dup, drop := file("keep"), file("dup"), file("drop")

	byIssue := map[string]func(string) (answer, func()){
		fmt.Sprintf("item:%d:", dup):  ans(tracker.ResMerge, &tracker.Output{Report: "same cause", Into: keep}),
		fmt.Sprintf("item:%d:", drop): ans(tracker.ResWontfix, &tracker.Output{Report: "one-off"}),
	}
	f.answers[tracker.RoleSteward] = func(name string) (answer, func()) {
		for prefix, a := range byIssue {
			if strings.HasPrefix(name, prefix) {
				return a(name)
			}
		}

		return ans(tracker.ResAccept, &tracker.Output{Report: "take it"})(name)
	}
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }

	ticks(t, r, 12)

	for id, want := range map[int64]tracker.State{dup: tracker.StateMerged, drop: tracker.StateWontfix, keep: tracker.StateGroomed} {
		if i, err := r.t.Get(ctx, id); err != nil || i.State != want {
			t.Errorf("#%d %s, want %s (%v)", id, i.State, want, err)
		}
	}

	checkMergedNote(t, r, keep, dup)

	if got := stepSeq(t, r, keep); got != "triage:accept groom:groomed" {
		t.Errorf("keep ran %q, want one triage and one groom", got)
	}

	if !slices.ContainsFunc(f.prompts["lead"], func(p string) bool { return strings.Contains(p, "triage accept: take it") }) {
		t.Error("the lead's brief lacks the steward's triage")
	}
}

// checkMergedNote: the kept issue has one merged comment naming the duplicate, with the bare report.
func checkMergedNote(t *testing.T, r *Runner, keep, dup int64) {
	t.Helper()

	merged := commentsOfKind(t, r, keep, tracker.CmtMerged)
	if len(merged) != 1 || !slices.Equal(merged[0].Refs, []int64{dup}) || merged[0].Body != "same cause" {
		t.Errorf("merged comments %+v, want one naming #%d with the bare report", merged, dup)
	}
}

func TestTriageMergeIntoCodedIssueAccepts(t *testing.T) {
	t.Parallel()

	r, _, dup := adoptedSketch(t)
	ctx := t.Context()

	into := fileBug(t, r, "coded")

	for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		noErr(t, r.t.SetState(ctx, into, tracker.RolePatrol, state, tracker.Waiting{}))
	}

	st, err := r.t.StartStep(ctx, into, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, into, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{}))

	end := tracker.End{Result: tracker.ResMerge, Output: tracker.Output{Report: "same cause", Into: into}}
	noErr(t, r.applyTriage(ctx, &tracker.Step{Item: dup}, &end))

	if end.Result != tracker.ResAccept || end.Output.Into != 0 || !strings.Contains(end.Output.Report, fmt.Sprintf("merge into #%d refused", into)) {
		t.Errorf("end %+v, want an accept naming the refusal", end)
	}

	if i, gerr := r.t.Get(ctx, dup); gerr != nil || !i.Open() {
		t.Errorf("duplicate %+v (%v), want open", i, gerr)
	}

	if merged := commentsOfKind(t, r, into, tracker.CmtMerged); len(merged) != 0 {
		t.Errorf("target got merged comments %+v", merged)
	}

	if _, err = os.Stat(r.Worktree(dup)); err != nil {
		t.Errorf("the duplicate's worktree is gone: %v", err)
	}
}

func TestTriageMergeKeepsWhatTheSourceCarries(t *testing.T) {
	t.Parallel()

	t.Run("a higher level refuses", func(t *testing.T) {
		t.Parallel()

		r, _, dup := adoptedSketch(t)
		ctx := t.Context()
		into := fileBug(t, r, "keep")

		noErr(t, r.t.SetLevel(ctx, dup, tracker.AuthorUser, "high", "urgent"))

		end := tracker.End{Result: tracker.ResMerge, Output: tracker.Output{Report: "same cause", Into: into}}
		noErr(t, r.applyTriage(ctx, &tracker.Step{Item: dup}, &end))

		if end.Result != tracker.ResAccept || !strings.Contains(end.Output.Report, "merge into") {
			t.Errorf("end %+v, want an accept naming the refusal", end)
		}

		if i, err := r.t.Get(ctx, dup); err != nil || !i.Open() {
			t.Errorf("source %+v (%v), want open", i, err)
		}
	})

	t.Run("approvals move", func(t *testing.T) {
		t.Parallel()

		r, _, dup := adoptedSketch(t)
		ctx := t.Context()
		into := fileBug(t, r, "keep")
		approval := tracker.Approval{Bind: tracker.BindAfterGroom, By: tracker.ApproveUser}

		noErr(t, r.t.AddApprovals(ctx, dup, []tracker.Approval{approval}))

		end := tracker.End{Result: tracker.ResMerge, Output: tracker.Output{Report: "same cause", Into: into}}
		noErr(t, r.applyTriage(ctx, &tracker.Step{Item: dup}, &end))

		got, err := r.t.Get(ctx, into)
		noErr(t, err)

		if len(got.Approvals) != 1 || got.Approvals[0].Bind != approval.Bind {
			t.Errorf("approvals %+v, want %+v", got.Approvals, approval)
		}

		merged := commentsOfKind(t, r, into, tracker.CmtMerged)
		if len(merged) != 1 || !strings.Contains(merged[0].Body, "approvals:\n- after:groom:user") {
			t.Errorf("merged comments %+v, want the approval named", merged)
		}
	})
}

func TestTellNamesItemAndTask(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var got []bus.Topic

	stub(r).tell = func(_ context.Context, _, _ string, about bus.Topic) { got = append(got, about) }

	ctx := t.Context()
	r.Tell(ctx, &tracker.Item{ID: 4, Kind: tracker.KindIssue, Task: "K-1"}, "#4 needs you: coder blocked")
	r.Tell(ctx, &tracker.Item{ID: 5, Kind: tracker.KindReview}, "#5 needs you: review blocked")
	r.Tell(ctx, &tracker.Item{ID: 6, Kind: tracker.KindPart, Task: "K-2"}, "#6 needs you: checks failed")
	r.part.DevkubeTrouble(ctx, &devkube.Lease{Task: "K-3", Part: 7}, errBoom)

	want := []bus.Topic{{Item: 4}, {Item: 5}, {Item: 6, Task: "K-2"}, {Item: 7, Task: "K-3"}}
	if !slices.Equal(got, want) {
		t.Errorf("topics %+v, want %+v", got, want)
	}
}

func stepSeq(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}

	seq := make([]string, 0, len(steps))
	for k := range steps {
		seq = append(seq, steps[k].Step+":"+steps[k].Result)
	}

	return strings.Join(seq, " ")
}

func TestLeadBackWithDepsWaitsAndReturnsToGroom(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	dep, gone, big, late := fileBug(t, r, "dep"), fileBug(t, r, "gone"), fileBug(t, r, "big"), fileBug(t, r, "late")

	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	settleIssue(t, r, gone)

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept, &tracker.Output{Report: "take it"})
	f.answers["lead"] = func(name string) (answer, func()) {
		switch {
		case strings.HasPrefix(name, fmt.Sprintf("item:%d:", late)):
			return ans(tracker.ResBack, &tracker.Output{Report: "wait", Deps: []int64{gone}})(name)
		case strings.HasPrefix(name, fmt.Sprintf("item:%d:", big)):
			if i, err := r.t.Get(ctx, dep); err == nil && i.State != tracker.StateDone {
				return ans(tracker.ResBack, &tracker.Output{Report: "wait", Deps: []int64{dep}})(name)
			}
		}

		return ans(tracker.ResGroomed, groomed("docs/a.md"))(name)
	}

	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }

	ticks(t, r, 12)

	wantIssue(t, r, big, tracker.StateWaiting, "triage:accept groom:back")

	if i, err := r.t.Get(ctx, big); err != nil || i.Waiting != (tracker.Waiting{Reason: tracker.WaitDep, Ref: fmt.Sprintf("#%d", dep)}) {
		t.Errorf("big %+v (%v), want waiting on #%d", i, err, dep)
	}

	if held := r.Held()[big]; held != "" {
		t.Errorf("big held %q", held)
	}

	wantIssue(t, r, late, tracker.StateNew, "triage:accept groom:back triage:accept groom:back")

	if held := r.Held()[late]; !strings.Contains(held, "sent it back 2 times") {
		t.Errorf("late held %q", held)
	}

	steps, err := r.t.Steps(ctx, late, 0)
	noErr(t, err)

	if len(steps[1].Output.Deps) != 0 {
		t.Errorf("a back naming a done issue kept deps %v", steps[1].Output.Deps)
	}

	settleIssue(t, r, dep)
	ticks(t, r, 8)

	wantIssue(t, r, big, tracker.StateGroomed, "triage:accept groom:back groom:groomed")
}

func fileBug(t *testing.T, r *Runner, title string) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
	noErr(t, err)

	return id
}

// codeStep takes a new issue to working with an open code step.
func codeStep(t *testing.T, r *Runner, id int64) tracker.Step {
	t.Helper()

	for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, state, tracker.Waiting{}))
	}

	st, err := r.t.StartStep(t.Context(), id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	return st
}

func TestManualMerge(t *testing.T) {
	t.Parallel()

	r, root, id := adoptedSketch(t)
	ctx := t.Context()
	into := fileBug(t, r, "keep")
	st := codeStep(t, r, id)

	for _, c := range []struct{ author, body string }{
		{tracker.AuthorUser, "also this"}, {tracker.RoleSteward, "agent note"}, {tracker.AuthorUser, "and that"},
	} {
		_, err := r.t.AddComment(ctx, id, c.author, c.body, 0)
		noErr(t, err)
	}

	_, err := r.t.AddCommentKind(ctx, id, tracker.RolePatrol, tracker.CmtMerged, []int64{into}, "merged earlier")
	noErr(t, err)

	src, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Merge(ctx, id, into, tracker.AuthorUser))
	checkManualMergeNote(t, r, into, &src)

	if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != tracker.StateMerged || i.MergedInto != into {
		t.Errorf("source %+v (%v), want merged into #%d", i, gerr, into)
	}

	if f, ok := r.sessions.(*fakeSessions); !ok || !slices.Contains(f.stops, SessionName(&st)) {
		t.Errorf("sessions %+v did not stop %s", r.sessions, SessionName(&st))
	}

	if open, oerr := r.t.OpenSteps(ctx); oerr != nil || len(open) != 0 {
		t.Errorf("open steps %+v (%v)", open, oerr)
	}

	checkLaneGone(t, r, root, id)
}

func groupBug(t *testing.T, r *Runner, file string) int64 {
	t.Helper()

	id := fileBug(t, r, "small")
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, &tracker.Groom{
		Cause: "c", Size: tracker.SizeS, DoneWhen: []string{"first works", "second works"},
		Fix: []tracker.Fix{{Path: file, Change: "edit it"}}, NotDoing: []string{"extras"},
		Tests: []contract.Test{{Name: "TestIt", Covers: "the case"}},
	}))

	return id
}

func TestManualMergeCard(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	into, source := fileBug(t, r, "keep"), fileBug(t, r, "small")
	noErr(t, r.t.PutGroom(ctx, source, tracker.RoleLead, &tracker.Groom{
		Cause: "c", Size: tracker.SizeS, DoneWhen: []string{"it works"},
		Fix: []tracker.Fix{{Path: "a.go", Change: "edit it"}}, NotDoing: []string{"extras"},
		Tests: []contract.Test{{Name: "TestIt", Covers: "the case"}}, Asks: []string{"which name?"},
		StepAsks: []tracker.StepAsk{{Text: "settled check", Bind: tracker.BindAfterLand}},
	}))
	noErr(t, r.t.SetState(ctx, source, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	ask := func(question string) int64 {
		t.Helper()

		id, err := r.t.AskUser(ctx, &tracker.Ask{Item: source, Question: question,
			Options: []tracker.Option{{Key: "A", Label: "Answer", Action: tracker.ActReply}}})
		noErr(t, err)

		return id
	}
	working := func() {
		t.Helper()
		noErr(t, r.t.SetState(ctx, source, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	working()
	ask("closed question")
	noErr(t, r.t.CloseAsks(ctx, source))
	working()

	_, err := r.t.Answer(ctx, ask("which name?"), "A", "call it merge")
	noErr(t, err)

	noErr(t, r.t.AddApprovals(ctx, source, []tracker.Approval{{Bind: "before:code", By: "keeper"}}))
	noErr(t, r.t.OpenApproval(ctx, source, "before:code", 1, tracker.StepPlan, 77, ""))

	stub(r).stepAsks = func(_ context.Context, id int64) ([]tracker.StepAsk, error) {
		if id != source {
			return nil, nil
		}

		return []tracker.StepAsk{
			{ID: 5, Text: "from the groom", Bind: tracker.BindAfterLand, Command: "make it", Dir: "/d", Delay: "24h"},
			{ID: 6, Text: "from the plan", Bind: "before:code"},
			{ID: 77, Text: "approve it", Bind: "before:code"},
		}, nil
	}

	noErr(t, r.Merge(ctx, source, into, tracker.AuthorUser))

	merged := commentsOfKind(t, r, into, tracker.CmtMerged)
	if len(merged) != 1 {
		t.Fatalf("merged comments %+v", merged)
	}

	body := merged[0].Body

	for _, want := range []string{
		"done_when:\n- it works", "fix:\n- a.go: edit it", "tests:\n- TestIt: the case", "not_doing:\n- extras",
		"asks:\n- which name?",
		"step_asks:\n- after:land: from the groom\n  command: make it\n  dir: /d\n  delay: 24h\n- before:code: from the plan\n",
		"answers:\n- which name?\n  answer: call it merge", "approvals:\n- before:code:keeper",
	} {
		if n := strings.Count(body, want); n != 1 {
			t.Errorf("the comment has %q %d times: %s", want, n, body)
		}
	}

	for _, not := range []string{"settled check", "approve it", "closed question"} {
		if strings.Contains(body, not) {
			t.Errorf("the comment has %q: %s", not, body)
		}
	}
}

func TestManualMergeApprovals(t *testing.T) {
	t.Parallel()

	t.Run("moved", func(t *testing.T) {
		t.Parallel()
		checkApprovalsMoved(t)
	})

	t.Run("before:land past the checks", func(t *testing.T) {
		t.Parallel()

		r, _, _ := newRunner(t)
		ctx := t.Context()
		into, source := fileBug(t, r, "keep"), fileBug(t, r, "small")
		guards := []tracker.Approval{{Bind: tracker.BindBeforeLand, By: "guard"}}

		codeStep(t, r, source)
		noErr(t, r.t.AddApprovals(ctx, source, guards))
		noErr(t, r.t.OpenApproval(ctx, source, tracker.BindBeforeLand, 1, tracker.StepCode, 77, "t1"))

		code := codeStep(t, r, into)
		_, err := r.t.EndStep(ctx, code.ID, &tracker.End{Result: tracker.ResQuestion})
		noErr(t, err)
		checks, err := r.t.StartStep(ctx, into, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
		noErr(t, err)
		_, err = r.t.EndStep(ctx, checks.ID, &tracker.End{Result: tracker.ResFailed})
		noErr(t, err)
		_, err = r.t.StartStep(ctx, into, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
		noErr(t, err)

		noErr(t, r.Merge(ctx, source, into, tracker.AuthorUser))

		got, err := r.t.Get(ctx, into)
		noErr(t, err)

		if !slices.Equal(got.Approvals, guards) {
			t.Errorf("approvals %+v, want guard's unasked before the land", got.Approvals)
		}
	})

	for name, c := range map[string]refusedApproval{
		"another approver":   {bind: "before:code", by: "keeper", targetBy: tracker.ApproveUser},
		"passed before:plan": {bind: "before:plan", by: "keeper", step: tracker.StepPlan},
		"passed after:groom": {bind: tracker.BindAfterGroom, by: "keeper", step: tracker.StepPlan},
		"answered groom ask": {bind: tracker.BindAfterGroom, by: tracker.ApproveUser, answered: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.check(t)
		})
	}
}

func checkApprovalsMoved(t *testing.T) {
	t.Helper()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	into, source := fileBug(t, r, "keep"), fileBug(t, r, "small")
	both := []tracker.Approval{{Bind: tracker.BindAfterGroom, By: tracker.ApproveUser}, {Bind: "before:code", By: "keeper"}}
	noErr(t, r.t.AddApprovals(ctx, source, both))
	noErr(t, r.t.OpenApproval(ctx, source, "before:code", 1, tracker.StepPlan, 77, ""))
	noErr(t, r.t.AddApprovals(ctx, into, both[1:]))

	for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		noErr(t, r.t.SetState(ctx, source, tracker.RolePatrol, state, tracker.Waiting{}))
	}

	noErr(t, r.t.SetState(ctx, source, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitSlot}))
	noErr(t, r.Merge(ctx, source, into, tracker.AuthorUser))

	got, err := r.t.Get(ctx, into)
	noErr(t, err)

	if want := []tracker.Approval{both[1], both[0]}; !slices.Equal(got.Approvals, want) {
		t.Errorf("approvals %+v, want %+v", got.Approvals, want)
	}

	merged := commentsOfKind(t, r, into, tracker.CmtMerged)
	if len(merged) != 1 || !strings.Contains(merged[0].Body, "approvals:\n- after:groom:user\n- before:code:keeper") {
		t.Errorf("merged comments %+v", merged)
	}
}

// refusedApproval is a source approval the target cannot take: it has targetBy there, ran step or answered its groom ask.
type refusedApproval struct {
	bind, by, targetBy, step string
	answered                 bool
}

// answerGroomAsk leaves id waiting after the user answered the ask on its groomed groom step.
func answerGroomAsk(t *testing.T, r *Runner, id int64) {
	t.Helper()

	ctx := t.Context()
	st, err := r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)
	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResGroomed})
	noErr(t, err)

	for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}))
	}

	ask, err := r.t.AskUser(ctx, &tracker.Ask{Item: id, Step: st.ID, Question: "go?",
		Options: []tracker.Option{{Key: "A", Label: "Answer", Action: tracker.ActReply}}})
	noErr(t, err)
	_, err = r.t.Answer(ctx, ask, "A", "go")
	noErr(t, err)
}

func (c refusedApproval) check(t *testing.T) {
	t.Helper()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	into, source := fileBug(t, r, "keep"), fileBug(t, r, "small")
	codeStep(t, r, source)
	noErr(t, r.t.AddApprovals(ctx, source, []tracker.Approval{{Bind: c.bind, By: c.by}}))

	if c.answered {
		answerGroomAsk(t, r, into)
	}

	if c.targetBy != "" {
		noErr(t, r.t.AddApprovals(ctx, into, []tracker.Approval{{Bind: c.bind, By: c.targetBy}}))
	}

	if c.step != "" {
		noErr(t, r.t.SetState(ctx, into, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
		noErr(t, r.t.SetState(ctx, into, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
		_, err := r.t.StartStep(ctx, into, c.step, tracker.RoleArchitect, tracker.Tier{})
		noErr(t, err)
	}

	before := itemsDump(t, r, source, into)

	err := r.Merge(ctx, source, into, tracker.AuthorUser)
	if !errors.Is(err, tracker.ErrState) || !strings.Contains(err.Error(), c.bind+":"+c.by) {
		t.Errorf("merge: %v", err)
	}

	if now := itemsDump(t, r, source, into); now != before {
		t.Errorf("changed:\n%s\nwas:\n%s", now, before)
	}
}

// itemsDump is each item with its steps, asks and comments.
func itemsDump(t *testing.T, r *Runner, ids ...int64) string {
	t.Helper()

	var b strings.Builder

	for _, id := range ids {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)
		steps, err := r.t.AllSteps(t.Context(), id)
		noErr(t, err)
		asks, err := r.t.Asks(t.Context(), id)
		noErr(t, err)
		comments, err := r.t.Comments(t.Context(), id)
		noErr(t, err)
		fmt.Fprintf(&b, "%+v\n%+v\n%+v\n%+v\n", i, steps, asks, comments)
	}

	return b.String()
}

func TestMergeGrouped(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	into, source := groupBug(t, r, "pkg/a.go"), groupBug(t, r, "pkg/a.go")

	noErr(t, r.MergeGrouped(ctx, source, into, tracker.RoleSteward, "one theme"))

	merged := commentsOfKind(t, r, into, tracker.CmtMerged)
	if len(merged) != 1 || !strings.HasPrefix(merged[0].Body, "one theme\n\n") {
		t.Fatalf("merged comments %+v", merged)
	}

	for _, want := range []string{
		fmt.Sprintf("#%d small", source), "done_when:\n- first works\n- second works", "fix:\n- pkg/a.go: edit it",
		"tests:\n- TestIt: the case", "not_doing:\n- extras",
	} {
		if n := strings.Count(merged[0].Body, want); n != 1 {
			t.Errorf("the comment has %q %d times: %s", want, n, merged[0].Body)
		}
	}

	// The target holds four: itself, source, and one with another merged into it.
	held, nested := groupBug(t, r, "pkg/a.go"), groupBug(t, r, "z.go")
	noErr(t, r.t.Merge(ctx, nested, held, tracker.RolePatrol))
	noErr(t, r.MergeGrouped(ctx, held, into, tracker.RoleSteward, "one theme"))

	refused := func(name string, id, target int64) {
		t.Helper()

		before := len(commentsOfKind(t, r, target, tracker.CmtMerged))

		was, err := r.t.Get(ctx, id)
		noErr(t, err)

		if merr := r.MergeGrouped(ctx, id, target, tracker.RoleSteward, "no"); !errors.Is(merr, tracker.ErrState) {
			t.Errorf("%s: %v", name, merr)
		}

		now, err := r.t.Get(ctx, id)
		noErr(t, err)

		if now.State != was.State || now.MergedInto != 0 || len(commentsOfKind(t, r, target, tracker.CmtMerged)) != before {
			t.Errorf("%s changed: %+v", name, now)
		}
	}

	refused("a fifth", groupBug(t, r, "pkg/a.go"), into)

	other := groupBug(t, r, "lib/b.go")
	refused("unlinked", groupBug(t, r, "web/c.go"), other)

	coded := groupBug(t, r, "lib/b.go")
	codeStep := func(id int64) {
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
		_, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
		noErr(t, err)
	}
	codeStep(coded)
	refused("in code", coded, other)

	asked := groupBug(t, r, "lib/b.go")
	stub(r).stepAsks = func(_ context.Context, id int64) ([]tracker.StepAsk, error) {
		if id == asked {
			return []tracker.StepAsk{{Text: "look", Bind: tracker.BindAfterLand}}, nil
		}

		return nil, nil
	}

	refused("an open step ask", asked, other)

	target := groupBug(t, r, "api/a.go")

	higher := groupBug(t, r, "api/a.go")
	noErr(t, r.t.SetLevel(ctx, higher, tracker.RoleSteward, "next", ""))
	refused("a higher level", higher, target)

	leveled := groupBug(t, r, "api/a.go")
	noErr(t, r.t.SetLevel(ctx, leveled, tracker.AuthorUser, "", ""))
	refused("the user's level", leveled, target)

	started := groupBug(t, r, "api/a.go")
	noErr(t, r.t.SetRun(ctx, started, tracker.AuthorUser, tracker.RunStart))
	refused("the user's Start", started, target)
}

func checkLaneGone(t *testing.T, r *Runner, root string, id int64) {
	t.Helper()

	if _, err := os.Stat(r.Worktree(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the worktree stays: %v", err)
	}

	if got := git(t, root, "branch", "--list", Branch(id)); got != "" {
		t.Errorf("the branch stays: %q", got)
	}
}

// checkManualMergeNote: the target has one merged comment with the source's title, body, user and merged comments,
// and it waits for no reply.
func checkManualMergeNote(t *testing.T, r *Runner, into int64, src *tracker.Item) {
	t.Helper()

	all, err := r.t.Comments(t.Context(), into)
	noErr(t, err)

	if open := tracker.Unanswered(all); len(open) != 0 {
		t.Errorf("target has unanswered comments %+v", open)
	}

	want := []string{fmt.Sprintf("#%d %s", src.ID, src.Title), src.Body, "also this", "and that", "merged earlier"}
	want = slices.DeleteFunc(want, func(p string) bool { return p == "" })

	merged := commentsOfKind(t, r, into, tracker.CmtMerged)
	if len(merged) != 1 || !slices.Equal(merged[0].Refs, []int64{src.ID}) || merged[0].Body != strings.Join(want, "\n\n") {
		t.Errorf("merged comments %+v, want one naming #%d with %q", merged, src.ID, want)
	}
}

func TestManualMergeRefused(t *testing.T) {
	t.Parallel()

	cases := map[string]refusedMerge{
		"landed target":  {target: []tracker.State{tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded}, state: true},
		"coded target":   {coded: true, state: true},
		"settled target": {target: []tracker.State{tracker.StateWontfix}, state: true},
		"settled source": {source: []tracker.State{tracker.StateWontfix}, state: true},
		"asking source":  {source: []tracker.State{tracker.StateAsking}, state: true},
		"landed source":  {source: []tracker.State{tracker.StateLanded}, state: true},
		"itself":         {self: true},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.check(t)
		})
	}
}

// refusedMerge is a pair a manual merge refuses; state says the refusal is ErrState.
type refusedMerge struct {
	source, target     []tracker.State
	coded, self, state bool
}

// pair readies a working source with an open code step and returns it with its target.
func (c refusedMerge) pair(t *testing.T) (r *Runner, id, into int64) {
	t.Helper()

	r, _, id = adoptedSketch(t)
	codeStep(t, r, id)

	into = fileBug(t, r, "keep")
	if c.coded {
		st := codeStep(t, r, into)
		_, err := r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResDone})
		noErr(t, err)
	}

	for item, states := range map[int64][]tracker.State{id: c.source, into: c.target} {
		for _, state := range states {
			noErr(t, r.t.SetState(t.Context(), item, tracker.RolePatrol, state, tracker.Waiting{}))
		}
	}

	if c.self {
		into = id
	}

	return r, id, into
}

func (c refusedMerge) check(t *testing.T) {
	t.Helper()

	r, id, into := c.pair(t)
	ctx := t.Context()

	before, err := r.t.Get(ctx, id)
	noErr(t, err)

	steps, err := r.t.OpenSteps(ctx)
	noErr(t, err)

	err = r.Merge(ctx, id, into, tracker.AuthorUser)
	if err == nil || c.state && !errors.Is(err, tracker.ErrState) {
		t.Errorf("merge: %v", err)
	}

	if merged := commentsOfKind(t, r, into, tracker.CmtMerged); len(merged) != 0 {
		t.Errorf("target got merged comments %+v", merged)
	}

	if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != before.State {
		t.Errorf("source %s (%v), want %s", i.State, gerr, before.State)
	}

	if open, oerr := r.t.OpenSteps(ctx); oerr != nil || len(open) != len(steps) {
		t.Errorf("open steps %+v (%v), want %+v", open, oerr, steps)
	}

	if _, serr := os.Stat(r.Worktree(id)); serr != nil {
		t.Errorf("the worktree is gone: %v", serr)
	}
}

// settleIssue takes an issue from where it is to done.
func settleIssue(t *testing.T, r *Runner, id int64) {
	t.Helper()

	for _, to := range []tracker.State{tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		if i, err := r.t.Get(t.Context(), id); err == nil && i.State == to {
			continue
		}

		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, to, tracker.Waiting{}))
	}
}

func wantIssue(t *testing.T, r *Runner, id int64, state tracker.State, steps string) {
	t.Helper()

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != state {
		t.Errorf("#%d %s (%v), want %s", id, i.State, err, state)
	}

	if got := stepSeq(t, r, id); got != steps {
		t.Errorf("#%d ran %q, want %q", id, got, steps)
	}
}

func TestLeadSplitsAndTriageLinks(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	dep, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "first"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	big, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "two things"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept, &tracker.Output{Report: "take it", Deps: []int64{dep}})
	f.answers["lead"] = func(name string) (answer, func()) {
		if strings.HasPrefix(name, fmt.Sprintf("item:%d:", big)) {
			return ans(tracker.ResSplit, &tracker.Output{Report: "two changes",
				Parts: []tracker.Split{{Title: "part a", Body: "a"}, {Title: "part b", Body: "b"}}})(name)
		}

		return ans(tracker.ResGroomed, groomed("docs/a.md"))(name)
	}

	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }

	ticks(t, r, 8)

	if i, gerr := r.t.Get(ctx, big); gerr != nil || i.State != tracker.StateMerged {
		t.Fatalf("split issue %s (%v), want merged into its first part", i.State, gerr)
	}

	checkParts(t, r, big, dep)

	split := commentsOfKind(t, r, big, tracker.CmtSplit)
	if len(split) != 1 || len(split[0].Refs) != 2 || split[0].Body != "two changes" {
		t.Errorf("split comments %+v, want one naming both parts with the bare report", split)
	}
}

func TestSplitPassesNamedDeps(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	file := func(title string, after ...string) int64 {
		ids, err := r.t.FileChain(ctx, []tracker.ChainItem{{Category: tracker.CategoryBug,
			Origin: tracker.OriginRenovator, Title: title, PlanRef: title, After: after}})
		noErr(t, err)

		return ids[0]
	}

	d1, d2 := file("d1"), file("d2")
	stranger := groomedIssue(t, r)
	parent := file("parent", "d1", "d2")

	out := &tracker.Output{Report: "two changes", Parts: []tracker.Split{
		{Title: "part a", Body: "a", Deps: []int64{d1, stranger}, Groom: groomed("docs/a.md").Groom},
		{Title: "part b", Body: "b", Groom: groomed("docs/b.md").Groom}}}
	noErr(t, r.split(ctx, &tracker.Step{Item: parent, Step: tracker.StepGroom}, out))

	open, err := r.t.List(ctx, openItems())
	noErr(t, err)

	filed := map[string][]int64{}
	waits := map[string]tracker.State{}

	for k := range open {
		p := &open[k]
		if p.Parent != parent {
			continue
		}

		f, ferr := r.t.Filed(ctx, p.ID)
		noErr(t, ferr)

		filed[p.Title], waits[p.Title] = f.Deps, p.State
	}

	if !slices.Equal(filed["part a"], []int64{d1}) || len(filed["part b"]) != 0 {
		t.Fatalf("filed deps %v, want part a on %d (not the stranger %d, not %d) and part b on none", filed, d1, stranger, d2)
	}

	if waits["part a"] != tracker.StateWaiting || waits["part b"] != tracker.StateGroomed {
		t.Fatalf("states after groom %v, want part a waiting and part b groomed", waits)
	}
}

func TestSplitWorkingIssueMergesIntoFirstHalf(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	parent := groomedIssue(t, r)
	noErr(t, r.t.SetState(ctx, parent, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	ids, err := r.t.FileChain(ctx, []tracker.ChainItem{{Category: tracker.CategoryBug,
		Origin: tracker.OriginRenovator, Title: "waiter", PlanRef: "waiter", After: []string{fmt.Sprintf("#%d", parent)}}})
	noErr(t, err)

	waiter := ids[0]

	out := &tracker.Output{Report: "two changes", Parts: []tracker.Split{{Title: "part a", Body: "a"}, {Title: "part b", Body: "b"}}}
	noErr(t, r.split(ctx, &tracker.Step{Item: parent, Step: tracker.StepGroom}, out))

	got, err := r.t.Get(ctx, parent)
	noErr(t, err)

	var halves []int64

	open, err := r.t.List(ctx, openItems())
	noErr(t, err)

	for k := range open {
		if open[k].Parent == parent {
			halves = append(halves, open[k].ID)
		}
	}

	slices.Sort(halves)

	if len(halves) != minSplitParts || got.State != tracker.StateMerged || got.MergedInto != halves[0] {
		t.Fatalf("issue %s into %d, open halves %v, want merged into the first of two", got.State, got.MergedInto, halves)
	}

	cs, err := r.t.Comments(ctx, parent)
	noErr(t, err)

	cs = slices.DeleteFunc(cs, func(c tracker.Comment) bool { return c.Kind != tracker.CmtSplit })

	if len(cs) != 1 || !slices.Equal(cs[0].Refs, halves) {
		t.Errorf("split comments %+v, want one naming %v", cs, halves)
	}

	f, err := r.t.Filed(ctx, waiter)
	noErr(t, err)

	live, err := r.t.KeptDeps(ctx, waiter, f.Deps, []int64{waiter})
	noErr(t, err)

	if !slices.Equal(live, halves) {
		t.Errorf("waiter's live deps %v, want the halves %v", live, halves)
	}
}

func TestTriageLinksUnion(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	file := func(title string, after ...string) int64 {
		ids, err := r.t.FileChain(ctx, []tracker.ChainItem{{Category: tracker.CategoryBug,
			Origin: tracker.OriginRenovator, Title: title, PlanRef: title, After: after}})
		if err != nil {
			t.Fatal(err)
		}

		return ids[0]
	}

	a, b := file("a"), file("b")
	c := file("c", "a")

	g := &tracker.Groom{}
	if err := r.triageLinks(ctx, c, g); err != nil || !slices.Equal(g.Deps, []int64{a}) {
		t.Fatalf("without a triage deps %v, %v, want the filed %d", g.Deps, err, a)
	}

	st, err := r.t.StartStep(ctx, c, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	end := tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "ok", Deps: []int64{b, a}}}
	if _, err = r.t.EndStep(ctx, st.ID, &end); err != nil {
		t.Fatal(err)
	}

	g = &tracker.Groom{}
	if err = r.triageLinks(ctx, c, g); err != nil || !slices.Equal(g.Deps, []int64{a, b}) {
		t.Fatalf("with a triage deps %v, %v, want %d and %d", g.Deps, err, a, b)
	}
}

// checkParts wants two open parts of issue parent, each groomed with the triage's dep.
func checkParts(t *testing.T, r *Runner, parent, dep int64) {
	t.Helper()

	ctx := t.Context()

	parts, err := r.t.List(ctx, openItems())
	if err != nil {
		t.Fatal(err)
	}

	found := 0

	for k := range parts {
		p := &parts[k]
		if p.Parent != parent {
			continue
		}

		found++

		var g tracker.Groom
		if derr := r.t.LatestInto(ctx, p.ID, tracker.DocGroom, &g); derr != nil || !slices.Equal(g.Deps, []int64{dep}) {
			t.Errorf("part #%d %s deps %v (%v), want the triage's", p.ID, p.State, g.Deps, derr)
		}
	}

	if found != 2 {
		t.Errorf("%d parts filed, want 2", found)
	}
}

// commentsOfKind are the item's comments of one kind.
func commentsOfKind(t *testing.T, r *Runner, id int64, kind tracker.CommentKind) []tracker.Comment {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	var out []tracker.Comment

	for _, c := range cs {
		if c.Kind == kind {
			out = append(out, c)
		}
	}

	return out
}

// unstuckNotes are the bodies of the item's unstuck comments.
func unstuckNotes(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	notes := commentsOfKind(t, r, id, tracker.CmtUnstuck)
	out := make([]string, 0, len(notes))

	for _, c := range notes {
		out = append(out, c.Body)
	}

	return out
}

// checkUnstuck: the item is no longer held and its feed names the old reason once.
func checkUnstuck(t *testing.T, r *Runner, id int64, reason string) {
	t.Helper()

	if _, held := r.Held()[id]; held {
		t.Fatalf("the item stays held: %v", r.Held())
	}

	if want := []string{reason}; !slices.Equal(unstuckNotes(t, r, id), want) {
		t.Fatalf("notes %q, want %q", unstuckNotes(t, r, id), want)
	}
}

func TestReplyClearsTheHoldOfAnOpenAsk(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	tells := told(r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	g := groomed("docs/a.md")
	g.Groom.Asks = []string{"fix b.md too?"}
	f.answers["lead"] = ans(tracker.ResGroomed, g)

	ticks(t, r, 4)

	if asks, aerr := r.t.Asks(ctx, id); aerr != nil || len(asks) != 1 || asks[0].Answered != 0 {
		t.Fatalf("no open ask: %+v %v", asks, aerr)
	}

	cid := comment(t, r, id, tracker.AuthorUser, "why this one?", 0)

	ticks(t, r, 1)

	if r.Held()[id] == "" || len(*tells) != 1 {
		t.Fatalf("the comment is not held: held %v, told %q", r.Held(), *tells)
	}

	reason := r.Held()[id]

	comment(t, r, id, tracker.RoleSteward, "because of the typo", cid)
	ticks(t, r, 1)
	checkUnstuck(t, r, id, reason)
	ticks(t, r, 2)

	if len(unstuckNotes(t, r, id)) != 1 || len(*tells) != 1 {
		t.Fatalf("later ticks repeated: notes %q, told %q", unstuckNotes(t, r, id), *tells)
	}
}

func TestRetriedTriageClearsTheHold(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	tells := told(r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers[tracker.RoleSteward] = ans(tracker.ResStopped, &tracker.Output{Report: "cut"})

	ticks(t, r, 3)

	reason := r.Held()[id]
	if reason == "" || len(*tells) != 1 {
		t.Fatalf("the stopped triage is not held: held %v, told %q", r.Held(), *tells)
	}

	if err = r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepTriage); err != nil {
		t.Fatal(err)
	}

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept, &tracker.Output{Report: "take it"})
	f.live = true

	ticks(t, r, 1)
	checkUnstuck(t, r, id, reason)
}

type failingApprove struct{ *fakeReviewer }

var errApprove = errors.New("approve refused")

func (failingApprove) Approve(context.Context, *tracker.Item) error { return errApprove }

const lostGrooms = "groom gave no result twice"

// awaiter is a new issue with an open dep and two lost grooms, held as before the wait.
type awaiter struct {
	r       *Runner
	root    string
	id, dep int64
	tells   *[]string
}

func newAwaiter(t *testing.T) *awaiter {
	t.Helper()

	r, _, root := newRunner(t)
	ctx := t.Context()
	a := &awaiter{r: r, root: root, tells: told(r), dep: fileIssue(t, r)}

	id, err := r.t.File(ctx, &tracker.NewItem{
		Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "waiter", Deps: []int64{a.dep},
	})
	noErr(t, err)

	a.id = id

	for range 2 {
		st, serr := r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
		noErr(t, serr)

		_, serr = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResLost})
		noErr(t, serr)
	}

	r.handOver(ctx, id, lostGrooms, "")
	a.check(t, lostGrooms, 1)

	return a
}

// intake runs a few ticks of the awaiter's intake alone, which leaves its dep where the test put it.
func (a *awaiter) intake(t *testing.T) {
	t.Helper()

	ctx := t.Context()

	for range 3 {
		a.r.TellComments(ctx)

		i, err := a.r.t.Get(ctx, a.id)
		noErr(t, err)

		d, err := a.r.intakeMove(ctx, &i)
		noErr(t, err)

		a.r.intakeAct(ctx, &i, &d, nil)
	}
}

// check: the awaiter is held for reason, "" for not held, and the leader got tells messages in all.
func (a *awaiter) check(t *testing.T, reason string, tells int) {
	t.Helper()

	if got := a.r.Held()[a.id]; got != reason || len(*a.tells) != tells {
		t.Fatalf("held %q, told %q; want %q and %d messages", got, *a.tells, reason, tells)
	}
}

func (a *awaiter) released() string { return fmt.Sprintf("deps #%d: %s", a.dep, lostGrooms) }

func TestIntakeAwaitingDepIsNotHeld(t *testing.T) {
	t.Parallel()

	t.Run("released", func(t *testing.T) {
		t.Parallel()

		a := newAwaiter(t)
		a.intake(t)
		checkUnstuck(t, a.r, a.id, lostGrooms)
		a.check(t, "", 1)

		noErr(t, a.r.t.SetState(t.Context(), a.dep, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
		landDep(t, a.r, a.root, a.dep, "docs/dep.md")
		a.intake(t)
		a.check(t, a.released(), 2)
	})

	t.Run("comment", func(t *testing.T) {
		t.Parallel()

		a := newAwaiter(t)
		cid := comment(t, a.r, a.id, tracker.AuthorUser, "why?", 0)
		a.intake(t)
		a.check(t, userComment, 2)

		comment(t, a.r, a.id, tracker.RoleSteward, "it waits", cid)
		a.intake(t)
		a.check(t, "", 2)
	})

	t.Run("wontfix", func(t *testing.T) {
		t.Parallel()

		a := newAwaiter(t)
		noErr(t, a.r.t.SetState(t.Context(), a.dep, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
		a.intake(t)
		a.check(t, a.released(), 2)
	})
}

func TestFailingApproveStaysHeld(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelApprove)
	tells := told(r)
	stub(r).reviewer = failingApprove{fr}
	clean := mrReview()
	clean.Result = contract.VerdictApprove
	f.answers[tracker.RoleReviewer] = func(string) (answer, func()) { return clean, nil }
	id := fileReview(t, r, 1, fr.head)

	ticks(t, r, 8)

	if !strings.Contains(r.Held()[id], errApprove.Error()) || len(*tells) != 1 {
		t.Fatalf("the failing approve: held %v, told %q", r.Held(), *tells)
	}

	if got := unstuckNotes(t, r, id); len(got) != 0 {
		t.Fatalf("a held review left %q", got)
	}
}

func commitWorktree(t *testing.T, r *Runner, id int64) {
	t.Helper()

	git(t, r.Worktree(id), "add", "-A")
	git(t, r.Worktree(id), "commit", "-q", "-m", "lane")
}

func changedFiles(t *testing.T, r *Runner, id int64) (changed []string, tree string) {
	t.Helper()

	changed, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	return changed, tree
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func TestRejectProposalRemovesAFileFromTheLane(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	wt := r.Worktree(id)

	one := propose(t, r, id, proposal.Lane, ".claude/agents/sub/one.md", "one\n", false)
	two := propose(t, r, id, proposal.Lane, ".claude/agents/sub/two.md", "two\n", false)
	commitWorktree(t, r, id)

	staged := propose(t, r, id, proposal.Lane, ".claude/agents/staged.md", "staged\n", false)
	changed, before := changedFiles(t, r, id)

	if len(changed) != 3 {
		t.Fatalf("changed %v", changed)
	}

	noErr(t, r.RejectProposal(ctx, id, one, "stray"))
	noErr(t, r.RejectProposal(ctx, id, staged, "stray"))

	if changed, _ = changedFiles(t, r, id); !slices.Equal(changed, []string{".claude/agents/sub/two.md"}) {
		t.Fatalf("changed %v", changed)
	}

	agents := filepath.Join(wt, ".claude", "agents")
	gone(t, filepath.Join(agents, "sub", "one.md"), filepath.Join(agents, "staged.md"))

	noErr(t, r.RejectProposal(ctx, id, two, "stray"))
	gone(t, filepath.Join(agents, "sub"))

	noErr(t, r.syncProposed(ctx, id))

	changed, after := changedFiles(t, r, id)
	if len(changed) != 0 || after == before {
		t.Fatalf("changed %v, tree %s was %s", changed, after, before)
	}

	if got, err := store(t, r).Get(ctx, one); err != nil || got.State != proposal.Rejected || got.Note != "stray" {
		t.Fatalf("proposal %+v %v", got, err)
	}
}

func gone(t *testing.T, files ...string) {
	t.Helper()

	for _, p := range files {
		if exists(p) {
			t.Errorf("%s is still there", p)
		}
	}
}

func TestRejectProposalRestoresMainsFile(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	put(t, filepath.Join(root, ".claude", "agents", "coder.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "agent")

	ctx := t.Context()
	id := takeLane(t, r)
	prop := propose(t, r, id, proposal.Lane, ".claude/agents/coder.md", "rule\n", true)
	commitWorktree(t, r, id)

	noErr(t, r.RejectProposal(ctx, id, prop, "stray"))

	file := filepath.Join(r.Worktree(id), ".claude", "agents", "coder.md")

	if got, err := os.ReadFile(file); err != nil || string(got) != "main\n" {
		t.Fatalf("file %q %v", got, err)
	}

	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm()&0o111 != 0 {
		t.Fatalf("mode %v %v", fi, err)
	}

	if changed, _ := changedFiles(t, r, id); len(changed) != 0 {
		t.Fatalf("changed %v", changed)
	}
}

// proposeDelete files a waiting lane proposal to delete rel for issue id and syncs it.
func proposeDelete(t *testing.T, r *Runner, id int64, rel string) int64 {
	t.Helper()

	p, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: id, Author: "item:1:coder:1",
		Target: proposal.Lane, Root: r.Worktree(id), Path: rel, Why: "why", Delete: true})
	noErr(t, err)
	noErr(t, r.syncProposed(t.Context(), id))

	return p.ID
}

// mainWith commits files to the root's main.
func mainWith(t *testing.T, root string, files map[string]string) {
	t.Helper()

	for rel, text := range files {
		put(t, filepath.Join(root, rel), text)
	}

	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "files")
}

func TestSyncLaneDeletesTheProposedFile(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	mainWith(t, root, map[string]string{
		".claude/agents/sub/old.md": "old\n", ".claude/agents/keep.md": "keep\n", ".claude/agents/other.md": "other\n",
		"Makefile": "all:\n",
	})

	id := takeLane(t, r)
	agents := filepath.Join(r.Worktree(id), ".claude", "agents")

	proposeDelete(t, r, id, "Makefile")
	gone(t, filepath.Join(r.Worktree(id), "Makefile"))

	pid := proposeDelete(t, r, id, ".claude/agents/sub/old.md")
	gone(t, filepath.Join(agents, "sub"))
	noErr(t, r.syncProposed(ctx, id))

	if p, err := store(t, r).Get(ctx, pid); err != nil || p.State != proposal.Waiting || !exists(filepath.Join(agents, "keep.md")) {
		t.Fatalf("proposal %+v %v", p, err)
	}

	other := proposeDelete(t, r, id, ".claude/agents/other.md")
	put(t, filepath.Join(agents, "other.md"), "mine\n")
	noErr(t, r.syncProposed(ctx, id))

	if p, err := store(t, r).Get(ctx, other); err != nil || p.State != proposal.Superseded || !exists(filepath.Join(agents, "other.md")) {
		t.Fatalf("an edited file: %+v %v", p, err)
	}

	files, err := store(t, r).Files(ctx, id, proposal.Lane)
	noErr(t, err)

	if !slices.ContainsFunc(files, func(f proposal.File) bool {
		return f.Path == ".claude/agents/other.md" && !f.Delete && string(f.Data) == "mine\n"
	}) {
		t.Fatalf("the standing file has no waiting proposal: %+v", files)
	}
}

func TestLandRefusesAnUnproposedProtectedEdit(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	const (
		rel  = ".claude/agents/x.md"
		same = ".claude/agents/same.md"
	)

	mainWith(t, root, map[string]string{".claude/agents/gone.md": "old\n", same: "old\n", "Makefile": "all:\n"})

	id := takeLane(t, r)
	r.flights.Wait()

	wt := r.Worktree(id)
	file := filepath.Join(wt, rel)

	put(t, filepath.Join(wt, same), "new\n")
	moveMain(t, root, same, "new\n")

	proposeLane(t, r, id, ".claude/agents/kept.md", "kept\n")
	proposeDelete(t, r, id, ".claude/agents/gone.md")
	pid := propose(t, r, id, proposal.Lane, rel, "proposed\n", false)
	noErr(t, store(t, r).Supersede(ctx, pid, "patrol", "stale"))
	put(t, filepath.Join(wt, "Makefile"), "all: x\n")
	put(t, file, "mine\n")

	head := git(t, root, "rev-parse", "main")
	_, err := r.land.Commit(ctx, id, "Edit the rules", laneChecks(t, r, id))

	ue, ok := errors.AsType[*UnproposedError](err)
	if !ok || !slices.Equal(ue.Files, []string{rel}) {
		t.Fatalf("land %v", err)
	}

	if got := git(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("main moved to %s", got)
	}

	others := []string{"docs/one.md", "docs/two.md"}
	cands := make([]land.Member, 1, 1+len(others))
	cands[0] = land.NewMember(&flow.Input{Item: tracker.Item{ID: id}}, &flow.Decision{})

	for _, f := range others {
		in, d := batchInput(t, r, f)
		cands = append(cands, land.NewMember(in, &d))
	}

	b, berr := r.land.Pick(ctx, cands, len(cands))
	noErr(t, berr)

	if b == nil || !slices.Equal(b.IDs(), []int64{cands[1].ID(), cands[2].ID()}) || !r.land.Seam().Solo[id] {
		t.Fatalf("batch %+v, want the other lanes without #%d, which lands alone", b, id)
	}

	if !r.land.SendBack(ctx, id, err) {
		t.Fatal("the issue did not go back to the coder")
	}

	gone(t, file)

	drafts, err := filepath.Glob(filepath.Join(r.proposedDir(id), unproposedDirName, "*", rel))
	if err != nil || len(drafts) != 1 {
		t.Fatalf("drafts %q %v", drafts, err)
	}

	wantBytes(t, drafts[0], "mine\n")
	mustContain(t, "note", strings.Join(patrolNotes(t, r, id), "\n"), rel, drafts[0])

	if _, err = r.land.Commit(ctx, id, "Edit the rules", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land behind main %v", err)
	}

	_, err = r.land.Commit(ctx, id, "Edit the rules", laneChecks(t, r, id))
	noErr(t, err)
}

func TestLandCarriesAProposedDeletion(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	mainWith(t, root, map[string]string{".claude/agents/retired.md": "old\n"})

	id := takeLane(t, r)
	pid := proposeDelete(t, r, id, ".claude/agents/retired.md")

	sha, err := r.land.Commit(ctx, id, "Drop the retired agent", laneChecks(t, r, id))
	noErr(t, err)

	if got := git(t, root, "show", "--format=", "--name-status", "main"); got != "D\t.claude/agents/retired.md" {
		t.Fatalf("the commit holds %q", got)
	}

	noErr(t, store(t, r).Landed(ctx, id, sha))

	if p, gerr := store(t, r).Get(ctx, pid); gerr != nil || p.State != proposal.Applied {
		t.Fatalf("proposal %+v %v", p, gerr)
	}
}

func TestRejectProposalRestoresADeletedFile(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)

	mainWith(t, root, map[string]string{".claude/agents/retired.md": "main\n"})

	id := takeLane(t, r)
	pid := proposeDelete(t, r, id, ".claude/agents/retired.md")
	commitWorktree(t, r, id)

	noErr(t, r.RejectProposal(t.Context(), id, pid, "keep it"))

	file := filepath.Join(r.Worktree(id), ".claude", "agents", "retired.md")

	if got, err := os.ReadFile(file); err != nil || string(got) != "main\n" {
		t.Fatalf("file %q %v", got, err)
	}

	if changed, _ := changedFiles(t, r, id); len(changed) != 0 {
		t.Fatalf("changed %v", changed)
	}
}

func TestLandAfterRejectedProposalCarriesNothing(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)

	stray := propose(t, r, id, proposal.Lane, ".claude/agents/stray.md", "stray\n", false)
	propose(t, r, id, proposal.Lane, ".claude/agents/kept.md", "kept\n", false)
	commitWorktree(t, r, id)

	noErr(t, r.RejectProposal(t.Context(), id, stray, "stray"))

	_, err := r.land.Commit(t.Context(), id, "Add kept", laneChecks(t, r, id))
	noErr(t, err)

	if got := git(t, root, "show", "--format=", "--name-only", "main"); got != ".claude/agents/kept.md" {
		t.Fatalf("the commit holds %q", got)
	}
}

func TestRejectProposalRefusedWhileBusy(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id, other := takeLane(t, r), takeLane(t, r)

	mine := propose(t, r, id, proposal.Lane, ".claude/agents/a.md", "a\n", false)
	theirs := propose(t, r, other, proposal.Lane, ".claude/agents/b.md", "b\n", false)

	if err := r.RejectProposal(ctx, id, theirs, ""); !errors.Is(err, proposal.ErrOwner) {
		t.Fatalf("another issue's proposal: %v", err)
	}

	st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	if err = r.RejectProposal(ctx, id, mine, ""); !errors.Is(err, errStepRunning) {
		t.Fatalf("a running step: %v", err)
	}

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResStopped})
	noErr(t, err)

	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "lane\n")
	mainEdits(t, root)
	checkConflict(t, r, root, id, r.refresh(ctx, id))

	if err = r.RejectProposal(ctx, id, mine, ""); !errors.Is(err, errTreeConflict) {
		t.Fatalf("a conflict: %v", err)
	}

	got, gerr := store(t, r).Get(ctx, mine)
	if gerr != nil || got.State != proposal.Waiting || !exists(filepath.Join(r.Worktree(id), ".claude", "agents", "a.md")) ||
		!exists(filepath.Join(r.Worktree(other), ".claude", "agents", "b.md")) {
		t.Fatalf("a refused reject changed %+v %v", got, gerr)
	}
}

func TestWithdrawProposalRestoresTheFile(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	mainWith(t, root, map[string]string{".claude/agents/coder.md": "main\n"})

	ctx := t.Context()
	id := takeLane(t, r)
	wt := r.Worktree(id)
	prop := propose(t, r, id, proposal.Lane, ".claude/agents/coder.md", "rule\n", false)
	commitWorktree(t, r, id)

	review, err := r.t.StartStep(ctx, id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
	noErr(t, err)

	if err = r.WithdrawProposal(ctx, id, prop); !errors.Is(err, errStepRunning) {
		t.Fatalf("a review step: %v", err)
	}

	_, err = r.t.EndStep(ctx, review.ID, &tracker.End{Result: tracker.ResStopped})
	noErr(t, err)

	_, err = r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.WithdrawProposal(ctx, id, prop))
	noErr(t, r.syncProposed(ctx, id))

	file := filepath.Join(wt, ".claude", "agents", "coder.md")
	if got, rerr := os.ReadFile(file); rerr != nil || string(got) != "main\n" {
		t.Fatalf("file %q %v", got, rerr)
	}

	// The file itself unmerged.
	commitWorktree(t, r, id)

	again := propose(t, r, id, proposal.Lane, ".claude/agents/coder.md", "rule\n", false)
	commitWorktree(t, r, id)
	mainWith(t, root, map[string]string{".claude/agents/coder.md": "moved\n"})

	merge := exec.CommandContext(ctx, "git", "-C", wt, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "merge", "main")
	if out, merr := merge.CombinedOutput(); merr == nil {
		t.Fatalf("merged: %s", out)
	}

	if err = r.WithdrawProposal(ctx, id, again); !errors.Is(err, errTreeConflict) {
		t.Fatalf("a conflict: %v", err)
	}

	if got, gerr := store(t, r).Get(ctx, again); gerr != nil || got.State != proposal.Waiting {
		t.Fatalf("a refused withdraw left %+v %v", got, gerr)
	}
}

const blockedReason = "coder blocked: stuck"

// blockedIssue is an issue whose coder answered blocked, held for the steward; tells collects what it was sent.
func blockedIssue(t *testing.T, r *Runner, f *fakeSessions) (id int64, tells *[]string) {
	t.Helper()

	tells = told(r)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "docs"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResBlocked, &tracker.Output{Report: "stuck"})

	ticks(t, r, 6)

	if r.Held()[id] != blockedReason || len(*tells) != 1 {
		t.Fatalf("not held as blocked: held %v, told %q", r.Held(), *tells)
	}

	return id, tells
}

// toldCount is how many of the texts hold part.
func toldCount(tells *[]string, part string) int {
	return len(slices.DeleteFunc(slices.Clone(*tells), func(s string) bool { return !strings.Contains(s, part) }))
}

func TestRetryAfterCommentStartsStep(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()
	step := steppedClock(r)
	id, tells := blockedIssue(t, r, f)

	step()

	comment(t, r, id, tracker.AuthorUser, "try the other way", 0)
	ticks(t, r, 1)

	if toldCount(tells, "user comment") != 1 {
		t.Fatalf("the comment was not told: %q", *tells)
	}

	put(t, filepath.Join(root, "docs", "c.md"), "fix on main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "fix on main")

	if err := r.t.Retry(ctx, id, tracker.RoleSteward, tracker.StepCode, "Rerunning.", 0); err != nil {
		t.Fatal(err)
	}

	ran := len(f.ran)

	ticks(t, r, 1)

	if got := f.ran[ran:]; len(got) != 1 || got[0] != "coder" {
		t.Fatalf("the next tick ran %v: want the coder, not a groom", got)
	}

	ticks(t, r, 3)

	if got := f.ran[ran:]; !slices.Contains(got, "coder") || slices.Contains(got, "lead") || toldCount(tells, "user comment") != 1 {
		t.Fatalf("retry ran %v, told %q", got, *tells)
	}
}

func TestCommentAfterRetryStopsTheFlow(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	id, tells := blockedIssue(t, r, f)

	if err := r.t.Retry(ctx, id, tracker.RoleSteward, tracker.StepCode, "", 0); err != nil {
		t.Fatal(err)
	}

	cid := comment(t, r, id, tracker.AuthorUser, "wait, not yet", 0)
	ran := len(f.ran)

	ticks(t, r, 2)

	if got := f.ran[ran:]; len(got) != 0 || toldCount(tells, "user comment") != 1 {
		t.Fatalf("a comment after the retry: ran %v, told %q", got, *tells)
	}

	comment(t, r, id, tracker.RoleSteward, "ok, go on", cid)
	ticks(t, r, 3)

	if got := f.ran[ran:]; !slices.Contains(got, "coder") {
		t.Fatalf("the answered retry ran %v", got)
	}
}

func TestBlockedIssueToldOncePerReason(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id, tells := blockedIssue(t, r, f)

	first := comment(t, r, id, tracker.AuthorUser, "one", 0)
	ticks(t, r, 1)
	comment(t, r, id, tracker.RoleSteward, "reply one", first)
	ticks(t, r, 2)

	second := comment(t, r, id, tracker.AuthorUser, "two", 0)
	ticks(t, r, 1)
	comment(t, r, id, tracker.RoleSteward, "reply two", second)
	ticks(t, r, 2)

	if toldCount(tells, "needs you: coder blocked") != 1 || toldCount(tells, "needs you: user comment") != 2 || len(*tells) != 3 {
		t.Fatalf("told %q", *tells)
	}

	if r.Held()[id] != blockedReason {
		t.Fatalf("held %v, want the blocked reason shown", r.Held())
	}

	again := restub(r, f, &Config{Proposals: r.proposals}, nil)
	later := told(again)

	ticks(t, again, 2)

	if len(*later) != 0 || again.Held()[id] != blockedReason {
		t.Fatalf("after a restart: told %q, held %v", *later, again.Held())
	}

	third := comment(t, again, id, tracker.AuthorUser, "three", 0)
	fourth := comment(t, again, id, tracker.AuthorUser, "four", 0)
	ticks(t, again, 1)

	if toldCount(later, "user comment") != 1 {
		t.Fatalf("a comment after a restart: told %q", *later)
	}

	comment(t, again, id, tracker.RoleSteward, "reply", third)
	comment(t, again, id, tracker.RoleSteward, "reply", fourth)
	ticks(t, again, 2)

	if len(*later) != 1 {
		t.Fatalf("answered comments told again: %q", *later)
	}
}

// busyAndQueued is a runner with one issue slot, taken by a working issue with an open step, and a groomed issue queued.
func busyAndQueued(t *testing.T) (r *Runner, busy, queued int64, tells *[]string) {
	t.Helper()

	r, _, ids := liveRunner(t, 1, 2)
	tells = told(r)

	ticks(t, r, 2)

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
		t.Fatalf("working %v, want only #%d", got, ids[0])
	}

	return r, ids[0], ids[1], tells
}

func TestTellCommentsWorkingIssueAllSlotsBusy(t *testing.T) {
	t.Parallel()

	r, busy, _, tells := busyAndQueued(t)

	comment(t, r, busy, tracker.AuthorUser, "status?", 0)
	r.TellComments(t.Context())

	if want := fmt.Sprintf("#%d needs you: user comment", busy); !slices.Contains(*tells, want) {
		t.Fatalf("told %q, want %q", *tells, want)
	}
}

func TestTellCommentsQueuedIssue(t *testing.T) {
	t.Parallel()

	r, _, queued, tells := busyAndQueued(t)

	comment(t, r, queued, tracker.AuthorUser, "why wait?", 0)
	ticks(t, r, 1)

	if want := fmt.Sprintf("#%d needs you: user comment", queued); !slices.Contains(*tells, want) {
		t.Fatalf("told %q, want %q", *tells, want)
	}

	wantState(t, r, queued, tracker.StateGroomed)
}

func TestTellCommentsPartAndReview(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelComment)
	f.live = true
	review := fileReview(t, r, 1, fr.head)

	partRepos(t, r)

	part, err := r.t.EnsurePart(t.Context(), "T-1", partRepo, "T-1-bare")
	noErr(t, err)

	tells := told(r)

	for _, id := range []int64{review, part.ID} {
		comment(t, r, id, tracker.AuthorUser, "ping", 0)
	}

	r.TellComments(t.Context())

	for _, id := range []int64{review, part.ID} {
		if want := fmt.Sprintf("#%d needs you: user comment", id); !slices.Contains(*tells, want) {
			t.Fatalf("told %q, want %q", *tells, want)
		}
	}
}

func TestTellCommentsOnce(t *testing.T) {
	t.Parallel()

	r, busy, _, tells := busyAndQueued(t)

	cid := comment(t, r, busy, tracker.AuthorUser, "status?", 0)

	ticks(t, r, 3)

	if toldCount(tells, "user comment") != 1 {
		t.Fatalf("told %q, want one notice", *tells)
	}

	comment(t, r, busy, tracker.RoleSteward, "fine", cid)
	r.TellComments(t.Context())

	if unanswered, err := r.t.OpenUnanswered(t.Context()); err != nil || slices.Contains(unanswered, busy) {
		t.Fatalf("after the reply: %v %v", unanswered, err)
	}
}

func TestUnstuckNotedOncePerComment(t *testing.T) {
	t.Parallel()

	r, busy, _, _ := busyAndQueued(t)

	for round := 1; round <= 2; round++ {
		comment(t, r, busy, tracker.AuthorUser, "status?", 0)

		for range 3 {
			r.TellComments(t.Context())
			r.unflag(t.Context(), busy)
		}

		if got := unstuckNotes(t, r, busy); len(got) != round {
			t.Fatalf("round %d: unstuck notes %q", round, got)
		}
	}
}

// retriedBehindBusySlot retries the held issue while another issue's open step takes the only issue slot.
func retriedBehindBusySlot(t *testing.T, r *Runner, f *fakeSessions) int64 {
	t.Helper()

	ctx := t.Context()
	id, _ := blockedIssue(t, r, f)

	other, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "other"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(ctx, other, tracker.RoleLead, groomed("docs/a.md").Groom))
	noErr(t, r.t.SetState(ctx, other, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	openStepOf(t, r, other, tracker.StepCode, tracker.RoleCoder)

	r.Running().Slots[tracker.KindIssue] = 1
	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }

	noErr(t, r.t.Retry(ctx, id, tracker.RoleSteward, tracker.StepCode, "Rerunning.", 0))

	return id
}

func TestRetriedIssueWaitingForSlotIsNotHeld(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := retriedBehindBusySlot(t, r, f)
	ran := len(f.ran)

	ticks(t, r, 1)

	_, held := r.Held()[id]
	_, _, waiting := r.Slots(tracker.KindIssue)

	if held || !slices.Contains(waiting, id) || len(f.ran) != ran {
		t.Fatalf("held %v, waiting %v, ran %v; want #%d waiting, not held, no coder", r.Held(), waiting, f.ran[ran:], id)
	}

	r.Running().Slots[tracker.KindIssue] = 2
	ticks(t, r, 1)

	if got := f.ran[ran:]; !slices.Contains(got, tracker.RoleCoder) {
		t.Fatalf("after the slot freed ran %v, want the coder", got)
	}
}

func TestNextStepsNamesTheWaitingStep(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := retriedBehindBusySlot(t, r, f)

	ticks(t, r, 1)

	if got := r.NextSteps()[id]; got != tracker.StepCode {
		t.Fatalf("next steps %v, want #%d to wait for %s", r.NextSteps(), id, tracker.StepCode)
	}

	stub(r).readyFn = func(tracker.Kind) bool { return false }
	ticks(t, r, 1)

	if got := r.NextSteps(); len(got) != 0 {
		t.Fatalf("an offline tick left next steps %v", got)
	}

	stub(r).readyFn = nil
	r.Running().Slots[tracker.KindIssue] = 2
	ticks(t, r, 1)

	if got := r.NextSteps(); len(got) != 0 {
		t.Fatalf("next steps %v once the step started", got)
	}
}

// recordFailure puts a failure of kind on record for the issue's current state.
func recordFailure(t *testing.T, r *Runner, id int64, kind string) {
	t.Helper()

	ctx := t.Context()
	item, err := r.t.Get(ctx, id)
	noErr(t, err)

	in, err := r.Input(hostCtx(t, r), &item)
	noErr(t, err)

	fail, err := r.failureOf(ctx, kind, in)
	noErr(t, err)

	r.storeFailure(ctx, id, &fail)
}

// wantWaitingNotHeld ticks once and wants the issue in the waiting list, not held, and no coder started.
func wantWaitingNotHeld(t *testing.T, r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	ran := len(f.ran)

	ticks(t, r, 1)

	_, held := r.Held()[id]
	_, _, waiting := r.Slots(tracker.KindIssue)

	if held || !slices.Contains(waiting, id) || len(f.ran) != ran {
		t.Fatalf("held %v, waiting %v, ran %v; want #%d waiting, not held, no coder", r.Held(), waiting, f.ran[ran:], id)
	}
}

func TestRefreshFailureStaysHeldWhileWaitingForSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := retriedBehindBusySlot(t, r, f)

	recordFailure(t, r, id, kindRerun)
	ticks(t, r, 1)

	_, _, waiting := r.Slots(tracker.KindIssue)

	if r.Held()[id] != blockedReason || !slices.Contains(waiting, id) {
		t.Fatalf("held %v, waiting %v; want #%d held and waiting", r.Held(), waiting, id)
	}
}

func TestLandFailureDoesNotHoldRetriedIssueWaitingForSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := retriedBehindBusySlot(t, r, f)

	recordFailure(t, r, id, kindLand)
	wantWaitingNotHeld(t, r, f, id)
}

func TestStaleRerunFailureDoesNotHoldRetriedIssueWaitingForSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := retriedBehindBusySlot(t, r, f)

	recordFailure(t, r, id, kindRerun)
	noErr(t, r.t.Retry(t.Context(), id, tracker.RoleSteward, tracker.StepCode, "Rerunning again.", 0))
	wantWaitingNotHeld(t, r, f, id)
}

func TestBlockedAgainAfterAStepIsTold(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	id, tells := blockedIssue(t, r, f)

	put(t, filepath.Join(root, "docs", "c.md"), "fix on main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "fix on main")

	if err := r.t.Retry(t.Context(), id, tracker.RoleSteward, tracker.StepCode, "", 0); err != nil {
		t.Fatal(err)
	}

	ticks(t, r, 3)

	if toldCount(tells, "needs you: coder blocked") != 2 {
		t.Fatalf("a block after a new step was not told: %q", *tells)
	}
}

func openStepOf(tb testing.TB, r *Runner, id int64, step, role string) tracker.Step {
	tb.Helper()

	st, err := r.t.StartStep(tb.Context(), id, step, role, tracker.Tier{})
	noErr(tb, err)

	return st
}

// wantStopped wants the item's run stop (its task's for a part) with the step ended as stopped, its session stopped, and no leader told.
func wantStopped(t *testing.T, r *Runner, f *fakeSessions, st *tracker.Step, tells *[]string) {
	t.Helper()

	i, err := r.t.Get(t.Context(), st.Item)
	noErr(t, err)

	if run := r.runOf(t.Context(), &i); run != tracker.RunStop || i.State == tracker.StateWaiting {
		t.Errorf("stopped item is %s %+v with run %q, want an unwaiting item with run stop", i.State, i.Waiting, run)
	}

	steps, err := r.t.Steps(t.Context(), st.Item, 0)
	noErr(t, err)

	if last := steps[len(steps)-1]; last.ID != st.ID || last.Ended == 0 || last.Result != tracker.ResStopped {
		t.Errorf("last step %+v, want %d ended as stopped", last, st.ID)
	}

	if !slices.Contains(f.stops, SessionName(st)) {
		t.Errorf("stopped sessions %v, want %s", f.stops, SessionName(st))
	}

	if len(*tells) != 0 {
		t.Errorf("a leader was told: %q", *tells)
	}
}

func TestStopPartStartRerunsTheStep(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	tells := told(r)
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

	i := takePart(t, r)
	st := openStepOf(t, r, i.ID, tracker.StepCode, tracker.RoleCoder)

	noErr(t, r.StopItem(ctx, i.ID, ""))
	wantStopped(t, r, f, &st, tells)

	ticks(t, r, 3)

	if len(f.ran) != 0 || len(*tells) != 0 {
		t.Fatalf("ticks while stopped ran %v and told %q", f.ran, *tells)
	}

	noErr(t, stub(r).setTaskRun(ctx, i.Task, tracker.RunStart))
	ticks(t, r, 2)

	if !slices.Contains(f.ran, tracker.RoleCoder) || len(*tells) != 0 {
		t.Errorf("start ran %v and told %q, want the coder again and no leader", f.ran, *tells)
	}
}

func TestStopFailureKeepsTheStepOpen(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)
	st := openStepOf(t, r, i.ID, tracker.StepCode, tracker.RoleCoder)

	f.stopErr = errors.New("did not exit")

	if err := r.StopItem(ctx, i.ID, ""); !errors.Is(err, f.stopErr) {
		t.Fatalf("stop: %v, want the session's error", err)
	}

	if err := r.ClosePart(ctx, i.ID); !errors.Is(err, f.stopErr) {
		t.Fatalf("close: %v, want the session's error", err)
	}

	open, err := r.t.OpenSteps(ctx)
	noErr(t, err)

	got, gerr := r.t.Get(ctx, i.ID)
	noErr(t, gerr)

	if !slices.ContainsFunc(open, func(s tracker.Step) bool { return s.ID == st.ID }) || got.State != tracker.StateWorking {
		t.Errorf("after a failed stop: state %s, open steps %+v, want working with the step open", got.State, open)
	}
}

func TestStopItemRefused(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)

	if err := r.StopItem(ctx, i.ID, ""); !errors.Is(err, ErrNoStepRunning) {
		t.Errorf("stop with no step open: %v", err)
	}

	for _, step := range []string{tracker.StepShip, tracker.StepCI} {
		st := openStepOf(t, r, i.ID, step, tracker.RolePatrol)

		if err := r.StopItem(ctx, i.ID, ""); !errors.Is(err, ErrFlight) {
			t.Errorf("stop during %s: %v", step, err)
		}

		if err := r.ClosePart(ctx, i.ID); !errors.Is(err, ErrFlight) {
			t.Errorf("close during %s: %v", step, err)
		}

		_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResStopped})
		noErr(t, err)
	}
}

func TestResumeRecreatesTheWorktree(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)

	openStepOf(t, r, i.ID, tracker.StepCode, tracker.RoleCoder)
	noErr(t, r.stopSteps(ctx, i.ID))
	noErr(t, r.t.SetState(ctx, i.ID, tracker.AuthorUser, tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "code stopped by the user"}))
	git(t, filepath.Join(r.paths.Repos, partRepo), "worktree", "remove", "--force", wt)
	noErr(t, r.Resume(ctx, i.ID))
	r.flights.Wait()

	if _, err := os.Stat(wt); err != nil {
		t.Errorf("the worktree was not recreated: %v", err)
	}
}

//nolint:paralleltest // sets git env
func TestResumePartAfterWontfixDep(t *testing.T) {
	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add ui", Report: "done"})

	spec := func(name string, after ...string) tracker.PartSpec {
		return tracker.PartSpec{Name: name, Repo: partRepo, Branch: "T-1-" + name, Title: "Part " + name,
			Items: []string{"add the " + name + " file"}, DoneWhen: []string{name + " exists"}, Size: tracker.SizeM, After: after}
	}

	ids, err := r.t.FileParts(ctx, "T-1", "planner", []tracker.PartSpec{spec("api"), spec("ui", "api")})
	noErr(t, err)

	api, ui := ids[0], ids[1]

	noErr(t, r.t.SetState(ctx, api, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	_, err = r.t.ReleaseDeps(ctx)
	noErr(t, err)

	got, err := r.t.Get(ctx, ui)
	noErr(t, err)

	if got.State != tracker.StateWaiting || got.Waiting.Reason != tracker.WaitUserAction {
		t.Fatalf("part after a wontfix dep: %s %+v", got.State, got.Waiting)
	}

	noErr(t, r.Resume(ctx, ui))
	r.flights.Wait()
	wantState(t, r, ui, tracker.StateWorking)

	got, err = r.t.Get(ctx, ui)
	noErr(t, err)

	if _, err = os.Stat(r.checkout(tracker.KindPart).Dir(&got)); err != nil {
		t.Errorf("the worktree was not created: %v", err)
	}
}

func TestStopIssueIntakeStartReruns(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	ctx := t.Context()
	tells := told(r)
	f.answers[tracker.RoleLead] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	for _, step := range []string{tracker.StepTriage, tracker.StepGroom} {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo " + step})
		noErr(t, err)

		role := map[string]string{tracker.StepTriage: tracker.RoleSteward, tracker.StepGroom: tracker.RoleLead}[step]
		st := openStepOf(t, r, id, step, role)

		noErr(t, r.StopItem(ctx, id, ""))
		wantStopped(t, r, f, &st, tells)

		before := len(f.ran)

		ticks(t, r, 2)

		if len(f.ran) != before {
			t.Fatalf("ticks while %s is stopped ran %v", step, f.ran[before:])
		}

		noErr(t, r.SetRun(ctx, id, tracker.RunStart))
		ticks(t, r, 2)

		if got := f.ran[before:]; len(got) == 0 || got[0] != role {
			t.Errorf("start of %s ran %v, want the %s again", step, got, role)
		}

		noErr(t, r.Close(ctx, id, "done with it"))
	}

	if len(*tells) != 0 {
		t.Errorf("a leader was told: %q", *tells)
	}
}

func TestStopIssueInWorkKeepsWorking(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	ctx := t.Context()
	tells := told(r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, groomed("docs/a.md").Groom))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st := openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)

	noErr(t, r.StopItem(ctx, id, ""))
	wantStopped(t, r, f, &st, tells)
	wantState(t, r, id, tracker.StateWorking)
}

func TestStopReviewStartsAgain(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelReview)

	ctx := t.Context()
	tells := told(r)
	id := fileReview(t, r, 1, fr.head)

	noErr(t, r.TakeReview(ctx, id, ""))
	r.flights.Wait()

	st := openStepOf(t, r, id, tracker.StepReview, tracker.RoleReviewer)

	noErr(t, r.StopItem(ctx, id, ""))
	wantStopped(t, r, f, &st, tells)

	ran := len(f.ran)

	pollReview(t, r, 1, "pushed", false, "success")
	ticks(t, r, 3)

	if len(f.ran) != ran {
		t.Fatalf("a push to a stopped review ran %v", f.ran[ran:])
	}

	f.answers[tracker.RoleReviewer] = func(string) (answer, func()) { return mrReview(), nil }

	noErr(t, r.SetRun(ctx, id, tracker.RunStart))
	ticks(t, r, 2)

	if len(f.ran) == ran {
		t.Errorf("a started review ran nothing after the push: %v", f.ran)
	}
}

func TestClosePartRemovesTheDirtyWorktree(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)
	st := openStepOf(t, r, i.ID, tracker.StepCode, tracker.RoleCoder)

	put(t, filepath.Join(wt, "api.txt"), "uncommitted\n")
	put(t, filepath.Join(wt, "a.txt"), "edited\n")
	noErr(t, r.ClosePart(ctx, i.ID))

	wantState(t, r, i.ID, tracker.StateWontfix)

	if _, err := os.Stat(wt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the worktree stays: %v", err)
	}

	git(t, filepath.Join(r.paths.Repos, partRepo), "rev-parse", "--verify", "refs/heads/"+i.Branch)

	if !slices.Contains(f.stops, SessionName(&st)) {
		t.Errorf("stopped sessions %v, want %s", f.stops, SessionName(&st))
	}
}

func TestRunnerAmendPartStopsStepOnDepWait(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)
	st := openStepOf(t, r, i.ID, tracker.StepPlan, tracker.RoleArchitect)
	dep := filePart(t, r, "dep", tracker.SizeS)
	noErr(t, r.t.SetState(ctx, dep.ID, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction}))

	spec, ok, err := r.t.Spec(ctx, i.ID)
	noErr(t, err)

	if !ok {
		t.Fatal("the part has no spec")
	}

	spec.After = []string{"dep"}
	noErr(t, r.AmendPart(ctx, i.ID, "planner", &spec))

	got, err := r.t.Get(ctx, i.ID)
	noErr(t, err)

	if got.State != tracker.StateWaiting || got.Waiting.Reason != tracker.WaitDep || got.Waiting.Ref != fmt.Sprintf("#%d", dep.ID) {
		t.Errorf("part is %s %+v, want waiting on #%d", got.State, got.Waiting, dep.ID)
	}

	if !slices.Contains(f.stops, SessionName(&st)) {
		t.Errorf("stopped sessions %v, want %s", f.stops, SessionName(&st))
	}

	ticks(t, r, 2)

	steps, err := r.t.Steps(ctx, i.ID, 0)
	noErr(t, err)

	if len(steps) != 1 || steps[0].ID != st.ID || steps[0].Ended == 0 || steps[0].Result != tracker.ResStopped {
		t.Errorf("steps %+v, want only %d ended as stopped", steps, st.ID)
	}
}

func TestClosePartRefusedWithAnMR(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)

	noErr(t, r.t.SetMR(ctx, i.ID, "patrol", testMR))

	if err := r.ClosePart(ctx, i.ID); !errors.Is(err, ErrHasMR) {
		t.Errorf("close with an MR: %v", err)
	}

	wantState(t, r, i.ID, tracker.StateWorking)
}

// wantCloseComment fails unless the item's one comment is body by author.
func wantCloseComment(t *testing.T, r *Runner, id int64, author, body string) {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	if len(cs) != 1 || cs[0].Author != author || cs[0].Body != body {
		t.Errorf("comments %+v, want %q by %s", cs, body, author)
	}
}

func TestClosePartCommentIsByTheForeman(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	i := takePart(t, r)

	noErr(t, r.ClosePart(t.Context(), i.ID))
	wantCloseComment(t, r, i.ID, tracker.RoleForeman, "The user closed the part.")
}

func TestCloseReviewCommentIsByTheInspector(t *testing.T) {
	t.Parallel()

	r, _, _ := reviewRunner(t, "review")
	id := fileReview(t, r, 1, "h1")

	noErr(t, r.Close(t.Context(), id, "not needed"))
	wantCloseComment(t, r, id, tracker.RoleInspector, "not needed")
}

func TestCloseIssueCommentIsByTheSteward(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	if err != nil {
		t.Fatal(err)
	}

	noErr(t, r.Close(t.Context(), id, "not needed"))
	wantCloseComment(t, r, id, tracker.RoleSteward, "not needed")
}

func TestCloseLandedIssue(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, groomed("docs/b.md").Groom))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	res, err := db.ExecContext(ctx, `INSERT INTO delivery (at, channel, recipient, sender, kind, transport, conversation, item, body, payload)
		VALUES (5, 'note', 'user', 'keeper', 'action', 'delivered', 'open', ?, 'prune', '{"command":"make x","dir":"/w","bind":"after:land"}')`, id)
	noErr(t, err)

	check, err := res.LastInsertId()
	noErr(t, err)

	noErr(t, r.Close(ctx, id, "superseded by #2"))

	got, err := r.t.Get(ctx, id)
	noErr(t, err)

	if got.State != tracker.StateWontfix {
		t.Errorf("state %s, want wontfix", got.State)
	}

	wantCloseComment(t, r, id, tracker.RoleSteward, "superseded by #2")

	var conversation, reason string

	noErr(t, db.QueryRowContext(ctx, `SELECT conversation, reason FROM delivery WHERE id = ?`, check).Scan(&conversation, &reason))

	if conversation != "closed" || reason != "item settled" {
		t.Errorf("check delivery %s %q, want closed, item settled", conversation, reason)
	}
}

func dockerHold() tracker.Waiting {
	return tracker.Waiting{Reason: tracker.WaitFeature, Ref: "stub-" + features.RoleRuntime}
}

// dockerPart is a taken size S part whose first move is the code step, on a runner whose docker feature is not ready while *down.
func dockerPart(t *testing.T, down *bool) (r *Runner, f *fakeSessions, tells *[]string, i tracker.Item) {
	t.Helper()

	r, f, _ = newRunner(t)
	partRepos(t, r)

	tells = told(r)
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add x", Report: "done"})
	stub(r).featureReady = func(feature string) bool { return feature != stubRole(features.RoleRuntime) || !*down }
	stub(r).usesDocker = func(string, string) bool { return true }

	i = filePart(t, r, "x", tracker.SizeS)
	noErr(t, r.Take(t.Context(), &i))

	return r, f, tells, i
}

// wantDockerHold wants the part waiting for the docker feature, no step row and no leader told.
func wantDockerHold(t *testing.T, r *Runner, id int64, tells *[]string, steps int) {
	t.Helper()
	wantHold(t, r, id, tells, steps, dockerHold())
}

// wantHold wants the part in waiting as given, with the steps and no leader told.
func wantHold(t *testing.T, r *Runner, id int64, tells *[]string, steps int, wait tracker.Waiting) {
	t.Helper()

	got, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if got.State != tracker.StateWaiting || got.Waiting != wait {
		t.Errorf("part is %s %+v, want waiting %+v", got.State, got.Waiting, wait)
	}

	all, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	if len(all) != steps || len(*tells) != 0 {
		t.Errorf("steps %d, told %q, want %d steps and no leader told", len(all), *tells, steps)
	}
}

// waitingEvents counts the item's moves into waiting.
func waitingEvents(t *testing.T, r *Runner, id int64) int {
	t.Helper()

	es, err := r.t.Feed(t.Context(), id, 0, 0)
	noErr(t, err)

	n := 0

	for k := range es {
		var st struct {
			To tracker.State `json:"to"`
		}

		if es[k].Kind == tracker.EventState && json.Unmarshal(es[k].Payload, &st) == nil && st.To == tracker.StateWaiting {
			n++
		}
	}

	return n
}

func TestAdvanceHoldsPartWhenDockerNotReady(t *testing.T) {
	t.Parallel()

	down := true
	r, f, tells, i := dockerPart(t, &down)

	ticks(t, r, 3)

	if len(f.ran) != 0 {
		t.Fatalf("the code step ran with docker down: %v", f.ran)
	}

	wantDockerHold(t, r, i.ID, tells, 0)

	down = false

	ticks(t, r, 2)

	if !slices.Equal(f.ran, []string{tracker.RoleCoder}) {
		t.Fatalf("ran %v, want the coder once docker is up", f.ran)
	}

	down = true

	ticks(t, r, 3)

	if checksRan(t, r, i.ID) {
		t.Fatalf("the checks step ran with docker down: %v", f.ran)
	}

	wantDockerHold(t, r, i.ID, tells, 1)
}

func TestAdvanceIgnoresDockerForOtherMoves(t *testing.T) {
	t.Parallel()

	down := true
	r, f, _, _ := dockerPart(t, &down)

	stub(r).featureReady = nil
	ticks(t, r, 1)

	if !slices.Contains(f.ran, tracker.RoleCoder) {
		t.Fatalf("a nil FeatureReady held the part: ran %v", f.ran)
	}

	m := filePart(t, r, "plan", tracker.SizeM)
	f.answers[tracker.RoleArchitect] = ans(tracker.ResOpen, &tracker.Output{Report: "open"})
	stub(r).featureReady = func(string) bool { return false }

	noErr(t, r.Take(t.Context(), &m))
	r.Running().Slots = map[tracker.Kind]int{tracker.KindPart: 2}
	ticks(t, r, 1)

	if !slices.Contains(f.ran, tracker.RoleArchitect) || stateOf(t, r, m.ID) == tracker.StateWaiting {
		t.Errorf("the plan step was held: ran %v, state %s", f.ran, stateOf(t, r, m.ID))
	}
}

func TestAdvanceIgnoresDockerForIssues(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	stub(r).featureReady = func(string) bool { return false }
	stub(r).usesDocker = func(string, string) bool { return true }

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	ticks(t, r, 6)
	checkLanded(t, r, root, id)
}

func TestDockerHoldOneStateEventPerOutage(t *testing.T) {
	t.Parallel()

	down := true
	r, _, _, i := dockerPart(t, &down)

	ticks(t, r, 5)

	if n := waitingEvents(t, r, i.ID); n != 1 {
		t.Errorf("%d moves into waiting over 5 ticks, want 1", n)
	}
}

func TestDockerBackReleasesPart(t *testing.T) {
	t.Parallel()

	down := true
	r, f, _, i := dockerPart(t, &down)

	taken, err := r.t.Get(t.Context(), i.ID)
	noErr(t, err)

	i.Attempt = taken.Attempt

	ticks(t, r, 2)

	if got := stateOf(t, r, i.ID); got != tracker.StateWaiting {
		t.Fatalf("part is %s, want waiting", got)
	}

	down = false

	ticks(t, r, 2)

	got, err := r.t.Get(t.Context(), i.ID)
	noErr(t, err)

	if got.State != tracker.StateWorking || got.Attempt != i.Attempt || got.Waiting.Ref != "" {
		t.Errorf("part is %s attempt %d %+v, want working in attempt %d", got.State, got.Attempt, got.Waiting, i.Attempt)
	}

	if !slices.Equal(f.ran, []string{tracker.RoleCoder}) {
		t.Errorf("ran %v, want the held code step started", f.ran)
	}
}

func TestDockerHoldKeepsUserStop(t *testing.T) {
	t.Parallel()

	down := false
	r, f, tells, i := dockerPart(t, &down)
	st := openStepOf(t, r, i.ID, tracker.StepCode, tracker.RoleCoder)

	noErr(t, r.StopItem(t.Context(), i.ID, ""))
	ticks(t, r, 3)

	wantStopped(t, r, f, &st, tells)

	if len(f.ran) != 0 {
		t.Errorf("ran %v while the user's stop stood", f.ran)
	}
}

func TestDockerHoldSkipsStoppedTask(t *testing.T) {
	t.Parallel()

	down := true
	r, f, _, i := dockerPart(t, &down)

	stub(r).taskRun = func(context.Context, string) tracker.Run { return tracker.RunStop }
	ticks(t, r, 3)

	if got := stateOf(t, r, i.ID); got != tracker.StateWorking || len(f.ran) != 0 {
		t.Errorf("a stopped task's part is %s, ran %v, want working and no step", got, f.ran)
	}
}

func TestAdvanceHoldsDevkubeOnKind(t *testing.T) {
	t.Parallel()

	r, _, _ := devkubeRunner(t)
	part := devkubePart(t, r, devkubeMakefile)

	stub(r).usesDocker = func(string, string) bool { return true }
	stub(r).featureReady = func(feature string) bool { return feature != stubRole(features.RoleCluster) }

	for step, want := range map[string]string{
		tracker.StepTest: stubRole(features.RoleCluster), tracker.StepCode: "", tracker.StepChecks: "",
	} {
		if got := r.HoldForFeature(&part, &flow.Decision{Kind: flow.Launch, Step: step}); got != want {
			t.Errorf("the %s step waits for %q, want %q", step, got, want)
		}
	}

	stub(r).featureReady = func(string) bool { return false }

	if got := r.HoldForFeature(&part, &flow.Decision{Kind: flow.Launch, Step: tracker.StepTest}); got != stubRole(features.RoleCluster) {
		t.Errorf("the test step with docker down waits for %q, want kind", got)
	}

	stub(r).dockerWaits = func(string) bool { return false }

	if got := r.HoldForFeature(&part, &flow.Decision{Kind: flow.Launch, Step: tracker.StepTest}); got != "" {
		t.Errorf("a repo that does not wait for docker waits for %q", got)
	}
}

func TestWithoutRepoRunsWithDockerDown(t *testing.T) {
	t.Parallel()

	down := true
	r, f, _, i := dockerPart(t, &down)

	stub(r).dockerWaits = func(string) bool { return false }
	ticks(t, r, 1)

	if !slices.Equal(f.ran, []string{tracker.RoleCoder}) || stateOf(t, r, i.ID) == tracker.StateWaiting {
		t.Errorf("a repo that does not wait ran %v, state %s", f.ran, stateOf(t, r, i.ID))
	}
}

func TestWithoutReleasesOldHold(t *testing.T) {
	t.Parallel()

	down, waits := true, true
	r, f, tells, i := dockerPart(t, &down)

	stub(r).dockerWaits = func(string) bool { return waits }
	ticks(t, r, 2)
	wantDockerHold(t, r, i.ID, tells, 0)

	waits = false

	ticks(t, r, 2)

	if !slices.Equal(f.ran, []string{tracker.RoleCoder}) {
		t.Errorf("ran %v, want the held part released once its repo is listed", f.ran)
	}
}

// makePartWithTarget is a taken part whose worktree has a Makefile rule for target, listed in tasks.make.after_review.
func makePartWithTarget(t *testing.T, down *bool, target string) (*Runner, tracker.Item) {
	t.Helper()

	r, _, _, i := dockerPart(t, down)
	setAfterReview(r, []string{target})
	put(t, filepath.Join(r.checkout(tracker.KindPart).Dir(&i), "Makefile"), target+":\n\ttrue\n")

	return r, i
}

func TestHoldForFeatureMake(t *testing.T) {
	t.Parallel()

	down := true
	r, i := makePartWithTarget(t, &down, "e2e")
	mk := &flow.Decision{Kind: flow.Make, Step: tracker.StepMake}

	if r.HoldForFeature(&i, mk) != stubRole(features.RoleRuntime) {
		t.Fatal("a make step with an e2e target is not held with docker not ready")
	}

	if !r.NeedsDocker(&i, tracker.StepMake) {
		t.Error("a make target named e2e does not need docker")
	}

	down = false

	if r.HoldForFeature(&i, mk) != "" {
		t.Error("a make step is held with docker ready")
	}

	down = true

	setAfterReview(r, []string{"other"})

	if r.HoldForFeature(&i, mk) != "" || r.NeedsDocker(&i, tracker.StepMake) {
		t.Error("a make step with no target in the Makefile needs docker")
	}

	setAfterReview(r, []string{"e2e"})
	stub(r).dockerWaits = func(string) bool { return false }

	if r.HoldForFeature(&i, mk) != "" {
		t.Error("a repo in without is held for a make step")
	}

	stub(r).dockerWaits = nil
	stub(r).usesDocker = func(string, string) bool { return false }

	if r.HoldForFeature(&i, &flow.Decision{Kind: flow.Launch, Step: tracker.StepCode}) != "" {
		t.Error("a code step on a worktree with no docker is held")
	}

	if r.HoldForFeature(&i, &flow.Decision{Kind: flow.Ship, Step: tracker.StepShip}) != "" {
		t.Error("a ship move is held")
	}
}

func TestReleaseFeatureWaiters(t *testing.T) {
	t.Parallel()

	down := true
	r, i := makePartWithTarget(t, &down, "e2e")
	ctx := t.Context()

	noErr(t, r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting, dockerHold()))
	stub(r).usesDocker = func(string, string) bool { return false }
	r.ReleaseFeatures(ctx)
	r.flights.Wait()

	if got := stateOf(t, r, i.ID); got != tracker.StateWaiting {
		t.Fatalf("a held make step is %s with docker not ready, want waiting", got)
	}

	stub(r).dockerWaits = func(string) bool { return false }
	r.ReleaseFeatures(ctx)
	r.flights.Wait()

	if got := stateOf(t, r, i.ID); got != tracker.StateWorking {
		t.Fatalf("a part whose repo does not wait for docker is %s, want working", got)
	}

	stub(r).dockerWaits = nil

	noErr(t, r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting, dockerHold()))

	down = false

	r.ReleaseFeatures(ctx)
	r.flights.Wait()

	if got := stateOf(t, r, i.ID); got != tracker.StateWorking {
		t.Errorf("a held make step is %s with docker ready, want working", got)
	}
}

func TestReleaseDeferredParts(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := filePart(t, r, "api", tracker.SizeS)
	dep := filePart(t, r, "web", tracker.SizeS)

	release := func(ref string) tracker.State {
		t.Helper()

		noErr(t, r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting,
			tracker.Waiting{Reason: tracker.WaitDeferred, Ref: ref}))
		r.ReleaseDeferred(ctx)
		r.flights.Wait()

		return stateOf(t, r, i.ID)
	}

	open := fmt.Sprintf("#%d", dep.ID)
	for _, ref := range []string{"", open} {
		if got := release(ref); got != tracker.StateWaiting {
			t.Fatalf("ref %q: %s, want waiting", ref, got)
		}
	}

	noErr(t, r.t.SetState(ctx, dep.ID, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	for _, ref := range []string{open, "DEMO-404"} {
		if got := release(ref); got != tracker.StateWorking {
			t.Errorf("ref %q: %s, want working", ref, got)
		}

		noErr(t, r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitDeferred}))
	}
}

// makeRoute is a part whose code and checks ran with docker up and whose next move is make; ran collects the targets made.
func makeRoute(t *testing.T, down *bool, withTarget bool) (r *Runner, tells *[]string, i tracker.Item, ran *[]string) {
	t.Helper()

	r, f, tells, i := dockerPart(t, down)
	setAfterReview(r, []string{"e2e"})

	if withTarget {
		put(t, filepath.Join(r.checkout(tracker.KindPart).Dir(&i), "Makefile"), "e2e:\n\ttrue\n")
	}

	got, err := r.t.Get(t.Context(), i.ID)
	noErr(t, err)

	got.Shape.Make, got.Shape.Review = true, tracker.ReviewNone
	noErr(t, r.t.SetShape(t.Context(), i.ID, &got.Shape))

	f.answers[tracker.RoleEditor] = ans(tracker.ResDone, &tracker.Output{Subject: "Add x", Report: "drafted", Description: "- adds x"})

	ran = new([]string)
	r.MakeRun = func(_ context.Context, _, target string, _ int64, _ io.Writer) error {
		*ran = append(*ran, target)

		return nil
	}

	*down = false

	ticks(t, r, 2)

	if !slices.Equal(f.ran, []string{tracker.RoleCoder}) || !checksRan(t, r, i.ID) || len(*ran) != 0 {
		t.Fatalf("ran %v, made %v, want code and checks and no target yet", f.ran, *ran)
	}

	return r, tells, i, ran
}

// wantMakeHold wants no target made while docker is not ready and the part waiting for it, then made once it is.
func wantMakeHold(t *testing.T, r *Runner, down *bool, id int64, tells, ran *[]string) {
	t.Helper()

	*down = true

	ticks(t, r, 3)

	if len(*ran) != 0 {
		t.Fatalf("made %v with docker down", *ran)
	}

	wantHold(t, r, id, tells, 2, dockerHold())

	*down = false

	ticks(t, r, 2)

	if !slices.Equal(*ran, []string{"e2e"}) || stateOf(t, r, id) == tracker.StateWaiting {
		t.Errorf("made %v, state %s, want e2e made with no tap once docker is up", *ran, stateOf(t, r, id))
	}
}

func TestAdvanceHoldsMakeWhenDockerNotReady(t *testing.T) {
	t.Parallel()

	down := false
	r, tells, i, ran := makeRoute(t, &down, true)

	wantMakeHold(t, r, &down, i.ID, tells, ran)
}

func TestMakeWithoutTargetDropsStep(t *testing.T) {
	t.Parallel()

	for _, isDown := range []bool{false, true} {
		down := false
		r, _, i, ran := makeRoute(t, &down, false)

		down = isDown

		ticks(t, r, 1)

		got, err := r.t.Get(t.Context(), i.ID)
		noErr(t, err)

		if got.Shape.Make || got.State == tracker.StateWaiting || len(*ran) != 0 {
			t.Errorf("docker down %v: make %v, state %s, made %v, want the step dropped and no hold", isDown, got.Shape.Make, got.State, *ran)
		}
	}
}

// endRound records a finished step of the issue.
func endRound(tb testing.TB, r *Runner, id int64, step, role, result, tree string, out *tracker.Output) {
	tb.Helper()

	st, err := r.t.StartStep(tb.Context(), id, step, role, tracker.Tier{})
	noErr(tb, err)

	base, err := r.laneBase(tb.Context(), r.Worktree(id))
	noErr(tb, err)

	_, err = r.t.EndStep(tb.Context(), st.ID, &tracker.End{Result: result, Output: *out, Tree: tree, Base: base})
	noErr(tb, err)
}

var blocked = tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Path: "docs/a.md", Line: 1, Text: "nil deref"}}}

// reviewedLane is an issue in work whose code, passed checks and `rounds` review rounds with a blocker ended on the lane's tree.
func reviewedLane(t *testing.T, r *Runner, rounds int) int64 {
	t.Helper()

	id := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n")

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	for range rounds {
		endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Fix docs typo"})
		endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
		endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings, tree, &blocked)
	}

	return id
}

// launchedFor are the roles launched for the issue.
func launchedFor(f *fakeSessions, id int64) []string {
	var out []string

	for k := range f.launched {
		if n, ok := tracker.ParseStepSession(f.launched[k].Name); ok && n.Item == id {
			out = append(out, n.Role)
		}
	}

	return out
}

func asksOf(t *testing.T, r *Runner, id int64) []tracker.Ask {
	t.Helper()

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	return asks
}

func TestStewardAcceptLandAskNamesSteward(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)

	declineChildren(f)

	id := reviewedLane(t, r, 1)

	noErr(t, r.Accept(t.Context(), id, tracker.RoleSteward, "heap capture left for later", 0))
	ticks(t, r, 1)

	asks := asksOf(t, r, id)
	if len(asks) != 1 {
		t.Fatalf("asks %+v, want the Land question", asks)
	}

	mustContain(t, "the Land question", asks[0].Question, engine.ReasonTexts()[flow.ReasonAccepted], "steward: heap capture left for later")
}

func TestAcceptEndToEnd(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	id := reviewedLane(t, r, 1)

	noErr(t, r.Accept(ctx, id, tracker.AuthorUser, "", 0))
	ticks(t, r, 1)

	if got := launchedFor(f, id); len(got) != 0 {
		t.Fatalf("launches after an accept with passed checks: %v", got)
	}

	asks := asksOf(t, r, id)
	if len(asks) != 1 {
		t.Fatalf("asks %+v, want the Land question", asks)
	}

	mustContain(t, "the Land question", asks[0].Question, engine.ReasonTexts()[flow.ReasonAccepted])

	kids := childrenOf(t, r, id)
	if len(kids) != 1 || !strings.Contains(kids[0].Body, "blocker: docs/a.md:1 — nil deref") || kids[0].Origin != tracker.OriginSteward {
		t.Fatalf("the child of the accept: %+v", kids)
	}

	_, err := r.t.Answer(ctx, asks[0].ID, "Land", "")
	noErr(t, err)

	ticks(t, r, 2)

	if got := launchedFor(f, id); len(got) != 0 {
		t.Fatalf("launches on the way to the land: %v", got)
	}

	checkAcceptedLand(t, r, root, id)
}

// checkAcceptedLand says the accepted issue landed on main without repeating its accepted findings as Left as is.
func checkAcceptedLand(t *testing.T, r *Runner, root string, id int64) {
	t.Helper()

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateDone || i.SHA == "" {
		t.Fatalf("issue %+v %v", i, err)
	}

	if got := git(t, root, "show", "main:docs/a.md"); got != "b" {
		t.Fatalf("main docs %q", got)
	}

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	for _, c := range cs {
		if c.Kind == tracker.CmtLeftAsIs {
			t.Errorf("the accepted findings repeat at the land: %q", c.Body)
		}
	}
}

func TestAcceptedTreeChecks(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	runs := countChecks(r)

	same := reviewedLane(t, r, 1)
	put(t, filepath.Join(root, "docs", "b.md"), "x\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main moves")
	noErr(t, r.refresh(ctx, same))
	noErr(t, r.Accept(ctx, same, tracker.AuthorUser, "", 0))
	ticks(t, r, 1)

	if got := runs[r.Worktree(same)]; got != 0 || len(asksOf(t, r, same)) != 1 {
		t.Fatalf("a rebase keeping the tree id: checks ran %d, asks %d; want only the Land question", got, len(asksOf(t, r, same)))
	}

	changed := reviewedLane(t, r, 1)
	noErr(t, r.Accept(ctx, changed, tracker.AuthorUser, "", 0))
	put(t, filepath.Join(r.Worktree(changed), "docs", "a.md"), "c\n")

	ticks(t, r, 1)

	if got := runs[r.Worktree(changed)]; got != 1 || len(asksOf(t, r, changed)) != 0 {
		t.Fatalf("a changed tree: checks ran %d, asks %d; want only the checks", got, len(asksOf(t, r, changed)))
	}

	ticks(t, r, 2)

	if got := runs[r.Worktree(changed)]; got != 1 || len(asksOf(t, r, changed)) != 1 {
		t.Fatalf("after the checks: checks ran %d, asks %d; want the Land question", got, len(asksOf(t, r, changed)))
	}
}

// countChecks makes every check command pass and counts the commands run per worktree.
func countChecks(r *Runner) map[string]int {
	var mu sync.Mutex

	runs := map[string]int{}

	r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		mu.Lock()
		defer mu.Unlock()

		if k := slices.Index(argv, "-C"); k >= 0 {
			runs[argv[k+1]]++
		}

		return 0, nil
	}

	return runs
}

func TestAcceptOfAUserStoppedIssue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	id := reviewedLane(t, r, 1)
	before, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.AuthorUser, tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "review stopped by the user"}))

	noErr(t, r.Accept(ctx, id, tracker.AuthorUser, "", 0))

	after, err := r.t.Get(ctx, id)
	noErr(t, err)

	if after.State != tracker.StateWorking || after.Attempt != before.Attempt {
		t.Fatalf("state %s attempt %d, was attempt %d", after.State, after.Attempt, before.Attempt)
	}

	ticks(t, r, 1)

	if got := launchedFor(f, id); len(got) != 0 || len(asksOf(t, r, id)) != 1 {
		t.Fatalf("launched %v, asks %d; want the Land question", got, len(asksOf(t, r, id)))
	}
}

func TestAcceptRefusals(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	bare := takeLane(t, r)
	if err := r.Accept(ctx, bare, tracker.AuthorUser, "", 0); !errors.Is(err, errNoCodeRound) {
		t.Errorf("an issue with no finished code round: %v", err)
	}

	id := reviewedLane(t, r, 1)
	st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	if err = r.Accept(ctx, id, tracker.RoleSteward, "fine", 0); !errors.Is(err, errStepRunning) {
		t.Errorf("the steward's accept while the coder runs: %v", err)
	}

	if a, aerr := r.t.Accepted(ctx, id); aerr != nil || a != nil {
		t.Errorf("a refused accept recorded %+v %v", a, aerr)
	}

	declineChildren(f)
	noErr(t, r.Accept(ctx, id, tracker.AuthorUser, "", 0))

	if !slices.Contains(f.stops, SessionName(&st)) {
		t.Errorf("the user's accept left the coder running: %v", f.stops)
	}
}

func TestAcceptWithBusySlots(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	busy := takeLane(t, r)
	_, err := r.t.StartStep(ctx, busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = 1

	id := reviewedLane(t, r, 1)
	noErr(t, r.Accept(ctx, id, tracker.AuthorUser, "", 0))
	ticks(t, r, 1)

	if got := launchedFor(f, id); len(got) != 0 || len(asksOf(t, r, id)) != 1 {
		t.Fatalf("with every slot busy: launched %v, asks %d; want the Land question", got, len(asksOf(t, r, id)))
	}
}

func TestAheadOfQueue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	runs := countChecks(r)
	r.Running().Slots[tracker.KindIssue] = 1

	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	stub(r).aliveFn = func(*session.Session) bool { return true }

	earlier := takenIssue(t, r)
	accepted := reviewedLane(t, r, 1)
	noErr(t, r.Accept(ctx, accepted, tracker.AuthorUser, "", 0))
	put(t, filepath.Join(r.Worktree(accepted), "docs", "a.md"), "c\n")

	ticks(t, r, 1)

	if got := launchedFor(f, earlier); !slices.Contains(got, tracker.RoleCoder) || runs[r.Worktree(accepted)] != 0 {
		t.Fatalf("launched %v for the earlier take #%d, %d checks of the accepted #%d; want the slot to the earlier take",
			got, earlier, runs[r.Worktree(accepted)], accepted)
	}
}

// A tick whose context expired keeps the id order and makes no Ahead query, so it records no runner-tick error.
func TestAheadFirstSkipsExpiredCtx(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var errs int

	stub(r).errSink = func(context.Context, string, int64, string, string, ...any) { errs++ }

	older, resumed := takeLane(t, r), takeLane(t, r)

	noErr(t, r.t.SetState(t.Context(), resumed, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(t.Context(), resumed, tracker.AuthorUser, tracker.StateGroomed, tracker.Waiting{}))

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	list := []tracker.Item{{ID: older, Kind: tracker.KindIssue}, {ID: resumed, Kind: tracker.KindIssue}}

	got, resumedIDs := r.aheadFirst(ctx, list)

	if got[0].ID != older || got[1].ID != resumed || resumedIDs != nil || errs != 0 {
		t.Errorf("aheadFirst: order %v, resumed %v, errors %d; want id order, no resumed, no error", got, resumedIDs, errs)
	}
}

func TestResumedIssueIsTakenFirst(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	r.Running().Slots[tracker.KindIssue] = 1

	older := groomedIssue(t, r)
	resumed := groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, older, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, older, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateGroomed, tracker.Waiting{}))

	ticks(t, r, 1)

	wantState(t, r, resumed, tracker.StateWorking)
	wantState(t, r, older, tracker.StateGroomed)
}

func TestResumedHoldsTheQueue(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 2 // a slot for the queued one beside the resumed one

	resumed := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, resumed)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))
	comment(t, r, resumed, tracker.AuthorUser, "wait for me", 0)

	queued := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	stub(r).leaderBusy = func(context.Context, string) bool { return true }
	ticks(t, r, 1)

	wantState(t, r, queued, tracker.StateGroomed)

	stub(r).leaderBusy = func(context.Context, string) bool { return false }
	ticks(t, r, 1)

	wantState(t, r, queued, tracker.StateWorking)
}

// slowLane blocks each worktree add of r until release is closed; started gets its branch.
func slowLane(r *Runner) (started chan string, release chan struct{}) {
	started, release = make(chan string, 4), make(chan struct{})
	add := r.addLane
	r.addLane = func(ctx context.Context, repoDir, dir string, k checkout.Kind, branch, start string) error {
		started <- branch

		<-release

		return add(ctx, repoDir, dir, k, branch, start)
	}

	return started, release
}

func TestIssueTakeOffLock(t *testing.T) {
	t.Parallel()

	r, _, ids := groomedRunner(t, 2)
	r.Running().Slots[tracker.KindIssue] = 1
	started, release := slowLane(r)

	r.Tick(hostCtx(t, r))
	<-started
	r.Tick(hostCtx(t, r))

	if len(started) != 0 {
		t.Errorf("%d more worktree adds while the one slot is being taken", len(started))
	}

	close(release)
	r.flights.Wait()

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
		t.Errorf("working %v, want #%d alone", got, ids[0])
	}

	list, err := r.t.List(t.Context(), openItems())
	noErr(t, err)

	r.mu.Lock()
	defer r.mu.Unlock()

	if p := r.slotHolders(t.Context(), list); !p.holds(ids[0]) {
		t.Errorf("slot holders %v, want #%d", p.ids, ids[0])
	}
}

func TestIssueTakeDroppedMidway(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		from, to tracker.State
		was, now tracker.Waiting
		kept     bool
	}{
		"closed": {from: tracker.StateGroomed, to: tracker.StateWontfix},
		"waits for another reason": {
			from: tracker.StateWaiting, to: tracker.StateWaiting, kept: true,
			was: tracker.Waiting{Reason: tracker.WaitSlot}, now: tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, ids := groomedRunner(t, 1)
			ctx, id := t.Context(), ids[0]

			if tc.from != tracker.StateGroomed {
				noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tc.from, tc.was))
			}

			started, release := slowLane(r)

			r.Tick(hostCtx(t, r))
			<-started
			noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tc.to, tc.now))
			close(release)
			r.flights.Wait()

			wantState(t, r, id, tc.to)

			if _, err := os.Stat(r.Worktree(id)); (err == nil) != tc.kept {
				t.Errorf("worktree kept %t, want %t", err == nil, tc.kept)
			}
		})
	}
}

func TestResumeTakesOffLock(t *testing.T) {
	t.Parallel()

	r, _, ids := groomedRunner(t, 1)
	ctx, id := t.Context(), ids[0]
	started, release := slowLane(r)

	noErr(t, r.t.SetState(ctx, id, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.Resume(ctx, id))
	<-started
	r.Tick(hostCtx(t, r))
	close(release)
	r.flights.Wait()

	wantState(t, r, id, tracker.StateWorking)

	if !r.unseated[id] {
		t.Error("the resumed issue holds a slot before a step")
	}
}

func TestCapAsksTheUserAndAcceptReachesTheQuestion(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	id := reviewedLane(t, r, flow.DefaultLimits().RoundsUser)
	ticks(t, r, 1)

	asks := asksOf(t, r, id)
	if len(asks) != 1 {
		t.Fatalf("asks %+v, want the cap question", asks)
	}

	mustContain(t, "the cap question", asks[0].Question, "review reached 6 rounds", "Continue", "Skip to Land", "Blockers still standing", "nil deref")

	_, err := r.t.Answer(ctx, asks[0].ID, "Skip to Land", "")
	noErr(t, err)

	ticks(t, r, 2)

	asks = asksOf(t, r, id)
	if len(asks) != 2 || asks[1].Answered != 0 || len(launchedFor(f, id)) != 0 || len(childrenOf(t, r, id)) != 1 {
		t.Fatalf("after Accept: %d asks, launched %v, children %d; want the Land question at once", len(asks), launchedFor(f, id),
			len(childrenOf(t, r, id)))
	}

	mustContain(t, "the Land question", asks[1].Question, engine.ReasonTexts()[flow.ReasonAccepted])
}

// groomedRunner is a runner with n groomed issues.
func groomedRunner(t *testing.T, n int) (r *Runner, f *fakeSessions, ids []int64) {
	t.Helper()

	r, f, _ = newRunner(t)

	for range n {
		ids = append(ids, groomedIssue(t, r))
	}

	return r, f, ids
}

func groomedIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "groomed"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groomed("docs/b.md").Groom))

	return id
}

// workingIDs are the ids of the working issues among ids.
func workingIDs(t *testing.T, r *Runner, ids []int64) []int64 {
	t.Helper()

	var out []int64

	for _, id := range ids {
		if stateOf(t, r, id) == tracker.StateWorking {
			out = append(out, id)
		}
	}

	return out
}

func TestIntakeTakesLowestID(t *testing.T) {
	t.Parallel()

	r, _, ids := groomedRunner(t, 3)

	ticks(t, r, 1)

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
		t.Fatalf("working %v: want #%d", got, ids[0])
	}
}

// settleGroom ends the open groom step with the answer a, as claude's result line.
func settleGroom(t *testing.T, r *Runner, f *fakeSessions, st *tracker.Step, a *answer) {
	t.Helper()

	r.settle(t.Context(), false)

	out, err := json.Marshal(a)
	noErr(t, err)

	line, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(out)})
	noErr(t, err)

	put(t, r.stepLog(st), string(line)+"\n")

	f.rows = stepRow(st, session.StateEnded, 0, time.Now())

	r.settle(t.Context(), false)
}

var (
	errNoAskOff = errors.New("the instruction does not allow asking to turn it off")
	errLocked   = errors.New("database is locked")
)

// asked is an ask a step's callback received, with the agent and the item it came from.
type asked struct {
	agent string
	kind  tracker.Kind
	ask   tracker.AskOff
}

func TestStepAskOffReachesConfig(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	var got []asked

	stub(r).askOff = func(_ context.Context, agent string, i *tracker.Item, a *tracker.AskOff) error {
		got = append(got, asked{agent, i.Kind, *a})

		return nil
	}

	out := groomed("docs/a.md")
	out.AskOff = []tracker.AskOff{{Instruction: 4, Reason: "groomed first"}, {Instruction: 5, Reason: "second", Repo: "r"}}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	want := []asked{{tracker.RoleLead, tracker.KindIssue, out.AskOff[0]}, {tracker.RoleLead, tracker.KindIssue, out.AskOff[1]}}
	if !slices.Equal(got, want) || onlyStep(t, r, st.Item).Result != tracker.ResGroomed {
		t.Fatalf("asked %+v, want %+v", got, want)
	}
}

func TestStepNotesReachLeader(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	type sent struct{ to, text string }

	var got []sent

	stub(r).tell = func(_ context.Context, to, text string, _ bus.Topic) { got = append(got, sent{to, text}) }

	out := groomed("docs/a.md")
	out.Notes = []tracker.Note{{Kind: "bug", Text: "reran the checks"}}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	if len(got) != 1 || got[0].to != tracker.RoleSteward ||
		!strings.Contains(got[0].text, "patrol note bug: reran the checks") ||
		!strings.Contains(got[0].text, fmt.Sprintf("#%d", st.Item)) {
		t.Fatalf("told %+v", got)
	}

	part, review := filePart(t, r, "notes", "S").ID, fileReview(t, r, 1, "abc")

	for _, c := range []struct {
		item int64
		step string
		want string
	}{
		{part, tracker.StepCode, tracker.RoleForeman},
		{review, tracker.StepReview, tracker.RoleInspector},
	} {
		got = nil

		r.TellNotes(t.Context(), &tracker.Step{Item: c.item, Step: c.step, Role: tracker.RoleCoder}, out.Notes)

		if len(got) != 1 || got[0].to != c.want || !strings.Contains(got[0].text, fmt.Sprintf("#%d", c.item)) {
			t.Errorf("%s: told %+v, want %s", c.step, got, c.want)
		}
	}

	got = nil

	r.TellNotes(t.Context(), &st, nil)

	if len(got) != 0 {
		t.Errorf("empty notes told %+v", got)
	}

	stub(r).tell = nil
	r.TellNotes(t.Context(), &st, out.Notes)
}

// askOffSettled settles a groom whose ask-off the callback answers with err; it returns the warnings and the error keys.
func askOffSettled(t *testing.T, err error) (warned, errored []string) {
	t.Helper()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	stub(r).warnSink = func(key string, item int64, _, format string, args ...any) {
		warned = append(warned, fmt.Sprintf("%s %d "+format, append([]any{key, item}, args...)...))
	}
	stub(r).errSink = func(_ context.Context, key string, _ int64, _, _ string, _ ...any) { errored = append(errored, key) }
	stub(r).askOff = func(context.Context, string, *tracker.Item, *tracker.AskOff) error { return err }

	out := groomed("docs/a.md")
	out.AskOff = []tracker.AskOff{{Instruction: 4, Reason: "did"}}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResGroomed || got.Output.Groom == nil || len(got.Output.AskOff) != 1 {
		t.Fatalf("step %+v, want the groom kept", got)
	}

	return warned, errored
}

func TestStepAskOffRefusedKeepsResult(t *testing.T) {
	t.Parallel()

	warned, errored := askOffSettled(t, RefusedAskOff(errNoAskOff))

	if len(warned) != 1 || !strings.HasPrefix(warned[0], "runner-ask-off ") || len(errored) != 0 ||
		!strings.Contains(warned[0], "patrol refused only the ask-off of instruction #4, the step result is kept: "+errNoAskOff.Error()) {
		t.Errorf("warned %q, errored %q, want one warning under runner-ask-off", warned, errored)
	}
}

func TestStepAskOffOtherErrorStaysAnError(t *testing.T) {
	t.Parallel()

	warned, errored := askOffSettled(t, errLocked)

	if len(warned) != 0 || !slices.Equal(errored, []string{"runner-step"}) {
		t.Errorf("warned %q, errored %q, want one error under runner-step", warned, errored)
	}
}

func TestStepLostAnswerAsksNothing(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	calls := 0
	stub(r).askOff = func(context.Context, string, *tracker.Item, *tracker.AskOff) error {
		calls++

		return nil
	}

	out := &tracker.Output{AskOff: []tracker.AskOff{{Instruction: 4, Reason: "did"}}}
	settleGroom(t, r, f, &st, &answer{Result: "bogus", Output: *out})

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResLost || calls != 0 {
		t.Fatalf("step %q, %d asks: a lost answer asks nothing", got.Result, calls)
	}
}

var errKongKey = errors.New(`expected "<key>"`)

func TestStepAsksRefusedLoseStep(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	filed := 0
	stub(r).fileStepAsk = func(context.Context, int64, int64, *tracker.StepAsk) (int64, error) {
		filed++

		return int64(filed), nil
	}
	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error { return errKongKey }

	out := groomed("docs/a.md")
	out.Groom.StepAsks = []tracker.StepAsk{{Text: "look", Command: "scripts/patrol task show", Bind: tracker.BindAfterLand}}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResLost || !strings.Contains(got.Output.Report, `step asks refused`) ||
		!strings.Contains(got.Output.Report, errKongKey.Error()) || filed != 0 {
		t.Fatalf("step %q %q, %d filed", got.Result, got.Output.Report, filed)
	}

	if docs, err := r.t.Docs(t.Context(), st.Item, tracker.DocGroom); err != nil || len(docs) != 0 {
		t.Fatalf("groom docs %v %v, want none", docs, err)
	}

	plan := &tracker.End{Result: tracker.ResPlan, Output: tracker.Output{StepAsks: out.Groom.StepAsks}}

	err := r.checkStepAsks(t.Context(), &tracker.Step{Item: st.Item, Step: tracker.StepPlan}, plan)
	if !errors.Is(err, errKongKey) {
		t.Fatalf("plan step asks: %v, want %v", err, errKongKey)
	}
}

func TestStepQuestionRule(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	tells := told(r)

	out := groomed("docs/a.md")
	out.Groom.Asks = []string{"Запусти scripts/patrol cmux get tree и пришли вывод."}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResGroomed {
		t.Fatalf("groom with a command in asks: step %q %q, want groomed", got.Result, got.Output.Report)
	}

	if docs, err := r.t.Docs(t.Context(), st.Item, tracker.DocGroom); err != nil || len(docs) != 1 {
		t.Fatalf("groom docs %v %v, want the groom kept", docs, err)
	}

	if n := toldCount(tells, "scripts/patrol cmux get tree"); n != 1 || len(*tells) != 1 {
		t.Fatalf("tells %q, want one note with the refusal", *tells)
	}

	testStepAskTextRefused(t)

	fenced := "Запусти:\n\n```nu\ncd /repo\nscripts/patrol cmux get tree\n```"

	for name, c := range map[string]struct {
		end tracker.End
		ok  bool
	}{
		"a question with inline SQL": {tracker.End{Result: tracker.ResQuestion, Output: tracker.Output{
			Report: "Удалить строки? DELETE FROM item WHERE id = 3"}}, false},
		"an unsure wontfix with an inline command": {tracker.End{Result: tracker.ResWontfix, Output: tracker.Output{
			Report: "Сначала исследуй:\n\nscripts/patrol issue show 12", Unsure: true}}, false},
		"a sure wontfix with an inline command": {tracker.End{Result: tracker.ResWontfix, Output: tracker.Output{
			Report: "Уже сделано: `scripts/patrol issue show 12`"}}, true},
		"an unsure wontfix of another issue in the batch": {tracker.End{Result: tracker.ResAccept, Output: tracker.Output{
			Report: "x", Others: []tracker.Triaged{{Issue: 12, Result: tracker.ResWontfix, Unsure: true,
				Report: "Запусти:\n\nscripts/patrol issue show 12"}}}}, false},
		"a sure wontfix of another issue in the batch": {tracker.End{Result: tracker.ResAccept, Output: tracker.Output{
			Report: "x", Others: []tracker.Triaged{{Issue: 12, Result: tracker.ResWontfix,
				Report: "Запусти `scripts/patrol issue show 12`"}}}}, true},
		"a user action with its command in text": {tracker.End{Result: tracker.ResBlocked, Output: tracker.Output{
			Report: "x", UserAction: &tracker.UserAction{Text: "Запусти:\n\nmake -C /repo ui-gen"}}}, false},
		"a user action with its command in its field": {tracker.End{Result: tracker.ResBlocked, Output: tracker.Output{
			Report: "x", UserAction: &tracker.UserAction{Text: "Обнови типы", Command: "make ui-gen", Dir: "/repo"}}}, true},
		"a question with a shell block starting with cd": {tracker.End{Result: tracker.ResQuestion, Output: tracker.Output{
			Report: fenced}}, true},
		"a question naming a command in a span": {tracker.End{Result: tracker.ResQuestion, Output: tracker.Output{
			Report: "Шаг звал `glab api --paginate`, оставить так?"}}, true},
	} {
		if err := engine.CheckQuestions(&c.end); (err == nil) != c.ok || err != nil && !errors.Is(err, contract.ErrCommandText) {
			t.Errorf("%s: %v, want ok %v", name, err, c.ok)
		}
	}
}

// testStepAskTextRefused: a groom's before:code step ask refused only for its text loses the step and files nothing.
func testStepAskTextRefused(t *testing.T) {
	t.Helper()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	store := &stepAskStore{}
	stub(r).fileStepAsk = store.file
	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error {
		return fmt.Errorf("areas: %w: cmux get", contract.ErrCommandText)
	}

	out := groomed("docs/a.md")
	out.Groom.StepAsks = []tracker.StepAsk{{Text: "Запусти:\n\nscripts/patrol cmux get tree", Bind: "before:code"}}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResLost || len(store.open) != 0 {
		t.Fatalf("step %q, asks filed %+v, want lost and no ask", got.Result, store.open)
	}

	if rep := got.Output.Report; !strings.Contains(rep, "step asks refused") || !strings.Contains(rep, contract.ErrCommandText.Error()) {
		t.Fatalf("report %q, want the refusal", rep)
	}
}

func TestAskQuestionRule(t *testing.T) {
	t.Parallel()

	r, _, st := openGroom(t)
	text := "Запусти и ответь:\n\nscripts/patrol cmux get tree"

	if err := r.AskQuestion(t.Context(), st.Item, text, nil, false); !errors.Is(err, contract.ErrCommandText) {
		t.Fatalf("AskQuestion with an inline command: %v, want refused", err)
	}

	if err := r.AskQuestion(t.Context(), st.Item, text, nil, true); errors.Is(err, contract.ErrCommandText) {
		t.Fatalf("AskQuestion as is: %v, want the text asked", err)
	}
}

func TestStepAsksValidFiled(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	store := &stepAskStore{}
	stub(r).fileStepAsk = store.file
	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error { return nil }

	out := groomed("docs/a.md")
	out.Groom.StepAsks = []tracker.StepAsk{
		{Text: "same", Bind: "before:code"},
		{Text: "same", Bind: "before:code"},
		{Text: "other", Bind: tracker.BindAfterLand},
	}
	settleGroom(t, r, f, &st, &answer{Result: tracker.ResGroomed, Output: *out})

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResGroomed || len(store.open) != 2 {
		t.Fatalf("step %q, %d asks filed, want groomed and 2", got.Result, len(store.open))
	}
}

func TestLostPromptNamesRefusal(t *testing.T) {
	t.Parallel()

	lost := tracker.Step{ID: 1, Step: tracker.StepGroom, Attempt: 0, Ended: 5, Result: tracker.ResLost, Output: tracker.Output{Report: "boom"}}
	groomedStep := tracker.Step{ID: 2, Step: tracker.StepGroom, Ended: 6, Result: tracker.ResGroomed}
	now := &tracker.Step{ID: 3, Step: tracker.StepGroom}
	other := lost
	other.Attempt = 1

	if got := lostPrompt([]tracker.Step{lost}, now); !strings.Contains(got, "boom") {
		t.Errorf("after a lost round: %q, want its report", got)
	}

	for name, steps := range map[string][]tracker.Step{
		"after a groomed round": {lost, groomedStep},
		"another attempt":       {other},
		"no round":              nil,
	} {
		if got := lostPrompt(steps, now); got != "" {
			t.Errorf("%s: %q, want none", name, got)
		}
	}
}

func TestLostMockupDesignPrompt(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	for step, report := range map[string]string{tracker.StepMockup: "mockup boom", tracker.StepDesign: "design boom"} {
		lost, err := r.t.StartStep(ctx, id, step, tracker.RoleDesigner, tracker.Tier{})
		noErr(t, err)

		_, err = r.t.EndStep(ctx, lost.ID, &tracker.End{Result: tracker.ResLost, Output: tracker.Output{Report: report}})
		noErr(t, err)

		next, err := r.t.StartStep(ctx, id, step, tracker.RoleDesigner, tracker.Tier{})
		noErr(t, err)

		prompt, err := r.prompt(ctx, &next, &tracker.Item{ID: id, Kind: tracker.KindIssue}, "")
		noErr(t, err)
		mustContain(t, step+" prompt", prompt, report)
	}
}

// pageRoot commits ui/package.json and its lock to root and gives root an installed, fresh ui/node_modules.
func pageRoot(t *testing.T, root string) {
	t.Helper()

	put(t, filepath.Join(root, "ui", "package.json"), "{}\n")
	put(t, filepath.Join(root, "ui", "package-lock.json"), "{}\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "page")

	installModules(t, filepath.Join(root, "ui"))
}

// installModules writes a vite stub and an installed lock newer than the lock under ui.
func installModules(t *testing.T, ui string) {
	t.Helper()

	put(t, filepath.Join(ui, "node_modules", ".bin", "vite"), "")
	put(t, filepath.Join(ui, "node_modules", ".package-lock.json"), "{}\n")

	later := time.Now().Add(time.Minute)
	noErr(t, os.Chtimes(filepath.Join(ui, "node_modules", ".package-lock.json"), later, later))
}

func countNPMCI(r *Runner) *int {
	n := new(int)
	stub(r).npmCI = func(context.Context, string) error {
		*n++

		return nil
	}

	return n
}

func TestCreateWorktreeClonesModulesWithoutUIFiles(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)

	installs := countNPMCI(r)

	noErr(t, r.createWorktree(t.Context(), &tracker.Item{ID: 7, Files: []string{"app/a.go"}}))
	r.flights.Wait()

	if _, err := os.Stat(filepath.Join(r.Worktree(7), "ui", "node_modules", ".bin", "vite")); err != nil {
		t.Fatalf("modules not cloned: %v", err)
	}

	if *installs != 0 {
		t.Fatalf("npm ci ran %d times for a fresh clone", *installs)
	}
}

func TestLaneModulesClonedBeforeStep(t *testing.T) {
	t.Parallel()

	for _, step := range []string{tracker.StepCode, tracker.StepChecks} {
		r, f, root := newRunner(t)
		ctx := t.Context()

		put(t, filepath.Join(root, "ui", "package.json"), "{}\n")
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "page")

		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
		noErr(t, err)
		i, err := r.t.Get(ctx, id)
		noErr(t, err)
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
		noErr(t, r.Take(ctx, &i))

		wt := filepath.Join(r.Worktree(id), "ui", "node_modules")
		if _, err = os.Stat(wt); err == nil {
			t.Fatalf("%s: modules appeared without a root's", step)
		}

		installModules(t, filepath.Join(root, "ui"))

		f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Report: "ok"})

		i, err = r.t.Get(ctx, id)
		noErr(t, err)

		if step == tracker.StepChecks {
			noErr(t, r.checkIssue(ctx, &i, "", false))
			r.flights.Wait()
		} else {
			noErr(t, r.start(ctx, &i, &flow.Decision{Kind: flow.Launch, Step: step, Role: tracker.RoleCoder}))
		}

		if _, err = os.Stat(filepath.Join(wt, ".bin", "vite")); err != nil {
			t.Fatalf("%s: modules not cloned before the step: %v", step, err)
		}
	}
}

func TestLaneModulesComeOutsideTheTick(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	put(t, filepath.Join(root, "ui", "package.json"), "{}\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "page")

	release := make(chan struct{})
	stub(r).npmCI = func(_ context.Context, ui string) error {
		<-release
		installModules(t, ui)

		return nil
	}

	noErr(t, r.createWorktree(ctx, &tracker.Item{ID: 7}))

	if !r.modulesPending(ctx, 7) {
		t.Fatal("a lane installing its modules does not hold its step")
	}

	close(release)
	r.flights.Wait()

	if r.modulesPending(ctx, 7) {
		t.Fatal("installed modules still hold the step")
	}
}

func TestCloseCancelsLaneModules(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	put(t, filepath.Join(root, "ui", "package.json"), "{}\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "page")

	stub(r).npmCI = func(run context.Context, _ string) error {
		<-run.Done()

		return run.Err()
	}

	id := takeLane(t, r)
	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	noErr(t, r.CloseItem(ctx, &i, tracker.StateWontfix, ""))
	r.flights.Wait()
	requireCleared(t, r, id)

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if text := r.flagged[id]; text != "" {
		t.Errorf("a canceled module run recorded a problem: %s", text)
	}
}

func TestLaneModulesReinstallsStaleLock(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)

	ctx := t.Context()
	installs := countNPMCI(r)

	noErr(t, r.createWorktree(ctx, &tracker.Item{ID: 7}))
	r.flights.Wait()

	wt := r.Worktree(7)
	noErr(t, r.laneModules(ctx, wt))

	if *installs != 0 {
		t.Fatalf("a fresh lane ran npm ci %d times", *installs)
	}

	lock := filepath.Join(wt, "ui", "package-lock.json")
	put(t, lock, "{\"changed\":true}\n")

	later := time.Now().Add(time.Hour)
	noErr(t, os.Chtimes(lock, later, later))
	noErr(t, r.laneModules(ctx, wt))

	if *installs != 1 {
		t.Fatalf("a lock that differs from the root's ran npm ci %d times", *installs)
	}

	bare := t.TempDir()
	noErr(t, r.laneModules(ctx, bare))

	if *installs != 1 {
		t.Fatalf("a lane without ui/package.json ran npm ci")
	}
}

func TestLaneModulesRefreshesStaleRoot(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)

	rootUI := filepath.Join(root, "ui")
	old := time.Now().Add(-48 * time.Hour)
	noErr(t, os.Chtimes(filepath.Join(rootUI, "node_modules", ".package-lock.json"), old, old))

	var installed []string

	stub(r).npmCI = func(_ context.Context, ui string) error {
		installed = append(installed, ui)
		installModules(t, ui)

		return nil
	}

	for _, id := range []int64{7, 8} {
		wt := r.Worktree(id)
		put(t, filepath.Join(wt, "ui", "package.json"), "{}\n")
		put(t, filepath.Join(wt, "ui", "package-lock.json"), "{}\n")
		noErr(t, r.laneModules(t.Context(), wt))

		if _, err := os.Stat(filepath.Join(wt, "ui", "node_modules", ".bin", "vite")); err != nil {
			t.Fatalf("lane %d has no clone: %v", id, err)
		}
	}

	if !slices.Equal(installed, []string{rootUI}) {
		t.Fatalf("npm ci ran in %v, want once in %s", installed, rootUI)
	}
}

func TestLaneModulesKeepsCloneOfSameLock(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)

	ctx := t.Context()
	installs := countNPMCI(r)

	rootUI := filepath.Join(root, "ui")
	put(t, filepath.Join(rootUI, "node_modules", "dep", "index.js"), "x")

	old := time.Now().Add(-48 * time.Hour)
	noErr(t, os.Chtimes(filepath.Join(rootUI, "node_modules", "dep", "index.js"), old, old))

	// The root's marker is older than the lock a fresh checkout writes.
	marker := filepath.Join(rootUI, "node_modules", ".package-lock.json")
	noErr(t, os.Chtimes(marker, old.Add(time.Hour), old.Add(time.Hour)))
	noErr(t, os.Chtimes(filepath.Join(rootUI, "package-lock.json"), old, old))

	wt := r.Worktree(7)
	put(t, filepath.Join(wt, "ui", "package.json"), "{}\n")
	put(t, filepath.Join(wt, "ui", "package-lock.json"), "{}\n")

	if r.modulesReady(wt) {
		t.Fatal("a lane without modules is ready")
	}

	noErr(t, r.laneModules(ctx, wt))

	laneModules := filepath.Join(wt, "ui", "node_modules")
	if *installs != 0 || !r.modulesReady(wt) {
		t.Fatalf("npm ci ran %d times for the root's lock, ready %t", *installs, r.modulesReady(wt))
	}

	fi, err := os.Stat(filepath.Join(laneModules, "dep", "index.js"))
	noErr(t, err)

	if fi.ModTime().Sub(old).Abs() > time.Second {
		t.Errorf("a cloned file has mtime %v, want the root's %v", fi.ModTime(), old)
	}

	// Only the lock's mtime moved: the stale modules are cloned again, not installed.
	put(t, filepath.Join(laneModules, "stale"), "x")

	later := time.Now().Add(time.Hour)
	noErr(t, os.Chtimes(filepath.Join(wt, "ui", "package-lock.json"), later, later))
	noErr(t, r.laneModules(ctx, wt))

	if _, err = os.Stat(filepath.Join(laneModules, "stale")); err == nil || *installs != 0 {
		t.Errorf("stale modules kept (%v) or npm ci ran %d times", err, *installs)
	}
}

func TestAddSketchAtHead(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)

	ctx := t.Context()
	git(t, root, "commit", "-q", "--allow-empty", "-m", "ahead of main")
	git(t, root, "switch", "-q", "-c", "elsewhere")
	git(t, root, "commit", "-q", "--allow-empty", "-m", "off main")

	wt, err := r.AddSketch(ctx, 12, "")
	noErr(t, err)

	if want := filepath.Join(root, "_work", "issues", "lanes", "s12"); wt != want || SketchDir(r.paths.Work, 12) != want {
		t.Errorf("worktree %q, want %q", wt, want)
	}

	if got, want := git(t, wt, "rev-parse", "HEAD"), git(t, root, "rev-parse", "HEAD"); got != want {
		t.Errorf("sketch at %s, want root's HEAD %s", got, want)
	}

	if got := git(t, wt, "branch", "--show-current"); got != "steward-s12" || got != SketchBranch(12) {
		t.Errorf("sketch branch %q, want steward-s12", got)
	}

	if _, err = os.Stat(filepath.Join(wt, "ui", "node_modules", ".bin", "vite")); err != nil {
		t.Errorf("modules not cloned: %v", err)
	}
}

func TestRemoveSketch(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	_, err := r.AddSketch(ctx, 12, "")
	noErr(t, err)

	dropped := droppedLanes(r)

	noErr(t, r.RemoveSketch(ctx, 12))
	requireDropped(t, *dropped, SketchLane(12))

	if _, err = os.Stat(SketchDir(r.paths.Work, 12)); err == nil {
		t.Error("the sketch worktree stayed")
	}

	if out := git(t, root, "branch", "--list", "steward-s12"); out != "" {
		t.Errorf("the sketch branch stayed: %q", out)
	}

	noErr(t, r.RemoveSketch(ctx, 12))
	noErr(t, r.RemoveSketch(ctx, 99))
}

const sketchRun = 12

// adoptedSketch adopts a sketch of run sketchRun, ui/hero.txt edited, as the lane of a new issue.
func adoptedSketch(t *testing.T) (r *Runner, root string, id int64) {
	t.Helper()

	r, _, root = newRunner(t)
	pageRoot(t, root)
	put(t, filepath.Join(root, ".gitignore"), "node_modules/\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "ignore modules")

	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginArea + "designer", Title: "Hero"})
	noErr(t, err)

	wt, err := r.AddSketch(ctx, sketchRun, "")
	noErr(t, err)

	put(t, filepath.Join(wt, "ui", "hero.txt"), "hero\n")

	runDir := filepath.Join(root, "_work", "team", "designer", "runs", "chat-12")
	put(t, filepath.Join(runDir, "shot.png"), "png")

	outside := filepath.Join(t.TempDir(), "secret.png")
	put(t, outside, "secret")
	noErr(t, os.Symlink(outside, filepath.Join(runDir, "link.png")))

	noErr(t, r.AdoptSketch(ctx, sketchRun, id, runDir, "Hero drawn.\nTwo lines."))

	return r, root, id
}

func TestAdoptSketch(t *testing.T) {
	t.Parallel()

	r, root, id := adoptedSketch(t)
	lane := r.Worktree(id)

	if got := git(t, lane, "branch", "--show-current"); got != Branch(id) {
		t.Errorf("lane branch %q, want %q", got, Branch(id))
	}

	if got := git(t, root, "rev-list", "--count", "main.."+Branch(id)); got != "1" {
		t.Errorf("%s commits over main, want 1", got)
	}

	if got := git(t, lane, "show", "--format=%G?", "--name-only", "HEAD"); got != "N\n\nui/hero.txt" {
		t.Errorf("sketch commit %q, want unsigned with ui/hero.txt only", got)
	}

	if _, err := os.Stat(SketchDir(r.paths.Work, sketchRun)); err == nil {
		t.Error("the sketch worktree stayed")
	}

	if out := git(t, root, "branch", "--list", SketchBranch(sketchRun)); out != "" {
		t.Errorf("the sketch branch stayed: %q", out)
	}

	pending, err := os.ReadDir(r.sketchPendingDir(id))
	noErr(t, err)

	names := make([]string, 0, len(pending))
	for _, e := range pending {
		names = append(names, e.Name())
	}

	if !slices.Equal(names, []string{"report.md", "shot.png"}) {
		t.Errorf("pending files %v, want report.md and shot.png", names)
	}
}

func TestAdoptSketchFailureLeavesNothing(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	_, err := r.AddSketch(ctx, sketchRun, "")
	noErr(t, err)
	put(t, r.sketchPendingDir(7), "a file where the dir goes")

	if err = r.AdoptSketch(ctx, sketchRun, 7, filepath.Join(root, "none"), "report"); err == nil {
		t.Fatal("adopted with the pending dir blocked")
	}

	for _, dir := range []string{SketchDir(r.paths.Work, sketchRun), r.Worktree(7), r.sketchPendingDir(7)} {
		if _, serr := os.Stat(dir); serr == nil {
			t.Errorf("%s stayed", dir)
		}
	}

	if out := git(t, root, "branch", "--list", "steward-s12", "steward-i7"); out != "" {
		t.Errorf("branches stayed: %q", out)
	}
}

func TestAddSketchBranch(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	for _, bad := range []string{"main", "a..b", "-x", "a b"} {
		if err := r.CheckChatBranch(ctx, bad); !errors.Is(err, ErrChatBranch) {
			t.Errorf("CheckChatBranch(%q) = %v, want ErrChatBranch", bad, err)
		}
	}

	noErr(t, r.CheckChatBranch(ctx, "feat/retry"))

	wt, err := r.AddSketch(ctx, 12, "feat/retry")
	noErr(t, err)

	if got := git(t, wt, "branch", "--show-current"); got != "feat/retry" {
		t.Errorf("chat branch %q, want feat/retry", got)
	}

	if err = r.CheckChatBranch(ctx, "feat/retry"); !errors.Is(err, ErrChatBranch) {
		t.Errorf("an existing branch passed: %v", err)
	}

	noErr(t, r.RemoveSketch(ctx, 12))

	if _, err = os.Stat(wt); err == nil {
		t.Error("the chat worktree stayed")
	}

	if out := git(t, root, "branch", "--list", "feat/retry", SketchBranch(12)); out != "" {
		t.Errorf("branches stayed: %q", out)
	}
}

func TestAdoptChatTree(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)
	put(t, filepath.Join(root, ".gitignore"), "node_modules/\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "ignore modules")

	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "Retry"})
	noErr(t, err)

	wt, err := r.AddSketch(ctx, 14, "feat/retry")
	noErr(t, err)

	put(t, filepath.Join(wt, "app", "retry.go"), "package app\n")
	put(t, filepath.Join(wt, "ui", "retry.txt"), "retry\n")

	noErr(t, r.AdoptChatTree(ctx, 14, id, "Retry on lock"))

	lane := r.Worktree(id)

	if got := git(t, lane, "branch", "--show-current"); got != Branch(id) {
		t.Errorf("lane branch %q, want %q", got, Branch(id))
	}

	if got := git(t, lane, "show", "--format=%G? %s", "--name-only", "HEAD"); !strings.HasPrefix(got, "N ") ||
		!strings.HasSuffix(got, "Retry on lock\n\napp/retry.go\nui/retry.txt") {
		t.Errorf("chat commit %q, want unsigned with app/ and ui/", got)
	}

	if _, err = os.Stat(SketchDir(r.paths.Work, 14)); err == nil {
		t.Error("the chat worktree stayed")
	}

	if _, err = os.Stat(r.sketchPendingDir(id)); err == nil {
		t.Error("a worktree chat left a pending sketch dir")
	}

	if out := git(t, root, "branch", "--list", "feat/retry"); out != "" {
		t.Errorf("the chat branch stayed: %q", out)
	}
}

func TestParseSketch(t *testing.T) {
	t.Parallel()

	title, body, ok := ParseSketch("Hero page\n\nDone when:\n- it shows\n\nReport.\nTwo.\n")
	if !ok || title != "Hero page" || body != "Done when:\n- it shows\n\nReport.\nTwo." {
		t.Errorf("parsed %q %q %v", title, body, ok)
	}

	for _, text := range []string{"", "Hero page", "Hero page\n\nNo criteria here", "\nHero page\nDone when: it shows", "  \nDone when: x"} {
		if title, body, ok = ParseSketch(text); ok {
			t.Errorf("%q parsed as %q %q", text, title, body)
		}
	}
}

func TestTakeRecordsSketchMockup(t *testing.T) {
	t.Parallel()

	r, root, id := adoptedSketch(t)
	ctx := t.Context()

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.Take(ctx, &i))

	if got := git(t, root, "rev-list", "--count", "main.."+Branch(id)); got != "1" {
		t.Errorf("%s commits over main after Take, want the sketch's one", got)
	}

	wantSketchMockup(t, r, id)

	if _, err = os.Stat(r.sketchPendingDir(id)); err == nil {
		t.Error("the pending dir stayed")
	}

	in, err := r.Input(hostCtx(t, r), &i)
	noErr(t, err)

	if d := flow.Next(in); d.Kind != flow.AskUser || d.Ask.Kind != flow.AskMockup {
		t.Errorf("flow decides %+v, want the mockup's approval ask", d)
	}
}

// wantSketchMockup expects the issue's one step to be the done designer mockup holding the report and the copied shot.
func wantSketchMockup(t *testing.T, r *Runner, id int64) {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	if len(steps) != 1 || steps[0].Step != tracker.StepMockup || steps[0].Role != tracker.RoleDesigner ||
		steps[0].Result != tracker.ResDone || steps[0].Output.Report != "Hero drawn.\nTwo lines." {
		t.Fatalf("steps %+v, want one done designer mockup with the report", steps)
	}

	wantMockupShot(t, r, id, steps[0].ID)
}

// wantMockupShot expects the issue's one artifact to be shot.png, copied for the mockup step.
func wantMockupShot(t *testing.T, r *Runner, id, step int64) {
	t.Helper()

	arts, err := r.t.Artifacts(t.Context(), id)
	noErr(t, err)

	if len(arts) != 1 || arts[0].Kind != tracker.ArtMockup || arts[0].Step != step ||
		arts[0].Path != filepath.Join(r.ItemDir(id), "shots", "mockup-1-1", "shot.png") {
		t.Fatalf("artifacts %+v, want shot.png as the mockup's", arts)
	}

	if _, err = os.Stat(arts[0].Path); err != nil {
		t.Errorf("shot not copied: %v", err)
	}
}

func TestTriageRemovesTheAdoptedLane(t *testing.T) {
	t.Parallel()

	for _, result := range []string{tracker.ResWontfix, tracker.ResMerge} {
		r, root, id := adoptedSketch(t)
		ctx := t.Context()

		into, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "same"})
		noErr(t, err)

		end := tracker.End{Result: result, Output: tracker.Output{Report: "not now", Into: into}}
		noErr(t, r.applyTriage(ctx, &tracker.Step{Item: id}, &end))

		if _, err = os.Stat(r.Worktree(id)); err == nil {
			t.Errorf("%s left the lane", result)
		}

		if out := git(t, root, "branch", "--list", Branch(id)); out != "" {
			t.Errorf("%s left the branch: %q", result, out)
		}
	}
}

func TestCloseRemovesTheAdoptedLane(t *testing.T) {
	t.Parallel()

	r, root, id := adoptedSketch(t)

	noErr(t, r.Close(t.Context(), id, "not needed"))

	if _, err := os.Stat(r.Worktree(id)); err == nil {
		t.Error("the lane stayed")
	}

	if out := git(t, root, "branch", "--list", Branch(id)); out != "" {
		t.Errorf("the branch stayed: %q", out)
	}
}

func TestLandAdoptedSketchOneCommit(t *testing.T) {
	t.Parallel()

	r, root, id := adoptedSketch(t)
	before := git(t, root, "rev-list", "--count", "main")

	commitLane(t, r, id, "ui/coder.txt")

	_, err := r.land.Commit(t.Context(), id, "Draw the hero", laneChecks(t, r, id))
	noErr(t, err)

	if git(t, root, "rev-list", "--count", "main~1") != before {
		t.Fatalf("main did not gain exactly one commit over %s", before)
	}

	if got := git(t, root, "show", "--format=%s", "--name-only", "main"); got != "Draw the hero\n\nui/coder.txt\nui/hero.txt" {
		t.Errorf("the commit holds %q", got)
	}
}

// twoCodeRounds runs an issue through a code round, a failed check and a second code round; the first round's
// session row carries claude id "c1" on profile "work" at percent.
func twoCodeRounds(t *testing.T, contextSave, percent int) (r *Runner, id int64, coders []session.Session) {
	t.Helper()

	r, f, _ := newRunner(t)
	r.ContextSave = contextSave
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	fails := 1
	rounds := 0

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(name string) (answer, func()) {
		rounds++
		if rounds == 1 {
			f.rows = map[string]*session.Session{name: {Name: name, ClaudeID: "c1", Profile: "work"}}
			f.percent = map[string]int{name: percent}
		}

		return answer{Result: tracker.ResDone, Subject: "Fix docs typo"},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), strconv.Itoa(rounds)+"\n") }
	}
	r.checks.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		if fails > 0 {
			fails--

			fmt.Fprintln(out, "lint")

			return 1, nil
		}

		return 0, nil
	}

	ticks(t, r, 8)

	for k := range f.launched {
		if strings.Contains(f.launched[k].Name, ":coder:") {
			coders = append(coders, f.launched[k])
		}
	}

	if len(coders) < 2 {
		t.Fatalf("want two code rounds, ran %v", f.ran)
	}

	return r, id, coders
}

func TestIssueCodeRoundResumesPreviousRound(t *testing.T) {
	t.Parallel()

	_, _, coders := twoCodeRounds(t, 60, 30)

	if coders[0].ClaudeID != "" {
		t.Errorf("the first round resumed %q", coders[0].ClaudeID)
	}

	if coders[1].ClaudeID != "c1" || coders[1].Profile != "work" {
		t.Errorf("second round = %q on %q, want c1 on work", coders[1].ClaudeID, coders[1].Profile)
	}
}

func TestIssueCodeNewAttemptStartsFresh(t *testing.T) {
	t.Parallel()

	r, id, _ := twoCodeRounds(t, 60, 30)
	ctx := t.Context()

	steps, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode })
	next := steps[k]
	next.ID++
	next.Attempt++

	if cid, _, cerr := r.ChainConversation(ctx, &next); cerr != nil || cid != "" {
		t.Fatalf("a new attempt resumed %q, %v", cid, cerr)
	}

	next.Attempt--

	if cid, _, cerr := r.ChainConversation(ctx, &next); cerr != nil || cid == "" {
		t.Fatalf("the same attempt resumed %q, %v", cid, cerr)
	}
}

func TestIssueReviewRoundResumesOnDeltaOnly(t *testing.T) {
	t.Parallel()

	hour := int64(time.Hour / time.Second)

	for _, c := range []struct {
		name    string
		refused string
		percent int
		wait    int64
		model   string
		want    string
		why     string
	}{
		{"isolated delta", "", 30, 10, "sonnet", "r1", ""},
		{"after a conflict", "conflict", 30, 10, "sonnet", "", "conflict"},
		{"last round", "last_round", 30, 10, "sonnet", "", "last_round"},
		{"past the cache TTL", "", 30, hour, "sonnet", "", "ttl"},
		{"past context_save", "", 60, 10, "sonnet", "", "context_save"},
		{"model changed", "", 30, 10, "opus", "", "model"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			r.ContextSave = 60
			id := reviewedLane(t, r, 1)

			// An ended step holds the full model name from its log; the next one holds the configured alias.
			round, err := r.t.StartStep(t.Context(), id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
			noErr(t, err)

			_, err = r.t.EndStep(t.Context(), round.ID, &tracker.End{Result: tracker.ResFindings, Output: blocked,
				Model: "claude-sonnet-5-5"})
			noErr(t, err)

			steps, err := r.t.AllSteps(t.Context(), id)
			noErr(t, err)

			prev := steps[len(steps)-1]
			name := SessionName(&prev)
			f.rows = map[string]*session.Session{name: {Name: name, ClaudeID: "r1", Profile: "work"}}
			f.percent = map[string]int{name: c.percent}

			next, err := r.t.StartStep(t.Context(), id, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
			noErr(t, err)

			next.Started = prev.Ended + c.wait
			next.Model = c.model
			r.Resumable[id] = c.refused

			cid, profile, cerr := r.ChainConversation(t.Context(), &next)
			if cerr != nil || cid != c.want || c.want != "" && profile != "work" {
				t.Errorf("round 2 resumed %q on %q, %v; want %q", cid, profile, cerr, c.want)
			}

			if _, kept := r.Resumable[id]; kept {
				t.Error("the resume flag outlived the round's session")
			}

			why, err := r.t.FreshWhy(t.Context(), id)
			noErr(t, err)

			if why[next.ID] != c.why {
				t.Errorf("round 2 recorded %q, want %q", why[next.ID], c.why)
			}
		})
	}
}

func TestIssueRoleRoundsResumeWithinTTL(t *testing.T) {
	t.Parallel()

	hour := int64(time.Hour / time.Second)

	for _, c := range []struct {
		name, first, next, role string
	}{
		{"design after mockup", tracker.StepMockup, tracker.StepDesign, tracker.RoleDesigner},
		{"design after design", tracker.StepDesign, tracker.StepDesign, tracker.RoleDesigner},
		{"groom after groom", tracker.StepGroom, tracker.StepGroom, tracker.RoleLead},
		{"plan after plan", tracker.StepPlan, tracker.StepPlan, tracker.RoleArchitect},
	} {
		for _, v := range []struct {
			name    string
			percent int
			wait    int64
			model   string
			want    string
		}{
			{"under the TTL", 30, 10, "sonnet", "c1"},
			{"past the TTL", 30, hour, "sonnet", ""},
			{"past context_save", 60, 10, "sonnet", ""},
			{"model changed", 30, 10, "opus", ""},
		} {
			t.Run(c.name+"/"+v.name, func(t *testing.T) {
				t.Parallel()

				r, f, _ := newRunner(t)
				r.ContextSave = 60

				id := takeLane(t, r)

				round, err := r.t.StartStep(t.Context(), id, c.first, c.role, tracker.Tier{})
				noErr(t, err)

				result := tracker.ResDone

				switch c.first {
				case tracker.StepGroom:
					result = tracker.ResGroomed
				case tracker.StepPlan:
					result = tracker.ResPlan
				case tracker.StepDesign:
					result = tracker.ResClean
				}

				_, err = r.t.EndStep(t.Context(), round.ID, &tracker.End{Result: result, Output: *groomed("a.go"), Model: "claude-sonnet-5-5"})
				noErr(t, err)

				steps, err := r.t.AllSteps(t.Context(), id)
				noErr(t, err)

				prev := steps[len(steps)-1]
				name := SessionName(&prev)
				f.rows = map[string]*session.Session{name: {Name: name, ClaudeID: "c1", Profile: "work"}}
				f.percent = map[string]int{name: v.percent}

				next := prev
				next.ID++
				next.Step = c.next
				next.Started = prev.Ended + v.wait
				next.Model = v.model

				cid, profile, cerr := r.ChainConversation(t.Context(), &next)
				if cerr != nil || cid != v.want || v.want != "" && profile != "work" {
					t.Errorf("resumed %q on %q, %v; want %q", cid, profile, cerr, v.want)
				}

				first := prev
				first.Step = c.next

				if cid, _, cerr = r.ChainConversation(t.Context(), &first); cerr != nil || cid != "" {
					t.Errorf("the role's first step resumed %q, %v", cid, cerr)
				}
			})
		}
	}
}

func TestMovedPlainProposalIsProposedAgainBeforeReview(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	store := storeOf(t, r)
	live := filepath.Join(t.TempDir(), "live.yml")
	put(t, live, "v1\n")

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	propose := func(text string) {
		t.Helper()

		_, perr := store.Add(ctx, &proposal.Draft{Issue: id, Author: "item:1:coder:1", Target: proposal.Plain,
			Root: filepath.Dir(live), Path: filepath.Base(live), Why: "why", Data: []byte(text)})
		noErr(t, perr)
	}

	rounds := 0

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("a.go"))
	f.answers["coder"] = func(string) (answer, func()) {
		rounds++

		return answer{Result: tracker.ResDone, Subject: "Fix docs typo"}, func() {
			put(t, filepath.Join(r.Worktree(id), "a.go"), "package a // "+strconv.Itoa(rounds)+"\n")

			if rounds == 1 {
				propose("v2\n")
				put(t, live, "v3\n")
			} else {
				propose("v4\n")
			}
		}
	}

	clean := cleanReview(contract.ModeIssue)
	f.answers["reviewer"] = ans(contract.VerdictApprove, &clean)
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }

	ticks(t, r, 10)

	if got := launchedFor(f, id); !slices.Equal(got[:min(len(got), 3)], []string{"lead", "coder", "coder"}) ||
		!slices.Contains(got[3:], "reviewer") {
		t.Fatalf("steps %v, want a second code round before the review", got)
	}

	mustContain(t, "second code prompt", f.prompts["coder"][1], "These proposals are stale", "live.yml")

	if strings.Contains(f.prompts["coder"][0], "These proposals are stale") {
		t.Error("the first code prompt names a stale proposal")
	}

	notes := strings.Join(patrolNotes(t, r, id), "\n")
	mustContain(t, "patrol notes", notes, "Proposal 1: ", "changed since it was proposed")
}

func TestIssueCodeRoundAfterColdCacheStartsFresh(t *testing.T) {
	t.Parallel()

	r, id, _ := twoCodeRounds(t, 60, 30)
	ctx := t.Context()

	steps, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode })
	next := steps[k]
	next.ID++

	hour := int64(time.Hour / time.Second)

	next.Started = steps[k].Ended + hour - 1
	if cid, profile, cerr := r.ChainConversation(ctx, &next); cerr != nil || cid != "c1" || profile != "work" {
		t.Errorf("just under an hour: %q on %q, %v; want c1 on work", cid, profile, cerr)
	}

	next.Started = steps[k].Ended + hour
	if cid, profile, cerr := r.ChainConversation(ctx, &next); cerr != nil || cid != "" || profile != "" {
		t.Errorf("a full hour: %q on %q, %v; want neither", cid, profile, cerr)
	}
}

func TestIssueCodeRoundPastContextSaveStartsFresh(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ save, percent int }{{60, 60}, {60, 90}, {0, 10}} {
		_, _, coders := twoCodeRounds(t, c.save, c.percent)

		if coders[1].ClaudeID != "" {
			t.Errorf("save %d, percent %d: second round resumed %q", c.save, c.percent, coders[1].ClaudeID)
		}
	}
}

func TestPartCodeRoundDoesNotResume(t *testing.T) {
	t.Parallel()

	r, id, _ := twoCodeRounds(t, 60, 30)
	ctx := t.Context()

	steps, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	var codes []tracker.Step

	for _, s := range steps {
		if s.Step == tracker.StepCode {
			codes = append(codes, s)
		}
	}

	s, err := r.stepSession(ctx, &codes[1], &tracker.Item{Kind: tracker.KindPart}, "wt")
	noErr(t, err)

	if s.ClaudeID != "" || s.Profile != "" {
		t.Errorf("a part's code round resumed %q on %q", s.ClaudeID, s.Profile)
	}
}

func TestStepSessionProfile(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	issue := &tracker.Item{Kind: tracker.KindIssue}
	groom := &tracker.Step{Item: 1, Step: tracker.StepGroom}

	s, err := r.stepSession(ctx, groom, issue, "wt")
	noErr(t, err)

	if s.Profile != "" {
		t.Errorf("without StepProfile the profile is %q", s.Profile)
	}

	stub(r).stepProfile = func(context.Context, *tracker.Item) string { return session.RouteWork }

	if s, err = r.stepSession(ctx, groom, issue, "wt"); err != nil || s.Profile != session.RouteWork {
		t.Errorf("an issue step takes StepProfile's profile: %q, %v", s.Profile, err)
	}

	if s, err = r.stepSession(ctx, groom, &tracker.Item{Kind: tracker.KindPart}, "wt"); err != nil || s.Profile != "" {
		t.Errorf("a part's step takes none: %q, %v", s.Profile, err)
	}
}

func TestStepSessionResumedProfile(t *testing.T) {
	t.Parallel()

	r, id, _ := twoCodeRounds(t, 60, 30)
	ctx := t.Context()
	issue := &tracker.Item{Kind: tracker.KindIssue}

	steps, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	stub(r).stepProfile = func(context.Context, *tracker.Item) string { return "other" }

	var codes []tracker.Step

	for _, st := range steps {
		if st.Step == tracker.StepCode {
			codes = append(codes, st)
		}
	}

	s, err := r.stepSession(ctx, &codes[1], issue, "wt")
	if err != nil || s.ClaudeID != "c1" || s.Profile != "work" {
		t.Errorf("a resumed code round keeps the previous profile: %q on %q, %v", s.ClaudeID, s.Profile, err)
	}
}

// checksSteps are the issue's checks steps, oldest first.
func checksSteps(t *testing.T, r *Runner, id int64) []tracker.Step {
	t.Helper()

	all, err := r.t.AllSteps(t.Context(), id)
	noErr(t, err)

	return slices.DeleteFunc(all, func(s tracker.Step) bool { return s.Step != tracker.StepChecks })
}

// docsIssue is an issue whose coder edits docs/a.md.
func docsIssue(t *testing.T, r *Runner, f *fakeSessions, after func(id int64)) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}}, func() {
			put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n")

			if after != nil {
				after(id)
			}
		}
	}

	return id
}

func TestIssueChecksRunInPatrol(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := docsIssue(t, r, f, nil)

	ticks(t, r, 6)

	steps := checksSteps(t, r, id)
	if len(steps) != 1 || steps[0].Role != tracker.RolePatrol || steps[0].Result != tracker.ResPassed ||
		steps[0].Tree == "" || steps[0].Base == "" || !slices.Equal(steps[0].Output.Changed, []string{"docs/a.md"}) {
		t.Fatalf("checks steps %+v", steps)
	}
}

func TestIssueChecksFailWithTail(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := docsIssue(t, r, f, nil)

	r.checks.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		for n := 1; n <= 100; n++ {
			fmt.Fprintf(out, "line %d\n", n)
		}

		return 2, nil
	}

	ticks(t, r, 6)

	steps := checksSteps(t, r, id)
	if len(steps) == 0 || steps[0].Result != tracker.ResFailed {
		t.Fatalf("checks steps %+v", steps)
	}

	log := steps[0].Output.Log
	mustContain(t, "log", log, "diff --check main", "exit 2", "line 61\n", "line 100")

	if strings.Contains(log, "line 60\n") {
		t.Errorf("the log keeps more than the last 40 lines:\n%s", log)
	}

	mustContain(t, "report", steps[0].Output.Report, "failed: ", "diff --check main")
}

// earlyFail is go test's output of one failed test in an early package.
const earlyFail = "--- FAIL: TestEarly (0.01s)\n    early_test.go:9: boom\nFAIL\tpatrol/internal/cli\t0.4s\n" +
	"ok  \tpatrol/internal/web\t(cached)\n"

const uiPartsMakefile = "check-ui: ui-types ui-check ui-bundle\nui-types:\nui-check:\nui-bundle:\n"

var errBoom = errors.New("boom")

// mainRedTitle starts the title of the issue the checks file for tests that fail on main.
const mainRedTitle = "Fix the tests that fail on main: "

func TestAskWaits(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	id := groomedIssue(t, r)

	open := make([]tracker.StepAsk, 0, 2)

	for _, step := range []string{tracker.StepPlan, tracker.StepCode} {
		open = append(open, tracker.StepAsk{ID: int64(len(open) + 1), Text: "look at the page", Bind: tracker.BindBefore + step})
	}

	stub(r).stepAsks = func(context.Context, int64) ([]tracker.StepAsk, error) { return open, nil }
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix docs"})

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if kind, aerr := r.advance(hostCtx(t, r), &i, true); aerr != nil || kind != flow.Hold {
		t.Fatalf("advance %q %v, want a hold on the ask", kind, aerr)
	}

	if got := r.AskWaits(); len(got) != 1 || !strings.Contains(got[id], "look at the page") {
		t.Fatalf("ask waits %v, want #%d waiting on the ask", got, id)
	}

	open = nil

	if _, aerr := r.advance(hostCtx(t, r), &i, true); aerr != nil {
		t.Fatal(aerr)
	}

	r.flights.Wait()

	if got := r.AskWaits(); len(got) != 0 {
		t.Errorf("ask waits %v after the ask closed, want none", got)
	}
}

func TestMainHeldIssueFreesItsSlot(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	list := []tracker.Item{{ID: 1, Kind: tracker.KindIssue, State: tracker.StateWorking},
		{ID: 2, Kind: tracker.KindIssue, State: tracker.StateWorking}}

	r.holdForMain(1, true)

	if got := r.workingIDs(t.Context(), list); !slices.Equal(got, []int64{2}) {
		t.Errorf("working %v", got)
	}

	r.holdForMain(1, false)

	if got := r.workingIDs(t.Context(), list); len(got) != 2 {
		t.Errorf("working %v", got)
	}
}

func TestMainRedTakesOnlyTheFix(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	groomed := func(title string, mainRed ...string) tracker.Item {
		id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginSteward, Title: title,
			MainRed: mainRed})
		noErr(t, err)
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		return i
	}

	other, named, fix := groomed("a change"), groomed(mainRedTitle+"TestEarly"), groomed("Repair main", "TestEarly")
	held := tracker.Item{ID: 99, Kind: tracker.KindIssue, State: tracker.StateWorking}
	list := []tracker.Item{held, other, named, fix}

	r.holdForMain(held.ID, true)
	r.takeIssueNext(ctx, list, true, func(int64) bool { return true }, nil)
	r.flights.Wait()

	for id, want := range map[int64]tracker.State{
		other.ID: tracker.StateGroomed, named.ID: tracker.StateGroomed, fix.ID: tracker.StateWorking,
	} {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		if i.State != want {
			t.Errorf("#%d %s, want %s while main is red", id, i.State, want)
		}
	}

	r.pruneMainHeld(list[1:])

	if r.mainRed() {
		t.Error("a held issue no longer in work still gates the intake")
	}
}

func TestIssueChecksCarryRetryText(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := docsIssue(t, r, f, func(id int64) {
		noErr(t, r.t.Retry(t.Context(), id, tracker.RoleSteward, tracker.StepChecks, "Skip the first check.", 0))
	})

	ticks(t, r, 6)

	steps := checksSteps(t, r, id)
	if len(steps) == 0 || steps[0].Role != tracker.RolePatrol {
		t.Fatalf("checks steps %+v", steps)
	}

	mustContain(t, "report", steps[0].Output.Report, "leader's retry: Skip the first check.")
}

func TestIssueChecksTimeoutRerunsOnceThenTellsLeader(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := docsIssue(t, r, f, nil)
	tells := told(r)
	r.ownTimeout = 2 * time.Second
	r.checks.Exec = func(ctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		<-ctx.Done()

		return 0, ctx.Err()
	}

	const maxTicks = 30

	for n := 0; toldCount(tells, "could not run twice") == 0; n++ {
		if n == maxTicks {
			t.Fatalf("checks steps %+v: steward not told after %d ticks, told %q",
				checksSteps(t, r, id), maxTicks, *tells)
		}

		ticks(t, r, 1)
	}

	ticks(t, r, 2)

	steps := checksSteps(t, r, id)
	if len(steps) != 2 || steps[0].Result != tracker.ResBlocked || steps[1].Result != tracker.ResBlocked {
		t.Fatalf("checks steps %+v: want two blocked rounds", steps)
	}

	mustContain(t, "report", steps[0].Output.Report, "timed out after 2s")

	if n := len(slices.DeleteFunc(launchedFor(f, id), func(r string) bool { return r != tracker.RoleCoder })); n != 1 {
		t.Errorf("launched %v: a timeout sent the change back to the coder", launchedFor(f, id))
	}

	if toldCount(tells, "could not run twice") != 1 {
		t.Errorf("told %q: want the steward told once", *tells)
	}
}

func TestStepSessionCPUs(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	step := &tracker.Step{Item: 1, Step: tracker.StepGroom}

	for _, parallel := range []int{1, 4} {
		r.Running().Levels = queue.Default()
		r.Levels().Parallel = parallel
		r.Levels().Steps = map[string]queue.Step{tracker.StepChecks: {Memory: 4}}

		for _, kind := range []tracker.Kind{tracker.KindIssue, tracker.KindPart} {
			s, err := r.stepSession(t.Context(), step, &tracker.Item{Kind: kind}, "wt")
			noErr(t, err)

			if s.Memory != 4 {
				t.Errorf("%s with parallel %d: Memory = %d, want 4", kind, parallel, s.Memory)
			}

			if want := r.Levels().StepCPUs(runtime.NumCPU()); s.CPUs != want {
				t.Errorf("%s with parallel %d: CPUs = %d, want %d", kind, parallel, s.CPUs, want)
			}
		}
	}
}

func TestEndCutEndsPatrolChecks(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, groomed("docs/a.md").Groom))
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	_, err = r.t.StartStep(ctx, id, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	r.EndCut(ctx)

	if steps := checksSteps(t, r, id); len(steps) != 1 || steps[0].Result != tracker.ResLost {
		t.Fatalf("checks steps %+v: want the cut step lost", steps)
	}
}

// sinkKeys has r journal its errors into the returned slice and print its lines into said.
func sinkKeys(r *Runner) (keys, said *[]string) {
	var mu sync.Mutex

	keys, said = &[]string{}, &[]string{}
	stub(r).errSink = func(_ context.Context, key string, _ int64, _, _ string, _ ...any) {
		mu.Lock()
		defer mu.Unlock()

		*keys = append(*keys, key)
	}
	stub(r).say = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()

		*said = append(*said, fmt.Sprintf(format, args...))
	}

	return keys, said
}

func TestTakeFailureJournaledOnce(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	keys, _ := sinkKeys(r)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	boom := errPost

	for range 3 {
		r.takeFailedf(t.Context(), &i, boom, "runner: #%d: %v", id, boom)
	}

	if n := len(*keys); n != 1 {
		t.Fatalf("sink entries %q, want 1", *keys)
	}

	if p := feedProblems(t, r, id); len(p) != 1 {
		t.Fatalf("problems %q, want 1", p)
	}

	r.forget(t.Context(), id)
	r.takeFailedf(t.Context(), &i, boom, "runner: #%d: %v", id, boom)

	if n := len(*keys); n != 2 {
		t.Fatalf("sink entries %q after forget, want 2", *keys)
	}
}

func TestErrorfSkipsCancelledContext(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	keys, said := sinkKeys(r)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	r.errorf(cancelled, "runner-tick", io.EOF, "runner: %v", "boom")
	r.errorf(t.Context(), "runner-tick", fmt.Errorf("read: %w", context.Canceled), "runner: %v", "wrapped")

	if len(*keys) != 0 || len(*said) != 2 {
		t.Fatalf("sink %v, said %v: want two lines and no event", *keys, *said)
	}

	r.errorf(t.Context(), "runner-tick", context.DeadlineExceeded, "runner: %v", "late")

	if !slices.Equal(*keys, []string{"runner-tick"}) {
		t.Fatalf("sink %v, want one runner-tick after a deadline", *keys)
	}
}

func TestLandErrorGoesToSink(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	keys, _ := sinkKeys(r)

	in := &flow.Input{Item: tracker.Item{ID: 999, Kind: tracker.KindIssue}}
	landAwayOf(t.Context(), r, in, &flow.Decision{Kind: flow.Launch})
	r.flights.Wait()

	if !slices.Equal(*keys, []string{"runner-land"}) {
		t.Fatalf("sink %v, want one runner-land", *keys)
	}
}

func TestFlightAndLandHoldAwake(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	var held atomic.Bool

	// Each phase has its own Keeper: a pending linger would leak into the next.
	fresh := func() {
		held.Store(false)

		r.Keeper = awake.NewKeeper(func(int) (func(), error) {
			held.Store(true)

			return func() { held.Store(false) }, nil
		})
	}
	fresh()

	id := fileIssue(t, r)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	var during atomic.Bool

	noErr(t, r.FlyFor(ctx, &i, tracker.StepChecks, 0, func(context.Context, int64) tracker.End {
		during.Store(held.Load())

		return tracker.End{Result: tracker.ResFailed}
	}, nil, nil))
	r.flights.Wait()

	if !during.Load() || !held.Load() {
		t.Fatalf("flight: held during %v, lingering %v", during.Load(), held.Load())
	}

	during.Store(false)
	fresh()

	stub(r).errSink = func(context.Context, string, int64, string, string, ...any) { during.Store(held.Load()) }

	landAwayOf(ctx, r, &flow.Input{Item: tracker.Item{ID: 999, Kind: tracker.KindIssue}}, &flow.Decision{Kind: flow.Launch})
	r.flights.Wait()

	if !during.Load() || held.Load() {
		t.Fatalf("land: held during %v, after %v", during.Load(), held.Load())
	}

	during.Store(false)
	fresh()

	stub(r).sweep = func(context.Context, string) (Sweep, error) {
		during.Store(held.Load())

		return Sweep{}, nil
	}

	r.buildAway(ctx, &tracker.Item{ID: 998, Kind: tracker.KindIssue}, tracker.StepDesign, &previewDelay{})
	r.flights.Wait()

	if !during.Load() || !held.Load() {
		t.Fatalf("preview build: held during %v, lingering %v", during.Load(), held.Load())
	}
}

func TestRunnerErrorNamesItem(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	type sunk struct {
		key  string
		item int64
		task string
	}

	var (
		mu  sync.Mutex
		got []sunk
	)

	stub(r).errSink = func(_ context.Context, key string, item int64, task, _ string, _ ...any) {
		mu.Lock()
		defer mu.Unlock()

		got = append(got, sunk{key, item, task})
	}

	in := &flow.Input{Item: tracker.Item{ID: 999, Kind: tracker.KindIssue}}
	landAwayOf(t.Context(), r, in, &flow.Decision{Kind: flow.Launch})
	r.flights.Wait()

	r.errorf(t.Context(), "runner-tick", io.EOF, "runner: %v", "boom")

	mu.Lock()
	defer mu.Unlock()

	want := []sunk{{"runner-land", 999, ""}, {"runner-tick", 0, ""}}
	if !slices.Equal(got, want) {
		t.Fatalf("sink %+v, want %+v", got, want)
	}
}

func TestPrepAwayUnlocksOnGoexit(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)
	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.Take(ctx, &i))

	var exited atomic.Bool

	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		return answer{}, func() {
			exited.Store(true)
			runtime.Goexit() // what t.Fatal does, without failing the suite
		}
	}

	r.mu.Lock()
	r.prepAway(ctx, id, func(context.Context) bool { return true })
	r.mu.Unlock()
	r.flights.Wait()

	if !exited.Load() {
		t.Fatal("the flight launched no step")
	}

	if !r.mu.TryLock() {
		t.Fatal("r.mu stayed locked after a Goexit in the flight")
	}

	r.mu.Unlock()
}

func TestLostStepKeepsLaunchError(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)

	var got []string

	stub(r).errSink = func(_ context.Context, key string, item int64, _, format string, args ...any) {
		got = append(got, fmt.Sprintf("%s %d ", key, item)+fmt.Sprintf(format, args...))
	}

	const line = "cmux: argument too large (maximum 122880 bytes)"

	put(t, r.stepLog(&st), line+"\n{\"type\":\"assist\n")
	f.rows = stepRow(&st, session.StateEnded, 0, time.Now())

	r.settle(t.Context(), false)

	steps, err := r.t.AllSteps(t.Context(), st.Item)
	noErr(t, err)

	if s := steps[0]; s.Result != tracker.ResLost || !strings.Contains(s.Output.Report, line) {
		t.Fatalf("step %q, report %q", s.Result, s.Output.Report)
	}

	want := fmt.Sprintf("runner-step %d %s #%d groom: no valid result: %s", st.Item, tracker.LeaderOf(tracker.KindIssue), st.Item, line)
	if !slices.Contains(got, want) {
		t.Fatalf("sink %q, want %q", got, want)
	}
}

func TestSettleStepErrorGoesToSink(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	keys, _ := sinkKeys(r)

	r.SettleStep(t.Context(), &tracker.Step{ID: 1, Item: 999, Step: tracker.StepCode}, false, r.settleHooks())

	if !slices.Equal(*keys, []string{"runner-step"}) {
		t.Fatalf("sink %v, want one runner-step", *keys)
	}
}

func TestTestStepTimeoutStopsAndTellsLeader(t *testing.T) {
	t.Parallel()

	r, f, downs := devkubeRunner(t)
	ctx := t.Context()
	tells := told(r)
	part := devkubePart(t, r, devkubeMakefile)
	wt := r.checkout(tracker.KindPart).Dir(&part)

	st := startDevkube(t, r, &part)
	put(t, filepath.Join(wt, "a.txt"), "left by a slow step\n")

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.StepTimeout = time.Nanosecond

	r.settle(ctx, false)
	r.part.SettleDevkube(ctx)
	r.flights.Wait()

	got := newestStepOf(t, r, part.ID)
	if got.ID != st.ID || got.Result != tracker.ResStopped || !strings.HasPrefix(got.Output.Report, "timed out after ") {
		t.Fatalf("step %+v, want it stopped with a timed out report", got)
	}

	if !slices.Equal(f.stops, []string{SessionName(&st)}) {
		t.Errorf("stopped sessions %v, want %s", f.stops, SessionName(&st))
	}

	if status := git(t, wt, "status", "--porcelain"); status != "" {
		t.Errorf("worktree after the timeout:\n%s", status)
	}

	if !slices.Equal(*downs, []string{wt}) {
		t.Errorf("down ran %v, want once on %s", *downs, wt)
	}

	ticks(t, r, 1)

	if toldCount(tells, "test stopped") == 0 {
		t.Errorf("told %q: want the foreman told that the test stopped", *tells)
	}
}

func TestTimeoutWaitsOnLongBuild(t *testing.T) {
	t.Parallel()

	r, f, _ := devkubeRunner(t)
	ctx := t.Context()
	part := devkubePart(t, r, devkubeMakefile)
	st := startDevkube(t, r, &part)

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	r.StepTimeout = time.Nanosecond

	var asked []string

	wait, running := time.Duration(0), true
	stub(r).longBuildWait = func(sess string, _ time.Time) (time.Duration, bool) {
		asked = append(asked, sess)

		return wait, running
	}

	settleNow(ctx, r, r.Timeout(ctx, &st, r.settleHooks()))

	wait, running = time.Hour, false

	settleNow(ctx, r, r.Timeout(ctx, &st, r.settleHooks()))

	if len(f.stops) != 0 {
		t.Fatalf("stopped %v while the long build ran or within its wait", f.stops)
	}

	wait = 0

	settleNow(ctx, r, r.Timeout(ctx, &st, r.settleHooks()))

	if !slices.Equal(f.stops, []string{SessionName(&st)}) {
		t.Errorf("stopped sessions %v, want %s past step_timeout plus the wait", f.stops, SessionName(&st))
	}

	if len(asked) != 3 || asked[0] != SessionName(&st) {
		t.Errorf("asked for %v", asked)
	}
}

func TestLaneModulesDropsLinkedModules(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	pageRoot(t, root)

	rootModules := filepath.Join(root, "ui", "node_modules")
	put(t, filepath.Join(rootModules, "kept"), "x")

	wt := t.TempDir()
	ui := filepath.Join(wt, "ui")
	put(t, filepath.Join(ui, "package.json"), "{}\n")
	put(t, filepath.Join(ui, "package-lock.json"), "{\"changed\":true}\n")

	later := time.Now().Add(time.Hour)
	noErr(t, os.Chtimes(filepath.Join(ui, "package-lock.json"), later, later))

	dst := filepath.Join(ui, "node_modules")
	noErr(t, os.Symlink(rootModules, dst))

	if r.modulesReady(wt) {
		t.Fatal("linked modules count as ready")
	}

	installs := 0
	stub(r).npmCI = func(_ context.Context, dir string) error {
		installs++

		if fi, err := os.Lstat(filepath.Join(dir, "node_modules")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			t.Errorf("npm ci ran on %v (%v), want a real directory", fi, err)
		}

		return nil
	}

	noErr(t, r.laneModules(t.Context(), wt))

	if installs != 1 {
		t.Fatalf("npm ci ran %d times, want once for the newer lock", installs)
	}

	if fi, err := os.Lstat(dst); err != nil || !fi.IsDir() {
		t.Fatalf("lane modules %v (%v), want a cloned directory", fi, err)
	}

	if _, err := os.Stat(filepath.Join(rootModules, "kept")); err != nil {
		t.Errorf("the root's modules lost a file: %v", err)
	}
}

const (
	mainStamp   = "20200101000000_main.sql"
	oldStamp    = "20190101000000_lane.sql"
	oldStampRef = "app/internal/store/ref_test.go"
)

// oldMigrationLane is an issue holding an unlanded migration and a test naming it, main then gaining a newer one.
func oldMigrationLane(t *testing.T) (r *Runner, root string, id int64) {
	t.Helper()

	r, _, root = newRunner(t)
	id = takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, migrationsDir, oldStamp), "-- lane\n")
	put(t, filepath.Join(wt, oldStampRef), `const m = "20190101000000_lane.sql" // 20190101000000_lane`+"\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane migration")
	moveMain(t, root, migrationsDir+mainStamp, "-- main\n")

	return r, root, id
}

// laneMigrations are the names of the worktree's migrations.
func laneMigrations(t *testing.T, wt string) []string {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(wt, migrationsDir))
	noErr(t, err)

	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}

	return out
}

// wantRestamped says the old migration got a newer stamp, its reference followed and each text names the rename.
func wantRestamped(t *testing.T, wt string, texts ...string) {
	t.Helper()

	names := laneMigrations(t, wt)
	if len(names) != 2 || names[0] != mainStamp || !strings.HasSuffix(names[1], "_lane.sql") || stampOf(names[1]) <= stampOf(mainStamp) {
		t.Fatalf("migrations %q, want main's and a newer lane one", names)
	}

	data, err := os.ReadFile(filepath.Join(wt, oldStampRef))
	noErr(t, err)

	stem := strings.TrimSuffix(names[1], ".sql")
	if want := `const m = "` + names[1] + `" // ` + stem + "\n"; string(data) != want {
		t.Errorf("reference %q, want %q", data, want)
	}

	for _, text := range texts {
		mustContain(t, "rebase text", text, oldStamp+" → "+names[1], "main's newest: "+mainStamp)
	}
}

func rebaseTexts(t *testing.T, r *Runner, id int64) (event, comment string) {
	t.Helper()

	feed, err := r.t.Feed(t.Context(), id, 0, 100)
	noErr(t, err)

	for k := range feed {
		if feed[k].Kind == tracker.EventRebased {
			event = feed[k].Text
		}
	}

	return event, strings.Join(patrolNotes(t, r, id), "\n")
}

func TestRebaseRestampsOldMigration(t *testing.T) {
	t.Parallel()

	r, root, id := oldMigrationLane(t)
	wt := r.Worktree(id)

	noErr(t, r.refresh(t.Context(), id))

	event, comment := rebaseTexts(t, r, id)
	wantRestamped(t, wt, event, comment)

	if got := git(t, wt, "diff", "--name-only", mainBranch, "--", migrationsDir+mainStamp); got != "" {
		t.Errorf("main's migration changed: %q", got)
	}

	if got := git(t, wt, "diff", "--name-only"); got != "" {
		t.Errorf("unstaged after the restamp: %q", got)
	}

	if got := git(t, root, "status", "--porcelain", "--", "app"); got != "" {
		t.Errorf("main's files changed: %q", got)
	}
}

func TestCodeEndRestampsOldMigration(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	moveMain(t, root, migrationsDir+mainStamp, "-- main\n")

	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, migrationsDir, oldStamp), "-- lane\n")
	put(t, filepath.Join(wt, oldStampRef), `const m = "20190101000000_lane.sql" // 20190101000000_lane`+"\n")

	end := tracker.End{Result: tracker.ResDone}
	noErr(t, r.applyCode(t.Context(), id, &end))

	wantRestamped(t, wt, strings.Join(patrolNotes(t, r, id), "\n"))

	if event, _ := rebaseTexts(t, r, id); event != "" {
		t.Errorf("rebase event %q, want none", event)
	}
}

func TestCodeEndKeepsNewerMigration(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	moveMain(t, root, migrationsDir+mainStamp, "-- main\n")

	id := takeLane(t, r)
	wt := r.Worktree(id)
	newer := "29990101000000_lane.sql"

	put(t, filepath.Join(wt, migrationsDir, newer), "-- lane\n")

	end := tracker.End{Result: tracker.ResDone}
	noErr(t, r.applyCode(t.Context(), id, &end))

	if names := laneMigrations(t, wt); !slices.Equal(names, []string{mainStamp, newer}) {
		t.Errorf("migrations %q, want both kept", names)
	}

	if notes := patrolNotes(t, r, id); len(notes) != 0 {
		t.Errorf("notes %q, want none", notes)
	}
}

func TestRebaseRestampKeepsOrder(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, migrationsDir, "20190101000000_first.sql"), "-- first\n")
	put(t, filepath.Join(wt, migrationsDir, "29990101000001_second.sql"), "-- second\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane migrations")
	moveMain(t, root, migrationsDir+"29990101000000_main.sql", "-- main\n")

	noErr(t, r.refresh(t.Context(), id))

	want := []string{"29990101000000_main.sql", "29990101000001_first.sql", "29990101000002_second.sql"}
	if got := laneMigrations(t, wt); !slices.Equal(got, want) {
		t.Fatalf("migrations %q, want %q", got, want)
	}

	data, err := os.ReadFile(filepath.Join(wt, migrationsDir, want[1]))
	noErr(t, err)

	if string(data) != "-- first\n" {
		t.Errorf("%s holds %q", want[1], data)
	}
}

func TestRebaseKeepsNewerMigration(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	wt := r.Worktree(id)

	commitLane(t, r, id, migrationsDir+"20210101000000_lane.sql")
	moveMain(t, root, migrationsDir+mainStamp, "-- main\n")

	noErr(t, r.refresh(t.Context(), id))

	if got, want := laneMigrations(t, wt), []string{mainStamp, "20210101000000_lane.sql"}; !slices.Equal(got, want) {
		t.Fatalf("migrations %q, want %q", got, want)
	}

	if got := rebasedEvents(t, r, id); len(got) != 1 || strings.Contains(got[0], "renamed") {
		t.Errorf("events %q, want one with no rename", got)
	}
}

func TestConflictRebaseRestampsMigration(t *testing.T) {
	t.Parallel()

	r, root, id := oldMigrationLane(t)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, "docs", "a.md"), "lane "+oldStamp+"\n")
	mainEdits(t, root)

	err := r.refresh(t.Context(), id)
	checkConflict(t, r, root, id, err)
	wantRestamped(t, wt, strings.Join(patrolNotes(t, r, id), "\n"))

	data, err := os.ReadFile(filepath.Join(wt, "docs", "a.md"))
	noErr(t, err)
	mustContain(t, "conflicted reference", string(data), "lane "+laneMigrations(t, wt)[1]+"\n")
}

func TestReplantRestampsMigration(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, migrationsDir, oldStamp), "-- lane\n")
	put(t, filepath.Join(wt, oldStampRef), `const m = "20190101000000_lane.sql" // 20190101000000_lane`+"\n")
	git(t, wt, "add", "-A")
	replaceMain(t, root, func() { put(t, filepath.Join(root, migrationsDir, mainStamp), "-- main\n") })

	conflict, err := r.relate(t.Context(), id)
	noErr(t, err)

	if len(conflict) != 0 {
		t.Fatalf("conflict %q", conflict)
	}

	event, comment := rebaseTexts(t, r, id)
	wantRestamped(t, wt, event, comment)
}

func TestLandRechecksRestampedMigration(t *testing.T) {
	t.Parallel()

	r, root, id := oldMigrationLane(t)
	wt := r.Worktree(id)
	main := git(t, root, "rev-parse", mainBranch)

	if _, err := r.land.Commit(t.Context(), id, "Add a migration", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v, want ErrMoved", err)
	}

	if got := git(t, root, "rev-parse", mainBranch); got != main {
		t.Errorf("main moved to %s", got)
	}

	wantRestamped(t, wt)
}

func TestRestampKeepsVerdictsAndLand(t *testing.T) {
	t.Parallel()

	r, root, id := oldMigrationLane(t)
	ctx := t.Context()
	item := tracker.Item{ID: id, Kind: tracker.KindIssue, State: tracker.StateWorking,
		Shape: tracker.Shape{Review: tracker.ReviewSonnet, Rounds: 1, Design: tracker.DesignNone, Land: tracker.LandTap}}
	read := func(steps []tracker.Step, asks ...tracker.Ask) *flow.Input {
		t.Helper()

		in := &flow.Input{Item: item, Steps: steps, Asks: asks, GateReplay: &tracker.GateReplay{}}
		noErr(t, r.treeFrom(ctx, in, r.readLane))
		in.Approved, in.Carried = r.approvedOf(ctx, in)

		return in
	}

	before := read(nil)
	ended := func(sid int64, step, result string) tracker.Step {
		return tracker.Step{ID: sid, Step: step, Result: result, Round: 1, Started: sid, Ended: sid,
			Tree: before.Tree, Base: before.Base}
	}
	code := ended(4, tracker.StepCode, tracker.ResDone)
	code.Output.DesignLines = []string{"the page"}
	steps := append(make([]tracker.Step, 0, 5), code, ended(5, tracker.StepChecks, tracker.ResPassed),
		ended(6, tracker.StepDesign, tracker.ResClean), ended(7, tracker.StepReview, tracker.ResClean))
	answered := landOn(1, 7, 100, "")

	if _, err := r.land.Commit(ctx, id, "Add a migration", laneChecks(t, r, id)); !errors.Is(err, ErrMoved) {
		t.Fatalf("land %v, want ErrMoved", err)
	}

	wantRestamped(t, r.Worktree(id))

	after := read(steps, answered)
	if after.Tree != before.Tree || after.Base != git(t, root, "rev-parse", mainBranch) {
		t.Fatalf("tree %q then %q on base %q", before.Tree, after.Tree, after.Base)
	}

	if d := flow.Next(after); !launchesChecks(&d) {
		t.Fatalf("after the restamp %+v, want checks", d)
	}

	again := ended(8, tracker.StepChecks, tracker.ResPassed)
	again.Base = after.Base

	if d := flow.Next(read(append(steps, again), answered)); d.Kind != flow.Land {
		t.Fatalf("after the checks %+v, want Land", d)
	}
}

func TestChangeHashIgnoresMigrationStamp(t *testing.T) {
	t.Parallel()

	patch := func(stamp, mode, body, ref string) string {
		name := migrationsDir + stamp + "_lane.sql"

		return "diff --git a/" + name + " b/" + name + "\n" + mode + "\n+++ b/" + name + "\n@@\n+" + body + "\n" +
			"diff --git a/x.go b/x.go\n@@\n+// " + ref + stamp + "_lane\n"
	}

	const added, changed = "new file mode 100644", "index 1..2"

	base := changeHash(patch("20190101000000", added, "a", ""), nil)

	for name, tc := range map[string]struct {
		patch string
		same  bool
	}{
		"another stamp":       {patch("20200101000000", added, "a", ""), true},
		"another body":        {patch("20200101000000", added, "b", ""), false},
		"another referencing": {patch("20200101000000", added, "a", "see "), false},
	} {
		if got := changeHash(tc.patch, nil) == base; got != tc.same {
			t.Errorf("%s: same hash %t, want %t", name, got, tc.same)
		}
	}

	old := patch("20190101000000", changed, "a", "")
	if got := stampless(old); got != old {
		t.Errorf("a patch adding no migration changed: %q", got)
	}
}

func TestSameReviewAcrossARestamp(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	lines := func(third, fifth string) string { return "1\n2\n" + third + "\n4\n" + fifth + "\n6\n7\n8\n9\n" }

	moveMain(t, root, "docs/ctx.md", lines("3", "5"))

	id := takeLane(t, r)
	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "docs", "ctx.md"), lines("3", "lane"))
	put(t, filepath.Join(wt, migrationsDir, oldStamp), "-- lane\n")

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	tree, base, _ := r.treeAndBase(ctx, &i)
	noErr(t, r.MarkReviewed(ctx, &i, 5))

	review := tracker.Step{ID: 5, Step: tracker.StepReview, Result: tracker.ResClean, Round: 1, Tree: tree, Base: base, Ended: 1}

	put(t, filepath.Join(root, migrationsDir, mainStamp), "-- main\n")
	moveMain(t, root, "docs/ctx.md", lines("main", "5"))
	noErr(t, r.refresh(ctx, id))

	if names := laneMigrations(t, wt); slices.Contains(names, oldStamp) {
		t.Fatalf("migrations %q, want a restamp", names)
	}

	in := &flow.Input{Item: i, Steps: []tracker.Step{review}}
	noErr(t, r.treeFrom(ctx, in, r.readLane))

	if in.Tree == tree || in.SameReview != review.ID {
		t.Fatalf("moved context and restamp: tree changed %t, same review %d", in.Tree != tree, in.SameReview)
	}
}

func TestLimitsOfKind(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	issue, part := flow.Limits{CheckFails: 3, CIFails: 2}, flow.Limits{CheckFails: 1, CIFails: 4}
	r = restub(r, f, &Config{Limits: issue, PartLimits: part}, nil)

	if got := r.FlowLimits(tracker.KindIssue); got != issue {
		t.Errorf("issue limits %+v, want %+v", got, issue)
	}

	if got := r.FlowLimits(tracker.KindPart); got != part {
		t.Errorf("part limits %+v, want %+v", got, part)
	}
}

// A step note is sent about its item and from its step.
func TestStepNoteNamesItsStep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := fileIssue(t, r)

	var about []bus.Topic

	stub(r).tell = func(_ context.Context, _, _ string, topic bus.Topic) { about = append(about, topic) }

	r.TellNotes(t.Context(), &tracker.Step{ID: 41, Item: id, Step: tracker.StepGroom, Role: tracker.RoleLead},
		[]tracker.Note{{Kind: "bug", Text: "reran"}})

	if len(about) != 1 || about[0].Item != id || about[0].Step != 41 {
		t.Errorf("topics %+v, want one about #%d from step 41", about, id)
	}
}

func skipOK(t *testing.T, r *Runner, id int64, step string) {
	t.Helper()

	noErr(t, r.SkipStep(t.Context(), id, step, "  not needed  "))

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if i.Extra.Skips[step] != "not needed" {
		t.Errorf("skips %v, want %s: not needed", i.Extra.Skips, step)
	}

	notes, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if !slices.ContainsFunc(notes, func(c tracker.Comment) bool {
		return strings.Contains(c.Body, "skipped the "+flow.StepWords(step)+" step: not needed")
	}) {
		t.Errorf("notes %+v, want the skip of %s", notes, step)
	}
}

func TestSkipStepStoppedReview(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	i := takePart(t, r)
	i.Shape.Review = tracker.ReviewSonnet
	noErr(t, r.t.SetShape(ctx, i.ID, &i.Shape))

	st := openStepOf(t, r, i.ID, tracker.StepReview, tracker.RoleReviewer)
	noErr(t, r.StopItem(ctx, i.ID, ""))

	if got := r.runOf(ctx, &i); got != tracker.RunStop {
		t.Fatalf("stopped part's run is %q, want stop", got)
	}

	skipOK(t, r, i.ID, tracker.StepReview)

	steps, err := r.t.Steps(ctx, i.ID, 0)
	noErr(t, err)

	if last := steps[len(steps)-1]; last.ID == st.ID || last.Result != tracker.ResSkipped || last.Role != tracker.RolePatrol {
		t.Errorf("last step %+v, want a new skipped row", last)
	}

	if got := stateOf(t, r, i.ID); got != tracker.StateWorking {
		t.Errorf("part %s after the skip, want working", got)
	}
}

// unrunReview answers every review with a clean mr answer that carries the unrun checks; the issues it files stop at a question.
func unrunReview(f *fakeSessions, unrun ...tracker.Unrun) {
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = ans(tracker.ResQuestion, &tracker.Output{Report: "?"})
	f.answers[tracker.RoleReviewer] = func(string) (answer, func()) {
		a := mrReview()
		a.Result, a.Unrun = contract.VerdictApprove, unrun

		return a, nil
	}
}

// unrunIssues are the friction issues filed for checks the reviewer could not run.
func unrunIssues(t *testing.T, r *Runner) []tracker.Item {
	t.Helper()

	list, err := r.t.List(t.Context(), tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	noErr(t, err)

	return slices.DeleteFunc(list, func(i tracker.Item) bool {
		return !strings.HasPrefix(i.Title, "Let the reviewer run its checks in ")
	})
}

func TestReviewStoresUnrun(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelComment)
	want := tracker.Unrun{Repo: "g/svc", Check: "make test", Cause: "no docker in the review worktree"}
	unrunReview(f, want)

	id := fileReview(t, r, 1, fr.head)

	ticks(t, r, 6)

	if s := lastStep(t, r, id, tracker.StepReview); !slices.Equal(s.Output.Unrun, []tracker.Unrun{want}) {
		t.Fatalf("review step output %+v, want unrun %v stored", s.Output, want)
	}
}

func TestReviewFilesUnrunOnce(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.answers[tracker.RoleSteward] = ans(tracker.ResWontfix, &tracker.Output{Report: "later", Unsure: true})
	out := cleanReview(contract.ModeIssue)
	out.Report = "read it"
	out.Unrun = []tracker.Unrun{
		{Repo: "g/svc", Check: "make test", Cause: "no docker"},
		{Repo: " g/svc", Check: "make lint", Cause: "no docker "},
		{Repo: "g/svc", Check: "make e2e", Cause: contract.UnrunNoCI},
	}
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &out)

	review := func() int64 {
		id := takeLane(t, r)
		put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n")

		_, tree, err := r.state(t.Context(), id)
		noErr(t, err)

		endRound(t, r, id, tracker.StepGroom, tracker.RoleLead, tracker.ResGroomed, "", groomed("docs/a.md"))
		endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Fix docs typo"})
		endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
		ticks(t, r, 4)

		return id
	}

	id := review()

	got := unrunIssues(t, r)
	if len(got) != 1 || got[0].Title != "Let the reviewer run its checks in g/svc: no docker" ||
		got[0].Category != tracker.CategoryFriction || got[0].Origin != tracker.OriginSteward ||
		!strings.Contains(got[0].Body, "make test") || !strings.Contains(got[0].Body, "make lint") ||
		strings.Contains(got[0].Body, "make e2e") || !strings.Contains(got[0].Body, fmt.Sprintf("#%d", id)) {
		t.Fatalf("issues %+v, want one friction issue naming repo, cause and both checks", got)
	}

	if s := lastStep(t, r, id, tracker.StepReview); !strings.Contains(s.Output.Report, "g/svc `make e2e`") ||
		strings.Contains(s.Output.Report, "make lint") {
		t.Fatalf("report %q, want only the check no MR CI job runs", s.Output.Report)
	}

	review()

	if got = unrunIssues(t, r); len(got) != 1 {
		t.Fatalf("second review left %d issues while the first is open, want 1", len(got))
	}

	if n := len(f.prompts[tracker.RoleReviewer]); n != 2 {
		t.Fatalf("%d reviewer runs, want one for each review", n)
	}
}

// answeringReviewer files a review at level whose reviewer finds one thing, holds it against a refute and answers every
// question with a reply; each session leaves a conversation named after it.
func answeringReviewer(t *testing.T, level string) (r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	r, f, fr := reviewRunner(t, level)
	f.rows = map[string]*session.Session{}

	one := contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test for the retry", Confidence: 90}

	f.answers[tracker.RoleReviewer] = func(name string) (answer, func()) {
		f.rows[name] = &session.Session{Name: name, State: session.StateEnded, ClaudeID: "convo-" + name}

		prompts := f.prompts[tracker.RoleReviewer]
		last := prompts[len(prompts)-1]

		switch {
		case strings.Contains(last, "Mode: answer."):
			return answer{Result: tracker.ResDone, Report: "the retry is untested"}, nil
		case strings.Contains(last, "Refute:"):
			return answer{Result: tracker.ResFindings, Report: "it holds"}, nil
		}

		return mrReview(one), nil
	}

	return r, f, fileReview(t, r, 1, fr.head)
}

// reviewerRuns are the reviewer's sessions in the order they ran.
func reviewerRuns(f *fakeSessions) []session.Session {
	return slices.DeleteFunc(slices.Clone(f.launched), func(s session.Session) bool { return !strings.Contains(s.Name, ":reviewer:") })
}

func userSays(t *testing.T, r *Runner, id int64, text string) int64 {
	t.Helper()

	cid, err := r.t.AddComment(t.Context(), id, tracker.AuthorUser, text, 0)
	noErr(t, err)

	return cid
}

const guideText = "Prefer the short word."

// guided gives the runner a writing guide and the languages of its texts.
func guided(r *Runner) {
	stub(r).texts = func() flow.Texts {
		return flow.Texts{Guide: guideText, Team: "German"}
	}
}

// wantReplied checks the conversation holds a reviewer reply to each comment and nothing is left unanswered.
func wantReplied(t *testing.T, r *Runner, id int64, comments ...int64) {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	replied := map[int64]bool{}

	for _, c := range cs {
		if c.Author == tracker.RoleReviewer {
			replied[c.ReplyTo] = true
		}
	}

	for _, c := range comments {
		if !replied[c] {
			t.Fatalf("conversation %+v holds no reply to comment %d", cs, c)
		}
	}

	if open := tracker.Unanswered(cs); len(open) != 0 {
		t.Fatalf("unanswered %+v, want none", open)
	}
}

// The review case of the prompt goldens: a review through its comment rule, its edit and one answer.
func TestAnswerPostsTheEditorsReply(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t, tracker.LevelComment)
	guided(r)

	f.answers[tracker.RoleEditor] = editorWith(f, func(s string) string { return "ED: " + s })

	ticks(t, r, 8)

	asked := userSays(t, r, id, "why is the retry a should?")
	ticks(t, r, 4)
	wantReplied(t, r, id, asked)

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if len(cs) != 2 || cs[1].Body != "ED: the retry is untested" {
		t.Fatalf("conversation %+v, want the editor's reply", cs)
	}

	ps := f.prompts[tracker.RoleEditor]
	last := ps[len(ps)-1]

	if !strings.Contains(last, "<guide>\n"+guideText+"\n</guide>") || !strings.Contains(last, "the retry is untested") ||
		!strings.Contains(last, "why is the retry a should?") || !strings.Contains(last, "German") {
		t.Fatalf("answer-edit prompt %q", last)
	}

	if s := lastStep(t, r, id, tracker.StepAnswer); s.Output.Reply != "the retry is untested" || s.Output.Report == s.Output.Reply {
		t.Fatalf("answer step %+v: it keeps the raw reply and posts nothing", s.Output)
	}

	wantReviewPrompts(t, r, f)
}

func TestAnswerLeavesTheReviewAsItStands(t *testing.T) {
	t.Parallel()

	r, f, id := answeringReviewer(t, tracker.LevelReview)

	var told []string

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	ticks(t, r, 4)

	if i, _ := r.t.Get(t.Context(), id); i.State != tracker.StateAsking {
		t.Fatalf("review %s, want asking with its pick open", i.State)
	}

	userSays(t, r, id, "which of these is worst?")
	ticks(t, r, 4)

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if i, _ := r.t.Get(t.Context(), id); i.State != tracker.StateAsking || len(cs) != 2 || len(told) != 0 {
		t.Fatalf("review %s, %d comments, told %q: want the pick open and the question answered", i.State, len(cs), told)
	}

	openAsk(t, r, id, tracker.ActPost)

	runs := len(reviewerRuns(f))
	stub(r).aliveFn = func(*session.Session) bool { return true }

	userSays(t, r, id, "and this one?")
	ticks(t, r, 1)
	noErr(t, r.StopItem(t.Context(), id, ""))

	stub(r).aliveFn = nil

	ticks(t, r, 3)

	if i, _ := r.t.Get(t.Context(), id); i.State != tracker.StateAsking || len(reviewerRuns(f)) != runs+1 {
		t.Fatalf("review %s after %d runs, want asking and one answer started", i.State, len(reviewerRuns(f))-runs)
	}

	openAsk(t, r, id, tracker.ActPost)

	if len(told) != 1 || !strings.Contains(told[0], fmt.Sprintf("#%d needs you: user comment", id)) {
		t.Fatalf("told %q, want the inspector told once of a comment on #%d", told, id)
	}
}

// laneGitCeilings: git per tick of steward, lead, worktree, coder, checks, land, the lane key and main head read from
// the ref files. Land's 14 counts forwardMain's `rev-parse --verify` and the gitlink `diff-tree`.
var laneGitCeilings = [...]int{0, 0, 1, 2, 5, 14}

func TestLaneGitCallsPerStep(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	r.addLane = checkout.Add // the ceilings count its call

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
			func() {
				doc := filepath.Join(r.Worktree(id), "docs", "a.md")
				put(t, doc, "b\n")

				// A future mtime keeps the entry racy: every `git add` rewrites the index, whatever the wall clock.
				later := time.Now().Add(time.Hour)
				noErr(t, os.Chtimes(doc, later, later))
			}
	}

	var (
		mu    sync.Mutex
		count int
		kinds = map[string]int{}
	)

	h := proc.NewHost()
	ctx := proc.With(t.Context(), h)

	stop := h.TraceGit(func(dir string, args []string) {
		if !strings.HasPrefix(dir, root) {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		count++
		kinds[args[0]]++
	})
	defer stop()

	for tick, limit := range laneGitCeilings {
		ran := len(f.ran)

		ticksIn(ctx, t, r, 1)

		mu.Lock()
		got := count
		t.Logf("tick %d (%s): %d git calls, at most %d: %v", tick+1, strings.Join(f.ran[ran:], "+"), got, limit, kinds)
		count, kinds = 0, map[string]int{}
		mu.Unlock()

		if got > limit {
			t.Errorf("tick %d ran %d git calls, want at most %d", tick+1, got, limit)
		}
	}
}

func TestAddPrompt(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		d    flow.Decision
		want []string
	}{
		{"plan", flow.Decision{Step: tracker.StepPlan, Add: []string{"a.go", "b.go"}}, []string{"plan's `files`", "a.go, b.go"}},
		{"groom", flow.Decision{Step: tracker.StepGroom, Add: []string{"a.go"}}, []string{"groom's `fix`", "a.go"}},
		{"none", flow.Decision{Step: tracker.StepPlan}, nil},
	} {
		got := addPrompt(&c.d)
		if len(c.want) == 0 && got != "" {
			t.Errorf("%s: %q, want empty", c.name, got)
		}

		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", c.name, got, w)
			}
		}
	}
}

// stubRole is the feature the stub gates give for role.
func stubRole(role string) string { return "stub-" + role }
