package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/features"
	"patrol/internal/patrol"
	"patrol/internal/sock"
	"patrol/internal/vitals"
)

// ErrNotRunning is the runtime read with no patrol loop to answer.
var ErrNotRunning = errors.New("patrol is not running")

// topFuncs and topQueries are how many goroutine functions and callers per pool the text lists.
const (
	topFuncs   = 10
	topQueries = 10
)

// RuntimeCmd is `patrol runtime`: what the running patrol does under the hood, read-only.
type RuntimeCmd struct {
	JSON bool `help:"print the reading as JSON"`
}

// Run prints one reading of the running patrol.
func (c *RuntimeCmd) Run(k *Ctx) error {
	r, err := readRuntime(k.Context, k.runtimeSocket)
	if err != nil {
		return err
	}

	if !c.JSON {
		fmt.Print(runtimeText(&r))

		return nil
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")

	if err = enc.Encode(r); err != nil {
		return fmt.Errorf("print runtime: %w", err)
	}

	return nil
}

// readRuntime reads from the path socket gives; nil: patrol.RuntimeSocket.
func readRuntime(ctx context.Context, socket func() (string, error)) (vitals.Reading, error) {
	var r vitals.Reading

	if socket == nil {
		socket = patrol.RuntimeSocket
	}

	path, err := socket()
	if err != nil {
		return r, err
	}

	conn, err := sock.Dial(ctx, path)
	if err != nil {
		return r, fmt.Errorf("%w: %w", ErrNotRunning, err)
	}

	defer func() { _ = conn.Close() }()

	if err = json.NewDecoder(conn).Decode(&r); err != nil {
		return r, fmt.Errorf("read runtime: %w", err)
	}

	return r, nil
}

func runtimeText(r *vitals.Reading) string {
	var b strings.Builder

	up := (time.Duration(r.UptimeS) * time.Second).String()
	fmt.Fprintf(&b, "uptime %s\ngoroutines %d\nheap %.1f MiB\nalloc rate %.1f MiB/s\ngc cpu %.1f%%\n",
		up, r.Goroutines, float64(r.HeapLive)/mib, r.AllocRate/mib, r.GCCPU*percent)

	names := make([]string, 0, len(r.Pools))
	for n := range r.Pools {
		names = append(names, n)
	}

	slices.Sort(names)

	for _, n := range names {
		p := r.Pools[n]
		fmt.Fprintf(&b, "pool %s: open %d, in use %d, idle %d, max %d, waits %d, wait %dms\n",
			n, p.Open, p.InUse, p.Idle, p.Max, p.Waits, p.WaitMS)
	}

	if i := slices.IndexFunc(r.Writer, func(h vitals.Hold) bool { return h.Open }); i >= 0 {
		fmt.Fprintf(&b, "writer hold: %s for %dms\n", r.Writer[i].Label, r.Writer[i].AgeMS)
	} else {
		b.WriteString("writer hold: none\n")
	}

	if len(r.Busy) > 0 {
		fmt.Fprintf(&b, "busy: %s\n", strings.Join(r.Busy, ", "))
	} else {
		b.WriteString("busy: none\n")
	}

	if len(r.Streams) == 0 {
		b.WriteString("streams: none\n")
	}

	fmt.Fprintf(&b, "stream total without first boards: %.1f KiB/min\n", float64(r.StreamPerMin)/kib)
	writeBuilds(&b, &r.Builds)

	for i := range r.Streams {
		printRate(&b, &r.Streams[i])
	}

	b.WriteString("goroutines by function:\n")

	for _, f := range r.Funcs[:min(len(r.Funcs), topFuncs)] {
		fmt.Fprintf(&b, "  %d\t%s\n", f.Count, f.Name)
	}

	for _, n := range slices.Sorted(maps.Keys(r.Queries)) {
		fmt.Fprintf(&b, "queries %s:\n", n)

		for _, q := range r.Queries[n][:min(len(r.Queries[n]), topQueries)] {
			fmt.Fprintf(&b, "  %d\t%s\t%s\t%s\n", q.Count, micros(q.TotalUS), micros(q.LongestUS), q.Label)
		}
	}

	return b.String()
}

func printRate(b *strings.Builder, s *vitals.StreamRate) {
	routes := strings.Join(s.Routes, ", ")
	if routes == features.AllRoutes {
		routes = "full board"
	}

	if s.Phone {
		routes = "phone " + routes
	}

	fmt.Fprintf(b, "stream %s: %.1f KiB/min after the first board, %.1f KiB sent in the last hour, open %d\n",
		routes, float64(s.PerMin)/kib, float64(s.Bytes)/kib, s.Open)
	fmt.Fprintf(b, "  open time %s, opened %d, first boards %.1f KiB sent, opened with a patch %d, %.1f KiB sent\n",
		time.Duration(s.OpenS)*time.Second, s.Opens, float64(s.FirstBytes)/kib,
		s.PatchedOpens, float64(s.PatchedBytes)/kib)

	if len(s.Keys) > 0 {
		keys := make([]string, 0, len(s.Keys))
		for _, k := range s.Keys {
			keys = append(keys, fmt.Sprintf("%s %.1f KiB", k.Key, float64(k.Bytes)/kib))
		}

		fmt.Fprintf(b, "  patches raw, before gzip: %s; all keys %.1f KiB\n",
			strings.Join(keys, ", "), float64(s.PatchBytes)/kib)
	}

	for _, w := range s.Wire {
		fmt.Fprintf(b, "    %s: %.1f KiB, sends %d\n", w.Key, float64(w.Bytes)/kib, w.Sends)
	}
}

func writeBuilds(b *strings.Builder, builds *vitals.Builds) {
	if l := builds.Last; l != nil {
		fmt.Fprintf(b, "board build last: %s at %s\n", micros(l.TookUS), l.At.Format(time.DateTime))
	} else {
		b.WriteString("board build last: none\n")
	}

	w := builds.Worst
	if w == nil {
		b.WriteString("board builds last hour: none\n")

		return
	}

	secs := make([]string, 0, len(w.Sections))
	for _, s := range w.Sections {
		secs = append(secs, s.Name+" "+micros(s.TookUS))
	}

	fmt.Fprintf(b, "board builds last hour: %d, worst %s at %s: %s\n",
		builds.Count, micros(w.TookUS), w.At.Format(time.DateTime), strings.Join(secs, ", "))
}

// micros is a duration in microseconds as the time package prints it.
func micros(us int64) string { return (time.Duration(us) * time.Microsecond).String() }

const (
	kib     = 1 << 10
	mib     = 1 << 20
	percent = 100
)
