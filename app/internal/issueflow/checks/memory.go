package checks

import (
	"context"
	"sync"
	"time"

	"patrol/internal/machine"
	"patrol/internal/proc"
)

const (
	// memoryEvery is how often the running commands' memory is sampled.
	memoryEvery = 500 * time.Millisecond
	mibShift    = 20
)

type (
	meterKey struct{}
	cellKey  struct{}
)

// memoryCell is one command's peak footprint in MiB, 0 until sampled.
type memoryCell struct{ peak int }

// meter samples the footprint of one checks run's commands; its timer runs only while one is live.
type meter struct {
	read func(pids []int) []uint64 // the footprint of each pid's process tree

	mu    sync.Mutex
	live  map[int]*memoryCell // by pid; a nil cell counts in the run's peak alone
	timer *time.Timer
	peak  int // the largest sum over the commands live at one sample, MiB
}

// withMeter is ctx with its meter, a new one unless it has one.
func withMeter(ctx context.Context) (context.Context, *meter) {
	if m, ok := ctx.Value(meterKey{}).(*meter); ok {
		return ctx, m
	}

	m := &meter{read: treeFootprints, live: map[int]*memoryCell{}}

	return context.WithValue(ctx, meterKey{}, m), m
}

// watchMemory samples pid's tree under ctx's meter and cell until done, after which the cell is no longer written.
func watchMemory(ctx context.Context, pid int) (done func()) {
	m, ok := ctx.Value(meterKey{}).(*meter)
	if !ok {
		return func() {}
	}

	cell, _ := ctx.Value(cellKey{}).(*memoryCell)

	m.mu.Lock()
	defer m.mu.Unlock()

	m.live[pid] = cell
	if m.timer == nil {
		m.timer = time.AfterFunc(memoryEvery, m.tick)
	}

	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()

		delete(m.live, pid)

		if len(m.live) == 0 && m.timer != nil {
			m.timer.Stop()
			m.timer = nil
		}
	}
}

func (m *meter) tick() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.timer == nil {
		return
	}

	m.sample()
	m.timer.Reset(memoryEvery)
}

// sample raises the live cells' peaks and the run's; under mu.
func (m *meter) sample() {
	pids := make([]int, 0, len(m.live))
	for pid := range m.live {
		pids = append(pids, pid)
	}

	var sum uint64

	for k, bytes := range m.read(pids) {
		sum += bytes

		if cell := m.live[pids[k]]; cell != nil {
			cell.peak = max(cell.peak, int(bytes>>mibShift))
		}
	}

	m.peak = max(m.peak, int(sum>>mibShift))
}

// runPeak is the run's peak so far, MiB, 0 when never sampled.
func (m *meter) runPeak() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.peak
}

func treeFootprints(pids []int) []uint64 {
	out := make([]uint64, len(pids))

	for k, under := range proc.Trees(pids) {
		for _, pid := range append(under, pids[k]) {
			if bytes, ok := machine.Footprint(pid); ok {
				out[k] += bytes
			}
		}
	}

	return out
}
