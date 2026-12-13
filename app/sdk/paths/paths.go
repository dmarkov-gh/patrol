// Package paths is the paths service a feature locates patrol's folders and checkouts through.
package paths

import (
	"context"

	"patrol/internal/paths"
)

type (
	// Paths are patrol's folders.
	Paths = paths.Paths
	// Checkout is the state of one checkout.
	Checkout = paths.Checkout
	// Config is the paths section of the config.
	Config = paths.Config
)

// DefaultConfig is the paths section's defaults.
func DefaultConfig() *Config { return paths.DefaultConfig() }

// ReadCheckout reads the state of the checkout at dir.
func ReadCheckout(ctx context.Context, dir string) Checkout { return paths.ReadCheckout(ctx, dir) }

// IssuesDir is rel under the issues folder of the work dir work.
func IssuesDir(work string, rel ...string) string { return paths.IssuesDir(work, rel...) }
