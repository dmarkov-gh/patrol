package checks

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// places is the gate of the check commands patrol runs at once, checks.commands of them.
type places struct {
	mu    sync.Mutex
	taken []string       // the command in each taken place
	queue []*placeWaiter // quick runs' first, else in order of arrival
}

type placeWaiter struct {
	what  string
	quick bool
	ready chan struct{}
}

// join takes a free place, else queues for one and returns the waiter and what holds the places.
func (p *places) join(limit int, what string, quick bool) (w *placeWaiter, held []string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.queue) == 0 && len(p.taken) < limit {
		p.taken = append(p.taken, what)

		return nil, nil
	}

	w = &placeWaiter{what: what, quick: quick, ready: make(chan struct{})}
	at := len(p.queue)

	if quick {
		if k := slices.IndexFunc(p.queue, func(o *placeWaiter) bool { return !o.quick }); k >= 0 {
			at = k
		}
	}

	p.queue = slices.Insert(p.queue, at, w)

	return w, slices.Clone(p.taken)
}

// leave takes w out of the queue, or gives back the place granted to it meanwhile.
func (p *places) leave(limit int, w *placeWaiter) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if k := slices.Index(p.queue, w); k >= 0 {
		p.queue = slices.Delete(p.queue, k, k+1)

		return
	}

	p.freeLocked(limit, w.what)
}

func (p *places) free(limit int, what string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.freeLocked(limit, what)
}

func (p *places) freeLocked(limit int, what string) {
	if k := slices.Index(p.taken, what); k >= 0 {
		p.taken = slices.Delete(p.taken, k, k+1)
	}

	for len(p.queue) > 0 && (limit <= 0 || len(p.taken) < limit) {
		w := p.queue[0]
		p.queue = slices.Delete(p.queue, 0, 1)
		p.taken = append(p.taken, w.what)
		close(w.ready)
	}
}

// busy says every place is taken or awaited.
func (p *places) busy(limit int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return limit > 0 && len(p.taken)+len(p.queue) >= limit
}

// place waits for a place to run the command what in; its holder waits for nothing else. It fails only once ctx ends.
func (r *Checks) place(ctx context.Context, what string) (release func(), err error) {
	limit := r.e.Levels().CommandLimit()
	if limit <= 0 {
		return func() {}, nil
	}

	clock := clockOf(ctx)
	release = func() {
		clock.count(0, -1)
		r.places.free(r.e.Levels().CommandLimit(), what)
	}

	w, held := r.places.join(limit, what, isQuick(ctx))
	if w == nil {
		clock.count(0, 1)

		return release, nil
	}

	if !isQuick(ctx) && !inWarmRun(ctx) {
		r.cutLint()
	}

	start := time.Now()

	clock.count(1, 0)

	select {
	case <-w.ready:
	case <-ctx.Done():
	}

	waitsOf(ctx).add(placeWait{what: what, waited: time.Since(start), held: held})

	if err := ctx.Err(); err != nil {
		clock.count(-1, 0)
		r.places.leave(r.e.Levels().CommandLimit(), w)

		return nil, fmt.Errorf("wait for a place: %w", err)
	}

	clock.count(-1, 1)

	return release, nil
}

// placeWait is how long a command waited for a place and what held them when it queued.
type placeWait struct {
	what   string
	waited time.Duration
	held   []string
}

func (w *placeWait) String() string {
	return fmt.Sprintf("%s waited %s behind %s", w.what, w.waited.Round(checkTimeStep), strings.Join(w.held, " and "))
}

// waitLog keeps the waits of the commands run under its ctx, each also in the logs above it.
type waitLog struct {
	up *waitLog

	mu    sync.Mutex
	waits []placeWait
}

type waitsKey struct{}

func withWaits(ctx context.Context) (context.Context, *waitLog) {
	w := &waitLog{up: waitsOf(ctx)}

	return context.WithValue(ctx, waitsKey{}, w), w
}

func waitsOf(ctx context.Context) *waitLog {
	w, _ := ctx.Value(waitsKey{}).(*waitLog)

	return w
}

func (w *waitLog) add(x placeWait) {
	for ; w != nil; w = w.up {
		w.mu.Lock()
		w.waits = append(w.waits, x)
		w.mu.Unlock()
	}
}

func (w *waitLog) lines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	out := make([]string, len(w.waits))
	for k := range w.waits {
		out[k] = w.waits[k].String()
	}

	return out
}

// note is a report's suffix naming the commands that waited for a place, "" for none.
func (w *waitLog) note() string {
	lines := w.lines()
	if len(lines) == 0 {
		return ""
	}

	return "; waited for a place: " + strings.Join(lines, ", ")
}
