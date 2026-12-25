package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

const (
	explainWait = 5 * time.Second
	settleWait  = 5 * time.Second
	sendWait    = 10 * time.Second

	beginRead = "BEGIN READ ONLY"
	rollback  = "ROLLBACK"
	// snapshot fixes the transaction's mode: Postgres refuses to turn writing on after a transaction's first query.
	snapshot = "SELECT 1"

	stateCancelled = "57014"

	portal = 'P'
)

var (
	errBusy = errors.New("the connection still runs a statement")
	errCut  = errors.New("past the byte limit")
	// errBroke stands for pgconn's own text, which may name the host.
	errBroke = errors.New("the connection to the server broke")
)

type (
	// session is one connection; idle is false while the server may still answer the last statement.
	session struct {
		pg   *pgconn.PgConn
		idle bool
	}

	// stateError is an error Postgres sent.
	stateError struct{ state, text string }

	// result is what a query printed; cutRows and cutBytes name the limit that cut it.
	result struct {
		out               strings.Builder
		rows              int
		cutRows, cutBytes bool
	}

	// plan is EXPLAIN's estimate of the whole query.
	plan struct {
		cost float64
		rows int64
	}
)

func (e *stateError) Error() string { return e.text }

// exec runs one statement by the extended protocol, which takes no second one, and hands row each row, the column names
// first; maxRows 0 is all of them.
func (s *session) exec(ctx context.Context, sql string, maxRows uint32, row func(values [][]byte) error) error {
	if err := ctx.Err(); err != nil {
		return err //nolint:wrapcheck // the caller reads which end it was
	}

	if !s.idle {
		return errBusy
	}

	f := s.pg.Frontend()
	f.Send(&pgproto3.Parse{Query: sql})
	f.Send(&pgproto3.Bind{})
	f.Send(&pgproto3.Describe{ObjectType: portal})
	f.Send(&pgproto3.Execute{MaxRows: maxRows})
	f.Send(&pgproto3.Sync{})

	s.idle = false
	_ = s.pg.Conn().SetWriteDeadline(time.Now().Add(sendWait))

	if err := f.Flush(); err != nil {
		return fmt.Errorf("send the statement: %w", err)
	}

	return s.receive(ctx, row)
}

// receive reads the answer to one statement up to the server's ready.
func (s *session) receive(ctx context.Context, row func(values [][]byte) error) error {
	var failed error

	for {
		msg, err := s.pg.ReceiveMessage(ctx)
		if err != nil {
			return errors.Join(failed, readError(ctx, err))
		}

		switch m := msg.(type) {
		case *pgproto3.ErrorResponse:
			failed = errors.Join(failed, pgStateError(pgconn.ErrorResponseToPgError(m)))
		case *pgproto3.RowDescription:
			names := make([][]byte, len(m.Fields))
			for i := range m.Fields {
				names[i] = m.Fields[i].Name
			}

			err = give(row, names)
		case *pgproto3.DataRow:
			err = give(row, m.Values)
		case *pgproto3.ReadyForQuery:
			s.idle = true

			return failed
		}

		if err != nil {
			return err
		}
	}
}

func give(row func(values [][]byte) error, values [][]byte) error {
	if row == nil {
		return nil
	}

	return row(values)
}

func readError(ctx context.Context, err error) error {
	var (
		pgErr *pgconn.PgError
		long  *pgproto3.ExceededMaxBodyLenErr
	)

	switch {
	case ctx.Err() != nil:
		return ctx.Err() //nolint:wrapcheck // the caller reads which end it was
	case errors.As(err, &pgErr):
		return pgStateError(pgErr)
	case errors.As(err, &long):
		return errCut
	}

	return errBroke
}

func pgStateError(e *pgconn.PgError) error {
	text := e.Severity + ": " + e.Message + " (SQLSTATE " + e.Code + ")"

	if e.Detail != "" {
		text += "\nDETAIL: " + e.Detail
	}

	if e.Hint != "" {
		text += "\nHINT: " + e.Hint
	}

	if e.Position > 0 {
		text += "\nat character " + strconv.Itoa(int(e.Position))
	}

	return &stateError{state: e.Code, text: text}
}

// begin opens a read-only transaction no later statement can turn to writing.
func (s *session) begin(ctx context.Context) error {
	if err := s.exec(ctx, beginRead, 0, nil); err != nil {
		return err
	}

	return s.exec(ctx, snapshot, 0, nil)
}

// explain is the plan of sql, nil when EXPLAIN fails; it runs in its own transaction, which it ends.
func (s *session) explain(ctx context.Context, sql string) *plan {
	defer func() { _ = s.exec(ctx, rollback, 0, nil) }()

	if s.begin(ctx) != nil ||
		s.exec(ctx, "SET LOCAL statement_timeout = "+strconv.FormatInt(explainWait.Milliseconds(), 10), 0, nil) != nil {
		return nil
	}

	var (
		text []byte
		n    int
	)

	err := s.exec(ctx, "EXPLAIN (FORMAT JSON) "+sql, 0, func(values [][]byte) error {
		n++
		if n == 2 && len(values) == 1 {
			text = slices.Clone(values[0])
		}

		return nil
	})
	if err != nil {
		return nil
	}

	//nolint:tagliatelle // EXPLAIN's own keys
	var plans []struct {
		Plan struct {
			Cost float64 `json:"Total Cost"`
			Rows float64 `json:"Plan Rows"`
		} `json:"Plan"`
	}

	if json.Unmarshal(text, &plans) != nil || len(plans) != 1 {
		return nil
	}

	return &plan{cost: plans[0].Plan.Cost, rows: int64(plans[0].Plan.Rows)}
}

// query runs sql in its own read-only transaction and prints tab-separated lines, the column names first. It asks the
// server for one row past the limit, so that a cut answer is known without reading the rest.
func (s *session) query(ctx context.Context, sql string, rows int, bytes int64, res *result) error {
	if err := s.begin(ctx); err != nil {
		return err
	}

	named := false

	err := s.exec(ctx, sql, uint32(rows)+1, func(values [][]byte) error { //nolint:gosec // Validate bounds rows
		if named && res.rows == rows {
			res.cutRows = true

			return nil
		}

		text := line(values)
		if int64(res.out.Len()+len(text)) > bytes {
			return errCut
		}

		res.out.WriteString(text)

		if named {
			res.rows++
		}

		named = true

		return nil
	})
	if errors.Is(err, errCut) {
		res.cutBytes = true

		return nil
	}

	return err
}

// line is values as a line of COPY's text format.
func line(values [][]byte) string {
	escapes := strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	cells := make([]string, len(values))

	for i, v := range values {
		if v == nil {
			cells[i] = `\N`

			continue
		}

		cells[i] = escapes.Replace(string(v))
	}

	return strings.Join(cells, "\t") + "\n"
}

// settle cancels on the server what still runs there, rolls back and closes the connection; ctx's end does not stop it.
func (s *session) settle(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWait)
	defer cancel()

	if !s.idle && !s.pg.IsClosed() {
		_ = s.pg.CancelRequest(ctx)
		_ = s.receive(ctx, nil)
	}

	if s.idle {
		_ = s.exec(ctx, rollback, 0, nil)
	}

	_ = s.pg.Close(ctx)

	select {
	case <-s.pg.CleanupDone():
	case <-ctx.Done():
	}
}
