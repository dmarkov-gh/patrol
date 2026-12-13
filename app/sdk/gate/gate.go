// Package gate is the gate service a feature reads the gate's config and call log through.
package gate

import (
	"context"

	"patrol/internal/features"
	"patrol/internal/gate"
)

type (
	// Make is the gate's make rules.
	Make = gate.Make
	// Config is the gate section of the config.
	Config = gate.Config
)

// DefaultConfig is the gate section's defaults.
func DefaultConfig() *Config { return gate.DefaultConfig() }

// DefaultMake is the make rules' defaults.
func DefaultMake() *Make { return gate.DefaultMake() }

// StaleCalls counts the call rows PruneCalls would delete.
func StaleCalls(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return gate.StaleCalls(ctx, features.ServiceDB(db, features.Reads), before)
}

// PruneCalls deletes the call rows before before.
func PruneCalls(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return gate.PruneCalls(ctx, features.ServiceDB(db, features.Deletes), before)
}
