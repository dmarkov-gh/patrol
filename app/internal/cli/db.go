package cli

import (
	"errors"
	"fmt"
	"os"

	pgdb "patrol/internal/db"
	"patrol/internal/patrol"
	"patrol/internal/sock"
)

// DBCmd is `patrol db`: exit 2 for a query the running patrol refused, 1 for one that failed.
type DBCmd struct {
	Target string `arg:"" help:"a target of db.targets; TARGET/NAME for one with a {name}"`
	SQL    string `arg:"" name:"sql" help:"one statement: select, with, table, values, explain or show; no $, comments, E'…' or quoted identifiers"`
}

// Run prints the rows to stdout and a cut to stderr. Only the running patrol reads the credentials and reaches the target.
func (c *DBCmd) Run(k *Ctx) error {
	return askDB(k, c.Target, c.SQL)
}

func askDB(k *Ctx, target, query string) error {
	socket := k.dbSocket
	if socket == nil {
		socket = patrol.DBSocket
	}

	path, err := socket()
	if err != nil {
		return err
	}

	rep, err := pgdb.Ask(k.Context, k.wire, path, &pgdb.Request{Target: target, SQL: query, Session: k.caller().session})
	if errors.Is(err, sock.ErrNoServer) {
		return fmt.Errorf("%w: only a running patrol runs queries, start it with `patrol run`", ErrNotRunning)
	}

	switch {
	case err != nil:
		return err
	case rep.Refusal != "":
		return exitError{fmt.Errorf("db: %s", rep.Refusal), exitUsage}
	case rep.Error != "":
		return fmt.Errorf("db: %s", rep.Error)
	}

	if rep.Notice != "" {
		_, _ = fmt.Fprintln(os.Stderr, "db:", rep.Notice)
	}

	fmt.Print(rep.Out)

	return nil
}
