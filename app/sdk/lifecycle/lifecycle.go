// Package lifecycle is the lifecycle service a feature controls the running patrol through.
package lifecycle

import (
	"context"
	"io"
)

// Stopper says whether patrol is stopping.
type Stopper interface {
	Stopping() bool
}

// Output is the process's stderr writer.
type Output interface {
	Stderr() io.Writer
}

// Force runs a pass over every check now.
type Force interface {
	ForceChecks()
}

// Checks runs checks by name.
type Checks interface {
	RunCheck(ctx context.Context, name string) error
	RunChecks(ctx context.Context) error
}

// Control is the commands that steer the process; the arguments are the command line as the page or the terminal sent it.
type Control interface {
	LogPath() string
	Refresh(ctx context.Context, names []string) error
	Reload(ctx context.Context) error
	ForceTask(ctx context.Context, arg string) error
	Stop(ctx context.Context, arg string) error
	Quit(ctx context.Context) error
	Switch(ctx context.Context, arg string) error
	ServeRuntimeReads(ctx context.Context) error
	CheckConfigFile(ctx context.Context) error
	EditConfig(ctx context.Context, arg string) error
}

// Stale publishes whether main changed what a reload rebuilds since this build.
type Stale interface {
	CheckStale(ctx context.Context)
}
