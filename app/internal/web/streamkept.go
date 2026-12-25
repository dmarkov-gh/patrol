package web

import (
	"slices"
	"sync"
	"time"
)

const (
	keptPerStream = 8
	keptClosed    = 16
	keptBytes     = 32 << 20
	keptAge       = 10 * time.Minute
)

type keptSnapshot struct {
	id   string
	wire boardKeys
}

type closedSnapshot struct {
	keptSnapshot

	ended time.Time
}

// keptSnapshots are the snapshots streams have sent, which a new stream may start from; a route move leaves them.
type keptSnapshots struct {
	mu     sync.Mutex
	open   map[*keptStream]bool
	closed []closedSnapshot
}

// keptStream holds what one open stream sent last.
type keptStream struct {
	all  *keptSnapshots
	sent []keptSnapshot
}

func (k *keptSnapshots) stream() *keptStream {
	k.mu.Lock()
	defer k.mu.Unlock()

	if k.open == nil {
		k.open = map[*keptStream]bool{}
	}

	s := &keptStream{all: k}
	k.open[s] = true

	return s
}

func (s *keptStream) add(id string, wire boardKeys) {
	s.all.mu.Lock()
	defer s.all.mu.Unlock()

	s.sent = append(s.sent, keptSnapshot{id: id, wire: wire})
	s.sent = s.sent[max(0, len(s.sent)-keptPerStream):]
}

// end moves the stream's snapshots to the closed list.
func (s *keptStream) end(now time.Time) {
	k := s.all

	k.mu.Lock()
	defer k.mu.Unlock()

	delete(k.open, s)

	for _, sn := range s.sent {
		// Streams send the same snapshots, which must not fill the list twice.
		k.closed = slices.DeleteFunc(k.closed, func(c closedSnapshot) bool { return c.id == sn.id })
		k.closed = append(k.closed, closedSnapshot{keptSnapshot: sn, ended: now})
	}

	k.trim(now)
}

// trim drops the closed snapshots past their age, then the oldest ones over the count or size; mu is held.
func (k *keptSnapshots) trim(now time.Time) {
	k.closed = slices.DeleteFunc(k.closed, func(c closedSnapshot) bool { return now.Sub(c.ended) > keptAge })

	from, size := len(k.closed), 0
	for from > 0 && len(k.closed)-from < keptClosed {
		for _, v := range k.closed[from-1].wire {
			size += len(v)
		}

		if size > keptBytes {
			break
		}

		from--
	}

	k.closed = slices.Delete(k.closed, 0, from)
}

// lookup is the wire keys of the snapshot id, while a stream holds it or it is still kept.
func (k *keptSnapshots) lookup(id string, now time.Time) (boardKeys, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	for s := range k.open {
		for _, sn := range s.sent {
			if sn.id == id {
				return sn.wire, true
			}
		}
	}

	k.trim(now)

	for _, c := range k.closed {
		if c.id == id {
			return c.wire, true
		}
	}

	return nil, false
}
