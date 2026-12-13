package devkube

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"patrol/internal/proc"
)

// locksDir holds, beside the copies, one lock file per copy: its flock is held while the copy's build runs.
const locksDir = ".locks"

func lockPath(copyPath string) string {
	return filepath.Join(filepath.Dir(copyPath), locksDir, filepath.Base(copyPath))
}

// tryLock opens the lock file at path and takes its flock without waiting: exists says the file is there, free that the
// lock was taken and f holds it.
func tryLock(path string) (f *os.File, exists, free bool) {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, false
	}

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		return nil, true, false
	}

	return f, true, true
}

// CopyHeld says a build holds the copy at path: its lock file exists and is locked.
func CopyHeld(path string) bool {
	f, exists, free := tryLock(lockPath(path))
	if free {
		proc.UnlockClose(f)
	}

	return exists && !free
}

// StaleCopies lists the copies in dir to remove: one with a free lock file, whatever its age; one with no lock file
// older than after, as a recent one may belong to a live run. A copy a build holds is never listed.
func StaleCopies(dir string, after time.Duration) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var stale []string

	for _, e := range entries {
		if e.Name() == locksDir {
			continue
		}

		if full := filepath.Join(dir, e.Name()); staleCopy(full, e, after) {
			stale = append(stale, full)
		}
	}

	return stale
}

// staleCopy says the copy at full is free of a build, or lockless and not recent.
func staleCopy(full string, e os.DirEntry, after time.Duration) bool {
	f, exists, free := tryLock(lockPath(full))
	if free {
		proc.UnlockClose(f)
	}

	switch {
	case exists && !free:
		return false
	case free:
		return true
	}

	info, err := e.Info()

	return err == nil && time.Since(info.ModTime()) >= after
}

// SweepCopies removes the copies StaleCopies lists with their lock files, and the free lock files left without a copy;
// a failed removal is a line to w.
func SweepCopies(dir string, after time.Duration, w io.Writer) {
	for _, c := range StaleCopies(dir, after) {
		if rerr := os.RemoveAll(c); rerr != nil {
			fmt.Fprintf(w, "patrol: remove stale copy %s: %v\n", filepath.Base(c), rerr)

			continue
		}

		_ = os.Remove(lockPath(c))
	}

	locks, err := os.ReadDir(filepath.Join(dir, locksDir))
	if err != nil {
		return
	}

	for _, l := range locks {
		if _, serr := os.Lstat(filepath.Join(dir, l.Name())); !errors.Is(serr, os.ErrNotExist) {
			continue
		}

		lock := filepath.Join(dir, locksDir, l.Name())
		if f, _, free := tryLock(lock); free {
			_ = os.Remove(lock)

			proc.UnlockClose(f)
		}
	}
}

// takeLock creates the lock file of the copy at path and holds its flock; a sweep that removed the file in between
// makes it start again.
func takeLock(path string) (*os.File, error) {
	lock := lockPath(path)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		return nil, fmt.Errorf("make dir %s: %w", filepath.Dir(lock), err)
	}

	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("lock %s: %w", lock, err)
		}

		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			_ = f.Close()

			return nil, fmt.Errorf("lock %s: %w", lock, err)
		}

		held, ferr := f.Stat()
		onDisk, serr := os.Stat(lock)

		if ferr == nil && serr == nil && os.SameFile(held, onDisk) {
			return f, nil
		}

		_ = f.Close()
	}
}

// Snapshot is a copy-on-write clone of w at dir/<id>/<base of w>, without its .git, and the func that removes dir/<id>.
// That entry's lock file stays locked until drop, or until the process dies; drop's failed removal is a line to warn.
func Snapshot(w, dir string, warn io.Writer) (s string, drop func(), err error) {
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("make dir %s: %w", dir, err)
	}

	entry := filepath.Join(dir, rand.Text())

	lock, err := takeLock(entry)
	if err != nil {
		return "", nil, err
	}

	drop = func() {
		if rerr := os.RemoveAll(entry); rerr != nil {
			fmt.Fprintf(warn, "patrol: remove %s: %v\n", entry, rerr)
		}

		_ = os.Remove(lockPath(entry))

		proc.UnlockClose(lock)
	}

	if err = os.Mkdir(entry, 0o700); err != nil {
		drop()

		return "", nil, fmt.Errorf("make dir %s: %w", entry, err)
	}

	s = filepath.Join(entry, filepath.Base(w))
	if err = clone(w, s); err != nil {
		drop()

		return "", nil, fmt.Errorf("clone %s: %w", w, err)
	}

	if err = os.RemoveAll(filepath.Join(s, ".git")); err != nil {
		drop()

		return "", nil, fmt.Errorf("drop .git of %s: %w", s, err)
	}

	return s, drop, nil
}
