package issueflow

import (
	"slices"
)

// pool is one tick's issue slots, issues.parallel of them.
type pool struct {
	limit, used int
	ids         []int64          // the issues holding a slot
	out         []int64          // the issues in work holding none
	waits       int              // the issue steps that wait for a slot this tick
	reserved    []int64          // the issues whose pending reads ahead in the queue each keep a free slot
	stepping    map[int64]string // the step open of each item with one as the tick began
	takers      []int64          // the issues that take a slot ahead of the queue this tick, started ones included
	started     []int64          // the slot waiters the user started, which take the next slot ahead of the queue
}

// takerWaits says a taker holds no slot: no other issue takes a free one.
func (p *pool) takerWaits() bool {
	return slices.ContainsFunc(p.takers, func(id int64) bool { return !p.holds(id) })
}

// firstWaits says a taker or a started slot waiter waits for a slot.
func (p *pool) firstWaits() bool { return p.takerWaits() || len(p.started) > 0 }

// goesFirst says id may take a free slot while firstWaits.
func (p *pool) goesFirst(id int64) bool {
	return slices.Contains(p.takers, id) || slices.Contains(p.started, id)
}

// waitingTakers are the takers that hold no slot.
func (p *pool) waitingTakers() []int64 {
	return slices.DeleteFunc(slices.Clone(p.takers), p.holds)
}

// keptFor names the issues the free slots are kept from id for, nil when id may take one.
func (p *pool) keptFor(id int64) []int64 {
	switch {
	case p.free() == 0:
		return nil
	case p.firstWaits() && !p.goesFirst(id):
		return p.waitingTakers()
	case p.free() <= len(p.reserved):
		return p.reserved
	}

	return nil
}

// take seats id while a slot is free.
func (p *pool) take(id int64) bool {
	if p.free() == 0 {
		return false
	}

	p.used++
	p.ids = append(p.ids, id)

	return true
}

func (p *pool) free() int { return max(p.limit-p.used, 0) }

func (p *pool) holds(id int64) bool { return slices.Contains(p.ids, id) }

func (p *pool) release(id int64) {
	if k := slices.Index(p.ids, id); k >= 0 {
		p.ids = slices.Delete(p.ids, k, k+1)
		p.used--
	}
}

// open says the pool has a free slot and no issue step waits for one.
func (p *pool) open() bool { return p.free() > 0 && p.waits == 0 }

// takes says a take may seat an issue: the pool is open, or a taker waits and a slot is free.
func (p *pool) takes() bool { return p.open() || p.firstWaits() && p.free() > 0 }
