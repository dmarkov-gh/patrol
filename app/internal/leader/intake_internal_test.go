package leader

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func TestIntakeDefaultsStopped(t *testing.T) {
	t.Parallel()

	ctx, root := t.Context(), t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), DB: filepath.Join(root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	in := &Intake{DB: db, Now: func() time.Time { return time.Unix(100, 0) }}

	all, err := in.All(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("all %+v %v", all, err)
	}

	for _, s := range all {
		if s.On || in.On(ctx, s.Leader) {
			t.Fatalf("%s starts on", s.Leader)
		}
	}

	checkIntakeSet(t, in)
}

func checkIntakeSet(t *testing.T, in *Intake) {
	t.Helper()

	ctx := t.Context()

	if err := in.Set(ctx, Foreman, true, "user"); err != nil {
		t.Fatal(err)
	}

	if s, err := in.Get(ctx, Foreman); err != nil || !s.On || s.By != "user" || s.At != 100 || in.On(ctx, Steward) {
		t.Fatalf("foreman on %+v %v", s, err)
	}

	if err := in.Set(ctx, Foreman, false, "user"); err != nil || in.On(ctx, Foreman) {
		t.Fatalf("foreman off: %v", err)
	}

	if err := in.Set(ctx, "lead", true, "user"); !errors.Is(err, ErrLeader) {
		t.Fatalf("a non-leader: %v", err)
	}
}
