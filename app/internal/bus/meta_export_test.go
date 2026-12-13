package bus

import (
	"context"
	"time"
)

// WithStatusTimeout returns ctx under which the git call of a row's meta is capped at d.
func WithStatusTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, statusTimeoutKey{}, d)
}
