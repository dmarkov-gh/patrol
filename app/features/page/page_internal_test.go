package page

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/testkit"
	"patrol/internal/web"
	"patrol/sdk"
	"patrol/sdk/cmux"
)

// fakeHost is the core the module reads: the web server is real, the focus and the workspace routes are the test's.
type fakeHost struct {
	web    *web.Server
	board  *dashboard.Keeper
	routes map[string]string
	work   string

	mu    sync.Mutex
	focus string
	seq   int64
	exact bool

	captured   int
	captureErr error
}

func (h *fakeHost) CaptureProfile(context.Context) error {
	h.captured++

	return h.captureErr
}

func newFakeHost(srv *web.Server, routes map[string]string) *fakeHost {
	return &fakeHost{web: srv, board: dashboard.NewKeeper("", nil, nil), routes: routes}
}

func (*fakeHost) Store(string) *sdk.Store                       { return nil }
func (*fakeHost) CheckRegistry() *checks.Registry               { return nil }
func (*fakeHost) Ready(string) bool                             { return true }
func (*fakeHost) Failf(context.Context, string, string, ...any) {}
func (*fakeHost) Dismiss(string)                                {}
func (*fakeHost) Push(...string)                                {}
func (*fakeHost) RunNow(...string)                              {}
func (*fakeHost) ApplyChecks(context.Context, time.Time) error  { return nil }
func (h *fakeHost) Board() *dashboard.Keeper                    { return h.board }
func (*fakeHost) Workspace() string                             { return "P" }
func (h *fakeHost) Web() *web.Server                            { return h.web }
func (*fakeHost) KeyedLink(link string) string                  { return link }
func (*fakeHost) Stderr() io.Writer                             { return io.Discard }

func (h *fakeHost) WorkDir() string { return h.work }

func (h *fakeHost) RunDir() string { return h.work }

func (*fakeHost) BrowseTask(context.Context, string, string, string) error { return nil }

func (h *fakeHost) WorkspaceRoute(_ context.Context, workspace string) string {
	return h.routes[workspace]
}

func (h *fakeHost) Focused() (route string, seq int64, exact bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.focus, h.seq, h.exact
}

func (h *fakeHost) SetFocus(route string, exact bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.focus, h.exact = route, exact
	h.seq++
}

// newPage is the module over a fake host with the routes and srv, following the events of its own cmux module.
func newPage(srv *web.Server, routes map[string]string) (*Page, *fakeHost) {
	h := newFakeHost(srv, routes)

	return New(h, noCmux{}), h
}

// noCmux is a cmux module that sends no event.
type noCmux struct{}

func (noCmux) Subscribe([]string, func(context.Context, cmux.Signal)) {}
func (noCmux) CheckDock(context.Context, bool)                        {}

func selected(workspace string, seed bool) cmux.Signal {
	return cmux.Signal{Name: cmux.Selected, Workspace: workspace, Seed: seed}
}

// fakeCmux is a cmux that runs script after logging its call; ctx names it, and log is the call log.
func fakeCmux(t *testing.T, script string) (ctx context.Context, log string) {
	t.Helper()

	log = filepath.Join(t.TempDir(), "calls")
	body := "#!/bin/sh\nlog='" + log + "'\necho \"$*\" >> \"$log\"\n" + script + "exit 0\n"

	return testkit.FakeBin(t.Context(), t, "cmux", body), log
}

func TestPageEncodedRoutes(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"patrol/feature/claude%2Fpatrol":                "patrol/feature/claude/patrol",
		"patrol/record/session/area%3Ainspector%3A2208": "patrol/record/session/area:inspector:2208",
		"patrol/record/session/area%3ainspector%3a2208": "patrol/record/session/area:inspector:2208",
	} {
		pg, h := newPage(&web.Server{}, nil)

		for _, c := range pg.Module().Commands {
			if c.Name != dispatch.CmdPage {
				continue
			}

			if line, err := c.Line(map[string]json.RawMessage{"route": json.RawMessage(strconv.Quote(raw))}); err != nil || line != raw {
				t.Fatalf("page renders %q, %v from %s", line, err, raw)
			}
		}

		if err := pg.page(raw); err != nil {
			t.Fatal(err)
		}

		got := ""

		h.Board().View(func(b *dashboard.Board) { got = b.Page })

		if got != want {
			t.Errorf("Board page = %q for %s, want the decoded route %q", got, raw, want)
		}
	}

	pg, _ := newPage(&web.Server{}, nil)

	for _, raw := range []string{"patrol/a%20b", "patrol/a%zz"} {
		if err := pg.page(raw); err == nil {
			t.Errorf("page(%q) accepted", raw)
		}
	}
}

func TestSeedFocus(t *testing.T) {
	t.Parallel()

	pg, h := newPage(&web.Server{}, map[string]string{"ws": "chats", "P": "patrol"})
	ctx := t.Context()

	for _, c := range []struct {
		focused, start, want string
		bump                 bool
	}{
		{"ws", "", "chats", true},
		{"P", "", "patrol", true},
		{"P", "patrol", "patrol", false},
	} {
		h.SetFocus(c.start, true)

		_, before, _ := h.Focused()

		pg.onEvent(ctx, selected(c.focused, true))

		got, after, _ := h.Focused()
		if got != c.want {
			t.Errorf("focused %q: focus %q, want %q", c.focused, got, c.want)
		}

		if (after > before) != c.bump {
			t.Errorf("focused %q: focus seq %d -> %d, bump want %v", c.focused, before, after, c.bump)
		}
	}

	h.SetFocus("", false)
	pg.onEvent(ctx, selected("ws", true))

	_, seq, _ := h.Focused()

	pg.onEvent(ctx, selected("ws", true))

	if _, got, _ := h.Focused(); got != seq {
		t.Errorf("repeated seed: focus seq %d, want %d", got, seq)
	}

	pg.onEvent(ctx, selected("ws", false))

	if _, got, _ := h.Focused(); got != seq+1 {
		t.Errorf("repeated selected: focus seq %d, want %d", got, seq+1)
	}
}

func TestFollowPatrol(t *testing.T) {
	t.Parallel()

	ctx, pg, log := wideFixture(t, true, "")
	h, ok := pg.h.(*fakeHost)

	if !ok {
		t.Fatal("not the fake host")
	}

	h.routes = map[string]string{"P": "patrol"}

	pg.setWideHome("W")
	h.web.SetWideMode(true)
	h.SetFocus("task/X-1", true)

	_, before, _ := h.Focused()

	pg.onEvent(ctx, selected("P", false))

	if route, got, exact := h.Focused(); route != "patrol" || got != before+1 || exact {
		t.Errorf("patrol selected: focus %q seq %d exact %v, want patrol %d false", route, got, exact, before+1)
	}

	if calls, _ := os.ReadFile(log); strings.Contains(string(calls), "workspace.select") {
		t.Errorf("patrol selected: selected another workspace: %s", calls)
	}
}

func TestFollowUnowned(t *testing.T) {
	t.Parallel()

	pg, h := newPage(&web.Server{}, map[string]string{"P": "patrol"})

	h.SetFocus("task/X-1", true)

	_, before, _ := h.Focused()

	pg.onEvent(t.Context(), selected("T", false))

	if route, got, _ := h.Focused(); route != "task/X-1" || got != before {
		t.Errorf("unowned selected: focus %q seq %d, want task/X-1 %d", route, got, before)
	}
}

func TestShowSetsExactFocus(t *testing.T) {
	t.Parallel()

	pg, h := newPage(&web.Server{}, map[string]string{"P": "patrol"})

	pg.onEvent(t.Context(), selected("P", false))

	_, before, exact := h.Focused()
	if exact {
		t.Fatal("follow set exact")
	}

	if err := pg.show("task/K"); err != nil {
		t.Fatal(err)
	}

	if route, seq, exact := h.Focused(); route != "task/K" || seq != before+1 || !exact {
		t.Errorf("focus %q #%d exact %v, want task/K #%d true", route, seq, exact, before+1)
	}

	pg.onEvent(t.Context(), selected("P", false))

	if _, _, exact := h.Focused(); exact {
		t.Error("follow after show left exact set")
	}
}

func TestWide(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, listed string
		creates      bool
	}{
		{"created", "", true},
		{"reused", `,{"id":"W","title":"patrol wide"}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := fakeCmux(t, `case "$*" in
new-workspace*) echo 'OK workspace:2';;
'--json workspace list')
  n=''
  grep -q new-workspace "$log" && n=',{"id":"W","ref":"workspace:2","title":"patrol wide"}'
  echo '{"workspaces":[{"id":"P","title":"patrol"}`+c.listed+`'"$n"']}';;
*browser.tab.list*) echo '{"tabs":[]}';;
*surface.list*) echo '{"surfaces":[]}';;
esac
`)

			srv, err := web.New(&web.Config{}, nil)
			if err != nil {
				t.Fatal(err)
			}

			pg, _ := newPage(srv, nil)

			if err := pg.wide(ctx, "steward"); err != nil {
				t.Fatal(err)
			}

			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "new-workspace --name "+wideTitle) != c.creates {
				t.Errorf("created want %v: %s", c.creates, calls)
			}

			for _, want := range []string{`workspace.select {"workspace_id":"W"}`, "surface.create", "#/steward"} {
				if !strings.Contains(string(calls), want) {
					t.Errorf("calls lack %q: %s", want, calls)
				}
			}

			if !srv.WideMode() || pg.wideHome() != "W" {
				t.Errorf("mode %v, home %q; want on in W", srv.WideMode(), pg.wideHome())
			}
		})
	}
}

func TestKit(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, "[ \"$2\" = browser.tab.list ] && echo '{\"tabs\":[]}'\n[ \"$2\" = surface.list ] && echo '{\"surfaces\":[]}'\n")

	srv, err := web.New(&web.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	pg, _ := newPage(srv, nil)

	if err := pg.kit(ctx, "patrol/feature/page/ui-kit/components/rows?x"); err == nil {
		t.Error("a bad route accepted")
	}

	if err := pg.kit(ctx, "patrol/feature/page/ui-kit/components/rows"); err != nil {
		t.Fatal(err)
	}

	calls, _ := os.ReadFile(log)

	opened := regexp.MustCompile(`surface\.create .*/patrol\?in=cmux\\u0026kit\\u0026k=[0-9a-f]+#/patrol/feature/page/ui-kit/components/rows"`)
	if !opened.Match(calls) {
		t.Errorf("kit tab not opened: %s", calls)
	}

	if strings.Contains(string(calls), `wide`) {
		t.Errorf("kit touched the wide tab: %s", calls)
	}

	if srv.WideMode() || pg.wideHome() != "" {
		t.Error("kit turned wide mode on")
	}
}

// closeCall is the logged cmux call that closes a workspace, up to its id.
const closeCall = "workspace close --workspace "

// wideFixture fakes cmux with two `patrol wide` workspaces holding one wide tab, or none when tabs is false, and
// failing every call on the workspace W with fail when set; it returns the context that names the fake and the call log.
func wideFixture(t *testing.T, tabs bool, fail string) (ctx context.Context, pg *Page, log string) {
	t.Helper()

	list := `{"tabs":[]}`
	if tabs {
		list = `{"tabs":[{"id":"b","url":"http:///patrol?in=cmux&wide#/steward"}]}`
	}

	var script string
	if fail != "" {
		script = "case \"$*\" in *'\"W\"'*|*'--workspace W '*) echo 'Error: " + fail + "' >&2; exit 1;; esac\n"
	}

	ctx, log = fakeCmux(t, script+"[ \"$2\" = browser.tab.list ] && echo '"+list+"'\n"+
		"[ \"$2 $3\" = 'workspace list' ] && echo '{\"workspaces\":[{\"id\":\"P\",\"title\":\"patrol\"},"+
		"{\"id\":\"W\",\"title\":\"patrol wide\"},{\"id\":\"V\",\"title\":\"patrol wide\"}]}'\n")
	pg, _ = newPage(&web.Server{}, nil)

	return ctx, pg, log
}

func TestWideClose(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, fail, want string }{
		{"closed", "", ""},
		{"one already gone", "not_found: Workspace not found", ""},
		{"cmux failure", "internal: boom", "boom"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, pg, log := wideFixture(t, true, c.fail)
			srv := pg.h.Web()

			if err := pg.wideClose(ctx, "steward"); err == nil {
				t.Error("a route accepted")
			}

			pg.setWideHome("W")
			srv.SetWideMode(true)
			srv.ReportWide("ab1", "reviews/4")

			err := pg.wideClose(ctx, "")
			if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want %q", err, c.want)
			}

			calls, _ := os.ReadFile(log)
			if !strings.Contains(string(calls), closeCall+"V") ||
				strings.Contains(string(calls), "--workspace P") || strings.Contains(string(calls), "new-workspace") {
				t.Errorf("calls: %s", calls)
			}

			if srv.WideMode() || srv.WideRoute() != "" || pg.wideHome() != "" {
				t.Error("wide kept after close")
			}
		})
	}
}

func TestRestoreWide(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name   string
		tabs   bool
		home   string
		closes []string
	}{
		{"tab left open", true, "W", []string{"V"}},
		{"no tab", false, "", []string{"W", "V"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, pg, log := wideFixture(t, c.tabs, "")

			pg.restoreWide(ctx)

			if pg.wideHome() != c.home || pg.h.Web().WideMode() != (c.home != "") {
				t.Errorf("home %q, mode %v; want %q", pg.wideHome(), pg.h.Web().WideMode(), c.home)
			}

			calls, _ := os.ReadFile(log)
			for _, ws := range []string{"P", "W", "V"} {
				closed := strings.Contains(string(calls), closeCall+ws)
				if closed != slices.Contains(c.closes, ws) {
					t.Errorf("%s closed %v: %s", ws, closed, calls)
				}
			}
		})
	}
}

func TestDropGoneWide(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, fail   string
		tabs         bool
		keeps, close bool
	}{
		{"tab open", "", true, true, false},
		{"tab closed by hand", "", false, false, true},
		{"workspace closed", "not_found: Workspace not found", false, false, false},
		{"cmux failure", "internal: boom", false, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, pg, log := wideFixture(t, c.tabs, c.fail)

			pg.setWideHome("W")
			pg.h.Web().SetWideMode(true)
			pg.onEvent(ctx, cmux.Signal{Name: cmux.SurfaceClosed, Workspace: "W"})

			if pg.h.Web().WideMode() != c.keeps || (pg.wideHome() == "W") != c.keeps {
				t.Errorf("mode %v, home %q; want kept %v", pg.h.Web().WideMode(), pg.wideHome(), c.keeps)
			}

			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), closeCall+"W") != c.close {
				t.Errorf("close want %v: %s", c.close, calls)
			}
		})
	}
}

func TestDumpPath(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	for arg, want := range map[string]string{
		"":                                filepath.Join(work, "issues", "dump.json"),
		work + "/a.json":                  filepath.Join(work, "a.json"),
		work + "/x/../team/d/runs/1.json": filepath.Join(work, "team", "d", "runs", "1.json"),
		"a.json":                          "",
		work + "/../a.json":               "",
		work + "/a.txt":                   "",
		"/tmp/a.json":                     "",
	} {
		got, err := dumpPath(work, arg)
		if (err == nil) != (want != "") || got != want && want != "" {
			t.Errorf("%q: %q, %v; want %q", arg, got, err, want)
		}
	}
}

func TestDumpCommand(t *testing.T) {
	t.Parallel()

	srv, err := web.New(&web.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	srv.OnDashboard(func(web.Want) web.Dashboard { return web.Dashboard{Token: "secret"} }, func(string, string, string) {})

	pg, h := newPage(srv, nil)
	h.work = t.TempDir()

	if err = pg.dump(t.Context(), ""); err != nil {
		t.Fatal(err)
	}

	d, err := web.ReadDump(filepath.Join(h.work, "issues", "dump.json"))
	if err != nil {
		t.Fatal(err)
	}

	if d.Board.Token != "" {
		t.Errorf("the dump holds the token %q", d.Board.Token)
	}

	bare, hb := newPage(nil, nil)
	hb.work = t.TempDir()

	if err = bare.dump(t.Context(), ""); err == nil {
		t.Error("a dump without a web server succeeded")
	}

	if _, err = os.Stat(filepath.Join(hb.work, "issues", "dump.json")); err == nil {
		t.Error("a failed dump left a file")
	}
}

func TestProfileCaptureCommand(t *testing.T) {
	t.Parallel()

	pg, h := newPage(&web.Server{}, nil)
	h.captureErr = errors.New("busy")
	cmds := pg.Module().Commands

	i := slices.IndexFunc(cmds, func(c sdk.Command) bool { return c.Name == sdk.CmdProfileCapture })
	if i < 0 {
		t.Fatal("no profile-capture command")
	}

	if _, err := cmds[i].Run(t.Context(), ""); !errors.Is(err, h.captureErr) || h.captured != 1 {
		t.Errorf("run = %v after %d captures, want the host's error after one", err, h.captured)
	}
}

func TestCheckWebURL(t *testing.T) {
	t.Parallel()

	for arg, ok := range map[string]bool{
		"https://gitlab.example/x/-/merge_requests/1": true,
		"http://example.com":                          true,
		"file:///etc/passwd":                          false,
		"javascript:alert(1)":                         false,
		"https://":                                    false,
		"https:///path":                               false,
		"https://a b":                                 false,
	} {
		if err := checkWebURL(arg); (err == nil) != ok {
			t.Errorf("%q: %v", arg, err)
		}
	}
}
