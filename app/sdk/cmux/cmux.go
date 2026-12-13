// Package cmux is the cmux service a feature drives workspaces, tabs and the dock through.
package cmux

import (
	"context"

	"patrol/internal/cmux"
)

type (
	// Workspace is one cmux workspace.
	Workspace = cmux.Workspace
	// Surface is one pane of a workspace.
	Surface = cmux.Surface
)

// Signal is one cmux event; Seed marks the workspace on screen sent at each connect.
type Signal struct {
	Name, Workspace string
	Seed            bool
}

// The cmux signals a subscriber may name besides the agent ones.
const (
	Selected        = "workspace.selected"
	SurfaceClosed   = "surface.closed"
	WorkspaceClosed = "workspace.closed"
)

// ErrNotFound is the error of a workspace or surface cmux does not know.
var ErrNotFound = cmux.ErrNotFound

// BrowseOpening opens url in the workspace's browser tab as open says.
func BrowseOpening(ctx context.Context, workspace, url, open string) error {
	return cmux.BrowseOpening(ctx, workspace, url, open)
}

// CloseExtraTabs closes the workspace's tabs of url but one.
func CloseExtraTabs(ctx context.Context, workspace, url string) (int, error) {
	return cmux.CloseExtraTabs(ctx, workspace, url)
}

// HasTab reports whether the workspace has a tab of url.
func HasTab(ctx context.Context, workspace, url string) (bool, error) {
	return cmux.HasTab(ctx, workspace, url)
}

// EnsureDockPage shows page at url in the workspace's dock.
func EnsureDockPage(ctx context.Context, workspace, page, url string) error {
	return cmux.EnsureDockPage(ctx, workspace, page, url)
}

// RightSidebar sets the right sidebar's mode.
func RightSidebar(ctx context.Context, mode string) error { return cmux.RightSidebar(ctx, mode) }

// HideRightSidebar hides the right sidebar.
func HideRightSidebar(ctx context.Context) error { return cmux.HideRightSidebar(ctx) }

// Select makes workspace the current one.
func Select(ctx context.Context, workspace string) error { return cmux.Select(ctx, workspace) }

// FocusSurface focuses a surface of the workspace.
func FocusSurface(ctx context.Context, workspace, surface string) error {
	return cmux.FocusSurface(ctx, workspace, surface)
}

// OpenFile opens path in the workspace.
func OpenFile(ctx context.Context, workspace, path string) error {
	return cmux.OpenFile(ctx, workspace, path)
}

// AgentMessage sends text to the agent session at target.
func AgentMessage(ctx context.Context, target, text string) error {
	return cmux.AgentMessage(ctx, target, text)
}

// Events calls fn for each cmux event named in names until ctx ends.
func Events(ctx context.Context, names []string, fn func(name, workspace string)) error {
	return cmux.Events(ctx, names, fn)
}

// CurrentWorkspace is the workspace on screen.
func CurrentWorkspace(ctx context.Context) (string, error) { return cmux.CurrentWorkspace(ctx) }

// DockShown reports whether the dock is open.
func DockShown(ctx context.Context) (bool, error) { return cmux.DockShown(ctx) }

// DockHasPage reports whether the workspace's dock shows page.
func DockHasPage(ctx context.Context, workspace, page string) (bool, error) {
	return cmux.DockHasPage(ctx, workspace, page)
}

// Workspaces lists the workspaces.
func Workspaces(ctx context.Context) ([]Workspace, error) { return cmux.Workspaces(ctx) }

// Named is the id of the workspace titled so, created without focus when there is none.
func Named(ctx context.Context, title string) (string, error) { return cmux.Named(ctx, title) }

// CloseWorkspace closes the workspace with its tabs.
func CloseWorkspace(ctx context.Context, workspace string) error {
	return cmux.CloseWorkspace(ctx, workspace)
}

// Rename sets the workspace's title.
func Rename(ctx context.Context, workspace, title string) error {
	return cmux.Rename(ctx, workspace, title)
}

// Surfaces lists the workspace's surfaces.
func Surfaces(ctx context.Context, workspace string) ([]Surface, error) {
	return cmux.Surfaces(ctx, workspace)
}
