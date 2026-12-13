package cmux

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

// reports is a Client with a reporter and what it has been told so far, as methods.
func reports(t *testing.T) (c *Client, got func() []string) {
	t.Helper()

	var (
		mu     sync.Mutex
		called []string
	)

	c = new(Client)
	c.OnFailure(func(method string, err error) {
		if err == nil {
			t.Error("reported a nil error")
		}

		mu.Lock()
		defer mu.Unlock()

		called = append(called, method)
	})

	return c, func() []string {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(called)
	}
}

func endEvents(t *testing.T, end func(c *Client, cancel context.CancelFunc)) error {
	t.Helper()

	// The event's name is the shell's pid, its workspace the child's.
	fake, _ := fakeCmux(t, `sleep 60 &
printf '{"type":"event","name":"%s","workspace_id":"%s"}\n' $$ $!
wait`)

	c := new(Client)

	ctx, cancel := context.WithCancel(With(fake, c))
	defer cancel()

	started := make(chan [2]string, 1)
	returned := make(chan error, 1)

	go func() {
		returned <- Events(ctx, nil, func(shell, child string) { started <- [2]string{shell, child} })
	}()

	var got [2]string

	select {
	case got = <-started:
	case err := <-returned:
		t.Fatalf("Events ended early: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
	}

	shell, child := atoi(t, got[0]), atoi(t, got[1])

	if pgid, err := syscall.Getpgid(shell); err != nil || pgid != shell || pgid == syscall.Getpgrp() {
		t.Errorf("pgid of cmux events = %d, %v, want its own group %d", pgid, err, shell)
	}

	end(c, cancel)

	var err error

	select {
	case err = <-returned:
	case <-time.After(10 * time.Second):
		t.Fatal("Events did not end")
	}

	requireDead(t, shell)
	requireDead(t, child)

	return err
}

func atoi(t *testing.T, s string) int {
	t.Helper()

	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func requireDead(t *testing.T, pid int) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d outlived its stream", pid)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestEventsOwnGroup(t *testing.T) {
	t.Parallel()

	if err := endEvents(t, func(_ *Client, cancel context.CancelFunc) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Errorf("Events after cancel = %v, want context.Canceled", err)
	}

	if err := endEvents(t, func(c *Client, _ context.CancelFunc) { c.EndStreams() }); err != nil {
		t.Errorf("Events after EndStreams = %v, want nil", err)
	}
}

func TestErrorReporterFailedCall(t *testing.T) {
	c, got := reports(t)

	fake, _ := fakeCmux(t, "echo boom >&2\nexit 1")
	ctx := With(fake, c)

	if err := Notify(ctx, "t", "", "b", ""); err == nil {
		t.Fatal("Notify did not fail")
	}

	if err := RPC(ctx, "workspace.list", map[string]any{}, nil); err == nil {
		t.Fatal("RPC did not fail")
	}

	t.Setenv("CMUX_SOCKET_PATH", filepath.Join(t.TempDir(), "none.sock"))

	if err := call(ctx, "workspace.action", nil); err == nil {
		t.Fatal("call did not fail")
	}

	if want := []string{"notify", "workspace.list", "workspace.action"}; !slices.Equal(got(), want) {
		t.Errorf("reported %v, want %v", got(), want)
	}
}

func TestSetDescriptionTimeoutNotReported(t *testing.T) {
	c, got := reports(t)

	// macOS caps a socket path at 104 bytes, which t.TempDir can pass.
	dir, err := os.MkdirTemp("", "cm") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	socket := filepath.Join(dir, "s")

	var lc net.ListenConfig

	listener, err := lc.Listen(t.Context(), "unix", socket)
	if errors.Is(err, os.ErrPermission) {
		t.Skip("the sandbox forbids binding a unix socket:", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	accepted := make(chan net.Conn, 1)

	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}

		close(accepted)
	}()

	t.Cleanup(func() {
		_ = listener.Close()

		for conn := range accepted {
			_ = conn.Close()
		}
	})

	t.Setenv("CMUX_SOCKET_PATH", socket)
	t.Setenv("CMUX_WORKSPACE_ID", "ws")

	short := DefaultLimits()
	short.SocketTimeout = 50 * time.Millisecond

	c.SetLimits(short)

	if err := SetDescription(With(t.Context(), c), "d"); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("SetDescription = %v, want os.ErrDeadlineExceeded", err)
	}

	if reported := got(); len(reported) != 0 {
		t.Errorf("reported %v, want none", reported)
	}
}

func TestErrorReporterSkipsNotFoundAndCancel(t *testing.T) {
	t.Parallel()

	c, got := reports(t)

	fake, _ := fakeCmux(t, "echo 'not_found: no such workspace' >&2\nexit 1")

	if err := Notify(With(fake, c), "t", "", "b", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Notify = %v, want ErrNotFound", err)
	}

	reportFailure(With(t.Context(), c), "workspace.action", notFoundError{os.ErrNotExist})

	failingFake, _ := fakeCmux(t, "exit 1")
	failing := With(failingFake, c)

	cancelled, cancel := context.WithCancel(failing)
	cancel()

	if err := Notify(cancelled, "t", "", "b", ""); err == nil {
		t.Fatal("Notify on a cancelled context did not fail")
	}

	expired, stop := context.WithDeadline(failing, time.Now().Add(-time.Second))
	defer stop()

	if err := Notify(expired, "t", "", "b", ""); err == nil {
		t.Fatal("Notify past its deadline did not fail")
	}

	if reported := got(); len(reported) != 0 {
		t.Errorf("reported %v, want none", reported)
	}
}

func TestHungUpMatches(t *testing.T) {
	t.Parallel()

	for body, hung := range map[string]bool{"kill -HUP $$": true, "exit 1": false} {
		fake, _ := fakeCmux(t, body)

		if err := Notify(fake, "t", "", "b", ""); err == nil || errors.Is(err, ErrHungUp) != hung {
			t.Errorf("Notify of a cmux that runs %q = %v, want ErrHungUp %t", body, err, hung)
		}
	}
}

func TestSetLimitsUsed(t *testing.T) {
	t.Parallel()

	if got := From(t.Context()).limits(); got != DefaultLimits() {
		t.Fatalf("limits %+v, want the defaults %+v", got, DefaultLimits())
	}

	c := new(Client)
	c.SetLimits(Limits{CLITimeout: time.Hour, SocketTimeout: time.Minute, EventsTimeout: time.Minute, Retries: 7})

	ctx, cancel := withDeadline(With(t.Context(), c))
	defer cancel()

	if d, ok := ctx.Deadline(); !ok || time.Until(d) < 50*time.Minute {
		t.Errorf("deadline %v, want about cli_timeout (1h) ahead", d)
	}

	if got := c.limits().Retries; got != 7 {
		t.Errorf("retries %d, want 7", got)
	}
}
