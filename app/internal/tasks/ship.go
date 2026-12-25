package tasks

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
)

type ShipRow struct {
	Repo     string `json:"repo"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
	MR       string `json:"mr,omitempty"`
	// Mode: new squashes the whole branch onto Base; review squashes Base..HEAD on top of the pushed tip, unless Rebase.
	Mode    string   `json:"mode"`
	Base    string   `json:"base"`
	Pushed  string   `json:"pushed,omitempty"`
	Rebase  bool     `json:"rebase,omitempty"`
	Commits []string `json:"commits"`
	Stat    string   `json:"stat"`
}

const (
	kindWasReady  = "wasready"
	kindUndrafted = "undrafted"
)

var (
	ErrForeignPush = errors.New("someone else pushed")
	ErrConflict    = errors.New("rebase stopped on conflicts")
	ErrNoCommits   = errors.New("nothing to ship")
)

// LandedError: the branch has no commits past the default branch because its head, squashed by an earlier ship, is
// already on it.
type LandedError struct{ Repo, Branch, SHA string }

func (e *LandedError) Error() string {
	return fmt.Sprintf("%s %s: head %s already sits on the default branch", e.Repo, e.Branch, short(e.SHA))
}

// PushedError: HEAD holds nothing past SHA, the tip pushed to the branch's open MR.
type PushedError struct{ Repo, Branch, SHA, MR string }

func (e *PushedError) Error() string {
	return fmt.Sprintf("%s %s: nothing past %s, already pushed to the open MR %s", e.Repo, e.Branch, short(e.SHA), e.MR)
}

// row is one worktree's ship row, in review mode once someone else commented on its MR.
func (t *Tasks) row(ctx context.Context, key, repo, branch string) (ShipRow, error) {
	c, err := t.cards.Read(ctx, key)
	if err != nil {
		return ShipRow{}, err
	}

	mr := ""

	for _, r := range c.Worktrees {
		if r.Repo == repo && r.Branch == branch {
			mr = r.URL
		}
	}

	me := ""
	if mr != "" {
		if me, err = t.gitlab.CurrentUser(ctx); err != nil {
			return ShipRow{}, err
		}
	}

	return t.shipRow(ctx, repo, branch, mr, me)
}

// ownTree refuses a worktree whose git common dir is not its repo's own .git.
func (t *Tasks) ownTree(ctx context.Context, repo, branch string) error {
	R, err := t.paths.Repo(repo)
	if err != nil {
		return err
	}

	return proc.CheckCommonDir(ctx, t.Worktree(repo, branch), filepath.Join(R, ".git"))
}

// ShipPlan is, per open row with commits to ship, what a ship squashes and how it pushes.
func (t *Tasks) ShipPlan(ctx context.Context, key string) ([]ShipRow, error) {
	c, err := t.cards.Read(ctx, key)
	if err != nil {
		return nil, err
	}

	me, err := t.gitlab.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	var out []ShipRow

	for _, r := range c.Worktrees {
		row, err := t.shipRow(ctx, r.Repo, r.Branch, r.URL, me)
		if err != nil {
			return nil, err
		}

		if len(row.Commits) > 0 {
			out = append(out, row)
		}
	}

	return out, nil
}

func (t *Tasks) shipRow(ctx context.Context, repo, branch, mr, me string) (ShipRow, error) {
	W := t.Worktree(repo, branch)
	row := ShipRow{Repo: repo, Branch: branch, Worktree: W, MR: mr, Mode: modeNew, Commits: []string{}}

	def, err := git(ctx, W, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return row, err
	}

	def = strings.TrimSpace(def)

	_, err = git(ctx, W, "fetch", flagQuiet, remoteOrigin, strings.TrimPrefix(def, "origin/"))
	if err != nil {
		return row, err
	}

	row.Pushed = pushedTip(ctx, W, branch)

	if mr != "" && t.reviewed(ctx, mr, me) {
		row.Mode = modeReview
	}

	if row.Rebase, err = t.RebaseRequested(ctx, repo, branch); err != nil {
		return row, err
	}

	row.Base = def
	if row.Mode == modeReview && row.Pushed != "" && !row.Rebase {
		row.Base = row.Pushed
	}

	log, err := git(ctx, W, gitLog, flagOneline, row.Base+"..HEAD")
	if err != nil {
		return row, err
	}

	row.Commits = append(row.Commits, nonEmptyLines(log)...)

	stat, err := git(ctx, W, "diff", "--shortstat", row.Base+"...HEAD")
	row.Stat = strings.TrimSpace(stat)

	return row, err
}

// reviewed: someone besides me commented on the MR, so fixes go on top of what they saw.
func (t *Tasks) reviewed(ctx context.Context, mr, me string) bool {
	ds, err := t.gitlab.Discussions(ctx, mr)
	if err != nil {
		return false
	}

	for _, d := range ds {
		for _, n := range d.Notes {
			if !n.System && n.Author.Username != me {
				return true
			}
		}
	}

	return false
}

func short(sha string) string {
	return sha[:min(len(sha), shaShort)]
}

func or(s, def string) string {
	if s == "" {
		return def
	}

	return s
}

// Patches are the sorted patch ids of ref's commits past the default branch.
func Patches(ctx context.Context, dir, ref string) (string, error) {
	if err := proc.CheckConfig(ctx, dir); err != nil {
		return "", err
	}

	ctx, cancel := proc.GitDeadline(ctx)
	defer cancel()

	log, cancelLog := proc.GitCmd(ctx, dir, nil, gitLog, "-p", "--no-merges", "refs/remotes/origin/HEAD.."+ref)
	defer cancelLog()

	id, cancelID := proc.GitCmd(ctx, dir, nil, "patch-id", "--stable")
	defer cancelID()

	failing := proc.Failing(ctx, "git-patch-id")

	pipe, err := log.StdoutPipe()
	if err != nil {
		return "", proc.Report(failing, fmt.Errorf("patch-id: %w", err))
	}

	id.Stdin = pipe

	if serr := log.Start(); serr != nil {
		return "", proc.Report(failing, fmt.Errorf("git log: %w", serr))
	}

	out, err := id.Output()
	if werr := log.Wait(); err == nil {
		err = werr
	}

	if err != nil {
		return "", proc.Report(failing, fmt.Errorf("patch-id: %w", err))
	}

	var ids []string

	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			ids = append(ids, f[0])
		}
	}

	slices.Sort(ids)

	return strings.Join(ids, " "), nil
}

// pushedTip is the upstream's tip when it is origin's branch; a fresh branch's upstream is the default branch it was cut
// from, not a push.
func pushedTip(ctx context.Context, wtDir, branch string) string {
	up, err := git(ctx, wtDir, "rev-parse", "--symbolic-full-name", "@{u}")
	if err != nil || up != "refs/remotes/origin/"+branch {
		return ""
	}

	tip, _ := git(ctx, wtDir, "rev-parse", "@{u}")

	return tip
}

func nonEmptyLines(text string) []string {
	var out []string

	for l := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}

	return out
}
