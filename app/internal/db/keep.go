package db

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"patrol/internal/journal"
	"patrol/internal/supervise"
)

// heldWait bounds the connect over a held entry, as a tunnel whose far end is gone may accept it and never answer.
const heldWait = 10 * time.Second

var errNotOpen = errors.New("is not open")

type (
	// Open is a target's access kept for one session; Who is the member of the session, Until when it closes.
	Open struct {
		ID                   int64
		Target, Session, Who string
		Until                time.Time
	}

	// keepKey is whose access an entry is: the target as asked, NAME/FILL included, and the session, "" for the user.
	keepKey struct{ target, session string }

	// kept is the access and the route of one key. A holder goroutine opens it and closes it once it is ended and its
	// last query left.
	kept struct {
		keepKey

		id    int64
		until time.Time
		// cancel stops the opening.
		cancel context.CancelFunc

		// access, route and err are set before opened closes.
		opened chan struct{}
		access *access
		route  *route
		err    error

		// queries, ready and ended are under Server.mu: ready is an opening that succeeded, ended takes no new query.
		queries      int
		ready, ended bool

		// unused closes when the ended entry has no query left, gone when its tunnel is closed.
		unused, gone chan struct{}
	}
)

// Opened is the access kept now, newest first.
func (s *Server) Opened() []Open {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Open, 0, len(s.kept))

	for _, k := range s.kept {
		if k.ready {
			out = append(out, Open{ID: k.id, Target: k.target, Session: k.session, Who: journal.CallActor(k.session), Until: k.until})
		}
	}

	slices.SortFunc(out, func(a, b Open) int { return cmp.Compare(b.ID, a.ID) })

	return out
}

// Close ends the kept access id: it takes no new query, and its tunnel closes once the queries on it end.
func (s *Server) Close(id int64) error {
	s.mu.Lock()

	var found *kept

	for _, k := range s.kept {
		if k.id == id && k.ready {
			found = k
		}
	}

	s.mu.Unlock()

	if found == nil {
		return fmt.Errorf("access #%d %w", id, errNotOpen)
	}

	s.drop(found)

	return nil
}

// closeAll ends every entry and waits until their tunnels are closed, past the end of ctx too.
func (s *Server) closeAll(ctx context.Context) {
	s.mu.Lock()

	all := make([]*kept, 0, len(s.kept))
	for _, k := range s.kept {
		all = append(all, k)
	}

	s.mu.Unlock()

	for _, k := range all {
		s.drop(k)
	}

	_ = s.holders.WaitCtx(context.WithoutCancel(ctx))
}

// enter connects to t over the entry of q's key, opening one when none is held, and once more from the credentials when a
// held one does not connect. The caller releases the entry, which is nil when ctx ended before it opened.
func (s *Server) enter(ctx context.Context, t *Target, q *Request) (*kept, *pgconn.PgConn, error) {
	k, held, err := s.take(ctx, t, q)
	if err != nil {
		return k, nil, err
	}

	if held {
		pg, cerr := s.connectHeld(ctx, t, k)
		if cerr == nil || ctx.Err() != nil {
			return k, pg, cerr
		}

		s.drop(k)
		s.release(k)

		if k, _, err = s.take(ctx, t, q); err != nil {
			return k, nil, err
		}
	}

	pg, err := s.connect(ctx, t, k.access, k.route)

	return k, pg, err
}

func (s *Server) connectHeld(ctx context.Context, t *Target, k *kept) (*pgconn.PgConn, error) {
	ctx, cancel := context.WithTimeout(ctx, heldWait)
	defer cancel()

	return s.connect(ctx, t, k.access, k.route)
}

// take puts a query on the entry of q's key and waits until it is open; held says it already was.
func (s *Server) take(ctx context.Context, t *Target, q *Request) (k *kept, held bool, err error) {
	key := keepKey{target: q.Target, session: q.Session}

	s.mu.Lock()

	k = s.kept[key]
	expired := k != nil && s.expired(k) && s.end(k)

	if k == nil || k.ended {
		k = s.open(ctx, t, key)
	}

	k.queries++
	held = k.ready

	s.mu.Unlock()

	if expired {
		s.changed()
	}

	select {
	case <-k.opened:
		return k, held, k.err
	case <-ctx.Done():
		s.release(k)

		return nil, false, fmt.Errorf("open the target: %w", ctx.Err())
	}
}

// release takes a query off k; the last one stops an opening nobody waits for and sees an ended entry's tunnel closed.
func (s *Server) release(k *kept) {
	s.mu.Lock()

	k.queries--
	last := k.queries == 0

	switch {
	case last && k.ended:
		close(k.unused)
	case last && !k.ready:
		s.end(k)
	}

	wait := last && k.ended
	if last && !k.ready {
		k.cancel()
	}

	s.mu.Unlock()

	if wait {
		<-k.gone
	}
}

// open starts the holder of a new entry of key, under s.mu. Without a keep the entry is ended from the start, so only its
// own query is on it.
func (s *Server) open(ctx context.Context, t *Target, key keepKey) *kept {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	k := &kept{keepKey: key, id: s.next.Add(1), until: s.wall().Add(t.Keep), cancel: cancel, ended: t.Keep == 0,
		opened: make(chan struct{}), unused: make(chan struct{}), gone: make(chan struct{})}

	if !k.ended {
		s.kept[key] = k
	}

	s.holders.Go(fmt.Sprintf("access #%d", k.id), supervise.Loop, func() {
		defer cancel()
		defer close(k.gone)

		s.hold(ctx, t, k)
	})

	return k
}

// hold opens k and keeps it until it is ended and unused.
func (s *Server) hold(ctx context.Context, t *Target, k *kept) {
	open, cancel := context.WithTimeout(ctx, openWait)
	defer cancel()

	a, err := readAccess(open, t)
	k.access = a

	if err == nil {
		err = s.reach(open, t, a, func(r *route) error {
			k.route = r

			s.mu.Lock()
			k.ready = true
			listed := !k.ended
			s.mu.Unlock()

			close(k.opened)

			if listed {
				s.changed()
			}

			s.guard(ctx, k)

			return nil
		})
	}

	if err != nil {
		s.drop(k)

		k.err = err
		close(k.opened)
	}
}

// guard ends k at its deadline, with the feature's switch and with its tunnel's process, and returns once k is unused.
func (s *Server) guard(ctx context.Context, k *kept) {
	tick := time.NewTicker(offEvery)
	defer tick.Stop()

	died := k.route.done

	for {
		select {
		case <-k.unused:
			return
		case <-died:
			died = nil

			s.drop(k)
		case <-tick.C:
			if s.expired(k) || s.o.Off(ctx) {
				tick.Stop()
				s.drop(k)
			}
		}
	}
}

func (s *Server) drop(k *kept) {
	s.mu.Lock()
	listed := s.end(k)
	s.mu.Unlock()

	if listed {
		s.changed()
	}
}

// end lets k take no new query, under s.mu, and says whether Opened listed it.
func (s *Server) end(k *kept) bool {
	if k.ended {
		return false
	}

	k.ended = true
	delete(s.kept, k.keepKey)

	if k.queries == 0 {
		close(k.unused)
	}

	return k.ready
}

func (s *Server) changed() {
	if s.o.Changed != nil {
		s.o.Changed()
	}
}

func (s *Server) expired(k *kept) bool { return !s.wall().Before(k.until) }

// wall is now without the monotonic reading, which stands still while the Mac sleeps.
func (s *Server) wall() time.Time { return s.now().Round(0) }
