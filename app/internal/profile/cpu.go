package profile

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	pprofile "github.com/google/pprof/profile"
)

// cpuSample is the sample type of a CPU profile that holds time.
const cpuSample = "cpu"

// unknownCaller names the SQLite samples whose stack holds no calling patrol function.
const unknownCaller = "?"

// Func is one function's time in a CPU profile.
type Func struct {
	Name string
	Time time.Duration
}

// SQLCaller is the SQLite time of the patrol function Name called from From; Name is `?` for stacks without one.
type SQLCaller struct {
	Name, From string
	Time       time.Duration
}

// unlabeled names the samples without a task label.
const unlabeled = "-"

// Task is the CPU and SQLite time of the samples labelled with the task Name.
type Task struct {
	Name     string
	CPU, SQL time.Duration
}

// CPU is the cut of a capture's CPU profile: the time sampled over the recorded duration, the top functions by
// their own time (Flat) and cumulative time (Cum), the SQLite time with its top callers, the top Tasks.
type CPU struct {
	Total, Duration, SQL time.Duration
	Flat, Cum            []Func
	SQLCallers           []SQLCaller
	Tasks                []Task
	cum                  map[string]time.Duration
}

// Match returns the functions whose name contains part, by cumulative time.
func (c *CPU) Match(part string) []Func {
	found := map[string]time.Duration{}

	for name, d := range c.cum {
		if strings.Contains(name, part) {
			found[name] = d
		}
	}

	return topFuncs(found, len(found))
}

// LoadCPU reads the CPU profile of the capture dir, keeping top functions per list; nil without a finished one.
func LoadCPU(dir string, top int) (*CPU, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "cpu.pb.gz"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // no profile is no failure
	}

	if err != nil {
		return nil, fmt.Errorf("read cpu profile: %w", err)
	}

	p, err := pprofile.ParseData(raw)
	if err != nil {
		return nil, nil //nolint:nilerr,nilnil // empty or cut short while the capture runs
	}

	value := slices.IndexFunc(p.SampleType, func(t *pprofile.ValueType) bool { return t.Type == cpuSample })
	if value < 0 {
		return nil, nil //nolint:nilnil // no profile is no failure
	}

	out := &CPU{Duration: time.Duration(p.DurationNanos)}
	flat, cum := map[string]time.Duration{}, map[string]time.Duration{}

	callers := map[SQLCaller]time.Duration{}
	tasks := map[string]*Task{}

	for _, s := range p.Sample {
		d := time.Duration(s.Value[value])
		out.Total += d
		seen := map[string]bool{}
		names := stack(s)

		name := unlabeled
		if v := s.Label["task"]; len(v) > 0 && v[0] != "" {
			name = v[0]
		}

		t := tasks[name]
		if t == nil {
			t = &Task{Name: name}
			tasks[name] = t
		}

		t.CPU += d

		if slices.ContainsFunc(names, isSQLite) {
			out.SQL += d
			t.SQL += d
			callers[sqlCaller(names)] += d
		}

		for i, name := range names {
			if i == 0 {
				flat[name] += d
			}

			if !seen[name] {
				seen[name] = true
				cum[name] += d
			}
		}
	}

	out.Flat, out.Cum, out.cum = topFuncs(flat, top), topFuncs(cum, top), cum
	out.SQLCallers = topCallers(callers, top)
	out.Tasks = topTasks(tasks, top)

	return out, nil
}

func topTasks(tasks map[string]*Task, top int) []Task {
	out := make([]Task, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, *t)
	}

	slices.SortFunc(out, func(a, b Task) int { return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(a.Name, b.Name)) })

	return out[:min(len(out), top)]
}

func isSQLite(name string) bool { return strings.HasPrefix(name, "modernc.org/sqlite") }

// sqlCaller is the group of a leaf-first stack: its first two patrol frames outside the database layer.
func sqlCaller(names []string) SQLCaller {
	out := SQLCaller{Name: unknownCaller}

	for _, name := range names {
		if !strings.HasPrefix(name, "patrol/") ||
			strings.HasPrefix(name, "patrol/internal/store.") || strings.HasPrefix(name, "patrol/sdk") {
			continue
		}

		if out.Name != unknownCaller {
			out.From = name

			break
		}

		out.Name = name
	}

	return out
}

// topCallers keeps the top groups by time, and the unknown one even below them.
func topCallers(times map[SQLCaller]time.Duration, top int) []SQLCaller {
	all := make([]SQLCaller, 0, len(times))
	for c, d := range times {
		c.Time = d
		all = append(all, c)
	}

	slices.SortFunc(all, func(a, b SQLCaller) int {
		return cmp.Or(cmp.Compare(b.Time, a.Time), cmp.Compare(a.Name, b.Name), cmp.Compare(a.From, b.From))
	})

	n := min(len(all), top)
	out := all[:n]

	if i := slices.IndexFunc(all[n:], func(c SQLCaller) bool { return c.Name == unknownCaller }); i >= 0 {
		out = append(out, all[n+i])
	}

	return out
}

// stack is the function names of a sample, the leaf first, inlined calls included.
func stack(s *pprofile.Sample) []string {
	var out []string

	for _, loc := range s.Location {
		if len(loc.Line) == 0 {
			out = append(out, fmt.Sprintf("%#x", loc.Address))
		}

		for _, line := range loc.Line {
			if line.Function != nil {
				out = append(out, line.Function.Name)
			}
		}
	}

	return out
}

func topFuncs(times map[string]time.Duration, top int) []Func {
	out := make([]Func, 0, len(times))
	for name, d := range times {
		out = append(out, Func{name, d})
	}

	slices.SortFunc(out, func(a, b Func) int { return cmp.Or(cmp.Compare(b.Time, a.Time), cmp.Compare(a.Name, b.Name)) })

	return out[:min(len(out), top)]
}
