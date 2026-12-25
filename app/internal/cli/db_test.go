package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	pgdb "patrol/internal/db"
	"patrol/internal/devkube"
	"patrol/internal/sock"
	"patrol/internal/tasktracker/trackertest"
	"patrol/internal/testkit"
)

func TestDBWithoutServer(t *testing.T) {
	t.Parallel()

	k, markers := jiraConfigCtx(t, "https://jira.invalid")
	k.dbSocket = socketAt(filepath.Join(t.TempDir(), "db.sock"))

	if err := (&DBCmd{Target: "pg", SQL: "select 1"}).Run(k); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Run: %v, want %v", err, ErrNotRunning)
	}

	noCredentialRuns(t, k, markers)
}

func TestDevkubeQuerySendsToDB(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	k, a := builtApp(t)
	n := trackertest.New()
	k.wire, k.dbSocket = sock.Wire{Listen: n.Listen, Dial: n.Dial}, socketAt("db")

	a.Devkube.Queries = map[string]devkube.Query{
		"users":   {Target: "stage", Service: "demo", Args: []string{"name"}, SQL: "select '{name}'"},
		"aimless": {Service: "demo", SQL: "select 1"},
	}

	done, asked := make(chan error, 1), make(chan pgdb.Request, 8)

	go func() {
		done <- k.wire.Serve(t.Context(), "db", sock.Options{Name: "db", Timeout: time.Minute},
			func(_ context.Context, line []byte) []byte {
				var q pgdb.Request
				if uerr := json.Unmarshal(line, &q); uerr != nil {
					t.Errorf("request %q: %v", line, uerr)
				}

				asked <- q

				out, _ := json.Marshal(pgdb.Reply{Out: "id\n1\n"})

				return out
			})
	}()

	t.Cleanup(func() {
		if serr := <-done; serr != nil {
			t.Error(serr)
		}
	})

	testkit.Eventually(t, "the server listens", func() bool {
		_, perr := pgdb.Ask(t.Context(), k.wire, "db", &pgdb.Request{})

		return perr == nil
	})
	<-asked

	var err error

	out := captureStdout(t, func() { err = (&DevkubeQuery{Name: "users", Args: []string{"bob"}}).Run(k) })
	if err != nil || out != "id\n1\n" {
		t.Fatalf("Run printed %q: %v", out, err)
	}

	if q := <-asked; q.Target != "stage/demo" || q.SQL != "select 'bob'" {
		t.Errorf("asked %q %q", q.Target, q.SQL)
	}

	err = (&DevkubeQuery{Name: "aimless"}).Run(k)
	if ec, ok := errors.AsType[exitError](err); !ok || ec.code != exitUsage || len(asked) != 0 {
		t.Errorf("empty target: %v, %d asked", err, len(asked))
	}
}

func TestDBPrintsReply(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	n := trackertest.New()
	k := &Ctx{Context: t.Context(), wire: sock.Wire{Listen: n.Listen, Dial: n.Dial}, dbSocket: socketAt("db")}

	replies := map[string]pgdb.Reply{
		"rows":    {Out: "id\n1\n"},
		"cut":     {Out: "id\n1\n", Notice: "cut after 1 rows"},
		"refused": {Refusal: "refused SQL"},
		"failed":  {Error: "the connection failed"},
	}

	done := make(chan error, 1)

	go func() {
		done <- k.wire.Serve(t.Context(), "db", sock.Options{Name: "db", Timeout: time.Minute},
			func(_ context.Context, line []byte) []byte {
				var q pgdb.Request
				if err := json.Unmarshal(line, &q); err != nil {
					t.Errorf("request %q: %v", line, err)
				}

				out, _ := json.Marshal(replies[q.Target])

				return out
			})
	}()

	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	testkit.Eventually(t, "the server listens", func() bool {
		_, err := pgdb.Ask(t.Context(), k.wire, "db", &pgdb.Request{Target: "rows"})

		return err == nil
	})

	for _, tc := range []struct {
		target, out, notice string
		code                int
	}{
		{target: "rows", out: "id\n1\n"},
		{target: "cut", out: "id\n1\n", notice: "db: cut after 1 rows\n"},
		{target: "refused", code: exitUsage},
		{target: "failed", code: 1},
	} {
		var (
			err error
			out string
		)

		notice := captureStderr(t, func() {
			out = captureStdout(t, func() { err = (&DBCmd{Target: tc.target, SQL: "select 1"}).Run(k) })
		})

		code := 0
		if ec, ok := errors.AsType[exitError](err); ok {
			code = ec.code
		} else if err != nil {
			code = 1
		}

		if out != tc.out || notice != tc.notice || code != tc.code {
			t.Errorf("%s: printed %q, stderr %q, exit %d (%v)", tc.target, out, notice, code, err)
		}
	}
}
