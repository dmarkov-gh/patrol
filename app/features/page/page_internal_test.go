package page

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/web"
	"patrol/sdk"
	"patrol/sdk/cmux"
	"patrol/sdk/sdktest"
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

	db     *sql.DB
	pushed []string
}

func (h *fakeHost) CaptureProfile(context.Context) error {
	h.captured++

	return h.captureErr
}

func newFakeHost(srv *web.Server, routes map[string]string) *fakeHost {
	return &fakeHost{web: srv, board: dashboard.NewKeeper("", nil, nil), routes: routes}
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore(Name, h.db)
}
func (*fakeHost) CheckRegistry() *checks.Registry               { return nil }
func (*fakeHost) Ready(string) bool                             { return true }
func (*fakeHost) Failf(context.Context, string, string, ...any) {}
func (*fakeHost) Dismiss(string)                                {}
func (h *fakeHost) Push(keys ...string)                         { h.pushed = append(h.pushed, keys...) }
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
		"patrol/feature/claude%2Fpatrol":                           "patrol/feature/claude/patrol",
		"patrol/record/session/area%3Ainspector%3A2208":            "patrol/record/session/area:inspector:2208",
		"patrol/record/session/area%3ainspector%3a2208":            "patrol/record/session/area:inspector:2208",
		"patrol/feature/events/calls/kind%3Dgit%26status%3Dfailed": "patrol/feature/events/calls/kind=git&status=failed",
		"patrol/feature/events/calls/session%3Ditem%253A7":         "patrol/feature/events/calls/session=item%3A7",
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

		if err := pg.page(t.Context(), raw); err != nil {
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
		if err := pg.page(t.Context(), raw); err == nil {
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

	for _, c := range []struct {
		name, workspace   string
		bridgeTab, noDock bool
		want              string
	}{
		{"Lookout", "P", false, false, "patrol"},
		{"Bridge tab behind the Dock", "P", true, false, "patrol"},
		{"Bridge", "P", true, true, "task/X-1"},
		{"session's workspace in Bridge", "S", true, true, "task/X-1"},
	} {
		pg, h := newPage(&web.Server{}, map[string]string{"P": "patrol", "S": "task/X-2"})

		h.Board().Update(func(b *dashboard.Board) { b.BridgeTab, b.NoDockPage = c.bridgeTab, c.noDock })
		h.SetFocus("task/X-1", true)

		_, before, _ := h.Focused()

		pg.onEvent(t.Context(), selected(c.workspace, false))

		route, got, _ := h.Focused()
		if route != c.want || (got > before) != (c.want == "patrol") {
			t.Errorf("%s: focus %q seq %d -> %d, want %q", c.name, route, before, got, c.want)
		}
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

// bridgeFixture fakes cmux with patrol's workspace P holding a Bridge tab on steward, or none when tab is false, and
// failing every tab list with fail when set; it returns the context that names the fake and the call log.
func bridgeFixture(t *testing.T, tab bool, fail string) (ctx context.Context, pg *Page, h *fakeHost, log string) {
	t.Helper()

	srv, err := web.New(&web.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	listed := func(id string) string {
		return `{"tabs":[{"id":"` + id + `","url":"` + srv.DashboardURL() + `?in=cmux&bridge#/steward"}]}`
	}

	list, loaded := `{"tabs":[]}`, listed("nb")
	if tab {
		list, loaded = listed("b"), listed("b")
	}

	var script string
	if fail != "" {
		script = "[ \"$2\" = browser.tab.list ] && echo 'Error: " + fail + "' >&2 && exit 1\n"
	}

	// A new tab is listed under its URL once `$log.loaded` exists.
	ctx, log = fakeCmux(t, script+"[ \"$2\" = browser.tab.list ] && { l='"+list+"'; [ -f \"$log.loaded\" ] && l='"+loaded+
		"'; echo \"$l\"; }\n"+
		// A new tab is listed only once it is created.
		"[ \"$2\" = surface.list ] && { s=; "+
		"grep -q '^new-surface' \"$log\" && s='{\"id\":\"nd\",\"type\":\"browser\",\"dock_scope\":\"workspace\"}'; "+
		"grep -q '^rpc surface.create' \"$log\" && s='{\"id\":\"nb\",\"type\":\"browser\"}'; "+
		"echo \"{\\\"surfaces\\\":[$s]}\"; }\n")
	pg, h = newPage(srv, nil)

	return ctx, pg, h, log
}

func bridgeTab(h *fakeHost) bool {
	on := false

	h.Board().View(func(b *dashboard.Board) { on = b.BridgeTab })

	return on
}

func bridgeSurface(h *fakeHost) string {
	id := ""

	h.Board().View(func(b *dashboard.Board) { id = b.BridgeSurface })

	return id
}

func TestBridge(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, opens, focused string
		tab                  bool
	}{
		{"opened", "surface.create", "nb", false},
		{"reused", "browser.navigate", "b", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, pg, h, log := bridgeFixture(t, c.tab, "")

			if err := pg.bridge(ctx, "tasks?x"); err == nil {
				t.Error("a bad route accepted")
			}

			if err := pg.bridge(ctx, "issues/issue/7%23issue-diff"); err != nil {
				t.Fatal(err)
			}

			calls, _ := os.ReadFile(log)
			for _, want := range []string{`workspace.select {"workspace_id":"P"}`, c.opens, `?in=cmux\u0026bridge`,
				"#/issues/issue/7%23issue-diff", "right-sidebar hide",
				`surface.focus {"surface_id":"` + c.focused + `","workspace_id":"P"}`} {
				if !strings.Contains(string(calls), want) {
					t.Errorf("calls lack %q: %s", want, calls)
				}
			}

			if c.tab && strings.Contains(string(calls), "surface.create") {
				t.Errorf("a second Bridge tab opened: %s", calls)
			}

			if !bridgeTab(h) {
				t.Error("the board lacks the Bridge tab")
			}

			if c.tab {
				checkBridgeBack(ctx, t, pg, h, log)
			} else {
				checkFocusOnLoad(ctx, t, pg, log, `surface.focus {"surface_id":"nb","workspace_id":"P"}`)
			}
		})
	}

	t.Run("panel dock before the load", func(t *testing.T) {
		t.Parallel()

		ctx, pg, _, log := bridgeFixture(t, false, "")

		if err := pg.bridge(ctx, ""); err != nil {
			t.Fatal(err)
		}

		if err := pg.panel(ctx, "dock"); err != nil {
			t.Fatal(err)
		}

		checkFocusOnLoad(ctx, t, pg, log, "")
	})
}

// checkFocusOnLoad reports a page before and twice after the new Bridge tab loads; want is the one focus call, or none.
func checkFocusOnLoad(ctx context.Context, t *testing.T, pg *Page, log, want string) {
	t.Helper()

	if err := os.Truncate(log, 0); err != nil {
		t.Fatal(err)
	}

	for i := range 3 {
		if i == 1 {
			if err := os.WriteFile(log+".loaded", nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}

		if err := pg.page(ctx, "issues"); err != nil {
			t.Fatal(err)
		}

		calls, _ := os.ReadFile(log)
		if i == 0 && strings.Contains(string(calls), "surface.focus") {
			t.Errorf("focused before the tab was listed: %s", calls)
		}
	}

	calls, _ := os.ReadFile(log)

	n := 0
	if want != "" {
		n = 1
	}

	if strings.Count(string(calls), "surface.focus") != n || !strings.Contains(string(calls), want) {
		t.Errorf("want focus %q once: %s", want, calls)
	}
}

// checkBridgeBack reports the Bridge tab's page, then returns to that tab with no route.
func checkBridgeBack(ctx context.Context, t *testing.T, pg *Page, h *fakeHost, log string) {
	t.Helper()

	if err := pg.page(ctx, "issues"); err != nil {
		t.Fatal(err)
	}

	if got := bridgeSurface(h); got != "b" {
		t.Errorf("Bridge surface %q after the tab's page report, want b", got)
	}

	if err := os.Truncate(log, 0); err != nil {
		t.Fatal(err)
	}

	if err := pg.bridge(ctx, ""); err != nil {
		t.Fatal(err)
	}

	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "surface.focus") || strings.Contains(string(calls), "browser.navigate") {
		t.Errorf("no route must focus the tab without navigating it: %s", calls)
	}
}

// hidingDock is a cmux module whose Dock check finds the Dock hidden.
type hidingDock struct{ h *fakeHost }

func (hidingDock) Subscribe([]string, func(context.Context, cmux.Signal)) {}
func (d hidingDock) CheckDock(context.Context, bool) {
	d.h.Board().Update(func(b *dashboard.Board) { b.NoDockPage = true })
}

func TestBridgeKeepsRouteOnSelect(t *testing.T) {
	t.Parallel()

	srv, err := web.New(&web.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	selectedAt, release := filepath.Join(dir, "selected"), filepath.Join(dir, "release")
	ctx, _ := fakeCmux(t, "[ \"$2\" = workspace.select ] && touch '"+selectedAt+"' && "+
		"while [ ! -f '"+release+"' ]; do sleep 0.01; done\n"+
		"[ \"$2\" = browser.tab.list ] && echo '{\"tabs\":[]}'\n")
	h := newFakeHost(srv, map[string]string{"P": "patrol"})
	pg := New(h, hidingDock{h})

	h.SetFocus("task/X-1", true)

	done := make(chan error, 1)

	go func() { done <- pg.bridge(ctx, "task/X-1") }()

	testkit.Eventually(t, "workspace.select", func() bool {
		_, err := os.Stat(selectedAt)

		return err == nil
	})
	pg.onEvent(ctx, selected("P", false))

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if testkit.Await(t, "bridge", done) {
		if route, _, _ := h.Focused(); route != "task/X-1" {
			t.Errorf("focus %q after selecting P mid-bridge, want task/X-1", route)
		}
	}
}

// checkDockRekey looks out to a Dock that already holds the page and checks whether its tab is navigated to a keyed URL.
func checkDockRekey(t *testing.T, bridged bool, route, want string) {
	t.Helper()

	srv, err := web.New(&web.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	list := `{"surfaces":[{"id":"d","type":"browser","dock_scope":"workspace","url":"` +
		srv.DashboardURL() + `?in=cmux#/issues"}]}`
	ctx, log := fakeCmux(t, "[ \"$2\" = surface.list ] && echo '"+list+"'\n"+
		"[ \"$2\" = browser.tab.list ] && echo '{\"tabs\":[]}'\n")
	pg, h := newPage(srv, nil)
	h.Board().Update(func(b *dashboard.Board) { b.BridgeTab = bridged })

	if err := pg.lookout(ctx, route); err != nil {
		t.Fatal(err)
	}

	calls, _ := os.ReadFile(log)
	_, params, navigated := strings.Cut(string(calls), "browser.navigate ")
	params, _, _ = strings.Cut(params, "\n")

	if navigated != bridged || strings.Contains(string(calls), "new-surface") {
		t.Fatalf("navigated %v, want %v: %s", navigated, bridged, calls)
	}

	if !strings.Contains(string(calls), `surface.focus {"surface_id":"d"}`) {
		t.Errorf("the Dock tab is not focused: %s", calls)
	}

	if bridged && (!strings.Contains(params, `"surface_id":"d"`) || !strings.Contains(params, "k=") ||
		!strings.Contains(params, want+`"`)) {
		t.Errorf("not a keyed URL with its route: %s", params)
	}
}

func TestLookout(t *testing.T) {
	t.Parallel()

	ctx, pg, h, log := bridgeFixture(t, true, "")
	h.Board().Update(func(b *dashboard.Board) { b.BridgeTab, b.BridgeSurface = true, "b" })

	if err := pg.lookout(ctx, "a b"); err == nil {
		t.Error("a bad route accepted")
	}

	if err := pg.lookout(ctx, "task/X-1"); err != nil {
		t.Fatal(err)
	}

	if route, _, exact := h.Focused(); route != "task/X-1" || !exact {
		t.Errorf("focus %q exact %v, want task/X-1 exact", route, exact)
	}

	calls, _ := os.ReadFile(log)
	for _, want := range []string{"right-sidebar set dock", "new-surface --type browser --placement dock --workspace P",
		"#/task/X-1 --focus false"} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("calls lack %q: %s", want, calls)
		}
	}

	_, after, _ := strings.Cut(string(calls), "new-surface --type browser --placement dock")
	if !strings.Contains(after, `surface.close {"surface_id":"b","workspace_id":"P"}`) || bridgeTab(h) || bridgeSurface(h) != "" {
		t.Errorf("the Bridge tab stays open: %s", calls)
	}

	if _, closed, _ := strings.Cut(after, "surface.close"); !strings.Contains(closed, `surface.focus {"surface_id":"nd"}`) {
		t.Errorf("the new Dock tab is not focused after the Bridge tab closes: %s", calls)
	}

	for _, c := range []struct {
		bridged     bool
		route, want string
	}{
		{true, "", "#/issues"},
		{true, "task/X-1", "#/task/X-1"},
		{false, "task/X-1", ""},
	} {
		t.Run(fmt.Sprintf("Dock tab, Bridge %v, route %q", c.bridged, c.route), func(t *testing.T) {
			t.Parallel()
			checkDockRekey(t, c.bridged, c.route, c.want)
		})
	}

	for _, c := range []struct {
		name, fail string
		kept       bool
	}{
		{name: "no tab"},
		{name: "workspace gone", fail: "not_found"},
		{name: "cmux fails", fail: "internal: boom", kept: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, pg, h, log := bridgeFixture(t, false, c.fail)
			h.Board().Update(func(b *dashboard.Board) { b.BridgeTab = true })

			if err := pg.panel(ctx, "dock"); (err != nil) != c.kept {
				t.Errorf("error %v, want one %v", err, c.kept)
			}

			if bridgeTab(h) != c.kept {
				t.Errorf("Bridge tab flag %v, want %v", bridgeTab(h), c.kept)
			}

			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "surface.close") {
				t.Errorf("closed a tab: %s", calls)
			}

			if strings.Contains(string(calls), "surface.focus") {
				t.Errorf("panel dock took the focus: %s", calls)
			}
		})
	}
}

func TestBridgeTabFollowsCmux(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, fail string
		tab, was   bool
		want       bool
	}{
		{"tab left open", "", true, false, true},
		{"tab closed", "", false, true, false},
		{"workspace closed", "not_found: Workspace not found", false, true, false},
		{"cmux failure", "internal: boom", false, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			for _, check := range []func(context.Context, *Page){
				func(ctx context.Context, pg *Page) { pg.checkBridge(ctx) },
				func(ctx context.Context, pg *Page) {
					pg.onEvent(ctx, cmux.Signal{Name: cmux.SurfaceClosed, Workspace: "P"})
				},
				func(ctx context.Context, pg *Page) { pg.onEvent(ctx, cmux.Signal{Name: cmux.WorkspaceClosed}) },
			} {
				ctx, pg, h, _ := bridgeFixture(t, c.tab, c.fail)

				was := ""
				if c.was {
					was = "old"
				}

				h.Board().Update(func(b *dashboard.Board) { b.BridgeTab, b.BridgeSurface = c.was, was })

				check(ctx, pg)

				if bridgeTab(h) != c.want {
					t.Errorf("Bridge tab %v, want %v", bridgeTab(h), c.want)
				}

				want := ""

				switch {
				case c.tab:
					want = "b"
				case c.want:
					want = was
				}

				if got := bridgeSurface(h); got != want {
					t.Errorf("Bridge surface %q, want %q", got, want)
				}
			}
		})
	}
}

func TestKit(t *testing.T) {
	t.Parallel()

	ctx, log := fakeCmux(t, "[ \"$2\" = browser.tab.list ] && echo '{\"tabs\":[]}'\n[ \"$2\" = surface.list ] && { s=; "+
		"grep -q '^rpc surface.create' \"$log\" && s='{\"id\":\"k\",\"type\":\"browser\"}'; echo \"{\\\"surfaces\\\":[$s]}\"; }\n")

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

	if strings.Contains(string(calls), `bridge`) || strings.Contains(string(calls), "right-sidebar") {
		t.Errorf("kit touched the Bridge tab or the Dock: %s", calls)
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

func TestTextSize(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	pg, h := newPage(&web.Server{}, nil)
	h.db = db
	m := pg.Module()

	i := slices.IndexFunc(m.Commands, func(c sdk.Command) bool { return c.Name == CmdTextSize })
	if i < 0 {
		t.Fatal("no text-size command")
	}

	shown := func() string {
		v, err := m.Sections[0].Build(t.Context())
		view, ok := v.(*TextSizeView)

		if err != nil || !ok {
			t.Fatalf("section = %v, %v", v, err)
		}

		return view.Size
	}

	if got := shown(); got != "default" {
		t.Errorf("no row shows %q, want default", got)
	}

	for _, size := range []string{"large", "larger"} {
		if _, err := m.Commands[i].Run(t.Context(), size); err != nil {
			t.Fatal(err)
		}

		if got := shown(); got != size {
			t.Errorf("shows %q, want %q", got, size)
		}
	}

	if !slices.Equal(h.pushed, []string{"text_size", "text_size"}) {
		t.Errorf("pushed %v", h.pushed)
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
