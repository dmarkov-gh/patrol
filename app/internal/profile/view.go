package profile

import (
	"fmt"
	"path/filepath"
)

// Group is goroutines sharing a wait reason and a stack; DBWait marks a stack waiting on a database connection.
type Group struct {
	Count  int      `json:"count"`
	Wait   string   `json:"wait"`
	Stack  []string `json:"stack"`
	DBWait bool     `json:"db_wait"`
	Task   string   `json:"-"` // the pprof task label
}

// PoolDiff is one pool stat of a capture against the previous one; Prev and Delta are zero without a previous capture.
type PoolDiff struct {
	Pool  string `json:"pool"`
	Field string `json:"field"`
	Cur   int64  `json:"cur"`
	Prev  int64  `json:"prev"`
	Delta int64  `json:"delta"`
}

// Entry is one capture in the list.
type Entry struct {
	Name   string `json:"name"`
	At     string `json:"at"`
	Reason string `json:"reason"`
}

// Opened is one capture with its pools against the capture before it (Against, nil for the oldest) and its goroutine groups.
type Opened struct {
	Name    string     `json:"name"`
	At      string     `json:"at"`
	Reason  string     `json:"reason"`
	Against *Entry     `json:"against,omitempty"`
	Pools   []PoolDiff `json:"pools"`
	Groups  []Group    `json:"groups"`
}

// Store reads the captures under its directory.
type Store string

// Entries lists the captures newest first.
func (s Store) Entries() ([]Entry, error) { return Entries(string(s)) }

// Open opens the listed capture name.
func (s Store) Open(name string) (*Opened, error) { return Open(string(s), name) }

// Entries lists the captures newest first from their metrics.json; one without a readable file is still being written and is left out.
func Entries(dir string) ([]Entry, error) {
	names, err := List(dir)
	if err != nil {
		return nil, err
	}

	out := make([]Entry, 0, len(names))

	for _, n := range names {
		if c, err := loadMetrics(filepath.Join(dir, n)); err == nil {
			out = append(out, Entry{Name: c.Name, At: c.At, Reason: c.Reason})
		}
	}

	return out, nil
}

// Open loads the capture name, which must be one of Entries, and compares it with the next older one.
func Open(dir, name string) (*Opened, error) {
	list, err := Entries(dir)
	if err != nil {
		return nil, err
	}

	at := -1

	for i, e := range list {
		if e.Name == name {
			at = i

			break
		}
	}

	if at < 0 {
		return nil, fmt.Errorf("%w: %q", ErrNoCapture, name)
	}

	cur, err := Load(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}

	o := &Opened{Name: cur.Name, At: cur.At, Reason: cur.Reason}

	var prev *Capture

	if at+1 < len(list) {
		if prev, err = loadMetrics(filepath.Join(dir, list[at+1].Name)); err != nil {
			return nil, err
		}

		o.Against = &Entry{Name: prev.Name, At: prev.At, Reason: prev.Reason}
	}

	o.Pools = append([]PoolDiff{}, Diff(cur, prev)...)
	o.Groups = Groups(cur.Goroutines)

	return o, nil
}
