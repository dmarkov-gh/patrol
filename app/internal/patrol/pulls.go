package patrol

import (
	"context"

	"patrol/internal/selfrelease"
	"patrol/internal/tracker"
)

// PullSeen passes the head and check of an open pull request to the runner; with none it is skipped.
func (p *Patrol) PullSeen(ctx context.Context, number int, head, check string) error {
	if p.runner == nil {
		return nil
	}

	return p.runner.PullSeen(ctx, number, head, check)
}

// TakePull files pull request n as an issue.
func (p *Patrol) TakePull(ctx context.Context, n int) error { return p.runner.TakePull(ctx, n) }

// BoardTracker is the tracker a feature's board block reads.
func (p *Patrol) BoardTracker() *tracker.Store { return p.boardStore() }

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

	return &tracker.Pull{Number: h.Number, URL: h.URL, Login: h.Login, Title: h.Title, Head: h.Head,
		Check: selfrelease.PullCheck(check), AuthorName: h.AuthorName, AuthorEmail: h.AuthorEmail}, nil
}

func (r runnerPulls) Fetch(ctx context.Context, n int, head string) (string, error) {
	return selfrelease.FetchPull(ctx, r.root, n, head)
}

func (r runnerPulls) Drop(ctx context.Context, n int) error {
	return selfrelease.DropPullRefs(ctx, r.root, n)
}
