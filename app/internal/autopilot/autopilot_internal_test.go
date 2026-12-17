package autopilot

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/forge"
	"patrol/internal/gitlab"
	"patrol/internal/instruction"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
)

func sh(t *testing.T, dir, script string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "sh", "-ec", script)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	cmd.Env = append(cmd.Env, proc.Unsigned()...)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %s", script, out)
	}

	return strings.TrimSpace(string(out))
}

// setup is a repo x with origin, a card A-1 whose row x/A-1 has an MR, and the branch's worktree with one commit pushed.
func setup(t *testing.T) (a *Autopilot, repoDir, wtDir string) {
	t.Helper()

	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && echo a > a && git add a && git commit -q -m base && git push -q origin main && git remote set-head origin main
git worktree add -q -b A-1 .claude/worktrees/A-1 main
cd .claude/worktrees/A-1 && echo b > b && git add b && git commit -q -m feature && git push -q origin A-1`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	sessions := session.New(p, db)
	tk := tasks.New(p, db, sessions, nil, cards)
	ctx := t.Context()

	err = cards.Create(ctx, &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "A-1", URL: "https://g/x/-/merge_requests/1"}}}, "goal\n")
	if err != nil {
		t.Fatal(err)
	}

	sh(t, p.Work, "git init -q && git add -A && git commit -q -m init")

	a = New(p, db, cards, tk, sessions, nil, instruction.New(p, db, sessions))
	a.traceRetryWait = 0

	return a, filepath.Join(dir, "repos", "x"), filepath.Join(dir, "repos", "x", ".claude", "worktrees", "A-1")
}

func mr(state string) *mrwatch.MR {
	return &mrwatch.MR{URL: "https://g/x/-/merge_requests/1", Key: "A-1", Repo: "x", Branch: "A-1", State: state}
}

func TestRebased(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)

	// GitLab rebases the MR onto a new main commit: same patch, new commits.
	sh(t, R, `git checkout -q main && echo c > c && git add c && git commit -q -m other && git push -q origin main
git checkout -q -b tmp origin/A-1 && git rebase -q main && git push -q -f origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)

	note, res := a.rebased(t.Context(), mr("opened"))
	if res != followed || note != "rebased on GitLab; the local branch follows it" {
		t.Fatalf("rebase not followed: %q", note)
	}

	if got, want := sh(t, W, "git rev-parse HEAD"), sh(t, R, "git rev-parse origin/A-1"); got != want {
		t.Errorf("HEAD %s, want %s", got, want)
	}

	// Someone else's change on the branch stays for the planner.
	sh(t, R, `git checkout -q -b tmp origin/A-1 && echo d > d && git add d && git commit -q -m theirs && git push -q origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)

	note, res = a.rebased(t.Context(), mr("opened"))
	if res != differ || note != "" {
		t.Errorf("a foreign commit: %q outcome %v", note, res)
	}
}

func TestHandleCatchesUpOnce(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)
	ctx := t.Context()

	sh(t, R, `git checkout -q main && echo c > c && git add c && git commit -q -m other && git push -q origin main
git checkout -q -b tmp origin/A-1 && git rebase -q main && git push -q -f origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)

	head := sh(t, R, "git rev-parse origin/A-1")
	pass := func() *mrwatch.MR {
		m := mr("opened")
		m.SHA, m.FullSHA, m.Local = head[:10], head, sh(t, W, "git rev-parse --short=10 HEAD")

		return m
	}

	// An uncommitted file blocks quietly; the same head and blocker is not checked again.
	sh(t, W, "echo wip > wip")

	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Fatalf("announced while dirty: %+v", out)
	}

	if _, ok := a.seen["A-1/x/A-1"]; !ok {
		t.Fatal("check not remembered")
	}

	sh(t, W, "rm wip")

	out := a.Handle(ctx, pass(), nil)
	if len(out) != 1 || out[0].Action || out[0].Text != "!1 x rebased on GitLab; the local branch follows it" {
		t.Fatalf("not followed once clear: %+v", out)
	}

	if got := sh(t, W, "git rev-parse HEAD"); got != head {
		t.Errorf("HEAD %s, want %s", got, head)
	}

	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Errorf("announced twice: %+v", out)
	}
}

func TestHandleForeignBlockedReason(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)
	ctx := t.Context()

	sh(t, R, `git checkout -q main && echo c > c && git add c && git commit -q -m other && git push -q origin main
git checkout -q -b tmp origin/A-1 && git rebase -q main && git push -q -f origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)
	sh(t, W, "echo wip > wip")

	ev := []mrwatch.Event{{Action: true, Kind: mrwatch.KindForeign, Text: "!1 x: new commits"}}
	pass := func() *mrwatch.MR {
		m := mr("opened")
		m.SHA, m.Local = "x", "y"

		return m
	}

	out := a.Handle(ctx, pass(), ev)
	if len(out) != 1 || out[0].Text != "!1 x: new commits (not followed yet: uncommitted changes)" || !out[0].Action {
		t.Fatalf("no reason in %+v", out)
	}

	// Handle already told this head; the pass adds nothing.
	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Errorf("announced beside the event: %+v", out)
	}
}

func TestHandleForeignWithoutReason(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)

	sh(t, R, `git checkout -q -b tmp origin/A-1 && echo d > d && git add d && git commit -q -m theirs && git push -q origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)

	// A blocker does not matter while the patches differ.
	sh(t, W, "echo wip > wip")

	out := a.Handle(t.Context(), mr("opened"), []mrwatch.Event{{Kind: mrwatch.KindForeign, Text: "!1 x: new commits"}})
	if len(out) != 1 || out[0].Text != "!1 x: new commits" {
		t.Errorf("foreign event changed: %+v", out)
	}
}

func TestFinish(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)
	ctx := t.Context()

	if err := os.WriteFile(filepath.Join(a.paths.Work, "tasks", "A-1", "plan-x-A-1.md"), []byte("p"), 0o600); err != nil {
		t.Fatal(err)
	}

	sh(t, W, "echo e > e && git add e && git commit -q -m unpushed")

	if note := a.finish(ctx, mr("merged")); !strings.Contains(note, "unpushed") {
		t.Fatalf("unpushed work removed: %q", note)
	}

	sh(t, W, "git push -q origin A-1")

	if note := a.finish(ctx, mr("merged")); note != "worktree and branch removed" {
		t.Fatalf("note %q", note)
	}

	checkFinished(t, a, R, W)
}

// A branch the repo's main checkout stands on stays, with its checkout named, until the checkout moves off it.
func TestCleanKeepsBranchCheckedOutInMainCheckout(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)
	ctx := t.Context()

	sh(t, R, "git worktree remove .claude/worktrees/A-1 && git checkout -q A-1")

	note := a.finish(ctx, mr("merged"))
	if !strings.HasPrefix(note, "branch kept: checked out at ") {
		t.Fatalf("note %q", note)
	}

	sh(t, R, "git rev-parse --verify refs/heads/A-1")

	if got := sh(t, R, "git symbolic-ref HEAD"); got != "refs/heads/A-1" {
		t.Errorf("HEAD %q", got)
	}

	sh(t, R, "git rev-parse --verify HEAD")

	sh(t, R, "git checkout -q main")
	a.Sweep(ctx)

	checkFinished(t, a, R, W)
}

func checkFinished(t *testing.T, a *Autopilot, repoDir, wtDir string) {
	t.Helper()

	ctx := t.Context()

	if _, err := os.Stat(wtDir); err == nil {
		t.Error("worktree kept")
	}

	if out := sh(t, a.paths.Work, "git status --porcelain"); out != "" {
		t.Errorf("card changes uncommitted: %q", out)
	}

	if _, err := os.Stat(filepath.Join(a.paths.Work, "tasks", "A-1", "plan-x-A-1.md")); err == nil {
		t.Error("plan kept")
	}

	if sh(t, repoDir, "git branch --list A-1") != "" {
		t.Error("branch kept")
	}

	c, err := a.cards.Read(ctx, "A-1")
	if err != nil || len(c.Worktrees) != 0 || len(c.Done) != 1 {
		t.Errorf("card %+v %v", c, err)
	}
}

func TestPushed(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)
	ctx := t.Context()
	m := mr("opened")
	m.FullSHA = "bbb"

	if err := a.tasks.Log(ctx, "A-1", "push", "x A-1 aaa"); err != nil {
		t.Fatal(err)
	}

	if a.pushed(ctx, m) {
		t.Error("a pipeline after a rebase waits for the planner")
	}

	m.FullSHA = "aaa"
	if !a.pushed(ctx, m) {
		t.Error("a pipeline on patrol's push is not the planner's")
	}
}

func TestAllowedFailures(t *testing.T) {
	t.Parallel()

	rt := roundTrip(func(path string) string {
		if strings.Contains(path, "/pipelines/9/") {
			return `[{"name":"trivy"},{"name":"lint"}]`
		}

		return `[]`
	})

	a := &Autopilot{gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: rt})}
	ctx := t.Context()

	tests := []struct {
		pipeline int64
		want     string
	}{{9, "allowed to fail: trivy, lint"}, {8, ""}, {0, ""}}

	for _, tt := range tests {
		m := &mrwatch.MR{ProjectID: 1, PipelineID: tt.pipeline}
		if got := a.allowedFailures(ctx, m); got != tt.want {
			t.Errorf("pipeline %d: %q, want %q", tt.pipeline, got, tt.want)
		}
	}
}

// infraJobs serves one job failed on infrastructure and counts its retries.
func infraJobs(retries *int) roundTrip {
	return func(path string) string {
		switch {
		case strings.HasSuffix(path, "/jobs/5/retry"):
			*retries++

			return `{}`
		case strings.HasSuffix(path, "/jobs/5/trace"):
			return "boom"
		}

		return `[{"id":5,"name":"build","failure_reason":"runner_system_failure"}]`
	}
}

func TestCIFailedInfraRetryOnce(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	retries := new(int)
	a.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: infraJobs(retries)})

	ctx := t.Context()
	m := mr("opened")
	m.ProjectID, m.PipelineID, m.Pipeline = 1, 9, new("failed")

	if note, _, info := a.ciFailed(ctx, m); !info || !strings.HasPrefix(note, "infrastructure: retried") {
		t.Fatalf("first failure: %q info %v", note, info)
	}

	if m.Pipeline == nil || *m.Pipeline != "running" || *retries != 1 {
		t.Fatalf("after the retry: pipeline %v, retries %d", m.Pipeline, *retries)
	}

	m.Pipeline = new("failed")

	note, _, info := a.ciFailed(ctx, m)
	if info || !strings.Contains(note, "; logs ") || *retries != 1 {
		t.Errorf("second failure: %q info %v retries %d", note, info, *retries)
	}

	if _, err := os.Stat(filepath.Join(a.paths.Work, "tasks", "A-1", "ci-5.log")); err != nil {
		t.Errorf("log not saved: %v", err)
	}
}

func TestSaveTraceRedacts(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	trace := "step 1\nexport T=" + "glpat" + "-abcDEF123\nstep 2 " + helmBusy + "\n"
	a.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: roundTrip(func(string) string { return trace })})

	m := mr("opened")
	m.ProjectID = 1

	file, busy := a.saveTrace(t.Context(), m, 5)
	if file == "" || !busy {
		t.Fatalf("file %q busy %v", file, busy)
	}

	got, err := os.ReadFile(filepath.Join(a.paths.Work, "tasks", "A-1", "ci-5.log"))
	if err != nil {
		t.Fatal(err)
	}

	if want := "step 1\nexport T=[redacted]\nstep 2 " + helmBusy + "\n"; string(got) != want {
		t.Errorf("saved %q, want %q", got, want)
	}
}

func TestSaveTraceRetriesEmpty(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	calls := 0
	a.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: roundTrip(func(string) string {
		calls++
		if calls == 1 {
			return " \n"
		}

		return "boom"
	})})

	m := mr("opened")
	m.ProjectID = 1

	file, _ := a.saveTrace(t.Context(), m, 5)
	if file == "" || calls != 2 {
		t.Fatalf("file %q after %d calls", file, calls)
	}

	if got, err := os.ReadFile(filepath.Join(a.paths.Work, "tasks", "A-1", "ci-5.log")); err != nil || string(got) != "boom" {
		t.Errorf("saved %q: %v", got, err)
	}
}

func TestSaveTraceEmptyNoFile(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	calls := 0
	a.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: roundTrip(func(path string) string {
		if strings.HasSuffix(path, "/trace") {
			calls++

			return "  "
		}

		return `[{"id":5,"name":"build","failure_reason":"script_failure"}]`
	})})

	var said []string

	a.say = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }

	m := mr("opened")
	m.ProjectID = 1

	names, logs := a.describeJobs(t.Context(), m, []forge.Job{{ID: 5, Name: "build", FailureReason: "script_failure"}})
	if len(logs) != 0 || calls != traceAttempts || !strings.Contains(names[0], "[trace unavailable]") {
		t.Errorf("names %q logs %q calls %d", names, logs, calls)
	}

	if _, err := os.Stat(filepath.Join(a.paths.Work, "tasks", "A-1", "ci-5.log")); err == nil {
		t.Error("an empty trace was written")
	}

	if len(said) != 1 || !strings.Contains(said[0], "job 5") {
		t.Errorf("journal lines %q", said)
	}
}

func TestCIFailedToldOncePerJobSet(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	job := 5
	a.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: roundTrip(func(path string) string {
		if strings.HasSuffix(path, "/trace") {
			return "boom"
		}

		return `[{"id":` + strconv.Itoa(job) + `,"name":"test","failure_reason":"script_failure"}]`
	})})

	ctx := t.Context()
	m := mr("opened")
	m.ProjectID, m.PipelineID, m.Pipeline = 1, 9, new("failed")

	if _, _, info := a.ciFailed(ctx, m); info {
		t.Fatal("first failure only journaled")
	}

	if note, _, info := a.ciFailed(ctx, m); !info || !strings.HasPrefix(note, "already reported") {
		t.Errorf("same jobs again: %q info %v", note, info)
	}

	job = 6

	if note, _, info := a.ciFailed(ctx, m); info {
		t.Errorf("rerun with other jobs only journaled: %q", note)
	}
}

type roundTrip func(path string) string

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(f(r.URL.Path))), Header: http.Header{}, Request: r}, nil
}

func TestHandleReportsBlockedHeadThatDiffers(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)
	ctx := t.Context()

	sh(t, R, `git checkout -q main && echo c > c && git add c && git commit -q -m other && git push -q origin main
git checkout -q -b tmp origin/A-1 && git rebase -q main && git push -q -f origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)

	head := sh(t, R, "git rev-parse origin/A-1")
	pass := func() *mrwatch.MR {
		m := mr("opened")
		m.SHA, m.FullSHA, m.Local = head[:10], head, sh(t, W, "git rev-parse --short=10 HEAD")

		return m
	}

	sh(t, W, "echo wip > wip")

	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Fatalf("announced while dirty: %+v", out)
	}

	// A local commit on the old base makes the patches differ once the tree is clean.
	sh(t, W, "git add wip && git commit -q -m local")

	out := a.Handle(ctx, pass(), nil)
	if len(out) != 1 || !out[0].Action || out[0].Text != "!1 x has commits the local branch lacks" {
		t.Fatalf("not reported: %+v", out)
	}

	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Errorf("reported twice: %+v", out)
	}
}

func TestHandleOwnHeadThatDiffersRaisesNothing(t *testing.T) {
	t.Parallel()
	a, R, W := setup(t)
	ctx := t.Context()

	sh(t, R, `git checkout -q main && echo c > c && git add c && git commit -q -m other && git push -q origin main
git checkout -q -b tmp origin/A-1 && git rebase -q main && git push -q -f origin tmp:A-1 && git checkout -q main && git branch -q -D tmp`)

	head := sh(t, R, "git rev-parse origin/A-1")
	pass := func() *mrwatch.MR {
		m := mr("opened")
		m.SHA, m.FullSHA, m.Local, m.Own = head[:10], head, sh(t, W, "git rev-parse --short=10 HEAD"), true

		return m
	}

	sh(t, W, "echo wip > wip")

	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Fatalf("announced while dirty: %+v", out)
	}

	sh(t, W, "git add wip && git commit -q -m local")

	if out := a.Handle(ctx, pass(), nil); len(out) != 0 {
		t.Fatalf("own head reported: %+v", out)
	}
}

func TestCatchUpRetriesAfterError(t *testing.T) {
	t.Parallel()
	a, _, W := setup(t)
	ctx := t.Context()

	sh(t, W, "git remote set-url origin /nonexistent")

	m := mr("opened")
	m.SHA, m.Local = "aaaaaaaaaa", "bbbbbbbbbb"

	if out := a.Handle(ctx, m, nil); len(out) != 0 {
		t.Fatalf("announced on a fetch error: %+v", out)
	}

	if _, ok := a.seen["A-1/x/A-1"]; ok {
		t.Error("a fetch error was recorded")
	}
}

func TestCIFailedRetriesBusyHelmRelease(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	retries := new(int)
	a.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gitlab.test", TokenCommand: []string{"echo", "t"}, Timeout: time.Minute, Parallel: 1}, &http.Client{Transport: roundTrip(func(path string) string {
		switch {
		case strings.HasSuffix(path, "/trace"):
			return "Error: UPGRADE FAILED: another operation (install/upgrade/rollback) is in progress"
		case strings.HasSuffix(path, "/retry"):
			*retries++
		}

		return `[{"id":5,"name":"deploy","failure_reason":"script_failure"}]`
	})})

	m := mr("opened")
	m.ProjectID, m.PipelineID, m.Pipeline = 1, 9, new("failed")

	if note, _, info := a.ciFailed(t.Context(), m); !info || !strings.HasPrefix(note, "infrastructure: retried") || *retries != 1 {
		t.Fatalf("note %q info %v retries %d", note, info, *retries)
	}
}

func TestInfraReasonsAreConfigured(t *testing.T) {
	t.Parallel()
	a, _, _ := setup(t)

	jobs := []forge.Job{{FailureReason: "api_failure"}}
	if !a.infraOnly(jobs) {
		t.Fatal("api_failure is an infrastructure reason by default")
	}

	a.SetInfraReasons([]string{"my_reason"})

	if a.infraOnly(jobs) || !a.infraOnly([]forge.Job{{FailureReason: "my_reason"}}) {
		t.Error("the configured reasons replace the default list")
	}
}
