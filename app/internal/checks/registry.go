package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// State of a check.
type State string

const (
	Up      State = "up"
	Down    State = "down"
	Unknown State = "unknown"

	// dueSlack lets a check run a moment before its interval is up, so a job that fires on time finds it due.
	dueSlack = time.Second
	// holdGrowth is the factor a jobs check's hold grows by when the run after it gets no answer either.
	holdGrowth = 2
	// maxPending bounds the attempts waiting for Attempts; the oldest go first.
	maxPending = 1000
)

var (
	ErrUnknown = errors.New("no such check")
	ErrNotRun  = errors.New("check is not run by patrol")
)

type (
	// Status is a check's state as the board shows it; Every is zero for a check patrol does not run.
	Status struct {
		Name, Type, Target, Output, Profile string
		State                               State
		Since, At, Resting                  time.Time
		Every                               time.Duration
	}

	// Attempt is one applied result of a check: its state and output after it, Changed when the state moved.
	Attempt struct {
		Name, Output string
		State        State
		At           time.Time
		OK, Changed  bool
	}

	// Registry keeps the state of the periodic checks of a Config.
	Registry struct {
		root    string
		mu      sync.Mutex
		items   []*item
		pending []Attempt
	}

	item struct {
		Check

		state         State
		since, at     time.Time
		out           string
		last          time.Time
		resting       time.Time
		fails, passes int
		// A jobs check: the unanswered runs in a row, the hold they started and when it ends; retry marks the first run after it.
		unanswered int
		hold       time.Duration
		until      time.Time
		retry      bool
	}

	result struct {
		ok  bool
		out string
		err error
	}
)

// NewRegistry registers the periodic checks of c; a relative run path with a slash resolves against root.
func NewRegistry(c *Config, root string) *Registry {
	r := &Registry{root: root}

	if c == nil {
		return r
	}

	for _, name := range c.Names() {
		if k := (*c)[name]; k.Periodic() {
			r.items = append(r.items, &item{Check: k, state: Unknown})
		}
	}

	return r
}

// Run runs the checks that are due, all when force is set, in parallel. An unknown check takes its first result at once,
// later FailAfter failed results in a row take it down and PassAfter passed ones up; an error leaves the counts.
func (r *Registry) Run(ctx context.Context, now time.Time, force bool) ([]Status, error) {
	if r == nil {
		return nil, nil
	}

	return r.run(ctx, now, r.due(now, force))
}

// Rest sets the checks that rest, each since its time; the others run. A resting check is skipped even when forced.
func (r *Registry) Rest(resting map[string]time.Time) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, it := range r.items {
		it.resting = resting[it.Name]
	}
}

// RunOne runs the named check now; a jobs check is fed by the network jobs and is not run.
func (r *Registry) RunOne(ctx context.Context, now time.Time, name string) error {
	if r == nil {
		return fmt.Errorf("%w: %s", ErrUnknown, name)
	}

	it, err := r.pickOne(now, name)
	if err != nil {
		return err
	}

	_, err = r.run(ctx, now, []*item{it})

	return err
}

// RunStale runs, in parallel, those of names the registry runs that do not rest and last ran at least Every ago by the
// wall clock, and says whether any ran.
func (r *Registry) RunStale(ctx context.Context, now time.Time, names []string) (bool, error) {
	if r == nil {
		return false, nil
	}

	r.mu.Lock()

	var stale []*item

	for _, it := range r.items {
		if slices.Contains(names, it.Name) && it.runs() && it.resting.IsZero() &&
			(it.last.IsZero() || now.Round(0).Sub(it.last.Round(0)) >= it.Every) {
			it.last = now
			stale = append(stale, it)
		}
	}

	r.mu.Unlock()

	if len(stale) == 0 {
		return false, nil
	}

	_, err := r.run(ctx, now, stale)

	return true, err
}

// once is one result: the first attempt that passes, else the last that failed.
func (it *item) once(ctx context.Context, root string) result {
	var res result

	for range it.Attempts {
		res.ok, res.out, res.err = it.attempt(ctx, root)
		if res.ok || res.err != nil {
			break
		}
	}

	return res
}

func (it *item) apply(ok bool, now time.Time) {
	it.count(ok)

	switch {
	case it.state == Unknown && ok:
		it.set(Up, now)
	case it.state == Unknown:
		it.set(Down, now)
	case ok && it.state == Down && it.passes >= it.PassAfter:
		it.set(Up, now)
	case !ok && it.state == Up && it.fails >= it.FailAfter:
		it.set(Down, now)
	}
}

func (it *item) count(ok bool) {
	if ok {
		it.passes, it.fails = it.passes+1, 0
	} else {
		it.fails, it.passes = it.fails+1, 0
	}
}

func (it *item) set(s State, now time.Time) {
	if it.state != s {
		it.state, it.since = s, now
	}
}

// NoteJobs feeds the jobs checks the result of a network job run. FailAfter unanswered runs in a row take a check down
// for its hold; the first run after a hold that gets no answer holds it again for twice as long, up to HoldMax.
func (r *Registry) NoteJobs(now time.Time, answered bool) (hold time.Duration, tripped bool) {
	if r == nil {
		return 0, false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, it := range r.items {
		if it.Type != TypeJobs {
			continue
		}

		before := it.state
		if h, held := it.noteJobs(now, answered); held {
			hold, tripped = max(hold, h), true
		}

		r.queue(it, before, answered, now)
	}

	return hold, tripped
}

func (it *item) noteJobs(now time.Time, answered bool) (time.Duration, bool) {
	it.at = now

	if answered {
		it.unanswered, it.hold, it.retry, it.until, it.out = 0, 0, false, time.Time{}, "answered"
		it.set(Up, now)

		return 0, false
	}

	it.out = "no answer"
	it.unanswered++

	if it.unanswered < it.FailAfter && !it.retry {
		return 0, false
	}

	it.hold = min(max(it.Hold, holdGrowth*it.hold), it.HoldMax)
	it.until, it.unanswered, it.retry = now.Add(it.hold), 0, false
	it.set(Down, now)

	return it.hold, true
}

// Attempts returns the attempts applied since the last call, oldest first.
func (r *Registry) Attempts() []Attempt {
	if r == nil {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	out := r.pending
	r.pending = nil

	return out
}

// Feed sets the job or usage check of that name from its result and says whether there is one.
func (r *Registry) Feed(name string, ok bool, out string, now time.Time) bool {
	if r == nil {
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, it := range r.items {
		if (it.Type != TypeJob && it.Type != TypeUsage) || it.Name != name {
			continue
		}

		before := it.state
		it.out, it.at = strings.TrimSpace(out), now
		it.apply(ok, now)
		r.queue(it, before, ok, now)

		return true
	}

	return false
}

// Tick lifts the holds whose time is up and says whether it lifted any; the next run decides whether one comes back.
func (r *Registry) Tick(now time.Time) bool {
	if r == nil {
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	lifted := false

	for _, it := range r.items {
		if it.Type != TypeJobs || it.until.IsZero() || !now.After(it.until) {
			continue
		}

		before := it.state
		it.until, it.retry, lifted = time.Time{}, true, true
		it.out = "hold ended"
		it.set(Up, now)
		r.queue(it, before, true, now)
	}

	return lifted
}

// Next is the time to the soonest due run or end of a jobs check's hold, at least a second; zero without either.
func (r *Registry) Next(now time.Time) time.Duration {
	if r == nil {
		return 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var soon time.Duration

	for _, it := range r.items {
		d := time.Second

		switch {
		case it.Type == TypeJobs && !it.until.IsZero():
			d = max(d, it.until.Sub(now))
		case !it.runs() || !it.resting.IsZero():
			continue
		case !it.last.IsZero():
			d = max(d, it.last.Add(it.Every).Sub(now))
		}

		if soon == 0 || d < soon {
			soon = d
		}
	}

	return soon
}

// Statuses are the checks in name order.
func (r *Registry) Statuses() []Status {
	if r == nil {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Status, 0, len(r.items))

	for _, it := range r.items {
		s := Status{Name: it.Name, Type: it.Type, Target: it.Target, Output: it.out, State: it.state,
			Since: it.since, At: it.at, Resting: it.resting, Profile: it.Profile}
		if it.runs() {
			s.Every = it.Every
		}

		switch {
		case it.Type == TypeCmd:
			s.Target = strings.Join(it.Run, " ")
		case it.Type == TypeUsage && it.Threshold > 0:
			s.Target = fmt.Sprintf("%s >=%d%%", it.Profile, it.Threshold)
		case it.Type == TypeUsage:
			s.Target = it.Profile + " rejected"
		}

		out = append(out, s)
	}

	return out
}

// queue adds the attempt it just applied; r.mu is held.
func (r *Registry) queue(it *item, before State, ok bool, now time.Time) {
	if len(r.pending) >= maxPending {
		r.pending = slices.Delete(r.pending, 0, len(r.pending)-maxPending+1)
	}

	r.pending = append(r.pending, Attempt{Name: it.Name, Output: it.out, State: it.state, At: now, OK: ok,
		Changed: it.state != before})
}

func (r *Registry) run(ctx context.Context, now time.Time, due []*item) ([]Status, error) {
	results := make([]result, len(due))

	var wg sync.WaitGroup

	for i, it := range due {
		wg.Go(func() { results[i] = it.once(ctx, r.root) })
	}

	wg.Wait()

	var errs []error

	r.mu.Lock()

	for i, it := range due {
		res := results[i]
		if res.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", it.Name, res.err))

			continue
		}

		before := it.state
		it.out, it.at = res.out, now
		it.apply(res.ok, now)
		r.queue(it, before, res.ok, now)
	}

	r.mu.Unlock()

	return r.Statuses(), errors.Join(errs...)
}

func (r *Registry) due(now time.Time, force bool) []*item {
	r.mu.Lock()
	defer r.mu.Unlock()

	var due []*item

	for _, it := range r.items {
		if it.runs() && it.resting.IsZero() && (force || it.last.IsZero() || now.Add(dueSlack).Sub(it.last) >= it.Every) {
			it.last = now
			due = append(due, it)
		}
	}

	return due
}

// pickOne is the named check, marked as run at now.
func (r *Registry) pickOne(now time.Time, name string) (*item, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i := slices.IndexFunc(r.items, func(it *item) bool { return it.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknown, name)
	}

	it := r.items[i]
	if !it.runs() {
		return nil, fmt.Errorf("%w: %s", ErrNotRun, name)
	}

	it.last = now

	return it, nil
}
