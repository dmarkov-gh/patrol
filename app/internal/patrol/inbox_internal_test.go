package patrol

import (
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/dashboard"
)

func TestInboxRecoverTaken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	dir, err := InboxDir()
	noErr(t, err)

	taken := filepath.Join(dir, "1.taken")
	noErr(t, os.WriteFile(taken, []byte("reload\n"), 0o600))

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, board: dashboard.NewKeeper("", testManifest(), jobSpecs())}
	p.recoverTaken(t.Context(), dir)

	if callProblem(p, "inbox:taken") == nil {
		t.Error("orphaned .taken not reported")
	}

	if _, err := os.Stat(taken); !os.IsNotExist(err) {
		t.Errorf(".taken still there: %v", err)
	}

	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Errorf("inbox not empty: %v", files)
	}
}
