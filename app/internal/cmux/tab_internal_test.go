package cmux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/testkit"
)

func TestCreateWaitsForListing(t *testing.T) {
	t.Parallel()

	ctx, _ := fakeCmux(t, `case "$*" in
new-workspace*) echo 'OK workspace:2';;
'--json workspace list')
  n=''
  [ "$(grep -c 'workspace list' "$log")" -gt 2 ] && n=',{"id":"N","ref":"workspace:2"}'
  echo '{"workspaces":[{"id":"P","ref":"workspace:1"}'"$n"']}';;
esac`)

	if id, err := Create(ctx, &NewWorkspace{Name: "x"}); err != nil || id != "N" {
		t.Errorf("got %q (%v)", id, err)
	}
}

// fakeCmux is a cmux that logs its arguments to the returned file, `$log` in body, then runs body; ctx names it.
func fakeCmux(t *testing.T, body string) (ctx context.Context, log string) {
	t.Helper()

	log = filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\nlog='" + log + "'\necho \"$*\" >> \"$log\"\n" + body + "\nexit 0\n"

	return testkit.FakeBin(t.Context(), t, cmuxName, script), log
}

func TestRefusesCmuxOutsideTemp(t *testing.T) {
	outside := t.TempDir()
	marker := filepath.Join(outside, "ran")
	script := "#!/bin/sh\ntouch '" + marker + "'\n"

	bin := filepath.Join(outside, "cmux")

	err := os.WriteFile(bin, []byte(script), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("TMPDIR", t.TempDir())

	ctx := WithBinary(t.Context(), bin)

	if err := Notify(ctx, "t", "", "b", ""); !errors.Is(err, ErrOutsideTemp) {
		t.Errorf("Notify = %v, want ErrOutsideTemp", err)
	}

	if _, err := Get(ctx, "events", nil); !errors.Is(err, ErrOutsideTemp) {
		t.Errorf("Get events = %v, want ErrOutsideTemp", err)
	}

	if err := Events(ctx, nil, func(string, string) {}); !errors.Is(err, ErrOutsideTemp) {
		t.Errorf("Events = %v, want ErrOutsideTemp", err)
	}

	if _, err := os.Stat(marker); err == nil {
		t.Error("the cmux outside the temp dir ran")
	}
}

func TestRunsCmuxUnderTemp(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, "")

	if err := Notify(ctx, "t", "", "b", ""); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(log); err != nil {
		t.Errorf("the fake cmux did not run: %v", err)
	}
}

func TestBinaryFromContext(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	bin := filepath.Join(dir, "fake")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\nexit 0\n"

	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := Notify(WithBinary(t.Context(), bin), "t", "", "b", ""); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(log); err != nil {
		t.Errorf("the binary of the context did not run: %v", err)
	}

	if err := Notify(WithBinary(t.Context(), "/usr/bin/true"), "t", "", "b", ""); !errors.Is(err, ErrOutsideTemp) {
		t.Errorf("Notify = %v, want ErrOutsideTemp", err)
	}
}

func TestExchangeRefusesSocketOutsideTemp(t *testing.T) { //nolint:paralleltest // sets env
	for _, path := range []string{"", "/var/run/cmux.sock"} {
		t.Setenv("CMUX_SOCKET_PATH", path)

		if _, err := exchange(t.Context(), []byte("{}\n")); !errors.Is(err, ErrOutsideTemp) {
			t.Errorf("exchange(%q) = %v, want ErrOutsideTemp", path, err)
		}
	}
}

func TestLockPage(t *testing.T) {
	t.Parallel()

	const ip, host = "http://127.0.0.1:7307", "http://localhost:7307"

	patterns := []string{ip, host}

	for _, c := range []struct {
		name, body, lock string
		calls            int
		fails            bool
	}{
		{"both locked", "echo '[\"" + ip + "\",\"" + host + "\"]'", "", 1, false},
		{"none", "echo '[]'", `["` + ip + `","` + host + `"], {lock: true}`, 2, false},
		{"ip locked", "echo '[\"" + ip + "\"]'", `["` + host + `"], {lock: true}`, 2, false},
		{"host locked", "echo '[\"" + host + "\"]'", `["` + ip + `"], {lock: true}`, 2, false},
		{"longer port", "echo '[\"" + ip + "1\",\"" + host + "\"]'", `["` + ip + `"], {lock: true}`, 2, false},
		{"failed", "echo boom >&2\nexit 1", "", 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, c.body)

			err := LockPage(ctx, "planner-1", "ws", patterns)
			if (err != nil) != c.fails {
				t.Fatalf("LockPage error = %v", err)
			}

			calls, _ := os.ReadFile(log)
			if n := strings.Count(string(calls), "--session planner-1 --workspace ws"); n != c.calls {
				t.Errorf("%d calls, want %d: %s", n, c.calls, calls)
			}

			if c.lock != "" && !strings.Contains(string(calls), c.lock) {
				t.Errorf("no lock call %s: %s", c.lock, calls)
			}
		})
	}
}

func TestCmuxUnavailable(t *testing.T) {
	t.Parallel()

	const gone = "Socket not found at /tmp/x/cmux.sock"

	for _, c := range []struct {
		name, body, said string
		away             bool
	}{
		{"stderr", "echo '" + gone + "' >&2\nexit 1", gone, true},
		{"repl stdout", "echo 'Error: " + gone + "'\nexit 1", "Error: " + gone, true},
		{"transient", "echo 'Socket closed before reply' >&2\nexit 1", "Socket closed before reply", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, _ := fakeCmux(t, c.body)

			err := LockPage(ctx, "planner-1", "", nil)
			if err == nil || errors.Is(err, ErrUnavailable) != c.away || !strings.Contains(err.Error(), c.said) {
				t.Errorf("LockPage = %v; unavailable want %v", err, c.away)
			}
		})
	}
}

func TestBrowserWorkspace(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, list, want string
		creates          bool
	}{
		{"reused", `{"id":"B","title":"patrol browser"}`, "B", false},
		{"created", `{"id":"P","ref":"workspace:1","title":"patrol"}`, "N", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, `case "$*" in
new-workspace*) echo 'OK workspace:2';;
'--json workspace list')
  n=''
  grep -q new-workspace "$log" && n=',{"id":"N","ref":"workspace:2"}'
  echo '{"workspaces":[`+c.list+`'"$n"']}';;
esac`)

			if id, err := BrowserWorkspace(ctx); err != nil || id != c.want {
				t.Errorf("BrowserWorkspace = %q, %v; want %q", id, err, c.want)
			}

			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "new-workspace") != c.creates ||
				strings.Contains(string(calls), "--name patrol browser") != c.creates ||
				strings.Contains(string(calls), "--focus") {
				t.Errorf("calls: %s", calls)
			}
		})
	}
}

func TestReplEval(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, "printf ' raw\\n\\n'")
	req := &Repl{Session: "diff-1", Code: "1 + 1", Timeout: time.Minute, MaxOutput: 100}

	out, err := ReplEval(ctx, req)
	if err != nil || out != " raw\n\n" {
		t.Errorf("ReplEval = %q, %v", out, err)
	}

	calls, _ := os.ReadFile(log)
	if want := "browser repl --session diff-1 --timeout 60000 --max-output 100 --eval 1 + 1\n"; string(calls) != want {
		t.Errorf("calls %q, want %q", calls, want)
	}

	inCtx, inLog := fakeCmux(t, "echo '[]'")
	inCtx = InWorkspace(inCtx, "ws-b")

	if _, err = ReplEval(inCtx, req); err != nil {
		t.Fatal(err)
	}

	if err = LockPage(inCtx, "diff-1", "", []string{"http://127.0.0.1:7307"}); err != nil {
		t.Fatal(err)
	}

	if err = LockOrigin(inCtx, "diff-1", t.TempDir(), "http://127.0.0.1:7311"); err != nil {
		t.Fatal(err)
	}

	calls, _ = os.ReadFile(inLog)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")

	for _, line := range lines {
		if strings.Count(line, "--session diff-1 --workspace ws-b") != 1 || strings.Count(line, "--workspace") != 1 {
			t.Errorf("call outside the workspace: %q", line)
		}
	}

	if len(lines) != 4 {
		t.Errorf("%d calls, want 4: %s", len(lines), calls)
	}

	failing, _ := fakeCmux(t, "echo boom >&2\nexit 1")

	if _, err = ReplEval(failing, req); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("a failed eval: %v", err)
	}
}

func TestReplEvalFailureReason(t *testing.T) {
	t.Parallel()

	eval := func(ctx context.Context) error {
		_, err := ReplEval(ctx, &Repl{Session: "s", Code: "1", Timeout: time.Minute, MaxOutput: 100})

		return err
	}
	long := strings.Repeat("x", replyMax)

	for _, c := range []struct {
		name, body string
		call       func(context.Context) error
		want, not  string
	}{
		{"stdout", `printf 'Error: page.goto\n  Could not connect to the server\n'`, eval,
			"Error: page.goto\n  Could not connect to the server", "no message"},
		{"long stdout", "echo " + long + "tail", eval, long + "…", "tail"},
		{"long Cyrillic stdout", "echo " + strings.Repeat("я", replyMax) + "tail", eval, strings.Repeat("я", replyMax) + "…", "tail"},
		{"stderr wins", "echo partial\necho 'connection reset' >&2", eval, "connection reset", "partial"},
		{"silent", "", eval, "no message from cmux, exit status 1", ""},
		{"other verb", "echo partial", func(ctx context.Context) error { return Notify(ctx, "t", "", "b", "") },
			"no message from cmux, exit status 1", "partial"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, _ := fakeCmux(t, c.body+"\nexit 1")

			err := c.call(ctx)
			if err == nil || !strings.Contains(err.Error(), c.want) || c.not != "" && strings.Contains(err.Error(), c.not) {
				t.Errorf("error %v, want %q without %q", err, c.want, c.not)
			}
		})
	}
}

func TestReplDirGuideResetLock(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, "printf 'guide text'")
	dir := t.TempDir()

	if guide, err := ReplGuide(ctx); err != nil || guide != "guide text" {
		t.Errorf("ReplGuide = %q, %v", guide, err)
	}

	if err := ReplReset(ctx, "s1"); err != nil {
		t.Fatal(err)
	}

	if err := LockOrigin(ctx, "s1", dir, "http://127.0.0.1:7311"); err != nil {
		t.Fatal(err)
	}

	calls, _ := os.ReadFile(log)
	for _, want := range []string{"browser repl guide\n", "browser repl reset s1\n",
		`browser repl --session s1 --eval await session.allowedDomains(["http://127.0.0.1:7311"], {lock: true})` + "\n"} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("calls lack %q: %s", want, calls)
		}
	}

	pwdCtx, pwd := fakeCmux(t, `pwd >> "$log.pwd"`)

	if _, err := ReplEval(pwdCtx, &Repl{Session: "s", Code: "1", Dir: dir, Timeout: time.Second, MaxOutput: 1}); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(pwd + ".pwd")
	if resolved, _ := filepath.EvalSymlinks(dir); !strings.Contains(string(got), resolved) && !strings.Contains(string(got), dir) {
		t.Errorf("the eval ran in %q, want %q", got, dir)
	}
}

func TestBrowseOpening(t *testing.T) {
	t.Parallel()

	const clean, keyed = "http://x/patrol?in=cmux#/a", "http://x/patrol?in=cmux&k=1#/a"

	for _, c := range []struct {
		name, tabs, want, not, focused string
		listedAt                       int // the surface.list call that first lists the new tab
	}{
		{"open tab", `{"tabs":[{"id":"t","url":"http://x/patrol?in=cmux#/b"}]}`, `"surface_id":"t","url":"` + clean, "surface.create", "t", 0},
		{"no tab", `{"tabs":[]}`, `k=1#/a`, `"url":"` + clean, "n", 2},
		{"listed late", `{"tabs":[]}`, `k=1#/a`, `"url":"` + clean, "n", 4},
		{"never listed", `{"tabs":[]}`, `k=1#/a`, `"url":"` + clean, "", 1000},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, "[ \"$2\" = browser.tab.list ] && echo '"+c.tabs+"'\n"+
				"[ \"$2\" = surface.list ] && { s=; [ \"$(grep -c '^rpc surface.list' \"$log\")\" -ge "+strconv.Itoa(c.listedAt)+
				" ] && s='{\"id\":\"n\",\"type\":\"browser\"}'; echo \"{\\\"surfaces\\\":[$s]}\"; }")
			client, reported := reports(t)

			if err := BrowseOpening(With(ctx, client), "ws", clean, keyed); err != nil {
				t.Fatal(err)
			}

			calls, _ := os.ReadFile(log)
			focused := `surface.focus {"surface_id":"` + c.focused + `","workspace_id":"ws"}`

			if !strings.Contains(string(calls), c.want) || strings.Contains(string(calls), c.not) ||
				strings.Contains(string(calls), focused) != (c.focused != "") {
				t.Errorf("calls: %s", calls)
			}

			if got := reported(); (c.focused == "") != slices.Equal(got, []string{"surface.focus"}) {
				t.Errorf("reported %q", got)
			}
		})
	}
}

func TestRekey(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, `case "$*" in
*"workspace list"*) echo '[{"id":"ws"},{"id":"ws2"}]';;
*surface.list*) echo '{"surfaces":[{"id":"d","type":"browser","url":"http://x/patrol?in=cmux","dock_scope":"window"},{"id":"e","type":"browser","dock_scope":"window"},{"id":"a","type":"browser","url":"http://x/patrol?in=cmux"},{"id":"b","type":"browser","url":"http://x/other"},{"id":"r","type":"browser","url":"http://x/patrol?in=cmux&wide#/reviews/g-p-1"},{"id":"t","type":"terminal"}]}';;
*"browser e url"*) exit 1;;
esac`)

	var out strings.Builder

	err := Rekey(ctx, &out, []string{"http://x/patrol"}, func(u string) string { return u + "#k" })
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), "rekey tab e:") {
		t.Errorf("unread Dock tab not logged: %q", out.String())
	}

	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), `"surface_id":"a","url":"http://x/patrol?in=cmux#k"`) ||
		!strings.Contains(string(calls), `"surface_id":"r","url":"http://x/patrol?in=cmux\u0026wide#/reviews/g-p-1#k"`) ||
		strings.Count(string(calls), `{"surface_id":"d","url":"http://x/patrol?in=cmux#k"}`) != 1 ||
		strings.Count(string(calls), "browser e url") != 1 ||
		strings.Count(string(calls), "browser.navigate") != 5 {
		t.Errorf("calls: %s", calls)
	}
}

func TestNavigateRetry(t *testing.T) {
	t.Parallel()

	const once = `[ "$(grep -c browser.navigate "$log")" -gt 1 ] && exit 0` + "\n"

	for _, c := range []struct {
		name, body    string
		calls, faults int
	}{
		{"timed out once", once + "echo 'Error: Command timed out' >&2; exit 1", 2, 0},
		{"cancelled once", once + "echo 'Error: navigation_cancelled' >&2; exit 1", 2, 0},
		{"timed out twice", "echo 'Error: Command timed out' >&2; exit 1", 2, 1},
		{"other error", "echo 'Error: boom' >&2; exit 1", 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, `case "$*" in
*surface.list*) echo '{"surfaces":[{"id":"d","type":"browser","url":"http://x/patrol","dock_scope":"window"}]}';;
*browser.navigate*) `+c.body+`;;
esac`)
			client, reported := reports(t)

			var out strings.Builder

			err := RekeyDock(With(ctx, client), &out, "ws", "http://x/patrol", func(u string) string { return u + "#k" })
			if err != nil {
				t.Fatal(err)
			}

			calls, _ := os.ReadFile(log)
			if n := strings.Count(string(calls), "browser.navigate"); n != c.calls {
				t.Errorf("%d calls, want %d: %s", n, c.calls, calls)
			}

			if got := reported(); len(got) != c.faults || c.faults > 0 && got[0] != "browser.navigate" {
				t.Errorf("reported %q, want %d", got, c.faults)
			}

			if n := strings.Count(out.String(), "rekey tab d:"); n != c.faults {
				t.Errorf("output %q, want %d rekey lines", out.String(), c.faults)
			}
		})
	}
}

func TestCurrentWorkspace(t *testing.T) {
	t.Parallel()

	ctx := testkit.FakeBin(t.Context(), t, cmuxName,
		"#!/bin/sh\n[ \"$1 $2\" = \"rpc system.identify\" ] && echo '{\"focused\":{\"workspace_id\":\"ws-1\",\"workspace_ref\":\"workspace:2\"}}'\nexit 0\n")

	got, err := CurrentWorkspace(ctx)
	if err != nil || got != "ws-1" {
		t.Fatalf("CurrentWorkspace = %q, %v; want ws-1", got, err)
	}
}
