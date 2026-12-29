package land

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// ErrWaits is a land that can only wait: the flow neither wakes the tick nor counts it as a failure.
var ErrWaits = errors.New("the land waits")

// Issue lands the worktree and returns the kind of move it made: a conflict with main marks the coder's rerun instead.
func (r *Land) Issue(ctx context.Context, in *flow.Input, d *flow.Decision) (string, error) {
	code := lastCode(in.Steps)

	stuck, fail, err := r.host.Attempt(ctx, in)

	var (
		subject, sha, logged string
		earlier              []string
		took                 time.Duration
	)

	if err == nil {
		if stuck {
			return d.Kind, ErrWaits
		}

		var passed bool

		subject, passed = Subject(in, r.cleanText(ctx))
		if passed {
			logged = " " + subject
		}

		r.Sayf("steward: #%d landing%s", in.Item.ID, logged)

		started := time.Now()

		// Before the main lock: it asks GitHub.
		if err = r.host.PullHeld(ctx, in.Item.ID); err == nil {
			sha, earlier, err = r.landAgain(ctx, in.Item.ID, subject, flow.PassedChecks(in), flow.BoundTree(in))
		}

		took = time.Since(started).Round(time.Second)
	}

	if waits, werr := r.landWaits(ctx, in.Item.ID, err); waits {
		return d.Kind, werr
	}

	if r.SendBack(ctx, in.Item.ID, err) {
		return flow.Launch, r.retryCode(ctx, in.Item.ID)
	}

	if err != nil {
		fail(ctx, err)

		if errors.Is(err, ErrConflict) {
			return d.Kind, nil
		}

		return d.Kind, fmt.Errorf("land: %w", err)
	}

	in.Changed = withNew(in.Changed, earlier)

	awaitsBuild := slices.ContainsFunc(in.Changed, tracker.NeedsReload)
	if rerr := r.recordLanding(ctx, in.Item.ID, sha, subject, awaitsBuild, code, d.Notes); rerr != nil {
		return d.Kind, rerr
	}

	r.Release(in.Item.ID)
	r.ReleaseClaim(in.Item.ID)
	r.Sayf("steward: #%d landed %s%s in %s", in.Item.ID, sha, logged, took)
	r.NoteGoHead(ctx, in)

	return d.Kind, r.CloseLanded(ctx, in, d)
}

// landAgain is land that also returns the files of the main commit an earlier land of the issue stored. A bound tree, the
// one the approval holds for, must be the checked one.
func (r *Land) landAgain(ctx context.Context, id int64, subject string, checked *tracker.Step, bound string,
) (sha string, earlier []string, err error) {
	if bound != "" && (checked == nil || checked.Tree != bound) {
		return "", nil, fmt.Errorf("%w: its tree differs from the approved one, %s", ErrStale, bound)
	}

	full, err := r.mainLanded(ctx, id)
	if err != nil {
		return "", nil, err
	}

	if full != "" {
		if earlier, err = CommitFiles(ctx, r.paths.Root, full); err != nil {
			return "", nil, err
		}
	}

	sha, err = r.Commit(ctx, id, subject, checked)

	return sha, earlier, err
}

// CommitFiles are the files the commit sha of the repo at dir changed.
func CommitFiles(ctx context.Context, dir, sha string) ([]string, error) {
	out, err := proc.GitRaw(ctx, dir, "diff-tree", "--no-commit-id", "-r", noRenames, "--name-only", "-z", "--root", sha)
	if err != nil {
		return nil, err
	}

	return flow.NulNames(out), nil
}

// withNew is files with those of more it lacks.
func withNew(files, more []string) []string {
	for _, name := range more {
		if !slices.Contains(files, name) {
			files = append(files, name)
		}
	}

	return files
}

// retryCode sends the issue its land sent back to the coder; a stored intent then waits for the coder's own land.
func (r *Land) retryCode(ctx context.Context, id int64) error {
	if err := r.t.MarkRetried(ctx, id, tracker.RolePatrol, tracker.StepCode); err != nil {
		return err
	}

	if _, ok, err := r.t.LandIntent(ctx, id); err != nil || !ok {
		return err
	}

	if err := os.WriteFile(r.sentBackPath(id), nil, 0o600); err != nil {
		return fmt.Errorf("land sent back: %w", err)
	}

	return nil
}

// sentBackPath marks a stored land intent that must not be resumed: the coder has the issue.
func (r *Land) sentBackPath(id int64) string { return filepath.Join(r.ItemDir(id), "land-sent-back") }

func (r *Land) landSentBack(id int64) bool {
	_, err := os.Stat(r.sentBackPath(id))

	return err == nil
}

func (r *Land) clearSentBack(id int64) error {
	if err := os.Remove(r.sentBackPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("land sent back: %w", err)
	}

	return nil
}

// landLocalResumable is landLocal after dropping the sent-back mark: a kill past its commit must resume the intent.
func (r *Land) landLocalResumable(ctx context.Context, id int64, edits []LocalEdit, subject string) (string, error) {
	if err := r.clearSentBack(id); err != nil {
		return "", err
	}

	return r.landLocal(ctx, id, edits, subject)
}

// Resume finishes each stored direct land that is neither running, delayed nor sent back and returns the ids of
// those this tick moves no further. Under mu.
func (r *Land) Resume(ctx context.Context) []int64 {
	lis, err := r.t.LandIntents(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-land", err, "runner: %v", err)

		return nil
	}

	ids := make([]int64, 0, len(lis))

	for _, li := range lis {
		switch {
		case r.landSentBack(li.Item):
		case r.host.Landing(li.Item) || r.Delayed(li.Item) || r.resumeHeld(ctx, li):
			ids = append(ids, li.Item)
		}
	}

	return ids
}

// resumeHeld resumes the stored land, handling its failure as landIssue does, and is false once the coder has the issue.
func (r *Land) resumeHeld(ctx context.Context, li tracker.LandIntent) bool {
	err := r.resumeLanding(ctx, li)

	if waits, _ := r.landWaits(ctx, li.Item, err); waits {
		return true
	}

	sent := r.SendBack(ctx, li.Item, err)
	if sent {
		err = r.retryCode(ctx, li.Item)
	}

	if err != nil {
		r.ErrorfFor(ctx, "runner-land", li.Item, "", err, "steward #%d: resume land: %v", li.Item, err)
		r.DelayLand(li.Item)

		return true
	}

	return !sent
}

// resumeLanding records and closes the issue whose stored land moved main or committed local/; a main that lacks the
// stored commit drops the intent and the issue lands anew.
func (r *Land) resumeLanding(ctx context.Context, li tracker.LandIntent) error {
	i, err := r.resumable(ctx, li)
	if err != nil || i == nil {
		return err
	}

	in, err := r.host.Input(ctx, i)
	if err != nil {
		return err
	}

	subject, _ := Subject(in, r.cleanText(ctx))

	edits, err := r.host.LocalEdits(ctx, li.Item)
	if err != nil {
		return err
	}

	if li.Phase == tracker.LandPhaseMain && len(edits) > 0 {
		if li, err = r.resumeLocal(ctx, li.Item, subject, edits); err != nil {
			return err
		}
	}

	if in.Changed, err = r.LandedFiles(ctx, li, edits); err != nil {
		return err
	}

	sha := engine.LocalSHAPrefix + li.Local

	switch {
	case li.SHA != "":
		sha = r.shortCommit(ctx, li.SHA)
	case li.Local == "":
		sha = r.shortCommit(ctx, mainBranch)
	}

	d := r.resumedDecision(ctx, in)

	return r.finishLanding(ctx, in, li, sha, subject, &d)
}

// resumedDecision is the land decision of the stored landing, the flow reading the tree and base its checks passed on.
func (r *Land) resumedDecision(ctx context.Context, in *flow.Input) flow.Decision {
	at := *in

	for k := range slices.Backward(in.Steps) {
		if c := &in.Steps[k]; c.Step == tracker.StepChecks && c.Result == tracker.ResPassed {
			// DeputyVoid was judged against a main that holds the land, where its change reads as empty.
			at.Tree, at.Base, at.Behind, at.DeputyVoid = c.Tree, c.Base, false, false
			at.LandCover = r.host.Approved(ctx, &at)

			// The land is on main already: neither a replay nor a config check holds it.
			if at.ConfigPending = false; at.GateReplay == nil {
				at.GateReplay = &tracker.GateReplay{Tree: c.Tree, Judged: 1}
			}

			break
		}
	}

	if d := flow.Next(&at); d.Kind == flow.Land {
		return d
	}

	return flow.Decision{Kind: flow.Land, Reload: in.LandReload}
}

// finishLanding records and closes the resumed landing as sha.
func (r *Land) finishLanding(ctx context.Context, in *flow.Input, li tracker.LandIntent, sha, subject string,
	d *flow.Decision,
) error {
	awaitsBuild := slices.ContainsFunc(in.Changed, tracker.NeedsReload)
	if rerr := r.recordLanding(ctx, li.Item, sha, subject, awaitsBuild, lastCode(in.Steps), d.Notes); rerr != nil {
		return rerr
	}

	r.Release(li.Item)
	r.ReleaseClaim(li.Item)
	r.ClearDelay(li.Item)
	r.Sayf("steward: #%d landed %s after a restart", li.Item, sha)

	return r.CloseLanded(ctx, in, d)
}

// resumable is the working issue whose stored land moved main or committed local/; nil drops an intent of a gone or
// settled issue, or one main lacks the commit of.
func (r *Land) resumable(ctx context.Context, li tracker.LandIntent) (*tracker.Item, error) {
	i, err := r.t.Get(ctx, li.Item)

	switch {
	case errors.Is(err, tracker.ErrNoItem) || err == nil && i.State != tracker.StateWorking:
		return nil, r.t.ClearLandIntent(ctx, li.Item)
	case err != nil:
		return nil, err
	case li.Phase != tracker.LandPhaseMain:
		return &i, nil
	}

	in, err := r.tipInMain(ctx, li.SHA)
	if err != nil || in {
		return &i, err
	}

	r.Sayf("steward: #%d main lacks its stored land commit; the land starts over", li.Item)

	return nil, r.t.ClearLandIntent(ctx, li.Item)
}

// resumeLocal commits the issue's pending local/ edits after its stored main commit and returns the intent it leaves.
func (r *Land) resumeLocal(ctx context.Context, id int64, subject string, edits []LocalEdit) (tracker.LandIntent, error) {
	unlock, err := r.host.LockMain()
	if err != nil {
		return tracker.LandIntent{}, err
	}
	defer unlock()

	if _, err = r.landBoth(ctx, id, subject, edits, true); err != nil {
		return tracker.LandIntent{}, err
	}

	li, _, err := r.t.LandIntent(ctx, id)

	return li, err
}

// LandedFiles are the files a stored landing changed: its main commit's, then its local/ commit's or, before that
// commit is stored, the pending local/ edits and the local/ commits already noted.
func (r *Land) LandedFiles(ctx context.Context, li tracker.LandIntent, edits []LocalEdit) ([]string, error) {
	var files []string

	if li.SHA != "" {
		var err error
		if files, err = CommitFiles(ctx, r.paths.Root, li.SHA); err != nil {
			return nil, err
		}
	}

	commits := strings.Fields(li.Local)

	if li.Phase != tracker.LandPhaseLocal {
		files = append(files, LocalNames(edits)...)

		var err error
		if commits, err = r.localLanded(li.Item); err != nil {
			return nil, err
		}
	}

	for _, sha := range commits {
		names, err := CommitFiles(ctx, r.localDir(), sha)
		if err != nil {
			return nil, err
		}

		for k := range names {
			names[k] = LocalPrefix + names[k]
		}

		files = withNew(files, names)
	}

	return files, nil
}

// localLanded are the local/ commits noted for the issue's land.
func (r *Land) localLanded(id int64) ([]string, error) {
	data, err := os.ReadFile(r.localLandedPath(id))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("local landed: %w", err)
	}

	return strings.Fields(string(data)), nil
}

// NoteGoHead stores main's head when the land gave main the very tree and base the issue's Go checks passed on.
func (r *Land) NoteGoHead(ctx context.Context, in *flow.Input) {
	c := flow.PassedChecks(in)
	if c == nil || !passedGo(c.Output.Runs) {
		return
	}

	head, err := r.landedOn(ctx, in.Item.ID, in.Base)
	if err == nil && head != "" {
		err = r.t.SetWarmGoHead(ctx, head)
	}

	switch {
	case err != nil:
		r.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)
	case head != "":
		r.Sayf("steward: #%d passed the Go checks on main %s; the warm run skips them, the full lint of main still runs later",
			in.Item.ID, head[:min(len(head), shortSHA)])
	}
}

// landedOn is main's head when it is the issue's commit right on base, else "".
func (r *Land) landedOn(ctx context.Context, id int64, base string) (string, error) {
	head, err := r.host.MainHead(ctx)
	if err != nil {
		return "", err
	}

	// A lane behind main landed nothing there.
	tip, err := proc.Git(ctx, r.paths.Root, "rev-parse", r.host.Branch(id)+"^{commit}")
	if err != nil || tip != head {
		return "", err
	}

	parent, err := proc.Git(ctx, r.paths.Root, "rev-parse", head+"^")
	if err != nil || parent != base {
		return "", err
	}

	return head, nil
}

// passedGo says runs passed app's checks, whole or each part.
func passedGo(runs []tracker.CheckRun) bool {
	passed := map[string]bool{}

	for k := range runs {
		if words := strings.Fields(runs[k].Cmd); len(words) > 0 && runs[k].Result == tracker.ResPassed {
			passed[words[len(words)-1]] = true
		}
	}

	return passed["check-app"] || passed["app-vet"] && passed["app-test"] && passed["app-lint"]
}

// CloseLanded closes the landed issue and tells patrol main changed; a breakage reloads at once.
func (r *Land) CloseLanded(ctx context.Context, in *flow.Input, d *flow.Decision) error {
	breakage, err := r.closeLanded(ctx, in)
	r.announceMain(ctx, in.Item.ID, in.Changed, d.Reload || breakage)

	return err
}

// announceMain tells patrol main changed by changed, then queues the warm run of main.
func (r *Land) announceMain(ctx context.Context, id int64, changed []string, reload bool) {
	r.lands.MainChanged(ctx, id, changed, reload)

	// Queued after mainChanged has marked the reload pending, else a tick starts a run the reload cuts.
	r.checks.QueueWarm(slices.ContainsFunc(changed, func(p string) bool { return strings.HasPrefix(p, "ui/") }))
}

// closeLanded closes the landed issue; an after:* check or ask, or a breakage, keeps it landed, its worktree removed.
func (r *Land) closeLanded(ctx context.Context, in *flow.Input) (breakage bool, err error) {
	breakage = r.Levels().Of(in.Item.Level).Reload

	if aerr := r.asks.ArmChecks(ctx, in.Item.ID); aerr != nil {
		return breakage, aerr
	}

	asks, err := r.host.OpenStepAsks(ctx, &in.Item)
	if err != nil {
		return breakage, err
	}

	if k := slices.IndexFunc(asks, func(a tracker.StepAsk) bool { return tracker.IsAfter(a.Bind) }); k >= 0 {
		r.Sayf("steward: #%d landed and waits for the check or ask: %s", in.Item.ID, asks[k].Text)

		return breakage, r.Checkout(in.Item.Kind).Remove(ctx, &in.Item)
	}

	if breakage {
		r.Sayf("steward: #%d landed and waits for a reload that runs it", in.Item.ID)

		return true, r.Checkout(in.Item.Kind).Remove(ctx, &in.Item)
	}

	return false, r.CloseItem(ctx, &in.Item, tracker.StateDone, "")
}

// landWaits is true when the land waits for the next tick: another issue is on the land path, main moved, the worktree
// differs from what the checks passed on, the deputy's Land is held, a stop cut its command, or a live local/ file has
// an uncommitted edit.
func (r *Land) landWaits(ctx context.Context, id int64, err error) (bool, error) {
	if errors.Is(err, proc.ErrStopped) {
		return true, ErrWaits
	}

	if ld, dirty := errors.AsType[*LocalDirtyError](err); dirty {
		r.NoteDirty(ctx, id, ld.Files)
		r.DelayLand(id)
		r.Release(id)
		r.ReleaseClaim(id)

		return true, ErrWaits
	}

	r.ClearDirty(ctx, id)

	if errors.Is(err, ErrStale) || errors.Is(err, ErrHeld) {
		r.Sayf("steward: #%d did not land: %v", id, err)

		return true, nil
	}

	if errors.Is(err, ErrQueued) {
		return true, nil
	}

	if errors.Is(err, ErrMoved) {
		return true, r.noteMoved(ctx, id)
	}

	return false, nil
}

// NoteDirty notes once per set of dirty live local/ files.
func (r *Land) NoteDirty(ctx context.Context, id int64, files []string) {
	key := strings.Join(files, ", ")

	r.RestoreNotices(ctx)

	r.toldMu.Lock()
	same := r.dirtyTold[id] == key
	r.dirtyTold[id] = key
	r.toldMu.Unlock()

	if same {
		return
	}

	r.StoreNotice(ctx, tracker.NoticeDirty, id, key)

	r.Note(ctx, id, "Patrol did not land: "+key+
		" is edited in the live local/ repo; commit or revert it there and landing retries by itself")
}

// StillDirty says the live local/ edit that refused the issue's last land is still uncommitted.
func (r *Land) StillDirty(ctx context.Context, id int64) bool {
	r.RestoreNotices(ctx)

	r.toldMu.Lock()
	told := r.dirtyTold[id]
	r.toldMu.Unlock()

	if told == "" {
		return false
	}

	key, keyed := r.host.DirtyKey(ctx, id)

	r.toldMu.Lock()
	same := keyed && r.dirtyAt[id] == key
	r.toldMu.Unlock()

	if same {
		return true
	}

	edits, err := r.host.LocalEdits(ctx, id)
	if err == nil {
		err = r.host.CheckLocalLive(ctx, id, edits)
	}

	if ld, dirty := errors.AsType[*LocalDirtyError](err); dirty {
		if keyed {
			r.toldMu.Lock()
			r.dirtyAt[id] = key
			r.toldMu.Unlock()
		}

		r.NoteDirty(ctx, id, ld.Files)

		return true
	}

	r.ClearDirty(ctx, id)

	return false
}

func (r *Land) ClearDirty(ctx context.Context, id int64) {
	r.toldMu.Lock()
	delete(r.dirtyTold, id)
	delete(r.dirtyAt, id)
	r.toldMu.Unlock()

	r.DropNotices(ctx, id, tracker.NoticeDirty)
}

// UnproposedError is a staged change of protected files that neither a waiting proposal nor main holds.
type UnproposedError struct{ Files []string }

func (e *UnproposedError) Error() string {
	return "protected files changed with no waiting proposal: " + strings.Join(e.Files, ", ")
}

// checkProposed returns an UnproposedError for the protected files changed in the index env names that neither a
// waiting lane proposal nor main's head holds; a pull request answers to checkPull instead.
func (r *Land) checkProposed(ctx context.Context, id int64, env []string) error {
	if p, err := r.host.Pull(ctx, id); err != nil {
		return err
	} else if p != nil {
		return r.checkPull(ctx, id, p, env)
	}

	if r.proposals == nil {
		return nil
	}

	wt := r.host.Worktree(id)

	base, err := r.host.LaneBase(ctx, wt)
	if err != nil {
		return err
	}

	// The worktree's own index has a cached diff.
	if env == nil {
		changed, _, derr := r.TreeDiff(ctx, wt, base, true)
		if derr != nil || !slices.ContainsFunc(changed, tracker.Protected) {
			return derr
		}
	}

	names, err := proc.GitRawEnv(ctx, wt, env, "diff", "--cached", noRenames, "--name-only", "-z", base)
	if err != nil {
		return err
	}

	waiting, err := r.proposals.Files(ctx, id, proposal.Lane)
	if err != nil {
		return err
	}

	var bad []string

	for name := range strings.SplitSeq(names, "\x00") {
		if name == "" || !tracker.Protected(name) {
			continue
		}

		held, herr := heldChange(ctx, wt, env, name, waiting)
		if herr != nil {
			return herr
		}

		if !held {
			bad = append(bad, name)
		}
	}

	if len(bad) > 0 {
		return &UnproposedError{Files: bad}
	}

	return nil
}

// heldChange says the index entry of name is main's, or what a waiting proposal of the path writes or deletes.
func heldChange(ctx context.Context, wt string, env []string, name string, waiting []proposal.File) (bool, error) {
	spec := ":(literal)" + name

	staged, err := proc.GitEnv(ctx, wt, env, "ls-files", "-z", "--stage", "--", spec)
	if err != nil {
		return false, err
	}

	main, err := proc.Git(ctx, wt, "ls-tree", "-z", mainBranch, "--", spec)
	if err != nil {
		return false, err
	}

	mode, oid := entryOf(staged, stagedOID)
	if mainMode, mainOID := entryOf(main, treeOID); mode == mainMode && oid == mainOID {
		return true, nil
	}

	var sum string

	if oid != "" {
		if !strings.HasPrefix(mode, regularMode) {
			return false, nil
		}

		data, rerr := proc.GitRaw(ctx, wt, "cat-file", "blob", oid)
		if rerr != nil {
			return false, rerr
		}

		sum = proposal.Sum([]byte(data))
	}

	return slices.ContainsFunc(waiting, func(f proposal.File) bool { return f.Path == name && f.SHA == sum }), nil
}

// regularMode starts the git mode of a regular file; the object id is field stagedOID of `ls-files --stage` and field
// treeOID of `ls-tree`.
const (
	regularMode = "100"
	stagedOID   = 1
	treeOID     = 2
)

// entryOf is the mode and the object id, the field at, of a one-entry git listing; "" for an empty one.
func entryOf(line string, at int) (mode, oid string) {
	meta, _, _ := strings.Cut(line, "\t")
	if f := strings.Fields(meta); len(f) > at {
		return f[0], f[at]
	}

	return "", ""
}

// SendBack is true when err leaves the land to the coder: a conflict with main, which stays on the land path, a live
// local/ file committed since, a refused config.yml proposal or names check, or protected files no proposal holds. A
// pull request goes to the user instead.
func (r *Land) SendBack(ctx context.Context, id int64, err error) bool {
	if err != nil {
		if p, perr := r.host.Pull(ctx, id); perr == nil && p != nil {
			return r.sendBackPull(ctx, id, p, err)
		}
	}

	ue, unproposed := errors.AsType[*UnproposedError](err)
	lm, moved := errors.AsType[*LocalMovedError](err)
	ce, config := errors.AsType[*ConfigError](err)
	ne, named := errors.AsType[*NamesError](err)
	_, conflict := errors.AsType[*ConflictError](err)

	switch {
	case unproposed:
		r.Note(ctx, id, r.host.DropUnproposed(ctx, id, ue.Files))
	case named:
		r.Note(ctx, id, "Patrol did not land:\n"+strings.TrimSpace(ne.Lines)+"\nThe coder fixes the added lines or paths "+
			"(the names are in the root checkout's local/public-names) or returns a new neutral subject, never quoting the name")
	case moved:
		r.Note(ctx, id, "Patrol did not land: "+strings.Join(lm.Files, ", ")+
			" was committed in the live local/ repo since the coder read it; the coder starts again from the live file")
	case config:
		r.Note(ctx, id, "Patrol did not land: "+ce.Error()+"; the coder fixes the change or proposes config.yml again "+
			"from the live file")
	case !conflict:
		return false
	}

	if !conflict {
		r.LeavePath(id)
		r.Release(id)
		r.ReleaseClaim(id)
	}

	r.forget(ctx, id)

	return true
}

func (r *Land) noteMoved(ctx context.Context, id int64) error {
	if err := r.t.SetLandMove(ctx, id, ""); err != nil {
		return err
	}

	r.Sayf("steward: #%d main moved, rebased; landing waits for the next tick", id)
	r.Wake()

	return nil
}

// recordLanding stores the commit, writes what the land carries outside git, what changed for the user and the notes
// left as they are.
func (r *Land) recordLanding(ctx context.Context, id int64, sha, subject string, awaitsBuild bool, code *tracker.Step,
	notes []contract.Finding,
) error {
	if err := r.landedOutside(ctx, id, sha); err != nil {
		return err
	}

	if err := r.setLanded(ctx, id, sha, awaitsBuild); err != nil {
		return err
	}

	return r.landedDocs(ctx, id, subject, code, notes)
}

// landedOutside settles what the land carries outside git: the issue's proposals and the landed callback.
func (r *Land) landedOutside(ctx context.Context, id int64, sha string) error {
	if r.proposals != nil {
		if err := r.proposals.Landed(ctx, id, sha); err != nil {
			return err
		}
	}

	r.lands.Landed(ctx, id)

	return nil
}

// landedDocs writes what changed for the user and the notes left as they are.
func (r *Land) landedDocs(ctx context.Context, id int64, subject string, code *tracker.Step, notes []contract.Finding) error {
	note, err := r.t.ChangedNote(ctx, id)
	if err != nil {
		return err
	}

	// Lines is stored as an array, never null: the page reads no result without one.
	lines := []string{}
	if code != nil {
		lines = append(lines, code.Output.Lines...)
	}

	if len(lines) > 0 || note != "" {
		res := &tracker.Result{Subject: subject, Lines: lines, ChangedNote: note}
		if perr := r.t.PutDoc(ctx, id, tracker.RolePatrol, res); perr != nil {
			return perr
		}
	}

	if len(notes) == 0 {
		return nil
	}

	left := make([]string, 0, len(notes))
	for i := range notes {
		left = append(left, "- "+notes[i].Text)
	}

	_, err = r.t.AddCommentKind(ctx, id, tracker.RoleSteward, tracker.CmtLeftAsIs, nil, strings.Join(left, "\n"))

	return err
}

// setLanded flags a land that needs a reload first, so it is never seen landed without the flag.
func (r *Land) setLanded(ctx context.Context, id int64, sha string, awaitsBuild bool) error {
	if awaitsBuild {
		if err := r.t.MarkAwaitsBuild(ctx, id); err != nil {
			return err
		}
	}

	return r.t.SetLanded(ctx, id, sha)
}

// cleanText says a text passes the names check; a check that fails to run passes nothing.
func (r *Land) cleanText(ctx context.Context) func(string) bool {
	return func(text string) bool { return r.lands.Names(ctx, NamesText, text) == nil }
}

// Subject is the newest clean ASCII-only subject of the attempt's done code steps. With none clean it is the newest
// one, passed false, which the commit check refuses.
func Subject(in *flow.Input, clean func(string) bool) (subject string, passed bool) {
	newest := ""

	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Step != tracker.StepCode || s.Result != tracker.ResDone {
			continue
		}

		next := strings.TrimSpace(s.Output.Subject)
		if next == "" || strings.IndexFunc(next, func(c rune) bool { return c > unicode.MaxASCII && unicode.IsLetter(c) }) >= 0 {
			continue
		}

		if clean(next) {
			return next, true
		}

		newest = cmp.Or(newest, next)
	}

	if newest != "" {
		return newest, false
	}

	subject = fmt.Sprintf("Fix steward issue #%d", in.Item.ID)

	return subject, clean(subject)
}

func lastCode(steps []tracker.Step) *tracker.Step { return flow.LastCode(steps) }
