package vitals

import (
	"cmp"
	"context"
	"database/sql"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/supervise"
)

func TestReadFillsReadings(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	writer, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = writer.Close() })

	read, err := store.OpenRead(p)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = read.Close() })

	s := New(Sources{
		DBs:     map[string]*sql.DB{"writer": writer, "read": read},
		Writer:  writer,
		Busy:    func() []string { return []string{"refresh"} },
		Started: time.Now().Add(-90 * time.Second),
	})

	first := s.Read()
	checkFirst(t, &first)
	checkFuncs(t, &first)
	checkSecond(t, s.Read)
}

// checkFirst fails unless r has the goroutines, both pools, the heap, the uptime and the busy job of the first read.
func checkFirst(t *testing.T, r *Reading) {
	t.Helper()

	if r.Goroutines < 1 || len(r.Funcs) == 0 || r.HeapLive == 0 || r.UptimeS < 90 || r.AllocRate <= 0 {
		t.Fatalf("reading = %+v", r)
	}

	checkSources(t, r)
}

func checkSources(t *testing.T, r *Reading) {
	t.Helper()

	if w, ok := r.Pools["writer"]; !ok || len(r.Pools) != 2 || w.Max != 1 {
		t.Fatalf("pools = %+v", r.Pools)
	}

	if len(r.Busy) != 1 || r.Busy[0] != "refresh" || r.Writer == nil || len(r.Writer) != 0 {
		t.Fatalf("busy %v, writer %+v", r.Busy, r.Writer)
	}
}

// checkSecond allocates, reads again and fails unless the rates cover the gap.
func checkSecond(t *testing.T, read func() Reading) {
	t.Helper()

	sink := make([][]byte, 0, 1024)
	for range 1024 {
		sink = append(sink, make([]byte, 4096))
	}

	time.Sleep(20 * time.Millisecond)

	if second := read(); second.AllocRate <= 0 || second.GCCPU < 0 || second.GCCPU > 1 || len(sink) == 0 {
		t.Fatalf("second reading = %+v", second)
	}
}

// checkFuncs fails unless the entry functions count every goroutine.
func checkFuncs(t *testing.T, r *Reading) {
	t.Helper()

	sum := 0
	for _, f := range r.Funcs {
		sum += f.Count
	}

	if sum != r.Goroutines || !strings.Contains(r.Funcs[0].Name, ".") {
		t.Fatalf("funcs %+v do not add up to %d goroutines", r.Funcs, r.Goroutines)
	}
}

func TestEntrySkipsSupervisor(t *testing.T) {
	t.Parallel()

	land := []string{
		"patrol/internal/runner.(*Runner).landIssue(...)", "\t/app/internal/runner/lane.go:10",
		"patrol/internal/runner.(*Runner).landAway.func1()", "\t/app/internal/runner/runner.go:20",
	}

	for name, tc := range map[string]struct {
		stack []string
		want  string
	}{
		"supervisor": {
			stack: append(slices.Clone(land), "patrol/internal/supervise.(*Node).Go.func1()", "\t/app/internal/supervise/supervise.go:80",
				"created by patrol/internal/supervise.(*Node).Go in goroutine 1"),
			want: "runner.(*Runner).landAway.func1()",
		},
		"wait group": {
			stack: append(slices.Clone(land), "sync.(*WaitGroup).Go.func1()", "\t/go/src/sync/waitgroup.go:239",
				"created by sync.(*WaitGroup).Go in goroutine 1"),
			want: "runner.(*Runner).landAway.func1()",
		},
		"bare": {stack: land, want: "runner.(*Runner).landAway.func1()"},
		"wrapper only": {
			stack: []string{"patrol/internal/supervise.(*Node).Go.func1()", "\t/app/internal/supervise/supervise.go:80"},
			want:  "supervise.(*Node).Go.func1()",
		},
	} {
		if got := entry(tc.stack); got != tc.want {
			t.Errorf("%s: entry = %q, want %q", name, got, tc.want)
		}
	}

	var n supervise.Node

	started, release := make(chan struct{}), make(chan struct{})

	n.Go("parked", supervise.Loop, func() {
		close(started)
		<-release
	})

	defer func() {
		close(release)
		n.Wait()
	}()

	<-started

	_, funcs, _ := goroutines()
	if slices.ContainsFunc(funcs, func(f Func) bool { return strings.HasPrefix(f.Name, "supervise.") }) ||
		!slices.ContainsFunc(funcs, func(f Func) bool { return strings.HasPrefix(f.Name, "vitals.TestEntrySkipsSupervisor") }) {
		t.Fatalf("funcs = %+v, want the parked closure and no supervisor wrapper", funcs)
	}
}

func TestFeatureOf(t *testing.T) {
	t.Parallel()

	for task, want := range map[string]string{
		"":                  "-",
		"loops/alpha/tick":  "alpha",
		"commands/sage ask": "commands",
		"web":               "web",
		"loops":             "loops",
		"loops/warm build":  "loops",
	} {
		if got := featureOf(task); got != want {
			t.Errorf("featureOf(%q) = %q, want %q", task, got, want)
		}
	}
}

func TestReadingGroupsGoroutinesByFeature(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})

	var started sync.WaitGroup

	park := func(task string, n int) {
		labels := pprof.Labels()
		if task != "" {
			labels = pprof.Labels("task", task)
		}

		for range n {
			started.Add(1)

			go pprof.Do(t.Context(), labels, func(context.Context) {
				started.Done()
				<-release
			})
		}
	}

	park("loops/featuretest/tick", 3)
	park("commands/x", 2)
	park("", 1)
	started.Wait()

	defer close(release)

	total, _, features := goroutines()

	sum, by := 0, map[string]int{}

	for _, f := range features {
		sum += f.Goroutines
		by[f.Name] = f.Goroutines
	}

	if sum != total || by["featuretest"] != 3 || by["commands"] < 2 || by["-"] < 1 {
		t.Fatalf("features %+v, total %d", features, total)
	}

	if !slices.IsSortedFunc(features, func(a, b Feature) int { return cmp.Compare(b.Goroutines, a.Goroutines) }) {
		t.Fatalf("features not sorted: %+v", features)
	}
}

// slowStatement and fastStatement run the statement themselves, so each names its own caller.
func slowStatement(t *testing.T, db *sql.DB) {
	t.Helper()

	_, err := db.ExecContext(t.Context(),
		`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 200000) SELECT count(*) FROM c`)
	if err != nil {
		t.Fatal(err)
	}
}

func fastStatement(t *testing.T, db *sql.DB) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), `SELECT 1`); err != nil {
		t.Fatal(err)
	}
}

func callerNamed(t *testing.T, list []Query, name string) Query {
	t.Helper()

	for _, q := range list {
		if q.Label == name {
			return q
		}
	}

	t.Fatalf("no caller %q in %+v", name, list)

	return Query{}
}

// threePools opens a writer and two read pools on one database.
func threePools(t *testing.T) (writer, read, idle *sql.DB) {
	t.Helper()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	writer, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = writer.Close() })

	pools := make([]*sql.DB, 2)

	for i := range pools {
		if pools[i], err = store.OpenRead(p); err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = pools[i].Close() })
	}

	return writer, pools[0], pools[1]
}

func TestStreamPerMin(t *testing.T) {
	t.Parallel()

	rows := []StreamRate{{Bytes: 1400, FirstBytes: 1000}, {Bytes: 500, PatchedOpens: 1, PatchedBytes: 300}}

	for uptime, want := range map[int64]int64{10: 600, 120: 300, 7200: 10} {
		if got := StreamPerMin(rows, uptime); got != want {
			t.Errorf("uptime %ds: %d, want %d", uptime, got, want)
		}
	}
}

func TestReadQueries(t *testing.T) {
	t.Parallel()

	writer, read, idle := threePools(t)

	fastStatement(t, writer)
	slowStatement(t, writer)
	fastStatement(t, read)

	r := New(Sources{DBs: map[string]*sql.DB{"writer": writer, "read": read, "idle": idle}, Started: time.Now()}).Read()

	if len(r.Queries) != 3 || r.Queries["idle"] == nil || len(r.Queries["idle"]) != 0 {
		t.Fatalf("queries = %+v", r.Queries)
	}

	if got := r.Queries["read"]; len(got) != 1 || got[0].Label != "vitals.fastStatement" || got[0].Count != 1 {
		t.Fatalf("read callers = %+v", got)
	}

	checkWriterQueries(t, r.Queries["writer"])
}

// checkWriterQueries fails unless list has the slow and fast callers once each, at most topQueries, longest total first.
func checkWriterQueries(t *testing.T, list []Query) {
	t.Helper()

	slow, fast := callerNamed(t, list, "vitals.slowStatement"), callerNamed(t, list, "vitals.fastStatement")
	if slow.Count != 1 || fast.Count != 1 || slow.TotalUS <= fast.TotalUS || slow.LongestUS != slow.TotalUS {
		t.Fatalf("slow %+v, fast %+v", slow, fast)
	}

	if !slices.IsSortedFunc(list, func(a, b Query) int { return cmp.Compare(b.TotalUS, a.TotalUS) }) || len(list) > topQueries {
		t.Fatalf("writer callers = %+v, want at most %d by total", list, topQueries)
	}
}

func TestReadWriterHolds(t *testing.T) {
	t.Parallel()

	writer, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = writer.Close() })

	s := New(Sources{Writer: writer, Started: time.Now()})

	if r := s.Read(); r.Writer == nil || len(r.Writer) != 0 {
		t.Fatalf("holds before any Tx = %#v, want an empty list", r.Writer)
	}

	err = store.Tx(t.Context(), writer, func(context.Context, *sql.Tx) error {
		time.Sleep(120 * time.Millisecond)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	err = store.Tx(t.Context(), writer, func(context.Context, *sql.Tx) error {
		time.Sleep(10 * time.Millisecond)
		checkHolds(t, s.Read().Writer)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	checkFinishedHolds(t, s.Read().Writer)
}

// checkFinishedHolds fails unless every hold of w is finished and the last is the first Tx's.
func checkFinishedHolds(t *testing.T, w []Hold) {
	t.Helper()

	if len(w) == 0 || slices.ContainsFunc(w, func(h Hold) bool { return h.Open }) {
		t.Fatalf("holds after commit = %+v, want finished ones only", w)
	}

	if first := w[len(w)-1]; !strings.HasSuffix(first.Label, "TestReadWriterHolds") || first.AgeMS < 120 || first.At.IsZero() {
		t.Errorf("oldest hold = %+v, want the first Tx's", first)
	}
}

// checkHolds fails unless w is the open hold of TestReadWriterHolds, then its finished one.
func checkHolds(t *testing.T, w []Hold) {
	t.Helper()

	if len(w) != 2 || !w[0].Open || !strings.HasSuffix(w[0].Label, "TestReadWriterHolds") || w[0].AgeMS < 10 ||
		w[1].Open || w[1].AgeMS < 120 || w[1].At.IsZero() {
		t.Errorf("writer holds = %+v, want the open one, then the finished one", w)
	}
}
