package patrol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"

	"patrol/internal/features"
	"patrol/internal/partflow"
	"patrol/internal/proposal"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// SetProposals sets the store of the files sessions propose and the hooks of each target.
func (p *Patrol) SetProposals(s *proposal.Store, hooks func(*proposal.Proposal) proposal.Hooks) {
	p.proposals, p.proposalHooks = s, hooks

	if p.runner != nil {
		p.runner.SetProposals(s)
	}
}

// patchKey is a proposal against one state of its file; its patch does not change while both stay.
type patchKey struct {
	id      int64
	current string
	card    bool // a card is merged onto the file, not written over it
}

type patchCache struct {
	mu  sync.Mutex
	m   map[patchKey]*proposal.View
	now map[patchKey]settingNow
}

// settingNow is a recommendation's key in effect and, for an open one, why Apply would refuse it.
type settingNow struct{ value, refusal string }

// valueNow reads settingNow of the file whose hash is current, once per such file.
func (c *patchCache) valueNow(h proposal.Hooks, pr *proposal.Proposal, current string) (value, refusal string, err error) {
	k := patchKey{pr.ID, current, pr.Card}

	c.mu.Lock()
	v, ok := c.now[k]
	c.mu.Unlock()

	if ok {
		return v.value, v.refusal, nil
	}

	data, sum, err := proposal.Current(pr.Root, pr.Path)
	if err != nil {
		return "", "", err
	}

	if v.value, err = h.ValueIn(data, pr.Setting); err != nil {
		return "", "", err
	}

	if pr.State == proposal.Open {
		_, _, err = h.Set(data, pr.Setting, pr.Recommendation.Value, pr.Recommendation.Entry)

		switch {
		case errors.Is(err, proposal.ErrOtherSetting):
			v.refusal = err.Error()
		case err != nil:
			return "", "", err
		}
	}

	if sum != current {
		return v.value, v.refusal, nil
	}

	c.mu.Lock()
	if c.now == nil || len(c.now) > 200 {
		c.now = map[patchKey]settingNow{}
	}

	c.now[k] = v
	c.mu.Unlock()

	return v.value, v.refusal, nil
}

func (c *patchCache) view(ctx context.Context, s *proposal.Store, pr *proposal.Proposal) (*proposal.View, error) {
	_, cur, err := proposal.Current(pr.Root, pr.Path)
	if err != nil {
		return nil, err
	}

	k := patchKey{pr.ID, cur, pr.Card}

	c.mu.Lock()
	v, ok := c.m[k]
	c.mu.Unlock()

	if ok {
		out := *v
		out.Proposal = pr

		return &out, nil
	}

	v, err = s.View(ctx, pr)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	if c.m == nil || len(c.m) > 200 {
		c.m = map[patchKey]*proposal.View{}
	}

	c.m[k] = v
	c.mu.Unlock()

	return v, nil
}

// proposalRows are the live proposals f selects, each with its patch against the file now.
func (p *Patrol) proposalRows(ctx context.Context, f proposal.Filter) ([]web.Proposal, error) {
	if p.proposals == nil {
		return nil, nil
	}

	list, err := p.proposals.List(ctx, f)
	if err != nil {
		return nil, err
	}

	out := make([]web.Proposal, 0, len(list))

	for _, pr := range list {
		out = append(out, p.proposalRow(ctx, pr))
	}

	return out, nil
}

// recommended is what the agent that wrote pr says of it, nil for a proposal that is no recommendation.
func (p *Patrol) recommended(pr *proposal.Proposal) *web.ProposalSetting {
	r := pr.Recommendation
	if r == nil {
		return nil
	}

	key, _ := p.setting(pr.Setting)

	return &web.ProposalSetting{Agent: r.Agent, Key: pr.Setting, Doc: key.Doc, Value: r.Value, Why: r.Why,
		Reading: r.Reading, Expect: r.Expect, Risk: r.Risk, ReadAfter: r.ReadAfter}
}

// switchProposal is the row of a switch recommendation: the value in effect and to come and the page command that sets it.
func (p *Patrol) switchProposal(ctx context.Context, pr *proposal.Proposal) web.Proposal {
	row := baseRow(pr)
	row.Setting = p.recommended(pr)

	feature, sw, ok := p.modules().Advised(pr.Setting)
	if !ok || row.Setting == nil {
		row.Error = "the switch " + pr.Setting + " takes no recommendation; reject it"

		return row
	}

	s := row.Setting
	s.Doc = sw.Doc

	if i := slices.IndexFunc(sw.Values, func(c features.Choice) bool { return c.Value == s.Value }); i >= 0 {
		s.Command, s.Args = sw.Values[i].Command, sw.Values[i].Args
	}

	if s.Command == "" {
		row.Error = "no command sets " + pr.Setting + " to " + s.Value + "; reject it"

		return row
	}

	now, err := sw.InEffect(ctx)
	if err != nil {
		row.Error = err.Error()

		return row
	}

	s.Now = now
	row.Changes = &web.ProposalChanges{Rows: []web.SettingChange{{Feature: feature, Was: now,
		Key: sw.Key, Value: s.Value, Builtin: sw.Default, Doc: sw.Doc, Store: sw.Store, Set: true,
		Default: s.Value == sw.Default, Live: true}}}

	return row
}

func (p *Patrol) proposalRow(ctx context.Context, pr *proposal.Proposal) web.Proposal {
	if pr.IsSwitch() {
		return p.switchProposal(ctx, pr)
	}

	row := baseRow(pr)
	row.Setting = p.recommended(pr)

	v, err := p.patches.view(ctx, p.proposals, pr)
	if err != nil {
		row.Error = err.Error()

		return row
	}

	if row.Setting != nil {
		if row.Setting.Now, row.Error, err = p.patches.valueNow(p.proposalHooks(pr), pr, v.Current); err != nil {
			row.Error = err.Error()

			return row
		}
	}

	row.Current, row.Stale, row.Held, row.Patch = v.Current, v.Stale, v.Held, v.Patch
	row.Changes = p.proposedChanges(ctx, pr, v)

	if row.Conflict = v.Conflict; v.Conflict {
		row.Error = v.Reason
	}

	if pr.Card && pr.State == proposal.Open {
		row.Failed = pr.Note
	}

	if len(row.Patch) > p.cfg.MaxPatch {
		row.Cut = true
		row.Patch = row.Patch[:p.cfg.MaxPatch] + "\n(cut: `scripts/patrol proposal show " + strconv.FormatInt(pr.ID, 10) +
			"` prints it all, `scripts/patrol proposal apply " + strconv.FormatInt(pr.ID, 10) + "` applies it)\n"
	}

	return row
}

// issueProposals are the issue's waiting, open and applied proposals as rows of its Changes, with the patch of the
// files outside git joined (the live diff, or the one their apply stored); a row with its settings keeps its own patch.
func (p *Patrol) issueProposals(ctx context.Context, id int64) (rows []web.Proposal, patch string, err error) {
	if p.proposals == nil {
		return nil, "", nil
	}

	_, waiting, err := p.waitingChanges(ctx)
	if err != nil {
		return nil, "", err
	}

	list, err := p.proposals.List(ctx, proposal.Filter{
		Issue: id, States: []proposal.State{proposal.Waiting, proposal.Open, proposal.Applied},
	})
	if err != nil {
		return nil, "", err
	}

	for _, pr := range list {
		var row web.Proposal

		switch {
		case pr.Target != proposal.Plain:
			if pr.State == proposal.Applied {
				row = baseRow(pr)
			} else {
				row = p.proposalRow(ctx, pr)
			}

			row.File = pr.Display()
		case pr.State == proposal.Applied:
			row = p.appliedRow(ctx, pr, waiting[pr.ID])
		default:
			row = p.proposalRow(ctx, pr)
		}

		if pr.State == proposal.Open {
			row.Failed = pr.Note
		}

		if pr.Target == proposal.Plain {
			row.File = proposal.Label(pr.Display())
			if row.Changes == nil {
				patch = joinPatches(patch, row.Patch)
				row.Patch = ""
			}
		}

		rows = append(rows, row)
	}

	return rows, patch, nil
}

func baseRow(pr *proposal.Proposal) web.Proposal {
	return web.Proposal{
		ID: pr.ID, Owner: pr.Owner(), Author: pr.Author, Target: string(pr.Target), Repo: pr.Repo, Branch: pr.Branch,
		Path: pr.Display(), Why: pr.Why, State: string(pr.State), Note: pr.Note, At: pr.CreatedAt, Delete: pr.Deletes(),
		Card: pr.Card, Agreed: pr.AgreedAt != 0,
	}
}

// appliedRow is an applied proposal with the patch and the settings its apply stored; waiting are those settings with
// what waits for a reload marked, nil when nothing does.
func (p *Patrol) appliedRow(ctx context.Context, pr *proposal.Proposal, waiting *web.ProposalChanges) web.Proposal {
	row := baseRow(pr)
	row.Setting = p.recommended(pr)

	if row.Changes = waiting; waiting == nil {
		written, err := p.writtenChanges(ctx, pr)
		if err != nil {
			row.Error = err.Error()

			return row
		}

		row.Changes = written
	}

	patch, err := p.proposals.AppliedPatch(ctx, pr.ID)
	if err != nil {
		row.Error = err.Error()

		return row
	}

	row.Patch = patch

	return row
}

// proposalBoard puts the live proposals on the board and the applied ones that wait for a reload.
func (p *Patrol) proposalBoard(ctx context.Context, d *web.Dashboard) error {
	rows, err := p.proposalRows(ctx, proposal.Filter{})

	applied, waiting, werr := p.waitingChanges(ctx)
	for _, pr := range applied {
		rows = append(rows, p.appliedRow(ctx, pr, waiting[pr.ID]))
	}

	d.Proposals, err = rows, errors.Join(err, werr)

	open := 0

	for i := range rows {
		if rows[i].State == string(proposal.Open) && !rows[i].Agreed {
			open++
		}
	}

	if p.board != nil {
		p.board.SetFiles(open)
	}

	return err
}

// refuseProposed refuses a ship, post or land answer on a part with an open proposal on its worktree.
func (p *Patrol) refuseProposed(ctx context.Context, id int64, action string) error {
	if p.proposals == nil || action != tracker.ActShip && action != tracker.ActPost && action != tracker.ActLand {
		return nil
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindPart || i.Task == "" {
		return nil
	}

	list, err := p.proposals.List(ctx, proposal.Filter{Task: i.Task, States: []proposal.State{proposal.Open}})
	if err != nil {
		return err
	}

	if open, _ := partflow.CountProposals(list, &i); open > 0 {
		return fmt.Errorf("#%d has a proposed file open on its branch; apply or reject it first", id)
	}

	return nil
}

// TellOwner tells the task's planner what the user decided, or journals it once the task is past design.
func (p *Patrol) TellOwner(ctx context.Context, pr *proposal.Proposal, text string) error {
	if pr.Task == "" {
		return nil
	}

	if p.tasks != nil {
		stage, err := p.tasks.Stage(ctx, pr.Task)
		if err == nil && (stage == tasks.StageParts || stage == tasks.StageRelease || stage == tasks.StageDone) {
			return p.tasks.Log(ctx, pr.Task, kindSession, text)
		}
	}

	say := p.sessions.Say
	if p.say != nil {
		say = p.say
	}

	_, err := say(ctx, pr.Task, patrolName, text)

	return err
}
