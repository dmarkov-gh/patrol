package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/checkout"
	"patrol/internal/session"
)

var taskDir = regexp.MustCompile(`^(` + card.JiraKey + `|` + card.NoTaskPrefix + `)`)

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// PruneWorktrees lists the worktrees under .claude/worktrees of every repo the cards ever used or that has any, that a
// purged task left behind: a clean one goes with its branch when apply is set, a dirty one is reported with why.
// A leftover named in discard goes even with unmerged commits, which are printed; an unknown name errors.
func (t *Tasks) PruneWorktrees(ctx context.Context, apply bool, discard ...string) ([]string, error) {
	held, repos, err := t.heldWorktrees(ctx)
	if err != nil {
		return nil, err
	}

	var (
		found  []leftover
		failed []string
	)

	seen := map[string]bool{}

	for _, repo := range slices.Compact(repos) {
		left, failure := t.leftovers(ctx, repo, held)
		if failure != "" {
			failed = append(failed, repo)
			found = append(found, leftover{msg: "keep    " + repo + ": " + failure})

			continue
		}

		for i := range left {
			seen[left[i].branch] = true
		}

		found = append(found, left...)
	}

	bad := unknownDiscard(discard, seen, failed)
	if bad != nil {
		apply = false
	}

	lines := make([]string, 0, len(found))

	for i := range found {
		lines = append(lines, pruneLine(ctx, &found[i], apply, discard))
	}

	return lines, bad
}

type (
	// leftover is a worktree a purged task left, or msg for a repo that could not be read.
	leftover struct {
		msg, repo, branch, why string
		pr                     purgeRow
	}

	// heldSet is what keeps a worktree: a task key, a row of a task, a session's repo, branch and cwd.
	heldSet struct {
		keys, owned, live []string
	}
)

// heldWorktrees reads what keeps a worktree, and the repos to look in sorted: those of the rows and those with a
// worktrees dir.
func (t *Tasks) heldWorktrees(ctx context.Context) (heldSet, []string, error) {
	var h heldSet

	keys, err := t.queryStrings(ctx, `SELECT key FROM task`)
	if err != nil {
		return h, nil, err
	}

	repos, err := t.queryStrings(ctx, `SELECT DISTINCT repo FROM item WHERE kind = 'part'`)
	if err != nil {
		return h, nil, err
	}

	owned, err := t.queryStrings(ctx, `SELECT i.repo || char(10) || i.branch FROM item i JOIN task k ON k.key = i.task
		WHERE i.kind = 'part'`)
	if err != nil {
		return h, nil, err
	}

	live, err := t.queryStrings(ctx, `SELECT repo || char(10) || branch || char(10) || cwd `+
		`FROM session WHERE state != ?`, string(session.StateEnded))
	if err != nil {
		return h, nil, err
	}

	all, err := t.paths.Checkouts()
	if err != nil {
		return h, nil, err
	}

	for _, c := range all {
		if _, err := os.Stat(filepath.Join(t.paths.Repos, c, ".claude", "worktrees")); err == nil {
			repos = append(repos, c)
		}
	}

	slices.Sort(repos)

	return heldSet{keys: keys, owned: owned, live: resolveCwds(live)}, repos, nil
}

// resolveCwds resolves the cwd of each `repo\nbranch\ncwd` session line.
func resolveCwds(live []string) []string {
	for i, s := range live {
		sRepo, rest, _ := strings.Cut(s, "\n")
		sBranch, cwd, _ := strings.Cut(rest, "\n")

		if r, eerr := filepath.EvalSymlinks(cwd); eerr == nil {
			cwd = r
		}

		live[i] = sRepo + "\n" + sBranch + "\n" + cwd
	}

	return live
}

// leftovers are repo's task worktrees nothing holds, with what purge may delete of each; failure is why the repo
// could not be read.
func (t *Tasks) leftovers(ctx context.Context, repo string, h heldSet) (found []leftover, failure string) {
	R, err := t.paths.Repo(repo)
	if err != nil {
		return nil, err.Error()
	}

	out, err := checkout.List(ctx, R)
	if err != nil {
		return nil, err.Error()
	}

	resolved, err := filepath.EvalSymlinks(R)
	if err != nil {
		return nil, err.Error()
	}

	base := filepath.Join(resolved, ".claude", "worktrees") + string(filepath.Separator)

	for block := range strings.SplitSeq(out, "\n\n") {
		wtDir, branch, ok := prunable(block, base)
		if !ok || !taskDir.MatchString(branch) || h.holds(repo, branch, wtDir) {
			continue
		}

		pr, why := t.purgeRow(ctx, &card.Row{Repo: repo, Branch: branch}, false)
		found = append(found, leftover{repo: repo, branch: branch, pr: pr, why: why})
	}

	return found, ""
}

// holds: a row owns the branch, a task key prefixes it, or a session works on it or in its worktree.
func (h *heldSet) holds(repo, branch, wtDir string) bool {
	return slices.Contains(h.owned, repo+"\n"+branch) ||
		slices.ContainsFunc(h.keys, func(k string) bool {
			return strings.EqualFold(branch, k) || hasPrefixFold(branch, k+"-") || hasPrefixFold(branch, k+"/")
		}) || slices.ContainsFunc(h.live, func(s string) bool {
		sRepo, rest, _ := strings.Cut(s, "\n")
		sBranch, cwd, _ := strings.Cut(rest, "\n")

		return sRepo == repo && sBranch == branch || cwd == wtDir || strings.HasPrefix(cwd, wtDir+string(filepath.Separator))
	})
}

// unknownDiscard is the error for the first discard name that is not a leftover.
func unknownDiscard(discard []string, seen map[string]bool, failed []string) error {
	for _, b := range discard {
		if seen[b] {
			continue
		}

		msg := "discard " + b + ": not a leftover prune lists"
		if len(failed) > 0 {
			msg += " (repos failed: " + strings.Join(failed, ", ") + ")"
		}

		return errors.New(msg)
	}

	return nil
}

// pruneLine removes a clean leftover, or one named in discard, when apply is set, and says what became of it.
func pruneLine(ctx context.Context, f *leftover, apply bool, discard []string) string {
	if f.msg != "" {
		return f.msg
	}

	why, shas := f.why, f.pr.lostLocal

	if why != "" && shas != "" && apply && slices.Contains(discard, f.branch) {
		why = ""
	} else {
		shas = ""
	}

	if why == "" && apply {
		var line string
		if line, why = pruneRemove(ctx, f, shas); line != "" {
			return line
		}
	}

	if why != "" {
		return "keep    " + f.repo + " " + f.branch + ": " + why
	}

	return "clean   " + f.repo + " " + f.branch
}

// pruneRemove removes the leftover's checkout; it returns the line to print, or why the leftover stays when none.
func pruneRemove(ctx context.Context, f *leftover, shas string) (line, why string) {
	pr := f.pr
	gone, err := removeCheckout(ctx, &pr)

	switch {
	case err == nil && shas != "":
		return "discarded " + f.repo + " " + f.branch + ": " + shas, ""
	case err == nil:
		return "removed " + f.repo + " " + f.branch, ""
	case gone:
		return "removed " + f.repo + " " + f.branch + ": worktree removed, branch kept: " + err.Error(), ""
	default:
		return "", err.Error()
	}
}

// prunable returns the worktree path and branch of a porcelain block that is an unlocked checkout of the branch named
// like its directory under base.
func prunable(block, base string) (wtDir, branch string, ok bool) {
	var ref string

	for line := range strings.SplitSeq(block, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			wtDir = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			ref = strings.TrimPrefix(line, "branch ")
		case line == "locked" || strings.HasPrefix(line, "locked "):
			return "", "", false
		}
	}

	dir, under := strings.CutPrefix(wtDir, base)
	branch, isBranch := strings.CutPrefix(ref, "refs/heads/")

	return wtDir, dir, under && isBranch && branch == dir
}

func (t *Tasks) queryStrings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := t.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}

		out = append(out, s)
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read strings: %w", rerr)
	}

	return out, nil
}
