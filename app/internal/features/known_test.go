package features_test

import (
	"database/sql"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

func pairs(t *testing.T, db *sql.DB, query string) map[string]string {
	t.Helper()

	rows, err := store.All(t.Context(), db, func(s store.Scanner) ([2]string, error) {
		var p [2]string

		return p, s.Scan(&p[0], &p[1])
	}, query)
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]string{}
	for _, r := range rows {
		out[r[0]] = r[1]
	}

	return out
}

func TestSyncKnown(t *testing.T) {
	t.Parallel()

	const (
		offByUser = `INSERT INTO feature_off (feature, by, at) VALUES ('old', 'user', 1)`
		knowOld   = `INSERT INTO feature_known (feature, at) VALUES ('old', 1)`
		hideOld   = `INSERT INTO feature_hidden (feature, at) VALUES ('old', 1)`
	)

	for name, c := range map[string]struct {
		before  []string
		fs      features.Set
		local   string
		waiting []string
		off     map[string]string
		hidden  []string
	}{
		"an empty database":            {fs: features.Set{"a": {}, "b": {}}},
		"an upgrade with a user's off": {before: []string{offByUser}, fs: features.Set{"old": {}, "b": {}}, off: map[string]string{"old": "user"}},
		"a new built-in": {before: []string{knowOld}, fs: features.Set{"old": {}, "b": {}, "c": {Needs: []string{"b"}}},
			waiting: []string{"b", "c"}, off: map[string]string{"b": features.ByNew, "c": features.ByNew}},
		"a new core one": {before: []string{knowOld}, fs: features.Set{"old": {}, "b": {Class: features.ClassCore}}},
		"new ones a new core one needs": {before: []string{knowOld},
			fs: features.Set{"old": {}, "b": {Class: features.ClassCore, Needs: []string{"c"}}, "c": {Needs: []string{"d"}}, "d": {}}},
		"one a known one needs": {before: []string{knowOld}, fs: features.Set{"old": {Needs: []string{"b"}}, "b": {}}},
		"a local one":           {before: []string{knowOld}, fs: features.Set{"old": {}, "b": {}}, local: "b"},
		"a renamed one": {before: []string{knowOld, offByUser, hideOld}, fs: features.Set{"fresh": {Was: []string{"older", "old"}}},
			off: map[string]string{"fresh": "user"}, hidden: []string{"fresh"}},
		"a renamed one that was on": {before: []string{knowOld}, fs: features.Set{"fresh": {Was: []string{"old"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
			if err != nil {
				t.Fatal(err)
			}

			for _, q := range c.before {
				if _, err = db.ExecContext(t.Context(), q); err != nil {
					t.Fatal(err)
				}
			}

			builtin := slices.DeleteFunc(slices.Sorted(maps.Keys(c.fs)), func(n string) bool { return n == c.local })

			for _, want := range [][]string{c.waiting, nil} {
				got, serr := features.SyncKnown(t.Context(), db, c.fs, builtin)
				if serr != nil || !slices.Equal(got, want) {
					t.Fatalf("turned off %v, %v; want %v", got, serr, want)
				}
			}

			if off := pairs(t, db, `SELECT feature, by FROM feature_off`); !maps.Equal(off, c.off) {
				t.Errorf("off %v, want %v", off, c.off)
			}

			known := slices.Sorted(maps.Keys(pairs(t, db, `SELECT feature, '' FROM feature_known`)))
			if want := slices.Sorted(maps.Keys(c.fs)); !slices.Equal(known, want) {
				t.Errorf("known %v, want %v", known, want)
			}

			if hidden := slices.Sorted(maps.Keys(features.SidebarHidden(t.Context(), db))); !slices.Equal(hidden, c.hidden) {
				t.Errorf("hidden %v, want %v", hidden, c.hidden)
			}
		})
	}
}

func TestNewStartingOn(t *testing.T) {
	t.Parallel()

	const base = `{"net": {"needs": [], "class": "core"}, "tasks": {"needs": ["net"]}}`

	for name, c := range map[string]struct {
		base, lane string
		want       []string
	}{
		"unchanged":              {base: base, lane: base},
		"a base of plain lists":  {base: `{"net": [], "tasks": ["net"]}`, lane: base},
		"switchable":             {base: base, lane: `{"net": {"needs": [], "class": "core"}, "tasks": {"needs": []}, "x": {"needs": ["tasks"]}}`},
		"core":                   {base: base, lane: `{"net": {"needs": []}, "x": {"needs": [], "class": "core"}}`, want: []string{"x"}},
		"needed by core":         {base: base, lane: `{"net": {"needs": ["x"], "class": "core"}, "x": {"needs": ["y"]}, "y": {"needs": []}}`, want: []string{"x", "y"}},
		"needed by a base one":   {base: base, lane: `{"tasks": {"needs": ["x"]}, "x": {"needs": []}}`, want: []string{"x"}},
		"a renamed core feature": {base: base, lane: `{"web": {"needs": [], "class": "core", "was": ["net"]}, "tasks": {"needs": ["web"]}}`},
	} {
		got, err := features.NewStartingOn([]byte(c.base), []byte(c.lane))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v; want %v", name, got, err, c.want)
		}
	}

	if _, err := features.NewStartingOn([]byte(base), []byte(`{"x": `)); err == nil {
		t.Error("a cut file is read")
	}
}

func TestManifestRefusesFormerNames(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]features.Set{
		"still a feature": {"a": {Was: []string{"b"}}, "b": {}},
		"of two features": {"a": {Was: []string{"c"}}, "b": {Was: []string{"c"}}},
	} {
		if _, err := features.NewManifest(set, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
