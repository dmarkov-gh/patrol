// Package tasktracker is the task tracker role a feature reads and serves the CLI's reads of.
package tasktracker

import (
	"context"
	"time"

	"patrol/internal/sock"
	"patrol/internal/tasktracker"
)

// Tracker reads the user's own tasks and moves them along their workflow.
type Tracker = tasktracker.Tracker

// ErrConfig says no tracker is configured.
var ErrConfig = tasktracker.ErrConfig

// Serve answers the CLI's tracker reads on the socket at path until ctx ends.
func Serve(ctx context.Context, path string, t Tracker, timeout time.Duration) error {
	return tasktracker.Serve(ctx, sock.Wire{}, path, t, timeout)
}
