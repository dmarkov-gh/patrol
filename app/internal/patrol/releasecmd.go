package patrol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/rollouts"
)

// pickRollout runs the checks the user picked for a rollout that waits for them: arg is the rollout ID and the offsets.
func (p *Patrol) pickRollout(ctx context.Context, arg string) error {
	f := strings.Fields(arg)
	if len(f) < 2 { //nolint:mnd // the ID and an offset
		return fmt.Errorf("bad argument %q", arg)
	}

	id, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	offsets, err := p.cfg.releaseConfig().PickOffsets(f[1:])
	if err == nil {
		err = p.rollouts.Run(ctx, id, time.Now(), offsets)
	}

	if err == nil {
		p.board.Sayf("%s %s", dispatch.CmdRolloutRun, arg)
		p.journalRollout(ctx, dispatch.CmdRolloutRun, p.rolloutBefore(ctx, dispatch.CmdRolloutRun, id))
		p.republishRollouts(ctx)
	}

	return p.after(err, dispatch.JobRolloutChecks)
}

// rolloutCommand runs rollout-now, -stop, -cancel, -delete, -extend and -skip.
func (p *Patrol) rolloutCommand(ctx context.Context, cmd, arg string) error {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return fmt.Errorf("bad argument %q", arg)
	}

	before := p.rolloutBefore(ctx, cmd, id)

	switch cmd {
	case dispatch.CmdRolloutNow:
		err = p.rollouts.RunNow(ctx, id, time.Now())
	case dispatch.CmdRolloutSkip:
		err = p.rollouts.Skip(ctx, id, time.Now())
	case dispatch.CmdRolloutExtend:
		err = p.extendRollout(ctx, id)
	case dispatch.CmdRolloutStop:
		err = rollouts.Stop(ctx, p.rollouts, p.sessions, id)
	case dispatch.CmdRolloutDelete:
		err = rollouts.Delete(ctx, p.rollouts, p.sessions, id)
	default:
		err = rollouts.Cancel(ctx, p.rollouts, p.sessions, id)
	}

	// The job takes seconds over the clusters; until then the row would keep its buttons.
	if err == nil {
		p.board.Sayf("%s %d", cmd, id)
		p.journalRollout(ctx, cmd, before)
		err = p.settleFailedRollout(ctx, cmd, before)

		p.republishRollouts(ctx)
	}

	return p.after(err, dispatch.JobRolloutChecks)
}

// mergeTagAt is where merge takes its optional tag: after the MR link and the head.
const mergeTagAt = 2

// argDraft is mr-draft's flag.
const argDraft = "draft"

// releaseCommand runs a release step on an MR.
func (p *Patrol) releaseCommand(ctx context.Context, cmd string, args []string) error {
	return p.releaseAs(ctx, cmd, args, func(ctx context.Context) { p.journalRelease(ctx, cmd, args) })
}

// releaseAs is releaseCommand with journal noting the success.
func (p *Patrol) releaseAs(ctx context.Context, cmd string, args []string, journal func(context.Context)) error {
	if len(args) == 0 || !mrURL.MatchString(args[0]) || !p.releaseArity(cmd, args) {
		return fmt.Errorf("bad arguments %q", strings.Join(args, " "))
	}

	link := args[0]
	act := map[string]func() error{
		"stage":            func() error { return p.release.DeployStage(ctx, link) },
		dispatch.CmdRebase: func() error { return p.release.Rebase(ctx, link) },
		dispatch.CmdMerge:  func() error { return p.release.MergeAndTag(ctx, link, args[1], tagArg(args, mergeTagAt)) },
		dispatch.CmdTag: func() error {
			return p.release.TagMerged(ctx, link, tagArg(args, 1), len(args) == 2 && args[1] == dispatch.CmdMinor)
		},
		dispatch.CmdProd:        func() error { return p.release.DeployProd(ctx, link, args[len(args)-1]) },
		dispatch.CmdMRDraft:     func() error { return p.setMRDraft(ctx, link, slices.Contains(args[1:], argDraft)) },
		dispatch.CmdMRReviewers: func() error { return p.setMRReviewers(ctx, link, namesArg(args)) },
	}[cmd]

	err := act()
	if err == nil {
		p.board.Sayf("%s %s: done", cmd, link)
		journal(ctx)
	}

	// Past a reload's hold too, else the row offers the done step until the exec.
	for _, id := range []string{dispatch.JobMRFlows, dispatch.JobReleaseRows} {
		_ = p.sched.RunThrough(id)
	}

	return err
}

// setMRDraft toggles the MR's draft and has patrol's own undraft paths follow it.
func (p *Patrol) setMRDraft(ctx context.Context, link string, draft bool) error {
	if err := p.gitlab.SetDraft(ctx, link, draft); err != nil {
		return err
	}

	err := p.tasks.UserDraft(ctx, link)
	if p.runner != nil {
		err = errors.Join(err, p.runner.UserDraft(ctx, link, draft))
	}

	return err
}

// setMRReviewers replaces the MR's reviewers with names; an unknown name changes nothing.
func (p *Patrol) setMRReviewers(ctx context.Context, link string, names []string) error {
	ids, err := forge{gitlab: p.gitlab}.userIDs(ctx, names)
	if err != nil {
		return err
	}

	err = p.gitlab.SetReviewers(ctx, link, ids)
	if err != nil {
		return err
	}

	err = p.tasks.UserReviewers(ctx, link, ids)
	if p.runner != nil {
		err = errors.Join(err, p.runner.UserReviewers(ctx, link, names))
	}

	return err
}

// namesArg is the comma list after the MR URL, nil without one.
func namesArg(args []string) []string {
	if len(args) < 2 { //nolint:mnd // the URL and the list
		return nil
	}

	return strings.FieldsFunc(args[1], func(r rune) bool { return r == ',' })
}

// tagArg is the release tag at args[at], "" when there is none or it is the word minor.
func tagArg(args []string, at int) string {
	if at >= len(args) || args[at] == dispatch.CmdMinor {
		return ""
	}

	return args[at]
}

// releaseArity checks the arguments after an MR URL: merge takes the head and an optional tag, tag a tag or minor.
func (p *Patrol) releaseArity(cmd string, args []string) bool {
	switch cmd {
	case dispatch.CmdStage, dispatch.CmdRebase:
		return len(args) == 1
	case dispatch.CmdMerge:
		return p.mergeArity(args)
	case dispatch.CmdTag:
		return len(args) == 1 || len(args) == 2 && (args[1] == dispatch.CmdMinor || p.cfg.Release.For(args[0]).Version(args[1]) != nil)
	case dispatch.CmdProd:
		return len(args) == 2 && p.cfg.Release.For(args[0]).Version(args[1]) != nil
	case dispatch.CmdMRDraft:
		return len(args) == 1 || len(args) == 2 && args[1] == argDraft
	case dispatch.CmdMRReviewers:
		return len(args) <= 2 //nolint:mnd // the URL and the list
	}

	return true
}

// mergeArity checks merge's arguments: the head, and a release tag that is a version when given.
func (p *Patrol) mergeArity(args []string) bool {
	if len(args) != mergeTagAt && len(args) != mergeTagAt+1 {
		return false
	}

	return sha.MatchString(args[1]) && (len(args) == mergeTagAt || p.cfg.Release.For(args[0]).Version(args[mergeTagAt]) != nil)
}

func (p *Patrol) extendRollout(ctx context.Context, id int64) error {
	o, err := p.rollouts.Get(ctx, id)
	if err != nil {
		return err
	}

	if !p.cfg.Release.For(o.Repo).IsTag(o.Ref) {
		return fmt.Errorf("%w: rollout %d deploys branch %s", rollouts.ErrState, id, o.Ref)
	}

	return p.rollouts.Extend(ctx, id, p.cfg.releaseConfig().LaterOffsets(), time.Now())
}
