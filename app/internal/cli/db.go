package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	pgdb "patrol/internal/db"
	"patrol/internal/patrol"
	"patrol/internal/sock"
)

// sqlShown is the runes of a query's SQL `db list` prints.
const sqlShown = 100

type (
	// DBCmd is `patrol db`: exit 2 for a request the running patrol refused, 1 for one that failed.
	DBCmd struct {
		Query  DBQueryCmd  `cmd:"" name:"query" default:"withargs" help:"runs one query, the form without a subcommand"`
		List   DBListCmd   `cmd:"" name:"list" help:"lists the running and the last queries of every session"`
		Cancel DBCancelCmd `cmd:"" name:"cancel" help:"stops a running query by its id; a session stops its own only"`
	}

	// DBQueryCmd is `patrol db TARGET SQL`.
	DBQueryCmd struct {
		Target string `arg:"" help:"a target of db.targets; TARGET/NAME for one with a {name}"`
		SQL    string `arg:"" name:"sql" help:"one statement: select, with, table, values, explain or show; no $, comments, E'…' or quoted identifiers"`
	}

	// DBListCmd is `patrol db list`.
	DBListCmd struct{}

	// DBCancelCmd is `patrol db cancel ID`.
	DBCancelCmd struct {
		ID int64 `arg:"" help:"a query's id, as db list prints it"`
	}
)

// Run prints the rows to stdout and a cut to stderr. Only the running patrol reads the credentials and reaches the target.
func (c *DBQueryCmd) Run(k *Ctx) error {
	return askDB(k, c.Target, c.SQL)
}

// Run prints one line per query: id, status, target, who, wait, run, rows and the SQL.
func (*DBListCmd) Run(k *Ctx) error {
	rep, err := sendDB(k, &pgdb.Request{Op: pgdb.OpList})
	if err != nil {
		return err
	}

	for i := range rep.Queries {
		q := &rep.Queries[i]
		text := []rune(strings.Join(strings.Fields(q.SQL), " "))

		if len(text) > sqlShown {
			text = append(text[:sqlShown], '…')
		}

		fmt.Printf("#%d\t%s\t%s\t%s\twait %s\trun %s\t%d rows\t%s\n", q.ID, q.Status, q.Target, q.Who,
			time.Duration(q.Wait)*time.Millisecond, time.Duration(q.Run)*time.Millisecond, q.Rows, string(text))
	}

	return nil
}

// Run stops the query and prints how it ended.
func (c *DBCancelCmd) Run(k *Ctx) error {
	rep, err := sendDB(k, &pgdb.Request{Op: pgdb.OpCancel, ID: c.ID})
	if err != nil {
		return err
	}

	fmt.Print(rep.Out)

	return nil
}

func askDB(k *Ctx, target, query string) error {
	rep, err := sendDB(k, &pgdb.Request{Target: target, SQL: query})
	if err != nil {
		return err
	}

	if rep.Notice != "" {
		_, _ = fmt.Fprintln(os.Stderr, "db:", rep.Notice)
	}

	fmt.Print(rep.Out)

	return nil
}

// sendDB sends r as the caller's session; a refusal and a failure of the running patrol are its errors.
func sendDB(k *Ctx, r *pgdb.Request) (*pgdb.Reply, error) {
	socket := k.dbSocket
	if socket == nil {
		socket = patrol.DBSocket
	}

	path, err := socket()
	if err != nil {
		return nil, err
	}

	r.Session = k.caller().session

	rep, err := pgdb.Ask(k.Context, k.wire, path, r)
	if errors.Is(err, sock.ErrNoServer) {
		return nil, fmt.Errorf("%w: only a running patrol runs queries, start it with `patrol run`", ErrNotRunning)
	}

	switch {
	case err != nil:
		return nil, err
	case rep.Refusal != "":
		return nil, exitError{fmt.Errorf("db: %s", rep.Refusal), exitUsage}
	case rep.Error != "":
		return nil, fmt.Errorf("db: %s", rep.Error)
	}

	return rep, nil
}
