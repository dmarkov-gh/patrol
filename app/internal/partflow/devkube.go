package partflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/checkout"
	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// DevkubeNamespaceRef starts the reason a part waits for the user: its devkube namespace exists and no lease of the
// part owns it, so patrol leaves it as it is.
const DevkubeNamespaceRef = "the devkube namespace exists and is not this part's; patrol leaves it: remove it or skip the test step"

// HeldForDevkube says the part waits for the devkube namespace, behind a lease or for the user.
func HeldForDevkube(i *tracker.Item) bool {
	return i.Kind == tracker.KindPart && i.State == tracker.StateWaiting &&
		(i.Waiting.Reason == tracker.WaitDevkube ||
			i.Waiting.Reason == tracker.WaitUserAction && strings.HasPrefix(i.Waiting.Ref, DevkubeNamespaceRef))
}

// DevkubeTarget is where a part's devkube lives.
type DevkubeTarget struct {
	Kctx, NS, WT string
	Host         string // the worktree make runs in when the part's repo has a devkube host
	Added        bool   // patrol creates the host for the step
	UI           string // the UI repo whose released worktree patrol makes for the step
}

func (t *DevkubeTarget) claim(i *tracker.Item) devkube.Claim {
	return devkube.Claim{Context: t.Kctx, Namespace: t.NS, Task: i.Task, Part: i.ID, Worktree: t.WT,
		Session: "part:" + strconv.FormatInt(i.ID, 10), Host: t.Host, HostAdded: t.Added, UI: t.UI}
}

// HostTarget is the worktree a part's test runs make in on the devkube host h: the spec's host part's while it
// exists, else the task's own worktree of the host repo, added when it is not there yet.
func HostTarget(ctx context.Context, t *tracker.Store, wt Worktrees, i *tracker.Item, h *devkube.Host,
) (dir string, added bool, skip string, err error) {
	spec, _, err := t.Spec(ctx, i.ID)
	if err != nil {
		return "", false, "", err
	}

	if spec.Host != "" {
		parts, perr := t.Parts(ctx, i.Task)
		if perr != nil {
			return "", false, "", perr
		}

		k := slices.IndexFunc(parts, func(p tracker.Item) bool { return p.Name == spec.Host })

		switch {
		case k < 0:
			return "", false, fmt.Sprintf("the host part %s is not a part of the task", spec.Host), nil
		case parts[k].Repo != h.Repo:
			return "", false, fmt.Sprintf("the host part %s is in %s, not the host repo %s", spec.Host, parts[k].Repo, h.Repo), nil
		}

		dir = wt.Worktree(h.Repo, parts[k].Branch)
		if _, serr := os.Stat(dir); serr == nil {
			return dir, false, "", nil
		}
	}

	dir = wt.Worktree(h.Repo, tracker.HostBranch(i.Task))
	if dir == "" {
		return "", false, "", errNoWorktrees
	}

	_, serr := os.Stat(dir)

	return dir, serr != nil, "", nil
}

// noDevkube is why the worktree has no devkube to try, "" when it has one.
func (f *Flow) noDevkube(wt string) string {
	want := f.devCfg.Makefile.Targets()
	if have := flow.MakefileTargets(wt, want); len(have) < len(want) {
		missing := slices.DeleteFunc(want, func(x string) bool { return slices.Contains(have, x) })

		return "the worktree's Makefile has no " + strings.Join(missing, ", ") + " target"
	}

	if f.leases == nil {
		return "patrol has no devkube leases to run the step with"
	}

	return ""
}

// DevkubeTarget reads the worktree's devkube; skip is why the part has none, err a failed read.
func (f *Flow) DevkubeTarget(ctx context.Context, i *tracker.Item) (t DevkubeTarget, skip string, err error) {
	t.WT = f.Dir(i)

	makeDir, skip, err := f.makeDir(ctx, i, &t)
	if err != nil || skip != "" {
		return t, skip, err
	}

	if skip = f.noDevkube(makeDir); skip != "" {
		return t, skip, nil
	}

	var kerr error
	if t.Kctx, kerr = f.kube.Context(); kerr != nil {
		return t, "patrol has no devkube cluster: " + kerr.Error(), nil //nolint:nilerr // no cluster is a skip, not a failure
	}

	if cerr := devkube.CheckMake(makeDir); cerr != nil {
		return t, "", cerr
	}

	name := f.devCfg.Makefile.Namespace
	if t.NS, err = devkube.Default(ctx, makeDir, name); err != nil {
		return t, "", fmt.Errorf("read %s: %w", name, err)
	}

	if t.NS == "" {
		return t, name + " is empty in the worktree's Makefile", nil
	}

	return t, "", nil
}

// ClaimDevkube takes the lease on the part's namespace before its test step starts, on what ClaimWaits read. held says
// the step does not start now: it was skipped or blocked, or the part waits for the lease, its host worktree or the user.
func (f *Flow) ClaimDevkube(ctx context.Context, i *tracker.Item) (held bool, err error) {
	read := f.claims[i.ID]
	if read == nil || read.flying || time.Since(read.at) >= claimFresh {
		return true, nil
	}

	delete(f.claims, i.ID)

	t := read.target
	if read.err != nil {
		return true, f.endDevkube(ctx, i, tracker.ResBlocked, read.err.Error())
	}

	if read.skip != "" {
		return true, f.skipDevkube(ctx, i, read.skip)
	}

	if f.DevDowns[i.ID] {
		return true, f.waitDevkube(ctx, i, tracker.Waiting{Reason: tracker.WaitDevkube, Ref: "patrol takes down the part's earlier devkube"})
	}

	judge, stages, err := f.kube.LeaseStale(ctx)
	if err != nil {
		return true, err
	}

	c := t.claim(i)

	free, err := f.leases.Probe(ctx, &c, judge)
	if err != nil {
		return true, err
	}

	// A failed read is left to leaseTaken.
	if free && read.nsErr == nil && read.ns.Terminating {
		return true, f.waitDeleted(ctx, i, t.NS)
	}

	got, err := f.leases.Take(ctx, &c, judge)
	if err != nil {
		return true, err
	}

	if !got.Got {
		return true, f.waitDevkube(ctx, i, tracker.Waiting{Reason: tracker.WaitDevkube, Ref: queuedRef(&got, t.NS)})
	}

	if held, err = f.leaseTaken(ctx, i, read, &got, stages); held || err != nil {
		return held, err
	}

	f.prompts[i.ID] = read

	// The host or UI worktree is made only for a taken lease.
	if t.UI != "" {
		if read.host {
			return false, nil
		}
	} else if _, serr := os.Stat(t.Host); t.Host == "" || serr == nil {
		return false, nil
	}

	return true, f.makeHost(ctx, i, read, stages)
}

// leaseTaken checks the namespace of a lease the part took: on one this part did not leave there the lease goes back,
// and the part waits for its deletion to end, else for the user.
func (f *Flow) leaseTaken(ctx context.Context, i *tracker.Item, read *claimRead, got *devkube.Taken, stages map[string]string,
) (held bool, err error) {
	if got.Kept {
		return false, nil
	}

	t, ns := &read.target, read.ns
	if read.nsErr == nil && !ns.Exists {
		return false, nil
	}

	_, rerr := f.leases.Release(ctx, t.Kctx, t.NS, i.Task, i.ID, stages)
	if read.nsErr != nil {
		return true, errors.Join(read.nsErr, rerr)
	}

	if ns.Terminating {
		return true, errors.Join(rerr, f.waitDeleted(ctx, i, t.NS))
	}

	ref := DevkubeNamespaceRef + " (" + t.NS + ", created " + ns.Created + "; no patrol lease holds it)"

	return true, errors.Join(rerr, f.waitDevkube(ctx, i, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: ref}))
}

// waitDeleted has the part wait, not on the user, until the namespace is gone.
func (f *Flow) waitDeleted(ctx context.Context, i *tracker.Item, ns string) error {
	return f.waitDevkube(ctx, i, tracker.Waiting{Reason: tracker.WaitDevkube, Ref: ns + " is being deleted"})
}

func queuedRef(t *devkube.Taken, ns string) string {
	if t.Holder.Task == "" {
		return fmt.Sprintf("%s queued · queue %d", ns, t.Position)
	}

	return fmt.Sprintf("%s holds %s · queue %d", t.Holder.Name(), ns, t.Position)
}

func (f *Flow) waitDevkube(ctx context.Context, i *tracker.Item, w tracker.Waiting) error {
	if i.State == tracker.StateWaiting && i.Waiting == w {
		return nil
	}

	return f.db().SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting, w)
}

// skipDevkube records a test step skipped for the reason and turns the shape's flag off.
func (f *Flow) skipDevkube(ctx context.Context, i *tracker.Item, reason string) error {
	if err := f.endDevkube(ctx, i, tracker.ResSkipped, "Skipped: "+reason); err != nil {
		return err
	}

	i.Shape.Test = false

	if err := f.db().SetShape(ctx, i.ID, &i.Shape); err != nil {
		return err
	}

	f.h.Note(ctx, i.ID, "The test step was skipped: "+reason)

	return nil
}

// endDevkube records a test step patrol ended itself.
func (f *Flow) endDevkube(ctx context.Context, i *tracker.Item, result, report string) error {
	st, err := f.db().StartStep(ctx, i.ID, tracker.StepTest, tracker.RolePatrol, tracker.Tier{})
	if err != nil {
		return err
	}

	end := tracker.End{Result: result, Output: tracker.Output{Report: report}}
	end.Tree, end.Base, _ = f.h.TreeAndBase(ctx, i)

	if _, err = f.db().EndStep(ctx, st.ID, &end); err != nil {
		return err
	}

	f.h.Sayf("%s: #%d test %s: %s", tracker.LeaderOf(i.Kind), i.ID, result, report)
	f.h.Wake()

	return nil
}

// ReleaseDevkube puts back to work each part that waited for devkube and no longer has to: its step is off, the
// lease is free for it, or the namespace the user had to remove is gone. It drops the queue rows of parts that do not wait.
func (f *Flow) ReleaseDevkube(ctx context.Context) {
	if f.leases == nil {
		return
	}

	parts, err := f.db().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindPart}, States: []tracker.State{tracker.StateWaiting}})
	if err != nil {
		f.h.Errorf(ctx, "runner-release", err, "runner: %v", err)

		return
	}

	for k := range parts {
		p := &parts[k]
		if !HeldForDevkube(p) || !f.devkubeMayGo(ctx, p) {
			continue
		}

		f.h.TakeOrAway(ctx, p, func(ctx context.Context, terr error) {
			f.h.TakeFailedf(ctx, p, terr, "runner: #%d: %v", p.ID, terr)
		})
	}

	f.pruneDevkubeQueue(ctx)
}

// devkubeMayGo says a part held for devkube may try its step again; what it cannot read it lets the claim report.
func (f *Flow) devkubeMayGo(ctx context.Context, p *tracker.Item) bool {
	if !p.Shape.Test {
		return true
	}

	t, skip, err := f.DevkubeTarget(ctx, p)
	if err != nil || skip != "" {
		return true
	}

	if f.DevDowns[p.ID] {
		return false
	}

	if p.Waiting.Reason == tracker.WaitUserAction {
		ns, nerr := f.kube.Namespace(ctx, t.Kctx, t.NS)

		return nerr != nil || !ns.Exists
	}

	judge, _, err := f.kube.LeaseStale(ctx)
	if err != nil {
		return true
	}

	c := t.claim(p)

	ok, err := f.leases.Probe(ctx, &c, judge)
	if err != nil || !ok {
		return err != nil
	}

	ns, err := f.kube.Namespace(ctx, t.Kctx, t.NS)

	return err != nil || !ns.Terminating
}

// pruneDevkubeQueue drops the queue rows of parts that are closed, have no test step or wait for something else.
func (f *Flow) pruneDevkubeQueue(ctx context.Context) {
	list, err := f.leases.Status(ctx)
	if err != nil {
		f.h.Errorf(ctx, "runner-devkube", err, "runner: %v", err)

		return
	}

	for k := range list {
		l := &list[k]

		for _, w := range l.Waiting {
			if w.Part == 0 || f.waitsForDevkube(ctx, w.Part) {
				continue
			}

			if lerr := f.leases.Leave(ctx, l.Context, l.Namespace, w.Task, w.Part); lerr != nil {
				f.h.Errorf(ctx, "runner-devkube", lerr, "runner: %v", lerr)
			}
		}
	}
}

// waitsForDevkube says the part is open, has the test step on, and is in work or held for devkube.
func (f *Flow) waitsForDevkube(ctx context.Context, id int64) bool {
	p, err := f.db().Get(ctx, id)

	return err == nil && p.Open() && p.Shape.Test && (p.State != tracker.StateWaiting || HeldForDevkube(&p))
}

// CaptureTest records the worktree as the test step starts it, to put it back after.
func (f *Flow) CaptureTest(ctx context.Context, st *tracker.Step, i *tracker.Item) error {
	b, err := devkube.Capture(ctx, f.Dir(i))
	if err != nil {
		return err
	}

	return b.Save(devkube.BaselinePath(f.h.ItemDir(st.Item), st.ID))
}

// RevertTest puts the worktree back as the ended test step found it and lists what it changed; a moved HEAD fails the
// step, a worktree that could not be put back blocks it.
func (f *Flow) RevertTest(ctx context.Context, i *tracker.Item, st *tracker.Step, end *tracker.End) {
	path := devkube.BaselinePath(f.h.ItemDir(st.Item), st.ID)

	b, err := devkube.LoadBaseline(path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}

	if err != nil {
		end.Result, end.Output.Report = tracker.ResBlocked, joinLines(end.Output.Report, err.Error())

		return
	}

	paths, moved, rerr := b.Revert(ctx, f.Dir(i))
	end.Output.Reverted = paths

	if moved {
		end.Result = tracker.ResFailed
		end.Output.Report = joinLines(end.Output.Report, "The step moved the branch's HEAD, which fails it; patrol reset it to "+b.Head+".")
	}

	if rerr != nil {
		end.Result = tracker.ResBlocked
		end.Output.Report = joinLines(end.Output.Report, "patrol could not put the worktree back: "+rerr.Error())

		return
	}

	_ = os.Remove(path)
}

func joinLines(a, b string) string {
	if a == "" {
		return b
	}

	return a + "\n" + b
}

// revertLeft puts back the edits of a test step that ended without finish (stopped, timed out) and notes them.
func (f *Flow) revertLeft(ctx context.Context, part int64, wt string) {
	steps, err := f.db().AllSteps(ctx, part)
	if err != nil {
		return
	}

	for k := range slices.Backward(steps) {
		if steps[k].Step != tracker.StepTest {
			continue
		}

		path := devkube.BaselinePath(f.h.ItemDir(part), steps[k].ID)

		b, lerr := devkube.LoadBaseline(path)
		if lerr != nil {
			return
		}

		paths, moved, rerr := b.Revert(ctx, wt)
		if rerr != nil {
			f.h.Problem(ctx, part, "devkube: the worktree could not be put back: "+rerr.Error())

			return
		}

		_ = os.Remove(path)

		if len(paths) > 0 || moved {
			f.h.Note(ctx, part, "The test step ended with the worktree changed; patrol put it back: "+strings.Join(paths, ", "))
		}

		return
	}
}

// SettleDevkube takes down the devkube of each part whose test step is over, whatever ended it, and frees its lease.
func (f *Flow) SettleDevkube(ctx context.Context) {
	if f.leases == nil {
		return
	}

	list, err := f.leases.Status(ctx)
	if err != nil {
		f.h.Errorf(ctx, "runner-devkube", err, "runner: %v", err)

		return
	}

	open, err := f.db().TestOpen(ctx)
	if err != nil {
		f.h.Errorf(ctx, "runner-devkube", err, "runner: %v", err)

		return
	}

	judge, _, err := f.kube.LeaseStale(ctx)
	if err != nil {
		f.h.Errorf(ctx, "runner-devkube", err, "runner: %v", err)

		return
	}

	for k := range list {
		f.settleLease(ctx, &list[k], open, judge)
	}
}

// settleLease cleans the lease of a part whose test step is over or of a research chat that is.
func (f *Flow) settleLease(ctx context.Context, l *devkube.Lease, open map[int64]bool, judge func(devkube.Lease) string) {
	switch {
	case l.Task != "" && l.Part != 0 && !open[l.Part] && !f.DevDowns[l.Part] && !f.hostPending(ctx, l.Part):
		f.revertLeft(ctx, l.Part, l.Worktree)
		f.DevDowns[l.Part] = true
		f.CleanDevkube(ctx, l, fmt.Sprintf("devkube down #%d", l.Part), l.Part)
	case l.Chat() && !f.chatDowns[l.Task] && judge != nil && judge(*l) != "":
		f.chatDowns[l.Task] = true
		f.CleanDevkube(ctx, l, "devkube down "+l.Task, 0)
	}
}

// CleanDevkube takes devkube down outside the tick and frees the lease, also when the down failed; a research chat's
// edits are the user's.
func (f *Flow) CleanDevkube(ctx context.Context, l *devkube.Lease, name string, part int64) {
	lease := *l

	f.h.Down(ctx, name, func(dctx context.Context) error {
		return f.runDown(dctx, &lease)
	}, func(free context.Context, cut bool, derr error) {
		if cut {
			f.keepDown(&lease)

			return
		}

		f.DropDown(&lease)

		_, stages, _ := f.kube.LeaseStale(free)
		if _, rerr := f.leases.Release(free, lease.Context, lease.Namespace, lease.Task, part, stages); rerr != nil {
			derr = errors.Join(derr, rerr)
		}

		if derr != nil {
			f.DevkubeTrouble(free, &lease, derr)
		}

		f.h.Wake()
	})
}

// keepDown leaves a cut down's lease to run it again: now, or on a resume while the checks are stopped.
func (f *Flow) keepDown(l *devkube.Lease) {
	if f.h.ChecksStopped() {
		f.h.CutDown(l)

		return
	}

	f.DropDown(l)
	f.h.Wake()
}

// DropDown forgets that the lease's down runs.
func (f *Flow) DropDown(l *devkube.Lease) {
	if l.Chat() {
		delete(f.chatDowns, l.Task)
	} else {
		delete(f.DevDowns, l.Part)
	}
}

func (f *Flow) DevkubeTrouble(ctx context.Context, l *devkube.Lease, err error) {
	text := fmt.Sprintf("taking down the devkube %s failed: %v; the lease is free, check the namespace", l.Namespace, err)

	if l.Chat() {
		f.h.TellLeader(ctx, tracker.LeaderOf(tracker.KindPart), l.Task+": "+text, bus.Topic{})

		return
	}

	f.h.Problem(ctx, l.Part, text)
	f.h.Tell(ctx, &tracker.Item{ID: l.Part, Kind: tracker.KindPart, Task: l.Task}, fmt.Sprintf("#%d: %s", l.Part, text))
}

// runDown takes the worktree's devkube down, its output kept in the part's step dir.
func (f *Flow) runDown(ctx context.Context, l *devkube.Lease) error {
	ctx, cancel := context.WithTimeout(ctx, f.devCfg.Down())
	defer cancel()

	dir := filepath.Join(f.h.ItemDir(l.Part), "steps")
	if l.Chat() {
		dir = filepath.Join(f.h.Paths().Cards(), l.Task)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("down log dir: %w", err)
	}

	log, err := os.Create(filepath.Join(dir, fmt.Sprintf("devkube-down-%d.log", time.Now().Unix())))
	if err != nil {
		return fmt.Errorf("down log: %w", err)
	}
	defer log.Close()

	if l.Host != "" {
		return f.runHostDown(ctx, l, log)
	}

	return f.DevDown(ctx, l.Worktree, "", nil, log)
}

// makeDown runs the down target in the worktree wt of repo with the flags, its output in log.
func (f *Flow) makeDown(ctx context.Context, wt, repo string, flags []string, log io.Writer) error {
	if cerr := devkube.CheckMake(wt); cerr != nil {
		return cerr
	}

	argv, err := f.devCfg.Make("down", wt, repo, flags, func(string) (string, error) { return "", nil })
	if err != nil {
		return err
	}

	return f.h.Stoppable(ctx, func(ctx context.Context) error { return f.ExecDown(ctx, argv, log) })
}

// runHostDown stops the watch container, takes the host's devkube down with the values the lease holds, then removes
// a released UI's worktree, and a host worktree patrol made unless it failed to come down: that one stays for the user.
func (f *Flow) runHostDown(ctx context.Context, l *devkube.Lease, log io.Writer) error {
	repo, err := f.leaseRepo(ctx, l)
	if err != nil {
		return err
	}

	h := f.devCfg.Hosts[repo]

	var flags []string
	if l.Tools {
		flags = []string{"--tools"}
	}

	rm, rerr := []string(nil), containers.ErrConfig
	if f.removeWatch != nil {
		rm, rerr = f.removeWatch(&h)
	}

	if rerr == nil {
		rerr = f.h.Stoppable(ctx, func(ctx context.Context) error { return f.ExecDown(ctx, rm, log) })
	}

	err = errors.Join(rerr, f.DevDown(ctx, l.Host, h.Repo, flags, log))
	if l.UI != "" {
		err = errors.Join(err, f.removeUI(context.WithoutCancel(ctx), l.UI, l.Task))
	}

	if err != nil || !l.HostAdded {
		return err
	}

	repoDir, err := f.h.Paths().Repo(h.Repo)
	if err != nil {
		return err
	}

	return RemoveHost(ctx, repoDir, l.Host, tracker.HostBranch(l.Task))
}

// removeUI removes the released UI worktree patrol made for the task in the UI repo, a gone one included.
func (f *Flow) removeUI(ctx context.Context, repo, task string) error {
	repoDir, err := f.h.Paths().Repo(repo)
	if err != nil {
		return err
	}

	return RemoveHost(ctx, repoDir, f.worktrees.Worktree(repo, tracker.HostBranch(task)), tracker.HostBranch(task))
}

// RemoveHost removes the worktree patrol made and deletes its branch; a gone worktree is no error.
func RemoveHost(ctx context.Context, repoDir, host, branch string) error {
	if derr := checkout.Drop(ctx, repoDir, host); derr != nil {
		return derr
	}

	_, _ = proc.Git(ctx, repoDir, "branch", "-d", branch)

	return nil
}

// leaseRepo is the repo with the hosts entry of a lease: its released UI's, else that of the part it is for or of the
// worktree a research chat's lease holds.
func (f *Flow) leaseRepo(ctx context.Context, l *devkube.Lease) (string, error) {
	if l.UI != "" {
		return l.UI, nil
	}

	if !l.Chat() {
		i, err := f.db().Get(ctx, l.Part)

		return i.Repo, err
	}

	dir, _, ok := strings.Cut(l.Worktree, "/.claude/worktrees/")
	if !ok {
		return "", fmt.Errorf("%w: %s is not a task worktree", devkube.ErrArg, l.Worktree)
	}

	rel, err := filepath.Rel(f.h.Paths().Repos, dir)
	if err != nil {
		return "", fmt.Errorf("repo of %s: %w", l.Worktree, err)
	}

	return rel, nil
}

// makeDir is where the part's devkube Makefile is read: its own worktree, which also hosts a released UI, the host
// worktree for a part of a UI repo, or the host repo's checkout while patrol has yet to add it; t takes the host.
func (f *Flow) makeDir(ctx context.Context, i *tracker.Item, t *DevkubeTarget) (dir, skip string, err error) {
	if i.Kind != tracker.KindPart {
		return t.WT, "", nil
	}

	spec, _, err := f.db().Spec(ctx, i.ID)
	if err != nil {
		return "", "", err
	}

	if spec.UI != "" {
		if f.devCfg.Hosts[spec.UI].Repo != i.Repo {
			return "", "", fmt.Errorf("%w: kind.devkube.hosts has no entry for the UI repo %s with the host repo %s",
				devkube.ErrArg, spec.UI, i.Repo)
		}

		t.Host, t.UI = t.WT, spec.UI

		return t.WT, "", nil
	}

	h, ok := f.devCfg.Hosts[i.Repo]
	if !ok {
		return t.WT, "", nil
	}

	if t.Host, t.Added, skip, err = HostTarget(ctx, f.db(), f.worktrees, i, &h); err != nil || skip != "" {
		return "", skip, err
	}

	if !t.Added {
		return t.Host, "", nil
	}

	dir, err = f.h.Paths().Repo(h.Repo)

	return dir, "", err
}

func runArgv(ctx context.Context, argv []string, log io.Writer) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:forbidigo // a devkube make or container removal, never git
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, session.Env+"=") })

	if err := proc.RunGroup(cmd); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}

	return nil
}

// devkubeService is the service the worktree's Makefile names, "" when it cannot be read.
func (f *Flow) devkubeService(ctx context.Context, wt string) string {
	svc, _ := devkube.Default(ctx, wt, f.devCfg.Makefile.Service)

	return svc
}

// DevkubePrompt is where a test step works, what it checks and the commands it runs.
func (f *Flow) DevkubePrompt(ctx context.Context, i *tracker.Item, wt string) (string, error) {
	read := f.prompts[i.ID]
	delete(f.prompts, i.ID)

	if read == nil {
		read = &claimRead{svc: f.devkubeService(ctx, wt)}
		read.target, _, _ = f.DevkubeTarget(ctx, i)
		read.changed, _, read.changedErr = f.State(ctx, i)
	}

	t, svc, changed := read.target, read.svc, read.changed
	if read.changedErr != nil {
		return "", read.changedErr
	}

	spec, _, err := f.db().Spec(ctx, i.ID)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	host, onHost := f.devCfg.Hosts[cmp.Or(spec.UI, i.Repo)]
	onHost = onHost && t.Host != ""

	if onHost {
		uiDir := ""
		if t.UI != "" {
			uiDir = f.worktrees.Worktree(t.UI, tracker.HostBranch(i.Task))
		}

		b.WriteString(hostIntro(&spec, &host, &t, uiDir))
	} else {
		fmt.Fprintf(&b, "Worktree: %s, your cwd. Service %s, devkube namespace %s in the kube context %s; patrol holds the lease on the "+
			"namespace for this step and takes the devkube down when it ends.\n", wt, svc, t.NS, t.Kctx)
	}

	b.WriteString("Check the branch in the devkube. The checks of the part, each answered in checks with what you sent, what came " +
		"back and a verdict (passed or failed):\n")

	for n, c := range spec.Test {
		fmt.Fprintf(&b, "%d. %s\n", n+1, c)
	}

	if len(changed) > 0 {
		fmt.Fprintf(&b, "Files the branch changes: %s\n", strings.Join(changed, ", "))
	}

	root := f.h.Paths().Root

	b.WriteString(devkubeCommands(f.patrolBin(), wt, onHost))
	b.WriteString(f.queryLines())
	b.WriteString("`up` takes `--full` or `--tools`: `--full` when a check needs services of the full values (a queue, the API behind the " +
		"gateway), `--tools` for the auth gateway; a later `up` with other flags recreates the namespace. The devkube skill, with the " +
		"recipes (a token for the auth gateway, services and ports), is " +
		filepath.Join(root, ".claude", "skills", "devkube", "SKILL.md") + ".\n")
	b.WriteString("You have no Skill tool: read it with Read at that path.")

	if site := filepath.Join(root, "local", "claude", "plugin", "skills", "devkube", "SKILL.md"); siteHalf(site) {
		b.WriteString(" Its site half, with the services and ports to forward, is " + site + ", and the files it links lie beside it.")
	}

	b.WriteString("\n")

	if onHost {
		b.WriteString(f.hostCommands(i, wt, &host, t.UI != ""))
	}

	b.WriteString("Edit tracked files of the worktree only when a check needs it, never commit, and run no up or deploy while an edit " +
		"stands: patrol restores the files and lists them in the result.\n")
	b.WriteString("Say in report that the migration ran on devkube data, not stage's. Answer passed when every check passed, failed " +
		"when the branch is at fault (migration, rollout, request, check), blocked when devkube is (cluster, namespace, " +
		"timeouts the branch did not cause).\n")

	return b.String(), nil
}

// queryLines name the configured stage reads, "" with none.
func (f *Flow) queryLines() string {
	if len(f.devCfg.Queries) == 0 {
		return ""
	}

	cmds := make([]string, 0, len(f.devCfg.Queries))

	for _, q := range f.devCfg.QueryNames() {
		cmds = append(cmds, "`"+f.patrolBin()+" devkube query "+q+"`")
	}

	return "Data a request needs from stage is read with " + strings.Join(cmds, ", ") + " (each value a lower-case word). " +
		"Run the matching query before guessing request fields, and when a refusal names missing or invalid fields.\n"
}

// devkubeCommands names the commands a test step runs, each written out with the patrol binary bin and the worktree wt.
func devkubeCommands(bin, wt string, host bool) string {
	verbs := []string{
		"devkube up " + wt, "devkube deploy " + wt + " [--vars]", "devkube wait " + wt + " [SVC]",
		"devkube logs " + wt + " SVC [--job] [--since 5m] [--tail 200]",
		"devkube forward " + wt + " SVC REMOTE_PORT…", "devkube sql " + wt + " DEPLOY 'SELECT …' [--wait 5m] [-d DB] [-U USER]",
		"devkube sql " + wt + " DEPLOY 'INSERT|UPDATE|DELETE …' --write [-d DB] [-U USER]",
		"devkube exec [--file FILE] " + wt + " SVC CMD…", "devkube redis " + wt + " DEPLOY CMD…",
		"devkube http PORT /PATH [-X M] [-H 'K: V'] [-d BODY|@FILE] [--tools-auth] [--sign]",
		"devkube grpc PORT pkg.Service/Method [-H 'K: V'] [-d JSON]",
	}

	for k := range verbs {
		verbs[k] = "`" + bin + " " + verbs[k] + "`"
	}

	banned := "No kubectl, helm, docker or browser, no `down`; ask nobody.\n"
	if host {
		banned = "No kubectl, helm or docker, no `down`; ask nobody.\n"
	}

	return "Bring the part up and work its checks with these commands: " + strings.Join(verbs, ", ") +
		". `forward` prints the localhost ports it picked; run it with run_in_background and read them. " +
		"Run each command plain, as written here: no `cd`, shell variable, `$(…)`, pipe, redirect or `;`/`&&` chain; SQL holding " +
		"`$`, quotes or several statements goes through `--write --file FILE`, a new `.sql` file under the worktree. " +
		"A large `devkube http` body goes through `-d @FILE`, FILE a new `.json` file under the worktree, made with Write " +
		"after the last up or deploy. " +
		"`exec` runs CMD in the pod of deployment SVC with no shell; code holding `$` or quotes goes in a new `.php` file " +
		"under the worktree, starting with `<?php`, made with Write after the last up or deploy and run as `--file FILE` " +
		"with CMD `php`. `redis` runs redis-cli CMD (GET, SET, DEL, EXISTS…) on that deployment, and flush, config and " +
		"shutdown are refused. " +
		"Data a check needs is prepared with `sql --write`, never by editing seeds; patrol drops the namespace when the step ends. " +
		banned
}

// hostIntro opens the prompt of a part whose UI runs on the devkube of another repo, or, with uiDir, of a part that
// hosts the released UI at uiDir.
func hostIntro(spec *tracker.PartSpec, h *devkube.Host, t *DevkubeTarget, uiDir string) string {
	if uiDir != "" {
		return fmt.Sprintf("Worktree: %s, your cwd, the part's own: it hosts the devkube, namespace %s in the kube context %s. The "+
			"released UI of %s, from its default branch, is at %s; patrol holds the lease on the namespace for this step and takes "+
			"the devkube, the UI build and the UI worktree down when it ends.\n", t.WT, t.NS, t.Kctx, t.UI, uiDir)
	}

	from := "the default branch of " + h.Repo
	if spec.Host != "" && !t.Added {
		from = "the worktree of the part " + spec.Host
	}

	return fmt.Sprintf("Worktree: %s, your cwd. Its UI runs on the devkube of %s, made from %s (%s), namespace %s in the kube "+
		"context %s; patrol holds the lease on the namespace for this step and takes the devkube and the UI build down when it ends.\n",
		t.WT, h.Repo, from, t.Host, t.NS, t.Kctx)
}

// hostCommands names what a host part's step runs beside the plain verbs: the UI build, the forward and the browser;
// released says the UI is not the branch's.
func (f *Flow) hostCommands(i *tracker.Item, wt string, h *devkube.Host, released bool) string {
	bin := f.patrolBin()
	shots := filepath.Join(f.h.ItemDir(i.ID), "steps")

	login := ""
	if h.Login != "" {
		login = " Sign in through the dev OAuth as " + h.Login + "."
	}

	builds, failed := "it builds the UI's stub image", "a failed build is a failed step, its log in report."
	runs, verdict := "the host worktree", ""

	if released {
		builds = "it takes the part's own worktree and builds the released UI's stub image from the UI worktree"
		failed = "a failed UI build is blocked, its log in report, as the branch does not change the UI."
		runs = "the part's own worktree"
		verdict = " A page that breaks or a console error is failed."
	}

	return fmt.Sprintf("This is a UI check. Run `%[1]s devkube ui-up %[2]s` first, with run_in_background and its output file read after, as "+
		"a fresh worktree's install and first build take minutes: %[7]s, loads it into the cluster and "+
		"starts the watch build, and prints the build log; %[8]s "+
		"Then `devkube up` and `devkube deploy` as above: patrol runs them in %[9]s with --tools and the UI's chart "+
		"values, and adds --vars to the deploy when the host repo has kind.devkube.vars, so you pass no flag for them. "+
		"Wait for the rollouts,forward service %[3]s port %[4]d with `%[1]s devkube forward %[2]s %[3]s %[4]d`, and open "+
		"the page on the localhost port it prints with the browser, on that port only.%[5]s Per page, say in checks what it "+
		"showed, and save a screenshot with `page.screenshot` under %[6]s, giving the paths in report.%[10]s\n",
		bin, wt, h.Service, h.Port, login, shots, builds, failed, runs, verdict)
}

// siteHalf says the site half of the devkube skill is a file.
func siteHalf(path string) bool {
	fi, err := os.Stat(path)

	return err == nil && fi.Mode().IsRegular()
}
