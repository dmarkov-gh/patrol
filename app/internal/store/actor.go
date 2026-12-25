package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"patrol/internal/agents"
)

// fixedActors are the journal actors that are no agent.
func fixedActors() []string {
	return []string{"planner", "chat", "agent", "patrol", "shell", "user", "deputy", "review", "rollout"}
}

// actorNames is every agent name of agents.yml and the fixed actors, sorted.
func actorNames() []string {
	names := fixedActors()

	all := agents.All()
	for i := range all {
		names = append(names, all[i].Name)
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// seedActors makes actor_name hold exactly names, in one transaction.
func seedActors(ctx context.Context, db *sql.DB, names []string) error {
	list, err := json.Marshal(names)
	if err != nil {
		return fmt.Errorf("seed actors: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("seed actors: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO actor_name (name) SELECT value FROM json_each(?)`, string(list))
	if err != nil {
		return fmt.Errorf("seed actors: %w", err)
	}

	_, err = tx.ExecContext(ctx, `DELETE FROM actor_name WHERE name NOT IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return fmt.Errorf("prune actors: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("seed actors: %w", err)
	}

	return nil
}
