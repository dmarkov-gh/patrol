package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/config"
)

func TestPageAddrEmptyConfig(t *testing.T) {
	t.Parallel()

	if addr, err := pageAddr(config.Load(os.DevNull)); err != nil || addr == "" {
		t.Errorf("an empty config: addr %q, %v", addr, err)
	}

	path := filepath.Join(t.TempDir(), config.FileName)
	if err := os.WriteFile(path, []byte("newkey: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := pageAddr(config.Load(path)); !errors.Is(err, config.ErrKeys) {
		t.Errorf("an unknown key: %v, want config.ErrKeys", err)
	}
}

func TestAwaitDump(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "dump.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	before := st.ModTime()

	if err = awaitDump(t.Context(), path, before, 100*time.Millisecond, 10*time.Millisecond); !errors.Is(err, errNoDump) {
		t.Fatalf("an unchanged file: %v, want errNoDump", err)
	}

	go func() {
		time.Sleep(50 * time.Millisecond)

		_ = os.WriteFile(path, []byte("new"), 0o600)
		_ = os.Chtimes(path, time.Now(), before.Add(time.Minute))
	}()

	if err = awaitDump(t.Context(), path, before, 5*time.Second, 10*time.Millisecond); err != nil {
		t.Errorf("a rewritten file: %v", err)
	}

	if err = awaitDump(t.Context(), filepath.Join(t.TempDir(), "none.json"), time.Time{}, 50*time.Millisecond, 10*time.Millisecond); !errors.Is(err, errNoDump) {
		t.Errorf("a missing file: %v, want errNoDump", err)
	}
}
