// Package profile saves runtime profiles of the running app to disk for later analysis.
package profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"sort"
	"sync"
	"time"

	"patrol/internal/supervise"
)

const (
	// blockRate is the nanoseconds a goroutine blocks, on average, per block-profile sample.
	blockRate = 1_000_000
	// mutexFraction samples one in so many mutex contention events.
	mutexFraction = 100
	// maxBytes is the total size of the saved captures; the oldest go first.
	maxBytes = 400 << 20

	// stackDebug makes the goroutine profile a full text dump with each goroutine's wait reason and stack.
	stackDebug = 2

	dirMode  = 0o750
	fileMode = 0o600
)

// runtimeMetrics are the runtime/metrics samples metrics.json holds.
var runtimeMetrics = []string{ //nolint:gochecknoglobals // a constant list
	"/sched/goroutines:goroutines",
	"/memory/classes/heap/objects:bytes",
	"/memory/classes/total:bytes",
	"/gc/cycles/total:gc-cycles",
	"/gc/heap/allocs:bytes",
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9-]+`)

// Enable turns on the block and mutex profiles, which the runtime keeps off.
func Enable() {
	runtime.SetBlockProfileRate(blockRate)
	runtime.SetMutexProfileFraction(mutexFraction)
}

// ErrBusy is a capture asked for while another runs.
var ErrBusy = errors.New("a profile capture is already running")

// Capturer saves a capture on request: one at a time, within maxBytes; the gap binds Capture only.
type Capturer struct {
	dir string
	dbs map[string]*sql.DB

	cpu   time.Duration
	gap   time.Duration
	limit int64
	now   func() time.Time

	mu      sync.Mutex
	running bool
	last    time.Time
	wg      supervise.Node
}

// Supervisor is the node of the running capture.
func (c *Capturer) Supervisor() *supervise.Node { return &c.wg }

// New returns a Capturer that writes under dir and reads the stats of each named pool in dbs; a capture records the CPU
// profile for span and starts no sooner than gap after the last.
func New(dir string, dbs map[string]*sql.DB, span, gap time.Duration) *Capturer {
	return &Capturer{dir: dir, dbs: dbs, cpu: span, gap: gap, limit: maxBytes, now: time.Now}
}

// Capture saves goroutine, heap, block, mutex and CPU profiles and metrics.json in the background, to a directory
// named by the time and reason; a call too soon after the last or during one that runs does nothing.
func (c *Capturer) Capture(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if c.running || (!c.last.IsZero() && now.Sub(c.last) < c.gap) {
		return
	}

	c.running, c.last = true, now

	c.wg.Go("profile capture", supervise.Drain, func() {
		_ = c.write(nil, now.UTC(), reason, c.cpu) // errors.txt keeps what failed
		c.finish()
	})
}

// CaptureNow saves a capture at once, whatever the gap, recording the CPU profile for span or until ctx ends, and
// returns its name.
func (c *Capturer) CaptureNow(ctx context.Context, reason string, span time.Duration) (string, error) {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()

		return "", ErrBusy
	}

	c.running = true
	at := c.now().UTC()
	c.mu.Unlock()

	defer c.finish()

	return captureName(at, reason), c.write(ctx.Done(), at, reason, span)
}

// finish prunes the captures and lets the next one start.
func (c *Capturer) finish() {
	c.prune()

	c.mu.Lock()
	c.running = false
	c.mu.Unlock()
}

func captureName(at time.Time, reason string) string {
	return at.Format("20060102T150405Z") + "-" + unsafeName.ReplaceAllString(reason, "-")
}

// write saves one capture, stop cutting the CPU span short; what fails is returned and goes to errors.txt in its
// directory.
func (c *Capturer) write(stop <-chan struct{}, at time.Time, reason string, span time.Duration) error {
	dir := filepath.Join(c.dir, captureName(at, reason))
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("capture dir: %w", err)
	}

	var errs []error

	save := func(name string, fn func(f *os.File) error) {
		if err := saveFile(filepath.Join(dir, name), fn); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}

	save("goroutine.txt", func(f *os.File) error { return wrap(pprof.Lookup("goroutine").WriteTo(f, stackDebug)) })
	save("metrics.json", func(f *os.File) error { return wrap(json.NewEncoder(f).Encode(c.snapshot(at, reason))) })
	save("heap.pb.gz", func(f *os.File) error { return wrap(pprof.Lookup("heap").WriteTo(f, 0)) })
	save("block.pb.gz", func(f *os.File) error { return wrap(pprof.Lookup("block").WriteTo(f, 0)) })
	save("mutex.pb.gz", func(f *os.File) error { return wrap(pprof.Lookup("mutex").WriteTo(f, 0)) })
	save("cpu.pb.gz", func(f *os.File) error {
		if err := pprof.StartCPUProfile(f); err != nil {
			return wrap(err)
		}

		timer := time.NewTimer(span)
		defer timer.Stop()

		select {
		case <-timer.C:
		case <-stop:
		}

		pprof.StopCPUProfile()

		return nil
	})

	err := errors.Join(errs...)
	if err != nil {
		_ = os.WriteFile(filepath.Join(dir, "errors.txt"), []byte(err.Error()+"\n"), fileMode)
	}

	return err
}

func wrap(err error) error {
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

func saveFile(path string, fn func(f *os.File) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fileMode)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}

	if err = fn(f); err != nil {
		_ = f.Close()

		return err
	}

	return wrap(f.Close())
}

// snapshot is the content of metrics.json.
func (c *Capturer) snapshot(at time.Time, reason string) map[string]any {
	samples := make([]metrics.Sample, len(runtimeMetrics))
	for i, name := range runtimeMetrics {
		samples[i].Name = name
	}

	metrics.Read(samples)

	rt := map[string]any{}

	for _, s := range samples {
		switch s.Value.Kind() { //nolint:exhaustive // only scalars are kept
		case metrics.KindUint64:
			rt[s.Name] = s.Value.Uint64()
		case metrics.KindFloat64:
			rt[s.Name] = s.Value.Float64()
		}
	}

	pools := map[string]sql.DBStats{}

	for name, db := range c.dbs {
		if db != nil {
			pools[name] = db.Stats()
		}
	}

	return map[string]any{"at": at.Format(time.RFC3339), "reason": reason, "runtime": rt, "db": pools}
}

// prune removes the oldest capture directories until the rest fit the limit.
func (c *Capturer) prune() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}

	type capture struct {
		path string
		size int64
	}

	var (
		caps  []capture
		total int64
	)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}

		path := filepath.Join(c.dir, e.Name())
		size := dirSize(path)
		caps = append(caps, capture{path, size})
		total += size
	}

	sort.Slice(caps, func(i, j int) bool { return caps[i].path < caps[j].path })

	for _, cp := range caps {
		if total <= c.limit {
			return
		}

		if os.RemoveAll(cp.path) == nil {
			total -= cp.size
		}
	}
}

func dirSize(path string) int64 {
	var n int64

	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // an unreadable entry counts as nothing
		}

		if info, ierr := d.Info(); ierr == nil {
			n += info.Size()
		}

		return nil
	})

	return n
}
