package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/deputy"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// plainFiles sets the files outside git the issue's land writes and what each holds.
func (r *Runner) plainFiles(ctx context.Context, in *flow.Input) error {
	files, err := r.proposals.Files(ctx, in.Item.ID, proposal.Plain)
	in.PlainSums = make(map[string]string, len(files))

	for k := range files {
		f := &files[k]
		in.Plain = append(in.Plain, f.Shown)
		in.PlainSums[f.Shown] = fmt.Sprintf("%s delete=%t exec=%t", f.SHA, f.Delete, f.Exec)
	}

	return err
}

// movedFiles are the issue's waiting proposals of files outside git whose live file changed or is no regular file now. A
// config.yml that may stay a values card counts only once the worktree's build refused the file as it is now.
func (r *Runner) movedFiles(ctx context.Context, i *tracker.Item) ([]flow.MovedFile, error) {
	if r.proposals == nil || i.Kind != tracker.KindIssue {
		return nil, nil
	}

	list, err := r.waitingFiles(ctx, i.ID)
	if err != nil {
		return nil, err
	}

	var out []flow.MovedFile

	for _, p := range list {
		moved, merr := p.Moved()
		if merr != nil && !errors.Is(merr, proposal.ErrNotFile) {
			return nil, fmt.Errorf("proposal %d: %w", p.ID, merr)
		}

		if moved && merr == nil && r.cardable(i, p) {
			_, now, cerr := proposal.Current(p.Root, p.Path)
			if cerr != nil {
				return nil, fmt.Errorf("proposal %d: %w", p.ID, cerr)
			}

			moved = !p.Card && p.CheckedFor(p.CheckTree, now)
		}

		if moved {
			out = append(out, flow.MovedFile{Proposal: p.ID, Shown: p.Display()})
		}
	}

	return out, nil
}

// waitingFiles are the issue's waiting proposals of files outside git.
func (r *Runner) waitingFiles(ctx context.Context, id int64) ([]*proposal.Proposal, error) {
	list, err := r.proposals.List(ctx, proposal.Filter{Issue: id, States: []proposal.State{proposal.Waiting}})
	if err != nil {
		return nil, fmt.Errorf("proposals of #%d: %w", id, err)
	}

	return slices.DeleteFunc(list, func(p *proposal.Proposal) bool { return p.Target != proposal.Plain }), nil
}

// cardable says p may stay a values card after the land of i: a change of patrol's own config.yml that keeps its base.
func (r *Runner) cardable(i *tracker.Item, p *proposal.Proposal) bool {
	return p.Based && p.Setting == "" && p.Path == proposal.ConfigFile && r.paths != nil && p.Root == r.paths.Root && !i.Shape.Pull
}

// cardProposal is the issue's waiting proposal that is cardable, nil for none.
func (r *Runner) cardProposal(ctx context.Context, i *tracker.Item) (*proposal.Proposal, error) {
	if r.proposals == nil || i.Kind != tracker.KindIssue {
		return nil, nil //nolint:nilnil // nothing is proposed
	}

	list, err := r.waitingFiles(ctx, i.ID)
	if k := slices.IndexFunc(list, func(p *proposal.Proposal) bool { return r.cardable(i, p) }); k >= 0 {
		return list[k], err
	}

	return nil, err
}

// configCardOf takes the issue's config.yml out of in.Plain unless the build of in.Tree refused the file as it is now:
// ConfigPending asks that build, ConfigCard leaves the file to the user after the land.
func (r *Runner) configCardOf(ctx context.Context, in *flow.Input) error {
	in.ConfigPending, in.ConfigCard = false, false

	p, err := r.cardProposal(ctx, &in.Item)
	if p == nil || err != nil || in.Tree == "" {
		return err
	}

	_, now, err := proposal.Current(p.Root, p.Path)
	if err != nil {
		return nil //nolint:nilerr // a config.yml that is no regular file goes with the land, which refuses it
	}

	shown := p.Display()
	in.Plain = slices.DeleteFunc(slices.Clone(in.Plain), func(s string) bool { return s == shown })

	switch {
	case !p.CheckedFor(in.Tree, now):
		in.ConfigPending = true
	case p.Card:
		in.ConfigCard = true
	default:
		in.Plain = append(in.Plain, shown)
	}

	return nil
}

// startConfigCard asks the worktree's build outside the tick whether it accepts config.yml as it is now, one build
// across issues, and wakes the tick when it ends; an interrupted check runs again after a growing delay.
func (r *Runner) startConfigCard(ctx context.Context, in *flow.Input) {
	id, tree := in.Item.ID, in.Tree

	r.startAside(ctx, &r.configRuns, "config check", in, func(ctx context.Context) error { return r.configCard(ctx, id, tree) })
}

// configCard stores what the build of the lane's tree says of config.yml, unless the lane or the file changed meanwhile.
func (r *Runner) configCard(ctx context.Context, id int64, tree string) error {
	wt := r.Worktree(id)

	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	file, accepted, err := r.lands.AcceptsConfig(ctx, id, wt)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if same, serr := r.laneAsBuilt(ctx, id, head, tree); !same || serr != nil {
		return serr
	}

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	p, err := r.cardProposal(ctx, &i)
	if p == nil || err != nil {
		return err
	}

	if _, now, cerr := proposal.Current(p.Root, p.Path); cerr != nil || now != file {
		return cerr
	}

	return r.proposals.SetCheck(ctx, p.ID, tree, file, accepted)
}

// deputyPlain adds the issue's waiting files outside git to f by their shown names, all but a values card's.
func (r *Runner) deputyPlain(ctx context.Context, in *flow.Input, f *deputy.Facts) error {
	if r.proposals == nil {
		return nil
	}

	var card int64

	if in.ConfigCard {
		p, err := r.cardProposal(ctx, &in.Item)
		if err != nil {
			return err
		}

		if p != nil && p.Card && p.CheckTree == in.Tree {
			card = p.ID
		}
	}

	files, err := r.proposals.Files(ctx, in.Item.ID, proposal.Plain)
	if err != nil {
		return err
	}

	for k := range files {
		if files[k].ID != card {
			f.Plain = append(f.Plain, files[k].Shown)
		}
	}

	return nil
}
