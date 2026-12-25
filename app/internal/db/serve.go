package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"patrol/internal/proc"
	"patrol/internal/secret"
	"patrol/internal/sock"
)

const (
	// openWait bounds the credentials, the tunnel and the connect together.
	openWait = time.Minute
	// explainSlack is how long past the server's own bound of an EXPLAIN patrol waits for its answer.
	explainSlack = 3 * time.Second
	replyMargin  = 30 * time.Second
)

type (
	// Request is one `patrol db` call; Target is NAME or, for a target with a {name}, NAME/FILL.
	Request struct {
		Target  string `json:"target"`
		SQL     string `json:"sql"`
		Session string `json:"session,omitempty"`
	}

	// Reply is the printed rows and a notice of a cut, or why there are none: a refusal ran nothing. It holds no credential.
	Reply struct {
		Out     string `json:"out"`
		Notice  string `json:"notice,omitempty"`
		Refusal string `json:"refusal,omitempty"`
		Error   string `json:"error,omitempty"`
	}

	// Options are what the server takes of the loop: Dir holds the files of open tunnels, Off says the user turned the
	// feature off, Fail reports a row the journal did not take.
	Options struct {
		Dir  string
		Wire sock.Wire
		Off  func(ctx context.Context) bool
		Fail func(ctx context.Context, err error)
	}

	// Server answers the queries of `patrol db`.
	Server struct {
		c    Config
		repo *Repository
		o    Options
		dir  string
		next atomic.Int64
	}
)

// New is the server of c's targets, journaling into db.
func New(c *Config, db *sql.DB, o *Options) *Server {
	return &Server{c: *c, repo: NewRepository(db), o: *o, dir: o.Dir}
}

// Serve ends what a killed patrol left, then answers on a socket at path until ctx ends.
func (s *Server) Serve(ctx context.Context, path string) error {
	if err := s.leftovers(ctx); err != nil {
		return err
	}

	if err := s.writeService(); err != nil {
		return err
	}

	limit := s.c.Timeout
	for name := range s.c.Targets {
		limit = max(limit, s.c.Targets[name].Timeout)
	}

	o := sock.Options{Name: "db", Timeout: openWait + explainWait + explainSlack + limit + replyMargin}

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

	if len(s.c.Targets) == 0 {
		return &Reply{Refusal: "the db feature is off: config.yml names no db.targets"}
	}

	if s.o.Off(ctx) {
		return &Reply{Refusal: "the db feature is turned off"}
	}

	t, err := s.c.find(q.Target)
	if err == nil {
		err = Check(q.SQL)
	}

	if err != nil {
		if _, jerr := s.repo.Start(ctx, &q, StatusRefused, time.Now()); jerr != nil {
			s.o.Fail(ctx, jerr)
		}

		return &Reply{Refusal: err.Error()}
	}

	id, err := s.repo.Start(ctx, &q, StatusRunning, time.Now())
	if err != nil {
		s.o.Fail(ctx, err)

		return &Reply{Error: "the query did not run: its journal row was not stored"}
	}

	rep, ended := s.run(ctx, t, q.SQL)

	done := context.WithoutCancel(ctx)
	if err = s.repo.Finish(done, id, ended); err != nil {
		s.o.Fail(done, err)
	}

	return rep
}

// run reaches t, runs query there and closes everything it opened.
func (s *Server) run(ctx context.Context, t *Target, query string) (*Reply, *Ended) {
	var (
		e   Ended
		res result
	)

	a, err := s.runOn(ctx, t, query, &e, &res)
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
func (s *Server) runOn(ctx context.Context, t *Target, query string, e *Ended, res *result) (*access, error) {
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

	a, err := readAccess(open, t)
	if err != nil {
		return nil, err
	}

	return a, s.reach(open, t, a, func(r *route) error {
		connect := func(ctx context.Context) (*pgconn.PgConn, error) { return s.connect(ctx, t, a, r) }

		pg, cerr := connect(open)
		if cerr != nil {
			return cerr
		}

		waited()

		return ask(ctx, pg, connect, t, query, e, res)
	})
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
