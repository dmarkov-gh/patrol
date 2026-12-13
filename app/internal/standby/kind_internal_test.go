package standby

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var errFake = errors.New("fake failure")

// fakeExec answers each argv through fn and records it as one joined line.
type fakeExec struct {
	mu    sync.Mutex
	calls []string
	fn    func(argv []string) ([]byte, error)
}

func (f *fakeExec) exec(_ context.Context, argv []string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(argv, " "))
	f.mu.Unlock()

	return f.fn(argv)
}

func (f *fakeExec) ran(prefix string) bool {
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

const (
	psPrefix   = "docker ps -a --filter label=io.x-k8s.kind.cluster=dev"
	exited     = "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\texited\n"
	runningAll = "dev-worker\tworker\trunning\ndev-control-plane\tcontrol-plane\trunning\n"
)

func kindUnits(f *fakeExec) *Units { return &Units{Config: DefaultConfig(), Exec: f.exec} }

func nodesFn(nodes string, fail map[string]bool) func([]string) ([]byte, error) {
	return func(argv []string) ([]byte, error) {
		line := strings.Join(argv, " ")
		if fail[line] {
			return nil, errFake
		}

		if strings.HasPrefix(line, psPrefix) {
			return []byte(nodes), nil
		}

		return nil, nil
	}
}

func TestStartStopKindOrder(t *testing.T) {
	t.Parallel()

	f := &fakeExec{fn: nodesFn(exited, nil)}

	if err := kindUnits(f).StartKind(t.Context(), "dev"); err != nil {
		t.Fatal(err)
	}

	if len(f.calls) != 3 || !strings.HasPrefix(f.calls[0], psPrefix) || f.calls[1] != "docker start dev-control-plane" ||
		f.calls[2] != "docker start dev-worker" {
		t.Errorf("calls %q, want the node list, control-plane, then worker", f.calls)
	}

	f = &fakeExec{fn: nodesFn(runningAll, nil)}

	if err := kindUnits(f).StopKind(t.Context(), "dev"); err != nil {
		t.Fatal(err)
	}

	want := []string{"docker stop dev-worker", "docker stop dev-control-plane"}
	if len(f.calls) != 3 || !slices.Equal(f.calls[1:], want) {
		t.Errorf("calls %q, want the worker stopped before the control-plane", f.calls)
	}
}

func TestStartStopKindNoCluster(t *testing.T) {
	t.Parallel()

	for _, move := range []func(*Units) error{
		func(u *Units) error { return u.StartKind(t.Context(), "") },
		func(u *Units) error { return u.StopKind(t.Context(), "") },
	} {
		f := &fakeExec{fn: nodesFn(runningAll, nil)}
		if err := move(kindUnits(f)); !errors.Is(err, ErrNoCluster) || len(f.calls) > 0 {
			t.Errorf("an empty cluster: %v, calls %q", err, f.calls)
		}
	}
}

func TestKindStartFailure(t *testing.T) {
	t.Parallel()

	f := &fakeExec{fn: nodesFn(exited, map[string]bool{"docker start dev-control-plane": true})}

	err := kindUnits(f).StartKind(t.Context(), "dev")
	if !errors.Is(err, errFake) {
		t.Fatalf("start error %v, want the failed docker start", err)
	}

	if f.ran("docker start dev-worker") {
		t.Errorf("a failed docker start went on: %q", f.calls)
	}
}

func TestKindStartNoNode(t *testing.T) {
	t.Parallel()

	f := &fakeExec{fn: nodesFn("", nil)}

	if err := kindUnits(f).StartKind(t.Context(), "dev"); !errors.Is(err, ErrNoCluster) {
		t.Errorf("start with no node: %v", err)
	}
}

// vmPower runs vm start and stop, which flip up.
func vmPower(up *bool) (*Units, *Power) {
	f := &fakeExec{fn: func(argv []string) ([]byte, error) {
		*up = strings.Join(argv, " ") == "vm start"

		return nil, nil
	}}

	return kindUnits(f), &Power{Start: []string{"vm", "start"}, Stop: []string{"vm", "stop"}, StartWait: time.Second}
}

func TestApply(t *testing.T) {
	t.Parallel()

	up, polls := false, 0
	u, pw := vmPower(&up)
	settled := func(want bool) func(context.Context) bool {
		return func(context.Context) bool {
			polls++

			return up == want
		}
	}

	if err := u.Apply(t.Context(), pw, VerbStart, settled(true)); err != nil || !up || polls == 0 {
		t.Fatalf("start: %v, up %v after %d polls", err, up, polls)
	}

	if err := u.Apply(t.Context(), pw, VerbStop, settled(false)); err != nil || up {
		t.Fatalf("stop: %v, up %v", err, up)
	}

	pw.StartWait = 50 * time.Millisecond

	if err := u.Apply(t.Context(), pw, VerbStop, settled(true)); !errors.Is(err, ErrTimeout) {
		t.Errorf("never settled: %v, want a timeout", err)
	}
}

func TestApplyRefusals(t *testing.T) {
	t.Parallel()

	f := &fakeExec{fn: func([]string) ([]byte, error) { return nil, errFake }}
	pw := &Power{Start: []string{"vm", "start"}, Stop: []string{"vm", "stop"}, StartWait: time.Second}

	if err := kindUnits(f).Apply(t.Context(), pw, VerbStart, nil); !errors.Is(err, errFake) {
		t.Errorf("failed start: %v", err)
	}

	if err := kindUnits(f).Apply(t.Context(), pw, "restart", nil); !errors.Is(err, ErrConfig) {
		t.Errorf("an unknown verb: %v", err)
	}

	for _, pw := range []*Power{{}, {Cluster: "dev", StartWait: time.Second}} {
		if err := kindUnits(f).Apply(t.Context(), pw, VerbStart, nil); !errors.Is(err, ErrUnmanaged) || len(f.calls) > 1 {
			t.Errorf("an unmanaged power %+v: %v, calls %q", pw, err, f.calls)
		}
	}
}

func TestLines(t *testing.T) {
	t.Parallel()

	f := &fakeExec{fn: func([]string) ([]byte, error) { return []byte("abc\n\ndef\n"), nil }}

	if n, err := kindUnits(f).Lines(t.Context(), []string{"docker", "ps", "-q"}); err != nil || n != 2 {
		t.Errorf("lines %d, %v, want 2", n, err)
	}

	f.fn = func([]string) ([]byte, error) { return nil, errFake }

	if _, err := kindUnits(f).Lines(t.Context(), []string{"docker", "ps", "-q"}); err == nil {
		t.Error("a failed command is no error")
	}
}

func TestKindNodeCounts(t *testing.T) {
	t.Parallel()

	partial := "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\trunning\n"
	f := &fakeExec{fn: nodesFn(partial, nil)}

	if up, all, err := kindUnits(f).NodeCounts(t.Context(), "dev"); err != nil || up != 1 || all != 2 {
		t.Errorf("node counts %d of %d, %v, want 1 of 2", up, all, err)
	}

	f = &fakeExec{fn: func([]string) ([]byte, error) { return nil, errFake }}

	if _, _, err := kindUnits(f).NodeCounts(t.Context(), "dev"); err == nil {
		t.Error("a failed docker ps is no error")
	}
}

func TestProbeWaitFromConfig(t *testing.T) {
	t.Parallel()

	blocked := func(ctx context.Context, _ []string) ([]byte, error) {
		<-ctx.Done()

		return nil, ctx.Err()
	}

	u := &Units{Config: &Config{ProbeWait: 20 * time.Millisecond}, Exec: blocked}

	start := time.Now()

	if _, err := u.Lines(t.Context(), []string{"docker", "ps", "-q"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Lines err = %v, want a deadline", err)
	}

	if time.Since(start) > 5*time.Second {
		t.Error("the probe ran past probe_wait")
	}

	if got := (&Units{}).probeWait(); got != defaultProbeWait {
		t.Errorf("unset probeWait = %s, want %s", got, defaultProbeWait)
	}
}

func TestDefaultConfigProbeWait(t *testing.T) {
	t.Parallel()

	if got := DefaultConfig().ProbeWait; got != 20*time.Second {
		t.Errorf("default ProbeWait = %s", got)
	}
}
