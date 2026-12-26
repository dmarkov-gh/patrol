package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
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

	if err := (&DBQueryCmd{Target: "pg", SQL: "select 1"}).Run(k); !errors.Is(err, ErrNotRunning) {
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
		"list":    {Queries: []pgdb.Query{{ID: 4, Status: "running", Target: "pg", Who: "chat", SQL: "select\n1"}}},
		"cancel4": {Out: "query #4 was stopped\n"},
		"cancel5": {Refusal: "refused: no query #5"},
	}

	done := make(chan error, 1)

	go func() {
		done <- k.wire.Serve(t.Context(), "db", sock.Options{Name: "db", Timeout: time.Minute},
			func(_ context.Context, line []byte) []byte {
				var q pgdb.Request
				if err := json.Unmarshal(line, &q); err != nil {
					t.Errorf("request %q: %v", line, err)
				}

				key := q.Target
				if q.Op != "" {
					key = q.Op
				}

				if q.Op == pgdb.OpCancel {
					key += strconv.FormatInt(q.ID, 10)
				}

				out, _ := json.Marshal(replies[key])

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

	type runner = interface{ Run(k *Ctx) error }

	query := func(target string) runner { return &DBQueryCmd{Target: target, SQL: "select 1"} }

	for _, tc := range []struct {
		target, out, notice string
		code                int
		cmd                 runner
	}{
		{target: "rows", cmd: query("rows"), out: "id\n1\n"},
		{target: "cut", cmd: query("cut"), out: "id\n1\n", notice: "db: cut after 1 rows\n"},
		{target: "refused", cmd: query("refused"), code: exitUsage},
		{target: "failed", cmd: query("failed"), code: 1},
		{target: "list", cmd: &DBListCmd{}, out: "#4\trunning\tpg\tchat\twait 0s\trun 0s\t0 rows\tselect 1\n"},
		{target: "cancel 4", cmd: &DBCancelCmd{ID: 4}, out: "query #4 was stopped\n"},
		{target: "cancel 5", cmd: &DBCancelCmd{ID: 5}, code: exitUsage},
	} {
		var (
			err error
			out string
		)

		notice := captureStderr(t, func() {
			out = captureStdout(t, func() { err = tc.cmd.Run(k) })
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
