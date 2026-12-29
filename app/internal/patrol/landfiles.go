package patrol

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/config"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/repocfg"
)

var errFileMoved = errors.New("changed since the coder proposed it")

const (
	namesWait = time.Minute // bounds one run of the names check
	namesText = "text"      // the names check's mode that reads stdin
)

// landNames is namesRun bounded by namesWait.
func (p *Patrol) landNames(ctx context.Context, mode, arg string) error {
	ctx, cancel := context.WithTimeout(ctx, namesWait)
	defer cancel()

	return p.namesRun(ctx, mode, arg)
}

// namesRun runs the root checkout's names check, never the lane's: mode "commit" takes a sha, "text" feeds arg to stdin.
func (p *Patrol) namesRun(ctx context.Context, mode, arg string) error {
	args := []string{mode}
	if mode != namesText {
		args = append(args, arg)
	}

	script := filepath.Join(p.paths.Root, "scripts", "jobs", "security", "local-names")
	cmd := exec.CommandContext(ctx, script, args...)
	cmd.Dir = p.paths.Root
	cmd.WaitDelay = time.Second

	if mode == namesText {
		cmd.Stdin = strings.NewReader(arg)
	}

	out, err := cmd.Output()
	if err == nil {
		return nil
	}

	lines := strings.TrimSpace(string(out))
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && lines != "" {
		return &issueflow.NamesError{Lines: lines}
	}

	return fmt.Errorf("local-names %s: %w", mode, err)
}

// landCheck refuses the land of an issue whose file outside git changed since it was proposed, or fails its check; the
// worktree's build checks config.yml. A values card is not the land's.
func (p *Patrol) landCheck(ctx context.Context, issue int64, wt string) error {
	list, err := p.issueFiles(ctx, issue, proposal.Waiting)
	if err != nil {
		return err
	}

	for _, pr := range list {
		if left, lerr := p.cardLeft(ctx, issue, pr); lerr != nil {
			return lerr
		} else if left {
			continue
		}

		if moved, cerr := pr.Moved(); moved {
			return cmpErr(cerr, fmt.Errorf("%s %w", pr.Display(), errFileMoved))
		}

		data, cerr := p.proposals.Content(ctx, pr)
		if cerr != nil {
			return cerr
		}

		if cerr = p.checkFile(ctx, pr, wt, data); cerr != nil {
			return fmt.Errorf("%s: %w", pr.Display(), cerr)
		}
	}

	return nil
}

func (p *Patrol) checkFile(ctx context.Context, pr *proposal.Proposal, wt string, data []byte) error {
	if !p.siteConfig(pr) {
		if check := p.proposalHooks(pr).Check; check != nil {
			return check(ctx, pr, data)
		}

		return nil
	}

	check := p.buildCheck
	if check == nil {
		check = config.BuildCheck
	}

	return check(ctx, filepath.Join(wt, "app"), data)
}

func (p *Patrol) siteConfig(pr *proposal.Proposal) bool {
	return p.paths != nil && pr.Root == p.paths.Root && pr.Path == proposal.ConfigFile
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}

	return otherwise
}

// filesLanded writes the files outside git the issue's land opened; config.yml only once the installed bin/patrol, which
// the hooks of running sessions call, accepts it, a values card never. A failure leaves the proposal open.
func (p *Patrol) filesLanded(ctx context.Context, issue int64) {
	ctx = context.WithoutCancel(ctx)

	list, err := p.issueFiles(ctx, issue, proposal.Open)
	list = slices.DeleteFunc(list, func(pr *proposal.Proposal) bool { return pr.Card })

	if err != nil || len(list) == 0 {
		p.failLanded(ctx, issue, err)

		return
	}

	if slices.ContainsFunc(list, p.siteConfig) {
		unlock, lerr := issueflow.LockMain(p.paths.Work)
		if lerr != nil {
			p.failLanded(ctx, issue, lerr)

			return
		}

		defer unlock()
	}

	actx, cancel := context.WithTimeout(ctx, p.cfg.LandFilesWait)
	defer cancel()

	for _, pr := range list {
		if p.siteConfig(pr) && !p.runningAccepts(actx, issue, pr) {
			continue
		}

		p.applyLanded(actx, issue, pr)
	}

	if p.web != nil {
		p.web.Push()
	}
}

// errAfterReload is a landed config.yml the running build refuses: the binary changes only by a reload or start.
var errAfterReload = errors.New(proposal.AfterReload)

// runningAccepts tells the installed bin/patrol accepts the landed config.yml pr; a refusal leaves pr open with a note
// and is no failure: the next reload or start writes it.
func (p *Patrol) runningAccepts(ctx context.Context, issue int64, pr *proposal.Proposal) bool {
	data, err := p.proposals.Content(ctx, pr)
	if err == nil {
		err = p.checkRunning(ctx, data)
	}

	switch {
	case err == nil:
		return true
	case errors.Is(err, proc.ErrStopped) || ctx.Err() != nil:
		return false
	case errors.Is(err, config.ErrRefused):
		err = fmt.Errorf("%w: %w", errAfterReload, err)
		if ferr := p.proposals.Fail(ctx, pr.ID, err.Error()); ferr != nil {
			p.failLanded(ctx, issue, errors.Join(err, ferr))
		} else {
			p.board.Sayf("#%d: bin/patrol does not take the landed config.yml yet; the next reload or start writes it", issue)
		}

		return false
	}

	p.failLanded(ctx, issue, errors.Join(err, p.proposals.Fail(ctx, pr.ID, err.Error())))

	return false
}

// checkRunning has the installed bin/patrol load data as config.yml.
func (p *Patrol) checkRunning(ctx context.Context, data []byte) error {
	if p.runningCheck != nil {
		return p.runningCheck(ctx, data)
	}

	return config.CheckWith(ctx, filepath.Join(p.paths.Root, "bin", "patrol"), data)
}

// writePendingConfig writes what pendingConfig lists for the build at staged; the caller holds the main lock. record is
// the apply's Hooks.Record, nil on a database without the migrations.
func (p *Patrol) writePendingConfig(ctx context.Context, staged string,
	record func(ctx context.Context, old, data []byte) (string, error),
) error {
	list, _, err := p.pendingConfig(ctx, staged)
	if err != nil {
		return err
	}

	check := func(ctx context.Context, _ *proposal.Proposal, data []byte) error {
		return config.CheckWith(ctx, staged, data)
	}

	for _, pr := range list {
		old, seen, cerr := proposal.Current(pr.Root, pr.Path)
		if cerr != nil {
			return fmt.Errorf("write config.yml: %w", cerr)
		}

		hooks := proposal.Hooks{Record: record, Check: check}

		switch {
		case pr.Setting != "":
			hooks.Applied = p.appliedAt(pr, old)
		case !pr.Card:
			seen = pr.Base
		}

		if _, err = p.proposals.Apply(ctx, pr.ID, seen, hooks); err != nil {
			return fmt.Errorf("write the pending config.yml: %w", err)
		}

		if pr.Issue == 0 {
			p.board.Sayf("wrote the config.yml proposal %d", pr.ID)
		} else {
			p.board.Sayf("wrote the config.yml of #%d", pr.Issue)
		}
	}

	return nil
}

// recoverRuns writes the pending entries before the runner resumes a step that reads them.
func (p *Patrol) recoverRuns(ctx context.Context) {
	p.writePendingEntries(ctx)
	p.reportRefusedConfig(ctx)
	p.runner.Recover(ctx)
}

// reportRefusedConfig fails each landed config.yml the started build still refuses.
func (p *Patrol) reportRefusedConfig(ctx context.Context) {
	list, err := p.landedConfigs(ctx)
	if err != nil {
		p.failLanded(ctx, 0, err)

		return
	}

	for _, pr := range list {
		data, err := p.proposals.Content(ctx, pr)
		if err != nil {
			p.failLanded(ctx, pr.Issue, err)

			continue
		}

		cctx, cancel := context.WithTimeout(ctx, p.cfg.LandFilesWait)
		err = p.checkRunning(cctx, data)
		stopped := errors.Is(err, proc.ErrStopped) || cctx.Err() != nil

		cancel()

		if !stopped && errors.Is(err, config.ErrRefused) {
			p.failLanded(ctx, pr.Issue, errors.Join(err, p.proposals.Fail(ctx, pr.ID, err.Error())))
		}
	}
}

// writePendingEntries writes each repositories.yaml a land left open that this build accepts.
func (p *Patrol) writePendingEntries(ctx context.Context) {
	if p.proposals == nil || p.paths == nil {
		return
	}

	list, err := p.proposals.List(ctx, proposal.Filter{States: []proposal.State{proposal.Open}})
	if err != nil {
		p.failLanded(ctx, 0, err)

		return
	}

	for _, pr := range list {
		// A land decides the proposal it opens; a direct one is the user's to apply.
		if pr.Target != proposal.Local || pr.Root != p.paths.Local || pr.Path != repocfg.EntriesFile ||
			pr.Issue == 0 || pr.DecidedAt == 0 {
			continue
		}

		if moved, _ := pr.Moved(); moved {
			continue
		}

		p.writePendingEntry(ctx, pr)
	}
}

func (p *Patrol) writePendingEntry(ctx context.Context, pr *proposal.Proposal) {
	unlock, err := issueflow.LockMain(p.paths.Work)
	if err != nil {
		p.failLanded(ctx, pr.Issue, err)

		return
	}

	defer unlock()

	ctx, cancel := context.WithTimeout(ctx, p.cfg.LandFilesWait)
	defer cancel()

	p.applyLanded(ctx, pr.Issue, pr)
}

// applyLanded writes one file of the land; one whose check a stop cut stays open without a failure.
func (p *Patrol) applyLanded(ctx context.Context, issue int64, pr *proposal.Proposal) {
	hooks := p.proposalHooks(pr)
	hooks.Running = nil // only the user's Apply leaves a write to the reload

	_, err := p.proposals.Apply(ctx, pr.ID, pr.Base, hooks)
	if err != nil && !errors.Is(err, proc.ErrStopped) {
		p.failLanded(ctx, issue, errors.Join(err, p.proposals.Fail(ctx, pr.ID, err.Error())))
	}
}

func (p *Patrol) failLanded(ctx context.Context, issue int64, err error) {
	if err != nil && p.board != nil {
		p.board.Failf(
			ctx, "files-land",
			"#%d files after the land: %v; press Apply or Reject under Files for you on the issue's page", issue, err,
		)
	}
}

// issueFiles is the issue's proposals of files outside git in state.
func (p *Patrol) issueFiles(ctx context.Context, issue int64, state proposal.State) ([]*proposal.Proposal, error) {
	if p.proposals == nil {
		return nil, nil
	}

	list, err := p.proposals.List(ctx, proposal.Filter{Issue: issue, States: []proposal.State{state}})

	var out []*proposal.Proposal

	for _, pr := range list {
		if pr.Target == proposal.Plain {
			out = append(out, pr)
		}
	}

	return out, err
}
