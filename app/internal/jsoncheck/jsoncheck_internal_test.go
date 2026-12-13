package jsoncheck

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestChecksJSON(t *testing.T) {
	t.Parallel()

	origin := t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()

		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
			"-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}

	writeTree(t, origin, map[string]string{"old.json": "{}", "gone.json": "{}", "same.json": "[1]", "a.txt": "x"})
	run(origin, "init", "-q", "-b", "main")
	run(origin, "add", "-A")
	run(origin, "commit", "-q", "-m", "init")

	w := t.TempDir()
	run(w, "clone", "-q", origin, ".")
	run(w, "remote", "set-head", "origin", "main")
	run(w, "rm", "-q", "gone.json")
	writeTree(t, w, map[string]string{"old.json": "{\"a\": 1,}", "new.json": "{\"b\": 2}", "trail.json": "{} {}", "note.txt": "x"})
	run(w, "add", "old.json", "new.json")
	run(w, "commit", "-q", "-m", "change")

	if err := os.Symlink(filepath.Join(origin, "old.json"), filepath.Join(w, "link.json")); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	err := Changed(t.Context(), w, &out)
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("err %v, want a failed JSON; output:\n%s", err, out.String())
	}

	got := out.String()
	for _, want := range []string{"old.json: line 1", "trail.json: line 1: data after the first value", "json: 3 checked, 2 failed", "new.json"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}

	for _, not := range []string{"gone.json", "same.json", "link.json", "note.txt", "\"a\""} {
		if strings.Contains(got, not) {
			t.Errorf("output names %q:\n%s", not, got)
		}
	}

	clean := t.TempDir()
	run(clean, "clone", "-q", origin, ".")
	run(clean, "remote", "set-head", "origin", "main")

	out.Reset()

	if err = Changed(t.Context(), clean, &out); err != nil || out.String() != "json: 0 checked, 0 failed\n" {
		t.Errorf("no changed JSON: %v %q", err, out.String())
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()

	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
