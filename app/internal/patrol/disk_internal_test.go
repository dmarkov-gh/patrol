package patrol

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// diskTestPatrol is a patrol whose repos and transcripts dirs are empty temp dirs.
func diskTestPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := pauseTestPatrol(t)
	p.paths.Repos = t.TempDir()
	p.tracker = tracker.New(p.db)
	p.sessions = session.NewWith(p.paths, p.db, rolestest.Must(), nil, &session.Profiles{
		Dirs: map[string]session.Profile{session.RoutePatrol: {ConfigDir: t.TempDir()}, session.RouteWork: {ConfigDir: t.TempDir()}},
	})
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, p.cards)
	p.runner = p.newRunner()
	useWork(p)

	return p
}

func TestRefreshDiskSample(t *testing.T) {
	t.Parallel()

	p := cleanPatrol(t)
	ctx, work := t.Context(), p.paths.Work

	touch(t, filepath.Join(work, "shared", "make", "copy", "x"), 0)
	touch(t, filepath.Join(p.paths.Run, "launch", "s.zsh"), 0)
	touch(t, filepath.Join(work, "issues", "main", "m"), 0)
	touch(t, filepath.Join(work, "issues", "build", "b"), 0)
	touch(t, filepath.Join(work, "issues", "batch", "b"), 0)
	touch(t, filepath.Join(work, "issues", "loose"), 0)

	old := time.Now().Add(-91 * 24 * time.Hour).Unix()
	_, err := p.db.ExecContext(ctx, `INSERT INTO disk_sample (at, class, bytes, files, oldest_at) VALUES (?, 'make', 1, 1, 1)`, old)
	noErrT(t, err)

	sample, _ := p.modules().Job("disk")
	noErrT(t, sample.Run(ctx))

	var rows, stale int

	noErrT(t, p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM disk_sample`).Scan(&rows))
	noErrT(t, p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM disk_sample WHERE at = ?`, old).Scan(&stale))

	if rows != len(p.cfg.DiskClasses) || stale != 0 {
		t.Fatalf("%d rows and %d stale, want one row per class (%d) and none stale", rows, stale, len(p.cfg.DiskClasses))
	}

	p.board.View(func(n *dashboard.Board) { checkBoardDisk(t, p, n.Disk) })
}

// checkBoardDisk: one row per class in class order, none with growth, make with its file and retention.
func checkBoardDisk(t *testing.T, p *Patrol, disk []web.DiskClass) {
	t.Helper()

	if len(disk) != len(p.cfg.DiskClasses) {
		t.Fatalf("board holds %d classes, want %d", len(disk), len(p.cfg.DiskClasses))
	}

	for i, row := range disk {
		c := p.cfg.DiskClasses[i]
		if row.Name != c.Name || row.Budget != int64(c.Budget) || row.ReportOnly != c.ReportOnly || row.Growth != nil {
			t.Errorf("row %d %+v, want class %s without growth", i, row, c.Name)
		}

		if row.Name == "make" && (row.Files != 1 || row.Retention != "6h") {
			t.Errorf("make row %+v", row)
		}

		checkStewardRows(t, &disk[i])
	}
}

// checkStewardRows: main-tree, build-tree, batch-tree and steward each count their one file.
func checkStewardRows(t *testing.T, row *web.DiskClass) {
	t.Helper()

	if (row.Name == "main-tree" || row.Name == "build-tree" || row.Name == "batch-tree" || row.Name == "steward") && row.Files != 1 {
		t.Errorf("%s row counts %d files, want 1", row.Name, row.Files)
	}
}

func TestAskUserFilesOnce(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	for range 2 {
		noErrT(t, p.AskUser(t.Context(), "keeper", &area.Ask{Text: "free space on the disk"}))
	}

	if asks := openAsks(t, p); len(asks) != 1 || asks[0].Agent != "keeper" {
		t.Fatalf("open asks %+v, want one keeper ask", asks)
	}
}

func TestDiskCheckLines(t *testing.T) {
	t.Parallel()

	p := diskTestPatrol(t)
	ctx, work := t.Context(), p.paths.Work

	touch(t, filepath.Join(work, "shared", "items", "77", "steps", "a.log"), 0)
	touch(t, filepath.Join(work, "shared", "make", "copy", "x"), 0)

	stale := time.Now().Add(-2 * p.cfg.Retention("make"))
	noErrT(t, os.Chtimes(filepath.Join(work, "shared", "make", "copy"), stale, stale))

	lines, err := p.DiskCheck(ctx)
	if err != nil {
		t.Fatal(err)
	}

	all := strings.Join(lines, "\n")
	for _, want := range []string{"shared/items/77 has no item row", "class make holds files older"} {
		if !strings.Contains(all, want) {
			t.Errorf("no line with %q in:\n%s", want, all)
		}
	}

	if len(lines) != 2 {
		t.Errorf("lines %q, want those two only", lines)
	}
}

func TestDiskCheckAfterSleep(t *testing.T) {
	t.Parallel()

	p := diskTestPatrol(t)
	ctx, dir := t.Context(), filepath.Join(p.paths.Work, "shared", "make", "copy")
	runs := jobrun.NewRepository(p.db)

	i := slices.IndexFunc(p.cfg.DiskClasses, func(c diskuse.Class) bool { return c.Name == diskuse.ClassMake })
	p.cfg.DiskClasses[i].Budget, p.cfg.DiskClasses[i].Trim = 1, time.Hour

	touch(t, filepath.Join(dir, "x"), 0)
	noErrT(t, os.WriteFile(filepath.Join(dir, "x"), []byte("x"), 0o600))

	keep := p.cfg.Retention(diskuse.ClassMake)
	stale := time.Now().Add(-2 * keep)
	noErrT(t, os.Chtimes(dir, stale, stale))
	noErrT(t, diskuse.NewRepository(p.db).Insert(ctx, time.Now().Add(-diskuse.CleanWait-time.Hour).Unix(),
		[]diskuse.Usage{{Class: diskuse.ClassMake, Bytes: 2}}))

	ran := func(job string, at time.Time) {
		t.Helper()
		noErrT(t, runs.Add(ctx, job, "patrol", "store", jobrun.StatusDone, "", at, at))
	}
	check := func() string {
		t.Helper()

		lines, err := p.DiskCheck(ctx)
		noErrT(t, err)

		return strings.Join(lines, "\n")
	}

	ran("store-prune", stale.Add(keep/2))
	ran("cache-clean", time.Now().Add(-24*time.Hour))

	if got := check(); got != "" {
		t.Errorf("before the missed runs: %q, want nothing", got)
	}

	ran("store-prune", time.Now())
	ran("cache-clean", time.Now())

	got := check()
	for _, want := range []string{"class make holds files older", "class make is past its budget"} {
		if !strings.Contains(got, want) {
			t.Errorf("after the runs: no %q in %q", want, got)
		}
	}
}

func TestDiskCheckPruneDuringScan(t *testing.T) {
	t.Parallel()

	p := diskTestPatrol(t)
	ctx, dir := t.Context(), filepath.Join(p.paths.Work, "shared", "make", "copy")
	runs := jobrun.NewRepository(p.db)

	touch(t, filepath.Join(dir, "x"), 0)

	keep := p.cfg.Retention(diskuse.ClassMake)
	stale := time.Now().Add(-2 * keep)
	noErrT(t, os.Chtimes(dir, stale, stale))

	for _, at := range []time.Time{stale.Add(keep / 2), time.Now().Add(time.Hour)} {
		noErrT(t, runs.Add(ctx, "store-prune", "patrol", "store", jobrun.StatusDone, "", at, at))
	}

	lines, err := p.DiskCheck(ctx)
	noErrT(t, err)

	if len(lines) != 0 {
		t.Errorf("lines %q, want none", lines)
	}
}

func TestDiskCheckDuringClean(t *testing.T) {
	t.Parallel()

	const budget = "class make is past its budget"

	for _, tc := range []struct {
		name string
		add  func(t *testing.T, runs *jobrun.Repository)
		want bool
	}{
		{"running", func(t *testing.T, runs *jobrun.Repository) {
			t.Helper()
			_, err := runs.Open(t.Context(), "cache-clean", "patrol", "store", time.Now())
			noErrT(t, err)
		}, false},
		{"ended during the scan", func(t *testing.T, runs *jobrun.Repository) {
			t.Helper()
			noErrT(t, runs.Add(t.Context(), "cache-clean", "patrol", "store", jobrun.StatusDone, "", time.Now(), time.Now().Add(time.Hour)))
		}, false},
		{"ended before the scan", func(t *testing.T, runs *jobrun.Repository) {
			t.Helper()

			at := time.Now().Add(-time.Minute)
			noErrT(t, runs.Add(t.Context(), "cache-clean", "patrol", "store", jobrun.StatusDone, "", at, at))
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := diskTestPatrol(t)
			dir := filepath.Join(p.paths.Work, "shared", "make", "copy")

			i := slices.IndexFunc(p.cfg.DiskClasses, func(c diskuse.Class) bool { return c.Name == diskuse.ClassMake })
			p.cfg.DiskClasses[i].Budget, p.cfg.DiskClasses[i].Trim = 1, time.Hour

			touch(t, filepath.Join(dir, "x"), 0)
			noErrT(t, os.WriteFile(filepath.Join(dir, "x"), []byte("xx"), 0o600))
			noErrT(t, diskuse.NewRepository(p.db).Insert(t.Context(), time.Now().Add(-2*time.Minute).Unix(),
				[]diskuse.Usage{{Class: diskuse.ClassMake, Bytes: 2}}))

			tc.add(t, jobrun.NewRepository(p.db))

			lines, err := p.DiskCheck(t.Context())
			noErrT(t, err)

			if got := strings.Contains(strings.Join(lines, "\n"), budget); got != tc.want {
				t.Errorf("budget line present %v, want %v: %q", got, tc.want, lines)
			}
		})
	}
}

func TestDiskCheckDeferredClean(t *testing.T) {
	t.Parallel()

	const past, under = 2, 0

	type sample struct {
		ago   time.Duration
		bytes int64
	}

	for _, tc := range []struct {
		name    string
		samples []sample
		cleaned []time.Duration
		skipped bool
		trim    bool
		runs    []time.Duration
		want    bool
	}{
		{name: "no sample"},
		{name: "only skipped", samples: []sample{{time.Hour, past}}, skipped: true},
		{name: "cleaned before the streak", samples: []sample{{3 * time.Hour, past}, {2 * time.Hour, under}, {time.Hour, past}},
			cleaned: []time.Duration{150 * time.Minute}},
		{name: "cleaned in the streak", samples: []sample{{2 * time.Hour, past}}, cleaned: []time.Duration{time.Hour}, want: true},
		{name: "never cleaned", samples: []sample{{diskuse.CleanWait + time.Hour, past}}, skipped: true, want: true},
		{name: "trim not run", samples: []sample{{time.Minute, past}}, trim: true},
		{name: "trim run before the streak", samples: []sample{{time.Minute, past}}, trim: true,
			runs: []time.Duration{2 * time.Minute}},
		{name: "trim run in the streak", samples: []sample{{2 * time.Minute, past}}, trim: true,
			runs: []time.Duration{time.Minute}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := diskTestPatrol(t)
			ctx, dir := t.Context(), filepath.Join(p.paths.Work, "shared", "make", "copy")

			i := slices.IndexFunc(p.cfg.DiskClasses, func(c diskuse.Class) bool { return c.Name == diskuse.ClassMake })
			c := &p.cfg.DiskClasses[i]
			c.Budget, c.Clean, c.Trim = 1, []string{"true"}, 0

			if tc.trim {
				c.Clean, c.Trim = nil, time.Hour
			}

			touch(t, filepath.Join(dir, "x"), 0)
			noErrT(t, os.WriteFile(filepath.Join(dir, "x"), []byte("xx"), 0o600))

			for _, ago := range tc.runs {
				at := time.Now().Add(-ago)
				noErrT(t, jobrun.NewRepository(p.db).Add(ctx, "cache-clean", "patrol", "store", jobrun.StatusDone, "", at, at))
			}

			repo := diskuse.NewRepository(p.db)
			for _, s := range tc.samples {
				noErrT(t, repo.Insert(ctx, time.Now().Add(-s.ago).Unix(), []diskuse.Usage{{Class: diskuse.ClassMake, Bytes: s.bytes}}))
			}

			event := func(ago time.Duration, payload map[string]string) {
				t.Helper()

				_, err := journal.Record(ctx, p.db, &journal.Event{Kind: dashboard.PrunedKind("store"), Actor: "patrol",
					At: time.Now().Add(-ago).Unix(), Payload: journal.JSON(payload)})
				noErrT(t, err)
			}

			for _, ago := range tc.cleaned {
				event(ago, map[string]string{"class": diskuse.ClassMake})
			}

			if tc.skipped {
				event(time.Minute, map[string]string{"class": diskuse.ClassMake, "reason": "a step is open"})
			}

			lines, err := p.DiskCheck(ctx)
			noErrT(t, err)

			if got := strings.Contains(strings.Join(lines, "\n"), "disk class make"); got != tc.want {
				t.Errorf("budget line present %v, want %v: %q", got, tc.want, lines)
			}
		})
	}
}

func TestDiskRootsMapsLaneModules(t *testing.T) {
	t.Parallel()

	work, root := filepath.Join(t.TempDir(), "_work"), t.TempDir()
	original := laneModulesOriginal(work, root)

	for path, want := range map[string]string{
		filepath.Join(work, "issues", "lanes", "i7", "ui", "node_modules", "a", "b.js"): filepath.Join(root, "ui", "node_modules", "a", "b.js"),
		filepath.Join(work, "issues", "lanes", "i7", "ui", "src", "a.ts"):               "",
		filepath.Join(work, "issues", "lanes", "i7", "ui", "node_modules"):              "",
		filepath.Join(work, "issues", "lanes", "i7"):                                    "",
		filepath.Join(work, "tasks", "K-1", "ui", "node_modules", "a"):                  "",
		filepath.Join(root, "ui", "node_modules", "a"):                                  "",
	} {
		if got := original(path); got != want {
			t.Errorf("original(%s) = %q, want %q", path, got, want)
		}
	}
}
