package proc

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
)

// Host is the state the calls of one process share, carried to them by ctx.
type Host struct {
	*gitCaches

	reporter atomic.Pointer[func(ctx context.Context, key, text string)]
	held     heldRegistry
	marks    markRegistry
	hooks    hooksDir

	gitTimeout atomic.Int64
	gitTraces  traceRegistry
	// fetchLocks holds one mutex per repo.
	fetchLocks sync.Map
}

// gitCaches are keyed by what their answers rest on, so any number of Hosts may share them.
type gitCaches struct {
	// configPassed holds both configKeys, own and shared, of each config CheckConfig let through.
	configPassed sync.Map
	// mergeBases holds the answers of merge-base calls by the commits they named: the commit graph never changes.
	mergeBases sync.Map
	// nestedPassed holds the own configKeys of nested repos that passed, core.worktree allowed.
	nestedPassed sync.Map
	// linkLists holds each worktree's last linkList.
	linkLists sync.Map
}

// NewHost is a Host with nothing held, marked or cached.
func NewHost() *Host { return &Host{gitCaches: &gitCaches{}} }

// testCaches are the gitCaches of every Host From makes for a bare ctx in a test binary: each test would start
// cold and run git config and ls-files before every git call.
var testCaches gitCaches //nolint:gochecknoglobals // test binaries only, content-keyed

type hostKey struct{}

// With is ctx carrying h; a nil h leaves ctx as is.
func With(ctx context.Context, h *Host) context.Context {
	if h == nil {
		return ctx
	}

	return context.WithValue(ctx, hostKey{}, h)
}

// From is the Host With put in ctx. Without one a test binary gets a fresh Host that runs no hooks, and any other
// panics.
func From(ctx context.Context) *Host {
	if h, ok := ctx.Value(hostKey{}).(*Host); ok {
		return h
	}

	if !testing.Testing() {
		panic("proc: the ctx carries no Host: derive it from a root that proc.With wrapped")
	}

	return NewTestHost()
}

// NewTestHost is a Host on the test binary's shared gitCaches that runs no hooks; it panics outside a test binary.
func NewTestHost() *Host {
	if !testing.Testing() {
		panic("proc: NewTestHost outside a test binary")
	}

	h := &Host{gitCaches: &testCaches}
	h.hooks.dir = os.DevNull

	return h
}
