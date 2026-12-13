package testkit_test

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/testkit"
)

// fakeT records Fatalf and stops its goroutine like a real one.
type fakeT struct {
	testing.TB

	deadline time.Time
	msg      atomic.Value
}

func (f *fakeT) Helper()                     {}
func (f *fakeT) Deadline() (time.Time, bool) { return f.deadline, true }
func (f *fakeT) Fatalf(format string, a ...any) {
	f.msg.Store(fmt.Sprintf(format, a...))
	runtime.Goexit()
}

func TestEventually(t *testing.T) {
	t.Parallel()

	var n atomic.Int32

	testkit.Eventually(t, "the third poll", func() bool { return n.Add(1) >= 3 })

	if n.Load() != 3 {
		t.Fatalf("polls = %d, want 3", n.Load())
	}

	deadline := time.Now().Add(1500 * time.Millisecond)
	f := &fakeT{TB: t, deadline: deadline}
	done := make(chan struct{})

	go func() {
		defer close(done)

		testkit.Eventually(f, "never true", func() bool { return false })
	}()

	<-done

	if time.Now().After(deadline) {
		t.Error("failed after the deadline")
	}

	if msg, _ := f.msg.Load().(string); msg != "never: never true" {
		t.Errorf("message = %q", msg)
	}
}

func TestFakeBin(t *testing.T) {
	t.Parallel()

	path := os.Getenv("PATH")
	ctx := testkit.FakeBin(t.Context(), t, "fakeone", "#!/bin/sh\necho one\n")
	ctx = testkit.FakeBin(ctx, t, "faketwo", "#!/bin/sh\necho two\n")

	for name, want := range map[string]string{"fakeone": "one", "faketwo": "two"} {
		out, err := proc.Output(ctx, name)
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("Output(%s) = %q, %v; want %q", name, out, err, want)
		}

		out, err = proc.Output(ctx, "sh", "-c", name)
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("sh -c %s = %q, %v; want %q", name, out, err, want)
		}
	}

	if got := os.Getenv("PATH"); got != path {
		t.Errorf("PATH = %q, want it unchanged", got)
	}

	if got := proc.Binary(t.Context(), "fakeone"); got != "fakeone" {
		t.Errorf("Binary without a fake = %q, want the bare name", got)
	}
}

func TestBound(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		want      time.Duration
	}{
		{"unset", "", time.Second},
		{"set", "3", 3 * time.Second},
		{"garbage", "x", time.Second},
		{"zero", "0", time.Second},
		{"negative", "-2", time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATROL_TEST_SLACK", tc.env)

			if got := testkit.Bound(time.Second); got != tc.want {
				t.Errorf("Bound = %v, want %v", got, tc.want)
			}
		})
	}
}
