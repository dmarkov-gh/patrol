package patrol

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"strings"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/web"
)

// checkLeases tells the next task waiting for a free namespace or a dead lease that it is free, and returns the board
// rows.
func (p *Patrol) checkLeases(ctx context.Context) ([]web.DevkubeRow, error) {
	if p.db == nil {
		return nil, nil
	}

	leases := devkube.NewLeases(p.db, p.devkube)

	list, stale, err := p.liveLeases(ctx, leases)
	if err != nil || len(list) == 0 {
		return nil, err
	}

	rows := make([]web.DevkubeRow, 0, len(list))

	for i := range list {
		row, text := p.leaseNotice(&list[i], stale)
		rows = append(rows, row)

		if text == "" {
			continue
		}

		if terr := p.tellHead(ctx, leases, &list[i], text); terr != nil {
			return rows, terr
		}
	}

	return rows, nil
}

// liveLeases are the leases after pruning the queues of dead tasks, and the judge of which of them are stale.
func (p *Patrol) liveLeases(ctx context.Context, leases *devkube.Leases) ([]devkube.Lease, func(devkube.Lease) string, error) {
	stages, err := p.prunedStages(ctx, leases)
	if err != nil {
		return nil, nil, err
	}

	list, err := leases.Status(ctx)
	if err != nil {
		return nil, nil, err
	}

	stale, err := p.staleJudge(ctx, stages)

	return list, stale, err
}

// staleJudge judges a lease by its task's stage and planner session, a part's by its open test step.
func (p *Patrol) staleJudge(ctx context.Context, stages map[string]string) (func(devkube.Lease) string, error) {
	open := map[int64]bool{}

	if p.tracker != nil {
		var err error
		if open, err = p.tracker.TestOpen(ctx); err != nil {
			return nil, err
		}
	}

	return devkube.Stale(stages, func(row string) bool {
		s, gerr := p.sessions.Get(ctx, row)

		return gerr != nil || (s != nil && p.stepAlive(s))
	}, devkube.PartLive(open, time.Now(), p.devkube.Grace())), nil
}

// leaseJudge is the runner's judge of a stale lease with the task stages it read.
func (p *Patrol) leaseJudge(ctx context.Context) (judge func(devkube.Lease) string, stages map[string]string, err error) {
	if stages, err = p.tasks.StageMap(ctx); err != nil {
		return nil, nil, err
	}

	judge, err = p.staleJudge(ctx, stages)

	return judge, stages, err
}

// namespaceState reads the namespace of the kube context.
func namespaceState(ctx context.Context, kctx, ns string) (devkube.NamespaceState, error) {
	argv, err := devkube.NamespaceArgv(kctx, ns)
	if err != nil {
		return devkube.NamespaceState{}, err
	}

	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	if err == nil {
		return devkube.ParseNamespace(string(out)), nil
	}

	var stderr string

	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		stderr = strings.TrimSpace(string(exit.Stderr))
	}

	if strings.Contains(stderr, "NotFound") || strings.Contains(stderr, "not found") {
		return devkube.NamespaceState{}, nil
	}

	return devkube.NamespaceState{}, fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, stderr)
}

// leaseNotice is the board row of l and what its next waiter is told, empty while l is held and live.
func (p *Patrol) leaseNotice(l *devkube.Lease, stale func(devkube.Lease) string) (row web.DevkubeRow, text string) {
	if l.Task == "" {
		return p.leaseRow(l, ""), "devkube " + l.Namespace + " is free: run /devkube Up again"
	}

	row = p.leaseRow(l, stale(*l))
	if row.Stale == "" {
		return row, ""
	}

	return row, "devkube " + l.Namespace + " is free: " + l.Name() + "'s lease is stale (" + row.Stale + "); run /devkube Up again"
}

// prunedStages drops the queue rows of dead tasks and returns the task stages it judged them by.
func (p *Patrol) prunedStages(ctx context.Context, leases *devkube.Leases) (map[string]string, error) {
	stages, err := p.tasks.StageMap(ctx)
	if err != nil {
		return nil, err
	}

	return stages, leases.Prune(ctx, stages)
}

func (p *Patrol) leaseRow(l *devkube.Lease, stale string) web.DevkubeRow {
	row := web.DevkubeRow{
		Context: l.Context, Namespace: l.Namespace, Holder: l.Task, Worktree: l.Worktree, Since: l.StartedAt, Stale: stale,
		Repo: leaseRepo(l.Worktree), Chat: l.Chat(),
	}

	switch {
	case l.Task == "" && len(l.Waiting) > 0:
		row.Since = l.Waiting[0].QueuedAt
	case stale == "" && time.Since(time.Unix(l.StartedAt, 0)) > p.devkube.MaxAge():
		row.Stale = devkube.LeaseOld
	}

	for _, w := range l.Waiting {
		row.Waiting = append(row.Waiting, web.DevkubeWaiter{Task: w.Task, Since: w.QueuedAt})
	}

	return row
}

// leaseRepo is the name of the repo a worktree path REPO/.claude/worktrees/BRANCH belongs to, empty for any other path.
func leaseRepo(worktree string) string {
	repo, _, ok := strings.Cut(worktree, "/.claude/worktrees/")
	if !ok {
		return ""
	}

	return path.Base(repo)
}

// tellHead says text to the waiter devkube.Next picks from the queue of l.
func (p *Patrol) tellHead(ctx context.Context, leases *devkube.Leases, l *devkube.Lease, text string) error {
	w := devkube.Next(l.Waiting, time.Now())
	if w == nil {
		return nil
	}

	say := p.sessions.Say
	if p.say != nil {
		say = p.say
	}

	if _, err := say(ctx, w.Recipient(), patrolName, text); err != nil {
		return err
	}

	return leases.Mark(ctx, l.Context, l.Namespace, w.Task, w.Part)
}
