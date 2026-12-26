package rollouts

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"time"

	"patrol/sdk"
	"patrol/sdk/page"
	sdkrollouts "patrol/sdk/rollouts"
)

// Host is the facts and actions the module takes from the core.
type Host interface {
	page.Boards
	Live(feature string) bool
	RunNow(ids ...string)
	Releaser() *sdkrollouts.Releaser
	LoadCards(ctx context.Context) ([]sdkrollouts.Card, error)
	// RolloutChat says o has a conversation the user can open.
	RolloutChat(o *sdkrollouts.Rollout) bool
	// SetEvery sets the next interval of job.
	SetEvery(job string, d time.Duration)
	// PaceDeploys stores the next interval of job, a deploy job, and starts the others when a deploy begins.
	PaceDeploys(ctx context.Context, job string)
	// SetRolloutPublisher gives the core's release commands the publication of the rollouts.
	SetRolloutPublisher(fn func(context.Context) error)
}

// Config is the parts the module reads.
type Config struct {
	Rollouts *sdkrollouts.Repository
}

// Rollouts is the module over a host.
type Rollouts struct {
	h Host
	c Config
}

// New is the module over h, its publication handed to h.
func New(h Host, c Config) *Rollouts {
	r := &Rollouts{h: h, c: c}
	h.SetRolloutPublisher(r.Publish)

	return r
}

// Module is Declaration with the jobs' runs set.
func (r *Rollouts) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		sdk.JobRolloutChecks: r.refreshRolloutChecks,
		sdk.JobDeployedRefs:  r.refreshDeployedRefs,
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	return m
}

// Publish puts the rollouts on the board.
func (r *Rollouts) Publish(ctx context.Context) error {
	_, err := r.publishRollouts(ctx)

	return err
}

func (r *Rollouts) refreshRolloutChecks(ctx context.Context) error {
	var running map[string]map[string][]sdkrollouts.Runs

	r.h.Board().View(func(n *page.Board) { running = n.Running })

	now := time.Now()
	err := r.h.Releaser().CheckRollouts(ctx, now, !r.h.Live(Name), running)

	list, lerr := r.publishRollouts(ctx)
	if lerr == nil {
		r.h.SetEvery(sdk.JobRolloutChecks, r.h.Releaser().RolloutEvery(list, now))
	}

	r.h.PaceDeploys(ctx, sdk.JobRolloutChecks)

	return errors.Join(err, lerr)
}

func (r *Rollouts) publishRollouts(ctx context.Context) ([]*sdkrollouts.Rollout, error) {
	list, err := r.c.Rollouts.List(ctx)
	if err != nil {
		return list, err
	}

	chats := map[int64]bool{}

	for _, o := range list {
		if r.h.RolloutChat(o) {
			chats[o.ID] = true
		}
	}

	same := false

	r.h.Board().View(func(n *page.Board) {
		same = reflect.DeepEqual(n.Rollouts, list) && maps.Equal(n.RolloutChats, chats)
	})

	if !same {
		r.h.Board().Update(func(n *page.Board) { n.Rollouts, n.RolloutChats = list, chats })
	}

	return list, err
}

// refreshDeployedRefs publishes what each env runs of the services of the listed MRs and of the cards, and the task runs.
func (r *Rollouts) refreshDeployedRefs(ctx context.Context) error {
	cards, cerr := r.h.LoadCards(ctx)

	var (
		prev    map[string][]page.RunsRow
		running map[string]map[string][]sdkrollouts.Runs
	)

	r.h.Board().View(func(n *page.Board) { prev, running = n.TaskRuns, n.Running })

	out, runs, err := r.h.Releaser().Running(ctx, cards, r.boardServices(cards), prev)

	setRunning := !reflect.DeepEqual(running, out)
	setRuns := cerr == nil && !reflect.DeepEqual(prev, runs)

	if setRunning || setRuns {
		r.h.Board().Update(func(n *page.Board) {
			if setRunning {
				n.Running = out
			}

			if setRuns {
				n.TaskRuns = runs
			}
		})
	}

	if setRunning {
		r.h.RunNow(sdk.JobReleaseRows, sdk.JobRolloutChecks)
	}

	r.h.PaceDeploys(ctx, sdk.JobDeployedRefs)

	return errors.Join(cerr, err)
}

// boardServices are the services of the listed MRs and releases and of the cards' tasks.
func (r *Rollouts) boardServices(cards []sdkrollouts.Card) map[string]bool {
	services := map[string]bool{}

	r.h.Board().View(func(n *page.Board) {
		for i := range n.MRs {
			services[sdkrollouts.ServiceOf(n.MRs[i].Name)] = true
		}

		for i := range n.Releases {
			services[sdkrollouts.ServiceOf(n.Releases[i].Name)] = true
		}
	})

	for i := range cards {
		for _, svc := range sdkrollouts.CardServices(&cards[i]) {
			services[svc] = true
		}
	}

	return services
}
