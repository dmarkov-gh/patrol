package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/preview"
)

func TestShiftRoutesListsMovedBlocks(t *testing.T) {
	t.Parallel()

	box := func(y, h float64) [4]float64 { return [4]float64{0, y, 800, h} }
	reads := map[string]shiftReads{
		"#/still": {First: map[string][4]float64{"#a": box(0, 100)}, Second: map[string][4]float64{"#a": box(0.5, 100)}},
		"#/moves": {
			First:  map[string][4]float64{"#a": box(0, 100), "#b": box(100, 50), "#gone": box(150, 10)},
			Second: map[string][4]float64{"#a": box(0, 100), "#b": box(140, 50), "#new": box(200, 10)},
		},
	}

	run := func(routes ...string) (string, error) {
		var out bytes.Buffer

		err := shiftRoutes(t.Context(), routes, &out, func(route string) (shiftReads, error) {
			if route == "#/boom" {
				return shiftReads{}, errBoom
			}

			return reads[route], nil
		})

		return out.String(), err
	}

	got, err := run("#/still", "#/moves", "#/boom")
	if !errors.Is(err, errShifted) {
		t.Fatalf("err = %v", err)
	}

	wantAll(t, got, "shift #/moves\n", "  #b: 0,100 800x50 -> 0,140 800x50\n", "  #new: absent -> 0,200 800x10\n",
		"  #gone: 0,150 800x10 -> gone\n", "failed #/boom: boom\n", "3 routes: 2 shifted or failed\n")

	if strings.Contains(got, "#/still") || strings.Contains(got, "  #a:") {
		t.Errorf("a block within a pixel is no shift:\n%s", got)
	}

	if _, err = run("#/still", "#/boom"); !errors.Is(err, errUnread) || errors.Is(err, errShifted) {
		t.Errorf("only a failed read: %v", err)
	}

	if calm, err := run("#/still"); err != nil || calm != "1 routes: 0 shifted or failed\n" {
		t.Errorf("calm: %v %q", err, calm)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	var cut bytes.Buffer

	serr := shiftRoutes(ctx, []string{"#/boom"}, &cut, func(string) (shiftReads, error) { return shiftReads{}, errBoom })
	if !errors.Is(serr, context.Canceled) || cut.Len() != 0 {
		t.Errorf("stopped: %v %q", serr, cut.String())
	}
}

// shiftPage fakes `page` and `document` for preview.ShiftScript: one panel `#a`, scripted by the milliseconds waited.
const shiftPage = `let ms = 0
const at = () => scene.findLast(s => s.from <= ms)
globalThis.HTMLElement = class {}
const panel = () => Object.assign(new HTMLElement(), {
  id: 'a',
  closest: () => null,
  getBoundingClientRect: () => ({ x: 0, y: 0, width: 800, height: at().h }),
})
const log = []
for (const name of ['localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, name, { configurable: true, value: { clear: () => log.push(name) } })
}
globalThis.document = {
  documentElement: { dataset: { get fetching() { return at().fetching } } },
  getAnimations: () => [],
  body: { get innerText() { return at().text } },
  querySelectorAll: () => [panel()],
  querySelector: () => ({ innerText: at().text }),
}
const page = {
  setDefaultTimeout() {},
  setDefaultNavigationTimeout() {},
  goto: async url => { log.push(url) },
  waitForTimeout: async n => { ms += n },
  locator: () => ({ evaluateAll: async (f, arg) => f([], arg) }),
}
`

func TestShiftScriptWaitsForData(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	const loading, done = "Runtime\nLoading…", "Runtime\nrows"

	for name, c := range map[string]struct {
		scene string
		moved int
	}{
		"behind a loading line": {`[{from:0,h:96,text:loading},{from:2000,h:2163,text:done}]`, 0},
		"no placeholder":        {`[{from:0,h:96,text:done},{from:800,h:2163,text:done}]`, 0},
		"after the first read":  {`[{from:0,h:96,text:done},{from:1200,h:2163,text:done}]`, 1},
		"loading for good":      {`[{from:0,h:96,text:loading}]`, 0},
		"a pending fetch":       {`[{from:0,h:96,text:done,fetching:1},{from:2000,h:2163,text:done}]`, 0},
		"a fetch after the first read": {
			`[{from:0,h:96,text:done},{from:1200,h:96,text:done,fetching:1},{from:4000,h:2163,text:done}]`, 1,
		},
	} {
		code := "const loading = " + strconv.Quote(loading) + ", done = " + strconv.Quote(done) + "\n" +
			"const scene = " + c.scene + "\n" + shiftPage +
			scriptCode(preview.ShiftScript, []byte(`{"page":"p","route":"#r","nonce":"n"}`)) + "\nconsole.log(log.join())"
		cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
		cmd.Stdin = strings.NewReader(code)

		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, raw)
		}

		wantAll(t, string(raw), "about:blank,p#r,localStorage,sessionStorage,about:blank,p#r\n")

		payload, err := diffPayload(string(raw), "n")
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, raw)
		}

		var reads shiftReads
		if err = json.Unmarshal(payload, &reads); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if moved := movedBlocks(reads); len(reads.Second) != 1 || len(moved) != c.moved {
			t.Errorf("%s: moved %q, reads %+v", name, moved, reads)
		}
	}
}

func wantAll(t *testing.T, got string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

func TestPreviewShiftNamesFailedEval(t *testing.T) {
	t.Parallel()

	ctx, _ := diffCmuxCtx(t, `case "$*" in
(*prohibitedDomains*) echo '[]'; exit 0;;
(*'"route":"#/down"'*) printf 'Error: page.goto\n  Could not connect to the server\n'; exit 1;;
(*) exit 1;;
esac`)

	var out bytes.Buffer

	err := (&PreviewShift{Page: diffMain, Routes: []string{"#/down", "#/mute"}}).read(ctx, diffLive, &out)
	if !errors.Is(err, errUnread) {
		t.Fatalf("err = %v", err)
	}

	for route, reason := range map[string]string{
		"#/down": "Could not connect to the server",
		"#/mute": "no message from cmux, exit status 1",
	} {
		line := regexp.MustCompile(`(?m)^failed ` + route + `: eval of [1-9]\d* bytes: .*` + reason + `.*$`)
		if !line.MatchString(out.String()) {
			t.Errorf("no failed line of %s with %q:\n%s", route, reason, out.String())
		}
	}

	if n := strings.Count(out.String(), "\n"); n != 3 {
		t.Errorf("%d lines, want one a route and the total:\n%s", n, out.String())
	}
}

func TestPreviewShiftRead(t *testing.T) {
	t.Parallel()

	enc := func(j string) string { return base64.RawURLEncoding.EncodeToString([]byte(j)) }
	body := `case "$*" in
(*prohibitedDomains*) echo '[]'; exit 0;;
(*page.close*) exit 1;;
esac
nonce=$(printf '%s' "$*" | grep -o '"nonce":"[0-9a-f]*"' | cut -d'"' -f4)
reply() { echo "<<patrol-diff:$nonce:begin>>$1<<patrol-diff:$nonce:end>>"; }
case "$*" in
(*'"route":"#/moves"'*) reply ` + enc(`{"first":{"#a":[0,0,10,10]},"second":{"#a":[0,20,10,10]}}`) + `;;
(*'"route":"#/still"'*) reply ` + enc(`{"first":{"#a":[0,0,10,10]},"second":{"#a":[0,0,10,10]}}`) + `;;
(*'"route":"#/empty"'*) reply ` + enc(`{"first":{},"second":{},"drawn":false}`) + `;;
(*'"route":"#/bare"'*) reply ` + enc(`{"first":{},"second":{},"drawn":true}`) + `;;
(*'"route":"#/ids"'*) reply ` + enc(`{"first":{"#patrol-events":[0,0,800,90],"#event-1":[0,0,800,30]},`+
		`"second":{"#patrol-events":[0,0,800,90],"#event-1":[0,30,800,30]},"drawn":true}`) + `;;
(*'"route":"#/vanish"'*) reply ` + enc(`{"first":{"#event-2":[0,0,800,30]},"second":{},"drawn":true}`) + `;;
esac`
	ctx, log := diffCmuxCtx(t, body)

	run := func(routes ...string) (string, error) {
		var out bytes.Buffer

		err := (&PreviewShift{Page: diffMain, Routes: routes}).read(ctx, diffLive, &out)

		return out.String(), err
	}

	for _, c := range []struct {
		routes []string
		err    error
		wants  []string
	}{
		{[]string{"#/still"}, nil, []string{"1 routes: 0 shifted or failed\n"}},
		{[]string{"#/moves", "#/empty"}, errShifted, []string{"  #a: 0,0 10x10 -> 0,20 10x10\n", "failed #/empty: "}},
		{[]string{"#/empty"}, errUnread, []string{"failed #/empty: " + errEmptyTree.Error() + "\n"}},
		{[]string{"#/bare"}, nil, []string{
			"unmeasured #/bare: " + errNothingToMeasure.Error() + "\n", "1 routes: 0 shifted or failed, 1 unmeasured\n",
		}},
		{[]string{"#/bare", "#/empty"}, errUnread, []string{
			"unmeasured #/bare: ", "failed #/empty: ", "2 routes: 1 shifted or failed, 1 unmeasured\n",
		}},
		{[]string{"#/ids", "#/vanish"}, errShifted, []string{"  #event-1: 0,0 800x30 -> 0,30 800x30\n", "  #event-2: 0,0 800x30 -> gone\n"}},
	} {
		out, err := run(c.routes...)
		if !errors.Is(err, c.err) {
			t.Errorf("%v: %v %q", c.routes, err, out)
		}

		wantAll(t, out, c.wants...)
	}

	wantLocked(t, log)

	for _, bad := range []*PreviewShift{{Page: diffLive, Routes: []string{"#/a"}}, {Page: diffMain, Routes: []string{"tasks"}}} {
		if err := bad.read(ctx, diffLive, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	if got, want := (&PreviewShift{Page: diffMain}).routes(), defaultDiffRoutes(); len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("no ROUTE reads %q, want the built-in diff list %q", got, want)
	}

	wantShiftAfterSleep(t)
}

func TestOpenSessionsCloseAfterCancel(t *testing.T) {
	t.Parallel()

	fake, log := fakeCmuxRepl(t, "NEVER")

	ctx, cancel := context.WithCancel(fake)
	defer cancel()

	_, closeAll, err := openSessions(ctx, "shift-a", []string{"x"}, 2, nil)
	if err != nil {
		t.Fatal(err)
	}

	cancel()
	closeAll()

	calls := strings.Join(fakeReplCalls(t, log), "\n")
	if n := strings.Count(calls, "page.close"); n != 2 {
		t.Errorf("%d pages closed after the cancel, want 2:\n%s", n, calls)
	}
}

func TestPreviewShiftSessionsKeepTheOrder(t *testing.T) {
	t.Parallel()

	moved := base64.RawURLEncoding.EncodeToString([]byte(`{"first":{"#a":[0,0,10,10]},"second":{"#a":[0,20,10,10]}}`))
	body := `case "$*" in
(*prohibitedDomains*) echo '[]'; exit 0;;
(*page.close*) exit 1;;
esac
nonce=$(printf '%s' "$*" | grep -o '"nonce":"[0-9a-f]*"' | cut -d'"' -f4)
case "$*" in
(*'"route":"#/a"'*) sleep 0.5;;
(*'"route":"#/down"'*) echo down >&2; exit 1;;
esac
echo "<<patrol-diff:$nonce:begin>>` + moved + `<<patrol-diff:$nonce:end>>"`

	run := func(sessions int) (stdout, calls string) {
		calls = t.TempDir()
		ctx, _ := diffCmuxCtx(t, bySession(calls, body))

		var out bytes.Buffer

		c := &PreviewShift{Sessions: sessions, Page: diffMain, Routes: []string{"#/a", "#/down", "#/b", "#/a"}}
		if err := c.read(ctx, diffLive, &out); !errors.Is(err, errShifted) {
			t.Fatalf("%d sessions: %v", sessions, err)
		}

		return out.String(), calls
	}

	want, _ := run(1)
	wantAll(t, want, "shift #/a\n", "failed #/down: ", "shift #/b\n", "4 routes: 4 shifted or failed\n")

	got, calls := run(3)
	if got != want {
		t.Errorf("3 sessions:\n%s\nwant:\n%s", got, want)
	}

	wantSessions(t, calls, 3)
}

// wantShiftAfterSleep checks that a route that timed out is read again, in the same session after a sleep or an
// about:blank timeout and in a fresh one after a hang, and that its cause is named.
func wantShiftAfterSleep(t *testing.T) {
	t.Helper()

	still := base64.RawURLEncoding.EncodeToString([]byte(`{"first":{"#a":[0,0,10,10]},"second":{"#a":[0,0,10,10]}}`))
	blank := `Timeout 15000ms exceeded while navigating to "about:blank"`
	hung := replTimedOut + " after 60000ms"

	for _, c := range []struct {
		fail     string
		slept    time.Duration
		timeouts int
		locks    int
		err      error
		calls    int
		want     string
	}{
		{hung, 9 * time.Minute, 1, 99, nil, 5, "1 routes: 0 shifted or failed\n"},
		{hung, 9 * time.Minute, 99, 99, errUnread, 3 + 2*diffRetries, "failed #/naps: the Mac slept for 9m0s during the eval: "},
		{hung, 9 * time.Minute, 99, 1, errUnread, 4, "failed #/naps: the Mac slept for 9m0s during the eval: "},
		{hung, 0, 1, 99, nil, 6, "1 routes: 0 shifted or failed\n"},
		{hung, 0, 99, 99, errUnread, 6, "failed #/naps: the eval hung past its 1m0s limit: a stuck cmux call, the session answers"},
		{hung, 0, 99, 1, errUnread, 4, "; retry: route #/naps: page lock: "},
		{blank, 0, 1, 99, nil, 5, "1 routes: 0 shifted or failed\n"},
		{"gave up on data request " + diffMain + "#/naps", 0, 1, 99, nil, 6, "1 routes: 0 shifted or failed\n"},
		{`Timeout 15000ms exceeded while navigating to "` + diffMain + `#/naps"`, 0, 1, 99, nil, 6, "1 routes: 0 shifted or failed\n"},
	} {
		dir := t.TempDir()
		file := "'" + filepath.Join(dir, "evals") + "'"
		locks := "'" + filepath.Join(dir, "locks") + "'"
		ctx, log := diffCmuxCtx(t, `case "$*" in
(*'{lock: true}'*) echo x >> `+locks+`
if [ $(wc -l < `+locks+`) -gt `+strconv.Itoa(c.locks)+` ]; then echo 'locked out' >&2; exit 1; fi
exit 0;;
(*prohibitedDomains*) echo '[]'; exit 0;;
(*page.close*) exit 1;;
(*'console.log(1)'*) exit 0;;
esac
nonce=$(printf '%s' "$*" | grep -o '"nonce":"[0-9a-f]*"' | cut -d'"' -f4)
echo x >> `+file+`
if [ $(wc -l < `+file+`) -le `+strconv.Itoa(c.timeouts)+` ]; then echo 'Error: `+c.fail+`' >&2; exit 1; fi
echo "<<patrol-diff:$nonce:begin>>`+still+`<<patrol-diff:$nonce:end>>"`)

		var out bytes.Buffer

		shift := &PreviewShift{Page: diffMain, Routes: []string{"#/naps"}}
		shift.slept = func(time.Time) time.Duration { return c.slept }

		if err := shift.read(ctx, diffLive, &out); !errors.Is(err, c.err) {
			t.Errorf("%+v: %v", c, err)
		}

		wantAll(t, out.String(), c.want)

		calls, _ := os.ReadFile(log)
		if got := replCalls(string(calls)); len(got) != c.calls {
			t.Errorf("%+v: calls = %q", c, got)
		}
	}

	// Once a fresh-session retry hangs too, later hung routes are not retried.
	ctx, log := diffCmuxCtx(t, `case "$*" in
(*prohibitedDomains*) echo '[]'; exit 0;;
(*'"route"'*) echo 'Error: `+hung+`' >&2; exit 1;;
(*'console.log(1)'*) exit 1;;
esac`)

	var out bytes.Buffer

	shift := &PreviewShift{Page: diffMain, Routes: []string{"#/naps", "#/later"}}
	shift.slept = func(time.Time) time.Duration { return 0 }

	if err := shift.read(ctx, diffLive, &out); !errors.Is(err, errUnread) {
		t.Errorf("two hung routes: %v", err)
	}

	wantAll(t, out.String(), "failed #/later: ", "the session does not answer a trivial eval: ")

	calls, _ := os.ReadFile(log)
	if got, want := replCalls(string(calls)), strings.Fields("lock naps lock+ naps+ close+ later close"); !slices.Equal(got, want) {
		t.Errorf("two hung routes: calls = %q, want %q", got, want)
	}
}
