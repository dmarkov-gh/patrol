package store

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/web"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

// fakeHost is the module's Host over a real database; reg, board, roots and asks serve the disk-free and cache-clean jobs.
type fakeHost struct {
	db    *sql.DB
	reg   *checks.Registry
	board *dashboard.Keeper
	roots diskuse.Roots
	asks  []string
	// busy makes QuietSteps refuse as with a step open; released counts the holds it ended.
	busy     bool
	released int
	// scan, when set, answers ScanDisk.
	scan func() *diskuse.Result
	// deferred answers DeferredCleans.
	deferred map[string]bool
}

func (h *fakeHost) DeferredCleans(context.Context, time.Time) (map[string]bool, error) {
	return h.deferred, nil
}

// The retentions and limits a test site sets; a zero one is filled in by withKeeps.
const (
	testSampleKeep = 90 * 24 * time.Hour
	testVacuumFree = 0.2
	testLooseKiB   = 64
	testBackups    = 3
)

// withKeeps is c with the store's retentions and limits a site sets, those c leaves zero.
func withKeeps(c *Config) *Config {
	c.DiskSampleKeep = cmp.Or(c.DiskSampleKeep, testSampleKeep)
	c.VacuumFree = cmp.Or(c.VacuumFree, testVacuumFree)
	c.LooseMaxKiB = cmp.Or(c.LooseMaxKiB, testLooseKiB)
	c.BackupKeep = cmp.Or(c.BackupKeep, testBackups)

	return c
}

func (*fakeHost) Stderr() io.Writer { return io.Discard }

func (h *fakeHost) QuietSteps(context.Context) (release func(), ok bool, err error) {
	if h.busy {
		return nil, false, nil
	}

	return func() { h.released++ }, true, nil
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}

func (h *fakeHost) CheckRegistry() *checks.Registry { return h.reg }

func (h *fakeHost) DiskRoots() *diskuse.Roots { return &h.roots }

func (h *fakeHost) AskUser(_ context.Context, agent string, a *area.Ask) error {
	h.asks = append(h.asks, agent+": "+a.Text)

	return nil
}

func (*fakeHost) Ready(string) bool { return true }

func (*fakeHost) Dismiss(string) {}

func (*fakeHost) Push(...string) {}

func (*fakeHost) RunNow(...string) {}

func (*fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (*fakeHost) Failf(context.Context, string, string, ...any) {}

func (h *fakeHost) Board() *dashboard.Keeper { return h.board }

func (*fakeHost) Prune(context.Context, string) error { return nil }

func (h *fakeHost) ScanDisk(context.Context) (*diskuse.Result, error) {
	if h.scan != nil {
		return h.scan(), nil
	}

	return &diskuse.Result{}, nil
}

func (*fakeHost) Cleanup(context.Context, string) error { return nil }

func (*fakeHost) RefreshCleanup(context.Context) error { return nil }

func (*fakeHost) Reset(context.Context) error { return nil }

// callsClass is the calls class of a module with a 720h call keep, over a database holding calls 31 and 29 days old, each
// with its patrol db query.
func callsClass(t *testing.T) (*sql.DB, *features.Reclaim, time.Time) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	m := New(&fakeHost{db: db}, withKeeps(&Config{CallKeep: 720 * time.Hour})).Module()

	i := slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Class == classCalls })
	if i < 0 {
		t.Fatal("no calls class")
	}

	now := time.Now()

	if _, err = db.ExecContext(t.Context(), `DELETE FROM call`); err != nil {
		t.Fatal(err)
	}

	for _, days := range []int{31, 29} {
		_, err = db.ExecContext(t.Context(), `INSERT INTO call (at, session, command, verdict, reason) VALUES (?, 'steward', 'ls', 'allow', '')`,
			now.Add(-time.Duration(days)*24*time.Hour).Unix())
		if err != nil {
			t.Fatal(err)
		}

		_, err = db.ExecContext(t.Context(), `INSERT INTO db_query (target, call_id, sql, at, status)
			SELECT 'demo', id, 'select 1', at, 'ok' FROM call ORDER BY id DESC LIMIT 1`)
		if err != nil {
			t.Fatal(err)
		}
	}

	return db, &m.Reclaim[i], now
}

func TestPruneJournalsCompactedSize(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2000)
			INSERT INTO mark (name, value, at) SELECT 'm' || i, hex(randomblob(1000)), 0 FROM n`,
		`DELETE FROM mark`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	if err = New(&fakeHost{db: db}, withKeeps(&Config{})).prune(t.Context()); err != nil {
		t.Fatal(err)
	}

	var text string
	if err = db.QueryRowContext(t.Context(), `SELECT text FROM event WHERE kind = ?`, dashboard.PrunedKind(Name)).Scan(&text); err != nil {
		t.Fatalf("no %s event: %v", dashboard.PrunedKind(Name), err)
	}

	if !strings.HasPrefix(text, "compacted the database, ") {
		t.Errorf("event text %q, want the compacted sizes", text)
	}
}

// workGit runs git in dir, unsigned, without auto gc and without the user's git config.
func workGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	env := append(proc.Unsigned(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")

	out, err := proc.GitEnv(t.Context(), dir, env, append([]string{"-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

// randomFile writes size incompressible bytes to name.
func randomFile(t *testing.T, name string, size int) {
	t.Helper()

	data := make([]byte, size)
	_, _ = rand.Read(data)

	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func loose(t *testing.T, dir string) int64 {
	t.Helper()

	n, err := looseKiB(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func pruneRig(t *testing.T, work string) (*Store, *fakeHost) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{db: db}

	return New(h, withKeeps(&Config{Paths: &paths.Paths{Work: work, Run: filepath.Join(work, ".run")}})), h
}

func packedEvents(t *testing.T, h *fakeHost) int {
	t.Helper()

	return skipEvents(t, h, "packed the loose git objects of _work, ")
}

func TestPrunePacksWorkGit(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	workGit(t, work, "init", "-q")
	randomFile(t, filepath.Join(work, "committed"), 100<<10)
	workGit(t, work, "add", "committed")
	workGit(t, work, "commit", "-q", "-m", "one")

	stray := filepath.Join(t.TempDir(), "stray")
	randomFile(t, stray, 100<<10)
	unreachable := workGit(t, work, "hash-object", "-w", stray)

	randomFile(t, filepath.Join(work, "untracked"), 1<<10)

	lock := filepath.Join(work, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if n := loose(t, work); n < testLooseKiB {
		t.Fatalf("%d KiB loose before prune, want at least %d", n, testLooseKiB)
	}

	s, h := pruneRig(t, work)
	if err := s.prune(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := loose(t, work); n != 0 {
		t.Errorf("%d KiB loose after prune, want every object packed, the unreachable one too", n)
	}

	if got := workGit(t, work, "cat-file", "-s", unreachable); got != "102400" {
		t.Errorf("unreachable blob size %s, want it kept", got)
	}

	for _, f := range []string{lock, filepath.Join(work, "committed"), filepath.Join(work, "untracked")} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}

	if n := packedEvents(t, h); n != 1 {
		t.Errorf("%d packed events, want 1", n)
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}

	workGit(t, work, "add", "untracked")
	workGit(t, work, "commit", "-q", "-m", "two")
}

func TestPruneLeavesSmallWorkGit(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		size   int
		nested bool
	}{
		"below the threshold":          {size: 16 << 10},
		"no git of its own in another": {size: 200 << 10, nested: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			repo := t.TempDir()
			workGit(t, repo, "init", "-q")
			randomFile(t, filepath.Join(repo, "blob"), c.size)
			workGit(t, repo, "hash-object", "-w", "blob")

			work := repo
			if c.nested {
				work = filepath.Join(repo, "_work")
				if err := os.Mkdir(work, 0o750); err != nil {
					t.Fatal(err)
				}
			}

			before := loose(t, repo)

			s, h := pruneRig(t, work)
			if err := s.prune(t.Context()); err != nil {
				t.Fatal(err)
			}

			if after := loose(t, repo); after != before {
				t.Errorf("loose %d KiB, was %d; want no repack", after, before)
			}

			if n := packedEvents(t, h); n != 0 {
				t.Errorf("%d packed events, want none", n)
			}
		})
	}
}

func TestCallsClassUsesConfiguredKeep(t *testing.T) {
	t.Parallel()

	db, c, now := callsClass(t)

	if got, err := c.Held(t.Context(), now, c.Keep); c.Keep != 720*time.Hour || err != nil || got.Count != 2 {
		t.Fatalf("keep %s, held %+v, %v; want 720h and the 31-day-old call and query", c.Keep, got, err)
	}

	if _, err := c.Drop(t.Context(), now, c.Keep); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"call", "db_query"} {
		var left, oldest int64
		if err := db.QueryRowContext(t.Context(), `SELECT count(*), min(at) FROM `+table).Scan(&left, &oldest); err != nil {
			t.Fatal(err)
		}

		if left != 1 || oldest < now.Add(-30*24*time.Hour).Unix() {
			t.Errorf("%d %s rows left, the oldest at %d; want only the 29-day-old one", left, table, oldest)
		}
	}
}

// diskFreeRig is the module with the disk-free job check registered, over a temp work dir.
func diskFreeRig(t *testing.T, warn, stop int) (*Store, *fakeHost) {
	t.Helper()

	cfg, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte("checks: {disk-free: {type: job}}\n")}, "checks",
		new(checks.Config))
	if err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{reg: checks.NewRegistry(cfg, t.TempDir()), board: dashboard.NewKeeper("", nil, nil)}

	return New(h, withKeeps(&Config{Paths: &paths.Paths{Work: t.TempDir(), Run: t.TempDir()}, DiskFreeWarn: warn, DiskFreeStop: stop})), h
}

func diskFreeState(h *fakeHost) checks.State {
	list := h.reg.Statuses()
	for i := range list {
		if list[i].Name == CheckDiskFree {
			return list[i].State
		}
	}

	return ""
}

func TestReadDiskFreeFeedsCheck(t *testing.T) {
	t.Parallel()

	s, h := diskFreeRig(t, 101, 100)
	for range 2 {
		if err := s.readDiskFree(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if st := diskFreeState(h); st != checks.Down {
		t.Errorf("below stop the check is %s, want down", st)
	}

	if len(h.asks) != 1 || !strings.HasPrefix(h.asks[0], "keeper: ") {
		t.Errorf("asks %q, want one keeper ask across two runs", h.asks)
	}
}

func TestReadDiskFreeAsksAgainAfterRise(t *testing.T) {
	t.Parallel()

	s, h := diskFreeRig(t, 101, 100)

	for _, stop := range []int{100, 100, 0, 100} {
		s.c.DiskFreeStop = stop
		if err := s.readDiskFree(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if len(h.asks) != 2 {
		t.Errorf("asks %q, want one per drop below stop, the answered one not filed again", h.asks)
	}
}

func TestReadDiskFreeUpAboveStop(t *testing.T) {
	t.Parallel()

	s, h := diskFreeRig(t, 1, 0)
	if err := s.readDiskFree(t.Context()); err != nil {
		t.Fatal(err)
	}

	var view *dashboard.DiskFree

	h.board.View(func(n *dashboard.Board) { view = n.DiskFree })

	if st := diskFreeState(h); st != checks.Up || len(h.asks) != 0 || view == nil || view.Stop != 0 || view.Warn != 1 {
		t.Errorf("at or above stop: check %s, asks %q, board %+v", st, h.asks, view)
	}
}

// cleanRig is the module over classes big (past its 1K budget), small (under 1G) and a report-only one, each cleaned by
// touching its marker under marks.
func cleanRig(t *testing.T) (s *Store, h *fakeHost, marks string) {
	t.Helper()

	caches, marks := t.TempDir(), t.TempDir()

	for _, dir := range []string{"big", "small", "report"} {
		if err := os.MkdirAll(filepath.Join(caches, dir), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(caches, dir, "f"), make([]byte, 64<<10), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	class := func(name string, budget diskuse.Size, report bool) diskuse.Class {
		c := diskuse.Class{Name: name, Root: diskuse.RootCaches, Globs: []string{name}, Owner: "t", Budget: budget, ReportOnly: report}
		if !report {
			c.Clean = []string{"touch", filepath.Join(marks, name)}
		}

		return c
	}

	report := class("report", 1, true)
	report.Clean = []string{"touch", filepath.Join(marks, "report")}

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	h = &fakeHost{db: db, board: dashboard.NewKeeper("", nil, nil), roots: diskuse.Roots{Caches: caches}}
	s = New(h, withKeeps(&Config{Paths: &paths.Paths{Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run")},
		DiskClasses: []diskuse.Class{class("big", 1<<10, false), class("small", 1<<30, false), report}}))

	return s, h, marks
}

func cleaned(marks, name string) bool {
	_, err := os.Stat(filepath.Join(marks, name))

	return err == nil
}

func TestCleanCachesPastBudget(t *testing.T) {
	t.Parallel()

	s, h, marks := cleanRig(t)

	hostDir := filepath.Join(h.roots.Caches, "patrol-host", "build", "go-build")
	if err := os.MkdirAll(hostDir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(hostDir, "f"), make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}

	s.c.DiskClasses = append(s.c.DiskClasses, diskuse.Class{Name: "host", Root: diskuse.RootCaches,
		Globs: []string{"patrol-host/build/go-build"}, Owner: "t", Budget: 1 << 10,
		Clean: []string{"sh", "-c", `printf %s "$1" > "$0"`, filepath.Join(marks, "host"), "{path}"}})

	scans := 0
	h.scan = func() *diskuse.Result {
		scans++

		return &diskuse.Result{}
	}

	if err := s.cleanCaches(t.Context()); err != nil {
		t.Fatal(err)
	}

	if scans != 1 {
		t.Errorf("%d disk scans after the cleans, want one", scans)
	}

	for name, want := range map[string]bool{"big": true, "small": false, "report": false} {
		if got := cleaned(marks, name); got != want {
			t.Errorf("class %s cleaned %v, want %v", name, got, want)
		}
	}

	if got, err := os.ReadFile(filepath.Join(marks, "host")); err != nil || string(got) != hostDir {
		t.Errorf("host clean got path %q (%v), want %s", got, err, hostDir)
	}

	if h.released != 1 {
		t.Errorf("runner hold released %d times, want once", h.released)
	}
}

func TestCleanCachesTrimsWhileStepsOpen(t *testing.T) {
	t.Parallel()

	s, h, _ := cleanRig(t)
	h.busy = true

	old := filepath.Join(h.roots.Caches, "trimmed", "00", "aa-a")
	fresh := filepath.Join(h.roots.Caches, "trimmed", "00", "bb-a")

	for _, f := range []string{old, fresh} {
		if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(f, make([]byte, 64<<10), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	at := time.Now().Add(-5 * time.Hour)
	if err := os.Chtimes(old, at, at); err != nil {
		t.Fatal(err)
	}

	s.c.DiskClasses = append(s.c.DiskClasses, diskuse.Class{Name: "trimmed", Root: diskuse.RootCaches, Globs: []string{"trimmed"},
		Owner: "t", Budget: 1, Trim: 3 * time.Hour})

	if err := s.cleanCaches(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old entry stayed: %v", err)
	}

	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("the fresh entry went: %v", err)
	}

	if n := skipEvents(t, h, "trimmed the trimmed cache past its budget"); n != 1 {
		t.Errorf("%d trim events, want 1", n)
	}
}

func TestCleanCachesCutByStop(t *testing.T) {
	t.Parallel()

	host := proc.NewHost()
	defer host.HoldGroups()()

	s, h, marks := cleanRig(t)
	started := filepath.Join(marks, "started")
	s.c.DiskClasses[0].Clean = []string{"sh", "-c", `touch "$0"; sleep 60`, started}

	scans := 0
	h.scan = func() *diskuse.Result {
		scans++

		return &diskuse.Result{}
	}

	done := make(chan error, 1)

	go func() { done <- s.cleanCaches(proc.With(t.Context(), host)) }()

	for deadline := time.Now().Add(20 * time.Second); !cleaned(marks, "started"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the clean did not start")
		}
	}

	defer host.EndHeld()()

	if err := <-done; err != nil {
		t.Fatalf("a cut clean = %v, want no error", err)
	}

	if scans != 0 {
		t.Errorf("%d disk scans after a cut clean, want none", scans)
	}

	var n int

	err := h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE kind = ?`, dashboard.PrunedKind(Name)).Scan(&n)
	if err != nil || n != 0 {
		t.Errorf("%d events, %v, want no clean journaled", n, err)
	}
}

// waitsForMeasure reports whether a goroutine in cleanCaches is blocked on a mutex.
func waitsForMeasure() bool {
	buf := make([]byte, 1<<20)

	for g := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "[sync.Mutex.Lock") && strings.Contains(g, "(*Store).cleanCaches(") {
			return true
		}
	}

	return false
}

func TestCleanCachesMeasuresAfterOlderScan(t *testing.T) {
	t.Parallel()

	s, h, _ := cleanRig(t)
	h.busy = true

	old := filepath.Join(h.roots.Caches, "trimmed", "00", "aa-a")
	if err := os.MkdirAll(filepath.Dir(old), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(old, make([]byte, 64<<10), 0o600); err != nil {
		t.Fatal(err)
	}

	at := time.Now().Add(-5 * time.Hour)
	if err := os.Chtimes(old, at, at); err != nil {
		t.Fatal(err)
	}

	s.c.DiskClasses = append(s.c.DiskClasses, diskuse.Class{Name: "trimmed", Root: diskuse.RootCaches, Globs: []string{"trimmed"},
		Owner: "t", Budget: 1, Trim: 3 * time.Hour})

	var scans atomic.Int32

	scanning, resume := make(chan struct{}), make(chan struct{})
	h.scan = func() *diskuse.Result {
		var size int64
		if info, err := os.Stat(old); err == nil {
			size = info.Size()
		}

		if scans.Add(1) == 1 {
			close(scanning)
			<-resume
		}

		return &diskuse.Result{Classes: []diskuse.Usage{{Class: "trimmed", Bytes: size}}}
	}

	h.deferred = map[string]bool{"trimmed": true}

	sampled, trimmed := make(chan error, 1), make(chan struct{})

	var trimErr error

	go func() { sampled <- s.sampleDisk(t.Context()) }()

	testkit.Await(t, "the older scan", scanning)

	go func() {
		defer close(trimmed)

		trimErr = s.cleanCaches(t.Context())
	}()

	testkit.Eventually(t, "cache-clean waits or ends", func() bool {
		select {
		case <-trimmed:
			return true
		default:
			return waitsForMeasure()
		}
	})

	if _, err := os.Stat(old); err != nil {
		t.Errorf("the trim did not wait for the older scan: %v", err)
	}

	close(resume)
	testkit.Await(t, "cache-clean", trimmed)

	if err := errors.Join(<-sampled, trimErr); err != nil {
		t.Fatal(err)
	}

	samples, err := diskuse.NewRepository(h.db).Latest(t.Context())
	if err != nil || len(samples) != 1 || samples[0].Bytes != 0 {
		t.Errorf("latest samples %+v, %v; want the size after the trim", samples, err)
	}

	var rows []web.DiskClass

	h.board.View(func(n *dashboard.Board) { rows = n.Disk })

	i := slices.IndexFunc(rows, func(r web.DiskClass) bool { return r.Name == "trimmed" })
	if i < 0 || rows[i].Bytes != 0 || !rows[i].AwaitsClean {
		t.Errorf("board rows %+v, want trimmed at the size after the trim", rows)
	}
}

func TestCleanCachesSkipsWhileStepsOpen(t *testing.T) {
	t.Parallel()

	s, h, marks := cleanRig(t)
	h.busy = true

	if err := s.cleanCaches(t.Context()); err != nil || cleaned(marks, "big") {
		t.Fatalf("cleaned with a step open: %v", err)
	}

	if err := s.cleanCaches(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := skipEvents(t, h, "a step or a warm run of main is open"); n != 1 {
		t.Errorf("%d skip events for the open step, want 1", n)
	}

	unlock, ok, err := diskuse.TryCleanCaches(s.c.Paths.Run)
	if !ok || err != nil {
		t.Fatalf("the caches lock stayed taken: %v, %v", ok, err)
	}

	unlock()
}

func TestCleanCachesSkipsWhileBuildRuns(t *testing.T) {
	t.Parallel()

	s, h, marks := cleanRig(t)

	build, err := diskuse.ShareCaches(s.c.Paths.Run, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer build()

	if err = s.cleanCaches(t.Context()); err != nil || cleaned(marks, "big") || h.released != 0 {
		t.Fatalf("cleaned during a build: %v, released %d", err, h.released)
	}

	if err = s.cleanCaches(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := skipEvents(t, h, "a build holds the caches lock"); n != 1 {
		t.Errorf("%d skip events for the build lock, want 1", n)
	}
}

func skipEvents(t *testing.T, h *fakeHost, reason string) int {
	t.Helper()

	var n int

	err := h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE kind = ? AND payload LIKE ?`,
		dashboard.PrunedKind(Name), "%"+reason+"%").Scan(&n)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func TestStoreKeysAreConfigured(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, day := range []string{"2026-01-01", "2026-01-02", "2026-01-03"} {
		if err := os.MkdirAll(filepath.Join(dir, "backup"), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, "backup", "patrol-"+day+".db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for keep, want := range map[int]int{1: 2, 2: 1, 3: 0} {
		m := New(&fakeHost{}, withKeeps(&Config{Paths: &paths.Paths{DB: filepath.Join(dir, "patrol.db")}, BackupKeep: keep,
			DiskSampleKeep: 48 * time.Hour})).Module()

		i := slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Class == classBackups })

		got, err := m.Reclaim[i].Held(t.Context(), time.Now(), 0)
		if err != nil || got.Count != want {
			t.Errorf("backup_keep %d: %d old copies, %v; want %d", keep, got.Count, err, want)
		}

		j := slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Class == classDiskSamples })
		if m.Reclaim[j].Keep != 48*time.Hour {
			t.Errorf("disk_sample_keep: the class keeps %v, want 48h", m.Reclaim[j].Keep)
		}
	}
}

func TestPruneUsesTheConfiguredLooseMax(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	workGit(t, work, "init", "-q")
	randomFile(t, filepath.Join(work, "committed"), 200<<10)
	workGit(t, work, "add", "committed")
	workGit(t, work, "commit", "-q", "-m", "one")

	was := loose(t, work)
	s, _ := pruneRig(t, work)

	s.c.LooseMaxKiB = was + 1
	if err := s.prune(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := loose(t, work); n != was {
		t.Errorf("%d KiB loose after a prune below loose_max, want the %d KiB left alone", n, was)
	}

	s.c.LooseMaxKiB = was
	if err := s.prune(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := loose(t, work); n != 0 {
		t.Errorf("%d KiB loose after a prune at loose_max, want it packed", n)
	}
}
