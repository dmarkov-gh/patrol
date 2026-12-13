package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/app"
	"patrol/internal/card"
	"patrol/internal/patrol"
)

const (
	rebasePolls = 40
	rebaseWait  = 3 * time.Second
)

// MRCmd is `patrol mr`.
type MRCmd struct {
	Show   MRShow   `cmd:"" default:"withargs" help:"the task's MRs as JSON lines: state, pipeline, approvals, open threads (todo: mine to answer, waiting: the author's), local tip"`
	Rebase MRRebase `cmd:"" write:"" help:"has GitLab rebase a task's MR and waits; patrol then follows the branch"`
}

// MRShow is `mr KEY`.
type MRShow struct {
	Key TaskKey `arg:"" help:"task key"`
}

// Run prints the task's MRs.
func (c *MRShow) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return printTaskMRs(k.Context, a, string(c.Key))
}

func printTaskMRs(ctx context.Context, a *app.App, key string) error {
	mrs, err := a.Watcher.Fetch(ctx, key)
	if err != nil {
		return err
	}

	return printLines(mrs)
}

// MRRebase is `mr rebase`.
type MRRebase struct {
	URL MRURL `arg:"" help:"MR URL"`
}

// Run rebases the MR on GitLab.
func (c *MRRebase) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return mrRebase(k.Context, a, k.caller(), string(c.URL))
}

// mrRebase has GitLab rebase a task's MR and waits for it; patrol's follow then syncs the worktree.
func mrRebase(ctx context.Context, a *app.App, who caller, url string) error {
	key, row, err := mrTaskRow(ctx, a, url)
	if err != nil {
		return err
	}

	mr, err := a.GitLab.MR(ctx, url)
	if err != nil {
		return err
	}

	if why := mr.RebaseWhy(); why != "" {
		return exitError{fmt.Errorf("not rebasing %s: %s", url, why), exitUsage}
	}

	err = a.GitLab.Rebase(ctx, url)
	if err != nil {
		return err
	}

	err = a.Tasks.LogAs(ctx, key, "rebase", who.actor(), row.Repo+" "+row.Branch+" "+url)
	if err != nil {
		return err
	}

	failed, err := a.GitLab.RebaseWait(ctx, url, mr.SHA, mr.MergeError, rebaseWait, rebasePolls)
	if err != nil {
		return err
	}

	if failed != "" {
		return rebaseRefused(ctx, a, url, failed)
	}

	fmt.Println("rebased on GitLab; patrol follows the branch")

	return nil
}

// rebaseRefused hands GitLab's refusal to the part holding the MR; the error says where the case went.
func rebaseRefused(ctx context.Context, a *app.App, url, failed string) error {
	held, err := a.Patrol.RebaseFailed(ctx, url, failed)

	switch {
	case held && err == nil:
		return fmt.Errorf("GitLab could not rebase: %s; the part went back to code", failed)
	case errors.Is(err, patrol.ErrRebaseForeman):
		return fmt.Errorf("GitLab could not rebase: %s; the foreman decides", failed)
	case err != nil:
		return fmt.Errorf("GitLab could not rebase: %s; handing it to the part failed: %w", failed, err)
	}

	return fmt.Errorf("GitLab could not rebase: %s", failed)
}

// mrTaskRow is the task and row the MR at url belongs to; the last match wins.
func mrTaskRow(ctx context.Context, a *app.App, url string) (string, card.Row, error) {
	cards, err := a.Cards.Load(ctx)
	if err != nil {
		return "", card.Row{}, err
	}

	var row card.Row

	key := ""

	for i := range cards {
		c := &cards[i]

		for _, r := range c.Worktrees {
			if r.URL == url {
				key, row = c.Key, r
			}
		}
	}

	if key == "" {
		return "", card.Row{}, exitError{fmt.Errorf("%s belongs to no task", url), exitUsage}
	}

	return key, row, nil
}
