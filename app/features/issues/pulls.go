package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/sdk/journal"
	"patrol/sdk/selfrelease"
	"patrol/sdk/tracker"
)

// checkPulls journals the open pull requests of patrol's GitHub repository when they differ from the last journaled ones.
func (i *Issues) checkPulls(ctx context.Context) error {
	pulls, err := selfrelease.Pulls(ctx, i.gh, i.c.Root)
	if errors.Is(err, selfrelease.ErrNotGitHub) {
		return nil
	}

	if err != nil {
		return err
	}

	seen := i.pullsSeen(ctx, pulls)

	last, err := lastPulls(ctx, i.h.Store(Name).Read())
	if err != nil || slices.Equal(last, pulls) {
		return errors.Join(seen, err)
	}

	_, err = journal.Record(context.WithoutCancel(ctx), i.h.Store(Name).Write(), &journal.Event{Kind: kindPulls,
		Actor: tracker.RolePatrol, Text: fmt.Sprintf("open pull requests: %d", len(pulls)), Payload: journal.JSON(pulls)})

	return errors.Join(seen, err)
}

// pullsSeen tells the runner the head and check of each open pull request.
func (i *Issues) pullsSeen(ctx context.Context, pulls []selfrelease.Pull) error {
	var errs []error

	for k := range pulls {
		r := &pulls[k]
		if err := i.h.PullSeen(ctx, r.Number, r.Head, selfrelease.PullCheck(r.Check)); err != nil {
			errs = append(errs, fmt.Errorf("pull request #%d: %w", r.Number, err))
		}
	}

	return errors.Join(errs...)
}

// takePull files the pull request of patrol's GitHub repository as an issue, reviewed and then put to the user.
func (i *Issues) takePull(ctx context.Context, number string) error {
	n, err := strconv.Atoi(strings.TrimSpace(number))
	if err != nil || n <= 0 {
		return fmt.Errorf("%w %q", errBadArg, number)
	}

	push, err := selfrelease.CanPush(ctx, i.gh, i.c.Root)
	if err != nil {
		return err
	}

	if !push {
		return fmt.Errorf("%w: #%d needs your push right on origin; without it the commit reaches no release and the pull "+
			"request never closes", selfrelease.ErrPull, n)
	}

	return i.h.TakePull(ctx, n)
}

// lastPulls is the newest journaled list, nil with none.
func lastPulls(ctx context.Context, db journal.Querier) ([]selfrelease.Pull, error) {
	events, err := journal.List(ctx, db, &journal.Query{Kinds: []string{kindPulls}, Limit: 1, Newest: true})
	if err != nil || len(events) == 0 {
		return nil, err
	}

	var pulls []selfrelease.Pull
	if err = json.Unmarshal(events[0].Payload, &pulls); err != nil {
		return nil, fmt.Errorf("journaled pull requests: %w", err)
	}

	return pulls, nil
}

// pullsBlock is the open pull requests of the last check, each with the issue that takes it; a failed read leaves the rest.
func (i *Issues) pullsBlock(ctx context.Context) (any, error) {
	own := i.h.Store(Name)
	if own == nil {
		return []PatrolPull(nil), nil
	}

	// A request that goes away must not raise a read alert.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), blockReadWait)
	defer cancel()

	pulls, err := lastPulls(ctx, own.Read())
	board := i.h.BoardTracker()

	var items []tracker.PullItem
	if err == nil && len(pulls) > 0 && board != nil {
		items, err = board.PullItems(ctx)
	}

	rows := make([]PatrolPull, 0, len(pulls))

	for k := range pulls {
		r := &pulls[k]
		row := PatrolPull{Number: r.Number, Title: r.Title, Author: r.Author, URL: r.URL, Check: r.Check}

		if at := slices.IndexFunc(items, func(it tracker.PullItem) bool { return it.Number == r.Number }); at >= 0 {
			err = errors.Join(err, takenPull(ctx, board, &row, &items[at], r.Head))
		}

		row.Take = r.Push && row.Issue == 0
		rows = append(rows, row)
	}

	i.h.ReadFailed(keyPulls, labeled("pull requests", err))

	return rows, nil
}

// takenPull fills row from the pull request's newest issue; one that closed unlanded, or landed another head, leaves it
// free to take.
func takenPull(ctx context.Context, board *tracker.Store, row *PatrolPull, it *tracker.PullItem, head string) error {
	item := tracker.Item{State: it.State}
	if !item.Open() && (it.SHA == "" || it.Head != head) {
		return nil
	}

	row.Issue, row.State, row.Step, row.Result, row.SHA = it.Item, string(it.State), it.Step, it.Result, it.SHA

	if it.State != tracker.StateAsking {
		return nil
	}

	asks, err := board.Asks(ctx, it.Item)

	for k := range asks {
		if a := &asks[k]; a.Answered == 0 {
			row.Stuck = !slices.ContainsFunc(a.Options, func(o tracker.Option) bool {
				return o.Action == tracker.ActApprove || o.Action == tracker.ActLand
			})
		}
	}

	return err
}
