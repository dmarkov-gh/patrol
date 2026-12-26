package arearun

import (
	"context"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/areamsg"
	"patrol/internal/bus"
	"patrol/internal/flow"
	"patrol/internal/leader"
	"patrol/internal/tracker"
)

// Tick settles the area runs that ended and, with start, starts what each idle area has waiting.
func (r *Runner) Tick(ctx context.Context, start bool) error {
	busy, err := r.SettleRuns(ctx)
	r.acts.PushLoad(ctx)

	if err != nil {
		return err
	}

	if err = r.st.Runs().Bus().Deliver(ctx); err != nil || !start {
		return err
	}

	err = r.StartRuns(ctx, busy)
	r.acts.PushLoad(ctx)

	return err
}

// StartRuns starts what each idle area has waiting; deep passes run at most area_parallel at once, answers and
// calls at once.
func (r *Runner) StartRuns(ctx context.Context, busy map[string]string) error {
	deep := 0

	for _, kind := range busy {
		if kind == area.KindDeep {
			deep++
		}
	}

	cfg := r.cfg()

	for i := range cfg.Areas {
		a := &cfg.Areas[i]
		if busy[a.Agent] != "" || r.lim.Held(r.lim.Profile(a.Agent)) != "" {
			continue
		}

		kind, err := r.StartIdle(ctx, a, deep >= cfg.AreaParallel)
		if err != nil {
			return err
		}

		if kind == area.KindDeep {
			deep++
		}
	}

	return nil
}

// StartIdle starts what the area has waiting, no deep pass while deepFull; it returns the kind it started.
func (r *Runner) StartIdle(ctx context.Context, a *area.Area, deepFull bool) (string, error) {
	kind, msgs, err := r.NextRun(ctx, a)
	if err != nil || kind == "" || kind == area.KindDeep && deepFull {
		return "", err
	}

	if r.AutoRunHeld(a.Agent, kind) {
		return "", nil
	}

	return kind, r.StartRun(ctx, a, kind, msgs)
}

// AutoRunHeld says a run patrol starts by itself, not one the user's message asks for, waits because the feature the
// agent serves is turned off.
func (r *Runner) AutoRunHeld(agent, kind string) bool {
	return kind != area.KindMessage && r.featureOff(agent)
}

// featureOff says the feature the agent serves is turned off, which holds a bug hunt too.
func (r *Runner) featureOff(agent string) bool {
	return r.feat.SwitchedBy(r.feat.Manifest().OwnerOfAgent(agent)) != ""
}

// SettleRuns ends the open runs that finished; it returns the kind of each agent's run that still goes on.
func (r *Runner) SettleRuns(ctx context.Context) (map[string]string, error) {
	open, err := r.st.Runs().Open(ctx)
	if err != nil {
		return nil, err
	}

	busy := map[string]string{}

	for i := range open {
		ended, serr := r.SettleRun(ctx, &open[i])
		if serr != nil {
			return nil, serr
		}

		if !ended {
			busy[open[i].Area] = open[i].Kind
		}
	}

	return busy, nil
}

// NextRun is the agent's waiting messages, else job failures, else a queued deep request, of a held leader only the
// user's, else one bug hunt; it closes stale `needs you` rows.
func (r *Runner) NextRun(ctx context.Context, a *area.Area) (string, []area.Message, error) {
	if err := r.st.Runs().HandRefused(ctx, a.Agent); err != nil {
		return "", nil, err
	}

	people, failures, hunts, err := r.Waiting(ctx, r.st.Runs(), a.Agent, true)
	if err != nil {
		return "", nil, err
	}

	if len(people) > 0 || r.featureOff(a.Agent) {
		hunts = nil
	}

	if r.Batching(a.Agent, people, time.Now()) {
		people = nil
	}

	var (
		queued []bus.DeepRow
		held   bool
	)

	if len(people)+len(failures) == 0 {
		if queued, err = r.st.Runs().QueuedDeep(ctx, a.Agent); err != nil {
			return "", nil, err
		}

		queued = dueDeep(queued, time.Now().Unix())
		held = len(queued) > 0 && r.DeepHeld(ctx, a.Agent) != ""
	}

	switch kind := pickRun(people, failures, queued, held); {
	case kind == area.KindMessage:
		return kind, people, nil
	case kind == area.KindCall:
		return kind, failures, nil
	case len(queued) == 0 && len(hunts) > 0:
		return area.KindMessage, hunts[:1], nil
	default:
		return kind, nil, nil
	}
}

// oneLandCheck keeps the first after-land or after-reload check of msgs, none beside a triage; the rest stay queued.
func oneLandCheck(msgs []area.Message) []area.Message {
	taken := slices.ContainsFunc(msgs, func(m area.Message) bool {
		_, triage := bus.TriageItem(m.Body)

		return triage
	})

	return slices.DeleteFunc(msgs, func(m area.Message) bool {
		if !tracker.IsAfter(m.CheckBind) {
			return false
		}

		drop := taken
		taken = true

		return drop
	})
}

// dueDeep drops the deep requests a run cannot take at now.
func dueDeep(rows []bus.DeepRow, now int64) []bus.DeepRow {
	return slices.DeleteFunc(rows, func(r bus.DeepRow) bool { return r.NotBefore > now })
}

// pickRun is the kind of run the dispatcher starts for the waiting messages and queued deep requests, "" for none; a
// held leader's deep request counts only from the user.
func pickRun(people, failures []area.Message, deep []bus.DeepRow, held bool) string {
	switch {
	case len(people) > 0:
		return area.KindMessage
	case len(failures) > 0:
		return area.KindCall
	case slices.ContainsFunc(deep, func(r bus.DeepRow) bool { return !held || r.Sender == bus.SubscriberUser }):
		return area.KindDeep
	}

	return ""
}

// Waiting splits the agent's queued messages that need a run into people's, job failures and bug hunts, read through runs;
// forRun takes what the next run does: it closes the stale `needs you` rows, else only left out, and thins the checks.
func (r *Runner) Waiting(
	ctx context.Context, runs *area.Runs, agent string, forRun bool,
) (people, failures, hunts []area.Message, err error) {
	queued, err := runs.Messages(ctx, agent, queuedMax, true)
	if err != nil {
		return nil, nil, nil, err
	}

	// Before the History cut, else dropped checks fill it and hide the triage behind them.
	if forRun {
		queued = oneLandCheck(queued)
	}

	queued = slices.DeleteFunc(queued, func(m area.Message) bool {
		_, hunt := bus.HuntID(m.Author, m.Body)
		if hunt {
			hunts = append(hunts, m)
		}

		return hunt
	})

	for i := range queued {
		if len(people)+len(failures) >= areabrief.History {
			break
		}

		if queued[i].ReadsOnly() {
			continue
		}

		if r.staleNeedsYou(ctx, agent, &queued[i]) {
			if forRun {
				if serr := runs.Supersede(ctx, queued[i].ID); serr != nil {
					return nil, nil, nil, serr
				}
			}

			continue
		}

		if _, ok := bus.JobRun(queued[i].Author); ok {
			failures = append(failures, queued[i])
		} else {
			people = append(people, queued[i])
		}
	}

	return people, failures, hunts, nil
}

// staleNeedsYou says m is patrol's `needs you` to the steward or foreman that a later step superseded.
func (r *Runner) staleNeedsYou(ctx context.Context, agent string, m *area.Message) bool {
	if agent != area.Steward && agent != leader.Foreman || m.Author != patrolName {
		return false
	}

	item, ok := areamsg.NeedsYouItem(m.Body)

	return ok && r.st.Messages().NeedsYouStale(ctx, item, m.At)
}

// Batching holds a set of batchable messages until its batch end.
func (r *Runner) Batching(agent string, msgs []area.Message, now time.Time) bool {
	end, ok := r.batchEnd(agent, msgs)

	return ok && now.Before(end)
}

// batchEnd is when the quiet window of a set below areabrief.History of the mechanic's, steward's or foreman's batchable
// messages, subscription ones included, ends, shorter for a leader's "needs you"; false for a set that runs at once.
func (r *Runner) batchEnd(agent string, msgs []area.Message) (time.Time, bool) {
	leads := slices.Contains([]string{area.Steward, leader.Foreman}, agent)
	batchers := []string{areabrief.Mechanic, area.Steward, leader.Foreman}

	if len(msgs) == 0 || len(msgs) >= areabrief.History || !slices.Contains(batchers, agent) {
		return time.Time{}, false
	}

	if slices.ContainsFunc(msgs, func(m area.Message) bool { return !batchable(agent, &m) }) {
		return time.Time{}, false
	}

	cfg := r.cfg()
	quiet, limit := cfg.BatchQuiet, cfg.BatchMax
	oldest, newest := msgs[0].At, msgs[0].At

	for i := range msgs {
		oldest, newest = min(oldest, msgs[i].At), max(newest, msgs[i].At)

		if leads && strings.Contains(msgs[i].Body, needsYouMark) {
			quiet, limit = cfg.NeedsQuiet, cfg.NeedsMax
		}
	}

	end, capped := time.Unix(newest, 0).Add(quiet), time.Unix(oldest, 0).Add(limit)
	if capped.Before(end) {
		end = capped
	}

	return end, true
}

func batchable(agent string, m *area.Message) bool {
	if _, triage := bus.TriageItem(m.Body); triage {
		return false
	}

	if agent == areabrief.Mechanic {
		return m.Author == bus.SubAuthor
	}

	if (agent == leader.Foreman || agent == area.Steward) && m.Author == bus.SubAuthor {
		return true
	}

	urgent := []string{flow.ReasonBuildFailed, flow.ReasonThreadsAnswered, flow.ReasonSortReworked}

	return m.Author == patrolName && !areamsg.UserComment.MatchString(m.Body) &&
		!slices.ContainsFunc(urgent, func(r string) bool { return strings.Contains(m.Body, r) })
}
