// Package vitals reads what the app does under the hood: goroutines, database pools, memory and the writer's holds.
// Nothing here runs unless a request asks for a Reading.
package vitals

import "time"

type (
	// Func is the goroutines that started in one function.
	Func struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	// Feature is the goroutines running under one feature's task label; "-" is the unlabelled ones.
	Feature struct {
		Name       string `json:"name"`
		Goroutines int    `json:"goroutines"`
	}

	// Pool is one database pool's sql.DBStats.
	Pool struct {
		Max    int   `json:"max"`
		Open   int   `json:"open"`
		InUse  int   `json:"in_use"`
		Idle   int   `json:"idle"`
		Waits  int64 `json:"waits"`
		WaitMS int64 `json:"wait_ms"`
	}

	// Query is the statements one caller sent to a pool since the process started.
	Query struct {
		Label     string `json:"label"`
		Count     int64  `json:"count"`
		TotalUS   int64  `json:"total_us"`
		LongestUS int64  `json:"longest_us"`
	}

	// Hold is one writer transaction hold: AgeMS is its age while Open, else its length.
	Hold struct {
		Label string    `json:"label"`
		AgeMS int64     `json:"age_ms"`
		At    time.Time `json:"at"`
		Open  bool      `json:"open"`
	}

	// StreamRate is what the page streams of one route set received in the last hour: Bytes over OpenS seconds of
	// open streams, summed over them; PerMin is per stream.
	StreamRate struct {
		Routes []string `json:"routes"`
		Open   int      `json:"open"`
		Bytes  int64    `json:"bytes"`
		OpenS  int64    `json:"open_s"`
		PerMin int64    `json:"per_min"`
	}

	// BuildSection is one named part of a board build.
	BuildSection struct {
		Name   string `json:"name"`
		TookUS int64  `json:"took_us"`
	}

	// Build is one board build; only a worst one has Sections, longest first.
	Build struct {
		TookUS   int64          `json:"took_us"`
		At       time.Time      `json:"at"`
		Sections []BuildSection `json:"sections,omitempty"`
	}

	// Builds is the last board build, and the count and worst of the last hour.
	Builds struct {
		Count int64  `json:"count"`
		Last  *Build `json:"last,omitempty"`
		Worst *Build `json:"worst,omitempty"`
	}

	// Reading is one read of the app's inner state. AllocRate (bytes/s) and GCCPU (0..1) span the time since the
	// previous Read; the first covers the time since Sources.Started, so Started must be the process's start.
	Reading struct {
		At         time.Time          `json:"at"`
		UptimeS    int64              `json:"uptime_s"`
		Goroutines int                `json:"goroutines"`
		Funcs      []Func             `json:"funcs"`
		Features   []Feature          `json:"features"`
		Pools      map[string]Pool    `json:"pools"`
		Queries    map[string][]Query `json:"queries"`
		HeapLive   uint64             `json:"heap_live"`
		AllocRate  float64            `json:"alloc_rate"`
		GCCPU      float64            `json:"gc_cpu"`
		Busy       []string           `json:"busy"`
		Writer     []Hold             `json:"writer"`
		Streams    []StreamRate       `json:"streams"`
		Builds     Builds             `json:"builds"`
		// StreamPerMin is the bytes of all Streams by the minute of the last hour.
		StreamPerMin int64 `json:"stream_per_min"`
	}

	// Point is one minute of the totals of a Reading; PoolWaits is the pools' wait count since the process started.
	Point struct {
		At            int64   `json:"at"`
		Goroutines    int     `json:"goroutines"`
		HeapLive      uint64  `json:"heap_live"`
		AllocRate     float64 `json:"alloc_rate"`
		PoolWaits     int64   `json:"pool_waits"`
		LongestHoldMS int64   `json:"longest_hold_ms"`
	}

	// Day is the last 24 hours of Points, oldest first, and when the process started in them: the reloads.
	Day struct {
		Points []Point `json:"points"`
		Starts []int64 `json:"starts"`
	}
)

// StreamPerMin is the bytes of rows divided by the minutes patrol ran in the last hour, at least one.
func StreamPerMin(rows []StreamRate, uptimeS int64) int64 {
	var sum int64
	for i := range rows {
		sum += rows[i].Bytes
	}

	minute := int64(time.Minute / time.Second)

	return sum * minute / min(max(uptimeS, minute), int64(time.Hour/time.Second))
}
