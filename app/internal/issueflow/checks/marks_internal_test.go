package checks

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

func TestCheckExecMarksItsPid(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = r.RunArgv

	want := proc.Label{Name: "checks", Item: 7, Step: tracker.StepChecks}
	file := filepath.Join(t.TempDir(), "pids")

	h := proc.NewHost()

	ctx, cancel := context.WithCancel(engine.WithMark(proc.With(t.Context(), h), want))
	defer cancel()

	returned := make(chan error, 1)

	go func() {
		_, err := r.checkExec(ctx, filepath.Dir(file), sleeper(file), io.Discard)
		returned <- err
	}()

	shell := sleeperPids(t, file)[0]

	for deadline := time.Now().Add(20 * time.Second); h.Marks()[shell] != want; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("mark of the running check = %+v, want %+v", h.Marks()[shell], want)
		}
	}

	cancel()

	if err := <-returned; err == nil {
		t.Error("a cancelled check returned no error")
	}

	if l, ok := h.Marks()[shell]; ok {
		t.Errorf("mark after the check returned = %+v, want none", l)
	}
}
