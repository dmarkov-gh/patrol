// Package page is the page feature: the web server's loop, the page's commands, the wide and kit tabs, and the focus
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
	"sync"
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

	// wideWs is the workspace of the open wide tab, "" when none.
	wideMu sync.Mutex
	wideWs string
}

// New is the module over h; it follows the workspace on screen through cm's events.
func New(h Host, cm Cmux) *Page {
	pg := &Page{h: h, cm: cm}

	cm.Subscribe([]string{cmux.Selected, cmux.SurfaceClosed, cmux.WorkspaceClosed}, pg.onEvent)

	return pg
}

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Declaration is the module with no run bound; the core's job order places its job.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{job(&sdk.JobSpec{ID: sdk.JobWeb, Rank: 440, Class: sdk.JobClassLoop, Label: "Web",
			Does: []string{"serves the page", "pushes board changes"}})},
		Reclaim: []sdk.Reclaim{{Class: classProfiles, What: "captures of the runtime profiler", OnRequest: true,
			Owns: sdk.Owned{Entries: []string{".run/profiles"}}}},
		Commands: slices.Concat(
			sdk.PageCommandsWith([]sdk.Arg{sdk.Field("route", sdk.ArgRoute).Opt()}, sdk.CmdWide, sdk.CmdKit, sdk.CmdPage),
			[]sdk.Command{
				sdk.PageCommand(sdk.CmdWideClose),
				sdk.PageCommand(sdk.CmdPanel, sdk.Enum("mode", "dock", "hide")),
				sdk.PageCommand(sdk.CmdOpen, sdk.Field("url", sdk.ArgURL)),
				{Name: sdk.CmdShow}, {Name: sdk.CmdMainPage}, {Name: sdk.CmdBrowse},
				sdk.PageCommand(sdk.CmdDump, sdk.Field("path", sdk.ArgToken).Opt()),
				sdk.PageCommand(sdk.CmdProfileCapture),
			}),
	}
}

// Module is Declaration with the runs set.
func (pg *Page) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = pg.serve
	runs := map[string]func(context.Context, string) error{
		sdk.CmdWide:      pg.wide,
		sdk.CmdWideClose: pg.wideClose,
		sdk.CmdKit:       pg.kit,
		sdk.CmdPage:      func(_ context.Context, arg string) error { return pg.page(arg) },
		sdk.CmdPanel:     pg.panel,
		sdk.CmdOpen:      openURL,
		sdk.CmdShow:      func(_ context.Context, arg string) error { return pg.show(arg) },
		sdk.CmdMainPage:  func(_ context.Context, arg string) error { return pg.show(arg) },
		sdk.CmdBrowse:    pg.browse,
		sdk.CmdDump:      pg.dump,

		sdk.CmdProfileCapture: func(ctx context.Context, _ string) error { return pg.h.CaptureProfile(ctx) },
	}

	for i := range m.Commands {
		run := runs[m.Commands[i].Name]
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, run(ctx, arg) }
	}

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
	pg.restoreWide(ctx)

	err := pg.h.Web().Run(ctx)
	if err != nil {
		pg.h.Failf(ctx, "web", "web: %v", err)
	}

	return err
}

// onEvent follows a selected workspace and ends wide mode when a closed tab or workspace took the wide tab along.
func (pg *Page) onEvent(ctx context.Context, ev cmux.Signal) {
	if ev.Name == cmux.Selected {
		pg.follow(ctx, ev.Workspace, ev.Seed)

		return
	}

	pg.dropGoneWide(ctx)
}

// follow records the page route of the workspace on screen; one patrol does not own leaves the page where it was.
// A seed leaves an unchanged route alone.
func (pg *Page) follow(ctx context.Context, workspace string, seed bool) {
	route := pg.h.WorkspaceRoute(ctx, workspace)
	if cur, _, _ := pg.h.Focused(); seed && route == cur {
		return
	}

	pg.dropGoneWide(ctx)

	if route == "" {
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

// wideTitle is the workspace of the wide tab.
const wideTitle = "patrol wide"

// wide turns wide mode on and shows the route as the wide tab in the `patrol wide` workspace. `wide` in its URL keeps
// that tab apart from the Dock's, which browse would otherwise move.
func (pg *Page) wide(ctx context.Context, route string) error {
	if !pageRoute.MatchString(route) {
		return badRoute(route)
	}

	ws, err := cmux.Named(ctx, wideTitle)
	if err != nil {
		return err
	}

	if err := cmux.Select(ctx, ws); err != nil {
		return err
	}

	if _, err := cmux.CloseExtraTabs(ctx, ws, pg.wideURL()); err != nil {
		fmt.Fprintln(pg.h.Stderr(), "patrol: close extra wide tabs:", err)
	}

	link := pg.wideURL() + "#/" + route
	if err := cmux.BrowseOpening(ctx, ws, link, pg.h.Web().KeyURL(link)); err != nil {
		return err
	}

	// Recorded only now: dropGoneWide would drop a workspace whose tab is not open yet.
	pg.setWideHome(ws)
	pg.h.Web().SetWideMode(true)

	return nil
}

func (pg *Page) wideURL() string { return pg.h.Web().DashboardURL() + "?in=cmux&wide" }

// kit shows the route as the UI kit's own tab in patrol's workspace, reusing it if open. Its URL is under neither the
// wide nor the Dock URL, so it leaves wide mode as it is and no wide close or sweep touches it.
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

// wideClose turns wide mode off and closes every `patrol wide` workspace.
func (pg *Page) wideClose(ctx context.Context, arg string) error {
	if arg != "" {
		return fmt.Errorf("wide-close takes no route, got %q", arg)
	}

	pg.endWide()

	all, err := cmux.Workspaces(ctx)
	if err != nil {
		return err
	}

	var errs []error

	for _, w := range all {
		if w.Title == wideTitle {
			errs = append(errs, closeWide(ctx, w.ID))
		}
	}

	return errors.Join(errs...)
}

// closeWide closes the workspace; one already gone is no error.
func closeWide(ctx context.Context, ws string) error {
	if err := cmux.CloseWorkspace(ctx, ws); !errors.Is(err, cmux.ErrNotFound) {
		return err
	}

	return nil
}

// endWide turns wide mode off and forgets the wide tab's workspace, before closing it sends its events.
func (pg *Page) endWide() {
	pg.setWideHome("")
	pg.h.Web().SetWideMode(false)
}

func (pg *Page) wideHome() string {
	pg.wideMu.Lock()
	defer pg.wideMu.Unlock()

	return pg.wideWs
}

func (pg *Page) setWideHome(ws string) {
	pg.wideMu.Lock()
	defer pg.wideMu.Unlock()

	pg.wideWs = ws
}

// restoreWide takes up the wide tab an earlier run left open and closes every other `patrol wide` workspace.
func (pg *Page) restoreWide(ctx context.Context) {
	all, err := cmux.Workspaces(ctx)
	if err != nil {
		fmt.Fprintln(pg.h.Stderr(), "patrol: restore wide:", err)

		return
	}

	for _, w := range all {
		if w.Title != wideTitle || w.ID == pg.wideHome() {
			continue
		}

		open, err := cmux.HasTab(ctx, w.ID, pg.wideURL())

		switch {
		case err != nil:
		case open && pg.wideHome() == "":
			pg.setWideHome(w.ID)
			pg.h.Web().SetWideMode(true)
		default:
			err = closeWide(ctx, w.ID)
		}

		if err != nil {
			fmt.Fprintln(pg.h.Stderr(), "patrol: restore wide:", err)
		}
	}
}

// dropGoneWide ends wide mode when its workspace is gone or has no wide tab, and closes the one left without it.
func (pg *Page) dropGoneWide(ctx context.Context) {
	ws := pg.wideHome()
	if ws == "" {
		return
	}

	open, err := cmux.HasTab(ctx, ws, pg.wideURL())
	gone := errors.Is(err, cmux.ErrNotFound)

	if !gone && (err != nil || open) {
		return
	}

	pg.endWide()

	if gone {
		return
	}

	if err := closeWide(ctx, ws); err != nil {
		pg.h.Board().Errorf(ctx, "follow", "close %s: %v", wideTitle, err)
	}
}

// panel shows the Dock with the page in it, or hides it, and checks the Dock again.
func (pg *Page) panel(ctx context.Context, arg string) error {
	if arg == "hide" {
		err := cmux.HideRightSidebar(ctx)
		pg.cm.CheckDock(ctx, false)

		return err
	}

	if arg != "dock" {
		return badArg(arg)
	}

	if err := cmux.RightSidebar(ctx, arg); err != nil {
		return err
	}

	dash := pg.h.Web().DashboardURL()

	err := cmux.EnsureDockPage(ctx, pg.h.Workspace(), dash, pg.h.Web().KeyURL(dash+"?in=cmux"))
	pg.cm.CheckDock(ctx, true)

	return err
}

// show asks the page to open a route.
func (pg *Page) show(route string) error {
	if !page.ShowRoute().MatchString(route) {
		return badRoute(route)
	}

	pg.h.SetFocus(route, true)

	return nil
}

// page records the route the page reports; it asks the page for nothing.
func (pg *Page) page(raw string) error {
	// The decoded route must pass ShowRoute.
	route, err := url.PathUnescape(raw)
	if err != nil || !page.ShowRoute().MatchString(route) {
		return badRoute(raw)
	}

	pg.h.Board().SetPage(route)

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
