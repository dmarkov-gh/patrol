package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/sock"
	"patrol/internal/vitals"
)

func socketAt(path string) func() (string, error) {
	return func() (string, error) { return path, nil }
}

func TestRuntimeCLINoLoop(t *testing.T) {
	t.Parallel()

	k := &Ctx{Context: t.Context(), runtimeSocket: socketAt(filepath.Join(t.TempDir(), "runtime.sock"))}

	err := (&RuntimeCmd{}).Run(k)
	if !errors.Is(err, ErrNotRunning) || !strings.Contains(err.Error(), "patrol is not running") {
		t.Fatalf("Run = %v, want patrol is not running", err)
	}
}

func TestRuntimeCLIReadsRunningPatrol(t *testing.T) {
	t.Parallel()

	root, err := os.MkdirTemp("", "rt") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(root) })

	path := filepath.Join(root, "runtime.sock")

	l, err := sock.Listen(t.Context(), path)
	if errors.Is(err, os.ErrPermission) {
		t.Skip("the sandbox forbids binding a unix socket:", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = l.Close() })

	want := vitals.Reading{Goroutines: 42, UptimeS: 3600, Busy: []string{"refresh"}}

	go func() {
		conn, aerr := l.Accept()
		if aerr != nil {
			return
		}

		if eerr := json.NewEncoder(conn).Encode(want); eerr != nil {
			t.Error(eerr)
		}

		_ = conn.Close()
	}()

	got, err := readRuntime(t.Context(), socketAt(path))
	if err != nil || got.Goroutines != 42 || got.UptimeS != 3600 || len(got.Busy) != 1 {
		t.Fatalf("readRuntime = %+v, %v", got, err)
	}
}

func TestRuntimeText(t *testing.T) {
	t.Parallel()

	r := vitals.Reading{
		UptimeS: 3 * 3600, Goroutines: 120, HeapLive: 64 << 20, AllocRate: 2 << 20, GCCPU: 0.025,
		Pools:  map[string]vitals.Pool{"writer": {Open: 1, InUse: 1}, "read": {Open: 4, Idle: 4}},
		Busy:   []string{"refresh", "mr-flows"},
		Writer: []vitals.Hold{{Label: "mr.Sync", AgeMS: 400}, {Label: "tracker.Save", AgeMS: 250, Open: true}},
		Funcs:  []vitals.Func{{Name: "web.(*Server).stream", Count: 9}},
		Queries: map[string][]vitals.Query{
			"writer": {{Label: "tracker.Save", Count: 7, TotalUS: 2500, LongestUS: 900}},
			"read":   manyQueries(topQueries + 2),
		},
		Streams: []vitals.StreamRate{
			{
				Routes: []string{"*"}, Open: 1, Opens: 3, Bytes: 600 << 10, FirstBytes: 500 << 10, OpenS: 5400,
				PatchedOpens: 2, PatchedBytes: 3 << 10,
				PerMin: 10 << 10, PatchBytes: 20 << 10,
				Keys: []vitals.KeyBytes{{Key: "tasks", Bytes: 12 << 10}, {Key: "areas", Bytes: 3 << 10}},
				Wire: []vitals.WireKey{
					{Key: "tasks/A-1", Bytes: 9 << 10, Sends: 40},
					{Key: "areas", Bytes: 3 << 10, Sends: 2},
				},
			},
			{Routes: []string{"engine", "mrs"}, Bytes: 3 << 9, PerMin: 1 << 9},
			{Routes: []string{"engine", "mrs"}, Phone: true, Bytes: 1 << 10, PerMin: 1 << 8},
		},
		StreamPerMin: 12 << 10,
		Builds: vitals.Builds{
			Count: 4,
			Last:  &vitals.Build{TookUS: 38_000, At: time.Date(2026, 1, 1, 12, 0, 5, 0, time.UTC)},
			Worst: &vitals.Build{TookUS: 1_039_000, At: time.Date(2026, 1, 1, 11, 30, 0, 0, time.UTC),
				Sections: []vitals.BuildSection{{Name: "areas", TookUS: 878_000}, {Name: "encode", TookUS: 400}}},
		},
	}

	got := runtimeText(&r)

	none := runtimeText(&vitals.Reading{Writer: []vitals.Hold{{Label: "mr.Sync", AgeMS: 400}}})
	for _, want := range []string{"writer hold: none", "board build last: none\n", "board builds last hour: none\n"} {
		if !strings.Contains(none, want) {
			t.Errorf("empty text lacks %q:\n%s", want, none)
		}
	}

	for _, want := range []string{
		"stream total without first boards: 12.0 KiB/min\n",
		"board build last: 38ms at 2026-01-01 12:00:05\n",
		"board builds last hour: 4, worst 1.039s at 2026-01-01 11:30:00: areas 878ms, encode 400µs\n",
		"uptime 3h0m0s", "goroutines 120", "heap 64.0 MiB", "alloc rate 2.0 MiB/s", "gc cpu 2.5%",
		"pool read: open 4, in use 0, idle 4, max 0", "pool writer: open 1, in use 1", "writer hold: tracker.Save for 250ms",
		"stream full board: 10.0 KiB/min after the first board, 600.0 KiB sent in the last hour, open 1\n" +
			"  open time 1h30m0s, opened 3, first boards 500.0 KiB sent, opened with a patch 2, 3.0 KiB sent\n" +
			"  patches raw, before gzip: tasks 12.0 KiB, areas 3.0 KiB; all keys 20.0 KiB\n" +
			"    tasks/A-1: 9.0 KiB, sends 40\n    areas: 3.0 KiB, sends 2\n",
		"stream engine, mrs: 0.5 KiB/min after the first board, 1.5 KiB sent in the last hour, open 0\n" +
			"  open time 0s, opened 0, first boards 0.0 KiB sent, opened with a patch 0, 0.0 KiB sent\n" +
			"stream phone engine, mrs: 0.2 KiB/min",
		"busy: refresh, mr-flows", "9\tweb.(*Server).stream",
		"queries writer:\n  7\t2.5ms\t900µs\ttracker.Save\n", "queries read:\n  1\t1ms\t1ms\tcaller0\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("text lacks %q:\n%s", want, got)
		}
	}

	if !strings.Contains(got, "caller9\n") || strings.Contains(got, "caller10") {
		t.Errorf("read callers not cut at %d:\n%s", topQueries, got)
	}

	if strings.Index(got, "queries read:") > strings.Index(got, "queries writer:") {
		t.Errorf("pools not in name order:\n%s", got)
	}
}

func manyQueries(n int) []vitals.Query {
	out := make([]vitals.Query, n)
	for i := range out {
		out[i] = vitals.Query{Label: "caller" + strconv.Itoa(i), Count: 1, TotalUS: 1000, LongestUS: 1000}
	}

	return out
}
