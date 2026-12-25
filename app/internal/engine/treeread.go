package engine

import (
	"context"
	"fmt"
	"slices"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// treeKey names what a part's checkout was read at.
type treeKey struct {
	attempt     int
	step, ended int64
	index       string
}

// treeSeen is what treeOf found at key.
type treeSeen struct {
	key               treeKey
	conflict, changed []string
	tree              string
}

func (r *Engine) treeKeyOf(in *flow.Input) (treeKey, bool) {
	key := treeKey{attempt: in.Item.Attempt}

	if n := len(in.Steps); n > 0 {
		key.step, key.ended = in.Steps[n-1].ID, in.Steps[n-1].Ended
	}

	var ok bool

	key.index, ok = proc.IndexStamp(r.Checkout(in.Item.Kind).Dir(&in.Item))

	return key, ok
}

// seenTree is InputWith's tree read for a part in a tick: the kept read while its key stays, which sets aside; else a
// read in place.
func (r *Engine) seenTree(aside *bool) func(context.Context, *flow.Input) error {
	return func(ctx context.Context, in *flow.Input) error {
		if in.Item.State == tracker.StateLanded {
			return nil
		}

		key, ok := r.treeKeyOf(in)

		r.toldMu.Lock()
		seen, had := r.trees[in.Item.ID]
		r.toldMu.Unlock()

		if !ok || !had || seen.key != key {
			return r.treeOf(ctx, in)
		}

		in.Conflict, in.Changed, in.Tree = slices.Clone(seen.conflict), slices.Clone(seen.changed), seen.tree
		*aside = true

		return nil
	}
}

// refreshTree reads the part's checkout outside every lock, one flight per part, and wakes a tick on a new answer.
func (r *Engine) refreshTree(ctx context.Context, in *flow.Input) {
	id := in.Item.ID
	done := make(chan struct{})

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if r.treeReads[id] != nil {
		return
	}

	r.treeReads[id] = done

	snap := &flow.Input{Item: in.Item, Steps: slices.Clone(in.Steps)}
	free := context.WithoutCancel(ctx)

	// It must not take mu: a fresh read under mu waits for done.
	r.flights.Go(fmt.Sprintf("tree #%d", id), supervise.Drain, func() {
		rctx, cancel := r.Bounded(free)
		err := r.readTree(rctx, snap)

		cancel()

		differs := r.keepTree(snap, err)

		r.toldMu.Lock()
		delete(r.treeReads, id)
		r.toldMu.Unlock()
		close(done)

		if differs {
			r.Wake()
		}
	})
}

// awaitTree waits for the part's running refresh, whose git diff may hold index.lock.
func (r *Engine) awaitTree(id int64) {
	r.toldMu.Lock()
	done := r.treeReads[id]
	r.toldMu.Unlock()

	if done != nil {
		<-done
	}
}

// keepTree stores the read in, or drops the part's kept one after a failed read; true when the answer differs.
func (r *Engine) keepTree(in *flow.Input, err error) bool {
	// Stamped after the read, as git diff may rewrite the index.
	key, ok := r.treeKeyOf(in)

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	id := in.Item.ID
	was, had := r.trees[id]

	if err != nil || !ok {
		delete(r.trees, id)

		return false
	}

	r.trees[id] = treeSeen{key: key, conflict: slices.Clone(in.Conflict), changed: slices.Clone(in.Changed), tree: in.Tree}

	return had && (was.tree != in.Tree || !slices.Equal(was.conflict, in.Conflict) || !slices.Equal(was.changed, in.Changed))
}

// standsAside says the decision f made on a kept read may stand: carrying it out does nothing to the checkout.
func (r *Engine) standsAside(id int64, f *flow.Final) bool {
	if f.Effects.Rerun != "" || f.Effects.Wait != nil {
		return false
	}

	switch f.Move.Kind {
	case flow.Hold, "":
		return true
	case flow.Launch, flow.Make:
		return f.Effects.Slot != ""
	case flow.Leader:
		r.toldMu.Lock()
		defer r.toldMu.Unlock()

		return r.told[id] == f.Move.Reason
	}

	return false
}
