package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"patrol/internal/preview"
	"patrol/internal/sandboxset"
	"patrol/internal/testkit"
)

const (
	diffLive = "127.0.0.1:7307"
	diffMain = "http://127.0.0.1:7310/patrol"
	diffNew  = "http://localhost:7311/patrol"
)

// diffCmuxCtx is a stand-in `cmux` reached through the returned context, with its call log; its output is made up, not
// cmux's format.
func diffCmuxCtx(t *testing.T, body string) (ctx context.Context, log string) {
	t.Helper()

	log = filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\n[ \"$*\" = '--json workspace list' ] && echo '[{\"id\":\"ws-b\",\"title\":\"patrol browser\"}]' && exit 0\n" +
		"echo \"$*\" >> '" + log + "'\n" + body + "\nexit 0\n"

	return testkit.FakeBin(t.Context(), t, "cmux", script), log
}

func TestPreviewDiffArgs(t *testing.T) {
	t.Parallel()

	ctx, log := diffCmuxCtx(t, "")

	for _, c := range []PreviewDiff{
		{Before: "http://127.0.0.1:7307/patrol", After: diffNew},
		{Before: diffMain, After: "http://localhost:7307/patrol"},
		{Before: "http://example.com:7310/patrol", After: diffNew},
		{Before: "https://127.0.0.1:7310/patrol", After: diffNew},
		{Before: diffMain + "?k=1", After: diffNew},
		{Before: diffMain + "?", After: diffNew},
		{Before: diffMain + "#/tasks", After: diffNew},
		{Before: diffMain + "#", After: diffNew},
		{Before: "http://u@127.0.0.1:7310/patrol", After: diffNew},
		{Before: "http://127.0.0.1/patrol", After: diffNew},
		{Before: "http://127.0.0.1:7310/other", After: diffNew},
		{Before: diffMain, After: diffNew, Routes: []string{"tasks"}},
		{Before: diffMain, After: diffNew, Routes: []string{"#/a b"}},
		{Before: diffMain, After: diffNew, Only: true},
	} {
		if err := c.compare(ctx, diffLive, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v, want errUsage", c, err)
		}
	}

	if _, err := os.Stat(log); err == nil {
		t.Error("cmux ran on a refused argument")
	}
}

func TestPreviewDiffRoutes(t *testing.T) {
	t.Parallel()

	all := defaultDiffRoutes()
	if len(all) < 50 {
		t.Errorf("%d default routes", len(all))
	}

	seen := map[string]bool{}

	for _, r := range all {
		if !diffRouteShape(r) || seen[r] {
			t.Errorf("bad or repeated route %q", r)
		}

		seen[r] = true
	}

	got, err := (&PreviewDiff{Routes: []string{"#/extra", all[0]}}).routes()
	if err != nil || len(got) != len(all)+1 || got[len(got)-1] != "#/extra" {
		t.Errorf("extras: %d routes, %v", len(got), err)
	}

	got, err = (&PreviewDiff{Only: true, Routes: []string{"?wide#/x"}}).routes()
	if err != nil || !slices.Equal(got, []string{"?wide#/x"}) {
		t.Errorf("--only: %q, %v", got, err)
	}
}

func TestPreviewDiffPayload(t *testing.T) {
	t.Parallel()

	const nonce = "abc123"

	body := base64.URLEncoding.EncodeToString([]byte(`{"before":"a?>","after":"b"}`))
	begin, end := "<<patrol-diff:"+nonce+":begin>>", "<<patrol-diff:"+nonce+":end>>"

	got, err := diffPayload("noise\n> "+begin+body+end+"\ntrailer", nonce)
	if err != nil || string(got) != `{"before":"a?>","after":"b"}` {
		t.Errorf("framed: %q, %v", got, err)
	}

	for name, raw := range map[string]string{
		"no marker":     body,
		"truncated end": begin + body + "<<patrol-diff:" + nonce + ":en",
		"other nonce":   strings.ReplaceAll(begin+body+end, nonce, "fff"),
		"bad base64":    begin + "!!!" + end,
		"echoed source": diffCode([]byte(`{"nonce":"` + nonce + `"}`)),
	} {
		if _, err := diffPayload(raw, nonce); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestPreviewDiffRequestSize(t *testing.T) {
	t.Parallel()

	// The cmux CLI drops requests over 4 KB; the rest is room for its escaping.
	const limit = 3500

	var args []byte

	for _, r := range defaultDiffRoutes() {
		a, err := json.Marshal(map[string]any{
			"before": "http://localhost:65535/patrol", "after": "http://localhost:65534/patrol",
			routeKey: r, nonceKey: strings.Repeat("f", 2*diffNonceBytes), "layout": true,
		})
		if err != nil {
			t.Fatal(err)
		}

		if len(a) > len(args) {
			args = a
		}
	}

	// A path of a checkout as deep as macOS homes get, its file name as long as pairJobs make one.
	shot := "/Users/" + strings.Repeat("u", 60) + "/_work/issues/sweeps/i99999/pairs/mask-before-" + strings.Repeat("v", slugMax) + "-1280.png"

	pair, err := pairCode("http://localhost:65535/patrol", &pairJob{view: &pairView{route: "#/" + strings.Repeat("r", slugMax)},
		size: bridgeSize()}, shot, shot, strings.Repeat("f", 2*diffNonceBytes))
	if err != nil {
		t.Fatal(err)
	}

	code := diffCode(args)
	for name, c := range map[string]string{"diff": code, "pair": pair, "shift": scriptCode(preview.ShiftScript, args),
		"layout": scriptCode(preview.LayoutScript, nil), "layout boxes": scriptCode(preview.LayoutBoxesScript, nil),
		"layout lines": scriptCode(preview.LayoutLinesScript, nil)} {
		if len(c) > limit {
			t.Errorf("%s: %d bytes, want at most %d", name, len(c), limit)
		}
	}

	if !strings.HasSuffix(code, "("+string(args)+")") {
		t.Errorf("the code does not end with its args:\n%s", code)
	}

	if m := regexp.MustCompile(`(?m)^(?:\s|//).*$`).FindString(code); m != "" {
		t.Errorf("a comment or indented line: %q", m)
	}
}

func TestDiffScriptNamesWhatKeptChanging(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	long := strings.Repeat("x", 200)

	for name, c := range map[string]struct {
		tree  string
		wants []string
	}{
		"changing line": {`'main\n "rows ' + n + '"'`, []string{`- "rows 29"`, `+ "rows 30"`}},
		"far in a line": {`'main\n ` + long + `' + n`, []string{"x29\n", "x30\n"}},
		"added line":    {`'main' + '\n li'.repeat(n)`, []string{"- \n+ li\n"}},
		"loading line":  {`'main\n  "Loading…"'`, []string{`/patrol#/x "Loading…"`}},
		"fetch pending": {
			`f([{parentNode: {dataset: {fetching: '1'}}}], origin)`,
			[]string{`/patrol#/x "Loading…"`},
		},
		"loading phrase": {`'main\n "Loading the board…"'`, []string{`/patrol#/x "Loading the board…"`}},
	} {
		code := "let n = 0\nconst page = {setDefaultTimeout() {}, setDefaultNavigationTimeout() {}, goto: async () => {},\n" +
			"waitForTimeout: async () => { n++ },\n" +
			"locator: () => ({evaluateAll: async (f, origin) => origin && " + c.tree + "})}\n" +
			diffCode([]byte(`{"before":"`+diffMain+`","after":"`+diffNew+`","route":"#/x","nonce":"n"}`))
		cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
		cmd.Stdin = strings.NewReader(code)

		raw, err := cmd.CombinedOutput()
		if err == nil {
			t.Errorf("%s: settled\n%s", name, raw)
		}

		wantContains(t, string(raw), append(c.wants, "the page did not settle: "+diffMain+"#/x")...)
	}
}

// diffReplies is a stand-in that picks its answer by the route and frames it with the nonce it was given.
func diffReplies() string {
	enc := func(before, after string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(`{"before":"` + before + `","after":"` + after + `"}`))
	}

	long := make([]string, 100)
	for i := range long {
		long[i] = "line" + strconv.Itoa(i)
	}

	arm := func(route, then string) string { return `(*'"route":"` + route + `"'*) ` + then + ";;\n" }

	return `case "$*" in
(*prohibitedDomains*) echo '[]'; exit 0;;
(*page.close*) exit 1;;
esac
nonce=$(printf '%s' "$*" | grep -o '"nonce":"[0-9a-f]*"' | cut -d'"' -f4)
reply() { echo "<<patrol-diff:$nonce:begin>>$1<<patrol-diff:$nonce:end>>"; }
case "$*" in
` + arm("#/same", "reply "+enc("a", "a")) +
		arm("#/differs", "reply "+enc(`div\n old`, `div\n new\n `+strings.Join(long, `\n `))) +
		arm("#/empty", "reply "+enc("a", "")) +
		arm("#/boom", "echo boom >&2; exit 1") +
		`(*) printf 'garbage%.0s' $(seq 1 500);;
esac`
}

func TestPreviewDiffReport(t *testing.T) {
	t.Parallel()

	ctx, log := diffCmuxCtx(t, diffReplies())

	dir := t.TempDir()
	path := filepath.Join(dir, diffReportName)
	run := func(routes ...string) (stdout, report string, err error) {
		var out bytes.Buffer

		c := &PreviewDiff{Only: true, Out: dir, Before: diffMain, After: diffNew, Routes: routes}
		err = c.compare(ctx, diffLive, &out)

		file, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatal(rerr)
		}

		return out.String(), string(file), err
	}

	out, report, err := run("#/same")
	if err != nil || out != "1 routes: 1 same, 0 differs, 0 failed\n"+path+"\n" || report != "" {
		t.Errorf("all same: %v\n%s%s", err, out, report)
	}

	out, report, err = run("#/boom", "#/empty", "#/raw", "#/differs", "#/same")
	if !errors.Is(err, errPagesDiffer) {
		t.Errorf("error = %v", err)
	}

	wantContains(t, report,
		"failed #/boom\n", "boom", "failed #/empty\n", "the page is empty", "failed #/raw\n", "output: garbage",
		"differs #/differs\n  -  old\n  +  new\n", "  +  line99\n")

	if strings.Contains(report, "#/same") || strings.Contains(report, "more lines") {
		t.Errorf("report:\n%s", report)
	}

	want := sectionLines(report, "failed #/boom", "failed #/empty", "failed #/raw", "differs #/differs") +
		"5 routes: 1 same, 1 differs, 3 failed\n" + path + "\n"
	if out != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, want)
	}

	wantLocked(t, log)
	wantNoRetry(t, log, "#/boom")
}

// bySession is body with each call also logged to a file of dir named by its session.
func bySession(dir, body string) string {
	return `s=$(printf '%s' "$*" | sed -n 's/.*--session \([^ ]*\).*/\1/p' | head -n 1)
printf '%s\n' "$*" >> '` + dir + `'/"$s"
` + body
}

// wantSessions checks that n sessions were each locked before their first route and closed.
func wantSessions(t *testing.T, dir string, n int) {
	t.Helper()

	files, err := os.ReadDir(dir)
	if err != nil || len(files) != n {
		t.Fatalf("%d sessions, want %d: %v", len(files), n, err)
	}

	for _, f := range files {
		calls, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}

		got := replCalls(string(calls))
		if len(got) < 2 || got[0] != "lock" || got[len(got)-1] != "close" {
			t.Errorf("%s: calls = %q", f.Name(), got)
		}
	}
}

func TestPreviewDiffSessionsKeepTheReport(t *testing.T) {
	t.Parallel()

	slow := strings.Replace(diffReplies(), "case \"$*\" in\n(*'\"route\"",
		"case \"$*\" in\n(*'\"route\":\"#/differs?a\"'*) sleep 0.5 ;;\nesac\ncase \"$*\" in\n(*'\"route\"", 1)
	slow = strings.Replace(slow, `'"route":"#/differs"'`, `'"route":"#/differs?'`, 1)
	routes := []string{"#/differs?a", "#/boom", "#/same", "#/differs?b"}
	run := func(sessions int) (stdout, report, calls string) {
		calls = t.TempDir()
		ctx, _ := diffCmuxCtx(t, bySession(calls, slow))
		dir := t.TempDir()

		var out bytes.Buffer

		c := &PreviewDiff{Only: true, Sessions: sessions, Out: dir, Before: diffMain, After: diffNew, Routes: routes}
		if err := c.compare(ctx, diffLive, &out); !errors.Is(err, errPagesDiffer) {
			t.Fatalf("%d sessions: %v", sessions, err)
		}

		file, err := os.ReadFile(filepath.Join(dir, diffReportName))
		if err != nil {
			t.Fatal(err)
		}

		// The report's path and a failed attempt's times differ between runs.
		times := regexp.MustCompile(`session, \S+, \S+: `)

		return strings.ReplaceAll(out.String(), dir, ""), times.ReplaceAllString(string(file), "session: "), calls
	}

	out, report, _ := run(1)
	wantContains(t, report, "shared by 2 routes\n  #/differs?a\n  #/differs?b\n", "failed #/boom\n")

	out3, report3, calls := run(3)
	if out3 != out || report3 != report {
		t.Errorf("3 sessions:\n%s%s\nwant:\n%s%s", out3, report3, out, report)
	}

	wantSessions(t, calls, 3)

	mark := filepath.Join(t.TempDir(), "locked")
	ctx, log := diffCmuxCtx(t, `case "$*" in
(*'{lock: true}'*) [ -e '`+mark+`' ] && { echo 'locked out' >&2; exit 1; }; touch '`+mark+`';;
esac`)

	c := &PreviewDiff{Only: true, Sessions: 3, Before: diffMain, After: diffNew, Routes: routes}
	if err := c.compare(ctx, diffLive, io.Discard); err == nil {
		t.Error("no error on a failed second lock")
	}

	logged, _ := os.ReadFile(log)
	if got, want := replCalls(string(logged)), []string{"lock", "lock", "close"}; !slices.Equal(got, want) {
		t.Errorf("failed second lock: calls = %q, want %q", got, want)
	}
}

// wantNoRetry checks that route was evaled once and no fresh session ran.
func wantNoRetry(t *testing.T, log, route string) {
	t.Helper()

	calls, _ := os.ReadFile(log)
	if n := strings.Count(string(calls), `"route":"`+route+`"`); n != 1 || strings.Contains(string(calls), "-fresh") {
		t.Errorf("%s: %d evals\n%s", route, n, calls)
	}
}

func TestPreviewSelfDiffArgs(t *testing.T) {
	t.Parallel()

	ctx, log := diffCmuxCtx(t, "")

	for _, c := range []PreviewSelfDiff{{Routes: []string{"tasks"}}, {Only: true}} {
		if err := c.selfCompare(ctx, t.TempDir(), diffLive, nil, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v, want errUsage", c, err)
		}
	}

	if _, err := os.Stat(log); err == nil {
		t.Error("cmux ran on a refused argument")
	}
}

func TestPreviewSelfDiff(t *testing.T) {
	t.Parallel()

	ctx, log := diffCmuxCtx(t, diffReplies())

	var out bytes.Buffer

	c := &PreviewSelfDiff{Only: true, Routes: []string{"#/same"}}
	if err := c.selfCompare(ctx, t.TempDir(), diffLive, nil, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 3 || !strings.HasPrefix(lines[len(lines)-2], "1 sessions: ") ||
		lines[len(lines)-1] != "layout: 0 new breaches, 1 routes not measured" {
		t.Fatalf("output:\n%s", out.String())
	}

	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(lines[len(lines)-3])) })

	calls, _ := os.ReadFile(log)
	origins := regexp.MustCompile(`"(?:before|after)":"([^"]+)"`).FindAllStringSubmatch(string(calls), -1)

	if len(origins) != 2 || origins[0][1] != origins[1][1] {
		t.Fatalf("origins %q", origins)
	}

	if _, port, ok := loopbackPage(origins[0][1]); !ok || port == pagePort(diffLive) {
		t.Errorf("origin %q", origins[0][1])
	}

	ctx, log = diffCmuxCtx(t, "echo locked out >&2\nexit 1")

	if err := c.selfCompare(ctx, t.TempDir(), diffLive, nil, &bytes.Buffer{}); err == nil {
		t.Error("no error on a failed lock")
	}

	if calls, _ = os.ReadFile(log); strings.Contains(string(calls), `"route"`) {
		t.Error("a route ran after a failed lock")
	}
}

func TestPreviewSelfShift(t *testing.T) {
	t.Parallel()

	still := base64.RawURLEncoding.EncodeToString([]byte(`{"first":{"#a":[0,0,10,10]},"second":{"#a":[0,0,10,10]}}`))
	ctx, log := diffCmuxCtx(t, `case "$*" in
(*prohibitedDomains*) echo '[]'; exit 0;;
(*page.close*) exit 1;;
esac
nonce=$(printf '%s' "$*" | grep -o '"nonce":"[0-9a-f]*"' | cut -d'"' -f4)
case "$*" in
(*'"route":"#/still"'*) echo "<<patrol-diff:$nonce:begin>>`+still+`<<patrol-diff:$nonce:end>>";;
esac`)

	bad := &PreviewSelfShift{Routes: []string{"tasks"}}
	if err := bad.selfRead(ctx, t.TempDir(), diffLive, nil, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Errorf("%v, want errUsage", err)
	}

	if _, err := os.Stat(log); err == nil {
		t.Error("cmux ran on a refused argument")
	}

	var out bytes.Buffer

	c := &PreviewSelfShift{Routes: []string{"#/still"}}
	if err := c.selfRead(ctx, t.TempDir(), diffLive, nil, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}

	wantContains(t, out.String(), "1 routes: 0 shifted or failed\n", "1 sessions: ")

	calls, _ := os.ReadFile(log)

	origin := regexp.MustCompile(`"page":"([^"]+)"`).FindStringSubmatch(string(calls))
	if origin == nil {
		t.Fatalf("no page in\n%s", calls)
	}

	if _, port, ok := loopbackPage(origin[1]); !ok || port == pagePort(diffLive) {
		t.Errorf("origin %q", origin[1])
	}
}

var errUse = errors.New("use failed")

func TestPreviewSelfDiffStops(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		cancel bool
		err    error
	}{"success": {}, "error": {err: errUse}, "cancelled": {cancel: true, err: context.Canceled}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantFixturesStopped(t, tc.cancel, tc.err)
		})
	}
}

func wantGivenPage(t *testing.T, pageURL string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, pageURL, http.NoBody)
	if err != nil {
		t.Error(err)

		return
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)

		return
	}

	body, err := io.ReadAll(res.Body)
	if err = errors.Join(err, res.Body.Close()); err != nil {
		t.Error(err)
	}

	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "given-page") {
		t.Errorf("page %d %s", res.StatusCode, body)
	}
}

// wantFixturesStopped checks that the fixture server answers while use runs and is gone once use returned want.
func wantFixturesStopped(t *testing.T, cancelled bool, want error) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var addr string

	ui := fstest.MapFS{"index.html": {Data: []byte("<html><head></head><body>given-page</body></html>")}}

	err := withFixtures(ctx, t.TempDir(), ui, func(pageURL string) error {
		wantGivenPage(t, pageURL)

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, pageURL+"/api/board", http.NoBody)
		if err != nil {
			return err
		}

		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}

		if res.StatusCode != http.StatusOK {
			t.Errorf("status %d", res.StatusCode)
		}

		addr = req.URL.Host

		if cancelled {
			cancel()
		}

		return errors.Join(res.Body.Close(), want)
	})
	if !errors.Is(err, want) {
		t.Errorf("%v, want %v", err, want)
	}

	// A child forked by a parallel test holds the closed listener open until its exec.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		conn, derr := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if derr != nil {
			return
		}

		_ = conn.Close()

		if time.Now().After(deadline) {
			t.Errorf("%s still accepts connections", addr)

			return
		}
	}
}

// diffBreaks is diffReplies where the eval of #/once, #/read, #/thrice and #/always loses the socket 1, 1, 3 and 99
// times, and that of #/blank times out on about:blank once, counted in files under dir.
func diffBreaks(dir string) string {
	arm := func(name, broke string, times int) string {
		file := "'" + filepath.Join(dir, name) + "'"

		return `(*'"route":"#/` + name + `"'*) echo x >> ` + file + `
if [ $(wc -l < ` + file + `) -le ` + strconv.Itoa(times) + ` ]; then echo 'Error: ` + broke + `' >&2; exit 1; fi
reply ` + base64.RawURLEncoding.EncodeToString([]byte(`{"before":"a","after":"a"}`)) + ";;\n"
	}

	return strings.Replace(diffReplies(), "case \"$*\" in\n(*'\"route\"",
		"case \"$*\" in\n"+arm("once", diffSocketClosed, 1)+arm("read", diffSocketRead, 1)+
			arm("thrice", diffSocketClosed, 3)+arm("always", diffSocketClosed, 99)+
			arm("blank", `Timeout 15000ms exceeded while navigating to "about:blank"`, 1)+"(*'\"route\"", 1)
}

// checkAttempts checks the four attempts the report lists for #/always.
func checkAttempts(t *testing.T, report string) {
	t.Helper()

	// #/always: three same-session attempts, then the fresh one, each with its own time and duration.
	attempts := regexp.MustCompile(`(?m)^  attempt (\d), (same|fresh) session, (\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ), (\S+): (.*)$`).
		FindAllStringSubmatch(report, -1)
	if len(attempts) != 4 {
		t.Fatalf("attempts of #/always:\n%s", report)
	}

	unanswered := regexp.MustCompile(`route #/always: eval of \d+ bytes: `)

	for i, m := range attempts {
		kind := "same"
		if i == 3 {
			kind = "fresh"
		}

		if m[1] != strconv.Itoa(i+1) || m[2] != kind || !strings.Contains(m[5], "Socket closed before reply") ||
			!unanswered.MatchString(m[5]) {
			t.Errorf("attempt %d: %q", i+1, m[0])
		}
	}
}

func TestPreviewDiffRetry(t *testing.T) {
	t.Parallel()

	ctx, log := diffCmuxCtx(t, diffBreaks(t.TempDir()))

	var out bytes.Buffer

	dir := t.TempDir()
	routes := []string{"#/once", "#/read", "#/thrice", "#/always", "#/blank", "#/same"}
	c := &PreviewDiff{Only: true, Out: dir, Before: diffMain, After: diffNew, Routes: routes}

	if err := c.compare(ctx, diffLive, &out); !errors.Is(err, errPagesDiffer) {
		t.Errorf("error = %v", err)
	}

	wantContains(t, out.String(), "failed #/always line 1\n", "6 routes: 5 same, 0 differs, 1 failed\n")

	report, err := os.ReadFile(filepath.Join(dir, diffReportName))
	if err != nil {
		t.Fatal(err)
	}

	wantContains(t, string(report), "Socket closed before reply")

	checkAttempts(t, string(report))

	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	want := strings.Fields("lock once lock once read lock read thrice lock thrice lock thrice lock+ thrice+ close+ " +
		"always lock always lock always lock+ always+ close+ blank lock blank same close")
	if got := replCalls(string(calls)); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

// diffTimesOut is diffReplies where the eval of #/once times out once and those of #/always and #/later every time,
// and the script of #/gave gives up once.
func diffTimesOut(dir string) string {
	arm := func(name, broke string, times int) string {
		file := "'" + filepath.Join(dir, name) + "'"

		return `(*'"route":"#/` + name + `"'*) echo x >> ` + file + `
if [ $(wc -l < ` + file + `) -le ` + strconv.Itoa(times) + ` ]; then echo 'Error: ` + broke + `' >&2; exit 1; fi
reply ` + base64.RawURLEncoding.EncodeToString([]byte(`{"before":"a","after":"a"}`)) + ";;\n"
	}
	hung := replTimedOut + " after 60000ms"

	return strings.Replace(diffReplies(), "case \"$*\" in\n(*'\"route\"",
		"case \"$*\" in\n"+arm("once", hung, 1)+arm("always", hung, 99)+arm("later", hung, 99)+
			arm("gave", "gave up on data request "+diffNew+"#/gave", 1)+"(*'\"route\"", 1)
}

func TestPreviewDiffRetriesAfterSleep(t *testing.T) {
	t.Parallel()

	run := func(slept time.Duration, routes ...string) (stdout, report, calls string, err error) {
		ctx, log := diffCmuxCtx(t, diffTimesOut(t.TempDir()))
		dir := t.TempDir()

		var out bytes.Buffer

		c := &PreviewDiff{Only: true, Out: dir, Before: diffMain, After: diffNew, Routes: routes}
		c.slept = func(time.Time) time.Duration { return slept }
		err = c.compare(ctx, diffLive, &out)

		file, rerr := os.ReadFile(filepath.Join(dir, diffReportName))
		logged, lerr := os.ReadFile(log)

		if jerr := errors.Join(rerr, lerr); jerr != nil {
			t.Fatal(jerr)
		}

		return out.String(), string(file), string(logged), err
	}

	out, report, calls, err := run(9*time.Minute, "#/once", "#/always")
	if !errors.Is(err, errPagesDiffer) {
		t.Errorf("error = %v", err)
	}

	wantContains(t, out, "2 routes: 1 same, 0 differs, 1 failed\n")

	if n := strings.Count(report, ": the Mac slept for 9m0s during the eval: "); n != 1+diffRetries {
		t.Errorf("%d attempts name the sleep:\n%s", n, report)
	}

	want := strings.Fields("lock once lock once always lock always lock always close")
	if got := replCalls(calls); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}

	// A hung route passes in a fresh session; once such a retry hangs too, later ones are not retried.
	out, report, calls, _ = run(0, "#/once", "#/always", "#/later")
	wantContains(t, out, "3 routes: 1 same, 0 differs, 2 failed\n")
	wantContains(t, report, ": the eval hung past its 1m0s limit: a stuck cmux call, the session answers a trivial eval: ")

	want = strings.Fields("lock once lock+ once+ close+ always lock+ always+ close+ later close")
	if got := replCalls(calls); !slices.Equal(got, want) {
		t.Errorf("hung eval: calls = %q, want %q", got, want)
	}

	out, _, calls, _ = run(0, "#/gave")
	wantContains(t, out, "1 routes: 1 same, 0 differs, 0 failed\n")

	want = strings.Fields("lock gave lock+ gave+ close+ close")
	if got := replCalls(calls); !slices.Equal(got, want) {
		t.Errorf("given up: calls = %q, want %q", got, want)
	}
}

func TestSweepScriptsNameWhatHung(t *testing.T) {
	t.Parallel()

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("no node: %v", err)
	}

	diff := diffCode([]byte(`{"before":"` + diffMain + `","after":"` + diffNew + `","route":"#/x","nonce":"n"}`))
	shift := scriptCode(preview.ShiftScript, []byte(`{"page":"`+diffMain+`","route":"#/x","nonce":"n"}`))

	for name, c := range map[string]struct {
		script, slow, want string
		gotos              int
	}{
		"diff load":    {diff, "goto", "gave up on page load " + diffMain + "#/x", 1},
		"diff data":    {diff, "wait", "gave up on data request " + diffMain + "#/x", 3},
		"diff storage": {diff, "storage", "gave up on storage reset " + diffMain + "#/x", 1},
		"silent idb":   {diff, "idb", "<<patrol-diff:n:begin>>main<<patrol-diff:n:end>>", 6},
		"live idb": {diff, "live idb", strings.Repeat("create files\nclear files\nclose\n", 2) +
			"<<patrol-diff:n:begin>>main<<patrol-diff:n:end>>", 6},
		"shift load": {shift, "goto", "gave up on page load " + diffMain + "#/x", 2},
		"shift data": {shift, "wait", "gave up on data request " + diffMain + "#/x", 4},
	} {
		// The script's deadline is cut to 50ms, the storage reset's to 1ms; the slow call outlasts both.
		code := "const real = setTimeout\nglobalThis.setTimeout = (f, ms) => real(f, ms > 2000 ? 50 : 1)\nlet gotos = 0\n" +
			"globalThis.localStorage = globalThis.sessionStorage = {clear() {}}\n" +
			// The live stub fires its events once the script has set the handlers; the silent one never does.
			"const live = (r = {}, x = {objectStore: n => ({clear() { console.log('clear ' + n); queueMicrotask(() => x.oncomplete()) }})}) => (\n" +
			"r.result = {createObjectStore: n => console.log('create ' + n), transaction: () => x, close: () => console.log('close')},\n" +
			"queueMicrotask(() => { r.onupgradeneeded(); r.onsuccess() }), r)\n" +
			"globalThis.indexedDB = {open: () => '" + c.slow + "' === 'live idb' ? live() : {},\n" +
			"deleteDatabase: () => { throw Error('deleteDatabase') }}\n" +
			"const slow = what => what === '" + c.slow + "' && new Promise(r => real(r, 200))\n" +
			"const page = {setDefaultTimeout() {}, setDefaultNavigationTimeout() {},\n" +
			"goto: async url => { gotos++; if (url !== 'about:blank') await slow('goto') },\n" +
			"waitForTimeout: async () => { await slow('wait') },\n" +
			"locator: () => ({evaluateAll: async (f, origin) => origin ? 'main' :\n" +
			"(await ('" + c.slow + "'.endsWith('idb') ? f() : slow('storage')), {sections: {}, ids: {}, loading: true})})}\n" +
			"try {\n" + c.script + "\n} catch (e) { console.log(e.message) }\n" +
			"await new Promise(r => real(r, 600))\nconsole.log('gotos ' + gotos)"
		cmd := exec.CommandContext(t.Context(), node, "--input-type=module")
		cmd.Stdin = strings.NewReader(code)

		raw, err := cmd.CombinedOutput()
		if want := c.want + "\ngotos " + strconv.Itoa(c.gotos) + "\n"; err != nil || string(raw) != want {
			t.Errorf("%s: %v\n%s\nwant:\n%s", name, err, raw, want)
		}
	}
}

// replCalls is the locks, routes and page closes of a call log in order; `+` marks one of a fresh session.
func replCalls(log string) []string {
	var got []string

	fresh := ""

	re := regexp.MustCompile(`--session (\S+)|(\{lock: true\})|(await page\.close\(\))|"route":"#/(\w+)"`)
	for _, m := range re.FindAllStringSubmatch(log, -1) {
		switch {
		case m[1] != "":
			fresh = ""
			if strings.HasSuffix(m[1], "-fresh") {
				fresh = "+"
			}
		case m[2] != "":
			got = append(got, "lock"+fresh)
		case m[3] != "":
			got = append(got, "close"+fresh)
		default:
			got = append(got, m[4]+fresh)
		}
	}

	return got
}

// wantLocked checks that the call log locks every address of the live page.
func wantLocked(t *testing.T, log string) {
	t.Helper()

	calls, _ := os.ReadFile(log)
	for _, p := range livePagePatterns(diffLive) {
		if !strings.Contains(string(calls), `"`+p+`"`) {
			t.Errorf("the lock lacks %s", p)
		}
	}
}

func wantContains(t *testing.T, got string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

// sectionLines is the stdout lines naming each head at its line in report.
func sectionLines(report string, heads ...string) string {
	lines := strings.Split(report, "\n")

	var out strings.Builder

	for _, head := range heads {
		out.WriteString(head + " line " + strconv.Itoa(slices.Index(lines, head)+1) + "\n")
	}

	return out.String()
}

func TestPreviewDiffReportManyRoutes(t *testing.T) {
	t.Parallel()

	many := make([]string, 70)
	for i := range many {
		many[i] = "#/differs?n=" + strconv.Itoa(i)
	}

	var short bytes.Buffer

	count, err := reportRoutes(many, io.Discard, &short, func(string) (string, string, []diffHunk, error) {
		return diffDiffers, "", []diffHunk{{lines: slices.Repeat([]string{"+ " + strings.Repeat("x", 300)}, 100)}}, nil
	})
	if err != nil || count[diffDiffers] != len(many) || short.Len() > 4000 || strings.Contains(short.String(), "xxx") {
		t.Errorf("70 differing routes: %v, %d bytes\n%s", err, short.Len(), short.String())
	}
}

func TestPreviewDiffOut(t *testing.T) {
	t.Parallel()

	work := filepath.Join(resolvePath(t.TempDir()), "_work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(work, "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}

	for _, out := range []string{
		t.TempDir(), filepath.Dir(work), filepath.Join(work, "..", "x"), link, filepath.Join(link, "run"),
	} {
		if _, err := (&PreviewDiff{Out: out}).outDir(work); !errors.Is(err, errUsage) {
			t.Errorf("%s: %v, want errUsage", out, err)
		}
	}

	in := filepath.Join(work, "team", "designer", "runs", "s1")
	if got, err := (&PreviewDiff{Out: in}).outDir(work); err != nil || got != in {
		t.Errorf("under work: %q, %v", got, err)
	}
}

func TestPreviewDiffOutOfHeadlessRun(t *testing.T) {
	t.Parallel()

	root := resolvePath(t.TempDir())
	runs := filepath.Join(root, sandboxset.AgentDir("designer"), "runs")
	tasks := filepath.Join(root, "_work", "tasks")

	for _, dir := range []string{filepath.Join(runs, "ask-7"), filepath.Join(runs, "area-7"), tasks} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for link, to := range map[string]string{
		filepath.Join(runs, "ask-7", "out"): tasks,
		filepath.Join(runs, "ask-8"):        tasks,
	} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}

	check := func(name, out string, want error) {
		t.Helper()

		if err := (&PreviewDiff{Out: out}).runOut(root, name); !errors.Is(err, want) {
			t.Errorf("%s --out %s: %v, want %v", name, out, err, want)
		}
	}

	for _, kind := range []string{"ask", "area"} {
		name, own := kind+":designer:7", filepath.Join(runs, kind+"-7")
		check(name, own, nil)
		check(name, filepath.Join(own, "shots"), nil)

		for _, out := range []string{filepath.Join(runs, kind+"-9"), filepath.Dir(runs), runs, tasks} {
			check(name, resolvePath(out), errUsage)
		}

		check(kind+":designer", own, errUsage)
	}

	check("ask:designer:7", resolvePath(filepath.Join(runs, "ask-7", "out")), errUsage)
	check("ask:designer:8", resolvePath(filepath.Join(runs, "ask-8")), errUsage)
	check("item:5:designer:1", tasks, nil)
	check("", tasks, nil)
}

func TestPreviewDiffFailedLock(t *testing.T) {
	t.Parallel()

	ctx, log := diffCmuxCtx(t, "echo locked out >&2\nexit 1")

	var out bytes.Buffer

	err := (&PreviewDiff{Before: diffMain, After: diffNew}).compare(ctx, diffLive, &out)
	if err == nil || out.Len() != 0 {
		t.Errorf("a failed lock: %v\n%s", err, out.String())
	}

	if calls, _ := os.ReadFile(log); strings.Contains(string(calls), `"route"`) {
		t.Error("a route ran after a failed lock")
	}
}

func hunk(parent string, lines ...string) diffHunk { return diffHunk{parent: parent, lines: lines} }

func TestPreviewDiffReportShared(t *testing.T) {
	t.Parallel()

	counter := hunk("header", "- Your move 30", "+ Your move 31")
	routes := []string{"#/a", "#/b", "#/c", "#/d", "#/e"}
	byRoute := map[string][]diffHunk{
		"#/a": {counter, hunk("", "+ own a")},
		"#/b": {counter, counter, hunk("", "- own b")},             // an extra occurrence stays b's own
		"#/c": {hunk("other", "- Your move 30", "+ Your move 31")}, // the same lines under another parent
		"#/d": {counter},
		"#/e": nil,
	}

	var report, out bytes.Buffer

	count, err := reportRoutes(routes, &report, &out, func(route string) (string, string, []diffHunk, error) {
		if route == "#/e" {
			return diffFailed, "  attempt 1, same session, T, 1s: boom\n", nil, nil
		}

		return diffDiffers, "", byRoute[route], nil
	})
	if err != nil || count[diffDiffers] != 4 || count[diffFailed] != 1 {
		t.Fatalf("counts %v, %v", count, err)
	}

	got := report.String()
	if n := strings.Count(got, "Your move 31"); n != 3 {
		t.Errorf("the counter hunk is written %d times, want once shared, b's extra and c's own:\n%s", n, got)
	}

	wantContains(t, got, "shared by 3 routes\n  #/a\n  #/b\n  #/d\n  context: header\n  - Your move 30\n  + Your move 31\n",
		"differs #/a\n  + own a\n", "differs #/b\n  - Your move 30\n  + Your move 31\n  - own b\n",
		"differs #/c\n  - Your move 30\n", "failed #/e\n")

	if strings.Contains(got, "differs #/d") {
		t.Errorf("a route with only shared hunks has no section of its own:\n%s", got)
	}

	if want := sectionLines(got, "shared by 3 routes", "differs #/a", "differs #/b", "differs #/c", "failed #/e"); strings.ReplaceAll(want, "shared by 3 routes", "shared 3 routes") != out.String() {
		t.Errorf("stdout:\n%s\nwant lines:\n%s", out.String(), want)
	}
}

func TestPreviewDiffReportStopped(t *testing.T) {
	t.Parallel()

	var report, out bytes.Buffer

	count, err := reportRoutes([]string{"#/a", "#/b", "#/c"}, &report, &out, func(route string) (string, string, []diffHunk, error) {
		if route == "#/c" {
			return "", "", nil, errBoom
		}

		return diffDiffers, "", []diffHunk{hunk("", "+ "+route)}, nil
	})
	if !errors.Is(err, errBoom) || count[diffDiffers] != 2 {
		t.Fatalf("stopped: %v, %v", count, err)
	}

	wantContains(t, report.String(), "differs #/a\n  + #/a\n", "differs #/b\n  + #/b\n")

	file, err := os.Create(filepath.Join(t.TempDir(), diffReportName))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out.Reset()

	err = writeReport(ctx, file, &out, []string{"#/a"}, func(string) (string, string, []diffHunk, error) {
		return diffFailed, "boom", nil, nil
	})
	if !errors.Is(err, context.Canceled) || strings.Contains(out.String(), "routes:") {
		t.Errorf("a route that failed after the stop: %v %q", err, out.String())
	}
}

func TestLineDiffHunksAndParents(t *testing.T) {
	t.Parallel()

	a := strings.Split("root\n  a\n    x\n    y\n  b\n    z", "\n")
	b := strings.Split("root\n  a\n    x2\n    y\n  b\n    z\n    w", "\n")
	got := lineDiff(a, b)

	if len(got) != 2 || got[0].parent != "  a" || got[1].parent != "  b" || len(got[0].lines) != 2 {
		t.Fatalf("hunks %+v", got)
	}
}

func TestPreviewDiffRetryFailedRelock(t *testing.T) {
	t.Parallel()

	mark := filepath.Join(t.TempDir(), "mark")
	replies := strings.Replace(diffReplies(), "(*prohibitedDomains*) echo '[]'; exit 0;;",
		"(*prohibitedDomains*) if [ -e '"+mark+"' ]; then echo relock denied >&2; exit 1; fi; echo '[]'; exit 0;;", 1)
	replies = strings.Replace(replies, "case \"$*\" in\n(*'\"route\"",
		"case \"$*\" in\n(*'\"route\":\"#/relock\"'*) touch '"+mark+"'; echo 'Error: "+diffSocketClosed+"' >&2; exit 1;;\n(*'\"route\"", 1)
	ctx, _ := diffCmuxCtx(t, replies)

	dir := t.TempDir()
	c := &PreviewDiff{Only: true, Out: dir, Before: diffMain, After: diffNew, Routes: []string{"#/relock"}}

	if err := c.compare(ctx, diffLive, io.Discard); !errors.Is(err, errPagesDiffer) {
		t.Fatalf("error = %v", err)
	}

	report, err := os.ReadFile(filepath.Join(dir, diffReportName))
	if err != nil {
		t.Fatal(err)
	}

	lines := regexp.MustCompile(`(?m)^ {2}attempt \d, .*$`).FindAllString(string(report), -1)
	if len(lines) != 4 || !strings.Contains(lines[0], diffSocketClosed) || !strings.Contains(lines[1], "not locked out") ||
		!strings.Contains(lines[3], "fresh session") || !strings.Contains(lines[3], "not locked out") {
		t.Errorf("attempts:\n%s", report)
	}

	wantContains(t, lines[0], "route #/relock: eval of ")

	for _, line := range lines[1:] {
		wantContains(t, line, "route #/relock: page lock: ", "relock denied")
	}
}
