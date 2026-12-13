package patrol

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/areachat"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// treeChatPatrol is agentRoot with a file for the coder, the repo's settings and a runner.
func treeChatPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := agentRoot(t)
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "agents", "coder.md"), []byte("---\nname: coder\n---\n"), 0o600))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600))

	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	return p
}

// coderChatRun is the coder's last chat run and its launch script; the session has no cmux to start in, so the run
// has ended by then.
func coderChatRun(t *testing.T, p *Patrol) (run area.Run, launch string) {
	t.Helper()

	runs, err := p.areaRuns().Of(t.Context(), agentCoder, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("coder runs %+v, %v", runs, err)
	}

	data, err := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName(agentCoder)+".zsh"))
	noErr(t, err)

	return runs[0], string(data)
}

func TestOpenWorktreeChat(t *testing.T) {
	t.Parallel()

	for name, browser := range map[string]bool{"no browser": false, "browser": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := treeChatPatrol(t)
			_ = p.areaChats().OpenWorktreeChat(t.Context(), "feat/x", tracker.Tier{}, browser)

			run, launch := coderChatRun(t, p)
			tree := issueflow.SketchDir(p.paths.Work, run.ID)
			rel := fmt.Sprintf("_work/issues/lanes/s%d", run.ID)

			if run.Sketch != " --worktree "+rel || !strings.Contains(launch, "/agent-chat coder") || !strings.Contains(launch, "--worktree "+rel) {
				t.Errorf("run words %q, launch:\n%s", run.Sketch, launch)
			}

			if !strings.Contains(launch, "Edit(/"+filepath.Join(tree, ".mcp.json")+")") || strings.Contains(launch, "Edit(/"+tree+"/**)") {
				t.Errorf("the launch does not keep the writes to the worktree:\n%s", launch)
			}

			if got := strings.Contains(launch, fmt.Sprintf("runs/chat-%d", run.ID)); got != browser {
				t.Errorf("the launch names the run folder: %t, want %t", got, browser)
			}

			if got := strings.Contains(launch, "mcp__browser__*"); got == browser {
				t.Errorf("the browser tools are dropped: %t, want %t", got, !browser)
			}
		})
	}
}

func TestOpenWorktreeChatBusy(t *testing.T) {
	t.Parallel()

	p := treeChatPatrol(t)

	open, err := p.areaRuns().Start(t.Context(), agentCoder, area.KindChat, "h", nil)
	noErr(t, err)

	if err = p.areaChats().OpenWorktreeChat(t.Context(), "", tracker.Tier{}, false); !errors.Is(err, area.ErrBusy) {
		t.Fatalf("a worktree chat beside run #%d: %v, want ErrBusy", open.ID, err)
	}

	if _, serr := os.Stat(filepath.Join(p.paths.Work, "issues", "lanes")); serr == nil {
		t.Error("a refused worktree chat added a worktree")
	}

	if err = p.areaChats().OpenWorktreeChat(t.Context(), "main", tracker.Tier{}, false); !errors.Is(err, issueflow.ErrChatBranch) {
		t.Errorf("a worktree chat on an existing branch: %v, want ErrChatBranch", err)
	}

	p.runner = nil

	if err = p.areaChats().OpenWorktreeChat(t.Context(), "", tracker.Tier{}, false); !errors.Is(err, areachat.ErrAgentChat) {
		t.Errorf("a worktree chat without a runner: %v, want areachat.ErrAgentChat", err)
	}
}

func TestAgentLaunchWorktreeChat(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ arg, model string }{
		{"", ""}, {"feat/x model=opus browser=cmux", "opus"}, {"model=sonnet effort=low", "sonnet"}, {"browser=none", ""},
	} {
		t.Run(cmp.Or(c.arg, "empty"), func(t *testing.T) {
			t.Parallel()

			p := treeChatPatrol(t)

			err := p.agentLaunch(t.Context(), cmdWorktreeChat, c.arg)
			if err != nil && (strings.Contains(err.Error(), "bad argument") || errors.Is(err, session.ErrPick)) {
				t.Fatalf("worktree-chat %q: %v", c.arg, err)
			}

			run, launch := coderChatRun(t, p)
			if !strings.HasPrefix(run.Sketch, " --worktree ") || c.model != "" && !strings.Contains(launch, c.model) {
				t.Errorf("worktree-chat %q: run words %q, launch:\n%s", c.arg, run.Sketch, launch)
			}

			if got, want := strings.Contains(launch, fmt.Sprintf("runs/chat-%d", run.ID)), strings.Contains(c.arg, "cmux"); got != want {
				t.Errorf("worktree-chat %q: browser %t, want %t", c.arg, got, want)
			}
		})
	}
}

func TestAgentLaunchWorktreeChatRefused(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"browser=chrome", "feat/x session=new", "a b"} {
		p := treeChatPatrol(t)

		if err := p.agentLaunch(t.Context(), cmdWorktreeChat, bad); err == nil {
			t.Errorf("worktree-chat %q ran", bad)
		}

		if n := areaRunCount(t, p, agentCoder); n != 0 {
			t.Errorf("worktree-chat %q started %d runs", bad, n)
		}
	}
}

// coderChat is the coder's chat run open on a live session, on a worktree of branch feat/x with app/ and ui/ edits.
func coderChat(t *testing.T, p *Patrol) (area.Run, *session.Session, string) {
	t.Helper()

	ctx, name := t.Context(), session.AgentChatName(agentCoder)

	run, err := p.areaRuns().Start(ctx, agentCoder, area.KindChat, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, name))

	wt, err := p.runner.AddSketch(ctx, run.ID, "feat/x")
	noErr(t, err)

	for _, f := range []string{"app/x.go", "ui/y.txt"} {
		noErr(t, os.MkdirAll(filepath.Dir(filepath.Join(wt, f)), 0o755))
		noErr(t, os.WriteFile(filepath.Join(wt, f), []byte("x\n"), 0o600))
	}

	s := &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: p.paths.Root, PID: fakeClaude(t, t.TempDir())}
	noErr(t, p.sessions.Put(ctx, s))

	return run, s, wt
}

// wantTreeGone expects the worktree wt and branch feat/x to be gone.
func wantTreeGone(t *testing.T, p *Patrol, wt string) {
	t.Helper()

	if _, err := os.Stat(wt); err == nil {
		t.Error("the chat worktree stayed")
	}

	if out, err := proc.Git(t.Context(), p.paths.Root, "branch", "--list", "feat/x"); err != nil || out != "" {
		t.Errorf("the chat branch stayed: %q, %v", out, err)
	}
}

// settleClosed settles the closed chat and expects no run left open.
func settleClosed(t *testing.T, p *Patrol) {
	t.Helper()

	if busy, err := p.areaRunner().SettleRuns(t.Context()); err != nil || len(busy) != 0 {
		t.Fatalf("busy %v, %v after the chat closed", busy, err)
	}
}

// wantChatIssue expects issue id to carry the result's title, filed from the user.
func wantChatIssue(t *testing.T, p *Patrol, id int64) {
	t.Helper()

	i, err := p.tracker.Get(t.Context(), id)
	noErr(t, err)

	if i.Title != "Retry on lock" || i.Origin != tracker.OriginUser || i.Category != tracker.CategoryFriction {
		t.Errorf("issue %+v, want the result's title, from the user", i)
	}
}

func TestSettleWorktreeChat(t *testing.T) {
	t.Parallel()

	p := treeChatPatrol(t)
	ctx := t.Context()
	run, s, wt := coderChat(t, p)

	result := "Retry on lock\n\nDone when:\n- it retries\n\nAdded a retry.\nTwo lines."
	noErr(t, p.areaRuns().SetReport(ctx, run.ID, result))

	closeChat(t, p, s)
	settleClosed(t, p)

	list, err := p.areaRuns().Of(ctx, agentCoder, 1)
	if err != nil || len(list) != 1 || len(list[0].Outcome.Issues) != 1 {
		t.Fatalf("runs %+v, %v, want one filed issue", list, err)
	}

	id := list[0].Outcome.Issues[0]
	wantChatIssue(t, p, id)

	lane := issueflow.LaneDir(p.paths.Work, id)

	if got, gerr := proc.Git(ctx, lane, "branch", "--show-current"); gerr != nil || got != issueflow.Branch(id) {
		t.Errorf("lane branch %q, %v, want %q", got, gerr, issueflow.Branch(id))
	}

	if got, gerr := proc.Git(ctx, lane, "show", "--format=%s", "--name-only", "HEAD"); gerr != nil ||
		!strings.HasSuffix(got, "Retry on lock\n\napp/x.go\nui/y.txt") {
		t.Errorf("lane commit %q, %v, want the chat's edits", got, gerr)
	}

	wantTreeGone(t, p, wt)
}

func TestSettleWorktreeChatWithoutResult(t *testing.T) {
	t.Parallel()

	p := treeChatPatrol(t)
	_, s, wt := coderChat(t, p)

	closeChat(t, p, s)
	settleClosed(t, p)
	wantTreeGone(t, p, wt)

	if lanes, _ := filepath.Glob(filepath.Join(p.paths.Work, "issues", "lanes", "*")); len(lanes) != 0 {
		t.Errorf("lanes %v stayed", lanes)
	}
}

// reposChatPatrol is treeChatPatrol with checkouts x and g/y under REPOS, each cloned from its own origin.
func reposChatPatrol(t *testing.T) *Patrol {
	t.Helper()

	p, ctx := treeChatPatrol(t), t.Context()
	p.paths.Repos = filepath.Join(t.TempDir(), "repos")

	author := append(proc.Unsigned(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")

	for _, repo := range []string{"x", "g/y"} {
		origin, dir := filepath.Join(t.TempDir(), "origin.git"), filepath.Join(p.paths.Repos, repo)

		_, err := proc.Git(ctx, filepath.Dir(origin), "init", "-q", "--bare", "-b", "main", origin)
		noErr(t, err)
		_, err = proc.Git(ctx, filepath.Dir(origin), "clone", "-q", origin, dir)
		noErr(t, err)

		for _, args := range [][]string{{"commit", "-q", "--allow-empty", "-m", "base"}, {"push", "-q", "origin", "main"},
			{"remote", "set-head", "origin", "main"}} {
			_, err = proc.GitEnv(ctx, dir, author, args...)
			noErr(t, err)
		}
	}

	return p
}

func reposDirs(p *Patrol, branch string) []string {
	return []string{filepath.Join(p.paths.Repos, "g", "y", ".claude", "worktrees", branch),
		filepath.Join(p.paths.Repos, "x", ".claude", "worktrees", branch)}
}

// The session has no cmux to start in, so the launch fails after the trees exist and removes them.
func TestOpenReposChat(t *testing.T) {
	t.Parallel()

	p := reposChatPatrol(t)
	err := p.areaChats().OpenReposChat(t.Context(), []string{"x", "g/y"}, "feat/r", tracker.Tier{}, false)
	t.Logf("OpenReposChat: %v", err)

	run, launch := coderChatRun(t, p)
	dirs := reposDirs(p, "feat/r")

	if run.Sketch != " --trees "+strings.Join(dirs, " ") || !strings.Contains(launch, "--trees "+dirs[0]) {
		t.Errorf("run words %q, launch:\n%s", run.Sketch, launch)
	}

	for _, d := range dirs {
		wantReposLaunch(t, launch, d)
	}

	if strings.Contains(launch, "Edit(/"+p.paths.Repos+"/**)") || !strings.Contains(launch, "mcp__browser__*") {
		t.Errorf("the launch locks REPOS whole or keeps the browser tools:\n%s", launch)
	}

	s, err := p.sessions.Get(t.Context(), session.AgentChatName(agentCoder))
	if want := p.sessions.FolderProfile(dirs[0]); err != nil || s == nil || s.Profile != want {
		t.Errorf("the chat runs on %+v, %v; want the profile of its first tree, %s", s, err, want)
	}
}

// wantReposLaunch expects the launch to let the chat write the tree d but its .mcp.json, and the failed launch to have removed d.
func wantReposLaunch(t *testing.T, launch, d string) {
	t.Helper()

	if strings.Contains(launch, "Edit(/"+d+"/**)") || !strings.Contains(launch, "Edit(/"+filepath.Join(d, ".mcp.json")+")") {
		t.Errorf("the launch does not keep the writes to %s:\n%s", d, launch)
	}

	if _, err := os.Stat(d); err == nil {
		t.Errorf("the failed launch left %s", d)
	}
}

func TestOpenReposChatRefused(t *testing.T) {
	t.Parallel()

	p := reposChatPatrol(t)
	ctx := t.Context()

	if err := p.areaChats().OpenReposChat(ctx, []string{"x"}, "main", tracker.Tier{}, false); !errors.Is(err, tasks.ErrChatTree) {
		t.Errorf("an existing branch: %v, want ErrChatTree", err)
	}

	if err := p.areaChats().OpenReposChat(ctx, []string{"x"}, "bad..b", tracker.Tier{}, false); !errors.Is(err, tasks.ErrChatTree) {
		t.Errorf("a bad branch: %v, want ErrChatTree", err)
	}

	open, err := p.areaRuns().Start(ctx, agentCoder, area.KindChat, "h", nil)
	noErr(t, err)

	if err = p.areaChats().OpenReposChat(ctx, []string{"x"}, "", tracker.Tier{}, false); !errors.Is(err, area.ErrBusy) {
		t.Fatalf("a repos chat beside run #%d: %v, want ErrBusy", open.ID, err)
	}

	if _, serr := os.Stat(filepath.Join(p.paths.Repos, "x", ".claude", "worktrees")); serr == nil {
		if entries, _ := os.ReadDir(filepath.Join(p.paths.Repos, "x", ".claude", "worktrees")); len(entries) != 0 {
			t.Errorf("a refused repos chat added worktrees %v", entries)
		}
	}

	for _, bad := range []string{"", "x browser=chrome", "x b session=new", "x b c", "nope"} {
		if err = p.ReposChat(ctx, bad); err == nil {
			t.Errorf("repos-chat %q ran", bad)
		}
	}
}

// reposChat is the coder's repos chat run open on a live session, on worktrees c-1 of x and g/y, x edited.
func reposChat(t *testing.T, p *Patrol) (area.Run, *session.Session) {
	t.Helper()

	ctx, name := t.Context(), session.AgentChatName(agentCoder)

	run, err := p.areaRuns().Start(ctx, agentCoder, area.KindChat, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, name))

	dirs, err := p.tasks.AddChatWorktrees(ctx, []string{"x", "g/y"}, "c-1")
	noErr(t, err)
	noErr(t, p.areaRuns().SetSketch(ctx, run.ID, tasks.ChatTreesWords(dirs)))
	noErr(t, os.WriteFile(filepath.Join(dirs[1], "new.go"), []byte("x\n"), 0o600))

	s := &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: p.paths.Root, PID: fakeClaude(t, t.TempDir())}
	noErr(t, p.sessions.Put(ctx, s))

	return run, s
}

// reposTreesLeft are the c-1 worktree dirs and branches still in x and g/y.
func reposTreesLeft(t *testing.T, p *Patrol) []string {
	t.Helper()

	var left []string

	for _, repo := range []string{"x", "g/y"} {
		R := filepath.Join(p.paths.Repos, repo)
		if _, err := os.Stat(filepath.Join(R, ".claude", "worktrees", "c-1")); err == nil {
			left = append(left, repo+" dir")
		}

		if out, err := proc.Git(t.Context(), R, "branch", "--list", "c-1"); err != nil || out != "" {
			left = append(left, repo+" branch")
		}
	}

	return left
}

func TestSettleReposChatWithoutResult(t *testing.T) {
	t.Parallel()

	p := reposChatPatrol(t)
	_, s := reposChat(t, p)

	closeChat(t, p, s)
	settleClosed(t, p)

	if left := reposTreesLeft(t, p); len(left) != 0 {
		t.Errorf("a close without a result left %v", left)
	}
}

func TestSettleReposChatHandedOver(t *testing.T) {
	t.Parallel()

	p := reposChatPatrol(t)
	run, s := reposChat(t, p)

	noErr(t, p.areaRuns().SetReport(t.Context(), run.ID, "task ABC-1"))
	closeChat(t, p, s)
	settleClosed(t, p)

	if left := reposTreesLeft(t, p); len(left) != 4 {
		t.Errorf("a handed-over chat's trees: %v, want all kept", left)
	}
}
