package lane

import (
	"path/filepath"
	"testing"

	"patrol/internal/checkout/lane/lanetest"
	"patrol/internal/gate"
)

func TestWorktreeFmtRemovesUnusedImport(t *testing.T) {
	t.Parallel()

	lane := fmtLane(t)
	p := filepath.Join(lane, "app", "unused.go")
	lanetest.Content(t, p, "package a\n\nimport \"os\"\n\nfunc F() {}\n", 0o644)

	if _, err := Fmt(t.Context(), gate.DefaultConfig(), lane, t.TempDir()); err != nil {
		t.Fatal(err)
	}

	laneHolds(t, p, "package a\n\nfunc F() {}\n")
}
