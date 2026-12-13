package features

import (
	"context"
	"time"

	"patrol/internal/checks"
)

// Host is what the modules outside the core share of it, as four services; a module's own Host embeds it and adds what
// only it reads.
type Host interface {
	Storage
	Notices
	Runner
	Checking
}

// Storage is the feature's database access.
type Storage interface {
	// Store is the feature's database access, checked against its capabilities.
	Store(feature string) *Store
}

// Notices are the failures and the page rebuilds a module raises.
type Notices interface {
	Failf(ctx context.Context, key, format string, args ...any)
	Dismiss(key string)
	// Push has the page rebuilt now: the board sections under keys, else every wanted one.
	Push(keys ...string)
}

// Runner is how a module asks for a job to run and for a feature's readiness.
type Runner interface {
	Ready(feature string) bool
	RunNow(ids ...string)
}

// Checking is the check registry and its pass.
type Checking interface {
	CheckRegistry() *checks.Registry
	ApplyChecks(ctx context.Context, now time.Time) error
}
