package issueflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/checkout"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/nodemodules"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

const (
	mainBranch = "main"

	treeConflict = flow.TreeConflict
	treeEmpty    = tracker.TreeEmpty
	textNone     = "none"
)

var (
	ErrNotMain  = land.ErrNotMain
	ErrConflict = land.ErrConflict
	ErrMoved    = land.ErrMoved

	ErrUnrelated = errors.New("worktree shares no history with main")

	ErrNestedRepo = land.ErrNestedRepo
)

// issueCheckout is an issue's checkout: a worktree of this repo off main under _work/issues/lanes.
type issueCheckout struct{ r *Runner }

func (l issueCheckout) Create(ctx context.Context, i *tracker.Item) error {
	return l.r.createWorktree(ctx, i)
}

func (l issueCheckout) Remove(ctx context.Context, i *tracker.Item) error {
	return l.r.removeWorktree(ctx, i.ID)
}

func (l issueCheckout) Dir(i *tracker.Item) string { return l.r.Worktree(i.ID) }

func (l issueCheckout) State(ctx context.Context, i *tracker.Item) (changed []string, tree string, err error) {
	return l.r.state(ctx, i.ID)
}

func (l issueCheckout) Cwd(*tracker.Item) string { return l.r.paths.Root }

func (l issueCheckout) Settings(role string, item int64) (string, error) {
	return l.r.steps.Settings(role, item)
}

// Lane is the issue's preview and write-gate name.
func Lane(id int64) string { return engine.Lane(id) }

func (r *Runner) Worktree(id int64) string { return LaneDir(r.paths.Work, id) }

// LaneDir is the worktree of issue id under the work dir.
func LaneDir(work string, id int64) string { return filepath.Join(work, "issues", "lanes", Lane(id)) }

// DumpDir is the dump dir of the issue whose lane is named lane.
func DumpDir(work, lane string) string { return filepath.Join(work, "issues", "dumps", lane) }

func (r *Runner) proposedDir(id int64) string {
	return filepath.Join(r.paths.Work, "issues", "proposed-"+strconv.FormatInt(id, 10))
}

func Branch(id int64) string { return "steward-" + Lane(id) }

// createWorktree adds the issue's worktree off main, or keeps the one there; its node modules come outside the tick.
func (r *Runner) createWorktree(ctx context.Context, i *tracker.Item) error {
	wt := r.Worktree(i.ID)

	if _, err := os.Stat(filepath.Join(wt, ".git")); err == nil {
		r.modulesPending(ctx, i.ID)

		return nil
	}

	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		return fmt.Errorf("lanes dir: %w", err)
	}

	if err := r.addLane(ctx, r.paths.Root, wt, checkout.ResetBranch, Branch(i.ID), mainBranch); err != nil {
		return fmt.Errorf("worktree of #%d: %w", i.ID, err)
	}

	r.modulesPending(ctx, i.ID)

	return nil
}

// dropModulesLink removes a link at dst: npm ci through it would rewrite the modules it points at, the root's included.
func dropModulesLink(dst string) error {
	if fi, err := os.Lstat(dst); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if err = os.Remove(dst); err != nil {
			return fmt.Errorf("drop linked node modules: %w", err)
		}
	}

	return nil
}

// copyModules clones the root's node modules into a lane that has none.
func copyModules(ctx context.Context, src, dst string) error {
	if _, err := proc.Output(ctx, "cp", "-Rc", src, dst); err != nil {
		return fmt.Errorf("clone node modules: %w", err)
	}

	return nil
}

// seedModules clones the root's node modules into a lane with the same lock, reinstalling stale root ones first, else
// copies them into a lane that has none; done says the modules are in place.
func seedModules(ctx context.Context, stale func(ui string) bool,
	install func(ctx context.Context, ui string) error, rootUI, ui string,
) (done bool, err error) {
	src, dst := filepath.Join(rootUI, "node_modules"), filepath.Join(ui, "node_modules")
	_, dstErr := os.Stat(dst)
	wanted := (dstErr != nil || stale(ui)) && sameLock(rootUI, ui)

	if wanted && stale(rootUI) {
		if err = nodemodules.Ensure(ctx, rootUI, stale, nil, install); err != nil {
			return false, fmt.Errorf("root node modules: %w", err)
		}
	}

	_, srcErr := os.Stat(src)

	if srcErr == nil && wanted && !stale(rootUI) {
		return true, cloneModules(ctx, src, dst)
	}

	if dstErr != nil && srcErr == nil {
		return false, copyModules(ctx, src, dst)
	}

	return false, nil
}

// laneModules clones the root's ui/node_modules into a lane that lacks them or holds stale ones when the lane's lock
// is the root's, reinstalling the root's stale modules first; otherwise it reinstalls when the lock is newer.
func (r *Runner) laneModules(ctx context.Context, wt string) error {
	ui := filepath.Join(wt, "ui")

	if _, err := os.Stat(filepath.Join(ui, "package.json")); err != nil {
		return nil //nolint:nilerr // a lane without a page has no modules
	}

	if !r.modulesReady(wt) {
		if err := r.endLive(ctx, filepath.Base(wt), "the worktree gets new node modules"); err != nil {
			return err
		}
	}

	install := func(ctx context.Context, ui string) error {
		return r.stoppable(ctx, func(ctx context.Context) error { return r.steps.NPMCI(ctx, ui) })
	}

	seed := func(ctx context.Context) (bool, error) {
		if err := dropModulesLink(filepath.Join(ui, "node_modules")); err != nil {
			return false, err
		}

		return seedModules(ctx, r.laneHost.ModulesStale, install, filepath.Join(r.paths.Root, "ui"), ui)
	}

	return nodemodules.Ensure(ctx, ui, r.laneHost.ModulesStale, seed, install)
}

// sameLock says both page dirs hold a package-lock.json with the same bytes.
func sameLock(a, b string) bool {
	x, xerr := os.ReadFile(filepath.Join(a, "package-lock.json"))
	y, yerr := os.ReadFile(filepath.Join(b, "package-lock.json"))

	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}

// cloneModules replaces dst with a clone of src and marks it installed now; the other files keep src's mtimes.
func cloneModules(ctx context.Context, src, dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("drop stale node modules: %w", err)
	}

	if _, err := proc.Output(ctx, "cp", "-Rc", src, dst); err != nil {
		return fmt.Errorf("clone node modules: %w", err)
	}

	now := time.Now()

	if err := os.Chtimes(filepath.Join(dst, ".package-lock.json"), now, now); err != nil {
		return fmt.Errorf("mark node modules: %w", err)
	}

	return nil
}

// modulesReady says laneModules has nothing to do in wt.
func (r *Runner) modulesReady(wt string) bool {
	ui := filepath.Join(wt, "ui")

	if _, err := os.Stat(filepath.Join(ui, "package.json")); err != nil {
		return true
	}

	if fi, err := os.Lstat(filepath.Join(ui, "node_modules")); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return false
	}

	if _, err := os.Stat(filepath.Join(ui, "node_modules")); err != nil {
		if _, serr := os.Stat(filepath.Join(r.paths.Root, "ui", "node_modules")); serr == nil {
			return false
		}
	}

	return !r.laneHost.ModulesStale(ui)
}

// modulesPending says the issue's lane still waits for its node modules, which laneModules brings outside the tick.
func (r *Runner) modulesPending(ctx context.Context, id int64) bool {
	wt := r.Worktree(id)
	if r.modulesReady(wt) {
		return false
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.preparing[id] != nil {
		return true
	}

	free := context.WithoutCancel(ctx)
	run, cancel := context.WithCancel(free)
	prep := &lanePrep{cancel: cancel, done: make(chan struct{})}
	r.preparing[id] = prep

	r.flights.Go(fmt.Sprintf("modules #%d", id), supervise.Cut, func() {
		defer cancel()

		cctx, cut := withCut(run)
		err := r.laneModules(cctx, wt)
		canceled := run.Err() != nil

		r.toldMu.Lock()
		delete(r.preparing, id)
		r.toldMu.Unlock()
		// stopModules may wait under r.mu, so done closes before anything that could take it.
		close(prep.done)

		if err != nil && !canceled && !cut.Load() {
			r.problem(free, id, "node modules: "+err.Error())
		}

		// A wake while stopped would start a refused run that wakes the next; resumeChecks wakes.
		if !cut.Load() || !r.ChecksStopped() {
			r.wake()
		}
	})

	return true
}

// lanePrep is a running module run of an issue's lane; done closes when it stops writing there.
type lanePrep struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// stopModules cancels the issue's module run, if any, and waits for it to end.
func (r *Runner) stopModules(id int64) {
	r.toldMu.Lock()
	prep := r.preparing[id]
	r.toldMu.Unlock()

	if prep == nil {
		return
	}

	prep.cancel()
	<-prep.done
}

// removeWorktree drops the issue's worktree, branch, drafts, synced local/ files, proposal copies, preview port and
// preview files; its uploads, shots and logs stay until prune.
func (r *Runner) removeWorktree(ctx context.Context, id int64) error {
	v, _ := r.removing.LoadOrStore(id, new(sync.Mutex))
	mu := v.(*sync.Mutex) //nolint:forcetypeassert // removing holds only these

	mu.Lock()
	defer mu.Unlock()

	r.stopModules(id)

	if err := r.endLive(ctx, Lane(id), "the issue's worktree went"); err != nil {
		return err
	}

	if err := r.removeLaneDir(ctx, id); err != nil {
		return err
	}

	if err := r.dropBranch(ctx, Branch(id)); err != nil {
		return fmt.Errorf("#%d: %w", id, err)
	}

	if err := proc.DropRefs(ctx, r.paths.Root,
		conflictRef(id), conflictMark(id), markersRef(id), reviewedRef(id), unrelatedRef(id), answeredRef(id)); err != nil {
		return fmt.Errorf("drop conflict ref of #%d: %w", id, err)
	}

	for _, dir := range []string{r.proposedDir(id), r.proposedLocalDir(id), r.proposalCopiesDir(id)} {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("issue files: %w", err)
		}
	}

	return r.laneHost.DropPreview(ctx, Lane(id))
}

// removeLaneDir removes the issue's lane dir through git, or plainly when git does not list it, a failed removal's
// leftover included.
func (r *Runner) removeLaneDir(ctx context.Context, id int64) error {
	if err := checkout.Drop(ctx, r.paths.Root, r.Worktree(id)); err != nil {
		return fmt.Errorf("worktree of #%d: %w", id, err)
	}

	return nil
}

// OrphanLanes lists the issues with a lane dir or branch that are landed, or gone or closed with no registered
// worktree: what SweepLanes removes.
func (r *Runner) OrphanLanes(ctx context.Context) ([]int64, error) {
	found, err := r.laneIDs(ctx)

	var ids []int64

	errs := []error{err}

	for _, id := range found {
		orphan, oerr := r.orphanLane(ctx, id)
		if oerr != nil {
			errs = append(errs, oerr)
		}

		if orphan {
			ids = append(ids, id)
		}
	}

	return ids, errors.Join(errs...)
}

// laneIDs lists, sorted, the issues with a lane dir or a local lane branch.
func (r *Runner) laneIDs(ctx context.Context) ([]int64, error) {
	var (
		names []string
		errs  []error
	)

	entries, err := os.ReadDir(filepath.Join(r.paths.Work, "issues", "lanes"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, fmt.Errorf("list lane dirs: %w", err))
	}

	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}

	out, err := proc.Git(ctx, r.paths.Root, "for-each-ref", "--format=%(refname)", "refs/heads")
	if err != nil {
		errs = append(errs, fmt.Errorf("list lane branches: %w", err))
	}

	for ref := range strings.SplitSeq(out, "\n") {
		if name, ok := strings.CutPrefix(ref, "refs/heads/steward-"); ok {
			names = append(names, name)
		}
	}

	var ids []int64

	for _, name := range names {
		if id, ok := laneID(name); ok {
			ids = append(ids, id)
		}
	}

	slices.Sort(ids)

	return slices.Compact(ids), errors.Join(errs...)
}

// laneID is the issue whose Lane is name.
func laneID(name string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(name, "i"), 10, 64)

	return id, err == nil && Lane(id) == name
}

// SweepLanes removes what OrphanLanes lists and returns how many lost both their dir and branch.
func (r *Runner) SweepLanes(ctx context.Context) (int, error) {
	ids, err := r.OrphanLanes(ctx)
	errs := []error{err}
	n := 0

	for _, id := range ids {
		if rerr := r.removeWorktree(ctx, id); rerr != nil {
			errs = append(errs, rerr)
		}

		if r.laneGone(ctx, id) {
			n++
		}
	}

	return n, errors.Join(errs...)
}

// laneGone says the issue has neither a lane dir nor a branch.
func (r *Runner) laneGone(ctx context.Context, id int64) bool {
	if _, err := os.Stat(r.Worktree(id)); !errors.Is(err, os.ErrNotExist) {
		return false
	}

	_, err := proc.VerifyRef(ctx, r.paths.Root, "refs/heads/"+Branch(id))

	return err != nil
}

func (r *Runner) orphanLane(ctx context.Context, id int64) (bool, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil && !errors.Is(err, tracker.ErrNoItem) {
		return false, fmt.Errorf("get #%d: %w", id, err)
	}

	if err == nil && i.State == tracker.StateLanded {
		return true, nil
	}

	if err == nil && !slices.Contains(tracker.SettledStates(), i.State) {
		return false, nil
	}

	known, err := checkout.Registered(ctx, r.paths.Root, r.Worktree(id))
	if err != nil {
		return false, fmt.Errorf("list worktrees for #%d: %w", id, err)
	}

	return !known, nil
}

// SketchLane is the lane of the designer's sketch in area run run: its worktree and previews are named for it.
func SketchLane(run int64) string { return "s" + strconv.FormatInt(run, 10) }

// SketchDir is the worktree of the sketch in area run run.
func SketchDir(work string, run int64) string {
	return filepath.Join(work, "issues", "lanes", SketchLane(run))
}

func SketchBranch(run int64) string { return "steward-" + SketchLane(run) }

// AddSketch adds the sketch's worktree at the root's HEAD on branch, SketchBranch(run) when empty, its node modules
// cloned, and returns its dir; a failure leaves what it made for RemoveSketch.
func (r *Runner) AddSketch(ctx context.Context, run int64, branch string) (string, error) {
	wt := SketchDir(r.paths.Work, run)

	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		return wt, fmt.Errorf("lanes dir: %w", err)
	}

	kind, name := checkout.ResetBranch, SketchBranch(run)
	if branch != "" {
		kind, name = checkout.NewBranch, branch
	}

	if err := checkout.Add(ctx, r.paths.Root, wt, kind, name, "HEAD"); err != nil {
		return wt, fmt.Errorf("sketch worktree of run #%d: %w", run, err)
	}

	return wt, r.laneModules(ctx, wt)
}

// ErrChatBranch is a branch name a worktree chat cannot take.
var ErrChatBranch = errors.New("bad branch")

// CheckChatBranch refuses a branch name git does not take or that already exists.
func (r *Runner) CheckChatBranch(ctx context.Context, branch string) error {
	if _, err := proc.Git(ctx, r.paths.Root, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("%w: %q is no branch name", ErrChatBranch, branch)
	}

	if _, err := proc.VerifyRef(ctx, r.paths.Root, "refs/heads/"+branch); err == nil {
		return fmt.Errorf("%w: branch %s already exists", ErrChatBranch, branch)
	}

	return nil
}

// sketchBranch is the branch of the sketch's worktree, else SketchBranch(run); with no .git there git reads _work's.
func (r *Runner) sketchBranch(ctx context.Context, run int64) string {
	wt := SketchDir(r.paths.Work, run)
	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		return SketchBranch(run)
	}

	out, err := proc.ShortSymref(ctx, wt, "HEAD")
	if b := strings.TrimSpace(out); err == nil && b != "" {
		return b
	}

	return SketchBranch(run)
}

// RemoveSketch ends the sketch's preview and drops its worktree, branch, port and preview files; what is gone is no error.
func (r *Runner) RemoveSketch(ctx context.Context, run int64) error {
	wt := SketchDir(r.paths.Work, run)
	branch := r.sketchBranch(ctx, run)
	errs := []error{r.laneHost.DropPreview(ctx, SketchLane(run))}

	if _, err := os.Stat(wt); err == nil {
		if err = checkout.Discard(ctx, r.paths.Root, wt); err != nil {
			errs = append(errs, fmt.Errorf("remove sketch worktree of run #%d: %w", run, err))
		}
	}

	return errors.Join(append(errs, r.dropBranch(ctx, branch))...)
}

// dropBranch deletes branch when it exists; one gone meanwhile is no error.
func (r *Runner) dropBranch(ctx context.Context, branch string) error {
	if _, err := proc.VerifyRef(ctx, r.paths.Root, "refs/heads/"+branch); err != nil {
		return nil //nolint:nilerr // no branch, nothing to drop
	}

	if _, err := proc.Git(ctx, r.paths.Root, "branch", "-D", branch); err != nil {
		if left, lerr := proc.Git(ctx, r.paths.Root, "for-each-ref", "refs/heads/"+branch); lerr == nil && left == "" {
			return nil
		}

		return fmt.Errorf("drop branch %s: %w", branch, err)
	}

	return nil
}

// OrphanProposed lists the proposed-N dirs whose lane worktree dir is gone.
func (r *Runner) OrphanProposed() ([]string, error) {
	dirs, err := filepath.Glob(filepath.Join(r.paths.Work, "issues", "proposed-*"))
	if err != nil {
		return nil, fmt.Errorf("list proposed dirs: %w", err)
	}

	var orphans []string

	for _, d := range dirs {
		id, perr := strconv.ParseInt(strings.TrimPrefix(filepath.Base(d), "proposed-"), 10, 64)
		if perr != nil {
			continue
		}

		if _, serr := os.Stat(r.Worktree(id)); serr != nil {
			orphans = append(orphans, d)
		}
	}

	return orphans, nil
}

// SweepProposed removes the proposed-N dirs whose lane worktree dir is gone and returns how many.
func (r *Runner) SweepProposed() (int, error) {
	dirs, err := r.OrphanProposed()
	if err != nil {
		return 0, err
	}

	var errs []error

	n := 0

	for _, d := range dirs {
		if rerr := os.RemoveAll(d); rerr != nil {
			errs = append(errs, fmt.Errorf("remove proposed dir %s: %w", filepath.Base(d), rerr))

			continue
		}

		n++
	}

	return n, errors.Join(errs...)
}

// sketchReport is the pending sketch dir's file for the designer's report; every other file there is a shot.
const sketchReport = "report.md"

// sketchPendingDir holds an adopted sketch's report and shots until Take records them as the issue's mockup.
func (r *Runner) sketchPendingDir(id int64) string { return filepath.Join(r.ItemDir(id), "sketch") }

// ParseSketch splits a sketch chat's result into its title, the first line, and its body, the rest; ok only for a
// title and a `Done when:` line in the body.
func ParseSketch(text string) (title, body string, ok bool) {
	first, rest, _ := strings.Cut(text, "\n")
	title, body = strings.TrimSpace(first), strings.TrimSpace(rest)

	if title == "" {
		return "", "", false
	}

	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Done when:") {
			return title, body, true
		}
	}

	return "", "", false
}

// AdoptSketch makes the sketch of run the lane of issue id, its changes committed unsigned, and keeps the report and
// the chat's run dir files for Take. A failure leaves neither the sketch nor a lane.
func (r *Runner) AdoptSketch(ctx context.Context, run, id int64, runDir, report string) error {
	if err := r.AdoptChatTree(ctx, run, id, "Sketch of run #"+strconv.FormatInt(run, 10)); err != nil {
		return err
	}

	if err := r.keepSketchFiles(id, runDir, report); err != nil {
		return errors.Join(err, r.removeWorktree(ctx, id), os.RemoveAll(r.sketchPendingDir(id)))
	}

	return nil
}

// AdoptChatTree makes SketchDir of the chat run the lane of issue id, its changes committed unsigned as subject and
// its branch renamed to Branch(id). A failure leaves neither the worktree nor a lane.
func (r *Runner) AdoptChatTree(ctx context.Context, run, id int64, subject string) (err error) {
	wt, lane, branch := SketchDir(r.paths.Work, run), r.Worktree(id), r.sketchBranch(ctx, run)

	defer func() {
		if err != nil {
			err = errors.Join(err, r.RemoveSketch(ctx, run), r.removeWorktree(ctx, id), r.dropBranch(ctx, branch))
		}
	}()

	if derr := r.laneHost.DropPreview(ctx, SketchLane(run)); derr != nil {
		return derr
	}

	if _, err = proc.Git(ctx, wt, "add", "-A"); err != nil {
		return fmt.Errorf("stage chat worktree of run #%d: %w", run, err)
	}

	changed, err := proc.Git(ctx, wt, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("chat worktree status of run #%d: %w", run, err)
	}

	if changed != "" {
		if _, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "commit", "--quiet", "-m", subject); err != nil {
			return fmt.Errorf("commit chat worktree of run #%d: %w", run, err)
		}
	}

	if _, err = proc.Git(ctx, r.paths.Root, "worktree", "move", wt, lane); err != nil {
		return fmt.Errorf("move chat worktree of run #%d to #%d: %w", run, id, err)
	}

	if _, err = proc.Git(ctx, r.paths.Root, "branch", "-m", branch, Branch(id)); err != nil {
		return fmt.Errorf("rename chat branch of run #%d: %w", run, err)
	}

	return nil
}

// keepSketchFiles writes the report and copies each png and jpeg file of runDir that stays inside it into the pending dir.
func (r *Runner) keepSketchFiles(id int64, runDir, report string) error {
	pending := r.sketchPendingDir(id)

	if err := os.MkdirAll(pending, 0o755); err != nil {
		return fmt.Errorf("sketch dir: %w", err)
	}

	if err := os.WriteFile(filepath.Join(pending, sketchReport), []byte(report), 0o600); err != nil {
		return fmt.Errorf("sketch report: %w", err)
	}

	base, err := filepath.EvalSymlinks(runDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("run dir: %w", err)
	}

	err = filepath.WalkDir(runDir, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}

		src, ok := inside(base, runDir, path)
		if !ok || !isImage(path) {
			return nil
		}

		_, cerr := copyShot(src, pending)

		return cerr
	})
	if err != nil {
		return fmt.Errorf("copy run dir files: %w", err)
	}

	return nil
}

func isImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg":
		return true
	}

	return false
}

// recordSketch records the pending sketch as the issue's ended mockup step, then removes the pending dir.
func (r *Runner) recordSketch(ctx context.Context, i *tracker.Item) error {
	pending := r.sketchPendingDir(i.ID)

	report, err := os.ReadFile(filepath.Join(pending, sketchReport))
	if err != nil {
		return fmt.Errorf("sketch report: %w", err)
	}

	entries, err := os.ReadDir(pending)
	if err != nil {
		return fmt.Errorf("sketch dir: %w", err)
	}

	var shots []string

	for _, e := range entries {
		if e.Name() != sketchReport {
			shots = append(shots, e.Name())
		}
	}

	st, err := r.t.StartStep(ctx, i.ID, tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
	if err != nil {
		return err
	}

	if err = r.addShots(ctx, &st, pending, shots); err != nil {
		_, _ = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResStopped})

		return err
	}

	end := tracker.End{Result: tracker.ResDone, Output: tracker.Output{Report: string(report)}}
	end.Tree, end.Base, _ = r.treeAndBase(ctx, i)

	if _, err = r.t.EndStep(ctx, st.ID, &end); err != nil {
		return err
	}

	if err = os.RemoveAll(pending); err != nil {
		return fmt.Errorf("remove sketch dir: %w", err)
	}

	return nil
}

// SketchDue says a designer's chat can work on the issue's lane: the issue is in work or asking and its next step,
// waiting for a slot, is the mockup, or its last mockup step has an unanswered ask.
func SketchDue(i *tracker.Item, steps []tracker.Step, asks []tracker.Ask, next string) bool {
	if i.Kind != tracker.KindIssue || i.State != tracker.StateWorking && i.State != tracker.StateAsking {
		return false
	}

	if next == tracker.StepMockup {
		return true
	}

	last := flow.LastEnded(steps, tracker.StepMockup)

	return last != nil && slices.ContainsFunc(asks, func(a tracker.Ask) bool { return a.Step == last.ID && a.Answered == 0 })
}

// CheckSketch refuses a sketch on the issue unless SketchDue holds, its lane exists and no step of it runs.
func (r *Runner) CheckSketch(ctx context.Context, id int64) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return err
	}

	asks, err := r.t.Asks(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case !SketchDue(&i, steps, asks, r.NextSteps()[id]):
		return fmt.Errorf("%w: #%d has no mockup due", tracker.ErrState, id)
	case slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Ended == 0 }):
		return fmt.Errorf("%w: #%d has a step running", tracker.ErrState, id)
	}

	if _, err = os.Stat(filepath.Join(r.Worktree(id), ".git")); err != nil {
		return fmt.Errorf("%w: #%d has no worktree", tracker.ErrState, id)
	}

	return nil
}

// RecordSketch records a designer's chat on the issue's lane as its ended mockup step: the lane's ui/ changes are
// committed unsigned, the open asks close and the issue is back in work, so the flow asks again on the new step.
func (r *Runner) RecordSketch(ctx context.Context, id int64, runDir, report string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.laneFlight(ctx, id); err != nil {
		return err
	}

	i, err := r.sketchIssue(ctx, id)
	if err != nil {
		return err
	}

	if err := r.laneHost.EndPreview(ctx, Lane(id)); err != nil {
		return err
	}

	if err := r.commitSketch(ctx, id); err != nil {
		return err
	}

	if err := r.keepSketchFiles(id, runDir, report); err != nil {
		return err
	}

	if err := r.reopenForSketch(ctx, &i); err != nil {
		return err
	}

	return r.recordSketch(ctx, &i)
}

// sketchIssue is the issue in work or asking whose lane exists.
func (r *Runner) sketchIssue(ctx context.Context, id int64) (tracker.Item, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return i, err
	}

	if i.Kind != tracker.KindIssue || i.State != tracker.StateWorking && i.State != tracker.StateAsking {
		return i, fmt.Errorf("%w: #%d is %s", tracker.ErrState, id, i.State)
	}

	if _, err = os.Stat(filepath.Join(r.Worktree(id), ".git")); err != nil {
		return i, fmt.Errorf("%w: #%d has no worktree", tracker.ErrState, id)
	}

	return i, nil
}

// reopenForSketch closes the open asks and puts an asking issue back to work, for a new mockup step to take its ask.
func (r *Runner) reopenForSketch(ctx context.Context, i *tracker.Item) error {
	if err := r.t.CloseAsks(ctx, i.ID); err != nil {
		return err
	}

	if i.State != tracker.StateAsking {
		return nil
	}

	return r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{})
}

// commitSketch commits the lane's ui/ changes unsigned, when there are any.
func (r *Runner) commitSketch(ctx context.Context, id int64) error {
	wt := r.Worktree(id)

	if _, err := os.Stat(filepath.Join(wt, "ui")); err != nil {
		return nil //nolint:nilerr // a lane without ui/ has nothing drawn
	}

	if _, err := proc.Git(ctx, wt, "add", "-A", "--", "ui"); err != nil {
		return fmt.Errorf("stage sketch of #%d: %w", id, err)
	}

	changed, err := proc.Git(ctx, wt, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return fmt.Errorf("sketch status of #%d: %w", id, err)
	}

	if changed == "" {
		return nil
	}

	subject := "Sketch of #" + strconv.FormatInt(id, 10)
	if _, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "commit", "--quiet", "-m", subject); err != nil {
		return fmt.Errorf("commit sketch of #%d: %w", id, err)
	}

	return nil
}

// DropLanePreview ends the preview of the issue's lane; its live page stays.
func (r *Runner) DropLanePreview(ctx context.Context, id int64) error {
	return r.laneHost.EndPreview(ctx, Lane(id))
}

func conflictRef(id int64) string { return "refs/patrol/conflict/" + Lane(id) }

// answeredRef is the lane commit of an answered Land a refresh set aside.
func answeredRef(id int64) string { return "refs/patrol/answered/" + Lane(id) }

// markersRef points at the worktree as a conflict's pick left it, conflict markers in, on the main it was picked onto;
// its commit body lists the conflicted files.
func markersRef(id int64) string { return "refs/patrol/markers/" + Lane(id) }

// markedFiles are the files markersRef lists as conflicted, nil when there is no ref or no list.
func markedFiles(ctx context.Context, wt string, id int64) ([]string, error) {
	if _, err := proc.VerifyRef(ctx, wt, markersRef(id)); err != nil {
		return nil, nil //nolint:nilerr // no markers ref is an unknown list
	}

	body, err := proc.Git(ctx, wt, "log", "-1", "--format=%b", markersRef(id))
	if err != nil || body == "" {
		return nil, err
	}

	return strings.Split(body, "\n"), nil
}

// resolutionBase is the commit whose diff to the worktree holds only what the conflict's resolution changed: the markers
// snapshot, carried onto the main the lane sits on now; "" when there is none or it does not carry.
func (r *Runner) resolutionBase(ctx context.Context, id int64) string {
	wt := r.Worktree(id)

	markers, err := proc.VerifyRef(ctx, wt, markersRef(id))
	if err != nil {
		return ""
	}

	parent, err := proc.Git(ctx, wt, "rev-parse", "--verify", "--quiet", markers+"^")
	if err != nil {
		return ""
	}

	base, err := r.laneBase(ctx, wt)
	if err != nil {
		return ""
	}

	if parent == base {
		return markersRef(id)
	}

	moved, err := engine.MovedSnapshot(ctx, wt, markers, parent, base)
	if err != nil {
		return ""
	}

	return moved
}

func reviewedRef(id int64) string                                { return engine.ReviewedRef(id) }
func scratchTree(ctx context.Context, wt string) (string, error) { return engine.ScratchTree(ctx, wt) }

// sameKey is a review round's snapshot compared with the worktree's tree on base.
type sameKey struct {
	step       int64
	base, tree string
}

// sameReview is the newest ended review step when its snapshot, moved onto in.Base, is the worktree's index and the
// local edits are those it read; 0 for none. The index must hold the whole worktree.
func (r *Runner) sameReview(ctx context.Context, in *flow.Input, edits []localEdit) (int64, error) {
	c := movedReview(in)
	if c == nil {
		return 0, nil
	}

	key := sameKey{step: c.ID, base: in.Base, tree: in.Tree}

	r.toldMu.Lock()
	same, known := r.same[key]
	r.toldMu.Unlock()

	if known || !r.ReviewedBy(ctx, &in.Item, c.ID) {
		return same, nil
	}

	matches, err := r.movedMatches(ctx, in, c, edits)
	if err != nil {
		return 0, err
	}

	if matches {
		same = c.ID
	}

	r.toldMu.Lock()
	_, known = r.same[key]
	r.same[key] = same
	r.toldMu.Unlock()

	if matches && !known {
		r.sayf("steward: #%d is the change review round %d read, moved onto the new main", in.Item.ID, c.Round)
	}

	return same, nil
}

// movedReview is the newest ended review step when it gave a verdict on another base and tree, nil otherwise.
func movedReview(in *flow.Input) *tracker.Step {
	for k := range slices.Backward(in.Steps) {
		c := &in.Steps[k]
		if c.Step != tracker.StepReview || c.Ended == 0 {
			continue
		}

		verdict := c.Result == tracker.ResClean || c.Result == tracker.ResFindings
		if verdict && c.Base != "" && c.Base != in.Base && c.Tree != in.Tree {
			return c
		}

		break
	}

	return nil
}

// movedMatches says round c's change with edits hashes to c.Tree and its snapshot moved onto in.Base is the index, or,
// for a change adding a migration, changes in.Base as the index does but for the stamp.
func (r *Runner) movedMatches(ctx context.Context, in *flow.Input, c *tracker.Step, edits []localEdit) (bool, error) {
	wt, ref := r.Worktree(in.Item.ID), reviewedRef(in.Item.ID)

	moved, err := engine.MovedTree(ctx, wt, ref, c.Base, in.Base)
	if proc.ExitCode(err) == 1 {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	now, err := proc.Git(ctx, wt, "write-tree")
	if err != nil {
		return false, err
	}

	_, diff, err := rawDiff(ctx, wt, c.Base, ref)
	if err != nil || changeHash(diff, edits) != c.Tree {
		return false, err
	}

	if now == moved {
		return true, nil
	}

	_, carried, err := rawDiff(ctx, wt, in.Base, moved)
	if err != nil || stampless(carried) == carried {
		return false, err
	}

	_, here, err := rawDiff(ctx, wt, in.Base, now)
	if err != nil {
		return false, err
	}

	return changeHash(carried, edits) == changeHash(here, edits), nil
}

// conflictMark points at the lane commit a real conflict set aside; a clean land rebase moves conflictRef off it.
func conflictMark(id int64) string { return "refs/patrol/conflicted/" + Lane(id) }

// resolution is the lane set aside by a conflict now resolved: nil when the newest set-aside commit came from a clean
// rebase. Its files are the conflicted ones and those of that commit or the worktree whose patch against main differs
// from the commit's; with the conflicted ones unknown it is empty.
func (r *Runner) resolution(ctx context.Context, id int64, edits []localEdit) (*flow.Resolution, error) {
	wt := r.Worktree(id)

	sha := conflictCommit(ctx, wt, id)
	if sha == "" {
		return nil, nil //nolint:nilnil // no conflict was set aside
	}

	conflicted, err := markedFiles(ctx, wt, id)
	if err != nil {
		return nil, err
	}

	if len(conflicted) == 0 {
		return &flow.Resolution{}, nil
	}

	was, err := proc.Git(ctx, wt, "merge-base", mainBranch, sha)
	if err != nil {
		return nil, err
	}

	names, diff, err := rawDiff(ctx, wt, was, sha)
	if err != nil {
		return nil, err
	}

	here, hereDiff, err := r.laneChange(ctx, wt)
	if err != nil {
		return nil, err
	}

	before, err := splitPatches(names, diff)
	if err != nil {
		return nil, err
	}

	after, err := splitPatches(here, hereDiff)
	if err != nil {
		return nil, err
	}

	res := &flow.Resolution{Tree: changeHash(diff, edits)}
	seen := map[string]bool{}

	for _, p := range slices.Concat(conflicted, names, here) {
		if !seen[p] && (slices.Contains(conflicted, p) || patchID(before[p]) != patchID(after[p])) {
			res.Files = append(res.Files, p)
		}

		seen[p] = true
	}

	return res, nil
}

// splitPatches keys each file's sections of a rawDiff patch by the path names lists; a typechange's two share one key.
func splitPatches(names []string, diff string) (map[string]string, error) {
	listed := make(map[string]bool, len(names))
	for _, n := range names {
		listed[n] = true
	}

	out := make(map[string]string, len(names))

	for rest := diff; rest != ""; {
		sec := rest
		if k := strings.Index(rest, "\n"+diffHeader); k >= 0 {
			sec, rest = rest[:k], rest[k+1:]
		} else {
			rest = ""
		}

		header, _, _ := strings.Cut(sec, "\n")

		name, ok := headerPath(header, listed)
		if !ok {
			return nil, fmt.Errorf("diff section %q names no changed file", header)
		}

		sec = strings.TrimSpace(sec)
		if prev, had := out[name]; had {
			sec = prev + "\n" + sec
		}

		out[name] = sec
	}

	return out, nil
}

const diffHeader = "diff --git "

// headerPath is the listed path a `diff --git` header names; without renames both sides are the same path.
func headerPath(header string, listed map[string]bool) (string, bool) {
	sides, ok := strings.CutPrefix(header, diffHeader)
	if !ok || len(sides)%2 == 0 || sides[len(sides)/2] != ' ' {
		return "", false
	}

	side := sides[:len(sides)/2]

	// git C-quotes an unusual side, prefix included.
	if strings.HasPrefix(side, `"`) {
		var err error
		if side, err = strconv.Unquote(side); err != nil {
			return "", false
		}
	}

	if len(side) > 2 && side[1] == '/' && listed[side[2:]] {
		return side[2:], true
	}

	return side, listed[side]
}

// conflictCommit is the lane commit a real conflict set aside, "" when conflictRef holds none or a clean rebase's.
func conflictCommit(ctx context.Context, wt string, id int64) string {
	sha, err := proc.VerifyRef(ctx, wt, conflictRef(id))
	if err != nil {
		return ""
	}

	if mark, merr := proc.VerifyRef(ctx, wt, conflictMark(id)); merr != nil || mark != sha {
		return ""
	}

	return sha
}

// commitTime is the commit time of sha in wt, read by git once per sha.
func (r *Runner) commitTime(ctx context.Context, wt, sha string) (int64, error) {
	r.toldMu.Lock()
	at, ok := r.commitTimes[sha]
	r.toldMu.Unlock()

	if ok {
		return at, nil
	}

	when, err := proc.Git(ctx, wt, "show", "-s", "--format=%ct", sha)
	if err != nil {
		return 0, err
	}

	if at, err = strconv.ParseInt(when, 10, 64); err != nil {
		return 0, fmt.Errorf("commit time of %s: %w", sha, err)
	}

	r.toldMu.Lock()
	if r.commitTimes == nil {
		r.commitTimes = map[string]int64{}
	}

	r.commitTimes[sha] = at
	r.toldMu.Unlock()

	return at, nil
}

// patchKey names what unchangedSince's patch comparison reads: the set-aside commit, the files, the lane's index, its
// HEAD and main; false when a part of it cannot be read from files.
func patchKey(ctx context.Context, wt, sha string, files []string) (string, bool) {
	index, ok := proc.IndexStamp(wt)
	if !ok {
		return "", false
	}

	heads, err := proc.RevParse(ctx, wt, "HEAD", mainBranch)
	if err != nil {
		return "", false
	}

	return fmt.Sprintf("%s %q %s %s", sha, files, index, heads), true
}

// seenUnchanged is the patch comparison kept in the issue's lane snapshot at key.
func (r *Runner) seenUnchanged(id int64, key string) (same, ok bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	same, ok = r.lanes[id].unchanged[key]

	return same, ok
}

// keepUnchanged keeps the patch comparison at key in the issue's lane snapshot, dropped with it.
func (r *Runner) keepUnchanged(id int64, key string, same bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	seen, ok := r.lanes[id]
	if !ok {
		return
	}

	if seen.unchanged == nil {
		seen.unchanged = map[string]bool{}
	}

	seen.unchanged[key] = same
	r.lanes[id] = seen
}

// commitAndLanePatches are the per-file patches against main of the commit sha and of the worktree's index.
func (r *Runner) commitAndLanePatches(ctx context.Context, wt, sha string) (before, after map[string]string, err error) {
	was, err := proc.Git(ctx, wt, "merge-base", mainBranch, sha)
	if err != nil {
		return nil, nil, err
	}

	names, diff, err := rawDiff(ctx, wt, was, sha)
	if err != nil {
		return nil, nil, err
	}

	if before, err = splitPatches(names, diff); err != nil {
		return nil, nil, err
	}

	now, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err != nil {
		return nil, nil, err
	}

	here, hereDiff, err := r.treeDiff(ctx, wt, now, true)
	if err != nil {
		return nil, nil, err
	}

	after, err = splitPatches(here, hereDiff)

	return before, after, err
}

// Proposals is what the runner reads and settles of an issue's proposals, and reads of a part's.
type Proposals interface {
	Files(ctx context.Context, issue int64, target proposal.Target) ([]proposal.File, error)
	List(ctx context.Context, f proposal.Filter) ([]*proposal.Proposal, error)
	Content(ctx context.Context, p *proposal.Proposal) ([]byte, error)
	Landed(ctx context.Context, issue int64, sha string) error
	Drop(ctx context.Context, f proposal.Filter, note string) error
	RejectLane(ctx context.Context, issue, id int64, note string, restore func(*proposal.Proposal) error) (
		*proposal.Proposal, error)
	WithdrawLane(ctx context.Context, issue, id int64, restore func(*proposal.Proposal) error) (
		*proposal.Proposal, error)
	Supersede(ctx context.Context, id int64, actor, note string) error
	Repropose(ctx context.Context, id int64, note, base string, data []byte, del, exec bool) (*proposal.Proposal, error)
	SetCheck(ctx context.Context, id int64, tree, file string, accepted bool) error
}

// restorePath puts rel in the worktree and its index back to the fork from main, or removes it when the fork lacks it.
func restorePath(ctx context.Context, wt, rel string) error {
	base, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err != nil {
		return err
	}

	spec := ":(literal)" + rel

	had, err := proc.Git(ctx, wt, "ls-tree", "--name-only", base, "--", spec)
	if err != nil {
		return err
	}

	if had != "" {
		_, err = proc.Git(ctx, wt, "checkout", base, "--", spec)

		return err
	}

	if _, err = proc.Git(ctx, wt, "rm", "-f", "--cached", "--ignore-unmatch", "--", spec); err != nil {
		return err
	}

	return removeFile(wt, rel)
}

// removeFile removes rel under root through an os.Root and the parent dirs that stay empty; a missing file is no error.
func removeFile(root, rel string) error {
	rt, err := os.OpenRoot(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("remove %s: %w", rel, err)
	}

	defer rt.Close()

	if err = rt.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", rel, err)
	}

	for dir := filepath.Dir(rel); dir != "."; dir = filepath.Dir(dir) {
		if rt.Remove(dir) != nil {
			break
		}
	}

	return nil
}

// syncProposed writes the issue's proposals where checks, reviews and the land read them: a lane file into the
// worktree, a local/ file into the issue dir, which the coder cannot write.
func (r *Runner) syncProposed(ctx context.Context, id int64) error {
	if r.proposals == nil {
		return nil
	}

	if err := r.syncLane(ctx, id); err != nil {
		return err
	}

	local, err := r.proposals.Files(ctx, id, proposal.Local)
	if err != nil {
		return err
	}

	dir := r.proposedLocalDir(id)
	if rerr := os.RemoveAll(dir); rerr != nil {
		return fmt.Errorf("proposed local files of #%d: %w", id, rerr)
	}

	for i := range local {
		if werr := writeFile(dir, &local[i]); werr != nil {
			return werr
		}
	}

	return nil
}

func (r *Runner) syncLane(ctx context.Context, id int64) error {
	lane, err := r.proposals.Files(ctx, id, proposal.Lane)
	if err != nil {
		return err
	}

	var stale []string

	for i := range lane {
		f := &lane[i]

		if f.Path != tracker.WorkerBrief && (r.laneHeld == nil || !r.laneHeld(f.Path) ||
			strings.HasPrefix(strings.ToLower(f.Path), localPrefix)) {
			return fmt.Errorf("%w: proposed %s is not a protected path; write it in the worktree", tracker.ErrInvalid, f.Path)
		}

		superseded, werr := r.writeLaneFile(ctx, id, f)
		if werr != nil {
			return werr
		}

		if superseded != "" {
			stale = append(stale, superseded)
		}
	}

	if len(stale) > 0 {
		r.note(ctx, id, "Superseded proposals, the worktree file changed since they were proposed: "+
			strings.Join(stale, ", ")+". The worktree file stands.")
	}

	return nil
}

// writeLaneFile writes or removes f unless the worktree file is neither f's base nor f's bytes: then f is superseded and
// named in the return, with the proposal that took its place.
func (r *Runner) writeLaneFile(ctx context.Context, id int64, f *proposal.File) (superseded string, err error) {
	_, sum, err := proposal.Current(r.Worktree(id), f.Path)
	if err != nil {
		return "", err
	}

	if sum != f.Base && sum != f.SHA {
		next, serr := r.supersede(ctx, id, f.ID, f.Path, "worktree file changed since proposed")

		switch {
		case serr != nil:
			return "", serr
		case next != 0:
			return fmt.Sprintf("%s (proposal #%d now holds it)", f.Shown, next), nil
		}

		return f.Shown + " (no proposal holds it)", nil
	}

	if f.Delete {
		return "", removeFile(r.Worktree(id), f.Path)
	}

	return "", writeFile(r.Worktree(id), f)
}

// supersede supersedes the waiting lane proposal pid of rel. A protected change standing in the worktree gets a new
// waiting proposal, whose id is returned, 0 for none.
func (r *Runner) supersede(ctx context.Context, id, pid int64, rel, note string) (int64, error) {
	s, err := r.standingChange(ctx, id, rel)
	if err == nil && s != nil {
		var p *proposal.Proposal

		if p, err = r.proposals.Repropose(ctx, pid, note, s.base, s.data, s.del, s.exec); err == nil {
			return p.ID, nil
		}
	}

	if err != nil {
		r.errorf(ctx, "runner-note", err, "#%d: new proposal of %s: %v", id, rel, err)
	}

	return 0, r.proposals.Supersede(ctx, pid, "patrol", note)
}

// standing is a worktree file's change against the fork, as Repropose takes it.
type standing struct {
	base      string
	data      []byte
	del, exec bool
}

// standingChange is the change of the protected file rel that a proposal can hold: nil for an unprotected, unchanged or
// conflicted one.
func (r *Runner) standingChange(ctx context.Context, id int64, rel string) (*standing, error) {
	wt := r.Worktree(id)
	if !tracker.Protected(rel) || slices.Contains(r.unmerged(ctx, wt), rel) {
		return nil, nil //nolint:nilnil // nothing to propose
	}

	data, sum, err := proposal.Current(wt, rel)
	if err != nil || hasMarkers(data) {
		return nil, err
	}

	fork, err := r.laneBase(ctx, wt)
	if err != nil {
		return nil, err
	}

	base, err := blobSum(ctx, wt, fork, rel)
	if err != nil || sum == base {
		return nil, err
	}

	s := &standing{base: base, data: data, del: sum == ""}
	if !s.del {
		fi, serr := os.Lstat(filepath.Join(wt, rel))
		if serr != nil {
			return nil, fmt.Errorf("stat %s: %w", rel, serr)
		}

		s.exec = fi.Mode().Perm()&execBits != 0
	}

	return s, nil
}

// blobSum is the proposal hash of rel's bytes in commit, "" when the commit lacks it.
func blobSum(ctx context.Context, wt, commit, rel string) (string, error) {
	had, err := proc.Git(ctx, wt, "ls-tree", "--name-only", commit, "--", ":(literal)"+rel)
	if err != nil || had == "" {
		return "", err
	}

	data, err := proc.GitRaw(ctx, wt, "cat-file", "blob", commit+":"+rel)
	if err != nil {
		return "", err
	}

	return proposal.Sum([]byte(data)), nil
}

// noteRebased is the note of a lane proposal patrol superseded because a rebase changed its file.
const noteRebased = "main changed the file under it in a rebase"

// settleRebased supersedes the waiting lane proposals whose file the rebase changed; before is the commit that held the
// lane's work ahead of it. A failure is logged and never replaces the rebase result.
func (r *Runner) settleRebased(ctx context.Context, id int64, before string) {
	if r.proposals == nil {
		return
	}

	list, err := r.proposals.List(ctx, proposal.Filter{Issue: id, States: []proposal.State{proposal.Waiting}})
	if err != nil {
		r.errorf(ctx, "runner-note", err, "#%d: proposals after the rebase: %v", id, err)

		return
	}

	for _, p := range list {
		if p.Target != proposal.Lane || p.Deletes() {
			continue
		}

		if serr := r.settleOne(ctx, id, before, p); serr != nil {
			r.errorf(ctx, "runner-note", serr, "#%d: proposal %d after the rebase: %v", id, p.ID, serr)
		}
	}
}

func (r *Runner) settleOne(ctx context.Context, id int64, before string, p *proposal.Proposal) error {
	wt := r.Worktree(id)

	held, err := heldAt(ctx, wt, before, p)
	if err != nil || !held {
		return err
	}

	data, sum, err := proposal.Current(wt, p.Path)
	if err != nil || sum == p.Base || sum == p.SHA {
		return err
	}

	next, serr := r.supersede(ctx, id, p.ID, p.Path, noteRebased)
	if serr != nil {
		return serr
	}

	gone := sum == ""
	drafts, err := refreshDrafts(r.proposedDir(id), p.SHA, data, gone)

	r.note(ctx, id, fmt.Sprintf("Patrol superseded proposal #%d of %s, since %s: %s", p.ID, p.Display(), noteRebased,
		standsText(filepath.Join(wt, p.Path), next, gone, drafts)))

	return err
}

// heldAt says the commit holds p's bytes at its path.
func heldAt(ctx context.Context, wt, commit string, p *proposal.Proposal) (bool, error) {
	sum, err := blobSum(ctx, wt, commit, p.Path)

	return sum == p.SHA, err
}

// standsText says what stands at file after the rebase, the proposal next that holds it, 0 for none, and which drafts
// followed it.
func standsText(file string, next int64, gone bool, drafts []string) string {
	holder := "a new proposal starts from it."
	if next != 0 {
		holder = fmt.Sprintf("proposal #%d now holds it.", next)
	}

	text, done := "the worktree file "+file+" now stands; "+holder, " Refreshed drafts: "
	if gone {
		text, done = "the path "+file+" is gone.", " Removed drafts: "
		if next != 0 {
			text += fmt.Sprintf(" Proposal #%d now deletes it.", next)
		}
	}

	if len(drafts) > 0 {
		text += done + strings.Join(drafts, ", ") + "."
	}

	return text
}

// refreshDrafts replaces with data, or removes when gone, each regular file under dir whose hash is sha, and returns
// their paths.
func refreshDrafts(dir, sha string, data []byte, gone bool) ([]string, error) {
	rt, err := openDrafts(dir)
	if errors.Is(err, errNoDrafts) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("drafts: %w", err)
	}

	defer rt.Close()

	var done []string

	err = fs.WalkDir(rt.FS(), ".", func(rel string, e fs.DirEntry, werr error) error {
		if werr != nil || !e.Type().IsRegular() {
			return werr
		}

		changed, rerr := refreshDraft(rt, rel, sha, data, gone)
		if changed {
			done = append(done, filepath.Join(dir, rel))
		}

		return rerr
	})
	if err != nil {
		return done, fmt.Errorf("drafts: %w", err)
	}

	return done, nil
}

var errNoDrafts = errors.New("no drafts dir")

// openDrafts opens dir through its parent's os.Root; errNoDrafts says it is no directory.
func openDrafts(dir string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoDrafts
	}

	if err != nil {
		return nil, fmt.Errorf("open drafts: %w", err)
	}

	defer parent.Close()

	name := filepath.Base(dir)

	seen, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || err == nil && !seen.IsDir() {
		return nil, errNoDrafts
	}

	if err != nil {
		return nil, fmt.Errorf("stat drafts: %w", err)
	}

	return openSame(parent, name, seen)
}

// openSame opens name under parent, refusing any other dir than seen: OpenRoot follows a symlink swapped in within parent.
func openSame(parent *os.Root, name string, seen os.FileInfo) (*os.Root, error) {
	rt, err := parent.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}

	opened, err := rt.Stat(".")
	if err == nil && !os.SameFile(seen, opened) {
		err = fmt.Errorf("%w: %s changed while it was opened", tracker.ErrInvalid, name)
	}

	if err != nil {
		_ = rt.Close()

		return nil, fmt.Errorf("open %s: %w", name, err)
	}

	return rt, nil
}

func refreshDraft(rt *os.Root, rel, sha string, data []byte, gone bool) (bool, error) {
	old, err := rt.ReadFile(rel)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", rel, err)
	}

	if proposal.Sum(old) != sha {
		return false, nil
	}

	if gone {
		err = rt.Remove(rel)
	} else {
		var fi os.FileInfo
		if fi, err = rt.Lstat(rel); err == nil {
			err = proposal.Replace(rt, rel, data, fi.Mode().Perm())
		}
	}

	if err != nil {
		return false, fmt.Errorf("refresh %s: %w", rel, err)
	}

	return true, nil
}

// writeFile writes f under root through an os.Root, so a symlink cannot lead it out.
func writeFile(root string, f *proposal.File) error {
	if err := os.MkdirAll(root, exePerm); err != nil {
		return fmt.Errorf("write %s: %w", f.Path, err)
	}

	rt, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("write %s: %w", f.Path, err)
	}
	defer rt.Close()

	if fi, lerr := rt.Lstat(f.Path); lerr == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", tracker.ErrInvalid, f.Path)
	}

	if d := filepath.Dir(f.Path); d != "." {
		if merr := rt.MkdirAll(d, exePerm); merr != nil {
			return fmt.Errorf("write %s: %w", f.Path, merr)
		}
	}

	mode := os.FileMode(filePerm)
	if f.Exec {
		mode = exePerm
	}

	return proposal.Replace(rt, f.Path, f.Data, mode)
}

// laneBase is the main commit the worktree sits on: the fork point, the new main head after a clean rebase.
func (r *Runner) laneBase(ctx context.Context, wt string) (string, error) {
	return proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
}

// readLane reads from git an issue lane's conflict, else its change and how it stands to main.
func (r *Runner) readLane(ctx context.Context, in *flow.Input) error {
	if err := r.conflictOf(ctx, in); err != nil || len(in.Conflict) > 0 {
		return err
	}

	id := in.Item.ID
	wt := r.Worktree(id)

	files, diff, err := r.laneChange(ctx, wt)
	if err != nil {
		return err
	}

	edits, err := r.localEdits(ctx, id)
	if err != nil {
		return err
	}

	in.Changed, in.Tree = changeOf(files, diff, edits)
	in.Patches = filePatches(files, diff, edits)

	if in.Base, err = r.laneBase(ctx, wt); err != nil {
		return err
	}

	if in.Stops, err = r.pinStops(ctx, id, in.Base, in.Changed); err != nil {
		return err
	}

	if in.StartsOn, err = startingOn(ctx, wt, in.Base, in.Changed); err != nil {
		return err
	}

	_, aerr := proc.Git(ctx, wt, "merge-base", "--is-ancestor", mainBranch, "HEAD")
	in.Behind = aerr != nil

	if in.Resolved, err = r.resolution(ctx, id, edits); err != nil {
		return err
	}

	in.SameReview, err = r.sameReview(ctx, in, edits)

	return err
}

// state is the worktree's changed files against main and a hash of the change.
func (r *Runner) state(ctx context.Context, id int64) (changed []string, tree string, err error) {
	wt := r.Worktree(id)

	if len(r.unmerged(ctx, wt)) > 0 {
		return nil, treeConflict, nil
	}

	changed, diff, err := r.laneChange(ctx, wt)
	if err != nil {
		return nil, "", err
	}

	edits, err := r.localEdits(ctx, id)
	if err != nil {
		return nil, "", err
	}

	changed, tree = changeOf(changed, diff, edits)

	return changed, tree, nil
}

// changeOf is the change of the worktree's files, their patch diff and the local edits: its files and its tree.
func changeOf(files []string, diff string, edits []localEdit) (changed []string, tree string) {
	files = append(files, localNames(edits)...)

	if len(files) == 0 {
		return nil, treeEmpty
	}

	return files, changeHash(diff, edits)
}

// changeHash is the hash of a change: its patch without main's drift and added migrations' stamps, and the local edits.
func changeHash(diff string, edits []localEdit) string {
	var input strings.Builder

	input.WriteString(stampless(patchID(diff)))

	for k := range edits {
		input.WriteString("\x00" + edits[k].Rel + "\n" + edits[k].Patch)
	}

	sum := sha256.Sum256([]byte(input.String()))

	return hex.EncodeToString(sum[:8])
}

// laneChange is the worktree's changed files against its fork from main and the patch of the change.
func (r *Runner) laneChange(ctx context.Context, wt string) (changed []string, diff string, err error) {
	if _, err = proc.Git(ctx, wt, "add", "-A"); err != nil {
		return nil, "", err
	}

	base, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err != nil {
		return nil, "", err
	}

	return r.treeDiff(ctx, wt, base, true)
}

// patchID is flow.PatchID.
func patchID(diff string) string { return flow.PatchID(diff) }

// laneEmpty says the worktree changes nothing against its fork from main.
func (r *Runner) laneEmpty(ctx context.Context, wt string) (bool, error) {
	if _, err := proc.Git(ctx, wt, "add", "-A"); err != nil {
		return false, err
	}

	base, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err != nil {
		return false, err
	}

	names, err := proc.Git(ctx, wt, "diff", "--cached", "--no-renames", "--name-only", base)

	return names == "", err
}

// claimFiles are the files the issue's land changes, its proposed local/ ones included, as a flow input names them.
func (r *Runner) claimFiles(ctx context.Context, id int64) ([]string, error) {
	files, err := forkFiles(ctx, r.Worktree(id))
	if err != nil {
		return nil, err
	}

	edits, err := r.localEdits(ctx, id)

	return append(files, localNames(edits)...), err
}

// forkFiles are the files wt changes against its fork from main, read without the index writes a conflict forbids.
func forkFiles(ctx context.Context, wt string) ([]string, error) {
	base, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err != nil {
		return nil, err
	}

	tracked, err := proc.GitRaw(ctx, wt, "diff", noRenames, "--name-only", "-z", base)
	if err != nil {
		return nil, err
	}

	untracked, err := proc.GitRaw(ctx, wt, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}

	return append(flow.NulNames(tracked), flow.NulNames(untracked)...), nil
}

// commitMove squashes the lane's commits and staged edits into one commit on its fork from main.
func (r *Runner) commitMove(ctx context.Context, id int64, wt, subject string) error {
	if err := r.t.SetLandMove(ctx, id, "committing"); err != nil {
		return err
	}

	base, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err != nil {
		return err
	}

	if _, err = proc.Git(ctx, wt, "reset", "--quiet", "--soft", base); err != nil {
		return err
	}

	p, err := r.t.PullOf(ctx, id)
	if err != nil {
		return err
	}

	_, err = proc.GitEnv(ctx, wt, proc.Unsigned(), append([]string{"commit", flagQuiet, "--message", subject}, land.PullAuthor(p)...)...)

	return err
}

func (r *Runner) rebaseMove(ctx context.Context, id int64, wt string) error {
	if err := r.t.SetLandMove(ctx, id, "rebasing onto main"); err != nil {
		return err
	}

	if _, err := proc.Git(ctx, wt, "update-ref", conflictRef(id), "HEAD"); err != nil {
		return err
	}

	return r.rebase(ctx, id, wt)
}

// RefreshSketch moves a sketch's worktree edits onto main when main has moved, then refreshes its node modules.
func (r *Runner) RefreshSketch(ctx context.Context, id int64) error {
	if _, err := r.refreshOnto(ctx, id); err != nil {
		return err
	}

	return r.laneModules(ctx, r.Worktree(id))
}

// refreshOnto is refresh, returning the main head the lane now sits on.
func (r *Runner) refreshOnto(ctx context.Context, id int64) (string, error) {
	return r.refreshKeeping(ctx, id, "")
}

// refreshKeeping is refreshOnto, pointing keep, when set, at the lane commit a rebase sets aside.
func (r *Runner) refreshKeeping(ctx context.Context, id int64, keep string) (string, error) {
	wt := r.Worktree(id)

	op, err := abortStaleOp(ctx, wt)
	if err != nil {
		return "", err
	}

	if op != "" {
		r.note(ctx, id, "Patrol aborted an unfinished "+op+" in the lane before refreshing it onto main")
	}

	if files := r.unmerged(ctx, wt); len(files) > 0 {
		return "", &ConflictError{Files: files}
	}

	main, err := r.settledMain(ctx)
	if err != nil {
		return "", err
	}

	if _, err = proc.Git(ctx, wt, "merge-base", "--is-ancestor", main, "HEAD"); err == nil {
		return main, nil
	}

	if _, err = proc.Git(ctx, wt, "add", "-A"); err != nil {
		return main, err
	}

	if _, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "commit", "--quiet", "--allow-empty", "-m", "rerun"); err != nil {
		return main, err
	}

	if keep != "" {
		if _, err = proc.Git(ctx, wt, "update-ref", keep, "HEAD"); err != nil {
			return main, err
		}
	}

	if err = r.rebaseOnto(ctx, id, wt, main); !errors.Is(err, ErrMoved) {
		return main, err
	}

	return main, nil
}

// abortStaleOp aborts a cherry-pick, merge or rebase left in progress in wt back to its own HEAD and names it; op is empty when none is.
func abortStaleOp(ctx context.Context, wt string) (op string, err error) {
	const rebase = "rebase"

	ops := []struct{ marker, name string }{
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"MERGE_HEAD", "merge"},
		{"rebase-merge", rebase},
		{"rebase-apply", rebase},
	}

	for _, s := range ops {
		p, perr := proc.GitDirPath(ctx, wt, s.marker)
		if perr != nil {
			return "", perr
		}

		if _, serr := os.Stat(p); serr != nil {
			continue
		}

		if _, err = proc.Git(ctx, wt, s.name, "--abort"); err != nil {
			return "", err
		}

		return s.name, nil
	}

	return "", nil
}

// settledMain is main's head read under the main lock, so a land moving main finishes first.
func (r *Runner) settledMain(ctx context.Context) (string, error) {
	unlock, err := r.lockMain()
	if err != nil {
		return "", err
	}
	defer unlock()

	return r.mainHead(ctx)
}

// mainHead is the commit main points at.
func (r *Runner) mainHead(ctx context.Context) (string, error) {
	return proc.RevParse(ctx, r.paths.Root, mainBranch)
}

// rebase is rebaseOnto main's head, the caller holding the main lock.
func (r *Runner) rebase(ctx context.Context, id int64, wt string) error {
	main, err := r.mainHead(ctx)
	if err != nil {
		return err
	}

	return r.rebaseOnto(ctx, id, wt, main)
}

// rebaseOnto squashes the lane's commits, moves the result onto main and back into the worktree as edits, so the next land commits it anew.
func (r *Runner) rebaseOnto(ctx context.Context, id int64, wt, main string) error {
	if p, err := r.t.PullOf(ctx, id); err != nil {
		return err
	} else if p != nil && p.Accepted != "" {
		return r.movePull(ctx, id, wt, main, p)
	}

	old, err := proc.Git(ctx, wt, "merge-base", main, "HEAD")
	if err != nil {
		return err
	}

	if _, err = proc.Git(ctx, wt, "reset", "--quiet", "--soft", old); err != nil {
		return err
	}

	if _, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "commit", "--quiet", "--allow-empty", "-m", "lane"); err != nil {
		return err
	}

	sha, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	if _, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "rebase", "--quiet", main); err != nil {
		err = r.leaveConflict(ctx, wt, id, sha, main, err)

		if ce, ok := errors.AsType[*ConflictError](err); ok {
			short, _ := mainNote(ctx, wt, old, main)
			said := "Patrol could not rebase onto main at " + short + ": conflict in " + strings.Join(ce.Files, ", ") +
				"; the coder resolves it"

			rerr := r.restampConflict(ctx, id, wt, main, said)
			r.settleRebased(ctx, id, sha)

			if rerr != nil {
				return rerr
			}
		}

		return err
	}

	if _, err = proc.Git(ctx, wt, "reset", "--quiet", "--soft", main); err != nil {
		return err
	}

	r.settleRebased(ctx, id, sha)

	short, files := mainNote(ctx, wt, old, main)
	at := "onto main at " + short

	return r.movedOnto(ctx, id, wt, main, &moveTexts{event: at, files: "; main changed: " + files, note: "Patrol rebased " + at})
}

// noteFiles caps the file list a conversation note names.
const noteFiles = 10

// mainNote is the short sha of main and the files it changed since old.
func mainNote(ctx context.Context, wt, old, main string) (short, files string) {
	short, err := proc.Git(ctx, wt, "rev-parse", "--short", main)
	if err != nil {
		short = main
	}

	var out string
	if old != "" {
		out, _ = proc.Git(ctx, wt, "diff", "--no-renames", "--name-only", old, main)
	}

	if out == "" {
		return short, textNone
	}

	paths := strings.Split(out, "\n")
	if len(paths) <= noteFiles {
		return short, strings.Join(paths, ", ")
	}

	return short, strings.Join(paths[:noteFiles], ", ") + fmt.Sprintf(" and %d more", len(paths)-noteFiles)
}

func (r *Runner) lockMain() (func(), error) { return LockMain(r.paths.Work) }

// unrelatedRef keeps a lane's work from before main was replaced by a history it does not share.
func unrelatedRef(id int64) string { return "refs/patrol/unrelated/" + Lane(id) }

// unrelated says HEAD shares no ancestor with main: merge-base exits 1; any other failure is returned.
func unrelated(ctx context.Context, wt string) (bool, error) {
	_, err := proc.Git(ctx, wt, "merge-base", mainBranch, "HEAD")
	if err == nil {
		return false, nil
	}

	if proc.ExitCode(err) == 1 {
		return true, nil
	}

	return false, err
}

// relate replants an issue lane that shares no history with main; conflict holds the files the replay left for the coder.
func (r *Runner) relate(ctx context.Context, id int64) (conflict []string, err error) {
	was, err := unrelated(ctx, r.Worktree(id))
	if err != nil {
		return nil, err
	}

	if !was {
		r.restoreNotices(ctx)

		r.toldMu.Lock()
		_, had := r.orphaned[id]
		delete(r.orphaned, id)
		r.toldMu.Unlock()

		if had {
			r.dropNotices(ctx, id, tracker.NoticeOrphaned)
		}

		return nil, nil
	}

	err = r.replant(ctx, id)
	if ce, ok := errors.AsType[*ConflictError](err); ok {
		return ce.Files, nil
	}

	if errors.Is(err, ErrMoved) {
		return nil, nil
	}

	return nil, err
}

// firstUnrelated says the lane's ErrUnrelated is new: it is logged and posted once until the lane relates to main again.
func (r *Runner) firstUnrelated(ctx context.Context, id int64) bool {
	r.restoreNotices(ctx)

	r.toldMu.Lock()
	seen := r.orphaned[id]
	r.orphaned[id] = true
	r.toldMu.Unlock()

	if seen {
		return false
	}

	r.storeNotice(ctx, tracker.NoticeOrphaned, id, "1")

	return true
}

// oldBase is the newest commit on the lane's first-parent chain that the runner did not make: the main it was cut from.
func oldBase(ctx context.Context, wt string) (string, error) {
	out, err := proc.Git(ctx, wt, "log", "--first-parent", "--format=%H %s", "HEAD")
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(out, "\n") {
		if sha, subject, _ := strings.Cut(line, " "); subject != "lane" && subject != "rerun" {
			return sha, nil
		}
	}

	return "", fmt.Errorf("%w: no commit of the old main below the lane's own", ErrUnrelated)
}

// replant replays the lane's work as a patch against its old base onto main, the old work kept at unrelatedRef.
func (r *Runner) replant(ctx context.Context, id int64) error {
	unlock, err := r.lockMain()
	if err != nil {
		return err
	}
	defer unlock()

	wt := r.Worktree(id)

	main, err := r.mainHead(ctx)
	if err != nil {
		return err
	}

	set, err := r.setAside(ctx, id)
	if err != nil {
		return err
	}

	if _, err = proc.Git(ctx, wt, "reset", "--quiet", "--hard", main); err != nil {
		return err
	}

	short, _ := mainNote(ctx, wt, "", main)

	if err = applyPatch(ctx, wt, set.patch); err != nil {
		if files := r.unmerged(ctx, wt); len(files) > 0 {
			said := "Patrol could not replay onto the new main at " + short + ": conflict in " +
				strings.Join(files, ", ") + "; the coder resolves it"

			rerr := r.restampConflict(ctx, id, wt, main, said)
			r.settleRebased(ctx, id, set.saved)

			if rerr != nil {
				return rerr
			}

			return &ConflictError{Files: files}
		}

		return restoreLane(ctx, wt, set, err, "git -C "+wt+" diff "+set.base+" "+unrelatedRef(id))
	}

	r.settleRebased(ctx, id, set.saved)

	at := "replayed onto the new main at " + short

	return r.movedOnto(ctx, id, wt, main, &moveTexts{event: at, note: "Patrol " + at})
}

// aside is a lane's work as setAside leaves it: its old base and head, the commit that holds it and the patch of it.
type aside struct{ base, head, saved, patch string }

// setAside commits the lane's staged work, keeps it at unrelatedRef and writes its patch against the old base.
func (r *Runner) setAside(ctx context.Context, id int64) (aside, error) {
	wt := r.Worktree(id)

	if _, err := proc.Git(ctx, wt, "add", "-A"); err != nil {
		return aside{}, err
	}

	var (
		a   aside
		err error
	)

	if a.base, err = oldBase(ctx, wt); err != nil {
		return aside{}, err
	}

	if a.head, err = proc.Git(ctx, wt, "rev-parse", "HEAD"); err != nil {
		return aside{}, err
	}

	if a.patch, err = r.writePatch(ctx, id, a.base); err != nil {
		return aside{}, err
	}

	if _, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "commit", "--quiet", "--allow-empty", "-m", "lane"); err != nil {
		return aside{}, err
	}

	if a.saved, err = proc.Git(ctx, wt, "rev-parse", "HEAD"); err != nil {
		return aside{}, err
	}

	_, err = proc.Git(ctx, wt, "update-ref", unrelatedRef(id), a.saved)

	return a, err
}

// writePatch writes the lane's index against base into the issue's dir and returns its path.
func (r *Runner) writePatch(ctx context.Context, id int64, base string) (string, error) {
	patch := filepath.Join(r.ItemDir(id), "unrelated.patch")

	if err := os.MkdirAll(filepath.Dir(patch), 0o755); err != nil {
		return "", fmt.Errorf("lane patch dir: %w", err)
	}

	_, err := proc.Git(ctx, r.Worktree(id), "diff", "--cached", noRenames, "--binary", "--output="+patch, base)

	return patch, err
}

// applyPatch applies the patch to the worktree and its index; an empty patch has nothing to apply.
func applyPatch(ctx context.Context, wt, patch string) error {
	fi, err := os.Stat(patch)
	if err != nil {
		return fmt.Errorf("lane patch: %w", err)
	}

	if fi.Size() == 0 {
		return nil
	}

	_, err = proc.Git(ctx, wt, "apply", "--3way", "--index", patch)

	return err
}

// restoreLane puts the lane back at its old head with its work staged and returns ErrUnrelated for cause.
func restoreLane(ctx context.Context, wt string, set aside, cause error, show string) error {
	if _, err := proc.Git(ctx, wt, "reset", "--quiet", "--hard", set.saved); err != nil {
		return err
	}

	if _, err := proc.Git(ctx, wt, "reset", "--quiet", "--soft", set.head); err != nil {
		return err
	}

	return fmt.Errorf("%w; its work: %s; the replay onto the new main failed: %w", ErrUnrelated, show, cause)
}

// LockMain serializes the moves of main, and the builds that read it, across patrol processes.
func LockMain(work string) (func(), error) {
	dir := filepath.Join(work, "issues")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("main lock: %w", err)
	}

	f, err := os.OpenFile(filepath.Join(dir, "main.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("main lock: %w", err)
	}

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("main lock: %w", err)
	}

	return func() { proc.UnlockClose(f) }, nil
}
