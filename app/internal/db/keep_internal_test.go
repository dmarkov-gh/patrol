package db

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/sock"
	"patrol/internal/tasktracker/trackertest"
	"patrol/internal/testkit"
)

// keepBench is a bench whose target pg/NAME is a pod kept open for ten minutes: reads has a line per run of the password
// command, tunnels the pid of each tunnel. ctx resolves kubectl to a fake that forwards to the package's Postgres.
type keepBench struct {
	*bench

	ctx            context.Context //nolint:containedctx // the fake kubectl is in it
	reads, tunnels string
	ahead          atomic.Int64
	off            atomic.Bool
	changes        atomic.Int64
}

func newKeepBench(t *testing.T) *keepBench {
	t.Helper()

	tg, dir := direct(t), t.TempDir()
	b := &keepBench{reads: filepath.Join(dir, "reads"), tunnels: filepath.Join(dir, "tunnels")}

	b.ctx = testkit.FakeBin(t.Context(), t, "kubectl", `#!/bin/sh
case "$*" in
*" get pod "*) echo pod/pg-0 ;;
*) echo $$ >> `+b.tunnels+`; echo "Forwarding from 127.0.0.1:`+tg.Port.Literal+` -> 5432"; exec sleep 600 ;;
esac
`)
	b.bench = newBench(t, &Target{Pod: &Pod{Context: "c", Namespace: "n", Selector: "app={name}"}, User: tg.User, Database: tg.Database,
		Password: Secret{Value{Argv: []string{"sh", "-c", "echo read >> " + b.reads + "; echo " + readerWord}}}, Keep: 10 * time.Minute})
	b.now = func() time.Time { return time.Now().Add(time.Duration(b.ahead.Load())) }
	b.o.Off = func(context.Context) bool { return b.off.Load() }
	b.o.Changed = func() { b.changes.Add(1) }

	t.Cleanup(func() { b.closeAll(t.Context()) })

	return b
}

// query asks for one row as session on target and fails the test unless it comes.
func (b *keepBench) query(t *testing.T, target, session string) {
	t.Helper()

	if rep := b.send(b.ctx, t, &Request{Target: target, SQL: "select id from note", Session: session}); rep.Out != "id\n1\n" {
		t.Errorf("%s of %q: %+v", target, session, rep)
	}
}

func linesOf(t *testing.T, file string) []string {
	t.Helper()

	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	return strings.Fields(string(data))
}

func (b *keepBench) wantReads(t *testing.T, want int, when string) {
	t.Helper()

	if reads, tunnels := len(linesOf(t, b.reads)), len(linesOf(t, b.tunnels)); reads != want || tunnels != want {
		t.Errorf("%s: %d credential reads and %d tunnels, want %d of each", when, reads, tunnels, want)
	}
}

// closed waits until nothing is open and no tunnel is left.
func (b *keepBench) closed(t *testing.T) {
	t.Helper()

	testkit.Eventually(t, "the access is closed", func() bool { return len(b.Opened()) == 0 && len(tunnelFiles(t, b.bench)) == 0 })
}

func TestKeptAccessReused(t *testing.T) {
	t.Parallel()

	b := newKeepBench(t)

	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { b.query(t, "pg/a", "chat-1") })
	}

	wg.Wait()
	b.query(t, "pg/a", "chat-1")
	b.wantReads(t, 1, "four queries of one pair")

	if got := b.Opened(); len(got) != 1 || got[0].Target != "pg/a" || got[0].Session != "chat-1" || got[0].Who != "chat" {
		t.Errorf("open %+v", got)
	}
}

func TestKeptAccessExpires(t *testing.T) {
	t.Parallel()

	b := newKeepBench(t)
	b.query(t, "pg/a", "")

	until := b.Opened()[0].Until
	// Unlike Equal, != sees the monotonic reading.
	if until != until.Round(0) {
		t.Error("the deadline has a monotonic reading, which a sleep of the Mac stops")
	}

	b.ahead.Store(int64(9 * time.Minute))
	b.query(t, "pg/a", "")
	b.wantReads(t, 1, "before the deadline")

	if got := b.Opened(); len(got) != 1 || !got[0].Until.Equal(until) {
		t.Errorf("a query moved the deadline %s: %+v", until, got)
	}

	b.ahead.Store(int64(10 * time.Minute))
	b.query(t, "pg/a", "")
	b.wantReads(t, 2, "past the deadline")

	b.ahead.Store(int64(21 * time.Minute))
	b.closed(t)
}

func TestKeptAccessPerSession(t *testing.T) {
	t.Parallel()

	b := newKeepBench(t)

	for n, q := range []Request{{Target: "pg/a", Session: "chat-1"}, {Target: "pg/a", Session: "chat-2"}, {Target: "pg/a"},
		{Target: "pg/b", Session: "chat-1"}} {
		b.query(t, q.Target, q.Session)
		b.wantReads(t, n+1, q.Target+" of "+q.Session)
	}

	if got := b.Opened(); len(got) != 4 {
		t.Errorf("open %+v, want four", got)
	}
}

func TestKeptAccessClosed(t *testing.T) {
	t.Parallel()

	b := newKeepBench(t)
	got := make(chan *Reply, 1)

	go func() {
		got <- b.send(b.ctx, t, &Request{Target: "pg/a", SQL: "select 1 as n, pg_sleep(1), 'mark-kept'"})
	}()

	testkit.Eventually(t, "the query runs", func() bool { return active(t, "mark-kept") == "1" })

	id := b.Opened()[0].ID
	noErr(t, b.Close(id))

	if err := b.Close(id); !errors.Is(err, errNotOpen) || len(b.Opened()) != 0 {
		t.Errorf("a second Close: %v, open %+v", err, b.Opened())
	}

	if rep := <-got; !strings.HasPrefix(rep.Out, "n\t") {
		t.Errorf("the running query: %+v", rep)
	}

	if left := tunnelFiles(t, b.bench); len(left) != 0 {
		t.Errorf("left %v after the last query", left)
	}

	b.query(t, "pg/a", "")
	b.wantReads(t, 2, "after Close")
	noErr(t, b.Close(b.Opened()[0].ID))
	b.closed(t)

	n := trackertest.New()
	b.o.Wire = sock.Wire{Listen: n.Listen, Dial: n.Dial}
	ctx, stop := context.WithCancel(b.ctx)

	defer stop()

	served := make(chan error, 1)
	go func() { served <- b.Serve(ctx, "s") }()

	testkit.Eventually(t, "the server answers", func() bool {
		rep, err := Ask(t.Context(), b.o.Wire, "s", &Request{Target: "pg/a", SQL: "select 1"})

		return err == nil && rep.Error == ""
	})

	if len(b.Opened()) != 1 {
		t.Errorf("open %+v, want one", b.Opened())
	}

	stop()
	noErr(t, <-served)

	if left := tunnelFiles(t, b.bench); len(left) != 0 || len(b.Opened()) != 0 {
		t.Errorf("Serve left %v, open %+v", left, b.Opened())
	}
}

func TestKeptAccessSwitchedOff(t *testing.T) {
	t.Parallel()

	b := newKeepBench(t)
	b.query(t, "pg/a", "")

	b.off.Store(true)
	b.closed(t)

	if n := b.changes.Load(); n != 2 {
		t.Errorf("%d changes reported, want the opening and the end", n)
	}
}

func TestKeptTunnelReopens(t *testing.T) {
	t.Parallel()

	b := newKeepBench(t)
	b.query(t, "pg/a", "")

	pid, err := strconv.Atoi(linesOf(t, b.tunnels)[0])
	noErr(t, err)
	noErr(t, syscall.Kill(pid, syscall.SIGKILL))
	b.closed(t)

	b.query(t, "pg/a", "")
	b.wantReads(t, 2, "after the tunnel died")

	b.mu.Lock()
	b.kept[keepKey{target: "pg/a"}].route.dial = func(context.Context, string, string) (net.Conn, error) { return nil, errTunnel }
	b.mu.Unlock()

	b.query(t, "pg/a", "")
	b.wantReads(t, 3, "after a connect that failed")

	if got := b.Opened(); len(got) != 1 {
		t.Errorf("open %+v, want one", got)
	}
}

func TestKeptOpeningAbandoned(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "pid")
	b := newBench(t, &Target{Direct: &Direct{}, User: Value{Literal: "u"}, Host: Value{Literal: "127.0.0.1"}, Port: Value{Literal: "1"},
		Password: Secret{Value{Argv: []string{"sh", "-c", "echo $$ >> " + file + "; exec sleep 600"}}}, Database: Value{Literal: "d"},
		Keep: time.Minute})

	t.Cleanup(func() { b.closeAll(t.Context()) })

	first, firstGot := b.start(t, "chat-1")
	second, secondGot := b.start(t, "chat-1")

	var k *kept

	testkit.Eventually(t, "both wait for one opening", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()

		k = b.kept[keepKey{target: "pg", session: "chat-1"}]

		return k != nil && k.queries == 2
	})
	testkit.Eventually(t, "the credential command runs", func() bool { return len(linesOf(t, file)) == 1 })

	stop := func(id int64, got <-chan *Reply) {
		t.Helper()

		_, err := b.Stop(t.Context(), id, "")
		noErr(t, err)

		if rep := <-got; rep.Error != errStopped.Error() {
			t.Errorf("a stopped query: %+v", rep)
		}
	}

	pid, err := strconv.Atoi(linesOf(t, file)[0])
	noErr(t, err)

	stop(first, firstGot)

	if _, err = proc.StartTime(pid); err != nil || b.lookup(second) == nil {
		t.Errorf("the other query lost its opening: %v", err)
	}

	stop(second, secondGot)

	if _, err = proc.StartTime(pid); err == nil {
		t.Error("the credential command still runs")
	}

	if got := linesOf(t, file); len(got) != 1 {
		t.Errorf("%d credential reads, want one", len(got))
	}
}
