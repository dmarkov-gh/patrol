package agents

import (
	"os"
	"strings"
	"testing"
	"time"

	"patrol/internal/repotest"
)

const migration = "app/internal/store/migrations/1_a.sql"

func newMigrationsTree(t *testing.T) tree {
	t.Helper()

	script, err := os.ReadFile(repotest.Path("scripts", "jobs", "store", "migrations-edited"))
	if err != nil {
		t.Fatal(err)
	}

	r := tree{t: t, root: t.TempDir()}
	r.write("scripts/jobs/store/migrations-edited", string(script), 0o755)

	if out, err := r.run("git", "init", "-q"); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	return r
}

func (r tree) commitAt(msg string, at time.Time) {
	r.t.Helper()

	r.stage()

	date := at.Format(time.RFC3339)

	out, err := r.run("env", "GIT_COMMITTER_DATE="+date, "GIT_AUTHOR_DATE="+date,
		"git", "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", msg)
	if err != nil {
		r.t.Fatalf("git commit: %v\n%s", err, out)
	}
}

const migrationsJob = "scripts/jobs/store/migrations-edited"

// migrationTimes are now and a time past the job's 48 hours.
func migrationTimes() (now, old time.Time) {
	now = time.Now()

	return now, now.Add(-72 * time.Hour)
}

func TestMigrationsEditedAddedOnly(t *testing.T) {
	now, _ := migrationTimes()

	t.Parallel()

	r := newMigrationsTree(t)
	r.write(migration, "create table a (id int);\n", 0o644)
	r.commitAt("add", now)

	if out, err := r.run("zsh", migrationsJob); err != nil || out != "" {
		t.Fatalf("an added migration: err %v, out %q", err, out)
	}
}

func TestMigrationsEditedModifiedDeletedRenamed(t *testing.T) {
	now, old := migrationTimes()

	t.Parallel()

	for name, change := range map[string]func(r tree){
		"modify": func(r tree) { r.write(migration, "create table b (id int);\n", 0o644) },
		"delete": func(r tree) { _ = os.Remove(r.root + "/" + migration) },
		"rename": func(r tree) {
			if out, err := r.run("git", "mv", migration, "app/internal/store/migrations/2_a.sql"); err != nil {
				t.Fatalf("git mv: %v\n%s", err, out)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := newMigrationsTree(t)
			r.write(migration, "create table a (id int);\n", 0o644)
			r.commitAt("add", old)
			change(r)
			r.commitAt("edit applied", now)

			out, err := r.run("zsh", migrationsJob)
			if err == nil || !strings.Contains(out, "edit applied") || !strings.Contains(out, "_a.sql") {
				t.Fatalf("%s: err %v, out %q", name, err, out)
			}
		})
	}
}

func TestMigrationsEditedDeletedBeforeTheSchema(t *testing.T) {
	now, old := migrationTimes()

	t.Parallel()

	r := newMigrationsTree(t)
	r.write("app/internal/store/migrations/0_old.sql", "create table o (id int);\n", 0o644)
	r.commitAt("add", old)
	_ = os.Remove(r.root + "/app/internal/store/migrations/0_old.sql")
	r.write("app/internal/store/migrations/20261128125900_schema.sql", "create table o (id int);\n", 0o644)
	r.commitAt("squash", now)

	if out, err := r.run("zsh", migrationsJob); err != nil || out != "" {
		t.Fatalf("a squash: err %v, out %q", err, out)
	}

	r.write(migration, "create table a (id int);\n", 0o644)
	r.commitAt("add", now)
	r.write(migration, "create table b (id int);\n", 0o644)
	r.commitAt("edit applied", now)

	if out, err := r.run("zsh", migrationsJob); err == nil || !strings.Contains(out, "edit applied") {
		t.Fatalf("an edit after a squash: err %v, out %q", err, out)
	}
}

func TestMigrationsEditedRenamedAfterTheSchema(t *testing.T) {
	now, old := migrationTimes()

	t.Parallel()

	const post = "app/internal/store/migrations/30000000000000_a.sql"

	r := newMigrationsTree(t)
	r.write("app/internal/store/migrations/20261128125900_schema.sql", "create table s (id int);\n", 0o644)
	r.write(post, "create table a (id int);\n", 0o644)
	r.commitAt("add", old)

	if out, err := r.run("git", "mv", post, "app/internal/store/migrations/30000000000001_a.sql"); err != nil {
		t.Fatalf("git mv: %v\n%s", err, out)
	}

	r.commitAt("rename applied", now)

	if out, err := r.run("zsh", migrationsJob); err == nil || !strings.Contains(out, "rename applied") {
		t.Fatalf("a rename after the schema: err %v, out %q", err, out)
	}
}

func TestMigrationsEditedOlderThan48h(t *testing.T) {
	_, old := migrationTimes()

	t.Parallel()

	r := newMigrationsTree(t)
	r.write(migration, "create table a (id int);\n", 0o644)
	r.commitAt("add", old.Add(-time.Hour))
	r.write(migration, "create table b (id int);\n", 0o644)
	r.commitAt("edit", old)

	if out, err := r.run("zsh", migrationsJob); err != nil || out != "" {
		t.Fatalf("an old edit: err %v, out %q", err, out)
	}
}
