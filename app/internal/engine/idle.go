package engine

import "patrol/internal/flow"

// LastMove is the kind and step of an item's last move and, for a hold, its reason.
type LastMove struct {
	Kind, Step, Hold string
	Queued           bool // checks only the land ticket holder runs
	Quick            bool // a quick checks round
}

// KeepMove records d as the item's last move; under mu.
func (r *Engine) KeepMove(id int64, d *flow.Decision) {
	m := LastMove{Kind: d.Kind, Step: d.Step, Queued: d.Queued, Quick: d.Quick}
	if d.Kind == flow.Hold {
		m.Hold = d.Reason
	}

	r.moves[id] = m
}

// Move is the item's last move, false when it made none since the start; under mu.
func (r *Engine) Move(id int64) (LastMove, bool) {
	m, ok := r.moves[id]

	return m, ok
}

func (r *Engine) SetMove(id int64, m LastMove) { r.moves[id] = m }

func (r *Engine) DropMove(id int64) { delete(r.moves, id) }
