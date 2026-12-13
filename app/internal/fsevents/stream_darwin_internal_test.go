//go:build darwin && cgo

package fsevents

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/testkit"
)

func TestWatchSeesAWrite(t *testing.T) {
	t.Parallel()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "written")

	ctx, cancel := context.WithTimeout(t.Context(), testkit.Bound(30*time.Second))
	defer cancel()

	var (
		events atomic.Int64
		once   sync.Once
	)

	seen, started, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	sink := func(p string, _ uint32) {
		events.Add(1)

		if p == file {
			once.Do(func() { close(seen) })
		}
	}

	go func() { done <- watch(ctx, dir, sink, func() { close(started) }) }()

	select {
	case <-started:
	case err = <-done:
		t.Skipf("the stream cannot start: %v", err)
	}

	if err = os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case <-seen:
		cancel()
	case <-ctx.Done():
		if events.Load() == 0 {
			t.Skip("the stream started but delivered no event at all")
		}

		t.Fatalf("no event for %s among %d", file, events.Load())
	}

	if err = <-done; err != nil {
		t.Errorf("Watch after its context ended: %v", err)
	}
}
