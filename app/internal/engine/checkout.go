package engine

import (
	"context"

	"patrol/internal/tracker"
)

// Checkout is where an item's steps work and what its checks and diff read.
type Checkout interface {
	Create(ctx context.Context, i *tracker.Item) error
	Remove(ctx context.Context, i *tracker.Item) error
	Dir(i *tracker.Item) string
	// State is the checkout's changed files against its base and a hash of the change.
	State(ctx context.Context, i *tracker.Item) (changed []string, tree string, err error)
	Cwd(i *tracker.Item) string
	Settings(role string, item int64) (string, error)
}

// Checkout is the checkout of kind's items.
func (r *Engine) Checkout(kind tracker.Kind) Checkout {
	if kind == tracker.KindPart || kind == tracker.KindReview {
		return r.Handler(kind)
	}

	return r.issueCo
}

// Handler is the flow of a part or review kind.
func (r *Engine) Handler(kind tracker.Kind) Handler {
	if kind == tracker.KindReview {
		return r.reviews
	}

	return r.parts
}

// Parts is the part handler; Reviews is the review handler.
func (r *Engine) Parts() PartHandler     { return r.parts }
func (r *Engine) Reviews() ReviewHandler { return r.reviews }
