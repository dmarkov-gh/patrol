// Package page is the page feature: the web server's loop, the page's commands, the Bridge and kit tabs, and the focus
// that follows the workspace on screen through the cmux events.
package page

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"patrol/sdk"
	"patrol/sdk/cmux"
	"patrol/sdk/disk"
	"patrol/sdk/lifecycle"
	"patrol/sdk/page"
	"patrol/sdk/paths"
)

// Name is the page feature; classProfiles is its reclaim class.
const (
	Name          = "page"
	classProfiles = "profiles"
)

const (
	parentApp     = "app"
	needCmux      = "cmux"
	agentDesigner = "designer"
	agentKeeper   = "keeper"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 100

	chats := []string{sdk.GrantSession(sdk.SessionAgentChat)}

	return sdk.Entry{
		Caps:   []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:  order,
		Class:  sdk.ClassCore,
		What:   "The page: served and pushed to the browser",
		Icon:   sdk.IconLayoutDashboard,
		Parent: parentApp,
		Needs:  []string{needCmux},
		Expert: agentDesigner,
		Deep:   336 * time.Hour,
		Pages:  []string{"ui-kit"},
		Grants: []sdk.Grant{{Verb: "page view", To: chats}, {Verb: Name, Group: true, To: chats}},
	}
}

var (
	taskKey     = regexp.MustCompile(`^` + sdk.TaskKey + `$`)
	workspaceID = regexp.MustCompile(`^[0-9A-Fa-f-]{36}$`)
	webURL      = regexp.MustCompile(`^https?://\S+$`)
	pageRoute   = regexp.MustCompile(`^[A-Za-z0-9:._/%-]*$`)
	pageOwner   = regexp.MustCompile(`^[a-z]+$`)
)

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
	page.Anchor
	page.Control
	lifecycle.Output
}

// Cmux is the cmux module whose events the page follows and whose Dock flag it checks.
type Cmux interface {
	Subscribe(names []string, fn func(context.Context, cmux.Signal))
	CheckDock(ctx context.Context, full bool)
}

// Page is the module over h and the cmux module whose events it follows.
type Page struct {
	h  Host
	cm Cmux
	// focusOnLoad is set while a Bridge tab `bridge` opened still needs the keyboard once its page has loaded.
	focusOnLoad atomic.Bool
}

// New is the module over h; it follows the workspace on screen through cm's events.
func New(h Host, cm Cmux) *Page {
	pg := &Page{h: h, cm: cm}

	cm.Subscribe([]string{cmux.Selected, cmux.SurfaceClosed, cmux.WorkspaceClosed}, pg.onEvent)

	return pg
}

// Declaration is the module with no run bound; the core's job order places its job.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{{ID: sdk.JobWeb, Rank: 440, Class: sdk.JobClassLoop, Label: "Web",
			Does: []string{"serves the page", "pushes board changes"}}},
		Keeps:    sdk.Owned{Tables: []string{"text_size"}},
		Sections: []sdk.BoardSection{{Key: keyTextSize, Routes: []string{sdk.AllRoutes}, Keeper: true, View: (*TextSizeView)(nil)}},
		Reclaim: []sdk.Reclaim{{Class: classProfiles, What: "captures of the runtime profiler", OnRequest: true,
			Owns: sdk.Owned{Entries: []string{".run/profiles"}}}},
		Commands: slices.Concat(
			sdk.PageCommandsWith([]sdk.Arg{sdk.Field("route", sdk.ArgRoute).Opt()},
				sdk.CmdBridge, sdk.CmdLookout, sdk.CmdKit, sdk.CmdPage),
			[]sdk.Command{
				sdk.PageCommand(sdk.CmdPanel, sdk.Enum("mode", "dock", "hide")),
				sdk.PageCommand(sdk.CmdOpen, sdk.Field("url", sdk.ArgURL)),
				{Name: sdk.CmdShow}, {Name: sdk.CmdMainPage}, {Name: sdk.CmdBrowse},
				sdk.PageCommand(sdk.CmdDump, sdk.Field("path", sdk.ArgToken).Opt()),
				sdk.PageCommand(sdk.CmdProfileCapture),
				sdk.PageCommand(CmdTextSize, sdk.Enum("size", sizeDefault, "large", "larger")),
			}),
		Switches: []sdk.Switch{{Key: CmdTextSize, Doc: "How large the page's text is", Default: sizeDefault, Store: "patrol.db: text_size",
			Values: sdk.Choices(CmdTextSize, "size", nil, sizeDefault, "large", "larger")}},
	}
}

// Module is Declaration with the runs set.
func (pg *Page) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = pg.serve
	runs := map[string]func(context.Context, string) error{
		sdk.CmdBridge:   pg.bridge,
		sdk.CmdLookout:  pg.lookout,
		sdk.CmdKit:      pg.kit,
		sdk.CmdPage:     pg.page,
		sdk.CmdPanel:    pg.panel,
		sdk.CmdOpen:     openURL,
		sdk.CmdShow:     func(_ context.Context, arg string) error { return pg.show(arg) },
		sdk.CmdMainPage: func(_ context.Context, arg string) error { return pg.show(arg) },
		sdk.CmdBrowse:   pg.browse,
		sdk.CmdDump:     pg.dump,
		CmdTextSize:     pg.setTextSize,

		sdk.CmdProfileCapture: func(ctx context.Context, _ string) error { return pg.h.CaptureProfile(ctx) },
	}

	for i := range m.Commands {
		run := runs[m.Commands[i].Name]
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, run(ctx, arg) }
	}

	m.Sections[0].Build = pg.textSize
	m.Switches[0].IsSet = sdk.SetByRow(pg.h, Name, `SELECT count(*) FROM text_size`)

	m.Reclaim[0].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		files := pg.captures(now, keep)
		size, _ := disk.Bytes(ctx, files...)

		return sdk.Held{Count: len(files), Bytes: size}, nil
	}
	m.Reclaim[0].Drop = func(_ context.Context, now time.Time, keep time.Duration) (string, error) {
		n := 0

		for _, dir := range pg.captures(now, keep) {
			if os.RemoveAll(dir) == nil {
				n++
			}
		}

		return sdk.SweepText(n, "profile captures"), nil
	}

	return m
}

// captures are the capture dirs of the profiler last written more than keep ago.
func (pg *Page) captures(now time.Time, keep time.Duration) []string {
	return sdk.Older(pg.h.RunDir(), []string{"profiles/*"}, keep, now)
}

// serve runs the web server until ctx ends; a failure is a problem.
func (pg *Page) serve(ctx context.Context) error {
	pg.checkBridge(ctx)

	err := pg.h.Web().Run(ctx)
	if err != nil {
		pg.h.Failf(ctx, "web", "web: %v", err)
	}

	return err
}

// onEvent follows a selected workspace and checks the Bridge tab when a tab or workspace closed.
func (pg *Page) onEvent(ctx context.Context, ev cmux.Signal) {
	if ev.Name == cmux.Selected {
		pg.follow(ctx, ev.Workspace, ev.Seed)

		return
	}

	pg.checkBridge(ctx)
}

// follow records the page route of the workspace on screen; one patrol does not own leaves the page where it was.
// A seed leaves an unchanged route alone, and while Bridge is on every workspace leaves the Bridge tab's.
func (pg *Page) follow(ctx context.Context, workspace string, seed bool) {
	route := pg.h.WorkspaceRoute(ctx, workspace)
	if cur, _, _ := pg.h.Focused(); seed && route == cur {
		return
	}

	if route == "" || pg.bridgeOn() {
		return
	}

	pg.h.SetFocus(route, false)
}

func badRoute(route string) error {
	return fmt.Errorf("bad route %q", route)
}

func badArg(arg string) error {
	return fmt.Errorf("bad argument %q", arg)
}

// bridge switches to Bridge: it shows the route in the Bridge tab of patrol's workspace, reusing an open one, and hides
// the Dock. Bridge is on before the workspace is selected, else follow would move the focus to patrol's own route.
func (pg *Page) bridge(ctx context.Context, route string) error {
	if !pageRoute.MatchString(route) {
		return badRoute(route)
	}

	was, surface := false, ""

	pg.h.Board().View(func(b *page.Board) { was, surface = b.BridgeTab, b.BridgeSurface })
	pg.setBridge(true, surface)

	hideErr := cmux.HideRightSidebar(ctx)
	pg.cm.CheckDock(ctx, false)

	ws := pg.h.Workspace()

	link := pg.bridgeURL()
	if route != "" {
		link += "#/" + route
	}

	// Armed before the tab opens: its page may report while `BrowseOpening` still runs.
	if !was {
		pg.focusOnLoad.Store(true)
	}

	err := cmux.Select(ctx, ws)
	if err == nil {
		err = cmux.BrowseOpening(ctx, ws, link, pg.h.Web().KeyURL(link))
	}

	if err != nil {
		pg.focusOnLoad.Store(false)
		pg.setBridge(was, surface)

		return err
	}

	return hideErr
}

// bridgeURL is the Bridge tab's page; `bridge` keeps it apart from the Dock's and the kit's tabs.
func (pg *Page) bridgeURL() string { return pg.h.Web().DashboardURL() + "?in=cmux&bridge" }

// lookout switches back to Lookout: the Dock shows again, on the route when one is given, and the Bridge tab closes.
func (pg *Page) lookout(ctx context.Context, raw string) error {
	route, err := url.PathUnescape(raw)
	if err != nil || !page.ShowRoute().MatchString(route) {
		return badRoute(raw)
	}

	if route != "" {
		pg.h.SetFocus(route, true)
	}

	return pg.dock(ctx, raw, true)
}

// checkBridge publishes the Bridge tab of patrol's workspace; a failed check leaves what is published.
func (pg *Page) checkBridge(ctx context.Context) {
	ws := pg.h.Workspace()
	if ws == "" {
		return
	}

	id, err := cmux.TabID(ctx, ws, pg.bridgeURL())
	if err != nil && !errors.Is(err, cmux.ErrNotFound) {
		fmt.Fprintln(pg.h.Stderr(), "patrol: check the Bridge tab:", err)

		return
	}

	if err != nil {
		id = ""
	}

	pg.setBridge(id != "", id)
}

func (pg *Page) setBridge(open bool, surface string) {
	same := false

	pg.h.Board().View(func(b *page.Board) { same = b.BridgeTab == open && b.BridgeSurface == surface })

	if !same {
		pg.h.Board().Update(func(b *page.Board) { b.BridgeTab, b.BridgeSurface = open, surface })
	}
}

// bridgeOn reports whether Bridge is on: the Bridge tab open and the Dock closed.
func (pg *Page) bridgeOn() bool {
	on := false

	pg.h.Board().View(func(b *page.Board) { on = b.BridgeTab && b.NoDockPage })

	return on
}

// kit shows the route as the UI kit's own tab in patrol's workspace, reusing it if open. Its URL is under neither the
// Bridge nor the Dock URL, so it leaves Bridge as it is.
func (pg *Page) kit(ctx context.Context, route string) error {
	if !pageRoute.MatchString(route) {
		return badRoute(route)
	}

	ws := pg.h.Workspace()
	if err := cmux.Select(ctx, ws); err != nil {
		return err
	}

	link := pg.kitURL() + "#/" + route

	return cmux.BrowseOpening(ctx, ws, link, pg.h.Web().KeyURL(link))
}

func (pg *Page) kitURL() string { return pg.h.Web().DashboardURL() + "?in=cmux&kit" }

// panel shows the Dock with the page in it and closes the Bridge tab, or hides the Dock, and checks the Dock again.
func (pg *Page) panel(ctx context.Context, arg string) error {
	if arg == "hide" {
		err := cmux.HideRightSidebar(ctx)
		pg.cm.CheckDock(ctx, false)

		return err
	}

	if arg != "dock" {
		return badArg(arg)
	}

	return pg.dock(ctx, "", false)
}

// dock shows the Dock with the page in it, on route when one is given, and closes the Bridge tab; focus gives the
// page the keyboard.
func (pg *Page) dock(ctx context.Context, route string, focus bool) error {
	fromBridge := false

	pg.focusOnLoad.Store(false)
	pg.h.Board().View(func(b *page.Board) { fromBridge = b.BridgeTab })

	if err := cmux.RightSidebar(ctx, "dock"); err != nil {
		return err
	}

	dash := pg.h.Web().DashboardURL()
	open, rekey := dash+"?in=cmux", pg.h.Web().KeyURL

	// A reloaded page takes the pushed focus as already seen, so the route goes into its URL.
	if route != "" {
		open += "#/" + route
		rekey = func(string) string { return pg.h.Web().KeyURL(open) }
	}

	// The Dock tab may have lost its credential while hidden; a new one opens keyed below.
	if fromBridge {
		if err := cmux.RekeyDock(ctx, pg.h.Stderr(), pg.h.Workspace(), dash, rekey); err != nil {
			fmt.Fprintln(pg.h.Stderr(), "patrol: rekey the Dock page:", err)
		}
	}

	tab, err := cmux.EnsureDockPage(ctx, pg.h.Workspace(), dash, pg.h.Web().KeyURL(open))
	pg.cm.CheckDock(ctx, true)

	if err != nil {
		return err
	}

	// Closing the focused Bridge tab moves the focus, so the Dock takes it afterwards.
	if err := pg.closeBridge(ctx); err != nil || !focus || tab == "" {
		return err
	}

	return cmux.FocusDockTab(ctx, tab)
}

// closeBridge closes the Bridge tab of patrol's workspace; a failed close leaves the flag as it is.
func (pg *Page) closeBridge(ctx context.Context) error {
	if ws := pg.h.Workspace(); ws != "" {
		if err := cmux.CloseTab(ctx, ws, pg.bridgeURL()); err != nil && !errors.Is(err, cmux.ErrNotFound) {
			return err
		}
	}

	pg.setBridge(false, "")

	return nil
}

// show asks the page to open a route.
func (pg *Page) show(raw string) error {
	route, err := url.PathUnescape(raw)
	if err != nil || !page.ShowRoute().MatchString(route) {
		return badRoute(raw)
	}

	pg.h.SetFocus(route, true)

	return nil
}

// page records the route the page reports; it asks the page for nothing. A Bridge tab still without its surface id is
// looked up: a new tab is listed under its URL only once it has loaded, and then gets the focus `bridge` left for it.
func (pg *Page) page(ctx context.Context, raw string) error {
	// The decoded route must pass ShowRoute.
	route, err := url.PathUnescape(raw)
	if err != nil || !page.ShowRoute().MatchString(route) {
		return badRoute(raw)
	}

	pg.h.Board().SetPage(route)

	unlisted := false

	pg.h.Board().View(func(b *page.Board) { unlisted = b.BridgeTab && b.BridgeSurface == "" })

	// An earlier report may have found no tab and cleared BridgeTab, so an armed focus looks it up too.
	if unlisted || pg.focusOnLoad.Load() {
		pg.checkBridge(ctx)
	}

	surface := ""

	pg.h.Board().View(func(b *page.Board) { surface = b.BridgeSurface })

	if surface != "" && pg.focusOnLoad.CompareAndSwap(true, false) {
		return cmux.FocusSurface(ctx, pg.h.Workspace(), surface)
	}

	return nil
}

// browse runs `browse KEY|WORKSPACE|PAGE URL`: a task's planner workspace, that workspace, else patrol's.
func (pg *Page) browse(ctx context.Context, arg string) error {
	owner, link, _ := strings.Cut(arg, " ")

	switch {
	case !webURL.MatchString(link):
	case taskKey.MatchString(owner):
		return pg.h.BrowseTask(ctx, owner, link, pg.h.KeyedLink(link))
	case workspaceID.MatchString(owner):
		return cmux.BrowseOpening(ctx, owner, link, pg.h.KeyedLink(link))
	case pageOwner.MatchString(owner):
		return cmux.BrowseOpening(ctx, pg.h.Workspace(), link, pg.h.KeyedLink(link))
	}

	return badArg(arg)
}

// dump writes a dump of the live board to the path `dump [FILE]` names.
func (pg *Page) dump(ctx context.Context, arg string) error {
	path, err := dumpPath(pg.h.WorkDir(), arg)
	if err != nil {
		return err
	}

	srv := pg.h.Web()
	if srv == nil {
		return errNoWeb
	}

	d, err := srv.Dump(ctx)
	if err != nil {
		return err
	}

	return page.WriteDump(path, d)
}

var errNoWeb = errors.New("patrol serves no page to dump")

// dumpPath is where a dump goes: the work dir's issues/dump.json for no argument, else a cleaned absolute .json path
// under the work dir.
func dumpPath(work, arg string) (string, error) {
	if arg == "" {
		return paths.IssuesDir(work, "dump.json"), nil
	}

	p := filepath.Clean(arg)
	if rel, err := filepath.Rel(work, p); !filepath.IsAbs(p) || err != nil || !filepath.IsLocal(rel) || filepath.Ext(p) != ".json" {
		return "", badArg(arg)
	}

	return p, nil
}

func openURL(ctx context.Context, arg string) error {
	if err := checkWebURL(arg); err != nil {
		return err
	}

	return runCmd(exec.CommandContext(ctx, "open", arg))
}

func checkWebURL(arg string) error {
	u, err := url.Parse(arg)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("bad url %q", arg)
	}

	return nil
}

func runCmd(c *exec.Cmd) error {
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", c.Args[0], err)
	}

	return nil
}
