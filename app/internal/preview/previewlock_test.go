package preview //nolint:testpackage // probes unexported previewHeld and removeLaneFiles

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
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

func TestSweepRunsSideBySide(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), newFileMode); err != nil {
		t.Fatal(err)
	}

	// Each branch blocks on the fifo until the other has opened it.
	script := filepath.Join(root, "preview.sh")
	body := `case "$1" in
diff) echo started > fifo; echo diff-out; exit 1 ;;
shift) read -r line < fifo; echo shift-out ;;
esac
`

	if err := os.WriteFile(script, []byte(body), newFileMode); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	diff, shift := Sweep(ctx, root, t.TempDir(), "side", []string{"sh", script}, "before", "after", "[]")

	if string(diff.Out) != "diff-out\n" || diff.Err == nil || diff.Took <= 0 {
		t.Errorf("diff = %q, %v, %s; want its output and its failure", diff.Out, diff.Err, diff.Took)
	}

	if string(shift.Out) != "shift-out\n" || shift.Err != nil || shift.Took <= 0 {
		t.Errorf("shift = %q, %v, %s; want its output", shift.Out, shift.Err, shift.Took)
	}
}

func TestSweepStoppedCommandCloses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), newFileMode); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(root, "preview.sh")
	body := `trap 'sleep 3; echo closed; exit 1' TERM
echo up > fifo
while :; do sleep 1; done
`

	if err := os.WriteFile(script, []byte(body), newFileMode); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		_, _ = os.ReadFile(filepath.Join(root, "fifo"))

		cancel()
	}()

	run := runSweep(ctx, root, []string{"sh", script}, "shift")

	if !strings.Contains(string(run.Out), "closed") {
		t.Errorf("the stopped command was killed before it closed: %q, %v", run.Out, run.Err)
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
