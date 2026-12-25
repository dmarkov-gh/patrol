// Package store is the store feature: the database's backup and open, the make copies and the disk samples.
package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/db"
	"patrol/sdk/devkube"
	"patrol/sdk/disk"
	"patrol/sdk/gate"
	"patrol/sdk/journal"
	"patrol/sdk/lifecycle"
	"patrol/sdk/page"
	"patrol/sdk/paths"
	"patrol/sdk/proc"
	"patrol/sdk/store"
)

// Name is the store feature.
const Name = "store"

const (
	payloadClass  = "class"
	payloadBudget = "budget"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 120

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		Class:     sdk.ClassCore,
		What:      "The database and the disk: backups, file classes and the pruning of build copies",
		Icon:      sdk.IconDatabase,
		Publishes: sdk.Kinds("store.pruned", "store.cleaned", "store.reset"),
		Settings: []string{"disk_classes", "disk_free_warn", "disk_free_stop", "call_keep", "disk_sample_keep", "vacuum_free",
			"work_loose_max", "backup_keep"},
		Expert: keeperName,
		Scripts: []sdk.Script{
			{Name: "cards", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "check-ui", Every: 24 * time.Hour, Timeout: 45 * time.Minute},
			{Name: "db-integrity", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "disk", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "leftovers", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "migrations-edited", Every: 24 * time.Hour, Timeout: 5 * time.Minute},
		},
		Deep:   168 * time.Hour,
		Pages:  []string{keyDisk, "tables"},
		Ready:  []string{CheckDiskFree},
		Checks: []string{CheckDiskFree},
		Grants: grants(),
		Seats:  []sdk.Seat{{Agent: "lead"}, {Agent: "reviewer"}},
	}
}

func grants() []sdk.Grant {
	to := []string{sdk.GrantSet(sdk.SetExpert), sdk.GrantSeat("lead", Name), sdk.GrantSeat("reviewer", Name)}

	return []sdk.Grant{{Verb: "record rows", To: to}, {Verb: "record show", To: to}, {Verb: "record tables", To: to}}
}

// The reclaim classes of the feature.
const (
	classMakeCopies  = "make-copies"
	classBackups     = "backups"
	classCalls       = "calls"
	classDiskSamples = "disk-samples"
)

// The board keys of the sections: the disk page reads disk, the clean up panel cleanup and reset.
const (
	keyDisk    = "disk"
	keyCleanup = "cleanup"
	keyReset   = "reset"
)

const kib int64 = 1024

var errNoLooseSize = errors.New("git count-objects gave no loose size")

// patrolName is the journal actor of patrol's own events.
const patrolName = "patrol"

// keeperName is the agent whose ask a full disk files.
const keeperName = "keeper"

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
	store.Pruner
	store.Maintenance
	disk.Scanner
	area.Asks
	lifecycle.Output
}

// Config is what the module reads of the site: Paths holds the database, DBOpen opens it, MakeKeep and CallKeep are the
// ages from which a make copy and a call row go , DiskFreeWarn and DiskFreeStop free shares in percent.
type Config struct {
	Paths        *paths.Paths
	DBOpen       []string
	DiskClasses  []disk.Class
	MakeKeep     time.Duration
	CallKeep     time.Duration
	DiskFreeWarn int
	DiskFreeStop int

	// DiskSampleKeep is how long a disk sample stays, VacuumFree the share of free pages from which store-prune vacuums
	// the database, LooseMaxKiB the size of loose objects from which it repacks the work repo, BackupKeep how many dated
	// database copies stay.
	DiskSampleKeep time.Duration
	VacuumFree     float64
	LooseMaxKiB    int64
	BackupKeep     int
}

// Store is the module over h.
type Store struct {
	h     Host
	c     Config
	asked atomic.Bool // the keeper's ask for this drop below DiskFreeStop is filed; a rise to the stop clears it

	skipMu  sync.Mutex
	skipped string // the reason of the last journaled clean skip; a clean pass clears it

	measureMu sync.Mutex // a disk measure never overlaps another, or a trim or clean of cache-clean
}

// New is the module over h.
func New(h Host, c *Config) *Store {
	s := &Store{h: h, c: *c}
	if s.c.Paths == nil {
		s.c.Paths = &paths.Paths{}
	}

	return s
}

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// sections are the keeper-moved board keys the patrol and disk pages read.
func sections(keys ...string) []sdk.BoardSection {
	out := make([]sdk.BoardSection, 0, len(keys))
	for _, k := range keys {
		out = append(out, sdk.BoardSection{Key: k, Routes: []string{patrolName, keyDisk}, Keeper: true})
	}

	return out
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			job(&sdk.JobSpec{ID: JobStorePrune, Rank: 230, Class: sdk.JobClassLocal,
				Every: 10 * time.Minute, Timeout: 30 * time.Second,
				Label: "Store prune",
				Does: []string{"removes old make copies", "keeps what a run still uses", "drops old call rows",
					"drops old disk samples", "compacts the database", "packs the loose git objects"}}),
			job(&sdk.JobSpec{ID: JobBackupDB, Rank: 240, Class: sdk.JobClassLocal,
				Every: time.Hour, Timeout: 2 * time.Minute,
				Label: "Backup",
				Does:  []string{"copies the database daily", "keeps the last 7 copies"}}),
			job(&sdk.JobSpec{ID: JobDiskSample, Rank: 250, Class: sdk.JobClassLocal,
				Every: time.Hour, Timeout: 5 * time.Minute,
				Label: "Disk",
				Does:  []string{"measures file classes", "drops old samples"}}),
			job(&sdk.JobSpec{ID: JobDiskFree, Rank: 350, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: 10 * time.Second,
				Label: "Disk free",
				Does:  []string{"reads the free share of the disk", "holds new work when it is low"}}),
			job(&sdk.JobSpec{ID: JobCacheClean, Rank: 360, Class: sdk.JobClassLocal,
				Every: time.Hour, Timeout: 30 * time.Minute,
				Label: "Cache clean",
				Does:  []string{"empties a cache past its budget", "trims a Go cache past its budget", "leaves report-only classes"}}),
		},
		Reclaim: []sdk.Reclaim{
			{Class: classMakeCopies, What: "copies a make run left", Owns: sdk.Owned{Entries: []string{"shared/make"}}},
			{Class: classBackups, What: "dated database copies past the newest ones kept", Owns: sdk.Owned{Entries: []string{".run/backup"}}},
			{Class: classCalls, What: "hook call rows and the patrol db queries past their keep",
				Owns: sdk.Owned{Tables: []string{"call", "db_query"}}},
			{Class: classDiskSamples, What: "disk samples past their keep", Owns: sdk.Owned{Tables: []string{"disk_sample"}}},
		},
		Keeps: sdk.Owned{
			Tables: []string{"gorp_migrations", "actor_name"},
			Entries: []string{".git", ".gitignore", ".claude",
				".run/patrol.crash", ".run/patrol.db*", ".run/patrol.json", ".run/patrol.log*", ".run/patrol.pid", ".run/refresh.lock",
				".DS_Store", ".run/.claude", ".run/.DS_Store", ".run/caches.lock"},
		},
		Commands: []sdk.Command{sdk.PageCommand(sdk.CmdDB), sdk.PageCommand(sdk.CmdCleanup, sdk.Field("class", sdk.ArgSlug)),
			sdk.PageCommand(sdk.CmdReset)},
		Sections: sections(keyDisk, keyCleanup, keyReset),
	}
}

// Module is Declaration with the runs and the classes set.
func (s *Store) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		JobStorePrune: s.prune,
		JobBackupDB:   s.backup,
		JobDiskSample: s.sampleDisk,
		JobDiskFree:   s.readDiskFree,
		JobCacheClean: s.cleanCaches,
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	m.Commands[0].Run = func(ctx context.Context, _ string) (bool, error) { return false, s.openDB(ctx) }
	m.Commands[1].Run = func(ctx context.Context, arg string) (bool, error) { return false, s.clean(ctx, arg) }
	m.Commands[2].Run = func(ctx context.Context, _ string) (bool, error) { return false, s.h.Reset(ctx) }

	copies := filepath.Join(s.c.Paths.Work, "shared", "make")
	backups := filepath.Join(filepath.Dir(s.c.Paths.DB), "backup")

	m.Reclaim[0].Keep = s.c.MakeKeep
	m.Reclaim[0].Held = func(ctx context.Context, _ time.Time, keep time.Duration) (sdk.Held, error) {
		return held(ctx, devkube.StaleCopies(copies, keep)), nil
	}
	m.Reclaim[0].Drop = func(_ context.Context, _ time.Time, keep time.Duration) (string, error) {
		before := dirEntries(copies)

		devkube.SweepCopies(copies, keep, s.h.Stderr())

		return sdk.SweepText(before-dirEntries(copies), "old make copies"), nil
	}
	m.Reclaim[1].Held = func(ctx context.Context, _ time.Time, _ time.Duration) (sdk.Held, error) {
		old, err := store.OldBackups(backups, s.c.BackupKeep)

		return held(ctx, old), err
	}
	m.Reclaim[1].Drop = func(_ context.Context, _ time.Time, _ time.Duration) (string, error) {
		old, err := store.OldBackups(backups, s.c.BackupKeep)
		if err != nil {
			return "", err
		}

		return sdk.SweepText(len(old), "old database backups"), store.PruneBackups(backups, s.c.BackupKeep)
	}

	s.rowClasses(m.Reclaim[2:])

	return m
}

// rowClasses sets the calls and disk-samples classes of rec, in Declaration's order.
func (s *Store) rowClasses(rec []sdk.Reclaim) {
	rec[0].Keep = s.c.CallKeep
	rec[0].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		calls, err := gate.StaleCalls(ctx, s.h.Store(Name).Write(), now.Add(-keep).Unix())
		queries, qerr := db.Stale(ctx, s.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.Held{Count: int(calls + queries)}, errors.Join(err, qerr)
	}
	rec[0].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		queries, qerr := db.Prune(ctx, s.h.Store(Name).Write(), now.Add(-keep).Unix())
		calls, err := gate.PruneCalls(ctx, s.h.Store(Name).Write(), now.Add(-keep).Unix())

		return sdk.SweepText(int(calls+queries), "old call and query rows"), errors.Join(err, qerr)
	}

	rec[1].Keep = s.c.DiskSampleKeep
	rec[1].Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := disk.NewRepository(s.h.Store(Name).Write()).Stale(ctx, now.Add(-keep).Unix())

		return sdk.Held{Count: int(n)}, err
	}
	rec[1].Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		repo := disk.NewRepository(s.h.Store(Name).Write())
		before := now.Add(-keep).Unix()

		n, err := repo.Stale(ctx, before)
		if err != nil {
			return "", err
		}

		return sdk.SweepText(int(n), "old disk samples"), repo.Prune(ctx, before)
	}
}

// prune drops the feature's old rows and files, compacts the database, journaling a change of its size, and packs
// the work repo.
func (s *Store) prune(ctx context.Context) error {
	err := s.h.Prune(ctx, Name)

	before, after, cerr := store.Compact(ctx, s.h.Store(Name).Write(), s.c.VacuumFree)
	if cerr == nil && before != after {
		_ = s.recordPruned(ctx, fmt.Sprintf("compacted the database, %s to %s", disk.Size(before), disk.Size(after)), nil)
	}

	return errors.Join(err, cerr, s.packWork(ctx))
}

// packWork repacks the git repo of the work dir once its loose objects reach LooseMaxKiB.
func (s *Store) packWork(ctx context.Context) error {
	dir := s.c.Paths.Work
	if dir == "" {
		return nil
	}

	// Without its own .git, git would walk up into an enclosing repo.
	_, err := os.Stat(filepath.Join(dir, ".git"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("work repo: %w", err)
	}

	before, err := looseKiB(ctx, dir)
	if err != nil || before < s.c.LooseMaxKiB {
		return err
	}

	// A geometric repack takes no index or ref lock, so work commits go on beside it.
	_, err = proc.Git(ctx, dir, "repack", "--geometric=2", "-d", "-q")
	if err != nil {
		return err
	}

	after, err := looseKiB(ctx, dir)
	if err != nil {
		return err
	}

	return s.recordPruned(ctx, fmt.Sprintf("packed the loose git objects of _work, %s to %s",
		disk.Size(before*kib), disk.Size(after*kib)), nil)
}

// looseKiB is the loose objects' size in KiB.
func looseKiB(ctx context.Context, dir string) (int64, error) {
	out, err := proc.Git(ctx, dir, "count-objects", "-v")
	if err != nil {
		return 0, err
	}

	for line := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(line, "size: "); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return 0, fmt.Errorf("loose size: %w", err)
			}

			return int64(n), nil
		}
	}

	return 0, fmt.Errorf("%w: %q", errNoLooseSize, out)
}

// backup copies the database into the backup dir beside it once a day.
func (s *Store) backup(ctx context.Context) error {
	dir := filepath.Join(filepath.Dir(s.c.Paths.DB), "backup")

	return store.Backup(ctx, s.c.Paths.DB, dir, time.Now().Format("2006-01-02"), s.c.BackupKeep)
}

// openDB opens the database in the site's tool.
func (s *Store) openDB(ctx context.Context) error {
	argv := append(slices.Clone(s.c.DBOpen), s.c.Paths.DB)

	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", argv[0], err)
	}

	return nil
}

// clean drops what arg names and measures the disk again; the cleanup counts follow the clean.
func (s *Store) clean(ctx context.Context, arg string) error {
	return errors.Join(s.h.Cleanup(ctx, arg), s.measureDisk(ctx))
}

// sampleDisk measures the disk and counts what Clean would drop.
func (s *Store) sampleDisk(ctx context.Context) error {
	return errors.Join(s.measureDisk(ctx), s.h.RefreshCleanup(ctx))
}

// measureDisk is measureLocked under measureMu.
func (s *Store) measureDisk(ctx context.Context) error {
	s.measureMu.Lock()
	defer s.measureMu.Unlock()

	return s.measureLocked(ctx)
}

// measureLocked stores a row per file class, drops the rows past DiskSampleKeep and publishes the latest in class order.
func (s *Store) measureLocked(ctx context.Context) error {
	res, err := s.h.ScanDisk(ctx)
	if err != nil {
		return err
	}

	repo, now := disk.NewRepository(s.h.Store(Name).Write()), time.Now()

	err = repo.Insert(ctx, now.Unix(), res.Classes)
	if err != nil {
		return err
	}

	err = repo.Prune(ctx, now.Add(-s.c.DiskSampleKeep).Unix())
	if err != nil {
		return err
	}

	samples, err := repo.Latest(ctx)
	if err != nil {
		return err
	}

	deferred, err := s.h.DeferredCleans(ctx, now)
	if err != nil {
		return err
	}

	byClass := map[string]disk.Sample{}
	for _, sample := range samples {
		byClass[sample.Class] = sample
	}

	rows := make([]page.DiskClass, 0, len(s.c.DiskClasses))

	for i := range s.c.DiskClasses {
		c := &s.c.DiskClasses[i]
		sample := byClass[c.Name]

		row := page.DiskClass{Name: c.Name, Owner: c.Owner, Bytes: sample.Bytes, Files: sample.Files, Budget: int64(c.Budget),
			Growth: sample.Growth, ReportOnly: c.ReportOnly, AwaitsClean: deferred[c.Name]}
		if c.Retention > 0 {
			row.Retention = page.ShortDuration(c.Retention)
		}

		rows = append(rows, row)
	}

	same := false

	s.h.Board().View(func(n *page.Board) {
		same = slices.EqualFunc(n.Disk, rows, func(a, b page.DiskClass) bool { return reflect.DeepEqual(a, b) })
	})

	if !same {
		s.h.Board().Update(func(n *page.Board) { n.Disk = rows })
	}

	return nil
}

// readDiskFree feeds the disk-free check, down below DiskFreeStop, publishes the share and asks the user while it is down.
func (s *Store) readDiskFree(ctx context.Context) error {
	f, err := disk.FreeOf(s.c.Paths.Work)
	if err != nil {
		return err
	}

	pct, now := f.Percent(), time.Now()
	out := fmt.Sprintf("%d%% free, %s of %s", pct, disk.Size(f.Avail), disk.Size(f.Total))

	var errs []error

	if s.h.CheckRegistry().Feed(CheckDiskFree, pct >= s.c.DiskFreeStop, out, now) {
		errs = append(errs, s.h.ApplyChecks(ctx, now))
	}

	view, same := page.DiskFree{Percent: pct, Warn: s.c.DiskFreeWarn, Stop: s.c.DiskFreeStop}, false

	s.h.Board().View(func(n *page.Board) { same = n.DiskFree != nil && *n.DiskFree == view })

	if !same {
		s.h.Board().Update(func(n *page.Board) { n.DiskFree = &view })
	}

	switch {
	case pct >= s.c.DiskFreeStop:
		s.asked.Store(false)
	case !s.asked.Load():
		text := fmt.Sprintf("The disk has less than %d%% free, so patrol starts no new step, build, patrol make or devkube; "+
			"free space on it, the Disk page shows what holds it.", s.c.DiskFreeStop)

		aerr := s.h.AskUser(ctx, keeperName, &area.Ask{Text: text})
		s.asked.Store(aerr == nil)
		errs = append(errs, aerr)
	}

	return errors.Join(errs...)
}

// cleanCaches trims or cleans each class past its budget, then measures the disk again if either did anything; a clean
// waits for no step or build to run.
func (s *Store) cleanCaches(ctx context.Context) error {
	s.measureMu.Lock()
	defer s.measureMu.Unlock()

	trimmed, terr := s.trimCaches(ctx)
	cleaned, cerr := s.cleanDue(ctx)

	var merr error
	if trimmed || cleaned {
		merr = s.measureLocked(ctx)
	}

	return errors.Join(terr, cerr, merr)
}

// trimCaches drops the entries of each trim class past its budget that were last used before its trim age; it reports
// whether any went.
func (s *Store) trimCaches(ctx context.Context) (bool, error) {
	var (
		errs    []error
		trimmed bool
	)

	for _, c := range s.pastBudget(ctx, func(c *disk.Class) bool { return c.Trim > 0 }) {
		now := time.Now()

		removed, err := disk.TrimGoCache(ctx, c.Trim, now, disk.Paths(c, s.h.DiskRoots())...)
		errs = append(errs, err)

		if removed > 0 {
			trimmed = true

			errs = append(errs, s.recordPruned(ctx, fmt.Sprintf("trimmed the %s cache past its budget %s, %s unused for %s",
				c.Name, c.Budget, disk.Size(removed), c.Trim), map[string]string{payloadClass: c.Name, payloadBudget: c.Budget.String()}))
		}
	}

	return trimmed, errors.Join(errs...)
}

// cleanDue runs the clean of each class past its budget only while no step or build runs; it reports whether any
// succeeded.
func (s *Store) cleanDue(ctx context.Context) (bool, error) {
	due := s.pastBudget(ctx, func(c *disk.Class) bool { return len(c.Clean) > 0 })
	if len(due) == 0 {
		return false, nil
	}

	names := make([]string, 0, len(due))
	for _, c := range due {
		names = append(names, c.Name)
	}

	class := strings.Join(names, ",")

	unlock, ok, err := disk.TryCleanCaches(s.c.Paths.Run)
	if err != nil {
		return false, err
	}

	if !ok {
		return false, s.skipClean(ctx, class, "a build holds the caches lock")
	}

	defer unlock()

	release, ok, err := s.h.QuietSteps(ctx)
	if err != nil {
		return false, err
	}

	if !ok {
		return false, s.skipClean(ctx, class, "a step or a warm run of main is open")
	}

	defer release()

	s.skipMu.Lock()
	s.skipped = ""
	s.skipMu.Unlock()

	var (
		errs    []error
		cleaned bool
	)

	for _, c := range due {
		err := s.cleanClass(ctx, c)
		if errors.Is(err, proc.ErrStopped) {
			break
		}

		cleaned = cleaned || err == nil
		errs = append(errs, err)
	}

	return cleaned, errors.Join(errs...)
}

// cleanClass runs c's clean and journals it; proc.ErrStopped is a stop that cut it.
func (s *Store) cleanClass(ctx context.Context, c *disk.Class) error {
	argv, err := disk.CleanArgv(c, s.h.DiskRoots())
	if err != nil {
		return err
	}

	var out bytes.Buffer

	err = proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		run := exec.CommandContext(ctx, argv[0], argv[1:]...)
		run.Stdout, run.Stderr = &out, &out

		return run
	})
	if errors.Is(err, proc.ErrStopped) {
		return err
	}

	if err != nil {
		return fmt.Errorf("clean %s: %w: %s", c.Name, err, strings.TrimSpace(out.String()))
	}

	return s.recordPruned(ctx, fmt.Sprintf("cleaned the %s cache, past its budget %s", c.Name, c.Budget),
		map[string]string{payloadClass: c.Name, payloadBudget: c.Budget.String()})
}

// skipClean journals why classes past budget stay uncleaned, once per change of reason.
func (s *Store) skipClean(ctx context.Context, class, reason string) error {
	s.skipMu.Lock()
	same := s.skipped == reason
	s.skipped = reason
	s.skipMu.Unlock()

	if same {
		return nil
	}

	return s.recordPruned(ctx, fmt.Sprintf("skipped cleaning %s past budget: %s", class, reason),
		map[string]string{payloadClass: class, "reason": reason})
}

// pastBudget are the classes want takes past their budget, report-only ones aside.
func (s *Store) pastBudget(ctx context.Context, want func(*disk.Class) bool) []*disk.Class {
	var due []*disk.Class

	for i := range s.c.DiskClasses {
		c := &s.c.DiskClasses[i]
		if !c.ReportOnly && want(c) && disk.Past(ctx, int64(c.Budget), disk.Paths(c, s.h.DiskRoots())...) {
			due = append(due, c)
		}
	}

	return due
}

// recordPruned journals the feature's pruned event with text, its payload holding the feature, the text and extra.
func (s *Store) recordPruned(ctx context.Context, text string, extra map[string]string) error {
	payload := map[string]string{"feature": Name, "text": text}
	maps.Copy(payload, extra)

	_, err := journal.Record(ctx, s.h.Store(Name).Write(), &journal.Event{Kind: page.PrunedKind(Name), Actor: patrolName, Text: text,
		Payload: journal.JSON(payload)})

	return err
}

// held counts the paths and the bytes under them.
func held(ctx context.Context, files []string) sdk.Held {
	size, _ := disk.Bytes(ctx, files...)

	return sdk.Held{Count: len(files), Bytes: size}
}

func dirEntries(dir string) int {
	entries, _ := os.ReadDir(dir)

	return len(entries)
}
