// Package area is the area service a feature reads the area agents' runs through.
package area

import (
	"context"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/features"
)

type (
	// Ask is a question put to an area agent.
	Ask = area.Ask
	// Agent is one area agent.
	Agent = agents.Agent
)

// Of is the agent with id.
func Of(id string) Agent { return agents.Of(id) }

// StaleRuns counts the runs PruneRuns would delete.
func StaleRuns(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return area.StaleRuns(ctx, features.ServiceDB(db, features.Reads), before)
}

// PruneRuns deletes the runs before before.
func PruneRuns(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return area.PruneRuns(ctx, features.ServiceDB(db, features.Deletes), before)
}
