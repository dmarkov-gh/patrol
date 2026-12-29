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
	// LayoutScript, LayoutBoxesScript and LayoutLinesScript install what DiffScript measures with `--layout`; one eval
	// does not hold them all.
	//go:embed previewlayout.js
	LayoutScript string
	//go:embed previewlayoutboxes.js
	LayoutBoxesScript string
	//go:embed previewlayoutlines.js
	LayoutLinesScript string
	// PairScript is the page script of one shot of `preview diff --pairs`.
	//go:embed previewpairs.js
	PairScript string
	// ShiftScript is the page script of `preview shift`.
	//go:embed previewshift.js
	ShiftScript string
	// DiffRoutes is the built-in route list of both.
	//go:embed previewdiff_routes.txt
	DiffRoutes string
)

// SweepKey is a hash of what a sweep runs besides the pages: its page scripts and the route list.
func SweepKey() string {
	h := sha256.New()

	for _, s := range []string{DiffScript, LayoutScript, LayoutBoxesScript, LayoutLinesScript, PairScript,
		ShiftScript, DiffRoutes} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}

	return hex.EncodeToString(h.Sum(nil))
}
