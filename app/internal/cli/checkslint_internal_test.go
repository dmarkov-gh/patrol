package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/devkube"
)

func TestChecksLintDetached(t *testing.T) {
	t.Parallel()

	_, lane := profileRepo(t)
	f := newFakeLong(t, 100*time.Millisecond)
	release := make(chan error)

	f.lb.start = func(key string) error {
		f.starts.Add(1)

		dir := devkube.LongBuildDir(f.lb.dir, key)
		ready := make(chan struct{})

		f.builds.Go(func() {
			var text bytes.Buffer

			_ = runLongBuild(t.Context(), dir, func(b *devkube.LongBuild, lr *longRun) error {
				lr.logged(filepath.Join(dir, "out"))
				close(ready)

				return lintJob(t.Context(), b, lr, &stoppedItems{}, &text,
					func(_ context.Context, w string, pkgs []string, out io.Writer) error {
						_, _ = fmt.Fprintf(out, "lint of %q in %s\n", pkgs, w)

						return <-release
					})
			}, text.String)
		})

		<-ready

		return nil
	}

	const coder = "item:5:coder:1"

	pkgs := []string{"./internal/cli", "./internal/proc/..."}
	call := func() error {
		t.Helper()

		return lintLong(t.Context(), f.lb, coder, lane, pkgs)
	}

	for _, c := range []struct {
		result error
		code   int
	}{{nil, 0}, {errLintFailed, 1}} {
		err := call()
		wantExit(t, err, exitMakeRunning)

		for _, want := range []string{"checks lint", string(filepath.Separator) + "out", "run the same command again"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q lacks %q", err, want)
			}
		}

		wantExit(t, call(), exitMakeRunning)

		if wait, running := devkube.LongBuildWait(f.lb.dir, coder, time.Now()); !running || wait <= 0 {
			t.Errorf("wait %s, running %v", wait, running)
		}

		release <- c.result

		f.builds.Wait()
		f.out.Reset()
		wantExit(t, call(), c.code)

		if want := fmt.Sprintf("lint of %q in %s", pkgs, lane); !strings.Contains(f.out.String(), want) {
			t.Errorf("printed %q, want %q", f.out, want)
		}
	}

	if n := f.starts.Load(); n != 2 {
		t.Errorf("%d runs, want 2", n)
	}

	for _, bad := range []string{
		"-C", "--eval=x", "./a;b", "./$(shell id)", "./a b", "internal/cli", "./../x", "/abs",
	} {
		// a nil Ctx: a bad package is refused before anything of it is read
		if err := (&ChecksLint{Packages: []string{"./internal/cli", bad}}).Run(nil); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", bad, err)
		}
	}
}
