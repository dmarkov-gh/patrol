package area

import (
	"context"
	"database/sql"
	"time"

	"patrol/internal/bus"
)

// Runs keeps the area runs and the messages to areas.
type Runs struct {
	DB  *sql.DB
	Now func() time.Time
	// Handlers are what `patrol` subscriptions run, by name.
	Handlers map[string]bus.Handler
	// FailLimit is the failed deliveries in a row that fail a subscription, 0 for no limit; OnFailed hears of each one.
	FailLimit int
	OnFailed  func(ctx context.Context, s *bus.Subscription)
	// CheckCommand is the check a command block's command and dir pass before they are written; nil checks nothing.
	CheckCommand CommandCheck
	// Refused is the call of a command that agent's run may not run, "" for none; nil refuses nothing.
	Refused func(agent, command string) string
	// Language is the user's language; nil is English.
	Language func() string
	// Work is the work dir an ask's shots are stored under; empty keeps no shots.
	Work string
	// Published says some feature publishes the kind and gives its payload keys; nil checks no kind.
	Published func(kind string) ([]string, bool)
}
