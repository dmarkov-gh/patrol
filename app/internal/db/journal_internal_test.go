package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/sock"
	"patrol/internal/tasktracker/trackertest"
	"patrol/internal/testkit"
)

// nowhere is a valid target nothing answers at.
func nowhere() *Target {
	return &Target{SSH: &SSH{Bastion: "me@bastion"}, User: Value{Literal: "u"}, Password: Secret{Value{Literal: "p"}},
		Host: Value{Literal: "pg.example"}, Port: Value{Literal: "5432"}, Database: Value{Literal: "d"}}
}

func execAll(t *testing.T, db *sql.DB, texts ...string) {
	t.Helper()

	for _, text := range texts {
		_, err := db.ExecContext(t.Context(), text)
		noErr(t, err)
	}
}

func TestJournalRow(t *testing.T) {
	t.Parallel()

	b := newBench(t, nowhere())
	r, now := b.repo, time.Unix(5000, 0)

	execAll(t, b.db,
		`INSERT INTO session (name, kind, state, task_key, started_at) VALUES ('K-1', 'planner', 'running', 'K-1', 1)`,
		`INSERT INTO call (id, at, session, command, verdict, reason, tool_use_id) VALUES
			(1, 4990, 'K-1', 'scripts/patrol db pg ''select 1''', 'allow', '', 't1'),
			(2, 4991, 'K-1', 'scripts/patrol db pg ''select 2''', 'allow', '', 't2'),
			(3, 4992, 'K-1', 'ls', 'allow', '', 't3')`)

	id, err := r.Start(t.Context(), &Request{Target: "pg", SQL: "select 1", Session: "K-1"}, StatusRunning, now)
	noErr(t, err)

	want := row{Target: "pg", Session: "K-1", Task: "K-1", SQL: "select 1", Status: StatusRunning, Call: sql.NullInt64{Int64: 1, Valid: true}}
	if got := lastRow(t, b.db); got != want {
		t.Errorf("started %+v, want %+v", got, want)
	}

	noErr(t, r.Finish(t.Context(), id, &Ended{Status: StatusOK, Wait: 2 * time.Second, Run: time.Second, Rows: 3, Bytes: 40,
		plan: &plan{cost: 1.5, rows: 9}}))

	want.Status, want.Wait, want.Run, want.Rows, want.Bytes = StatusOK, 2000, 1000, 3, 40
	want.Cost, want.Est = sql.NullFloat64{Float64: 1.5, Valid: true}, sql.NullInt64{Int64: 9, Valid: true}

	if got := lastRow(t, b.db); got != want {
		t.Errorf("finished %+v, want %+v", got, want)
	}

	id, err = r.Start(t.Context(), &Request{Target: "pg", SQL: "select 2 where 'password" + "=hunter22' <> ''", Session: "K-1"}, StatusRunning, now)
	noErr(t, err)
	noErr(t, r.Finish(t.Context(), id, &Ended{Status: StatusError, SQLState: "42P01"}))

	if got := lastRow(t, b.db); got.Call.Int64 != 2 || got.State != "42P01" || got.Cost.Valid || strings.Contains(got.SQL, "hunter22") {
		t.Errorf("failed %+v", got)
	}

	for id, want := range map[string]string{"t1": "3 rows", "t2": StatusError, "t3": "", "": ""} {
		if got, err := r.ResultOf(t.Context(), "K-1", id); err != nil || got != want {
			t.Errorf("result of call %q = %q, %v, want %q", id, got, err, want)
		}
	}

	if n, err := r.Prune(t.Context(), now.Unix()+1); n != 2 || err != nil {
		t.Errorf("pruned %d, %v", n, err)
	}
}

// TestRefusedRow: a query Check refuses reaches nothing and is journaled.
func TestRefusedRow(t *testing.T) {
	t.Parallel()

	b := newBench(t, nowhere())
	ctx := testkit.FakeBin(t.Context(), t, "ssh", "#!/bin/sh\ntouch "+filepath.Join(b.dir, "ran")+"\n")

	rep := b.ask(ctx, t, "delete from note")
	if r := lastRow(t, b.db); rep.Refusal == "" || rep.Error != "" || r.Status != StatusRefused {
		t.Errorf("reply %+v, row %+v", rep, r)
	}

	if _, err := os.Stat(filepath.Join(b.dir, "ran")); err == nil {
		t.Error("the tunnel was opened")
	}
}

func TestTunnelEnds(t *testing.T) {
	t.Parallel()

	b := newBench(t, nowhere())
	ctx := testkit.FakeBin(t.Context(), t, "ssh", "#!/bin/sh\necho 'no route to pg.example' >&2\nexit 255\n")

	rep := b.ask(ctx, t, "select 1")
	if !strings.Contains(rep.Error, "no route to") || strings.Contains(rep.Error, "pg.example") {
		t.Errorf("reply %+v, want ssh's last line without the host", rep)
	}

	if r := lastRow(t, b.db); r.Status != StatusError {
		t.Errorf("row %+v", r)
	}

	if got := tunnelFiles(t, b); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}

func TestPodTarget(t *testing.T) {
	t.Parallel()

	tg := direct(t)
	ctx := testkit.FakeBin(t.Context(), t, "kubectl", `#!/bin/sh
case "$*" in
*" get pod "*) echo pod/pg-0 ;;
*) echo "Forwarding from 127.0.0.1:`+tg.Port.Literal+` -> 5432"; exec sleep 600 ;;
esac
`)
	b := newBench(t, &Target{Pod: &Pod{Context: "c", Namespace: "n", Selector: "app=pg"}, User: tg.User, Password: tg.Password,
		Database: tg.Database})

	if rep := b.ask(ctx, t, "select id from note"); rep.Out != "id\n1\n" {
		t.Errorf("reply %+v", rep)
	}

	if got := tunnelFiles(t, b); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}

func tunnelFiles(t *testing.T, b *bench) []string {
	t.Helper()

	files, err := os.ReadDir(b.dir)
	noErr(t, err)

	return slices.Collect(func(yield func(string) bool) {
		for _, f := range files {
			if ext := filepath.Ext(f.Name()); (ext == recordExt || ext == socketExt) && !yield(f.Name()) {
				return
			}
		}
	})
}

// TestStartClearsLeftovers starts a server where one killed by kill -9 left a tunnel, a socket, a record whose pid is
// another process now, and a running query.
func TestStartClearsLeftovers(t *testing.T) {
	t.Parallel()

	b := newBench(t, nowhere())

	left := holdTunnel(t, b)
	testkit.Eventually(t, "the tunnel is recorded", func() bool { return len(tunnelFiles(t, b)) == 1 })

	bystander := holdTunnel(t, b)
	testkit.Eventually(t, "the bystander is recorded", func() bool { return len(tunnelFiles(t, b)) == 2 })
	reuse(t, filepath.Join(b.dir, "2"+recordExt))

	noErr(t, os.WriteFile(filepath.Join(b.dir, "9"+socketExt), nil, 0o600))

	_, err := b.repo.Start(t.Context(), &Request{Target: "pg", SQL: "select 1"}, StatusRunning, time.Now())
	noErr(t, err)

	noErr(t, b.leftovers(t.Context()))

	testkit.Await(t, "the left tunnel ends", left)

	select {
	case <-bystander:
		t.Error("another process with a recorded pid was killed")
	default:
	}

	if got := tunnelFiles(t, b); len(got) != 0 {
		t.Errorf("left %v", got)
	}

	if r := lastRow(t, b.db); r.Status != StatusLost {
		t.Errorf("row %+v", r)
	}
}

func TestServeWithoutTargetsClearsLeftovers(t *testing.T) {
	t.Parallel()

	b := newBench(t, nowhere())

	left := holdTunnel(t, b)
	testkit.Eventually(t, "the tunnel is recorded", func() bool { return len(tunnelFiles(t, b)) == 1 })

	n := trackertest.New()
	b.c.Targets = nil
	b.o.Off = func(context.Context) bool { return true }
	b.o.Wire = sock.Wire{Listen: n.Listen, Dial: n.Dial}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	served := make(chan error, 1)
	go func() { served <- b.Serve(ctx, "s") }()

	testkit.Await(t, "the left tunnel ends", left)
	testkit.Eventually(t, "the server listens", func() bool {
		conn, err := n.Dial(t.Context(), "s")
		if err == nil {
			_ = conn.Close()
		}

		return err == nil
	})
	stop()
	noErr(t, <-served)

	if got := tunnelFiles(t, b); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}

// holdTunnel keeps a sleeping tunnel in use until the test ends; the channel closes when its process does.
func holdTunnel(t *testing.T, b *bench) chan struct{} {
	t.Helper()

	var wg sync.WaitGroup

	got, release := make(chan chan struct{}, 1), make(chan struct{})

	wg.Go(func() {
		_ = b.tunnel(t.Context(), "sleep", []string{"600"}, func(c *child) error {
			got <- c.done

			<-release

			return nil
		})
	})
	t.Cleanup(func() {
		close(release)
		wg.Wait()
	})

	return <-got
}

// reuse makes the record's pid that of a process started at another time.
func reuse(t *testing.T, file string) {
	t.Helper()

	var r record

	testkit.Eventually(t, "the record is whole", func() bool {
		data, err := os.ReadFile(file)

		return err == nil && json.Unmarshal(data, &r) == nil
	})

	if start, err := proc.StartTime(r.PID); err != nil || start != r.Start {
		t.Fatalf("record %+v, started %d, %v", r, start, err)
	}

	r.Start -= int64(time.Hour / time.Microsecond)

	data, err := json.Marshal(r)
	noErr(t, err)
	noErr(t, os.WriteFile(file, data, fs.FileMode(0o600)))
}
