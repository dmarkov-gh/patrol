package devkube

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestStaleCopies(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stale, fresh := filepath.Join(dir, "stale"), filepath.Join(dir, "fresh")

	for _, p := range []string{stale, fresh} {
		if err := os.MkdirAll(filepath.Join(p, "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}

	if got := StaleCopies(dir, time.Hour); !slices.Equal(got, []string{stale}) {
		t.Errorf("listed %v, want only %s", got, stale)
	}

	if _, err := os.Stat(stale); err != nil {
		t.Errorf("listing removed the stale copy: %v", err)
	}

	if got := StaleCopies(filepath.Join(dir, "missing"), time.Hour); len(got) != 0 {
		t.Errorf("listed %v for a missing dir", got)
	}
}

func TestStaleCopiesByLock(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	past := time.Now().Add(-10 * time.Hour)
	held, orphan, bare := filepath.Join(dir, "held"), filepath.Join(dir, "orphan"), filepath.Join(dir, "bare")

	lock := staleFixture(t, held, orphan, bare, past)
	defer lock.Close()

	var err error

	if !CopyHeld(held) || CopyHeld(orphan) || CopyHeld(bare) {
		t.Fatalf("held %t %t %t", CopyHeld(held), CopyHeld(orphan), CopyHeld(bare))
	}

	if got := StaleCopies(dir, time.Hour); !slices.Equal(got, []string{orphan}) {
		t.Errorf("listed %v, want only the free-locked copy: a held one stays at any age, a lockless fresh one stays", got)
	}

	if err = os.Chtimes(bare, past, past); err != nil {
		t.Fatal(err)
	}

	stray := filepath.Join(dir, locksDir, "gone")
	if err = os.WriteFile(stray, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	SweepCopies(dir, time.Hour, io.Discard)

	checkGone(t, orphan, lockPath(orphan), bare, stray)
	checkKept(t, held, lockPath(held), filepath.Join(dir, locksDir))
}

// staleFixture makes the three copies: held by a live build and old, orphan whose build died (its lock file is free), and
// bare with no lock file. It returns held's lock.
func staleFixture(t *testing.T, held, orphan, bare string, past time.Time) *os.File {
	t.Helper()

	for _, p := range []string{held, orphan, bare} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	lock, err := takeLock(held)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = takeLockFree(t, orphan); err != nil {
		t.Fatal(err)
	}

	if err = os.Chtimes(held, past, past); err != nil {
		t.Fatal(err)
	}

	return lock
}

func checkGone(t *testing.T, paths ...string) {
	t.Helper()

	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", p, err)
		}
	}
}

func checkKept(t *testing.T, paths ...string) {
	t.Helper()

	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s removed: %v", p, err)
		}
	}
}

// takeLockFree leaves a lock file for the copy at path that nothing holds.
func takeLockFree(t *testing.T, path string) (*os.File, error) {
	t.Helper()

	f, err := takeLock(path)
	if err != nil {
		return nil, err
	}

	err = f.Close()

	return f, err
}
