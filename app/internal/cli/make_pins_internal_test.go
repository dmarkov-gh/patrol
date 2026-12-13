package cli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/gate"
	"patrol/internal/proc"
)

// armedWorktree is a repo with a tracked and an ignored file whose fsmonitor and hook write marker.
func armedWorktree(t *testing.T) (w, marker string) {
	t.Helper()

	w, marker = t.TempDir(), filepath.Join(t.TempDir(), "ran")
	program := filepath.Join(t.TempDir(), "program")

	for path, text := range map[string]string{
		program:                        "#!/bin/sh\ntouch '" + marker + "'\n",
		filepath.Join(w, ".gitignore"): "out\n",
		filepath.Join(w, "tracked"):    "a\n",
		filepath.Join(w, "out"):        "b\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	run := func(args ...string) {
		t.Helper()

		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", w}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	run("init", "-q")
	run("add", "tracked", ".gitignore")

	hooks := filepath.Join(w, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.Link(program, filepath.Join(hooks, "post-index-change")); err != nil {
		t.Fatal(err)
	}

	run("config", "core.fsmonitor", program)

	return w, marker
}

func TestMakeGitChecksAndPins(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	w, marker := armedWorktree(t)

	// The key is refused, and the pins alone keep both programs from running.
	if !gitIgnores(t.Context(), w, "out", false) || !trackedPaths(t.Context(), w)["tracked"] ||
		!ignoredPaths(t.Context(), w, []string{"out", "tracked"})["out"] {
		t.Error("an ignore or tracked query answered wrong")
	}

	if _, err := os.Stat(marker); err == nil {
		t.Error("a query ran the repo's fsmonitor or hook")
	}

	err := copyDiffTo(t.Context(), gate.DefaultConfig(), io.Discard, t.TempDir(), w, time.Minute, time.Time{}, true)
	if !errors.Is(err, proc.ErrConfigKey) {
		t.Errorf("copy diff: %v, want ErrConfigKey", err)
	}

	if err := outputsBack(t.Context(), t.TempDir(), w, []string{"out"}, true, true); !errors.Is(err, proc.ErrConfigKey) {
		t.Errorf("outputs: %v, want ErrConfigKey", err)
	}

	plain := t.TempDir()
	if gitIgnores(t.Context(), plain, "out", false) || len(trackedPaths(t.Context(), plain)) != 0 ||
		len(ignoredPaths(t.Context(), plain, []string{"out"})) != 0 {
		t.Error("a dir that is no git worktree got an answer")
	}
}
