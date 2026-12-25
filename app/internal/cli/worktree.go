package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"patrol/internal/app"
	lanes "patrol/internal/checkout/lane"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/session"
)

const gitSep = "--"

// WorktreeCmd is `patrol worktree`.
type WorktreeCmd struct {
	Add    WorktreeAdd    `cmd:"" write:"" help:"creates or reuses the worktree off fresh origin default and adds the card row"`
	Forget WorktreeForget `cmd:"" write:"" help:"removes a row, whatever its MR; its worktree must be gone, or --worktree removes the clean one and keeps the local branch; nothing changes on the forge"`
	Prune  WorktreePrune  `cmd:"" help:"lists worktrees under .claude/worktrees whose task has no row; --apply removes the clean ones with their branch, a dirty one is printed with why"`
	Import WorktreeImport `cmd:"" write:"" help:"a part's step copies files byte for byte into its own worktree, from HEAD of a clean checkout under the repos dir on its default branch, or from tasks/research/SLUG, a research report's working files; nothing is staged"`

	CherryPick WorktreeCherryPick `cmd:"cherry-pick" write:"" help:"a part's step or an issue's code step applies one local commit of the same repo to its own worktree, found from the session or given by --worktree W, unsigned; a commit touching protected paths is refused, or --skip-protected applies the other files; a conflict leaves the markers for the coder to resolve, git add and git commit"`
	Rm         WorktreeRm         `cmd:"rm" write:"" help:"an issue coder deletes named files of its own worktree, tracked, staged or untracked; a protected file goes through patrol propose"`
	Mv         WorktreeMv         `cmd:"mv" write:"" help:"an issue coder renames one file of its own worktree, tracked, staged or untracked; a protected file goes through patrol propose"`
	Chmod      WorktreeChmod      `cmd:"chmod" write:"" help:"an issue coder sets the executable bit (+x) on regular files of its own worktree"`
	Restore    WorktreeRestore    `cmd:"restore" write:"" help:"a part's step or an issue coder returns named files of its own worktree to HEAD and out of the index, a file not in HEAD only unstaged; --main, an issue coder only, returns protected files to main's"`
	Replace    WorktreeReplace    `cmd:"replace" write:"" help:"an issue coder replaces a literal string in named files of its own worktree; a protected file goes through patrol propose"`
	Fmt        WorktreeFmt        `cmd:"fmt" write:"" help:"an issue coder formats the changed Go files of its own worktree"`
}

// WorktreeRestore is `worktree restore`.
type WorktreeRestore struct {
	Paths []string `arg:"" help:"files of your worktree, absolute or relative to it"`
	Main  bool     `help:"return protected files to main's"`
}

// Run returns the files of a part step's or the issue coder's worktree to HEAD, or the coder's with --main to main's.
func (c *WorktreeRestore) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	who := k.caller()

	s, err := a.Sessions.Get(k.Context, who.session)
	if err != nil {
		return err
	}

	var (
		dir     string
		restore = lanes.Restore
	)

	switch {
	case !isPartStep(s):
		if dir, err = laneStepDir(k.Context, a, who); c.Main {
			restore = lanes.RestoreMain
		}
	case c.Main:
		err = fmt.Errorf("%w: --main runs only in an issue's code step", errUsage)
	default:
		restore = lanes.RestorePart

		if dir, err = stepMakeDir(k.Context, a, who); err == nil {
			err = proc.CheckLane(dir)
		}
	}

	if err != nil {
		return laneExit(err)
	}

	lines, err := restore(k.Context, a.Gate, dir, c.Paths)
	for _, l := range lines {
		fmt.Println(l)
	}

	return laneExit(err)
}

// WorktreeChmod is `worktree chmod`.
type WorktreeChmod struct {
	Mode  string   `arg:"" help:"+x, the only mode"`
	Paths []string `arg:"" help:"files of your worktree, absolute or relative to it"`
}

// Run sets the executable bit on the files of the issue coder's worktree.
func (c *WorktreeChmod) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	lines, err := lanes.Chmod(a.Gate, lane, append([]string{c.Mode}, c.Paths...))
	for _, l := range lines {
		fmt.Println(l)
	}

	return laneExit(err)
}

// WorktreeReplace is `worktree replace`.
type WorktreeReplace struct {
	Old   string   `arg:"" help:"the literal string to replace, not a regexp"`
	New   string   `arg:"" help:"its replacement, which may be empty"`
	Paths []string `arg:"" name:"files" help:"files of your worktree, absolute or relative to it"`
}

// Run replaces the string in the files of the issue coder's worktree.
func (c *WorktreeReplace) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	lines, err := lanes.Replace(lane, c.Old, c.New, c.Paths)
	for _, l := range lines {
		fmt.Println(l)
	}

	return laneExit(err)
}

// WorktreeFmt is `worktree fmt`.
type WorktreeFmt struct{}

// Run formats the changed Go files of the issue coder's worktree.
func (c *WorktreeFmt) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	// bin/ is under the sandbox lock; in $TMPDIR or _work a step could swap the formatter's config mid-run.
	lines, err := lanes.Fmt(k.Context, a.Gate, lane, filepath.Join(a.Paths.Root, "bin"))
	if err == nil && len(lines) == 0 {
		fmt.Println("no file changed")
	}

	for _, l := range lines {
		fmt.Println(l)
	}

	return laneExit(err)
}

// WorktreeRm is `worktree rm`.
type WorktreeRm struct {
	Paths []string `arg:"" help:"files of your worktree, absolute or relative to it"`
}

// Run deletes the files from the issue coder's worktree.
func (c *WorktreeRm) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	lines, err := lanes.Remove(k.Context, a.Gate, lane, c.Paths)
	for _, l := range lines {
		fmt.Println(l)
	}

	return laneExit(err)
}

// WorktreeMv is `worktree mv`.
type WorktreeMv struct {
	From string `arg:"" help:"a file of your worktree, absolute or relative to it"`
	To   string `arg:"" help:"its new path, which must not exist"`
}

// Run renames the file in the issue coder's worktree.
func (c *WorktreeMv) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	lines, err := lanes.Move(k.Context, a.Gate, lane, c.From, c.To)
	for _, l := range lines {
		fmt.Println(l)
	}

	return laneExit(err)
}

func laneExit(err error) error {
	if errors.Is(err, errUsage) {
		return exitError{err, exitUsage}
	}

	return err
}

// laneStepDir is the worktree of the calling issue coder's step; a part's step, any other role or no session is a usage error.
func laneStepDir(ctx context.Context, a *app.App, who caller) (string, error) {
	errOnly := fmt.Errorf("%w: only an issue's code step runs this", errUsage)

	id, ok := coderItem(who.session)
	if !ok {
		return "", errOnly
	}

	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil {
		return "", err
	}

	if isPartStep(s) {
		return "", errOnly
	}

	lane := issueflow.LaneDir(a.Paths.Work, id)
	if fi, serr := os.Stat(lane); serr != nil || !fi.IsDir() {
		return "", errOnly
	}

	if err := proc.CheckLane(lane); err != nil {
		return "", err
	}

	return lane, nil
}

// isPartStep says whether s is a part's step.
func isPartStep(s *session.Session) bool {
	return s != nil && s.Kind == session.KindStep && s.Repo != "" && s.Cwd != ""
}

// WorktreeCherryPick is `worktree cherry-pick`.
type WorktreeCherryPick struct {
	SHA      string `arg:"" help:"a commit of a local branch of the same repo"`
	Worktree string `name:"worktree" help:"your own worktree; found from the session when omitted"`

	SkipProtected bool `name:"skip-protected" help:"apply only the unprotected files of a commit touching protected paths, which stay as in HEAD and are printed"`
}

// ownWorktree is the resolved worktree of the calling step, and whether it is a part's; else a usage error.
func ownWorktree(ctx context.Context, a *app.App, who caller) (own string, part bool, err error) {
	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil {
		return "", false, err
	}

	var dir string

	if part = isPartStep(s); part {
		dir = s.Cwd
	} else if dir, err = laneStepDir(ctx, a, who); err != nil {
		if !errors.Is(err, errUsage) {
			return "", false, err
		}

		return "", false, exitError{fmt.Errorf("%w: run it from a part's step or an issue's code step, or name your own worktree with --worktree W", errUsage), exitUsage}
	}

	if own, err = filepath.EvalSymlinks(dir); err != nil {
		return "", false, exitError{fmt.Errorf("worktree %s: %w", dir, err), exitUsage}
	}

	return own, part, nil
}

// cherryPickDir is the caller's own worktree, a part step's or an issue coder's lane, and whether it is a part's; a
// flag must name it.
func cherryPickDir(ctx context.Context, a *app.App, who caller, flag string) (dir string, part bool, err error) {
	own, part, err := ownWorktree(ctx, a, who)
	if err != nil {
		return "", false, err
	}

	if flag == "" {
		if part {
			dir, err = stepMakeDir(ctx, a, who)

			return dir, part, err
		}

		return own, part, nil
	}

	given, err := filepath.EvalSymlinks(flag)
	if err != nil || given != own {
		return "", false, exitError{fmt.Errorf("%w: --worktree %s is not your own worktree", errUsage, flag), exitUsage}
	}

	return own, part, nil
}

// Run applies the commit to the step's worktree.
func (c *WorktreeCherryPick) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	dst, part, err := cherryPickDir(k.Context, a, k.caller(), c.Worktree)
	if err != nil {
		return err
	}

	// withoutPaths keeps its temp index under TMPDIR, which the step's sandbox may write.
	if terr := k.useHostTemp(k.Context); terr != nil {
		return terr
	}

	held := a.Gate.LaneHeld
	if part {
		held = a.Gate.ProtectedPath
	}

	lines, err := lanes.CherryPick(k.Context, dst, c.SHA, c.SkipProtected, held)
	for _, l := range lines {
		fmt.Println(l)
	}

	if errors.Is(err, errUsage) {
		return exitError{err, exitUsage}
	}

	return err
}

// WorktreeImport is `worktree import`.
type WorktreeImport struct {
	Repo  string   `arg:"" help:"the checkout to copy from, a path under the repos dir or its short name; tasks/research/SLUG copies from the research report's working files"`
	Paths []string `arg:"" help:"files or directories of the checkout, or of _work/tasks/research/SLUG, relative to its root"`
}

// Run copies the files into the step's worktree.
func (c *WorktreeImport) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	dst, err := stepMakeDir(k.Context, a, k.caller())
	if err != nil {
		return err
	}

	research, isResearch, err := lanes.ResearchSource(a.Paths.Work, c.Repo)
	if err != nil {
		return exitError{err, exitUsage}
	}

	var lines []string

	if isResearch {
		lines, err = lanes.ImportResearch(a.Gate, research, dst, c.Paths)
	} else {
		var rel, src string

		if rel, err = resolveRepo(a, c.Repo); err != nil {
			return err
		}

		if src, err = a.Paths.Checkout(rel); err != nil {
			return exitError{err, exitUsage}
		}

		lines, err = lanes.ImportFiles(k.Context, a.Gate, src, dst, c.Paths)
	}

	for _, l := range lines {
		fmt.Println(l)
	}

	if errors.Is(err, errUsage) {
		return exitError{err, exitUsage}
	}

	return err
}

// WorktreeAdd is `worktree add`.
type WorktreeAdd struct{ Row }

// Run adds the worktree.
func (c *WorktreeAdd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	repo, err := c.resolve(k.Context, a)
	if err != nil {
		return err
	}

	w, warning, err := a.Tasks.AddWorktree(k.Context, string(c.Key), repo, c.Branch)
	if err != nil {
		return err
	}

	fmt.Println(w)

	if warning != "" {
		fmt.Fprintln(os.Stderr, warning)
	}

	return nil
}

// WorktreeForget is `worktree forget`.
type WorktreeForget struct {
	Row
	Worktree bool `help:"remove the clean worktree first; the local branch stays"`
	Discard  bool `help:"with --worktree, remove the worktree with its uncommitted edits"`
}

// Run forgets the row.
func (c *WorktreeForget) Run(k *Ctx) error {
	if c.Discard && !c.Worktree {
		return exitError{fmt.Errorf("%w: forget: --discard needs --worktree", errUsage), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	repo, err := c.resolve(k.Context, a)
	if err != nil {
		return err
	}

	if c.Worktree {
		drop := a.Tasks.DropRowWorktree
		if c.Discard {
			drop = a.Tasks.DiscardRowWorktree
		}

		if derr := drop(k.Context, string(c.Key), repo, c.Branch); derr != nil {
			return derr
		}
	}

	return a.Tasks.ForgetRow(k.Context, string(c.Key), repo, c.Branch)
}

// WorktreePrune is `worktree prune`.
type WorktreePrune struct {
	Apply   bool     `help:"remove the clean ones"`
	Discard []string `sep:"none" placeholder:"BRANCH" help:"with --apply, remove a named one with unmerged local commits in every repo and print the dropped commits; repeat for more"`
}

// Run lists or removes the worktrees without a row.
func (c *WorktreePrune) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	if len(c.Discard) > 0 && !c.Apply {
		return errors.New("prune: --discard needs --apply")
	}

	lines, err := a.Tasks.PruneWorktrees(k.Context, c.Apply, c.Discard...)
	for _, l := range lines {
		fmt.Println(l)
	}

	return err
}
