package store

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
)

// testKeep is how many dated copies the tests keep.
const testKeep = 3

func day(n int) string {
	return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

func dated(t *testing.T, dir string) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join(dir, "patrol-????-??-??.db"))
	if err != nil {
		t.Fatal(err)
	}

	return files
}

func backupSource(t *testing.T) (db *sql.DB, src, dir string) {
	t.Helper()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := openTest(t, p)
	if err != nil {
		t.Fatal(err)
	}

	return db, p.DB, filepath.Join(t.TempDir(), "backup")
}

func TestBackupCopiesLiveWAL(t *testing.T) {
	t.Parallel()

	db, src, dir := backupSource(t)
	ctx := t.Context()

	for i := range 5 {
		_, err := db.ExecContext(ctx, `INSERT INTO mark (name, value, at) VALUES (?, 'v', 0)`, i)
		if err != nil {
			t.Fatal(err)
		}
	}

	if err := Backup(ctx, src, dir, day(1), testKeep); err != nil {
		t.Fatal(err)
	}

	cp, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "patrol-"+day(1)+".db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cp.Close() }()

	var check string
	if err := cp.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q, %v", check, err)
	}

	var n int
	if err := cp.QueryRowContext(ctx, `SELECT count(*) FROM mark WHERE value = 'v'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("rows in copy = %d, %v; want 5", n, err)
	}
}

func TestBackupSkipsSameDay(t *testing.T) {
	t.Parallel()

	_, src, dir := backupSource(t)
	ctx := t.Context()

	if err := Backup(ctx, src, dir, day(1), testKeep); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "patrol-"+day(1)+".db")

	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	if err := Backup(ctx, src, dir, day(1), testKeep); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if !info.ModTime().Equal(old) || len(dated(t, dir)) != 1 {
		t.Fatalf("second run rewrote the copy or added one: %v, %v", info.ModTime(), dated(t, dir))
	}
}

func TestBackupKeepsNewest(t *testing.T) {
	t.Parallel()

	_, src, dir := backupSource(t)

	for i := 1; i <= 8; i++ {
		if err := Backup(t.Context(), src, dir, day(i), testKeep); err != nil {
			t.Fatal(err)
		}
	}

	files := dated(t, dir)
	if len(files) != testKeep {
		t.Fatalf("copies = %v, want %d", files, testKeep)
	}

	if _, err := os.Stat(filepath.Join(dir, "patrol-"+day(1)+".db")); err == nil {
		t.Fatal("oldest copy stays")
	}
}

func TestOldBackups(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for i := 1; i <= testKeep+2; i++ {
		if err := os.WriteFile(filepath.Join(dir, "patrol-"+day(i)+".db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "patrol-"+day(1)+".db.tmp"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	pre := func(n int) string { return filepath.Join(dir, "patrol-premigrate-"+day(n)+".db") }

	for i := 1; i <= premigrateKeep+2; i++ {
		if err := os.WriteFile(pre(i), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := OldBackups(dir, testKeep)
	want := []string{filepath.Join(dir, "patrol-"+day(1)+".db"), filepath.Join(dir, "patrol-"+day(2)+".db")}

	for i := 1; i <= 2; i++ {
		want = append(want, pre(i))
	}

	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("listed %v, %v; want the oldest of each kind %v", got, err, want)
	}

	if len(dated(t, dir)) != testKeep+2 {
		t.Fatal("listing removed a copy")
	}

	if err = PruneBackups(dir, testKeep); err != nil || len(dated(t, dir)) != testKeep {
		t.Fatalf("after the prune %v, %v; want %d copies", dated(t, dir), err, testKeep)
	}

	left, err := filepath.Glob(filepath.Join(dir, "patrol-premigrate-*.db"))
	if want := []string{pre(premigrateKeep + 2)}; err != nil || !slices.Equal(left, want) {
		t.Fatalf("premigrate copies after the prune %v, %v; want %v", left, err, want)
	}
}

func sevenCopies(t *testing.T) (src, dir, tmp string) {
	t.Helper()

	_, src, dir = backupSource(t)

	for i := 1; i <= testKeep; i++ {
		if err := Backup(t.Context(), src, dir, day(i), testKeep); err != nil {
			t.Fatal(err)
		}
	}

	return src, dir, filepath.Join(dir, "patrol-"+day(8)+".db.tmp")
}

// badSource is a file that is not a database, which makes VACUUM INTO itself fail.
func badSource(t *testing.T) string {
	t.Helper()

	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, bytes.Repeat([]byte("not a database "), 40), 0o600); err != nil {
		t.Fatal(err)
	}

	return bad
}

// keptSeven fails unless the dir still holds the seven copies sevenCopies made.
func keptSeven(t *testing.T, dir, why string) {
	t.Helper()

	files := dated(t, dir)
	if len(files) != testKeep || files[0] != filepath.Join(dir, "patrol-"+day(1)+".db") {
		t.Fatalf("%s changed the copies: %v", why, files)
	}
}

func TestBackupFailedCopyLeavesNoPartial(t *testing.T) {
	t.Parallel()

	src, dir, tmp := sevenCopies(t)

	badCopyLeavesNothing(t, dir, tmp)
	blockedTempKeepsCopies(t, src, dir, tmp)
	leftoverTempIsReplaced(t, src, dir, tmp)
}

// badCopyLeavesNothing: a source that is no database fails the run and leaves no temp file and no dated one.
func badCopyLeavesNothing(t *testing.T, dir, tmp string) {
	t.Helper()

	if err := Backup(t.Context(), badSource(t), dir, day(8), testKeep); err == nil {
		t.Fatal("want an error")
	}

	if _, err := os.Stat(tmp); err == nil {
		t.Fatal("temp file stays")
	}

	if _, err := os.Stat(filepath.Join(dir, "patrol-"+day(8)+".db")); err == nil {
		t.Fatal("dated file of the failed run exists")
	}

	keptSeven(t, dir, "a failed copy")
}

// blockedTempKeepsCopies: a directory with a file in it at the temp name cannot be removed, so the run fails before copying.
func blockedTempKeepsCopies(t *testing.T, src, dir, tmp string) {
	t.Helper()

	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmp, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Backup(t.Context(), src, dir, day(8), testKeep); err == nil {
		t.Fatal("want an error")
	}

	keptSeven(t, dir, "a run that could not clear the temp name")
}

// leftoverTempIsReplaced: a temp file of an earlier run gives way to the new copy.
func leftoverTempIsReplaced(t *testing.T, src, dir, tmp string) {
	t.Helper()

	if err := os.RemoveAll(tmp); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(tmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Backup(t.Context(), src, dir, day(8), testKeep); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(tmp); err == nil {
		t.Fatal("temp file stays")
	}

	if files := dated(t, dir); len(files) != testKeep {
		t.Fatalf("copies = %v, want %d", files, testKeep)
	}
}

func TestFreshBackupDropsOthers(t *testing.T) {
	t.Parallel()

	src, dir, _ := sevenCopies(t)

	if _, err := FreshBackup(t.Context(), badSource(t), dir, day(9)); err == nil {
		t.Fatal("want an error")
	}

	keptSeven(t, dir, "a failed fresh copy")

	old := filepath.Join(dir, "patrol-fresh-"+day(2)+".db")
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	pre := filepath.Join(dir, "patrol-premigrate-"+day(3)+".db")
	if err := os.WriteFile(pre, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := FreshBackup(t.Context(), src, dir, day(9))
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(dir, "patrol-fresh-"+day(9)+".db"); got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}

	if err = checkIntegrity(t.Context(), got); err != nil {
		t.Fatal(err)
	}

	left, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil || len(left) != 1 || left[0] != got {
		t.Fatalf("files after the fresh copy = %v, %v; want only %s", left, err, got)
	}
}

func TestBackupMissingSource(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "backup")

	if err := Backup(t.Context(), filepath.Join(t.TempDir(), "none.db"), dir, day(1), testKeep); err == nil {
		t.Fatal("want an error")
	}

	if files := dated(t, dir); len(files) != 0 {
		t.Fatalf("copies = %v", files)
	}
}
