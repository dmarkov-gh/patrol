package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"patrol/internal/proc"
	"patrol/internal/secret"
	"patrol/internal/sock"
	"patrol/internal/supervise"
)

const (
	// openWait bounds the credentials, the tunnel and the connect together.
	openWait = time.Minute
	// explainSlack is how long past the server's own bound of an EXPLAIN patrol waits for its answer.
	explainSlack = 3 * time.Second
	replyMargin  = 30 * time.Second

	maxRunning = 8
	// maxConns leaves connections for list and cancel while every place is taken and queries wait for one.
	maxConns = 32
	listed   = 20
	// offEvery is how often a running query looks at the feature's switch.
	offEvery  = 500 * time.Millisecond
	turnedOff = "the db feature is turned off"
)

// The ops of a Request; "" is a query.
const (
	OpList   = "list"
	OpCancel = "cancel"
)

var (
	errStopped = errors.New("the query was stopped")
	// ErrEnded is Stop of a query that no longer runs.
	ErrEnded = errors.New("had already ended")
)

type (
	// Request is one `patrol db` call; Target is NAME or, for a target with a {name}, NAME/FILL.
	Request struct {
		Target  string `json:"target"`
		SQL     string `json:"sql"`
		Session string `json:"session,omitempty"`
		Op      string `json:"op,omitempty"`
		// ID is the query OpCancel stops.
		ID int64 `json:"id,omitempty"`
	}

	// Reply is the printed rows and a notice of a cut, or why there are none: a refusal ran nothing. It holds no credential.
	Reply struct {
		Out     string  `json:"out"`
		Notice  string  `json:"notice,omitempty"`
		Refusal string  `json:"refusal,omitempty"`
		Error   string  `json:"error,omitempty"`
		Queries []Query `json:"queries,omitempty"`
	}

	// Options are what the server takes of the loop: Dir holds the files of open tunnels, Off says the user turned the
	// feature off, Fail reports a row the journal did not take, Changed, which may be nil, hears that Opened changed.
	Options struct {
		Dir     string
		Wire    sock.Wire
		Off     func(ctx context.Context) bool
		Fail    func(ctx context.Context, err error)
		Changed func()
	}

	// Server answers the queries of `patrol db`.
	Server struct {
		c    Config
		repo *Repository
		o    Options
		dir  string
		next atomic.Int64
		now  func() time.Time

		// places bounds the queries at work.
		places chan struct{}
		// starting makes a row and its registration one step for Stop.
		starting sync.Mutex
		mu       sync.Mutex
		queries  map[int64]*running
		// kept is the entries that take new queries, holders the goroutines of all.
		kept    map[keepKey]*kept
		holders supervise.Node
	}

	running struct {
		session string
		cancel  context.CancelCauseFunc
		done    chan struct{}
	}
)

// New is the server of c's targets, journaling into db.
func New(c *Config, db *sql.DB, o *Options) *Server {
	return &Server{c: *c, repo: NewRepository(db), o: *o, dir: o.Dir, now: time.Now,
		places: make(chan struct{}, maxRunning), queries: map[int64]*running{}, kept: map[keepKey]*kept{}}
}

// Serve ends what a killed patrol left, then answers on a socket at path until ctx ends, and closes every kept access.
func (s *Server) Serve(ctx context.Context, path string) error {
	if err := s.leftovers(ctx); err != nil {
		return err
	}

	if err := s.writeService(); err != nil {
		return err
	}

	defer s.closeAll(ctx)

	limit := s.c.Timeout
	for name := range s.c.Targets {
		limit = max(limit, s.c.Targets[name].Timeout)
	}

	// Twice one query: the wait for a place, then the query.
	o := sock.Options{Name: "db", Conns: maxConns, Timeout: 2*(openWait+explainWait+explainSlack+limit) + replyMargin}

	return s.o.Wire.Serve(ctx, path, o, func(ctx context.Context, line []byte) []byte {
		out, _ := json.Marshal(s.answer(ctx, line))

		return out
	})
}

// Ask has the patrol serving path over w answer r; sock.ErrNoServer when none listens there.
func Ask(ctx context.Context, w sock.Wire, path string, r *Request) (*Reply, error) {
	line, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("db socket: %w", err)
	}

	raw, err := w.Ask(ctx, path, line)
	if err != nil {
		return nil, fmt.Errorf("db socket: %w", err)
	}

	rep := new(Reply)
	if err = json.Unmarshal(raw, rep); err != nil {
		return nil, fmt.Errorf("db socket: %w", err)
	}

	return rep, nil
}

// Stop cancels the running query id and returns what closes when its row is ended, without waiting for it. A session stops
// its own queries only; "" is the user and stops any. ErrEnded names how a query that no longer runs had ended.
func (s *Server) Stop(ctx context.Context, id int64, session string) (<-chan struct{}, error) {
	r := s.lookup(id)
	if r == nil {
		var err error
		if r, err = s.settled(ctx, id); err != nil {
			return nil, err
		}
	}

	if session != "" && r.session != session {
		return nil, fmt.Errorf("%w: query #%d is not of session %s", errTarget, id, session)
	}

	r.cancel(errStopped)

	return r.done, nil
}

// leftovers ends the tunnels and the rows a killed patrol left.
func (s *Server) leftovers(ctx context.Context) error {
	return errors.Join(s.clearTunnels(), s.repo.MarkLost(ctx))
}

func (s *Server) answer(ctx context.Context, line []byte) *Reply {
	if line == nil {
		return &Reply{Refusal: fmt.Sprintf("no request line within %d bytes", sock.MaxRequest)}
	}

	var q Request
	if json.Unmarshal(line, &q) != nil {
		return &Reply{Refusal: "not a JSON request"}
	}

	switch q.Op {
	case "":
		return s.query(ctx, &q)
	case OpList:
		return s.list(ctx)
	case OpCancel:
		return s.cancel(ctx, &q)
	}

	return &Reply{Refusal: "unknown op"}
}

// watch stops the query of ctx once the feature is turned off.
func (s *Server) watch(ctx context.Context, stop context.CancelCauseFunc) {
	tick := time.NewTicker(offEvery)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.o.Off(ctx) {
				stop(errStopped)

				return
			}
		}
	}
}

func (s *Server) lookup(id int64) *running {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.queries[id]
}

// settled is lookup once no query is between its row and its registration, else why id does not run.
func (s *Server) settled(ctx context.Context, id int64) (*running, error) {
	s.starting.Lock()
	defer s.starting.Unlock()

	if r := s.lookup(id); r != nil {
		return r, nil
	}

	status, err := s.repo.Status(ctx, id)
	if err != nil {
		return nil, err
	}

	return nil, ended(id, status)
}

// ended says how a query that no longer runs had ended; a row still running then was never finished.
func ended(id int64, status string) error {
	if status == StatusRunning {
		status = StatusLost
	}

	return fmt.Errorf("query #%d %w: %s", id, ErrEnded, status)
}

func (s *Server) list(ctx context.Context) *Reply {
	queries, err := s.repo.Queries(ctx, listed)
	if err != nil {
		return &Reply{Error: err.Error()}
	}

	return &Reply{Queries: queries}
}

// cancel answers OpCancel once the stopped query's row is ended.
func (s *Server) cancel(ctx context.Context, q *Request) *Reply {
	done, err := s.Stop(ctx, q.ID, q.Session)

	switch {
	case errors.Is(err, ErrEnded):
		return &Reply{Out: err.Error() + "\n"}
	case errors.Is(err, errTarget):
		return &Reply{Refusal: err.Error()}
	case err != nil:
		return &Reply{Error: err.Error()}
	}

	select {
	case <-done:
	case <-ctx.Done():
		return &Reply{Error: fmt.Sprintf("query #%d is being stopped, its end was not seen", q.ID)}
	}

	status, err := s.repo.Status(ctx, q.ID)

	switch {
	case err != nil:
		return &Reply{Error: err.Error()}
	case status != StatusCancelled:
		return &Reply{Out: ended(q.ID, status).Error() + "\n"}
	}

	return &Reply{Out: fmt.Sprintf("query #%d was stopped\n", q.ID)}
}

func (s *Server) query(ctx context.Context, q *Request) *Reply {
	if len(s.c.Targets) == 0 {
		return &Reply{Refusal: "the db feature is off: config.yml names no db.targets"}
	}

	if s.o.Off(ctx) {
		return &Reply{Refusal: turnedOff}
	}

	t, err := s.c.find(q.Target)
	if err == nil {
		err = Check(q.SQL)
	}

	if err != nil {
		if _, jerr := s.repo.Start(ctx, q, StatusRefused, time.Now()); jerr != nil {
			s.o.Fail(ctx, jerr)
		}

		return &Reply{Refusal: err.Error()}
	}

	select {
	case s.places <- struct{}{}:
		defer func() { <-s.places }()
	case <-ctx.Done():
		return &Reply{Error: "the query did not run: no place came free in time"}
	}

	qctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	id, r, err := s.register(ctx, q, stop)
	if err != nil {
		s.o.Fail(ctx, err)

		return &Reply{Error: "the query did not run: its journal row was not stored"}
	}

	defer s.unregister(id, r)

	// A switch turned off before the registration cancelled nothing of this query.
	if s.o.Off(ctx) {
		s.finish(ctx, id, &Ended{Status: StatusCancelled})

		return &Reply{Refusal: turnedOff}
	}

	var watching sync.WaitGroup

	watched, unwatch := context.WithCancel(qctx)

	watching.Go(func() { s.watch(watched, stop) })

	rep, e := s.run(qctx, t, q)

	unwatch()
	watching.Wait()
	s.finish(ctx, id, e)

	if e.Status == StatusCancelled && errors.Is(context.Cause(qctx), errStopped) {
		rep = &Reply{Error: errStopped.Error()}
	}

	return rep
}

func (s *Server) register(ctx context.Context, q *Request, stop context.CancelCauseFunc) (int64, *running, error) {
	s.starting.Lock()
	defer s.starting.Unlock()

	id, err := s.repo.Start(ctx, q, StatusRunning, time.Now())
	if err != nil {
		return 0, nil, err
	}

	r := &running{session: q.Session, cancel: stop, done: make(chan struct{})}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.queries[id] = r

	return id, r, nil
}

func (s *Server) unregister(id int64, r *running) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.queries, id)
	close(r.done)
}

func (s *Server) finish(ctx context.Context, id int64, e *Ended) {
	ctx = context.WithoutCancel(ctx)
	if err := s.repo.Finish(ctx, id, e); err != nil {
		s.o.Fail(ctx, err)
	}
}

// run reaches t and runs q there.
func (s *Server) run(ctx context.Context, t *Target, q *Request) (*Reply, *Ended) {
	var (
		e   Ended
		res result
	)

	a, err := s.runOn(ctx, t, q, &e, &res)
	if err != nil {
		err = errors.Join(ctx.Err(), err)
	}

	e.Status, e.SQLState = statusOf(err)
	e.Rows, e.Bytes = res.rows, int64(res.out.Len())

	if err != nil {
		text := err.Error()

		switch {
		case e.Status == StatusTimeout && e.Run > 0:
			text = fmt.Sprintf("the query ran longer than %s and was cancelled", t.Timeout)
		case e.Status == StatusTimeout:
			text = "the credentials and the tunnel took too long: " + text
		}

		return &Reply{Error: a.scrub(text)}, &e
	}

	rep := &Reply{Out: res.out.String()}

	switch {
	case res.cutRows:
		rep.Notice = fmt.Sprintf("cut after %d rows, more match: add LIMIT or aggregate", res.rows)
	case res.cutBytes:
		rep.Notice = fmt.Sprintf("cut after %d rows at the limit of %d bytes: select fewer columns or rows", res.rows, t.Bytes)
	}

	return rep, &e
}

// runOn fills e's times and plan and res; its access is nil when the credentials did not come.
func (s *Server) runOn(ctx context.Context, t *Target, q *Request, e *Ended, res *result) (*access, error) {
	began := time.Now()
	e.Wait = -1

	waited := func() {
		if e.Wait < 0 {
			e.Wait = time.Since(began)
		}
	}
	defer waited()

	open, cancel := context.WithTimeout(ctx, openWait)
	defer cancel()

	k, pg, err := s.enter(open, t, q)
	if k == nil {
		return nil, err
	}
	defer s.release(k)

	if err != nil {
		return k.access, err
	}

	waited()

	connect := func(ctx context.Context) (*pgconn.PgConn, error) { return s.connect(ctx, t, k.access, k.route) }

	return k.access, ask(ctx, pg, connect, t, q.SQL, e, res)
}

// ask plans and runs query over pg, over a new connection when the plan left pg busy, and closes it.
func ask(ctx context.Context, pg *pgconn.PgConn, connect func(context.Context) (*pgconn.PgConn, error), t *Target, query string,
	e *Ended, res *result,
) error {
	ses := &session{pg: pg, idle: true}
	defer func() { ses.settle(ctx) }()

	if slices.Contains(planned(), first(query)) {
		e.plan = ses.plan(ctx, query)

		if !ses.idle && ctx.Err() == nil {
			ses.settle(ctx)

			again, stop := context.WithTimeout(ctx, openWait)
			defer stop()

			pg, err := connect(again)
			if err != nil {
				return err
			}

			ses = &session{pg: pg, idle: true}
		}
	}

	run, stop := context.WithTimeout(ctx, t.Timeout)
	defer stop()

	start := time.Now()
	err := ses.query(run, query, t.Rows, t.Bytes, res)
	e.Run = time.Since(start)

	return err
}

// plan is explain within a bound of its own.
func (s *session) plan(ctx context.Context, query string) *plan {
	ctx, cancel := context.WithTimeout(ctx, explainWait+explainSlack)
	defer cancel()

	return s.explain(ctx, query)
}

// statusOf is the status and SQLSTATE of a query that ended with err.
func statusOf(err error) (status, state string) {
	if pg, ok := errors.AsType[*stateError](err); ok {
		state = pg.state
	}

	switch {
	case err == nil:
		return StatusOK, ""
	case errors.Is(err, context.Canceled):
		return StatusCancelled, state
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, secret.ErrTimeout) || errors.Is(err, proc.ErrTimeout) ||
		state == stateCancelled:
		return StatusTimeout, state
	}

	return StatusError, state
}
