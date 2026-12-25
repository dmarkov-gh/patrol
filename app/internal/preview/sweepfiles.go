package preview

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

var (
	// DiffScript is the page script of `preview diff`.
	//go:embed previewdiff.js
	DiffScript string
	// ShiftScript is the page script of `preview shift`.
	//go:embed previewshift.js
	ShiftScript string
	// DiffRoutes is the built-in route list of both.
	//go:embed previewdiff_routes.txt
	DiffRoutes string
)

// SweepKey is a hash of what a sweep runs besides the pages: both page scripts and the route list.
func SweepKey() string {
	h := sha256.New()

	for _, s := range []string{DiffScript, ShiftScript, DiffRoutes} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}

	return hex.EncodeToString(h.Sum(nil))
}
