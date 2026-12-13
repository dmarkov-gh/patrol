package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/config"
	"patrol/internal/proposal"
	"patrol/internal/repocfg"
)

// ProposalHooks are the check and the commit a proposal's target adds to its write.
func (a *App) ProposalHooks(p *proposal.Proposal) proposal.Hooks {
	switch p.Target {
	case proposal.Repo:
		return proposal.Hooks{Check: a.Tasks.CheckProposal, Commit: a.Tasks.CommitProposal}
	case proposal.Local:
		return proposal.Hooks{Check: a.checkLocal, Commit: a.commitLocal}
	case proposal.Plain:
		return proposal.Hooks{Check: a.checkPlain}
	case proposal.Lane:
	}

	return proposal.Hooks{Check: proposal.CheckJSON}
}

var errRoot = errors.New("not a dir patrol writes proposals in")

// ProposalRoots are the dirs a file outside git may be proposed in: patrol's root, the repos dir, ~/.claude and each
// profile's Claude dir.
func (a *App) ProposalRoots() []string {
	home, _ := os.UserHomeDir()

	return slices.Concat([]string{a.Paths.Root, a.Paths.Repos, filepath.Join(home, ".claude")}, a.Sessions.ConfigDirs())
}

// checkPlain refuses a root patrol does not write in; config.yml goes to a fresh build of main, a .json must parse.
func (a *App) checkPlain(ctx context.Context, p *proposal.Proposal, data []byte) error {
	if !slices.Contains(a.ProposalRoots(), p.Root) {
		return fmt.Errorf("%w: %s", errRoot, p.Root)
	}

	if p.Root == a.Paths.Root && p.Path == proposal.ConfigFile {
		return a.checkConfig(ctx, p, data)
	}

	return proposal.CheckJSON(ctx, p, data)
}

// checkLocal has repositories.yaml parse as the loader reads it; any other file is checked as JSON when it is one.
func (a *App) checkLocal(ctx context.Context, p *proposal.Proposal, data []byte) error {
	if p.Path == repocfg.EntriesFile && !p.Deletes() {
		_, err := repocfg.ParseEntries(data)

		return err
	}

	return proposal.CheckJSON(ctx, p, data)
}

func (a *App) commitLocal(ctx context.Context, p *proposal.Proposal) (string, error) {
	if err := a.Tasks.CommitLocal(ctx, p.Path, "Apply "+p.Path); err != nil {
		return "", err
	}

	return "committed in local/", nil
}

// checkConfig has a fresh build of main load the proposed config.yml: the build an update would start.
func (a *App) checkConfig(ctx context.Context, _ *proposal.Proposal, data []byte) error {
	return config.BuildCheck(ctx, filepath.Join(a.Paths.Root, "app"), data)
}
