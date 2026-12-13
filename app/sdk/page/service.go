package page

import (
	"context"
)

// Boards is the page's board, where a feature puts its rows and logs its failures.
type Boards interface {
	Board() *Keeper
}

// Anchor is patrol's own workspace.
type Anchor interface {
	Workspace() string
}

// Address is the page's base URL, "" before it listens.
type Address interface {
	PageURL() string
}

// Control is the page's server and what it shows now.
type Control interface {
	WorkDir() string
	RunDir() string
	Web() *Server
	// Focused is the page route to show, its change count and whether an explicit show set it; SetFocus sets it.
	Focused() (route string, seq int64, exact bool)
	SetFocus(route string, exact bool)
	// WorkspaceRoute is the page of a workspace's session, "" for one patrol does not own.
	WorkspaceRoute(ctx context.Context, workspace string) string
	// KeyedLink is link keyed when it is a page of patrol, else unchanged.
	KeyedLink(link string) string
	// BrowseTask opens link in the task's planner workspace.
	BrowseTask(ctx context.Context, key, link, keyed string) error
	// CaptureProfile saves a runtime profile of patrol, returning once it is written.
	CaptureProfile(ctx context.Context) error
}
