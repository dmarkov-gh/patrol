package store

import (
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/paths"
)

func TestOpenSeedsActors(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := openTest(t, p)
	if err != nil {
		t.Fatal(err)
	}

	names := func() []string {
		rows := queryPairs(t, db, `SELECT name, '' FROM actor_name ORDER BY name`)
		out := make([]string, 0, len(rows))

		for _, r := range rows {
			out = append(out, r[0])
		}

		return out
	}

	got := names()
	want := fixedActors()

	for _, a := range agents.All() {
		want = append(want, a.Name)
	}

	for _, n := range want {
		if !slices.Contains(got, n) {
			t.Errorf("actor_name lacks %s", n)
		}
	}

	if err = seedActors(t.Context(), db, []string{"user", "patrol"}); err != nil {
		t.Fatal(err)
	}

	if got = names(); !slices.Equal(got, []string{"patrol", "user"}) {
		t.Errorf("actor_name after a shorter seed = %q", got)
	}

	// An already migrated database is seeded again.
	if err = Migrate(t.Context(), p, t.TempDir(), "again"); err != nil {
		t.Fatal(err)
	}

	if got = names(); !slices.Equal(got, actorNames()) {
		t.Errorf("actor_name after a second Migrate = %q, want %q", got, actorNames())
	}
}
