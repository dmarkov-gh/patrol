package patrol

import (
	"context"
	"os"
	"slices"
	"strings"

	"patrol/internal/confine"
	"patrol/internal/dashboard"
	"patrol/internal/engine"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/settingrows"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// settingRowsHost is the settingrows.Host over p.
type settingRowsHost struct{ p *Patrol }

func (h settingRowsHost) Steps(ctx context.Context, issue int64) ([]tracker.Step, error) {
	if h.p.tracker == nil {
		return nil, nil
	}

	return h.p.tracker.Steps(ctx, issue, 0)
}

func (h settingRowsHost) IssueTree(ctx context.Context, issue int64) (dir, state string, err error) {
	return h.p.issueTree(ctx, issue)
}

func (h settingRowsHost) Go(ctx context.Context, name string, fn func()) {
	h.p.goGuarded(ctx, &h.p.sup, name, supervise.Cut, fn)
}

func (h settingRowsHost) PushProposals() { h.p.Push(keyProposals) }

func (h settingRowsHost) ReadBox() (*confine.Box, error) { return h.p.readBox() }

func (h settingRowsHost) Errorf(ctx context.Context, key, format string, args ...any) {
	h.p.board.Errorf(ctx, key, format, args...)
}

func (h settingRowsHost) Root() string { return h.p.paths.Root }

// SetSettingReads has a config.yml proposal shown as settings; set it before the loop.
func (p *Patrol) SetSettingReads(r settingrows.SettingReads) {
	p.settings.Wire(r, settingRowsHost{p}, settingrows.Limits{Build: gateBuildTimeout, Judge: gateJudgeTimeout})
}

// proposedChanges are the settings the proposal pr of view v changes in the site's config.yml, nil for another file.
func (p *Patrol) proposedChanges(ctx context.Context, pr *proposal.Proposal, v *proposal.View) *web.ProposalChanges {
	if p.settings.View == nil || v.Data == nil || pr.Target != proposal.Plain || !p.siteConfig(pr) {
		return nil
	}

	return p.settings.Changes(ctx, pr.Issue, v.Old, v.Data)
}

// issueTree is the issue's worktree, or the root checkout once its land removed the worktree.
func (p *Patrol) issueTree(ctx context.Context, issue int64) (dir, state string, err error) {
	if p.runner == nil {
		return "", "", settingrows.ErrTreeBusy
	}

	wt := p.runner.Worktree(issue)

	if _, serr := os.Stat(wt); serr == nil {
		state, err = laneState(ctx, wt)

		return wt, state, err
	}

	head, err := proc.Git(ctx, p.paths.Root, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}

	dirty, err := proc.Git(ctx, p.paths.Root, "status", "--porcelain", "--", "app")

	return p.paths.Root, strings.TrimSpace(head) + " " + dirty, err
}

// laneState is the HEAD of the worktree at wt and the tree of all its files, its index unwritten; an unmerged file is
// settingrows.ErrTreeBusy.
func laneState(ctx context.Context, wt string) (string, error) {
	unmerged, err := proc.UnmergedStages(ctx, wt)
	if err != nil {
		return "", err
	}

	if len(unmerged) > 0 {
		return "", settingrows.ErrTreeBusy
	}

	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	tree, err := engine.ScratchTree(ctx, wt)

	return strings.TrimSpace(head) + " " + strings.TrimSpace(tree), err
}

// RecordSettings is what the apply of a config.yml proposal keeps of the change from old to data.
func (p *Patrol) RecordSettings(_ context.Context, old, data []byte) (string, error) {
	if p == nil {
		return "", settingrows.ErrNoSettings
	}

	return p.settings.Record(old, data)
}

// writtenChanges are the settings the apply of pr stored, nil for none.
func (p *Patrol) writtenChanges(ctx context.Context, pr *proposal.Proposal) (*web.ProposalChanges, error) {
	var (
		text string
		err  error
	)

	if pr.Target == proposal.Plain && p.siteConfig(pr) {
		text, err = p.proposals.AppliedSettings(ctx, pr.ID)
	}

	if err != nil || text == "" {
		return nil, err
	}

	return settingrows.Applied(pr.ID, text)
}

// waitingChanges are the applied config.yml proposals with a key that waits for a reload, as settingrows.Waiting says.
func (p *Patrol) waitingChanges(ctx context.Context) (list []*proposal.Proposal, changes map[int64]*web.ProposalChanges, err error) {
	if p.board == nil || p.diskView == nil || p.proposals == nil {
		return nil, nil, nil
	}

	var keys []string

	p.board.View(func(b *dashboard.Board) { keys = slices.Clone(b.ConfigPending) })

	if len(keys) == 0 {
		return nil, nil, nil
	}

	disk, err := p.diskView()
	if err != nil {
		return nil, nil, nil //nolint:nilerr // an unreadable config.yml marks nothing
	}

	applied, err := p.proposals.List(ctx, proposal.Filter{States: []proposal.State{proposal.Applied}})
	if err != nil {
		return nil, nil, err
	}

	return settingrows.Waiting(disk, keys, applied, func(pr *proposal.Proposal) (*web.ProposalChanges, error) {
		return p.writtenChanges(ctx, pr)
	})
}
