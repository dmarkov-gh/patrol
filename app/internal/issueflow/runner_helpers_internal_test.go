package issueflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/awake"
	"patrol/internal/bus"
	"patrol/internal/flowtest"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/repotest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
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
	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, CausedBy: "unknown"}
	for _, p := range fix {
		g.Fix = append(g.Fix, tracker.Fix{Path: p, Change: "edit"})

		if tracker.DesignPath(p) && !g.HasPageLine() {
			g.DoneWhen = append(g.DoneWhen, tracker.DoneLine{Text: "shows", By: tracker.ByPage, Route: "#/a", See: "it"})
		}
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
