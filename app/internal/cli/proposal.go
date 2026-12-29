package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ProposeCmd is `patrol propose`.
type ProposeCmd struct {
	Path   string `arg:"" help:"the file you may not write or delete, as you see it, absolute or from your dir; where it goes follows from it; with --copy, a file git tracks in its repo or the site config.yml"`
	File   string `short:"f" placeholder:"FILE" help:"the whole new file, a path from the current directory inside your card dir, _work/issues/ or, in an agent's run, its own _work/team/NAME/; the user's may be anywhere in _work/; not with --delete; with --copy, the draft it creates, which must not exist"`
	Delete bool   `help:"propose deleting the file instead of writing one; not for local/ or the site config.yml"`
	Copy   bool   `help:"create -f as an exact copy of the live file to edit, then propose it; stores no proposal"`
	Why    string `short:"m" placeholder:"WHY" help:"one line the user reads beside the diff; not with --copy"`
	Task   string `help:"outside a session: the task it is for"`
	Issue  int64  `help:"outside a session: the issue it is for; an agent's run gives it too"`

	DropMain bool `help:"an issue-worktree file only: propose it though it lacks lines main added, which patrol posts on the issue"`
}

var (
	errProposer   = errors.New("propose runs in a planner, a part's step or a steward coder, or with --task or --issue outside a session")
	errAreaIssue  = errors.New("an area run proposes with --issue ID, the issue it is for")
	errAreaDelete = errors.New("an area run proposes no deletion")
	errAreaOwn    = errors.New("an area run proposes only for an open issue its agent filed or holds an open check on")
	errAreaTarget = errors.New("an area run proposes only files in local/ or outside git")
	errFileOrDel  = errors.New("give exactly one of -f FILE and --delete")
	errNoDelete   = errors.New("a deletion is proposed for no file of local/ and not for the site config.yml")
	errNeedWhy    = errors.New("say why with -m WHY")
	errCopyDelete = errors.New("--copy copies a file to edit, not with --delete")
	errCopySource = errors.New("--copy copies a file git tracks in its repo, local/ or the issue's worktree, or the site config.yml")
	errCopyDraft  = errors.New("--copy creates the draft inside your drafts dir under a name no rule file or makefile has")
)

// copyRefused is whether --copy never creates a draft of this name: a file that runs or steers a tool when read.
func copyRefused(name string) bool {
	switch name {
	case "CLAUDE.md", "CLAUDE.local.md", makefileName, "GNUmakefile", "makefile", ".gitlab-ci.yml":
		return true
	}

	return strings.HasSuffix(name, ".mk")
}

// proposer is who proposes and for which owner: the session's own task or issue.
type proposer struct {
	author, task string
	area         string
	issue        int64
}

// areaAgent is the agent of an `area:AGENT:N` session name.
func areaAgent(name string) (string, bool) {
	parts := strings.Split(name, ":")
	if len(parts) != 3 || parts[0] != sessionArea || parts[1] == "" {
		return "", false
	}

	return parts[1], true
}

// drafts is the dir a proposer's -f file must be under: its card dir, the steward's dir, its agent's dir, or all of work for the user.
func (w *proposer) drafts(work string) string {
	switch {
	case w.author == userSender:
		return work
	case w.area != "":
		return filepath.Join(work, "team", w.area)
	case w.issue != 0:
		return filepath.Join(work, "issues")
	}

	return filepath.Join(work, "tasks", w.task)
}

// coderItem is the item of a coder step's session name.
func coderItem(name string) (int64, bool) {
	n, ok := tracker.ParseStepSession(name)

	return n.Item, ok && n.Role == tracker.RoleCoder
}

// Run stores the file as a proposal and prints its line.
func (c *ProposeCmd) Run(k *Ctx) error {
	if err := c.validate(); err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	who, err := c.proposer(k.Context, a)
	if err != nil {
		return exitError{err, exitUsage}
	}

	d := &proposal.Draft{Task: who.task, Issue: who.issue, Author: who.author, Why: c.Why, Delete: c.Delete, Direct: who.area != ""}

	if c.Copy {
		return c.copyDraft(k.Context, a, who, d)
	}

	if ferr := c.fill(k.Context, a, who, d); ferr != nil {
		return ferr
	}

	p, err := c.store(k.Context, a, d)
	if err != nil {
		return err
	}

	if who.issue != 0 && !c.Delete {
		dropScratch(a.Paths.Work, c.File)
	}

	fmt.Println(storedLine(p))

	return nil
}

// validate checks the flags that exclude each other.
func (c *ProposeCmd) validate() error {
	switch {
	case (c.File != "") == c.Delete:
		return errFileOrDel
	case c.Copy && c.Delete:
		return errCopyDelete
	case !c.Copy && strings.TrimSpace(c.Why) == "":
		return errNeedWhy
	}

	return nil
}

// fill places the draft and gives it the draft file's bytes, or checks that a deletion is allowed.
func (c *ProposeCmd) fill(ctx context.Context, a *app.App, who *proposer, d *proposal.Draft) error {
	if err := place(ctx, a, who, c.Path, d); err != nil {
		return exitError{err, exitUsage}
	}

	if c.Delete {
		if err := deleteRefused(d, a.Paths.Root); err != nil {
			return exitError{err, exitUsage}
		}

		return nil
	}

	if who.area != "" {
		if err := areaTarget(d); err != nil {
			return exitError{err, exitUsage}
		}
	}

	var err error
	if d.Data, err = readDraftFile(a.Paths.Work, who.drafts(a.Paths.Work), c.File, "proposed file"); err != nil {
		return err
	}

	if fi, serr := os.Stat(c.File); serr == nil && fi.Mode()&0o100 != 0 {
		d.Exec = true
	}

	return nil
}

// copyDraft creates -f as a copy of the live file the draft would replace, and prints its path; it stores nothing.
func (c *ProposeCmd) copyDraft(ctx context.Context, a *app.App, who *proposer, d *proposal.Draft) error {
	if err := c.placeCopy(ctx, a, who, d); err != nil {
		return exitError{err, exitUsage}
	}

	data, _, err := proposal.Current(d.Root, d.Path)
	if err != nil {
		return exitError{err, exitUsage}
	}

	if data == nil {
		return exitError{fmt.Errorf("%w: %s does not exist", errCopySource, d.Path), exitUsage}
	}

	mode := os.FileMode(draftFileMode)
	if fi, serr := os.Stat(filepath.Join(d.Root, d.Path)); serr == nil && fi.Mode()&0o100 != 0 {
		mode = draftExecMode
	}

	dest, err := createDraft(who.drafts(a.Paths.Work), c.File, data, mode)
	if err != nil {
		return exitError{err, exitUsage}
	}

	fmt.Println(dest)

	return nil
}

// placeCopy places the draft and refuses a source a copy may not read.
func (c *ProposeCmd) placeCopy(ctx context.Context, a *app.App, who *proposer, d *proposal.Draft) error {
	if err := place(ctx, a, who, c.Path, d); err != nil {
		return err
	}

	if isSiteConfig(d, a.Paths.Root) {
		return nil
	}

	if who.area != "" {
		return areaTarget(d)
	}

	return checkTracked(ctx, d)
}

// areaTarget refuses a placed file an area run may not propose: one in a git worktree or repo.
func areaTarget(d *proposal.Draft) error {
	if d.Target == proposal.Local || d.Target == proposal.Plain {
		return nil
	}

	return errAreaTarget
}

// checkTracked refuses a copy source that is no file tracked in its repo.
func checkTracked(ctx context.Context, d *proposal.Draft) error {
	if d.Target == proposal.Plain {
		return errCopySource
	}

	if _, err := proc.Git(ctx, d.Root, "ls-files", "--error-unmatch", "--", ":(literal)"+d.Path); err != nil {
		return fmt.Errorf("%w: %s is not tracked", errCopySource, d.Path)
	}

	return nil
}

const (
	draftFileMode = 0o644
	draftExecMode = 0o755
	draftDirMode  = 0o755
)

// draftRel is the path of a draft relative to the drafts dir, which it must stay inside and which must not be a refused name.
func draftRel(dir, path string) (base, rel string, err error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", fmt.Errorf("draft: %w", err)
	}

	base, err = filepath.Abs(dir)
	if err != nil {
		return "", "", fmt.Errorf("drafts dir: %w", err)
	}

	rel, err = filepath.Rel(base, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", fmt.Errorf("%w: %s is outside %s", errCopyDraft, path, dir)
	}

	if name := filepath.Base(rel); copyRefused(name) {
		return "", "", fmt.Errorf("%w: %s", errCopyDraft, name)
	}

	return base, rel, nil
}

// createDraft writes data to the new file path inside dir, never over an existing file or through a link; it returns the
// path.
func createDraft(dir, path string, data []byte, mode os.FileMode) (string, error) {
	base, rel, err := draftRel(dir, path)
	if err != nil {
		return "", err
	}

	if err = os.MkdirAll(base, draftDirMode); err != nil {
		return "", fmt.Errorf("drafts dir: %w", err)
	}

	root, err := os.OpenRoot(base)
	if err != nil {
		return "", fmt.Errorf("drafts dir: %w", err)
	}

	defer func() { _ = root.Close() }()

	if parent := filepath.Dir(rel); parent != "." {
		if err = root.MkdirAll(parent, draftDirMode); err != nil {
			return "", fmt.Errorf("%w: %w", errCopyDraft, err)
		}
	}

	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errCopyDraft, err)
	}

	_, werr := f.Write(data)

	if err = errors.Join(werr, f.Close()); err != nil {
		return "", fmt.Errorf("draft %s: %w", rel, err)
	}

	return filepath.Join(base, rel), nil
}

const (
	// droppedShown caps the lines a refusal names.
	droppedShown = 20

	chezmoi = "chezmoi"
)

// store adds the draft, refusing one that drops lines of main unless --drop-main has them posted on the issue.
func (c *ProposeCmd) store(ctx context.Context, a *app.App, d *proposal.Draft) (*proposal.Proposal, error) {
	var lines []string

	if d.Target == proposal.Lane {
		var err error
		if lines, err = droppedFromMain(ctx, a, d); err != nil {
			return nil, err
		}
	}

	if len(lines) > 0 && !c.DropMain {
		return nil, refuseDropped(d, lines)
	}

	p, err := a.Proposals.Add(ctx, d)
	if err != nil || len(lines) == 0 || p.State == proposal.Superseded {
		return p, err
	}

	return p, noteDropped(ctx, a, p, lines)
}

// droppedFromMain sets a lane draft's fork and returns the lines main added since the path's first proposal that the
// draft lacks.
func droppedFromMain(ctx context.Context, a *app.App, d *proposal.Draft) ([]string, error) {
	fork, err := proc.Git(ctx, d.Root, "merge-base", "main", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("propose: %w", err)
	}

	d.Fork = fork

	if d.Delete {
		return nil, nil
	}

	list, err := a.Proposals.List(ctx, proposal.Filter{Issue: d.Issue, States: allStates()})
	if err != nil {
		return nil, err
	}

	first := slices.IndexFunc(list, func(p *proposal.Proposal) bool {
		return p.Target == proposal.Lane && p.Path == d.Path && p.Fork != ""
	})
	if first < 0 || list[first].Fork == fork {
		return nil, nil
	}

	old, err := blobAt(ctx, d.Root, list[first].Fork, d.Path)
	if err != nil {
		return nil, err
	}

	now, err := blobAt(ctx, d.Root, fork, d.Path)
	if err != nil {
		return nil, err
	}

	return proposal.Dropped(old, now, d.Data), nil
}

func refuseDropped(d *proposal.Draft, lines []string) error {
	shown := strings.Join(lines[:min(len(lines), droppedShown)], "\n")
	if more := len(lines) - droppedShown; more > 0 {
		shown += fmt.Sprintf("\nand %d more", more)
	}

	return exitError{fmt.Errorf("%w: the draft lacks lines main added to %s:\n%s\nstart the draft from %s; only an "+
		"intended removal goes with --drop-main", errUsage, d.Path, shown, filepath.Join(d.Root, d.Path)), exitUsage}
}

// blobAt is rel's bytes at the commit, none when the commit lacks it.
func blobAt(ctx context.Context, dir, commit, rel string) ([]byte, error) {
	had, err := proc.Git(ctx, dir, "ls-tree", "--name-only", commit, "--", ":(literal)"+rel)
	if err != nil {
		return nil, fmt.Errorf("propose: %w", err)
	}

	if had == "" {
		return nil, nil
	}

	out, err := proc.GitRaw(ctx, dir, "cat-file", "blob", commit+":"+rel)
	if err != nil {
		return nil, fmt.Errorf("propose: %w", err)
	}

	return []byte(out), nil
}

// noteDropped prints the lines of main the stored proposal drops and posts them on its issue.
func noteDropped(ctx context.Context, a *app.App, p *proposal.Proposal, lines []string) error {
	text := fmt.Sprintf("Proposal #%d of %s drops lines main added:\n```\n%s\n```", p.ID, p.Display(),
		strings.Join(lines, "\n"))

	fmt.Println(text)

	_, err := a.Tracker.AddComment(ctx, p.Issue, tracker.RolePatrol, text, 0)

	return err
}

func allStates() []proposal.State {
	return []proposal.State{proposal.Open, proposal.Waiting, proposal.Applied, proposal.Rejected, proposal.Superseded}
}

// deleteRefused says a deletion of the placed file is refused: local/ files and the site config.yml under root.
func deleteRefused(d *proposal.Draft, root string) error {
	if d.Target == proposal.Local || isSiteConfig(d, root) {
		return errNoDelete
	}

	return nil
}

// isSiteConfig says the placed file is the site config.yml under root.
func isSiteConfig(d *proposal.Draft, root string) bool {
	return d.Target == proposal.Plain && d.Root == root && d.Path == proposal.ConfigFile
}

func storedLine(p *proposal.Proposal) string {
	switch p.State {
	case proposal.Superseded:
		return fmt.Sprintf("proposal %d: %s superseded; the worktree file stands", p.ID, p.Display())
	case proposal.Waiting:
		return fmt.Sprintf("proposal %d: %s (%s); it lands with the issue", p.ID, p.Display(), p.Target)
	case proposal.Open, proposal.Applied, proposal.Rejected:
	}

	return fmt.Sprintf("proposal %d: %s (%s); the user applies or rejects it on the page", p.ID, p.Display(), p.Target)
}

// areaProposer is an agent run proposing, never a deletion, for an open issue its agent filed.
func (c *ProposeCmd) areaProposer(ctx context.Context, a *app.App, name, agent string) (*proposer, error) {
	if c.Delete {
		return nil, errAreaDelete
	}

	if c.Issue == 0 {
		return nil, errAreaIssue
	}

	it, err := a.Tracker.Get(ctx, c.Issue)
	if err != nil || !it.Open() {
		return nil, errAreaOwn
	}

	if it.Origin != tracker.OriginArea+agent && !hasCheckOf(ctx, a, c.Issue, agent) {
		return nil, errAreaOwn
	}

	return &proposer{author: name, issue: c.Issue, area: agent}, nil
}

// hasCheckOf says the issue has an open check of the agent.
func hasCheckOf(ctx context.Context, a *app.App, issue int64, agent string) bool {
	checks, err := (&area.Runs{DB: a.DB, Now: time.Now}).OpenChecksOfItem(ctx, issue)
	if err != nil {
		return false
	}

	return slices.ContainsFunc(checks, func(c area.StoredCheck) bool { return c.Agent == agent })
}

func (c *ProposeCmd) proposer(ctx context.Context, a *app.App) (*proposer, error) {
	name := os.Getenv(session.Env)

	switch {
	case name == "" && (c.Task == "") != (c.Issue == 0):
		return &proposer{author: userSender, task: c.Task, issue: c.Issue}, nil
	case name == "":
		return nil, errProposer
	}

	if agent, ok := areaAgent(name); ok {
		return c.areaProposer(ctx, a, name, agent)
	}

	if id, ok := coderItem(name); ok {
		s, err := a.Sessions.Get(ctx, name)
		if err != nil {
			return nil, err
		}

		if s == nil || s.Task == "" {
			return &proposer{author: name, issue: id}, nil
		}
	}

	return taskProposer(ctx, a, name)
}

// taskProposer is a planner, a task's research chat or a part's step proposing for its task.
func taskProposer(ctx context.Context, a *app.App, name string) (*proposer, error) {
	s, err := a.Sessions.Get(ctx, name)
	if err != nil || s == nil || s.Kind != session.KindPlanner && (s.Kind != session.KindStep && s.Kind != session.KindChat || s.Task == "") {
		return nil, errProposer
	}

	return &proposer{author: name, task: s.Task}, nil
}

// place sets where the draft's file goes from its path: local/ and a git worktree the owner has get a commit, a file
// outside git or ignored by it, under a dir patrol writes proposals in, is written with a .bak.
func place(ctx context.Context, a *app.App, who *proposer, path string, d *proposal.Draft) error {
	full, err := realFile(path)
	if err != nil {
		return err
	}

	managed, err := chezmoiManaged(ctx, a, path, full)
	if err != nil {
		return err
	}

	if managed {
		return fmt.Errorf("%w: %s is a file chezmoi manages: change it in the chezmoi source", errUsage, path)
	}

	if rel, ok := under(a.Paths.Local, full); ok {
		d.Target, d.Root, d.Path = proposal.Local, a.Paths.Local, rel

		return nil
	}

	if top, ignored := gitTop(ctx, full); top != "" && !ignored {
		return placeGit(ctx, a, who, top, full, d)
	}

	if rel, ok := under(a.Paths.Work, full); ok {
		return fmt.Errorf("%w: _work/%s is yours to write; a file outside git is proposed at its live path", errUsage, rel)
	}

	best := ""

	for _, root := range a.ProposalRoots() {
		if _, ok := under(root, full); ok && len(root) > len(best) {
			best = root
		}
	}

	if best == "" {
		return fmt.Errorf("%w: %s is outside the dirs patrol writes proposals in: %s", errUsage, full,
			strings.Join(a.ProposalRoots(), ", "))
	}

	d.Target, d.Root = proposal.Plain, best
	d.Path, _ = under(best, full)

	return nil
}

// chezmoiManaged says chezmoi manages the file, as path names it or at full, its resolved path, when one of them is in
// ~/.claude or a profile's Claude config dir; without chezmoi none is.
func chezmoiManaged(ctx context.Context, a *app.App, path, full string) (bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, fmt.Errorf("propose: %w", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return false, fmt.Errorf("propose: %w", err)
	}

	dirs := append([]string{filepath.Join(home, ".claude")}, a.Sessions.ConfigDirs()...)
	if !slices.ContainsFunc(dirs, func(dir string) bool {
		_, as := inside(dir, abs)
		_, resolved := under(dir, full)

		return as || resolved
	}) {
		return false, nil
	}

	args := []string{"managed", "--include=files", "--path-style=absolute"}
	asked := len(args)

	// chezmoi fails on a path outside the home dir as HOME spells it.
	if rel, ok := inside(home, abs); ok {
		args = append(args, filepath.Join(home, rel))
	}

	if rel, ok := under(home, full); ok {
		if p := filepath.Join(home, filepath.FromSlash(rel)); !slices.Contains(args, p) {
			args = append(args, p)
		}
	}

	if len(args) == asked {
		return false, nil
	}

	if _, err = exec.LookPath(proc.Binary(ctx, chezmoi)); errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}

	out, err := proc.Output(ctx, chezmoi, args...)
	if err != nil {
		return false, fmt.Errorf("whether chezmoi manages %s: %w", path, err)
	}

	return strings.TrimSpace(string(out)) != "", nil
}

// inside is path relative to dir, both as spelled, and whether it is inside.
func inside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)

	return rel, err == nil && filepath.IsLocal(rel)
}

// placeGit takes a file of a git worktree: the steward's lane or patrol's own checkout for an issue, one of the
// task's worktrees for a task.
func placeGit(ctx context.Context, a *app.App, who *proposer, top, full string, d *proposal.Draft) error {
	rel, _ := under(top, full)

	if who.issue != 0 {
		lane := issueflow.LaneDir(a.Paths.Work, who.issue)
		if !same(top, a.Paths.Root) && !same(top, lane) {
			return fmt.Errorf("%w: %s is not in patrol's repo or the issue's worktree", errUsage, full)
		}

		if !a.Gate.LaneHeld(rel) {
			return fmt.Errorf("%w: %s is no protected path: edit it in the issue's worktree", errUsage, rel)
		}

		d.Target, d.Root, d.Path = proposal.Lane, lane, rel

		return nil
	}

	card, err := a.Cards.Read(ctx, who.task)
	if err != nil {
		return err
	}

	for _, w := range card.Worktrees {
		if wt := a.Tasks.Worktree(w.Repo, w.Branch); same(top, wt) {
			d.Target, d.Root, d.Path, d.Repo, d.Branch = proposal.Repo, wt, rel, w.Repo, w.Branch

			return nil
		}
	}

	if same(top, a.Paths.Root) {
		return fmt.Errorf("%w: patrol's own files change through `scripts/patrol issue add`", errUsage)
	}

	return fmt.Errorf("%w: %s is in %s, which is no worktree of %s", errUsage, full, top, who.task)
}

// realFile is path made absolute with its symlinks resolved, as far as it exists.
func realFile(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("propose: %w", err)
	}

	dir, rest := abs, ""

	for {
		if r, rerr := filepath.EvalSymlinks(dir); rerr == nil {
			return filepath.Join(r, rest), nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil
		}

		rest, dir = filepath.Join(filepath.Base(dir), rest), parent
	}
}

// under is full's path inside dir, slash-separated, and whether it is inside.
func under(dir, full string) (string, bool) {
	r, err := realFile(dir)
	if err != nil {
		return "", false
	}

	rel, err := filepath.Rel(r, full)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}

	return filepath.ToSlash(rel), true
}

func same(a, b string) bool {
	ra, ea := realFile(a)
	rb, eb := realFile(b)

	return ea == nil && eb == nil && ra == rb
}

// gitTop is the work tree full is in, "" for none, and whether git ignores full there.
func gitTop(ctx context.Context, full string) (top string, ignored bool) {
	full, err := realFile(full)
	if err != nil {
		return "", false
	}

	dir := filepath.Dir(full)
	for {
		if fi, serr := os.Stat(dir); serr == nil && fi.IsDir() {
			break
		}

		dir = filepath.Dir(dir)
	}

	top, err = proc.Git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false
	}

	if top, err = realFile(top); err != nil {
		return "", false
	}

	rel, ok := under(top, full)
	if !ok {
		return "", false
	}

	_, err = proc.Git(ctx, top, "check-ignore", "-q", "--", rel)

	return top, err == nil
}

// claudeDir is the Claude config dir of the session, as its claude reads it.
func claudeDir() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}

	home, _ := os.UserHomeDir()

	return filepath.Join(home, ".claude")
}

// ProposalCmd is `patrol proposal`.
type ProposalCmd struct {
	List     ProposalList     `cmd:"" default:"withargs" help:"the live proposals: id, state, owner, target, file, why"`
	Show     ProposalShow     `cmd:"" help:"a proposal with its diff against the file now"`
	Apply    ProposalApply    `cmd:"" write:"" help:"applies an open proposal, as the page's Apply does; the user's own terminal only"`
	Withdraw ProposalWithdraw `cmd:"" write:"" help:"takes back a live proposal of your own task or issue; an issue-worktree file returns to main's"`
}

// ProposalList is `proposal list`.
type ProposalList struct {
	All   bool   `help:"settled ones too"`
	Owner string `arg:"" optional:"" help:"a task KEY or an issue ID"`
}

// Run prints one line per proposal.
func (c *ProposalList) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	f := proposal.Filter{}
	if id, perr := strconv.ParseInt(c.Owner, 10, 64); perr == nil {
		f.Issue = id
	} else {
		f.Task = c.Owner
	}

	if c.All {
		f.States = allStates()
	}

	list, err := a.Proposals.List(k.Context, f)
	if err != nil {
		return err
	}

	for _, p := range list {
		fmt.Printf("#%d %s %s %s %s: %s\n", p.ID, p.State, p.Owner(), p.Target, p.Display(), p.Why)
	}

	return nil
}

const waitsReload = "waits for the reload: the installed build does not take the file yet"

// ProposalShow is `proposal show`.
type ProposalShow struct {
	ID int64 `arg:"" help:"proposal id"`
}

// Run prints the proposal and its patch, of an applied one what the apply wrote.
func (c *ProposalShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	p, err := a.Proposals.Get(k.Context, c.ID)
	if err != nil {
		return err
	}

	if p.State == proposal.Applied {
		return showApplied(k.Context, a.Proposals, p)
	}

	v, err := a.Proposals.View(k.Context, p)
	if err != nil {
		return err
	}

	printHead(p)

	switch {
	case v.Conflict:
		fmt.Println("cannot apply: " + v.Reason)
	case p.Consented():
		fmt.Println(waitsReload)
	case v.Held:
		fmt.Println("the file holds it")
	case v.Stale:
		fmt.Println("the file changed since it was proposed")
	}

	if p.Note != "" {
		fmt.Println(p.Note)
	}

	fmt.Print(v.Patch)

	return nil
}

func printHead(p *proposal.Proposal) {
	fmt.Printf("#%d %s %s %s %s by %s %s\n%s\n", p.ID, p.State, p.Owner(), p.Target, p.Display(), p.Author,
		time.Unix(p.CreatedAt, 0).Format(time.DateTime), p.Why)
}

// showApplied prints the patch the apply of p wrote, whatever the file holds now.
func showApplied(ctx context.Context, s *proposal.Store, p *proposal.Proposal) error {
	patch, err := s.AppliedPatch(ctx, p.ID)
	if err != nil {
		return err
	}

	printHead(p)

	if p.Note != "" {
		fmt.Println(p.Note)
	}

	if patch == "" {
		fmt.Println("the apply stored no patch")
	}

	fmt.Print(patch)

	return nil
}

// ProposalApply is `proposal apply`.
type ProposalApply struct {
	ID int64 `arg:"" help:"proposal id"`
}

// Run applies the proposal over the file as it is now.
func (c *ProposalApply) Run(k *Ctx) error {
	if err := k.ownTerminal("applies a proposal"); err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	p, err := a.Proposals.Get(k.Context, c.ID)
	if err != nil {
		return err
	}

	_, cur, err := proposal.Current(p.Root, p.Path)
	if err != nil {
		return err
	}

	p, err = a.Proposals.Apply(k.Context, c.ID, cur, a.ProposalHooks(p))
	if err != nil {
		return err
	}

	if p.Consented() {
		fmt.Printf("agreed #%d %s: %s\n", p.ID, p.Display(), waitsReload)

		return nil
	}

	fmt.Printf("applied #%d %s: %s\n", p.ID, p.Display(), p.Note)

	return nil
}

// ProposalWithdraw is `proposal withdraw`.
type ProposalWithdraw struct {
	ID    int64  `arg:"" help:"proposal id"`
	Task  string `help:"outside a session: the task it is for"`
	Issue int64  `help:"outside a session: the issue it is for"`
}

// Run rejects the proposal on its author's behalf.
func (c *ProposalWithdraw) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	who, err := (&ProposeCmd{Task: c.Task, Issue: c.Issue}).proposer(k.Context, a)
	if err != nil {
		return exitError{err, exitUsage}
	}

	owner := "task:" + who.task
	if who.issue != 0 {
		owner = "issue:" + strconv.FormatInt(who.issue, 10)
	}

	p, err := a.Proposals.Get(k.Context, c.ID)
	if err != nil {
		return err
	}

	// An issue-worktree file goes back to main's with its proposal.
	if who.issue != 0 && p.Issue == who.issue && p.Target == proposal.Lane {
		err = issueRunner(a).WithdrawProposal(k.Context, who.issue, c.ID)
	} else {
		_, err = a.Proposals.Withdraw(k.Context, c.ID, owner)
	}

	if err != nil {
		return err
	}

	fmt.Printf("withdrew #%d %s\n", p.ID, p.Display())

	return nil
}
