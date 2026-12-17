package profile

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const dbConnFrame = "database/sql.(*DB).conn"

var (
	goroutineHeader = regexp.MustCompile(`^goroutine \d+ (?:gp=\S+ m=\S+ (?:mp=\S+ )?)?\[([^\]]*)\](?: \{([^}]*)\})?:`)
	taskLabel       = regexp.MustCompile(`"?task"?: ?"?([^",}]+)`)
	frameOffset     = regexp.MustCompile(` \+0x[0-9a-f]+$`)
	createdIn       = regexp.MustCompile(` in goroutine \d+$`)
)

// Dir is where captures live under the run dir.
func Dir(run string) string { return filepath.Join(run, "profiles") }

// List returns the capture directory names under dir, newest first; a missing dir holds none.
func List(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("list captures: %w", err)
	}

	var names []string

	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}

	sort.Sort(sort.Reverse(sort.StringSlice(names)))

	return names, nil
}

// Capture is one saved capture: the metrics.json pool stats and the goroutine.txt dump.
type Capture struct {
	Name, At, Reason string
	DB               map[string]sql.DBStats
	Goroutines       string
}

// ErrNoCapture is a capture that is not in the directory.
var ErrNoCapture = errors.New("no such capture")

// Pair loads the nth newest capture (1 is the newest) and the one before it, nil when it is the oldest.
func Pair(dir string, n int) (cur, prev *Capture, err error) {
	names, err := List(dir)
	if err != nil {
		return nil, nil, err
	}

	if n < 1 || len(names) < n {
		return nil, nil, fmt.Errorf("%w: profile show %d, %d captures in %s", ErrNoCapture, n, len(names), dir)
	}

	if cur, err = Load(filepath.Join(dir, names[n-1])); err != nil || len(names) == n {
		return cur, nil, err
	}

	prev, err = Load(filepath.Join(dir, names[n]))

	return cur, prev, err
}

// loadMetrics reads the metrics.json of the capture directory at path.
func loadMetrics(path string) (*Capture, error) {
	raw, err := os.ReadFile(filepath.Join(path, "metrics.json"))
	if err != nil {
		return nil, fmt.Errorf("load capture: %w", err)
	}

	c := &Capture{Name: filepath.Base(path)}
	if err = json.Unmarshal(raw, c); err != nil {
		return nil, fmt.Errorf("load capture %s: %w", c.Name, err)
	}

	return c, nil
}

// Load reads the capture directory at path; a missing goroutine.txt leaves Goroutines empty.
func Load(path string) (*Capture, error) {
	c, err := loadMetrics(path)
	if err != nil {
		return nil, err
	}

	g, err := os.ReadFile(filepath.Join(path, "goroutine.txt"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load capture: %w", err)
	}

	c.Goroutines = string(g)

	return c, nil
}

// UnmarshalJSON reads the metrics.json keys at, reason and db.
func (c *Capture) UnmarshalJSON(b []byte) error {
	var m struct {
		At     string                 `json:"at"`
		Reason string                 `json:"reason"`
		DB     map[string]sql.DBStats `json:"db"`
	}

	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("decode metrics: %w", err)
	}

	c.At, c.Reason, c.DB = m.At, m.Reason, m.DB

	return nil
}

// Groups splits a debug=2 goroutine dump and groups identical stacks, ids, wait times and addresses dropped;
// groups waiting on a database connection come first, then by count descending.
func Groups(text string) []Group {
	byKey := map[string]*Group{}

	var order []string

	for block := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		g, ok := parseBlock(block)
		if !ok {
			continue
		}

		key := g.Task + "\n" + g.Wait + "\n" + strings.Join(g.Stack, "\n")
		if have := byKey[key]; have != nil {
			have.Count++

			continue
		}

		byKey[key] = g

		order = append(order, key)
	}

	out := make([]Group, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.DBWait != b.DBWait {
			return a.DBWait
		}

		if a.Count != b.Count {
			return a.Count > b.Count
		}

		return a.Wait+strings.Join(a.Stack, "\n") < b.Wait+strings.Join(b.Stack, "\n")
	})

	return out
}

func parseBlock(block string) (*Group, bool) {
	lines := strings.Split(strings.Trim(block, "\n"), "\n")

	m := goroutineHeader.FindStringSubmatch(lines[0])
	if m == nil {
		return nil, false
	}

	g := &Group{Count: 1, Wait: strings.TrimSpace(strings.Split(m[1], ",")[0])}
	if t := taskLabel.FindStringSubmatch(m[2]); t != nil {
		g.Task = t[1]
	}

	for _, l := range lines[1:] {
		l = strings.TrimRight(l, " ")
		if strings.TrimSpace(l) == "" {
			continue
		}

		if strings.HasPrefix(l, "\t") {
			l = "\t" + frameOffset.ReplaceAllString(strings.TrimSpace(l), "")
		} else {
			l = createdIn.ReplaceAllString(stripArgs(l), "")
		}

		if strings.Contains(l, dbConnFrame) && !strings.HasPrefix(l, "\t") {
			g.DBWait = true
		}

		g.Stack = append(g.Stack, l)
	}

	return g, true
}

// stripArgs drops a frame's trailing argument list.
func stripArgs(l string) string {
	if !strings.HasSuffix(l, ")") {
		return l
	}

	depth := 0

	for i := len(l) - 1; i >= 0; i-- {
		switch l[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return l[:i]
			}
		}
	}

	return l
}

// Diff lists InUse, Idle, OpenConnections, WaitCount and WaitDuration (ns) per pool, pools by name.
func Diff(cur, prev *Capture) []PoolDiff {
	pools := make([]string, 0, len(cur.DB))
	for p := range cur.DB {
		pools = append(pools, p)
	}

	sort.Strings(pools)

	var out []PoolDiff

	for _, p := range pools {
		c := cur.DB[p]

		var (
			old     sql.DBStats
			hasPrev bool
		)

		if prev != nil {
			old, hasPrev = prev.DB[p]
		}

		fields := []struct {
			name     string
			cur, old int64
		}{
			{"InUse", int64(c.InUse), int64(old.InUse)},
			{"Idle", int64(c.Idle), int64(old.Idle)},
			{"OpenConnections", int64(c.OpenConnections), int64(old.OpenConnections)},
			{"WaitCount", c.WaitCount, old.WaitCount},
			{"WaitDuration", int64(c.WaitDuration), int64(old.WaitDuration)},
		}

		for _, f := range fields {
			d := PoolDiff{Pool: p, Field: f.name, Cur: f.cur}
			if hasPrev {
				d.Prev, d.Delta = f.old, f.cur-f.old
			}

			out = append(out, d)
		}
	}

	return out
}
