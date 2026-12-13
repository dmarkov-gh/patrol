package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/dockercli"
	"patrol/internal/gate"
)

// fakeVolumes lists the volumes of dir/volumes plus one of each run named in the Makefile's dir/prefix, and records
// the removed names.
type fakeVolumes struct {
	dockercli.Runtime

	dir string
}

func (f fakeVolumes) VolumeListArgv(string) []string {
	return []string{"sh", "-c", `cat "$0/volumes"; if [ -f "$0/prefix" ]; then echo "$(cat "$0/prefix")own"; fi`, f.dir}
}

func (f fakeVolumes) VolumeRemoveArgv(names []string) []string {
	return slices.Concat([]string{"sh", "-c", `printf '%s\n' "$@" >> "$0"`, filepath.Join(f.dir, "removed")}, names)
}

func TestFreshVolumeCleanup(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the copy is an APFS clone")
	}

	w, out, dir := cacheWorktree(t), t.TempDir(), filepath.Join(t.TempDir(), "shared", "make")
	putFile(t, filepath.Join(w, "Makefile"), "t:\n\t@printf %s \"$$PATROL_MAKE_FRESH\" > "+out+"/prefix; exit 1\n")
	putFile(t, filepath.Join(dir, "LIVE", "x"), "x")
	putFile(t, filepath.Join(out, "volumes"), "patrol-fresh-LIVE-a\npatrol-fresh-GONE-b\ncache\nmy-patrol-fresh-GONE-c\n")

	waits := makeWaits{gate: gate.DefaultConfig(), rt: fakeVolumes{dir: out}, fresh: true}
	if err := makeInCopy(t.Context(), caller{}, w, w, "t", nil, nil, dir, time.Hour, nil, nil, false, nil, nil, nil, "", nil, waits, false); err == nil {
		t.Fatal("the target did not fail")
	}

	prefix, err := os.ReadFile(filepath.Join(out, "prefix"))
	if err != nil {
		t.Fatal(err)
	}

	removed, err := os.ReadFile(filepath.Join(out, "removed"))
	if err != nil {
		t.Fatal(err)
	}

	// The orphan pass runs before the target writes its prefix, the run's own removal after.
	want := []string{"patrol-fresh-GONE-b", string(prefix) + "own"}
	if got := strings.Fields(string(removed)); !slices.Equal(got, want) {
		t.Errorf("removed %v, want %v", got, want)
	}
}
