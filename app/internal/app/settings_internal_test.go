package app

import (
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func settingsOf(t *testing.T, doc string) []tracker.Setting {
	t.Helper()

	y, err := config.Bytes([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}

	v, err := ConfigViewOf(y)
	if err != nil {
		t.Fatal(err)
	}

	return patrol.Settings(v)
}

func TestConfigStartedHidesSecrets(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	store := tracker.New(db)
	doc := "kind:\n  devkube:\n    sign: {header: X-Sign, secret: hunter2}\n    tools_auth: {headers: ['Authorization: hunter3']}\n"

	for _, rows := range [][]tracker.Setting{settingsOf(t, ""), settingsOf(t, doc)} {
		if err = store.ConfigStarted(t.Context(), rows); err != nil {
			t.Fatal(err)
		}
	}

	events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{tracker.EventConfigChanged}})
	if err != nil {
		t.Fatal(err)
	}

	var kept string
	if err = db.QueryRowContext(t.Context(), `SELECT value FROM mark WHERE name = 'config-start'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}

	all := make([]string, 1, 1+2*len(events))
	all[0] = kept

	for _, e := range events {
		all = append(all, e.Text, string(e.Payload))
	}

	kept = strings.Join(all, "\n")

	if len(events) == 0 || !strings.Contains(kept, "redacted") || strings.Contains(kept, "hunter") {
		t.Errorf("%d events, stored %s", len(events), kept)
	}
}

func TestSettingsStableAcrossStarts(t *testing.T) {
	t.Parallel()

	load := config.Load(repotest.Path(config.ExampleName))

	var reads [2][]tracker.Setting

	for i := range reads {
		y, err := load()
		if err != nil {
			t.Fatal(err)
		}

		v, err := ConfigViewOf(y)
		if err != nil {
			t.Fatal(err)
		}

		reads[i] = patrol.Settings(v)
	}

	if got := tracker.DiffSettings(reads[0], reads[1]); len(got) != 0 || len(reads[0]) == 0 {
		t.Errorf("two reads of one file differ: %+v", got)
	}
}
