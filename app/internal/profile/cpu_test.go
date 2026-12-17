package profile_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	pprofile "github.com/google/pprof/profile"

	"patrol/internal/profile"
)

// builtCPU writes a capture dir whose CPU profile has main calling work calling work calling spin, and main calling idle.
func builtCPU(t *testing.T) string {
	t.Helper()

	return writeCPU(t,
		cpuStack{3 * time.Second, []string{"spin", "work", "work", "main"}, ""},
		cpuStack{time.Second, []string{"idle", "main"}, ""})
}

type cpuStack struct {
	d         time.Duration
	leafFirst []string
	task      string
}

// writeCPU writes a capture dir whose CPU profile holds the stacks.
func writeCPU(t *testing.T, stacks ...cpuStack) string {
	t.Helper()

	p := &pprofile.Profile{
		SampleType:    []*pprofile.ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		DurationNanos: int64(10 * time.Second),
	}
	locs := map[string]*pprofile.Location{}

	for _, st := range stacks {
		s := &pprofile.Sample{Value: []int64{1, int64(st.d)}}
		if st.task != "" {
			s.Label = map[string][]string{"task": {st.task}}
		}

		for _, name := range st.leafFirst {
			if locs[name] == nil {
				id := uint64(len(locs) + 1)
				fn := &pprofile.Function{ID: id, Name: name}
				loc := &pprofile.Location{ID: id, Line: []pprofile.Line{{Function: fn}}}
				p.Function, p.Location, locs[name] = append(p.Function, fn), append(p.Location, loc), loc
			}

			s.Location = append(s.Location, locs[name])
		}

		p.Sample = append(p.Sample, s)
	}

	dir := t.TempDir()

	f, err := os.Create(filepath.Join(dir, "cpu.pb.gz"))
	if err != nil {
		t.Fatal(err)
	}

	if err = p.Write(f); err != nil {
		t.Fatal(err)
	}

	if err = f.Close(); err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestLoadCPUTasks(t *testing.T) {
	t.Parallel()

	const step = "modernc.org/sqlite/lib.Xsqlite3_step"

	dir := writeCPU(t,
		cpuStack{2 * time.Second, []string{step, "a"}, "events/play"},
		cpuStack{time.Second, []string{"a"}, "events/play"},
		cpuStack{5 * time.Second, []string{"b"}, ""},
		cpuStack{time.Second, []string{"c"}, "web/stream"})

	got, err := profile.LoadCPU(dir, 10)
	if err != nil || got == nil {
		t.Fatalf("LoadCPU = %v, %v", got, err)
	}

	want := []profile.Task{
		{Name: "-", CPU: 5 * time.Second},
		{Name: "events/play", CPU: 3 * time.Second, SQL: 2 * time.Second},
		{Name: "web/stream", CPU: time.Second},
	}
	if !slices.Equal(got.Tasks, want) {
		t.Errorf("Tasks = %v, want %v", got.Tasks, want)
	}
}

func TestLoadCPUSQLiteCallers(t *testing.T) {
	t.Parallel()

	const (
		step  = "modernc.org/sqlite/lib.Xsqlite3_step"
		next  = "modernc.org/sqlite.(*rows).Next"
		query = "database/sql.(*DB).QueryContext"
		held  = "patrol/internal/store.(*holdConn).QueryContext"
		sdk   = "patrol/sdk.Query"
		list  = "patrol/features/a.list"
		page  = "patrol/internal/dashboard.page"
	)

	dir := writeCPU(t,
		cpuStack{3 * time.Second, []string{step, held, query, sdk, list, "runtime.x", page, "patrol/internal/cli.run"}, ""},
		cpuStack{2 * time.Second, []string{next, list, page}, ""},
		cpuStack{4 * time.Second, []string{next, page}, ""},
		cpuStack{time.Second, []string{step, held, query}, ""},
		cpuStack{8 * time.Second, []string{"patrol/internal/dashboard.render", page}, ""})

	got, err := profile.LoadCPU(dir, 1)
	if err != nil || got == nil {
		t.Fatalf("LoadCPU = %v, %v", got, err)
	}

	want := []profile.SQLCaller{{Name: list, From: page, Time: 5 * time.Second}, {Name: "?", Time: time.Second}}
	if got.SQL != 10*time.Second || !slices.Equal(got.SQLCallers, want) {
		t.Errorf("sqlite %v by %v, want 10s by %v", got.SQL, got.SQLCallers, want)
	}
}

func TestCPUMatch(t *testing.T) {
	t.Parallel()

	dir := writeCPU(t,
		cpuStack{3 * time.Second, []string{"a.read.func1", "a.read.func1", "main"}, ""},
		cpuStack{time.Second, []string{"a.readAll", "main"}, ""})

	got, err := profile.LoadCPU(dir, 1)
	if err != nil || got == nil {
		t.Fatalf("LoadCPU = %v, %v", got, err)
	}

	want := []profile.Func{{Name: "a.read.func1", Time: 3 * time.Second}, {Name: "a.readAll", Time: time.Second}}
	if found := got.Match("a.read"); !slices.Equal(found, want) {
		t.Errorf("match %v, want %v", found, want)
	}

	if found := got.Match("absent"); len(found) != 0 {
		t.Errorf("absent name matched %v", found)
	}
}

func TestLoadCPU(t *testing.T) {
	t.Parallel()

	got, err := profile.LoadCPU(builtCPU(t), 3)
	if err != nil || got == nil {
		t.Fatalf("LoadCPU = %v, %v", got, err)
	}

	if got.Total != 4*time.Second || got.Duration != 10*time.Second {
		t.Errorf("total %v over %v, want 4s over 10s", got.Total, got.Duration)
	}

	if want := []profile.Func{{Name: "spin", Time: 3 * time.Second}, {Name: "idle", Time: time.Second}}; !slices.Equal(got.Flat, want) {
		t.Errorf("flat %v, want %v", got.Flat, want)
	}

	want := []profile.Func{{Name: "main", Time: 4 * time.Second}, {Name: "spin", Time: 3 * time.Second}, {Name: "work", Time: 3 * time.Second}}
	if !slices.Equal(got.Cum, want) {
		t.Errorf("cum %v, want %v", got.Cum, want)
	}

	empty := t.TempDir()

	for _, name := range []string{"missing", "empty"} {
		if got, err = profile.LoadCPU(empty, 3); got != nil || err != nil {
			t.Errorf("%s file: %v, %v, want no CPU profile", name, got, err)
		}

		if err = os.WriteFile(filepath.Join(empty, "cpu.pb.gz"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
