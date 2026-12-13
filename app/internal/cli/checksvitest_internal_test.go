package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/vitestcmp"
)

func TestChecksVitestDetached(t *testing.T) {
	t.Parallel()

	a, lane := profileRepo(t)
	root := a.Paths.Root
	f := newFakeLong(t, 100*time.Millisecond)
	items := &stoppedItems{}
	release := make(chan error)

	var cancelled atomic.Bool

	f.lb.start = func(key string) error {
		f.starts.Add(1)

		dir := devkube.LongBuildDir(f.lb.dir, key)
		ready := make(chan struct{})

		f.builds.Go(func() {
			var text bytes.Buffer

			_ = runLongBuild(t.Context(), dir, func(b *devkube.LongBuild, lr *longRun) error {
				lr.logged(filepath.Join(dir, "out"))
				lr.every = 10 * time.Millisecond

				close(ready)

				return vitestJob(t.Context(), b, lr, items, &text,
					func(ctx context.Context, o *vitestcmp.Options, w io.Writer) error {
						_, _ = fmt.Fprintf(w, "times of %s in %q\n", o.Files[0], o.Lane)

						select {
						case err := <-release:
							return err
						case <-ctx.Done():
							cancelled.Store(true)

							return ctx.Err()
						}
					})
			}, text.String)
		})

		<-ready

		return nil
	}

	const coder, lead = "item:5:coder:1", "item:5:lead:3"

	call := func(sess, dir string) error {
		t.Helper()

		return vitestLong(t.Context(), f.lb, sess, dir, root, &vitestcmp.Options{Files: []string{"src/a.test.ts"}, Runs: 1})
	}

	for _, c := range []struct {
		sess, lane string
		result     error
		code       int
	}{{coder, lane, nil, 0}, {coder, lane, vitestcmp.ErrFailed, 1}, {lead, "", nil, 0}} {
		err := call(c.sess, c.lane)
		wantExit(t, err, exitMakeRunning)

		for _, want := range []string{"checks vitest", string(filepath.Separator) + "out", "run the same command again"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q lacks %q", err, want)
			}
		}

		// several beats pass within the call's wait
		wantExit(t, call(c.sess, c.lane), exitMakeRunning)

		if _, running := devkube.LongBuildWait(f.lb.dir, c.sess, time.Now()); !running || cancelled.Load() {
			t.Errorf("%s: running %v, cancelled %v", c.sess, running, cancelled.Load())
		}

		release <- c.result

		f.builds.Wait()
		f.out.Reset()
		wantExit(t, call(c.sess, c.lane), c.code)

		if want := fmt.Sprintf("times of src/a.test.ts in %q", c.lane); !strings.Contains(f.out.String(), want) {
			t.Errorf("printed %q, want %q", f.out, want)
		}
	}

	if n := f.starts.Load(); n != 3 {
		t.Errorf("%d runs, want 3", n)
	}

	wantExit(t, call(lead, ""), exitMakeRunning)
	items.stopped.Store(true)
	f.builds.Wait()

	if !cancelled.Load() {
		t.Error("a stopped item left the run going")
	}

	err := call(lead, "")
	wantExit(t, err, 2)

	if !strings.Contains(err.Error(), errMakeHalted.Error()) || !strings.Contains(err.Error(), "#5") {
		t.Errorf("err = %v", err)
	}

	other := t.TempDir()
	profileGit(t, other, "init", "-q", "-b", "main")
	profileWrite(t, filepath.Join(lane, ".git"), "gitdir: "+filepath.Join(other, ".git")+"\n")

	if err = call(coder, lane); !errors.Is(err, proc.ErrCommonDir) {
		t.Errorf("foreign git dir: got %v, want ErrCommonDir", err)
	}

	if n := f.starts.Load(); n != 4 {
		t.Errorf("%d runs, want 4", n)
	}
}

func TestChecksVitestSession(t *testing.T) { //nolint:paralleltest // sets the session env
	a := stewardApp(t, "")

	file := func(n *tracker.NewItem) int64 {
		t.Helper()

		id, err := a.Tracker.File(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}
	issue := file(&tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "an issue"})
	bare := file(&tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "no worktree"})
	review := file(&tracker.NewItem{Kind: tracker.KindReview, Origin: tracker.OriginArea + tracker.RoleInspector,
		Title: "a review", Repo: "r"})
	lane := issueflow.LaneDir(a.Paths.Work, issue)

	for _, dir := range []string{lane, issueflow.LaneDir(a.Paths.Work, review)} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	name := func(id int64, role string) string { return tracker.StepSession(id, role, 1) }
	part := tracker.StepSession(issue, tracker.RoleReviewer, 2)

	putSessions(t, a.Sessions,
		session.Session{Name: name(issue, "coder"), Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: part, Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: lane, State: session.StateRunning})

	for who, want := range map[string]string{
		name(issue, "lead"): "", name(bare, "lead"): "", name(issue, "coder"): lane, name(issue, "reviewer"): lane,
	} {
		t.Setenv(session.Env, who)

		if got, err := vitestStepDir(t.Context(), a); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", who, got, err, want)
		}
	}

	for _, refused := range []string{
		name(bare, "coder"), name(bare, "reviewer"), part, name(review, "reviewer"), name(review, "lead"),
		name(issue, "architect"), name(999, "lead"), "ask:lead:1", "chat-a", "",
	} {
		t.Setenv(session.Env, refused)

		if _, err := vitestStepDir(t.Context(), a); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", refused, err)
		}
	}
}
