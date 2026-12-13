package app

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/featurelist"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/store/storetest"
)

// schemaTables are the tables of the migrated schema but sqlite's own.
func schemaTables(t *testing.T, db *sql.DB) []string {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			t.Fatal(err)
		}

		out = append(out, name)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return out
}

// workSamples is one sample of each entry the code writes directly under _work, _work/issues and .run.
func workSamples() []string {
	return []string{
		".git", ".gitignore", ".claude", "tasks/DEMO-1", "team", "bus/deliveries", "tasks/drafts", "tasks/epics", "shared/items", "shared/make", "tasks/research", "tasks/say",
		"cmux", "issues", "shared/tmp",
		".run/.DS_Store", "issues/.DS_Store", ".run/caches.lock", ".run/devkube-auth", ".run/devkube-deploy", ".run/.claude", ".run/areas", ".run/asks", ".run/backup", ".run/issue-x.md", ".run/jobs", ".run/launch",
		".run/patrol.crash", ".run/patrol.db", ".run/patrol.db-shm", ".run/patrol.db-wal", ".run/patrol.db.lock", ".run/patrol.json",
		".run/patrol.log", ".run/patrol.log.1", ".run/patrol.log.2", ".run/patrol.log.3", ".run/patrol.log.4", ".run/patrol.pid", ".run/profiles", ".run/refresh-x.log",
		".run/refresh.lock", ".run/remote-lan", ".run/remote-tailnet-off", ".run/steward", ".run/renovator-x.md", ".run/rollout", ".run/usage",
		"issues/.claude", "issues/808-demo.txt", "issues/ask-1.md", "issues/build", "issues/fix-1", "issues/flaky", "issues/planner",
		"issues/comment-1450.md", "issues/idle", "issues/i23-x.txt", "issues/issue-x.md", "issues/lanes", "issues/main", "issues/main.lock", "issues/notes",
		"issues/proposed-5", "issues/prompt-x.md",
		"issues/shot-1",
	}
}

func TestEveryTableAndEntryHasOwner(t *testing.T) {
	t.Parallel()

	man, err := NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	reg, err := patrol.Registry(man, featurelist.Declarations()...)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	tables := schemaTables(t, db)

	if got := reg.Unowned(tables, workSamples()); len(got.Tables) != 0 || len(got.Entries) != 0 {
		t.Errorf("no class or module names tables %v and entries %v", got.Tables, got.Entries)
	}

	got := reg.Unowned(append(slices.Clone(tables), "stray_table"), append(workSamples(), ".run/stray.txt"))
	if !slices.Equal(got.Tables, []string{"stray_table"}) || !slices.Equal(got.Entries, []string{".run/stray.txt"}) {
		t.Errorf("unowned tables %v and entries %v, want stray_table and .run/stray.txt", got.Tables, got.Entries)
	}
}
