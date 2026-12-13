package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"

	"patrol/internal/checkout"
)

var errCheckedOut = errors.New("checked out")

// removeCheckout removes the row's worktree and local branch; gone tells that the worktree went even when err is set.
func removeCheckout(ctx context.Context, pr *purgeRow) (gone bool, err error) {
	if _, err := os.Stat(pr.W); err == nil {
		if err := checkout.Remove(ctx, pr.R, pr.W); err != nil {
			return false, err
		}

		gone = true
	}

	if pr.local {
		if err := checkedOutErr(ctx, pr.R, pr.Branch, ""); err != nil {
			return gone, err
		}

		if _, err := git(ctx, pr.R, "update-ref", "-d", "refs/heads/"+pr.Branch); err != nil {
			return gone, err
		}
	}

	return gone, nil
}

// checkedOutErr errs when branch is HEAD of a checkout of repoDir other than exceptDir, or when that cannot be told.
func checkedOutErr(ctx context.Context, repoDir, branch, exceptDir string) error {
	at, err := checkout.CheckedOutAt(ctx, repoDir, branch, exceptDir)
	if err != nil {
		return err
	}

	if at != "" {
		return fmt.Errorf("branch %s is %w at %s", branch, errCheckedOut, at)
	}

	return nil
}
