package devkube

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSnapshotFreshMtime(t *testing.T) {
	t.Parallel()

	w, dir := t.TempDir(), t.TempDir()
	put(t, w, "Makefile", "a:\n")

	past := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(w, past, past); err != nil {
		t.Fatal(err)
	}

	s, drop, err := Snapshot(w, filepath.Join(dir, "make"), io.Discard)
	if err != nil {
		t.Skipf("no clone here: %v", err)
	}

	defer drop()

	info, err := os.Stat(filepath.Dir(s))
	if err != nil {
		t.Fatal(err)
	}

	if time.Since(info.ModTime()) > time.Hour {
		t.Errorf("clone mtime = %s, want recent", info.ModTime())
	}
}

func TestSnapshot(t *testing.T) {
	t.Parallel()

	w, dir := t.TempDir(), t.TempDir()
	put(t, w, "Makefile", "a:\n")
	put(t, w, ".git", "gitdir: /x\n")

	s, drop, err := Snapshot(w, filepath.Join(dir, "make"), io.Discard)
	if err != nil {
		t.Skipf("no clone here: %v", err)
	}

	second, dropSecond, err := Snapshot(w, filepath.Join(dir, "make"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	defer dropSecond()

	entry := filepath.Dir(s)
	if filepath.Base(s) != filepath.Base(w) || filepath.Base(second) != filepath.Base(w) || filepath.Dir(second) == entry {
		t.Errorf("copies %s and %s, want both named %s in their own dirs", s, second, filepath.Base(w))
	}

	if !CopyHeld(entry) {
		t.Error("a copy before its drop is not held")
	}

	put(t, w, "Makefile", "a:\n\tid\n")

	got, err := os.ReadFile(filepath.Join(s, "Makefile"))
	if err != nil || string(got) != "a:\n" {
		t.Errorf("change of w reached the copy: %q %v", got, err)
	}

	if _, err = os.Lstat(filepath.Join(s, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git kept: %v", err)
	}

	drop()

	if _, err = os.Lstat(entry); !os.IsNotExist(err) {
		t.Errorf("copy kept: %v", err)
	}

	if _, err = os.Lstat(lockPath(entry)); !os.IsNotExist(err) || CopyHeld(entry) {
		t.Errorf("lock file kept: %v", err)
	}
}
