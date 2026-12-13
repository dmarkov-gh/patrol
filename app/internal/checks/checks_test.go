package checks_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/proc"
)

func load(t *testing.T, data string) *checks.Config {
	t.Helper()

	c, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte("checks: " + data + "\n")}, "checks", new(checks.Config))
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func TestBefore(t *testing.T) {
	t.Parallel()

	y := &config.YAML{Strict: true, Data: []byte(`checks:
  vpn: {type: cmd, run: [sh, -c, "echo no route; exit 1"], before: [task-start, poll], on_fail: stop}
  docker: {type: cmd, run: [sh, -c, "exit 1"], before: [task-start], on_fail: warn}
  ok: {type: cmd, run: ["true"], before: [devkube], on_fail: stop}
  net: {type: tcp, target: "127.0.0.1:1", timeout: 1s, before: [devkube], on_fail: warn}
  up: {type: cmd, run: ["false"], every: 1m}
`)}

	c, err := config.ReadOptional(y, "checks", new(checks.Config))
	if err != nil {
		t.Fatal(err)
	}

	warn, err := c.Before(t.Context(), checks.TaskStart)
	if !errors.Is(err, checks.ErrFailed) || err.Error() != "check failed before task-start: vpn: no route" ||
		len(warn) != 1 || warn[0] != "docker: exit status 1" {
		t.Errorf("task-start: %v, %v", warn, err)
	}

	if warn, err = c.Before(t.Context(), checks.Devkube); err != nil || len(warn) != 1 || !strings.HasPrefix(warn[0], "net: ") {
		t.Errorf("devkube: %v, %v", warn, err)
	}

	if got := c.Failed(t.Context(), ""); len(got) != 3 {
		t.Errorf("all: %+v", got)
	}
}

func TestCheckTimeout(t *testing.T) {
	t.Parallel()

	c := load(t, "{slow: {type: cmd, run: [sleep, '5'], before: [ship-push], on_fail: stop, timeout: 50ms}}")

	if _, err := c.Before(t.Context(), checks.ShipPush); err == nil || !strings.Contains(err.Error(), "slow") {
		t.Errorf("a check past its timeout: %v", err)
	}

	r := checks.NewRegistry(load(t, "{slow: {type: cmd, run: [sleep, '5'], every: 1m, timeout: 50ms}}"), "")

	got, err := r.Run(t.Context(), time.Unix(1000, 0), true)
	if err != nil || len(got) != 1 || got[0].State != checks.Down {
		t.Errorf("a timed out check is a result: %+v, %v", got, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := r.Run(ctx, time.Unix(2000, 0), true); err == nil {
		t.Error("a stopped ctx is an error")
	}
}

func waitFile(t *testing.T, file string) {
	t.Helper()

	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(file); err == nil {
			return
		}
	}

	t.Fatalf("%s did not appear", file)
}

func TestCmdCheckEndedByStopIsNoResult(t *testing.T) {
	t.Parallel()

	h := proc.NewHost()
	defer h.HoldGroups()()

	ctx := proc.With(t.Context(), h)

	dir := t.TempDir()
	slow, started := filepath.Join(dir, "slow"), filepath.Join(dir, "started")
	script := `if [ -e "$0" ]; then echo cut; : > "$1"; sleep 60; fi; echo fine`
	r := checks.NewRegistry(load(t, "{c: {type: cmd, run: [sh, -c, '"+script+"', '"+slow+"', '"+started+
		"'], every: 1m, timeout: 1m}}"), "")

	want, err := r.Run(ctx, time.Unix(1000, 0), true)
	if err != nil || len(want) != 1 || want[0].State != checks.Up {
		t.Fatalf("%+v, %v", want, err)
	}

	if err = os.WriteFile(slow, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	type run struct {
		got []checks.Status
		err error
	}

	returned := make(chan run, 1)

	go func() {
		got, rerr := r.Run(ctx, time.Unix(2000, 0), true)
		returned <- run{got, rerr}
	}()

	waitFile(t, started)

	resume := h.EndHeld()
	defer resume()

	ended := <-returned

	refused, rerr := r.Run(ctx, time.Unix(3000, 0), true)

	for name, res := range map[string]run{"ended": ended, "refused": {refused, rerr}} {
		if !errors.Is(res.err, proc.ErrStopped) || !slices.Equal(res.got, want) {
			t.Errorf("%s: %+v, %v; want %+v kept", name, res.got, res.err, want)
		}
	}
}

func TestConfigRefused(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{
		"{x: {type: cmd, run: [a], before: [lunch], on_fail: stop}}",
		"{x: {type: cmd, run: [a], before: [poll], on_fail: maybe}}",
		"{x: {type: cmd, run: [], before: [poll], on_fail: stop}}",
		"{x: {type: cmd, run: [a], before: [poll], on_fail: stop, timeout: -1s}}",
		"{x: {run: [a], before: [poll], on_fail: stop}}",
		"{x: {type: ftp, target: a:1, every: 1m}}",
		"{x: {type: tcp, every: 1m}}",
		"{x: {type: tcp, target: ':22', every: 1m}}",
		"{x: {type: http, every: 1m}}",
		"{x: {type: http, target: 'a.example', every: 1m}}",
		"{x: {type: cmd, every: 1m}}",
		"{x: {type: tcp, target: a:1}}",
		"{x: {type: tcp, target: a:1, before: [poll]}}",
		"{x: {type: tcp, target: a:1, every: 1m, hold: 1m}}",
		"{x: {type: tcp, target: a:1, every: 1m, status: 200}}",
		"{x: {type: jobs, hold: 5m, hold_max: 1m}}",
		"{x: {type: jobs, target: a:1}}",
	} {
		_, err := config.ReadOptional(&config.YAML{Data: []byte("checks: " + bad + "\n")}, "checks", new(checks.Config))
		if !errors.Is(err, checks.ErrConfig) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestPausesRefused(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"pauses: network", "name: x"} {
		y := &config.YAML{Strict: true, Data: []byte("checks: {x: {type: tcp, target: 'a:1', every: 1m, " + key + "}}\n")}

		if _, err := config.ReadOptional(y, "checks", new(checks.Config)); err == nil {
			t.Errorf("a check with %s loaded", key)
		}
	}
}

func TestMergedChecks(t *testing.T) {
	t.Parallel()

	builtin := checks.Config{
		"unlocked": {Type: checks.TypeCmd, Run: []string{"scripts/unlocked"}, Every: time.Minute},
		"net":      {Type: checks.TypeTCP, Target: "builtin:443", Every: 30 * time.Second, FailAfter: 3},
	}

	y := &config.YAML{Strict: true, Data: []byte("checks:\n  net: {type: tcp, target: 'site:22', every: 1m}\n  vpn: {type: jobs}\n")}

	c, err := config.ReadOptional(y, "checks", &builtin)
	if err != nil {
		t.Fatal(err)
	}

	if got := c.Names(); !slices.Equal(got, []string{"net", "unlocked", "vpn"}) {
		t.Errorf("names %v, want the built-ins and the site-only check, sorted", got)
	}

	if k := (*c)["net"]; k.Target != "site:22" || k.Every != time.Minute || k.FailAfter != 1 || k.Name != "net" {
		t.Errorf("the site row did not replace the built-in whole: %+v", k)
	}

	if k := (*c)["unlocked"]; k.Run[0] != "scripts/unlocked" || k.Name != "unlocked" {
		t.Errorf("a built-in the site left alone changed: %+v", k)
	}
}

func TestFit(t *testing.T) {
	t.Parallel()

	c := load(t, "{a: {type: tcp, target: 'h:22', every: 1m, timeout: 2s, attempts: 2}, b: {type: jobs}}")

	if err := c.Fit(5 * time.Second); err != nil {
		t.Errorf("4s under 5s: %v", err)
	}

	if err := c.Fit(4 * time.Second); !errors.Is(err, checks.ErrConfig) || !strings.Contains(err.Error(), "a:") {
		t.Errorf("4s is not under 4s: %v", err)
	}
}

// walk drives r through the sequence of a check with fail_after 2 and pass_after 2: flip(up) sets what the target answers.
func walk(t *testing.T, r *checks.Registry, flip func(up bool)) {
	t.Helper()

	at := func(i int) time.Time { return time.Unix(1000+int64(i)*60, 0) }
	n := 0

	step := func(up bool, want checks.State, sinceStep int) {
		t.Helper()

		flip(up)

		n++

		got, err := r.Run(t.Context(), at(n), true)
		if err != nil || len(got) != 1 || got[0].State != want || !got[0].Since.Equal(at(sinceStep)) || !got[0].At.Equal(at(n)) {
			t.Fatalf("step %d: %+v, %v; want %s since step %d", n, got, err, want, sinceStep)
		}
	}

	step(true, checks.Up, 1)    // the first result sets the state
	step(false, checks.Up, 1)   // one failure of two
	step(false, checks.Down, 3) // the second
	step(true, checks.Down, 3)  // one pass of two
	step(true, checks.Up, 5)    // the second
	step(false, checks.Up, 5)
	step(true, checks.Up, 5) // a pass resets the failures
	step(false, checks.Up, 5)
}

// TestHysteresisTCP runs alone: a parallel test's listener could take the port it frees.
func TestHysteresisTCP(t *testing.T) { //nolint:paralleltest // see above
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no local port in this sandbox: %v", err)
	}

	addr := l.Addr().String()
	open := true

	t.Cleanup(func() { _ = l.Close() })

	r := checks.NewRegistry(load(t, "{t: {type: tcp, target: '"+addr+"', every: 1m, timeout: 500ms, fail_after: 2, pass_after: 2}}"), "")

	walk(t, r, func(up bool) {
		switch {
		case open && !up:
			_ = l.Close()
			open = false
		case !open && up:
			nl, lerr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", addr)
			if lerr != nil {
				t.Fatalf("listen again: %v", lerr)
			}

			l, open = nl, true
		}
	})
}

func TestHysteresisHTTP(t *testing.T) {
	t.Parallel()

	var code atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(int(code.Load())) }))
	t.Cleanup(srv.Close)

	r := checks.NewRegistry(load(t, "{h: {type: http, target: '"+srv.URL+"', every: 1m, fail_after: 2, pass_after: 2}}"), "")

	walk(t, r, func(up bool) {
		code.Store(map[bool]int32{true: http.StatusNoContent, false: http.StatusBadGateway}[up])
	})
}

func TestHTTPStatus(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(srv.Close)

	r := checks.NewRegistry(load(t, "{any: {type: http, target: '"+srv.URL+"', every: 1m},"+
		"exact: {type: http, target: '"+srv.URL+"', every: 1m, status: 401}}"), "")

	got, err := r.Run(t.Context(), time.Unix(1000, 0), true)
	if err != nil || got[0].State != checks.Down || got[1].State != checks.Up {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestHysteresisCmd(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "up")
	r := checks.NewRegistry(load(t, "{c: {type: cmd, run: [test, -e, "+file+"], every: 1m, fail_after: 2, pass_after: 2}}"), "")

	walk(t, r, func(up bool) {
		if up {
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	})
}

func TestCmdErrorLeavesCounts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	script := filepath.Join(root, "probe")
	r := checks.NewRegistry(load(t, "{c: {type: cmd, run: [./probe], every: 1m, fail_after: 2}}"), root)

	// code is the script's exit code, "" no script; wantErr says the run is an error.
	for i, step := range []struct {
		code    string
		want    checks.State
		wantErr bool
	}{
		{"", checks.Unknown, true}, // a script that does not start
		{"0", checks.Up, false},    // the first result
		{"1", checks.Up, false},    // one failure of two
		{"", checks.Up, true},      // an error is not a failure
		{"1", checks.Down, false},  // the failure before the error still counts
	} {
		_ = os.Remove(script)

		if step.code != "" {
			if err := os.WriteFile(script, []byte("#!/bin/sh\nexit "+step.code+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}

		got, err := r.Run(t.Context(), time.Unix(1000+int64(i)*60, 0), true)
		if (err != nil) != step.wantErr || got[0].State != step.want {
			t.Fatalf("step %d: %+v, %v", i, got, err)
		}
	}
}

func TestFirstResultSetsState(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{bad: {type: cmd, run: ['false'], every: 1m, fail_after: 5}}"), "")

	if got := r.Statuses(); got[0].State != checks.Unknown {
		t.Fatalf("before a run: %+v", got)
	}

	now := time.Unix(1000, 0)

	got, err := r.Run(t.Context(), now, false)
	if err != nil || got[0].State != checks.Down || !got[0].Since.Equal(now) || got[0].Output != "exit status 1" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestRunDue(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{c: {type: cmd, run: ['true'], every: 1m}}"), "")
	now := time.Unix(1000, 0)

	if d := r.Next(now); d != time.Second {
		t.Errorf("never run: next %s", d)
	}

	if _, err := r.Run(t.Context(), now, false); err != nil {
		t.Fatal(err)
	}

	if d := r.Next(now.Add(20 * time.Second)); d != 40*time.Second {
		t.Errorf("next %s", d)
	}

	got, _ := r.Run(t.Context(), now.Add(20*time.Second), false)
	if !got[0].At.Equal(now) {
		t.Errorf("ran before it was due: %+v", got)
	}

	got, _ = r.Run(t.Context(), now.Add(time.Minute), false)
	if !got[0].At.Equal(now.Add(time.Minute)) {
		t.Errorf("did not run when due: %+v", got)
	}

	if d := checks.NewRegistry(load(t, "{j: {type: jobs}}"), "").Next(now); d != 0 {
		t.Errorf("nothing to run: next %s", d)
	}

	held := checks.NewRegistry(load(t, "{c: {type: cmd, run: ['true'], every: 1m},"+
		"j: {type: jobs, fail_after: 1, hold: 10s, hold_max: 1m}}"), "")
	if _, err := held.Run(t.Context(), now, false); err != nil {
		t.Fatal(err)
	}

	held.NoteJobs(now, false)

	if d := held.Next(now); d != 10*time.Second {
		t.Errorf("held jobs check: next %s, want its hold's end", d)
	}
}

func TestRunStale(t *testing.T) {
	t.Parallel()

	r := runOneRegistry(t)
	t0 := time.Unix(1000, 0)

	if _, err := r.Run(t.Context(), t0, true); err != nil {
		t.Fatal(err)
	}

	if ran, err := r.RunStale(t.Context(), t0.Add(30*time.Second), []string{"a", "b", "jobs"}); ran || err != nil {
		t.Fatalf("fresh checks ran: %v, %v", ran, err)
	}

	t1 := t0.Add(time.Minute)
	r.Rest(map[string]time.Time{"a": t0})

	if ran, err := r.RunStale(t.Context(), t1, []string{"a", "jobs"}); ran || err != nil {
		t.Fatalf("a resting check or a jobs check ran: %v, %v", ran, err)
	}

	r.Rest(nil)

	ran, err := r.RunStale(t.Context(), t1, []string{"b"})
	if got := r.Statuses(); !ran || err != nil || !got[0].At.Equal(t0) || !got[1].At.Equal(t1) {
		t.Errorf("stale b: ran %v, %v, %+v, want b alone run", ran, err, got)
	}
}

func jobsRegistry(t *testing.T) *checks.Registry {
	t.Helper()

	return checks.NewRegistry(load(t, "{j: {type: jobs, fail_after: 2, hold: 1m, hold_max: 3m}}"), "")
}

func TestValidateJobCheck(t *testing.T) {
	t.Parallel()

	load(t, "{x: {type: job}}")

	for _, bad := range []string{
		"{x: {type: job, target: a:1}}",
		"{x: {type: job, run: [a]}}",
		"{x: {type: job, every: 1m}}",
		"{x: {type: job, before: [poll], on_fail: stop}}",
	} {
		_, err := config.ReadOptional(&config.YAML{Data: []byte("checks: " + bad + "\n")}, "checks", new(checks.Config))
		if !errors.Is(err, checks.ErrConfig) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestUsageCheckRefuses(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{
		"{x: {type: usage}}",
		"{x: {type: usage, profile: work, target: a:1}}",
		"{x: {type: usage, profile: work, run: [a]}}",
		"{x: {type: usage, profile: work, every: 1m}}",
		"{x: {type: usage, profile: work, before: [poll], on_fail: stop}}",
		"{x: {type: usage, profile: work, threshold: 101}}",
		"{x: {type: tcp, target: a:1, every: 1m, profile: work}}",
		"{x: {type: tcp, target: a:1, every: 1m, threshold: 5}}",
	} {
		_, err := config.ReadOptional(&config.YAML{Data: []byte("checks: " + bad + "\n")}, "checks", new(checks.Config))
		if !errors.Is(err, checks.ErrConfig) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestUsageCheck(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{u: {type: usage, profile: work, threshold: 90}, l: {type: usage, profile: patrol}}"), "")
	now := time.Unix(1000, 0)

	if !r.Feed("u", false, "work five_hour 91%", now) {
		t.Fatal("no usage check u")
	}

	sts := r.Statuses()
	if len(sts) != 2 || sts[0].Name != "l" || sts[0].Target != "patrol rejected" || sts[0].State != checks.Unknown {
		t.Errorf("limit check: %+v", sts)
	}

	if got := sts[1]; got.State != checks.Down || got.Target != "work >=90%" || got.Profile != "work" || got.Output != "work five_hour 91%" {
		t.Errorf("fed usage check: %+v", got)
	}
}

func TestUsageCheckIsNotRun(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{u: {type: usage, profile: work, threshold: 90}}"), "")

	if err := r.RunOne(t.Context(), time.Unix(1000, 0), "u"); !errors.Is(err, checks.ErrNotRun) {
		t.Errorf("RunOne on a usage check: %v", err)
	}
}

func TestRegistryFeed(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{x: {type: job}, y: {type: jobs}}"), "")
	now := time.Unix(1000, 0)

	if !r.Feed("x", false, " rules 1 -> 2 \n", now) {
		t.Fatal("no job check x")
	}

	if got := r.Statuses()[0]; got.State != checks.Down || got.Output != "rules 1 -> 2" || !got.At.Equal(now) || !got.Since.Equal(now) {
		t.Errorf("fed down: %+v", got)
	}

	later := now.Add(time.Minute)
	r.Feed("x", true, "", later)

	if got := r.Statuses()[0]; got.State != checks.Up || got.Output != "" || !got.Since.Equal(later) {
		t.Errorf("fed up: %+v", got)
	}
}

func TestRegistryFeedRefuses(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{x: {type: job}, y: {type: jobs}}"), "")
	now := time.Unix(1000, 0)

	if r.Feed("nosuch", true, "", now) || r.Feed("y", true, "", now) {
		t.Error("fed a check that is no job check")
	}

	if err := r.RunOne(t.Context(), now, "x"); !errors.Is(err, checks.ErrNotRun) {
		t.Errorf("RunOne on a job check: %v", err)
	}

	var nilReg *checks.Registry
	if nilReg.Feed("x", true, "", now) {
		t.Error("a nil registry fed a check")
	}
}

func TestRegistryAttempts(t *testing.T) {
	t.Parallel()

	r := checks.NewRegistry(load(t, "{a: {type: cmd, run: ['true'], every: 1m}, x: {type: job},"+
		" j: {type: jobs, fail_after: 1, hold: 1m, hold_max: 1m}}"), "")
	now := time.Unix(1000, 0)

	if _, err := r.Run(t.Context(), now, false); err != nil {
		t.Fatal(err)
	}

	r.Feed("x", false, "broken", now)
	r.Feed("x", false, "still broken", now)
	r.NoteJobs(now, false)
	r.Tick(now.Add(time.Hour))

	want := []checks.Attempt{
		{Name: "a", State: checks.Up, At: now, OK: true, Changed: true},
		{Name: "x", Output: "broken", State: checks.Down, At: now, Changed: true},
		{Name: "x", Output: "still broken", State: checks.Down, At: now},
		{Name: "j", Output: "no answer", State: checks.Down, At: now, Changed: true},
		{Name: "j", Output: "hold ended", State: checks.Up, At: now.Add(time.Hour), OK: true, Changed: true},
	}

	if got := r.Attempts(); !slices.Equal(got, want) {
		t.Errorf("attempts:\n got %+v\nwant %+v", got, want)
	}

	if got := r.Attempts(); len(got) != 0 {
		t.Errorf("a second call: %+v", got)
	}

	const fed = 1005
	for i := range fed {
		r.Feed("x", true, "", now.Add(time.Duration(i)*time.Second))
	}

	if got := r.Attempts(); len(got) != 1000 || !got[0].At.Equal(now.Add((fed-1000)*time.Second)) {
		t.Errorf("queue bound: %d attempts, the oldest at %s", len(got), got[0].At)
	}
}

func TestJobsCheckHolds(t *testing.T) {
	t.Parallel()

	r := jobsRegistry(t)
	now := time.Unix(1000, 0)

	if hold, tripped := r.NoteJobs(now, false); tripped || r.Statuses()[0].State != checks.Unknown {
		t.Fatalf("held after one unanswered run: %s %v", hold, tripped)
	}

	if hold, tripped := r.NoteJobs(now, false); !tripped || hold != time.Minute || r.Statuses()[0].State != checks.Down {
		t.Fatalf("not held after fail_after: %s %v", hold, tripped)
	}

	if r.Tick(now.Add(30 * time.Second)) {
		t.Fatal("hold ended early")
	}
}

func TestJobsCheckDoubles(t *testing.T) {
	t.Parallel()

	r := jobsRegistry(t)
	now := time.Unix(1000, 0)
	r.NoteJobs(now, false)
	r.NoteJobs(now, false)

	for _, want := range []time.Duration{2 * time.Minute, 3 * time.Minute, 3 * time.Minute} {
		now = now.Add(time.Hour)

		if !r.Tick(now) || r.Statuses()[0].State != checks.Up {
			t.Fatalf("hold not lifted at %s", now)
		}

		if hold, tripped := r.NoteJobs(now, false); !tripped || hold != want || r.Statuses()[0].State != checks.Down {
			t.Fatalf("the run after a hold: %s %v, want %s", hold, tripped, want)
		}
	}
}

func TestJobsCheckAnswerResets(t *testing.T) {
	t.Parallel()

	r := jobsRegistry(t)
	now := time.Unix(1000, 0)
	r.NoteJobs(now, false)
	r.NoteJobs(now, false)
	r.Tick(now.Add(time.Hour))

	if _, tripped := r.NoteJobs(now, true); tripped || r.Statuses()[0].State != checks.Up {
		t.Fatal("an answer does not lift")
	}

	if hold, _ := r.NoteJobs(now, false); hold != 0 {
		t.Errorf("an answer did not reset the count: %s", hold)
	}

	if hold, tripped := r.NoteJobs(now, false); !tripped || hold != time.Minute {
		t.Errorf("an answer did not reset the hold: %s %v", hold, tripped)
	}
}

// runOneRegistry has two cmd checks, a and b, and a jobs check, in that order.
func runOneRegistry(t *testing.T) *checks.Registry {
	t.Helper()

	return checks.NewRegistry(load(t, "{a: {type: cmd, run: ['true'], every: 1m},"+
		"b: {type: cmd, run: ['true'], every: 1m}, jobs: {type: jobs}}"), "")
}

func TestRunOneRunsOnlyThatCheck(t *testing.T) {
	t.Parallel()

	r := runOneRegistry(t)
	t0 := time.Unix(1000, 0)

	if _, err := r.Run(t.Context(), t0, true); err != nil {
		t.Fatal(err)
	}

	t1 := t0.Add(20 * time.Second)

	if err := r.RunOne(t.Context(), t1, "b"); err != nil {
		t.Fatal(err)
	}

	if got := r.Statuses(); !got[0].At.Equal(t0) || !got[1].At.Equal(t1) {
		t.Fatalf("run one: %+v", got)
	}

	// b's last run moved to t1, so b is not due at t0+70s and a is.
	t2 := t0.Add(70 * time.Second)

	got, err := r.Run(t.Context(), t2, false)
	if err != nil || !got[0].At.Equal(t2) || !got[1].At.Equal(t1) {
		t.Errorf("run due: %+v, %v", got, err)
	}
}

func TestRunOneRefuses(t *testing.T) {
	t.Parallel()

	r := runOneRegistry(t)

	if err := r.RunOne(t.Context(), time.Unix(1000, 0), "nosuch"); !errors.Is(err, checks.ErrUnknown) {
		t.Errorf("unknown name: %v", err)
	}

	if err := r.RunOne(t.Context(), time.Unix(1000, 0), "jobs"); !errors.Is(err, checks.ErrNotRun) {
		t.Errorf("jobs check: %v", err)
	}

	if got := r.Statuses(); got[2].Every != 0 || got[0].Every != time.Minute {
		t.Errorf("every: %+v", got)
	}
}

func TestRegistryDueSkipsResting(t *testing.T) {
	t.Parallel()

	r := runOneRegistry(t)
	t0, slept := time.Unix(1000, 0), time.Unix(900, 0)

	r.Rest(map[string]time.Time{"a": slept})

	got, err := r.Run(t.Context(), t0, true)
	if err != nil || !got[0].At.IsZero() || !got[0].Resting.Equal(slept) || !got[1].At.Equal(t0) || !got[1].Resting.IsZero() {
		t.Fatalf("forced run: %+v, %v, want the resting check skipped and the other run", got, err)
	}

	if d := r.Next(t0); d != time.Minute {
		t.Errorf("next %s, want the running check's interval alone", d)
	}
}

func TestRegistryRunOneRestingCheck(t *testing.T) {
	t.Parallel()

	r := runOneRegistry(t)
	t0, slept := time.Unix(1000, 0), time.Unix(900, 0)

	r.Rest(map[string]time.Time{"a": slept})

	if err := r.RunOne(t.Context(), t0, "a"); err != nil {
		t.Fatal(err)
	}

	if got := r.Statuses(); !got[0].At.Equal(t0) || !got[0].Resting.Equal(slept) {
		t.Errorf("run one: %+v, want one run of the resting check, still resting", got)
	}

	r.Rest(nil)

	if got, _ := r.Run(t.Context(), t0.Add(time.Second), true); !got[0].At.Equal(t0.Add(time.Second)) || !got[0].Resting.IsZero() {
		t.Errorf("after rest ended: %+v, want it running again", got)
	}
}

func TestRunOneCounts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	script := filepath.Join(root, "probe")
	r := checks.NewRegistry(load(t, "{c: {type: cmd, run: [./probe], every: 1m, fail_after: 2, pass_after: 2}}"), root)

	for i, step := range []struct {
		code string
		want checks.State
	}{
		{"0", checks.Up},   // the first result
		{"1", checks.Up},   // one failure of two
		{"1", checks.Down}, // the second
		{"0", checks.Down}, // one pass of two
		{"0", checks.Up},   // the second
	} {
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit "+step.code+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := r.RunOne(t.Context(), time.Unix(1000+int64(i)*60, 0), "c"); err != nil {
			t.Fatal(err)
		}

		if got := r.Statuses()[0].State; got != step.want {
			t.Fatalf("step %d: %s, want %s", i, got, step.want)
		}
	}
}

func TestValidateWithDefaultTimeout(t *testing.T) {
	t.Parallel()

	c := &checks.Config{"a": {Type: checks.TypeJobs}, "c": {Type: checks.TypeJobs, Timeout: 7 * time.Second}}
	if err := c.ValidateWith(41 * time.Second); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]time.Duration{"a": 41 * time.Second, "c": 7 * time.Second} {
		if got := (*c)[name].Timeout; got != want {
			t.Errorf("%s: timeout %s, want %s", name, got, want)
		}
	}
}
