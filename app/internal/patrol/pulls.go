package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/journal"
	"patrol/internal/selfrelease"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const keyPatrolPulls = "patrol_pulls"

// CheckPulls journals the open pull requests of patrol's GitHub repository when they differ from the last journaled ones.
func (p *Patrol) CheckPulls(ctx context.Context) error {
	return p.checkPulls(ctx, selfrelease.GH)
}

func (p *Patrol) checkPulls(ctx context.Context, run selfrelease.Runner) error {
	pulls, err := selfrelease.Pulls(ctx, run, p.paths.Root)
	if errors.Is(err, selfrelease.ErrNotGitHub) {
		return nil
	}

	if err != nil {
		return err
	}

	seen := p.pullsSeen(ctx, pulls)

	last, err := p.lastPulls(ctx)
	if err != nil || slices.Equal(last, pulls) {
		return errors.Join(seen, err)
	}

	_, err = journal.Record(context.WithoutCancel(ctx), p.db, &journal.Event{Kind: selfrelease.KindPulls, Actor: kindPatrol,
		Text: fmt.Sprintf("open pull requests: %d", len(pulls)), Payload: journal.JSON(pulls)})

	return errors.Join(seen, err)
}

// pullsSeen tells the runner the head and check of each open pull request.
func (p *Patrol) pullsSeen(ctx context.Context, pulls []selfrelease.Pull) error {
	if p.runner == nil {
		return nil
	}

	var errs []error

	for i := range pulls {
		r := &pulls[i]
		if err := p.runner.PullSeen(ctx, r.Number, r.Head, pullCheck(r.Check)); err != nil {
			errs = append(errs, fmt.Errorf("pull request #%d: %w", r.Number, err))
		}
	}

	return errors.Join(errs...)
}

// TakePull files the pull request of patrol's GitHub repository as an issue, reviewed and then put to the user.
func (p *Patrol) TakePull(ctx context.Context, number string) error {
	return p.takePull(ctx, selfrelease.GH, number)
}

func (p *Patrol) takePull(ctx context.Context, run selfrelease.Runner, number string) error {
	n, err := strconv.Atoi(strings.TrimSpace(number))
	if err != nil || n <= 0 {
		return fmt.Errorf("bad argument %q", number)
	}

	push, err := selfrelease.CanPush(ctx, run, p.paths.Root)
	if err != nil {
		return err
	}

	if !push {
		return fmt.Errorf("%w: #%d needs your push right on origin; without it the commit reaches no release and the pull "+
			"request never closes", selfrelease.ErrPull, n)
	}

	return p.runner.TakePull(ctx, n)
}

// pullCheck is the GitHub check state as the flow reads it.
func pullCheck(state string) string {
	switch state {
	case selfrelease.CheckPassed:
		return tracker.PullCheckPassed
	case selfrelease.CheckFailed:
		return tracker.PullCheckFailed
	}

	return state
}

// runnerPulls are the pull requests of the GitHub repository patrol's checkout at root comes from.
type runnerPulls struct {
	root string
	run  selfrelease.Runner
}

func (r runnerPulls) Read(ctx context.Context, n int) (*tracker.Pull, error) {
	h, err := selfrelease.ReadPull(ctx, r.run, r.root, n)
	if err != nil {
		return nil, err
	}

	check, _, err := selfrelease.Check(ctx, r.run, r.root, h.Head)
	if err != nil {
		return nil, err
	}

	return &tracker.Pull{Number: h.Number, URL: h.URL, Login: h.Login, Title: h.Title, Head: h.Head, Check: pullCheck(check),
		AuthorName: h.AuthorName, AuthorEmail: h.AuthorEmail}, nil
}

func (r runnerPulls) Fetch(ctx context.Context, n int, head string) (string, error) {
	return selfrelease.FetchPull(ctx, r.root, n, head)
}

func (r runnerPulls) Drop(ctx context.Context, n int) error {
	return selfrelease.DropPullRefs(ctx, r.root, n)
}

// lastPulls is the newest journaled list, nil with none.
func (p *Patrol) lastPulls(ctx context.Context) ([]selfrelease.Pull, error) {
	events, err := journal.List(ctx, p.readDB(), &journal.Query{Kinds: []string{selfrelease.KindPulls}, Limit: 1, Newest: true})
	if err != nil || len(events) == 0 {
		return nil, err
	}

	var pulls []selfrelease.Pull
	if err = json.Unmarshal(events[0].Payload, &pulls); err != nil {
		return nil, fmt.Errorf("journaled pull requests: %w", err)
	}

	return pulls, nil
}

// pullsBoard fills the open pull requests of the last check, each with the issue that takes it.
func (p *Patrol) pullsBoard(ctx context.Context, d *web.Dashboard) {
	pulls, err := p.lastPulls(ctx)

	var items []tracker.PullItem
	if err == nil && len(pulls) > 0 && p.boardStore() != nil {
		items, err = p.boardStore().PullItems(ctx)
	}

	for i := range pulls {
		r := &pulls[i]
		row := web.PatrolPull{Number: r.Number, Title: r.Title, Author: r.Author, URL: r.URL, Check: r.Check}

		if k := slices.IndexFunc(items, func(it tracker.PullItem) bool { return it.Number == r.Number }); k >= 0 {
			err = errors.Join(err, p.takenPull(ctx, &row, &items[k], r.Head))
		}

		row.Take = r.Push && row.Issue == 0
		d.PatrolPulls = append(d.PatrolPulls, row)
	}

	p.sectionErr(keyPatrolPulls, labeled("pull requests", err))
}

// takenPull fills row from the pull request's newest issue; one that closed unlanded, or landed another head, leaves it
// free to take.
func (p *Patrol) takenPull(ctx context.Context, row *web.PatrolPull, it *tracker.PullItem, head string) error {
	i := tracker.Item{State: it.State}
	if !i.Open() && (it.SHA == "" || it.Head != head) {
		return nil
	}

	row.Issue, row.State, row.Step, row.Result, row.SHA = it.Item, string(it.State), it.Step, it.Result, it.SHA

	if it.State != tracker.StateAsking {
		return nil
	}

	asks, err := p.boardStore().Asks(ctx, it.Item)

	for k := range asks {
		if a := &asks[k]; a.Answered == 0 {
			row.Stuck = !slices.ContainsFunc(a.Options, func(o tracker.Option) bool {
				return o.Action == tracker.ActApprove || o.Action == tracker.ActLand
			})
		}
	}

	return err
}
