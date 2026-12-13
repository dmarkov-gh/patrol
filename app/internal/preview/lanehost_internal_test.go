package preview

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLaneHostDropPreview(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	h := LaneHost{Work: work}
	mine := []string{laneLog(work, "s12"), laneLock(work, "s12")}
	other := laneLog(work, "s13")

	for _, f := range append([]string{other}, mine...) {
		touch(t, f)
	}

	if err := os.WriteFile(lanePorts(work), []byte("s12 0\ni3 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := h.DropPreview(t.Context(), "s12"); err != nil {
		t.Fatal(err)
	}

	if got := readFile(lanePorts(work)); got != "i3 1\n" {
		t.Errorf("ports file %q, want only i3's line", got)
	}

	for _, f := range mine {
		if exists(f) {
			t.Errorf("%s stayed", filepath.Base(f))
		}
	}

	if !exists(other) {
		t.Error("another lane's log went")
	}

	// A non-empty dir where the preview log belongs cannot be removed as a file.
	touch(t, filepath.Join(laneLog(work, "i4"), "x"))

	if err := h.DropPreview(t.Context(), "i4"); err == nil {
		t.Error("a preview file that stays is no error")
	}
}
