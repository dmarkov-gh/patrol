// Package proposal is the proposal service a feature reads and prunes the user's proposals through.
package proposal

import (
	"context"

	"patrol/internal/features"
	"patrol/internal/proposal"
)

type (
	// Proposal is one proposed file.
	Proposal = proposal.Proposal
	// Store keeps the proposals.
	Store = proposal.Store
	// Hooks are the hooks a proposal's apply and drop call.
	Hooks = proposal.Hooks
)

// StaleSettled counts the settled proposals PruneSettled would delete.
func StaleSettled(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return proposal.StaleSettled(ctx, features.ServiceDB(db, features.Reads), before)
}

// PruneSettled deletes the proposals settled before before.
func PruneSettled(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return proposal.PruneSettled(ctx, features.ServiceDB(db, features.Deletes), before)
}
