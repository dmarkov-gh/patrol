package patrol

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const redesignClose = "the redesign left it out"

// approveDesign files, amends and closes parts as the pending design of `KEY [HASH]` says, takes their instructions, ends
// the planner at its turn end and closes its open question; a HASH approves only the split it names.
func (p *Patrol) approveDesign(ctx context.Context, arg string) error {
	key, hash, _ := strings.Cut(strings.TrimSpace(arg), " ")

	d, diff, err := p.approvable(ctx, key)

	gone := errors.Is(err, tasks.ErrNoDesign)
	if gone && hash == "" {
		return nil
	}

	if gone || err == nil && hash != "" && hash != tasks.DesignHash(d, &diff) {
		return fmt.Errorf("%w: the design changed; read it again", tracker.ErrState)
	}

	if err != nil {
		return err
	}

	if len(d.Tasks) > 0 {
		return p.approveEpicDesign(ctx, key, d)
	}

	if len(diff.File) > 0 {
		if _, err = p.tracker.FileParts(ctx, key, userName, diff.File); err != nil {
			return err
		}
	}

	var errs []error

	for k := range diff.Amend {
		errs = append(errs, p.amendPart(ctx, diff.Amend[k].ID, &diff.Amend[k].Spec))
	}

	for _, id := range diff.Close {
		errs = append(errs, p.closePart(ctx, id))
	}

	if err = errors.Join(errs...); err != nil {
		p.stepExited()

		return err
	}

	specs := append([]tracker.PartSpec{}, diff.File...)
	for k := range diff.Amend {
		specs = append(specs, diff.Amend[k].Spec)
	}

	errs = append(errs, p.takeInstructions(ctx, key, specs), p.tellJiraDrift(ctx, key, len(diff.Amend) > 0))

	if err = p.tasks.ClearDesign(ctx, key, "approved: "+diff.String()); err != nil {
		return errors.Join(append(errs, err)...)
	}

	errs = append(errs, p.stopAndCloseAsk(ctx, key))
	p.stepExited()

	return errors.Join(errs...)
}

// approveEpicDesign clears an epic's design of tasks, closes the open question and has the planner create the tasks; it
// files no part and leaves the planner running.
func (p *Patrol) approveEpicDesign(ctx context.Context, key string, d *tasks.Design) error {
	if err := p.tasks.ClearDesign(ctx, key, fmt.Sprintf("approved: %d tasks", len(d.Tasks))); err != nil {
		return err
	}

	names := make([]string, len(d.Tasks))
	for k := range d.Tasks {
		names[k] = d.Tasks[k].Name
	}

	errs := []error{p.tasks.CloseAsks(ctx, key)}

	if _, err := p.sessions.Say(ctx, key, patrolName, epicTasksText(key, names)); err != nil {
		errs = append(errs, err)
	} else {
		p.journal(ctx, kindPatrol, key, fmt.Sprintf("asked the planner to create the %d approved tasks of the epic", len(d.Tasks)))
	}

	p.stepExited()

	return errors.Join(errs...)
}

func epicTasksText(key string, names []string) string {
	return fmt.Sprintf("The user approved the design of epic %s: tasks %s. Create each under %s through the Jira MCP from "+
		"`_work/tasks/%s/design.json`, with one `Blocks` link per `after` edge; keep the existing children. Then run "+
		"`scripts/patrol epic sync %s` and commit the card.", key, strings.Join(names, ", "), key, key, key)
}

// pendingView is a waiting design and its diff as the page shows them.
func pendingView(d *tasks.Design, diff *tasks.DesignDiff) web.PendingDesign {
	out := web.PendingDesign{Parts: d.Parts, Amend: make([]int64, 0, len(diff.Amend)), Close: diff.Close,
		Tasks: designTasks(d), Hash: tasks.DesignHash(d, diff)}
	for k := range diff.File {
		out.File = append(out.File, diff.File[k].Name)
	}

	for k := range diff.Amend {
		out.Amend = append(out.Amend, diff.Amend[k].ID)
	}

	return out
}

// designViews are the waiting designs of list by task key; an unreadable one is left out and its error returned.
func (p *Patrol) designViews(ctx context.Context, list []tasks.Task) (map[string]web.PendingDesign, error) {
	out := map[string]web.PendingDesign{}

	var errs []error

	for k := range list {
		t := &list[k]
		if t.Stage == nil || *t.Stage != tasks.StageDesign {
			continue
		}

		waits, err := p.designWaits(ctx, t.Key)
		if err != nil || !waits {
			errs = append(errs, err)

			continue
		}

		d, diff, err := p.tasks.PendingDesign(ctx, t.Key)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		out[t.Key] = pendingView(d, &diff)
	}

	return out, errors.Join(errs...)
}

// designTasks are an epic design's tasks as the task page shows them.
func designTasks(d *tasks.Design) []web.DesignTask {
	out := make([]web.DesignTask, 0, len(d.Tasks))

	for k := range d.Tasks {
		x := &d.Tasks[k]
		out = append(out, web.DesignTask{Name: x.Name, Summary: x.Summary, Description: x.Description, After: x.After})
	}

	return out
}

func epicCardFile(p *Patrol, key string) string {
	return filepath.Join(p.paths.Work, "tasks", "epics", key, "epic.md")
}

// tellJiraDrift tells the planner once that an amending redesign left the Jira description behind the card's Scope.
func (p *Patrol) tellJiraDrift(ctx context.Context, key string, amended bool) error {
	if !amended {
		return nil
	}

	c, err := p.cards.Read(ctx, key)
	if err != nil {
		p.journal(ctx, kindPatrol, key, "Jira drift not checked: "+oneLine(err.Error()))

		return nil
	}

	if !p.cards.JiraDrift(&c) {
		return nil
	}

	if _, err = p.sessions.Say(ctx, key, patrolName, jiraResyncText(key)); err != nil {
		return err
	}

	p.journal(ctx, kindPatrol, key, "asked the planner to resync the Jira description after the redesign")

	return nil
}

func jiraResyncText(key string) string {
	return fmt.Sprintf("The approved redesign of %s changed its parts while the Jira description lags the card's Scope. "+
		"Offer the description at the next gate, then run `scripts/patrol task set %s jira-synced`.", key, key)
}

// stopAndCloseAsk stops the task, then closes its open question: a waiting the planner reads the stop first, and a failed stop
// leaves the question open.
func (p *Patrol) stopAndCloseAsk(ctx context.Context, key string) error {
	if err := p.tasks.Stop(ctx, key); err != nil {
		return err
	}

	return p.tasks.CloseAsks(ctx, key)
}

// approvable is the pending design, pruned, and its diff; an open research chat or the planner's turn refuses a waiting
// design.
func (p *Patrol) approvable(ctx context.Context, key string) (*tasks.Design, tasks.DesignDiff, error) {
	if err := needs(taskKey, key); err != nil {
		return nil, tasks.DesignDiff{}, err
	}

	if err := p.tasks.ChatLock(ctx, key); err != nil {
		return nil, tasks.DesignDiff{}, err
	}

	if _, _, err := p.tasks.PendingDesign(ctx, key); err != nil {
		return nil, tasks.DesignDiff{}, err
	}

	if err := p.designHeld(ctx, key); err != nil {
		return nil, tasks.DesignDiff{}, err
	}

	if err := p.pruneDesign(ctx, key); err != nil {
		return nil, tasks.DesignDiff{}, err
	}

	return p.tasks.PendingDesign(ctx, key)
}

// designHeld refuses while the planner holds the turn: an unread user note, a run going or an open question.
func (p *Patrol) designHeld(ctx context.Context, key string) error {
	pending, err := p.sessions.Pending(ctx, key)
	if err != nil {
		return err
	}

	if slices.ContainsFunc(pending, func(e session.Event) bool { return e.Sender == userName }) {
		return fmt.Errorf("%w: the planner has an unread note", tracker.ErrState)
	}

	call, err := p.tasks.CallState(ctx, key)
	if err != nil {
		return err
	}

	if call == tasks.CallRunning || call == tasks.CallWaiting {
		return fmt.Errorf("%w: the planner is reworking the design", tracker.ErrState)
	}

	asks, err := p.tasks.Asks(ctx, key)
	if err != nil {
		return err
	}

	if len(asks) > 0 && asks[len(asks)-1].Answered == 0 {
		return fmt.Errorf("%w: answer the planner's question first", tracker.ErrState)
	}

	return nil
}

// designWaits reports whether a pending design waits for the user's approval.
func (p *Patrol) designWaits(ctx context.Context, key string) (bool, error) {
	_, _, err := p.tasks.PendingDesign(ctx, key)
	if err == nil {
		err = p.designHeld(ctx, key)
	}

	if errors.Is(err, tasks.ErrNoDesign) || errors.Is(err, tracker.ErrState) {
		return false, nil
	}

	return err == nil, err
}

// waitingDesigns are the keys of the tasks whose design waits; an unreadable one is left out and logged.
func (p *Patrol) waitingDesigns(ctx context.Context, list []tasks.Task) map[string]bool {
	out := map[string]bool{}

	for k := range list {
		t := &list[k]
		if t.Stage == nil || *t.Stage != tasks.StageDesign {
			continue
		}

		waits, err := p.designWaits(ctx, t.Key)
		if err != nil {
			p.board.Errorf(ctx, "leaders", "  leaders: %v", err)
		}

		if waits {
			out[t.Key] = true
		}
	}

	return out
}

// pruneDesign drops the closed parts' specs from the pending design and tells the planner; an untold planner does not
// stop the approval.
func (p *Patrol) pruneDesign(ctx context.Context, key string) error {
	dropped, err := p.tasks.PruneDesign(ctx, key)
	if err != nil || len(dropped) == 0 {
		return err
	}

	names := strings.Join(dropped, ", ")
	if _, err = p.sessions.Say(ctx, key, patrolName, prunedText(key, names)); err != nil {
		p.journal(ctx, kindPatrol, key, "planner not told of the dropped parts "+names+": "+oneLine(err.Error()))

		return nil
	}

	p.journal(ctx, kindPatrol, key, "told the planner the pending design dropped the closed parts "+names)

	return nil
}

func prunedText(key, names string) string {
	return fmt.Sprintf("The pending design of %s dropped the specs of parts that closed after it was stored: %s. "+
		"Their changes are not applied; if any is still needed, design it as a new part.", key, names)
}

// amendedBy reports whether the pending design of the part's task amends it.
func (p *Patrol) amendedBy(ctx context.Context, id int64) (bool, error) {
	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return false, err
	}

	if i.Task == "" {
		return false, nil
	}

	_, diff, err := p.tasks.PendingDesign(ctx, i.Task)
	if errors.Is(err, tasks.ErrNoDesign) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return slices.ContainsFunc(diff.Amend, func(a tasks.Amend) bool { return a.ID == id }), nil
}

// refuseAmended refuses a ship, land or done answer on a part the pending design amends.
func (p *Patrol) refuseAmended(ctx context.Context, id int64, action string) error {
	if action != tracker.ActShip && action != tracker.ActLand && action != tracker.ActDone {
		return nil
	}

	amended, err := p.amendedBy(ctx, id)
	if err != nil {
		return err
	}

	if amended {
		return fmt.Errorf("#%d is amended by the pending design; approve or rework it first", id)
	}

	return nil
}

// refuseAmendedAnswer refuses the ask's option key when it ships, lands or finishes a part the pending design amends.
func (p *Patrol) refuseAmendedAnswer(ctx context.Context, ask int64, key string) error {
	item, err := p.tracker.AskItem(ctx, ask)
	if err != nil {
		return err
	}

	asks, err := p.tracker.Asks(ctx, item)
	if err != nil {
		return err
	}

	for k := range asks {
		if asks[k].ID != ask {
			continue
		}

		for _, o := range asks[k].Options {
			if o.Key == key {
				return p.refuseAmended(ctx, item, o.Action)
			}
		}
	}

	return nil
}

func (p *Patrol) amendPart(ctx context.Context, id int64, spec *tracker.PartSpec) error {
	if p.runner != nil {
		return p.runner.AmendPart(ctx, id, userName, spec)
	}

	return p.tracker.AmendPart(ctx, id, userName, spec)
}

func (p *Patrol) closePart(ctx context.Context, id int64) error {
	if p.runner != nil {
		return p.runner.Close(ctx, id, redesignClose)
	}

	return p.tracker.SetState(ctx, id, userName, tracker.StateWontfix, tracker.Waiting{})
}

// takeInstructions marks the repo instructions each part carries as taken by the task in the part's repo.
func (p *Patrol) takeInstructions(ctx context.Context, key string, specs []tracker.PartSpec) error {
	if p.instructions == nil {
		return nil
	}

	var errs []error

	for k := range specs {
		for _, id := range specs[k].Instructions {
			if err := p.instructions.Take(ctx, id, key, specs[k].Repo, ""); err != nil {
				errs = append(errs, fmt.Errorf("part %s: %w", specs[k].Name, err))
			}
		}
	}

	return errors.Join(errs...)
}
