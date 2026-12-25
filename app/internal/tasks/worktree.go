package tasks

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/card"
	"patrol/internal/checkout"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

var (
	ErrDirty   = errors.New("worktree has changes")
	ErrNoRow   = errors.New("no such row")
	ErrRunning = errors.New("a session is running there")
)

// Worktree is the path of a task branch's worktree in repo.
func (t *Tasks) Worktree(repo, branch string) string {
	return filepath.Join(t.paths.Repos, repo, ".claude", "worktrees", branch)
}

// AddWorktree creates the branch's worktree and records the card row. The warning is set when an existing local
// branch it reuses lags origin default.
func (t *Tasks) AddWorktree(ctx context.Context, key, repo, branch string) (path, warning string, err error) {
	c, err := t.cards.Read(ctx, key)
	if err != nil {
		return "", "", err
	}

	W, base, behind, err := t.CreateWorktree(ctx, repo, branch)
	if err != nil {
		return "", "", err
	}

	if behind > 0 {
		warning = fmt.Sprintf("branch %s reused: %d commits behind %s", branch, behind, base)
	}

	known := func(r card.Row) bool { return r.Repo == repo && r.Branch == branch }
	if slices.ContainsFunc(c.Worktrees, known) || slices.ContainsFunc(c.Done, known) {
		return W, warning, nil
	}

	return W, warning, t.addRow(ctx, key, repo, branch)
}

func (t *Tasks) addRow(ctx context.Context, key, repo, branch string) error {
	err := t.cards.SetRow(ctx, key, &card.Row{Repo: repo, Branch: branch})
	if err == nil {
		err = t.Log(ctx, key, "worktree", repo+" "+branch)
	}

	if err == nil {
		t.commitWarn(ctx, key, "Add "+repo+" "+branch+" in "+key)
	}

	return err
}

// CreateWorktree creates the branch's worktree in repo off fresh origin default, or refreshes the ignored files of the
// one there, and records no row; behind is how many commits of base a reused local branch lacks.
func (t *Tasks) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	R, err := t.paths.Repo(repo)
	if err != nil {
		return "", "", 0, err
	}

	dir = t.Worktree(repo, branch)

	key, err := t.mrPartTask(ctx, repo, branch)
	if err != nil {
		return "", "", 0, err
	}

	if key != "" {
		base, behind, err = t.createMRWorktree(ctx, key, repo, R, dir, branch)

		return dir, base, behind, err
	}

	if _, serr := os.Stat(dir); serr == nil {
		return dir, "", 0, t.copyIgnored(ctx, R, dir)
	}

	behind, base, err = t.createWorktree(ctx, repo, R, dir, branch, "")

	return dir, base, behind, err
}

// mrPartTask is the task of the open, unmerged part with an MR on repo and branch, "" for none.
func (t *Tasks) mrPartTask(ctx context.Context, repo, branch string) (string, error) {
	var key string

	err := t.db.QueryRowContext(ctx, `SELECT task FROM item WHERE kind = 'part' AND repo = ? AND branch = ? AND mr != ''
		AND sha = '' AND state NOT IN (?, ?, ?) ORDER BY id DESC LIMIT 1`, repo, branch,
		tracker.StateDone, tracker.StateWontfix, tracker.StateMerged).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("part of %s %s: %w", repo, branch, err)
	}

	return key, nil
}

// createMRWorktree is CreateWorktree for a part with an MR: a missing local branch is cut from origin's MR branch,
// and the first take records origin's tip as the branch's follow tip, the lease of its first push.
func (t *Tasks) createMRWorktree(ctx context.Context, key, repo, repoDir, dir, branch string) (base string, behind int, err error) {
	tip, err := t.takeOverMRBranch(ctx, key, repo, repoDir, branch)
	if err != nil {
		return "", 0, err
	}

	if _, serr := os.Stat(dir); serr == nil {
		err = t.copyIgnored(ctx, repoDir, dir)
	} else {
		behind, base, err = t.createWorktree(ctx, repo, repoDir, dir, branch, refOrigin+branch)
	}

	if err != nil || tip == "" {
		return base, behind, err
	}

	if _, err = git(ctx, repoDir, "branch", flagQuiet, "--set-upstream-to="+refOrigin+branch, branch); err != nil {
		return base, behind, err
	}

	return base, behind, t.Log(ctx, key, kindFollow, repo+" "+branch+" "+tip)
}

func localBranch(ctx context.Context, repoDir, branch string) bool {
	_, err := git(ctx, repoDir, "rev-parse", flagQuiet, "--verify", "refs/heads/"+branch)

	return err == nil
}

// WorktreeBase is the origin default commit patrol last fetched for the branch's worktree, "" when it recorded none.
func (t *Tasks) WorktreeBase(ctx context.Context, repo, branch string) (string, error) {
	var sha string

	err := t.db.QueryRowContext(ctx, `SELECT sha FROM worktree_base WHERE repo = ? AND branch = ?`, repo, branch).Scan(&sha)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("worktree base %s %s: %w", repo, branch, err)
	}

	return sha, nil
}

func (t *Tasks) setWorktreeBase(ctx context.Context, repo, branch, sha string) error {
	_, err := t.db.ExecContext(ctx, `INSERT INTO worktree_base (repo, branch, sha) VALUES (?, ?, ?)
		ON CONFLICT (repo, branch) DO UPDATE SET sha = excluded.sha`, repo, branch, sha)
	if err != nil {
		return fmt.Errorf("record worktree base %s %s: %w", repo, branch, err)
	}

	return nil
}

// RequestRebase records that the pushed branch is to be rebased onto origin default; it stays until ship pushes it.
func (t *Tasks) RequestRebase(ctx context.Context, repo, branch string) error {
	_, err := t.db.ExecContext(ctx, `INSERT OR IGNORE INTO worktree_rebase (repo, branch) VALUES (?, ?)`, repo, branch)
	if err != nil {
		return fmt.Errorf("request rebase %s %s: %w", repo, branch, err)
	}

	return nil
}

// DropRebase clears the branch's rebase request.
func (t *Tasks) DropRebase(ctx context.Context, repo, branch string) error {
	_, err := t.db.ExecContext(ctx, `DELETE FROM worktree_rebase WHERE repo = ? AND branch = ?`, repo, branch)
	if err != nil {
		return fmt.Errorf("drop rebase %s %s: %w", repo, branch, err)
	}

	return nil
}

// RebaseRequested tells whether a rebase of the pushed branch is asked and not yet pushed.
func (t *Tasks) RebaseRequested(ctx context.Context, repo, branch string) (bool, error) {
	var one int

	err := t.db.QueryRowContext(ctx, `SELECT 1 FROM worktree_rebase WHERE repo = ? AND branch = ?`, repo, branch).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("rebase request %s %s: %w", repo, branch, err)
	}

	return true, nil
}

const refOriginHead = "refs/remotes/origin/HEAD"

// SyncWorktree fast-forwards an MR branch behind origin's, then moves it onto origin default (a pushed one only on a
// rebase request), or continues a stopped rebase. A dirty worktree it would move is ErrDirty.
func (t *Tasks) SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error) {
	if oerr := t.ownTree(ctx, repo, branch); oerr != nil {
		return "", "", false, oerr
	}

	W := t.Worktree(repo, branch)
	unsigned := slices.Concat(proc.Unsigned(), []string{envGitEditor})

	if rebasing(ctx, W) {
		return continueSync(ctx, W, repo, branch, unsigned)
	}

	requested, err := t.RebaseRequested(ctx, repo, branch)
	if err != nil {
		return "", "", false, err
	}

	took, terr := t.takeOrigin(ctx, W, repo, branch)
	if terr != nil || !requested && pushedTip(ctx, W, branch) != "" {
		return stayed(ctx, W, took, terr)
	}

	base, head, moved, err = t.syncDefault(ctx, W, repo, branch, unsigned)

	return base, head, moved || took && err == nil, err
}

// stayed is the answer for a branch left off fresh origin default; a failed take moved nothing.
func stayed(ctx context.Context, wtDir string, took bool, terr error) (base, head string, moved bool, err error) {
	base, _ = git(ctx, wtDir, "rev-parse", refOriginHead)
	head, err = git(ctx, wtDir, "rev-parse", refHead)

	return base, head, took && terr == nil, errors.Join(terr, err)
}

// syncDefault fetches origin default and moves the branch onto it.
func (t *Tasks) syncDefault(ctx context.Context, wtDir, repo, branch string,
	unsigned []string) (base, head string, moved bool, err error) {
	if base, err = fetchDefault(ctx, wtDir); err != nil {
		return "", "", false, err
	}

	if head, err = git(ctx, wtDir, "rev-parse", refHead); err != nil {
		return base, "", false, err
	}

	return t.syncOnto(ctx, wtDir, repo, branch, base, head, unsigned)
}

// takeOrigin fast-forwards a pushed MR part's branch to origin's and records the tip as followed, the next push's lease.
func (t *Tasks) takeOrigin(ctx context.Context, wtDir, repo, branch string) (took bool, err error) {
	if pushedTip(ctx, wtDir, branch) == "" {
		return false, nil
	}

	key, err := t.mrPartTask(ctx, repo, branch)
	if err != nil || key == "" {
		return false, err
	}

	tip := originTip(ctx, wtDir, branch)
	if tip == "" {
		return false, nil
	}

	head, err := git(ctx, wtDir, "rev-parse", refHead)
	if err != nil || head == tip || !ancestor(ctx, wtDir, head, tip) {
		return false, err
	}

	if cerr := requireClean(ctx, wtDir, repo, branch); cerr != nil {
		return false, cerr
	}

	if _, merr := git(ctx, wtDir, "merge", flagQuiet, "--ff-only", tip); merr != nil {
		return false, merr
	}

	return true, t.Log(ctx, key, kindFollow, repo+" "+branch+" "+tip)
}

// syncOnto moves a clean worktree's branch from head onto base and records base.
func (t *Tasks) syncOnto(ctx context.Context, wtDir, repo, branch, base, head string,
	unsigned []string) (synced, tip string, moved bool, err error) {
	if cerr := requireClean(ctx, wtDir, repo, branch); cerr != nil {
		return base, head, false, cerr
	}

	if ancestor(ctx, wtDir, base, refHead) {
		return base, head, false, t.setWorktreeBase(ctx, repo, branch, base)
	}

	if merr := moveOnto(ctx, wtDir, repo, branch, base, unsigned); merr != nil {
		return base, "", false, merr
	}

	if serr := t.setWorktreeBase(ctx, repo, branch, base); serr != nil {
		return base, "", false, serr
	}

	tip, err = git(ctx, wtDir, "rev-parse", refHead)

	return base, tip, err == nil, err
}

func continueSync(ctx context.Context, wtDir, repo, branch string, unsigned []string) (base, head string, moved bool, err error) {
	base, _ = git(ctx, wtDir, "rev-parse", refOriginHead)

	if cerr := continueSquash(ctx, wtDir, repo, branch, unsigned); cerr != nil {
		return base, "", false, cerr
	}

	head, err = git(ctx, wtDir, "rev-parse", refHead)

	return base, head, err == nil, err
}

// moveOnto fast-forwards HEAD to base, else rebases it there unsigned, a stopped rebase left as it is.
func moveOnto(ctx context.Context, wtDir, repo, branch, base string, unsigned []string) error {
	if ancestor(ctx, wtDir, refHead, base) {
		_, err := git(ctx, wtDir, "merge", flagQuiet, "--ff-only", base)

		return err
	}

	if _, err := gitEnv(ctx, wtDir, unsigned, gitRebase, flagQuiet, base); err != nil {
		return stopped(ctx, wtDir, repo, branch, err)
	}

	return nil
}

// fetchDefault fetches origin's default branch and returns its sha.
func fetchDefault(ctx context.Context, wtDir string) (string, error) {
	if err := ensureOriginHead(ctx, wtDir); err != nil {
		return "", err
	}

	def, err := git(ctx, wtDir, "symbolic-ref", "--short", refOriginHead)
	if err != nil {
		return "", err
	}

	if _, err = git(ctx, wtDir, "fetch", flagQuiet, remoteOrigin, strings.TrimPrefix(def, "origin/")); err != nil {
		return "", err
	}

	return git(ctx, wtDir, "rev-parse", refOriginHead)
}

// SyncUnowned fetches origin in a worktree no one owns and runs its setup when the made file is stale; its branch stays.
func (t *Tasks) SyncUnowned(ctx context.Context, wtDir string) error {
	common, err := git(ctx, wtDir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}

	if _, err = git(ctx, wtDir, "fetch", "--prune", "--quiet", remoteOrigin); err != nil {
		return err
	}

	return t.copyIgnored(ctx, filepath.Dir(strings.TrimSpace(common)), wtDir)
}

// createWorktree adds the worktree, a new branch off base or tracking from; a reused one gets how many base commits it lacks.
func (t *Tasks) createWorktree(ctx context.Context, repo, repoDir, wtDir, branch, from string) (behind int, base string, err error) {
	if herr := ensureOriginHead(ctx, repoDir); herr != nil {
		return 0, "", herr
	}

	out, err := git(ctx, repoDir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return 0, "", err
	}

	base = strings.TrimSpace(out)

	_, err = git(ctx, repoDir, "fetch", remoteOrigin, strings.TrimPrefix(base, "origin/"))
	if err != nil {
		return 0, "", err
	}

	sha, err := git(ctx, repoDir, "rev-parse", refOriginHead)
	if err == nil {
		err = t.setWorktreeBase(ctx, repo, branch, sha)
	}

	if err != nil {
		return 0, "", err
	}

	if xerr := excludeWorktrees(ctx, repoDir); xerr != nil {
		return 0, "", xerr
	}

	if behind, err = gitAddWorktree(ctx, repoDir, wtDir, branch, base, from); err != nil {
		return 0, "", err
	}

	return behind, base, t.copyIgnored(ctx, repoDir, wtDir)
}

// gitAddWorktree adds the worktree on the local branch and is how many base commits it lacks, else on a new branch off
// base, or tracking from when that is set.
func gitAddWorktree(ctx context.Context, repoDir, wtDir, branch, base, from string) (int, error) {
	if localBranch(ctx, repoDir, branch) {
		if err := checkout.Add(ctx, repoDir, wtDir, checkout.ExistingBranch, branch, ""); err != nil {
			return 0, err
		}

		return behindCount(ctx, repoDir, branch, base), nil
	}

	if from != "" {
		return 0, checkout.Add(ctx, repoDir, wtDir, checkout.TrackBranch, branch, from)
	}

	return 0, checkout.Add(ctx, repoDir, wtDir, checkout.NewBranch, branch, base)
}

// behindCount is how many commits of base the branch lacks; 0 when unknown.
func behindCount(ctx context.Context, repoDir, branch, base string) int {
	out, err := git(ctx, repoDir, "rev-list", "--count", branch+".."+base)
	if err != nil {
		return 0
	}

	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0
	}

	return n
}

// ensureOriginHead sets origin/HEAD from the remote when the clone lacks it.
func ensureOriginHead(ctx context.Context, repoDir string) error {
	if _, err := git(ctx, repoDir, "symbolic-ref", flagQuiet, "refs/remotes/origin/HEAD"); err == nil {
		return nil
	}

	_, err := git(ctx, repoDir, "remote", "set-head", remoteOrigin, "-a")

	return err
}

// excludeWorktrees has git ignore the worktrees dir in a repo that does not yet.
func excludeWorktrees(ctx context.Context, repoDir string) error {
	if _, err := git(ctx, repoDir, "check-ignore", flagQuiet, ".claude/worktrees/x"); err == nil {
		return nil
	}

	common, err := git(ctx, repoDir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}

	return appendLine(filepath.Join(strings.TrimSpace(common), "info", "exclude"), "**/.claude/worktrees/")
}

// copyIgnored brings the gitignored files a worktree lacks or holds older than R's: `.worktreeinclude` names and the
// configured copy; a configured setup makes the first copy name instead, when it is missing or older than After.
func (t *Tasks) copyIgnored(ctx context.Context, repoDir, wtDir string) error {
	ws := t.worktreeSetup(repoDir)

	files, err := ignoredFiles(ctx, repoDir, ws)
	if err != nil {
		return err
	}

	for _, f := range files {
		src, dst := filepath.Join(repoDir, f), filepath.Join(wtDir, f)

		if !slices.Contains(ws.Copy, f) && isRealDir(src) && isRealDir(dst) {
			if err := fillMissing(ctx, src, dst); err != nil {
				return err
			}

			continue
		}

		if !needsCopy(src, dst) {
			continue
		}

		err := os.MkdirAll(filepath.Dir(dst), 0o755)
		if err == nil {
			err = run(ctx, repoDir, "cp", "-Rc", src, dst)
		}

		if err != nil {
			return err
		}
	}

	if err := t.mirrorDirs(ctx, repoDir, wtDir, ws); err != nil {
		return err
	}

	return t.refreshMade(ctx, wtDir, ws)
}

func isRealDir(p string) bool {
	info, err := os.Lstat(p)

	return err == nil && info.IsDir()
}

// fillMissing copies each entry of the directory src that dst lacks into dst, recursing into directories both have;
// an entry dst has, a symlink included, stays as it is.
func fillMissing(ctx context.Context, src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", src, err)
	}

	for _, e := range entries {
		s, d := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())

		_, serr := os.Lstat(d)

		switch {
		case serr == nil && e.IsDir() && isRealDir(d):
			err = fillMissing(ctx, s, d)
		case serr == nil:
		case errors.Is(serr, os.ErrNotExist):
			err = run(ctx, src, "cp", "-Rc", s, d)
		default:
			err = fmt.Errorf("stat %s: %w", d, serr)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// refreshMade runs the setup; a failure that leaves the made file in place only warns.
func (t *Tasks) refreshMade(ctx context.Context, wtDir string, ws *WorktreeSetup) error {
	made := madeFile(ws)
	if made == "" || !setupRuns(ws, wtDir) || !madeStale(wtDir, made, ws.After) {
		return nil
	}

	_, serr := os.Stat(filepath.Join(wtDir, made))

	err := run(ctx, wtDir, ws.Setup...)
	if err != nil && serr == nil && !errors.Is(err, proc.ErrStopped) {
		fmt.Fprintf(t.errOut(), "patrol: %s keeps a stale %s: %s: %v\n", wtDir, made, strings.Join(ws.Setup, " "), err)

		return nil
	}

	return err
}

// madeStale reports a missing made file, or one older than the worktree's after file.
func madeStale(wtDir, made, after string) bool {
	e, err := os.Stat(filepath.Join(wtDir, made))
	if err != nil {
		return true
	}

	if after == "" {
		return false
	}

	ci, err := os.Stat(filepath.Join(wtDir, after))

	return err == nil && ci.ModTime().After(e.ModTime())
}

// ignoredFiles are the files of repoDir copyIgnored copies; the made file only while the setup does not run.
func ignoredFiles(ctx context.Context, repoDir string, ws *WorktreeSetup) ([]string, error) {
	var files []string

	made := ""
	if setupRuns(ws, repoDir) {
		made = madeFile(ws)
	}

	if _, err := os.Stat(filepath.Join(repoDir, ".worktreeinclude")); err == nil {
		listed, err := includedFiles(ctx, repoDir)
		if err != nil {
			return nil, err
		}

		for _, f := range listed {
			if f != made && !slices.Contains(ws.Copy, f) {
				files = append(files, f)
			}
		}
	}

	for _, f := range ws.Copy {
		if f != made && copiable(ctx, repoDir, f) {
			files = append(files, f)
		}
	}

	return files, nil
}

// copiable reports whether repoDir holds the copy entry f and, when it is a file, git does not track it.
func copiable(ctx context.Context, repoDir, f string) bool {
	info, err := os.Stat(filepath.Join(repoDir, f))
	if err != nil {
		return false
	}

	if !info.Mode().IsRegular() {
		return true
	}

	_, err = git(ctx, repoDir, "ls-files", "--error-unmatch", argsEnd, f)

	return err != nil
}

// includedFiles lists the ignored paths of repoDir that .worktreeinclude admits, NUL-split so names keep their spaces.
func includedFiles(ctx context.Context, repoDir string) ([]string, error) {
	out, err := git(ctx, repoDir, "ls-files", "--others", "--ignored", "--directory", "-z", "--exclude-from=.worktreeinclude")
	if err != nil {
		return nil, err
	}

	var files []string

	for f := range strings.SplitSeq(out, "\x00") {
		if f = strings.TrimSuffix(f, "/"); f != "" {
			files = append(files, f)
		}
	}

	return files, nil
}

func needsCopy(src, dst string) bool {
	d, err := os.Stat(dst)
	if err != nil {
		return true
	}

	s, err := os.Stat(src)

	return err == nil && s.Mode().IsRegular() && d.Mode().IsRegular() && s.ModTime().After(d.ModTime())
}

func hasMakeTarget(dir, target string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "Makefile"))

	return err == nil && strings.Contains("\n"+string(data), "\n"+target+":")
}

// refreshAfterApply reruns the worktree setup when the applied file is the one its made file follows.
func (t *Tasks) refreshAfterApply(ctx context.Context, repo, wtDir, rel string) {
	R, err := t.paths.Repo(repo)
	if err != nil {
		return
	}

	ws := t.worktreeSetup(R)
	if ws.After == "" || rel != ws.After {
		return
	}

	if err := t.refreshMade(ctx, wtDir, ws); err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s: %s after apply: %v\n", wtDir, strings.Join(ws.Setup, " "), err)
	}
}

// DropRowWorktree removes the clean worktree of a row of the task, keeping the branch; a running session refuses it.
func (t *Tasks) DropRowWorktree(ctx context.Context, key, repo, branch string) error {
	R, dir, err := t.rowWorktree(ctx, key, repo, branch)
	if err != nil || dir == "" {
		return err
	}

	return checkout.Remove(ctx, R, dir)
}

// DiscardRowWorktree removes the worktree of a row of the task with its uncommitted edits, keeping the branch and the
// row; a running session refuses it.
func (t *Tasks) DiscardRowWorktree(ctx context.Context, key, repo, branch string) error {
	R, dir, err := t.rowWorktree(ctx, key, repo, branch)
	if err != nil || dir == "" {
		return err
	}

	err = checkout.Discard(ctx, R, dir)
	if err == nil {
		err = t.Log(ctx, key, "worktree", "removed "+repo+" "+branch)
	}

	return err
}

// rowWorktree is the repo dir and the worktree dir of a row of the task; dir is empty when the worktree is gone.
func (t *Tasks) rowWorktree(ctx context.Context, key, repo, branch string) (repoDir, dir string, err error) {
	c, err := t.cards.Read(ctx, key)
	if err != nil {
		return "", "", err
	}

	rows := slices.Concat(c.Worktrees, c.Done)
	if !slices.ContainsFunc(rows, func(r card.Row) bool { return r.Repo == repo && r.Branch == branch }) {
		return "", "", fmt.Errorf("%w: %s %s is not a row of %s", ErrNoRow, repo, branch, key)
	}

	repoDir, err = t.paths.Repo(repo)
	if err != nil {
		return "", "", err
	}

	dir = filepath.Join(repoDir, ".claude", "worktrees", branch)

	if rerr := t.refuseRunning(ctx, repo, branch, dir); rerr != nil {
		return "", "", rerr
	}

	if _, serr := os.Stat(dir); errors.Is(serr, os.ErrNotExist) {
		return repoDir, "", nil
	} else if serr != nil {
		return "", "", fmt.Errorf("stat %s: %w", dir, serr)
	}

	return repoDir, dir, nil
}

func (t *Tasks) refuseRunning(ctx context.Context, repo, branch, dir string) error {
	list, err := t.sessions.List(ctx, `state = ?`, session.StateRunning)
	if err != nil {
		return err
	}

	for i := range list {
		s := &list[i]

		inside := s.Cwd == dir || strings.HasPrefix(s.Cwd, dir+string(filepath.Separator))
		if inside || s.Repo == repo && s.Branch == branch {
			return fmt.Errorf("%w: %s works on %s %s", ErrRunning, s.Name, repo, branch)
		}
	}

	return nil
}

// ForgetRow removes a row whose worktree is gone, such as one whose MR was closed or never opened.
func (t *Tasks) ForgetRow(ctx context.Context, key, repo, branch string) error {
	R, err := t.paths.Repo(repo)
	if err != nil {
		return err
	}

	if _, err = os.Stat(filepath.Join(R, ".claude", "worktrees", branch)); err == nil {
		return fmt.Errorf("%w: %s %s still has its worktree: worktree forget --worktree removes it (--discard for uncommitted edits)",
			ErrDirty, repo, branch)
	}

	err = t.cards.DeleteRow(ctx, key, repo, branch)
	if err == nil {
		err = t.Log(ctx, key, "worktree", "forgot "+repo+" "+branch)
	}

	if err == nil {
		t.commitWarn(ctx, key, "Forget "+repo+" "+branch+" in "+key)
	}

	return err
}

// ChatTree is a repos chat's worktree: Worktree(Repo, Branch).
type ChatTree struct{ Repo, Branch string }

// ErrChatTree is a repos chat worktree patrol cannot add or hand over.
var ErrChatTree = errors.New("chat worktree")

// chatTreesFlag heads a repos chat's worktree dirs in its launch words.
const chatTreesFlag = "--trees"

// CheckChatBranch refuses a branch name git does not take, a repo with no checkout, and a branch or worktree dir that
// exists in any of repos.
func (t *Tasks) CheckChatBranch(ctx context.Context, repos []string, branch string) error {
	if len(repos) == 0 {
		return fmt.Errorf("%w: no repo picked", ErrChatTree)
	}

	for _, repo := range repos {
		R, err := t.paths.Repo(repo)
		if err != nil {
			return err
		}

		if _, err := git(ctx, R, "check-ref-format", "--branch", branch); err != nil {
			if proc.ExitCode(err) < 0 {
				return fmt.Errorf("check the branch name in %s: %w", repo, err)
			}

			return fmt.Errorf("%w: %q is no branch name", ErrChatTree, branch)
		}

		if err := freeTarget(ctx, R, t.Worktree(repo, branch), repo, branch); err != nil {
			return err
		}
	}

	return nil
}

// freeTarget refuses a branch or worktree dir that exists in the checkout R of repo.
func freeTarget(ctx context.Context, repoDir, dir, repo, branch string) error {
	if _, err := git(ctx, repoDir, "rev-parse", flagQuiet, "--verify", "refs/heads/"+branch); err == nil {
		return fmt.Errorf("%w: branch %s already exists in %s", ErrChatTree, branch, repo)
	}

	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("%w: %s already exists", ErrChatTree, dir)
	}

	return nil
}

// AddChatWorktrees adds a worktree on branch in each repo off fresh origin default and records no card row; a branch or
// dir that exists in any repo refuses them all, and a failure removes what it made.
func (t *Tasks) AddChatWorktrees(ctx context.Context, repos []string, branch string) ([]string, error) {
	repos = slices.Compact(slices.Sorted(slices.Values(repos)))

	if err := t.CheckChatBranch(ctx, repos, branch); err != nil {
		return nil, err
	}

	dirs := make([]string, 0, len(repos))
	made := make([]ChatTree, 0, len(repos))

	for _, repo := range repos {
		R, err := t.paths.Repo(repo)
		if err != nil {
			return nil, errors.Join(err, t.RemoveChatWorktrees(context.WithoutCancel(ctx), made))
		}

		dir := t.Worktree(repo, branch)
		made = append(made, ChatTree{Repo: repo, Branch: branch})

		if _, _, err = t.createWorktree(ctx, repo, R, dir, branch, ""); err != nil {
			return nil, errors.Join(err, t.RemoveChatWorktrees(context.WithoutCancel(ctx), made))
		}

		dirs = append(dirs, dir)
	}

	return dirs, nil
}

// ChatTreesWords are the launch words naming a repos chat's worktree dirs, which ParseChatTrees reads back.
func ChatTreesWords(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}

	return " " + chatTreesFlag + " " + strings.Join(dirs, " ")
}

// ParseChatTrees reads the `--trees DIR…` launch words back to repo and branch, keeping only dirs under
// reposDir/REPO/.claude/worktrees/.
func ParseChatTrees(reposDir, words string) []ChatTree {
	base, err := filepath.Abs(reposDir)
	if err != nil {
		return nil
	}

	var out []ChatTree

	on := false

	for w := range strings.FieldsSeq(words) {
		switch {
		case w == chatTreesFlag:
			on = true
		case strings.HasPrefix(w, "--"):
			on = false
		case on:
			if tree, ok := chatTreeOf(base, w); ok {
				out = append(out, tree)
			}
		}
	}

	return out
}

const worktreesRel = "/.claude/worktrees/"

// chatTreeOf is the repo and branch of the worktree dir under base.
func chatTreeOf(base, dir string) (ChatTree, bool) {
	rel, err := filepath.Rel(base, filepath.Clean(dir))
	if err != nil || !filepath.IsAbs(dir) || !filepath.IsLocal(rel) {
		return ChatTree{}, false
	}

	repo, branch, ok := strings.Cut(filepath.ToSlash(rel), worktreesRel)
	if !ok || repo == "" || branch == "" || strings.Contains(repo, "/.claude/") {
		return ChatTree{}, false
	}

	return ChatTree{Repo: repo, Branch: branch}, true
}

// ChatPartBranch is the branch a chat worktree of repo takes in task key: key for one repo, else key-NAME, NAME the
// repo's base lowercased and dashed, or its whole path when two repos share a base.
func ChatPartBranch(key string, trees []ChatTree, repo string) string {
	if len(trees) == 1 {
		return key
	}

	base := func(r string) string { return dashed(filepath.Base(r)) }

	clash := slices.ContainsFunc(trees, func(c ChatTree) bool { return c.Repo != repo && base(c.Repo) == base(repo) })
	if clash {
		return key + "-" + dashed(repo)
	}

	return key + "-" + base(repo)
}

var notDash = regexp.MustCompile(`[^a-z0-9]+`)

func dashed(s string) string {
	return strings.Trim(notDash.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// HandChatWorktrees commits each chat worktree unsigned with hooks off, moves it with its branch and base row to
// ChatPartBranch and returns those; key's card, or the one NewCard makes, adopts them. A target that exists refuses all.
func (t *Tasks) HandChatWorktrees(ctx context.Context, key string, trees []ChatTree) ([]Adopted, error) {
	if len(trees) == 0 {
		return nil, fmt.Errorf("%w: the chat has no worktree", ErrChatTree)
	}

	for _, c := range trees {
		R, err := t.paths.Repo(c.Repo)
		if err != nil {
			return nil, err
		}

		to := ChatPartBranch(key, trees, c.Repo)
		if err := freeTarget(ctx, R, t.Worktree(c.Repo, to), c.Repo, to); err != nil {
			return nil, err
		}

		if checkout.HasNestedGit(t.Worktree(c.Repo, c.Branch)) {
			return nil, fmt.Errorf("%w: %s holds a nested .git; remove it first", ErrChatTree, t.Worktree(c.Repo, c.Branch))
		}
	}

	moved := make([]Adopted, 0, len(trees))

	for _, c := range trees {
		to := ChatPartBranch(key, trees, c.Repo)
		if err := t.handChatTree(ctx, key, c, to); err != nil {
			return moved, err
		}

		moved = append(moved, Adopted{Repo: c.Repo, Branch: to})
	}

	t.Adopt(ctx, key)

	return moved, nil
}

// handChatTree commits the chat worktree c and moves it, its branch and its base row to branch to.
func (t *Tasks) handChatTree(ctx context.Context, key string, c ChatTree, to string) error {
	R, err := t.paths.Repo(c.Repo)
	if err != nil {
		return err
	}

	from := t.Worktree(c.Repo, c.Branch)

	if _, err = git(ctx, from, gitAdd, "-A"); err != nil {
		return fmt.Errorf("stage chat worktree %s: %w", from, err)
	}

	changed, err := git(ctx, from, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("chat worktree status %s: %w", from, err)
	}

	if changed != "" {
		_, err = gitEnv(ctx, from, proc.Unsigned(), "-c", "core.hooksPath=/dev/null", "commit", flagQuiet, "--no-verify",
			"-m", "Chat changes for "+key)
		if err != nil {
			return fmt.Errorf("commit chat worktree %s: %w", from, err)
		}
	}

	if _, err = git(ctx, R, "worktree", "move", from, t.Worktree(c.Repo, to)); err != nil {
		return fmt.Errorf("move chat worktree %s: %w", from, err)
	}

	dropEmptyParents(from, filepath.Join(R, ".claude", "worktrees"))

	if _, err = git(ctx, R, "branch", "-m", c.Branch, to); err != nil {
		return fmt.Errorf("rename chat branch %s in %s: %w", c.Branch, c.Repo, err)
	}

	_, err = t.db.ExecContext(ctx, `UPDATE worktree_base SET branch = ? WHERE repo = ? AND branch = ?`, to, c.Repo, c.Branch)
	if err != nil {
		return fmt.Errorf("move worktree base %s %s: %w", c.Repo, c.Branch, err)
	}

	return t.Log(ctx, key, "worktree", "chat "+c.Repo+" "+c.Branch+" → "+to)
}

// RemoveChatWorktrees removes each chat worktree with its edits, its branch and its base row; what is gone is no error.
func (t *Tasks) RemoveChatWorktrees(ctx context.Context, trees []ChatTree) error {
	var errs []error

	for _, c := range trees {
		R, err := t.paths.Repo(c.Repo)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		dir := t.Worktree(c.Repo, c.Branch)
		if _, serr := os.Stat(dir); serr == nil {
			if derr := checkout.Discard(ctx, R, dir); derr != nil {
				errs = append(errs, fmt.Errorf("remove chat worktree %s: %w", dir, derr))
			}

			dropEmptyParents(dir, filepath.Join(R, ".claude", "worktrees"))
		}

		if _, verr := git(ctx, R, "rev-parse", flagQuiet, "--verify", "refs/heads/"+c.Branch); verr == nil {
			if _, berr := git(ctx, R, "branch", "-D", c.Branch); berr != nil {
				errs = append(errs, fmt.Errorf("drop chat branch %s in %s: %w", c.Branch, c.Repo, berr))
			}
		}

		if _, xerr := t.db.ExecContext(ctx, `DELETE FROM worktree_base WHERE repo = ? AND branch = ?`, c.Repo, c.Branch); xerr != nil {
			errs = append(errs, fmt.Errorf("drop worktree base %s %s: %w", c.Repo, c.Branch, xerr))
		}
	}

	return errors.Join(errs...)
}

// dropEmptyParents removes the empty dirs a nested branch's worktree left between dir and top.
func dropEmptyParents(dir, top string) {
	for d := filepath.Dir(dir); d != top && strings.HasPrefix(d, top+string(filepath.Separator)); d = filepath.Dir(d) {
		if os.Remove(d) != nil {
			return
		}
	}
}

func appendLine(file, line string) error {
	err := os.MkdirAll(filepath.Dir(file), 0o755)
	if err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open %s: %w", file, err)
	}

	_, err = f.WriteString(line + "\n")

	return errors.Join(err, f.Close())
}

func run(ctx context.Context, dir string, args ...string) error {
	var out bytes.Buffer

	err := runHeld(ctx, dir, &out, &out, 0, args...)
	if errors.Is(err, proc.ErrStopped) {
		return fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}

	if err != nil {
		return fmt.Errorf("%s: %s", strings.Join(args, " "), strings.TrimSpace(out.String()))
	}

	return nil
}

func (t *Tasks) errOut() io.Writer {
	if t.stderr == nil {
		return os.Stderr
	}

	return t.stderr
}
