package patrol

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"time"

	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/rollouts"
	"patrol/internal/supervise"
	"patrol/internal/web"
)

// releaseHost is the loop as the releases see it.
type releaseHost struct{ p *Patrol }

func (h releaseHost) Sayf(format string, args ...any) { h.p.board.Sayf(format, args...) }

func (h releaseHost) Failf(ctx context.Context, key, format string, args ...any) {
	h.p.board.Failf(ctx, key, format, args...)
}

func (h releaseHost) Note(ctx context.Context, key, text string) {
	h.p.note(ctx, feedDeploy, userName, key, text)
}

func (h releaseHost) Journal(ctx context.Context, key, text string) {
	h.p.journal(ctx, kindPatrol, key, text)
}

func (h releaseHost) Mark(ctx context.Context, name string) (string, error) {
	return h.p.mark(ctx, name)
}

func (h releaseHost) SetMark(ctx context.Context, name, value string) error {
	return h.p.setMark(ctx, name, value)
}

func (h releaseHost) MarkTime(ctx context.Context, name string) (time.Time, bool, error) {
	return h.p.markTime(ctx, name)
}

func (h releaseHost) Planner(ctx context.Context, key string) string {
	return h.p.plannerTarget(ctx, key)
}

func (h releaseHost) Go(ctx context.Context, name string, fn func()) {
	h.p.goGuarded(ctx, &h.p.inflight, name, supervise.Drain, fn)
}

func (h releaseHost) PollMRs() { _ = h.p.sched.RunNow(dispatch.JobMRFlows) }

func (h releaseHost) PollRollouts() { _ = h.p.sched.RunNow(dispatch.JobRolloutChecks) }

func (h releaseHost) RolloutEvent(ctx context.Context, url string, passed bool, detail string) bool {
	return h.p.runner != nil && h.p.runner.RolloutEvent(ctx, url, passed, detail)
}

func (h releaseHost) RolloutSkipped(ctx context.Context, url, detail string) bool {
	return h.p.runner != nil && h.p.runner.RolloutSkipped(ctx, url, detail)
}

func (h releaseHost) RebaseFailed(ctx context.Context, url, failed string) (bool, error) {
	held, err := h.p.RebaseFailed(ctx, url, failed)
	if err != nil && !errors.Is(err, ErrRebaseForeman) {
		h.p.board.Errorf(ctx, "rebase", "  %s: rebase failed: %v", url, err)
	}

	return held, err
}

func (h releaseHost) OpenRollouts(ctx context.Context) ([]release.RolloutWait, error) {
	if h.p.runner == nil {
		return nil, nil
	}

	waits, err := h.p.runner.RolloutWaits(ctx)
	out := make([]release.RolloutWait, len(waits))

	for k, w := range waits {
		out[k] = release.RolloutWait{Task: w.Task, URL: w.MR, Repo: w.Repo, SHA: w.SHA}
	}

	return out, err
}

func (h releaseHost) Workspace() string { return h.p.workspace }

// refreshReleaseRows publishes every merged MR of a card that prod does not run yet.
func (p *Patrol) refreshReleaseRows(ctx context.Context) error {
	var running map[string]map[string][]release.Runs

	p.board.View(func(n *dashboard.Board) { running = n.Running })

	rels, holds, noted, err := p.release.CheckReleases(ctx, running)
	if rels == nil {
		return err
	}

	same := false

	p.board.View(func(n *dashboard.Board) {
		same = reflect.DeepEqual(n.Releases, rels) && reflect.DeepEqual(n.Holds, holds)
	})

	if !same {
		p.board.Update(func(n *dashboard.Board) {
			n.Releases = rels
			n.Holds = holds
		})
	}

	// The MRs run hands the notes to the HQs.
	if noted {
		_ = p.sched.RunNow(dispatch.JobMRFlows)
	}

	return err
}

func (p *Patrol) refreshRolloutChecks(ctx context.Context) error {
	var running map[string]map[string][]release.Runs

	p.board.View(func(n *dashboard.Board) { running = n.Running })

	now := time.Now()
	err := p.release.CheckRollouts(ctx, now, !p.live(p.manifest.OwnerOfJob(dispatch.JobRolloutChecks)), running)

	list, lerr := p.publishRollouts(ctx)
	if lerr == nil {
		p.jobs[dispatch.JobRolloutChecks].every.Store(int64(p.release.RolloutEvery(list, now)))
	}

	return errors.Join(err, lerr)
}

func (p *Patrol) publishRollouts(ctx context.Context) ([]*rollouts.Rollout, error) {
	list, err := p.rollouts.List(ctx)
	if err != nil {
		return list, err
	}

	chats := map[int64]bool{}

	for _, o := range list {
		if _, ok := p.rolloutConversation(o); ok {
			chats[o.ID] = true
		}
	}

	same := false

	p.board.View(func(n *dashboard.Board) {
		same = reflect.DeepEqual(n.Rollouts, list) && maps.Equal(n.RolloutChats, chats)
	})

	if !same {
		p.board.Update(func(n *dashboard.Board) { n.Rollouts, n.RolloutChats = list, chats })
	}

	return list, err
}

// refreshDeployedRefs publishes what each env runs of the services of the listed MRs and of the cards, and the task runs.
func (p *Patrol) refreshDeployedRefs(ctx context.Context) error {
	cards, cerr := p.cards.Load(ctx)

	var (
		prev    map[string][]web.RunsRow
		running map[string]map[string][]release.Runs
	)

	p.board.View(func(n *dashboard.Board) { prev, running = n.TaskRuns, n.Running })

	out, runs, err := p.release.Running(ctx, cards, p.boardServices(cards), prev)

	setRunning := !reflect.DeepEqual(running, out)
	setRuns := cerr == nil && !reflect.DeepEqual(prev, runs)

	if setRunning || setRuns {
		p.board.Update(func(n *dashboard.Board) {
			if setRunning {
				n.Running = out
			}

			if setRuns {
				n.TaskRuns = runs
			}
		})
	}

	if setRunning {
		_ = p.sched.RunNow(dispatch.JobReleaseRows)
		_ = p.sched.RunNow(dispatch.JobRolloutChecks)
	}

	return errors.Join(cerr, err)
}

// boardServices are the services of the listed MRs and releases and of the cards' tasks.
func (p *Patrol) boardServices(cards []card.Card) map[string]bool {
	services := map[string]bool{}

	p.board.View(func(n *dashboard.Board) {
		for i := range n.MRs {
			services[release.ServiceOf(n.MRs[i].Name)] = true
		}

		for i := range n.Releases {
			services[release.ServiceOf(n.Releases[i].Name)] = true
		}
	})

	for i := range cards {
		for _, svc := range release.CardServices(&cards[i]) {
			services[svc] = true
		}
	}

	return services
}

// rolloutBefore is the rollout a command the feed notes acts on, read before a delete drops its task links.
func (p *Patrol) rolloutBefore(ctx context.Context, cmd string, id int64) *rollouts.Rollout {
	if rolloutVerbs()[cmd] == "" {
		return nil
	}

	o, _ := p.rollouts.Get(ctx, id)

	return o
}

func rolloutVerbs() map[string]string {
	return map[string]string{
		dispatch.CmdRolloutStop: "stopped", dispatch.CmdRolloutDelete: "deleted", dispatch.CmdRolloutCancel: "cancelled",
		dispatch.CmdRolloutRun: "scheduled checks of", dispatch.CmdRolloutSkip: "skipped",
	}
}

// journalRollout notes the user's stop, cancel, delete, pick or skip of o on each task it carries, else patrol-wide.
func (p *Patrol) journalRollout(ctx context.Context, cmd string, o *rollouts.Rollout) {
	if o == nil {
		return
	}

	verb := rolloutVerbs()[cmd]
	text := fmt.Sprintf("%s rollout %s %s %s", verb, o.Service, o.Env, o.Ref)

	done := map[string]bool{"": true}

	for _, m := range o.MRs {
		if !done[m.Key] {
			done[m.Key] = true
			p.note(ctx, feedDeploy, userName, m.Key, text)
		}
	}

	if len(done) == 1 {
		p.note(ctx, feedDeploy, userName, "", text)
	}
}

// settleFailedRollout closes the parts a cancelled or deleted failed rollout carried; before holds the links a delete dropped.
func (p *Patrol) settleFailedRollout(ctx context.Context, cmd string, before *rollouts.Rollout) error {
	verb := rolloutVerbs()[cmd]
	if cmd == dispatch.CmdRolloutStop || verb == "" || before == nil || !before.Failed() || p.runner == nil {
		return nil
	}

	reason := fmt.Sprintf("the failed rollout %s %s %s was %s by the user", before.Service, before.Env, before.Ref, verb)

	var errs []error

	for _, m := range before.MRs {
		errs = append(errs, p.runner.RolloutAbandoned(ctx, m.URL, reason))
	}

	return errors.Join(errs...)
}

// journalRelease notes a finished release command; tag notes itself, with the tag it made.
func (p *Patrol) journalRelease(ctx context.Context, cmd string, args []string) {
	name := mrwatch.NameOf(args[0])

	draft, reviewers := "marked "+name+" ready", "set no reviewer on "+name
	if len(args) > 1 {
		draft, reviewers = "marked "+name+" as draft", "set reviewers of "+name+": "+args[1]
	}

	text := map[string]string{
		dispatch.CmdStage:       "deployed " + name + " to stage",
		dispatch.CmdRebase:      "rebased " + name,
		dispatch.CmdMerge:       "merged " + name,
		dispatch.CmdProd:        "deployed " + release.MRProject(args[0]) + " " + args[len(args)-1] + " to prod",
		dispatch.CmdMRDraft:     draft,
		dispatch.CmdMRReviewers: reviewers,
	}[cmd]
	if text != "" {
		p.release.JournalMR(ctx, args[0], text)
	}
}
