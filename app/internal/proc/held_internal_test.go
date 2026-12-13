package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// heldChild starts script, which writes the pids of its processes to "$0", through RunHeld.
func heldChild(ctx context.Context, t *testing.T, script string) (pids []int, returned <-chan error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "pids")
	done := make(chan error, 1)

	go func() {
		done <- RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, "sh", "-c", script, file)
		})
	}()

	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		var a, b int
		if n, _ := fmt.Sscan(string(data), &a, &b); n == 2 {
			return []int{a, b}, done
		}

		return []int{a}, done
	}

	t.Fatal("the command did not start")

	return nil, nil
}

func requireDead(t *testing.T, pids []int) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)

	for _, pid := range pids {
		for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			if time.Now().After(deadline) {
				t.Fatalf("pid %d outlived its command", pid)
			}

			time.Sleep(10 * time.Millisecond)
		}
	}
}

const (
	childAndGrandchild = `sleep 60 & echo "$$ $!" > "$0.tmp"; mv "$0.tmp" "$0"; wait`
	deafToInterrupt    = `trap '' INT; ` + childAndGrandchild
)

func TestRunHeldOwnGroup(t *testing.T) {
	t.Parallel()

	h := NewHost()
	defer h.HoldGroups()()

	held := With(t.Context(), h)

	for name, script := range map[string]string{"plain": childAndGrandchild, "deaf to SIGINT": deafToInterrupt} {
		ctx, cancel := context.WithCancel(held)
		pids, returned := heldChild(ctx, t, script)

		if pgid, err := syscall.Getpgid(pids[0]); err != nil || pgid != pids[0] || pgid == syscall.Getpgrp() {
			t.Errorf("%s: pgid = %d, %v, want its own group %d", name, pgid, err, pids[0])
		}

		cancel()

		if err := <-returned; err == nil || errors.Is(err, ErrStopped) {
			t.Errorf("%s: a cancelled command returned %v", name, err)
		}

		requireDead(t, pids)

		pids, returned = heldChild(held, t, script)
		resume := h.EndHeld()

		if err := <-returned; !errors.Is(err, ErrStopped) {
			t.Errorf("%s: an ended command returned %v, want ErrStopped", name, err)
		}

		requireDead(t, pids)

		quick := func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "true") }
		if err := RunHeld(held, quick); !errors.Is(err, ErrStopped) {
			t.Errorf("%s: a run while stopped = %v, want ErrStopped", name, err)
		}

		resume()

		if err := RunHeld(held, quick); err != nil {
			t.Errorf("%s: a run after resume = %v", name, err)
		}
	}
}

func TestRunHeldOffKeepsGroup(t *testing.T) {
	t.Parallel()

	h := NewHost()
	off := With(t.Context(), h)

	ctx, cancel := context.WithCancel(off)
	defer cancel()

	pids, returned := heldChild(ctx, t, `echo $$ > "$0.tmp"; mv "$0.tmp" "$0"; exec sleep 60`)

	if pgid, err := syscall.Getpgid(pids[0]); err != nil || pgid != syscall.Getpgrp() {
		t.Errorf("pgid = %d, %v, want the caller's %d", pgid, err, syscall.Getpgrp())
	}

	h.EndHeld()()

	if err := RunHeld(off, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "true") }); err != nil {
		t.Errorf("a run with holding off = %v", err)
	}

	if err := syscall.Kill(pids[0], 0); err != nil {
		t.Errorf("EndHeld ended an unheld command: %v", err)
	}

	cancel()

	if err := <-returned; err == nil {
		t.Error("a cancelled command returned no error")
	}
}
