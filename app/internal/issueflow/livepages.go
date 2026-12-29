package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// livePressed is how long the user's press keeps an issue's live page ahead of the others.
const livePressed = time.Hour

var errLiveSlow = errors.New("the live page did not serve in time")

// livePages is what the runner remembers of the live pages; a new one reads the rest from the locks. Under toldMu.
type livePages struct {
	view   map[int64]tracker.LivePage // of each issue that has one, up or not
	moving map[int64]*lanePrep        // each running start or stop
	delays map[int64]liveDelay
}

// liveDelay is the pause after a live page failed.
type liveDelay struct {
	until, up time.Time // up: when it last came up
	wait      time.Duration
	reason    string
}

// livePage is an issue whose live page may be up.
type livePage struct {
	id             int64
	lane           string
	up, held       bool  // held: a designer's Sketch has it
	pressed, event int64 // when the user asked for it, and the last step's end or that press
	active         int64 // event, or no end: a step runs or the press is fresh
}

func (l *livePages) set(id int64, v tracker.LivePage) {
	if l.view == nil {
		l.view = map[int64]tracker.LivePage{}
	}

	l.view[id] = v
}

// LivePages are the live pages of the issues that have one, as of the last tick.
func (r *Runner) LivePages() map[int64]tracker.LivePage {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return maps.Clone(r.live.view)
}

// liveAddress is the fixed URL of the issue's live page, up or not; empty when it never has one.
func (r *Runner) liveAddress(ctx context.Context, id int64, g *tracker.Groom) string {
	if !g.ChangesPage() {
		return ""
	}

	url, err := r.previews.LiveAddress(Lane(id))
	if err != nil {
		r.errorf(ctx, "live-page-address", err, "live page address of #%d: %v", id, err)

		return ""
	}

	return url
}

// livePageOf is the issue's live page; ok false: it has none now.
func (r *Runner) livePageOf(ctx context.Context, i *tracker.Item) (p livePage, ok bool, err error) {
	if i.Kind != tracker.KindIssue ||
		!slices.Contains([]tracker.State{tracker.StateWorking, tracker.StateAsking, tracker.StateWaiting}, i.State) {
		return p, false, nil
	}

	if _, serr := os.Stat(filepath.Join(r.Worktree(i.ID), ".git")); serr != nil {
		return p, false, nil //nolint:nilerr // an issue without a worktree
	}

	var g tracker.Groom
	if err = r.t.LatestInto(ctx, i.ID, tracker.DocGroom, &g); errors.Is(err, tracker.ErrNoDoc) {
		return p, false, nil
	} else if err != nil {
		return p, false, err
	}

	if r.liveAddress(ctx, i.ID, &g) == "" {
		return p, false, nil
	}

	steps, err := r.t.Steps(ctx, i.ID, 0)
	if err != nil {
		return p, false, err
	}

	p = livePage{id: i.ID, lane: Lane(i.ID)}

	for k := range steps {
		st := &steps[k]
		if st.Attempt != i.Attempt {
			continue
		}

		ok = ok || st.Step == tracker.StepMockup || st.Step == tracker.StepCode
		p.event = max(p.event, st.Started, st.Ended)

		if st.Ended == 0 {
			p.active = math.MaxInt64
		}
	}

	return p, ok, nil
}

// readLivePages are the live pages of the issues of list with what decides which are up.
func (r *Runner) readLivePages(ctx context.Context, list []tracker.Item) ([]livePage, error) {
	var (
		pages []livePage
		ids   []int64
	)

	for k := range list {
		p, ok, err := r.livePageOf(ctx, &list[k])
		if err != nil {
			return nil, err
		}

		if ok {
			p.up, p.held = r.previews.LivePage(p.lane) != "", r.gate.Sketching(ctx, p.id)
			pages, ids = append(pages, p), append(ids, p.id)
		}
	}

	asks, err := r.t.LivePageAsks(ctx, ids)
	if err != nil {
		return nil, err
	}

	fresh := r.now().Add(-livePressed).Unix()

	for k := range pages {
		p := &pages[k]
		if at := asks[p.id]; at > 0 {
			p.event = max(p.event, at)

			if at > fresh {
				p.pressed, p.active = at, math.MaxInt64
			}
		}

		p.active = max(p.active, p.event)
	}

	slices.SortFunc(pages, func(a, b livePage) int {
		return cmp.Or(cmp.Compare(b.active, a.active), cmp.Compare(b.pressed, a.pressed), btoi(b.up)-btoi(a.up),
			cmp.Compare(b.event, a.event), cmp.Compare(a.id, b.id))
	})

	return pages, nil
}

// keepLivePages starts and stops the live pages outside the tick, so the first issues.live_pages of list by activity
// are up. A page a Sketch has is neither started nor stopped.
func (r *Runner) keepLivePages(ctx context.Context, list []tracker.Item) {
	if !r.isReady(tracker.KindIssue) || r.flightsHeld() {
		return
	}

	pages, err := r.readLivePages(ctx, list)
	if err != nil {
		r.errorf(ctx, "live-pages", err, "live pages: %v", err)

		return
	}

	limit := r.Levels().LivePages
	free, kept := limit, limit

	for k := range pages {
		if pages[k].up {
			free--
			kept -= btoi(pages[k].held)
		}
	}

	r.dropGoneLive(ctx, list, pages)

	r.toldMu.Lock()
	free -= len(r.live.moving)
	r.toldMu.Unlock()

	for k := range pages {
		p := &pages[k]

		keep := kept > 0 && !p.held
		kept -= btoi(keep)

		if r.keepLive(ctx, p, keep, limit, free > 0) {
			free--
		}
	}
}

// keepLive brings one live page to where keep wants it and shows its state; true: it started the page.
func (r *Runner) keepLive(ctx context.Context, p *livePage, keep bool, limit int, free bool) (started bool) {
	r.toldMu.Lock()
	was, moving, delay := r.live.view[p.id], r.live.moving[p.id] != nil, r.live.delays[p.id]
	r.toldMu.Unlock()

	if moving {
		return false
	}

	ready := r.modulesReady(r.Worktree(p.id))

	if was.State == tracker.LiveUp && !p.up && ready {
		r.failLive(ctx, p.id, "it ended on its own; see live-"+p.lane+".log")

		return false
	}

	next := tracker.LivePage{State: tracker.LiveDown, Reason: was.Reason}

	switch {
	case p.up && (keep || p.held):
		next = tracker.LivePage{State: tracker.LiveUp, URL: r.previews.LivePage(p.lane)}
	case p.up && r.now().Before(delay.until): // the last stop failed
		return false
	case p.up:
		reason := fmt.Sprintf("over the limit of %d live pages", limit)

		r.moveLive(ctx, p.id, tracker.LiveDown, func(ctx context.Context) (string, error) {
			return reason, r.previews.StopLive(ctx, p.lane)
		})

		return false
	case limit == 0:
		r.forgetLive(p.id)

		return false
	case !keep:
		if was.State == tracker.LiveFailed {
			next.State = tracker.LiveFailed
		}
	case r.now().Before(delay.until):
		next = tracker.LivePage{State: tracker.LiveFailed, Reason: delay.reason}
	case !ready || !free:
		next = tracker.LivePage{State: tracker.LiveStarting}
	default:
		r.moveLive(ctx, p.id, tracker.LiveUp, func(ctx context.Context) (string, error) {
			ctx, cancel := context.WithTimeoutCause(ctx, r.tun.PreviewBuildTimeout, errLiveSlow)
			defer cancel()

			_, err := r.previews.StartLive(ctx, p.lane)

			return "", err
		})

		return true
	}

	r.toldMu.Lock()
	r.live.set(p.id, next)
	r.toldMu.Unlock()

	return false
}

// moveLive runs work, which brings the issue's live page to state, outside the tick and records how it ended.
func (r *Runner) moveLive(ctx context.Context, id int64, state string, work func(context.Context) (reason string, err error)) {
	free := context.WithoutCancel(ctx)
	run, cancel := context.WithCancel(free)
	prep := &lanePrep{cancel: cancel, done: make(chan struct{})}

	r.toldMu.Lock()
	if r.live.moving == nil {
		r.live.moving = map[int64]*lanePrep{}
	}

	r.live.moving[id] = prep
	if state == tracker.LiveUp {
		r.live.set(id, tracker.LivePage{State: tracker.LiveStarting})
	}
	r.toldMu.Unlock()

	r.flights.Go(fmt.Sprintf("live page #%d", id), supervise.Cut, func() {
		defer cancel()

		reason, err := work(run)

		switch {
		case run.Err() != nil: // endLive records why
		case err != nil:
			r.failLive(free, id, err.Error())
		default:
			r.showLive(free, id, state, reason)
		}

		r.toldMu.Lock()
		delete(r.live.moving, id)
		r.toldMu.Unlock()
		// endLive may wait under r.mu.
		close(prep.done)
		r.wake()
	})
}

// showLive records the issue's live page as state and shows it.
func (r *Runner) showLive(ctx context.Context, id int64, state, reason string) {
	next := tracker.LivePage{State: state, Reason: reason}
	if state == tracker.LiveUp {
		next.URL = r.previews.LivePage(Lane(id))
	}

	r.toldMu.Lock()
	r.live.set(id, next)

	if d, ok := r.live.delays[id]; ok && state == tracker.LiveUp {
		d.up = r.now()
		r.live.delays[id] = d
	}
	r.toldMu.Unlock()

	r.recordLive(ctx, id, state, reason)
}

func (r *Runner) recordLive(ctx context.Context, id int64, state, reason string) {
	if err := r.t.LivePage(ctx, id, state, reason); err != nil {
		r.errorf(ctx, "live-page-event", err, "live page of #%d: %v", id, err)
	}
}

// failLive records the live page's failure and delays its next start, longer when it failed soon after the last one.
func (r *Runner) failLive(ctx context.Context, id int64, reason string) {
	r.toldMu.Lock()
	d := liveDelay{wait: previewRetryFirst, reason: reason}

	if last, ok := r.live.delays[id]; ok && (last.up.IsZero() || r.now().Sub(last.up) < previewRetryMax) {
		d.wait = min(last.wait+last.wait, previewRetryMax)
	}

	d.until = r.now().Add(d.wait)

	if r.live.delays == nil {
		r.live.delays = map[int64]liveDelay{}
	}

	r.live.delays[id] = d
	r.toldMu.Unlock()

	r.showLive(ctx, id, tracker.LiveFailed, reason)
}

// dropGoneLive forgets the issues that have no live page now, ending one still up; list leaves out some open issues, whose
// page stays.
func (r *Runner) dropGoneLive(ctx context.Context, list []tracker.Item, pages []livePage) {
	r.toldMu.Lock()
	gone := slices.DeleteFunc(slices.Sorted(maps.Keys(r.live.view)), func(id int64) bool {
		return r.live.moving[id] != nil || slices.ContainsFunc(pages, func(p livePage) bool { return p.id == id })
	})
	r.toldMu.Unlock()

	listed := idsOf(list)

	for _, id := range gone {
		if r.previews.LivePage(Lane(id)) != "" {
			if !slices.Contains(listed, id) {
				continue
			}

			r.moveLive(ctx, id, tracker.LiveDown, func(ctx context.Context) (string, error) {
				return "the issue has no live page now", r.previews.StopLive(ctx, Lane(id))
			})

			continue
		}

		r.forgetLive(id)
	}
}

func (r *Runner) forgetLive(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.live.view, id)
	delete(r.live.delays, id)
}

// endLive ends the lane's live page and its running start or stop, and waits for both; reason goes to its event.
func (r *Runner) endLive(ctx context.Context, lane, reason string) error {
	id, err := strconv.ParseInt(strings.TrimPrefix(lane, "i"), 10, 64)
	if err != nil || Lane(id) != lane {
		return nil //nolint:nilerr // only an issue's lane has one
	}

	r.toldMu.Lock()
	prep := r.live.moving[id]
	r.toldMu.Unlock()

	if prep != nil {
		prep.cancel()
		<-prep.done
	}

	up := prep != nil || r.previews.LivePage(lane) != ""
	if err := r.previews.StopLive(ctx, lane); err != nil {
		return fmt.Errorf("live page of #%d: %w", id, err)
	}

	if up {
		r.showLive(ctx, id, tracker.LiveDown, reason)
	}

	return nil
}

// OpenLivePage is the user's press on a live page that is down: it starts now, at another's cost past the limit.
func (r *Runner) OpenLivePage(ctx context.Context, id int64) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if r.Levels().LivePages == 0 {
		return fmt.Errorf("%w: live pages are off, issues.live_pages is 0", tracker.ErrState)
	}

	p, ok, err := r.livePageOf(ctx, &i)
	if err != nil {
		return err
	}

	switch {
	case !ok:
		return fmt.Errorf("%w: #%d has no live page: it is not in work on the page", tracker.ErrState, id)
	case r.previews.LivePage(p.lane) != "":
		return nil
	case r.gate.Sketching(ctx, id):
		return fmt.Errorf("%w: a Sketch has the page of #%d", tracker.ErrState, id)
	}

	if err := r.t.LivePage(ctx, id, tracker.LiveAsked, ""); err != nil {
		return err
	}

	r.toldMu.Lock()
	delete(r.live.delays, id)
	r.live.set(id, tracker.LivePage{State: tracker.LiveStarting})
	r.toldMu.Unlock()
	r.wake()

	return nil
}
