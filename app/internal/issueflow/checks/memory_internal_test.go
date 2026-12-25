package checks

import "testing"

func TestMeterSumsConcurrentCommands(t *testing.T) {
	t.Parallel()

	held := map[int]uint64{1: 300 << mibShift, 2: 200 << mibShift}
	first, second := &memoryCell{}, &memoryCell{}
	m := &meter{live: map[int]*memoryCell{1: first, 2: second}, read: func(pids []int) []uint64 {
		out := make([]uint64, len(pids))
		for k, pid := range pids {
			out[k] = held[pid]
		}

		return out
	}}

	m.sample()
	delete(m.live, 1)

	held[2] = 400 << mibShift

	m.sample()

	if m.runPeak() != 500 || first.peak != 300 || second.peak != 400 {
		t.Fatalf("run %d, commands %d and %d; want 500, 300 and 400", m.runPeak(), first.peak, second.peak)
	}
}
