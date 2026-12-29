package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/config"
	"patrol/internal/confine"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
)

// The notes of a consent taken back: they name no value of the file.
const (
	noteMoved   = "not written: config.yml changed since it was proposed"
	noteRefused = "not written: the new build does not take the file with this change"
)

// acceptsConfig says the worktree's build accepts the root's config.yml, whose hash is file, with every secret masked;
// one that cannot be masked or built is not accepted. An error is an interrupted check or a build that cannot be confined.
func (p *Patrol) acceptsConfig(ctx context.Context, worktree string) (file string, accepted bool, err error) {
	data, file, err := proposal.Current(p.paths.Root, proposal.ConfigFile)
	if err != nil || file == "" || p.settings.Mask == nil {
		return file, false, nil
	}

	masked, err := p.settings.Mask(data)
	if err != nil {
		return file, false, nil
	}

	dir, err := os.MkdirTemp("", "patrol-config-*")
	if err != nil {
		return file, false, fmt.Errorf("config check: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	bin, cfg := filepath.Join(dir, "patrol"), filepath.Join(dir, proposal.ConfigFile)
	if err = os.WriteFile(cfg, masked, 0o600); err != nil {
		return file, false, fmt.Errorf("config check: %w", err)
	}

	bctx, cancel := context.WithTimeout(ctx, gateBuildTimeout)
	defer cancel()

	build := p.settings.By.Build
	if build == nil {
		build = config.Build
	}

	box, err := p.readBox()
	if err != nil {
		return file, false, fmt.Errorf("config check: %w", err)
	}

	check := p.settings.By.Check
	if check == nil {
		check = p.checkBy
	}

	if err = build(bctx, filepath.Join(worktree, "app"), bin); err == nil {
		err = check(bctx, bin, config.Worktree(box), cfg)
	}

	switch {
	case ctx.Err() != nil:
		return file, false, fmt.Errorf("config check: %w", ctx.Err())
	case errors.Is(err, proc.ErrStopped):
		return file, false, proc.ErrStopped
	case errors.Is(err, confine.ErrConfine):
		return file, false, fmt.Errorf("config check: %w", err)
	}

	return file, err == nil, nil
}

// checkBy has the build at bin load the file cfg as config.yml.
func (p *Patrol) checkBy(ctx context.Context, bin string, from config.Origin, cfg string) error {
	_, err := config.RunBuild(ctx, bin, p.paths.Root, from, nil, "config", "check", "-f", cfg)

	return err
}

// CheckRunning has the installed bin/patrol load data as config.yml; config.ErrRefused when it refuses it.
func (p *Patrol) CheckRunning(ctx context.Context, data []byte) error {
	return p.checkRunning(ctx, data)
}

// cardLeft says the land of the issue leaves its waiting config.yml pr to the user; one whose build has not judged the
// file as it is now is issueflow.ErrStale.
func (p *Patrol) cardLeft(ctx context.Context, issue int64, pr *proposal.Proposal) (bool, error) {
	if !p.siteConfig(pr) || !pr.Based || pr.Setting != "" {
		return false, nil
	}

	if p.tracker != nil {
		i, err := p.tracker.Get(ctx, issue)
		if err != nil {
			return false, err
		}

		if i.Shape.Pull {
			return false, nil
		}
	}

	_, now, err := proposal.Current(pr.Root, pr.Path)
	if err != nil {
		return false, nil //nolint:nilerr // a config.yml that is no regular file is refused with the other files
	}

	if !pr.CheckedFor(pr.CheckTree, now) {
		return false, fmt.Errorf("%w: its build has not checked %s as it is now", issueflow.ErrStale, pr.Display())
	}

	return pr.Card, nil
}

// openConfigs are the open proposals of the root's config.yml, oldest first.
func (p *Patrol) openConfigs(ctx context.Context) ([]*proposal.Proposal, error) {
	if p.proposals == nil || p.paths == nil {
		return nil, nil
	}

	list, err := p.proposals.List(ctx, proposal.Filter{States: []proposal.State{proposal.Open}})
	if err != nil {
		return nil, err
	}

	slices.SortFunc(list, func(a, b *proposal.Proposal) int { return cmp.Compare(a.ID, b.ID) })

	return slices.DeleteFunc(list, func(pr *proposal.Proposal) bool { return pr.Target != proposal.Plain || !p.siteConfig(pr) }), nil
}

// landedConfigs are the open proposals of the root's config.yml that go with a land, not moved since, oldest first: no
// values card, and none with the user's consent.
func (p *Patrol) landedConfigs(ctx context.Context) ([]*proposal.Proposal, error) {
	list, err := p.openConfigs(ctx)

	return slices.DeleteFunc(list, func(pr *proposal.Proposal) bool {
		// A land decides the proposal it opens; a direct one is never written without the user's consent.
		if pr.Card || pr.AgreedAt != 0 || pr.Issue == 0 || pr.DecidedAt == 0 {
			return true
		}

		moved, _ := pr.Moved()

		return moved
	}), err
}

// pendingConfig is what a reload or start writes into config.yml by the build at built, in order, and the file after it:
// the landed files, then the changes the user agreed to. A consent that no longer fits is taken back.
func (p *Patrol) pendingConfig(ctx context.Context, built string) (list []*proposal.Proposal, data []byte, err error) {
	landed, err := p.landedConfigs(ctx)
	if err != nil {
		return nil, nil, err
	}

	open, err := p.openConfigs(ctx)
	if len(open) == 0 || err != nil {
		return nil, nil, err
	}

	data, cur, err := proposal.Current(p.paths.Root, proposal.ConfigFile)
	if err != nil {
		return nil, nil, err
	}

	for _, pr := range landed {
		content, cerr := p.proposals.Content(ctx, pr)
		if cerr != nil {
			return nil, nil, cerr
		}

		if pr.Base != cur || p.checkRunning(ctx, content) == nil || config.CheckWith(ctx, built, content) != nil {
			continue
		}

		list, data, cur = append(list, pr), content, pr.SHA
	}

	if err = ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("check the landed config.yml: %w", err)
	}

	for _, pr := range open {
		// The hooks of a recommendation are not set at a start: a reload writes it.
		if pr.AgreedAt == 0 || pr.Setting != "" && p.proposalHooks == nil {
			continue
		}

		next, note, aerr := p.agreedConfig(ctx, built, pr, data, cur)
		if note != "" {
			aerr = p.proposals.DropConsent(ctx, pr.ID, note)
			p.board.Sayf("config.yml proposal %d: %s; decide it again in Your move", pr.ID, note)
		}

		if aerr != nil {
			return nil, nil, aerr
		}

		if note == "" {
			list, data, cur = append(list, pr), next, proposal.Sum(next)
		}
	}

	return list, data, nil
}

// agreedConfig is the file data, of the hash cur, with the change of pr the user agreed to; note is why it is not
// written.
func (p *Patrol) agreedConfig(ctx context.Context, built string, pr *proposal.Proposal, data []byte, cur string) (
	next []byte, note string, err error,
) {
	if !pr.Card && pr.Setting == "" && pr.Base != cur {
		return nil, noteMoved, nil
	}

	next, err = p.proposals.Render(ctx, pr, data, cur != "")

	switch {
	case ctx.Err() != nil:
		return nil, "", fmt.Errorf("render proposal %d: %w", pr.ID, ctx.Err())
	case errors.Is(err, proposal.ErrConflict), errors.Is(err, config.ErrEdit), errors.Is(err, proposal.ErrGone):
		return nil, noteMoved, nil
	case err != nil:
		return nil, "", err
	}

	switch err = config.CheckWith(ctx, built, next); {
	case errors.Is(err, config.ErrRefused):
		return nil, noteRefused, nil
	case err != nil:
		return nil, "", fmt.Errorf("proposal %d: %w", pr.ID, err)
	}

	return next, "", nil
}

// appliedAt is the Applied hook of the recommendation pr with the value the file old holds; nil for none.
func (p *Patrol) appliedAt(pr *proposal.Proposal, old []byte) func(context.Context, *sql.Tx, *proposal.Proposal, string) error {
	own := p.proposalHooks(pr)
	if own.Applied == nil {
		return nil
	}

	was, _ := own.ValueIn(old, pr.Setting)

	return func(ctx context.Context, tx *sql.Tx, pr *proposal.Proposal, _ string) error {
		return own.Applied(ctx, tx, pr, was)
	}
}

// settleCards starts the after:land checks of each landed issue whose values card is written, and closes those of a
// rejected card with the user's reason.
func (p *Patrol) settleCards(ctx context.Context) {
	if p.proposals == nil {
		return
	}

	list, err := p.proposals.SettledCards(ctx)
	errs, closed := []error{err}, 0

	for _, pr := range list {
		if pr.State == proposal.Applied {
			errs = append(errs, p.areaRuns().ArmLanded(ctx, pr.Issue))

			continue
		}

		ids, derr := p.areaRuns().DropHeld(ctx, pr.Issue, pr.Note)
		errs, closed = append(errs, derr), closed+len(ids)
	}

	if err = errors.Join(errs...); err != nil {
		p.board.Errorf(ctx, "config-cards", "  checks behind a config.yml card: %v", err)
	}

	if closed > 0 {
		p.Push(keyMoves, keyAreas)
	}
}
