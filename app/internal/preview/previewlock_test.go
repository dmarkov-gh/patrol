package preview //nolint:testpackage // probes unexported previewHeld and removeLaneFiles

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPreviewHeldIgnoresForks(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	lane := "forky"
	files := []string{laneLog(work, lane), laneLock(work, lane)}

	if err := os.MkdirAll(stewardRun(work), newDirMode); err != nil {
		t.Fatal(err)
	}

	var stop atomic.Bool

	var wg sync.WaitGroup

	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				_ = exec.CommandContext(t.Context(), "true").Run()
			}
		})
	}

	defer func() {
		stop.Store(true)
		wg.Wait()
	}()

	for range 100 {
		probeUnheld(t, work, lane, files)
	}
}

func probeUnheld(t *testing.T, work, lane string, files []string) {
	t.Helper()

	for _, f := range files {
		if err := os.WriteFile(f, nil, newFileMode); err != nil {
			t.Fatal(err)
		}
	}

	if previewHeld(laneLock(work, lane)) {
		t.Fatal("unheld lane lock reported held")
	}

	if err := removeLaneFiles(work, lane); err != nil {
		t.Fatal(err)
	}

	for _, f := range files {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("%s not removed: %v", filepath.Base(f), err)
		}
	}
}
