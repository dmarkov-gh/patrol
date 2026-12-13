package bus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/proc"
	"patrol/internal/store"
)

// withMeta is r's blocks with patrol's meta, which a block set by patrol keeps.
func withMeta(ctx context.Context, q store.Querier, r *Row) (Blocks, error) {
	b := r.Blocks
	if b.Meta != nil {
		return b, nil
	}

	m, err := senderMeta(ctx, q, r.At, r.Sender)
	b.Meta = m

	return b, err
}

// statusTimeout caps the git call of worktreeMeta.
const statusTimeout = 2 * time.Second

// statusTimeoutKey is the context key of a time.Duration that replaces statusTimeout.
type statusTimeoutKey struct{}

// statusPathAt is where a porcelain status line's path starts, after its two status letters and a space.
const statusPathAt = 3

// senderMeta is the meta patrol adds to a row of sender at at: the time, and for a sender that is a session its newest
// launch's model, tokens and minutes, and for a step in a linked worktree that worktree's branch and changed files.
func senderMeta(ctx context.Context, q store.Querier, at int64, sender string) (*Meta, error) {
	m := &Meta{At: at}

	type launch struct {
		model          string
		tokens, minute int64
	}

	l, err := store.One(ctx, q, func(sc store.Scanner) (launch, error) {
		var l launch

		err := sc.Scan(&l.model, &l.tokens, &l.minute)

		return l, err
	}, `SELECT model, tokens, minutes FROM launch WHERE session = ? ORDER BY id DESC LIMIT 1`, sender)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("meta launch of %s: %w", sender, err)
	}

	if err == nil {
		m.Model, m.Tokens, m.Minutes = l.model, l.tokens, float64(l.minute)
	}

	cwd, err := store.One(ctx, q, func(sc store.Scanner) (string, error) {
		var s string

		serr := sc.Scan(&s)

		return s, serr
	}, `SELECT cwd FROM session WHERE name = ? AND kind = 'step'`, sender)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("meta session %s: %w", sender, err)
	}

	if err == nil && cwd != "" && linkedWorktree(cwd) {
		m.Branch, m.Files = worktreeMeta(ctx, cwd)
	}

	return m, nil
}

// linkedWorktree tells whether dir is a linked worktree, whose `.git` is a file.
func linkedWorktree(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))

	return err == nil && !info.IsDir()
}

// worktreeMeta is the branch of the worktree in dir, empty on a detached head, and the paths it changed but did not
// commit; both are empty when git fails or takes over the cap, as the insert's transaction waits for it.
func worktreeMeta(ctx context.Context, dir string) (branch string, files []string) {
	limit := statusTimeout
	if d, ok := ctx.Value(statusTimeoutKey{}).(time.Duration); ok {
		limit = d
	}

	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	out, err := proc.Git(ctx, dir, "status", "--porcelain=v1", "--branch", "--no-renames")
	if err != nil {
		return "", nil
	}

	for line := range strings.SplitSeq(out, "\n") {
		if head, ok := strings.CutPrefix(line, "## "); ok {
			head, _, _ = strings.Cut(head, "...")
			head = strings.TrimPrefix(head, "No commits yet on ")

			if head != "HEAD (no branch)" {
				branch = head
			}

			continue
		}

		if len(line) > statusPathAt {
			files = append(files, line[statusPathAt:])
		}
	}

	return branch, files
}
