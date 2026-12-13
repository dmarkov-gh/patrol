package sock_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/sock"
)

func TestListenSocketMode(t *testing.T) {
	t.Parallel()

	// macOS caps a socket path at 104 bytes, which t.TempDir can pass.
	root, err := os.MkdirTemp("", "sk") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(root) })

	path := filepath.Join(root, "state", "s")
	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	l, err := sock.Listen(t.Context(), path)
	if errors.Is(err, os.ErrPermission) {
		t.Skip("the sandbox forbids binding a unix socket:", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = l.Close() }()

	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 || fi.Mode().Type() != os.ModeSocket {
		t.Fatalf("socket %v, %v", fi, err)
	}

	conn, err := sock.Dial(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	_ = conn.Close()
}

func TestListenCreatesDir0700(t *testing.T) {
	t.Parallel()

	root, err := os.MkdirTemp("", "sk") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(root) })

	dir := filepath.Join(root, "new")

	l, err := sock.Listen(t.Context(), filepath.Join(dir, "s"))
	if errors.Is(err, os.ErrPermission) {
		t.Skip("the sandbox forbids binding a unix socket:", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = l.Close() }()

	if fi, serr := os.Stat(dir); serr != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir %v, %v", fi, serr)
	}
}
