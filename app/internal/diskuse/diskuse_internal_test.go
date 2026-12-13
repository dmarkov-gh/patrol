package diskuse

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func put(t *testing.T, path string, size int, age time.Duration) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o600); err != nil {
		t.Fatal(err)
	}

	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func usageOf(t *testing.T, r *Result, class string) Usage {
	t.Helper()

	for _, u := range r.Classes {
		if u.Class == class {
			return u
		}
	}

	t.Fatalf("no usage row for %s in %+v", class, r.Classes)

	return Usage{}
}

func work(globs ...string) Class { return Class{Name: "c", Root: RootWork, Globs: globs} }

func named(name string, globs ...string) Class {
	return Class{Name: name, Root: RootWork, Globs: globs}
}

func scan(t *testing.T, classes []Class, roots *Roots) *Result {
	t.Helper()

	r, err := Scan(t.Context(), classes, roots)
	if err != nil {
		t.Fatal(err)
	}

	return r
}

func TestScanFirstMatchWins(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.log"), 100, 0)

	r := scan(t, []Class{named("first", "*.log"), named("second", "a.*")}, &Roots{Work: dir})

	if usageOf(t, r, "first").Files != 1 || usageOf(t, r, "second").Files != 0 {
		t.Fatalf("%+v", r.Classes)
	}
}

func TestScanDescendsToLongerGlob(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "shared", "items", "5", "steps", "a.log"), 100, 0)
	put(t, filepath.Join(dir, "shared", "items", "5", "other"), 100, 0)
	put(t, filepath.Join(dir, "_tasks", "areas", "x.jsonl"), 100, 0)
	put(t, filepath.Join(dir, "_tasks", "areas", "files", "f"), 100, 0)
	put(t, filepath.Join(dir, "_tasks", "usage"), 100, 0)

	classes := []Class{
		named("item-logs", "shared/items/[0-9]*/steps"),
		named("item-files", "shared/items/[0-9]*/*"),
		named("area-logs", "_tasks/areas/*.jsonl"),
		named("misc", "_tasks/areas/files", "_tasks/*"),
	}
	r := scan(t, classes, &Roots{Work: dir})

	for class, files := range map[string]int64{"item-logs": 1, "item-files": 1, "area-logs": 1, "misc": 2} {
		if got := usageOf(t, r, class).Files; got != files {
			t.Errorf("%s holds %d files, want %d", class, got, files)
		}
	}

	if len(r.Unmatched) != 0 {
		t.Fatalf("unmatched %+v", r.Unmatched)
	}
}

func TestScanMatchedDirTakesTree(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "copy", "sub", "old"), 4096, 48*time.Hour)

	fresh := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "copy"), fresh, fresh); err != nil {
		t.Fatal(err)
	}

	u := usageOf(t, scan(t, []Class{work("copy")}, &Roots{Work: dir}), "c")
	if u.Files != 1 || u.Bytes < 4096 {
		t.Fatalf("%+v", u)
	}

	if age := time.Since(time.Unix(u.OldestAt, 0)); age > time.Hour {
		t.Fatalf("age %s, want the dir's own mtime", age)
	}
}

func TestScanUnmatched(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "known"), 100, 0)
	put(t, filepath.Join(dir, "stray", "big"), 8192, 0)
	put(t, filepath.Join(dir, "empty"), 0, 0)

	r := scan(t, []Class{work("known")}, &Roots{Work: dir})
	if len(r.Unmatched) != 1 || r.Unmatched[0].Path != "stray" || r.Unmatched[0].Bytes < 8192 {
		t.Fatalf("unmatched %+v", r.Unmatched)
	}
}

func TestScanSkipsOutsideGlobsInCheckouts(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	put(t, filepath.Join(repo, "main.go"), 8192, 0)
	put(t, filepath.Join(repo, ".claude", "worktrees", "w1", "f"), 4096, 0)
	put(t, filepath.Join(repo, ".claude", "settings.json"), 4096, 0)

	c := Class{Name: "worktrees", Root: RootRepos, Globs: []string{".claude/worktrees/*"}}
	r := scan(t, []Class{c}, &Roots{Checkouts: []string{repo}})

	if u := usageOf(t, r, "worktrees"); u.Files != 1 {
		t.Fatalf("%+v", u)
	}

	if len(r.Unmatched) != 0 {
		t.Fatalf("unmatched %+v", r.Unmatched)
	}
}

func TestScanCountsLinksOnce(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "d", "a"), 4096, 0)
	put(t, filepath.Join(dir, "target"), 1<<20, 0)

	if err := os.Link(filepath.Join(dir, "d", "a"), filepath.Join(dir, "d", "b")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "d", "link")); err != nil {
		t.Fatal(err)
	}

	u := usageOf(t, scan(t, []Class{work("d")}, &Roots{Work: dir}), "c")
	if u.Files != 2 {
		t.Fatalf("files %d, want the file once and the link", u.Files)
	}

	if u.Bytes >= 1<<20 {
		t.Fatalf("bytes %d: the symlink was followed", u.Bytes)
	}
}

func TestScanTranscriptsAreSeparateRoots(t *testing.T) {
	t.Parallel()

	a, b := t.TempDir(), t.TempDir()
	put(t, filepath.Join(a, "proj", "x.jsonl"), 100, 0)
	put(t, filepath.Join(b, "proj", "y.jsonl"), 100, 0)

	c := Class{Name: "transcripts", Root: RootTranscripts, Globs: []string{"*"}}
	if u := usageOf(t, scan(t, []Class{c}, &Roots{Transcripts: []string{a, b}}), "transcripts"); u.Files != 2 {
		t.Fatalf("%+v", u)
	}
}

func TestScanCachesRoot(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "go-build", "ab", "x"), 100, 0)

	c := Class{Name: "go-build", Root: RootCaches, Globs: []string{"go-build"}}
	if u := usageOf(t, scan(t, []Class{c}, &Roots{Caches: dir}), "go-build"); u.Files != 1 || u.Bytes == 0 {
		t.Fatalf("%+v, want the cache file", u)
	}

	if u := usageOf(t, scan(t, []Class{c}, &Roots{Caches: filepath.Join(dir, "missing")}), "go-build"); u.Files != 0 {
		t.Fatalf("%+v, want nothing for a missing caches dir", u)
	}
}

func TestFreeOf(t *testing.T) {
	t.Parallel()

	f, err := FreeOf(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if f.Total <= 0 || f.Percent() < 0 || f.Percent() > 100 {
		t.Fatalf("%+v, %d%%", f, f.Percent())
	}
}

func TestPast(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "a", "x"), 64<<10, 0)

	if !Past(t.Context(), 1<<10, filepath.Join(dir, "a")) {
		t.Error("a 64K tree is not past a 1K budget")
	}

	if Past(t.Context(), 1<<30, filepath.Join(dir, "a")) {
		t.Error("a 64K tree is past a 1G budget")
	}

	if Past(t.Context(), 0, filepath.Join(dir, "missing")) {
		t.Error("a missing path is past its budget")
	}
}

func TestPathsResolveGlobs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "go-build", "x"), 10, 0)

	c := Class{Name: "go-build", Root: RootCaches, Globs: []string{"go-build", "none"}}
	if got := Paths(&c, &Roots{Caches: dir}); len(got) != 1 || got[0] != filepath.Join(dir, "go-build") {
		t.Fatalf("%v", got)
	}
}

func TestCleanArgvFillsPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "patrol-host", "build", "go-build", "x"), 10, 0)
	put(t, filepath.Join(dir, "patrol-host", "checks", "go-build", "x"), 10, 0)
	roots := &Roots{Caches: dir}

	one := Class{Name: "host-build-go-build", Root: RootCaches, Globs: []string{"patrol-host/build/go-build"},
		Clean: []string{"env", "GOCACHE={path}", "go", "clean", "-cache"}}
	if got, err := CleanArgv(&one, roots); err != nil ||
		!slices.Equal(got, []string{"env", "GOCACHE=" + filepath.Join(dir, "patrol-host", "build", "go-build"), "go", "clean", "-cache"}) {
		t.Errorf("one path: %v, %v", got, err)
	}

	plain := Class{Name: "x", Root: RootCaches, Globs: []string{"none"}, Clean: []string{"go", "clean", "-cache"}}
	if got, err := CleanArgv(&plain, roots); err != nil || !slices.Equal(got, plain.Clean) {
		t.Errorf("no placeholder: %v, %v", got, err)
	}

	two := Class{Name: "both", Root: RootCaches, Globs: []string{"patrol-host/*/go-build"}, Clean: one.Clean}
	if _, err := CleanArgv(&two, roots); !errors.Is(err, errCleanPath) {
		t.Errorf("two paths: %v", err)
	}
}

func TestRefuse(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	if err := Refuse(dir, 101); !errors.Is(err, ErrLowDisk) {
		t.Errorf("stop 101: %v, want ErrLowDisk", err)
	}

	if err := Refuse(dir, 0); err != nil {
		t.Errorf("stop 0: %v", err)
	}
}

func TestCachesLock(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	build, err := ShareCaches(work, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok, cerr := TryCleanCaches(work); ok || cerr != nil {
		t.Fatalf("clean took the caches during a build: %v, %v", ok, cerr)
	}

	build()

	clean, ok, err := TryCleanCaches(work)
	if !ok || err != nil {
		t.Fatalf("clean with no build: %v, %v", ok, err)
	}

	waited, got := make(chan struct{}), make(chan struct{})

	go func() {
		release, serr := ShareCaches(work, func() { close(waited) })
		if serr == nil {
			release()
		}

		close(got)
	}()

	<-waited

	select {
	case <-got:
		t.Fatal("a build started during the clean")
	case <-time.After(50 * time.Millisecond):
	}

	clean()
	<-got
}

func TestScanCancelled(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "a"), 10, 0)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if r, err := Scan(ctx, []Class{work("a")}, &Roots{Work: dir}); err == nil || r != nil {
		t.Fatalf("%v %v, want an error and no result", r, err)
	}
}

func TestScanEveryClassHasRow(t *testing.T) {
	t.Parallel()

	r := scan(t, []Class{work("a"), named("d", "b")}, &Roots{Work: t.TempDir()})
	if len(r.Classes) != 2 || r.Classes[1].Class != "d" || r.Classes[1].Bytes != 0 {
		t.Fatalf("%+v", r.Classes)
	}
}

func TestParseSize(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]Size{"3G": 3 << 30, "500M": 500 << 20, "12K": 12 << 10, "7": 7} {
		got, err := ParseSize(in)
		if err != nil || got != want {
			t.Errorf("%s: %d %v, want %d", in, got, err, want)
		}
	}

	for _, bad := range []string{"", "G", "-1M", "1.5G", "x"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}

	if got := Size(3 << 30).String(); got != "3G" || Size(1536<<20).String() != "1.5G" || Size(10).String() != "10" {
		t.Errorf("print %q", got)
	}
}

func repo(t *testing.T) *Repository {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return NewRepository(db)
}

func TestRepositoryPrune(t *testing.T) {
	t.Parallel()

	r, ctx := repo(t), t.Context()
	row := []Usage{{Class: "a", Bytes: 1}}

	for _, at := range []int64{100, 200} {
		if err := r.Insert(ctx, at, row); err != nil {
			t.Fatal(err)
		}
	}

	if err := r.Prune(ctx, 150); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM disk_sample WHERE at = 100`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old row kept %d %v", n, err)
	}

	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM disk_sample WHERE at = 200`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("new row %d %v", n, err)
	}
}

func TestRepositoryLatestGrowth(t *testing.T) {
	t.Parallel()

	r, ctx := repo(t), t.Context()
	day := int64(24 * 60 * 60)

	for _, in := range []struct {
		at    int64
		class string
		bytes int64
	}{
		{1000, "grew", 100}, {1000 + day/2, "grew", 150}, {1000 + day, "grew", 300},
		{1000 + day, "shrank", 50}, {1000, "shrank", 80},
		{1000 + day, "fresh", 70},
	} {
		if err := r.Insert(ctx, in.at, []Usage{{Class: in.class, Bytes: in.bytes}}); err != nil {
			t.Fatal(err)
		}
	}

	got, err := r.Latest(ctx)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}

	want := map[string]*int64{"grew": new(int64(200)), "shrank": new(int64(-30)), "fresh": nil}

	for _, s := range got {
		w := want[s.Class]
		if (w == nil) != (s.Growth == nil) || w != nil && *w != *s.Growth {
			t.Errorf("%s growth %v, want %v", s.Class, s.Growth, w)
		}
	}
}

func classes() []Class {
	return []Class{
		{Name: "big", Root: RootWork, Globs: []string{"a"}, Budget: 100, Retention: time.Hour},
		{Name: "plain", Root: RootWork, Globs: []string{"b"}, Budget: 100},
		{Name: "reported", Root: RootTranscripts, Globs: []string{"*"}, Budget: 1, Retention: 0, ReportOnly: true},
	}
}

var now = time.Unix(1_000_000, 0)

func TestCheckPastBudget(t *testing.T) {
	t.Parallel()

	r := &Result{Classes: []Usage{{Class: "big", Bytes: 101}, {Class: "plain", Bytes: 100}}}

	got := Check(r, classes(), nil, nil, Judged{Now: now})
	if len(got) != 1 || !strings.Contains(got[0], "class big is past its budget") {
		t.Fatalf("%q", got)
	}
}

func TestCheckAfterSleep(t *testing.T) {
	t.Parallel()

	pruned := now.Add(-12 * time.Hour)
	cs := []Class{
		{Name: "logs", Budget: 100, Retention: time.Hour},
		{Name: "trimmed", Budget: 100, Trim: time.Hour},
		{Name: "emptied", Budget: 100, Clean: []string{"go", "clean"}},
		{Name: "plain", Budget: 100},
	}
	r := &Result{Classes: []Usage{{Class: "logs"}, {Class: "trimmed", Bytes: 101}, {Class: "emptied", Bytes: 101},
		{Class: "plain", Bytes: 101}}}
	at := Judged{Now: now, Grace: time.Minute, Pruned: map[string]time.Time{"logs": pruned}, CleanMissed: true}

	r.Classes[0].OldestAt = pruned.Add(-59 * time.Minute).Unix()

	if got := Check(r, cs, nil, nil, at); len(got) != 1 || !strings.Contains(got[0], "class plain") {
		t.Errorf("not yet cleaned: %q, want only the budget no clean serves", got)
	}

	r.Classes[0].OldestAt = pruned.Add(-61 * time.Minute).Unix()
	at.CleanMissed = false

	got := strings.Join(Check(r, cs, nil, nil, at), "\n")
	for _, want := range []string{"class logs holds files older", "class trimmed is past", "class emptied is past"} {
		if !strings.Contains(got, want) {
			t.Errorf("outlived the cleaning: no %q in %q", want, got)
		}
	}
}

func TestCheckPastRetention(t *testing.T) {
	t.Parallel()

	old := now.Add(-2 * time.Hour).Unix()

	r := &Result{Classes: []Usage{{Class: "big", OldestAt: old}}}

	got := Check(r, classes(), nil, nil, Judged{Now: now})
	if len(got) != 1 || !strings.Contains(got[0], "class big holds files older than its retention") {
		t.Fatalf("%q", got)
	}

	if got = Check(r, classes(), nil, nil, Judged{Now: now, Grace: 2 * time.Hour}); len(got) != 0 {
		t.Fatalf("inside the grace: %q", got)
	}
}

func TestCheckOrphanDir(t *testing.T) {
	t.Parallel()

	got := Check(&Result{}, classes(), nil, []int64{42}, Judged{Now: now})
	if len(got) != 1 || !strings.Contains(got[0], "shared/items/42") {
		t.Fatalf("%q", got)
	}
}

func TestCheckBytesInNoClass(t *testing.T) {
	t.Parallel()

	got := Check(&Result{Unmatched: []Unmatched{{Path: "stray/dir", Bytes: 2048}}}, classes(), nil, nil, Judged{Now: now})
	if len(got) != 1 || !strings.Contains(got[0], "bytes in no class: stray/dir") {
		t.Fatalf("%q", got)
	}
}

func TestCheckPasses(t *testing.T) {
	t.Parallel()

	r := &Result{Classes: []Usage{{Class: "big", Bytes: 1, OldestAt: now.Unix()}, {Class: "plain", Bytes: 100, OldestAt: 1}}}
	if got := Check(r, classes(), nil, nil, Judged{Now: now}); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestCheckReportOnly(t *testing.T) {
	t.Parallel()

	r := &Result{Classes: []Usage{{Class: "reported", Bytes: 1 << 40, OldestAt: 1}}}
	cs := classes()
	cs[2].Retention = time.Hour

	if got := Check(r, cs, nil, nil, Judged{Now: now}); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestBytes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "a", "one"), 3000, 0)
	put(t, filepath.Join(dir, "b", "two"), 3000, 0)

	if err := os.Link(filepath.Join(dir, "a", "one"), filepath.Join(dir, "b", "link")); err != nil {
		t.Fatal(err)
	}

	both, files := Bytes(t.Context(), filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "missing"))
	a, _ := Bytes(t.Context(), filepath.Join(dir, "a"))

	if files != 2 {
		t.Errorf("%d files, want 2: the linked one counts once", files)
	}

	if both <= a || a <= 0 {
		t.Errorf("bytes of both %d, of one %d, want both above one above 0", both, a)
	}

	if b, f := Bytes(t.Context(), filepath.Join(dir, "missing")); b != 0 || f != 0 {
		t.Errorf("a missing path counted %d bytes, %d files", b, f)
	}
}

func TestTrimGoCache(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	old, fresh := 5*time.Hour, time.Hour

	put(t, filepath.Join(dir, "00", "aa-a"), 1<<10, old)
	put(t, filepath.Join(dir, "00", "bb-d"), 1<<10, old)
	put(t, filepath.Join(dir, "01", "exe-d", "prog"), 1<<10, old)
	put(t, filepath.Join(dir, "01", "cc-a"), 1<<10, fresh)
	put(t, filepath.Join(dir, "01", "dd-x"), 1<<10, old)
	put(t, filepath.Join(dir, "README"), 1<<10, old)
	put(t, filepath.Join(dir, "trim.txt"), 1<<10, old)
	put(t, filepath.Join(dir, "other", "ee-a"), 1<<10, old)

	exe := filepath.Join(dir, "01", "exe-d")
	if err := os.Chtimes(exe, time.Now().Add(-old), time.Now().Add(-old)); err != nil {
		t.Fatal(err)
	}

	removed, err := TrimGoCache(t.Context(), 3*time.Hour, time.Now(), dir)
	if err != nil || removed <= 0 {
		t.Fatalf("removed %d, %v, want some bytes", removed, err)
	}

	for name, gone := range map[string]bool{"00/aa-a": true, "00/bb-d": true, "01/exe-d": true, "01/cc-a": false, "01/dd-x": false,
		"README": false, "trim.txt": false, "other/ee-a": false} {
		_, serr := os.Stat(filepath.Join(dir, name))
		if gone != os.IsNotExist(serr) {
			t.Errorf("%s gone = %t, want %t", name, os.IsNotExist(serr), gone)
		}
	}
}

func TestScanSkipsUnchangedClones(t *testing.T) {
	t.Parallel()

	dir, orig := t.TempDir(), t.TempDir()
	age := time.Hour

	put(t, filepath.Join(orig, "same"), 20000, age)
	put(t, filepath.Join(orig, "resized"), 20000, age)
	put(t, filepath.Join(orig, "touched"), 20000, age)
	put(t, filepath.Join(dir, "c", "same"), 20000, age)
	put(t, filepath.Join(dir, "c", "resized"), 30000, age)
	put(t, filepath.Join(dir, "c", "touched"), 20000, 2*age)
	put(t, filepath.Join(dir, "c", "new"), 20000, age)

	// The clone's mtimes equal the original's to the nanosecond.
	info, err := os.Stat(filepath.Join(orig, "same"))
	if err != nil {
		t.Fatal(err)
	}

	if err = os.Chtimes(filepath.Join(dir, "c", "same"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	roots := &Roots{Work: dir, Original: func(p string) string {
		rel, ok := strings.CutPrefix(p, filepath.Join(dir, "c")+"/")
		if !ok {
			return ""
		}

		return filepath.Join(orig, rel)
	}}

	with := usageOf(t, scan(t, []Class{work("c")}, roots), "c")
	without := usageOf(t, scan(t, []Class{work("c")}, &Roots{Work: dir}), "c")

	if with.Files != without.Files || with.Files != 4 {
		t.Errorf("files %d, %d; a clone still counts as a file", with.Files, without.Files)
	}

	if saved := without.Bytes - with.Bytes; saved < 20000 || saved > 24576 {
		t.Errorf("an unchanged clone saved %d bytes, want one 20000-byte file's blocks", saved)
	}
}

func TestLargestOrdersEntriesAndSubpaths(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	claimed := make([]string, 0, 7)

	for i := range 7 {
		p := filepath.Join(dir, "c", strings.Repeat("e", i+1))
		put(t, filepath.Join(p, "small"), 100, 0)
		put(t, filepath.Join(p, "mid"), 20000*(i+1), 0)
		put(t, filepath.Join(p, "big"), 40000*(i+1), 0)
		put(t, filepath.Join(p, "tiny"), 1, 0)

		claimed = append(claimed, p)
	}

	got, err := Largest(t.Context(), &Roots{Work: dir}, claimed)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 5*(1+3) {
		t.Fatalf("%d entries, want 5 with 3 children each: %v", len(got), got)
	}

	for i, want := range []string{"c/eeeeeee", "c/eeeeeee/big", "c/eeeeeee/mid", "c/eeeeeee/small"} {
		if got[i].Path != want {
			t.Errorf("order or paths: %v", got[:4])

			break
		}
	}

	if got[4].Path != "c/eeeeee" || got[0].Bytes <= got[4].Bytes || got[1].Bytes < got[2].Bytes {
		t.Errorf("not largest first: %v", got)
	}
}

func TestLargestDescendsSingleDir(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "lanes", "i1", "f"), 50000, 0)
	put(t, filepath.Join(dir, "lanes", "i2", "f"), 90000, 0)

	got, err := Largest(t.Context(), &Roots{Work: dir}, []string{filepath.Join(dir, "lanes")})
	if err != nil {
		t.Fatal(err)
	}

	if len(got) < 2 || got[0].Path != "lanes/i2" || got[1].Path != "lanes/i2/f" {
		t.Fatalf("a single claimed dir lists its content: %v", got)
	}
}

func TestCheckListsLargestUnderBudgetLine(t *testing.T) {
	t.Parallel()

	r := &Result{Classes: []Usage{{Class: "big", Bytes: 101}, {Class: "plain", Bytes: 101}}}
	largest := map[string][]Entry{"big": {{Path: "a/x", Bytes: 2048}, {Path: "a/y", Bytes: 1024}}}

	got := Check(r, classes(), largest, []int64{42}, Judged{Now: now})
	if len(got) != 3 {
		t.Fatalf("%q", got)
	}

	want := "disk class big is past its budget: 101 of 100\n" + journal.DetailPrefix + "a/x 2K\n" + journal.DetailPrefix + "a/y 1K"
	if got[0] != want {
		t.Errorf("got %q, want %q", got[0], want)
	}
}

func TestScanSkipsMakeCopiesInUse(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "make", "live1", "f"), 20000, time.Hour)
	put(t, filepath.Join(dir, "make", "live2", "f"), 20000, 3*time.Hour)
	put(t, filepath.Join(dir, "make", "left", "f"), 20000, time.Hour)

	classes := []Class{{Name: ClassMake, Root: RootWork, Globs: []string{"make/*"}}, {Name: "other", Root: RootWork, Globs: []string{"o"}}}
	inUse := func(p string) bool { return strings.Contains(filepath.Base(p), "live") }

	got := usageOf(t, scan(t, classes, &Roots{Work: dir, InUse: inUse}), ClassMake)
	all := usageOf(t, scan(t, classes, &Roots{Work: dir}), ClassMake)

	if got.Files != 1 || got.Bytes == 0 || got.Bytes*3 > all.Bytes*2 || all.Files != 3 {
		t.Errorf("in use: %+v, all: %+v; only the leftover copy counts", got, all)
	}
}

func TestScanSkipsMakeLocks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "copy", "f"), 4096, 48*time.Hour)
	put(t, filepath.Join(dir, ".locks", "copy"), 8, 48*time.Hour)

	u := usageOf(t, scan(t, []Class{named(ClassMake, "*", ".locks")}, &Roots{Work: dir}), ClassMake)
	if u.Files != 1 {
		t.Errorf("the locks dir counts as a make entry: %+v", u)
	}
}
