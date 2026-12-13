// Package proc is the process service a feature runs commands through.
package proc

import (
	"context"
	"os/exec"

	"patrol/internal/proc"
)

// ErrStopped is the error of a command patrol stopped.
var ErrStopped = proc.ErrStopped

// Environ is the environment without the drop keys.
func Environ(drop ...string) []string { return proc.Environ(drop...) }

// OutputEnv runs the command in env and returns its output.
func OutputEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	return proc.OutputEnv(ctx, env, name, args...)
}

// OutputInput is OutputEnv with stdin on the command's standard input.
func OutputInput(ctx context.Context, env []string, stdin, name string, args ...string) ([]byte, error) {
	return proc.OutputInput(ctx, env, stdin, name, args...)
}

// AttachedEnv runs the command in env attached to patrol's terminal.
func AttachedEnv(ctx context.Context, env []string, name string, args ...string) error {
	return proc.AttachedEnv(ctx, env, name, args...)
}

// Utility marks ctx's commands as patrol's own.
func Utility(ctx context.Context) context.Context { return proc.Utility(ctx) }

// Git runs git in dir and returns its output.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	return proc.Git(ctx, dir, args...)
}

// RunHeld runs the command cmd builds while patrol holds it.
func RunHeld(ctx context.Context, cmd func(ctx context.Context) *exec.Cmd) error {
	return proc.RunHeld(ctx, cmd)
}
