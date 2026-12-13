package agents_test

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
)

type cardsJob struct {
	t      *testing.T
	db     *sql.DB
	root   string
	script string
}

// newCardsJob is a temp tree holding the keeper's cards script, a git `_work/` and a migrated database.
func newCardsJob(t *testing.T) *cardsJob {
	t.Helper()

	src, err := os.ReadFile(repotest.Path("scripts", "jobs", "store", "cards"))
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	j := &cardsJob{t: t, root: root, script: filepath.Join(root, "scripts", "jobs", "store", "cards")}
	j.write("scripts/jobs/store/cards", string(src))

	j.db, err = storetest.Open(t, &paths.Paths{DB: filepath.Join(root, ".run", "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	j.write("_work/tasks/LIVE-1/task.md", "card")
	j.write("_work/tasks/DONE-1/task.md", "card")
	j.write("_work/team/keeper/notes.md", "notes")
	j.write("_work/team/steward/notes.md", "notes")
	j.git("init", "-q")
	j.git("add", ".")
	j.git("-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false",
		"-c", "core.hooksPath=/dev/null", "commit", "-q", "-m", "cards")

	return j
}

func (j *cardsJob) write(path, body string) {
	j.t.Helper()

	root, err := os.OpenRoot(j.root)
	if err != nil {
		j.t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err = root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		j.t.Fatal(err)
	}

	if err = root.WriteFile(path, []byte(body), 0o600); err != nil {
		j.t.Fatal(err)
	}
}

func (j *cardsJob) git(args ...string) {
	j.t.Helper()

	args = append([]string{"-C", filepath.Join(j.root, "_work")}, args...)
	if out, err := exec.CommandContext(j.t.Context(), "git", args...).CombinedOutput(); err != nil {
		j.t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func (j *cardsJob) task(key, stage string) {
	j.t.Helper()

	if _, err := j.db.ExecContext(j.t.Context(), `INSERT INTO task (key, stage) VALUES (?, ?)`, key, stage); err != nil {
		j.t.Fatal(err)
	}
}

func (j *cardsJob) areaRun(area string, ended int, result string) {
	j.t.Helper()

	if _, err := j.db.ExecContext(j.t.Context(),
		`INSERT INTO area_run (area, kind, started, ended, result) VALUES (?, 'call', 1, ?, ?)`,
		area, ended, result); err != nil {
		j.t.Fatal(err)
	}
}

// dirtyLive modifies and adds files of one live task and leaves another's whole directory untracked.
func (j *cardsJob) dirtyLive() {
	j.t.Helper()
	j.task("LIVE-1", "research")
	j.task("LIVE-2", "research")
	j.write("_work/tasks/LIVE-1/task.md", "changed")
	j.write("_work/tasks/LIVE-1/notes.md", "new")
	j.write("_work/tasks/LIVE-2/task.md", "new")
}

func (j *cardsJob) want(code int, out string) {
	j.t.Helper()

	got, err := exec.CommandContext(j.t.Context(), "zsh", j.script).Output()

	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		j.t.Fatal(err)
	}

	gotCode := 0
	if exit != nil {
		gotCode = exit.ExitCode()
	}

	if gotCode != code || string(got) != out {
		j.t.Fatalf("exit %d, stdout %q, want exit %d, stdout %q", gotCode, got, code, out)
	}
}

func TestCardsSkipsLiveTasks(t *testing.T) {
	t.Parallel()

	j := newCardsJob(t)
	j.dirtyLive()
	j.want(0, "")
}

func TestCardsNamesTheRest(t *testing.T) {
	t.Parallel()

	j := newCardsJob(t)
	j.dirtyLive()
	j.task("DONE-1", "done")
	j.write("_work/tasks/DONE-1/task.md", "changed")
	j.write("_work/tasks/NOROW-1/task.md", "new")
	j.write("_work/team/LIVE-1/notes.md", "new")
	j.want(1, " M tasks/DONE-1/task.md\n?? tasks/NOROW-1/\n?? team/LIVE-1/\n")
}

func TestCardsSkipsOpenRunFolders(t *testing.T) {
	t.Parallel()

	j := newCardsJob(t)
	j.areaRun("keeper", 2, "ok")
	j.areaRun("keeper", 0, "")
	j.areaRun("steward", 2, "ok")
	j.areaRun("scribe", 0, "")
	j.write("_work/team/keeper/notes.md", "changed")
	j.write("_work/team/keeper/new.md", "new")
	j.write("_work/team/scribe/notes.md", "new")
	j.write("_work/team/steward/notes.md", "changed")
	j.write("_work/team/steward/new.md", "new")
	j.want(1, " M team/steward/notes.md\n?? team/steward/new.md\n")
}
