package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/sock"
	"patrol/internal/tasktracker/trackertest"
	"patrol/internal/testkit"
)

func TestDirectTarget(t *testing.T) {
	t.Parallel()

	b := newBench(t, direct(t))

	got := b.rows(t, `select id, 'a' as b, null as c, '' as d, concat('x', chr(9), 'y', chr(10), 'z\', chr(13)) as e from note`)
	if want := "id\tb\tc\td\te\n1\ta\t" + `\N` + "\t\t" + `x\ty\nz\\\r` + "\n"; got != want {
		t.Errorf("printed %q, want %q", got, want)
	}

	files, err := os.ReadDir(b.dir)
	noErr(t, err)

	if len(files) != 1 || files[0].Name() != filepath.Base(b.serviceFile()) {
		t.Errorf("files %v, want no tunnel", files)
	}
}

// TestDirectWantsTLS: the default tls takes no server without TLS, and gives it neither the user nor the password.
func TestDirectWantsTLS(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	noErr(t, err)

	got := make(chan []byte, 1)

	go func() {
		conn, aerr := l.Accept()
		if aerr != nil {
			got <- nil

			return
		}
		defer conn.Close()

		buf := make([]byte, 1<<10)
		n, _ := conn.Read(buf)
		_, _ = conn.Write([]byte("N"))

		more, _ := conn.Read(buf[n:])

		got <- buf[:n+more]
	}()

	_, port, err := net.SplitHostPort(l.Addr().String())
	noErr(t, err)

	b := newBench(t, &Target{Direct: &Direct{}, User: Value{Literal: readerUser}, Password: Secret{Value{Literal: readerWord}},
		Host: Value{Literal: "127.0.0.1"}, Port: Value{Literal: port}, Database: Value{Literal: "postgres"}})
	rep := b.ask(t.Context(), t, "select 1")
	noErr(t, l.Close())

	if sent := string(<-got); len(sent) != 8 {
		t.Errorf("sent %q, want the TLS request alone", sent)
	}

	if r := lastRow(t, b.db); rep.Error == "" || rep.Out != "" || r.Status != StatusError {
		t.Errorf("reply %+v, row %+v", rep, r)
	}
}

// TestReadOnlyOnPostgres sends what Check refuses to the server itself.
func TestReadOnlyOnPostgres(t *testing.T) {
	t.Parallel()

	tg := direct(t)
	b := newBench(t, tg)
	tg, err := b.c.find("pg")
	noErr(t, err)

	for _, sql := range []string{
		"insert into note values (2)",
		"with x as (insert into note values (2) returning id) select id from x",
		"select 1; insert into note values (2)",
		"commit; insert into note values (2)",
		"set transaction read write; insert into note values (2)",
		"do $$ begin set transaction read write; insert into note values (2); end $$",
		"do $$ begin perform set_config('transaction_read_only', 'off', false); insert into note values (2); end $$",
		"do $$ begin commit; set default_transaction_read_only = off; insert into note values (2); end $$",
	} {
		var (
			e   Ended
			res result
			pg  *stateError
		)

		if _, err := b.runOn(t.Context(), tg, &Request{Target: "pg", SQL: sql}, &e, &res); !errors.As(err, &pg) {
			t.Errorf("%s: %v, want an error of Postgres", sql, err)
		}
	}

	if got := ownerValue(t, "select count(*) from note"); got != "1" {
		t.Errorf("%s notes, want the seeded one", got)
	}
}

func TestEnvironmentIgnored(t *testing.T) { //nolint:paralleltest // t.Setenv
	tg := direct(t)
	tg.SearchPath = "public"
	home := t.TempDir()

	noErr(t, os.WriteFile(filepath.Join(home, ".pgpass"), []byte("*:*:*:*:wrong-word\n"), 0o600))
	noErr(t, os.WriteFile(filepath.Join(home, ".pg_service.conf"), []byte("[other]\nhost=127.0.0.9\nuser=other\n"), 0o600))

	b := newBench(t, tg)

	for name, v := range map[string]string{
		"HOME": home, "PGPASSFILE": filepath.Join(home, ".pgpass"), "PGSERVICE": "other",
		"PGSERVICEFILE": filepath.Join(home, ".pg_service.conf"), "PGHOST": "127.0.0.9", "PGPORT": "1", "PGUSER": "other",
		"PGPASSWORD": "wrong-word", "PGDATABASE": "other", "PGSSLMODE": "verify-full", "PGSSLROOTCERT": "/none", "PGSSLCERT": "/none",
		"PGSSLKEY": "/none", "PGAPPNAME": "other", "PGOPTIONS": "-c search_path=other", "PGCONNECT_TIMEOUT": "x",
		"PGTARGETSESSIONATTRS": "read-write", "PGTZ": "Asia/Tokyo",
	} {
		t.Setenv(name, v)
	}

	got := b.rows(t, "select concat_ws(' ', current_user, current_database(), current_setting('application_name'), current_setting('search_path')) as s")
	if want := "s\n" + readerUser + " postgres patrol public\n"; got != want {
		t.Errorf("session %q, want %q", got, want)
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()

	tg := direct(t)
	tg.Rows, tg.Bytes, tg.Timeout = 3, 100, testkit.Bound(20*time.Second)
	b := newBench(t, tg)

	for _, tc := range []struct {
		name, sql   string
		rows, bytes int64
		cut         bool
	}{
		{name: "the most rows", sql: "select g from generate_series(1, 3) g", rows: 3, bytes: 8},
		// The rows past the one that shows the cut take longer than the timeout.
		{name: "more rows", rows: 3, bytes: 8, cut: true,
			sql: "select g from generate_series(1, 9) g where g < 5 or pg_sleep(600) is null"},
		{name: "more bytes", sql: "select repeat('x', 45) as g from generate_series(1, 3) g", rows: 2, bytes: 94, cut: true},
		{name: "bytes past the most once escaped", sql: "select repeat(chr(10), 60) as g", bytes: 2, cut: true},
		{name: "one long value", sql: "select repeat('x', 1000000) as g", bytes: 2, cut: true},
	} {
		rep := b.ask(t.Context(), t, tc.sql)
		if rep.Error != "" || rep.Refusal != "" || (rep.Notice != "") != tc.cut {
			t.Errorf("%s: %+v, want cut %v", tc.name, rep, tc.cut)
		}

		if r := lastRow(t, b.db); r.Status != StatusOK || r.Rows != tc.rows || r.Bytes != tc.bytes || int64(len(rep.Out)) != tc.bytes {
			t.Errorf("%s: row %+v, printed %d bytes", tc.name, r, len(rep.Out))
		}
	}
}

// active counts the queries holding mark that run on the server.
func active(t *testing.T, mark string) string {
	t.Helper()

	return ownerValue(t, "select count(*) from pg_stat_activity where state = 'active' and pid <> pg_backend_pid() and query like '%"+mark+"%'")
}

func TestCancelOnServer(t *testing.T) {
	t.Parallel()

	t.Run("timeout", func(t *testing.T) {
		t.Parallel()

		tg := direct(t)
		tg.Timeout = time.Second
		b := newBench(t, tg)

		rep := b.ask(t.Context(), t, "select pg_sleep(600), 'mark-late'")
		if n := active(t, "mark-late"); rep.Error == "" || n != "0" {
			t.Errorf("reply %+v, %s still run", rep, n)
		}

		if r := lastRow(t, b.db); r.Status != StatusTimeout || r.Run < 1000 {
			t.Errorf("row %+v", r)
		}
	})

	t.Run("the caller leaves", func(t *testing.T) {
		t.Parallel()

		b := newBench(t, direct(t))
		n := trackertest.New()
		b.o.Wire = sock.Wire{Listen: n.Listen, Dial: n.Dial}

		served := make(chan error, 1)
		go func() { served <- b.Serve(t.Context(), "s") }()

		t.Cleanup(func() {
			if err := <-served; err != nil {
				t.Error(err)
			}
		})

		ctx, leave := context.WithCancel(t.Context())
		defer leave()

		asked := make(chan error, 1)

		testkit.Eventually(t, "the server listens", func() bool {
			conn, err := n.Dial(t.Context(), "s")
			if err == nil {
				_ = conn.Close()
			}

			return err == nil
		})

		go func() {
			_, err := Ask(ctx, b.o.Wire, "s", &Request{Target: "pg", SQL: "select pg_sleep(600), 'mark-left'"})
			asked <- err
		}()

		testkit.Eventually(t, "the query runs", func() bool { return active(t, "mark-left") == "1" })

		if r := lastRow(t, b.db); r.Status != StatusRunning {
			t.Errorf("row %+v while the query runs", r)
		}

		leave()

		if err := <-asked; err == nil {
			t.Error("the caller that left got a reply")
		}

		testkit.Eventually(t, "the row ends", func() bool { return lastRow(t, b.db).Status == StatusCancelled })

		if n := active(t, "mark-left"); n != "0" {
			t.Errorf("%s still run", n)
		}
	})
}

func TestCancelByID(t *testing.T) {
	t.Parallel()

	b := newBench(t, direct(t))
	ctx := t.Context()

	for _, tc := range []struct {
		mark string
		stop func(id int64)
	}{
		{"mark-cli", func(id int64) {
			if rep := b.send(ctx, t, &Request{Op: OpCancel, ID: id}); rep.Out != fmt.Sprintf("query #%d was stopped\n", id) {
				t.Errorf("cancel: %+v", rep)
			}
		}},
		{"mark-page", func(id int64) {
			done, err := b.Stop(ctx, id, "")
			noErr(t, err)
			<-done
		}},
	} {
		got := make(chan *Reply, 1)

		go func() { got <- b.send(ctx, t, &Request{Target: "pg", SQL: "select pg_sleep(600), '" + tc.mark + "'"}) }()

		testkit.Eventually(t, "the query runs", func() bool { return active(t, tc.mark) == "1" })

		tc.stop(b.runningIDs(t)[0])

		if rep := <-got; rep.Error != errStopped.Error() {
			t.Errorf("%s: %+v", tc.mark, rep)
		}

		testkit.Eventually(t, "the backend ends the query", func() bool {
			return ownerValue(t, "select count(*) from pg_stat_activity where pid <> pg_backend_pid() and query like '%"+tc.mark+"%'") == "0"
		})
	}
}

// hanging is a bench whose queries run until stopped, as their password command does not end.
func hanging(t *testing.T) *bench {
	t.Helper()

	return newBench(t, &Target{Direct: &Direct{}, User: Value{Literal: readerUser}, Password: Secret{Value{Argv: []string{"sleep", "600"}}},
		Host: Value{Literal: "127.0.0.1"}, Port: Value{Literal: "1"}, Database: Value{Literal: "postgres"}})
}

func (b *bench) send(ctx context.Context, t *testing.T, r *Request) *Reply {
	t.Helper()

	line, err := json.Marshal(r)
	if err != nil {
		t.Error(err)
	}

	return b.answer(ctx, line)
}

// runningIDs are the ids of the running rows, newest first.
func (b *bench) runningIDs(t *testing.T) []int64 {
	t.Helper()

	queries, err := b.repo.Queries(t.Context(), 0)
	noErr(t, err)

	ids := make([]int64, 0, len(queries))
	for i := range queries {
		ids = append(ids, queries[i].ID)
	}

	return ids
}

// start sends a query of session and returns its row's id once it runs, with what gets its reply.
func (b *bench) start(t *testing.T, session string) (id int64, got <-chan *Reply) {
	t.Helper()

	before := len(b.runningIDs(t))
	replied := make(chan *Reply, 1)

	go func() { replied <- b.send(t.Context(), t, &Request{Target: "pg", SQL: "select 1", Session: session}) }()

	testkit.Eventually(t, "the query is registered", func() bool {
		ids := b.runningIDs(t)

		return len(ids) > before && b.lookup(ids[0]) != nil
	})

	return b.runningIDs(t)[0], replied
}

func TestStop(t *testing.T) {
	t.Parallel()

	b := hanging(t)
	id, got := b.start(t, "chat-1")
	cancel := func(id int64, session string) *Reply {
		return b.send(t.Context(), t, &Request{Op: OpCancel, ID: id, Session: session})
	}

	if rep := b.send(t.Context(), t, &Request{Op: OpList, Session: "chat-2"}); len(rep.Queries) != 1 || rep.Queries[0].ID != id {
		t.Errorf("list: %+v", rep)
	}

	if rep := cancel(id, "chat-2"); rep.Refusal == "" || b.lookup(id) == nil {
		t.Errorf("a foreign session: %+v", rep)
	}

	if rep := cancel(id+100, "chat-1"); rep.Refusal == "" {
		t.Errorf("an unknown id: %+v", rep)
	}

	if rep := cancel(id, "chat-1"); rep.Out != fmt.Sprintf("query #%d was stopped\n", id) {
		t.Errorf("its own session: %+v", rep)
	}

	if rep := <-got; rep.Error != errStopped.Error() || lastRow(t, b.db).Status != StatusCancelled {
		t.Errorf("the stopped caller: %+v, row %+v", rep, lastRow(t, b.db))
	}

	if rep := cancel(id, "chat-1"); rep.Out != fmt.Sprintf("query #%d had already ended: cancelled\n", id) {
		t.Errorf("an ended query: %+v", rep)
	}

	if _, err := b.Stop(t.Context(), id, ""); !errors.Is(err, ErrEnded) {
		t.Errorf("Stop of an ended query: %v", err)
	}

	id, got = b.start(t, "chat-2")
	done, err := b.Stop(t.Context(), id, "")
	noErr(t, err)
	<-done
	<-got
}

func TestSwitchOffStopsQueries(t *testing.T) {
	t.Parallel()

	b := hanging(t)

	var off atomic.Bool

	b.o.Off = func(context.Context) bool { return off.Load() }

	_, first := b.start(t, "")
	_, second := b.start(t, "")

	off.Store(true)

	for _, got := range []<-chan *Reply{first, second} {
		if rep := <-got; rep.Error != errStopped.Error() {
			t.Errorf("a running query: %+v", rep)
		}
	}

	if rep := b.send(t.Context(), t, &Request{Target: "pg", SQL: "select 1"}); rep.Refusal == "" || len(b.runningIDs(t)) != 0 {
		t.Errorf("a new query: %+v", rep)
	}
}

func TestCancelWhileFull(t *testing.T) {
	t.Parallel()

	b := hanging(t)
	n := trackertest.New()
	b.o.Wire = sock.Wire{Listen: n.Listen, Dial: n.Dial}

	served := make(chan error, 1)
	go func() { served <- b.Serve(t.Context(), "s") }()

	testkit.Eventually(t, "the server listens", func() bool {
		_, err := Ask(t.Context(), b.o.Wire, "s", &Request{Op: OpList})

		return err == nil
	})

	var wg sync.WaitGroup

	ctx, leave := context.WithCancel(t.Context())

	for range maxRunning + 1 {
		wg.Go(func() { _, _ = Ask(ctx, b.o.Wire, "s", &Request{Target: "pg", SQL: "select 1"}) })
	}

	t.Cleanup(func() {
		if err := <-served; err != nil {
			t.Error(err)
		}
	})

	defer wg.Wait()
	defer leave()

	testkit.Eventually(t, "every place is taken", func() bool { return len(b.runningIDs(t)) == maxRunning })

	id := b.runningIDs(t)[0]

	rep, err := Ask(t.Context(), b.o.Wire, "s", &Request{Op: OpCancel, ID: id})
	if err != nil || rep.Out != fmt.Sprintf("query #%d was stopped\n", id) {
		t.Errorf("cancel: %+v, %v", rep, err)
	}

	testkit.Eventually(t, "the waiting query runs", func() bool {
		ids := b.runningIDs(t)

		return len(ids) == maxRunning && ids[0] > id && b.lookup(ids[0]) != nil
	})
}

func TestExplain(t *testing.T) {
	t.Parallel()

	b := newBench(t, direct(t))

	for _, sql := range []string{"select id from note", "with x as (select id from note) select id from x", "table note", "values (1)"} {
		b.rows(t, sql)

		if r := lastRow(t, b.db); !r.Cost.Valid || !r.Est.Valid || r.Est.Int64 < 1 {
			t.Errorf("%s: row %+v, want a cost and its rows", sql, r)
		}
	}

	b.rows(t, "show search_path")

	if r := lastRow(t, b.db); r.Cost.Valid || r.Est.Valid {
		t.Errorf("show has a plan: %+v", r)
	}

	rep := b.ask(t.Context(), t, "select picky()")
	if r := lastRow(t, b.db); !reflect.DeepEqual(rep, &Reply{Out: "picky\n7\n"}) || r.Status != StatusOK || r.State != "" || r.Cost.Valid || r.Est.Valid {
		t.Errorf("a failed EXPLAIN: reply %+v, row %+v", rep, r)
	}

	tg, err := b.c.find("pg")
	noErr(t, err)

	a, err := readAccess(t.Context(), tg)
	noErr(t, err)

	noErr(t, b.reach(t.Context(), tg, a, func(r *route) error {
		conn, cerr := b.connect(t.Context(), tg, a, r)
		if cerr != nil {
			return cerr
		}

		ses := &session{pg: conn, idle: true}
		defer ses.settle(t.Context())

		if p := ses.explain(t.Context(), "select 1"); p == nil || conn.TxStatus() != 'I' {
			t.Errorf("after EXPLAIN: plan %v, transaction %c, want its own one ended", p, conn.TxStatus())
		}

		return nil
	}))
}

// TestCredentialsNowhere: neither the user nor the password shows in a reply, a reported error or the journal.
func TestCredentialsNowhere(t *testing.T) {
	t.Parallel()

	broken := func(edit func(*Target)) *bench {
		tg := direct(t)
		tg.User, tg.Password = Value{Argv: []string{"echo", readerUser}}, Secret{Value{Argv: []string{"echo", readerWord}}}
		edit(tg)

		return newBench(t, tg)
	}

	for _, tc := range []struct {
		name, sql, status string
		b                 *bench
	}{
		{"a query", "select 1", StatusOK, broken(func(*Target) {})},
		{"an error that quotes the user", "select concat('" + readerUser[:3] + "', '" + readerUser[3:] + "')::int", StatusError, broken(func(*Target) {})},
		{"a password the server refuses", "select 1", StatusError, broken(func(tg *Target) { tg.Password.Argv = []string{"echo", readerWord + "-old"} })},
		{"a command that fails", "select 1", StatusError, broken(func(tg *Target) {
			tg.Password.Argv = []string{"sh", "-c", "echo " + readerWord + "; echo " + readerWord + " >&2; exit 3"}
		})},
		{"a host that does not answer", "select 1", StatusError, broken(func(tg *Target) { tg.Port.Literal = "1" })},
	} {
		rep := tc.b.ask(t.Context(), t, tc.sql)

		if r := lastRow(t, tc.b.db); r.Status != tc.status || (rep.Error != "") != (tc.status == StatusError) {
			t.Errorf("%s: reply %+v, row %+v", tc.name, rep, r)
		}

		shown, err := json.Marshal(rep)
		noErr(t, err)

		shown = fmt.Append(shown, tc.b.fails, lastRow(t, tc.b.db), journalText(t, tc.b))

		for _, word := range []string{readerUser, readerWord} {
			if strings.Contains(string(shown), word) {
				t.Errorf("%s: %s shows in %s", tc.name, word, shown)
			}
		}
	}
}

// journalText is every event the queries left.
func journalText(t *testing.T, b *bench) string {
	t.Helper()

	var out string

	noErr(t, b.db.QueryRowContext(t.Context(), `SELECT coalesce(group_concat(kind || payload), '') FROM event`).Scan(&out))

	return out
}
