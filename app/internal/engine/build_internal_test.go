package engine

import (
	"path/filepath"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestBuildZeroConfigTicks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), Run: filepath.Join(root, ".run"),
		DB: filepath.Join(root, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	r := Build(p, tracker.New(db), nil, &Config{})

	r.Tick(t.Context())
	r.Tick(t.Context())

	if running := r.Flights().Running(); len(running) > 0 {
		t.Errorf("flights %+v run after the ticks, want none", running)
	}
}
