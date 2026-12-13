package proc_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/proc"
)

func TestGitCountFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "count")
	t.Setenv(proc.GitCountEnv, file)

	repo := t.TempDir()
	if _, err := proc.Git(t.Context(), repo, "init", "-q"); err != nil {
		t.Fatal(err)
	}

	if _, err := proc.Git(t.Context(), repo, "status"); err != nil {
		t.Fatal(err)
	}

	_, cancel := proc.GitCmd(t.Context(), repo, nil, "commit", "-m", "one\ntwo")
	cancel()

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	line := func(args ...string) string {
		return repo + proc.GitCountSep + proc.GitCountCaller + "proc_test.TestGitCountFile" + proc.GitCountSep +
			strings.Join(args, proc.GitCountSep) + "\n"
	}

	for _, want := range []string{line("init", "-q"), line("status"), line("commit", "-m", "one two")} {
		if n := strings.Count(string(data), want); n != 1 {
			t.Errorf("%q %d times in %q", want, n, data)
		}
	}

	if !strings.Contains(string(data), line("config", "--list", "--show-scope", "-z")) {
		t.Errorf("no config gate run in %q", data)
	}
}
