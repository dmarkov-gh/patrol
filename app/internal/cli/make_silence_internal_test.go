package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/dockercli"
	"patrol/internal/proc"
	"patrol/internal/testkit"
)

// fakeMakeRuntime lists c1 (n1) and c2 (n2) for any run, recording the runs listed and the ids killed under dir.
type fakeMakeRuntime struct {
	dockercli.Runtime

	dir      string
	listFail bool
}

func (f fakeMakeRuntime) MakeListArgv(run string) []string {
	if f.listFail {
		return []string{"sh", "-c", "echo daemon down >&2; exit 1"}
	}

	return []string{"sh", "-c", `echo "$1" >> "$0"; printf 'c1 n1\nc2 n2\n'`, filepath.Join(f.dir, "listed"), run}
}

func (fakeMakeRuntime) TopArgv(id string) []string {
	return []string{"sh", "-c", `printf 'PID CMD\n7 go get %s https://bob:hunter2@proxy.test/m\n8 env DB_PASSWORD="pw one" client_secret=s3cr3t git://tok123@host.test/x\n' "$0"`, id}
}

func (f fakeMakeRuntime) KillArgv(id string) []string {
	return []string{"sh", "-c", `echo "$1" >> "$0"`, filepath.Join(f.dir, "killed"), id}
}

const silentScript = `echo first; echo 'fetch https://bob:hunter2@host.test/r'; ` +
	`sh -c 'sleep 3600; :' child-proc API_TOKEN=abc123 & wait`

func TestMakeSilenceStops(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	q := makeQuiet{target: "deps-update", run: "copy-1", limit: 10 * time.Second, stopWait: time.Hour,
		rt: fakeMakeRuntime{dir: dir}}

	// A sandbox may refuse the setuid ps.
	psUsable := exec.CommandContext(t.Context(), "ps", "-p", strconv.Itoa(os.Getpid())).Run() == nil

	act := &makeActivity{last: time.Now()}
	out := &activityWriter{io.Discard, act}
	started, exited := make(chan int, 1), make(chan struct{})

	var runErr error

	go func() {
		defer close(exited)

		runErr = proc.AttachedWatched(t.Context(), out, out, nil, func(pid int) { started <- pid },
			"sh", "-c", silentScript)
	}()

	var pid int

	select {
	case pid = <-started:
	case <-exited:
		t.Fatalf("the run did not start: %v", runErr)
	}

	testkit.Eventually(t, "the run prints its last line and starts its child", func() bool {
		if !strings.HasPrefix(act.lastLine(), "fetch ") {
			return false
		}

		if !psUsable {
			return true
		}

		lines, err := proc.CommandLines(t.Context(), proc.Descendants(pid))

		return err == nil && slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "child-proc") })
	})

	act.mu.Lock()
	act.last = act.last.Add(-q.limit)
	act.mu.Unlock()

	silent := make(chan error, 1)
	q.watch(t.Context(), pid, act, nil, silent)

	err := <-silent
	if !errors.Is(err, errMakeSilent) {
		t.Fatalf("err = %v", err)
	}

	testkit.Await(t, "the killed run returns", exited)

	wants := []string{
		"deps-update", "10s", "last output line: fetch https://***@host.test/r",
		"7 go get c1 https://***@proxy.test/m", "7 go get c2",
		"8 env DB_PASSWORD=*** client_secret=*** git://***@host.test/x",
	}
	if psUsable {
		wants = append(wants, "child-proc API_TOKEN=***")
	}

	msg := err.Error()
	for _, want := range wants {
		if !strings.Contains(msg, want) {
			t.Errorf("%q lacks %q", msg, want)
		}
	}

	for _, secret := range []string{"hunter2", "abc123", "pw one", "s3cr3t", "tok123"} {
		if strings.Contains(msg, secret) {
			t.Errorf("%q holds %q", msg, secret)
		}
	}

	wantRecorded(t, dir, "listed", "copy-1", "copy-1")
	wantRecorded(t, dir, "killed", "c1", "c2")
}

func wantRecorded(t *testing.T, dir, name string, want ...string) {
	t.Helper()

	data, _ := os.ReadFile(filepath.Join(dir, name))
	if got := strings.Fields(string(data)); !slices.Equal(got, want) {
		t.Errorf("%s %v, want %v", name, got, want)
	}
}

func TestMakeKillsLeftContainers(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		script string
		cancel bool
	}{
		"success":   {script: "true"},
		"failure":   {script: "exit 3"},
		"cancelled": {script: "echo up; sleep 3600; :", cancel: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			q := makeQuiet{target: "t", run: "copy-1", limit: time.Hour, stopWait: time.Hour, rt: fakeMakeRuntime{dir: dir}}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var out bytes.Buffer

			stdout := writerFunc(func(p []byte) (int, error) {
				if c.cancel {
					cancel()
				}

				return len(p), nil
			})

			err := q.attached(ctx, stdout, &out, nil, []string{"sh", "-c", c.script})
			if (err != nil) != (c.script != "true") {
				t.Errorf("err = %v", err)
			}

			wantRecorded(t, dir, "listed", "copy-1")
			wantRecorded(t, dir, "killed", "c1", "c2")

			for _, want := range []string{"n1", "n2"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("%q lacks %q", out.String(), want)
				}
			}
		})
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestMakeSilenceListFails(t *testing.T) {
	t.Parallel()

	q := makeQuiet{target: "t", limit: time.Second, stopWait: time.Hour, rt: fakeMakeRuntime{listFail: true}}

	var out bytes.Buffer

	err := q.attached(t.Context(), &out, &out, nil, []string{"sh", "-c", "sleep 3600; :"})

	if !errors.Is(err, errMakeSilent) || !strings.Contains(err.Error(), "daemon down") {
		t.Fatalf("err = %v", err)
	}

	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		t.Error("the error wraps an ExitError")
	}
}

const chattyScript = "for i in 1 2 3 4 5 6 7 8 9 10; do echo tick $i; sleep 0.3; done"

func TestMakeSilenceResetsOnOutput(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		q := makeQuiet{target: "t", limit: 2 * time.Second}
		act := &makeActivity{last: time.Now()}
		out := &activityWriter{io.Discard, act}
		done, silent := make(chan struct{}), make(chan error, 1)

		var watch sync.WaitGroup

		// No process has this pid: a watch that fires kills nothing.
		watch.Go(func() { q.watch(t.Context(), math.MaxInt32, act, done, silent) })

		for range 10 {
			time.Sleep(q.limit / 4)

			if _, err := out.Write([]byte("tick\n")); err != nil {
				t.Fatal(err)
			}
		}

		close(done)
		watch.Wait()

		if len(silent) > 0 {
			t.Errorf("a run printing under the limit was stopped: %v", <-silent)
		}
	})

	q := makeQuiet{target: "t", limit: time.Hour}

	var stdout, stderr bytes.Buffer

	if err := q.attached(t.Context(), &stdout, &stderr, nil, []string{"sh", "-c", chattyScript}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(stdout.String(), "tick 10") {
		t.Errorf("stdout = %q", stdout.String())
	}

	if _, err := runLogged(t.Context(), &q, t.TempDir(), nil, []string{"sh", "-c", chattyScript}); err != nil {
		t.Fatal(err)
	}

	if err := q.attached(t.Context(), &stdout, &stderr, nil, []string{"sh", "-c", "sleep 10 & echo ok"}); err != nil {
		t.Errorf("a background child holding the pipe: %v", err)
	}
}

func TestMakeLongTimeout(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	q := makeQuiet{target: "docker-build", run: "copy-1", limit: time.Hour, stopWait: time.Hour, rt: fakeMakeRuntime{dir: dir},
		long: &longRun{until: time.Now().Add(500 * time.Millisecond), limit: 3 * time.Hour}}

	var out bytes.Buffer

	err := q.attached(t.Context(), &out, &out, nil, []string{"sh", "-c", chattyScript + "; sleep 3600"})

	if !errors.Is(err, errMakeTimeout) {
		t.Fatalf("err = %v", err)
	}

	if want := "make docker-build: stopped at its limit 3h0m0s (config tasks.make.long.docker-build)"; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("%q, want it to start with %q", err, want)
	}

	wantRecorded(t, dir, "killed", "c1", "c2")
}

func TestMakeLongHalt(t *testing.T) {
	t.Parallel()

	dir, makeDir := t.TempDir(), t.TempDir()
	state, copyDir := filepath.Join(makeDir, "long-k"), filepath.Join(makeDir, "copy")

	for _, d := range []string{state, copyDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}

		past := time.Now().Add(-12 * time.Hour)
		if err := os.Chtimes(d, past, past); err != nil {
			t.Fatal(err)
		}
	}

	checks := 0

	lr := &longRun{until: time.Now().Add(time.Hour), limit: time.Hour, beat: func() { touch(state) }, every: 50 * time.Millisecond,
		halt: func() string {
			checks++
			if checks > 1 {
				return "item #7 is stopped"
			}

			return ""
		}}
	q := makeQuiet{target: "docker-build", run: "copy-1", limit: time.Hour, stopWait: time.Hour, rt: fakeMakeRuntime{dir: dir},
		long: lr.withCopy(copyDir)}

	var out bytes.Buffer

	err := q.attached(t.Context(), &out, &out, nil, []string{"sh", "-c", "sleep 3600; :"})

	if !errors.Is(err, errMakeHalted) || !strings.HasPrefix(err.Error(), "make docker-build: stopped: item #7 is stopped") {
		t.Fatalf("err = %v", err)
	}

	wantRecorded(t, dir, "killed", "c1", "c2")

	devkube.SweepCopies(makeDir, 6*time.Hour, io.Discard)

	for _, d := range []string{state, copyDir} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("the sweep removed %s: %v", d, err)
		}
	}
}

func TestShimEnvNoPrompt(t *testing.T) {
	t.Parallel()

	env := shimEnv(t.Context(), t.TempDir(), t.TempDir())
	if !slices.Contains(env, "GIT_TERMINAL_PROMPT=0") {
		t.Errorf("env = %v", env)
	}
}
