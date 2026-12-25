package sock_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/sock"
	"patrol/internal/tasktracker/trackertest"
)

func TestServeCancelsWhenCallerLeaves(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		n := trackertest.New()
		w := sock.Wire{Listen: n.Listen, Dial: n.Dial}

		ended := make(chan error, 1)
		handle := func(ctx context.Context, line []byte) []byte {
			if string(line) == "quick\n" {
				return []byte("done")
			}

			<-ctx.Done()

			ended <- ctx.Err()

			return nil
		}

		go func() {
			if err := w.Serve(t.Context(), "s", sock.Options{Name: "test", Timeout: time.Hour}, handle); err != nil {
				t.Errorf("Serve: %v", err)
			}
		}()

		synctest.Wait()

		if got, err := w.Ask(t.Context(), "s", []byte("quick")); err != nil || string(got) != "done\n" {
			t.Fatalf("Ask = %q, %v", got, err)
		}

		ctx, leave := context.WithTimeout(t.Context(), time.Second)
		defer leave()

		start := time.Now()

		if _, err := w.Ask(ctx, "s", []byte("slow")); err == nil {
			t.Error("the caller that left got a reply")
		}

		if err := <-ended; !errors.Is(err, context.Canceled) || time.Since(start) > time.Minute {
			t.Errorf("the request ended with %v after %s, want it cancelled as the caller left", err, time.Since(start))
		}
	})
}
