package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/session"
	"patrol/internal/testkit"
)

// fakeCmuxRepl is a cmux that logs its working dir and arguments, and fails a call holding failOn; ctx names it.
func fakeCmuxRepl(t *testing.T, failOn string) (ctx context.Context, log string) {
	t.Helper()

	log = filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\necho \"$PWD|$*\" >> '" + log + "'\ncase \"$*\" in *'" + failOn + "'*) echo refused >&2; exit 1;; esac\n" +
		"[ \"$*\" = '--json workspace list' ] && echo '[{\"id\":\"ws-b\",\"title\":\"patrol browser\"}]' && exit 0\necho out\n"

	return testkit.FakeBin(t.Context(), t, "cmux", script), log
}

func fakeReplCalls(t *testing.T, log string) []string {
	t.Helper()

	b, err := os.ReadFile(log)
	if err != nil {
		return nil
	}

	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func laneEvalOf(code string) *laneEval { return laneEvalAt("127.0.0.1:7311", code) }

func laneEvalAt(addr, code string) *laneEval {
	return &laneEval{Code: code, Addr: addr, WebPorts: []int{7307, 7306},
		WebHosts: []string{"patrol.tail0.ts.net", "patrol"}, Timeout: time.Second, MaxOutput: 100}
}

// checkReplCalls checks the lock, eval and reset calls of one eval and returns the temp working dir of the lock.
func checkReplCalls(t *testing.T, origin string, calls []string) string {
	t.Helper()

	lock, eval, reset := calls[1], calls[2], calls[3]
	cwd, _, _ := strings.Cut(lock, "|")

	for _, c := range []string{lock, eval} {
		if !strings.Contains(c, "--workspace ws-b ") {
			t.Errorf("call outside the browser workspace: %q", c)
		}
	}

	if !strings.Contains(lock, `allowedDomains(["`+origin+`"], {lock: true})`) || strings.Contains(lock, "prohibitedDomains") {
		t.Errorf("lock %q", lock)
	}

	if !strings.HasPrefix(eval, cwd+"|browser repl --session lane-") || !strings.Contains(eval, "page.goto") ||
		!strings.Contains(eval, "--timeout 1000 --max-output 100") {
		t.Errorf("eval %q after lock in %q", eval, cwd)
	}

	if !strings.Contains(reset, "browser repl reset lane-") {
		t.Errorf("reset %q", reset)
	}

	return cwd
}

func TestCmuxReplEval(t *testing.T) {
	t.Parallel()

	for addr, origin := range map[string]string{"127.0.0.1:7311": "http://127.0.0.1:7311", "[::1]:7363": "http://::1:7363"} {
		ctx, log := fakeCmuxRepl(t, "NEVER")

		out, err := laneEvalAt(addr, "await page.goto('http://"+addr+"/patrol/')").run(ctx)
		if err != nil || strings.TrimSpace(out) != "out" {
			t.Fatalf("eval on %s = %q, %v", addr, out, err)
		}

		calls := fakeReplCalls(t, log)
		if len(calls) != 4 {
			t.Fatalf("cmux calls %q", calls)
		}

		cwd := checkReplCalls(t, origin, calls)

		if _, serr := os.Stat(cwd); !os.IsNotExist(serr) {
			t.Errorf("the temp working dir %s stays", cwd)
		}
	}
}

func TestCmuxReplURL(t *testing.T) {
	t.Parallel()

	const live = "http://[::1]:7363/patrol/"

	if got := (&replLaneInfo{addr: "[::1]:7363", live: live}).where(); got != live+"\n" {
		t.Errorf("with a live page: %q", got)
	}

	if got := (&replLaneInfo{addr: "127.0.0.1:7311"}).where(); got != "ADDR=127.0.0.1:7311\nhttp://127.0.0.1:7311/patrol\n" {
		t.Errorf("without a live page: %q", got)
	}
}

func TestCmuxReplEvalGateRefusalCallsNothing(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmuxRepl(t, "NEVER")

	for _, code := range []string{
		"await page.goto('http://127.0.0.1:7307/patrol')", "await page.goto('https://example.com/')", "tabs.list()", "fetch(u)",
		"await page.goto('http://127.0.0.1:7306/patrol')",
		"const h = 'patrol.tail0.ts.net'; await page.goto('http://127.0.0.1:7311/?to=' + h)",
	} {
		if _, err := laneEvalOf(code).run(ctx); err == nil {
			t.Errorf("%q ran", code)
		}
	}

	if calls := fakeReplCalls(t, log); len(calls) != 0 {
		t.Errorf("cmux calls on refused code: %q", calls)
	}
}

func TestCmuxReplEvalLockFailureRunsNoCode(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmuxRepl(t, "allowedDomains")

	if _, err := laneEvalOf("page.url()").run(ctx); err == nil || !strings.Contains(err.Error(), "lock") {
		t.Errorf("err = %v", err)
	}

	for _, c := range fakeReplCalls(t, log) {
		if strings.Contains(c, "page.url()") {
			t.Errorf("the code ran after a failed lock: %q", c)
		}
	}
}

func TestCmuxReplRefusesOtherSessions(t *testing.T) { //nolint:paralleltest // sets the session env
	for _, name := range []string{"", "item:5:reviewer:1", "item:5:lead:1", "KEY", "chat-KEY", "area:keeper:1"} {
		t.Setenv(session.Env, name)

		if _, err := replLane(&Ctx{Context: t.Context()}); err == nil {
			t.Errorf("session %q got a lane", name)
		}
	}
}

func TestCmuxReplEvalFileStaysInLane(t *testing.T) {
	t.Parallel()

	lane, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(lane, "a.js"), []byte("page.url()"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(outside, "b.js"), []byte("page.url()"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(outside, "b.js"), filepath.Join(lane, "link.js")); err != nil {
		t.Fatal(err)
	}

	if got, err := (&CmuxReplEval{File: "a.js"}).code(lane); err != nil || got != "page.url()" {
		t.Errorf("file in the lane: %q, %v", got, err)
	}

	for _, f := range []string{filepath.Join(outside, "b.js"), "link.js", "../b.js", "missing.js"} {
		if got, err := (&CmuxReplEval{File: f}).code(lane); err == nil {
			t.Errorf("-f %s read %q", f, got)
		}
	}

	if _, err := (&CmuxReplEval{}).code(lane); err == nil {
		t.Error("no code and no file")
	}
}
