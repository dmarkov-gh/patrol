package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/clusters"
	"patrol/internal/dashboard"
	"patrol/internal/devkube"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

const (
	leaseSender   = "patrol"
	exitLeaseBusy = 1
)

var (
	errNoNamespace = errors.New("is empty; the devkube has no namespace to lease")
	errWaiting     = errors.New("waiting")
	errHolds       = errors.New("holds the devkube")
	errNotHeld     = errors.New("this worktree does not hold")
	errEdited      = errors.New("the worktree differs from where the step started")
)

// devkubeLease is a task's claim on the namespace its worktree's devkube lives in.
type devkubeLease struct {
	leases *devkube.Leases
	claim  devkube.Claim
	a      *app.App
	step   int64 // a test step's id, 0 for the planner
	uiPart int64 // the part whose item dir holds the ui-up stub
}

// newDevkubeLease reads the namespace of worktree w (resolved) and the task that owns it.
func newDevkubeLease(ctx context.Context, a *app.App, who caller, w string) (*devkubeLease, error) {
	cluster, err := clusters.Name(a.Cluster, a.Gate.Contexts)
	if err != nil {
		return nil, exitError{err, exitUsage}
	}

	task, _ := devkubeOwner(ctx, a, w)
	if task == "" {
		return nil, exitError{fmt.Errorf("%w worktree: %q belongs to no task", devkube.ErrArg, w), exitUsage}
	}

	l := &devkubeLease{
		leases: devkube.NewLeases(a.DB, a.Devkube), a: a,
		claim: devkube.Claim{Context: "kind-" + cluster, Task: task, Worktree: w, Session: who.actor()},
	}

	if n, ok := devkubeStep(who); ok {
		l.claim.Part, l.step = n.Item, n.Step

		if perr := l.partNamespace(ctx); perr != nil {
			return nil, perr
		}

		return l, nil
	}

	if l.claim.Session == session.TaskChatName(task) {
		if ok, cerr := l.chatLease(ctx, w); cerr != nil || ok {
			return l, cerr
		}
	}

	if l.claim.Namespace, err = hostNamespace(ctx, a, nil, w, false); err != nil {
		return nil, err
	}

	return l, nil
}

// devkubeStep is the caller's test step session.
func devkubeStep(who caller) (tracker.StepName, bool) {
	n, ok := tracker.ParseStepSession(who.actor())

	return n, ok && n.Role == tracker.RoleTester
}

// partNamespace reads the namespace from the lease the runner took for the step: the step's worktree is never run
// through make here, as its files may be edited.
func (l *devkubeLease) partNamespace(ctx context.Context) error {
	held, err := l.leases.Status(ctx)
	if err != nil {
		return err
	}

	for i := range held {
		h := &held[i]
		if h.Context == l.claim.Context && h.Part == l.claim.Part && h.Task == l.claim.Task {
			l.claim.Namespace, l.claim.Host, l.claim.HostAdded, l.claim.UI = h.Namespace, h.Host, h.HostAdded, h.UI

			return nil
		}
	}

	return exitError{fmt.Errorf("%w a devkube lease for part #%d", errNotHeld, l.claim.Part), exitUsage}
}

// uiSide is the UI a host lease builds: the released one patrol made a worktree for, else that of the resolved
// worktree w of repo; h is its hosts entry and dir its resolved worktree.
func (l *devkubeLease) uiSide(a *app.App, repo, w string) (h devkube.Host, uiRepo, dir string, err error) {
	uiRepo, dir = repo, w

	if l.claim.UI != "" {
		uiRepo = l.claim.UI

		if dir, err = filepath.EvalSymlinks(a.Tasks.Worktree(uiRepo, tracker.HostBranch(l.claim.Task))); err != nil {
			return h, "", "", fmt.Errorf("the released UI's worktree: %w", err)
		}
	}

	h, ok := a.Devkube.Hosts[uiRepo]
	if !ok {
		return h, "", "", fmt.Errorf("%w: kind.devkube.hosts has no entry for %q", devkube.ErrArg, uiRepo)
	}

	return h, uiRepo, dir, nil
}

// chatLease reads namespace, Host and HostAdded from the research chat's lease taken for worktree w or its host w.
func (l *devkubeLease) chatLease(ctx context.Context, w string) (bool, error) {
	held, err := l.leases.Status(ctx)
	if err != nil {
		return false, err
	}

	for i := range held {
		h := &held[i]
		if h.Context != l.claim.Context || h.Task != l.claim.Task || !h.Chat() || h.Session != l.claim.Session {
			continue
		}

		if host, _ := filepath.EvalSymlinks(h.Host); h.Worktree != w && host != w {
			continue
		}

		l.claim.Namespace, l.claim.Host, l.claim.HostAdded, l.claim.Worktree = h.Namespace, h.Host, h.HostAdded, h.Worktree

		return true, nil
	}

	return false, nil
}

// admit lets a test step use the runner's lease, unedited for up, deploy and down; the planner takes or queues.
func (l *devkubeLease) admit(ctx context.Context, verb string) error {
	switch {
	case l.claim.Part == 0 && verb == verbDown:
		return l.guard(ctx)
	case l.claim.Part == 0:
		return l.take(ctx)
	}

	if err := l.own(ctx); err != nil {
		return err
	}

	return l.unedited(ctx)
}

// held says which of --tools and --full and which --set the caller's `up` passed, for a namespace the caller holds.
func (l *devkubeLease) held(ctx context.Context) (tools, full bool, sets []string, err error) {
	h, err := l.leases.Holder(ctx, l.claim.Context, l.claim.Namespace)
	if err != nil || h == nil || !h.Holds(&l.claim) {
		return false, false, nil, err
	}

	return h.Tools, h.Full, h.Sets, nil
}

// setHeld records the --tools, --full and --set operands the caller's `up` passed.
func (l *devkubeLease) setHeld(ctx context.Context, tools, full bool, sets []string) error {
	return l.leases.SetValues(ctx, l.claim.Context, l.claim.Namespace, l.claim.Task, l.claim.Part, tools, full, sets)
}

// own refuses a caller that does not hold the namespace's lease.
func (l *devkubeLease) own(ctx context.Context) error {
	h, err := l.leases.Holder(ctx, l.claim.Context, l.claim.Namespace)
	if err != nil {
		return err
	}

	if h == nil || !h.Holds(&l.claim) {
		return exitError{fmt.Errorf("%w the lease of devkube %s", errNotHeld, l.claim.Namespace), exitUsage}
	}

	return nil
}

// unedited refuses a test step whose worktree differs from where the runner started it: up and deploy run the
// worktree's Makefile on the host.
func (l *devkubeLease) unedited(ctx context.Context) error {
	b, err := devkube.LoadBaseline(devkube.BaselinePath(tracker.ItemDir(l.a.Paths.Work, l.claim.Part), l.step))
	if err != nil {
		return exitError{err, exitUsage}
	}

	changed, moved, err := b.Changes(ctx, l.claim.Worktree)
	if err != nil {
		return err
	}

	if moved || len(changed) > 0 {
		return exitError{fmt.Errorf("%w: revert %s first", errEdited, strings.Join(changed, ", ")), exitUsage}
	}

	return nil
}

// stale judges a lease by the task's stage and its planner session, read before Take: the store has one connection.
func (l *devkubeLease) stale(ctx context.Context, stages map[string]string) (func(devkube.Lease) string, error) {
	held, err := l.leases.Status(ctx)
	if err != nil {
		return nil, err
	}

	alive := make(map[string]bool, len(held))

	for i := range held {
		if held[i].Task == "" {
			continue
		}

		row := held[i].Row()
		s, gerr := l.a.Sessions.Get(ctx, row)
		alive[row] = gerr != nil || (s != nil && s.Alive())
	}

	open, err := l.a.Tracker.TestOpen(ctx)
	if err != nil {
		return nil, err
	}

	return devkube.Stale(stages, func(row string) bool {
		up, known := alive[row]

		return up || !known
	}, devkube.PartLive(open, time.Now(), l.a.Devkube.Grace())), nil
}

// take holds the namespace for the task, or queues it and refuses.
func (l *devkubeLease) take(ctx context.Context) error {
	stages, err := l.a.Tasks.StageMap(ctx)
	if err != nil {
		return err
	}

	if perr := l.leases.Prune(ctx, stages); perr != nil {
		return perr
	}

	stale, err := l.stale(ctx, stages)
	if err != nil {
		return err
	}

	got, err := l.leases.Take(ctx, &l.claim, stale)
	if err != nil {
		return err
	}

	if got.Got {
		if got.Stale != "" {
			fmt.Fprintf(os.Stdout, "took devkube %s from %s: %s\n", l.claim.Namespace, got.Holder.Name(), got.Stale)
		}

		return nil
	}

	if got.Holder.Task == "" {
		return exitError{fmt.Errorf("%w for the earlier waiters of the devkube in %s (position %d)",
			errWaiting, l.claim.Namespace, got.Position), exitLeaseBusy}
	}

	return exitError{fmt.Errorf("%w for %s's devkube in %s (position %d), held for %s",
		errWaiting, got.Holder.Name(), l.claim.Namespace, got.Position, dashboard.Span(got.Age)), exitLeaseBusy}
}

// guard refuses a caller that does not hold a namespace somebody else holds.
func (l *devkubeLease) guard(ctx context.Context) error {
	h, err := l.leases.Holder(ctx, l.claim.Context, l.claim.Namespace)
	if err != nil {
		return err
	}

	if h != nil && !h.Holds(&l.claim) {
		return exitError{fmt.Errorf("%s %w in %s", h.Name(), errHolds, l.claim.Namespace), exitLeaseBusy}
	}

	return nil
}

// release frees the namespace and tells the task that waits first.
func (l *devkubeLease) release(ctx context.Context) error {
	stages, err := l.a.Tasks.StageMap(ctx)
	if err != nil {
		return err
	}

	head, err := l.leases.Release(ctx, l.claim.Context, l.claim.Namespace, l.claim.Task, l.claim.Part, stages)
	if err != nil || head == nil {
		return err
	}

	_, err = l.a.Sessions.Say(ctx, head.Recipient(), leaseSender, "devkube "+l.claim.Namespace+" is free: run /devkube Up again")
	if err != nil {
		fmt.Fprintf(os.Stderr, "patrol: %s not told, patrol run tells it: %v\n", head.Recipient(), err)

		return nil
	}

	return l.leases.Mark(ctx, l.claim.Context, l.claim.Namespace, head.Task, head.Part)
}

// DevkubeStatus is `devkube status`.
type DevkubeStatus struct{}

// Run prints each held namespace with its queue.
func (c *DevkubeStatus) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	list, err := devkube.NewLeases(a.DB, a.Devkube).Status(k.Context)
	if err != nil {
		return err
	}

	if len(list) == 0 {
		fmt.Println("no devkube is held")
	}

	for i := range list {
		l := &list[i]
		if l.Task == "" {
			fmt.Printf("%s/%s free\n", l.Context, l.Namespace)
		} else {
			fmt.Printf("%s/%s held by %s (%s) for %s\n", l.Context, l.Namespace, l.Name(), l.Worktree,
				dashboard.Span(time.Since(time.Unix(l.StartedAt, 0))))
		}

		if len(l.Waiting) > 0 {
			keys := make([]string, 0, len(l.Waiting))
			for _, w := range l.Waiting {
				keys = append(keys, w.Name())
			}

			fmt.Println("  waiting: " + strings.Join(keys, ", "))
		}
	}

	return nil
}
