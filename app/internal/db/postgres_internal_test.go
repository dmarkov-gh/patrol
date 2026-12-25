package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
)

const (
	pgImage = "postgres:15.7-alpine"
	// pgLife ends a container whose test binary was killed, in seconds.
	pgLife = "1200"

	ownerWord  = "owner-word"
	readerUser = "reader_role"
	readerWord = "S3cret-word"

	// seed gives the reader every right on note, so only the session's own bounds stop a write. picky fails where
	// EXPLAIN plans it: the settings show EXPLAIN's own statement_timeout there.
	seed = `
CREATE ROLE ` + readerUser + ` LOGIN PASSWORD '` + readerWord + `';
CREATE TABLE note (id int);
INSERT INTO note VALUES (1);
GRANT ALL ON note TO ` + readerUser + `;
CREATE FUNCTION picky() RETURNS int LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN
	IF current_setting('statement_timeout') = '5s' THEN RAISE EXCEPTION 'explained'; END IF;
	RETURN 7;
END $$;`
)

// pg is the package's one Postgres, started by the first test that needs it.
var pg struct {
	once     sync.Once
	id, port string
	err      error
}

func TestMain(m *testing.M) {
	code := repotest.Run(m)

	if pg.id != "" {
		_ = exec.Command("docker", "rm", "--force", pg.id).Run() //nolint:noctx // TestMain has none
	}

	os.Exit(code)
}

func docker(t *testing.T, args ...string) (string, error) {
	t.Helper()

	out, err := proc.Output(t.Context(), "docker", args...)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// postgres is the port on 127.0.0.1 of a seeded Postgres.
func postgres(t *testing.T) string {
	t.Helper()
	repotest.Docker(t)

	pg.once.Do(func() {
		pg.err = errors.New("postgres did not start")
		pg.err = startPostgres(t)
	})

	if pg.err != nil {
		t.Fatal(pg.err)
	}

	return pg.port
}

func startPostgres(t *testing.T) error {
	t.Helper()

	if _, err := docker(t, "image", "inspect", pgImage); err != nil {
		if _, err = docker(t, "pull", "--quiet", pgImage); err != nil {
			return err
		}
	}

	var err error

	pg.id, err = docker(t, "run", "--detach", "--rm", "--env", "POSTGRES_PASSWORD="+ownerWord, "--publish", "127.0.0.1::5432",
		"--entrypoint", "timeout", pgImage, pgLife, "docker-entrypoint.sh", "postgres", "-c", "fsync=off")
	if err != nil {
		return err
	}

	addr, err := docker(t, "port", pg.id, "5432/tcp")
	if err != nil {
		return err
	}

	if _, pg.port, err = net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("docker port: %w", err)
	}

	// The image's first server, which runs its init scripts, listens on no port.
	testkit.Eventually(t, "Postgres answers", func() bool {
		_, err = ownerExec(t, "SELECT 1")

		return err == nil
	})

	_, err = ownerExec(t, seed)

	return err
}

// ownerExec runs query as the superuser and returns the last statement's first value.
func ownerExec(t *testing.T, query string) (string, error) {
	t.Helper()

	c, err := pgconn.Connect(t.Context(), "postgres://postgres:"+ownerWord+"@127.0.0.1:"+pg.port+"/postgres?sslmode=disable")
	if err != nil {
		return "", err
	}
	defer c.Close(t.Context())

	res, err := c.Exec(t.Context(), query).ReadAll()
	if err != nil || len(res) == 0 || len(res[len(res)-1].Rows) == 0 {
		return "", err
	}

	return string(res[len(res)-1].Rows[0][0]), nil
}

func ownerValue(t *testing.T, query string) string {
	t.Helper()

	out, err := ownerExec(t, query)
	noErr(t, err)

	return out
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// bench is a server of one target, pg, over a journal of its own; fails is what the server reported.
type bench struct {
	*Server

	db    *sql.DB
	mu    sync.Mutex
	fails []error
}

// direct is the target of the package's Postgres with no tunnel and no TLS.
func direct(t *testing.T) *Target {
	t.Helper()

	return &Target{Direct: &Direct{TLS: TLSOff}, User: Value{Literal: readerUser}, Password: Secret{Value{Literal: readerWord}},
		Host: Value{Literal: "127.0.0.1"}, Port: Value{Literal: postgres(t)}, Database: Value{Literal: "postgres"}}
}

func newBench(t *testing.T, tg *Target) *bench {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), DB: filepath.Join(dir, "patrol.db")})
	noErr(t, err)

	c := &Config{Targets: map[string]Target{"pg": *tg}, Rows: 200, Bytes: 256 << 10, Timeout: testkit.Bound(30 * time.Second)}
	noErr(t, c.Validate())

	b := &bench{db: db}
	b.Server = New(c, db, &Options{Dir: filepath.Join(dir, "db"), Off: func(context.Context) bool { return false },
		Fail: func(_ context.Context, err error) {
			b.mu.Lock()
			defer b.mu.Unlock()

			b.fails = append(b.fails, err)
		}})

	noErr(t, b.clearTunnels())
	noErr(t, b.writeService())

	return b
}

func (b *bench) ask(ctx context.Context, t *testing.T, query string) *Reply {
	t.Helper()

	line, err := json.Marshal(Request{Target: "pg", SQL: query})
	noErr(t, err)

	return b.answer(ctx, line)
}

// rows asks query and returns what it printed; a query that did not run fails the test.
func (b *bench) rows(t *testing.T, query string) string {
	t.Helper()

	rep := b.ask(t.Context(), t, query)
	if rep.Error != "" || rep.Refusal != "" {
		t.Fatalf("%s: %+v", query, rep)
	}

	return rep.Out
}

// row is a db_query row; Cost and Est are invalid for no plan.
type row struct {
	Target, Session, Task, SQL, Status, State string
	Call, Est                                 sql.NullInt64
	Cost                                      sql.NullFloat64
	Wait, Run, Rows, Bytes                    int64
}

// lastRow is the newest db_query row, zero for none.
func lastRow(t *testing.T, db *sql.DB) row {
	t.Helper()

	var r row

	err := db.QueryRowContext(t.Context(), `SELECT target, session, task, sql, status, sqlstate, call_id, est_rows, cost, wait_ms,
		run_ms, rows, bytes FROM db_query ORDER BY id DESC LIMIT 1`).Scan(&r.Target, &r.Session, &r.Task, &r.SQL, &r.Status, &r.State,
		&r.Call, &r.Est, &r.Cost, &r.Wait, &r.Run, &r.Rows, &r.Bytes)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}

	return r
}
