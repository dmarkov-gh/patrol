// Package patrol embeds the page's build; only cmd/patrol imports it, which keeps dist out of other test cache keys.
package patrol

import (
	"embed"
	"io/fs"
)

// dist is ui/'s build, which `npm run build` there writes.
//
//go:embed all:internal/web/dist
var dist embed.FS

// Page is the built page, rooted at its index.html.
func Page() fs.FS {
	sub, _ := fs.Sub(dist, "internal/web/dist")

	return sub
}
