package tasks

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/proc"
	"patrol/internal/proposal"
)

const (
	updateIndex = "update-index"
	restoreWait = 30 * time.Second
)

// CheckProposal refuses a worktree that is not the proposal row's own.
func (t *Tasks) CheckProposal(ctx context.Context, p *proposal.Proposal, _ []byte) error {
	return t.ownTree(ctx, p.Repo, p.Branch)
}

// CommitProposal commits the file a proposal wrote into its worktree, unsigned; during a stopped rebase it only stages
// it, for the rebase to continue. A tracked path is staged even when ignored; a failed stage or commit puts the path's
// index entries back.
func (t *Tasks) CommitProposal(ctx context.Context, p *proposal.Proposal) (string, error) {
	saved, err := saveIndex(ctx, p.Root, p.Path)
	if err != nil {
		return "", err
	}

	note, err := stageApplied(ctx, p, saved.tracked())
	if err != nil {
		if rerr := saved.restore(context.WithoutCancel(ctx)); rerr != nil {
			return "", errors.Join(err, rerr)
		}

		return "", err
	}

	t.refreshAfterApply(ctx, p.Repo, p.Root, p.Path)

	return note, nil
}

func stageApplied(ctx context.Context, p *proposal.Proposal, tracked bool) (string, error) {
	stage := []string{gitAdd, argsEnd, p.Path}

	switch {
	case p.Deletes():
		stage = []string{"rm", flagQuiet, "--ignore-unmatch", argsEnd, p.Path}
	case tracked:
		stage = []string{gitAdd, "-f", argsEnd, p.Path}
	}

	if _, err := gitEnv(ctx, p.Root, []string{envLiteralPathspecs}, stage...); err != nil {
		return "", err
	}

	if rebasing(ctx, p.Root) {
		return "staged in the rebase", nil
	}

	return "committed", commitApplied(ctx, p.Root, p.Path)
}

// indexEntry is one path's own records in the index of the repo at dir, as `ls-files --stage` prints them.
type indexEntry struct {
	dir, rel string
	records  []string
}

func saveIndex(ctx context.Context, dir, rel string) (indexEntry, error) {
	e := indexEntry{dir: dir, rel: rel}

	out, err := gitEnv(ctx, dir, []string{envLiteralPathspecs}, "ls-files", "--stage", "-z", argsEnd, rel)
	if err != nil {
		return e, err
	}

	for rec := range strings.SplitSeq(out, "\x00") {
		if _, path, ok := strings.Cut(rec, "\t"); ok && path == rel {
			e.records = append(e.records, rec)
		}
	}

	return e, nil
}

func (e indexEntry) tracked() bool { return len(e.records) > 0 }

func (e indexEntry) restore(ctx context.Context) error {
	if _, err := git(ctx, e.dir, updateIndex, "--force-remove", argsEnd, e.rel); err != nil {
		return err
	}

	if !e.tracked() {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, restoreWait)
	defer cancel()

	cmd, cancelCmd := proc.GitCmd(ctx, e.dir, nil, updateIndex, "-z", "--index-info")
	defer cancelCmd()

	cmd.Stdin = strings.NewReader(strings.Join(e.records, "\x00") + "\x00")

	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("restore the index of %s: %w: %s", e.rel, err, bytes.TrimSpace(out))
	}

	return nil
}

func commitApplied(ctx context.Context, wt, rel string) error {
	lit := []string{envLiteralPathspecs}
	if _, err := gitEnv(ctx, wt, lit, "diff", "--cached", "--quiet", argsEnd, rel); err == nil {
		return nil
	}

	_, err := gitEnv(ctx, wt, slices.Concat(proc.Unsigned(), lit), gitCommit, flagQuiet, flagMessage, "Apply "+rel, argsEnd, rel)

	return err
}

// Frozen says the row's branch is squashed and not pushed since, so its worktree wt takes no edit; a squash stopped on
// conflicts there is the exception, whose files the worker resolves.
func Frozen(ctx context.Context, db *sql.DB, key, repo, branch, wt string) bool {
	n, err := unpushed(ctx, db, key, repo, branch)

	return err == nil && n && !rebasing(ctx, wt)
}

// Shipping says the branch is squashed and not pushed since; an unreadable journal says it is.
func (t *Tasks) Shipping(ctx context.Context, key, repo, branch string) bool {
	n, err := unpushed(ctx, t.db, key, repo, branch)

	return err != nil || n
}

func unpushed(ctx context.Context, db *sql.DB, key, repo, branch string) (bool, error) {
	var n int

	err := db.QueryRowContext(ctx, `SELECT count(*) FROM event s WHERE s.task = ?1 AND s.kind = 'squash' AND s.text LIKE ?2
		AND NOT EXISTS (SELECT 1 FROM event p WHERE p.task = ?1 AND p.kind = 'push' AND p.text LIKE ?2 AND p.seq > s.seq)`,
		key, repo+" "+branch+" %").Scan(&n)
	if err != nil {
		return false, fmt.Errorf("unpushed %s %s: %w", repo, branch, err)
	}

	return n > 0, nil
}
