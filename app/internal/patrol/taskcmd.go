package patrol

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/session"
)

// startTask runs `start KEY[ -- what]`: what goes to /task-start after the key.
func (p *Patrol) startTask(ctx context.Context, arg string) error {
	key, what, _ := strings.Cut(arg, " -- ")
	if !taskKey.MatchString(key) {
		return fmt.Errorf("bad argument %q", key)
	}

	// /task-start checks the MRs itself.
	if err := p.watcher.Clear(ctx, key); err != nil {
		return err
	}

	err := p.tasks.Start(ctx, key, strings.TrimSpace(what))
	if err == nil {
		if _, perr := p.publishTasks(ctx); perr != nil {
			p.board.Errorf(ctx, "start-task-list", "start %s: task list: %v", key, perr)
		}
	}

	return p.after(err, sessionJobs()...)
}

// chatTask runs `task-chat KEY [model=M] [effort=E] [browser=none|chrome|cmux]`: the task's research chat.
func (p *Patrol) chatTask(ctx context.Context, arg string) error {
	key, pick, err := headPick(arg, true)
	if err != nil {
		return err
	}

	if kerr := needs(taskKey, key); kerr != nil {
		return kerr
	}

	return p.after(p.tasks.OpenChat(ctx, key, pick), sessionJobs()...)
}

func (p *Patrol) startAll(ctx context.Context) {
	var keys []string

	p.board.View(func(n *dashboard.Board) { keys = dashboard.Startable(n) })

	for _, key := range keys {
		p.board.Action(key, dispatch.CmdStart, dashboard.ActionQueued, nil)
	}

	p.board.Sayf("start-all: %s", cmp.Or(strings.Join(keys, " "), "nothing to start"))

	for _, key := range keys {
		p.run(ctx, dispatch.CmdStart, key)
	}
}

// endTask runs drop, purge and release; a release with the planner running has it end first, or refuse.
func (p *Patrol) endTask(ctx context.Context, cmd, arg string) error {
	if err := needs(taskKey, arg); err != nil {
		return err
	}

	end := p.tasks.Release

	if cmd == dispatch.CmdRelease {
		planner, err := p.sessions.Get(ctx, arg)
		if err != nil {
			return err
		}

		if planner != nil && planner.State == session.StateRunning {
			end = p.tasks.ReleaseRunning
		}
	}

	act := map[string]func(context.Context, string) error{
		dispatch.CmdDrop:    p.tasks.Drop,
		dispatch.CmdPurge:   func(ctx context.Context, key string) error { return p.tasks.Purge(ctx, key, false, true) },
		dispatch.CmdRelease: end,
	}[cmd]

	// A refused release recomputes the holds the row's button follows.
	jobs := append(sessionJobs(), dispatch.JobJiraTasks)
	if cmd == dispatch.CmdRelease {
		jobs = append(jobs, dispatch.JobReleaseRows)
	}

	return p.after(act(ctx, arg), jobs...)
}

func (p *Patrol) restartTask(ctx context.Context, arg string) error {
	if err := needs(taskKey, arg); err != nil {
		return err
	}

	// /task-start checks the MRs itself.
	if err := p.watcher.Clear(ctx, arg); err != nil {
		return err
	}

	return p.after(p.tasks.Restart(ctx, arg), sessionJobs()...)
}

func (p *Patrol) force(ctx context.Context, arg string) error {
	if err := needs(name, arg); err != nil {
		return err
	}

	if !taskKey.MatchString(arg) {
		return fmt.Errorf("force takes a task key, not %q", arg)
	}

	n, err := p.tasks.Force(ctx, arg)

	if err == nil && n == 0 {
		err = fmt.Errorf("no stop of %s is running", arg)
	}

	return p.after(err, sessionJobs()...)
}

// console runs `console KEY REPO BRANCH`, a terminal in one of the task's worktrees.
func (p *Patrol) console(ctx context.Context, arg string) error {
	f := strings.Fields(arg)
	if len(f) != 3 || !taskKey.MatchString(f[0]) {
		return fmt.Errorf("bad argument %q", arg)
	}

	return p.tasks.Console(ctx, f[0], f[1], f[2])
}
