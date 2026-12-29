package tasks

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/forge"
	"patrol/internal/proc"
	"patrol/internal/textcut"
)

// Squash makes the commits to ship one signed commit: a new branch is first rebased, unsigned, onto the fresh
// default branch; a rebase left stopped on conflicts continues once they are staged.
func (t *Tasks) Squash(ctx context.Context, key, repo, branch, subject string) (string, error) {
	if err := t.ownTree(ctx, repo, branch); err != nil {
		return "", err
	}

	W := t.Worktree(repo, branch)
	unsigned := slices.Concat(proc.Unsigned(), []string{envGitEditor})

	if err := undoCutSquash(ctx, W, repo, branch); err != nil {
		return "", err
	}

	if rebasing(ctx, W) {
		if err := continueSquash(ctx, W, repo, branch, unsigned); err != nil {
			return "", err
		}
	}

	if err := requireClean(ctx, W, repo, branch); err != nil {
		return "", err
	}

	row, err := t.row(ctx, key, repo, branch)
	if err != nil {
		return "", err
	}

	if len(row.Commits) == 0 {
		return "", t.nothingToShip(ctx, key, repo, branch, &row)
	}

	if rerr := t.squashRebase(ctx, key, &row, unsigned); rerr != nil {
		return "", rerr
	}

	head, err := squashCommit(ctx, W, row.Base, subject)
	if err != nil {
		return "", err
	}

	return head, t.Log(ctx, key, "squash", repo+" "+branch+" "+head)
}

// nothingToShip is a *LandedError for a squashed HEAD on the default branch, a *PushedError for a HEAD at the open MR's
// pushed tip or behind it off the default branch, else ErrNoCommits.
func (t *Tasks) nothingToShip(ctx context.Context, key, repo, branch string, row *ShipRow) error {
	none := fmt.Errorf("%w: %s %s", ErrNoCommits, repo, branch)
	W := t.Worktree(repo, branch)

	head, err := git(ctx, W, "rev-parse", refHead)
	if err != nil {
		return errors.Join(none, err)
	}

	head = strings.TrimSpace(head)

	onDefault := ancestor(ctx, W, refHead, "refs/remotes/origin/HEAD")
	if onDefault {
		if lerr := t.landedHead(ctx, key, repo, branch, head); lerr != nil {
			if _, ok := errors.AsType[*LandedError](lerr); ok {
				return lerr
			}

			return errors.Join(none, lerr)
		}
	}

	tip := strings.TrimSpace(row.Pushed)
	if row.MR == "" || !within(ctx, W, head, tip, onDefault) {
		return none
	}

	mr, err := t.gitlab.MR(ctx, row.MR)
	if err != nil {
		return errors.Join(none, err)
	}

	if mr.State != "opened" {
		return none
	}

	return &PushedError{Repo: repo, Branch: branch, SHA: tip, MR: row.MR}
}

// within says head is the pushed tip, or behind it off the default branch.
func within(ctx context.Context, wtDir, head, tip string, onDefault bool) bool {
	return tip != "" && (head == tip || !onDefault && ancestor(ctx, wtDir, head, tip))
}

// landedHead is a *LandedError when a squash of the branch made head, nil when none did.
func (t *Tasks) landedHead(ctx context.Context, key, repo, branch, head string) error {
	var one int

	err := t.db.QueryRowContext(ctx, `SELECT 1 FROM event WHERE task = ? AND kind = 'squash' AND text = ? LIMIT 1`,
		key, repo+" "+branch+" "+head).Scan(&one)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("squash log: %w", err)
	}

	return &LandedError{Repo: repo, Branch: branch, SHA: head}
}

// continueSquash continues a squash's rebase once its conflicts are staged.
func continueSquash(ctx context.Context, wtDir, repo, branch string, unsigned []string) error {
	if conflicts := conflicted(ctx, wtDir); conflicts != "" {
		return fmt.Errorf("%w in %s %s:\n%s", ErrConflict, repo, branch, conflicts)
	}

	if _, err := gitEnv(ctx, wtDir, unsigned, gitRebase, "--continue"); err != nil {
		return stopped(ctx, wtDir, repo, branch, err)
	}

	return nil
}

// requireClean refuses a worktree with uncommitted changes.
func requireClean(ctx context.Context, wtDir, repo, branch string) error {
	out, err := git(ctx, wtDir, "status", "--porcelain")
	if err != nil {
		return err
	}

	if out != "" {
		return fmt.Errorf("%w in %s %s:\n%s", ErrDirty, repo, branch, out)
	}

	return nil
}

// squashRebase rebases the branch onto the row's base, unsigned; a review fix, unless Rebase, replays only its new commits.
func (t *Tasks) squashRebase(ctx context.Context, key string, row *ShipRow, unsigned []string) error {
	rebase := []string{gitRebase, flagQuiet, row.Base}

	if row.Mode == modeReview && !row.Rebase {
		var err error

		if rebase, err = t.replay(ctx, key, row.Repo, row.Branch, row.Base); err != nil {
			return err
		}
	}

	if rebase == nil {
		return nil
	}

	if _, err := gitEnv(ctx, row.Worktree, unsigned, rebase...); err != nil {
		return stopped(ctx, row.Worktree, row.Repo, row.Branch, err)
	}

	return nil
}

// squashTip is the per-worktree ref holding the tip a squash started from until its commit is made.
const squashTip = "refs/worktree/patrol-squash"

// squashCommit makes the commits since base one, signed, and returns it.
func squashCommit(ctx context.Context, wtDir, base, subject string) (string, error) {
	old, err := git(ctx, wtDir, "rev-parse", refHead)
	if err != nil {
		return "", err
	}

	old = strings.TrimSpace(old)

	if _, err = git(ctx, wtDir, "update-ref", squashTip, old); err != nil {
		return "", err
	}

	if _, err = git(ctx, wtDir, "reset", flagQuiet, "--soft", base); err != nil {
		return "", err
	}

	if _, err = git(ctx, wtDir, gitCommit, flagQuiet, flagMessage, subject); err != nil {
		_, rerr := git(ctx, wtDir, "reset", flagQuiet, "--soft", old)
		if rerr == nil {
			_, rerr = git(ctx, wtDir, "update-ref", "-d", squashTip)
		}

		return "", errors.Join(err, rerr)
	}

	if _, err = git(ctx, wtDir, "update-ref", "-d", squashTip); err != nil {
		return "", err
	}

	return git(ctx, wtDir, "rev-parse", refHead)
}

// undoCutSquash puts back the tip of a squash a stop cut off between its reset and its commit, which left the change
// staged on the base; a squash that committed, or never reset, only drops the saved tip.
func undoCutSquash(ctx context.Context, wtDir, repo, branch string) error {
	old, err := git(ctx, wtDir, "rev-parse", "--verify", "--quiet", squashTip)
	if err != nil || strings.TrimSpace(old) == "" {
		return nil //nolint:nilerr // no squash was cut off
	}

	old = strings.TrimSpace(old)

	oldTree, err := git(ctx, wtDir, "rev-parse", old+"^{tree}")
	if err != nil {
		return err
	}

	head, err := git(ctx, wtDir, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return err
	}

	if strings.TrimSpace(head) != strings.TrimSpace(oldTree) {
		staged, werr := git(ctx, wtDir, "write-tree")
		if werr != nil || strings.TrimSpace(staged) != strings.TrimSpace(oldTree) {
			return fmt.Errorf("%w in %s %s: a cut-off squash left it apart from its old tip %s (%s)", ErrDirty, repo, branch,
				textcut.Cut(old, shaShort), squashTip)
		}

		if _, err = git(ctx, wtDir, "reset", flagQuiet, "--soft", old); err != nil {
			return err
		}
	}

	_, err = git(ctx, wtDir, "update-ref", "-d", squashTip)

	return err
}

// stopped is a rebase that stopped: on conflicts, or for another reason such as a failed signature.
func stopped(ctx context.Context, wtDir, repo, branch string, err error) error {
	if conflicts := conflicted(ctx, wtDir); conflicts != "" {
		return fmt.Errorf("%w in %s %s:\n%s", ErrConflict, repo, branch, conflicts)
	}

	return fmt.Errorf("rebase stopped in %s %s: %w", repo, branch, err)
}

// seenByMR: sha is the head of some version of the MR, so GitLab holds it.
func (t *Tasks) seenByMR(ctx context.Context, mrURL, sha string) (bool, error) {
	if mrURL == "" || sha == "" {
		return false, nil
	}

	vs, err := t.gitlab.Versions(ctx, mrURL)
	if err != nil {
		return false, err
	}

	return slices.ContainsFunc(vs, func(v forge.Version) bool { return v.HeadSHA == sha }), nil
}

func rebaseDir(ctx context.Context, wtDir string) string {
	dir, err := git(ctx, wtDir, "rev-parse", "--git-path", "rebase-merge")
	if err != nil {
		return ""
	}

	if !filepath.IsAbs(dir) {
		dir = filepath.Join(wtDir, dir)
	}

	return dir
}

func rebasing(ctx context.Context, wtDir string) bool {
	dir := rebaseDir(ctx, wtDir)
	if dir == "" {
		return false
	}

	_, err := os.Stat(dir)

	return err == nil
}

// replay is the rebase a review squash needs after a GitLab rebase the worktree did not follow: only the commits
// after patrol's last tip, or after the last one origin holds by patch, go onto pushed; else the squash reverts the rebase.
func (t *Tasks) replay(ctx context.Context, key, repo, branch, pushed string) ([]string, error) {
	W := t.Worktree(repo, branch)
	if ancestor(ctx, W, pushed, refHead) {
		return nil, nil
	}

	tip, err := t.lastTip(ctx, key, repo, branch, "follow")
	if err != nil {
		return nil, err
	}

	base := tip
	if tip == "" || !ancestor(ctx, W, tip, refHead) {
		base = landed(ctx, W, pushed)
	}

	if base == "" {
		return nil, fmt.Errorf("%w on %s %s: HEAD is on neither origin %s nor patrol's last tip %s, and its commits match none of origin's",
			ErrForeignPush, repo, branch, textcut.Cut(pushed, shaShort),
			cmp.Or(textcut.Cut(tip, shaShort), "(none)"))
	}

	return []string{gitRebase, flagQuiet, "--onto", pushed, base}, nil
}

// landed is the newest local commit whose patch origin holds, when every commit before it is on origin too.
func landed(ctx context.Context, wtDir, pushed string) string {
	out, err := git(ctx, wtDir, "cherry", pushed, refHead)
	if err != nil {
		return ""
	}

	base, local := "", false

	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		sign, sha, _ := strings.Cut(line, " ")

		switch {
		case sign == "-" && local:
			return ""
		case sign == "-":
			base = sha
		default:
			local = true
		}
	}

	return base
}

func ancestor(ctx context.Context, wtDir, rev, of string) bool {
	_, err := git(ctx, wtDir, "merge-base", "--is-ancestor", rev, of)

	return err == nil
}

func conflicted(ctx context.Context, wtDir string) string {
	out, _ := git(ctx, wtDir, "diff", "--name-only", "--diff-filter=U")

	return out
}

func gitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return proc.GitEnv(ctx, dir, env, args...)
}
