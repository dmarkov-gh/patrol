package vitals

import (
	"encoding/json"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	// Window is how long the history keeps its minutes.
	Window = 24 * time.Hour
	// Every is the time between two points.
	Every = time.Minute

	filePerm = 0o600
)

type (
	// History keeps a Day in memory and in a file, so a reload does not lose it.
	History struct {
		path string

		mu  sync.Mutex
		day Day
	}
)

// OpenHistory reads the history kept at path, drops what is older than Window and records now as a start; a missing or
// unreadable file starts an empty one.
func OpenHistory(path string, now time.Time) *History {
	h := &History{path: path}

	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &h.day)
	}

	h.day.Starts = append(h.day.Starts, now.Unix())
	h.trim(now)

	return h
}

// Record adds the totals of r as the newest point and saves the history.
func (h *History) Record(r *Reading) {
	var waits, longest int64

	for _, p := range r.Pools {
		waits += p.Waits
	}

	for _, w := range r.Writer {
		longest = max(longest, w.AgeMS)
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	h.day.Points = append(h.day.Points, Point{At: r.At.Unix(), Goroutines: r.Goroutines, HeapLive: r.HeapLive,
		AllocRate: r.AllocRate, PoolWaits: waits, LongestHoldMS: longest})
	h.trim(r.At)
	h.save()
}

// Day is a copy of the kept points and starts.
func (h *History) Day() Day {
	h.mu.Lock()
	defer h.mu.Unlock()

	return Day{Points: slices.Clone(h.day.Points), Starts: slices.Clone(h.day.Starts)}
}

// trim drops the points and starts older than Window before now; under mu.
func (h *History) trim(now time.Time) {
	from := now.Add(-Window).Unix()

	h.day.Points = slices.DeleteFunc(h.day.Points, func(p Point) bool { return p.At < from })
	h.day.Starts = slices.DeleteFunc(h.day.Starts, func(at int64) bool { return at < from })

	if h.day.Points == nil {
		h.day.Points = []Point{}
	}
}

// save writes the history through a temp file; a failure is dropped, the next minute writes it again. Under mu.
func (h *History) save() {
	data, err := json.Marshal(h.day)
	if err != nil {
		return
	}

	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, data, filePerm) == nil {
		_ = os.Rename(tmp, h.path)
	}
}
